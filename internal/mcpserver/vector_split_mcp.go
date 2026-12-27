package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"dezirobroso/internal/jointcap"
	"dezirobroso/internal/partinpaint"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func optStringSliceFlexible(args map[string]any, key string) []string {
	raw, ok := args[key]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		parts := strings.Split(v, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	default:
		return nil
	}
}

func (s *Server) handleVectorSplit(args map[string]any) (map[string]any, error) {
	projArg, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	projPath, err := s.Workspace.Path(projArg)
	if err != nil {
		return nil, err
	}
	revArg, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	commit, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}
	dryRun, _, err := optBool(args, "dry_run", false)
	if err != nil {
		return nil, err
	}
	autoPlan, _, err := optBool(args, "auto_plan", false)
	if err != nil {
		return nil, err
	}

	_, snap, err := s.readProjectRevision(projPath, revArg)
	if err != nil {
		return nil, err
	}

	var items []pilot.VectorSplitOptions
	if rawBatch, ok := args["batch"]; ok && rawBatch != nil {
		b, merr := json.Marshal(rawBatch)
		if merr != nil {
			return nil, merr
		}
		if uerr := json.Unmarshal(b, &items); uerr != nil {
			return nil, uerr
		}
	} else if autoPlan {
		fg := optStringSliceFlexible(args, "filter_groups")
		fl := optStringSliceFlexible(args, "filter_layers")
		items = pilot.BuildAutoVectorSplitBatch(snap.Revision, fg, fl)
		if len(items) == 0 {
			return map[string]any{
				"status":     "ok",
				"project":    projPath,
				"all_vector": true,
				"items":      []any{},
				"message":    "no eligible unsplit vector layers found",
			}, nil
		}
	} else {
		target, _, _ := optString(args, "layer_id", "")
		if strings.TrimSpace(target) == "" {
			target, _, _ = optString(args, "part_id", "")
		}
		if strings.TrimSpace(target) == "" {
			return nil, errors.New("missing required \"layer_id\" or \"part_id\" (or set auto_plan=true / provide batch)")
		}
		splitMode, _, _ := optString(args, "split_mode", "capsule")
		clipMode, _, _ := optString(args, "clip_mode", "auto")
		kind, _, _ := optString(args, "kind", string(jointcap.JointElbow))
		count, _, _ := optInt(args, "count", 0)
		dir, _, _ := optString(args, "direction", "auto")
		overlap, _, _ := optFloat(args, "overlap_px", 0)
		feather, _, _ := optFloat(args, "feather_px", -1)
		gap, _, _ := optFloat(args, "gap_px", 2.0)
		cx, _, _ := optFloat(args, "center_x", 0)
		cy, _, _ := optFloat(args, "center_y", 0)
		radius, _, _ := optFloat(args, "radius_px", 0)
		genCrease, _, _ := optBool(args, "generate_crease", true)
		keepSrc, _, _ := optBool(args, "keep_source_visible", false)
		grp, _, _ := optString(args, "group", "")
		occ, _, _ := optString(args, "occluder_part_id", "")

		var cutline [][2]float64
		if rawCut, ok := args["cutline"]; ok && rawCut != nil {
			if b, merr := json.Marshal(rawCut); merr == nil {
				_ = json.Unmarshal(b, &cutline)
			}
		}
		var polys []pilot.VectorPolygonRegion
		if rawPolys, ok := args["polygons"]; ok && rawPolys != nil {
			if b, merr := json.Marshal(rawPolys); merr == nil {
				_ = json.Unmarshal(b, &polys)
			}
		}

		capOpts := jointcap.DefaultOptions()
		capOpts.Kind = jointcap.JointKind(strings.ToLower(strings.TrimSpace(kind)))
		capOpts.JointCenter = [2]float64{cx, cy}
		capOpts.AutoCenter = (cx == 0 && cy == 0)
		capOpts.RadiusPx = radius
		capOpts.GenerateCrease = genCrease

		var f32 float32
		if feather >= 0 {
			f32 = float32(feather)
		}
		items = []pilot.VectorSplitOptions{{
			Target:            target,
			Mode:              pilot.VectorSplitMode(strings.ToLower(strings.TrimSpace(splitMode))),
			ClipMode:          pilot.VectorClipMode(strings.ToLower(strings.TrimSpace(clipMode))),
			Capsule:           capOpts,
			Count:             count,
			Direction:         dir,
			OverlapPx:         overlap,
			FeatherPx:         f32,
			GapPx:             gap,
			Cutline:           cutline,
			Polygons:          polys,
			Names:             optStringSliceFlexible(args, "names"),
			OccluderTarget:    occ,
			Inpaint:           partinpaint.DefaultOptions(),
			GroupID:           grp,
			KeepSourceVisible: keepSrc,
		}}
	}

	rep, err := workspace.CommitVectorSplitBatch(context.Background(), projPath, items, workspace.VectorSplitCommitOptions{
		DryRun: dryRun || !commit,
	})
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(rep)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}
