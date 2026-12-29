---
id: "8"
title: "Skala globalna: Multi-Region i Cell-Based Architecture"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "03-architektura/01-ha-dr-spof.md"
  - "05-glebokie-systemy-rozproszone/01-konsensus-raft-kworum.md"
---

# 8. Skala globalna: Multi-Region i *Cell-Based Architecture*

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [1. Projektowanie na awarie, HA i DR](../03-architektura/01-ha-dr-spof.md), [1. Konsensus (Raft/Paxos), kworum i gossip](01-konsensus-raft-kworum.md)
- **Cele nauki:**
  1. Wybierać między topologią **Multi-AZ**, **Active-Passive Multi-Region** a **Active-Active Multi-Region**, biorąc pod uwagę opóźnienia sieci i wymogi prawne (*data residency* / RODO).
  2. Zrozumieć, jak działa ***Cell-Based Architecture*** (architektura komórkowa) i jak ogranicza zasięg awarii (*blast radius*).
  3. Zastosować ***shuffle sharding***, aby zmniejszyć ryzyko efektu *noisy neighbor* (jeden klient zużywa zasoby wspólne z innymi) w systemach wielodzierżawczych (*multi-tenant*).

---

Kilka stref dostępności (Multi-AZ) chroni przed awarią maszyny i serwerowni. Nie pomoże, gdy zawiedzie cały region chmurowy albo gdy błędna konfiguracja trafi do wszystkich klientów naraz. Ten moduł opisuje oba przypadki: rozłożenie systemu na regiony i podział na izolowane części.

**Region** to skupisko ośrodków danych w jednej okolicy, a strefy (AZ) to niezależnie zasilane ośrodki w jego obrębie. **Active-Passive** znaczy, że drugi region czeka w gotowości, **Active-Active**, że oba obsługują ruch. **Blast radius** (promień rażenia) to odsetek klientów dotkniętych jedną awarią.

Oba rozwiązania są drogie i łatwo sięgnąć po nie na wyrost. Drugi region to podwojona infrastruktura i pytanie, co zrobić z danymi zapisanymi tuż przed przełączeniem. Moduł zaczyna od ograniczeń, których nie da się obejść: odległości i przepisów. Potem porównuje topologie według tego, ile danych i czasu tracisz przy awarii, i pokazuje dwie techniki, które zmniejszają liczbę klientów dotkniętych jednym błędem.

## 1. Fizyka prędkości światła i *Data Residency*

Zapis z silną spójnością na całym świecie i latencją 20 ms jest niemożliwy, co wynika z prostego rachunku. Światło w światłowodzie porusza się z prędkością ok. **`200 000 km/s`** (wolniej niż w próżni z powodu współczynnika załamania szkła):
- Odległość Frankfurt ↔ Wirginia (USA) wzdłuż kabla podmorskiego to ok. `~7 000 km`.
- Minimalny czas w obie strony (RTT) z samej fizyki: $2 \times 7000 / 200\thinspace 000 = 70\text{ ms}$, w praktyce przez routery **`85–110 ms`**.
- Frankfurt ↔ Tokio: w praktyce **`220–260 ms` RTT**.

**Żaden algorytm konsensusu tego nie skróci.** Jeśli zapis w Europie musi uzyskać kworum w USA i Azji, **każdy zapis trwa co najmniej `100–250 ms`**.

Dochodzą do tego wymogi dotyczące miejsca przechowywania danych (**Data Residency**). RODO nie zakazuje przekazywania danych poza Europejski Obszar Gospodarczy, ale uzależnia je od dodatkowych warunków. Umowy i przepisy sektorowe bywają ostrzejsze i wymagają, by dane **nie opuszczały danego kraju lub UE** — także jako replika zapasowa w USA. Ustal to z prawnikiem przed wyborem topologii, bo późniejsza zmiana oznacza przenoszenie danych.

## 2. Active-Passive vs Active-Active Multi-Region

Pełny Active-Active dla zapisów rzadko jest potrzebny. Wybierz najprostszy model, który spełnia wymagane RTO/RPO i budżet latencji:

| Model | Jak działa | Latencja zapisu | RPO / RTO przy awarii regionu | Złożoność |
|---|---|---|---|---|
| **Multi-AZ (1 region)** | 3 strefy dostępności w jednym regionie (`RTT ~1–2 ms`) | `< 5 ms` | RPO = 0 przy replikacji synchronicznej, RTO = sekundy–minuty (dla awarii 1 AZ) | Niska (**domyślny wybór**) |
| **Active-Passive (Warm Standby)** | 1 region obsługuje ruch; drugi ma gotową infrastrukturę + asynchroniczną replikę DB | Lokalna (`< 10 ms`) | RPO = sekundy (lag replikacji), RTO = minuty | Średnia |
| **Active-Active z przypisaniem domu (*Geo-Pinning*)** | Każdy użytkownik/tenant ma swój region macierzysty (*home region*), np. UE vs USA | Lokalna (`< 10 ms`) w swoim regionie | Jak Multi-AZ, dopóki region działa. Awaria regionu zatrzymuje jego użytkowników, chyba że ma on zapas w innym (wtedy jak Active-Passive) | Średnia/wysoka |
| **Global Active-Active (Multi-Master)** | Zapisy tej samej encji w wielu regionach jednocześnie | Lokalna (AP/CRDT) lub `> 100 ms` (CP/kworum) | RTO ≈ 0; RPO = 0 tylko przy kworum, a przy AP giną zapisy jeszcze niezreplikowane | **Bardzo wysoka** (konflikty zapisów) |

**RPO** to dopuszczalna utrata danych mierzona czasem, **RTO** to czas przywrócenia usługi. **Lag replikacji** to opóźnienie, z jakim kopia dogania oryginał. Pytanie, które porządkuje wybór: co się stanie z firmą, jeśli cały region nie będzie działał przez kilka godzin? Jeśli odpowiedź brzmi „przeczekamy”, wystarczy Multi-AZ z kopią zapasową w drugim regionie. Przełączenia regionu nie zawsze warto też automatyzować, bo fałszywy alarm wywołuje je wraz z utratą niezreplikowanych zapisów.

> **Pułapka (nieprzetestowany failover Active-Passive):** region pasywny, przez który nie przechodził ruch produkcyjny, podczas awarii **może nie zadziałać**: wygasły certyfikat, brakuje sekretu, limity w chmurze są za małe albo schemat bazy jest nieaktualny. Jeśli utrzymujesz Active-Passive, regularnie wykonuj kontrolowane przełączenia ruchu (*game days* / kwartalne *failover drills*).

## 3. *Cell-Based Architecture* — jak to działa

Większa liczba maszyn nie chroni przed błędem, który dotyczy wszystkich naraz. Może to być zła migracja bazy, wiadomość psująca każdego konsumenta (*poison pill*), wyciek pamięci w nowej wersji albo duży klient, który zajmuje całą wspólną pulę połączeń.

**Architektura komórkowa (*Cell-Based Architecture*)** — stosowana m.in. w AWS i Slacku — dzieli cały system na **niezależne, samowystarczalne kopie zwane komórkami (*cells*)**. Każda komórka ma własne serwisy, własną bazę danych, własny cache i własnego brokera oraz obsługuje **stały, niewielki ułamek klientów** (np. `5%` użytkowników lub `100` tenantów).

### Jak to działa: warstwa routingu i twardy limit *blast radius*

Przed komórkami stoi tylko **cienka warstwa routingu (*Cell Router*)**. Jej jedynym zadaniem jest odczytanie `tenant_id` / `user_id` i przekazanie żądania do właściwej komórki.

```mermaid
flowchart TD
    REQ["Ruch klientów (100%)"] --> CR["Thin Cell Router<br/>(bezstanowy, tablica mapowania tenant -> cell)"]
    CR -- "Tenanci 1..100" --> C1["Komórka 1 (10% ruchu)<br/>API + Redis + PG + NATS"]
    CR -- "Tenanci 101..200" --> C2["Komórka 2 (10% ruchu)<br/>API + Redis + PG + NATS"]
    CR -- "Tenanci 201..300" --> C3["Komórka 3 (10% ruchu)<br/>API + Redis + PG + NATS"]
    NOTE["Awaria bazy lub złe wdrożenie w Komórce 1<br/>dotyka MAX 10% klientów — Komórki 2 i 3 działają bez zakłóceń!"]
```

Zasady architektury komórkowej:
1. **Brak współdzielonego stanu między komórkami:** Komórka 1 **nie** łączy się z bazą ani brokerem Komórki 2.
2. **Wdrożenia falami (*wave deployments*):** nową wersję kodu wdrażasz najpierw do `Komórki 1` (kanarkowej — `1–5%` ruchu), obserwujesz metryki, np. przez 30 minut, a dopiero potem do kolejnych. Błąd widoczny od razu dotyka jednej komórki; taki, który ujawnia się po tygodniu, trafi do wszystkich.
3. **Skalowanie przez dokładanie komórek, a nie powiększanie jednej w nieskończoność:** każda komórka ma stały, sprawdzony w testach maksymalny rozmiar (np. `10 000 RPS`). Gdy rośnie biznes, dodajesz kolejną identyczną komórkę zamiast powiększać jedną bazę.
4. **Router musi być prosty i niezawodny:** jest jedynym elementem wspólnym, więc jego awaria dotyka wszystkich. Nie dokładaj do niego logiki biznesowej ani zapytań do bazy przy każdym żądaniu. Tablicę przypisań trzymaj w pamięci, a gdy nie da się jej odświeżyć, używaj ostatniej znanej wersji.

Przenoszenie klienta między komórkami to najtrudniejsza operacja w tym modelu: trzeba skopiować dane, dogonić zmiany, na chwilę wstrzymać zapisy i przełączyć wpis w routerze tak, by żaden zapis nie trafił w stare miejsce. Zaprojektuj ją od początku, choćby w wersji z krótkim oknem przerwy. Klucz podziału (zwykle `tenant_id`) wybierz tak, by jak najmniej operacji wymagało dwóch komórek.

Koszty też są wyraźne: więcej baz i wdrożeń do zautomatyzowania, trudniejsze raporty obejmujące wszystkich klientów oraz potrzeba przenoszenia klienta między komórkami, gdy jedna się zapełni. Przy jednym zespole i jednej bazie zwykle się to nie opłaca.

## 4. *Shuffle Sharding* — matematyczna izolacja *noisy neighbor*

Załóżmy, że masz `8` niezależnych workerów i chcesz ochronić klientów przed „hałaśliwym sąsiadem” (*noisy neighbor*), który nagle wysyła bardzo dużo zapytań albo zadania psujące workery.

- **Zwykłe shardowanie** (4 pary po 2 workery): każdy klient dostaje 2 workery, ale dzieli je z `25%` wszystkich klientów. Jeśli jeden z nich zablokuje swoją parę, cierpi **`25%` wszystkich klientów**.
- **Shuffle Sharding:** każdemu klientowi przypisujesz na stałe **losową kombinację $k$ workerów z puli $N$** (np. $k = 2$ z $N = 8$). Liczba unikalnych kombinacji to:
  $$\binom{8}{2} = \frac{8 \times 7}{2} = 28 \text{ wirtualnych shardów!}$$

### Szacunek na serwetce: potęga *Shuffle Sharding*

Dla większej puli `N = 16` workerów i `k = 4` workerów na klienta:
- Liczba unikalnych kombinacji: $\binom{16}{4} = \mathbf{1\thinspace 820}$ wirtualnych shardów.
- Prawdopodobieństwo, że inny losowy klient ma **dokładnie te same 4 workery** co hałaśliwy sąsiad: $\frac{1}{1820} \approx 0{,}00055$ (**0,055%**).
- Częściowe pokrycie jest natomiast częste: ok. `73%` klientów dzieli z nim co najmniej jednego workera. Gdy hałaśliwy klient zablokuje swoje 4 workery, zwykle zostają im **2–3 sprawne**. Dalej działają pod warunkiem, że żądanie po krótkim timeoucie trafi do innego workera z przydziału, a pozostałe workery mają zapas mocy. Dodatkowego sprzętu sama metoda nie wymaga.

Komórki i *shuffle sharding* odpowiadają na inne pytania i można je łączyć. Komórki dzielą cały stos wraz z danymi, a *shuffle sharding* rozdziela tylko przydział wymiennych workerów. Nie ochroni więc przed awarią wspólnej bazy, z której wszystkie korzystają.

## Ćwiczenia

W obu zadaniach zapytaj, co jeszcze jest wspólne po podziale.

1. **Globalny SaaS z wymogiem RODO:** projektujesz platformę CRM dla firm z UE, USA i Japonii. Pracownicy jednej firmy niemal zawsze pracują w tym samym regionie, ale czasem ktoś z Europy leci na tydzień do USA. Który model Multi-Region wybierzesz i dlaczego?
2. **Pułapka współdzielonego serwisu w architekturze komórkowej:** zespół podzielił aplikację na 10 komórek (po 10% klientów każda), ale wszystkie 10 komórek korzysta z jednego, wspólnego klastra Redis do weryfikacji tokenów sesji. Co się stanie z obietnicą *blast radius = 10%*?

<details><summary>Rozwiązania referencyjne</summary>

1. **Active-Active z przypisaniem domu (*Geo-Pinning*) + komórki regionalne** (`eu-central`, `us-east`, `ap-northeast`). Każda firma (tenant) ma swoje dane wyłącznie w przypisanym regionie macierzystym — ułatwia to spełnienie wymogów co do miejsca przechowywania i daje małą latencję bez konfliktów zapisów między kontynentami. Samo położenie bazy nie załatwia jednak RODO: liczą się też logi, kopie zapasowe i dostęp z innych krajów. Podczas wyjazdu do USA żądania tej osoby warstwa brzegowa nadal kieruje do `eu-central`. Każde trwa wtedy ok. `100 ms` dłużej, co w CRM jest do przyjęcia.

   Gdyby ta sama firma miała duże zespoły w Europie i USA edytujące te same rekordy, przypisanie domu nadal byłoby prostsze niż zapisy w dwóch miejscach. Jedna strona po prostu płaciłaby opóźnieniem, a odczyty można jej przyspieszyć lokalną repliką, o ile wymogi prawne na nią pozwalają.

2. Przestaje być prawdziwa: awaria wspólnego Redisa dotyka **`100%`** klientów, więc *blast radius* wraca do punktu wyjścia. W architekturze komórkowej sesje weryfikuje się albo bezstanowo (podpisane kryptograficznie JWT z krótkim TTL + lokalna lista unieważnień w komórce), albo w osobnym Redisie wewnątrz każdej komórki.

   Takie ukryte wspólne zależności to najczęściej logowanie, konfiguracja, flagi funkcji i monitoring. Przejrzyj je wszystkie i przy każdej zapytaj, czy komórka działa dalej, gdy ta usługa zniknie.

</details>

## Ściągawka

| Wzorzec | Główny cel | Koszt / warunek |
|---|---|---|
| **Multi-AZ** | Odporność na awarię serwerowni w 1 regionie | Domyślny wybór |
| **Geo-Pinning (Active-Active per region)** | Niska latencja + kontrola nad miejscem przechowywania danych | Wymaga routingu po `tenant_id` i migracji tenanta przy zmianie regionu |
| **Cell-Based Architecture** | Ograniczenie *blast radius* do ok. `1/N` | Większy koszt utrzymania (potrzebna automatyzacja), brak wspólnych zależności |
| **Shuffle Sharding** | Izolacja *noisy neighbor* bez dokładania sprzętu | Wymaga bezstanowych/replikowanych workerów i mechanizmu *retry* na pozostałych węzłach z puli $k$ |

## Podsumowanie

1. Opóźnienia między regionami i wymogi co do miejsca przechowywania danych sprawiają, że zamiast zapisów w wielu regionach zwykle lepiej wybrać *Geo-Pinning* z przypisaniem tenanta do regionu macierzystego.
2. *Cell-Based Architecture* ogranicza zasięg awarii bazy, wdrożenia lub konfiguracji do jednej komórki. Wymaga automatyzacji wdrożeń i braku wspólnych zależności.
3. *Shuffle Sharding* przydziela klientom różne kombinacje workerów ($\binom{N}{k}$), dzięki czemu jeden *noisy neighbor* rzadko odbiera innemu klientowi wszystkie naraz.

<!-- nawigacja -->

---

**Poprzedni moduł:** [7. Silniki wyszukiwania i architektura systemów AI/LLM](07-wyszukiwanie-i-architektura-ai.md) · **Następny moduł:** [9. Performance Engineering i teoria kolejek w praktyce](09-performance-engineering-kolejki.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
