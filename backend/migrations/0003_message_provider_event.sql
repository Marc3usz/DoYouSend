-- 0003_message_provider_event: ktore zdarzenie operatora utworzylo wiadomosc.
--
-- Procesor moze przetworzyc to samo zdarzenie drugi raz (zapis "done" nie udal sie po
-- zatwierdzeniu odpowiedzi, drugi proces API po wygasnieciu dzierzawy). Unikalny indeks
-- sprawia, ze odpowiedz SMS albo odpowiedz pracownika ze skrzynki nie powstanie (i nie
-- zostanie wyslana) dwa razy.
ALTER TABLE messages ADD COLUMN provider_event_id bigint REFERENCES provider_events (id) ON DELETE SET NULL;
CREATE UNIQUE INDEX messages_provider_event ON messages (provider_event_id) WHERE provider_event_id IS NOT NULL;
