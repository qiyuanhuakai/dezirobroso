param(
    [Parameter(Mandatory)]
    [ValidatePattern('^\d+\.\d+\.\d+$')]
    [string]$Version,
    [string]$Go = 'go',
    [string]$Python = 'python',
    [string]$InochiToolkitArchive,
    [string]$Iscc,
    [string]$OutputDir
)

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$repo = Split-Path -Parent $PSScriptRoot
if (!$OutputDir) { $OutputDir = Join-Path $repo "out/releases/v$Version" }
$output = [IO.Path]::GetFullPath($OutputDir)
$toolkitCommit = '8ec46992ca7fc57d3f692c09d0caaa0e1b74fc14'
$toolkitHash = 'c9b9c8d5e0c14d3eb4277a20548878495e37a50e9dd924c00991b022b03faf11'
if ($InochiToolkitArchive) {
    $toolkit = (Resolve-Path -LiteralPath $InochiToolkitArchive).Path
    if ((Get-FileHash -LiteralPath $toolkit -Algorithm SHA256).Hash -ne $toolkitHash) {
        throw "Expected the pinned Inochi2D toolkit archive at $toolkit"
    }
} else {
    $toolkit = "inochi2d-toolkit @ https://codeload.github.com/yanjingzhaisun/inochi2d-toolkit/tar.gz/$toolkitCommit#sha256=$toolkitHash"
}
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
$mcpBuild = Join-Path $output ("mcp-build-" + [Guid]::NewGuid().ToString('N'))
$notices = Join-Path $payload 'licenses'
New-Item -ItemType Directory -Path $notices -Force | Out-Null

Push-Location $repo
try {
    & $Go build -trimpath -ldflags "-s -w -X main.appVersion=$Version" -o (Join-Path $payload 'dezirobroso.exe') ./cmd/dezirobroso
    & $Go build -trimpath -ldflags '-s -w' -o (Join-Path $payload 'dezirobroso-cloth.exe') ./pilot/development/cloth/live
    & $Go build -trimpath -ldflags '-s -w -H windowsgui' -o (Join-Path $payload 'dezirobroso-pet.exe') ./cmd/dezirobroso-pet
    & "$PSScriptRoot/build-inochi.ps1" -Destination $payload
    $packageFormat = '{{with .Module}}{{if and .Dir (not .Main)}}{{.Path}}@{{.Version}}|{{.Dir}}{{end}}{{end}}'
    $modules = & $Go list -deps -f $packageFormat ./cmd/dezirobroso ./pilot/development/cloth/live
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
        $project = Join-Path $mcpBuild "$name-project"
        $cli = Join-Path $payload 'dezirobroso.exe'
        & $cli init -plan "$sample/plan.json" $project | Out-Null
        & $cli export -format dzpet -scale 2 -out "$sample/$name.dzpet" $project | Out-Null
        & $cli export -format inp -allow-controller-loss -scale 2 -out "$sample/$name.inp" $project | Out-Null
        & "$payload/dezirobroso-pet.exe" -demo "$sample/demo.json" "$sample/$name.dzpet" | Out-Null
        & $cli inochi-render -width 432 -height 480 -zoom .94 -timeline "$sample/demo.json" -strip 30 -out "$sample/strip.png" "$sample/$name.dzpet" | Out-Null
    }
    Copy-Item -LiteralPath 'examples/shell-notes/poses.json','examples/shell-notes/shell-notes.svg' -Destination "$payload/examples/shell-notes"
    & $Python -c 'import sys, sysconfig; sys.exit(sys.platform != "win32" or sysconfig.get_platform() != "win-amd64" or sys.version_info[:2] != (3, 11))'
    & $Python -m venv (Join-Path $mcpBuild 'venv')
    $mcpPython = Join-Path $mcpBuild 'venv/Scripts/python.exe'
    & $mcpPython -m pip --disable-pip-version-check install -r packaging/requirements-mcp-build.txt $toolkit
    $freezeArgs = @(
        '--noconfirm', '--noupx', '--name', 'dezirobroso-mcp',
        '--distpath', $payload, '--workpath', (Join-Path $mcpBuild 'work'), '--specpath', $mcpBuild,
        '--add-data', "$repo/pilot/start_inochi_session.ps1;.", '--add-data', "$repo/pilot/start_inochi_session_v2.ps1;.",
        '--copy-metadata', 'mcp', '--collect-submodules', 'skimage.measure',
        '--collect-submodules', 'skimage.feature', '--collect-submodules', 'skimage.color',
        '--collect-submodules', 'skimage.registration',
        '--collect-submodules', 'inochi2d_toolkit', 'pilot/agent_workbench.py'
    )
    & $mcpPython -m PyInstaller @freezeArgs
    & $mcpPython packaging/collect-mcp-licenses.py (Join-Path $notices 'mcp')
    & $Iscc "/DAppVersion=$Version" "/DPayload=$payload" "/O$output" (Join-Path $PSScriptRoot 'windows.iss')
    $installer = Join-Path $output "dezirobroso-$Version-windows-x64-setup.exe"
    $hash = (Get-FileHash -LiteralPath $installer -Algorithm SHA256).Hash.ToLowerInvariant()
    "$hash  $(Split-Path -Leaf $installer)" | Set-Content -LiteralPath (Join-Path $output 'SHA256SUMS.txt') -Encoding ascii
    [pscustomobject]@{ Installer = $installer; SHA256 = $hash; Payload = $payload; MCPBuild = $mcpBuild }
} finally { Pop-Location }
