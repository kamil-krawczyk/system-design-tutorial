---
id: "4"
title: "Case Study: Rozproszony magazyn klucz-wartość (KV Store)"
difficulty: "advanced"
section: "06-zaawansowane-case-studies"
prerequisites:
  - "05-glebokie-systemy-rozproszone/01-konsensus-raft-kworum.md"
  - "05-glebokie-systemy-rozproszone/03-storage-engines-btree-lsm.md"
---

# 4. Case Study: Rozproszony magazyn klucz-wartość (KV Store)

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [1. Konsensus (Raft/Paxos), kworum i gossip](../05-glebokie-systemy-rozproszone/01-konsensus-raft-kworum.md), [3. Silniki składowania: B-Tree vs LSM-Tree](../05-glebokie-systemy-rozproszone/03-storage-engines-btree-lsm.md)
- **Cele nauki:**
  1. Zaprojektować rozproszony magazyn klucz-wartość w stylu **Amazon Dynamo / Cassandra** obsługujący `100 TB` danych i wysoką dostępność zapisu.
  2. Połączyć mechanizmy z części 5 w jeden spójny system: ***consistent hashing* z wirtualnymi węzłami**, **replikację kworową (`N/W/R`)**, ***sloppy quorums* i *hinted handoff*** oraz lokalny silnik **LSM-Tree**.
  3. Zrozumieć, jak system sam naprawia rozbieżności między replikami za pomocą ***read repair*** (na bieżąco) oraz ***anti-entropy* z drzewami Merkle'a** (w tle).

---

Koszyk zakupowy powinien przyjąć produkt także wtedy, gdy część serwerów nie działa. Projektujemy magazyn `PUT(key, value)` / `GET(key)`, który przyjmuje zapisy mimo awarii węzłów i całych szaf serwerowych. Własnej takiej bazy raczej nie napiszesz, ale na tym przykładzie widać, jak współpracują mechanizmy z części 5 i co oznaczają ustawienia np. Cassandry.

**Węzeł** to jeden serwer klastra, **replika** to kopia danych na innym węźle, a **partycjonowanie** to podział kluczy między węzły. **AP** z twierdzenia CAP oznacza, że przy podziale sieci system dalej przyjmuje żądania kosztem chwilowej niespójności.

Baza z jednym węzłem zapisującym i replikami przestaje przyjmować zapisy, gdy ten węzeł pada albo sieć się dzieli, aż ktoś lub coś wybierze nowy. Dla koszyka sklepowego te sekundy to utracone zamówienia. Projekt wybiera więc inaczej: każdy węzeł może przyjąć zapis, a rozbieżności usuwa się później. Cała reszta modułu to konsekwencje tej jednej decyzji: jak rozłożyć klucze, ilu potwierdzeń wymagać, jak rozpoznać dwie niezależne zmiany i jak doprowadzić kopie z powrotem do zgodności.

## 1. Wymagania, NFR i szacunek skali

### Wymagania i NFR
- **API:** `PUT(key, value, context)` oraz `GET(key)` (małe obiekty: sesje, koszyki, preferencje, metadane — średnio `2 KB`, maks. `64 KB`).
- **NFR:** **wysoka dostępność (AP w CAP, z konfigurowalną spójnością `W + R > N`)**; skalowanie przez dokładanie maszyn; latencja odczytu/zapisu `p99 < 20 ms`; trwałość przy utracie 1 strefy dostępności (AZ).

### Szacunek na serwetce (*Back-of-the-Envelope*)
- **Pojemność:** `100 TB` danych logicznych × współczynnik replikacji **`N = 3`** = `300 TB` danych surowych. Z zapasem na kompaktowanie LSM-Tree (strategia *Leveled Compaction* + bezpieczne maks. 70% zapełnienia dysków) potrzebujemy ok. **`450 TB`** przestrzeni dyskowej.
- **Liczba węzłów:** przy serwerach z dyskami `8 TB NVMe` daje to ok. **`60` węzłów** (`20` węzłów w każdej z 3 stref dostępności AZ).
- **Ruch:** `150 000` operacji/s (`100k GET`, `50k PUT`). Rozłożone na `60` węzłów (przy `W=2, R=2`): zapis trafia zawsze do 3 replik, a odczyt do 2, czyli `50k × 3 + 100k × 2 = 350 000` operacji lokalnych, średnio **`~6 000` na węzeł**. Dla LSM-Tree na dysku NVMe to niewiele. O liczbie węzłów decyduje więc pojemność, a nie ruch.

Z rachunku wynika jeszcze jedno. Na węźle leży ok. `5 TB` danych, więc po jego utracie tyle trzeba odtworzyć na innych. Przy łącznym tempie kopiowania `200 MB/s` trwa to ok. `7 godzin`, a przez ten czas część danych ma o jedną kopię mniej. Więcej mniejszych węzłów skraca to okno i zwiększa liczbę maszyn do utrzymania.

## 2. Partycjonowanie: *Consistent Hashing* z wirtualnymi węzłami

Podział `hash(key) % N` wymaga przeniesienia niemal wszystkich danych przy dodaniu lub awarii choćby jednego z 60 serwerów. Dlatego przestrzeń skrótów (`0 .. 2^128 - 1`) układamy w **pierścień (*Consistent Hashing*)**.

Dla porównania: przy `hash(key) % N` dodanie 61. serwera zmienia przypisanie ok. `98%` kluczy, a w pierścieniu przenosi się tylko ok. `1/61`, czyli `1,6%`.

- **Wirtualne węzły (*vnodes*):** gdyby każdy fizyczny serwer zajmował tylko 1 punkt na pierścieniu, rozkład danych byłby bardzo nierówny (jeden serwer dostałby 3× więcej kluczy niż inny), a awaria 1 serwera zrzuciłaby 100% jego ruchu na jednego sąsiada. Nadanie każdemu z `60` serwerów po **`128` wirtualnych węzłów** miesza zakresy na pierścieniu, więc ruch uszkodzonej maszyny przejmuje wiele innych. Przy regule „każda replika w innej strefie” są to głównie pozostałe maszyny z tej samej strefy, tutaj `19`.
- **Świadomość topologii (*Rack/AZ Awareness*):** dla klucza `K` węzeł koordynujący idzie zgodnie z ruchem wskazówek zegara po pierścieniu i wybiera **`N = 3` pierwsze fizyczne serwery leżące w 3 różnych strefach dostępności (AZ)**.

Aby znaleźć węzeł dla klucza, liczysz jego skrót i idziesz po pierścieniu do pierwszego punktu należącego do serwera. Dodanie serwera wstawia nowe punkty i przejmuje tylko zakresy tuż przed nimi, więc przenosi się mniej więcej taki ułamek danych, jaki ten serwer ma przechowywać, a nie prawie wszystko.

## 3. Architektura C2: ścieżka zapisu/odczytu, kworum i LSM-Tree

Każdy węzeł klastra jest równorzędny (brak lidera) i utrzymuje lokalną mapę członków przez protokół **gossip** (moduł 1 części 5). Dowolny węzeł może pełnić rolę **koordynatora** dla przychodzącego żądania. *Gossip* polega na tym, że każdy węzeł co chwilę wymienia swoją wiedzę o klastrze z kilkoma losowymi innymi, aż informacja dotrze do wszystkich.

```mermaid
flowchart LR
    CLI["Klient<br/>PUT(k, v) / GET(k)"] --> COORD["Węzeł Koordynujący<br/>(pierścień consistent hashing<br/>+ gossip topologii)"]
    COORD -- "Równolegle do N=3 replik<br/>(różne AZ; czekaj na W=2 / R=2)" --> R1["Replika 1 (AZ-a)<br/>LSM-Tree (WAL + MemTable + SSTable)"]
    COORD --> R2["Replika 2 (AZ-b)<br/>LSM-Tree"]
    COORD -. "Niedostępna! -> Sloppy Quorum" .-> R3["Replika 3 (AZ-c)<br/>(tymczasowo offline)"]
    COORD -- "Hinted Handoff<br/>(zapis tymczasowy z etykietą R3)" --> R4["Węzeł Zapasowy R4<br/>(odsyła do R3 po powrocie)"]
```

### Jak to działa: zapis, konflikty i wybór silnika składowania

1. **Ścieżka zapisu (`N=3, W=2`):** koordynator aktualizuje **zegar wektorowy / DVV** klucza i wysyła zapis równolegle do `R1`, `R2`, `R3`. Gdy `2` węzły potwierdzą zapis do lokalnego WAL + MemTable, koordynator zwraca klientowi `200 OK`.
2. **Dlaczego LSM-Tree?** Zapisów jest dużo, a dane dobrze się kompresują. Lokalny silnik **LSM-Tree** (jak RocksDB) zamienia losowe `PUT(key, val)` na sekwencyjne dopisywanie do WAL i zrzuty `SSTable` z **filtrami Blooma** w RAM dla szybkich `GET(key)`.
   Skróty z tego punktu: **WAL** to dziennik na dysku, do którego zapis trafia najpierw, żeby przetrwał restart. **MemTable** to posortowana struktura w pamięci, a **SSTable** to niezmienny, posortowany plik, który z niej powstaje po zapełnieniu. **Filtr Blooma** to mała struktura odpowiadająca „tego klucza na pewno tu nie ma” albo „może być”, dzięki czemu odczyt pomija większość plików.

Ustawienia `W` i `R` to wymiana, którą wybiera się dla konkretnych danych. `W = 3` daje trzy kopie przed potwierdzeniem, ale niedostępność dowolnej repliki wstrzymuje zapisy klucza. `W = 1` przyjmuje je niemal zawsze i najszybciej, a awaria tego jednego węzła przed rozesłaniem kopii oznacza utratę danych. `W = 2` i `R = 2` przy `N = 3` znoszą brak jednej repliki po obu stronach i zachowują część wspólną zbiorów.

3. ***Sloppy Quorum* i *Hinted Handoff*:** gdy nie działa tylko `R3`, zapis i tak ma `W = 2` z `R1` i `R2`. Koordynator zapisuje dane dodatkowo na węźle `R4` ze wskazówką (*hint*): *„przekaż to do R3, gdy wróci”*. Gdy nie działa też `R2`, zwykłe kworum odrzuciłoby zapis. *Sloppy quorum* zalicza wtedy do `W` także potwierdzenie z `R4`. Tak działało Dynamo; Cassandra przechowuje wskazówki, ale nie wlicza ich do `QUORUM`.

Zapis o `W = 2` wraca do klienta, zanim trzecia replika się odezwie. **Parametr `context`** z API to właśnie wersja, którą klient dostał przy ostatnim odczycie: odsyłając ją, mówi „zmieniam tę wersję”. Dzięki temu baza odróżnia nadpisanie od dwóch niezależnych zmian. Służy do tego **zegar wektorowy**, czyli zestaw liczników, po jednym dla każdego węzła, który przyjmował zmiany (**DVV** to jego dokładniejsza odmiana). Jeśli wszystkie liczniki jednej wersji są co najmniej tak duże jak drugiej, jest ona nowsza. Jeśli w jednych wygrywa pierwsza, a w innych druga, zmiany były równoległe i trzeba je scalić.

## 4. Naprawa rozbieżności: *Read Repair* i drzewa Merkle'a (*Anti-Entropy*)

Ponieważ repliki mogą chwilowo rozjechać się podczas awarii sieci, system potrzebuje dwóch uzupełniających się mechanizmów naprawy:

1. ***Read Repair* (naprawa przy odczycie — dla gorących kluczy):** podczas `GET(k)` z `R = 2` koordynator dostaje wersję `v5` z `R1` i starą `v4` z `R2`. Zwraca klientowi `v5` i wysyła do `R2` zapis naprawczy `PUT(k, v5)`. Naprawa w tle jest szybsza, ale jeśli nie zdąży, następny odczyt z innych replik może znów zwrócić `v4`. Poczekanie na nią przed odpowiedzią usuwa to cofanie się kosztem latencji.
2. ***Anti-Entropy* z drzewami Merkle'a (naprawa w tle — dla zimnych kluczy):** gorące klucze naprawi *Read Repair*, ale co z kluczami, których nikt nie czytał od miesiąca? Dwa węzły przechowujące ten sam zakres kluczy okresowo porównują swoje **drzewa Merkle'a** (drzewa skrótów kryptograficznych dla podzakresów kluczy):
   - Najpierw porównują **jeden 32-bajtowy hash korzenia**. Jeśli są identyczne — koniec pracy (`0` wysłanych danych).
   - Jeśli korzenie się różnią, schodzą w głąb **wyłącznie po gałęziach o różnych hashach**, i po $O(\log M)$ krokach znajdują podzakres, który się różni. Przesyłają potem wszystkie klucze z tego podzakresu, więc dokładność zależy od liczby liści. Samo zbudowanie drzewa wymaga odczytania danych z dysku, dlatego naprawę uruchamia się poza szczytem.

> **Pułapka (kompromis między dostępnością a spójnością):** włączenie *sloppy quorum* łamie gwarancję $W + R > N$ podczas awarii. **Strict quorum** przywraca ją, ale to nadal za mało dla stanów magazynowych i blokad: dwóch klientów może odczytać tę samą wartość i równolegle ją zmienić. Potrzebny jest wtedy zapis warunkowy oparty na konsensusie, np. partycjonowane grupy **Multi-Raft** (TiKV / CockroachDB), w których każdy zakres kluczy ma własną grupę Raft.
>
> Osobną pułapką jest usuwanie. Jeśli replika nieobecna podczas usunięcia wróci ze starą wartością, naprawa uzna ją za brakującą i przywróci na pozostałych. Dlatego zamiast usuwać, zapisuje się znacznik (*tombstone*) i trzyma go dłużej, niż wynosi odstęp między naprawami.

## Ćwiczenia

W obu zadaniach zapytaj, co węzeł wie, a czego nie może wiedzieć o pozostałych.

1. **Liczba wirtualnych węzłów (*vnodes*):** dlaczego ustawienie zbyt małej liczby *vnodes* (np. `1` na maszynę) jest złe, ale ustawienie bardzo dużej (np. `10 000` na maszynę przy 60 serwerach) też potrafi zaszkodzić?
2. **Konflikt dwóch równoległych zapisów:** podczas podziału sieci klient zapisał w koszyku `{"mleko"}` na `R1` (zegar `{R1: 1}`) oraz równolegle `{"chleb"}` na `R2` (zegar `{R2: 1}`). Po zrośnięciu sieci odczyt `GET(koszyk)` z `R = 2` widzi oba wektory. Jak system powinien to rozstrzygnąć?

<details><summary>Rozwiązania referencyjne</summary>

1. Zbyt mało *vnodes* (np. `1`) daje silną nierównowagę obciążenia i duży *blast radius* na sąsiada przy awarii. Zbyt dużo *vnodes* (np. `10 000 × 60 = 600 000` wpisów w pierścieniu) powoduje puchnięcie metadanych rozsyłanych przez *gossip*, wolniejsze przeliczanie routingu, większe zużycie RAM na drzewa Merkle'a (bo drzewo utrzymuje się per zakres/vnode) oraz większe ryzyko, że przy awarii dwóch dowolnych maszyn z różnych stref jakiś zakres straci dwie z trzech replik. Często spotyka się od kilkunastu do `256` *vnodes* na węzeł; im lepszy algorytm przydziału zakresów, tym mniej ich trzeba.

   Liczbę *vnodes* trudno zmienić w działającym klastrze, bo oznacza to przenoszenie danych, więc ustala się ją przed pierwszym wdrożeniem.

2. Wektory `{R1: 1}` i `{R2: 1}` są nieporównywalne (równoległy konflikt). System **nie powinien** po cichu odrzucać jednego z nich przez zawodny zegar ścienny (LWW, *last write wins*), jeśli to koszyk. Zamiast tego albo (a) zwraca klientowi oba warianty (*siblings*), a aplikacja scala je jako sumę zbiorów `{"mleko", "chleb"}` i odsyła wynik z połączonym wektorem `{R1: 1, R2: 1}`, albo (b) sam KV Store wspiera typy **CRDT** (np. `OR-Set`), które scalają oba zapisy automatycznie po stronie serwera.

   Suma zbiorów ma znaną wadę: produkt usunięty po jednej stronie podziału może wrócić. Dla koszyka to akceptowalne, bo klient zobaczy go przed zapłatą. Dla listy uprawnień byłoby błędem.

</details>

## Ściągawka

| Element KV Store | Wybrany mechanizm | Cel |
|---|---|---|
| Partycjonowanie | *Consistent Hashing* + `~128` *vnodes* + *AZ awareness* | Równomierny rozkład i minimalne przesuwanie danych |
| Członkostwo w klastrze | Protokół **gossip** | Brak centralnego SPOF, propagacja w $O(\log N)$ |
| Replikacja | Kworum `N=3, W=2, R=2` (+ opcjonalne *sloppy quorum* / *hinted handoff*) | Wybór między spójnością a dostępnością |
| Silnik na dysku | **LSM-Tree** (WAL + MemTable + SSTable + filtry Blooma) | Wysoka przepustowość zapisu i kompresja |
| Naprawa replik | ***Read Repair*** (gorące) + **drzewa Merkle'a** (zimne) | Automatyczne uzgadnianie rozbieżności przy minimalnym ruchu |

## Podsumowanie

1. Rozproszony magazyn KV w stylu Dynamo łączy *consistent hashing* z *vnodes*, protokół *gossip*, replikację kworową i lokalny silnik LSM-Tree, aby skalować się przez dokładanie maszyn i działać bez lidera.
2. Naprawa rozbieżności wymaga dwóch mechanizmów: *read repair* przy odczytach oraz okresowego *anti-entropy* z drzewami Merkle'a dla zimnych danych.
3. Wybór między modelem Dynamo (kworum + *sloppy quorum*) a modelem Multi-Raft (TiKV/CockroachDB) to wybór między dostępnością zapisu (AP) a linearyzowalnością (CP).

<!-- nawigacja -->

---

**Poprzedni moduł:** [3. Case Study: Rozproszony Rate Limiter i API Gateway](03-rozproszony-rate-limiter.md) · **Następny moduł:** [5. Case Study: Platforma streamingu wideo i dystrybucji mediów](05-platforma-wideo-cdn.md) · [Spis treści](../README.md#część-6-zaawansowane-case-studies)
