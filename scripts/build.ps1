$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$goExe = 'go'
if (-not (Get-Command $goExe -ErrorAction SilentlyContinue)) {
    if (Test-Path 'C:\Program Files\Go\bin\go.exe') {
        $env:PATH = "C:\Program Files\Go\bin;$env:PATH"
    } else {
        throw "Go compiler not found. Install Go or add it to PATH."
    }
}

Write-Host "[1/2] Building React/Vite Control Center UI..." -ForegroundColor Cyan
Push-Location (Join-Path $root 'ui')
try {
    npm run build
    if ($LASTEXITCODE -ne 0) { throw "UI build failed with exit code $LASTEXITCODE" }
} finally {
    Pop-Location
}

Write-Host "[2/2] Compiling portable VLan.exe (CGO_ENABLED=0, embedded UI)..." -ForegroundColor Cyan
Push-Location $root
try {
    $env:CGO_ENABLED = '0'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    go build -ldflags="-s -w" -o (Join-Path $root 'VLan.exe') .
    if ($LASTEXITCODE -ne 0) { throw "Go build failed with exit code $LASTEXITCODE" }
} finally {
    Pop-Location
}

$exe = Get-Item (Join-Path $root 'VLan.exe')
$sizeMB = [math]::Round($exe.Length / 1MB, 2)
Write-Host "Done! Built $($exe.FullName) ($sizeMB MB)" -ForegroundColor Green

Write-Host "[3/3] Packaging VLan-Windows-x64.zip..." -ForegroundColor Cyan
$zipPath = Join-Path $root 'VLan-Windows-x64.zip'
$stage = Join-Path $env:TEMP ("vlan_pkg_" + [guid]::NewGuid().ToString('N').Substring(0, 8))
New-Item -ItemType Directory -Force -Path (Join-Path $stage 'scripts') | Out-Null
try {
    Copy-Item (Join-Path $root 'VLan.exe') $stage
    Copy-Item (Join-Path $root 'Setup-Firewall.bat') $stage
    Copy-Item (Join-Path $root 'README.md') $stage
    Copy-Item (Join-Path $root 'scripts\setup-firewall.ps1') (Join-Path $stage 'scripts\setup-firewall.ps1')
    if (Test-Path $zipPath) { Remove-Item -Force $zipPath }
    Compress-Archive -Path (Join-Path $stage '*') -DestinationPath $zipPath -CompressionLevel Optimal
    $zipItem = Get-Item $zipPath
    $zipMB = [math]::Round($zipItem.Length / 1MB, 2)
    Write-Host "Packaged $($zipItem.FullName) ($zipMB MB)" -ForegroundColor Green
} finally {
    if (Test-Path $stage) { Remove-Item -Recurse -Force $stage -ErrorAction SilentlyContinue }
}
