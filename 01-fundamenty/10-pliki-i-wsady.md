---
id: "10"
title: "Praca z plikami, mediami i dużymi wsadami"
difficulty: "intermediate"
section: "01-fundamenty"
prerequisites:
  - "01-fundamenty/09-read-vs-write-heavy.md"
---

# 10. Praca z plikami, mediami i dużymi wsadami

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [9. Wąskie gardła odczytu i zapisu (*read-heavy* vs *write-heavy*)](09-read-vs-write-heavy.md)
- **Cele nauki:**
  1. Wiedzieć, dlaczego dużych plików nie trzyma się w kolumnach `BYTEA` bazy PostgreSQL ani nie przepuszcza przez serwer API.
  2. Projektować bezpieczne wgrywanie i pobieranie za pomocą **Presigned URLs** do magazynu obiektowego (**S3** lub zgodnego z nim magazynu na własnym serwerze).
  3. Budować strumieniowy import dużych paczek danych (np. 200-megabajtowego archiwum rozkładów **GTFS `.zip`**) w tle.

---

Większość systemów prędzej czy później musi obsłużyć większe pliki: zdjęcia uszkodzonego przystanku ze zgłoszenia pasażera, wygenerowane faktury PDF, nagrania z monitoringu pojazdu albo 200-megabajtowa paczka `gtfs.zip` z rozkładami na cały kwartał. **GTFS** to powszechny format rozkładów jazdy: archiwum ZIP z plikami CSV.

Plik różni się od zwykłego żądania rozmiarem i czasem. Jego przesłanie z telefonu trwa minuty, a przez ten czas coś po drodze trzyma połączenie i bajty. Pytanie brzmi: co.

Załóżmy, że 50 osób naraz wgrywa po 100 MB przez kontener `sip-api` z limitem `mem_limit: 256m`, a kod zapisuje te bajty do kolumny `bytea`. Wartość `bytea` trzeba przekazać do bazy w całości, więc plik ląduje w pamięci i kontener zostaje zabity za przekroczenie limitu. Rośnie też baza, a z nią czas i rozmiar każdej kopii zapasowej.

W module rozdzielamy dwie sprawy, które zwykle przychodzą razem. Pierwsza to przyjęcie i wydawanie samych bajtów tak, żeby nie przechodziły przez serwer aplikacji. Druga to przetworzenie dużego pliku, które trwa dłużej niż jakiekolwiek żądanie HTTP i może się przerwać w połowie.

## 1. Dlaczego pliki trzymamy w Object Storage (S3 / MinIO), a w PostgreSQL wyłącznie metadane?

**Magazyn obiektowy** to usługa, która przechowuje pliki („obiekty”) pod kluczami i udostępnia je przez HTTP. Nie ma w nim transakcji ani zapytań po treści, za to tanio trzyma bardzo dużo danych. Obiekty grupuje się w **buckety**. Rozdzielamy więc **metadane pliku** od **surowych bajtów**:

- **PostgreSQL** przechowuje wiersz metadanych (`id`, `wlasciciel_id`, `bucket`, `object_key`, `rozmiar_b`, `sha256`, `content_type`, `status IN ('pending_upload', 'ready', 'quarantined')`).
- **Magazyn obiektowy zgodny z API S3** (w chmurze AWS S3 / Cloudflare R2 / GCS, a **na własnym serwerze lub w `podman compose` np. `Garage` albo `SeaweedFS`**) przechowuje same pliki i wysyła je bezpośrednio do klienta.

Ceną podziału są dwa systemy, które mogą się rozjechać: wiersz bez pliku albo plik bez wiersza. Dlatego wiersz ma kolumnę `status`, a porządki opisuje ćwiczenie 1. Kopie zapasowe też trzeba teraz robić dla obu.

> **Stan `MinIO` (grudzień 2026):** repozytorium edycji społecznościowej jest zarchiwizowane, projekt nie publikuje gotowych binariów ani obrazów i nie wydaje do niej poprawek bezpieczeństwa. W tym tutorialu `MinIO` oznacza dowolny magazyn zgodny z S3 na własnym serwerze. Dla nowego wdrożenia wybierz projekt, który jest rozwijany. Aplikacja korzysta z API S3, więc zmiana dotyczy głównie konfiguracji i operacji.

## 2. Wzorzec *Presigned URL*: zero bajtów pliku przechodzących przez serwer API!

Zamiast przesyłać duży plik przez serwer aplikacyjny, wydajemy klientowi krótko ważny, podpisany link (**Presigned PUT / GET URL**). Podpis powstaje z klucza dostępu, który zna tylko backend. Magazyn sprawdza go i wpuszcza żądanie bez pytania aplikacji. To jak jednorazowa przepustka: wskazuje jeden plik, jedną operację i godzinę, po której przestaje działać.

```mermaid
sequenceDiagram
    participant C as Klient (Angular / Mobile)
    participant API as Backend Go (sip-api)
    participant PG as PostgreSQL
    participant S3 as Object Storage (MinIO / S3)

    C->>API: 1. POST /files/upload-intent (nazwa, rozmiar, typ)
    API->>PG: 2. INSERT plik (status='pending_upload', rozmiar_b)
    API-->>C: 3. Zwróć Presigned PUT URL (ważny 5 min, podpisany Content-Length)
    C->>S3: 4. Bezpośredni HTTP PUT bajtów prosto do MinIO/S3!
    C->>API: 5. POST /files/{id}/complete (lub zdarzenie webhook z S3)
    API->>S3: 6. HEAD object (weryfikacja rozmiaru / ETag)
    API->>PG: 7. UPDATE plik SET status='ready'
```

Co daje ten przepływ?
1. Twój kontener Go obsługuje tylko dwa małe żądania JSON. Bajty pliku `500 MB` przez niego nie przechodzą.
2. Uprawnienia nadal kontroluje backend Go: sprawdza rolę użytkownika, zanim wygeneruje 5-minutowy link do losowego klucza UUID. Kto ma link, może go użyć do końca ważności, więc nie zapisuj go w logach.

Krok 5 to tylko deklaracja klienta, że skończył. Dlatego backend w kroku 6 sam pyta magazyn (`HEAD` zwraca informacje o obiekcie bez jego treści). Przeglądarka wysyła plik pod inną domenę niż aplikacja, więc bucket wymaga konfiguracji CORS.

**Skąd bierze się limit rozmiaru.** Backend sprawdza w kroku 1, czy zadeklarowany rozmiar mieści się w limicie, i dołącza go do podpisu jako `Content-Length`. Magazyn odrzuci żądanie o innej długości. Gdyby podpis nie obejmował tego nagłówka, klient mógłby wgrać plik dowolnej wielkości. Jeśli rozmiar nie jest znany z góry, użyj *presigned POST* z warunkiem `content-length-range` (o ile magazyn go obsługuje). `HEAD` w kroku 6 potwierdza, że plik dotarł i ma zapisany w bazie rozmiar. Nie traktuj `ETag` jako sumy kontrolnej: przy wgrywaniu w częściach (*multipart*) nie jest skrótem MD5 pliku.

> **Pułapka (nagłówek `Content-Type` od klienta):** to, że przeglądarka zadeklarowała `image/jpeg`, nie znaczy, że użytkownik nie wysłał złośliwego pliku HTML/JS (*Stored XSS*, gdyby plik był serwowany z tej samej domeny). Pliki użytkowników serwuj z osobnej domeny z nagłówkami `Content-Disposition: attachment` i `X-Content-Type-Options: nosniff` oraz sprawdzaj pierwsze bajty pliku (*magic bytes*, w Go `http.DetectContentType` na pierwszych 512 bajtach). Same *magic bytes* to za mało: plik może zaczynać się jak obraz i zawierać coś więcej. Podejrzane pliki, np. po skanie antywirusowym, dostają status `quarantined` i nie są udostępniane.

***Stored XSS*** to atak, w którym złośliwy skrypt zapisany na serwerze wykonuje się w przeglądarce innego użytkownika, z uprawnieniami domeny, z której przyszedł. Osobna domena odbiera mu te uprawnienia.

## 3. Przetwarzanie dużych wsadów w tle (np. import `gtfs.zip` z 5 mln wierszy)

Załóżmy, że planista wgrywa paczkę `gtfs.zip`, z której trzeba zaimportować do PostgreSQL 5 milionów wierszy `stop_times`. Import trwa minuty, więc nie może dziać się w trakcie żądania HTTP: proxy zerwie połączenie, a użytkownik nie będzie wiedział, co się stało.

1. **Poza żądaniem HTTP.** Upload trafia przez Presigned URL do MinIO, a `POST /imports` tworzy rekord zadania `import_job (status = 'queued')` i od razu zwraca `202 Accepted` z adresem statusu `/imports/{id}` (lub strumieniem postępu SSE: `15%... 60%... 100%`). Kod `202` znaczy: „przyjąłem, jeszcze nie zrobiłem”.
2. **Strumieniowe czytanie w workerze Go (stałe zużycie RAM):** **worker** to proces wykonujący zadania z kolejki. Nie wczytuje on całego rozpakowanego pliku `stop_times.txt` (`400 MB`) przez `io.ReadAll` do pamięci. Czyta go rekord po rekordzie przez `encoding/csv` i wysyła paczkami po 10 000 wierszy do tabeli stagingowej (roboczej) przez **`pgx.CopyFrom`**. `bufio.Scanner` nadaje się tylko do prostych formatów liniowych: domyślnie odrzuca linie dłuższe niż 64 KB i nie rozumie pól CSV w cudzysłowach. Archiwum pochodzi z zewnątrz, więc ogranicz też łączny rozmiar po rozpakowaniu — mały ZIP może zawierać setki gigabajtów (*zip bomb*).
3. **Walidacja *all-or-nothing* przed publikacją:** dopiero gdy cały plik przejdzie walidację spójności w tabeli stagingowej / wersji `'draft'`, krótka transakcja przełącza wersję rozkładu na widoczną. Błąd w wierszu nr 4 999 999 nie zostawi więc miasta z rozkładem wgranym do połowy. Import musi dać się powtórzyć: jeśli worker padnie w trakcie, następna próba zaczyna od usunięcia wierszy tego zadania ze stagingu.

Zwróć planiście błędy z numerem wiersza i nazwą pliku, najlepiej wszystkie znalezione naraz (do rozsądnego limitu). Komunikat „import nieudany” zmusza go do zgadywania.

## Ćwiczenia

W obu zadaniach załóż, że każdy krok może zostać przerwany w połowie.

1. **Osierocone pliki po przerwanym uploadzie:** użytkownik poprosił o Presigned URL (w bazie powstał rekord `status = 'pending_upload'`), wgrał pół pliku lub zamknął kartę przeglądarki i nigdy nie wywołał `/complete`. Jak utrzymasz porządek w PostgreSQL i w buckecie S3/MinIO?
2. **Kiedy małe `BYTEA` w PostgreSQL bywa jednak dopuszczalne?** Podaj jeden kontrprzykład, w którym zapisanie małego binarnego obiektu (np. `< 4 KB`) bezpośrednio w tabeli PostgreSQL ma sens.

<details><summary>Rozwiązania referencyjne</summary>

1. Dwa mechanizmy, bo każdy sprząta co innego: (a) reguła *Lifecycle Policy* na buckecie S3/MinIO automatycznie usuwająca niedokończone *multipart uploads* po 24 godzinach, oraz (b) nocne zadanie w Go, które dla rekordów `status = 'pending_upload' AND created_at < now() - interval '24 hours'` usuwa ewentualny obiekt z S3 i kasuje porzucony rekord z bazy. Kolejność jest ważna: najpierw obiekt, potem rekord. Odwrotnie awaria w połowie zostawiłaby plik, o którym baza już nie wie.

   Zwróć uwagę, że zadanie łapie też trzeci przypadek: plik wgrał się w całości, ale `/complete` nie dotarło. Jeśli takie pliki są cenne, zamiast je kasować sprawdź obiekt przez `HEAD` i dokończ zmianę statusu.
2. Gdy obiekt jest mały (np. kilobajtowy zaszyfrowany klucz kopertowy DEK, mały podpis kryptograficzny lub miniaturowa ikona konta `< 4–8 KB`) **i** chcesz zapisać go w jednej transakcji i mieć w jednym backupie razem z wierszem (nie trzeba wtedy pilnować zgodności bazy z S3). Dla plików rzędu setek kilobajtów i megabajtów lepszy jest magazyn obiektowy.

   **DEK** (*data encryption key*) to klucz do szyfrowania danych, sam przechowywany w postaci zaszyfrowanej innym kluczem. Reguła „pliki poza bazą” wynika więc z rozmiaru i sposobu użycia, nie z tego, że dane są binarne.

</details>

## Ściągawka

| Zadanie | Wzorzec |
|---|---|
| Przechowywanie zdjęć, PDF-ów, paczek ZIP | Metadane w PostgreSQL + bajty w S3 / lokalnym magazynie zgodnym z S3 |
| Wgrywanie i pobieranie dużych plików | Krótkotrwały **Presigned URL** (ruch omija RAM backendu Go) |
| Import wsadowy milionów rekordów | `202 Accepted` → worker w tle → strumieniowy parser (`encoding/csv`) + `pgx.CopyFrom` do stagingu/`draft` |
| Ochrona przed XSS z wgranych plików | Losowe klucze UUID, osobny host/bucket, weryfikacja *magic bytes*, `X-Content-Type-Options: nosniff` |

## Podsumowanie

1. Oddzielaj transakcyjną bazę relacyjną od binarnego magazynu obiektowego (S3 / MinIO) — backupy bazy pozostaną mniejsze, a kontenery Go nie potrzebują pamięci na cudze pliki.
2. Używaj *Presigned URLs* do bezpośredniego transferu dużych plików między klientem a magazynem obiektowym.
3. Długie importy i eksporty realizuj asynchronicznie ze statusem zadania i strumieniowym przetwarzaniem o stałym zużyciu pamięci RAM (`O(1)` względem rozmiaru pliku).

<!-- nawigacja -->

---

**Poprzedni moduł:** [9. Wąskie gardła odczytu i zapisu (*read-heavy* vs *write-heavy*)](09-read-vs-write-heavy.md) · **Następny moduł:** [11. Pierwsze studium przypadku: skracacz linków](11-case-study-skracacz-linkow.md) · [Spis treści](../README.md#część-1-fundamenty-skala-i-api)
