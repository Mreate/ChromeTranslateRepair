$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
$go = Join-Path $root '.tools\go\bin\go.exe'
if (-not (Test-Path $go)) {
    $go = (Get-Command go -ErrorAction Stop).Source
}
$gofmt = Join-Path $root '.tools\go\bin\gofmt.exe'
if (-not (Test-Path $gofmt)) {
    $gofmt = (Get-Command gofmt -ErrorAction Stop).Source
}

$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'

Push-Location $root
try {
    & $go test .
    if ($LASTEXITCODE -ne 0) { throw 'go test failed' }

    & $go vet .
    if ($LASTEXITCODE -ne 0) { throw 'go vet failed' }

    $goFiles = Get-ChildItem -Path $root -Filter *.go | ForEach-Object { $_.FullName }
    $unformatted = & $gofmt -l $goFiles
    if ($unformatted) {
        throw "gofmt failed:`n$($unformatted -join "`n")"
    }

    if (Test-Path release) {
        # release\data can contain files whose ACL only the elevated account
        # and the launching user can change. Do not recursively delete it;
        # preserve runtime logs/backups for troubleshooting and only replace
        # the artifacts this script owns.
        Remove-Item release\ChromeTranslateRepair.exe -Force -ErrorAction SilentlyContinue
    }
    New-Item -ItemType Directory -Force release | Out-Null
    & $go build -trimpath -ldflags '-s -w -H=windowsgui' -o release\ChromeTranslateRepair.exe .
    if ($LASTEXITCODE -ne 0) { throw 'go build failed' }

    Copy-Item README.md, THIRD_PARTY_NOTICES.md, TRANSLATION_PROTOCOLS.md, LICENSE-BRAVE -Destination release -Force
    if (Test-Path release\data) {
        Write-Warning 'release\data exists (portable runtime data); it is preserved, not deleted.'
    }
    Write-Host 'Built release\ChromeTranslateRepair.exe (portable GUI)'
} finally {
    Pop-Location
}
