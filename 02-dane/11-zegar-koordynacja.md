---
id: "11"
title: "Zegar, kolejność i koordynacja rozproszona"
difficulty: "advanced"
section: "02-dane"
prerequisites:
  - "02-dane/10-backpressure-resilience.md"
---

# 11. Zegar, kolejność i koordynacja rozproszona

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [10. Przeciążenie, backpressure i ochrona przed kaskadową awarią](10-backpressure-resilience.md)
- **Cele nauki:**
  1. Zrozumieć, dlaczego w systemie rozproszonym **zegary ścienne różnych maszyn (`time.Now()` / NTP) nie są idealnie zsynchronizowane** (*Clock Skew*) i dlaczego reguła *Last-Write-Wins* (wygrywa późniejszy zapis) oparta na czasie urządzenia gubi dane.
  2. Bezpiecznie generować rozproszone, sortowalne identyfikatory (**UUIDv7** vs **Snowflake ID**).
  3. Rozumieć, dlaczego rozproszona blokada bez **żetonu grodzącego (*Fencing Token*)** nie chroni danych, gdy proces lub sieć się zatrzyma.

---

Na pojedynczej maszynie określenie „co wydarzyło się pierwsze” oraz założenie muteksu `sync.Mutex` jest proste. W systemie rozproszonym dwa serwery (albo komputer pokładowy w autobusie i serwer w chmurze) mają **osobne zegary**, które chodzą z nieco różną prędkością i mogą przeskoczyć podczas synchronizacji NTP (*Network Time Protocol*, protokół ustawiania zegara przez sieć).

Drugi kłopot to brak pewności, co robi druga strona. Gdy węzeł milczy, nie odróżnisz awarii od chwilowego zawieszenia albo zerwanej sieci, a milczący może za chwilę wrócić i działać dalej. Z tych dwóch faktów wynikają wszystkie trzy tematy modułu.

Błędy tego rodzaju prawie nie dają się odtworzyć na laptopie, gdzie wszystkie procesy czytają ten sam zegar i żaden nie znika w sieci. W produkcji objawiają się jako zmiana, która „sama się cofnęła”, albo zadanie wykonane dwa razy w nocy. Moduł omawia po kolei trzy rzeczy, na których się nie da polegać bez dodatkowych zabezpieczeń: czas z zegara, kolejność identyfikatorów i wyłączność wynikającą z blokady.

## 1. *Clock Skew*, zegar ścienny vs monotoniczny i pułapka *Last-Write-Wins*

***Clock skew*** to różnica między wskazaniami dwóch zegarów w tej samej chwili. System operacyjny (a za nim pakiet `time` w Go) udostępnia dwa zegary:
- **Zegar ścienny (*Wall Clock*, `time.Now()` serializowane do JSON/DB):** podaje aktualną datę i godzinę UTC, ale NTP go koryguje: małe różnice wyrównuje stopniowo, a przy większych potrafi go **przestawić, także wstecz**. Na urządzeniu bez dostępu do sieci, np. sterowniku w autobusie, zegar może spieszyć się o minuty.
- **Zegar monotoniczny (*Monotonic Clock*, dołączany przez `time.Now()` do wartości `time.Time`):** nigdy się nie cofa i służy do mierzenia upływu czasu (`time.Since(start)`) lokalnie na jednej maszynie — ale **nie nadaje się do porównywania dwóch maszyn**, bo liczy od dowolnego punktu, zwykle startu systemu. Zapis czasu do JSON-a lub bazy gubi tę część.

> **Pułapka (Last-Write-Wins po `timestamp` z klienta/węzła):** jeśli Węzeł A ma zegar spieszący się o `200 ms` (`12:00:00.200`) i zapisze starą wersję konfiguracji, a `50 ms` później Węzeł B z dokładnym zegarem (`12:00:00.050`) zapisze poprawkę — reguła „wygrywa wyższy `timestamp`” **odrzuci nowszą zmianę z Węzła B**, bo `050 < 200`.

**Jak ustalać kolejność zdarzeń?**
- Nie opieraj kolejności wyłącznie na zegarze telefonu czy autobusu: zapisuj osobno `device_timestamp` (kiedy zmierzono GPS) oraz `ingested_at` na serwerze, a dla sekwencji zdarzeń tego samego urządzenia/agregatu używaj **monotonicznie rosnącego numeru sekwencyjnego / wersji (`seq_no = 1, 2, 3...` lub `wersja`)**.

Numer wersji pozwala też wykryć konflikt, a nie tylko ustalić kolejność. Zapis z warunkiem `WHERE wersja = 7` nie zmieni żadnego wiersza, jeśli ktoś w międzyczasie podniósł wersję do 8. To **wersjonowanie optymistyczne**: przegrany dowiaduje się o konflikcie zamiast po cichu nadpisać cudzą zmianę. Numery porządkują jednak tylko to, co przechodzi przez jeden licznik. `seq_no` z dwóch autobusów nie mówi, który sygnał był wcześniejszy.

## 2. Rozproszone generowanie ID: `UUIDv7` vs `Snowflake` vs `IDENTITY`

Gdy potrzebujesz nadawać globalnie unikalne identyfikatory po stronie wielu serwisów Go jeszcze przed zapisem do bazy, sekwencja w bazie przestaje wystarczać. Liczy się też kształt identyfikatora. Indeks B-Tree przechowuje klucze posortowane, więc wartości losowe (jak `UUIDv4`) trafiają w przypadkowe miejsca drzewa, a rosnące w czasie dopisują się na jego końcu.

| Schemat ID | Rozmiar | Sortowalność po czasie | Wymaga koordynacji węzłów? | Kiedy wybrać |
|---|---|---|---|---|
| **PostgreSQL `bigint IDENTITY`** | `64 bity` | W kolejności pobrania z sekwencji, niekoniecznie zatwierdzenia | Centralna sekwencja w DB | Domyślny wewnętrzny PK w pojedynczej bazie |
| **`UUIDv7` (RFC 9562)** | `128 bitów` (`48b` ms + `74b` losowe) | **Tak** (dokładność ms, nowe wpisy trafiają na koniec B-Tree) | **Nie** | **Domyślny wybór dla ID nadawanych poza bazą.** Zdradza czas utworzenia rekordu, więc nie używaj go tam, gdzie to informacja poufna |
| **Snowflake ID** | `64 bity` (`41b` ms + `10b` `worker_id` + `12b` seq) | **Tak** (mieści się w `int64`) | **Tak.** Każdy węzeł musi mieć unikalny `worker_id` (`0..1023`) i ochronę przed cofnięciem zegara | Miliardy małych rekordów, gdzie `8 B` zamiast `16 B` na klucz robi różnicę w rozmiarze indeksów |

Sortowalność po czasie jest przybliżona, bo czas w identyfikatorze pochodzi z zegara węzła, który go nadał. Do porządkowania listy to wystarcza, do rozstrzygania, który zapis był pierwszy, już nie.

## 3. Rozproszone blokady, wybór lidera i obowiązkowy *Fencing Token*!

Czasem chcesz, aby tylko jedna instancja workera Go w klastrze pełniła rolę aktywnego lidera (np. synchronizowała zewnętrzny feed). Sięgasz po blokadę z wygasającym czasem dzierżawy (*lease TTL = 10 s*) w Redisie, PostgreSQL lub `etcd`.

Dzierżawa wygasa, żeby blokada nie została na zawsze po padniętym procesie. Właściciel odnawia ją, dopóki działa. Sama blokada z TTL (*time to live*, czasem życia) nie gwarantuje jednak, że lider jest jeden. Martin Kleppmann opisał taki przebieg:

```mermaid
sequenceDiagram
    participant W1 as Worker 1 (stary lider)
    participant LOCK as Serwis Blokad (TTL 10s)
    participant W2 as Worker 2 (nowy lider)
    participant STORAGE as Baza / Magazyn Docelowy

    W1->>LOCK: 1. Zdobywa blokadę (token = 33)
    Note over W1: PAUZA (np. zawieszenie sieci/VM/CPU na 15 sekund!)
    Note over LOCK: Lease W1 wygasa po 10 s!
    W2->>LOCK: 2. Zdobywa blokadę (token = 34)
    W2->>STORAGE: 3. Zapisuje nowy stan z tokenem = 34 (OK, max_token=34)
    Note over W1: W1 budzi się z pauzy — MYŚLI, że nadal ma blokadę!
    W1->>STORAGE: 4. Wysyła spóźniony zapis z tokenem = 33!
    STORAGE-->>W1: ODRZUCONO! (33 < 34 — Fencing Token uratował dane!)
```

Worker 1 nie mógł się przed tym obronić, sprawdzając blokadę przed zapisem, bo pauza może wypaść między sprawdzeniem a zapisem.

Bez **Fencing Tokena** (monotonicznie rosnącego numeru epoki/kadencji `33, 34, 35...` zwracanego przy każdym zdobyciu blokady i **weryfikowanego przez docelową bazę danych**: `WHERE fencing_token <= $nowy_token`) `Worker 1` po pauzie nadpisałby wynik `Workera 2`. Token działa tylko wtedy, gdy sprawdza go **każdy** zapis i gdy robi to magazyn danych, a nie worker. Systemu, który tokenu nie sprawdzi, np. bramki SMS, w ten sposób nie ochronisz — tam zostaje idempotentność.

> **W produkcji:** zanim wprowadzisz wybór lidera w `etcd`/Consul tylko do zadań w tle, sprawdź, czy PostgreSQL nie rozwiązuje problemu prościej przez transakcyjne `FOR UPDATE SKIP LOCKED`, `UNIQUE (zadanie, okno)` lub sesyjne **`pg_try_advisory_lock`** powiązane bezpośrednio z tym samym połączeniem, na którym wykonujesz zapisy. Blokada sesyjna wymaga stałego połączenia, więc nie działa poprawnie przez PgBouncer w trybie transakcyjnym.

**Advisory lock** to blokada na umownym numerze, a nie na wierszu. Znaczenie nadaje mu aplikacja. Znika razem z sesją, więc padnięty proces zwalnia ją bez czekania na TTL, choć przy zerwanej sieci baza może dowiedzieć się o tym dopiero po chwili. PgBouncer to program pośredniczący, który dzieli mniej połączeń z bazą między wielu klientów, dlatego „ta sama sesja” przestaje być oczywista.

## Ćwiczenia

W obu zadaniach załóż najgorszy moment na awarię albo przeskok zegara.

1. **Blokada na pojedynczym Redisie:** dlaczego `SET lock_key val NX EX 10` na pojedynczym węźle Redis z asynchroniczną repliką `Standby` wystarcza jako *optymalizacja* (żeby dwa workery nie liczyły na darmo tego samego raportu PDF), ale **nie wystarcza** jako gwarancja poprawności przy operacjach finansowych?
2. **Snowflake ID a *Clock Rollback*:** co stałoby się w prostym generatorze 64-bitowych `Snowflake ID`, gdyby zegar systemowy serwera cofnął się przez NTP o `15 milisekund` w środku szczytu ruchu?

<details><summary>Rozwiązania referencyjne</summary>

1. Jeśli *Primary* Redisa padnie tuż po nadaniu blokady Workerowi 1, zanim klucz trafi na *Standby*, po failoverze (przełączeniu repliki na nowy serwer główny) nowy *Primary* nie ma tego klucza i wyda tę samą blokadę Workerowi 2. Ponadto `SET NX` nie zwraca rosnącego numeru, którym baza mogłaby odrzucić spóźniony zapis. Poprawność musi więc zapewnić docelowa baza (więzy `UNIQUE`, wersjonowanie optymistyczne `wersja`, transakcja ACID w PostgreSQL).

   Pytanie, które rozstrzyga wybór: co się stanie, gdy blokadę dostaną dwaj naraz? Jeśli tylko zmarnuje się trochę CPU, prosta blokada wystarczy. Jeśli ktoś straci pieniądze, potrzebujesz zabezpieczenia w magazynie danych.
2. Ten sam węzeł (`worker_id`) mógłby wygenerować dla tej samej milisekundy i licznika `seq = 0` **duplikat identyfikatora `Snowflake ID`**, który już wydał `15 ms` wcześniej. Dlatego produkcyjne generatory Snowflake pamiętają `lastTimestamp` i w razie wykrycia `now < lastTimestamp` czekają kilka milisekund na dogonienie zegara albo odmawiają generowania do ustabilizowania czasu (natomiast `UUIDv7` ma w każdej milisekundzie 74 losowe bity, więc kolizja jest skrajnie mało prawdopodobna także po cofnięciu zegara; może ucierpieć tylko kolejność).

   `lastTimestamp` w pamięci znika po restarcie. Jeśli zegar cofnął się właśnie wtedy, sam ten warunek nie pomoże, chyba że generator zapisuje znacznik trwale lub odczekuje po starcie.

</details>

## Ściągawka

| Zadanie | Narzędzie |
|---|---|
| Pomiar czasu trwania operacji na 1 maszynie | Zegar monotoniczny (`time.Since(start)` w Go) |
| Porządkowanie zmian tego samego agregatu | Monotoniczna wersja / numer sekwencji (`wersja = wersja + 1`), a nie sam `timestamp` z klienta |
| Rozproszone, przyjazne dla indeksów B-Tree ID | **`UUIDv7`** (bez koordynacji) lub **Snowflake 64-bit** (gdy liczy się każdy bajt `int64`) |
| Bezpieczny zapis lidera po przejęciu dzierżawy | **Fencing Token** (numer epoki) sprawdzany przez magazyn danych |

## Podsumowanie

1. Nie zakładaj, że `time.Now()` na dwóch różnych komputerach wskazuje ten sam czas — do wykrywania konfliktów i kolejności mutacji używaj liczników wersji, a nie zegarów ściennych.
2. Gdy generujesz identyfikatory poza bazą danych, wybieraj `UUIDv7`, który daje unikalność bez centralnej koordynacji i dopisuje nowe wpisy na końcu drzewa B-Tree.
3. Rozproszona blokada z TTL ogranicza podwójną pracę, ale przed spóźnionym zapisem dawnego lidera chroni dopiero *Fencing Token* lub więzy w samej bazie transakcyjnej.

<!-- nawigacja -->

---

**Poprzedni moduł:** [10. Przeciążenie, backpressure i ochrona przed kaskadową awarią](10-backpressure-resilience.md) · **Następna część:** [3. Architektura i rola Architekta](../03-architektura/01-ha-dr-spof.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
