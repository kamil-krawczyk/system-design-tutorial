---
id: "6"
title: "Architektura analityczna: OLAP, Parquet i Lakehouse"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "05-glebokie-systemy-rozproszone/03-storage-engines-btree-lsm.md"
  - "05-glebokie-systemy-rozproszone/05-stream-processing-cdc.md"
---

# 6. Architektura analityczna: OLAP, Parquet i Lakehouse

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [3. Silniki składowania: B-Tree vs LSM-Tree](03-storage-engines-btree-lsm.md), [5. Przetwarzanie strumieniowe i CDC](05-stream-processing-cdc.md)
- **Cele nauki:**
  1. Zrozumieć, jak działają **kolumnowe bazy danych** (ClickHouse, DuckDB) i dlaczego agregują duże tabele wielokrotnie szybciej niż bazy wierszowe.
  2. Wyjaśnić budowę otwartych formatów (**Apache Parquet**) oraz warstwy transakcyjnej **Lakehouse (Apache Iceberg)** — *time travel*, atomowe migawki i *schema evolution*.
  3. Zaprojektować separację **OLTP od OLAP** bez podwójnego zapisu z aplikacji oraz mechanizmy kontroli kosztów zapytań *ad-hoc*.

---

W mniejszych systemach analitykę robi się na replice tylko do odczytu PostgreSQL. Ale gdy tabela zdarzeń przekracza setki milionów wierszy, a raporty robią `GROUP BY` po całym roku, replika czyta z dysku niemal całą tabelę i zaczyna się opóźniać. Wtedy analitykę przenosi się do osobnego magazynu. Ten moduł opisuje, z czego się go buduje: **bazy kolumnowe, Parquet i Lakehouse**.

**OLTP** to wiele krótkich operacji na pojedynczych rekordach, **OLAP** to zapytania przeglądające miliony rekordów dla kilku liczb wyniku. Układ danych, który dobrze służy jednemu, źle służy drugiemu, i z tego wynika cała reszta modułu.

Kto próbuje to naprawić kolejnymi indeksami, płaci nimi przy każdym zapisie, a raport o nowym przekroju i tak czyta całą tabelę. Moduł zaczyna od tego, dlaczego układ danych na dysku zmienia czas zapytania o rzędy wielkości, potem pokazuje tanie przechowywanie w plikach z transakcjami, sposób zasilania takiego magazynu bez podwójnego zapisu i pilnowanie kosztu zapytań.

## 1. Fizyka baz kolumnowych (ClickHouse, DuckDB) — jak to działa

Baza wierszowa (PostgreSQL) przechowuje wszystkie kolumny jednego rekordu obok siebie na dysku (`[id, ts, user_id, country, amount, payload_json]`). Aby policzyć `SUM(amount) WHERE country = 'PL'`, musi wczytać z dysku **całe wiersze** — łącznie z dużym `payload_json`, którego zapytanie nie potrzebuje.

### Jak to działa: zapis kolumnowy, kompresja i wektoryzacja

Baza kolumnowa (ClickHouse, DuckDB) oraz format **Apache Parquet** przechowują wartości każdej kolumny w osobnych, ciągłych blokach:
1. **Projection pushdown (czytanie tylko potrzebnych kolumn):** zapytanie `SUM(amount) WHERE country = 'PL'` czyta z dysku wyłącznie dwie kolumny (`country` i `amount`), ignorując pozostałe 40 kolumn tabeli — więc im szersza tabela, tym większa oszczędność.
2. **Kompresja:** podobne wartości leżą obok siebie (np. powtarzające się `'PL'`, `'DE'`, `'FR'` albo rosnące znaczniki czasu). Pozwala to na kodowanie słownikowe (*dictionary encoding*), *Run-Length Encoding (RLE)* i kodowanie różnicowe (*delta encoding*) + Zstd/LZ4. Typowy efekt to **`5–15×`**, ale zależy od danych: losowe identyfikatory prawie się nie kompresują.
3. **Przetwarzanie wektorowe (SIMD):** procesor przetwarza naraz całe wektory kolumn (np. 4096 liczb w buforze mieszczącym się w cache L1/L2 CPU) za pomocą instrukcji SIMD (NEON/AVX), bez narzutu wywoływania funkcji dla każdego pojedynczego wiersza.
4. **Indeks rzadki (*Sparse Index*) i statystyki bloków (*Min/Max*):** ClickHouse i Parquet trzymają wartości `min`/`max` dla każdego bloku (granuli `8192` wierszy w ClickHouse lub *Row Group* `128 MB` w Parquet). Jeśli zapytanie szuka `date = '2026-11-15'`, silnik pomija bloki spoza tej daty bez ich czytania. Działa to tylko wtedy, gdy dane są ułożone według daty; przy przypadkowej kolejności każdy blok zawiera wszystkie daty.

**SIMD** (*single instruction, multiple data*) to instrukcje procesora, które jedną operacją przetwarzają kilka wartości. Kolumnowy układ ma też cenę: odczyt całego jednego rekordu wymaga zebrania go z wielu miejsc, a zmiana pojedynczej wartości często przepisania całego bloku. Dlatego takie bazy nie zastępują PostgreSQL w obsłudze aplikacji.

### Szacunek na serwetce: skan `1 mld` zdarzeń (wierszowo vs kolumnowo)

Tabela ma `1 000 000 000` wierszy, każdy wiersz ma 30 kolumn i średnio `500 B` (łącznie `500 GB` surowych danych). Pytamy o `SUM(amount)` (kolumna `8 B`) dla `country = 'PL'` (kolumna słownikowa `1 B`):
- **Baza wierszowa (full scan):** musi przeczytać `500 GB` z dysku. Przy przepustowości `2 GB/s` zajmuje to **`~250 sekund`**.
- **Baza kolumnowa / Parquet:** czyta wyłącznie 2 kolumny (`9 B` surowych na wiersz = `9 GB`), po kompresji Zstd/RLE ok. **`2,5 GB`**. Przy `2 GB/s` (i filtracji bloków po dacie) wynik wraca w **`~1,2 sekundy`** (ponad **200× szybciej**).

## 2. Otwarte formaty: Apache Parquet i Lakehouse (Apache Iceberg)

Same pliki **Parquet** na S3 (tzw. *Data Lake*) są tanie i szybkie w odczycie, ale mają poważne ograniczenia: brak transakcji ACID (przerwany zapis wielu plików zostawia ich część), brak bezpiecznego `UPDATE`/`DELETE` (wymaganego choćby przez prawo do bycia zapomnianym RODO) oraz kosztowne listowanie milionów obiektów na S3.

**Lakehouse (Apache Iceberg / Delta Lake)** dodaje nad plikami Parquet **transakcyjną warstwę metadanych**.

W skrócie: **Parquet** to format pliku, **S3** (lub zgodny magazyn obiektowy) to miejsce, gdzie pliki leżą, a **Iceberg** to spis, który mówi, które pliki w danej chwili tworzą tabelę. **Katalog** przechowuje wskaźnik na aktualną wersję tego spisu. Silnik zapytań jest osobnym, wymiennym elementem.

### Jak to działa: warstwa metadanych Apache Iceberg

Każdy zapis w Iceberg tworzy nowe, niezmienne pliki Parquet oraz nowy plik manifestu i **atomowo podmienia wskaźnik bieżącej migawki (*snapshot*)** w katalogu:

```mermaid
flowchart LR
    CAT["Katalog Iceberg<br/>(wskaźnik: current = snap_42)"] --> M42["Metadata JSON<br/>(snap_42 + schemat v3)"]
    M42 --> ML["Manifest List<br/>(zakresy partycji)"]
    ML --> MF1["Manifest File A<br/>(statystyki min/max plików)"]
    ML --> MF2["Manifest File B"]
    MF1 --> P1[("S3: part-001.parquet<br/>(niezmienny)")]
    MF1 --> P2[("S3: part-002.parquet<br/>(niezmienny)")]
```

Taka struktura daje:
- **Transakcje ACID i izolację migawek:** czytający nie widzą częściowo zapisanych danych. Dwa zapisy naraz rozstrzyga podmiana wskaźnika: przegrany musi spróbować ponownie.
- **Time Travel:** możesz zapytać o stan tabeli sprzed wczorajszego błędnego importu (`AS OF TIMESTAMP ...`), dopóki stare migawki nie zostaną usunięte. To ważne przy RODO: usunięty wiersz fizycznie znika dopiero po usunięciu migawek, które go zawierają.
- **Bezpieczną *Schema Evolution*:** w Icebergu każda kolumna ma stałe wewnętrzne `field_id` (nie nazwę ani pozycję). Zmiana nazwy kolumny, dodanie nowej czy zmiana typu `int → bigint` to operacja wyłącznie w metadanych — **bez przepisywania starych plików Parquet**.
- **Brak *vendor lock-in*:** te same pliki na S3 może czytać jednocześnie DuckDB, ClickHouse, Trino, Spark i Python (Polars/PyArrow).

## 3. Separacja OLTP od OLAP bez podwójnego zapisu

Najprostszy pomysł jest zawodny: aplikacja Go przy zapisie zamówienia robi `INSERT` do PostgreSQL, a linijkę niżej `INSERT` do ClickHouse'a. Gdy ClickHouse ma chwilową przerwę, aplikacja albo zwraca błąd klientowi (psując sprzedaż), albo cicho gubi dane analityczne.

Bezpieczniejszy przepływ rozdziela oba systemy:
1. **Źródło prawdy (PostgreSQL OLTP):** obsługuje transakcje aplikacji.
2. **Transport asynchroniczny (CDC z WAL lub Outbox → Kafka / NATS JetStream):** z modułu 5.
3. **Warstwa analityczna (dwa uzupełniające się poziomy):**
   - **Bieżąca analityka (*user-facing* dashboardy, SLA `< 1 s`):** **ClickHouse** konsumujący wsadowo (np. co `1–5 s` lub co `10 000` wierszy) z brokera.
   - **Archiwum i analityka BI/ML (tanie przechowywanie wieloletnie):** pliki **Parquet / Apache Iceberg** na S3/MinIO, odpytywane przez **DuckDB** (dla mniejszych/średnich zbiorów do kilkuset GB — na jednym serwerze bez klastra) lub Trino.

> **Pułapka (problem małych plików — *small files problem*):** nie zapisuj do ClickHouse'a ani do S3/Iceberga po 1 wierszu na żądanie. W ClickHouse kończy się to błędem `Too many parts`, a na S3 milionami plików Parquet po `5 KB`, których otwieranie trwa dłużej niż obliczenia. Buforuj zapisy (ClickHouse: wsady po `10 000–100 000` wierszy; Parquet/Iceberg: docelowy rozmiar pliku `128–512 MB` + okresowe kompaktowanie małych plików w tle).

## 4. Kontrola kosztów zapytań *ad-hoc*

Gdy do danych może pisać zapytania wiele osób, prędzej czy później ktoś uruchomi `SELECT * FROM events` na `20 TB` w S3 albo zapytanie, które zablokuje dashboardy klientów.

Jak chronić budżet i stabilność OLAP:
- **Obowiązkowy klucz partycjonowania / sortowania:** wymuszaj filtr po dacie (np. ustawienie `force_primary_key` w ClickHouse albo `require_partition_filter` w BigQuery) i projektuj klucz `ORDER BY` w ClickHouse pod najczęstsze filtry (`(tenant_id, toDate(ts), event_type)`).
- **Izolacja pul zasobów (*Workload Management*):** oddzielne limity CPU/RAM (`max_memory_usage`, `max_execution_time`, `max_bytes_before_external_group_by`) dla dashboardów klientów i dla zapytań *ad-hoc* analityków.
- **Zmaterializowane widoki przyrostowe (*Materialized Views* / pre-agregacje):** jeśli większość dashboardów pokazuje sumy godzinowe, przeliczaj je przy zapisie (np. `AggregatingMergeTree` w ClickHouse), zamiast za każdym razem skanować surowe wiersze. Taki widok w ClickHouse widzi tylko nowo wstawiane dane; historię i poprawki trzeba przeliczyć osobno.

Każdy z tych elementów to osobny system do utrzymania. Droga bywa więc stopniowa: replika PostgreSQL, potem eksport do Parquet odpytywany przez DuckDB, a ClickHouse lub Iceberg dopiero wtedy, gdy zmierzone czasy lub objętość tego wymagają.

## Ćwiczenia

W obu zadaniach policz, ile danych trzeba faktycznie przeczytać.

1. **Dobór `ORDER BY` w ClickHouse:** masz tabelę `payments` z `5 mld` wierszy. 80% zapytań filtruje po `merchant_id` i zakresie dat `created_at` (ostatnie 30 dni), a 20% pyta o pojedyncze `payment_id`. Dlaczego `ORDER BY (created_at, merchant_id)` będzie znacznie wolniejsze dla większości zapytań niż `ORDER BY (merchant_id, toDate(created_at))`?
2. **DuckDB vs rozproszony klaster Trino/Spark:** zespół analityczny ma `150 GB` plików Parquet na S3 i uruchamia 50 raportów dziennie. Czy warto stawiać 10-węzłowy klaster Sparka?

<details><summary>Rozwiązania referencyjne</summary>

1. Indeks rzadki (*sparse index*) w ClickHouse działa jak książka telefoniczna: najlepiej zawęża wyszukiwanie po **pierwszej kolumnie** klucza sortowania. Przy `ORDER BY (created_at, merchant_id)` dane jednego `merchant_id` z ostatnich 30 dni są rozrzucone po wszystkich 30 dniach między tysiącami innych sprzedawców, więc ClickHouse musi przeczytać niemal wszystkie granule z całego miesiąca. Przy `ORDER BY (merchant_id, toDate(created_at))` dane jednego sprzedawcy leżą obok siebie i silnik pomija prawie wszystkie bloki. Pozostałe 20% zapytań, po `payment_id`, przy żadnym z tych kluczy nie będzie szybkie. Pomoże indeks pomijający (*data skipping*, np. filtr Blooma) albo projekcja z innym sortowaniem.

   **Granula** to najmniejsza porcja, którą ClickHouse czyta, domyślnie 8192 wiersze. Klucz sortowania trudno później zmienić, bo oznacza to przepisanie tabeli, więc zacznij od spisu rzeczywistych zapytań.

2. **Nie.** `150 GB` Parquet po przycięciu kolumn i filtracji partycji oznacza zwykle odczyt `2–15 GB` na zapytanie. Pojedyncza maszyna z **DuckDB** (np. 16 vCPU, 64 GB RAM) poradzi sobie z tym bez utrzymywania klastra; zacznij od pomiaru na kilku najcięższych raportach. Rozproszony silnik (Trino/Spark) ma sens dopiero przy terabajtach skanowanych jednocześnie przez dziesiątki równoległych użytkowników.

   50 raportów dziennie to średnio jeden na pół godziny. Nawet jeśli wszystkie ruszają rano, kolejka na jednej maszynie może wystarczyć, a to warto ustalić z zespołem przed zakupem.

</details>

## Ściągawka

| Technologia / wzorzec | Mocna strona | Główna pułapka |
|---|---|---|
| **ClickHouse** | Analityka *real-time* (`< 1 s`), dobra kompresja, `Materialized Views` | Nie nadaje się do pojedynczych `INSERT`-ów (potrzebne wsady) ani częstych `UPDATE` |
| **Apache Parquet** | Otwarty format kolumnowy, statystyki `min/max`, `5–15×` kompresja | Bez warstwy tabeli brak ACID i problem małych plików |
| **Apache Iceberg** | Transakcje ACID na S3, *time travel*, *schema evolution* po `field_id` | Wymaga okresowego kompaktowania małych plików i czyszczenia starych migawek |
| **DuckDB** | Analityka wewnątrz procesu aplikacji, bez klastra, bezpośrednio na Parquet/Iceberg | Skala ograniczona do jednej maszyny (w praktyce do setek GB) |

## Podsumowanie

1. Przewaga baz kolumnowych (ClickHouse, DuckDB) i Parquet wynika z czytania tylko potrzebnych kolumn, wysokiej kompresji jednorodnych danych, statystyk bloków `min/max` i przetwarzania wektorowego SIMD.
2. Warstwa Lakehouse (Apache Iceberg) dodaje do tanich plików Parquet na S3 atomowe transakcje, *time travel* i bezpieczną ewolucję schematu bez przywiązywania do jednego silnika zapytań.
3. Oddzielaj OLTP od OLAP przez asynchroniczny potok (CDC/Outbox → broker → zapis wsadowy) i chroń warstwę analityczną przed problemem małych plików oraz nieograniczonymi zapytaniami *ad-hoc*.

<!-- nawigacja -->

---

**Poprzedni moduł:** [5. Przetwarzanie strumieniowe (*Stream Processing*) i CDC](05-stream-processing-cdc.md) · **Następny moduł:** [7. Silniki wyszukiwania i architektura systemów AI/LLM](07-wyszukiwanie-i-architektura-ai.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
