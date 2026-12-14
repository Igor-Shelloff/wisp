param(
    [string]$MakeNSIS = 'makensis.exe',
    [string]$CertificateThumbprint,
    [string]$TimestampURL,
    [string]$SignTool = 'signtool.exe'
)
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
function Assert-BuildStep([string]$Step) {
    if ($LASTEXITCODE -ne 0) { throw "$Step failed ($LASTEXITCODE)" }
}
function Set-ReleaseSignature([string]$File) {
    if (!$CertificateThumbprint) { return }
    & $SignTool sign /sha1 $CertificateThumbprint /fd SHA256 /td SHA256 /tr $TimestampURL $File
    Assert-BuildStep 'Signing'
    $signature = Get-AuthenticodeSignature -LiteralPath $File
    if ($signature.Status -ne 'Valid' -or $signature.SignerCertificate.Thumbprint -ne $CertificateThumbprint) {
        throw 'Publisher verification failed'
    }
}
Push-Location $root
try {
    $version = (Get-Content frontend/package.json -Raw | ConvertFrom-Json).version
    if ($version -notmatch '^\d+\.\d+\.\d+(-[a-z0-9.]+)?$' -or
        !(Select-String -Path app.go -SimpleMatch ('const appVersion = "' + $version + '"') -Quiet)) {
        throw 'Version mismatch'
    }
    $metadata = (Get-Content build/windows/info.json -Raw | ConvertFrom-Json).info.'0000'
    if ($metadata.ProductVersion -ne $version) { throw 'Windows version mismatch' }
    if ($CertificateThumbprint -and ($CertificateThumbprint -notmatch '^[a-fA-F0-9]{40}$' -or $TimestampURL -notmatch '^https?://')) {
        throw 'Supply a code signing certificate thumbprint and an RFC3161 timestamp service URL'
    }
    if (!$CertificateThumbprint) { Write-Warning 'Unsigned beta. Publish checksums separately and disclose the missing publisher signature.' }
    $client = "build\bin\Wisp-$version.exe"
    $recovery = "build\bin\Wisp-Recovery-$version.exe"
    $installer = "build\bin\Wisp-$version-setup.exe"
    New-Item -ItemType Directory -Force frontend/dist, build/bin | Out-Null
    if (!(Test-Path frontend/dist/index.html)) { New-Item -ItemType File -Force frontend/dist/.gitkeep | Out-Null }
    python -B scripts/check_locales.py
    Assert-BuildStep 'Languages'
    wails generate module
    Assert-BuildStep 'Bindings'
    npm.cmd --prefix frontend run check
    Assert-BuildStep 'Frontend check'
    npm.cmd --prefix frontend run build
    Assert-BuildStep 'Frontend build'
    & "$PSScriptRoot\build-relay.ps1"
    python -B internal/ssh/test_enroll.py
    Assert-BuildStep 'Enrollment tests'
    python -B scripts/test_server_recovery.py
    Assert-BuildStep 'Server archive tests'
    go vet ./...
    Assert-BuildStep 'Go vet'
    go test ./...
    Assert-BuildStep 'Go tests'
    wails build -platform windows/amd64 -trimpath -s -o "Wisp-$version.exe"
    Assert-BuildStep 'Wails'
    go build -trimpath -ldflags '-s -w' -o $recovery ./cmd/wisp-recovery
    Assert-BuildStep 'Recovery tool'
    Set-ReleaseSignature $client
    Set-ReleaseSignature $recovery
    & $MakeNSIS /V2 /INPUTCHARSET UTF8 "/DWISP_VERSION=$version" build\windows\installer\project.nsi
    Assert-BuildStep 'Installer'
    Set-ReleaseSignature $installer
    $checksums = foreach ($file in $client, $recovery, $installer) {
        $digest = Get-FileHash -LiteralPath $file -Algorithm SHA256
        $digest.Hash.ToLowerInvariant() + '  ' + (Split-Path -Leaf $file)
    }
    Set-Content -LiteralPath "build\bin\Wisp-$version-SHA256.txt" -Encoding ASCII -Value $checksums
    $checksums
} finally {
    Pop-Location
}
