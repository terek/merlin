# Merlin installer for Windows.   irm https://merlin.dev/install.ps1 | iex
#
# Detects x64 or arm64, downloads the matching merlin.exe from the latest GitHub release,
# verifies its SHA-256 and installs it to %LOCALAPPDATA%\Programs\merlin, which it adds to
# your user PATH. It starts nothing and does not touch .claude, .codex or .merlin: Claude
# Code hooks are added only by `merlin hooks install`. No administrator rights are needed.
#
# This script checks the SHA-256 only (integrity, from the same release as the binary).
# It does NOT verify the release signature (SHA256SUMS.sig, Ed25519). `merlin upgrade`
# does verify it, so the first upgrade after an install is the first signature check.
#
# Knobs (environment variables):
#   MERLIN_VERSION       pin a version, e.g. 0.2.0   (default: latest release)
#   MERLIN_INSTALL_DIR   install location            (default: %LOCALAPPDATA%\Programs\merlin)
#   MERLIN_BASE_URL      download files from this URL instead of GitHub (testing)
#
# Works in Windows PowerShell 5.1 and pwsh 7, run as a file or piped into iex. Everything is
# inside one script block, so a truncated download does nothing, and variables, functions and
# preferences stay inside it. It never calls exit; a failure is a thrown error (a file run
# then ends with a non-zero exit code).
#
# Keep this file ASCII and LF: Windows PowerShell 5.1 reads a file without a BOM in the
# local code page, and pwsh 7 reads it as UTF-8; ASCII means the same in both.
& {
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'   # the 5.1 progress bar makes downloads very slow

  $repo = 'terek/merlin'
  $binName = 'merlin'
  $tmp = $null
  $staged = $null
  $oldProtocol = $null

  function Fail([string]$msg) { throw "merlin install: $msg" }

  # Architecture of the machine, not of this PowerShell: a 32-bit or x64 PowerShell on an ARM
  # machine must still get arm64. We look at PROCESSOR_ARCHITEW6432 (the real architecture,
  # set only inside a WOW64 or emulated process), PROCESSOR_ARCHITECTURE (this process) and
  # RuntimeInformation.OSArchitecture (the OS, when this .NET has it). ARM64 in any of them
  # wins; otherwise AMD64 is x64; anything else is refused.
  function Get-Arch {
    $seen = @($env:PROCESSOR_ARCHITEW6432, $env:PROCESSOR_ARCHITECTURE)
    try { $seen += [string][System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture } catch { }
    $seen = @($seen | Where-Object { $_ } | ForEach-Object { $_.ToString().ToUpperInvariant() })
    if ($seen -contains 'ARM64') { return 'arm64' }
    if ($seen -contains 'AMD64' -or $seen -contains 'X64') { return 'x64' }
    Fail ("unsupported architecture: $($seen -join ', ') (64-bit Windows on x64 or arm64 only). " +
      'On WSL, use the Linux installer inside WSL.')
  }

  function Download([string]$url, [string]$out) {
    try {
      Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $out
    } catch {
      Fail "download failed: $url ($($_.Exception.Message))"
    }
  }

  # Run `merlin version`; print its output, or $null when the binary does not run.
  function Get-Version([string]$exe) {
    $o = [System.IO.Path]::GetTempFileName()
    $e = [System.IO.Path]::GetTempFileName()
    try {
      $p = Start-Process -FilePath $exe -ArgumentList 'version' -Wait -PassThru -NoNewWindow `
        -RedirectStandardOutput $o -RedirectStandardError $e
      if ($p.ExitCode -ne 0) { return $null }
      return ([System.IO.File]::ReadAllText($o)).Trim()
    } catch {
      return $null
    } finally {
      Remove-Item -LiteralPath $o, $e -Force -ErrorAction SilentlyContinue
    }
  }

  function Norm-Dir([string]$p) {
    return [Environment]::ExpandEnvironmentVariables($p.Trim()).TrimEnd('\')
  }

  # Add $dir to the user PATH in the registry, once. The value is read unexpanded and written
  # back with its kind, so REG_EXPAND_SZ and other entries' %VARS% survive (the .NET
  # Get/SetEnvironmentVariable would expand them and turn the value into plain text).
  function Add-UserPath([string]$dir) {
    $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
    try {
      $raw = $key.GetValue('Path', $null, [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
      if ($null -eq $raw) {
        $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        $raw = ''
      } else {
        $kind = $key.GetValueKind('Path')
      }
      $want = Norm-Dir $dir
      $has = $false
      foreach ($entry in ([string]$raw).Split(';')) {
        if ($entry.Trim() -and ((Norm-Dir $entry) -ieq $want)) { $has = $true }
      }
      if ($has) { return $false }
      $base = ([string]$raw).TrimEnd(';')
      if ($base) { $new = $base + ';' + $dir } else { $new = $dir }
      $key.SetValue('Path', $new, $kind)
    } finally {
      $key.Dispose()
    }
    # Tell running programs (Explorer, new terminals): setting a user variable makes .NET
    # broadcast WM_SETTINGCHANGE. This one is created and removed at once.
    try {
      [Environment]::SetEnvironmentVariable('MERLIN_PATH_NOTIFY', '1', 'User')
      [Environment]::SetEnvironmentVariable('MERLIN_PATH_NOTIFY', $null, 'User')
    } catch { }
    return $true
  }

  try {
    # Windows PowerShell 5.1 may default to protocols GitHub refuses. Restored in finally.
    try {
      $oldProtocol = [Net.ServicePointManager]::SecurityProtocol
      [Net.ServicePointManager]::SecurityProtocol = $oldProtocol -bor [Net.SecurityProtocolType]::Tls12
    } catch { }

    $arch = Get-Arch
    $asset = "$binName-windows-$arch.exe"
    Write-Host "Merlin installer (target: windows-$arch)"

    if ($env:MERLIN_BASE_URL) {
      $base = $env:MERLIN_BASE_URL.TrimEnd('/')
    } elseif ($env:MERLIN_VERSION) {
      $v = $env:MERLIN_VERSION.TrimStart('v')
      if (-not $v) { Fail 'could not determine release version' }
      $base = "https://github.com/$repo/releases/download/v$v"
    } else {
      # /releases/latest/download/<file> redirects to the newest release that is not a pre-release.
      $base = "https://github.com/$repo/releases/latest/download"
    }
    Write-Host "Installing from $base"

    if ($env:MERLIN_INSTALL_DIR) {
      $dir = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($env:MERLIN_INSTALL_DIR)
    } elseif ($env:LOCALAPPDATA) {
      $dir = Join-Path $env:LOCALAPPDATA 'Programs\merlin'
    } else {
      Fail 'LOCALAPPDATA is not set; set MERLIN_INSTALL_DIR'
    }

    $tmp = Join-Path ([System.IO.Path]::GetTempPath()) ('merlin-install-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Force -Path $tmp | Out-Null

    Write-Host "Downloading $asset..."
    $file = Join-Path $tmp $asset
    $sums = Join-Path $tmp 'SHA256SUMS'
    Download "$base/$asset" $file
    Download "$base/SHA256SUMS" $sums

    Write-Host 'Verifying checksum...'
    $expected = $null
    foreach ($line in [System.IO.File]::ReadAllLines($sums)) {
      if ($line -match '^\s*([0-9a-fA-F]{64})\s+\*?(\S+)\s*$' -and $Matches[2] -ceq $asset) {
        $expected = $Matches[1]
        break
      }
    }
    if (-not $expected) { Fail "no checksum for $asset in SHA256SUMS" }
    $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash
    if ($expected -ine $actual) { Fail "checksum mismatch for ${asset}: refusing to install" }
    Write-Host '[ok] checksum verified'

    try {
      New-Item -ItemType Directory -Force -Path $dir | Out-Null
    } catch {
      Fail "cannot create install dir: $dir"
    }
    $dest = Join-Path $dir "$binName.exe"

    # Earlier runs may have left a renamed-aside binary that was still running; try again now.
    Get-ChildItem -LiteralPath $dir -Filter "$binName.exe.old-*" -Force -ErrorAction SilentlyContinue |
      Remove-Item -Force -ErrorAction SilentlyContinue

    # Stage next to the destination (same volume, so the final move is a rename), under a name
    # ending in .exe, and prove the binary runs here before it replaces anything. The name must not
    # contain install, setup, update or patch: Windows takes such a program for an installer and
    # asks for an administrator.
    $staged = Join-Path $dir (".$binName.new.$PID.exe")
    try {
      Copy-Item -LiteralPath $file -Destination $staged -Force
    } catch {
      Fail "cannot write to $dir"
    }
    if ($null -eq (Get-Version $staged)) { Fail 'the downloaded binary does not run on this machine' }

    # Windows will not overwrite or delete a running .exe but does allow renaming it: move the
    # old one aside, move the new one in, and put the old one back if that fails.
    $old = $null
    if (Test-Path -LiteralPath $dest) {
      Write-Host "Replacing existing $dest"
      $old = "$dest.old-$PID"
      try {
        Move-Item -LiteralPath $dest -Destination $old -Force
      } catch {
        Fail "cannot replace ${dest}: $($_.Exception.Message)"
      }
    }
    try {
      Move-Item -LiteralPath $staged -Destination $dest -Force
    } catch {
      $why = $_.Exception.Message
      if ($old) { Move-Item -LiteralPath $old -Destination $dest -Force -ErrorAction SilentlyContinue }
      Fail "cannot write to ${dest}: $why"
    }
    if ($old) { Remove-Item -LiteralPath $old -Force -ErrorAction SilentlyContinue }   # fails while running; a later run cleans up
    Write-Host "[ok] installed $dest ($(Get-Version $dest))"

    $added = Add-UserPath $dir
    $inSession = $false
    foreach ($entry in $env:Path.Split(';')) {
      if ($entry.Trim() -and ((Norm-Dir $entry) -ieq (Norm-Dir $dir))) { $inSession = $true }
    }
    if (-not $inSession) { $env:Path = $env:Path.TrimEnd(';') + ';' + $dir }
    if ($added) { Write-Host "Added $dir to your user PATH (new terminals pick it up)." }

    # A different `merlin` earlier on PATH would shadow this one.
    $found = Get-Command $binName -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($found -and ($found.Source -ine $dest)) {
      Write-Host ''
      Write-Host "another $binName is on your PATH at $($found.Source) and comes first; it was left alone."
      Write-Host "  Use $dest or remove the other one."
    }

    Write-Host ''
    Write-Host '[ok] Done. Nothing was started and .claude was not touched.'
    Write-Host '  Next:  merlin   then open http://127.0.0.1:7433/'
    Write-Host '  For live updates, `merlin hooks install` adds five hook entries to .claude\settings.json'
    Write-Host '  (a backup is kept; `merlin hooks install codex` does the same for Codex);'
    Write-Host '  `merlin hooks uninstall` removes them.'
  } finally {
    if ($staged) { Remove-Item -LiteralPath $staged -Force -ErrorAction SilentlyContinue }
    if ($tmp) { Remove-Item -LiteralPath $tmp -Recurse -Force -ErrorAction SilentlyContinue }
    if ($null -ne $oldProtocol) {
      try { [Net.ServicePointManager]::SecurityProtocol = $oldProtocol } catch { }
    }
  }
}
