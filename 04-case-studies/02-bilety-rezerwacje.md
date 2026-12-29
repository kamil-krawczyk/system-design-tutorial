---
id: "2"
title: "Case Study: System sprzedaży biletów i rezerwacji"
difficulty: "advanced"
section: "04-case-studies"
prerequisites:
  - "04-case-studies/01-sip-real-time.md"
---

# 2. Case Study: System sprzedaży biletów i rezerwacji

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [1. Case Study: System Informacji Pasażerskiej (SIP) real-time](01-sip-real-time.md)
- **Cele nauki:**
  1. Zaprojektować system sprzedaży i rezerwacji konkretnych miejsc (pociągi dalekobieżne / autobusy ekspresowe), który **nie sprzeda tego samego miejsca dwa razy (`CP`, `RPO = 0`)**, także wtedy, gdy tysiące osób naraz walczą o bilety na święta.
  2. Przeprowadzić dwuetapowy proces: **tymczasowa blokada z TTL (`HELD`) → zewnętrzna płatność poza transakcją SQL → idempotentny webhook / Saga**.
  3. Zabezpieczyć bilety kodem **QR podpisanym asymetrycznie (`Ed25519`)** do kontroli offline.

---

Tablica odjazdów z modułu 1 mogła przez chwilę pokazywać nieaktualne dane (`AP`). Przy sprzedaży miejsc i pieniądzach potrzebne są **`CP` i `RPO = 0`**: nie wolno sprzedać fotela `Wagon 3, Miejsce 14A` dwóm pasażerom ani pobrać pieniędzy z karty bez wydania biletu (lub automatycznego zwrotu). `CP` pochodzi z twierdzenia CAP i znaczy, że gdy części systemu tracą ze sobą łączność, lepiej odmówić sprzedaży niż sprzedać na niepewnych danych. `RPO = 0` to zakaz utraty choćby jednej zatwierdzonej wpłaty. Stąd **synchroniczny Standby**: `COMMIT` wraca dopiero wtedy, gdy zmianę ma już druga maszyna.

Trudność ma dwa źródła. Wielu kupujących chce jednocześnie tego samego, a płatność odbywa się poza twoim systemem, trwa od kilku sekund do kilku minut i potrafi zwrócić odpowiedź z opóźnieniem. Nie możesz więc objąć wyboru miejsca i pobrania pieniędzy jedną transakcją. Potrzebny jest stan pośredni, który pamięta, że ktoś właśnie płaci.

Kod, który najpierw sprawdza, czy miejsce jest wolne, a potem je zajmuje, przejdzie wszystkie testy wykonywane przez jedną osobę. Przy otwarciu sprzedaży dwie osoby odczytają „wolne” w tej samej chwili i obie dostaną bilet. Błąd wyjdzie dopiero w wagonie. W tym module po kolei usuwamy takie sytuacje: atomowym zapisem w bazie, stanem pośrednim na czas płatności i obsługą wiadomości od operatora, które przychodzą za późno albo dwa razy. Na końcu jest kontrola biletu w pojeździe bez zasięgu.

## 1. Krok 1 i 2: Wymagania, NFR i skala szczytu

- **Funkcje:** (1) podgląd wolnych miejsc na kursie, (2) blokada wybranych miejsc na **10 minut** na czas płatności BLIK/kartą, (3) płatność przez zewnętrznego operatora, (4) wystawienie biletu z kodem QR do kontroli w pojeździe oraz faktury PDF.
- **NFR:** **żadnych podwójnych rezerwacji**; **`RPO = 0`** dla zatwierdzonych wpłat (PostgreSQL Primary + synchroniczny Standby); `SLO 99,95%`; odporność na podwójne kliknięcia i zagubione webhooki płatnicze.
- **Skala:** na co dzień `30 TPS` zakupów, ale w momencie otwarcia sprzedaży biletów na Święta o godz. `08:00` — **`15 000 RPS` podglądu wolnych miejsc** i **`500 równoległych prób kliknięcia tych samych najtańszych miejsc`**.

**TPS** to transakcje na sekundę, a **PSP** (*payment service provider*) to operator płatności. Zwróć uwagę na dysproporcję: tysiące odczytów i setki prób naraz, ale o **te same** wiersze. Problemem nie jest więc łączna przepustowość bazy, tylko kolejka do kilku wierszy. Dlatego transakcja blokująca miejsce musi być krótka.

Liczby rozdzielają system na dwie ścieżki. Podgląd miejsc to `15 000 RPS` wobec `30` zakupów na sekundę na co dzień, czyli pięćset razy więcej, i może być odrobinę nieaktualny, więc obsłuży go cache. Zakup musi być ścisły, ale jest go mało, więc poradzi sobie jedna baza. Sharding albo kolejka wszystkich zamówień dołożyłyby pracy, a nie przyspieszyłyby wyścigu o to samo miejsce.

Synchroniczny Standby ma swoją cenę: każdy `COMMIT` czeka na drugą maszynę, a gdy ta przestaje odpowiadać, zapisy stają. Dlatego przy `RPO = 0` potrzeba zwykle co najmniej dwóch kandydatów na synchroniczny Standby.

## 2. Krok 3 i 4: Model danych (gwarancja braku podwójnej rezerwacji w SQL!) i przepływ Sagi

Klucz w Redisie może zniknąć przy awarii, więc **sam nie gwarantuje**, że miejsce nie zostanie sprzedane dwa razy. O tym, kto dostał miejsce, decyduje PostgreSQL: każde miejsce to jeden wiersz z kluczem głównym, a stan zmienia się w nim atomowo.

```sql
CREATE TABLE ticketing.miejsca_kursu (
    kurs_id         bigint NOT NULL,
    wagon_nr        smallint NOT NULL,
    miejsce_kod     text NOT NULL,
    status          text NOT NULL CHECK (status IN ('FREE', 'HELD', 'SOLD')),
    rezerwacja_id   uuid,
    zablokowano_do  timestamptz,
    wersja          integer NOT NULL DEFAULT 1,
    PRIMARY KEY (kurs_id, wagon_nr, miejsce_kod)
);
```

Wyścig 500 osób o miejsce `14A` rozstrzyga jeden `UPDATE`. Pierwszy blokuje wiersz, pozostałe czekają. Gdy pierwsza transakcja się zatwierdzi, PostgreSQL sprawdza `WHERE` ponownie na nowej wersji wiersza i warunek nie jest już spełniony. Jedna osoba dostaje miejsce, a 499 widzi `UPDATE 0`, czyli odpowiedź `409 Seat Already Taken`:

```sql
-- Atomowe przejęcie miejsca (wolnego LUB z wygasłą już blokadą 10-minutową!):
UPDATE ticketing.miejsca_kursu
SET status         = 'HELD',
    rezerwacja_id  = $1,
    zablokowano_do = now() + INTERVAL '10 minutes',
    wersja         = wersja + 1
WHERE kurs_id = $2 AND wagon_nr = $3 AND miejsce_kod = $4
  AND (status = 'FREE' OR (status = 'HELD' AND zablokowano_do < now()))
RETURNING wersja;
```

Druga część `WHERE` pozwala od razu przejąć miejsce z wygasłą blokadą. Poprawność nie zależy więc od tego, czy worker sprzątający zdążył zmienić status.

### Kompletny przepływ rezerwacji i płatności (bez trzymania transakcji SQL podczas HTTP!)

```mermaid
sequenceDiagram
    participant U as Pasażer (Web/Mobile)
    participant API as Serwis Biletów (Go)
    participant PG as PostgreSQL (Sync Standby)
    participant PSP as Operator Płatności (BLIK/Karta)
    participant W as Worker Outbox / PDF

    U->>API: 1. POST /reservations (Idempotency-Key, kurs, miejsce 14A)
    API->>PG: 2. Krótki TX (2 ms): UPDATE miejsce -> HELD (10 min) + INSERT rezerwacja
    API->>PSP: 3. POZA TX SQL! Utwórz sesję płatności (Idempotency-Key = rezerwacja_id)
    PSP-->>API: URL / kod płatności
    API-->>U: 201 Created (masz 10:00 na opłacenie)

    PSP->>API: 4. Webhook POST /webhooks/psp (podpis HMAC + payment_succeeded)
    API->>PG: 5. TX: INSERT payment_id (UNIQUE), potem HELD -> SOLD + INSERT bilet + INSERT outbox('WystawPDF')
    PG-->>W: 6. NOTIFY outbox -> generuje kod QR (Ed25519) + PDF do MinIO + e-mail
```

Kroki 1–3 trwają krótko po twojej stronie, a krok 4 przychodzi, kiedy zechce operator. **Webhook** to żądanie HTTP, którym operator sam informuje cię o wyniku. Zanim mu uwierzysz, sprawdź podpis HMAC, a także kwotę i walutę. Jeśli proces padnie między krokiem 2 a 3, miejsce po prostu zwolni się po 10 minutach. Ten czas jest kompromisem: dłuższy daje spokój płacącym, krótszy szybciej oddaje miejsca porzucone.

Dwie prostsze drogi mają wyraźne koszty. Transakcja otwarta na całe 10 minut płatności zajmowałaby połączenie z bazą dla każdej płacącej osoby, a PostgreSQL ma ich domyślnie `100`. Z kolei pobranie pieniędzy przed przydzieleniem miejsca oznaczałoby masowe zwroty, gdy przy wyprzedaży kilkaset osób zapłaci za ten sam fotel. Stan `HELD` rozwiązuje oba problemy: rezerwuje miejsce bez trzymania transakcji i daje czas na płatność.

## 3. Krok 5: Deep Dive — trudny wyścig brzegowy i bilety QR offline (`Ed25519`)

1. **Webhook, który przychodzi po wygaśnięciu blokady.**
   Pasażer zatwierdził kod BLIK w `9:59`, bank przetwarzał go powoli, o `10:01` miejsce `14A` wygasło i kupił je już **inny pasażer B**, a o `10:02` przychodzi z bramki płatniczej webhook: *„Pasażer A zapłacił 85 zł”*.
   - Transakcja z kroku 5, po zapisaniu `payment_id`, próbuje zmienić `WHERE rezerwacja_id = $A AND status = 'HELD'`. Dostaje `0 rows` (bo fotel ma już `rezerwacja_id = $B` i `status = 'SOLD'`). W tej samej transakcji zapisuje więc zdarzenie kompensujące Sagi do `outbox`: **`ZlecAutomatycznyZwrotPieniedzy(rezerwacja_id = $A)`** + powiadomienie do Pasażera A. Wpłata nie ginie, a miejsce nie zostaje wydane dwa razy.
   - **Powtórzony webhook.** Operatorzy wysyłają to samo powiadomienie więcej niż raz. Przy drugim miejsce ma już `status = 'SOLD'`, więc sam warunek `status = 'HELD'` dałby `0 rows` i kod **zwróciłby pieniądze za ważny bilet**. Dlatego krok 5 zaczyna się od zapisania płatności w tabeli z kluczem głównym na `payment_id`:

     ```sql
     INSERT INTO ticketing.platnosci (payment_id, rezerwacja_id, kwota_grosze)
     VALUES ($1, $2, $3)
     ON CONFLICT (payment_id) DO NOTHING;
     ```

     `INSERT 0 0` oznacza powtórkę: zakończ transakcję i odpowiedz `200`, niczego nie zmieniając. Po `INSERT 0 1` wykonaj `UPDATE` miejsca. Jeśli zmieni `0 rows`, zwrot jest zasadny, bo miejsce przepadło albo pasażer zapłacił za tę samą rezerwację drugi raz.
   - Takich przypadków będzie mniej, jeśli ustawisz u operatora termin płatności krótszy niż blokada, np. 8 minut przy blokadzie na 10.
2. **`15 000 RPS` podglądu mapy wagonu:**
   Mapa wolnych/zajętych foteli wagonu jest buforowana w Redisie / RAM z `TTL = 2 s` (`singleflight`) i inwalidowana przy zmianie miejsca — mapa może przez chwilę pokazywać zajęte miejsce jako wolne. Nie szkodzi to, bo o przydziale decyduje `UPDATE` w PostgreSQL; interfejs musi tylko obsłużyć odpowiedź `409`.
3. **Kontrola biletu bez internetu (`Ed25519` w kodzie QR):**
   Kod QR na bilecie nie zawiera samego `bilet_id` (który wymagałby zapytania online do bazy), lecz mały binarny ładunek CBOR/Protobuf (`bilet_id`, `kurs_id`, `data`, `miejsce`, `ulga`) **podpisany kluczem prywatnym `Ed25519` serwera biletowego** (`64 bajty` podpisu). Terminal kontrolerski ma tylko **klucz publiczny `Ed25519`**: sprawdzi nim bilet bez łączności, ale nie wystawi nowego, nawet jeśli zostanie skradziony. Listę biletów zwróconych pobiera, gdy ma zasięg. Podpis potwierdza, że bilet jest prawdziwy, ale nie że pokazano go raz: zrzut ekranu ma ten sam podpis. Przy miejscówkach pomaga zapisywanie sprawdzonych `bilet_id` w terminalu i porównywanie ich po odzyskaniu łączności. Do ładunku dodaj też identyfikator klucza, żeby dało się go wymienić.

Kod QR z samym numerem biletu wymagałby zapytania do serwera przy każdej kontroli, a w tunelu lub za miastem kontroler nie miałby jak go wysłać. Podpis wspólnym sekretem (HMAC) też działałby bez sieci, ale wtedy każdy terminal znałby klucz pozwalający wystawiać bilety. Para kluczy rozdziela te dwie rzeczy: serwer podpisuje, terminal tylko sprawdza.

## Ćwiczenia

W obu zadaniach załóż, że wszystko dzieje się w najgorszym możliwym momencie.

1. **Kolejność blokowania 4 miejsc dla rodziny:** rodzina rezerwuje w jednym zamówieniu 4 sąsiednie miejsca: `14B, 14A, 14D, 14C`, a w tej samej chwili ktoś inny wybrał `14C, 14B`. Co musisz zrobić w kodzie Go przed wysłaniem blokady tych miejsc do PostgreSQL, żeby wykluczyć deadlock `40P01`?
2. **Zaginiony webhook od operatora płatności:** przez awarię sieci zewnętrzny operator PSP nie dostarczył webhooka przez 8 minut, mimo że pasażer zapłacił w 30. sekundzie i patrzy na ekran „Oczekiwanie na potwierdzenie płatności…”. Jaki mechanizm zapasowy domknie transakcję zanim minie 10-minutowy TTL?

<details><summary>Rozwiązania referencyjne</summary>

1. Wszystkie transakcje muszą blokować miejsca w tej samej kolejności: `14A → 14B → 14C → 14D`. Posortowanie listy w Go wystarczy, jeśli przejmujesz miejsca osobnymi zapytaniami, jedno po drugim. Jeden `UPDATE ... WHERE ... IN (...)` nie gwarantuje kolejności blokad, nawet dla posortowanej listy. Wykonaj wtedy najpierw `SELECT ... ORDER BY wagon_nr, miejsce_kod FOR UPDATE`, a `UPDATE` potem, w tej samej transakcji. Sprawdź, że przejęto `4` wiersze; jeśli mniej, zrób `ROLLBACK` i zwróć informację, które miejsce jest zajęte. Ponowienie po `40P01` i tak warto mieć.

   **Deadlock** to sytuacja, w której dwie transakcje czekają na blokady trzymane przez siebie nawzajem. PostgreSQL przerywa wtedy jedną z nich błędem `40P01`. Wspólna kolejność sprawia, że druga transakcja czeka już na pierwszym miejscu i nie trzyma niczego, czego pierwsza mogłaby potrzebować.

2. Webhook nie może być jedynym źródłem informacji o płatności. Worker uzgadniający (*Reconciliation Worker*) w Go odpytuje API operatora płatności (`GET /payments/{id}`) dla rezerwacji w stanie `HELD` starszych niż np. 45 sekund (oraz obowiązkowo na chwilę przed wygaśnięciem 10-minutowego TTL, zanim zwolni miejsce dla innych).

   Worker i webhook mogą zadziałać jednocześnie, więc oba muszą przejść przez tę samą idempotentną ścieżkę z kluczem `payment_id`. Ograniczaj tempo odpytywania, żeby awaria po stronie operatora nie skończyła się wyczerpaniem limitu jego API.

</details>

## Ściągawka

| Problem w sprzedaży biletów | Rozwiązanie |
|---|---|
| Wyścig 500 osób o 1 miejsce | Atomowy `UPDATE ... WHERE status = 'FREE' OR zablokowano_do < now()` w PostgreSQL (`CP`) |
| Płatność trwa minuty | Stan przejściowy `HELD` z TTL 10 min; **bez otwartej transakcji SQL podczas wywołania operatora** |
| Podwójne kliknięcie „Zapłać” | `Idempotency-Key` od klienta aż do API operatora płatności |
| Wpłata zatwierdzona po wygaśnięciu TTL | Kompensacja Sagi przez Outbox: automatyczny zwrot + powiadomienie (po odfiltrowaniu powtórzonych webhooków) |
| Kontrola biletu bez zasięgu GSM | Kod QR z ładunkiem podpisanym kluczem asymetrycznym **`Ed25519`** |

## Podsumowanie

1. W systemach rezerwacyjnych i finansowych o przydziale zasobu musi decydować transakcyjna baza danych z replikacją synchroniczną (`RPO = 0`), a cache służy tylko do podglądu.
2. Zaplanuj obsługę *płatności, która przyszła po wygaśnięciu rezerwacji* (automatyczny zwrot), oraz webhooka, który przyszedł dwa razy.
3. Podpis cyfrowy `Ed25519` wewnątrz kodu QR pozwala kontrolować bilety bez sieci (`AP`), choć sama sprzedaż wymaga łączności (`CP`).

<!-- nawigacja -->

---

**Poprzedni moduł:** [1. Case Study: System Informacji Pasażerskiej (SIP) real-time](01-sip-real-time.md) · **Następny moduł:** [3. Case Study: System powiadomień i alertów pasażerskich](03-powiadomienia-alerty.md) · [Spis treści](../README.md#część-4-case-studies)
