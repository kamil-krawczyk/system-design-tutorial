# System Design i architektura oprogramowania

Tutorial o tym, jak projektować systemy i uzasadniać decyzje architektoniczne: **od wymagań i szacunków, przez dane, systemy rozproszone i architekturę, po studia przypadku i mechanizmy, na których stoją duże systemy**. Przykłady w dużej części pochodzą z **Systemu Informacji Pasażerskiej (SIP)**, czyli oprogramowania, które zbiera pozycje autobusów i tramwajów, pokazuje odjazdy i obsługuje sprzedaż biletów.

Tutorial ma **56 modułów w 6 częściach**. Numeracja modułów zaczyna się od 1 w każdej części. Części najlepiej przerabiać po kolei, bo późniejsze korzystają z pojęć z wcześniejszych.

> **Informacja o sposobie powstania materiału:** Ten tutorial został przygotowany z asystą AI pod nadzorem merytorycznym autora. Przykłady kodu w Go i polecenia SQL zostały uruchomione oraz zweryfikowane w praktyce, a studia przypadków i decyzje architektoniczne przejrzane pod kątem spójności technicznej. Mimo zachowania wysokiej staranności, zawsze warto podchodzić do materiałów z krytycznym spojrzeniem inżyniera — szczególnie przy wdrażaniu opisanych wzorców w środowiskach produkcyjnych.

## Uruchamianie przykładów

Programy w Go i polecenia SQL z części 1 i 2 możesz uruchomić u siebie. Zostały sprawdzone na macOS (Apple Silicon) w wersjach: **Go 1.27.4**, **PostgreSQL 17.12**, **Caddy 2.11.9** i sterownik **`pgx` 5.14.1**. Do uruchomienia programu wystarczy zapisać go w osobnym katalogu i wykonać `go mod init NAZWA && go mod tidy && go run .`.

Przykłady z bazą czytają adres ze zmiennej `DATABASE_URL`. Uruchamiaj je na **osobnej, pustej bazie** (np. `createdb lab`), bo część z nich usuwa i tworzy swoje tabele od nowa.

## Spis treści

1. [Fundamenty, skala i API](#część-1-fundamenty-skala-i-api)
2. [Dane i systemy rozproszone](#część-2-dane-i-systemy-rozproszone)
3. [Architektura i rola Architekta](#część-3-architektura-i-rola-architekta)
4. [Case studies](#część-4-case-studies)
5. [Głębokie systemy rozproszone, sieć i skala globalna](#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
6. [Zaawansowane case studies](#część-6-zaawansowane-case-studies)

## Część 1. Fundamenty, skala i API

Od podstaw: czym jest architektura, jak zbierać wymagania niefunkcjonalne (NFR), liczyć szacunki zasobów (*back-of-the-envelope*), skalować aplikację, rozkładać ruch i wykrywać usługi (*load balancing*, *service discovery*), cache'ować, projektować API i protokoły, rozdzielać obciążenie *read-heavy* i *write-heavy* oraz obsługiwać duże pliki. Część kończy się pierwszym, prostym studium przypadku.

| Nr | Moduł | Poziom | Opis |
|----|-------|--------|------|
| 1 | [Czym naprawdę jest architektura oprogramowania](01-fundamenty/01-czym-jest-architektura.md) | beginner | Decyzje trudne do cofnięcia, 5 wymiarów każdej decyzji. |
| 2 | [Wymagania funkcjonalne i niefunkcjonalne (NFR)](01-fundamenty/02-wymagania-nfr.md) | beginner | Latencja p50/p95/p99, dostępność („dziewiątki”), RPO/RTO. |
| 3 | [Szacowanie zasobów (*back-of-the-envelope*)](01-fundamenty/03-szacowanie-zasobow.md) | intermediate | Liczby do zapamiętania, QPS, pasmo, dysk na przykładzie 3000 pojazdów GPS. |
| 4 | [Metodyka projektowania systemu (krok po kroku)](01-fundamenty/04-metodyka-projektowania.md) | beginner | 5 kroków sesji projektowej: od wymagań do awarii. |
| 5 | [Skalowanie pionowe vs poziome i stateless services](01-fundamenty/05-skalowanie-stateless.md) | beginner | Kiedy *scale up* wygrywa, bezstanowość, L4/L7, sondy i *draining*. |
| 6 | [Load balancing i *service discovery*](01-fundamenty/06-load-balancing-discovery.md) | intermediate | Algorytmy rozdzielania, *health checks*, DNS i rejestry, długie połączenia HTTP/2. |
| 7 | [Cache'owanie w architekturze](01-fundamenty/07-cache-w-architekturze.md) | intermediate | Przeglądarka → CDN → L1 → Redis → DB, inwalidacja, *cache stampede*. |
| 8 | [Projektowanie API i dobór protokołów](01-fundamenty/08-api-i-protokoly.md) | intermediate | REST/OpenAPI, gRPC, Connect, GraphQL, WS, SSE, idempotencja. |
| 9 | [Wąskie gardła odczytu i zapisu (*read-heavy* vs *write-heavy*)](01-fundamenty/09-read-vs-write-heavy.md) | advanced | Repliki, batching, kolejka przed bazą, CQRS. |
| 10 | [Praca z plikami, mediami i dużymi wsadami](01-fundamenty/10-pliki-i-wsady.md) | intermediate | Presigned URLs (S3/MinIO), import GTFS w tle. |
| 11 | [Pierwsze studium przypadku: skracacz linków](01-fundamenty/11-case-study-skracacz-linkow.md) | beginner | Pięć kroków metodyki od wymagań do działającego serwisu w Go. |

## Część 2. Dane i systemy rozproszone

Jak dobierać bazy danych, modelować dane, radzić sobie ze współbieżnością w jednej bazie (poziomy izolacji, blokady), replikować i shardować, rozumieć **CAP / PACELC** i modele spójności, projektować transakcje rozproszone (Outbox, Saga, idempotencja), Event Sourcing i ewolucję schematów, komunikację synchroniczną i asynchroniczną, message brokery (EDA), odporność na przeciążenia (*backpressure*, *circuit breaker*, *graceful degradation*) oraz zegary i koordynację w systemach rozproszonych.

| Nr | Moduł | Poziom | Opis |
|----|-------|--------|------|
| 1 | [Jak wybierać bazę danych (RDBMS vs NoSQL vs OLAP)](02-dane/01-wybor-bazy.md) | intermediate | „Domyślny wybór: PostgreSQL”, koszt *polyglot persistence*. |
| 2 | [Modelowanie danych pod zapytania](02-dane/02-modelowanie-danych.md) | intermediate | Wzorce dostępu, klucze, normalizacja, więzy, indeksy i `EXPLAIN`, świadoma denormalizacja. |
| 3 | [Transakcje i współbieżność w jednej bazie](02-dane/03-transakcje-wspolbieznosc.md) | intermediate | *Lost update*, *write skew*, poziomy izolacji, `FOR UPDATE`, blokada optymistyczna, ponawianie w Go. |
| 4 | [Replikacja, partycjonowanie i sharding](02-dane/04-replikacja-sharding.md) | advanced | *Replication lag*, *split-brain*, klucz shardowania, routing i przenoszenie danych bez przestoju. |
| 5 | [CAP, PACELC i modele spójności](02-dane/05-cap-pacelc-spojnosc.md) | intermediate | CP vs AP, latencja vs spójność w czasie normalnej pracy, *read-your-writes*. |
| 6 | [Transakcje rozproszone, idempotencja i Saga](02-dane/06-transakcje-outbox-saga.md) | advanced | Czemu unikać 2PC, Transactional Outbox, Saga, Temporal. |
| 7 | [Architektura danych, Event Sourcing i ewolucja schematu](02-dane/07-event-sourcing-ewolucja.md) | advanced | *Source of truth* vs dane pochodne, Event Sourcing, *expand & contract*. |
| 8 | [Komunikacja synchroniczna vs asynchroniczna](02-dane/08-sync-vs-async.md) | intermediate | *Temporal coupling*, podział na ścieżkę synchroniczną i asynchroniczną, deadline budgets. |
| 9 | [Message brokery i architektura sterowana zdarzeniami (EDA)](02-dane/09-eda-brokery.md) | advanced | Command vs Event, Kafka/RabbitMQ/NATS, DLQ, replay. |
| 10 | [Przeciążenie, backpressure i ochrona przed kaskadową awarią](02-dane/10-backpressure-resilience.md) | advanced | Retry storms, implementacja circuit breakera, bulkhead, load shedding, *graceful degradation*. |
| 11 | [Zegar, kolejność i koordynacja rozproszona](02-dane/11-zegar-koordynacja.md) | advanced | *Clock skew*, UUIDv7/Snowflake, *fencing tokens*, leader election. |

## Część 3. Architektura i rola Architekta

Niezawodność, bezpieczeństwo, observability i koszty (**TCO/FinOps**) razem z architekturą oprogramowania (**modularny monolit i mikroserwisy**, prawo Conwaya, pragmatyczne DDD, *Strangler Fig*, multi-tenancy/ACL, BFF) oraz praktykami pracy zespołowej (**model C4**, szablony **ADR/RFC**, *Architecture Review*, *pre-mortem*, *Architect Elevator*).

| Nr | Moduł | Poziom | Opis |
|----|-------|--------|------|
| 1 | [Projektowanie na awarie, HA i Disaster Recovery](03-architektura/01-ha-dr-spof.md) | intermediate | SPOF, *rolling*/*blue-green*/*canary*, feature flags, RPO/RTO. |
| 2 | [Bezpieczeństwo (*Security by Design*)](03-architektura/02-security-by-design.md) | intermediate | STRIDE, *trust boundaries*, Zero Trust, OIDC/mTLS/RBAC. |
| 3 | [Observability i operacyjność (*Day-2 Operations*)](03-architektura/03-observability-day2.md) | intermediate | Logi/metryki/trace'y, alerty oparte na SLO, runbooki. |
| 4 | [Koszty, TCO, FinOps i prostota operacyjna](03-architektura/04-koszty-tco-finops.md) | intermediate | Koszt zespołu vs serwerów, *build vs buy vs open source*. |
| 5 | [Modularny monolit vs mikroserwisy (prawo Conwaya)](03-architektura/05-monolit-vs-mikroserwisy.md) | advanced | Prawo Conwaya, *distributed monolith*, kiedy dzielić. |
| 6 | [Domain-Driven Design (DDD) — pragmatyczna esencja](03-architektura/06-ddd-esencja.md) | advanced | *Ubiquitous Language*, *Bounded Contexts*, *Aggregate*. |
| 7 | [Ewolucyjna architektura i dług techniczny](03-architektura/07-ewolucyjna-architektura.md) | advanced | *Fitness functions*, **Strangler Fig** zamiast *Big Bang Rewrite*. |
| 8 | [Multi-tenancy, integracje i Anti-Corruption Layer](03-architektura/08-multi-tenancy-acl.md) | advanced | Strategie izolacji miast/operatorów, **ACL**, on-prem vs chmura. |
| 9 | [Frontend, backend, BFF i *vertical slices*](03-architektura/09-bff-vertical-slices.md) | intermediate | Współpraca Angular ↔ Go, *Contract-First*, BFF, *vertical slices*. |
| 10 | [Wizualizacja architektury: model C4](03-architektura/10-model-c4.md) | intermediate | Poziomy C1–C4, czytelne diagramy Mermaid (*diagram as code*). |
| 11 | [ADR i dokumenty RFC](03-architektura/11-adr-rfc.md) | intermediate | Gotowy szablon ADR (Kontekst → Opcje → Decyzja → Konsekwencje). |
| 12 | [Prowadzenie przeglądów architektury (*Architecture Review*)](03-architektura/12-architecture-review.md) | advanced | Checklista przeglądu, *pre-mortem*, szukanie ryzyk. |
| 13 | [Architekt między zarządem a zespołem (*Architect Elevator*)](03-architektura/13-team-lead-do-architekta.md) | advanced | Komunikacja z biznesem, *golden path*, unikanie „wieży z kości słoniowej”. |

## Część 4. Case studies

Pięć projektów od SIP po klasyki, które łączą wcześniejsze moduły. Każdy zawiera wymagania, szacunki zasobów, diagram, wąskie gardła, scenariusze awarii i uzasadnienie wyborów.

| Nr | Moduł | Poziom | Opis |
|----|-------|--------|------|
| 1 | [Case Study: System Informacji Pasażerskiej (SIP) real-time](04-case-studies/01-sip-real-time.md) | advanced | 3000 pojazdów GPS → predykcja ETA → fan-out na tablice LED/LCD i web. |
| 2 | [Case Study: System sprzedaży biletów i rezerwacji](04-case-studies/02-bilety-rezerwacje.md) | advanced | Podwójna rezerwacja, blokady TTL, idempotentne płatności, Saga/Temporal. |
| 3 | [Case Study: System powiadomień i alertów pasażerskich](04-case-studies/03-powiadomienia-alerty.md) | advanced | Push/SMS/e-mail/tablice, priorytety, deduplikacja, limity dostawców. |
| 4 | [Case Study: Rozproszony scheduler i import rozkładów](04-case-studies/04-rozproszony-scheduler.md) | advanced | Publikacja nocna, dzierżawa i heartbeat, `SKIP LOCKED` vs Temporal. |
| 5 | [Case Study: Wyszukiwarka połączeń i analityka floty](04-case-studies/05-wyszukiwarka-analityka.md) | advanced | RAPTOR w pamięci, oddzielenie wyszukiwania od OLTP, pipeline ClickHouse. |

## Część 5. Głębokie systemy rozproszone, sieć i skala globalna

Mechanizmy, z których korzystały wcześniejsze części: algorytmy konsensusu (Raft, kworum, *gossip*), bezkonfliktowe typy danych (**CRDT**), silniki składowania (**B-Tree i LSM-Tree**), niższe warstwy sieciowe (TCP, **HTTP/3 QUIC**, DNS, CDN, Envoy), przetwarzanie strumieniowe i **CDC**, architekturę analityczną (**OLAP / Parquet / Iceberg**), wyszukiwanie i produkcyjne systemy **AI/LLM (RAG)**, skalę globalną (**Multi-Region**, ***Cell-Based Architecture***, ***shuffle sharding***), teorię kolejek (**prawo Little'a, USL, *hedged requests*, *coordinated omission***) oraz weryfikację odporności (**Chaos Engineering, DST, TLA+**).

**Laboratoria.** Eksperymenty praktyczne z modułów 9 i 10 (katalog `lab/` w tej części) zostały uruchomione na macOS (Apple Silicon) z użyciem narzędzi dostarczonych przez `nix-shell`:
- **Go 1.27.4** (`lab/01-hedged-requests`, `lab/02-coordinated-omission`, `lab/03-toxiproxy-chaos`),
- **k6 2.4.0** (porównanie modeli *closed-loop* vs *open-loop* / `constant-arrival-rate`),
- **Toxiproxy 2.12.0** (wstrzykiwanie latencji i zrywania połączeń TCP; uruchamiane przez `nix-shell -p toxiproxy` lub w kontenerze Podmana).

Polecenia z modułów 9 i 10 uruchamiaj z katalogu `05-glebokie-systemy-rozproszone/`.

| Nr | Moduł | Poziom | Opis |
|----|-------|--------|------|
| 1 | [Konsensus (Raft/Paxos), kworum i *gossip*](05-glebokie-systemy-rozproszone/01-konsensus-raft-kworum.md) | advanced | FLP, jak działa Raft (`etcd`, KRaft), `W + R > N`, *sloppy quorums*, *gossip*, zegary wektorowe. |
| 2 | [CRDT i architektura *offline-first*](05-glebokie-systemy-rozproszone/02-crdt-offline-first.md) | advanced | G-Counter, PN-Counter, OR-Set, RGA, *state-based* vs *op-based*, synchronizacja offline. |
| 3 | [Silniki składowania: B-Tree vs LSM-Tree](05-glebokie-systemy-rozproszone/03-storage-engines-btree-lsm.md) | advanced | MemTable, SSTable, kompaktowanie STCS/LCS, filtry Blooma, *read/write/space amplification*. |
| 4 | [Sieć, transport i Edge: TCP, QUIC, DNS, CDN, Proxy](05-glebokie-systemy-rozproszone/04-siec-transport-edge.md) | advanced | TCP/TLS 1.3, HTTP/2 vs HTTP/3 (QUIC), GeoDNS/Anycast, `stale-while-revalidate`, Envoy L4/L7. |
| 5 | [Przetwarzanie strumieniowe (*Stream Processing*) i CDC](05-glebokie-systemy-rozproszone/05-stream-processing-cdc.md) | advanced | *Event time*, okna, *watermarks*, *late data*, realia EOS, CDC z WAL PostgreSQL i Outbox. |
| 6 | [Architektura analityczna: OLAP, Parquet i Lakehouse](05-glebokie-systemy-rozproszone/06-analityka-olap-lakehouse.md) | advanced | Budowa baz kolumnowych (ClickHouse, DuckDB), Parquet, Apache Iceberg, kontrola kosztów *ad-hoc*. |
| 7 | [Silniki wyszukiwania i architektura systemów AI/LLM](05-glebokie-systemy-rozproszone/07-wyszukiwanie-i-architektura-ai.md) | advanced | Indeks odwrócony, BM25, RAG, wyszukiwanie hybrydowe, *semantic cache*, budżet tokenów, *guardrails*, Evals. |
| 8 | [Skala globalna: Multi-Region i *Cell-Based Architecture*](05-glebokie-systemy-rozproszone/08-multi-region-cell-architecture.md) | advanced | Prędkość światła, *data residency* (RODO), Active-Passive vs Active-Active, komórki i *shuffle sharding*. |
| 9 | [Performance Engineering i teoria kolejek w praktyce](05-glebokie-systemy-rozproszone/09-performance-engineering-kolejki.md) | advanced | Prawo Little'a, Amdahl i USL, *tail latency amplification*, *hedged requests*, *coordinated omission* (`k6`). |
| 10 | [Chaos Engineering, symulacja deterministyczna i TLA+](05-glebokie-systemy-rozproszone/10-chaos-engineering-weryfikacja.md) | advanced | *Steady-state hypothesis*, laboratorium `toxiproxy`, Deterministic Simulation Testing (DST), TLA+. |

## Część 6. Zaawansowane case studies

Pięć systemów spoza SIP i wyszukiwanie „w pobliżu” na danych z SIP. Korzystają z części 1–5 (w tym z silników składowania B-Tree/LSM, CRDT, kworum, izolacji awarii, CDN i kontroli kosztów).

| Nr | Moduł | Poziom | Opis |
|----|-------|--------|------|
| 1 | [Case Study: System płatniczy i księga główna (*Double-Entry Ledger*)](06-zaawansowane-case-studies/01-ksiega-glowna-platnosci.md) | advanced | Niezmienny dziennik *append-only*, idempotencja z PSP, *reconciliation*, ochrona przed *hot account*. |
| 2 | [Case Study: Czat grupowy i edytor kolaboracyjny real-time](06-zaawansowane-case-studies/02-czat-kolaboracja-real-time.md) | advanced | 5 mln połączeń WebSocket (bramki stanowe vs backend bezstanowy), *presence*, CRDT vs OT, synchronizacja *offline*. |
| 3 | [Case Study: Rozproszony Rate Limiter i API Gateway](06-zaawansowane-case-studies/03-rozproszony-rate-limiter.md) | advanced | Token Bucket / Sliding Window, skrypty Lua w Redisie vs lokalne budżety, *fail-open*/*fail-closed*, *multi-tenant fairness*. |
| 4 | [Case Study: Rozproszony magazyn klucz-wartość (KV Store)](06-zaawansowane-case-studies/04-rozproszony-kv-store.md) | advanced | *Consistent hashing* + *vnodes*, kworum (`N/W/R`), *sloppy quorums*, *read repair* + drzewa Merkle'a, LSM-Tree. |
| 5 | [Case Study: Platforma streamingu wideo i dystrybucji mediów](06-zaawansowane-case-studies/05-platforma-wideo-cdn.md) | advanced | DAG transkodowania, HLS/DASH + ABR (CMAF), wielowarstwowy CDN (*Origin Shield*), koszty *egress* i Signed Cookies/DRM. |
| 6 | [Case Study: Wyszukiwanie „w pobliżu” (geohash, quadtree, PostGIS)](06-zaawansowane-case-studies/06-wyszukiwanie-w-poblizu.md) | advanced | Geohash i komórki sąsiednie, quadtree, R-tree (PostGIS), `GEOSEARCH` dla obiektów w ruchu, sharding po prefiksie. |
