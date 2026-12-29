---
id: "7"
title: "Architektura danych, Event Sourcing i ewolucja schematu"
difficulty: "advanced"
section: "02-dane"
prerequisites:
  - "02-dane/06-transakcje-outbox-saga.md"
---

# 7. Architektura danych, Event Sourcing i ewolucja schematu

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [6. Transakcje rozproszone, idempotencja i Saga](06-transakcje-outbox-saga.md)
- **Cele nauki:**
  1. Utrzymywać porządek w przepływie danych: każdy fakt biznesowy ma **dokładnie jeden system *Source of Truth***, a cała reszta to odtwarzalne **dane pochodne (*Derived Data*)**.
  2. Oceniać **Event Sourcing**: gdzie pomaga (księga finansowa, rozliczenia), a gdzie dokłada koszt wersjonowania zdarzeń i obsługi RODO.
  3. Bezpiecznie rozwijać schematy zdarzeń (Protobuf / JSON Schema) gdy jednocześnie działa kilka wersji serwisów.

---

**Dane zwykle żyją dłużej niż kod**, który je zapisał. W kilkuletnich systemach częstym kłopotem jest niejasna własność danych: trzy serwisy zapisują i łatają te same informacje w swoich bazach, cache'ach i wyszukiwarkach, a gdy wartości się rozjadą, nie wiadomo, której bazie wierzyć.

Ten moduł odpowiada na trzy pytania: która kopia rozstrzyga, czy przechowywać stan czy historię, która do niego doprowadziła, i jak zmieniać format danych, gdy stare rekordy i stare programy nadal istnieją.

Bez tych odpowiedzi problemy wychodzą przy pierwszej awarii albo pierwszej zmianie formatu. Po odtworzeniu bazy z kopii wyszukiwarka pokazuje co innego niż tablice. Nowa wersja serwisu przestaje rozumieć wiadomości, które czekają w kolejce od wczoraj. Moduł idzie tymi trzema pytaniami po kolei.

## 1. *Source of Truth* vs *Derived Data* (dane pochodne)

Pomaga jedna zasada:
- Dla każdego faktu biznesowego istnieje **dokładnie jedno miejsce będące Źródłem Prawdy (*System of Record / Source of Truth*)** — to tam trafiają walidowane zapisy.
- Wszystkie inne reprezentacje tego faktu (wpis w Redisie, zindeksowany dokument w OpenSearch, zdenormalizowany wiersz w ClickHouse, lokalny cache słownika przystanków w innym serwisie) to **dane pochodne (*Derived Data*)**.

**Zdenormalizowany** wiersz powtarza dane, które w źródle są w osobnych tabelach, żeby odczyt nie musiał ich łączyć. **Projekcja** to program (lub zapytanie), który buduje dane pochodne ze źródłowych. Kierunek przepływu jest jeden: ze źródła do kopii. Jeśli ktoś poprawia wartość bezpośrednio w kopii, najbliższa odbudowa ją skasuje.

Pytanie kontrolne: **czy potrafię skasować bazę danych pochodnych i automatycznie odbudować ją ze Źródła Prawdy?** Jeśli tak, awaria tej bazy albo błąd w kodzie projekcji kosztuje tylko czas odbudowy, więc warto go zmierzyć. Uważaj na retencję: gdy usuwasz z PostgreSQL telemetrię starszą niż 90 dni, kopia w ClickHouse staje się dla niej jedynym źródłem prawdy i wymaga własnego backupu.

## 2. Event Sourcing — czym jest naprawdę i kiedy (nie) warto go używać?

W zwykłym modelu (*State-Oriented*) przechowujesz w tabeli aktualny stan portmonetki pasażera (`saldo = 35.00`), nadpisując poprzednią wartość (i ewentualnie dopisując zmianę do tabeli `audit.zmiany`).
W modelu **Event Sourcing** **jedynym źródłem prawdy jest niemutowalny, uporządkowany dziennik zdarzeń domenowych** agregatu:
1. `KontoUtworzone {saldo: 0}` (`v1`)
2. `KontoDoladowane {kwota: +50.00}` (`v2`)
3. `BiletZakupiony {kwota: -4.40, linia: "175"}` (`v3`)
4. `BiletZakupiony {kwota: -10.60, linia: "SKM"}` (`v4`)

**Zdarzenie domenowe** to zapis czegoś, co się wydarzyło, nazwany językiem biznesu i w czasie przeszłym. **Agregat** to grupa danych zmieniana zawsze w jednej transakcji i pilnująca własnych reguł, tutaj jedno konto. **Niemutowalny** znaczy, że wpisów się nie poprawia: błąd naprawia się kolejnym zdarzeniem, tak jak storno w księgowości.

Aktualny stan (`35.00`) powstaje przez odtworzenie zdarzeń agregatu po kolei. Co np. 100 zdarzeń zapisuje się **snapshot**, czyli gotowy stan z danego momentu, żeby nie czytać całej historii przy każdym odczycie. Numery `v1`, `v2`… pilnują współbieżności: dwa zapisy z tym samym numerem odrzuci więz `UNIQUE (konto_id, wersja)`. Na pytania typu „konta z saldem poniżej 5 zł” dziennik nie odpowie sprawnie, więc buduje się z niego osobne tabele do odczytu (projekcje, **CQRS**). Zwykle są aktualizowane asynchronicznie, czyli z opóźnieniem.

### Kiedy Event Sourcing to strzał w dziesiątkę, a kiedy pułapka?

| Dobre dopasowanie do Event Sourcingu | Złe dopasowanie (zostań przy stanie SQL + Outbox + `audit.zmiany`) |
|---|---|
| Księga główna płatności, saldo portmonetki, rozliczenia finansowe (każdy grosz musi wynikać z sumy operacji) | Zwykłe słowniki i CRUD (edycja przystanków, profil użytkownika, konfiguracja tablic LED) |
| Domeny, w których trzeba odtwarzać stan z przeszłości, np. prawne i medyczne (*„pokaż dokładny stan sprawy na 14 marca godz. 11:03”*) | Domeny często zmieniające swoją strukturę w młodym produkcie (kod musi nadal rozumieć zdarzenia sprzed 4 lat) |

Event Sourcing nie musi obejmować całego systemu. Rozsądny układ to jeden obszar, w którym historia ma wartość, i zwykłe tabele we wszystkich pozostałych.

> **Pułapka (Event Sourcing a RODO / „prawo do bycia zapomnianym”):** dziennika zdarzeń się nie zmienia, a pasażer może zażądać usunięcia danych osobowych. Dlatego nie zapisuj ich jawnie w zdarzeniach. Trzymaj je w osobnej, usuwalnej tabeli referencyjnej poza strumieniem zdarzeń albo szyfruj pola PII unikalnym kluczem użytkownika (**crypto-shredding**: usunięcie klucza użytkownika trwale uniemożliwia odszyfrowanie jego danych w starych zdarzeniach bez zmiany dziennika). Klucze nie mogą wtedy przetrwać w starych backupach. Czy taki sposób usunięcia wystarcza w danym przypadku, ustal z osobą odpowiedzialną za ochronę danych.

**PII** (*personally identifiable information*) to dane pozwalające zidentyfikować osobę.

## 3. Ewolucja schematów wiadomości i zdarzeń (Backward & Forward Compatibility)

Gdy po szynie zdarzeń (lub w tabeli Event Store) leżą wiadomości sprzed roku obok wiadomości z dzisiejszego wdrożenia, kod musi czytać obie wersje. Dwie nazwy opisują kierunek: **zgodność wsteczna** (*backward*) to nowy kod czytający stare dane, a **zgodność w przód** (*forward*) to stary kod czytający nowe. Przy wdrożeniu instancja po instancji potrzebne są obie naraz. Pomagają trzy reguły (dla **Protobuf** i JSON):

1. **Nie zmieniaj numeru pola w Protobuf** (`string numer = 2;`) ani nie używaj ponownie usuniętego numeru tagu (oznacz go słowem `reserved 2; reserved "stare_pole";`). Protobuf w wiadomości zapisuje numery, a nie nazwy, więc odzyskany numer sprawi, że stare dane zostaną odczytane jako coś innego.
2. **Dodawaj nowe pola wyłącznie jako opcjonalne z sensowną wartością domyślną** — stary konsument zignoruje nieznane pole, o ile nie waliduje schematu na sztywno (*Forward Compatibility*), a nowy konsument czytający stare zdarzenie sprzed roku podstawi wartość domyślną lub użyje **upcastera**, czyli funkcji tłumaczącej starą wersję na nową (`v1 → v2` w pamięci przy odczycie). W Protobuf oznacz takie pole jako `optional`, jeśli chcesz odróżnić brak wartości od zera.
3. Dla baz relacyjnych stosuj wzorzec **Expand & Contract** (dodaj kolumnę → zapisuj podwójnie → uzupełnij stare wiersze → przełącz odczyt → przestań pisać starą → usuń). Każdy etap to osobne wdrożenie, po którym da się zatrzymać lub wrócić.

Z tych dwóch kierunków wynika też kolejność wdrożeń. Jeśli stary odbiorca nie poradzi sobie z nowym formatem, najpierw wdraża się odbiorców, a dopiero potem nadawcę, który zaczyna go wysyłać. Trzeba przy tym pamiętać, że wycofanie nowej wersji odbiorcy po tym, jak nadawca już pisze po nowemu, przywraca dokładnie ten problem.

## Ćwiczenia

W obu zadaniach zapytaj, kto jeszcze czyta te dane.

1. **Audit Log + Outbox vs pełny Event Sourcing:** pada propozycja: *„Musimy wiedzieć, kto i kiedy zmienił parametry linii autobusowej, więc przepiszmy system na Event Sourcing”*. Jak spełnisz to wymaganie w zwykłym PostgreSQL?
2. **Złamanie kompatybilności zdarzenia:** w zdarzeniu `BiletKupiony` typ pola `cena` zmienia się z liczby zmiennoprzecinkowej JSON `4.4` (złote) na liczbę całkowitą `440` (grosze), a nazwa klucza `"cena"` zostaje ta sama. Co stanie się ze starszym konsumentem księgowym działającym jeszcze podczas *rolling update*?

<details><summary>Rozwiązania referencyjne</summary>

1. Zostajesz przy transakcyjnym modelu stanu w PostgreSQL (z łatwymi zapytaniami `SELECT`, `FOREIGN KEY` i `EXCLUDE`), dokładając w tej samej transakcji tabelę `audit.zmiany` (`przed jsonb`, `po jsonb`, `autor`, `kiedy`) oraz `sip.outbox` dla integracji zewnętrznych. Masz historię zmian i zdarzenia wyjściowe bez projekcji, upcasterów i odtwarzania agregatów. Różnica: tabela audytu zapisuje, *co* się zmieniło, a nie *dlaczego*. Jeśli powód jest ważny, zapisz go w osobnej kolumnie.

   Tabela audytu jest wiarygodna tylko wtedy, gdy nikt nie może jej po cichu poprawić. Rola aplikacji powinna mieć na niej prawo dopisywania, bez `UPDATE` i `DELETE`.
2. Stary konsument bez błędu sparsuje liczbę `440` jako... **`440,00 zł`** (100-krotne zawyżenie kwoty). Żaden test formatu tego nie wykryje, bo typ nadal się zgadza. Bezpieczniej: dodaj nowe pole `"cena_grosze": 440` obok dotychczasowego `"cena": 4.40` (lub opublikuj wersjonowany typ zdarzenia `BiletKupiony.v2`), zaktualizuj wszystkich konsumentów i dopiero po potwierdzeniu braku odczytów starego pola wycofaj `"cena"`.

   Sam pomysł przejścia na grosze jest dobry, bo liczby zmiennoprzecinkowe nie nadają się do pieniędzy. Błędem jest tylko sposób: zmiana znaczenia bez zmiany nazwy.

</details>

## Ściągawka

| Pojęcie | Reguła |
|---|---|
| **Source of Truth** | Dokładnie jedno autorytatywne miejsce zapisu dla każdego faktu biznesowego |
| **Derived Data** | Cache, indeksy search, projekcje OLAP — odtwarzalne ze Źródła Prawdy |
| **Event Sourcing** | Stosuj tam, gdzie historia jest częścią domeny (księgowość, rozliczenia), a nie jako domyślny styl całego systemu |
| **Crypto-shredding / PII** | Nie zapisuj jawnych danych osobowych w niezmiennym dzienniku zdarzeń |
| **Ewolucja Protobuf / JSON** | Tylko zmiany addytywne; `reserved` na usuniętych polach; nowe pole przy zmianie jednostki/semantyki |

## Podsumowanie

1. Na diagramie przepływu danych zaznacz, która baza jest *Source of Truth*, a które magazyny przechowują wyłącznie dane pochodne (*Derived Data*).
2. Zwykle model stanu w PostgreSQL z `Transactional Outbox` i `audit.zmiany` zapewnia zdarzenia i audyt bez kosztów Event Sourcingu.
3. Opublikowane schematy zdarzeń wymagają takiej samej zgodności wstecznej jak publiczne endpointy REST/gRPC.

<!-- nawigacja -->

---

**Poprzedni moduł:** [6. Transakcje rozproszone, idempotencja i Saga](06-transakcje-outbox-saga.md) · **Następny moduł:** [8. Komunikacja synchroniczna vs asynchroniczna](08-sync-vs-async.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
