---
id: "5"
title: "Przetwarzanie strumieniowe (Stream Processing) i CDC"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "02-dane/06-transakcje-outbox-saga.md"
  - "02-dane/09-eda-brokery.md"
---

# 5. Przetwarzanie strumieniowe (*Stream Processing*) i CDC

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [6. Transakcje rozproszone, idempotencja i Saga](../02-dane/06-transakcje-outbox-saga.md), [9. Message brokery i EDA](../02-dane/09-eda-brokery.md)
- **Cele nauki:**
  1. Odróżnić zwykłego konsumenta kolejki od stanowego silnika przetwarzania strumieniowego (**Apache Flink**, **Kafka Streams**).
  2. Zrozumieć pojęcia strumieniowe: ***event time* vs *processing time***, typy okien (*tumbling*, *sliding*, *session*), ***watermarks*** i obsługę spóźnionych zdarzeń (*late-arriving data*).
  3. Ocenić obietnicę ***exactly-once semantics* (EOS)** oraz wybrać wzorzec **CDC (*Change Data Capture*) z PostgreSQL** (Debezium + WAL vs Transactional Outbox).

---

Zwykły worker czytający wiadomości z NATS lub Kafki radzi sobie z bezstanowym przetwarzaniem pojedynczych zdarzeń (*„dostałem zdarzenie ZamówienieZłożone → wyślij e-mail”*). Trudniej jest z wymaganiami takimi jak: *„wykryj kartę płatniczą, z której w dowolnym 5-minutowym oknie wykonano ponad 4 transakcje w różnych krajach”* albo *„policz średnią prędkość każdego autobusu w oknach minutowych, nawet jeśli modem GPS wysłał pakiet z 40-sekundowym opóźnieniem”*. Tu trzeba pamiętać wcześniejsze zdarzenia i pilnować czasu. Zajmuje się tym **przetwarzanie strumieniowe (*Stream Processing*)**.

**Strumień** to ciąg zdarzeń bez końca, więc nie można poczekać na wszystkie i dopiero policzyć. **Stan** to to, co trzeba pamiętać między zdarzeniami, np. transakcje karty z ostatnich 5 minut, a **okno** to wycinek czasu, dla którego liczysz wynik.

Pierwsza próba zwykle polega na tym, że konsument dopisuje zdarzenia do tabeli, a zapytanie co minutę liczy wyniki. Przy małym ruchu to wystarcza. Kłopoty zaczynają się ze spóźnionymi danymi, z oknami nakładającymi się na siebie i z restartem w połowie przetwarzania. Moduł pokazuje, jak rozwiązują je silniki strumieniowe, co naprawdę znaczy „dokładnie raz” i jak pobierać zmiany wprost z bazy.

## 1. Kolejka vs silnik strumieniowy (Flink / Kafka Streams)

Różnica sprowadza się do **zarządzania stanem w czasie**:
- **Zwykły konsument kolejki:** przetwarza komunikat `i`, zapisuje wynik do zewnętrznej bazy, potwierdza offset. Jeśli ma liczyć agregaty w oknach czasu, sam musi budować tabele pośrednie, pilnować spóźnionych danych i martwić się spójnością offsetu ze stanem.
- **Silnik strumieniowy (Flink, Kafka Streams):** trzyma **lokalny stan partycjonowany** obok kodu przetwarzającego (zazwyczaj w osadzonym **RocksDB** — silniku LSM-Tree z modułu 3), zabezpiecza go razem z offsetami i ma gotowe operacje na oknach czasu. Flink zapisuje w tym celu okresowe, spójne migawki (*checkpoints*), a Kafka Streams wysyła zmiany stanu do osobnych tematów Kafki (*changelog*).

**Checkpoint** to zapisany w trwałym miejscu obraz stanu razem z pozycją w strumieniu. Po awarii silnik wraca do niego i czyta zdarzenia od tej pozycji ponownie, więc wynik wychodzi taki, jakby awarii nie było. Taki silnik to jednak osobny klaster (Flink) lub spora biblioteka (Kafka Streams) z własnym strojeniem i aktualizacjami. Jeśli wystarcza agregacja w SQL co kilka minut, zacznij od niej.

## 2. Czas zdarzenia, okna i *watermarks* — jak to działa

Okna można liczyć na dwa sposoby. Pierwszy to liczenie według **czasu przetworzenia (*processing time*)** — czyli zegara serwera w chwili odbioru wiadomości. Jeśli usługa ma 10-minutową przerwę, a potem nadrobi zaległości z Kafki, wszystkie zdarzenia z ostatnich 10 minut wpadną w jedno 1-minutowe okno, generując fałszywe alarmy.

Dlatego okna liczy się zwykle według **czasu zdarzenia (*event time*)** — znacznika z momentu, kiedy zdarzenie faktycznie zaszło.

### Typy okien czasowych
- **Tumbling (rozłączne):** stała długość bez nakładania, np. `[12:00–12:05)`, `[12:05–12:10)`. Każde zdarzenie trafia do dokładnie jednego okna.
- **Sliding / Hopping (przesuwne):** długość okna `5 min`, krok `1 min`. Zdarzenie trafia do kilku okien naraz (np. wykrywanie anomalii na bieżąco).
- **Session (sesyjne):** dynamiczne okna zamykane po okresie bezczynności użytkownika (np. `gap = 15 min`), przydatne do analizy ścieżki w aplikacji.

### Jak to działa: *watermarks* i *late-arriving data*

Skoro zdarzenia z sieci mogą przychodzić z opóźnieniem i w przestawionej kolejności, skąd silnik wie, że może już **zamknąć okno `[12:00–12:05)`** i wyemitować wynik? Do tego służy **watermark** — specjalny znacznik czasu $W(t)$ płynący w strumieniu, który deklaruje: *„zakładamy, że nie pojawią się już żadne zdarzenia starsze niż czas $`t`$”*.

Przykładowo strategia *bounded out-of-orderness* ustawia watermark jako:
$$W = \max(\text{event time}) - \text{dozwolone opóźnienie}$$

```mermaid
flowchart LR
    EV["Zdarzenia (event_time)<br/>12:04:50, 12:05:10, 12:04:58..."] --> WM["Generator Watermarków<br/>W = max_ts - 30 s"]
    WM -- "W >= 12:05:00" --> WIN["Zamknij okno [12:00-12:05)<br/>i wyemituj wynik"]
    EV -- "Spóźnione zdarzenie<br/>(event_time < W)" --> LATE{"Polityka late data"}
    LATE -- "allowedLateness (np. 5 min)" --> UPD["Przelicz i wyślij korektę wyniku"]
    LATE -- "Poza limitem" --> SIDE["Side Output / DLQ<br/>(do przeliczenia wsadowego)"]
```

Watermark rośnie tylko wtedy, gdy przychodzą zdarzenia. Jeśli jedna partycja ucichnie, wstrzymuje okna we wszystkich, dlatego silniki pozwalają oznaczyć ją jako bezczynną (we Flinku `withIdleness`). Z kolei jedno urządzenie z zegarem ustawionym w przyszłość przesunie watermark za daleko i pozostałe zdarzenia staną się „spóźnione”. Czasy z przyszłości trzeba więc odrzucać na wejściu.

Długość bufora to **kompromis**:
- **Krótszy bufor watermarka (np. `5 s`):** szybki wynik, ale większy odsetek spóźnionych zdarzeń.
- **Dłuższy bufor (np. `2 min`):** pełniejszy wynik bez korekt, ale każde okno zamyka się z 2-minutowym opóźnieniem.

**Watermark** to założenie, a nie gwarancja: silnik nie wie, czy coś jeszcze nie przyjdzie. **Korekta** wyniku ma sens tylko wtedy, gdy odbiorca umie ją przyjąć, np. nadpisać wiersz o tym samym kluczu okna. E-maila z alarmem nie cofniesz.

## 3. Realia *Exactly-Once Semantics* (EOS)

Hasło *„nasz broker ma exactly-once”* bywa mylące. W systemach rozproszonych sieć może zerwać się w dowolnym momencie, więc **nie da się zagwarantować, że wiadomość dotrze dokładnie raz**. Można natomiast sprawić, że jej **skutek wystąpi raz (*effectively-once*)**, jeśli cały przepływ odbywa się w jednym systemie.

- **Wewnątrz Kafki / Flinka (read → process → write do Kafki):** EOS działa dzięki transakcjom producenta (atomowy zapis wyniku do tematu wyjściowego oraz offsetu konsumenta w ramach jednej transakcji + *idempotent producer*).
- **Na styku ze światem zewnętrznym (wywołanie API, wysłanie e-maila, zapis do zewnętrznego PostgreSQL):** transakcja Kafki nie obejmuje zewnętrznego REST API. Tam nadal obowiązuje **`at-least-once` + idempotentny odbiorca** (klucz idempotencji / `INSERT ... ON CONFLICT DO NOTHING` / transakcyjny zapis offsetu obok danych w tej samej bazie SQL).

> **Pułapka (koszt EOS w Kafce):** włączenie transakcyjnego EOS wymusza na konsumentach tryb `isolation.level=read_committed` i zwiększa latencję (konsument widzi dane dopiero po zamknięciu transakcji). We Flinku transakcja zamyka się przy checkpoincie, więc przy checkpoincie co `60 s` wynik też pojawia się co `60 s`. Jeśli zapis docelowy jest idempotentny, EOS zwykle nie jest potrzebne.

## 4. Wzorce CDC (*Change Data Capture*) z PostgreSQL

**CDC** (*change data capture*) to odczytywanie zmian z bazy i przekazywanie ich dalej jako zdarzeń.

Często chcesz zasilać strumień Kafki/NATS lub magazyn analityczny (ClickHouse, wyszukiwarka) zmianami z głównej bazy **PostgreSQL** bez podwójnego zapisu z aplikacji (*dual write*), który przy awarii zostawia dane tylko w jednym miejscu. Stosuje się dwa wzorce oparte na **replikacji logicznej WAL** (`wal_level = logical`):

1. **Bezpośrednie CDC na tabelach domenowych (np. Debezium czytający slot replikacji PG):**
   - *Zaleta:* nie wymaga zmian w kodzie aplikacji (przydatne przy stopniowym wydzielaniu części starszego monolitu, *Strangler Fig*).
   - *Wada:* **wyciek wewnętrznego schematu bazy** jako publicznego kontraktu. Migracja kolumny może zepsuć konsumentów; brak semantyki biznesowej (wiesz, że zmieniła się kolumna `status`, nie wiesz *dlaczego*).
2. **Transactional Outbox + CDC (Log-based Outbox):**
   - Aplikacja w tej samej transakcji ACID zapisuje zmianę domenową oraz czysty, wersjonowany kontrakt zdarzenia w tabeli `outbox`.
   - Zamiast odpytywać `outbox` pętlą `SELECT ... FOR UPDATE SKIP LOCKED` co 200 ms, Debezium czyta `INSERT`-y do `outbox` z WAL. Opóźnienie jest małe, a tabela nie jest odpytywana. Wiersze z `outbox` trzeba nadal usuwać.

> **Pułapka (porzucony slot replikacji w PostgreSQL):** slot pamięta, dokąd doczytał konsument. Gdy konektor CDC przestanie działać na weekend, a jego **slot replikacji logicznej** zostanie w bazie, PostgreSQL **nie usunie segmentów WAL**, których konsument nie odebrał. W końcu **zapełnią dysk i baza przestanie przyjmować zapisy**. Ustaw **`max_slot_wal_keep_size`** i alert na opóźnienie slotu liczone przez `pg_wal_lsn_diff`. Limit ma cenę: po jego przekroczeniu slot staje się nieważny i konektor musi zacząć od nowej migawki danych.

### Szacunek na serwetce: rozmiar stanu okien w RocksDB

Silnik strumieniowy liczy `5-minutowe` okna dla `500 000` aktywnych kart płatniczych. Dla każdej karty w oknie trzymamy listę ostatnich transakcji o średnim rozmiarze `512 B`:
- Aktywny stan okien: $500\thinspace 000 \times 512\text{ B} \approx 256\text{ MB}$ (z narzutem RocksDB przyjmijmy do `1 GB`).
- Taki stan mieści się na jednej maszynie, a przyrostowy checkpoint zapisuje tylko zmiany. Okno `30 dni` jest `8 640` razy dłuższe. Gdyby trzymać w nim surowe zdarzenia zamiast liczników, stan urósłby do ok. `2 TB`.

## Ćwiczenia

W pierwszym zadaniu rozrysuj oś czasu zdarzeń i watermarka, w drugim zapytaj, kto będzie zależał od formatu danych.

1. **Dobór okna i watermarka:** budujesz system wykrywania awarii terminali płatniczych: jeśli terminal wysyła heartbeat co `30 s`, ale przez sieć GSM pakiety potrafią spóźnić się do `20 s`, jak ustawisz *event time*, okno i *watermark*, żeby wykryć ciszę terminala w rozsądnym czasie bez masowych fałszywych alarmów?
2. **CDC z tabeli domenowej vs Outbox + CDC:** przejmujesz 10-letni monolit w PostgreSQL, którego kodu nikt nie chce na razie dotykać, i musisz zasilać nową wyszukiwarkę OpenSearch zmianami w katalogu produktów. Który wariant CDC wybierzesz teraz, a jaki przy budowie zupełnie nowego mikroserwisu?

<details><summary>Rozwiązania referencyjne</summary>

1. Użyj *event time* nadanego przez terminal (z walidacją skrajnych rozjazdów zegara względem czasu serwera) oraz okna **sesyjnego** (z przerwą np. `90 s` = 3 brakujące heartbeaty) lub **przesuwnego** (`2 min` co `30 s`). Watermark ustaw jako `max_event_time - 25 s` (z lekkim zapasem ponad typowe `20 s` opóźnienia GSM). Zdarzenia spóźnione ponad `25 s` kieruj na *side output*, który odwołuje lub koryguje otwarty alert. Okno jednego terminala zamyka się dzięki zdarzeniom z pozostałych. Gdy zamilkną wszystkie naraz, np. po awarii operatora, watermark stanie i alert się nie pojawi. Na ten przypadek dodaj osobny alert oparty na zwykłym zegarze: „od minuty nie przyszło żadne zdarzenie”.
2. Dla **10-letniego monolitu**: bezpośrednie CDC (Debezium na tabeli produktów) + warstwa **Anti-Corruption Layer (ACL)** w lekkim konsumencie mapującym surowy wiersz tabeli na dokument OpenSearch — monolit zostaje bez zmian. Dla **nowego serwisu**: **Outbox + CDC (Log-based Outbox)**, aby publikować jawne, stabilne kontrakty zdarzeń domenowych niezależne od refaktoryzacji wewnętrznych tabel SQL.

   W obu wariantach na początku potrzebujesz pełnej migawki istniejących danych, a potem strumienia zmian. Konsument musi znosić powtórki, np. zapisując dokument pod identyfikatorem produktu i odrzucając starszą wersję.

</details>

## Ściągawka

| Pojęcie | Znaczenie praktyczne |
|---|---|
| ***Event time* vs *Processing time*** | Agreguj po *event time*, inaczej powtórne przetwarzanie (*replay*) zafałszuje wyniki |
| ***Watermark*** | Próg postępu czasu zdarzeń pozwalający zamknąć okno; równoważy latencję z kompletnością |
| ***Late-arriving data*** | Obsługuj jawnie: `allowedLateness` (korekta) + *side output* (audyt / backfill) |
| **EOS (*Exactly-Once*)** | Działa wewnątrz jednego systemu (Kafka/Flink); na zewnątrz `at-least-once` + idempotencja |
| **CDC z PostgreSQL** | Ustaw `max_slot_wal_keep_size`, żeby porzucony slot nie zapełnił dysku |

## Podsumowanie

1. Silniki przetwarzania strumieniowego (Flink, Kafka Streams) różnią się od zwykłych kolejek wbudowanym zarządzaniem partycjonowanym stanem, oknami czasu i spójnymi checkpointami.
2. Poprawna analityka strumieniowa opiera się na *event time*, *watermarkach* oraz jawnej polityce obsługi spóźnionych zdarzeń.
3. CDC oparte na WAL PostgreSQL eliminuje *dual write*, ale w nowych systemach warto łączyć je z tabelą `outbox`, żeby nie wystawiać wewnętrznego schematu bazy jako publicznego API.

<!-- nawigacja -->

---

**Poprzedni moduł:** [4. Sieć, transport i Edge: TCP, QUIC, DNS, CDN, Proxy](04-siec-transport-edge.md) · **Następny moduł:** [6. Architektura analityczna: OLAP, Parquet i Lakehouse](06-analityka-olap-lakehouse.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
