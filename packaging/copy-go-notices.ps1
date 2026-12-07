# Copy the license files for the Go module versions resolved for this build.
param(
    [Parameter(Mandatory)][string[]]$Modules,
    [Parameter(Mandatory)][string]$Notices
)
$ErrorActionPreference = 'Stop'
$modules | Where-Object { $_ -and $_ -notmatch '^dezirobroso@' } | Sort-Object -Unique | ForEach-Object {
    $module, $path = $_ -split '\|', 2
    $destination = Join-Path $notices $module
    $licenseFiles = @(Get-ChildItem -LiteralPath $path -File | Where-Object Name -Match '^(LICENSE|LICENCE|COPYING|NOTICE|PATENTS)([.-]|$)')
    if (!$licenseFiles) { throw "License file not found for $module" }
    New-Item -ItemType Directory -Path $destination -Force | Out-Null
    $licenseFiles | Copy-Item -Destination $destination
    if ($module.StartsWith('github.com/egoist/mygo@')) {
        Copy-Item -LiteralPath (Join-Path $path 'internal/shader/LICENSE') -Destination (Join-Path $destination 'shader-LICENSE.txt')
    }
}
Copy-Item -LiteralPath 'internal/pilot/rastervector/LICENSE' -Destination (Join-Path $notices 'rastervector-LICENSE.txt')
Copy-Item -LiteralPath 'internal/pilot/rastervector/PATENTS' -Destination (Join-Path $notices 'rastervector-PATENTS.txt')
Copy-Item -LiteralPath 'internal/pilot/ASEPRITE_BLEND_LICENSE.txt' -Destination $notices
