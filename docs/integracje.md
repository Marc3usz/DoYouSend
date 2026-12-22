# Integracje — e-mail i SMS

Ten dokument opisuje architekturę, konfigurację i działanie integracji z operatorami poczty
elektronicznej i bramkami SMS w systemie **DoYouSend** (domena C, `backend/internal/providers`;
zob. `docs/podzial-pracy.md`).

---

## 1. Architektura integracji

Od wersji 2.0 nic nie wysyła wiadomości „w locie” i nic nie przetwarza webhooka w trakcie
żądania. Oba kierunki idą przez tabele w PostgreSQL:

```
 kampania / odpowiedź z aplikacji / kopia odpowiedzi
                │  INSERT (ta sama transakcja co wiadomość)
                ▼
   deliveries (status queued) ── outbox.Worker ──► e-mail: Mailpit/SMTP, SendGrid
                ▲                (SKIP LOCKED,     SMS:    fake, SMSPlanet (paczki numerów)
                │                 ponowienia,
                │                 pauza kanału)
                │ UPDATE statusu
                │
   provider_events ◄── webhooki /providers/* (podpis albo token, zapis i 200 OK)
   (inbox)       └──── inbound.Processor ──► raporty doręczeń → deliveries
                                         └─► odpowiedzi → conversations / messages
```

- **Wysyłka (outbox, `backend/internal/outbox`).** Kampania, odpowiedź 1:1 i powiadomienie
  zapisują wiersze `deliveries` w tej samej transakcji co wiadomość. Worker pobiera je przez
  `FOR UPDATE SKIP LOCKED` z dzierżawą, wysyła i zapisuje wynik. Klasy błędów decydują o dalszym
  losie: `transient` → ponowienie z rosnącym odstępem (30 s, podwajane do 30 min, najwyżej
  5 prób), `permanent` → `failed` (SMS z paczki najpierw próbuje sam, żeby jeden zły numer nie
  pogrążył reszty), `unknown` → `unknown` (operator mógł przyjąć wiadomość — nie wysyłamy
  ponownie automatycznie), `config` (zły klucz, brak środków, nadawca SMS niedopuszczony) →
  **pauza kanału**: wiadomości czekają w `queued`, aż administrator poprawi ustawienia i wznowi
  kanał (Panel → Zdarzenia od operatorów). Gdy czekające wiadomości nie mogą wyjść takie, jakie
  są (nadawca jest zapisany w wierszu), „Odrzuć zaległe i wznów” oznacza je jako nieudane — da
  się je potem ponowić z historii. Niezweryfikowany adres nadawcy e-mail nie wstrzymuje kanału:
  pada tylko wiadomość z tego adresu, reszta idzie dalej.
- **Bezpieczniki outboxu.** Wiersz zakolejkowany przy `DRY_RUN` zostaje symulacją, nawet jeśli
  przed jego wysłaniem włączono prawdziwą wysyłkę. Przed każdym wysłaniem worker odnawia
  dzierżawę wierszy czekających w jego porcji, więc żaden nie zostanie uznany za `unknown`
  i wysłany drugi raz po ręcznym ponowieniu. Rezygnacja odbiorcy (STOP) jest sprawdzana
  w chwili wysyłki, a nie tylko przy planowaniu kampanii.
- **Odbiór (inbox, `backend/internal/inbound`).** Webhook sprawdza podpis albo token, zapisuje
  surowe zdarzenie w `provider_events` (powtórzenie jest rozpoznawane i pomijane) i od razu
  odpowiada `200 OK`. Po udanym przetworzeniu surowa treść jest usuwana (zostaje klucz
  deduplikacji). Procesor przetwarza zdarzenia w tle; nieudane ponawia (15 s, podwajane do
  1 h, najwyżej 12 prób), potem oznacza jako martwe. Raport, który przyszedł przed zapisaniem
  ID wiadomości, po prostu czeka na kolejną próbę. Martwe zdarzenie administrator może przetworzyć
  ponownie z panelu (np. po poprawce parsera). Powody błędów nie zawierają danych osobowych.

**Skąd API bierze konfigurację.** Przy starcie `backend/cmd/api` wczytuje ustawienia przez
`settings.Service` (kolejność: wartość z panelu, zmienna środowiskowa, wartość domyślna z
`backend/internal/settings/defs.go`) i buduje operatorów przez `setup.NewLive`. Zapis w panelu
podmienia operatorów od razu, bez restartu. Gdy zapisane ustawienia nie dają się uruchomić,
API startuje z samych zmiennych środowiskowych z wymuszonym `DRY_RUN`. Funkcja
`setup.ConfigFromEnv()` służy już tylko testom.

---

## 2. Bezpiecznik `DRY_RUN`

Operatorzy są opakowani dekoratorami `WrapDryRunEmail` i `WrapDryRunSMS` (`backend/internal/providers/setup`):

- Gdy `DRY_RUN=true` (domyślnie), żadne żądanie nie wychodzi poza aplikację. Provider zwraca
  syntetyczny identyfikator, a dostawa jest oznaczona jako symulowana, więc cały przepływ —
  kampania, statusy, historia, skrzynka — działa bez kosztów i bez ryzyka wysłania czegokolwiek prawdziwym osobom.
- Wyłączenie `DRY_RUN` z operatorem, który wysyła poza komputer (SendGrid, SMSPlanet albo SMTP na
  host inny niż `localhost`, adres pętli zwrotnej czy `mailpit`), wymaga w panelu wpisania
  `WYSYŁAJ` oraz zgody opiekuna projektu. `DRY_RUN_LOCK=true` w `.env` całkowicie blokuje
  wyłączenie trybu testowego.
- Gdy jakiś wsad jest właśnie wysyłany, panel nie pozwala wyłączyć `DRY_RUN` ani zmienić
  operatora (ADR-0018), żeby jeden wsad nie poszedł częściowo na niby, a częściowo naprawdę.

---

## 3. Operatorzy e-mail

Operatora, nadawcę i klucze ustawia się w **Panelu administratora → Ustawienia wysyłki**
(rozdział 7). Nazwy zmiennych poniżej działają jako wartości zapasowe w `.env` — są
zakomentowane na końcu `.env.example`.

### 3.1. Lokalnie: Mailpit (`EMAIL_PROVIDER=mailpit`)

Domyślny adapter, uruchamiany przez `make up`:

- **SMTP:** `localhost:1025`, **podgląd poczty:** <http://localhost:8025>.
- Zmienne zapasowe: `EMAIL_PROVIDER=mailpit`, `SMTP_HOST=localhost`, `SMTP_PORT=1025`,
  `EMAIL_FROM="DoYouSend <no-reply@example.test>"`.
- Adapter jest zwykłym klientem SMTP (z opcjonalnym `SMTP_USERNAME`/`SMTP_PASSWORD`). Dlatego
  SMTP na host spoza komputera traktujemy jak prawdziwą wysyłkę (rozdział 2).
- Cechy implementacji: odrzucanie znaków CRLF w polach `To` i `Subject` (ochrona przed
  wstrzykiwaniem nagłówków), kodowanie RFC 2047 polskich znaków w temacie, unikalny
  nagłówek `Message-ID`, a koperta SMTP dostaje sam adres nadawcy, bez nazwy wyświetlanej.
- Mailpit nie wysyła raportów doręczeń: e-maile kończą na statusie `sent`.

### 3.2. Produkcyjnie: SendGrid (`EMAIL_PROVIDER=sendgrid`, ADR-0008, ADR-0014)

Wysyłka przez REST API SendGrid v3 (`/v3/mail/send`). Żądanie buduje oficjalne SDK
`sendgrid-go`, a wysyła nasz `http.Client` z limitem czasu (ADR-0014). Treść idzie jako
`text/plain` z wyłączonym śledzeniem kliknięć, więc nie zmienia się po drodze.

- Zmienne zapasowe:
  ```env
  EMAIL_PROVIDER=sendgrid
  SENDGRID_API_KEY=<klucz API z konsoli SendGrid>
  SENDGRID_SANDBOX=false
  SENDGRID_REGION=global
  EMAIL_FROM="DoYouSend <nadawca@example.test>"
  ```
- **Region danych:** `global` (domyślnie, `api.sendgrid.com`) albo `eu` (`api.eu.sendgrid.com`).
  Inna wartość jest odrzucana. Klucz API powinien pochodzić z konta w tym samym regionie
  (ADR-0014). Przed produkcją ustawiamy `eu`.
- **Sandbox:** `SENDGRID_SANDBOX=true` — SendGrid sprawdza żądanie, ale niczego nie wysyła.
- **Adres nadawcy:** SendGrid wysyła tylko z adresu zweryfikowanego albo z uwierzytelnionej
  domeny. Weryfikację pojedynczych nadawców zleca administrator z panelu (ADR-0016), a wybór
  adresu nadawcy dla wsadu i uwierzytelnianie domeny szkoły opisuje ADR-0021.
- **Webhook zdarzeń (Event Webhook):** `POST /providers/email/sendgrid/events` (stary adres
  `/providers/email/events` też działa), podpis ECDSA
  w nagłówkach `X-Twilio-Email-Event-Webhook-Signature` i `X-Twilio-Email-Event-Webhook-Timestamp`
  (starsze niż 5 minut są odrzucane), klucz publiczny w ustawieniu „klucz webhooka SendGrid”
  (`SENDGRID_WEBHOOK_PUBLIC_KEY`). Bez klucza endpoint odpowiada 404.
- **Odpowiedzi e-mail (Inbound Parse):** rozdział 10.

---

## 4. Bramki SMS

### 4.1. Lokalnie: Fake SMS (`SMS_PROVIDER=fake`)

Domyślny adapter. Zapamiętuje ostatnie 1000 SMS-ów w pamięci procesu i zwraca identyfikatory
`fake-sms-N`. Do logu (poziom `INFO`) trafia tylko ID odbiorcy i ID wiadomości — nigdy numer
ani treść. Status wysyłki i treść widać w historii, bo zapisuje je baza.

### 4.2. Produkcyjnie: SMSPlanet (`SMS_PROVIDER=smsplanet`)

Wersja 2.0 zastąpiła SMSAPI bramką SMSPlanet, wybraną do odbierania odpowiedzi przez numer
dwukierunkowy (2WAY). Adapter SMSAPI i jego raporty (`/providers/sms/dlr`) usunięto. Klient
opisuje punkt 4.3, odbiór odpowiedzi punkt 4.4.

- Ustawienia (panel → Ustawienia wysyłki → SMS; zmienne zapasowe w `.env`):
  ```env
  SMS_PROVIDER=smsplanet
  SMSPLANET_API_TOKEN=<token z panelu SMSPlanet, zakładka Tokeny API>
  SMSPLANET_WEBHOOK_KEY=<Signature Key z panelu SMSPlanet, zakładka Webhooki>
  SMSPLANET_INBOUND_TOKEN=<losowy tajny ciąg, np. openssl rand -hex 24>
  SMS_TWO_WAY_NUMBER=<numer 2WAY wykupiony w SMSPlanet>
  SMS_SENDER_NAME=SZKOLA-TEST
  SMS_TEST_MODE=false
  ```
- **Nadawca SMS-a.** Kampania z włączonymi odpowiedziami wychodzi z numeru 2WAY (na nazwę
  alfanumeryczną nie da się odpisać). Kampania bez odpowiedzi — z nazwy `SMS_SENDER_NAME`.
  Gdy numer 2WAY nie jest ustawiony, wszystkie SMS-y idą z nazwy i odpowiedzi SMS są wyłączone.
- **Raporty doręczeń:** w panelu SMSPlanet ustaw webhook powiadomień na
  `https://<domena>/providers/sms/smsplanet/status`. Bez `SMSPLANET_WEBHOOK_KEY` endpoint
  odpowiada 404; zły podpis → 401.
- **Tryb testowy:** `SMS_TEST_MODE=true` — bramka sprawdza wiadomość, ale jej nie wysyła; takie
  dostawy są oznaczone jako symulowane i nie liczą się do kosztów.
- `SMS_CHUNK_SIZE` (domyślnie 100) — ile numerów z identyczną treścią idzie w jednym żądaniu.
  Spersonalizowane treści różnią się między odbiorcami, więc trafiają do osobnych żądań.

### 4.3. SMSPlanet: klient (`backend/internal/providers/sms/smsplanet`)

Własny klient na bibliotece standardowej (SMSPlanet nie ma SDK w Go), według dokumentacji
API 2.3.0: https://smsplanet.pl/doc/slate/index.html.

- **Autoryzacja:** nagłówek `Authorization: Bearer <token>` (token z panelu, zakładka Tokeny API).
  Starego trybu `key` + `password` nie obsługujemy.
- **Wysyłka:** `POST /sms`, jeden `messageId` na całe żądanie, do 10 000 adresatów. Wysyłamy
  paczkami adresatów z identyczną treścią, a raporty dopasowujemy po parze (`messageId`, numer).
  Klient **nigdy** nie ustawia `clear_polish`, bo zamiana polskich liter złamałaby zasadę
  identycznej treści e-maila i SMS-a. Limit: 6 części.
- **Klasy błędów** (`smsplanet.Class`), na ich podstawie outbox decyduje o ponowieniu:

  | Klasa | Kiedy |
  |---|---|
  | `config` | 101, 102, 200–203 (token), 103/113 (nadawca), 105 (limit), 109 (środki), 110 (IP), HTTP 401/403 |
  | `permanent` | 104 (za długa), 106 (brak odbiorców), 100/108/111 i nieznane kody |
  | `transient` | HTTP 429 (blokada 60 s), 502/503/504, błąd połączenia przed wysłaniem |
  | `unknown` | timeout lub błąd po wysłaniu żądania, HTTP 500, odpowiedź 2xx bez `messageId` |

  Dokumentacja nie opisuje kodów HTTP, więc klient zawsze najpierw szuka w treści `errorCode`.
  Tekst `errorMsg` nie trafia do komunikatu błędu (może zawierać numer).
- **ID buforowane `B-…`:** bramka kolejkuje żądania powyżej ok. 30/min. Takie ID działa tylko
  w `getMessageInfo`. Dokumentacja nie mówi, czy raport doręczenia niesie ID `B-…` czy końcowe.
  Obsługujemy oba: raport z nieznanym ID dopasowujemy po numerze, nadawcy i godzinie wysłania
  (± 30 min) do jedynego SMS-a z ID `B-…` albo z niepewnym wynikiem (`unknown`). Nie zgadujemy, gdy
  pasuje więcej niż jeden, gdy do tego numeru właśnie coś wychodzi albo gdy SMS był ponawiany
  w ciągu doby. Taki SMS rozliczy uzgadnianie.
- **Raporty doręczeń:** webhook `MESSAGE_NOTIFICATION_WEBHOOK` (jeden na konto, rejestrowany
  przez API). Nagłówek `Signature` = Base64(HMAC-SHA256(surowe ciało, Signature Key z panelu));
  wektor testowy z dokumentacji jest w testach. Wszystkie wartości to napisy (`"delivered":"true"`),
  daty `dd-MM-yyyy HH:mm:ss` czasu polskiego, numer bez `+48`.
- **Odpytywanie:** `getMessageInfo` najwyżej raz na 3 minuty (klient sam pilnuje odstępu), do
  1000 ID. Odpowiedź to CSV bez ID wiadomości przy wierszach; przy kilku ID klient zakłada
  kolejność sekcji jak w żądaniu, a gdy liczba sekcji się nie zgadza, zgłasza błąd
  `ambiguous_info` (wtedy pytamy o jedno ID naraz).
- **Uzgadnianie brakujących raportów** (`outbox.Reconciler`): co ok. 3 minuty API pyta
  o SMS-y, które od 15 minut do 72 godzin mają status „wysłano” bez raportu. Doręczone
  i niedoręczone dostają końcowy status. Numer, którego bramka nie wymienia, choć wymienia inne
  z tego samego żądania, dostaje błąd „bramka pominęła ten numer” i można go ponowić. Przy
  `DRY_RUN` nikogo nie pytamy. Odpowiedź bramki nie podaje ID wiadomości, dlatego w jednym pytaniu
  żaden numer nie występuje dwa razy, a wynik przypisujemy po numerze, nie po kolejności.
- **Konto:** saldo (`getBalance`), numery 2WAY (`getSenderFields`, `product=2WAY`), liczenie części,
  czarna lista (opt-out „STOP”), anulowanie zaplanowanej wysyłki.

### 4.4. SMSPlanet: odbieranie odpowiedzi (2WAY) — format do potwierdzenia

Odpowiedzi przychodzą tylko na **numer 2WAY**. Bramka nie ma API do ich pobierania: w panelu
SMSPlanet (Odbieranie wiadomości → Ustawienia) ustawia się **przekierowanie na URL**:

```
https://<domena>/providers/sms/smsplanet/inbound/<SMSPLANET_INBOUND_TOKEN>
```

Dokumentacja nie opisuje formatu tego żądania ani podpisu, dlatego:

- tajny token w ścieżce zastępuje podpis (zły token → 404, jakby trasy nie było);
- endpoint przyjmuje `GET` i `POST` i zapisuje **surowe** żądanie (metoda, query, treść) do
  `provider_events`, zanim cokolwiek sparsuje, więc nic nie ginie;
- `smsplanet.ParseInbound` przyjmuje formularz, query albo JSON z typowymi nazwami pól
  (`from`/`sender`/`msisdn`, `text`/`msg`/`message`, …) — to **założenie**; nierozpoznane
  żądanie trafia do zdarzeń martwych w panelu;
- po pierwszym prawdziwym przekierowaniu poprawiamy parser i atrapę razem, a martwe zdarzenia
  przetwarzamy ponownie przyciskiem w panelu. Plan awaryjny: przekierowanie na e-mail.

**Dopasowanie odpowiedzi SMS.** SMS nie niesie żadnego identyfikatora, więc odpowiedź łączymy
z wątkiem po numerze nadawcy i oknie czasu (`SMS_REPLY_WINDOW_DAYS`, domyślnie 14 dni):
szukamy pracowników, którzy w tym oknie wysłali SMS na ten numer (z tego numeru 2WAY, na który
przyszła odpowiedź, gdy bramka go podaje). Jeden pracownik — jego wątek. Gdy pisało kilka osób, `SMS_AMBIGUOUS_REPLY` decyduje: `last_sender` (ostatni nadawca, wątek oznaczony
jako przypisany automatycznie) albo `admin_queue` (wątek nieprzypisany, trafia do administratora).
Gdy nikt nie pisał, odpowiedź znanego odbiorcy trafia do jego nieprzypisanego wątku, a numer
spoza bazy tworzy wątek „nieznany nadawca” — oba w kolejce administratora.

**Rezygnacja.** Odpowiedź złożona z samego słowa z `SMS_OPTOUT_KEYWORDS` (domyślnie
`STOP,REZYGNUJE`, bez rozróżniania wielkości liter i polskich znaków) wypisuje odbiorcę
z SMS-ów. Kolejne kampanie pomijają ten kanał, a odpowiedź z aplikacji nim nie wyjdzie.
Gdy `SMS_OPTOUT_CONFIRMATION` nie jest puste, ta osoba dostaje jeden SMS z potwierdzeniem.
Administrator może cofnąć rezygnację w wątku (np. STOP wysłany przez pomyłkę).
Słowa „NIE” celowo nie ma na liście domyślnej: rodzic odpowiadający „Nie” na pytanie ze
szkoły nie chce się wypisywać.

### 4.5. Atrapa SMSPlanet (`smsplanet-mock`, port 8026)

Lokalny odpowiednik Mailpit dla SMS-ów (`backend/cmd/smsplanet-mock`, usługa `smsplanet-mock`
w `docker-compose.yml`). Udaje API z punktu 4.3 z tym samym klientem, pokazuje wysłane SMS-y na
http://localhost:8026, wysyła podpisane raporty doręczeń na zarejestrowany webhook i przekazuje
symulowane odpowiedzi rodziców (formularz na stronie albo `POST /mock/inbound`). Nic nie wychodzi
na zewnątrz. Token: `mock-token`, klucz podpisu: `mock-signature-key`, numer 2WAY: `+48500100199`.

Scenariusze wybiera końcówka numeru odbiorcy (fikcyjna pula `+48 500 100 1NN`):

| Końcówka | Co robi atrapa |
|---|---|
| `…190` | niedoręczony (`deliveryError` 9) |
| `…191` | brak raportu (znajdzie go dopiero `getMessageInfo`) |
| `…192` | całe żądanie kończy się błędem 106 (sprawdza wysyłkę pojedynczo po błędzie paczki) |
| `…193` | żądanie wisi aż do timeoutu klienta (wynik `unknown`), a SMS i tak „wychodzi” |
| `…194` | żądanie trafia do bufora (`B-5-…`), raport niesie końcowe ID |

`POST /mock/fail?code=109` wymusza błąd każdej wysyłki (np. brak środków), `code=0` go zdejmuje;
`POST /mock/reset` czyści stan. Błędne numery i duplikaty atrapa po cichu pomija, jak bramka.

---

## 5. Statystyki wykorzystania i koszty

Panel administratora (`/admin`) korzysta z dwóch endpointów; oba wymagają roli administratora.

### 5.1. SMS (`GET /api/stats/sms`)

- Koszt liczony jest z ceny części zapisanej w kampanii w chwili wysyłki (`campaigns`), więc późniejsza zmiana ceny w panelu nie przelicza
  historii.
- Wysyłki symulowane (`DRY_RUN`, operator `fake`, tryb testowy SMSPlanet) nie są liczone jako
  zużycie ani koszt. Odpowiedzi SMS z aplikacji są wyceniane po aktualnej cenie z panelu.
- `plannedCostMilli` — koszt zaplanowanych części SMS w okresie; `billedCostMilli` — koszt
  części przyjętych przez operatora (`sent`, `delivered` oraz `failed` z `provider_message_id`).
  Wiadomości odrzucone przed przyjęciem nic nie kosztują.
- Rozbicie: `totalMessages`, `totalParts`, `deliveredMessages`, `deliveredParts`, `sentMessages`,
  `sentParts`, `failedMessages`, `failedParts`, `inFlightMessages`, `inFlightParts`.

### 5.2. E-mail (`GET /api/stats/email`)

Agregacja `totalMessages`, `deliveredMessages`, `sentMessages`, `failedMessages` i
`inFlightMessages`. Statusy `delivered` i `failed` przychodzą tylko z webhooka SendGrid; przy
Mailpicie e-maile zostają na `sent`.

### 5.3. Parametry

Oba endpointy przyjmują `batch_id` (UUID wsadu), `from` i `to` (RFC 3339 albo `YYYY-MM-DD`).
Data bez godziny jest liczona w strefie `Europe/Warsaw`, a `to` obejmuje cały dzień
(przedział lewostronnie domknięty).

---

## 6. Uruchomienie lokalne

Pełna instrukcja jest w [README](../README.md) (sekcje *Getting started* i *Sending a test
message*). W skrócie: `make up`, `make migrate`, `make seed`, `make create-admin`, `make dev-api`,
`make dev-web`. Przy domyślnym `DRY_RUN=true` nic nie trafia do Mailpita; aby zobaczyć e-maile
pod <http://localhost:8025>, wyłącz tryb testowy w panelu, zostawiając Mailpit na `localhost`
i SMS `fake`.

---

## 7. Ustawienia wysyłki w panelu (ADR-0018)

Operatorów, nadawców, klucze API, cenę SMS, tryb testowy i import z Notion ustawia się
w **Panelu administratora → Ustawienia wysyłki** (`/admin/ustawienia`). Zmiany działają od
razu, bez restartu.

- Kolejność: wartość z panelu, potem zmienna z `.env`, potem domyślna. „Przywróć” usuwa wartość
  z panelu. W `.env` zostają tylko wartości startowe (baza, porty, `APP_ENV`,
  `SESSION_COOKIE_SECURE`, `DRY_RUN`, `DRY_RUN_LOCK`, klucz szyfrujący); zmienne operatorów są
  w `.env.example` zakomentowane jako wartości zapasowe.
- Klucze API są w bazie zaszyfrowane (AES-256-GCM) kluczem z `SETTINGS_ENCRYPTION_KEY` albo
  z pliku `SETTINGS_KEY_FILE` (domyślnie `backend/settings.key`, tworzony przy pierwszym starcie).
  **Zrób kopię tego klucza osobno od bazy.** Bez niego klucze API trzeba wpisać ponownie.
- Wyłączenie trybu testowego z operatorem wysyłającym poza komputer wymaga wpisania `WYSYŁAJ`
  i zgody opiekuna (rozdział 2).

---

## 8. Testy integracyjne

Testy z tagiem `integration` działają na prawdziwym PostgreSQL; każdy tworzy i usuwa własny
schemat, więc może używać tej samej bazy co `make dev-api`:

```bash
make up
make test-integration     # TEST_DATABASE_URL z .env (zob. .env.example)
# albo wybrane pakiety:
cd backend && TEST_DATABASE_URL="postgres://doyousend:doyousend@localhost:5432/doyousend?sslmode=disable"   go test -tags integration -count=1 -p 1 ./internal/campaigns/... ./internal/inbound/... ./internal/conversations/...
```

Najważniejsze scenariusze:

- `internal/campaigns/flow_integration_test.go` — kampania od zapisu przez outbox do statusu
  końcowego, rozbicie paczki SMS po błędzie trwałym, dwa workery bez podwójnej wysyłki, pauza
  kanału, wygasła dzierżawa (`unknown`) rozstrzygnięta późnym raportem, idempotencja,
  równoległe zakończenie kanału e-mail i SMS;
- `internal/inbound/processor_integration_test.go` — raport SMSPlanet (podpis, duplikat,
  wyłączony endpoint), raport przed zapisaniem ID (ponowienie, martwe, ponowne przetworzenie),
  odpowiedź SMS i e-mail w wątku, spam i odpowiedzi automatyczne;
- `internal/conversations/*_integration_test.go` — dopasowanie odpowiedzi, rezygnacja STOP,
  odpowiedzi 1:1, powiadomienia;
- `internal/providers/{sms,email}/usage_integration_test.go` — statystyki i koszty.

---

## 9. Import odbiorców z Notion (ADR-0017)

Odbiorców można wczytać z bazy danych w Notion zamiast z pliku CSV/XLSX. Wiersze przechodzą
**tę samą walidację i wykrywanie duplikatów** co plik (`recipients.Importer.CheckTable` /
`ImportTable`), więc raport wygląda tak samo. Integracja tylko czyta z Notion; nic tam nie zapisuje.

### Konfiguracja (jednorazowo)

Wszystko ustawia się w **Panelu administratora → Ustawienia → Import odbiorców z Notion**
(`/admin/ustawienia`). Zmienne `NOTION_*` w `.env` działają jako wartości zapasowe i są
jedynym źródłem konfiguracji dla komendy `make import-notion`.

1. W Notion: **Settings → Connections → Develop or manage integrations → New integration**,
   typ **Internal**, uprawnienie tylko **Read content**. Skopiuj *Internal Integration Secret*
   do pola **Token integracji Notion** (zapisywany zaszyfrowany, nigdy do repozytorium).
2. Otwórz bazę z odbiorcami → menu **⋯ → Connections → Add connections** → wybierz integrację.
   Bez tego API odpowiada `object_not_found`.
3. Skopiuj link do bazy (**⋯ → Copy link**) i wklej go w pole **Baza Notion z odbiorcami** —
   panel sam wyciągnie z niego identyfikator. Jeśli baza ma kilka źródeł danych (*data sources*),
   import to zgłosi z ich nazwami; wtedy wypełnij **Źródło danych Notion**
   (**⋯ → Manage data sources → Copy ID**).

### Kolumny

Najprościej nazwać kolumny w Notion tak jak w szablonie CSV: `Imię`, `Nazwisko`, `E-mail`,
`Telefon`, `Typ` (`rodzic`/`uczeń`) i opcjonalnie `Klasa` oraz `Preferencja` (`e-mail`, `SMS`
albo puste = brak preferencji; w Notion najwygodniej jako *select*). Bez kolumny `Preferencja`
nikt nie dostaje preferencji. Inne kolumny są pomijane.
Gdy kolumny nazywają się inaczej, mapowanie podaje się w polu **Mapowanie kolumn Notion**
(albo `NOTION_PROPERTY_MAP`):

```env
NOTION_PROPERTY_MAP=Name=first_name,Surname=last_name,Parent e-mail=email,Mobile=phone,Role=type,Class=classes
```

Obsługiwane typy właściwości: tytuł, tekst, e-mail, telefon, wybór, wielokrotny wybór (łączony
przecinkami — format listy klas), status, liczba, pole wyboru, formuła (tekst/liczba) i unikalne ID.
Daty, osoby, pliki i relacje są czytane jako puste.

### Uruchomienie

W panelu: **Odbiorcy → Import → Sprawdź bazę Notion**, potem **Zapisz poprawne wiersze**.
Raport wygląda jak przy pliku, a przy każdym wierszu jest link „otwórz w Notion”. Zapis trafia
do dziennika (`recipients_imported`, same liczby).

Z wiersza poleceń (konfiguracja tylko z `.env`):

```bash
make import-notion              # tylko raport: ile poprawnych, błędnych i duplikatów
make import-notion ARGS=-apply  # zapisuje poprawne wiersze (wszystkie albo żaden)
```

Raport podaje numer wiersza (nagłówek to wiersz 1, strony posortowane od najstarszej) i ID strony
w Notion, nigdy imion, adresów ani numerów. Limit to `MaxImportRows` (5000) — większa baza jest
odrzucana w całości, a nie importowana częściowo.

Notion ogranicza ruch do ok. **3 zapytań na sekundę** na integrację; klient pobiera po 100 stron
na zapytanie i przy odpowiedzi `429` czeka tyle, ile wskazuje `Retry-After` (maks. 30 s, do 4 prób).
Używana wersja API: `Notion-Version: 2025-09-03` (zapytania idą do
`POST /v1/data_sources/{id}/query`).

---

## 10. Komunikacja dwustronna: odpowiedzi e-mail i kierowanie odpowiedzi

### 10.1. Odbiór odpowiedzi e-mail (SendGrid Inbound Parse)

1. Wybierz domenę (najlepiej subdomenę) tylko na odpowiedzi, np. `odp.szkola.example.test`,
   i ustaw jej rekord **MX** na `mx.sendgrid.net` (priorytet 10).
2. W SendGrid: Settings → Inbound Parse → Add Host & URL. Host: ta domena, URL:
   `https://<domena-aplikacji>/providers/email/sendgrid/inbound/<INBOUND_EMAIL_TOKEN>`,
   zaznacz **POST the raw, full MIME message** i (zalecane) **Check incoming emails for spam**.
3. W panelu (Ustawienia wysyłki → Odpowiedzi) wpisz `INBOUND_EMAIL_DOMAIN` i
   `INBOUND_EMAIL_TOKEN` (losowy ciąg, ten sam co w URL-u).

Od tej chwili e-maile kampanii z odpowiedziami mają `Reply-To: r+<token>@<domena>`, gdzie
token wskazuje wątek. Odpowiedź łączymy z wątkiem kolejno: po tokenie z adresu, po nagłówkach
`In-Reply-To`/`References` (nasz `Message-ID`), po adresie nadawcy w oknie
`REPLY_WINDOW_DAYS` (domyślnie 30 dni). Pomijamy automatyczne odpowiedzi (urlopowe itp.) i spam
powyżej `INBOUND_SPAM_THRESHOLD` (0 = przyjmuj wszystko). Załączniki nie są zapisywane — wątek
pokazuje tylko ich nazwy i rozmiary. Cytowana poprzednia wiadomość jest odcinana w podglądzie,
ale pełna treść zostaje do wglądu.

Bez `INBOUND_EMAIL_DOMAIN` odpowiedzi e-mail idą tak jak w 1.x: prosto do skrzynki nadawcy
(Reply-To nadawcy), bez wątku w aplikacji.

**Odpowiedź pracownika ze skrzynki.** Kopia odpowiedzi wysłana nauczycielowi ma Reply-To
wątku, więc nauczyciel może odpisać z własnej poczty, a system przekaże to rodzicowi jak
odpowiedź z aplikacji. Przyjmujemy ją tylko wtedy, gdy nadawca jest właścicielem wątku albo
administratorem **i** SendGrid potwierdził adres From: podpis DKIM ważny dla domeny z From albo
SPF „pass” dla nadawcy koperty z tej samej domeny. Inaczej ktoś mógłby wpisać w From adres
nauczyciela i pisać do rodziców w jego imieniu. Odrzucona wiadomość trafia do zdarzeń martwych.

### 10.2. Dokąd trafiają odpowiedzi i kto dostaje powiadomienie

Nic nie jest zaszyte w kodzie. Każda kampania zamraża w chwili wysyłki **politykę odpowiedzi**
wyliczoną w tej kolejności (późniejsza wygrywa):

1. ustawienia globalne (panel → Ustawienia wysyłki → Odpowiedzi),
2. adres nadawcy (skrzynka nadawcy w panelu),
3. użytkownik (wysyłający),
4. sama kampania (pole „Odbiorcy mogą odpowiedzieć” w kreatorze, ewentualnie `replyRouting`).

| Ustawienie | Wartości |
|---|---|
| `ALLOW_REPLIES_DEFAULT` | domyślny stan pola w kreatorze (`true`) |
| `REPLY_ROUTING_DEFAULT` | `app_only` — tylko skrzynka w aplikacji; `app_and_mailbox` (domyślnie) — aplikacja i kopia w poczcie nadawcy; `mailbox_only` — jak w 1.x, Reply-To na skrzynkę nadawcy |
| `NOTIFY_ON_REPLY_DEFAULT` | `none`, `notice` (domyślnie, krótka informacja z linkiem, bez treści), `full_copy` (pełna kopia także odpowiedzi SMS) |
| `APP_URL` | adres aplikacji w linkach powiadomień |
| `ADMIN_REASSIGN_ON_REPLY` | czy administrator odpisujący w cudzym wątku przejmuje go |

Powiadomienia i kopie wychodzą tą samą kolejką co reszta (outbox), ze wspólnego adresu
`EMAIL_FROM`. Treść odpowiedzi SMS w kopii jest dokładnie taka, jak przyszła.

**Odpowiedź pracownika, której nie da się przekazać** (rezygnacja odbiorcy, brak kontaktu, za długa
na SMS, sam cytat): pracownik dostaje e-mail z powodem i linkiem do wątku, a zdarzenie trafia do
martwych. Nadawca, którego adresu nie potwierdził SPF ani DKIM, nie dostaje nic, bo mógł to być
ktoś podszywający się pod pracownika.

### 10.3. Symulator odpowiedzi (tylko `DRY_RUN`)

W wątku administrator widzi sekcję „Symulacja odpowiedzi (tryb testowy)” (`POST /api/admin/simulate/inbound`).
Zapisuje on zdarzenie tak, jakby przyszło od bramki SMS albo z Inbound Parse, i przechodzi przez
ten sam procesor: dopasowanie, rezygnację STOP, powiadomienia. Pozwala to pokazać cały przepływ
bez operatora. Przy wyłączonym `DRY_RUN` endpoint odpowiada 404, bo symulowana odpowiedź
mogłaby wyzwolić prawdziwe e-maile.
