---
id: "10"
title: "Chaos Engineering, symulacja deterministyczna i TLA+"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "05-glebokie-systemy-rozproszone/09-performance-engineering-kolejki.md"
  - "02-dane/10-backpressure-resilience.md"
---

# 10. Chaos Engineering, symulacja deterministyczna i TLA+

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [9. Performance Engineering i teoria kolejek](09-performance-engineering-kolejki.md), [10. Przeciążenie, backpressure i resilience](../02-dane/10-backpressure-resilience.md)
- **Cele nauki:**
  1. Zaprojektować bezpieczny eksperyment **Chaos Engineeringu** oparty na hipotezie stanu ustalonego (*steady-state hypothesis*) i sprawdzić *circuit breaker* oraz *Full Jitter* z użyciem **`toxiproxy`**.
  2. Zrozumieć, dlaczego **Deterministic Simulation Testing (DST)** (FoundationDB, TigerBeetle) znajduje błędy, których zwykłe testy integracyjne prawie nigdy nie wywołają.
  3. Poznać praktyczne podstawy **formalnej weryfikacji protokołów w TLA+** i wiedzieć, kiedy warto napisać specyfikację przed napisaniem kodu.

---

Awarie maszyn się zdarzają i systemy są na nie przygotowane, przynajmniej w założeniu. Kłopot pojawia się, gdy **mechanizm obronny działa inaczej, niż zakładano**: timeout jest źle dobrany, ponowienia nie mają losowych przerw, failover nigdy nie był sprawdzony, a w protokole kryje się rzadki wyścig. Ten moduł pokazuje trzy sposoby sprawdzania takich założeń: kontrolowane psucie działającego systemu, deterministyczną symulację i sprawdzanie modelu w TLA+.

Zwykłe testy sprawdzają, czy system robi to, co trzeba, gdy otoczenie działa. Tu pytanie brzmi: co robi, gdy otoczenie zawodzi, i to w sposób, którego nikt nie chciałby czekać na produkcji. **Niezmiennik** (*invariant*) to warunek, który ma być prawdziwy zawsze, np. „pieniądze nie giną”. ***Safety*** to właśnie brak złych zdarzeń.

Trzy sposoby różnią się ceną i tym, co potrafią znaleźć. Eksperyment na działającym systemie sprawdza prawdziwą konfigurację, ale tylko te usterki, o których pomyślisz. Symulacja przechodzi w krótkim czasie ogromną liczbę kombinacji i pozwala powtórzyć błąd, lecz wymaga kodu pisanego z myślą o niej. TLA+ sprawdza sam pomysł na protokół, zanim powstanie implementacja, ale nie powie nic o błędach w kodzie.

## 1. Chaos Engineering — nauka, nie psucie produkcji

Chaos Engineering nie polega na losowym wyłączaniu serwerów. To eksperyment w czterech krokach:
1. **Zdefiniuj stan ustalony (*Steady-State Hypothesis*):** mierzalny wskaźnik biznesowy/SLI (np. *„99,5% płatności kończy się sukcesem w < 500 ms”*).
2. **Sformułuj hipotezę awarii:** *„Jeśli baza podręczna Redis odpowie z opóźnieniem +500 ms lub zerwie połączenie, Circuit Breaker otworzy się po 5 błędach i usługa zdegraduje się do trybu awaryjnego bez retry stormu”*.
3. **Ogranicz promień rażenia (*Blast Radius*):** zacznij lokalnie (Podman/`toxiproxy`), potem na stagingu, a na produkcji najpierw na **1 komórce / 1% ruchu** z możliwością natychmiastowego przerwania (*kill-switch*).
4. **Wstrzyknij usterkę i porównaj stan z hipotezą:** odchylenie oznacza błąd w systemie albo w hipotezie. Jedno i drugie lepiej poznać przed prawdziwą awarią.

Przed pierwszym eksperymentem upewnij się, że widzisz jego skutki: bez metryk stanu ustalonego nie wiadomo, czy hipoteza się potwierdziła. Na produkcji eksperymentuj tylko za zgodą właścicieli usług, w godzinach, gdy zespół jest przy biurkach, i z przećwiczonym wyłącznikiem.

### Laboratorium praktyczne: symulacja awarii sieci z `toxiproxy`

Narzędzie **Toxiproxy** (dostępne przez `nix-shell -p toxiproxy` albo jako kontener Podmana `ghcr.io/shopify/toxiproxy:2.12.0`) działa jako sterowane proxy TCP między twoją usługą Go a bazą danych lub brokerem. Pozwala w trakcie działania dodać latencję, limit pasma, brak odpowiedzi (`timeout`) i zerwanie połączenia (`reset_peer`). Utraty pojedynczych pakietów nie zasymuluje, bo działa powyżej TCP — do tego służy `tc netem` opisane niżej.

```mermaid
flowchart LR
    APP["Usługa Go<br/>(30 równoległych żądań)"] --> TP["Toxiproxy<br/>(:18081 -> :18080)<br/>API sterujące :8474"]
    TP -- "Toxic: latency=500ms<br/>lub reset_peer" --> DB["Backend / Baza<br/>(:18080)"]
```

Kod eksperymentu jest w [lab/03-toxiproxy-chaos/main.go](lab/03-toxiproxy-chaos/main.go). Uruchamia on falę `30` równoległych wywołań (timeout `200 ms`, maks. `4` próby) w dwóch wariantach: (1) ponawianie bez jittera i bez *Circuit Breakera* oraz (2) wykładniczy backoff z **Full Jitter** + **Circuit Breaker** (próg 5 błędów). Polecenia uruchamiaj z katalogu tej części (`05-glebokie-systemy-rozproszone/`).

Aby odtworzyć eksperyment lokalnie (przez `nix-shell -p go toxiproxy`; alternatywnie `toxiproxy-server` możesz uruchomić w Podmanie):

```console
$ toxiproxy-server -host 127.0.0.1 -port 8474 &
$ toxiproxy-cli -h http://127.0.0.1:8474 create -l 127.0.0.1:18081 -u 127.0.0.1:18080 backend_proxy
$ go run lab/03-toxiproxy-chaos/main.go
$ toxiproxy-cli -h http://127.0.0.1:8474 toxic add -t latency -a latency=500 backend_proxy
$ go run lab/03-toxiproxy-chaos/main.go
$ toxiproxy-cli -h http://127.0.0.1:8474 toxic remove -n latency_downstream backend_proxy
$ toxiproxy-cli -h http://127.0.0.1:8474 toxic add -t reset_peer backend_proxy
$ go run lab/03-toxiproxy-chaos/main.go
```

Wynik trzech kolejnych uruchomień, z dopisanymi nagłówkami usterek (czasy zależą od maszyny):

```text
--- Baseline (brak usterki) ---
1. Bez jittera, bez Circuit Breakera   | ok=30 fail= 0 | próby_sieciowe= 30 | czas=14ms
2. Z Full Jitter + Circuit Breaker     | ok=30 fail= 0 | próby_sieciowe= 30 | czas=5ms

--- Wstrzyknięcie +500 ms latencji (toxic latency) ---
1. Bez jittera, bez Circuit Breakera   | ok= 0 fail=30 | próby_sieciowe=120 | czas=1.16s
2. Z Full Jitter + Circuit Breaker     | ok= 0 fail=30 | próby_sieciowe= 30 | czas=250ms

--- Zerwanie połączenia (toxic reset_peer) ---
1. Bez jittera, bez Circuit Breakera   | ok= 0 fail=30 | próby_sieciowe=120 | czas=369ms
2. Z Full Jitter + Circuit Breaker     | ok= 0 fail=30 | próby_sieciowe= 30 | czas=56ms
```

W wariancie bez ochrony `30` żądań zamieniło się w **`120` prób (4× więcej ruchu — *retry storm*)** i zajmowało goroutines przez `1,16 s`. Z *Circuit Breakerem* prób było `30`, a błąd wracał po `56–250 ms`. Bezpiecznik nie zatrzymał pierwszej fali: wszystkie `30` żądań wystartowało, zanim zebrało się 5 błędów. Zablokował dopiero ich ponowienia. Dlatego obok niego potrzebny jest limit równoczesnych wywołań.

> **W produkcji (`tc netem` w Podmanie):** gdy chcesz testować straty pakietów UDP/QUIC lub kolejkowanie jądra na poziomie interfejsu sieciowego (poniżej TCP), użyj `tc qdisc add dev eth0 root netem delay 100ms 20ms loss 1%` wewnątrz kontenera z uprawnieniem `NET_ADMIN`.

Jak czytać wynik: porównuj liczbę `próby_sieciowe` z liczbą żądań. To, ile razy większy ruch trafia do chorej usługi, jest tu ważniejsze niż czas. Wynik `ok=0` w obu wariantach jest oczekiwany, bo żaden z mechanizmów nie naprawi zależności, która odpowiada po 500 ms przy timeoucie 200 ms.

## 2. Deterministic Simulation Testing (DST) — jak to działa

Testy chaosu na działającej sieci mają dwie wady: działają w czasie rzeczywistym (symulacja 24-godzinnej awarii trwa 24 godziny) i są **niedeterministyczne** — gdy test raz na 500 uruchomień wykryje korupcję danych, trudno ją powtórzyć w debuggerze.

Twórcy **FoundationDB** i **TigerBeetle** spopularyzowali **Deterministic Simulation Testing (DST)**. W Go część tego pomysłu daje pakiet `testing/synctest`: ma wirtualny czas, ale nie symuluje sieci ani dysku i nie ustala kolejności goroutines.

Test jest **deterministyczny**, gdy te same dane wejściowe zawsze dają ten sam przebieg. **Ziarno** (*seed*) to liczba startowa generatora losowego: to samo ziarno daje ten sam ciąg „losowych” zdarzeń.

### Jak to działa: pełna abstrakcja I/O i jedno ziarno losowości (*seed*)

1. Cały klaster (np. 5 węzłów bazy danych + symulowana sieć + symulowane dyski) działa w **jednym jednowątkowym procesie**.
2. Wszystkie źródła niedeterminizmu — **zegar (`Now()`), sieć (opóźnienia, utrata, duplikacja i podział sieci), dysk (uszkodzone sektory, utrata nie-`fsync`owanych zapisów), generator liczb losowych** — są wstrzykiwane z zewnątrz i sterowane przez **jedno 64-bitowe ziarno (`seed`)**.
3. Zegar jest **wirtualny**: gdy wszystkie węzły czekają na 10-sekundowy timeout, symulator od razu przestawia zegar o 10 sekund. W ciągu jednej nocy można więc przećwiczyć okres wielokrotnie dłuższy niż w testach na zwykłym zegarze, z rzadkimi zbiegami okoliczności, np. zanikiem zasilania w połowie `fsync` podczas wyborów lidera Raft.
4. Jeśli przy `seed = 98471203` pęknie niezmiennik (np. utrata zatwierdzonej transakcji), uruchamiasz lokalnie ten sam kod z tym samym ziarnem i błąd **powtarza się za każdym razem**.

> **W produkcji:** nie każdy serwis CRUD potrzebuje pełnego DST (wymaga ono projektowania całej warstwy I/O pod deterministyczną symulację od początku). Warto jednak wydzielać **czystą maszynę stanów** (np. logikę sagi, algorytm konsensusu, silnik rozliczeń) bez bezpośrednich wywołań `time.Now()` i `net.Dial`, żeby testować ją powtarzalnie na tysiącach losowych sekwencji zdarzeń (*property-based testing*).

## 3. Formalna weryfikacja protokołów: praktyczne wprowadzenie do TLA+

DST sprawdza losowe ścieżki. **TLA+ (*Temporal Logic of Actions*)** to język opisu modelu, dla którego można sprawdzić wszystkie: narzędzie **TLC** (*model checker*) **przegląda wszystkie osiągalne stany** uproszczonego modelu protokołu i szuka sekwencji zdarzeń, która łamie niezmiennik (*safety*). To nie jest dowód dla systemu dowolnej wielkości: TLC sprawdza model o ustalonym rozmiarze, np. 3 węzły i 2 wiadomości.

### Jak to działa: specyfikacja niezmiennika w TLA+

Zanim powstanie implementacja, opisujesz w kilkudziesięciu liniach:
1. **Zmienne stanu** (np. salda kont, lista wiadomości w locie w sieci, stan każdego węzła).
2. **Stan początkowy (`Init`)** i **dozwolone akcje (`Next`)** — w tym akcje awaryjne: `DropMessage`, `DuplicateMessage`, `NodeCrash`.
3. **Niezmienniki (`Invariant`):** np. *„suma pieniędzy na wszystkich kontach i przelewach w locie jest zawsze stała”* albo *„w jednej kadencji Raft nigdy nie ma dwóch liderów”*.

Przykładowy, uproszczony fragment sprawdzający niezmiennik dwuetapowego transferu z niepewną siecią:

```tla
---- MODULE TransferInvariant ----
EXTENDS Integers

VARIABLES balanceA, balanceB, inFlight

Init ==
    /\ balanceA = 100
    /\ balanceB = 100
    /\ inFlight = 0

SendMoney ==
    /\ balanceA >= 10
    /\ balanceA' = balanceA - 10
    /\ inFlight' = inFlight + 10
    /\ UNCHANGED balanceB

DeliverMoney ==
    /\ inFlight >= 10
    /\ balanceB' = balanceB + 10
    /\ inFlight' = inFlight - 10
    /\ UNCHANGED balanceA

\* Koniec: wszystko dostarczone. Bez tego kroku TLC zgłosiłby zakleszczenie.
Done ==
    /\ balanceA = 0
    /\ inFlight = 0
    /\ UNCHANGED <<balanceA, balanceB, inFlight>>

Next == SendMoney \/ DeliverMoney \/ Done

\* Niezmiennik: pieniądze nigdy nie znikają ani nie powstają z powietrza
MoneyConserved == (balanceA + balanceB + inFlight) = 200
====
```

Dodajmy do tego modelu akcję `DuplicateMessage`: sieć dostarcza ten sam komunikat drugi raz, a odbiorca nie ma klucza idempotencji. TLC zwróci wtedy **kontrprzykład** — najkrótszą listę kroków, po której suma wynosi `210` zamiast `200`. Akcja `Done` niczego nie zmienia. Jest potrzebna, bo gdy konto A dojdzie do zera i nic nie jest w drodze, żaden inny krok nie jest możliwy, a TLC domyślnie zgłasza taki stan jako błąd.

> **Kiedy stosować TLA+?** Nie do sprawdzania formularzy CRUD. TLA+ przydaje się przy projektowaniu **protokołów współbieżnych i rozproszonych** (własna saga płatnicza, mechanizm migracji shardów bez przestoju, rozproszone blokady, protokół replikacji), gdzie błąd ujawnia się rzadko i trudno go potem odtworzyć. AWS opisał użycie TLA+ m.in. przy DynamoDB i S3. Trzeba doliczyć czas na naukę języka i na utrzymanie modelu, gdy protokół się zmieni.

Czytanie zapisu: `'` oznacza wartość po kroku (`balanceA'`), `/\` to „i”, `\/` to „lub”, a `UNCHANGED` mówi, które zmienne krok pozostawia bez zmian. Akcja opisuje, kiedy krok jest możliwy i co zmienia, a TLC sam próbuje wszystkich kolejności. Model ma być dużo mniejszy od systemu: pomiń to, co nie wpływa na niezmiennik. Liczba stanów rośnie bardzo szybko z rozmiarem modelu, więc zaczynaj od najmniejszych wartości.

## Ćwiczenia

W obu zadaniach nazwij najpierw warunek, który nie może zostać złamany, a potem sposób, żeby to sprawdzić.

1. **Eksperyment chaosu dla systemu płatności:** serwis Go wywołuje zewnętrznego dostawcę płatności (PSP). Opisz eksperyment: (a) stan ustalony (*steady state*), (b) wstrzykiwaną usterkę przez `toxiproxy`, (c) oczekiwane zachowanie systemu i (d) warunek przerwania eksperymentu (*abort condition*).
2. **DST vs TLA+:** projektujesz nowy mechanizm bezpiecznej migracji tenanta między komórkami (*Cell-Based Architecture*) bez utraty zapisów w trakcie przełączania. Czym różni się rola TLA+ od roli DST w weryfikacji tego projektu?

<details><summary>Rozwiązania referencyjne</summary>

1. (a) **Steady state:** odsetek zaakceptowanych żądań `POST /checkout` (zapisanych w `outbox`/kolejce) ≥ `99,9%`, latencja p95 serwisu `< 200 ms`, liczba goroutines i połączeń z bazą w normie. (b) **Usterka:** `toxiproxy` dodaje `latency=3000ms` (przekraczające timeout klienta `1500 ms`) na połączeniu wychodzącym do mocka PSP. (c) **Oczekiwane zachowanie:** timeout przerywa wiszące żądania, *Circuit Breaker* otwiera się po progu błędów, pula połączeń HTTP nie wyczerpuje się, a klienci dostają czytelny komunikat degradacji (lub zlecenie trafia do kolejki z kluczem idempotencji). (d) **Abort condition:** wzrost błędów `5xx` na niezależnych endpointach (np. przeglądanie katalogu) > `0,5%` lub wyczerpanie puli połączeń PostgreSQL > `80%`.

   Timeout płatności nie mówi, czy PSP obciążył klienta. Eksperyment powinien więc sprawdzić także to, czy po usunięciu usterki wszystkie płatności o nieznanym wyniku zostały uzgodnione i żadna nie wykonała się dwa razy.

2. **TLA+** weryfikuje **sam projekt protokołu** (na etapie RFC/ADR, jeszcze przed napisaniem kodu) — sprawdza, czy nie ma luki w kolejności kroków przełączania (np. wyścig między ostatnim zapisem do starej komórki a startem nowej). **DST** weryfikuje **kod** (serializację, błędy dysku, timeouty) w tysiącach losowych scenariuszy, które można powtórzyć dzięki `seed`.

   Żadna z metod nie zastępuje drugiej ani zwykłych testów. Model może być poprawny, a kod robić coś innego, dlatego niezmienniki zapisane w TLA+ warto powtórzyć jako asercje w testach i jako zapytania kontrolne na produkcji.

</details>

## Ściągawka

| Technika weryfikacji | Co sprawdza | Siła | Ograniczenie |
|---|---|---|---|
| **Chaos Engineering (`toxiproxy`, `tc`)** | Działającą infrastrukturę, konfigurację timeoutów, *Circuit Breaker*, *retry* | Wykrywa błędy konfiguracji i sieci w prawdziwym środowisku | Czas rzeczywisty, trudna powtarzalność rzadkich wyścigów |
| **Deterministic Simulation Testing (DST)** | Kod produkcyjny w symulowanej sieci/dysku z jednym `seed` | Pełna powtarzalność, czas wirtualny zamiast rzeczywistego | Wymaga deterministycznej architektury I/O od początku |
| **TLA+ (*Model Checking*)** | Logikę projektu protokołu przed napisaniem kodu | Przegląda wszystkie stany modelu i podaje kontrprzykład | Sprawdza model (specyfikację), nie kod w Go/Rust |

## Podsumowanie

1. Chaos Engineering opiera się na hipotezie stanu ustalonego i kontrolowanym promieniu rażenia — test z `toxiproxy` pokazuje *retry storm* (4× więcej prób) oraz to, co *Circuit Breaker* zatrzymuje, a czego nie.
2. Deterministic Simulation Testing (DST) pozwala testować rozproszony kod w czasie wirtualnym i powtórzyć każdy znaleziony błąd z tego samego ziarna losowości.
3. TLA+ pomaga znaleźć błędy logiczne w krytycznych protokołach rozproszonych na etapie projektowania, zanim powstaną tysiące linii kodu.

<!-- nawigacja -->

---

**Poprzedni moduł:** [9. Performance Engineering i teoria kolejek w praktyce](09-performance-engineering-kolejki.md) · **Następna część:** [6. Zaawansowane case studies](../06-zaawansowane-case-studies/01-ksiega-glowna-platnosci.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
