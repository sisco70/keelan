param(
    [string]$Version = ""
)

$ErrorActionPreference = "Stop"

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$DesktopDir = Resolve-Path (Join-Path $ScriptDir "..\..")
$RepoRoot = Resolve-Path (Join-Path $DesktopDir "..")

if ([string]::IsNullOrWhiteSpace($Version)) {
    $VersionFile = Join-Path $RepoRoot "VERSION"
    if (Test-Path $VersionFile) {
        $Version = (Get-Content $VersionFile -Raw).Trim()
    } else {
        $Version = "0.1.0"
    }
}

$DistDir = Join-Path $ScriptDir "dist"
$StageDir = Join-Path $ScriptDir "stage"

if (Test-Path $DistDir) { Remove-Item -Recurse -Force $DistDir }
if (Test-Path $StageDir) { Remove-Item -Recurse -Force $StageDir }
New-Item -ItemType Directory -Force -Path $StageDir | Out-Null

try {
    Push-Location $DesktopDir
    try {
        $env:GOOS = "windows"
        $env:GOARCH = "amd64"

        Write-Host "Building keelan.exe (CLI) for windows/amd64..."
        $env:CGO_ENABLED = "0"
        go build -trimpath -ldflags="-s -w -X main.version=$Version" -o (Join-Path $StageDir "keelan.exe") ./cmd/keelan
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

        Write-Host "Building keelan-daemon.exe (silent background daemon) for windows/amd64..."
        go build -trimpath -ldflags="-s -w -H=windowsgui -X main.version=$Version" -o (Join-Path $StageDir "keelan-daemon.exe") ./cmd/keelan
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

        Write-Host "Building keelan-ui.exe (Wails v3 WebView2) for windows/amd64..."
        go build -tags "production" -trimpath -ldflags="-s -w -H=windowsgui -X main.version=$Version" -o (Join-Path $StageDir "keelan-ui.exe") ./cmd/keelan-ui
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    } finally {
        Pop-Location
    }

    $Iscc = Get-Command iscc -ErrorAction SilentlyContinue
    if (-not $Iscc) {
        $DefaultIscc = "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe"
        if (Test-Path $DefaultIscc) {
            $IsccPath = $DefaultIscc
        } else {
            throw "Inno Setup compiler (ISCC.exe) not found. Install Inno Setup 6."
        }
    } else {
        $IsccPath = $Iscc.Source
    }

    Write-Host "Packaging Inno Setup installer for KeeLan $Version..."
    & $IsccPath "/DMyAppVersion=$Version" (Join-Path $ScriptDir "keelan.iss")
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Write-Host "Built $(Join-Path $DistDir "keelan_${Version}_windows_amd64_setup.exe")"
} finally {
    if (Test-Path $StageDir) { Remove-Item -Recurse -Force $StageDir }
}
