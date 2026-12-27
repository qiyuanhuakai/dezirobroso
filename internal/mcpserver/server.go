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
		"layer_panel":        boolProp(),
		"layer_panel_width":  intProp(0),
		"layer_panel_theme":  strProp(""),
		"layer_panel_title":  strProp(""),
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

// NewServer creates a Server with the 40 consolidated v0.4.45 MCP tools registered
// (profile "all" = 40, "live2d" = 37, "pixel" = 10) plus all 73 legacy tool aliases
// callable silently via CallTool and tools/call for 100% backward compatibility.
func NewServer(ws *Workspace) *Server {
	s := &Server{Workspace: ws}

	// =========================================================================
	// 1. Core (9 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_capabilities",
		Description: "Discover drawing engine features, edit operations, export formats, MCP profiles, and available Inochi2D validation.",
		InputSchema: objSchema(map[string]any{}),
		Handler:     s.handleCapabilities,
	})
	s.Register(Tool{
		Name:        "workbench_init",
		Description: "Create an editable drawing project from a plan JSON (default) or extract reference tone contours when mode='reference_ink'.",
		InputSchema: objSchema(map[string]any{
			"mode":        enumProp("plan", "plan", "reference_ink"),
			"source_plan": strProp(),
			"preview":     boolProp(false),
			"reference":   strProp(),
			"guides":      mapProp(nil),
		}),
		Handler: s.handleInitConsolidated,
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
		Description: "Inspect a saved revision, drawing readiness, motion parts, geometry bounds, motion coverage, luminance value, silhouette halos, and OKLab palette harmony.",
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
		Description: "Find drawing marks visible (or occluded) at output pixels, and optionally act as an eyedropper to sample RGBA/hex colors.",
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
		Name:        "workbench_preview_edit",
		Description: "Preview an explicit workbench edit request (or set dry_run=true to plan/validate write scope and stage impact without rendering).",
		InputSchema: objSchema(map[string]any{
			"project": strProp(),
			"request": mapProp(nil),
			"dry_run": boolProp(false),
		}, "project", "request"),
		Handler: s.handlePreviewEditConsolidated,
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
		Description: "Render PNG, layered ORA or PSD at 1–4x, or SVG (strict-vector or hybrid) with optional layer isolation, variants, and rig presets.",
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
	// 2. Ref/Layer Prep (5 tools)
	// =========================================================================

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
		Name:        "workbench_ref_audit",
		Description: "Audit artwork against an aligned reference PNG: mode='fast' (occlusion-aware Go audit), 'likeness' (region color/line), 'proposal' (revision/proposal compare), or 'region' (cropped line/style diagnostics).",
		InputSchema: objSchema(map[string]any{
			"mode":                    enumProp("fast", "fast", "likeness", "proposal", "region"),
			"project":                 strProp(),
			"reference":               strProp(),
			"draft":                   strProp(),
			"previous":                strProp(),
			"revision":                strProp(),
			"proposal":                strProp(),
			"layers":                  arrProp("string"),
			"propose_calibration":     boolProp(false),
			"max_delta":               numProp(18.0),
			"regions":                 mapProp(tupleIntProp(4)),
			"line_tolerance_px":       numProp(2.0),
			"color_probes":            mapProp(mapProp(nil)),
			"alpha_mode":              enumProp("composite", "composite", "stored-rgb"),
			"focus":                   strProp(),
			"focus_mask":              strProp(),
			"style_regions":           mapProp(tupleIntProp(4)),
			"line_detail":             boolProp(false),
			"canvas_box":              tupleIntProp(4),
			"kind":                    enumProp("line", "line", "style"),
			"background":              strProp("#ffffff"),
			"sample_scale":            intProp(1),
			"baseline_project":        strProp(),
			"baseline_revision":       strProp(),
			"render_mode":             enumProp("full", "full", "lineart"),
			"link_extra_lines":        boolProp(false),
			"centerline":              boolProp(false),
			"audit_paint_occlusion":   boolProp(false),
			"supporting_reference":    strProp(),
			"compare_paint_stages":    boolProp(false),
			"guided_paths":            mapProp(map[string]any{"type": "array", "items": arrProp("number")}),
			"link_guided_lines":       boolProp(false),
			"nearby_radius_canvas_px": intProp(),
		}, "reference"),
		Handler: s.handleRefAuditConsolidated,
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
		Name:        "workbench_ora",
		Description: "Inspect ORA layer IDs/groups/offsets (action='inspect') or split selected pixels into a new layer (action='split', optionally committing back to project).",
		InputSchema: objSchema(map[string]any{
			"action":  enumProp("inspect", "inspect", "split"),
			"source":  strProp(),
			"layer":   intProp(),
			"name":    strProp("选区"),
			"rect":    tupleIntProp(4),
			"mask":    strProp(),
			"polygon": map[string]any{"type": "array", "items": tupleIntProp(2)},
			"project": strProp(),
			"commit":  boolProp(false),
			"group":   strProp(),
		}, "source"),
		Handler: s.handleORAConsolidated,
	})
	s.Register(Tool{
		Name:        "workbench_part_inpaint",
		Description: "Synthesize occluded texture/gradient fill behind overlapping parts using dark-lineart-safe harmonic diffusion (optionally commit back into project).",
		InputSchema: objSchema(map[string]any{
			"input_png":        strProp(),
			"occluder_png":     strProp(),
			"project":          strProp(),
			"revision":         strProp(),
			"part_id":          strProp(),
			"occluder_part_id": strProp(),
			"expand_px":        intProp(28),
			"exclude_dark":     boolProp(true),
			"out":              strProp(),
			"out_overlay":      strProp(),
			"commit":           boolProp(false),
			"replace_source":   boolProp(false),
			"group":            strProp(),
			"vector_mode":      enumProp("auto", "auto", "vector", "raster"),
		}),
		Handler: s.handlePartInpaint,
	})

	// =========================================================================
	// 3. Inochi Core (7 tools)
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
		Description: "Render transparent PNGs, stream directly to MP4/WebM video via FFmpeg (zero intermediate PNGs), export a 9-frame contact strip with the local Inochi2D SDK, or enable DZI6+ postfx / zsort_overrides.",
		InputSchema: objSchema(map[string]any{
			"artifact":        strProp(),
			"pose":            mapProp(arrProp("number")),
			"timeline":        strProp(),
			"compare":         strProp(),
			"width":           intProp(1280),
			"height":          intProp(1440),
			"zoom":            numProp(1.0),
			"fit":             boolProp(true),
			"half":            boolProp(false),
			"physics":         boolProp(true),
			"pet_demo":        boolProp(false),
			"strip_frame":     intProp(),
			"crop":            arrProp("integer"),
			"video":           boolProp(false),
			"background":      strProp("white"),
			"codec":           enumProp("auto", "auto", "nvenc", "libx264", "vp9"),
			"crf":             intProp(18),
			"postfx":          boolProp(false),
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
		Handler: s.handleRenderInochiConsolidated,
	})
	s.Register(Tool{
		Name:        "workbench_export_inochi",
		Description: "Export a saved revision or frozen proposal as an Inochi2D stream bundle (.zip), .inp, .dzpet, Spine 4.x, or Godot 4.x directory.",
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
		Description: "Measure layered PSD or project MotionPart pixel geometry (tight bbox, centroid, pixel area, suggested pivots, roles, and warnings).",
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
		Description: "Auto-rig a layered PSD to .inp or a project revision via set_inochi_rig. Supports tier='standard'|'s'|'s_plus' for commercial auto-rigging.",
		InputSchema: objSchema(map[string]any{
			"psd_path":        strProp(),
			"project":         strProp(),
			"revision":        strProp(),
			"tier":            enumProp("standard", "standard", "s", "s_plus"),
			"enable_arkit52":  boolProp(false),
			"enable_vbridger": boolProp(false),
			"enable_skeleton": boolProp(false),
			"disable_physics": boolProp(false),
			"mesh_mode":       enumProp("", "", "grid"),
			"role_overrides":  mapProp(strProp()),
			"commit":          boolProp(true),
		}),
		Handler: s.handleAutoRigInochiConsolidated,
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
		Description: "Sync textures between a drawing project and an .inp model: direction='to_inp' (replace one dedicated Part texture from PNG/SVG) or direction='to_project' (reverse-sync split/new/updated .inp Parts back into the drawing project while preserving vector layers).",
		InputSchema: objSchema(map[string]any{
			"direction":           enumProp("to_inp", "to_inp", "to_project"),
			"artifact":            strProp(),
			"model_sha256":        strProp(),
			"node":                intProp(),
			"source":              strProp(),
			"group":               strProp(""),
			"canvas_width":        intProp(0),
			"crop":                tupleIntProp(4),
			"project":             strProp(),
			"mode":                enumProp("merge", "merge", "overwrite", "replace_all"),
			"scale":               intProp(0),
			"stage_zoom":          numProp(0),
			"parts":               arrProp("string"),
			"exclude":             arrProp("string"),
			"hide_replaced":       arrProp("string"),
			"auto_hide_parents":   boolProp(false),
			"anchor_group":        strProp(""),
			"create_group":        boolProp(false),
			"id_prefix":           strProp(""),
			"rig_preset":          strProp(""),
			"update_motion_parts": boolProp(),
			"include_empty":       boolProp(false),
			"dry_run":             boolProp(false),
		}, "artifact"),
		Handler: s.handleSyncInochiTexture,
	})

	// =========================================================================
	// 4. Live2D Compilers (13 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_mesh_tool",
		Description: "Unified mesh tool: mode='ribbon' (flow-aligned quad-strip), 'adaptive' (strain-driven remesh), 'arap' (fold/stretch healing), 'bleed' (outline-safe occlusion bleed), 'correspondent' (isomorphic view-morph mesh), or 'auto_weights' (multi-bone capsule + heat-diffusion skin weights).",
		InputSchema: objSchema(map[string]any{
			"mode":               enumProp("arap", "ribbon", "adaptive", "arap", "bleed", "correspondent", "auto_weights"),
			"skeleton_json":      strProp(),
			"max_influences":     intProp(4),
			"smooth_iters":       intProp(3),
			"bone":               strProp(),
			"heatmap_out":        strProp(),
			"project":            strProp(),
			"revision":           strProp(),
			"rig":                strProp(),
			"parts":              arrProp("string"),
			"spine_segments":     intProp(8),
			"cross_cols":         intProp(3),
			"tip_density_bias":   numProp(1.5),
			"root_mode":          enumProp("auto", "auto", "top", "bottom", "left", "right", "anchor"),
			"attach_skeleton":    boolProp(false),
			"bone_count":         intProp(4),
			"role_overrides":     mapProp(strProp()),
			"target_ratio":       numProp(0.65),
			"min_spacing_px":     numProp(0),
			"max_spacing_px":     numProp(0),
			"hotspot_percentile": numProp(0.75),
			"repair_folds":       boolProp(true),
			"max_stretch":        numProp(1.8),
			"min_area_ratio":     numProp(0),
			"input":              strProp(),
			"margin":             intProp(16),
			"dir_x":              numProp(0),
			"dir_y":              numProp(0),
			"cone":               numProp(90),
			"expand":             boolProp(true),
			"feather":            intProp(0),
			"sample_depth":       intProp(3),
			"src_project":        strProp(),
			"src_revision":       strProp(),
			"dst_project":        strProp(),
			"dst_revision":       strProp(),
			"src_part":           strProp(),
			"dst_part":           strProp(),
			"morph_t":            numProp(0.5),
			"width":              intProp(256),
			"height":             intProp(256),
			"cage_samples":       intProp(48),
			"out_json":           strProp(),
			"out_preview":        strProp(),
			"out_rig":            strProp(),
			"commit":             boolProp(true),
		}, "mode"),
		Handler: s.handleMeshTool,
	})
	s.Register(Tool{
		Name:        "workbench_transfer_rig",
		Description: "Losslessly transfer an InochiRig from an older revision or rig JSON onto a target revision via MVC+RBF warping with optional fold repair.",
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
		Name:        "workbench_rig_mirror",
		Description: "Mirror symmetric L/R mesh topology, pivots, deformations, channels, and pendulums (with bilateral frequency detuning).",
		InputSchema: objSchema(map[string]any{
			"project":      strProp(),
			"revision":     strProp(),
			"rig":          strProp(),
			"direction":    enumProp("left_to_right", "left_to_right", "right_to_left"),
			"detune_ratio": numProp(0.12),
			"out_rig":      strProp(),
			"commit":       boolProp(true),
		}, "project"),
		Handler: s.handleRigMirror,
	})
	s.Register(Tool{
		Name:        "workbench_corner_synth",
		Description: "Automatically synthesize off-axis diagonal corners for 2D parameter grids with damping and fold prevention.",
		InputSchema: objSchema(map[string]any{
			"project":           strProp(),
			"revision":          strProp(),
			"rig":               strProp(),
			"params":            arrProp("string"),
			"damping":           numProp(0.88),
			"preserve_existing": boolProp(false),
			"out_rig":           strProp(),
			"commit":            boolProp(true),
		}, "project"),
		Handler: s.handleCornerSynth,
	})
	s.Register(Tool{
		Name:        "workbench_synthesize_head_turn",
		Description: "Synthesize coupled 2D (Head::Yaw x Head::Pitch) 2.5D perspective deformation grids, optional Head::Roll, and 1D zSort flip tracks.",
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
		Name:        "workbench_compile_turnaround",
		Description: "Compile multi-view turnaround rig (action='compile') or generate a front-aligned side-profile blueprint (action='side_guide').",
		InputSchema: objSchema(map[string]any{
			"action":                enumProp("compile", "compile", "side_guide"),
			"front_project":         strProp(),
			"front_revision":        strProp(),
			"side_project":          strProp(),
			"side_revision":         strProp(),
			"front_rig":             strProp(),
			"side_rig":              strProp(),
			"handoff_yaw_deg":       numProp(45),
			"stagger_spread_deg":    numProp(6),
			"mirror_right_for_left": boolProp(true),
			"align_at_handoff":      boolProp(true),
			"arap_relax":            boolProp(true),
			"yaw_param_name":        strProp("Turnaround::Yaw"),
			"project":               strProp(),
			"revision":              strProp(),
			"facing":                enumProp("right", "right", "left"),
			"role_overrides":        mapProp(strProp()),
			"out_rig":               strProp(),
			"out_inp":               strProp(),
			"out_png":               strProp(),
			"out_json":              strProp(),
			"write_inp":             boolProp(false),
			"commit":                boolProp(false),
		}),
		Handler: s.handleTurnaroundConsolidated,
	})
	s.Register(Tool{
		Name:        "workbench_compile_shading",
		Description: "Compile 2.5D shading: mode='normal_map', 'cast_shadow', or 'fold_shading'.",
		InputSchema: objSchema(map[string]any{
			"mode":                 enumProp("normal_map", "normal_map", "cast_shadow", "fold_shading"),
			"project":              strProp(),
			"revision":             strProp(),
			"rig":                  strProp(),
			"profile":              enumProp("pillow", "dome", "pillow", "bevel", "cylinder", "flat", "face_sdf"),
			"face_mode":            enumProp("flat", "flat", "sdf_shadow", "rim_only", "dome"),
			"light_mode":           enumProp("anime", "anime", "rim_only", "physical"),
			"radius":               numProp(0),
			"strength":             numProp(0),
			"double_shadow_guard":  numProp(),
			"silhouette_weight":    numProp(),
			"local_relief":         numProp(),
			"rim_strength":         numProp(),
			"invert_y":             boolProp(false),
			"relight":              boolProp(false),
			"cel_steps":            intProp(0),
			"variant":              mapProp(strProp()),
			"include_hidden":       boolProp(false),
			"auto":                 boolProp(true),
			"rules":                arrProp("object"),
			"blur_radius_px":       intProp(),
			"opacity":              numProp(),
			"light_x":              numProp(0),
			"light_y":              numProp(0),
			"preview":              boolProp(true),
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
		}, "mode", "project"),
		Handler: s.handleCompileShading,
	})
	s.Register(Tool{
		Name:        "workbench_apply_physics_preset",
		Description: "List built-in semantic material physics presets or apply a multi-stage S-curve pendulum cascade with bilateral L/R frequency detuning.",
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
		Name:        "workbench_apply_motion_fx",
		Description: "Apply second-order spring-damper dynamics filtering (anticipation, overshoot, settle) and hierarchical follow-through overlap.",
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
		Name:        "workbench_choreograph_prosody",
		Description: "Analyze a WAV speech/music track via pure-Go DSP and choreograph a multi-channel Inochi2D facial/head performance animation.",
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
		Description: "List built-in motion presets or retarget a semantic preset / custom MotionClipIR onto a target skeleton.",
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
		Name:        "workbench_compile_rig_part",
		Description: "Compile commercial rigging parts: part_type='hand', 'vbridger_mouth', 'jelly_eye', 'joint_capsule', 'vector_split', 'grip_kit', 'prop_ik', 'leg_ik', 'fullbody_ik', or 'sleeve_map'.",
		InputSchema: objSchema(map[string]any{
			"part_type":            enumProp("hand", "hand", "vbridger_mouth", "jelly_eye", "joint_capsule", "vector_split", "grip_kit", "prop_ik", "leg_ik", "fullbody_ik", "sleeve_map"),
			"vector_mode":          enumProp("auto", "auto", "vector", "raster"),
			"split_mode":           enumProp("capsule", "capsule", "strips", "cutline", "polygons", "components", "underpaint"),
			"clip_mode":            enumProp("auto", "auto", "mask", "clip", "boolean"),
			"layer_id":             strProp(),
			"occluder_part_id":     strProp(),
			"count":                intProp(0),
			"direction":            enumProp("auto", "auto", "vertical", "horizontal"),
			"overlap_px":           numProp(0),
			"feather_px":           numProp(-1),
			"gap_px":               numProp(2.0),
			"cutline":              arrProp("array"),
			"polygons":             arrProp("object"),
			"names":                arrProp("string"),
			"auto_plan":            boolProp(false),
			"batch":                arrProp("object"),
			"dry_run":              boolProp(false),
			"filter_groups":        arrProp("string"),
			"filter_layers":        arrProp("string"),
			"sleeve_node":          strProp(),
			"cuff_reverse_node":    strProp(),
			"fold_node":            strProp(),
			"hide_fold":            boolProp(false),
			"arm_root_node":        strProp(),
			"elbow_node":           strProp(),
			"wrist_node":           strProp(),
			"slide_back_px":        numProp(82.0),
			"ruffle_scale":         numProp(0.65),
			"inward_compress":      numProp(0.40),
			"gravity_sag_px":       numProp(18.0),
			"skeleton_json":        strProp(),
			"request":              mapProp(nil),
			"out_json":             strProp(),
			"inp":                  strProp(),
			"out_inp":              strProp(),
			"mode":                 strProp(),
			"param":                strProp(),
			"param_name":           strProp(),
			"prop":                 strProp(),
			"prop_node":            strProp(),
			"preset":               strProp(),
			"amp":                  numProp(1.0),
			"amplitude":            numProp(1.0),
			"fps":                  numProp(30.0),
			"keyframes":            arrProp("object"),
			"grip_anchor_l":        arrProp("number"),
			"grip_anchor_r":        arrProp("number"),
			"fix_opacity":          boolProp(true),
			"lift_zsort":           boolProp(true),
			"fix_squash":           boolProp(true),
			"grasp":                strProp(),
			"palm_facing":          strProp(),
			"prop_facing":          strProp(),
			"topology":             boolProp(false),
			"prop_rig_blueprint":   boolProp(false),
			"inject_prop_rig":      boolProp(false),
			"list_grasps":          boolProp(false),
			"slice_painted":        strProp(),
			"slice_mode":           enumProp("gamepad_back", "gamepad_back", "mic_front", "sword_thumb_front"),
			"slice_out_dir":        strProp(),
			"slice_board":          strProp(),
			"slice_prefix":         strProp(),
			"anchor_part":          strProp(),
			"canvas_rect":          strProp(),
			"alternate":            boolProp(true),
			"keep_source_visible":  boolProp(false),
			"group":                strProp(),
			"drop":                 numProp(),
			"max_drop_px":          numProp(),
			"jump_height":          numProp(),
			"jump_height_px":       numProp(),
			"max_bow":              numProp(),
			"max_bow_rad":          numProp(),
			"crouch_param":         strProp(),
			"jump_param":           strProp(),
			"jump_style":           strProp(),
			"jump_fps":             intProp(0),
			"jump_duration":        numProp(0),
			"out_timeline":         strProp(),
			"shadow_node":          strProp(),
			"ground_shadow_node":   strProp(),
			"project":              strProp(),
			"revision":             strProp(),
			"rig":                  strProp(),
			"side":                 enumProp("both", "left", "right", "both"),
			"include_flip":         boolProp(true),
			"socket_z_sort":        numProp(-72.5),
			"max_curl_deg":         numProp(78.0),
			"grid_cols":            intProp(3),
			"grid_rows":            intProp(3),
			"max_open_px":          numProp(28.0),
			"enable_vbridger_axes": boolProp(true),
			"wave_phase_lag":       numProp(0.18),
			"jelly_frequency":      numProp(3.2),
			"jelly_damping":        numProp(0.32),
			"highlight_detune":     numProp(0.15),
			"pendulum_parent":      strProp(),
			"input_png":            strProp(),
			"part_id":              strProp(),
			"kind":                 enumProp("elbow", "elbow", "knee", "wrist", "shoulder", "finger"),
			"center_x":             numProp(0),
			"center_y":             numProp(0),
			"radius_px":            numProp(0),
			"overlap_ratio":        numProp(0.58),
			"bleed_margin_px":      intProp(4),
			"generate_crease":      boolProp(true),
			"out_dir":              strProp(),
			"out_rig":              strProp(),
			"commit":               boolProp(true),
		}, "part_type"),
		Handler: s.handleCompileRigPart,
	})
	s.Register(Tool{
		Name:        "workbench_pack_outfits",
		Description: "Deduplicate outfits, merge multiple named .inp files (merge_inps + out_inp), or compact PNG atlases with MaxRects (inp + compact_atlas + out_inp).",
		InputSchema: objSchema(map[string]any{
			"inp":                 strProp(),
			"outfits":             arrProp("object"),
			"merge_inps":          arrProp("object"),
			"out_inp":             strProp(),
			"compact_atlas":       boolProp(false),
			"atlas_size":          intProp(2048),
			"atlas_pad":           intProp(2),
			"switch_param_name":   strProp("Outfit::Select"),
			"deduplicate_by_hash": boolProp(true),
			"out_json":            strProp(),
		}),
		Handler: s.handlePackOutfitsConsolidated,
	})

	// =========================================================================
	// 5. Unified Audit & Motion QA (3 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_audit_rig",
		Description: "Unified rig audit runner accepting checks: sdk, structural, verify, capture, transition, collision, tier, split_parity, combo_stress, contact, rom, prop_penetration, hand_scale.",
		InputSchema: objSchema(map[string]any{
			"checks":             arrProp("string"),
			"artifact":           strProp(),
			"inp":                strProp(),
			"contact_strip":      strProp(),
			"prop_node":          strProp(),
			"prop_facing":        strProp(),
			"palm_facing":        strProp(),
			"penetration_map":    strProp(),
			"project":            strProp(),
			"source_project":     strProp(),
			"revision":           strProp(),
			"rig":                strProp(),
			"timeline":           strProp(),
			"receipt":            strProp(),
			"parity_before":      strProp(),
			"after":              strProp(),
			"sdk":                boolProp(false),
			"frames_dir":         strProp(),
			"width":              intProp(1024),
			"height":             intProp(1536),
			"zoom":               numProp(1.0),
			"crop":               tupleIntProp(4),
			"clamp":              boolProp(false),
			"particle_radius_px": numProp(4.0),
			"default_swing_deg":  numProp(45.0),
			"role_overrides":     mapProp(strProp()),
			"max_combos":         intProp(32),
			"min_area":           numProp(0.02),
			"max_disp":           numProp(180.0),
			"out_rig":            strProp(),
			"out_json":           strProp(),
			"out_md":             strProp(),
			"title":              strProp(),
			"commit":             boolProp(false),
		}),
		Handler: s.handleAuditRig,
	})
	s.Register(Tool{
		Name:        "workbench_test_motion",
		Description: "Run motion QA: mode='sweep' (multi-parameter pose sweep), 'wind_tunnel' (impulse physics sim), or 'review_frames' (transparent capture seam/attachment check).",
		InputSchema: objSchema(map[string]any{
			"mode":           enumProp("sweep", "sweep", "wind_tunnel", "review_frames"),
			"artifact":       strProp(),
			"parameters":     arrProp("string"),
			"regions":        mapProp(tupleIntProp(4)),
			"attachments":    mapProp(mapProp(nil)),
			"width":          intProp(720),
			"height":         intProp(780),
			"half":           boolProp(true),
			"combinations":   arrProp("object"),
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
			"neutral":        strProp(),
			"poses":          mapProp(strProp()),
			"margin_px":      intProp(16),
			"alpha_floor":    intProp(240),
		}, "mode"),
		Handler: s.handleTestMotion,
	})
	s.Register(Tool{
		Name:        "workbench_rig_doctor",
		Description: "Run unified multi-angle rig sweep and auto-repair (ARAP healing, collision clamping, turnaround ghosting repair, optional occlusion bleed).",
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

	// =========================================================================
	// 6. Optional Profiles (3 tools)
	// =========================================================================

	s.Register(Tool{
		Name:        "workbench_painting_replay",
		Description: "Painting replay suite: action='timeline', 'frame', 'export' (MP4), or 'soundtrack' (synth/mix/mux).",
		InputSchema: objSchema(withProps(map[string]any{
			"action":          enumProp("timeline", "timeline", "frame", "export", "soundtrack"),
			"project":         strProp(),
			"mode":            enumProp("composed", "composed", "revision", "history"),
			"raw_history":     boolProp(false),
			"timeline":        strProp(),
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
			"progress":        numProp(),
			"at":              strProp(),
			"resolution":      strProp("native"),
			"scale":           intProp(1),
			"matte":           strProp(),
			"fps":             intProp(30),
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
			"style":           enumProp("ambient", "ambient", "sketch", "foley"),
			"key":             strProp("D"),
			"minor":           boolProp(false),
			"seed":            intProp(7),
			"gain":            numProp(),
			"brush":           boolProp(true),
			"brush_gain":      numProp(),
			"tempo":           numProp(),
			"bgm":             strProp(),
			"overlay":         strProp(),
			"bgm_gain":        numProp(),
			"overlay_gain":    numProp(),
			"bgm_offset":      strProp(),
			"bgm_loop":        boolProp(false),
			"duck":            numProp(),
			"normalize":       boolProp(false),
			"target_lufs":     numProp(),
			"video":           strProp(),
			"audio":           strProp(),
			"fade_in":         strProp(),
			"fade_out":        strProp(),
		}, replaySharedProps()), "action"),
		Handler: s.handlePaintingReplay,
	})
	s.Register(Tool{
		Name:        "workbench_pixel_studio",
		Description: "Pixel art & animation suite: action='import', 'edit', 'replace_frame', 'animation', 'export', 'compare', 'review', or 'compile'.",
		InputSchema: objSchema(map[string]any{
			"action":           enumProp("import", "import", "edit", "replace_frame", "animation", "export", "compare", "review", "compile"),
			"source":           strProp(),
			"project":          strProp(),
			"revision":         strProp(),
			"rig":              strProp(),
			"kind":             enumProp("auto", "auto", "grid", "png", "ora", "frame", "reference"),
			"cell_size":        intProp(1),
			"source_cell_size": intProp(1),
			"frame":            intProp(),
			"x_edges":          arrProp("integer"),
			"y_edges":          arrProp("integer"),
			"colors":           intProp(56),
			"alpha_threshold":  intProp(150),
			"layer_id":         strProp(),
			"cells":            arrProp("object"),
			"new_layer_name":   strProp(),
			"source_animation": strProp(),
			"poses":            mapProp(mapProp(strProp())),
			"actions":          arrProp("object"),
			"name":             strProp(),
			"segments":         arrProp("object"),
			"format":           enumProp("aseprite", "aseprite", "spritesheet", "mp4", "grid"),
			"frame_timings":    arrProp("object"),
			"all_frames":       boolProp(false),
			"frame_range":      tupleIntProp(2),
			"reference_frame":  intProp(),
			"current_frame":    intProp(),
			"rule":             mapProp(nil),
			"width":            intProp(),
			"height":           intProp(),
			"max_colors":       intProp(16),
			"clean_outline":    boolProp(true),
			"remove_orphans":   boolProp(true),
			"auto_outline":     boolProp(false),
			"dither":           numProp(0),
			"aseprite":         boolProp(true),
			"frames":           intProp(1),
			"action_name":      strProp("idle"),
			"duration_ms":      intProp(100),
			"res_preset":       enumProp("", "", "auto", "32", "64", "128"),
			"temporal_stable":  boolProp(false),
			"merge_dups":       boolProp(false),
			"foot_layer":       strProp(),
			"apply_patches":    strProp(),
		}, "action"),
		Handler: s.handlePixelStudio,
	})
	s.Register(Tool{
		Name:        "workbench_pet_package",
		Description: "Desktop pet & VFX suite: action='import_pet', 'edit_pet_rig', 'prepare_live_cloth', or 'stroke_vfx'.",
		InputSchema: objSchema(map[string]any{
			"action":        enumProp("import_pet", "import_pet", "edit_pet_rig", "prepare_live_cloth", "stroke_vfx"),
			"artifact":      strProp(),
			"roles":         mapProp(strProp()),
			"project":       strProp(),
			"revision":      strProp(),
			"part_id":       strProp(),
			"source_part":   strProp(),
			"target_part":   strProp(),
			"parts":         arrProp("string"),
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
			"source_bundle": strProp(),
			"rig":           strProp(),
			"pieces":        arrProp("object"),
			"mode":          enumProp("boil", "boil", "growth", "bake_boil"),
			"frame":         intProp(0),
			"amplitude":     numProp(1.2),
			"freq":          numProp(0.06),
			"hold":          intProp(2),
			"cycle":         intProp(3),
			"seed":          intProp(1),
			"progress":      numProp(0.5),
			"growth_mode":   enumProp("cascade", "sequential", "parallel", "cascade"),
			"overlap":       numProp(0.35),
			"ease":          enumProp("ease_out", "linear", "ease_out", "ease_in_out"),
			"layers":        arrProp("string"),
			"scale":         intProp(1),
			"commit":        boolProp(true),
		}, "action"),
		Handler: s.handlePetPackage,
	})

	// =========================================================================
	// Hidden Legacy Aliases (all 73 pre-v0.4.45 tool names remain callable!)
	// =========================================================================
	s.RegisterLegacy("workbench_capabilities", s.handleCapabilities)
	s.RegisterLegacy("workbench_init", s.handleInit)
	s.RegisterLegacy("workbench_init_reference_ink", s.handleInitReferenceInk)
	s.RegisterLegacy("workbench_fork_drawing", s.handleForkDrawing)
	s.RegisterLegacy("workbench_inspect", s.handleInspect)
	s.RegisterLegacy("workbench_pick", s.handlePick)
	s.RegisterLegacy("workbench_plan_edit", s.handlePlanEdit)
	s.RegisterLegacy("workbench_preview_edit", s.handlePreviewEdit)
	s.RegisterLegacy("workbench_commit", s.handleCommit)
	s.RegisterLegacy("workbench_restore_revision", s.handleRestoreRevision)
	s.RegisterLegacy("workbench_export_drawing", s.handleExportDrawing)

	s.RegisterLegacy("workbench_ref_audit", s.handleRefAudit)
	s.RegisterLegacy("workbench_variant", s.handleVariant)
	s.RegisterLegacy("workbench_align_reference", s.handleAlignReference)
	s.RegisterLegacy("workbench_review_likeness", s.handleReviewLikeness)
	s.RegisterLegacy("workbench_diagnose_reference", s.handleDiagnoseReference)
	s.RegisterLegacy("workbench_diagnose_region", s.handleDiagnoseRegion)

	s.RegisterLegacy("workbench_inspect_ora", s.handleInspectORA)
	s.RegisterLegacy("workbench_split_ora_layer", s.handleSplitORALayer)

	s.RegisterLegacy("workbench_import_pixel", s.handleImportPixel)
	s.RegisterLegacy("workbench_edit_pixel", s.handleEditPixel)
	s.RegisterLegacy("workbench_replace_pixel_frame", s.handleReplacePixelFrame)
	s.RegisterLegacy("workbench_pixel_animation", s.handlePixelAnimation)
	s.RegisterLegacy("workbench_export_pixel", s.handleExportPixel)
	s.RegisterLegacy("workbench_compare_pixel_frames", s.handleComparePixelFrames)
	s.RegisterLegacy("workbench_pixel_review", s.handlePixelReview)

	s.RegisterLegacy("workbench_replay_timeline", s.handleReplayTimeline)
	s.RegisterLegacy("workbench_replay_frame", s.handleReplayFrame)
	s.RegisterLegacy("workbench_replay_export", s.handleReplayExport)
	s.RegisterLegacy("workbench_soundtrack", s.handleSoundtrack)

	s.RegisterLegacy("workbench_inspect_inochi", s.handleInspectInochi)
	s.RegisterLegacy("workbench_render_inochi", s.handleRenderInochi)
	s.RegisterLegacy("workbench_export_inochi", s.handleExportInochi)
	s.RegisterLegacy("workbench_measure_layers", s.handleMeasureLayers)
	s.RegisterLegacy("workbench_auto_rig_inochi", s.handleAutoRigInochi)
	s.RegisterLegacy("workbench_import_pet", s.handleImportPet)
	s.RegisterLegacy("workbench_edit_inochi", s.handleEditInochi)
	s.RegisterLegacy("workbench_sync_inochi_texture", s.handleSyncInochiTexture)
	s.RegisterLegacy("workbench_sync_inp_to_project", s.handleSyncINPToProject)
	s.RegisterLegacy("workbench_edit_pet_rig", s.handleEditPetRig)
	s.RegisterLegacy("workbench_prepare_live_cloth", s.handlePrepareLiveCloth)
	s.RegisterLegacy("workbench_audit_inochi_rig", s.handleAuditInochiRig)
	s.RegisterLegacy("workbench_transition_audit", s.handleTransitionAudit)
	s.RegisterLegacy("workbench_check_inochi_capture", s.handleCheckInochiCapture)
	s.RegisterLegacy("workbench_verify_inochi", s.handleVerifyInochi)
	s.RegisterLegacy("workbench_review_motion", s.handleReviewMotion)
	s.RegisterLegacy("workbench_sweep_inochi", s.handleSweepInochi)

	s.RegisterLegacy("workbench_generate_normal_map", s.handleGenerateNormalMap)
	s.RegisterLegacy("workbench_transfer_rig", s.handleTransferRig)
	s.RegisterLegacy("workbench_compile_pixel", s.handleCompilePixel)
	s.RegisterLegacy("workbench_optimize_mesh", s.handleOptimizeMesh)
	s.RegisterLegacy("workbench_stroke_vfx", s.handleStrokeVFX)

	s.RegisterLegacy("workbench_apply_motion_fx", s.handleApplyMotionFX)
	s.RegisterLegacy("workbench_synthesize_head_turn", s.handleSynthesizeHeadTurn)
	s.RegisterLegacy("workbench_compile_cast_shadows", s.handleCompileCastShadows)
	s.RegisterLegacy("workbench_choreograph_prosody", s.handleChoreographProsody)
	s.RegisterLegacy("workbench_retarget_motion", s.handleRetargetMotion)
	s.RegisterLegacy("workbench_audit_collisions", s.handleAuditCollisions)

	s.RegisterLegacy("workbench_compile_turnaround", s.handleCompileTurnaround)
	s.RegisterLegacy("workbench_generate_side_guide", s.handleGenerateSideGuide)
	s.RegisterLegacy("workbench_build_correspondent_mesh", s.handleBuildCorrespondentMesh)
	s.RegisterLegacy("workbench_adaptive_remesh", s.handleAdaptiveRemesh)
	s.RegisterLegacy("workbench_rig_doctor", s.handleRigDoctor)
	s.RegisterLegacy("workbench_render_dzi6_postfx", s.handleRenderDZI6PostFX)

	s.RegisterLegacy("workbench_generate_ribbon_mesh", s.handleGenerateRibbonMesh)
	s.RegisterLegacy("workbench_apply_physics_preset", s.handleApplyPhysicsPreset)
	s.RegisterLegacy("workbench_run_wind_tunnel", s.handleRunWindTunnel)
	s.RegisterLegacy("workbench_compile_fold_shading", s.handleCompileFoldShading)

	s.RegisterLegacy("workbench_build_hand_rig", s.handleBuildHandRig)
	s.RegisterLegacy("workbench_compile_vbridger_mouth", s.handleCompileVBridgerMouth)
	s.RegisterLegacy("workbench_compile_jelly_eye", s.handleCompileJellyEye)
	s.RegisterLegacy("workbench_split_joint_capsule", s.handleSplitJointCapsule)
	s.RegisterLegacy("workbench_pack_outfits", s.handlePackOutfits)
	s.RegisterLegacy("workbench_audit_commercial_tier", s.handleAuditCommercialTier)
	s.RegisterLegacy("workbench_build_grip_kit", s.handleBuildGripKit)
	s.RegisterLegacy("workbench_solve_prop_ik", s.handleSolvePropIK)
	s.RegisterLegacy("workbench_solve_leg_ik", s.handleSolveLegIK)
	s.RegisterLegacy("workbench_solve_sleeve_map", s.handleSolveSleeveMAP)
	s.RegisterLegacy("workbench_vector_split", s.handleVectorSplit)

	return s
}
