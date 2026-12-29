---
id: "1"
title: "Czym naprawdę jest architektura oprogramowania"
difficulty: "beginner"
section: "01-fundamenty"
prerequisites:
  - "Podstawowe doświadczenie w tworzeniu aplikacji (np. Go, SQL, HTTP)"
---

# 1. Czym naprawdę jest architektura oprogramowania

## Informacje o module

- **Poziom trudności:** beginner (przypomnienie i uporządkowanie fundamentów)
- **Wymagania wstępne:** doświadczenie w codziennym programowaniu
- **Cele nauki:**
  1. Posługiwać się praktyczną definicją architektury: decyzje o wysokim koszcie zmiany i świadome kompromisy (*trade-offs*).
  2. Odróżniać **drzwi jednokierunkowe** (*Type 1 decisions*) od **drzwi dwukierunkowych** (*Type 2 decisions*).
  3. Oceniać każdą propozycję techniczną w **5 wymiarach**, a nie tylko pod kątem samej technologii.

---

„Architektura” kojarzy się często z diagramami, które powstają obok kodu, albo z podziałem na 15 mikroserwisów tam, gdzie wystarczyłby jeden proces w Go i baza PostgreSQL. W tym tutorialu używamy definicji bliższej codziennej pracy. Wywodzi się z dyskusji Ralpha Johnsona i Martina Fowlera (esej *Who Needs an Architect?*, 2003), a w skrócie brzmi tak: **architektura to te decyzje projektowe, które trudno i drogo później zmienić**.

Ta definicja jest praktyczna, bo mówi, na co poświęcać uwagę. Nie da się przeanalizować każdej linii kodu, a większości nie trzeba: jeśli coś okaże się złe, poprawisz to we wtorek po południu. Są jednak decyzje, na których obrasta reszta systemu. Po roku korzysta z nich kilkadziesiąt miejsc w kodzie, kilka zespołów i cudze programy, więc ich zmiana przestaje być poprawką, a staje się projektem.

Porównaj dwie sytuacje. Jeśli dziś nazwiesz metodę w Go `CalculateETA`, a za tydzień zmienisz ją w IDE na `ComputeArrival`, zajmie to chwilę — to lokalny detal implementacyjny. Jeśli jednak dziś rozbijesz nowy, słabo poznany projekt dla 4-osobowego zespołu na 12 **mikroserwisów** (osobno wdrażanych programów, które rozmawiają przez sieć) ze współdzieloną bazą danych albo wystawisz zewnętrznym partnerom publiczne API bez numeru wersji, wycofanie się z tego za rok może zająć miesiące: trzeba przenieść dane, zmienić wdrożenia i uzgodnić terminy z każdym, kto z API korzysta.

Przykłady w całym tutorialu pochodzą z **Systemu Informacji Pasażerskiej (SIP)**, czyli oprogramowania, które zbiera pozycje autobusów i tramwajów, pokazuje odjazdy na tablicach i w aplikacji oraz obsługuje sprzedaż biletów.

## 1. Drzwi jednokierunkowe vs dwukierunkowe i pierwsza zasada architekta

Jeff Bezos w liście do akcjonariuszy Amazona porównał decyzje do drzwi. Przez jedne można wrócić, gdy po drugiej stronie coś się nie spodoba, przez inne już nie, a przynajmniej nie tanio. Te dwie kategorie zasługują na różną ilość czasu:

- **Drzwi dwukierunkowe (odwracalne, niski koszt cofnięcia):** wybór konkretnej biblioteki logowania za wąskim interfejsem, struktura wewnętrzna prywatnego pakietu `internal/eta`, użycie lokalnego cache'u w pamięci RAM procesu Go. Tu długa analiza kosztuje więcej niż ewentualna pomyłka — wybierz najprostszą opcję i idź dalej.
- **Drzwi jednokierunkowe (trudno odwracalne, wysoki koszt cofnięcia):**
  1. **Model i właścicielstwo danych** (schemat głównej bazy, wybór silnika *source of truth*, granice spójności transakcyjnej),
  2. **Kontrakty zewnętrzne** (publiczne API używane przez aplikacje mobilne pasażerów lub kasowniki w 3 000 autobusów, których nie zaktualizujesz jednego dnia),
  3. **Granice wdrożeniowe i komunikacyjne** (modularny monolit vs rozproszone mikroserwisy, komunikacja synchroniczna vs brokery zdarzeń),
  4. **Model bezpieczeństwa i wielodostępności** (*multi-tenancy*: wspólna baza z regułami dostępu do wierszy, czyli RLS, vs osobne instancje dla miast).

Kilka pojęć z tej listy będzie wracać. ***Source of truth*** to miejsce, którego zapis uznajesz za prawdziwy, gdy kopie danych się różnią. **Granica spójności transakcyjnej** to zbiór danych, które zmieniają się razem albo wcale: płatność i wystawiony bilet w jednej transakcji bazy. **Modularny monolit** to jedna aplikacja wdrażana w całości, ale podzielona w kodzie na moduły o jasnych granicach. **Broker zdarzeń** to pośrednik (np. Kafka czy NATS), który przyjmuje komunikaty od jednych programów i dostarcza innym, gdy te są gotowe.

Wspólny mianownik drzwi jednokierunkowych: za decyzją stoi coś, czego nie kontrolujesz w całości albo czego nie da się po prostu wdrożyć od nowa. Dane trzeba przenosić przy działającym systemie, klient zewnętrzny ma własny harmonogram, a urządzenie w autobusie czeka na serwisanta. Dlatego warto też pytać, czy drzwi jednokierunkowe da się zamienić w dwukierunkowe: wersja w adresie API, wąski interfejs przed cudzą usługą albo wdrożenie najpierw w jednym mieście kosztują niewiele, a zostawiają drogę odwrotu.

```mermaid
flowchart LR
    REQ["Problem biznesowy + ograniczenia"] --> OPT["Opcja A vs Opcja B vs Opcja C"]
    OPT --> EVAL["Ocena w 5 wymiarach:<br/>1. Funkcja  2. NFR (-ilities)<br/>3. Koszt TCO  4. Zespół  5. Czas"]
    EVAL --> DEC["Świadomy trade-off zapisany w ADR"]
```

Neal Ford i Mark Richards nazywają to pierwszym prawem architektury oprogramowania: **wszystko jest kompromisem (*trade-off*)**. Poprawiając jedną cechę, zwykle płacisz inną: cache przyspiesza odczyty, ale pokazuje czasem nieaktualne dane. Jeśli jakieś rozwiązanie wydaje się nie mieć wad, najpewniej jeszcze ich nie znamy. Na diagramie wynik oceny trafia do **ADR** (*Architecture Decision Record*) — krótkiej notatki z decyzją, kontekstem i odrzuconymi opcjami. Po dwóch latach to właśnie odrzucone opcje i ówczesne założenia pozwalają ocenić, czy decyzję warto zmienić, czy nadal jest dobra.

## 2. Pięć wymiarów oceny każdej decyzji architektonicznej

Pytanie *„czy Kafka jest szybsza niż PostgreSQL?”* nie ma użytecznej odpowiedzi, dopóki nie wiadomo, do czego ma służyć i kto będzie to utrzymywał. Każdą opcję warto przejrzeć pod pięcioma kątami:

1. **Dopasowanie funkcjonalne:** czy rozwiązanie pokrywa realny proces biznesowy bez walki z narzędziem? Jeśli już w pierwszym tygodniu piszesz obejścia, to sygnał, że narzędzie powstało do czegoś innego.
2. **Atrybuty jakościowe (NFR / *-ilities*):** które cechy są tu krytyczne (np. spójność finansowa sprzedaży biletów vs niska latencja tablicy odjazdów vs odporność na utratę zasięgu GSM w autobusie)? Nie da się zmaksymalizować wszystkiego naraz. Nazwa *-ilities* bierze się z angielskich końcówek: *scalability*, *availability*, *maintainability*.
3. **Całkowity koszt posiadania (TCO):** rachunek za serwery to tylko część kosztu. Reszta to praca zespołu: wdrożenie, aktualizacje, backupy, monitoring i dyżury. Przy małej skali bywa jej więcej niż samych opłat za infrastrukturę.
4. **Kompetencje i rozmiar zespołu (ładunek poznawczy):** wprowadzenie czwartej bazy danych i egzotycznego brokera do 5-osobowego zespołu oznacza, że podczas nocnej awarii dyżur może trafić na kogoś, kto tego narzędzia nie zna.
5. **Czas dostarczenia i odwracalność (*Time-to-Market*):** czy możemy zacząć od prostszego wariantu (np. kolejki w tabeli PostgreSQL, z której procesy pobierają zadania przez `SELECT ... FOR UPDATE SKIP LOCKED`, pomijając wiersze zajęte przez innych), zmierzyć ruch i wydzielić brokera dopiero po przekroczeniu ustalonego progu?

Te wymiary się nie sumują do jednej liczby. Tabela z punktami od 1 do 5 wygląda obiektywnie, ale wynik zależy od wag, które ktoś dobrał. Lepiej napisać dwa zdania o tym, który wymiar tu rozstrzyga i dlaczego. Zwykle jeden lub dwa dominują: w płatnościach poprawność, w prototypie dla inwestora czas.

> **Pułapka (*Resume-Driven Development*):** technologia bywa wybierana dlatego, że ładnie wygląda w CV albo że używa jej Netflix czy Google, a system ma obsłużyć 150 żądań na sekundę w jednym kraju. Zespół płaci wtedy za złożoność, z której nie korzysta. Szukaj **najprostszej konstrukcji, która spełnia dzisiejsze wymagania i nie zamyka drogi do rozbudowy**.

Ostatni człon tej zasady jest równie ważny jak pierwszy. „Najprostsza” nie znaczy byle jaka: monolit z wymieszanymi modułami jest łatwy tylko przez pierwsze pół roku.

## Ćwiczenia

Zanim otworzysz rozwiązania, przy każdej decyzji zadaj sobie jedno pytanie: kto i ile musiałby zrobić, żeby ją cofnąć za rok?

1. **Klasyfikacja decyzji:** zaklasyfikuj poniższe 4 decyzje jako *drzwi jednokierunkowe* lub *dwukierunkowe* i uzasadnij jednym zdaniem: (a) wybór formatu protokołu w fizycznych tablicach LED montowanych na 10 lat na przystankach, (b) wybór biblioteki CLI do flag startowych w serwisie Go, (c) połączenie baz dwóch działów jednym wspólnym schematem SQL czytanym bezpośrednio przez oba systemy, (d) użycie Caddy zamiast nginx na pojedynczym hoście.
2. **Sformułowanie kompromisu (*trade-off*):** zdanie „opcja X jest lepsza” nie mówi, pod jakim względem i jakim kosztem. Przepisz zdanie *„Mikroserwisy są lepsze od monolitu”* na zdanie w formacie: *„Wybierając X zamiast Y, zyskujemy ..., ale płacimy za to ...”*.

<details><summary>Rozwiązania referencyjne</summary>

1. - **(a) Jednokierunkowe:** sprzęt w terenie trudno zaktualizować, więc protokół zostaje z systemem na lata (dlatego trzeba go wersjonować i zachować zgodność wsteczną).
   - **(b) Dwukierunkowe:** dotyczy kilkudziesięciu linii w `cmd/server/main.go`, a na zewnątrz widać najwyżej nazwy flag.
   - **(c) Jednokierunkowe:** integracja przez wspólną bazę sprzęga oba zespoły przy każdej migracji tabeli, a z czasem coraz trudniej ustalić, kto z której kolumny korzysta.
   - **(d) Dwukierunkowe:** oba programy robią to samo na brzegu HTTP, więc podmiana sprowadza się do przepisania reguł routingu i sprawdzenia certyfikatów. Kod aplikacji się nie zmienia.

   Ta sama rzecz może zmienić kategorię zależnie od kontekstu. Gdyby z nazw flag z punktu (b) korzystały skrypty wdrożeniowe u dwudziestu klientów, byłby to już kontrakt zewnętrzny. Pytaj więc nie o rodzaj technologii, tylko o to, kto od niej zależy.
2. *„Wybierając mikroserwisy zamiast modularnego monolitu, zyskujemy niezależny cykl wdrożeń i izolację zasobów pomiędzy autonomicznymi zespołami, ale płacimy za to utratą lokalnych transakcji ACID, opóźnieniami i awariami sieciowymi, koniecznością rozproszonego śledzenia (`tracing`) oraz wyższym kosztem operacyjnym”*.

   **ACID** to gwarancje transakcji bazy (niepodzielność, spójność, izolacja, trwałość), a ***tracing*** to śledzenie jednego żądania przez kolejne usługi. Tak sformułowane zdanie da się sprawdzić w konkretnej firmie: jeśli jest jeden zespół, zysk z niezależnych wdrożeń znika, a cały koszt zostaje.

</details>

## Ściągawka

| Pojęcie | Praktyczne znaczenie |
|---|---|
| **Architektura** | Decyzje kosztowne w zmianie + struktura granic i kontraktów systemu |
| **Drzwi jednokierunkowe (Typ 1)** | Model danych, kontrakty publiczne, granice systemów — analizuj dokładnie i zapisuj w ADR |
| **Drzwi dwukierunkowe (Typ 2)** | Wewnętrzne biblioteki i detale modułu — decyduj szybko i iteruj |
| **5 wymiarów oceny** | Funkcja · Atrybuty jakościowe (NFR) · Koszt TCO · Zespół · Czas i ewolucyjność |
| **Antywzorzec RDD** | *Resume-Driven Development* — technologia dobrana do CV albo do cudzej skali, a nie do problemu |

## Podsumowanie

1. Praca nad architekturą to rozpoznawanie decyzji trudnych do cofnięcia, nazywanie kompromisów (*trade-offs*) i odkładanie złożoności, która nie jest jeszcze potrzebna.
2. Odróżniaj decyzje nieodwracalne (dane, kontrakty zewnętrzne, granice spójności) od lokalnych detali implementacyjnych.
3. Oceniaj każde rozwiązanie łącznie z kosztem utrzymania (TCO) i z możliwościami zespołu, który będzie ten system prowadził.

<!-- nawigacja -->

---

**Następny moduł:** [2. Wymagania funkcjonalne i niefunkcjonalne (NFR)](02-wymagania-nfr.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
