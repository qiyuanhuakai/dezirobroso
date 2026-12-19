package refdiag

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
)

const (
	MaxColorSamplePoints = 128
	MinColorGroupSize    = 8
	MinColorCoverageQ16  = 64000
	MinReferenceAlpha    = 128
)

// RectXYWH is an [x, y, width, height] rectangle.
type RectXYWH [4]int

// GridSample pairs a pixel coordinate with its checkerboard fold (0=fit, 1=held_out).
type GridSample struct {
	Point [2]int
	Fold  int
}

// MarkCandidate summarizes an attributed mark overlapping missing swatch pixels.
type MarkCandidate struct {
	ID                string `json:"id"`
	MissingSampleHits int    `json:"missing_sample_hits"`
	CanRecolor        bool   `json:"can_recolor"`
}

// SuggestColorOptions configures SuggestPaintColor.
type SuggestColorOptions struct {
	ReferencePath   string
	ProjectDir      string
	OutDir          string
	MarkID          string
	SampleRect      *RectXYWH
	DiagnosticsPath string
	ProbeName       string
	AllowRect       *RectXYWH
	AlphaMode       string
	Background      string
	Engine          string
	Runner          EngineRunner
}

// SamplingGrid builds a bounded checkerboard grid inside rect (<= 128 points).
func SamplingGrid(rect RectXYWH) []GridSample {
	x, y, w, h := rect[0], rect[1], rect[2], rect[3]
	step := max(1, int(math.Ceil(math.Sqrt(float64(w*h)/float64(MaxColorSamplePoints)))))
	for int(math.Ceil(float64(w)/float64(step)))*int(math.Ceil(float64(h)/float64(step))) > MaxColorSamplePoints {
		step++
	}
	var out []GridSample
	x0 := x + min(step/2, w-1)
	y0 := y + min(step/2, h-1)
	row := 0
	for py := y0; py < y+h; py += step {
		col := 0
		for px := x0; px < x+w; px += step {
			out = append(out, GridSample{Point: [2]int{px, py}, Fold: (row + col) % 2})
			col++
		}
		row++
	}
	return out
}

func rectContains(outer, inner RectXYWH) bool {
	return outer[0] <= inner[0] &&
		outer[1] <= inner[1] &&
		inner[0]+inner[2] <= outer[0]+outer[2] &&
		inner[1]+inner[3] <= outer[1]+outer[3]
}

// HeldOutError computes mean RGB absolute error improvement on held-out sample points.
func HeldOutError(points [][2]int, reference, baseline, candidate *RGB) MetricChange {
	var before, after int
	for _, pt := range points {
		o := (pt[1]*reference.W + pt[0]) * 3
		for c := 0; c < 3; c++ {
			e := int(reference.Pix[o+c])
			b := int(baseline.Pix[o+c])
			a := int(candidate.Pix[o+c])
			db := b - e
			if db < 0 {
				db = -db
			}
			da := a - e
			if da < 0 {
				da = -da
			}
			before += db
			after += da
		}
	}
	denom := float64(3 * len(points))
	bVal := float64(before) / denom
	aVal := float64(after) / denom
	return ComputeMetricChange(&bVal, &aVal, 3)
}

// SwatchImproves returns true if shared swatch matches strictly increased and IoU strictly improved.
func SwatchImproves(before, after SwatchMaskSummary) bool {
	union := func(s SwatchMaskSummary) int { return s.ReferenceMatchPixels + s.ExtraMatchPixels }
	prev, cur := before.SharedMatchPixels, after.SharedMatchPixels
	return cur > prev && cur*union(before) > prev*union(after)
}

// IdentifyMissingMark attributes missing swatch sample pixels to a single recolorable mark.
func IdentifyMissingMark(grid []GridSample, hits map[[2]int]*PickHit, missing *Gray, offset [2]int) (string, []MarkCandidate) {
	objs := make(map[string]PickObject)
	counts := make(map[string]int)
	for _, g := range grid {
		hit := hits[g.Point]
		if hit == nil || hit.AlphaQ16 < MinColorCoverageQ16 {
			continue
		}
		lx, ly := g.Point[0]-offset[0], g.Point[1]-offset[1]
		if lx < 0 || ly < 0 || lx >= missing.W || ly >= missing.H || missing.Pix[ly*missing.W+lx] == 0 {
			continue
		}
		objs[hit.Object.ID] = hit.Object
		counts[hit.Object.ID]++
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if counts[keys[i]] != counts[keys[j]] {
			return counts[keys[i]] > counts[keys[j]]
		}
		return keys[i] < keys[j]
	})
	cands := make([]MarkCandidate, len(keys))
	for i, k := range keys {
		obj := objs[k]
		hasOp := false
		for _, op := range obj.EditOperations {
			if op == "set_material_rgb" {
				hasOp = true
				break
			}
		}
		canRecolor := obj.Kind == "mark" && hasOp && len(obj.RequiredWriteIDs) == 1 && obj.RequiredWriteIDs[0] == k
		cands[i] = MarkCandidate{ID: k, MissingSampleHits: counts[k], CanRecolor: canRecolor}
	}
	if len(cands) == 0 {
		return "no_attributed_mark", cands
	}
	if len(cands) > 1 {
		return "ambiguous_mark", cands
	}
	if !cands[0].CanRecolor {
		return "mark_cannot_be_recolored", cands
	}
	return "", cands
}

func findWorkflowMark(workflow map[string]any, markID string) (string, map[string]any, error) {
	stages, _ := workflow["stages"].([]any)
	for _, stRaw := range stages {
		st, _ := stRaw.(map[string]any)
		stID, _ := st["id"].(string)
		marks, _ := st["marks"].([]any)
		for _, mRaw := range marks {
			m, _ := mRaw.(map[string]any)
			if id, _ := m["id"].(string); id == markID {
				return stID, m, nil
			}
		}
	}
	return "", nil, fmt.Errorf("no drawing mark %q in this project revision", markID)
}

func loadDiagnosticProbe(
	diagPath, probeName string,
	identity map[string]any,
	refInfo FileRecord,
	w, h int,
) (ColorProbeSpec, map[string]any, string, [3]uint8, map[string]any, error) {
	data, err := os.ReadFile(diagPath)
	if err != nil {
		return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, err
	}
	var report map[string]any
	if err := json.Unmarshal(data, &report); err != nil {
		return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, errors.New("expected a reference diagnostics report linked to a saved draft project")
	}
	if report["format"] != "dezirobroso-reference-diagnostics-v1" {
		return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, errors.New("expected a reference diagnostics report linked to a saved draft project")
	}
	pl, _ := report["project_linking"].(map[string]any)
	srcs, _ := pl["sources"].(map[string]any)
	src, _ := srcs["draft"].(map[string]any)
	cp, _ := report["color_probes"].(map[string]any)
	probes, _ := cp["probes"].(map[string]any)
	if src == nil || src["verified_matching_rgba_pixels"] != true || probes == nil {
		return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, errors.New("expected a reference diagnostics report linked to a saved draft project")
	}
	for k, v := range identity {
		if !reflect.DeepEqual(src[k], v) {
			return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, errors.New("the diagnostics draft does not identify the current project revision")
		}
	}
	refMap, _ := report["reference"].(map[string]any)
	cSize, _ := report["canvas_size"].([]any)
	cw, okW := 0, false
	ch, okH := 0, false
	if len(cSize) == 2 {
		cw, okW = jsonInt(cSize[0])
		ch, okH = jsonInt(cSize[1])
	}
	if refMap["sha256"] != refInfo.SHA256 || !okW || !okH || cw != w || ch != h {
		return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, errors.New("the diagnostics report belongs to a different reference image or canvas")
	}
	settings, _ := report["settings"].(map[string]any)
	alphaMode, _ := settings["alpha_mode"].(string)
	if alphaMode != "composite" && alphaMode != "stored-rgb" {
		return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, errors.New("the diagnostics report has invalid RGB comparison settings")
	}
	var bg [3]uint8
	if alphaMode == "composite" {
		bgArr, _ := settings["background_rgb"].([]any)
		if len(bgArr) != 3 {
			return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, errors.New("the diagnostics report has invalid RGB comparison settings")
		}
		for i := 0; i < 3; i++ {
			v, ok := jsonInt(bgArr[i])
			if !ok || v < 0 || v > 255 {
				return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, errors.New("the diagnostics report has invalid RGB comparison settings")
			}
			bg[i] = uint8(v)
		}
	}
	rawProbe, _ := probes[probeName].(map[string]any)
	if rawProbe == nil {
		return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, fmt.Errorf("no complete color probe %q in the diagnostics report", probeName)
	}
	for _, reqKey := range []string{"box_xyxy", "swatch_rgb", "max_channel_delta", "draft"} {
		if _, ok := rawProbe[reqKey]; !ok {
			return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, fmt.Errorf("no complete color probe %q in the diagnostics report", probeName)
		}
	}
	spec, err := parseColorProbeEntry(probeName, rawProbe, w, h)
	if err != nil {
		return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, err
	}
	draftMap, okDraft := rawProbe["draft"].(map[string]any)
	if !okDraft {
		return ColorProbeSpec{}, nil, "", [3]uint8{}, nil, fmt.Errorf("color probe %q has invalid draft measurements", probeName)
	}
	prov := map[string]any{
		"path":        diagPath,
		"sha256":      SHA256Hex(data),
		"color_probe": probeName,
	}
	return spec, draftMap, alphaMode, bg, prov, nil
}

func pickHitsViaEngine(runner EngineRunner, engine, project string, identity map[string]any, points [][2]int) (map[[2]int]*PickHit, error) {
	out := make(map[[2]int]*PickHit, len(points))
	if len(points) == 0 {
		return out, nil
	}
	tmpDir, err := os.MkdirTemp("", "refdiag-pick-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)
	ptsPath := filepath.Join(tmpDir, "points.json")
	revID, _ := identity["revision_id"].(string)
	for start := 0; start < len(points); start += MaxColorSamplePoints {
		end := min(start+MaxColorSamplePoints, len(points))
		batch := points[start:end]
		if err := WriteJSON(ptsPath, batch); err != nil {
			return nil, err
		}
		res, err := runner(engine, "pick", "-rev", revID, "-limit", "1", "-points", ptsPath, project)
		if err != nil {
			return nil, err
		}
		gotID, err := SnapshotIdentity(res)
		if err != nil || !reflect.DeepEqual(gotID, identity) {
			return nil, errors.New("the project snapshot changed between rendering and hotspot lookup")
		}
		rawBytes, _ := json.Marshal(res["points"])
		var records []PickStackRecord
		if err := json.Unmarshal(rawBytes, &records); err != nil || len(records) != len(batch) {
			return nil, errors.New("the project engine returned the wrong number of pixel lookups")
		}
		for i, pt := range batch {
			if records[i].XY != pt {
				return nil, errors.New("the project engine did not return the requested pixel lookup")
			}
			if len(records[i].Hits) > 0 {
				h := records[i].Hits[0]
				out[pt] = &h
			}
		}
	}
	return out, nil
}

// SuggestPaintColor fits and previews a guarded RGB adjustment for one saved drawing mark.
func SuggestPaintColor(opts SuggestColorOptions) (map[string]any, error) {
	if opts.DiagnosticsPath != "" || opts.ProbeName != "" {
		if opts.DiagnosticsPath == "" || opts.ProbeName == "" ||
			opts.MarkID != "" || opts.SampleRect != nil || opts.AlphaMode != "" || opts.Background != "" {
			return nil, errors.New("use --diagnostics with --probe and the report's comparison settings, or use --mark with --sample-rect")
		}
	} else if opts.MarkID == "" || opts.SampleRect == nil {
		return nil, errors.New("choose --diagnostics and --probe, or --mark and --sample-rect")
	}
	runner := opts.Runner
	if runner == nil {
		runner = DefaultEngineRunner
	}
	engine := opts.Engine
	if engine == "" {
		engine = "dezirobroso"
	}
	workflow, err := runner(engine, "inspect", "-scope", "workflow", opts.ProjectDir)
	if err != nil {
		return nil, err
	}
	identity, err := SnapshotIdentity(workflow)
	if err != nil {
		return nil, err
	}
	canvasArr, _ := workflow["canvas"].([]any)
	if len(canvasArr) != 2 {
		return nil, errors.New("workflow missing canvas dimensions")
	}
	w, okW := jsonInt(canvasArr[0])
	h, okH := jsonInt(canvasArr[1])
	if !okW || !okH {
		return nil, errors.New("workflow has invalid canvas dimensions")
	}
	canvas := RectXYWH{0, 0, w, h}
	source, srcInfo, err := ReadRGBA(opts.ReferencePath)
	if err != nil {
		return nil, err
	}
	if source.W != w || source.H != h {
		return nil, errors.New("the oriented reference must have the same pixel dimensions as the project")
	}

	var probe *ColorProbeSpec
	var probeDraftMap map[string]any
	var provenance map[string]any
	var alphaMode string
	var bg [3]uint8
	var sampleRect RectXYWH
	var stage string
	var paint map[string]any
	markID := opts.MarkID

	if opts.DiagnosticsPath != "" {
		p, dm, am, b, prov, err := loadDiagnosticProbe(opts.DiagnosticsPath, opts.ProbeName, identity, srcInfo, w, h)
		if err != nil {
			return nil, err
		}
		probe = &p
		probeDraftMap = dm
		alphaMode = am
		bg = b
		provenance = prov
		sampleRect = RectXYWH{p.BoxXYXY[0], p.BoxXYXY[1], p.BoxXYXY.W(), p.BoxXYXY.H()}
	} else {
		alphaMode = opts.AlphaMode
		if alphaMode == "" {
			alphaMode = "composite"
		}
		bgStr := opts.Background
		if bgStr == "" {
			bgStr = "#a18b92"
		}
		bg, err = ParseColor(bgStr)
		if err != nil {
			return nil, err
		}
		sampleRect = *opts.SampleRect
		stage, paint, err = findWorkflowMark(workflow, markID)
		if err != nil {
			return nil, err
		}
	}
	allowed := sampleRect
	if opts.AllowRect != nil {
		allowed = *opts.AllowRect
	}
	if !rectContains(canvas, allowed) || !rectContains(allowed, sampleRect) {
		return nil, errors.New("the sample rectangle must fit within the allowed rectangle on the project canvas")
	}

	if _, err := os.Stat(opts.OutDir); err == nil {
		return nil, fmt.Errorf("%w: %s", os.ErrExist, opts.OutDir)
	}
	if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
		return nil, err
	}
	baselinePath := filepath.Join(opts.OutDir, "baseline.png")
	revID, _ := identity["revision_id"].(string)
	exported, err := runner(engine, "export", "-format", "png", "-rev", revID, "-timeout", "3m", "-out", baselinePath, opts.ProjectDir)
	if err != nil {
		return nil, err
	}
	expID, err := SnapshotIdentity(exported)
	if err != nil || !reflect.DeepEqual(expID, identity) {
		return nil, errors.New("the project snapshot changed before the baseline export")
	}
	original, origInfo, err := ReadRGBA(baselinePath)
	if err != nil {
		return nil, err
	}
	target := ComparisonRGB(source, bg, alphaMode)
	origRGB := ComparisonRGB(original, bg, alphaMode)

	baselineEntry := map[string]any{"path": origInfo.Path, "sha256": origInfo.SHA256}
	for k, v := range identity {
		baselineEntry[k] = v
	}
	report := map[string]any{
		"format":            "dezirobroso-paint-color-suggestion-v1",
		"status":            "insufficient_samples",
		"reference":         srcInfo,
		"baseline":          baselineEntry,
		"sample_rect_xywh":  sampleRect,
		"allowed_rect_xywh": allowed,
	}

	var grid []GridSample
	var refMask, missingMask *Gray
	var beforeSwatch SwatchMaskSummary
	if probe != nil {
		box := probe.BoxXYXY
		refMask = SwatchMask(target.Crop(box), probe.SwatchRGB, probe.MaxChannelDelta)
		origMask := SwatchMask(origRGB.Crop(box), probe.SwatchRGB, probe.MaxChannelDelta)
		beforeSwatch, missingMask, _ = SummarizeSwatchMasks(refMask, origMask, box)
		// Verify probe.draft matches current reference and draft.
		beforeBytes, _ := json.Marshal(beforeSwatch)
		var beforeMap map[string]any
		_ = json.Unmarshal(beforeBytes, &beforeMap)
		for k, v := range beforeMap {
			if !reflect.DeepEqual(probeDraftMap[k], v) {
				return nil, errors.New("the color probe measurements do not match the current reference and draft")
			}
		}
		report["diagnostics"] = provenance
		report["swatch"] = map[string]any{
			"box_xyxy":          box,
			"swatch_rgb":        probe.SwatchRGB,
			"max_channel_delta": probe.MaxChannelDelta,
			"baseline":          beforeSwatch,
		}
		if beforeSwatch.MissingMatchPixels == 0 {
			if beforeSwatch.ReferenceMatchPixels > 0 {
				report["status"] = "no_missing_swatch"
			} else {
				report["status"] = "no_reference_swatch"
			}
			return report, nil
		}
		mb, _ := refMask.Bbox()
		sampleRect = RectXYWH{box[0] + mb[0], box[1] + mb[1], mb.W(), mb.H()}
		report["sample_rect_xywh"] = sampleRect
		for _, gs := range SamplingGrid(sampleRect) {
			lx, ly := gs.Point[0]-box[0], gs.Point[1]-box[1]
			if refMask.Pix[ly*refMask.W+lx] != 0 && source.Pix[(gs.Point[1]*w+gs.Point[0])*4+3] >= MinReferenceAlpha {
				grid = append(grid, gs)
			}
		}
	} else {
		grid = SamplingGrid(sampleRect)
	}

	gridPts := make([][2]int, len(grid))
	for i, gs := range grid {
		gridPts[i] = gs.Point
	}
	hits, err := pickHitsViaEngine(runner, engine, opts.ProjectDir, identity, gridPts)
	if err != nil {
		return nil, err
	}
	if probe != nil {
		st, cands := IdentifyMissingMark(grid, hits, missingMask, [2]int{probe.BoxXYXY[0], probe.BoxXYXY[1]})
		report["mark_candidates"] = cands
		if st != "" {
			report["status"] = st
			return report, nil
		}
		markID = cands[0].ID
		stage, paint, err = findWorkflowMark(workflow, markID)
		if err != nil {
			return nil, err
		}
	}

	var training, heldOut [][2]int
	for _, gs := range grid {
		h := hits[gs.Point]
		if h != nil && h.Object.ID == markID && h.AlphaQ16 >= MinColorCoverageQ16 &&
			source.Pix[(gs.Point[1]*w+gs.Point[0])*4+3] >= MinReferenceAlpha {
			if gs.Fold == 0 {
				training = append(training, gs.Point)
			} else {
				heldOut = append(heldOut, gs.Point)
			}
		}
	}
	buildSamples := func(pts [][2]int) []map[string]any {
		out := make([]map[string]any, len(pts))
		for i, pt := range pts {
			o := (pt[1]*w + pt[0]) * 3
			out[i] = map[string]any{
				"xy":            pt,
				"reference_rgb": [3]int{int(target.Pix[o]), int(target.Pix[o+1]), int(target.Pix[o+2])},
				"baseline_rgb":  [3]int{int(origRGB.Pix[o]), int(origRGB.Pix[o+1]), int(origRGB.Pix[o+2])},
			}
		}
		return out
	}
	var bgSetting any
	if alphaMode == "composite" {
		bgSetting = [3]int{int(bg[0]), int(bg[1]), int(bg[2])}
	}
	paintColor, _ := paint["color"].(string)
	report["mark"] = map[string]any{"id": markID, "stage": stage, "color": paintColor}
	report["settings"] = map[string]any{
		"alpha_mode":                alphaMode,
		"background_rgb":            bgSetting,
		"sampling":                  "bounded checkerboard grid",
		"sample_count":              len(grid),
		"minimum_coverage_q16":      MinColorCoverageQ16,
		"minimum_reference_alpha":   MinReferenceAlpha,
		"minimum_samples_per_split": MinColorGroupSize,
	}
	report["samples"] = map[string]any{
		"fit":      buildSamples(training),
		"held_out": buildSamples(heldOut),
	}
	if min(len(training), len(heldOut)) < MinColorGroupSize {
		return report, nil
	}

	var fittedRGB [3]int
	for c := 0; c < 3; c++ {
		vals := make([]int, len(training))
		for i, pt := range training {
			vals[i] = int(target.Pix[(pt[1]*w+pt[0])*3+c])
		}
		fittedRGB[c] = MedianLowInt(vals)
	}
	fittedHex := HexColor([3]uint8{uint8(fittedRGB[0]), uint8(fittedRGB[1]), uint8(fittedRGB[2])})
	report["fitted_color"] = fittedHex
	if fittedHex == strings.ToLower(paintColor) {
		report["status"] = "color_already_matches"
		return report, nil
	}

	revMap, _ := identity["revision"].(map[string]any)
	baseRevNum, _ := jsonInt(revMap["number"])
	request := map[string]any{
		"protocol_version":  "0.1",
		"request_id":        "paint-color-" + randomUUIDHex(),
		"project_id":        identity["project_id"],
		"base_revision":     baseRevNum,
		"allowed_write_ids": []string{markID},
		"ops": []map[string]any{{
			"op":      "set_material_rgb",
			"part_id": markID,
			"slot":    stage,
			"rgb":     fittedRGB,
		}},
		"pixel_guard": map[string]any{
			"base_revision_sha256": revMap["blob_sha256"],
			"render_profile":       identity["render_profile"],
			"allowed_rect_xywh":    allowed,
		},
	}
	reqPath := filepath.Join(opts.OutDir, "request.json")
	previewDir := filepath.Join(opts.OutDir, "candidate")
	if err := WriteJSON(reqPath, request); err != nil {
		return nil, err
	}
	report["request_path"] = reqPath
	previewRes, err := runner(engine, "preview", "-timeout", "3m", "-request", reqPath, "-out", previewDir, opts.ProjectDir)
	if err != nil {
		var engErr *EngineError
		if errors.As(err, &engErr) && engErr.Diagnostic["code"] == "E_PIXEL_SCOPE" {
			report["status"] = "outside_allowed_area"
			report["diagnostic"] = engErr.Diagnostic
			return report, nil
		}
		return nil, err
	}
	guard, _ := previewRes["pixel_guard"].(map[string]any)
	guardOut, _ := guard["outside"].(map[string]any)
	outChanged, _ := jsonInt(guardOut["changed_pixels"])
	actualWrites, _ := previewRes["actual_write_ids"].([]any)
	if !reflect.DeepEqual(previewRes["base"], revMap) || len(actualWrites) != 1 || actualWrites[0] != markID || outChanged != 0 {
		return nil, errors.New("the preview does not match the constrained color request")
	}
	candRGBA, _, err := ReadRGBA(filepath.Join(previewDir, "preview.png"))
	if err != nil {
		return nil, err
	}
	ev, footprint, err := VerifyPreview(filepath.Join(previewDir, "observation.json"), original, candRGBA)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(ev.Base, revMap) || ev.CandidateDigest != previewRes["candidate_digest"] {
		return nil, errors.New("the preview observation does not identify the candidate")
	}
	candRGB := ComparisonRGB(candRGBA, bg, alphaMode)
	measured := MeasurePreviewFootprint(footprint, target, origRGB, candRGB)
	held := HeldOutError(heldOut, target, origRGB, candRGB)
	status := "no_measured_improvement"
	if held.Delta != nil && *held.Delta < 0 && measured.MeanRGBAbsoluteError.Delta != nil && *measured.MeanRGBAbsoluteError.Delta < 0 {
		status = "improved"
	}
	report["status"] = status
	report["held_out_rgb_absolute_error"] = held
	report["footprint"] = measured
	report["preview"] = ev
	report["pixel_guard"] = guard

	if probe != nil {
		candMask := SwatchMask(candRGB.Crop(probe.BoxXYXY), probe.SwatchRGB, probe.MaxChannelDelta)
		after, remaining, extra := SummarizeSwatchMasks(refMask, candMask, probe.BoxXYXY)
		swatchMap := report["swatch"].(map[string]any)
		swatchMap["candidate"] = after
		if status == "improved" && !SwatchImproves(beforeSwatch, after) {
			report["status"] = "no_swatch_improvement"
		}
		panels := []PreviewPanel{
			{"Reference", target}, {"Baseline", origRGB}, {"Draft", candRGB}, {"Swatch diff", candRGB},
		}
		info, err := WriteHotspotPreview(
			filepath.Join(opts.OutDir, "swatch-comparison.png"),
			probe.BoxXYXY, panels, 4,
			[]PanelMark{
				{Color: MustColor(ChangeColors["resolved"]), Box: probe.BoxXYXY, Mask: remaining},
				{Color: MustColor(ChangeColors["introduced"]), Box: probe.BoxXYXY, Mask: extra},
			},
		)
		if err != nil {
			return nil, err
		}
		swatchMap["preview"] = info
	}
	return report, nil
}
