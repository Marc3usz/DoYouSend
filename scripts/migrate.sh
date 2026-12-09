#!/bin/sh
# Stosuje migracje z backend/migrations w kolejnosci numerycznej.
# Zastosowane migracje sa zapisywane w tabeli schema_migrations razem z suma kontrolna
# pliku (sha256), wiec skrypt jest idempotentny i wykrywa dwa bledy:
#   - plik zastosowany wczesniej zmienil sie (zasada: nie edytuj zastosowanej migracji),
#   - baza pochodzi ze starego schematu (wersja w bazie, ktorej nie ma w katalogu,
#     albo zapis bez sumy kontrolnej sprzed schematu bazowego 2.0).
# W obu przypadkach przerywa; baze bez danych do zachowania czysci `make db-reset`.
# Zwykly sh (bez bashowych rozszerzen): ten sam skrypt uruchamia `make migrate` na hoscie
# i usluga `migrate` w docker-compose.yml, ktora podaje wlasne polecenie w PSQL.
set -eu
cd "$(dirname "$0")/.."
PSQL="${PSQL:-docker compose exec -T db psql -v ON_ERROR_STOP=1 -U doyousend -d doyousend}"

stale() {
  echo "BLAD: $1" >&2
  echo "Baza ma inny schemat niz pliki w backend/migrations. Jesli nie ma w niej danych" >&2
  echo "do zachowania, wyczysc ja: make db-reset RESET=tak (na serwerze: docs/wdrozenie.md)." >&2
  exit 1
}

$PSQL -c "SET client_min_messages = warning; CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now());" >/dev/null
$PSQL -c "SET client_min_messages = warning; ALTER TABLE schema_migrations ADD COLUMN IF NOT EXISTS checksum text;" >/dev/null

# Wersje w bazie, ktorych nie ma juz w katalogu.
for version in $($PSQL -tAc "SELECT version FROM schema_migrations ORDER BY version;"); do
  [ -e "backend/migrations/$version" ] || stale "w bazie jest migracja $version, ktorej nie ma w katalogu."
done

for file in backend/migrations/*.sql; do
  [ -e "$file" ] || continue
  version="$(basename "$file")"
  sum="$(sha256sum "$file" | cut -d ' ' -f 1)"
  applied="$($PSQL -tAc "SELECT coalesce(checksum, 'brak') FROM schema_migrations WHERE version = '$version';")"
  if [ -n "$applied" ]; then
    [ "$applied" = "$sum" ] || stale "migracja $version zmienila sie po zastosowaniu (inna suma kontrolna)."
    echo "  pominieto  $version"
    continue
  fi
  echo "  stosuje    $version"
  $PSQL < "$file"
  $PSQL -c "INSERT INTO schema_migrations (version, checksum) VALUES ('$version', '$sum');" >/dev/null
done
echo "Migracje aktualne."
