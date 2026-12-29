---
id: "9"
title: "Frontend, backend, BFF i vertical slices"
difficulty: "intermediate"
section: "03-architektura"
prerequisites:
  - "03-architektura/08-multi-tenancy-acl.md"
---

# 9. Frontend, backend, BFF i *vertical slices*

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [8. Multi-tenancy, integracje i Anti-Corruption Layer](08-multi-tenancy-acl.md)
- **Cele nauki:**
  1. Projektować współpracę między frontendem (**Angular SPA**) a backendem (**Go**): *Contract-First* (`OpenAPI 3.1`), sesje oparte na bezpiecznych ciasteczkach `HttpOnly` i strumienie SSE.
  2. Rozumieć, kiedy wzorzec **BFF (*Backend For Frontend*)** upraszcza i przyspiesza klientów (Web vs Mobile vs fizyczna tablica LED).
  3. Organizować pracę zespołu w **pionowe przekroje wartości (*Vertical Slices*)** zamiast warstw, w których frontend czeka na backend.

---

Ten moduł dotyczy dwóch problemów na styku frontendu i backendu: (1) jedno „uniwersalne” API, które ma obsłużyć jednocześnie bogaty pulpit dyspozytora w Angularze, aplikację mobilną w słabym zasięgu 3G oraz mały mikrokontroler tablicy LED na przystanku, oraz (2) organizowanie sprintów poziomo („w tym sprincie robimy tylko tabele SQL, za miesiąc endpointy Go, za dwa miesiące ekran Angulara”).

Oba biorą się stąd, że coś projektuje się z dala od miejsca użycia: API bez patrzenia na ekran, który je wywoła, a tabele miesiące przed pierwszym użytkownikiem. **SPA** to aplikacja przeglądarkowa, która po załadowaniu sama pobiera dane z API. **SSE** (*Server-Sent Events*) to długo otwarta odpowiedź HTTP, w której serwer przesyła kolejne komunikaty.

Skutki widać późno i są kosztowne. Telefon składa jeden ekran z siedmiu wywołań, tablica dostaje kilobajty danych, z których używa czterech linijek, a po trzech miesiącach prac warstwami okazuje się, że model z bazy nie pasuje do tego, jak pracuje dyspozytor. Moduł pokazuje warstwę API dopasowaną do klienta, umowę, która pozwala frontendowi i backendowi pracować równolegle, oraz sposób cięcia zadań tak, żeby po kilku dniach było co pokazać.

## 1. Wzorzec BFF (*Backend For Frontend*) — dopasowany brzeg dla każdego klienta

Trzej klienci tego samego systemu SIP mają różne potrzeby:
- **Panel Dyspozytora (Angular na dużym monitorze w sieci LAN):** potrzebuje gęstych tabel, filtrów, edycji wariantów, szczegółów brygad i strumienia SSE z alarmami całej floty.
- **Aplikacja Mobilna Pasażera:** działa na baterii i niestabilnym LTE — potrzebuje **jednego** skompresowanego wywołania `GET /mobile/v1/home?lat=...&lon=...`, które od razu zwróci 3 najbliższe przystanki, ich odjazdy i aktywne bilety pasażera (zamiast 7 osobnych round-tripów REST).
- **Sterownik Tablicy LED na przystanku:** ma 256 KB pamięci, uwierzytelnia się certyfikatem urządzenia mTLS i oczekuje krótkiej ramki binarnej/tekstowej z 4 wierszami wyświetlacza.

```mermaid
flowchart LR
    WEB["Panel Dyspozytora (Angular)"] --> BFF_WEB["BFF / API Web (Go)<br/>(sesja HttpOnly, bogate DTO, SSE)"]
    MOB["Aplikacja Pasażera (Mobile)"] --> BFF_MOB["BFF Mobile (Go)<br/>(agregacja 1-call, agresywny ETag)"]
    LED["Tablice Przystankowe LED"] --> BFF_IOT["Gateway Tablic (Go)<br/>(mTLS, lekki protokół binarny)"]

    BFF_WEB & BFF_MOB & BFF_IOT --> CORE["Wewnętrzne moduły / serwisy domenowe<br/>(Rozkłady, ETA, Komunikaty, Bilety)"]
```

BFF to osobna warstwa API dla jednego rodzaju klienta. W Modularnym Monolicie nie musi być osobnym serwerem — mogą to być trzy pakiety routerów HTTP `internal/api/adminweb`, `internal/api/passenger`, `internal/api/ledboard`, z których każdy składa i formatuje odpowiedź z tych samych serwisów domenowych. Koszt to powtórzone endpointy i ryzyko, że reguły biznesowe zaczną trafiać do BFF, każda w nieco innej wersji. BFF powinien tylko składać i formatować dane. Jeśli masz jednego klienta, nie potrzebujesz go wcale.

**DTO** (*Data Transfer Object*) to struktura opisująca tylko to, co idzie przez sieć. **`ETag`** to znacznik wersji odpowiedzi: klient odsyła go przy następnym pytaniu i dostaje `304 Not Modified` bez treści, jeśli nic się nie zmieniło.

## 2. Współpraca Angular ↔ Go: *Contract-First* i bezpieczeństwo w przeglądarce

Trzy praktyki na styku Angular + Go:
1. **Contract-First (`openapi.yaml` jako umowa ustalona na początku zadania):**
   Zanim powstanie SQL i komponent Angulara, osoby od obu części uzgadniają kształt endpointu w pliku `openapi.yaml`. Z tego samego pliku generator tworzy interfejsy TypeScript dla Angulara oraz szkielet typów Go (`oapi-codegen`; dla OpenAPI 3.1 potrzebna wersja `2.8` lub nowsza). Obie strony pracują równolegle bez niespodzianek przy integracji („myślałem, że pole nazywa się `stopId`, a przyszło `przystanek_id`”).
2. **Jedna domena za Reverse Proxy (koniec z problemami CORS i tokenami w `localStorage`):**
   Gdy Caddy (serwer HTTP i *reverse proxy*) serwuje zbudowaną aplikację Angulara spod `https://sip.miasto.pl/` oraz kieruje `/api/*` do Go pod tą samą domeną, nie musisz konfigurować CORS, a sesję logowania przechowujesz w ciasteczku **`HttpOnly; Secure; SameSite=Lax`**. Złośliwy skrypt nie odczyta takiego ciasteczka i nie wyniesie sesji poza przeglądarkę. Nadal może jednak wysyłać żądania w imieniu zalogowanej osoby, dopóki karta jest otwarta, więc przed samym XSS trzeba się bronić osobno (np. CSP). Ciasteczka wymagają też ochrony przed CSRF, np. sprawdzania `Sec-Fetch-Site`.
3. **Nie zwracaj encji bazy danych bezpośrednio w JSON-ie.** Mapuj wynik na DTO z kontraktu — wtedy nowa wewnętrzna kolumna nie pojawi się przypadkiem w odpowiedzi API.

**Origin** to schemat, host i port adresu. **CORS** to reguły, według których przeglądarka pozwala skryptowi z jednego originu czytać odpowiedzi z innego. **XSS** to wstrzyknięcie cudzego skryptu do twojej strony, a **CSRF** to nakłonienie przeglądarki zalogowanej osoby do wysłania żądania z obcej witryny. **CSP** to nagłówek ograniczający, skąd strona może ładować i wykonywać skrypty. Przed CSRF chroni częściowo samo `SameSite=Lax`, bo przeglądarka nie dołącza takiego ciasteczka do żądań `POST` wysyłanych z obcych witryn. `Sec-Fetch-Site` to nagłówek ustawiany przez samą przeglądarkę, z którego serwer dowiaduje się, czy żądanie pochodzi z jego własnej strony.

## 3. *Vertical Slices* — jak ciąć zadania jako Team Lead i Architekt

Zamiast oddawać po kolei całe warstwy, dziel pracę na **cienkie pionowe przekroje (*Vertical Slices*)**. Każdy obejmuje bazę, API i ekran, więc da się go pokazać i sprawdzić:

- **Zły podział (poziomy):** *Sprint 1: wszystkie 25 tabel w bazie → Sprint 2: wszystkie repozytoria Go → Sprint 3: całe API → Sprint 4: ekran w Angularze (i wtedy odkrywamy, że model ze Sprintu 1 nie pasuje do pracy dyspozytora)*.
- **Dobry podział (*Vertical Slice*):**
  - *Plaster 1 (3 dni):* dyspozytor widzi w Angularze listę linii z prawdziwego PostgreSQL przechodzącą przez Go, Caddy i pipeline CI na staging. (Cała ścieżka jest od razu sprawdzona — *Walking Skeleton*).
  - *Plaster 2 (4 dni):* publikacja prostego komunikatu tekstowego dla jednej linii + wyświetlenie go pasażerowi.
  - *Plaster 3 (3 dni):* dodanie daty wygaśnięcia i wyszukiwania po fragmencie tekstu (rozszerzenie PostgreSQL `pg_trgm`).

***Walking Skeleton*** to najcieńsza możliwa wersja całego systemu, która działa od ekranu do bazy i da się ją wdrożyć. Dobry plaster można pokazać użytkownikowi i usłyszeć opinię. Jeśli nie mieści się w kilku dniach, tnij po zakresie zachowania (jedna linia zamiast wszystkich, bez filtrów), a nie po warstwach. Świadomie odłożone rzeczy zapisz, żeby uproszczenie nie zostało na zawsze.

## Ćwiczenia

W obu zadaniach policz, na co czeka użytkownik i na kogo czeka zespół.

1. **Rozpoznanie potrzeby BFF:** aplikacja mobilna przy otwarciu ekranu głównego wykonuje kolejno: `GET /me`, `GET /nearby-stops`, potem dla każdego z 3 przystanków `GET /stops/{id}/departures`, a na końcu `GET /alerts` — łącznie **6 zapytań po sieci komórkowej**, co w metrze trwa `2,8 sekundy`. Jak rozwiążesz to wzorcem BFF bez zmian w modułach domenowych?
2. **Pułapka współdzielonego BFF:** dlaczego zespół rozwijający aplikację Angulara powinien być współwłaścicielem warstwy swojego `BFF Web` (lub pisać z nią kontrakty), zamiast czekać miesiąc w kolejce u zewnętrznego „zespołu centralnej bramki API”?

<details><summary>Rozwiązania referencyjne</summary>

1. W pakiecie/serwisie `BFF Mobile` tworzysz endpoint `GET /mobile/v1/home?lat=...&lon=...`. Klient mobilny wykonuje **1 skok po wolnej sieci LTE**, natomiast `BFF Mobile` w Go wywołuje wewnętrzne moduły równolegle (najpierw przystanki, potem odjazdy i komunikaty przez `errgroup.WithContext`, który uruchamia kilka goroutine i czeka na wszystkie) i zwraca tylko pola potrzebne na ekranie. `errgroup` anuluje wszystko po pierwszym błędzie, więc brak komunikatów zablokowałby też odjazdy. Dla danych pomocniczych zapisz błąd i zwróć odpowiedź bez nich.

   Odpowiedź powinna wtedy mówić, że czegoś brakuje, np. polem `alerts_unavailable`. Pusta lista oznaczałaby „brak utrudnień”, a to inna informacja.

2. Istotą wzorca BFF (Sam Newman) jest dopasowanie modelu odpowiedzi do konkretnego interfejsu użytkownika i jego tempa zmian. Gdy jedna „centralna bramka” obsługuje 5 zespołów frontowych i mobilnych, staje się organizacyjnym wąskim gardłem — własny moduł BFF per kanał kliencki pozwala zespołowi dostarczać *Vertical Slices* bez czekania.

   Sprawy wspólne dla wszystkich kanałów, takie jak TLS czy limity żądań, mogą zostać we wspólnej bramce. Problem zaczyna się, gdy trafia tam kształt odpowiedzi pod konkretny ekran.

</details>

## Ściągawka

| Praktyka | Co daje |
|---|---|
| **BFF (*Backend For Frontend*)** | Osobny kontrakt per typ klienta (Web, Mobile, IoT) bez zmian w domenie |
| **Contract-First (`OpenAPI 3.1`)** | Równoległa praca Angular + Go i automatycznie generowane typy po obu stronach |
| **Same-Origin za Reverse Proxy + `HttpOnly`** | Brak problemów CORS i ochrona tokenów sesyjnych przed odczytem przez JavaScript (XSS) |
| **Walking Skeleton + Vertical Slices** | Wczesna weryfikacja całej architektury i dostarczanie działających funkcji co kilka dni |

## Podsumowanie

1. Nie zmuszaj bardzo różnych klientów (pulpit WWW, telefon na słabym LTE, tablica sprzętowa LED) do korzystania z tych samych surowych endpointów — oddziel domenę od cienkich adapterów **BFF**.
2. Uzgadniaj kontrakt `OpenAPI` na starcie zadania i oddzielaj wewnętrzne struktury SQL od publicznych struktur DTO.
3. Prowadź projekt pionowymi przekrojami (*Walking Skeleton* → kolejne *Vertical Slices*), aby błędy integracyjne i architektoniczne wychodziły na początku, a nie tuż przed premierą.

<!-- nawigacja -->

---

**Poprzedni moduł:** [8. Multi-tenancy, integracje i Anti-Corruption Layer](08-multi-tenancy-acl.md) · **Następny moduł:** [10. Wizualizacja architektury: model C4](10-model-c4.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
