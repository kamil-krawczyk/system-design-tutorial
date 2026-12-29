---
id: "11"
title: "Pierwsze studium przypadku: skracacz linków"
difficulty: "beginner"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/10-pliki-i-wsady.md"
---

# 11. Pierwsze studium przypadku: skracacz linków

## Informacje o module

- **Poziom trudności:** beginner
- **Wymagania wstępne:** [4. Metodyka projektowania systemu (krok po kroku)](04-metodyka-projektowania.md) oraz pozostałe moduły części 1
- **Cele nauki:**
  1. Przejść pięć kroków metodyki na systemie, który da się w całości objąć głową i uruchomić na laptopie.
  2. Wyprowadzać decyzje z liczb i wymagań, łącznie z decyzją, czego **nie** budować.
  3. Zobaczyć, jak szkic z tablicy zamienia się w działający serwis w Go.

---

Na przystankowych plakatach ma się pojawić adres rozkładu linii. Pełny adres ma 90 znaków i nikt go nie przepisze. Potrzebna jest usługa, która z długiego adresu robi krótki, np. `https://sip.example/gZ4g1TL`, a po wejściu na krótki przenosi na właściwą stronę.

To zadanie jest często używane do nauki projektowania z dobrego powodu: mieści się w kilku zdaniach, a mimo to zawiera prawdziwe decyzje o kluczach, odczytach, spójności i nadużyciach. Zanim przejdziesz dalej, zapisz na kartce własne rozwiązanie. Porównanie z własnym szkicem uczy więcej niż samo czytanie.

Studium idzie pięcioma krokami z modułu 4: zakres, szacunek skali, kontrakt i model danych, najprostszy działający projekt, a na końcu wąskie gardła i nadużycia. Po drodze wracają rzeczy z poprzednich modułów: bezstanowe instancje, idempotentność, cache i praca odłożona na później. Ciekawsze od samego użycia jest to, że część z nich okaże się tu niepotrzebna.

## 1. Krok 1: zakres i wymagania

Zlecenie „skracaj linki” zostawia otwarte prawie wszystko. Czy plakat wisi tydzień, czy trzy lata? Czy ktoś będzie chciał zmienić cel po wydruku? Czy liczba kliknięć to ciekawostka, czy podstawa rozliczeń? Od tych odpowiedzi zależy, co musi być trwałe, a co można zgubić. Pytania do zamawiającego i przyjęte odpowiedzi:

| Pytanie | Przyjęta odpowiedź |
|---|---|
| Czy użytkownik wybiera własny kod? | Nie w pierwszej wersji |
| Czy link wygasa? | Może mieć datę ważności |
| Czy potrzebne są statystyki? | Liczba kliknięć, z dokładnością „prawie” |
| Czy można zmienić cel istniejącego linku? | Tak, bo plakat zostaje, a strona może się przenieść |
| Czy krótki link może chronić dane prywatne? | **Nie** |

**Funkcje w zakresie:** utworzenie krótkiego linku, przekierowanie, licznik kliknięć. **Poza zakresem:** konta użytkowników, własne domeny, panel z wykresami.

**Wymagania niefunkcjonalne:** przekierowanie z `p99` poniżej `50 ms` po stronie serwera, dostępność `99,9%`, odczytów około `100` razy więcej niż zapisów. Utworzony link nie może zginąć, bo trafi na wydrukowany plakat. Pojedyncze kliknięcia w statystykach zgubić można.

Te dwa ostatnie zdania warto zapamiętać. Różne dane w jednym systemie mają różne wymagania trwałości i to z nich wynikną różne ścieżki zapisu.

## 2. Krok 2: szacunek skali

Załóżmy, że usługa się przyjmie i powstaje `10 milionów` linków miesięcznie (to już skala ogólnokrajowa, a nie jednego miasta).

- **Zapisy:** `10 mln / 2,6 mln s ≈ 4/s` średnio, z mnożnikiem szczytu `10×` około `40/s`.
- **Odczyty:** `100×` więcej, czyli `400/s` średnio i `4 000/s` w szczycie.
- **Liczba rekordów:** przez 5 lat `10 mln × 60 = 600 mln`.
- **Dysk:** wiersz z indeksem to kilkaset bajtów. Przy `300 B` wychodzi `600 mln × 300 B ≈ 180 GB`.
- **Pasmo:** odpowiedź z przekierowaniem ma kilkaset bajtów, więc `4 000/s` to pojedyncze megabajty na sekundę.

Wniosek: to **mały** system. Zapisy i dane mieszczą się na jednym serwerze PostgreSQL z dużym zapasem. Odczyty warto sprawdzić pomiarem (sekcja 5). Kto w tym miejscu rysuje sharding i kolejkę zdarzeń, rozwiązuje problem, którego liczby nie pokazują.

### Jak długi ma być kod

Kod składa się z cyfr oraz małych i wielkich liter, czyli `62` znaków (**base62**). Liczba możliwych kodów to `62` do potęgi długości:

| Długość | Liczba kodów | Zapełnienie przy 600 mln |
|---|---|---|
| 5 | `916 mln` | 66% |
| 6 | `57 mld` | 1% |
| 7 | `3,5 bln` | 0,017% |

Siedem znaków daje zapas na lata i sprawia, że przy losowaniu kod rzadko trafia w już zajęty.

## 3. Krok 3: API i model danych

```text
POST /links        {"url": "https://..."}   ->  201 {"kod": "gZ4g1TL"}
GET  /{kod}                                 ->  302 Location: https://...
                                                404 nie ma takiego linku
                                                410 link wygasł
```

### 301 czy 302

Oba kody przenoszą pod inny adres. `301 Moved Permanently` mówi „na zawsze”, więc przeglądarka może zapamiętać cel i przy następnym wejściu w ogóle nie zapytać serwera. To mniej ruchu, ale nie da się zmienić celu ani policzyć kliknięcia. Wymagania mówią o obu, więc zwracamy `302 Found`. To przykład decyzji, która w kodzie jest jedną stałą, a wynika wprost z kroku 1.

### Czy `POST /links` potrzebuje klucza idempotentności

Gdy klient ponowi żądanie po zerwanym połączeniu, powstaną dwa kody prowadzące pod ten sam adres. Nikt na tym nie traci: jeden po prostu nie będzie używany. Przy zakupie biletu to samo byłoby podwójnym obciążeniem karty. Mechanizm z modułu 8 stosuje się tam, gdzie powtórka szkodzi, a nie przy każdym `POST`.

### Model danych

```sql
CREATE TABLE linki (
    kod        text PRIMARY KEY,
    url        text NOT NULL,
    utworzony  timestamptz NOT NULL DEFAULT now(),
    wygasa     timestamptz,
    klikniecia bigint NOT NULL DEFAULT 0
);
```

Jedna operacja częsta (odczyt po kodzie) i jeden indeks, który daje klucz główny. Kod może być kluczem głównym, bo nadaje go sam system i nigdy się on nie zmienia.

### Skąd brać kody

To główna decyzja projektowa tego zadania:

| Sposób | Zalety | Wady |
|---|---|---|
| **Skrót adresu** (np. początek SHA-256) | Ten sam adres daje ten sam kod | Kolizje po skróceniu; dwie osoby dostają jeden link i wspólny licznik |
| **Licznik z bazy** zapisany w base62 | Żadnych kolizji, krótkie kody | Kody są kolejne, więc każdy może przejrzeć wszystkie linki; widać, ile ich powstaje |
| **Losowy kod** | Nie da się przewidzieć sąsiadów, brak wspólnego licznika | Trzeba obsłużyć kolizję |

Wybieramy losowy. Kolizje **będą** się zdarzać, mimo że przestrzeń jest ogromna: przy 3,5 biliona kodów szansa, że *jakieś* dwa się pokryją, staje się duża już po około 2 milionach linków (to tzw. paradoks urodzinowy). Pojedyncze losowanie trafia w zajęty kod rzadko, przy 600 mln linków raz na kilka tysięcy razy. Obsługa jest krótka: klucz główny odrzuca duplikat, a serwis losuje jeszcze raz.

Losowość musi pochodzić z `crypto/rand`. Generator z `math/rand` służy do symulacji i nie obiecuje, że z obserwowanych wartości nie da się przewidzieć następnych.

## 4. Krok 4: najprostszy działający projekt

```mermaid
flowchart LR
    U["Przeglądarka"] --> LB["Reverse proxy<br/>(TLS, limit żądań)"]
    LB --> A1["api-1 (Go)"]
    LB --> A2["api-2 (Go)"]
    A1 & A2 --> PG[("PostgreSQL<br/>primary")]
    PG -. "replikacja" .-> S[("standby")]
```

Dwie instancje dla dostępności, nie dla wydajności. Standby z przełączeniem, bo awaria jedynej bazy zatrzymałaby i tworzenie, i przekierowania. Nic więcej.

### Implementacja

Cały serwis to jeden plik. Trzy miejsca zasługują na komentarz.

**Tworzenie** waliduje adres, a potem losuje do trzech razy. `ON CONFLICT DO NOTHING` sprawia, że zajęty kod nie jest błędem, tylko `0` wstawionych wierszy. Dozwolone są wyłącznie schematy `http` i `https`: bez tego ktoś zapisałby adres `javascript:...`. Przekierowania pod taki adres przeglądarka nie wykona, ale wstawiony jako odnośnik (np. w podglądzie w panelu) uruchomiłby kod po kliknięciu.

```go
for range 3 {
	kod := nowyKod()
	tag, err := s.db.Exec(r.Context(),
		`INSERT INTO linki (kod, url) VALUES ($1, $2) ON CONFLICT (kod) DO NOTHING`,
		kod, cel.String())
	if err != nil {
		log.Printf("zapis linku: %v", err)
		http.Error(w, "spróbuj ponownie", http.StatusServiceUnavailable)
		return
	}
	if tag.RowsAffected() == 1 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(map[string]string{"kod": kod})
		return
	}
}
```

**Liczenie kliknięć** to miejsce, w którym naiwne rozwiązanie psuje system. `UPDATE linki SET klikniecia = klikniecia + 1` przy każdym przekierowaniu zamienia każdy odczyt w zapis, a popularny link w gorący wiersz, do którego ustawia się kolejka. Skoro kliknięcia wolno czasem zgubić, przekierowanie tylko wrzuca kod do kanału i nie czeka:

```go
select {
case s.klikniecia <- kod:
default: // bufor pełny: gubimy kliknięcie, ale nie spowalniamy przekierowania
}
http.Redirect(w, r, cel, http.StatusFound)
```

Osobna gorutyna zlicza kody w mapie i raz na sekundę zapisuje wszystko jednym poleceniem z `unnest`, które zamienia dwie tablice na wiersze. Tysiąc kliknięć jednego linku to wtedy jeden `UPDATE`.

**Zamykanie** ma kolejność, której nie można odwrócić: najpierw `Shutdown` (żaden handler nie pisze już do kanału), potem zamknięcie kanału, na końcu czekanie na ostatnią paczkę. Zamknięcie kanału, gdy handler jeszcze do niego pisze, kończy program paniką.

<details><summary>Pełny plik: <code>main.go</code></summary>

```go
// plik: main.go
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const alfabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func nowyKod() string {
	kod := make([]byte, 7)
	for i := range kod {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alfabet))))
		if err != nil {
			panic(err) // brak źródła losowości, nie da się bezpiecznie pracować
		}
		kod[i] = alfabet[n.Int64()]
	}
	return string(kod)
}

type serwis struct {
	db         *pgxpool.Pool
	klikniecia chan string
}

func (s *serwis) utworz(w http.ResponseWriter, r *http.Request) {
	var we struct {
		URL string `json:"url"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := json.NewDecoder(r.Body).Decode(&we); err != nil {
		http.Error(w, "niepoprawny JSON", http.StatusBadRequest)
		return
	}
	cel, err := url.Parse(we.URL)
	if err != nil || (cel.Scheme != "http" && cel.Scheme != "https") || cel.Host == "" {
		http.Error(w, "dozwolone są tylko pełne adresy http i https", http.StatusUnprocessableEntity)
		return
	}

	for range 3 {
		kod := nowyKod()
		tag, err := s.db.Exec(r.Context(),
			`INSERT INTO linki (kod, url) VALUES ($1, $2) ON CONFLICT (kod) DO NOTHING`,
			kod, cel.String())
		if err != nil {
			log.Printf("zapis linku: %v", err)
			http.Error(w, "spróbuj ponownie", http.StatusServiceUnavailable)
			return
		}
		if tag.RowsAffected() == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(map[string]string{"kod": kod})
			return
		}
	}
	http.Error(w, "nie udało się wylosować wolnego kodu", http.StatusServiceUnavailable)
}

func (s *serwis) przekieruj(w http.ResponseWriter, r *http.Request) {
	kod := r.PathValue("kod")
	var cel string
	var wygasl bool
	err := s.db.QueryRow(r.Context(),
		`SELECT url, coalesce(wygasa <= now(), false) FROM linki WHERE kod = $1`,
		kod).Scan(&cel, &wygasl)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
		return
	case err != nil:
		log.Printf("odczyt linku: %v", err)
		http.Error(w, "spróbuj ponownie", http.StatusServiceUnavailable)
		return
	case wygasl:
		http.Error(w, "link wygasł", http.StatusGone)
		return
	}

	select {
	case s.klikniecia <- kod:
	default: // bufor pełny: gubimy kliknięcie, ale nie spowalniamy przekierowania
	}
	http.Redirect(w, r, cel, http.StatusFound)
}

// licz zbiera kliknięcia w pamięci i zapisuje je jedną paczką co sekundę.
func (s *serwis) licz(koniec chan<- struct{}) {
	defer close(koniec)
	licznik := map[string]int64{}
	tik := time.NewTicker(time.Second)
	defer tik.Stop()

	zapisz := func() {
		if len(licznik) == 0 {
			return
		}
		kody := make([]string, 0, len(licznik))
		ile := make([]int64, 0, len(licznik))
		for kod, n := range licznik {
			kody, ile = append(kody, kod), append(ile, n)
		}
		ctx, anuluj := context.WithTimeout(context.Background(), 2*time.Second)
		defer anuluj()
		_, err := s.db.Exec(ctx,
			`UPDATE linki SET klikniecia = linki.klikniecia + k.n
			 FROM unnest($1::text[], $2::bigint[]) AS k(kod, n)
			 WHERE linki.kod = k.kod`, kody, ile)
		if err != nil {
			log.Printf("zapis kliknięć: %v", err)
			return // liczniki zostają w mapie do następnej próby
		}
		clear(licznik)
	}

	for {
		select {
		case kod, ok := <-s.klikniecia:
			if !ok {
				zapisz()
				return
			}
			licznik[kod]++
		case <-tik.C:
			zapisz()
		}
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	s := &serwis{db: db, klikniecia: make(chan string, 10_000)}
	policzone := make(chan struct{})
	go s.licz(policzone)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /links", s.utworz)
	mux.HandleFunc("GET /{kod}", s.przekieruj)
	srv := &http.Server{Addr: "127.0.0.1:8090", Handler: mux, ReadHeaderTimeout: 5 * time.Second}

	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	<-ctx.Done()
	zamkniecie, anuluj := context.WithTimeout(context.Background(), 10*time.Second)
	defer anuluj()
	if err := srv.Shutdown(zamkniecie); err != nil {
		log.Printf("zamykanie: %v", err)
		return // handlery mogą jeszcze działać, więc nie zamykamy kanału
	}
	close(s.klikniecia) // żaden handler już nie pisze
	<-policzone         // ostatnia paczka zapisana
}
```

</details>

Uruchomienie (tabela z kroku 3 musi już istnieć w bazie):

```bash
go mod init skracacz && go mod tidy
DATABASE_URL="postgres://localhost:5432/lab" go run .
```

```bash
curl -s -X POST http://127.0.0.1:8090/links -d '{"url":"https://example.org/rozklad?linia=175"}'
curl -s -i http://127.0.0.1:8090/TWOJ_KOD
```

```text
// Przykładowe wyjście (kod jest losowy, nagłówki skrócone):
{"kod":"gZ4g1TL"}
HTTP/1.1 302 Found
Location: https://example.org/rozklad?linia=175
```

## 5. Krok 5: wąskie gardła, awarie i nadużycia

### Czy potrzebny jest cache

Odruch mówi „odczytów jest sto razy więcej, dajmy Redis”. Sprawdźmy. Test na laptopie (serwis, PostgreSQL i generator obciążenia na jednej maszynie, `5 milionów` linków w tabeli, narzędzie `hey`, ciągle ten sam kod):

```text
// Przykładowe wyjście (zależy od maszyny):
Requests/sec:	3987.7659
50% in 0.0022 secs
99% in 0.0054 secs
[302]	39902 responses
```

`4 000` przekierowań na sekundę z `p99` około `5 ms`, przy wymaganiu `50 ms`. Test jest łaskawy, bo czyta jeden wiersz, który siedzi w pamięci. W produkcji część zapytań trafi w strony spoza pamięci i będzie wolniejsza. Zapas jest jednak dziesięciokrotny, więc **pierwsza wersja nie potrzebuje cache**. W dokumencie projektowym warto zapisać próg, po którego przekroczeniu się to zmieni, np. `p99` odczytu z bazy powyżej `20 ms`.

Gdy to nastąpi, najtańszy jest cache w pamięci procesu z krótkim TTL (moduł 7). Ruch na linki jest zwykle bardzo nierówny, więc nieduży cache przejmie dużą część zapytań. Cena: po zmianie celu linku przez czas TTL niektóre instancje przekierowują pod stary adres.

### Co się psuje

| Zdarzenie | Skutek | Reakcja |
|---|---|---|
| Pada instancja | Druga przejmuje ruch; giną kliknięcia z ostatniej sekundy | Health check i restart |
| Pada primary bazy | Tworzenie i przekierowania stają | Failover na standby; tabelę `linki` łatwo też czytać z repliki |
| Wirusowy link | Jeden wiersz czytany tysiące razy na sekundę | Cache w procesie; licznik i tak jest paczkowany |
| Baza wolna | Żądania czekają i zajmują połączenia | Limit czasu na zapytanie, `503` zamiast czekania |

### Nadużycia

Skracacz ukrywa prawdziwy adres, więc jest atrakcyjnym narzędziem dla oszustów. Pytania o nadużycia należą do projektu, a nie do „później”:

- **Limit tworzenia** linków na adres IP lub klucz API.
- **Lista blokowanych domen** i możliwość natychmiastowego wyłączenia linku.
- **Blokada pętli:** nie pozwalaj skracać adresów własnej domeny.
- **Zgadywanie kodów:** przy 600 mln linków losowy strzał trafia w istniejący mniej więcej raz na kilka tysięcy prób. Skrypt wykonujący 100 prób na sekundę znajdzie więc cudzy link w około minutę. Dlatego krótki link **nie jest tajemnicą** i nie może prowadzić do prywatnych danych. Limit odpowiedzi `404` na klienta spowalnia skanowanie.

### A przy stu razy większej skali

Tabela ma klucz, po którym idą wszystkie zapytania, a żadne nie łączy wielu linków. To idealny przypadek do podziału po `kod` (sharding, część 2): każde żądanie trafia w jeden shard. Właśnie dlatego ta decyzja może poczekać. Wybrany model jej nie utrudnia.

## Ćwiczenia

Przy każdej zmianie wymagań przejdź przez kroki od początku i zapisz, które decyzje się zmieniają, a które nie.

1. **Własne kody:** użytkownik może podać swój kod, np. `linia175`. Co zmienia się w API, w bazie i w obsłudze kolizji?
2. **Dokładne statystyki:** klient płaci za kampanię od liczby kliknięć, więc nie wolno żadnego zgubić. Co trzeba zmienić i ile to kosztuje?
3. **Zmiana celu i cache:** w serwisie działa już cache w procesie z TTL 60 s. Operator zgłasza, że link prowadzi do strony wyłudzającej dane i musi zniknąć natychmiast. Jak to zrobisz?

<details><summary>Rozwiązania referencyjne</summary>

1. `POST /links` przyjmuje opcjonalne pole `kod`. Trzeba je walidować (dozwolone znaki, długość, lista słów zarezerwowanych, np. `links`, `healthz`). Baza się nie zmienia: klucz główny rozstrzyga, kto był pierwszy. Zmienia się reakcja na kolizję: przy kodzie losowym serwis próbuje jeszcze raz, przy wybranym zwraca `409 Conflict`. Krótkie, ładne kody stają się też przedmiotem sporów i przechwytywania cudzych nazw, więc zapytaj zamawiającego, kto może je zakładać.

2. Zdarzenie o kliknięciu musi być trwale zapisane, zanim uznasz je za policzone, np. `INSERT` do tabeli zdarzeń przed odesłaniem `302` albo publikacja do brokera z potwierdzeniem. Przekierowanie dostaje wtedy zapis w ścieżce krytycznej: rośnie opóźnienie, a awaria miejsca zapisu zatrzymuje przekierowania albo znów gubi kliknięcia. To trzeba rozstrzygnąć z klientem: co jest ważniejsze, gdy magazyn zdarzeń nie działa. Zdarzenia agreguje się potem w tle. Do tego dochodzi pytanie, czym jest „kliknięcie”: boty i podglądy linków w komunikatorach też wysyłają żądania.

3. Sam TTL oznacza do 60 sekund działania po wyłączeniu. Jeśli to za długo, potrzebne jest unieważnienie: po zmianie w bazie serwis wysyła powiadomienie (np. `NOTIFY`), a każda instancja usuwa klucz ze swojego cache. Powiadomienie może zginąć przy rozłączeniu, więc TTL zostaje jako zabezpieczenie, a po ponownym połączeniu instancja czyści cały cache.

</details>

## Ściągawka

| Krok | Wynik w tym zadaniu |
|---|---|
| Zakres i NFR | Tworzenie, przekierowanie, przybliżony licznik; linku zgubić nie wolno |
| Skala | `40` zapisów/s, `4 000` odczytów/s, `600 mln` wierszy |
| API i dane | `302`, losowy kod base62 z 7 znaków, jedna tabela |
| Szkic | Dwie instancje Go, PostgreSQL ze standby |
| Pogłębienie | Pomiar przed cache, kliknięcia paczkami, ochrona przed nadużyciami |

## Podsumowanie

1. Te same pięć kroków prowadzi przez zadanie małe i duże. Przy małym odpowiedzią bywa „jeden serwis i jedna tabela”.
2. Różne dane mają różne wymagania trwałości. Link zapisujesz transakcyjnie, kliknięcia możesz zbierać w pamięci.
3. Decyzję o dodaniu elementu (cache, shard) opieraj na pomiarze i zapisz próg, przy którym do niej wrócisz.
4. Nadużycia i zgadywalność identyfikatorów to część projektu od pierwszej wersji.

<!-- nawigacja -->

---

**Poprzedni moduł:** [10. Praca z plikami, mediami i dużymi wsadami](10-pliki-i-wsady.md) · **Następna część:** [2. Dane i systemy rozproszone](../02-dane/01-wybor-bazy.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
