---
id: "4"
title: "Metodyka projektowania systemu (krok po kroku)"
difficulty: "beginner"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/03-szacowanie-zasobow.md"
---

# 4. Metodyka projektowania systemu (krok po kroku)

## Informacje o module

- **Poziom trudności:** beginner
- **Wymagania wstępne:** [3. Szacowanie zasobów (*back-of-the-envelope*)](03-szacowanie-zasobow.md)
- **Cele nauki:**
  1. Prowadzić uporządkowaną, 5-etapową sesję projektową (na spotkaniu z zespołem i biznesem albo podczas pisania dokumentu RFC, czyli propozycji zmiany do oceny przez innych).
  2. Unikać skakania do konkretnych technologii („postawmy Kafkę i Redis”) przed ustaleniem wymagań.
  3. Sprawdzać gotowy szkic pytaniami o wąskie gardła i tryby awarii (*failure modes*).

---

Przy otwartym zadaniu (*„zaprojektujmy nowy system powiadomień pasażerskich”*) łatwo od razu przejść do znanych narzędzi: *„tu damy Kafkę, tu mikroserwis w Go, tu NoSQL…”* — zanim ktokolwiek ustalił, czy powiadomień jest 50 na minutę czy 500 tysięcy, czy wolno je opóźnić o 30 sekund i co jest źródłem prawdy o subskrypcjach.

Odpowiedzi na te pytania potrafią zmienić projekt całkowicie. Przy 50 powiadomieniach na minutę wystarczy pętla w jednym procesie i tabela w bazie. Przy 500 tysiącach trzeba rozdzielić przyjmowanie od wysyłki, pilnować limitów dostawcy SMS i zdecydować, co robić z wiadomością, która straciła aktualność w kolejce. Kto zaczyna od narzędzia, projektuje rozwiązanie problemu, którego jeszcze nie zna.

Pięć kroków opisanych niżej porządkuje taką rozmowę niezależnie od domeny. W praktyce nie zawsze idzie się nimi w linii prostej: szacunek z kroku 2 potrafi zmienić zakres z kroku 1 i wtedy trzeba się cofnąć.

Moduł przechodzi przez te kroki po kolei i mówi, co ma być wynikiem każdego. Potem zajmuje się drugą połową zadania, czyli tym, jak poprowadzić rozmowę, żeby zespół i osoby od biznesu wybierały na podstawie tych samych faktów.

## 1. Pięć kroków sesji projektowej architekta

```mermaid
flowchart LR
    S1["1. Zakres i NFR<br/>(co wchodzi, co NIE,<br/>SLO, RPO, spójność)"] --> S2["2. Szacunki skali<br/>(Peak RPS, RAM,<br/>przyrost dysku)"]
    S2 --> S3["3. Kontrakt API<br/>i rdzeń modelu danych"]
    S3 --> S4["4. Szkic High-Level<br/>(najprostszy działający<br/>przepływ end-to-end)"]
    S4 --> S5["5. Deep Dive & Awarie<br/>(wąskie gardła, SPOF,<br/>skalowanie, trade-offs)"]
```

### Krok 1: Zawężenie zakresu funkcjonalnego i NFR (ustal granice!)
- Wypisz **3–5 najważniejszych przypadków użycia** (*in-scope*) oraz jawnie nazwij to, czego **nie** budujemy w tej fazie (*out-of-scope*).
- Ustal kluczowe NFR: stosunek odczytów do zapisów (*read:write ratio*, np. `100:1` vs `1:10`), docelowe `p99`, wymagana spójność (*silna ACID* dla pieniędzy vs *eventual consistency* do 3 sekund dla tablicy odjazdów), `SLO` oraz `RPO`/`RTO`.

***Eventual consistency*** (spójność ostateczna) oznacza, że kopie danych przez chwilę mogą się różnić, ale bez nowych zapisów w końcu się zrównają. Lista rzeczy poza zakresem jest tak samo ważna jak lista funkcji: bez niej każdy uczestnik spotkania wychodzi z inną wizją tego, co powstaje.

### Krok 2: Szybkie szacowanie skali (*back-of-the-envelope*)
- Policz szczytowe `RPS` odczytu i zapisu, rozmiar gorącego zbioru w RAM oraz przyrost danych na rok. Zapisz te liczby na tablicy lub na początku RFC, bo do nich będą się odwoływać kolejne wybory.

**Gorący zbiór** to ta część danych, po którą sięga się ciągle. Od tego, czy mieści się w pamięci, zależy w dużej mierze szybkość odczytów.

### Krok 3: Zewnętrzny kontrakt API oraz rdzeń modelu danych
- Zanim narysujesz mikroserwisy, naszkicuj **3–4 główne endpointy / komunikaty** (wejście, wyjście, klucz idempotentności, paginacja) oraz **główne encje danych** (klucze główne, relacje, gdzie leży *source of truth*). Podział na komponenty łatwiej ustalić, gdy wiadomo, które dane zmieniają się razem.

**Klucz idempotentności** to identyfikator operacji nadany przez klienta, dzięki któremu ponowione żądanie nie wykona jej drugi raz (moduł 8). **Paginacja** to zwracanie długiej listy po kawałku.

### Krok 4: Najprostszy działający projekt wysokopoziomowy (*High-Level Design, C2*)
- Narysuj kompletną ścieżkę od klienta (przeglądarka / pojazd / kasownik), przez load balancer i usługę aplikacyjną, do bazy danych — **bez przedwczesnych komplikacji**. Pokaż osobno ścieżkę zapisu (*write path*) i ścieżkę odczytu (*read path*).

Oznaczenie **C2** pochodzi z modelu C4 i oznacza poziom kontenerów, czyli osobno uruchamianych części systemu: aplikacji, baz, kolejek. **Load balancer** rozdziela żądania między instancje usługi. Rozdzielenie ścieżek pomaga, bo zapis i odczyt mają zwykle inny ruch i inne wymagania.

### Krok 5: Pogłębienie wąskich gardeł, tryby awarii i kompromisy (*Deep Dive*)
Dopiero teraz sprawdź szkic liczbami z Kroku 2 i pytaniami o awarie:
- *„Która część szkicu z Kroku 4 pierwsza przestanie wystarczać przy `10×` wzroście szczytu?”* → tu (i tylko tu) dodajesz cache, kolejkę buforującą piki, replikę odczytową albo partycjonowanie.
- *„Co jest pojedynczym punktem awarii (SPOF)? Co zobaczy użytkownik, gdy ta baza / ten zewnętrzny dostawca przestanie odpowiadać na 5 minut?”*
- *„Jak monitorujemy zdrowie tego przepływu (które metryki SLI wywołują alarm na dyżurze) i jak wdrażamy zmiany schematu bez przestoju?”*

**SPOF** (*single point of failure*) to element, którego awaria zatrzymuje całość. Nie każdy trzeba usunąć. Czasem druga instancja kosztuje więcej niż godzina przestoju raz na dwa lata, i wtedy wystarczy to świadomie zapisać razem z planem odtworzenia.

## 2. Jak prowadzić rozmowę jako lider techniczny (w zespole i z biznesem)

Sam zestaw kroków nie wystarczy, jeśli sesja zamienia się w spór o ulubione technologie. Wtedy decyzja zapada od zmęczenia albo stażu, a po pół roku nikt nie pamięta, dlaczego tak, i dyskusja wraca od początku. Prowadzący nie musi znać odpowiedzi. Jego zadaniem jest pilnować, żeby było wiadomo, na jakie pytanie zespół odpowiada i na czym opiera wybór.

Kilka rzeczy pomaga, gdy prowadzisz taką sesję z zespołem:

- **Zaczynaj od problemu i ograniczeń, nie od gotowej odpowiedzi.** Zdanie *„zrobimy to na Event Sourcingu”* zamyka dyskusję. Można zacząć tak: *„musimy obsłużyć 2 000 RPS odczytów rozkładu przy budżecie 2 maszyn on-prem i zachować pełny audyt zmian planistów — porównajmy dwie opcje”*. Wtedy każdy może sprawdzić propozycję względem tych samych ograniczeń.
- **Przedstaw co najmniej 2 realne warianty** (np. *Opcja A: prostsza, szybsza w budowie, sufit przy X*; *Opcja B: wyższy koszt operacyjny, skaluje się do 10X*) — przy jednej opcji nie widać, z czego rezygnujemy. Wariant dopisany tylko po to, żeby go odrzucić, też niczego nie wnosi.
- **Zapisuj otwarte pytania zamiast je zgadywać.** Gdy nikt na sali nie wie, ilu pasażerów włączy powiadomienia, zapisz założenie, właściciela i termin sprawdzenia, i projektuj dalej.

(*Event Sourcing*, czyli zapisywanie historii zdarzeń zamiast bieżącego stanu, i *on-prem*, czyli własna infrastruktura, to terminy rozwijane w dalszej części tutorialu.)

Nie każda zmiana wymaga pięciu kroków. Nowe pole w formularzu nie potrzebuje szacowania skali. Pełną sesję zostaw dla nowych podsystemów i decyzji trudnych do cofnięcia z modułu 1.

## Ćwiczenia

Oba zadania polegają na zadaniu właściwego pytania, zanim padnie odpowiedź techniczna.

1. **Wykrywanie brakujących pytań (Krok 1):** produktowiec mówi: *„Zaprojektujmy eksport raportów PDF dla przewoźników”*. Wypisz 4 konkretne pytania z Kroku 1 i 2, od których zależy, czy będzie to prosty synchroniczny endpoint HTTP `GET`, czy asynchroniczne zadanie w tle z zapisem do S3/MinIO i linkiem powiadomienia.
2. **Test awarii (Krok 5):** na twoim diagramie z Kroku 4 pojawił się Redis jako cache rozkładów przed PostgreSQL-em. Jakie pytanie z Kroku 5 musisz zadać o moment restartu pustego Redisa w środku porannego szczytu?

<details><summary>Rozwiązania referencyjne</summary>

1. (a) Ile trwa wygenerowanie jednego PDF-a i z ilu wierszy danych korzysta (50 ms z 200 wierszy czy 45 sekund z 10 mln wierszy — powyżej `1–2 s` synchroniczne żądanie długo zajmuje zasoby i ryzykuje timeout na proxy)?
   (b) Ile raportów generuje się równocześnie w szczycie (np. 1. dnia miesiąca o 8:00)?
   (c) Jaki jest rozmiar wynikowego pliku PDF i jak długo musi być przechowywany do ponownego pobrania (archiwum rozliczeniowe)?
   (d) Kto ma prawo pobrać wygenerowany raport (kontrola uprawnień / wygasające Presigned URL)?

   **S3/MinIO** to magazyn plików dostępny przez API, a ***Presigned URL*** to podpisany adres, który przez ograniczony czas pozwala pobrać albo wgrać jeden plik (moduł 10). Odpowiedzi mogą też pokazać, że raporty są dwa: mały podgląd na żądanie i duże rozliczenie miesięczne w tle.
2. *„Czy sam PostgreSQL udźwignie bezpośrednio cały szczytowy ruch odczytu (w przykładzie z modułu 3 ok. `1 300 RPS`) przez 30 sekund, gdy Redis wstanie po restarcie z pustą pamięcią (*cold cache / cache stampede*)?”* — jeśli nie, potrzebne jest łączenie identycznych zapytań (`singleflight` w Go), rozgrzewanie cache'u (*cache warming*) albo limit ruchu i degradacja. Łączenie zapytań opisuje moduł 7, a ograniczanie ruchu i degradację część 2.

   Zauważ, że cache dodany dla wygody potrafi po cichu stać się warunkiem działania. Jeśli baza nie udźwignie ruchu bez niego, Redis należy monitorować i chronić jak bazę.

</details>

## Ściągawka

| Etap metodyki | Rezultat etapu | Błąd do uniknięcia |
|---|---|---|
| **1. Zakres i NFR** | Lista 3–5 funkcji + `SLO`, `p99`, spójność, `RPO/RTO` | Projektowanie bez ustalenia, co jest ważniejsze: spójność czy dostępność |
| **2. Szacunki** | Peak RPS (read/write), gorący RAM, TB/rok | Pominięcie pików sezonowych |
| **3. API i Dane** | Główne endpointy + właścicielstwo tabel | Rysowanie mikroserwisów przed zrozumieniem modelu danych |
| **4. Szkic HLD** | Prosty, kompletny przepływ zapisu i odczytu | Wrzucenie 5 baz i 2 brokerów już do wersji startowej |
| **5. Deep Dive** | Usunięcie wąskich gardeł, SPOF, plan degradacji | Brak analizy *„co się stanie, gdy komponent X padnie?”* |

## Podsumowanie

1. Trzymaj się kolejności: **Wymagania i NFR → Szacunek skali → API i model danych → Prosty szkic end-to-end → Celowane rozwiązanie wąskich gardeł i awarii**.
2. Każdy dodatkowy klocek na diagramie (cache, kolejka, replika, drugi silnik bazy) powinien wynikać z konkretnej liczby lub ryzyka z kroków 1–2.
3. Dobry projekt architektoniczny poświęca tyle samo uwagi ścieżce błędu i degradacji co ścieżce poprawnego działania.

<!-- nawigacja -->

---

**Poprzedni moduł:** [3. Szacowanie zasobów (*back-of-the-envelope*)](03-szacowanie-zasobow.md) · **Następny moduł:** [5. Skalowanie pionowe vs poziome i stateless services](05-skalowanie-stateless.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
