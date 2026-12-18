-- 0002_delivery_dry_run: dostawa zakolejkowana przy DRY_RUN zostaje symulacja.
--
-- Worker bierze operatora aktualnego w chwili wysylki. Bez tej kolumny wiersz zapisany
-- w trybie testowym, ktory czekal w kolejce (ponowienie, wstrzymany kanal), wyszedlby
-- naprawde po wylaczeniu DRY_RUN (CLAUDE.md, zasada 3). Ponowienie zachowuje te wartosc:
-- kampania testowa pozostaje testowa.
ALTER TABLE deliveries ADD COLUMN dry_run boolean NOT NULL DEFAULT false;
