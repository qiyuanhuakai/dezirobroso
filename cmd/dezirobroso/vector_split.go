package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"dezirobroso/internal/jointcap"
	"dezirobroso/internal/partinpaint"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func parseCutlinePoints(raw string) ([][2]float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	// Accept JSON file path, inline JSON [[x,y],...], or "x1,y1;x2,y2;...".
	if strings.HasPrefix(raw, "[") {
		var pts [][2]float64
		if err := json.Unmarshal([]byte(raw), &pts); err != nil {
			return nil, fmt.Errorf("E_SCHEMA: invalid -cutline JSON: %w", err)
		}
		return pts, nil
	}
	if strings.Contains(raw, ";") {
		var pts [][2]float64
		for _, pair := range strings.Split(raw, ";") {
			pair = strings.TrimSpace(pair)
			if pair == "" {
				continue
			}
			parts := strings.Split(pair, ",")
			if len(parts) != 2 {
				return nil, fmt.Errorf("E_SCHEMA: invalid -cutline point %q (expected x,y)", pair)
			}
			x, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
			y, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			if err1 != nil || err2 != nil {
				return nil, fmt.Errorf("E_SCHEMA: invalid -cutline coordinate %q", pair)
			}
			pts = append(pts, [2]float64{x, y})
		}
		return pts, nil
	}
	data, err := os.ReadFile(raw)
	if err != nil {
		return nil, fmt.Errorf("E_SCHEMA: read -cutline file: %w", err)
	}
	var pts [][2]float64
	if err := json.Unmarshal(data, &pts); err != nil {
		return nil, fmt.Errorf("E_SCHEMA: parse -cutline file: %w", err)
	}
	return pts, nil
}

func parseVectorPolygonsFile(raw string) ([]pilot.VectorPolygonRegion, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var data []byte
	if strings.HasPrefix(raw, "[") {
		data = []byte(raw)
	} else {
		var err error
		data, err = os.ReadFile(raw)
		if err != nil {
			return nil, fmt.Errorf("E_SCHEMA: read -polygons file: %w", err)
		}
	}
	var polys []pilot.VectorPolygonRegion
	if err := json.Unmarshal(data, &polys); err != nil {
		return nil, fmt.Errorf("E_SCHEMA: parse -polygons JSON: %w", err)
	}
	return polys, nil
}

func runVectorSplit(args []string) error {
	fs := flag.NewFlagSet("vector-split", flag.ContinueOnError)
	var projectPath, revID, layerID, partID, mode, clipMode, kind string
	var direction, occluder, cutlineRaw, polygonsRaw, namesRaw, groupID string
	var filterGroupsRaw, filterLayersRaw, batchFile, outJSON string
	var count, expandPx int
	var angleDeg, overlapPx, featherF, gapPx, cx, cy, radius float64
	var crease, keepSourceVisible, autoMode, commit, dryRun bool

	defCap := jointcap.DefaultOptions()
	defInp := partinpaint.DefaultOptions()

	fs.StringVar(&projectPath, "project", "", "directory workspace project (required)")
	fs.StringVar(&revID, "rev", "", "optional revision ID when dry-running")
	fs.StringVar(&layerID, "layer", "", "target vector layer ID or name")
	fs.StringVar(&partID, "part", "", "target motion part ID or name (alias of -layer)")
	fs.StringVar(&mode, "mode", "capsule", "split mode: capsule|strips|cutline|polygons|components|underpaint")
	fs.StringVar(&clipMode, "clip-mode", "auto", "clip mode: auto|mask|clip|boolean")
	fs.StringVar(&kind, "kind", string(defCap.Kind), "capsule joint kind: elbow|knee|wrist|shoulder|finger")
	fs.IntVar(&count, "count", 0, "strip/component count")
	fs.StringVar(&direction, "direction", "auto", "strip direction: auto|vertical|horizontal")
	fs.Float64Var(&angleDeg, "angle", 0, "optional strip rotation angle in degrees")
	fs.Float64Var(&overlapPx, "overlap", 0, "overlap between adjacent strips/cutline halves in px")
	fs.Float64Var(&featherF, "feather", -1, "mask feather radius in px (-1 = mode default)")
	fs.Float64Var(&gapPx, "gap", 2.0, "bounding-box gap threshold for components mode in px")
	fs.Float64Var(&cx, "cx", 0, "optional capsule joint center X in canvas px")
	fs.Float64Var(&cy, "cy", 0, "optional capsule joint center Y in canvas px")
	fs.Float64Var(&radius, "radius", 0, "optional capsule cap radius in px")
	fs.BoolVar(&crease, "crease", true, "generate pure-vector multiply crease layer for capsule splits")
	fs.StringVar(&occluder, "occluder", "", "occluder layer/part ID or name for underpaint mode")
	fs.IntVar(&expandPx, "expand", defInp.ExpandPx, "underpaint expansion distance in px")
	fs.StringVar(&cutlineRaw, "cutline", "", "cutline points JSON file, inline JSON, or 'x1,y1;x2,y2'")
	fs.StringVar(&polygonsRaw, "polygons", "", "polygon regions JSON file or inline JSON")
	fs.StringVar(&namesRaw, "names", "", "comma-separated child layer IDs/names")
	fs.StringVar(&groupID, "group", "", "optional target layer group ID override")
	fs.BoolVar(&keepSourceVisible, "keep-source-visible", false, "keep replaced source layer visible")
	fs.BoolVar(&autoMode, "auto", false, "automatically build semantic vector-split blueprint for the project")
	fs.StringVar(&filterGroupsRaw, "filter-groups", "", "comma-separated group IDs to restrict -auto")
	fs.StringVar(&filterLayersRaw, "filter-layers", "", "comma-separated layer IDs to restrict -auto")
	fs.StringVar(&batchFile, "batch", "", "JSON file containing []VectorSplitOptions")
	fs.BoolVar(&commit, "commit", false, "commit split revision into -project directory")
	fs.BoolVar(&dryRun, "dry-run", false, "plan and validate without writing a revision")
	fs.StringVar(&outJSON, "out-json", "", "optional output JSON report path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(projectPath) == "" {
		return errors.New("usage: vector-split -project DIR (-auto [-filter-groups G,...] [-filter-layers L,...] | -batch FILE.json | (-layer ID | -part ID) -mode capsule|strips|cutline|polygons|components|underpaint) [-clip-mode auto|mask|clip|boolean] [-commit] [-dry-run] [-out-json FILE.json]")
	}

	ctx := context.Background()
	rev, _, _, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}

	var items []pilot.VectorSplitOptions
	switch {
	case strings.TrimSpace(batchFile) != "":
		data, err := os.ReadFile(batchFile)
		if err != nil {
			return fmt.Errorf("E_SCHEMA: read -batch file: %w", err)
		}
		if err := json.Unmarshal(data, &items); err != nil {
			return fmt.Errorf("E_SCHEMA: parse -batch JSON: %w", err)
		}
	case autoMode:
		items = pilot.BuildAutoVectorSplitBatch(rev, parseCSVList(filterGroupsRaw), parseCSVList(filterLayersRaw))
		if len(items) == 0 {
			return printJSON(struct {
				Status  string `json:"status"`
				Project string `json:"project"`
				Items   int    `json:"items"`
				Message string `json:"message"`
			}{"ok", projectPath, 0, "no eligible unsplit vector layers found"})
		}
	default:
		target := strings.TrimSpace(layerID)
		if target == "" {
			target = strings.TrimSpace(partID)
		}
		if target == "" {
			return errors.New("E_SCHEMA: vector-split requires -layer/-part, -auto, or -batch")
		}
		cutPts, err := parseCutlinePoints(cutlineRaw)
		if err != nil {
			return err
		}
		polys, err := parseVectorPolygonsFile(polygonsRaw)
		if err != nil {
			return err
		}
		capOpts := defCap
		capOpts.Kind = jointcap.JointKind(strings.ToLower(strings.TrimSpace(kind)))
		capOpts.JointCenter = [2]float64{cx, cy}
		capOpts.AutoCenter = (cx == 0 && cy == 0)
		capOpts.RadiusPx = radius
		capOpts.GenerateCrease = crease
		inpOpts := defInp
		inpOpts.ExpandPx = expandPx

		var feather float32
		if featherF >= 0 {
			feather = float32(featherF)
		}
		items = []pilot.VectorSplitOptions{{
			Target:            target,
			Mode:              pilot.VectorSplitMode(strings.ToLower(strings.TrimSpace(mode))),
			ClipMode:          pilot.VectorClipMode(strings.ToLower(strings.TrimSpace(clipMode))),
			Capsule:           capOpts,
			Count:             count,
			Direction:         direction,
			AngleDeg:          angleDeg,
			OverlapPx:         overlapPx,
			FeatherPx:         feather,
			GapPx:             gapPx,
			Cutline:           cutPts,
			Polygons:          polys,
			Names:             parseCSVList(namesRaw),
			OccluderTarget:    strings.TrimSpace(occluder),
			Inpaint:           inpOpts,
			GroupID:           strings.TrimSpace(groupID),
			KeepSourceVisible: keepSourceVisible,
		}}
	}

	if commit && !isDir {
		return errors.New("E_SCHEMA: vector-split -commit requires a directory workspace project")
	}

	var report any
	if isDir && (commit || dryRun) {
		rep, err := workspace.CommitVectorSplitBatch(ctx, projectPath, items, workspace.VectorSplitCommitOptions{
			DryRun: dryRun || !commit,
		})
		if err != nil {
			return err
		}
		report = rep
	} else {
		var results []*pilot.VectorSplitResult
		for _, it := range items {
			res, err := pilot.PlanVectorSplit(ctx, rev, it)
			if err != nil {
				return err
			}
			results = append(results, res)
		}
		report = struct {
			Status    string                     `json:"status"`
			Project   string                     `json:"project"`
			AllVector bool                       `json:"all_vector"`
			Results   []*pilot.VectorSplitResult `json:"results"`
		}{"ok", projectPath, true, results}
	}

	if strings.TrimSpace(outJSON) != "" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(outJSON, data, 0644); err != nil {
			return err
		}
	}
	return printJSON(report)
}
