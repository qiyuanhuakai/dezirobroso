package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"dezirobroso/internal/skeleton"
)

func runFullBodyIK(args []string) error {
	fs := flag.NewFlagSet("fullbody-ik", flag.ContinueOnError)
	var skelPath, reqPath, outJSONPath, outClipPath string
	var crouchReach string
	var fps float64

	fs.StringVar(&skelPath, "skel", "", "input skeleton JSON file")
	fs.StringVar(&reqPath, "req", "", "optional FullBodyIKRequest JSON file")
	fs.StringVar(&crouchReach, "crouch-reach", "", "quick hand reach X,Y target (uses first two-bone arm IK)")
	fs.Float64Var(&fps, "fps", 30.0, "sampling FPS when writing -out-clip")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")
	fs.StringVar(&outClipPath, "out-clip", "", "optional output baked full-TRS Clip JSON path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if skelPath == "" {
		return errors.New("usage: fullbody-ik -skel SKEL.json [-req REQ.json | -crouch-reach X,Y] [-fps 30] [-out-json FILE.json] [-out-clip FILE.json]")
	}
	rawSkel, err := os.ReadFile(skelPath)
	if err != nil {
		return err
	}
	var skel skeleton.Skeleton
	if err := json.Unmarshal(rawSkel, &skel); err != nil {
		return fmt.Errorf("E_SCHEMA: parse skeleton JSON: %w", err)
	}
	if err := skel.Validate(); err != nil {
		return fmt.Errorf("E_SCHEMA: invalid skeleton: %w", err)
	}

	var req skeleton.FullBodyIKRequest
	if reqPath != "" {
		rawReq, err := os.ReadFile(reqPath)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(rawReq, &req); err != nil {
			return fmt.Errorf("E_SCHEMA: parse request JSON: %w", err)
		}
	}
	if crouchReach != "" {
		pt, err := parseXYPair(crouchReach)
		if err != nil {
			return fmt.Errorf("E_SCHEMA: invalid -crouch-reach: %w", err)
		}
		for _, ik := range skel.IK {
			if ik.EffectiveSolver() == skeleton.IKSolverTwoBone {
				req.HandTargets = append(req.HandTargets, skeleton.EffectorTarget{
					IKName: ik.Name,
					Target: pt,
					Weight: 1.0,
				})
				break
			}
		}
	}
	req.BalanceCoM = true

	pose, err := skeleton.EvalBindPose(&skel)
	if err != nil {
		return err
	}
	rep, err := skeleton.SolveFullBodyIK(&skel, pose, req)
	if err != nil {
		return err
	}
	out := map[string]any{
		"status": "ok",
		"report": rep,
	}
	if outClipPath != "" {
		clip, baked, _, err := skeleton.BakeFullBodyIKClip(&skel, "fullbody_ik", fps, []skeleton.FullBodyIKKeyframe{
			{Time: 0.0, Request: skeleton.FullBodyIKRequest{PelvisBone: req.PelvisBone, FootLocks: req.FootLocks, BalanceCoM: true}},
			{Time: 0.5, Request: req},
		})
		if err != nil {
			return err
		}
		if err := writeJSONFileCLI(outClipPath, map[string]any{"clip": clip, "baked": baked}); err != nil {
			return err
		}
		out["out_clip"] = outClipPath
	}
	if outJSONPath != "" {
		if err := writeJSONFileCLI(outJSONPath, out); err != nil {
			return err
		}
	}
	return printJSON(out)
}
