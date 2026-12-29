---
id: "4"
title: "Case Study: Rozproszony scheduler i import rozkładów"
difficulty: "advanced"
section: "04-case-studies"
prerequisites:
  - "04-case-studies/03-powiadomienia-alerty.md"
---

# 4. Case Study: Rozproszony scheduler i import rozkładów

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [3. Case Study: System powiadomień i alertów pasażerskich](03-powiadomienia-alerty.md)
- **Cele nauki:**
  1. Zaprojektować rozproszony harmonogram zadań cyklicznych i opóźnionych (nocne przełączenie wersji rozkładu o `03:00`, importy GTFS, rozliczenia dobowe) działający w wielu replikach Go **tak, by zadanie nie zginęło, a jego skutek nie wystąpił dwa razy**.
  2. Obsłużyć zawieszone workery za pomocą mechanizmu **dzierżawy odnawianej w trakcie pracy (*Lease + Heartbeat*)**.
  3. Wybierać między prostym schedulerem na **PostgreSQL (`SKIP LOCKED`)** a silnikiem **Temporal**.

---

Na jednym serwerze wystarcza wpis w `crontab` na `03:00`. Na produkcji działają jednak np. 4 kontenery Go, żeby przetrwać awarię węzła, i pojawiają się dwa problemy:
- jeśli każdy z 4 kontenerów uruchomi o `03:00` to samo zadanie — wygenerujesz faktury i przełączysz rozkłady **4 razy naraz**;
- jeśli przypniesz `crona` do maszyny nr 1, a ona zrestartuje się o `02:59`, zadanie **nie wykona się w ogóle**, nikt nie dostanie alertu, a rano tablice pokażą stary rozkład.

**Scheduler** to element, który decyduje, kiedy i gdzie uruchomić zadanie. Potrzebujemy od niego dwóch gwarancji, które ciągną w przeciwne strony: nic nie może zginąć, więc po awarii trzeba ponawiać, i nic nie może wykonać się podwójnie, więc ponawiać trzeba ostrożnie. Dokładnie raz nie da się tego zagwarantować dla efektów poza bazą, dlatego kończy się na „co najmniej raz” i idempotentnych krokach.

Częsta pierwsza poprawka to zmienna konfiguracyjna „tylko ta replika uruchamia crona”. Usuwa powtórzenia, ale przywraca pojedynczy punkt awarii, o którym nikt nie pamięta, aż zawiedzie. Projekt w tym module idzie inaczej: wszystkie repliki są równe, a o tym, kto wykona zadanie, rozstrzyga baza. Zobaczysz model danych, który wyklucza podwójne utworzenie zadania, przejmowanie pracy po martwym workerze i wznawianie długiego importu, a na końcu próg, od którego lepszy staje się osobny silnik procesów.

## 1. Krok 1 i 2: Wymagania i skala

- **Funkcje:** (1) zadania cykliczne (*cron*, np. co noc o `02:30` przygotowanie paczek rozkładowych dla tablic na nową dobę), (2) zadania zaplanowane na konkretną chwilę (`run_at = '2026-12-25 00:00'`), (3) wieloetapowy import dużych paczek GTFS z możliwością wznowienia po błędzie (*checkpointing*).
- **NFR:** żadne okno harmonogramu nie może zostać pominięte po restarcie węzła (*catch-up*); najwyżej jeden wykonawca okna z ważną dzierżawą + idempotentne kroki; widoczność w UI dyspozytora (status `QUEUED / RUNNING / SUCCEEDED / FAILED`, czas trwania, log błędu).
- **Skala:** w typowym systemie B2B/SIP od kilkudziesięciu do kilkudziesięciu tysięcy zadań na godzinę — to najwyżej kilkanaście na sekundę, więc **PostgreSQL** poradzi sobie z tym bez nowej infrastruktury.

Ta skala przesądza o wyborze. Kilkanaście zadań na sekundę to dla PostgreSQL niewiele, a cztery repliki pytające co 5 sekund dokładają mniej niż jedno zapytanie na sekundę. Broker z opóźnionymi wiadomościami dodałby system do utrzymania, a i tak trzeba by gdzieś trzymać historię uruchomień dla dyspozytora. Osobny serwer z cronem byłby znowu jedną maszyną, której awaria zatrzymuje wszystko. Wymaganie *catch-up* mówi przy tym, że o zaległościach musi pamiętać coś trwałego, a nie zegar w procesie.

## 2. Krok 3 i 4: Pancerny model danych w PostgreSQL (`UNIQUE` okna + `Lease` + `SKIP LOCKED`)

Osobno zapisujemy **definicję harmonogramu** („co noc o 02:30”), a osobno **konkretne uruchomienia (`job_runs`)**. Każde uruchomienie ma okno czasowe (*slot*), a para nazwa zadania + slot jest unikalna:

```sql
CREATE TABLE jobs.job_runs (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    job_name        text NOT NULL,
    -- Klucz okna gwarantuje, że dla okna '2026-12-20T02:30Z' powstanie MAKSYMALNIE 1 wiersz!
    scheduled_slot  timestamptz NOT NULL,
    status          text NOT NULL CHECK (status IN ('QUEUED', 'RUNNING', 'SUCCEEDED', 'FAILED')),
    attempt         smallint NOT NULL DEFAULT 0,
    max_attempts    smallint NOT NULL DEFAULT 5,
    run_after       timestamptz NOT NULL,
    locked_by       text,
    lease_until     timestamptz,
    checkpoint      jsonb NOT NULL DEFAULT '{}'::jsonb,
    last_error      text,
    UNIQUE (job_name, scheduled_slot)
);

CREATE INDEX idx_job_runs_ready
    ON jobs.job_runs (run_after)
    WHERE status IN ('QUEUED', 'RUNNING');
```

**Slot** to planowana chwila uruchomienia, a nie moment faktycznego startu. Dzięki temu zadanie spóźnione o 20 minut nadal wiadomo, którą dobę ma przetworzyć. Kod zadania powinien brać datę ze slotu, a nie z `now()`, bo wtedy ponowne uruchomienie da ten sam wynik.

Zadania z tej tabeli repliki pobierają zapytaniem z `FOR UPDATE SKIP LOCKED`. `FOR UPDATE` blokuje wybrany wiersz, a `SKIP LOCKED` każe pozostałym workerom pominąć zablokowane i wziąć następne, zamiast czekać. Indeks powyżej jest częściowy: obejmuje tylko zadania, które mogą jeszcze wymagać pracy, więc nie rośnie razem z historią.

Dzięki temu wszystkie 4 repliki działają tak samo i nie trzeba wybierać lidera:

```mermaid
sequenceDiagram
    participant T as dowolna replika Go (Ticker co 5s)
    participant PG as PostgreSQL (jobs.job_runs)
    participant W as Pula Workerów Go

    T->>PG: 1. INSERT brakujących slotów crona: ON CONFLICT (job_name, scheduled_slot) DO NOTHING!
    W->>PG: 2. Pobierz gotowe zadanie (QUEUED lub wygasłe RUNNING: lease_until < now())<br/>FOR UPDATE SKIP LOCKED -> ustaw status='RUNNING', lease_until = now()+'2 min'
    loop Co 30 sekund podczas długiego importu GTFS
        W->>PG: 3. Heartbeat: przedłuż lease_until + zapisz checkpoint postępu!
    end
    W->>PG: 4. Zakończenie: status='SUCCEEDED' (lub backoff run_after przy błędzie)
```

Ten schemat rozwiązuje trzy problemy:
1. **Powielone uruchomienia crona:** gdy wszystkie 4 kontenery Go o `02:30:00` spróbują utworzyć slot `('publikacja_gtfs', '2026-12-20 02:30:00+00')`, dzięki `UNIQUE (job_name, scheduled_slot)` oraz `ON CONFLICT DO NOTHING` powstanie **jeden wiersz**. Ticker wstawia też sloty pominięte podczas przestoju. Ustal, jak daleko wstecz ma sięgać: po weekendowej awarii zaległe raporty zwykle chcesz nadrobić, ale 500 zaległych odświeżeń cache'u już nie.
2. **Kontener zabity w połowie pracy:** jeśli `Worker 1` zostanie zabity przez `SIGKILL` (lub serwer straci prąd) w trakcie długiego importu, przestaje wysyłać *heartbeat*. Po 2 minutach jego `lease_until` mija, a `Worker 2` przejmuje zadanie zapytaniem:
   `WHERE (status = 'QUEUED' AND run_after <= now()) OR (status = 'RUNNING' AND lease_until < now()) FOR UPDATE SKIP LOCKED`.
   Do tego warunku dodaj kontrolę `attempt < max_attempts`. Bez niej zadanie, które za każdym razem zabija worker (np. brakiem pamięci), będzie przejmowane w nieskończoność. Po wyczerpaniu prób ustaw `FAILED` i wyślij alert.
3. **Wznowienie od punktu kontrolnego (`checkpoint jsonb`):** długi import zapisuje postęp co paczkę (lub buduje kompletną wersję `'draft'` w bazie i przełącza ją atomowo na samym końcu), więc `Worker 2` nie zaczyna od zera. Punkt kontrolny zapisuj w tej samej transakcji co paczkę danych; inaczej po awarii jedna paczka może zostać pominięta albo wstawiona dwa razy.

**Dzierżawa** (*lease*) to blokada z terminem ważności, a ***heartbeat*** to regularny sygnał „nadal pracuję”, który ją przedłuża. Długość dzierżawy to kompromis: krótka szybciej oddaje zadanie po awarii, ale łatwiej uznaje żywego, chwilowo zawieszonego workera za martwego. Zauważ też, że blokada wiersza z `FOR UPDATE SKIP LOCKED` trwa tylko przez krótką transakcję pobrania. Potem zadania pilnują już `status` i `lease_until`.

Licznik `attempt` rozwiązuje jeszcze jeden przypadek. Worker może nie być martwy, tylko zawieszony: po długiej pauzie budzi się, gdy zadanie ma już ktoś inny, i próbuje zapisać swój wynik. Każdy heartbeat i każde zakończenie powinny więc mieć warunek `WHERE id = $1 AND attempt = $2` z numerem, który worker dostał przy przejęciu. Zero zmienionych wierszy znaczy, że zadanie nie należy już do niego, i ma przerwać pracę. Taki rosnący numer to ***fencing token***. Chroni tabelę zadań, ale nie zewnętrzne API, dlatego kroki i tak muszą być idempotentne.

## 3. Krok 5: Kiedy przejść z tabeli `job_runs` w PostgreSQL na silnik **Temporal**?

Pojedyncze zadania nie potrzebują osobnego orkiestratora. Gdy jednak do tabeli zaczynasz dopisywać rozgałęzienia, czekanie na decyzję człowieka i kompensacje, odtwarzasz Temporala w SQL-u:

**Temporal** zapisuje historię każdego kroku procesu. Po awarii odtwarza z niej stan i kod rusza dalej od miejsca przerwania, także po kilku tygodniach czekania. Takie podejście nazywa się ***durable execution***. Płacisz za nie osobnym serwerem i regułą, że kod sterujący procesem musi przy odtwarzaniu zachowywać się tak samo jak za pierwszym razem.

| Kryterium | PostgreSQL `job_runs` + `SKIP LOCKED` (lub biblioteka Go `River`) | Silnik *Durable Execution* (**Temporal**) |
|---|---|---|
| **Złożoność procesu** | Pojedyncze zadania cykliczne, importy wsadowe, wysyłki, retencja partycji | Wieloetapowe przepływy trwające dni/tygodnie z rozgałęzieniami, sygnałami od ludzi i Sagą między 6 serwisami |
| **Koszt operacyjny (TCO)** | **Bez nowego serwisu** — korzysta z istniejącego PostgreSQL i backupu | Wymaga utrzymania osobnego serwera Temporal + jego schematu i UI |
| **Kiedy wybrać** | **Domyślnie dla zadań w tle i cronów** | Dla długich procesów z wieloma krokami |

## Ćwiczenia

W obu zadaniach narysuj oś czasu i zaznacz na niej, co kto w danej chwili uważa za prawdę.

1. **Pułapka zmiany czasu letniego/zimowego (DST) w cronie:** nocna publikacja rozkładów ma ruszać o `02:30` czasu lokalnego `Europe/Warsaw`. Co dzieje się w ostatnią niedzielę marca (przeskok `02:00 → 03:00` — godzina `02:30` nie istnieje) oraz w ostatnią niedzielę października (godzina `02:30` występuje **dwa razy**)? Jak temu zaradzisz?
2. **Stary worker obudzony po pauzie (jak przy *Fencing Tokenie*):** `Worker 1` zawisł na sieci przez 3 minuty, jego `lease_until` wygasło, `Worker 2` przejął `job_run.id = 99` (podbijając `attempt` z `1` na `2`), po czym `Worker 1` odzyskał połączenie i próbuje zapisać swój stary `checkpoint` lub status `FAILED`. Jaki prosty warunek w `WHERE` zapytania `UPDATE` Workera zablokuje zapisy Workera 1?

<details><summary>Rozwiązania referencyjne</summary>

1. W marcu zadanie nie ruszy albo ruszy o innej godzinie, zależnie od biblioteki. W październiku może ruszyć dwa razy. Najprościej wybrać godzinę spoza okna `02:00–03:00` czasu lokalnego, np. `01:15` albo `03:30`. Planowanie w **UTC** usuwa dziury i powtórzenia, ale zadanie przesuwa się wtedy o godzinę względem lokalnego zegara, więc nadaje się do zadań technicznych, a nie do przełączenia rozkładu o określonej porze. W definicji harmonogramu zapisz więc strefę (`Europe/Warsaw`), wylicz z niej konkretną chwilę i zapisz ją w `scheduled_slot` jako `timestamptz`.

   **DST** (*daylight saving time*) to czas letni. Przetestuj obie daty przejścia w teście jednostkowym z wstrzykiwanym zegarem, zamiast czekać pół roku na produkcyjne sprawdzenie.

2. Kolumna **`attempt`** działa tu jak **Fencing Token**. Przy przejęciu zadania worker podbija `attempt = attempt + 1 RETURNING attempt` (np. dostaje `attempt = 2`). Każde kolejne zapytanie *heartbeat* i finalizacji wykonuje z warunkiem **`WHERE id = $1 AND attempt = $2`** — spóźniony `Worker 1` wysyłający `attempt = 1` dostaje `UPDATE 0`, rozpoznaje utratę dzierżawy i anuluje swój `context.Context`. Warunek chroni tylko tabelę `job_runs`. Zapisy danych importu też powinny go sprawdzać (w tej samej transakcji) albo być idempotentne.

   Anulowanie `context.Context` działa tylko tam, gdzie kod go sprawdza. Wywołanie zewnętrzne wysłane przed utratą dzierżawy i tak dotrze, więc dla takich kroków potrzebny jest klucz idempotentności złożony np. z nazwy zadania i slotu.

</details>

## Ściągawka

| Problem | Rozwiązanie |
|---|---|
| Ochrona przed 4× uruchomieniem crona w 4 replikach | `UNIQUE (job_name, scheduled_slot)` + `INSERT ... ON CONFLICT DO NOTHING` |
| Pobieranie zadań bez czekania na inne workery | `FOR UPDATE SKIP LOCKED` z indeksem częściowym |
| Odporność na `SIGKILL` workera w trakcie pracy | Kolumna `lease_until` odnawiana co 30 s (*heartbeat*) |
| Ochrona przed zawieszonym starym workerem | `WHERE id = $1 AND attempt = $2` (*attempt* jako *Fencing Token*) |

## Podsumowanie

1. Nie uruchamiaj nieskoordynowanych cronów w wielu replikach serwisu i nie przypinaj ważnego zadania do pojedynczej maszyny bez failoveru.
2. Połączenie `UNIQUE (job_name, scheduled_slot)`, odnawianej dzierżawy `lease_until`, licznika `attempt` (jako *Fencing Tokena*) oraz `FOR UPDATE SKIP LOCKED` w PostgreSQL daje scheduler odporny na awarie workerów bez nowych serwerów.
3. Użyj gotowej biblioteki kolejkowej na PostgreSQL (np. `River` w Go) dla codziennych zadań, a po silnik **Temporal**, gdy budujesz wielokrokowe, długotrwałe procesy z kompensacjami.

<!-- nawigacja -->

---

**Poprzedni moduł:** [3. Case Study: System powiadomień i alertów pasażerskich](03-powiadomienia-alerty.md) · **Następny moduł:** [5. Case Study: Wyszukiwarka połączeń i analityka floty](05-wyszukiwarka-analityka.md) · [Spis treści](../README.md#część-4-case-studies)
