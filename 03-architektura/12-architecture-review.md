---
id: "12"
title: "Prowadzenie przeglądów architektury (Architecture Review)"
difficulty: "advanced"
section: "03-architektura"
prerequisites:
  - "03-architektura/11-adr-rfc.md"
---

# 12. Prowadzenie przeglądów architektury (*Architecture Review*)

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [11. ADR i dokumenty RFC](11-adr-rfc.md)
- **Cele nauki:**
  1. Prowadzić przegląd architektury jako wsparcie zespołu, a nie bramkę blokującą wydania.
  2. Stosować gotową **8-punktową checklistę Architecture Review** do każdego nowego dokumentu RFC.
  3. Moderować z zespołem krótkie ćwiczenie **Pre-Mortem**, które ułatwia mówienie o zagrożeniach projektu.

---

Przegląd architektury źle działa jako komitet, który zbiera się raz w miesiącu, nie czyta dokumentu przed spotkaniem i mówi „nie”, choć za termin odpowiada ktoś inny. Zespoły zaczynają go wtedy omijać.

Cel jest inny: **znaleźć problemy projektu, dopóki poprawka oznacza zmianę dokumentu, a nie działającego systemu**. Da się to osiągnąć tylko wtedy, gdy autor nie boi się pokazać niepewnych miejsc.

Przegląd to rozmowa o projekcie przed jego budową, prowadzona przez kilka osób, które nie są jego autorami. Nie jest to code review, bo kodu zwykle jeszcze nie ma. Nie każda zmiana go wymaga: zarezerwuj go dla tych, które są drogie do odwrócenia, dotykają kilku zespołów albo danych wrażliwych.

Błąd w projekcie znaleziony na etapie dokumentu kosztuje godzinę dyskusji. Ten sam błąd po wdrożeniu kosztuje migrację danych albo nocny dyżur. Moduł pokazuje, jak prowadzić przegląd, żeby ludzie chcieli na niego przychodzić, jakie pytania zadawać za każdym razem i jak krótkim ćwiczeniem wydobyć obawy, których nikt nie powiedział na głos.

## 1. Jak zorganizować skuteczny i lekki proces *Architecture Review*

1. **Czytanie przed spotkaniem (asynchroniczny start):** autor rozsyła pull request z 2–3-stronicowym RFC i diagramem C2 minimum 24 godziny wcześniej. Drobne pytania wyjaśniające padają w komentarzach na GitHubie/GitLabie, dzięki czemu 45-minutowe spotkanie poświęcacie wyłącznie na **2–3 najtrudniejsze kompromisy**.
2. **Krytykuj właściwości systemu na liczbach, nie człowieka:**
   - *Źle:* „Ten pomysł ze synchronicznym webhookiem jest bez sensu, kto tak robi?”.
   - *Lepiej (pytanie o scenariusz):* „W kroku 3 zewnętrzny ERP ma w umowie okna serwisowe po 2 godziny w weekendy. Co zobaczy pasażer kupujący bilet w niedzielę, gdy to synchroniczne wywołanie dostanie timeout po 5 sekundach?”. Takie pytanie wskazuje konkretny problem i zostawia autorowi wybór rozwiązania, np. przeniesienie wywołania do Outboxa. Jeśli widzisz poważny błąd i znasz odpowiedź, powiedz to bez udawania pytania.
3. **Jasny wynik spotkania:** przegląd kończy się jedną z trzech decyzji: (a) **Zatwierdzone**, (b) **Zatwierdzone z konkretnymi warunkami** (np. *„idziemy dalej, po dopisaniu klucza idempotentności na endpoincie płatności”* — bez konieczności drugiego spotkania), lub (c) **Wymaga przeprojektowania** konkretnego fragmentu, z pomocą osoby, która zgłosiła problem.

Rola prowadzącego to pilnowanie czasu i tego, żeby głos zabrali także ci, którzy zwykle milczą. Warunki z punktu (b) zapisz w RFC z nazwiskiem i terminem, inaczej znikną po spotkaniu. Odpowiedzialność za projekt zostaje przy autorze i jego zespole.

## 2. Ośmiopunktowa Checklista Przeglądu Architektury (do codziennego użytku)

Lista do przejrzenia przy czytaniu RFC. Nie każdy punkt dotyczy każdej zmiany; „nie dotyczy, bo…” to też dobra odpowiedź:

| # | Obszar kontrolny | Konkretne pytania na przeglądzie |
|---|---|---|
| **1** | **Skala i NFR** | Czy policzono szczytowe RPS (nie tylko średnie), rozmiar danych za 2 lata, `p99`, `RPO` i `RTO`? |
| **2** | **Własność danych** | Co jest jedynym *Source of Truth*? Czy żaden inny serwis nie sięga bezpośrednio do prywatnych tabel tego modułu? Czy nowe FK i zapytania mają indeksy? |
| **3** | **Awarie i Degradacja** | Gdzie są SPOF-y? Co się stanie, gdy padnie każda z zależności (DB, Redis, broker, zewnętrzne API)? Czy mamy timeouty, limitowane kolejki, jitter i *graceful degradation*? |
| **4** | **Spójność i Idempotentność** | Czy nie ma ukrytego *Dual Write* (baza + broker bez Outboxa)? Czy ponowienie żądania / wiadomości *at-least-once* nie zduplikuje opłaty lub powiadomienia? |
| **5** | **Bezpieczeństwo** | Jakie granice zaufania przecina ruch? Kto sprawdza autoryzację do konkretnego zasobu (anty-BOLA / RLS)? Gdzie leżą sekrety i czy w logach nie wycieka PII? |
| **6** | **Wdrożenie i Migracja** | Czy migracja SQL jest *zero-downtime* (`CONCURRENTLY`, `NOT VALID`, *Expand & Contract*)? Jak w 2 minuty wycofamy zmianę (rollback / feature flag), jeśli coś pójdzie źle? |
| **7** | **Day-2 & Observability** | Jakie 2–3 metryki powiedzą nam, że ta funkcja działa zdrowo, a jaki alert obudzi dyżurnego, gdy przestanie działać? |
| **8** | **TCO i Prostota** | Czy nie wprowadzamy nowego silnika bazy / brokera tam, gdzie wystarczy obecny PostgreSQL i Go? Czy zespół potrafi to utrzymać? |

Skróty z tabeli: **FK** to klucz obcy, `CONCURRENTLY` i `NOT VALID` to warianty poleceń migracji PostgreSQL, które nie wstrzymują zapisów na długo, a **rollback** to powrót do poprzedniej wersji. **Source of Truth** to jedyne miejsce, którego dane uznaje się za obowiązujące. **Jitter** to losowe rozsunięcie ponowień w czasie, żeby klienci nie uderzyli naraz, a ***graceful degradation*** to działanie w okrojonej postaci zamiast całkowitej awarii, np. rozkład planowy, gdy nie ma prognoz. Po incydencie, którego lista nie wyłapała, dopisz pytanie, a te, które nigdy niczego nie znajdują, usuń.

## 3. Technika *Pre-Mortem* — jak ominąć efekt grupowego optymizmu

Gdy zespół pracował nad projektem przez tydzień, trudno powiedzieć na głos, że coś może nie zadziałać. Pomaga w tym **Pre-Mortem** (Gary Klein), które zajmuje ok. **15 minut**:

> Mówisz na początku przeglądu: *„Przenieśmy się w czasie o 6 miesięcy do przodu. Jest wtorek, 8:15 rano. Nasz nowy system właśnie zaliczył **największą, spektakularną awarię roku** — trafił na strony lokalnych portali. Weźcie po kartce i przez 4 minuty w ciszy wypiszcie 3 najbardziej prawdopodobne przyczyny, które do tego doprowadziły.”*

Ponieważ awaria w tym ćwiczeniu „już się wydarzyła”, szukanie przyczyn jest zadaniem, a nie krytyką — łatwiej wtedy wymienić słabe punkty (*„brak limitu rozmiaru wgrywanego pliku GTFS”, „wszystkie 3 000 autobusów łączą się bez jittera po restarcie”, „brak indeksu na nowym FK”*). Lista będzie dłuższa, niż da się obsłużyć. Wybierz kilka najbardziej prawdopodobnych i kosztownych, a pozostałe zapisz jako przyjęte ryzyko.

## Ćwiczenia

W obu zadaniach opisz konkretny moment, w którym coś idzie źle.

1. **Przeformułowanie uwagi na przeglądzie:** członek twojego zespołu proponuje w RFC zapisywanie zmiany w PostgreSQL, a linijkę niżej w kodzie Go bezpośrednie wysyłanie wiadomości na NATS (`nc.Publish(...)`). Napisz 2-zdaniowy komentarz do RFC, który wskaże autorowi problem i możliwe rozwiązanie.
2. **Szybkie *Pre-Mortem*:** zespół wdraża automatyczne odświeżanie widoku zmaterializowanego w PostgreSQL co 1 minutę zwykłym poleceniem `REFRESH MATERIALIZED VIEW mv_odjazdy;` (bez słowa `CONCURRENTLY`). Jaki scenariusz awarii zapiszesz na kartce?

<details><summary>Rozwiązania referencyjne</summary>

1. *„Zastanówmy się nad sytuacją awaryjną między linią `tx.Commit()` a `nc.Publish()`: jeśli w tym momencie proces zostanie zabity lub zerwie się połączenie z NATS, zmiana zostanie trwale w bazie, ale tablice przystankowe nie dostaną zdarzenia (Dual Write). Jak oceniasz zapisanie tego zdarzenia w tej samej transakcji do naszej tabeli `sip.outbox`, z której worker wyśle je na NATS, w razie potrzeby ponownie?”*

   Komentarz działa, bo wskazuje dokładne miejsce i skutek dla pasażera, a propozycję zostawia otwartą. Autor powinien jeszcze usłyszeć, że odbiorcy muszą znosić duplikaty, bo worker może wysłać zdarzenie dwukrotnie.

2. *„Gdy po pół roku tabela urośnie do 15 mln wierszy, wykonanie `REFRESH` zacznie trwać 12 sekund co każdą minutę — ponieważ brakuje flagi `CONCURRENTLY`, widok przez 12 sekund w każdej minucie trzyma blokadę `ACCESS EXCLUSIVE`, zawieszając wszystkie odczyty API pasażerów i zajmując pulę połączeń `pgxpool`.”* (Naprawa: `UNIQUE INDEX` + `REFRESH MATERIALIZED VIEW CONCURRENTLY`. Nie blokuje odczytów, ale nadal liczy cały wynik i trwa zwykle dłużej, więc przy odświeżaniu co minutę lepsza może być tabela aktualizowana przyrostowo).

   Dobry wpis z *Pre-Mortem* ma wyzwalacz, skutek i sposób wykrycia. Tu można od razu dodać alert na czas trwania odświeżania, zanim zbliży się do minuty.

</details>

## Ściągawka

| Praktyka | Jak ją stosować |
|---|---|
| **Asynchroniczne RFC przed spotkaniem** | Komentarze do detali w PR; spotkanie tylko na 2–3 główne decyzje *trade-off* |
| **Pytania o scenariusze zamiast ocen** | *„Co się stanie z X, gdy Y spowolni do 5 sekund?”* zamiast *„To jest źle zaprojektowane”* |
| **8-punktowa Checklista** | Skala · Dane · Awarie · Spójność · Security · Migracja/Rollback · Observability · TCO |
| **Ćwiczenie Pre-Mortem (15 min)** | *„Za pół roku wydarzyła się wielka awaria — co ją wywołało?”* |

## Podsumowanie

1. Dobry przegląd architektury wykrywa problemy przed wdrożeniem i pozwala zespołowi uczyć się na cudzych projektach.
2. Sprawdzaj RFC według stałej listy. Łatwo zapomnieć zwłaszcza o tym, jak wygląda zachowanie podczas częściowej awarii, migracja bez przestoju, szybki rollback i koszt utrzymania *Day-2*.
3. Używaj techniki *Pre-Mortem* przed ważnymi wdrożeniami — ułatwia nazwanie wątpliwości i zamianę ich w zadania.

<!-- nawigacja -->

---

**Poprzedni moduł:** [11. ADR i dokumenty RFC](11-adr-rfc.md) · **Następny moduł:** [13. Architekt między zarządem a zespołem (*Architect Elevator*)](13-team-lead-do-architekta.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
