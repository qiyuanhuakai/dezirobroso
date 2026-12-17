# Build the native renderer with a project-local, pinned toolchain.
param([Parameter(Mandatory)][string]$Destination)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$repo = Split-Path -Parent $PSScriptRoot
$dest = [IO.Path]::GetFullPath($Destination)
$work = Join-Path $repo 'out/inochi-sdk'
$null = New-Item -ItemType Directory -Force -Path $work,$dest
$pin = 'e2235f6f29688d4013a0eec116a37ec8af8f1fb5'
$ldc = 'ldc2-1.43.0-windows-x64'
$expected = '60ae3d5e34287aa25433c7550520060a52f9f212e3d5ff6472a9067d8d17e47e'
$oldPath, $oldDub, $oldDC = $env:PATH, $env:DUB_HOME, $env:DC
Push-Location $work
try {
    if (!(Test-Path "$ldc.7z")) {
        Invoke-WebRequest "https://github.com/ldc-developers/ldc/releases/download/v1.43.0/$ldc.7z" -OutFile "$ldc.7z.partial"
        if ((Get-FileHash "$ldc.7z.partial").Hash -ne $expected) { throw 'Unexpected LDC archive' }
        Move-Item -LiteralPath "$ldc.7z.partial" -Destination "$ldc.7z"
    }
    if ((Get-FileHash "$ldc.7z").Hash -ne $expected) { throw 'LDC checksum mismatch' }
    if (!(Test-Path "$ldc/bin/ldc2.exe")) { tar -xf "$ldc.7z" }
    if (!(Test-Path stable)) { git clone --depth=1 --branch v0.8.7 https://github.com/Inochi2D/inochi2d.git stable }
    if ((git -C stable rev-parse HEAD) -ne $pin -or (git -C stable diff --name-only --ignore-cr-at-eol HEAD)) { throw 'Expected unmodified Inochi2D v0.8.7 sources' }
    $env:PATH = "$work/$ldc/bin;$oldPath"
    $env:DUB_HOME = "$work/dub-cache"
    $env:DC = 'ldc2'
    # Upstream uses gitver to emit inochi2d.ver before compilation.
    if (!(Test-Path "$env:DUB_HOME/packages/gitver/1.7.2")) { dub fetch gitver@1.7.2 }
    Set-Location "$repo/native/inochi"
    dub build --compiler=ldc2 --build=release
    Copy-Item -LiteralPath "$work/dezirobroso-inochi.exe" -Destination $dest
    $notice = Join-Path $dest 'licenses/inochi2d'
    $null = New-Item -ItemType Directory -Force -Path $notice
    Copy-Item -LiteralPath "$work/stable/LICENSE" -Destination "$notice/Inochi2D-v0.8.7.txt"
    Copy-Item -LiteralPath "$work/$ldc/LICENSE" -Destination "$notice/LDC.txt"
    Copy-Item -LiteralPath "$PSScriptRoot/apache-2.0.txt" -Destination $notice
    $versions = (Get-Content dub.selections.json -Raw | ConvertFrom-Json -AsHashtable).versions
    foreach ($name in $versions.Keys) {
        $version = $versions[$name]
        # path 依赖（例如 inochi2d）没有 DUB_HOME 包目录，许可已在上面单独复制
        if ($version -isnot [string]) { continue }
        $dir = "$env:DUB_HOME/packages/$name/$version/$name"
        $license = Get-ChildItem -LiteralPath $dir -File | Where-Object Name -Match '^LICENSE(\.md|\.txt)?$' | Select-Object -First 1
        if ($license) {
            Copy-Item -LiteralPath $license.FullName -Destination "$notice/$name-$version.txt"
        } elseif ($name -in @('i2d-opengl','bindbc-loader')) {
            Copy-Item -LiteralPath "$PSScriptRoot/boost-license.txt" -Destination "$notice/$name-$version.txt"
        } else { throw "License missing for $name" }
    }
} finally {
    $env:PATH, $env:DUB_HOME, $env:DC = $oldPath, $oldDub, $oldDC
    Pop-Location
}
