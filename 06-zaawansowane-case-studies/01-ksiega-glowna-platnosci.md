---
id: "1"
title: "Case Study: System płatniczy i księga główna (Double-Entry Ledger)"
difficulty: "advanced"
section: "06-zaawansowane-case-studies"
prerequisites:
  - "02-dane/06-transakcje-outbox-saga.md"
  - "05-glebokie-systemy-rozproszone/01-konsensus-raft-kworum.md"
---

# 1. Case Study: System płatniczy i księga główna (*Double-Entry Ledger*)

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [6. Transakcje rozproszone, idempotencja i Saga](../02-dane/06-transakcje-outbox-saga.md), [1. Konsensus (Raft/Paxos)](../05-glebokie-systemy-rozproszone/01-konsensus-raft-kworum.md)
- **Cele nauki:**
  1. Zaprojektować **niezmienną księgę główną podwójnego zapisu (*Double-Entry Ledger*)**, w której każda transakcja się bilansuje (`SUM(debit) == SUM(credit)`), a salda są ściśle spójne.
  2. Zapewnić **idempotencję** między klientem, własnym serwisem i zewnętrznym dostawcą płatności (PSP) oraz zbudować proces automatycznego **uzgadniania rozbieżności (*reconciliation*)**.
  3. Rozwiązać problem skalowania księgi: **gorące konto (*hot account*)**, np. główne konto techniczne platformy lub konto prowizyjne.

---

W wielu systemach saldo można trzymać w jednej kolumnie i zmieniać przez `balance = balance - 100`. W płatnościach to za mało: po takiej zmianie nie wiadomo, skąd wzięła się kwota, a powtórzony webhook z bramki odejmie ją drugi raz. Różnicę trzeba potem wyjaśnić klientowi, księgowości i audytorowi. Projektujemy rdzeń platformy płatniczej (marketplace z portfelem), która obsługuje **2 000 transakcji na sekundę w szczycie**.

Kilka pojęć z księgowości i płatności. **Księga** (*ledger*) to spis wszystkich operacji, z którego wynikają salda. **PSP** (*payment service provider*) to zewnętrzny operator płatności, a **webhook** to żądanie, którym sam informuje cię o wyniku. **Idempotencja** znaczy, że powtórzenie tej samej operacji nie zmienia skutku. **Uzgadnianie** to porównanie twoich zapisów z zapisami drugiej strony.

Trudność nie leży w samym dodawaniu i odejmowaniu. Płatność przechodzi przez system, na który nie masz wpływu, odpowiedź bywa spóźniona albo nie przychodzi wcale, a klient klika „zapłać” drugi raz. Mimo to żadna kwota nie może zginąć ani policzyć się podwójnie, i po latach trzeba umieć pokazać, skąd wzięło się każde saldo.

Moduł prowadzi od wymagań i rozmiaru danych do schematu księgi, w której niczego się nie nadpisuje. Potem pokazuje, jak połączyć ją z zewnętrznym operatorem bez wspólnej transakcji i jak wykrywać różnice po fakcie. Ostatnia część dotyczy wydajności: kilku kont, przez które przechodzi prawie każda operacja.

## 1. Wymagania, NFR i szacunek skali

### Wymagania funkcjonalne i NFR
- **Funkcje:** (1) zasilenia i obciążenia (karta, BLIK) przez zewnętrznych PSP (np. Stripe, Adyen), (2) przelewy wewnętrzne między portfelami (kupujący → sprzedawca + prowizja platformy), (3) zwroty (*refunds*) i korekty bez kasowania historii, (4) dzienny proces uzgadniania z plikami rozliczeniowymi PSP (*reconciliation*).
- **NFR:** **CP (ścisła spójność, serializowalność księgi)** — niedopuszczalny ujemny bilans na kontach bez linii kredytowej; **żadna kwota nie ginie i nie jest zaksięgowana dwa razy**; **niezmienność (*append-only*)** do celów audytu (retencja 7–10 lat); latencja księgowania `p99 < 150 ms`.

### Szacunek na serwetce (*Back-of-the-Envelope*)
- **Zapisy księgowe:** `2 000` transakcji/s w szczycie (średnio `400/s`). Jedna transakcja (kupujący → sprzedawca + prowizja) tworzy **`4` wiersze księgowe** (2 pary *debit/credit*) = **`8 000` wierszy/s w szczycie**, średnio `1 600` wierszy/s (`~138 mln` wierszy/dzień ≈ `50 mld` wierszy/rok).
- **Rozmiar danych:** `1` wiersz księgowy ≈ `120 B` (z indeksami `~250 B`). Rocznie: $50 \times 10^9 \times 250\text{ B} \approx \mathbf{12{,}5\text{ TB/rok}}$ (dlatego od początku partycjonujemy tabelę wpisów po czasie i archiwizujemy stare partycje do Parquet/Iceberg). W PostgreSQL więz `UNIQUE` na tabeli partycjonowanej musi obejmować klucz partycji, więc unikalności `payment_id` pilnuje osobna, niepartycjonowana tabela.

**Serializowalność** oznacza, że równoległe transakcje dają taki wynik, jakby wykonały się jedna po drugiej. Liczby z szacunku pokazują dwie rzeczy: ruch mieści się w możliwościach jednej dobrze prowadzonej bazy relacyjnej, a kłopotem staje się rozmiar danych po kilku latach i kilka bardzo obleganych wierszy. **Parquet** to kolumnowy format plików, a **Iceberg** warstwa, która z takich plików w magazynie obiektowym robi tabele. Archiwum jest dzięki temu dużo tańsze niż dysk bazy i nadal da się je odpytywać.

Z tych liczb wynikają trzy decyzje. Po pierwsze, `8 000` wierszy na sekundę o rozmiarze ok. `250 B` to `2 MB/s`, więc sam strumień zapisu nie jest powodem do rozpraszania danych. Sharding od początku zamieniłby przelew między kontami z różnych shardów w wieloetapową sagę. Po drugie, przy retencji 7–10 lat robi się z tego ok. `90–125 TB`, więc plan na archiwum jest potrzebny od pierwszego dnia. Po trzecie, baza z ostateczną spójnością odpada: nie da się w niej pilnować, że saldo nie spadnie poniżej zera.

## 2. Model danych: księga podwójnego zapisu (*Double-Entry Ledger*)

W księdze podwójnego zapisu pieniądze zawsze przechodzą z jednego konta na drugie. Każda operacja finansowa jest **niezmiennym wpisem (*Journal Entry*)** składającym się z co najmniej dwóch pozycji (*Ledger Lines*): obciążenia (**Debit**) i uznania (**Credit**) w tej samej walucie (zawsze jako **liczby całkowite w najmniejszej jednostce**, np. grosze `BIGINT`, nigdy `FLOAT`).

**Suma wpisów jednej transakcji musi wynosić `0`** (czyli `SUM(debit) == SUM(credit)`). Zwykły `CHECK` tego nie sprawdzi, bo widzi jeden wiersz. Potrzebny jest odroczony trigger (`DEFERRABLE INITIALLY DEFERRED`), który liczy sumę przy `COMMIT`, albo jedna funkcja zapisująca całą transakcję i brak prawa `INSERT` dla aplikacji. Błędnej płatności **nie cofa się przez `DELETE` ani `UPDATE`** — dopisujesz nową transakcję korygującą (storno / *reversal*).

Przykład: kupujący płaci `100 zł`, z czego `1 zł` to prowizja. Powstają cztery pozycje: z konta kupującego ubywa `100 zł` i tyle przybywa sprzedawcy, a potem ze sprzedawcy schodzi `1 zł` na konto prowizji. Każda para sumuje się do zera, więc pieniądze nie mogą powstać ani zniknąć, a saldo dowolnego konta da się zawsze wyliczyć od nowa z pozycji. Które z określeń *debit* i *credit* zwiększa saldo, zależy od rodzaju konta, więc w kodzie zapisz tę konwencję w jednym miejscu.

Minimalny schemat z takim triggerem, który bilansuje każdą walutę osobno:

```sql
CREATE SCHEMA ledger;

CREATE TABLE ledger.journal_entries (
    tx_id      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ref_tx_id  bigint REFERENCES ledger.journal_entries,  -- którą transakcję koryguje
    opis       text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ledger.ledger_lines (
    line_id    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tx_id      bigint  NOT NULL REFERENCES ledger.journal_entries,
    account_id text    NOT NULL,
    kierunek   text    NOT NULL CHECK (kierunek IN ('DEBIT', 'CREDIT')),
    amount     bigint  NOT NULL CHECK (amount > 0),  -- w groszach
    currency   char(3) NOT NULL
);
CREATE INDEX ON ledger.ledger_lines (tx_id);

CREATE FUNCTION ledger.sprawdz_bilans() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM ledger.ledger_lines
        WHERE tx_id = NEW.tx_id
        GROUP BY currency
        HAVING sum(CASE kierunek WHEN 'DEBIT' THEN amount ELSE -amount END) <> 0
    ) THEN
        RAISE EXCEPTION 'transakcja % się nie bilansuje', NEW.tx_id;
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER bilans
    AFTER INSERT ON ledger.ledger_lines
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION ledger.sprawdz_bilans();
```

`DEFERRABLE INITIALLY DEFERRED` odkłada sprawdzenie do `COMMIT`, bo po wstawieniu pierwszej pozycji transakcja z natury jeszcze się nie bilansuje. Sam trigger nie chroni przed późniejszą zmianą wpisów, dlatego rola aplikacji dostaje na tych tabelach tylko `SELECT` i `INSERT`. Saldo konta klienta liczy się tu jako suma `CREDIT` minus suma `DEBIT`, bo z punktu widzenia platformy portfel to jej zobowiązanie wobec klienta.

## 3. Architektura C2: ścieżka płatności, idempotencja i *reconciliation*

Kolejność kroków w tej ścieżce nie jest dowolna. Gdyby najpierw wywołać operatora, a dopiero potem zapisać wynik, śmierć procesu między tymi krokami zostawiłaby pobrane pieniądze bez żadnego śladu w twoim systemie. Zapisany wcześniej zamiar (`PENDING`) daje coś, co da się po awarii sprawdzić i dokończyć.

**Nie trzymaj otwartej transakcji bazodanowej podczas wywołania zewnętrznego PSP.** Gdy PSP zacznie odpowiadać po 25 sekundach, każda płatność przez ten czas zajmuje połączenie i blokady, a pula połączeń PostgreSQL szybko się wyczerpie.

```mermaid
flowchart LR
    CLI["Klient / Checkout<br/>(Idempotency-Key: UUID)"] --> API["Payment Orchestrator<br/>[Go]"]
    API -- "1. Zapisz stan PENDING +<br/>rezerwacja środków (ACID)" --> LED[("Ledger DB<br/>(PostgreSQL 17, CP)")]
    API -- "2. Wywołanie HTTP z tym samym<br/>Idempotency-Key" --> PSP["Zewnętrzny PSP<br/>(Stripe / Adyen / BLIK)"]
    PSP -- "3. Odpowiedź lub Webhook<br/>(asynchron.)" --> API
    API -- "4. Zaksięguj POSTED<br/>(Debit/Credit) + Outbox" --> LED
    LED -- "CDC / Outbox" --> NATS["Kafka / NATS<br/>(powiadomienia, OLAP)"]
    PSP -- "Plik rozliczeniowy T+1<br/>(SFTP / S3)" --> REC["Reconciliation Engine<br/>[Go + DuckDB/ClickHouse]"]
    LED -- "Eksport dzienny" --> REC
    REC -- "Wykryte rozbieżności" --> ALERT["Kolejka wyjątków<br/>i automatyczne korekty"]
```

Diagram czytaj jako trzy osobne momenty: zapisanie zamiaru, wywołanie na zewnątrz i zaksięgowanie wyniku. Po każdym z nich proces może paść, a system musi umieć dokończyć pracę na podstawie tego, co jest w bazie. **T+1** oznacza dzień po transakcji. **CDC** (*change data capture*) to odczytywanie zmian wprost z dziennika bazy i przesyłanie ich dalej, co pełni tu tę samą rolę co worker *Outboxa*. **DuckDB** i **ClickHouse** to kolumnowe silniki do zestawiania dużych plików i tabel.

### Jak to działa: idempotencja i *reconciliation*

1. **Idempotencja na każdym styku:** klient generuje `Idempotency-Key` przed pierwszą próbą. Tabela `idempotency_keys (key PK, request_hash, response_body, status)` w tej samej bazie SQL sprawia, że ponowienie po timeoucie zwraca pierwotny wynik bez ponownego pobrania pieniędzy. `request_hash` wykrywa użycie tego samego klucza z inną kwotą. Do PSP też wysyłasz stały klucz. PSP pamięta go przez ograniczony czas, więc przed późnym ponowieniem najpierw sprawdź status płatności.
2. **Stany pośrednie (dwufazowe księgowanie):** gdy użytkownik płaci środkami z portfela, a operacja wymaga PSP, przed wywołaniem przenosisz kwotę z `User:Available` na konto techniczne `User:Pending`. Po potwierdzeniu trafia ona na `Merchant:Available`, a po odmowie wraca na `User:Available`.
   - Przy płatności kartą w portfelu nie ma jeszcze czego rezerwować. Zapisujesz tylko płatność w stanie `PENDING`, a po potwierdzeniu księgujesz należność od operatora: `Debit: PSP:Receivable`, `Credit: Merchant:Available`.
   - Timeout nie jest odmową. Płatność zostaje w `PENDING`, dopóki nie znasz jej statusu z API, webhooka albo uzgadniania.
3. **Reconciliation (uzgadnianie T+1):** nawet przy najlepszej idempotencji zdarzają się rozbieżności (np. odpowiedź z PSP zgubiła się po drodze, a webhook nie dotarł). Codzienny silnik *reconciliation* porównuje zaksięgowane wpisy z naszej księgi z plikiem rozliczeniowym (*settlement report*) z banku/PSP i wykrywa transakcje brakujące, zdublowane i z inną kwotą. Różnice wynikające z samego terminu (płatność tuż przed północą jest w jutrzejszym pliku) trzeba odróżnić od błędów, zanim uruchomi się automatyczna korekta.

## 4. Deep Dive: problem *Hot Account* i blokad w PostgreSQL

Załóżmy, że każda z `2 000` transakcji/s pobiera `1%` prowizji na jedno wspólne konto **`Platform:FeeRevenue`** i aktualizuje jego zapisane saldo w wierszu tabeli `accounts`.

> **Pułapka (blokada wiersza na gorącym koncie):** `UPDATE accounts SET balance = balance + $fee WHERE id = 'Platform:FeeRevenue'` zakłada **blokadę wiersza (`FOR NO KEY UPDATE`)** i trzyma ją do końca transakcji. Wszystkie transakcje ustawiają się więc w **jednej kolejce** do tego samego wiersza. Jeśli od `UPDATE` do `COMMIT` mija `2 ms`, konto przyjmie najwyżej `500` transakcji na sekundę, niezależnie od liczby rdzeni. Do tego mogą dojść *deadlocki* (gdy transakcja A blokuje konto X → Y, a transakcja B blokuje Y → X).

**Jak rozwiązać *Hot Account* i *Deadlocki*:**
1. **Unikanie deadlocków:** blokuj wiersze kont (`SELECT ... FOR UPDATE`) w **deterministycznej kolejności** (np. posortowane rosnąco po `account_id`).
2. **Podkonta (*Sub-accounts / Account Sharding*) dla kont technicznych:** zamiast jednego konta `Platform:FeeRevenue`, tworzysz `64` lub `128` technicznych podkont (`Platform:FeeRevenue:shard_00` .. `shard_63`). Każda transakcja dopisuje prowizję do podkonta `hash(tx_id) % 64`, więc o każdy wiersz rywalizuje średnio **64 razy mniej** transakcji. Łączne saldo prowizji to suma `64` wierszy (lub okresowy wsadowy *sweep* na konto główne raz na godzinę).
3. **Odroczone sumowanie dla kont bez limitu ujemnego:** przy koncie przychodowym nie trzeba sprawdzać, czy saldo nie spadło poniżej zera. Dopisujesz więc tylko wpisy do `ledger_lines`, bez aktualizacji `accounts`, a saldo wyliczasz co kilka sekund. Konta kupujących muszą sprawdzać `balance >= amount`, ale ruch rozkłada się na wiele wierszy. Gorącym kontem może za to zostać duży sprzedawca podczas promocji. Uznania da się u niego księgować tak samo jak prowizję, a saldo dokładnie sprawdzać dopiero przy wypłacie.

Podkonta nie są darmowe: odczyt salda wymaga zsumowania wielu wierszy, a każda wypłata z takiego konta musi uwzględnić wszystkie. Stosuj je dla tych kilku kont, na których zmierzysz oczekiwanie na blokady (w PostgreSQL widać je w `pg_stat_activity` jako `wait_event_type = 'Lock'`).

Ile podkont potrzeba, wynika z tego samego rachunku. Przy `2 ms` na transakcję jeden wiersz przyjmie `500` operacji na sekundę, więc dla `2 000` wystarczyłyby teoretycznie cztery. Liczba `64` daje zapas na nierówny rozkład i dłuższe transakcje: gdy `COMMIT` z synchroniczną repliką wydłuży się do `10 ms`, jeden wiersz obsłuży `100` na sekundę i potrzeba ich już co najmniej `20`.

## Ćwiczenia

W obu zadaniach ustal, co w danej chwili wiadomo na pewno, a czego tylko się domyślasz.

1. **Podwójne kliknięcie + timeout PSP:** użytkownik klika „Zapłać 200 PLN”. Serwis zapisuje `PENDING` i wywołuje PSP. PSP pobiera pieniądze z karty, ale tuż przed wysłaniem odpowiedzi `200 OK` zrywa się połączenie TCP. Klient ponawia żądanie z tym samym `Idempotency-Key`. Co powinno się wydarzyć w bazie i wobec PSP?
2. **Projektowanie storno:** księgowy wykrył, że prowizja dla transakcji `#991` została naliczona błędnie (`15 PLN` zamiast `10 PLN`). Dlaczego nie wolno poprawić wiersza przez `UPDATE ledger_lines SET amount = 1000 WHERE tx_id = 991`? Jak to zapisać poprawnie?

<details><summary>Rozwiązania referencyjne</summary>

1. Serwis odnajduje w tabeli `idempotency_keys` istniejący klucz w stanie `IN_PROGRESS` / `PENDING` (nie uruchamia nowej rezerwacji). Wysyła do PSP zapytanie o status transakcji (lub ponawia wywołanie z **tym samym** `Idempotency-Key` po stronie PSP). PSP rozpoznaje klucz i zwraca wynik już wykonanej operacji (`SUCCEEDED`). Nasz serwis atomowo przechodzi ze stanu `PENDING` do `POSTED` (księgując wpis w księdze) i zwraca użytkownikowi `200 OK` — karta została obciążona **raz**. Jeśli PSP nie zna jeszcze wyniku, serwis odpowiada „w trakcie” i nie zakłada niepowodzenia.

   Dwa żądania z tym samym kluczem mogą też przyjść jednocześnie. Rozstrzyga to więz unikalności: wygrywa ten, komu uda się `INSERT`, a drugi dostaje informację, że operacja trwa.

2. Edycja historycznego wiersza łamie zasadę *append-only*, psuje ślad audytowy i może unieważnić już wygenerowane raporty finansowe z poprzednich dni. Poprawne rozwiązanie: dopisać nową, powiązaną transakcję korygującą (*adjustment/reversal*) na różnicę `500` groszy (`Debit: Platform:FeeRevenue 500`, `Credit: Merchant:Available 500`) z referencją `ref_tx_id = 991` i powodem korekty.

   Korekta sama potrzebuje klucza idempotencji i śladu, kto ją zlecił, bo to też operacja na pieniądzach. Jeśli sprzedawca zdążył wypłacić środki, przeniesienie `5 zł` z powrotem na jego konto nic nie psuje, ale korekta w przeciwną stronę wymagałaby reguły na ujemne saldo.

</details>

## Ściągawka

| Problem | Rozwiązanie |
|---|---|
| Reprezentacja kwot | Liczby całkowite w najmniejszej jednostce (`BIGINT` grosze/centy) + jawny kod waluty ISO 4217 |
| Integralność księgi | *Double-Entry Ledger* (*append-only*, `SUM(debit) == SUM(credit)`), korekty przez *reversal* |
| Komunikacja z PSP | Poza transakcją SQL; stan `PENDING` + `Idempotency-Key` + *reconciliation* T+1 |
| *Deadlocki* między kontami | Blokuj konta `FOR UPDATE` w stałej kolejności rosnącego `account_id` |
| *Hot Account* (konto prowizyjne) | `64` podkonta (*account sharding*) albo asynchroniczna agregacja bez blokowania wiersza salda |

## Podsumowanie

1. Podstawą systemu płatniczego jest niezmienna księga podwójnego zapisu (*Double-Entry Ledger*) w bazie ACID, z kwotami jako liczbami całkowitymi.
2. Zewnętrznego dostawcę płatności oddzielaj od transakcji bazodanowej przez stany pośrednie (`PENDING` → `POSTED`), klucze idempotencji oraz codzienny proces *reconciliation*.
3. Rywalizację o blokady na wspólnych kontach technicznych (*hot account*) ograniczysz przez podział na podkonta lub asynchroniczne wyliczanie sald kont nieograniczonych od dołu.

<!-- nawigacja -->

---

**Poprzednia część:** [5. Głębokie systemy rozproszone, sieć i skala globalna](../05-glebokie-systemy-rozproszone/10-chaos-engineering-weryfikacja.md) · **Następny moduł:** [2. Case Study: Czat grupowy i edytor kolaboracyjny real-time](02-czat-kolaboracja-real-time.md) · [Spis treści](../README.md#część-6-zaawansowane-case-studies)
