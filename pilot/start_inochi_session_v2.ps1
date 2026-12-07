param(
    [string] $SessionExe,
    [switch] $Hidden
)

$ErrorActionPreference = 'Stop'
$model = (Get-Item -LiteralPath (Join-Path $PSScriptRoot 'model.inp')).FullName
$template = Get-Content -LiteralPath (Join-Path $PSScriptRoot 'session-settings.json') -Raw -Encoding UTF8 | ConvertFrom-Json

if (-not $SessionExe) {
    $command = Get-Command 'inochi-session.exe' -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($command) {
        $SessionExe = $command.Source
    } else {
        Add-Type -AssemblyName System.Windows.Forms
        $dialog = [System.Windows.Forms.OpenFileDialog]::new()
        try {
            $dialog.Title = 'Select inochi-session.exe'
            $dialog.Filter = 'Inochi Session (inochi-session.exe)|inochi-session.exe'
            if ($dialog.ShowDialog() -ne [System.Windows.Forms.DialogResult]::OK) { return }
            $SessionExe = $dialog.FileName
        } finally {
            $dialog.Dispose()
        }
    }
}
$exe = Get-Item -LiteralPath $SessionExe
if ($exe.PSIsContainer -or $exe.Name -ne 'inochi-session.exe') { throw 'Select inochi-session.exe.' }

function Get-SettingsObject($Parent, [string] $Name) {
    if ($null -eq $Parent.$Name) {
        $Parent | Add-Member -NotePropertyName $Name -NotePropertyValue ([PSCustomObject]@{}) -Force
    }
    if ($Parent.$Name -isnot [PSCustomObject]) { throw "Session setting $Name must be a JSON object." }
    return $Parent.$Name
}

function Test-SameSetting($Left, $Right) {
    return ($null -ne $Left -and $Left.GetType() -eq $Right.GetType() -and $Left -ceq $Right)
}

function Sync-TrackerSettings($Settings, $Preset) {
    $space = Get-SettingsObject $Settings 'space'
    $zones = @($space.zones | Where-Object { $null -ne $_ })
    $live = @($zones | Where-Object { $_.name -ceq 'Live' })
    if ($live.Count -gt 1) { throw 'Multiple Live tracking zones exist in Session State/settings.json.' }
    if ($live.Count -eq 0) {
        $zone = [PSCustomObject]@{name = 'Live'; sources = @($Preset)}
        $space | Add-Member -NotePropertyName zones -NotePropertyValue @($zones + $zone) -Force
        return $true
    }
    $zone = $live[0]
    $sources = @($zone.sources | Where-Object { $null -ne $_ })
    $sameType = @($sources | Where-Object { $_.type -ceq $Preset.type })
    if ($sameType.Count -eq 0) {
        $zone | Add-Member -NotePropertyName sources -NotePropertyValue @($sources + $Preset) -Force
        return $true
    }
    $fields = @($Preset.options.PSObject.Properties)
    if ($sameType.Count -gt 1) {
        $matchingReceivers = @($sameType | Where-Object {
            $source = $_
            @($fields | Where-Object { -not (Test-SameSetting $source.options.($_.Name) $_.Value) }).Count -eq 0
        })
        if ($matchingReceivers.Count -eq 1) { return $false }
        throw "Multiple $($Preset.type) entries in Live. Keep one receiver or set one to the packaged endpoint."
    }
    $options = Get-SettingsObject $sameType[0] 'options'
    $changed = $false
    foreach ($field in $fields) {
        if (-not (Test-SameSetting $options.($field.Name) $field.Value)) {
            $options | Add-Member -NotePropertyName $field.Name -NotePropertyValue $field.Value -Force
            $changed = $true
        }
    }
    return $changed
}

$stateDirectory = Join-Path $PSScriptRoot 'Session State'
New-Item -ItemType Directory -Path $stateDirectory -Force | Out-Null
$settings = Join-Path $stateDirectory 'settings.json'
$exists = Test-Path -LiteralPath $settings
$current = if ($exists) { Get-Content -LiteralPath $settings -Raw -Encoding UTF8 | ConvertFrom-Json } else { $template }
if ($current -isnot [PSCustomObject]) { throw 'Session State/settings.json must contain a JSON object.' }
$window = Get-SettingsObject $current 'window'
$changed = -not $exists
foreach ($field in @('width', 'height')) {
    if (-not (Test-SameSetting $window.$field $template.window.$field)) {
        $window | Add-Member -NotePropertyName $field -NotePropertyValue $template.window.$field -Force
        $changed = $true
    }
}
$preset = $template.space.zones[0].sources | Select-Object -First 1
if ($null -ne $preset -and (Sync-TrackerSettings $current $preset)) { $changed = $true }
if ($changed) {
    $temporary = Join-Path $stateDirectory ([guid]::NewGuid().ToString() + '.tmp')
    $backup = $temporary + '.bak'
    try {
        $json = ConvertTo-Json -InputObject $current -Depth 64
        [IO.File]::WriteAllText($temporary, $json, [Text.UTF8Encoding]::new($false))
        if ($exists) {
            [IO.File]::Replace($temporary, $settings, $backup)
            Remove-Item -LiteralPath $backup -ErrorAction SilentlyContinue
        } else {
            [IO.File]::Move($temporary, $settings)
        }
    } finally {
        if (Test-Path -LiteralPath $temporary) { Remove-Item -LiteralPath $temporary }
    }
}

$oldConfig = $env:IN_CONFIG_PATH
try {
    $env:IN_CONFIG_PATH = $stateDirectory
    $launch = @{
        FilePath = $exe.FullName
        WorkingDirectory = $exe.DirectoryName
        ArgumentList = ('"' + $model + '"')
        PassThru = $true
    }
    if ($Hidden) { $launch.WindowStyle = 'Hidden' }
    Start-Process @launch
} finally {
    $env:IN_CONFIG_PATH = $oldConfig
}
