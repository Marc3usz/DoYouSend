-- 0014_contact_preferences: preferowany kanal kontaktu odbiorcy i wysylka wedle preferencji.
--   recipients.contact_preference  'email' albo 'sms'; NULL = brak preferencji. Istniejacy
--                                  odbiorcy dostaja NULL (preferencje uzupelnia administrator).
--   message_batches.respect_preferences
--                                  true = wysylka wedle preferencji: odbiorca z preferencja dostaje
--                                  wiadomosc jej kanalem (albo drugim, gdy ten nie dziala), a
--                                  odbiorca bez preferencji kanalami z message_batches.channels
--                                  (droga zapasowa). false = wszyscy kanalami z channels, jak dotad.

BEGIN;

ALTER TABLE recipients
    ADD COLUMN contact_preference text
        CONSTRAINT recipients_contact_preference_valid
        CHECK (contact_preference IN ('email', 'sms'));

ALTER TABLE message_batches
    ADD COLUMN respect_preferences boolean NOT NULL DEFAULT false;

COMMIT;
