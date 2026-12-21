# Test install.ps1 on a Windows runner, with no network:  scripts/install_test.ps1 <bin dir>
#
# <bin dir> holds the real merlin-windows-<arch>.exe built in CI. The test serves copies of it
# and a SHA256SUMS from a listener on 127.0.0.1, points MERLIN_BASE_URL at it and installs into
# scratch directories. It changes the user PATH in the registry (HKCU\Environment) and puts it
# back at the end, so it refuses to run unless CI is set. Run it under `powershell` (5.1) and
# under `pwsh`: each child process below uses the same host as this script.
#
# Keep this file ASCII and LF (see install.ps1).
param(
  [Parameter(Mandatory = $true, Position = 0)][string]$BinDir
)
$ErrorActionPreference = 'Stop'

if (-not $env:CI) { throw 'install_test.ps1 changes the user PATH in the registry: it runs only when CI is set' }

$installPs1 = Join-Path (Split-Path -Parent $PSScriptRoot) 'install.ps1'
$hostExe = (Get-Process -Id $PID).Path
$arch = 'x64'
foreach ($a in @($env:PROCESSOR_ARCHITEW6432, $env:PROCESSOR_ARCHITECTURE)) { if ($a -eq 'ARM64') { $arch = 'arm64' } }
$asset = "merlin-windows-$arch.exe"
$realExe = (Resolve-Path -LiteralPath (Join-Path $BinDir $asset)).Path

$work = Join-Path ([System.IO.Path]::GetTempPath()) ('merlin-install-test-' + [guid]::NewGuid().ToString('N'))
$web = Join-Path $work 'web'
New-Item -ItemType Directory -Force -Path $web | Out-Null
$port = 7479

# --- user PATH: save now, restore at the end -------------------------------------------------
function Open-Env { [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment') }
function Get-RawPath {
  $k = Open-Env
  try { return $k.GetValue('Path', $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames) } finally { $k.Dispose() }
}
function Get-PathKind {
  $k = Open-Env
  try { return $k.GetValueKind('Path') } finally { $k.Dispose() }
}
function Set-RawPath($value, $kind) {
  $k = Open-Env
  try {
    if ($null -eq $value) { $k.DeleteValue('Path', $false) } else { $k.SetValue('Path', $value, $kind) }
  } finally { $k.Dispose() }
}
$savedPath = Get-RawPath
$savedKind = $null
if ($null -ne $savedPath) { $savedKind = Get-PathKind }

# --- a tiny static web server on a runspace --------------------------------------------------
$listener = New-Object System.Net.HttpListener
$listener.Prefixes.Add("http://127.0.0.1:$port/")
$listener.Start()
$serverScript = {
  param($listener, $root)
  while ($listener.IsListening) {
    try { $ctx = $listener.GetContext() } catch { break }
    try {
      $rel = [Uri]::UnescapeDataString($ctx.Request.Url.AbsolutePath.TrimStart('/')).Replace('/', '\')
      $path = Join-Path $root $rel
      if ($rel -and $rel -notmatch '\.\.' -and (Test-Path -LiteralPath $path -PathType Leaf)) {
        $bytes = [System.IO.File]::ReadAllBytes($path)
        $ctx.Response.StatusCode = 200
        $ctx.Response.ContentLength64 = $bytes.Length
        $ctx.Response.OutputStream.Write($bytes, 0, $bytes.Length)
      } else {
        $ctx.Response.StatusCode = 404
      }
    } catch { }
    try { $ctx.Response.Close() } catch { }
  }
}
$ps = [powershell]::Create()
$null = $ps.AddScript($serverScript).AddArgument($listener).AddArgument($web)
$serverHandle = $ps.BeginInvoke()

# --- helpers ---------------------------------------------------------------------------------
$failures = 0
function Check([bool]$cond, [string]$what) {
  if ($cond) { Write-Host "  ok    $what" } else { Write-Host "  FAIL  $what"; $script:failures++ }
}
function Sha([string]$f) { (Get-FileHash -Algorithm SHA256 -LiteralPath $f).Hash }

# New-Release <name> [-Exe file] [-Sum hash|'none']: serve <name>/ with the asset and SHA256SUMS.
function New-Release([string]$name, [string]$exe = $realExe, [string]$sum = '') {
  $d = Join-Path $web $name
  New-Item -ItemType Directory -Force -Path $d | Out-Null
  Copy-Item -LiteralPath $exe -Destination (Join-Path $d $asset) -Force
  if (-not $sum) { $sum = (Sha (Join-Path $d $asset)).ToUpperInvariant() }   # upper case: the check ignores case
  $lines = @("$('0' * 64)  merlin-linux-x64", "$('1' * 64)  not-$asset")
  if ($sum -ne 'none') { $lines += "$sum  $asset" }
  [System.IO.File]::WriteAllText((Join-Path $d 'SHA256SUMS'), (($lines -join "`n") + "`n"))
  return "http://127.0.0.1:$port/$name"
}

# Run-Install <base> <dir>: run install.ps1 as a file in a child process.
function Run-Host([string[]]$hostArgs) {
  $ErrorActionPreference = 'Continue'   # 5.1 turns a child's stderr into a terminating error under Stop
  $out = & $hostExe -NoProfile -ExecutionPolicy Bypass @hostArgs 2>&1 | Out-String
  return [pscustomobject]@{ Code = $LASTEXITCODE; Out = $out }
}
function Run-Install([string]$base, [string]$dir) {
  $env:MERLIN_BASE_URL = $base
  $env:MERLIN_INSTALL_DIR = $dir
  Remove-Item Env:MERLIN_VERSION -ErrorAction SilentlyContinue
  return Run-Host @('-File', $installPs1)
}

function Count-InPath([string]$dir) {
  $n = 0
  $raw = Get-RawPath
  foreach ($e in ([string]$raw).Split(';')) { if ($e.TrimEnd('\') -ieq $dir.TrimEnd('\')) { $n++ } }
  return $n
}

try {
  $good = New-Release 'good'
  $badSum = New-Release 'badsum' $realExe ('0' * 64)
  $noLine = New-Release 'noline' $realExe 'none'
  $garbage = Join-Path $work 'garbage.exe'
  [System.IO.File]::WriteAllText($garbage, 'this is not a program')
  $notRun = New-Release 'notrun' $garbage
  $v2exe = Join-Path $work 'v2.exe'
  Copy-Item -LiteralPath $realExe -Destination $v2exe
  $fs = [System.IO.File]::OpenWrite($v2exe); $null = $fs.Seek(0, 'End'); $fs.Write((New-Object byte[] 16), 0, 16); $fs.Close()   # still runs, other hash
  $v2 = New-Release 'v2' $v2exe

  # Start from a user PATH without the scratch dirs; the %VARS% entries are case 8.
  Set-RawPath '%USERPROFILE%\merlin-test-bin;%SystemRoot%\merlin-test' ([Microsoft.Win32.RegistryValueKind]::ExpandString)

  Write-Host 'fresh install'
  $dir = Join-Path $work 'inst'
  $r = Run-Install $good $dir
  Check ($r.Code -eq 0) "exit code 0 ($($r.Code))"
  Check (Test-Path -LiteralPath (Join-Path $dir 'merlin.exe')) 'merlin.exe installed'
  Check ((Sha (Join-Path $dir 'merlin.exe')) -eq (Sha $realExe)) 'installed file is the served file'
  Check ((& (Join-Path $dir 'merlin.exe') version) -match '^merlin ') 'installed merlin.exe runs'
  Check ((Count-InPath $dir) -eq 1) 'directory is on the user PATH once'
  Check (@(Get-ChildItem -LiteralPath $dir -Force).Count -eq 1) 'nothing else left in the directory'
  Check ($r.Out -match 'Nothing was started') 'final message printed'

  Write-Host '%VARS% in the user PATH stay unexpanded'
  $raw = Get-RawPath
  Check ($raw.StartsWith('%USERPROFILE%\merlin-test-bin;%SystemRoot%\merlin-test;')) "raw value kept: $raw"
  Check ((Get-PathKind) -eq [Microsoft.Win32.RegistryValueKind]::ExpandString) 'value kind is still REG_EXPAND_SZ'

  Write-Host 'second run'
  $r = Run-Install $v2 $dir
  Check ($r.Code -eq 0) "exit code 0 ($($r.Code))"
  Check ((Count-InPath $dir) -eq 1) 'PATH still has the directory once'
  Check ((Sha (Join-Path $dir 'merlin.exe')) -eq (Sha $v2exe)) 'binary was replaced by the new one'

  Write-Host 'wrong checksum'
  $before = Sha (Join-Path $dir 'merlin.exe')
  $r = Run-Install $badSum $dir
  Check ($r.Code -ne 0) 'non-zero exit code'
  Check ($r.Out -match 'checksum mismatch') 'says checksum mismatch'
  Check ((Sha (Join-Path $dir 'merlin.exe')) -eq $before) 'old binary kept'
  $r = Run-Install $badSum (Join-Path $work 'never')
  Check (-not (Test-Path -LiteralPath (Join-Path $work 'never'))) 'a fresh directory is not even created'

  Write-Host 'no checksum line for the file'
  $r = Run-Install $noLine $dir
  Check ($r.Code -ne 0 -and $r.Out -match 'no checksum for') 'refused with a plain message'
  Check ((Sha (Join-Path $dir 'merlin.exe')) -eq $before) 'old binary kept'

  # Runners have administrator rights, so they do not show this: an ordinary user cannot start a
  # program that Windows takes for an installer, and it goes by the file name.
  Write-Host 'the staged name does not look like an installer to Windows'
  $m = [regex]::Match([System.IO.File]::ReadAllText($installPs1), '\$staged = Join-Path \$dir \("([^"]+)"\)')
  Check ($m.Success) 'found the staged name in install.ps1'
  Check ($m.Groups[1].Value -notmatch 'install|setup|update|patch') 'no word that asks for an administrator'

  Write-Host 'a binary that does not run'
  $r = Run-Install $notRun $dir
  Check ($r.Code -ne 0 -and $r.Out -match 'does not run') 'refused'
  Check ((Sha (Join-Path $dir 'merlin.exe')) -eq $before) 'old binary kept'
  Check (@(Get-ChildItem -LiteralPath $dir -Force).Count -eq 1) 'staged file removed'

  Write-Host 'replacing a running merlin.exe'
  $scratchHome = Join-Path $work 'home'
  New-Item -ItemType Directory -Force -Path $scratchHome | Out-Null
  $save = @{}
  foreach ($n in 'HOME', 'USERPROFILE', 'MERLIN_HOME', 'CODEX_HOME', 'PI_CODING_AGENT_DIR', 'CLAUDE_CONFIG_DIR', 'MERLIN_RELEASES_URL') { $save[$n] = [Environment]::GetEnvironmentVariable($n) }
  $env:HOME = $scratchHome; $env:USERPROFILE = $scratchHome
  $env:MERLIN_HOME = Join-Path $scratchHome 'merlin'; $env:CODEX_HOME = Join-Path $scratchHome 'codex'
  $env:PI_CODING_AGENT_DIR = Join-Path $scratchHome 'pi'; $env:CLAUDE_CONFIG_DIR = Join-Path $scratchHome 'claude'
  # No releases (404): serve must not reach GitHub, or it downloads the latest release in advance into $dir.
  $env:MERLIN_RELEASES_URL = "http://127.0.0.1:$port/no-releases"
  $running = Start-Process -FilePath (Join-Path $dir 'merlin.exe') -PassThru -NoNewWindow `
    -ArgumentList 'serve', '--no-hooks', '--no-auto-upgrade', '--port', '7478' `
    -RedirectStandardOutput (Join-Path $work 'serve.out') -RedirectStandardError (Join-Path $work 'serve.err')
  foreach ($n in $save.Keys) { [Environment]::SetEnvironmentVariable($n, $save[$n]) }
  Start-Sleep -Seconds 2
  try {
    Check (-not $running.HasExited) 'merlin serve is running from the install directory'
    $r = Run-Install $good $dir
    Check ($r.Code -eq 0) "install over the running binary: exit code 0 ($($r.Code))"
    Check ((Sha (Join-Path $dir 'merlin.exe')) -eq (Sha $realExe)) 'new binary in place'
    Check (-not $running.HasExited) 'the running merlin was not disturbed'
  } finally {
    if (-not $running.HasExited) { Stop-Process -Id $running.Id -Force }
    $running.WaitForExit()
  }
  # After its first upgrade serve is a supervisor with the daemon as a child: killing the
  # supervisor must take the child along, or it keeps merlin.exe locked.
  $left = @()
  for ($i = 0; $i -lt 25; $i++) {
    $left = @(Get-Process merlin -ErrorAction SilentlyContinue | Where-Object { $_.Path -and $_.Path.StartsWith($dir) })
    if ($left.Count -eq 0) { break }
    Start-Sleep -Milliseconds 200
  }
  Check ($left.Count -eq 0) 'stopping merlin serve stopped its child too'
  Start-Sleep -Seconds 1
  $r = Run-Install $good $dir
  Check ($r.Code -eq 0) 'run after it exited: exit code 0'
  Check (@(Get-ChildItem -LiteralPath $dir -Force).Count -eq 1) 'renamed-aside leftover cleaned up'

  Write-Host 'a directory with a space'
  $spaced = Join-Path $work 'Program Files x\mer lin'
  $r = Run-Install $good $spaced
  Check ($r.Code -eq 0 -and (Test-Path -LiteralPath (Join-Path $spaced 'merlin.exe'))) 'installed'
  Check ((Count-InPath $spaced) -eq 1) 'on the user PATH once'

  Write-Host 'piped into iex'
  $harness = Join-Path $work 'iex-harness.ps1'
  $h = @'
param([string]$Script)
$__tVars = @(Get-Variable | ForEach-Object { $_.Name })
$__tFns = @(Get-ChildItem Function: | ForEach-Object { $_.Name })
$__tProg = $ProgressPreference
$__tErr = $ErrorActionPreference
$__tTls = [string][Net.ServicePointManager]::SecurityProtocol
$__tFailed = $false
try { Get-Content -Raw -LiteralPath $Script | Invoke-Expression } catch { $__tFailed = $true; Write-Output "THROWN: $($_.Exception.Message)" }
$__tNewVars = @(Get-Variable | ForEach-Object { $_.Name } | Where-Object { $__tVars -notcontains $_ -and $_ -notlike '__t*' })
$__tNewFns = @(Get-ChildItem Function: | ForEach-Object { $_.Name } | Where-Object { $__tFns -notcontains $_ })
Write-Output "NEWVARS: $($__tNewVars -join ',')"
Write-Output "NEWFNS: $($__tNewFns -join ',')"
Write-Output "PREFS: $($__tProg -eq $ProgressPreference -and $__tErr -eq $ErrorActionPreference -and $__tTls -eq [string][Net.ServicePointManager]::SecurityProtocol)"
Write-Output "FAILED: $__tFailed"
Write-Output 'SESSION-ALIVE'
'@
  [System.IO.File]::WriteAllText($harness, $h)
  $env:MERLIN_BASE_URL = $good; $env:MERLIN_INSTALL_DIR = Join-Path $work 'inst-iex'
  $out = (Run-Host @('-File', $harness, $installPs1)).Out
  Check ($out -match 'SESSION-ALIVE') 'session still alive afterwards'
  Check ($out -match 'FAILED: False') 'install succeeded'
  Check ($out -match 'NEWVARS: \r?\n') 'no new variables'
  Check ($out -match 'NEWFNS: \r?\n') 'no new functions'
  Check ($out -match 'PREFS: True') 'preferences unchanged'
  Check (Test-Path -LiteralPath (Join-Path $work 'inst-iex\merlin.exe')) 'installed'
  $env:MERLIN_BASE_URL = $badSum
  $out = (Run-Host @('-File', $harness, $installPs1)).Out
  Check ($out -match 'THROWN: merlin install: checksum mismatch') 'a failure is a thrown error with a plain message'
  Check ($out -match 'SESSION-ALIVE') 'session still alive after a failure'
  # $_ and $PSItem come from the harness's own catch block.
  Check ($out -match 'NEWVARS: (_,PSItem)?\r?\n' -and $out -match 'NEWFNS: \r?\n') `
    "no new variables or functions after a failure ($(($out -split '\r?\n' | Where-Object { $_ -match '^NEW(VARS|FNS):' }) -join ' '))"
} finally {
  Set-RawPath $savedPath $savedKind
  Remove-Item Env:MERLIN_BASE_URL, Env:MERLIN_INSTALL_DIR -ErrorAction SilentlyContinue
  $listener.Stop(); $listener.Close()
  $ps.Dispose()
  Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}

if ($failures -gt 0) { throw "$failures check(s) failed" }
Write-Host 'install tests passed'
