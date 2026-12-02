param(
    [int] $InputPort = 39550,
    [int] $SessionPort = 39549,
    [switch] $NoContact
)

$ErrorActionPreference = 'Stop'
$driver = Join-Path $PSScriptRoot 'dezirobroso-cloth.exe'
$contact = (-not $NoContact).ToString().ToLowerInvariant()
$config = Join-Path $PSScriptRoot 'cloth.json'
$clothArgs = if (Test-Path -LiteralPath $config -PathType Leaf) { @('-config', $config) } else { @() }
& $driver run -input-port $InputPort -session-port $SessionPort "-contact=$contact" @clothArgs
if ($LASTEXITCODE -ne 0) {
    throw "The cloth driver exited with code $LASTEXITCODE."
}
