package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"dezirobroso/internal/foldshading"
	"dezirobroso/internal/physicspreset"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/ribbonmesh"
	"dezirobroso/internal/windtunnel"
)

// =========================================================================
// 10. v0.4.35 Hair/Cloth Ribbon Mesh, Physics Presets, Wind-Tunnel & Fold Shading (4 tools)
// =========================================================================

func resolvePartIDForMCP(raw string, rev pilot.Revision) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, mp := range rev.MotionParts {
		if mp.ID == raw {
			return mp.ID
		}
	}
	for _, mp := range rev.MotionParts {
		if mp.Name == raw {
			return mp.ID
		}
	}
	return raw
}

func resolvePartIDsForMCP(raws []string, rev pilot.Revision) []string {
	if len(raws) == 0 {
		return nil
	}
	out := make([]string, 0, len(raws))
	for _, r := range raws {
		if id := resolvePartIDForMCP(r, rev); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func resolvePartMapForMCP(in map[string]string, rev pilot.Revision) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[resolvePartIDForMCP(k, rev)] = resolvePartIDForMCP(v, rev)
	}
	return out
}

// ---------------------------------------------------------------------------
// Tool 64: workbench_generate_ribbon_mesh
// ---------------------------------------------------------------------------

func (s *Server) handleGenerateRibbonMesh(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	parts, _, err := optStringSlice(args, "parts")
	if err != nil {
		return nil, err
	}
	defMesh := ribbonmesh.DefaultOptions()
	segments, _, err := optInt(args, "spine_segments", defMesh.SpineSegments)
	if err != nil {
		return nil, err
	}
	cols, _, err := optInt(args, "cross_cols", defMesh.CrossCols)
	if err != nil {
		return nil, err
	}
	tipBias, _, err := optFloat(args, "tip_density_bias", defMesh.TipDensityBias)
	if err != nil {
		return nil, err
	}
	rootMode, _, err := optString(args, "root_mode", string(defMesh.RootMode))
	if err != nil {
		return nil, err
	}
	if !validateEnum(rootMode, "auto", "top", "bottom", "left", "right", "anchor") {
		return nil, fmt.Errorf("Unsupported root_mode: %q (expected auto|top|bottom|left|right|anchor)", rootMode)
	}
	attachSkeleton, _, err := optBool(args, "attach_skeleton", false)
	if err != nil {
		return nil, err
	}
	boneCount, _, err := optInt(args, "bone_count", defMesh.BoneCount)
	if err != nil {
		return nil, err
	}
	roleOverridesRaw, _, err := optStringMap(args, "role_overrides")
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	commit, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	head, snap, err := s.readProjectRevision(projPath, revision)
	if err != nil {
		return nil, err
	}
	rev := snap.Revision
	var rig *pilot.InochiRig
	if strings.TrimSpace(rigArg) != "" || rev.Rig != nil {
		rig, err = s.loadRigForMCP(rigArg, rev)
		if err != nil {
			return nil, err
		}
	}

	meshOpts := defMesh
	meshOpts.SpineSegments = segments
	meshOpts.CrossCols = cols
	meshOpts.TipDensityBias = tipBias
	meshOpts.RootMode = ribbonmesh.RootMode(rootMode)
	meshOpts.BoneCount = boneCount

	outRig, report, err := pilot.GenerateRibbonMeshForRig(context.Background(), rev, rig, pilot.RibbonMeshRigOptions{
		PartIDs:        resolvePartIDsForMCP(parts, rev),
		RoleOverrides:  expandRoleOverridesForRev(roleOverridesRaw, rev),
		Mesh:           meshOpts,
		AttachSkeleton: attachSkeleton,
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("ribbon-mesh")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "ribbon-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "ribbon-report.json")
	if err := writeJSONFile(reportPath, report); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":        "ok",
		"project":       projPath,
		"revision_id":   rev.ID,
		"rig_path":      rigPath,
		"report_path":   reportPath,
		"proposal_path": proposal["proposal_path"],
		"committed":     commit,
		"report":        report,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 65: workbench_apply_physics_preset
// ---------------------------------------------------------------------------

func (s *Server) handleApplyPhysicsPreset(args map[string]any) (map[string]any, error) {
	listOnly, _, err := optBool(args, "list_only", false)
	if err != nil {
		return nil, err
	}
	if listOnly {
		presets := physicspreset.ListPresets()
		return map[string]any{
			"status":  "ok",
			"count":   len(presets),
			"presets": presets,
		}, nil
	}
	project, _, err := optString(args, "project", "")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(project) == "" {
		return nil, errors.New("missing required parameter \"project\" (or set list_only=true)")
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	presetName, _, err := optString(args, "preset", "")
	if err != nil {
		return nil, err
	}
	parts, _, err := optStringSlice(args, "parts")
	if err != nil {
		return nil, err
	}
	stageCount, _, err := optInt(args, "stage_count", 0)
	if err != nil {
		return nil, err
	}
	detuneRatio, _, err := optFloat(args, "detune_ratio", 0)
	if err != nil {
		return nil, err
	}
	disableDetune, _, err := optBool(args, "disable_detune", false)
	if err != nil {
		return nil, err
	}
	gravityScale, _, err := optFloat(args, "gravity_scale", 0)
	if err != nil {
		return nil, err
	}
	frequencyScale, _, err := optFloat(args, "frequency_scale", 0)
	if err != nil {
		return nil, err
	}
	dampingScale, _, err := optFloat(args, "damping_scale", 0)
	if err != nil {
		return nil, err
	}
	gainScale, _, err := optFloat(args, "gain_scale", 0)
	if err != nil {
		return nil, err
	}
	roleOverridesRaw, _, err := optStringMap(args, "role_overrides")
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	commit, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	head, snap, err := s.readProjectRevision(projPath, revision)
	if err != nil {
		return nil, err
	}
	rev := snap.Revision
	var rig *pilot.InochiRig
	if strings.TrimSpace(rigArg) != "" || rev.Rig != nil {
		rig, err = s.loadRigForMCP(rigArg, rev)
		if err != nil {
			return nil, err
		}
	}

	outRig, plan, err := pilot.ApplyPhysicsPresetToRig(context.Background(), rev, rig, pilot.PhysicsPresetRigOptions{
		PartIDs:       resolvePartIDsForMCP(parts, rev),
		RoleOverrides: expandRoleOverridesForRev(roleOverridesRaw, rev),
		Preset:        strings.TrimSpace(presetName),
		Plan: physicspreset.PlanOptions{
			StageCount:     stageCount,
			DetuneRatio:    detuneRatio,
			DisableDetune:  disableDetune,
			GravityScale:   gravityScale,
			FrequencyScale: frequencyScale,
			DampingScale:   dampingScale,
			GainScale:      gainScale,
		},
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("physics-preset")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "physics-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	planPath := filepath.Join(outDir, "physics-plan.json")
	if err := writeJSONFile(planPath, plan); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":         "ok",
		"project":        projPath,
		"revision_id":    rev.ID,
		"preset":         plan.Preset.ID,
		"pendulum_count": len(plan.Pendulums),
		"chain_count":    len(plan.Chains),
		"detuned_pairs":  plan.DetunedPairs,
		"rig_path":       rigPath,
		"plan_path":      planPath,
		"proposal_path":  proposal["proposal_path"],
		"committed":      commit,
		"plan":           plan,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 66: workbench_run_wind_tunnel
// ---------------------------------------------------------------------------

func (s *Server) handleRunWindTunnel(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	impulse, _, err := optString(args, "impulse", string(windtunnel.ImpulseGustPulse))
	if err != nil {
		return nil, err
	}
	if !validateEnum(impulse, "head_flick_stop", "jump_land", "gust_pulse", "steady_breeze") {
		return nil, fmt.Errorf("Unsupported impulse: %q (expected head_flick_stop|jump_land|gust_pulse|steady_breeze)", impulse)
	}
	duration, _, err := optFloat(args, "duration_sec", 0)
	if err != nil {
		return nil, err
	}
	fps, _, err := optFloat(args, "fps", 0)
	if err != nil {
		return nil, err
	}
	amplitude, _, err := optFloat(args, "amplitude", 0)
	if err != nil {
		return nil, err
	}
	presetName, _, err := optString(args, "preset", "")
	if err != nil {
		return nil, err
	}
	parts, _, err := optStringSlice(args, "parts")
	if err != nil {
		return nil, err
	}
	roleOverridesRaw, _, err := optStringMap(args, "role_overrides")
	if err != nil {
		return nil, err
	}
	outSheetArg, _, err := optString(args, "out_sheet", "")
	if err != nil {
		return nil, err
	}
	outJSONArg, _, err := optString(args, "out_json", "")
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	_, snap, err := s.readProjectRevision(projPath, revision)
	if err != nil {
		return nil, err
	}
	rev := snap.Revision
	var rig *pilot.InochiRig
	if strings.TrimSpace(rigArg) != "" || rev.Rig != nil {
		rig, err = s.loadRigForMCP(rigArg, rev)
		if err != nil {
			return nil, err
		}
	}

	report, stripImg, err := pilot.RunWindTunnelOnRevision(context.Background(), rev, rig, pilot.WindTunnelRigOptions{
		Impulse:       windtunnel.ImpulseKind(impulse),
		DurationSec:   duration,
		FPS:           fps,
		Amplitude:     amplitude,
		Preset:        strings.TrimSpace(presetName),
		PartIDs:       resolvePartIDsForMCP(parts, rev),
		RoleOverrides: expandRoleOverridesForRev(roleOverridesRaw, rev),
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("wind-tunnel")
	if err != nil {
		return nil, err
	}
	sheetPath := filepath.Join(outDir, "wind-tunnel-"+impulse+".png")
	if strings.TrimSpace(outSheetArg) != "" {
		sheetPath, err = s.Workspace.Path(outSheetArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writePNGArtifact(sheetPath, stripImg); err != nil {
		return nil, err
	}
	jsonPath := filepath.Join(outDir, "wind-tunnel-"+impulse+".json")
	if strings.TrimSpace(outJSONArg) != "" {
		jsonPath, err = s.Workspace.Path(outJSONArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(jsonPath, report); err != nil {
		return nil, err
	}

	return map[string]any{
		"status":                      "ok",
		"project":                     projPath,
		"revision_id":                 rev.ID,
		"impulse":                     report.Impulse,
		"passed":                      report.Passed,
		"frame_count":                 report.FrameCount,
		"max_settling_time_sec":       report.MaxSettlingTimeSec,
		"max_rebound_count":           report.MaxReboundCount,
		"max_root_drift_px":           report.MaxRootDriftPx,
		"max_tip_bend_deg":            report.MaxTipBendDeg,
		"max_shoulder_penetration_px": report.MaxShoulderPenetrationPx,
		"findings":                    report.Findings,
		"parts":                       report.Parts,
		"sheet_path":                  sheetPath,
		"json_path":                   jsonPath,
		"report":                      report,
	}, nil
}

// ---------------------------------------------------------------------------
// Tool 67: workbench_compile_fold_shading
// ---------------------------------------------------------------------------

func (s *Server) handleCompileFoldShading(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	parts, _, err := optStringSlice(args, "parts")
	if err != nil {
		return nil, err
	}
	shadowMapRaw, _, err := optStringMap(args, "shadow_map")
	if err != nil {
		return nil, err
	}
	highlightMapRaw, _, err := optStringMap(args, "highlight_map")
	if err != nil {
		return nil, err
	}
	defShading := foldshading.DefaultOptions()
	shadowBase, _, err := optFloat(args, "shadow_base_opacity", defShading.ShadowBaseOpacity)
	if err != nil {
		return nil, err
	}
	shadowMax, _, err := optFloat(args, "shadow_max_opacity", defShading.ShadowMaxOpacity)
	if err != nil {
		return nil, err
	}
	highlightBlend, _, err := optString(args, "highlight_blend_mode", defShading.HighlightBlendMode)
	if err != nil {
		return nil, err
	}
	if !validateEnum(highlightBlend, "Screen", "AddGlow") {
		return nil, fmt.Errorf("Unsupported highlight_blend_mode: %q (expected Screen or AddGlow)", highlightBlend)
	}
	slideGain, _, err := optFloat(args, "highlight_slide_gain", defShading.HighlightSlideGain)
	if err != nil {
		return nil, err
	}
	maxSlide, _, err := optFloat(args, "max_slide_px", defShading.MaxSlidePx)
	if err != nil {
		return nil, err
	}
	roleOverridesRaw, _, err := optStringMap(args, "role_overrides")
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	commit, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(project)
	if err != nil {
		return nil, err
	}
	head, snap, err := s.readProjectRevision(projPath, revision)
	if err != nil {
		return nil, err
	}
	rev := snap.Revision
	rig, err := s.loadRigForMCP(rigArg, rev)
	if err != nil {
		return nil, err
	}

	shadingOpts := defShading
	shadingOpts.ShadowBaseOpacity = shadowBase
	shadingOpts.ShadowMaxOpacity = shadowMax
	shadingOpts.HighlightBlendMode = highlightBlend
	shadingOpts.HighlightSlideGain = slideGain
	shadingOpts.MaxSlidePx = maxSlide

	outRig, plan, err := pilot.CompileFoldShadingIntoRig(context.Background(), rev, rig, pilot.FoldShadingRigOptions{
		PartIDs:       resolvePartIDsForMCP(parts, rev),
		ShadowMap:     resolvePartMapForMCP(shadowMapRaw, rev),
		HighlightMap:  resolvePartMapForMCP(highlightMapRaw, rev),
		RoleOverrides: expandRoleOverridesForRev(roleOverridesRaw, rev),
		Shading:       shadingOpts,
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("fold-shading")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "fold-shading-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	planPath := filepath.Join(outDir, "fold-shading-plan.json")
	if err := writeJSONFile(planPath, plan); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":        "ok",
		"project":       projPath,
		"revision_id":   rev.ID,
		"rig_path":      rigPath,
		"plan_path":     planPath,
		"proposal_path": proposal["proposal_path"],
		"committed":     commit,
		"plan":          plan,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}
