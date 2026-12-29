---
id: "2"
title: "Case Study: Czat grupowy i edytor kolaboracyjny real-time"
difficulty: "advanced"
section: "06-zaawansowane-case-studies"
prerequisites:
  - "05-glebokie-systemy-rozproszone/02-crdt-offline-first.md"
  - "05-glebokie-systemy-rozproszone/04-siec-transport-edge.md"
---

# 2. Case Study: Czat grupowy i edytor kolaboracyjny real-time

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [2. CRDT i architektura offline-first](../05-glebokie-systemy-rozproszone/02-crdt-offline-first.md), [4. Sieć, transport i Edge](../05-glebokie-systemy-rozproszone/04-siec-transport-edge.md)
- **Cele nauki:**
  1. Zaprojektować architekturę utrzymującą **miliony jednoczesnych połączeń WebSocket** poprzez oddzielenie stanowych bramek połączeń (*Connection Gateways*) od bezstanowej logiki biznesowej.
  2. Rozwiązać typowe problemy komunikatora: ***presence* (kto jest online)**, kolejność wiadomości i efektywny *fan-out* w dużych kanałach.
  3. Połączyć czat z **edytorem kolaboracyjnym real-time** (porównanie **CRDT vs OT**) oraz obsłużyć synchronizację po powrocie użytkownika z trybu *offline*.

---

W zwykłym API serwer odpowiada na żądanie i zapomina o kliencie. W komunikatorze (Slack, Discord) albo edytorze (Google Docs) musi sam wysłać nową wiadomość lub literę, więc utrzymuje otwarte połączenie z każdą osobą. Przy milionach połączeń trudne stają się rzeczy wcześniej niewidoczne: restart serwera, status „online” i dwie osoby zmieniające ten sam akapit.

**WebSocket** to połączenie, które po nawiązaniu pozostaje otwarte i pozwala obu stronom wysyłać dane w dowolnej chwili. ***Presence*** to informacja, kto jest teraz dostępny. **Fan-out** to rozesłanie jednej wiadomości do wielu odbiorców.

Najprostsze podejście to odpytywanie: każdy klient pyta co dwie sekundy, czy jest coś nowego. Przy pięciu milionach osób daje to `2,5 miliona` żądań na sekundę, w większości z odpowiedzią „nic”, a wiadomość i tak dociera z opóźnieniem. Stąd otwarte połączenia, a z nimi stan w serwerach, którego zwykłe API nie ma.

Moduł najpierw liczy, ile to połączeń, pamięci i ruchu. Potem rozdziela trzymanie połączeń od logiki, ustala kolejność wiadomości odporną na zgubione zdarzenia, porównuje dwa sposoby wspólnej edycji i kończy tym, co dzieje się, gdy setki tysięcy klientów wracają naraz.

## 1. Wymagania, NFR i szacunek skali

### Wymagania i NFR
- **Funkcje:** (1) czat 1:1 i grupowy (pokoje od 2 do 10 000 osób), (2) status *presence* (online/offline/pisze...), (3) wspólna edycja dokumentów w czasie rzeczywistym (do 100 jednoczesnych edytorów na dokument), (4) praca *offline* i automatyczna synchronizacja po powrocie sieci.
- **NFR:** `5 000 000` jednoczesnych połączeń WebSocket; czas dostarczenia wiadomości / znaku w obrębie regionu `p99 < 150 ms`; brak utraty wysłanych wiadomości po potwierdzeniu; odporność na *reconnect storm* po restarcie bramki.

### Szacunek na serwetce (*Back-of-the-Envelope*)
- **Połączenia WebSocket:** `5 000 000` jednoczesnych gniazd TCP. Załóżmy **`15–20 KB` RAM** na połączenie (bufory jądra, TLS, gorutyna i stan aplikacji). To wartość do zmierzenia na własnym serwisie: przy dwóch gorutynach i dużych buforach na połączenie bywa kilka razy większa.
  - `250 000` połączeń zajmie więc ok. `5 GB`. Sama pamięć maszyny z `64 GB` pozwoliłaby na więcej, ale przyjmujemy **`200 000–300 000` połączeń** na instancję. Ograniczają nas procesor (szyfrowanie i rozsyłanie), nagły wzrost buforów u wolnych odbiorców i to, ile osób straci połączenie po awarii jednej maszyny. Trzeba też podnieść `ulimit -n`, czyli systemowy limit otwartych plików, bo każde gniazdo się do niego liczy.
  - Potrzebujesz więc **`~20–25` instancji bramki WebSocket** (plus zapas HA na przejęcie ruchu podczas wdrożeń).
- **Ruch wiadomości czatu:** `100 000` wiadomości/s średnio (`300 000/s` w szczycie), średnio `200 B` = `20 MB/s` zapisu, w szczycie `60 MB/s`. Są to prawie same dopisania, z którymi dobrze radzi sobie silnik **LSM-Tree** (np. ScyllaDB/Cassandra). Partycjonowany PostgreSQL wystarczy przy mniejszym ruchu.

Obie liczby kształtują architekturę. Pięć milionów połączeń po `15–20 KB` to `75–100 GB` samego stanu połączeń, więc musi się on rozłożyć na wiele maszyn, a któraś z nich będzie zawsze w trakcie restartu. Z kolei `20 MB/s` wiadomości to ok. `1,7 TB` dziennie i ponad `600 TB` rocznie przed replikacją. To przesądza o magazynie, który skaluje się przez dokładanie węzłów, oraz o potrzebie ustalenia, jak długo trzymać historię.

## 2. Architektura C2: stanowe bramki WebSocket vs bezstanowy backend

**Logika biznesowa (zapis do bazy, uprawnienia, powiadomienia) działa w innym procesie niż ten, który trzyma 250 000 otwartych gniazd WebSocket.** Inaczej każda drobna poprawka wymagałaby restartu bramek, czyli zerwania wszystkich połączeń i fali ponownych prób (*reconnect storm*).

```mermaid
flowchart LR
    CLI["5 mln Klientów<br/>(Web / Desktop / Mobile)"] -- "WebSocket / TLS" --> GW["Stanowe Bramki WS<br/>[25x Go, tylko routing]"]
    GW -- "gRPC (bezstanowo)" --> MSG["Chat & Sync Service<br/>[Go, stateless]"]
    GW <-- "Pub/Sub na temat<br/>channel:{id} / user:{id}" --> BUS["NATS / Redis PubSub<br/>(Routing warstwy live)"]

    MSG -- "Zapis wiadomości<br/>(LSM-Tree / PG)" --> DB[("Magazyn Wiadomości<br/>(partycja: channel_id, seq)")]
    MSG -- "Heartbeat TTL 35s" --> PRES[("Redis<br/>(Presence + Registry)")]
    MSG -- "Delty CRDT +<br/>migawki dokumentu" --> DOC["Collab Engine<br/>[Go / Yjs-CRDT<br/>+ S3 snapshots]"]
```

**Stanowy** komponent pamięta coś między żądaniami, tu otwarte gniazda, więc nie da się go wymienić bez skutków dla klientów. Bramka powinna robić możliwie mało, bo im prostsza, tym rzadziej trzeba ją wdrażać. Uprawnienia sprawdzaj jednak także przy subskrypcji kanału, nie tylko przy zapisie wiadomości.

### Jak to działa: dostarczanie wiadomości i kolejność

1. **Routing do właściwej bramki:** każda bramka WS subskrybuje w NATS tematy odpowiadające aktywnie podłączonym użytkownikom (`user:{id}`) lub dużym kanałom (`channel:{id}`). Gdy użytkownik A wysyła wiadomość, `Chat Service` zapisuje ją trwale w bazie, nadaje jej **kolejny numer w kanale** (`seq`) i publikuje na NATS. Bramki, do których są podłączeni odbiorcy, wysyłają ramkę przez otwarty WebSocket.
   Pub/Sub nie gwarantuje dostarczenia: bramka rozłączona przez sekundę traci zdarzenia. Dlatego `seq` rośnie o `1`, bez dziur. Klient, który po `41` dostał `43`, wie, że brakuje `42`, i pobiera ją z bazy. `UUIDv7` i `Snowflake` porządkują wiadomości w przybliżeniu, ale luki nie pokażą. (To identyfikatory zaczynające się od znacznika czasu, nadawane bez wspólnego licznika).
2. **Kolejność wiadomości:** nie polegaj na czasie z telefonu nadawcy. Kolejność w obrębie jednego kanału wyznacza wyłącznie `seq` nadany przez serwer (np. przez partycjonowanego aktora / pojedynczego lidera kanału w NATS/Kafka).

   Klient może wysłać wiadomość i nie dostać potwierdzenia, więc wyśle ją ponownie. Nadaj jej identyfikator po stronie klienta i ustaw na nim więz unikalności w kanale, inaczej po każdym zaniku sieci pojawią się duplikaty.

3. **Status *Presence* bez zalewania sieci:** rozsyłanie każdej zmiany „User X jest online” do 10 000 członków firmy dałoby 10 000 wiadomości na jedno otwarcie laptopa. Zamiast tego:
   - klient wysyła lekki heartbeat co `15 s` odświeżający klucz `presence:{user_id}` w Redisie z `TTL = 35 s` (dwa okresy i mały zapas). Przy 5 mln osób to ok. `330 000` zapisów na sekundę, więc klucze trzeba rozłożyć na kilka węzłów Redisa, a bramka powinna wysyłać je paczkami,
   - **lazy fan-out:** klient subskrybuje status *presence* **wyłącznie** dla osób aktualnie widocznych na ekranie (np. 30 osób z listy bocznej), a dla kanałów > 500 osób pokazuje się tylko licznik osób online.

Nie rozsyła się też kopii każdej wiadomości do skrzynki każdego odbiorcy (*fan-out-on-write*). W pokoju z `10 000` osób jedna wiadomość oznaczałaby `10 000` zapisów. Wiadomość zapisuje się raz w kanale, a dla każdej osoby tylko numer ostatnio przeczytanej. Licznik nieprzeczytanych to różnica między ostatnim `seq` kanału a tym numerem, liczona przy odczycie. Cena: ekran z setką kanałów wymaga stu takich porównań, więc ostatnie numery warto trzymać w cache'u.

## 3. Edytor kolaboracyjny: CRDT vs OT (*Operational Transformation*)

Wspólna edycja dokumentu wymaga rozstrzygania równoczesnych zmian (User A wstawia znak na pozycji 5 w tej samej milisekundzie, w której User B usuwa znak na pozycji 2). Są dwie główne rodziny algorytmów:

| Cecha | **OT (*Operational Transformation*)** (Google Docs) | **CRDT** (Yjs, Automerge, Loro) |
|---|---|---|
| **Rola serwera** | Wymaga **centralnego serwera** ustalającego globalną kolejność operacji i transformującego indeksy | **Bez lidera** — każda replika scala delty deterministycznie lokalnie |
| **Praca *offline*** | Trudna (długie rozbieżności wymagają skomplikowanych transformacji) | **Naturalna** (moduł 2 części 5) |
| **Narzut pamięci** | Niski (tekst + bufor ostatnich operacji) | Wyższy (*tombstones* i metadane znaków — łagodzone przez kompresję bloków RLE) |
| **Złożoność implementacji** | Bardzo trudna poprawność przy wielu operacjach (formatowanie, tabele) | Trudna, ale dostępne są gotowe biblioteki |

**OT** przekształca operację przed zastosowaniem: jeśli ktoś wcześniej wstawił znak przed twoją pozycją, twój numer pozycji trzeba przesunąć o jeden. **CRDT** (moduł 2 części 5) unika tego, bo każdy znak ma stały identyfikator. Ceną jest to, że usunięty znak zostaje w strukturze jako znacznik (*tombstone*), bo inna replika może się jeszcze do niego odwoływać. **RLE** (*run-length encoding*) zapisuje ciąg kolejnych znaków jednego autora jako jeden blok, co ten narzut mocno zmniejsza.

Najprostsza możliwość, zapisywanie całego dokumentu z regułą „ostatni zapis wygrywa”, odpada od razu: przy 100 osobach piszących jednocześnie praca wszystkich poza ostatnią znikałaby bez śladu. Blokowanie akapitu dla jednej osoby chroniłoby przed tym, ale nie działa bez sieci, bo nie ma kogo zapytać o blokadę.

Istnieją też rozwiązania pośrednie. Figma opisuje swój system jako inspirowany CRDT, ale z centralnym serwerem, który rozstrzyga konflikty na poziomie pojedynczych właściwości obiektu. Jeśli serwer i tak jest zawsze w pętli, prostszy model bywa wystarczający.

**Decyzja:** ponieważ wymagamy pracy *offline*, wybieramy **CRDT (Delta-State / Yjs-style)**:
- Podczas aktywnej sesji dokument jest trzymany w pamięci jednego „właściciela sesji” (`Collab Engine`, przypisanego przez *consistent hashing* po `doc_id`), który rozsyła małe binarne delty CRDT do pozostałych edytorów. Jeśli podczas zmiany liczby instancji dokument na chwilę ma dwóch właścicieli, CRDT i tak pozwoli scalić ich stany. ***Consistent hashing*** to przydział dokumentów do instancji, przy którym zmiana ich liczby przenosi tylko niewielką część dokumentów.
- Co `5 s` (lub przy zamykaniu sesji) serwer zapisuje skompaktowaną migawkę na S3/PostgreSQL. Same migawki oznaczałyby utratę do 5 sekund pracy po awarii, dlatego każda delta trafia najpierw do trwałego logu, a dopiero potem klient dostaje potwierdzenie.

## 4. Synchronizacja po powrocie z *offline* i *reconnect storm*

1. **Powrót z *offline*:**
   - **Czat:** klient zna swój ostatni `last_seen_seq` dla każdego kanału i odpytuje `GET /channels/{id}/messages?after_seq=4120` (paginacja keyset).
   - **Dokument CRDT:** klient wysyła swój **wektor stanu (*state vector*)** — kompaktową mapę ostatnich znanych operacji z każdej repliki. Serwer odsyła brakujące delty, a klient wysyła edycje z trybu offline. Obie strony dochodzą do tego samego dokumentu. Nie znaczy to, że wynik ma sens: jeśli dwie osoby przepisały to samo zdanie, zostaną obie wersje obok siebie. Po dłuższej pracy offline pokaż zmiany do przejrzenia.
2. **Ochrona przed *reconnect storm*:** jeśli jedna z 25 bramek WS ulegnie awarii, `200 000` klientów prawie jednocześnie spróbuje połączyć się ponownie i pobrać zaległe wiadomości. Potrzebny jest **wykładniczy backoff z *Full Jitter*** po stronie klienta, czyli przerwy z losowym rozrzutem, których górna granica rośnie po każdej nieudanej próbie (losowe opóźnienie `0–15 s` daje ok. `13 000` połączeń na sekundę na wszystkie pozostałe bramki). Historia nie powinna być częścią nawiązania połączenia: klient pobiera najpierw aktywny kanał, a resztę w tle. Przy planowanym wdrożeniu bramka zamyka połączenia stopniowo.

## Ćwiczenia

W obu zadaniach policz, ile zapisów powstaje z jednej wiadomości.

1. **Kanał większy, niż zakładały wymagania (50 000 użytkowników):** pokoje miały mieć do 10 000 osób, a firma prosi o kanał ogłoszeń dla wszystkich 50 000 pracowników. Gdyby serwis czatu wysyłał 50 000 osobnych wpisów `user:{id}` do bazy i NATS przy każdej wiadomości, co stałoby się z latencją? Jak zoptymalizujesz *fan-out* dla tak dużych kanałów?
2. **Odczyt nieprzeczytanych (*unread badge*):** użytkownik należy do 80 kanałów. Czy przy każdej nowej wiadomości w kanale aktualizujesz osobny licznik w tabeli dla wszystkich członków kanału?

<details><summary>Rozwiązania referencyjne</summary>

1. *Fan-out-on-write* dla 50 000 odbiorców wygenerowałby `50 000` zapisów na 1 wiadomość (zator w bazie i brokerze). Dla dużych kanałów stosuje się **hybrydowy *fan-out***: (a) w bazie zapisujesz wiadomość **tylko raz** w partycji `channel_id`, (b) w warstwie *live* (NATS) publikujesz **1 zdarzenie** na temat `channel:{id}` — każda z 25 bramek WS dostaje je raz i lokalnie rozsyła do swoich podłączonych gniazd TCP. Powiadomienia Push dla osób offline wysyła się z opóźnieniem/agregacją lub tylko przy wzmiankach (`@user`).

   Ogólna zasada: przy rozsyłaniu przy zapisie płacisz za każdego odbiorcę, także tego, który nigdy nie przeczyta, a przy zbieraniu przy odczycie płacisz dopiero, gdy ktoś zajrzy. Dlatego dla małych rozmów i wielkich kanałów wybiera się różne warianty.

2. **Nie.** Zamiast utrzymywać i inkrementować tysiące liczników przy każdym zapisie, przechowuj dla każdego użytkownika lekką mapę `{channel_id: last_read_seq}` oraz dla każdego kanału pojedynczą wartość `latest_seq` (w Redisie). Liczba nieprzeczytanych w kanale to `latest_seq - last_read_seq`, wyliczane przy odczycie. Działa to tylko dla `seq` bez dziur i liczy także wiadomości własne oraz usunięte. Wzmianki (`@user`) wymagają osobnego licznika, ale dotyczą niewielu osób, więc zapis jest tani.

   `last_read_seq` aktualizuj rzadko, np. po zatrzymaniu przewijania, a nie po każdej wiadomości. Trzymaj ją też trwale, bo po utracie Redisa wszyscy zobaczyliby tysiące nieprzeczytanych.

</details>

## Ściągawka

| Problem | Rozwiązanie |
|---|---|
| `5 mln` otwartych WebSocketów | Oddzielone stanowe bramki WS (Go) od bezstanowego backendu i warstwy Pub/Sub (NATS) |
| *Presence* (kto jest online) | Heartbeat z `TTL` w Redisie + *lazy fan-out* tylko dla widocznych kontaktów |
| Edycja kolaboracyjna + *offline* | **CRDT** (kompresja RLE, *state vector* do synchronizacji delt) + okresowe migawki |
| Duże kanały (10k+ osób) | 1 zapis per kanał + 1 publikacja na temat `channel:{id}` (bramki robią lokalny fan-out) |
| Restart bramki WS | Backoff z *Full Jitter* po stronie klienta + leniwe dociąganie historii aktywnego kanału |

## Podsumowanie

1. Rozdzielenie stanowych bramek WebSocket od bezstanowych usług domenowych pozwala skalować połączenia niezależnie i wdrażać kod biznesowy bez zrywania sesji klientów.
2. W czatach unikaj *fan-out-on-write* dla dużych pokoi i liczników nieprzeczytanych — opieraj stan na numerach `seq` bez dziur per kanał i subskrypcjach tematów kanałowych na bramkach.
3. Dla edytorów wspierających tryb *offline* CRDT nie wymaga centralnego transformowania indeksów (OT) i pozwala na deterministyczną synchronizację za pomocą wektorów stanu.

<!-- nawigacja -->

---

**Poprzedni moduł:** [1. Case Study: System płatniczy i księga główna (*Double-Entry Ledger*)](01-ksiega-glowna-platnosci.md) · **Następny moduł:** [3. Case Study: Rozproszony Rate Limiter i API Gateway](03-rozproszony-rate-limiter.md) · [Spis treści](../README.md#część-6-zaawansowane-case-studies)
