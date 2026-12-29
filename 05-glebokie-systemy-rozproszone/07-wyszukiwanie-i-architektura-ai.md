---
id: "7"
title: "Silniki wyszukiwania i architektura systemów AI/LLM"
difficulty: "advanced"
section: "05-glebokie-systemy-rozproszone"
prerequisites:
  - "05-glebokie-systemy-rozproszone/03-storage-engines-btree-lsm.md"
  - "01-fundamenty/07-cache-w-architekturze.md"
---

# 7. Silniki wyszukiwania i architektura systemów AI/LLM

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [3. Silniki składowania: B-Tree vs LSM-Tree](03-storage-engines-btree-lsm.md), [7. Cache'owanie w architekturze](../01-fundamenty/07-cache-w-architekturze.md)
- **Cele nauki:**
  1. Zrozumieć mechanikę wyszukiwania pełnotekstowego: **indeks odwrócony**, tokenizacja/lematyzacja, **BM25** oraz kiedy wystarczy PostgreSQL, a kiedy potrzebujesz Elasticsearch/OpenSearch/Meilisearch.
  2. Zaprojektować produkcyjną architekturę **AI/LLM (pipeline RAG)** łączącą wyszukiwanie hybrydowe (BM25 + wektory HNSW + *reranking*) z uprawnieniami (ACL).
  3. Poznać zagadnienia operacyjne systemów LLM: ***semantic caching***, kolejkowanie i **budżet latencji/tokenów**, ***guardrails*** oraz **ciągłą ewaluację** jakości odpowiedzi.

---

Wyszukiwanie działa na dwa sposoby. **Leksykalne** dopasowuje słowa: ktoś wpisuje kod produktu `K-402` albo nazwę ulicy. **Semantyczne** dopasowuje znaczenie: ktoś pyta zwykłym zdaniem o zasady zwrotu towaru. Na drugim opierają się systemy, w których odpowiedź układa model językowy (**LLM / RAG**). Oba sposoby różnią się latencją, kosztem i rodzajem błędów.

Kilka skrótów na start. **LLM** (*large language model*) to model, który generuje tekst. **Token** to kawałek tekstu, w którym model liczy wejście i wyjście, zwykle krótszy niż słowo. **Embedding** to lista liczb opisująca znaczenie tekstu: im bliżej siebie dwie listy, tym podobniejsze teksty. **ACL** (*access control list*) to informacja, kto ma dostęp do czego.

Błędy obu są też innej natury. Wyszukiwarka leksykalna zwraca pustą listę, co od razu widać. Semantyczna zawsze coś zwróci, a model ułoży z tego płynną odpowiedź, która może być nieprawdziwa albo oparta na dokumencie, którego pytający nie powinien widzieć. Moduł pokazuje indeks odwrócony, potem RAG krok po kroku z uprawnieniami, budżet czasu i tokenów oraz sposób mierzenia, czy zmiana pomogła.

## 1. Klasyczne wyszukiwanie pełnotekstowe — jak to działa

Zwykły indeks B-Tree potrafi znaleźć prefiks (`LIKE 'warsz%'`), ale nie pomoże przy szukaniu słowa w środku dokumentu, odmiany polskiej (*„biletów”* vs *„bilet”*) i sortowania według trafności. Do tego służy **indeks odwrócony (*Inverted Index*)**.

### Jak to działa: analiza tekstu, indeks odwrócony i BM25

1. **Tokenizacja i normalizacja (*Analyzer*):** tekst `"Kupno biletów ulgowych w Warszawie"` przechodzi przez rozbicie na tokeny, małe litery, usunięcie *stop-words* (`"w"`) i lematyzację/stemming → `["kupno", "bilet", "ulgowy", "warszawa"]`.
2. **Indeks odwrócony:** dla każdego termu trzyma posortowaną listę ID dokumentów (*postings list*), w których ten term wystąpił (z pozycją i częstością). Wyszukiwanie dwóch słów to szybkie przecięcie dwóch posortowanych list.
3. **Ranking BM25:** ocenia trafność dokumentu na podstawie częstości termu w dokumencie (z nasyceniem — 100 powtórzeń słowa nie daje 100× wyższego wyniku), odwrotnej częstości w całym korpusie (IDF — rzadkie słowo jest cenniejsze niż częste) oraz długości dokumentu.

**Term** to słowo po tej obróbce, a indeks odwrócony działa jak skorowidz na końcu książki: od słowa do miejsc, w których występuje. Zapytanie musi przejść przez ten sam analizator co dokumenty, inaczej `biletów` nie trafi w `bilet`. Zmiana analizatora oznacza przebudowę indeksu. **Fasety** z tabeli to liczniki przy filtrach w sklepie („czerwone (12)”).

### Kiedy wystarczy PostgreSQL, a kiedy osobny silnik wyszukiwania?

| Kryterium | PostgreSQL (`tsvector` + `pg_trgm` + `pgvector`) | Elasticsearch / OpenSearch / Meilisearch |
|---|---|---|
| Skala dokumentów | Do kilku–kilkunastu milionów wierszy | Dziesiątki milionów – miliardy dokumentów (sharding) |
| Spójność | **Od razu**, w tej samej transakcji (ACID) | Ostateczna (*near real-time*, ok. `1 s` przez CDC/kolejkę) |
| Ranking i fasety | Podstawowe (`ts_rank`), wolniejsze agregacje fasetowe na dużej skali | Zaawansowane BM25, synonimy, tolerancja literówek, szybkie fasety (*aggregations*) |
| Koszt operacyjny | **Bez nowej infrastruktury** | Osobny klaster, zużycie RAM, reindeksacja przy zmianie analizatora |

> **W produkcji:** zanim postawisz klaster OpenSearch, sprawdź, czy nie wystarczy PostgreSQL z `GIN(tsvector)` + `pg_trgm` (a dla wektorów rozszerzenie **`pgvector`** z indeksem HNSW). PostgreSQL nie ma jednak wbudowanej konfiguracji dla polskiego: odmianę słów rozpozna dopiero po doinstalowaniu słownika (np. Hunspell). Osobny silnik wyszukiwania opłaca się dopiero wtedy, gdy potrzebujesz złożonych faset, wielojęzycznego rankingu BM25 na dużą skalę albo oddzielenia ciężkich zapytań wyszukiwawczych od OLTP.

## 2. Architektura produkcyjnych systemów AI/LLM i pipeline RAG

Duże modele językowe (LLM) nie znają prywatnych danych twojej firmy i potrafią podawać zmyślone informacje (*hallucinations*). Wzorzec **RAG (*Retrieval-Augmented Generation*)** ogranicza oba problemy: najpierw wyszukuje pasujące fragmenty dokumentów, a potem dołącza je do pytania i każe modelowi odpowiadać na ich podstawie. Model nadal może je źle zinterpretować, dlatego odpowiedź powinna wskazywać źródła.

RAG sprawdza się tam, gdzie wiedza się zmienia i trzeba pokazać źródło. Nie jest potrzebny, gdy cały materiał mieści się w jednym prompcie, a zadanie typu „policz sumę faktur” lepiej rozwiązać zapytaniem SQL niż wyszukiwaniem fragmentów.

### Jak to działa: wyszukiwanie hybrydowe i ścieżka zapytania RAG

Samo wyszukiwanie wektorowe zamienia tekst na wektory liczb (*embeddings*) i szuka najbliższych, zwykle przez przybliżony indeks grafowy **HNSW**. Dobrze łączy teksty o podobnym znaczeniu (*„jak złożyć reklamację?”* ↔ *„procedura zwrotu”*), ale **zawodzi na dokładnych identyfikatorach** (kod błędu `ERR_4092`, numer faktury, nazwa własna). Dlatego często łączy się oba sposoby (**wyszukiwanie hybrydowe**):

```mermaid
flowchart LR
    Q["Zapytanie użytkownika<br/>+ kontekst ACL"] --> SC{"Semantic Cache<br/>(Redis / wektory)"}
    SC -- "Trafienie (cosine > 0.95)" --> OUT["Odpowiedź (50 ms, 0 tokenów)"]
    SC -- "Pudło" --> PAR["Równoległy Retrieval<br/>(z filtrem uprawnień ACL!)"]
    PAR --> BM["BM25 (leksykalne)<br/>Top 50"]
    PAR --> VEC["HNSW (wektorowe)<br/>Top 50"]
    BM --> RRF["Fuzja (RRF) +<br/>Cross-Encoder Reranker<br/>-> Top 5 fragmentów"]
    VEC --> RRF
    RRF --> GR1["Input Guardrails<br/>(PII / prompt injection)"]
    GR1 --> LLM["LLM (streaming SSE)<br/>z budżetem tokenów"]
    LLM --> GR2["Output Guardrails<br/>(cytowania / format)"]
    GR2 --> OUT
```

1. **Chunking (indeksowanie offline):** dokumenty dzielisz na spójne fragmenty (np. `300–600 tokenów` z `10–15%` nakładką, respektując nagłówki i tabele) i zapisujesz metadane uprawnień (`tenant_id`, `allowed_roles`).
2. **Retrieval z filtrowaniem ACL (*pre-filtering*):** filtruj po uprawnieniach użytkownika *przed* wyszukiwaniem lub *w jego trakcie*, a nie po wygenerowaniu odpowiedzi. Model nie może ujawnić tego, czego nie dostał. Przy HNSW sprawdź, jak silnik łączy filtr z indeksem: jeśli filtruje dopiero wynik, użytkownik z wąskimi uprawnieniami może dostać za mało fragmentów.
3. **Fuzja (RRF — *Reciprocal Rank Fusion*) + Reranker:** łączysz listy z BM25 i HNSW, a następnie mniejszy model *Cross-Encoder* ocenia pary `(pytanie, fragment)` i wybiera `5` najlepszych akapitów do promptu.

**HNSW** (*Hierarchical Navigable Small World*) to graf, po którym schodzi się od dalekich skoków do coraz bliższych sąsiadów. Jest szybki, bo nie porównuje pytania ze wszystkimi wektorami, i dlatego czasem pomija najlepszy wynik. **RRF** łączy listy, patrząc tylko na pozycje, więc nie trzeba sprowadzać ocen BM25 i podobieństwa wektorów do wspólnej skali.

> **Pułapka (wyciek uprawnień przez *Semantic Cache* i indeks wektorowy):** jeśli dwa działy firmy pytają o *„jakie są premie w tym kwartale?”*, a *Semantic Cache* nie zawiera w kluczu **`tenant_id` i zbioru ról użytkownika**, ktoś z niższymi uprawnieniami może dostać z cache'u poufną odpowiedź wygenerowaną przed chwilą dla dyrekcji finansowej. Osobnym ryzykiem jest próg podobieństwa: pytania *„jak włączyć…”* i *„jak wyłączyć…”* mają bardzo bliskie wektory, a potrzebują różnych odpowiedzi. Wartość `0.95` z diagramu to tylko przykład; dobierz ją na własnych pytaniach.

## 3. Budżet latencji, tokenów, kolejkowanie i *guardrails*

Wywołanie LLM różni się od zapytania SQL czy REST:
- **Latencja mierzona w sekundach, nie milisekundach:** zamiast jednej metryki p99 monitorujesz **TTFT (*Time To First Token*, cel `< 800 ms`)** oraz **TPOT (*Time Per Output Token*, np. `20–40 ms/token`)**. Bez **streamingu (SSE)** użytkownik czeka na całą odpowiedź, czyli kilka–kilkanaście sekund.
- **Koszt i limity wyrażone w tokenach na minutę (TPM) i żądaniach na minutę (RPM):** limit liczby zapytań HTTP nie wystarcza — jedno zapytanie z 50-stronicowym PDF-em zużywa `30 000` tokenów, a inne `200`. Limituj i kolejkuj ruch według **szacowanego kosztu tokenów** (z oddzielnymi kolejkami dla ruchu interaktywnego i zadań w tle).
- **Routing modeli (*Model Routing*):** nie kieruj prostych zadań (klasyfikacja intencji, ekstrakcja JSON) do największego modelu — mniejszy jest zwykle wielokrotnie tańszy i szybszy, a przy takich zadaniach często wystarcza. Potwierdź to ewaluacją z sekcji 4.

### Szacunek na serwetce: koszt i rozmiar indeksu wektorowego oraz tokenów LLM

1. **Pamięć RAM dla indeksu wektorowego HNSW:** masz `10 000 000` fragmentów dokumentów, każdy osadzony w wektorze `1536` wymiarów (`float32` = `4 B` na wymiar):
   - Surowe wektory: $10^7 \times 1536 \times 4\text{ B} \approx 61{,}4\text{ GB}$.
   - Z zapasem na graf HNSW, metadane i nowe dane (przyjmijmy `1,5×`): ok. **`92 GB RAM`**.
   - Kwantyzacja wektorów do `int8` zmniejsza zużycie pamięci **4×** (do `~23 GB RAM`) kosztem dokładności, którą częściowo odzyskuje *reranker* lub ponowne przeliczenie na pełnych wektorach. Kwantyzacja binarna oszczędza więcej, ale traci więcej jakości.
2. **Koszt miesięczny API LLM:** `100 000` zapytań dziennie (`3 mln` miesięcznie), średnio `2 500` tokenów wejściowych (prompt + 5 fragmentów RAG) i `400` tokenów wyjściowych:
   - Wejście: $3 \times 10^6 \times 2500 = 7{,}5\text{ mld}$ tokenów/mies.
   - Wyjście: $3 \times 10^6 \times 400 = 1{,}2\text{ mld}$ tokenów/mies.
   - **Prompt Caching** (dla stałego promptu systemowego) obniża koszt tylko części tokenów wejściowych, a **Semantic Caching** (dla powtarzalnych pytań FAQ) oszczędza całe wywołania. Rachunek nie spadnie więc o tyle samo co liczba tokenów. Kwotę policz osobno dla wejścia i wyjścia z aktualnego cennika dostawcy; tokeny wyjściowe są zwykle droższe, więc te `1,2 mld` może kosztować porównywalnie z wejściem.

## 4. *Guardrails* i ciągła ewaluacja (Evals)

Zwykły test jednostkowy daje przy tym samym kodzie ten sam wynik. Odpowiedź LLM zmienia się między wywołaniami, a poprawka promptu, która naprawia 3 przypadki, może niezauważenie zepsuć 20 innych.

- **Guardrails (bariery ochronne):**
  - *Wejściowe:* wykrywanie i maskowanie danych wrażliwych (PESEL, numery kart — PII) przed wysłaniem do zewnętrznego modelu oraz filtrowanie prób *prompt injection*, czyli poleceń podrzuconych modelowi w treści. Mogą się kryć także w wyszukanych dokumentach i żaden filtr nie wykryje wszystkich, dlatego model nie powinien mieć uprawnień większych niż osoba, która pyta.
  - *Wyjściowe:* wymuszanie ustrukturyzowanego schematu (JSON Schema), weryfikacja czy cytowane ID dokumentów faktycznie były w kontekście RAG oraz polityka *„nie wiem”*, gdy żaden fragment nie przekracza progu trafności.
- **Ewaluacja (Evals) w CI/CD:** zbuduj zbiór testowy (`100–500` par pytanie + oczekiwane dokumenty źródłowe + kryteria odpowiedzi) i mierz osobno dwie warstwy:
  1. **Jakość wyszukiwania (*Retrieval*):** `Recall@5`, `MRR` (czy właściwy fragment w ogóle trafił do promptu?).
  2. **Jakość generacji (*Generation*):** wierność źródłom (*faithfulness* — brak halucynacji) i trafność odpowiedzi (*relevance*), oceniane przez inny model (*LLM-as-a-Judge*). Taka ocena też bywa błędna, więc regularnie porównuj ją z oceną człowieka.

Pierwszy zbiór testowy może mieć kilkadziesiąt pytań zebranych od przyszłych użytkowników, byle z prawdziwych sytuacji. Dopisuj do niego każdy zgłoszony błąd. Gdy wynik spada, rozdzielone metryki mówią, gdzie szukać: brak właściwego fragmentu to problem wyszukiwania, a zła odpowiedź przy właściwym fragmencie to problem promptu lub modelu.

## Ćwiczenia

W obu zadaniach ustal najpierw, który etap zawodzi, a dopiero potem co w nim zmienić.

1. **Diagnoza słabego RAG-a:** użytkownicy zgłaszają, że asystent AI w intranecie nie potrafi odpowiedzieć na pytania zawierające dokładne numery procedur (np. *„Co mówi procedura ISO-27001-A12?”*), mimo że dokument istnieje w bazie wektorowej. Co jest najprawdopodobniejszą przyczyną i jak to naprawisz?
2. **Budżet latencji:** twój endpoint RAG ma SLO `TTFT p95 < 1,5 s`. Obecnie: embedding pytania `120 ms`, wyszukiwanie wektorowe `80 ms`, reranker `250 ms`, wywołanie LLM do pierwszego tokena `900 ms`, a synchroniczny `guardrail` oparty na drugim wywołaniu LLM przed odpowiedzią dokłada `700 ms`. Razem `2 050 ms`. Jak skrócić TTFT poniżej `1,5 s` bez rezygnacji z bezpieczeństwa?

<details><summary>Rozwiązania referencyjne</summary>

1. Samo wyszukiwanie wektorowe słabo koduje rzadkie, alfanumeryczne identyfikatory takie jak `ISO-27001-A12` (nie mają znaczenia semantycznego poza dosłownym dopasowaniem). Rozwiązanie: wdrożyć **wyszukiwanie hybrydowe** — równoległy odczyt **BM25** (który znajdzie dokładny ciąg `ISO-27001-A12`, o ile analizator nie podzieli go na części) oraz wyszukiwania wektorowego, połączone przez RRF i *reranker*.

   Zanim coś zmienisz, sprawdź w logach, które fragmenty trafiły do promptu. Jeśli właściwy tam był, a odpowiedź i tak jest zła, wyszukiwanie hybrydowe nic nie da. Gdy zapytanie zawiera sam numer procedury, prosty filtr po metadanych bywa jeszcze pewniejszy.

2. (1) Zastąp guardrail oparty na LLM lokalnym, małym klasyfikatorem i wyrażeniami regularnymi dla PII. Jeśli zajmie to np. `15 ms` zamiast `700 ms`, razem wychodzi ok. `1 365 ms`. Samo uruchomienie obecnego guardraila równolegle z wyszukiwaniem nie wystarczy: `max(450, 700) + 900 = 1 600 ms`. (2) Użyj szybszego modelu dla prostych pytań (*Model Routing*), bo `900 ms` do pierwszego tokena to największy składnik. (3) Dla najczęstszych pytań dodaj *Semantic Cache* z kluczem uwzględniającym ACL. Składowe mają własne `p95`, których nie wolno po prostu dodawać, więc wynik sprawdź pomiarem całości.

   Guardrail wyjściowy nie może sprawdzić całej odpowiedzi przed pierwszym tokenem, jeśli ją strumieniujesz. Kontroluj wtedy porcjami i przerywaj strumień albo dla ryzykownych zastosowań zrezygnuj ze strumieniowania i pokaż postęp.

</details>

## Ściągawka

| Element architektury | Zalecenie |
|---|---|
| **Wyszukiwanie** | Hybrydowe: **BM25 + HNSW (wektory) + RRF + Reranker** |
| **Uprawnienia (ACL)** | *Pre-filtering* w indeksie i w kluczu *Semantic Cache* |
| **Latencja LLM** | Mierz **TTFT** i **TPOT**, włącz streaming (SSE), używaj *Model Routing* |
| **Skala wektorów** | Licz RAM dla HNSW; stosuj kwantyzację (`int8`) przy milionach dokumentów |
| **Jakość (Evals)** | Mierz osobno *Retrieval* (`Recall@k`) i *Generation* (*faithfulness*) w CI |

## Podsumowanie

1. Indeks odwrócony z BM25 i wyszukiwanie wektorowe HNSW rozwiązują różne klasy problemów — dlatego łączy się je w wyszukiwanie hybrydowe z etapem *rerankingu*.
2. Systemy AI/LLM wymagają innego zarządzania zasobami: limitowania po tokenach (TPM), strumieniowania (TTFT), wielowarstwowego cache'owania (z poszanowaniem ACL) i routingu między tanimi a dużymi modelami.
3. Bez automatycznej ewaluacji rozdzielonej na *retrieval* i *generation* każda zmiana promptu lub strategii *chunkingu* jest zgadywaniem.

<!-- nawigacja -->

---

**Poprzedni moduł:** [6. Architektura analityczna: OLAP, Parquet i Lakehouse](06-analityka-olap-lakehouse.md) · **Następny moduł:** [8. Skala globalna: Multi-Region i *Cell-Based Architecture*](08-multi-region-cell-architecture.md) · [Spis treści](../README.md#część-5-głębokie-systemy-rozproszone-sieć-i-skala-globalna)
