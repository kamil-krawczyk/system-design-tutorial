---
id: "9"
title: "Message brokery i architektura sterowana zdarzeniami (EDA)"
difficulty: "advanced"
section: "02-dane"
prerequisites:
  - "02-dane/08-sync-vs-async.md"
---

# 9. Message brokery i architektura sterowana zdarzeniami (EDA)

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [8. Komunikacja synchroniczna vs asynchroniczna](08-sync-vs-async.md)
- **Cele nauki:**
  1. Rozróżniać semantykę **Komendy (*Command*)** od **Zdarzenia (*Event*)** oraz powiadomienia z samym identyfikatorem od *Event-Carried State Transfer*.
  2. Dobierać rodzinę brokera do problemu: **log strumieniowy (Kafka / Redpanda / NATS JetStream)** vs **klasyczna kolejka zadań (RabbitMQ / PostgreSQL `SKIP LOCKED`)**.
  3. Rozumieć gwarancje kolejności (tylko w obrębie jednej partycji klucza), *at-least-once delivery* oraz obsługę wiadomości, których nie da się przetworzyć (**DLQ — Dead Letter Queue**).

---

Architektura sterowana zdarzeniami (**EDA — Event-Driven Architecture**) pozwala dodawać nowe funkcje bez zmiany kodu nadawcy: gdy serwis rozkładowy publikuje fakt `RozkladOpublikowany`, mogą na niego niezależnie zareagować serwis tablic LED, generator plików GTFS i wyszukiwarka połączeń. Pośredniczy w tym broker, czyli serwer przyjmujący i wydający wiadomości. Od jego rodzaju zależy, czy wiadomości zachowają kolejność, czy da się je odczytać ponownie i co stanie się po awarii odbiorcy.

Kilka słów będzie wracać przez cały moduł. **Producent** wysyła wiadomości, **konsument** je odbiera i przetwarza. **`ACK`** to potwierdzenie konsumenta: „zrobione, nie przysyłaj ponownie”. **Temat** (*topic*) to nazwany strumień wiadomości jednego rodzaju.

Ta swoboda ma cenę. Gdy nadawca nie zna odbiorców, przebieg procesu trudniej prześledzić, a zmiana formatu zdarzenia może zepsuć coś, o czym autor zmiany nie słyszał.

Moduł porządkuje trzy decyzje: czym jest wysyłana wiadomość i ile danych niesie, jaki rodzaj brokera ją przenosi oraz co zrobić z kolejnością, duplikatami i wiadomościami, których nie da się przetworzyć.

## 1. Komenda vs Zdarzenie oraz ile danych wkładać do wiadomości?

- **Komenda (`WystawFakture`):** skierowana do konkretnego wykonawcy prośba o działanie (może zostać odrzucona). Zwykle trafia na kolejkę punkt-punkt (*work queue*).
- **Zdarzenie (`BiletOplacony`):** zapisany w czasie przeszłym, fakt, który już zaszedł w systemie źródłowym. Nadawca nie wie (i nie musi wiedzieć), ilu subskrybentów go słucha (*pub/sub*).

Różnica mówi, kto odpowiada za skutek. Przy komendzie nadawca oczekuje konkretnego działania i powinien zauważyć, że nie nastąpiło. Przy zdarzeniu o reakcji decyduje odbiorca. Zdarzenie o nazwie `WyslijEmailPoZakupie` to w rzeczywistości komenda w przebraniu.

Ile danych umieścić w payloadzie (treści) zdarzenia?
- **Zdarzenie z samym identyfikatorem (`{"bilet_id": 42}` — *Event Notification*):** jeśli 5 konsumentów po odebraniu tego zdarzenia wywoła u nadawcy `GET /tickets/42`, wraca sprzężenie synchroniczne i pik ruchu. Konsument może też odczytać stan nowszy niż opisany w zdarzeniu.
- **Zdarzenie z danymi (*Event-Carried State Transfer*) (`{"event_id": "...", "occurred_at": "...", "bilet_id": 42, "kwota_grosze": 440, "strefa": 1}`):** zawiera fakty, których potrzebuje większość konsumentów. Każde pole staje się częścią kontraktu, więc nie kopiuj tam wewnętrznych tabel nadawcy.

Wariant z samym identyfikatorem ma też zaletę: nie rozsyła danych, więc sprawdza się przy informacjach wrażliwych, do których dostęp ma być kontrolowany przy każdym odczycie. `event_id` z drugiego przykładu przyda się w obu wariantach, bo po nim konsument rozpoznaje powtórkę.

## 2. Kolejka zadań vs Dziennik strumieniowy (Log-based Broker)

Różnica polega na tym, co broker robi z wiadomością po odczytaniu:

```mermaid
flowchart TB
    subgraph Q["1. Klasyczna kolejka zadań (RabbitMQ / PG SKIP LOCKED)"]
        P1["Producent"] --> MQ["Kolejka FIFO<br/>(po ACK wiadomość ZNIKA!)"]
        MQ --> W1["Worker 1"]
        MQ --> W2["Worker 2"]
    end
    subgraph LOG["2. Trwały dziennik strumieniowy z partycjami (Kafka / Redpanda)"]
        P2["Producent (klucz = pojazd_id)"] --> PART["Partycja 0: [msg1][msg2][msg3]...<br/>Partycja 1: [msg4][msg5]..."]
        PART -- "offset=3" --> CG1["Grupa A: Silnik ETA"]
        PART -- "offset=1 (własne tempo / replay!)" --> CG2["Grupa B: Archiwum ClickHouse"]
    end
```

W kolejce zadań workery **konkurują**: każda wiadomość trafia do jednego z nich. W dzienniku wiadomości są dopisywane na końcu pliku, a każda **grupa konsumentów** (zestaw instancji jednej aplikacji, np. silnika ETA) pamięta własny **offset**, czyli numer miejsca, do którego doczytała. **Partycja** to jeden z niezależnych kawałków, na które dzieli się temat. `FOR UPDATE SKIP LOCKED` to klauzula PostgreSQL, dzięki której kilka workerów pobiera różne wiersze z tabeli zadań bez czekania na siebie.

| Kryterium | Kolejka zadań (RabbitMQ / PG `SKIP LOCKED`) | Dziennik strumieniowy (Kafka / Redpanda / NATS JetStream) |
|---|---|---|
| **Co dzieje się po przetworzeniu (`ACK`)?** | Wiadomość jest **usuwana** z kolejki | Wiadomość **zostaje na dysku** przez czas retencji (np. 7 dni); przesuwa się tylko wskaźnik `offset` konsumenta |
| **Odtworzenie historii (*Replay*)** | Niemożliwe po skonsumowaniu | **Wbudowane** w granicach retencji. Nowy serwis lub poprawiony raport może cofnąć `offset` o 3 dni i przeliczyć dane. Wyłącz wtedy skutki uboczne, takie jak wysyłka e-maili |
| **Elastyczny routing / priorytety per wiadomość** | Bogaty (exchanges, indywidualne ACK poza kolejnością, kolejki priorytetowe) | Kafka/Redpanda: przetwarzanie liniowe w ramach partycji; zablokowana wiadomość wstrzymuje offset danej partycji. JetStream: brak partycji, osobny ACK dla każdej wiadomości |
| **Przepustowość i zasoby** | PG `SKIP LOCKED`: rzędu tysięcy msg/s bez nowej infrastruktury; RabbitMQ: rzędu dziesiątek tysięcy msg/s | **NATS JetStream**: jeden plik wykonywalny, małe zużycie zasobów, do setek tys. msg/s; **Kafka/Redpanda**: miliony msg/s na większym klastrze |

> **W produkcji (od najprostszego):** przepustowości w tabeli to rzędy wielkości. Zależą od rozmiaru wiadomości, trwałości zapisu i sprzętu, więc zmierz je na własnym obciążeniu.
> 1. Kolejka zadań o umiarkowanym ruchu — zacznij od **`FOR UPDATE SKIP LOCKED` w PostgreSQL** (bez nowych serwerów).
> 2. Gdy potrzebujesz szybkiego pub/sub i trwałych strumieni na jednym hoście lub małym klastrze — **`NATS + JetStream`** (jeden proces, łatwy do uruchomienia w Podmanie).
> 3. Gdy wiele zespołów wymienia setki tysięcy zdarzeń na sekundę, z długą retencją i gotowymi integracjami — **Redpanda / Apache Kafka**.

Każdy kolejny broker to osobny system do aktualizowania, monitorowania i odtwarzania po awarii. Ten koszt płacisz także przy małym ruchu.

## 3. Kolejność partycji, *Exactly-Once* (mit!) i zatrute wiadomości (DLQ)

1. **Gwarancja kolejności istnieje WYŁĄCZNIE w obrębie jednej partycji.**
   Jeśli wrzucisz zdarzenia `PojazdRuszyl` i `PojazdZatrzymalSie` dla autobusu `BUS-101` bez klucza partycjonowania (round-robin, czyli po kolei na 4 partycje), dwa workery mogą przetworzyć je w odwrotnej kolejności. Ustaw klucz partycji na identyfikator encji (**`key = pojazd_id`** lub `zamowienie_id`) — wtedy wszystkie zdarzenia dotyczące `BUS-101` trafią na tę samą partycję i będą czytane po kolei. Dwie rzeczy mogą to zepsuć: worker, który przetwarza wiadomości z partycji równolegle, oraz zmiana liczby partycji, po której klucz trafia gdzie indziej. NATS JetStream nie dzieli strumienia na partycje automatycznie. Kilku workerów na jednym konsumencie dostaje wiadomości na zmianę, więc podział po kluczu trzeba tam skonfigurować osobno.
2. **Dlaczego „Exactly-Once Delivery” przez sieć nie istnieje?**
   Gdy worker wykona zewnętrzny efekt (np. wyśle SMS) i padnie przed odesłaniem `ACK` do brokera, broker wyśle wiadomość ponownie. Dlatego projektuje się **At-Least-Once Delivery + Idempotent Consumer**. Opcja *exactly-once* w Kafce dotyczy przetwarzania z tematu do tematu wewnątrz Kafki, a nie efektów na zewnątrz.
3. **Zatruta wiadomość (*Poison Pill*) i Dead Letter Queue (DLQ):**
   Jeśli do kolejki wpadnie rekord, który za każdym razem wywołuje błąd, ponawianie bez limitu zablokuje całą partycję. Po `N` nieudanych próbach (np. `5` z *exponential backoff*, czyli coraz dłuższymi przerwami) worker przenosi wiadomość wraz z opisem błędu na osobną kolejkę **DLQ** i idzie dalej. Na niepustej DLQ ustaw alert i przygotuj sposób ponownego przetworzenia, inaczej jest tylko miejscem, w którym wiadomości giną po cichu.

Deduplikacja z punktu 2 jest prosta, gdy skutkiem jest zapis w bazie: `event_id` i zmiana trafiają do jednej transakcji. Przy SMS-ie takiej transakcji nie ma, więc pomaga dopiero klucz idempotentności po stronie bramki. Jeśli jej API go nie obsługuje, wybierasz między ryzykiem duplikatu a ryzykiem zgubienia wiadomości.

## Ćwiczenia

W obu zadaniach rozpisz, który konsument czyta którą partycję i w jakiej kolejności.

1. **Problem kolejności i skalowania konsumentów:** temat `pozycje_gps` w brokerze ma `4` partycje (klucz = `pojazd_id`). Żeby przyspieszyć przetwarzanie, w grupie konsumentów działa `10` instancji workera Go. Ile z nich będzie dostawało wiadomości?
2. **Kiedy DLQ psuje kolejność tego samego agregatu?** Dla konta pasażera `user_id = 7` przyszły na jedną partycję dwa zdarzenia: `1. KontoDoladowane(+50 zł)` oraz `2. BiletKupiony(-4 zł)`. Przez przejściowy błąd walidacji zdarzenie nr `1` trafia na DLQ, a worker idzie dalej do zdarzenia nr `2`. Co poszło nie tak i jak temu zapobiec w strumieniach finansowych?

<details><summary>Rozwiązania referencyjne</summary>

1. Tylko **`4` instancje** (pozostałych **`6` będzie bezczynnych**). W logach strumieniowych (Kafka / Redpanda / przypisane partycje) jedna partycja w ramach tej samej grupy konsumentów może być czytana maksymalnie przez **jednego** konsumenta naraz — inaczej przepadłaby gwarancja kolejności wewnątrz partycji. Liczba partycji wyznacza górny limit równoległych konsumentów w grupie (dlatego tworzy się ich z zapasem, np. `12` lub `32`). Dotyczy to zwykłych grup konsumentów. Nowsze wersje Kafki mają też *share groups*, które działają jak kolejka i dopuszczają więcej konsumentów niż partycji, ale nie zachowują kolejności.

   Zanim dodasz partycje, sprawdź, gdzie jest wąskie gardło. Jeśli wszystkie cztery workery czekają na tę samą bazę, więcej partycji tylko zwiększy na nią napór.
2. Ominięcie zdarzenia `KontoDoladowane` sprawi, że `BiletKupiony` zobaczy `saldo = 0` i niesłusznie odrzuci zakup. Jeśli kolejność w obrębie `user_id` jest ważna, rozróżniaj błędy przejściowe (baza niedostępna → czekaj i ponawiaj **bez** zrzucania na DLQ) od błędów trwałych. Gdy odłożysz zdarzenie danego `user_id` do DLQ, oznacz ten `user_id` jako wstrzymany i odkładaj też jego kolejne zdarzenia, dopóki zaległe nie zostanie naprawione.

   Czekanie zamiast DLQ zatrzymuje całą partycję, więc także innych pasażerów, których klucze na nią trafiły. To świadoma wymiana dostępności na poprawność i dlatego potrzebuje alertu na rosnące opóźnienie.

</details>

## Ściągawka

| Pojęcie w EDA | Zasada |
|---|---|
| **Event vs Command** | Zdarzenie = fakt przeszły (`BiletKupiony`, wielu słuchaczy); Komenda = zlecenie (`WyslijSMS`, 1 wykonawca) |
| **Klucz partycji (`partition key`)** | Ustawiaj na ID agregatu (`pojazd_id`, `order_id`), by zachować kolejność zdarzeń tej encji |
| **Równoległość grupy konsumentów** | Maksymalna liczba aktywnych workerów w grupie $\le$ liczba partycji tematu |
| **Semantyka dostarczania** | Zakładaj *At-Least-Once* + deduplikację po `event_id` u konsumenta |
| **Dead Letter Queue (DLQ) + Alert** | Miejsce na wiadomości nie do przetworzenia (*poison pills*) po wyczerpaniu limitu retry |

## Podsumowanie

1. Dobierz brokera do skali: dla małych i średnich kolejek zadań wystarcza PostgreSQL `SKIP LOCKED`, dla szybkiego pub/sub i strumieni — `NATS JetStream`, a dla dużych potoków z długą historią — `Redpanda` / `Kafka`.
2. Kafka i Redpanda gwarantują kolejność tylko w obrębie partycji, więc kluczem powinien być identyfikator encji, której zdarzenia muszą iść po kolei.
3. Każda kolejka produkcyjna musi mieć zdefiniowany limit ponowień, kolejkę DLQ z alertem oraz metrykę opóźnienia konsumenta (*consumer lag*).

<!-- nawigacja -->

---

**Poprzedni moduł:** [8. Komunikacja synchroniczna vs asynchroniczna](08-sync-vs-async.md) · **Następny moduł:** [10. Przeciążenie, backpressure i ochrona przed kaskadową awarią](10-backpressure-resilience.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
