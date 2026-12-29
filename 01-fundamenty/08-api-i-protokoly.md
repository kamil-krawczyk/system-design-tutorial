---
id: "8"
title: "Projektowanie API i dobór protokołów"
difficulty: "intermediate"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/07-cache-w-architekturze.md"
---

# 8. Projektowanie API i dobór protokołów

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [7. Cache'owanie w architekturze](07-cache-w-architekturze.md)
- **Cele nauki:**
  1. Dobierać protokół komunikacji do przypadku użycia (**REST/JSON + OpenAPI**, **gRPC / Connect**, **GraphQL**, **Server-Sent Events (SSE)** vs **WebSockets**).
  2. Projektować API, które przetrwa ponowienia i lata zmian: klucze idempotentności (`Idempotency-Key`), paginacja kursorowa, spójny format błędów (`RFC 9457 Problem Details`) i kompatybilna wstecz ewolucja kontraktu.

---

Publiczne API jest jednym z najtrwalszych elementów architektury — kiedy wypuścisz aplikację mobilną pasażera albo wgrasz firmware do 2 500 tablic przystankowych, **nie zmusisz wszystkich klientów do aktualizacji tego samego dnia**. Ten moduł pokazuje, jak dobrać protokół na każdą granicę systemu i jak zmieniać kontrakt bez psucia starych klientów.

**Kontrakt** to wszystko, na czym klient może polegać: adresy, pola, ich typy i znaczenie, kody błędów, a nawet zachowania, których nikt nie spisał. **Protokół** to sposób, w jaki obie strony przesyłają sobie wiadomości. Wybór protokołu łatwiej dobrze przemyśleć, niż potem naprawić, a kontraktu pilnuje się przez cały czas życia systemu.

Błędy w tym miejscu wychodzą późno i u kogoś innego. Zmieniona nazwa pola przechodzi testy po stronie serwera, a następnego ranka starsza wersja aplikacji pokazuje puste bilety. Zakup ponowiony po zerwanym połączeniu obciąża kartę drugi raz. Lista zwracana w całości działa przy stu kursach i kładzie telefon przy stu tysiącach. Po wyborze protokołu są więc cztery zasady, które chronią przed takimi skutkami, i przykład najważniejszej z nich w kodzie.

## 1. Macierz wyboru protokołu: REST vs gRPC/Connect vs SSE vs WebSocket

Zanim porównasz technologie, odpowiedz na trzy pytania: kto jest po drugiej stronie (przeglądarka, obcy programista, twój własny serwis, urządzenie), kto zaczyna rozmowę (tylko klient, czy serwer też ma coś do powiedzenia bez pytania) i jak często to robi. Na różnych granicach systemu liczą się inne cechy, dlatego często używa się dwóch protokołów obok siebie — jednego na zewnątrz, drugiego między serwisami:

| Protokół | Kierunek i transport | Główne zalety | Kiedy wybrać (a kiedy NIE) |
|---|---|---|---|
| **REST / JSON (`OpenAPI 3.1`)** | Request → Response (HTTP/1.1, HTTP/2, HTTP/3) | Uniwersalność, czytelność w DevTools, natywny HTTP cache (`ETag`, CDN) | **Domyślny wybór dla publicznych API**, partnerów B2B i typowych aplikacji SPA (Angular) |
| **gRPC / Protobuf (lub ConnectRPC)** | Unary + Streaming po HTTP/2 | Ścisły binarny kontrakt `.proto`, generowanie kodu Go, niski narzut CPU/pasma, *deadlines* | **Komunikacja wewnętrzna serwis ↔ serwis** oraz szybka telemetria urządzeń; `ConnectRPC` działa też bezpośrednio z przeglądarki |
| **GraphQL** | Zapytania klienta po HTTP | Klient sam wybiera, które pola pobrać, także z wielu źródeł naraz | Złożone ekrany agregujące dane; **uwaga na N+1** (potrzebne grupowanie zapytań, np. DataLoader), limit złożoności zapytań i trudniejszy HTTP cache |
| **SSE (*Server-Sent Events*)** | Jednokierunkowy strumień **Serwer → Klient** po zwykłym HTTP | Prosty tekstowy strumień, automatyczny reconnect w przeglądarce (`EventSource`), działa przez zwykłe proxy HTTP, o ile nie buforuje ono odpowiedzi | **Bieżące odjazdy na tablice i web**, powiadomienia, postęp długich zadań — gdy klient tylko słucha, prostszy niż WebSocket |
| **WebSockets** | Pełny dupleks **Klient ↔ Serwer** | Niskie opóźnienie w obie strony na jednym połączeniu TCP | Czaty, gry, wspólna edycja; trudniejszy load balancing i własna obsługa heartbeat/reconnect |

Objaśnienia do tabeli. **REST** to styl API zbudowany na zasobach pod adresami i metodach HTTP (`GET`, `POST`, ...), a **OpenAPI** to opis takiego API w pliku, z którego można wygenerować dokumentację i klientów. **gRPC** pozwala wywołać funkcję w innym serwisie, opisaną w pliku `.proto`; **Protobuf** to binarny format tych danych. ***Deadline*** to termin przekazywany razem z wywołaniem, po którym dalsze czekanie nie ma sensu. ***Unary*** to jedno pytanie i jedna odpowiedź, a ***streaming*** to ciąg wiadomości w jednym wywołaniu. ***Heartbeat*** to okresowy sygnał „jestem”, po którego braku strony uznają połączenie za martwe.

> **W produkcji:** jeśli serwer Go ma tylko wysyłać do frontendu w Angularze pozycje autobusów, sprawdź najpierw **Server-Sent Events (SSE)**. Klient wysyła polecenia rzadko (zwykłym REST-em), a strumień idzie po standardowym HTTP. Przeglądarka sama wznawia połączenie i dołącza nagłówek `Last-Event-ID` (o ile zdarzenia miały pole `id`), ale brakujące zdarzenia musi na jego podstawie dosłać serwer. Są też ograniczenia: `EventSource` nie pozwala dodać nagłówka `Authorization` (zostaje ciasteczko albo własny klient na `fetch`), a po HTTP/1.1 przeglądarka otwiera do jednej domeny tylko 6 połączeń, wliczając strumienie z innych kart. HTTP/2 ten drugi problem usuwa.

## 2. Cztery filary pancernego kontraktu API

Sieć potrafi zgubić żądanie albo odpowiedź, klienci są stare i nowe jednocześnie, a dane z czasem puchną. Każdy filar odpowiada na jeden z tych faktów.

1. **Idempotentność niebezpiecznych mutacji (`Idempotency-Key`):**
   Operacja jest **idempotentna**, gdy wykonana dwa razy daje ten sam efekt co raz. Ustawienie statusu na „anulowany” takie jest, a „pobierz 4,40 zł” nie. W sieci komórkowej telefon pasażera wysyła `POST /api/v1/tickets/purchase`, serwer obciąża kartę, ale odpowiedź `201 Created` ginie w tunelu metra. Klient nie wie, czy zakup się udał, i automatycznie ponawia `POST`. Bez nagłówka **`Idempotency-Key: <UUID>`** serwer potraktuje to jako drugi zakup i pasażer zapłaci dwa razy. Serwer zapisuje klucz idempotentności z wynikiem pierwszej transakcji (np. na 24 h) i przy ponowieniu zwraca zapisaną odpowiedź. Klucz trzeba zająć **przed** wykonaniem operacji (`INSERT` z więzem `UNIQUE`), bo dwa równoległe żądania mogłyby jednocześnie stwierdzić, że go nie ma. Operator płatności leży poza twoją transakcją SQL, więc jemu też przekaż klucz idempotentności.
2. **Paginacja kursorowa od pierwszego dnia:**
   Nie zwracaj z endpointu nieograniczonej tablicy (`GET /api/v1/trips` → 80 MB JSON-a). Zwracaj obiekt kopertowy `{"items": [...], "next_cursor": "..."}` oparty na paginacji `keyset` (poznanej w [tutorialu PostgreSQL](../../postgresql-tutorial/03-zaawansowany-sql/05-wyszukiwanie-paginacja.md)), z górnym limitem `max_page_size = 100`. **Kursor** to znacznik miejsca, w którym skończyła się poprzednia strona (np. czas i ID ostatniego elementu). Baza zaczyna od niego zamiast pomijać tysiące wierszy przez `OFFSET`, a nowo dodane rekordy nie przesuwają stron. Ceną jest brak skoku „na stronę 57”. Zmiana tablicy w obiekt po wydaniu API psuje klientów, stąd „od pierwszego dnia”.
3. **Standardowy, maszynowo czytelny błąd (`RFC 9457 Problem Details`):**
   Zamiast dowolnych napisów `{"err": "coś poszło nie tak"}`, zwracaj spójną strukturę (`application/problem+json`): `type` (URI, którym standard identyfikuje rodzaj błędu), `status` (`409`), czytelny opis w `title` i `detail` oraz własne pola rozszerzające: stabilny `code` domenowy (np. `"SCHEDULE_OVERLAP"`) i `trace_id` z OpenTelemetry, po którym znajdziesz żądanie w logach. Klient decyduje na podstawie `type` lub `code`, a opis możesz poprawiać bez obaw. **OpenTelemetry** to standard zbierania śladów, metryk i logów.
4. **Ewolucja kompatybilna wstecz (*Additive Changes*):**
   Unikaj podbijania `/v1` → `/v2` co miesiąc. Dodanie nowego opcjonalnego pola w odpowiedzi JSON lub w pliku `.proto` **nie łamie** starych klientów, o ile ignorują nieznane pola. Ostrożnie z nową wartością w istniejącym enumie (zamkniętej liście wartości): klient, który zna tylko stare, może jej nie obsłużyć. Nie zmieniaj natomiast typu ani znaczenia istniejącego pola (np. kwoty w złotych na grosze pod tą samą nazwą `price` — dodaj nowe pole `price_minor_units`, oznacz stare jako `Deprecated` i monitoruj w metrykach, kiedy ruch ze starych klientów spadnie do zera). Nowe **wymagane** pole w żądaniu też łamie kontrakt, bo starzy klienci go nie przyślą.

## 3. Klucz idempotentności w kodzie

Pierwszy filar w praktyce opiera się na jednej obserwacji: **zajęcie klucza, operacja i zapis wyniku muszą być jedną transakcją**. Wtedy nie ma stanu pośredniego, w którym zakup istnieje, a klucza brak, albo odwrotnie.

```sql
CREATE TABLE klucze_idempotentnosci (
    klucz     text  PRIMARY KEY,
    skrot     bytea NOT NULL,   -- SHA-256 treści żądania
    status    int,
    odpowiedz bytea
);
```

W obrębie transakcji handler najpierw próbuje wstawić klucz. `ON CONFLICT DO NOTHING` na kluczu głównym ma tu ważną właściwość: jeśli inna, jeszcze niezakończona transakcja wstawiła ten sam klucz, polecenie **poczeka** na jej wynik.

```go
tag, err := tx.Exec(ctx,
	`INSERT INTO klucze_idempotentnosci (klucz, skrot) VALUES ($1, $2)
	 ON CONFLICT (klucz) DO NOTHING`, klucz, skrot[:])
if err != nil {
	return err
}
if tag.RowsAffected() == 0 {
	// 2a. Powtórka: oddaj zapisany wynik, o ile to to samo żądanie.
	var stary []byte
	err := tx.QueryRow(ctx,
		`SELECT skrot, status, odpowiedz FROM klucze_idempotentnosci WHERE klucz = $1`,
		klucz).Scan(&stary, &status, &odpowiedz)
	if err == nil && string(stary) != string(skrot[:]) {
		status, odpowiedz = http.StatusUnprocessableEntity,
			[]byte("ten klucz został użyty do innego żądania\n")
	}
	return err
}
```

Gdy wstawienie się udało, to pierwsze wykonanie: handler kupuje bilet i w tej samej transakcji dopisuje do wiersza klucza status i treść odpowiedzi. Jeśli cokolwiek zawiedzie, `ROLLBACK` usuwa i zakup, i klucz, więc klient może spokojnie ponowić.

<details><summary>Pełny program: <code>main.go</code></summary>

```go
// plik: main.go
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const schemat = `
DROP TABLE IF EXISTS zakupy, klucze_idempotentnosci;
CREATE TABLE zakupy (
    id     bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    taryfa text NOT NULL
);
CREATE TABLE klucze_idempotentnosci (
    klucz     text  PRIMARY KEY,
    skrot     bytea NOT NULL,
    status    int,
    odpowiedz bytea
);`

type serwis struct{ db *pgxpool.Pool }

func (s *serwis) kup(w http.ResponseWriter, r *http.Request) {
	klucz := r.Header.Get("Idempotency-Key")
	if klucz == "" {
		http.Error(w, "brak nagłówka Idempotency-Key", http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil {
		http.Error(w, "za duże żądanie", http.StatusRequestEntityTooLarge)
		return
	}
	var we struct{ Taryfa string }
	if err := json.Unmarshal(body, &we); err != nil || we.Taryfa == "" {
		http.Error(w, "niepoprawne żądanie", http.StatusBadRequest)
		return
	}
	skrot := sha256.Sum256(body)

	var status int
	var odpowiedz []byte
	err = pgx.BeginFunc(r.Context(), s.db, func(tx pgx.Tx) error {
		ctx := r.Context()
		// 1. Zajmij klucz. Równoległe żądanie z tym samym kluczem poczeka tu na COMMIT.
		tag, err := tx.Exec(ctx,
			`INSERT INTO klucze_idempotentnosci (klucz, skrot) VALUES ($1, $2)
			 ON CONFLICT (klucz) DO NOTHING`, klucz, skrot[:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			// 2a. Powtórka: oddaj zapisany wynik, o ile to to samo żądanie.
			var stary []byte
			err := tx.QueryRow(ctx,
				`SELECT skrot, status, odpowiedz FROM klucze_idempotentnosci WHERE klucz = $1`,
				klucz).Scan(&stary, &status, &odpowiedz)
			if err == nil && string(stary) != string(skrot[:]) {
				status, odpowiedz = http.StatusUnprocessableEntity,
					[]byte("ten klucz został użyty do innego żądania\n")
			}
			return err
		}
		// 2b. Pierwsze wykonanie: operacja i zapis wyniku w tej samej transakcji.
		var id int64
		if err := tx.QueryRow(ctx,
			`INSERT INTO zakupy (taryfa) VALUES ($1) RETURNING id`, we.Taryfa).Scan(&id); err != nil {
			return err
		}
		status, odpowiedz = http.StatusCreated, fmt.Appendf(nil, "bilet %d (%s)\n", id, we.Taryfa)
		_, err = tx.Exec(ctx,
			`UPDATE klucze_idempotentnosci SET status = $2, odpowiedz = $3 WHERE klucz = $1`,
			klucz, status, odpowiedz)
		return err
	})
	if err != nil {
		log.Printf("zakup: %v", err)
		http.Error(w, "spróbuj ponownie", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(status)
	w.Write(odpowiedz)
}

func main() {
	ctx := context.Background()
	db, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(ctx, schemat); err != nil {
		log.Fatal(err)
	}
	s := &serwis{db}

	wyslij := func(klucz, body string) string {
		r := httptest.NewRequest("POST", "/zakupy", strings.NewReader(body))
		r.Header.Set("Idempotency-Key", klucz)
		w := httptest.NewRecorder()
		s.kup(w, r)
		return fmt.Sprintf("%d %s", w.Code, strings.TrimSpace(w.Body.String()))
	}

	var wg sync.WaitGroup
	for range 3 { // to samo żądanie trzy razy naraz
		wg.Go(func() { fmt.Println("równolegle:", wyslij("abc-123", `{"taryfa":"75 minut"}`)) })
	}
	wg.Wait()
	fmt.Println("inna treść:", wyslij("abc-123", `{"taryfa":"dobowy"}`))

	var n int
	db.QueryRow(ctx, `SELECT count(*) FROM zakupy`).Scan(&n)
	fmt.Println("zakupów w bazie:", n)
}
```

</details>

Program wymaga bazy PostgreSQL w `DATABASE_URL`. **Użyj pustej bazy testowej:** na starcie usuwa i tworzy od nowa tabele `zakupy` i `klucze_idempotentnosci`. Wysyła to samo żądanie trzy razy jednocześnie, a potem ten sam klucz z inną treścią:

```text
// Oczekiwane wyjście:
równolegle: 201 bilet 1 (75 minut)
równolegle: 201 bilet 1 (75 minut)
równolegle: 201 bilet 1 (75 minut)
inna treść: 422 ten klucz został użyty do innego żądania
zakupów w bazie: 1
```

Ten wzorzec zakłada, że cała operacja mieści się w bazie. Gdy w środku jest wywołanie operatora płatności, nie wolno trzymać przez ten czas transakcji. Wtedy klucz zapisuje się w osobnej, krótkiej transakcji ze stanem „w toku”, powtórka w tym stanie dostaje `409`, a operator otrzymuje własny klucz idempotentności. Klucze trzeba też przechowywać w rozdziale na klientów (klucz główny `(klient_id, klucz)`), żeby jeden nie odczytał odpowiedzi drugiego, i usuwać po ustalonym czasie, np. dobie.

## Ćwiczenia

Przy każdym połączeniu nazwij najpierw, kto zaczyna rozmowę i kto jest po drugiej stronie.

1. **Dobór protokołów w systemie SIP:** dobierz najbardziej odpowiedni protokół dla trzech połączeń: (a) wewnętrzne wywołanie `Ingest Service (Go)` → `ETA Engine (Go)` wykonywane 1 800 razy/s, (b) wysyłanie z serwera zmian tablicy odjazdów do przeglądarki pasażera (Angular), (c) publiczne API z listą linii i rozkładów dla zewnętrznych twórców aplikacji miejskich.
2. **Pułapka ponowienia `Idempotency-Key` z innym body:** klient wysłał `POST /tickets` z `Idempotency-Key: abc-123` na bilet ulgowy, a chwilę później przez błąd w aplikacji wysyła ten sam `Idempotency-Key: abc-123`, ale z innym payloadem JSON (bilet miesięczny). Jaki kod HTTP powinien zwrócić backend?

<details><summary>Rozwiązania referencyjne</summary>

1. - **(a) gRPC / Protobuf** — niskie zużycie CPU i pasma, silne typowanie między dwoma serwisami Go, propagacja `context` deadline.
   - **(b) Server-Sent Events (SSE)** — ruch płynie wyłącznie z serwera do przeglądarki, a `EventSource` sam łączy się ponownie i podaje serwerowi `Last-Event-ID`.
   - **(c) REST / JSON z dokumentacją OpenAPI 3.1 + `ETag` / `Cache-Control`** — niski próg wejścia dla zewnętrznych zespołów i łatwe cache'owanie na CDN.

   W punkcie (a) `1 800 razy/s` nie zmusza do gRPC: REST też by to udźwignął. Przewagą jest przede wszystkim kontrakt sprawdzany przy kompilacji. W małym zespole, który nie ma jeszcze narzędzi do `.proto`, zwykłe HTTP z JSON byłoby obronioną decyzją.
2. Backend powinien przechowywać obok klucza idempotentności również skrót `SHA-256` pierwotnego payloadu żądania i w razie niezgodności zwrócić **`422 Unprocessable Entity`** z komunikatem, że ten `Idempotency-Key` został już użyty do innej operacji. Szkic standardu IETF rozróżnia dwa przypadki: `422` dla innej treści i **`409 Conflict`** dla ponowienia, które przyszło, gdy pierwsze żądanie jeszcze trwa. Część API zwraca `409` w obu.

   Po cichu zwrócona odpowiedź z pierwszego zakupu byłaby gorsza: aplikacja uznałaby, że kupiła bilet miesięczny. Błąd ujawnia usterkę u klienta, zanim dowie się o niej pasażer przy kontroli.

</details>

## Ściągawka

| Zasada projektowania API | Konkretna realizacja |
|---|---|
| Publiczne API i SPA | REST/JSON + OpenAPI 3.1 + `ETag` |
| Wewnętrzne szybkie RPC w Go | gRPC lub ConnectRPC (Protobuf) |
| Push z serwera do WWW / tablic | **SSE** (jednokierunkowy) lub **WebSocket** (gdy wymagany pełny dupleks) |
| Bezpieczne ponowienia `POST` | Nagłówek `Idempotency-Key` zapisywany atomowo z efektem biznesowym |
| Duże kolekcje | Paginacja kursorowa (`cursor` + `limit <= 100`), nie „zwróć wszystko” |
| Zmiany w kontrakcie | Zmiany addytywne (nowe pola); istniejące pola nie zmieniają znaczenia |

## Podsumowanie

1. Dobieraj protokół do granicy systemu: REST/OpenAPI na zewnątrz, gRPC dla szybkiej komunikacji wewnętrznej, a SSE dla jednokierunkowych strumieni *real-time*.
2. Projektuj każde mutujące wywołanie sieciowe tak, jakby odpowiedź mogła zginąć, a klient ponowić żądanie (`Idempotency-Key`).
3. Rozwijaj kontrakty API addytywnie — dzięki temu rzadziej musisz utrzymywać równolegle kilka wersji.

<!-- nawigacja -->

---

**Poprzedni moduł:** [7. Cache'owanie w architekturze](07-cache-w-architekturze.md) · **Następny moduł:** [9. Wąskie gardła odczytu i zapisu (*read-heavy* vs *write-heavy*)](09-read-vs-write-heavy.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
