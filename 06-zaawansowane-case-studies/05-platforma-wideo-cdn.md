---
id: "5"
title: "Case Study: Platforma streamingu wideo i dystrybucji mediów"
difficulty: "advanced"
section: "06-zaawansowane-case-studies"
prerequisites:
  - "01-fundamenty/10-pliki-i-wsady.md"
  - "05-glebokie-systemy-rozproszone/04-siec-transport-edge.md"
---

# 5. Case Study: Platforma streamingu wideo i dystrybucji mediów

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [10. Praca z plikami, mediami i dużymi wsadami](../01-fundamenty/10-pliki-i-wsady.md), [4. Sieć, transport i Edge](../05-glebokie-systemy-rozproszone/04-siec-transport-edge.md)
- **Cele nauki:**
  1. Zaprojektować **asynchroniczny pipeline transkodowania (DAG)** dzielący wideo na krótkie segmenty przetwarzane równolegle w wielu rozdzielczościach i kodekach.
  2. Zrozumieć działanie **HLS / MPEG-DASH** oraz **ABR (*Adaptive Bitrate Streaming*)**, dzięki którym odtwarzacz zmienia jakość na niestabilnej sieci mobilnej.
  3. Zbudować **wielowarstwowy CDN (*Origin Shield*)**, policzyć koszty pasma (*egress*) oraz zabezpieczyć treści przez **Signed URLs / Signed Cookies i DRM**.

---

W platformie wideo (YouTube, Netflix, serwis z kursami) baza z tytułami filmów rzadko jest wąskim gardłem. Są nim **CPU/GPU przy transkodowaniu**, czyli przeliczaniu filmu na inne rozdzielczości i kodeki, oraz **ruch wyjściowy (*egress*)**, który przy tej skali sięga terabitów na sekundę i zwykle jest największą pozycją na rachunku.

**Bitrate** to ilość danych na sekundę filmu, **kodek** to sposób kompresji obrazu i dźwięku, a **segment** to kilkusekundowy kawałek nagrania zapisany jako osobny plik. **CDN** to sieć serwerów blisko widzów, a **origin** to źródło, z którego CDN pobiera pliki.

Pierwsza wersja takiej platformy bywa serwerem, który przyjmuje plik i oddaje go widzom. Przy pół milionie oglądających same karty sieciowe po `10 Gb/s` wymagałyby `200` maszyn do wypychania bajtów, widz na słabym łączu czekałby na każdą klatkę, a jeden długi film blokowałby przetwarzanie kolejnych.

Dlatego projekt rozdziela trzy drogi: przyjmowanie plików, ich przeliczanie i rozsyłanie. Szacunek pokaże, gdzie leżą pieniądze. Dalej jest równoległe transkodowanie na krótkich kawałkach, dopasowywanie jakości do łącza z cache'em na brzegu i ochrona płatnych treści bez przepuszczania wideo przez własne API.

## 1. Wymagania, NFR i szacunek skali

### Wymagania i NFR
- **Funkcje:** (1) wgrywanie surowych plików wideo do `10 GB` (wznawialny upload *multipart*), (2) automatyczne transkodowanie do wielu jakości (`360p`, `720p`, `1080p`, `4K`) i kodeków (`H.264`, `AV1`), generowanie miniaturek i napisów, (3) płynne odtwarzanie na słabym LTE i szybkim światłowodzie (ABR), (4) ochrona płatnych treści przed nieautoryzowanym udostępnianiem.
- **NFR:** `500 000` jednoczesnych widzów w szczycie; czas startu odtwarzania (*Time To First Frame*) **`< 1,5 s`**; wskaźnik ponownego buforowania (*rebuffer ratio*) **`< 0,5%`**; wideo dostępne do oglądania w `< 5 min` po zakończeniu uploadu.

### Szacunek na serwetce (*Back-of-the-Envelope*)
- **Pasmo wyjściowe (*Egress*):** `500 000` jednoczesnych widzów × średni bitrate `4 Mb/s` (mieszanka 720p/1080p) = **`2 000 000 Mb/s` = `2 Tbps` (`250 GB/s`)**.
  - Przez 1 godzinę szczytu to $250\text{ GB/s} \times 3600\text{ s} = \mathbf{900\text{ TB}}$ transferu.
  - Gdyby ten ruch szedł bezpośrednio z chmurowego S3 (`~$0,08/GB` za egress), **jedna godzina szczytu kosztowałaby ok. `\$72 000`**. Dlatego wielowarstwowy CDN z wysokim *Cache Hit Ratio* (`> 98%`) i tanim/zerowym egressem między obiektowym storage'em a CDN (np. Cloudflare R2 / peering / własny origin shield) decyduje o tym, czy platforma może na siebie zarobić. Stawki są przykładowe; sprawdź aktualny cennik.
- **Magazyn danych:** `2 000` nowych godzin wideo dziennie; warianty `H.264` `360p`, `720p` i `1080p` (`0,8 + 2,5 + 5 Mb/s`) zajmują razem `~3,7 GB` na godzinę filmu = `7,5 TB/dzień` ≈ **`2,7 PB/rok`**. Wariant `4K`, `AV1` i oryginały trzeba doliczyć osobno.

*Time To First Frame* to czas od kliknięcia do pierwszego obrazu, a *rebuffer ratio* to udział czasu, w którym widz patrzy na kręcące się kółko. ***Cache Hit Ratio*** to odsetek żądań obsłużonych z CDN bez sięgania do origin. Te trzy liczby mierz po stronie odtwarzacza, bo serwer nie widzi tego, co widzi widz.

Te liczby ustawiają priorytety. Skoro ruch wyjściowy kosztuje tak dużo, liczy się każdy punkt *Cache Hit Ratio*: przy `98%` do origin trafia `40 Gb/s` z `2 Tb/s`, a podniesienie go do `99%` zmniejsza ten ruch o połowę. Magazyn rośnie z kolei o petabajty rocznie, więc każdy dodatkowy wariant jakości mnoży stały koszt i wymaga uzasadnienia.

## 2. Asynchroniczny pipeline transkodowania (DAG) — jak to działa

Gdyby pojedynczy serwer transkodował 2-godzinny film `4K` liniowo od początku do końca, przetwarzanie mogłoby trwać godzinami, a awaria pod koniec oznaczałaby start od zera. Zamiast tego rozbijamy proces na **skierowany graf acykliczny (DAG)** pracujący na **krótkich segmentach** (np. po `4–6 sekund`, ciętych na granicach GOP, czyli grup klatek zaczynających się od klatki kluczowej, które da się zdekodować niezależnie):

1. **Resumable Multipart Upload:** przeglądarka wysyła plik bezpośrednio do surowego koszyka S3 przez **Presigned URLs** w kawałkach po `16 MB` — bajty wideo nie przechodzą przez backend API. Niedokończone uploady kasuj regułą *lifecycle*, bo części zajmują płatne miejsce.
2. **Split & Inspect:** po zakończeniu uploadu zdarzenie S3 uruchamia orkiestrator (np. Temporal / kolejka zadań), który analizuje plik (`ffprobe`) i dzieli strumień wideo na niezależne kawałki (*chunks*).
3. **Równoległy Fan-Out (Map):** `100` bezstanowych workerów (np. tanie instancje *Spot* z akceleracją sprzętową / FFmpeg) transkoduje jednocześnie różne segmenty i profile rozdzielczości (`360p`, `720p`, `1080p`, audio) oraz generuje miniaturki. Na jednego workera przypada wtedy `72 s` filmu w każdym z 3 profili. Jeśli koduje nieco szybciej niż w czasie rzeczywistym, 2-godzinny film jest gotowy w **2–3 minuty**, o ile workery nie są zajęte innym filmem. Utrata instancji *Spot* oznacza powtórzenie jednego segmentu, a nie całości.
4. **Packager (Reduce):** składa manifesty **HLS (`.m3u8`)** i **MPEG-DASH (`.mpd`)** oraz zapisuje niezmienne segmenty (`.m4s` / CMAF — jeden zestaw segmentów obsługuje jednocześnie HLS i DASH, więc nie trzeba przechowywać i cache'ować dwóch kopii). Przy szyfrowaniu DRM działa to tylko wtedy, gdy wszystkie obsługiwane urządzenia przyjmują ten sam schemat (`cbcs`).

**DAG** to graf kroków, w którym strzałki mówią, co musi się skończyć przed czym, i nie ma w nim pętli. **Map** i **Reduce** to nazwy dwóch faz: praca na niezależnych kawałkach, a potem złożenie wyników. **Spot** to tańsze maszyny, które dostawca może odebrać w każdej chwili, więc nadają się tylko do zadań, które wolno powtórzyć. Każdy krok powinien zapisywać wynik pod nazwą wyznaczoną z filmu, segmentu i profilu, żeby powtórzenie nadpisało ten sam plik.

```mermaid
flowchart LR
    CRE["Twórca"] -- "1. Multipart upload<br/>(Presigned URL)" --> RAW[("S3: Raw Bucket")]
    RAW -- "Event" --> ORCH["Orkiestrator DAG<br/>(Temporal / Kolejka)"]
    ORCH -- "2. Podział na segmenty GOP<br/>(4-6 s)" --> WORK["Pula Workerów FFmpeg<br/>[Spot / GPU, równolegle<br/>360p / 720p / 1080p]"]
    WORK -- "3. Segmenty CMAF (.m4s)<br/>+ manifesty .m3u8/.mpd" --> PUB[("S3 / R2: Media Origin")]
    PUB --> SHIELD["CDN Origin Shield<br/>(warstwa zbiorcza)"]
    SHIELD --> EDGE["CDN Edge PoP<br/>(Anycast, HTTP/3 QUIC)"]
    EDGE -- "4. ABR (HLS/DASH)<br/>+ Signed Cookies" --> VIEW["500 000 Widzów"]
```

Na diagramie **Edge PoP** (*point of presence*) to serwerownia CDN blisko widzów, a **Anycast** to ogłaszanie tego samego adresu IP z wielu miejsc, dzięki czemu sieć sama kieruje widza do jednego z bliższych.

## 3. HLS/DASH, *Adaptive Bitrate* (ABR) i wielowarstwowy CDN

### Jak to działa: Adaptive Bitrate (ABR)
Odtwarzacz w przeglądarce nie pobiera jednego pliku `.mp4`. Najpierw pobiera mały **manifest główny** (lista dostępnych jakości i ich przepływności), a następnie pobiera kolejne **4-sekundowe segmenty** przez zwykłe `HTTP GET`:
- Jeśli sieć widza w pociągu nagle zwalnia z `20 Mb/s` do `1,5 Mb/s`, odtwarzacz dla **kolejnego** 4-sekundowego segmentu prosi o wariant `360p` zamiast `1080p`. Obraz traci ostrość, ale **odtwarzanie się nie przerywa**, jeśli w buforze jest dość sekund, by dokończyć pobieranie poprzedniego segmentu.
- Ponieważ każdy segment `.m4s` jest **niezmiennym plikiem statycznym** pod stałym adresem URL, można ustawić na nim `Cache-Control: public, max-age=31536000, immutable` — CDN może więc trzymać go bez ponownego sprawdzania.

### Wielowarstwowy CDN (*Origin Shield*) i kontrola kosztów *egress*
- **Nierówna popularność:** zwykle niewielka część filmów generuje większość ruchu. Jak duża, sprawdzisz we własnych statystykach; od tego zależy *Cache Hit Ratio*. Popularne segmenty leżą w pamięci RAM/NVMe węzłów **Edge PoP** najbliżej widzów.
- **Origin Shield:** dla filmów ze „średniego ogona” (oglądanych rzadziej) wszystkie węzły Edge (np. 200) odpytują jedną pośrednią warstwę **Origin Shield**, co chroni origin S3 przed powielaniem tego samego transferu *egress* 200 razy.
- **Tani storage + peering:** przy dużych wolumenach unika się płacenia detalicznych stawek egressu chmury za każdy odczyt z originu — stosuje się storage bez opłat za egress (np. R2/Backblaze + peering) lub dedykowane węzły cache'ujące (jak Netflix Open Connect umieszczane bezpośrednio u operatorów ISP).

Długość segmentu `4 s` to kompromis. Dłuższe segmenty oznaczają mniej żądań i lepszą kompresję, ale odtwarzacz wolniej reaguje na pogorszenie łącza i później zaczyna odtwarzać. Krótsze reagują szybciej i mnożą liczbę plików. Przy `4 s` pół miliona widzów to ok. `125 000` żądań o segmenty na sekundę do CDN, z których przy `98%` trafień tylko ok. `2 500` dociera dalej.

ABR działa, ponieważ decyzję podejmuje odtwarzacz, który najlepiej zna swoje łącze i bufor, a serwer tylko wydaje pliki. Dzięki temu po stronie dystrybucji nie ma stanu sesji i całość da się cache'ować jak zwykłe pliki statyczne.

## 4. Ochrona treści: Signed URLs / Signed Cookies i DRM

Jak zabezpieczyć płatne wideo (np. kursy lub VOD) bez przepuszczania strumienia przez własny backend API?

Trzeba rozróżnić dwa zagrożenia. Pierwsze to przekazanie linku komuś, kto nie zapłacił. Drugie to zapisanie filmu przez osobę, która ma do niego prawo. Każde wymaga innego narzędzia, a mocniejsze kosztuje więcej, więc wybór zależy od tego, ile warta jest treść.

1. **Signed Cookies (wygodniejsze niż Signed URLs dla HLS/DASH):** pojedynczy film to `1 000+` segmentów `.m4s`. Podpisywanie osobnego *Signed URL* dla każdego segmentu wymagałoby przepisywania manifestu dla każdego użytkownika (psując cache manifestu). Zamiast tego po zalogowaniu backend wydaje krótkotrwałe **kryptograficznie podpisane ciasteczko CDN (*Signed Cookie*)** z zakresem ścieżki `/videos/course-42/*` i czasem wygaśnięcia np. `2 h`. Węzeł Edge sprawdza podpis bez pytania backendu. Ograniczenia: CDN musi działać w tej samej domenie co strona (np. `cdn.example.com`), bo część przeglądarek (np. Safari i Firefox) domyślnie blokuje lub izoluje ciasteczka stron trzecich. Odtwarzacz musi odnowić ciasteczko, gdy film z przerwą trwa dłużej niż `2 h`. Samo ciasteczko da się też przekazać innej osobie.
2. **DRM (Widevine / FairPlay / PlayReady) dla treści premium:** *Signed Cookie* chroni przed udostępnieniem samego linku, ale nie przed zapisaniem odszyfrowanego strumienia z przeglądarki. DRM szyfruje segmenty wideo (CENC/AES-128), a klucz przekazuje tylko do modułu **CDM** w przeglądarce lub telewizorze (na części urządzeń chronionego sprzętowo, na innych tylko programowo) przez osobny, uwierzytelniony **serwer licencji DRM** — za cenę wyższego kosztu licencji i bardziej złożonego odtwarzacza. Nagrania ekranu kamerą nie powstrzyma.

> **W produkcji (nie transkoduj w ciemno wszystkiego do 4K AV1):** kodowanie do `AV1` lub `4K` jest wielokrotnie droższe w CPU niż `H.264 720p`. Stosuj **transkodowanie warstwowe (*on-demand / tiered transcoding*)**: od razu po uploadzie twórz lekkie `H.264 480p/720p/1080p`, a drogie warianty `AV1` (tu zakładamy 30% mniej pasma *egress*) generuj dopiero dla filmów, które przekroczą próg popularności (np. `> 5 000` wyświetleń), przy których oszczędność na transferze przewyższa koszt CPU. Wariant `H.264` i tak musi zostać dla urządzeń bez dekodera AV1.

Próg popularności dla `AV1` też da się policzyć zamiast zgadywać. Godzina filmu przy `5 Mb/s` to ok. `2,25 GB`, więc `5 000` wyświetleń to ok. `11 TB` transferu, a 30% mniej pasma oszczędza ok. `3,4 TB`. Pomnóż to przez swoją stawkę za transfer i porównaj z kosztem godzin CPU lub GPU na kodowanie oraz miejsca na drugi zestaw plików.

## Ćwiczenia

W obu zadaniach policz, za co płacisz raz, a za co przy każdym obejrzeniu.

1. **Koszt *egress* a dobór kodeka:** bardzo popularny film ma `1 000 000` pełnych obejrzeń po `30 minut`. W `H.264 1080p` (`5 Mb/s`) waży `1,125 GB` na obejrzenie, a w `AV1 1080p` (`3,5 Mb/s`) waży `0,7875 GB`. Przy koszcie transferu CDN `\$0,01/GB` ile oszczędzisz na samym tym jednym filmie dzięki wygenerowaniu wariantu `AV1`?
2. **Długość segmentu (2 s vs 10 s):** jakie są konsekwencje skrócenia segmentów HLS/DASH z `10 s` do `2 s` dla: (a) szybkości adaptacji jakości ABR i startu filmu, (b) efektywności kompresji wideo i liczby żądań HTTP do CDN?

<details><summary>Rozwiązania referencyjne</summary>

1. Różnica rozmiaru na 1 obejrzenie: $1{,}125 - 0{,}7875 = 0{,}3375\text{ GB}$. Dla `1 000 000` obejrzeń to oszczędność **`337 500 GB` (`337,5 TB`)** transferu. Przy `\$0,01/GB` daje to **`\$3 375`** oszczędności na jednym filmie — jeśli wszyscy widzowie mają dekoder AV1. Transkodowanie 30 minut filmu płacisz raz i zwykle kosztuje ono o rzędy wielkości mniej. Dla filmu obejrzanego 10 razy oszczędność wyniosłaby ok. 3 centów, więc AV1 by się nie zwrócił.

   Rachunek pomija przechowywanie dodatkowego wariantu i to, że wiele obejrzeń nie dochodzi do końca. Próg popularności wyznacz z własnych danych o kosztach i przelicz go, gdy zmienią się stawki.

2. (a) **Zaleta `2 s`:** szybszy start odtwarzania (*Time To First Frame*) oraz szybsza reakcja ABR na nagły spadek zasięgu (odtwarzacz może przełączyć jakość już po 2 sekundach zamiast czekać 10 s), co liczy się też w transmisjach na żywo. (b) **Wada `2 s`:** częstsze klatki kluczowe (*keyframes* / IDR co 2 s zamiast 10 s) pogarszają kompresję (większy bitrate dla tej samej jakości; ile, zależy od materiału) oraz generują **5× więcej żądań HTTP** i mniejszych obiektów w cache'u CDN. Dla VOD często wybiera się `4–6 s`.

   **VOD** (*video on demand*) to filmy oglądane na żądanie, w odróżnieniu od transmisji na żywo. Przy transmisji krótsze segmenty zmniejszają też opóźnienie względem tego, co dzieje się na scenie, dlatego tam wybór wygląda inaczej.

</details>

## Ściągawka

| Etap platformy wideo | Rozwiązanie |
|---|---|
| Upload dużych plików | Bezpośredni *Multipart Upload* do S3 przez *Presigned URLs* (omija API) |
| Transkodowanie | Asynchroniczny **DAG** na segmentach GOP (`4–6 s`), równoległe workery *Spot*, kontener **CMAF** (wspólny dla HLS i DASH) |
| Odtwarzanie | **HLS / MPEG-DASH** z **ABR** (niezmienne segmenty `.m4s` z `max-age=31536000, immutable`) |
| Dystrybucja i koszty | Wielowarstwowy **CDN + Origin Shield**, *tiered transcoding* (`AV1` tylko dla popularnych treści) |
| Ochrona dostępu | **Signed Cookies** na CDN (dla płatnego VOD) + **DRM** (Widevine/FairPlay) dla treści premium |

## Podsumowanie

1. Projektując platformę wideo, oddziel lekką warstwę metadanych (PostgreSQL/API) od przesyłania i przetwarzania samego wideo (S3 → równoległy DAG transkodowania → wielowarstwowy CDN).
2. Wspólny format segmentów CMAF dla HLS/DASH oraz długie cache'owanie niezmiennych segmentów w CDN + *Origin Shield* ograniczają ilość danych pobieranych z originu, a więc i koszt *egressu*.
3. Drogie warianty (`AV1`, `4K`) twórz dopiero dla filmów, których popularność zwróci koszt kodowania, a poziom ochrony (Signed Cookies czy DRM) dobierz do wartości treści.

<!-- nawigacja -->

---

**Poprzedni moduł:** [4. Case Study: Rozproszony magazyn klucz-wartość (KV Store)](04-rozproszony-kv-store.md) · **Następny moduł:** [6. Case Study: Wyszukiwanie „w pobliżu” (geohash, quadtree, PostGIS)](06-wyszukiwanie-w-poblizu.md) · [Spis treści](../README.md#część-6-zaawansowane-case-studies)
