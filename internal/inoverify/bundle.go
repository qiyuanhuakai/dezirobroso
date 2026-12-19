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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// OBSSceneFilename is the OBS scene collection filename inside stream bundles.
const OBSSceneFilename = "obs-scene.json"

// StreamBundleSchema is the expected manifest schema string.
const StreamBundleSchema = "inochi2d-0.8-stream-v1"

// VerifyBundleTracking verifies that the INP's Session bindings match manifest["tracking"].
func VerifyBundleTracking(doc *Document, manifest map[string]any) (int, error) {
	var matching [][]byte
	for _, ext := range doc.ExtSections {
		if ext.Name == SessionBindings {
			matching = append(matching, ext.Data)
		}
	}
	if len(matching) > 1 {
		return 0, errors.New("The model contains repeated Session mappings")
	}
	names := map[uint32]string{}
	if params, ok := doc.Payload["param"].([]any); ok {
		for _, item := range params {
			if p, ok := item.(map[string]any); ok {
				if id, ok := asUint32(p["uuid"]); ok {
					name, _ := p["name"].(string)
					names[id] = name
				}
			}
		}
	}
	kinds := map[string]string{
		"Blendshape":   "blendshape",
		"BoneRotRoll":  "bone_roll",
		"BoneRotPitch": "bone_pitch",
		"BoneRotYaw":   "bone_yaw",
	}
	embedded := []any{}
	if len(matching) == 1 {
		var list []map[string]any
		dec := json.NewDecoder(bytes.NewReader(matching[0]))
		dec.UseNumber()
		if err := dec.Decode(&list); err != nil {
			return 0, fmt.Errorf("invalid %s JSON: %w", SessionBindings, err)
		}
		for _, binding := range list {
			pid, okP := asUint32(binding["param"])
			paramName, hasParam := names[pid]
			if !okP || !hasParam {
				return 0, errors.New("Session binding references unknown parameter")
			}
			srcType, _ := binding["sourceType"].(string)
			kind, okK := kinds[srcType]
			if !okK {
				return 0, fmt.Errorf("unsupported Session binding sourceType %q", srcType)
			}
			entry := map[string]any{
				"parameter":   paramName,
				"source":      binding["sourceName"],
				"kind":        kind,
				"input_range": binding["inRange"],
			}
			if inv, _ := binding["inverse"].(bool); inv {
				entry["inverse"] = true
			}
			embedded = append(embedded, entry)
		}
	}
	if !jsonEqualNormalized(embedded, manifest["tracking"]) {
		return 0, errors.New("The bundle manifest does not match the Session mappings")
	}
	return len(embedded), nil
}

// ReadStreamBundle validates the outer zip structure, hashes, portable setup,
// and cloth runtime manifest of a stream bundle (.zip).
func ReadStreamBundle(path string, maxModelBytes int64) (map[string]any, []byte, []byte, error) {
	if maxModelBytes <= 0 {
		maxModelBytes = maxINPBytes
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, nil, err
	}
	defer zr.Close()

	counts := make(map[string]int, len(zr.File))
	for _, f := range zr.File {
		counts[f.Name]++
	}
	if counts["manifest.json"] != 1 || counts["model.inp"] != 1 {
		return nil, nil, nil, errors.New("The bundle needs one model and one manifest")
	}
	manifestData, manifestSize, err := readZipEntry(&zr.Reader, "manifest.json")
	if err != nil {
		return nil, nil, nil, err
	}
	var modelSize uint64
	for _, f := range zr.File {
		if f.Name == "model.inp" {
			modelSize = f.UncompressedSize64
			break
		}
	}
	if manifestSize > 1<<20 || modelSize > uint64(maxModelBytes) {
		return nil, nil, nil, errors.New("The archive exceeds workbench export limits")
	}
	var manifest map[string]any
	dec := json.NewDecoder(bytes.NewReader(manifestData))
	dec.UseNumber()
	if err := dec.Decode(&manifest); err != nil {
		return nil, nil, nil, err
	}
	if manifest == nil {
		return nil, nil, nil, errors.New("The stream bundle manifest must be a JSON object")
	}
	model, _, err := readZipEntry(&zr.Reader, "model.inp")
	if err != nil {
		return nil, nil, nil, err
	}

	var scene []byte
	_, hasOBS := manifest["obs_scene"]
	if hasOBS || counts[OBSSceneFilename] > 0 {
		if counts[OBSSceneFilename] != 1 {
			return nil, nil, nil, errors.New("The bundle needs one OBS scene and its manifest entry")
		}
		if _, ok := manifest["obs_scene"].(map[string]any); !ok {
			return nil, nil, nil, errors.New("The bundle needs one OBS scene and its manifest entry")
		}
		var sceneSize uint64
		scene, sceneSize, err = readZipEntry(&zr.Reader, OBSSceneFilename)
		if err != nil {
			return nil, nil, nil, err
		}
		if sceneSize > 1<<20 {
			return nil, nil, nil, errors.New("The OBS scene exceeds workbench export limits")
		}
	}
	if _, err := VerifyPortableSetup(&zr.Reader, manifest); err != nil {
		return nil, nil, nil, err
	}
	if _, err := ReadClothArchive(&zr.Reader, manifest); err != nil {
		return nil, nil, nil, err
	}

	modelSum := sha256.Sum256(model)
	if manifest["schema"] != StreamBundleSchema || manifest["model"] != "model.inp" ||
		manifest["model_sha256"] != hex.EncodeToString(modelSum[:]) {
		return nil, nil, nil, errors.New("The bundle manifest does not match its model")
	}
	if scene != nil {
		entry := manifest["obs_scene"].(map[string]any)
		sceneSum := sha256.Sum256(scene)
		if entry["file"] != OBSSceneFilename || entry["sha256"] != hex.EncodeToString(sceneSum[:]) {
			return nil, nil, nil, errors.New("The OBS scene does not match its manifest hash")
		}
	}
	return manifest, model, scene, nil
}

// VerifyBundleOBS checks that obs-scene.json matches the model's bounds and manifest options.
func VerifyBundleOBS(doc *Document, manifest map[string]any, scene []byte) error {
	options, ok := manifest["obs_scene"].(map[string]any)
	if !ok {
		return errors.New("manifest missing obs_scene")
	}
	details, ok := manifest["model_details"].(map[string]any)
	if !ok {
		return errors.New("manifest missing model_details")
	}
	bounds, err := ModelBounds(doc, details)
	if err != nil {
		return err
	}
	waistY, okW := strictInt(options["waist_y"])
	ss, okSS := asIntPair(options["session_size"])
	osize, okOS := asIntPair(options["obs_size"])
	if !okW || !okSS || !okOS {
		return errors.New("The OBS scene settings do not match this model and framing")
	}
	name, _ := options["name"].(string)
	sender, _ := options["sender"].(string)
	expected, _, err := BuildOBSCollection(manifest, bounds, waistY, ss, osize, name, sender)
	if err != nil {
		return err
	}
	var actual map[string]any
	dec := json.NewDecoder(bytes.NewReader(scene))
	dec.UseNumber()
	if err := dec.Decode(&actual); err != nil {
		return err
	}
	if !jsonEqualNormalized(actual, expected) {
		return errors.New("The OBS scene settings do not match this model and framing")
	}
	return nil
}

// VerifyBundleOptions configures VerifyStreamBundle.
type VerifyBundleOptions struct {
	Path          string
	SourceProject string
	DriverPath    string
	MaxModelBytes int64
	ScratchRoot   string
	Run           RunFunc
}

// VerifyStreamBundle verifies an INP file or a stream bundle (.zip) in pure Go.
func VerifyStreamBundle(opts VerifyBundleOptions) (map[string]any, error) {
	if !strings.EqualFold(filepath.Ext(opts.Path), ".zip") {
		if opts.SourceProject != "" {
			return nil, errors.New("source_project verification requires a stream bundle (.zip)")
		}
		return VerifyINP(opts.Path)
	}
	manifest, model, scene, err := ReadStreamBundle(opts.Path, opts.MaxModelBytes)
	if err != nil {
		return nil, err
	}
	doc, err := ParseINP(model)
	if err != nil {
		return nil, err
	}
	trackingCount, err := VerifyBundleTracking(doc, manifest)
	if err != nil {
		return nil, err
	}
	if scene != nil {
		if err := VerifyBundleOBS(doc, manifest, scene); err != nil {
			return nil, err
		}
	}

	clothVerified := false
	verifiedClothChannels := 0
	if rawCloth, hasCloth := manifest["cloth_runtime"].(map[string]any); hasCloth {
		zr, err := zip.OpenReader(opts.Path)
		if err != nil {
			return nil, err
		}
		files, err := ReadClothArchive(&zr.Reader, manifest)
		_ = zr.Close()
		if err != nil {
			return nil, err
		}
		pieces, err := InspectCloth(opts.DriverPath, files[ClothConfig])
		if err != nil {
			return nil, err
		}
		if !jsonEqualNormalized(pieces, rawCloth["pieces"]) {
			return nil, errors.New("The runtime configuration does not match the recorded cloth pieces")
		}
		verifiedClothChannels, err = VerifyClothModel(doc, manifest, pieces)
		if err != nil {
			return nil, err
		}
		clothVerified = true
	}

	result, err := VerifyINPBytes(model)
	if err != nil {
		return nil, err
	}
	result["path"] = opts.Path
	result["model_sha256"] = manifest["model_sha256"]
	result["manifest_verified"] = true
	result["verified_tracking_bindings"] = trackingCount
	if scene != nil {
		result["obs_scene_verified"] = true
	}
	if _, ok := manifest["portable_setup"]; ok {
		result["portable_setup_verified"] = true
	}
	if clothVerified {
		result["cloth_runtime_verified"] = true
		result["verified_cloth_channels"] = verifiedClothChannels
	}
	if opts.SourceProject != "" {
		if opts.Run == nil {
			return nil, errors.New("Run function is required for source_project verification")
		}
		sourceCheck, err := CheckModelSource(opts.Run, opts.SourceProject, manifest, doc, opts.ScratchRoot)
		if err != nil {
			return nil, err
		}
		result["source_check"] = sourceCheck
	}
	return result, nil
}

// PrepareLiveClothOptions configures PrepareLiveCloth.
type PrepareLiveClothOptions struct {
	Project      string
	SourceBundle string
	RigPath      string
	DriverPath   string
	OutputDir    string
	Pieces       []map[string]any
	MaxModelBytes int64
	Run          RunFunc
	Export       func(project, rigPath, revision string, scale, stageZoom int) (map[string]any, error)
}

// PrepareLiveCloth builds the live cloth configuration, compiles the rig via
// the cloth driver, exports a bundle, and validates the resulting mesh grids.
func PrepareLiveCloth(opts PrepareLiveClothOptions) (map[string]any, error) {
	if len(opts.Pieces) == 0 {
		return nil, errors.New("Specify at least one cloth piece")
	}
	info, err := os.Stat(opts.DriverPath)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("Install the cloth driver next to the workbench engine")
	}
	base, _, _, err := ReadStreamBundle(opts.SourceBundle, opts.MaxModelBytes)
	if err != nil {
		return nil, err
	}
	details, _ := base["model_details"].(map[string]any)
	partsRaw, _ := details["parts"].([]any)
	sourceParts := make(map[string]map[string]any, len(partsRaw))
	for _, item := range partsRaw {
		if p, ok := item.(map[string]any); ok {
			if id, ok := p["part_id"].(string); ok {
				sourceParts[id] = p
			}
		}
	}
	defaults := map[string]any{
		"columns":                8,
		"rows":                   14,
		"pinned_rows":            5,
		"max_offset_px":          32,
		"head_tug_px_per_degree": 2.55,
		"gravity_px_s2":          430,
		"wind_px_s2":             390,
	}
	optionalFields := []string{
		"collider", "shear_compliance", "stretch_compliance",
		"damping_per_second", "movable_regions", "anchor_bone",
	}
	allowed := map[string]bool{"part_id": true}
	for k := range defaults {
		allowed[k] = true
	}
	for _, k := range optionalFields {
		allowed[k] = true
	}
	scale, stageZoom, err := StageSampling(details)
	if err != nil {
		return nil, err
	}

	recipes := map[string]map[string]any{}
	var recipeOrder []string
	for _, settings := range opts.Pieces {
		for k := range settings {
			if !allowed[k] {
				return nil, errors.New("Each cloth piece needs part_id and optional mesh, force and collider settings")
			}
		}
		partID, ok := settings["part_id"].(string)
		if !ok || sourceParts[partID] == nil || recipes[partID] != nil {
			return nil, errors.New("Choose distinct enabled motion parts in the source bundle")
		}
		bounds, okB := asFloatQuad(sourceParts[partID]["texture_bounds_xywh"])
		if !okB {
			return nil, fmt.Errorf("Source part %s missing texture_bounds_xywh", partID)
		}
		recipe := map[string]any{"version": 1}
		for k, v := range defaults {
			recipe[k] = v
		}
		for k, v := range settings {
			recipe[k] = v
		}
		recipe["texture_size_px"] = []float64{bounds[2] / float64(scale), bounds[3] / float64(scale)}
		for _, opt := range optionalFields {
			if recipe[opt] == nil {
				delete(recipe, opt)
			}
		}
		recipes[partID] = recipe
		recipeOrder = append(recipeOrder, partID)
	}

	revID, _ := base["revision_id"].(string)
	if opts.Run != nil {
		saved, err := opts.Run("inspect", "-scope", "motion", "-rev", revID, opts.Project)
		if err != nil {
			return nil, err
		}
		if saved["project_id"] != base["project_id"] || saved["revision"] != base["revision"] {
			return nil, errors.New("The source bundle does not match this saved project")
		}
	}

	var config any
	if len(recipeOrder) == 1 {
		config = recipes[recipeOrder[0]]
	} else {
		list := make([]any, len(recipeOrder))
		for i, id := range recipeOrder {
			list[i] = recipes[id]
		}
		config = map[string]any{"version": 2, "pieces": list}
	}

	if err := os.MkdirAll(opts.OutputDir, 0o755); err != nil {
		return nil, err
	}
	configPath := filepath.Join(opts.OutputDir, "cloth.json")
	rigPath := filepath.Join(opts.OutputDir, "rig.json")
	cfgBytes, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, err
	}
	cfgBytes = append(cfgBytes, '\n')
	if err := os.WriteFile(configPath, cfgBytes, 0o600); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, opts.DriverPath, "rig", "-rig", opts.RigPath, "-config", configPath, "-out", rigPath)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = "The cloth driver could not compile this configuration"
		}
		return nil, errors.New(msg)
	}

	result := map[string]any{
		"config":              configPath,
		"rig":                 rigPath,
		"driver":              opts.DriverPath,
		"source_model_sha256": base["model_sha256"],
	}
	if opts.Export != nil {
		exportRes, err := opts.Export(opts.Project, rigPath, revID, scale, stageZoom)
		if err != nil {
			return nil, err
		}
		reportPath, _ := exportRes["report"].(string)
		reportBytes, err := os.ReadFile(reportPath)
		if err != nil {
			return nil, err
		}
		var trial map[string]any
		dec := json.NewDecoder(bytes.NewReader(reportBytes))
		dec.UseNumber()
		if err := dec.Decode(&trial); err != nil {
			return nil, err
		}
		if trial["project_id"] != base["project_id"] || trial["revision"] != base["revision"] {
			return nil, errors.New("The cloth export moved away from its source revision")
		}
		inochiObj, _ := trial["inochi"].(map[string]any)
		testedPartsRaw, _ := inochiObj["parts"].([]any)
		testedParts := map[string]map[string]any{}
		for _, item := range testedPartsRaw {
			if tp, ok := item.(map[string]any); ok {
				if id, ok := tp["part_id"].(string); ok {
					testedParts[id] = tp
				}
			}
		}
		var attached []map[string]any
		for _, partID := range recipeOrder {
			recipe := recipes[partID]
			tested := testedParts[partID]
			expectedGrid := map[string]any{"columns": recipe["columns"], "rows": recipe["rows"]}
			if tested == nil ||
				!jsonEqualNormalized(tested["texture_bounds_xywh"], sourceParts[partID]["texture_bounds_xywh"]) ||
				!jsonEqualNormalized(tested["grid"], expectedGrid) {
				return nil, fmt.Errorf("The live cloth grid or bounds did not match the source part %s", partID)
			}
			attached = append(attached, tested)
		}
		if len(attached) == 1 {
			result["attached_part"] = attached[0]
		} else {
			result["attached_parts"] = attached
		}
		result["bundle"] = exportRes["path"]
		result["export"] = exportRes
	}
	reportOut := filepath.Join(opts.OutputDir, "cloth-export.json")
	repBytes, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return nil, err
	}
	repBytes = append(repBytes, '\n')
	if err := os.WriteFile(reportOut, repBytes, 0o600); err != nil {
		return nil, err
	}
	result["report"] = reportOut
	return result, nil
}
