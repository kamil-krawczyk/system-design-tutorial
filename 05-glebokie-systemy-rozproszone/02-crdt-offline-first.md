---
id: "2"
title: "CRDT i architektura offline-first"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "05-glebokie-systemy-rozproszone/01-konsensus-raft-kworum.md"
---

# 2. CRDT i architektura *offline-first*

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [1. Konsensus (Raft/Paxos), kworum i gossip](01-konsensus-raft-kworum.md)
- **Cele nauki:**
  1. Rozpoznawać sytuacje, w których konsensus (Raft) jest zbyt kosztowny lub niemożliwy (praca offline, edycja wieloosobowa, węzły edge).
  2. Zrozumieć zasadę działania **CRDT (*Conflict-Free Replicated Data Types*)** i różnicę między wariantem *state-based* a *operation-based*.
  3. Zastosować struktury CRDT (**G-Counter**, **PN-Counter**, **LWW-Element-Set**, **RGA**) i zaprojektować synchronizację aplikacji *offline-first* po powrocie sieci.

---

Raft z modułu 1 wymaga kontaktu z większością klastra przed zatwierdzeniem zapisu. Ale co z aplikacją mobilną w metrze bez zasięgu, terminalem magazynowym w chłodni bez Wi-Fi albo dwoma użytkownikami edytującymi ten sam dokument w przeglądarce w Nowym Jorku i Tokio? Tam nie da się czekać na kworum. Zapis musi się udać **lokalnie, od razu**, a rozbieżne stany trzeba później **scalić automatycznie**.

**Replika** to kopia danych, która sama przyjmuje zmiany, tu także ta w telefonie. **Scalenie** (*merge*) to funkcja, która z dwóch stanów robi jeden. **CRDT** to typ danych z tak zaprojektowanym scalaniem, że konflikt jest rozstrzygnięty z góry, regułą wpisaną w strukturę.

Proste rozwiązanie, czyli „ostatni zapis wygrywa”, po cichu kasuje czyjąś pracę, a o tym, który był ostatni, decydują zegary telefonów. Moduł pokazuje, jakie własności musi mieć scalanie, żeby wynik nie zależał od kolejności, jak na nich zbudowane są liczniki, zbiory i tekst, ile to kosztuje w pamięci i dla jakich danych to podejście nie nadaje się wcale.

## 1. Kiedy konsensus jest za drogi (i po co nam CRDT)

Jeśli dwie repliki przyjmują zapisy niezależnie bez koordynacji, po odzyskaniu połączenia dostajesz dwa różne stany. Zamiast wyświetlać użytkownikowi okno „Wykryto konflikt — wybierz wersję” (co przy koszyku, liczniku polubień czy dokumencie tekstowym byłoby uciążliwe), możesz użyć **CRDT** — struktur danych zaprojektowanych tak, że **wynik scalenia jest taki sam niezależnie od kolejności i powtórzeń**.

Ten model spójności nazywa się **Strong Eventual Consistency (SEC)**: dwie repliki, które otrzymały ten sam zbiór aktualizacji (w dowolnej kolejności, nawet ze zduplikowanymi pakietami), **mają identyczny stan** bez uzgadniania z liderem. „Identyczny” nie znaczy „sensowny”: dwie niezależne poprawki tego samego zdania scalą się wszędzie tak samo, ale zdanie może nie mieć sensu.

Te trzy własności mają proste znaczenie. **Przemienność**: nie ma znaczenia, która strona scala z którą. **Łączność**: nie ma znaczenia, jak pogrupujesz kolejne scalenia. **Idempotentność**: ta sama wiadomość dostarczona drugi raz niczego nie zmienia. Razem pozwalają korzystać z zawodnej sieci bez specjalnych zabiegów.

## 2. Jak to działa: *State-based* vs *Operation-based* CRDT

CRDT buduje się na dwa sposoby. Wybór zależy od tego, jak zawodną masz sieć i jak duży jest stan dokumentu.

| Cecha | **State-based CRDT (CvRDT)** | **Operation-based CRDT (CmRDT)** |
|---|---|---|
| **Co jest przesyłane po sieci?** | Cały stan (lub delta stanu — *Delta-State CRDT*) | Pojedyncze operacje (np. `insert('a', after=id42)`) |
| **Wymagania wobec sieci** | Bardzo niskie (może gubić, przestawiać i duplikować pakiety) | Wyższe: dostarczenie dokładnie raz (np. co najmniej raz z deduplikacją), w porządku przyczynowym |
| **Wymagane własności funkcji `merge`** | **Przemienność** ($A \sqcup B = B \sqcup A$), **łączność**, **idempotentność** ($A \sqcup A = A$) | Operacje muszą być przemienne (nie muszą być idempotentne, jeśli warstwa transportu deduplikuje) |
| **Rozmiar transferu** | Większy (dlatego w praktyce stosuje się *Delta-CRDT*) | Mały (pojedyncze operacje) |
| **Przykłady** | Typy danych w Riak, *gossip* stanu klastra | Edytory tekstu (Yjs, Automerge) |

Symbol $\sqcup$ w tabeli oznacza scalenie. **Porządek przyczynowy** to dostarczanie operacji tak, by żadna nie dotarła przed tymi, o których wiedział jej autor, np. usunięcie znaku po jego wstawieniu. **Delta** to tylko ta część stanu, która się zmieniła.

## 3. Cztery klasyczne typy CRDT

W aplikacji użyjesz zwykle gotowej biblioteki (np. `Yjs`, `Automerge`, `Loro`). Podstawowe struktury pokazują jednak, co taka biblioteka może zapewnić, a czego nie.

### G-Counter (Grow-Only Counter) i PN-Counter (Positive-Negative Counter)
Zwykła liczba całkowita nie jest CRDT, bo przy równoczesnym `x = x + 1` na dwóch węzłach po scaleniu wartości `1` i `1` nie wiadomo, czy wynik to `1`, czy `2`.
- **G-Counter** przechowuje mapę `{węzeł_id: lokalna_suma}`. Każdy węzeł zwiększa **wyłącznie swój własny wpis**. Wartość licznika to suma wszystkich wpisów. Operacja `merge(A, B)` bierze **`max(A[i], B[i])`** dla każdego węzła `i` — jest przemienna, łączna i idempotentna.
- **PN-Counter** (obsługuje też odejmowanie) to **para G-Counterów**: `P` (przyrosty) i `N` (ubytki). Wartość to $\sum P - \sum N$.

Osobne wpisy rozwiązują problem z początku: węzeł A ma `{A: 1, B: 0}`, węzeł B `{A: 0, B: 1}`, po scaleniu jest `{A: 1, B: 1}`, czyli `2`. Ponowne scalenie nic nie zmienia, bo maksimum z tych samych liczb to te same liczby. Dwa urządzenia nie mogą jednak używać tego samego identyfikatora, bo ich przyrosty się nadpiszą.

### LWW-Element-Set (Last-Write-Wins Set) i OR-Set
Dla zbiorów (np. lista tagów w zadaniu albo produkty w koszyku) samo dodawanie jest proste (suma zbiorów), ale **usuwanie** sprawia problem: jeśli węzeł A usunął element, a węzeł B jeszcze go ma, zwykła suma zbiorów przywróci usunięty element.
- **LWW-Element-Set** trzyma dwa zbiory z etykietą czasu: `addSet` i `removeSet`. Element należy do zbioru, jeśli jest w `addSet` z nowszym znacznikiem niż w `removeSet`. Wynik zależy więc od zegarów urządzeń: to z zegarem spieszącym się wygrywa niesłusznie.
- **OR-Set (*Observed-Remove Set*)** nie używa zegarów: każde dodanie elementu nadaje mu unikalny tag (np. UUID). Usunięcie kasuje **tylko te tagi, które dany węzeł widział**. Przy równoczesnym dodaniu i usunięciu wygrywa dodanie (*add-wins*), co pasuje np. do koszyka: lepiej pokazać produkt, który ktoś usunął, niż zgubić dodany.

> **Pułapka (nagrobki — *tombstones*):** w większości CRDT usunięty element nie znika od razu z pamięci, tylko zostaje oznaczony jako usunięty (*tombstone*), żeby spóźniona replika nie „wskrzesiła” go przy synchronizacji. W długo edytowanym dokumencie *tombstones* mogą zajmować **więcej pamięci niż sam tekst**. Można je usunąć (*garbage collection*) dopiero, gdy wszystkie repliki potwierdzą, że je widziały. Urządzenie, które nie wróci nigdy, blokuje więc sprzątanie, dlatego ustala się limit, po którym musi ono pobrać dokument od nowa.

### RGA (*Replicated Growable Array*) dla tekstu i list
Indeksy tablicowe (`wstaw 'X' na pozycji 5`) psują się przy równoczesnej edycji, bo wstawienie znaku na pozycji 2 przesuwa wszystkie kolejne indeksy.
**RGA** traktuje tekst jako listę połączoną, w której każdy znak ma globalnie unikalne ID `(licznik_Lamporta, replika_id)`. Operacja brzmi: *„wstaw `'X'` bezpośrednio po znaku o ID `(14, A)`”*. Jeśli dwie osoby wstawią znak w tym samym miejscu, kolejność rozstrzyga porównanie ID: najpierw liczników, a przy remisie `replika_id`. Wszystkie repliki porównują tak samo, więc wynik jest wspólny. Biblioteki używają pokrewnych algorytmów, np. Yjs — YATA.

RGA pokazuje ogólny pomysł: zamiast mówić „gdzie” (numer pozycji, który się zmienia), mów „po czym” (identyfikator, który się nie zmienia). Ta sama sztuczka działa dla listy zadań ze zmienianą kolejnością.

## 4. Architektura *offline-first* i synchronizacja po powrocie sieci

W aplikacji *offline-first* lokalna baza na urządzeniu (SQLite / IndexedDB) jest **źródłem danych dla UI**, a sieć służy do synchronizacji w tle. Poniższy diagram pokazuje przepływ dla dwóch urządzeń pracujących bez zasięgu.

```mermaid
sequenceDiagram
    participant U1 as "Urządzenie A (offline)"
    participant DB1 as "Lokalna baza A (CRDT)"
    participant SYNC as "Serwer Synchronizacji"
    participant DB2 as "Lokalna baza B (CRDT)"
    participant U2 as "Urządzenie B (offline)"

    U1->>DB1: "Dodaj pozycję 'Mleko' (lokalnie, 0 ms)"
    U2->>DB2: "Dodaj pozycję 'Chleb' (lokalnie, 0 ms)"
    Note over U1,U2: "Oba urządzenia odzyskują sieć po 20 minutach"
    DB1->>SYNC: "Wyślij delty od ostatniego wektora stanu"
    DB2->>SYNC: "Wyślij delty od ostatniego wektora stanu"
    SYNC-->>DB1: "Zwróć delty z urządzenia B"
    SYNC-->>DB2: "Zwróć delty z urządzenia A"
    Note over DB1,DB2: "Lokalny merge() -> oba urządzenia mają {'Mleko', 'Chleb'}"
```

**Wektor stanu** z diagramu to spis „od kogo mam zmiany i do którego numeru”, czyli zegar wektorowy z modułu 1. Dzięki niemu druga strona odsyła tylko braki. CRDT załatwia scalanie, ale nie resztę: nadal potrzebujesz uwierzytelnienia, sprawdzania uprawnień po stronie serwera i planu na zmianę schematu, gdy któreś urządzenie ma starą wersję aplikacji.

### Szacunek na serwetce: rozmiar stanu i narzut metadanych

Załóżmy aplikację notatkową *offline-first* dla `100 000` aktywnych użytkowników, gdzie przeciętna notatka ma `5 000` znaków (ok. `5 KB` czystego tekstu UTF-8):
- W CRDT trzymającym 16-bajtowy nagłówek ID + 16-bajtowy wskaźnik rodzica dla **każdego pojedynczego znaku** narzut to `32 B × 5 000 = 160 KB` (**32× więcej** niż sam tekst).
- Dlatego biblioteki takie jak Yjs i Automerge **łączą sąsiednie znaki w bloki (*run-length encoding*)**: tekst wpisany bez przerwy przez jedną osobę (`"Spotkanie o 14:00"`) zajmuje **jeden rekord metadanych**. Narzut zależy wtedy od liczby poprawek, a nie od liczby znaków. Zmierz go na dokumentach podobnych do swoich.

## 5. Czego CRDT *nie* potrafi

> **Pułapka (niezmienniki globalne):** CRDT **nie nadaje się** do operacji wymagających globalnego ograniczenia, którego nie wolno złamać nawet na chwilę — na przykład: *„saldo konta bankowego nie może spaść poniżej zera”*, *„ostatni bilet na koncert może kupić tylko jedna osoba”* albo *„login użytkownika musi być unikalny”*.

Jeśli dwa urządzenia offline pozwolą wypłacić po `100 PLN` z konta o saldzie `120 PLN`, PN-Counter scali to później do salda **`-80 PLN`**. Takie operacje wymagają albo **transakcji ACID / konsensusu** (moduł 1), albo zgody biznesu na obsługę przekroczenia po fakcie. Tak działa płatność kartą w samolocie: terminal przyjmuje ją bez łączności, a ewentualny brak środków wychodzi przy rozliczeniu. Pośrednie wyjście to rezerwacja: każde urządzenie dostaje z góry przydział, np. `50 PLN`, i offline nie może go przekroczyć.

Zanim sięgniesz po CRDT, sprawdź prostsze wyjście. Jeśli każdy rekord ma jednego autora, wystarczy lokalna kolejka operacji wysyłana z kluczami idempotentności. CRDT zarabia na siebie dopiero, gdy wiele replik zmienia te same dane i żadnej zmiany nie wolno zgubić.

## Ćwiczenia

W pierwszym zadaniu rozpisz mapy węzeł po węźle, w drugim zapytaj, czy dwie osoby mogą zmienić tę samą rzecz.

1. **Scalanie PN-Countera:** dwa węzły A i B zaczynają ze stanem `P={A:0, B:0}, N={A:0, B:0}`. W trakcie podziału sieci węzeł A wykonuje `+5` i `-2`, a węzeł B wykonuje `+3` i `-1`. Zapisz stan map `P` i `N` na obu węzłach przed scaleniem, wynik operacji `merge` oraz końcową wartość licznika.
2. **Wybór między CRDT a transakcją SQL:** projektujesz aplikację dla kurierów doręczających paczki (częsty brak zasięgu w garażach podziemnych). Które operacje w tej aplikacji możesz oprzeć na CRDT / lokalnej kolejce zdarzeń, a które wymagają centralnej koordynacji?

<details><summary>Rozwiązania referencyjne</summary>

1. Przed scaleniem:
   - Węzeł A: `P = {A: 5, B: 0}`, `N = {A: 2, B: 0}` (wartość lokalna: `3`).
   - Węzeł B: `P = {A: 0, B: 3}`, `N = {A: 0, B: 1}` (wartość lokalna: `2`).
   Po `merge` (maksimum per klucz): `P = {A: 5, B: 3}`, `N = {A: 2, B: 1}`.
   Końcowa wartość licznika: $(5 + 3) - (2 + 1) = 8 - 3 = 5$. Nawet jeśli pakiet z A dotrze do B dwa razy, `max(5, 5) = 5` — wynik się nie zmieni.

   Zauważ, że scalenie nie dodaje wartości lokalnych `3` i `2` wprost. Zgadza się to tutaj, bo węzły startowały od zera. Gdyby miały wspólną historię, dodawanie wartości policzyłoby ją dwukrotnie, a maksimum per węzeł nie.

2. **Na CRDT / offline-first:** oznaczanie statusu doręczenia paczki przypisanej już do kuriera, zbieranie podpisu odbiorcy, notatki o adresie, robienie zdjęć (każda paczka ma jednego kuriera w danej zmianie — brak konfliktu lub proste scalenie). **Centralna koordynacja:** przydzielenie wolnej paczki z puli do konkretnego kuriera (żeby dwóch kurierów nie pojechało po tę samą przesyłkę) oraz rozliczenie pobrania gotówkowego (*COD*) wymagające spójnej księgi.

   Podział nie przebiega między ekranami aplikacji, tylko między operacjami. Kurier może działać offline na paczkach już przydzielonych, ale serwer i tak sprawdza jego zmiany przy synchronizacji, np. czy paczki w międzyczasie nie odwołano.

</details>

## Ściągawka

| Struktura / pojęcie | Do czego służy | Kompromis |
|---|---|---|
| **G-Counter / PN-Counter** | Rozproszone liczniki (polubienia, metryki, limity przybliżone) | Rozmiar mapy rośnie z liczbą węzłów |
| **OR-Set** | Zbiory z dodawaniem i usuwaniem (koszyk, tagi, listy zadań) | Wymaga przechowywania tagów / *tombstones* |
| **RGA i pokrewne (Yjs, Automerge)** | Wspólna edycja tekstu i list w czasie rzeczywistym / offline | Narzut metadanych i konieczność kompaktowania historii |
| **Delta-State CRDT** | Synchronizacja tylko zmian zamiast całego stanu | Łączy odporność *state-based* z małym ruchem *op-based* |
| **Niezmienniki (saldo $\ge 0$)** | **Nie używaj CRDT.** Użyj transakcji ACID / Raft / rezerwacji budżetu | Brak pracy całkowicie offline bez ryzyka przekroczenia limitu |

## Podsumowanie

1. CRDT zapewniają *Strong Eventual Consistency*: każda replika może przyjmować zapisy lokalnie, także offline, a po wymianie danych wszystkie węzły zbiegają się do identycznego stanu bez lidera.
2. *State-based* (i *Delta-State*) CRDT są odporne na duplikaty i przestawione pakiety sieciowe dzięki własnościom funkcji `merge` (przemienność, łączność, idempotentność).
3. CRDT nie zastępują konsensusu tam, gdzie trzeba pilnować globalnych ograniczeń (jak brak debetu czy unikalność rezerwacji) — tam nadal potrzebujesz silnej spójności lub biznesowej procedury uzgadniania po fakcie.

<!-- nawigacja -->

---

**Poprzedni moduł:** [1. Konsensus (Raft/Paxos), kworum i *gossip*](01-konsensus-raft-kworum.md) · **Następny moduł:** [3. Silniki składowania: B-Tree vs LSM-Tree](03-storage-engines-btree-lsm.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
