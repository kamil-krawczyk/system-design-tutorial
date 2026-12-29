---
id: "5"
title: "CAP, PACELC i modele spójności"
difficulty: "intermediate"
section: "02-dane"
prerequisites:
  - "02-dane/04-replikacja-sharding.md"
---

# 5. CAP, PACELC i modele spójności

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [4. Replikacja, partycjonowanie i sharding](04-replikacja-sharding.md)
- **Cele nauki:**
  1. Poprawnie rozumieć twierdzenie **CAP** (bez popularnego mitu „wybierz dowolne 2 z 3”) oraz jego rozszerzenie **PACELC**.
  2. Wybierać między zachowaniem **CP** (odmów zapisu zamiast dopuścić do sprzeczności) a **AP** (przyjmij i pogódź później) dla konkretnych funkcji tego samego systemu.
  3. Rozumieć spektrum modeli spójności: *Linearizability* → *Causal / Read-your-writes* → *Eventual Consistency*.

---

Dane z poprzedniego modułu istnieją teraz w kilku kopiach na kilku maszynach, a maszyny rozmawiają przez sieć. Co ma zrobić węzeł, który dostał zapis, ale nie może się skontaktować z pozostałymi? Przyjąć go i ryzykować, że ktoś inny przyjmie sprzeczny, czy odmówić i zostawić użytkownika z błędem?

Twierdzenie CAP, które o tym mówi, często streszcza się tak: *„masz Spójność (C), Dostępność (A) i Odporność na podział sieci (P) — wybierz dowolne dwa”*. To mylące, bo **z `P` nie da się zrezygnować**: przełączniki się restartują, łącza bywają przerywane, a pakiety giną. Wybór dotyczy tylko tego, co system zrobi, gdy do podziału dojdzie.

**Podział sieci** (*network partition*) to sytuacja, w której węzły działają, ale część z nich nie może się ze sobą komunikować. Nie ma on nic wspólnego z partycjonowaniem tabel z modułu 4, mimo podobnej nazwy.

W praktyce te decyzje zapadają często bez słowa o CAP: ktoś włącza odczyty z repliki albo dodaje cache i nikt nie pyta, czy dana operacja to zniesie. W module najpierw jest to, co CAP i jego rozszerzenie PACELC mówią naprawdę, potem wybór dla konkretnych operacji biznesowych, a na końcu pośrednie gwarancje, które w większości przypadków wystarczają.

## 1. Jak naprawdę działa CAP — i dlaczego na co dzień rządzi PACELC?

CAP odpowiada na pytanie: **gdy sieć między węzłami ulegnie podziałowi (`P` — *Network Partition*), co poświęcisz w tym czasie?** Pozostałe dwie litery mają w tym twierdzeniu wąskie znaczenie. `C` to liniowość (*linearizability*): każdy odczyt widzi ostatni zakończony zapis. To nie jest „C” z ACID, które oznacza zachowanie reguł integralności bazy. `A` oznacza, że każdy działający węzeł odpowiada na żądanie bez błędu. To też mocniejsze wymaganie niż dostępność z modułu o SLO.

```mermaid
flowchart TD
    NET{"Czy wystąpił podział sieci (P)<br/>między węzłami danych?"}
    NET -- "TAK (awaria sieci)" --> CAP{"Wybór CAP:"}
    CAP -- "Wybieram Spójność (CP)" --> CP_RES["Mniejszość / odcięty węzeł<br/>ODMAWIA zapisu (błąd 503),<br/>żeby nie sprzedać 2x tego samego miejsca!"]
    CAP -- "Wybieram Dostępność (AP)" --> AP_RES["Oba węzły przyjmują ruch,<br/>ale zwracają chwilowo nieaktualny<br/>lub rozbieżny stan!"]
    NET -- "NIE (99,9% normalnej pracy — Else)" --> ELC{"Wybór PACELC (Else):"}
    ELC -- "Wybieram Latencję (EL)" --> EL_RES["Odpowiedz od razu lokalnie<br/>(ryzyko odczytu sprzed 50 ms)"]
    ELC -- "Wybieram Spójność (EC)" --> EC_RES["Poczekaj na kworum / Primary<br/>(wyższa latencja, zawsze świeże dane)"]
```

W systemie typu `CP` nie cała usługa przestaje działać. Strona podziału, która ma większość węzłów, obsługuje ruch dalej, a odmawia tylko mniejszość. Większość jest potrzebna, bo dwie mniejszości mogłyby podjąć sprzeczne decyzje.

Twierdzenie **PACELC** (Daniel Abadi) dodaje to, o czym CAP milczy: **co dzieje się przez resztę czasu, gdy sieć działa (*Else*)?** Nazwa to skrót: *if Partition, then Availability or Consistency, Else Latency or Consistency*. Wtedy też wybierasz między **Latencją (`L`)** a **Spójnością (`C`)**.
- Jeśli czekasz na synchroniczną replikację kworum między dwiema serwerowniami (**`PC/EC`**), masz silną spójność, ale każdy zapis jest wolniejszy o RTT sieci.
- Jeśli czytasz z lokalnego cache'u lub asynchronicznej repliki blisko użytkownika (**`PA/EL`**), odpowiadasz w ok. `1 ms`, ale godzisz się na kilkadziesiąt milisekund nieświeżości.

Ta druga połowa waży w codziennej pracy więcej, bo podział sieci trwa minuty w roku, a cenę za spójność płacisz przy każdym żądaniu.

## 2. CP vs AP to wybór *per operacja biznesowa*, nie jeden na całą firmę!

O wyborze decydują skutki dla użytkownika, a nie właściwości bazy. Dlatego pytanie do biznesu zadaje się bez skrótów CAP/PACELC:

- **Przypadek `CP` (Spójność ponad Dostępność): rezerwacja konkretnego miejsca nr `14A` w pociągu dalekobieżnym lub obciążenie salda portmonetki.**
  *Pytanie do biznesu:* „Jeśli połączenie z główną bazą zostanie przerwane na 2 minuty, wolicie pokazać komunikat *Przepraszamy, spróbuj za chwilę*, czy sprzedać to samo miejsce `14A` trzem pasażerom?”. Spodziewana odpowiedź: **zablokować sprzedaż (`CP`)**.
- **Przypadek `AP` (Dostępność ponad ścisłą Spójność): tablica odjazdów na przystanku i kasownik w autobusie w tunelu.**
  *Pytanie do biznesu:* „Gdy autobus jedzie przez las bez zasięgu GSM, kasownik ma przestać kasować bilety i zablokować wejście pasażerom, czy skasować bilet lokalnie (offline) i zsynchronizować listę skasowań po powrocie zasięgu?”. Spodziewana odpowiedź: **działać dalej (`AP`)** i pogodzić się z tym, że część kasowań okaże się nieważna.

Wybór `AP` zawsze pociąga za sobą drugie pytanie, które trzeba zadać od razu: co robimy, gdy po połączeniu okaże się, że dane są sprzeczne? Bez odpowiedzi nie masz projektu `AP`, tylko odłożony problem.

## 3. Praktyczne modele spójności między dwoma skrajnościami

**Model spójności** to obietnica, co czytający może zobaczyć po cudzym lub własnym zapisie. Między „wszyscy na Ziemi widzą tę samą wartość w tej samej nanosekundzie” a „kiedyś się wyrówna” są stany pośrednie:

1. **Silna spójność / Linearyzowalność (*Strong / Linearizable*):** po zakończeniu zapisu każdy kolejny odczyt z dowolnego miejsca widzi nową wartość (np. odczyt z *Primary* PostgreSQL lub kworum Raft/etcd). Potrzebna przy wyborze lidera, unikalnych rezerwacjach i saldach.
2. **Read-your-writes (spójność sesyjna autora):** pozostali pasażerowie mogą zobaczyć nowy komentarz lub zmienione zdjęcie profilowe z opóźnieniem 2 sekund, ale **autor zmiany widzi własny zapis od razu po odświeżeniu ekranu**. (Realizacja: po `COMMIT` zapisz w ciasteczku pozycję w WAL, czyli `LSN`, i kieruj odczyty autora na *Primary*, dopóki replika nie dojdzie do tego miejsca).
3. **Monotonic Reads (brak cofania się w czasie):** jeśli użytkownik zobaczył już wersję `v5` komunikatu na replice A, kolejne odświeżenie nie może trafić na bardziej opóźnioną replikę B i pokazać mu starej wersji `v4`. Najprościej zapewnić to, kierując użytkownika stale na tę samą replikę. **Spójność przyczynowa (*Causal*)** łączy obie te gwarancje i rozciąga je na innych: kto widzi odpowiedź, widzi też komentarz, na który odpowiedziano.
4. **Spójność ostateczna (*Eventual Consistency*):** jeśli ustaną nowe zapisy, wszystkie repliki i cache'e dojdą w końcu do tego samego stanu. Sama gwarancja nie mówi, po jakim czasie, więc opóźnienie trzeba mierzyć. Pasuje do liczników wyświetleń, analityki i prognoz ETA.

Silniejsza gwarancja kosztuje więcej czekania, więc dobieraj najsłabszą, przy której użytkownik nie zobaczy niczego dziwnego.

## Ćwiczenia

W obu zadaniach opisz najpierw, co zobaczy człowiek, a dopiero potem nazwij model.

1. **Klasyfikacja PACELC:** przypisz model `PC/EC` lub `PA/EL` do: (a) rozproszonego magazynu koordynacji `etcd` używanego do wyboru lidera (Raft), (b) globalnego cache'u CDN serwującego publiczną mapę utrudnień z `TTL = 10 s`.
2. **Rozwiązywanie konfliktów w modelu `AP` (kasownik offline):** pasażer ma na koncie 1 bilet jednorazowy w aplikacji. Wsiada w miejscu bez zasięgu i próbuje odbić ten sam kod QR w dwóch kasownikach w tej samej minucie, zanim którykolwiek odzyska zasięg. Jak obsłużysz to po synchronizacji?

<details><summary>Rozwiązania referencyjne</summary>

1. - **(a) `etcd` (Raft): `PC/EC`** — podczas podziału sieci mniejszość odmawia operacji (`PC`), a podczas normalnej pracy zapis i linearyzowalny odczyt czekają na kworum większości (`EC`).
   - **(b) CDN cache: `PA/EL`** — odpowiada z najbliższego węzła brzegowego bez pytania serwera źródłowego przy każdym żądaniu (`EL`), kosztem do 10 sekund opóźnienia. `PA` nie bierze się jednak samo: gdy źródło jest niedostępne, a wpis wygasł, CDN zwróci błąd, chyba że pozwolisz mu podać starą wersję (`stale-if-error`).

   Zauważ, że obie klasyfikacje opisują konfigurację, a nie tylko produkt. `etcd` pozwala też na tańsze odczyty bez kworum, które mogą być nieaktualne.
2. Bez łączności kasowniki nie mogą wiedzieć o sobie, więc podwójnego użycia nie da się wykluczyć — można je ograniczyć i wykryć. Kod QR zawiera podpisany token o krótkiej ważności, co zmniejsza okno nadużycia. Po odzyskaniu sieci kasowniki przesyłają zdarzenia z tokenem, czasem i numerem pojazdu. Pierwsze skasowanie zamyka bilet, a kolejne trafia do reguły ustalonej z biznesem: dopłata, blokada konta albo wpisanie tokenu na listę blokad rozsyłaną do kasowników. Trzeba też z góry przyjąć, jaka strata jest do zaakceptowania.

   Kasownik ma za to jedną rzecz, którą może zrobić sam: odrzucić drugi raz ten sam token u siebie. Czas „pierwszego” skasowania bierze się z zegarów dwóch urządzeń, które mogą się różnić, o czym mówi moduł 11.

</details>

## Ściągawka

| Pojęcie | W jednym zdaniu |
|---|---|
| **CAP** | Podczas awarii połączenia między węzłami (`P`) wybierasz: odmowę, żeby zachować spójność (**`CP`**) albo odpowiedź z ryzykiem rozbieżności (**`AP`**) |
| **PACELC** | Nawet bez awarii sieci (`E`) wybierasz między niższą latencją (**`L`**) a czekaniem na pełną synchronizację (**`C`**) |
| **Read-your-writes** | Autor zmiany widzi ją od razu (np. routing po `WAL LSN` lub tymczasowy odczyt z *Primary*) |
| **Eventual Consistency** | Szybkie i dostępne odczyty tam, gdzie krótkie opóźnienie niczego nie psuje |

## Podsumowanie

1. Podziały sieci się zdarzają. Dla każdej funkcji systemu zdecyduj, czy lepiej wtedy zatrzymać zapis (`CP`), czy kontynuować z późniejszym uzgodnieniem (`AP`).
2. Na co dzień o architekturze cache'owania i replikacji decyduje druga połowa **PACELC**: ile milisekund czekania jest warta świeżość odczytu.
3. Tam, gdzie wybierasz *Eventual Consistency*, rozważ gwarancję *Read-your-writes*. Bez niej użytkownik po zapisie widzi stare dane i zapisuje jeszcze raz.

<!-- nawigacja -->

---

**Poprzedni moduł:** [4. Replikacja, partycjonowanie i sharding](04-replikacja-sharding.md) · **Następny moduł:** [6. Transakcje rozproszone, idempotencja i Saga](06-transakcje-outbox-saga.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
