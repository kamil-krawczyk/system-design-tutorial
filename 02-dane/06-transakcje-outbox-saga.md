---
id: "6"
title: "Transakcje rozproszone, idempotencja i Saga"
difficulty: "advanced"
section: "02-dane"
prerequisites:
  - "02-dane/05-cap-pacelc-spojnosc.md"
---

# 6. Transakcje rozproszone, idempotencja i Saga

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [5. CAP, PACELC i modele spójności](05-cap-pacelc-spojnosc.md)
- **Cele nauki:**
  1. Zrozumieć, dlaczego protokół **Two-Phase Commit (2PC / XA)** między mikroserwisami i zewnętrznymi API źle wpływa na dostępność.
  2. Łączyć lokalne transakcje za pomocą **Transactional Outbox**, **idempotentnych konsumentów** oraz wzorca **Saga** (choreografia vs orkiestracja / **Temporal**).
  3. Projektować **akcje kompensujące** i pamiętać o braku izolacji (`ACD` bez `I`) w trakcie trwania Sagi.

---

Dopóki moduły `Rezerwacje`, `Płatności` i `Bilety` żyją w jednym modularnym monolicie ze wspólnym PostgreSQL-em, cały zakup zamykasz w jednej transakcji `BEGIN ... COMMIT`. Gdy rozdzielisz je na osobne serwisy z własnymi bazami danych (albo integrujesz się z zewnętrznym operatorem kart płatniczych, który nie weźmie udziału w twojej transakcji SQL), musisz zastąpić jedną transakcję ACID procesem rozproszonym.

Trudność polega na tym, że każdy krok może się udać, nie udać albo skończyć bez odpowiedzi, a proces prowadzący całość może paść pomiędzy dowolnymi dwoma krokami. Pasażer nie może przy tym zapłacić bez otrzymania biletu ani dostać biletu bez zapłaty.

Kod, który po prostu woła po kolei trzy usługi, działa dopóty, dopóki żadna nie zawodzi. Potem zostają zarezerwowane miejsca, za które nikt nie zapłacił, i obciążone karty bez biletów, a ktoś ręcznie porównuje raporty z trzech systemów. Moduł wyjaśnia, czemu nie da się tego załatwić jedną transakcją rozproszoną, a potem pokazuje układ, który to zastępuje: Sagę z kompensacjami, outbox i odbiorcę odpornego na powtórki. Kończy się tym, czego Saga nie daje w porównaniu ze zwykłą transakcją.

## 1. Dlaczego nie Two-Phase Commit (2PC)?

Protokół **2PC** daje atomowy `COMMIT` na dwóch bazach z pomocą koordynatora, czyli procesu, który zbiera od uczestników zgody i ogłasza wynik. **Atomowy** znaczy: zatwierdzone wszędzie albo nigdzie. W fazie `PREPARE` obie bazy zapisują zmiany, trzymają blokady i obiecują, że będą mogły je zatwierdzić. W fazie `COMMIT` koordynator ogłasza decyzję. **XA** to standard, przez który koordynator rozmawia z bazami.

Dlaczego w architekturze usługowej odchodzi się od 2PC?
1. **Niższa dostępność i przepustowość:** blokady wierszy trwają tak długo, jak odpowiada najwolniejszy uczestnik, a do zakończenia operacji muszą działać wszyscy naraz.
2. **Blokujący przypadek awarii koordynatora:** jeśli koordynator padnie po `PREPARE`, a przed rozesłaniem decyzji `COMMIT`, uczestnicy nie wiedzą, co zrobić, i trzymają blokady aż do jego powrotu lub ręcznej interwencji (*in-doubt transactions*).
3. **Brak wsparcia u zewnętrznych partnerów:** bramki płatności i zwykłe API HTTP nie udostępniają transakcji XA.

2PC nie jest błędem samym w sobie: wewnątrz rozproszonych baz działa, bo tam koordynator i uczestnicy są odporni na awarie. Problemem jest rozciąganie go na niezależne serwisy.

## 2. Wzorzec Saga + Transactional Outbox + Idempotentność

Zamiast jednej globalnej blokady rozbijamy proces biznesowy na **Sagę**: ciąg krótkich, **lokalnych transakcji ACID** w poszczególnych serwisach, gdzie w razie porażki kroku $K$ wykonujemy **akcje kompensujące**, które odwracają skutek kroków $K-1 \dots 1$. Dwa pozostałe elementy nazwane w nagłówku dbają o to, by kroki nie ginęły i nie wykonywały się podwójnie. **Transactional Outbox** zapisuje wiadomość do tabeli w tej samej transakcji co zmianę danych, a osobny proces wysyła ją dalej, co najmniej raz. **Idempotentny odbiorca** zapisuje `message_id` w tej samej transakcji co skutek i pomija powtórki.

Outbox rozwiązuje problem podwójnego zapisu. Gdyby serwis najpierw zatwierdził zmianę w bazie, a potem wysłał wiadomość do brokera, awaria pomiędzy zostawiłaby zmianę bez wiadomości. Odwrotna kolejność zostawiłaby wiadomość o czymś, co się nie wydarzyło. Zapis obu do jednej bazy w jednej transakcji nie zostawia takiej luki. „**Co najmniej raz**” (*at-least-once*) oznacza, że wiadomość dotrze, ale czasem dwukrotnie, stąd potrzeba idempotentności.

```mermaid
sequenceDiagram
    participant O as Orkiestrator Sagi (Go / Temporal)
    participant S as Serwis Miejsc
    participant P as Bramka Płatności
    participant T as Serwis Biletów PDF

    O->>S: 1. ZarezerwujMiejsce(order_id, seat=14A)
    S-->>O: OK (status = HELD)
    O->>P: 2. ObciazKarte(Idempotency-Key=order_id)
    alt Płatność udana
        P-->>O: OK (paid)
        O->>S: 3. PotwierdzMiejsce(order_id) -> CONFIRMED
        O->>T: 4. WystawBilet(order_id)
    else Płatność odrzucona
        P-->>O: DECLINED
        O->>S: 3b. KOMPENSACJA: ZwolnijMiejsce(order_id) -> CANCELLED
    else Timeout (wynik nieznany)
        O->>P: 3c. Ponów z tym samym Idempotency-Key, aż poznasz wynik
        Note over O,P: potem gałąź „udana” albo „odrzucona”
    end
```

### Choreografia vs Orkiestracja (i kiedy warto użyć Temporala)

- **Choreografia (serwisy reagują nawzajem na swoje zdarzenia przez broker):** dobra dla 2–3 luźno powiązanych kroków (np. *`UzytkownikZarejestrowany` → serwis e-mail wysyła powitanie*). Przy sześciu krokach z warunkami wycofywania **przebiegu procesu nie widać już w żadnym jednym miejscu kodu** — trzeba go składać z reakcji w kilku serwisach.
- **Orkiestracja (jeden jawny koordynator prowadzi kroki Sagi):** przebieg procesu i kompensacje są w jednym pliku Go. Przy prostych procesach wystarcza maszyna stanów w tabeli PostgreSQL + Outbox; przy długich procesach z wieloma limitami czasu i ponowieniami pomaga silnik *durable execution*, np. **Temporal**. Zapisuje historię wykonania funkcji Go i po awarii odtwarza ją od ostatniego kroku. Kosztem jest osobny klaster z bazą danych i wymóg, by kod procesu był deterministyczny.

**Maszyna stanów** to zbiór dozwolonych stanów zamówienia i przejść między nimi (np. `HELD → PAID → ISSUED`), zapisany tak, że po restarcie wiadomo, gdzie proces stanął. **Deterministyczny** kod przy ponownym wykonaniu z tą samą historią podejmuje te same decyzje, więc nie może sam czytać zegara ani losować liczb. Temporal daje do tego własne funkcje.

> **Pułapka (timeout to nie odmowa):** diagram rozdziela odmowę i timeout, bo po timeoucie nie wiadomo, czy bramka obciążyła kartę. Zwolnienie miejsca od razu może skończyć się tym, że pasażer zapłacił i nie ma biletu. Dlatego krok 3c najpierw ustala wynik: ponawia żądanie z tym samym `Idempotency-Key` albo pyta o status płatności. Dopiero potwierdzona odmowa uruchamia krok 3b. Jeśli zawiedzie krok po udanej płatności, kompensacja musi objąć także zwrot pieniędzy.

### Outbox i idempotentny odbiorca w kodzie

Trzy funkcje pokazują całą drogę wiadomości. `zloz` zapisuje zamówienie i wiersz w `outbox` w jednej transakcji. `wyslijZalegle` to **przekaźnik** (*relay*): osobna pętla, która bierze niewysłane wiersze, publikuje je i oznacza. `naliczPunkty` to odbiorca odporny na powtórki.

```go
// naliczPunkty to idempotentny odbiorca: znacznik i skutek w jednej transakcji.
func naliczPunkty(ctx context.Context, db *pgxpool.Pool, w wiadomosc) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`INSERT INTO przetworzone (wiadomosc_id) VALUES ($1) ON CONFLICT DO NOTHING`, w.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			fmt.Printf("wiadomość %d: powtórka, pomijam\n", w.ID)
			return nil
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO punkty (pasazer_id, ile)
			 SELECT pasazer_id, 10 FROM zamowienia WHERE id = $1
			 ON CONFLICT (pasazer_id) DO UPDATE SET ile = punkty.ile + excluded.ile`, w.Zamowienie)
		fmt.Printf("wiadomość %d: naliczono punkty\n", w.ID)
		return err
	})
}
```

Przekaźnik czyta z `FOR UPDATE SKIP LOCKED`, więc można uruchomić kilka jego kopii i nie wezmą tych samych wierszy. Oznaczenie `wyslano` zatwierdza się dopiero po publikacji. Awaria pomiędzy sprawia, że wiadomość pójdzie drugi raz, i dlatego odbiorca musi to znosić. Kolejność publikacji przy kilku kopiach przekaźnika nie jest gwarantowana.

<details><summary>Pełny program: <code>main.go</code></summary>

```go
// plik: main.go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const schemat = `
DROP TABLE IF EXISTS zamowienia, outbox, przetworzone, punkty;
CREATE TABLE zamowienia (id bigint PRIMARY KEY, pasazer_id bigint NOT NULL);
CREATE TABLE outbox (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    zamowienie   bigint NOT NULL,
    wyslano      timestamptz
);
CREATE TABLE przetworzone (wiadomosc_id bigint PRIMARY KEY);
CREATE TABLE punkty (pasazer_id bigint PRIMARY KEY, ile int NOT NULL);`

type wiadomosc struct{ ID, Zamowienie int64 }

// zloz zapisuje zamówienie i zamiar wysłania wiadomości w jednej transakcji.
func zloz(ctx context.Context, db *pgxpool.Pool, id, pasazer int64) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`INSERT INTO zamowienia (id, pasazer_id) VALUES ($1, $2)`, id, pasazer); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO outbox (zamowienie) VALUES ($1)`, id)
		return err
	})
}

// wyslijZalegle to przekaźnik: bierze niewysłane wiersze, publikuje i oznacza.
func wyslijZalegle(ctx context.Context, db *pgxpool.Pool, publikuj func(wiadomosc) error) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id, zamowienie FROM outbox WHERE wyslano IS NULL
			 ORDER BY id LIMIT 100 FOR UPDATE SKIP LOCKED`)
		if err != nil {
			return err
		}
		paczka, err := pgx.CollectRows(rows, pgx.RowToStructByPos[wiadomosc])
		if err != nil {
			return err
		}
		for _, w := range paczka {
			if err := publikuj(w); err != nil {
				return err // ROLLBACK: wiersze zostają i pójdą jeszcze raz
			}
			if _, err := tx.Exec(ctx,
				`UPDATE outbox SET wyslano = now() WHERE id = $1`, w.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// naliczPunkty to idempotentny odbiorca: znacznik i skutek w jednej transakcji.
func naliczPunkty(ctx context.Context, db *pgxpool.Pool, w wiadomosc) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`INSERT INTO przetworzone (wiadomosc_id) VALUES ($1) ON CONFLICT DO NOTHING`, w.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			fmt.Printf("wiadomość %d: powtórka, pomijam\n", w.ID)
			return nil
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO punkty (pasazer_id, ile)
			 SELECT pasazer_id, 10 FROM zamowienia WHERE id = $1
			 ON CONFLICT (pasazer_id) DO UPDATE SET ile = punkty.ile + excluded.ile`, w.Zamowienie)
		fmt.Printf("wiadomość %d: naliczono punkty\n", w.ID)
		return err
	})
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
	if err := zloz(ctx, db, 501, 7); err != nil {
		log.Fatal(err)
	}

	odbierz := func(w wiadomosc) error { return naliczPunkty(ctx, db, w) }

	// Przebieg 1: wiadomość dociera, ale przekaźnik "pada" przed COMMIT.
	err = wyslijZalegle(ctx, db, func(w wiadomosc) error {
		if err := odbierz(w); err != nil {
			return err
		}
		return errors.New("awaria po publikacji")
	})
	fmt.Println("przekaźnik:", err)

	// Przebieg 2: po restarcie przekaźnik wysyła tę samą wiadomość jeszcze raz.
	if err := wyslijZalegle(ctx, db, odbierz); err != nil {
		log.Fatal(err)
	}

	var punkty int
	if err := db.QueryRow(ctx, `SELECT ile FROM punkty WHERE pasazer_id = 7`).Scan(&punkty); err != nil {
		log.Fatal(err)
	}
	fmt.Println("punkty pasażera:", punkty)
}
```

</details>

Program wymaga bazy PostgreSQL w `DATABASE_URL`. **Użyj pustej bazy testowej:** na starcie usuwa i tworzy od nowa tabele `zamowienia`, `outbox`, `przetworzone` i `punkty`. Symuluje awarię przekaźnika zaraz po tym, jak wiadomość dotarła do odbiorcy:

```text
// Oczekiwane wyjście:
wiadomość 1: naliczono punkty
przekaźnik: awaria po publikacji
wiadomość 1: powtórka, pomijam
punkty pasażera: 10
```

Bez tabeli `przetworzone` pasażer miałby 20 punktów. W tym przykładzie odbiorca jest wywoływany wprost. W systemie z brokerem przekaźnik publikuje do brokera, a odbiorca potwierdza wiadomość dopiero po `COMMIT` swojej transakcji. Tabele `outbox` i `przetworzone` rosną, więc usuwaj z nich stare wiersze.

## 3. Pułapka braku Izolacji w Sadze (`ACD` zamiast `ACID`!)

W zwykłej transakcji **izolacja** sprawia, że inni nie widzą połowy twojej pracy. W Sadze każdy krok to osobna transakcja, więc połowę pracy widać.

> **Pułapka (Saga NIE MA litery `I` z `ACID`):** między Krokiem 1 (`status = 'HELD'`) a Krokiem 3 (`CONFIRMED` lub kompensacja `CANCELLED`) lokalna transakcja Kroku 1 jest już **zatwierdzona (`COMMIT`) i widoczna dla innych**. Gdyby Krok 1 od razu ustawił `status = 'SOLD'`, inny proces mógłby podjąć błędną decyzję na podstawie stanu, który sekundę później zostanie wycofany kompensacją.

Pomaga blokada zapisana w danych (*Semantic Lock*).
Wprowadź **jawny stan przejściowy** (`PENDING` / `HELD` / `RESERVED_UNTIL`). Inni klienci widzą, że miejsce `14A` jest chwilowo zablokowane w trwającym zakupie, ale księgowość i wysyłka biletu reagują dopiero na stan końcowy `CONFIRMED`. Każdy krok i każda kompensacja **muszą być idempotentne**, bo przy błędzie sieci orkiestrator wywoła `ZwolnijMiejsce(order_id)` dwa razy. Jeśli `HELD` wygasa po czasie, sprawdź też, co stanie się, gdy wygaśnie w trakcie płatności: potwierdzenie musi wtedy się nie udać i uruchomić zwrot, a nie zająć miejsce sprzedane już komuś innemu.

Kompensacja też może się nie udać, np. gdy bramka płatności nie przyjmuje zwrotu. Ponawiaj ją z rosnącymi odstępami, a po wyczerpaniu prób przekaż sprawę człowiekowi. Zamówienie, które utknęło w stanie pośrednim, musi być widoczne w monitoringu.

## Ćwiczenia

W obu zadaniach myśl o tym, co widział już ktoś spoza twojego systemu.

1. **Kompensacja nie to samo co `ROLLBACK`:** w kroku 3 pasażer dostał już e-mail „Twoja rezerwacja jest przetwarzana”, po czym krok 4 musiał wycofać Sagę. Dlaczego nie da się „cofnąć” wysłanego e-maila ani wykonanego przelewu jak w SQL `ROLLBACK`, i czym jest tu poprawna kompensacja?
2. **Najlepszy sposób na uniknięcie Sagi:** zanim zaprojektujesz 5-krokową Sagę między serwisami `Koszyk`, `Rezerwacje` i `Zniżki`, jakie pytanie o granice serwisów warto zadać najpierw?

<details><summary>Rozwiązania referencyjne</summary>

1. `ROLLBACK` działa, bo nikt spoza transakcji nie widział jeszcze zmian. E-mail został już przeczytany, a przelew zaksięgowany w innym systemie. Akcja kompensująca to **nowa operacja biznesowa o przeciwnym skutku**: zlecenie zwrotu środków (*refund*) z osobnym śladem księgowym oraz wysłanie wiadomości informującej o anulowaniu zamówienia i zwrocie wpłaty.

   Z tego wynika praktyczna reguła: kroki, których nie da się sensownie skompensować (e-mail z biletem, wydruk, wypłata), ustawiaj na końcu Sagi, po wszystkich, które mogą zawieść.
2. *„Czy `Koszyk`, `Rezerwacje` i `Zniżki` muszą być trzema osobnymi mikroserwisami z osobnymi bazami danych?”* Jeśli rozwija je ten sam zespół i mają ten sam profil skalowania, połączenie ich w jeden serwis / kontekst z jedną bazą PostgreSQL zamienia 5-krokową Sagę w jedną transakcję SQL `BEGIN ... COMMIT`.

   **Kontekst** to wydzielony obszar domeny z własnym modelem i językiem (więcej w części o architekturze). Gdy dane muszą zmieniać się razem, to mocna wskazówka, że należą do jednego.

</details>

## Ściągawka

| Mechanizm | Rola w transakcjach rozproszonych |
|---|---|
| **Two-Phase Commit (2PC)** | Unikaj między serwisami — sprzęga dostępność i trzyma blokady przez sieć |
| **Transactional Outbox** | Gwarantuje atomowy zapis zmiany stanu w DB i publikację zdarzenia wyjściowego |
| **Idempotent Receiver** | Tabela `processed_messages(message_id PK)` chroni konsumenta przed duplikatami *at-least-once* |
| **Saga (Choreografia)** | 2–3 proste, luźne reakcje na zdarzenie domenowe |
| **Saga (Orkiestracja / Temporal)** | Wielokrokowe procesy z warunkami, timeoutami i kompensacjami w jednym miejscu |
| **Semantic Lock (`PENDING`/`HELD`)** | Jawny stan pośredni zastępujący brakującą w Sadze izolację `I` |

## Podsumowanie

1. Najpierw sprawdź, czy transakcji rozproszonej da się uniknąć przez inne granice modułów (jeden agregat / spójny proces transakcyjny w jednej bazie PostgreSQL).
2. Gdy musisz przeciąć granice systemów (np. zewnętrzne płatności), używaj **Sagi** opartej na Outboxie, kluczach idempotentności i idempotentnych akcjach kompensujących.
3. Projektuj jawne stany przejściowe (`HELD` z czasem wygaśnięcia TTL), ponieważ kroki Sagi zatwierdzają zmiany od razu i nie są od siebie odizolowane.

<!-- nawigacja -->

---

**Poprzedni moduł:** [5. CAP, PACELC i modele spójności](05-cap-pacelc-spojnosc.md) · **Następny moduł:** [7. Architektura danych, Event Sourcing i ewolucja schematu](07-event-sourcing-ewolucja.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
