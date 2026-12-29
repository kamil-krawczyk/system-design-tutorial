---
id: "4"
title: "Sieć, transport i Edge: TCP, QUIC, DNS, CDN, Proxy"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "01-fundamenty/05-skalowanie-stateless.md"
  - "01-fundamenty/07-cache-w-architekturze.md"
  - "01-fundamenty/08-api-i-protokoly.md"
---

# 4. Sieć, transport i Edge: TCP, QUIC, DNS, CDN, Proxy

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [5. Skalowanie pionowe vs poziome](../01-fundamenty/05-skalowanie-stateless.md), [7. Cache'owanie w architekturze](../01-fundamenty/07-cache-w-architekturze.md), [8. Projektowanie API i dobór protokołów](../01-fundamenty/08-api-i-protokoly.md)
- **Cele nauki:**
  1. Zrozumieć, co dzieje się poniżej HTTP/gRPC: **TCP handshake**, *slow start*, kontrola przeciążeń (CUBIC/BBR), **TLS 1.3** i **HTTP/3 (QUIC)**.
  2. Wyjaśnić, dlaczego **HTTP/2 cierpi na *head-of-line blocking* w warstwie TCP** i jak QUIC rozwiązuje ten problem na sieciach komórkowych.
  3. Projektować warstwę brzegową: **GeoDNS vs Anycast**, pułapki **TTL w DNS przy failoverze**, wzorce **CDN (*stale-while-revalidate*, *origin shield*)** oraz **reverse proxy (Envoy, L4 vs L7, *egress control*)**.

---

Na diagramie strzałka między klientem a API nie ma kosztu. W rzeczywistości, zanim do serwera Go dotrze pierwszy bajt JSON-a, żądanie przechodzi przez DNS, uzgadnianie TCP, szyfrowanie TLS, węzeł CDN i reverse proxy. Na wolnym łączu te kroki trwają dłużej niż obsługa żądania, a część z nich można skrócić **bez zmian w kodzie aplikacji**.

Podstawowa miara to **RTT** (*round-trip time*), czyli czas podróży pakietu tam i z powrotem. Zależy głównie od odległości i rodzaju łącza, więc szybszy serwer go nie skróci. Dlatego optymalizacja sieci sprowadza się do dwóch rzeczy: mniej takich podróży i krótsza droga. **Edge** (brzeg) to serwery stojące blisko użytkownika, przed twoim właściwym backendem.

Bez tej wiedzy zespół potrafi tygodniami skracać zapytania o milisekundy, gdy użytkownik traci setki na samo zestawienie połączenia. Moduł idzie drogą żądania: koszt uzgadniania TCP i TLS, to, co zmienia HTTP/3 na zawodnym łączu, rola i ograniczenia DNS przy przełączaniu ruchu oraz warstwa brzegowa, która potrafi odpowiedzieć za twój serwer.

## 1. TCP, TLS 1.3 i koszt nawiązania połączenia

Dla użytkownika mobilnego z RTT równym `60 ms` otwarcie nowego połączenia HTTPS trwa dłużej niż samo zapytanie API:
- **TCP 3-way handshake (`SYN` → `SYN-ACK` → `ACK`):** `1 RTT` (`60 ms`).
- **TLS 1.3 handshake:** `1 RTT` (`60 ms`; starsze TLS 1.2 wymagało `2 RTT`). Przy wznowieniu sesji **TLS 1.3 0-RTT** dane można wysłać od razu, ale uwaga: **dane 0-RTT są podatne na atak powtórzenia (*replay attack*)**, więc wolno je stosować wyłącznie dla operacji, których powtórzenie nie szkodzi (np. `GET`), a nie dla `POST /payments`.
- **TCP Slow Start:** nowe połączenie TCP nie wysyła od razu z pełną prędkością łącza — zaczyna od małego okna przeciążenia (`initcwnd = 10` segmentów ≈ `14 KB`) i podwaja je w każdej kolejnej rundzie RTT. Jeśli odpowiedź JSON ma `45 KB`, potrzebne są trzy rundy (`14 + 28 = 42 KB` to jeszcze za mało).

**TCP** pilnuje, żeby bajty dotarły w komplecie i po kolei, a **TLS** je szyfruje i pozwala sprawdzić, z kim rozmawiasz. Oba przed pierwszym żądaniem muszą się umówić, i to kosztują te podróże. **Okno przeciążenia** to ilość danych, które nadawca może wysłać bez czekania na potwierdzenie. Praktyczny wniosek: połączenie już otwarte i „rozpędzone” jest dużo cenniejsze niż nowe, więc klient HTTP w Go powinien być jeden, współdzielony, a ciało odpowiedzi doczytane i zamknięte.

> **W produkcji (BBR vs CUBIC):** domyślny w Linuksie algorytm kontroli przeciążeń (**CUBIC**) traktuje utratę pakietu jako sygnał przeciążenia i zmniejsza prędkość wysyłania. Na łączach komórkowych i międzykontynentalnych z losowym gubieniem pakietów (`0,5–1%`) algorytm **BBR** (oparty na pomiarze przepustowości i minimalnego RTT) często utrzymuje wyższą przepustowość. Włącza się go po stronie serwera. Zmierz efekt na swoim ruchu: gdy strat jest mało, różnica bywa niewielka, a starsza wersja BBR potrafi zabierać pasmo połączeniom CUBIC na tym samym łączu.

## 2. HTTP/2 vs HTTP/3 (QUIC) — jak to działa

**HTTP/2** wprowadził multipleksowanie wielu strumieni logicznych (np. 10 równoległych wywołań API lub gRPC) na jednym połączeniu TCP, usuwając blokowanie na poziomie HTTP/1.1. Został jednak jeden problem: **Head-of-Line (HoL) Blocking w warstwie TCP**.

**Multipleksowanie** to przeplatanie wielu niezależnych wymian w jednym połączeniu, tak że wolna odpowiedź nie blokuje kolejnych. **Head-of-line blocking** to sytuacja, w której pierwszy element kolejki wstrzymuje wszystkie za nim.

### Jak to działa: HoL blocking w TCP vs niezależne strumienie w QUIC

TCP gwarantuje dostarczanie bajtów w kolejności. Jeśli zgubi się **jeden pakiet** należący do strumienia A, jądro systemu operacyjnego wstrzymuje dostarczanie do aplikacji **wszystkich kolejnych pakietów** — także tych należących do strumieni B i C — dopóki brakujący pakiet nie zostanie retransmitowany.

**HTTP/3** przenosi transport na **QUIC** (zbudowany nad **UDP** w przestrzeni użytkownika):
1. Każdy strumień QUIC ma własną kolejność dostarczania — strata pakietu w strumieniu A **nie blokuje** strumieni B i C.
2. **TLS 1.3 jest wbudowany w sam handshake QUIC**, co skraca zestawienie nowego połączenia do **`1 RTT`** (zamiast `2 RTT` dla TCP + TLS 1.3).
3. **Connection Migration:** połączenie QUIC identyfikowane jest przez `Connection ID`, a nie czwórkę `(src IP, src port, dst IP, dst port)`. Gdy pasażer przechodzi z Wi-Fi na 5G, połączenie **może przetrwać** (o ile serwer i load balancer przed nim to obsługują).

Kosztem jest UDP: niektóre sieci firmowe go blokują, więc serwer musi nadal obsługiwać HTTP/2. Pierwsza wizyta też zwykle zaczyna się od HTTP/2, bo o HTTP/3 przeglądarka dowiaduje się z nagłówka `Alt-Svc` albo z DNS.

```mermaid
sequenceDiagram
    participant C as "Klient (RTT 60 ms)"
    participant T as "Serwer HTTP/2 (TCP + TLS 1.3)"
    participant Q as "Serwer HTTP/3 (QUIC / UDP)"

    Note over C,T: "Nowe połączenie HTTP/2: 2 RTT przed wysłaniem HTTP"
    C->>T: "TCP SYN (0 ms)"
    T-->>C: "TCP SYN-ACK (60 ms)"
    C->>T: "TCP ACK + TLS ClientHello (60 ms)"
    T-->>C: "TLS ServerHello + Finished (120 ms)"
    C->>T: "HTTP GET /api (120 ms -> odpowiedź w 180 ms)"

    Note over C,Q: "Nowe połączenie HTTP/3 (QUIC): 1 RTT przed wysłaniem HTTP"
    C->>Q: "QUIC Initial + TLS ClientHello (0 ms)"
    Q-->>C: "QUIC Handshake + TLS Finished (60 ms)"
    C->>Q: "HTTP/3 GET /api (60 ms -> odpowiedź w 120 ms)"
```

> **Pułapka (HTTP/3 w komunikacji serwer-serwer):** w stabilnej sieci centrum danych (`RTT < 1 ms`, prawie bez strat pakietów) z długo otwartymi pulami połączeń gRPC, HTTP/2 po TCP z odciążeniami w jądrze i karcie sieciowej (TSO, GSO, GRO) często zużywa **mniej CPU** niż QUIC w przestrzeni użytkownika. HTTP/3 przydaje się głównie na **ostatnim odcinku** (klient końcowy ↔ Edge/CDN).

**UDP** wysyła pojedyncze datagramy bez gwarancji dostarczenia i kolejności, więc wszystko, co daje TCP, QUIC buduje nad nim sam. Robi to w bibliotece aplikacji, dzięki czemu można go rozwijać bez czekania na aktualizacje systemów operacyjnych.

## 3. DNS w architekturze: GeoDNS, Anycast i pułapka TTL

DNS jest pierwszym punktem routingu ruchu i podczas awarii często nie działa tak szybko, jak się zakłada.

**DNS** zamienia nazwę na adres. Odpowiedź ma **TTL**, czyli czas, przez który wolno ją trzymać w pamięci podręcznej. **Resolver** to serwer, który w imieniu klienta szuka tej odpowiedzi, a **BGP** to protokół, którym sieci operatorów ogłaszają sobie, przez którą drogę dotrzeć pod dany adres.

- **GeoDNS:** serwer DNS zwraca inny adres IP w zależności od lokalizacji resolvera klienta (np. użytkownik z Warszawy dostaje IP regionu `eu-central-1`, z Nowego Jorku `us-east-1`). Wada: geolokalizacja bywa niedokładna, gdy użytkownik korzysta z centralnego VPN lub publicznego DNS bez rozszerzenia EDNS Client Subnet.
- **Anycast BGP:** ten sam adres IP jest rozgłaszany jednocześnie z dziesiątek punktów obecności (**PoP**) na świecie (tak działają Cloudflare, Fastly, Google). Routery internetowe (BGP) kierują pakiety do najbliższego topologicznie PoP, a w razie awarii całego PoP ruch w kilka–kilkanaście sekund przechodzi do kolejnego — **bez zmiany wpisów DNS**. Otwarte połączenia TCP zostają przy tym zerwane, bo nowy węzeł ich nie zna.

> **Pułapka (failover przez DNS i ignorowany TTL):** ustawienie `TTL = 30 s` na rekordzie `A` nie gwarantuje przełączenia ruchu w 30 sekund. Część operatorów ISP, przeglądarek i **bibliotek klienckich (np. cache DNS w JVM)** przechowuje adres dłużej. Go nie ma własnego cache DNS, ale tak jak inni klienci trzyma otwarte połączenia `keep-alive` — dopóki stare połączenie działa, nowy rekord nie ma znaczenia. Do szybkiego przełączania w obrębie regionu używaj Anycastu lub load balancera L4, a nie samego DNS.

## 4. CDN, *edge compute* i *reverse proxy* (L4 vs L7, *egress*)

**CDN** to sieć serwerów pośredniczących rozsianych po świecie, a **origin** to twój serwer, z którego pobierają oryginał. Każda odpowiedź podana z CDN to krótsza droga dla użytkownika i żądanie mniej dla ciebie. Ryzyko leży w tym, co wolno zapamiętać: odpowiedź zależna od zalogowanej osoby, oznaczona jako `public`, może trafić do kogoś innego. Takie odpowiedzi oznaczaj `private` lub `no-store`.

### CDN i świeżość bez uderzenia w origin
CDN serwuje pliki statyczne, ale może też uruchamiać kod blisko użytkownika (*edge compute*) i chronić backend przed ruchem:
- **`Cache-Control: public, max-age=10, stale-while-revalidate=60`:** przez 10 s odpowiedź jest świeża; między 10. a 70. sekundą CDN **od razu oddaje nieświeżą kopię**, bez czekania na origin, a w tle wysyła **jedno** żądanie odświeżenia do originu.
- **`stale-if-error=3600`:** jeśli twój backend padnie z błędem `5xx`, CDN przez godzinę nadal serwuje ostatnią poprawną kopię z pamięci podręcznej.
- **Origin Shield:** dodatkowa warstwa pośrednia CDN przed twoim serwerem. Zamiast 200 węzłów PoP pytających origin po wygaśnięciu cache'u, wszystkie 200 PoP pyta **1 węzeł shield**, a origin dostaje **1 żądanie**.

### Reverse proxy (Envoy / Caddy / HAProxy): L4 vs L7 i *egress control*
- **Proxy L4 (TCP/UDP, np. NLB / IPVS / Envoy TCP):** przekazuje pakiety bez deszyfrowania TLS i bez znajomości HTTP. Ma mały narzut i obsługuje bardzo dużo połączeń, ale nie umie routować po ścieżce URL ani robić *retry* na poziomie pojedynczego żądania HTTP.
- **Proxy L7 (HTTP/gRPC, np. Envoy):** terminuje TLS, rozumie ścieżki, nagłówki, gRPC (równoważenie pojedynczych wywołań RPC zamiast tylko połączeń TCP), wykonuje *circuit breaking*, wstrzykuje nagłówki `traceparent` i wymusza limity.
- **Egress Proxy:** przez kontrolowane proxy można prowadzić nie tylko ruch przychodzący (*ingress*), ale też **wychodzący (*egress*)** do zewnętrznych API (operator płatności, dostawcy SMS, LLM). Daje to listę dozwolonych domen (ochrona przed eksfiltracją danych i SSRF), jednolite limity timeoutów, logowanie i centralną rotację certyfikatów mTLS.

L4 i L7 to numery warstw z modelu sieciowego: transportowej i aplikacyjnej. **SSRF** to atak, w którym ktoś nakłania twój serwer do wysłania żądania pod adres wybrany przez atakującego, np. wewnętrzny. Każde proxy w ścieżce to też element do utrzymania i miejsce z własnymi timeoutami, które muszą być spójne z resztą (moduł 8 części o danych: budżet czasu).

### Szacunek na serwetce: efekt *Origin Shield* przy globalnym starcie

Serwis informacyjny publikuje artykuł dostępny w `150` punktach PoP CDN z `s-maxage=5`.
- Bez *Origin Shield*: co `5 s` nawet `150` węzłów PoP odpytuje origin jednocześnie = **`30 RPS` do originu na jeden artykuł** (a dla 100 popularnych artykułów `3 000 RPS`).
- Z *Origin Shield* (1 warstwa zbiorcza + *request coalescing*): co `5 s` do originu trafia **1 żądanie** na artykuł (`0,2 RPS` zamiast `30 RPS` — **150-krotna redukcja**).

## Ćwiczenia

W obu zadaniach prześledź, kto i kiedy podejmuje decyzję: przy otwieraniu połączenia czy przy każdym żądaniu.

1. **Zagadka wolnego gRPC za load balancerem L4:** zespół wdrożył 5 instancji serwera gRPC w Go za load balancerem **L4** (TCP) i uruchomił 2 instancje klienta. Podczas testu obciążeniowego cały ruch trafia na 2 z 5 serwerów, a 3 stoją bezczynne. Dlaczego?
2. **Wybór strategii nagłówka `Cache-Control`:** projektujesz publiczny endpoint `GET /api/v1/exchange-rates` (kursy walut odświeżane co minutę, dopuszczalne opóźnienie do 5 minut w razie awarii dostawcy). Zaproponuj konkretny nagłówek `Cache-Control` dla CDN i wyjaśnij każdą dyrektywę.

<details><summary>Rozwiązania referencyjne</summary>

1. gRPC używa **HTTP/2**, które utrzymuje **jedno długo otwarte połączenie TCP** i multipleksuje na nim wszystkie wywołania RPC. Load balancer **L4** podejmuje decyzję o wyborze backendu **tylko raz — w momencie nawiązania połączenia TCP**. Skoro są 2 instancje klienta, otworzyły 2 połączenia TCP do 2 serwerów i cały ruch płynie wyłącznie przez nie. Rozwiązanie: load balancing **L7** (np. Envoy rozumiejący HTTP/2/gRPC) albo równoważenie po stronie klienta (*client-side load balancing* z wykrywaniem usług / headless DNS).

   Ten sam efekt pojawia się po dołożeniu serwerów: istniejące połączenia nie przeniosą się same. Dlatego serwery gRPC często ograniczają maksymalny wiek połączenia (`MaxConnectionAge`), żeby klienci co jakiś czas łączyli się od nowa.

2. `Cache-Control: public, max-age=60, stale-while-revalidate=30, stale-if-error=300`.
   - `public`: zezwala współdzielonym cache'om (CDN) na zapis odpowiedzi.
   - `max-age=60`: CDN (i przeglądarka) trzyma odpowiedź jako świeżą przez `60 s`.
   - `stale-while-revalidate=30`: po upływie `60 s` przez kolejne `30 s` użytkownicy od razu dostają poprzednią wartość bez czekania na origin, a CDN odświeża ją w tle.
   - `stale-if-error=300`: w razie błędu `5xx` na originie CDN serwuje ostatnią poprawną tabelę kursów jeszcze przez 5 minut.

   Dlaczego nie `s-maxage=60`, które dotyczy tylko współdzielonych cache'ów? Według RFC 9111 `s-maxage` działa też jak `proxy-revalidate`, czyli zabrania podawania nieświeżej kopii. CDN, który trzyma się tego ściśle, pominie obie dyrektywy `stale-*`. Jeśli przeglądarka ma mieć inny czas niż CDN, użyj osobnego nagłówka `CDN-Cache-Control` (sprawdź, czy twój CDN go obsługuje).

</details>

## Ściągawka

| Warstwa / mechanizm | Parametr / zjawisko | Wniosek |
|---|---|---|
| **TCP + TLS 1.3** | `2 RTT` na start + *Slow Start* | Utrzymuj pule połączeń (`keep-alive`), unikaj 0-RTT dla mutacji |
| **HTTP/3 (QUIC)** | Brak HoL między strumieniami, `1 RTT`, *Connection Migration* | Przydatny między klientem mobilnym a Edge/CDN; w LAN często wystarcza HTTP/2 |
| **DNS (GeoDNS / TTL)** | Ignorowane krótkie TTL, otwarte połączenia TCP | Nie polegaj wyłącznie na DNS przy szybkim failoverze — użyj Anycastu / LB |
| **CDN** | `stale-while-revalidate`, `stale-if-error`, *Origin Shield* | Chroni origin przed skokiem ruchu i ukrywa krótkie awarie backendu |
| **Proxy L4 vs L7** | L4 równoważy połączenia, L7 równoważy żądania | Dla gRPC/HTTP/2 wymagany LB L7 lub *client-side LB* |

## Podsumowanie

1. Zanim zaczniesz optymalizować kod aplikacji, sprawdź koszt transportu: nowe połączenia TCP+TLS, *slow start* oraz *head-of-line blocking* w HTTP/2 potrafią trwać dłużej niż obsługa żądania.
2. HTTP/3 (QUIC) rozwiązuje blokowanie strumieni na stratnych łączach i obsługuje zmianę sieci (Wi-Fi → 5G) bez zrywania sesji.
3. Dobrze skonfigurowana warstwa brzegowa (Anycast, *Origin Shield*, `stale-while-revalidate`, proxy L7 i kontrola *egress*) przejmuje skoki ruchu i część awarii, zanim dotrą do backendu.

<!-- nawigacja -->

---

**Poprzedni moduł:** [3. Silniki składowania: B-Tree vs LSM-Tree](03-storage-engines-btree-lsm.md) · **Następny moduł:** [5. Przetwarzanie strumieniowe (*Stream Processing*) i CDC](05-stream-processing-cdc.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
