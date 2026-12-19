package inoverify

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
)

const (
	Launcher           = "Start Session.ps1"
	SessionSettings    = "session-settings.json"
	OBSProfile         = "Dezirobroso OBS Profile"
	SetupVersion       = 2
	OBSFPSSetupVersion = 3
	DefaultOBSFPS      = 60
)

// SetupFiles lists the reversible Windows setup files shipped beside an Inochi puppet.
var SetupFiles = []string{Launcher, SessionSettings, OBSProfile + "/basic.ini"}

// OBSFrameRates lists supported OBS profile frame rates.
var OBSFrameRates = []int{30, 60}

// TrackingOption describes a Session tracking receiver configuration preset.
type TrackingOption struct {
	Type        string
	PortKey     string
	AddressKey  string
	DefaultPort int
}

// TrackingOptions maps tracker identifiers to their Inochi Session settings schema.
var TrackingOptions = map[string]TrackingOption{
	"vmc":         {Type: "VMC Receiver", PortKey: "port", AddressKey: "address", DefaultPort: 39540},
	"openseeface": {Type: "OpenSeeFace", PortKey: "osf_bind_port", AddressKey: "osf_bind_ip", DefaultPort: 11573},
}

const launcherV1 = `param(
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
`

const launcherV2 = `param(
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
`

func launcherBytes(version int) ([]byte, bool) {
	switch version {
	case 1:
		return []byte(launcherV1), true
	case 2, 3:
		return []byte(launcherV2), true
	default:
		return nil, false
	}
}

// PortableSetupFiles builds the portable_setup manifest entry and exact file
// contents matching pilot/inochi_portable.py:portable_setup_files.
// Passing tracker="" mirrors Python tracker=None; port=nil / version=nil mirror None.
func PortableSetupFiles(sessionSize, obsSize [2]int, tracker string, port, version *int, fps int) (map[string]any, map[string][]byte, error) {
	if !slices.Contains(OBSFrameRates, fps) {
		return nil, nil, errors.New("Choose 30 or 60 FPS for the OBS profile")
	}
	ver := SetupVersion
	if fps != DefaultOBSFPS {
		ver = OBSFPSSetupVersion
	}
	if version != nil {
		ver = *version
	}
	launcherData, ok := launcherBytes(ver)
	if !ok {
		return nil, nil, errors.New("The portable setup has an unsupported version")
	}
	if ver < OBSFPSSetupVersion && fps != DefaultOBSFPS {
		return nil, nil, errors.New("This portable setup version requires 60 FPS")
	}
	for _, v := range []int{sessionSize[0], sessionSize[1], obsSize[0], obsSize[1]} {
		if v < 240 || v > 8192 {
			return nil, nil, errors.New("The portable setup has unsupported video dimensions")
		}
	}

	var sources []any
	var resolvedPort any = nil
	var resolvedTracker any = nil
	if tracker != "" {
		opt, exists := TrackingOptions[tracker]
		if !exists {
			return nil, nil, errors.New("Choose VMC or OpenSeeFace for the Session preset")
		}
		p := opt.DefaultPort
		if port != nil {
			p = *port
		}
		if p < 1024 || p > 65535 {
			return nil, nil, errors.New("The Session tracking port must be from 1024 to 65535")
		}
		resolvedTracker = tracker
		resolvedPort = p
		// Match Python dict insertion order (port key before address key) so
		// session-settings.json has byte-for-byte identical SHA-256.
		var opts any
		if tracker == "vmc" {
			opts = struct {
				Port    string `json:"port"`
				Address string `json:"address"`
			}{Port: fmt.Sprintf("%d", p), Address: "127.0.0.1"}
		} else {
			opts = struct {
				Port    string `json:"osf_bind_port"`
				Address string `json:"osf_bind_ip"`
			}{Port: fmt.Sprintf("%d", p), Address: "127.0.0.1"}
		}
		sources = []any{
			struct {
				Type    string `json:"type"`
				Options any    `json:"options"`
			}{
				Type:    opt.Type,
				Options: opts,
			},
		}
	} else if port != nil {
		return nil, nil, errors.New("Choose a tracker before setting its port")
	} else {
		sources = []any{}
	}

	// Build session-settings.json matching Python json.dumps(settings, indent=2) + "\n" key order.
	type windowJSON struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	type zoneJSON struct {
		Name    string `json:"name"`
		Sources []any  `json:"sources"`
	}
	type spaceJSON struct {
		Zones []zoneJSON `json:"zones"`
	}
	type settingsJSON struct {
		Window            windowJSON `json:"window"`
		Space             spaceJSON  `json:"space"`
		BGColor           [4]int     `json:"bgColor"`
		ShouldPostProcess bool       `json:"shouldPostProcess"`
	}
	settings := settingsJSON{
		Window:            windowJSON{Width: sessionSize[0], Height: sessionSize[1]},
		Space:             spaceJSON{Zones: []zoneJSON{{Name: "Live", Sources: sources}}},
		BGColor:           [4]int{0, 0, 0, 0},
		ShouldPostProcess: false,
	}
	settingsBytes, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	settingsBytes = append(settingsBytes, '\n')

	ow, oh := obsSize[0], obsSize[1]
	obsINI := fmt.Sprintf(`[General]
Name=Dezirobroso %dx%d %dfps

[Video]
BaseCX=%d
BaseCY=%d
OutputCX=%d
OutputCY=%d
FPSType=2
FPSNum=%d
FPSDen=1
ColorFormat=NV12
ColorSpace=709
ColorRange=Partial

[Output]
Mode=Simple

[SimpleOutput]
RecQuality=HQ
RecEncoder=x264_lowcpu
RecFormat2=mkv
`, ow, oh, fps, ow, oh, ow, oh, fps)

	profilePath := OBSProfile + "/basic.ini"
	files := map[string][]byte{
		Launcher:        launcherData,
		SessionSettings: settingsBytes,
		profilePath:     []byte(obsINI),
	}
	hashes := make(map[string]any, len(files))
	for name, data := range files {
		sum := sha256.Sum256(data)
		hashes[name] = hex.EncodeToString(sum[:])
	}
	entry := map[string]any{
		"version": ver,
		"tracker": resolvedTracker,
		"port":    resolvedPort,
		"sha256":  hashes,
	}
	if ver >= OBSFPSSetupVersion {
		entry["fps"] = fps
	}
	return entry, files, nil
}

// VerifyPortableSetup validates portable_setup manifest metadata and archive
// contents against PortableSetupFiles.
func VerifyPortableSetup(archive *zip.Reader, manifest map[string]any) (bool, error) {
	_, hasRecord := manifest["portable_setup"]
	counts := make(map[string]int, len(archive.File))
	for _, f := range archive.File {
		counts[f.Name]++
	}
	hasAnyFile := false
	for _, name := range SetupFiles {
		if counts[name] > 0 {
			hasAnyFile = true
			break
		}
	}
	if !hasRecord && !hasAnyFile {
		return false, nil
	}
	record, okRecord := manifest["portable_setup"].(map[string]any)
	scene, okScene := manifest["obs_scene"].(map[string]any)
	if !okRecord || !okScene {
		return false, errors.New("The Windows setup files need a portable setup manifest and an OBS scene")
	}
	ss, okSS := asIntPair(scene["session_size"])
	osz, okOS := asIntPair(scene["obs_size"])
	if !okSS || !okOS {
		return false, errors.New("The Windows setup has unsupported video dimensions")
	}

	var tracker string
	if v, exists := record["tracker"]; exists && v != nil {
		s, ok := v.(string)
		if !ok {
			return false, errors.New("Choose VMC or OpenSeeFace for the Session preset")
		}
		tracker = s
	}
	var portPtr *int
	if v, exists := record["port"]; exists && v != nil {
		p, ok := strictInt(v)
		if !ok {
			return false, errors.New("The Session tracking port must be from 1024 to 65535")
		}
		portPtr = &p
	}
	var verPtr *int
	if v, exists := record["version"]; exists {
		if v == nil {
			// Python passes version=None when missing/None.
		} else {
			ver, ok := strictInt(v)
			if !ok {
				return false, errors.New("The portable setup has an unsupported version")
			}
			verPtr = &ver
		}
	}
	fps := DefaultOBSFPS
	if v, exists := record["fps"]; exists {
		n, ok := strictInt(v)
		if !ok {
			return false, errors.New("Choose 30 or 60 FPS for the OBS profile")
		}
		fps = n
	}

	expected, files, err := PortableSetupFiles(ss, osz, tracker, portPtr, verPtr, fps)
	if err != nil {
		return false, err
	}
	if !jsonEqualNormalized(record, expected) {
		return false, errors.New("The Windows setup does not match the recorded Session and OBS settings")
	}
	for name, content := range files {
		if counts[name] != 1 {
			return false, fmt.Errorf("The Windows setup file %s does not match the portable setup manifest", name)
		}
		data, size, err := readZipEntry(archive, name)
		if err != nil || size != uint64(len(content)) || !bytes.Equal(data, content) {
			return false, fmt.Errorf("The Windows setup file %s does not match the portable setup manifest", name)
		}
	}
	return true, nil
}

func readZipEntry(archive *zip.Reader, name string) ([]byte, uint64, error) {
	for _, f := range archive.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return nil, 0, err
			}
			defer rc.Close()
			data, err := io.ReadAll(rc)
			if err != nil {
				return nil, 0, err
			}
			return data, f.UncompressedSize64, nil
		}
	}
	return nil, 0, fmt.Errorf("missing archive entry %s", name)
}

// jsonEqualNormalized compares two JSON-like trees while treating int/int64/json.Number
// integer representations as equal (and keeping bool distinct from int).
func jsonEqualNormalized(a, b any) bool {
	return reflect.DeepEqual(normalizeJSONValue(a), normalizeJSONValue(b))
}

func normalizeJSONValue(v any) any {
	switch x := v.(type) {
	case bool, string, nil:
		return x
	case int:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	case uint32:
		return float64(x)
	case uint64:
		return float64(x)
	case float32:
		return float64(x)
	case float64:
		return x
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
		return x.String()
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeJSONValue(item)
		}
		return out
	case []int:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = float64(item)
		}
		return out
	case []float64:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = item
		}
		return out
	case [2]int:
		return []any{float64(x[0]), float64(x[1])}
	case [2]float64:
		return []any{x[0], x[1]}
	case []map[string]any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = normalizeJSONValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeJSONValue(val)
		}
		return out
	case map[string]float64:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = val
		}
		return out
	case map[string]map[string]float64:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeJSONValue(val)
		}
		return out
	default:
		return x
	}
}
