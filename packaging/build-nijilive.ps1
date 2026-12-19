# Build the optional nijilive sidecar renderer with the same project-local, pinned LDC toolchain.
# Keeps out/inochi-sdk/stable (stock Inochi2D v0.8.7) 100% untouched.
param([Parameter(Mandatory)][string]$Destination)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$repo = Split-Path -Parent $PSScriptRoot
$dest = [IO.Path]::GetFullPath($Destination)
$inochiWork = Join-Path $repo 'out/inochi-sdk'
$work = Join-Path $repo 'out/nijilive-sdk'
$null = New-Item -ItemType Directory -Force -Path $inochiWork,$work,$dest
$pin = '0d9589a0e53343f158925adfbd5218d5014aaee0'
$ldc = 'ldc2-1.43.0-windows-x64'
$expected = '60ae3d5e34287aa25433c7550520060a52f9f212e3d5ff6472a9067d8d17e47e'
$oldPath, $oldDub, $oldDC = $env:PATH, $env:DUB_HOME, $env:DC
Push-Location $work
try {
    $ldcArchive = Join-Path $inochiWork "$ldc.7z"
    $ldcDir = Join-Path $inochiWork $ldc
    if (!(Test-Path -LiteralPath $ldcArchive)) {
        Invoke-WebRequest "https://github.com/ldc-developers/ldc/releases/download/v1.43.0/$ldc.7z" -OutFile "$ldcArchive.partial"
        if ((Get-FileHash -LiteralPath "$ldcArchive.partial").Hash -ne $expected) { throw 'Unexpected LDC archive' }
        Move-Item -LiteralPath "$ldcArchive.partial" -Destination $ldcArchive
    }
    if ((Get-FileHash -LiteralPath $ldcArchive).Hash -ne $expected) { throw 'LDC checksum mismatch' }
    if (!(Test-Path -LiteralPath "$ldcDir/bin/ldc2.exe")) {
        tar -xf $ldcArchive -C $inochiWork
    }
    if (!(Test-Path stable)) {
        git init stable
        git -C stable remote add origin https://github.com/nijigenerate/nijilive.git
        git -C stable fetch --depth=1 origin $pin
        git -C stable checkout --detach FETCH_HEAD
    }
    if ((git -C stable rev-parse HEAD) -ne $pin -or (git -C stable diff --name-only --ignore-cr-at-eol HEAD)) {
        throw "Expected unmodified nijilive sources at pinned ref $pin"
    }
    $env:PATH = "$ldcDir/bin;$oldPath"
    $env:DUB_HOME = "$work/dub-cache"
    $env:DC = 'ldc2'
    # Upstream uses gitver to emit nijilive.ver before compilation.
    if (!(Test-Path "$env:DUB_HOME/packages/gitver/1.7.2")) { dub fetch gitver@1.7.2 }
    Set-Location "$repo/native/nijilive"
    dub build --compiler=ldc2 --build=release
    Copy-Item -LiteralPath "$work/dezirobroso-nijilive.exe" -Destination $dest
    $notice = Join-Path $dest 'licenses/nijilive'
    $null = New-Item -ItemType Directory -Force -Path $notice
    Copy-Item -LiteralPath "$work/stable/LICENSE" -Destination "$notice/nijilive-BSD-2-Clause.txt"
    Copy-Item -LiteralPath "$ldcDir/LICENSE" -Destination "$notice/LDC.txt"
    Copy-Item -LiteralPath "$PSScriptRoot/apache-2.0.txt" -Destination $notice
    $versions = (Get-Content dub.selections.json -Raw | ConvertFrom-Json -AsHashtable).versions
    foreach ($name in $versions.Keys) {
        $version = $versions[$name]
        # Path dependencies (such as nijilive) do not live in DUB_HOME; copied above.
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
