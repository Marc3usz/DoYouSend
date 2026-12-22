-- 0004_reports_retention: numer proby wysylki, uzgadnianie brakujacych raportow, retencja tresci.
--
-- send_seq rosnie przy kazdym pobraniu wiersza do wysylki i nigdy nie maleje (attempts zeruje
-- sie przy ponowieniu przez czlowieka). Operator e-mail odsyla go w zdarzeniach, wiec spozniony
-- raport o poprzedniej probie nie zmienia statusu nowej.
ALTER TABLE deliveries ADD COLUMN send_seq integer NOT NULL DEFAULT 0;
-- Kiedy ostatnio pytalismy operatora o status wyslanego SMS-a bez raportu: najdawniej
-- sprawdzane ida pierwsze, wiec zaden wiersz nie blokuje kolejki.
ALTER TABLE deliveries ADD COLUMN report_checked_at timestamptz;
-- Retencja szuka starych tresci, ktore jeszcze sa.
CREATE INDEX messages_retention_idx ON messages (created_at) WHERE redacted_at IS NULL AND kind <> 'campaign';
