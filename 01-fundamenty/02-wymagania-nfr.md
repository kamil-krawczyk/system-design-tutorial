---
id: "2"
title: "Wymagania funkcjonalne i niefunkcjonalne (NFR)"
difficulty: "beginner"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/01-czym-jest-architektura.md"
---

# 2. Wymagania funkcjonalne i niefunkcjonalne (NFR)

## Informacje o module

- **Poziom trudności:** beginner
- **Wymagania wstępne:** [1. Czym naprawdę jest architektura oprogramowania](01-czym-jest-architektura.md)
- **Cele nauki:**
  1. Tłumaczyć ogólne oczekiwania („system ma być szybki i niezawodny”) na mierzalne liczby (**p50/p95/p99**, przepustowość, dostępność, **RPO / RTO**).
  2. Zrozumieć, dlaczego średni czas odpowiedzi wprowadza w błąd, oraz jak mnożą się „dziewiątki” dostępności w łańcuchu zależnych usług.
  3. Odróżniać **SLA**, **SLO** i **SLI**.

---

Wymagania **funkcjonalne** mówią, *co* system robi („pasażer może kupić bilet jednorazowy”, „tablica pokazuje 5 najbliższych odjazdów”) — dla jednego użytkownika spełni je nawet skrypt na laptopie. O kształcie **architektury** decydują głównie **wymagania niefunkcjonalne (NFR, atrybuty jakościowe)**: *dla ilu użytkowników jednocześnie, z jakim opóźnieniem, jaką tolerancją na utratę danych i jakim kosztem przestoju?*

Kłopot w tym, że rzadko ktoś je podaje sam. Słyszysz „ma działać szybko” i „nie może padać”, a każdy rozmówca ma na myśli co innego. Zamiana przymiotnika na liczbę z jednostką i warunkiem pomiaru robi dwie rzeczy: pozwala sprawdzić, czy wymaganie jest spełnione, i pokazuje jego cenę, zanim coś zbudujesz. Pytaj więc: *„co konkretnie się stanie, jeśli ekran załaduje się w 3 sekundy zamiast w 1?”*. Jeśli nic, wymaganie jest luźne.

Pominięcie tej rozmowy zwykle kończy się błędem w jedną z dwóch stron. Albo system powstaje na laptopie i przewraca się przy pierwszym porannym szczycie, albo zespół buduje klaster w dwóch regionach dla usługi, którą wystarczyło podnieść z kopii w kilka godzin. W tym module są miary, którymi opisuje się wymagania: opóźnienie i przepustowość, dostępność wraz z dopuszczalną utratą danych i czasem odtworzenia, a na koniec cele, którymi można sterować na co dzień.

## 1. Latencja (p50, p95, p99) vs przepustowość (Throughput)

To dwie różne miary i poprawienie jednej nie musi poprawić drugiej:

- **Przepustowość (*Throughput*):** ile operacji na sekundę system przetwarza łącznie (np. `1 800 RPS` pakietów GPS, `50 MB/s`).
- **Latencja (*Latency*):** jak długo czeka pojedyncze żądanie na odpowiedź (np. `45 ms`).

**RPS** (*requests per second*) to żądania na sekundę. Zapis wsadowy dobrze pokazuje różnicę: jeśli serwer zbiera wiadomości przez 100 ms i zapisuje je razem, baza przyjmie ich więcej na sekundę (większa przepustowość), ale każda poczeka dłużej (gorsza latencja). Związek działa też w drugą stronę: gdy ruch zbliża się do maksymalnej przepustowości, żądania zaczynają czekać w kolejce i latencja rośnie gwałtownie, na długo przed pełnym wysyceniem.

> **Pułapka (średnia arytmetyczna latencji):** jeśli 99 żądań trwa `10 ms`, a jedno zawisło na `10 000 ms` (10 sekund), średnia wynosi `110 ms` i na wykresie nie widać problemu. Tymczasem co setne żądanie zamraża aplikację. Przy ekranie, który wysyła 20 zapytań do API, szansa trafienia na choć jedno wolne to `1 − 0,99²⁰ ≈ 18%`, czyli prawie co piąte otwarcie ekranu.

Dlatego latencję opisuje się **percentylami**. Percentyl `p95 = 40 ms` znaczy: gdy ustawisz wszystkie żądania od najszybszego do najwolniejszego, 95% z nich skończyło się w czasie nie dłuższym niż 40 ms. Wysokie percentyle pokazują ogon rozkładu (*tail latency*), czyli najwolniejsze żądania:
- **p50 (mediana):** połowa żądań jest szybsza niż ta wartość (typowe odczucie użytkownika),
- **p95 / p99:** 95% / 99% żądań mieści się poniżej tego progu (np. *„`GET /departures`: `p50 < 25 ms`, `p99 < 150 ms` przy ruchu `2 000 RPS`”*).

Zwróć uwagę na końcówkę przykładu. Cel dla latencji bez podanego ruchu niewiele znaczy, bo przy 10 RPS spełni go prawie wszystko.

Ogon bierze się zwykle z rzeczy, które nie dotykają każdego żądania: chybienia w cache, czekania na wolne połączenie z puli, blokady w bazie, przerwy na odśmiecanie pamięci. Średnia je rozmywa, a percentyl je pokazuje. Percentyli z kilku instancji nie wolno przy tym uśredniać: średnia z dwóch `p99` nie jest `p99` całego ruchu. Trzeba zsumować histogramy (liczniki żądań w przedziałach czasu) z instancji i dopiero z nich policzyć percentyl.

## 2. Dostępność („dziewiątki”), mnożenie zależności oraz RPO / RTO

**Dostępność** to część czasu (albo część żądań), w której system robi to, czego od niego oczekujesz. Gdy pada oczekiwanie *„chcemy dostępności 99,999%”*, dobrze jest przełożyć je na minuty przestoju i na koszt. Ostatnia kolumna mówi, czego zwykle wymaga dany poziom. Sama taka architektura go nie gwarantuje, bo wiele awarii bierze się z błędnych wdrożeń i konfiguracji:

| Dostępność | Dopuszczalny przestój **rocznie** | Dopuszczalny przestój **miesięcznie** | Konsekwencja architektoniczna |
|---|---|---|---|
| **99%** („2 dziewiątki”) | 3,65 dnia | ~7,3 godziny | Pojedynczy serwer, nocne okna serwisowe i backup |
| **99,9%** („3 dziewiątki”) | **8 h 46 min** | ~43,8 minuty | Redundancja instancji + automatyczne przełączenie bazy na replikę (*failover*) + wdrożenia bez przestoju |
| **99,99%** („4 dziewiątki”) | **52,6 minuty** | ~4,4 minuty | Kilka stref dostępności (*multi-AZ*); awaria węzła musi obsłużyć się sama, bo 4 minuty miną, zanim ktoś z dyżuru zacznie działać |
| **99,999%** („5 dziewiątek”) | **5,26 minuty** | ~26 sekund | Kilka jednocześnie aktywnych regionów; bardzo wysoki koszt budowy i utrzymania |

**Strefa dostępności** (*availability zone*) to osobna serwerownia z własnym zasilaniem i siecią w obrębie jednego regionu. Każda kolejna dziewiątka to dziesięć razy mniej czasu na awarię, a koszt rośnie przy tym znacznie szybciej niż liniowo. Dlatego warto zapytać, czego potrzebuje użytkownik. Pasażer, który sprawdza rozkład z telefonu w tunelu, ma łączność zawodniejszą niż 99,99% i nie odróżni piątej dziewiątki od trzeciej.

### Matematyka łańcucha synchronicznego
**Zależność synchroniczna** to taka, na której odpowiedź musisz poczekać, żeby dokończyć żądanie. Jeśli jedno żądanie użytkownika przechodzi po kolei przez **4 komponenty** (API Gateway → Zamówienia → Cennik → Baza), a każdy ma niezależną dostępność **99,9%**, łączna dostępność ścieżki to iloczyn:

$$0{,}999^4 \approx 0{,}996$$

To oznacza dostępność **99,6%** — ok. **35 godzin** przestoju rocznie zamiast **8,8 h**!

Każda kolejna synchroniczna zależność na **ścieżce krytycznej** (tej, bez której użytkownik nie dostanie odpowiedzi) obniża dostępność i podbija `p99`. Rachunek zakłada, że awarie są niezależne. Jeśli komponenty stoją na wspólnej maszynie, sieci lub bazie, padają razem i sam iloczyn nie opisuje już ryzyka. W drugą stronę działa redundancja: dwie niezależne instancje o dostępności 99% są jednocześnie niedostępne przez 1% × 1% czasu, co daje 99,99%, o ile przełączenie między nimi działa.

### RPO vs RTO (ciągłość działania przy katastrofie)
Plan odtworzenia po katastrofie, takiej jak utrata dysku albo całej serwerowni (*Disaster Recovery*), opisują dwa parametry:

- **RPO (*Recovery Point Objective* — ile danych możemy maksymalnie stracić, mierzone w czasie wstecz):**
  - `RPO = 24 h` → wystarczy nocny `pg_dump`,
  - `RPO < 5 min` → wymagana ciągła archiwizacja dziennika WAL / replikacja strumieniowa,
  - `RPO = 0` → replikacja synchroniczna na oddzielny węzeł (droższa i zwiększająca latencję zapisu).
- **RTO (*Recovery Time Objective* — w jakim czasie system musi znów działać):**
  - `RTO = 4 h` → odtworzenie bazy z backupu na zapasową maszynę przez inżyniera,
  - `RTO < 2 min` → gorąca replika *standby* z automatycznym przełączeniem.

**WAL** (*Write-Ahead Log*) to dziennik, do którego PostgreSQL zapisuje każdą zmianę przed naniesieniem jej na pliki tabel. Przesyłając go na inną maszynę, masz jej kopię niemal na bieżąco. Przy replikacji **synchronicznej** `COMMIT` czeka, aż replika potwierdzi zapis, więc zatwierdzona transakcja istnieje w dwóch miejscach. Ma to cenę, o której łatwo zapomnieć: gdy jedyna synchroniczna replika przestanie odpowiadać, zapisy na głównym serwerze stają. Stąd w praktyce dwie repliki, z których potwierdzić musi dowolna jedna.

Replika chroni przed utratą maszyny, ale nie przed błędem: omyłkowy `DELETE` trafi na nią razem z resztą zmian. Kopia zapasowa z możliwością cofnięcia się do wybranej chwili (*point-in-time recovery*) jest potrzebna niezależnie od replikacji. A RTO, którego nigdy nie zmierzono próbnym odtworzeniem, jest tylko życzeniem.

## 3. SLI, SLO i SLA — trzy skróty, których nie wolno mylić

Kolejność jest taka: najpierw coś mierzysz, potem ustalasz cel dla pomiaru, a dopiero na końcu obiecujesz coś klientowi.

- **SLI (*Service Level Indicator*):** konkretny pomiar techniczny (np. *odsetek żądań `/departures` zakończonych kodem `< 500` w czasie `< 150 ms`*).
- **SLO (*Service Level Objective*):** wewnętrzny cel dla SLI (np. *`99,9%` w oknie 30 dni*). Różnica `100% - SLO` (`0,1%`) to twój **budżet błędów (*Error Budget*)** — tyle nieudanych żądań możesz „wydać” na wdrożenia i zmiany, zanim cel zostanie złamany.
- **SLA (*Service Level Agreement*):** umowa z klientem (np. z miastem), której złamanie oznacza kary. **Wewnętrzne SLO ustaw ostrzej niż umowne SLA** (np. `SLO = 99,95%` przy `SLA = 99,9%`), żeby alert zadziałał, zanim złamiesz umowę.

Budżet błędów zamienia spór „wdrażać czy stabilizować” w liczbę. Przy 10 milionach żądań w miesiącu i celu `99,9%` wolno nieudanie obsłużyć 10 000. Dopóki budżet jest, zespół może ryzykować szybsze zmiany. Gdy się wyczerpał, pierwszeństwo dostaje niezawodność. Cel `100%` nie daje żadnego budżetu, czyli zakazuje zmian.

Ważne jest też, **gdzie** mierzysz. Licznik wewnątrz aplikacji nie zapisze żądania, które do niej nie dotarło, bo proces leżał albo odrzucił je balancer. Pomiar z balancera lub z zewnątrz widzi więcej z tego, co widzi użytkownik. Dlatego w opisie SLI warto od razu podać miejsce pomiaru.

## Ćwiczenia

W obu zadaniach odpowiadaj liczbami. „Wysoka dostępność” nie jest odpowiedzią.

1. **Przekład języka biznesu na NFR:** dyrektor produktu mówi: *„Moduł zakupu biletów nie może nigdy padać ani gubić wpłat, a mapa autobusów na żywo ma działać błyskawicznie”*. Zaproponuj konkretne, sensowne i **różne** wymagania NFR (`SLO`, `RPO`, `spójność`) dla obu tych podsystemów.
2. **Pułapka zewnętrznego SLA:** twój system logowania wywołuje synchronicznie przy każdym żądaniu zewnętrznego dostawcę SMS/tożsamości z umownym `SLA = 99,5%`. Czy możesz obiecać klientowi `SLA = 99,95%` na proces logowania bez zmiany architektury?

<details><summary>Rozwiązania referencyjne</summary>

1. Te dwa podsystemy mają inne priorytety, dlatego **nie ustala się jednych NFR dla całego systemu**:
   - **Zakup biletów i płatności:** twarda spójność transakcyjna (`ACID`), **`RPO = 0`** dla zatwierdzonych transakcji (replikacja synchroniczna), `RTO < 15 min`, latencja `p99 < 800 ms` wystarczy, `SLO = 99,95%`.
   - **Mapa GPS pojazdów na żywo:** wysoka dostępność z łagodną degradacją (*graceful degradation*: gdy brakuje danych GPS, pokazujemy rozkład planowy), latencja odczytu `p99 < 100 ms`, natomiast **`RPO` dla pojedynczej ramki GPS jest luźne** — utrata jednej pozycji nie szkodzi, skoro następna przyjdzie za 5 sekund.

   „Nigdy nie może padać” trzeba przy tym odesłać z powrotem z ceną: `99,95%` to ok. 22 minuty niedostępności miesięcznie. Jeśli to za dużo, niech rozmówca zobaczy, ile kosztuje następny poziom, i sam zdecyduje.
2. **Nie.** Synchroniczna zależność ogranicza dostępność z góry: jeśli dostawca zapewnia tylko `99,5%`, logowanie nie może obiecać więcej. Dla SMS-ów pomaga drugi operator z automatycznym przełączeniem. Dla dostawcy tożsamości — lokalna weryfikacja podpisanych tokenów JWT z kluczem publicznym trzymanym w pamięci. To drugie chroni tylko osoby już zalogowane; nowe logowanie nadal wymaga działającego dostawcy.

   **JWT** to token, który zawiera dane o użytkowniku i podpis, więc serwis sprawdza go sam, bez pytania dostawcy. Ceną jest opóźnione odbieranie dostępu: token zablokowanego użytkownika działa do końca ważności. Zwróć też uwagę, że dostawca może w praktyce działać lepiej niż `99,5%`, ale obiecujesz na podstawie tego, do czego się zobowiązał.

</details>

## Ściągawka

| Pojęcie | Pytanie kontrolne | Przykład dobrego zapisu |
|---|---|---|
| **Latencja (`p95`/`p99`)** | Jak szybko odpowiada ogon najwolniejszych żądań? | `GET /api/stops`: `p95 < 40 ms`, `p99 < 120 ms` |
| **Throughput** | Jaki ruch średni i szczytowy musimy udźwignąć? | `600 RPS` średnio, `2 500 RPS` w szczycie 7:30–8:30 |
| **Dostępność (`SLO`/`SLA`)** | Ile minut przestoju w miesiącu akceptujemy? | `SLO 99,95%` (~22 min/mies.), `SLA 99,9%` |
| **RPO** | Ile sekund/godzin zapisanych danych możemy utracić w razie katastrofy? | Płatności: `RPO = 0`; logi analityczne: `RPO = 1 h` |
| **RTO** | Ile czasu może trwać podniesienie systemu po katastrofie? | `RTO < 30 min` |

## Podsumowanie

1. Zamieniaj przymiotniki („szybki”, „skalowalny”, „bezpieczny”) na mierzalne liczby: percentyle `p95`/`p99`, szczytowe `RPS`, `SLO`, `RPO` i `RTO`.
2. Rozdzielaj wymagania NFR per poddomena — sprzedaż finansowa i strumień telemetrii GPS w tym samym systemie mają inne priorytety spójności i kosztu przestoju.
3. Minimalizuj liczbę synchronicznych skoków sieciowych na ścieżce krytycznej, bo każdy z nich dokłada własne awarie i własny ogon latencji.

<!-- nawigacja -->

---

**Poprzedni moduł:** [1. Czym naprawdę jest architektura oprogramowania](01-czym-jest-architektura.md) · **Następny moduł:** [3. Szacowanie zasobów (*back-of-the-envelope*)](03-szacowanie-zasobow.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
