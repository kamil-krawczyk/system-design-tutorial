---
id: "3"
title: "Observability i operacyjność (Day-2 Operations)"
difficulty: "intermediate"
section: "03-architektura"
prerequisites:
  - "03-architektura/02-security-by-design.md"
---

# 3. Observability i operacyjność (*Day-2 Operations*)

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [2. Bezpieczeństwo (*Security by Design*)](02-security-by-design.md)
- **Cele nauki:**
  1. Łączyć trzy sygnały **OpenTelemetry** (metryki, ustrukturyzowane logi `slog` i rozproszone ślady *traces*) wspólnym identyfikatorem **`trace_id`**.
  2. Projektować alerty oparte na **objawach użytkownika i budżecie błędów SLO**, eliminując *alert fatigue* (zmęczenie fałszywymi alarmami o 3:00 w nocy).
  3. Dbać o operacyjność dnia drugiego (*Day-2 Operations*): *runbooki*, metryki RED/USE i kontrolę kardynalności etykiet.

---

Pierwsze uruchomienie systemu (*Day-1*) to krótki początek. Potem przychodzi **Day-2 Operations**: lata wdrożeń, diagnozowania spowolnień, migracji i reagowania na incydenty. System bez dobrej obserwowalności (*Observability*) zmusza zespół do debugowania po omacku („zrestartujmy wszystko, może przejdzie”).

**Obserwowalność** to możliwość odpowiedzenia na pytanie o stan systemu na podstawie tego, co sam o sobie wysyła, także na pytanie, którego nikt nie przewidział. **Metryka** to liczba mierzona w czasie, **log** to zapis pojedynczego zdarzenia, a **trace** (ślad) to droga jednego żądania przez kolejne elementy, z czasem każdego kroku. **OpenTelemetry** to otwarty standard i biblioteki do zbierania tych sygnałów.

Wyobraź sobie zgłoszenie „od rana czasem nie da się kupić biletu”. Bez obserwowalności zostaje logowanie się po kolei na serwery i przeszukiwanie plików, bez wiedzy, ilu osób problem dotyczy i od kiedy trwa. Z nią odpowiedź na te dwa pytania zajmuje chwilę, a kolejne zawężają miejsce i przyczynę. Moduł pokazuje trzy rodzaje sygnałów i to, jak je połączyć, a potem drugą połowę problemu: kiedy system ma obudzić człowieka. Zbyt wiele alertów szkodzi tak samo jak ich brak.

## 1. Trzy filary OpenTelemetry spięte wspólnym `trace_id`

Każdy z trzech sygnałów odpowiada na inne pytanie podczas incydentu:

```mermaid
flowchart LR
    M["1. Metryki (Prometheus)<br/>'CO się psuje i od kiedy?'<br/>(skok błędów 5xx i p99 na /tickets)"] --> T["2. Traces (OTel / Tempo / Jaeger)<br/>'GDZIE dokładnie utknęło żądanie?'<br/>(trace_id: 820 ms w zapytaniu SQL X)"]
    T --> L["3. Logi strukturalne JSON (slog)<br/>'DLACZEGO wystąpił błąd?'<br/>(trace_id + kod SQLSTATE + parametry)"]
```

1. **Metryki (rozmiar nie zależy od liczby żądań, tylko od liczby szeregów):** mierz je metodyką **RED** dla usług (*Rate* — RPS, *Errors* — błędy/s, *Duration* — histogram czasów `p50/p95/p99`) oraz **USE** dla zasobów (*Utilization, Saturation, Errors* — CPU, RAM, zapełnienie puli `pgxpool`, długość kolejki `outbox`).
   > **Pułapka (eksplozja kardynalności etykiet w Prometheusie):** nie wkładaj do etykiet (*labels*) metryk wartości nieograniczonych takich jak `user_id`, `bilet_id`, `ip_address` czy pełny URL z parametrami. Milion unikalnych `user_id` utworzy w bazie metryk milion osobnych szeregów czasowych i może zabić serwer monitoringu przez OOM. Wysoka kardynalność należy do **logów i trace'ów**, natomiast etykiety metryk ograniczaj do małych zbiorów (`method`, `route_pattern="/api/tickets/{id}"`, `status_class="5xx"`). To samo dotyczy `trace_id`. Metrykę ze śladem łączą *exemplars*, czyli przykładowe `trace_id` zapisane obok wartości histogramu, a nie etykieta.
2. **Rozproszone śledzenie (*Distributed Tracing*, standard W3C `traceparent`):** nadaje żądaniu na brzegu unikalny `trace_id` i propaguje go w `context.Context` przez serwisy Go, wywołania SQL i nagłówki wiadomości w brokerze, i pokazuje na wykresie (*waterfall*), ile trwał każdy krok. Brakujące miejsca oznaczają zwykle, że gdzieś nie przekazano `ctx`.
3. **Logi strukturalne JSON (`log/slog` w Go):** każdy wpis logu na poziomie `WARN`/`ERROR` powinien zawierać `trace_id`, nazwę serwisu i wersję obrazu, a nie może zawierać haseł, tokenów ani numerów kart. `slog` sam nie dodaje `trace_id`: potrzebny jest handler, który odczyta go z `ctx`, i wywołania z kontekstem (`slog.ErrorContext`).

Percentyle stosuje się dlatego, że średnia ukrywa najgorsze przypadki. Jeśli 98 żądań trwa po 10 ms, a 2 po 5 sekund, średnia wynosi ok. 110 ms i nie mówi ani, jak jest zwykle, ani, jak źle bywa. Mediana (`p50`) pokaże 10 ms, a `p99` 5 sekund.

Ślad składa się ze ***spanów***. Span to jedna operacja, np. obsługa żądania HTTP albo zapytanie SQL, z czasem początku i końca oraz wskazaniem spanu nadrzędnego. Z tych zależności powstaje *waterfall*. Między serwisami identyfikatory podróżują w nagłówku `traceparent` o postaci `00-<trace_id>-<span_id>-<flagi>`. Jeśli któryś element go nie przekaże, ślad rozpadnie się na niezwiązane kawałki.

Trace'ów zwykle nie przechowuje się wszystkich, bo to drogie. ***Head sampling*** decyduje na początku żądania, więc może odrzucić akurat to, które się nie powiodło. ***Tail sampling*** decyduje po zakończeniu i może zachować wszystkie błędne i wolne, kosztem buforowania śladów w kolektorze.

## 2. Dobre alerty: budź człowieka tylko wtedy, gdy cierpi użytkownik i można działać!

Dyżury najbardziej psuje **Alert Fatigue**. Gdy ktoś dostaje w tygodniu 40 powiadomień SMS typu *„CPU na węźle `api-2` przekroczyło 75% przez 1 minutę”* (podczas gdy trwa akurat krótkie GC lub kompresja, a użytkownicy dostają odpowiedzi w `15 ms`), po miesiącu zespół wycisza powiadomienia i przegapia awarię.

**SLI** to mierzony wskaźnik (np. odsetek udanych zakupów), **SLO** to cel dla niego (np. 99,9% w ciągu 30 dni), a **budżet błędów** to dozwolona reszta, tu 0,1% zakupów. Dopóki budżet się mieści, pojedyncze błędy są wliczone w plan. Cel 100% nie zostawiałby żadnego miejsca na wdrożenia.

Zasady alertowania opartego na **SLO**:
- **Budź w nocy (Page / P1) tylko wtedy, gdy cierpią użytkownicy albo grozi utrata danych:**
  - szybkie zużywanie budżetu błędów SLO. *Burn Rate* mówi, ile razy szybciej niż dozwolono zużywasz budżet. Przy SLO `99,9%` i 5% błędnych zakupów wynosi `50`, więc miesięczny budżet skończy się po ok. `14` godzinach. Przy małym ruchu wymagaj też minimalnej liczby żądań, bo jeden błąd na dziesięć to jeszcze nie awaria,
  - całkowity brak napływu danych biznesowych („w godzinach 6:00–22:00 przez 3 minuty sprzedano `0` biletów lub odebrano `0` ramek GPS” — **biznesowy *dead-man's switch***; próg dobierz do najspokojniejszej godziny),
  - dysk bazy danych zapełni się do 100% w ciągu `< 4 godzin` (predykcja liniowa).
- Wysokie CPU pojedynczego kontenera czy pojedyncza wiadomość na DLQ (kolejce wiadomości, których nie udało się przetworzyć) w nocy to **powiadomienie dzienne / ticket (P3)** do przejrzenia rano.
- **Każdy alert P1 musi zawierać link do krótkiego *Runbooka*** (3 konkretne kroki: *co ten alert oznacza dla pasażera → jakie 2 dashboardy/komendy sprawdzić → jak bezpiecznie przełączyć ruch / wyłączyć feature flagę*).

***Runbook*** pisz dla osoby wyrwanej ze snu, która nie zna tego serwisu. Po każdym incydencie popraw go o to, czego zabrakło, a alert, po którym nikt niczego nie musiał robić, zmień lub usuń.

## Ćwiczenia

W obu zadaniach zapytaj, co dokładnie mierzysz i ile różnych szeregów z tego powstaje.

1. **Naprawa zepsutej metryki:** programista dodał w Go metrykę Prometheusa `http_requests_total{path=r.URL.Path}`. Dla endpointu `/api/v1/stops/CENTR-01`, `/api/v1/stops/LOTN-01` (oraz tysięcy losowych ścieżek skanowanych przez boty z internetu `/wp-admin`, `/test1234`) serwer Prometheusa nagle spuchł do 16 GB RAM. Dlaczego i jak to naprawisz?
2. **Biznesowe SLI vs techniczne CPU:** baza danych ma zużycie CPU zaledwie **8%**, zero błędów `500` w logach HTTP, a mimo to na infolinię dzwonią pasażerowie, że nie mogą kupić biletu. Podaj przykład sytuacji, w której tak się dzieje, i jedną metrykę biznesową, która wykryłaby tę awarię w 2 minuty.

<details><summary>Rozwiązania referencyjne</summary>

1. Surowe `r.URL.Path` przyjmuje nieskończenie wiele wartości (każde ID przystanku i każdy losowy URL od bota tworzy nowy szereg czasowy). W etykiecie metryki używaj **wzorca z dopasowanego routera** (np. w Go 1.23+ `r.Pattern`, czyli `"GET /api/v1/stops/{code}"`, odczytany po obsłużeniu żądania, a dla nieznanych tras `404` jednej wspólnej stałej `"unmatched"`).

   Ta sama zasada dotyczy każdej etykiety, której wartość pochodzi od klienta, np. nagłówka `User-Agent` czy nietypowej metody HTTP. Zewnętrzne dane mapuj na zamkniętą listę.

2. Np. błędna zmiana na froncie lub w konfiguracji bramki płatniczej sprawia, że formularz odrzuca wszystkie kliknięcia kodem `400 Bad Request` (lub przycisk płatności w ogóle się nie renderuje) — serwery mają 8% CPU i nie zwracają żadnego `500`. Wykrywa to metryka tempa zdarzeń biznesowych `tickets_purchased_total`: nagły spadek sprzedaży w dzień roboczy o 14:00 z typowych `20/min` do `0/min` przez 2 minuty uruchamia alarm.

   Uzupełnieniem jest test syntetyczny: program, który co kilka minut sam przechodzi ścieżkę zakupu z kartą testową. Działa także w nocy, gdy prawdziwych klientów jest za mało, żeby spadek dało się zauważyć.

</details>

## Ściągawka

| Sygnał / narzędzie | Do czego służy | Zasada |
|---|---|---|
| **Metryki (RED + biznesowe)** | Bieżący stan systemu i wyzwalanie alertów SLO | **Niska kardynalność etykiet** (`r.Pattern`, nie `user_id`) |
| **Traces (OpenTelemetry)** | Śledzenie opóźnień przez granice serwisów i zapytań SQL | Propaguj `context.Context` i zachowuj wszystkie błędy i wolne żądania (*tail sampling*) |
| **Logi strukturalne (`slog` JSON)** | Dokładny kontekst przyczyny błędu w miejscu awarii | Dołączaj `trace_id`, maskuj wszystkie sekrety i PII |
| **Alerting P1 + Runbook** | Szybka reakcja dyżurnego na problem użytkowników | Budź po spalaniu *Error Budgetu SLO* i zatrzymaniu zdarzeń biznesowych, nie po skoku CPU |

## Podsumowanie

1. Dodaj obserwowalność od początku: każde żądanie niesie `trace_id`, które łączy ślady z logami, a przez *exemplars* także z metrykami.
2. Pilnuj niskiej kardynalności etykiet w metrykach i mierz nie tylko serwery, ale też przepływy biznesowe (liczbę sprzedanych biletów, świeżość ostatniej ramki GPS).
3. Alert nocny musi oznaczać wpływ na użytkowników i prowadzić do przećwiczonego *runbooka*.

<!-- nawigacja -->

---

**Poprzedni moduł:** [2. Bezpieczeństwo (*Security by Design*)](02-security-by-design.md) · **Następny moduł:** [4. Koszty, TCO, FinOps i prostota operacyjna](04-koszty-tco-finops.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
