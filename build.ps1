$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
$appVersion = '0.6.0'

$goSource = Get-Content -Raw -Encoding UTF8 (Join-Path $root 'cmd\ChromeTranslateRepair\main.go')
$goVersion = [regex]::Match($goSource, 'appVersion\s*=\s*"([^"]+)"').Groups[1].Value
if ($goVersion -ne $appVersion) {
    throw "version mismatch: build.ps1 has $appVersion, main.go has $goVersion"
}
$desktopProject = Get-Content -Raw -Encoding UTF8 (Join-Path $root 'desktop\ChromeTranslateRepair.Desktop.csproj')
$desktopVersion = [regex]::Match($desktopProject, '<Version>([^<]+)</Version>').Groups[1].Value
if ($desktopVersion -ne $appVersion) {
    throw "version mismatch: build.ps1 has $appVersion, desktop project has $desktopVersion"
}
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
    & $go test -count=1 ./...
    if ($LASTEXITCODE -ne 0) { throw 'go test failed' }

    & $go vet ./...
    if ($LASTEXITCODE -ne 0) { throw 'go vet failed' }

    $goFiles = @(Get-ChildItem -Path (Join-Path $root 'cmd'), (Join-Path $root 'internal') -Recurse -Filter *.go | ForEach-Object { $_.FullName })
    $unformatted = & $gofmt -l $goFiles
    if ($unformatted) {
        throw "gofmt failed:`n$($unformatted -join "`n")"
    }

    if (Test-Path release) {
        # Preserve portable runtime logs/backups and replace only owned artifacts.
        Remove-Item release\ChromeTranslateRepair.exe -Force -ErrorAction SilentlyContinue
        Remove-Item release\ChromeTranslateRepair.Backend.exe -Force -ErrorAction SilentlyContinue
        Remove-Item release\ChromeTranslateRepair.CLI.exe -Force -ErrorAction SilentlyContinue
    }
    New-Item -ItemType Directory -Force release | Out-Null
    & $go build -trimpath -ldflags '-s -w' -o release\ChromeTranslateRepair.Backend.exe .\cmd\ChromeTranslateRepair
    if ($LASTEXITCODE -ne 0) { throw 'backend build failed' }
    & $go build -trimpath -ldflags '-s -w' -o release\ChromeTranslateRepair.CLI.exe .\cmd\ChromeTranslateRepair
    if ($LASTEXITCODE -ne 0) { throw 'CLI build failed' }

    $node = Get-Command node -ErrorAction Stop
    $jsTests = @((Get-ChildItem (Join-Path $root 'internal\assets\translate_assets\test') -Filter *.test.js) + (Get-ChildItem (Join-Path $root 'internal\assets\ui\test') -Filter *.test.js)) | ForEach-Object { $_.FullName }
    & $node.Source --test @jsTests
    if ($LASTEXITCODE -ne 0) { throw 'browser client tests failed' }
    & $node.Source (Join-Path $root 'scripts\smoke-desktop-backend.mjs') (Join-Path $root 'release\ChromeTranslateRepair.Backend.exe')
    if ($LASTEXITCODE -ne 0) { throw 'desktop backend smoke test failed' }

    & dotnet test (Join-Path $root 'desktop\ChromeTranslateRepair.Desktop.Tests\ChromeTranslateRepair.Desktop.Tests.csproj') -c Release
    if ($LASTEXITCODE -ne 0) { throw '.NET desktop tests failed' }

    $desktopOutput = Join-Path $root 'build\desktop'
    if (Test-Path $desktopOutput) {
        Remove-Item $desktopOutput -Recurse -Force
    }
    & dotnet publish (Join-Path $root 'desktop\ChromeTranslateRepair.Desktop.csproj') `
        -c Release -r win-x64 --self-contained false -o $desktopOutput
    if ($LASTEXITCODE -ne 0) { throw '.NET desktop publish failed' }

    # Keep the portable package focused on runtime files.
    Remove-Item (Join-Path $desktopOutput '*.pdb') -Force -ErrorAction SilentlyContinue
    Get-ChildItem -Path $desktopOutput -Filter 'Microsoft.Web.WebView2.*.xml' -File | Remove-Item -Force

    $webViewLicense = Join-Path $root 'third_party_licenses\WebView2-LICENSE.txt'
    $webViewNotice = Join-Path $root 'third_party_licenses\WebView2-NOTICE.txt'
    if ((-not (Test-Path $webViewLicense)) -or (-not (Test-Path $webViewNotice))) {
        throw 'WebView2 license notices are missing'
    }

    # Build a clean allowlisted package. release\data is runtime state and must
    # never be included in a distributable archive.
    $packageOutput = Join-Path $root 'build\package'
    if (Test-Path $packageOutput) {
        Remove-Item $packageOutput -Recurse -Force
    }
    New-Item -ItemType Directory -Force $packageOutput | Out-Null
    Copy-Item -Path (Join-Path $desktopOutput '*') -Destination $packageOutput -Recurse -Force
    Copy-Item release\ChromeTranslateRepair.Backend.exe, release\ChromeTranslateRepair.CLI.exe -Destination $packageOutput -Force
    Copy-Item THIRD_PARTY_NOTICES.md, TRANSLATION_PROTOCOLS.md, LICENSE, LICENSE-GO -Destination $packageOutput -Force
    New-Item -ItemType Directory -Force (Join-Path $packageOutput 'third_party_licenses') | Out-Null
    Copy-Item $webViewLicense, $webViewNotice -Destination (Join-Path $packageOutput 'third_party_licenses') -Force
    $packageReadme = (Get-Content -Raw (Join-Path $root 'README.md')).Replace('release\', '')
    Set-Content -Path (Join-Path $packageOutput 'README.md') -Value $packageReadme -Encoding utf8

    Copy-Item -Path (Join-Path $packageOutput '*') -Destination release -Recurse -Force
    Compress-Archive -Path (Join-Path $packageOutput '*') -DestinationPath release\ChromeTranslateRepair.zip -Force

    # Build the MSI from the allowlisted package. The CLI is also the service
    # host, so WiX references it explicitly; keep it out of the harvested
    # directory to avoid a duplicate file entry.
    $msiPayload = Join-Path $root 'build\msi-payload'
    if (Test-Path $msiPayload) {
        Remove-Item $msiPayload -Recurse -Force
    }
    New-Item -ItemType Directory -Force $msiPayload | Out-Null
    Copy-Item -Path (Join-Path $packageOutput '*') -Destination $msiPayload -Recurse -Force
    $serviceHost = Join-Path $msiPayload 'ChromeTranslateRepair.CLI.exe'
    if (-not (Test-Path $serviceHost)) {
        throw 'service host (ChromeTranslateRepair.CLI.exe) is missing from the package'
    }
    Remove-Item $serviceHost -Force

    & dotnet tool restore
    if ($LASTEXITCODE -ne 0) { throw 'dotnet tool restore failed' }
    & dotnet wix extension add -g WixToolset.UI.wixext/5.0.2
    if ($LASTEXITCODE -ne 0) { throw 'WiX UI extension restore failed' }
    $installer = Join-Path $root 'installer\ChromeTranslateRepair.wxs'
    if (-not (Test-Path $installer)) { throw 'installer\ChromeTranslateRepair.wxs is missing' }
    $msiPath = Join-Path $root 'release\ChromeTranslateRepair-Setup.msi'
    & dotnet wix build $installer `
        -arch x64 `
        -ext WixToolset.UI.wixext `
        -culture zh-CN `
        -d "AppVersion=$appVersion" `
        -d "PayloadDir=$packageOutput" `
        -d "MsiPayloadDir=$msiPayload" `
        -d "BrandingDir=$root\assets\branding" `
        -d "InstallAssetsDir=$root\installer\assets" `
        -o $msiPath
    if ($LASTEXITCODE -ne 0) { throw 'installer build failed' }
    & dotnet wix msi validate $msiPath
    if ($LASTEXITCODE -ne 0) { throw 'installer validation failed' }

    $hashes = Get-FileHash release\ChromeTranslateRepair.exe, release\ChromeTranslateRepair.Backend.exe, release\ChromeTranslateRepair.CLI.exe, release\ChromeTranslateRepair.dll, release\ChromeTranslateRepair.zip, release\ChromeTranslateRepair-Setup.msi -Algorithm SHA256
    $hashes | ForEach-Object { "$($_.Hash)  $([IO.Path]::GetFileName($_.Path))" } | Set-Content release\SHA256SUMS.txt -Encoding ascii

    if (Test-Path release\data) {
        Write-Warning 'release\data exists (portable runtime data); it is preserved locally but excluded from the distributable package and MSI.'
    }
    Write-Host 'Built release\ChromeTranslateRepair-Setup.msi (installer), ChromeTranslateRepair.zip (portable/dev), and the runtime binaries.'
} finally {
    Pop-Location
}
