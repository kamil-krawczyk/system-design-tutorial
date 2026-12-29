---
id: "8"
title: "Multi-tenancy, integracje i Anti-Corruption Layer"
difficulty: "advanced"
section: "03-architektura"
prerequisites:
  - "03-architektura/07-ewolucyjna-architektura.md"
---

# 8. Multi-tenancy, integracje i Anti-Corruption Layer

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [7. Ewolucyjna architektura i dług techniczny](07-ewolucyjna-architektura.md)
- **Cele nauki:**
  1. Dobierać model **wielodostępności (*Multi-tenancy*)** dla systemu obsługującego wiele miast / operatorów (*Pool*, *Bridge / Schema-per-tenant*, *Silo*).
  2. Chronić model własnej domeny przed modelami systemów zewnętrznych (SOAP/XML, starymi bazami miejskimi) za pomocą wzorca **Anti-Corruption Layer (ACL)**.
  3. Projektować systemy zdolne działać zarówno w modelu SaaS, jak i **on-prem** w serwerowni klienta publicznego.

---

System B2B rzadko ma jednego klienta. Ta sama platforma SIP może obsługiwać 20 mniejszych miast we wspólnej chmurze/serwerowni, a jednocześnie największe miasto wojewódzkie wymaga w przetargu publicznym wdrożenia **on-prem** na własnych serwerach w ratuszu oraz integracji z 15-letnim systemem sterowania sygnalizacją świetlną po XML/SOAP.

**Tenant** to jeden klient platformy (tu: miasto), którego dane i użytkownicy mają być oddzieleni od pozostałych. **Multi-tenancy** to obsługa wielu takich klientów jedną instalacją. **SaaS** znaczy, że to ty utrzymujesz system i udostępniasz go jako usługę, a **on-prem**, że działa na sprzęcie klienta.

Obie sytuacje grożą tym samym: rozgałęzieniem kodu. Osobna wersja dla jednego miasta, warunek `if klient == "X"` w regułach biznesowych i pole z cudzego systemu przepisane do własnego modelu wyglądają jak drobne ustępstwa, a po roku każda zmiana wymaga sprawdzenia wszystkich wariantów. Moduł pokazuje, jak rozdzielić klientów w danych i wdrożeniu przy jednym kodzie, a potem jak zatrzymać obce pojęcia na granicy systemu.

## 1. Trzy modele Multi-Tenancy: *Pool* vs *Bridge* vs *Silo*

| Model izolacji | Jak wygląda w PostgreSQL | Koszt utrzymania i migracji | Izolacja hałaśliwego sąsiada (*Noisy Neighbor*) i danych | Kiedy wybrać |
|---|---|---|---|---|
| **1. Pool (Wspólne tabele + `tenant_id` + RLS)** | Jedna baza, jeden schemat, kolumna `miasto_id` + **Row-Level Security** | **Najniższy** (1 migracja schematu dla 100 klientów, wspólna pula połączeń) | Najsłabsza fizycznie (wymaga RLS + limitów żądań per tenant; backup wspólny) | Dziesiątki/setki małych i średnich miast / przewoźników |
| **2. Bridge (Osobny schemat SQL per tenant)** | Jedna instancja PG, schematy `waw.*`, `krk.*`, `gda.*` | **Średni/wysoki** (każdą migrację uruchamiasz w pętli `N` razy; tysiące tabel obciążają katalog PG powyżej kilkuset tenantów) | Dobra logiczna separacja, łatwy `pg_dump -n krk` jednego miasta | Kilku–kilkudziesięciu średnich klientów wymagających osobnych backupów logicznych |
| **3. Silo (Osobna baza / cały stos kontenerów)** | Osobna baza lub osobny Podman/Quadlet per klient | Wyższy koszt zasobów, wymaga automatyzacji CI/CD | **Maksymalna** (własne okna serwisowe, własne klucze, pełna zgodność z przetargiem on-prem) | Duzi klienci *Enterprise / Public* oraz wdrożenia on-prem |

Wybór sprowadza się do tego, co klienci dzielą: im więcej, tym taniej, ale tym łatwiej, by błąd lub obciążenie jednego dotknęły innych. W modelu *Pool* jedno zapytanie bez filtra po `miasto_id` może ujawnić dane innego miasta, dlatego potrzebny jest **RLS**, czyli filtr narzucany przez samą bazę. Zmiana modelu w działającym systemie to migracja danych, więc kolumnę z identyfikatorem tenanta warto mieć od początku także w *Silo*. (**Quadlet** z tabeli to sposób uruchamiania kontenerów Podmana jako usług systemd).

> **W produkcji (architektura hybrydowa):** często łączy się model **Pool (z RLS)** dla standardowych mniejszych klientów z modelem **Silo** (te same obrazy kontenerów Go + PostgreSQL + Caddy wdrażane deklaratywnie) dla największych miast oraz instalacji *on-prem*. Działa to tylko wtedy, gdy kod nie zależy od usług jednej chmury (*vendor lock-in*). Rezygnujesz wtedy z części gotowych usług i sam utrzymujesz ich odpowiedniki, więc nie warto tego robić na zapas, bez klientów on-prem. Drugi koszt to wersje: instalacje u klientów aktualizują się rzadziej, a poprawki bezpieczeństwa trzeba dostarczyć do każdej.
>
> W modelu Pool z RLS uważaj na pulę połączeń. Ustawiaj identyfikator tenanta przez `SET LOCAL` w transakcji, bo zwykłe `SET` zostanie w połączeniu dla następnego żądania. Aplikacja nie może też łączyć się jako właściciel tabel ani superużytkownik, bo RLS ich domyślnie nie dotyczy.

## 2. Anti-Corruption Layer (ACL) — tarcza przed brzydkimi integracjami

Załóżmy, że SIP trzeba połączyć ze starym systemem dyspozytorskim zajezdni, w którym linia nazywa się `KOD_TR_ZLEC_04`, godziny są liczbami całkowitymi minut od `03:00` rano, a statusy to kody `-1`, `0`, `77`.

> **Pułapka (wpuszczenie obcego modelu do środka własnej domeny):** jeśli wygenerujesz struktury z zewnętrznego WSDL/JSON i zaczniesz przekazywać `ZewnetrznyRekordZlec04` bezpośrednio do swoich serwisów domenowych w Go, obcy model **rozejdzie się po całym kodzie**, a zmiana jednego pola u dostawcy będzie wymagała poprawek w dziesiątkach plików.

Rozwiązaniem z DDD jest **Anti-Corruption Layer (ACL — Warstwa Antykorupcyjna)**:

```mermaid
flowchart LR
    CORE["Twoja czysta domena Go<br/>(internal/schedules:<br/>WariantTrasy, Kurs, Interval)"] --> PORT["Własny interfejs (Port):<br/>FleetAssignmentProvider"]
    ACL["Adapter ACL<br/>(internal/integrations/legacyzajezdnia)<br/>Tłumaczy typy, kody błędów, retry, CB!"] -. "implementuje" .-> PORT
    ACL <-->|"SOAP / XML / dziwne kody"| EXT["Stary System Zajezdni"]
```

**Port** to interfejs, który opisuje, czego potrzebuje domena, jej słowami. **Adapter** to kod, który tę potrzebę realizuje za pomocą konkretnego systemu. „CB” na diagramie to **Circuit Breaker**: po serii błędów przestaje na chwilę wywoływać zepsutą zależność. **WSDL** to opis usługi SOAP, z którego da się wygenerować kod klienta.

Warstwa ACL robi trzy rzeczy:
1. **Tłumaczy pojęcia i typy:** zamienia `KOD_TR_ZLEC_04` i `77` na typy twojego *Ubiquitous Language*. Rekordów z nieznanym kodem nie pomija po cichu: odkłada je i zgłasza, bo zwykle oznaczają zmianę po drugiej stronie.
2. **Izoluje protokół i awarie:** zamyka w sobie parser XML/SOAP, Circuit Breaker, timeouty i ponowienia.
3. **Odwraca zależność (Ports & Adapters):** to adapter ACL zależy od interfejsu zdefiniowanego przez twoją domenę, nie odwrotnie — w testach podstawiasz prosty *fake*. Sam adapter testuj na odpowiedziach nagranych z prawdziwego systemu.

Jeśli zewnętrzne API ma model zbliżony do twojego, osobna warstwa tłumacząca pola jeden do jednego niewiele daje. Wystarczy wtedy cienki klient.

## Ćwiczenia

W obu zadaniach wskaż, który zasób albo który fragment kodu jest wspólny dla wszystkich.

1. **Problem *Noisy Neighbor* w modelu Pool:** w jednej wspólnej bazie i wspólnym API obsługujesz 30 miast. Urzędnik w mieście nr 12 uruchamia ciężki eksport wszystkich kursów z roku, zajmując wszystkie połączenia w puli `pgxpool` — przez co pasażerowie w pozostałych 29 miastach dostają timeouty. Jakie dwa mechanizmy ochronią pozostałych 29 klientów?
2. **Projekt wymiennego komponentu pod On-Prem vs Chmura:** w chmurze do przechowywania paczek rozkładów używasz AWS S3, ale w przetargu on-prem miasto nie zezwala na żadne połączenie z AWS. Jak zaprojektujesz kod Go i stos wdrożeniowy, żeby **nie utrzymywać dwóch osobnych gałęzi kodu (`if isAWS ... else ...`)**?

<details><summary>Rozwiązania referencyjne</summary>

1. (a) **Rate Limiting i Bulkhead** (*gródź*, czyli osobna pula zasobów, której wyczerpanie nie dotyka reszty) **per `tenant_id`:** osobny budżet żądań/sekundę oraz limit równoległych ciężkich zadań eksportowych na jedno miasto (np. maks. 1 eksport naraz na tenanta, wykonywany asynchronicznie na replice odczytowej z `statement_timeout`). (b) **Osobna pula połączeń** dla eksportów i raportów, np. 3 połączenia. Nawet gdy eksport zajmie je wszystkie, zapytania pasażerów mają własne. Uzupełnieniem jest `tenant_id` na początku indeksów, żeby zapytanie jednego miasta nie czytało danych pozostałych.

   Osobna pula nie oddziela CPU ani dysku bazy. Dlatego eksport idzie na replikę, a jeśli repliki nie ma, przynajmniej poza godzinami szczytu.

2. W kodzie Go definiujesz interfejs `ArtifactStore` (`Put`, `PresignGet`, `Head`), a w implementacji używasz **jednego** klienta protokołu S3 wskazującego konfigurowalny `S3_ENDPOINT`: w chmurze wskazuje on na AWS S3 / Cloudflare R2, a w paczce instalacyjnej on-prem (Podman/Quadlet) na lokalny kontener z magazynem zgodnym z S3, dostarczany razem z twoją aplikacją. `PresignGet` zwraca **podpisany URL**, czyli adres z podpisem i terminem ważności, pod którym klient pobiera plik wprost z magazynu. Kod aplikacji pozostaje jeden. Dwie uwagi: adres w podpisanym URL-u musi być osiągalny z przeglądarki, a nie tylko z sieci kontenerów, a zgodność z S3 bywa niepełna, więc testuj oba warianty. Przez lata typowym magazynem do takiej roli był MinIO, ale jego społecznościowa wersja nie jest już rozwijana. W nowym wdrożeniu wybierz utrzymywane rozwiązanie, np. Garage albo SeaweedFS.

   Zasada jest ogólna: różnice między środowiskami trzymaj w konfiguracji i w zestawie uruchamianych kontenerów, a nie w warunkach w kodzie.

</details>

## Ściągawka

| Problem | Rozwiązanie |
|---|---|
| Wiele małych klientów SaaS o niskim TCO | Model **Pool**: wspólny schemat + `tenant_id` + **RLS** + per-tenant rate limit |
| Duży klient lub instalacja w ratuszu (on-prem) | Model **Silo**: powtarzalny stos kontenerów OCI (Go + PG + magazyn zgodny z S3 + Caddy) |
| Integracja z trudnym systemem zewnętrznym / legacy | **Anti-Corruption Layer (ACL)** za własnym interfejsem domenowym + Circuit Breaker |
| Unikanie *Cloud Vendor Lock-in* | Otwarte protokoły (PostgreSQL, S3 API, OIDC, OpenTelemetry, kontenery OCI) |

## Podsumowanie

1. Dobieraj model *multi-tenancy* do segmentu klientów — połączenie wspólnego *Pool* (z RLS i limitami per tenant) dla mniejszych klientów oraz izolowanego *Silo* dla wdrożeń dużych/on-prem pozwala obsłużyć obie grupy jednym kodem.
2. Integracje, których model odbiega od twojego, odgradzaj warstwą **Anti-Corruption Layer**, aby obce formaty i awarie nie przenikały do twojego modelu domenowego.
3. Dzięki otwartym standardom (Go, PostgreSQL, S3 API, OIDC, OTel, Podman) można wdrożyć ten sam system w dowolnej chmurze lub lokalnej serwerowni klienta bez przepisywania kodu.

<!-- nawigacja -->

---

**Poprzedni moduł:** [7. Ewolucyjna architektura i dług techniczny](07-ewolucyjna-architektura.md) · **Następny moduł:** [9. Frontend, backend, BFF i *vertical slices*](09-bff-vertical-slices.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
