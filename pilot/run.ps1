param(
    [string]$OutputDir = 'out/p0b',
    [string]$Go = 'go'
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$repo = Split-Path -Parent $PSScriptRoot
$output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDir)
$binary = Join-Path $output 'dezirobroso.exe'
$previousCgo = $env:CGO_ENABLED

function Invoke-Pilot {
    & $binary @args
    if ($LASTEXITCODE) {
        throw "Pilot command failed: $args"
    }
}

if (Test-Path -LiteralPath $output) {
    throw "Use a fresh output directory: $output"
}

Push-Location $repo
try {
    $env:CGO_ENABLED = '0'
    & $Go test -count=1 ./...
    if ($LASTEXITCODE) { throw 'Go tests failed' }
    & $Go vet ./...
    if ($LASTEXITCODE) { throw 'Go vet failed' }
    & $Go build -trimpath -o $binary ./cmd/dezirobroso
    if ($LASTEXITCODE) { throw 'Go build failed' }

    Invoke-Pilot new "$output/01-project.json"
    foreach ($stage in 'layout','lineart','base','full') {
        Invoke-Pilot render -mode $stage "$output/01-project.json" "$output/01-$stage.png"
    }
    Invoke-Pilot plan "$output/01-project.json" |
        Set-Content -Encoding utf8NoBOM "$output/01-source-plan.json"
    Invoke-Pilot new -plan "$output/01-source-plan.json" "$output/01-imported-project.json"
    Invoke-Pilot render "$output/01-imported-project.json" "$output/01-imported.png"

    Invoke-Pilot fringe -length 28 "$output/01-project.json" "$output/02-project.json"
    Invoke-Pilot render "$output/02-project.json" "$output/02-short-fringe.png"
    Invoke-Pilot render -rev r001 "$output/02-project.json" "$output/02-replayed-original.png"
    Invoke-Pilot render -layer fringe "$output/02-project.json" "$output/02-fringe-layer.png"
    Invoke-Pilot diff -from r001 "$output/02-project.json" "$output/02-fringe-diff.png" |
        Set-Content -Encoding utf8 "$output/02-fringe-diff.json"

    Invoke-Pilot iris -eye right -color '#a15f44' "$output/02-project.json" "$output/03-project.json"
    Invoke-Pilot diff -from r002 "$output/03-project.json" "$output/03-iris-diff.png" |
        Set-Content -Encoding utf8 "$output/03-iris-diff.json"

    Invoke-Pilot pin "$output/03-project.json" "$output/04-project.json"
    Invoke-Pilot render "$output/04-project.json" "$output/04-final.png"
    Invoke-Pilot ora "$output/04-project.json" "$output/04-final.ora"
    Invoke-Pilot diff -from r003 "$output/04-project.json" "$output/04-pin-diff.png" |
        Set-Content -Encoding utf8 "$output/04-pin-diff.json"
    Invoke-Pilot inspect "$output/04-project.json" |
        Set-Content -Encoding utf8 "$output/04-inspect.json"

    Invoke-Pilot retouch -operation fringe-tip-shadow -path-file pilot/retouch-fringe.path "$output/01-project.json" "$output/05-retouch-project.json"
    Invoke-Pilot render "$output/05-retouch-project.json" "$output/05-retouch.png"
    Invoke-Pilot diff -from r001 "$output/05-retouch-project.json" "$output/05-retouch-diff.png" |
        Set-Content -Encoding utf8 "$output/05-retouch-diff.json"
    $conflict = & $binary fringe -length 28 "$output/05-retouch-project.json" "$output/05-rejected.json" 2>&1
    if (!$LASTEXITCODE -or (Test-Path "$output/05-rejected.json") -or "$conflict" -notmatch 'E_OVERRIDE_CONFLICT') {
        throw 'Expected an override conflict without a new project'
    }
    "$conflict" | Set-Content -Encoding utf8 "$output/05-conflict.txt"

    $originalHash = (Get-FileHash "$output/01-full.png").Hash
    $replayedHash = (Get-FileHash "$output/02-replayed-original.png").Hash
    if ($originalHash -ne $replayedHash) { throw 'Historical replay drift' }
    if ($originalHash -ne (Get-FileHash "$output/01-imported.png").Hash) { throw 'Plan replay drift' }
    [ordered]@{
        toolchain = (& $Go version)
        replay_sha256 = $replayedHash.ToLowerInvariant()
    } | ConvertTo-Json | Set-Content -Encoding utf8 "$output/replay.json"
    "P0b outputs: $output"
}
finally {
    Pop-Location
    $env:CGO_ENABLED = $previousCgo
}
