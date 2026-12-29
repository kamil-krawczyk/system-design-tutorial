---
id: "3"
title: "Case Study: Rozproszony Rate Limiter i API Gateway"
difficulty: "advanced"
section: "06-zaawansowane-case-studies"
prerequisites:
  - "02-dane/10-backpressure-resilience.md"
  - "05-glebokie-systemy-rozproszone/04-siec-transport-edge.md"
---

# 3. Case Study: Rozproszony Rate Limiter i API Gateway

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [10. Przeciążenie, backpressure i resilience](../02-dane/10-backpressure-resilience.md), [4. Sieć, transport i Edge](../05-glebokie-systemy-rozproszone/04-siec-transport-edge.md)
- **Cele nauki:**
  1. Dobrać właściwy algorytm limitowania ruchu (**Token Bucket**, **Leaky Bucket**, **Sliding Window Counter**) i uniknąć wyścigów (*race conditions*) w rozproszonym środowisku.
  2. Zaprojektować architekturę **centralnego Redisa ze skryptami Lua** vs **lokalnych budżetów w pamięci bramek z synchronizacją asynchroniczną** dla dużej skali (`500 000 RPS`).
  3. Wybrać między ***fail-open* a *fail-closed*** oraz wprowadzić ***multi-tenant fairness***, czyli sprawiedliwy podział zasobów między klientów, który chroni platformę przed efektem *noisy neighbor*.

---

Rate limiter ogranicza liczbę żądań jednego klienta, żeby nie zabrakło zasobów dla pozostałych. Na jednym serwerze to licznik w pamięci. Gdy ruch przechodzi przez 50 instancji API Gateway, licznik musi być wspólny i pojawiają się trzy pytania: jak uniknąć wyścigu między bramkami, jak nie pytać Redisa 500 000 razy na sekundę i co zrobić, gdy Redis nie odpowiada.

**Tenant** to klient platformy, ***burst*** to krótka seria żądań ponad średnie tempo, a **`429 Too Many Requests`** to odpowiedź HTTP mówiąca „zwolnij”. **API Gateway** to wspólna bramka, przez którą przechodzi cały ruch do API.

Kuszące są dwa proste rozwiązania. Jeśli każda z 50 bramek liczy sama i stosuje limit `100`, klient dostaje w sumie do `5 000` żądań na sekundę. Jeśli limit podzielić przez liczbę bramek, na każdą przypadają `2`, i klient, którego ruch trafia akurat na kilka z nich, jest odrzucany grubo poniżej swojego limitu. Potrzebny jest więc wspólny stan, ale tak używany, żeby nie stał się wąskim gardłem ani pojedynczym punktem awarii.

Moduł porównuje algorytmy liczenia, buduje atomowy licznik w Redisie, a potem przenosi większość pracy na bramki. Na końcu rozstrzyga, co robić przy awarii i jak nie dać jednemu klientowi zająć wszystkiego.

## 1. Wymagania, NFR i szacunek skali

### Wymagania i NFR
- **Funkcje:** (1) twarde limity per klucz API / tenant / endpoint (np. `100 req/s` z chwilowym zapasem *burst* `200`), (2) ochrona przed *noisy neighbor* (sprawiedliwy podział zasobów między tenantów), (3) zwrot standardowych nagłówków `Retry-After` i `X-RateLimit-Remaining`, (4) zmiana limitów w locie bez restartu bramek.
- **NFR:** narzut latencji rate limitera **`p99 < 2 ms`** (nie może dominować nad czasem odpowiedzi API); przepustowość **`500 000 RPS`** na `50` instancjach API Gateway (Envoy / Go); wysoka dostępność (`99,99%`).

### Szacunek na serwetce (*Back-of-the-Envelope*)
- `500 000 RPS` przy `1` wywołaniu sieciowym do Redisa na każde żądanie = **`500 000` operacji/s na Redisie**. Redis wykonuje polecenia w jednym wątku. Załóżmy, że węzeł obsłuży `80 000–120 000` krótkich skryptów Lua/s (zmierz to na swoim skrypcie), więc bez shardingu (min. 6–8 shardów Redis Cluster) albo lokalnego buforowania **jeden Redis stanie się wąskim gardłem**.
- Pamięć RAM: `2 000 000` aktywnych kluczy API × `~128 B` (klucz + stan kubełka) = **`~256 MB RAM`** — mieści się w pamięci z zapasem; wąskim gardłem jest **CPU i sieć (RPS)**, a nie pojemność RAM.

Pamięć i przepustowość wskazują w różne strony. Stan wszystkich kluczy mieści się w `256 MB`, czyli na jednej małej maszynie, ale liczba operacji przekracza możliwości jednego węzła kilkakrotnie. Dokładanie shardów rozwiązuje przepustowość, lecz każde żądanie nadal płaci podróżą przez sieć z budżetu `2 ms`. Te dwie obserwacje prowadzą do architektury z trzeciej sekcji.

## 2. Algorytmy limitowania ruchu

| Algorytm | Jak działa | Obsługa krótkich skoków (*burst*) | Pamięć na klucz | Typowe użycie |
|---|---|---|---|---|
| **Fixed Window** | Licznik na stałe okno minutowe (`12:01`, `12:02`) | **Luka na granicy okien** (2× limit między `12:01:59` a `12:02:01`) | `16 B` | Proste limity dzienne/miesięczne |
| **Sliding Window Log** | Trzyma listę timestampów wszystkich żądań z okna | Dokładny | **Wysoka** (`O(limit)`) | Rzadkie, krytyczne akcje (np. logowanie: 5/min) |
| **Sliding Window Counter** | Ważona suma okna bieżącego i poprzedniego | Przybliżony (zakłada równomierny ruch w poprzednim oknie), brak skoku 2× | `32 B` | **Limity API „N na minutę”** |
| **Token Bucket** | Kubełek o pojemności `B` dolewany z tempem `r` tokenów/s | **Kontrolowany *burst* do `B`**, średnio `r` | `32 B` (`tokens`, `last_ts`) | **API z dozwolonym *burst* (m.in. Stripe, AWS, Envoy)** |

**Leaky Bucket** działa odwrotnie niż Token Bucket: żądania trafiają do kolejki i wychodzą z niej w stałym tempie, a nadmiar jest odrzucany. Wygładza ruch, ale dodaje opóźnienie, więc nadaje się raczej do wysyłania żądań do dostawcy z limitem niż do obrony własnego API.

Wybór dla tego projektu to Token Bucket, bo wymaganie mówi o średnim tempie z kontrolowanym zapasem. Sliding Window Log byłby dokładniejszy, ale płaci za to pamięcią: przy `2 mln` kluczy i tylko `100` znacznikach czasu po `16 B` na klucz to ok. `3,2 GB` zamiast `256 MB`, a każde żądanie dopisuje nowy wpis. Fixed Window jest najtańszy i przepuszcza dwukrotny limit na granicy okien.

Token Bucket najłatwiej zrozumieć na liczbach. Kubełek mieści `200` żetonów i dostaje `100` na sekundę. Po chwili ciszy jest pełny, więc klient może wysłać `200` żądań naraz, a potem już tylko `100` na sekundę. Nie potrzeba timera dolewającego żetony: przy każdym żądaniu liczysz, ile przybyło od `last_ts`, i przycinasz do pojemności.

## 3. Wyścigi (*Race Conditions*) i architektura hybrydowa

### Jak to działa: atomowy Token Bucket w Redisie (Lua)

Kod w Go, który robi `GET tokens`, sprawdza wartość i wykonuje `SET tokens - 1`, zawiera **race condition**: dwie bramki mogą jednocześnie przeczytać `tokens = 1` i przepuścić oba żądania.
Rozwiązaniem dla centralnego Redisa jest **pojedynczy skrypt Lua** (wykonywany atomowo w jednym wątku Redisa) — w 1 rundzie sieciowej (`1 RTT`) oblicza dolane tokeny, sprawdza limit, odejmuje `1` i ustawia `EXPIRE`. Czas pobieraj w skrypcie poleceniem `TIME`, bo zegary bramek się różnią. W Redis Cluster wszystkie klucze jednego skryptu muszą leżeć w tym samym slocie, co ogranicza sprawdzanie limitu klienta i endpointu naraz.

**Race condition** to błąd, w którym wynik zależy od tego, czyje operacje przeplotą się w jakiej kolejności. Skrypt Lua pomaga, bo Redis nie wykona niczego innego w trakcie jego działania. Z tego samego powodu skrypt musi być krótki. **Lua** to mały język skryptowy, który Redis wykonuje po swojej stronie, a **RTT** (*round-trip time*) to czas jednej drogi tam i z powrotem przez sieć. Redis Cluster dzieli klucze na 16 384 **sloty**, a każdy węzeł obsługuje ich część. Wspólny fragment nazwy w klamrach, np. `{tenant42}`, wymusza ten sam slot dla powiązanych kluczy.

### Architektura hybrydowa dla `500 000 RPS`: lokalne budżety + synchronizacja

Przy `500 000 RPS` szardowany Redis nadal dodaje do każdego żądania podróż przez sieć, która zużywa większość budżetu `2 ms`. Dlatego stosuje się **architekturę dwupoziomową (lokalne porcje tokenów — *local quota leasing*)**:

```mermaid
flowchart LR
    CLI["500 000 RPS"] --> GW1["API Gateway 1<br/>(Lokalny cache tokenów<br/>+ atomowy licznik)"]
    CLI --> GW2["API Gateway 2<br/>(Lokalny cache tokenów<br/>+ atomowy licznik)"]
    GW1 -- "Pobierz paczkę np. 50 tokenów<br/>lub zsynchronizuj co 100 ms" --> RC[("Redis Cluster<br/>(skrypty Lua, globalny stan)")]
    GW2 -- "Pobierz paczkę tokenów /<br/>synchronizacja w tle" --> RC
    GW1 -- "Przepuszczony ruch" --> BE["Backend API"]
```

- **Jak to działa:** zamiast pytać Redisa przy każdym pojedynczym żądaniu, bramka Gateway pobiera z Redisa **paczkę (np. `20–50` tokenów)** dla aktywnego klienta i wydaje je lokalnie, **bez udziału sieci**. Dla małych limitów (np. `5 req/min` na login) bramka omija bufor i pyta Redisa synchronicznie.
- **Kompromis:** przy paczkach po 20–50 tokenów Redis dostaje do 20–50 razy mniej zapytań, ale limit staje się przybliżony. Błąd zależy od wariantu:
  - *paczki pobierane z góry* nie przekroczą limitu, ale tokeny mogą utknąć na bramkach. Przy limicie `100 req/s` i 50 bramkach paczka po 50 oznacza, że dwie bramki zabiorą całą pulę, a pozostałe odrzucą klienta, który limitu nie przekroczył. Paczka musi być mała wobec `limit / liczba bramek`, a niewykorzystane tokeny powinny szybko wygasać;
  - *liczenie lokalne i synchronizacja co 100 ms* nie odrzuca niesłusznie, ale między synchronizacjami przepuszcza nadmiar.

  Oba warianty nadają się do limitów rzędu tysięcy żądań na sekundę.

Skala zysku wynika z wielkości paczki: przy `500 000 RPS` paczki po `50` tokenów dają ok. `10 000` zapytań do Redisa na sekundę, a po `20` ok. `25 000`. Tak jest, gdy ruch skupia się na stosunkowo niewielu aktywnych klientach. Klient wysyłający jedno żądanie na minutę i tak wymaga osobnego zapytania, więc ten zysk trzeba potwierdzić na własnym rozkładzie ruchu.

## 4. *Fail-Open* vs *Fail-Closed* i *Multi-Tenant Fairness*

Co powinna zrobić bramka API Gateway, gdy Redis przestanie odpowiadać (timeout `50 ms`)? Zależy to od endpointu. W obu wariantach potrzebny jest circuit breaker, bo czekanie `50 ms` przy każdym żądaniu samo spowolniłoby całe API:

- **Fail-Open (przepuść ruch z lokalnym limitem awaryjnym):** dla normalnych endpointów biznesowych (`GET /products`, `POST /orders`). Lepiej chwilowo poluzować limit globalny (włączając zapasowy **lokalny limit w RAM każdej bramki**), niż odrzucić wszystkich klientów z powodu awarii Redisa.
- **Fail-Closed (odrzucaj ruch):** dla endpointów krytycznych pod kątem bezpieczeństwa lub wysokiego kosztu (np. bramka logowania chroniona przed *brute-force*, płatne wywołania drogiego zewnętrznego API/SMS/LLM).

> **Pułapka (jeden globalny limit bez *Multi-Tenant Fairness*):** jeśli chronisz backend wyłącznie globalnym limitem `10 000 RPS`, jeden wadliwy skrypt u Tenanta A wysyłający `9 500 RPS` zużyje całą pulę i sprawi, że Tenanci B–Z zaczną dostawać `429`. Ochrona przed *noisy neighbor* wymaga **hierarchii limitów**: (1) twardy sufit per tenant, (2) gwarantowana minimalna przepustowość dla każdego tenanta, (3) osobne kolejki / priorytety (ruch płatny > ruch darmowy > ruch *batch*) oraz (4) *shuffle sharding* workerów z modułu 8 części 5.

Klientowi podaj w odpowiedzi `429`, kiedy może spróbować ponownie (`Retry-After`), a dobrze napisany klient doda do tego losowe opóźnienie. Mierz też, ile żądań odrzucasz i komu, bo limit ustawiony za nisko wygląda dla klienta jak awaria.

## Ćwiczenia

W obu zadaniach pomyśl jak ktoś, kto celowo szuka luki.

1. **Atak na granicę okna (*Fixed Window*):** limit dla endpointu wynosi `100 req/min` w algorytmie *Fixed Window*. W jaki sposób klient może wysłać **`200` żądań w ciągu 2 sekund** bez otrzymania ani jednego `429`?
2. **Wybór strategii awaryjnej Redisa:** masz w API Gateway dwa endpointy: (a) `POST /v1/auth/send-sms-otp` (każdy SMS kosztuje 0,15 PLN) oraz (b) `GET /v1/catalog/search`. Jak ustawisz politykę *fail-open* vs *fail-closed* dla każdego z nich na wypadek awarii klastra Redis?

<details><summary>Rozwiązania referencyjne</summary>

1. Klient wysyła `100` żądań o `12:00:59` (mieści się w oknie `12:00`), a sekundę później o `12:01:00` — gdy licznik się zeruje — wysyła kolejne `100` żądań (mieści się w oknie `12:01`). W efekcie w 2-sekundowym oknie przechodzi `200` żądań. **Sliding Window Counter** usuwa tę lukę. **Token Bucket** o pojemności `100` przepuści naraz najwyżej ok. `100` żądań, choć w ciągu pierwszej minuty łącznie może ich przejść prawie `200`: pełny kubełek i to, co zdążyło się dolać.

   Która liczba jest właściwa, zależy od tego, co limit chroni. Jeśli zasób nie znosi serii, ustaw małą pojemność kubełka niezależnie od średniego tempa.

2. (a) `POST /v1/auth/send-sms-otp`: **`fail-closed`** (lub bardzo rygorystyczny lokalny limit awaryjny, np. 1 req/min na IP), ponieważ awaria Redisa + bot atakujący formularz SMS oznacza realny rachunek: `100 000` SMS-ów to `15 000 PLN` (*SMS pumping*). (b) `GET /v1/catalog/search`: **`fail-open` z lokalnym limitem awaryjnym w RAM bramki** (np. `limit_globalny / liczba_bramek`), aby nie zatrzymać sprzedaży podczas chwilowej awarii Redisa.

   Dla SMS-ów sam limit na IP nie wystarcza, bo boty zmieniają adresy. Dodaj limit na numer telefonu i kraj oraz dzienny budżet wydatków z alarmem, działające także przy sprawnym Redisie.

</details>

## Ściągawka

| Aspekt | Rozwiązanie |
|---|---|
| Domyślny algorytm | **Token Bucket** (kontrolowany *burst*) lub **Sliding Window Counter** |
| Atomowość w Redisie | Skrypt **Lua** w `1 RTT` (eliminuje wyścigi `GET` → `SET`) |
| Skala `> 100k RPS` | Hybryda: lokalne paczki tokenów (*quota leasing*) na bramkach + synchronizacja z Redis Cluster |
| Awaria Redisa | **`fail-open`** + lokalny limit awaryjny dla biznesu; **`fail-closed`** dla bezpieczeństwa i płatnych SMS/LLM |
| Ochrona przed *noisy neighbor* | Limity hierarchiczne (per tenant + per endpoint + priorytety), nie sam limit globalny |

## Podsumowanie

1. Dobór algorytmu (Token Bucket / Sliding Window Counter) chroni przed skokami `2×` na granicy okna, a wykonywanie logiki w skrypcie Lua Redisa usuwa wyścigi między bramkami.
2. Przy setkach tysięcy RPS trzeba ograniczyć zapytania do Redisa, trzymając paczki tokenów na bramkach. Ceną jest przybliżony limit.
3. Zaplanuj, co się stanie, gdy sam rate limiter przestanie działać (jawna polityka *fail-open*/*fail-closed* + lokalny limit zapasowy) oraz jak podzielić zasoby między klientów (*multi-tenant fairness*).

<!-- nawigacja -->

---

**Poprzedni moduł:** [2. Case Study: Czat grupowy i edytor kolaboracyjny real-time](02-czat-kolaboracja-real-time.md) · **Następny moduł:** [4. Case Study: Rozproszony magazyn klucz-wartość (KV Store)](04-rozproszony-kv-store.md) · [Spis treści](../README.md#część-6-zaawansowane-case-studies)
