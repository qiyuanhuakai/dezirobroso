package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dezirobroso/internal/adaptmesh"
	"dezirobroso/internal/corrmesh"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/rigdoctor"
	"dezirobroso/internal/sideguide"
	"dezirobroso/internal/turnaround"
	"dezirobroso/internal/workspace"
)

func parseHexRGB32(raw string) ([3]float32, error) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if len(s) != 6 {
		return [3]float32{}, fmt.Errorf("E_SCHEMA: invalid -rim-color %q (expected #RRGGBB)", raw)
	}
	r, err := strconv.ParseUint(s[0:2], 16, 8)
	if err != nil {
		return [3]float32{}, fmt.Errorf("E_SCHEMA: invalid -rim-color %q: %w", raw, err)
	}
	g, err := strconv.ParseUint(s[2:4], 16, 8)
	if err != nil {
		return [3]float32{}, fmt.Errorf("E_SCHEMA: invalid -rim-color %q: %w", raw, err)
	}
	b, err := strconv.ParseUint(s[4:6], 16, 8)
	if err != nil {
		return [3]float32{}, fmt.Errorf("E_SCHEMA: invalid -rim-color %q: %w", raw, err)
	}
	return [3]float32{float32(r) / 255.0, float32(g) / 255.0, float32(b) / 255.0}, nil
}

func parseZSortOverridesCSV(raw string) ([]inochi.NodeOverride, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var out []inochi.NodeOverride
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, fmt.Errorf("E_SCHEMA: invalid -zsort entry %q (expected UUID=VAL)", entry)
		}
		uuid64, err := strconv.ParseUint(strings.TrimSpace(k), 10, 32)
		if err != nil {
			return nil, fmt.Errorf("E_SCHEMA: invalid -zsort UUID %q: %w", k, err)
		}
		val, err := strconv.ParseFloat(strings.TrimSpace(v), 32)
		if err != nil {
			return nil, fmt.Errorf("E_SCHEMA: invalid -zsort value %q: %w", v, err)
		}
		out = append(out, inochi.NodeOverride{
			UUID:  uint32(uuid64),
			Mask:  inochi.NodeMaskZSort,
			ZSort: float32(val),
		})
	}
	return out, nil
}

func writeJSONFileCLI(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func mergeRoleOverrideMaps(dst, src map[string]string) map[string]string {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]string, len(src))
	}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// ---------------------------------------------------------------------------
// 1. turnaround-compile
// ---------------------------------------------------------------------------

func runTurnaroundCompile(args []string) error {
	fs := flag.NewFlagSet("turnaround-compile", flag.ContinueOnError)
	var frontPath, frontRevID, sidePath, sideRevID string
	var frontRigPath, sideRigPath, rolesCSV, outRigPath, outINPPath string
	var handoffYaw, spread float64
	var mirrorLeft, applyRig bool

	fs.StringVar(&frontPath, "front", "", "front project directory or plan JSON file")
	fs.StringVar(&frontRevID, "front-rev", "", "front revision ID (default current)")
	fs.StringVar(&sidePath, "side", "", "optional side-profile project directory or plan JSON file")
	fs.StringVar(&sideRevID, "side-rev", "", "side revision ID (default current)")
	fs.StringVar(&frontRigPath, "front-rig", "", "optional front InochiRig JSON file")
	fs.StringVar(&sideRigPath, "side-rig", "", "optional side InochiRig JSON file")
	fs.Float64Var(&handoffYaw, "handoff-yaw", turnaround.DefaultHandoffYawDeg, "handoff yaw cutover angle in degrees")
	fs.Float64Var(&spread, "spread", turnaround.DefaultStaggerSpreadDeg, "staggered handoff spread in degrees")
	fs.BoolVar(&mirrorLeft, "mirror-left", true, "mirror right side profile to synthesize left profile")
	fs.StringVar(&rolesCSV, "roles", "", "comma-separated LAYER=ROLE semantic overrides")
	fs.StringVar(&outRigPath, "out-rig", "", "output combined InochiRig JSON path")
	fs.StringVar(&outINPPath, "out-inp", "", "output combined stock Inochi2D v0.8.7 .inp path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit combined rig onto -front via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: turnaround-compile -front DIR_OR_PLAN [-front-rev ID] [-side DIR_OR_PLAN] [-side-rev ID] [-front-rig FILE.json] [-side-rig FILE.json] [-handoff-yaw F] [-spread F] [-mirror-left=true] [-roles LAYER=ROLE,...] [-out-rig FILE.json] [-out-inp FILE.inp] [-apply]")
	}
	if strings.TrimSpace(frontPath) == "" {
		return errors.New("E_SCHEMA: turnaround-compile requires -front")
	}

	ctx := context.Background()
	frontRev, frontHead, frontSnap, frontIsDir, err := loadProjectOrPlanRevision(ctx, frontPath, frontRevID)
	if err != nil {
		return err
	}
	if applyRig && !frontIsDir {
		return errors.New("E_SCHEMA: -apply requires a directory workspace -front project")
	}
	var frontRig *pilot.InochiRig
	if strings.TrimSpace(frontRigPath) != "" || frontRev.Rig != nil {
		frontRig, err = loadRigOrFromRev(frontRigPath, frontRev)
		if err != nil {
			return err
		}
	}

	var sideRevPtr *pilot.Revision
	var sideRig *pilot.InochiRig
	var sideRev pilot.Revision
	if strings.TrimSpace(sidePath) != "" {
		sideRev, _, _, _, err = loadProjectOrPlanRevision(ctx, sidePath, sideRevID)
		if err != nil {
			return err
		}
		sideRevPtr = &sideRev
		if strings.TrimSpace(sideRigPath) != "" || sideRev.Rig != nil {
			sideRig, err = loadRigOrFromRev(sideRigPath, sideRev)
			if err != nil {
				return err
			}
		}
	}

	roleOverrides, err := parseRoleOverridesCSV(rolesCSV, frontRev)
	if err != nil {
		return err
	}
	if sideRevPtr != nil {
		sideRoles, err := parseRoleOverridesCSV(rolesCSV, *sideRevPtr)
		if err != nil {
			return err
		}
		roleOverrides = mergeRoleOverrideMaps(roleOverrides, sideRoles)
	}

	opts := pilot.DefaultTurnaroundCompileOptions()
	opts.Turnaround.HandoffYawDeg = handoffYaw
	opts.Turnaround.StaggerSpreadDeg = spread
	opts.Turnaround.MirrorRightForLeft = mirrorLeft
	opts.RoleOverrides = roleOverrides

	var combined *pilot.InochiRig
	var report *turnaround.TurnaroundReport
	var plan *turnaround.TurnaroundPlan
	if strings.TrimSpace(outINPPath) != "" {
		combined, report, err = pilot.WriteTurnaroundINP(ctx, outINPPath, &frontRev, sideRevPtr, frontRig, sideRig, opts)
	} else {
		combined, report, plan, err = pilot.CompileTurnaroundRig(ctx, &frontRev, sideRevPtr, frontRig, sideRig, opts)
	}
	if err != nil {
		return err
	}

	if strings.TrimSpace(outRigPath) != "" {
		if err := writeRigJSONFile(outRigPath, combined); err != nil {
			return err
		}
	}
	var appliedReceipt *workspace.Receipt
	if applyRig {
		receipt, err := applyRigToWorkspace(ctx, frontPath, frontHead, frontSnap, combined)
		if err != nil {
			return err
		}
		appliedReceipt = receipt
	}

	return printJSON(struct {
		Status          string                       `json:"status"`
		FrontProject    string                       `json:"front_project"`
		FrontRevisionID string                       `json:"front_revision_id"`
		SideProject     string                       `json:"side_project,omitempty"`
		SideRevisionID  string                       `json:"side_revision_id,omitempty"`
		OutRig          string                       `json:"out_rig,omitempty"`
		OutINP          string                       `json:"out_inp,omitempty"`
		Applied         bool                         `json:"applied,omitempty"`
		AppliedReceipt  *workspace.Receipt           `json:"applied_receipt,omitempty"`
		Report          *turnaround.TurnaroundReport `json:"report"`
		Plan            *turnaround.TurnaroundPlan   `json:"plan,omitempty"`
	}{
		Status:          "ok",
		FrontProject:    frontPath,
		FrontRevisionID: frontRev.ID,
		SideProject:     sidePath,
		SideRevisionID:  sideRev.ID,
		OutRig:          outRigPath,
		OutINP:          outINPPath,
		Applied:         applyRig,
		AppliedReceipt:  appliedReceipt,
		Report:          report,
		Plan:            plan,
	})
}

// ---------------------------------------------------------------------------
// 2. side-guide
// ---------------------------------------------------------------------------

func runSideGuide(args []string) error {
	fs := flag.NewFlagSet("side-guide", flag.ContinueOnError)
	var projectPath, revID, facing, rolesCSV, outPNGPath, outJSONPath string

	fs.StringVar(&projectPath, "project", "", "front project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&facing, "facing", string(sideguide.FacingRight), "projected profile facing: right or left")
	fs.StringVar(&rolesCSV, "roles", "", "comma-separated LAYER=ROLE semantic overrides")
	fs.StringVar(&outPNGPath, "out-png", "", "optional output side-guide blueprint PNG path")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output side-guide metadata JSON path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: side-guide -project DIR_OR_PLAN [-rev ID] [-facing right|left] [-roles LAYER=ROLE,...] [-out-png FILE.png] [-out-json FILE.json]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: side-guide requires -project")
	}
	facing = strings.ToLower(strings.TrimSpace(facing))
	if facing != string(sideguide.FacingRight) && facing != string(sideguide.FacingLeft) {
		return fmt.Errorf("E_SCHEMA: invalid -facing %q (expected right or left)", facing)
	}

	ctx := context.Background()
	rev, _, _, _, err := loadProjectOrPlanRevision(ctx, projectPath, revID)
	if err != nil {
		return err
	}
	roleOverrides, err := parseRoleOverridesCSV(rolesCSV, rev)
	if err != nil {
		return err
	}

	res, guideImg, err := pilot.GenerateSideGuideForRevision(ctx, &rev, sideguide.GuideInput{
		Facing:    sideguide.Facing(facing),
		PartRoles: roleOverrides,
	})
	if err != nil {
		return err
	}
	if strings.TrimSpace(outPNGPath) != "" {
		if err := writePNGImageFile(outPNGPath, guideImg); err != nil {
			return err
		}
	}
	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, res); err != nil {
			return err
		}
	}

	return printJSON(struct {
		Status     string                 `json:"status"`
		Project    string                 `json:"project"`
		RevisionID string                 `json:"revision_id"`
		Facing     sideguide.Facing       `json:"facing"`
		OutPNG     string                 `json:"out_png,omitempty"`
		OutJSON    string                 `json:"out_json,omitempty"`
		Guide      *sideguide.GuideResult `json:"guide"`
	}{
		Status:     "ok",
		Project:    projectPath,
		RevisionID: rev.ID,
		Facing:     res.Facing,
		OutPNG:     outPNGPath,
		OutJSON:    outJSONPath,
		Guide:      res,
	})
}

// ---------------------------------------------------------------------------
// 3. correspondent-mesh
// ---------------------------------------------------------------------------

func runCorrespondentMesh(args []string) error {
	fs := flag.NewFlagSet("correspondent-mesh", flag.ContinueOnError)
	var srcPath, srcRevID, dstPath, dstRevID, srcPart, dstPart string
	var outJSONPath, outPreviewPath string
	var morphT float64
	var width, height, cageSamples int

	fs.StringVar(&srcPath, "src", "", "source project directory or plan JSON file")
	fs.StringVar(&srcRevID, "src-rev", "", "source revision ID (default current)")
	fs.StringVar(&dstPath, "dst", "", "destination project directory or plan JSON file")
	fs.StringVar(&dstRevID, "dst-rev", "", "destination revision ID (default current)")
	fs.StringVar(&srcPart, "src-part", "", "source MotionPart or Layer ID/name")
	fs.StringVar(&dstPart, "dst-part", "", "destination MotionPart or Layer ID/name")
	fs.Float64Var(&morphT, "morph-t", 0.5, "preview morph factor in [0, 1]")
	fs.IntVar(&width, "width", 256, "preview output width in pixels")
	fs.IntVar(&height, "height", 256, "preview output height in pixels")
	fs.IntVar(&cageSamples, "cage-samples", 48, "number of contour cage samples")
	fs.StringVar(&outJSONPath, "out-json", "", "optional output correspondent mesh JSON path")
	fs.StringVar(&outPreviewPath, "out-preview", "", "optional output morph preview PNG path")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: correspondent-mesh -src DIR_OR_PLAN [-src-rev ID] -dst DIR_OR_PLAN [-dst-rev ID] -src-part ID -dst-part ID [-morph-t F] [-width N] [-height N] [-cage-samples N] [-out-json FILE.json] [-out-preview FILE.png]")
	}
	if strings.TrimSpace(srcPath) == "" || strings.TrimSpace(dstPath) == "" || strings.TrimSpace(srcPart) == "" || strings.TrimSpace(dstPart) == "" {
		return errors.New("E_SCHEMA: correspondent-mesh requires -src, -dst, -src-part, and -dst-part")
	}

	ctx := context.Background()
	srcRev, _, _, _, err := loadProjectOrPlanRevision(ctx, srcPath, srcRevID)
	if err != nil {
		return err
	}
	dstRev, _, _, _, err := loadProjectOrPlanRevision(ctx, dstPath, dstRevID)
	if err != nil {
		return err
	}

	pair, previewImg, err := pilot.BuildCorrespondentMeshForRevisions(
		ctx,
		&srcRev,
		&dstRev,
		srcPart,
		dstPart,
		corrmesh.Options{CageSamples: cageSamples},
		morphT,
		width,
		height,
	)
	if err != nil {
		return err
	}
	if strings.TrimSpace(outJSONPath) != "" {
		if err := writeJSONFileCLI(outJSONPath, pair); err != nil {
			return err
		}
	}
	if strings.TrimSpace(outPreviewPath) != "" {
		if err := writePNGImageFile(outPreviewPath, previewImg); err != nil {
			return err
		}
	}

	return printJSON(struct {
		Status             string  `json:"status"`
		SrcProject         string  `json:"src_project"`
		SrcRevisionID      string  `json:"src_revision_id"`
		DstProject         string  `json:"dst_project"`
		DstRevisionID      string  `json:"dst_revision_id"`
		SrcPart            string  `json:"src_part"`
		DstPart            string  `json:"dst_part"`
		MorphT             float64 `json:"morph_t"`
		Vertices           int     `json:"vertices"`
		Triangles          int     `json:"triangles"`
		SrcFolds           int     `json:"src_folds"`
		DstFolds           int     `json:"dst_folds"`
		MaxLandmarkErrorPx float64 `json:"max_landmark_error_px"`
		ARAPEnergy         float64 `json:"arap_energy"`
		OutJSON            string  `json:"out_json,omitempty"`
		OutPreview         string  `json:"out_preview,omitempty"`
	}{
		Status:             "ok",
		SrcProject:         srcPath,
		SrcRevisionID:      srcRev.ID,
		DstProject:         dstPath,
		DstRevisionID:      dstRev.ID,
		SrcPart:            srcPart,
		DstPart:            dstPart,
		MorphT:             morphT,
		Vertices:           len(pair.SrcVerts),
		Triangles:          len(pair.Tris),
		SrcFolds:           pair.SrcFolds,
		DstFolds:           pair.DstFolds,
		MaxLandmarkErrorPx: pair.MaxLandmarkErrorPx,
		ARAPEnergy:         pair.ARAPEnergy,
		OutJSON:            outJSONPath,
		OutPreview:         outPreviewPath,
	})
}

// ---------------------------------------------------------------------------
// 4. adaptive-remesh
// ---------------------------------------------------------------------------

func runAdaptiveRemesh(args []string) error {
	fs := flag.NewFlagSet("adaptive-remesh", flag.ContinueOnError)
	var projectPath, revID, rigPath, partsCSV, outRigPath string
	var targetRatio float64
	var repairFolds, applyRig bool

	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.Float64Var(&targetRatio, "target-ratio", 0.65, "target vertex ratio relative to input ([0.25, 1.5])")
	fs.StringVar(&partsCSV, "parts", "", "comma-separated part IDs or names to filter (default all deformable)")
	fs.BoolVar(&repairFolds, "repair-folds", true, "repair folded triangles after adaptive transfer")
	fs.StringVar(&outRigPath, "out-rig", "", "output remeshed InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit remeshed rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: adaptive-remesh -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-target-ratio F] [-parts ID,...] [-repair-folds=true] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: adaptive-remesh requires -project")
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

	opts := adaptmesh.DefaultOptions()
	opts.TargetRatio = targetRatio
	opts.RepairFolds = repairFolds

	outRig, report, err := pilot.AdaptiveRemeshRig(ctx, &rev, rig, opts, parseCSVList(partsCSV))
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
		Report         *adaptmesh.BatchReport `json:"report"`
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
// 5. rig-doctor
// ---------------------------------------------------------------------------

func runRigDoctor(args []string) error {
	fs := flag.NewFlagSet("rig-doctor", flag.ContinueOnError)
	var projectPath, revID, rigPath, outRigPath string
	var fix, healARAP, clampCollisions, bleed, fixGhosting, applyRig bool
	var bleedMargin int

	fs.StringVar(&projectPath, "project", "", "project directory or plan JSON file")
	fs.StringVar(&revID, "rev", "", "revision ID (default current)")
	fs.StringVar(&rigPath, "rig", "", "optional InochiRig JSON file (default from revision)")
	fs.BoolVar(&fix, "fix", true, "automatically repair detected rig defects")
	fs.BoolVar(&healARAP, "heal-arap", true, "heal folded/over-stretched meshes via 2D ARAP")
	fs.BoolVar(&clampCollisions, "clamp-collisions", true, "clamp colliding pendulums to safe collision-free gains")
	fs.BoolVar(&bleed, "bleed", false, "synthesize occlusion bleed on flagged joint/neck/arm parts")
	fs.IntVar(&bleedMargin, "bleed-margin", 8, "occlusion bleed margin in pixels")
	fs.BoolVar(&fixGhosting, "fix-ghosting", true, "convert wide turnaround crossfades into tight Stepped cutovers")
	fs.StringVar(&outRigPath, "out-rig", "", "output repaired InochiRig JSON path")
	fs.BoolVar(&applyRig, "apply", false, "transactionally commit repaired rig via set_inochi_rig")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: rig-doctor -project DIR_OR_PLAN [-rev ID] [-rig FILE.json] [-fix=true] [-heal-arap=true] [-clamp-collisions=true] [-bleed] [-bleed-margin N] [-fix-ghosting=true] [-out-rig FILE.json] [-apply]")
	}
	if strings.TrimSpace(projectPath) == "" {
		return errors.New("E_SCHEMA: rig-doctor requires -project")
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

	opts := rigdoctor.DefaultDoctorOptions()
	opts.Fix = fix
	opts.HealARAP = healARAP
	opts.ClampCollisions = clampCollisions
	opts.SynthesizeBleed = bleed
	opts.BleedMarginPx = bleedMargin
	opts.FixGhosting = fixGhosting

	outRig, report, err := pilot.RunRigDoctorOnRevision(ctx, &rev, rig, opts)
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
		Status         string                  `json:"status"`
		Project        string                  `json:"project"`
		RevisionID     string                  `json:"revision_id"`
		OutRig         string                  `json:"out_rig,omitempty"`
		Applied        bool                    `json:"applied,omitempty"`
		AppliedReceipt *workspace.Receipt      `json:"applied_receipt,omitempty"`
		Report         *rigdoctor.DoctorReport `json:"report"`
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
// 6. render-postfx
// ---------------------------------------------------------------------------

func runRenderPostFX(args []string) error {
	fs := flag.NewFlagSet("render-postfx", flag.ContinueOnError)
	var modelPath, outPath, rimColorHex, zsortCSV string
	var width, height int
	var rimStrength, rimWidth, lightX, lightY float64
	var bloomStrength, bloomThreshold, bloomRadius, fxaa float64

	fs.StringVar(&modelPath, "model", "", "input .inp model path")
	fs.StringVar(&outPath, "out", "", "output PNG path")
	fs.IntVar(&width, "width", 512, "viewport width in pixels")
	fs.IntVar(&height, "height", 512, "viewport height in pixels")
	fs.Float64Var(&rimStrength, "rim-strength", 0, "outer-silhouette rim light strength (>=0)")
	fs.Float64Var(&rimWidth, "rim-width", 2.0, "outer-silhouette rim width in pixels")
	fs.Float64Var(&lightX, "light-x", 0.7071, "2D light direction X")
	fs.Float64Var(&lightY, "light-y", -0.7071, "2D light direction Y")
	fs.StringVar(&rimColorHex, "rim-color", "#FFF5E6", "rim light hex color (#RRGGBB)")
	fs.Float64Var(&bloomStrength, "bloom-strength", 0, "high-threshold bloom strength (>=0)")
	fs.Float64Var(&bloomThreshold, "bloom-threshold", 0.92, "high-threshold bloom luminance cutoff [0, 1]")
	fs.Float64Var(&bloomRadius, "bloom-radius", 4.0, "bloom Gaussian blur radius in pixels")
	fs.Float64Var(&fxaa, "fxaa", 0, "premultiplied-alpha FXAA strength [0, 1] (0 preserves pixel art)")
	fs.StringVar(&zsortCSV, "zsort", "", "comma-separated UUID=VAL dynamic zSort overrides")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: render-postfx -model IN.inp -out OUT.png [-width N] [-height N] [-rim-strength F] [-rim-width F] [-light-x F] [-light-y F] [-rim-color #RRGGBB] [-bloom-strength F] [-bloom-threshold F] [-bloom-radius F] [-fxaa F] [-zsort UUID=VAL,...]")
	}
	if strings.TrimSpace(modelPath) == "" || strings.TrimSpace(outPath) == "" {
		return errors.New("E_SCHEMA: render-postfx requires -model and -out")
	}
	if width < 1 || height < 1 || width > 4096 || height > 4096 {
		return errors.New("E_SCHEMA: -width and -height must be in [1, 4096]")
	}

	rimRGB, err := parseHexRGB32(rimColorHex)
	if err != nil {
		return err
	}
	nodeOverrides, err := parseZSortOverridesCSV(zsortCSV)
	if err != nil {
		return err
	}

	data, err := os.ReadFile(modelPath)
	if err != nil {
		return err
	}
	model, err := inochi.Decode(data)
	if err != nil {
		return err
	}

	ctx := context.Background()
	renderer, err := inochi.Start(ctx, model)
	if err != nil {
		return err
	}
	defer renderer.Close()

	ls := inochi.SyncLightState([2]float32{float32(lightX), float32(lightY)}, rimRGB, float32(rimStrength))
	fx := ls.PostFX
	fx.RimWidthPx = float32(rimWidth)
	fx.BloomThreshold = float32(bloomThreshold)
	fx.BloomStrength = float32(bloomStrength)
	fx.BloomRadiusPx = float32(bloomRadius)
	fx.FXAAStrength = float32(fxaa)

	img, err := renderer.RenderWithDZI6(
		ctx,
		inochi.Frame{
			Width:     width,
			Height:    height,
			Fit:       true,
			Reset:     true,
			NoPhysics: true,
		},
		nil,
		nodeOverrides,
		&fx,
	)
	if err != nil {
		return err
	}
	if err := writePNGImageFile(outPath, img); err != nil {
		return err
	}

	return printJSON(struct {
		Status          string              `json:"status"`
		Model           string              `json:"model"`
		Out             string              `json:"out"`
		Backend         inochi.Backend      `json:"backend"`
		ProtocolVersion int                 `json:"protocol_version"`
		Width           int                 `json:"width"`
		Height          int                 `json:"height"`
		ZSortOverrides  int                 `json:"zsort_overrides"`
		PostFX          inochi.PostFXConfig `json:"post_fx"`
		LightState      inochi.LightState   `json:"light_state"`
	}{
		Status:          "ok",
		Model:           modelPath,
		Out:             outPath,
		Backend:         renderer.Backend(),
		ProtocolVersion: renderer.ProtocolVersion,
		Width:           width,
		Height:          height,
		ZSortOverrides:  len(nodeOverrides),
		PostFX:          fx,
		LightState:      ls,
	})
}
