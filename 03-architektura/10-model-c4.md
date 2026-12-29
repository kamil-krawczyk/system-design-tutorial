---
id: "10"
title: "Wizualizacja architektury: model C4"
difficulty: "intermediate"
section: "03-architektura"
prerequisites:
  - "03-architektura/09-bff-vertical-slices.md"
---

# 10. Wizualizacja architektury: model C4

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [9. Frontend, backend, BFF i *vertical slices*](09-bff-vertical-slices.md)
- **Cele nauki:**
  1. Rysować diagramy dopasowane do odbiorcy według modelu **C4 (Simon Brown)**: **Context (C1) → Containers (C2) → Components (C3) → Code (C4)**.
  2. Unikać diagramów mieszających na jednym obrazku użytkowników biznesowych, klaster bazy danych i nazwę prywatnego interfejsu w Go.
  3. Utrzymywać diagramy jako tekst w repozytorium Git (**Diagram as Code** w Mermaid) obok kodu.

---

Diagram ma pomóc komuś zrozumieć system. Nie pomaga, gdy jest na nim wszystko naraz: obok ikonki „Prezes Zarządu” stoi chmurka „Internet”, strzałka bez opisu leci do „PostgreSQL `wariant_przystanki`”, a obok wisi prostokąt `etaCalculatorStruct`. Taki rysunek jest zbyt szczegółowy dla biznesu i zbyt nieprecyzyjny dla zespołu technicznego.

**Model C4** działa jak **mapa z przybliżaniem**: najpierw pokazujesz mapę kraju (**C1**), potem przybliżasz miasto (**C2**), potem jedną dzielnicę (**C3**), a na poziom pojedynczej ulicy (**C4**) schodzisz tylko wtedy, gdy jest skomplikowana.

C4 nie jest notacją w rodzaju UML: nie narzuca kształtów ani kolorów. Mówi tylko, jakie są poziomy szczegółowości i że na jednym rysunku trzymasz się jednego z nich. Zanim zaczniesz rysować, ustal, kto będzie czytał i na jakie pytanie ma dostać odpowiedź.

W tym module rysujemy ten sam system na kolejnych poziomach i przy każdym mówimy, dla kogo jest i co świadomie pomija. Potem jest pięć zasad, które odróżniają diagram czytelny bez autora od takiego, który trzeba opowiadać. Na koniec zostaje pytanie, które rysunki w ogóle warto utrzymywać, bo każdy nieaktualny wprowadza w błąd kogoś, kto mu zaufał.

## 1. Cztery poziomy zoomu w modelu C4 (na przykładzie SIP)

### Poziom C1: System Context (Kontekst Systemu — dla biznesu, PM-a i zespołu!)
Pokazuje **twój system jako jedno czarne pudełko** pośrodku, a wokół niego wyłącznie **ludzi (aktorów)** oraz **zewnętrzne systemy innych firm/działów**, z którymi się wymienia danymi. Bez nazw baz danych, Go i Redisa.

```mermaid
flowchart TB
    PASS["Osoba: Pasażer<br/>(sprawdza odjazdy i kupuje bilety)"]
    DISP["Osoba: Dyspozytor Ruchu<br/>(zarządza rozkładami i objazdami)"]
    SIP["System: Platforma SIP<br/>(rozkłady jazdy, predykcja ETA,<br/>komunikaty i sprzedaż biletów)"]
    VEH["System zewnętrzny:<br/>Modemy GPS w pojazdach (3000 szt.)"]
    PAY["System zewnętrzny:<br/>Operator Płatności (BLIK / Karty)"]

    PASS -- "Sprawdza odjazdy i kupuje bilet [HTTPS]" --> SIP
    DISP -- "Publikuje rozkłady i alerty [HTTPS]" --> SIP
    VEH -- "Wysyła telemetrię GPS co 5 s [mTLS]" --> SIP
    SIP -- "Zleca płatności i odbiera webhooki [HTTPS]" --> PAY
```

### Poziom C2: Container Diagram (Kontenery uruchomieniowe — najważniejszy diagram inżynierski!)
*Uwaga:* słowo „Container” w C4 nie oznacza wyłącznie kontenera Podmana/Dockera — oznacza **każdą osobno wdrażaną jednostkę uruchomieniową lub magazyn danych** (aplikacja SPA w przeglądarce, proces serwera Go, baza PostgreSQL, Redis, broker NATS, bucket MinIO). Każde pudełko ma **nazwę + technologię + 1 zdanie odpowiedzialności**, a każda strzałka ma **kierunek, czasownik i protokół**.

```mermaid
flowchart LR
    SPA["Angular SPA<br/>[TypeScript, przeglądarka]<br/>Panel dyspozytora i mapa live"]
    CADDY["Reverse Proxy<br/>[Caddy 2]<br/>Terminacja TLS 1.3, routing, HTTP/3"]
    API["SIP Core & BFF<br/>[Go 1.27]<br/>Rozkłady, komunikaty, SSE dla klientów"]
    ING["GPS Ingest & ETA<br/>[Go 1.27]<br/>Odbiór telemetrii i wyliczanie opóźnień"]
    PG[("Baza Transakcyjna<br/>[PostgreSQL 17 + PostGIS]<br/>Rozkłady, przystanki, wersje, outbox")]
    RED[("Stan Live & Cache<br/>[Redis 7]<br/>Bieżące pozycje pojazdów i Pub/Sub")]

    SPA -- "JSON/HTTPS + strumień SSE" --> CADDY
    CADDY -- "HTTP :8080" --> API
    ING -- "Aktualizuje ETA i publikuje zmiany [TCP]" --> RED
    ING -- "Czyta geometrię tras [pgx/TCP]" --> PG
    API -- "Zapis/odczyt rozkładów [pgx/TCP]" --> PG
    API -- "Subskrybuje i czyta żywe odjazdy [TCP]" --> RED
```

**Terminacja TLS** znaczy, że to proxy odszyfrowuje połączenie od klienta. **PostGIS** to rozszerzenie PostgreSQL do danych geograficznych, a **webhook** to żądanie HTTP, które zewnętrzny system sam wysyła do ciebie, gdy coś się wydarzy. **Redis** to baza trzymająca dane w pamięci, a jego **Pub/Sub** rozsyła wiadomość do wszystkich, którzy w danej chwili nasłuchują. Diagram C2 jest też dobrym punktem wyjścia do szukania SPOF (moduł 1) i granic zaufania (moduł 2).

### Poziom C3 (Components) oraz C4 (Code) — używaj oszczędnie!
- **C3 (Komponenty wewnątrz jednego kontenera C2):** rysujesz tylko dla dużego serwisu (np. mapa pakietów `internal/schedules`, `internal/boards`, `internal/ticketing` wewnątrz naszego Modularnego Monolitu `SIP Core`, żeby pokazać dozwolone kierunki wywołań).
- **C4 (Klasy / struktury kodu):** rzadko warto rysować go ręcznie, bo diagram klas szybko przestaje zgadzać się z kodem. Wystarczą kod i `go doc`.

## 2. Pięć zasad higieny każdego dobrego diagramu architektonicznego

1. **Żadnych „niemych strzałek”:** strzałka bez opisu *co płynie i po jakim protokole* (np. `A ---> B`) niewiele mówi. Pisz: `Wysyła zdarzenie RozkladOpublikowany [NATS]` i wybierz jedną konwencję kierunku: strzałka od tego, kto inicjuje wywołanie, albo zgodnie z przepływem danych. Przy odczycie to dwa przeciwne kierunki, więc zapisz w legendzie, którą stosujesz.
2. **Każdy diagram ma tytuł, poziom (C1/C2/C3) i krótką legendę**, jeśli używasz kolorów lub linii przerywanych (np. linia ciągła = synchroniczne RPC, linia przerywana = komunikacja asynchroniczna).
3. **Dodaj osobny diagram sekwencji (`sequenceDiagram`) dla 2–3 najważniejszych scenariuszy dynamicznych** (np. zakup biletu, failover aktualizacji) — C2 pokazuje elementy, a diagram sekwencji kolejność kroków.
4. **Maksymalnie 8–15 pudełek na jednym diagramie:** jeśli C2 ma 45 mikroserwisów i linie się przecinają, pogrupuj je w domeny i narysuj C2 per domena.
5. **Diagram as Code w Git:** trzymaj diagramy Mermaid w plikach `docs/architecture/*.md` w tym samym repozytorium co kod — wtedy zmianę architektury i diagramu widać w jednym pull requeście. Nic jednak nie wymusi tej zgodności, więc dodaj pytanie o diagram do szablonu PR.

Diagram, który opisuje stan sprzed roku, szkodzi bardziej niż jego brak, bo czytelnik mu ufa. Utrzymuj więc mało diagramów, za to aktualnych, a rysunki robione na potrzeby jednej dyskusji traktuj jako jednorazowe.

## Ćwiczenia

W obu zadaniach zacznij od pytania, kto będzie czytał rysunek.

1. **Wykrywanie błędów mieszania poziomów C4:** na spotkanie z dyrektorem biznesowym ktoś przyniósł jeden diagram, na którym są: `Pasażer`, `Caddy`, `PostgreSQL`, `pakiet Go internal/eta/kalman_filter.go`, `Bramka Przelewy24` oraz `tabela sql wariant_przystanki`. Na jakie poziomy C4 należą poszczególne elementy i co zostawisz na diagramie C1 dla dyrektora?
2. **Naprawa niemych strzałek:** zamień niejasne połączenie `[Serwis Biletów] <---> [Serwis Płatności]` na precyzyjny opis C2 (kto kogo woła, jakim protokołem, co leci w drugą stronę).

<details><summary>Rozwiązania referencyjne</summary>

1. - Na **C1 (dla dyrektora i interesariuszy)** zostają wyłącznie: `Pasażer`, całe pudełko `System SIP` oraz zewnętrzna `Bramka Przelewy24`.
   - `Caddy` i `PostgreSQL` (jako cała baza) należą na poziom **C2 (Containers)**.
   - Pakiet `internal/eta` należy na poziom **C3 (Components)**, a pojedynczy plik `kalman_filter.go` i pojedyncza tabela SQL to poziom **C4 (Code / Schema)**.

   Dla dyrektora dopisz przy strzałkach język biznesu („kupuje bilet”, „przyjmuje płatność”) i pomiń protokoły. Poziom szczegółu dotyczy także słów.

2. Unikaj dwustronnych strzałek `<--->`, bo ukrywają, kto od kogo zależy sieciowo. Rozbij na dwie interakcje:
   - `Serwis Biletów -- "Inicjuje transakcję płatności [HTTPS POST + Idempotency-Key]" --> Serwis Płatności`
   - `Serwis Płatności -. "Potwierdza status wpłaty [Webhook HTTPS POST + podpis HMAC]" .-> Serwis Biletów`

   `Idempotency-Key` to identyfikator operacji w nagłówku, dzięki któremu ponowione żądanie nie utworzy drugiej płatności.

   Warto dopisać też, co się dzieje, gdy webhook nie dotrze, np. serwis biletów sam odpytuje o status. To już zachowanie w czasie, więc najlepiej pokazać je na diagramie sekwencji.

</details>

## Ściągawka

| Poziom C4 | Odbiorcy | Co jest pudełkiem? | Czy rysować zawsze? |
|---|---|---|---|
| **C1 — System Context** | Biznes, PM, wszyscy inżynierowie | Ludzie + cały nasz system + zewnętrzne systemy firm trzecich | **Tak** (1 strona w `README` projektu) |
| **C2 — Containers** | Architekci, backend, frontend, DevOps | Aplikacje SPA/Mobile, procesy Go, bazy danych, brokery, proxy | **Tak** (główna mapa techniczna i podstawa STRIDE) |
| **C3 — Components** | Zespół rozwijający dany serwis | Główne moduły / pakiety `internal/*` wewnątrz jednego procesu | Tylko dla złożonych serwisów / Modularnego Monolitu |
| **C4 — Code / ERD** | Programiści w zadaniu | Tabele ERD wybranych poddomen (nie ręczne diagramy klas) | Tylko ERD ważniejszych tabel |

## Podsumowanie

1. Dopasowuj poziom szczegółowości diagramu do odbiorcy: **C1** dla wspólnego zrozumienia z biznesem, **C2** (+ diagramy sekwencji) do codziennej pracy zespołu.
2. Nie mieszaj na jednym rysunku procesów serwerowych z pojedynczymi funkcjami Go i nie zostawiaj nieopisanych strzałek bez protokołu i czasownika.
3. Utrzymuj diagramy w formacie Mermaid bezpośrednio w repozytorium Git, żeby zmieniały się razem z kodem.

<!-- nawigacja -->

---

**Poprzedni moduł:** [9. Frontend, backend, BFF i *vertical slices*](09-bff-vertical-slices.md) · **Następny moduł:** [11. ADR i dokumenty RFC](11-adr-rfc.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
