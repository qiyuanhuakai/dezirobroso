package inoverify

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	ClothConfig     = "cloth.json"
	ClothDriver     = "dezirobroso-cloth.exe"
	ClothLauncher   = "Start Cloth.ps1"
	SessionBindings = "com.inochi2d.inochi-session.bindings"
)

// ClothFileLimits caps sizes for each packaged live cloth runtime file.
var ClothFileLimits = map[string]int64{
	ClothConfig:   64 << 10,
	ClothDriver:   32 << 20,
	ClothLauncher: 4 << 10,
}

// ClothPorts validates and defaults (inputPort, sessionPort).
func ClothPorts(inputPort, sessionPort *int) (int, int, error) {
	inPort := 39550
	if inputPort != nil {
		inPort = *inputPort
	}
	sessPort := 39549
	if sessionPort != nil {
		sessPort = *sessionPort
	}
	if inPort < 1024 || inPort > 65535 || sessPort < 1024 || sessPort > 65535 || inPort == sessPort {
		return 0, 0, errors.New("Choose distinct cloth input and Session ports from 1024 to 65535")
	}
	return inPort, sessPort, nil
}

// ClothLauncherScript generates Start Cloth.ps1 for the given ports.
func ClothLauncherScript(inputPort, sessionPort int) []byte {
	return []byte(fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$driver = Join-Path $PSScriptRoot '%s'
$config = Join-Path $PSScriptRoot '%s'
& $driver run -config $config -input-port %d -session-port %d
if ($LASTEXITCODE -ne 0) {
    throw "The cloth driver exited with code $LASTEXITCODE."
}
`, ClothDriver, ClothConfig, inputPort, sessionPort))
}

func readLimited(path, label string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || int64(len(data)) > limit {
		return nil, fmt.Errorf("Invalid size for %s", label)
	}
	return data, nil
}

// InspectCloth validates cloth config bytes using the installed cloth driver binary.
// Note: internal/cloth only contains the XPBD solver, not the CLI config inspector,
// so this delegates to the installed driver executable with a 25s timeout.
func InspectCloth(driverPath string, config []byte) ([]map[string]any, error) {
	info, err := os.Stat(driverPath)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("Install an up-to-date cloth driver alongside the workbench engine")
	}
	tmpDir, err := os.MkdirTemp("", "inoverify-cloth-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	cfgPath := filepath.Join(tmpDir, ClothConfig)
	if err := os.WriteFile(cfgPath, config, 0o600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, driverPath, "inspect", "-config", cfgPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("The installed driver rejected the cloth configuration: %s", strings.TrimSpace(stderr.String()))
	}
	var pieces []map[string]any
	dec := json.NewDecoder(&stdout)
	dec.UseNumber()
	if err := dec.Decode(&pieces); err != nil {
		return nil, fmt.Errorf("Invalid JSON from cloth driver inspect: %w", err)
	}
	return pieces, nil
}

// PrepareClothPackage packages the cloth runtime files and manifest record.
func PrepareClothPackage(driverPath, configPath string, inputPort, sessionPort int, modelSHA256 string) (map[string]any, map[string][]byte, error) {
	info, err := os.Stat(driverPath)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil, errors.New("Install an up-to-date cloth driver alongside the workbench engine")
	}
	config, err := readLimited(configPath, ClothConfig, ClothFileLimits[ClothConfig])
	if err != nil {
		return nil, nil, err
	}
	driverBytes, err := readLimited(driverPath, ClothDriver, ClothFileLimits[ClothDriver])
	if err != nil {
		return nil, nil, err
	}
	pieces, err := InspectCloth(driverPath, config)
	if err != nil {
		return nil, nil, err
	}
	after, err := readLimited(driverPath, ClothDriver, ClothFileLimits[ClothDriver])
	if err != nil || !bytes.Equal(after, driverBytes) {
		return nil, nil, errors.New("The installed cloth driver changed during packaging")
	}
	files := map[string][]byte{
		ClothConfig:   config,
		ClothDriver:   driverBytes,
		ClothLauncher: ClothLauncherScript(inputPort, sessionPort),
	}
	hashes := make(map[string]any, len(files))
	for name, data := range files {
		sum := sha256.Sum256(data)
		hashes[name] = hex.EncodeToString(sum[:])
	}
	piecesAny := make([]any, len(pieces))
	for i, p := range pieces {
		piecesAny[i] = p
	}
	record := map[string]any{
		"version":      1,
		"input_port":   inputPort,
		"session_port": sessionPort,
		"pieces":       piecesAny,
		"model_sha256": modelSHA256,
		"sha256":       hashes,
	}
	return record, files, nil
}

// ReadClothArchive validates and extracts the cloth runtime files from a stream bundle.
func ReadClothArchive(archive *zip.Reader, manifest map[string]any) (map[string][]byte, error) {
	counts := make(map[string]int, len(archive.File))
	for _, f := range archive.File {
		counts[f.Name]++
	}
	rawRecord, hasRecord := manifest["cloth_runtime"]
	if !hasRecord {
		hasAny := false
		for name := range ClothFileLimits {
			if counts[name] > 0 {
				hasAny = true
				break
			}
		}
		if hasAny && counts["cloth-runtime.json"] == 0 {
			return nil, errors.New("The cloth runtime files need a manifest record")
		}
		return nil, nil
	}
	record, ok := rawRecord.(map[string]any)
	portable, _ := manifest["portable_setup"].(map[string]any)
	ver, okVer := strictInt(record["version"])
	if !ok || !okVer || ver != 1 || portable["tracker"] != "vmc" ||
		!jsonEqualNormalized(record["session_port"], portable["port"]) ||
		record["model_sha256"] != manifest["model_sha256"] {
		return nil, errors.New("The cloth runtime needs this model and a matching VMC Session setup")
	}
	inRaw, okIn := strictInt(record["input_port"])
	sessRaw, okSess := strictInt(record["session_port"])
	if !okIn || !okSess {
		return nil, errors.New("Choose distinct cloth input and Session ports from 1024 to 65535")
	}
	inPort, sessPort, err := ClothPorts(&inRaw, &sessRaw)
	if err != nil {
		return nil, err
	}
	hashes, ok := record["sha256"].(map[string]any)
	if !ok || len(hashes) != len(ClothFileLimits) {
		return nil, errors.New("The cloth runtime manifest needs distinct ports and a hash for every runtime file")
	}
	for name := range ClothFileLimits {
		if _, exists := hashes[name]; !exists {
			return nil, errors.New("The cloth runtime manifest needs distinct ports and a hash for every runtime file")
		}
	}
	contents := make(map[string][]byte, len(ClothFileLimits))
	for name, limit := range ClothFileLimits {
		if counts[name] != 1 {
			return nil, fmt.Errorf("Missing, repeated or oversized cloth runtime file: %s", name)
		}
		data, size, err := readZipEntry(archive, name)
		if err != nil || size == 0 || int64(size) > limit {
			return nil, fmt.Errorf("Missing, repeated or oversized cloth runtime file: %s", name)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != hashes[name] {
			return nil, fmt.Errorf("The cloth runtime file %s does not match the manifest hash", name)
		}
		contents[name] = data
	}
	if !bytes.Equal(contents[ClothLauncher], ClothLauncherScript(inPort, sessPort)) {
		return nil, errors.New("The cloth launcher does not match the recorded ports")
	}
	return contents, nil
}

// VerifyClothModel checks that an INP's drRibbon/drCloth parameters and Session
// VMC bindings match the cloth driver pieces specification.
func VerifyClothModel(doc *Document, manifest map[string]any, pieces []map[string]any) (int, error) {
	details, ok := manifest["model_details"].(map[string]any)
	if !ok {
		return 0, errors.New("manifest missing model_details")
	}
	scale := 1
	if v, exists := details["raster_scale"]; exists {
		n, valid := strictInt(v)
		if !valid || n < 1 {
			return 0, errors.New("The model has invalid raster scale or stage zoom")
		}
		scale = n
	}
	partsRaw, _ := details["parts"].([]any)
	parts := make(map[string]map[string]any, len(partsRaw))
	for _, item := range partsRaw {
		if p, ok := item.(map[string]any); ok {
			if id, ok := p["part_id"].(string); ok {
				parts[id] = p
			}
		}
	}

	isClothName := func(s string) bool {
		return strings.HasPrefix(s, "drRibbon") || strings.HasPrefix(s, "drCloth")
	}

	byName := map[string]map[string]any{}
	paramCount := 0
	if rawParams, ok := doc.Payload["param"].([]any); ok {
		for _, item := range rawParams {
			p, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name, _ := p["name"].(string)
			if isClothName(name) {
				paramCount++
				byName[name] = p
			}
		}
	}

	bySource := map[string]map[string]any{}
	mappingCount := 0
	for _, ext := range doc.ExtSections {
		if ext.Name != SessionBindings {
			continue
		}
		var list []map[string]any
		dec := json.NewDecoder(bytes.NewReader(ext.Data))
		dec.UseNumber()
		if err := dec.Decode(&list); err != nil {
			return 0, fmt.Errorf("invalid %s section: %w", SessionBindings, err)
		}
		for _, binding := range list {
			srcName, _ := binding["sourceName"].(string)
			if isClothName(srcName) {
				mappingCount++
				bySource[srcName] = binding
			}
		}
	}

	if len(pieces) == 0 || len(bySource) != mappingCount || len(byName) != paramCount {
		return 0, errors.New("The cloth runtime needs unique model parameters and Session mappings")
	}

	names := map[string]bool{}
	for _, piece := range pieces {
		partID, _ := piece["part_id"].(string)
		cols, okC := strictInt(piece["columns"])
		rows, okR := strictInt(piece["rows"])
		part := parts[partID]
		texSize, okTS := asFloatPair(piece["texture_size_px"])
		bounds, okB := asFloatQuad(part["texture_bounds_xywh"])
		grid, _ := part["grid"].(map[string]any)
		expectedGrid := map[string]any{"columns": cols, "rows": rows}
		if !okC || !okR || !okTS || !okB || part == nil ||
			!jsonEqualNormalized(grid, expectedGrid) ||
			!isClose(bounds[2]/float64(scale), texSize[0], 0, 1e-6) ||
			!isClose(bounds[3]/float64(scale), texSize[1], 0, 1e-6) {
			return 0, fmt.Errorf("Cloth grid or texture dimensions do not match model part %s", partID)
		}
		maxOffset, okMO := asFloat64(piece["max_offset_px"])
		if !okMO {
			return 0, fmt.Errorf("Cloth piece %s missing max_offset_px", partID)
		}
		distance := float64(scale) * maxOffset
		nodeID, okNID := asUint32(part["node_id"])
		if !okNID {
			return 0, fmt.Errorf("Model part %s missing node_id", partID)
		}
		vertsRaw, _ := piece["vertices"].([]any)
		for _, vItem := range vertsRaw {
			vertex, ok := vItem.(map[string]any)
			if !ok {
				return 0, fmt.Errorf("Invalid vertex entry in cloth piece %s", partID)
			}
			index, okIdx := strictInt(vertex["index"])
			if !okIdx {
				return 0, fmt.Errorf("Invalid vertex index in cloth piece %s", partID)
			}
			for axis, dir := range []string{"x", "y"} {
				name, _ := vertex[dir].(string)
				param := byName[name]
				mapping := bySource[name]
				if param == nil || mapping == nil || names[name] ||
					!jsonEqualNormalized(mapping["param"], param["uuid"]) ||
					mapping["sourceType"] != "Blendshape" ||
					mapping["bindingType"] != "RatioBinding" ||
					!jsonEqualNormalized(mapping["inRange"], []any{0, 1}) ||
					!jsonEqualNormalized(mapping["outRange"], []any{-1, 1}) ||
					mapping["inverse"] != false {
					return 0, fmt.Errorf("Cloth channel %s does not match the model's VMC mapping", name)
				}
				if err := VerifyClothDeformation(param, nodeID, cols*rows, index, axis, distance); err != nil {
					return 0, err
				}
				names[name] = true
			}
		}
	}
	if len(names) != len(bySource) || len(names) != len(byName) {
		return 0, errors.New("The model and driver have different cloth channels")
	}
	return len(names), nil
}

// VerifyClothDeformation verifies one cloth parameter's neutral + opposite endpoint deformation keys.
func VerifyClothDeformation(param map[string]any, node uint32, vertices, index, axis int, distance float64) error {
	name, _ := param["name"].(string)
	bindings, _ := param["bindings"].([]any)
	isVec2, okVec := param["is_vec2"].(bool)
	if !jsonEqualNormalized(param["min"], []any{-1, 0}) ||
		!jsonEqualNormalized(param["max"], []any{1, 1}) ||
		!jsonEqualNormalized(param["defaults"], []any{0, 0}) ||
		!okVec || isVec2 ||
		!jsonEqualNormalized(param["axis_points"], []any{[]any{0, 0.5, 1}, []any{0}}) ||
		len(bindings) != 1 {
		return fmt.Errorf("Cloth parameter %s needs a neutral key and two opposite endpoint keys", name)
	}
	binding, ok := bindings[0].(map[string]any)
	if !ok {
		return fmt.Errorf("Cloth parameter %s targets the wrong mesh", name)
	}
	bNode, okN := asUint32(binding["node"])
	values, _ := binding["values"].([]any)
	expectedIsSet := []any{[]any{true}, []any{true}, []any{true}}
	if !okN || bNode != node || binding["param_name"] != "deform" ||
		!jsonEqualNormalized(binding["isSet"], expectedIsSet) || len(values) != 3 {
		return fmt.Errorf("Cloth parameter %s targets the wrong mesh", name)
	}
	amounts := [3]float64{-distance, 0, distance}
	for k, amount := range amounts {
		frame, _ := values[k].([]any)
		if len(frame) != 1 {
			return fmt.Errorf("Cloth parameter %s has invalid vertex data", name)
		}
		verts, _ := frame[0].([]any)
		if len(verts) != vertices || index < 0 || index >= vertices {
			return fmt.Errorf("Cloth parameter %s has invalid vertex data", name)
		}
		for i, vRaw := range verts {
			pair, ok := asFloatPair(vRaw)
			if !ok {
				return fmt.Errorf("Cloth parameter %s has invalid vertex data", name)
			}
			for a := range 2 {
				if i == index && a == axis {
					if !isClose(pair[a], amount, 1e-6, 1e-6) {
						return fmt.Errorf("Cloth parameter %s displaces the wrong vertex or distance", name)
					}
				} else if pair[a] != 0 {
					return fmt.Errorf("Cloth parameter %s displaces the wrong vertex or distance", name)
				}
			}
		}
	}
	return nil
}
