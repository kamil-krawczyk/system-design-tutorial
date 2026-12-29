---
id: "1"
title: "Jak wybierać bazę danych (RDBMS vs NoSQL vs OLAP)"
difficulty: "intermediate"
section: "02-dane"
prerequisites:
  - "01-fundamenty/11-case-study-skracacz-linkow.md"
---

# 1. Jak wybierać bazę danych (RDBMS vs NoSQL vs OLAP)

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** część 1 ([Fundamenty, skala i API](../README.md#część-1-fundamenty-skala-i-api))
- **Cele nauki:**
  1. Stosować regułę: **zacznij od PostgreSQL, a kolejny silnik danych dołóż dopiero wtedy, gdy liczby pokazują, czego PostgreSQL nie udźwignie**.
  2. Rozróżniać struktury danych na dysku (**B-Tree** vs **LSM-Tree** vs **zapis kolumnowy OLAP**) i rozumieć, dlaczego decydują o wydajności odczytów i zapisów.
  3. Znać koszty utrzymywania kilku baz naraz (*Polyglot Persistence*).

---

Kilkanaście lat temu bazy relacyjne często zastępowano dokumentowymi już na starcie projektu, bo „schemat ogranicza, a SQL się nie skaluje”. Bez więzów `FOREIGN KEY` i transakcji ACID pilnowanie zgodności danych przechodziło jednak do kodu aplikacji. Z drugiej strony **PostgreSQL** z `JSONB`, `GIN`, `pg_trgm`, `PostGIS` i `SKIP LOCKED` obsłuży dokumenty, wyszukiwanie, mapy i kolejkę zadań w jednym silniku. Osobna baza ma sens dopiero wtedy, gdy któraś z tych ról przerasta jego możliwości.

Po kolei: **RDBMS** to baza relacyjna (tabele, SQL, transakcje). **NoSQL** to worek na wszystko inne: bazy dokumentowe, klucz-wartość, szerokokolumnowe, grafowe. **OLTP** to obciążenie z wielu małych transakcji (kup bilet, zmień status), a **OLAP** to nieliczne, ciężkie zapytania analityczne (średnie opóźnienie linii przez rok). `JSONB` przechowuje dokumenty JSON w kolumnie, `pg_trgm` wyszukuje podobne napisy, `PostGIS` obsługuje dane przestrzenne, a `SKIP LOCKED` pozwala wielu procesom pobierać różne zadania z jednej tabeli.

Wybór bazy trudno potem cofnąć, a podejmuje się go zwykle wtedy, gdy o danych wiadomo najmniej. Pomyłka wychodzi po czasie: analityka na bazie transakcyjnej zaczyna spowalniać sprzedaż albo zespół utrzymuje cztery silniki, z których trzy przechowują po kilka tysięcy wierszy. Moduł zaczyna od tego, jak silniki układają dane na dysku, bo z tego wynikają ich mocne i słabe strony, a potem daje kolejność pytań, które warto zadać przed dodaniem kolejnej bazy.

## 1. Jak działa silnik pod maską: wierszowy B-Tree vs LSM-Tree vs kolumnowy OLAP

O tym, w czym baza jest szybka, decyduje **sposób ułożenia danych na dysku**. Dysk czyta i zapisuje całe bloki, a czytanie po kolei jest tańsze niż skakanie po różnych miejscach. Każdy silnik układa dane tak, żeby jego ulubione operacje dotykały jak najmniej bloków, i płaci za to przy pozostałych. Trzy układy powtarzają się najczęściej:

- **B-Tree** to posortowane drzewo stron, zmienianych w miejscu. Znalezienie jednego wiersza wymaga kilku odczytów, ale losowe zapisy trafiają w różne strony.
- **LSM-Tree** zbiera zapisy w pamięci i zrzuca je na dysk jako posortowane, niezmienne pliki. Zapis jest sekwencyjny i tani. Odczyt musi czasem sprawdzić kilka plików, a scalanie ich w tle (*kompakcja*) zużywa dysk i CPU.
- **Układ kolumnowy** trzyma wartości jednej kolumny obok siebie. Średnia z jednej kolumny nie wymaga czytania pozostałych, za to odczyt lub zmiana całego wiersza dotyka wielu miejsc.

| Rodzina silnika | Struktura na dysku | Mocne strony | Słabe strony | Przykłady |
|---|---|---|---|---|
| **RDBMS (OLTP wierszowy)** | Strony wierszowe `8 KiB` + drzewa **B-Tree** (+ `GIN`/`GiST`/`BRIN`) | Transakcje ACID, `JOIN`, więzy integralności, szybkie punktowe `SELECT`/`UPDATE` po kluczu | Agregacje po `500 mln` wierszy (czyta całe wiersze, choć potrzebuje jednej kolumny); strumień zapisów, który przerasta jedną maszynę | **PostgreSQL** |
| **In-Memory Key-Value** | Struktury bezpośrednio w **RAM** (+ snapshot/AOF) | Latencja `< 0,5 ms`, atomowe liczniki, TTL, Pub/Sub, rate limiting | RAM jest wielokrotnie droższy niż NVMe; nie zastępuje relacyjnego *source of truth* | **Redis / Valkey** |
| **Wide-Column / KV (LSM-Tree)** | *MemTable* w RAM → sekwencyjny zrzut niemutowalnych **SSTables** + kompakcja w tle | Duża przepustowość ciągłych zapisów na wielu węzłach, wbudowany podział danych między węzły (RocksDB to biblioteka działająca na jednej maszynie) | Brak `JOIN` i pełnych transakcji między partycjami; wyższe opóźnienie odczytu (*read amplification*) | ScyllaDB, Cassandra, RocksDB |
| **Kolumnowy OLAP** | Każda **kolumna** osobno, silnie skompresowana | `SELECT avg(opoznienie) FROM 2_mld_wierszy` zwykle o rzędy wielkości szybciej niż w bazie wierszowej (czyta jedną kolumnę i liczy ją wektorowo), kompresja często `5–10×` | **Nie nadaje się do pojedynczych `UPDATE`/`DELETE` OLTP.** Wymaga zapisów paczkami (*batch inserts*) | **ClickHouse**, DuckDB |
| **Wyszukiwarka pełnotekstowa** | Odwrócony indeks (*Inverted Index*, Lucene) | Fasety (liczniki wyników w kategoriach), wielojęzyczny ranking trafności BM25, wyszukiwanie wektorowe na dużych zbiorach | Duże zużycie RAM (zwłaszcza silniki na JVM), brak transakcji ACID — to indeks obok głównej bazy, a nie zamiast niej | OpenSearch, Elasticsearch, Meilisearch |

Kilka pojęć z tabeli. **AOF** to plik, do którego Redis dopisuje każdą operację zapisu, żeby móc odtworzyć stan. **MemTable** to bufor zapisów w pamięci, a **SSTable** posortowany plik na dysku, którego się już nie zmienia. ***Read amplification*** oznacza, że jeden logiczny odczyt wymaga kilku fizycznych. **Liczenie wektorowe** przetwarza tysiące wartości jednej kolumny jedną instrukcją procesora. **Odwrócony indeks** działa jak skorowidz w książce: dla każdego słowa trzyma listę dokumentów, w których występuje.

## 2. Drzewo decyzyjne architekta i koszt *Polyglot Persistence*

***Polyglot persistence*** to używanie kilku różnych baz w jednym systemie, każdej do czegoś innego. Pierwsze pytanie przy każdej nowej potrzebie brzmi: czy to dane, których utrata lub niespójność jest szkodą (źródło prawdy), czy kopia, którą da się odbudować?

```mermaid
flowchart TD
    START["Nowa potrzeba przechowywania danych"] --> Q1{"Czy to źródło prawdy<br/>transakcyjnej / biznesowej?"}
    Q1 -- "Tak" --> PG["PostgreSQL (3NF + JSONB / PostGIS / pg_trgm)"]
    Q1 -- "Nie (dane pochodne / telemetria)" --> Q2{"Jaki jest dominujący wzorzec?"}
    Q2 -- "Cache / sesje / rate-limit (< 1 ms, TTL)" --> RED["Redis / Valkey"]
    Q2 -- "Miliardy zdarzeń + szybkie raporty agregujące" --> CH["ClickHouse (OLAP)"]
    Q2 -- "Pliki binarne (PDF, ZIP, wideo, backupy)" --> S3["MinIO / S3 (Object Storage)"]
```

Diagram upraszcza jedną rzecz: telemetria i wgrane pliki nie są danymi pochodnymi w tym sensie, że nie zawsze da się je odtworzyć. Nie wymagają transakcji z resztą systemu, ale o ich trwałość i tak trzeba zadbać.

> **Pułapka (koszt każdej kolejnej bazy danych):** uruchomienie drugiego silnika to jedno polecenie `podman run`, ale potem dochodzi drugi zestaw backupów i testów odtwarzania, monitoringu, aktualizacji bezpieczeństwa, ról i certyfikatów. Trzeba też synchronizować dane między bazami: zapis do dwóch naraz (*Dual Write*) może udać się tylko w jednej, dlatego stosuje się Outbox (moduł 6). A dyżur musi umieć naprawić obie.

Dlatego nawet w dużym systemie, takim jak miejski SIP, wystarczają zwykle **3–4 magazyny, każdy z jasnym powodem**:
1. **PostgreSQL (+ PostGIS):** jedyne transakcyjne *source of truth* (rozkłady, bilety, użytkownicy, mała kolejka Outbox, wyszukiwarka przystanków `pg_trgm`).
2. **Redis / Valkey:** ulotny stan bieżący (cache, rate limit, pub/sub bieżących pozycji).
3. **MinIO / S3:** pliki GTFS, faktury PDF, załączniki. Wgranego pliku nie da się odtworzyć z bazy, więc ten magazyn też wymaga backupu. (Edycja społecznościowa MinIO nie jest już rozwijana — szczegóły w module 10 poprzedniej części).
4. **ClickHouse** *(dopiero przy setkach milionów rekordów telemetrii)*: wieloletnia analityka GPS i SLA punktualności.

## Ćwiczenia

W obu zadaniach zacznij od pytania, jaki jest prawdziwy problem. Nazwa bazy rzadko nim jest.

1. **Obrona przed pochopnym NoSQL:** w zespole pada propozycja: *„Każdy typ tablicy przystankowej ma inne parametry konfiguracyjne, więc nie da się tego trzymać w SQL — musimy postawić MongoDB dla modułu tablic”*. Jak odpowiesz?
2. **Dlaczego ClickHouse pada przy 500 pojedynczych `INSERT` na sekundę?** zespół podpiął logowanie zdarzeń bezpośrednio z handlerów HTTP do ClickHouse'a (każde żądanie robi osobny jednowierszowy `INSERT`) i widzi błąd `Too many parts`. Wyjaśnij przyczynę wynikającą ze sposobu zapisu i podaj naprawę.

<details><summary>Rozwiązania referencyjne</summary>

1. W PostgreSQL można połączyć oba podejścia: stałe pola (`id`, `przystanek_id REFERENCES przystanki(id)`, `kod`, `status`) zostają w kolumnach, a klucz obcy pilnuje zgodności ze słownikiem przystanków, a zmienne parametry sprzętowe trafiają do kolumny `parametry jsonb` (z indeksem `GIN`, jeśli trzeba po nich wyszukiwać). Zostaje jedna baza, jeden backup i zwykłe `JOIN`-y z przystankami. Kształtu `jsonb` baza sama nie sprawdzi, więc walidację robi aplikacja albo `CHECK`.

   Argument kolegi („różne parametry”) jest prawdziwy i warto to przyznać. Nie wynika z niego tylko, że potrzebny jest drugi silnik. Jeśli po roku okaże się, że konkretne pole z `jsonb` pojawia się w co drugim zapytaniu, przenosisz je do zwykłej kolumny.
2. W silniku kolumnowym typu MergeTree (ClickHouse) każdy osobny `INSERT` tworzy na dysku nowy katalog części (*part*) z plikami kolumn, które serwer musi w tle scalać (*merge*). Przy setkach małych insertów na sekundę części przybywa szybciej, niż serwer je scala, i po przekroczeniu limitu odrzuca zapis. Naprawa: grupuj zdarzenia w buforze workera Go (lub w kolejce NATS/Kafka, ew. *async_insert* w ClickHouse) i wstawiaj **jedną paczkę 1 000–50 000 wierszy raz na 1 sekundę**.

   To ten sam mechanizm co w LSM-Tree: tanie dopisywanie nowych plików działa, dopóki sprzątanie w tle nadąża. Przy 500 zdarzeniach na sekundę jedna paczka na sekundę ma 500 wierszy, co też jest w porządku, bo liczy się przede wszystkim liczba paczek.

</details>

## Ściągawka

| Pytanie | Odpowiedź |
|---|---|
| Jaka baza na start dla typowego systemu biznesowego? | **PostgreSQL** (`ACID` + `JSONB` + `PostGIS` + `pg_trgm` + `SKIP LOCKED`) |
| Kiedy dołożyć **ClickHouse (OLAP)**? | Gdy raporty skanują dziesiątki lub setki mln wierszy i spowalniają bazę OLTP |
| Kiedy dołożyć **Redis / Valkey**? | Współdzielony cache L2, globalny rate limiter, krótkotrwały stan *live* z TTL |
| Kiedy dołożyć **OpenSearch / Meilisearch**? | Gdy `pg_trgm` + FTS w PostgreSQL przestaje wystarczać na złożone fasety i rankingi milionów dokumentów |

## Podsumowanie

1. PostgreSQL to rozsądny punkt startu. Każda kolejna baza powinna mieć uzasadnienie w liczbach.
2. Pamiętaj o różnicy między silnikiem wierszowym OLTP (szybkie transakcje na pojedynczych rekordach) a kolumnowym OLAP (szybkie agregacje po milionach wierszy kosztem zapisu paczkowego).
3. Wyszukiwarka pełnotekstowa i cache nie są źródłem prawdy (*source of truth*): musisz umieć odbudować je z głównej bazy lub dziennika zdarzeń.

<!-- nawigacja -->

---

**Poprzednia część:** [1. Fundamenty, skala i API](../01-fundamenty/11-case-study-skracacz-linkow.md) · **Następny moduł:** [2. Modelowanie danych pod zapytania](02-modelowanie-danych.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
