#!/usr/bin/env bash
# Przygotowuje serwer i uruchamia (albo aktualizuje) DoYouSend. Wola go wdroz.ps1
# przez SSH, po wgraniu /tmp/doyousend-app.tgz (deploy/, scripts/, migracje)
# i /tmp/doyousend-images.tar (gotowe obrazy). Mozna go uruchamiac wiele razy:
# pierwszy raz instaluje, kolejne aktualizuja (z kopia bazy przed zmiana).
#
# Zmienne:
#   DOMAIN   domena aplikacji; pusta = <ip-serwera>.sslip.io (dziala bez wlasnej domeny)
#   APP_DIR  katalog aplikacji, domyslnie /opt/doyousend
set -euo pipefail

APP_DIR="${APP_DIR:-/opt/doyousend}"
# Compose prefers the process environment over deploy/.env, even an empty value,
# so the requested domain is kept here and the variable leaves the environment.
REQUESTED_DOMAIN="${DOMAIN:-}"
unset DOMAIN
APP_TGZ=/tmp/doyousend-app.tgz
IMAGES_TAR=/tmp/doyousend-images.tar
SUDO=""
if [ "$(id -u)" -ne 0 ]; then SUDO="sudo"; fi

step() { printf '\n==> %s\n' "$*"; }

# Adres i port, przez ktore przyszlo to polaczenie SSH: z nich bierzemy publiczny
# IP (dla sslip.io) i port SSH, ktorego zapora nie moze zamknac.
read -r _ _ SERVER_IP SSH_PORT <<<"${SSH_CONNECTION:-- - - 22}"

step "Swap (2 GB), zeby chwilowe skoki pamieci nie wylaczaly kontenerow"
# Called as a condition, where set -e does not apply: every step is chained.
add_swap() {
  { [ -f /swapfile ] || $SUDO fallocate -l 2G /swapfile || $SUDO dd if=/dev/zero of=/swapfile bs=1M count=2048 status=none; } &&
    $SUDO chmod 600 /swapfile &&
    $SUDO mkswap /swapfile >/dev/null &&
    $SUDO swapon /swapfile || return 1
  grep -q '^/swapfile ' /etc/fstab || echo '/swapfile none swap sw 0 0' | $SUDO tee -a /etc/fstab >/dev/null
  echo 'vm.swappiness=10' | $SUDO tee /etc/sysctl.d/99-doyousend-swap.conf >/dev/null
  $SUDO sysctl -q -p /etc/sysctl.d/99-doyousend-swap.conf || true
}
if [ -n "$($SUDO swapon --show --noheadings 2>/dev/null)" ]; then
  echo "swap juz jest"
elif add_swap; then
  echo "dodano /swapfile"
else
  # Niektore VPS-y (kontenery) nie pozwalaja na swap; limity z compose.lowmem.yml
  # i tak trzymaja aplikacje w 1 GB.
  $SUDO swapoff /swapfile 2>/dev/null || true
  $SUDO rm -f /swapfile
  echo "UWAGA: nie udalo sie wlaczyc swapu - dzialam bez niego"
fi

step "Docker"
if ! command -v docker >/dev/null 2>&1; then
  # Oficjalny skrypt instalacyjny Dockera (Docker Engine + wtyczka compose).
  curl -fsSL https://get.docker.com | $SUDO sh
fi
$SUDO systemctl enable --now docker >/dev/null 2>&1 || true
$SUDO docker compose version

step "Zapora (ufw): SSH na porcie $SSH_PORT, HTTP i HTTPS"
if command -v ufw >/dev/null 2>&1; then
  $SUDO ufw allow "$SSH_PORT/tcp" >/dev/null
  $SUDO ufw allow 80/tcp >/dev/null
  $SUDO ufw allow 443/tcp >/dev/null
  $SUDO ufw allow 443/udp >/dev/null
  $SUDO ufw --force enable >/dev/null
  $SUDO ufw status | head -n 12
else
  echo "brak ufw - ustaw zapore u dostawcy (porty $SSH_PORT, 80, 443)"
fi

step "Pliki aplikacji -> $APP_DIR"
$SUDO mkdir -p "$APP_DIR"
# Nadpisuje kod i skrypty; deploy/.env i deploy/backups zostaja nietkniete.
$SUDO tar -xzf "$APP_TGZ" -C "$APP_DIR"
$SUDO find "$APP_DIR/deploy" "$APP_DIR/scripts" -name '*.sh' -exec chmod +x {} +
# A tar made on Windows carries world-writable modes; root's cron runs backup.sh
# from here, so nobody else may change these files.
$SUDO chmod -R go-w "$APP_DIR"
cd "$APP_DIR/deploy"

FIRST_INSTALL=0
if [ ! -f .env ]; then
  FIRST_INSTALL=1
  step "Pierwsza instalacja: deploy/.env z losowymi haslami"
  domain="$REQUESTED_DOMAIN"
  if [ -z "$domain" ]; then
    # sslip.io dziala tylko z publicznym IPv4; przez VPN, jump host albo IPv6 trzeba podac domene.
    if ! echo "$SERVER_IP" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$' \
      || echo "$SERVER_IP" | grep -Eq '^(10\.|127\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.|100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])\.)'; then
      echo "Polaczenie SSH przyszlo z adresu $SERVER_IP, ktory nie jest publicznym IPv4." >&2
      echo "Podaj domene: wdroz.ps1 -Domain szkola.example (rekord A na IP serwera)." >&2
      exit 1
    fi
    domain="$(echo "$SERVER_IP" | tr '.' '-').sslip.io"
    echo "bez wlasnej domeny: $domain (sslip.io kieruje te nazwe na IP serwera)"
  fi
  umask 077
  $SUDO tee .env >/dev/null <<EOF
# Wygenerowane przez server-setup.sh $(date +%F). Hasla sa tylko tutaj - zrob ich kopie.
DOMAIN=$domain
POSTGRES_PASSWORD=$(openssl rand -hex 24)
SETTINGS_ENCRYPTION_KEY=$(openssl rand -base64 32)
DRY_RUN=true
DRY_RUN_LOCK=false
# Serwer z 1 GB RAM: limity pamieci z compose.lowmem.yml.
COMPOSE_FILE=compose.yml:compose.lowmem.yml
EOF
  $SUDO chmod 600 .env
else
  if [ -n "$REQUESTED_DOMAIN" ] && ! $SUDO grep -qx "DOMAIN=$REQUESTED_DOMAIN" .env; then
    step "Zmiana domeny na $REQUESTED_DOMAIN"
    $SUDO sed -i "s|^DOMAIN=.*|DOMAIN=$REQUESTED_DOMAIN|" .env
  fi
  if $SUDO docker compose ps --status running --services 2>/dev/null | grep -qx db; then
    step "Kopia bazy przed aktualizacja"
    $SUDO ./backup.sh
  fi
fi

step "Obrazy aplikacji"
$SUDO docker load -i "$IMAGES_TAR"
rm -f "$IMAGES_TAR" "$APP_TGZ"

step "Start (migracje, API, interfejs, HTTPS)"
$SUDO docker compose up -d --no-build --remove-orphans --wait
$SUDO docker image prune -f >/dev/null

step "Codzienna kopia zapasowa o 2:30"
cron_line="30 2 * * * cd $APP_DIR/deploy && ./backup.sh >> backups/backup.log 2>&1"
if command -v crontab >/dev/null 2>&1; then
  ( $SUDO crontab -l 2>/dev/null | grep -vF "$APP_DIR/deploy && ./backup.sh" || true; echo "$cron_line" ) | $SUDO crontab -
  echo "ustawiona"
else
  echo "brak crona - zainstaluj cron i dodaj: $cron_line"
fi

step "Stan"
$SUDO docker compose ps --format 'table {{.Service}}\t{{.Status}}'
free -m | head -n 3

admins="$($SUDO docker compose exec -T db psql -U doyousend -d doyousend -tAc "SELECT count(*) FROM users WHERE role = 'admin'" 2>/dev/null || echo 0)"
if [ "${admins:-0}" = "0" ]; then echo "NEEDS_ADMIN"; fi
echo "URL: https://$($SUDO grep '^DOMAIN=' .env | cut -d= -f2-)"
[ "$FIRST_INSTALL" = 1 ] && echo "INSTALLED" || echo "UPDATED"
