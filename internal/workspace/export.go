package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/petpack"
	"dezirobroso/internal/pilot"
)

type ExportOptions struct {
	AllowControllerLoss                            bool
	Format, Profile, Revision, Compare, Layer, Out string
	InochiProfile                                  string
	Variants                                       string
	MotionPart                                     string
	CubismMeshDump, CubismMeshMap                  string
	InochiRig                                      string
	RigPreset                                      string
	InochiStageZoom                                int
	AutoNormalMap                                  *pilot.InochiAutoNormal
	Proposal                                       *Proposal
	RasterScale                                    int
	ExpectedRevision                               *RevisionRef
	ExpectedProjectID                              string
}

type ExportReport struct {
	Status             string                   `json:"status"`
	Format             string                   `json:"format"`
	Profile            string                   `json:"profile,omitempty"`
	Path               string                   `json:"path"`
	SHA256             string                   `json:"blob_sha256"`
	ProjectID          string                   `json:"project_id,omitempty"`
	RevisionID         string                   `json:"revision_id"`
	Revision           *RevisionRef             `json:"revision,omitempty"`
	Base               *RevisionRef             `json:"base,omitempty"`
	CandidateDigest    string                   `json:"candidate_digest,omitempty"`
	RasterScale        int                      `json:"raster_scale,omitempty"`
	OutputPixels       *[2]int                  `json:"output_px,omitempty"`
	ComparisonRevision *RevisionRef             `json:"comparison_revision,omitempty"`
	LayerID            string                   `json:"layer_id,omitempty"`
	RigPreset          string                   `json:"rig_preset,omitempty"`
	Variants           pilot.VariantSelection   `json:"variants,omitempty"`
	RenderProfile      string                   `json:"render_profile"`
	MotionPart         *pilot.MotionTextureInfo `json:"motion_part,omitempty"`
	Inochi             *pilot.InochiReport      `json:"inochi,omitempty"`
	*pilot.SVGReport
	*pilot.PSDReport
}

func ExportFile(ctx context.Context, projectPath string, options ExportOptions) (ExportReport, error) {
	if options.Out == "" {
		return ExportReport{}, errors.New("E_SCHEMA: export requires -out")
	}
	drawingPreview := options.Format == "png" && options.MotionPart == ""
	if options.Proposal != nil && ((!drawingPreview && options.Format != "inp" && options.Format != "dzpet") || options.Revision != "" ||
		options.ExpectedRevision != nil || options.ExpectedProjectID != "") {
		return ExportReport{}, errors.New("E_SCHEMA: -proposal requires drawing PNG, INP or dzpet export without a saved revision")
	}
	if options.InochiRig != "" && options.Format != "inp" && options.Format != "zip" && options.Format != "spine" && options.Format != "godot" {
		return ExportReport{}, errors.New("E_SCHEMA: -inochi-rig requires INP, Inochi2D bundle, Spine or Godot export")
	}
	if options.MotionPart != "" && (options.Format != "png" || options.Layer != "") {
		return ExportReport{}, errors.New("E_SCHEMA: -motion-part requires PNG and cannot be combined with -layer")
	}
	if (options.Format == "ora" || options.Format == "psd" || options.Format == "inp" || options.Format == "zip" ||
		options.Format == "aseprite" || options.Format == "dzpet" || options.Format == "spine" || options.Format == "godot") && options.Layer != "" {
		return ExportReport{}, fmt.Errorf("E_SCHEMA: %s exports the drawing stack", options.Format)
	}
	switch options.Format {
	case "svg":
		if options.Profile == "" {
			options.Profile = pilot.SVGStrictVector
		}
	case "psd":
		if options.Profile == "" {
			options.Profile = pilot.PSDDrawingProfile
		}
		if options.Profile != pilot.PSDDrawingProfile && options.Profile != pilot.PSDCubismProfile {
			return ExportReport{}, fmt.Errorf("E_UNSUPPORTED_PROFILE: PSD profile %q is unavailable", options.Profile)
		}
	case "inp":
		if filepath.Ext(options.Out) != ".inp" {
			return ExportReport{}, errors.New("E_SCHEMA: Inochi2D requires the .inp file extension")
		}
		if options.Profile == "" && options.InochiProfile != "" {
			options.Profile = options.InochiProfile
		}
		if options.Profile == "" {
			options.Profile = pilot.InochiProfile
		}
		if !pilot.ValidInochiProfile(options.Profile) {
			return ExportReport{}, fmt.Errorf("E_UNSUPPORTED_PROFILE: INP profile %q is unavailable", options.Profile)
		}
	case "dzpet":
		if !strings.EqualFold(filepath.Ext(options.Out), ".dzpet") || (options.Profile != "" && options.Profile != petpack.Profile) || options.InochiStageZoom > 1 {
			return ExportReport{}, errors.New("E_SCHEMA: use a .dzpet file at native stage zoom")
		}
		options.Profile = petpack.Profile
	case "zip":
		if !strings.EqualFold(filepath.Ext(options.Out), ".zip") {
			return ExportReport{}, errors.New("E_SCHEMA: Inochi2D bundle requires the .zip file extension")
		}
		if options.Profile == "" {
			options.Profile = InochiBundleProfile
		}
		if options.Profile != InochiBundleProfile {
			return ExportReport{}, fmt.Errorf("E_UNSUPPORTED_PROFILE: ZIP profile %q is unavailable", options.Profile)
		}
	case "png", "ora":
		if options.Profile != "" {
			return ExportReport{}, errors.New("E_SCHEMA: -profile applies to SVG, PSD, INP or ZIP")
		}
	case "aseprite":
		if !strings.EqualFold(filepath.Ext(options.Out), ".aseprite") || options.Profile != "" {
			return ExportReport{}, errors.New("E_SCHEMA: Aseprite export requires a .aseprite file without a profile")
		}
	case "spine", "godot":
		if options.Profile != "" {
			return ExportReport{}, fmt.Errorf("E_SCHEMA: %s export does not accept -profile", options.Format)
		}
	default:
		return ExportReport{}, errors.New("E_SCHEMA: export format must be png, ora, svg, psd, inp, dzpet, zip, aseprite, spine or godot")
	}
	scale := options.RasterScale
	if scale == 0 {
		scale = 1
	}
	if scale < 1 || scale > pilot.MaxRasterExportScale {
		return ExportReport{}, fmt.Errorf("E_SCHEMA: raster scale must be 1 to %d", pilot.MaxRasterExportScale)
	}
	inochi := options.Format == "dzpet" || options.Format == "inp" || options.Format == "zip"
	drawingRaster := options.Format == "png" || options.Format == "ora" ||
		(options.Format == "psd" && options.Profile == pilot.PSDDrawingProfile)
	if scale != 1 && !drawingRaster && !inochi {
		return ExportReport{}, errors.New("E_SCHEMA: -scale requires PNG, ORA, drawing PSD or Inochi2D")
	}
	stageZoom := options.InochiStageZoom
	if stageZoom == 0 {
		stageZoom = 1
	}
	if (stageZoom != 1 && stageZoom != 2) || (stageZoom != 1 && !inochi) {
		return ExportReport{}, errors.New("E_SCHEMA: -inochi-stage-zoom takes 1 or 2 and requires INP or ZIP")
	}
	if options.AutoNormalMap != nil && !inochi {
		return ExportReport{}, errors.New("E_SCHEMA: -auto-normal requires INP, ZIP or dzpet export")
	}
	if options.Compare != "" && (options.Format != "psd" || options.Profile != pilot.PSDCubismProfile) {
		return ExportReport{}, errors.New("E_SCHEMA: -compare-rev applies to the motion PSD profile")
	}
	var mesh *pilot.CubismMeshBaseline
	if options.CubismMeshDump != "" || options.CubismMeshMap != "" {
		if options.CubismMeshDump == "" || options.CubismMeshMap == "" || options.Compare == "" {
			return ExportReport{}, errors.New("E_SCHEMA: mesh coverage needs -cubism-mesh-dump, -cubism-mesh-map and -compare-rev with the motion PSD profile")
		}
		var err error
		mesh, err = loadCubismMeshBaseline(options.CubismMeshDump, options.CubismMeshMap)
		if err != nil {
			return ExportReport{}, err
		}
	}

	info, err := os.Stat(projectPath)
	if err != nil {
		return ExportReport{}, err
	}
	result := ExportReport{Status: "ok", Format: options.Format, Profile: options.Profile, Path: options.Out, LayerID: options.Layer}
	var rev pilot.Revision
	var baseline *pilot.Revision
	if options.Proposal != nil {
		if !info.IsDir() {
			return ExportReport{}, errors.New("E_SCHEMA: -proposal requires a directory project")
		}
		proposal := *options.Proposal
		if err := (Store{Dir: projectPath}).CheckProposal(ctx, proposal); err != nil {
			return ExportReport{}, err
		}
		result.ProjectID = proposal.Request.ProjectID
		result.Base, result.CandidateDigest = &proposal.Base, proposal.CandidateDigest
		rev = proposal.Candidate
	} else if info.IsDir() {
		ids := []string{options.Revision}
		if options.Compare != "" {
			ids = append(ids, options.Compare)
		}
		head, snapshots, err := (Store{Dir: projectPath}).ReadSnapshots(ctx, ids...)
		if err != nil {
			return ExportReport{}, err
		}
		snapshot := snapshots[0]
		if (options.ExpectedProjectID != "" && options.ExpectedProjectID != head.ProjectID) ||
			(options.ExpectedRevision != nil && *options.ExpectedRevision != snapshot.Ref) {
			return ExportReport{}, errors.New("E_REVISION_CONFLICT: export snapshot differs from displayed revision")
		}
		result.ProjectID, result.Revision = head.ProjectID, &snapshot.Ref
		rev = snapshot.Revision
		if len(snapshots) == 2 {
			result.ComparisonRevision = &snapshots[1].Ref
			baseline = &snapshots[1].Revision
		}
	} else {
		if options.ExpectedRevision != nil || options.ExpectedProjectID != "" {
			return ExportReport{}, errors.New("E_REVISION_CONFLICT: expected a directory project for this export")
		}
		project, err := pilot.Load(projectPath)
		if err != nil {
			return ExportReport{}, err
		}
		rev, err = project.Find(options.Revision)
		if err != nil {
			return ExportReport{}, fmt.Errorf("E_REVISION: %w", err)
		}
		if options.Compare != "" {
			from, err := project.Find(options.Compare)
			if err != nil {
				return ExportReport{}, fmt.Errorf("E_REVISION: %w", err)
			}
			baseline = &from
		}
	}
	result.RevisionID, result.RenderProfile = rev.ID, rev.Profile
	if options.RigPreset != "" {
		if options.Layer != "" {
			return ExportReport{}, errors.New("E_SCHEMA: -rig-preset cannot be combined with -layer")
		}
		var err error
		rev, _, err = rev.ResolveRigPreset(options.RigPreset)
		if err != nil {
			return ExportReport{}, err
		}
		result.RigPreset = options.RigPreset
	}
	if options.Variants != "" {
		sel, err := pilot.ParseVariantSelection(options.Variants)
		if err != nil {
			return ExportReport{}, err
		}
		if options.Layer != "" {
			return ExportReport{}, errors.New("E_SCHEMA: -variant cannot be combined with -layer")
		}
		rev, err = rev.ApplyVariants(sel)
		if err != nil {
			return ExportReport{}, err
		}
		result.Variants = sel
	}
	if scale != 1 {
		result.RasterScale = scale
		result.OutputPixels = &[2]int{rev.Width * scale, rev.Height * scale}
	}
	var data bytes.Buffer
	var bundle []byte
	switch options.Format {
	case "png":
		if options.MotionPart != "" {
			img, info, err := pilot.RenderMotionPartAtScale(ctx, rev, options.MotionPart, scale)
			if err != nil {
				return ExportReport{}, err
			}
			if err := pilot.EncodePNG(&data, img); err != nil {
				return ExportReport{}, err
			}
			result.MotionPart = &info
			break
		}
		if err := rev.CheckExportLayer(options.Layer); err != nil {
			return ExportReport{}, err
		}
		img, err := pilot.RenderDrawingAtScale(ctx, rev, options.Layer, scale)
		if err != nil {
			return ExportReport{}, err
		}
		if err := pilot.EncodePNG(&data, img); err != nil {
			return ExportReport{}, err
		}
	case "ora":
		if err := pilot.WriteORAAtScale(ctx, &data, rev, scale); err != nil {
			return ExportReport{}, err
		}
	case "aseprite":
		size, err := pilot.WritePixelAseprite(ctx, &data, rev)
		if err != nil {
			return ExportReport{}, err
		}
		result.OutputPixels = &size
	case "svg":
		report, err := pilot.WriteSVG(ctx, &data, rev, options.Layer, options.Profile)
		if err != nil {
			return ExportReport{}, err
		}
		result.SVGReport = &report
	case "psd":
		var report pilot.PSDReport
		var err error
		if options.Profile == pilot.PSDCubismProfile {
			report, err = pilot.WriteMotionPSDWithMeshCoverage(ctx, &data, rev, baseline, mesh)
		} else {
			report, err = pilot.WritePSDAtScale(ctx, &data, rev, scale)
		}
		if err != nil {
			return ExportReport{}, err
		}
		result.PSDReport = &report
	case "inp", "zip", "dzpet":
		var rig pilot.InochiRig
		if rev.Rig != nil {
			rig = *rev.Rig
		}
		if options.InochiRig != "" {
			file, err := os.Open(options.InochiRig)
			if err != nil {
				return ExportReport{}, err
			}
			rig, err = pilot.ReadInochiRig(file)
			if err := errors.Join(err, file.Close()); err != nil {
				return ExportReport{}, err
			}
		}
		if options.Format != "dzpet" && !options.AllowControllerLoss && rig.HasControllers() {
			return ExportReport{}, errors.New("E_CONTROLLER_LOSS: INP retains parameter keys but cannot run desktop actions, corrective drivers, attachments or the cloth solver. Export dzpet or select -allow-controller-loss for a controls-only model")
		}
		inpProfile := pilot.ProfileStockInochi08
		if options.Format == "inp" {
			inpProfile = options.Profile
		}
		report, err := pilot.WriteInochiWithOptions(ctx, &data, rev, rig, pilot.InochiWriteOptions{
			Scale:         scale,
			StageZoom:     stageZoom,
			Profile:       inpProfile,
			AutoNormalMap: options.AutoNormalMap,
		})
		if err != nil {
			return ExportReport{}, err
		}
		report.Compatibility = report.CompatibilityFor(rig, options.Format == "dzpet")
		result.Inochi = &report
		if options.Format == "dzpet" {
			if rev.Rig == nil {
				return ExportReport{}, errors.New("E_INOCHI_RIG: save a rig in the project before exporting a desktop pet")
			}
			roles, controls := petpack.FromRig(rig)
			bundle, err = petpack.BuildWithControls(data.Bytes(), roles, controls)
			if err != nil {
				return ExportReport{}, err
			}
		}
		if options.Format == "zip" {
			bundle, err = buildInochiBundle(rev.Brief.Title, result, rig, data.Bytes())
			if err != nil {
				return ExportReport{}, err
			}
		}
	case "spine", "godot":
		var rigPtr *pilot.InochiRig
		if rev.Rig != nil {
			r := *rev.Rig
			rigPtr = &r
		}
		if options.InochiRig != "" {
			file, err := os.Open(options.InochiRig)
			if err != nil {
				return ExportReport{}, err
			}
			loaded, err := pilot.ReadInochiRig(file)
			if err := errors.Join(err, file.Close()); err != nil {
				return ExportReport{}, err
			}
			rigPtr = &loaded
		}
		if options.Format == "spine" {
			if err := pilot.ExportSpine(&rev, rigPtr, options.Out); err != nil {
				return ExportReport{}, err
			}
		} else {
			if err := pilot.ExportGodot(&rev, rigPtr, options.Out); err != nil {
				return ExportReport{}, err
			}
		}
		if err := ctx.Err(); err != nil {
			return ExportReport{}, err
		}
		primaryExt := ".json"
		if options.Format == "godot" {
			primaryExt = ".tscn"
		}
		if entries, rerr := os.ReadDir(options.Out); rerr == nil {
			for _, ent := range entries {
				if !ent.IsDir() && strings.EqualFold(filepath.Ext(ent.Name()), primaryExt) {
					if primaryBytes, berr := os.ReadFile(filepath.Join(options.Out, ent.Name())); berr == nil {
						result.SHA256 = fmt.Sprintf("%x", sha256.Sum256(primaryBytes))
						break
					}
				}
			}
		}
		return result, nil
	}
	if err := ctx.Err(); err != nil {
		return ExportReport{}, err
	}
	output := data.Bytes()
	if bundle != nil {
		output = bundle
	}
	if err := saveExportOutput(options.Out, output); err != nil {
		return ExportReport{}, err
	}
	result.SHA256 = fmt.Sprintf("%x", sha256.Sum256(output))
	return result, nil
}

func loadCubismMeshBaseline(dumpPath, mapPath string) (*pilot.CubismMeshBaseline, error) {
	dump, err := os.Open(dumpPath)
	if err != nil {
		return nil, err
	}
	defer dump.Close()
	mapping, err := os.Open(mapPath)
	if err != nil {
		return nil, err
	}
	defer mapping.Close()
	return pilot.ReadCubismMeshBaseline(dump, mapping)
}

func SaveExportReport(path string, report ExportReport) error {
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		return err
	}
	return saveExportOutput(path, data.Bytes())
}

func saveExportOutput(path string, data []byte) error {
	return saveExportStream(path, bytes.NewReader(data))
}
