$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing

$root = Split-Path -Parent $PSScriptRoot
$outDir = Join-Path $root 'assets\branding'
$installerAssets = Join-Path $root 'installer\assets'
$pngDir = Join-Path $root 'build\branding-png'
New-Item -ItemType Directory -Force $outDir | Out-Null
New-Item -ItemType Directory -Force $installerAssets | Out-Null
New-Item -ItemType Directory -Force $pngDir | Out-Null

$brandTop = [System.Drawing.Color]::FromArgb(255, 51, 140, 237)
$brandBottom = [System.Drawing.Color]::FromArgb(255, 37, 99, 235)
$ink = [System.Drawing.Color]::FromArgb(255, 31, 58, 95)
$muted = [System.Drawing.Color]::FromArgb(255, 91, 113, 136)
$fontName = 'Microsoft YaHei'

function New-RoundedRectPath([float]$x, [float]$y, [float]$w, [float]$h, [float]$radius) {
    $path = New-Object System.Drawing.Drawing2D.GraphicsPath
    $d = $radius * 2
    $path.AddArc($x, $y, $d, $d, 180, 90)
    $path.AddArc($x + $w - $d, $y, $d, $d, 270, 90)
    $path.AddArc($x + $w - $d, $y + $h - $d, $d, $d, 0, 90)
    $path.AddArc($x, $y + $h - $d, $d, $d, 90, 90)
    $path.CloseFigure()
    return $path
}

function New-LogoBitmap([int]$size, [bool]$withMargin = $true) {
    $bmp = New-Object System.Drawing.Bitmap($size, $size, [System.Drawing.Imaging.PixelFormat]::Format32bppArgb)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
    $g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::AntiAliasGridFit
    $g.Clear([System.Drawing.Color]::Transparent)

    $margin = 0.0
    if ($withMargin -and $size -ge 32) { $margin = $size * 0.03 }
    $inner = $size - ($margin * 2)
    $radius = $inner * 0.24
    $path = New-RoundedRectPath $margin $margin $inner $inner $radius
    $brush = New-Object System.Drawing.Drawing2D.LinearGradientBrush(
        (New-Object System.Drawing.PointF($margin, $margin)),
        (New-Object System.Drawing.PointF(($margin + $inner), ($margin + $inner))),
        $brandTop,
        $brandBottom)
    $g.FillPath($brush, $path)

    $fontSize = [Math]::Max(8, [int]($inner * 0.54))
    $font = New-Object System.Drawing.Font($fontName, $fontSize, [System.Drawing.FontStyle]::Bold, [System.Drawing.GraphicsUnit]::Pixel)
    $format = New-Object System.Drawing.StringFormat
    $format.Alignment = [System.Drawing.StringAlignment]::Center
    $format.LineAlignment = [System.Drawing.StringAlignment]::Center
    $textBrush = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::White)
    $rect = New-Object System.Drawing.RectangleF($margin, $margin, $inner, $inner)
    $g.DrawString('译', $font, $textBrush, $rect, $format)

    $font.Dispose()
    $format.Dispose()
    $textBrush.Dispose()
    $brush.Dispose()
    $path.Dispose()
    $g.Dispose()
    return $bmp
}

foreach ($size in @(16, 24, 32, 48, 64, 128, 256, 512)) {
    $bmp = New-LogoBitmap $size
    $bmp.Save((Join-Path $pngDir "$size.png"), [System.Drawing.Imaging.ImageFormat]::Png)
    $bmp.Dispose()
}
Copy-Item (Join-Path $pngDir '256.png') (Join-Path $outDir 'app-icon.png') -Force

# Assemble the multi-size Vista-style ICO (PNG-compressed entries).
$icoSizes = @(16, 24, 32, 48, 64, 128, 256)
$images = @()
foreach ($size in $icoSizes) {
    $images += [PSCustomObject]@{
        Size = $size
        Bytes = [System.IO.File]::ReadAllBytes((Join-Path $pngDir "$size.png"))
    }
}
$stream = New-Object System.IO.MemoryStream
$writer = New-Object System.IO.BinaryWriter($stream)
$writer.Write([UInt16]0)
$writer.Write([UInt16]1)
$writer.Write([UInt16]$images.Count)
$offset = 6 + (16 * $images.Count)
foreach ($image in $images) {
    $dim = if ($image.Size -eq 256) { 0 } else { $image.Size }
    $writer.Write([Byte]$dim)
    $writer.Write([Byte]$dim)
    $writer.Write([Byte]0)
    $writer.Write([Byte]0)
    $writer.Write([UInt16]1)
    $writer.Write([UInt16]32)
    $writer.Write([UInt32]$image.Bytes.Length)
    $writer.Write([UInt32]$offset)
    $offset += $image.Bytes.Length
}
foreach ($image in $images) {
    $writer.Write($image.Bytes)
}
$writer.Flush()
[System.IO.File]::WriteAllBytes((Join-Path $outDir 'app.ico'), $stream.ToArray())
$writer.Dispose()
$stream.Dispose()

function New-BannerBitmap {
    $w = 493; $h = 58
    $bmp = New-Object System.Drawing.Bitmap($w, $h, [System.Drawing.Imaging.PixelFormat]::Format24bppRgb)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
    $g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::AntiAliasGridFit
    $g.Clear([System.Drawing.Color]::White)
    $line = New-Object System.Drawing.Pen([System.Drawing.Color]::FromArgb(255, 225, 236, 249), 1)
    $g.DrawLine($line, 0, $h - 1, $w, $h - 1)
    $line.Dispose()

    $logo = New-LogoBitmap 40 $false
    $g.DrawImage($logo, 16, 9, 40, 40)
    $logo.Dispose()

    $titleFont = New-Object System.Drawing.Font($fontName, 15, [System.Drawing.FontStyle]::Bold, [System.Drawing.GraphicsUnit]::Pixel)
    $subFont = New-Object System.Drawing.Font($fontName, 9, [System.Drawing.FontStyle]::Regular, [System.Drawing.GraphicsUnit]::Pixel)
    $inkBrush = New-Object System.Drawing.SolidBrush($ink)
    $mutedBrush = New-Object System.Drawing.SolidBrush($muted)
    $g.DrawString('Chrome 翻译修复', $titleFont, $inkBrush, 68, 7)
    $g.DrawString('Chrome 原生翻译 · Edge 翻译引擎', $subFont, $mutedBrush, 69, 31)
    $titleFont.Dispose(); $subFont.Dispose(); $inkBrush.Dispose(); $mutedBrush.Dispose()
    $g.Dispose()
    return $bmp
}

function New-DialogBitmap {
    $w = 493; $h = 312
    $bmp = New-Object System.Drawing.Bitmap($w, $h, [System.Drawing.Imaging.PixelFormat]::Format24bppRgb)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
    $g.TextRenderingHint = [System.Drawing.Text.TextRenderingHint]::AntiAliasGridFit
    $bg = New-Object System.Drawing.Drawing2D.LinearGradientBrush(
        (New-Object System.Drawing.PointF(0, 0)),
        (New-Object System.Drawing.PointF($w, $h)),
        [System.Drawing.Color]::FromArgb(255, 249, 252, 255),
        [System.Drawing.Color]::FromArgb(255, 232, 242, 255))
    $g.FillRectangle($bg, 0, 0, $w, $h)
    $bg.Dispose()

    $glow = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::FromArgb(36, 51, 140, 237))
    $g.FillEllipse($glow, -90, -110, 330, 330)
    $glow.Dispose()

    $logo = New-LogoBitmap 96 $false
    $g.DrawImage($logo, 38, 54, 96, 96)
    $logo.Dispose()

    $titleFont = New-Object System.Drawing.Font($fontName, 27, [System.Drawing.FontStyle]::Bold, [System.Drawing.GraphicsUnit]::Pixel)
    $subFont = New-Object System.Drawing.Font($fontName, 13, [System.Drawing.FontStyle]::Regular, [System.Drawing.GraphicsUnit]::Pixel)
    $smallFont = New-Object System.Drawing.Font($fontName, 9, [System.Drawing.FontStyle]::Regular, [System.Drawing.GraphicsUnit]::Pixel)
    $inkBrush = New-Object System.Drawing.SolidBrush($ink)
    $mutedBrush = New-Object System.Drawing.SolidBrush($muted)
    $g.DrawString('Chrome 翻译修复', $titleFont, $inkBrush, 154, 66)
    $g.DrawString('让 Chrome 原生翻译重新工作', $subFont, $mutedBrush, 156, 106)
    $g.DrawString('安装程序会注册 Windows 服务，翻译由服务在后台执行。', $smallFont, $mutedBrush, 40, 242)
    $g.DrawString('开启“开机自动启动”后，服务随 Windows 启动，无需登录，也不会弹出 UAC。', $smallFont, $mutedBrush, 40, 260)
    $titleFont.Dispose(); $subFont.Dispose(); $smallFont.Dispose(); $inkBrush.Dispose(); $mutedBrush.Dispose()
    $g.Dispose()
    return $bmp
}

$banner = New-BannerBitmap
$banner.Save((Join-Path $installerAssets 'wix-banner.bmp'), [System.Drawing.Imaging.ImageFormat]::Bmp)
$banner.Dispose()
$dialog = New-DialogBitmap
$dialog.Save((Join-Path $installerAssets 'wix-dialog.bmp'), [System.Drawing.Imaging.ImageFormat]::Bmp)
$dialog.Dispose()

Write-Host "Branding assets written to $outDir"
