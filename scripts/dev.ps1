<#
Runs the whole project: Postgres and Redis (if needed), migrations, API, worker and frontend.
Press Ctrl+C to stop the API, worker and frontend.

  run.bat                    or: powershell -ExecutionPolicy Bypass -File scripts\dev.ps1
  run.bat -StopServices      also stops Postgres and Redis on exit

Without a .env, it creates one with the fake AI provider and demo articles.
  Without any users, it creates admin@example.com and prints the password.
#>
param([switch]$StopServices)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
$backend = Join-Path $root 'backend'
$frontend = Join-Path $root 'frontend'
$envFile = Join-Path $root '.env'
$services = Join-Path $PSScriptRoot 'dev-services.ps1'

function Test-Port([int]$Port) {
  $c = New-Object Net.Sockets.TcpClient
  try { $c.Connect('localhost', $Port); return $true } catch { return $false } finally { $c.Dispose() }
}
function Invoke-Step([string]$Name, [string]$Dir, [scriptblock]$Command) {
  Write-Host "== $Name" -ForegroundColor Cyan
  Push-Location $Dir
  try { & $Command; if ($LASTEXITCODE -ne 0) { throw "$Name failed." } } finally { Pop-Location }
}
function Get-Setting([string]$Name, [string]$Default) {
  $value = [Environment]::GetEnvironmentVariable($Name)  # Real variables win, as in the Go programs.
  if (-not $value) {
    $line = Get-Content $envFile | Where-Object { $_ -match "^\s*$Name\s*=" } | Select-Object -Last 1
    if ($line) { $value = ($line -split '=', 2)[1].Trim().Trim('"', "'") }
  }
  if ($value) { return $value }
  return $Default
}

foreach ($tool in 'go', 'node', 'npm') {
  if (-not (Get-Command $tool -ErrorAction SilentlyContinue)) { throw "$tool is not installed or not on PATH." }
}

if (-not (Test-Path $envFile)) {
  $bytes = New-Object byte[] 32
  $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
  $rng.GetBytes($bytes)
  $set = @{
    DATABASE_URL = 'postgres://newspulse@localhost:5432/newspulse?sslmode=disable'
    REDIS_URL = 'redis://localhost:6380/0'
    JWT_SECRET = -join ($bytes | ForEach-Object { $_.ToString('x2') })
    LLM_PROVIDER_ORDER = 'fake'; EMBEDDING_PROVIDER = 'fake'
    CLUSTER_THRESHOLD = '0.35'; RAG_MIN_SIMILARITY = '0.2'
  }
  $lines = Get-Content "$envFile.example" | ForEach-Object {
    $key = ($_ -split '=', 2)[0]
    if ($set.ContainsKey($key)) { "$key=$($set[$key])" } else { $_ }
  }
  [IO.File]::WriteAllLines($envFile, [string[]]$lines)  # UTF-8 without BOM, which the .env parser needs.
  Write-Host 'Created .env with the fake AI provider. Edit it later to add real API keys.' -ForegroundColor Yellow
}

$apiPort = [int]((Get-Setting 'HTTP_ADDR' ':8080') -split ':')[-1]
foreach ($port in $apiPort, 5173) {
  if (Test-Port $port) { throw "Port $port is already in use. Is the project already running?" }
}

# Start the local services only when .env points at this machine and nothing is listening there.
$db = [Uri](Get-Setting 'DATABASE_URL' '')
$redis = [Uri](Get-Setting 'REDIS_URL' '')
$pgPort = if ($db.Port -gt 0) { $db.Port } else { 5432 }
$redisPort = if ($redis.Port -gt 0) { $redis.Port } else { 6379 }
$local = 'localhost', '127.0.0.1'
$needPg = $db.Host -in $local -and -not (Test-Port $pgPort)
$needRedis = $redis.Host -in $local -and -not (Test-Port $redisPort)
if ($needPg -or $needRedis) {
  Write-Host '== Starting Postgres and Redis (the first time downloads them)' -ForegroundColor Cyan
  & $services start -PgPort $pgPort -RedisPort $redisPort | Out-Null
}

Invoke-Step 'Building the backend' $backend { go build -o bin/ ./cmd/... }
Invoke-Step 'Applying migrations' $backend { & .\bin\migrate.exe up }
if (-not (Test-Path (Join-Path $frontend 'node_modules'))) {
  Invoke-Step 'Installing frontend packages' $frontend { npm install --no-fund --no-audit }
}
# Creates the admin only when there are no users yet. Demo articles are for the fake provider only.
$seed = @('-if-empty', '-email', 'admin@example.com', '-role', 'admin')
if ((Get-Setting 'LLM_PROVIDER_ORDER' '') -eq 'fake') { $seed += '-demo' }
Invoke-Step 'Checking for a first user (a new password is shown only once)' $backend { & .\bin\seed.exe @seed }

$env:API_TARGET = "http://127.0.0.1:$apiPort"
$running = @()
try {
  $running += Start-Process "$backend\bin\api.exe" -WorkingDirectory $backend -NoNewWindow -PassThru
  $running += Start-Process "$backend\bin\worker.exe" -WorkingDirectory $backend -NoNewWindow -PassThru
  $running += Start-Process (Get-Command node).Source -ArgumentList 'node_modules/vite/bin/vite.js --strictPort' -WorkingDirectory $frontend -NoNewWindow -PassThru
  Write-Host "`nOpen http://localhost:5173 (Ctrl+C stops everything)`n" -ForegroundColor Green
  while (-not ($running | Where-Object HasExited)) { Start-Sleep -Milliseconds 500 }
  Write-Host 'One of the programs stopped, so the others are being stopped too. See the messages above.' -ForegroundColor Red
} finally {
  # Ctrl+C also reaches the programs themselves. Give them time to finish their current work.
  for ($i = 0; $i -lt 20 -and ($running | Where-Object { -not $_.HasExited }); $i++) { Start-Sleep -Milliseconds 250 }
  $running | Where-Object { -not $_.HasExited } | ForEach-Object { taskkill /PID $_.Id /T /F 2>&1 | Out-Null }
  if ($StopServices) { & $services stop -PgPort $pgPort -RedisPort $redisPort }
  Write-Host 'Stopped.'
}
