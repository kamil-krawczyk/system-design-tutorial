---
id: "3"
title: "Silniki składowania: B-Tree vs LSM-Tree"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "02-dane/01-wybor-bazy.md"
  - "01-fundamenty/09-read-vs-write-heavy.md"
---

# 3. Silniki składowania: B-Tree vs LSM-Tree

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [1. Jak wybierać bazę danych](../02-dane/01-wybor-bazy.md), [9. Wąskie gardła odczytu i zapisu](../01-fundamenty/09-read-vs-write-heavy.md)
- **Cele nauki:**
  1. Zrozumieć, jak silniki **B-Tree** (PostgreSQL, MySQL InnoDB) i **LSM-Tree** (RocksDB, Cassandra, ScyllaDB, a w podobny sposób także ClickHouse MergeTree) zapisują i odczytują dane z dysku.
  2. Wyjaśnić rolę **MemTable**, **WAL**, **SSTable**, **filtrów Blooma** oraz strategii kompaktowania (*size-tiered* vs *leveled*).
  3. Oceniać kompromis **RUM** (*Read / Write / Space Amplification*) i jego wpływ na wybór bazy, dobór klucza głównego (`UUIDv4` vs `UUIDv7`) oraz profil latencji p99.

---

PostgreSQL obsługuje dziesiątki tysięcy punktowych odczytów na sekundę z przewidywalną latencją, ale przy masowym, losowym dopisywaniu miliardów zdarzeń zaczyna go ograniczać dysk. Cassandra i ClickHouse przyjmują taki strumień łatwiej. Różnica bierze się ze **struktury danych na dysku**: B-Tree kontra LSM-Tree.

**Silnik składowania** to warstwa bazy, która decyduje, jak rekordy leżą na dysku i jak się je odnajduje. Kluczowa jest różnica między zapisem **sekwencyjnym** (kolejne bajty jeden za drugim) a **losowym** (małe porcje w różnych miejscach). Pierwszy jest wyraźnie tańszy, na dyskach talerzowych o rzędy wielkości, na SSD mniej, ale nadal odczuwalnie.

Wybierając bazę, wybierasz też to, która z tych struktur będzie pracować pod spodem, a z nią, co będzie tanie, a co drogie: odczyt, zapis czy miejsce na dysku. Objawy złego dopasowania wyglądają zagadkowo, jeśli nie zna się mechanizmu: wstawianie zwalnia po przekroczeniu rozmiaru pamięci albo odczyty raz na jakiś czas trwają wielokrotnie dłużej. Moduł opisuje obie struktury, trzy miary ich kosztu i wynikający z nich wybór.

## 1. B-Tree — jak to działa (PostgreSQL, InnoDB)

B-Tree (a w praktyce **B+Tree**) dzieli przestrzeń dyskową na **strony o stałym rozmiarze** (w PostgreSQL domyślnie `8 KB`, w InnoDB `16 KB`). Strona jest podstawową jednostką odczytu i zapisu na dysku.

Strony tworzą drzewo jak indeks w książce podzielony na poziomy: każda strona wewnętrzna mówi, do której strony niżej iść po dany zakres kluczy. Ponieważ na stronie mieszczą się setki takich wskazówek, drzewo jest bardzo płaskie.

### Jak to działa: ścieżka zapisu i odczytu w B-Tree

1. **Odczyt:** silnik schodzi od strony korzenia (*root*) przez węzły wewnętrzne aż do liścia (*leaf*). Dla tabeli z `100 milionami` wierszy i współczynnikiem rozgałęzienia ok. `500` drzewo ma **3–4 poziomy**, a korzeń i poziomy pośrednie zwykle mieszczą się w RAM (*shared buffers*), więc odczyt z indeksu to najczęściej **0 lub 1 operacja I/O**. W PostgreSQL dochodzi do tego odczyt samego wiersza z tabeli.
2. **Zapis (*in-place update*):** najpierw dopisywany jest wpis do sekwencyjnego **WAL** (*Write-Ahead Log*) dla trwałości, a następnie modyfikowana jest właściwa strona w pamięci i okresowo zapisywana (**losowy zapis**) z powrotem na dysk. Gdy strona się przepełni, następuje **podział strony (*page split*)** na dwie w połowie puste strony. PostgreSQL nie nadpisuje samego wiersza: `UPDATE` tworzy jego nową wersję, a starą usuwa później `VACUUM`. W miejscu zmieniane są strony, nie wiersze.

> **Pułapka (`UUIDv4` jako klucz główny w B-Tree):** losowe `UUIDv4` trafia za każdym razem w inną, przypadkową stronę liścia B-Tree. Gdy indeks nie mieści się w pamięci, oznacza to ciągłe wczytywanie stron z dysku, a przy okazji więcej *page splitów* i WAL-a. W InnoDB kosztuje to jeszcze więcej, bo według klucza głównego ułożona jest cała tabela. Rosnące `bigint IDENTITY` lub **`UUIDv7`** kierują nowe wpisy na prawą krawędź drzewa, czyli na strony, które już są w RAM.

## 2. LSM-Tree — jak to działa (RocksDB, Cassandra, ClickHouse)

**LSM-Tree (*Log-Structured Merge-Tree*)** rozwiązuje problem losowego I/O inaczej: **nie nadpisuje plików w miejscu**, tylko **dopisuje sekwencyjnie (*append-only*)** i porządkuje dane później.

Pomysł w jednym zdaniu: zbierz zmiany w pamięci, zapisz je na dysk jednym ciągiem jako posortowany plik, a porządkowanie zostaw na później. To „później” trzeba jednak opłacić, i to ono odpowiada za większość kłopotów z LSM.

### Jak to działa: MemTable, SSTable, kompaktowanie i filtry Blooma

Diagram pokazuje drogę rekordu w silniku LSM-Tree, od pamięci po kolejne poziomy plików na dysku. ClickHouse MergeTree upraszcza początek tej drogi: każdy `INSERT` tworzy od razu posortowany plik (*part*), domyślnie bez MemTable i WAL-a, dlatego potrzebuje dużych paczek.

```mermaid
flowchart TD
    W["Zapis / Aktualizacja / Delete (tombstone)"] --> WAL["WAL (append-only na dysku)"]
    W --> MEM["MemTable (posortowane drzewo w RAM)"]
    MEM -- "Przepełnienie (np. 64 MB) -> flush sekwencyjny" --> L0["Poziom L0: niezmienne pliki SSTable (zakresy mogą się nakładać)"]
    L0 -- "Kompaktowanie w tle (merge sort)" --> L1["Poziom L1: posortowane SSTable (rozłączne zakresy kluczy)"]
    L1 -- "Kompaktowanie (10x większy poziom)" --> L2["Poziom L2: duże SSTable"]
    R["Odczyt klucza K"] --> MEM
    R --> BF["Filtry Blooma (w RAM)"]
    BF -- "K może być w tym SSTable" --> L0
    BF -- "Na pewno brak K -> POMIŃ plik" --> SKIP["Oszczędzone I/O dyskowe"]
```

1. **Zapis:** trafia sekwencyjnie do **WAL** oraz do posortowanej struktury w RAM (**MemTable**, np. *SkipList* lub drzewo czerwono-czarne). Usuwanie nie kasuje rekordu od razu — dopisuje specjalny znacznik (**tombstone**). Zapis kończy się, zanim dane trafią do docelowych plików.
2. **Flush:** gdy `MemTable` osiągnie limit (np. `64 MB`), zostaje zrzucona sekwencyjnie na dysk jako **niezmienny plik SSTable (*Sorted String Table*)**.
3. **Odczyt:** silnik sprawdza najpierw `MemTable`, a potem kolejne pliki SSTable od najnowszych do najstarszych. Aby nie otwierać dziesiątek plików dla nieistniejącego klucza, każdy SSTable ma w pamięci **filtr Blooma** — probabilistyczną strukturę bitową, która odpowiada *„tego klucza tu na pewno nie ma”* albo *„może być”*. Przy `~10 bitach` na klucz myli się w drugą stronę w ok. `1%` przypadków. Przy odczycie zakresu kluczy zwykły filtr nie pomaga.
4. **Kompaktowanie (*Compaction*):** proces w tle łączy i sortuje starsze SSTable, usuwając nadpisane wersje i *tombstones*. Dwie główne strategie:
   - **Size-Tiered Compaction (STCS):** łączy pliki podobnego rozmiaru. Duża przepustowość zapisu, ale **duże zużycie dysku** (podczas łączenia dużych plików potrzebujesz nawet **50% wolnego miejsca** na dysku).
   - **Leveled Compaction (LCS, domyślna w RocksDB):** dzieli dysk na poziomy, z których każdy jest ok. 10 razy większy od poprzedniego (`L2 = 10× L1`, `L3 = 10× L2`...), gdzie w obrębie poziomu zakresy kluczy się nie nakładają. Mniejsze zużycie dysku (`~10%` narzutu) i szybsze odczyty, ale **wyższy narzut zapisu** (*write amplification*), bo ten sam rekord jest przepisywany przy schodzeniu na kolejne poziomy.

## 3. Wzmocnienie odczytu, zapisu i miejsca (*Amplification*)

Silniki porównuje się za pomocą trzech współczynników. **Hipoteza RUM** (*Read, Update, Memory*) mówi, że nie da się zminimalizować wszystkich naraz. Podane zakresy są orientacyjne i zależą od konfiguracji oraz danych:

- **Write Amplification (WA):** ile bajtów trafia fizycznie na dysk (SSD) na 1 bajt zapisu z aplikacji.
  - W B-Tree zmiana `100 B` w wierszu potrafi wymusić zapis całej strony `8 KB` + wpisu WAL (często `WA = 10–30×`, a w PostgreSQL z pełnym obrazem strony po checkpoincie *full_page_writes* jeszcze więcej).
  - W LSM-Tree przy STCS `WA` bywa niskie (`4–10×`), przy LCS rośnie (`10–30×`), ale zapisy są **sekwencyjne**, co lepiej wykorzystuje przepustowość dysku i jest łagodniejsze dla pamięci flash.
- **Read Amplification (RA):** ile stron/plików trzeba sprawdzić, aby obsłużyć 1 odczyt.
  - W B-Tree zazwyczaj 1 ścieżka (przewidywalne `p99`).
  - W LSM-Tree przy skanowaniu zakresu albo po fali usunięć (*tombstones*) silnik musi scalać dane z wielu SSTable naraz.
- **Space Amplification (SA):** stosunek rozmiaru danych na dysku do logicznego rozmiaru danych.
  - B-Tree traci miejsce przez niepełne strony (średnie wypełnienie ~65–75%, plus martwe krotki przed `VACUUM` w PostgreSQL).
  - LSM-Tree dobrze kompresuje niezmienne bloki SSTable (LZ4/Zstd), ale w trakcie STCS wymaga dużego zapasu wolnego miejsca.

W praktyce zaczynasz od jednego pytania: co w twoim obciążeniu jest drogie? Jeśli odczyty, których wynik musi przyjść szybko i równo, płać miejscem i zapisem. Jeśli strumień zapisów, godzisz się na droższe odczyty. **Checkpoint** wspomniany wyżej to moment, w którym PostgreSQL zapisuje zmienione strony z pamięci na dysk; pierwsza zmiana strony po nim trafia do WAL w całości.

### Szacunek na serwetce: filtr Blooma dla `100 mln` kluczy

Chcesz trzymać w RAM filtry Blooma dla `100 000 000` kluczy w lokalnym silniku LSM (RocksDB) z odsetkiem *false positives* `1%`:
- Dla `1%` błędu filtr Blooma wymaga ok. **`10 bitów` na klucz** (`1,25 B`).
- Całkowite zużycie RAM: $10^8 \times 1{,}25\text{ B} = 125\text{ MB}$.
- Za `125 MB RAM` unikasz `99%` zbędnych odczytów z dysku przy zapytaniach o nieistniejące klucze.

## 4. Wpływ wyboru silnika na architekturę systemu

> **Pułapka (burza kompaktowania a latencja p99):** kompaktowanie korzysta z tego samego dysku i CPU co zapytania. Gdy zbiegnie się ze szczytem ruchu, `p99` odczytów rośnie z kilku do setek milisekund. W systemach wrażliwych na `p99` ogranicz pasmo kompaktowania (*compaction rate limiting*) i monitoruj kolejkę niekompaktowanych plików `L0` (jej przepełnienie wywołuje *write stall* — zatrzymanie zapisów). Zbyt niski limit też szkodzi: zaległości rosną, aż do takiego zatrzymania dojdzie.

| Profil obciążenia | Lepszy silnik | Przykłady baz | Dlaczego? |
|---|---|---|---|
| Transakcje OLTP, częste `UPDATE`, indeksy wtórne, stabilne `p99` | **B-Tree** | PostgreSQL, MySQL InnoDB | Szybkie punktowe odczyty i skany zakresów, brak nagłych skoków od kompaktowania |
| Bardzo intensywny zapis (*append-only*, telemetria, logi, historia zdarzeń) | **LSM-Tree** | ClickHouse (MergeTree), Cassandra, ScyllaDB, RocksDB | Sekwencyjny zapis, dobra kompresja bloków, wysoka przepustowość zapisu |
| Kolejka w bazie (częste `INSERT` + `DELETE` krótkotrwałych rekordów) | **B-Tree** (z ostrożnym `autovacuum`) — lub lepiej broker | NATS / Kafka / PG | W LSM-Tree masowe `DELETE` tworzą dużo *tombstones*, przez które skany zwalniają |

Tabela wskazuje punkt wyjścia, a nie werdykt. PostgreSQL z partycjonowaniem i zapisem paczkami przyjmie spore strumienie, a zmiana silnika to nowy system w utrzymaniu. Zanim ją zaproponujesz, zmierz, czy dysk faktycznie jest ograniczeniem.

## Ćwiczenia

W obu zadaniach zapytaj, co leży na dysku poza tym, co widzi zapytanie.

1. **Zagadka wolnego skanu po usunięciu danych:** zespół użył Cassandry (LSM-Tree) jako tymczasowej kolejki zadań: codziennie wstawia `10 mln` rekordów i po godzinie je usuwa (`DELETE`). Po tygodniu zapytanie `SELECT * FROM queue LIMIT 10` zaczyna przekraczać timeout `5 s`, mimo że w tabeli jest tylko `50` aktywnych wierszy. Co się stało?
2. **Dobór dysku pod STCS:** planujesz klaster LSM-Tree z *Size-Tiered Compaction* na `4 TB` danych logicznych (po kompresji). Czy dysk `5 TB` wystarczy bezpiecznie na produkcję?

<details><summary>Rozwiązania referencyjne</summary>

1. W LSM-Tree operacja `DELETE` nie usuwa wiersza od razu — dopisuje **tombstone**. Zanim kompaktowanie i czas `gc_grace_seconds` (w Cassandrze domyślnie 10 dni) usuną te nagrobki, zapytanie `LIMIT 10` musi przeskanować miliony martwych *tombstones*, zanim znajdzie 10 żywych wierszy. Cassandra ma też limit: po przekroczeniu `tombstone_failure_threshold` przerywa zapytanie błędem. Kolejka na LSM-Tree to znany antywzorzec; jeśli dane mają zniknąć po czasie, lepiej partycjonować je po oknie czasu i usuwać całe partycje.

   Objaw jest mylący: tabela „jest prawie pusta”, a zapytanie trwa sekundy. Liczba żywych wierszy nic nie mówi o pracy, jaką silnik wykonuje, żeby je znaleźć. PostgreSQL ma odpowiednik tego zjawiska w postaci martwych wersji wierszy przed `VACUUM`.

2. **Nie.** Przy *Size-Tiered Compaction* podczas łączenia największych plików SSTable na dysku muszą jednocześnie istnieć stare pliki wejściowe i nowy, budowany plik wynikowy, co oznacza zapotrzebowanie nawet na **`2×` rozmiaru danych** (czyli dysk powinien być zapełniony maksymalnie w `~50%`). Dla `4 TB` danych potrzebujesz co najmniej `8–10 TB` przestrzeni (albo *Leveled Compaction*, która potrzebuje znacznie mniejszego zapasu, za to więcej pisze).

   Przy planowaniu dolicz też przyrost danych do czasu, gdy zdążysz dołożyć węzły, bo przenoszenie danych w pełnym klastrze samo wymaga wolnego miejsca. Alarm ustaw dużo wcześniej niż przy `90%`.

</details>

## Ściągawka

| Kryterium | B-Tree | LSM-Tree |
|---|---|---|
| Jednostka zapisu | Strony stałego rozmiaru (`8–16 KB`), nadpisywane w miejscu | Niezmienne pliki SSTable, zapis sekwencyjny (*append-only*) |
| Zapis losowy | Drogi (losowe I/O, *page splits*) | Szybki (MemTable w RAM + sekwencyjny WAL) |
| Odczyt punktowy | Przewidywalny (`3–4` poziomy) | Wymaga sprawdzenia MemTable + SSTable (pomagają filtry Blooma) |
| Główne ryzyko produkcyjne | Fragmentacja, `UUIDv4`, *bloat* / `VACUUM` | *Compaction storms*, *write stalls*, nagromadzone *tombstones* |

## Podsumowanie

1. B-Tree daje przewidywalne odczyty, pod warunkiem że dbasz o lokalność kluczy (`UUIDv7`/`bigint`) i odśmiecanie (`VACUUM`).
2. LSM-Tree zamienia losowe zapisy na sekwencyjne, co zwiększa przepustowość zapisu i ułatwia kompresję, ale przenosi koszt na odczyty (filtry Blooma) i proces kompaktowania w tle.
3. Nie buduj kolejki z intensywnym `INSERT + DELETE` na silniku LSM-Tree, bo nagromadzone *tombstones* spowolnią odczyty zakresowe.

<!-- nawigacja -->

---

**Poprzedni moduł:** [2. CRDT i architektura *offline-first*](02-crdt-offline-first.md) · **Następny moduł:** [4. Sieć, transport i Edge: TCP, QUIC, DNS, CDN, Proxy](04-siec-transport-edge.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
