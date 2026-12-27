package main

import (
	"context"
	"errors"
	"flag"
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

func loadPNGAsNRGBA(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("E_SCHEMA: decode PNG %q: %w", path, err)
	}
	if nrgba, ok := img.(*image.NRGBA); ok {
		return nrgba, nil
	}
	b := img.Bounds()
	dst := image.NewNRGBA(b)
	draw.Draw(dst, b, img, b.Min, draw.Src)
	return dst, nil
}

func writeTextFileCLI(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0644)
}

// ---------------------------------------------------------------------------
// 1. hand-rig
// ---------------------------------------------------------------------------

func runHandRig(args []string) error {
	fs := flag.NewFlagSet("hand-rig", flag.ContinueOnError)
	var projectPath, revID, rigPath, side, outRigPath string
	var includeFlip, applyRig bool
	var socketZ, maxCurl float64

	def := handrig.DefaultOptions()
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&side, "side", "both", "hand side: left, right, or both")
	fs.BoolVar(&includeFlip, "flip", def.IncludeFlip, "include dual-face palm/back flip parameter")
	fs.Float64Var(&socketZ, "socket-z", def.SocketZSort, "HandSocket zSort value")
	fs.Float64Var(&maxCurl, "max-curl", def.MaxCurlDeg, "maximum finger curl angle in degrees")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit generated rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: hand-rig -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-side left|right|both] [-flip] [-socket-z F] [-max-curl F] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: hand-rig requires -project")
	}
	side = strings.ToLower(strings.TrimSpace(side))
	switch side {
	case "left", "right", "both":
	default:
		return fmt.Errorf("E_SCHEMA: invalid -side %q (expected left|right|both)", side)
	}

	ctx := context.Background()
	rev, head, snap, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	if applyRig && !isDir {
		return errors.New("E_SCHEMA: -apply requires a directory workspace project")
	}
	var rig *pilot.InochiRig
	if strings.TrimSpace(rigPath) != "" || rev.Rig != nil {
		rig, err = loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
	}

	hOpts := def
	hOpts.IncludeFlip = includeFlip
	hOpts.SocketZSort = socketZ
	hOpts.MaxCurlDeg = maxCurl

	outRig, plans, err := pilot.BuildHandRigForRevision(ctx, rev, rig, pilot.HandRigOptions{
		Side: side,
		Hand: hOpts,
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
		Side           string                 `json:"side"`
		PlanCount      int                    `json:"plan_count"`
		OutRig         string                 `json:"out_rig,omitempty"`
		Applied        bool                   `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt     `json:"applied_receipt,omitempty"`
		Plans          []*handrig.HandRigPlan `json:"plans"`
	}{
		Status:         "ok",
		Project:        projectPath,
		RevisionID:     rev.ID,
		Side:           side,
		PlanCount:      len(plans),
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Plans:          plans,
	})
}

// ---------------------------------------------------------------------------
// 2. vbridger-mouth
// ---------------------------------------------------------------------------

func runVBridgerMouth(args []string) error {
	fs := flag.NewFlagSet("vbridger-mouth", flag.ContinueOnError)
	var projectPath, revID, rigPath, outRigPath string
	var cols, rows int
	var maxOpen float64
	var vbridgerAxes, applyRig bool

	def := vbridgermouth.DefaultOptions()
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.IntVar(&cols, "cols", def.GridCols, "mouth deformer grid columns")
	fs.IntVar(&rows, "rows", def.GridRows, "mouth deformer grid rows")
	fs.Float64Var(&maxOpen, "max-open", def.MaxOpenPx, "maximum mouth open amplitude in pixels")
	fs.BoolVar(&vbridgerAxes, "vbridger", def.EnableVBridgerAxes, "emit 1D VBridger tracking axes")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit generated rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: vbridger-mouth -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-cols N] [-rows N] [-max-open F] [-vbridger=true] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: vbridger-mouth requires -project")
	}

	ctx := context.Background()
	rev, head, snap, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	if applyRig && !isDir {
		return errors.New("E_SCHEMA: -apply requires a directory workspace project")
	}
	var rig *pilot.InochiRig
	if strings.TrimSpace(rigPath) != "" || rev.Rig != nil {
		rig, err = loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
	}

	mOpts := def
	mOpts.GridCols = cols
	mOpts.GridRows = rows
	mOpts.MaxOpenPx = maxOpen
	mOpts.EnableVBridgerAxes = vbridgerAxes

	outRig, plan, err := pilot.CompileVBridgerMouthForRevision(ctx, rev, rig, pilot.VBridgerMouthOptions{
		Mouth: mOpts,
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
		Plan           *vbridgermouth.MouthPlan `json:"plan"`
	}{
		Status:         "ok",
		Project:        projectPath,
		RevisionID:     rev.ID,
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Plan:           plan,
	})
}

// ---------------------------------------------------------------------------
// 3. jelly-eye
// ---------------------------------------------------------------------------

func runJellyEye(args []string) error {
	fs := flag.NewFlagSet("jelly-eye", flag.ContinueOnError)
	var projectPath, revID, rigPath, outRigPath string
	var waveLag, jellyFreq, jellyDamping, detune float64
	var applyRig bool

	def := jellyeye.DefaultOptions()
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.Float64Var(&waveLag, "wave-lag", def.WavePhaseLag, "3-segment wave-blink phase lag")
	fs.Float64Var(&jellyFreq, "jelly-freq", def.JellyFrequency, "highlight jelly pendulum frequency")
	fs.Float64Var(&jellyDamping, "jelly-damping", def.JellyDamping, "highlight jelly pendulum damping")
	fs.Float64Var(&detune, "detune", def.HighlightDetune, "highlight frequency detune ratio")
	fs.StringVar(&outRigPath, "out-rig", "", "output InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit generated rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: jelly-eye -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-wave-lag F] [-jelly-freq F] [-jelly-damping F] [-detune F] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: jelly-eye requires -project")
	}

	ctx := context.Background()
	rev, head, snap, isDir, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	if applyRig && !isDir {
		return errors.New("E_SCHEMA: -apply requires a directory workspace project")
	}
	var rig *pilot.InochiRig
	if strings.TrimSpace(rigPath) != "" || rev.Rig != nil {
		rig, err = loadRigOrFromRev(rigPath, rev)
		if err != nil {
			return err
		}
	}

	eOpts := def
	eOpts.WavePhaseLag = waveLag
	eOpts.JellyFrequency = jellyFreq
	eOpts.JellyDamping = jellyDamping
	eOpts.HighlightDetune = detune

	outRig, plan, err := pilot.CompileJellyEyeForRevision(ctx, rev, rig, pilot.JellyEyeOptions{
		Eye: eOpts,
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
		OutRig         string                 `json:"out_rig,omitempty"`
		Applied        bool                   `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt     `json:"applied_receipt,omitempty"`
		Plan           *jellyeye.JellyEyePlan `json:"plan"`
	}{
		Status:         "ok",
		Project:        projectPath,
		RevisionID:     rev.ID,
		OutRig:         outRigPath,
		Applied:        applyRig,
		AppliedReceipt: appliedReceipt,
		Plan:           plan,
	})
}

// ---------------------------------------------------------------------------
// 4. joint-cap
// ---------------------------------------------------------------------------

func runJointCap(args []string) error {
	fs := flag.NewFlagSet("joint-cap", flag.ContinueOnError)
	var inPNG, projectPath, revID, partID, kind, outDir, groupID, vectorMode string
	var cx, cy, radius, overlap float64
	var bleed int
	var crease, commit, keepSourceVisible bool

	def := jointcap.DefaultOptions()
	fs.StringVar(&inPNG, "in", "", "input limb/finger PNG file")
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&partID, "part", "", "part ID or name when using -project")
	fs.StringVar(&kind, "kind", string(def.Kind), "joint kind: elbow, knee, wrist, shoulder, or finger")
	fs.Float64Var(&cx, "cx", 0, "optional joint center X (0 = auto-centroid)")
	fs.Float64Var(&cy, "cy", 0, "optional joint center Y (0 = auto-centroid)")
	fs.Float64Var(&radius, "radius", 0, "optional capsule cap radius in px (0 = width*overlap)")
	fs.Float64Var(&overlap, "overlap", def.OverlapRatio, "capsule overlap ratio relative to limb width")
	fs.IntVar(&bleed, "bleed", def.BleedMarginPx, "RGB alpha-bleed margin in pixels")
	fs.BoolVar(&crease, "crease", def.GenerateCrease, "generate optional multiply crease layer PNG")
	fs.StringVar(&outDir, "out-dir", "", "output directory for proximal.png, distal.png, crease.png, report.json")
	fs.BoolVar(&commit, "commit", false, "commit split capsule layers back into -project directory")
	fs.BoolVar(&keepSourceVisible, "keep-source-visible", false, "keep original source layer visible when committing")
	fs.StringVar(&groupID, "group", "", "optional layer group ID when committing to -project")
	fs.StringVar(&vectorMode, "vector-mode", "auto", "commit mode for vector layers: auto|vector|raster")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: joint-cap (-in PART.png | -project DIR_OR_PLAN [-rev ID] -part ID [-commit] [-keep-source-visible] [-group ID]) [-kind elbow|knee|wrist|shoulder|finger] [-cx F -cy F] [-radius F] [-overlap F] [-bleed N] [-crease=true] [-out-dir DIR]")
	}
	if strings.TrimSpace(outDir) == "" && !commit {
		return errors.New("E_SCHEMA: joint-cap requires -out-dir (or -commit with -project)")
	}
	hasIn := strings.TrimSpace(inPNG) != ""
	hasProj := strings.TrimSpace(projectPath) != ""
	if hasIn == hasProj {
		return errors.New("E_SCHEMA: joint-cap requires exactly one of -in or -project")
	}
	if commit && !hasProj {
		return errors.New("E_SCHEMA: joint-cap -commit requires -project")
	}
	kind = strings.ToLower(strings.TrimSpace(kind))
	switch jointcap.JointKind(kind) {
	case jointcap.JointElbow, jointcap.JointKnee, jointcap.JointWrist, jointcap.JointShoulder, jointcap.JointFinger:
	default:
		return fmt.Errorf("E_SCHEMA: invalid -kind %q (expected elbow|knee|wrist|shoulder|finger)", kind)
	}

	capOpts := def
	capOpts.Kind = jointcap.JointKind(kind)
	capOpts.JointCenter = [2]float64{cx, cy}
	capOpts.AutoCenter = (cx == 0 && cy == 0)
	capOpts.RadiusPx = radius
	capOpts.OverlapRatio = overlap
	capOpts.BleedMarginPx = bleed
	capOpts.GenerateCrease = crease

	var res *jointcap.SplitResult
	var err error
	var canvasRect image.Rectangle
	var resolvedPartID string
	var sourceLayerIDs []string
	var isDir bool
	ctx := context.Background()
	if hasIn {
		img, loadErr := loadPNGAsNRGBA(inPNG)
		if loadErr != nil {
			return loadErr
		}
		res, err = jointcap.SplitJointCapsule(img, capOpts)
		if err != nil {
			return fmt.Errorf("E_INOCHI_RIG: joint capsule split: %w", err)
		}
	} else {
		if strings.TrimSpace(partID) == "" {
			return errors.New("E_SCHEMA: joint-cap with -project requires -part")
		}
		rev, _, _, dirFlag, loadErr := loadProjectOrPlanRevision(ctx, projectPath, revID)
		if loadErr != nil {
			return loadErr
		}
		isDir = dirFlag
		if commit && !isDir {
			return errors.New("E_SCHEMA: joint-cap -commit requires a directory workspace project")
		}
		res, canvasRect, resolvedPartID, sourceLayerIDs, err = pilot.SplitJointCapsuleOnRevisionWithBounds(ctx, rev, pilot.JointCapRigOptions{
			PartID:  partID,
			Capsule: capOpts,
		})
		if err != nil {
			return err
		}
	}

	var proxPath, distPath, creasePath string
	if strings.TrimSpace(outDir) != "" {
		if err := os.MkdirAll(outDir, 0755); err != nil {
			return err
		}
		proxPath = filepath.Join(outDir, "proximal.png")
		distPath = filepath.Join(outDir, "distal.png")
		if err := writePNGImageFile(proxPath, res.Proximal); err != nil {
			return err
		}
		if err := writePNGImageFile(distPath, res.Distal); err != nil {
			return err
		}
		if res.Crease != nil {
			creasePath = filepath.Join(outDir, "crease.png")
			if err := writePNGImageFile(creasePath, res.Crease); err != nil {
				return err
			}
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
				Mode:              pilot.VectorSplitCapsule,
				ClipMode:          pilot.VectorClipMask,
				Capsule:           capOpts,
				GroupID:           groupID,
				KeepSourceVisible: keepSourceVisible,
			}, workspace.VectorSplitCommitOptions{
				Summary: fmt.Sprintf("joint-cap vector %s (%s)", partID, kind),
			})
			if err != nil {
				return err
			}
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
			projectCommit, err = workspace.CommitSplitLayers(ctx, projectPath, specs, workspace.CommitSplitOptions{
				Summary:           fmt.Sprintf("joint-cap %s (%s)", stem, kind),
				SourcePartID:      resolvedPartID,
				SourceLayerIDs:    sourceLayerIDs,
				HideSources:       !keepSourceVisible,
				GroupID:           groupID,
				CreateGroup:       groupID != "",
				UpdateMotionParts: true,
				UpdateRigPivots:   true,
			})
			if err != nil {
				return err
			}
		}
	}

	summary := struct {
		Status               string                             `json:"status"`
		Kind                 string                             `json:"kind"`
		OutDir               string                             `json:"out_dir,omitempty"`
		ProximalPNG          string                             `json:"proximal_png,omitempty"`
		DistalPNG            string                             `json:"distal_png,omitempty"`
		CreasePNG            string                             `json:"crease_png,omitempty"`
		JointCenter          [2]float64                         `json:"joint_center"`
		AxisDir              [2]float64                         `json:"axis_dir"`
		RadiusPx             float64                            `json:"radius_px"`
		LimbWidthPx          float64                            `json:"limb_width_px"`
		OverlapRatio         float64                            `json:"overlap_ratio"`
		MaxRotationTestedDeg float64                            `json:"max_rotation_tested_deg"`
		ZeroGapVerified      bool                               `json:"zero_gap_verified"`
		ProjectCommit        *workspace.CommitSplitReport       `json:"project_commit,omitempty"`
		VectorCommit         *workspace.VectorSplitCommitReport `json:"vector_commit,omitempty"`
	}{
		Status:               "ok",
		Kind:                 kind,
		OutDir:               outDir,
		ProximalPNG:          proxPath,
		DistalPNG:            distPath,
		CreasePNG:            creasePath,
		JointCenter:          res.JointCenter,
		AxisDir:              res.AxisDir,
		RadiusPx:             res.RadiusPx,
		LimbWidthPx:          res.LimbWidthPx,
		OverlapRatio:         res.OverlapRatio,
		MaxRotationTestedDeg: res.MaxRotationTestedDeg,
		ZeroGapVerified:      res.ZeroGapVerified,
		ProjectCommit:        projectCommit,
		VectorCommit:         vectorCommit,
	}
	if strings.TrimSpace(outDir) != "" {
		if err := writeJSONFileCLI(filepath.Join(outDir, "report.json"), summary); err != nil {
			return err
		}
	}
	return printJSON(summary)
}

// ---------------------------------------------------------------------------
// 5. outfit-packer
// ---------------------------------------------------------------------------

func runOutfitPacker(args []string) error {
	fs := flag.NewFlagSet("outfit-packer", flag.ContinueOnError)
	var outfitsCSV, inpPath, mergeINPsCSV, outINPPath, switchParam, outJSONPath string
	var dedupHash, compactAtlas bool
	var atlasSize, atlasPad int

	def := outfitpacker.DefaultOptions()
	fs.StringVar(&outfitsCSV, "outfits", "", "comma-separated NAME=DIR_OR_PLAN outfit entries")
	fs.StringVar(&inpPath, "inp", "", "combined multi-outfit .inp file to analyze or compact")
	fs.StringVar(&mergeINPsCSV, "merge-inps", "", "comma-separated NAME=FILE.inp entries to merge into -out-inp")
	fs.StringVar(&outINPPath, "out-inp", "", "output .inp path for -merge-inps or -compact-atlas")
	fs.BoolVar(&compactAtlas, "compact-atlas", false, "pack eligible textures into shared MaxRects PNG atlases (with -inp and -out-inp)")
	fs.IntVar(&atlasSize, "atlas-size", 2048, "maximum atlas page size in pixels for -compact-atlas")
	fs.IntVar(&atlasPad, "atlas-pad", 2, "padding in pixels between packed sprites for -compact-atlas")
	fs.StringVar(&switchParam, "switch-param", def.SwitchParamName, "switch parameter name for outfit visibility")
	fs.BoolVar(&dedupHash, "dedup-hash", def.DeduplicateByHash, "deduplicate identical textures by SHA-256 hash")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: outfit-packer (-outfits NAME=DIR_OR_PLAN,... | -inp FILE.inp [-compact-atlas -out-inp OUT.inp [-atlas-size N] [-atlas-pad N]] | -merge-inps NAME=A.inp,NAME2=B.inp -out-inp MERGED.inp) [-switch-param NAME] [-dedup-hash=true] [-out-json FILE.json]")
	}
	hasOutfits := strings.TrimSpace(outfitsCSV) != ""
	hasINP := strings.TrimSpace(inpPath) != ""
	hasMerge := strings.TrimSpace(mergeINPsCSV) != ""
	modeCount := 0
	if hasOutfits {
		modeCount++
	}
	if hasINP {
		modeCount++
	}
	if hasMerge {
		modeCount++
	}
	if modeCount != 1 {
		return errors.New("E_SCHEMA: outfit-packer requires exactly one of -outfits, -inp, or -merge-inps")
	}

	pOpts := def
	pOpts.SwitchParamName = strings.TrimSpace(switchParam)
	pOpts.DeduplicateByHash = dedupHash

	if hasMerge {
		if strings.TrimSpace(outINPPath) == "" {
			return errors.New("E_SCHEMA: outfit-packer -merge-inps requires -out-inp")
		}
		entries := parseCSVList(mergeINPsCSV)
		inputs := make([]outfitpacker.NamedINP, 0, len(entries))
		for _, entry := range entries {
			name, path, ok := strings.Cut(entry, "=")
			name = strings.TrimSpace(name)
			path = strings.TrimSpace(path)
			if !ok || name == "" || path == "" {
				return fmt.Errorf("E_SCHEMA: invalid -merge-inps entry %q (expected NAME=FILE.inp)", entry)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			inputs = append(inputs, outfitpacker.NamedINP{Name: name, Data: data})
		}
		report, err := pilot.MergeOutfitsINPFiles(inputs, outINPPath, pOpts)
		if err != nil {
			return err
		}
		if strings.TrimSpace(outJSONPath) != "" {
			if err := writeJSONFileCLI(outJSONPath, report); err != nil {
				return err
			}
		}
		return printJSON(struct {
			Status  string                   `json:"status"`
			OutINP  string                   `json:"out_inp"`
			OutJSON string                   `json:"out_json,omitempty"`
			Report  *outfitpacker.PackReport `json:"report"`
		}{
			Status:  "ok",
			OutINP:  outINPPath,
			OutJSON: outJSONPath,
			Report:  report,
		})
	}

	if hasINP && compactAtlas {
		if strings.TrimSpace(outINPPath) == "" {
			return errors.New("E_SCHEMA: outfit-packer -compact-atlas requires -out-inp")
		}
		atlasReport, err := pilot.CompactINPAtlasesFile(inpPath, outINPPath, outfitpacker.AtlasOptions{
			MaxAtlasSize: atlasSize,
			PaddingPx:    atlasPad,
		})
		if err != nil {
			return err
		}
		if strings.TrimSpace(outJSONPath) != "" {
			if err := writeJSONFileCLI(outJSONPath, atlasReport); err != nil {
				return err
			}
		}
		return printJSON(struct {
			Status  string                    `json:"status"`
			OutINP  string                    `json:"out_inp"`
			OutJSON string                    `json:"out_json,omitempty"`
			Atlas   *outfitpacker.AtlasReport `json:"atlas"`
		}{
			Status:  "ok",
			OutINP:  outINPPath,
			OutJSON: outJSONPath,
			Atlas:   atlasReport,
		})
	}

	var report *outfitpacker.PackReport
	var err error
	if hasINP {
		report, err = pilot.PackOutfitsINP(inpPath, pOpts)
		if err != nil {
			return err
		}
	} else {
		ctx := context.Background()
		entries := parseCSVList(outfitsCSV)
		inputs := make([]pilot.OutfitRevisionInput, 0, len(entries))
		for _, entry := range entries {
			name, path, ok := strings.Cut(entry, "=")
			name = strings.TrimSpace(name)
			path = strings.TrimSpace(path)
			if !ok || name == "" || path == "" {
				return fmt.Errorf("E_SCHEMA: invalid -outfits entry %q (expected NAME=DIR_OR_PLAN)", entry)
			}
			rev, _, _, _, loadErr := loadProjectOrPlanRevision(ctx, path, "")
			if loadErr != nil {
				return loadErr
			}
			inputs = append(inputs, pilot.OutfitRevisionInput{
				Name:     name,
				Label:    name,
				Revision: rev,
			})
		}
		report, err = pilot.PackOutfitsForRevisions(ctx, inputs, pilot.OutfitPackOptions{Pack: pOpts})
		if err != nil {
			return err
		}
	}

	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, report); err != nil {
			return err
		}
	}

	return printJSON(struct {
		Status  string                   `json:"status"`
		OutJSON string                   `json:"out_json,omitempty"`
		Report  *outfitpacker.PackReport `json:"report"`
	}{
		Status:  "ok",
		OutJSON: outJSONPath,
		Report:  report,
	})
}

// ---------------------------------------------------------------------------
// 6. tier-audit
// ---------------------------------------------------------------------------

func runTierAudit(args []string) error {
	fs := flag.NewFlagSet("tier-audit", flag.ContinueOnError)
	var inpPath, projectPath, revID, rigPath, outJSONPath, outMDPath string

	fs.StringVar(&inpPath, "inp", "", "exported .inp model file to audit")
	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output JSON report path")
	fs.StringVar(&outMDPath, "out-md", "", "optional output Markdown scorecard path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: tier-audit (-inp FILE.inp | -project DIR_OR_PLAN [-rev ID] [-rig FILE.json]) [-out-json FILE.json] [-out-md FILE.md]")
	}
	hasINP := strings.TrimSpace(inpPath) != ""
	hasProj := strings.TrimSpace(projectPath) != ""
	if hasINP == hasProj {
		return errors.New("E_SCHEMA: tier-audit requires exactly one of -inp or -project")
	}

	var report *tieraudit.TierReport
	var err error
	if hasINP {
		report, err = pilot.AuditCommercialTierINP(inpPath)
		if err != nil {
			return err
		}
	} else {
		ctx := context.Background()
		rev, _, _, _, loadErr := loadProjectOrPlanRevision(ctx, projectPath, revID)
		if loadErr != nil {
			return loadErr
		}
		var rig *pilot.InochiRig
		if strings.TrimSpace(rigPath) != "" || rev.Rig != nil {
			rig, err = loadRigOrFromRev(rigPath, rev)
			if err != nil {
				return err
			}
		}
		report, err = pilot.AuditCommercialTierOnRevision(ctx, rev, rig, pilot.TierAuditOptions{})
		if err != nil {
			return err
		}
	}

	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, report); err != nil {
			return err
		}
	}
	if strings.TrimSpace(outMDPath) != "" {
		md := tieraudit.RenderMarkdownReport(report)
		if err := writeTextFileCLI(outMDPath, md); err != nil {
			return err
		}
	}

	return printJSON(struct {
		Status  string                `json:"status"`
		Grade   tieraudit.TierGrade   `json:"grade"`
		Score   float64               `json:"overall_score"`
		OutJSON string                `json:"out_json,omitempty"`
		OutMD   string                `json:"out_md,omitempty"`
		Report  *tieraudit.TierReport `json:"report"`
	}{
		Status:  "ok",
		Grade:   report.Grade,
		Score:   report.OverallScore,
		OutJSON: outJSONPath,
		OutMD:   outMDPath,
		Report:  report,
	})
}
