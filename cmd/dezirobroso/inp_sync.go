package main

import (
	"context"
	"errors"
	"flag"
	"strings"
	"time"

	"dezirobroso/internal/workspace"
)

func runSyncFromINP(args []string) error {
	fs := flag.NewFlagSet("sync-from-inp", flag.ContinueOnError)
	var inpPath, projectPath, mode, partsCSV, excludeCSV, hideReplacedCSV string
	var groupID, anchorGroup, idPrefix, rigPreset, outJSON string
	var scale int
	var stageZoom float64
	var autoHideParents, createGroup, includeEmpty, dryRun bool
	var updateMP string

	fs.StringVar(&inpPath, "inp", "", "source .inp model file")
	fs.StringVar(&projectPath, "project", "", "target Dezirobroso drawing project directory")
	fs.StringVar(&mode, "mode", "merge", "sync mode: merge, overwrite, or replace_all")
	fs.IntVar(&scale, "scale", 0, "override raster scale (0 = auto-detect)")
	fs.Float64Var(&stageZoom, "stage-zoom", 0, "override Session Stage zoom (0 = auto-detect)")
	fs.StringVar(&partsCSV, "parts", "", "comma-separated subset of .inp part names to sync")
	fs.StringVar(&excludeCSV, "exclude", "", "comma-separated .inp part names to exclude")
	fs.StringVar(&hideReplacedCSV, "hide-replaced", "", "comma-separated existing layer IDs to mark hidden=true")
	fs.BoolVar(&autoHideParents, "auto-hide-parents", false, "non-destructively hide existing parent layers replaced by split suffixes")
	fs.StringVar(&groupID, "group", "", "assign newly synced layers to this layer group ID")
	fs.BoolVar(&createGroup, "create-group", false, "create -group if it does not exist yet")
	fs.StringVar(&anchorGroup, "anchor-group", "", "prefer layers in this group ID for z-order anchor matching")
	fs.StringVar(&idPrefix, "id-prefix", "", "optional prefix for newly created layer IDs")
	fs.StringVar(&rigPreset, "rig-preset", "", "optional rig_preset ID to update visibility rules for")
	fs.StringVar(&updateMP, "update-motion-parts", "auto", "update motion_parts: auto, true, or false")
	fs.BoolVar(&includeEmpty, "include-empty", false, "include empty/transparent .inp part textures")
	fs.BoolVar(&dryRun, "dry-run", false, "preview sync diff report without modifying the project")
	fs.StringVar(&outJSON, "out-json", "", "optional JSON report output path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: sync-from-inp -inp MODEL.inp -project DIR [-mode merge|overwrite|replace_all] [-scale N] [-stage-zoom F] [-parts P1,P2] [-exclude P1,P2] [-hide-replaced L1,L2] [-auto-hide-parents] [-group ID [-create-group]] [-id-prefix PFX] [-rig-preset NAME] [-update-motion-parts auto|true|false] [-include-empty] [-dry-run] [-out-json FILE.json]")
	}
	if strings.TrimSpace(inpPath) == "" || strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: sync-from-inp requires -inp and -project")
	}

	var updateMPPtr *bool
	switch strings.ToLower(strings.TrimSpace(updateMP)) {
	case "", "auto":
	case "true", "1", "yes":
		b := true
		updateMPPtr = &b
	case "false", "0", "no":
		b := false
		updateMPPtr = &b
	default:
		return errors.New("E_SCHEMA: -update-motion-parts must be auto, true, or false")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	report, err := workspace.SyncFromINP(ctx, projectPath, workspace.SyncFromINPOptions{
		INPPath:           inpPath,
		Scale:             scale,
		StageZoom:         stageZoom,
		Mode:              mode,
		OnlyParts:         parseCSVList(partsCSV),
		ExcludeParts:      parseCSVList(excludeCSV),
		HideReplaced:      parseCSVList(hideReplacedCSV),
		AutoHideParents:   autoHideParents,
		GroupID:           groupID,
		CreateGroup:       createGroup,
		AnchorGroup:       anchorGroup,
		IDPrefix:          idPrefix,
		RigPreset:         rigPreset,
		UpdateMotionParts: updateMPPtr,
		IncludeEmpty:      includeEmpty,
		DryRun:            dryRun,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(outJSON) != "" {
		if err := writeJSONFileCLI(outJSON, report); err != nil {
			return err
		}
	}
	return printJSON(report)
}
