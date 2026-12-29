---
id: "11"
title: "ADR i dokumenty RFC"
difficulty: "intermediate"
section: "03-architektura"
prerequisites:
  - "03-architektura/10-model-c4.md"
---

# 11. ADR i dokumenty RFC

## Informacje o module

- **Poziom trudności:** intermediate
- **Wymagania wstępne:** [10. Wizualizacja architektury: model C4](10-model-c4.md)
- **Cele nauki:**
  1. Pisać zwięzłe, jednostronicowe **ADR (*Architecture Decision Records*)**, dzięki którym nie trzeba co pół roku powtarzać tych samych dyskusji.
  2. Odróżniać dokument **RFC (*Request For Comments*)** służący do zebrania opinii *przed* budową dużej zmiany od zatwierdzonego **ADR** dokumentującego konkretną decyzję i jej *trade-offy*.
  3. Korzystać z gotowego szablonu ADR w Markdownie.

---

W projekcie jest nietypowe rozwiązanie i nikt nie wie, skąd się wzięło, bo autor już tu nie pracuje. Zespół je upraszcza, a po wdrożeniu odkrywa wymóg prawny albo sprzętowy, z którego wynikało.

Kod źródłowy mówi **JAK** system działa dzisiaj, ale nie mówi **DLACZEGO odrzucono dwie pozornie prostsze opcje**. Do tego służą pliki **ADR**.

Koszt jest mały, jeśli zapis powstaje od razu, gdy argumenty są świeże. Odtwarzanie ich po roku bywa zgadywaniem. ADR nie zastępuje rozmowy ani dokumentacji systemu. Utrwala jeden moment: co było wiadomo, jakie były opcje i dlaczego wybrano tę.

Bez takiego zapisu ta sama dyskusja wraca co kilka miesięcy, a osoba nowa w projekcie może tylko zgadywać, co jest przemyślanym ograniczeniem, a co przypadkiem. Moduł rozróżnia dwa dokumenty: dłuższy, który zbiera uwagi przed rozpoczęciem pracy, i jednostronicowy, który utrwala jedną decyzję po jej podjęciu. Dostaniesz też wypełniony przykład z warunkiem, przy którym decyzję trzeba przejrzeć ponownie.

## 1. Czym różni się RFC od ADR?

- **RFC (*Request For Comments* / *Design Doc*, 2–5 stron):** powstaje **przed rozpoczęciem prac** nad nowym dużym modułem lub przekrojową zmianą. Opisuje problem biznesowy, szacunki NFR, proponowany diagram C2, zmiany w API/bazie, plan wdrożenia/migracji oraz **otwarte pytania**. Zespół komentuje RFC asynchronicznie w pull requeście przez 2–3 dni (spotkanie jest potrzebne tylko w spornych sprawach).
- **ADR (*Architecture Decision Record*, 1 strona w `docs/adr/0012-...md`):** krótki zapis **jednej konkretnej decyzji architektonicznej** (np. *„Wybór NATS JetStream zamiast Kafki dla telemetrii on-prem”*, *„Zastosowanie Row-Level Security do izolacji przewoźników”*).
  - **ADR-ów nie kasujemy ani nie zmieniamy po zatwierdzeniu.** Jeśli za dwa lata skala wzrośnie 20-krotnie i zespół zmieni zdanie, stary `ADR-0012` zmienia tylko status na `Superseded by ADR-0034`, a nowy `ADR-0034` wyjaśnia, jakie założenia z `0012` przestały obowiązywać.

**NFR** (*non-functional requirements*) to wymagania o tym, jak system ma działać: wydajność, dostępność, bezpieczeństwo, koszt. **Trade-off** to wymiana, w której zysk w jednym miejscu kosztuje w innym. Status `Proposed` oznacza decyzję w dyskusji, `Accepted` obowiązującą, a `Superseded` zastąpioną nowszą. Jeśli w RFC zapadło rozstrzygnięcie, przenieś je do ADR, bo do długiego wątku z komentarzami nikt nie wróci.

Nie każda zmiana potrzebuje któregoś z tych dokumentów. Zapytaj, ile kosztowałoby odwrócenie decyzji i czy dotyka więcej niż jednego zespołu lub modułu. Im drożej i szerzej, tym bardziej warto pisać.

## 2. Gotowy, wzorcowy szablon ADR (przykład z domeny SIP)

Dobry ADR mieści się na jednym ekranie i zawiera także **wady wybranej opcji** (pozycja *Negatywne* w sekcji 4):

```markdown
# ADR-0007: Silnik kolejki zadań w tle dla wysyłki powiadomień i eksportów GTFS

- **Status:** Accepted
- **Data:** 2026-12-20
- **Autorzy:** Tech Lead, Zespół Backend SIP

## 1. Kontekst i ograniczenia
System SIP musi niezawodnie (at-least-once) wykonywać ok. 150 zadań na minutę
(w szczycie do 1 000/min): wysyłka komunikatów na tablice, e-maile oraz nocna
generacja paczek GTFS. Zespół liczy 5 deweloperów Go. System wdrażamy zarówno
w naszym środowisku, jak i on-prem na pojedynczym serwerze Linux u klientów
miejskich (Podman + Quadlet, budżet RAM na cały stos <= 8 GB).

## 2. Rozważane opcje
1. **Opcja A: PostgreSQL 17 (`sip.outbox` / `jobs` + `FOR UPDATE SKIP LOCKED` + `NOTIFY`)**
   - (+) Zero nowych procesów do utrzymania i backupu on-prem; atomowy zapis
     zadania w tej samej transakcji ACID co zmiana biznesowa!
   - (-) Górny sufit przepustowości przy ok. kilku tysiącach zadań na sekundę;
     wymaga pilnowania `autovacuum` na tabeli kolejki.
2. **Opcja B: Apache Kafka**
   - (+) Ogromna przepustowość i wielodniowy replay strumieni.
   - (-) Nieproporcjonalnie wysoki narzut RAM i złożoności operacyjnej dla
     wdrożeń single-host on-prem i wolumenu 1 000 zadań/min.
3. **Opcja C: Redis Lists / Streams (bez trwałego Outboxa w PG)**
   - (+) Bardzo niska latencja.
   - (-) Problem Dual Write między PostgreSQL a Redisem oraz ryzyko utraty zadań
     przy awarii węzła Redis.

## 3. Decyzja
Wybieramy **Opcję A (PostgreSQL `FOR UPDATE SKIP LOCKED` + `LISTEN/NOTIFY`)**
ukrytą za wąskim interfejsem Go `JobQueue`.

## 4. Konsekwencje i warunki rewizji decyzji
- **Pozytywne:** utrzymujemy prosty stos wdrożeniowy on-prem (tylko Go + PG + Caddy)
  i gwarantujemy 100% spójności transakcyjnej z domeną.
- **Negatywne / Akcje wymagane:** musimy ustawić na tabeli `sip.outbox` agresywny
  `autovacuum_vacuum_scale_factor = 0.02`, indeks częściowy `WHERE wyslano_o IS NULL`
  oraz codzienną retencję przetworzonych wpisów starszych niż 7 dni.
- **Kiedy wrócimy do tej decyzji:** jeśli wolumen zadań przekroczy trwale
  `1 500 zadań/s` lub pojawi się potrzeba wielokonsumentowego strumienia GPS
  (wówczas kolejnym kandydatem jest lekki `NATS JetStream`).
```

W przykładzie pojawiają się skróty: **GTFS** to standardowy format rozkładów jazdy, **Dual Write** to zapis do dwóch systemów bez wspólnej transakcji, a `autovacuum` sprząta w PostgreSQL martwe wersje wierszy, których tabela kolejki produkuje dużo. Liczby w przykładzie pokazują, jak konkretny ma być kontekst, i nie są gotowymi progami dla twojego systemu.

Pozostałe nazwy z porównania opcji: `FOR UPDATE SKIP LOCKED` pozwala wielu workerom pobierać z jednej tabeli różne zadania bez czekania na siebie, a `LISTEN`/`NOTIFY` budzi je, gdy pojawi się nowe. **At-least-once** znaczy, że zadanie zostanie wykonane co najmniej raz, czasem dwa, więc jego skutek musi być odporny na powtórzenie. **Replay** to ponowne odczytanie starych wiadomości, które Kafka przechowuje także po ich obsłużeniu.

Ostatni punkt, **„Kiedy wrócimy do tej decyzji”**, ogranicza spory typu *„a co, jeśli za 4 lata będziemy mieli milion RPS?”*. Próg jest zapisany, więc do tematu wraca się po jego przekroczeniu. Działa to tylko wtedy, gdy ktoś tę metrykę mierzy: dodaj ją do dashboardu.

## Ćwiczenia

W obu zadaniach wyobraź sobie czytelnika, który dołączy do zespołu za rok.

1. **Kiedy pisać ADR, a kiedy nie?** Spośród czterech zmian wybierz dwie, które **zasługują na ADR**, i dwie, dla których ADR byłby zbędny: (a) zmiana nazwy prywatnej funkcji pomocniczej w pakiecie, (b) decyzja o trzymaniu grafu przesiadek RAPTOR w pamięci RAM procesu Go zamiast liczenia go w SQL, (c) aktualizacja Go z `1.27.3` na `1.27.4`, (d) wybór strategii uwierzytelniania ciasteczkami `HttpOnly` zamiast `Bearer JWT` w `localStorage` dla panelu Angular.
2. **Kompletność ADR-a:** przeglądasz projekt ADR napisany przez członka zespołu, w którym w sekcji *Rozważane opcje* jest tylko jedna opcja, a w sekcji *Konsekwencje* wypisano tylko 6 zalet. O jakie dwa uzupełnienia poprosisz autora przed zatwierdzeniem?

<details><summary>Rozwiązania referencyjne</summary>

1. **Zasługują na ADR: (b) oraz (d)** — obie to decyzje przekrojowe z istotnymi kompromisami (zużycie RAM i sposób przeładowania grafu przy aktualizacji rozkładu; model bezpieczeństwa CSRF/XSS i topologia reverse proxy), o które każdy nowy członek zespołu zapyta za pół roku. Zmiany **(a)** i **(c)** wystarczy opisać w commicie.

   Aktualizacja wersji głównej języka lub bazy mogłaby już wymagać ADR albo planu, jeśli zmienia zachowanie lub wiąże zespół na dłużej. O tym decydują skutki, a nie rodzaj zmiany.

2. Poprosisz o: (a) dopisanie co najmniej jednej realnej, rozważanej alternatywy wraz z powodem, dlaczego w waszym kontekście przegrała (decyzja bez alternatywy nie dokumentuje wyboru), oraz (b) wypisanie kosztów, ryzyk i obowiązków operacyjnych wybranej opcji (jeśli koszt nie jest zapisany, zespół najpewniej się na niego nie przygotował).

   Możesz też zapytać, co musiałoby być prawdą, żeby wygrała inna opcja. Odpowiedź często staje się gotowym warunkiem rewizji decyzji.

</details>

## Ściągawka

| Dokument | Kiedy powstaje | Długość i forma | Główne pytanie |
|---|---|---|---|
| **RFC (*Design Doc*)** | Przed startem większej inicjatywy / epiku | 2–5 stron Markdown + diagram C2/sekwencji w PR | *„Jak zamierzamy rozwiązać ten problem i jakie ryzyka widzicie?”* |
| **ADR** | W chwili podjęcia istotnej decyzji architektonicznej | **1 strona** w `docs/adr/NNNN-tytul.md` | *„Co wybraliśmy, jakie opcje odrzuciliśmy, jakim kosztem i do jakiej skali?”* |

## Podsumowanie

1. Załóż w repozytorium katalog `docs/adr/`. Kilka jednostronicowych plików wyjaśni nowej osobie, a po roku także tobie, dlaczego system wygląda tak, a nie inaczej.
2. Dobry ADR zawiera co najmniej 2 realne opcje, jawnie nazwane koszty wybranego wariantu oraz warunek brzegowy, przy którym decyzję należy zrewidować.
3. Przed dużymi zmianami zbieraj uwagi zespołu asynchronicznie w krótkim dokumencie **RFC** z diagramem Mermaid C2.

<!-- nawigacja -->

---

**Poprzedni moduł:** [10. Wizualizacja architektury: model C4](10-model-c4.md) · **Następny moduł:** [12. Prowadzenie przeglądów architektury (*Architecture Review*)](12-architecture-review.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
