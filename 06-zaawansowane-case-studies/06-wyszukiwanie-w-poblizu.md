---
id: "6"
title: "Case Study: Wyszukiwanie „w pobliżu” (geohash, quadtree, PostGIS)"
difficulty: "advanced"
section: "06-zaawansowane-case-studies"
prerequisites:
  - "04-case-studies/01-sip-real-time.md"
  - "02-dane/04-replikacja-sharding.md"
---

# 6. Case Study: Wyszukiwanie „w pobliżu” (geohash, quadtree, PostGIS)

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [1. Case Study: System Informacji Pasażerskiej real-time](../04-case-studies/01-sip-real-time.md), [4. Replikacja i sharding](../02-dane/04-replikacja-sharding.md)
- **Cele nauki:**
  1. Wyjaśnić, dlaczego zwykłe indeksy na szerokości i długości słabo obsługują pytanie „co jest w promieniu 500 m”.
  2. Zbudować wyszukiwanie na **geohashu** i obsłużyć jego pułapkę: sąsiadów po drugiej stronie granicy komórki.
  3. Dobrać strukturę do danych: **quadtree**, **R-tree** w PostGIS, komórki w Redisie, i podzielić je między serwery.

---

Aplikacja pasażera otwiera mapę i pyta: które przystanki są w promieniu 500 m i jakie pojazdy właśnie tu jadą. Takie samo pytanie zadaje aplikacja z hulajnogami, przewozy osób i wyszukiwarka restauracji. Dane to punkty na płaszczyźnie, a pytanie dotyczy odległości od miejsca, które za każdym razem jest inne, więc odpowiedzi nie da się przygotować zawczasu dla każdego użytkownika.

Najprostsze rozwiązanie liczy odległość do każdego punktu i zostawia te bliskie. Dla kilkuset przystanków to wystarcza i nie ma czego projektować. Przy milionach punktów i tysiącach zapytań na sekundę trzeba umieć odrzucić prawie wszystkie, zanim policzy się pierwszą odległość. Do tego służą **indeksy przestrzenne**.

Projekt zaczyna od liczb, potem pokazuje, gdzie zawodzi zwykły indeks, i buduje geohash w Go. Dalej są alternatywy i przypadek trudniejszy od przystanków: obiekty, które się poruszają.

## 1. Wymagania, NFR i szacunek skali

### Wymagania i NFR
- **Funkcje:** (1) przystanki w promieniu do `2 km` od użytkownika, od najbliższego, (2) pojazdy widoczne w tym samym obszarze z pozycją nie starszą niż kilka sekund.
- **NFR:** odpowiedź **`p99 < 100 ms`**; lista przystanków zmienia się wraz z rozkładem (rzadko); pozycje pojazdów przychodzą co `5 s`.

### Szacunek na serwetce (*Back-of-the-Envelope*)
- **Dane:** jak w [studium SIP](../04-case-studies/01-sip-real-time.md): `7 000` słupków i `3 000` pojazdów.
- **Zapis:** `3 000` pojazdów / `5 s` = **`600` aktualizacji pozycji na sekundę**, po zaniku sieci do `1 800`.
- **Odczyt:** załóżmy, że w szczycie `10 000` osób ma otwartą mapę i odświeża ją co `5 s`, czyli **`2 000` zapytań na sekundę**.
- **Pamięć:** `10 000` punktów po `100 B` to około `1 MB`.

Całość mieści się w pamięci jednego procesu, więc problemem nie jest objętość, tylko praca na zapytanie. Pełny przegląd to `2 000 × 10 000 = 20 mln` liczeń odległości na sekundę, z których prawie wszystkie kończą się odpowiedzią „za daleko”.

## 2. Dlaczego zwykły indeks nie wystarcza

Indeks **B-tree** trzyma wartości posortowane, więc szybko znajduje przedział jednej z nich. Pytanie o okolicę dotyczy jednak dwóch wymiarów naraz. Indeks na szerokości geograficznej wskaże wszystkie punkty z poziomego pasa o wysokości 1 km, ciągnącego się dookoła świata. Indeks `(szerokość, długość)` nie pomaga wiele: długość porządkuje punkty tylko w obrębie identycznej szerokości, a przy liczbach zmiennoprzecinkowych prawie żadne dwa punkty jej nie dzielą. Baza czyta więc cały pas i odsiewa go po długości.

Potrzebny jest sposób, żeby punkty bliskie na mapie leżały blisko także w indeksie.

## 3. Geohash: dwa wymiary w jednym napisie

**Geohash** dzieli świat na połowy, na przemian po długości i po szerokości. Każdy podział to jeden bit: `1`, jeśli punkt jest w połowie o większej wartości. Pięć bitów zapisuje się jako jeden znak z alfabetu o 32 symbolach. Każdy kolejny znak zawęża prostokąt, zwany **komórką**, 32 razy.

```go nocheck
const alfabet = "0123456789bcdefghjkmnpqrstuvwxyz"

// Geohash dzieli świat na pół, na przemian po długości i szerokości.
// Każde 5 odpowiedzi „która połowa” to jeden znak.
func Geohash(szer, dl float64, znakow int) string {
	szerOd, szerDo := -90.0, 90.0
	dlOd, dlDo := -180.0, 180.0
	var b strings.Builder
	znak, bity, poDlugosci := 0, 0, true
	for b.Len() < znakow {
		znak <<= 1
		if poDlugosci {
			if srodek := (dlOd + dlDo) / 2; dl >= srodek {
				znak |= 1
				dlOd = srodek
			} else {
				dlDo = srodek
			}
		} else {
			if srodek := (szerOd + szerDo) / 2; szer >= srodek {
				znak |= 1
				szerOd = srodek
			} else {
				szerDo = srodek
			}
		}
		poDlugosci = !poDlugosci
		if bity++; bity == 5 {
			b.WriteByte(alfabet[znak])
			znak, bity = 0, 0
		}
	}
	return b.String()
}
```

Wszystkie punkty z jednej komórki mają więc ten sam **prefiks**. To zamienia pytanie o obszar na pytanie o przedział posortowanych napisów, które zwykły B-tree obsługuje bardzo dobrze (`WHERE geohash >= 'u3qcnu' AND geohash < 'u3qcnv'`). W PostgreSQL daj tej kolumnie porządek bajtowy (`COLLATE "C"`), bo reguły sortowania języka mogą ułożyć napisy inaczej i przedział przestanie odpowiadać prefiksowi.

### Pułapka: bliskie punkty z różnych komórek

Odwrotna zależność nie działa. Punkty o wspólnym długim prefiksie są blisko siebie, ale punkty bliskie nie muszą mieć wspólnego prefiksu, bo może je dzielić granica komórki:

```console
odległość 7 m, geohash u3qcpup i u3r10h0
```

Oba miejsca leżą w Warszawie, a wspólne mają tylko dwa pierwsze znaki: przebiega między nimi granica dużej komórki. Szukanie po samym prefiksie użytkownika zgubiłoby przystanek po drugiej stronie ulicy.

Rozwiązanie to **przeglądać komórkę użytkownika i osiem sąsiednich**. Wystarczy dobrać rozmiar komórek tak, żeby żaden bok nie był krótszy niż promień: wtedy wszystko w promieniu leży w tym kwadracie 3 × 3. Potem z kandydatów zostawia się te, które naprawdę są dość blisko, bo dziewięć prostokątów obejmuje więcej niż koło.

```go nocheck
// dokladnosc wybiera najmniejsze komórki, których bok nie jest krótszy niż promień.
func dokladnosc(szer, promien float64) int {
	for n := 9; n > 1; n-- {
		h, w := rozmiarKomorki(n)
		if h*metrowNaStopien >= promien &&
			w*metrowNaStopien*math.Cos(szer*math.Pi/180) >= promien {
			return n
		}
	}
	return 1
}

// WPoblizu przegląda komórkę punktu i jej 8 sąsiadek.
func (ix Indeks) WPoblizu(szer, dl, promien float64) (wynik []Punkt, sprawdzone int) {
	n := dokladnosc(szer, promien)
	h, w := rozmiarKomorki(n)
	komorki := map[string]bool{}
	for _, dy := range []float64{-h, 0, h} {
		for _, dx := range []float64{-w, 0, w} {
			komorki[Geohash(szer+dy, dl+dx, n)] = true
		}
	}
	for prefiks := range komorki {
		i, _ := slices.BinarySearchFunc(ix, prefiks, func(p Punkt, s string) int {
			return cmp.Compare(p.hash, s)
		})
		for ; i < len(ix) && strings.HasPrefix(ix[i].hash, prefiks); i++ {
			sprawdzone++
			if odleglosc(szer, dl, ix[i].Szer, ix[i].Dl) <= promien {
				wynik = append(wynik, ix[i])
			}
		}
	}
	slices.SortFunc(wynik, func(a, b Punkt) int {
		return cmp.Compare(odleglosc(szer, dl, a.Szer, a.Dl), odleglosc(szer, dl, b.Szer, b.Dl))
	})
	return wynik, sprawdzone
}
```

Dla 7000 losowych punktów w obszarze Warszawy i promienia 500 m program wypisuje:

```console
komórka 6 znaków: 611 × 748 m
w promieniu 500 m: 10 słupków (pełny przegląd: 10)
policzone odległości: 36 z 7000
```

Wynik jest ten sam co przy pełnym przeglądzie, a odległość trzeba było policzyć 36 razy zamiast 7000. Komórki mają w metrach inne wymiary niż w stopniach: stopień długości geograficznej skraca się ku biegunom, dlatego `dokladnosc` mnoży szerokość przez cosinus szerokości geograficznej. Ten prosty kod nie obsługuje biegunów ani linii zmiany daty.

<details><summary>Pełny plik: <code>main.go</code></summary>

```go
package main

import (
	"cmp"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
)

const alfabet = "0123456789bcdefghjkmnpqrstuvwxyz"

// Geohash dzieli świat na pół, na przemian po długości i szerokości.
// Każde 5 odpowiedzi „która połowa” to jeden znak.
func Geohash(szer, dl float64, znakow int) string {
	szerOd, szerDo := -90.0, 90.0
	dlOd, dlDo := -180.0, 180.0
	var b strings.Builder
	znak, bity, poDlugosci := 0, 0, true
	for b.Len() < znakow {
		znak <<= 1
		if poDlugosci {
			if srodek := (dlOd + dlDo) / 2; dl >= srodek {
				znak |= 1
				dlOd = srodek
			} else {
				dlDo = srodek
			}
		} else {
			if srodek := (szerOd + szerDo) / 2; szer >= srodek {
				znak |= 1
				szerOd = srodek
			} else {
				szerDo = srodek
			}
		}
		poDlugosci = !poDlugosci
		if bity++; bity == 5 {
			b.WriteByte(alfabet[znak])
			znak, bity = 0, 0
		}
	}
	return b.String()
}

// rozmiarKomorki zwraca wysokość i szerokość komórki w stopniach.
func rozmiarKomorki(znakow int) (szer, dl float64) {
	bityDl := (5*znakow + 1) / 2
	bitySzer := 5 * znakow / 2
	return 180 / math.Pow(2, float64(bitySzer)),
		360 / math.Pow(2, float64(bityDl))
}

const metrowNaStopien = 111_195.0

// odleglosc liczy w metrach odległość po powierzchni kuli (haversine).
func odleglosc(szer1, dl1, szer2, dl2 float64) float64 {
	const rad = math.Pi / 180
	a := math.Pow(math.Sin((szer2-szer1)*rad/2), 2) +
		math.Cos(szer1*rad)*math.Cos(szer2*rad)*
			math.Pow(math.Sin((dl2-dl1)*rad/2), 2)
	return 2 * 6_371_000 * math.Asin(math.Sqrt(a))
}

type Punkt struct {
	ID       int
	Szer, Dl float64
	hash     string
}

// Indeks to lista posortowana po geohashu, tak jak indeks B-tree w bazie.
type Indeks []Punkt

func NowyIndeks(punkty []Punkt) Indeks {
	for i := range punkty {
		punkty[i].hash = Geohash(punkty[i].Szer, punkty[i].Dl, 9)
	}
	slices.SortFunc(punkty, func(a, b Punkt) int { return cmp.Compare(a.hash, b.hash) })
	return punkty
}

// dokladnosc wybiera najmniejsze komórki, których bok nie jest krótszy niż promień.
func dokladnosc(szer, promien float64) int {
	for n := 9; n > 1; n-- {
		h, w := rozmiarKomorki(n)
		if h*metrowNaStopien >= promien &&
			w*metrowNaStopien*math.Cos(szer*math.Pi/180) >= promien {
			return n
		}
	}
	return 1
}

// WPoblizu przegląda komórkę punktu i jej 8 sąsiadek.
func (ix Indeks) WPoblizu(szer, dl, promien float64) (wynik []Punkt, sprawdzone int) {
	n := dokladnosc(szer, promien)
	h, w := rozmiarKomorki(n)
	komorki := map[string]bool{}
	for _, dy := range []float64{-h, 0, h} {
		for _, dx := range []float64{-w, 0, w} {
			komorki[Geohash(szer+dy, dl+dx, n)] = true
		}
	}
	for prefiks := range komorki {
		i, _ := slices.BinarySearchFunc(ix, prefiks, func(p Punkt, s string) int {
			return cmp.Compare(p.hash, s)
		})
		for ; i < len(ix) && strings.HasPrefix(ix[i].hash, prefiks); i++ {
			sprawdzone++
			if odleglosc(szer, dl, ix[i].Szer, ix[i].Dl) <= promien {
				wynik = append(wynik, ix[i])
			}
		}
	}
	slices.SortFunc(wynik, func(a, b Punkt) int {
		return cmp.Compare(odleglosc(szer, dl, a.Szer, a.Dl), odleglosc(szer, dl, b.Szer, b.Dl))
	})
	return wynik, sprawdzone
}

func main() {
	// Dwa punkty po dwóch stronach granicy komórek.
	a, b := Geohash(52.2300, 21.0937, 7), Geohash(52.2300, 21.0938, 7)
	fmt.Printf("odległość %.0f m, geohash %s i %s\n",
		odleglosc(52.2300, 21.0937, 52.2300, 21.0938), a, b)

	// 7000 słupków rozrzuconych po prostokącie wielkości Warszawy.
	los := rand.New(rand.NewPCG(1, 2))
	punkty := make([]Punkt, 7000)
	for i := range punkty {
		punkty[i] = Punkt{ID: i, Szer: 52.10 + los.Float64()*0.27, Dl: 20.85 + los.Float64()*0.42}
	}
	ix := NowyIndeks(punkty)

	const szer, dl, promien = 52.2300, 21.0122, 500.0
	wynik, sprawdzone := ix.WPoblizu(szer, dl, promien)

	wszystkie := 0
	for _, p := range ix {
		if odleglosc(szer, dl, p.Szer, p.Dl) <= promien {
			wszystkie++
		}
	}
	h, w := rozmiarKomorki(dokladnosc(szer, promien))
	fmt.Printf("komórka %d znaków: %.0f × %.0f m\n", dokladnosc(szer, promien),
		h*metrowNaStopien, w*metrowNaStopien*math.Cos(szer*math.Pi/180))
	fmt.Printf("w promieniu %.0f m: %d słupków (pełny przegląd: %d)\n", promien, len(wynik), wszystkie)
	fmt.Printf("policzone odległości: %d z %d\n", sprawdzone, len(ix))
}
```

</details>

## 4. Inne struktury: quadtree, R-tree, S2 i H3

Geohash ma komórki o stałym rozmiarze na danym poziomie. W centrum miasta w jednej leżą setki punktów, a za miastem żaden.

**Quadtree** to drzewo, w którym każdy węzeł dzieli swój prostokąt na cztery ćwiartki dopiero wtedy, gdy punktów jest w nim więcej niż ustalony limit, na przykład 100. Gęste miejsca dostają małe liście, puste obszary duże. Buduje się je w pamięci aplikacji, a przy przesuwaniu punktów trzeba liście dzielić i scalać.

**R-tree** grupuje same obiekty w prostokąty otaczające, a te w większe prostokąty. Radzi sobie nie tylko z punktami, ale też z liniami i wielokątami: trasami linii czy granicami stref. W PostgreSQL daje go rozszerzenie **PostGIS** przez indeks **GiST**:

```sql
CREATE TABLE slupki (
    id      int GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    miejsce geography(Point, 4326) NOT NULL
);
CREATE INDEX ON slupki USING gist (miejsce);

SELECT id, round(ST_Distance(miejsce, ST_MakePoint(21.0122, 52.23)::geography)) AS metry
FROM slupki
WHERE ST_DWithin(miejsce, ST_MakePoint(21.0122, 52.23)::geography, 500)
ORDER BY miejsce <-> ST_MakePoint(21.0122, 52.23)::geography
LIMIT 5;
```

Typ `geography` liczy odległości w metrach po powierzchni Ziemi, `ST_DWithin` korzysta z indeksu, a operator `<->` porządkuje od najbliższego. Uważaj na kolejność: `ST_MakePoint` przyjmuje **najpierw długość, potem szerokość**, odwrotnie niż zwykle się je wymawia. Po zamianie zapytanie nie zgłosi błędu, tylko będzie szukać w innym miejscu świata.

**S2** (Google) i **H3** (Uber) to biblioteki dzielące kulę na komórki o bardziej równych rozmiarach niż geohash. H3 używa sześciokątów, w których środki sąsiadów leżą w zbliżonej odległości. Sięgaj po nie, gdy komórki są jednostką analizy lub podziału w skali świata.

| Struktura | Kiedy | Cena |
|---|---|---|
| Geohash + B-tree lub klucz-wartość | punkty, prosty podział między serwery | dziewięć komórek na zapytanie, nierówne zapełnienie |
| Quadtree w pamięci | bardzo nierówna gęstość, własny serwis | sam utrzymujesz drzewo i jego odbudowę |
| R-tree (PostGIS) | także linie i wielokąty, dane już w PostgreSQL | częste aktualizacje obciążają indeks |
| S2, H3 | analizy i sharding w skali świata | dodatkowa biblioteka i pojęcia |

## 5. Obiekty w ruchu i podział danych

Przystanki zmieniają się rzadko, więc indeks można zbudować raz i powielić. Pozycje pojazdów zmieniają się setki razy na sekundę, a stara pozycja nie ma wartości. Nie potrzebują więc trwałej bazy, tylko szybkiej struktury w pamięci. **Redis** i **Valkey** mają do tego polecenia geograficzne:

```console
$ redis-cli GEOADD pojazdy 21.0122 52.2301 bus:175 21.0180 52.2310 tram:9 21.0600 52.2500 bus:504
(integer) 3
$ redis-cli GEOSEARCH pojazdy FROMLONLAT 21.0122 52.2300 BYRADIUS 500 m ASC WITHDIST
1) 1) "bus:175"
   2) "11.1770"
2) 1) "tram:9"
   2) "410.6021"
```

Tu także pierwsza jest długość. Pod spodem to zwykły zbiór posortowany, w którym oceną elementu jest liczbowy odpowiednik geohasha, więc ponowne `GEOADD` po prostu przesuwa pojazd. Elementy takiego zbioru nie mają własnego czasu życia: pojazd, który przestał nadawać, zostanie na mapie, dopóki nie usunie go osobne zadanie (`ZREM` na podstawie zapisanego obok czasu ostatniej pozycji).

```mermaid
flowchart LR
    VEH["Pojazdy<br/>(pozycja co 5 s)"] --> ING["GPS Ingest"]
    ING -- "GEOADD" --> RED[("Redis / Valkey<br/>pozycje pojazdów")]
    DB[("PostgreSQL<br/>rozkłady i przystanki")] -- "po publikacji rozkładu" --> API
    APP["Aplikacja pasażera"] -- "co w pobliżu?" --> API["Nearby API [Go]<br/>indeks przystanków w RAM"]
    API -- "GEOSEARCH" --> RED
```

Przystanki siedzą w pamięci każdej instancji API, bo to około megabajta, który zmienia się wraz z rozkładem. Pojazdy są w Redisie, wspólnym dla wszystkich instancji.

Gdy jedno miasto zamienia się w cały kraj, dane dzieli się **po prefiksie geohasha**: komórki sąsiadujące trafiają zwykle na ten sam serwer, a zapytanie odwiedza jeden lub kilka. Ten podział ma dwie wady. Zapytanie przy granicy trzeba wysłać do kilku shardów i połączyć wyniki. Ruch jest też nierówny: komórka z centrum stolicy bywa wielokrotnie gorętsza niż komórka z lasem, więc dziel drobniej gęste obszary i przypisuj komórki serwerom przez tablicę, którą można zmienić, zamiast na stałe.

Osobna sprawa to **prywatność**: położenie użytkownika to dana osobowa. Do znalezienia przystanków nie trzeba go zapisywać ani logować z pełną dokładnością.

## Ćwiczenia

1. **Dokładność geohasha:** użytkownik zmienia promień z `500 m` na `2 km`. Komórka 5 znaków ma w Warszawie około `4,9 km × 3 km`. Którą dokładność wybierze funkcja `dokladnosc` i jaki obszar przejrzy zapytanie?
2. **Pojazd na granicy:** shardy dzielą dane po pierwszych trzech znakach geohasha. Użytkownik stoi 100 m od granicy dwóch takich komórek. Jak zbudujesz zapytanie, żeby nie zgubić pojazdów i nie pytać wszystkich shardów?

<details><summary>Rozwiązania referencyjne</summary>

1. Komórka 6 znaków ma bok `611 m`, krótszy niż `2 km`, więc odpada. Funkcja wybierze **5 znaków** i przejrzy 3 × 3 komórki, czyli około `14,7 km × 9 km`: ponad `130 km²` dla koła o powierzchni `12,6 km²`. Większość kandydatów zostanie odrzucona. Można to zawęzić, licząc, które mniejsze komórki przecinają koło, za cenę większej liczby przedziałów w zapytaniu.
2. Wyznacz dziewięć komórek wokół użytkownika tak jak przy jednym serwerze, a potem zbierz z nich **różne** prefiksy trzyznakowe. Zapytaj tylko shardy odpowiadające tym prefiksom, równolegle i z limitem czasu, a wyniki połącz i posortuj po odległości. Daleko od granic będzie to jeden shard, przy granicy dwa, a przy narożniku więcej.

</details>

## Ściągawka

| Problem | Rozwiązanie |
|---|---|
| Kilkaset punktów | Pełny przegląd, bez indeksu przestrzennego |
| Punkty w sortowanym indeksie | **Geohash** i przeszukanie prefiksów |
| Bliskie punkty po dwóch stronach granicy | Komórka i **osiem sąsiadek**, potem filtr po odległości |
| Bardzo nierówna gęstość | **Quadtree** |
| Linie, wielokąty, dane w PostgreSQL | **PostGIS** i indeks GiST (`ST_DWithin`, `<->`) |
| Szybko zmieniające się pozycje | `GEOADD` / `GEOSEARCH` w Redisie lub Valkey, usuwanie nieaktualnych |
| Podział między serwery | Prefiks komórki, z tablicą przypisań |

## Podsumowanie

1. Pytanie o okolicę jest dwuwymiarowe, więc B-tree na samych współrzędnych odsiewa dane tylko w jednym wymiarze.
2. Geohash zamienia obszar na prefiks napisu, ale bliskie punkty mogą mieć różne prefiksy: zawsze sprawdzaj sąsiednie komórki i końcowo licz odległość.
3. Dane rzadko zmienne trzymaj w indeksie przestrzennym (w pamięci lub PostGIS), a pozycje w ruchu w strukturze w pamięci, z usuwaniem tych, które przestały się odzywać.
4. Dziel dane według komórek i pamiętaj o zapytaniach na granicach oraz nierównym obciążeniu.

<!-- nawigacja -->

---

**Poprzedni moduł:** [5. Case Study: Platforma streamingu wideo i dystrybucji mediów](05-platforma-wideo-cdn.md) · **Koniec tutorialu!** · [Spis treści](../README.md#część-6-zaawansowane-case-studies)
