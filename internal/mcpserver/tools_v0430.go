package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"dezirobroso/internal/castshadow"
	"dezirobroso/internal/headturn"
	"dezirobroso/internal/motionfx"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/prosody"
	"dezirobroso/internal/retarget"
)

// =========================================================================
// 8. v0.4.30 MotionFX, 2.5D Head-Turn, Cast Shadows, Prosody, Retarget & Collision2D (6 tools)
// =========================================================================

func expandRoleOverridesForRev(in map[string]string, rev pilot.Revision) map[string]string {
	if len(in) == 0 {
		return nil
	}
	nameToIDs := make(map[string][]string, len(rev.MotionParts))
	for _, mp := range rev.MotionParts {
		if mp.Name != "" {
			nameToIDs[mp.Name] = append(nameToIDs[mp.Name], mp.ID)
		}
	}
	out := make(map[string]string, len(in)*2)
	for k, v := range in {
		out[k] = v
		for _, pid := range nameToIDs[k] {
			out[pid] = v
		}
	}
	return out
}

func presetDynamicsForMCP(preset string) motionfx.DynamicsParams {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "snappy":
		return motionfx.PresetSnappy
	case "bouncy":
		return motionfx.PresetBouncy
	case "heavy":
		return motionfx.PresetHeavy
	case "anticipated":
		return motionfx.PresetAnticipated
	default:
		return motionfx.PresetHairSoft
	}
}

// ---------------------------------------------------------------------------
// Tool 52: workbench_apply_motion_fx
// ---------------------------------------------------------------------------

func (s *Server) handleApplyMotionFX(args map[string]any) (map[string]any, error) {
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
	preset, _, err := optString(args, "preset", "hair_soft")
	if err != nil {
		return nil, err
	}
	if !validateEnum(preset, "snappy", "bouncy", "heavy", "anticipated", "hair_soft") {
		return nil, fmt.Errorf("Unsupported motionfx preset: %q", preset)
	}
	fVal, hasF, err := optFloat(args, "f", 0)
	if err != nil {
		return nil, err
	}
	zetaVal, hasZeta, err := optFloat(args, "zeta", 0)
	if err != nil {
		return nil, err
	}
	rVal, hasR, err := optFloat(args, "r", 0)
	if err != nil {
		return nil, err
	}
	delaySec, _, err := optFloat(args, "overlap_delay_sec", 0)
	if err != nil {
		return nil, err
	}
	gain, _, err := optFloat(args, "overlap_gain", 1.12)
	if err != nil {
		return nil, err
	}
	fps, _, err := optFloat(args, "fps", 0)
	if err != nil {
		return nil, err
	}
	anims, _, err := optStringSlice(args, "animations")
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

	opts := pilot.MotionFXRigOptions{
		Preset:          preset,
		OverlapDelaySec: delaySec,
		OverlapGain:     gain,
		AnimationFilter: anims,
		FPS:             fps,
	}
	if hasF || hasZeta || hasR {
		dyn := presetDynamicsForMCP(preset)
		if hasF {
			dyn.F = fVal
		}
		if hasZeta {
			dyn.Zeta = zetaVal
		}
		if hasR {
			dyn.R = rVal
		}
		opts.Dynamics = &dyn
	}

	outRig, report, err := pilot.ApplyMotionFXToRig(rig, opts)
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("motion-fx")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "motionfx-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "motionfx-report.json")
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
// Tool 53: workbench_synthesize_head_turn
// ---------------------------------------------------------------------------

func (s *Server) handleSynthesizeHeadTurn(args map[string]any) (map[string]any, error) {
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
	maxYaw, _, err := optFloat(args, "max_yaw_deg", 35)
	if err != nil {
		return nil, err
	}
	maxPitch, _, err := optFloat(args, "max_pitch_deg", 25)
	if err != nil {
		return nil, err
	}
	maxRoll, _, err := optFloat(args, "max_roll_deg", 15)
	if err != nil {
		return nil, err
	}
	perspDist, _, err := optFloat(args, "perspective_dist", 6)
	if err != nil {
		return nil, err
	}
	gridCols, _, err := optInt(args, "grid_cols", 3)
	if err != nil {
		return nil, err
	}
	gridRows, _, err := optInt(args, "grid_rows", 3)
	if err != nil {
		return nil, err
	}
	includeRoll, _, err := optBool(args, "include_roll", false)
	if err != nil {
		return nil, err
	}
	paramName2D, _, err := optString(args, "param_name_2d", "Head::YawPitch")
	if err != nil {
		return nil, err
	}
	zSortParamName, _, err := optString(args, "zsort_param_name", "Head::Yaw")
	if err != nil {
		return nil, err
	}
	roleOverridesRaw, _, err := optStringMap(args, "role_overrides")
	if err != nil {
		return nil, err
	}
	refPosesMaps, hasRefPoses, err := optMapSlice(args, "reference_poses")
	if err != nil {
		return nil, err
	}
	var refPoses []headturn.ReferencePose
	if hasRefPoses && len(refPosesMaps) > 0 {
		raw, err := json.Marshal(refPosesMaps)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &refPoses); err != nil {
			return nil, fmt.Errorf("Invalid reference_poses: %w", err)
		}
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

	opts := pilot.HeadTurnRigOptions{
		MaxYawDeg:       maxYaw,
		MaxPitchDeg:     maxPitch,
		MaxRollDeg:      maxRoll,
		PerspectiveDist: perspDist,
		GridCols:        gridCols,
		GridRows:        gridRows,
		IncludeRoll:     includeRoll,
		ParamName2D:     paramName2D,
		ZSortParamName:  zSortParamName,
		RoleOverrides:   expandRoleOverridesForRev(roleOverridesRaw, rev),
		ReferencePoses:  refPoses,
	}

	outRig, turnRes, err := pilot.SynthesizeHeadTurnRig(context.Background(), &rev, rig, opts)
	if err != nil {
		return nil, err
	}
	// Refresh rest_v1 registration because head-turn synthesis may attach new mesh grids.
	outRig.Rest = nil
	if bound, berr := rev.BindInochiRig(context.Background(), *outRig); berr == nil {
		outRig = bound
	}

	outDir, err := s.Workspace.Output("head-turn")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "headturn-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}

	zSortParts := make([]string, 0, len(turnRes.ZSortTracks))
	for pid := range turnRes.ZSortTracks {
		zSortParts = append(zSortParts, pid)
	}
	sort.Strings(zSortParts)

	summary := map[string]any{
		"grid_cols":        len(turnRes.YawKeys),
		"grid_rows":        len(turnRes.PitchKeys),
		"part_count":       len(turnRes.DeformGrids),
		"yaw_keys":         turnRes.YawKeys,
		"pitch_keys":       turnRes.PitchKeys,
		"zsort_parts":      zSortParts,
		"foreshorten":      turnRes.Foreshorten,
		"resolved_options": turnRes.ResolvedOptions,
	}
	reportPath := filepath.Join(outDir, "headturn-report.json")
	if err := writeJSONFile(reportPath, summary); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":           "ok",
		"project":          projPath,
		"revision_id":      rev.ID,
		"grid_cols":        len(turnRes.YawKeys),
		"grid_rows":        len(turnRes.PitchKeys),
		"part_count":       len(turnRes.DeformGrids),
		"zsort_parts":      zSortParts,
		"foreshorten":      turnRes.Foreshorten,
		"resolved_options": turnRes.ResolvedOptions,
		"rig_path":         rigPath,
		"report_path":      reportPath,
		"proposal_path":    proposal["proposal_path"],
		"committed":        commit,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 54: workbench_compile_cast_shadows
// ---------------------------------------------------------------------------

func (s *Server) handleCompileCastShadows(args map[string]any) (map[string]any, error) {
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
	autoShadows, _, err := optBool(args, "auto", true)
	if err != nil {
		return nil, err
	}
	rulesMaps, hasRules, err := optMapSlice(args, "rules")
	if err != nil {
		return nil, err
	}
	blurRadius, hasBlur, err := optInt(args, "blur_radius_px", -1)
	if err != nil {
		return nil, err
	}
	if hasBlur && blurRadius < 0 {
		return nil, errors.New("blur_radius_px must be >= 0")
	}
	opacity, hasOpacity, err := optFloat(args, "opacity", -1)
	if err != nil {
		return nil, err
	}
	if hasOpacity && (opacity < 0 || opacity > 1) {
		return nil, errors.New("opacity must be in [0, 1]")
	}
	lightX, _, err := optFloat(args, "light_x", 0)
	if err != nil {
		return nil, err
	}
	lightY, _, err := optFloat(args, "light_y", 0)
	if err != nil {
		return nil, err
	}
	preview, _, err := optBool(args, "preview", true)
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
	} else {
		rig = &pilot.InochiRig{}
	}

	rig.AutoCastShadows = autoShadows

	var explicitCastRules []castshadow.CastRule
	if hasRules && len(rulesMaps) > 0 {
		raw, err := json.Marshal(rulesMaps)
		if err != nil {
			return nil, err
		}
		var rigRules []pilot.InochiCastShadowRule
		if err := json.Unmarshal(raw, &rigRules); err != nil {
			return nil, fmt.Errorf("Invalid cast shadow rules: %w", err)
		}
		explicitCastRules = make([]castshadow.CastRule, len(rigRules))
		for i, rr := range rigRules {
			cr, err := rr.ToCastRule()
			if err != nil {
				return nil, err
			}
			explicitCastRules[i] = cr
		}
		rig.CastShadows = rigRules
	}

	ctx := context.Background()
	previewImg, appliedRules, err := pilot.PreviewCastShadows(ctx, &rev, rig, explicitCastRules, [2]float64{lightX, lightY})
	if err != nil {
		return nil, err
	}

	if hasBlur || hasOpacity {
		for i := range appliedRules {
			if hasBlur {
				appliedRules[i].BlurRadiusPx = blurRadius
			}
			if hasOpacity {
				appliedRules[i].Opacity = opacity
			}
		}
		rigRules := make([]pilot.InochiCastShadowRule, len(appliedRules))
		for i, r := range appliedRules {
			rigRules[i] = pilot.InochiCastShadowRuleFromCastRule(r)
		}
		rig.CastShadows = rigRules
		if preview {
			previewImg, appliedRules, err = pilot.PreviewCastShadows(ctx, &rev, rig, appliedRules, [2]float64{lightX, lightY})
			if err != nil {
				return nil, err
			}
		}
	}

	outDir, err := s.Workspace.Output("cast-shadow")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "castshadow-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, rig); err != nil {
		return nil, err
	}

	var previewPath string
	var width, height int
	if preview && previewImg != nil {
		previewPath = filepath.Join(outDir, "cast-shadow-preview.png")
		if err := writePNGArtifact(previewPath, previewImg); err != nil {
			return nil, err
		}
		width = previewImg.Bounds().Dx()
		height = previewImg.Bounds().Dy()
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, rig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":            "ok",
		"project":           projPath,
		"revision_id":       rev.ID,
		"auto_cast_shadows": rig.AutoCastShadows,
		"rule_count":        len(appliedRules),
		"rules":             appliedRules,
		"light_shift":       []float64{lightX, lightY},
		"rig_path":          rigPath,
		"proposal_path":     proposal["proposal_path"],
		"committed":         commit,
	}
	if previewPath != "" {
		resp["preview_path"] = previewPath
		resp["width"] = width
		resp["height"] = height
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 55: workbench_choreograph_prosody
// ---------------------------------------------------------------------------

func (s *Server) handleChoreographProsody(args map[string]any) (map[string]any, error) {
	project, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	wavArg, err := reqString(args, "wav")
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
	animName, _, err := optString(args, "animation_name", "")
	if err != nil {
		return nil, err
	}
	mode, _, err := optString(args, "mode", prosody.ModeAuto)
	if err != nil {
		return nil, err
	}
	if !validateEnum(mode, prosody.ModeAuto, prosody.ModeSpeech, prosody.ModeMusic) {
		return nil, fmt.Errorf("Unsupported prosody mode: %q", mode)
	}
	fps, _, err := optFloat(args, "fps", 30)
	if err != nil {
		return nil, err
	}
	expressiveness, _, err := optFloat(args, "expressiveness", 1.0)
	if err != nil {
		return nil, err
	}
	seedInt, _, err := optInt(args, "seed", 1)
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
	wavPath, err := s.Workspace.Path(wavArg)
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

	var seed uint64
	if seedInt > 0 {
		seed = uint64(seedInt)
	}
	outRig, perf, err := pilot.ChoreographWAVIntoRig(wavPath, rig, animName, prosody.ChoreographOptions{
		Mode:           mode,
		FPS:            fps,
		Expressiveness: expressiveness,
		Seed:           seed,
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("prosody")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "prosody-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	perfPath := filepath.Join(outDir, "prosody-performance.json")
	if err := writeJSONFile(perfPath, perf); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commit)
	if err != nil {
		return nil, err
	}

	chNames := make([]string, 0, len(perf.Channels))
	for k := range perf.Channels {
		chNames = append(chNames, k)
	}
	sort.Strings(chNames)

	resolvedAnim := strings.TrimSpace(animName)
	if resolvedAnim == "" && len(outRig.Animations) > 0 {
		resolvedAnim = outRig.Animations[len(outRig.Animations)-1].Name
	}

	resp := map[string]any{
		"status":           "ok",
		"project":          projPath,
		"revision_id":      rev.ID,
		"wav":              wavPath,
		"animation_name":   resolvedAnim,
		"mode":             perf.Mode,
		"resolved_mode":    perf.ResolvedMode,
		"duration_sec":     perf.DurationSec,
		"fps":              perf.FPS,
		"estimated_bpm":    perf.EstimatedBPM,
		"music_confidence": perf.MusicConfidence,
		"channel_count":    len(chNames),
		"channels":         chNames,
		"rig_path":         rigPath,
		"performance_path": perfPath,
		"proposal_path":    proposal["proposal_path"],
		"committed":        commit,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 56: workbench_retarget_motion
// ---------------------------------------------------------------------------

func (s *Server) handleRetargetMotion(args map[string]any) (map[string]any, error) {
	listPresets, _, err := optBool(args, "list_presets", false)
	if err != nil {
		return nil, err
	}
	if listPresets {
		builtins := retarget.BuiltinPresets()
		names := make([]string, len(builtins))
		details := make([]map[string]any, len(builtins))
		for i, p := range builtins {
			names[i] = p.Name
			details[i] = map[string]any{
				"name":         p.Name,
				"duration":     p.Duration,
				"loop":         p.Loop,
				"bone_tracks":  len(p.BoneTracks),
				"ik_tracks":    len(p.IKTracks),
				"foot_locks":   len(p.FootLocks),
				"param_tracks": len(p.ParamTracks),
			}
		}
		return map[string]any{
			"status":  "ok",
			"presets": names,
			"details": details,
		}, nil
	}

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
	presetName, _, err := optString(args, "preset", "")
	if err != nil {
		return nil, err
	}
	irMap, hasIRMap, err := optMap(args, "ir")
	if err != nil {
		return nil, err
	}
	irPathArg, hasIRPath, err := optString(args, "ir_path", "")
	if err != nil {
		return nil, err
	}
	sampleFPS, _, err := optFloat(args, "sample_fps", 30)
	if err != nil {
		return nil, err
	}
	enforceFootLocks, err := optBoolPtr(args, "enforce_foot_locks")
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

	sourceCount := 0
	if strings.TrimSpace(presetName) != "" {
		sourceCount++
	}
	if hasIRMap && len(irMap) > 0 {
		sourceCount++
	}
	if hasIRPath && strings.TrimSpace(irPathArg) != "" {
		sourceCount++
	}
	if sourceCount != 1 {
		return nil, errors.New("Provide exactly one of preset, ir, or ir_path (or set list_presets=true)")
	}

	var customIR *retarget.MotionClipIR
	if hasIRMap && len(irMap) > 0 {
		raw, err := json.Marshal(irMap)
		if err != nil {
			return nil, err
		}
		var ir retarget.MotionClipIR
		if err := json.Unmarshal(raw, &ir); err != nil {
			return nil, fmt.Errorf("Invalid ir object: %w", err)
		}
		customIR = &ir
	} else if hasIRPath && strings.TrimSpace(irPathArg) != "" {
		p, err := s.Workspace.Path(irPathArg)
		if err != nil {
			return nil, err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var ir retarget.MotionClipIR
		if err := json.Unmarshal(raw, &ir); err != nil {
			return nil, fmt.Errorf("Invalid ir_path JSON: %w", err)
		}
		customIR = &ir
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

	outRig, res, err := pilot.RetargetPresetIntoRig(&rev, rig, presetName, customIR, retarget.RetargetOptions{
		SampleFPS:        sampleFPS,
		EnforceFootLocks: enforceFootLocks,
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("retarget")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "retarget-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "retarget-report.json")
	if err := writeJSONFile(reportPath, res); err != nil {
		return nil, err
	}

	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commit)
	if err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":                "ok",
		"project":               projPath,
		"revision_id":           rev.ID,
		"clip_name":             res.Clip.Name,
		"mapped_roles":          res.MappedRoles,
		"unmapped_roles":        res.UnmappedRoles,
		"clamped_ik_count":      res.ClampedIKCount,
		"foot_lock_adjustments": res.FootLockAdjustments,
		"metrics":               res.Metrics,
		"rig_path":              rigPath,
		"report_path":           reportPath,
		"proposal_path":         proposal["proposal_path"],
		"committed":             commit,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 57: workbench_audit_collisions
// ---------------------------------------------------------------------------

func (s *Server) handleAuditCollisions(args map[string]any) (map[string]any, error) {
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
	clamp, _, err := optBool(args, "clamp", false)
	if err != nil {
		return nil, err
	}
	radiusPx, _, err := optFloat(args, "particle_radius_px", 4.0)
	if err != nil {
		return nil, err
	}
	swingDeg, _, err := optFloat(args, "default_swing_deg", 45.0)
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
	commit, hasCommit, err := optBool(args, "commit", false)
	if err != nil {
		return nil, err
	}
	if !hasCommit {
		commit = clamp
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

	outRig, report, err := pilot.AuditAndClampCollisions(context.Background(), &rev, rig, pilot.CollisionAuditOptions{
		Clamp:            clamp,
		RoleOverrides:    expandRoleOverridesForRev(roleOverridesRaw, rev),
		ParticleRadiusPx: radiusPx,
		DefaultSwingDeg:  swingDeg,
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("collision-audit")
	if err != nil {
		return nil, err
	}
	reportPath := filepath.Join(outDir, "collision-report.json")
	if err := writeJSONFile(reportPath, report); err != nil {
		return nil, err
	}

	resp := map[string]any{
		"status":      "ok",
		"project":     projPath,
		"revision_id": rev.ID,
		"clamp":       clamp,
		"report_path": reportPath,
		"report":      report,
		"committed":   false,
	}

	if clamp || commit || strings.TrimSpace(outRigArg) != "" {
		rigPath := filepath.Join(outDir, "collision-clamped-rig.json")
		if strings.TrimSpace(outRigArg) != "" {
			rigPath, err = s.Workspace.Path(outRigArg)
			if err != nil {
				return nil, err
			}
		}
		if err := writeJSONFile(rigPath, outRig); err != nil {
			return nil, err
		}
		resp["rig_path"] = rigPath

		if clamp || commit {
			proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commit)
			if err != nil {
				return nil, err
			}
			resp["proposal_path"] = proposal["proposal_path"]
			resp["committed"] = commit
			if commit && committed != nil {
				resp["commit"] = committed
			}
		}
	}

	return resp, nil
}
