# Wdrożenie na serwer

Jak postawić DoYouSend na własnym serwerze z prawdziwym adresem i HTTPS. Wszystko
działa w Dockerze: pliki są w katalogu `deploy/`. Praca nad kodem na własnym
komputerze to dalej `make start` z README.

Co dostajesz po `docker compose up` w `deploy/`:

| Usługa    | Co robi                                                          |
|-----------|------------------------------------------------------------------|
| `caddy`   | przyjmuje ruch z internetu, sam pobiera i odnawia certyfikat HTTPS |
| `web`     | interfejs (SvelteKit), przekazuje `/api/*` do API               |
| `api`     | backend w Go i wysyłka w tle                                     |
| `migrate` | przy każdym starcie dokłada brakujące migracje bazy i kończy     |
| `db`      | PostgreSQL 16, niewystawiony na zewnątrz                         |

Webhooki operatorów (`/providers/*`) Caddy kieruje prosto do API.

## Najszybciej: skrypt z Windowsa

`deploy/wdroz.ps1` robi wszystko z punktów 2–4 za jednym razem. Wymaga Docker Desktop
i logowania na serwer kluczem SSH (bez hasła).

1. Uruchom: `powershell -ExecutionPolicy Bypass -File deploy\wdroz.ps1 -Server root@203.0.113.10`.
   Jeśli masz domenę z rekordem `A` na IP serwera, dodaj `-Domain szkola.example`. Adres
   można też ustawić w zmiennych `DOYOUSEND_SERVER` i `DOYOUSEND_DOMAIN`. Nie wpisuj go do
   pliku skryptu, bo plik jest w repozytorium.
2. Bez domeny skrypt potrzebuje publicznego IPv4 serwera (z niego robi adres sslip.io).

Skrypt buduje obrazy na Twoim komputerze (serwer niczego nie kompiluje) i wysyła je razem
z `deploy/` i migracjami. Na serwerze `deploy/server-setup.sh`:

- dodaje 2 GB swapu,
- instaluje Dockera, jeśli go nie ma,
- otwiera w zaporze SSH, 80 i 443 i włącza ufw (reguł dodanych wcześniej nie usuwa),
- tworzy `deploy/.env` z losowymi hasłami, które nigdzie nie wyjeżdżają,
- uruchamia aplikację i ustawia codzienną kopię zapasową o 2:30.

Na końcu skrypt pyta o pierwsze konto administratora. Bez własnej domeny aplikacja dostaje
adres `<ip-serwera>.sslip.io` z prawdziwym certyfikatem HTTPS. Ponowne uruchomienie
skryptu to aktualizacja: najpierw robi kopię bazy, potem podmienia wersję.

**Serwer z 1 GB RAM:** skrypt włącza `deploy/compose.lowmem.yml`, czyli limity pamięci dla
każdego kontenera i Postgresa dostrojonego do małej maszyny. Robi to linia
`COMPOSE_FILE=compose.yml:compose.lowmem.yml` w `deploy/.env`. Aplikacja zużywa przy pracy
ok. 70–130 MB. Budowanie obrazów, które potrzebuje ok. 1 GB, odbywa się na Twoim komputerze.

## 1. Co jest potrzebne

- Serwer z Linuksem (np. VPS): 2 GB RAM wystarczą. Przy 1 GB dodaj swap, bo budowa
  interfejsu chwilowo potrzebuje ok. 1 GB.
- Docker Engine z wtyczką `docker compose` (instrukcja: docs.docker.com/engine/install).
- Domena albo subdomena, np. `powiadomienia.szkola.pl`, z rekordem DNS `A` (i ewentualnie
  `AAAA`) wskazującym na serwer. Rekord musi działać, zanim uruchomisz Caddy, inaczej nie
  dostanie certyfikatu.
- Otwarte porty 80 i 443. Resztę portów zamknij zaporą (np. `ufw allow 22,80,443/tcp`).

## 2. Pierwsze uruchomienie

```bash
git clone <adres repozytorium> /srv/doyousend
cd /srv/doyousend/deploy
cp .env.example .env
chmod 600 .env
nano .env            # DOMAIN, POSTGRES_PASSWORD, SETTINGS_ENCRYPTION_KEY
docker compose up -d --build --wait
docker compose exec api create-admin -email dyrektor@example.test -name "Imię Nazwisko"
```

`create-admin` pyta o hasło (min. 12 znaków). Potem otwórz `https://<twoja domena>` i zaloguj
się. Kolejne konta zakłada się już w aplikacji: Panel administratora → Użytkownicy.

Wartości w `.env`:

- `POSTGRES_PASSWORD`: same litery i cyfry, np. wynik `openssl rand -hex 24`.
- `SETTINGS_ENCRYPTION_KEY`: wynik `openssl rand -base64 32`. Zapisz go też w menedżerze
  haseł szkoły. Szyfruje klucze API wpisane w panelu; bez niego po przeniesieniu bazy trzeba
  je wpisać od nowa.
- `DRY_RUN=true` zostaw. Wysyłkę włącza się w panelu (punkt 3).

## 3. Ustawienie wysyłki

Po starcie aplikacja jest w **trybie testowym**: nic nie trafia do odbiorców. Kolejność:

1. Panel administratora → **Ustawienia wysyłki**. Wybierz SendGrid dla e-maili i SMSPlanet dla
   SMS-ów, wpisz klucze API, nadawcę i numer 2WAY (bez numeru SMS-y wychodzą z nazwy nadawcy
   i nie da się na nie odpisać). W polu „Adres aplikacji” wpisz `https://<domena>` — trafia do
   linków w powiadomieniach o odpowiedziach.
2. Wyślij wiadomość testową z tej samej strony (w trybie testowym nic nie wychodzi).
3. Ustaw webhooki operatorów, żeby historia pokazywała doręczenia, a skrzynka odpowiedzi.
   Tajne tokeny wymyśl sam (np. `openssl rand -hex 24`) i wpisz te same wartości w panelu:
   - SendGrid → Settings → Mail Settings → Event Webhook: adres
     `https://<domena>/providers/email/sendgrid/events`, włącz podpisywanie i wklej klucz
     publiczny w panelu (pole „Klucz publiczny webhooka zdarzeń SendGrid”).
   - SMSPlanet → Webhooki: powiadomienia o statusie na
     `https://<domena>/providers/sms/smsplanet/status`; klucz podpisu (Signature Key) wklej
     w panelu w pole „Klucz podpisu powiadomień o doręczeniu”.
   - SMSPlanet → Odbieranie wiadomości → Ustawienia: przekierowanie odpowiedzi na URL
     `https://<domena>/providers/sms/smsplanet/inbound/<token>` (token z pola „Sekret
     adresu odpowiedzi SMS”).
   - Odpowiedzi e-mail (opcjonalnie): rekord MX osobnej subdomeny (np. `odp.<domena szkoły>`)
     na `mx.sendgrid.net`, w SendGrid → Settings → Inbound Parse host tej subdomeny i URL
     `https://<domena>/providers/email/sendgrid/inbound/<token>` z zaznaczonym „POST the raw,
     full MIME message”; w panelu (sekcja Odpowiedzi) „Domena odpowiedzi e-mail” i „Sekret adresu Inbound Parse”.
     Szczegóły i kierowanie odpowiedzi: `docs/integracje.md`, rozdział 10.
   - Po pierwszej prawdziwej odpowiedzi SMS sprawdź Panel → **Zdarzenia od operatorów**: format
     przekierowania SMSPlanet nie jest udokumentowany, a nierozpoznane żądanie trafi tam do
     zdarzeń martwych (da się je przetworzyć ponownie po poprawce).
4. **Prawdziwą wysyłkę włączasz dopiero za zgodą opiekuna projektu** (`description.md`):
   kafelek „Prawdziwa wysyłka”, zapis, wpisanie `WYSYŁAJ` w okienku.

Serwer pokazowy albo testowy, na którym nikt nie może włączyć wysyłki: w `.env` ustaw
`DRY_RUN_LOCK=true` i zrób `docker compose up -d`.

## 4. Kopie zapasowe

```bash
cd /srv/doyousend/deploy
./backup.sh                      # zrzut bazy + klucz, do deploy/backups/
```

Skrypt zostawia 14 ostatnich kopii (`KEEP=30 ./backup.sh` zmienia liczbę). Codziennie o 2:00
z crona (`crontab -e`):

```
0 2 * * * cd /srv/doyousend/deploy && ./backup.sh >> backups/backup.log 2>&1
```

Kopie trzymaj **także poza serwerem** (np. `rsync` na dysk szkoły). Zrzut zawiera dane
kontaktowe rodziców i uczniów, więc to miejsce też musi być chronione.

Odtwarzanie (nadpisuje obecne dane, pyta o potwierdzenie słowem `ODTWORZ`):

```bash
./restore.sh backups/doyousend_2026-11-27_020000.dump
```

Na nowym serwerze najpierw zrób punkt 2 z tym samym `SETTINGS_ENCRYPTION_KEY`, a potem
odtwórz. Jeśli klucz był w pliku, a nie w `.env`, skopiuj go przed odtworzeniem:
`docker compose cp backups/settings_<data>.key api:/data/settings.key && docker compose restart api`.

## 5. Aktualizacja

```bash
cd /srv/doyousend/deploy
./backup.sh
git pull
docker compose up -d --build --wait
```

Migracje bazy wykonają się same (usługa `migrate`). Gdy coś pójdzie nie tak, wróć do
poprzedniej wersji (`git checkout <poprzedni commit>`, znów `up -d --build --wait`). Jeśli
nowa wersja zmieniła bazę, odtwórz też kopię sprzed aktualizacji.

### Przejście na wersję 2.0 (schemat bazowy, grudzień 2026)

Wersja 2.0 (odpowiedzi SMS i e-mail) ma nowy schemat bazy zamiast migracji 0001–0014. Usługa
`migrate` rozpozna starą bazę i przerwie start z komunikatem. Na serwerze bez danych do
zachowania wyczyść bazę i uruchom aplikację od nowa. Kasujesz wszystko z bazy, także ustawienia
z panelu i konta, więc po starcie załóż administratora i wpisz ustawienia ponownie. Wolumen
`apidata` z kluczem `settings.key` zostaje bez zmian.

```bash
cd /srv/doyousend/deploy
./backup.sh                                   # na wszelki wypadek
docker compose stop api web
docker compose exec -T db psql -U doyousend -d doyousend \
  -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public AUTHORIZATION doyousend;"
docker compose up -d --build --wait           # migrate zastosuje nowy schemat
docker compose exec api create-admin -email ... -name ...
```

Lokalnie to samo robi `make db-reset RESET=tak`.

## 6. Gdy coś nie działa

```bash
docker compose ps                 # wszystko powinno być "healthy" (migrate: "exited (0)")
docker compose logs -f api        # błędy wysyłki i operatorów
docker compose logs caddy         # problemy z certyfikatem
```

- **Brak certyfikatu / błąd HTTPS:** zwykle rekord DNS nie wskazuje jeszcze na serwer albo
  port 80 jest zablokowany. Popraw i zrób `docker compose restart caddy`.
- **„Cross-site POST form submissions are forbidden”:** adres w przeglądarce różni się od
  `DOMAIN` (np. wchodzisz przez `www.`). Wejdź przez adres z `.env` albo ustaw `PUBLIC_URL`.
- **Nie można się zalogować po HTTP:** to celowe, ciasteczko sesji działa tylko po HTTPS.

## 7. Za istniejącym serwerem proxy

Jeśli szkoła ma już nginx albo inny serwer z certyfikatem, pomiń Caddy: utwórz
`deploy/compose.override.yml`

```yaml
services:
  caddy:
    profiles: ["off"]      # nie uruchamiaj
  web:
    ports: ["127.0.0.1:3000:3000"]
  api:
    ports: ["127.0.0.1:8080:8080"]
```

i skieruj w swoim proxy `/providers/` na `127.0.0.1:8080`, a resztę na `127.0.0.1:3000`.
`DOMAIN` zostaw ustawione: z niego powstaje adres, który sprawdza interfejs.
