#!/bin/sh
# Kopia zapasowa: zrzut bazy i klucz szyfrujacy klucze API z panelu.
# Uruchamiaj w katalogu deploy/ (np. z crona: 0 2 * * * cd /srv/doyousend/deploy && ./backup.sh).
# Zostawia ostatnie KEEP kopii (domyslnie 14). Przenos kopie tez poza serwer.
set -eu
cd "$(dirname "$0")"
# Inny projekt albo plik env: COMPOSE="docker compose -p nazwa --env-file plik" ./backup.sh
COMPOSE="${COMPOSE:-docker compose}"
KEEP="${KEEP:-14}"
stamp="$(date +%Y-%m-%d_%H%M%S)"
mkdir -p backups
umask 077

$COMPOSE exec -T db pg_dump -U doyousend -Fc doyousend > "backups/doyousend_$stamp.dump"
echo "baza:  backups/doyousend_$stamp.dump"

# Klucz z pliku na wolumenie; gdy klucz jest w SETTINGS_ENCRYPTION_KEY, pliku nie ma
# i wystarczy kopia deploy/.env.
if $COMPOSE exec -T api test -f /data/settings.key 2>/dev/null; then
  $COMPOSE exec -T api cat /data/settings.key > "backups/settings_$stamp.key"
  echo "klucz: backups/settings_$stamp.key"
fi

# Rotacja: najstarsze ponad KEEP.
for pattern in 'doyousend_*.dump' 'settings_*.key'; do
  # shellcheck disable=SC2012
  ls -1t backups/$pattern 2>/dev/null | tail -n +"$((KEEP + 1))" | while read -r old; do rm -f "$old"; done
done
