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

$stateDirectory = Join-Path $PSScriptRoot 'Session State'
New-Item -ItemType Directory -Path $stateDirectory -Force | Out-Null
$settings = Join-Path $stateDirectory 'settings.json'
$current = if (Test-Path -LiteralPath $settings) {
    Get-Content -LiteralPath $settings -Raw -Encoding UTF8 | ConvertFrom-Json
} else {
    $template
}
if ($current -isnot [PSCustomObject]) { throw 'Session State/settings.json must contain a JSON object.' }
if (-not (Test-Path -LiteralPath $settings) -or $current.window.width -ne $template.window.width -or
    $current.window.height -ne $template.window.height) {
    $current | Add-Member -NotePropertyName window -NotePropertyValue $template.window -Force
    $temporary = Join-Path $stateDirectory ([guid]::NewGuid().ToString() + '.tmp')
    $backup = $temporary + '.bak'
    try {
        $json = ConvertTo-Json -InputObject $current -Depth 64
        [IO.File]::WriteAllText($temporary, $json, [Text.UTF8Encoding]::new($false))
        if (Test-Path -LiteralPath $settings) {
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
