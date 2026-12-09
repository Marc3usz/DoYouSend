-- 0001_init: schemat bazowy DoYouSend 2.0 (komunikacja dwukierunkowa).
--
-- Zastepuje migracje 0001-0014 z pierwszej wersji. To jednorazowy wyjatek od zasady
-- "nie edytuj zastosowanej migracji": w grudniu 2026 nie bylo danych produkcyjnych,
-- a bazy zostaly wyczyszczone (`make db-reset`). scripts/migrate.sh zapisuje sume
-- kontrolna kazdego pliku i przerywa, gdy plik zastosowany wczesniej sie zmienil
-- albo baza pochodzi ze starego schematu. Od teraz zmiany tylko przez NOWE pliki.
--
-- Model (docs/model-danych.md):
--   kampania (campaigns)  -> po jednej wiadomosci wychodzacej w watku kazdego odbiorcy
--   watek (conversations) -> wiadomosci w obie strony (messages)
--   wiadomosc wychodzaca  -> po jednym zadaniu wysylki na kanal (deliveries = kolejka outbox)
--   wszystko z zewnatrz   -> najpierw provider_events (inbox), potem processor
--
-- Inwarianty pilnowane przez kod, nie przez triggery: cykl zycia statusow
-- (outbox/lifecycle.go), status kampanii, identycznosc tresci e-mail/SMS.

BEGIN;

CREATE TYPE recipient_type  AS ENUM ('parent', 'student');
CREATE TYPE channel         AS ENUM ('email', 'sms');
CREATE TYPE user_role       AS ENUM ('admin', 'sender');
CREATE TYPE campaign_status AS ENUM ('running', 'done', 'done_with_errors');
-- queued -> sending -> sent -> delivered | failed; sending -> unknown (wynik niepewny,
-- tylko reczne ponowienie z potwierdzeniem); queued/sending -> failed.
CREATE TYPE delivery_status AS ENUM ('queued', 'sending', 'sent', 'delivered', 'failed', 'unknown');
-- transient: ponawiamy sami; permanent: bez sensu ponawiac to samo; unknown: moglo
-- wyjsc, nie ponawiamy bez czlowieka; config: blad konfiguracji, kanal wstrzymany.
CREATE TYPE error_class     AS ENUM ('transient', 'permanent', 'unknown', 'config');
-- dokad trafia odpowiedz e-mail (rozstrzygane: kampania -> uzytkownik -> adres nadawcy -> globalnie)
CREATE TYPE reply_routing   AS ENUM ('app_only', 'app_and_mailbox', 'mailbox_only');
-- czy wlasciciel watku dostaje mail o nowej odpowiedzi: nic / samo powiadomienie / kopia z trescia
CREATE TYPE notify_mode     AS ENUM ('none', 'notice', 'full_copy');

-- ---------------------------------------------------------------- uzytkownicy i dostep

CREATE TABLE users (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email           text NOT NULL,
    full_name       text NOT NULL,
    role            user_role NOT NULL,
    password_hash   text NOT NULL,
    -- NULL = dziedzicz z adresu nadawcy albo z ustawien globalnych
    reply_routing   reply_routing,
    notify_on_reply notify_mode,
    created_at      timestamptz NOT NULL DEFAULT now(),
    disabled_at     timestamptz,
    last_login_at   timestamptz
);
CREATE UNIQUE INDEX users_email_lower_key ON users (lower(email));

-- Sesje po stronie serwera; w bazie tylko skrot SHA-256 tokenu z cookie.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);

-- details nigdy nie zawiera tresci wiadomosci ani adresow/numerow.
CREATE TABLE audit_log (
    id         bigserial PRIMARY KEY,
    user_id    uuid REFERENCES users(id) ON DELETE SET NULL,
    action     text NOT NULL,
    entity     text,
    entity_id  text,
    details    jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_created_at_idx ON audit_log (created_at DESC, id DESC);

-- Ustawienia z panelu (wygrywaja ze zmiennymi srodowiskowymi). Sekrety:
-- "v1:" + base64(nonce|szyfrogram), AES-256-GCM, nazwa klucza jako AAD.
CREATE TABLE app_settings (
    key        text PRIMARY KEY,
    value      text NOT NULL,
    encrypted  boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by uuid REFERENCES users(id) ON DELETE SET NULL
);

-- ---------------------------------------------------------------- odbiorcy i grupy

CREATE TABLE recipients (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    first_name         text NOT NULL,
    last_name          text NOT NULL,
    -- Adres i numer moga byc niepoprawne (ekran "do poprawy" je pokazuje); poprawnosc
    -- ocenia kod. Numer poprawny jest zapisany jako E.164, np. +48500100101.
    email              text,
    phone              text,
    type               recipient_type NOT NULL,
    contact_preference channel,
    -- Rezygnacja z kanalu (np. SMS "STOP"). Kampanie pomijaja ten kanal; odpowiedzi
    -- od tej osoby nadal trafiaja do watku.
    email_opted_out_at timestamptz,
    sms_opted_out_at   timestamptz,
    sms_opt_out_source text CHECK (sms_opt_out_source IN ('keyword', 'admin', 'import')),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT recipients_contact_present CHECK (email IS NOT NULL OR phone IS NOT NULL)
);
-- Unikalnosc sluzy tez odwrotnemu wyszukiwaniu odpowiedzi: numer/adres -> odbiorca.
CREATE UNIQUE INDEX recipients_email_key ON recipients (lower(email)) WHERE email IS NOT NULL;
CREATE UNIQUE INDEX recipients_phone_key ON recipients (phone) WHERE phone IS NOT NULL;

-- Uczen ma najwyzej jedna klase (walidacja w kodzie), rodzic dowolnie wiele.
CREATE TABLE recipient_classes (
    recipient_id uuid NOT NULL REFERENCES recipients(id) ON DELETE CASCADE,
    class_name   text NOT NULL CONSTRAINT recipient_classes_name_check CHECK (class_name ~ '^[0-9][0-9A-Z]{0,5}$'),
    PRIMARY KEY (recipient_id, class_name)
);
CREATE INDEX recipient_classes_class_name_idx ON recipient_classes (class_name);

CREATE TABLE groups (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL,
    description text,
    -- czlonkostwo grup systemowych i klasowych jest wyliczane w kodzie (groups/system.go)
    is_system   boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX groups_name_lower_key ON groups (lower(name));

CREATE TABLE group_members (
    group_id     uuid NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
    recipient_id uuid NOT NULL REFERENCES recipients(id) ON DELETE CASCADE,
    PRIMARY KEY (group_id, recipient_id)
);
CREATE INDEX group_members_recipient_idx ON group_members (recipient_id);

INSERT INTO groups (id, name, description, is_system) VALUES
  ('00000000-0000-4000-a000-000000000001', 'Wszyscy rodzice',   'Każdy odbiorca typu rodzic.', true),
  ('00000000-0000-4000-a000-000000000002', 'Wszyscy uczniowie', 'Każdy odbiorca typu uczeń.',  true);

-- ---------------------------------------------------------------- nadawcy

-- Single Sender w SendGrid per uzytkownik (bez sekretow).
CREATE TABLE user_sender_identities (
    user_id            uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    provider           text NOT NULL,
    provider_sender_id text NOT NULL,
    from_email         text NOT NULL,
    from_name          text NOT NULL,
    status             text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'verified', 'missing')),
    created_at         timestamptz NOT NULL DEFAULT now(),
    checked_at         timestamptz,
    verified_at        timestamptz,
    UNIQUE (provider, provider_sender_id)
);

-- Domeny uwierzytelnione u operatora: kazdy adres w domenie "valid" moze byc nadawca.
CREATE TABLE sender_domains (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    domain             text NOT NULL UNIQUE CHECK (domain = lower(domain)),
    provider           text NOT NULL,
    provider_domain_id text NOT NULL,
    status             text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'valid', 'missing')),
    dns_records        jsonb NOT NULL DEFAULT '[]',
    created_by         uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at         timestamptz NOT NULL DEFAULT now(),
    checked_at         timestamptz,
    validated_at       timestamptz,
    UNIQUE (provider, provider_domain_id)
);

-- Wspolne skrzynki (np. sekretariat@) delegowane wybranym uzytkownikom.
CREATE TABLE sender_addresses (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email         text NOT NULL CHECK (email = lower(email)),
    name          text NOT NULL,
    reply_routing reply_routing,           -- NULL = dziedzicz z ustawien globalnych
    created_by    uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX sender_addresses_email_key ON sender_addresses (email);

CREATE TABLE sender_address_users (
    address_id uuid NOT NULL REFERENCES sender_addresses(id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    granted_by uuid REFERENCES users(id) ON DELETE SET NULL,
    granted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (address_id, user_id)
);
CREATE INDEX sender_address_users_user ON sender_address_users (user_id);

-- Numery SMS u operatora. two_way = mozna na nie odpisac (SMSPlanet 2WAY).
-- Przypisanie numeru do uzytkownikow (sms_number_users) usuwa niejednoznacznosc
-- odpowiedzi, gdy kilku nauczycieli pisze do tego samego rodzica.
CREATE TABLE sms_numbers (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider    text NOT NULL,
    number_e164 text NOT NULL UNIQUE CHECK (number_e164 ~ '^\+[1-9][0-9]{6,14}$'),
    label       text NOT NULL DEFAULT '',
    two_way     boolean NOT NULL DEFAULT true,
    is_default  boolean NOT NULL DEFAULT false,
    active      boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX sms_numbers_one_default ON sms_numbers (is_default) WHERE is_default;

CREATE TABLE sms_number_users (
    number_id uuid NOT NULL REFERENCES sms_numbers(id) ON DELETE CASCADE,
    user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (number_id, user_id)
);
CREATE INDEX sms_number_users_user ON sms_number_users (user_id);

-- ---------------------------------------------------------------- kampanie

-- Intencja masowej wysylki. Niezmienna po utworzeniu (poza statusem i licznikami retry).
-- Nadawca, numer SMS i polityka odpowiedzi sa rozstrzygane i zamrazane przy tworzeniu.
CREATE TABLE campaigns (
    id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    subject                text NOT NULL,              -- wylacznie temat e-maila
    body                   text NOT NULL,              -- szablon wspolny dla e-maila i SMS-a
    channels               channel[] NOT NULL CHECK (cardinality(channels) > 0),
    status                 campaign_status NOT NULL DEFAULT 'running',
    created_by             uuid NOT NULL REFERENCES users(id),
    sender_kind            text NOT NULL CHECK (sender_kind IN ('shared', 'own', 'delegated')),
    from_email             text,
    from_name              text,
    sms_number_id          uuid REFERENCES sms_numbers(id) ON DELETE SET NULL,
    sms_from               text,                       -- numer 2WAY albo nazwa alfanumeryczna
    allow_replies          boolean NOT NULL DEFAULT true,
    reply_routing          reply_routing NOT NULL,
    notify_on_reply        notify_mode NOT NULL,
    selected_groups        jsonb NOT NULL DEFAULT '[]',
    selected_recipient_ids uuid[] NOT NULL DEFAULT '{}',
    excluded_recipient_ids uuid[] NOT NULL DEFAULT '{}',
    respect_preferences    boolean NOT NULL DEFAULT false,
    recipient_count        integer NOT NULL DEFAULT 0,
    sms_part_count         integer NOT NULL DEFAULT 0,
    estimated_cost         numeric(12,3) NOT NULL DEFAULT 0,
    idempotency_key        uuid,
    request_hash           text,
    retry_count            integer NOT NULL DEFAULT 0,
    last_retry_at          timestamptz,
    created_at             timestamptz NOT NULL DEFAULT now(),
    finished_at            timestamptz
);
CREATE UNIQUE INDEX campaigns_idempotency_key ON campaigns (created_by, idempotency_key) WHERE idempotency_key IS NOT NULL;
CREATE INDEX campaigns_created_at_idx ON campaigns (created_at DESC, id DESC);
CREATE INDEX campaigns_created_by_idx ON campaigns (created_by, created_at DESC);

-- ---------------------------------------------------------------- rozmowy

-- Watek = (odbiorca, wlasciciel). Kampania nauczyciela X do rodzica R dopisuje sie do
-- otwartego watku (R, X). owner_user_id NULL = kolejka administratora (np. odpowiedz,
-- ktorej nie dalo sie jednoznacznie przypisac). recipient_id NULL = nieznany nadawca
-- (unknown_address trzyma numer/adres, widoczny tylko dla administratora) albo odbiorca
-- usuniety z bazy; usuniecie osoby nie kasuje historii rozmowy, wiec nie ma tu CHECK.
CREATE TABLE conversations (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    recipient_id       uuid REFERENCES recipients(id) ON DELETE SET NULL,
    owner_user_id      uuid REFERENCES users(id) ON DELETE SET NULL,
    origin_campaign_id uuid REFERENCES campaigns(id) ON DELETE SET NULL,
    state              text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'closed', 'archived')),
    unknown_address    text,
    auto_assigned      boolean NOT NULL DEFAULT false,
    last_message_at    timestamptz NOT NULL DEFAULT now(),
    last_inbound_at    timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX conversations_owner_idx ON conversations (owner_user_id, last_message_at DESC);
CREATE INDEX conversations_recipient_idx ON conversations (recipient_id, last_message_at DESC);
CREATE INDEX conversations_unassigned_idx ON conversations (last_message_at DESC) WHERE owner_user_id IS NULL;
-- najwyzej jeden otwarty watek na pare (odbiorca, wlasciciel)
CREATE UNIQUE INDEX conversations_open_pair ON conversations (recipient_id, owner_user_id)
    WHERE state = 'open' AND recipient_id IS NOT NULL AND owner_user_id IS NOT NULL;

-- Wiadomosc jest niezmienna (poza wyczyszczeniem tresci przez retencje).
-- direction 'out': kampania, odpowiedz z aplikacji, kopia odpowiedzi do skrzynki
-- nadawcy (forward) albo powiadomienie o odpowiedzi (notice); 'in': odpowiedz z zewnatrz.
-- body to tresc po personalizacji, wysylana bajt w bajt identycznie kazdym kanalem.
CREATE TABLE messages (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    direction       text NOT NULL CHECK (direction IN ('out', 'in')),
    kind            text NOT NULL CHECK (kind IN ('campaign', 'reply', 'forward', 'notice', 'inbound')),
    campaign_id     uuid REFERENCES campaigns(id) ON DELETE CASCADE,
    author_user_id  uuid REFERENCES users(id) ON DELETE SET NULL,
    channel         channel,                -- 'in': kanal, ktorym przyszla
    subject         text,                   -- tylko e-mail
    body            text,                   -- NULL po wyczyszczeniu przez retencje
    body_stripped   text,                   -- 'in' e-mail: tresc bez cytatu
    idempotency_key uuid,
    email_snapshot  text,                   -- 'out': adres w chwili wysylki
    phone_snapshot  text,                   -- 'out': numer w chwili wysylki
    is_partial      boolean NOT NULL DEFAULT false,
    rfc_message_id  text,                   -- 'in' e-mail: Message-ID odpowiedzi
    in_reply_to     text,
    attachments     jsonb,                  -- tylko metadane: [{"name","type","size"}]
    position        integer NOT NULL DEFAULT 0, -- kolejnosc odbiorcy w kampanii
    created_at      timestamptz NOT NULL DEFAULT now(),
    redacted_at     timestamptz,            -- retencja wyczyscila tresc
    CONSTRAINT messages_direction_kind CHECK (
        (direction = 'in' AND kind = 'inbound') OR (direction = 'out' AND kind <> 'inbound')),
    CONSTRAINT messages_campaign_kind CHECK ((kind = 'campaign') = (campaign_id IS NOT NULL))
);
CREATE INDEX messages_conversation_idx ON messages (conversation_id, created_at, id);
-- jedna wiadomosc kampanii na watek (= na odbiorce)
CREATE UNIQUE INDEX messages_campaign_conversation ON messages (campaign_id, conversation_id) WHERE campaign_id IS NOT NULL;
CREATE INDEX messages_campaign_position ON messages (campaign_id, position) WHERE campaign_id IS NOT NULL;
CREATE UNIQUE INDEX messages_idempotency ON messages (author_user_id, idempotency_key) WHERE idempotency_key IS NOT NULL;
-- dedup odpowiedzi e-mail, ktore operator dostarczyl dwa razy
CREATE UNIQUE INDEX messages_inbound_rfc ON messages (rfc_message_id) WHERE direction = 'in' AND rfc_message_id IS NOT NULL;

CREATE TABLE conversation_reads (
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    last_read_at    timestamptz NOT NULL,
    PRIMARY KEY (user_id, conversation_id)
);

-- Token w Reply-To: r+<token>@<domena odpowiedzi>. Losowy, nie wynika z ID.
CREATE TABLE reply_tokens (
    token           text PRIMARY KEY CHECK (token ~ '^[a-z0-9]{16,64}$'),
    conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz
);
CREATE INDEX reply_tokens_conversation_idx ON reply_tokens (conversation_id);

-- ---------------------------------------------------------------- outbox

-- Jedno zadanie wysylki = jedna wiadomosc wychodzaca jednym kanalem. Tabela jest zarazem
-- kolejka: worker pobiera wiersze 'queued' przez FOR UPDATE SKIP LOCKED, ustawia
-- 'sending' z lease (locked_until) i dopiero po commicie wola operatora.
-- provider jest przypiety przy utworzeniu, wiec zmiana operatora w panelu nie przenosi
-- rozpoczetej wysylki. SMSPlanet zwraca jeden messageId na zadanie z wieloma adresatami,
-- dlatego raport dopasowujemy po (provider, provider_message_id, to_address).
CREATE TABLE deliveries (
    id                        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    message_id                uuid NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
    channel                   channel NOT NULL,
    provider                  text NOT NULL,
    status                    delivery_status NOT NULL DEFAULT 'queued',
    simulated                 boolean NOT NULL DEFAULT false,
    to_address                text NOT NULL,        -- E.164 albo lower(email)
    from_address              text NOT NULL,        -- numer/nazwa SMS albo adres From
    reply_to                  text,
    attempts                  integer NOT NULL DEFAULT 0,
    next_attempt_at           timestamptz NOT NULL DEFAULT now(),
    locked_until              timestamptz,
    locked_by                 text,
    send_solo                 boolean NOT NULL DEFAULT false, -- SMS: nie lacz z innymi adresatami
    provider_message_id       text,
    rfc_message_id            text,                 -- nasz Message-ID e-maila
    parts                     integer,
    billed_parts              integer,
    billed_parts_before_retry integer NOT NULL DEFAULT 0 CHECK (billed_parts_before_retry >= 0),
    error_class               error_class,
    error_code                text,
    error_detail              text,                 -- bez PII, tylko do wyswietlenia
    queued_at                 timestamptz NOT NULL DEFAULT now(),
    sent_at                   timestamptz,
    delivered_at              timestamptz,
    updated_at                timestamptz NOT NULL DEFAULT now(),
    UNIQUE (message_id, channel),
    CONSTRAINT deliveries_lease CHECK ((status = 'sending') = (locked_until IS NOT NULL))
);
CREATE INDEX deliveries_claim_idx ON deliveries (channel, next_attempt_at) WHERE status = 'queued';
CREATE INDEX deliveries_lease_idx ON deliveries (locked_until) WHERE status = 'sending';
CREATE UNIQUE INDEX deliveries_provider_message ON deliveries (provider, provider_message_id, to_address)
    WHERE provider_message_id IS NOT NULL;
CREATE UNIQUE INDEX deliveries_rfc_message_id ON deliveries (rfc_message_id) WHERE rfc_message_id IS NOT NULL;
-- korelacja odpowiedzi SMS: ostatnia wysylka na ten numer z tego numeru 2WAY
CREATE INDEX deliveries_sms_correlation ON deliveries (to_address, from_address, sent_at DESC) WHERE channel = 'sms';
-- reconcile: wyslane, bez raportu
CREATE INDEX deliveries_reconcile_idx ON deliveries (provider, sent_at) WHERE status = 'sent';

-- Kanal wstrzymany po bledzie konfiguracji (zly klucz, brak srodkow). Zadania czekaja
-- w kolejce, az administrator wznowi kanal.
CREATE TABLE channel_pauses (
    channel     channel PRIMARY KEY,
    provider    text NOT NULL,
    reason_code text NOT NULL,
    paused_at   timestamptz NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------- inbox

-- Wszystko, co przychodzi od operatorow (raporty doreczen, SMS-y i e-maile przychodzace),
-- najpierw trafia tu w surowej postaci, a webhook od razu odpowiada 200. Processor
-- przetwarza wiersze pozniej; brak dopasowania = ponowienie, po N probach 'dead'.
-- Unikalny dedup_key czyni webhooki idempotentnymi (operatorzy dostarczaja at-least-once).
CREATE TABLE provider_events (
    id              bigserial PRIMARY KEY,
    provider        text NOT NULL,
    kind            text NOT NULL CHECK (kind IN ('status', 'inbound_sms', 'inbound_email')),
    dedup_key       text NOT NULL,
    received_at     timestamptz NOT NULL DEFAULT now(),
    content_type    text NOT NULL DEFAULT '',
    payload         bytea,                  -- NULL po wyczyszczeniu przez retencje
    payload_size    integer NOT NULL,
    state           text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'retry', 'done', 'dead')),
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    locked_until    timestamptz,
    last_error      text,                   -- bez PII
    result_ref      text,                   -- np. id wiadomosci albo zadania wysylki
    processed_at    timestamptz,
    UNIQUE (provider, kind, dedup_key)
);
CREATE INDEX provider_events_work_idx ON provider_events (next_attempt_at) WHERE state IN ('pending', 'retry');
CREATE INDEX provider_events_state_idx ON provider_events (state, received_at DESC);

COMMIT;
