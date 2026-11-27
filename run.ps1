# One-liner launcher for Windows (PowerShell):
#   irm https://github.com/schlomo/ptz-remote/releases/latest/download/run.ps1 | iex
# With options:
#   & ([scriptblock]::Create((irm https://github.com/schlomo/ptz-remote/releases/latest/download/run.ps1))) --camera osmo
# Downloads the latest release binary for this machine (once) and runs it.
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'  # the progress bar makes downloads very slow
    $repo = 'schlomo/ptz-remote'
    $arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
    $asset = "ptz-remote-windows-$arch.exe"

    # Resolve "latest" once, so the checksums and the binary come from one release.
    $latest = Invoke-WebRequest -UseBasicParsing -Method Head "https://github.com/$repo/releases/latest"
    $final = if ($PSVersionTable.PSVersion.Major -ge 6) { $latest.BaseResponse.RequestMessage.RequestUri } else { $latest.BaseResponse.ResponseUri }
    $tag = $final.Segments[-1]
    if ($tag -notmatch '^v\d') { throw "could not find the latest release (got $tag)" }
    $base = "https://github.com/$repo/releases/download/$tag"
    $cache = Join-Path $env:LOCALAPPDATA 'ptz-remote'
    New-Item -ItemType Directory -Force -Path $cache | Out-Null

    $sumsFile = Join-Path $cache 'SHA256SUMS'
    Invoke-WebRequest -UseBasicParsing "$base/SHA256SUMS" -OutFile $sumsFile
    $line = Get-Content $sumsFile | Where-Object { $_ -match "^[0-9a-f]{64}\s+$([regex]::Escape($asset))$" }
    if (-not $line) { throw "no $asset in release $tag" }
    $want = ($line -split '\s+')[0].ToUpper()

    # One file per release: a running ptz-remote keeps its exe locked.
    $bin = Join-Path $cache "ptz-remote-$tag-windows-$arch.exe"
    if (-not (Test-Path $bin) -or (Get-FileHash $bin -Algorithm SHA256).Hash -ne $want) {
        Write-Host "downloading $asset $tag ..."
        $tmp = "$bin.$PID.tmp"
        Invoke-WebRequest -UseBasicParsing "$base/$asset" -OutFile $tmp
        if ((Get-FileHash $tmp -Algorithm SHA256).Hash -ne $want) { Remove-Item $tmp; throw "checksum mismatch for $asset" }
        Move-Item -Force $tmp $bin
    }
    & $bin @args  # no exit: under iex it would close the user's PowerShell
} @args
