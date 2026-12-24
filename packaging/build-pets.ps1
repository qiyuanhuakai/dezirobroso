#requires -Version 7.3
# Build both editable examples, self-test the player and compare the two takes.
param(
    [Parameter(Mandatory)][string]$Destination,
    [string]$Iscc = "$env:LOCALAPPDATA/Programs/Inno Setup 6/ISCC.exe",
    [string]$RuntimeDir
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$d = [IO.Path]::GetFullPath($Destination)
if (Test-Path -LiteralPath $d) { throw 'Choose a new output directory' }
if ($RuntimeDir) { $RuntimeDir = (Resolve-Path -LiteralPath $RuntimeDir).Path }
$u = "$d/Dezirobroso-Pets"
$originalRuntime = $env:DEZIROBROSO_INOCHI_RUNTIME
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    $null = New-Item -ItemType Directory "$u/licenses/go" -Force
    go build -trimpath -o "$d/dezirobroso.exe" ./cmd/dezirobroso
    go build -trimpath -ldflags '-s -w -H windowsgui' -o "$u/dezirobroso-pet.exe" ./cmd/dezirobroso-pet
    $goRoot = go env GOROOT
    Copy-Item "$goRoot/LICENSE","$goRoot/PATENTS" "$u/licenses/go"
    if ($RuntimeDir) {
        Copy-Item "$RuntimeDir/dezirobroso-inochi.exe" $u
        Copy-Item "$RuntimeDir/licenses/inochi2d" "$u/licenses" -Recurse
    } else {
        & "$PSScriptRoot/build-inochi.ps1" -Destination $u
    }
    $env:DEZIROBROSO_INOCHI_RUNTIME = "$u/dezirobroso-inochi.exe"
    $cli = "$d/dezirobroso.exe"
    $player = "$u/dezirobroso-pet.exe"
    foreach ($name in 'shell-notes','tide-light') {
        $r = "$u/$name"
        $null = New-Item -ItemType Directory $r
        Copy-Item "examples/$name/plan.json" $r
        & $cli init -plan "$r/plan.json" "$r/project" > "$r/init.json"
        # A pet with a side view ships one package: the turnaround model also
        # contains the front view, so the front-only export is not built.
        if ($name -eq 'shell-notes' -and (Test-Path "examples/$name/side/plan.json")) {
            & pwsh -NoProfile -File "$PSScriptRoot/build-turnaround-pet.ps1" `
                -FrontPlan "examples/$name/plan.json" -SidePlan "examples/$name/side/plan.json" `
                -Out "$r/$name.dzpet" -Receipt "$r/package.json" -Cli $cli
            if ($LASTEXITCODE) { throw "Turnaround pet failed for $name" }
        } else {
            & $cli export -format dzpet -scale 2 -out "$r/$name.dzpet" "$r/project" > "$r/package.json"
        }
        & $cli export -format inp -allow-controller-loss -scale 2 -out "$r/$name.inp" "$r/project" > "$r/exchange.json"
        & $cli rig-audit "$r/$name.inp" > "$r/audit.json"
        $audit = Get-Content "$r/audit.json" -Raw | ConvertFrom-Json
        if ($audit.at_risk_intervals -or $audit.unsupported_bindings) { throw "Mesh review needed for $name" }
        & $player -selftest "$r/$name.dzpet" | Out-Host
        if ($LASTEXITCODE) { throw "Window check failed for $name" }
        & $player -demo "$r/demo.json" "$r/$name.dzpet" | Out-Host
        if ($LASTEXITCODE) { throw "Demo failed for $name" }
        & $cli inochi-render -width 432 -height 480 -zoom .94 -pet-demo "$d/$name-cli.json" -out "$d/$name-frames" "$r/$name.dzpet" > "$r/render.json"
        if ((Get-FileHash "$r/demo.json").Hash -ne (Get-FileHash "$d/$name-cli.json").Hash) { throw "Timeline mismatch for $name" }
        & $cli rig-audit -timeline "$r/demo.json" "$r/$name.dzpet" > "$r/combined.json"
        $combined = Get-Content "$r/combined.json" -Raw | ConvertFrom-Json
        if ($combined.at_risk_samples -or $combined.frames -ne 180 -or !$combined.triangle_samples) { throw "Combined pose review needed for $name" }
        & $cli rig-audit -sdk -timeline "$r/demo.json" "$r/$name.dzpet" > "$r/sdk-geometry.json"
        $sdk = Get-Content "$r/sdk-geometry.json" -Raw | ConvertFrom-Json
        $expected = (Get-Content "$r/package.json" -Raw | ConvertFrom-Json).inochi.parts.Count
        if ($sdk.frames -ne 180 -or $sdk.at_risk_samples -or $sdk.degenerate_rest_triangles -or
            !$sdk.triangle_samples -or $sdk.drawable_parts -ne $expected -or
            $sdk.timeline_sha256 -ne $combined.timeline_sha256 -or
            $sdk.desktop_controls_sha256 -ne $combined.desktop_controls_sha256 -or
            $sdk.model_sha256 -ne $combined.model_sha256) { throw "SDK geometry review needed for $name" }
        $receipt = & $cli capture-check "$r/$name.dzpet" "$d/$name-frames/capture.json" "$r/demo.json" | ConvertFrom-Json
        if (!$receipt.consistent -or !$receipt.desktop_controls_checked -or !$receipt.timeline_checked) { throw "Capture verification failed for $name" }
        Copy-Item "$d/$name-frames/capture.json" $r
        & $cli inochi-render -width 324 -height 360 -zoom .94 -pet-idle "$r/idle.json" -out "$d/$name-idle" "$r/$name.dzpet" > "$r/idle-render.json"
        & $cli rig-audit -sdk -timeline "$r/idle.json" "$r/$name.dzpet" > "$r/idle-geometry.json"
        $idle = Get-Content "$r/idle-geometry.json" -Raw | ConvertFrom-Json
        $receipt = & $cli capture-check "$r/$name.dzpet" "$d/$name-idle/capture.json" "$r/idle.json" | ConvertFrom-Json
        if (!$receipt.consistent -or $idle.frames -ne 480 -or $idle.at_risk_samples -or $idle.degenerate_rest_triangles -or
            $idle.drawable_parts -ne $sdk.drawable_parts -or !$idle.triangle_samples) { throw "Idle review needed for $name" }
        Copy-Item "$d/$name-idle/capture.json" "$r/idle-capture.json"
        ffmpeg -v error -framerate 30 -i "$d/$name-idle/%06d.png" -loop 0 -c:v libwebp_anim -quality 90 "$r/idle.webp"
        ffmpeg -v error -framerate 30 -i "$d/$name-frames/%06d.png" -loop 0 -c:v libwebp_anim -quality 90 "$r/preview.webp"
        ffmpeg -v error -framerate 30 -i "$d/$name-frames/%06d.png" -vf 'select=eq(n\,0)+eq(n\,23)+eq(n\,28)+eq(n\,39)+eq(n\,50)+eq(n\,65)+eq(n\,87)+eq(n\,128)+eq(n\,170),scale=288:320,tile=3x3' -frames:v 1 "$r/poses.png"
        $launcher = if ($name -eq 'shell-notes') { 'Shell' } else { 'Tide' }
        @('@echo off',('start "" "%~dp0dezirobroso-pet.exe" "%~dp0{0}\{0}.dzpet"' -f $name)) |
            Set-Content -Encoding ascii "$u/Start-$launcher.cmd"
    }
    $savedExamples = $env:DEZIROBROSO_PICK_EXAMPLES
    $savedOutput = $env:DEZIROBROSO_PICK_OUTPUT
    $savedSequence = $env:DEZIROBROSO_PICK_SEQUENCE
    try {
        $env:DEZIROBROSO_PICK_EXAMPLES = $u
        $env:DEZIROBROSO_PICK_OUTPUT = "$d/reactions"
        $env:DEZIROBROSO_PICK_SEQUENCE = "1"
        $null = New-Item -ItemType Directory "$d/reactions"
        go test -count=1 -v -run '^(TestExamplePicking|TestCarriedExamples|TestMaskStack)$' ./internal/petpack
        ffmpeg -v error -i "$d/reactions/hat-12.png" -i "$d/reactions/shell-18.png" -i "$d/reactions/grab-45.png" -i "$d/reactions/star-18.png" -filter_complex "hstack=inputs=4,scale=1152:320" -frames:v 1 "$u/reactions.png"
        ffmpeg -v error -framerate 30 -i "$d/reactions/hat-%02d.png" -framerate 30 -i "$d/reactions/shell-%02d.png" -framerate 30 -i "$d/reactions/grab-%02d.png" -framerate 30 -i "$d/reactions/star-%02d.png" -filter_complex "hstack=inputs=4,scale=1296:360,tpad=stop_mode=clone:stop_duration=0.35" -loop 0 -c:v libwebp_anim -quality 93 "$u/reactions.webp"
        Copy-Item "$d/reactions/hat.json","$d/reactions/shell.json","$d/reactions/bow.json","$d/reactions/step.json","$d/reactions/charm.json","$d/reactions/cheek.json","$d/reactions/kick.json","$d/reactions/hop.json","$d/reactions/point.json","$d/reactions/grab.json","$d/reactions/drop.json","$d/reactions/rub.json","$d/reactions/wake.json","$d/reactions/walk.json","$d/reactions/blink.json" "$u/shell-notes"
        Copy-Item "$d/reactions/star.json","$d/reactions/tide-grab.json","$d/reactions/tide-drop.json","$d/reactions/tide-walk.json" "$u/tide-light"
    } finally {
        $env:DEZIROBROSO_PICK_SEQUENCE = $savedSequence
        $env:DEZIROBROSO_PICK_EXAMPLES = $savedExamples
        $env:DEZIROBROSO_PICK_OUTPUT = $savedOutput
    }
    Copy-Item examples/shell-notes/poses.json,examples/shell-notes/shell-notes.svg "$u/shell-notes"
    & $cli inochi-render -width 432 -height 480 -zoom .94 -timeline "$u/shell-notes/poses.json" -out "$u/shell-notes/review" "$u/shell-notes/shell-notes.dzpet" > "$d/review.json"
    ffmpeg -v error -framerate 30 -i "$u/shell-notes/review/%06d.png" -vf 'scale=243:270,tile=4x2' -frames:v 1 "$u/shell-notes/combinations.png"
    Copy-Item "$PSScriptRoot/pets-portable.txt" "$u/使用说明.txt"
    # The portable archive contains the authoring tools. The installer
    # selects just the standalone host, renderer, notices and playable pets.
    Copy-Item $cli,"docs/desktop-pet.md" $u
    $fmt = '{{with .Module}}{{if and .Dir (not .Main)}}{{.Path}}@{{.Version}}|{{.Dir}}{{end}}{{end}}'
    $modules = @(go list -deps -f $fmt ./cmd/dezirobroso ./cmd/dezirobroso-pet)
    Push-Location desktop/mygo
    try {
        go build -trimpath -tags mygo_noinspector -ldflags '-s -w -H windowsgui -X github.com/egoist/mygo.production=1' -o "$u/dezirobroso-workbench.exe" .
        $modules += go list -deps -tags mygo_noinspector -f $fmt .
    } finally { Pop-Location }
    & "$PSScriptRoot/copy-go-notices.ps1" -Modules $modules -Notices "$u/licenses"
    Copy-Item -LiteralPath (Join-Path (Split-Path -Parent $Iscc) 'license.txt') -Destination "$u/licenses/InnoSetup-LICENSE.txt"
    Compress-Archive -Path $u -DestinationPath "$d/Dezirobroso-Pets-Windows-x64.zip"
    & $Iscc /Qp "/DPetRoot=$u" "/O$d" "$PSScriptRoot/pets.iss"
} finally {
    $env:DEZIROBROSO_INOCHI_RUNTIME = $originalRuntime
    Pop-Location
}
