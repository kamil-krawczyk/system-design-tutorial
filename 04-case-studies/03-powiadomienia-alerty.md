---
id: "3"
title: "Case Study: System powiadomień i alertów pasażerskich"
difficulty: "advanced"
section: "04-case-studies"
prerequisites:
  - "04-case-studies/02-bilety-rezerwacje.md"
---

# 3. Case Study: System powiadomień i alertów pasażerskich

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [2. Case Study: System sprzedaży biletów i rezerwacji](02-bilety-rezerwacje.md)
- **Cele nauki:**
  1. Zaprojektować wielokanałową platformę powiadomień (Tablice przystankowe LED, Mobile Push FCM/APNs, SMS, E-mail), w której wysyłka 200 000 newsletterów **nie opóźni** krytycznego alarmu o wykolejeniu tramwaju ani kodu autoryzacyjnego.
  2. Rozwiązać problem **fan-outu** dla popularnej linii (1 kliknięcie dyspozytora → 80 000 subskrybentów linii `175`).
  3. Zapewnić deduplikację, limity tempa zewnętrznych bramek SMS (*rate limiting*) i ciszę nocną użytkownika.

---

Wysłanie jednego e-maila po rejestracji jest łatwe. Kłopot zaczyna się o 07:45: dział marketingu właśnie zlecił wysyłkę `200 000` przypomnień o wygasającym bilecie miesięcznym, a minutę później pęka sieć trakcyjna w centrum. Dyspozytor musi w ciągu **10 sekund** wyświetlić alert na 300 tablicach LED oraz wysłać `80 000` powiadomień Push do subskrybentów linii `175`.

**Fan-out** to rozmnożenie jednego zdarzenia na wiele działań, tu jednego komunikatu na tysiące odbiorców. **FCM** (Firebase Cloud Messaging) i **APNs** (Apple Push Notification service) to usługi Google i Apple, przez które idą powiadomienia Push. Nie masz wpływu na ich tempo ani dostępność, a twój system widzi tylko, czy przyjęły wiadomość. Każdą instalację aplikacji wskazuje **token Push**, który telefon przekazuje twojemu serwerowi.

Najprostsza implementacja to pętla w obsłudze żądania: pobierz subskrybentów i po kolei wywołaj dostawcę. Przy `80 000` odbiorców żądanie dyspozytora przekroczy limit czasu, po restarcie nie wiadomo, kto już dostał wiadomość, a trwająca kampania marketingowa zajmuje te same zasoby, których potrzebuje alarm. Do tego dostawcy narzucają własne limity i bywają niedostępni.

Projekt odpowiada na to po kolei: rozdziela ruch według pilności, odcina rozsyłanie od żądania nadawcy, dzieli je na porcje możliwe do wznowienia i pilnuje, żeby ponowienie nie wysłało tej samej wiadomości drugi raz.

## 1. Krok 1 i 2: Wymagania, NFR i skala *Fan-Outu*

- **Kanały i priorytety (osobne SLO):**
  - **`P0 (Critical / Real-Time)`:** alarmy na fizyczne tablice LED oraz kody bezpieczeństwa / potwierdzenia zakupu biletu → latencja dostarczenia do bramki **`p99 < 5 s`**.
  - **`P1 (High / Operational)`:** nagłe utrudnienia w ruchu dla pasażerów subskrybujących daną linię (Mobile Push) → **`p95 < 30 s`**.
  - **`P2 (Bulk / Low)`:** przypomnienia o końcu ważności biletu, faktury PDF, komunikaty o planowanych za tydzień zmianach rozkładu → dostarczenie w ciągu `5–30 minut`.
- **Skala szczytu (*Fan-out*):** 1 zdarzenie `AwariaWęzłaCentralnego` rozwija się na **`120 000` indywidualnych wiadomości Push** → przy celu `30 s` to ok. `4 000` wysyłek na sekundę. FCM i APNs przyjmują jedno żądanie na urządzenie (wiele równolegle na połączeniu HTTP/2). „Paczka po 500” oznacza tu porcję pracy dla workera: tyle tokenów przyjmuje naraz `sendEachForMulticast` w Firebase Admin SDK, a potem i tak wysyła osobne żądania.

Trzy klasy priorytetu to decyzja biznesowa zapisana w architekturze. Trzeba z góry ustalić, kto może nadać wiadomości `P0`, bo jeśli każdy dział uzna swoją za pilną, podział przestanie cokolwiek dawać.

Liczby od razu wykluczają niektóre drogi. `4 000` wysyłek na sekundę dla `P1` to praca dla puli równoległych workerów, nie dla jednej pętli. Gdyby te `120 000` wiadomości szło SMS-em przez bramkę z limitem `100` na sekundę, ostatni pasażer dostałby alert po `20` minutach, dlatego alerty ruchowe idą Pushem. `200 000` przypomnień `P2` rozłożonych na 5–30 minut to od ok. `110` do `670` wysyłek na sekundę, więc kampanię można celowo spowolnić i zostawić zapas dla pilnych kanałów.

## 2. Krok 3 i 4: Architektura izolowanych pasów (*Priority Lanes* + *Bulkhead*)

W jednej kolejce FIFO alarm czekałby za 200 000 przypomnień. Dlatego **ruch `P0`, `P1` i `P2` ma osobne kolejki i osobne pule workerów** (*Bulkhead*). Na diagramie **DLQ** (*dead letter queue*) to miejsce na wiadomości, których mimo ponowień nie udało się obsłużyć, a **Rate Limiter** pilnuje, ile wywołań na sekundę trafia do dostawcy.

```mermaid
flowchart LR
    SRC["Źródła zdarzeń<br/>(Dyspozytor, Bilety, Cron)"] -- "Outbox" --> ROUTER["Notification Router & Fan-Out<br/>[Go]"]
    SUB[("PostgreSQL<br/>(subskrypcje linii,<br/>preferencje, deduplikacja)")] --> ROUTER

    ROUTER -- "Tylko P0 (< 5 s!)" --> Q0["Kolejka P0: CRITICAL"]
    ROUTER -- "Alerty ruchowe P1" --> Q1["Kolejka P1: OPERATIONAL"]
    ROUTER -- "Kampanie / przypomnienia P2" --> Q2["Kolejka P2: BULK"]

    Q0 --> W_LED["Workery Tablic LED"] & W_P0["Workery Push/SMS P0"]
    Q1 --> W_PUSH["Workery Push Batch<br/>(paczki po 500 + Rate Limiter)"]
    Q2 --> W_MAIL["Workery E-mail / Bulk<br/>(niski limit RPS + DLQ)"]

    W_P0 & W_PUSH --> EXT_PUSH["FCM / APNs / Operator SMS<br/>(Primary + Fallback SMS!)"]
    W_MAIL --> EXT_SMTP["Dostawca SMTP"]
```

Odrzucona alternatywa to jedna kolejka z polem priorytetu. Nawet gdy broker wydaje pilne wiadomości jako pierwsze, workery mogą być akurat zajęte wysyłką masową i alarm czeka, aż któryś się zwolni. Osobne pule kosztują trochę bezczynnej mocy w spokojne dni i więcej konfiguracji. To cena za to, że czas dostarczenia `P0` nie zależy od tego, co zaplanował inny dział.

Osobne pule mają sens tylko wtedy, gdy nie dzielą wąskiego gardła. Jeśli `P2` i `P0` korzystają z tej samej puli połączeń do bazy albo z tego samego limitu u dostawcy, kampania nadal może zagłodzić alarmy. Sprawdź więc każdy wspólny zasób na diagramie i zarezerwuj w nim miejsce dla `P0`.

### Jak bezpiecznie wykonać *Fan-Out* na 80 000 subskrybentów?
Gdy dyspozytor klika „Opublikuj alert dla linii `175`”:
1. Handler HTTP **nie** wstawia w pętli 80 000 rekordów. Zapisuje `1` wiersz komunikatu + `1` zadanie `FanOutAlert(alert_id=55, linia_id=1)` w `outbox` i od razu odpowiada. Osobne zadanie `P0` trafia w tej samej transakcji do kolejki tablic LED.
2. Asynchroniczny `Fan-Out Worker` czyta subskrybentów linii `175` z PostgreSQL **strumieniowo paginacją `keyset`** po `5 000` identyfikatorów urządzeń (`WHERE linia_id = 1 AND id > $last_id ORDER BY id LIMIT 5000`), filtruje ustawienia użytkownika (np. *„tylko w dni robocze 7:00–9:00”*) i publikuje paczki zadań do kolejki `P1`. Po każdej paczce zapisuje `last_id`, żeby po restarcie nie zaczynać od początku. Alternatywą są tematy FCM (*topics*), w których listę subskrybentów trzyma Google; tracisz wtedy filtrowanie po ustawieniach i dokładny status doręczenia.

Stronicowanie `keyset` zamiast `OFFSET` ma tu praktyczne znaczenie. Przy `OFFSET` baza za każdym razem przechodzi przez wszystkie wcześniej pominięte wiersze, więc każda kolejna porcja trwa dłużej, a subskrypcje dodane w trakcie przesuwają granice porcji. Warunek `id > $last_id` korzysta z indeksu i zaczyna dokładnie tam, gdzie skończył, także po restarcie. Przy `80 000` subskrybentów i porcjach po `5 000` to `16` zapytań.

## 3. Krok 5: Deep Dive — deduplikacja, limity dostawców i wygasłe tokeny

1. **Ochrona przed wysłaniem 3 identycznych SMS-ów (koszt i irytacja odbiorcy):**
   Ponieważ kolejki działają w modelu *at-least-once* (ta sama wiadomość może przyjść więcej niż raz), przed wywołaniem płatnej bramki SMS worker zapisuje klucz deduplikacji w tabeli `notification_deliveries`:
   `UNIQUE (notification_id, recipient_id, channel)` ze statusem `PENDING → SENT`. Jeśli worker dostanie tę samą wiadomość drugi raz, `INSERT ... ON CONFLICT DO NOTHING` niczego nie wstawi.

   Samo „konflikt = duplikat, pomijam” gubi jednak wiadomości. Worker mógł paść po `INSERT`, a przed wysyłką, i wtedy SMS nie wyjdzie nigdy. Przy konflikcie trzeba więc sprawdzić status: `SENT` oznacza koniec, a stary `PENDING` — przejęcie zadania. Zostaje przypadek, w którym worker padł tuż po wysyłce i nie wiadomo, czy SMS wyszedł. Jeśli dostawca przyjmuje klucz idempotentności, podaj go. Jeśli nie, zdecyduj, co gorsze: dla kodu logowania lepiej wysłać dwa razy, dla reklamy — wcale.

   Próg „starości” `PENDING` musi być dłuższy niż timeout wywołania dostawcy, inaczej drugi worker przejmie wiadomość, którą pierwszy właśnie wysyła. Przejęcie zrób jednym `UPDATE` z warunkiem na status i czas, żeby nie udało się dwóm naraz.

2. **Ochrona zewnętrznego dostawcy SMS/SMTP (*Outbound Rate Limiting + Fallback*):**
   Bramka SMS ma limit kontraktowy `100 SMS/s`. Jeśli przekroczysz go podczas awarii, operator zacznie odrzucać wiadomości kodem `429`. Workery `SMS` współdzielą limiter tempa (`100/s`) oraz **Circuit Breaker**: gdy główny operator SMS zwraca serię błędów `5xx`, obwód przełącza wysyłkę kodów `P0` na **zapasowego operatora SMS (*Multi-Vendor Fallback*)**.
3. **Usuwanie nieaktywnych tokenów Push:**
   Gdy pasażer odinstaluje aplikację mobilną, serwery Apple i Google zwracają dla jego tokenu błąd `Unregistered`. Worker powinien oznaczyć ten token jako nieaktywny. Inaczej lista rośnie z każdym odinstalowaniem i coraz większa część wysyłki trafia donikąd.

**Ciszę nocną** i inne preferencje sprawdzaj możliwie blisko wysyłki, bo wiadomość mogła czekać w kolejce. Ustal też, które komunikaty ją omijają (kod logowania tak, reklama nie) oraz kiedy zaległa wiadomość traci sens: powiadomienie o awarii dostarczone po dwóch godzinach lepiej odrzucić niż wysłać. Temu służy termin ważności w zadaniu.

## Ćwiczenia

W obu zadaniach pomyśl o tym, co odbiorca ma na ekranie i w co wierzy.

1. **Migający alert (*Flapping*):** z powodu niestabilnego czujnika zwrotnicy automatyczny system zgłasza co 40 sekund na przemian: *„Awaria na Rondzie ONZ”* → *„Ruch przywrócony”* → *„Awaria na Rondzie ONZ”* (10 razy w ciągu 7 minut). Co zrobisz, żeby 80 000 osób nie dostało 10 powiadomień Push w 7 minut?
2. **Śledzenie *Delivery Rate*:** system wysłał `50 000` e-maili z fakturami i worker zalogował `200 OK` przy przekazaniu ich do serwera SMTP dostawcy, ale 15% klientów nie dostało maila (odbicia *bounce* / zapełnione skrzynki). Skąd system ma się o tym dowiedzieć?

<details><summary>Rozwiązania referencyjne</summary>

1. Wprowadź **okno tłumienia / *Cooldown & Debouncing*** per kategoria i lokalizacja alertu dla kanałów pasażerskich (np. `cooldown = 10 minut` dla tej samej linii/węzła, chyba że dyspozytor wymusi wysyłkę). Na koniec okna wyślij stan aktualny, jeśli różni się od ostatnio wysłanego — inaczej pasażerowie zostaną z informacją o awarii, której już nie ma. Tablice LED mogą zmieniać się na bieżąco, bo nikogo nie budzą.

   Najlepiej, gdy kolejne zmiany tego samego zdarzenia aktualizują jedno powiadomienie na telefonie zamiast tworzyć nowe. FCM i APNs mają do tego identyfikator zwijania (*collapse key* / `apns-collapse-id`). Samą przyczynę, czyli wadliwy czujnik, i tak trzeba zgłosić do naprawy.

2. Przyjęcie wiadomości przez API dostawcy (`Accepted`) nie oznacza doręczenia. Potrzebny jest endpoint **webhooka zwrotnego** od dostawcy SMTP/SMS (`delivered`, `bounced`, `complained`), który aktualizuje status w `notification_deliveries`, zasila metryki SLI skuteczności kanału i automatycznie wyłącza wysyłkę na trwale nieistniejące adresy (*hard bounce*), chroniąc reputację domeny nadawczej.

   Endpoint webhooka jest publiczny, więc weryfikuj podpis lub inne uwierzytelnienie dostawcy. Inaczej ktoś może fałszywym „bounce” wyłączyć wysyłkę dowolnemu klientowi. Zdarzenia mogą też przychodzić podwójnie i w złej kolejności.

</details>

## Ściągawka

| Problem | Rozwiązanie |
|---|---|
| Kampania `200 tys.` maili blokuje alarmy `P0` | Osobne kolejki i osobne pule workerów dla `P0`, `P1`, `P2` (**Bulkhead**) |
| 1 alert → `80 tys.` subskrybentów | Asynchroniczny **Fan-Out Worker** ze stronicowaniem `keyset` + praca w porcjach po 500 tokenów |
| Duplikaty po restarcie workera | Tabela doręczeń z `UNIQUE (notification_id, recipient_id, channel)` + przejmowanie starych `PENDING` |
| Limit RPS / awaria operatora SMS | Outbound Rate Limiter + Circuit Breaker z przełączeniem na drugiego operatora |
| Martwe tokeny odinstalowanych aplikacji | Dezaktywacja tokenu po odpowiedzi `Unregistered` z FCM/APNs |

## Podsumowanie

1. Najważniejszą decyzją jest rozdzielenie ruchu według priorytetu (`P0` krytyczne vs `P1` operacyjne vs `P2` masowe) — masowa wysyłka nie może czekać w tej samej kolejce co alarmy.
2. Odcinaj rozwinięcie subskrybentów (*fan-out*) od żądania HTTP nadawcy i dziel wysyłkę na porcje, które da się wznowić.
3. Traktuj zewnętrznych dostawców SMS/Push/SMTP jako zawodne systemy z limitami: kontroluj własne tempo wysyłki, deduplikuj doręczenia i utrzymuj zapasowego dostawcę dla kanału `P0`.

<!-- nawigacja -->

---

**Poprzedni moduł:** [2. Case Study: System sprzedaży biletów i rezerwacji](02-bilety-rezerwacje.md) · **Następny moduł:** [4. Case Study: Rozproszony scheduler i import rozkładów](04-rozproszony-scheduler.md) · [Spis treści](../README.md#część-4-case-studies)
