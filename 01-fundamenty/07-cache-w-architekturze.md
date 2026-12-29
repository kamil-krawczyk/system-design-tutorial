---
id: "7"
title: "Cache'owanie w architekturze"
difficulty: "intermediate"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/06-load-balancing-discovery.md"
---

# 7. Cache'owanie w architekturze

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [6. Load balancing i *service discovery*](06-load-balancing-discovery.md)
- **Cele nauki:**
  1. Wykorzystywać wszystkie warstwy pamięci podręcznej (przeglądarka HTTP `ETag`/`Cache-Control` → CDN → lokalny L1 w RAM Go → współdzielony L2 Redis).
  2. Dobierać właściwą strategię odczytu/zapisu (*Cache-Aside*, *Write-Through*, *Write-Behind*) oraz bezpiecznej inwalidacji.
  3. Chronić bazę danych przed typowymi awariami: **Cache Stampede (*Thundering Herd*)**, **Cache Penetration** oraz **Hot Key** (jeden klucz, na który przypada duża część ruchu).

---

Tablica na dworcu centralnym pyta o najbliższe odjazdy, a razem z nią tysiące telefonów. Odpowiedź dla wszystkich jest taka sama i przez kilka sekund się nie zmienia, a baza i tak liczy ją od nowa za każdym razem.

Cache trzyma kopię wyniku bliżej tego, kto o niego pyta, więc baza nie musi liczyć go od nowa. Przy powtarzalnych odczytach zdejmuje z PostgreSQL-a większość zapytań i skraca odpowiedź z kilkudziesięciu milisekund do ułamka milisekundy. Kopia ma jednak dwa koszty. Może być nieaktualna, np. pokazać pasażerom starą cenę. A gdy wygaśnie popularny klucz, wszystkie żądania o niego trafiają do bazy jednocześnie.

Słownik modułu: **trafienie** (*hit*) to odpowiedź znaleziona w cache, **chybienie** (*miss*) to sytuacja, w której trzeba sięgnąć do źródła, **TTL** to czas życia wpisu, a **inwalidacja** to jego unieważnienie, gdy dane się zmieniły. Przed dodaniem cache zapytaj: jak stare dane mogą być tu pokazane bez szkody? Jeśli odpowiedź brzmi „wcale”, jak przy saldzie przed pobraniem pieniędzy, cache nie jest tym, czego potrzebujesz.

Dalej zobaczysz, gdzie kopia może leżeć, kto i kiedy ją zapisuje, trzy sposoby, w jakie cache potrafi przewrócić bazę, i kod w Go, który łączy najważniejsze obrony.

## 1. Cztery piętra cache'owania w architekturze

Redis to dopiero czwarte miejsce, w którym można trzymać kopię. Od najbliższego użytkownikowi:

```mermaid
flowchart LR
    B["1. Przeglądarka / Mobile<br/>(Cache-Control, ETag -> 304)"] --> CDN["2. CDN / Reverse Proxy<br/>(statyczne pliki, publiczne JSON-y)"]
    CDN --> L1["3. Cache L1 w RAM Go<br/>( ~100 ns, słowniki z krótkim TTL)"]
    L1 --> L2["4. Cache L2: Redis / Valkey<br/>( ~0.5 ms, wspólny dla instancji)"]
    L2 --> DB[("PostgreSQL<br/>(Source of Truth)")]
```

Im bliżej użytkownika leży kopia, tym taniej ją odczytać i tym trudniej ją unieważnić. Z Redisa usuniesz klucz jednym poleceniem, a do cudzej przeglądarki, która dostała `max-age=3600`, nie masz przez godzinę żadnego dostępu.

1. **HTTP Cache u klienta (`Cache-Control`, `ETag` + `If-None-Match` → `304 Not Modified`):** lista wszystkich przystanków w mieście zmienia się raz na tydzień. Wysyłając nagłówek `ETag: "v42"` (identyfikator wersji odpowiedzi), oszczędzasz transfer: klient odsyła go przy kolejnym pytaniu i jeśli lista się nie zmieniła, serwer odsyła samo `304` bez treści. Baza też odpoczywa, ale tylko wtedy, gdy wersję potrafisz sprawdzić bez liczenia całej odpowiedzi.
2. **CDN / Brzegowe proxy:** przejmuje paczki mapowe, pliki JS/CSS Angulara oraz publiczne odpowiedzi z krótkim `s-maxage=5` (czas życia w cache współdzielonych, a nie w przeglądarce). Gdy 10 000 osób wychodzi ze stadionu i otwiera mapę utrudnień, odpowiada im brzeg, a do API dociera ok. jedno żądanie na 5 sekund z każdego węzła CDN, o ile węzeł skleja równoległe zapytania o ten sam zasób. Nie wolno w ten sposób wystawiać odpowiedzi zależnych od użytkownika (`Cache-Control: private` lub `no-store`), bo jedna osoba dostałaby dane drugiej.
3. **L1 In-Memory w procesie Go:** dostęp w `~100 nanosekund` bez serializacji JSON i bez skoku po sieci. Pasuje do małych, rzadko zmienianych słowników (np. konfiguracja stref, graf przystanków z TTL 15–60 s + unieważnianie przez `LISTEN/NOTIFY`). Każda instancja ma własną kopię, więc przez chwilę mogą się różnić.
4. **L2 Współdzielony (Redis / Valkey):** dostęp w `~0,5 ms` po sieci LAN; spójny widok dla wszystkich `N` replik twojego serwisu Go i duży zasób pamięci (gigabajty). Valkey to otwarte rozgałęzienie Redisa z tym samym protokołem.

Nie potrzebujesz wszystkich czterech naraz. Każde piętro to kolejne miejsce, w którym może zostać stara wartość, i kolejne pytanie przy diagnozie „dlaczego użytkownik widzi nieaktualne dane?”.

## 2. Wzorce współpracy z bazą i bezpieczna inwalidacja

Wzorce różnią się tym, kto i kiedy zapisuje do cache'u:

- **Cache-Aside (Lazy Loading — rozsądny domyślny wybór):**
  - *Odczyt:* aplikacja sprawdza Redis → jeśli `HIT`, zwraca dane; jeśli `MISS`, czyta z PostgreSQL, zapisuje wynik w Redisie **z obowiązkowym TTL** i zwraca klientowi.
  - *Zapis:* aplikacja zapisuje zmianę w PostgreSQL (`COMMIT`) i **usuwa (`DEL`) klucz z Redisa** (zamiast nadpisywać go w Redisie).
  > **Pułapka (dlaczego `DEL` po zapisie do bazy jest bezpieczniejszy niż `SET`?):** jeśli dwa współbieżne żądania A i B robią `UPDATE` w bazie, a potem `SET` w Redisie, możliwa jest kolejność: `A zapisuje w DB → B zapisuje w DB → B robi SET w Redis → spóźnione A robi SET w Redis` — i w cache'u zostaje nieaktualna wartość A aż do końca TTL. Po `DEL` kolejny odczyt sam pobierze zatwierdzony stan z bazy. `DEL` też nie jest szczelny. Odczyt mógł pobrać starą wartość tuż przed `COMMIT`, a zapisać ją w Redisie tuż po `DEL`. Proces może też paść między `COMMIT` a `DEL`. W obu przypadkach stary wpis znika dopiero po TTL, dlatego TTL jest obowiązkowy.
- **Write-Through (zapis przez cache):** każdy zapis od razu aktualizuje i bazę, i cache, więc odczyt zaraz po zapisie trafia w świeży wpis. Zapis trwa dłużej, w pamięci lądują też dane, o które nikt nie zapyta, a jeśli obie operacje robi aplikacja, wraca opisany wyżej problem kolejności.
- **Write-Behind (zapis opóźniony wsadowo z bufora):** zapis trafia do cache'u, a do bazy dopiero po chwili, paczką. Szybki dla liczników odsłon, ale awaria Redisa przed zrzutem gubi ostatnie zapisy, więc nie nadaje się do płatności.

Cache-Aside ma jeszcze jedną zaletę: aplikacja działa także wtedy, gdy wpisu nie ma, więc utrata zawartości Redisa pogarsza wydajność, a nie poprawność.

## 3. Trzy katastrofy produkcyjne cache'u i jak im zapobiec

Wszystkie trzy kończą się tak samo: ruch, który miał zatrzymać się na cache, dociera do bazy naraz. Różnią się przyczyną, więc i obroną.

1. **Cache Stampede (*Thundering Herd*, tłum na jednym kluczu):**
   Klucz `tablica:dworzec_centralny` (odpytywany `800 razy/s`) wygasa dokładnie o `08:00:00.000`. W ciągu pierwszych `20 ms`, zanim pierwsze zapytanie zdąży policzyć wynik w PostgreSQL i wpisać go do Redisa, **wszystkie 16 żądań, które w tym czasie nadejdą, widzi `CACHE MISS` i uderza jednocześnie tym samym ciężkim zapytaniem w bazę**.
   - *Obrona:*
     - w Go użyj **`golang.org/x/sync/singleflight`** — w obrębie jednej instancji równoległe żądania o ten sam klucz czekają na jedno zapytanie i dzielą się wynikiem. Dzielą się też błędem, a jeśli zapytanie używa `ctx` pierwszego żądania, jego rozłączenie przerwie pracę wszystkim — daj mu własny kontekst z limitem czasu.
     - dodaj **losowy jitter do TTL** (np. `TTL = 60s + rand(0..10s)`), aby tysiąc kluczy załadowanych przy starcie nie wygasło w tej samej sekundzie,
     - najczęściej czytane klucze odświeżaj w tle: przed wygaśnięciem albo tuż po nim, podając w tym czasie starą wartość (*stale-while-revalidate*).
2. **Cache Penetration (atak nieistniejącymi ID):**
   Bot odpytuje `/api/przystanki/9999991`, `9999992`, ... Ponieważ rekordu nie ma w bazie, prosty kod nic nie zapisuje w cache'u i cały ruch bota trafia do PostgreSQL.
   - *Obrona:* waliduj format ID na wejściu i cache'uj również negatywny wynik („brak rekordu” — *negative caching*) z krótkim `TTL = 15–30 s`. Gdy bot za każdym razem podaje inne ID, *negative caching* nie pomoże, a tylko zapełni pamięć. Wtedy potrzebny jest limit żądań na klienta.
3. **Cache Avalanche (masowe wygaśnięcie kluczy lub awaria węzła Redis):**
   Traktuj cache jako **przyspieszenie, a nie warunek działania systemu**. Jeśli Redis zniknie, cały ruch pójdzie do bazy, więc ogranicz liczbę równoczesnych zapytań (*bulkhead*) i odrzucaj nadmiar (*load shedding*). Oba mechanizmy opisuje następna część tutorialu.

**Hot Key** to pokrewny kłopot: klucz jest w cache'u, ale pyta o niego tyle żądań, że wysyca się pojedynczy węzeł Redisa. Dokładanie shardów nie pomaga, bo klucz leży na jednym z nich. Pomaga kopia w pamięci procesu (L1) z TTL rzędu sekundy.

Żeby wiedzieć, czy cache w ogóle pracuje, mierz **współczynnik trafień** (*hit ratio*). Cache z 20% trafień dokłada skok sieciowy i ryzyko nieaktualności, a bazy prawie nie odciąża.

## 4. *Cache-aside* z `singleflight` w Go

Poniższy kod łączy w jednym typie trzy obrony z tego modułu: skończony TTL, losowy jitter i jedno zapytanie na klucz przy chybieniu. Cache jest tu mapą w pamięci (piętro L1), ale schemat z Redisem jest taki sam, zmieniają się tylko dwie funkcje `odczytaj` i `zapisz`.

```go
// Pobierz to cache-aside: trafienie z pamięci, przy chybieniu jedno zapytanie na klucz.
func (c *cache) Pobierz(ctx context.Context, klucz string,
	zBazy func(context.Context, string) (string, error)) (string, error) {

	if v, ok := c.odczytaj(klucz); ok {
		return v, nil
	}
	wynik := c.grupa.DoChan(klucz, func() (any, error) {
		// Osobny kontekst: rozłączenie pierwszego klienta nie przerywa pracy innym.
		ctx, anuluj := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer anuluj()
		v, err := zBazy(ctx, klucz)
		if err != nil {
			return "", err
		}
		c.zapisz(klucz, v)
		return v, nil
	})
	select {
	case r := <-wynik:
		if r.Err != nil {
			return "", r.Err
		}
		return r.Val.(string), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
```

Czytaj to od góry. Trafienie kończy funkcję od razu. Przy chybieniu `DoChan` uruchamia funkcję tylko dla pierwszego wywołującego o danym kluczu, a pozostali dostają kanał, na którym pojawi się ten sam wynik. `context.WithoutCancel` odcina wspólną pracę od anulowania pierwszego żądania i daje jej własny limit. `select` na końcu pozwala każdemu czekającemu zrezygnować osobno, gdy jego termin minie.

<details><summary>Pełny program: <code>main.go</code> (porównanie z wersją naiwną)</summary>

```go
// plik: main.go
package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
)

type wpis struct {
	wartosc string
	do      time.Time
}

type cache struct {
	mu    sync.RWMutex
	dane  map[string]wpis
	grupa singleflight.Group
	ttl   time.Duration
}

func (c *cache) odczytaj(klucz string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	w, ok := c.dane[klucz]
	return w.wartosc, ok && time.Now().Before(w.do)
}

func (c *cache) zapisz(klucz, wartosc string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	jitter := rand.N(c.ttl / 10) // klucze załadowane razem nie wygasną razem
	c.dane[klucz] = wpis{wartosc, time.Now().Add(c.ttl + jitter)}
}

// Pobierz to cache-aside: trafienie z pamięci, przy chybieniu jedno zapytanie na klucz.
func (c *cache) Pobierz(ctx context.Context, klucz string,
	zBazy func(context.Context, string) (string, error)) (string, error) {

	if v, ok := c.odczytaj(klucz); ok {
		return v, nil
	}
	wynik := c.grupa.DoChan(klucz, func() (any, error) {
		// Osobny kontekst: rozłączenie pierwszego klienta nie przerywa pracy innym.
		ctx, anuluj := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer anuluj()
		v, err := zBazy(ctx, klucz)
		if err != nil {
			return "", err
		}
		c.zapisz(klucz, v)
		return v, nil
	})
	select {
	case r := <-wynik:
		if r.Err != nil {
			return "", r.Err
		}
		return r.Val.(string), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func main() {
	var zapytania atomic.Int64
	wolnaBaza := func(context.Context, string) (string, error) {
		zapytania.Add(1)
		time.Sleep(50 * time.Millisecond)
		return "175: za 4 min", nil
	}

	tysiac := func(f func()) {
		zapytania.Store(0)
		var wg sync.WaitGroup
		for range 1000 {
			wg.Go(f)
		}
		wg.Wait()
	}

	c := &cache{dane: map[string]wpis{}, ttl: time.Minute}
	ctx := context.Background()

	tysiac(func() { // naiwnie: każdy, kto nie znajdzie wpisu, pyta bazę
		if _, ok := c.odczytaj("dworzec"); !ok {
			v, _ := wolnaBaza(ctx, "dworzec")
			c.zapisz("dworzec", v)
		}
	})
	fmt.Println("bez singleflight, zapytań do bazy:", zapytania.Load())

	c = &cache{dane: map[string]wpis{}, ttl: time.Minute}
	tysiac(func() { c.Pobierz(ctx, "dworzec", wolnaBaza) })
	fmt.Println("z singleflight, zapytań do bazy:  ", zapytania.Load())
}
```

</details>

Program puszcza `1 000` jednoczesnych odczytów pustego cache przy bazie odpowiadającej po `50 ms`:

```text
// Przykładowe wyjście (pierwsza liczba zależy od maszyny):
bez singleflight, zapytań do bazy: 1000
z singleflight, zapytań do bazy:   1
```

Błędów kod nie buforuje, więc po nieudanym zapytaniu następne żądanie spróbuje ponownie. Przy awarii bazy oznacza to jedno zapytanie na klucz naraz z każdej instancji, a nie tysiące. Z pakietu `singleflight` korzystaj tylko dla odczytów, których wynik może być wspólny dla wszystkich pytających. Klucz musi zawierać wszystko, od czego zależy odpowiedź, np. identyfikator przewoźnika, inaczej jeden klient dostanie dane drugiego.

## Ćwiczenia

Zanim wybierzesz warstwę, odpowiedz dla każdego zasobu: jak często się zmienia i co się stanie, jeśli ktoś zobaczy starą wersję?

1. **Dobór warstw cache'owania w SIP:** zaprojektuj politykę cache'owania (która warstwa + jaki TTL + jak inwalidować) dla trzech zasobów: (a) statyczny plik PDF z mapą komunikacji nocnej (`4 MB`), (b) lista przystanków wariantu linii `175`, (c) odliczanie sekund do przyjazdu autobusu na przystanek.
2. **`singleflight` a wiele instancji Go:** masz `10` instancji serwisu Go za Load Balancerem i w każdej działa `singleflight.Group` przy `CACHE MISS`. Ile równoległych zapytań o ten klucz najwyżej dotrze do PostgreSQL przy wygaśnięciu gorącego klucza (zamiast `1 000`)?

<details><summary>Rozwiązania referencyjne</summary>

1. - **(a) Mapa PDF (`4 MB`):** wersjonowana nazwa pliku (`mapa-nocna-2026-12.pdf`) + CDN oraz przeglądarka z `Cache-Control: public, max-age=31536000, immutable` (plik nie obciąża backendu Go).
   - **(b) Lista przystanków wariantu:** Redis (L2) lub L1 w Go z `TTL = 10 min` + usunięcie klucza (`DEL`) / sygnał `NOTIFY` w chwili publikacji nowej wersji rozkładu + `ETag` dla klienta mobilnego.
   - **(c) Odliczanie real-time:** stan aktualizowany bezpośrednio w Redisie/RAM przez silnik ETA z krótkim `TTL = 45 s` (gdy pojazd straci zasięg, klucz wygaśnie i API pokaże czas rozkładowy), a na brzegu HTTP krótkie `Cache-Control: public, max-age=2` (przy jednym proxy, które scala równoległe chybienia, 2 sekundy zamieniają `500 RPS` na popularnym przystanku w ok. `0,5 RPS` na źródle).

   W punkcie (a) nie ma inwalidacji w ogóle: nowa mapa dostaje nową nazwę. To najprostsza droga, gdy możesz zmienić adres zamiast treści. W punkcie (c) TTL pełni drugą rolę: brak świeżych danych sam usuwa wpis, więc pasażer nie zobaczy odliczania do autobusu, który dawno przestał nadawać.
2. Maksymalnie **`10`** (po jednym na każdą instancję Go), czyli `10` zamiast `1 000`, i to bez rozproszonej blokady. Przy setkach instancji ten rachunek wygląda gorzej i wtedy warto rozważyć blokadę w Redisie.

   **Rozproszona blokada** to blokada widziana przez wszystkie instancje. Dodaje własne problemy (co, gdy jej właściciel padnie?), więc przy dziesięciu zapytaniach się nie opłaca.

</details>

## Ściągawka

| Problem z cachem | Rozwiązanie |
|---|---|
| *Cache Stampede* (tłum na wygasłym kluczu) | `singleflight.Group` w Go + losowy jitter TTL + *stale-while-revalidate* |
| *Cache Penetration* (pytania o nieistniejące ID) | Krótki *negative caching* (`TTL 15–30 s` na wartość `NOT_FOUND`) |
| Stary stan po równoległym zapisie | *Cache-Aside*: `COMMIT` do DB → **`DEL`** klucza w cache'u + jawny `TTL`, bo sam `DEL` nie wyklucza starego wpisu |
| Gorący publiczny endpoint (`10 000 RPS`) | `Cache-Control: s-maxage=2` na proxy/CDN: do źródła dociera ok. jedno żądanie na 2 s z każdego węzła, o ile węzeł scala równoległe chybienia |

## Podsumowanie

1. Zacznij od warstw najbliżej klienta: dla publicznych odpowiedzi już 2-sekundowy cache HTTP zdejmuje większość ruchu z serwerów, a `ETag` oszczędza transfer.
2. W architekturze *Cache-Aside* każdy klucz musi mieć skończony `TTL` (z losowym jitterem), a przy aktualizacji bazy bezpieczniej jest usunąć wpis (`DEL`) niż go nadpisywać.
3. Kosztowne zapytania zabezpieczaj mechanizmem **`singleflight`**, aby wygaśnięcie popularnego klucza nie wywołało lawiny na bazie danych.

<!-- nawigacja -->

---

**Poprzedni moduł:** [6. Load balancing i *service discovery*](06-load-balancing-discovery.md) · **Następny moduł:** [8. Projektowanie API i dobór protokołów](08-api-i-protokoly.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
