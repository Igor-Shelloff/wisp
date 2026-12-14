$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    foreach ($arch in @('amd64', 'arm64')) {
        $env:GOOS = 'linux'
        $env:GOARCH = $arch
        $env:CGO_ENABLED = '0'
        $out = Join-Path $root ('internal\relayassets\bin\wisp-relay-linux-' + $arch)
        Write-Host ('Building for linux/' + $arch + ' ...')
        go build -trimpath -ldflags '-s -w' -o $out .\cmd\wisp-relay
        if ($LASTEXITCODE -ne 0) { throw 'go build failed' }

        $bytes = [System.IO.File]::ReadAllBytes($out)
        $fs = [System.IO.File]::Create($out + '.gz')
        $gz = New-Object System.IO.Compression.GZipStream($fs, [System.IO.Compression.CompressionLevel]::Optimal)
        $gz.Write($bytes, 0, $bytes.Length)
        $gz.Close()
        $fs.Close()
        Remove-Item $out

        $sizeMb = [math]::Round((Get-Item ($out + '.gz')).Length / 1MB, 2)
        Write-Host ('Done: internal\relayassets\bin\wisp-relay-linux-' + $arch + '.gz (' + $sizeMb + ' MB)')
    }
    Write-Host 'Now rebuild Wisp (wails build).'
}
finally {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
    Pop-Location
}
