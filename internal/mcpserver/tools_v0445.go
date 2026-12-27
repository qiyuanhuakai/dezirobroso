package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dezirobroso/internal/cornersynth"
	"dezirobroso/internal/gripkit"
	"dezirobroso/internal/legik"
	"dezirobroso/internal/outfitpacker"
	"dezirobroso/internal/partinpaint"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/propik"
	"dezirobroso/internal/rigmirror"
	"dezirobroso/internal/rigreview"
	"dezirobroso/internal/skeleton"
	"dezirobroso/internal/sleevesolve"
	"dezirobroso/internal/workspace"
)

func loadPNGNRGBA(path string) (*image.NRGBA, error) {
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

func savePNGNRGBA(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

// ---------------------------------------------------------------------------
// Consolidated Core & Ref/Layer Prep Dispatchers
// ---------------------------------------------------------------------------

func (s *Server) handleInitConsolidated(args map[string]any) (map[string]any, error) {
	mode, _, err := optString(args, "mode", "")
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(mode, "reference_ink") {
		return s.handleInitReferenceInk(args)
	}
	return s.handleInit(args)
}

func (s *Server) handlePreviewEditConsolidated(args map[string]any) (map[string]any, error) {
	dryRun, _, err := optBool(args, "dry_run", false)
	if err != nil {
		return nil, err
	}
	if dryRun {
		return s.handlePlanEdit(args)
	}
	return s.handlePreviewEdit(args)
}

func (s *Server) handleRefAuditConsolidated(args map[string]any) (map[string]any, error) {
	mode, _, err := optString(args, "mode", "fast")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "fast":
		return s.handleRefAudit(args)
	case "likeness":
		return s.handleReviewLikeness(args)
	case "proposal":
		return s.handleDiagnoseReference(args)
	case "region":
		return s.handleDiagnoseRegion(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_ref_audit mode %q (expected fast|likeness|proposal|region)", mode)
	}
}

func (s *Server) handleORAConsolidated(args map[string]any) (map[string]any, error) {
	action, _, err := optString(args, "action", "inspect")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "", "inspect":
		return s.handleInspectORA(args)
	case "split":
		return s.handleSplitORALayer(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_ora action %q (expected inspect|split)", action)
	}
}

// ---------------------------------------------------------------------------
// Consolidated Inochi Core Dispatchers
// ---------------------------------------------------------------------------

func (s *Server) handleRenderInochiConsolidated(args map[string]any) (map[string]any, error) {
	postfx, hasPostFX, err := optBool(args, "postfx", false)
	if err != nil {
		return nil, err
	}
	_, hasZSort, err := optMap(args, "zsort_overrides")
	if err != nil {
		return nil, err
	}
	if (hasPostFX && postfx) || hasZSort {
		return s.handleRenderDZI6PostFX(args)
	}
	return s.handleRenderInochi(args)
}

func (s *Server) handleAutoRigInochiConsolidated(args map[string]any) (map[string]any, error) {
	tier, _, err := optString(args, "tier", "")
	if err != nil {
		return nil, err
	}
	normTier := strings.ToLower(strings.TrimSpace(tier))
	projArg, _, err := optString(args, "project", "")
	if err != nil {
		return nil, err
	}
	if normTier != "" && normTier != "standard" && strings.TrimSpace(projArg) != "" {
		revArg, _, err := optString(args, "revision", "")
		if err != nil {
			return nil, err
		}
		commitRig, _, err := optBool(args, "commit", true)
		if err != nil {
			return nil, err
		}
		projPath, err := s.Workspace.Path(projArg)
		if err != nil {
			return nil, err
		}
		head, snap, err := s.readProjectRevision(projPath, revArg)
		if err != nil {
			return nil, err
		}
		outRig, tierReport, err := pilot.AutoRigTiered(context.Background(), snap.Revision, pilot.TieredAutoRigOptions{
			Tier: normTier,
		})
		if err != nil {
			return nil, err
		}
		proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commitRig)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"status":          "ok",
			"mode":            "project_auto_rig_tiered",
			"project":         projPath,
			"revision_id":     snap.Revision.ID,
			"tier":            normTier,
			"tier_report":     tierReport,
			"parameter_count": len(outRig.Parameters),
			"pendulum_count":  len(outRig.Pendulums),
			"committed":       commitRig,
			"proposal":        proposal,
			"receipt":         committed,
		}, nil
	}
	return s.handleAutoRigInochi(args)
}

// ---------------------------------------------------------------------------
// Consolidated Live2D Compilers Dispatchers
// ---------------------------------------------------------------------------

func (s *Server) handleMeshTool(args map[string]any) (map[string]any, error) {
	mode, err := reqString(args, "mode")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ribbon":
		return s.handleGenerateRibbonMesh(args)
	case "adaptive":
		return s.handleAdaptiveRemesh(args)
	case "arap", "bleed":
		return s.handleOptimizeMesh(args)
	case "correspondent":
		return s.handleBuildCorrespondentMesh(args)
	case "auto_weights":
		return s.handleAutoWeightsMesh(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_mesh_tool mode %q (expected ribbon|adaptive|arap|bleed|correspondent|auto_weights)", mode)
	}
}

func (s *Server) handleTurnaroundConsolidated(args map[string]any) (map[string]any, error) {
	action, _, err := optString(args, "action", "compile")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "", "compile":
		return s.handleCompileTurnaround(args)
	case "side_guide":
		return s.handleGenerateSideGuide(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_compile_turnaround action %q (expected compile|side_guide)", action)
	}
}

func (s *Server) handleCompileShading(args map[string]any) (map[string]any, error) {
	mode, err := reqString(args, "mode")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "normal_map":
		sub := copyMap(args)
		if nm, ok := sub["normal_mode"]; ok {
			sub["mode"] = nm
		} else {
			sub["mode"] = "composite"
		}
		return s.handleGenerateNormalMap(sub)
	case "cast_shadow":
		return s.handleCompileCastShadows(args)
	case "fold_shading":
		return s.handleCompileFoldShading(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_compile_shading mode %q (expected normal_map|cast_shadow|fold_shading)", mode)
	}
}

func (s *Server) handleCompileRigPart(args map[string]any) (map[string]any, error) {
	partType, err := reqString(args, "part_type")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(partType)) {
	case "hand":
		return s.handleBuildHandRig(args)
	case "vbridger_mouth":
		return s.handleCompileVBridgerMouth(args)
	case "jelly_eye":
		return s.handleCompileJellyEye(args)
	case "joint_capsule":
		return s.handleSplitJointCapsule(args)
	case "vector_split":
		return s.handleVectorSplit(args)
	case "grip_kit":
		return s.handleBuildGripKit(args)
	case "prop_ik":
		return s.handleSolvePropIK(args)
	case "leg_ik":
		return s.handleSolveLegIK(args)
	case "fullbody_ik":
		return s.handleSolveFullBodyIK(args)
	case "sleeve_map":
		return s.handleSolveSleeveMAP(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_compile_rig_part part_type %q (expected hand|vbridger_mouth|jelly_eye|joint_capsule|vector_split|grip_kit|prop_ik|leg_ik|fullbody_ik|sleeve_map)", partType)
	}
}

func (s *Server) handleBuildGripKit(args map[string]any) (map[string]any, error) {
	if slicePaintedArg, _, err := optString(args, "slice_painted", ""); err != nil {
		return nil, err
	} else if strings.TrimSpace(slicePaintedArg) != "" {
		inPath, err := s.Workspace.Path(slicePaintedArg)
		if err != nil {
			return nil, err
		}
		sliceModeStr, _, err := optString(args, "slice_mode", string(gripkit.SliceGamepadBack))
		if err != nil {
			return nil, err
		}
		sliceOutArg, _, err := optString(args, "slice_out_dir", "")
		if err != nil {
			return nil, err
		}
		sliceBoardArg, _, err := optString(args, "slice_board", "")
		if err != nil {
			return nil, err
		}
		f, err := os.Open(inPath)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		img, _, err := image.Decode(f)
		if err != nil {
			return nil, fmt.Errorf("decode %q: %w", inPath, err)
		}
		kit, err := gripkit.SlicePropHandKit(img, gripkit.SliceOptions{
			Mode: gripkit.SliceMode(strings.ToLower(strings.TrimSpace(sliceModeStr))),
		})
		if err != nil {
			return nil, err
		}
		files := map[string]string{}
		if strings.TrimSpace(sliceOutArg) != "" {
			outDir, err := s.Workspace.Path(sliceOutArg)
			if err != nil {
				return nil, err
			}
			pairs := []struct {
				k, n string
				im   *image.NRGBA
			}{
				{"cutout", "cutout.png", kit.Cutout},
				{"hand_back", "hand_back.png", kit.HandBack},
				{"prop_body", "prop_body.png", kit.PropBody},
				{"hand_front", "hand_front.png", kit.HandFront},
				{"hand_front_l", "hand_front_L.png", kit.HandFrontL},
				{"hand_front_r", "hand_front_R.png", kit.HandFrontR},
				{"composite_verify", "composite_verify.png", kit.CompositeVerify},
			}
			for _, pr := range pairs {
				if pr.im == nil {
					continue
				}
				fp := filepath.Join(outDir, pr.n)
				if err := savePNGNRGBA(fp, pr.im); err != nil {
					return nil, err
				}
				files[pr.k] = fp
			}
		}
		if strings.TrimSpace(sliceBoardArg) != "" {
			boardPath, err := s.Workspace.Path(sliceBoardArg)
			if err != nil {
				return nil, err
			}
			board := gripkit.ComposeSliceVerifyBoard("PROPRIG SLICE: "+sliceModeStr, kit.Cutout, kit.HandBack, kit.PropBody, kit.HandFront, kit.CompositeVerify)
			if err := savePNGNRGBA(boardPath, board); err != nil {
				return nil, err
			}
			files["slice_board"] = boardPath
		}
		resp := map[string]any{
			"status":  "ok",
			"metrics": kit.Metrics,
			"files":   files,
		}
		if projArg, _, err := optString(args, "project", ""); err != nil {
			return nil, err
		} else if strings.TrimSpace(projArg) != "" {
			commit, _, err := optBool(args, "commit", false)
			if err != nil {
				return nil, err
			}
			if commit {
				projPath, err := s.Workspace.Path(projArg)
				if err != nil {
					return nil, err
				}
				_, snap, err := s.readProjectRevision(projPath, "")
				if err != nil {
					return nil, err
				}
				canvasRect := image.Rect(0, 0, kit.Cutout.Bounds().Dx(), kit.Cutout.Bounds().Dy())
				if rectStr, _, rerr := optString(args, "canvas_rect", ""); rerr == nil && strings.TrimSpace(rectStr) != "" {
					nums := strings.Split(rectStr, ",")
					if len(nums) != 4 {
						return nil, errors.New("canvas_rect must be X,Y,W,H")
					}
					var vals [4]int
					for i, sv := range nums {
						n, perr := strconv.Atoi(strings.TrimSpace(sv))
						if perr != nil || (i >= 2 && n <= 0) {
							return nil, fmt.Errorf("invalid canvas_rect %q", rectStr)
						}
						vals[i] = n
					}
					canvasRect = image.Rect(vals[0], vals[1], vals[0]+vals[2], vals[1]+vals[3])
				} else if anchorPart, _, aerr := optString(args, "anchor_part", ""); aerr == nil && strings.TrimSpace(anchorPart) != "" {
					r, _, berr := pilot.ResolveLayerOrPartBounds(context.Background(), snap.Revision, anchorPart)
					if berr != nil {
						return nil, berr
					}
					canvasRect = r
				}
				pfx, _, _ := optString(args, "slice_prefix", "")
				if strings.TrimSpace(pfx) == "" {
					pfx = "prop_grip_" + strings.ToLower(strings.TrimSpace(sliceModeStr))
				}
				grp, _, _ := optString(args, "group", "")
				alt, _, _ := optBool(args, "alternate", true)
				var specs []workspace.SplitLayerSpec
				addSpec := func(suffix string, im *image.NRGBA) {
					if im == nil {
						return
					}
					id := pfx + "_" + suffix
					specs = append(specs, workspace.SplitLayerSpec{
						ID: id, Name: id, Image: im, CanvasRect: canvasRect,
						Alternate: alt, Group: grp, MotionPartID: id,
					})
				}
				addSpec("hand_back", kit.HandBack)
				addSpec("prop_body", kit.PropBody)
				if kit.HandFrontL != nil || kit.HandFrontR != nil {
					addSpec("hand_front_L", kit.HandFrontL)
					addSpec("hand_front_R", kit.HandFrontR)
				} else {
					addSpec("hand_front", kit.HandFront)
				}
				commitRep, cerr := workspace.CommitSplitLayers(context.Background(), projPath, specs, workspace.CommitSplitOptions{
					Summary:           fmt.Sprintf("grip-kit slice-painted (%s)", sliceModeStr),
					GroupID:           grp,
					CreateGroup:       grp != "",
					UpdateMotionParts: true,
				})
				if cerr != nil {
					return nil, cerr
				}
				resp["project_commit"] = commitRep
			}
		}
		return resp, nil
	}
	if listGrasps, _, err := optBool(args, "list_grasps", false); err != nil {
		return nil, err
	} else if listGrasps {
		return map[string]any{
			"status": "ok",
			"grasps": gripkit.ListGraspArchetypes(),
		}, nil
	}
	opts := gripkit.DefaultOptions()
	if p, _, err := optString(args, "param_name", ""); err == nil && strings.TrimSpace(p) != "" {
		opts.ParamName = p
	} else if p, _, err := optString(args, "param", ""); err == nil && strings.TrimSpace(p) != "" {
		opts.ParamName = p
	}
	if p, _, err := optString(args, "prop_node", ""); err == nil && strings.TrimSpace(p) != "" {
		opts.PropNode = p
	} else if p, _, err := optString(args, "prop", ""); err == nil && strings.TrimSpace(p) != "" {
		opts.PropNode = p
	}
	palmStr, _, err := optString(args, "palm_facing", "")
	if err != nil {
		return nil, err
	}
	palmFacing, ok := gripkit.NormalizePalmFacing(palmStr)
	if !ok {
		return nil, fmt.Errorf("unsupported palm_facing %q", palmStr)
	}
	propFaceStr, _, err := optString(args, "prop_facing", "")
	if err != nil {
		return nil, err
	}
	propFacing, ok := gripkit.NormalizePropFacing(propFaceStr)
	if !ok {
		return nil, fmt.Errorf("unsupported prop_facing %q", propFaceStr)
	}
	showTopo, _, err := optBool(args, "topology", false)
	if err != nil {
		return nil, err
	}
	showBP, _, err := optBool(args, "prop_rig_blueprint", false)
	if err != nil {
		return nil, err
	}
	injectPropRig, _, err := optBool(args, "inject_prop_rig", false)
	if err != nil {
		return nil, err
	}
	var graspSpec *gripkit.GraspSpec
	if graspStr, _, err := optString(args, "grasp", ""); err != nil {
		return nil, err
	} else if g := strings.ToLower(strings.TrimSpace(graspStr)); g != "" {
		if g == "auto" {
			gs := gripkit.ResolvePropAffordance(opts.PropNode)
			graspSpec = &gs
		} else {
			gs, ok := gripkit.GetGraspSpec(gripkit.GraspKind(g))
			if !ok {
				return nil, fmt.Errorf("unsupported grasp archetype %q", graspStr)
			}
			graspSpec = &gs
		}
	} else if (showTopo || showBP || injectPropRig) && strings.TrimSpace(opts.PropNode) != "" {
		gs := gripkit.ResolvePropAffordance(opts.PropNode)
		graspSpec = &gs
	}

	var topoDoc *gripkit.BilateralGripTopology
	if showTopo {
		kind := gripkit.GraspOpenPresent
		if graspSpec != nil {
			kind = graspSpec.Kind
		}
		bi, err := gripkit.ResolveBilateralGripTopology(kind, palmFacing, propFacing)
		if err != nil {
			return nil, err
		}
		topoDoc = &bi
	}
	var blueprint *gripkit.PropRigBlueprint
	if showBP {
		kind := gripkit.GraspKind("")
		if graspSpec != nil {
			kind = graspSpec.Kind
		}
		bp, err := gripkit.BuildPropRigBlueprint(gripkit.PropRigOptions{
			PropNode:        opts.PropNode,
			Grasp:           kind,
			PalmFacing:      palmFacing,
			PropFacing:      propFacing,
			BindParam:       opts.ParamName,
			EnableDodgeMask: true,
		})
		if err != nil {
			return nil, err
		}
		blueprint = bp
	}

	inpArg, _, err := optString(args, "inp", "")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(inpArg) == "" {
		if !showTopo && !showBP {
			return nil, errors.New("grip_kit requires inp (or list_grasps/topology/prop_rig_blueprint)")
		}
		resp := map[string]any{"status": "ok"}
		if graspSpec != nil {
			resp["grasp_spec"] = graspSpec
		}
		if topoDoc != nil {
			resp["topology"] = topoDoc
		}
		if blueprint != nil {
			resp["prop_rig_blueprint"] = blueprint
		}
		return resp, nil
	}
	inPath, err := s.Workspace.Path(inpArg)
	if err != nil {
		return nil, err
	}
	outINP := ""
	if outArg, _, err := optString(args, "out_inp", ""); err != nil {
		return nil, err
	} else if strings.TrimSpace(outArg) != "" {
		outINP, err = s.Workspace.Path(outArg)
		if err != nil {
			return nil, err
		}
	}
	if sideStr, _, err := optString(args, "side", string(opts.Side)); err != nil {
		return nil, err
	} else {
		opts.Side = gripkit.Side(strings.ToLower(strings.TrimSpace(sideStr)))
	}
	if v, _, err := optBool(args, "fix_opacity", opts.AutoFixZeroOpacity); err != nil {
		return nil, err
	} else {
		opts.AutoFixZeroOpacity = v
	}
	if v, _, err := optBool(args, "lift_zsort", opts.AutoLiftWristZSort); err != nil {
		return nil, err
	} else {
		opts.AutoLiftWristZSort = v
	}
	if v, _, err := optBool(args, "fix_squash", opts.DisableFingerSquash); err != nil {
		return nil, err
	} else {
		opts.DisableFingerSquash = v
	}
	report, err := pilot.AuditAndFixGripKitINP(inPath, outINP, opts)
	if err != nil {
		return nil, err
	}
	var propRigReport *gripkit.PropRigReport
	if injectPropRig {
		srcPath := inPath
		if strings.TrimSpace(outINP) != "" {
			srcPath = outINP
		}
		srcBytes, err := os.ReadFile(srcPath)
		if err != nil {
			return nil, err
		}
		kind := gripkit.GraspKind("")
		if graspSpec != nil {
			kind = graspSpec.Kind
		}
		outBytes, pr, err := gripkit.InjectPropRigIntoINPBytes(srcBytes, gripkit.PropRigOptions{
			PropNode:        opts.PropNode,
			Grasp:           kind,
			PalmFacing:      palmFacing,
			PropFacing:      propFacing,
			BindParam:       opts.ParamName,
			EnableDodgeMask: true,
		})
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(outINP) != "" {
			if err := os.WriteFile(outINP, outBytes, 0o644); err != nil {
				return nil, err
			}
		}
		propRigReport = pr
	}
	resp := map[string]any{
		"status":  "ok",
		"out_inp": outINP,
		"report":  report,
	}
	if graspSpec != nil {
		resp["grasp_spec"] = graspSpec
	}
	if topoDoc != nil {
		resp["topology"] = topoDoc
	}
	if blueprint != nil {
		resp["prop_rig_blueprint"] = blueprint
	}
	if propRigReport != nil {
		resp["prop_rig_report"] = propRigReport
	}
	return resp, nil
}

func (s *Server) handleSolvePropIK(args map[string]any) (map[string]any, error) {
	inpArg, err := reqString(args, "inp")
	if err != nil {
		return nil, err
	}
	inPath, err := s.Workspace.Path(inpArg)
	if err != nil {
		return nil, err
	}
	propNode, _, err := optString(args, "prop_node", "")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(propNode) == "" {
		propNode, err = reqString(args, "prop")
		if err != nil {
			return nil, err
		}
	}
	outINP := ""
	if outArg, _, err := optString(args, "out_inp", ""); err != nil {
		return nil, err
	} else if strings.TrimSpace(outArg) != "" {
		outINP, err = s.Workspace.Path(outArg)
		if err != nil {
			return nil, err
		}
	}
	amp, _, err := optFloat(args, "amp", 1.0)
	if err != nil {
		return nil, err
	}
	if a2, hasA2, err := optFloat(args, "amplitude", amp); err == nil && hasA2 {
		amp = a2
	}
	var kfs []propik.Keyframe
	var mode propik.Mode
	if rawKFs, hasKFs, err := optMapSlice(args, "keyframes"); err != nil {
		return nil, err
	} else if hasKFs && len(rawKFs) > 0 {
		for _, item := range rawKFs {
			var kf propik.Keyframe
			b, err := json.Marshal(item)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(b, &kf); err != nil {
				return nil, err
			}
			kfs = append(kfs, kf)
		}
		mode = propik.ModeDualArm
	} else {
		preset, _, err := optString(args, "preset", "gamepad_play")
		if err != nil {
			return nil, err
		}
		kfs, mode, err = propik.PresetTrajectory(preset, amp)
		if err != nil {
			return nil, err
		}
	}
	if modeStr, hasMode, err := optString(args, "mode", ""); err != nil {
		return nil, err
	} else if hasMode && strings.TrimSpace(modeStr) != "" {
		mode = propik.Mode(strings.ToLower(strings.TrimSpace(modeStr)))
	}
	paramName, _, err := optString(args, "param_name", "")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(paramName) == "" {
		if p, _, err := optString(args, "param", ""); err == nil && strings.TrimSpace(p) != "" {
			paramName = p
		} else {
			paramName = "Prop::" + propNode
		}
	}
	fps, _, err := optFloat(args, "fps", propik.DefaultFPS)
	if err != nil {
		return nil, err
	}
	spec := propik.PropSpec{PropNode: propNode}
	if gl, hasGL, err := optFloatSlice(args, "grip_anchor_l"); err == nil && hasGL && len(gl) == 2 {
		spec.GripAnchorL = [2]float64{gl[0], gl[1]}
	}
	if gr, hasGR, err := optFloatSlice(args, "grip_anchor_r"); err == nil && hasGR && len(gr) == 2 {
		spec.GripAnchorR = [2]float64{gr[0], gr[1]}
	}
	report, err := pilot.BakePropIKINP(inPath, outINP, propik.SolveRequest{
		Mode:      mode,
		ParamName: paramName,
		FPS:       fps,
		Prop:      spec,
		Keyframes: kfs,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"status":  "ok",
		"out_inp": outINP,
		"report":  report,
	}, nil
}

func (s *Server) handleSolveLegIK(args map[string]any) (map[string]any, error) {
	jumpStyle, _, err := optString(args, "jump_style", "")
	if err != nil {
		return nil, err
	}
	outTimelineArg, _, err := optString(args, "out_timeline", "")
	if err != nil {
		return nil, err
	}
	outINP := ""
	if outArg, _, err := optString(args, "out_inp", ""); err != nil {
		return nil, err
	} else if strings.TrimSpace(outArg) != "" {
		outINP, err = s.Workspace.Path(outArg)
		if err != nil {
			return nil, err
		}
	}
	cOpts := legik.DefaultCrouchOptions()
	jOpts := legik.DefaultJumpOptions()
	hasJumpHeight := false
	if v, has, err := optFloat(args, "drop", cOpts.MaxDropPx); err == nil && has {
		cOpts.MaxDropPx = v
	}
	if v, has, err := optFloat(args, "max_drop_px", cOpts.MaxDropPx); err == nil && has {
		cOpts.MaxDropPx = v
	}
	if v, has, err := optFloat(args, "max_bow", cOpts.MaxBowRad); err == nil && has {
		cOpts.MaxBowRad = v
	}
	if v, has, err := optFloat(args, "max_bow_rad", cOpts.MaxBowRad); err == nil && has {
		cOpts.MaxBowRad = v
	}
	if v, _, err := optString(args, "crouch_param", cOpts.ParamName); err == nil && strings.TrimSpace(v) != "" {
		cOpts.ParamName = v
	}
	if v, has, err := optFloat(args, "jump_height", jOpts.JumpHeightPx); err == nil && has {
		jOpts.JumpHeightPx = v
		hasJumpHeight = true
	}
	if v, has, err := optFloat(args, "jump_height_px", jOpts.JumpHeightPx); err == nil && has {
		jOpts.JumpHeightPx = v
		hasJumpHeight = true
	}
	if v, _, err := optString(args, "jump_param", jOpts.ParamName); err == nil && strings.TrimSpace(v) != "" {
		jOpts.ParamName = v
	}
	if v, _, err := optString(args, "shadow_node", ""); err == nil && strings.TrimSpace(v) != "" {
		jOpts.GroundShadowNode = v
	}
	if v, _, err := optString(args, "ground_shadow_node", ""); err == nil && strings.TrimSpace(v) != "" {
		jOpts.GroundShadowNode = v
	}

	var ballisticTL *legik.BallisticTimeline
	outTimelinePath := ""
	if js := strings.ToLower(strings.TrimSpace(jumpStyle)); js != "" {
		validStyle := false
		for _, st := range legik.ListJumpStyles() {
			if string(st) == js {
				validStyle = true
				break
			}
		}
		if !validStyle {
			return nil, fmt.Errorf("unsupported jump_style %q (expected excited_hop|cheerful_jump|ballet_leap|heavy_land)", jumpStyle)
		}
		bOpts := legik.GetJumpStyleDefaults(legik.JumpStyle(js))
		if fps, has, err := optInt(args, "jump_fps", bOpts.FPS); err != nil {
			return nil, err
		} else if has && fps > 0 {
			bOpts.FPS = fps
		}
		if dur, has, err := optFloat(args, "jump_duration", bOpts.DurationSec); err != nil {
			return nil, err
		} else if has && dur > 0 {
			bOpts.DurationSec = dur
		}
		if hasJumpHeight && jOpts.JumpHeightPx > 0 {
			bOpts.HeightPx = jOpts.JumpHeightPx
		}
		if strings.TrimSpace(jOpts.ParamName) != "" {
			bOpts.JumpParam = jOpts.ParamName
		}
		if strings.TrimSpace(cOpts.ParamName) != "" {
			bOpts.CrouchParam = cOpts.ParamName
		}
		if strings.TrimSpace(jOpts.GroundShadowNode) != "" {
			bOpts.GroundShadowNode = jOpts.GroundShadowNode
		}
		ballisticTL, err = legik.GenerateBallisticJump(bOpts)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(outTimelineArg) != "" {
			outTimelinePath, err = s.Workspace.Path(outTimelineArg)
			if err != nil {
				return nil, err
			}
			if err := writeJSONFile(outTimelinePath, ballisticTL); err != nil {
				return nil, err
			}
		}
	}

	inpArg, _, err := optString(args, "inp", "")
	if err != nil {
		return nil, err
	}
	if ballisticTL != nil && outINP == "" {
		resp := map[string]any{
			"status":          "ok",
			"style":           ballisticTL.Style,
			"fps":             ballisticTL.FPS,
			"duration_sec":    ballisticTL.DurationSec,
			"height_px":       ballisticTL.HeightPx,
			"frame_count":     len(ballisticTL.Frames),
			"ballistic_audit": ballisticTL.Audit,
			"out_timeline":    outTimelinePath,
		}
		return resp, nil
	}
	if strings.TrimSpace(inpArg) == "" {
		return nil, errors.New("missing required parameter \"inp\"")
	}
	inPath, err := s.Workspace.Path(inpArg)
	if err != nil {
		return nil, err
	}
	mode, _, err := optString(args, "mode", "both")
	if err != nil {
		return nil, err
	}
	report, err := pilot.BakeLegIKINP(inPath, outINP, strings.ToLower(strings.TrimSpace(mode)), cOpts, jOpts)
	if err != nil {
		return nil, err
	}
	resp := map[string]any{
		"status":  "ok",
		"out_inp": outINP,
		"report":  report,
	}
	if ballisticTL != nil {
		resp["ballistic_audit"] = ballisticTL.Audit
		resp["ballistic_summary"] = map[string]any{
			"style":        ballisticTL.Style,
			"fps":          ballisticTL.FPS,
			"duration_sec": ballisticTL.DurationSec,
			"height_px":    ballisticTL.HeightPx,
			"frame_count":  len(ballisticTL.Frames),
		}
		resp["out_timeline"] = outTimelinePath
	}
	return resp, nil
}

func (s *Server) handlePackOutfitsConsolidated(args map[string]any) (map[string]any, error) {
	mergeRaw, hasMerge, err := optMapSlice(args, "merge_inps")
	if err != nil {
		return nil, err
	}
	compactAtlas, _, err := optBool(args, "compact_atlas", false)
	if err != nil {
		return nil, err
	}
	outINPArg, _, err := optString(args, "out_inp", "")
	if err != nil {
		return nil, err
	}
	if hasMerge && len(mergeRaw) > 0 {
		if strings.TrimSpace(outINPArg) == "" {
			return nil, errors.New("merge_inps requires \"out_inp\"")
		}
		outINP, err := s.Workspace.Path(outINPArg)
		if err != nil {
			return nil, err
		}
		inputs := make([]outfitpacker.NamedINP, 0, len(mergeRaw))
		for i, item := range mergeRaw {
			name, _ := item["name"].(string)
			pathArg, _ := item["path"].(string)
			if strings.TrimSpace(pathArg) == "" {
				pathArg, _ = item["inp"].(string)
			}
			if strings.TrimSpace(name) == "" || strings.TrimSpace(pathArg) == "" {
				return nil, fmt.Errorf("merge_inps[%d] requires \"name\" and \"path\"", i)
			}
			p, err := s.Workspace.Path(pathArg)
			if err != nil {
				return nil, err
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			inputs = append(inputs, outfitpacker.NamedINP{Name: strings.TrimSpace(name), Data: data})
		}
		def := outfitpacker.DefaultOptions()
		if sp, _, err := optString(args, "switch_param_name", def.SwitchParamName); err == nil {
			def.SwitchParamName = sp
		}
		if dd, _, err := optBool(args, "deduplicate_by_hash", def.DeduplicateByHash); err == nil {
			def.DeduplicateByHash = dd
		}
		report, err := pilot.MergeOutfitsINPFiles(inputs, outINP, def)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"status":  "ok",
			"out_inp": outINP,
			"report":  report,
		}, nil
	}
	if compactAtlas {
		inpArg, err := reqString(args, "inp")
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(outINPArg) == "" {
			return nil, errors.New("compact_atlas requires \"out_inp\"")
		}
		inPath, err := s.Workspace.Path(inpArg)
		if err != nil {
			return nil, err
		}
		outPath, err := s.Workspace.Path(outINPArg)
		if err != nil {
			return nil, err
		}
		maxSize, _, err := optInt(args, "atlas_size", 2048)
		if err != nil {
			return nil, err
		}
		padPx, _, err := optInt(args, "atlas_pad", 2)
		if err != nil {
			return nil, err
		}
		report, err := pilot.CompactINPAtlasesFile(inPath, outPath, outfitpacker.AtlasOptions{
			MaxAtlasSize: maxSize,
			PaddingPx:    padPx,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"status":  "ok",
			"out_inp": outPath,
			"atlas":   report,
		}, nil
	}
	return s.handlePackOutfits(args)
}

// ---------------------------------------------------------------------------
// New v0.4.45 Dedicated Handlers
// ---------------------------------------------------------------------------

func (s *Server) handlePartInpaint(args map[string]any) (map[string]any, error) {
	inputPNG, _, err := optString(args, "input_png", "")
	if err != nil {
		return nil, err
	}
	projArg, _, err := optString(args, "project", "")
	if err != nil {
		return nil, err
	}
	if (strings.TrimSpace(inputPNG) != "") == (strings.TrimSpace(projArg) != "") {
		return nil, errors.New("supply exactly one of \"input_png\" or \"project\"")
	}
	def := partinpaint.DefaultOptions()
	expandPx, _, err := optInt(args, "expand_px", def.ExpandPx)
	if err != nil {
		return nil, err
	}
	excludeDark, _, err := optBool(args, "exclude_dark", def.ExcludeDarkLineart)
	if err != nil {
		return nil, err
	}
	opts := def
	opts.ExpandPx = expandPx
	opts.ExcludeDarkLineart = excludeDark

	var res *partinpaint.InpaintResult
	var canvasRect image.Rectangle
	var resolvedPartID string
	var sourceLayerIDs []string
	var projPath string
	commit, _, err := optBool(args, "commit", false)
	if err != nil {
		return nil, err
	}
	replaceSource, _, err := optBool(args, "replace_source", false)
	if err != nil {
		return nil, err
	}
	groupID, _, err := optString(args, "group", "")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(inputPNG) != "" {
		inPath, err := s.Workspace.Path(inputPNG)
		if err != nil {
			return nil, err
		}
		baseImg, err := loadPNGNRGBA(inPath)
		if err != nil {
			return nil, err
		}
		occArg, _, err := optString(args, "occluder_png", "")
		if err != nil {
			return nil, err
		}
		var occImg *image.NRGBA
		if strings.TrimSpace(occArg) != "" {
			occPath, err := s.Workspace.Path(occArg)
			if err != nil {
				return nil, err
			}
			occImg, err = loadPNGNRGBA(occPath)
			if err != nil {
				return nil, err
			}
		}
		res, err = partinpaint.InpaintOccluded(baseImg, occImg, opts)
		if err != nil {
			return nil, err
		}
	} else {
		partID, err := reqString(args, "part_id")
		if err != nil {
			return nil, err
		}
		occPartID, _, err := optString(args, "occluder_part_id", "")
		if err != nil {
			return nil, err
		}
		revArg, _, err := optString(args, "revision", "")
		if err != nil {
			return nil, err
		}
		projPath, err = s.Workspace.Path(projArg)
		if err != nil {
			return nil, err
		}
		_, snap, err := s.readProjectRevision(projPath, revArg)
		if err != nil {
			return nil, err
		}
		res, canvasRect, resolvedPartID, sourceLayerIDs, err = pilot.InpaintPartOnRevisionWithBounds(context.Background(), snap.Revision, pilot.PartInpaintRigOptions{
			PartID:         partID,
			OccluderPartID: occPartID,
			Inpaint:        opts,
		})
		if err != nil {
			return nil, err
		}
	}

	outDir, err := s.Workspace.Output("part-inpaint")
	if err != nil {
		return nil, err
	}
	outPath := filepath.Join(outDir, "inpainted.png")
	if outArg, _, err := optString(args, "out", ""); err == nil && strings.TrimSpace(outArg) != "" {
		outPath, err = s.Workspace.Path(outArg)
		if err != nil {
			return nil, err
		}
	}
	if err := savePNGNRGBA(outPath, res.Filled); err != nil {
		return nil, err
	}
	overlayPath := ""
	if res.Overlay != nil {
		overlayPath = filepath.Join(outDir, "overlay.png")
		if ovArg, _, err := optString(args, "out_overlay", ""); err == nil && strings.TrimSpace(ovArg) != "" {
			overlayPath, err = s.Workspace.Path(ovArg)
			if err != nil {
				return nil, err
			}
		}
		if err := savePNGNRGBA(overlayPath, res.Overlay); err != nil {
			return nil, err
		}
	}
	resp := map[string]any{
		"status":        "ok",
		"out":           outPath,
		"out_overlay":   overlayPath,
		"filled_pixels": res.FilledPixels,
		"expand_px":     res.ExpandPx,
		"bounds":        []int{res.Bounds.Min.X, res.Bounds.Min.Y, res.Bounds.Max.X, res.Bounds.Max.Y},
	}
	if commit && projPath != "" {
		vectorMode, _, _ := optString(args, "vector_mode", "auto")
		vm := strings.ToLower(strings.TrimSpace(vectorMode))
		useVector := vm == "vector"
		partID, _, _ := optString(args, "part_id", "")
		occPartID, _, _ := optString(args, "occluder_part_id", "")
		revArg, _, _ := optString(args, "revision", "")
		if !useVector && vm != "raster" && partID != "" {
			if _, snap, rerr := s.readProjectRevision(projPath, revArg); rerr == nil {
				if _, l, _, lerr := pilot.ResolveLayerOrMotionPart(snap.Revision, partID); lerr == nil && pilot.IsVectorLayer(l) {
					useVector = true
				}
			}
		}
		if useVector && partID != "" {
			vrep, verr := workspace.CommitVectorSplit(context.Background(), projPath, pilot.VectorSplitOptions{
				Target:            partID,
				Mode:              pilot.VectorSplitUnderpaint,
				OccluderTarget:    occPartID,
				Inpaint:           opts,
				GroupID:           groupID,
				KeepSourceVisible: !replaceSource,
			}, workspace.VectorSplitCommitOptions{
				Summary: fmt.Sprintf("part-inpaint vector %s", partID),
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
			commitRep, cerr := workspace.CommitSplitLayers(context.Background(), projPath, []workspace.SplitLayerSpec{
				{ID: stem + "_inpainted", Name: stem + "_inpainted", Image: res.Filled, CanvasRect: canvasRect, Group: groupID, MotionPartID: stem + "_inpainted"},
			}, workspace.CommitSplitOptions{
				Summary:            fmt.Sprintf("part-inpaint %s", stem),
				SourcePartID:       resolvedPartID,
				SourceLayerIDs:     sourceLayerIDs,
				HideSources:        replaceSource,
				InsertBeforeSource: !replaceSource,
				GroupID:            groupID,
				CreateGroup:        groupID != "",
				UpdateMotionParts:  true,
			})
			if cerr != nil {
				return nil, cerr
			}
			resp["project_commit"] = commitRep
		}
	}
	return resp, nil
}

func (s *Server) handleRigMirror(args map[string]any) (map[string]any, error) {
	projArg, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revArg, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	def := rigmirror.DefaultOptions()
	dirStr, _, err := optString(args, "direction", string(def.Direction))
	if err != nil {
		return nil, err
	}
	detune, _, err := optFloat(args, "detune_ratio", def.DetuneRatio)
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	commitRig, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(projArg)
	if err != nil {
		return nil, err
	}
	head, snap, err := s.readProjectRevision(projPath, revArg)
	if err != nil {
		return nil, err
	}
	rig, err := s.loadRigForMCP(rigArg, snap.Revision)
	if err != nil {
		return nil, err
	}
	outRig, report, err := pilot.MirrorRigSymmetry(context.Background(), snap.Revision, rig, pilot.RigMirrorOptions{
		Direction:       rigmirror.Direction(dirStr),
		DetuneRatio:     detune,
		MirrorDeforms:   true,
		MirrorChannels:  true,
		MirrorPendulums: true,
	})
	if err != nil {
		return nil, err
	}
	outRigPath := ""
	if strings.TrimSpace(outRigArg) != "" {
		outRigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
		if err := writeJSONFile(outRigPath, outRig); err != nil {
			return nil, err
		}
	}
	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commitRig)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"status":      "ok",
		"project":     projPath,
		"revision_id": snap.Revision.ID,
		"direction":   dirStr,
		"out_rig":     outRigPath,
		"committed":   commitRig,
		"proposal":    proposal,
		"receipt":     committed,
		"report":      report,
	}, nil
}

func (s *Server) handleCornerSynth(args map[string]any) (map[string]any, error) {
	projArg, err := reqString(args, "project")
	if err != nil {
		return nil, err
	}
	revArg, _, err := optString(args, "revision", "")
	if err != nil {
		return nil, err
	}
	rigArg, _, err := optString(args, "rig", "")
	if err != nil {
		return nil, err
	}
	params, _, err := optStringSlice(args, "params")
	if err != nil {
		return nil, err
	}
	def := cornersynth.DefaultOptions()
	damping, _, err := optFloat(args, "damping", def.CornerDamping)
	if err != nil {
		return nil, err
	}
	preserve, _, err := optBool(args, "preserve_existing", def.PreserveExisting)
	if err != nil {
		return nil, err
	}
	outRigArg, _, err := optString(args, "out_rig", "")
	if err != nil {
		return nil, err
	}
	commitRig, _, err := optBool(args, "commit", true)
	if err != nil {
		return nil, err
	}

	projPath, err := s.Workspace.Path(projArg)
	if err != nil {
		return nil, err
	}
	head, snap, err := s.readProjectRevision(projPath, revArg)
	if err != nil {
		return nil, err
	}
	rig, err := s.loadRigForMCP(rigArg, snap.Revision)
	if err != nil {
		return nil, err
	}
	sOpts := def
	sOpts.CornerDamping = damping
	sOpts.PreserveExisting = preserve

	outRig, report, err := pilot.SynthesizeRigCorners(context.Background(), snap.Revision, rig, pilot.CornerSynthRigOptions{
		Params: params,
		Synth:  sOpts,
	})
	if err != nil {
		return nil, err
	}
	outRigPath := ""
	if strings.TrimSpace(outRigArg) != "" {
		outRigPath, err = s.Workspace.Path(outRigArg)
		if err != nil {
			return nil, err
		}
		if err := writeJSONFile(outRigPath, outRig); err != nil {
			return nil, err
		}
	}
	proposal, committed, err := s.previewAndOptionallyCommitRig(projPath, head, snap, outRig, commitRig)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"status":      "ok",
		"project":     projPath,
		"revision_id": snap.Revision.ID,
		"out_rig":     outRigPath,
		"committed":   commitRig,
		"proposal":    proposal,
		"receipt":     committed,
		"report":      report,
	}, nil
}

// ---------------------------------------------------------------------------
// Consolidated Audit, Motion QA & Optional Profiles
// ---------------------------------------------------------------------------

func (s *Server) handleAuditRig(args map[string]any) (map[string]any, error) {
	checks, _, err := optStringSlice(args, "checks")
	if err != nil {
		return nil, err
	}
	if len(checks) == 0 {
		checks = []string{"structural"}
	}
	results := make(map[string]any, len(checks))
	for _, rawCheck := range checks {
		check := strings.ToLower(strings.TrimSpace(rawCheck))
		switch check {
		case "sdk":
			subArgs := copyMap(args)
			subArgs["sdk"] = true
			res, err := s.handleAuditInochiRig(subArgs)
			if err != nil {
				return nil, err
			}
			results["sdk"] = res
		case "structural":
			res, err := s.handleAuditInochiRig(args)
			if err != nil {
				return nil, err
			}
			results["structural"] = res
		case "verify":
			res, err := s.handleVerifyInochi(args)
			if err != nil {
				return nil, err
			}
			results["verify"] = res
		case "capture":
			res, err := s.handleCheckInochiCapture(args)
			if err != nil {
				return nil, err
			}
			results["capture"] = res
		case "transition":
			res, err := s.handleTransitionAudit(args)
			if err != nil {
				return nil, err
			}
			results["transition"] = res
		case "collision":
			res, err := s.handleAuditCollisions(args)
			if err != nil {
				return nil, err
			}
			results["collision"] = res
		case "tier":
			res, err := s.handleAuditCommercialTier(args)
			if err != nil {
				return nil, err
			}
			results["tier"] = res
		case "split_parity":
			beforeArg, err := reqString(args, "parity_before")
			if err != nil {
				return nil, err
			}
			afterArg, _, err := optString(args, "artifact", "")
			if err != nil {
				return nil, err
			}
			if afterArg == "" {
				afterArg, err = reqString(args, "after")
				if err != nil {
					return nil, err
				}
			}
			beforePath, err := s.Workspace.Path(beforeArg)
			if err != nil {
				return nil, err
			}
			afterPath, err := s.Workspace.Path(afterArg)
			if err != nil {
				return nil, err
			}
			rep, err := rigreview.AuditSplitParity(beforePath, afterPath, rigreview.SplitParityOptions{})
			if err != nil {
				return nil, err
			}
			if m, err := structToMap(rep); err == nil {
				results["split_parity"] = m
			} else {
				results["split_parity"] = rep
			}
		case "combo_stress":
			artArg, err := reqString(args, "artifact")
			if err != nil {
				return nil, err
			}
			artPath, err := s.Workspace.Path(artArg)
			if err != nil {
				return nil, err
			}
			maxCombos, _, _ := optInt(args, "max_combos", 32)
			minArea, _, _ := optFloat(args, "min_area", 0.02)
			maxDisp, _, _ := optFloat(args, "max_disp", 180.0)
			rep, err := rigreview.AuditComboStress(artPath, rigreview.ComboStressOptions{
				MaxCombos:         maxCombos,
				MinAreaRatio:      minArea,
				MaxCombinedDispPx: maxDisp,
			})
			if err != nil {
				return nil, err
			}
			if m, err := structToMap(rep); err == nil {
				results["combo_stress"] = m
			} else {
				results["combo_stress"] = rep
			}
		case "contact":
			artArg, _, err := optString(args, "artifact", "")
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(artArg) == "" {
				artArg, err = reqString(args, "inp")
				if err != nil {
					return nil, err
				}
			}
			artPath, err := s.Workspace.Path(artArg)
			if err != nil {
				return nil, err
			}
			cOpts := rigreview.DefaultContactOptions()
			rep, err := rigreview.AuditContactSeams(artPath, cOpts)
			if err != nil {
				return nil, err
			}
			if m, err := structToMap(rep); err == nil {
				results["contact_audit"] = m
			} else {
				results["contact_audit"] = rep
			}
			if stripArg, _, err := optString(args, "contact_strip", ""); err != nil {
				return nil, err
			} else if strings.TrimSpace(stripArg) != "" {
				stripPath, err := s.Workspace.Path(stripArg)
				if err != nil {
					return nil, err
				}
				if err := rigreview.RenderContactZoomStrip(artPath, &rep, stripPath, cOpts); err != nil {
					return nil, err
				}
				results["contact_strip"] = stripPath
			}
		case "rom":
			artArg, _, err := optString(args, "artifact", "")
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(artArg) == "" {
				artArg, err = reqString(args, "inp")
				if err != nil {
					return nil, err
				}
			}
			artPath, err := s.Workspace.Path(artArg)
			if err != nil {
				return nil, err
			}
			rep, err := rigreview.AuditAnatomicalROM(artPath, rigreview.DefaultROMOptions())
			if err != nil {
				return nil, err
			}
			if m, err := structToMap(rep); err == nil {
				results["rom_audit"] = m
			} else {
				results["rom_audit"] = rep
			}
		case "prop_penetration":
			artArg, _, err := optString(args, "artifact", "")
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(artArg) == "" {
				artArg, err = reqString(args, "inp")
				if err != nil {
					return nil, err
				}
			}
			artPath, err := s.Workspace.Path(artArg)
			if err != nil {
				return nil, err
			}
			pOpts := rigreview.DefaultPropPenetrationOptions()
			if pn, _, err := optString(args, "prop_node", ""); err == nil && strings.TrimSpace(pn) != "" {
				pOpts.PropNode = pn
			}
			if pfStr, _, err := optString(args, "prop_facing", ""); err != nil {
				return nil, err
			} else if pf, ok := gripkit.NormalizePropFacing(pfStr); !ok {
				return nil, fmt.Errorf("unsupported prop_facing %q", pfStr)
			} else {
				pOpts.PropFacing = pf
			}
			if pmStr, _, err := optString(args, "palm_facing", ""); err != nil {
				return nil, err
			} else if pm, ok := gripkit.NormalizePalmFacing(pmStr); !ok {
				return nil, fmt.Errorf("unsupported palm_facing %q", pmStr)
			} else {
				pOpts.PalmFacing = pm
			}
			rep, err := rigreview.AuditHandPropPenetration(artPath, pOpts)
			if err != nil {
				return nil, err
			}
			if m, err := structToMap(rep); err == nil {
				results["prop_penetration_audit"] = m
			} else {
				results["prop_penetration_audit"] = rep
			}
			if mapArg, _, err := optString(args, "penetration_map", ""); err != nil {
				return nil, err
			} else if strings.TrimSpace(mapArg) != "" {
				mapPath, err := s.Workspace.Path(mapArg)
				if err != nil {
					return nil, err
				}
				if err := rigreview.RenderPropPenetrationMap(artPath, rep, mapPath, pOpts); err != nil {
					return nil, err
				}
				results["penetration_map"] = mapPath
			}
		case "hand_scale":
			artArg, _, err := optString(args, "artifact", "")
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(artArg) == "" {
				artArg, err = reqString(args, "inp")
				if err != nil {
					return nil, err
				}
			}
			artPath, err := s.Workspace.Path(artArg)
			if err != nil {
				return nil, err
			}
			rep, err := rigreview.AuditHandScaleParity(artPath, rigreview.DefaultHandScaleOptions())
			if err != nil {
				return nil, err
			}
			if m, err := structToMap(rep); err == nil {
				results["hand_scale_audit"] = m
			} else {
				results["hand_scale_audit"] = rep
			}
		default:
			return nil, fmt.Errorf("unsupported workbench_audit_rig check %q", check)
		}
	}
	resp := map[string]any{
		"status":  "ok",
		"checks":  checks,
		"results": results,
	}
	for _, k := range []string{"contact_audit", "rom_audit", "contact_strip", "prop_penetration_audit", "penetration_map", "hand_scale_audit"} {
		if v, ok := results[k]; ok {
			resp[k] = v
		}
	}
	return resp, nil
}

func (s *Server) handleTestMotion(args map[string]any) (map[string]any, error) {
	mode, err := reqString(args, "mode")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "sweep":
		return s.handleSweepInochi(args)
	case "wind_tunnel":
		return s.handleRunWindTunnel(args)
	case "review_frames":
		return s.handleReviewMotion(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_test_motion mode %q (expected sweep|wind_tunnel|review_frames)", mode)
	}
}

func (s *Server) handlePaintingReplay(args map[string]any) (map[string]any, error) {
	action, err := reqString(args, "action")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "timeline":
		return s.handleReplayTimeline(args)
	case "frame":
		return s.handleReplayFrame(args)
	case "export":
		return s.handleReplayExport(args)
	case "soundtrack":
		return s.handleSoundtrack(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_painting_replay action %q (expected timeline|frame|export|soundtrack)", action)
	}
}

func (s *Server) handlePixelStudio(args map[string]any) (map[string]any, error) {
	action, err := reqString(args, "action")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "import":
		return s.handleImportPixel(args)
	case "edit":
		return s.handleEditPixel(args)
	case "replace_frame":
		return s.handleReplacePixelFrame(args)
	case "animation":
		return s.handlePixelAnimation(args)
	case "export":
		return s.handleExportPixel(args)
	case "compare":
		return s.handleComparePixelFrames(args)
	case "review":
		return s.handlePixelReview(args)
	case "compile":
		return s.handleCompilePixel(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_pixel_studio action %q (expected import|edit|replace_frame|animation|export|compare|review|compile)", action)
	}
}

func (s *Server) handlePetPackage(args map[string]any) (map[string]any, error) {
	action, err := reqString(args, "action")
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "import_pet":
		return s.handleImportPet(args)
	case "edit_pet_rig":
		return s.handleEditPetRig(args)
	case "prepare_live_cloth":
		return s.handlePrepareLiveCloth(args)
	case "stroke_vfx":
		return s.handleStrokeVFX(args)
	default:
		return nil, fmt.Errorf("unsupported workbench_pet_package action %q (expected import_pet|edit_pet_rig|prepare_live_cloth|stroke_vfx)", action)
	}
}

func copyMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (s *Server) handleAutoWeightsMesh(args map[string]any) (map[string]any, error) {
	skelArg, err := reqString(args, "skeleton_json")
	if err != nil {
		return nil, err
	}
	skelPath, err := s.Workspace.Path(skelArg)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(skelPath)
	if err != nil {
		return nil, err
	}
	var skel skeleton.Skeleton
	if err := json.Unmarshal(raw, &skel); err != nil {
		return nil, fmt.Errorf("parse skeleton_json: %w", err)
	}
	if len(skel.Bones) == 0 {
		return nil, errors.New("skeleton has no bones")
	}
	maxInf, _, err := optInt(args, "max_influences", 4)
	if err != nil {
		return nil, err
	}
	smoothIters, _, err := optInt(args, "smooth_iters", 3)
	if err != nil {
		return nil, err
	}
	boneName, _, err := optString(args, "bone", "")
	if err != nil {
		return nil, err
	}
	heatmapArg, _, err := optString(args, "heatmap_out", "")
	if err != nil {
		return nil, err
	}
	outJSONArg, _, err := optString(args, "out_json", "")
	if err != nil {
		return nil, err
	}

	bp, err := skeleton.EvalBindPose(&skel)
	if err != nil {
		return nil, err
	}
	var minX, minY, maxX, maxY float64
	first := true
	for _, bw := range bp.Bones {
		for _, pt := range [][2]float64{bw.Origin, bw.Tip} {
			if first {
				minX, maxX, minY, maxY = pt[0], pt[0], pt[1], pt[1]
				first = false
			} else {
				minX, maxX = min(minX, pt[0]), max(maxX, pt[0])
				minY, maxY = min(minY, pt[1]), max(maxY, pt[1])
			}
		}
	}
	pad := 24.0
	minX -= pad
	minY -= pad
	maxX += pad
	maxY += pad
	const cols, rows = 8, 8
	var verts [][2]float64
	var tris []int
	for r := 0; r < rows; r++ {
		v := float64(r) / float64(rows-1)
		for c := 0; c < cols; c++ {
			u := float64(c) / float64(cols-1)
			verts = append(verts, [2]float64{minX + u*(maxX-minX), minY + v*(maxY-minY)})
		}
	}
	for r := 0; r < rows-1; r++ {
		for c := 0; c < cols-1; c++ {
			a := r*cols + c
			b := a + 1
			d := (r+1)*cols + c
			e := d + 1
			tris = append(tris, a, b, e, a, e, d)
		}
	}

	skin, rep, err := skeleton.ComputeAutoWeights(&skel, verts, tris, skeleton.AutoWeightOptions{
		MaxInfluences:        maxInf,
		HeatSmoothIterations: smoothIters,
	})
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"status": "ok",
		"mode":   "auto_weights",
		"report": rep,
		"skin":   skin,
	}
	if strings.TrimSpace(heatmapArg) != "" {
		hp, err := s.Workspace.Path(heatmapArg)
		if err != nil {
			return nil, err
		}
		bn := boneName
		if bn == "" {
			bn = skel.Bones[0].Name
		}
		hm := skeleton.RenderWeightHeatmapPNG(verts, tris, skin, bn, 256, 256)
		if err := savePNGNRGBA(hp, hm); err != nil {
			return nil, err
		}
		out["heatmap_out"] = hp
	}
	if strings.TrimSpace(outJSONArg) != "" {
		jp, err := s.Workspace.Path(outJSONArg)
		if err != nil {
			return nil, err
		}
		if err := writeJSONFile(jp, out); err != nil {
			return nil, err
		}
		out["out_json"] = jp
	}
	return out, nil
}

func (s *Server) handleSolveFullBodyIK(args map[string]any) (map[string]any, error) {
	skelArg, err := reqString(args, "skeleton_json")
	if err != nil {
		return nil, err
	}
	skelPath, err := s.Workspace.Path(skelArg)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(skelPath)
	if err != nil {
		return nil, err
	}
	var skel skeleton.Skeleton
	if err := json.Unmarshal(raw, &skel); err != nil {
		return nil, fmt.Errorf("parse skeleton_json: %w", err)
	}
	if err := skel.Validate(); err != nil {
		return nil, fmt.Errorf("invalid skeleton: %w", err)
	}

	var req skeleton.FullBodyIKRequest
	if reqMap, hasReq, err := optMap(args, "request"); err != nil {
		return nil, err
	} else if hasReq && len(reqMap) > 0 {
		rb, err := json.Marshal(reqMap)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(rb, &req); err != nil {
			return nil, fmt.Errorf("parse request: %w", err)
		}
	}
	outJSONArg, _, err := optString(args, "out_json", "")
	if err != nil {
		return nil, err
	}

	pose, err := skeleton.EvalBindPose(&skel)
	if err != nil {
		return nil, err
	}
	rep, err := skeleton.SolveFullBodyIK(&skel, pose, req)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"status":    "ok",
		"part_type": "fullbody_ik",
		"report":    rep,
	}
	if strings.TrimSpace(outJSONArg) != "" {
		jp, err := s.Workspace.Path(outJSONArg)
		if err != nil {
			return nil, err
		}
		if err := writeJSONFile(jp, out); err != nil {
			return nil, err
		}
		out["out_json"] = jp
	}
	return out, nil
}

func (s *Server) handleSolveSleeveMAP(args map[string]any) (map[string]any, error) {
	inpArg, err := reqString(args, "inp")
	if err != nil {
		return nil, err
	}
	paramName, err := reqString(args, "param_name")
	if err != nil {
		paramName, err = reqString(args, "param")
		if err != nil {
			return nil, err
		}
	}
	sleeveNode, err := reqString(args, "sleeve_node")
	if err != nil {
		return nil, err
	}
	armRootNode, err := reqString(args, "arm_root_node")
	if err != nil {
		return nil, err
	}
	elbowNode, err := reqString(args, "elbow_node")
	if err != nil {
		return nil, err
	}
	wristNode, err := reqString(args, "wrist_node")
	if err != nil {
		return nil, err
	}
	cuffRevNode, _, err := optString(args, "cuff_reverse_node", "")
	if err != nil {
		return nil, err
	}
	foldNode, _, err := optString(args, "fold_node", "")
	if err != nil {
		return nil, err
	}
	hideFold, _, err := optBool(args, "hide_fold", false)
	if err != nil {
		return nil, err
	}
	def := sleevesolve.DefaultConfig()
	slideBack, _, err := optFloat(args, "slide_back_px", def.SlideBackPx)
	if err != nil {
		return nil, err
	}
	ruffleScale, _, err := optFloat(args, "ruffle_scale", def.RuffleScale)
	if err != nil {
		return nil, err
	}
	inwardCompress, _, err := optFloat(args, "inward_compress", def.InwardCompress)
	if err != nil {
		return nil, err
	}
	gravitySag, _, err := optFloat(args, "gravity_sag_px", def.GravitySagPx)
	if err != nil {
		return nil, err
	}
	outINPArg, _, err := optString(args, "out_inp", "")
	if err != nil {
		return nil, err
	}
	outJSONArg, _, err := optString(args, "out_json", "")
	if err != nil {
		return nil, err
	}

	inpPath, err := s.Workspace.Path(inpArg)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(inpPath)
	if err != nil {
		return nil, err
	}
	cfg := def
	cfg.SlideBackPx = slideBack
	cfg.RuffleScale = ruffleScale
	cfg.InwardCompress = inwardCompress
	cfg.GravitySagPx = gravitySag

	outBytes, rep, err := sleevesolve.SolveINP(raw, sleevesolve.INPRequest{
		ParamName:       paramName,
		SleeveNode:      sleeveNode,
		CuffReverseNode: cuffRevNode,
		FoldNode:        foldNode,
		HideFold:        hideFold,
		ArmRootNode:     armRootNode,
		ElbowNode:       elbowNode,
		WristNode:       wristNode,
		Config:          cfg,
	})
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"status":    "ok",
		"part_type": "sleeve_map",
		"report":    rep,
	}
	if strings.TrimSpace(outINPArg) != "" {
		op, err := s.Workspace.Path(outINPArg)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(op, outBytes, 0o644); err != nil {
			return nil, err
		}
		out["out_inp"] = op
	}
	if strings.TrimSpace(outJSONArg) != "" {
		jp, err := s.Workspace.Path(outJSONArg)
		if err != nil {
			return nil, err
		}
		if err := writeJSONFile(jp, out); err != nil {
			return nil, err
		}
		out["out_json"] = jp
	}
	return out, nil
}
