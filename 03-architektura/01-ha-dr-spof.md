---
id: "1"
title: "Projektowanie na awarie, HA i Disaster Recovery"
difficulty: "intermediate"
section: "03-architektura"
prerequisites:
  - "02-dane/11-zegar-koordynacja.md"
---

# 1. Projektowanie na awarie, HA i Disaster Recovery

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** części 1 i 2 tego tutorialu
- **Cele nauki:**
  1. Znajdować **pojedyncze punkty awarii (SPOF — Single Point of Failure)** w całej ścieżce od DNS po backupy.
  2. Dobierać strategię wdrożeń bez przestoju (*Rolling Update*, *Blue-Green*, *Canary*) i rozdzielać **wdrożenie binarki (*Deployment*)** od **włączenia funkcji biznesowej (*Release*)** przez *Feature Flags*.
  3. Odróżniać **High Availability (HA)** od **Disaster Recovery (DR)** i testować je poprzez kontrolowane *Game Days*.

---

Werner Vogels (CTO Amazona) ujął to tak: **„Everything fails, all the time”** (*wszystko się psuje, cały czas*). Dyski SSD padają bez ostrzeżenia, certyfikaty TLS wygasają, operator koparki przecina kabel światłowodowy, a programista wgrywa wadliwą konfigurację w piątek o 15:30. Nie da się temu zapobiec, ale można zaprojektować system tak, by jedna usterka nie zatrzymała całości.

Podstawowym narzędziem jest **redundancja**, czyli zapas: drugi serwer, druga kopia danych, drugie łącze. Sam zapas nie wystarcza, jeśli nic nie wykryje awarii i nie przełączy na niego ruchu. To przełączenie nazywa się ***failover***. Każdy zapas kosztuje i komplikuje system, więc pytanie nie brzmi „czy wszystko zdublować”, tylko „jaki przestój tego elementu firma wytrzyma”.

Częsty przebieg wygląda tak: zespół uruchamia trzy repliki API i uznaje system za odporny. Pierwsza poważna awaria pokazuje, że wszystkie trzy korzystały z jednej bazy, jednego certyfikatu i jednego skryptu wdrożeniowego, a kopii zapasowej nikt nigdy nie próbował odtworzyć. Moduł idzie więc trzema tropami: gdzie kryją się pojedyncze punkty awarii, jak wdrażać zmiany, które same są częstą przyczyną kłopotów, oraz czym różni się przetrwanie usterki od odbudowy po katastrofie.

## 1. Polowanie na ukryte SPOF (*Single Points of Failure*)

Prześledź na diagramie drogę żądania i przy każdym elemencie zapytaj: *„Co się stanie, jeśli ta jedna maszyna lub usługa zgaśnie?”*.

SPOF-y, które łatwo przeoczyć, nawet gdy są już 3 repliki API:
1. **Pojedynczy Load Balancer / Reverse Proxy** przed trzema replikami API (rozwiązanie: para aktywna/pasywna z pływającym adresem VIP `keepalived` on-prem albo zarządzany LB multi-AZ).
2. **Wszystkie węzły w tej samej szafie serwerowej / tej samej strefie zasilania (AZ):** para serwerów podpięta do jednego zasilacza UPS lub jednego switcha to nadal jeden SPOF.
3. **Pojedyncza instancja bazy danych bez przetestowanego failoveru na *Standby***.
4. **Wygasający certyfikat lub zewnętrzny dostawca DNS / OIDC** na gorącej ścieżce każdego żądania.
5. **Backup leżący na tym samym koncie / w tej samej serwerowni co produkcja:** atak ransomware lub pożar serwerowni niszczy jednocześnie bazę główną i jej kopię zapasową.

Kilka nazw z listy: **load balancer** rozdziela żądania między repliki, a **reverse proxy** przyjmuje je od klientów i przekazuje dalej (często to jeden program). **AZ** (*availability zone*) to ośrodek lub jego część z osobnym zasilaniem i siecią. **VIP** to adres IP, który w razie awarii przejmuje druga maszyna. **OIDC** to standard logowania przez zewnętrznego dostawcę tożsamości.

Żeby zapas zadziałał, ktoś musi zauważyć awarię. Zwykle robi to ***health check***: load balancer albo narzędzie nadzorujące bazę co kilka sekund odpytuje instancję i po kilku nieudanych próbach uznaje ją za martwą. Próg to wymiana: zbyt czuły przełączy ruch przy chwilowym zacięciu, zbyt pobłażliwy wydłuży przestój. W bazie pomyłka jest groźna, bo stary *Primary*, który stracił tylko łączność z nadzorcą, może nadal przyjmować zapisy. Dwa węzły zapisujące niezależnie to ***split-brain***, po którym danych nie da się automatycznie scalić. Dlatego o przełączeniu decyduje większość uczestników (**kworum**, zwykle z trzech lub pięciu), a starego lidera trzeba odciąć, zanim nowy zacznie pisać (***fencing***). Mechanizm opisuje moduł o [konsensusie i kworum](../05-glebokie-systemy-rozproszone/01-konsensus-raft-kworum.md).

Jest też SPOF, którego nie widać na diagramie maszyn: wspólna zmiana. Trzy repliki z tym samym błędem w konfiguracji padną jednocześnie. Przed tym chroni dopiero stopniowe wdrażanie z następnej sekcji.

## 2. Bezpieczne wdrożenia: *Deployment ≠ Release*

Autorzy książki *Site Reliability Engineering* podają, że w Google **ok. 70% awarii powodowały zmiany w działającym systemie**: nowy kod albo nowa konfiguracja. Dlatego warto rozdzielić dwie rzeczy. *Deployment* to umieszczenie nowej wersji na serwerach, a *release* to udostępnienie jej funkcji użytkownikom.

```mermaid
flowchart LR
    DEPLOY["1. Deployment (techniczny):<br/>Rolling / Blue-Green / Canary<br/>nowej binarki Go na serwery"] --> FLAG["2. Release (biznesowy):<br/>Feature Flag włącza nowy algorytm<br/>dla 1% -> 10% -> 100% użytkowników"]
    FLAG -- "Skok błędów SLI!" --> KILL["Kill Switch: wyłączenie flagi<br/>w 2 sekundy bez redeployu!"]
```

Porównanie trzech strategii wdrażania kontenerów:
- **Rolling Update:** podmienia instancje stopniowo (np. po 1 z 4, czekając, aż `/readyz` odpowie poprawnie). Najtańszy zasobowo, wymaga kompatybilności schematu bazy danych z obiema wersjami naraz (*Expand & Contract*).
- **Blue-Green:** stawiasz kompletne nowe środowisko *Green* obok działającego *Blue*, weryfikujesz je testami dymnymi i przełączasz cały ruch na Load Balancerze (a w razie kłopotów z powrotem). Na czas wdrożenia potrzebujesz dwa razy więcej zasobów, a baza zwykle i tak jest wspólna.
- **Canary Deployment:** kierujesz na nową wersję najpierw **1–5% ruchu** (np. jedno mniejsze miasto lub wewnętrznych pracowników), automatycznie porównujesz procent błędów `5xx` i latencję `p99` z wersją stabilną i dopiero wtedy rozszerzasz wdrożenie. Czas obserwacji zależy od ruchu: przy 1% z `10 RPS` przez 15 minut zbierzesz ok. 90 żądań, a to za mało, żeby zobaczyć wzrost błędów o ułamek procenta.

`/readyz` to adres, pod którym instancja odpowiada, czy jest gotowa przyjmować ruch. **Test dymny** to krótkie sprawdzenie najważniejszych ścieżek, a **`p99`** to czas, w którym mieści się 99% żądań. **SLI** na diagramie (*service level indicator*) to mierzony wskaźnik jakości, np. odsetek udanych zakupów. Na start zwykle wystarcza *Rolling Update*. *Blue-Green* wybierz, gdy potrzebujesz natychmiastowego powrotu, a *Canary*, gdy masz dość ruchu i automatyczne porównanie metryk.

***Expand & Contract*** to zmiana schematu bazy w etapach. Najpierw dodajesz nową kolumnę lub tabelę, potem wdrażasz kod, który radzi sobie ze starą i nową postacią, przenosisz dane, a starą strukturę usuwasz dopiero wtedy, gdy żadna działająca wersja jej nie używa. Jest to potrzebne, bo przy każdej z trzech strategii stara i nowa wersja przez pewien czas korzystają z jednej bazy.

**Feature Flag** to warunek w kodzie sterowany z zewnątrz. Nową integrację można dzięki niej wyłączyć w kilka sekund, bez ponownego wdrożenia (*kill switch*). Ma to swój koszt: każda flaga to druga ścieżka, którą trzeba testować. Ustal więc od razu, kto i kiedy ją usunie. Zdecyduj też, jaką wartość przyjmie aplikacja, gdy serwis flag nie odpowiada.

## 3. High Availability (HA) vs Disaster Recovery (DR) i *Game Days*

Te dwa pojęcia odpowiadają na różne awarie:
- **High Availability (HA):** przetrwanie awarii **pojedynczego komponentu** (jednego dysku, jednego kontenera, jednego węzła DB) automatycznie, w sekundy lub minuty (ten sam region / klaster). Replika nie zastępuje kopii zapasowej: przypadkowy `DROP TABLE` trafi na nią od razu.
- **Disaster Recovery (DR):** przetrwanie **katastrofy całego ośrodka lub zniszczenia danych** (pożar serwerowni, przypadkowy `DROP TABLE`, ransomware) w ramach uzgodnionego budżetu **`RPO`** i **`RTO`** (kopie *off-site* w innej lokalizacji geograficznej i na odizolowanych poświadczeniach *immutable backups*).

**`RPO`** (*recovery point objective*) mówi, ile ostatnich danych wolno stracić, a **`RTO`** (*recovery time objective*), jak szybko usługa ma wrócić. Przy kopii wykonywanej raz na dobę możesz stracić do 24 godzin zapisów. Jeśli to za dużo, trzeba na bieżąco archiwizować dziennik zmian bazy (w PostgreSQL: WAL), co pozwala też odtworzyć stan sprzed błędnego polecenia. Obie liczby ustala biznes, a architektura pokazuje ich koszt. ***Immutable backup*** to kopia, której przez ustalony czas nie da się zmienić ani usunąć, nawet z uprawnieniami administratora. ***Off-site*** znaczy: poza tą samą lokalizacją.

> **W produkcji (*Game Day*):** procedura DR zapisana w pliku Worda, której nikt nie wykonał od dwóch lat, **najpewniej nie zadziała w dniu pożaru** (zmieniły się hasła, wersje klientów, skrypty). Raz na kwartał zrób 2-godzinny **Game Day** na środowisku stagingowym: wyłącz kontener *Primary* bazy, odtwórz system od zera z kopii *off-site* na czystą maszynę i zmierz rzeczywiste `RTO`. Użyj kopii o rozmiarze zbliżonym do produkcyjnego, bo czas odtwarzania zależy głównie od ilości danych.

## Ćwiczenia

W obu zadaniach zapytaj, co dokładnie musi paść albo się zmienić, żeby zabrakło drogi odwrotu.

1. **Audyt SPOF:** zespół chwali się: *„Mamy wysoką dostępność: 4 kontenery Go + klaster PostgreSQL Primary/Standby na jednym mocnym, 64-rdzeniowym serwerze dedykowanym w naszej serwerowni!”*. Wskaż 3 niezależne pojedyncze punkty awarii w tym układzie.
2. **Kompatybilność podczas *Blue-Green*:** wdrażasz nową wersję *Green* ze wspólną bazą PostgreSQL a jej migracja startowa wykonuje `ALTER TABLE users DROP COLUMN legacy_phone`. Dlaczego uniemożliwia to szybki rollback do środowiska *Blue*?

<details><summary>Rozwiązania referencyjne</summary>

1. (a) Sam pojedynczy fizyczny serwer dedykowany (awaria płyty głównej, kontrolera NVMe lub restart kernela kładzie wszystkie 4 kontenery Go i obie instancje PostgreSQL naraz). (b) Pojedyncze łącze internetowe / router i zasilanie tej jednej lokalizacji. (c) Jeśli kopie zapasowe leżą w tej samej serwerowni, pożar niszczy je razem z bazą. HA wymaga co najmniej **dwóch fizycznie niezależnych maszyn** z osobnym zasilaniem i siecią. Do automatycznego failoveru bazy potrzebny jest jeszcze trzeci, choćby mały węzeł, który rozstrzygnie, czy padła druga maszyna, czy tylko łącze między nimi.

   Zespół nie mylił się, że cztery kontenery coś dają: chronią przed awarią procesu i pozwalają wdrażać bez przestoju. Warto więc nazwać, przed czym układ chroni, a przed czym nie, i zapytać, czy to drugie jest akceptowalne.

2. Środowisko *Blue* nadal żyje i oczekuje kolumny `legacy_phone` w swoich zapytaniach `SELECT`/`INSERT`. Po `DROP COLUMN` jego zapytania kończą się błędem SQL, a powrót przełącznika ruchu z *Green* na *Blue* jest już niemożliwy. Migracje bazy muszą przestrzegać *Expand & Contract* (faza *Contract* dopiero po trwałym wygaszeniu *Blue*).

   Przywrócenie pustej kolumny poleceniem `ADD COLUMN` nie cofnie szkody, bo dane przepadły. Zostaje odtworzenie z kopii. Dlatego migracje usuwające warto przeglądać osobno od reszty zmian.

</details>

## Ściągawka

| Pojęcie | Cel | Praktyka |
|---|---|---|
| **Eliminacja SPOF** | Brak jednego elementu kładącego całość | Min. 2 niezależne maszyny/AZ na każdy krytyczny szczebel |
| **HA (*High Availability*)** | Ciągłość przy awarii pojedynczego węzła | Load Balancer + bezstanowe repliki Go + automatyczny failover DB |
| **DR (*Disaster Recovery*)** | Odtworzenie po utracie całej serwerowni / ransomware | Odizolowany backup *off-site* + kwartalny test odtworzenia (*Game Day*) |
| **Canary + Feature Flags** | Minimalizacja promienia rażenia błędnego wydania (*blast radius*) | Stopniowe `1% → 10% → 100%` + *kill switch* |

## Podsumowanie

1. Projektując architekturę, zakładaj awarię każdego pojedynczego serwera, dysku, procesu i zewnętrznego API — szukaj ukrytych SPOF-ów na całej ścieżce żądania.
2. Ponieważ większość awarii powodują nowe wdrożenia, oddzielaj techniczny *deployment* od biznesowego *release'u* (Canary, Feature Flags, kompatybilne migracje *Expand & Contract*).
3. Rozróżniaj lokalne HA od geograficznie odseparowanego DR i regularnie ćwicz procedury ratunkowe podczas *Game Days*.

<!-- nawigacja -->

---

**Poprzednia część:** [2. Dane i systemy rozproszone](../02-dane/11-zegar-koordynacja.md) · **Następny moduł:** [2. Bezpieczeństwo (*Security by Design*)](02-security-by-design.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
