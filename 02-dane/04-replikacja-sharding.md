---
id: "4"
title: "Replikacja, partycjonowanie i sharding"
difficulty: "advanced"
section: "02-dane"
prerequisites:
  - "02-dane/03-transakcje-wspolbieznosc.md"
---

# 4. Replikacja, partycjonowanie i sharding

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [3. Transakcje i współbieżność w jednej bazie](03-transakcje-wspolbieznosc.md)
- **Cele nauki:**
  1. Rozróżniać trzy często mylone pojęcia: **replikację** (kopie tych samych danych), **partycjonowanie lokalne** (podział tabeli w jednym serwerze) oraz **sharding** (podział danych na wiele niezależnych serwerów).
  2. Oceniać kompromis **replikacji synchronicznej (`RPO = 0`) vs asynchronicznej (niska latencja)** oraz zapobiegać zjawisku *split-brain*.
  3. Dobierać klucz shardowania (*shard key*) tak, aby uniknąć **gorącego shardu (*hot partition*)** i kosztownych zapytań *scatter-gather*.
  4. Zaprojektować **kierowanie zapytań** na właściwy shard, obsłużyć operacje obejmujące wiele shardów i **przenieść dane bez przestoju**.

---

Gdy pojedyncza instancja bazy danych przestaje wystarczać ze względu na dostępność (HA), przepustowość odczytów lub fizyczny limit zapisów i dysku, potrzebna jest replikacja albo podział danych. To trzy różne techniki, które rozwiązują różne problemy, a ich nazwy bywają mylone.

Najkrótsze rozróżnienie: **replikacja** daje więcej kopii tego samego, **partycjonowanie** dzieli dużą tabelę na kawałki na tym samym serwerze, a **sharding** rozdaje kawałki różnym serwerom. Zanim sięgniesz po którąkolwiek, nazwij problem: „co, gdy serwer padnie?”, „odczytów jest za dużo”, „tabela jest za duża do utrzymania” czy „jeden serwer nie przyjmie tylu zapisów”.

Pomylenie tych technik dużo kosztuje. Zespół, któremu zabrakło mocy na zapisy, dokłada repliki i nic się nie poprawia. Zespół z powolnymi raportami dzieli bazę na osiem serwerów i traci `JOIN`-y, choć wystarczyłaby jedna replika. Moduł omawia je od najprostszej, a dalej zajmuje się tym, co przynosi dopiero sharding: wyborem klucza, kierowaniem zapytań, ograniczeniami na co dzień i przenoszeniem danych bez przerywania pracy.

## 1. Replikacja (Primary–Standby): synchroniczna vs asynchroniczna

**Replikacja** utrzymuje kopię tych samych danych na wielu maszynach (w PostgreSQL poprzez strumieniowanie dziennika zmian **WAL** z węzła *Primary* na węzły *Replica/Standby*). ***Primary*** to jedyny węzeł przyjmujący zapisy, a **węzłem** nazywamy po prostu jedną maszynę (instancję) w grupie. Replikacja daje dwie rzeczy: **wysoką dostępność (failover po awarii Primary)** oraz **skalowanie odczytów**. Nie daje trzeciej: nie zwiększa przepustowości zapisów, bo każda replika musi wykonać je wszystkie.

```mermaid
flowchart LR
    APP["Backend Go"] -- "Zapisy + krytyczne odczyty" --> P[("Primary DB<br/>(WAL)")]
    P -- "Sync WAL (RPO = 0,<br/>+1 RTT do latencji COMMIT)" --> S1[("Standby Sync<br/>(inna strefa AZ)")]
    P -. "Async WAL (niska latencja,<br/>replication lag > 0)" .-> S2[("Read Replica Async<br/>(raporty / wyszukiwanie)")]
    APP -. "Odczyty tolerujące lag" .-> S2
```

Różnica między dwoma trybami sprowadza się do jednego pytania: na co czeka `COMMIT`, zanim klient usłyszy „zapisane”?

- **Replikacja asynchroniczna:** *Primary* potwierdza `COMMIT` klientowi od razu po zapisie we własnym lokalnym WAL-u i wysyła zmiany do repliki w tle. Zapis jest szybki i nie zależy od stanu repliki. Jeśli jednak *Primary* zostanie utracony tuż po `COMMIT`, ostatnie transakcje mogły jeszcze nie dotrzeć na replikę (**`RPO > 0`**). Replika pokazuje też stan z pewnym opóźnieniem (*replication lag*).
- **Replikacja synchroniczna:** *Primary* czeka z potwierdzeniem `COMMIT`, aż co najmniej jedna replika potwierdzi zapisanie WAL-a. Zyskujesz **`RPO = 0`** przy utracie *Primary*, ale płacisz wyższą latencją każdego zapisu (+RTT sieci między serwerami) — a jeśli masz *tylko jedną* replikę synchroniczną i ona padnie, zapisy na *Primary* będą czekać bez końca. Dlatego dla `RPO = 0` z wysoką dostępnością stosuje się kworum (np. *Primary* + 2 repliki z wymogiem potwierdzenia od *dowolnej jednej* z nich: `ANY 1 (s1, s2)` w PostgreSQL). Replikacja synchroniczna nie oznacza jeszcze, że nowe dane widać na replice: domyślnie PostgreSQL czeka na zapis WAL-a, a nie na jego odtworzenie (do tego służy `synchronous_commit = remote_apply`).

**Kworum** to minimalna liczba potwierdzeń, po której decyzja uznawana jest za podjętą. PostgreSQL pozwala też wybrać tryb dla pojedynczej transakcji (`SET LOCAL synchronous_commit = local`), więc zakup biletu może czekać na replikę, a zapis logu nie.

> **Pułapka (*Split-Brain* podczas automatycznego failoveru):** załóżmy, że monitor traci łączność z *Primary*, a skrypt promuje *Standby* na nowego *Primary*, podczas gdy stary *Primary* nadal działa i przyjmuje zapisy z drugiej podsieci — powstają **dwa rozchodzące się źródła prawdy (*split-brain*)**, których nie da się potem automatycznie połączyć. Dlatego failoveru nie warto pisać samemu. Patroni przyznaje rolę lidera przez `etcd`, w którym decyduje większość węzłów, a stary *Primary* bez ważnej dzierżawy przestaje przyjmować zapisy. Gdy sam proces się zawiesi, węzeł musi wyłączyć ktoś z zewnątrz: watchdog albo odcięcie zasilania (*STONITH*).

Źródłem kłopotu jest to, że z zewnątrz nie da się odróżnić węzła martwego od odciętego. **Patroni** to program zarządzający klastrem PostgreSQL, **`etcd`** to mały, odporny magazyn do uzgadniania takich rzeczy (Raft opisuje dalsza część tutorialu), a **dzierżawa** (*lease*) to rola przyznana na określony czas, którą trzeba odnawiać. *STONITH* to skrót od *Shoot The Other Node In The Head*.

## 2. Partycjonowanie (1 serwer) vs Sharding (wiele serwerów)

- **Partycjonowanie tabeli** (np. `PARTITION BY RANGE` z [tutorialu PostgreSQL](../../postgresql-tutorial/03-zaawansowany-sql/09-partycjonowanie.md)) dzieli dużą tabelę na mniejsze pliki **wewnątrz tej samej instancji bazy danych** — zachowujesz transakcje ACID i `JOIN`-y ze słownikami. Zyskujesz głównie w utrzymaniu: stary miesiąc usuwasz jednym `DROP`, a zapytania z warunkiem na datę pomijają resztę partycji.
- **Sharding (partycjonowanie horyzontalne między maszynami)** rozdziela wiersze pomiędzy **osobne, niezależne serwery baz danych** (`Shard 1`, `Shard 2`, ..., `Shard N`). Tylko on zwiększa przepustowość zapisów, bo każdy serwer obsługuje ich część.

Co tracisz po przejściu na sharding?
1. Zwykłe transakcje ACID i klucze obce `FOREIGN KEY` między rekordami na różnych shardach.
2. Szybkie zapytania bez klucza: te, które nie zawierają klucza shardowania (*shard key*), zamieniają się w **`scatter-gather`** (serwis musi odpytać wszystkie `16` shardów równolegle, połączyć i posortować wyniki). O czasie odpowiedzi decyduje wtedy najwolniejszy shard.
3. Prostotę operacji: migracje schematu, backupy i przenoszenie danych między shardami trzeba robić na wielu bazach naraz.

Stąd typowa kolejność sięgania po te narzędzia: najpierw indeksy i większa maszyna, potem replika dla odczytów i partycjonowanie dla dużych tabel, a sharding dopiero wtedy, gdy pomiar pokazuje, że zapisy albo dane nie mieszczą się na jednym serwerze. Każdy wcześniejszy krok da się cofnąć dużo łatwiej niż ostatni.

## 3. Jak dobrać klucz shardowania i uniknąć *Hot Shardu*?

**Klucz shardowania** to wartość (np. kolumna), z której wynika, na którym serwerze leży wiersz. ***Hot shard*** to serwer, który dostaje nieproporcjonalnie dużą część ruchu, podczas gdy inne się nudzą. O powodzeniu shardingu decyduje głównie wybór **`shard_key`**, a późniejsza zmiana oznacza przeniesienie danych. Dobry klucz ma wiele różnych wartości, rozkłada ruch w miarę równo i występuje w większości zapytań. Dwa typowe przypadki:

- **W systemach B2B / miejskich (np. platforma SaaS obsługująca 80 miast):** naturalnym kluczem izolacji jest **`miasto_id` (`tenant_id`)**. ***Tenant*** to jeden klient platformy, którego dane są oddzielone od pozostałych. Zapytania pasażera i dyspozytora z Krakowa dotyczą Krakowa, więc `JOIN`-y i transakcje w obrębie jednego miasta mieszczą się na **jednym shardzie**.
  - *Ryzyko Hot Shardu:* jedno duże miasto może generować więcej ruchu niż dwadzieścia małych razem. Pomaga model katalogowy (*Directory-based sharding*): małe miasta dzielą wspólny węzeł DB, a największy tenant dostaje własny. O przydziale decyduje tabela „tenant → shard”, od której zależy wtedy każde zapytanie, więc musi być stale dostępna.
- **W globalnej telemetrii IoT:** hash po **`pojazd_id`** rozkłada zapisy w miarę równo pomiędzy $N$ shardów. Przy zwykłym `hash % N` dodanie shardu zmienia przydział większości kluczy. **Consistent hashing** albo stała liczba wirtualnych bucketów (np. `1024`, przypisanych do serwerów tabelą) ogranicza przenosiny do części danych.

Przykład różnicy: przy przejściu z 8 na 9 serwerów `hash % N` przenosi ok. 8 z 9 kluczy, a przy 1024 bucketach wystarczy przypisać nowemu serwerowi ok. 114 z nich, czyli jedną dziewiątą danych.

## 4. Kto wie, na którym shardzie leży wiersz

Po podziale każde zapytanie musi najpierw trafić na właściwy serwer. Tę decyzję, czyli **routing**, można umieścić w trzech miejscach:

```mermaid
flowchart TB
    subgraph C["3. W bazie"]
        S3["serwis"] --> K["węzeł koordynujący"]
        K --> D5[("worker 1")]
        K --> D6[("worker 2")]
    end
    subgraph B["2. W proxy"]
        S2["serwis"] --> P["proxy rozumiejące SQL"]
        P --> D3[("shard 1")]
        P --> D4[("shard 2")]
    end
    subgraph A["1. W aplikacji"]
        S1["serwis + biblioteka routingu"] --> D1[("shard 1")]
        S1 --> D2[("shard 2")]
    end
```

| Gdzie | Przykłady | Zyskujesz | Płacisz |
|---|---|---|---|
| Aplikacja | Własny pakiet w Go z pulą połączeń na shard | Brak dodatkowego skoku i nowego systemu | Każdy serwis i skrypt musi znać mapę i ją odświeżać |
| Proxy | Vitess (MySQL) | Aplikacja widzi jedną bazę | Kolejna warstwa na ścieżce każdego zapytania; obsługuje nie cały SQL |
| Baza | Citus (PostgreSQL), bazy rozproszone typu CockroachDB | Sharding, zapytania rozproszone i przenoszenie danych w jednym produkcie | Zależność od rozszerzenia lub innej bazy i jej ograniczeń |

Przy kilku serwerach i kluczu takim jak `miasto_id` routing w aplikacji jest zwykle najprostszy. Potrzebna jest mapa „klient → shard”, przechowywana w małej, wspólnej bazie i buforowana w pamięci każdej instancji. Poniższy router pokazuje dwie rzeczy, które taka mapa musi umieć: podmienić się w całości bez blokowania czytających i **chwilowo wstrzymać zapisy** jednego klienta na czas przenosin.

```go
type trasa struct {
	shard            string
	zapisyWstrzymane bool
}

// router trzyma w pamięci kopię tabeli "miasto -> shard".
// Czytający nie biorą blokad, a zmiana podmienia całą mapę naraz.
type router struct {
	tabela atomic.Pointer[map[int]trasa]
}
```

<details><summary>Pełny program: <code>main.go</code> (router i porównanie <code>hash % N</code> z kubełkami)</summary>

```go
// plik: main.go
package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"sync/atomic"
)

var errPrzenosiny = errors.New("miasto w trakcie przenosin, zapisy wstrzymane")

type trasa struct {
	shard            string
	zapisyWstrzymane bool
}

// router trzyma w pamięci kopię tabeli "miasto -> shard".
// Czytający nie biorą blokad, a zmiana podmienia całą mapę naraz.
type router struct {
	tabela atomic.Pointer[map[int]trasa]
}

func (r *router) odczyt(miasto int) (string, error) {
	t, ok := (*r.tabela.Load())[miasto]
	if !ok {
		return "", fmt.Errorf("nieznane miasto %d", miasto)
	}
	return t.shard, nil
}

func (r *router) zapis(miasto int) (string, error) {
	shard, err := r.odczyt(miasto)
	if err == nil && (*r.tabela.Load())[miasto].zapisyWstrzymane {
		return "", errPrzenosiny
	}
	return shard, err
}

// ustaw zakłada jednego piszącego, np. pętlę odświeżającą tabelę z bazy.
func (r *router) ustaw(miasto int, t trasa) {
	nowa := maps.Clone(*r.tabela.Load())
	nowa[miasto] = t
	r.tabela.Store(&nowa)
}

func kubelek(klucz uint64) int {
	h := fnv.New64a()
	h.Write(binary.BigEndian.AppendUint64(nil, klucz))
	return int(h.Sum64() % 1024)
}

func main() {
	r := &router{}
	r.tabela.Store(&map[int]trasa{1: {shard: "shard_a"}, 2: {shard: "shard_a"}})

	pokaz := func(etap string) {
		od, _ := r.odczyt(2)
		za, err := r.zapis(2)
		if err != nil {
			za = err.Error()
		}
		fmt.Printf("%-12s odczyt: %s, zapis: %s\n", etap, od, za)
	}
	pokaz("przed")
	r.ustaw(2, trasa{shard: "shard_a", zapisyWstrzymane: true})
	pokaz("przełączanie")
	r.ustaw(2, trasa{shard: "shard_b"})
	pokaz("po")

	// Ile kluczy zmienia serwer przy przejściu z 8 na 9 serwerów?
	const n = 100_000
	var modulo, kubelki int
	przydzial := make([]int, 1024)
	for k := range przydzial {
		przydzial[k] = k % 8
	}
	nowy := append([]int(nil), przydzial...)
	for k := 0; k < 1024; k += 9 { // nowy serwer dostaje co dziewiąty kubełek
		nowy[k] = 8
	}
	for klucz := range uint64(n) {
		if klucz%8 != klucz%9 {
			modulo++
		}
		if k := kubelek(klucz); przydzial[k] != nowy[k] {
			kubelki++
		}
	}
	fmt.Printf("hash %% N:  przeniesione %.1f%% kluczy\n", 100*float64(modulo)/n)
	fmt.Printf("kubełki:   przeniesione %.1f%% kluczy\n", 100*float64(kubelki)/n)
}
```

</details>

```text
// Oczekiwane wyjście:
przed        odczyt: shard_a, zapis: shard_a
przełączanie odczyt: shard_a, zapis: miasto w trakcie przenosin, zapisy wstrzymane
po           odczyt: shard_b, zapis: shard_b
hash % N:  przeniesione 88.9% kluczy
kubełki:   przeniesione 11.1% kluczy
```

Mapa w pamięci ma haczyk: instancje odświeżają ją w różnych chwilach. Przez moment jedna może jeszcze pisać na stary shard, gdy druga czyta już z nowego. Dlatego przy przenosinach samo `zapisyWstrzymane` w aplikacji nie wystarcza i **stary shard też musi odmówić zapisu**, np. przez odebranie uprawnień albo więz na przenoszonym kliencie.

## 5. Życie z wieloma shardami

Sharding zmienia nie tylko miejsce przechowywania, ale i to, co w ogóle da się zrobić jednym poleceniem.

**Zapytania bez klucza.** „Znajdź bilet po numerze transakcji banku” nie zawiera `miasto_id`, więc trzeba zapytać wszystkie shardy. Przy 16 shardach i jednym wolnym odpowiedź czeka na niego, a im więcej shardów, tym częściej któryś jest akurat wolny (tę zależność liczy moduł o wydajności w części 5). Dwa wyjścia: **tabela wyszukiwania** „numer transakcji → miasto”, utrzymywana przy zapisie, albo kopia danych do wyszukiwarki lub bazy analitycznej, która odpowiada na takie pytania.

**Unikalność i identyfikatory.** `UNIQUE` działa w obrębie jednej bazy. Dwa shardy mogą przyjąć ten sam adres e-mail. Jeśli ma być unikalny globalnie, potrzebujesz osobnej tabeli, przez którą przechodzi rejestracja. Identyfikatory z sekwencji też się powtórzą, więc używaj UUIDv7, identyfikatorów z częścią oznaczającą shard albo klucza złożonego `(miasto_id, id)`.

**Transakcje.** Przelew między klientami na różnych shardach to już transakcja rozproszona. Dostępne są 2PC albo Saga z modułu 6. Dobry klucz shardowania sprawia, że takie operacje są rzadkie. Jeśli są częste, klucz jest źle dobrany.

**Dane wspólne.** Słowniki, np. taryfy lub lista krajów, kopiuje się na każdy shard, żeby `JOIN` działał lokalnie. Zmienia się je rzadko, z jednego miejsca.

**Operacje.** Migracja schematu to teraz szesnaście migracji, z których piąta może się nie udać. Kod musi przez pewien czas działać ze starym i nowym schematem, a kopie zapasowe trzeba umieć odtworzyć dla jednego sharda osobno.

## 6. Przenoszenie danych bez przestoju (*resharding*)

Prędzej czy później największe miasto przerośnie swój serwer. Trzeba je przenieść na nowy, a sprzedaż biletów ma w tym czasie działać. Ogólny schemat jest zawsze ten sam:

1. **Skopiuj** istniejące dane na nowy shard.
2. **Dosyłaj zmiany**, które zachodzą w trakcie kopiowania.
3. **Sprawdź** zgodność i opóźnienie.
4. **Przełącz**: wstrzymaj na chwilę zapisy tego klienta, poczekaj, aż opóźnienie spadnie do zera, zmień mapę, wznów zapisy.
5. **Posprzątaj** dopiero po czasie, w którym da się jeszcze wrócić.

W PostgreSQL kroki 1 i 2 robi **replikacja logiczna**: przesyła zmiany wierszy (a nie bloki dysku, jak replikacja z sekcji 1), więc można wybrać jedną tabelę, a od wersji 15 także **wiersze spełniające warunek**. Źródło musi mieć `wal_level = logical`, a na obu bazach tabela musi już istnieć, bo polecenia DDL nie są replikowane:

```sql
CREATE TABLE bilety (
    miasto_id int    NOT NULL,
    id        bigint GENERATED BY DEFAULT AS IDENTITY,
    kwota_gr  int    NOT NULL,
    PRIMARY KEY (miasto_id, id)
);
```

Na starym shardzie publikujesz tylko przenoszone miasto, a na nowym je subskrybujesz. Dane logowania w napisie połączenia zależą od twojego środowiska:

```sql
-- stary shard (źródło)
CREATE PUBLICATION przenosiny_m2 FOR TABLE bilety WHERE (miasto_id = 2);

-- nowy shard (cel)
CREATE SUBSCRIPTION przenosiny_m2
    CONNECTION 'host=stary-shard port=5432 dbname=shard_a user=replikator'
    PUBLICATION przenosiny_m2;
```

Subskrypcja najpierw kopiuje istniejące wiersze, a potem na bieżąco przesyła `INSERT`, `UPDATE` i `DELETE`. W sprawdzonym przebiegu z 50 tysiącami wierszy miasta 2 liczba wierszy i suma kwot po obu stronach były identyczne. Opóźnienie mierzysz na źródle:

```sql
SELECT slot_name,
       pg_wal_lsn_diff(pg_current_wal_lsn(), confirmed_flush_lsn) AS bajty_w_tyle
FROM pg_replication_slots;
```

**Slot replikacyjny** to zakładka, którą źródło trzyma dla odbiorcy: do czasu potwierdzenia nie usuwa dziennika WAL. Porzucona subskrypcja potrafi więc po cichu zapełnić dysk źródła. Monitoruj sloty i usuwaj nieużywane.

> **Pułapka (sekwencje się nie przenoszą):** replikacja logiczna kopiuje wartości w wierszach, ale nie stan licznika identyfikatorów. Po przełączeniu pierwszy `INSERT` na nowym shardzie próbuje użyć `id = 1`:
>
> ```text
> ERROR:  duplicate key value violates unique constraint "bilety_pkey"
> DETAIL:  Key (miasto_id, id)=(2, 1) already exists.
> ```
>
> Przed otwarciem zapisów ustaw licznik z zapasem powyżej wartości ze źródła, np. `SELECT setval('bilety_id_seq', 2000000);`.

> **Pułapka (filtr poza kluczem):** kolumna z warunku publikacji musi należeć do klucza, po którym replikacja rozpoznaje wiersze (*replica identity*, domyślnie klucz główny). Przy kluczu `PRIMARY KEY (id)` i filtrze po `miasto_id` sama publikacja się utworzy, ale od tej chwili `UPDATE` i `DELETE` na **źródle** będą kończyć się błędem: `ERROR: cannot update table ... Column used in the publication WHERE expression is not part of the replica identity.` To kolejny powód, żeby klucz shardowania był częścią klucza głównego od początku.

Plan przełączenia spisz wcześniej, razem z drogą powrotną. Przed przełączeniem wystarczy usunąć subskrypcję i nic się nie stało. Po przełączeniu nowy shard ma zapisy, których stary nie zna, więc powrót wymaga replikacji w drugą stronę, przygotowanej zawczasu.

Stała liczba **kubełków** z sekcji 3 upraszcza te przenosiny: jednostką jest kubełek, mapa mówi, który serwer go obsługuje, a dodanie serwera to przeniesienie części kubełków jeden po drugim. Liczbę kubełków wybiera się raz i z dużym zapasem, bo jej zmiana przesuwa wszystko.

## Ćwiczenia

W każdym zadaniu pomyśl, dokąd trafią dzisiejsze zapisy.

1. **Zły klucz shardowania:** zespół chce podzielić strumień bieżących zamówień na 8 serwerów po zakresie daty utworzenia (`miesiąc_zamówienia → Shard 1..8`). Co stanie się z obciążeniem zapisów wszystkich 8 serwerów w grudniu?
2. **Kolejność eskalacji skali:** ułóż we właściwej kolejności (od najtańszego do najtrudniejszego do cofnięcia) kroki skalowania bazy PostgreSQL: (A) Sharding na 8 węzłów, (B) Optymalizacja zapytań N+1 i brakujących indeksów, (C) Skalowanie pionowe maszyny + cache + replika odczytowa, (D) Lokalne partycjonowanie największej tabeli historycznej / wydzielenie OLAP.
3. **Przenosiny bez przestoju:** miasto z 200 mln biletów ma trafić na nowy shard. Kopiowanie trwa 6 godzin, a biznes zgadza się na najwyżej 30 sekund niedostępności sprzedaży. Opisz kolejność kroków i warunki, które muszą być spełnione w chwili przełączenia.

<details><summary>Rozwiązania referencyjne</summary>

1. **Wszystkie bieżące zapisy trafią na jeden serwer — ten, któremu przypadł grudzień**, a pozostałe siedem będzie prawie bezczynnych. Zakres czasu dobrze sprawdza się w *lokalnym partycjonowaniu* z retencją, ale nie jako klucz *shardowania* bieżącego ruchu.

   Masz osiem serwerów, a przepustowość zapisu nadal jak przy jednym. Kluczem powinno być coś, co w danej chwili ma wiele różnych wartości, np. identyfikator klienta, a czas może zostać drugim poziomem: partycjami wewnątrz shardu.
2. **`B → C → D → A`**. Kroki `B`, `C` i `D` można wprowadzać pojedynczo i cofnąć. Wielu systemom wystarczają, więc sharding `A` zostaje na koniec.

   Każdy krok poprzedź pomiarem. Jeśli problemem są zapisy, replika z punktu `C` nie pomoże, a jeśli jedno zapytanie bez indeksu, to `B` załatwi sprawę i dalej nie trzeba iść.

3. Najprostsze wyjście to wstrzymać zapisy miasta na czas całego kopiowania, ale przy dużym wolumenie to godziny przestoju. Zamiast tego kopiuj przy włączonych zapisach z dosyłaniem zmian, a wstrzymaj je tylko na przełączenie: po zatrzymaniu zapisów opóźnienie spada do zera w sekundy. Warunki przełączenia do sprawdzenia: `bajty_w_tyle = 0`, zgodne liczby i sumy, ustawione sekwencje, stary shard odrzuca zapisy tego miasta, mapa odświeżona we wszystkich instancjach.

</details>

## Ściągawka

| Mechanizm | Co rozwiązuje | Główny koszt / pułapka |
|---|---|---|
| Replikacja asynchroniczna | Skalowanie odczytów + węzeł zapasowy na wypadek awarii | *Replication lag* + możliwe `RPO > 0` przy nagłej utracie Primary |
| Replikacja synchroniczna (`ANY 1 (s1, s2)`) | Zatwierdzone dane przetrwają utratę Primary (`RPO = 0`) | Wyższa latencja `COMMIT` o czas sieci do repliki |
| Lokalne partycjonowanie (`RANGE`) | Utrzymanie dużych tabel czasowych i szybkie usuwanie starych danych przez `DROP` | Nadal limit CPU/IOPS jednej maszyny *Primary* |
| Sharding (wiele maszyn *Primary*) | Przekroczenie limitu zapisów i rozmiaru jednego serwera | Utrata globalnych `JOIN`/`FK`/transakcji, ryzyko *hot shardu* i *scatter-gather* |
| Routing w aplikacji / proxy / bazie | Trafienie zapytania na właściwy shard | Mapa, która musi być spójna i stale dostępna |
| Replikacja logiczna z filtrem | Przeniesienie klienta przy włączonych zapisach | Sekwencje i DDL trzeba przenieść osobno; porzucony slot zapełnia dysk |

## Podsumowanie

1. Używaj replikacji do wysokiej dostępności (z Patroni/konsensusem przeciw *split-brain*) i odciążania odczytów, dobierając tryb synchroniczny (`RPO = 0`) dla finansów, a asynchroniczny dla szybkich odczytów pomocniczych.
2. Nie myl lokalnego partycjonowania tabeli z rozproszonym shardingiem — sharding wdrażaj jako ostatni krok po wyczerpaniu optymalizacji SQL, *scale-up* i wydzieleniu analityki OLAP.
3. Wybieraj klucz shardowania tak, aby typowe transakcje biznesowe mieściły się w obrębie jednego shardu (np. `tenant_id` z tabelą routingu dla największych klientów).
4. Zanim podzielisz dane, zaplanuj, jak będziesz je przenosić: skopiuj, dosyłaj zmiany, sprawdź, przełącz z krótkim wstrzymaniem zapisów.

<!-- nawigacja -->

---

**Poprzedni moduł:** [3. Transakcje i współbieżność w jednej bazie](03-transakcje-wspolbieznosc.md) · **Następny moduł:** [5. CAP, PACELC i modele spójności](05-cap-pacelc-spojnosc.md) · [Spis treści](../README.md#część-2-dane-i-systemy-rozproszone)
