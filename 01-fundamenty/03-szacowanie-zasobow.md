---
id: "3"
title: "Szacowanie zasobów (back-of-the-envelope)"
difficulty: "intermediate"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/02-wymagania-nfr.md"
---

# 3. Szacowanie zasobów (*back-of-the-envelope*)

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [2. Wymagania funkcjonalne i niefunkcjonalne (NFR)](02-wymagania-nfr.md)
- **Cele nauki:**
  1. Znać rzędy wielkości opóźnień sprzętu i przepustowości pojedynczego współczesnego serwera.
  2. Przeliczać użytkowników i urządzenia na **średnie oraz szczytowe RPS/QPS**, **pasmo sieciowe**, **RAM pod cache** oraz **roczny przyrost dysku**.
  3. Wyciągać z krótkiego rachunku decyzje architektoniczne, na przykładzie Systemu Informacji Pasażerskiej (SIP).

---

Ktoś mówi: *„pozycje autobusów będą przychodzić non stop, przecież to ogromny ruch, potrzebujemy Kafki i bazy NoSQL”*. Możesz się z tym zgodzić, zaprzeczyć albo policzyć. Trzecia droga zajmuje dziesięć minut.

Szacowanie „na kopercie” (*back-of-the-envelope estimation*) nie służy do wyliczenia faktury. Ma w kilka minut odpowiedzieć na pytanie o rząd wielkości: *czy ten problem mieści się z zapasem na jednym serwerze z PostgreSQL-em, czy wymaga partycjonowania, osobnej bazy kolumnowej i CDN-u?* Wynik `600` czy `800` żądań na sekundę niczego tu nie zmienia, a `600` czy `600 000` zmienia wszystko. Dlatego zaokrąglasz śmiało, ale każde założenie zapisujesz, żeby dało się je później zakwestionować i podmienić.

W rachunkach pojawiają się **RPS** (żądania na sekundę) i **QPS** (zapytania na sekundę). W praktyce używa się ich zamiennie, byle jasno powiedzieć, co liczysz: jedno żądanie HTTP może oznaczać piętnaście zapytań do bazy.

Bez takiego rachunku spór wygrywa zwykle ten, kto mówi pewniej. Zespół stawia klaster brokera dla kilkuset komunikatów na sekundę albo trzyma miliard wierszy historii w jednej tabeli, bo „na testach działało”. W module najpierw są liczby, które warto mieć w głowie, a potem pełny rachunek dla miejskiego systemu informacji pasażerskiej i decyzje, które z niego wynikają.

## 1. Liczby orientacyjne, które każdy architekt powinien mieć w głowie

Do szybkich rachunków zaokrąglaj do potęg dziesiątki (**1 doba = `86 400 s` ≈ `100 000 s` (`10⁵ s`)**; **1 rok ≈ `3 × 10⁷ s`**). Wartości w tabeli to rzędy wielkości, a nie wyniki pomiaru. Przepustowość bazy i serwisu zależy od zapytań, sprzętu i konfiguracji, więc przed decyzją zmierz ją u siebie:

| Operacja / zasób (współczesny serwer 2026) | Rząd wielkości | Praktyczny wniosek |
|---|---|---|
| Odczyt z pamięci **RAM** | `~100 ns` (`0,0001 ms`) | Struktury *in-memory* w Go wykonują miliony operacji/s na 1 rdzeniu |
| Losowy odczyt z lokalnego **NVMe SSD** | `~20–100 µs` (`0,02–0,1 ms`) | Kilkaset do `1 000×` wolniej niż RAM, ale dysk obsługuje wiele odczytów naraz: `100 000+ IOPS` |
| Sieć wewnątrz jednego Data Center / LAN (RTT) | `~0,3–0,5 ms` | 40 zapytań SQL w pętli N+1 to już `12–20 ms` samego czekania na sieć |
| Zapis transakcyjny PostgreSQL (`COMMIT` z `fsync`) | `~0,5–2 ms` | Jeden serwer PostgreSQL obsługuje tysiące małych transakcji zapisu i dziesiątki tysięcy prostych odczytów po indeksie na sekundę (równoległe `COMMIT`-y dzielą jeden `fsync`) |
| Pojedynczy serwis HTTP/gRPC w **Go** (8 vCPU) | `30 000–100 000+ RPS` | Dla prostych handlerów; zwykle wcześniej kończy się wydajność bazy lub zewnętrznego API niż samego kodu Go |
| Sieć między krajami / kontynentami (RTT) | `30–150 ms` | Prędkości światła w światłowodzie nie przyspieszysz; pomaga tylko przeniesienie treści bliżej użytkownika (CDN) |

Kilka skrótów z tabeli. **RTT** (*round-trip time*) to czas w obie strony, od wysłania pytania do otrzymania odpowiedzi. **IOPS** to operacje wejścia-wyjścia na sekundę. **`fsync`** wymusza fizyczne utrwalenie danych na dysku, zanim baza potwierdzi transakcję. **Pętla N+1** to błąd, w którym pobierasz listę jednym zapytaniem, a potem dla każdego elementu wysyłasz kolejne. **CDN** to sieć serwerów rozmieszczonych blisko użytkowników, przechowujących kopie treści.

Liczby warto pamiętać nie dla dokładności, tylko dla proporcji. Pamięć jest setki razy szybsza od dysku, a dysk kilka do kilkudziesięciu razy szybszy od skoku sieciowego w obrębie serwerowni. Z tego wynika większość decyzji o cache i o tym, ile wywołań między usługami można zmieścić w jednym żądaniu.

## 2. Pełny rachunek krok po kroku: metropolitalny SIP (3 000 pojazdów + 300 000 pasażerów)

Policzmy cały system miejski i sprawdźmy, która jego część jest trudna ze względu na skalę. Kolejność jest zawsze ta sama: założenia, ruch zapisu, ruch odczytu, pamięć, dysk, wnioski.

### A. Strumień zapisu (telemetria GPS z pojazdów)
- **Założenia:** `3 000` autobusów i tramwajów wysyła ramkę pozycji i opóźnienia co `5 sekund`. Pojazdy pracują średnio `16 h` na dobę, a w porannym szczycie 7:30 na trasie są wszystkie `3 000` jednocześnie (+ chwilowe paczki ponowień po wyjeździe z tunelu → mnożnik szczytu `3×`). Jedna ramka JSON/Protobuf + narzut wiersza to ok. **`250 B`**.
- **RPS zapisu:**
  - normalny szczyt floty: $\frac{3\thinspace 000}{5\text{ s}} = \mathbf{600\text{ zapisów/s}}$,
  - pik po chwilowym zaniku sieci (`3×`): **$\mathbf{1\thinspace 800\text{ zapisów/s}}$**.
- **Pasmo sieciowe wejścia:** $1\thinspace 800 \times 250\text{ B} = 450\text{ KB/s} \approx \mathbf{3{,}6\text{ Mbit/s}}$ (ułamek procenta karty `1 Gbit/s`).
- **Wolumen danych i dysk:**
  - liczba rekordów dziennie: $600\text{ /s} \times 16\text{ h} \times 3\thinspace 600\text{ s} \approx \mathbf{34{,}5\text{ mln wierszy/dzień}}$ ($\approx \mathbf{1{,}04\text{ mld wierszy/miesiąc}}$),
  - surowy dysk: $34{,}5\text{ mln} \times 250\text{ B} \approx \mathbf{8{,}6\text{ GB/dzień}} \approx \mathbf{3{,}1\text{ TB/rok}}$ (+ indeksy). Przyjmujemy tu pełną flotę przez 16 h, więc to szacunek z zapasem.

Zauważ, że do pasma liczymy pik, a do dysku średnią. Łącze i procesor muszą wytrzymać najgorszą chwilę, natomiast dysk zapełnia się sumą z całego dnia. Ramka `250 B` nie obejmuje narzutu HTTP i TLS, który może być kilka razy większy od treści. Przy `3,6 Mbit/s` nawet dziesięciokrotność niczego nie zmienia, więc nie ma po co liczyć dokładniej.

### B. Strumień odczytu (tablice przystankowe + aplikacja pasażerów)
- **Założenia:** `2 500` tablic LED na mieście odświeża stan co `10 s` (`250 RPS`) + `300 000` aktywnych pasażerów dziennie (**DAU**, *daily active users*), z czego **25% sprawdza odjazdy w tej samej godzinie porannego szczytu** (`75 000` osób × `10` odświeżeń ekranu w ciągu godziny = `750 000` żądań / `3 600 s` ≈ `210 RPS`, a z zapasem `5×` na chwilowe piki przy deszczu lub awarii metra ≈ **`1 050 RPS`**).
- **Pamięć RAM na *cały aktywny stan miasta na żywo*:**
  - `3 000` pojazdów × `512 B` stanu bieżącego = **`1,5 MB RAM`**.
  - `7 000` słupków przystankowych × `2 KB` gotowej tabliczki najbliższych 10 odjazdów = **`14 MB RAM`**.

Liczba `25%` i `10` odświeżeń to zgadywanie, i to jest w porządku, o ile to wiesz. Sprawdź, co się stanie, gdy pomylisz się dwukrotnie w gorszą stronę: wychodzi `2 100 RPS` i wnioski się nie zmieniają. Gdyby się zmieniały, to założenie należałoby zmierzyć przed podjęciem decyzji.

### C. Jakie decyzje architektoniczne wynikają z tych 6 liczb?
Z rachunku wynikają trzy wnioski:
1. **`1 800 RPS` odbioru i `1 300 RPS` odczytu** (`250` z tablic + `1 050` z aplikacji) to niewielki ruch dla dwóch instancji Go. Druga jest potrzebna ze względu na dostępność, nie na wydajność. **Skala nie uzasadnia tu podziału na mikroserwisy.**
2. **Cały stan „na żywo” miasta waży `~16 MB`.** Mieści się w pamięci procesu Go albo małego Redisa (bazy klucz-wartość trzymanej w RAM), więc zapytania pasażerów i tablic o bieżący stan nie muszą trafiać do bazy SQL.
3. **Skala robi się trudna dopiero przy historii (`1 miliard wierszy/miesiąc`, `3+ TB/rok`).** W jednej niepartycjonowanej tabeli obok sprzedaży biletów indeksy B-Tree przestałyby mieścić się w pamięci, a usuwanie starych danych obciążałoby całą bazę. Tu potrzebny jest zapis wsadowy (*batching co 1 s*), partycjonowanie miesięczne z indeksem `BRIN` i retencją 90 dni albo osobna baza kolumnowa, np. **ClickHouse** (przy kompresji rzędu `5–10×` z `3,1 TB` zostaje kilkaset GB rocznie; dokładny wynik zależy od danych).

**Partycjonowanie** dzieli jedną tabelę na mniejsze części, np. po miesiącu, dzięki czemu stare dane usuwa się przez odłączenie całej części zamiast kasowania milionów wierszy. **BRIN** to mały indeks zapamiętujący zakres wartości w kolejnych blokach tabeli; działa dobrze, gdy dane są dopisywane w kolejności czasu. **Baza kolumnowa** trzyma wartości jednej kolumny razem, więc dobrze je kompresuje i szybko liczy agregaty na miliardach wierszy.

## Ćwiczenia

Zapisz założenia obok każdej liczby. Liczy się to, czy ktoś inny może je sprawdzić, a nie czy twoje wartości zgadzają się z rozwiązaniem.

1. **Mnożnik szczytu (*Peak-to-Average Ratio*):** portal sprzedaży biletów miesięcznych sprzedaje `300 000` biletów w miesiącu. Ktoś podzielił `300 000 / (30 × 100 000 s)` i uznał: *„mamy `0,1 RPS`, wystarczy dowolny serwer”*. Czego ten rachunek nie uwzględnia i jak oszacujesz szczytowe RPS?
2. **Szybki szacunek pamięci sesji/cache:** masz `500 000` aktywnych użytkowników z sesją ważącą `1,5 KB` każda (z replikacją HA `×2`). Ile pamięci RAM potrzebujesz w klastrze Redis?

<details><summary>Rozwiązania referencyjne</summary>

1. Bilety miesięczne kupuje się głównie **na przełomie miesiąca i w ciągu dnia**. Załóżmy więc skrajny, ale możliwy rozkład. Jeśli 60% sprzedaży (`180 000` transakcji) wpada w 1 dzień, a 30% tego dnia w dwie godziny porannego szczytu, to mamy `54 000 / 7 200 s` = `7,5` transakcji na sekundę, czyli **75× więcej niż średnia miesięczna**. To jeszcze nie są żądania: przyjmując `15` żądań przeglądania i logowania na każdy zakup oraz mikro-piki `4×`, dostajemy **`~450 RPS`**.

   Rachunek „`0,1 RPS`” ma więc dwa błędy: uśrednia po całym miesiącu i liczy zakupy zamiast żądań. Liczby są założone, ale kierunek jest ważny: przed szacowaniem zapytaj o sezonowość.
2. `500 000 × 1,5 KB = 750 MB` danych użytecznych. Doliczając ok. `30–40%` narzutu wskaźników i fragmentacji alokatora pamięci (`~1,05 GB`) na węzeł, para Primary + Replica potrzebuje ok. `2 GB` RAM łącznie (w praktyce instancje po `2–4 GB`, bo zapas przyda się na wzrost i na zrzut danych na dysk, który chwilowo zwiększa zużycie pamięci).

   **HA** (*high availability*) oznacza tu drugą kopię gotową do przejęcia ruchu. Replika podwaja potrzebną pamięć, ale nie powiększa miejsca na dane. Jeden węzeł z zapasem w zupełności wystarczy, więc nie ma powodu dzielić Redisa na kilka części.

</details>

## Ściągawka

| Wielkość szacowana | Szybki wzór |
|---|---|
| **Średnie QPS** | $\text{Operacje dziennie} / 10^5\text{ s}$ |
| **Szczytowe QPS (*Peak*)** | Średnie z aktywnych godzin $\times\ (3..10)$ (uwzględnij sezonowość dnia i miesiąca) |
| **Pasmo sieciowe** | $\text{Peak QPS} \times \text{średni rozmiar payloadu} \times 8\text{ bitów}$ |
| **Roczny dysk** | $\text{Rekordy dziennie} \times \text{rozmiar wiersza z indeksami} \times 365$ |
| **Gorący RAM (Cache 80/20)** | $0{,}20 \times \text{dzienny zbiór aktywnych obiektów} \times \text{rozmiar obiektu}$ |

## Podsumowanie

1. Zaczynaj projektowanie od krótkiego rachunku: QPS, pasma, pamięci RAM na gorący zbiór roboczy (*working set*) oraz rocznego przyrostu danych na dysku.
2. Pojemności nie planuj pod średnią dobową ani miesięczną, tylko pod **szczyt komunikacyjny/biznesowy** oraz scenariusz powrotu klientów po chwilowej awarii (*reconnect storm*).
3. Rachunek pokazuje, gdzie skala jest problemem, a gdzie nie. W przykładzie bieżący stan mieści się w kilkunastu megabajtach RAM, a osobnego rozwiązania wymaga tylko historia.

<!-- nawigacja -->

---

**Poprzedni moduł:** [2. Wymagania funkcjonalne i niefunkcjonalne (NFR)](02-wymagania-nfr.md) · **Następny moduł:** [4. Metodyka projektowania systemu (krok po kroku)](04-metodyka-projektowania.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
