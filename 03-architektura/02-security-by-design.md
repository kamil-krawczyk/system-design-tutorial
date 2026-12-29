---
id: "2"
title: "Bezpieczeństwo (Security by Design)"
difficulty: "intermediate"
section: "03-architektura"
prerequisites:
  - "03-architektura/01-ha-dr-spof.md"
---

# 2. Bezpieczeństwo (*Security by Design*)

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [1. Projektowanie na awarie, HA i Disaster Recovery](01-ha-dr-spof.md)
- **Cele nauki:**
  1. Prowadzić lekki, 30-minutowy **Threat Modeling** z zespołem za pomocą modelu **STRIDE** i granic zaufania (*Trust Boundaries*).
  2. Projektować uwierzytelnianie i autoryzację (**OIDC / OAuth2**, krótkotrwałe tokeny, **mTLS** wewnątrz sieci, **RBAC / ABAC** i ochronę przed **BOLA/IDOR**).
  3. Stosować zasadę **Zero Trust** i obrony w głąb (*Defense in Depth*) od brzegu sieci aż po Row-Level Security w bazie.

---

Bezpieczeństwa trudno dodać tydzień przed audytem. Jeśli w architekturze założono, że wszystkie serwisy w sieci wewnętrznej ufają sobie bez weryfikacji, dane wrażliwe logują się w czystym tekście do centralnego systemu logów, a endpointy sprawdzają tylko „czy użytkownik jest zalogowany”, a nie „czy ten bilet należy do niego” — naprawa po fakcie wymaga zmian w wielu miejscach naraz.

***Security by Design*** znaczy, że o tym, komu system ufa i co sprawdza, decydujesz razem z resztą architektury. Nie wymaga to specjalisty przy każdej decyzji. Wymaga nawyku zadawania pytania: co się stanie, jeśli nadawca tego żądania nie jest tym, za kogo się podaje, albo robi coś, czego interfejs nie przewiduje?

Moduł zaczyna od prostej metody szukania zagrożeń na diagramie, którą zespół może przejść sam, zanim powstanie kod. Potem zajmuje się tożsamością i jedną luką, która w API zdarza się szczególnie często, bo łatwo ją pomylić z poprawnie działającym logowaniem. Na końcu jest to, komu wolno ufać wewnątrz własnej sieci i gdzie trzymać sekrety. Celem nie jest komplet zabezpieczeń na każdy wypadek, tylko świadoma decyzja, przed czym system się broni i jakim kosztem.

## 1. Jak prowadzić praktyczny Threat Modeling (Granice zaufania + STRIDE)

Threat modeling to wspólne szukanie odpowiedzi na pytanie, co mógłby zrobić atakujący. Weź diagram przepływu danych (C2) i zaznacz **granice zaufania (*Trust Boundaries*)**, czyli miejsca, w których dane przychodzą od kogoś, komu nie możesz w pełni zaufać (np. *Internet → Reverse Proxy*, *Modem w autobusie → Ingest API*, *Serwis Aplikacji → Baza Danych*) i przy każdej z nich przejdź przez 6 kategorii zagrożeń **STRIDE**:

| Litera STRIDE | Zagrożenie (Pytanie na przeglądzie architektury) | Konkretna obrona w naszym stosie (Go + PG + Podman) |
|---|---|---|
| **S** — *Spoofing* (Podszywanie) | Czy ktoś może udać nasz autobus nr `BUS-101` lub innego dyspozytora? | Indywidualny certyfikat klienta **mTLS** w modemie każdego pojazdu; **OIDC + MFA** dla ludzi |
| **T** — *Tampering* (Modyfikacja) | Czy ktoś po drodze zmieni kwotę płatności lub parametr webhooka? | TLS 1.3 wszędzie, weryfikacja podpisu **HMAC (`ConstantTimeCompare`)** na webhookach, kwoty liczone wyłącznie po stronie serwera |
| **R** — *Repudiation* (Wyparcie się) | „To nie ja wyłączyłem linię 175 o północy” | Niemutowalny `audit.zmiany` bez praw `DELETE`/`UPDATE` dla konta aplikacji + podpisany identyfikator z tokenu |
| **I** — *Information Disclosure* (Wyciek) | Co wycieknie przy błędzie SQL, zrzucie logów lub zgadnięciu cudzego ID? | Zakaz logowania haseł/PII (`slog.LogValuer`), szyfrowanie AEAD z AAD, **ochrona przed BOLA/IDOR + RLS w PostgreSQL** |
| **D** — *Denial of Service* (Przeciążenie) | Czy 1 klient położy cały serwer ogromnym JSON-em lub powodzią żądań? | `http.MaxBytesReader`, `ReadHeaderTimeout`, Rate Limiting na brzegu, limity CPU/RAM w Podmanie |
| **E** — *Elevation of Privilege* (Eskalacja) | Co zrobi atakujący, jeśli znajdzie błąd RCE w bibliotece parsującej obrazki? | Rootless Podman, `distroless:nonroot`, `--read-only`, `--cap-drop ALL`, rola SQL `sip_app_rw` bez DDL |

Skróty z tabeli: **mTLS** to TLS, w którym certyfikat pokazuje nie tylko serwer, ale i klient. **HMAC** to podpis wiadomości liczony wspólnym sekretem. **Szyfrowanie AEAD z AAD** wykrywa zmianę zaszyfrowanych danych i wiąże je z kontekstem, np. z numerem rekordu, więc nie da się ich przekleić w inne miejsce. **RLS** (*Row-Level Security*) to reguły w bazie, które ograniczają, które wiersze widzi dane połączenie. **RCE** to błąd pozwalający atakującemu uruchomić własny kod na serwerze.

C2 to poziom kontenerów w modelu C4 (moduł 10), czyli diagram aplikacji i baz danych z połączeniami między nimi. Wynikiem sesji ma być krótka lista zagrożeń, a przy każdym decyzja: naprawiamy, łagodzimy albo świadomie akceptujemy, z właścicielem i terminem.

## 2. Tożsamość, OIDC / JWT oraz najczęstsza luka API na świecie: BOLA (IDOR)

Logowanie przez zewnętrznego dostawcę opiera się na dwóch standardach. **OAuth 2** opisuje, jak aplikacja dostaje ograniczony dostęp w czyimś imieniu, a **OpenID Connect** dodaje do niego informację o tym, kto się zalogował. Token dostępowy ma zwykle postać **JWT** (*JSON Web Token*): trzy fragmenty rozdzielone kropkami, czyli nagłówek, dane (*claims*) i podpis. Dane są tylko zakodowane, nie zaszyfrowane, więc każdy, kto ma token, może je odczytać. Nie może ich natomiast zmienić, bo podpis przestałby się zgadzać. Backend sprawdza ten podpis kluczem publicznym dostawcy i nie musi go pytać przy każdym żądaniu.

1. **Nie pisz własnego systemu haseł, MFA i resetów, jeśli możesz użyć standardu OIDC (*OpenID Connect* / OAuth 2.1; ten drugi to wciąż szkic IETF, który zbiera dobre praktyki OAuth 2):**
   Dla pracowników i operatorów integrujesz gotowego dostawcę tożsamości (np. firmowy Keycloak / Entra ID / Google Workspace). Twój backend Go nie widzi w ogóle haseł — weryfikuje jedynie podpis kryptograficzny krótkotrwałego tokenu dostępowego (`Access Token`, ważnego np. **5–15 minut**, pamiętając o białej liście algorytmu `EdDSA`/`RS256` i sprawdzeniu `iss` oraz `aud`).
2. **Uwierzytelnianie (`AuthN` — *kim jesteś?*) ≠ Autoryzacja (`AuthZ` — *co wolno ci zrobić z TYM zasobem?*):**
   > **Pułapka (BOLA / IDOR — nr 1 na liście OWASP API Security Top 10):** middleware sprawdzające poprawność tokenu JWT potwierdza tylko, że użytkownik `user_id = 500` jest zalogowany. Jeśli endpoint `GET /api/v1/tickets/8912` wykona w bazie `SELECT * FROM bilety WHERE id = $1` bez warunku **`AND wlasciciel_id = $2`** (albo bez polityki RLS dla przewoźnika), użytkownik `500` pobierze cudze bilety i faktury, podstawiając kolejne numery.
   - W każdej metodzie repozytorium pobierającej zasób klienta przekazuj kontekst właściciela/tenanta bezpośrednio w sygnaturze i zapytaniu SQL (`GetTicket(ctx, ownerID, ticketID)`), a w systemach B2B dodaj Row-Level Security w bazie. Dla cudzego zasobu zwracaj `404`, bo `403` potwierdza, że taki numer istnieje.
   - Same reguły zapisuje się zwykle na dwa sposoby. **RBAC** wiąże uprawnienia z rolą („dyspozytor może publikować objazdy”) i wystarcza, dopóki ról jest niewiele. **ABAC** sprawdza cechy osoby, zasobu i sytuacji („tylko linie własnej zajezdni, tylko podczas dyżuru”). Jest dokładniejszy, ale trudniej odpowiedzieć na pytanie, kto ma dostęp do czego. Najczęściej łączy się role ze sprawdzeniem właściciela.

BOLA trudno wykryć automatycznie, bo żądanie jest poprawne technicznie: ważny token, poprawny format, odpowiedź `200`. Skaner nie wie, czyj jest bilet `8912`. Napisz więc test, w którym użytkownik A próbuje odczytać, zmienić i usunąć zasób użytkownika B, i dodawaj go przy każdym nowym endpoincie.

Ta sama ostrożność dotyczy operacji zbiorczych i relacji: listy, eksportu CSV i adresów w rodzaju `/faktury/{id}/pozycje`. Sprawdzenie właściciela musi obejmować każdą drogę do danych, nie tylko odczyt pojedynczego rekordu.

## 3. Zasada *Zero Trust* i zarządzanie sekretami

Dawny model „twardej skorupy i miękkiego środka” (firewall na brzegu, a wewnątrz LAN-u brak haseł, brak TLS i jedna wspólna baza otwarta dla każdego) dziś nie wystarcza — po przełamaniu jednego frontowego kontenera atakujący ma dostęp do wszystkiego w sieci (*lateral movement*).

W podejściu **Defense in Depth / Zero Trust**:
- segmentujesz sieci kontenerowe (`edge` oddzielone od `--internal backend`),
- szyfrujesz ruch także między maszynami wewnętrznymi (**mTLS** dla komunikacji gRPC i TLS do bazy danych),
- nie trzymasz kluczy w repozytorium Git ani zmiennych `-e` na produkcji (używasz `podman secret` / Vault / KMS z krótkim czasem życia i łatwą rotacją).

***Zero Trust*** w skrócie: położenie w sieci nie daje zaufania i każde połączenie trzeba uwierzytelnić. ***Defense in Depth*** to kilka niezależnych warstw obrony, tak że błąd w jednej nie otwiera wszystkiego. Każda warstwa ma koszt operacyjny, np. certyfikaty mTLS trzeba wydawać i odnawiać, a wygasły certyfikat zatrzymuje ruch. Zautomatyzuj to, zanim włączysz mTLS na produkcji.

Zmienna środowiskowa to słabe miejsce na sekret: widać ją w `podman inspect`, dziedziczą ją procesy potomne i łatwo trafia do zrzutu diagnostycznego. `podman secret` domyślnie montuje sekret w kontenerze jako plik. **Vault** i **KMS** (usługi do przechowywania sekretów i kluczy) pozwalają dodatkowo nadawać dostęp poszczególnym usługom, rejestrować odczyty i wymieniać klucze.

## Ćwiczenia

W każdym zadaniu załóż, że coś już wyciekło albo ktoś stracił uprawnienia, i sprawdź, jak daleko sięga szkoda.

1. **Mini-Threat Modeling modemu GPS w autobusie:** na mieście jeździ 3 000 autobusów z fizycznymi skrzynkami telemetrycznymi wysyłającymi pozycję GPS przez internet komórkowy do twojego `Ingest API`. Przeprowadź szybką analizę `S` (*Spoofing*) oraz `E` (*Elevation / Lateral Movement*): co by się stało, gdyby wszystkie 3 000 skrzynek miało ten sam statyczny `API_KEY`, a ktoś ukradł jedną z nich z zajezdni? Jak zaprojektujesz to poprawnie?
2. **Wylogowanie a bezstanowy JWT:** system wydał użytkownikowi bezstanowy token JWT z czasem ważności `24 godziny`. Godzinę później konto pracownika zostaje zablokowane w dziale HR. Dlaczego 24-godzinny bezstanowy JWT jest tu problemem i jak go rozwiązać bez rezygnacji z zalet JWT?

<details><summary>Rozwiązania referencyjne</summary>

1. Gdyby wszystkie urządzenia miały jeden wspólny `API_KEY`, wyjęcie go z jednego skradzionego modemu pozwoliłoby podszyć się pod **wszystkie 3 000 autobusów** w mieście i zafałszować cały SIP, a wymiana klucza wymagałaby fizycznej wizyty techników w 3 000 pojazdów. Poprawny projekt: każdy modem ma **własny unikalny certyfikat klienta X.509 (mTLS)** wydany przez wewnętrzne CA z `device_id` w polu Subject/SAN, powiązany w bazie z konkretnym pojazdem i uprawniony *wyłącznie* do zapisu pozycji tego jednego pojazdu. Skradziony modem blokujesz w bazie, a `Ingest API` sprawdza tę blokadę przy połączeniu i zrywa połączenia już otwarte. Sama lista CRL nie wystarczy, bo `crypto/tls` w Go jej nie sprawdza. Do czasu blokady złodziej może fałszować pozycję tego jednego pojazdu.

   Certyfikat potwierdza urządzenie, a nie prawdziwość danych. Warto więc po stronie serwera odrzucać pozycje niemożliwe, np. skok o kilkadziesiąt kilometrów w kilka sekund.

2. Czysto bezstanowy JWT jest ważny aż do pola `exp`, więc zablokowany pracownik miałby dostęp jeszcze przez 23 godziny. Rozwiązanie standardowe: bardzo krótki czas życia `Access Token` (**`5–10 minut`**) + odnawialny `Refresh Token` trzymany po stronie serwera/bazy (który unieważniasz przy blokadzie konta; dostęp wygasa wtedy najpóźniej po tych kilku minutach), ewentualnie uzupełniony lekką listą zablokowanych identyfikatorów `jti` / użytkowników w cache'u o TTL równym `5–10 minut`, jeśli blokada ma działać od razu. Blokada w systemie HR musi też automatycznie trafiać do dostawcy tożsamości, inaczej refresh token pozostanie ważny.

   To wymiana: im krótszy token, tym szybciej działa blokada, ale tym więcej żądań o odświeżenie i tym bardziej system zależy od dostępności dostawcy tożsamości.

</details>

## Ściągawka

| Obszar bezpieczeństwa | Rozwiązanie |
|---|---|
| Modelowanie zagrożeń nowej funkcji | Granice zaufania na diagramie C2 + checklista **STRIDE** |
| Uwierzytelnianie ludzi | **OIDC / OAuth 2.1** (krótki Access Token 5–15 min + Refresh Token) |
| Uwierzytelnianie maszyn / IoT / gRPC | Indywidualne certyfikaty **mTLS** z łatwym unieważnianiem |
| Autoryzacja do zasobów (anty-BOLA) | Jawne sprawdzanie właściciela/tenanta na poziomie zapytania SQL + **RLS** |
| Obrona w głąb kontenera | Rootless + `distroless:nonroot` + `--read-only` + `--cap-drop ALL` + segmentacja sieci |

## Podsumowanie

1. Dodaj krótki przegląd **STRIDE** do każdego projektu — zajmuje ok. pół godziny, a błędy granic zaufania najtaniej poprawić przed napisaniem kodu.
2. Pierwsze miejsce na liście OWASP API Security zajmuje brak autoryzacji do konkretnego obiektu (**BOLA/IDOR**) — wymuszaj kontekst właściciela w warstwie repozytorium i RLS.
3. Nie współdziel jednego statycznego klucza pomiędzy setkami urządzeń lub partnerów i projektuj każdy klucz tak, aby dało się go wymienić bez przestoju.

<!-- nawigacja -->

---

**Poprzedni moduł:** [1. Projektowanie na awarie, HA i Disaster Recovery](01-ha-dr-spof.md) · **Następny moduł:** [3. Observability i operacyjność (*Day-2 Operations*)](03-observability-day2.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
