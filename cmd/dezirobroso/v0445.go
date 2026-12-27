package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"strings"

	"dezirobroso/internal/cornersynth"
	"dezirobroso/internal/partinpaint"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/rigmirror"
	"dezirobroso/internal/rigreview"
	"dezirobroso/internal/workspace"
)

// ---------------------------------------------------------------------------
// 1. split-parity
// ---------------------------------------------------------------------------

func runSplitParity(args []string) error {
	fs := flag.NewFlagSet("split-parity", flag.ContinueOnError)
	var beforePath, afterPath, beforePNG, afterPNG, outJSONPath string

	fs.StringVar(&beforePath, "before", "", "before .inp model file")
	fs.StringVar(&afterPath, "after", "", "after .inp model file")
	fs.StringVar(&beforePNG, "before-png", "", "optional before rendered PNG for pixel parity")
	fs.StringVar(&afterPNG, "after-png", "", "optional after rendered PNG for pixel parity")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: split-parity -before BEFORE.inp -after AFTER.inp [-before-png A.png -after-png B.png] [-out-json FILE.json]")
	}
	if strings.TrimSpace(beforePath) == "" || strings.TrimSpace(afterPath) == "" {
		return errors.New("E_SCHEMA: split-parity requires -before and -after")
	}
	if (beforePNG != "") != (afterPNG != "") {
		return errors.New("E_SCHEMA: split-parity requires both -before-png and -after-png when comparing renders")
	}

	report, err := rigreview.AuditSplitParity(beforePath, afterPath, rigreview.SplitParityOptions{})
	if err != nil {
		return err
	}

	if beforePNG != "" && afterPNG != "" {
		bImg, err := loadPNGAsNRGBA(beforePNG)
		if err != nil {
			return err
		}
		aImg, err := loadPNGAsNRGBA(afterPNG)
		if err != nil {
			return err
		}
		stats, err := rigreview.AuditImageParity(bImg, aImg)
		if err != nil {
			return err
		}
		report.ImageParity = &stats
	}

	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, report); err != nil {
			return err
		}
	}
	return printJSON(report)
}

// ---------------------------------------------------------------------------
// 2. combo-stress
// ---------------------------------------------------------------------------

func runComboStress(args []string) error {
	fs := flag.NewFlagSet("combo-stress", flag.ContinueOnError)
	var modelPath, outJSONPath, outTimelinePath string
	var maxCombos int
	var minArea, maxDisp float64

	fs.StringVar(&modelPath, "model", "", "input .inp model file")
	fs.IntVar(&maxCombos, "max-combos", 32, "maximum extreme corner combinations to evaluate")
	fs.Float64Var(&minArea, "min-area", 0.02, "minimum acceptable signed triangle area ratio")
	fs.Float64Var(&maxDisp, "max-disp", 180.0, "maximum acceptable combined vertex displacement in px")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")
	fs.StringVar(&outTimelinePath, "out-timeline", "", "optional output timeline JSON path containing stress poses")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: combo-stress -model IN.inp [-max-combos N] [-min-area F] [-max-disp F] [-out-json FILE.json] [-out-timeline FILE.json]")
	}
	if strings.TrimSpace(modelPath) == "" {
		return errors.New("E_SCHEMA: combo-stress requires -model")
	}

	report, err := rigreview.AuditComboStress(modelPath, rigreview.ComboStressOptions{
		MaxCombos:         maxCombos,
		MinAreaRatio:      minArea,
		MaxCombinedDispPx: maxDisp,
	})
	if err != nil {
		return err
	}

	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, report); err != nil {
			return err
		}
	}
	if strings.TrimSpace(outTimelinePath) != "" {
		frames := make([]map[string]any, 0, len(report.Poses))
		for _, p := range report.Poses {
			frames = append(frames, map[string]any{
				"name": p.Name,
				"pose": p.Params,
			})
		}
		timeline := map[string]any{
			"fps":    30,
			"frames": frames,
		}
		if err := writeJSONFileCLI(outTimelinePath, timeline); err != nil {
			return err
		}
	}
	return printJSON(report)
}

// ---------------------------------------------------------------------------
// 3. rig-mirror
// ---------------------------------------------------------------------------

func runRigMirror(args []string) error {
	fs := flag.NewFlagSet("rig-mirror", flag.ContinueOnError)
	var projectPath, revID, rigPath, dirStr, outRigPath string
	var detune float64
	var applyRig bool

	def := rigmirror.DefaultOptions()
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&dirStr, "dir", string(def.Direction), "mirror direction: left_to_right or right_to_left")
	fs.Float64Var(&detune, "detune", def.DetuneRatio, "bilateral pendulum frequency detune ratio")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit mirrored rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: rig-mirror -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-dir left_to_right|right_to_left] [-detune F] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: rig-mirror requires -project")
	}
	dir := rigmirror.Direction(strings.ToLower(strings.TrimSpace(dirStr)))
	if dir != rigmirror.DirLeftToRight && dir != rigmirror.DirRightToLeft {
		return fmt.Errorf("E_SCHEMA: invalid -dir %q (expected left_to_right|right_to_left)", dirStr)
	}

	ctx := context.Background()
	rev, head, snap, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	if applyRig && !isDir {
		return errors.New("E_SCHEMA: -apply requires a directory workspace project")
	}
	rig, err := loadRigOrFromRev(rigPath, rev)
	if err != nil {
		return err
	}

	outRig, report, err := pilot.MirrorRigSymmetry(ctx, rev, rig, pilot.RigMirrorOptions{
		Direction:       dir,
		DetuneRatio:     detune,
		MirrorDeforms:   true,
		MirrorChannels:  true,
		MirrorPendulums: true,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(outRigPath) != "" {
		if err := writeRigJSONFile(outRigPath, outRig); err != nil {
			return err
		}
	}
	var appliedReceipt *workspace.Receipt
	if applyRig {
		receipt, err := applyRigToWorkspace(ctx, projectPath, head, snap, outRig)
		if err != nil {
			return err
		}
		appliedReceipt = receipt
	}

	return printJSON(struct {
		Status         string                 `json:"status"`
		Project        string                 `json:"project"`
		RevisionID     string                 `json:"revision_id"`
		Direction      rigmirror.Direction    `json:"direction"`
		OutRig         string                 `json:"out_rig,omitempty"`
		Applied        bool                   `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt     `json:"applied_receipt,omitempty"`
		Report         *rigmirror.MirrorReport `json:"report"`
	}{
		Status:         "ok",
		Project:        projectPath,
		RevisionID:     rev.ID,
		Direction:      dir,
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Report:         report,
	})
}

// ---------------------------------------------------------------------------
// 4. corner-synth
// ---------------------------------------------------------------------------

func runCornerSynth(args []string) error {
	fs := flag.NewFlagSet("corner-synth", flag.ContinueOnError)
	var projectPath, revID, rigPath, paramsCSV, outRigPath string
	var damping float64
	var preserveExisting, applyRig bool

	def := cornersynth.DefaultOptions()
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&paramsCSV, "params", "", "comma-separated 2D parameter IDs/names to synthesize (default all)")
	fs.Float64Var(&damping, "damping", def.CornerDamping, "corner combination damping factor")
	fs.BoolVar(&preserveExisting, "preserve-existing", def.PreserveExisting, "skip corners that already have non-zero offsets")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit updated rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: corner-synth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-params P1,P2] [-damping F] [-preserve-existing] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: corner-synth requires -project")
	}

	ctx := context.Background()
	rev, head, snap, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	if applyRig && !isDir {
		return errors.New("E_SCHEMA: -apply requires a directory workspace project")
	}
	rig, err := loadRigOrFromRev(rigPath, rev)
	if err != nil {
		return err
	}

	sOpts := def
	sOpts.CornerDamping = damping
	sOpts.PreserveExisting = preserveExisting

	outRig, report, err := pilot.SynthesizeRigCorners(ctx, rev, rig, pilot.CornerSynthRigOptions{
		Params: parseCSVList(paramsCSV),
		Synth:  sOpts,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(outRigPath) != "" {
		if err := writeRigJSONFile(outRigPath, outRig); err != nil {
			return err
		}
	}
	var appliedReceipt *workspace.Receipt
	if applyRig {
		receipt, err := applyRigToWorkspace(ctx, projectPath, head, snap, outRig)
		if err != nil {
			return err
		}
		appliedReceipt = receipt
	}

	return printJSON(struct {
		Status         string                   `json:"status"`
		Project        string                   `json:"project"`
		RevisionID     string                   `json:"revision_id"`
		OutRig         string                   `json:"out_rig,omitempty"`
		Applied        bool                     `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt       `json:"applied_receipt,omitempty"`
		Report         *cornersynth.SynthReport `json:"report"`
	}{
		Status:         "ok",
		Project:        projectPath,
		RevisionID:     rev.ID,
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Report:         report,
	})
}

// ---------------------------------------------------------------------------
// 5. part-inpaint
// ---------------------------------------------------------------------------

func runPartInpaint(args []string) error {
	fs := flag.NewFlagSet("part-inpaint", flag.ContinueOnError)
	var inPNG, occluderPNG, projectPath, revID, partID, occluderPartID, outPath, outOverlayPath, groupID, vectorMode string
	var expandPx int
	var noExcludeDark, commit, replaceSource bool

	def := partinpaint.DefaultOptions()
	fs.StringVar(&inPNG, "in", "", "input base part PNG file")
	fs.StringVar(&occluderPNG, "occluder", "", "optional occluder mask PNG file")
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&partID, "part", "", "base part ID or name when using -project")
	fs.StringVar(&occluderPartID, "occluder-part", "", "optional occluder part ID or name when using -project")
	fs.IntVar(&expandPx, "expand", def.ExpandPx, "maximum inpaint expansion distance in pixels")
	fs.BoolVar(&noExcludeDark, "no-exclude-dark", false, "include dark lineart pixels when seeding/smoothing")
	fs.StringVar(&outPath, "out", "", "output inpainted PNG file")
	fs.StringVar(&outOverlayPath, "out-overlay", "", "optional output visual review overlay PNG file")
	fs.BoolVar(&commit, "commit", false, "commit inpainted backing layer back into -project directory")
	fs.BoolVar(&replaceSource, "replace-source", false, "hide source layer and replace motion part when committing")
	fs.StringVar(&groupID, "group", "", "optional layer group ID when committing to -project")
	fs.StringVar(&vectorMode, "vector-mode", "auto", "commit mode for vector layers: auto|vector|raster")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: part-inpaint (-in BASE.png [-occluder MASK.png] | -project DIR_OR_PLAN [-rev ID] -part ID [-occluder-part ID] [-commit] [-replace-source] [-group ID]) [-expand N] [-no-exclude-dark] [-out FILE.png] [-out-overlay FILE.png]")
	}
	if strings.TrimSpace(outPath) == "" && !commit {
		return errors.New("E_SCHEMA: part-inpaint requires -out (or -commit with -project)")
	}
	hasIn := strings.TrimSpace(inPNG) != ""
	hasProj := strings.TrimSpace(projectPath) != ""
	if hasIn == hasProj {
		return errors.New("E_SCHEMA: part-inpaint requires exactly one of -in or -project")
	}
	if commit && !hasProj {
		return errors.New("E_SCHEMA: part-inpaint -commit requires -project")
	}

	opts := def
	opts.ExpandPx = expandPx
	opts.ExcludeDarkLineart = !noExcludeDark

	var res *partinpaint.InpaintResult
	var err error
	var canvasRect image.Rectangle
	var resolvedPartID string
	var sourceLayerIDs []string
	ctx := context.Background()
	if hasIn {
		baseImg, loadErr := loadPNGAsNRGBA(inPNG)
		if loadErr != nil {
			return loadErr
		}
		if strings.TrimSpace(occluderPNG) != "" {
			loadedOcc, occErr := loadPNGAsNRGBA(occluderPNG)
			if occErr != nil {
				return occErr
			}
			res, err = partinpaint.InpaintOccluded(baseImg, loadedOcc, opts)
		} else {
			res, err = partinpaint.InpaintOccluded(baseImg, nil, opts)
		}
		if err != nil {
			return fmt.Errorf("E_INOCHI_RIG: part inpaint: %w", err)
		}
	} else {
		if strings.TrimSpace(partID) == "" {
			return errors.New("E_SCHEMA: part-inpaint with -project requires -part")
		}
		rev, _, _, isDir, loadErr := loadProjectOrPlanRevision(ctx, projectPath, revID)
		if loadErr != nil {
			return loadErr
		}
		if commit && !isDir {
			return errors.New("E_SCHEMA: part-inpaint -commit requires a directory workspace project")
		}
		res, canvasRect, resolvedPartID, sourceLayerIDs, err = pilot.InpaintPartOnRevisionWithBounds(ctx, rev, pilot.PartInpaintRigOptions{
			PartID:         partID,
			OccluderPartID: occluderPartID,
			Inpaint:        opts,
		})
		if err != nil {
			return err
		}
	}

	if strings.TrimSpace(outPath) != "" {
		if err := writePNGImageFile(outPath, res.Filled); err != nil {
			return err
		}
	}
	if strings.TrimSpace(outOverlayPath) != "" && res.Overlay != nil {
		if err := writePNGImageFile(outOverlayPath, res.Overlay); err != nil {
			return err
		}
	}

	var projectCommit *workspace.CommitSplitReport
	var vectorCommit *workspace.VectorSplitCommitReport
	if commit {
		useVector := false
		vm := strings.ToLower(strings.TrimSpace(vectorMode))
		if vm == "vector" {
			useVector = true
		} else if vm != "raster" {
			if rev, _, _, _, rerr := loadProjectOrPlanRevision(ctx, projectPath, revID); rerr == nil {
				if _, l, _, lerr := pilot.ResolveLayerOrMotionPart(rev, partID); lerr == nil && pilot.IsVectorLayer(l) {
					useVector = true
				}
			}
		}
		if useVector {
			vectorCommit, err = workspace.CommitVectorSplit(ctx, projectPath, pilot.VectorSplitOptions{
				Target:            partID,
				Mode:              pilot.VectorSplitUnderpaint,
				OccluderTarget:    occluderPartID,
				Inpaint:           opts,
				GroupID:           groupID,
				KeepSourceVisible: !replaceSource,
			}, workspace.VectorSplitCommitOptions{
				Summary: fmt.Sprintf("part-inpaint vector %s", partID),
			})
			if err != nil {
				return err
			}
		} else {
			stem := resolvedPartID
			if len(sourceLayerIDs) > 0 {
				stem = sourceLayerIDs[0]
			}
			projectCommit, err = workspace.CommitSplitLayers(ctx, projectPath, []workspace.SplitLayerSpec{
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
			if err != nil {
				return err
			}
		}
	}

	return printJSON(struct {
		Status        string                             `json:"status"`
		Out           string                             `json:"out,omitempty"`
		OutOverlay    string                             `json:"out_overlay,omitempty"`
		FilledPixels  int                                `json:"filled_pixels"`
		ExpandPx      int                                `json:"expand_px"`
		Bounds        [4]int                             `json:"bounds"`
		ProjectCommit *workspace.CommitSplitReport       `json:"project_commit,omitempty"`
		VectorCommit  *workspace.VectorSplitCommitReport `json:"vector_commit,omitempty"`
	}{
		Status:        "ok",
		Out:           outPath,
		OutOverlay:    outOverlayPath,
		FilledPixels:  res.FilledPixels,
		ExpandPx:      res.ExpandPx,
		Bounds:        [4]int{res.Bounds.Min.X, res.Bounds.Min.Y, res.Bounds.Max.X, res.Bounds.Max.Y},
		ProjectCommit: projectCommit,
		VectorCommit:  vectorCommit,
	})
}

// marshalReportToMap round-trips a Go struct through JSON into a map[string]any
// so extra fields (split_parity / combo_stress) can be attached cleanly to rig-audit output.
func marshalReportToMap(v any) (map[string]any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}
