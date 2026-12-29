---
id: "5"
title: "Skalowanie pionowe vs poziome i stateless services"
difficulty: "beginner"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/04-metodyka-projektowania.md"
---

# 5. Skalowanie pionowe vs poziome i stateless services

## Informacje o module

- **Poziom trudności:** beginner
- **Wymagania wstępne:** [4. Metodyka projektowania systemu (krok po kroku)](04-metodyka-projektowania.md)
- **Cele nauki:**
  1. Oceniać **skalowanie pionowe (*scale up*)** vs **skalowanie poziome (*scale out*)** — wiedzieć, dlaczego bazę danych zwykle skaluje się najpierw w górę.
  2. Projektować **bezstanowe usługi aplikacyjne (*stateless services*)**, które można dokładać i restartować bez utraty danych.
  3. Rozumieć rolę Load Balancera **L4 vs L7**, sond `/healthz` vs `/readyz` oraz *connection draining*.

---

Ruch rośnie i jeden serwer zaczyna się dławić. Możesz wymienić go na większy albo postawić obok drugi. Można spotkać radę, że skalowanie pionowe (większa maszyna) jest złe i od pierwszego dnia wszystko powinno skalować się poziomo na dziesiątki węzłów. To prawda najwyżej w połowie.

Rozstrzyga **stan**, czyli dane, które muszą przetrwać między żądaniami. Program, który niczego nie pamięta, można uruchomić w dziesięciu kopiach, bo każda jest równie dobra. Baza danych pamięta wszystko, więc dwie jej kopie muszą się ze sobą uzgadniać. Dlatego **dokładanie kolejnych instancji bezstanowego kodu Go jest tanie i proste, a rozdzielenie stanu na wiele serwerów (sharding bazy danych) jest drogie i trudne do cofnięcia**, więc warto je odłożyć do chwili, gdy będzie konieczne. ***Sharding*** to podział jednych danych między niezależne serwery, np. osobny dla każdej grupy miast.

W module porównamy oba kierunki, ustalimy, co dokładnie musi zniknąć z pamięci i dysku instancji, żeby dało się ją powielić, i zobaczymy, jak wymieniać instancje bez urywania żądań użytkowników.

## 1. Skalowanie pionowe (*Scale Up*) vs poziome (*Scale Out*)

Obie drogi dają więcej mocy, ale zmieniają w systemie co innego. Przy pionowej program nie wie, że cokolwiek się stało. Przy poziomej musi być gotowy na to, że obok działa jego kopia i że każda z nich może w dowolnej chwili zniknąć.

Każdy kierunek ma swoje granice:

| Wymiar | Skalowanie pionowe (*Scale Up*: 4 → 32 vCPU, 16 → 256 GB RAM) | Skalowanie poziome (*Scale Out*: 1 → $N$ maszyn) |
|---|---|---|
| **Złożoność kodu i zapytań** | Bez zmian — zachowujesz lokalne transakcje ACID, `JOIN`-y i prostotę | Wymaga bezstanowości, a dla baz danych: partycjonowania/shardingu i braku globalnych transakcji |
| **Górny sufit sprzętowy** | Istnieje (choć jedna maszyna może mieć ponad `128` rdzeni i `1–2 TB RAM`) | Wysoki, dopóki instancje nie czekają na wspólny zasób, np. jedną bazę |
| **Odporność na awarię sprzętu (HA)** | **Pojedyncza maszyna = SPOF.** Wymaga co najmniej pary `N >= 2` | Redundancja przy okazji — utrata 1 z 4 węzłów zabiera tylko 25% pojemności |

> **W produkcji (rozsądny punkt startu dla większości systemów):**
> - **Warstwa aplikacji (serwisy Go):** projektuj jako **bezstanową i skalowaną poziomo** od pierwszego dnia (minimum `2` instancje za Load Balancerem dla *zero-downtime deploy* i HA).
> - **Warstwa głównej bazy danych (PostgreSQL):** skaluj **pionowo** (szybki NVMe, dużo RAM pod `shared_buffers` i cache systemu plików) + utrzymuj **1 gorącą replikę *standby* pod HA/failover** (oraz ewentualnie repliki odczytowe). Po sharding sięgaj dopiero wtedy, gdy mocny serwer z poprawionymi zapytaniami i indeksami przestaje wystarczać.

***Standby*** to druga kopia bazy, która na bieżąco odbiera zmiany i czeka, żeby przejąć rolę głównej. ***Failover*** to samo przejęcie. Jeszcze przed kupnem większej maszyny sprawdź najtańszą drogę: brakujący indeks potrafi skrócić zapytanie z sekund do milisekund, a tego nie da żaden sprzęt.

Większa maszyna ma też koszt, którego nie widać w tabeli: zmiana zwykle wymaga restartu, więc bez repliki oznacza przestój. Z repliką najpierw powiększasz ją, przełączasz ruch i dopiero potem powiększasz drugą.

## 2. Co to dokładnie znaczy, że serwis Go jest *stateless*?

Serwis jest **bezstanowy (*stateless*)**, jeśli żądanie nr 1 użytkownika może trafić do Instancji `api-1`, a sekundę później żądanie nr 2 tego samego użytkownika może trafić do Instancji `api-2` — i odpowiedź będzie taka sama, nawet jeśli `api-1` została w międzyczasie wyłączona.

```mermaid
flowchart LR
    U["Klienci (Web / Mobile)"] --> LB["Load Balancer L7<br/>(Caddy / Envoy / HAProxy)"]
    LB --> A1["api-1 (Go, stateless)"]
    LB --> A2["api-2 (Go, stateless)"]
    LB --> A3["api-3 (Go, stateless)"]
    A1 & A2 & A3 --> REDIS[("Redis<br/>(sesje / rate limit)")]
    A1 & A2 & A3 --> PG[("PostgreSQL<br/>(trwały stan)")]
    A1 & A2 & A3 --> S3[("MinIO / S3<br/>(pliki)")]
```

Bezstanowy nie znaczy, że system nie ma stanu. Stan został przeniesiony w kilka miejsc na dole diagramu, które są przygotowane do jego przechowywania i o których wiesz, że trzeba je chronić. Trzy rzeczy, których **nie wolno** trzymać wyłącznie wewnątrz jednej instancji skalowanego serwisu:
1. **Sesji logowania w lokalnej mapie Go `map[string]Session`:** przenieś je do wspólnego Redisa / PostgreSQL albo do krótkotrwałego podpisanego tokenu JWT/PASETO. Nie potrzebujesz wtedy *sticky sessions*, czyli przypisania użytkownika do jednej instancji na load balancerze. Token ma swój koszt: działa do końca ważności, więc natychmiastowe wylogowanie i tak wymaga wspólnej listy unieważnień.
2. **Wgranych przez użytkownika plików na lokalnym dysku kontenera:** zapisuj je do zewnętrznego magazynu obiektowego (S3 / MinIO) lub współdzielonego wolumenu.
3. **Harmonogramów `cron` zaszytych na sztywno w funkcji `init()` każdej repliki:** jeśli `3` instancje `api` uruchomią o północy ten sam lokalny `time.Ticker`, każda faktura wyjdzie **3 razy**. Zadania cykliczne koordynuj przez kolejkę z `SKIP LOCKED` lub blokadę lidera.

**Blokada lidera** to umowa, że z kilku instancji tylko ta, która trzyma wspólną blokadę (np. w bazie), wykonuje zadanie. Wszystkie trzy problemy mają tę samą cechę: nie widać ich na laptopie z jedną instancją, a pojawiają się w dniu, w którym dokładasz drugą.

*(Uwaga: bezstanowy serwis **może** trzymać w lokalnym RAM-ie krótkotrwały cache tylko do odczytu, np. słownik przystanków z TTL 30 s — bo po restarcie dociągnie dane z bazy. Trzeba tylko zaakceptować, że przez czas TTL instancje mogą pokazywać różne wersje).*

**TTL** (*time to live*) to czas, po którym wpis w cache traci ważność.

## 3. Load Balancing L4 vs L7, `/readyz` vs `/healthz` i *Connection Draining*

**Load balancer** stoi przed instancjami, rozdziela między nie ruch i przestaje wysyłać żądania do tych, które nie odpowiadają. Algorytmy rozdzielania i wykrywanie instancji rozwija następny moduł. Numery L4 i L7 to warstwy modelu sieciowego OSI, na których działa:

- **Load Balancer L4 (warstwa transportowa TCP/UDP):** patrzy wyłącznie na adresy IP i porty, przesyłając pakiety z małym narzutem CPU. Nie widzi ścieżek URL, ciasteczek ani nagłówków HTTP.
- **Load Balancer L7 (warstwa aplikacji HTTP/gRPC, np. Caddy, Envoy, nginx):** terminuje TLS (odszyfrowuje połączenie), rozumie HTTP/2, kieruje `/api/v1/gps` do puli ingestu, a `/static/*` do plików, nakłada rate limiting i — jeśli go tak skonfigurujesz — ponawia `GET` na innym węźle, gdy backend zamknie połączenie.

Praktyczna różnica pojawia się przy HTTP/2 i gRPC. Klient otwiera jedno długie połączenie i przesyła nim wszystkie żądania, więc balancer L4 przypisze je w całości do jednej instancji. Balancer L7 widzi poszczególne żądania i może je rozdzielić.

Aby wdrożenie nowej wersji instancja po instancji (*rolling update*) nie urywało żądań, każda instancja Go potrzebuje dwóch osobnych sond i łagodnego zamykania:

1. **`/healthz` (*liveness*):** *„czy mój proces Go żyje i nie zawisł w deadlocku?”* — zwraca samo `200 OK` i **nie sprawdza bazy danych.** (Gdyby sprawdzało PostgreSQL, chwilowy restart bazy spowodowałby restart wszystkich instancji Go naraz).
2. **`/readyz` (*readiness*):** *„czy jestem gotowy przyjmować nowy ruch z Load Balancera?”* — tu sprawdzasz flagę zamykania `shuttingDown.Load()` i to, bez czego instancja nie obsłuży żadnego żądania, np. pulę połączeń z bazą. Baza jest jednak wspólna: gdy padnie, z ruchu wypadną wszystkie instancje jednocześnie i klient dostanie błąd z load balancera zamiast twojej odpowiedzi. Jeśli część funkcji działa bez bazy, nie uzależniaj od niej `/readyz`.
3. ***Connection draining* przy `SIGTERM`:** gdy kontener dostaje `SIGTERM`, przełącza `/readyz` na `503`, czeka, aż load balancer to zauważy (co najmniej tyle, ile trwa kilka jego sprawdzeń) i przestanie przysyłać **nowe** żądania, a potem wywołuje `http.Server.Shutdown(ctx)`, które pozwala dokończyć żądania w toku. `Shutdown` nie zamyka połączeń WebSocket ani na nie nie czeka — te trzeba zamknąć osobno.

**`SIGTERM`** to sygnał systemowy z prośbą o zakończenie. Obie sondy różnią się skutkiem porażki: nieudane `/healthz` zabija proces, a nieudane `/readyz` tylko chwilowo wyłącza go z ruchu. Limit czasu w `ctx` przy `Shutdown` musi być krótszy niż czas, po którym orkiestrator (program zarządzający kontenerami) zabije proces na siłę.

## Ćwiczenia

W obu zadaniach wyobraź sobie konkretny system w chwili, gdy działa więcej niż jedna instancja.

1. **Pułapka WebSocketów przy skalowaniu poziomym:** masz w zespole czat dyspozytorski na WebSocketach. Dyspozytor A jest podłączony połączeniem WS do instancji `api-1`, a Dyspozytor B do `api-2`. Gdy A wysyła wiadomość, `api-1` iteruje po swojej lokalnej mapie otwartych gniazd WS — i Dyspozytor B nic nie widzi. Jak zaprojektujesz rozgłaszanie między instancjami?
2. **Awaria przez złe `/healthz`:** serwis `bilety-api` w swoim endpoincie `/healthz` wykonuje ping do zewnętrznej bramki SMS. Bramka SMS ma 3-minutową awarię. Opisz krok po kroku, co stanie się z systemem, jeśli orkiestrator/systemd zabija kontenery po 3 nieudanych `/healthz`.

<details><summary>Rozwiązania referencyjne</summary>

1. Same otwarte gniazda TCP/WebSocket są przywiązane do konkretnej instancji, ale samo rozgłaszanie można wyprowadzić na zewnątrz: każda instancja `api-1..N` subskrybuje wspólny kanał Pub/Sub (np. Redis Pub/Sub, NATS lub PostgreSQL `LISTEN/NOTIFY`). Gdy `api-1` odbiera wiadomość od A, publikuje ją na szynę Pub/Sub, a każda instancja dostarcza ją do swoich klientów WS. Wymienione kanały nie przechowują wiadomości: klient rozłączony w chwili wysyłki jej nie dostanie, więc historię czatu trzeba zapisać w bazie i dosłać po ponownym połączeniu.

   **WebSocket** to stałe, dwukierunkowe połączenie, a ***Pub/Sub*** to model, w którym nadawca publikuje na kanale, nie wiedząc, kto słucha. *Sticky sessions* tu nie pomogą: rozmówcy i tak trafią na różne instancje.
2. Wszystkie instancje `bilety-api` zaczną jednocześnie zwracać błąd na `/healthz` i zostaną zabite oraz wpadną w pętlę restartów (*crash loop*), a sprzedaż biletów stanie — mimo że zakup biletu w aplikacji mógłby działać dalej bez SMS-a. Zależność, bez której główna funkcja działa, nie powinna wpływać ani na `/healthz`, ani na `/readyz`. Wystarczy metryka i alert.

   Restarty pogarszają sprawę także po powrocie bramki: instancje startują jednocześnie, z pustymi cache i od razu pod pełnym ruchem.

</details>

## Ściągawka

| Zasada / mechanizm | Wskazówka |
|---|---|
| *Scale Out* (poziomo) | Domyślny model dla bezstanowych serwisów Go (min. 2 instancje dla HA) |
| *Scale Up* (pionowo) + HA Standby | Najprostszy w utrzymaniu start dla głównej bazy relacyjnej |
| *Stateless service* | Sesje, trwałe pliki i koordynacja zadań cyklicznych poza procesem |
| `/healthz` vs `/readyz` | `/healthz` = tylko zdrowie samego procesu; `/readyz` = gotowość na przyjęcie ruchu z LB |
| *Connection draining* | Po `SIGTERM`: `/readyz → 503` → chwila dla LB → dokończenie aktywnych żądań `srv.Shutdown(ctx)` → exit |

## Podsumowanie

1. Projektuj serwisy aplikacyjne jako bezstanowe (*stateless*) od pierwszego dnia, natomiast stan trwały trzymaj w bazie skalowanej najpierw pionowo z repliką HA.
2. Nie ratuj sesji trzymanych w pamięci procesu przez *sticky sessions*: restart instancji i tak je skasuje.
3. Oddzielaj sondę życia (`/healthz`) od sondy gotowości (`/readyz`) i wdrażaj łagodny *connection draining*, aby restarty i wdrożenia nie urywały żądań.

<!-- nawigacja -->

---

**Poprzedni moduł:** [4. Metodyka projektowania systemu (krok po kroku)](04-metodyka-projektowania.md) · **Następny moduł:** [6. Load balancing i *service discovery*](06-load-balancing-discovery.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
