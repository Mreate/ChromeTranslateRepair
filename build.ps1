$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
$appVersion = '1.0.0'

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
$innoScript = Join-Path $root 'installer\ChromeTranslateRepair.iss'
if (-not (Test-Path $innoScript)) { throw 'installer\ChromeTranslateRepair.iss is missing' }
$innoSource = Get-Content -Raw -Encoding UTF8 $innoScript
$innoVersion = [regex]::Match($innoSource, '#define AppVersion "([^"]+)"').Groups[1].Value
if ($innoVersion -ne $appVersion) {
    throw "version mismatch: build.ps1 has $appVersion, installer has $innoVersion"
}

$go = Join-Path $root '.tools\go\bin\go.exe'
if (-not (Test-Path $go)) {
    $go = (Get-Command go -ErrorAction Stop).Source
}
$gofmt = Join-Path $root '.tools\go\bin\gofmt.exe'
if (-not (Test-Path $gofmt)) {
    $gofmt = (Get-Command gofmt -ErrorAction Stop).Source
}

function Set-WindowsIconResource {
    param(
        [Parameter(Mandatory = $true)][string]$ExecutablePath,
        [Parameter(Mandatory = $true)][string]$IconPath
    )
    if (-not (Test-Path $ExecutablePath)) { throw "executable not found: $ExecutablePath" }
    if (-not (Test-Path $IconPath)) { throw "icon not found: $IconPath" }

    if (-not ('ChromeTranslateRepairIconResources' -as [type])) {
        Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class ChromeTranslateRepairIconResources {
    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    public static extern IntPtr BeginUpdateResourceW(string fileName, bool deleteExisting);
    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    public static extern bool UpdateResourceW(IntPtr update, IntPtr type, IntPtr name, ushort language, byte[] data, uint size);
    [DllImport("kernel32.dll", SetLastError = true)]
    public static extern bool EndUpdateResourceW(IntPtr update, bool discard);
}
'@
    }

    $bytes = [IO.File]::ReadAllBytes($IconPath)
    if ([BitConverter]::ToUInt16($bytes, 0) -ne 0 -or [BitConverter]::ToUInt16($bytes, 2) -ne 1) {
        throw "not an ICO file: $IconPath"
    }
    $count = [BitConverter]::ToUInt16($bytes, 4)
    if ($count -eq 0) { throw "ICO file has no images: $IconPath" }
    $entries = @()
    for ($i = 0; $i -lt $count; $i++) {
        $offset = 6 + 16 * $i
        $length = [BitConverter]::ToUInt32($bytes, $offset + 8)
        $dataOffset = [BitConverter]::ToUInt32($bytes, $offset + 12)
        if ($dataOffset + $length -gt $bytes.Length) { throw "ICO image is truncated: $IconPath" }
        $image = New-Object byte[] $length
        [Array]::Copy($bytes, $dataOffset, $image, 0, $length)
        $entries += [pscustomobject]@{
            Width = $bytes[$offset]
            Height = $bytes[$offset + 1]
            Colors = $bytes[$offset + 2]
            Planes = [BitConverter]::ToUInt16($bytes, $offset + 4)
            Bits = [BitConverter]::ToUInt16($bytes, $offset + 6)
            Length = $length
            Image = $image
        }
    }

    $group = New-Object IO.MemoryStream
    $writer = New-Object IO.BinaryWriter($group)
    try {
        $writer.Write([UInt16]0)
        $writer.Write([UInt16]1)
        $writer.Write([UInt16]$count)
        for ($i = 0; $i -lt $count; $i++) {
            $entry = $entries[$i]
            $writer.Write([byte]$entry.Width)
            $writer.Write([byte]$entry.Height)
            $writer.Write([byte]$entry.Colors)
            $writer.Write([byte]0)
            $writer.Write([UInt16]$entry.Planes)
            $writer.Write([UInt16]$entry.Bits)
            $writer.Write([UInt32]$entry.Length)
            $writer.Write([UInt16]($i + 1))
        }
        $writer.Flush()
        $groupData = $group.ToArray()
    } finally {
        $writer.Dispose()
        $group.Dispose()
    }

    $update = [ChromeTranslateRepairIconResources]::BeginUpdateResourceW($ExecutablePath, $false)
    if ($update -eq [IntPtr]::Zero) {
        throw "BeginUpdateResourceW failed: $([Runtime.InteropServices.Marshal]::GetLastWin32Error())"
    }
    try {
        for ($i = 0; $i -lt $count; $i++) {
            $entry = $entries[$i]
            $resourceId = [IntPtr]($i + 1)
            if (-not [ChromeTranslateRepairIconResources]::UpdateResourceW($update, [IntPtr]3, $resourceId, 0, $entry.Image, [uint32]$entry.Length)) {
                throw "UpdateResourceW(RT_ICON) failed: $([Runtime.InteropServices.Marshal]::GetLastWin32Error())"
            }
        }
        if (-not [ChromeTranslateRepairIconResources]::UpdateResourceW($update, [IntPtr]14, [IntPtr]1, 0, $groupData, [uint32]$groupData.Length)) {
            throw "UpdateResourceW(RT_GROUP_ICON) failed: $([Runtime.InteropServices.Marshal]::GetLastWin32Error())"
        }
        if (-not [ChromeTranslateRepairIconResources]::EndUpdateResourceW($update, $false)) {
            throw "EndUpdateResourceW failed: $([Runtime.InteropServices.Marshal]::GetLastWin32Error())"
        }
        $update = [IntPtr]::Zero
    } finally {
        if ($update -ne [IntPtr]::Zero) {
            [ChromeTranslateRepairIconResources]::EndUpdateResourceW($update, $true) | Out-Null
        }
    }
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

    $buildRoot = Join-Path $root 'build'
    $binOutput = Join-Path $buildRoot 'bin'
    $desktopOutput = Join-Path $buildRoot 'desktop'
    $installPackage = Join-Path $buildRoot 'package-install'
    $portablePackage = Join-Path $buildRoot 'package-portable'
    $releaseOutput = Join-Path $root 'release'
    foreach ($directory in @($binOutput, $desktopOutput, $installPackage, $portablePackage)) {
        if (Test-Path $directory) {
            Remove-Item $directory -Recurse -Force
        }
        New-Item -ItemType Directory -Force $directory | Out-Null
    }

    # Release is a distributable output directory: rebuild it from scratch so
    # no local logs, backups, or older artifacts can be mistaken for release
    # content. The Go service can leave an ACL-protected data\ directory behind;
    # move it into build\ first because a non-elevated shell may not be able to
    # delete its files directly.
    if (-not (Test-Path $releaseOutput)) {
        New-Item -ItemType Directory -Force $releaseOutput | Out-Null
    }
    $releaseData = Join-Path $releaseOutput 'data'
    if (Test-Path $releaseData) {
        $archive = Join-Path $buildRoot ("release-data-" + (Get-Date -Format 'yyyyMMddHHmmss'))
        Move-Item -LiteralPath $releaseData -Destination $archive -Force
    }
    Get-ChildItem $releaseOutput -Force | Remove-Item -Recurse -Force

    & $go build -trimpath -ldflags '-s -w' -o (Join-Path $binOutput 'ChromeTranslateRepair.Backend.exe') .\cmd\ChromeTranslateRepair
    if ($LASTEXITCODE -ne 0) { throw 'backend build failed' }
    & $go build -trimpath -ldflags '-s -w' -o (Join-Path $binOutput 'ChromeTranslateRepair.CLI.exe') .\cmd\ChromeTranslateRepair
    if ($LASTEXITCODE -ne 0) { throw 'CLI build failed' }
    & $go build -trimpath -ldflags '-s -w -H=windowsgui' -o (Join-Path $binOutput 'ChromeTranslateRepair.exe') .\cmd\ChromeTranslateRepairLauncher
    if ($LASTEXITCODE -ne 0) { throw 'launcher build failed' }
    Set-WindowsIconResource (Join-Path $binOutput 'ChromeTranslateRepair.exe') (Join-Path $root 'assets\branding\app.ico')

    $node = Get-Command node -ErrorAction Stop
    $jsTests = @((Get-ChildItem (Join-Path $root 'internal\assets\translate_assets\test') -Filter *.test.js) + (Get-ChildItem (Join-Path $root 'internal\assets\ui\test') -Filter *.test.js)) | ForEach-Object { $_.FullName }
    & $node.Source --test @jsTests
    if ($LASTEXITCODE -ne 0) { throw 'browser client tests failed' }
    & $node.Source (Join-Path $root 'scripts\smoke-desktop-backend.mjs') (Join-Path $binOutput 'ChromeTranslateRepair.Backend.exe')
    if ($LASTEXITCODE -ne 0) { throw 'desktop backend smoke test failed' }

    & dotnet test (Join-Path $root 'desktop\ChromeTranslateRepair.Desktop.Tests\ChromeTranslateRepair.Desktop.Tests.csproj') -c Release
    if ($LASTEXITCODE -ne 0) { throw '.NET desktop tests failed' }

    & dotnet publish (Join-Path $root 'desktop\ChromeTranslateRepair.Desktop.csproj') `
        -c Release -r win-x64 --self-contained false -o $desktopOutput
    if ($LASTEXITCODE -ne 0) { throw '.NET desktop publish failed' }

    # Keep only runtime files that the WinForms shell loads. The WPF assembly
    # is a transitive part of the WebView2 package and is never used here.
    Remove-Item (Join-Path $desktopOutput '*.pdb') -Force -ErrorAction SilentlyContinue
    Get-ChildItem -Path $desktopOutput -Filter 'Microsoft.Web.WebView2.*.xml' -File | Remove-Item -Force
    Remove-Item (Join-Path $desktopOutput 'Microsoft.Web.WebView2.Wpf.dll') -Force -ErrorAction SilentlyContinue

    $webViewLicense = Join-Path $root 'third_party_licenses\WebView2-LICENSE.txt'
    $webViewNotice = Join-Path $root 'third_party_licenses\WebView2-NOTICE.txt'
    $distributionReadme = Join-Path $root 'docs\README-Distribution.md'
    if ((-not (Test-Path $webViewLicense)) -or (-not (Test-Path $webViewNotice)) -or (-not (Test-Path $distributionReadme))) {
        throw 'distribution documents are missing'
    }

    # Installed package: launcher + desktop shell + Go engine + CLI/service host.
    Copy-Item -Path (Join-Path $desktopOutput '*') -Destination $installPackage -Recurse -Force
    Copy-Item -Path (Join-Path $binOutput 'ChromeTranslateRepair.exe'), (Join-Path $binOutput 'ChromeTranslateRepair.Backend.exe'), (Join-Path $binOutput 'ChromeTranslateRepair.CLI.exe') -Destination $installPackage -Force
    Copy-Item -Path (Join-Path $root 'LICENSE'), (Join-Path $root 'LICENSE-GO'), (Join-Path $root 'THIRD_PARTY_NOTICES.md') -Destination $installPackage -Force
    New-Item -ItemType Directory -Force (Join-Path $installPackage 'third_party_licenses') | Out-Null
    Copy-Item $webViewLicense, $webViewNotice -Destination (Join-Path $installPackage 'third_party_licenses') -Force
    Copy-Item -Path $distributionReadme -Destination (Join-Path $installPackage 'README.md') -Force

    # Portable package: same launcher/shell, no CLI and no service installer.
    # The launcher is what shows the "extract the whole ZIP" message when a
    # required DLL is missing.
    Copy-Item -Path (Join-Path $desktopOutput '*') -Destination $portablePackage -Recurse -Force
    Copy-Item -Path (Join-Path $binOutput 'ChromeTranslateRepair.exe'), (Join-Path $binOutput 'ChromeTranslateRepair.Backend.exe') -Destination $portablePackage -Force
    Copy-Item -Path (Join-Path $root 'LICENSE'), (Join-Path $root 'LICENSE-GO'), (Join-Path $root 'THIRD_PARTY_NOTICES.md') -Destination $portablePackage -Force
    New-Item -ItemType Directory -Force (Join-Path $portablePackage 'third_party_licenses') | Out-Null
    Copy-Item $webViewLicense, $webViewNotice -Destination (Join-Path $portablePackage 'third_party_licenses') -Force
    Copy-Item -Path $distributionReadme -Destination (Join-Path $portablePackage 'README.md') -Force

    # Build the Inno Setup installer from the installed package. The compiler
    # comes from the Tools.InnoSetup NuGet package so the build does not depend
    # on GitHub or a system-wide Inno Setup installation.
    $innoProject = Join-Path $root 'installer\InnoSetup.Restore.csproj'
    if (-not (Test-Path $innoProject)) { throw 'installer\InnoSetup.Restore.csproj is missing' }
    $innoPackages = Join-Path $buildRoot 'innosetup-packages'
    & dotnet restore $innoProject --packages $innoPackages
    if ($LASTEXITCODE -ne 0) { throw 'Inno Setup restore failed' }
    $iscc = Join-Path $innoPackages 'tools.innosetup\6.4.3\tools\ISCC.exe'
    if (-not (Test-Path $iscc)) { throw 'Inno Setup compiler (ISCC.exe) is missing' }
    & $iscc "/DAppVersion=$appVersion" $innoScript
    if ($LASTEXITCODE -ne 0) { throw 'installer build failed' }
    $setupPath = Join-Path $releaseOutput 'ChromeTranslateRepair-Setup.exe'
    if (-not (Test-Path $setupPath)) { throw 'installer output is missing' }

    Compress-Archive -Path (Join-Path $portablePackage '*') -DestinationPath (Join-Path $releaseOutput 'ChromeTranslateRepair-Portable.zip') -Force

    $hashes = Get-FileHash $setupPath, (Join-Path $releaseOutput 'ChromeTranslateRepair-Portable.zip') -Algorithm SHA256
    $hashLines = $hashes | ForEach-Object { "$($_.Hash)  $([IO.Path]::GetFileName($_.Path))" }
    # LF keeps SHA256SUMS usable with sha256sum on Windows and POSIX tools.
    [IO.File]::WriteAllText((Join-Path $releaseOutput 'SHA256SUMS.txt'), (($hashLines -join "`n") + "`n"), [Text.Encoding]::ASCII)

    Write-Host "Built ${appVersion}:"
    Write-Host "  release\ChromeTranslateRepair-Setup.exe"
    Write-Host "  release\ChromeTranslateRepair-Portable.zip"
    Write-Host "  release\SHA256SUMS.txt"
} finally {
    Pop-Location
}
