---
id: "10"
title: "Przeciążenie, backpressure i ochrona przed kaskadową awarią"
difficulty: "advanced"
section: "02-dane"
prerequisites:
  - "02-dane/09-eda-brokery.md"
---

# 10. Przeciążenie, backpressure i ochrona przed kaskadową awarią

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [9. Message brokery i architektura sterowana zdarzeniami (EDA)](09-eda-brokery.md)
- **Cele nauki:**
  1. Zrozumieć, jak powstaje **kaskadowa awaria** i **burza ponowień (*Retry Storm*)**.
  2. Napisać i skonfigurować **ponawianie z losową przerwą** oraz **bezpiecznik (*circuit breaker*)**, wiedząc, co każdy z nich chroni.
  3. Projektować **Backpressure** (ograniczone kolejki w całym stosie), **Load Shedding** (odrzucanie mniej ważnego ruchu) i **Bulkhead** (osobne pule zasobów).
  4. Planować **łagodną degradację (*Graceful Degradation*)** dla najważniejszych funkcji systemu.

---

Długa awaria często zaczyna się od drobiazgu. Baza danych zwalnia na 20 sekund przez ciężkie zapytanie. Każdy z 50 000 klientów ponawia żądanie 3 razy na sekundę, więc ruch rośnie z `1 000 RPS` (żądań na sekundę) do **`150 000 RPS` (*Retry Storm*)**. Przyczyna w bazie ustępuje, ale system nadal nie wstaje, bo całą moc zużywa na ponowienia. Taki stan, który podtrzymuje się sam po zniknięciu przyczyny, nazywa się *metastable failure*.

**Kaskadowa awaria** to pokrewne zjawisko: przeciążenie przenosi się z elementu na element. Pada jedna instancja, jej ruch przejmują pozostałe, więc każda dostaje więcej i pada następna. Mechanizmy z tego modułu nie dodają mocy. Ograniczają, ile pracy system bierze na siebie, i decydują, z czego rezygnuje.

Kolejność w module odpowiada drodze przeciążenia przez system. Najpierw ponowienia, które je wzmacniają, potem bezpiecznik, który odcina niedziałającą zależność, dalej ograniczone kolejki i odrzucanie nadmiaru, a na końcu to, co użytkownik ma zobaczyć, gdy części systemu brakuje.

## 1. Anatomia *Retry Storm* i jak projektować bezpieczne ponowienia

```mermaid
flowchart LR
    C["Klienci<br/>(1 000 RPS)"] -- "Bez jittera: 3x retry = 4 000 RPS!" --> GW["API Gateway"]
    GW -- "Własne 3x retry = 16 000 RPS!!" --> SVC["Serwis Biletów"]
    SVC -- "Własne 3x retry = 64 000 RPS!!!" --> DB[("Przeciążona Baza<br/>(całkowity zgon)")]
```

Jeśli trzy kolejne warstwy robią po 3 ponowienia (czyli 4 próby), a baza odrzuca wszystko, jedno żądanie klienta zamienia się w **$4 \times 4 \times 4 = 64$** zapytania do bazy.

Ponowienie samo w sobie jest dobrym narzędziem, bo pojedynczy zgubiony pakiet nie powinien kończyć się błędem na ekranie. Szkodzi wtedy, gdy przyczyną błędu jest przeciążenie: każda powtórka dokłada pracy elementowi, któremu już jej brakuje mocy.

Cztery reguły ponowień:
1. **Retry wykonuj wyłącznie na JEDNEJ warstwie** (zwykle w serwisie, który bezpośrednio wywołuje zawodną zależność), a nie na kilku naraz.
2. ***Exponential Backoff + Full Jitter***, czyli rosnące i losowe przerwy (np. losowy czas z przedziału `[0, min(maxDelay, base * 2^attempt)]`), aby klienci nie ponawiali wszyscy w tej samej chwili. **Jitter** to właśnie ta losowość. Jeśli serwer poda `Retry-After`, użyj tej wartości.
3. **Budżet ponowień (*Retry Budget*):** ponowienia mogą stanowić najwyżej np. 10% zwykłego ruchu instancji. Przy pojedynczych błędach limit nie przeszkadza, a przy awarii zależności obciążenie rośnie o 10%, a nie kilkukrotnie. Budżet ogranicza ponowienia; przestać wywoływać zależność w ogóle potrafi bezpiecznik z sekcji 2.
4. **Ponawiaj wyłącznie operacje bezpieczne / idempotentne** (i tylko błędy przejściowe `503`/`429`/timeout sieciowy, a nie `400`/`401`/`422`).

Reguły 2 i 4 mieszczą się w krótkiej funkcji. Przerwa jest losowana od zera do granicy, która podwaja się z każdą próbą (`baza << numer`) i nie przekracza `maks`. Czekanie przerywa anulowanie `ctx`, a błędu otwartego bezpiecznika nie ma sensu ponawiać:

```go
// ponawiaj powtarza fn z rosnącą, losową przerwą. Otwartego bezpiecznika nie ponawia.
func ponawiaj(ctx context.Context, prob int, baza, maks time.Duration, fn func(context.Context) error) error {
	var err error
	for numer := range prob {
		if err = fn(ctx); err == nil || errors.Is(err, errOtwarty) {
			return err
		}
		if numer == prob-1 {
			break
		}
		pauza := rand.N(min(maks, baza<<numer)) // full jitter
		select {
		case <-time.After(pauza):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return fmt.Errorf("po %d próbach: %w", prob, err)
}
```

O tym, czy błąd jest przejściowy, ta funkcja nie wie. W prawdziwym kodzie `fn` powinna sama rozpoznać błędy trwałe (`400`, `401`, `422`) i obsłużyć je tak, żeby nie były powtarzane.

## 2. Circuit breaker: przestań pukać do zamkniętych drzwi

Ponawianie pomaga przy krótkim potknięciu. Gdy zależność nie działa od minuty, każde kolejne wywołanie czeka do limitu czasu, zajmuje gorutynę i połączenie, a na końcu i tak kończy się błędem. Bramka SMS z limitem `5 s` i `100` wywołaniami na sekundę to `500` wywołań czekających jednocześnie na nic.

**Circuit breaker** (bezpiecznik, jak w instalacji elektrycznej) stoi przed wywołaniem i liczy porażki. Gdy jest ich za dużo, **przestaje przepuszczać** i od razu zwraca błąd. Ma trzy stany:

```mermaid
stateDiagram-v2
    [*] --> Zamkniety
    Zamkniety --> Otwarty: porażki powyżej progu
    Otwarty --> Polotwarty: minęła przerwa
    Polotwarty --> Zamkniety: próba udana
    Polotwarty --> Otwarty: próba nieudana
    Zamkniety: Zamknięty — wywołania przechodzą
    Otwarty: Otwarty — odmowa od razu
    Polotwarty: Półotwarty — jedna próba
```

Nazwy bywają mylące, bo pochodzą z elektryki: **zamknięty** obwód przewodzi, więc wywołania przechodzą.

Zysk jest podwójny. Twój serwis nie traci zasobów na czekanie i może od razu pokazać wynik zastępczy. Chora zależność dostaje spokój, którego potrzebuje, żeby wstać.

### Parametry

| Parametr | Co oznacza | Na co uważać |
|---|---|---|
| Próg porażek | Np. 50% w oknie | Liczony od zbyt małej próby otwiera się przez przypadek |
| Minimalna liczba wywołań | Poniżej niej bezpiecznik nie ocenia | Jedna porażka na jedno wywołanie to 100% |
| Okno | Z jakiego czasu liczą się wyniki | Zbyt długie reaguje powoli i pamięta dawne błędy |
| Przerwa | Ile trwa stan otwarty | Krótsza niż czas podnoszenia się zależności daje tylko serię nieudanych prób |
| Co jest porażką | Timeout, błąd połączenia, `5xx`, `429` | `400` i `404` to błędy wywołującego, nie zależności |

### Implementacja

Rdzeń to dwie funkcje: `przed` decyduje, czy wpuścić wywołanie, a `po` zapisuje wynik. Obie pracują pod blokadą, bo bezpiecznik jest wspólny dla wszystkich gorutyn.

```go
func (b *bezpiecznik) Wywolaj(fn func() error) error {
	pokolenie, err := b.przed()
	if err != nil {
		return err
	}
	porazka := true // panika w fn też się liczy
	defer func() { b.po(pokolenie, porazka) }()
	err = fn()
	porazka = err != nil && !errors.Is(err, context.Canceled)
	return err
}
```

Dwa szczegóły łatwo przeoczyć. Anulowanie przez wywołującego (`context.Canceled`) nie świadczy o zależności, więc się nie liczy. **Pokolenie** to numer rosnący przy każdej zmianie stanu: wywołanie rozpoczęte przed otwarciem może skończyć się kilka sekund po nim, a jego spóźniony wynik nie powinien wpływać na nowy stan.

<details><summary>Pełny program: <code>main.go</code> (bezpiecznik, ponawianie, ograniczona kolejka)</summary>

```go
// plik: main.go
package main

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

type stan int

const (
	zamkniety  stan = iota // wywołania przechodzą
	otwarty                // wywołania są odrzucane od razu
	polotwarty             // przechodzi jedno próbne wywołanie
)

func (s stan) String() string {
	return [...]string{"zamknięty", "otwarty", "półotwarty"}[s]
}

var errOtwarty = errors.New("bezpiecznik otwarty")

type bezpiecznik struct {
	minProb int           // poniżej tej liczby wywołań nie oceniamy
	prog    float64       // odsetek porażek, który otwiera
	okno    time.Duration // co ile zerujemy liczniki
	przerwa time.Duration // jak długo pozostaje otwarty
	teraz   func() time.Time

	mu             sync.Mutex
	stan           stan
	pokolenie      uint64 // rośnie przy każdej zmianie stanu i okna
	proby, porazki int
	odKiedy        time.Time // początek okna albo chwila otwarcia
	sondaWToku     bool
}

func (b *bezpiecznik) Wywolaj(fn func() error) error {
	pokolenie, err := b.przed()
	if err != nil {
		return err
	}
	porazka := true // panika w fn też się liczy
	defer func() { b.po(pokolenie, porazka) }()
	err = fn()
	porazka = err != nil && !errors.Is(err, context.Canceled)
	return err
}

func (b *bezpiecznik) przed() (uint64, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.stan {
	case zamkniety:
		if b.teraz().Sub(b.odKiedy) >= b.okno {
			b.przejdz(zamkniety)
		}
	case otwarty:
		if b.teraz().Sub(b.odKiedy) < b.przerwa {
			return 0, errOtwarty
		}
		b.przejdz(polotwarty)
		b.sondaWToku = true
	case polotwarty:
		if b.sondaWToku {
			return 0, errOtwarty
		}
		b.sondaWToku = true
	}
	return b.pokolenie, nil
}

func (b *bezpiecznik) po(pokolenie uint64, porazka bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if pokolenie != b.pokolenie {
		return // spóźniony wynik sprzed zmiany stanu
	}
	if b.stan == polotwarty {
		if porazka {
			b.przejdz(otwarty)
		} else {
			b.przejdz(zamkniety)
		}
		return
	}
	b.proby++
	if porazka {
		b.porazki++
	}
	if b.proby >= b.minProb && float64(b.porazki) >= b.prog*float64(b.proby) {
		b.przejdz(otwarty)
	}
}

// przejdz wymaga trzymanej blokady.
func (b *bezpiecznik) przejdz(nowy stan) {
	b.stan, b.odKiedy = nowy, b.teraz()
	b.pokolenie++
	b.proby, b.porazki, b.sondaWToku = 0, 0, false
}

// ponawiaj powtarza fn z rosnącą, losową przerwą. Otwartego bezpiecznika nie ponawia.
func ponawiaj(ctx context.Context, prob int, baza, maks time.Duration, fn func(context.Context) error) error {
	var err error
	for numer := range prob {
		if err = fn(ctx); err == nil || errors.Is(err, errOtwarty) {
			return err
		}
		if numer == prob-1 {
			break
		}
		pauza := rand.N(min(maks, baza<<numer)) // full jitter
		select {
		case <-time.After(pauza):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return fmt.Errorf("po %d próbach: %w", prob, err)
}

// przyjmij wstawia zadanie do ograniczonej kolejki albo od razu odmawia.
func przyjmij(kolejka chan<- string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case kolejka <- r.URL.Query().Get("id"):
			w.WriteHeader(http.StatusAccepted)
		default:
			w.Header().Set("Retry-After", "5")
			http.Error(w, "kolejka pełna", http.StatusTooManyRequests)
		}
	}
}

func main() {
	fmt.Println("== bezpiecznik")
	zegar := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b := &bezpiecznik{minProb: 5, prog: 0.5, okno: 10 * time.Second, przerwa: 5 * time.Second,
		teraz: func() time.Time { return zegar }}
	b.odKiedy = zegar

	dziala, dotarlo := true, 0
	bramka := func() error {
		dotarlo++
		if !dziala {
			return errors.New("timeout bramki SMS")
		}
		return nil
	}
	seria := func(opis string, n int) {
		przed, odrzucone := dotarlo, 0
		for range n {
			if errors.Is(b.Wywolaj(bramka), errOtwarty) {
				odrzucone++
			}
		}
		fmt.Printf("%-24s do bramki: %d, odrzucone od razu: %d, stan: %v\n",
			opis, dotarlo-przed, odrzucone, b.stan)
	}

	seria("bramka działa", 4)
	dziala = false
	seria("bramka nie odpowiada", 20)
	zegar = zegar.Add(5 * time.Second)
	seria("po przerwie, nadal źle", 10)
	dziala = true
	zegar = zegar.Add(5 * time.Second)
	seria("po przerwie, wróciła", 10)

	fmt.Println("== ponawianie")
	licznik := 0
	err := ponawiaj(context.Background(), 4, time.Millisecond, 8*time.Millisecond, func(context.Context) error {
		licznik++
		if licznik < 3 {
			return errors.New("503")
		}
		return nil
	})
	fmt.Printf("próby: %d, błąd: %v\n", licznik, err)

	fmt.Println("== ograniczona kolejka")
	h := przyjmij(make(chan string, 2)) // dwa miejsca, brak workera
	for id := 1; id <= 3; id++ {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("POST", fmt.Sprintf("/zadania?id=%d", id), nil))
		fmt.Printf("zadanie %d: %d %s\n", id, w.Code, w.Header().Get("Retry-After"))
	}
}
```

</details>

Program podstawia zegar przesuwany ręcznie, dzięki czemu przebieg nie zależy od czasu wykonania:

```text
// Oczekiwane wyjście:
== bezpiecznik
bramka działa            do bramki: 4, odrzucone od razu: 0, stan: zamknięty
bramka nie odpowiada     do bramki: 4, odrzucone od razu: 16, stan: otwarty
po przerwie, nadal źle   do bramki: 1, odrzucone od razu: 9, stan: otwarty
po przerwie, wróciła     do bramki: 10, odrzucone od razu: 0, stan: zamknięty
== ponawianie
próby: 3, błąd: <nil>
== ograniczona kolejka
zadanie 1: 202 
zadanie 2: 202 
zadanie 3: 429 5
```

W drugim wierszu z 20 wywołań do bramki dotarły tylko `4`: po czwartej porażce (przy ośmiu wywołaniach w oknie, czyli połowie nieudanych) bezpiecznik się otworzył. Po przerwie przepuścił jedną próbę, a gdy się nie udała, otworzył się ponownie na kolejne pięć sekund.

W produkcji weź gotową bibliotekę, np. `github.com/sony/gobreaker`, zamiast utrzymywać własną. Ten kod służy do zrozumienia, co ona robi i które parametry ustawiasz.

### Jak to łączyć

Kolejność od zewnątrz do środka to zwykle: **ponawianie → bezpiecznik → limit czasu → wywołanie**. Każda próba ma własny limit czasu i jest liczona przez bezpiecznik, a gdy ten się otworzy, ponawianie kończy się natychmiast.

- **Jeden bezpiecznik na zależność**, a przy wielu instancjach dostawcy na instancję lub operację. Wspólny dla wszystkiego wyłączyłby płatności z powodu awarii SMS-ów.
- **Stan jest lokalny** dla procesu. Dziesięć instancji serwisu to dziesięć bezpieczników i dziesięć sond co przerwę. To zwykle wystarcza i nie tworzy nowej wspólnej zależności.
- **Otwarty bezpiecznik potrzebuje planu zastępczego** (sekcja 4): komunikat z kolejką do wysłania później, dane z cache, prostsza odpowiedź.
- **Zmiany stanu loguj i mierz.** Otwarty bezpiecznik, o którym nikt nie wie, to funkcja wyłączona po cichu.

## 3. Backpressure, ograniczone kolejki i Load Shedding

Gdy producent przysyła pracę szybciej (`2 000 msg/s`) niż konsument potrafi ją zapisać (`1 000 msg/s`), **nieograniczona kolejka w pamięci rośnie, aż proces zostanie zabity za brak pamięci**. Wtedy ginie cała praca, także ta, którą dałoby się wykonać.

- **Backpressure (przeciwciśnienie):** bufory, kanały Go (`make(chan Job, 256)`) i pule workerów mają **ograniczony rozmiar**. Gdy bufor konsumenta jest pełny, zwalnia on pobieranie z brokera (`pull`, czyli sam prosi o kolejną porcję, zamiast niekontrolowanego `push`) albo odsyła nadawcy sygnał `429 Too Many Requests` / `503` z nagłówkiem `Retry-After: 5`.
- **Priorytetowy Load Shedding (odrzucanie nadmiaru):** gdy serwer zbliża się do granicy wysycenia (np. czas oczekiwania w kolejce przekracza połowę budżetu SLO, czyli uzgodnionego celu czasu odpowiedzi), lepiej **obsłużyć ruch krytyczny i odrzucić na wejściu mniej ważny**, niż spóźnić się ze wszystkim. Odrzucenie musi być tanie, czyli nastąpić przed zapytaniem do bazy.
  - *Przykład w SIP:* podczas awarii metra pasażerowie masowo otwierają aplikację. Priorytet `P0` mają kasowanie biletów i alarmy dyspozytorskie, `P1` — bieżąca tablica odjazdów. Żądania `P2` (eksport historii do PDF, statystyki miesięczne, rekomendacje) dostają `503` już na bramce API.
- **Bulkhead (gródź):** osobna pula połączeń i workerów dla każdej zależności. Gdy bramka SMS przestanie odpowiadać, wyczerpie swoje 10 miejsc, a nie wszystkie połączenia serwisu. Nazwa pochodzi od przegród w kadłubie statku.

Najprostsza postać backpressure w Go to kanał o ograniczonej pojemności i `select` z gałęzią `default`. Gdy jest miejsce, zadanie wchodzi do kolejki i klient dostaje `202 Accepted`. Gdy kolejka jest pełna, handler **nie czeka**, tylko od razu odmawia i mówi, kiedy spróbować ponownie:

```go
// przyjmij wstawia zadanie do ograniczonej kolejki albo od razu odmawia.
func przyjmij(kolejka chan<- string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		select {
		case kolejka <- r.URL.Query().Get("id"):
			w.WriteHeader(http.StatusAccepted)
		default:
			w.Header().Set("Retry-After", "5")
			http.Error(w, "kolejka pełna", http.StatusTooManyRequests)
		}
	}
}
```

Bez `default` zapis do pełnego kanału zablokowałby handler. Kolejka byłaby wtedy nadal nieograniczona, tylko ukryta w czekających gorutynach i połączeniach. Kanał w pamięci ma jeszcze jedną cechę: restart procesu gubi jego zawartość. Zadanie, na które odpowiedziano `202`, a którego zgubić nie wolno, musi trafić do trwałej kolejki (tabela lub broker).

Priorytety ustal przed awarią i razem z osobami odpowiedzialnymi za produkt, bo to decyzja, czyje żądanie zostanie odrzucone. Ceną grodzi jest gorsze wykorzystanie zasobów: wolne miejsca w puli SMS nie pomogą zatłoczonej puli płatności.

## 4. Łagodna degradacja (*Graceful Degradation*) zamiast białego ekranu `500`

Dla każdej zależności na diagramie systemu warto mieć odpowiedź na pytanie: **„Co użytecznego pokażemy użytkownikowi, gdy ona przestanie działać?”**

| Awaria komponentu w SIP | Zła reakcja | Dobra reakcja (*Graceful Degradation*) |
|---|---|---|
| Padł silnik predykcji GPS / strumień NATS | Tablica przystankowa wyświetla `HTTP 500` / czarny ekran | Automatyczny fallback na **statyczny rozkład teoretyczny** z dopiskiem *„Czasy rozkładowe (brak sygnału GPS)”* |
| Padł Redis z cachem sesji / limitów | Całe API zwraca błędy połączenia | Weryfikacja krótkotrwałego JWT lokalnym kluczem publicznym (o ile tak zaprojektowano logowanie; unieważnienia przestają wtedy działać) + limit żądań liczony w pamięci każdej instancji |
| Padł zewnętrzny serwis fakturowania ERP | Zablokowany zakup biletu przez pasażera | Pasażer kupuje i dostaje bilet, a zlecenie wystawienia faktury czeka w `sip.outbox`, aż ERP wróci |

**Fallback** to zastępcze zachowanie włączane po błędzie. Informuj o nim użytkownika, bo czas rozkładowy pokazany jako bieżący wprowadza w błąd. Drugi przykład z tabeli pokazuje też, że degradacja bywa ustępstwem w bezpieczeństwie: czas, przez jaki unieważniony token nadal działa, trzeba znać i zaakceptować z góry.

## Ćwiczenia

Zacznij od liczb: ile pracy przychodzi na sekundę i ile system potrafi wykonać.

1. **Rozmiar bufora kolejki przed serwerem HTTP:** ktoś zaproponował: *„Żeby nie odrzucać żądań w szczycie, ustawmy przed workerami w Go bufor na `100 000` żądań”*. Twoje workery przetwarzają `500` żądań na sekundę, a timeout klienta wynosi `3 sekundy`. Policz, ile sekund czeka w kolejce 50-tysięczne żądanie i co daje taki bufor.
2. **Reconnect Storm po restarcie serwera:** masz `50 000` aplikacji mobilnych utrzymujących połączenie SSE/WebSocket z serwerem. Po wdrożeniu nowej wersji wszystkie `50 000` telefonów traci połączenie w tej samej sekundzie i od razu próbuje połączyć się ponownie i pobrać stan startowy. Jak zabezpieczysz protokół klienta i serwer?
3. **Bezpiecznik, który szkodzi:** zespół ustawił próg 50% bez minimalnej liczby wywołań, a jako porażkę liczy każdy status różny od `200`. W nocy funkcja „sprawdź numer biletu” regularnie przestaje działać, choć serwer biletów jest zdrowy. Co jest nie tak?

<details><summary>Rozwiązania referencyjne</summary>

1. Przy tempie `500 req/s` opróżnienie kolejki `50 000` żądań zajmie **`100 sekund`**. Ponieważ klient rozłącza się po **`3 sekundach`**, każde żądanie powyżej pozycji `1 500` (`500 × 3 s`) to praca dla kogoś, kto już nie czeka. Kolejka nie zwiększa przepustowości, tylko wydłuża czekanie. Mówi o tym prawo Little'a: liczba czekających = tempo × czas czekania, więc przy stałych `500 req/s` dłuższa kolejka to dłuższy czas. Kolejka przed synchroniczną odpowiedzią powinna mieścić najwyżej kilkaset milisekund pracy (tu `~100–250` miejsc), a nadmiar odrzucać od razu (*fail fast*).

   Duży bufor ma sens w przetwarzaniu asynchronicznym, gdzie nikt nie czeka na odpowiedź, a pik jest krótki. Wtedy jednak powinien być trwały, np. w brokerze, a nie w pamięci procesu.
2. Po stronie klienta: **losowe opóźnienie pierwszego połączenia (*initial jitter*, np. `rand(0..15s)`)** + exponential backoff dla kolejnych prób. Samo losowe opóźnienie rozkłada `50 000` połączeń na `~3 300` na sekundę. Po stronie serwera: *rolling restart* instancji jedna po drugiej (nie wszystkich naraz) i limit przyjmowania nowych połączeń.

   Zmniejszyć można też pracę po połączeniu: klient podaje identyfikator ostatniego odebranego zdarzenia i dostaje tylko braki zamiast pełnego stanu. Aplikacje mobilne aktualizują się powoli, więc losowe opóźnienie musi być w kliencie od pierwszego wydania.

3. Problemy są dwa. Próg bez minimalnej liczby wywołań: nocą, przy jednym żądaniu na minutę, pojedynczy timeout to 100% porażek i otwiera bezpiecznik. Trzeba wymagać np. co najmniej 10 wywołań w oknie. Drugi: `404` oznacza, że zależność działa i odpowiada, że zasobu nie ma. Liczone jako porażka pozwala jednemu klientowi, który pyta o nieistniejące numery, wyłączyć funkcję wszystkim. Do porażek należą timeouty, błędy połączenia, `5xx` i `429`.

</details>

## Ściągawka

| Zjawisko / wzorzec | Reguła |
|---|---|
| **Retry Storm** | Retry tylko na 1 warstwie + *Exponential Backoff z Full Jitterem* + *Retry Budget <= 10%* |
| **Circuit Breaker** | Po przekroczeniu progu porażek odmawiaj od razu; po przerwie jedna próba |
| **Backpressure** | Ograniczone bufory i kolejki; małe kolejki przed synchronicznym RPC (prawo Little'a) |
| **Load Shedding** | Klasy priorytetów ruchu (`P0` płatności vs `P2` raporty) — w przeciążeniu odcinaj `P2` na brzegu |
| **Bulkhead** | Osobne pule połączeń i workerów dla każdej zewnętrznej integracji |
| **Graceful Degradation** | Z góry zaplanowany, częściowo użyteczny tryb awaryjny zamiast całkowitego błędu `500` |

## Podsumowanie

1. Nieograniczone kolejki i ślepe ponowienia na wielu warstwach potrafią zamienić 10-sekundową usterkę sieci w wielogodzinną awarię.
2. Stosuj małe, ograniczone bufory z jawnym *backpressure* oraz priorytetowy *load shedding*, aby chronić najważniejsze funkcje biznesowe w szczycie.
3. Dla funkcji odczytowych zaplanuj prostszy widok na czas awarii, np. rozkład planowy zamiast pozycji GPS, i sprawdzaj w testach, że się włącza.

<!-- nawigacja -->

---

**Poprzedni moduł:** [9. Message brokery i architektura sterowana zdarzeniami (EDA)](09-eda-brokery.md) · **Następny moduł:** [11. Zegar, kolejność i koordynacja rozproszona](11-zegar-koordynacja.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
