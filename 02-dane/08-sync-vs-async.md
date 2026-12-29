---
id: "8"
title: "Komunikacja synchroniczna vs asynchroniczna"
difficulty: "intermediate"
section: "02-dane"
prerequisites:
  - "02-dane/07-event-sourcing-ewolucja.md"
---

# 8. Komunikacja synchroniczna vs asynchroniczna

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [7. Architektura danych, Event Sourcing i ewolucja schematu](07-event-sourcing-ewolucja.md)
- **Cele nauki:**
  1. Rozumieć **sprzężenie czasowe (*temporal coupling*)**: dlaczego łańcuch synchronicznych wywołań HTTP/gRPC może zamienić spowolnienie pobocznego serwisu w awarię całego systemu.
  2. Decydować, co **musi** pozostać synchroniczne, a co przenieść na komunikację asynchroniczną.
  3. Stosować **budżet czasu (*Deadline Propagation*)** w Go (`context.WithTimeout` po HTTP/gRPC).

---

Załóżmy, że Serwis Zakupu wywołuje po kolei przez HTTP: `1. Płatności → 2. Generator PDF → 3. Serwer E-mail → 4. System Faktur → 5. System Lojalnościowy`, a użytkownik czeka na wynik całości. Serwer e-mail zaczyna odpowiadać po 25 sekundach i nagle **pasażerowie nie mogą kupić biletu**. Goroutines i połączenia Serwisu Zakupu czekają na wysyłkę maila, więc brakuje ich dla nowych zakupów.

To koszt **sprzężenia czasowego (*temporal coupling*)**: operacja się uda tylko wtedy, gdy wszyscy uczestnicy działają w tej samej chwili.

Zwróć uwagę, że awaria zaczęła się w elemencie, bez którego bilet da się sprzedać. Kolejność i sposób wywołań zrobiły z pobocznej funkcji warunek działania głównej.

Takie łańcuchy powstają po jednym wywołaniu naraz. Każde dodane do obsługi zakupu wygląda niewinnie i działa na testach, aż któreś z nich zwolni. Moduł pokazuje, jak podzielić pracę na to, co musi się wydarzyć przed odpowiedzią, i resztę, a dla części, która zostaje synchroniczna, jak przekazywać między serwisami wspólny limit czasu. Jest do tego kod w Go.

## 1. Synchronicznie (Request/Response) vs Asynchronicznie (Kolejka / Zdarzenie)

Przy komunikacji **synchronicznej** wysyłasz pytanie i czekasz na odpowiedź. Przy **asynchronicznej** zostawiasz wiadomość u pośrednika i idziesz dalej, a odbiorca zajmie się nią, gdy będzie mógł. Chodzi o to, czy na wynik czeka proces biznesowy, a nie o to, czy kod w Go blokuje goroutine. Każdy model ma swoje miejsce i swoją cenę:

| Cecha | Komunikacja synchroniczna (HTTP / gRPC) | Komunikacja asynchroniczna (Outbox / Broker / Kolejka) |
|---|---|---|
| **Sprzężenie czasowe** | **Silne** — odbiorca musi działać w chwili wywołania | **Brak** — odbiorca może być w trakcie restartu i odbierze wiadomość po powrocie |
| **Obsługa pików ruchu** | Pik `10×` trafia bezpośrednio w zależność (ryzyko kaskadowego przeciążenia) | Kolejka wyrównuje obciążenie (***load leveling***): workery pracują w swoim tempie, a zaległość czeka |
| **Prostota dla UI / klienta** | Wysoka — od razu dostajesz wynik lub błąd | Wymaga wzorców UI: `202 Accepted`, odpytywania o status lub SSE; o późniejszym błędzie trzeba użytkownika osobno powiadomić |
| **Debugowanie** | Wiadomo, kto wywołał i kiedy | Wymaga propagacji `trace_id` w nagłówkach wiadomości i monitorowania kolejki nieudanych wiadomości (DLQ, moduł 9) |

Asynchroniczność nie usuwa zależności, tylko przenosi ją w czasie. Serwer e-mail nadal musi kiedyś zadziałać, a w systemie dochodzi broker, który sam może zawieść.

### Praktyczna reguła podziału ścieżki żądania
Gdy użytkownik klika przycisk w aplikacji:
1. **Zostaw synchronicznie wyłącznie minimum niezbędne do podjęcia decyzji Tak/Nie i utrwalenia faktu** (np. walidacja wejścia, sprawdzenie dostępności miejsca w bazie, autoryzacja płatności / zapis zlecenia + wpis do `outbox` → odpowiedź `200`/`201`). Autoryzacja płatności jest wywołaniem zewnętrznym i potrwa dłużej niż reszta, ale bez niej nie ma decyzji.
2. **Wszystkie skutki uboczne (*side effects*) przenieś na ścieżkę asynchroniczną**: generowanie PDF-a, wysyłkę e-maila/SMS-a, wystawienie faktury w zewnętrznym ERP, przeliczenie punktów lojalnościowych, aktualizację hurtowni analitycznej.

**ERP** to system do zarządzania firmą (księgowość, faktury, magazyn). Test na skutek uboczny jest prosty: czy zakup jest ważny, nawet jeśli ten krok wykona się za godzinę?

## 2. Budżet czasu (*Deadline Budget*) na ścieżce synchronicznej

Tam, gdzie komunikacja **musi** być synchroniczna (np. `API Gateway` → `Wyszukiwarka Połączeń` → `Silnik Cennika`), przekazuj dalej **wspólny termin (*Deadline Propagation*)**, zamiast ustawiać na każdym kroku niezależny timeout, np. 5 sekund. Każdy serwis wie wtedy, ile czasu zostało z budżetu klienta:

```mermaid
sequenceDiagram
    participant U as Klient (czeka maks. 1000 ms!)
    participant GW as API Gateway (Go)
    participant S1 as Serwis Tras (Go)
    participant S2 as Serwis Cen (Go)

    U->>GW: GET /connections (budżet: 1000 ms)
    Note over GW: Zużyto 50 ms -> zostało 950 ms
    GW->>S1: gRPC FindRoutes (grpc-timeout: 950ms)
    Note over S1: Obliczenia grafu zajęły 880 ms -> zostało TYLKO 70 ms!
    S1->>S2: gRPC PriceRoutes (grpc-timeout: 70ms)
    Note over S2: Widzi budżet 70 ms: jeśli nie zdąży,<br/>przerywa ctx.Done() zamiast mielić bazę przez 5 sekund!
```

W Go termin podróżuje w `context.Context`: `context.WithTimeout` ustawia go na wejściu, a każda funkcja, która dostaje ten `ctx` (zapytanie do bazy, wywołanie gRPC), przerywa pracę po jego upływie. Jeśli wiesz, że krok potrzebuje co najmniej 100 ms, a zostało 70, możesz od razu zwrócić błąd albo wynik częściowy, np. trasy bez cen.

> **Pułapka (praca dla klienta, który już się rozłączył):** jeśli Klient ma timeout `1 s`, a Serwis Cen ma lokalnie wpisany sztywny `timeout = 10 s` bez propagacji deadline'u, to klient po sekundzie rezygnuje i klika „Odśwież”, wysyłając **drugie** żądanie. Serwis Cen jeszcze przez 9 sekund zajmuje CPU i połączenia z bazą dla odpowiedzi, której nikt nie odbierze. W gRPC termin przechodzi dalej nagłówkiem `grpc-timeout`, o ile przekażesz do wywołania otrzymany `ctx`, a nie `context.Background()`. W HTTP takiego nagłówka nie ma: `r.Context()` zostanie anulowany po zamknięciu połączenia, ale pozostały budżet trzeba przekazać samodzielnie. Przekazuj czas, który został, a nie godzinę, bo zegary maszyn się różnią (moduł 11).

### Jak to wygląda w kodzie

Potrzebne są cztery drobne elementy. Po stronie wywołującego: **ustawić termin** na wejściu i **dopisać do żądania, ile czasu zostało**. Po stronie serwera: **odtworzyć termin** z nagłówka i **sprawdzić go przed kosztownym krokiem**. gRPC sam przesyła pozostały czas i odtwarza termin na serwerze, a ustawienie terminu i sprawdzenie go przed kosztownym krokiem zostają po twojej stronie. W HTTP piszesz je raz, jako wspólne funkcje dla wszystkich serwisów.

Wysyłanie. `http.NewRequestWithContext` sprawia, że po upływie terminu klient przestaje czekać, a nagłówek mówi serwerowi, ile ma czasu:

```go
// wywolaj wysyła żądanie i przekazuje dalej czas, który jeszcze został.
func wywolaj(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	if termin, ok := ctx.Deadline(); ok {
		req.Header.Set(naglowek, strconv.FormatInt(time.Until(termin).Milliseconds(), 10))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	tresc, err := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	return string(tresc), err
}
```

Odbieranie. Middleware zamienia nagłówek z powrotem na termin w kontekście żądania, a funkcja `wymagaj` pozwala zrezygnować z kroku, na który i tak nie starczy czasu:

```go
// zBudzetem odtwarza po stronie serwera termin przysłany w nagłówku.
func zBudzetem(dalej http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ms, err := strconv.Atoi(r.Header.Get(naglowek)); err == nil && ms >= 0 {
			ctx, anuluj := context.WithTimeout(r.Context(), time.Duration(ms)*time.Millisecond)
			defer anuluj()
			r = r.WithContext(ctx)
		}
		dalej(w, r)
	}
}

// wymagaj odmawia startu, gdy na krok zostało mniej czasu, niż on potrzebuje.
func wymagaj(ctx context.Context, ile time.Duration) error {
	if termin, ok := ctx.Deadline(); ok && time.Until(termin) < ile {
		return errZaMaloCzasu
	}
	return nil
}
```

Program poniżej stawia dwa serwery na lokalnych portach (tras i cen) i pyta o trasę z budżetem `1 s`, przy trzech różnych czasach liczenia tras:

<details><summary>Pełny program: <code>main.go</code></summary>

```go
// plik: main.go
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"time"
)

const naglowek = "X-Budzet-Ms"

var errZaMaloCzasu = errors.New("za mało czasu")

// wywolaj wysyła żądanie i przekazuje dalej czas, który jeszcze został.
func wywolaj(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	if termin, ok := ctx.Deadline(); ok {
		req.Header.Set(naglowek, strconv.FormatInt(time.Until(termin).Milliseconds(), 10))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	tresc, err := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	return string(tresc), err
}

// zBudzetem odtwarza po stronie serwera termin przysłany w nagłówku.
func zBudzetem(dalej http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ms, err := strconv.Atoi(r.Header.Get(naglowek)); err == nil && ms >= 0 {
			ctx, anuluj := context.WithTimeout(r.Context(), time.Duration(ms)*time.Millisecond)
			defer anuluj()
			r = r.WithContext(ctx)
		}
		dalej(w, r)
	}
}

// pracuj udaje obliczenia, które można przerwać.
func pracuj(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// wymagaj odmawia startu, gdy na krok zostało mniej czasu, niż on potrzebuje.
func wymagaj(ctx context.Context, ile time.Duration) error {
	if termin, ok := ctx.Deadline(); ok && time.Until(termin) < ile {
		return errZaMaloCzasu
	}
	return nil
}

func main() {
	ceny := httptest.NewServer(zBudzetem(func(w http.ResponseWriter, r *http.Request) {
		termin, _ := r.Context().Deadline()
		fmt.Printf("  serwis cen dostał ok. %v\n", time.Until(termin).Round(10*time.Millisecond))
		if err := wymagaj(r.Context(), 100*time.Millisecond); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, "4,40 zł")
	}))
	defer ceny.Close()

	for _, liczenieTras := range []time.Duration{100, 930, 1200} {
		liczenieTras *= time.Millisecond
		trasy := httptest.NewServer(zBudzetem(func(w http.ResponseWriter, r *http.Request) {
			if err := pracuj(r.Context(), liczenieTras); err != nil {
				http.Error(w, err.Error(), http.StatusGatewayTimeout)
				return
			}
			cena, err := wywolaj(r.Context(), ceny.URL)
			if err != nil {
				cena = "brak ceny"
			}
			fmt.Fprintf(w, "trasa Dworzec -> Lotnisko, %s", cena)
		}))

		fmt.Printf("liczenie tras %v:\n", liczenieTras)
		ctx, anuluj := context.WithTimeout(context.Background(), time.Second)
		odpowiedz, err := wywolaj(ctx, trasy.URL)
		anuluj()
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			fmt.Println("  klient: przekroczony termin")
		case err != nil:
			fmt.Println("  klient:", err)
		default:
			fmt.Println("  klient:", odpowiedz)
		}
		trasy.Close()
	}
}
```

</details>

```text
// Przykładowe wyjście (milisekundy zależą od maszyny):
liczenie tras 100ms:
  serwis cen dostał ok. 900ms
  klient: trasa Dworzec -> Lotnisko, 4,40 zł
liczenie tras 930ms:
  serwis cen dostał ok. 70ms
  klient: trasa Dworzec -> Lotnisko, brak ceny
liczenie tras 1.2s:
  klient: przekroczony termin
```

Trzy przebiegi to trzy zachowania, które warto zaprojektować świadomie. Gdy czasu jest dość, klient dostaje pełną odpowiedź. Gdy zostało za mało na ceny, dostaje trasę bez ceny, bo to nadal użyteczne. Gdy same trasy nie mieszczą się w budżecie, serwis cen nie jest w ogóle wywoływany, a praca nad trasami zostaje przerwana przez `ctx.Done()`.

Nagłówek niesie czas, jaki został w chwili wysłania, więc serwer uważa, że ma go o czas przesłania więcej. Nie szkodzi to: termin po stronie klienta nadal obowiązuje i on rozstrzyga. Ufaj takiemu nagłówkowi tylko od własnych serwisów, a na brzegu systemu ustawiaj budżet od nowa, bo inaczej obcy klient poprosi o godzinę.

## Ćwiczenia

Przy każdym kroku zapytaj, czy użytkownik musi znać jego wynik, zanim zamknie aplikację.

1. **Rozcięcie synchronicznego łańcucha:** przy zgłaszaniu usterki przystanku przez pasażera aplikacja robi obecnie synchronicznie: (a) walidacja tokenu i pól formularza, (b) zapis zgłoszenia w PostgreSQL, (c) przeskalowanie wgranego zdjęcia w 3 rozdzielczościach, (d) wysłanie powiadomienia do systemu ticketowego Jira ekipy serwisowej, (e) wysłanie e-maila z numerem zgłoszenia. Które kroki zostawisz w synchronicznym `POST /reports`, a które przeniesiesz do tła?
2. **Pułapka „asynchronicznego logowania użytkownika”:** dlaczego samo logowanie (`POST /auth/login`) albo odczyt szczegółów kupowanego biletu **nie powinny** być zamieniane na kolejkę z `202 Accepted`?

<details><summary>Rozwiązania referencyjne</summary>

1. W synchronicznym żądaniu zostają wyłącznie **(a) walidacja** oraz **(b) zapis zgłoszenia + wpisu do `outbox` w PostgreSQL** (samo zdjęcie idzie bezpośrednio do magazynu obiektowego przez Presigned URL). Kroki **(c) generowanie miniatur**, **(d) wysyłka do Jiry** (system zewnętrzny, z własnymi przestojami) oraz **(e) e-mail potwierdzający** wykonują asynchroniczne workery w tle. Pasażer dostaje numer zgłoszenia od razu, nawet gdy Jira jest niedostępna.

   Dochodzi za to nowy obowiązek: zgłoszenie, którego nie udało się przekazać do Jiry mimo ponowień, musi ktoś zobaczyć. Inaczej pasażer ma numer, a ekipa serwisowa nic nie wie.
2. Ponieważ użytkownik **czeka na wynik, od którego zależy następny krok na ekranie**. Kolejka z odpytywaniem o status wydłużyłaby to czekanie i skomplikowała frontend, a operacja i tak jest krótka.

   Asynchroniczność ma sens, gdy użytkownik może odejść i wrócić po wynik. Tu nie ma dokąd odejść.

</details>

## Ściągawka

| Pytanie decyzyjne | Wybierz Synchronicznie (HTTP/gRPC) | Wybierz Asynchronicznie (Outbox/Broker) |
|---|---|---|
| Czy użytkownik potrzebuje wyniku *teraz*, by przejść dalej w UI? | **Tak** (logowanie, wyszukiwanie, walidacja) | **Nie** (PDF, e-mail, faktura, analityka, webhook) |
| Czy zależność jest zewnętrznym systemem o niskiej dostępności (ERP, SMS)? | Unikaj na ścieżce, na której czeka użytkownik | **Tak** — kolejka z ponowieniami |
| Czy ruch miewa krótkie piki `10–20×`? | Wymaga skalowania całej ścieżki pod szczyt | **Tak** — kolejka wygładza pik (*load leveling*) |
| Ochrona zasobów w łańcuchu wywołań | Propagacja malejącego **Deadline Budget** (`ctx`) | Limit rozmiaru kolejki + *backpressure* (moduł 10) |

## Podsumowanie

1. Używaj komunikacji synchronicznej do szybkich odczytów i walidacji, a powolne i zewnętrzne skutki uboczne przenoś na ścieżkę asynchroniczną.
2. Na każdej ścieżce synchronicznej propaguj malejący budżet czasu (`context.Context` / `grpc-timeout`), aby kolejne serwisy nie pracowały dla klienta, który już nie czeka.
3. Asynchroniczność usuwa sprzężenie czasowe, ale wymaga monitorowania opóźnienia kolejki (*consumer lag*) oraz idempotentnych konsumentów.

<!-- nawigacja -->

---

**Poprzedni moduł:** [7. Architektura danych, Event Sourcing i ewolucja schematu](07-event-sourcing-ewolucja.md) · **Następny moduł:** [9. Message brokery i architektura sterowana zdarzeniami (EDA)](09-eda-brokery.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
