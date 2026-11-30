# One-liner launcher for Windows (PowerShell):
#   irm https://github.com/schlomo/ptz-remote/releases/latest/download/run.ps1 | iex
# With options:
#   & ([scriptblock]::Create((irm https://github.com/schlomo/ptz-remote/releases/latest/download/run.ps1))) --camera osmo
# Downloads the latest ptz-remote and the cloudflared it pins (once each),
# verifies both and runs ptz-remote with that cloudflared first on PATH.
# PTZ_REMOTE_RELEASE and PTZ_REMOTE_CLOUDFLARED_RELEASES point it elsewhere
# (the launcher test serves fake releases).
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'  # the progress bar makes downloads very slow
    $repo = 'schlomo/ptz-remote'
    $arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
    $asset = "ptz-remote-windows-$arch.exe"
    $cfAsset = 'cloudflared-windows-amd64.exe'  # no arm64 build; runs emulated

    $release = $env:PTZ_REMOTE_RELEASE
    if (-not $release) {
        # Resolve "latest" once, so all files come from one release.
        $latest = Invoke-WebRequest -UseBasicParsing -Method Head "https://github.com/$repo/releases/latest"
        $final = if ($PSVersionTable.PSVersion.Major -ge 6) { $latest.BaseResponse.RequestMessage.RequestUri } else { $latest.BaseResponse.ResponseUri }
        $tag = $final.Segments[-1]
        if ($tag -notmatch '^v\d') { throw "could not find the latest release (got $tag)" }
        $release = "https://github.com/$repo/releases/download/$tag"
    }
    $cfReleases = if ($env:PTZ_REMOTE_CLOUDFLARED_RELEASES) { $env:PTZ_REMOTE_CLOUDFLARED_RELEASES } else { 'https://github.com/cloudflare/cloudflared/releases/download' }
    $cache = Join-Path $env:LOCALAPPDATA 'ptz-remote'
    New-Item -ItemType Directory -Force -Path $cache | Out-Null

    # pinned FILE NAME: the SHA256 that FILE lists for NAME, plus the version line.
    function pinned($file, $name) {
        $lines = Get-Content $file
        $line = $lines | Where-Object { $_ -match "^[0-9a-f]{64}\s+$([regex]::Escape($name))$" }
        if (-not $line) { throw "no $name in $release" }
        $version = ($lines | Where-Object { $_ -match '^version\s' }) -replace '^version\s+', ''
        return ($line -split '\s+')[0].ToUpper(), $version
    }
    # fetch URL FILE SHA256: download unless FILE already has SHA256.
    function fetch($url, $file, $want) {
        if ((Test-Path $file) -and (Get-FileHash $file -Algorithm SHA256).Hash -eq $want) { return }
        Write-Host "downloading $(Split-Path $file -Leaf) ..."
        $tmp = "$file.$PID.tmp"
        Invoke-WebRequest -UseBasicParsing $url -OutFile $tmp
        if ((Get-FileHash $tmp -Algorithm SHA256).Hash -ne $want) { Remove-Item $tmp; throw "checksum mismatch for $(Split-Path $file -Leaf)" }
        Move-Item -Force $tmp $file
    }

    $sums = Join-Path $cache 'SHA256SUMS'
    $lock = Join-Path $cache 'cloudflared.lock'
    Invoke-WebRequest -UseBasicParsing "$release/SHA256SUMS" -OutFile $sums
    Invoke-WebRequest -UseBasicParsing "$release/cloudflared.lock" -OutFile $lock

    # Named by content: a running ptz-remote keeps its exe locked.
    $want = (pinned $sums $asset)[0]
    $bin = Join-Path $cache "ptz-remote-$($want.Substring(0, 12).ToLower()).exe"
    fetch "$release/$asset" $bin $want

    $cfWant, $cfVersion = pinned $lock $cfAsset
    if (-not $cfVersion) { throw "no version in $release/cloudflared.lock" }
    $cfDir = Join-Path $cache "cloudflared-$cfVersion"
    New-Item -ItemType Directory -Force -Path $cfDir | Out-Null
    fetch "$cfReleases/$cfVersion/$cfAsset" (Join-Path $cfDir 'cloudflared.exe') $cfWant

    $path = $env:PATH
    $env:PATH = "$cfDir;$path"
    try { & $bin @args }  # no exit: under iex it would close the user's PowerShell
    finally { $env:PATH = $path }  # the user's session keeps its PATH
} @args
