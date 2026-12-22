# Model danych

Źródło prawdy: `backend/migrations/0001_init.sql` (schemat bazowy 2.0, grudzień 2026). Ten
dokument tłumaczy, dlaczego schemat wygląda tak, a nie inaczej.

## Najważniejsza zmiana względem wersji 1

Wersja 1 była jednokierunkowa: `message_batches → batch_recipients → deliveries`. Wersja 2
obsługuje odpowiedzi (SMS przez numer 2WAY w SMSPlanet, e-mail przez Inbound Parse), więc
podstawową jednostką jest **wiadomość w wątku**, a nie wysyłka:

```
campaigns ──(tworzy)──▶ messages (out, kind=campaign) ──▶ deliveries (po jednej na kanał)
                              │                                   ▲
conversations ◀───────────────┘                                   │ statusy
     ▲                                                            │
     └── messages (in) ◀── provider_events (surowe webhooki) ─────┘
```

- **Kampania** (`campaigns`) to intencja masowej wysyłki: temat, szablon treści, kanały, wybór
  odbiorców, nadawca i zamrożona polityka odpowiedzi.
- Wysłanie kampanii tworzy w **wątku** (`conversations`) każdego odbiorcy jedną **wiadomość**
  wychodzącą (`messages`) i po jednym **zadaniu wysyłki** na kanał (`deliveries`).
- Odpowiedź rodzica to wiadomość przychodząca w tym samym wątku. Odpowiedź nauczyciela
  z aplikacji to kolejna wiadomość wychodząca, bez kampanii. Statusy, ponowienia i historia
  działają tak samo w obu przypadkach.
- Wszystko, co przychodzi od operatorów, najpierw trafia w surowej postaci do
  `provider_events`, a dopiero potem przetwarza to processor.

## Tabele

| Tabela | Rola |
|---|---|
| `users`, `sessions` | konta (`admin` / `sender`), sesje (w bazie tylko skrót tokenu) |
| `audit_log` | kto co zrobił i kiedy; bez treści i danych kontaktowych |
| `app_settings` | ustawienia z panelu; sekrety zaszyfrowane (ADR-0018) |
| `recipients`, `recipient_classes` | odbiorcy, ich klasy, preferencja kanału, rezygnacje z kanałów |
| `groups`, `group_members` | grupy systemowe i własne |
| `user_sender_identities`, `sender_domains`, `sender_addresses`, `sender_address_users` | nadawcy e-mail (ADR-0016, ADR-0021) |
| `sms_numbers`, `sms_number_users` | numery SMS u operatora, opcjonalnie przypisane nauczycielom |
| `campaigns` | masowe wysyłki |
| `conversations` | wątki: para (odbiorca, właściciel) albo nieznany nadawca |
| `messages` | wiadomości w wątkach, w obie strony |
| `conversation_reads` | do kiedy użytkownik przeczytał wątek (licznik nieprzeczytanych) |
| `reply_tokens` | tokeny z adresu Reply-To `r+<token>@…`, które wskazują wątek |
| `deliveries` | kolejka wysyłki (outbox) i status każdego kanału każdej wiadomości |
| `channel_pauses` | kanał wstrzymany po błędzie konfiguracji |
| `provider_events` | surowe zdarzenia od operatorów (inbox) do przetworzenia |

## Kolumny, które wymagają wyjaśnienia

**`recipients`**
- `email`, `phone` mogą być niepoprawne: ekran „do poprawy” je pokazuje, a poprawność ocenia kod.
  Unikalne indeksy na `lower(email)` i `phone` służą wykrywaniu duplikatów i dopasowaniu
  odpowiedzi do osoby.
- `contact_preference`: `email`, `sms` albo NULL.
- `email_opted_out_at`, `sms_opted_out_at`, `sms_opt_out_source`: rezygnacja z kanału, np. SMS
  „STOP”. Kampania pomija ten kanał, ale odpowiedzi od tej osoby nadal trafiają do wątku.

**`users.reply_routing`, `users.notify_on_reply`, `sender_addresses.reply_routing`**: NULL oznacza
„dziedzicz”. Kolejność rozstrzygania: kampania → użytkownik → adres nadawcy → ustawienie globalne.

**`sms_numbers`**: `two_way` mówi, czy na numer da się odpisać. Najwyżej jeden numer jest
domyślny. Jeśli numer ma przypisanych nauczycieli (`sms_number_users`), ich wysyłki idą z niego,
a odpowiedzi trafiają jednoznacznie do nich.

**`campaigns`**
- `body` to szablon; tekst po personalizacji jest w `messages.body`.
- `sender_kind`, `from_email`, `from_name`, `sms_number_id`, `sms_from`, `allow_replies`,
  `reply_routing`, `notify_on_reply` są rozstrzygane i zamrażane przy tworzeniu kampanii, więc
  późniejsza zmiana ustawień nie zmienia historii.
- `idempotency_key`, `request_hash`: ten sam klucz od tego samego autora zwraca istniejącą kampanię.
- `status`: `running`, `done`, `done_with_errors`. Przelicza go kod w tej samej transakcji, która
  zmienia status zadania wysyłki.

**`conversations`**
- Wątek odpowiada parze (odbiorca, właściciel). Najwyżej jeden otwarty wątek na parę
  (`conversations_open_pair`).
- `owner_user_id` NULL oznacza kolejkę administratora, np. odpowiedź, której nie dało się
  jednoznacznie przypisać.
- `recipient_id` NULL oznacza nieznanego nadawcę (wtedy `unknown_address`, widoczny tylko dla
  administratora) albo odbiorcę usuniętego z bazy. Historia rozmowy zostaje.
- `auto_assigned`: odpowiedź SMS przypisana heurystyką (ostatni nadawca), a nie jednoznacznie.

**`messages`**
- `direction` + `kind`: `out` / `campaign`, `reply` (odpowiedź z aplikacji), `forward` (kopia
  odpowiedzi do skrzynki nadawcy), `notice` (powiadomienie o odpowiedzi); `in` / `inbound`.
- `body` to tekst po personalizacji. Każdy kanał wysyła go bajt w bajt identycznie, a `subject`
  dotyczy tylko e-maila.
- `body_stripped`: odpowiedź e-mail bez cytowanej wiadomości.
- `email_snapshot`, `phone_snapshot`: adres i numer w chwili wysyłki.
- `rfc_message_id`, `in_reply_to`: nagłówki odpowiedzi e-mail; unikalny indeks odrzuca tę samą
  odpowiedź dostarczoną dwa razy.
- `attachments`: tylko metadane załączników odpowiedzi; treść jest odrzucana.
- `redacted_at`: retencja wyczyściła treść (`body`, `body_stripped`, `subject`, `attachments`).
  Nie dotyczy `kind = campaign`.
- `stored_at` (migracja 0005): kiedy wiadomość trafiła do bazy. Retencja liczy od tej chwili, a nie
  od `created_at`, które dla odpowiedzi e-mail pochodzi z zegara nadawcy.
- `provider_event_id` (migracja 0003): zdarzenie operatora, z którego powstała odpowiedź
  odbiorcy albo odpowiedź pracownika ze skrzynki. Unikalne, więc ponowne przetworzenie tego
  samego zdarzenia niczego nie dubluje.

**`deliveries`** (kolejka outbox)
- `status`: `queued → sending → sent → delivered | failed`; `sending → unknown`, gdy wynik jest
  niepewny (np. timeout po wysłaniu). `unknown` nie jest ponawiany automatycznie.
- `provider` przypięty przy utworzeniu, więc zmiana operatora w panelu nie przenosi rozpoczętej
  wysyłki. `simulated`: DRY_RUN albo tryb testowy operatora.
- `dry_run` (migracja 0002): wiersz zakolejkowany przy DRY_RUN. Worker zawsze go symuluje, nawet
  gdy przed wysyłką włączono prawdziwą wysyłkę; ponowienie tego nie zmienia.
- `send_seq` (migracja 0004): numer wysłania wiersza, rośnie i nigdy się nie zeruje. SendGrid
  odsyła go w zdarzeniach, więc spóźniony raport o poprzedniej próbie nie zmienia statusu nowej.
- `report_checked_at` (migracja 0004): kiedy ostatnio pytaliśmy bramkę o SMS bez raportu.
- `to_address`, `from_address`: znormalizowany adresat i nadawca. Służą do dopasowania raportów
  doręczeń i odpowiedzi SMS.
- `attempts`, `next_attempt_at`, `locked_until`, `locked_by`: kolejka. Worker pobiera wiersze
  `queued` przez `FOR UPDATE SKIP LOCKED`, ustawia `sending` z lease i dopiero po commicie woła
  operatora. Przed każdym wysłaniem worker odnawia lease wierszy, które jeszcze czekają w jego
  porcji, a wiersza, który stracił, nie wysyła. Wygasły lease oznacza `unknown`, a nie ponowną
  wysyłkę. Wiersz do odbiorcy, który w międzyczasie zrezygnował z kanału, kończy jako `failed`
  z kodem `opted_out` (nie jest ponawiany).
- `send_solo`: SMS idzie sam, a nie w paczce z innymi adresatami. Ustawiane po trwałym błędzie
  całej paczki, żeby błąd jednego numeru nie blokował reszty.
- `provider_message_id`: SMSPlanet zwraca jeden identyfikator na paczkę, dlatego unikalny klucz
  to `(provider, provider_message_id, to_address)`.
- `rfc_message_id`: nasz `Message-ID` e-maila; po nim dopasowujemy odpowiedzi z `In-Reply-To`.
- `error_class` (`transient` / `permanent` / `unknown` / `config`), `error_code` (stabilny kod),
  `error_detail` (tekst do wyświetlenia, bez danych osobowych). Ponawianie decyduje po klasie,
  a nie po treści błędu.
- `parts`, `billed_parts`, `billed_parts_before_retry`: części SMS, rozliczone części i części
  rozliczone przed ręcznym ponowieniem.

**`provider_events`** (inbox)
- `kind`: `status` (raport doręczenia), `inbound_sms`, `inbound_email`.
- `dedup_key`: unikalny w ramach `(provider, kind)`; operatorzy dostarczają webhooki co najmniej
  raz, więc powtórka nic nie zmienia.
- `payload`: surowe żądanie; czyszczone (NULL) po udanym przetworzeniu, bo treść jest już
  w wątku, a surowy e-mail mógłby zawierać załączniki. Zostaje `dedup_key`, więc powtórka
  nadal jest rozpoznawana.
- `state`: `pending → done`, albo `retry` (np. raport doręczenia przyszedł przed zapisem
  identyfikatora wiadomości) i po wyczerpaniu prób `dead`. Administrator może przetworzyć
  zdarzenie `dead` ponownie.

## Więzy, które pilnują wymagań

- `recipients_contact_present`: odbiorca musi mieć e-mail albo telefon.
- `messages_campaign_conversation`: jedna wiadomość kampanii na wątek, czyli na odbiorcę.
  Razem z deduplikacją w `groups.Resolve` osoba z kilku grup dostaje wiadomość raz.
- `deliveries UNIQUE (message_id, channel)`: dokładnie jedno zadanie i jeden status na kanał.
- `deliveries_lease`: `sending` zawsze ma lease i tylko `sending` go ma.
- `messages_direction_kind`, `messages_campaign_kind`: rodzaj wiadomości zgadza się z kierunkiem
  i z powiązaniem z kampanią.
- `campaigns_idempotency_key`, `messages_idempotency`: podwójne kliknięcie nie wyśle wiadomości
  dwa razy.
- `sms_numbers_one_default`: najwyżej jeden domyślny numer SMS.
- `provider_events UNIQUE (provider, kind, dedup_key)`: idempotentne webhooki.

Schemat nie ma triggerów. Cykl życia statusów, status kampanii i dopasowanie spóźnionych raportów
obsługuje kod (`outbox`, `inbound`) w transakcjach.

## Grupy systemowe i klasowe

„Wszyscy rodzice” i „Wszyscy uczniowie” mają stałe UUID i wiersze w `groups` z `is_system = true`.
Ich członkostwa nie ma w `group_members`: wylicza je kod (`backend/internal/groups/system.go`)
z `recipients.type` (ADR-0007). Grupy klasowe nie mają wierszy w `groups`; powstają w kodzie
z `recipient_classes` ze stałymi UUIDv5 z nazwy klasy (ADR-0009).

## Zmiany schematu

Nowy plik `backend/migrations/NNNN_opis.sql`, nigdy edycja zastosowanej migracji.
`scripts/migrate.sh` zapisuje sumę kontrolną każdego pliku i przerywa, gdy zastosowany plik się
zmienił albo baza ma migrację, której nie ma w katalogu. Schemat bazowy 2.0 był jednorazowym
wyjątkiem (brak danych produkcyjnych); bazę ze starego schematu czyści `make db-reset RESET=tak`
(serwer: `docs/wdrozenie.md`).
