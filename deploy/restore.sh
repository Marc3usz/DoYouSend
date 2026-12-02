#!/bin/sh
# Odtwarza baze ze zrzutu backup.sh: ./restore.sh backups/doyousend_2026-11-27_020000.dump
# NADPISUJE obecne dane. Na czas odtwarzania API i UI sa zatrzymane.
set -eu
cd "$(dirname "$0")"
# Inny projekt albo plik env: COMPOSE="docker compose -p nazwa --env-file plik" ./restore.sh
COMPOSE="${COMPOSE:-docker compose}"
dump="${1:?podaj plik zrzutu, np. backups/doyousend_....dump}"
[ -f "$dump" ] || { echo "Nie ma pliku $dump"; exit 1; }

printf 'Obecna baza zostanie zastapiona zawartoscia %s. Wpisz ODTWORZ, aby kontynuowac: ' "$dump"
read -r answer
[ "$answer" = "ODTWORZ" ] || { echo "Przerwano."; exit 1; }

$COMPOSE stop caddy web api
$COMPOSE exec -T db pg_restore -U doyousend -d doyousend --clean --if-exists --no-owner < "$dump"
$COMPOSE up -d --wait
echo "Gotowe. Jesli odtwarzasz na nowym serwerze, przywroc tez klucz (docs/wdrozenie.md)."
