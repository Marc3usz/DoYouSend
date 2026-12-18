# Architektura

## Widok ogólny

```
SvelteKit (TS)  --/api/*-->  Go API  --SQL-->  PostgreSQL
                               |                 |  deliveries (outbox)   provider_events (inbox)
                               |                 |        ^      |               ^      |
                               +-- outbox.Worker ---------+      |               |      |
                               |   (w procesie API)  <-----------+               |      |
                               |        |                                        |      |
                               |   e-mail: Mailpit / SendGrid                    |      |
                               |   SMS:    fake / SMSPlanet (numer 2WAY)         |      |
                               |        |                                        |      |
                               |        +--> raporty i odpowiedzi odbiorców ---> /providers/*
                               |                                                        |
                               +-- inbound.Processor (w procesie API) <-----------------+
                                        raporty -> deliveries, odpowiedzi -> conversations
```

Nie ma osobnej kolejki ani brokera: stan wysyłki to wiersze `deliveries` w PostgreSQL (outbox),
a wszystko, co przychodzi od operatorów, najpierw trafia do `provider_events` (inbox). Oba
workery działają w procesie API i zatrzymują się po `Shutdown` serwera HTTP. Szczegóły:
`docs/integracje.md`, rozdział 1; model danych: `docs/model-danych.md`.

Backend jest podzielony na pakiety domenowe (`internal/<domena>`), a nie na warstwy
techniczne. Pakiet domenowy ma własne handlery HTTP, logikę i dostęp do bazy. Zależności
między domenami idą przez interfejsy deklarowane po stronie konsumenta. Konfiguracja
operatorów pochodzi z ustawień w panelu (`internal/settings`, ADR-0018), z `.env` jako
wartością zapasową.

| Pakiet | Rola |
|---|---|
| `campaigns` | kampania (wysyłka zbiorcza): plan, zapis, polityka odpowiedzi, historia (`/api/batches`) |
| `outbox` | worker wysyłki, ponowienia, pauza kanału, status kampanii |
| `inbound` | webhooki operatorów, zapis zdarzeń, procesor z ponowieniami, parser MIME |
| `conversations` | wątki, odpowiedzi 1:1, dopasowanie odpowiedzi, rezygnacje, powiadomienia |
| `providers/*` | adaptery e-mail i SMS (w tym atrapa SMSPlanet), klasy błędów |

## Przepływ wysyłki

1. **Kompozycja** (frontend `wiadomosci/`, `messaging`) — użytkownik wybiera odbiorców i grupy,
   kanały (oba, tylko e-mail albo tylko SMS; ADR-0019) albo wysyłkę wedle preferencji odbiorców
   (wtedy wybrane kanały są drogą zapasową dla osób bez preferencji; reguła w
   `recipients.TargetChannels`, wspólna dla podglądu i planu wysyłki), wpisuje temat e-maila
   i jedną wspólną treść — ta sama treść idzie każdym kanałem. Pole „Odbiorcy mogą odpowiedzieć”
   decyduje o polityce odpowiedzi kampanii.
2. **Rozwinięcie odbiorców** (`groups.Resolve`) — z wybranych grup i osób powstaje lista
   bez duplikatów; osoby bez kompletu danych są oznaczone. Wysyłający może poprawić dane albo
   wykluczyć osobę z wysyłki (ADR-0013). Kanał, z którego odbiorca zrezygnował, jest pomijany.
3. **Podsumowanie** (`messaging`) — długość treści, liczba części SMS na odbiorcę, liczba
   odbiorców, łączna liczba SMS-ów, przewidywany koszt.
4. **Potwierdzenie** (`POST /api/batches` z `Idempotency-Key`) — w jednej transakcji: wiersz
   `campaigns` z zamrożoną polityką odpowiedzi, dla każdego odbiorcy wątek (`conversations`,
   jeden na parę odbiorca–wysyłający) i wiadomość (`messages`) z utrwaloną, już
   spersonalizowaną treścią, oraz wiersze `deliveries` (wiadomość × kanał) w stanie `queued`.
   Od tego momentu treść jest niezmienna, a kampania ma status `running`.
5. **Wysyłka** (`outbox.Worker`) — każdy kanał ma własną pętlę. Worker pobiera dostawy przez
   `FOR UPDATE SKIP LOCKED` z dzierżawą, SMS-y z identyczną treścią i nadawcą łączy w paczki
   (`SMS_CHUNK_SIZE`), wysyła i zapisuje wynik: status, liczbę prób, klasę i kod błędu,
   identyfikator u operatora. Błąd jednej dostawy nie dotyka pozostałych.
6. **Raporty doręczeń** — webhooki SendGrid i SMSPlanet zapisują zdarzenie, a procesor
   przesuwa `deliveries.status` na `delivered` albo `failed`. Raport sprzed zapisu ID czeka na
   kolejną próbę procesora.
7. **Domknięcie** — gdy w kampanii nie ma już dostaw `queued`/`sending`, kampania dostaje
   status `done` albo `done_with_errors` (blokada wiersza kampanii chroni przed wyścigiem, gdy
   oba kanały kończą jednocześnie).
8. **Ponowna wysyłka** (`POST /api/batches/{id}/retry`) — ponownie kolejkuje nieudane dostawy,
   o których wiadomo, że nie wyszły, na aktualny adres odbiorcy. Liczba prób się sumuje,
   ostatni błąd zostaje do udanej próby, a kampania zapisuje liczbę i czas ponowień.
9. **Restart** — nic nie trzeba wznawiać: dostawy `queued` czekają w bazie, a dostawa, której
   dzierżawa wygasła w trakcie wysyłki, dostaje status `unknown` (operator mógł ją przyjąć).
10. **Odpowiedzi** — odpowiedź odbiorcy (SMS na numer 2WAY albo e-mail przez Inbound Parse)
    trafia do wątku; właściciel dostaje kopię albo powiadomienie e-mail, a odpisać może
    z aplikacji (`POST /api/conversations/{id}/messages`, ta sama kolejka outbox) albo, przy
    kopii z Reply-To wątku, ze swojej skrzynki.

## Statusy

**Dostawa** (per wiadomość, per kanał) — jedyna definicja przejść jest w Go,
`backend/internal/providers/status.go` (żaden trigger jej nie powtarza):

```
queued ──> sending ──> sent ──> delivered
  │           │          └────> failed
  │           ├──> unknown ──> sent | delivered | failed   (późny raport)
  │           └──> queued      (ponowienie po błędzie przejściowym)
  └──> failed
```

`delivered` i `failed` są końcowe. Raport nigdy nie cofa statusu, a raport o niedoręczeniu nie
zmienia `delivered`. Jedyny inny ruch to ponowienie zlecone przez człowieka (`failed` albo
`unknown` z powrotem do `queued`).

**Klasa błędu** (`providers.Classify`) decyduje o losie dostawy: `transient` → ponowienie
z rosnącym odstępem, `permanent` → `failed`, `unknown` → `unknown` (bez automatycznego
ponowienia — możliwy duplikat), `config` → dostawa czeka w `queued`, a kanał jest wstrzymany
(`channel_pauses`) do wznowienia przez administratora.

**Kampania** — `running` → `done` | `done_with_errors` (`outbox.PGStore.RefreshCampaigns`):
`done_with_errors`, gdy jakaś dostawa jest `failed` albo `unknown` albo odbiorca nie miał żadnego
kanału. Ponowienie wraca do `running`. Historia (`/api/batches`) pokazuje statusy jak w 1.x:
`queued` jako „pending”, `unknown` jako „failed” z błędem `unclassified: …`.

**Co ponawia „Wyślij ponownie”** — `RetryClassOf` w `backend/internal/campaigns/status.go`
(to samo w SQL-u `PGStore.RequeueFailed`): błędy, po których wiadomość na pewno nie wyszła,
tak; wynik nieznany tylko na wyraźną prośbę (możliwy duplikat); treść, której nie da się
wypełnić, i SMS ponad limit części nigdy.

**Wątek** — `open` → `closed` → `archived`; nowa odpowiedź odbiorcy otwiera wątek ponownie.

**Zdarzenie operatora** — `pending` → `done` | `retry` → … → `dead` (po 12 próbach albo od razu
przy błędzie trwałym, np. nieczytelnym żądaniu). Administrator może przetworzyć ponownie
zdarzenie `retry` albo `dead`.

**Nadawca i domena** (`iam`, `senders`): `pending` -> `verified`/`valid`, a `missing`, gdy
operator ich już nie zna. Zweryfikowany nadawca zostaje zweryfikowany; domena może wrócić do
`pending`, gdy ktoś usunie rekordy DNS.

**Wysyłka na niby**: dostawy wysłane przy `DRY_RUN`, przez operatora `fake` albo w trybie
testowym SMSPlanet mają `simulated = true`. Historia pokazuje je jako „Tryb testowy: nie
wysłano”, a statystyki kosztów SMS ich nie liczą.

Statusy obu kanałów są niezależne. Odbiorca, do którego poszedł tylko jeden kanał, jest
w historii oznaczony jako osiągnięty częściowo.

## Kluczowe decyzje projektowe

- **Identyczność treści** wymuszona strukturą: jedna kolumna `messages.body` per odbiorca;
  dostawy obu kanałów czytają to samo pole, a SMS nigdy nie jest skracany ani zamieniany na
  znaki bez polskich liter. Temat istnieje wyłącznie dla e-maila.
- **Brak duplikatów** wymuszony bazą: jedna wiadomość kampanii na wątek
  (`messages_campaign_conversation`), jedna dostawa na wiadomość i kanał
  (`UNIQUE (message_id, channel)`), idempotencja kampanii i odpowiedzi po `Idempotency-Key`,
  zdarzenia operatora po kluczu deduplikacji.
- **Odporność na błędy** wymuszona ziarnistością: jednostką pracy jest pojedyncza dostawa, nie
  kampania; błąd paczki SMS rozbija ją na wysyłki pojedyncze; zdarzenie, którego nie da się
  przetworzyć, nie blokuje następnych.
- **Nic nie ginie po drodze**: webhook zapisuje surowe zdarzenie przed parsowaniem, więc po
  poprawce parsera zaległe zdarzenia da się przetworzyć ponownie.
- **Wymienność operatorów**: outbox zna tylko interfejsy `EmailSender` i `SMSSender`, nigdy
  SDK dostawcy.
- **Kierowanie odpowiedzi jest konfiguracją**, nie kodem: globalnie → adres nadawcy →
  użytkownik → kampania (`docs/integracje.md`, rozdział 10).
- **Historia niezmienna**: wysłanej kampanii się nie edytuje. „Użyj jako podstawy” wypełnia
  nową wiadomość w kreatorze treścią, grupami i odbiorcami starej; szkiców nie zapisujemy.
