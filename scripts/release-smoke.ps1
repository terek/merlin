# Smoke-test a Windows binary: scripts/release-smoke.ps1 <binary> <version> [port]
#
# The same checks as scripts/release-smoke.sh. `merlin version` must print the version;
# `merlin serve --no-hooks` against the fixtures (scratch HOME, USERPROFILE and the rest,
# nothing under the real profile) must serve the embedded UI at / and JSON at /api/sessions.
# It passes --no-auto-upgrade: a 0.0.0-ci or rc build is not a dev version, and would
# otherwise download the real latest release and re-exec into it.
#
# Keep this file ASCII and LF: Windows PowerShell 5.1 reads a file without a BOM in the
# local code page, and pwsh 7 reads it as UTF-8; ASCII means the same in both.
param(
  [Parameter(Mandatory = $true, Position = 0)][string]$Binary,
  [Parameter(Mandatory = $true, Position = 1)][string]$Version,
  [Parameter(Position = 2)][int]$Port = 7461
)
$ErrorActionPreference = 'Stop'

$exe = (Resolve-Path -LiteralPath $Binary).Path
$want = $Version -replace '^v', ''
$fixtures = Join-Path (Split-Path -Parent $PSScriptRoot) 'testdata\claude'

# A scratch home for every place Merlin or a harness looks in.
$home_ = Join-Path ([System.IO.Path]::GetTempPath()) ('merlin-smoke-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $home_ | Out-Null
$env:HOME = $home_
$env:USERPROFILE = $home_
$env:MERLIN_HOME = Join-Path $home_ 'merlin'
$env:CODEX_HOME = Join-Path $home_ 'codex'
$env:PI_CODING_AGENT_DIR = Join-Path $home_ 'pi'
$env:CLAUDE_CONFIG_DIR = $fixtures

$log = Join-Path $home_ 'serve.out.log'
$errlog = Join-Path $home_ 'serve.err.log'
$p = $null
$failed = $true
try {
  $got = (& $exe version | Out-String).Trim()
  if ($got -ne "merlin $want") { throw "version: got '$got', want 'merlin $want'" }

  $p = Start-Process -FilePath $exe -PassThru -NoNewWindow `
    -ArgumentList 'serve', '--no-hooks', '--no-auto-upgrade', '--port', $Port `
    -RedirectStandardOutput $log -RedirectStandardError $errlog

  $api = "http://127.0.0.1:$Port/api/sessions"
  $up = $false
  for ($i = 0; $i -lt 100 -and -not $up; $i++) {
    if ($p.HasExited) { throw "serve exited early with code $($p.ExitCode)" }
    try {
      $r = Invoke-WebRequest -UseBasicParsing -Uri $api
      $up = $true
    } catch {
      Start-Sleep -Milliseconds 200
    }
  }
  if (-not $up) { throw "serve did not answer on port $Port" }

  $ctype = "$($r.Headers['Content-Type'])"
  if ($ctype -notlike 'application/json*') { throw "/api/sessions content-type: $ctype" }
  $null = $r.Content | ConvertFrom-Json

  $page = Invoke-WebRequest -UseBasicParsing -Uri "http://127.0.0.1:$Port/"
  if ($page.StatusCode -ne 200) { throw "/ answered HTTP $($page.StatusCode)" }
  if ($page.Content -match 'UI was not built') { throw "/ is the 'UI was not built' page" }
  if ($page.Content -notmatch '(?i)<html') { throw '/ is not an HTML page' }

  $failed = $false
  "smoke ok: $got, UI at /, JSON at /api/sessions"
} finally {
  if ($p -and -not $p.HasExited) { Stop-Process -Id $p.Id -Force }
  if ($failed) {
    Write-Host '--- serve stdout ---'
    Get-Content $log -ErrorAction SilentlyContinue
    Write-Host '--- serve stderr ---'
    Get-Content $errlog -ErrorAction SilentlyContinue
  }
  Remove-Item -Recurse -Force $home_ -ErrorAction SilentlyContinue
}
