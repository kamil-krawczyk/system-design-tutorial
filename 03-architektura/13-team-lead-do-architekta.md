---
id: "13"
title: "Architekt między zarządem a zespołem (Architect Elevator)"
difficulty: "advanced"
section: "03-architektura"
prerequisites:
  - "03-architektura/12-architecture-review.md"
---

# 13. Architekt między zarządem a zespołem (*Architect Elevator*)

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [12. Prowadzenie przeglądów architektury (*Architecture Review*)](12-architecture-review.md)
- **Cele nauki:**
  1. Tłumaczyć problemy techniczne na opcje biznesowe i odwrotnie (**Architect Elevator**, Gregor Hohpe).
  2. Uniknąć dwóch skrajności: projektowania bez kontaktu z kodem (*Ivory Tower Architect*) i bycia wąskim gardłem zespołu.
  3. Wprowadzić w zespole kilka praktyk z tej części: diagramy, ADR, RFC i *Golden Paths*.

---

Dobra decyzja techniczna niewiele daje, jeśli nikt nie przyzna na nią budżetu albo zespół jej nie stosuje. Ten moduł dotyczy tych dwóch przeszkód: jak przedstawić wybór techniczny osobom decydującym o pieniądzach i jak sprawić, by kilka zespołów stosowało te same rozwiązania bez pilnowania każdego pull requesta.

Rola architekta różni się w firmach: bywa osobnym stanowiskiem, częścią obowiązków Tech Leada albo pracą dzieloną w zespole. Poniżej chodzi o czynności, które ktoś musi wykonać, niezależnie od nazwy w umowie.

Typowe niepowodzenie wygląda tak: ktoś prosi zarząd o „czas na refaktoryzację”, słyszy odmowę i uznaje, że biznes nie rozumie techniki. Zwykle zabrakło opcji, ceny i skutku, spośród których można wybrać. Po drugiej stronie bywa regulamin architektury, którego zespoły nie czytają. Moduł zajmuje się obiema sytuacjami i kończy trzema praktykami, które da się zacząć bez zmiany stanowiska i bez niczyjej formalnej zgody.

## 1. Winda Architekta (*The Architect Elevator*) — sztuka dwujęzyczności

Gregor Hohpe porównał pracę architekta do jazdy windą między maszynownią, gdzie działa system, a piętrem, na którym zapadają decyzje o pieniądzach:

```mermaid
flowchart TB
    PENT["Piętro Zarządu / Biznesu (Penthouse)<br/>Język: przychód, ryzyko kar SLA, TCO,<br/>czas wejścia do nowego miasta, przewaga w przetargu"]
    ELEV["WINDA ARCHITEKTA<br/>(Tłumaczy strategię biznesową na opcje techniczne,<br/>a ograniczenia techniczne na ryzyka i koszty biznesowe!)"]
    ENG["Maszynownia (Engine Room)<br/>Język: Go, goroutines, PostgreSQL EXPLAIN BUFFERS,<br/>Podman Quadlet, mTLS, Outbox, p99 latency"]

    PENT <--> ELEV <--> ENG
```

Wartość bierze się z przewożenia informacji w obie strony. W dół: co jest dla firmy ważne i dlaczego, np. termin przetargu. W górę: co jest możliwe, ile kosztuje i czym grozi. Zespół, który nie zna powodu terminu, optymalizuje nie to, co trzeba.

- Na **piętrze zarządu** zdanie o *„problemie z `autovacuum` przy MVCC i potrzebie `NATS JetStream`”* nie pozwala podjąć żadnej decyzji. Przedstaw to jako opcje:
  *„Mamy dwie drogi wdrożenia dla nowego kontraktu miejskiego: **Opcja A** jest gotowa w 3 tygodnie na obecnym pojedynczym serwerze, z dopuszczalnym 30-minutowym oknem przerwy przy awarii dysku (`RTO = 30 min`). **Opcja B** daje przełączenie poniżej 60 sekund bez przerwy w sprzedaży biletów, ale wymaga drugiej maszyny i 2 tygodni dodatkowej pracy zespołu. Który poziom ryzyka jest wpisany w kary umowne tego przetargu?”*
  Taka wypowiedź podaje **opcje, cenę i ryzyko**, więc druga strona ma co wybrać. Powiedz też, którą opcję zalecasz i dlaczego.

**SLA** to zapisana w umowie obietnica poziomu usługi, zwykle z karami za jej niedotrzymanie, a **MVCC** to mechanizm, w którym PostgreSQL przechowuje kilka wersji wiersza, i dlatego potrzebuje `autovacuum`.

- W **maszynowni** potrzebne są konkrety: otworzyć z kimś z zespołu `EXPLAIN (ANALYZE, BUFFERS)`, przeczytać profil `pprof` w Go i zbudować działający prototyp (*Proof of Concept*) najtrudniejszego fragmentu.

## 2. Jak NIE zostać „Architektem z Wieży z Kości Słoniowej” (*Ivory Tower*)

Kto od lat nie widział kodu ani incydentu, projektuje rzeczy trudne do wdrożenia. Kto sam pisze wszystkie najtrudniejsze moduły i zatwierdza każdą zmianę w 5 projektach, staje się **wąskim gardłem**.

Między tymi skrajnościami pomagają trzy praktyki:

1. **Buduj *Golden Paths* (Złote Ścieżki / Szablony), zamiast regulaminów w PDF:**
   Chcesz, żeby każda nowa usługa w firmie miała spójne logi `slog` z `trace_id`, utwardzony 10-megabajtowy obraz `distroless:nonroot` w Podmanie, sondy `/healthz`/`/readyz`, *graceful shutdown* (dokończenie trwających żądań przed zamknięciem) i bezpieczną obsługę błędów `pgx`? Zbuduj z zespołem **wzorcowy szablon / bibliotekę bazową**, z którymi zrobienie tego dobrze jest **łatwiejsze** niż pójście na skróty. Szablon ma też koszt: ktoś musi go utrzymywać, a poprawka w szablonie nie trafi sama do usług, które z niego powstały. To, co ma się aktualizować, trzymaj w bibliotece, a nie w kopiowanym kodzie.
2. **Dotykaj kodu celowo (Prototypy, Narzędzia, Trudne Incydenty — nie ścieżka krytyczna sprintu):**
   Jeśli połowę dnia zajmują ci spotkania, zadanie, na które czekają trzy osoby, opóźni ich pracę. Lepiej brać to, co nie blokuje innych: sprawdzać ryzykowne hipotezy krótkim *Proof of Concept* (np. benchmark 100 000 pozycji GPS z indeksem `BRIN`, małym indeksem PostgreSQL dla danych dopisywanych po kolei), budować *Fitness Functions* w CI i brać udział w analizie trudnych profili wydajnościowych.
3. **Ucz przez pytania i ADR-y (deleguj projektowanie modułów):**
   Jeśli wszystkie RFC pisze jedna osoba, tylko ona zna powody decyzji. Niech 2-stronicowe RFC dla kolejnego modułu przygotuje ktoś inny, a ty wystąp jako recenzent na *Architecture Review*. Prosty sprawdzian: czy decyzje zapadają także wtedy, gdy jesteś na dwutygodniowym urlopie.

***Golden Path*** to domyślna, wspierana droga, a nie przymus. Zespół może z niej zejść, ale wtedy sam utrzymuje swoje rozwiązanie. Jeśli schodzą z niej wszyscy, to znak, że ścieżka nie odpowiada ich potrzebom i trzeba ich zapytać dlaczego.

## 3. Praktyki na początek

Trzy praktyki, od których można zacząć w istniejącym projekcie:
1. Załóż katalog `docs/architecture/` z diagramem **C1 + C2** obecnego systemu oraz katalog `docs/adr/` z 3 najważniejszymi decyzjami, także tymi podjętymi wcześniej.
2. Przed startem każdego większego epiku napisz 2-stronicowe **RFC** i zrób 15-minutowe **Pre-Mortem**.
3. W rozmowach z biznesem zbieraj **NFR** (skala szczytu, spójność, `RPO`/`RTO`, TCO) i prezentuj wybory w formie 2–3 opcji z kompromisami.

Nie wprowadzaj wszystkiego naraz. Wybierz problem, który zespół sam odczuwa, np. powracające spory o te same decyzje, i pokaż, że jedna praktyka go zmniejsza. Po kilku tygodniach zapytaj, co z niej zostało w codziennej pracy.

## Ćwiczenia

Pierwsze zadanie pisz dla kogoś, kto nie zna technologii, drugie dla zespołu, który ją zna i mimo to popełnia te błędy.

1. **Tłumaczenie z maszynowni na piętro zarządu:** twój zespół odkrył, że baza nie ma przetestowanego odtwarzania backupów ani gorącej repliki *Standby*, a cały system stoi na jednym serwerze. Chcesz przekonać dyrektora do budżetu na drugi serwer i 4 dni pracy inżynierskiej. Napisz 3-zdaniową argumentację językiem *Penthouse'u* (bez słów `WAL`, `Patroni`, `fsync` i `cgroups`).
2. **Powtarzające się błędy:** w każdym z trzech ostatnich projektów pojawiły się te same trzy błędy: brak `ReadHeaderTimeout` w `http.Server`, hasło bazy w `-e` zamiast `/run/secrets` i brak `defer rows.Close()`. Jak rozwiążesz to systemowo, zamiast pisać ten sam komentarz w PR po raz pięćdziesiąty?

<details><summary>Rozwiązania referencyjne</summary>

1. *„Obecnie cały system biletowy i rozkładowy działa na jednej fizycznej maszynie — w razie awarii dysku lub płyty głównej przywrócenie sprzedaży z surowych kopii potrwa ok. **6–8 godzin (`RTO`)**, co w szczycie komunikacyjnym oznacza utratę przychodów i przekroczenie progu kar SLA w umowie z miastem. Za koszt jednego dodatkowego serwera (X zł/mies.) i 4 dni wdrożenia uruchomimy automatyczny serwer zapasowy z kwartalnym testem przełączenia, skracając czas przestoju z **8 godzin do poniżej 2 minut** i redukując ryzyko utraty opłaconych transakcji do zera (`RPO = 0`). Czy zatwierdzamy ten wariant na najbliższy miesiąc?”*

   Zanim podasz takie liczby, sprawdź, czy da się je dotrzymać. `RPO = 0` wymaga replikacji synchronicznej, a wtedy awaria serwera zapasowego wstrzymuje zapisy albo tymczasowo odbiera tę gwarancję. Automatyczne przełączenie przy dwóch maszynach potrzebuje też trzeciego, małego węzła rozstrzygającego. Jeśli go nie będzie, wpisz przełączenie ręczne i dłuższe `RTO`.
2. Tworzysz **Golden Path + automatyczny strażnik w CI**: (a) mały wewnętrzny pakiet startowy `pkg/httpx` i `Containerfile` / szablon Quadlet, który ma już bezpieczne timeouty serwera i ładowanie sekretów z `/run/secrets` wbudowane domyślnie, oraz (b) włączasz we wspólnym `.golangci.yml` lintery `gosec` (wykrywa `http.Server` bez `ReadHeaderTimeout`) i `sqlclosecheck` (wykrywa niezamknięte `rows`), przydaje się też `rowserrcheck`, który pilnuje sprawdzenia `rows.Err()`. Jeszcze lepiej usunąć okazję do błędu: kod wygenerowany przez `sqlc` sam zamyka `rows`.

   Istniejący kod sam się nie poprawi. Uruchom lintery na całości, zapisz znalezione miejsca i blokuj najpierw tylko nowe. W komunikacie reguły lub w README szablonu wyjaśnij powód, żeby wyłączenie jej komentarzem nie było odruchem.

</details>

## Ściągawka

| Pułapka | Co zamiast tego |
|---|---|
| Żargon techniczny na spotkaniu z zarządem | Prezentowanie 2–3 opcji biznesowych (koszt · czas · ryzyko SLA · `RPO/RTO`) |
| *Ivory Tower* (oderwanie od kodu i produkcji) | Budowanie *Proof of Concept*, przeglądanie metryk/incydentów i *Golden Paths* |
| Bycie wąskim gardłem każdej decyzji | Szablony RFC/ADR, *Fitness Functions* w CI i projekty pisane przez różne osoby |
| Dogmatyzm („zawsze mikroserwisy / zawsze X”) | Ocena w 5 wymiarach (funkcja, NFR, TCO, zespół, ewolucyjność) |

## Podsumowanie

1. Tę samą decyzję trzeba umieć opisać dwa razy: jako opcje z kosztem i ryzykiem oraz jako plan zapytania, profil albo prototyp.
2. Dobre rozwiązania upowszechniaj przez **Golden Paths** (łatwe w użyciu ustawienia domyślne), automatyczne **Fitness Functions** w CI oraz krótkie dokumenty **RFC i ADR**.
3. Czwarta część tutorialu łączy poznane dotąd narzędzia — od szacowania QPS i protokołów, przez PostgreSQL, cache, brokery i odporność, po C4 i kompromisy — w **5 studiach przypadku (Case Studies)**.

<!-- nawigacja -->

---

**Poprzedni moduł:** [12. Prowadzenie przeglądów architektury (*Architecture Review*)](12-architecture-review.md) · **Następna część:** [4. Case studies](../04-case-studies/01-sip-real-time.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
