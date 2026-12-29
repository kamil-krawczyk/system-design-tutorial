---
id: "6"
title: "Load balancing i service discovery"
difficulty: "intermediate"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/05-skalowanie-stateless.md"
---

# 6. Load balancing i *service discovery*

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [5. Skalowanie pionowe vs poziome i stateless services](05-skalowanie-stateless.md)
- **Cele nauki:**
  1. Wskazać miejsca w systemie, w których rozkłada się ruch, i to, co każde z nich widzi.
  2. Dobierać **algorytm** rozdzielania i rozumieć, dlaczego *round robin* zawodzi przy jednej wolnej instancji.
  3. Konfigurować **sprawdzanie zdrowia** (*health checks*) tak, aby wdrożenie i awaria instancji nie były widoczne dla użytkownika.
  4. Wyjaśnić, jak serwisy znajdują się nawzajem (**service discovery**) przez konfigurację, DNS, rejestr i Kubernetesa.

---

Poprzedni moduł skończył się na trzech instancjach serwisu i pudełku „Load Balancer” przed nimi. W tym pudełku kryje się kilka decyzji. Której instancji wysłać następne żądanie, gdy jedna z nich nagle zwolniła? Skąd wiadomo, że instancja umarła, zanim dowie się o tym użytkownik? A gdy instancji jest raz trzy, raz trzydzieści, bo skalują się automatycznie, kto trzyma ich aktualną listę?

Źle ustawione rozdzielanie ruchu daje objawy, które trudno skojarzyć z balancerem: co czwarte żądanie jest wolne, po wdrożeniu przez minutę sypią się błędy `502`, nowe instancje stoją bezczynnie, a stare się duszą.

Moduł odpowiada na te pytania po kolei. Najpierw pokazuje, w których miejscach ruch w ogóle się dzieli, potem jak wybierać instancję i jak rozpoznać, że któraś nie nadaje się do pracy. Na końcu są dwa problemy wokół samego balancera: jego awaria i długie połączenia, a między nimi to, skąd bierze się aktualna lista adresów.

## 1. Gdzie rozkłada się ruch

W typowym systemie ruch jest dzielony więcej niż raz, bo żadne pojedyncze miejsce nie załatwia wszystkiego. Kierowanie pasażerów do bliższej serwerowni dzieje się, zanim powstanie jakiekolwiek połączenie, a decyzja, która instancja obsłuży `GET /departures`, wymaga odczytania samego żądania. Kolejne poziomy wyglądają tak:

```mermaid
flowchart LR
    U["Klient"] -- "1. DNS: który adres?" --> D["DNS"]
    U -- "2. połączenie" --> L4["Balancer L4<br/>(adresy i porty)"]
    L4 --> L7a["Balancer L7 (HTTP)"]
    L4 --> L7b["Balancer L7 (HTTP)"]
    L7a --> A1["api-1"]
    L7a --> A2["api-2"]
    L7b --> A2
    A2 -- "3. wywołanie wewnętrzne" --> B["serwis cen<br/>(kilka instancji)"]
```

1. **DNS** może zwrócić różne adresy różnym klientom, np. adres bliższej serwerowni. To rozdzielanie bardzo zgrubne: odpowiedzi są buforowane, więc na zmianę trzeba czekać.
2. **Balancer L4** przekazuje połączenia TCP, patrząc tylko na adresy i porty. Jest szybki i prosty.
3. **Balancer L7** rozumie HTTP, więc dzieli pojedyncze **żądania**, kieruje po ścieżce, ponawia i mierzy czasy odpowiedzi.
4. **Wywołania między serwisami** też trzeba rozdzielić: przez osobny balancer albo przez samego klienta, o czym mówi sekcja 6.

Mały system potrzebuje z tego jednego elementu: reverse proxy L7 (Caddy, nginx, Envoy, HAProxy) przed kilkoma instancjami. Reszta pojawia się wraz z ruchem i wymaganiami dostępności.

## 2. Algorytmy: komu wysłać następne żądanie

**Algorytm** (w konfiguracjach: *policy*) wybiera instancję z listy zdrowych.

| Algorytm | Jak wybiera | Kiedy pasuje |
|---|---|---|
| ***Round robin*** | Po kolei: 1, 2, 3, 1, 2, 3 | Identyczne instancje i żądania o podobnym koszcie |
| Ważony *round robin* | Po kolei, ale mocniejsza instancja dostaje więcej | Różne rozmiary maszyn, stopniowe wdrożenie |
| Losowy | Losuje | Prosty, gdy balancerów jest wiele i nie mają wspólnego stanu |
| ***Least requests* / *least connections*** | Instancja z najmniejszą liczbą żądań (połączeń) w toku | Żądania o bardzo różnym czasie, instancje o zmiennej wydajności |
| ***Power of two choices*** | Losuje dwie, bierze mniej obciążoną | Duże pule: prawie tak dobry jak *least requests*, bez przeglądania wszystkich |
| Hashowanie (po adresie, nagłówku, kluczu) | Ten sam klucz zawsze na tę samą instancję | Cache w pamięci instancji, sesje przywiązane do serwera |

### Dlaczego *round robin* bywa zły: eksperyment

Załóżmy cztery instancje. Każda obsługuje naraz cztery żądania. Trzy odpowiadają w `10 ms`, czwarta zwolniła do `100 ms`, np. trafiła na przeciążoną maszynę. Przychodzi `500` żądań na sekundę.

Wolna instancja obsłuży `4 / 0,1 s = 40` żądań na sekundę. *Round robin* wysyła jej jedną czwartą ruchu, czyli `125`. Kolejka przed nią rośnie o `85` żądań na sekundę i nie ma końca. Poniższy program symuluje to w jednym procesie. Instancja to kanał o pojemności 4, który działa jak cztery okienka, a licznik `wToku` mówi balancerowi, ile żądań na niej czeka:

```go
// instancja obsługuje naraz najwyżej 4 żądania, pozostałe czekają w kolejce.
type instancja struct {
	czas    time.Duration // czas obsługi jednego żądania
	sloty   chan struct{}
	wToku   atomic.Int64 // żądania obsługiwane i czekające
	przyjal atomic.Int64
}
```

Dwa algorytmy korzystające z tego licznika mają po kilka linii. `dwaLosowe` wybiera dwie **różne** instancje: druga pozycja to pierwsza przesunięta o losową, niezerową liczbę miejsc.

```go
// dwaLosowe wybiera dwie różne instancje i bierze mniej obciążoną.
func dwaLosowe(pula []*instancja, _ int) *instancja {
	a := rand.IntN(len(pula))
	b := (a + 1 + rand.IntN(len(pula)-1)) % len(pula)
	if pula[b].wToku.Load() < pula[a].wToku.Load() {
		return pula[b]
	}
	return pula[a]
}
```

<details><summary>Pełny program: <code>main.go</code></summary>

```go
// plik: main.go
package main

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// instancja obsługuje naraz najwyżej 4 żądania, pozostałe czekają w kolejce.
type instancja struct {
	czas    time.Duration // czas obsługi jednego żądania
	sloty   chan struct{}
	wToku   atomic.Int64 // żądania obsługiwane i czekające
	przyjal atomic.Int64
}

func (i *instancja) obsluz() {
	i.przyjal.Add(1)
	i.sloty <- struct{}{}
	time.Sleep(i.czas)
	<-i.sloty
}

type algorytm func(pula []*instancja, numer int) *instancja

func roundRobin(pula []*instancja, numer int) *instancja {
	return pula[numer%len(pula)]
}

func losowo(pula []*instancja, _ int) *instancja {
	return pula[rand.IntN(len(pula))]
}

// najmniejObciazona przegląda całą pulę; start od losowego miejsca rozstrzyga remisy.
func najmniejObciazona(pula []*instancja, _ int) *instancja {
	start := rand.IntN(len(pula))
	naj := pula[start]
	for k := 1; k < len(pula); k++ {
		if i := pula[(start+k)%len(pula)]; i.wToku.Load() < naj.wToku.Load() {
			naj = i
		}
	}
	return naj
}

// dwaLosowe wybiera dwie różne instancje i bierze mniej obciążoną.
func dwaLosowe(pula []*instancja, _ int) *instancja {
	a := rand.IntN(len(pula))
	b := (a + 1 + rand.IntN(len(pula)-1)) % len(pula)
	if pula[b].wToku.Load() < pula[a].wToku.Load() {
		return pula[b]
	}
	return pula[a]
}

func zmierz(nazwa string, wybierz algorytm) {
	// Trzy zdrowe instancje po 10 ms i jedna, która zwolniła do 100 ms.
	var pula []*instancja
	for _, ms := range []int{10, 10, 10, 100} {
		pula = append(pula, &instancja{czas: time.Duration(ms) * time.Millisecond, sloty: make(chan struct{}, 4)})
	}

	const n = 2000
	czasy := make([]time.Duration, n)
	var wg sync.WaitGroup
	tik := time.NewTicker(2 * time.Millisecond) // 500 żądań na sekundę
	defer tik.Stop()

	for numer := range n {
		<-tik.C
		i := wybierz(pula, numer)
		i.wToku.Add(1)
		start := time.Now()
		wg.Go(func() {
			i.obsluz()
			i.wToku.Add(-1)
			czasy[numer] = time.Since(start)
		})
	}
	wg.Wait()

	slices.Sort(czasy)
	fmt.Printf("%-18s p50=%-6v p99=%-8v wolna instancja dostała %4.1f%% żądań\n",
		nazwa,
		czasy[n/2].Round(time.Millisecond),
		czasy[n*99/100].Round(time.Millisecond),
		100*float64(pula[3].przyjal.Load())/n)
}

func main() {
	zmierz("round robin", roundRobin)
	zmierz("losowo", losowo)
	zmierz("least requests", najmniejObciazona)
	zmierz("dwa losowe", dwaLosowe)
}
```

</details>

```text
// Przykładowe wyjście (zależy od maszyny):
round robin        p50=10ms   p99=8.403s   wolna instancja dostała 25.0% żądań
losowo             p50=10ms   p99=8.333s   wolna instancja dostała 24.8% żądań
least requests     p50=10ms   p99=100ms    wolna instancja dostała  3.9% żądań
dwa losowe         p50=10ms   p99=100ms    wolna instancja dostała  6.0% żądań
```

Mediana (`p50`) jest wszędzie taka sama, więc średni wykres nie pokazałby problemu. Różnica siedzi w ogonie: przy *round robin* jedno żądanie na sto czeka ponad **8 sekund**, przy wyborze według obciążenia `100 ms`, czyli tyle, ile trwa obsługa na wolnej instancji. *Least requests* sam zauważył, że na wolnej instancji zbierają się żądania, i przestał jej dokładać. Nikt nie musiał mu mówić, że zwolniła.

„Dwa losowe” osiąga prawie to samo, patrząc na dwie instancje zamiast wszystkich. Przy setkach instancji i wielu niezależnych balancerach ma jeszcze jedną zaletę: nie rzucają się wszystkie jednocześnie na tę samą, chwilowo najmniej zajętą.

W praktyce ustawia się to jedną linią: `lb_policy least_conn` lub `random_choose 2` w Caddy, `least_conn` w nginx, `LEAST_REQUEST` w Envoy (domyślnie właśnie wybór z dwóch). Sprawdź domyślną wartość swojego balancera, bo bywa różna: nginx domyślnie używa *round robin*, a Caddy wyboru losowego.

> **Pułapka (instancja, która szybko zwraca błędy):** dla *least requests* instancja odpowiadająca błędem `500` w 1 ms wygląda na najmniej obciążoną i dostaje **więcej** ruchu. Algorytm musi iść w parze ze sprawdzaniem zdrowia opartym także na błędach.

## 3. Sprawdzanie zdrowia: kto w ogóle dostaje ruch

Balancer musi wiedzieć, które instancje nadają się do pracy. Ma na to dwa sposoby:

- **Aktywne sprawdzanie** (*active health check*): co chwilę sam odpytuje adres, np. `/readyz`. Wykrywa problem, zanim trafi tam prawdziwe żądanie.
- **Pasywne** (*passive*, w Envoy *outlier detection*): obserwuje prawdziwy ruch i odsuwa instancję, która seryjnie zwraca błędy lub przekracza czas. Widzi to, czego nie widzi proste `/readyz`.

Dobrze mieć oba. Do tego dwa progi: ile nieudanych prób wyłącza instancję i ile udanych ją przywraca. Jedna porażka nie powinna wyrzucać instancji (zgubiony pakiet), a jeden sukces jej przywracać (instancja „mrugająca”).

### Przykład: trzy instancje za Caddy

Serwis w Go ma `/readyz` i po sygnale `SIGTERM` zamyka się w trzech krokach: ogłasza, że nie jest gotowy, czeka, aż balancer to zauważy, i dopiero wtedy kończy żądania w toku.

```go
<-ctx.Done()
log.Printf("%s: koniec przyjmowania nowego ruchu", nazwa)
zamykanie.Store(true)       // /readyz zaczyna zwracać 503
time.Sleep(3 * time.Second) // czas, żeby balancer to zauważył

koniec, anuluj := context.WithTimeout(context.Background(), 10*time.Second)
defer anuluj()
if err := srv.Shutdown(koniec); err != nil { // dokończ żądania w toku
	log.Fatal(err)
}
```

<details><summary>Pełny plik: <code>api.go</code></summary>

```go
// plik: api.go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"
)

func main() {
	nazwa, adres := os.Args[1], os.Args[2]
	var zamykanie atomic.Bool

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if zamykanie.Load() {
			http.Error(w, "zamykanie", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, nazwa)
	})

	srv := &http.Server{Addr: adres, Handler: mux, ReadHeaderTimeout: 5 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	<-ctx.Done()
	log.Printf("%s: koniec przyjmowania nowego ruchu", nazwa)
	zamykanie.Store(true)       // /readyz zaczyna zwracać 503
	time.Sleep(3 * time.Second) // czas, żeby balancer to zauważył

	koniec, anuluj := context.WithTimeout(context.Background(), 10*time.Second)
	defer anuluj()
	if err := srv.Shutdown(koniec); err != nil { // dokończ żądania w toku
		log.Fatal(err)
	}
	log.Printf("%s: zamknięte", nazwa)
}
```

</details>

Konfiguracja balancera, zapisana jako `Caddyfile`:

```text
{
	admin off
}

:8080 {
	reverse_proxy 127.0.0.1:9001 127.0.0.1:9002 127.0.0.1:9003 {
		lb_policy round_robin
		lb_try_duration 2s

		health_uri /readyz
		health_interval 1s
		health_timeout 500ms
		health_fails 2
		health_passes 2
	}
}
```

Sprawdzanie co sekundę z progiem dwóch porażek oznacza, że balancer zauważa zmianę po `1–2 s`. Dlatego serwis czeka `3 s`. `lb_try_duration` pozwala ponowić próbę na innej instancji przez maksymalnie dwie sekundy, gdy z wybraną nie da się połączyć.

Uruchom trzy instancje i Caddy, każde w osobnym terminalu:

```bash
go build -o api api.go
./api api-1 127.0.0.1:9001
./api api-2 127.0.0.1:9002
./api api-3 127.0.0.1:9003
caddy run --config Caddyfile --adapter caddyfile
```

```bash
for i in $(seq 1 30); do curl -s http://127.0.0.1:8080/; done | sort | uniq -c
```

```text
// Oczekiwane wyjście:
  10 api-1
  10 api-2
  10 api-3
```

Teraz zamknij `api-2` w trakcie, gdy inny terminal wysyła żądanie co 50 ms (`Ctrl+C` wysyła `SIGINT`, który program traktuje tak samo jak `SIGTERM`). W sprawdzonym przebiegu **każda ze 100 odpowiedzi miała kod `200`**, a kolejne 30 żądań rozłożyło się po 15 na `api-1` i `api-3`.

Potem zabij `api-3` przez `kill -9`, czyli bez żadnego sprzątania. Kolejne 30 żądań nadal dostaje `200`: balancer nie może nawiązać połączenia, ponawia na zdrowej instancji, a po dwóch nieudanych sprawdzeniach przestaje próbować. Inaczej jest z żądaniami, które `api-3` miała **w trakcie obsługi** w chwili śmierci. `GET` Caddy przy tej konfiguracji powtórzy na innej instancji, ale np. `POST` skończyłby się błędem `502`: balancer nie wie, czy operacja się wykonała, więc nie może jej bezpiecznie powtórzyć.

> **Pułapka (wszystkie instancje „niezdrowe” naraz):** jeśli `/readyz` sprawdza wspólną bazę, jej 10-sekundowy kłopot wyłącza **wszystkie** instancje i balancer nie ma dokąd wysłać ruchu, także takiego, który bazy nie potrzebuje. Część balancerów ma na to bezpiecznik: Envoy, gdy zdrowych jest mniej niż domyślna połowa, rozsyła ruch do wszystkich (*panic threshold*).

### Świeża instancja i powolny start

Nowo uruchomiona instancja ma puste cache i puste pule połączeń. *Least requests* widzi zero żądań w toku i kieruje do niej lawinę, zanim zdąży się rozgrzać. Część balancerów (np. HAProxy i Envoy) ma na to *slow start*: przez ustalony czas stopniowo zwiększają udział nowej instancji.

## 4. Przywiązanie do instancji i hashowanie

***Sticky session*** (przywiązanie sesji) to reguła: ten sam użytkownik trafia zawsze na tę samą instancję, rozpoznany po ciasteczku lub adresie IP. Poprzedni moduł odradzał jej jako sposobu na trzymanie sesji w pamięci, bo restart instancji i tak je kasuje, a ruch rozkłada się nierówno (jeden użytkownik może generować sto razy więcej żądań niż inny).

Hashowanie ma za to dobre zastosowanie tam, gdzie przywiązanie **przyspiesza, ale nie jest wymagane**. Jeśli każda instancja trzyma w pamięci cache tablic przystankowych, to hashowanie po kodzie przystanku sprawia, że każda instancja buforuje inny zestaw, a trafień jest więcej. Po śmierci instancji jej przystanki przejmują inne i tylko przez chwilę liczą je od nowa.

Zwykłe `hash(klucz) % N` ma tu wadę: zmiana `N` przesuwa prawie wszystkie klucze na inne instancje i cały cache jest naraz pusty. ***Consistent hashing*** przesuwa tylko około `1/N` kluczy. Mechanizm opisuje studium rozproszonego magazynu klucz-wartość w części 6, a w konfiguracji balancera jest to gotowa opcja (np. `hash ... consistent` w nginx, `RING_HASH` i `MAGLEV` w Envoy).

## 5. Balancer też może paść

Jeden balancer przed trzema instancjami to nadal pojedynczy punkt awarii. Typowe rozwiązania:

- **Para aktywny–pasywny z pływającym adresem** (VIP, np. `keepalived`): zapasowy przejmuje adres IP, gdy główny milknie. Typowe we własnej serwerowni.
- **Kilka balancerów i kilka rekordów DNS:** klient dostaje listę adresów. Przełączenie zależy od tego, czy klient spróbuje następnego.
- **Balancer zarządzany w chmurze:** dostawca sam utrzymuje wiele instancji za jednym adresem.
- **Anycast:** ten sam adres IP ogłaszany z wielu miejsc, opisany w module o sieci w części 5.

Balancer jest też miejscem, w którym łatwo przesadzić z **ponowieniami**. Ponawiaj tylko żądania idempotentne (`GET`) i tylko raz, inaczej przy przeciążeniu balancer sam mnoży ruch. Ustaw też limit czasu na odpowiedź instancji: bez niego zawieszona instancja trzyma połączenia bez końca.

Żadne z tych rozwiązań nie przełącza się niezauważalnie. Połączenia, które szły przez martwy balancer, zwykle się urywają, więc klient i tak musi umieć ponowić żądanie. Przełączenie warto też przećwiczyć: zapasowy balancer z nieaktualną konfiguracją albo wygasłym certyfikatem wyjdzie na jaw dopiero wtedy, gdy będzie potrzebny.

## 6. *Service discovery*: jak serwisy się znajdują

Przy trzech stałych maszynach listę adresów można wpisać do konfiguracji. Gdy instancje powstają i znikają przy każdym wdrożeniu i skalowaniu, lista musi aktualizować się sama. ***Service discovery*** (wykrywanie usług) to mechanizm, który na pytanie „gdzie jest serwis cen?” zwraca aktualne adresy.

Potrzebne są trzy rzeczy: **rejestracja** (instancja lub platforma mówi „jestem”), **usuwanie** martwych wpisów i **odczyt** listy przez tego, kto wywołuje.

| Sposób | Jak działa | Mocne strony | Słabe strony |
|---|---|---|---|
| **Statyczna konfiguracja** | Adresy w pliku lub zmiennych środowiskowych | Najprostsze, łatwe do zrozumienia przy awarii | Każda zmiana wymaga przeładowania |
| **DNS** | Nazwa `ceny.wewnetrzne` zwraca listę adresów (rekordy `A`/`AAAA`, a `SRV` także porty) | Rozumie go każdy klient | Bufory i TTL opóźniają zmiany; DNS sam nie wie, czy instancja żyje |
| **Rejestr** (Consul, etcd) | Instancja rejestruje się i odnawia wpis; klient pyta rejestr lub obserwuje zmiany | Szybkie aktualizacje, dane o zdrowiu i wersji | Kolejny system do utrzymania, który sam musi być wysoko dostępny |
| **Platforma** (Kubernetes) | Nazwa usługi wskazuje aktualne, gotowe instancje; listę prowadzi platforma | Nic nie dopisujesz w aplikacji | Działa w obrębie platformy |

W rejestrze wpis ma **czas życia**: instancja, która przestała go odnawiać, znika z listy. Bez tego po `kill -9` martwy adres wisiałby w nim bez końca.

### Kto wybiera instancję: serwer czy klient

```mermaid
flowchart TB
    subgraph S["Wykrywanie po stronie serwera"]
        C1["klient"] --> P["balancer"] --> I1["instancja"]
        P -. "lista instancji" .- R1["rejestr"]
    end
    subgraph K["Wykrywanie po stronie klienta"]
        C2["klient z biblioteką"] --> I2["instancja"]
        C2 -. "lista instancji" .- R2["rejestr"]
    end
```

Po stronie **serwera** klient zna jeden adres, a balancer resztę. Kod klienta jest prosty, ale balancer to dodatkowy skok i element do utrzymania. Po stronie **klienta** biblioteka pobiera listę i sama wybiera (algorytmami z sekcji 2). Znika skok, ale każdy język i serwis potrzebuje tej samej logiki w tej samej wersji.

### Kubernetes w skrócie

`Service` w Kubernetesie dostaje stałą nazwę DNS i wirtualny adres. Ruch na ten adres system rozdziela na **gotowe** pody (te, którym przechodzi sonda *readiness*, odpowiednik `/readyz`), na poziomie połączeń, czyli L4. Wariant bez wirtualnego adresu (*headless*) zwraca w DNS adresy samych podów i zostawia wybór klientowi. Szczegóły należą do tutorialu o Kubernetesie.

### *Service mesh*

***Service mesh*** (np. Istio, Linkerd) w klasycznym wariancie stawia obok każdej instancji małe proxy, przez które idzie cały jej ruch (Istio ma też tryb *ambient* bez takich proxy przy instancjach). Proxy robią discovery, balansowanie L7, mTLS, ponowienia i metryki bez zmian w kodzie. Ceną są dodatkowe procesy zużywające pamięć, dodatkowe milisekundy na każdym wywołaniu i nowa, złożona warstwa do diagnozowania. Ma sens przy wielu serwisach w różnych językach. Przy kilku serwisach w Go biblioteka i jeden reverse proxy są tańsze w utrzymaniu.

## 7. Długie połączenia psują równy podział

HTTP/2 i gRPC otwierają jedno połączenie i przez nie przesyłają tysiące żądań. Balancer L4 wybiera instancję **raz**, przy otwarciu połączenia. Skutek: jeden intensywny klient obciąża jedną instancję, a dołożone instancje nie dostają nic, bo nikt nie otwiera nowych połączeń.

Trzy wyjścia:

1. **Balancer L7**, który rozumie HTTP/2 i rozdziela pojedyncze żądania.
2. **Balansowanie po stronie klienta:** klient gRPC z listą adresów (np. z usługi *headless*) i polityką `round_robin` utrzymuje połączenie do każdej instancji. Uwaga: klient gRPC w Go nie odpytuje DNS cyklicznie (nazwę rozwiązuje ponownie dopiero np. po zerwaniu połączenia), więc żeby zauważył dołożone instancje, potrzebne jest też wyjście trzecie.
3. **Ograniczenie życia połączenia:** serwer po pewnym czasie prosi o nawiązanie nowego (w Go-gRPC parametr `MaxConnectionAge`), więc ruch co jakiś czas rozkłada się na nowo.

Ten sam mechanizm dotyczy puli w `http.Client` i zmian w DNS: dopóki stare połączenia są używane, nowy adres w DNS nikogo nie obchodzi. WebSocket ma to w najostrzejszej formie, bo połączenie żyje godzinami. Po wdrożeniu instancja po instancji ostatnia uruchomiona ma prawie zero połączeń, dopóki klienci sami się nie przełączą.

## Ćwiczenia

W każdym zadaniu ustal najpierw, w którym miejscu zapada decyzja o wyborze instancji i jakie ma do niej dane.

1. **Co czwarte żądanie wolne:** serwis raportów ma cztery instancje za balancerem *round robin*. `p50` wynosi `40 ms`, a `p99` skoczyło do `6 s`. Jedna maszyna ma pełny dysk i logowanie na niej się ślimaczy. Jakie dwie zmiany w konfiguracji ograniczą szkodę, zanim ktoś naprawi dysk?
2. **Błędy po wdrożeniu:** przy każdym wdrożeniu przez kilka sekund pojawiają się odpowiedzi `502`. Serwis po `SIGTERM` od razu woła `srv.Shutdown`. Balancer sprawdza `/readyz` co `5 s` i wyłącza instancję po trzech porażkach. Dlaczego występują błędy i co zmienisz?
3. **Nowe instancje stoją:** po zwiększeniu liczby instancji serwera gRPC z 3 do 6 trzy nowe mają zerowy ruch. Balancer to L4. Wyjaśnij dlaczego i zaproponuj rozwiązanie.

<details><summary>Rozwiązania referencyjne</summary>

1. Zmienić algorytm na *least requests* (lub wybór z dwóch), żeby wolna instancja przestała dostawać równy udział, oraz włączyć pasywne sprawdzanie zdrowia z progiem czasu odpowiedzi, które odsunie ją całkiem. Samo aktywne `/readyz` pewnie by tu nie pomogło: instancja odpowiada na nie poprawnie, tylko prawdziwe żądania są wolne.

2. `Shutdown` natychmiast zamyka nasłuchujące gniazdo, a balancer dowiaduje się o tym dopiero po `3 × 5 = 15 s`. W tym czasie wysyła żądania na zamknięty port. Po `SIGTERM` serwis powinien najpierw zwracać `503` na `/readyz`, nadal obsługując ruch, odczekać dłużej niż czas wykrycia (tu ponad `15 s`) i dopiero potem wołać `Shutdown`. Można też skrócić interwał sprawdzania. Limit czasu, po którym orkiestrator zabija proces, musi być dłuższy niż to oczekiwanie razem z dokończeniem żądań.

3. Klienci mają otwarte długie połączenia HTTP/2 do starych instancji, a L4 wybiera cel tylko przy otwarciu połączenia. Rozwiązania: balancer L7, balansowanie po stronie klienta z listą wszystkich instancji albo `MaxConnectionAge` na serwerze, które wymusi okresowe nawiązywanie nowych połączeń (przy balansowaniu po stronie klienta z DNS także po to, żeby klient ponownie odczytał listę).

</details>

## Ściągawka

| Potrzeba | Rozwiązanie |
|---|---|
| Domyślny algorytm dla API | *Least requests* lub wybór z dwóch losowych |
| Identyczne, tanie żądania | *Round robin* wystarczy |
| Lokalność cache | *Consistent hashing* po kluczu |
| Wdrożenie bez błędów | `/readyz → 503`, pauza dłuższa niż wykrycie, potem `Shutdown` |
| Wykrycie instancji, która żyje, ale szkodzi | Pasywne sprawdzanie po błędach i czasach |
| Mało stałych maszyn | Adresy w konfiguracji lub DNS |
| Instancje zmienne | Platforma (`Service` w Kubernetesie) albo rejestr |
| gRPC i HTTP/2 | Balancer L7 lub balansowanie po stronie klienta |

## Podsumowanie

1. Algorytm decyduje o ogonie opóźnień: przy jednej wolnej instancji wybór według obciążenia utrzymuje `p99` tam, gdzie *round robin* daje sekundy.
2. Balancer wie o instancjach tyle, ile mu powiesz przez sprawdzanie zdrowia. Zamykanie instancji musi czekać, aż to zauważy.
3. *Service discovery* zaczyna się od pliku z adresami. Rejestr, platforma czy mesh dochodzą, gdy lista zmienia się sama.
4. Długie połączenia omijają balansowanie L4, więc przy HTTP/2 i gRPC trzeba dzielić żądania albo odnawiać połączenia.

<!-- nawigacja -->

---

**Poprzedni moduł:** [5. Skalowanie pionowe vs poziome i stateless services](05-skalowanie-stateless.md) · **Następny moduł:** [7. Cache'owanie w architekturze](07-cache-w-architekturze.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
