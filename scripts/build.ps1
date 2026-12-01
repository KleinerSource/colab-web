param(
    [switch]$SkipFrontend
)

$ErrorActionPreference = "Stop"

if (-not $SkipFrontend) {
    Write-Host "==> Installing frontend dependencies..." -ForegroundColor Cyan
    pnpm --dir web install
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    Write-Host "==> Building frontend bundle into internal/webui/dist..." -ForegroundColor Cyan
    pnpm --dir web run build
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}

Write-Host "==> Building embedded Linux colab-worker binary..." -ForegroundColor Cyan
go generate ./internal/workerbin
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "==> Building colab-web.exe..." -ForegroundColor Cyan
go build -ldflags="-s -w" -o colab-web.exe ./cmd/colab-web
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host "==> Build complete: .\colab-web.exe" -ForegroundColor Green
