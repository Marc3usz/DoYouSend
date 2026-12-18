# Wdraza DoYouSend na serwer przez SSH: buduje obrazy na tym komputerze, wysyla je
# razem z deploy/ i migracjami, a na serwerze uruchamia server-setup.sh (swap,
# Docker, zapora, hasla, start, codzienna kopia). Ponowne uruchomienie = aktualizacja.
#
# Uzycie (PowerShell, z dowolnego katalogu):
#   powershell -ExecutionPolicy Bypass -File deploy\wdroz.ps1 -Server root@203.0.113.10 [-Domain szkola.example]
# Adres mozna tez trzymac w zmiennych srodowiskowych DOYOUSEND_SERVER i DOYOUSEND_DOMAIN.
# Nie wpisuj adresu serwera do tego pliku: plik jest w repozytorium.
#
# Wymaga: Docker Desktop (uruchomiony), logowanie na serwer kluczem SSH.

param(
    [string]$Server = $env:DOYOUSEND_SERVER, # np. root@203.0.113.10 albo nazwa z ~/.ssh/config
    [string]$Domain = $env:DOYOUSEND_DOMAIN  # puste = <ip>.sslip.io; wlasna domena: rekord A na IP serwera
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot
$Tmp = Join-Path $env:TEMP "doyousend-deploy"
$ImagesTar = Join-Path $Tmp "doyousend-images.tar"
$AppTgz = Join-Path $Tmp "doyousend-app.tgz"

# Wartosc w apostrofach dla zdalnego basha (apostrof w nazwisku nie psuje polecenia).
function ShQuote([string]$value) { "'" + ($value -replace "'", "'\''") + "'" }
function Step($text) { Write-Host "`n==> $text" -ForegroundColor Cyan }
function Run {
    # Uruchamia program i przerywa skrypt, gdy zwroci blad.
    & $args[0] @($args | Select-Object -Skip 1)
    if ($LASTEXITCODE -ne 0) { throw "Polecenie nie powiodlo sie: $($args -join ' ')" }
}

if ([string]::IsNullOrWhiteSpace($Server)) { throw "Podaj adres serwera: -Server root@203.0.113.10 (albo zmienna DOYOUSEND_SERVER)." }

Step "Polaczenie z $Server"
$arch = (ssh -o BatchMode=yes -o ConnectTimeout=10 $Server "uname -m").Trim()
if ($LASTEXITCODE -ne 0) { throw "Nie moge sie zalogowac kluczem SSH na $Server." }
if ($arch -ne "x86_64") { throw "Serwer ma architekture $arch; ten skrypt buduje obrazy dla x86_64." }
Write-Host "ok, $arch"

Step "Budowanie obrazow (na tym komputerze, serwer nic nie buduje)"
Run docker build --platform linux/amd64 -t doyousend/api:latest (Join-Path $Root "backend")
Run docker build --platform linux/amd64 -t doyousend/web:latest (Join-Path $Root "frontend")

Step "Pakowanie"
New-Item -ItemType Directory -Force -Path $Tmp | Out-Null
Remove-Item -Force -ErrorAction SilentlyContinue $ImagesTar, $AppTgz
Run docker save -o $ImagesTar doyousend/api:latest doyousend/web:latest
# Tylko to, czego serwer potrzebuje; lokalne .env i kopie nigdy nie wyjezdzaja.
Run "$env:SystemRoot\System32\tar.exe" -czf $AppTgz -C $Root `
    --exclude=deploy/.env --exclude=deploy/backups --exclude=deploy/compose.override.yml `
    deploy scripts backend/migrations
"{0:N0} MB obrazow, {1:N0} KB plikow" -f ((Get-Item $ImagesTar).Length / 1MB), ((Get-Item $AppTgz).Length / 1KB)

Step "Wysylanie na serwer"
Run scp -q $ImagesTar $AppTgz "${Server}:/tmp/"

Step "Konfiguracja serwera i start"
$remote = "tar -xzf /tmp/doyousend-app.tgz -C /tmp deploy/server-setup.sh && DOMAIN=$(ShQuote $Domain) bash /tmp/deploy/server-setup.sh; rc=`$?; rm -rf /tmp/deploy; exit `$rc"
$out = @()
ssh $Server $remote | Tee-Object -Variable out
if ($LASTEXITCODE -ne 0) { throw "Konfiguracja na serwerze nie powiodla sie (komunikat powyzej)." }
Remove-Item -Recurse -Force $Tmp

$url = ($out | Where-Object { $_ -like "URL: *" } | Select-Object -Last 1) -replace "^URL: ", ""
if ($out -contains "NEEDS_ADMIN") {
    Step "Pierwsze konto administratora"
    $email = Read-Host "E-mail administratora (login)"
    $name = Read-Host "Imie i nazwisko"
    Write-Host "Teraz serwer zapyta o haslo (min. 12 znakow); nie bedzie go widac przy wpisywaniu."
    $sudo = if ((ssh $Server "id -u").Trim() -eq "0") { "" } else { "sudo " }
    ssh -t $Server "cd /opt/doyousend/deploy && ${sudo}docker compose exec api create-admin -email $(ShQuote $email) -name $(ShQuote $name)"
    if ($LASTEXITCODE -ne 0) {
        Write-Host "Konto nie powstalo. Mozna to powtorzyc na serwerze: cd /opt/doyousend/deploy && docker compose exec api create-admin -email ... -name ..." -ForegroundColor Yellow
    }
}

Write-Host "`nGotowe: $url" -ForegroundColor Green
Write-Host "Pierwsze otwarcie moze potrwac kilkanascie sekund (Caddy pobiera certyfikat HTTPS)."
Write-Host "Wysylka startuje w trybie testowym (DRY_RUN) - prawdziwa wysylka dopiero w panelu, za zgoda opiekuna projektu."
