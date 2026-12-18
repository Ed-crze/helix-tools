# Packs the browser extension for the extension stores.
#
#   .\scripts\package-extension.ps1                 -> bin\helix-extension-chrome.zip and bin\helix-extension-firefox.zip
#   .\scripts\package-extension.ps1 -SignFirefox    -> also a signed bin\*.xpi that Firefox keeps after restarting
#
# Signing needs a free Mozilla add-ons account and its API keys
# (https://addons.mozilla.org/developers/addon/api/key/), set first:
#   $env:AMO_JWT_ISSUER = "user:12345:67"
#   $env:AMO_JWT_SECRET = "..."
# and Node.js (for npx). The add-on is signed "unlisted": it is not published
# on the store, Mozilla only signs it so you can install it yourself.
param([switch]$SignFirefox)

$ErrorActionPreference = "Stop"
$root = Split-Path $PSScriptRoot -Parent
$src  = Join-Path $root "extension"
$out  = Join-Path $root "bin"
New-Item -ItemType Directory -Force -Path $out | Out-Null

function Stage($target, $manifest) {
    $dir = Join-Path ([System.IO.Path]::GetTempPath()) "helix-extension-$target"
    if (Test-Path $dir) { Remove-Item -Recurse -Force $dir }
    New-Item -ItemType Directory -Path $dir | Out-Null
    Get-ChildItem $src | Where-Object { $_.Name -notlike "manifest*.json" } | Copy-Item -Destination $dir -Recurse
    Copy-Item (Join-Path $src $manifest) (Join-Path $dir "manifest.json")
    return $dir
}

$chrome  = Stage "chrome" "manifest.json"
$firefox = Stage "firefox" "manifest.firefox.json"

foreach ($t in @(@("chrome", $chrome), @("firefox", $firefox))) {
    $zip = Join-Path $out "helix-extension-$($t[0]).zip"
    if (Test-Path $zip) { Remove-Item $zip }
    Compress-Archive -Path (Join-Path $t[1] "*") -DestinationPath $zip
    Write-Host "Made $zip"
}

if ($SignFirefox) {
    if (-not $env:AMO_JWT_ISSUER -or -not $env:AMO_JWT_SECRET) {
        throw "Set AMO_JWT_ISSUER and AMO_JWT_SECRET first (see the top of this script)."
    }
    npx --yes web-ext@8 sign --channel=unlisted --source-dir "$firefox" --artifacts-dir "$out" `
        --api-key "$env:AMO_JWT_ISSUER" --api-secret "$env:AMO_JWT_SECRET"
    Write-Host "Signed Firefox add-on saved in $out (the .xpi file). Drag it onto Firefox to install it for good."
}
