---
id: "2"
title: "Modelowanie danych pod zapytania"
difficulty: "intermediate"
section: "02-dane"
prerequisites:
  - "02-dane/01-wybor-bazy.md"
---

# 2. Modelowanie danych pod zapytania

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [1. Jak wybierać bazę danych (RDBMS vs NoSQL vs OLAP)](01-wybor-bazy.md)
- **Cele nauki:**
  1. Wyprowadzać model danych z listy operacji systemu, a nie z nazw ekranów ani klas.
  2. Dobierać klucze, stosować **normalizację** i wiedzieć, po czym poznać, że jej brakuje.
  3. Zapisywać reguły biznesowe jako **więzy** bazy danych.
  4. Projektować **indeksy** pod konkretne zapytania i sprawdzać je planem `EXPLAIN`.
  5. Świadomie **denormalizować** i wskazać, kto pilnuje zgodności kopii.

---

Kod aplikacji można przepisać w kilka tygodni. Tabela, która przez dwa lata zebrała sto milionów wierszy i z której korzystają trzy serwisy, raporty i nocny eksport, zostaje na długo. Każda zmiana jej kształtu wymaga migracji bez przestoju, uzupełniania starych danych i uzgodnień z wszystkimi czytającymi. Dlatego model danych to jedne z drzwi jednokierunkowych z pierwszego modułu tutorialu.

Źle dobrany model rzadko objawia się od razu. Po roku zapytania do historii biletów trwają sekundy, ta sama cena ma w dwóch miejscach dwie wartości, a dodanie drugiego operatora wymaga zmiany klucza w dwunastu tabelach. Ten moduł pokazuje, jak dojść od wymagań do tabel, czyli jak wykonać krok 3 metodyki („rdzeń modelu danych”). Przykłady są w PostgreSQL, bo to domyślny wybór z modułu 1.

Po drodze są: spis operacji, który poprzedza rysowanie tabel, klucze, normalizacja i sytuacje, w których kopia danych jest uzasadniona, więzy i indeksy, historia zmian, a na koniec modelowanie w bazach bez `JOIN`.

## 1. Zacznij od listy operacji

Częsty sposób modelowania wygląda tak: wypisać rzeczowniki z opisu (pasażer, bilet, taryfa), zrobić z każdego tabelę i na tym skończyć. To dobry początek encji, ale o indeksach, podziale tabel i dopuszczalnych kopiach nic jeszcze nie mówi. Te decyzje wynikają z tego, **jak dane będą czytane i zapisywane**. Zestaw typowych operacji nazywa się **wzorcami dostępu** (*access patterns*).

Dla aplikacji biletowej miejskiego SIP lista może wyglądać tak:

| Operacja | Jak często (szczyt) | Ile czasu wolno | Jak świeże dane |
|---|---|---|---|
| Kup bilet | `30/s` | `< 500 ms` | natychmiast, bez duplikatów |
| Pokaż moje ostatnie 20 biletów | `200/s` | `< 50 ms` | autor widzi swój zakup od razu |
| Kontroler: czy pasażer ma aktywny bilet | `20/s` | `< 100 ms` | natychmiast |
| Zwróć bilet | rzadko | sekundy | natychmiast |
| Raport: sprzedaż dzienna wg taryfy | kilka razy dziennie | sekundy | może być sprzed godziny |

Liczby to założenia, jak przy szacowaniu z modułu 3 części 1, i nie muszą być dokładne. Mają pokazać, które operacje są częste i pilne, a które rzadkie. Model optymalizujesz pod pierwsze, a drugie mają się tylko dać wykonać.

Przy każdej operacji dopisz jeszcze jedno: **co w niej nie może się zdarzyć**. „Nie sprzedać tego samego miejsca dwa razy”, „nie zgubić wpłaty”, „pasażer nie widzi cudzych biletów”. Z tych zdań powstaną więzy z sekcji 4 i transakcje z następnego modułu.

## 2. Encje, związki i klucze

**Encja** to rzecz, o której system przechowuje dane i którą da się jednoznacznie wskazać: pasażer, bilet, taryfa. **Związek** mówi, jak encje się łączą. Jeden pasażer ma wiele biletów, a każdy bilet należy do jednego pasażera (**jeden do wielu**, `1:N`). Linia zatrzymuje się na wielu przystankach, a przez przystanek jedzie wiele linii (**wiele do wielu**, `N:M`). Związek wiele do wielu zapisuje się w osobnej **tabeli łączącej**, która często ma własne dane, np. kolejność przystanku na trasie.

```mermaid
erDiagram
    PASAZER ||--o{ BILET : kupuje
    TARYFA ||--o{ BILET : okresla
    LINIA ||--o{ PRZYSTANEK_LINII : ma
    PRZYSTANEK ||--o{ PRZYSTANEK_LINII : wystepuje
    PASAZER ||--o{ ALERT : ustawia
    LINIA ||--o{ ALERT : dotyczy
```

Diagram czytaj od strony znaczków: `||` to „dokładnie jeden”, a `o{` to „zero lub więcej”.

### Klucz naturalny czy sztuczny

**Klucz główny** to kolumna lub zestaw kolumn, który jednoznacznie identyfikuje wiersz. **Klucz naturalny** istnieje w świecie poza bazą: numer linii, adres e-mail, numer rejestracyjny. **Klucz sztuczny** (*surrogate key*) to identyfikator nadany tylko na potrzeby systemu.

Klucze naturalne kuszą, ale potrafią się zmienić. Linia `175` po reorganizacji sieci staje się linią `E-5`, pasażer zmienia e-mail, pojazd dostaje nową tablicę. Jeśli taka wartość jest kluczem głównym, trzeba ją poprawić we wszystkich tabelach, które się do niej odwołują. Bezpieczny układ to klucz sztuczny jako główny i klucz naturalny z więzem `UNIQUE` obok.

Na klucz sztuczny są dwie rozsądne możliwości:

- **`bigint` generowany przez bazę** (`GENERATED ALWAYS AS IDENTITY`): mały, rosnący, dobry dla indeksów. Zdradza liczbę rekordów i kolejność, więc nie powinien być jedyną ochroną przed zgadywaniem cudzych adresów (autoryzacja i tak musi być sprawdzana, o czym mówi moduł o bezpieczeństwie).
- **UUIDv7**: 128 bitów, z czasem na początku, więc nowe wartości trafiają na koniec indeksu. Można go wygenerować w aplikacji przed zapisem i bez pytania bazy, co przydaje się przy wielu serwisach, pracy offline i kluczach idempotentności. PostgreSQL 18 ma funkcję `uuidv7()`, a w starszych wersjach identyfikator generuje aplikacja.

Losowe **UUIDv4** jako klucz główny dużej tabeli rozrzuca zapisy po całym indeksie, co opisuje moduł o silnikach składowania.

## 3. Normalizacja: jeden fakt w jednym miejscu

Wyobraź sobie, że ktoś trzyma wszystko w jednej tabeli:

| bilet_id | email | taryfa | cena_taryfy | wazny_min |
|---|---|---|---|---|
| 1 | ola@example.org | 75 minut | 4,40 | 75 |
| 2 | jan@example.org | 75 minut | 4,40 | 75 |
| 3 | ola@example.org | 20 minut | 3,40 | 20 |

Wygląda wygodnie, bo do wyświetlenia biletu nie trzeba żadnego `JOIN`. Kłopoty nazywają się **anomaliami**:

- **Anomalia aktualizacji:** zmiana czasu ważności taryfy wymaga poprawienia milionów wierszy. Jeśli operacja przerwie się w połowie, ta sama taryfa ma dwa czasy ważności.
- **Anomalia wstawiania:** nowej taryfy nie da się zapisać, dopóki ktoś nie kupi na nią biletu.
- **Anomalia usuwania:** skasowanie ostatniego biletu dobowego usuwa informację, że taka taryfa istnieje i ile kosztuje.

**Normalizacja** usuwa te anomalie przez rozdzielenie faktów na tabele. Jej kolejne stopnie nazywa się postaciami normalnymi. W codziennej pracy wystarczają trzy:

1. **Pierwsza (1NF):** w jednym polu jest jedna wartość. Kolumna `linie = '175,180,E-5'` łamie tę zasadę: nie da się po niej wydajnie szukać ani pilnować, czy linie istnieją.
2. **Druga (2NF):** każda kolumna zależy od **całego** klucza. W tabeli `przystanki_linii (linia_id, przystanek_id, kolejnosc, nazwa_przystanku)` nazwa zależy tylko od przystanku, więc należy do tabeli przystanków.
3. **Trzecia (3NF):** kolumny nie zależą od siebie nawzajem. W `bilety (..., taryfa_id, wazny_min)` czas ważności wynika z taryfy, więc powinien być w tabeli taryf.

Skrótowo: **każda informacja jest zapisana raz**, a pozostałe miejsca się do niej odwołują.

### Kopia czy fakt historyczny

W schemacie poniżej kolumna `cena_gr` występuje dwa razy: w `taryfy` i w `bilety`. To nie jest błąd. Cena w taryfie mówi, ile bilet kosztuje **dziś**, a cena w bilecie, ile **ten pasażer zapłacił** w chwili zakupu. To dwa różne fakty. Gdyby bilet odwoływał się tylko do taryfy, podwyżka przepisałaby historię sprzedaży i zwroty liczyłyby się od złej kwoty.

To samo dotyczy adresu dostawy na zamówieniu, stawki VAT na fakturze i nazwy produktu na paragonie. Pytanie, które to rozstrzyga: czy po zmianie w źródle ta wartość **powinna** się zmienić? Jeśli nie, nie jest kopią.

## 4. Więzy to część modelu

**Więz** (*constraint*) to reguła, którą baza sprawdza przy każdym zapisie i która odrzuca dane ją łamiące. Schemat aplikacji biletowej:

```sql
CREATE TABLE pasazerowie (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email      text NOT NULL UNIQUE,
    utworzony  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE taryfy (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    nazwa     text    NOT NULL UNIQUE,
    cena_gr   integer NOT NULL CHECK (cena_gr > 0),
    wazny_min integer NOT NULL CHECK (wazny_min > 0)
);

CREATE TABLE bilety (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    pasazer_id  bigint  NOT NULL REFERENCES pasazerowie (id),
    taryfa_id   bigint  NOT NULL REFERENCES taryfy (id),
    cena_gr     integer NOT NULL CHECK (cena_gr >= 0),
    status      text    NOT NULL CHECK (status IN ('NOWY', 'AKTYWNY', 'ZUZYTY', 'ZWROCONY')),
    kupiony     timestamptz NOT NULL DEFAULT now()
);
```

Każdy element odpowiada na jedno „to nie może się zdarzyć”:

- `NOT NULL`: nie ma biletu bez właściciela ani taryfy. Kolumna dopuszczająca `NULL` zmusza każde zapytanie i każdy fragment kodu do obsługi braku wartości.
- `REFERENCES` (**klucz obcy**): nie da się wskazać nieistniejącego pasażera ani usunąć taryfy, na którą są bilety.
- `UNIQUE`: dwa konta z tym samym adresem nie powstaną nawet przy dwóch równoległych rejestracjach.
- `CHECK`: cena nie jest ujemna, a status należy do znanej listy.

Kwoty trzymaj w liczbach całkowitych najmniejszej jednostki (grosze) albo w typie `numeric`, nigdy w `float`. Czas zapisuj jako `timestamptz`: baza przechowuje wtedy konkretną chwilę i przelicza ją na strefę sesji. Zwykły `timestamp` to „godzina na zegarze” bez strefy, która w noc zmiany czasu występuje dwa razy albo wcale.

Argument przeciwko więzom brzmi: „walidujemy to w aplikacji”. Aplikacja powinna walidować, żeby dać czytelny komunikat. Ale do bazy piszą także skrypty migracyjne, drugi serwis, import z pliku i człowiek poprawiający dane ręcznie, a dwa równoległe żądania potrafią przejść tę samą walidację. Więz działa we wszystkich tych przypadkach.

## 5. Indeksy wynikają z zapytań

**Indeks** to dodatkowa, posortowana struktura, dzięki której baza znajduje wiersze bez czytania całej tabeli. Bez niego zapytanie „moje ostatnie 20 biletów” przegląda wszystko. Polecenie `EXPLAIN (ANALYZE, BUFFERS)` pokazuje, co baza faktycznie zrobiła. Na tabeli z 2 milionami biletów (20 tys. pasażerów):

<details><summary>Dane testowe do powtórzenia pomiarów (po utworzeniu tabel)</summary>

```sql
INSERT INTO pasazerowie (email)
SELECT 'p' || g || '@example.org' FROM generate_series(1, 20000) g;

INSERT INTO taryfy (nazwa, cena_gr, wazny_min)
VALUES ('20 minut', 340, 20), ('75 minut', 440, 75), ('dobowy', 1500, 1440);

SELECT setseed(0.42);
INSERT INTO bilety (pasazer_id, taryfa_id, cena_gr, status, kupiony)
SELECT 1 + (random() * 19999)::int, 1 + (random() * 2)::int, 440,
       CASE WHEN random() < 0.01 THEN 'AKTYWNY' ELSE 'ZUZYTY' END,
       timestamptz '2026-01-01' + random() * interval '360 days'
FROM generate_series(1, 2000000);

ANALYZE;
```

</details>

```sql
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF)
SELECT id, taryfa_id, status, kupiony FROM bilety
WHERE pasazer_id = 7 ORDER BY kupiony DESC LIMIT 20;
```

```text
// Przykładowe wyjście (skrócone; czasy zależą od maszyny):
Limit (actual time=31.218..32.311 rows=20 loops=1)
  Buffers: shared hit=15587 read=3191
  ->  Gather Merge
        ->  Sort  (Sort Key: kupiony DESC)
              ->  Parallel Seq Scan on bilety
                    Filter: (pasazer_id = 7)
                    Rows Removed by Filter: 666639
Execution Time: 32.320 ms
```

`Seq Scan` to czytanie całej tabeli. `Rows Removed by Filter` mówi, ile wierszy przeczytano tylko po to, żeby je odrzucić (tu na każdy z trzech procesów). `Buffers` to liczba stron po 8 KiB, których dotknęło zapytanie. Przy 200 wywołaniach na sekundę to 32 ms pracy trzech rdzeni za każdym razem.

Indeks zbudowany pod to zapytanie:

```sql
CREATE INDEX bilety_pasazer_kupiony_idx ON bilety (pasazer_id, kupiony DESC);
```

```text
Limit (actual time=0.013..0.027 rows=20 loops=1)
  Buffers: shared hit=22 read=5
  ->  Index Scan using bilety_pasazer_kupiony_idx on bilety
        Index Cond: (pasazer_id = 7)
Execution Time: 0.032 ms
```

Około tysiąc razy szybciej i 27 stron zamiast niemal 19 tysięcy.

### Kolejność kolumn w indeksie

Indeks złożony jest posortowany jak książka telefoniczna: najpierw po pierwszej kolumnie, w jej obrębie po drugiej. Dlatego na początek idzie kolumna porównywana przez równość (`pasazer_id = 7`), a po niej kolumna sortowania lub zakresu (`kupiony`). Wtedy wiersze jednego pasażera leżą obok siebie, już w dobrej kolejności, i baza kończy po dwudziestym.

Odwrotny układ `(kupiony DESC, pasazer_id)` na tych samych danych:

```text
Limit (actual time=1.068..12.497 rows=20 loops=1)
  ->  Index Scan using bilety_kupiony_pasazer_idx on bilety
        Index Cond: (pasazer_id = 7)
  Buffers: shared hit=19 read=2714
Execution Time: 12.508 ms
```

Plan wygląda dobrze, bo mówi `Index Scan`, ale baza idzie po biletach **wszystkich** pasażerów od najnowszego i wyłuskuje te z numerem 7. Sama obecność indeksu w planie nie wystarcza, patrz na liczbę przeczytanych stron.

### Indeks częściowy i koszt indeksów

Kontroler pyta o aktywny bilet. Aktywnych jest około 1% wierszy, więc nie ma po co indeksować reszty:

```sql
CREATE INDEX bilety_aktywne_idx ON bilety (pasazer_id) WHERE status = 'AKTYWNY';
```

Na przykładowych danych tabela zajmuje 146 MB, indeks `(pasazer_id, kupiony)` 60 MB, a indeks częściowy **408 kB**. Zapytanie z warunkiem `status = 'AKTYWNY'` wykonuje się w około `0,01 ms`.

Każdy indeks kosztuje: miejsce, pamięć w cache i dodatkową pracę przy każdym `INSERT` oraz wielu `UPDATE`. Dlatego indeksy tworzy się pod operacje z listy z sekcji 1, a nie „na wszelki wypadek” na każdej kolumnie. Kolumny kluczy obcych PostgreSQL **nie indeksuje sam**, a bez indeksu `JOIN` po nich i usunięcie wiersza nadrzędnego czytają całą tabelę podrzędną.

## 6. Denormalizacja: kiedy celowo trzymać kopię

**Denormalizacja** to świadome zapisanie tego samego faktu drugi raz (albo wyniku wyliczenia), żeby przyspieszyć odczyt. Rozważ ją dopiero, gdy indeks nie wystarcza, a zmierzony odczyt jest za wolny lub zbyt częsty.

Raport sprzedaży dziennej liczy sumy z milionów wierszy. **Widok zmaterializowany** przechowuje gotowy wynik zapytania:

```sql
CREATE MATERIALIZED VIEW sprzedaz_dzienna AS
SELECT (kupiony AT TIME ZONE 'Europe/Warsaw')::date AS dzien, taryfa_id,
       count(*) AS liczba, sum(cena_gr) AS kwota_gr
FROM bilety GROUP BY 1, 2;

CREATE UNIQUE INDEX ON sprzedaz_dzienna (dzien, taryfa_id);

REFRESH MATERIALIZED VIEW CONCURRENTLY sprzedaz_dzienna;
```

Na przykładowych danych suma dla jednego dnia z widoku trwa około `0,25 ms`, a liczona wprost z tabeli (bez indeksu na datę) około `160 ms`. Odświeżenie całości zajmuje około `0,5 s`. `CONCURRENTLY` pozwala czytać widok w trakcie odświeżania i wymaga właśnie indeksu unikalnego. Cena: dane są sprzed ostatniego odświeżenia, a każde odświeżenie liczy wszystko od nowa.

Przy każdej kopii odpowiedz na cztery pytania i zapisz odpowiedzi obok schematu:

| Pytanie | Przykład dla raportu sprzedaży |
|---|---|
| Co jest **źródłem prawdy**? | tabela `bilety` |
| **Kto** aktualizuje kopię? | zadanie cykliczne co 15 minut |
| **Jak stara** może być? | godzina jest do przyjęcia |
| Jak ją **odbudować**, gdy się rozjedzie? | `REFRESH` |

Sposoby utrzymywania kopii, od najściślej spójnego: aktualizacja w **tej samej transakcji** (np. licznik zajętych miejsc), **wyzwalacz** w bazie, asynchroniczny konsument zdarzeń z **outboxa** i okresowe **przeliczenie**. Licznik aktualizowany w każdej transakcji staje się gorącym wierszem, o który wszyscy się ustawiają w kolejce, więc przy dużym ruchu bywa dzielony na kilka wierszy sumowanych przy odczycie.

## 7. Czas, historia i usuwanie

Dwa wymagania pojawiają się prawie w każdym systemie i łatwo je przeoczyć przy pierwszym projekcie.

**Historia.** „Ile kosztował bilet 75-minutowy w marcu?” Jeśli zmiana cennika nadpisuje `cena_gr`, odpowiedzi już nie ma. Dane zmieniające się w czasie zapisuje się jako wiersze z okresem obowiązywania (`taryfa_id`, `cena_gr`, `obowiazuje tstzrange`), z więzem `EXCLUDE` pilnującym, żeby okresy jednej taryfy się nie nakładały. Ten więz opisuje następny moduł.

**Usuwanie miękkie** (*soft delete*) to oznaczenie wiersza kolumną `usuniety` zamiast `DELETE`. Daje możliwość cofnięcia, ale ma skutki, o których trzeba pamiętać: **każde** zapytanie musi filtrować usunięte, tabela rośnie, a zwykły więz `UNIQUE` blokuje ponowne dodanie usuniętego wcześniej wpisu. Indeks częściowy rozwiązuje ostatni problem:

```sql
CREATE TABLE alerty (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    pasazer_id bigint NOT NULL REFERENCES pasazerowie (id),
    linia      text NOT NULL,
    usuniety   timestamptz
);
CREATE UNIQUE INDEX alerty_aktywne_uq ON alerty (pasazer_id, linia)
    WHERE usuniety IS NULL;
```

Pasażer może teraz usunąć alert o linii 175 i dodać go ponownie, a dwóch aktywnych jednocześnie mieć nie może. Soft delete nie spełnia też sam z siebie żądania usunięcia danych osobowych: oznaczony wiersz nadal istnieje.

## 8. Gdy baza nie ma `JOIN`-ów

W bazach klucz-wartość i szerokokolumnowych (DynamoDB, Cassandra, ScyllaDB) kolejność modelowania jest jeszcze mocniej podporządkowana zapytaniom. Dane są rozrzucone po wielu węzłach według **klucza partycji**, a tani jest tylko odczyt z jednej partycji. W obrębie partycji wiersze leżą posortowane według **klucza sortowania**. Nie ma `JOIN`-ów ani dowolnych filtrów, więc zwykle powstaje **osobna tabela na każde zapytanie**:

| Zapytanie | Klucz partycji | Klucz sortowania |
|---|---|---|
| Bilety pasażera od najnowszego | `pasazer_id` | `kupiony` malejąco |
| Bilety sprzedane w danym dniu | `dzien` + `kubelek` | `kupiony`, `bilet_id` |

Ten sam bilet jest zapisany dwa razy i o zgodność obu kopii dba aplikacja. `kubelek` (np. liczba od 0 do 15 wyliczona z `bilet_id`) rozbija jeden dzień na szesnaście partycji. Bez niego wszystkie dzisiejsze zapisy trafiłyby w jedno miejsce (**gorąca partycja**). Odczyt całego dnia musi wtedy odpytać szesnaście partycji.

Taki model jest szybki i przewidywalny dla zaplanowanych zapytań, a niewygodny dla nowych: pytanie, którego nie przewidziano, wymaga nowej tabeli i przepisania do niej historii. To główny powód, dla którego przy niepewnych wymaganiach baza relacyjna jest bezpieczniejszym wyborem.

## Ćwiczenia

Przy każdym zadaniu zacznij od wypisania zapytań, dopiero potem rysuj tabele.

1. **Trasy linii:** linia ma dwa kierunki, każdy kierunek to uporządkowana lista przystanków, a ten sam przystanek może wystąpić w trasie dwa razy (pętla). System ma pokazać trasę linii w danym kierunku oraz wszystkie linie przez dany przystanek. Zaproponuj tabele, klucz główny i indeksy.
2. **Indeks pod panel obsługi:** pracownik szuka biletów o statusie `ZWROCONY` z ostatnich 7 dni, od najnowszych. Zwroty to 0,5% biletów. Jaki indeks utworzysz i dlaczego nie `(status, pasazer_id)`?
3. **Kopia czy fakt:** w zamówieniu subskrypcji zapisano `email_pasazera`. Kiedy to błąd, a kiedy poprawny model?

<details><summary>Rozwiązania referencyjne</summary>

1. Tabele `linie`, `przystanki` i łącząca:

   ```sql
   CREATE TABLE trasy (
       linia_id      bigint   NOT NULL REFERENCES linie (id),
       kierunek      smallint NOT NULL CHECK (kierunek IN (1, 2)),
       kolejnosc     smallint NOT NULL,
       przystanek_id bigint   NOT NULL REFERENCES przystanki (id),
       PRIMARY KEY (linia_id, kierunek, kolejnosc)
   );
   CREATE INDEX ON trasy (przystanek_id);
   ```

   Klucz główny nie zawiera `przystanek_id`, tylko `kolejnosc`, dzięki czemu ten sam przystanek może wystąpić dwa razy. Jego indeks obsługuje od razu pierwsze zapytanie (trasa po kolei), a indeks na `przystanek_id` drugie. Jeśli trasy zmieniają się w czasie, dochodzi wersja rozkładu jako część klucza.

2. Indeks częściowy `CREATE INDEX ON bilety (kupiony DESC) WHERE status = 'ZWROCONY'`. Obejmuje tylko zwroty, jest posortowany tak, jak chce zapytanie, i obsługuje warunek na zakres dat. Indeks `(status, pasazer_id)` pozwala znaleźć zwroty, ale nie pomaga ani w zakresie dat, ani w sortowaniu, i obejmuje wszystkie wiersze.

3. Błąd, jeśli pole ma służyć do wysyłki kolejnych powiadomień: po zmianie adresu wiadomości trafią na stary. Wtedy zamówienie powinno wskazywać pasażera. Poprawny model, jeśli zapisujesz, **na jaki adres wysłano** potwierdzenie tego zamówienia: to fakt z przeszłości, który nie powinien się zmieniać. Nazwa kolumny powinna to mówić, np. `potwierdzenie_wyslane_na`.

</details>

## Ściągawka

| Decyzja | Domyślna odpowiedź |
|---|---|
| Od czego zacząć | Od listy operacji z częstotliwością i wymaganym czasem |
| Klucz główny | Sztuczny (`bigint` identity lub UUIDv7); naturalny jako `UNIQUE` |
| Układ tabel | Trzecia postać normalna; fakty historyczne zapisane przy zdarzeniu |
| Reguły | `NOT NULL`, klucze obce, `UNIQUE`, `CHECK` w bazie |
| Indeks złożony | Najpierw kolumny z równością, potem sortowanie lub zakres |
| Rzadki status | Indeks częściowy z `WHERE` |
| Kopia danych | Tylko po pomiarze; zapisz źródło, właściciela, świeżość i sposób odbudowy |
| Baza bez `JOIN`-ów | Tabela na zapytanie; klucz partycji bez gorących punktów |

## Podsumowanie

1. Model wyprowadza się z operacji: które są częste, ile mogą trwać i co w nich nie może się zdarzyć.
2. Zacznij od modelu znormalizowanego z więzami. Anomalie są trudniejsze do usunięcia po roku niż `JOIN` do przyspieszenia.
3. Indeks projektujesz pod konkretne zapytanie i sprawdzasz planem `EXPLAIN`, patrząc także na liczbę przeczytanych stron.
4. Każda celowa kopia ma mieć zapisane źródło prawdy, sposób aktualizacji i sposób odbudowy.

<!-- nawigacja -->

---

**Poprzedni moduł:** [1. Jak wybierać bazę danych (RDBMS vs NoSQL vs OLAP)](01-wybor-bazy.md) · **Następny moduł:** [3. Transakcje i współbieżność w jednej bazie](03-transakcje-wspolbieznosc.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
