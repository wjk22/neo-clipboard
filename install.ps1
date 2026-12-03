<#
.SYNOPSIS
  Builds nclip and installs it for the logged-in user.

.DESCRIPTION
  Builds nclip.exe and nclipd.exe from this clone, copies them to
  %LOCALAPPDATA%\Programs\nclip, puts that folder on the user's PATH, has
  nclipd start at login, and starts it now. It asks nothing and needs no
  administrator rights. Running it again after `git pull` updates nclip.

  On a computer with WSL it ends with a note: the two lines for the shell
  there that make `nclip` the command and pass NCLIP_AS across. It writes
  nothing into WSL itself.

  Building takes Go. If Go is not on the PATH, the current Go is downloaded
  from go.dev into builds\go inside this clone, checked against the checksum
  go.dev publishes, and used from there; nothing is installed system-wide.

  Runs under Windows PowerShell 5.1 and under PowerShell 7.

.PARAMETER Uninstall
  Stops nclipd and removes the programs, the PATH entry and the start at
  login. The history in %LOCALAPPDATA%\nclip stays.

.EXAMPLE
  .\install.cmd
#>
[CmdletBinding()]
param([switch]$Uninstall)

$ErrorActionPreference = 'Stop'
$Clone = $PSScriptRoot
$Target = Join-Path $env:LOCALAPPDATA 'Programs\nclip'
$Watcher = Join-Path $Target 'nclipd.exe'
$RunKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
$Package = 'github.com/wjk22/neo-clipboard'

function Set-UserPath([string]$Folder, [bool]$Present) {
    # Adds or removes this one folder; the rest of the PATH stays as it is,
    # with its %VARIABLES% unexpanded.
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    try {
        $raw = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $parts = @($raw -split ';' | Where-Object { $_ -and ($_.TrimEnd('\') -ne $Folder.TrimEnd('\')) })
        if ($Present) { $parts += $Folder }
        $new = $parts -join ';'
        if ($new -eq $raw) { return }
        $key.SetValue('Path', $new, [Microsoft.Win32.RegistryValueKind]::ExpandString)
    } finally { $key.Close() }
    # Tell running programs, so a terminal opened from now on has it.
    Add-Type -Namespace NclipInstall -Name Win32 -MemberDefinition @'
[DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
public static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint msg, UIntPtr wParam, string lParam, uint flags, uint timeout, out UIntPtr result);
'@
    $result = [UIntPtr]::Zero
    [void][NclipInstall.Win32]::SendMessageTimeout([IntPtr]0xFFFF, 0x1A, [UIntPtr]::Zero, 'Environment', 2, 2000, [ref]$result)
}

function Stop-Watcher {
    # Only the installed nclipd, not one that is run from somewhere else. It
    # is asked to close, so that it takes its tray icon along; one that does
    # not close is ended. taskkill asks one window at a time, and nclipd has
    # two once its popup was used: the popup's window goes first.
    Get-Process -Name nclipd -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq $Watcher } |
        ForEach-Object {
            foreach ($ask in 1..3) {
                & cmd.exe /c "taskkill /PID $($_.Id) >NUL 2>&1"
                if ($_.WaitForExit(1500)) { break }
            }
            if (-not $_.HasExited) {
                Stop-Process -Id $_.Id -Force
                $_.WaitForExit(5000) | Out-Null
            }
        }
}

function Find-Go {
    $found = Get-Command go.exe -ErrorAction SilentlyContinue
    if ($found) { return $found.Source }
    $own = Join-Path $Clone 'builds\go\bin\go.exe'
    if (Test-Path -LiteralPath $own) { return $own }

    Write-Host 'Go is not installed; fetching it from go.dev for this build ...'
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    $arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
    $releases = Invoke-RestMethod -Uri 'https://go.dev/dl/?mode=json' -UseBasicParsing
    $file = $releases | Where-Object { $_.stable } | Select-Object -First 1 | ForEach-Object { $_.files } |
        Where-Object { $_.os -eq 'windows' -and $_.arch -eq $arch -and $_.kind -eq 'archive' } | Select-Object -First 1
    if (-not $file) { throw 'go.dev lists no Go for this computer. Install Go from https://go.dev/dl/ and run install again.' }
    $builds = Join-Path $Clone 'builds'
    New-Item -ItemType Directory -Force -Path $builds | Out-Null
    $zip = Join-Path $builds $file.filename
    $before = $ProgressPreference; $ProgressPreference = 'SilentlyContinue'   # the progress bar makes the download slow
    try { Invoke-WebRequest -Uri ('https://go.dev/dl/' + $file.filename) -OutFile $zip -UseBasicParsing }
    finally { $ProgressPreference = $before }
    try {
        $sum = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash
        if ($sum -ne $file.sha256) { throw ('The download of {0} does not match its checksum on go.dev.' -f $file.filename) }
        $tar = Join-Path ([Environment]::SystemDirectory) 'tar.exe'
        if (Test-Path -LiteralPath $tar) {
            & $tar -xf $zip -C $builds
            if ($LASTEXITCODE -ne 0) { throw 'Unpacking Go failed.' }
        } else {
            Expand-Archive -LiteralPath $zip -DestinationPath $builds -Force
        }
    } finally { Remove-Item -LiteralPath $zip -Force -ErrorAction SilentlyContinue }
    return $own
}

function Get-Version {
    # MAJOR.MINOR from VERSION, the number of commits since VERSION last
    # changed, and the commit: 0.1.7 (3bc09b7). The same rule as ./build.
    $base = (Get-Content -LiteralPath (Join-Path $Clone 'VERSION') -Raw).Trim()
    $n = 0; $hash = 'no git'; $dirty = ''
    if ($env:BUILD_HASH) {
        # A copy of the source without its .git folder: the number and the
        # commit are passed in, as for ./build.
        return ('{0}.{1} ({2})' -f $base, [int]$env:BUILD_N, $env:BUILD_HASH)
    }
    if ((Get-Command git.exe -ErrorAction SilentlyContinue) -and (Test-Path -LiteralPath (Join-Path $Clone '.git'))) {
        $bump = & git.exe -C $Clone log -1 --format=%H -- VERSION
        if ($bump) { $n = [int](& git.exe -C $Clone rev-list --count HEAD) - [int](& git.exe -C $Clone rev-list --count $bump) + 1 }
        $hash = & git.exe -C $Clone rev-parse --short=7 HEAD
        if (& git.exe -C $Clone status --porcelain) { $dirty = '+dev' }
    }
    return ('{0}.{1}{2} ({3})' -f $base, $n, $dirty, $hash)
}

function Test-Wsl {
    # WSL keeps one key per Linux the user has installed.
    $key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Lxss'
    return [bool](Get-ChildItem -Path $key -ErrorAction SilentlyContinue |
        Where-Object { $_.GetValue('DistributionName') })
}

if ($Uninstall) {
    Stop-Watcher
    Remove-ItemProperty -Path $RunKey -Name 'nclip' -ErrorAction SilentlyContinue
    Set-UserPath $Target $false
    if (Test-Path -LiteralPath $Target) { Remove-Item -LiteralPath $Target -Recurse -Force }
    Write-Host 'nclip is removed.'
    Write-Host ('Your history is still in {0}; delete that folder if you want it gone too.' -f (Join-Path $env:LOCALAPPDATA 'nclip'))
    exit 0
}

$go = Find-Go
$version = Get-Version
$builds = Join-Path $Clone 'builds'
New-Item -ItemType Directory -Force -Path $builds | Out-Null
$flags = "-s -w -X '$Package/internal/app.Version=$version'"
$env:CGO_ENABLED = '0'
Push-Location $Clone
try {
    & $go build -trimpath -ldflags $flags -o (Join-Path $builds 'nclip.exe') ./cmd/nclip
    if ($LASTEXITCODE -ne 0) { throw 'Building nclip.exe failed.' }
    & $go build -trimpath -ldflags ($flags + ' -H windowsgui') -o (Join-Path $builds 'nclipd.exe') ./cmd/nclipd
    if ($LASTEXITCODE -ne 0) { throw 'Building nclipd.exe failed.' }
} finally { Pop-Location }

Stop-Watcher
New-Item -ItemType Directory -Force -Path $Target | Out-Null
foreach ($name in 'nclip.exe', 'nclipd.exe') {
    Copy-Item -LiteralPath (Join-Path $builds $name) -Destination (Join-Path $Target $name) -Force
}
foreach ($name in 'LICENSE', 'README.md') {
    Copy-Item -LiteralPath (Join-Path $Clone $name) -Destination (Join-Path $Target $name) -Force
}
Set-UserPath $Target $true
Set-ItemProperty -Path $RunKey -Name 'nclip' -Value ('"{0}"' -f $Watcher)
Start-Process -FilePath $Watcher

Write-Host ('nclip {0} is installed in {1}.' -f $version, $Target)
Write-Host 'nclipd is running and starts with every login. What you copy from now on is in the history.'
Write-Host 'Open a new terminal and type: nclip'
if (Test-Wsl) {
    Write-Host ''
    Write-Host 'A note for WSL: nclip works there too, as nclip.exe. With these two lines in your'
    Write-Host '~/.bashrc or ~/.zshrc it is nclip there as well, and NCLIP_AS reaches it:'
    Write-Host '  alias nclip=nclip.exe'
    Write-Host '  export WSLENV=NCLIP_AS:$WSLENV'
}
