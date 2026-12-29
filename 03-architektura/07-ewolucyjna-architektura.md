---
id: "7"
title: "Ewolucyjna architektura i dług techniczny"
difficulty: "advanced"
section: "03-architektura"
prerequisites:
  - "03-architektura/06-ddd-esencja.md"
---

# 7. Ewolucyjna architektura i dług techniczny

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [6. Domain-Driven Design (DDD) — pragmatyczna esencja](06-ddd-esencja.md)
- **Cele nauki:**
  1. Chronić granice architektury przed cichą erozją za pomocą automatycznych **Funkcji Dopasowania (*Architectural Fitness Functions*)** w CI.
  2. Bezpiecznie zastępować stare systemy (*legacy*) wzorcem **Strangler Fig (Figowiec Dusiciel)** zamiast ryzykownego *Big Bang Rewrite*.
  3. Rozmawiać z biznesem o **długu technicznym** przez jego koszt i wpływ na tempo zmian.

---

Granice modułów psują się stopniowo. Ktoś pod presją terminu dodaje jeden import z modułu A do prywatnych tabel modułu B, potem ktoś następny robi to samo. Po dwóch latach moduły istnieją tylko z nazwy, a zespół proponuje: *„zamroźmy rozwój na rok i przepiszmy wszystko od zera”*. Ten moduł opisuje, jak wykrywać takie zmiany wcześnie i co robić, gdy jest już za późno.

**Ewolucyjna architektura** zakłada, że wymagania się zmienią, więc ważne jest, żeby system dało się zmieniać małymi krokami i szybko zauważać szkody. **Dług techniczny** to przenośnia Warda Cunninghama: skrót przyspiesza dziś, a potem płacisz „odsetki” przy każdej zmianie w tym miejscu, dopóki go nie spłacisz.

Przepisywanie kusi, bo nowy kod nie ma jeszcze wyjątków ani łat. Zbiera je jednak od nowa, jeśli nic nie pilnuje granic, a przez czas przepisywania biznes nie dostaje tego, o co prosi. Dlatego moduł ma trzy części: automatyczne testy cech architektury, które zatrzymują psucie przy pojedynczym pull requeście, stopniowe zastępowanie starego systemu bez wielkiego przełączenia oraz sposób mówienia o długu technicznym tak, żeby osoby decydujące o budżecie mogły podjąć decyzję.

## 1. *Architectural Fitness Functions* — strażnicy granic w pipeline CI

Reguła zapisana tylko na Wiki działa, dopóki ktoś o niej pamięta podczas code review. **Fitness Function** to automatyczny test weryfikujący cechę architektoniczną:

- **Strażnik granic zależności w Go:** test w CI (np. `depguard` w `golangci-lint` lub krótki test na `go/packages`), który przerywa build błędem, jeśli pakiet `internal/boards` zaimportuje cokolwiek z `internal/ticketing` poza publicznym kontraktem zdarzeń.
- **Strażnik wydajności i alokacji:** benchmark / test integracyjny sprawdzający, że wyliczenie tablicy odjazdów nie przekracza `p99 < 15 ms` ani budżetu zapytań SQL (wykrywa regresję N+1 jeszcze w pull requeście). Liczba zapytań i alokacji jest powtarzalna, a czas na współdzielonym serwerze CI nie, więc próg latencji ustaw z zapasem albo mierz na osobnej maszynie.
- **Strażnik bezpieczeństwa i kompatybilności kontraktów:** `buf breaking` blokujący niekompatybilną zmianę w plikach `.proto` (dla OpenAPI podobnie działa np. `oasdiff`) oraz `govulncheck` + `trivy` w CI.

Nazwy z listy: `depguard` to reguła lintera zakazująca wybranych importów. **N+1** to jedno zapytanie o listę i po jednym dodatkowym dla każdego jej elementu. Pliki `.proto` opisują kontrakt gRPC, a `buf breaking` porównuje je z poprzednią wersją. `govulncheck` szuka znanych podatności w tych zależnościach Go, których kod faktycznie używa, a `trivy` skanuje m.in. obrazy kontenerów.

Zacznij od jednej reguły, której złamanie już kiedyś zabolało. Jeśli kod narusza ją w wielu miejscach, zapisz obecne wyjątki i blokuj tylko nowe, a listę skracaj przy okazji. Test, który od pierwszego dnia świeci na czerwono, zespół nauczy się ignorować albo wyłączy.

## 2. Modernizacja *Legacy*: dlaczego *Big Bang Rewrite* przegrywa ze *Strangler Fig*?

Przepisywanie całego systemu obok działającego (*Big Bang Rewrite*) zawodzi zwykle z trzech powodów:
1. Przez 12 miesięcy pisania nowego systemu stary system **nie stoi w miejscu** — biznes wymusza w nim poprawki prawne i nowe funkcje, więc nowy musi odtwarzać także te zmiany.
2. Stary kod zawiera setki nieudokumentowanych reguł brzegowych dodanych po kolejnych błędach produkcyjnych.
3. Wielkie przełączenie wszystkich klientów w jedną noc jest bardzo ryzykowne, a do tego czasu biznes nie dostaje nic.

Zamiast tego można użyć wzorca **Strangler Fig (Figowiec Dusiciel)** opisanego przez Martina Fowlera. Nowy system przejmuje funkcje po jednej, aż stary nie ma już nic do roboty:

```mermaid
flowchart LR
    U["Klienci / Tablice"] --> PROXY["Brzegowy Router / Reverse Proxy<br/>(Caddy / API Gateway)"]
    PROXY -- "/api/alerts/* (JUŻ WYDZIELONE!)" --> NEW["Nowy Moduł Go<br/>+ własny schemat PG"]
    PROXY -- "reszta ruchu /* (jeszcze po staremu)" --> OLD["Stary System Legacy<br/>(stopniowo wygaszany)"]
```

Kolejne kroki:
1. **Stawiasz proxy przed starym systemem** — na początku cały ruch idzie po staremu. To już jest zmiana na produkcji: proxy staje się elementem, który może zawieść, i wpływa na nagłówki, limity rozmiaru oraz timeouty.
2. **Wybierasz jeden dobrze odgraniczony fragment ważny dla biznesu** (np. *Moduł Komunikatów Pasażerskich*, w którym biznes właśnie potrzebuje nowych funkcji — łączysz spłatę długu z dostarczeniem nowej wartości).
3. Budujesz ten moduł w Go. Możesz użyć *Shadow Traffic*, czyli wysyłać kopię zapytań odczytowych do nowego kodu i porównywać odpowiedzi. Potem przełączasz ścieżkę `/api/alerts/*` w proxy na nowy serwis.
4. Powtarzasz to dla kolejnych fragmentów — **każdy krok trafia na produkcję**, a stary system się kurczy. Przez cały ten czas utrzymujesz oba. Jeśli ostatnie, najmniej atrakcyjne części nie mają terminu, zostaną na lata.

Najtrudniejsze są zwykle dane, a nie routing. Stary system nadal może czytać komunikaty ze swoich tabel. Ustal, kto w danej chwili jest jedynym miejscem zapisu, synchronizuj dane w jedną stronę i zaplanuj, co się stanie z nowymi zapisami, gdy trzeba będzie wrócić.

## 3. Jak rozmawiać z biznesem o długu technicznym (metafora finansowa!)

Zdanie *„musimy zrefaktoryzować repozytorium, bo kod łamie zasadę SOLID”* nie mówi biznesowi, co zyska. Przelicz problem na **czas dostarczania (*Lead Time*), ryzyko awarii lub kar oraz pieniądze**.

Odróżniaj dług **rozważny i świadomy** (*„zrobiliśmy uproszczony ręczny import CSV, żeby zdążyć na pilotaż dla pierwszego miasta 1 września — spłacimy go w październiku po potwierdzeniu kontraktu”* ) od długu **przypadkowego**, o którym nikt nie zdecydował i którego nikt nie zapisał.

Jak formułować wniosek o spłatę długu?
- *Mało przekonująco:* „Potrzebujemy 3 sprintów na przepisanie modułu taryf”.
- *Lepiej (z kosztem długu):* „Obecnie każda zmiana cennika biletów zajmuje nam **3 tygodnie zamiast 2 dni** i w dwóch ostatnich wydaniach spowodowała błędy rozliczeń, bo reguły taryf są skopiowane w 6 miejscach. Jeśli przy okazji nadchodzącej podwyżki noworocznej zainwestujemy **5 dni** w wydzielenie jednego modułu taryf z testami, kolejne zmiany dla nowych gmin będziemy wdrażać w **2 dni**”.

Koszt długu da się oszacować z danych, które zespół już ma: ile trwały ostatnie zmiany w danym module, ile błędów po nich wróciło, które pliki zmieniają się najczęściej (historia Git). To przybliżenie, więc podawaj je jako przybliżenie. Po spłacie sprawdź, czy obiecany skutek nastąpił, bo na tym opiera się zaufanie do następnego takiego wniosku.

## Ćwiczenia

W pierwszym zadaniu porównaj ryzyko z korzyścią, w drugim pomyśl, czego automat nie zauważy.

1. **Pierwszy kandydat do *Strangler Fig*:** masz 10-letni monolit PHP/Java składający się z trzech części: (A) stabilny moduł księgowania rocznych rozliczeń dotacji, którego nikt nie dotyka od 3 lat i działa bezbłędnie; (B) moduł wyszukiwarki przystanków i bieżących odjazdów, który ledwo wytrzymuje ruch i biznes chce go rozwijać co sprint; (C) centralne jądro autoryzacji powiązane ze wszystkimi 90 tabelami. Od którego kawałka (`A`, `B` czy `C`) zaczniesz migrację *Strangler Fig* i którego w ogóle nie warto ruszać?
2. **Projekt *Fitness Function*:** w waszym Modularnym Monolicie Go obowiązuje reguła: *„Żaden handler HTTP z `internal/httpapi` nie może wykonywać bezpośrednio zapytań SQL (`database/sql` ani `jackc/pgx`) — musi przejść przez warstwę serwisów/repozytoriów”*. Jak zautomatyzujesz tę regułę, żeby nie pilnować jej ręcznie na każdym code review?

<details><summary>Rozwiązania referencyjne</summary>

1. - **Moduł `A` (stabilny, rzadko zmieniany): NIE RUSZAJ.** Dług techniczny w kodzie, którego nikt nie edytuje i który działa poprawnie, niemal nic nie kosztuje, więc przepisywanie go się nie zwróci. Wyjątkiem są biblioteki bez poprawek bezpieczeństwa i wiedza, którą ma już tylko jedna osoba.

   - **Moduł `C` (najbardziej splątane jądro):** najgorszy kandydat na pierwszy krok (maksymalne ryzyko, brak widocznej wartości dla klienta).
   - **Moduł `B` (gorący, często rozwijany, wyraźna granica URL):** **dobry pierwszy krok *Strangler Fig*** — głównie odczyty, więc łatwo wrócić, a zmiana od razu odciąża bazę i odblokowuje rozwój.
2. Dodajesz regułę w `.golangci.yml` (linter `depguard`) zabraniającą pakietom dopasowanym do `**/internal/httpapi/**` importowania `database/sql` oraz wszystkiego spod `github.com/jackc/pgx`:

   ```yaml
   version: "2"
   linters:
     enable:
       - depguard
     settings:
       depguard:
         rules:
           httpapi:
             files:
               - "**/internal/httpapi/**"
             deny:
               - pkg: database/sql
                 desc: handler korzysta z warstwy serwisów
               - pkg: github.com/jackc/pgx
                 desc: handler korzysta z warstwy serwisów
   ```

   W `files` działają wzorce z `**`, ale wpis w `pkg` to początek ścieżki importu. Z dopisanym `/**` reguła po cichu przepuściłaby `pgx`, więc po dodaniu reguły sprawdź, że celowo złamany import naprawdę przerywa build.

   Od tej chwili każdy pull request łamiący warstwę nie przejdzie CI. `depguard` sprawdza tylko bezpośrednie importy: nie wykryje handlera, który dostaje `*pgxpool.Pool` ukryty w typie z innego pakietu.

   Tę lukę zamyka budowa kodu: handler przyjmuje w konstruktorze tylko mały interfejs serwisu, a pula połączeń powstaje i jest przekazywana w `main`. Linter pilnuje wtedy tego, czego nie wymusza sam układ typów.

</details>

## Ściągawka

| Narzędzie | Zastosowanie |
|---|---|
| **Fitness Functions w CI** | Automatyczne testy granic importów (`depguard`), kontraktów (`buf`) i wydajności |
| **Strangler Fig** | Stopniowe przejmowanie ruchu po ścieżkach za proxy zamiast *Big Bang Rewrite* |
| **Shadow Traffic (Dark Launch)** | Klonowanie ruchu odczytowego na nowy serwis w tle dla porównania zgodności wyników przed przełączeniem |
| **Oprocentowanie długu technicznego** | Spłacaj tam, gdzie często wprowadzacie zmiany (*hotspots*); zostaw stabilne moduły |

## Podsumowanie

1. Architektura niepilnowana automatycznymi *Fitness Functions* w CI z czasem się psuje.
2. Zastępuj systemy *legacy* przyrostowo wzorcem **Strangler Fig**, dostarczając zmiany co kilka tygodni, i od początku ustal, kto jest właścicielem danych.
3. Spłacaj najpierw dług, który najwięcej kosztuje (często zmieniane moduły spowalniające zespół), a nie kod, którego nikt nie dotyka.

<!-- nawigacja -->

---

**Poprzedni moduł:** [6. Domain-Driven Design (DDD) — pragmatyczna esencja](06-ddd-esencja.md) · **Następny moduł:** [8. Multi-tenancy, integracje i Anti-Corruption Layer](08-multi-tenancy-acl.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
