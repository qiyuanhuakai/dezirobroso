package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dezirobroso/internal/gripkit"
	"dezirobroso/internal/legik"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/propik"
	"dezirobroso/internal/workspace"
)

func parseXYPair(raw string) ([2]float64, error) {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 2 {
		return [2]float64{}, fmt.Errorf("expected X,Y, got %q", raw)
	}
	x, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil {
		return [2]float64{}, fmt.Errorf("invalid X in %q: %w", raw, err)
	}
	y, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil {
		return [2]float64{}, fmt.Errorf("invalid Y in %q: %w", raw, err)
	}
	return [2]float64{x, y}, nil
}

// ---------------------------------------------------------------------------
// 1. grip-kit
// ---------------------------------------------------------------------------

func runGripKit(args []string) error {
	fs := flag.NewFlagSet("grip-kit", flag.ContinueOnError)
	def := gripkit.DefaultOptions()
	var inpPath, outINPPath, sideStr, paramName, propNode, graspStr, palmFacingStr, propFacingStr, outJSONPath string
	var slicePaintedPath, sliceModeStr, sliceOutDir, sliceBoardPath string
	var sliceProject, slicePrefix, sliceCanvasRect, sliceAnchorPart, sliceGroup string
	var sliceCommit, sliceAlternate bool
	var fixOpacity, liftZSort, fixSquash, listGrasps, showTopology, showBlueprint, injectPropRig bool

	fs.StringVar(&inpPath, "inp", "", "input .inp model file")
	fs.StringVar(&outINPPath, "out-inp", "", "optional output .inp model file")
	fs.StringVar(&sideStr, "side", string(def.Side), "hand side to audit/fix: left, right or both")
	fs.StringVar(&paramName, "param", def.ParamName, "grip parameter name")
	fs.StringVar(&propNode, "prop", def.PropNode, "optional prop node name")
	fs.StringVar(&graspStr, "grasp", "", "optional grasp archetype (auto or one of the 6 taxonomy kinds)")
	fs.StringVar(&palmFacingStr, "palm-facing", "", "optional palm facing: toward_self|toward_camera|inward_medial|downward")
	fs.StringVar(&propFacingStr, "prop-facing", "", "optional prop facing: default|screen_facing_user|display_to_camera")
	fs.StringVar(&slicePaintedPath, "slice-painted", "", "standalone: slice a painted prop-holding PNG/JPG into PropRig sandwich layers")
	fs.StringVar(&sliceModeStr, "slice-mode", string(gripkit.SliceGamepadBack), "slicing mode: gamepad_back|mic_front|sword_thumb_front")
	fs.StringVar(&sliceOutDir, "slice-out-dir", "", "output directory for sliced PNG layers")
	fs.StringVar(&sliceBoardPath, "slice-board", "", "optional 5-panel verification board PNG path")
	fs.StringVar(&sliceProject, "project", "", "optional drawing project directory to commit sliced PropRig layers into")
	fs.BoolVar(&sliceCommit, "commit", false, "commit sliced PropRig layers back into -project")
	fs.StringVar(&slicePrefix, "prefix", "", "layer ID prefix for committed PropRig layers (default prop_grip_<slice-mode>)")
	fs.StringVar(&sliceCanvasRect, "canvas-rect", "", "optional X,Y,W,H placement rect in project canvas coordinates")
	fs.StringVar(&sliceAnchorPart, "anchor-part", "", "optional existing layer/part ID or name whose canvas bbox anchors placement")
	fs.StringVar(&sliceGroup, "group", "", "optional layer group ID when committing to -project")
	fs.BoolVar(&sliceAlternate, "alternate", true, "mark committed PropRig sandwich layers as alternate=true")
	fs.BoolVar(&listGrasps, "list-grasps", false, "list all 6 grasp archetypes as JSON and exit")
	fs.BoolVar(&showTopology, "topology", false, "output deterministic 3-channel hand chirality topology JSON")
	fs.BoolVar(&showBlueprint, "prop-rig-blueprint", false, "output Prop-Owned Hand Kit (PropRig) blueprint JSON")
	fs.BoolVar(&injectPropRig, "inject-prop-rig", false, "inject PropRig scaffolding and DodgeMask nodes into -out-inp")
	fs.BoolVar(&fixOpacity, "fix-opacity", def.AutoFixZeroOpacity, "auto-fix zero-opacity trap nodes")
	fs.BoolVar(&liftZSort, "lift-zsort", def.AutoLiftWristZSort, "auto-lift wrist zsort in front of torso")
	fs.BoolVar(&fixSquash, "fix-squash", def.DisableFingerSquash, "disable 2D finger squash bindings")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if strings.TrimSpace(slicePaintedPath) != "" {
		f, err := os.Open(slicePaintedPath)
		if err != nil {
			return err
		}
		defer f.Close()
		img, _, err := image.Decode(f)
		if err != nil {
			return fmt.Errorf("E_IO: decode %q: %w", slicePaintedPath, err)
		}
		kit, err := gripkit.SlicePropHandKit(img, gripkit.SliceOptions{
			Mode: gripkit.SliceMode(strings.ToLower(strings.TrimSpace(sliceModeStr))),
		})
		if err != nil {
			return fmt.Errorf("E_SCHEMA: %w", err)
		}
		files := map[string]string{}
		savePNG := func(p string, im image.Image) error {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			wf, err := os.Create(p)
			if err != nil {
				return err
			}
			defer wf.Close()
			return png.Encode(wf, im)
		}
		if strings.TrimSpace(sliceOutDir) != "" {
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
				fp := filepath.Join(sliceOutDir, pr.n)
				if err := savePNG(fp, pr.im); err != nil {
					return err
				}
				files[pr.k] = fp
			}
		}
		if strings.TrimSpace(sliceBoardPath) != "" {
			board := gripkit.ComposeSliceVerifyBoard("PROPRIG SLICE: "+sliceModeStr, kit.Cutout, kit.HandBack, kit.PropBody, kit.HandFront, kit.CompositeVerify)
			if err := savePNG(sliceBoardPath, board); err != nil {
				return err
			}
			files["slice_board"] = sliceBoardPath
		}
		out := map[string]any{
			"status":  "ok",
			"metrics": kit.Metrics,
			"files":   files,
		}
		if sliceCommit && strings.TrimSpace(sliceProject) != "" {
			ctx := context.Background()
			rev, _, _, isDir, loadErr := loadProjectOrPlanRevision(ctx, sliceProject, "")
			if loadErr != nil {
				return loadErr
			}
			if !isDir {
				return errors.New("E_SCHEMA: grip-kit -commit requires a directory workspace project")
			}
			canvasRect := image.Rect(0, 0, kit.Cutout.Bounds().Dx(), kit.Cutout.Bounds().Dy())
			if strings.TrimSpace(sliceCanvasRect) != "" {
				nums := strings.Split(sliceCanvasRect, ",")
				if len(nums) != 4 {
					return errors.New("E_SCHEMA: -canvas-rect must be X,Y,W,H")
				}
				var vals [4]int
				for i, s := range nums {
					n, perr := strconv.Atoi(strings.TrimSpace(s))
					if perr != nil || (i >= 2 && n <= 0) {
						return fmt.Errorf("E_SCHEMA: invalid -canvas-rect %q", sliceCanvasRect)
					}
					vals[i] = n
				}
				canvasRect = image.Rect(vals[0], vals[1], vals[0]+vals[2], vals[1]+vals[3])
			} else if strings.TrimSpace(sliceAnchorPart) != "" {
				r, _, rerr := pilot.ResolveLayerOrPartBounds(ctx, rev, sliceAnchorPart)
				if rerr != nil {
					return rerr
				}
				canvasRect = r
			}
			pfx := strings.TrimSpace(slicePrefix)
			if pfx == "" {
				pfx = "prop_grip_" + strings.ToLower(strings.TrimSpace(sliceModeStr))
			}
			var specs []workspace.SplitLayerSpec
			addSpec := func(suffix string, im *image.NRGBA) {
				if im == nil {
					return
				}
				id := pfx + "_" + suffix
				specs = append(specs, workspace.SplitLayerSpec{
					ID: id, Name: id, Image: im, CanvasRect: canvasRect,
					Alternate: sliceAlternate, Group: sliceGroup, MotionPartID: id,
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
			commitRep, cerr := workspace.CommitSplitLayers(ctx, sliceProject, specs, workspace.CommitSplitOptions{
				Summary:           fmt.Sprintf("grip-kit slice-painted (%s)", sliceModeStr),
				GroupID:           sliceGroup,
				CreateGroup:       sliceGroup != "",
				UpdateMotionParts: true,
			})
			if cerr != nil {
				return cerr
			}
			out["project_commit"] = commitRep
		}
		if strings.TrimSpace(outJSONPath) != "" {
			if err := writeJSONFileCLI(outJSONPath, out); err != nil {
				return err
			}
		}
		return printJSON(out)
	}
	if listGrasps {
		grasps := gripkit.ListGraspArchetypes()
		if strings.TrimSpace(outJSONPath) != "" {
			if err := writeJSONFileCLI(outJSONPath, grasps); err != nil {
				return err
			}
		}
		return printJSON(grasps)
	}
	if fs.NArg() != 0 {
		return errors.New("usage: grip-kit [-inp IN.inp] [-out-inp OUT.inp] [-side left|right|both] [-param NAME] [-prop NAME] [-grasp auto|KIND] [-palm-facing F] [-prop-facing F] [-topology] [-prop-rig-blueprint] [-inject-prop-rig] [-list-grasps] [-fix-opacity=true] [-lift-zsort=true] [-fix-squash=true] [-out-json FILE.json]")
	}

	palmFacing, ok := gripkit.NormalizePalmFacing(palmFacingStr)
	if !ok {
		return fmt.Errorf("E_SCHEMA: invalid -palm-facing %q (expected toward_self|toward_camera|inward_medial|downward)", palmFacingStr)
	}
	propFacing, ok := gripkit.NormalizePropFacing(propFacingStr)
	if !ok {
		return fmt.Errorf("E_SCHEMA: invalid -prop-facing %q (expected default|screen_facing_user|display_to_camera)", propFacingStr)
	}

	var graspSpec *gripkit.GraspSpec
	if g := strings.ToLower(strings.TrimSpace(graspStr)); g != "" {
		if g == "auto" {
			s := gripkit.ResolvePropAffordance(propNode)
			graspSpec = &s
		} else {
			s, ok := gripkit.GetGraspSpec(gripkit.GraspKind(g))
			if !ok {
				return fmt.Errorf("E_SCHEMA: invalid -grasp %q (use -list-grasps to see valid archetypes)", graspStr)
			}
			graspSpec = &s
		}
	} else if (showTopology || showBlueprint || injectPropRig) && strings.TrimSpace(propNode) != "" {
		s := gripkit.ResolvePropAffordance(propNode)
		graspSpec = &s
	}

	var topoDoc *gripkit.BilateralGripTopology
	if showTopology {
		graspKind := gripkit.GraspOpenPresent
		if graspSpec != nil {
			graspKind = graspSpec.Kind
		}
		bi, err := gripkit.ResolveBilateralGripTopology(graspKind, palmFacing, propFacing)
		if err != nil {
			return fmt.Errorf("E_SCHEMA: %w", err)
		}
		topoDoc = &bi
	}

	var blueprint *gripkit.PropRigBlueprint
	if showBlueprint {
		graspKind := gripkit.GraspKind("")
		if graspSpec != nil {
			graspKind = graspSpec.Kind
		}
		bp, err := gripkit.BuildPropRigBlueprint(gripkit.PropRigOptions{
			PropNode:        propNode,
			Grasp:           graspKind,
			PalmFacing:      palmFacing,
			PropFacing:      propFacing,
			BindParam:       paramName,
			EnableDodgeMask: true,
		})
		if err != nil {
			return fmt.Errorf("E_SCHEMA: %w", err)
		}
		blueprint = bp
	}

	// Standalone topology / blueprint mode without -inp.
	if strings.TrimSpace(inpPath) == "" {
		if !showTopology && !showBlueprint {
			return errors.New("E_SCHEMA: grip-kit requires -inp (or -list-grasps / -topology / -prop-rig-blueprint)")
		}
		out := map[string]any{"status": "ok"}
		if graspSpec != nil {
			out["grasp_spec"] = graspSpec
		}
		if topoDoc != nil {
			out["topology"] = topoDoc
		}
		if blueprint != nil {
			out["prop_rig_blueprint"] = blueprint
		}
		if strings.TrimSpace(outJSONPath) != "" {
			if err := writeJSONFileCLI(outJSONPath, out); err != nil {
				return err
			}
		}
		return printJSON(out)
	}

	side := gripkit.Side(strings.ToLower(strings.TrimSpace(sideStr)))
	if side != gripkit.SideLeft && side != gripkit.SideRight && side != gripkit.SideBoth {
		return fmt.Errorf("E_SCHEMA: invalid -side %q (expected left|right|both)", sideStr)
	}

	opts := def
	opts.Side = side
	opts.ParamName = paramName
	opts.PropNode = propNode
	opts.AutoFixZeroOpacity = fixOpacity
	opts.AutoLiftWristZSort = liftZSort
	opts.DisableFingerSquash = fixSquash

	report, err := pilot.AuditAndFixGripKitINP(inpPath, outINPPath, opts)
	if err != nil {
		return err
	}
	var propRigReport *gripkit.PropRigReport
	if injectPropRig {
		srcPath := inpPath
		if strings.TrimSpace(outINPPath) != "" {
			srcPath = outINPPath
		}
		srcBytes, err := os.ReadFile(srcPath)
		if err != nil {
			return err
		}
		graspKind := gripkit.GraspKind("")
		if graspSpec != nil {
			graspKind = graspSpec.Kind
		}
		outBytes, pr, err := gripkit.InjectPropRigIntoINPBytes(srcBytes, gripkit.PropRigOptions{
			PropNode:        propNode,
			Grasp:           graspKind,
			PalmFacing:      palmFacing,
			PropFacing:      propFacing,
			BindParam:       paramName,
			EnableDodgeMask: true,
		})
		if err != nil {
			return err
		}
		if strings.TrimSpace(outINPPath) != "" {
			if err := os.WriteFile(outINPPath, outBytes, 0o644); err != nil {
				return err
			}
		}
		propRigReport = pr
	}

	var out any = report
	if graspSpec != nil || topoDoc != nil || blueprint != nil || propRigReport != nil {
		m, err := marshalReportToMap(report)
		if err != nil {
			return err
		}
		if graspSpec != nil {
			m["grasp_spec"] = graspSpec
		}
		if topoDoc != nil {
			m["topology"] = topoDoc
		}
		if blueprint != nil {
			m["prop_rig_blueprint"] = blueprint
		}
		if propRigReport != nil {
			m["prop_rig_report"] = propRigReport
		}
		out = m
	}
	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, out); err != nil {
			return err
		}
	}
	return printJSON(out)
}

// ---------------------------------------------------------------------------
// 2. prop-ik
// ---------------------------------------------------------------------------

func runPropIK(args []string) error {
	fs := flag.NewFlagSet("prop-ik", flag.ContinueOnError)
	var inpPath, propNode, modeStr, preset, trajPath, paramName, gripLStr, gripRStr, outINPPath, outJSONPath string
	var amp float64

	fs.StringVar(&inpPath, "inp", "", "input .inp model file")
	fs.StringVar(&propNode, "prop", "", "target prop node name")
	fs.StringVar(&modeStr, "mode", "", "solver mode: dual_arm or one_hand (default from preset or dual_arm)")
	fs.StringVar(&preset, "preset", "", "built-in preset: gamepad_play, sword_flourish, mic_sway, cup_sip or two_hand_slash")
	fs.StringVar(&trajPath, "traj", "", "JSON file containing []propik.Keyframe trajectory")
	fs.StringVar(&paramName, "param", "", "output parameter name")
	fs.StringVar(&gripLStr, "grip-l", "", "optional left grip anchor override X,Y")
	fs.StringVar(&gripRStr, "grip-r", "", "optional right grip anchor override X,Y")
	fs.Float64Var(&amp, "amp", 1.0, "amplitude scale for preset trajectories")
	fs.StringVar(&outINPPath, "out-inp", "", "optional output .inp model file")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: prop-ik -inp IN.inp -prop NODE [-mode dual_arm|one_hand] [-preset gamepad_play|sword_flourish|mic_sway|cup_sip|two_hand_slash | -traj FILE.json] [-param NAME] [-grip-l X,Y] [-grip-r X,Y] [-amp F] [-out-inp OUT.inp] [-out-json FILE.json]")
	}
	if strings.TrimSpace(inpPath) == "" {
		return errors.New("E_SCHEMA: prop-ik requires -inp")
	}
	if strings.TrimSpace(propNode) == "" {
		return errors.New("E_SCHEMA: prop-ik requires -prop")
	}
	if strings.TrimSpace(preset) != "" && strings.TrimSpace(trajPath) != "" {
		return errors.New("E_SCHEMA: prop-ik accepts either -preset or -traj, not both")
	}

	var kfs []propik.Keyframe
	var mode propik.Mode
	if strings.TrimSpace(trajPath) != "" {
		raw, err := os.ReadFile(trajPath)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &kfs); err != nil {
			return fmt.Errorf("E_SCHEMA: parse trajectory JSON %q: %w", trajPath, err)
		}
		mode = propik.ModeDualArm
	} else {
		pName := strings.TrimSpace(preset)
		if pName == "" {
			pName = "gamepad_play"
		}
		var err error
		kfs, mode, err = propik.PresetTrajectory(pName, amp)
		if err != nil {
			return fmt.Errorf("E_SCHEMA: %w", err)
		}
	}
	if strings.TrimSpace(modeStr) != "" {
		m := propik.Mode(strings.ToLower(strings.TrimSpace(modeStr)))
		if m != propik.ModeDualArm && m != propik.ModeOneHand {
			return fmt.Errorf("E_SCHEMA: invalid -mode %q (expected dual_arm|one_hand)", modeStr)
		}
		mode = m
	}

	spec := propik.PropSpec{PropNode: propNode}
	if strings.TrimSpace(gripLStr) != "" {
		p, err := parseXYPair(gripLStr)
		if err != nil {
			return fmt.Errorf("E_SCHEMA: invalid -grip-l: %w", err)
		}
		spec.GripAnchorL = p
	}
	if strings.TrimSpace(gripRStr) != "" {
		p, err := parseXYPair(gripRStr)
		if err != nil {
			return fmt.Errorf("E_SCHEMA: invalid -grip-r: %w", err)
		}
		spec.GripAnchorR = p
	}

	if strings.TrimSpace(paramName) == "" {
		paramName = "Prop::" + propNode
	}
	report, err := pilot.BakePropIKINP(inpPath, outINPPath, propik.SolveRequest{
		Mode:      mode,
		ParamName: paramName,
		FPS:       propik.DefaultFPS,
		Prop:      spec,
		Keyframes: kfs,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, report); err != nil {
			return err
		}
	}
	return printJSON(report)
}

// ---------------------------------------------------------------------------
// 3. leg-ik
// ---------------------------------------------------------------------------

func runLegIK(args []string) error {
	fs := flag.NewFlagSet("leg-ik", flag.ContinueOnError)
	cDef := legik.DefaultCrouchOptions()
	jDef := legik.DefaultJumpOptions()
	var inpPath, mode, crouchParam, jumpParam, shadowNode, outINPPath, outJSONPath string
	var jumpStyle, outTimelinePath string
	var jumpFPS int
	var dropPx, jumpHeightPx, maxBowRad, jumpDuration float64

	fs.StringVar(&inpPath, "inp", "", "input .inp model file")
	fs.StringVar(&mode, "mode", "both", "solver mode: crouch, jump or both")
	fs.Float64Var(&dropPx, "drop", cDef.MaxDropPx, "maximum crouch drop in pixels")
	fs.Float64Var(&jumpHeightPx, "jump-height", jDef.JumpHeightPx, "jump apex height in pixels")
	fs.Float64Var(&maxBowRad, "max-bow", cDef.MaxBowRad, "maximum knee bow rotation in radians")
	fs.StringVar(&crouchParam, "crouch-param", cDef.ParamName, "crouch parameter name")
	fs.StringVar(&jumpParam, "jump-param", jDef.ParamName, "jump parameter name")
	fs.StringVar(&shadowNode, "shadow-node", jDef.GroundShadowNode, "optional ground shadow node name")
	fs.StringVar(&jumpStyle, "jump-style", "", "ballistic jump style: excited_hop, cheerful_jump, ballet_leap or heavy_land")
	fs.IntVar(&jumpFPS, "jump-fps", 0, "FPS for ballistic jump timeline (default from style)")
	fs.Float64Var(&jumpDuration, "jump-duration", 0, "duration in seconds for ballistic jump timeline (default from style)")
	fs.StringVar(&outTimelinePath, "out-timeline", "", "optional output JSON path for generated ballistic jump timeline")
	fs.StringVar(&outINPPath, "out-inp", "", "optional output .inp model file")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: leg-ik -inp IN.inp [-mode crouch|jump|both] [-drop F] [-jump-height F] [-max-bow F] [-crouch-param NAME] [-jump-param NAME] [-shadow-node NAME] [-jump-style excited_hop|cheerful_jump|ballet_leap|heavy_land] [-jump-fps N] [-jump-duration F] [-out-timeline FILE.json] [-out-inp OUT.inp] [-out-json FILE.json]")
	}
	hasJumpHeightFlag := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "jump-height" {
			hasJumpHeightFlag = true
		}
	})

	var ballisticTL *legik.BallisticTimeline
	if js := strings.ToLower(strings.TrimSpace(jumpStyle)); js != "" {
		validStyle := false
		for _, s := range legik.ListJumpStyles() {
			if string(s) == js {
				validStyle = true
				break
			}
		}
		if !validStyle {
			return fmt.Errorf("E_SCHEMA: invalid -jump-style %q (expected excited_hop|cheerful_jump|ballet_leap|heavy_land)", jumpStyle)
		}
		bOpts := legik.GetJumpStyleDefaults(legik.JumpStyle(js))
		if jumpFPS > 0 {
			bOpts.FPS = jumpFPS
		}
		if jumpDuration > 0 {
			bOpts.DurationSec = jumpDuration
		}
		if hasJumpHeightFlag && jumpHeightPx > 0 {
			bOpts.HeightPx = jumpHeightPx
		}
		if strings.TrimSpace(jumpParam) != "" {
			bOpts.JumpParam = jumpParam
		}
		if strings.TrimSpace(crouchParam) != "" {
			bOpts.CrouchParam = crouchParam
		}
		if strings.TrimSpace(shadowNode) != "" {
			bOpts.GroundShadowNode = shadowNode
		}
		var err error
		ballisticTL, err = legik.GenerateBallisticJump(bOpts)
		if err != nil {
			return err
		}
		if strings.TrimSpace(outTimelinePath) != "" {
			if err := writeJSONFileCLI(outTimelinePath, ballisticTL); err != nil {
				return err
			}
		}
	}

	if strings.TrimSpace(inpPath) == "" {
		if ballisticTL == nil {
			return errors.New("E_SCHEMA: leg-ik requires -inp")
		}
	}

	// If only generating a ballistic timeline (without rewriting -out-inp), return cleanly
	// without running the legacy crouch/jump rig baker.
	if ballisticTL != nil && strings.TrimSpace(outINPPath) == "" {
		out := map[string]any{
			"style":           ballisticTL.Style,
			"fps":             ballisticTL.FPS,
			"duration_sec":    ballisticTL.DurationSec,
			"height_px":       ballisticTL.HeightPx,
			"frame_count":     len(ballisticTL.Frames),
			"ballistic_audit": ballisticTL.Audit,
		}
		if strings.TrimSpace(inpPath) != "" {
			out["inp"] = inpPath
		}
		if strings.TrimSpace(outTimelinePath) != "" {
			out["out_timeline"] = outTimelinePath
		}
		if strings.TrimSpace(outJSONPath) != "" {
			if err := writeJSONFileCLI(outJSONPath, out); err != nil {
				return err
			}
		}
		return printJSON(out)
	}

	normMode := strings.ToLower(strings.TrimSpace(mode))
	if normMode != "crouch" && normMode != "jump" && normMode != "both" {
		return fmt.Errorf("E_SCHEMA: invalid -mode %q (expected crouch|jump|both)", mode)
	}

	cOpts := cDef
	cOpts.MaxDropPx = dropPx
	cOpts.MaxBowRad = maxBowRad
	cOpts.ParamName = crouchParam

	jOpts := jDef
	jOpts.JumpHeightPx = jumpHeightPx
	jOpts.ParamName = jumpParam
	jOpts.GroundShadowNode = shadowNode

	report, err := pilot.BakeLegIKINP(inpPath, outINPPath, normMode, cOpts, jOpts)
	if err != nil {
		return err
	}
	var out any = report
	if ballisticTL != nil {
		m, err := marshalReportToMap(report)
		if err != nil {
			return err
		}
		m["ballistic_audit"] = ballisticTL.Audit
		m["ballistic_summary"] = map[string]any{
			"style":        ballisticTL.Style,
			"fps":          ballisticTL.FPS,
			"duration_sec": ballisticTL.DurationSec,
			"height_px":    ballisticTL.HeightPx,
			"frame_count":  len(ballisticTL.Frames),
		}
		if strings.TrimSpace(outTimelinePath) != "" {
			m["out_timeline"] = outTimelinePath
		}
		out = m
	}
	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, out); err != nil {
			return err
		}
	}
	return printJSON(out)
}
