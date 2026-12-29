---
id: "1"
title: "Case Study: System Informacji Pasażerskiej (SIP) real-time"
difficulty: "advanced"
section: "04-case-studies"
prerequisites:
  - "03-architektura/13-team-lead-do-architekta.md"
---

# 1. Case Study: System Informacji Pasażerskiej (SIP) real-time

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** części 1–3 tego tutorialu
- **Cele nauki:**
  1. Przejść przez 5 kroków projektu systemu **SIP czasu rzeczywistego** dla dużej aglomeracji (3 000 pojazdów, 2 500 tablic LED/LCD, 300 000 pasażerów).
  2. Rozdzielić trzy różne strumienie danych: **statyczny rozkład jazdy (PostgreSQL + PostGIS)**, **ulotny stan bieżący (RAM / Redis + NATS)** oraz **wieloletnią historię GPS (ClickHouse)**.
  3. Zaprojektować odporność na utratę sygnału GSM w tunelu, przestawione pakiety, *reconnect storm* oraz pełną degradację do rozkładu teoretycznego.

---

Autobus `BUS-102` stoi w korku na Alejach Jerozolimskich. Odbiornik GPS wysyła jego pozycję, a w ciągu **5 sekund** tablica LED na przystanku 3 kilometry dalej i aplikacja w telefonie pasażera powinny zmienić napis `za 4 min` na `za 7 min`. W tym module projektujemy system, który to robi, w pięciu krokach z pierwszej części tutorialu.

Kilka pojęć na start. **Telemetria** to dane wysyłane automatycznie przez urządzenie, tu pozycja pojazdu. **Wariant** to konkretny przebieg linii (kolejność przystanków w jedną stronę), **kurs** to jeden przejazd według wariantu, a **brygada** to praca jednego pojazdu w ciągu dnia, złożona z wielu kursów. **Słupek** to pojedyncze stanowisko przystankowe, a **ETA** to przewidywany czas przyjazdu.

Czytaj każde studium aktywnie: po wymaganiach spróbuj sam naszkicować rozwiązanie, a dopiero potem porównaj. Poniższy projekt nie jest jedynym poprawnym. Ważniejsze od wybranych narzędzi jest to, z której liczby lub wymagania wynika każda decyzja.

Pierwszy pomysł zwykle wygląda tak: pojazdy zapisują pozycje do bazy, a każda tablica i każdy telefon pytają o najnowszą i liczą czas przyjazdu. Działa to dla jednej linii w testach. Dla całego miasta te same obliczenia powtarzają się przy każdym odczycie, a odczytów przybywa akurat wtedy, gdy coś się psuje i wszyscy sprawdzają telefon. Osobnym kłopotem są dane, które kłamią: modem traci zasięg, zegar w pojeździe się rozjeżdża, ramki przychodzą w złej kolejności.

Dlatego projekt prowadzi od wymagań przez liczby do architektury, a potem do awarii. Szacunek pokaże, jak mały jest gorący stan całego miasta. Z tego wynika, że gotową odpowiedź można policzyć raz, przy zapisie, i trzymać w pamięci. Ostatni krok sprawdza, co pasażer zobaczy, gdy któryś element przestanie działać.

## 1. Krok 1 i 2: Wymagania, NFR oraz szacunek skali

### Zakres funkcjonalny i NFR
- **Funkcje:** (1) odbiór telemetrii GPS z pojazdów co `5 s`, (2) dopasowanie pozycji do trasy wariantu (*map-matching*) i wyliczenie prognozy przyjazdu (ETA) na kolejne przystanki kursu, (3) zasilanie tablic przystankowych LED/LCD oraz aplikacji Web/Mobile, (4) archiwum przejazdów do rozliczeń punktualności SLA z przewoźnikami (3 lata).
- **NFR:** latencja *end-to-end* (od wysłania GPS do ekranu tablicy) **`p95 < 5 s`** (pojazd nadaje co `5 s`, więc sama pozycja może być o tyle starsza); odczyt tabliczki przystanku z API **`p99 < 50 ms`**; dostępność informacji przystankowej **`SLO 99,95%`** (model **`AP`** z degradacją do rozkładu statycznego); uwierzytelnianie pojazdów przez **mTLS**.

### Szacunek na serwetce (*Back-of-the-Envelope*)
- **Zapis GPS:** `3 000` pojazdów / `5 s` = **`600 msg/s`** średnio w szczycie komunikacyjnym; po wyjeździe z zaniku sieci GSM pik `3×` = **`1 800 msg/s`** (`~450 KB/s`). Rocznie `~34,5 mln × 365 ≈ 12,6 mld` rekordów (surowe `~3,1 TB/rok`, w ClickHouse, przy założeniu kompresji ok. `9×`, **`~350 GB/rok`**).
- **Gorący stan *live* w pamięci RAM:** `3 000` pojazdów × `512 B` = **`1,5 MB`**; gotowe listy najbliższych odjazdów dla wszystkich `7 000` słupków w mieście × `2 KB` = **`14 MB RAM`**.
- **Odczyt:** `2 500` tablic + `75 000` pasażerów w godzinie szczytu ≈ **`1 300–3 000 RPS`** odczytów + aktywne strumienie SSE.

Roczny wolumen zakłada ok. 16 godzin takiego ruchu na dobę (`600 × 57 600 ≈ 34,5 mln`), bo w nocy jeździ niewiele pojazdów. **Map-matching** z zakresu funkcji to przypisanie zaszumionej pozycji GPS do właściwego miejsca na trasie. **`p95 < 5 s`** znaczy, że 95% pomiarów ma dojść na ekran w tym czasie.

Te liczby mówią też, czego nie trzeba. Strumień rzędu `450 KB/s` i stan liczony w megabajtach nie wymagają dużego klastra: trudność leży w świeżości danych i w awariach, nie w objętości. Odczytów jest od dwóch do pięciu razy więcej niż zapisów z GPS, co przemawia za liczeniem tablicy w chwili nadejścia pozycji. Archiwum rośnie natomiast o miliardy wierszy rocznie i służy zupełnie innym zapytaniom, więc trafia do osobnego magazynu.

## 2. Krok 3 i 4: Kontrakty, model danych i architektura C2

Wniosek z liczb: bieżący stan całego miasta (`~16 MB`) mieści się w pamięci, więc **pytania pasażerów i tablic o odjazdy nie muszą trafiać do bazy SQL**. PostgreSQL przechowuje rozkłady, a wynik obliczeń leży w Redisie:

```mermaid
flowchart LR
    VEH["3 000 Pojazdów<br/>(modem GPS, mTLS)"] -- "Protobuf / HTTP2<br/>lub TCP (600-1800/s)" --> ING["GPS Ingest Service<br/>[Go, stateless]"]
    ING -- "Publikuje klucz=pojazd_id" --> NATS["NATS JetStream<br/>(bufor strumienia GPS)"]

    NATS -- "Grupa A: live" --> ETA["Silnik Map-Matching & ETA<br/>[Go, graf tras w RAM]"]
    NATS -- "Grupa B: batch co 1 s<br/>(1000-5000 wierszy)" --> CH[("ClickHouse<br/>(archiwum GPS 3 lata)")]

    PG[("PostgreSQL 17 + PostGIS<br/>(Source of Truth: rozkłady,<br/>warianty, wersje, komunikaty)")] -- "Ładuje aktywny rozkład<br/>+ sygnał NOTIFY przy zmianie" --> ETA
    PG -- "Rozkład bazowy + alerty" --> BFF

    ETA -- "SET stop:{id}:live (TTL 45s)<br/>+ Pub/Sub delta" --> RED[("Redis 7<br/>(bieżące tabliczki + Pub/Sub)")]
    RED --> BFF["Serwis Tablic & BFF<br/>[Go + singleflight + CDN 2s]"]
    BFF -- "SSE / lekki polling z ETag" --> CLIENTS["2 500 Tablic LED<br/>& Aplikacje Pasażerów"]
```

Jak czytać diagram: z **NATS JetStream** korzystają dwie niezależne grupy odbiorców, więc wolny zapis archiwum nie opóźnia prognoz. Silnik ETA zapisuje w Redisie gotową tabliczkę, więc praca wykonuje się raz przy zmianie, a nie przy każdym odczycie. Cena: dla przystanku, którego nikt nie ogląda, też ją liczysz. PostgreSQL nie leży na ścieżce pojedynczego odczytu, więc jego krótka niedostępność nie gasi tablic.

Warto wiedzieć, co odrzucono i dlaczego. Zapis każdej pozycji do PostgreSQL i liczenie prognozy przy odczycie byłyby prostsze, ale każdy z tysięcy odczytów powtarzałby tę samą pracę, a baza z rozkładami dzieliłaby los potoku GPS. Bez brokera serwis przyjmujący ramki musiałby sam wołać silnik ETA i archiwum, więc restart któregoś z nich oznaczałby utratę danych albo wstrzymanie odbioru. Po stronie klientów wystarcza **SSE** lub odpytywanie z `ETag`, bo tablica tylko odbiera. WebSocket przydałby się, gdyby klient miał coś stale wysyłać.

Nazwy z diagramu:
- **NATS JetStream** to broker, który zapisuje wiadomości na dysku, więc odbiorca po przerwie czyta od miejsca, w którym skończył. **Grupa** to niezależny odbiorca z własną pozycją w tym strumieniu.
- **ClickHouse** to baza kolumnowa do analiz. Przyjmuje dane dużymi paczkami, a nie po jednym wierszu.
- **Protobuf** to zwarty binarny format wiadomości o ustalonym schemacie, ważny przy modemach z ograniczonym łączem.
- **`singleflight`** to mechanizm w Go, który z wielu jednoczesnych pytań o ten sam klucz wykonuje jedno i rozdaje wynik wszystkim czekającym.
- **CDN 2s** i **`s-maxage=2`** znaczą, że współdzielony cache na brzegu może przez 2 sekundy oddawać tę samą odpowiedź.

## 3. Krok 5: Deep Dive — wąskie gardła, błędy GPS i scenariusze awarii

1. **Przestawione i zduplikowane pakiety GPS (*Out-of-Order*):**
   Modem komórkowy potrafi przysłać zaległą ramkę sprzed 20 sekund *po* świeżej ramce. Zdarzenia jednego pojazdu muszą trafiać do tej samej instancji silnika ETA. JetStream nie robi tego sam: trzeba podzielić tematy na partycje po `pojazd_id` (*subject mapping*) i każdej przypisać jednego odbiorcę. Wtedy silnik może trzymać w pamięci `lastSeenTimestamp[pojazdID]`:
   - ramka z `device_ts <= lastSeenTimestamp` **nie nadpisuje** bieżącej pozycji *live* na mapie i tablicach (trafia tylko do archiwum w ClickHouse),
   - ramka ze stemplem z przyszłości (`> server_now + 30s` — rozregulowany zegar modemu) jest odrzucana i zgłaszana do diagnostyki taboru. Gdyby ją przyjąć, `lastSeenTimestamp` przeskoczyłby w przyszłość i silnik ignorowałby wszystkie następne, poprawne ramki tego pojazdu.
2. **Co się dzieje, gdy autobus wjeżdża do tunelu na 3 minuty?**
   Każda prognoza w Redisie ma krótki czas życia (na diagramie `45 s`) i znacznik `last_gps_at`. Bez tego tablica pokazywałaby „za 1 min” przez całe 3 minuty. Po przekroczeniu progu `Serwis Tablic` wraca do czasu rozkładowego i oznacza kurs symbolem braku GPS. Dla znanych tuneli silnik może przez ten czas szacować pozycję ze średniej prędkości na odcinku. TTL musi być dłuższy niż kilka okresów nadawania, żeby pojedyncza zgubiona ramka nie zmieniała ekranu.
3. **Pełna *Graceful Degradation* przy awarii NATS / Redisa / Silnika ETA:**
   `Serwis Tablic & BFF` trzyma w lokalnej pamięci RAM Go aktualny dzienny rozkład statyczny z PostgreSQL (`~40 MB`). Jeśli warstwa *real-time* (Redis/ETA) przestanie działać, serwis **od razu odpowiada z rozkładu planowego** i dołącza ostatnio pobrane komunikaty dyspozytora. Żeby przełączenie było szybkie, odczyt z Redisa potrzebuje krótkiego timeoutu i circuit breakera. Same tablice też powinny mieć zapisany rozkład na wypadek utraty łączności.
4. **Ochrona przed szturmem 300 000 pasażerów podczas śnieżycy:**
   Na endpointach `GET /api/v1/stops/{code}/departures` ustawiamy `Cache-Control: public, s-maxage=2` na brzegu Caddy/CDN oraz `singleflight.Group` w Go. Gdy 20 000 osób odświeża Dworzec Centralny co sekundę, do aplikacji dociera ok. **1 zapytanie na 2 sekundy** z każdego węzła brzegowego. Strumieni SSE taki cache nie obejmuje. Ich kosztem jest liczba otwartych połączeń i jednoczesne łączenie się ponownie po restarcie, dlatego klient losuje opóźnienie.

## Ćwiczenia

W obu zadaniach prześledź, skąd silnik bierze informację i jak długo może być nieaktualna.

1. **Skok opóźnienia na dalszych przystankach (*Delay Propagation*):** autobus `175` ma teraz `+8 minut` opóźnienia na przystanku nr 3, ale w rozkładzie na pętli końcowej ma 15 minut postoju wyrównawczego przed kursem powrotnym. Co pokazałby algorytm dodający `+8 min` do wszystkich kolejnych kursów tej brygady?
2. **Aktualizacja rozkładu w locie:** dyspozytor publikuje awaryjny objazd linii `175` w PostgreSQL. Jak informacja o nowej geometrii wariantu trafia do `Silnika ETA` trzymającego graf w pamięci RAM bez restartowania kontenerów?

<details><summary>Rozwiązania referencyjne</summary>

1. Pokazałby opóźnienie kursu powrotnego, którego najpewniej nie będzie. Postój trwa 15 minut, a na pętli potrzeba np. `5` minut na sam obrót, więc zostaje `10` minut zapasu: `max(0, 8 - (15 - 5)) = 0 min`. Gdyby obrót wymagał `10` minut, zostałyby `3` minuty opóźnienia. Dlatego silnik ETA propaguje opóźnienie przez czasy przejazdu odcinków i odejmuje zapas postojów technologicznych.

   **Zapas** to różnica między czasem postoju w rozkładzie a minimalnym czasem potrzebnym na obsługę pętli. Minimum nie wynika z samego rozkładu: ustala je przewoźnik, więc powinno być daną w systemie, a nie stałą w kodzie.

2. Publikacja objazdu zapisuje w jednej transakcji SQL zmianę wariantu oraz rekord w `sip.outbox` + `pg_notify`. Worker publikuje zdarzenie `WariantZmieniono` na NATS, a wszystkie instancje `Silnika ETA` pobierają nowy wariant z PostgreSQL i podmieniają wskaźnik (`atomic.Pointer[ScheduleGraph]`) bez przerywania pracy. Instancja, która akurat była rozłączona, mogłaby przegapić zdarzenie, więc dodatkowo co minutę porównuje numer wersji z bazą.

   Nowy graf buduj w całości obok starego i podmień dopiero po walidacji. Jeśli wczytanie się nie uda, silnik dalej pracuje na starej wersji i zgłasza błąd. `pg_notify` sam nie przechowuje powiadomień dla rozłączonych, dlatego trwałość daje dopiero wiersz w `outbox`.

</details>

## Ściągawka

| Ścieżka w SIP | Magazyn danych | Dlaczego ten wybór? |
|---|---|---|
| Rozkłady, przystanki, wersje, alerty | **PostgreSQL 17 + PostGIS** | Transakcje ACID, `daterange` + `EXCLUDE`, geometria `GiST` |
| Strumień wejściowy GPS + bufor pików | **NATS JetStream** (partycja po `pojazd_id`) | Trwały bufor, kolejność per pojazd (po skonfigurowaniu partycji), osobni konsumenci *live* i *OLAP* |
| Stan bieżący odjazdów (`~16 MB`) | **Redis 7 + L1 RAM w Go** | Odczyt `< 1 ms`, automatyczne wygasanie `TTL`, bez zapytań do bazy SQL |
| Historia GPS 3 lata (`12,6 mld` wierszy/rok) | **ClickHouse** (batch co 1 s) | Kompresja kolumnowa i szybkie agregacje dla raportów SLA |

## Podsumowanie

1. Podstawą projektu jest **rozdzielenie danych według tempa zmian**: wolno zmienianego źródła prawdy rozkładów (PostgreSQL), stanu bieżącego w RAM/Redisie oraz archiwum zapisywanego paczkami (ClickHouse).
2. Dzięki `s-maxage=2` i `singleflight` wzrost liczby pasażerów podczas awarii prawie nie zwiększa ruchu do aplikacji, a bazy nie obciąża wcale.
3. Dzięki lokalnej kopii rozkładu teoretycznego system zachowuje użyteczność (*graceful degradation*) nawet podczas awarii całego potoku telemetrii GPS.

<!-- nawigacja -->

---

**Poprzednia część:** [3. Architektura i rola Architekta](../03-architektura/13-team-lead-do-architekta.md) · **Następny moduł:** [2. Case Study: System sprzedaży biletów i rezerwacji](02-bilety-rezerwacje.md) · [Spis treści](../README.md#część-4-case-studies)
