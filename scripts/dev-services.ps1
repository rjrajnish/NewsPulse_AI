<#
Runs PostgreSQL 16 (with pgvector) and Redis 8 on Windows without Docker or admin rights.
Everything is downloaded into .dev, listens on localhost only, and is for development use only.

  powershell -ExecutionPolicy Bypass -File scripts\dev-services.ps1 start
  powershell -ExecutionPolicy Bypass -File scripts\dev-services.ps1 stop
#>
param(
  [ValidateSet('start', 'stop')][string]$Action = 'start',
  [string]$Dir = (Join-Path (Split-Path $PSScriptRoot) '.dev'),
  [int]$PgPort = 5432,
  [int]$RedisPort = 6380  # Not 6379, where an older Redis may already be running.
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
$redisVersion = '8.12.2'
$pgBin = Join-Path $Dir 'pg\Library\bin'
$pgData = Join-Path $Dir 'pgdata'
$redisDir = Join-Path $Dir "redis\Redis-$redisVersion-Windows-x64-msys2"
$env:PATH = "$pgBin;$env:PATH"

# Start-Process avoids a hang: servers would otherwise keep this script's output pipe open.
function Invoke-Tool([string]$File, [string]$Arguments) {
  $p = Start-Process -FilePath $File -ArgumentList $Arguments -WindowStyle Hidden -PassThru
  $null = $p.Handle  # Needed for ExitCode in Windows PowerShell.
  $p.WaitForExit()
  return $p.ExitCode
}
function Test-Port([int]$Port) {
  $c = New-Object Net.Sockets.TcpClient
  try { $c.Connect('127.0.0.1', $Port); return $true } catch { return $false } finally { $c.Dispose() }
}

if ($Action -eq 'stop') {
  if (Test-Path "$pgData\postmaster.pid") { $null = Invoke-Tool "$pgBin\pg_ctl.exe" "-D `"$pgData`" -m fast -w stop" }
  if ((Test-Path $redisDir) -and (Test-Port $RedisPort)) { $null = Invoke-Tool "$redisDir\redis-cli.exe" "-p $RedisPort shutdown" }
  Write-Host 'Stopped.'
  exit 0
}

New-Item -ItemType Directory -Force $Dir | Out-Null
$Dir = (Resolve-Path $Dir).Path
if (-not (Test-Path "$pgBin\postgres.exe")) {
  Write-Host 'Downloading PostgreSQL 16 and pgvector from conda-forge...'
  $mm = Join-Path $Dir 'micromamba.exe'
  Invoke-WebRequest -UseBasicParsing 'https://github.com/mamba-org/micromamba-releases/releases/latest/download/micromamba-win-64.exe' -OutFile $mm
  $env:MAMBA_ROOT_PREFIX = Join-Path $Dir 'mamba'
  if ((Invoke-Tool $mm "create -y -q -p `"$Dir\pg`" -c conda-forge --override-channels postgresql=16 pgvector") -ne 0) { throw 'The PostgreSQL download failed.' }
}
if (-not (Test-Path "$redisDir\redis-server.exe")) {
  Write-Host "Downloading Redis $redisVersion (redis-windows build)..."
  $zip = Join-Path $Dir 'redis.zip'
  Invoke-WebRequest -UseBasicParsing "https://github.com/redis-windows/redis-windows/releases/download/$redisVersion/Redis-$redisVersion-Windows-x64-msys2.zip" -OutFile $zip
  Expand-Archive -Force $zip (Join-Path $Dir 'redis')
}

$running = (Test-Path $pgData) -and ((Invoke-Tool "$pgBin\pg_ctl.exe" "-D `"$pgData`" status") -eq 0)
if (-not $running) {
  if (Test-Port $PgPort) { throw "Port $PgPort is in use. Pass -PgPort with a free port." }
  if (-not (Test-Path $pgData)) {
    if ((Invoke-Tool "$pgBin\initdb.exe" "-D `"$pgData`" -U newspulse -A trust -E UTF8 --locale=en-US") -ne 0) { throw 'initdb failed.' }
  }
  if ((Invoke-Tool "$pgBin\pg_ctl.exe" "-D `"$pgData`" -o `"-p $PgPort -h localhost`" -l `"$Dir\postgres.log`" -w start") -ne 0) { throw "PostgreSQL did not start. See $Dir\postgres.log" }
}
# This fails harmlessly when the database already exists.
$null = Invoke-Tool "$pgBin\createdb.exe" "-h localhost -p $PgPort -U newspulse newspulse"
if ((Invoke-Tool "$pgBin\psql.exe" "-h localhost -p $PgPort -U newspulse -d newspulse -c `"SELECT 1`"") -ne 0) { throw 'The newspulse database is not reachable.' }

if (-not (Test-Port $RedisPort)) {
  $dump = New-Item -ItemType Directory -Force (Join-Path $Dir 'redisdata')
  Start-Process -FilePath "$redisDir\redis-server.exe" -WorkingDirectory $dump.FullName -WindowStyle Hidden `
    -ArgumentList "--port $RedisPort --bind 127.0.0.1 --appendonly yes"
  for ($i = 0; $i -lt 50 -and -not (Test-Port $RedisPort); $i++) { Start-Sleep -Milliseconds 100 }
  if (-not (Test-Port $RedisPort)) { throw 'Redis did not start.' }
}
Write-Host "Ready. Put these in .env:"
Write-Host "DATABASE_URL=postgres://newspulse@localhost:$PgPort/newspulse?sslmode=disable"
Write-Host "REDIS_URL=redis://localhost:$RedisPort/0"
