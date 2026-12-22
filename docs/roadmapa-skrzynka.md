# Roadmapa: skrzynka, do której łatwo się przestawić

**Cel:** osoba, która na co dzień używa Gmaila, otwiera DoYouSend i bez szkolenia czyta, odpisuje
i sprząta skrzynkę. Bierzemy sprawdzone nawyki (układ, skróty, cofanie), a wygląd i nazwy
zostają nasze.

Stan na 2026-12-22, gałąź `feat/2way`. Rozmiary są względne: **S** to jeden mały PR, **M** jeden
większy PR, **L** kilka PR-ów.

## Co już jest

- Wątki po osobach, liczniki nieprzeczytanych, wyszukiwanie po nazwisku, archiwum i zamykanie.
- Odpowiedź tym kanałem, którym ktoś napisał, `Ctrl+Enter`, status doręczenia przy wiadomości.
- Kopia dawnej wysyłki jako podstawa nowej, ostrzeżenie przed porzuceniem niewysłanej treści.

## Czego brakuje komuś z Gmaila

| Nawyk | Dziś w DoYouSend |
|---|---|
| Lista i wątek obok siebie | Każdy wątek to osobna strona, powrót przeładowuje listę |
| „Cofnij” po każdej akcji | Archiwizacja od ręki, przywracanie przez zakładkę „Archiwum” |
| Oznacz jako nieprzeczytane | Nie da się, otwarcie wątku jest nieodwracalne |
| Nowa wiadomość pojawia się sama | Co minutę odświeża się tylko licznik, nie lista ani otwarty wątek |
| Szkic zapisuje się sam | Zamknięcie karty kasuje szkic |
| Szukanie w treści | Tylko imię i nazwisko |
| Zaznacz wiele i zarchiwizuj | Po jednym wątku |
| Zaplanuj wysyłkę | Brak, choć `description.md` wymienia statusy „wersja robocza”, „zaplanowana” i „anulowana” |

## Etap 0. Domknięcie wersji 2.0 (zrobione 2026-12-22)

- [x] Uzgadnianie statusów SMSPlanet przez `getMessageInfo`
- [x] Usuwanie treści po okresie retencji ustawionym w panelu (domyślnie wyłączone)
- [x] Limit części SMS w odpowiedziach 1:1
- [x] Spóźnione zdarzenie SendGrid nie rusza ponowionej wysyłki
- [x] SMS potwierdzający rezygnację, włączany w panelu
- [ ] Format SMS-ów przychodzących sprawdzony na prawdziwym koncie SMSPlanet (**czeka na konto**)

## Etap 1. Znajomy układ i odruchy

Największa zmiana odczuć przy małym ryzyku: prawie sam frontend.

| # | Co | Rozmiar | Backend |
|---|---|---|---|
| 1.1 | **Układ dwupanelowy:** lista po lewej, wątek po prawej, a na telefonie jeden panel. Lista pamięta przewinięcie i filtry | M | – |
| 1.2 | **Boczne menu** z dużym „Napisz”: Odebrane, Oznaczone, Odłożone, Wysłane, Szkice, Archiwum. Pozycje dochodzą razem z funkcjami | M | – |
| 1.3 | **„Cofnij” w powiadomieniu** po archiwizacji i zamknięciu, a po akcji od razu następny wątek | S | – |
| 1.4 | **Oznacz jako nieprzeczytane** | S | cofnięcie `conversation_reads` |
| 1.5 | **Lista i otwarty wątek odświeżają się same**, z komunikatem „Nowa odpowiedź” zamiast skoku treści | S | – |
| 1.6 | **Skróty klawiszowe:** `j`/`k` w dół i w górę, `Enter` otwórz, `e` archiwum, `r` odpowiedz, `Shift+U` nieprzeczytane, `/` szukaj, `c` nowa, `?` ściąga. Wyłączane w „Moje konto”, nieaktywne podczas pisania | S | – |
| 1.7 | **Akcje na wierszu** po najechaniu i po fokusie z klawiatury | S | – |
| 1.8 | **Daty jak w poczcie:** `14:32`, `wczoraj`, `3 gru`, pełna data w podpowiedzi | S | – |

**Gotowe, gdy:** da się przejść i opróżnić skrzynkę samą klawiaturą, a każdą pomyłkę cofnąć
jednym kliknięciem.

## Etap 2. Bezpieczne pisanie

| # | Co | Rozmiar | Backend |
|---|---|---|---|
| 2.1 | **Szkice zapisywane same**, dla odpowiedzi i dla wysyłek. Na serwerze, nie w przeglądarce: szkolne komputery bywają wspólne | M | tabela `drafts` |
| 2.2 | **Cofnij wysłanie** odpowiedzi przez 10 s. Kolejka ma już `next_attempt_at`, więc odpowiedź po prostu czeka, a cofnięcie zdejmuje ją i oddaje treść do pola | M | status anulowania |
| 2.3 | **Zaplanuj wysyłkę** i anuluj przed czasem. Odbiorców, zgody i koszt liczymy ponownie w chwili wysyłki | L | statusy kampanii |
| 2.4 | **Szablony odpowiedzi:** własne i wspólne szkoły, wstawiane z menu | M | tabela `templates` |
| 2.5 | **Licznik części SMS i koszt** pod polem odpowiedzi | S | – |
| 2.6 | **Podpis** dopisywany do pola przed wysłaniem, więc widoczny i identyczny w obu kanałach | S | kolumna w `users` |

**Gotowe, gdy:** odświeżenie strony ani zamknięcie karty nie gubi ani jednego napisanego zdania.

## Etap 3. Porządek przy dużej liczbie rozmów

| # | Co | Rozmiar | Backend |
|---|---|---|---|
| 3.1 | **Zaznaczanie wielu** (także `Shift`) i akcje zbiorcze z „Cofnij” | M | endpoint zbiorczy |
| 3.2 | **Szukanie w treści**, bez względu na polskie znaki. Podpowiedzi filtrów: `od:`, `kanał:sms`, `przed:`, `nieprzeczytane` | L | indeks wyszukiwania |
| 3.3 | **Gwiazdka** | S | znacznik per użytkownik |
| 3.4 | **Odłóż na później:** wątek wraca o wybranej porze albo gdy ktoś odpisze | M | znacznik i termin |
| 3.5 | **Etykiety** własne i wspólne, np. „wycieczka 5B” | M | dwie tabele |
| 3.6 | **Notatka wewnętrzna** w wątku, wyraźnie odróżniona, nigdy nie wysyłana | M | nowy rodzaj wiadomości |
| 3.7 | **„Dodaj do odbiorców”** przy nieznanym nadawcy, z przepięciem wątku. Dziś takiej osobie nie da się odpisać | M | przepięcie wątku |

## Etap 4. Powiadomienia i telefon

| # | Co | Rozmiar | Backend |
|---|---|---|---|
| 4.1 | **Natychmiastowe odświeżanie** zamiast odpytywania | M | SSE |
| 4.2 | **Aplikacja na ekranie głównym** telefonu i układ pod kciuk | M | – |
| 4.3 | **Powiadomienia push**, bez treści i nazwisk na zablokowanym ekranie | L | subskrypcje |
| 4.4 | **Dzienne podsumowanie** e-mailem zamiast powiadomienia o każdej odpowiedzi | S | nowy tryb powiadomień |
| 4.5 | **Zastępstwo:** na czas nieobecności odpowiedzi widzi też wskazana osoba | M | okres i zastępca |

## Etap 5. Samo przestawienie się

- **Pierwsze uruchomienie:** trzy kroki na prawdziwym ekranie, do pominięcia (S)
- **Ściąga „W Gmailu… / Tutaj…”** pod `?` i w „Moje konto” (S)
- **Import kontaktów z eksportu CSV Kontaktów Google**, rozpoznawany po nagłówkach (S)
- **Logowanie szkolnym kontem Google** (L, wymaga decyzji)

## Czego celowo nie przenosimy

| Funkcja | Dlaczego |
|---|---|
| Formatowanie, kolory, obrazki w treści | E-mail i SMS muszą być identyczne co do bajtu |
| Załączniki | Nie ma ich w SMS-ie. Zamiast nich link w treści |
| DW i UDW | Każdy dostaje wiadomość osobno, bez ujawniania innych |
| Edycja wysłanej wiadomości | Zakazuje jej `description.md`. Jest kopia jako nowa |
| Cofanie dużej wysyłki po fakcie | SMS-a nie da się odwołać. Przed pomyłką chroni potwierdzenie i planowanie |

## Kolejność

1. Etap 0: został tylko test na prawdziwym koncie SMSPlanet.
2. **Pierwsza paczka:** 1.1, 1.3, 1.4, 1.5, 1.6 i 1.8. Po niej skrzynka zachowuje się jak poczta.
3. **Druga paczka:** 2.1, 2.2 i 2.5, żeby nic nie ginęło i dało się cofnąć pomyłkę.
4. Potem 2.3 (jest w specyfikacji), 3.1 i 3.2. Resztę ustawiamy po uwagach nauczycieli.

Zasady dla każdego punktu: kontrakt w `openapi.yaml` przed kodem, nowa migracja zamiast zmiany
starej, obsługa klawiaturą i czytnikiem ekranu, a zachowanie dotyczące odpowiedzi do ustawienia
w panelu.

## Do rozstrzygnięcia

1. **Logowanie kontem Google:** czy szkoła ma Google Workspace? To nowa zależność od zewnętrznej usługi.
2. **Etykiety i szablony wspólne:** kto je zakłada, każdy czy tylko administrator?
3. **Zastępstwo:** czy zastępca widzi też starszą historię wątku? Odpowiedzi bywają wrażliwe.
