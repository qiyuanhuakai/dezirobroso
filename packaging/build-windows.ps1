param(
    [Parameter(Mandatory)]
    [ValidatePattern('^\d+\.\d+\.\d+$')]
    [string]$Version,
    [string]$Go = 'go',
    [string]$Iscc,
    [string]$OutputDir,
    [switch]$IncludeNijilive = $true,
    [switch]$SkipNijilive
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$repo = Split-Path -Parent $PSScriptRoot
if (!$OutputDir) { $OutputDir = Join-Path $repo "out/releases/v$Version" }
$output = [IO.Path]::GetFullPath($OutputDir)
if (!$Iscc) {
    $compiler = Get-Command ISCC.exe -ErrorAction SilentlyContinue
    $Iscc = @(
        $compiler.Source
        "$env:LOCALAPPDATA/Programs/Inno Setup 6/ISCC.exe"
        "${env:ProgramFiles(x86)}/Inno Setup 6/ISCC.exe"
    ) | Where-Object { $_ -and (Test-Path -LiteralPath $_ -PathType Leaf) } | Select-Object -First 1
    if (!$Iscc) { throw 'Inno Setup compiler not found. Install Inno Setup 6 or specify -Iscc.' }
}

$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'

$payload = Join-Path $output ("payload-" + [Guid]::NewGuid().ToString('N'))
$sampleBuild = Join-Path $output ("samples-" + [Guid]::NewGuid().ToString('N'))
$notices = Join-Path $payload 'licenses'
$mcpDir = Join-Path $payload 'dezirobroso-mcp'
New-Item -ItemType Directory -Path $notices, $mcpDir, $sampleBuild -Force | Out-Null

Push-Location $repo
try {
    & $Go build -trimpath -ldflags "-s -w -X main.appVersion=$Version" -o (Join-Path $payload 'dezirobroso.exe') ./cmd/dezirobroso
    & $Go build -trimpath -ldflags '-s -w' -o (Join-Path $mcpDir 'dezirobroso-mcp.exe') ./cmd/dezirobroso-mcp
    & $Go build -trimpath -ldflags '-s -w' -o (Join-Path $payload 'dezirobroso-cloth.exe') ./pilot/development/cloth/live
    & $Go build -trimpath -ldflags '-s -w -H windowsgui' -o (Join-Path $payload 'dezirobroso-pet.exe') ./cmd/dezirobroso-pet
    & "$PSScriptRoot/build-inochi.ps1" -Destination $payload
    if ($IncludeNijilive -and !$SkipNijilive) {
        & "$PSScriptRoot/build-nijilive.ps1" -Destination $payload
    }
    $packageFormat = '{{with .Module}}{{if and .Dir (not .Main)}}{{.Path}}@{{.Version}}|{{.Dir}}{{end}}{{end}}'
    $modules = & $Go list -deps -f $packageFormat ./cmd/dezirobroso ./cmd/dezirobroso-mcp ./cmd/dezirobroso-pet ./pilot/development/cloth/live
    Push-Location desktop/mygo
    try {
        & $Go build -trimpath -tags mygo_noinspector -ldflags "-s -w -H windowsgui -X github.com/egoist/mygo.production=1 -X main.appVersion=$Version" -o (Join-Path $payload 'dezirobroso-workbench.exe') .
        Set-Content -LiteralPath (Join-Path $payload 'install-version.txt') -Value $Version -Encoding ascii
        $modules += & $Go list -deps -tags mygo_noinspector -f $packageFormat .
    } finally { Pop-Location }

    $goRoot = & $Go env GOROOT
    New-Item -ItemType Directory -Path (Join-Path $notices 'go') | Out-Null
    Copy-Item -LiteralPath @((Join-Path $goRoot 'LICENSE'), (Join-Path $goRoot 'PATENTS')) -Destination (Join-Path $notices 'go')
    & "$PSScriptRoot/copy-go-notices.ps1" -Modules $modules -Notices $notices
    Copy-Item -LiteralPath (Join-Path (Split-Path -Parent $Iscc) 'license.txt') -Destination (Join-Path $notices 'InnoSetup-LICENSE.txt')
    Copy-Item -LiteralPath @('packaging/cli.cmd', 'packaging/使用说明.txt', 'docs/inochi-studio.md', 'docs/desktop-pet.md', 'docs/painting-replay.md') -Destination $payload
    Copy-Item -LiteralPath 'skills' -Destination $payload -Recurse
    # Compile from the same layered examples shipped with this build.
    foreach ($name in 'shell-notes','tide-light') {
        $sample = Join-Path $payload "examples/$name"
        New-Item -ItemType Directory -Path $sample | Out-Null
        Copy-Item -LiteralPath "examples/$name/plan.json" -Destination $sample
        $project = Join-Path $sampleBuild "$name-project"
        $cli = Join-Path $payload 'dezirobroso.exe'
        & $cli init -plan "$sample/plan.json" $project | Out-Null
        & $cli export -format dzpet -scale 2 -out "$sample/$name.dzpet" $project | Out-Null
        & $cli export -format inp -allow-controller-loss -scale 2 -out "$sample/$name.inp" $project | Out-Null
        & "$payload/dezirobroso-pet.exe" -demo "$sample/demo.json" "$sample/$name.dzpet" | Out-Null
        & $cli inochi-render -width 432 -height 480 -zoom .94 -timeline "$sample/demo.json" -strip 30 -out "$sample/strip.png" "$sample/$name.dzpet" | Out-Null
    }
    Copy-Item -LiteralPath 'examples/shell-notes/poses.json','examples/shell-notes/shell-notes.svg' -Destination "$payload/examples/shell-notes"
    & $Iscc "/DAppVersion=$Version" "/DPayload=$payload" "/O$output" (Join-Path $PSScriptRoot 'windows.iss')
    $installer = Join-Path $output "dezirobroso-$Version-windows-x64-setup.exe"
    $hash = (Get-FileHash -LiteralPath $installer -Algorithm SHA256).Hash.ToLowerInvariant()
    "$hash  $(Split-Path -Leaf $installer)" | Set-Content -LiteralPath (Join-Path $output 'SHA256SUMS.txt') -Encoding ascii
    [pscustomobject]@{ Installer = $installer; SHA256 = $hash; Payload = $payload; SampleBuild = $sampleBuild }
} finally { Pop-Location }
