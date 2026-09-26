# NetLink — install netlinkctl on Windows.
#
#   irm https://get.netlinks.dev/install.ps1 | iex
#
# One version:
#
#   $env:NETLINK_VERSION="v1.2.0"; irm https://get.netlinks.dev/install.ps1 | iex
#
# ─── Why this exists next to install.sh ──────────────────────────────────
#
# `curl -fsSL ... | sh` does not work in PowerShell or cmd, and half of this team
# is on Windows. Without this file, "install the tool" would begin with "install
# WSL", which is how a tool ends up unused.
#
# ─── One Windows caveat, said plainly ────────────────────────────────────
#
# netlinkctl saves its token in %USERPROFILE%\.netlink\token and asks for mode
# 0600. Windows does not have POSIX permissions, so Go cannot enforce that — the
# file inherits whatever the parent directory allows. On a shared or
# administrator-heavy machine, treat that token as readable by anyone with an
# account. Use NETLINK_TOKEN from a password manager instead if that matters.

$ErrorActionPreference = "Stop"

$Base = if ($env:NETLINK_BASE) { $env:NETLINK_BASE } else { "https://get.netlinks.dev" }

function Say($msg) { Write-Host $msg }

function Die($msg) {
    Write-Host ""
    Write-Host "netlinkctl install failed: $msg" -ForegroundColor Red
    Write-Host ""
    exit 1
}

function Install-Netlinkctl {
    Say "NetLink - installing netlinkctl"

    # ARM Windows exists and is not built. Saying so beats installing an amd64
    # binary that runs under emulation and is mysteriously slow.
    $arch = $env:PROCESSOR_ARCHITECTURE
    if ($arch -ne "AMD64") {
        Die "this build is for 64-bit Intel/AMD Windows; this machine reports $arch.
  If you need ARM Windows, say so - it is one line in the Makefile."
    }

    $version = $env:NETLINK_VERSION
    if (-not $version) {
        try {
            $version = (Invoke-RestMethod -Uri "$Base/VERSION" -TimeoutSec 20).ToString().Trim()
        } catch {
            Die "cannot reach $Base to ask which version is current.
  Check the connection, or name one yourself:
    `$env:NETLINK_VERSION='v1.0.0'; irm $Base/install.ps1 | iex"
        }
    }

    $file = "netlinkctl-windows-amd64.exe"

    Say "  version   $version"
    Say "  platform  windows-amd64"

    # A temporary directory, cleaned up whatever happens. Downloading straight
    # over the installed tool would mean a failed or interrupted download leaves
    # a broken netlinkctl where a working one was.
    $tmp = Join-Path $env:TEMP ("netlinkctl-" + [guid]::NewGuid().ToString("N").Substring(0, 8))
    New-Item -ItemType Directory -Path $tmp | Out-Null

    try {
        $binary = Join-Path $tmp $file

        try {
            Invoke-WebRequest -Uri "$Base/$version/$file" -OutFile $binary -UseBasicParsing -TimeoutSec 300
        } catch {
            Die "no Windows build at version $version.
  Available builds are listed at $Base/$version/SHA256SUMS"
        }

        Test-Checksum -Dir $tmp -File $file -Version $version

        $dest = Get-Destination
        Install-Binary -Source $binary -Dir $dest

        Say ""
        Say "netlinkctl $version installed in $dest"
        Test-OnPath -Dir $dest

        Say ""
        Say "Next:"
        Say "  `$env:NETLINK_API='https://api.netlinks.dev'"
        Say "  netlinkctl login -phone +967... -password ..."
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
}

# Refuses anything whose hash is not the published one. The common case is not
# an attacker but a download cut short, which this turns into one clear refusal
# instead of a binary that half works.
function Test-Checksum {
    param($Dir, $File, $Version)

    $sumsPath = Join-Path $Dir "SHA256SUMS"
    try {
        Invoke-WebRequest -Uri "$Base/$Version/SHA256SUMS" -OutFile $sumsPath -UseBasicParsing -TimeoutSec 60
    } catch {
        Die "cannot fetch the checksum list for $Version.
  Refusing to install a binary that cannot be checked."
    }

    # sha256sum has two output formats, and which one you get depends on the
    # machine that generated the list:
    #
    #   <hash>  name     text mode, two spaces - GNU coreutils on Linux
    #   <hash> *name     binary mode, one space and a star - Windows, and
    #                    shasum on macOS when asked for binary
    #
    # So the name is compared with any leading star removed. Matching only the
    # two-space form would have worked until the day a release was cut from a
    # different machine.
    $expected = $null
    foreach ($line in Get-Content $sumsPath) {
        $parts = $line -split '\s+', 2
        if ($parts.Count -eq 2) {
            $name = $parts[1].Trim().TrimStart('*')
            if ($name -eq $File) {
                $expected = $parts[0].Trim().ToLower()
                break
            }
        }
    }
    if (-not $expected) {
        Die "$File is not in the checksum list for $Version."
    }

    $actual = (Get-FileHash -Path (Join-Path $Dir $File) -Algorithm SHA256).Hash.ToLower()

    if ($expected -ne $actual) {
        Die "the download does not match its published checksum.

  expected  $expected
  got       $actual

  Nothing was installed. This is usually an interrupted download, so try
  again. If it happens twice, stop and tell whoever runs the server."
    }

    Say "  checksum  ok"
}

# Per-user by default, so installing needs no administrator. A team that runs
# every install elevated is a team that clicks through the prompt without reading.
function Get-Destination {
    if ($env:NETLINK_BIN) { return $env:NETLINK_BIN }
    return (Join-Path $env:LOCALAPPDATA "NetLink\bin")
}

function Install-Binary {
    param($Source, $Dir)

    if (-not (Test-Path $Dir)) {
        New-Item -ItemType Directory -Path $Dir -Force | Out-Null
    }

    $target = Join-Path $Dir "netlinkctl.exe"

    # Windows refuses to overwrite a running executable, so an upgrade attempted
    # while netlinkctl is open fails here rather than silently doing nothing.
    # Naming the cause saves the puzzle.
    try {
        Copy-Item -Path $Source -Destination $target -Force
    } catch {
        Die "cannot write $target.
  If netlinkctl is running, close it and try again.
  Or install somewhere else:
    `$env:NETLINK_BIN='C:\tools'; irm $Base/install.ps1 | iex"
    }
}

# Adds it to the user's PATH permanently, which is the difference between
# "installed" and "usable". The current session needs it too — a new PATH does
# not reach a shell that is already open.
function Test-OnPath {
    param($Dir)

    $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if ($userPath -and ($userPath -split ';' | Where-Object { $_.TrimEnd('\') -ieq $Dir.TrimEnd('\') })) {
        return
    }

    try {
        $newPath = if ($userPath) { "$userPath;$Dir" } else { $Dir }
        [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
        $env:Path = "$env:Path;$Dir"

        Say ""
        Say "$Dir was added to your PATH."
        Say "It works in this window now. Other open windows need reopening."
    } catch {
        Say ""
        Say "Could not add $Dir to your PATH. Add it by hand, or run it as:"
        Say "  $Dir\netlinkctl.exe"
    }
}

Install-Netlinkctl
