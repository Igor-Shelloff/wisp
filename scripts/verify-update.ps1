param(
    [Parameter(Mandatory)][string]$Installer,
    [Parameter(Mandatory)][ValidatePattern('^[0-9A-Fa-f]{40}$')][string]$PublisherThumbprint,
    [Parameter(Mandatory)][ValidatePattern('^[0-9A-Fa-f]{64}$')][string]$SHA256
)
$ErrorActionPreference = 'Stop'
$file = Get-Item -LiteralPath $Installer
if ($file.PSIsContainer -or $file.Extension -ne '.exe') { throw 'Expected an installer executable' }
$hash = Get-FileHash -LiteralPath $file.FullName -Algorithm SHA256
if ($hash.Hash -ne $SHA256) { throw 'SHA-256 mismatch' }
$signature = Get-AuthenticodeSignature -LiteralPath $file.FullName
if ($signature.Status -ne 'Valid' -or $signature.SignerCertificate.Thumbprint -ne $PublisherThumbprint) {
    throw 'Missing or untrusted publisher signature'
}
Write-Output ("Verified " + $file.Name + " signed by " + $signature.SignerCertificate.Subject)
