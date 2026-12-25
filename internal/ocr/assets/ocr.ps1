# Windows PowerShell 5.1 and Windows 10/11 WinRT. Runtime testing requires Windows.
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$null = [Windows.Storage.StorageFile,Windows.Storage,ContentType=WindowsRuntime]
$null = [Windows.Storage.FileAccessMode,Windows.Storage,ContentType=WindowsRuntime]
$null = [Windows.Storage.Streams.IRandomAccessStream,Windows.Storage.Streams,ContentType=WindowsRuntime]
$null = [Windows.Storage.Streams.InMemoryRandomAccessStream,Windows.Storage.Streams,ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.BitmapDecoder,Windows.Graphics.Imaging,ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.BitmapFrame,Windows.Graphics.Imaging,ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.BitmapTransform,Windows.Graphics.Imaging,ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.SoftwareBitmap,Windows.Graphics.Imaging,ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.BitmapPixelFormat,Windows.Graphics.Imaging,ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.BitmapAlphaMode,Windows.Graphics.Imaging,ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.ExifOrientationMode,Windows.Graphics.Imaging,ContentType=WindowsRuntime]
$null = [Windows.Graphics.Imaging.ColorManagementMode,Windows.Graphics.Imaging,ContentType=WindowsRuntime]
$null = [Windows.Data.Pdf.PdfDocument,Windows.Data.Pdf,ContentType=WindowsRuntime]
$null = [Windows.Data.Pdf.PdfPageRenderOptions,Windows.Data.Pdf,ContentType=WindowsRuntime]
$null = [Windows.Media.Ocr.OcrEngine,Windows.Foundation,ContentType=WindowsRuntime]
$null = [Windows.Media.Ocr.OcrResult,Windows.Foundation,ContentType=WindowsRuntime]
$null = [Windows.Globalization.Language,Windows.Globalization,ContentType=WindowsRuntime]

$asTask = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
    $_.Name -eq 'AsTask' -and $_.IsGenericMethod -and $_.GetParameters().Count -eq 1 -and
    $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1'
} | Select-Object -First 1
$asAction = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
    $_.Name -eq 'AsTask' -and -not $_.IsGenericMethod -and $_.GetParameters().Count -eq 1 -and
    $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncAction'
} | Select-Object -First 1

function Await($operation, [type]$type) {
    $task = $asTask.MakeGenericMethod($type).Invoke($null, @($operation))
    $task.GetAwaiter().GetResult()
}
function Await-Action($operation) {
    $task = $asAction.Invoke($null, @($operation))
    $task.GetAwaiter().GetResult()
}
function Write-Line($obj) {
    [Console]::WriteLine((ConvertTo-Json -Compress -InputObject $obj))
}

$langs = @([Windows.Media.Ocr.OcrEngine]::AvailableRecognizerLanguages | ForEach-Object { $_.LanguageTag })
if ($args.Count -eq 1 -and $args[0] -eq 'info') {
    Write-Line @{ languages = $langs }
    exit 0
}
if ($args.Count -lt 2 -or $args[0] -ne 'ocr') { throw 'Usage: ocr.ps1 info | ocr <file> [--pages 2,5]' }
$engines = @(foreach ($prefix in @('ar', 'en')) {
    $tag = $langs | Where-Object { ($_ -split '-')[0] -eq $prefix } | Select-Object -First 1
    if ($tag) {
        [Windows.Media.Ocr.OcrEngine]::TryCreateFromLanguage((New-Object -TypeName Windows.Globalization.Language -ArgumentList $tag))
    }
})
if ($engines.Count -eq 0) { throw 'Install Windows Arabic or English OCR language support.' }

$maxDimension = [Windows.Media.Ocr.OcrEngine]::MaxImageDimension
function Recognize($frame) {
    $w = [double]$frame.PixelWidth
    $h = [double]$frame.PixelHeight
    if ($w -le 0 -or $h -le 0 -or $w * $h -gt 40000000) { throw 'Image dimensions exceed safe limits.' }
    $scale = [Math]::Min(1.0, $maxDimension / [Math]::Max($w, $h))
    $transform = New-Object Windows.Graphics.Imaging.BitmapTransform
    $transform.ScaledWidth = [uint32][Math]::Max(1, [Math]::Floor($w * $scale))
    $transform.ScaledHeight = [uint32][Math]::Max(1, [Math]::Floor($h * $scale))
    $bitmap = Await ($frame.GetSoftwareBitmapAsync([Windows.Graphics.Imaging.BitmapPixelFormat]::Gray8,
        [Windows.Graphics.Imaging.BitmapAlphaMode]::Ignore, $transform,
        [Windows.Graphics.Imaging.ExifOrientationMode]::RespectExifOrientation,
        [Windows.Graphics.Imaging.ColorManagementMode]::DoNotColorManage)) ([Windows.Graphics.Imaging.SoftwareBitmap])
    try {
        $best = ''
        $letters = -1
        foreach ($engine in $engines) {
            $result = Await ($engine.RecognizeAsync($bitmap)) ([Windows.Media.Ocr.OcrResult])
            $text = ($result.Lines | ForEach-Object { $_.Text }) -join "`n"
            $n = [regex]::Matches($text, '\p{L}').Count
            if ($n -gt $letters) { $best = $text; $letters = $n }
        }
        return $best
    } finally { $bitmap.Dispose() }
}

$file = Await ([Windows.Storage.StorageFile]::GetFileFromPathAsync($args[1])) ([Windows.Storage.StorageFile])
$isPDF = [IO.Path]::GetExtension($args[1]) -ieq '.pdf'
$inputStream = $null
try {
    if ($isPDF) {
        $pdf = Await ([Windows.Data.Pdf.PdfDocument]::LoadFromFileAsync($file)) ([Windows.Data.Pdf.PdfDocument])
        $count = $pdf.PageCount
    } else {
        $inputStream = Await ($file.OpenAsync([Windows.Storage.FileAccessMode]::Read)) ([Windows.Storage.Streams.IRandomAccessStream])
        $decoder = Await ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($inputStream)) ([Windows.Graphics.Imaging.BitmapDecoder])
        $count = $decoder.FrameCount
    }
    if ($count -lt 1 -or $count -gt 2000) { throw 'Invalid page count.' }
    $pages = 1..$count
    if ($args.Count -gt 2) {
        if ($args.Count -ne 4 -or $args[2] -ne '--pages') { throw 'Invalid page selection.' }
        $pages = @($args[3] -split ',' | ForEach-Object { [int]$_ } | Sort-Object -Unique)
    }
    foreach ($number in $pages) {
        if ($number -lt 1 -or $number -gt $count) { throw 'Page out of range.' }
        if ($isPDF) {
            $page = $pdf.GetPage($number - 1)
            $stream = New-Object Windows.Storage.Streams.InMemoryRandomAccessStream
            try {
                $w = $page.Size.Width
                $h = $page.Size.Height
                if ($w -le 0 -or $h -le 0) { throw 'Invalid PDF page dimensions.' }
                $scale = [Math]::Min(200.0/96, $maxDimension / [Math]::Max($w,$h))
                $options = New-Object Windows.Data.Pdf.PdfPageRenderOptions
                $options.DestinationWidth = [uint32][Math]::Max(1,[Math]::Floor($w * $scale))
                $options.DestinationHeight = [uint32][Math]::Max(1,[Math]::Floor($h * $scale))
                Await-Action ($page.RenderToStreamAsync($stream, $options))
                $stream.Seek(0)
                $image = Await ([Windows.Graphics.Imaging.BitmapDecoder]::CreateAsync($stream)) ([Windows.Graphics.Imaging.BitmapDecoder])
                $text = Recognize $image
            } finally { $stream.Dispose(); $page.Dispose() }
        } else {
            $frame = Await ($decoder.GetFrameAsync($number - 1)) ([Windows.Graphics.Imaging.BitmapFrame])
            $text = Recognize $frame
        }
        Write-Line @{ page = $number; text = $text }
    }
} finally {
    if ($inputStream) { $inputStream.Dispose() }
}
