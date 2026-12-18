param(
    [string]$OutputDir = 'out/replay-check',
    [string]$Go = 'go'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$repo = Split-Path -Parent $PSScriptRoot
$output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDir)
$binary = Join-Path $output 'dezirobroso.exe'
$previousCgo = $env:CGO_ENABLED

function Invoke-CLI {
    & $binary @args
    if ($LASTEXITCODE) {
        throw "CLI command failed: $args"
    }
}

if (Test-Path -LiteralPath $output) {
    throw "Use a fresh output directory: $output"
}

Push-Location $repo
try {
    $env:CGO_ENABLED = '0'
    & $Go test -count=1 ./internal/... ./cmd/...
    if ($LASTEXITCODE) { throw 'Go tests failed' }
    & $Go vet ./internal/... ./cmd/...
    if ($LASTEXITCODE) { throw 'Go vet failed' }
    & $Go build -trimpath -o $binary ./cmd/dezirobroso
    if ($LASTEXITCODE) { throw 'Go build failed' }

    $project = Join-Path $output 'project'
    Invoke-CLI init $project | Set-Content -Encoding utf8 "$output/01-init.json"
    foreach ($stage in 'layout','lineart','base','full') {
        Invoke-CLI render -mode $stage $project "$output/01-$stage.png"
    }
    Invoke-CLI plan $project | Set-Content -Encoding utf8NoBOM "$output/01-source-plan.json"
    $imported = Join-Path $output 'imported-project'
    Invoke-CLI init -plan "$output/01-source-plan.json" $imported | Out-Null
    Invoke-CLI render $imported "$output/01-imported.png"
    Invoke-CLI export -format ora -out "$output/01-final.ora" $project | Set-Content -Encoding utf8 "$output/01-ora.json"
    Invoke-CLI inspect $project | Set-Content -Encoding utf8 "$output/01-inspect.json"

    $originalHash = (Get-FileHash "$output/01-full.png").Hash
    $importedHash = (Get-FileHash "$output/01-imported.png").Hash
    if ($originalHash -ne $importedHash) { throw 'Plan replay drift' }
    [ordered]@{
        toolchain = (& $Go version)
        replay_sha256 = $originalHash.ToLowerInvariant()
    } | ConvertTo-Json | Set-Content -Encoding utf8 "$output/replay.json"
    "Workspace replay check passed: $output"
}
finally {
    Pop-Location
    $env:CGO_ENABLED = $previousCgo
}
