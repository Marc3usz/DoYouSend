-- 0005_messages_stored_at: kiedy wiadomosc trafila do bazy, do liczenia retencji.
--
-- created_at odpowiedzi e-mail pochodzi z naglowka Date, wiec zalezy od zegara nadawcy:
-- telefon ustawiony rok wstecz sprawilby, ze retencja usunelaby swieza odpowiedz.
-- Istniejace wiersze dostaja chwile migracji, czyli retencja usunie je pozniej, nigdy wczesniej.
ALTER TABLE messages ADD COLUMN stored_at timestamptz NOT NULL DEFAULT now();
DROP INDEX messages_retention_idx;
CREATE INDEX messages_retention_idx ON messages (stored_at) WHERE redacted_at IS NULL AND kind <> 'campaign';
