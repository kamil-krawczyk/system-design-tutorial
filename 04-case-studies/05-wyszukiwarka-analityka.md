---
id: "5"
title: "Case Study: Wyszukiwarka połączeń i analityka floty"
difficulty: "advanced"
section: "04-case-studies"
prerequisites:
  - "04-case-studies/04-rozproszony-scheduler.md"
---

# 5. Case Study: Wyszukiwarka połączeń i analityka floty

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [4. Case Study: Rozproszony scheduler i import rozkładów](04-rozproszony-scheduler.md)
- **Cele nauki:**
  1. Zaprojektować **wyszukiwarkę połączeń z przesiadkami „z punktu A do punktu B”** (`p99 < 40 ms`), i zrozumieć, dlaczego algorytm **RAPTOR w pamięci procesu Go** nadaje się do tego lepiej niż rekurencyjne zapytania SQL.
  2. Podmieniać bez przestoju graf rozkładu w pamięci Go za pomocą `atomic.Pointer` i łączyć go z bieżącymi opóźnieniami.
  3. Oddzielić wieloletnie raporty analityczne (**OLAP / ClickHouse**) od bazy transakcyjnej (**OLTP / PostgreSQL**).

---

Ten moduł dotyczy dwóch pytań, które wymagają najwięcej obliczeń:
1. **Pasażer (1 500 razy na sekundę, budżet `< 40 ms`):** *„Jest 08:13, stoję pod Halą Mirowską i chcę jak najszybciej dotrzeć na Służewiec z maksymalnie 2 przesiadkami, uwzględniając przejścia piesze i dzisiejsze opóźnienia tramwajów.”*
2. **Zarząd Transportu Miejskiego (raporty miesięczne i kwartalne):** *„Pokaż rozkład percentyla `p90` opóźnień wszystkich 350 linii w rozbiciu na godziny szczytu i przewoźników na podstawie 3 miliardów pomiarów GPS z ostatniego kwartału.”*

Główna baza PostgreSQL nie obsłuży obu naraz obok sprzedaży biletów. Dla każdego pytania budujemy więc osobny model odczytu, wyliczany z danych źródłowych (*Derived Read Model*).

**OLTP** (*online transaction processing*) to wiele krótkich operacji na pojedynczych wierszach, a **OLAP** (*online analytical processing*) to nieliczne zapytania przeglądające ogromne zbiory. **Model odczytu** to kopia danych ułożona pod konkretne pytanie, którą można zbudować od nowa ze źródła.

Oba pytania mają przeciwne profile. Pierwsze jest małe, częste i ma ścisły budżet czasu, drugie rzadkie i przegląda miliardy wierszy. Jeśli obsłuży je jeden silnik obok zakupów, kwartalny raport uruchomiony w godzinach szczytu spowolni sprzedaż, a wyszukiwarka odpytująca tabele rozkładu nie zmieści się w budżecie. Moduł ma dwie części. W części A graf połączeń ląduje w pamięci serwisu i jest podmieniany bez przerywania zapytań. W części B pomiary płyną do osobnej bazy kolumnowej, a na końcu jest odpowiedź, kiedy miasto tej wielkości jej nie potrzebuje.

## 1. Część A: Wyszukiwarka połączeń — dlaczego graf w RAM Go (RAPTOR) zamiast SQL?

Policzmy rozmiar rozkładu jazdy dużego miasta:
- `7 000` słupków przystankowych, `350` linii, `80 000` kursów dziennie, łącznie ok. **`2,5 miliona` wpisów `stop_times`** na dobę + `25 000` krawędzi przejść pieszych.
- Szukamy tras, których nie da się poprawić pod jednym względem bez straty pod drugim (*Pareto-optimal*: najwcześniejszy przyjazd i najmniej przesiadek). W SQL wymagałoby to przejrzenia dziesiątek tysięcy krawędzi przy każdym z `1 500` zapytań na sekundę.
- **Cały graf rozkładu w płaskich tablicach `[]uint32` w pamięci procesu Go** zajmuje znacznie mniej, niż można się spodziewać:
  `2,5 mln × ~16 bajtów` = `40 MB`, a z przystankami i przejściami pieszymi **ok. `60 MB RAM`**.

Kuszącą alternatywą jest cache gotowych odpowiedzi. Tu pomaga słabo: `7 000` słupków daje ok. `49 milionów` par start–cel, do tego dochodzi godzina wyjazdu, a każda zmiana opóźnień unieważnia część wyników. Większość pytań trafiałaby w puste miejsce. Skoro cały graf mieści się w kilkudziesięciu megabajtach, taniej jest trzymać blisko procesora dane wejściowe i liczyć każdą odpowiedź od nowa.

Algorytm **RAPTOR** (*Round-Based Public Transit Routing*, Microsoft Research) powstał dla komunikacji publicznej. Działa w rundach: pierwsza znajduje przystanki osiągalne bez przesiadki, druga z jedną, trzecia z dwiema. W każdej rundzie przegląda po kolei linie zatrzymujące się na przystankach poprawionych w poprzedniej. Nie potrzebuje kolejki priorytetowej jak algorytm Dijkstry, a dane leżą w ciągłych tablicach, co dobrze wykorzystuje cache procesora. Autorzy podawali dla Londynu czasy poniżej `10 ms` na zapytanie. Przyjmijmy **`2–8 ms`**, ale implementację w Go trzeba zmierzyć. To czas pracy procesora, więc `1 500` zapytań na sekundę po `5 ms` zajmie ok. `7,5` rdzenia — serwis i tak potrzebuje kilku instancji.

`[]uint32` w praktyce oznacza, że przystanki i kursy dostają kolejne numery, a czasy przejazdów leżą obok siebie w pamięci, bez wskaźników między obiektami. Procesor wczytuje wtedy wiele potrzebnych wartości naraz, a garbage collector nie ma milionów obiektów do przejrzenia. Ceną jest mniej czytelny kod i osobny krok budowania tych tablic. Jeśli nie chcesz pisać wyszukiwarki, gotowym rozwiązaniem jest np. OpenTripPlanner.

```mermaid
flowchart TB
    PG[("PostgreSQL 17 + PostGIS<br/>(Source of Truth: rozkłady,<br/>przystanki, pg_trgm)")]
    CH[("ClickHouse (OLAP)<br/>(3 mld próbek GPS / kwartał,<br/>zmaterializowane agregaty)")]
    RED[("Redis<br/>(wektor bieżących opóźnień<br/>aktywnych kursów: ~160 KB)")]

    subgraph ROUTER_SVC["Serwis Wyszukiwarki Połączeń [Go, stateless]"]
        GRAPH["Niemutowalny Graf RAPTOR w RAM (~60 MB)<br/>(atomic.Pointer[TransitGraph])"]
        DELAYS["Lokalny bufor opóźnień live<br/>(odświeżany co 2 s z Redisa)"]
    end

    PG -- "1. Autouzupełnianie nazw przystanków (pg_trgm)<br/>2. Przy publikacji wersji -> budowa nowego grafu" --> ROUTER_SVC
    RED -- "Strumień korekt opóźnień kursów" --> DELAYS
    PASS["Pasażer: A -> B (1 500 RPS)"] -- "p99 < 40 ms!" --> ROUTER_SVC
    ZTM["Analityk ZTM / Raporty SLA"] -- "Agregacje z 3 mld wierszy (< 1 s)" --> CH
```

### Atomowa aktualizacja grafu bez zatrzymywania zapytań (`atomic.Pointer`)
Gdy pojawia się nowy rozkład lub objazd:
1. W tle goroutine pobiera nową wersję rozkładu z PostgreSQL (lub gotowy skompresowany snapshot z MinIO) i buduje w pamięci nową, **niemutowalną** strukturę `*TransitGraph`.
2. Jedną instrukcją atomową **`engine.currentGraph.Store(newGraph)`** podmienia wskaźnik.
3. Żądania będące już w połowie obliczeń kończą pracę na starym grafie, a nowe korzystają z nowego — **bez `RWMutex` przy każdym zapytaniu i bez przestoju**. Warunek: żądanie wywołuje `Load()` raz, na początku, i dalej używa pobranego wskaźnika. Przez chwilę w pamięci są oba grafy, więc limit kontenera musi to uwzględniać.

## 2. Część B: Pipeline analityki floty (OLTP ≠ OLAP)

Drugi problem — raporty punktualności z miliardów próbek GPS — rozwiązujemy przez rozdzielenie obciążeń:

1. **Raporty nie działają na głównym węźle PostgreSQL.** Zakup biletu nie czeka na dysk zajęty liczeniem średniej z kwartału.
2. **Strumień do ClickHouse:** worker czyta zdarzenia z NATS JetStream i zapisuje je paczkami co 1–2 sekundy do kolumnowego **ClickHouse** (partycjonowanego po miesiącu i uporządkowanego kluczem `(miasto_id, linia_id, toDate(ts), pojazd_id, ts)`). JetStream może dostarczyć paczkę ponownie, np. gdy worker padł przed potwierdzeniem. Bez deduplikacji pomiary policzą się dwa razy. Pomaga silnik tabeli `ReplacingMergeTree`, który przy scalaniu plików usuwa wiersze o identycznym kluczu sortowania. Dlatego klucz kończy się czasem pomiaru `ts`: bez niego z całego dnia pojazdu na linii zostałby jeden wiersz. Scalanie odbywa się w tle, więc do tego czasu duplikaty są widoczne, chyba że zapytanie używa `FINAL`, co je spowalnia.
3. **Przyrostowe agregacje (*Incremental Materialized Views* w ClickHouse):** przy zapisie paczki ClickHouse aktualizuje małą tabelę godzinowych statystyk punktualności dla linii i przystanku, więc roczny dashboard nie czyta surowych pomiarów. Percentyla `p90` nie da się złożyć z godzinowych percentyli. Trzeba zapisywać stan agregacji (`quantileState`) i łączyć go przy odczycie. Widok liczy też duplikaty, zanim `ReplacingMergeTree` zdąży je usunąć, więc deduplikuj przed zapisem.

   Słowa z tego punktu: **zmaterializowany widok** w ClickHouse działa jak wyzwalacz, który przelicza każdą wstawianą porcję i dopisuje wynik do osobnej tabeli. **Percentyl `p90`** to wartość, poniżej której mieści się 90% pomiarów.

W mieście z 80 autobusami ClickHouse zwykle się nie opłaci. Wystarczy PostgreSQL z partycjonowaniem miesięcznym, indeksem `BRIN` i nocnym `REFRESH MATERIALIZED VIEW CONCURRENTLY` (`BRIN` to bardzo mały indeks dla danych dopisywanych w kolejności czasu, a widok zmaterializowany to zapisany wynik zapytania, odświeżany na żądanie). Odświeżanie musi działać na głównym węźle, bo replika jest tylko do odczytu; same raporty mogą czytać z repliki. Próg, po którym warto to zmienić, zapisz w ADR.

Liczby łączą ten moduł z pierwszym studium: `12,6 miliarda` pomiarów rocznie to ok. `3 miliardy` na kwartał, o które pyta zarząd transportu. Dopiero taka objętość i zapytania przez wiele miesięcy uzasadniają drugi silnik. Płaci się za niego potokiem, który może się spóźniać i powtarzać dane, oraz osobnym backupem.

## Ćwiczenia

W obu zadaniach wskaż, które dane są źródłem, a które można zbudować od nowa.

1. **Przesiadka a bieżące opóźnienie:** według statycznego rozkładu Autobus A przyjeżdża na Rondo ONZ o `08:20`, a Tramwaj B odjeżdża o `08:24` (4 minuty na przesiadkę). Dziś jednak Autobus A ma `+6 minut` opóźnienia GPS (przyjedzie o `08:26`). Skąd algorytm RAPTOR w pamięci Go ma o tym wiedzieć, skoro graf zmienia się tylko przy zmianie rozkładu?
2. **Awaria klastra analitycznego ClickHouse:** w nocy pada dysk serwera ClickHouse (trwa odtwarzanie przez 2 godziny). Jaki wpływ ma ta awaria na: (a) pasażerów sprawdzających połączenia i kupujących bilety, (b) utratę próbek GPS z tych 2 godzin?

<details><summary>Rozwiązania referencyjne</summary>

1. Niemutowalny graf bazowy (`~60 MB`) trzyma strukturę sieci i godziny planowe, a obok niego jest mała tablica bieżących opóźnień aktywnych kursów `delaySecByTripID` (`80 000 × int16` = **`160 KB`**), aktualizowana co 1–2 sekundy ze strumienia Redis/NATS (również podmieniana atomowo). Podczas skanowania kursu RAPTOR dodaje bieżące `delaySec` do czasu przyjazdu/odjazdu — widzi przyjazd Autobusu A o `08:26 > 08:24` i proponuje następny tramwaj o `08:29`. Jeśli tablica jest indeksowana numerem kursu w grafie, musi pochodzić z tej samej wersji co graf. Po podmianie samego grafu opóźnienia trafiłyby do innych kursów, dlatego oba trzymaj pod jednym wskaźnikiem.

   Opóźnienie zmierzone na jednym przystanku trzeba jeszcze przełożyć na kolejne, i to robi silnik ETA z modułu 1. Wyszukiwarka powinna też pokazać pasażerowi, że przesiadka jest na styk, bo prognoza ma margines błędu.

2. **(a) Pasażerowie niczego nie zauważą.** Ścieżka OLAP jest asynchroniczna i nie korzysta z PostgreSQL, Redisa ani wyszukiwarki. Nie działają tylko raporty. **(b) Nowe próbki nie giną**, bo JetStream przechowuje je na dysku (np. 24–72 h), a worker wznawia czytanie od ostatniej potwierdzonej wiadomości. Trzeba sprawdzić, czy limit rozmiaru strumienia mieści taką zaległość. Próbki starsze niż ta retencja są już tylko w ClickHouse, więc po utracie dysku odzyskasz je wyłącznie z repliki lub backupu.

   Po odtworzeniu worker musi nadrobić 2 godziny zaległości równolegle z bieżącym ruchem. Sprawdź, ile to potrwa: przy tempie zapisu tylko trochę większym od napływu zaległość będzie znikać godzinami.

</details>

## Ściągawka

| Funkcja w wyszukiwarce i analityce | Technologia | Uzasadnienie |
|---|---|---|
| Autouzupełnianie przystanków z literówkami | PostgreSQL `pg_trgm` + `GIN` (+ cache L1/Redis) | Dla `7 000–50 000` przystanków nie potrzeba osobnego silnika wyszukiwania |
| Planowanie wieloprzesiadkowych tras A → B | Graf **RAPTOR w RAM procesu Go** (`~60 MB`) + `atomic.Pointer` | Bez zapytań przez sieć i bez muteksów + tablica bieżących opóźnień `160 KB` |
| Kwartalne/roczne raporty SLA z miliardów GPS | **ClickHouse** zasilany wsadowo z NATS JetStream | Raporty nie obciążają bazy transakcyjnej + kompresja kolumnowa |

## Podsumowanie

1. Przeszukiwanie grafu połączeń przenieś z bazy OLTP do struktury w pamięci serwisu Go (`atomic.Pointer`), a wielomiliardowe agregacje historyczne do kolumnowego silnika OLAP.
2. Graf połączeń to **dane pochodne (*Derived Data*)**: można go w każdej chwili odbudować z PostgreSQL. Archiwum GPS w ClickHouse jest nimi tylko w okresie retencji strumienia. Starsze pomiary istnieją wyłącznie tam, więc archiwum wymaga backupu.
3. Następna część tutorialu opisuje mechanizmy, z których korzystały te projekty (Raft, CRDT, B-Tree/LSM, QUIC, OLAP, teoria kolejek), a ostatnia — 5 studiów przypadków spoza SIP.

<!-- nawigacja -->

---

**Poprzedni moduł:** [4. Case Study: Rozproszony scheduler i import rozkładów](04-rozproszony-scheduler.md) · **Następna część:** [5. Głębokie systemy rozproszone, sieć i skala globalna](../05-glebokie-systemy-rozproszone/01-konsensus-raft-kworum.md) · [Spis treści](../README.md#część-4-case-studies)
