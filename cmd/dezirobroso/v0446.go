package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"dezirobroso/internal/gripkit"
	"dezirobroso/internal/legik"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/propik"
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
	var inpPath, outINPPath, sideStr, paramName, propNode, outJSONPath string
	var fixOpacity, liftZSort, fixSquash bool

	fs.StringVar(&inpPath, "inp", "", "input .inp model file")
	fs.StringVar(&outINPPath, "out-inp", "", "optional output .inp model file")
	fs.StringVar(&sideStr, "side", string(def.Side), "hand side to audit/fix: left, right or both")
	fs.StringVar(&paramName, "param", def.ParamName, "grip parameter name")
	fs.StringVar(&propNode, "prop", def.PropNode, "optional prop node name")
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
	if fs.NArg() != 0 {
		return errors.New("usage: grip-kit -inp IN.inp [-out-inp OUT.inp] [-side left|right|both] [-param NAME] [-prop NAME] [-fix-opacity=true] [-lift-zsort=true] [-fix-squash=true] [-out-json FILE.json]")
	}
	if strings.TrimSpace(inpPath) == "" {
		return errors.New("E_SCHEMA: grip-kit requires -inp")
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
	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, report); err != nil {
			return err
		}
	}
	return printJSON(report)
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
	var dropPx, jumpHeightPx, maxBowRad float64

	fs.StringVar(&inpPath, "inp", "", "input .inp model file")
	fs.StringVar(&mode, "mode", "both", "solver mode: crouch, jump or both")
	fs.Float64Var(&dropPx, "drop", cDef.MaxDropPx, "maximum crouch drop in pixels")
	fs.Float64Var(&jumpHeightPx, "jump-height", jDef.JumpHeightPx, "jump apex height in pixels")
	fs.Float64Var(&maxBowRad, "max-bow", cDef.MaxBowRad, "maximum knee bow rotation in radians")
	fs.StringVar(&crouchParam, "crouch-param", cDef.ParamName, "crouch parameter name")
	fs.StringVar(&jumpParam, "jump-param", jDef.ParamName, "jump parameter name")
	fs.StringVar(&shadowNode, "shadow-node", jDef.GroundShadowNode, "optional ground shadow node name")
	fs.StringVar(&outINPPath, "out-inp", "", "optional output .inp model file")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: leg-ik -inp IN.inp [-mode crouch|jump|both] [-drop F] [-jump-height F] [-max-bow F] [-crouch-param NAME] [-jump-param NAME] [-shadow-node NAME] [-out-inp OUT.inp] [-out-json FILE.json]")
	}
	if strings.TrimSpace(inpPath) == "" {
		return errors.New("E_SCHEMA: leg-ik requires -inp")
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
	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, report); err != nil {
			return err
		}
	}
	return printJSON(report)
}
