---
id: "4"
title: "Koszty, TCO, FinOps i prostota operacyjna"
difficulty: "intermediate"
section: "03-architektura"
prerequisites:
  - "03-architektura/03-observability-day2.md"
---

# 4. Koszty, TCO, FinOps i prostota operacyjna

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [3. Observability i operacyjność (*Day-2 Operations*)](03-observability-day2.md)
- **Cele nauki:**
  1. Liczyć **całkowity Koszt Posiadania (TCO — Total Cost of Ownership)**, w którym czas ludzi często kosztuje więcej niż same maszyny.
  2. Podejmować decyzje **Build vs Buy vs Open Source** (według podziału na *Core*, *Supporting* i *Generic Subdomains*).
  3. Znać pojęcie żetonów innowacji (*Innovation Tokens*) i mniej widoczne koszty (transfer wychodzący *egress*, zbędne logi, brak retencji).

---

Darmowa licencja nie znaczy, że rozwiązanie jest tanie. Klaster open source, przy którym dwie osoby spędzają połowę każdego tygodnia, kosztuje firmę cały etat rocznie. Na fakturze tego nie widać, więc przy wyborze technologii trzeba to policzyć osobno.

**TCO** to wszystko, co decyzja kosztuje przez cały okres życia rozwiązania, a **FinOps** to praktyka, w której zespoły techniczne same widzą i kształtują koszt tego, co uruchamiają. Celem nie jest najniższy rachunek, tylko świadoma wymiana pieniędzy na czas i ryzyko. Czasem droższa usługa zarządzana jest tańsza, bo nikt w zespole nie musi się nią zajmować po nocach.

Typowa rozmowa o wyborze technologii dotyczy możliwości i wydajności. Pytanie, kto będzie to aktualizował, kto wstanie w nocy i ile zajmie nauczenie nowej osoby, pada rzadko, choć to ono decyduje o większości kosztu w kolejnych latach. Moduł pokazuje, jak taki rachunek przeprowadzić w przybliżeniu, co budować samodzielnie, a co kupić, i gdzie w działającym systemie najczęściej uciekają pieniądze. Nie potrzeba do tego działu finansów, wystarczą stawki, godziny i zapisane założenia.

## 1. Prawdziwe równanie TCO i „żetony innowacji” (Dan McKinley)

Pełny koszt decyzji architektonicznej (**TCO**) składa się z trzech składowych:

$$\text{TCO} = \underbrace{\text{Infrastruktura i licencje}}_{\text{serwery, dyski, SaaS}} + \underbrace{\text{Koszt budowy i integracji}}_{\text{czas zespołu do startu}} + \underbrace{\text{Koszt utrzymania (Day-2) }\times\text{ lata}}_{\text{aktualizacje, dyżury, onboarding, przestoje!}}$$

Przykładowy rachunek (podstaw własne stawki):
- Mocniejszy serwer pod PostgreSQL (np. dokładka 64 GB RAM i szybkich dysków NVMe) to np. kilkaset złotych miesięcznie.
- Godzina pracy doświadczonej osoby z pełnymi kosztami firmy to np. `200–250 zł`. Jeśli przedwczesne rozbicie systemu na 12 mikroserwisów i 4 różne bazy danych zabiera zespołowi **15 godzin tygodniowo** na walkę z pipeline'ami, wersjami kontraktów i debugowaniem rozproszonym — firma płaci za to **ok. 150 000–200 000 zł rocznie**.

Dan McKinley w eseju **Choose Boring Technology** proponuje myśleć o tym tak: firma ma **ok. trzech żetonów innowacji (*Innovation Tokens*)** i każda nowa dla niej technologia zużywa jeden. Wydaj je tam, gdzie budujesz przewagę firmy (np. algorytm przewidywania opóźnień w korkach), a do reszty wybierz „nudne” narzędzia, które zespół zna. „Nudne” znaczy tu: takie, których sposoby psucia się są znane (**Go + PostgreSQL + Podman/systemd + Caddy**).

Taki rachunek jest przybliżony i to wystarcza, bo ma pokazać rząd wielkości. Policz dwa lub trzy warianty w tym samym horyzoncie, np. trzech lat, i zapisz założenia, żeby dało się je później sprawdzić. Uwzględnij też koszt wyjścia: ile pracy wymaga porzucenie rozwiązania.

## 2. Macierz decyzji: *Build vs Buy vs Open Source*

Budowanie wszystkiego samodzielnie (syndrom *Not Invented Here*) jest drogie, a oddanie dostawcy tego, czym firma się wyróżnia, ryzykowne. W wyborze pomaga podział z DDD na trzy rodzaje poddomen:

| Rodzaj poddomeny | Przykład w firmie tworzącej systemy SIP | Właściwa strategia |
|---|---|---|
| **Core Domain** (nasza przewaga konkurencyjna, dla której klient kupuje *nas*, a nie konkurencję) | Silnik predykcji ETA, sterowanie tablicami przystankowymi, edytor wariantów i rozkładów SIP | **BUILD (buduj wewnątrz)** — pełna kontrola nad kodem i modelem danych |
| **Supporting Domain** (potrzebna i specyficzna, ale nie daje przewagi rynkowej) | Wewnętrzny panel administracyjny ról, prosty generator raportów CSV/PDF | **Prosty BUILD na gotowych bibliotekach** lub lekki Open Source (minimum funkcji) |
| **Generic Domain** (rozwiązana już przez innych, wysoki koszt regulacji/bezpieczeństwa) | Obsługa kart płatniczych/BLIK (PCI-DSS), bramka SMS, system księgowo-kadrowy, serwer tożsamości OIDC, monitoring | **BUY (SaaS/usługa) lub gotowy standardowy Open Source** (np. Stripe/Przelewy24, Keycloak, Prometheus/Grafana) |

**DDD** (*Domain-Driven Design*) to podejście do projektowania wokół pojęć i reguł dziedziny, omówione w module 6. **Poddomena** to wydzielony obszar działalności firmy, np. rozkłady jazdy albo płatności. **SaaS** (*software as a service*) to oprogramowanie, które dostawca sam utrzymuje, a ty płacisz za dostęp.

Kupno też ma koszty w kolejnych latach: podwyżki cen, zmiana warunków, integracja i ewentualna migracja do innego dostawcy. Przed podpisaniem umowy sprawdź, czy i w jakim formacie odzyskasz swoje dane.

To samo oprogramowanie może być w jednej firmie *Core*, a w innej *Generic*: dla dostawcy bramek SMS wysyłka wiadomości jest produktem. **PCI-DSS** z tabeli to standard bezpieczeństwa dla systemów przetwarzających dane kart. Przekazanie obsługi kart dostawcy mocno zmniejsza zakres wymagań, ale go nie usuwa.

## 3. Gdzie najczęściej wyciekają pieniądze na infrastrukturze (FinOps)?

Cztery miejsca, które warto sprawdzić najpierw:
1. **Obserwowalność.** Logi `DEBUG` przy `2 000 RPS` dają setki gigabajtów indeksowanych danych dziennie i mogą kosztować więcej niż sama aplikacja. W produkcji loguj na poziomie `INFO`/`WARN` + próbkuj ślady (*tail-based sampling*: zachowuj wszystkie błędy i żądania wolniejsze niż ustalony próg oraz np. 1–5% pozostałych).
2. **Opłaty za ruch wychodzący (*Network Egress*) i ruch między strefami:** w chmurach publicznych przesyłanie terabajtów nieskompresowanego JSON-a lub wideo bez CDN/kompresji `zstd` bywa większą pozycją na rachunku niż procesory.
3. **Brak polityki retencji danych:** trzymanie 5 lat surowych ramek GPS na drogich dyskach NVMe bazy transakcyjnej zamiast kompresji kolumnowej lub wygaszania po 90 dniach do taniego archiwum obiektowego.
4. **Pamięć na każdą instancję:** mała usługa w **Go** zajmuje często kilkadziesiąt MB RAM, a na maszynie wirtualnej (np. JVM) zwykle kilka razy więcej. Przy dwóch usługach nie ma to znaczenia, przy pięćdziesięciu decyduje o liczbie serwerów. Zmierz to jednak na własnych usługach.

**Egress** to dane wysyłane z chmury na zewnątrz. Ich przyjmowanie jest zwykle darmowe, a wysyłanie płatne, więc liczy się rozmiar odpowiedzi pomnożony przez liczbę pobrań. **CDN** to sieć serwerów blisko użytkowników, które przechowują kopie plików i oddają je bez sięgania za każdym razem do twoich. **Retencja** to czas, po którym dane są usuwane lub przenoszone do tańszego miejsca.

Zacznij od rozbicia rachunku na usługi i zespoły (etykiety zasobów, osobne konta), bo inaczej nie wiadomo, co optymalizować. Potem porównaj oszczędność z czasem pracy: tydzień walki o 50 zł miesięcznie się nie zwróci.

## Ćwiczenia

W obu zadaniach policz, zanim zaczniesz się spierać.

1. **Rozmowa o TCO z zespołem:** ktoś z zespołu proponuje napisanie własnego, dedykowanego silnika kolejkowego w Go na plikach dyskowych zamiast użycia `NATS JetStream` lub `PostgreSQL SKIP LOCKED`, argumentując: *„Napiszę prototyp w weekend, będzie zero zewnętrznych zależności!”*. Jakich trzech argumentów z perspektywy TCO i *Day-2 Operations* użyjesz?
2. **Kalkulacja kosztu logów:** serwis przyjmuje `1 000 RPS` i na każde żądanie wypisuje 4 linie logów `DEBUG` po `500 B` każda. Ile gigabajtów logów wyprodukuje w ciągu jednego miesiąca (30 dni)?

<details><summary>Rozwiązania referencyjne</summary>

1. (a) **To jest *Generic Subdomain*** — własny trwały broker wiadomości nie daje żadnej przewagi biznesowej pasażerom miasta. (b) **Prototyp z weekendu to mała część pracy:** reszta to naprawianie subtelnych błędów uszkodzenia plików przy zaniku prądu (bez wymuszenia zapisu na dysk przez `fsync` potwierdzone dane mogą zostać w pamięci), replikacji, metryk, narzędzi CLI do podglądu DLQ i szkolenia nowych osób w zespole. (c) Wydajemy *żeton innowacji* i bierzemy na siebie stałe utrzymanie czegoś, co `PostgreSQL SKIP LOCKED` lub `NATS JetStream` już robią.

   Warto też zapytać, jakiej potrzeby nie spełniają gotowe narzędzia. Jeśli pada konkretna odpowiedź poparta pomiarem, rozmowa robi się inna. „Zero zależności” nią nie jest, bo własny kod też jest zależnością, tylko z jedną osobą, która go rozumie.

2. `1 000 req/s × 2 000 B = 2 MB/s`. W ciągu doby (`86 400 s`): `~172,8 GB/dzień`. W ciągu miesiąca (30 dni): **ponad `5,18 TB` samych logów miesięcznie** z jednej małej usługi. Wyłączenie `DEBUG` na rzecz zagregowanych metryk Prometheusa i jednego zwięzłego wpisu dla błędów/wolnych żądań zmniejszy ten wolumen wielokrotnie; dokładna wartość zależy od tego, ile żądań kończy się błędem.

   To wolumen przed indeksowaniem i replikacją w systemie logów, które mogą go jeszcze zwiększyć. Retencję ustaw osobno dla poziomów: błędy przydają się po miesiącu, `DEBUG` rzadko po kilku dniach.

</details>

## Ściągawka

| Zasada | Zastosowanie |
|---|---|
| **TCO** | Infrastruktura + budowa + **wieloletni koszt czasu zespołu na utrzymanie** |
| **Choose Boring Technology** | Sprawdzone fundamenty (Go, PG, Podman) + najwyżej ok. trzech nowych elementów, tam gdzie dają przewagę |
| **Core vs Generic Domain** | *Core* buduj w zespole; *Generic* (płatności, SMS, OIDC, monitoring) kupuj lub bierz gotowy standard |
| **Higiena FinOps** | Kompresja `zstd`, retencja partycji, rozsądny poziom logów i *tail sampling* trace'ów |

## Podsumowanie

1. Prostota ma wymierną wartość: czas niewydany na zbędną infrastrukturę można przeznaczyć na produkt.
2. Buduj samodzielnie przede wszystkim *Core Domain*, a standardowe problemy infrastrukturalne i regulacyjne opieraj na dojrzałych, gotowych rozwiązaniach.
3. Wliczaj wolumen logów, trace'ów, retencji danych i transferu sieciowego do szacunków już na etapie projektowania funkcji.

<!-- nawigacja -->

---

**Poprzedni moduł:** [3. Observability i operacyjność (*Day-2 Operations*)](03-observability-day2.md) · **Następny moduł:** [5. Modularny monolit vs mikroserwisy (prawo Conwaya)](05-monolit-vs-mikroserwisy.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
