---
id: "3"
title: "Transakcje i współbieżność w jednej bazie"
difficulty: "intermediate"
section: "02-dane"
prerequisites:
  - "02-dane/02-modelowanie-danych.md"
---

# 3. Transakcje i współbieżność w jednej bazie

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [2. Modelowanie danych pod zapytania](02-modelowanie-danych.md)
- **Cele nauki:**
  1. Rozpoznawać w projekcie **utraconą aktualizację** (*lost update*), ***write skew*** i wyścig „sprawdź, potem wstaw”.
  2. Dobierać narzędzie do konkretnego wyścigu: atomowy `UPDATE`, blokadę `FOR UPDATE`, kolumnę z wersją, więzy integralności albo poziom `SERIALIZABLE`.
  3. Rozumieć, co w PostgreSQL gwarantują poziomy **Read Committed**, **Repeatable Read** i **Serializable**, a czego nie.
  4. Napisać w Go ponawianie transakcji po błędach `40001` i `40P01`.

---

Pasażer ma w aplikacji portmonetkę z kwotą 100 zł. Na telefonie kupuje bilet za 30 zł, a w tej samej sekundzie automat na przystanku pobiera z tej samej portmonetki 50 zł za bilet dla dziecka. Powinno zostać 20 zł. Zdarza się, że zostaje 50 zł albo 70 zł: jedna z opłat znika i nikt nie dostaje błędu.

Takie błędy są szczególnie kłopotliwe. Test z jednym użytkownikiem przechodzi, przegląd kodu widzi poprawny `BEGIN ... COMMIT`, a usterka pojawia się raz na kilka tysięcy operacji, wtedy, gdy dwa żądania trafią na siebie w czasie. Wychodzi na jaw przy uzgadnianiu kasy po miesiącu.

Ten moduł dotyczy sytuacji, w której **cała operacja mieści się w jednej bazie**. To przypadek dużo częstszy niż transakcje rozproszone z modułu 6 i warto go opanować wcześniej. Przypomnijmy słownik. **Transakcja** to grupa operacji traktowana jako całość. Cztery litery **ACID** to jej obietnice: **atomowość** (wykona się wszystko albo nic), **spójność** (więzy zdefiniowane w bazie nie zostaną złamane), **izolacja** (równoległe transakcje nie wchodzą sobie w drogę) i **trwałość** (po potwierdzeniu dane przetrwają awarię). Litera **I** ma haczyk: izolacja ma kilka poziomów, a domyślny w PostgreSQL nie chroni przed wszystkim.

## 1. Utracona aktualizacja: dlaczego `BEGIN ... COMMIT` nie wystarcza

Typowy kod obsługi płatności robi trzy rzeczy: odczytuje saldo, liczy w aplikacji nową wartość i zapisuje ją. Cały ciąg jest objęty transakcją. Oto tabela, na której pracują wszystkie przykłady w tej sekcji i w następnej:

```sql
CREATE TABLE portfele (
    pasazer_id bigint PRIMARY KEY,
    saldo_gr   integer NOT NULL CHECK (saldo_gr >= 0),
    wersja     integer NOT NULL DEFAULT 1
);
INSERT INTO portfele VALUES (7, 10000);
```

Kwoty są w groszach i w liczbach całkowitych, bo liczby zmiennoprzecinkowe nie potrafią dokładnie zapisać np. `0,10`. Każdy przykład z portfelem zaczyna się od salda `10000`, więc przed kolejnym przywróć je: `UPDATE portfele SET saldo_gr = 10000, wersja = 1;`.

Poniżej dwie sesje `psql` przeplecione w czasie. Czytaj od góry: `A>` i `B>` to dwa równoległe żądania.

```text
A> BEGIN;
B> BEGIN;
A> SELECT saldo_gr FROM portfele WHERE pasazer_id = 7;      -- 10000
B> SELECT saldo_gr FROM portfele WHERE pasazer_id = 7;      -- 10000
A> UPDATE portfele SET saldo_gr = 7000 WHERE pasazer_id = 7;   -- aplikacja A: 10000 - 3000
B> UPDATE portfele SET saldo_gr = 5000 WHERE pasazer_id = 7;   -- aplikacja B: 10000 - 5000
   ... B czeka
A> COMMIT;
   (B rusza dalej)
B> COMMIT;
A> SELECT saldo_gr FROM portfele WHERE pasazer_id = 7;      -- 5000
```

Saldo wynosi 50 zł, choć pobrano 80 zł ze 100 zł. Opłata A zniknęła.

### Jak to działa

`UPDATE` w sesji B rzeczywiście czekał: PostgreSQL blokuje zmieniany wiersz do końca transakcji, więc dwa zapisy nie wykonały się jednocześnie. Czekanie przyszło jednak za późno. Sesja B policzyła wartość `5000` na podstawie odczytu sprzed zmiany A i baza nie ma skąd wiedzieć, że ta liczba wynikała z nieaktualnego salda. Dla niej to zwykłe polecenie „ustaw 5000”.

Problem leży więc w odstępie między **odczytem** a **zapisem**, w którym ktoś inny może zmienić to, na czym opierasz decyzję. Ten schemat nazywa się ***read-modify-write*** (odczytaj, zmień, zapisz) i przewija się przez cały moduł. Sam `BEGIN ... COMMIT` gwarantuje, że twoje operacje zapiszą się razem, a nie to, że odczytane wcześniej dane pozostaną aktualne.

> **Pułapka (ORM ukrywa wyścig):** kod w rodzaju `portfel := repo.Get(id); portfel.Saldo -= kwota; repo.Save(portfel)` to dokładnie ten sam schemat, tylko nie widać w nim SQL-a. Przy przeglądzie szukaj każdego miejsca, w którym wartość zapisywana do bazy została policzona z wartości wcześniej odczytanej.

## 2. Cztery sposoby naprawy

### Atomowy `UPDATE`: niech liczy baza

Najprostsza naprawa usuwa odstęp. Zamiast czytać saldo i wysyłać gotową liczbę, wyślij **działanie** i warunek w jednym poleceniu:

```text
A> BEGIN;
B> BEGIN;
A> UPDATE portfele SET saldo_gr = saldo_gr - 3000
   WHERE pasazer_id = 7 AND saldo_gr >= 3000 RETURNING saldo_gr;   -- 7000
B> UPDATE portfele SET saldo_gr = saldo_gr - 5000
   WHERE pasazer_id = 7 AND saldo_gr >= 5000 RETURNING saldo_gr;
   ... B czeka
A> COMMIT;
   (B rusza dalej)                                                  -- 2000
B> COMMIT;
```

Zostaje 20 zł, tak jak powinno. Sesja B poczekała na blokadę, a potem PostgreSQL **ponownie odczytał najnowszą wersję wiersza**, sprawdził na niej warunek `WHERE` i dopiero wtedy odjął kwotę. Gdyby pieniędzy zabrakło, warunek nie byłby spełniony i polecenie zmieniłoby zero wierszy (`UPDATE 0`). Aplikacja traktuje to jako odmowę.

To rozwiązanie jest tanie, nie wymaga dodatkowych blokad i działa na domyślnym poziomie izolacji. Sięgaj po nie zawsze, gdy nową wartość da się wyrazić w SQL: liczniki, stany magazynowe, salda, przejścia statusu (`SET status = 'SOLD' WHERE status = 'HELD'`). Sprawdzaj przy tym liczbę zmienionych wierszy. Kod, który ją ignoruje, uzna odmowę za sukces.

### `SELECT ... FOR UPDATE`: zarezerwuj wiersz przed decyzją

Czasem decyzji nie da się zapisać jednym poleceniem, bo wymaga logiki w aplikacji, np. naliczenia zniżki zależnej od historii przejazdów. Wtedy zablokuj wiersz **już przy odczycie**:

```text
A> BEGIN;
B> BEGIN;
A> SELECT saldo_gr FROM portfele WHERE pasazer_id = 7 FOR UPDATE;   -- 10000
B> SELECT saldo_gr FROM portfele WHERE pasazer_id = 7 FOR UPDATE;
   ... B czeka
A> UPDATE portfele SET saldo_gr = 7000 WHERE pasazer_id = 7;
A> COMMIT;
   (B rusza dalej)                                                  -- 7000
B> UPDATE portfele SET saldo_gr = 2000 WHERE pasazer_id = 7;
B> COMMIT;
```

Sesja B nie dostała starej wartości `10000`. Czekała już na odczycie i zobaczyła `7000`, więc liczy dalej z aktualnych danych. Takie podejście nazywa się **blokowaniem pesymistycznym**: zakładasz, że konflikt się zdarzy, i z góry ustawiasz chętnych w kolejce.

Cena: wszyscy, którzy chcą tego samego wiersza, czekają przez **całą** twoją transakcję. Trzymaj ją więc krótką i nie wywołuj w niej niczego przez sieć. Zwykłe `SELECT` bez `FOR UPDATE` nie czekają, czytają ostatnią zatwierdzoną wersję.

Trzy dodatki przydają się w praktyce:

- `FOR UPDATE NOWAIT` zamiast czekać od razu zwraca błąd. Dobre, gdy lepiej powiedzieć użytkownikowi „ktoś właśnie to edytuje”.
- `FOR UPDATE SKIP LOCKED` pomija zablokowane wiersze. To podstawa kolejki zadań w tabeli, opisanej w module o brokerach.
- `SET LOCAL lock_timeout = '2s'` ogranicza czas czekania na blokadę w bieżącej transakcji. Bez limitu jedna zawieszona transakcja potrafi ustawić za sobą kolejkę, która zajmie całą pulę połączeń.

### Blokada optymistyczna: wykryj, że ktoś był szybszy

Trzecie podejście nie blokuje niczego z góry. Wiersz ma kolumnę `wersja`, a zapis udaje się tylko wtedy, gdy wersja się nie zmieniła od odczytu:

```text
A> SELECT saldo_gr, wersja FROM portfele WHERE pasazer_id = 7;   -- 10000, wersja 1
B> SELECT saldo_gr, wersja FROM portfele WHERE pasazer_id = 7;   -- 10000, wersja 1
A> UPDATE portfele SET saldo_gr = 7000, wersja = wersja + 1
   WHERE pasazer_id = 7 AND wersja = 1;                          -- UPDATE 1
B> UPDATE portfele SET saldo_gr = 5000, wersja = wersja + 1
   WHERE pasazer_id = 7 AND wersja = 1;                          -- UPDATE 0
```

`UPDATE 0` w sesji B to sygnał: dane się zmieniły, odczytaj je jeszcze raz i podejmij decyzję od nowa. Nazwa **optymistyczna** bierze się z założenia, że konflikty są rzadkie, więc nie warto za każdym razem stać w kolejce.

Ta metoda ma cechę, której nie mają dwie poprzednie: działa **między żądaniami HTTP**. Dyspozytor otwiera formularz linii, myśli pięć minut i klika „Zapisz”. Nie da się trzymać przez ten czas transakcji ani blokady, ale da się odesłać w formularzu numer wersji. W API HTTP służą do tego nagłówki `ETag` i `If-Match`, a konflikt zwraca się jako `412 Precondition Failed`.

Przy częstych konfliktach o ten sam wiersz blokada optymistyczna działa źle: większość prób kończy się niczym i ponowieniem. Wtedy lepsza jest kolejka, czyli atomowy `UPDATE` albo `FOR UPDATE`.

### Więzy integralności: reguła, której nie da się obejść

Osobna odmiana wyścigu dotyczy danych, których **jeszcze nie ma**. Kod sprawdza, czy pasażer subskrybuje już linię 175, nie znajduje nic i wstawia wiersz. Dwa szybkie kliknięcia wykonują to równolegle: obie sesje widzą zero wierszy, więc obie wstawiają. `FOR UPDATE` tu nie pomoże, bo nie ma wiersza, który można by zablokować.

Rozwiązaniem jest więz `UNIQUE`, pilnowany przez samą bazę:

```sql
CREATE TABLE subskrypcje (
    pasazer_id bigint,
    linia      text,
    UNIQUE (pasazer_id, linia)
);
```

```text
A> BEGIN;
B> BEGIN;
A> INSERT INTO subskrypcje VALUES (7, '175') ON CONFLICT DO NOTHING;   -- INSERT 0 1
B> INSERT INTO subskrypcje VALUES (7, '175') ON CONFLICT DO NOTHING;
   ... B czeka
A> COMMIT;
   (B rusza dalej)                                                     -- INSERT 0 0
B> COMMIT;
```

Druga sesja czeka, aż rozstrzygnie się los pierwszej, i nie wstawia duplikatu. `INSERT 0 0` mówi aplikacji, że subskrypcja już istniała.

PostgreSQL ma też więzy dla reguł szerszych niż równość. Autobus nie może mieć dwóch przydziałów, których godziny się **nakładają**. To opisuje więz wykluczający `EXCLUDE`:

```sql
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE przydzialy (
    pojazd_id bigint    NOT NULL,
    kierowca  text      NOT NULL,
    okres     tstzrange NOT NULL,
    EXCLUDE USING gist (pojazd_id WITH =, okres WITH &&)
);
```

Czytaj go tak: nie mogą istnieć dwa wiersze, w których `pojazd_id` jest równy (`=`) **i** okresy mają część wspólną (`&&`). `tstzrange` to przedział czasu ze strefą, a rozszerzenie `btree_gist` pozwala połączyć w jednym indeksie zwykłe porównanie z porównaniem przedziałów.

```text
A> BEGIN;
B> BEGIN;
A> INSERT INTO przydzialy VALUES (102, 'Alex', '[2026-12-31 06:00+01, 2026-12-31 14:00+01)');
B> INSERT INTO przydzialy VALUES (102, 'Kim',  '[2026-12-31 13:00+01, 2026-12-31 21:00+01)');
   ... B czeka
A> COMMIT;
   (B rusza dalej)
ERROR:  conflicting key value violates exclusion constraint "przydzialy_pojazd_id_okres_excl"
B> ROLLBACK;
```

Nawias `[` oznacza, że początek należy do przedziału, a `)`, że koniec nie należy. Dzięki temu przydział `14:00–22:00` po `06:00–14:00` jest dozwolony.

Więzy mają przewagę, której nie daje żaden kod aplikacji: obowiązują **wszystkich** piszących do bazy, także skrypt migracyjny, drugi serwis i osobę poprawiającą dane ręcznie o drugiej w nocy. Jeśli regułę da się wyrazić więzem, zrób to nawet wtedy, gdy sprawdzasz ją także w kodzie dla czytelniejszego komunikatu.

| Narzędzie | Kiedy | Co kosztuje |
|---|---|---|
| Atomowy `UPDATE ... WHERE` | Nową wartość i warunek da się zapisać w SQL | Prawie nic; trzeba sprawdzać liczbę zmienionych wierszy |
| `SELECT ... FOR UPDATE` | Decyzja wymaga logiki w aplikacji, konflikty częste | Kolejka na czas transakcji; ryzyko deadlocka |
| Kolumna `wersja` | Konflikty rzadkie; edycja trwa dłużej niż jedno żądanie | Ponowienia albo błąd pokazany użytkownikowi |
| `UNIQUE`, `EXCLUDE`, `CHECK` | Regułę da się opisać na poziomie wierszy | Indeks do utrzymania; błąd trzeba przetłumaczyć na komunikat |

## 3. Poziomy izolacji i MVCC

Dotychczasowe narzędzia wymagają, żeby w każdym zagrożonym miejscu pamiętać o wyścigu. **Poziom izolacji** to drugie podejście: mówisz bazie, jak mocno ma oddzielać transakcje od siebie, a ona pilnuje tego sama.

### Skąd baza bierze „stare” wersje

PostgreSQL używa **MVCC** (*multiversion concurrency control*). `UPDATE` nie nadpisuje wiersza, tylko tworzy jego nową wersję, a starą zostawia, dopóki ktoś może jej potrzebować. Każda transakcja czyta przez **migawkę** (*snapshot*): zbiór wersji widocznych w określonej chwili. Dzięki temu czytający nie blokują piszących, a piszący czytających. Stare wersje sprząta później proces `VACUUM`.

Poziomy różnią się głównie tym, **kiedy** migawka powstaje i co się dzieje przy konflikcie.

### Read Committed (domyślny)

Każde **polecenie** dostaje świeżą migawkę. Widzi wszystko, co zostało zatwierdzone przed jego rozpoczęciem. Dwa takie same `SELECT` w jednej transakcji mogą więc zwrócić różne wyniki:

```text
A> BEGIN ISOLATION LEVEL READ COMMITTED;
A> SELECT saldo_gr FROM portfele WHERE pasazer_id = 7;       -- 10000
B> UPDATE portfele SET saldo_gr = 1 WHERE pasazer_id = 7;    -- zatwierdzone od razu
A> SELECT saldo_gr FROM portfele WHERE pasazer_id = 7;       -- 1
A> COMMIT;
```

To **niepowtarzalny odczyt** (*non-repeatable read*). W obsłudze pojedynczych żądań zwykle nie szkodzi. Szkodzi w raporcie, który liczy sumę jednym zapytaniem, a szczegóły drugim: liczby mogą się nie zgadzać.

### Repeatable Read

Cała **transakcja** pracuje na jednej migawce, zrobionej przy pierwszym poleceniu (nie przy samym `BEGIN`). Ten sam przykład daje dwa razy `10000`. Do raportów i eksportów to właściwy poziom.

A co, gdy taka transakcja chce zmienić wiersz, który ktoś inny zmienił po powstaniu migawki?

```text
A> BEGIN ISOLATION LEVEL REPEATABLE READ;
B> BEGIN ISOLATION LEVEL REPEATABLE READ;
A> SELECT saldo_gr FROM portfele WHERE pasazer_id = 7;          -- 10000
B> SELECT saldo_gr FROM portfele WHERE pasazer_id = 7;          -- 10000
A> UPDATE portfele SET saldo_gr = 7000 WHERE pasazer_id = 7;
B> UPDATE portfele SET saldo_gr = 5000 WHERE pasazer_id = 7;
   ... B czeka
A> COMMIT;
   (B rusza dalej)
ERROR:  could not serialize access due to concurrent update
B> ROLLBACK;
```

To ten sam scenariusz co na początku modułu, ale tym razem utracona aktualizacja **nie dochodzi do skutku**: baza przerywa transakcję B błędem o kodzie `40001`. Nic się samo nie naprawiło. Aplikacja musi powtórzyć całą transakcję od początku (kod w sekcji 5).

### Serializable

Najsilniejszy poziom obiecuje, że wynik będzie taki, **jak gdyby transakcje wykonały się jedna po drugiej** w jakiejś kolejności. Nie musisz wtedy zgadywać, które przeploty są groźne. PostgreSQL nie ustawia przy tym transakcji w kolejce. Śledzi, co która przeczytała i co zapisała (technika **SSI**, *Serializable Snapshot Isolation*), a gdy wykryje układ, którego nie da się ułożyć w kolejność, przerywa jedną z nich błędem `40001`.

| Anomalia | Read Committed | Repeatable Read | Serializable |
|---|---|---|---|
| Odczyt niezatwierdzonych danych (*dirty read*) | niemożliwy | niemożliwy | niemożliwy |
| Niepowtarzalny odczyt | **możliwy** | niemożliwy | niemożliwy |
| Nowe wiersze pojawiające się w trakcie (*phantom read*) | **możliwy** | niemożliwy | niemożliwy |
| Utracona aktualizacja przez *read-modify-write* | **możliwa** | przerwana błędem `40001` | przerwana błędem `40001` |
| *Write skew* (sekcja 4) | **możliwy** | **możliwy** | przerwany błędem `40001` |

Tabela opisuje **PostgreSQL**. Te same nazwy znaczą co innego w innych bazach, więc przy zmianie silnika sprawdź dokumentację, zamiast przenosić przyzwyczajenia. MySQL z InnoDB domyślnie używa Repeatable Read, a nie Read Committed. W Oracle poziom nazwany `SERIALIZABLE` to izolacja migawkowa, która przepuszcza *write skew*. PostgreSQL przyjmuje też `READ UNCOMMITTED`, ale traktuje go jak Read Committed.

## 4. *Write skew*: każdy zapis poprawny, wynik błędny

Reguła dyspozytorni brzmi: na nocnej zmianie **co najmniej jedna osoba** musi być na dyżurze. Alex i Kim są wpisane na tę samą noc i obie chcą z niej zejść. Aplikacja sprawdza, czy zostanie ktoś jeszcze, i dopiero wtedy zapisuje zmianę.

```sql
CREATE TABLE dyzury (
    noc         date    NOT NULL,
    dyspozytor  text    NOT NULL,
    na_dyzurze  boolean NOT NULL,
    PRIMARY KEY (noc, dyspozytor)
);
INSERT INTO dyzury VALUES ('2026-12-31','Alex',true), ('2026-12-31','Kim',true);
```

Każdy przeplot poniżej zaczyna się od dwóch osób na dyżurze, więc przed kolejnym przywróć ten stan: `UPDATE dyzury SET na_dyzurze = true;`.

```mermaid
sequenceDiagram
    participant A as Transakcja Alex
    participant DB as PostgreSQL
    participant B as Transakcja Kim
    A->>DB: ile osób na dyżurze?
    DB-->>A: 2
    B->>DB: ile osób na dyżurze?
    DB-->>B: 2
    A->>DB: Alex: na_dyzurze = false
    B->>DB: Kim: na_dyzurze = false
    A->>DB: COMMIT
    B->>DB: COMMIT
    Note over DB: na dyżurze: 0 osób
```

Na poziomie Repeatable Read obie transakcje kończą się powodzeniem, a zapytanie po nich zwraca `0`. Nikt nie nadpisał cudzej zmiany, bo każda transakcja zmieniła **inny** wiersz. Zepsuła się reguła dotycząca **zbioru** wierszy. To właśnie ***write skew***: dwie transakcje czytają te same dane, na ich podstawie zapisują w różne miejsca i razem łamią warunek, który każda osobno zachowała.

Ten sam kształt mają: dwie rezerwacje ostatniej sali na nakładające się godziny (bez więzu `EXCLUDE`), dwa wydatki mieszczące się osobno w limicie działu, ale nie razem, i dwie osoby rejestrujące tę samą nazwę użytkownika bez więzu `UNIQUE`.

Ten sam przeplot na poziomie `SERIALIZABLE`:

```text
A> BEGIN ISOLATION LEVEL SERIALIZABLE;
B> BEGIN ISOLATION LEVEL SERIALIZABLE;
A> SELECT count(*) FROM dyzury WHERE noc = '2026-12-31' AND na_dyzurze;     -- 2
B> SELECT count(*) FROM dyzury WHERE noc = '2026-12-31' AND na_dyzurze;     -- 2
A> UPDATE dyzury SET na_dyzurze = false WHERE noc = '2026-12-31' AND dyspozytor = 'Alex';
B> UPDATE dyzury SET na_dyzurze = false WHERE noc = '2026-12-31' AND dyspozytor = 'Kim';
A> COMMIT;
B> COMMIT;
ERROR:  could not serialize access due to read/write dependencies among transactions
HINT:  The transaction might succeed if retried.
```

Zwróć uwagę, że błąd pojawił się dopiero przy `COMMIT`. Kod, który sprawdza błędy tylko po `UPDATE`, a wynik zatwierdzenia ignoruje, powie użytkownikowi „zapisano”, choć nic nie zostało zapisane.

### Alternatywa: zablokuj to, na czym opierasz decyzję

Na domyślnym poziomie też da się to naprawić, blokując wszystkie wiersze, z których wynika decyzja:

```text
A> BEGIN;
B> BEGIN;
A> SELECT dyspozytor FROM dyzury
   WHERE noc = '2026-12-31' AND na_dyzurze ORDER BY dyspozytor FOR UPDATE;   -- Alex, Kim
B> SELECT dyspozytor FROM dyzury
   WHERE noc = '2026-12-31' AND na_dyzurze ORDER BY dyspozytor FOR UPDATE;
   ... B czeka
A> UPDATE dyzury SET na_dyzurze = false WHERE noc = '2026-12-31' AND dyspozytor = 'Alex';
A> COMMIT;
   (B rusza dalej)                                                           -- tylko Kim
B> ROLLBACK;
```

Po odczekaniu sesja B widzi, że na dyżurze została już tylko jedna osoba, i odmawia. Blokada działa jednak tylko na **istniejących** wierszach. Gdy regułę łamie **wstawienie** nowego (np. suma wydatków nie może przekroczyć limitu), nie ma czego zablokować. Masz wtedy trzy wyjścia:

1. **Zablokować wiersz nadrzędny**, np. `SELECT ... FROM dzialy WHERE id = 3 FOR UPDATE` przed policzeniem wydatków. Wszystkie operacje na jednym dziale ustawiają się w kolejce. Działa, o ile **każde** miejsce w kodzie o tym pamięta.
2. **Wyrazić regułę więzem**, jeśli się da (`UNIQUE`, `EXCLUDE`, licznik w wierszu z `CHECK`).
3. **Użyć `SERIALIZABLE`** i ponawiać po `40001`.

Gwarancja `SERIALIZABLE` obejmuje tylko transakcje, które same działają na tym poziomie. Jedna ścieżka kodu na Read Committed, zapisująca do tych samych tabel, potrafi ją obejść. Ustaw więc poziom dla całego modułu pracującego na tych danych, np. we wspólnej funkcji z następnej sekcji.

Koszt `SERIALIZABLE` to dodatkowa praca bazy na śledzenie zależności i przerwane transakcje, których liczba rośnie z obciążeniem i długością transakcji. Długie zapytania bez indeksu pogarszają sytuację, bo czytają dużo i przez to częściej wchodzą w konflikt. Długi raport tylko do odczytu możesz uruchomić jako `SERIALIZABLE READ ONLY DEFERRABLE`: poczeka na bezpieczną migawkę, a potem wykona się bez ryzyka przerwania.

## 5. Ponawianie transakcji w Go

Repeatable Read i Serializable przerzucają część pracy na aplikację: błąd `40001` to normalny element działania, a nie awaria. To samo dotyczy deadlocka, kod `40P01`. W obu przypadkach baza wycofała transakcję i **bezpiecznie jest powtórzyć ją w całości**.

Funkcja `wTransakcji` poniżej robi to w jednym miejscu dla wszystkich operacji. Dostaje ciało transakcji jako argument, więc ponowienie zaczyna od nowa także odczyty. To konieczne, bo decyzja podjęta na starych danych jest właśnie tym, co się nie udało.

```go
var errOstatni = errors.New("odmowa: to ostatnia osoba na dyżurze")

// wTransakcji powtarza całą transakcję po błędzie serializacji lub deadlocku.
func wTransakcji(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	const maxProb = 5
	var err error
	for proba := 1; proba <= maxProb; proba++ {
		err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.Serializable}, fn)

		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || (pgErr.Code != "40001" && pgErr.Code != "40P01") {
			return err // sukces albo błąd, którego ponowienie nie naprawi
		}
		log.Printf("próba %d: konflikt %s, powtarzam", proba, pgErr.Code)

		pauza := time.Duration(rand.IntN(10<<proba)) * time.Millisecond
		select {
		case <-time.After(pauza):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return fmt.Errorf("po %d próbach: %w", maxProb, err)
}
```

`pgx.BeginTxFunc` otwiera transakcję, wywołuje `fn`, a potem robi `COMMIT`, gdy `fn` zwróciła `nil`, albo `ROLLBACK`, gdy zwróciła błąd. Błąd z samego `COMMIT` też wraca jako wynik, więc pętla go widzi. Pauza jest losowa i rośnie z numerem próby, żeby dwie transakcje, które właśnie się zderzyły, nie ruszyły znów w tej samej chwili. Limit prób chroni przed sytuacją, w której bardzo gorący wiersz wywołuje nieskończone ponawianie.

Ciało transakcji dla dyżurów wygląda już zwyczajnie, bez żadnych blokad:

```go
func zejdzZDyzuru(ctx context.Context, pool *pgxpool.Pool, noc, kto string) error {
	return wTransakcji(ctx, pool, func(tx pgx.Tx) error {
		var ilu int
		err := tx.QueryRow(ctx,
			`SELECT count(*) FROM dyzury WHERE noc = $1 AND na_dyzurze`, noc).Scan(&ilu)
		if err != nil {
			return err
		}
		if ilu < 2 {
			return errOstatni
		}
		time.Sleep(50 * time.Millisecond) // wymusza nałożenie się transakcji w tym przykładzie
		_, err = tx.Exec(ctx,
			`UPDATE dyzury SET na_dyzurze = false WHERE noc = $1 AND dyspozytor = $2`, noc, kto)
		return err
	})
}
```

<details><summary>Pełny program: <code>main.go</code></summary>

```go
// plik: main.go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errOstatni = errors.New("odmowa: to ostatnia osoba na dyżurze")

// wTransakcji powtarza całą transakcję po błędzie serializacji lub deadlocku.
func wTransakcji(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	const maxProb = 5
	var err error
	for proba := 1; proba <= maxProb; proba++ {
		err = pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.Serializable}, fn)

		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || (pgErr.Code != "40001" && pgErr.Code != "40P01") {
			return err // sukces albo błąd, którego ponowienie nie naprawi
		}
		log.Printf("próba %d: konflikt %s, powtarzam", proba, pgErr.Code)

		pauza := time.Duration(rand.IntN(10<<proba)) * time.Millisecond
		select {
		case <-time.After(pauza):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return fmt.Errorf("po %d próbach: %w", maxProb, err)
}

func zejdzZDyzuru(ctx context.Context, pool *pgxpool.Pool, noc, kto string) error {
	return wTransakcji(ctx, pool, func(tx pgx.Tx) error {
		var ilu int
		err := tx.QueryRow(ctx,
			`SELECT count(*) FROM dyzury WHERE noc = $1 AND na_dyzurze`, noc).Scan(&ilu)
		if err != nil {
			return err
		}
		if ilu < 2 {
			return errOstatni
		}
		time.Sleep(50 * time.Millisecond) // wymusza nałożenie się transakcji w tym przykładzie
		_, err = tx.Exec(ctx,
			`UPDATE dyzury SET na_dyzurze = false WHERE noc = $1 AND dyspozytor = $2`, noc, kto)
		return err
	})
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	var wg sync.WaitGroup
	for _, kto := range []string{"Alex", "Kim"} {
		wg.Go(func() {
			if err := zejdzZDyzuru(ctx, pool, "2026-12-31", kto); err != nil {
				fmt.Printf("%s: %v\n", kto, err)
				return
			}
			fmt.Printf("%s: zmiana przyjęta\n", kto)
		})
	}
	wg.Wait()
}
```

</details>

Uruchomienie wymaga bazy z tabelą `dyzury` i adresu w zmiennej `DATABASE_URL`:

```bash
go mod init dyzur && go mod tidy
DATABASE_URL="postgres://localhost:5432/lab" go run .
```

```text
// Przykładowe wyjście (kto wygrywa, zależy od przebiegu):
próba 1: konflikt 40001, powtarzam
Alex: zmiana przyjęta
Kim: odmowa: to ostatnia osoba na dyżurze
```

Jedna transakcja zatwierdziła się od razu. Druga dostała `40001`, wykonała się ponownie, tym razem zobaczyła jedną osobę na dyżurze i odmówiła zgodnie z regułą.

> **Pułapka (skutki uboczne wewnątrz ponawianej transakcji):** ciało funkcji może wykonać się kilka razy. Jeśli wyślesz w nim e-mail albo wywołasz bramkę płatniczą, zrobisz to kilka razy, a `ROLLBACK` tego nie cofnie. W transakcji zostaw tylko operacje na bazie, a zamiar wysłania zapisz do tabeli `outbox` (moduł 6).

## 6. Deadlock: dwie transakcje czekają na siebie

Blokady wprowadzają nowy sposób na kłopoty. Sesja A przelewa pieniądze z portfela 7 na 8, a sesja B w tym samym czasie z 8 na 7:

```text
-- najpierw drugi portfel: INSERT INTO portfele VALUES (8, 10000);
A> BEGIN;
B> BEGIN;
A> UPDATE portfele SET saldo_gr = saldo_gr - 100 WHERE pasazer_id = 7;
B> UPDATE portfele SET saldo_gr = saldo_gr - 100 WHERE pasazer_id = 8;
A> UPDATE portfele SET saldo_gr = saldo_gr + 100 WHERE pasazer_id = 8;
   ... A czeka
B> UPDATE portfele SET saldo_gr = saldo_gr + 100 WHERE pasazer_id = 7;
ERROR:  deadlock detected
```

A czeka na wiersz 8 trzymany przez B, B czeka na wiersz 7 trzymany przez A. Żadna nie może ruszyć. PostgreSQL wykrywa taki cykl po czasie `deadlock_timeout` (domyślnie `1 s`) i przerywa jedną z transakcji.

Zapobiega temu **stała kolejność blokowania**: zawsze najpierw wiersz o mniejszym identyfikatorze, niezależnie od kierunku przelewu. Wtedy B czeka już na pierwszym kroku, nie trzymając niczego, czego A mogłaby potrzebować. Ponawianie z sekcji 5 warto mieć i tak, bo blokady biorą się też z kluczy obcych i indeksów, których kolejności nie kontrolujesz w całości.

## 7. Długie transakcje: cichy zabójca wydajności

Wszystkie opisane narzędzia mają wspólne założenie, że transakcja trwa milisekundy. Transakcja otwarta przez 30 sekund, np. dlatego, że w środku czeka na odpowiedź z zewnętrznego API, szkodzi na trzy sposoby:

1. **Trzyma blokady**, więc inni ustawiają się w kolejce.
2. **Trzyma połączenie z puli.** Przy puli 20 połączeń wystarczy 20 takich żądań, żeby cała aplikacja stanęła, także w częściach niezwiązanych z płatnościami.
3. **Wstrzymuje sprzątanie.** `VACUUM` nie może usunąć wersji wierszy, które ta transakcja mogłaby jeszcze zobaczyć, więc tabele i indeksy puchną.

Reguła projektowa: **żadnych wywołań sieciowych wewnątrz transakcji**. Proces wymagający rozmowy ze światem zewnętrznym dziel na krótkie transakcje ze stanem pośrednim w bazie (`HELD`, `PENDING`), jak w studium o rezerwacji biletów. Jako zabezpieczenie ustaw `idle_in_transaction_session_timeout`, który rozłącza sesję pozostawioną z otwartą transakcją.

Gdy operacja naprawdę obejmuje dwie bazy albo zewnętrzny system, żaden poziom izolacji nie pomoże. To temat modułu 6 o Outboxie i Sadze.

## Ćwiczenia

Przy każdym zadaniu narysuj dwie transakcje obok siebie i przesuwaj je w czasie, aż znajdziesz zły przeplot.

1. **Ostatnie miejsce:** kod rezerwacji robi `SELECT wolne FROM kursy WHERE id = $1`, sprawdza w Go `wolne > 0`, a potem `UPDATE kursy SET wolne = $2` z wartością `wolne - 1`. Opisz przeplot, który sprzeda dwa bilety na jedno miejsce, i napraw to najtańszym sposobem.
2. **Limit subskrypcji:** regulamin pozwala pasażerowi mieć najwyżej 5 alertów o liniach. Kod liczy wiersze w `subskrypcje` i jeśli jest ich mniej niż 5, wstawia kolejny. Dlaczego `SELECT ... FOR UPDATE` na tych wierszach nie zamyka problemu i co proponujesz?
3. **Raport księgowy:** nocny raport najpierw liczy sumę sprzedaży, a potem pobiera listę transakcji. Czasem suma nie zgadza się z listą. Wyjaśnij dlaczego i wskaż poziom izolacji.

<details><summary>Rozwiązania referencyjne</summary>

1. Obie transakcje odczytują `wolne = 1`, obie uznają, że miejsce jest, i obie zapisują `0`. Sprzedano dwa bilety, a licznik wygląda poprawnie. Naprawa to atomowy `UPDATE`:

   ```sql
   UPDATE kursy SET wolne = wolne - 1 WHERE id = $1 AND wolne > 0;
   ```

   Zero zmienionych wierszy oznacza brak miejsc. Warto dodać `CHECK (wolne >= 0)` jako drugą linię obrony: nawet błędna ścieżka w innym miejscu kodu nie zapisze liczby ujemnej.

2. `FOR UPDATE` blokuje tylko wiersze, które **istnieją**. Dwie transakcje zablokują te same 4 subskrypcje po kolei, ale druga po odczekaniu nie zobaczy wiersza wstawionego przez pierwszą w swoim zapytaniu sprzed czekania, a przy zerze subskrypcji nie ma w ogóle czego blokować. Dwa dobre rozwiązania: zablokować wiersz pasażera (`SELECT 1 FROM pasazerowie WHERE id = $1 FOR UPDATE`) i **dopiero potem** policzyć subskrypcje osobnym poleceniem, albo wykonać operację na `SERIALIZABLE` z ponawianiem. Pierwsze jest tańsze i czytelne, o ile to jedyne miejsce, które dodaje subskrypcje.

   Kolejność ma znaczenie: na Read Committed polecenie wykonane **po** uzyskaniu blokady dostaje świeżą migawkę i widzi wiersz wstawiony przez poprzednią transakcję.

3. Na domyślnym Read Committed każde z dwóch zapytań ma własną migawkę. Sprzedaż zatwierdzona między nimi trafia na listę, ale nie do sumy. Wystarczy `BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY`, a oba zapytania zobaczą ten sam stan. Można też policzyć sumę i listę jednym zapytaniem z funkcją okna, bo jedno polecenie ma zawsze jedną migawkę.

</details>

## Ściągawka

| Objaw lub potrzeba | Rozwiązanie |
|---|---|
| Nowa wartość wynika ze starej (saldo, licznik) | Atomowy `UPDATE ... SET x = x - $1 WHERE ... AND x >= $1` |
| Decyzja w kodzie na podstawie jednego wiersza | `SELECT ... FOR UPDATE` w krótkiej transakcji |
| Edycja trwająca między żądaniami | Kolumna `wersja`, `If-Match`, odpowiedź `412` |
| „Sprawdź, czy istnieje, potem wstaw” | `UNIQUE` + `ON CONFLICT` |
| Zakaz nakładania się okresów | `EXCLUDE USING gist (... WITH &&)` |
| Reguła dotyczy zbioru wierszy (*write skew*) | `SERIALIZABLE` z ponawianiem albo blokada wiersza nadrzędnego |
| Spójny raport z wielu zapytań | `REPEATABLE READ READ ONLY` |
| Błąd `40001` lub `40P01` | Powtórz **całą** transakcję, z limitem i losową pauzą |

## Podsumowanie

1. Transakcja sama z siebie nie chroni przed wyścigiem. Groźny jest każdy odstęp między odczytem a zapisem, który od niego zależy.
2. Zacznij od narzędzi najbardziej lokalnych: atomowego `UPDATE` i więzów. Działają na domyślnym poziomie i obowiązują także tych, którzy o wyścigu nie pamiętają.
3. Read Committed przepuszcza utracone aktualizacje i *write skew*, Repeatable Read przepuszcza *write skew*, a Serializable usuwa oba kosztem ponowień, które musisz napisać.
4. Transakcje trzymaj krótkie i bez wywołań sieciowych.

<!-- nawigacja -->

---

**Poprzedni moduł:** [2. Modelowanie danych pod zapytania](02-modelowanie-danych.md) · **Następny moduł:** [4. Replikacja, partycjonowanie i sharding](04-replikacja-sharding.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
