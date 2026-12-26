package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"dezirobroso/internal/sleevesolve"
)

func runSleeveSolve(args []string) error {
	fs := flag.NewFlagSet("sleeve-solve", flag.ContinueOnError)
	var inpPath, outINPPath, outJSONPath string
	var paramName, sleeveNode, cuffRevNode, foldNode string
	var armRootNode, elbowNode, wristNode string
	var cuffRestStr string
	var hideFold bool
	var slideBack, ruffleScale, inwardCompress, gravitySag float64
	var shoulderPinY float64
	var iters int

	def := sleevesolve.DefaultConfig()
	fs.StringVar(&inpPath, "inp", "", "input Inochi2D .inp file")
	fs.StringVar(&paramName, "param", "", "target parameter name (e.g. 左手高位挥手)")
	fs.StringVar(&sleeveNode, "sleeve", "", "sleeve mesh node name (e.g. ball-left-sleeve)")
	fs.StringVar(&cuffRevNode, "cuff-reverse", "", "optional rigid cuff-reverse node name")
	fs.StringVar(&foldNode, "fold", "", "optional fold patch node name")
	fs.BoolVar(&hideFold, "hide-fold", false, "hide fold patch node across the target parameter")
	fs.StringVar(&armRootNode, "arm-root", "", "ArmRoot node name")
	fs.StringVar(&elbowNode, "elbow", "", "Elbow node name")
	fs.StringVar(&wristNode, "wrist", "", "Wrist node name")
	fs.StringVar(&cuffRestStr, "cuff-rest", "", "optional cuff rest center X,Y in ArmRoot space")
	fs.Float64Var(&slideBack, "slide-back", def.SlideBackPx, "distance in px to pull cuff center back from wrist")
	fs.Float64Var(&ruffleScale, "ruffle-scale", def.RuffleScale, "distal ruffle compaction ratio past cuff mouth")
	fs.Float64Var(&inwardCompress, "inward-compress", def.InwardCompress, "inner-crease puff lobe compression ratio")
	fs.Float64Var(&gravitySag, "gravity-sag", def.GravitySagPx, "gravity-settled puff drape amplitude in px")
	fs.Float64Var(&shoulderPinY, "shoulder-pin-y", def.ShoulderPinY, "optional explicit shoulder pin Y cutoff")
	fs.IntVar(&iters, "iters", def.Iters, "maximum local-global MAP barrier-ARAP iterations")
	fs.StringVar(&outINPPath, "out-inp", "", "output .inp path (defaults to in-place when set to -inp)")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if inpPath == "" || paramName == "" || sleeveNode == "" || armRootNode == "" || elbowNode == "" || wristNode == "" {
		return errors.New("usage: sleeve-solve -inp IN.inp -param NAME -sleeve NODE -arm-root NODE -elbow NODE -wrist NODE [-cuff-reverse NODE] [-fold NODE -hide-fold] [-cuff-rest X,Y] [-slide-back 82] [-ruffle-scale 0.65] [-inward-compress 0.40] [-gravity-sag 18] [-out-inp OUT.inp] [-out-json REPORT.json]")
	}
	data, err := os.ReadFile(inpPath)
	if err != nil {
		return err
	}

	var cuffRest *[2]float64
	if cuffRestStr != "" {
		pt, err := parseXYPair(cuffRestStr)
		if err != nil {
			return fmt.Errorf("E_SCHEMA: invalid -cuff-rest: %w", err)
		}
		cuffRest = &pt
	}

	cfg := def
	cfg.SlideBackPx = slideBack
	cfg.RuffleScale = ruffleScale
	cfg.InwardCompress = inwardCompress
	cfg.GravitySagPx = gravitySag
	cfg.ShoulderPinY = shoulderPinY
	cfg.Iters = iters

	outBytes, rep, err := sleevesolve.SolveINP(data, sleevesolve.INPRequest{
		ParamName:       paramName,
		SleeveNode:      sleeveNode,
		CuffReverseNode: cuffRevNode,
		FoldNode:        foldNode,
		HideFold:        hideFold,
		ArmRootNode:     armRootNode,
		ElbowNode:       elbowNode,
		WristNode:       wristNode,
		CuffRestCenter:  cuffRest,
		Config:          cfg,
	})
	if err != nil {
		return err
	}
	if outINPPath != "" {
		if err := os.WriteFile(outINPPath, outBytes, 0o644); err != nil {
			return err
		}
	}
	out := map[string]any{
		"status": "ok",
		"report": rep,
	}
	if outINPPath != "" {
		out["out_inp"] = outINPPath
	}
	if outJSONPath != "" {
		if err := writeJSONFileCLI(outJSONPath, out); err != nil {
			return err
		}
		out["out_json"] = outJSONPath
	}
	return printJSON(out)
}
