package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/timeline"
	"dezirobroso/internal/workspace"
)

var errPixelReviewFindings = errors.New("动作检查发现需复核的帧")

func workspaceCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "init", "migrate", "fork", "capabilities", "observe", "pick", "export", "preview", "commit", "restore",
		"ora-layers", "ora-split", "pixel-animation", "pixel-review", "pixel-frame-diff", "pixel-frame-project", "pixel-frame-copy", "pixel-sequence",
		"painting-timeline", "painting-replay", "painting-soundtrack":
		return true
	case "plan":
		for _, arg := range args[1:] {
			flag := strings.TrimLeft(arg, "-")
			if flag == "request" || strings.HasPrefix(flag, "request=") {
				return strings.HasPrefix(arg, "-")
			}
		}
	}
	return false
}

func runWorkspace(args []string) error {
	name := args[0]
	if name == "painting-timeline" {
		return runPaintingTimeline(args[1:])
	}
	if name == "painting-replay" {
		return runPaintingReplay(args[1:])
	}
	if name == "painting-soundtrack" {
		return runPaintingSoundtrack(args[1:])
	}
	cmd := flag.NewFlagSet(name, flag.ContinueOnError)
	cmd.Usage = func() { fmt.Fprintln(cmd.Output(), usage) }
	var plan, requestFile, proposalFile, out, scope, revID, from, frameProject string
	var export workspace.ExportOptions
	var gpuMode string
	var autoNormal bool
	var normalProfile string
	var normalStrength float64
	var normalMode string
	var normalFaceMode string
	var margin int
	var pickAt string
	var pickPoints string
	var videoAction, frameTimings, videoFrameRange string
	var allVideoFrames, selectVideoFrames bool
	var referenceFrame, currentFrame, cellSize int
	var pickOptions pilot.PixelPickOptions
	var raster rasterSplitOptions
	timeout := 30 * time.Second
	argc := 1
	switch name {
	case "init":
		cmd.StringVar(&plan, "plan", "", "source plan (default built-in portrait)")
	case "migrate":
		argc = 2
	case "fork":
		argc = 2
		cmd.StringVar(&revID, "rev", "", "saved source revision (default current)")
	case "capabilities":
		argc = 0
	case "observe":
		cmd.StringVar(&scope, "scope", "", "drawing object scope as layer:ID, shape:ID or mark:ID")
		cmd.StringVar(&revID, "rev", "", "revision (default current)")
		cmd.StringVar(&from, "from", "", "optional comparison revision")
		cmd.IntVar(&margin, "context", 32, "document pixels surrounding the object")
		cmd.StringVar(&out, "out", "", "new observation directory")
	case "pick":
		cmd.StringVar(&pickAt, "at", "", "zero-based output pixel as X,Y")
		cmd.StringVar(&pickPoints, "points", "", "JSON file of output pixel [x,y] pairs")
		cmd.StringVar(&revID, "rev", "", "revision (default current)")
		cmd.StringVar(&proposalFile, "proposal", "", "frozen proposal to inspect without publishing")
		cmd.IntVar(&pickOptions.Limit, "limit", 8, "maximum number of marks to report")
		cmd.BoolVar(&pickOptions.IncludeOccluded, "include-occluded", false, "continue behind opaque marks")
		cmd.StringVar(&pickOptions.Mode, "mode", "full", "full, lineart or base")
		cmd.IntVar(&pickOptions.Scale, "scale", 1, "sample the drawing at an integer multiple of the canvas")
		cmd.BoolVar(&pickOptions.SampleColor, "sample-color", false, "sample rendered pixel color at each picked point")
		cmd.IntVar(&pickOptions.SampleRadius, "sample-radius", 0, "square neighborhood radius in pixels for mean color sampling (0-16)")
	case "export":
		cmd.StringVar(&export.Format, "format", "", "png, ora, svg, psd, inp, dzpet, zip (Inochi2D bundle), aseprite, spine or godot")
		cmd.StringVar(&export.Profile, "profile", "", "SVG, PSD or INP profile (stock-inochi-0.8, inochi2d-0.8 or nijilive-ext)")
		cmd.StringVar(&export.Revision, "rev", "", "revision (default current)")
		cmd.StringVar(&proposalFile, "proposal", "", "frozen proposal to export as a drawing PNG or INP preview")
		cmd.StringVar(&export.Compare, "compare-rev", "", "motion PSD comparison revision")
		cmd.StringVar(&export.CubismMeshDump, "cubism-mesh-dump", "", "legacy Cubism: neutral ArtMesh triangle dump for coverage")
		cmd.StringVar(&export.CubismMeshMap, "cubism-mesh-map", "", "legacy Cubism: map motion part IDs to ArtMesh IDs")
		cmd.BoolVar(&export.AllowControllerLoss, "allow-controller-loss", false, "export parameter keys without desktop actions, corrective drivers or cloth simulation")
		cmd.StringVar(&export.InochiRig, "inochi-rig", "", "JSON with Inochi2D pose keys and Session tracking")
		cmd.StringVar(&export.RigPreset, "rig-preset", "", "named outfit/look rig preset saved in the project (rig_presets)")
		cmd.IntVar(&export.InochiStageZoom, "inochi-stage-zoom", 1, "Inochi Session stage zoom, 1 or 2")
		cmd.BoolVar(&autoNormal, "auto-normal", false, "auto-generate 2.5D normal maps into INP textures[2]")
		cmd.StringVar(&normalProfile, "normal-profile", "pillow", "2.5D normal profile for -auto-normal: dome, pillow, bevel, cylinder, flat or face_sdf")
		cmd.Float64Var(&normalStrength, "normal-strength", 0, "2.5D normal map strength multiplier for -auto-normal")
		cmd.StringVar(&normalMode, "normal-mode", "composite", "2.5D normal fusion mode for -auto-normal: composite or per_layer")
		cmd.StringVar(&normalFaceMode, "normal-face-mode", "flat", "anime face NPR mode for -auto-normal: flat, sdf_shadow, rim_only or dome")
		cmd.StringVar(&export.Layer, "layer", "", "drawing layer for PNG or SVG")
		cmd.StringVar(&export.Variants, "variant", "", "comma-separated swap variants as GROUP=NAME,...")
		cmd.StringVar(&export.MotionPart, "motion-part", "", "export one enabled motion part texture as a full-canvas PNG")
		cmd.IntVar(&export.RasterScale, "scale", 1, "raster scale for PNG, ORA, drawing PSD or Inochi2D")
		cmd.StringVar(&gpuMode, "gpu", "", "GPU layer-effect acceleration: auto, on or off (default honors "+gpuRenderModeEnv+")")
		cmd.StringVar(&export.Out, "out", "", "new output file")
		cmd.DurationVar(&timeout, "timeout", timeout, "time limit for this export")
	case "plan", "preview":
		cmd.StringVar(&requestFile, "request", "", "edit request file")
		cmd.DurationVar(&timeout, "timeout", timeout, "time limit for this edit check")
		if name == "preview" {
			cmd.StringVar(&out, "out", "", "new candidate directory")
		}
	case "commit":
		cmd.StringVar(&proposalFile, "proposal", "", "frozen proposal file")
		cmd.DurationVar(&timeout, "timeout", timeout, "time limit for this commit")
	case "restore":
		cmd.StringVar(&requestFile, "request", "", "snapshot restore request file")
	case "ora-split":
		cmd.IntVar(&raster.layer, "layer", 0, "one-based layer ID from ora-layers")
		cmd.StringVar(&raster.rect, "rect", "", "document pixel edges as left,top,right,bottom")
		cmd.StringVar(&raster.mask, "mask", "", "canvas-sized PNG selection mask")
		cmd.StringVar(&raster.polygon, "polygon", "", "JSON array of polygon vertices at canvas pixel edges")
		cmd.StringVar(&raster.name, "name", "", "name for the extracted layer")
		cmd.StringVar(&raster.out, "out", "", "new output ORA")
		cmd.StringVar(&raster.project, "project", "", "optional drawing project directory to commit split layers into")
		cmd.BoolVar(&raster.commit, "commit", false, "commit split layers back to -project")
		cmd.StringVar(&raster.group, "group", "", "optional layer group ID when committing to -project")
	case "pixel-animation":
		cmd.StringVar(&export.Format, "format", "aseprite", "aseprite, spritesheet or mp4")
		cmd.StringVar(&export.Out, "out", "", "new .aseprite, sprite-sheet .png or video .mp4 file")
		cmd.StringVar(&videoAction, "action", "", "named action for video export (default first action)")
		cmd.BoolVar(&allVideoFrames, "all-frames", false, "export every source frame once in timeline order to MP4")
		cmd.Func("frames", "inclusive one-based source frame range for MP4 (FIRST:LAST)", func(value string) error {
			videoFrameRange, selectVideoFrames = value, true
			return nil
		})
		cmd.StringVar(&frameTimings, "timings", "", "JSON list of frame numbers and durations in milliseconds")
		cmd.DurationVar(&timeout, "timeout", timeout, "time limit for this export")
	case "pixel-frame-diff":
		cmd.IntVar(&referenceFrame, "reference", 0, "one-based source frame to compare against")
		cmd.IntVar(&currentFrame, "current", 0, "one-based source frame to show")
		cmd.StringVar(&out, "out", "", "new difference .png file")
	case "pixel-review":
		cmd.StringVar(&requestFile, "rule", "", "pixel review rule JSON")
		cmd.DurationVar(&timeout, "timeout", timeout, "time limit for this review")
	case "pixel-frame-project":
		cmd.IntVar(&currentFrame, "frame", 0, "one-based source frame to edit")
		cmd.IntVar(&cellSize, "cell-size", 1, "drawing pixels per original cell")
		cmd.StringVar(&out, "out", "", "new drawing directory")
	case "pixel-frame-copy":
		cmd.IntVar(&currentFrame, "frame", 0, "one-based source frame to replace")
		cmd.StringVar(&frameProject, "project", "", "saved drawing directory")
		cmd.StringVar(&revID, "rev", "", "saved drawing revision (default current)")
		cmd.StringVar(&out, "out", "", "new .aseprite file")
		cmd.DurationVar(&timeout, "timeout", timeout, "time limit for this export")
	case "pixel-sequence":
		cmd.StringVar(&requestFile, "recipe", "", "JSON recipe naming the output and ordering its segments")
		cmd.StringVar(&out, "out", "", "new .aseprite file")
		cmd.DurationVar(&timeout, "timeout", timeout, "time limit for assembling the sequence")
	}
	if err := cmd.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if cmd.NArg() != argc {
		return fmt.Errorf("E_SCHEMA: %s expects %d positional arguments", name, argc)
	}
	if timeout <= 0 {
		return fmt.Errorf("E_SCHEMA: %s timeout must be positive", name)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	store := workspace.Store{Dir: cmd.Arg(0)}
	switch name {
	case "ora-layers":
		return listRasterLayers(cmd.Arg(0))
	case "ora-split":
		return splitRasterFile(ctx, cmd.Arg(0), raster)
	case "pixel-review":
		data, err := os.ReadFile(requestFile)
		if err != nil {
			return err
		}
		var rule pilot.PixelReviewRule
		if !json.Valid(data) {
			return errors.New("检查规则须为 JSON 对象")
		}
		decoder := json.NewDecoder(strings.NewReader(string(data)))
		decoder.DisallowUnknownFields()
		if err = decoder.Decode(&rule); err != nil {
			return err
		}
		model, err := pilot.OpenPixelAnimation(ctx, cmd.Arg(0))
		if err != nil {
			return err
		}
		report, err := model.ReviewPixels(ctx, rule)
		if err != nil {
			return err
		}
		if err = printJSON(report); err != nil {
			return err
		}
		if len(report.Issues) > 0 {
			return errPixelReviewFindings
		}
		return nil
	case "pixel-frame-diff":
		animation, err := pilot.OpenPixelAnimation(ctx, cmd.Arg(0))
		if err != nil {
			return err
		}
		report, err := workspace.ExportPixelFrameComparison(ctx, animation, referenceFrame, currentFrame, out)
		if err != nil {
			return err
		}
		return printJSON(report)
	case "pixel-frame-project":
		if out == "" {
			return errors.New("E_SCHEMA: pixel-frame-project requires -out DIRECTORY")
		}
		source := cmd.Arg(0)
		animation, err := pilot.OpenPixelAnimation(ctx, source)
		if err != nil {
			return err
		}
		stem := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
		title := fmt.Sprintf("%s · 第 %d 帧", stem, currentFrame)
		report, err := workspace.ImportPixelFrameProject(ctx, animation, currentFrame, cellSize, title, out)
		if err != nil {
			return err
		}
		return printJSON(report)
	case "pixel-frame-copy":
		if out == "" || frameProject == "" {
			return errors.New("E_SCHEMA: pixel-frame-copy requires -project DIRECTORY and -out FILE")
		}
		animation, err := pilot.OpenPixelAnimation(ctx, cmd.Arg(0))
		if err != nil {
			return err
		}
		report, err := workspace.ExportPixelFrameCopy(ctx, animation, currentFrame, workspace.Store{Dir: frameProject}, revID, out)
		if err != nil {
			return err
		}
		return printJSON(report)
	case "pixel-sequence":
		return exportPixelSequence(ctx, cmd.Arg(0), requestFile, out)
	case "pixel-animation":
		selectionCount := 0
		for _, selected := range []bool{videoAction != "", allVideoFrames, selectVideoFrames} {
			if selected {
				selectionCount++
			}
		}
		if selectionCount > 0 && export.Format != "mp4" {
			return errors.New("E_SCHEMA: -action, -all-frames and -frames apply to MP4 export")
		}
		if selectionCount > 1 {
			return errors.New("E_SCHEMA: choose one of -action, -all-frames or -frames")
		}
		var first, last int
		if selectVideoFrames {
			from, to, _ := strings.Cut(videoFrameRange, ":")
			var fromErr, toErr error
			first, fromErr = strconv.Atoi(from)
			last, toErr = strconv.Atoi(to)
			if fromErr != nil || toErr != nil {
				return errors.New("E_SCHEMA: -frames expects FIRST:LAST")
			}
		}
		animation, err := pilot.OpenPixelAnimation(ctx, cmd.Arg(0))
		if err != nil {
			return err
		}
		if frameTimings != "" {
			timings, err := readPixelTimings(frameTimings)
			if err != nil {
				return err
			}
			if err := animation.SetFrameTimings(timings); err != nil {
				return fmt.Errorf("E_SCHEMA: %w", err)
			}
		}
		if export.Format == "mp4" {
			var report workspace.PixelVideoExport
			switch {
			case allVideoFrames:
				report, err = workspace.ExportPixelTimelineVideo(ctx, animation, export.Out)
			case selectVideoFrames:
				report, err = workspace.ExportPixelFrameRangeVideo(ctx, animation, first, last, export.Out)
			default:
				report, err = workspace.ExportPixelVideo(ctx, animation, videoAction, export.Out)
			}
			if err != nil {
				return err
			}
			return printJSON(report)
		}
		report, err := workspace.ExportPixelAnimation(ctx, animation, export.Format, export.Out)
		if err != nil {
			return err
		}
		return printJSON(report)
	case "capabilities":
		type lengthCapability struct {
			PartID      string `json:"part_id"`
			Generator   string `json:"generator"`
			Mode        string `json:"mode"`
			LengthRange [2]int `json:"length_range_px"`
		}
		type pixelGuardCapability struct {
			AreaFields    []string `json:"area_fields"`
			RenderProfile string   `json:"render_profile"`
		}
		return printJSON(struct {
			FormatVersion                 int                  `json:"project_format_version"`
			ProtocolVersion               string               `json:"protocol_version"`
			Operations                    []string             `json:"operations"`
			RequestOperationLimit         int                  `json:"request_operation_limit"`
			DeclaredWriteIDLimit          int                  `json:"declared_write_id_limit"`
			MaxCanvasDimension            int                  `json:"max_canvas_dimension_px"`
			PathCoordinateLimit           int                  `json:"path_coordinate_limit_px"`
			BrushCoordinateLimit          int                  `json:"brush_coordinate_limit_px"`
			StrokeWidthMax                int                  `json:"stroke_width_max_px"`
			MaterialSlot                  string               `json:"material_slot"`
			MaterialSlots                 []pilot.Stage        `json:"material_slots"`
			Target                        string               `json:"material_target"`
			LengthEdit                    lengthCapability     `json:"length_edit"`
			PressureBrush                 string               `json:"pressure_brush"`
			PressureBrushes               []string             `json:"pressure_brushes"`
			PressureSampling              string               `json:"pressure_sampling"`
			PressureSamplingModes         []string             `json:"pressure_sampling_modes"`
			PressureSampleLimit           int                  `json:"pressure_sample_limit"`
			PressureOpacity               bool                 `json:"pressure_opacity"`
			BlendModes                    []string             `json:"blend_modes"`
			PrimitiveShapes               []string             `json:"primitive_shapes"`
			PathArcCommand                bool                 `json:"path_arc_command"`
			GradientKinds                 []string             `json:"gradient_kinds"`
			ColorSpaces                   []string             `json:"color_spaces"`
			MaskKinds                     []string             `json:"mask_kinds"`
			BooleanOps                    []string             `json:"boolean_ops"`
			LayerGroups                   bool                 `json:"layer_groups"`
			ColorAdjust                   bool                 `json:"color_adjust"`
			LayerEffects                  []string             `json:"layer_effects"`
			HatchTaperCross               bool                 `json:"hatch_taper_cross"`
			Symbols                       bool                 `json:"symbols"`
			TextPrimitive                 bool                 `json:"text_primitive"`
			RasterImagePrimitive          bool                 `json:"raster_image_primitive"`
			GeometryInspect               bool                 `json:"geometry_inspect"`
			TextureKinds                  []string             `json:"texture_kinds"`
			MaxBlurRadius                 int                  `json:"max_blur_radius_px"`
			FillRules                     []string             `json:"fill_rules"`
			MaxClipShapes                 int                  `json:"max_clip_shapes"`
			PaletteTokens                 bool                 `json:"palette_tokens"`
			HatchGenerator                string               `json:"hatch_generator"`
			HatchBandGenerator            string               `json:"hatch_band_generator"`
			HatchLineLimit                int                  `json:"hatch_line_limit"`
			DryGenerator                  string               `json:"dry_generator"`
			DryFiberGenerator             string               `json:"dry_fiber_generator"`
			DryPathGenerator              string               `json:"dry_path_generator"`
			DryRandom                     string               `json:"dry_random_algorithm"`
			DryGrainLimit                 int                  `json:"dry_grain_limit"`
			ObservationScopes             []string             `json:"observation_scopes"`
			ObservationMaxMargin          int                  `json:"observation_max_context_px"`
			PixelPickMaxHits              int                  `json:"pixel_pick_max_hits"`
			PixelPickMaxPoints            int                  `json:"pixel_pick_max_points"`
			PixelPickVisibleSummary       bool                 `json:"pixel_pick_visible_summary"`
			PixelPickProposal             bool                 `json:"pixel_pick_proposal"`
			PickColorSampling             bool                 `json:"pick_color_sampling"`
			PickSampleRadiusMax           int                  `json:"pick_sample_radius_max_px"`
			PixelGuard                    pixelGuardCapability `json:"pixel_guard"`
			InspectionScopes              []string             `json:"inspection_scopes"`
			WorkflowComparison            bool                 `json:"workflow_comparison"`
			StagedPaintStudy              bool                 `json:"staged_paint_study"`
			SnapshotRestore               bool                 `json:"snapshot_restore"`
			SnapshotFork                  bool                 `json:"snapshot_fork"`
			ExportFormats                 []string             `json:"export_formats"`
			AnimationBackend              string               `json:"animation_backend"`
			OpenStrokePaths               bool                 `json:"open_stroke_paths"`
			MaxOccludingShapes            int                  `json:"max_occluding_shapes"`
			MotionPartPNG                 bool                 `json:"motion_part_png"`
			DrawingRasterScaleMax         int                  `json:"drawing_raster_scale_max"`
			MotionPSDMeshCoverage         bool                 `json:"motion_psd_cubism_mesh_coverage"`
			SVGProfiles                   []string             `json:"svg_profiles"`
			SVGNativeStrokes              bool                 `json:"svg_native_strokes"`
			SVGOutputLimit                int                  `json:"svg_output_limit_bytes"`
			RefAudit                      bool                 `json:"ref_audit"`
			LayerVariants                 bool                 `json:"layer_variants"`
			VariantAudit                  bool                 `json:"variant_audit"`
			TransitionAudit               bool                 `json:"transition_audit"`
			PSDProfiles                   []string             `json:"psd_profiles"`
			PSDOutputLimit                int                  `json:"psd_output_limit_bytes"`
			InochiProfiles                []string             `json:"inp_profiles"`
			InochiPreview                 bool                 `json:"inp_preview"`
			InochiRasterScaleMax          int                  `json:"inp_raster_scale_max"`
			InochiStageZoom               bool                 `json:"inp_stage_zoom"`
			InochiOutputLimit             int                  `json:"inp_output_limit_bytes"`
			InochiRigTranslations         bool                 `json:"inp_rig_translations"`
			InochiRigChannels             []string             `json:"inp_rig_channels"`
			InochiSessionTracking         bool                 `json:"inp_session_tracking"`
			InochiRigGroups               bool                 `json:"inp_rig_groups"`
			InochiMeshDeformation         bool                 `json:"inp_mesh_deformation"`
			InochiTrackingKinds           []string             `json:"inp_tracking_kinds"`
			ZIPProfiles                   []string             `json:"zip_profiles"`
			PaintingTimeline              bool                 `json:"painting_timeline"`
			PaintingTimelineFormat        string               `json:"painting_timeline_format"`
			PaintingTimelineModes         []string             `json:"painting_timeline_modes"`
			PaintingTimelineExplode       bool                 `json:"painting_timeline_explode"`
			PaintingTimelineExplodeStyles []string             `json:"painting_timeline_explode_styles"`
			PaintingTimelineCursor        bool                 `json:"painting_timeline_cursor"`
			PaintingTimelineCursorStyles  []string             `json:"painting_timeline_cursor_styles"`
			PaintingTimelineVariants      bool                 `json:"painting_timeline_variants"`
			PaintingReplayHWEncodeModes   []string             `json:"painting_replay_hw_encode_modes"`
			PaintingReplayHWEncoders      []string             `json:"painting_replay_hw_encoders"`
			PaintingReplayGPUModes        []string             `json:"painting_replay_gpu_modes"`
			AutoNormalMap                 bool                 `json:"auto_normal_map"`
			RigTransfer                   bool                 `json:"rig_transfer"`
			PixelCompile                  bool                 `json:"pixel_compile"`
			MeshOpt                       bool                 `json:"mesh_opt"`
			StrokeVFX                     bool                 `json:"stroke_vfx"`
			ClipToBelowChaining           bool                 `json:"clip_to_below_chaining"`
			LineartTint                   bool                 `json:"lineart_tint"`
			GradientMapCurvesLevels       bool                 `json:"gradient_map_curves_levels"`
			SmudgeBrush                   bool                 `json:"smudge_brush"`
			PatternFill                   bool                 `json:"pattern_fill"`
			Speedlines                    bool                 `json:"speedlines"`
			ExpandStroke                  bool                 `json:"expand_stroke"`
			CustomStampTips               bool                 `json:"custom_stamp_tips"`
			GradientAlongStroke           bool                 `json:"gradient_along_stroke"`
			CJKVerticalPathText           bool                 `json:"cjk_vertical_path_text"`
			ReferenceFloodFill            bool                 `json:"reference_flood_fill"`
			Symmetry                      bool                 `json:"symmetry"`
			PerspectiveLatticeWarp        bool                 `json:"perspective_lattice_warp"`
			ValueSilhouetteDiagnostics    bool                 `json:"value_silhouette_diagnostics"`
			MultiRigPresets               bool                 `json:"multi_rig_presets"`
			MotionFX                      bool                 `json:"motion_fx"`
			HeadTurn25D                   bool                 `json:"head_turn_25d"`
			CastShadows                   bool                 `json:"cast_shadows"`
			ProsodyChoreograph            bool                 `json:"prosody_choreograph"`
			MotionRetarget                bool                 `json:"motion_retarget"`
			Collision2D                   bool                 `json:"collision_2d"`
			TurnaroundCompile             bool                 `json:"turnaround_compile"`
			SideGuide                     bool                 `json:"side_guide"`
			CorrespondentMesh             bool                 `json:"correspondent_mesh"`
			DZI6PostFX                    bool                 `json:"dzi6_postfx"`
			AdaptiveRemesh                bool                 `json:"adaptive_remesh"`
			RigDoctor                     bool                 `json:"rig_doctor"`
			RibbonMesh                    bool                 `json:"ribbon_mesh"`
			PhysicsPreset                 bool                 `json:"physics_preset"`
			WindTunnel                    bool                 `json:"wind_tunnel"`
			FoldShading                   bool                 `json:"fold_shading"`
			PerspectiveGrid               bool                 `json:"perspective_grid"`
			PathFilletSmooth              bool                 `json:"path_fillet_smooth"`
			RibbonBrush                   bool                 `json:"ribbon_brush"`
			ColorBalanceSelectiveLUT      bool                 `json:"color_balance_selective_lut"`
			UVBrushTexture                bool                 `json:"uv_brush_texture"`
			AnimeAtmosphereFX             bool                 `json:"anime_atmosphere_fx"`
			HalftoneRamp                  bool                 `json:"halftone_ramp"`
			ArtBrush                      bool                 `json:"art_brush"`
			PathBlend                     bool                 `json:"path_blend"`
			SpeechBubble                  bool                 `json:"speech_bubble"`
			RichTextSpans                 bool                 `json:"rich_text_spans"`
			ResizeCanvas                  bool                 `json:"resize_canvas"`
			PaletteAudit                  bool                 `json:"palette_audit"`
			HandRig                       bool                 `json:"hand_rig"`
			VBridgerMouth                 bool                 `json:"vbridger_mouth"`
			JellyEye                      bool                 `json:"jelly_eye"`
			JointCap                      bool                 `json:"joint_cap"`
			OutfitPacker                  bool                 `json:"outfit_packer"`
			TierAudit                     bool                 `json:"tier_audit"`
			SplitParity                   bool                 `json:"split_parity"`
			ComboStress                   bool                 `json:"combo_stress"`
			RigMirror                     bool                 `json:"rig_mirror"`
			CornerSynth                   bool                 `json:"corner_synth"`
			PartInpaint                   bool                 `json:"part_inpaint"`
			StructuralAudit               bool                 `json:"structural_audit"`
			OutfitMergeINP                bool                 `json:"outfit_merge_inp"`
			MCPProfiles                   bool                 `json:"mcp_profiles"`
			GripKit                       bool                 `json:"grip_kit"`
			PropIK                        bool                 `json:"prop_ik"`
			LegIK                         bool                 `json:"leg_ik"`
			ContactSeamAudit              bool                 `json:"contact_seam_audit"`
			AnatomicalROMGuard            bool                 `json:"anatomical_rom_guard"`
			GraspTaxonomy                 bool                 `json:"grasp_taxonomy"`
			BallisticJump                 bool                 `json:"ballistic_jump"`
			HandChiralitySolver           bool                 `json:"hand_chirality_solver"`
			PropPenetrationAudit          bool                 `json:"prop_penetration_audit"`
			PropRigBlueprint              bool                 `json:"prop_rig_blueprint"`
			HandScaleParityAudit          bool                 `json:"hand_scale_parity_audit"`
			HandSynth                     bool                 `json:"hand_synth"`
			PropKitSlicer                 bool                 `json:"prop_kit_slicer"`
			AutoSkinWeights               bool                 `json:"auto_skin_weights"`
			AdvancedIKSolver              bool                 `json:"advanced_ik_solver"`
			FullTRSBake                   bool                 `json:"full_trs_bake"`
			FullBodyIK                    bool                 `json:"fullbody_ik"`
			PixelCompilerV2               bool                 `json:"pixel_compiler_v2"`
			PetDualModeIK                 bool                 `json:"pet_dual_mode_ik"`
			SleeveMAPSolver               bool                 `json:"sleeve_map_solver"`
			DZI7SkipReadback              bool                 `json:"dzi7_skip_readback"`
			DirectVideoRender             bool                 `json:"direct_video_render"`
			InpSyncToProject              bool                 `json:"inp_sync_to_project"`
			AutoSplitProjectCommit        bool                 `json:"auto_split_project_commit"`
			VectorAutoSplit               bool                 `json:"vector_auto_split"`
		}{
			FormatVersion: 1, ProtocolVersion: "0.1", Operations: []string{
				"set_material_rgb", "set_stroke_width", "set_opacity", "set_occlusion",
				"edit_path_length", "set_path", "translate_path", "scale_path", "rotate_path", "flip_path", "offset_path",
				"add_shape", "add_layer", "add_marks", "remove_mark", "remove_layer",
				"duplicate_mark", "duplicate_layer", "rename_layer", "set_layer_hidden",
				"reorder_layer", "reorder_mark",
				"set_layer_lock", "set_layer_variant", "set_layer_style",
				"set_gradient", "set_blend_mode", "set_blur", "set_texture", "set_palette_color",
				"set_pressure_stroke", "set_hatch", "set_dry_brush", "reseed",
				"transform_layer", "boolean_path",
				"add_group", "remove_group", "set_group_style", "set_layer_group",
				"set_color_adjust", "set_effects",
				"add_symbol", "remove_symbol",
				"flood_fill", "expand_stroke", "warp_layer", "split_symmetry", "set_lineart_tint",
				"project_perspective", "fillet_path", "smooth_path", "blend_paths", "resize_canvas",
				"set_motion_parts", "set_inochi_rig", "clear_inochi_rig", "set_rig_preset", "remove_rig_preset",
			},
			RequestOperationLimit: workspace.MaxRequestOperations, DeclaredWriteIDLimit: workspace.MaxDeclaredWriteIDs,
			MaxCanvasDimension: pilot.MaxCanvasDimension, PathCoordinateLimit: pilot.PathCoordinateLimit,
			BrushCoordinateLimit: pilot.BrushCoordinateLimit,
			StrokeWidthMax:       pilot.MaxStrokeWidth,
			MaterialSlot:         "base", MaterialSlots: []pilot.Stage{pilot.Base, pilot.Lineart, pilot.Shade},
			Target:           "stable ID of a paint operation in the selected stage",
			PressureBrush:    pilot.PressureBrush,
			PressureBrushes:  []string{pilot.PressureBrush, pilot.PressureFlatBrush},
			PressureSampling: pilot.PressureSampling, PressureSampleLimit: pilot.MaxPressureSamples,
			PressureSamplingModes: []string{pilot.PressureSampling, pilot.PressureCubic},
			PressureOpacity:       true,
			BlendModes: []string{
				pilot.BlendNormal, pilot.BlendMultiply, pilot.BlendScreen, pilot.BlendOverlay,
				pilot.BlendSoftLight, pilot.BlendHardLight, pilot.BlendAdd, pilot.BlendDarken,
				pilot.BlendLighten, pilot.BlendColorDodge, pilot.BlendColorBurn, pilot.BlendErase,
				pilot.BlendHue, pilot.BlendSaturation, pilot.BlendColor, pilot.BlendLuminosity,
			},
			PrimitiveShapes: []string{
				pilot.PrimitiveRect, pilot.PrimitiveCircle, pilot.PrimitiveEllipse,
				pilot.PrimitivePolygon, pilot.PrimitiveStar,
			},
			PathArcCommand:       true,
			GradientKinds:        []string{pilot.GradientLinear, pilot.GradientRadial, pilot.GradientConic, pilot.GradientMesh},
			ColorSpaces:          []string{pilot.ColorSpaceSRGB, pilot.ColorSpaceLinear, pilot.ColorSpaceOKLab, pilot.ColorSpacePigment},
			MaskKinds:            []string{pilot.MaskLinear, pilot.MaskRadial, pilot.MaskShape},
			BooleanOps:           []string{pilot.BoolUnion, pilot.BoolSubtract, pilot.BoolIntersect, pilot.BoolXOR},
			LayerGroups:          true,
			ColorAdjust:          true,
			LayerEffects: []string{
				pilot.EffectDropShadow, pilot.EffectOuterGlow, pilot.EffectOutline,
				pilot.EffectInnerShadow, pilot.EffectInnerGlow, pilot.EffectBloom, pilot.EffectLightWrap,
				pilot.EffectMotionBlur, pilot.EffectRadialBlur, pilot.EffectChromaticAberration, pilot.EffectWetEdge,
				pilot.EffectGodRays, pilot.EffectBokehBlur, pilot.EffectVignette, pilot.EffectFilmGrain, pilot.EffectHalftoneRamp,
			},
			HatchTaperCross:      true,
			Symbols:              true,
			TextPrimitive:        true,
			RasterImagePrimitive: true,
			GeometryInspect:      true,
			TextureKinds:         []string{pilot.TexturePaperGrain, pilot.TextureNoise, pilot.TextureHalftone},
			MaxBlurRadius:        pilot.MaxBlurRadius,
			FillRules:            []string{pilot.FillRuleNonZero, pilot.FillRuleEvenOdd},
			MaxClipShapes:        pilot.MaxClipShapes,
			PaletteTokens:        true,
			HatchGenerator:       pilot.HatchGenerator, HatchBandGenerator: pilot.HatchBandGenerator,
			HatchLineLimit:    pilot.MaxHatchLines,
			DryGenerator:      pilot.DryGenerator, DryFiberGenerator: pilot.DryFiberGenerator,
			DryPathGenerator:  pilot.DryPathGenerator,
			DryRandom:         pilot.DryRandom, DryGrainLimit: pilot.MaxDryGrains,
			ObservationScopes: []string{"layer", "shape", "mark"}, ObservationMaxMargin: pilot.MaxObservationContext,
			PixelPickMaxHits:        pilot.MaxPixelPickHits,
			PixelPickMaxPoints:      pilot.MaxPixelPickPoints,
			PixelPickVisibleSummary: true,
			PixelPickProposal:       true,
			PickColorSampling:       true,
			PickSampleRadiusMax:     pilot.MaxPixelSampleRadius,
			PixelGuard:              pixelGuardCapability{[]string{"allowed_rect_xywh", "allowed_mask_shape_id"}, pilot.RenderProfile},
			InspectionScopes:        []string{"workflow", "geometry", "motion", "motion-coverage", "value", "silhouette", "palette"},
			StagedPaintStudy:        true,
			WorkflowComparison:      true,
			AnimationBackend:        "inochi2d",
			OpenStrokePaths:         true,
			MaxOccludingShapes:      pilot.MaxOccludingShapes,
			SnapshotRestore:         true,
			SnapshotFork:            true,
			MotionPartPNG:           true,
			DrawingRasterScaleMax:   pilot.MaxRasterExportScale,
			MotionPSDMeshCoverage:   true,
			ExportFormats:           []string{"png", "ora", "svg", "psd", "inp", "zip", "aseprite", "dzpet", "spine", "godot"}, SVGProfiles: []string{pilot.SVGStrictVector, pilot.SVGHybrid},
			SVGNativeStrokes: true,
			SVGOutputLimit:   pilot.MaxSVGBytes,
			RefAudit:         true,
			LayerVariants:    true,
			VariantAudit:     true,
			TransitionAudit:  true,
			PSDProfiles:      []string{pilot.PSDDrawingProfile, pilot.PSDCubismProfile}, PSDOutputLimit: pilot.MaxPSDBytes,
			InochiProfiles: []string{pilot.InochiProfile, "stock-inochi-0.8", pilot.ProfileNijiliveExt}, InochiOutputLimit: pilot.MaxInochiBytes,
			InochiRigTranslations:         true,
			InochiRigChannels:             []string{"translate_x", "translate_y", "scale_x", "scale_y", "rotate_z", "opacity"},
			InochiPreview:                 true,
			InochiRasterScaleMax:          pilot.MaxRasterExportScale,
			InochiStageZoom:               true,
			InochiSessionTracking:         true,
			InochiRigGroups:               true,
			InochiMeshDeformation:         true,
			InochiTrackingKinds:           []string{"blendshape", "bone_roll", "bone_pitch", "bone_yaw"},
			ZIPProfiles:                   []string{workspace.InochiBundleProfile},
			PaintingTimeline:              true,
			PaintingTimelineFormat:        timeline.Format,
			PaintingTimelineModes:         []string{timeline.ModeComposed, timeline.ModeRevision, timeline.ModeHistory},
			PaintingTimelineExplode:       true,
			PaintingTimelineExplodeStyles: []string{timeline.ExplodeStyleIsometric, timeline.ExplodeStyleHorizontal, timeline.ExplodeStyleCascade, timeline.ExplodeStyleSweep, timeline.ExplodeStyleShelf},
			PaintingTimelineCursor:        true,
			PaintingTimelineCursorStyles:  []string{timeline.CursorStyleBrush, timeline.CursorStylePen, timeline.CursorStyleRing},
			PaintingTimelineVariants:      true,
			PaintingReplayHWEncodeModes:   timeline.HardwareEncodeModes(),
			PaintingReplayHWEncoders:      timeline.HardwareH264Encoders(),
			PaintingReplayGPUModes:        gpuRenderModes,
			AutoNormalMap:                 true,
			RigTransfer:                   true,
			PixelCompile:                  true,
			MeshOpt:                       true,
			StrokeVFX:                     true,
			ClipToBelowChaining:           true,
			LineartTint:                   true,
			GradientMapCurvesLevels:       true,
			SmudgeBrush:                   true,
			PatternFill:                   true,
			Speedlines:                    true,
			ExpandStroke:                  true,
			CustomStampTips:               true,
			GradientAlongStroke:           true,
			CJKVerticalPathText:           true,
			ReferenceFloodFill:            true,
			Symmetry:                      true,
			PerspectiveLatticeWarp:        true,
			ValueSilhouetteDiagnostics:    true,
			MultiRigPresets:               true,
			MotionFX:                      true,
			HeadTurn25D:                   true,
			CastShadows:                   true,
			ProsodyChoreograph:            true,
			MotionRetarget:                true,
			Collision2D:                   true,
			TurnaroundCompile:             true,
			SideGuide:                     true,
			CorrespondentMesh:             true,
			DZI6PostFX:                    true,
			AdaptiveRemesh:                true,
			RigDoctor:                     true,
			RibbonMesh:                    true,
			PhysicsPreset:                 true,
			WindTunnel:                    true,
			FoldShading:                   true,
			PerspectiveGrid:               true,
			PathFilletSmooth:              true,
			RibbonBrush:                   true,
			ColorBalanceSelectiveLUT:      true,
			UVBrushTexture:                true,
			AnimeAtmosphereFX:             true,
			HalftoneRamp:                  true,
			ArtBrush:                      true,
			PathBlend:                     true,
			SpeechBubble:                  true,
			RichTextSpans:                 true,
			ResizeCanvas:                  true,
			PaletteAudit:                  true,
			HandRig:                       true,
			VBridgerMouth:                 true,
			JellyEye:                      true,
			JointCap:                      true,
			OutfitPacker:                  true,
			TierAudit:                     true,
			SplitParity:                   true,
			ComboStress:                   true,
			RigMirror:                     true,
			CornerSynth:                   true,
			PartInpaint:                   true,
			StructuralAudit:               true,
			OutfitMergeINP:                true,
			MCPProfiles:                   true,
			GripKit:                       true,
			PropIK:                        true,
			LegIK:                         true,
			ContactSeamAudit:              true,
			AnatomicalROMGuard:            true,
			GraspTaxonomy:                 true,
			BallisticJump:                 true,
			HandChiralitySolver:           true,
			PropPenetrationAudit:          true,
			PropRigBlueprint:              true,
			HandScaleParityAudit:          true,
			HandSynth:                     true,
			PropKitSlicer:                 true,
			AutoSkinWeights:               true,
			AdvancedIKSolver:              true,
			FullTRSBake:                   true,
			FullBodyIK:                    true,
			PixelCompilerV2:               true,
			PetDualModeIK:                 true,
			SleeveMAPSolver:               true,
			DZI7SkipReadback:              true,
			DirectVideoRender:             true,
			InpSyncToProject:              true,
			AutoSplitProjectCommit:        true,
			VectorAutoSplit:               true,
			LengthEdit: lengthCapability{pilot.FringeShape, pilot.FringeGenerator, "stretch",
				[2]int{pilot.FringeMinLength, pilot.FringeMaxLength}},
		})
	case "observe":
		return observe(ctx, store, revID, from, scope, margin, out)
	case "pick":
		return pickPixels(ctx, store, revID, proposalFile, pickAt, pickPoints, pickOptions)
	case "export":
		if strings.TrimSpace(gpuMode) != "" {
			if err := setGPURenderMode(gpuMode); err != nil {
				return err
			}
		}
		if export.RasterScale == 0 {
			return errors.New("E_SCHEMA: -scale must be at least 1")
		}
		if export.InochiStageZoom == 0 {
			return errors.New("E_SCHEMA: -inochi-stage-zoom must be at least 1")
		}
		if proposalFile != "" {
			proposal, err := readProposal(proposalFile)
			if err != nil {
				return err
			}
			export.Proposal = &proposal
		}
		if export.Format == "inp" && export.Profile != "" {
			export.InochiProfile = export.Profile
		}
		if autoNormal {
			export.AutoNormalMap = &pilot.InochiAutoNormal{
				Enabled:  true,
				Profile:  normalProfile,
				Strength: normalStrength,
				Mode:     normalMode,
				FaceMode: normalFaceMode,
			}
		}
		return exportFile(ctx, cmd.Arg(0), export)
	case "init":
		p, err := initialProject(plan)
		if err != nil {
			return err
		}
		head, err := store.Init(p)
		if err != nil {
			return err
		}
		return printJSON(head)
	case "migrate":
		p, err := pilot.Load(cmd.Arg(0))
		if err != nil {
			return err
		}
		head, err := (workspace.Store{Dir: cmd.Arg(1)}).Init(p)
		if err != nil {
			return err
		}
		return printJSON(head)
	case "fork":
		head, snapshots, err := store.ReadSnapshots(ctx, revID)
		if err != nil {
			return err
		}
		selected := snapshots[0]
		revision := selected.Revision
		revision.ID, revision.Parent, revision.Edit = "r001", "", nil
		fork := workspace.Store{Dir: cmd.Arg(1)}
		newHead, err := fork.Init(pilot.Project{Format: pilot.Format, Current: revision.ID, Revisions: []pilot.Revision{revision}})
		if err != nil {
			return err
		}
		type origin struct {
			ProjectID string                `json:"project_id"`
			Revision  workspace.RevisionRef `json:"revision"`
		}
		return printJSON(struct {
			workspace.Head
			Source origin `json:"source"`
		}{newHead, origin{head.ProjectID, selected.Ref}})
	case "plan", "preview":
		if requestFile == "" || (name == "preview" && out == "") {
			return errors.New("E_SCHEMA: request path and preview output path are required")
		}
		req, err := readRequest(requestFile)
		if err != nil {
			return err
		}
		prepare := store.Plan
		if name == "preview" {
			prepare = store.Preview
		}
		proposal, err := prepare(ctx, req)
		if err != nil {
			return err
		}
		before, err := store.ProposalBase(proposal)
		if err != nil {
			return err
		}
		impact, err := pilot.InspectWorkflowImpact(before, proposal.Candidate)
		if err != nil {
			return fmt.Errorf("E_STALE: %w", err)
		}
		planImpact := &impact
		var observation *previewObservation
		if name == "preview" {
			planImpact = nil
			observation, err = writePreview(ctx, out, before, proposal, impact)
			if err != nil {
				return err
			}
		}
		return printJSON(struct {
			Status          string                      `json:"status"`
			Base            workspace.RevisionRef       `json:"base"`
			ActualWriteIDs  []string                    `json:"actual_write_ids"`
			RequestDigest   string                      `json:"request_digest"`
			CandidateDigest string                      `json:"candidate_digest"`
			Edit            *pilot.Edit                 `json:"edit,omitempty"`
			PixelGuard      *workspace.PixelGuardReport `json:"pixel_guard,omitempty"`
			Observation     *previewObservation         `json:"observation,omitempty"`
			StageImpact     *pilot.WorkflowImpact       `json:"stage_impact,omitempty"`
			ProposalPath    string                      `json:"proposal_path,omitempty"`
			PreviewPath     string                      `json:"preview_path,omitempty"`
		}{Status: "ok", Base: proposal.Base, ActualWriteIDs: proposal.ChangedIDs,
			RequestDigest: proposal.RequestDigest, CandidateDigest: proposal.CandidateDigest, Edit: proposal.Candidate.Edit,
			PixelGuard: proposal.PixelGuard, Observation: observation, StageImpact: planImpact,
			ProposalPath: outputPath(out, "proposal.json"), PreviewPath: outputPath(out, "preview.png")})
	case "commit":
		if proposalFile == "" {
			return errors.New("E_SCHEMA: proposal path is required")
		}
		proposal, err := readProposal(proposalFile)
		if err != nil {
			return err
		}
		receipt, replayed, err := store.Commit(ctx, proposal)
		if err != nil {
			return err
		}
		return printJSON(struct {
			Status   string            `json:"status"`
			Replayed bool              `json:"replayed"`
			Receipt  workspace.Receipt `json:"receipt"`
		}{"ok", replayed, receipt})
	case "restore":
		if requestFile == "" {
			return errors.New("E_SCHEMA: restore request path is required")
		}
		f, err := os.Open(requestFile)
		if err != nil {
			return err
		}
		req, err := workspace.ReadRestoreRequest(f)
		if err := errors.Join(err, f.Close()); err != nil {
			return err
		}
		receipt, replayed, err := store.Restore(ctx, req)
		if err != nil {
			return err
		}
		return printJSON(struct {
			Status   string                   `json:"status"`
			Replayed bool                     `json:"replayed"`
			Receipt  workspace.RestoreReceipt `json:"receipt"`
		}{"ok", replayed, receipt})
	}
	return fmt.Errorf("unknown workspace command %q", name)
}

func initialProject(plan string) (pilot.Project, error) {
	if plan == "" {
		return pilot.New(), nil
	}
	f, err := os.Open(plan)
	if err != nil {
		return pilot.Project{}, err
	}
	p, err := pilot.ReadPlan(f)
	return p, errors.Join(err, f.Close())
}

func readRequest(path string) (workspace.Request, error) {
	f, err := os.Open(path)
	if err != nil {
		return workspace.Request{}, err
	}
	r, err := workspace.ReadRequest(f)
	return r, errors.Join(err, f.Close())
}

func readProposal(path string) (workspace.Proposal, error) {
	f, err := os.Open(path)
	if err != nil {
		return workspace.Proposal{}, err
	}
	p, err := workspace.ReadProposal(f)
	return p, errors.Join(err, f.Close())
}

type previewObservation struct {
	RenderProfile         string                      `json:"render_profile"`
	Base                  workspace.RevisionRef       `json:"base"`
	CandidateDigest       string                      `json:"candidate_digest"`
	BaselineRenderDigest  string                      `json:"baseline_render_digest"`
	CandidateRenderDigest string                      `json:"candidate_render_digest"`
	DiffPath              string                      `json:"diff_path"`
	Context               *previewContext             `json:"context,omitempty"`
	Motion                *motionEditObservation      `json:"motion,omitempty"`
	PixelGuard            *workspace.PixelGuardReport `json:"pixel_guard,omitempty"`
	StageImpact           pilot.WorkflowImpact        `json:"stage_impact"`
	pilot.PixelDiff
}

type previewContext struct {
	XYWH       [4]int `json:"document_xywh"`
	BeforePath string `json:"before_path"`
	AfterPath  string `json:"after_path"`
}

func writePreview(ctx context.Context, out string, before pilot.Revision, proposal workspace.Proposal, impact pilot.WorkflowImpact) (*previewObservation, error) {
	// The frozen candidate can be large. Keep the proposal wire JSON compact;
	// the separate observation file remains formatted for reading.
	data, err := json.Marshal(proposal)
	if err != nil {
		return nil, err
	}
	if len(data)+1 > workspace.MaxProposalBytes {
		return nil, errors.New("E_RESOURCE_LIMIT: serialized proposal exceeds maximum size")
	}
	first, err := pilot.RenderContext(ctx, before, "full", "")
	if err != nil {
		return nil, fmt.Errorf("E_RENDER: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	img, err := pilot.RenderContext(ctx, proposal.Candidate, "full", "")
	if err != nil {
		return nil, fmt.Errorf("E_RENDER: %w", err)
	}
	var motion pilot.MotionPreview
	if edit := proposal.Candidate.Edit; edit != nil && (len(edit.MotionPartIDs) != 0 || edit.MotionOrderChanged) {
		motion, err = pilot.PreviewMotionChange(ctx, before, proposal.Candidate)
		if err != nil {
			return nil, err
		}
	}
	diff, pixels, err := pilot.CompareImagesContext(ctx, first, img)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return nil, err
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return nil, err
	}
	if err := savePNG(filepath.Join(out, "preview.png"), img); err != nil {
		return nil, err
	}
	obs := &previewObservation{
		RenderProfile: before.Profile, Base: proposal.Base, CandidateDigest: proposal.CandidateDigest,
		BaselineRenderDigest:  pilot.RenderDigest(before.Profile, first),
		CandidateRenderDigest: pilot.RenderDigest(proposal.Candidate.Profile, img),
		DiffPath:              filepath.Join(out, "diff.png"), PixelDiff: pixels,
		PixelGuard: proposal.PixelGuard, StageImpact: impact,
	}
	if err := savePNG(obs.DiffPath, diff); err != nil {
		return nil, err
	}
	if pixels.Changed != 0 {
		x, y, w, h := pixels.Bounds[0], pixels.Bounds[1], pixels.Bounds[2], pixels.Bounds[3]
		r := image.Rect(x, y, x+w, y+h).Inset(-32).Intersect(img.Bounds())
		obs.Context = &previewContext{
			XYWH:       [4]int{r.Min.X, r.Min.Y, r.Dx(), r.Dy()},
			BeforePath: filepath.Join(out, "context-before.png"), AfterPath: filepath.Join(out, "context-after.png"),
		}
		if err := savePNG(obs.Context.BeforePath, first.SubImage(r)); err != nil {
			return nil, err
		}
		if err := savePNG(obs.Context.AfterPath, img.SubImage(r)); err != nil {
			return nil, err
		}
	}
	if motion.Comparison != nil {
		obs.Motion, err = writeMotionPreview(out, before.Profile, motion)
		if err != nil {
			return nil, err
		}
	}
	obsData, err := json.MarshalIndent(obs, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := saveOutput(filepath.Join(out, "observation.json"), append(obsData, '\n')); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := saveOutput(filepath.Join(out, "proposal.json"), append(data, '\n')); err != nil {
		return nil, err
	}
	return obs, nil
}

func outputPath(dir, name string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}

func printWorkspaceError(err error) {
	status, code := "error", "E_IO"
	var writeScope *workspace.WriteScopeViolation
	errors.As(err, &writeScope)
	var pixelGuard *workspace.PixelGuardReport
	var violation *workspace.PixelGuardViolation
	if errors.As(err, &violation) {
		pixelGuard = &violation.Report
	}
	switch {
	case errors.Is(err, context.Canceled):
		status, code = "cancelled", "E_CANCELLED"
	case errors.Is(err, context.DeadlineExceeded):
		status, code = "cancelled", "E_TIMEOUT"
	default:
		if prefix, _, found := strings.Cut(err.Error(), ":"); found && strings.HasPrefix(prefix, "E_") {
			code = prefix
		}
	}
	printJSON(struct {
		Status     string                         `json:"status"`
		Code       string                         `json:"code"`
		Message    string                         `json:"message"`
		PixelGuard *workspace.PixelGuardReport    `json:"pixel_guard,omitempty"`
		WriteScope *workspace.WriteScopeViolation `json:"write_scope,omitempty"`
	}{status, code, err.Error(), pixelGuard, writeScope})
}
