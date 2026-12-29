---
id: "1"
title: "Konsensus (Raft/Paxos), kworum i gossip"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "02-dane/05-cap-pacelc-spojnosc.md"
  - "02-dane/11-zegar-koordynacja.md"
---

# 1. Konsensus (Raft/Paxos), kworum i *gossip*

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [5. CAP, PACELC i modele spójności](../02-dane/05-cap-pacelc-spojnosc.md), [11. Zegar, kolejność i koordynacja rozproszona](../02-dane/11-zegar-koordynacja.md)
- **Cele nauki:**
  1. Zrozumieć, dlaczego rozproszona zgoda jest trudna (**twierdzenie FLP**) i jak protokoły praktyczne obchodzą ten limit.
  2. Wyjaśnić krok po kroku, **jak działa Raft** (kadencje/*terms*, wybory lidera, replikacja logu, zapobieganie *split-brain*) na przykładzie `etcd` i `Kafka KRaft`.
  3. Dobierać model koordynacji: **silny konsensus (Raft)** vs **kworum bez lidera (`W + R > N`, *sloppy quorums*, *hinted handoff*)** vs **protokoły *gossip*** i **zegary logiczne (Lamporta i wektorowe)**.

---

W części 2 `etcd`, replikacja z liderem i żetony grodzące (*fencing tokens*) były gotowymi elementami. Ten moduł pokazuje, jak działają. Wyjaśnia, dlaczego 3-węzłowy klaster `etcd` przestaje przyjmować zapisy po utracie 2 maszyn, dlaczego dodanie 4. węzła nie poprawia odporności na awarie i kiedy zamiast konsensusu lepiej użyć kworum lub protokołu *gossip*.

Po co w ogóle zgoda? Gdyby konfigurację albo informację, kto jest liderem, trzymał jeden serwer, jego awaria zatrzymałaby wszystko. Gdy trzymasz ją na kilku, muszą się zgadzać nawet wtedy, gdy część z nich nie działa lub nie słyszy pozostałych. Sytuacja, w której dwie oddzielone części klastra działają, jakby każda była całością, to ***split-brain***. **Kworum** to minimalna liczba węzłów, bez której decyzja nie zapada. Przy większości dwie grupy zawsze mają wspólny węzeł, więc nie mogą podjąć sprzecznych decyzji.

Kto korzysta z tych elementów jak z czarnych skrzynek, tego zaskakują ich zachowania w awarii: klaster, który „działa”, ale odmawia zapisów, lider zmieniający się przy każdym skoku opóźnień albo odczyt zwracający starą wartość. Moduł prowadzi od tego, czego w ogóle nie da się zagwarantować, przez wybór lidera i replikację dziennika w Rafcie, po tańsze mechanizmy bez lidera i sposoby wykrywania, która z dwóch zmian była pierwsza.

## 1. Dlaczego rozproszona zgoda jest trudna (twierdzenie FLP)

**Konsensus** oznacza, że grupa węzłów uzgadnia jedną wartość i już jej nie zmienia. W 1985 roku Fischer, Lynch i Paterson udowodnili **twierdzenie FLP**: w całkowicie asynchronicznej sieci (gdzie pakiet może opóźnić się dowolnie długo, więc nie da się odróżnić powolnego węzła od martwego) **nie istnieje deterministyczny algorytm konsensusu**, który zawsze się zakończy (*liveness*), jeśli awarii może ulec choćby jeden węzeł.

W praktyce systemy rozproszone nie są czysto asynchroniczne — przyjmują model **częściowej synchronii**: sieć przez większość czasu dostarcza pakiety w rozsądnym czasie, ale okresowo potrafi zerwać się lub opóźnić. Dlatego algorytmy takie jak **Raft** i **Paxos** chronią przede wszystkim **bezpieczeństwo (*safety*)**: nie zatwierdzą dwóch sprzecznych wartości. Gdy sieć jest rozdzielona i nie ma większości, wstrzymują za to postęp (*liveness*).

## 2. Raft — jak to działa

**Raft** (używany w `etcd`, `CockroachDB`, `TiKV`, `Consul`, `Kafka KRaft`, `NATS JetStream`) został zaprojektowany jako zrozumiały odpowiednik Multi-Paxosa. Dzieli problem na trzy części: **wybór lidera**, **replikację logu** i **bezpieczeństwo**.

Pomaga myśleć o Rafcie jak o wspólnym dzienniku. Każdy węzeł ma listę ponumerowanych poleceń i wykonuje je po kolei, więc węzły z tym samym dziennikiem dochodzą do tego samego stanu. Cała trudność polega na tym, żeby dzienniki się nie rozjechały.

### Jak to działa: kadencje (*terms*) i wybór lidera

Czas w klastrze Raft dzieli się na monotonicznie rosnące **kadencje (*terms*)** — kolejne numery epok. W każdej kadencji może istnieć **co najwyżej jeden lider**. Każdy węzeł znajduje się w jednym z trzech stanów: `Follower`, `Candidate` lub `Leader`.

1. Gdy `Follower` nie otrzyma od lidera komunikatu `AppendEntries` (heartbeat) w losowym oknie `election timeout` (np. `150–300 ms`), zwiększa swój numer `term`, przechodzi w stan `Candidate`, głosuje na siebie i wysyła `RequestVote` do reszty klastra.
2. Węzeł oddaje głos w danej kadencji **tylko raz** i wyłącznie kandydatowi, którego log jest co najmniej tak aktualny jak jego własny.
3. Kandydat, który zbierze głosy większości ($\lfloor N/2 \rfloor + 1$ węzłów), zostaje liderem i od razu wysyła puste `AppendEntries`, co powstrzymuje inne kandydatury. Losowy timeout z punktu 1 sprawia, że węzły rzadko startują w wyborach jednocześnie i dzielą się głosami.

Węzeł, który usłyszy o wyższej kadencji niż własna, natychmiast ją przyjmuje i przestaje być liderem lub kandydatem. Tak stary lider, odcięty na chwilę od reszty, dowiaduje się po powrocie, że jego czas minął. Na czas wyborów, zwykle krótki, klaster nie przyjmuje zapisów.

> **Pułapka (parzysta liczba węzłów):** klaster 3-węzłowy wymaga kworum `2` (znosi `1` awarię). Klaster 4-węzłowy wymaga kworum `3` — nadal znosi tylko **`1` awarię**, ale ma więcej maszyn, które mogą ulec awarii, a każdy zapis musi potwierdzić więcej węzłów. Dlatego klastry Raft buduje się w rozmiarach nieparzystych: **3, 5 lub 7 węzłów** (powyżej 7 rośnie narzut replikacji i latencja zapisu).

### Jak to działa: replikacja logu i zatwierdzanie (*commit*)

Wszystkie zapisy trafiają wyłącznie do lidera. Poniższy diagram pokazuje pełną ścieżkę zatwierdzenia pojedynczego wpisu w 3-węzłowym klastrze (`N = 3`, kworum `2`).

```mermaid
sequenceDiagram
    participant C as Klient
    participant L as "Lider (term 5)"
    participant F1 as "Follower 1"
    participant F2 as "Follower 2 (wolna sieć)"

    C->>L: "1. Zapis: SET config=v2"
    Note over L: "Zapisuje wpis do lokalnego WAL (niezatwierdzony)"
    L->>F1: "2a. AppendEntries(term=5, idx=42, prevIdx=41)"
    L->>F2: "2b. AppendEntries(term=5, idx=42, prevIdx=41)"
    Note over F1: "Zapisuje do lokalnego WAL (fsync)"
    F1-->>L: "3. ACK (idx=42)"
    Note over L: "Kworum osiągnięte (Lider + F1 = 2/3) -> COMMIT idx=42"
    L-->>C: "4. OK (zatwierdzone trwale)"
    L->>F1: "5. Następny heartbeat z commitIndex=42"
    F2-->>L: "6. Opóźniony ACK (idx=42)"
```

Dwa szczegóły mają duże znaczenie w praktyce:
- **Opóźnienie zapisu** wyznacza najszybsza większość. W klastrze 5-węzłowym decyduje trzeci najszybszy węzeł (licząc lidera), więc 2 wolne nie blokują zapisu.
- **Odczyt liniowy (*linearizable read*)** nawet z lidera wymaga potwierdzenia, że lider nadal jest aktualnym liderem (np. przez rundę heartbeatów *ReadIndex* albo *leader lease* oparty na zegarze monotonicznym), bo odizolowany stary lider mógłby zwrócić nieaktualne dane.

W diagramie **WAL** (*write-ahead log*) to dziennik na dysku, a **`fsync`** wymusza, by zapis naprawdę na niego trafił. `prevIdx` pozwala followerowi sprawdzić, czy ma poprzedni wpis. Jeśli nie ma, odmawia, a lider cofa się do ostatniego zgodnego miejsca i nadpisuje dalszy ciąg. Wpis niezatwierdzony może więc zniknąć po zmianie lidera. Dlatego klient, który dostał timeout, nie wie, czy zapis się udał.

### Szacunek na serwetce: narzut konsensusu

Załóżmy 5-węzłowy klaster `etcd` rozłożony na 3 strefy dostępności (AZ) z RTT między strefami `1,5 ms` i czasem `fsync` na dysku NVMe równym `0,5 ms`:
- Czas pojedynczego zapisu: `0,5 ms` (WAL lidera) + `1,5 ms` (RTT do najbliższej AZ) + `0,5 ms` (WAL followera) ≈ **`2,5–3 ms`**. Lider może zapisywać u siebie i wysyłać wpis równolegle; wtedy pierwszy składnik odpada.
- Jeśli rozciągniesz ten sam klaster między Europę i USA (`RTT = 80 ms`), każdy zapis wydłuży się do **`> 80 ms`**. Dlatego `etcd` i `Kafka KRaft` trzyma się zwykle **w obrębie jednego regionu** (3 AZ).

Wniosek praktyczny: konsensus trzymaj dla małych, ważnych danych, które zmieniają się rzadko. Przez `etcd` nie powinien płynąć zwykły ruch aplikacji, bo wszystkie zapisy przechodzą przez jednego lidera i dodanie węzłów ich nie przyspiesza.

## 3. Kworum bez lidera (`W + R > N`), *sloppy quorums* i *hinted handoff*

W bazach w stylu **Dynamo** (Cassandra, ScyllaDB, Riak) nie ma lidera. Każdy zapis trafia do `N` węzłów, a liczbę potwierdzeń ustawia się parametrami. (Mimo nazwy DynamoDB działa inaczej: każda partycja ma tam lidera wybieranego przez Multi-Paxos).
- **`N`** — współczynnik replikacji (np. `3`),
- **`W`** — liczba węzłów, które muszą potwierdzić zapis,
- **`R`** — liczba węzłów odpytywanych przy odczycie.

Intuicja: jeśli zapis potwierdziły 2 z 3 węzłów, a czytasz z 2, to nie da się wybrać pary, która omija oba węzły z nową wartością. Węzeł, który przegapił zapis, naprawia się przy odczycie (*read repair*) albo w tle przez porównywanie replik (*anti-entropy*). Parametry dobiera się zwykle osobno dla każdego zapytania, więc ta sama baza może obsłużyć dane ważne i mniej ważne.

Gdy zachodzi warunek $W + R > N$ (np. $N=3, W=2, R=2$), zbiory zapisu i odczytu mają co najmniej jeden wspólny węzeł, więc wśród odpowiedzi znajdzie się najnowsza potwierdzona wersja. Odczyt musi ją jeszcze rozpoznać, np. po znaczniku czasu lub wersji.

> **Pułapka ($W + R > N$ nie daje linearyzowalności):** nawet przy `W=2, R=2, N=3` mogą pojawić się przestarzałe odczyty w trzech sytuacjach: (1) gdy używasz **sloppy quorum** (gdy właściwy węzeł nie działa, zapis przyjmuje węzeł zapasowy spoza listy `N` i oddaje go po powrocie właściwego — to **hinted handoff**; zapis się udaje, ale odczyt może go przez chwilę nie zobaczyć), (2) gdy dwa równoległe zapisy trafiają w różnej kolejności na repliki, (3) gdy zapis nie osiągnął kworum `W`, ale zdążył zapisać się na jednym węźle i nie został wycofany.

## 4. Protokoły *gossip* i zegary logiczne (Lamporta i wektorowe)

Nie każda informacja w klastrze wymaga konsensusu. Rozgłaszanie listy działających węzłów, ich obciążenia czy topologii pierścienia (jak w Cassandrze, Consul Serf czy HashiCorp Memberlist) realizuje się przez **protokoły *gossip* (epidemiczne)**.

### Jak to działa: *gossip*

Co stały interwał (np. co `1 s`) każdy węzeł losuje $k$ sąsiadów (np. $k = 3$) i wymienia się z nimi skrótem swojego stanu (np. listą członków i numerami wersji). Informacja rozchodzi się wykładniczo i dociera do całego klastra o rozmiarze $N$ w czasie rzędu $O(\log N)$ rund:
- Dla klastra `1 000` węzłów przy $k = 3$ nowa wiadomość dociera do większości węzłów po ok. $\log_3(1000) \approx 7$ rundach, czyli po kilku–kilkunastu sekundach (losowe powtórzenia wydłużają końcówkę). **Obciążenie na węzeł jest stałe** (w przeciwieństwie do topologii każdy-z-każdym $`O(N^2)`$).
- *Gossip* gwarantuje **spójność ostateczną (*eventual consistency*)**, nie silną.

W praktyce oznacza to, że przez kilka sekund węzły mogą mieć różne zdanie, kto żyje. Dla listy członków klastra to do przyjęcia, dla pytania „kto jest liderem i ma prawo zapisu” już nie. Dlatego wiele systemów używa obu mechanizmów jednocześnie, każdego do czego innego.

### Zegary Lamporta i wektorowe (*Vector Clocks*)

Gdy w systemie bez lidera (np. kworum + *gossip*) nie możesz polegać na zegarach ściennych (`time.Now()`), potrzebujesz innego sposobu określania przyczynowości (*happens-before*, $a \to b$):

- **Zegar Lamporta:** pojedyncza liczba całkowita $L$ na każdym węźle. Przed lokalnym zdarzeniem węzeł robi $L = L + 1$; przy odbiorze wiadomości z licznikiem $L_{msg}$ ustawia $L = \max(L, L_{msg}) + 1$. Jeśli $a \to b$, to $L(a) < L(b)$, ale **nie na odwrót** — z samych liczb nie odróżnisz zdarzeń równoległych (konfliktowych) od przyczynowych.
- **Zegar wektorowy (*Vector Clock*):** mapa `{węzeł_id: licznik}` (np. `{A: 2, B: 1}`). Pozwala wykryć **równoległy konflikt**: wektor `{A: 2, B: 0}` i `{A: 1, B: 1}` nie są porównywalne (żaden nie dominuje drugiego), więc system wie, że oba zapisy powstały niezależnie, i musi zachować oba warianty (*siblings*) albo scalić je deterministycznie.

**Zdarzenia równoległe** to nie te, które wydarzyły się o tej samej godzinie, tylko takie, z których żadne nie mogło wiedzieć o drugim.

> **W produkcji:** zegar wektorowy rośnie z liczbą zapisujących, więc wpis dla każdego klienta szybko staje się za duży. Riak stosuje dlatego **Dotted Version Vectors (DVV)**, w których wpisy dotyczą serwerów, a nie klientów. Cassandra i ScyllaDB w ogóle nie używają zegarów wektorowych: domyślnie wygrywa wartość z późniejszym znacznikiem czasu.

## Ćwiczenia

W obu zadaniach policz kworum i sprawdź, kto je jeszcze ma po awarii.

1. **Rozmiar klastra `etcd`:** zespół chce zwiększyć odporność produkcyjnego klastra `etcd` z 3 węzłów na 4 węzły w dwóch serwerowniach (po 2 węzły w każdej). Dlaczego to jest **gorsza** architektura niż 3 węzły w 3 strefach dostępności?
2. **Dobór `W` i `R`:** w 3-węzłowej bazie bezliderowej (`N = 3`) jest usługa o 95% odczytów i 5% zapisów, gdzie liczy się minimalna latencja odczytu, ale nie wolno czytać starych danych (pomijając *sloppy quorum*). Jakie `W` i `R` ustawisz i co się stanie podczas awarii 1 węzła?

<details><summary>Rozwiązania referencyjne</summary>

1. W 4-węzłowym klastrze kworum wynosi $\lfloor 4/2 \rfloor + 1 = 3$. Po utracie łącza między dwiema serwerowniami obie strony mają po 2 węzły — **żadna strona nie ma kworum (2 < 3)**, więc cały klaster przestaje przyjmować zapisy. Co więcej, 4 węzły nadal znoszą tylko 1 awarię (jak klaster 3-węzłowy), a maszyn, które mogą zawieść, jest więcej. Lepsza konfiguracja to 3 lub 5 węzłów na co najmniej 3 niezależne strefy (np. 2+2+1).

   Trzecia lokalizacja nie musi być pełną serwerownią. Wystarczy w niej jeden węzeł, który rozstrzygnie, która strona ma większość, o ile opóźnienie do niego jest rozsądne.

2. Ustawienie **`W = 3, R = 1`** spełnia $W + R > N$ (`3 + 1 > 3`) i daje odczyt z jednej, najbliższej repliki (`R = 1`). Cena: przy awarii **choćby jednego węzła** wszystkie zapisy przestają działać (bo nie da się zebrać `W = 3`). W praktyce częściej wybiera się `W = 2, R = 2` (znosi awarię 1 węzła dla zapisu i odczytu), a odczyty przyspiesza cache’em, o ile chwilowo nieświeże dane są dopuszczalne.

   Zadanie pokazuje ogólną wymianę: to, co zaoszczędzisz na odczycie, dopłacasz przy zapisie i w dostępności. Cache przywraca też problem nieświeżych danych, który przed chwilą wykluczyły parametry.

</details>

## Ściągawka

| Mechanizm | Spójność | Tolerancja awarii | Koszt / narzut | Typowe zastosowanie |
|---|---|---|---|---|
| **Raft / Paxos** | Liniowa (CP) | $\lfloor (N-1)/2 \rfloor$ węzłów | 1 RTT do większości + `fsync`; 1 lider | Metadane klastra (`etcd`, `Kafka KRaft`, `NATS JetStream`), blokady, konfiguracja |
| **Kworum (`W + R > N`)** | Konfigurowalna (często AP z *sloppy quorum*) | Zależna od `N - W` i `N - R` | Brak pojedynczego lidera, koszt *read repair* | Rozproszone bazy KV/wide-column (Cassandra, ScyllaDB, Dynamo) |
| **Gossip** | Ostateczna (*eventual*) | Bardzo wysoka | $O(\log N)$ rund, stały ruch na węzeł | Wykrywanie członkostwa w klastrze, propagacja stanu węzłów |
| **Zegar wektorowy** | Wykrywanie przyczynowości | Nie dotyczy (struktura metadanych) | Rozmiar wektora rośnie z liczbą węzłów | Wykrywanie równoległych konfliktów bez centralnego lidera |

## Podsumowanie

1. Twierdzenie FLP pokazuje, że w asynchronicznej sieci nie można zagwarantować jednocześnie bezpieczeństwa i postępu przy awariach; Raft i Paxos chronią bezpieczeństwo i wymagają większości ($\lfloor N/2 \rfloor + 1$) do postępu.
2. Klastry Raft buduje się z nieparzystej liczby węzłów (3 lub 5) w obrębie jednego regionu (3 AZ), bo każdy zapis wymaga rundy sieciowej i `fsync` na większości węzłów.
3. Kworum bez lidera (`W + R > N`), *sloppy quorums* i *gossip* rezygnują ze ścisłej spójności na rzecz dostępności, a do wykrywania konfliktów bez zegarów ściennych służą zegary logiczne i wektorowe.

<!-- nawigacja -->

---

**Poprzednia część:** [4. Case studies](../04-case-studies/05-wyszukiwarka-analityka.md) · **Następny moduł:** [2. CRDT i architektura *offline-first*](02-crdt-offline-first.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
