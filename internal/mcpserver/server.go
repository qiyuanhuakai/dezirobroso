package mcpserver

func objSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func strProp(def ...string) map[string]any {
	p := map[string]any{"type": "string"}
	if len(def) > 0 {
		p["default"] = def[0]
	}
	return p
}

func enumProp(def string, values ...string) map[string]any {
	p := map[string]any{"type": "string", "enum": values}
	if def != "" {
		p["default"] = def
	}
	return p
}

func boolProp(def ...bool) map[string]any {
	p := map[string]any{"type": "boolean"}
	if len(def) > 0 {
		p["default"] = def[0]
	}
	return p
}

func intProp(def ...int) map[string]any {
	p := map[string]any{"type": "integer"}
	if len(def) > 0 {
		p["default"] = def[0]
	}
	return p
}

func numProp(def ...float64) map[string]any {
	p := map[string]any{"type": "number"}
	if len(def) > 0 {
		p["default"] = def[0]
	}
	return p
}

func arrProp(itemType string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": itemType}}
}

func tupleIntProp(n int) map[string]any {
	return map[string]any{
		"type":     "array",
		"items":    map[string]any{"type": "integer"},
		"minItems": n,
		"maxItems": n,
	}
}

func mapProp(valSchema map[string]any) map[string]any {
	if valSchema == nil {
		return map[string]any{"type": "object"}
	}
	return map[string]any{"type": "object", "additionalProperties": valSchema}
}

func anyProp() map[string]any { return map[string]any{} }

func replaySharedProps() map[string]any {
	return map[string]any{
		"explode":            strProp(""),
		"explode_style":      strProp(""),
		"explode_reassemble": boolProp(),
		"explode_frames":     boolProp(),
		"explode_max_layers": intProp(0),
		"cursor":             boolProp(),
		"cursor_style":       strProp(""),
		"cursor_scale":       numProp(),
		"cursor_trail":       boolProp(),
		"include_variants":   boolProp(),
	}
}

func withProps(base map[string]any, extra map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

// NewServer creates a Server with all 73 Dezirobroso workbench MCP tools registered.
func NewServer(ws *Workspace) *Server {
	s := &Server{Workspace: ws}

	// =========================================================================
	// 1. Core Workspace & Drawing Editing (11 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_capabilities",
		Description: "Discover drawing engine features, edit operations, export formats, and available Inochi2D validation.",
		InputSchema: objSchema(map[string]any{}),
		Handler:     s.handleCapabilities,
	})
	s.Register(Tool{
		Name:        "workbench_init",
		Description: "Create an editable drawing project from a plan JSON. For staged reference studies (brief.paint_study present) or when preview=True, also exports an initial r001 preview PNG.",
		InputSchema: objSchema(map[string]any{
			"source_plan": strProp(),
			"preview":     boolProp(false),
		}, "source_plan"),
		Handler: s.handleInit,
	})
	s.Register(Tool{
		Name:        "workbench_init_reference_ink",
		Description: "Extract reference tone contours into an editable project for material/ink analysis.",
		InputSchema: objSchema(map[string]any{
			"reference": strProp(),
			"guides":    mapProp(nil),
		}, "reference", "guides"),
		Handler: s.handleInitReferenceInk,
	})
	s.Register(Tool{
		Name:        "workbench_fork_drawing",
		Description: "Start an independent editable drawing from one saved revision with the same frozen operations.",
		InputSchema: objSchema(map[string]any{
			"project":  strProp(),
			"revision": strProp(),
		}, "project"),
		Handler: s.handleForkDrawing,
	})
	s.Register(Tool{
		Name:        "workbench_inspect",
		Description: "Inspect a saved revision, its drawing readiness, ordered motion parts, optional geometry bounds/centroids, optional motion coverage, optional Rec.709 luminance value check, optional silhouette/dual-background alpha halo diagnostics, and optional OKLab dominant palette harmony & saturation audit.",
		InputSchema: objSchema(map[string]any{
			"project":                  strProp(),
			"revision":                 strProp(),
			"include_geometry":         boolProp(false),
			"include_motion_coverage":  boolProp(false),
			"expected_omission_layers": arrProp("string"),
			"include_value_check":      boolProp(false),
			"include_silhouette":       boolProp(false),
			"value_out":                strProp(),
			"silhouette_out":           strProp(),
			"dual_bg_out":              strProp(),
			"silhouette_layers":        arrProp("string"),
			"include_palette_audit":    boolProp(false),
			"palette_out":              strProp(),
			"palette_max_swatches":     intProp(6),
		}, "project"),
		Handler: s.handleInspect,
	})
	s.Register(Tool{
		Name:        "workbench_pick",
		Description: "Find drawing marks visible (or occluded) at output pixels, and optionally act as an eyedropper to sample exact/neighborhood RGBA and hex colors.",
		InputSchema: objSchema(map[string]any{
			"project":          strProp(),
			"points":           map[string]any{"type": "array", "items": tupleIntProp(2)},
			"revision":         strProp(),
			"proposal":         strProp(),
			"mode":             enumProp("full", "full", "lineart", "base"),
			"scale":            intProp(1),
			"limit":            intProp(8),
			"include_occluded": boolProp(false),
			"sample_color":     boolProp(false),
			"sample_radius":    intProp(0),
		}, "project", "points"),
		Handler: s.handlePick,
	})
	s.Register(Tool{
		Name:        "workbench_plan_edit",
		Description: "Dry-run an edit request against the current revision to verify write scope and stage impact. Supports v0.4.15 ops (transform_layer, boolean_path, add_group, remove_group, set_group_style, set_layer_group, set_color_adjust, set_effects, add_symbol, remove_symbol), v0.4.25 ops (flood_fill, expand_stroke, warp_layer, split_symmetry, set_lineart_tint), and v0.4.37 ops (project_perspective, fillet_path, smooth_path, blend_paths, resize_canvas).",
		InputSchema: objSchema(map[string]any{
			"project": strProp(),
			"request": mapProp(nil),
		}, "project", "request"),
		Handler: s.handlePlanEdit,
	})
	s.Register(Tool{
		Name:        "workbench_preview_edit",
		Description: "Preview an explicit workbench edit request, returning the frozen proposal and rendered preview PNG. Supports v0.4.15 ops (transform_layer, boolean_path, add_group, remove_group, set_group_style, set_layer_group, set_color_adjust, set_effects, add_symbol, remove_symbol), v0.4.25 ops (flood_fill, expand_stroke, warp_layer, split_symmetry, set_lineart_tint), and v0.4.37 ops (project_perspective, fillet_path, smooth_path, blend_paths, resize_canvas).",
		InputSchema: objSchema(map[string]any{
			"project": strProp(),
			"request": mapProp(nil),
		}, "project", "request"),
		Handler: s.handlePreviewEdit,
	})
	s.Register(Tool{
		Name:        "workbench_commit",
		Description: "Commit an explicitly reviewed preview proposal using the workbench transaction.",
		InputSchema: objSchema(map[string]any{
			"project":  strProp(),
			"proposal": strProp(),
		}, "project", "proposal"),
		Handler: s.handleCommit,
	})
	s.Register(Tool{
		Name:        "workbench_restore_revision",
		Description: "Append a restored revision after explicit selection. Base and source are exact inspect revision objects.",
		InputSchema: objSchema(map[string]any{
			"project":    strProp(),
			"project_id": strProp(),
			"base":       mapProp(nil),
			"source":     mapProp(nil),
			"request_id": strProp(),
		}, "project", "project_id", "base", "source", "request_id"),
		Handler: s.handleRestoreRevision,
	})
	s.Register(Tool{
		Name:        "workbench_export_drawing",
		Description: "Render PNG, layered ORA or PSD at 1–4x, or SVG (strict-vector or hybrid). Supports optional layer isolation, variant swap selection (GROUP -> NAME), and render mode (full/lineart/base/layout for PNG).",
		InputSchema: objSchema(map[string]any{
			"project":     strProp(),
			"format":      enumProp("png", "png", "ora", "psd", "svg"),
			"revision":    strProp(),
			"scale":       intProp(1),
			"layer":       strProp(),
			"rig_preset":  strProp(),
			"variant":     mapProp(strProp()),
			"mode":        enumProp("full", "full", "lineart", "base", "layout"),
			"svg_profile": enumProp("", "strict-vector", "hybrid"),
		}, "project"),
		Handler: s.handleExportDrawing,
	})

	// =========================================================================
	// 2. Reference Alignment, Diagnostics & Audits (6 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_ref_audit",
		Description: "Run fast native Go occlusion-aware reference audit against an aligned reference PNG.",
		InputSchema: objSchema(map[string]any{
			"project":             strProp(),
			"reference":           strProp(),
			"revision":            strProp(),
			"layers":              arrProp("string"),
			"propose_calibration": boolProp(false),
			"max_delta":           numProp(18.0),
		}, "project", "reference"),
		Handler: s.handleRefAudit,
	})
	s.Register(Tool{
		Name:        "workbench_variant",
		Description: "List, render contact sheets for, or audit pose/expression swap layer variants.",
		InputSchema: objSchema(map[string]any{
			"project":  strProp(),
			"action":   enumProp("audit", "list", "sheet", "audit"),
			"revision": strProp(),
			"group":    strProp(),
			"scale":    intProp(1),
		}, "project"),
		Handler: s.handleVariant,
	})
	s.Register(Tool{
		Name:        "workbench_align_reference",
		Description: "Align a reference image to the project canvas using named landmark pairs (canvas_xy & source_xy).",
		InputSchema: objSchema(map[string]any{
			"reference":          strProp(),
			"aligned_to":         strProp(),
			"landmarks":          mapProp(mapProp(arrProp("number"))),
			"sample_scale":       intProp(1),
			"source_artwork_box": tupleIntProp(4),
			"canvas_box":         tupleIntProp(4),
		}, "reference", "aligned_to", "landmarks"),
		Handler: s.handleAlignReference,
	})
	s.Register(Tool{
		Name:        "workbench_review_likeness",
		Description: "Review aligned artwork per region for silhouette, missed/extra strokes, and interior color.",
		InputSchema: objSchema(map[string]any{
			"reference":         strProp(),
			"draft":             strProp(),
			"regions":           mapProp(tupleIntProp(4)),
			"previous":          strProp(),
			"line_tolerance_px": numProp(2.0),
		}, "reference", "draft", "regions"),
		Handler: s.handleReviewLikeness,
	})
	s.Register(Tool{
		Name:        "workbench_diagnose_reference",
		Description: "Compare an aligned reference image to a saved revision OR a frozen edit proposal before commit.",
		InputSchema: objSchema(map[string]any{
			"project":       strProp(),
			"reference":     strProp(),
			"revision":      strProp(),
			"proposal":      strProp(),
			"regions":       mapProp(tupleIntProp(4)),
			"color_probes":  mapProp(mapProp(nil)),
			"alpha_mode":    enumProp("composite", "composite", "stored-rgb"),
			"focus":         strProp(),
			"focus_mask":    strProp(),
			"style_regions": mapProp(tupleIntProp(4)),
			"line_detail":   boolProp(false),
		}, "project", "reference"),
		Handler: s.handleDiagnoseReference,
	})
	s.Register(Tool{
		Name:        "workbench_diagnose_region",
		Description: "Diagnose a cropped aligned reference region for dark line accuracy (kind='line') or value/contrast/material style (kind='style').",
		InputSchema: objSchema(map[string]any{
			"project":                 strProp(),
			"reference":               strProp(),
			"canvas_box":              tupleIntProp(4),
			"kind":                    enumProp("line", "line", "style"),
			"revision":                strProp(),
			"regions":                 mapProp(tupleIntProp(4)),
			"background":              strProp("#ffffff"),
			"sample_scale":            intProp(1),
			"baseline_project":        strProp(),
			"baseline_revision":       strProp(),
			"render_mode":             enumProp("full", "full", "lineart"),
			"focus_mask":              strProp(),
			"link_extra_lines":        boolProp(false),
			"centerline":              boolProp(false),
			"audit_paint_occlusion":   boolProp(false),
			"supporting_reference":    strProp(),
			"compare_paint_stages":    boolProp(false),
			"guided_paths":            mapProp(map[string]any{"type": "array", "items": arrProp("number")}),
			"link_guided_lines":       boolProp(false),
			"nearby_radius_canvas_px": intProp(),
		}, "project", "reference", "canvas_box"),
		Handler: s.handleDiagnoseRegion,
	})

	// =========================================================================
	// 3. OpenRaster Tools (2 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_inspect_ora",
		Description: "List layer IDs, groups, offsets and visibility from a standalone ORA file.",
		InputSchema: objSchema(map[string]any{
			"source": strProp(),
		}, "source"),
		Handler: s.handleInspectORA,
	})
	s.Register(Tool{
		Name:        "workbench_split_ora_layer",
		Description: "Move selected pixels into a new layer directly above a normal ORA layer (supply rect, mask, or polygon).",
		InputSchema: objSchema(map[string]any{
			"source":  strProp(),
			"layer":   intProp(),
			"name":    strProp("选区"),
			"rect":    tupleIntProp(4),
			"mask":    strProp(),
			"polygon": map[string]any{"type": "array", "items": tupleIntProp(2)},
		}, "source", "layer"),
		Handler: s.handleSplitORALayer,
	})

	// =========================================================================
	// 4. Pixel Art & Frame Animation (7 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_import_pixel",
		Description: "Import a layered pixel grid JSON, PNG, ORA, Aseprite/timeline frame, or reference PNG into a pixel project.",
		InputSchema: objSchema(map[string]any{
			"source":           strProp(),
			"kind":             enumProp("auto", "auto", "grid", "png", "ora", "frame", "reference"),
			"cell_size":        intProp(1),
			"source_cell_size": intProp(1),
			"frame":            intProp(),
			"x_edges":          arrProp("integer"),
			"y_edges":          arrProp("integer"),
			"colors":           intProp(56),
			"alpha_threshold":  intProp(150),
		}, "source"),
		Handler: s.handleImportPixel,
	})
	s.Register(Tool{
		Name:        "workbench_edit_pixel",
		Description: "Preview pixel edits on one layer: paint/erase cells (action='paint') or extract cells to a new layer (action='split_layer').",
		InputSchema: objSchema(map[string]any{
			"project":        strProp(),
			"layer_id":       strProp(),
			"cells":          arrProp("object"),
			"action":         enumProp("paint", "paint", "split_layer"),
			"new_layer_name": strProp(),
			"cell_size":      intProp(),
		}, "project", "layer_id", "cells"),
		Handler: s.handleEditPixel,
	})
	s.Register(Tool{
		Name:        "workbench_replace_pixel_frame",
		Description: "Write a saved pixel project to one one-based Aseprite frame in a new animation copy.",
		InputSchema: objSchema(map[string]any{
			"source_animation": strProp(),
			"frame":            intProp(),
			"project":          strProp(),
			"revision":         strProp(),
		}, "source_animation", "frame", "project"),
		Handler: s.handleReplacePixelFrame,
	})
	s.Register(Tool{
		Name:        "workbench_pixel_animation",
		Description: "Build a layered pixel timeline from saved pose projects (action='build') or join actions/ranges into Aseprite (action='join').",
		InputSchema: objSchema(map[string]any{
			"action":   enumProp("build", "build", "join"),
			"poses":    mapProp(mapProp(strProp())),
			"actions":  arrProp("object"),
			"source":   strProp(),
			"name":     strProp(),
			"segments": arrProp("object"),
		}),
		Handler: s.handlePixelAnimation,
	})
	s.Register(Tool{
		Name:        "workbench_export_pixel",
		Description: "Export a pixel project or animation to Aseprite, PNG spritesheet, MP4 video, or logical palette grid JSON.",
		InputSchema: objSchema(map[string]any{
			"source":        strProp(),
			"format":        enumProp("aseprite", "aseprite", "spritesheet", "mp4", "grid"),
			"revision":      strProp(),
			"cell_size":     intProp(),
			"action":        strProp(),
			"frame_timings": arrProp("object"),
			"all_frames":    boolProp(false),
			"frame_range":   tupleIntProp(2),
		}, "source"),
		Handler: s.handleExportPixel,
	})
	s.Register(Tool{
		Name:        "workbench_compare_pixel_frames",
		Description: "Compare two one-based source frames in an Aseprite file or pixel timeline.",
		InputSchema: objSchema(map[string]any{
			"source":          strProp(),
			"reference_frame": intProp(),
			"current_frame":   intProp(),
		}, "source", "reference_frame", "current_frame"),
		Handler: s.handleComparePixelFrames,
	})
	s.Register(Tool{
		Name:        "workbench_pixel_review",
		Description: "Run native pixel motion health checks (contact, contour, area, or continuity) on an Aseprite or pixel timeline.",
		InputSchema: objSchema(map[string]any{
			"source": strProp(),
			"rule":   mapProp(nil),
		}, "source", "rule"),
		Handler: s.handlePixelReview,
	})

	// =========================================================================
	// 5. Painting Replay & Soundtrack (4 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_replay_timeline",
		Description: "Generate a painting replay timeline JSON (composed/revision/history) or inspect raw history (raw_history=True). Omit duration to derive the length from the artwork so no stage is starved.",
		InputSchema: objSchema(withProps(map[string]any{
			"project":         strProp(),
			"mode":            enumProp("composed", "composed", "revision", "history"),
			"raw_history":     boolProp(false),
			"revision":        strProp(),
			"from_revision":   strProp(),
			"to_revision":     strProp(),
			"duration":        strProp(),
			"hold_final":      strProp(),
			"overlap":         numProp(),
			"guides":          boolProp(true),
			"layers":          arrProp("string"),
			"include_cues":    boolProp(false),
			"phase_durations": mapProp(strProp()),
			"phase_merges":    arrProp("string"),
			"auto_compress":   boolProp(false),
			"max_concurrency": numProp(),
		}, replaySharedProps()), "project"),
		Handler: s.handleReplayTimeline,
	})
	s.Register(Tool{
		Name:        "workbench_replay_frame",
		Description: "Render a single painting replay scrub PNG frame at normalized progress [0, 1] or timestamp (e.g. '3s').",
		InputSchema: objSchema(withProps(map[string]any{
			"project":       strProp(),
			"progress":      numProp(),
			"at":            strProp(),
			"mode":          enumProp("composed", "composed", "revision", "history"),
			"timeline":      strProp(),
			"revision":      strProp(),
			"from_revision": strProp(),
			"to_revision":   strProp(),
			"layers":        arrProp("string"),
			"guides":        boolProp(),
			"resolution":    strProp(""),
			"scale":         intProp(1),
			"matte":         strProp(),
		}, replaySharedProps()), "project"),
		Handler: s.handleReplayFrame,
	})
	s.Register(Tool{
		Name:        "workbench_replay_export",
		Description: "Export a painting replay MP4 video (requires FFmpeg on PATH), with optional music track, 2.5D explode and an appended Inochi2D motion preview. Omit duration to derive the painting length from the artwork.",
		InputSchema: objSchema(withProps(map[string]any{
			"project":         strProp(),
			"mode":            enumProp("composed", "composed", "revision", "history"),
			"timeline":        strProp(),
			"revision":        strProp(),
			"from_revision":   strProp(),
			"to_revision":     strProp(),
			"layers":          arrProp("string"),
			"guides":          boolProp(),
			"duration":        strProp(),
			"max_concurrency": numProp(),
			"fps":             intProp(30),
			"resolution":      strProp("native"),
			"scale":           intProp(0),
			"matte":           strProp(),
			"crf":             intProp(15),
			"music":           strProp(),
			"music_gain":      numProp(),
			"motion":          strProp(),
			"motion_take":     strProp(),
			"motion_duration": strProp(),
			"motion_loop":     intProp(1),
			"motion_canvas":   strProp(),
			"motion_physics":  boolProp(false),
			"motion_blend":    strProp(),
		}, replaySharedProps()), "project"),
		Handler: s.handleReplayExport,
	})
	s.Register(Tool{
		Name:        "workbench_soundtrack",
		Description: "Synthesize a deterministic painting soundtrack or harmony-free foley WAV aligned to a timeline (action='synth'), layer an instrumental BGM with a procedural overlay (action='mix'), or mux audio into MP4 (action='mux').",
		InputSchema: objSchema(map[string]any{
			"action":       enumProp("synth", "synth", "mix", "mux"),
			"timeline":     strProp(),
			"style":        enumProp("ambient", "ambient", "sketch", "foley"),
			"key":          strProp("D"),
			"minor":        boolProp(false),
			"seed":         intProp(7),
			"gain":         numProp(),
			"brush":        boolProp(true),
			"brush_gain":   numProp(),
			"tempo":        numProp(),
			"bgm":          strProp(),
			"overlay":      strProp(),
			"bgm_gain":     numProp(),
			"overlay_gain": numProp(),
			"bgm_offset":   strProp(),
			"bgm_loop":     boolProp(false),
			"duck":         numProp(),
			"duration":     strProp(),
			"normalize":    boolProp(false),
			"target_lufs":  numProp(),
			"video":        strProp(),
			"audio":        strProp(),
			"fade_in":      strProp(),
			"fade_out":     strProp(),
		}),
		Handler: s.handleSoundtrack,
	})

	// =========================================================================
	// 6. Inochi2D & Desktop Pet (16 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_inspect_inochi",
		Description: "Inspect an INP/DZPET model's hash, parameters, Session bindings, and optional node tree/mesh details.",
		InputSchema: objSchema(map[string]any{
			"artifact":      strProp(),
			"include_nodes": boolProp(false),
			"node":          intProp(),
		}, "artifact"),
		Handler: s.handleInspectInochi,
	})
	s.Register(Tool{
		Name:        "workbench_render_inochi",
		Description: "Render transparent PNGs or a 9-frame contact strip (strip_frame) with the local Inochi2D SDK.",
		InputSchema: objSchema(map[string]any{
			"artifact":    strProp(),
			"pose":        mapProp(arrProp("number")),
			"timeline":    strProp(),
			"compare":     strProp(),
			"width":       intProp(1280),
			"height":      intProp(1440),
			"zoom":        numProp(1.0),
			"half":        boolProp(false),
			"physics":     boolProp(true),
			"pet_demo":    boolProp(false),
			"strip_frame": intProp(),
			"crop":        arrProp("integer"),
		}, "artifact"),
		Handler: s.handleRenderInochi,
	})
	s.Register(Tool{
		Name:        "workbench_export_inochi",
		Description: "Export a saved revision or frozen proposal as an Inochi2D stream bundle (.zip), .inp (stock-inochi-0.8 or nijilive-ext), desktop pet (.dzpet), Spine 4.x directory, or Godot 4.x directory.",
		InputSchema: objSchema(map[string]any{
			"project":               strProp(),
			"target":                enumProp("bundle", "bundle", "inp", "dzpet"),
			"format":                enumProp("", "inp", "zip", "dzpet", "spine", "godot"),
			"profile":               enumProp("", "stock-inochi-0.8", "inochi2d-0.8", "nijilive-ext"),
			"revision":              strProp(),
			"proposal":              strProp(),
			"rig":                   strProp(),
			"rig_preset":            strProp(),
			"scale":                 intProp(1),
			"stage_zoom":            intProp(1),
			"allow_controller_loss": boolProp(false),
			"auto_normal_map":       boolProp(false),
			"normal_profile":        enumProp("pillow", "dome", "pillow", "bevel", "cylinder", "flat", "face_sdf"),
			"normal_strength":       numProp(),
			"normal_mode":           enumProp("composite", "composite", "per_layer"),
			"normal_face_mode":      enumProp("flat", "flat", "sdf_shadow", "rim_only", "dome"),
			"render":                boolProp(false),
			"pose":                  mapProp(arrProp("number")),
			"timeline":              strProp(),
			"width":                 intProp(640),
			"height":                intProp(800),
		}, "project"),
		Handler: s.handleExportInochi,
	})
	s.Register(Tool{
		Name:        "workbench_measure_layers",
		Description: "Measure layered PSD or project MotionPart pixel geometry (tight bbox, centroid, pixel area, suggested pivots, multi-language roles, and health warnings).",
		InputSchema: objSchema(map[string]any{
			"psd_path":        strProp(),
			"project":         strProp(),
			"revision":        strProp(),
			"role_overrides":  mapProp(strProp()),
			"alpha_threshold": intProp(8),
		}),
		Handler: s.handleMeasureLayers,
	})
	s.Register(Tool{
		Name:        "workbench_auto_rig_inochi",
		Description: "Auto-rig a layered PSD directly to a verified .inp (when psd_path is given) or auto-rig an open project's enabled motion parts via transactional set_inochi_rig (when project is given).",
		InputSchema: objSchema(map[string]any{
			"psd_path":        strProp(),
			"project":         strProp(),
			"revision":        strProp(),
			"enable_arkit52":  boolProp(false),
			"enable_vbridger": boolProp(false),
			"enable_skeleton": boolProp(false),
			"disable_physics": boolProp(false),
			"mesh_mode":       enumProp("", "", "grid"),
			"role_overrides":  mapProp(strProp()),
			"commit":          boolProp(true),
		}),
		Handler: s.handleAutoRigInochi,
	})
	s.Register(Tool{
		Name:        "workbench_import_pet",
		Description: "Check a trusted INP or Creator INX at seven poses and wrap it unchanged in a .dzpet desktop package.",
		InputSchema: objSchema(map[string]any{
			"artifact": strProp(),
			"roles":    mapProp(strProp()),
		}, "artifact"),
		Handler: s.handleImportPet,
	})
	s.Register(Tool{
		Name:        "workbench_edit_inochi",
		Description: "Create a separate edited INP candidate (opacity/zsort/physics/anchor/vertex/deform/masks/grid) and run rig-audit.",
		InputSchema: objSchema(map[string]any{
			"artifact":     strProp(),
			"model_sha256": strProp(),
			"changes":      arrProp("object"),
		}, "artifact", "model_sha256", "changes"),
		Handler: s.handleEditInochi,
	})
	s.Register(Tool{
		Name:        "workbench_sync_inochi_texture",
		Description: "Replace one dedicated INP Part texture from a same-sized PNG or registered SVG group.",
		InputSchema: objSchema(map[string]any{
			"artifact":     strProp(),
			"model_sha256": strProp(),
			"node":         intProp(),
			"source":       strProp(),
			"group":        strProp(""),
			"canvas_width": intProp(0),
			"crop":         tupleIntProp(4),
		}, "artifact", "model_sha256", "node", "source"),
		Handler: s.handleSyncInochiTexture,
	})
	s.Register(Tool{
		Name:        "workbench_edit_pet_rig",
		Description: "Preview a reversible desktop-pet rig edit: mesh, attachment, shape transfer, accessory swing, or fold repair.",
		InputSchema: objSchema(map[string]any{
			"project":       strProp(),
			"action":        enumProp("", "mesh", "attachment", "shape", "accessory", "repair"),
			"part_id":       strProp(),
			"source_part":   strProp(),
			"target_part":   strProp(),
			"parts":         mapProp(strProp()),
			"parameter":     strProp(),
			"point":         arrProp("number"),
			"anchor":        anyProp(),
			"triangles":     arrProp("integer"),
			"free_vertices": arrProp("integer"),
			"contour":       map[string]any{"type": "array", "items": arrProp("number")},
			"vertices":      arrProp("integer"),
			"center":        arrProp("number"),
			"radius":        numProp(1.0),
			"strength":      numProp(1.0),
			"travel":        numProp(5.0),
			"mirror":        boolProp(false),
			"minimum_ratio": numProp(0.08),
			"pose":          mapProp(arrProp("number")),
		}, "project", "action"),
		Handler: s.handleEditPetRig,
	})
	s.Register(Tool{
		Name:        "workbench_prepare_live_cloth",
		Description: "Prepare a live cloth Inochi rig for one or more enabled motion parts.",
		InputSchema: objSchema(map[string]any{
			"project":       strProp(),
			"source_bundle": strProp(),
			"rig":           strProp(),
			"pieces":        arrProp("object"),
		}, "project", "source_bundle", "rig", "pieces"),
		Handler: s.handlePrepareLiveCloth,
	})
	s.Register(Tool{
		Name:        "workbench_audit_inochi_rig",
		Description: "Audit an INP/INX/DZPET rig for mesh folds, collapse, and travel; set sdk=True with timeline for SDK physics audit.",
		InputSchema: objSchema(map[string]any{
			"artifact": strProp(),
			"timeline": strProp(),
			"sdk":      boolProp(false),
		}, "artifact"),
		Handler: s.handleAuditInochiRig,
	})
	s.Register(Tool{
		Name:        "workbench_transition_audit",
		Description: "Audit gesture/variant transition smoothness (pop_ratio, peak_edge_inflation, min_alpha_ratio, and 8-frame strip).",
		InputSchema: objSchema(map[string]any{
			"artifact":   strProp(),
			"timeline":   strProp(),
			"frames_dir": strProp(),
			"width":      intProp(1024),
			"height":     intProp(1536),
			"zoom":       numProp(1.0),
			"crop":       tupleIntProp(4),
		}),
		Handler: s.handleTransitionAudit,
	})
	s.Register(Tool{
		Name:        "workbench_check_inochi_capture",
		Description: "Check model/timeline hashes, feed samples, and dropped frame counters in a capture receipt JSON.",
		InputSchema: objSchema(map[string]any{
			"artifact": strProp(),
			"receipt":  strProp(),
			"timeline": strProp(),
		}, "artifact", "receipt"),
		Handler: s.handleCheckInochiCapture,
	})
	s.Register(Tool{
		Name:        "workbench_verify_inochi",
		Description: "Verify an INP or stream bundle natively in Go; pass source_project to also check textures against saved art.",
		InputSchema: objSchema(map[string]any{
			"artifact":       strProp(),
			"source_project": strProp(),
		}, "artifact"),
		Handler: s.handleVerifyInochi,
	})
	s.Register(Tool{
		Name:        "workbench_review_motion",
		Description: "Review transparent runtime captures for silhouette-interior seams and detached moving details.",
		InputSchema: objSchema(map[string]any{
			"neutral":     strProp(),
			"poses":       mapProp(strProp()),
			"regions":     mapProp(tupleIntProp(4)),
			"attachments": mapProp(mapProp(nil)),
			"margin_px":   intProp(16),
			"alpha_floor": intProp(240),
		}, "neutral", "poses", "regions"),
		Handler: s.handleReviewMotion,
	})
	s.Register(Tool{
		Name:        "workbench_sweep_inochi",
		Description: "Sweep 1..6 parameters from neutral to extremes and 2D cell centers, then run seam/attachment motion review.",
		InputSchema: objSchema(map[string]any{
			"artifact":     strProp(),
			"parameters":   arrProp("string"),
			"regions":      mapProp(tupleIntProp(4)),
			"attachments":  mapProp(mapProp(nil)),
			"width":        intProp(720),
			"height":       intProp(780),
			"half":         boolProp(true),
			"combinations": arrProp("object"),
		}, "artifact", "parameters", "regions"),
		Handler: s.handleSweepInochi,
	})

	// =========================================================================
	// 7. v0.4.20 2.5D Normal Map, Rig Transfer, Pixel Compiler, Mesh Opt & VFX (5 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_generate_normal_map",
		Description: "Generate 2.5D tangent-space normal maps per part (with unified composite silhouette fusion, face-safe NPR protection, and resting-pose visibility filtering) and optional anime/cel/rim relit preview PNG for an open project revision.",
		InputSchema: objSchema(map[string]any{
			"project":             strProp(),
			"revision":            strProp(),
			"profile":             enumProp("pillow", "dome", "pillow", "bevel", "cylinder", "flat", "face_sdf"),
			"mode":                enumProp("composite", "composite", "per_layer"),
			"face_mode":           enumProp("flat", "flat", "sdf_shadow", "rim_only", "dome"),
			"light_mode":          enumProp("anime", "anime", "rim_only", "physical"),
			"radius":              numProp(0),
			"strength":            numProp(0),
			"double_shadow_guard": numProp(),
			"silhouette_weight":   numProp(),
			"local_relief":        numProp(),
			"rim_strength":        numProp(),
			"invert_y":            boolProp(false),
			"relight":             boolProp(false),
			"cel_steps":           intProp(0),
			"variant":             mapProp(strProp()),
			"rig":                 strProp(),
			"include_hidden":      boolProp(false),
		}, "project"),
		Handler: s.handleGenerateNormalMap,
	})
	s.Register(Tool{
		Name:        "workbench_transfer_rig",
		Description: "Losslessly transfer an InochiRig (mesh keyforms, skin weights, and anchors) from an older revision or rig JSON onto a target revision via MVC+RBF warping with optional fold repair and transactional commit.",
		InputSchema: objSchema(map[string]any{
			"project":            strProp(),
			"source_project":     strProp(),
			"source_revision":    strProp(),
			"target_revision":    strProp(),
			"rig":                strProp(),
			"method":             enumProp("hybrid", "hybrid", "mvc", "rbf"),
			"cage_samples":       intProp(48),
			"preserve_magnitude": boolProp(false),
			"repair_folds":       boolProp(true),
			"out_rig":            strProp(),
			"commit":             boolProp(true),
		}, "project"),
		Handler: s.handleTransferRig,
	})
	s.Register(Tool{
		Name:        "workbench_compile_pixel",
		Description: "Compile an open project revision into a crisp palette-locked dezirobroso-pixel-scene-v1 directory (scene.json + deduplicated cels) and optional layered .aseprite file.",
		InputSchema: objSchema(map[string]any{
			"project":        strProp(),
			"revision":       strProp(),
			"rig":            strProp(),
			"width":          intProp(),
			"height":         intProp(),
			"max_colors":     intProp(16),
			"clean_outline":  boolProp(true),
			"remove_orphans": boolProp(true),
			"auto_outline":   boolProp(false),
			"dither":         numProp(0),
			"aseprite":       boolProp(true),
			"frames":         intProp(1),
			"action_name":    strProp("idle"),
			"duration_ms":    intProp(100),
		}, "project", "width", "height"),
		Handler: s.handleCompilePixel,
	})
	s.Register(Tool{
		Name:        "workbench_optimize_mesh",
		Description: "Run 2D ARAP mesh deformation healing across an InochiRig (mode='arap') or synthesize dark-outline-safe occlusion bleed for a part PNG (mode='bleed').",
		InputSchema: objSchema(map[string]any{
			"mode":           enumProp("arap", "arap", "bleed"),
			"project":        strProp(),
			"revision":       strProp(),
			"rig":            strProp(),
			"max_stretch":    numProp(1.8),
			"min_area_ratio": numProp(0),
			"commit":         boolProp(true),
			"input":          strProp(),
			"margin":         intProp(16),
			"dir_x":          numProp(0),
			"dir_y":          numProp(0),
			"cone":           numProp(90),
			"expand":         boolProp(true),
			"feather":        intProp(0),
			"sample_depth":   intProp(3),
		}, "mode"),
		Handler: s.handleOptimizeMesh,
	})
	s.Register(Tool{
		Name:        "workbench_stroke_vfx",
		Description: "Apply deterministic hand-drawn line boil (mode='boil'), arc-length stroke-growth reveal (mode='growth'), or bake a stepped Boil::Phase + line_boil animation loop into an InochiRig (mode='bake_boil').",
		InputSchema: objSchema(map[string]any{
			"project":     strProp(),
			"revision":    strProp(),
			"mode":        enumProp("boil", "boil", "growth", "bake_boil"),
			"frame":       intProp(0),
			"amplitude":   numProp(1.2),
			"freq":        numProp(0.06),
			"hold":        intProp(2),
			"cycle":       intProp(3),
			"seed":        intProp(1),
			"progress":    numProp(0.5),
			"growth_mode": enumProp("cascade", "sequential", "parallel", "cascade"),
			"overlap":     numProp(0.35),
			"ease":        enumProp("ease_out", "linear", "ease_out", "ease_in_out"),
			"layers":      arrProp("string"),
			"parts":       arrProp("string"),
			"scale":       intProp(1),
			"rig":         strProp(),
			"commit":      boolProp(true),
		}, "project", "mode"),
		Handler: s.handleStrokeVFX,
	})

	// =========================================================================
	// 8. v0.4.30 MotionFX, 2.5D Head-Turn, Cast Shadows, Prosody, Retarget & Collision2D (6 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_apply_motion_fx",
		Description: "Apply second-order spring-damper dynamics filtering (anticipation, overshoot, settle) and optional hierarchical follow-through overlap to InochiRig animation lanes.",
		InputSchema: objSchema(map[string]any{
			"project":           strProp(),
			"revision":          strProp(),
			"rig":               strProp(),
			"preset":            enumProp("hair_soft", "snappy", "bouncy", "heavy", "anticipated", "hair_soft"),
			"f":                 numProp(),
			"zeta":              numProp(),
			"r":                 numProp(),
			"overlap_delay_sec": numProp(0),
			"overlap_gain":      numProp(1.12),
			"fps":               numProp(0),
			"animations":        arrProp("string"),
			"out_rig":           strProp(),
			"commit":            boolProp(true),
		}, "project"),
		Handler: s.handleApplyMotionFX,
	})
	s.Register(Tool{
		Name:        "workbench_synthesize_head_turn",
		Description: "Synthesize coupled 2D (Head::Yaw x Head::Pitch) 2.5D perspective deformation grids, optional Head::Roll deformations, and 1D zSort occlusion flip tracks into an InochiRig.",
		InputSchema: objSchema(map[string]any{
			"project":          strProp(),
			"revision":         strProp(),
			"rig":              strProp(),
			"max_yaw_deg":      numProp(35),
			"max_pitch_deg":    numProp(25),
			"max_roll_deg":     numProp(15),
			"perspective_dist": numProp(6),
			"grid_cols":        intProp(3),
			"grid_rows":        intProp(3),
			"include_roll":     boolProp(false),
			"param_name_2d":    strProp("Head::YawPitch"),
			"zsort_param_name": strProp("Head::Yaw"),
			"role_overrides":   mapProp(strProp()),
			"reference_poses":  arrProp("object"),
			"out_rig":          strProp(),
			"commit":           boolProp(true),
		}, "project"),
		Handler: s.handleSynthesizeHeadTurn,
	})
	s.Register(Tool{
		Name:        "workbench_compile_cast_shadows",
		Description: "Configure stock Inochi2D v0.8.7 Multiply + Mask warm anime cast shadows on an InochiRig and optionally render a composite shadow preview PNG shifted by (light_x, light_y).",
		InputSchema: objSchema(map[string]any{
			"project":        strProp(),
			"revision":       strProp(),
			"rig":            strProp(),
			"auto":           boolProp(true),
			"rules":          arrProp("object"),
			"blur_radius_px": intProp(),
			"opacity":        numProp(),
			"light_x":        numProp(0),
			"light_y":        numProp(0),
			"preview":        boolProp(true),
			"out_rig":        strProp(),
			"commit":         boolProp(true),
		}, "project"),
		Handler: s.handleCompileCastShadows,
	})
	s.Register(Tool{
		Name:        "workbench_choreograph_prosody",
		Description: "Analyze a WAV speech or music track using pure-Go DSP (YIN F0 pitch, stress peaks, breath pauses, BPM) and choreograph a multi-channel Inochi2D facial/head performance animation into an InochiRig.",
		InputSchema: objSchema(map[string]any{
			"project":        strProp(),
			"wav":            strProp(),
			"revision":       strProp(),
			"rig":            strProp(),
			"animation_name": strProp(),
			"mode":           enumProp("auto", "auto", "speech", "music"),
			"fps":            numProp(30),
			"expressiveness": numProp(1.0),
			"seed":           intProp(1),
			"out_rig":        strProp(),
			"commit":         boolProp(true),
		}, "project", "wav"),
		Handler: s.handleChoreographProsody,
	})
	s.Register(Tool{
		Name:        "workbench_retarget_motion",
		Description: "List built-in normalized motion presets (list_presets=true) or retarget a semantic preset / custom MotionClipIR onto a target project's skeleton with IK reach clamping and foot-lock pinning.",
		InputSchema: objSchema(map[string]any{
			"project":            strProp(),
			"list_presets":       boolProp(false),
			"revision":           strProp(),
			"rig":                strProp(),
			"preset":             strProp(),
			"ir":                 mapProp(nil),
			"ir_path":            strProp(),
			"sample_fps":         numProp(30),
			"enforce_foot_locks": boolProp(true),
			"out_rig":            strProp(),
			"commit":             boolProp(true),
		}),
		Handler: s.handleRetargetMotion,
	})
	s.Register(Tool{
		Name:        "workbench_audit_collisions",
		Description: "Synthesize 2D body capsule/circle colliders from character parts, audit pendulum hair/sleeve swing angles for body clipping, and optionally clamp colliding pendulums to safe collision-free gains.",
		InputSchema: objSchema(map[string]any{
			"project":            strProp(),
			"revision":           strProp(),
			"rig":                strProp(),
			"clamp":              boolProp(false),
			"particle_radius_px": numProp(4.0),
			"default_swing_deg":  numProp(45.0),
			"role_overrides":     mapProp(strProp()),
			"out_rig":            strProp(),
			"commit":             boolProp(false),
		}, "project"),
		Handler: s.handleAuditCollisions,
	})

	// =========================================================================
	// 9. v0.4.31 Turnaround, Side Guide, Corrmesh, Adaptmesh, Rig Doctor & DZI6 PostFX (6 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_compile_turnaround",
		Description: "Compile front (and optional side-profile) revisions into a stock Inochi2D v0.8.7 multi-view turnaround rig with Composite view groups (FrontRig, SideRightRig, optional mirrored SideLeftRig), crisp Stepped opacity handoffs on Turnaround::Yaw, shared expression parameter bus, and optional .inp export.",
		InputSchema: objSchema(map[string]any{
			"front_project":        strProp(),
			"front_revision":       strProp(),
			"side_project":         strProp(),
			"side_revision":        strProp(),
			"front_rig":            strProp(),
			"side_rig":             strProp(),
			"handoff_yaw_deg":      numProp(45),
			"stagger_spread_deg":   numProp(6),
			"mirror_right_for_left": boolProp(true),
			"align_at_handoff":     boolProp(true),
			"arap_relax":           boolProp(true),
			"yaw_param_name":       strProp("Turnaround::Yaw"),
			"role_overrides":       mapProp(strProp()),
			"out_rig":              strProp(),
			"out_inp":              strProp(),
			"write_inp":            boolProp(false),
			"commit":               boolProp(false),
		}, "front_project"),
		Handler: s.handleCompileTurnaround,
	})
	s.Register(Tool{
		Name:        "workbench_generate_side_guide",
		Description: "Generate a front-aligned 2.5D side-profile blueprint (exact anatomical Y levels, SideBounds, visibility hints, and deterministic PNG) from a project revision.",
		InputSchema: objSchema(map[string]any{
			"project":        strProp(),
			"revision":       strProp(),
			"facing":         enumProp("right", "right", "left"),
			"role_overrides": mapProp(strProp()),
			"out_png":        strProp(),
			"out_json":       strProp(),
		}, "project"),
		Handler: s.handleGenerateSideGuide,
	})
	s.Register(Tool{
		Name:        "workbench_build_correspondent_mesh",
		Description: "Build an isomorphic, fold-free correspondent mesh between a source and destination part across two revisions (via CDT + hybrid MVC/RBF + ARAP) and render a crack-free piecewise-affine view-morph preview PNG.",
		InputSchema: objSchema(map[string]any{
			"src_project":  strProp(),
			"src_revision": strProp(),
			"dst_project":  strProp(),
			"dst_revision": strProp(),
			"src_part":     strProp(),
			"dst_part":     strProp(),
			"morph_t":      numProp(0.5),
			"width":        intProp(256),
			"height":       intProp(256),
			"cage_samples": intProp(48),
			"out_json":     strProp(),
			"out_preview":  strProp(),
		}, "src_project", "dst_project", "src_part", "dst_part"),
		Handler: s.handleBuildCorrespondentMesh,
	})
	s.Register(Tool{
		Name:        "workbench_adaptive_remesh",
		Description: "Adaptively remesh deformable parts in an InochiRig using strain & bone-weight gradient heatmaps, transferring deformations, skin weights, and anchors losslessly with optional fold repair.",
		InputSchema: objSchema(map[string]any{
			"project":            strProp(),
			"revision":           strProp(),
			"rig":                strProp(),
			"target_ratio":       numProp(0.65),
			"min_spacing_px":     numProp(0),
			"max_spacing_px":     numProp(0),
			"hotspot_percentile": numProp(0.75),
			"parts":              arrProp("string"),
			"repair_folds":       boolProp(true),
			"out_rig":            strProp(),
			"commit":             boolProp(true),
		}, "project"),
		Handler: s.handleAdaptiveRemesh,
	})
	s.Register(Tool{
		Name:        "workbench_rig_doctor",
		Description: "Run unified multi-angle rig sweep and auto-repair (ARAP fold/over-stretch healing, pendulum collision clamping, turnaround handoff ghosting repair, and optional occlusion bleed synthesis).",
		InputSchema: objSchema(map[string]any{
			"project":          strProp(),
			"revision":         strProp(),
			"rig":              strProp(),
			"fix":              boolProp(true),
			"heal_arap":        boolProp(true),
			"clamp_collisions": boolProp(true),
			"synthesize_bleed": boolProp(false),
			"bleed_margin_px":  intProp(8),
			"fix_ghosting":     boolProp(true),
			"max_stretch":      numProp(2.2),
			"min_area_ratio":   numProp(0.05),
			"out_rig":          strProp(),
			"commit":           boolProp(true),
		}, "project"),
		Handler: s.handleRigDoctor,
	})
	s.Register(Tool{
		Name:        "workbench_render_dzi6_postfx",
		Description: "Render a frame from an INP model using the DZI6 native runtime with optional live zSort overrides and zero-conflict premultiplied RGBA8 post-FX (outer-silhouette rim lift, high-threshold bloom, premultiplied FXAA).",
		InputSchema: objSchema(map[string]any{
			"artifact":        strProp(),
			"width":           intProp(512),
			"height":          intProp(512),
			"zoom":            numProp(1.0),
			"fit":             boolProp(true),
			"rim_strength":    numProp(0),
			"rim_width_px":    numProp(2.0),
			"light_x":         numProp(0.7071),
			"light_y":         numProp(-0.7071),
			"rim_color":       strProp("#FFF5E6"),
			"bloom_strength":  numProp(0),
			"bloom_threshold": numProp(0.92),
			"bloom_radius_px": numProp(4.0),
			"fxaa_strength":   numProp(0),
			"zsort_overrides": mapProp(numProp()),
			"out_png":         strProp(),
		}, "artifact"),
		Handler: s.handleRenderDZI6PostFX,
	})

	// =========================================================================
	// 10. v0.4.35 Hair/Cloth Ribbon Mesh, Physics Presets, Wind-Tunnel & Fold Shading (4 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_generate_ribbon_mesh",
		Description: "Generate flow-aligned quad-strip ribbon meshes for elongated hair, ribbon, cloth, skirt, sleeve, or tail parts, resampling existing parameter deformations and optionally attaching spine bones and skin weights.",
		InputSchema: objSchema(map[string]any{
			"project":          strProp(),
			"revision":         strProp(),
			"rig":              strProp(),
			"parts":            arrProp("string"),
			"spine_segments":   intProp(8),
			"cross_cols":       intProp(3),
			"tip_density_bias": numProp(1.5),
			"root_mode":        enumProp("auto", "auto", "top", "bottom", "left", "right", "anchor"),
			"attach_skeleton":  boolProp(false),
			"bone_count":       intProp(4),
			"role_overrides":   mapProp(strProp()),
			"out_rig":          strProp(),
			"commit":           boolProp(true),
		}, "project"),
		Handler: s.handleGenerateRibbonMesh,
	})
	s.Register(Tool{
		Name:        "workbench_apply_physics_preset",
		Description: "List built-in semantic material physics presets (list_only=true) or apply a multi-stage S-curve pendulum cascade with automatic bilateral L/R frequency detuning and pinned-root sway deformations to an InochiRig.",
		InputSchema: objSchema(map[string]any{
			"project":         strProp(),
			"list_only":       boolProp(false),
			"revision":        strProp(),
			"rig":             strProp(),
			"preset":          strProp(),
			"parts":           arrProp("string"),
			"stage_count":     intProp(0),
			"detune_ratio":    numProp(0),
			"disable_detune":  boolProp(false),
			"gravity_scale":   numProp(0),
			"frequency_scale": numProp(0),
			"damping_scale":   numProp(0),
			"gain_scale":      numProp(0),
			"role_overrides":  mapProp(strProp()),
			"out_rig":         strProp(),
			"commit":          boolProp(true),
		}),
		Handler: s.handleApplyPhysicsPreset,
	})
	s.Register(Tool{
		Name:        "workbench_run_wind_tunnel",
		Description: "Run a pure-Go virtual wind-tunnel impulse simulation against a revision's pendulums and XPBD hair/cloth chains, returning quantitative settling/rebound/drift/penetration metrics, findings, diagnostic contact sheet PNG, and JSON report.",
		InputSchema: objSchema(map[string]any{
			"project":        strProp(),
			"revision":       strProp(),
			"rig":            strProp(),
			"impulse":        enumProp("gust_pulse", "head_flick_stop", "jump_land", "gust_pulse", "steady_breeze"),
			"duration_sec":   numProp(0),
			"fps":            numProp(0),
			"amplitude":      numProp(0),
			"preset":         strProp(),
			"parts":          arrProp("string"),
			"role_overrides": mapProp(strProp()),
			"out_sheet":      strProp(),
			"out_json":       strProp(),
		}, "project"),
		Handler: s.handleRunWindTunnel,
	})
	s.Register(Tool{
		Name:        "workbench_compile_fold_shading",
		Description: "Analyze mesh keyform curvature for hair/cloth parts, auto-pair companion shadow and highlight layers, and compile stock Inochi2D v0.8.7 Multiply/Screen/AddGlow styles, independence-safe Mask links, and Linear opacity/slide parameter channels.",
		InputSchema: objSchema(map[string]any{
			"project":              strProp(),
			"revision":             strProp(),
			"rig":                  strProp(),
			"parts":                arrProp("string"),
			"shadow_map":           mapProp(strProp()),
			"highlight_map":        mapProp(strProp()),
			"shadow_base_opacity":  numProp(0.05),
			"shadow_max_opacity":   numProp(0.65),
			"highlight_blend_mode": enumProp("Screen", "Screen", "AddGlow"),
			"highlight_slide_gain": numProp(0.5),
			"max_slide_px":         numProp(18.0),
			"role_overrides":       mapProp(strProp()),
			"out_rig":              strProp(),
			"commit":               boolProp(true),
		}, "project"),
		Handler: s.handleCompileFoldShading,
	})

	// =========================================================================
	// 11. v0.4.40 Commercial Rigging (6 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_build_hand_rig",
		Description: "Classify hand/finger/prop parts, build articulated 5-finger FK skeleton + HandSocket prop sandwich + curl/flip/gesture parameters, and refresh rest_v1.",
		InputSchema: objSchema(map[string]any{
			"project":       strProp(),
			"revision":      strProp(),
			"rig":           strProp(),
			"side":          enumProp("both", "left", "right", "both"),
			"include_flip":  boolProp(true),
			"socket_z_sort": numProp(-72.5),
			"max_curl_deg":  numProp(78.0),
			"out_rig":       strProp(),
			"commit":        boolProp(true),
		}, "project"),
		Handler: s.handleBuildHandRig,
	})
	s.Register(Tool{
		Name:        "workbench_compile_vbridger_mouth",
		Description: "Classify mouth layers, compile VBridger 2D MouthForm×MouthOpen + 1D tracking axes, clipping masks, and Multiply shadow styles, and refresh rest_v1.",
		InputSchema: objSchema(map[string]any{
			"project":              strProp(),
			"revision":             strProp(),
			"rig":                  strProp(),
			"grid_cols":            intProp(3),
			"grid_rows":            intProp(3),
			"max_open_px":          numProp(28.0),
			"enable_vbridger_axes": boolProp(true),
			"out_rig":              strProp(),
			"commit":               boolProp(true),
		}, "project"),
		Handler: s.handleCompileVBridgerMouth,
	})
	s.Register(Tool{
		Name:        "workbench_compile_jelly_eye",
		Description: "Classify eye layers, attach sclera clipping masks and Multiply/Screen/AddGlow styles, wire wave-blink/parallax/emotion parameters, create detuned SpringPendulum XY jelly highlight nodes, and refresh rest_v1.",
		InputSchema: objSchema(map[string]any{
			"project":          strProp(),
			"revision":         strProp(),
			"rig":              strProp(),
			"wave_phase_lag":   numProp(0.18),
			"jelly_frequency":  numProp(3.2),
			"jelly_damping":    numProp(0.32),
			"highlight_detune": numProp(0.15),
			"pendulum_parent":  strProp(),
			"out_rig":          strProp(),
			"commit":           boolProp(true),
		}, "project"),
		Handler: s.handleCompileJellyEye,
	})
	s.Register(Tool{
		Name:        "workbench_split_joint_capsule",
		Description: "Split a limb or finger PNG (or project motion part) into overlapping proximal/distal concentric capsule halves with RGB alpha bleed, optional multiply crease PNG, and ±90° zero-gap verification.",
		InputSchema: objSchema(map[string]any{
			"input_png":       strProp(),
			"project":         strProp(),
			"revision":        strProp(),
			"part_id":         strProp(),
			"kind":            enumProp("elbow", "elbow", "knee", "wrist", "shoulder", "finger"),
			"center_x":        numProp(0),
			"center_y":        numProp(0),
			"radius_px":       numProp(0),
			"overlap_ratio":   numProp(0.58),
			"bleed_margin_px": intProp(4),
			"generate_crease": boolProp(true),
			"out_dir":         strProp(),
		}),
		Handler: s.handleSplitJointCapsule,
	})
	s.Register(Tool{
		Name:        "workbench_pack_outfits",
		Description: "Deduplicate shared textures/parts across multiple outfit revisions or a combined .inp file, emit anatomy hierarchy groups, and synthesize outfit switch channels.",
		InputSchema: objSchema(map[string]any{
			"inp":                 strProp(),
			"outfits":             arrProp("object"),
			"switch_param_name":   strProp("Outfit::Select"),
			"deduplicate_by_hash": boolProp(true),
			"out_json":            strProp(),
		}),
		Handler: s.handlePackOutfits,
	})
	s.Register(Tool{
		Name:        "workbench_audit_commercial_tier",
		Description: "Evaluate a commercial Live2D / Inochi2D B/A/S/S+ maturity scorecard on an .inp model or project revision, emitting both JSON and Markdown reports.",
		InputSchema: objSchema(map[string]any{
			"inp":      strProp(),
			"project":  strProp(),
			"revision": strProp(),
			"rig":      strProp(),
			"title":    strProp(),
			"out_json": strProp(),
			"out_md":   strProp(),
		}),
		Handler: s.handleAuditCommercialTier,
	})

	return s
}
