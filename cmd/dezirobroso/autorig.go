package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/autorig"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func runAutoRig(args []string) error {
	fs := flag.NewFlagSet("auto-rig", flag.ContinueOnError)
	var psdPath, projectPath, revID, outPath, outRigPath, rolesCSV, tier string
	var measureOnly, applyRig, arkit52, vbridger, enableSkeleton, noPhysics, useGrid bool

	fs.StringVar(&psdPath, "psd", "", "layered 8-bit RGB/Grayscale PSD input file")
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID for -project mode (default current)")
	fs.StringVar(&tier, "tier", "standard", "auto-rig tier for -project mode: standard, s, or s_plus")
	fs.StringVar(&outPath, "out", "", "output .inp path for -psd mode")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path for -project mode")
	fs.BoolVar(&measureOnly, "measure-only", false, "measure layers and print JSON report without writing a rig")
	fs.BoolVar(&applyRig, "apply", false, "transactionally apply generated rig via set_inochi_rig (directory -project mode)")
	fs.BoolVar(&arkit52, "arkit52", false, "enable ARKit-52 micro-expression parameters and tracking")
	fs.BoolVar(&vbridger, "vbridger", false, "enable VBridger tracking preset")
	fs.BoolVar(&enableSkeleton, "skeleton", false, "enable 2D skeleton bone hierarchy")
	fs.BoolVar(&noPhysics, "no-physics", false, "disable SimplePhysics pendulums for hair/accessories")
	fs.BoolVar(&useGrid, "grid", false, "use regular grid meshes instead of alpha-contour CDT")
	fs.StringVar(&rolesCSV, "roles", "", "comma-separated role overrides as LAYER=ROLE,...")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: auto-rig (-psd FILE.psd (-out FILE.inp | -measure-only) | -project DIR_OR_PLAN [-rev ID] [-measure-only] [-out-rig FILE.json] [-apply]) [-arkit52] [-vbridger] [-skeleton] [-no-physics] [-grid] [-roles LAYER=ROLE,...]")
	}
	if (psdPath == "" && projectPath == "") || (psdPath != "" && projectPath != "") {
		return errors.New("E_SCHEMA: auto-rig requires exactly one of -psd or -project")
	}

	roleOverrides, err := parseRoleOverridesFlag(rolesCSV)
	if err != nil {
		return err
	}

	rigOpts := autorig.RigOptions{
		DisablePhysics: noPhysics,
		EnableARKit52:  arkit52,
		EnableVBridger: vbridger,
		EnableSkeleton: enableSkeleton,
		RoleOverrides:  roleOverrides,
	}
	if useGrid {
		rigOpts.MeshMode = autorig.MeshModeGrid
	}

	if psdPath != "" {
		if measureOnly {
			report, err := pilot.MeasurePSD(psdPath, autorig.MeasureOptions{
				RoleOverrides: roleOverrides,
			})
			if err != nil {
				return err
			}
			return printJSON(report)
		}
		if strings.TrimSpace(outPath) == "" {
			return errors.New("E_SCHEMA: auto-rig -psd requires -out FILE.inp (or -measure-only)")
		}
		plan, report, err := pilot.AutoRigPSDToINP(psdPath, outPath, rigOpts)
		if err != nil {
			return err
		}
		return printJSON(struct {
			Status            string                  `json:"status"`
			Mode              string                  `json:"mode"`
			PSD               string                  `json:"psd"`
			Out               string                  `json:"out"`
			CanvasWidth       int                     `json:"canvas_width"`
			CanvasHeight      int                     `json:"canvas_height"`
			PartCount         int                     `json:"part_count"`
			GroupCount        int                     `json:"group_count"`
			ParameterCount    int                     `json:"parameter_count"`
			PendulumCount     int                     `json:"pendulum_count"`
			SkeletonBoneCount int                     `json:"skeleton_bone_count,omitempty"`
			Warnings          []autorig.HealthWarning `json:"warnings,omitempty"`
		}{
			Status:            "ok",
			Mode:              "psd_to_inp",
			PSD:               psdPath,
			Out:               outPath,
			CanvasWidth:       report.CanvasWidth,
			CanvasHeight:      report.CanvasHeight,
			PartCount:         len(plan.Parts),
			GroupCount:        len(plan.Groups),
			ParameterCount:    len(plan.Parameters),
			PendulumCount:     len(plan.Pendulums),
			SkeletonBoneCount: len(plan.Skeleton),
			Warnings:          report.Warnings,
		})
	}

	// Project mode: supports both directory workspace projects and plan/project JSON files.
	ctx := context.Background()
	info, err := os.Stat(projectPath)
	if err != nil {
		return err
	}
	var rev pilot.Revision
	var head workspace.Head
	var snap workspace.Snapshot
	isDir := info.IsDir()
	if isDir {
		store := workspace.Store{Dir: projectPath}
		var snaps []workspace.Snapshot
		head, snaps, err = store.ReadSnapshots(ctx, revID)
		if err != nil {
			return err
		}
		snap = snaps[0]
		rev = snap.Revision
	} else {
		if applyRig {
			return errors.New("E_SCHEMA: -apply requires a directory workspace project")
		}
		proj, err := pilot.Load(projectPath)
		if err != nil {
			return err
		}
		rev, err = proj.Find(revID)
		if err != nil {
			return err
		}
	}

	if measureOnly {
		report, err := measureRevisionLayers(ctx, rev, autorig.MeasureOptions{
			CanvasWidth:   rev.Width,
			CanvasHeight:  rev.Height,
			RoleOverrides: roleOverrides,
		})
		if err != nil {
			return err
		}
		return printJSON(report)
	}

	var rig *pilot.InochiRig
	var report *autorig.MeasureReport
	var tieredReport *pilot.TieredAutoRigReport
	normTier := strings.ToLower(strings.TrimSpace(tier))
	if normTier != "" && normTier != "standard" {
		rig, tieredReport, err = pilot.AutoRigTiered(ctx, rev, pilot.TieredAutoRigOptions{
			Tier:    normTier,
			AutoRig: rigOpts,
		})
		if err != nil {
			return err
		}
		report = &autorig.MeasureReport{}
	} else {
		rig, report, err = pilot.AutoRigRevision(&rev, rigOpts)
		if err != nil {
			return err
		}
	}

	if outRigPath != "" {
		raw, err := json.MarshalIndent(rig, "", "  ")
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(outRigPath), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(outRigPath, append(raw, '\n'), 0o644); err != nil {
			return err
		}
	}

	var appliedReceipt *workspace.Receipt
	if applyRig {
		store := workspace.Store{Dir: projectPath}
		req := workspace.Request{
			ProtocolVersion: "0.1",
			RequestID:       autoRigRequestID(),
			ProjectID:       head.ProjectID,
			BaseRevision:    snap.Ref.Number,
			AllowedWriteIDs: []string{workspace.RigMappingID},
			Ops: []workspace.EditOperation{{
				Op:     "set_inochi_rig",
				PartID: workspace.RigMappingID,
				Rig:    rig,
			}},
		}
		proposal, err := store.Preview(ctx, req)
		if err != nil {
			return err
		}
		receipt, _, err := store.Commit(ctx, proposal)
		if err != nil {
			return err
		}
		appliedReceipt = &receipt
	}

	return printJSON(struct {
		Status          string                  `json:"status"`
		Mode            string                  `json:"mode"`
		Project         string                  `json:"project"`
		RevisionID      string                  `json:"revision_id"`
		OutRig          string                  `json:"out_rig,omitempty"`
		Applied         bool                    `json:"applied,omitempty"`
		AppliedReceipt  *workspace.Receipt         `json:"applied_receipt,omitempty"`
		Tier            string                     `json:"tier,omitempty"`
		TierReport      *pilot.TieredAutoRigReport `json:"tier_report,omitempty"`
		ParameterCount  int                        `json:"parameter_count"`
		GroupCount      int                        `json:"group_count"`
		PendulumCount   int                        `json:"pendulum_count"`
		HasSkeleton     bool                       `json:"has_skeleton,omitempty"`
		Warnings        []autorig.HealthWarning    `json:"warnings,omitempty"`
	}{
		Status:          "ok",
		Mode:            "project_auto_rig",
		Project:         projectPath,
		RevisionID:      rev.ID,
		OutRig:          outRigPath,
		Applied:         applyRig,
		AppliedReceipt:  appliedReceipt,
		Tier:            normTier,
		TierReport:      tieredReport,
		ParameterCount:  len(rig.Parameters),
		GroupCount:      len(rig.Groups),
		PendulumCount:   len(rig.Pendulums),
		HasSkeleton:     rig.Skeleton != nil,
		Warnings:        report.Warnings,
	})
}

func measureRevisionLayers(ctx context.Context, rev pilot.Revision, opts autorig.MeasureOptions) (*autorig.MeasureReport, error) {
	var inputs []autorig.LayerInput
	for i, part := range rev.MotionParts {
		if !part.ExportEnabled {
			continue
		}
		img, _, err := pilot.RenderMotionPartAtScale(ctx, rev, part.ID, 1)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, autorig.LayerInput{
			ID:      part.ID,
			Name:    part.Name,
			Image:   img,
			OffsetX: 0,
			OffsetY: 0,
			Opacity: 1.0,
			ZOrder:  i,
		})
	}
	if len(inputs) == 0 {
		return nil, errors.New("E_INOCHI_RIG: project has no enabled motion parts to measure")
	}
	if opts.CanvasWidth <= 0 {
		opts.CanvasWidth = rev.Width
	}
	if opts.CanvasHeight <= 0 {
		opts.CanvasHeight = rev.Height
	}
	return autorig.MeasureLayers(inputs, opts)
}

func parseRoleOverridesFlag(spec string) (map[string]autorig.Role, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	out := make(map[string]autorig.Role)
	for _, entry := range strings.Split(spec, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := strings.Cut(entry, "=")
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return nil, fmt.Errorf("E_SCHEMA: invalid -roles entry %q (expected LAYER=ROLE)", entry)
		}
		role := autorig.Role(v)
		if !role.IsValid() {
			return nil, fmt.Errorf("E_SCHEMA: unknown autorig role %q in -roles", v)
		}
		out[k] = role
	}
	return out, nil
}

func autoRigRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "autorig-" + hex.EncodeToString(b[:])
}
