$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

$content = Get-Content -Raw internal/version/version.go
if ($content -notmatch 'Version\s*=\s*"([0-9]+\.[0-9]+\.[0-9]+)"') {
    throw "Nie znaleziono wersji w internal/version/version.go"
}
$version = $Matches[1]

$sessionContent = Get-Content -Raw internal/session/session.go
if ($sessionContent -notmatch '\sFileName\s*=\s*"([^"]+)"') {
    throw "Nie znaleziono FileName w internal/session/session.go"
}
$sessionFileName = $Matches[1]

$go = "C:\Program Files\Go\bin\go.exe"
if (-not (Test-Path $go)) {
    $go = "go"
}

& $go test ./...
if ($LASTEXITCODE -ne 0) {
    throw "go test failed"
}

& $go vet ./...
if ($LASTEXITCODE -ne 0) {
    throw "go vet failed"
}

New-Item -ItemType Directory -Force -Path dist | Out-Null
& $go run github.com/tc-hib/go-winres@v0.3.3 make --in installer/winres.json --arch amd64 --out rsrc --product-version $version --file-version $version
if ($LASTEXITCODE -ne 0) {
    throw "go-winres failed"
}
& $go build -trimpath -ldflags "-s -w -X librus/internal/version.Version=$version" -o dist\librus.exe .
if ($LASTEXITCODE -ne 0) {
    throw "go build failed"
}

$isccCandidates = @(
    "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe",
    "${env:ProgramFiles(x86)}\Inno Setup 6\ISCC.exe",
    "$env:ProgramFiles\Inno Setup 6\ISCC.exe"
) | Where-Object { $_ -and (Test-Path $_) }

$iscc = $isccCandidates | Select-Object -First 1
if (-not $iscc) {
    throw "Nie znaleziono Inno Setup 6 (ISCC.exe). Zainstaluj Inno Setup 6."
}

& $iscc "/DAppVersion=$version" "/DSessionFileName=$sessionFileName" "installer\librus.iss"
if ($LASTEXITCODE -ne 0) {
    throw "ISCC failed"
}

Write-Host ""
Write-Host "Zbudowano:"
Write-Host "  dist\librus.exe"
Write-Host "  dist\librus-setup.exe"
