---
id: "9"
title: "Wąskie gardła odczytu i zapisu (read-heavy vs write-heavy)"
difficulty: "advanced"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/08-api-i-protokoly.md"
---

# 9. Wąskie gardła odczytu i zapisu (*read-heavy* vs *write-heavy*)

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [8. Projektowanie API i dobór protokołów](08-api-i-protokoly.md)
- **Cele nauki:**
  1. Rozpoznawać różne techniki skalowania systemów **zdominowanych przez odczyty (*read-heavy*, np. `100:1`)** oraz **zdominowanych przez zapisy (*write-heavy*, np. `1:20`)**.
  2. Rozumieć wzorzec **CQRS** (*Command Query Responsibility Segregation*) i wiedzieć, kiedy jest zbędny.
  3. Znać pułapki opóźnienia replikacji (*replication lag*) przy replikach odczytowych oraz działanie grupowania wsadowego (*micro-batching*).

---

„Baza nie wyrabia” to diagnoza, z której nic jeszcze nie wynika. Krok 1 metodyki z modułu 4 pyta o *stosunek odczytów do zapisów*. Ma to znaczenie, bo techniki dla obu przypadków bywają przeciwstawne: pięć dodatkowych indeksów i repliki odczytowe pomogą systemowi przeciążonemu odczytami, a przeciążonemu zapisami **dołożą pracy**.

Powód jest prosty. Większość sposobów na szybszy odczyt polega na przygotowaniu dodatkowej kopii danych: indeksu, wpisu w cache, repliki, gotowego widoku. Każdą taką kopię trzeba zaktualizować przy zapisie. Płacisz więc przy zapisie za to, że odczyt jest tani, i opłaca się to tylko wtedy, gdy odczytów jest dużo więcej.

Rozpoznanie przypadku nie wymaga zgadywania. Wystarczy policzyć w logach lub statystykach bazy, ile jest odczytów, a ile zapisów, i które zapytania zabierają najwięcej czasu. W module są najpierw techniki dla przewagi odczytów, potem dla przewagi zapisów, a na końcu rozdzielenie obu modeli, czyli rozwiązanie, po które sięga się za często.

## 1. Jak skalować system *Read-Heavy* (np. rozkłady jazdy, katalog produktów — `100:1`)

Gdy na 1 zapis przypada 100 lub 1 000 odczytów, masz do dyspozycji kilka technik. Od najprostszej:

1. **Precyzyjne indeksy pokrywające (`INCLUDE`) i usunięcie N+1:** w systemie *read-heavy* możesz pozwolić sobie na kilka dodatkowych indeksów B-Tree/GIN pod konkretne widoki, bo ich koszt płacą tylko rzadkie zapisy. **Indeks pokrywający** zawiera wszystkie kolumny, o które pyta zapytanie, więc baza może nie zaglądać do tabeli (w PostgreSQL dotyczy to stron, które `VACUUM` oznaczył jako widoczne dla wszystkich). **B-Tree** to domyślny indeks posortowany po wartości, a **GIN** służy do wyszukiwania wewnątrz wartości złożonych (tekst, `jsonb`, tablice).
2. **Wielowarstwowy Cache (HTTP `Cache-Control`/`ETag` → CDN → L1/Redis):** powtarzalne zapytania nie docierają do bazy.
3. **Repliki odczytowe (*Read Replicas*):** główny węzeł bazy (*Primary*) przyjmuje zapisy i odczyty, które muszą być aktualne, a ciężkie zapytania wyszukiwarkowe i listujące rozkładasz na 1–3 asynchroniczne repliki *Read-Only*.
   > **Pułapka (*Read-your-own-writes* przy replice odczytowej):** replikacja asynchroniczna ma opóźnienie (*replication lag*, zwykle `5–100 ms`, a pod obciążeniem czasem kilka sekund). Jeśli użytkownik edytuje swój profil na *Primary*, a następne `GET /profile` trafi do repliki, która jeszcze nie odtworzyła tej zmiany, zobaczy stare dane i uzna, że zapis nie zadziałał. *Rozwiązanie:* odczyty samego autora przez kilka sekund po jego zapisie kieruj na *Primary*.
4. **Projekcje odczytowe / widoki zmaterializowane (*CQRS*):** przygotowujesz płaski, gotowy do wyświetlenia dokument lub tabelę pod konkretny ekran, żeby nie łączyć wielu tabel przy każdym żądaniu. Ceną jest kopia, którą trzeba odświeżać. **Widok zmaterializowany** to zapisany wynik zapytania, który jest aktualny na chwilę ostatniego odświeżenia.

Kolejność na liście to także kolejność, w jakiej warto to robić. Każdy następny krok dodaje miejsce, w którym dane mogą się rozjechać.

## 2. Jak skalować system *Write-Heavy* (np. telemetria GPS, logi kasowników, IoT — `1:20`)

W strumieniu telemetrii, gdzie wpada `10 000+` zdarzeń na sekundę, cache ani repliki odczytowe **nie pomogą** (każda replika musi powtórzyć u siebie wszystkie zapisy z *Primary*). Zostaje robić mniej pracy na jeden zapis, łączyć zapisy w grupy, rozłożyć je w czasie, a na końcu rozdzielić na wiele maszyn:

1. **Odchudzenie indeksów i zamiana `UPDATE` na *Append-Only*:** każdy dodatkowy indeks B-Tree to kolejne zapisy przy każdym `INSERT`. Zamiast ciągłych `UPDATE` jednego wiersza dopisuj zdarzenia na koniec partycjonowanej tabeli z małym indeksem `BRIN` (działa, gdy wiersze leżą na dysku mniej więcej w kolejności czasu). Inną drogą jest silnik oparty na strukturze **LSM-Tree** lub kolumnowy **ClickHouse**. Stan bieżący trzeba wtedy wyliczać z ostatniego zdarzenia albo trzymać osobno, np. w Redisie.

   ***Append-only*** znaczy, że tylko dopisujesz. W PostgreSQL `UPDATE` tworzy nową wersję wiersza i zostawia starą do posprzątania przez `VACUUM`, więc częste aktualizacje tego samego wiersza kosztują więcej, niż widać. **LSM-Tree** to struktura, która zbiera zapisy w pamięci i zrzuca je na dysk posortowanymi paczkami.
2. **Micro-batching (grupowanie wsadowe) — zwykle największy zysk.**
   Wykonanie `5 000` osobnych transakcji `INSERT` po 1 wierszu w ciągu sekundy oznacza `5 000` operacji sieciowych i tyle samo `COMMIT`-ów czekających na `fsync` WAL-a. Jeśli w serwisie Go zbierzesz przychodzące ramki w buforze pamięci przez **`100 milisekund` (lub do `1 000` rekordów)** i wyślesz je jednym `CopyFrom` / wsadowym `INSERT`, baza wykona ok. 10 transakcji na sekundę po 500 wierszy zamiast `5 000`, kosztem opóźnienia `0,1 s`. `CopyFrom` to metoda biblioteki `pgx` używająca protokołu `COPY`, przeznaczonego do ładowania wielu wierszy naraz. Drugi koszt to ryzyko utraty bufora: jeśli potwierdzisz klientowi odbiór przed zapisem, awaria procesu skasuje dane, które uznał za przyjęte (ćwiczenie 2). Jeden błędny wiersz odrzuca też całą paczkę, więc waliduj przed włożeniem do bufora.
3. **Kolejka buforująca piki (*Load Leveling* — NATS JetStream / Kafka):** gdy 3 000 pojazdów wyjeżdża z zaniku sieci i wysyła zaległe paczki naraz (`20 000 RPS`), broker dopisuje je sekwencyjnie na dysk, a workery zapisują do bazy w stałym tempie `3 000 RPS`. Kolejka wyrównuje tylko chwilowe piki. Jeśli średni napływ przekracza tempo workerów, zaległość będzie rosła bez końca. Mierz więc wiek najstarszej nieprzetworzonej wiadomości: to on mówi, jak bardzo nieaktualne są dane w bazie.
4. **Partycjonowanie / Sharding po kluczu (np. `miasto_id` lub `pojazd_id % N`):** gdy pojedynczy węzeł zapisu wyczerpuje dysk lub CPU, rozdzielasz strumień zapisu na niezależne węzły. To ostatni krok, bo zapytania obejmujące wiele węzłów stają się trudniejsze i wolniejsze. Zły klucz daje nierówny podział: przy `miasto_id` węzeł z największym miastem dostaje większość ruchu.

## 3. Pragmatyczny CQRS — kiedy ma sens, a kiedy to przerost formy?

**CQRS** (*Command Query Responsibility Segregation*) oznacza **rozdzielenie modelu zapisu (komend pilnujących niezmienników) od modelu odczytu (zapytań zoptymalizowanych pod ekrany UI)**. **Niezmiennik** to reguła, która ma być prawdziwa zawsze, np. „jeden pojazd nie ma dwóch kursów w tym samym czasie”. Model, który dobrze jej pilnuje (wiele powiązanych tabel bez powtórzeń), zwykle źle nadaje się do szybkiego czytania. CQRS nie wymaga osobnych baz ani brokera; w przykładzie niżej model odczytu to struktury w pamięci budowane z tej samej bazy:

```mermaid
flowchart LR
    CMD["Zapis (Command):<br/>PublikujRozklad"] --> WDB[("PostgreSQL (3NF)<br/>Source of Truth")]
    WDB -- "Outbox / odświeżenie" --> RMODEL["Model odczytu (Query):<br/>Graf RAPTOR w RAM Go<br/>+ Redis tabliczki przystankowe"]
    Q["Odczyt pasażera:<br/>GET /departures (2000 RPS)"] --> RMODEL
```

- **Uzasadniony CQRS:** planista zapisuje rozkład w znormalizowanym PostgreSQL 3NF (z pełnymi więzami `FOREIGN KEY` i `EXCLUDE`), a po publikacji system buduje zoptymalizowaną strukturę odczytową w pamięci / Redisie / widoku zmaterializowanym dla 2 000 zapytań pasażerów na sekundę.
- **Niepotrzebny CQRS:** rozbijanie zwykłego formularza CRUD o ruchu `20 RPS` na dwie osobne bazy danych synchronizowane przez Kafkę — dostajesz opóźnione odczyty i synchronizację do utrzymania, a niczego nie przyspieszasz.

**3NF** (trzecia postać normalna) to układ tabel, w którym każdy fakt jest zapisany w jednym miejscu. **RAPTOR** to algorytm wyszukiwania połączeń komunikacją publiczną, który chce mieć rozkład w zwartej formie w pamięci. **Outbox** to tabela zdarzeń zapisywanych w tej samej transakcji co dane, z której osobny proces je dalej rozsyła (szczegóły w następnej części). **CRUD** to zwykłe tworzenie, odczyt, edycja i usuwanie rekordów.

## Ćwiczenia

W obu zadaniach policz, ile operacji trafia do bazy, zanim zaproponujesz zmianę.

1. **Diagnoza złego lekarstwa:** zespół ma problem z wydajnością zapisu logów aktywności użytkowników (`8 000 INSERT/s` pojedynczo z handlerów HTTP do tabeli z 7 indeksami B-Tree). Ktoś proponuje: *„Dodajmy 2 repliki Read-Only PostgreSQL!”*. Wyjaśnij krótko, dlaczego to nie rozwiąże problemu, i podaj dwie zmiany, które pomogą.
2. **Kompromis *micro-batchingu*:** twój serwis Go buforuje przychodzące pomiary GPS w pamięci RAM przez `200 ms` przed jednym wsadowym zapisem `CopyFrom`. Co się stanie z ostatnimi `200 ms` danych w razie nagłego zabicia procesu `SIGKILL` / zaniku zasilania, i kiedy jest to akceptowalne, a kiedy nie?

<details><summary>Rozwiązania referencyjne</summary>

1. Repliki *Read-Only* nie przejmują zapisów — przeciwnie, każda z nich musi odtworzyć u siebie cały strumień WAL tych samych `8 000 INSERT/s` i zaktualizować wszystkie 7 indeksów. Pomogą: (a) usunięcie zbędnych indeksów B-Tree na rzecz partycjonowania czasowego + `BRIN` (lub przeniesienie logów do ClickHouse), oraz (b) zamiana 8 000 pojedynczych `INSERT` na wsadowy `CopyFrom` co `100–250 ms`.

   Zanim usuniesz indeks, sprawdź w `pg_stat_user_indexes`, czy ktoś z niego korzysta (także na replikach, które mają własne statystyki). Indeks z zerową liczbą odczytów to koszt przy każdym zapisie bez żadnego zysku.
2. Przy `SIGKILL` zawartość nieopróżnionego bufora RAM z ostatnich `200 ms` przepada (`RPO ≈ 0,2 s`; przy normalnym deployu `SIGTERM` procedura łagodnego zamykania zdąży opróżnić bufor). Dla telemetrii GPS nadchodzącej co 5 sekund jest to akceptowalne; dla transakcji finansowych lub sprzedaży biletów **niedopuszczalne** — tam odpowiedź `200 OK` zwracamy klientowi dopiero po trwałym zapisie na dysk (`fsync` w PostgreSQL lub potwierdzony zapis w trwałym dzienniku brokera).

   Grupowanie i trwałość nie wykluczają się: można trzymać żądania otwarte i odpowiedzieć każdemu dopiero po zatwierdzeniu wspólnej paczki. Klient czeka wtedy o te `200 ms` dłużej, ale potwierdzenie znaczy, że dane są zapisane.

</details>

## Ściągawka

| Profil obciążenia | Główne techniki skalowania | Czego unikać |
|---|---|---|
| **Read-Heavy (`100:1`)** | Indeksy pokrywające, HTTP/CDN/Redis cache, Read Replicas, widoki zmaterializowane | Ignorowania *replication lag* dla świeżo zapisanych danych autora |
| **Write-Heavy (`1:20`)** | *Append-only*, mało indeksów (`BRIN` / LSM / ClickHouse), **micro-batching (`CopyFrom`)**, kolejka przed bazą, sharding | Tysięcy pojedynczych transakcji 1-wierszowych i nadmiaru indeksów B-Tree |
| **Pragmatyczny CQRS** | Znormalizowany model zapisu (3NF) + wyspecjalizowana projekcja odczytu tylko tam, gdzie profile są sprzeczne | Stosowania CQRS z osobną bazą do prostych ekranów CRUD |

## Podsumowanie

1. Dopasuj narzędzie do kierunku wąskiego gardła: odczyty skalujesz pamięcią podręczną, indeksami i replikami; zapisy skalujesz wsadowym grupowaniem (*batching*), redukcją indeksów, buforowaniem pików w kolejce i partycjonowaniem.
2. Przy wprowadzaniu replik odczytowych zadbaj o to, by użytkownik widział własny zapis (*read-your-own-writes*).
3. Stosuj CQRS selektywnie — tam, gdzie model zapisu i model odczytu mają sprzeczne wymagania.

<!-- nawigacja -->

---

**Poprzedni moduł:** [8. Projektowanie API i dobór protokołów](08-api-i-protokoly.md) · **Następny moduł:** [10. Praca z plikami, mediami i dużymi wsadami](10-pliki-i-wsady.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
