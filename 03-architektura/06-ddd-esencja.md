---
id: "6"
title: "Domain-Driven Design (DDD) — pragmatyczna esencja"
difficulty: "advanced"
section: "03-architektura"
prerequisites:
  - "03-architektura/05-monolit-vs-mikroserwisy.md"
---

# 6. Domain-Driven Design (DDD) — pragmatyczna esencja

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [5. Modularny monolit vs mikroserwisy (prawo Conwaya)](05-monolit-vs-mikroserwisy.md)
- **Cele nauki:**
  1. Poznać najbardziej przydatną część DDD — **DDD Strategiczne (*Ubiquitous Language* i *Bounded Contexts*)** — bez komplikowania prostych usług.
  2. Zrozumieć, dlaczego próba stworzenia jednej „ogólnofirmowej klasy `Pojazd` albo `Kurs`” kończy się strukturą na ponad 100 pól.
  3. Stosować taktyczny **Agregat (*Aggregate*)** jako granicę spójności transakcyjnej.

---

Poprzedni moduł zalecał podział na moduły, ale nie mówił, gdzie poprowadzić granice. Domain-Driven Design daje na to wskazówkę: **tam, gdzie to samo słowo zaczyna znaczyć coś innego**. Tym zajmuje się DDD Strategiczne. DDD bywa kojarzone głównie z warstwami fabryk i abstrakcji, ale to jego druga, taktyczna część, potrzebna znacznie rzadziej.

**Domena** to dziedzina, której dotyczy system, tutaj transport miejski. **Domain-Driven Design** to podejście, w którym kod i podział na części wynikają z pojęć i reguł tej dziedziny, a nie z układu tabel czy ekranów. Wymaga rozmów z ludźmi, którzy dziedzinę znają, i to jest jego główny koszt.

Źle poprowadzona granica daje o sobie znać przy każdej zmianie: poprawka w jednym miejscu wymaga uzgodnień z trzema zespołami, a model obrasta polami, których znaczenie zależy od tego, kto pyta. Moduł pokazuje, jak takie granice znaleźć przez rozmowę o słowach, a potem przechodzi do tego, co z DDD przydaje się w kodzie: typów pilnujących własnej poprawności i agregatu, który wyznacza, co musi zostać zapisane w jednej transakcji.

## 1. *Ubiquitous Language* i *Bounded Contexts* (Konteksty Ograniczone)

Zapytaj trzy działy w firmie komunikacyjnej: **„Czym jest `Pojazd` (autobus `BUS-101`)?”**:

1. **Dla Działu Rozkładów i Informacji Pasażerskiej (SIP):** `Pojazd` to ruchomy punkt GPS na mapie przypisany dziś do kursu linii `175`, z informacją czy ma niską podłogę i działającą klimatyzację.
2. **Dla Działu Utrzymania Taboru (Warsztat Zajezdni):** `Pojazd` to numer VIN, historia wymiany klocków hamulcowych, przebieg w kilometrach, termin badania technicznego i stan magazynu części zamiennych.
3. **Dla Działu Księgowości (Środki Trwałe):** `Pojazd` to pozycja amortyzacji podatkowej, umowa leasingowa i polisa OC/AC.

**Jeden wspólny model `Vehicle` w jednej tabeli dla całej firmy** szybko urasta do ponad 100 kolumn. Każdą zmianę trzeba uzgadniać z trzema działami, a poprawka dla księgowości może opóźnić wdrożenie tablic przystankowych.

```mermaid
flowchart LR
    subgraph BC1["Bounded Context: Ruch & SIP"]
        V1["PojazdOperacyjny<br/>(id, nr_taborowy, niskopodlogowy,<br/>klimatyzacja, ostatni_gps)"]
    end
    subgraph BC2["Bounded Context: Warsztat & Serwis"]
        V2["JednostkaTaborowa<br/>(nr_taborowy, vin, przebieg_km,<br/>data_przegladu, status_naprawy)"]
    end
    subgraph BC3["Bounded Context: Finanse"]
        V3["SrodekTrwaly<br/>(nr_inwentarzowy, nr_taborowy,<br/>wartosc_poczatkowa, stawka_amortyzacji)"]
    end
    BC2 -- "Zdarzenie: PojazdWycofanyDoNaprawy(nr_taborowy)" --> BC1
```

W DDD są to **trzy osobne Konteksty Ograniczone (*Bounded Contexts*)**.
- Wewnątrz każdego kontekstu obowiązuje własny, jednoznaczny słownik pojęć (**Ubiquitous Language** — używany identycznie w rozmowie z ekspertem biznesowym, w nazwach tabel SQL i w nazwach typów Go: `WariantTrasy`, `Kurs`, `DobaRozkladowa`, zamiast mglistego `DataItem` czy `RouteManager`).
- Konteksty łączą tylko identyfikatory referencyjne (np. `nr_taborowy`) i jawne kontrakty / zdarzenia (np. gdy warsztat oznacza autobus jako niesprawny, publikuje `PojazdWycofanyDoNaprawy`, żeby dyspozytor w SIP nie przydzielił go na poranny kurs). Ceną jest powtórzenie części danych i opóźnienie: przez chwilę SIP może nie wiedzieć o awarii.
- **Granice *Bounded Contextów* to dobry punkt wyjścia dla pakietów `internal/*` w Modularnym Monolicie i ewentualnych późniejszych serwisów.**

Granic szukaj, słuchając. Sygnałem jest słowo, które dwie osoby rozumieją inaczej, potrzeba dopisania przymiotnika („pojazd w sensie warsztatowym”) albo pole, którego jednym nie wolno ruszać, a inni nigdy nie czytają. Pierwszy podział prawie zawsze wymaga poprawek, a w monolicie są one dużo tańsze niż między serwisami.

## 2. DDD Taktyczne w pigułce: Agregat jako granica jednej transakcji!

W kodzie *Core Domain* przydają się trzy pojęcia:

1. **Value Object (Obiekt Wartości):** niemutowalny typ definiowany wyłącznie przez swoją zawartość, pilnujący własnej poprawności w konstruktorze (np. `KwotaGrosze`, `NumerLinii`, `OkresObowiazywania`). W Go to `struct` z prywatnymi polami, przekazywany przez wartość. Pola eksportowane dałoby się zmienić z pominięciem konstruktora, a wartość zerowa (`KwotaGrosze{}`) i tak go omija, więc powinna być poprawna albo wykrywalna.
2. **Entity (Encja):** obiekt mający tożsamość (`ID`) trwającą mimo zmian atrybutów w czasie (np. `WariantTrasy`, `Bilet`).
3. **Aggregate (Agregat):** **skupisko ściśle powiązanych obiektów, które traktujemy jako jedną atomową jednostkę spójności transakcyjnej** (np. `ZamowienieBiletu` wraz ze swoimi pozycjami).

Value object w Go może wyglądać tak:

```go
// Pole jest prywatne, więc spoza pakietu nie da się wpisać ujemnej kwoty.
type KwotaGrosze struct{ grosze int64 }

func NowaKwota(grosze int64) (KwotaGrosze, error) {
	if grosze < 0 {
		return KwotaGrosze{}, fmt.Errorf("kwota nie może być ujemna: %d", grosze)
	}
	return KwotaGrosze{grosze: grosze}, nil
}

func (k KwotaGrosze) Dodaj(inna KwotaGrosze) KwotaGrosze {
	return KwotaGrosze{grosze: k.grosze + inna.grosze}
}

func (k KwotaGrosze) Grosze() int64 { return k.grosze }
```

Metoda `Dodaj` nie zmienia żadnej z kwot, tylko zwraca nową, więc wartości raz przekazanej dalej nikt nie podmieni. Kwota jest liczbą całkowitą w groszach, bo typy zmiennoprzecinkowe nie przechowują dokładnie ułamków takich jak `0,1`. Wartość zerowa oznacza tu zero groszy, czyli jest poprawna.

Sens agregatu widać po **niezmienniku**, czyli regule, która ma być prawdziwa po każdej transakcji, np. „kwota zamówienia równa się sumie jego pozycji”. To, co musi być zmieniane razem, żeby reguła się nie złamała, należy do jednego agregatu. Zmiany przechodzą przez jego obiekt główny (*aggregate root*), tu `ZamowienieBiletu`, a nie przez bezpośrednią edycję pozycji.

Trzy reguły projektowania Agregatów:
- **Projektuj małe agregaty.** Nie wkładaj całej `Linii` razem z jej `10 000` historycznych `Kursów` do jednego obiektu. `Linia`, `WariantTrasy` i `Kurs` to osobne małe agregaty powiązane ze sobą wyłącznie po **identyfikatorze (`LiniaID`, `WariantID`)**, a nie przez ładowanie całych grafów obiektów do RAM.
- **Jedna transakcja = zmiana jednego agregatu (+ wpis do `outbox`).** Jeśli zmiana w Agregacie A wymaga reakcji w odległym Agregacie B z innego kontekstu, łączysz je zdarzeniem domenowym, czyli zapisem faktu, który już się stał (np. `BiletOplacony`). Dwie równoległe zmiany tego samego agregatu wykryje numer wersji w `WHERE` (*optimistic locking*). W jednym module i jednej bazie można od tej reguły odstąpić, gdy oba agregaty muszą się zmienić razem.
- **Nie stosuj taktycznego DDD do prostych słowników CRUD** (dodaj, odczytaj, zmień, usuń bez dodatkowych reguł). W poddomenach *Supporting/Generic* zwykły, czytelny serwis + `sqlc` bez warstw abstrakcji jest czytelniejszy.

***Optimistic locking*** wygląda tak: `UPDATE ... SET wersja = wersja + 1 WHERE id = $1 AND wersja = $2`. Zero zmienionych wierszy oznacza, że ktoś był szybszy i trzeba wczytać agregat od nowa. `sqlc` wymienione wyżej to generator typowanego kodu Go z zapytań SQL.

## Ćwiczenia

Przy każdej danej zapytaj, kto ją zmienia i jaka reguła musi być przy tym spełniona.

1. **Rozcinanie „Boskiej Encji” (`User`):** w systemie e-commerce istnieje jedna struktura i tabela `User` zawierająca: `email`, `password_hash`, `mfa_secret`, `shipping_addresses[]`, `loyalty_points`, `marketing_consents`, `last_support_ticket_summary`. Na jakie *Bounded Contexts* rozdzielisz te dane?
2. **Zbyt duży Agregat:** programista zaprojektował w Go strukturę `type PrzystanekAggregate struct { ID int64; Nazwa string; WszystkieOdjazdyWRoku []Odjazd }` (ładującą przy każdej edycji nazwy przystanku 150 000 rocznych odjazdów i blokującą cały wiersz przystanku). Jak poprawisz granice agregatów?

<details><summary>Rozwiązania referencyjne</summary>

1. Np. 4 konteksty połączone identyfikatorem `user_id`:
   - **Tożsamość i Dostęp (IAM / Auth):** `user_id`, `email`, `password_hash`, `mfa_secret`.
   - **Realizacja Zamówień / Wysyłka:** `customer_id`, książki adresowe dostawy.
   - **Program Lojalnościowy i Marketing:** saldo punktów, zgody marketingowe.
   - **Wsparcie Klienta (Support):** zgłoszenia i historia kontaktu.

   Te cztery obszary nie muszą stać się czterema serwisami. Mogą być czterema modułami z osobnymi schematami. Kopie danych, np. adresu e-mail w module marketingu, aktualizuje się zdarzeniami, a przy usunięciu konta trzeba je objąć wszystkie.

2. `Przystanek` zawiera wyłącznie własne niezmienniki infrastrukturalne (`id`, `kod`, `nazwa`, `parent_id`, `lokalizacja`). `Kurs` wraz ze swoimi `CzasyPrzystankow` (lub `WersjaRozkladu`) to osobny agregat odwołujący się do przystanku wyłącznie przez `PrzystanekID int64` (z integralnością pilnowaną przez `FOREIGN KEY` w bazie). Zmiana nazwy przystanku nie ładuje ani jednego kursu do pamięci Go.

   Pytanie, które to rozstrzyga: czy istnieje reguła łącząca nazwę przystanku z listą odjazdów w jednej transakcji? Nie istnieje, więc nie ma powodu trzymać ich razem.

</details>

## Ściągawka

| Pojęcie DDD | Praktyczne przełożenie na Go + PostgreSQL |
|---|---|
| **Ubiquitous Language** | Te same terminy domenowe w rozmowach, typach Go i tabelach SQL |
| **Bounded Context** | Osobny moduł `internal/<kontekst>` + osobny schemat SQL (lub osobny mikroserwis) |
| **Aggregate** | Mała granica niezmienników zapisywana w **jednej transakcji SQL** |
| **Referencje między agregatami** | Wyłącznie przez identyfikator (`WariantID int64`), nie przez zagnieżdżanie w jednym `struct` |

## Podsumowanie

1. Najbardziej przydatne w DDD są **Bounded Contexts** — nie wymuszaj jednego wspólnego modelu danych na działach, dla których to samo słowo oznacza inny proces.
2. Utrzymuj małe agregaty połączone identyfikatorami, dopasowane do granicy pojedynczej, szybkiej transakcji ACID.
3. Rezerwuj bogate modele taktyczne DDD dla złożonego *Core Domain*, zachowując prostotę w prostych modułach słownikowych.

<!-- nawigacja -->

---

**Poprzedni moduł:** [5. Modularny monolit vs mikroserwisy (prawo Conwaya)](05-monolit-vs-mikroserwisy.md) · **Następny moduł:** [7. Ewolucyjna architektura i dług techniczny](07-ewolucyjna-architektura.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
