---
id: "9"
title: "Performance Engineering i teoria kolejek w praktyce"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "01-fundamenty/02-wymagania-nfr.md"
  - "01-fundamenty/03-szacowanie-zasobow.md"
---

# 9. Performance Engineering i teoria kolejek w praktyce

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [2. Wymagania funkcjonalne i NFR](../01-fundamenty/02-wymagania-nfr.md), [3. Szacowanie zasobów](../01-fundamenty/03-szacowanie-zasobow.md)
- **Cele nauki:**
  1. Stosować **prawo Little'a** ($L = \lambda W$) do wymiarowania pul połączeń, wątków i limitów współbieżności.
  2. Zrozumieć **prawo Amdahla** oraz **USL (*Universal Scalability Law*)** — i wyjaśnić, dlaczego powyżej pewnego punktu dokładanie kolejnych węzłów **obniża** przepustowość systemu.
  3. Zmierzyć w praktyce efekt ***tail latency amplification*** i ograniczyć go za pomocą ***hedged requests*** (laboratorium Go) oraz uniknąć pułapki ***coordinated omission*** w testach obciążeniowych (`k6`).

---

Blisko nasycenia czas odpowiedzi rośnie dużo szybciej niż obciążenie. W najprostszym modelu kolejki system, który przy 70% obciążenia odpowiada średnio w `15 ms`, przy 90% potrzebuje `45 ms`, a przy 99% — `450 ms`. Kilka wzorów z teorii kolejek pozwala przewidzieć ten moment przed włączeniem ruchu i rozpoznać test wydajności, który pokazuje zbyt dobre wyniki.

Słownik na start: **latencja** to czas obsługi jednego żądania, **przepustowość** to liczba żądań na sekundę, a **utylizacja** to ułamek czasu, przez który zasób jest zajęty. **`p99`** to czas, którego nie przekracza 99% żądań. **Ogon** to właśnie ten pozostały, najwolniejszy procent.

Z tego bierze się typowa niespodzianka: serwis działał tygodniami przy 70% zajętości, ruch wzrósł o około 30% i czasy odpowiedzi poszły w górę kilkakrotnie, choć nikt niczego nie zmienił. Moduł daje narzędzia do policzenia potrzebnej puli połączeń, przewidzenia, kiedy dokładanie maszyn przestanie pomagać, skrócenia najwolniejszych odpowiedzi i sprawdzenia, czy test obciążeniowy mówi prawdę.

## 1. Prawo Little'a ($L = \lambda W$) i krzywa nasycenia

**Prawo Little'a** obowiązuje w każdym stabilnym systemie, czyli takim, w którym kolejka nie rośnie bez końca (niezależnie od rozkładu ruchu):

$$L = \lambda \cdot W$$

gdzie:
- **$L$** — średnia liczba żądań przetwarzanych jednocześnie w systemie (*concurrency* / *in-flight*),
- **$\lambda$** — średnia częstotliwość napływu żądań (*throughput*, np. RPS),
- **$W$** — średni czas pobytu żądania w systemie (*latency* w sekundach).

Przykład z życia: jeśli do sklepu wchodzi średnio 2 klientów na minutę i każdy spędza w nim 10 minut, to w środku jest przeciętnie 20 osób. Wzór pozwala policzyć trzecią wielkość z dwóch zmierzonych. Daje średnią, więc pulę ustawia się z zapasem na wahania.

### Szacunek na serwetce: rozmiar puli połączeń PostgreSQL

Serwis Go obsługuje $\lambda = 2\thinspace 000\text{ RPS}$, a pojedyncze zapytanie SQL trzyma połączenie z puli średnio przez $W = 0{,}010\text{ s}$ (`10 ms`):
- Średnia liczba aktywnych połączeń: $L = 2000 \times 0{,}010 = \mathbf{20}$ połączeń.
- Teraz załóżmy, że wolna migracja wydłuża czas zapytania do $W = 0{,}150\text{ s}$ (`150 ms`). Przy tym samym ruchu `2 000 RPS` potrzeba już $L = 2000 \times 0{,}150 = \mathbf{300}$ połączeń. Jeśli twoja pula ma limit `40`, obsłuży najwyżej $40 / 0{,}150 \approx 267$ zapytań na sekundę. Reszta czeka w kolejce, która rośnie bez końca, a ponowienia klientów jeszcze ją wydłużają.

Drugą regułę daje model M/M/1: jeden pracownik, losowe przyjścia i losowe czasy obsługi. Czas oczekiwania w kolejce rośnie w nim jak $\frac{\rho}{1 - \rho}$, gdzie $\rho$ to utylizacja zasobu. Przejście z $\rho = 0{,}50$ (`50%`, $\frac{0{,}5}{0{,}5} = 1$) na $\rho = 0{,}90$ (`90%`, $\frac{0{,}9}{0{,}1} = 9$) **wydłuża czekanie dziewięciokrotnie**. Dlatego krytycznych zasobów (CPU bazy, łącze, pula workerów) planuje się zwykle na `60–70%` w szczycie, a nie na 95%. Przy wielu równoległych workerach próg leży wyżej, ale kształt krzywej jest ten sam.

## 2. Prawo Amdahla i *Universal Scalability Law* (USL)

Prawo Amdahla mówi, że jeśli część pracy $\sigma$ musi wykonać się sekwencyjnie (np. globalny muteks, pojedynczy lider zapisów), to przyspieszenie przy $N$ węzłach ma górny sufit $1 / \sigma$. W systemach rozproszonych dochodzi jeszcze koszt **koordynacji i spójności między węzłami** ($\kappa$, np. synchronizacja cache'u, blokady rozproszone, replikacja kworowa).

Opisuje to **Universal Scalability Law (USL)** Neila Gunthera:

$$C(N) = \frac{N}{1 + \sigma (N - 1) + \kappa N (N - 1)}$$

- Gdy $\kappa = 0$, krzywa spłaszcza się (prawo Amdahla).
- Gdy $\kappa > 0$ (koszt komunikacji każdy-z-każdym rośnie kwadratowo jak $`N(N-1)`$), powyżej pewnej liczby węzłów $N_{\max} = \sqrt{\frac{1 - \sigma}{\kappa}}$ krzywa **zawraca w dół (*retrograde scalability*)** — **dokładanie kolejnych serwerów obniża całkowitą przepustowość systemu.**

```mermaid
flowchart LR
    N1["Małe N: wzrost niemal liniowy"] --> N2["Średnie N: spłaszczenie przez sekcję krytyczną (sigma)"]
    N2 --> N3["Duże N: spadek wydajności przez koszt koordynacji (kappa * N^2)"]
```

> **W produkcji:** jeśli w klastrze bazy danych albo mikroserwisów dołożenie maszyn *pogarsza* RPS, szukaj kosztu koordynacji $\kappa$ (wspólna blokada wiersza, masowa inwalidacja cache'u, częsta komunikacja między węzłami) i ogranicz go przez partycjonowanie / architekturę komórkową (moduł 8).

**Sekcja krytyczna** to fragment, który naraz może wykonywać tylko jeden. Parametrów $\sigma$ i $\kappa$ nie odgadniesz z kodu: mierzy się przepustowość dla kilku wielkości (np. 1, 2, 4 i 8 instancji) i dopasowuje do nich krzywą. Kilka punktów pomiarowych daje przybliżenie, więc ostrożnie z przewidywaniem daleko poza nie.

## 3. *Tail Latency Amplification* i *Hedged Requests*

W mikroserwisach jedno żądanie użytkownika często wywołuje równolegle $k$ usług lub shardów (np. $k = 5$ albo $k = 20$) i czeka na **najwolniejszą** odpowiedź. Jeśli pojedyncze wywołanie ma prawdopodobieństwo wolnego „ogona” $p = 0{,}01$ (czyli `p99`), to prawdopodobieństwo, że *co najmniej jedno* z $k$ niezależnych wywołań trafi w ogon, wynosi:

$$P(\text{wolna odpowiedź}) = 1 - (1 - p)^k$$

- Dla $k = 5$ i $p = 0{,}01$: $1 - 0{,}99^5 \approx 0{,}049$ (**4,9%**, prawie **5× częściej** — dawne `p99` staje się w przybliżeniu `p95`).
- Dla $k = 100$ i $p = 0{,}01$: $1 - 0{,}99^{100} \approx 0{,}634$ (**63,4%**) — ponad połowa użytkowników widzi latencję ogonową.

### Jak to działa: *Hedged Requests* (żądania zabezpieczające)

Aby skrócić ogon latencji dla **idempotentnych odczytów**, stosuje się **hedged requests** (opisane przez Jeffa Deana w artykule *„The Tail at Scale”*):
1. Wysyłasz zapytanie do Repliki A.
2. Jeśli odpowiedź nie wróci w czasie zbliżonym do lokalnego `p95` (np. `35 ms`), wysyłasz takie samo żądanie do Repliki B.
3. Zwracasz pierwszą odpowiedź i anulujesz drugie żądanie (`cancel()` z `context.WithCancel`).

**Hedging** to po angielsku zabezpieczanie się. Działa, bo dwie repliki rzadko są wolne w tym samym momencie. Próg ustala wymianę: niższy mocniej skraca ogon, ale częściej wysyła drugie żądanie. **Token bucket** z laboratorium poniżej to licznik żetonów, który dopuszcza dodatkową pracę tylko w proporcji do zwykłego ruchu.

### Laboratorium praktyczne: *Hedged Requests* w Go

Kod eksperymentu jest w [lab/01-hedged-requests/main.go](lab/01-hedged-requests/main.go). Symuluje `400` żądań z `fan-out = 5`, gdzie każdy pojedynczy shard ma `p99` w okolicach `200–280 ms`. Trzeci przebieg pokazuje klaster, w którym wolne są wszystkie odpowiedzi. Dodatkowy ruch ogranicza *token bucket*: każde zwykłe wywołanie dokłada `0,1` żetonu, a drugie żądanie zużywa cały żeton, więc hedging doda najwyżej ok. `10%`. Polecenia uruchamiaj z katalogu tej części (`05-glebokie-systemy-rozproszone/`).

```console
$ nix-shell -p go --run "go run lab/01-hedged-requests/main.go"
```

Wynik jednego uruchomienia (wartości są losowe):

```text
Bez hedgingu (fan-out=5):       p50=24ms  p95=223ms  p99=271ms  RPC=2000
Z hedgingiem po 35ms (fan-out=5): p50=24ms  p95=56ms  p99=60ms  RPC=2111 (+5.5% ruchu)
Cały klaster wolny, z hedgingiem: p99=280ms  RPC=2200 (+10.0% ruchu)
```

**Kosztem `+5,5%` dodatkowych wywołań** `p99` spadło ponad **4-krotnie** (z `271 ms` do `60 ms`). Do `p95` bez hedgingu nie przywiązuj wagi. Szansa trafienia na wolny shard wynosi tu 4,9%, więc `p95` leży dokładnie na granicy ogona: w kolejnych uruchomieniach wychodziło też ok. `80 ms`. `p99` było w każdym z nich podobne.

> **Pułapka (hedging pod przeciążeniem):** *hedged requests* pomagają, gdy spowolnienia są losowe i dotyczą jednej repliki (pauza GC, chwilowe obciążenie dysku). Jeśli cały klaster jest przeciążony, hedging **dokłada mu ruchu** i niczego nie przyspiesza. Bez budżetu trzeci przebieg wysłałby `4000` wywołań zamiast `2200`, bo próg 35 ms przekracza każde. Dlatego także w produkcji ustaw budżet hedgingu (np. **maks. `5–10%` dodatkowego ruchu**).

## 4. Pułapka *Coordinated Omission* w testach obciążeniowych (`k6`)

Wiele testów wydajności korzysta z **modelu zamkniętego (*closed-loop*)**: uruchamiasz np. `5` wirtualnych użytkowników (`vus: 5`), z których każdy w pętli wysyła żądanie, **czeka na odpowiedź**, i dopiero potem wysyła kolejne.

Dlaczego to fałszuje `p99`? Załóżmy, że serwer co `2 sekundy` zawiesza się na `400 ms` (np. pauza GC lub blokada checkpointu). Podczas tej 400-milisekundowej pauzy wirtualny użytkownik w modelu zamkniętym czeka na swoją jedną odpowiedź i **nie wysyła nowych żądań**. W prawdziwym ruchu w tym czasie przyszłyby dziesiątki kolejnych osób i każda by czekała, a w pomiarze ich nie ma. To zjawisko Gil Tene nazwał **Coordinated Omission**.

**Test obciążeniowy** ma odpowiedzieć, co zobaczą użytkownicy przy danym ruchu. Ludzie z internetu przychodzą niezależnie od tego, czy serwer właśnie odpowiada, i to jest **model otwarty**. `k6` to narzędzie do takich testów, a **VU** (*virtual user*) to jeden symulowany użytkownik.

### Laboratorium praktyczne: *closed-loop* vs `constant-arrival-rate` w `k6`

W katalogu [lab/02-coordinated-omission/](lab/02-coordinated-omission/server.go) jest prosty serwer Go (`server.go`, obsługa żądania `10 ms`, pauza `400 ms` co `2 s`) oraz dwa scenariusze `k6`:
- błędny [closed_loop.js](lab/02-coordinated-omission/closed_loop.js) (`vus: 5`),
- poprawny [open_loop.js](lab/02-coordinated-omission/open_loop.js) (`executor: 'constant-arrival-rate'`, `200 RPS` niezależnie od opóźnień serwera).

Uruchomienie testów (przez `nix-shell -p go k6`):

```console
$ go build -o /tmp/k6srv lab/02-coordinated-omission/server.go && /tmp/k6srv &
$ k6 run --summary-trend-stats="med,p(90),p(95),p(99),max" lab/02-coordinated-omission/closed_loop.js
$ k6 run --summary-trend-stats="med,p(90),p(95),p(99),max" lab/02-coordinated-omission/open_loop.js
```

Wyniki na tym samym serwerze (w obu przebiegach bez błędów):

```text
--- closed_loop.js (344 RPS, 5 VU — ZFAŁSZOWANY przez coordinated omission!) ---
http_req_duration: med=11.5ms  p(90)=11.91ms p(95)=12.15ms p(99)=18.26ms  max=413.97ms

--- open_loop.js (197 RPS, constant-arrival-rate — PRAWDZIWY obraz!) ---
http_req_duration: med=10.48ms p(90)=222.18ms p(95)=322.02ms p(99)=400.84ms max=417.91ms
```

Test `closed_loop.js` wysłał **więcej** żądań (`344` wobec `197 RPS`), a pokazał **`p99 = 18,26 ms`**, bo podczas każdej pauzy czekało tylko 5 żądań. W modelu otwartym (`constant-arrival-rate`) pauza trwająca 400 ms co 2 s dotyka ok. 20% żądań i to widać: **`p90 = 222 ms`**, **`p99 = 400,84 ms`** (ponad **20× więcej**). Model zamknięty nie zawsze jest zły. Pasuje tam, gdzie liczba klientów jest stała i każdy czeka na odpowiedź, np. przy puli workerów.

Kolejność pracy nad wydajnością: najpierw cel (np. `p99` przy danym RPS), potem pomiar, profil i dopiero zmiana jednej rzeczy naraz. W testach otwartych pilnuj, czy generator sam nadąża: `k6` raportuje wtedy `dropped_iterations`, a niezerowa wartość oznacza, że zadany ruch nie został wysłany.

## Ćwiczenia

W pierwszym zadaniu zacznij od jednostek, w drugim od pytania, co się stanie, gdy wykonają się oba żądania.

1. **Wymiarowanie puli workerów prawem Little'a:** serwis generowania faktur PDF ma w szczycie `50 RPS`, a wygenerowanie jednego PDF-a trwa średnio `240 ms`. Ile minimalnie równoległych workerów potrzebujesz, żeby kolejka nie rosła w nieskończoność, a ile ustawisz w produkcji?
2. **Kiedy *hedged requests* są zabronione:** czy możesz zastosować *hedged requests* (wysyłanie dublującego żądania po `35 ms`) dla endpointu `POST /api/v1/transfers` przelewającego pieniądze bez klucza idempotencji? A dla `GET /api/v1/catalog/products`?

<details><summary>Rozwiązania referencyjne</summary>

1. Z prawa Little'a: $L = \lambda \cdot W = 50 \times 0{,}240 = \mathbf{12}$ równoległych workerów przy 100% utylizacji (czyli na granicy, na której kolejka rośnie bez końca). Przy obciążeniu ok. `60%`, z zapasem na chwilowe piki, wychodzi **`20` workerów**, do tego limit długości kolejki i odrzucanie nadmiaru. Generowanie PDF zużywa głównie CPU, więc `20` workerów pomoże tylko wtedy, gdy jest dla nich tyle rdzeni.

   Jeśli rdzeni jest mniej niż workerów, czas jednego PDF-a się wydłuży i założone `W = 240 ms` przestanie być prawdziwe. Wtedy potrzebne są dodatkowe instancje, a nie większa pula.

2. Dla `POST /api/v1/transfers` bez idempotencji **nie** — dwa równoległe wywołania mogą oba przejść i **podwójnie obciążyć konto**. *Hedged requests* stosuje się dla **odczytów (`GET`)** lub operacji idempotentnych, gdzie drugie wywołanie nie powoduje efektów ubocznych. Dla `GET /api/v1/catalog/products` (z globalnym limitem budżetu hedgingu, np. maks. 5% ruchu) *hedging* można zastosować.

   Sama metoda HTTP nie wystarcza jako kryterium: `GET`, który coś zapisuje lub nalicza opłatę, też się nie nadaje, a `POST` z kluczem idempotencji poprawnie obsłużonym po stronie serwera może się nadawać.

</details>

## Ściągawka

| Narzędzie / prawo | Wzór / zasada | Zastosowanie praktyczne |
|---|---|---|
| **Prawo Little'a** | $L = \lambda W$ | Dobór rozmiaru puli połączeń, workerów i limitów *in-flight* |
| **USL** | $C(N) = \frac{N}{1 + \sigma(N-1) + \kappa N(N-1)}$ | Diagnoza spadku wydajności po dołożeniu węzłów ($\kappa$ = koszt koordynacji) |
| **Tail Latency Amplification** | $1 - (1 - p)^k$ | Ograniczaj szerokość *fan-out* lub stosuj *hedged requests* |
| **Hedged Requests** | Drugie żądanie po progu ~`p95` + limit budżetu `5%` | Krótsze `p99` odczytów kosztem kilku procent dodatkowego ruchu |
| **Testy `k6`** | `executor: 'constant-arrival-rate'` | Eliminuje *coordinated omission* i pokazuje `p95`/`p99` takie, jakie widzą użytkownicy |

## Podsumowanie

1. Prawo Little'a ($L = \lambda W$) opisuje zależność między ruchem, latencją a wymaganą współbieżnością; powyżej `70–80%` utylizacji czas oczekiwania rośnie gwałtownie.
2. *Universal Scalability Law* wyjaśnia, że koszt koordynacji między węzłami ($\kappa$) może sprawić, iż większy klaster będzie wolniejszy od mniejszego.
3. W testach obciążeniowych dla publicznych API używaj modelu otwartego (`constant-arrival-rate` w `k6`), bo testy ze stałą liczbą VU ukrywają pauzy serwera (*coordinated omission*).

<!-- nawigacja -->

---

**Poprzedni moduł:** [8. Skala globalna: Multi-Region i *Cell-Based Architecture*](08-multi-region-cell-architecture.md) · **Następny moduł:** [10. Chaos Engineering, symulacja deterministyczna i TLA+](10-chaos-engineering-weryfikacja.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
