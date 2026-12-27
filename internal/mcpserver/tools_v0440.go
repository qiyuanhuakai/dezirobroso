package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/handrig"
	"dezirobroso/internal/jellyeye"
	"dezirobroso/internal/jointcap"
	"dezirobroso/internal/outfitpacker"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/tieraudit"
	"dezirobroso/internal/vbridgermouth"
	"dezirobroso/internal/workspace"
)

// =========================================================================
// 11. v0.4.40 Commercial Rigging (6 tools)
// =========================================================================

func loadPNGAsNRGBAForMCP(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode PNG %q: %w", path, err)
	}
	if nrgba, ok := img.(*image.NRGBA); ok {
		return nrgba, nil
	}
	b := img.Bounds()
	dst := image.NewNRGBA(b)
	draw.Draw(dst, b, img, b.Min, draw.Src)
	return dst, nil
}

// ---------------------------------------------------------------------------
// Tool 68: workbench_build_hand_rig
// ---------------------------------------------------------------------------

func (s *Server) handleBuildHandRig(args map[string]any) (map[string]any, error) {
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
	side, _, err := optString(args, "side", "both")
	if err != nil {
		return nil, err
	}
	if !validateEnum(side, "left", "right", "both") {
		return nil, fmt.Errorf("Unsupported side: %q (expected left|right|both)", side)
	}
	def := handrig.DefaultOptions()
	includeFlip, _, err := optBool(args, "include_flip", def.IncludeFlip)
	if err != nil {
		return nil, err
	}
	socketZ, _, err := optFloat(args, "socket_z_sort", def.SocketZSort)
	if err != nil {
		return nil, err
	}
	maxCurl, _, err := optFloat(args, "max_curl_deg", def.MaxCurlDeg)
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

	hOpts := def
	hOpts.IncludeFlip = includeFlip
	hOpts.SocketZSort = socketZ
	hOpts.MaxCurlDeg = maxCurl

	outRig, plans, err := pilot.BuildHandRigForRevision(context.Background(), rev, rig, pilot.HandRigOptions{
		Side: side,
		Hand: hOpts,
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("hand-rig")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "hand-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	planPath := filepath.Join(outDir, "hand-rig-plans.json")
	if err := writeJSONFile(planPath, plans); err != nil {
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
		"side":          side,
		"plan_count":    len(plans),
		"rig_path":      rigPath,
		"plan_path":     planPath,
		"proposal_path": proposal["proposal_path"],
		"committed":     commit,
		"plans":         plans,
	}
	if commit && committed != nil {
		resp["commit"] = committed
	}
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 69: workbench_compile_vbridger_mouth
// ---------------------------------------------------------------------------

func (s *Server) handleCompileVBridgerMouth(args map[string]any) (map[string]any, error) {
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
	def := vbridgermouth.DefaultOptions()
	gridCols, _, err := optInt(args, "grid_cols", def.GridCols)
	if err != nil {
		return nil, err
	}
	gridRows, _, err := optInt(args, "grid_rows", def.GridRows)
	if err != nil {
		return nil, err
	}
	maxOpen, _, err := optFloat(args, "max_open_px", def.MaxOpenPx)
	if err != nil {
		return nil, err
	}
	enableVB, _, err := optBool(args, "enable_vbridger_axes", def.EnableVBridgerAxes)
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

	mOpts := def
	mOpts.GridCols = gridCols
	mOpts.GridRows = gridRows
	mOpts.MaxOpenPx = maxOpen
	mOpts.EnableVBridgerAxes = enableVB

	outRig, plan, err := pilot.CompileVBridgerMouthForRevision(context.Background(), rev, rig, pilot.VBridgerMouthOptions{
		Mouth: mOpts,
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("vbridger-mouth")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "vbridger-mouth-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	planPath := filepath.Join(outDir, "vbridger-mouth-plan.json")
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

// ---------------------------------------------------------------------------
// Tool 70: workbench_compile_jelly_eye
// ---------------------------------------------------------------------------

func (s *Server) handleCompileJellyEye(args map[string]any) (map[string]any, error) {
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
	def := jellyeye.DefaultOptions()
	waveLag, _, err := optFloat(args, "wave_phase_lag", def.WavePhaseLag)
	if err != nil {
		return nil, err
	}
	jellyFreq, _, err := optFloat(args, "jelly_frequency", def.JellyFrequency)
	if err != nil {
		return nil, err
	}
	jellyDamp, _, err := optFloat(args, "jelly_damping", def.JellyDamping)
	if err != nil {
		return nil, err
	}
	detune, _, err := optFloat(args, "highlight_detune", def.HighlightDetune)
	if err != nil {
		return nil, err
	}
	pendParent, _, err := optString(args, "pendulum_parent", "")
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

	eOpts := def
	eOpts.WavePhaseLag = waveLag
	eOpts.JellyFrequency = jellyFreq
	eOpts.JellyDamping = jellyDamp
	eOpts.HighlightDetune = detune

	outRig, plan, err := pilot.CompileJellyEyeForRevision(context.Background(), rev, rig, pilot.JellyEyeOptions{
		Eye:            eOpts,
		PendulumParent: pendParent,
	})
	if err != nil {
		return nil, err
	}

	outDir, err := s.Workspace.Output("jelly-eye")
	if err != nil {
		return nil, err
	}
	rigPath := filepath.Join(outDir, "jelly-eye-rig.json")
	if strings.TrimSpace(outRigArg) != "" {
		rigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(rigPath, outRig); err != nil {
		return nil, err
	}
	planPath := filepath.Join(outDir, "jelly-eye-plan.json")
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

// ---------------------------------------------------------------------------
// Tool 71: workbench_split_joint_capsule
// ---------------------------------------------------------------------------

func (s *Server) handleSplitJointCapsule(args map[string]any) (map[string]any, error) {
	inputPNG, _, err := optString(args, "input_png", "")
	if err != nil {
		return nil, err
	}
	project, _, err := optString(args, "project", "")
	if err != nil {
		return nil, err
	}
	revision, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	partID, _, err := optString(args, "part_id", "")
	if err != nil {
		return nil, err
	}
	hasIn := strings.TrimSpace(inputPNG) != ""
	hasProj := strings.TrimSpace(project) != ""
	if hasIn == hasProj {
		return nil, errors.New("supply exactly one of \"input_png\" or \"project\"")
	}

	def := jointcap.DefaultOptions()
	kind, _, err := optString(args, "kind", string(def.Kind))
	if err != nil {
		return nil, err
	}
	if !validateEnum(kind, "elbow", "knee", "wrist", "shoulder", "finger") {
		return nil, fmt.Errorf("Unsupported kind: %q (expected elbow|knee|wrist|shoulder|finger)", kind)
	}
	cx, _, err := optFloat(args, "center_x", 0)
	if err != nil {
		return nil, err
	}
	cy, _, err := optFloat(args, "center_y", 0)
	if err != nil {
		return nil, err
	}
	radius, _, err := optFloat(args, "radius_px", 0)
	if err != nil {
		return nil, err
	}
	overlap, _, err := optFloat(args, "overlap_ratio", def.OverlapRatio)
	if err != nil {
		return nil, err
	}
	bleed, _, err := optInt(args, "bleed_margin_px", def.BleedMarginPx)
	if err != nil {
		return nil, err
	}
	genCrease, _, err := optBool(args, "generate_crease", def.GenerateCrease)
	if err != nil {
		return nil, err
	}
	outDirArg, _, err := optString(args, "out_dir", "")
	if err != nil {
		return nil, err
	}

	capOpts := def
	capOpts.Kind = jointcap.JointKind(kind)
	capOpts.JointCenter = [2]float64{cx, cy}
	capOpts.AutoCenter = (cx == 0 && cy == 0)
	capOpts.RadiusPx = radius
	capOpts.OverlapRatio = overlap
	capOpts.BleedMarginPx = bleed
	capOpts.GenerateCrease = genCrease

	var res *jointcap.SplitResult
	var canvasRect image.Rectangle
	var resolvedPartID string
	var sourceLayerIDs []string
	var projPath string
	commit, _, err := optBool(args, "commit", false)
	if err != nil {
		return nil, err
	}
	keepSourceVisible, _, err := optBool(args, "keep_source_visible", false)
	if err != nil {
		return nil, err
	}
	groupID, _, err := optString(args, "group", "")
	if err != nil {
		return nil, err
	}
	if hasIn {
		inPath, pathErr := s.Workspace.Path(inputPNG)
		if pathErr != nil {
			return nil, pathErr
		}
		img, loadErr := loadPNGAsNRGBAForMCP(inPath)
		if loadErr != nil {
			return nil, loadErr
		}
		res, err = jointcap.SplitJointCapsule(img, capOpts)
		if err != nil {
			return nil, err
		}
	} else {
		if strings.TrimSpace(partID) == "" {
			return nil, errors.New("missing required parameter \"part_id\" when \"project\" is provided")
		}
		var pathErr error
		projPath, pathErr = s.Workspace.Path(project)
		if pathErr != nil {
			return nil, pathErr
		}
		_, snap, readErr := s.readProjectRevision(projPath, revision)
		if readErr != nil {
			return nil, readErr
		}
		res, canvasRect, resolvedPartID, sourceLayerIDs, err = pilot.SplitJointCapsuleOnRevisionWithBounds(context.Background(), snap.Revision, pilot.JointCapRigOptions{
			PartID:  partID,
			Capsule: capOpts,
		})
		if err != nil {
			return nil, err
		}
	}

	outDir, err := s.Workspace.Output("joint-cap")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(outDirArg) != "" {
		outDir, err = s.Workspace.Path(outDirArg)
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return nil, err
	}
	proxPath := filepath.Join(outDir, "proximal.png")
	distPath := filepath.Join(outDir, "distal.png")
	if err := writePNGArtifact(proxPath, res.Proximal); err != nil {
		return nil, err
	}
	if err := writePNGArtifact(distPath, res.Distal); err != nil {
		return nil, err
	}
	creasePath := ""
	if res.Crease != nil {
		creasePath = filepath.Join(outDir, "crease.png")
		if err := writePNGArtifact(creasePath, res.Crease); err != nil {
			return nil, err
		}
	}

	resp := map[string]any{
		"status":                  "ok",
		"kind":                    kind,
		"out_dir":                 outDir,
		"proximal_png":            proxPath,
		"distal_png":              distPath,
		"joint_center":            res.JointCenter,
		"axis_dir":                res.AxisDir,
		"radius_px":               res.RadiusPx,
		"limb_width_px":           res.LimbWidthPx,
		"overlap_ratio":           res.OverlapRatio,
		"max_rotation_tested_deg": res.MaxRotationTestedDeg,
		"zero_gap_verified":       res.ZeroGapVerified,
	}
	if creasePath != "" {
		resp["crease_png"] = creasePath
	}
	if commit && hasProj && projPath != "" {
		vectorMode, _, _ := optString(args, "vector_mode", "auto")
		vm := strings.ToLower(strings.TrimSpace(vectorMode))
		useVector := vm == "vector"
		if !useVector && vm != "raster" {
			if _, snap, rerr := s.readProjectRevision(projPath, revision); rerr == nil {
				if _, l, _, lerr := pilot.ResolveLayerOrMotionPart(snap.Revision, partID); lerr == nil && pilot.IsVectorLayer(l) {
					useVector = true
				}
			}
		}
		if useVector {
			vrep, verr := workspace.CommitVectorSplit(context.Background(), projPath, pilot.VectorSplitOptions{
				Target:            partID,
				Mode:              pilot.VectorSplitCapsule,
				ClipMode:          pilot.VectorClipMask,
				Capsule:           capOpts,
				GroupID:           groupID,
				KeepSourceVisible: keepSourceVisible,
			}, workspace.VectorSplitCommitOptions{
				Summary: fmt.Sprintf("joint-cap vector %s (%s)", partID, kind),
			})
			if verr != nil {
				return nil, verr
			}
			resp["vector_commit"] = vrep
		} else {
			stem := resolvedPartID
			if len(sourceLayerIDs) > 0 {
				stem = sourceLayerIDs[0]
			}
			pivot := [2]float32{
				float32(canvasRect.Min.X) + float32(res.JointCenter[0]),
				float32(canvasRect.Min.Y) + float32(res.JointCenter[1]),
			}
			specs := []workspace.SplitLayerSpec{
				{ID: stem + "_proximal", Name: stem + "_proximal", Image: res.Proximal, CanvasRect: canvasRect, Group: groupID, MotionPartID: stem + "_proximal"},
				{ID: stem + "_distal", Name: stem + "_distal", Image: res.Distal, CanvasRect: canvasRect, Group: groupID, MotionPartID: stem + "_distal", PivotXY: &pivot},
			}
			if res.Crease != nil {
				specs = append(specs, workspace.SplitLayerSpec{
					ID: stem + "_crease", Name: stem + "_crease", Image: res.Crease, CanvasRect: canvasRect,
					BlendMode: "multiply", Group: groupID, MotionPartID: stem + "_crease",
				})
			}
			commitRep, cerr := workspace.CommitSplitLayers(context.Background(), projPath, specs, workspace.CommitSplitOptions{
				Summary:           fmt.Sprintf("joint-cap %s (%s)", stem, kind),
				SourcePartID:      resolvedPartID,
				SourceLayerIDs:    sourceLayerIDs,
				HideSources:       !keepSourceVisible,
				GroupID:           groupID,
				CreateGroup:       groupID != "",
				UpdateMotionParts: true,
				UpdateRigPivots:   true,
			})
			if cerr != nil {
				return nil, cerr
			}
			resp["project_commit"] = commitRep
		}
	}
	reportPath := filepath.Join(outDir, "report.json")
	if err := writeJSONFile(reportPath, resp); err != nil {
		return nil, err
	}
	resp["report_json"] = reportPath
	return resp, nil
}

// ---------------------------------------------------------------------------
// Tool 72: workbench_pack_outfits
// ---------------------------------------------------------------------------

func (s *Server) handlePackOutfits(args map[string]any) (map[string]any, error) {
	inpArg, _, err := optString(args, "inp", "")
	if err != nil {
		return nil, err
	}
	outfitsRaw, _, err := optMapSlice(args, "outfits")
	if err != nil {
		return nil, err
	}
	hasINP := strings.TrimSpace(inpArg) != ""
	hasOutfits := len(outfitsRaw) > 0
	if hasINP == hasOutfits {
		return nil, errors.New("supply exactly one of \"inp\" or \"outfits\"")
	}

	def := outfitpacker.DefaultOptions()
	switchParam, _, err := optString(args, "switch_param_name", def.SwitchParamName)
	if err != nil {
		return nil, err
	}
	dedupHash, _, err := optBool(args, "deduplicate_by_hash", def.DeduplicateByHash)
	if err != nil {
		return nil, err
	}
	outJSONArg, _, err := optString(args, "out_json", "")
	if err != nil {
		return nil, err
	}

	pOpts := def
	pOpts.SwitchParamName = switchParam
	pOpts.DeduplicateByHash = dedupHash

	var report *outfitpacker.PackReport
	if hasINP {
		inpPath, pathErr := s.Workspace.Path(inpArg)
		if pathErr != nil {
			return nil, pathErr
		}
		report, err = pilot.PackOutfitsINP(inpPath, pOpts)
		if err != nil {
			return nil, err
		}
	} else {
		inputs := make([]pilot.OutfitRevisionInput, 0, len(outfitsRaw))
		for i, item := range outfitsRaw {
			name, _ := item["name"].(string)
			label, _ := item["label"].(string)
			projArg, _ := item["project"].(string)
			revArg, _ := item["revision"].(string)
			if strings.TrimSpace(projArg) == "" {
				return nil, fmt.Errorf("outfits[%d] missing required field \"project\"", i)
			}
			projPath, pathErr := s.Workspace.Path(projArg)
			if pathErr != nil {
				return nil, pathErr
			}
			_, snap, readErr := s.readProjectRevision(projPath, revArg)
			if readErr != nil {
				return nil, readErr
			}
			inputs = append(inputs, pilot.OutfitRevisionInput{
				Name:     strings.TrimSpace(name),
				Label:    strings.TrimSpace(label),
				Revision: snap.Revision,
			})
		}
		report, err = pilot.PackOutfitsForRevisions(context.Background(), inputs, pilot.OutfitPackOptions{Pack: pOpts})
		if err != nil {
			return nil, err
		}
	}

	outDir, err := s.Workspace.Output("outfit-packer")
	if err != nil {
		return nil, err
	}
	jsonPath := filepath.Join(outDir, "outfit-pack-report.json")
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
		"status":    "ok",
		"json_path": jsonPath,
		"report":    report,
	}, nil
}

// ---------------------------------------------------------------------------
// Tool 73: workbench_audit_commercial_tier
// ---------------------------------------------------------------------------

func (s *Server) handleAuditCommercialTier(args map[string]any) (map[string]any, error) {
	inpArg, _, err := optString(args, "inp", "")
	if err != nil {
		return nil, err
	}
	project, _, err := optString(args, "project", "")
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
	title, _, err := optString(args, "title", "")
	if err != nil {
		return nil, err
	}
	outJSONArg, _, err := optString(args, "out_json", "")
	if err != nil {
		return nil, err
	}
	outMDArg, _, err := optString(args, "out_md", "")
	if err != nil {
		return nil, err
	}

	hasINP := strings.TrimSpace(inpArg) != ""
	hasProj := strings.TrimSpace(project) != ""
	if hasINP == hasProj {
		return nil, errors.New("supply exactly one of \"inp\" or \"project\"")
	}

	var report *tieraudit.TierReport
	if hasINP {
		inpPath, pathErr := s.Workspace.Path(inpArg)
		if pathErr != nil {
			return nil, pathErr
		}
		report, err = pilot.AuditCommercialTierINP(inpPath)
		if err != nil {
			return nil, err
		}
	} else {
		projPath, pathErr := s.Workspace.Path(project)
		if pathErr != nil {
			return nil, pathErr
		}
		_, snap, readErr := s.readProjectRevision(projPath, revision)
		if readErr != nil {
			return nil, readErr
		}
		rev := snap.Revision
		var rig *pilot.InochiRig
		if strings.TrimSpace(rigArg) != "" || rev.Rig != nil {
			rig, err = s.loadRigForMCP(rigArg, rev)
			if err != nil {
				return nil, err
			}
		}
		report, err = pilot.AuditCommercialTierOnRevision(context.Background(), rev, rig, pilot.TierAuditOptions{
			Title: title,
		})
		if err != nil {
			return nil, err
		}
	}

	outDir, err := s.Workspace.Output("tier-audit")
	if err != nil {
		return nil, err
	}
	jsonPath := filepath.Join(outDir, "tier-audit.json")
	if strings.TrimSpace(outJSONArg) != "" {
		jsonPath, err = s.Workspace.Path(outJSONArg)
		if err != nil {
			return nil, err
		}
	}
	if err := writeJSONFile(jsonPath, report); err != nil {
		return nil, err
	}

	mdPath := filepath.Join(outDir, "tier-audit.md")
	if strings.TrimSpace(outMDArg) != "" {
		mdPath, err = s.Workspace.Path(outMDArg)
		if err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(mdPath), 0755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(mdPath, []byte(tieraudit.RenderMarkdownReport(report)), 0644); err != nil {
		return nil, err
	}

	return map[string]any{
		"status":        "ok",
		"grade":         report.Grade,
		"overall_score": report.OverallScore,
		"json_path":     jsonPath,
		"md_path":       mdPath,
		"report":        report,
	}, nil
}
