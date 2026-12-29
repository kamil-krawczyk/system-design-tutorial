---
id: "5"
title: "Modularny monolit vs mikroserwisy (prawo Conwaya)"
difficulty: "advanced"
section: "03-architektura"
prerequisites:
  - "03-architektura/04-koszty-tco-finops.md"
---

# 5. Modularny monolit vs mikroserwisy (prawo Conwaya)

## Informacje o module

- **Poziom trudności:** advanced
- **Wymagania wstępne:** [4. Koszty, TCO, FinOps i prostota operacyjna](04-koszty-tco-finops.md)
- **Cele nauki:**
  1. Odróżniać trzy różne rzeczy: **monolit-spaghetti (*Big Ball of Mud*)**, **dobrze zaprojektowany Modularny Monolit** oraz **Mikroserwisy**.
  2. Rozpoznawać **Rozproszony Monolit (*Distributed Monolith*)** i go unikać.
  3. Wykorzystywać **Prawo Conwaya** do dopasowania architektury oprogramowania do struktury zespołów i wiedzieć, *kiedy* wydzielić osobny serwis.

---

„Monolit” bywa rozumiany jako bałagan bez granic, a „mikroserwisy” jako porządek. To dwie różne sprawy: jedno mówi, ile części wdrażasz osobno, drugie, jak podzielony jest kod. **Jeśli zależności między pakietami w jednym repozytorium są splątane, po rozbiciu na 15 serwisów zostaną takie same, tylko każde wywołanie przejdzie przez sieć.** Będzie wolniejsze, może się nie udać i trudniej je prześledzić.

**Monolit** to aplikacja wdrażana w całości jako jedna jednostka. **Mikroserwisy** to wiele małych usług, z których każdą wdraża się osobno i która ma własne dane. ***Big Ball of Mud*** to kod bez rozpoznawalnej struktury, w którym wszystko zależy od wszystkiego. Pierwsze dwa pojęcia opisują wdrażanie, trzecie jakość podziału, więc da się je łączyć dowolnie.

Wybór ma długie skutki. Zbyt wczesny podział na serwisy spowalnia mały zespół przez lata, a granice poprowadzone w złym miejscu trudno potem przesunąć, bo za każdą stoi osobne repozytorium, baza i kontrakt. Moduł porównuje trzy układy, pokazuje, jak budowa zespołów odbija się w budowie systemu, i podaje konkretne powody, przy których wydzielenie serwisu się opłaca. Jeśli żaden nie zachodzi, domyślną odpowiedzią jest jedna aplikacja z twardymi granicami w środku.

## 1. Trzy architektury: Spaghetti vs Modularny Monolit vs Mikroserwisy

```mermaid
flowchart TB
    subgraph MOD["1. Modularny Monolit w Go (1 proces wdrożeniowy, twarde granice!)"]
        M1["Moduł: Rozkłady<br/>(internal/schedules)<br/>własny schemat: schedules"] -- "jawny interfejs Go /<br/>wewnętrzne zdarzenie" --> M2["Moduł: Tablice<br/>(internal/boards)<br/>własny schemat: boards"]
        M3["Moduł: Bilety<br/>(internal/ticketing)<br/>własny schemat: ticketing"]
    end
    subgraph BAD["2. ANTYWZORZEC: Rozproszony Monolit (najgorsze z obu światów!)"]
        S1["Serwis A"] <-->|"synchroniczny łańcuch RPC<br/>+ wspólny deploy!"| S2["Serwis B"]
        S1 & S2 -->|"czytają i piszą te same tabele!"| SHARED[("Jedna wspólna plątanina tabel")]
    end
```

**Modularny Monolit** ma dwie cechy (w **Go** pomagają szybka kompilacja i katalogi `internal/`):
1. **Jeden artefakt wdrożeniowy** (np. jedna 15-megabajtowa binarka Go uruchamiana w kilku bezstanowych replikach za Load Balancerem) — brak opóźnień sieciowych między modułami, jedno wdrożenie, zwykłe transakcje ACID i jeden profil `pprof`. Cena: wyciek pamięci w jednym module zatrzymuje wszystkie, a każda zmiana wymaga wdrożenia całości.
2. **Granice w kodzie i danych:** moduł `ticketing` **nie może** zaimportować wewnętrznych struktur SQL modułu `schedules` ani wykonać `JOIN` bezpośrednio do jego tabel (każdy moduł ma osobny schemat PostgreSQL: `schedules.*`, `ticketing.*`, `boards.*` i komunikuje się z sąsiadem wyłącznie przez wąski, jawny kontrakt Go lub zdarzenia Outbox). Pilnuje tego linter i osobne role bazodanowe, a nie sama umowa. Raport łączący dane z kilku modułów wymaga wtedy osobnego modelu odczytu.

Katalog `internal/` to mechanizm samego języka: kompilator nie pozwoli zaimportować pakietu spod `internal/` spoza drzewa, w którym ten katalog leży. Aby chronił moduły przed sobą nawzajem, każdy moduł potrzebuje własnego, np. `internal/ticketing/internal/store`. **Schemat** w PostgreSQL to osobna przestrzeń nazw w jednej bazie, której można nadać odrębne uprawnienia.

Trzeci układ z diagramu, rozproszony monolit, rzadko ktoś projektuje celowo. Powstaje, gdy kod rozcina się na usługi bez rozcięcia danych: serwisy nadal czytają te same tabele i muszą być wdrażane razem. Rozpoznasz go po tym, że zmiana jednej funkcji wymaga uzgodnionego wydania kilku usług.

## 2. Prawo Conwaya — mikroserwisy rozwiązują problem organizacyjny, nie kodowy!

Melvin Conway zauważył pod koniec lat 60., że **organizacje tworzą systemy, których budowa odwzorowuje ich strukturę komunikacji**. Jeśli trzy zespoły rzadko ze sobą rozmawiają, powstaną trzy części z wyraźnym interfejsem między nimi, niezależnie od tego, co jest na diagramie.

Dzieje się tak dlatego, że interfejs między dwiema częściami trzeba uzgodnić, a ludzie uzgadniają go tak, jak się ze sobą komunikują. Można to wykorzystać w drugą stronę (*Inverse Conway Maneuver*): najpierw ułożyć zespoły zgodnie z architekturą, którą chce się uzyskać. Liczby osób poniżej traktuj orientacyjnie.

- Jeśli masz **jeden lub dwa zespoły (4–14 osób)** pracujące nad jednym produktem — **zacznij od Modularnego Monolitu.** Zespół nie traci czasu na uzgadnianie czterech repozytoriów, mTLS między 12 usługami i *Sagi* (ciągu lokalnych transakcji z operacjami cofającymi) tam, gdzie wystarczy zwykły `COMMIT`.
- **Kiedy wydzielić osobny serwis?** Gdy pojawia się co najmniej jeden z **czterech powodów**:
  1. **Skala organizacyjna (wiele autonomicznych zespołów, np. 30–100+ osób):** zespół Biletów chce wdrażać zmiany 5 razy dziennie niezależnie od cyklu wydawniczego zespołu Rozkładów.
  2. **Odmienny profil skalowania zasobów lub protokołu:** np. lekki `Ingest GPS` odbierający ciągły strumień binarny UDP/TCP z 3 000 autobusów albo proces zajmujący 16 rdzeni CPU na obliczenia algorytmem RAPTOR (wyszukiwanie połączeń w rozkładach jazdy) — wydzielasz *tylko ten jeden komponent*, żeby nie skalować ani nie zagłodzić reszty systemu.
  3. **Granica bezpieczeństwa / izolacji awarii (*Blast Radius*):** moduł przechowujący wrażliwe tokeny płatnicze w odizolowanej podsieci PCI-DSS.
  4. **Inny język / ekosystem technologiczny:** np. cały backend jest w Go, ale jeden wyspecjalizowany worker ML działa w Pythonie/C++.

> **W produkcji (ewolucja *Monolith First*):** zaczynając od **Modularnego Monolitu** z osobnymi schematami SQL per moduł, możesz później wydzielić `Silnik ETA` do osobnego kontenera bez rozplątywania zależności. Nie jest to samo przeniesienie katalogu `internal/eta`: wywołanie funkcji staje się wywołaniem przez sieć, więc dochodzą timeouty, ponowienia i idempotencja, a wspólną transakcję trzeba zastąpić Outboxem. **Outbox** to tabela, do której zapisujesz zdarzenie w tej samej transakcji co zmianę danych, a osobny proces wysyła je potem dalej, więc nie zginie ono po awarii między zapisem a wysłaniem. **Idempotencja** znaczy, że powtórzone żądanie daje ten sam skutek co pojedyncze. Bez niej ponowienie po timeoucie mogłoby np. dwa razy pobrać opłatę.

Mikroserwisy mają też stały koszt wejścia: osobne potoki wdrożeń, śledzenie rozproszone, wersjonowane kontrakty i ktoś, kto utrzymuje platformę. Żaden z czterech powodów nie zwalnia z tego rachunku. Decyzja nie jest też jednorazowa, bo serwis, który przestał mieć uzasadnienie, można z powrotem wcielić do monolitu.

## Ćwiczenia

W obu zadaniach wskaż, co konkretnie zyskujesz na osobnym wdrożeniu i czym za to płacisz.

1. **Test na Rozproszony Monolit:** podczas audytu architektury słyszysz od zespołu: *„Mamy 9 mikroserwisów, ale musimy je zawsze wdrażać wszystkie razem w określonej kolejności podczas nocnego okna serwisowego, bo korzystają ze wspólnych tabel w jednej bazie”*. Wyjaśnij, dlaczego ponoszą koszty mikroserwisów bez ich zalet, i zaproponuj kierunek naprawy.
2. **Decyzja o wydzieleniu:** masz 6-osobowy zespół rozwijający Modularny Monolit SIP w Go. Pojawia się nowe wymaganie: raz na kwadrans trzeba uruchamiać ciężką optymalizację przydziału brygad autobusowych w bibliotece C++ (zajmuje 8 rdzeni CPU przez 90 sekund i czasem kończy się błędem `segfault`). Czy wkompilujesz ją przez `CGO` do głównego procesu obsługującego API pasażerów, czy wydzielisz jako osobny worker/serwis?

<details><summary>Rozwiązania referencyjne</summary>

1. Brak niezależności wdrożeniowej (*independent deployability*) oraz współdzielone tabele SQL oznaczają, że to **Rozproszony Monolit**. Są dwa kierunki naprawy: albo scalamy serwisy należące do tego samego małego zespołu w **Modularny Monolit**, albo (jeśli stoją za nimi osobne zespoły) rozcinamy bazę na ścisłą własność schematów/baz per serwis i wprowadzamy kompatybilne wstecz kontrakty API/zdarzeń, tak aby każdy serwis mógł być wdrożony osobno, w dowolnej kolejności i bez okna serwisowego.

   Zacznij od spisu, który serwis zapisuje i czyta które tabele. Pokaże on zwykle pary tak splecione, że od razu nadają się do scalenia.

2. **Wydzielasz ją jako osobny proces/kontener workera** komunikujący się przez kolejkę zadań lub gRPC, z własnym limitem CPU. Wkompilowany przez `CGO` do procesu API kod C++ zająłby rdzenie potrzebne żądaniom i pogorszył `p99`, wykluczyłby budowanie z `CGO_ENABLED=0`, a pojedynczy `segfault` w C++ położyłby cały serwer HTTP (`blast radius`).

   **`CGO`** to mechanizm wywoływania kodu C z Go, a do biblioteki C++ potrzebna jest jeszcze warstwa o interfejsie C. `recover` nie przechwyci awarii pamięci w obcym kodzie. Ten przypadek pokazuje, że osobny proces można mieć bez przechodzenia na mikroserwisy: worker może powstawać z tego samego repozytorium i wydania.

</details>

## Ściągawka

| Styl architektoniczny | Liczba wdrożeń | Izolacja danych | Dla kogo najlepszy? |
|---|---|---|---|
| **Monolit-spaghetti** | 1 | Brak (`JOIN` wszystkiego ze wszystkim) | Nikt — wymaga stopniowej modularyzacji |
| **Modularny Monolit** | 1 (w kilku replikach HA) | Osobne pakiety `internal/*` + osobne schematy SQL | **Domyślny wybór dla 1–3 zespołów** |
| **Modularny Monolit + 1–2 satelity** | 2–3 | Wydzielone tylko gorące/ryzykowne workery (ingest, ML/C++) | Systemy z jednym lub dwoma nietypowymi obciążeniami |
| **Mikroserwisy** | Wiele niezależnych | Ścisła baza/schemat per serwis, brak wspólnych tabel | Duże organizacje z wieloma autonomicznymi zespołami domenowymi |

## Podsumowanie

1. Modularność zależy od dyscypliny granic pakietów i właścicielstwa tabel, a nie od tego, czy między funkcjami wstawisz gniazdo sieciowe HTTP.
2. Dla jednego lub kilku współpracujących zespołów zaczynaj od **Modularnego Monolitu** z osobnymi schematami PostgreSQL na moduł — unikniesz kosztów sieci i wielu wdrożeń, a wydzielenie serwisu pozostanie możliwe.
3. Wydzielaj osobny serwis celowo: tam, gdzie wymusza to autonomia osobnego zespołu (Prawo Conwaya), izolacja awarii/bezpieczeństwa lub odmienny profil obciążenia sprzętu.

<!-- nawigacja -->

---

**Poprzedni moduł:** [4. Koszty, TCO, FinOps i prostota operacyjna](04-koszty-tco-finops.md) · **Następny moduł:** [6. Domain-Driven Design (DDD) — pragmatyczna esencja](06-ddd-esencja.md) · [Spis treści](../README.md#część-3-architektura-i-rola-architekta)
