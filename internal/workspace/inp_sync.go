package workspace

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pilot"
)

// SyncFromINPOptions configures SyncFromINP (reverse .inp -> drawing project sync).
type SyncFromINPOptions struct {
	INPPath           string
	Scale             int     // 0 = auto-detect
	StageZoom         float64 // 0 = auto-detect from "Session Stage"
	Mode              string  // "merge" (default) | "overwrite" | "replace_all"
	OnlyParts         []string
	ExcludeParts      []string
	HideReplaced      []string
	AutoHideParents   bool
	GroupID           string
	CreateGroup       bool
	AnchorGroup       string // optional group ID preferred for z-order anchor matching
	IDPrefix          string
	RigPreset         string
	UpdateMotionParts *bool // nil = auto (true if project already has MotionParts)
	IncludeEmpty      bool
	DryRun            bool
	RequestID         string
}

// SyncFromINPReport summarizes the result of SyncFromINP.
type SyncFromINPReport struct {
	Status                string   `json:"status"`
	Project               string   `json:"project"`
	INPPath               string   `json:"inp_path"`
	INPSha256             string   `json:"inp_sha256"`
	RevisionID            string   `json:"revision_id,omitempty"`
	Mode                  string   `json:"mode"`
	DetectedScale         int      `json:"detected_scale"`
	DetectedStageZoom     float64  `json:"detected_stage_zoom"`
	TotalINPParts         int      `json:"total_inp_parts"`
	SkippedEmptyParts     int      `json:"skipped_empty_parts"`
	AddedLayers           []string `json:"added_layers,omitempty"`
	UpdatedLayers         []string `json:"updated_layers,omitempty"`
	PreservedVectorLayers []string `json:"preserved_vector_layers,omitempty"`
	HiddenLayers          []string `json:"hidden_layers,omitempty"`
	MotionPartsAdded      []string `json:"motion_parts_added,omitempty"`
	RigPresetUpdated      string   `json:"rig_preset_updated,omitempty"`
	Warnings              []string `json:"warnings,omitempty"`
	DryRun                bool     `json:"dry_run,omitempty"`
	Receipt               *Receipt `json:"receipt,omitempty"`
}

func mapINPBlendMode(raw string) (string, string) {
	switch strings.TrimSpace(raw) {
	case "", "Normal":
		return "", ""
	case "Multiply":
		return "multiply", ""
	case "Screen":
		return "screen", ""
	case "AddGlow", "LinearDodge", "Add":
		return "add", ""
	case "Overlay":
		return "overlay", ""
	case "Darken":
		return "darken", ""
	case "Lighten":
		return "lighten", ""
	case "ColorDodge":
		return "color-dodge", ""
	case "ColorBurn":
		return "color-burn", ""
	case "SoftLight":
		return "soft-light", ""
	case "HardLight":
		return "hard-light", ""
	default:
		return "", fmt.Sprintf("unsupported INP blend_mode %q mapped to normal", raw)
	}
}

var splitParentSuffixes = []string{
	"_proximal", "_distal", "_crease",
	"_pleat_L2", "_pleat_L1", "_pleat_CL", "_pleat_CR", "_pleat_R1", "_pleat_R2",
	"_upper", "_lower", "_front", "_back",
	"_L", "_R",
	"-proximal", "-distal", "-crease",
	"-upper", "-lower", "-front", "-back",
}

func inferSplitParentStem(id string) string {
	for _, suf := range splitParentSuffixes {
		if strings.HasSuffix(id, suf) && len(id) > len(suf) {
			return strings.TrimSuffix(id, suf)
		}
	}
	return ""
}

func appendUniqueStrings(dst []string, items ...string) []string {
	seen := make(map[string]bool, len(dst))
	for _, s := range dst {
		seen[s] = true
	}
	for _, it := range items {
		if it != "" && !seen[it] {
			dst = append(dst, it)
			seen[it] = true
		}
	}
	return dst
}

func findMPByName(parts []pilot.MotionPart, name string) (int, bool) {
	for i := range parts {
		if parts[i].Name == name {
			return i, true
		}
	}
	return -1, false
}

// SyncFromINP extracts rest-pose Parts from an .inp file (unpremultiplied straight
// RGBA) and syncs new/split/updated layers back into a Dezirobroso drawing project.
func SyncFromINP(ctx context.Context, projectDir string, opts SyncFromINPOptions) (*SyncFromINPReport, error) {
	if strings.TrimSpace(opts.INPPath) == "" {
		return nil, errors.New("E_SCHEMA: SyncFromINP requires INPPath")
	}
	mode := strings.ToLower(strings.TrimSpace(opts.Mode))
	if mode == "" {
		mode = "merge"
	}
	switch mode {
	case "merge", "overwrite", "replace_all":
	default:
		return nil, fmt.Errorf("E_SCHEMA: invalid sync mode %q (expected merge|overwrite|replace_all)", opts.Mode)
	}

	model, err := inochi.Open(opts.INPPath)
	if err != nil {
		return nil, err
	}
	scene, err := model.ExtractParts(inochi.ExtractOptions{
		StageZoom:    opts.StageZoom,
		IncludeEmpty: opts.IncludeEmpty,
	})
	if err != nil {
		return nil, err
	}

	store := Store{Dir: projectDir}
	report := &SyncFromINPReport{
		Status:            "ok",
		Project:           projectDir,
		INPPath:           opts.INPPath,
		INPSha256:         model.Hash,
		Mode:              mode,
		DetectedStageZoom: scene.StageZoom,
		TotalINPParts:     scene.TotalParts,
		SkippedEmptyParts: scene.SkippedEmpty,
		DryRun:            opts.DryRun,
	}

	onlySet := make(map[string]bool, len(opts.OnlyParts))
	for _, p := range opts.OnlyParts {
		if s := strings.TrimSpace(p); s != "" {
			onlySet[s] = true
		}
	}
	excludeSet := make(map[string]bool, len(opts.ExcludeParts))
	for _, p := range opts.ExcludeParts {
		if s := strings.TrimSpace(p); s != "" {
			excludeSet[s] = true
		}
	}

	applyFn := func(rev *pilot.Revision) ([]string, []HistoryAction, error) {
		scale := opts.Scale
		if scale <= 0 {
			scale = inochi.AutoDetectRasterScale(scene, rev.Width, rev.Height)
		}
		report.DetectedScale = scale

		if strings.TrimSpace(opts.GroupID) != "" {
			if _, err := ensureLayerGroup(rev, strings.TrimSpace(opts.GroupID), opts.CreateGroup); err != nil {
				return nil, nil, err
			}
		}

		// Index existing layers by ID, unique Name, and optional AnchorGroup.
		byID := make(map[string]int, len(rev.Layers))
		nameCount := make(map[string]int, len(rev.Layers))
		byName := make(map[string]int, len(rev.Layers))
		byAnchorGroupName := make(map[string]int)
		byTargetGroupName := make(map[string]int)
		usedLayerIDs := make(map[string]bool, len(rev.Layers))
		usedMarkIDs := make(map[string]bool, len(rev.Frozen))
		targetGroup := strings.TrimSpace(opts.GroupID)
		anchorGroup := strings.TrimSpace(opts.AnchorGroup)
		for i, l := range rev.Layers {
			byID[l.ID] = i
			usedLayerIDs[l.ID] = true
			nameCount[l.Name]++
			byName[l.Name] = i
			if anchorGroup != "" && l.Group == anchorGroup {
				byAnchorGroupName[l.Name] = i
			}
			if targetGroup != "" && l.Group == targetGroup {
				byTargetGroupName[l.Name] = i
			}
			for _, m := range l.Marks {
				usedMarkIDs[m.ID] = true
			}
		}

		// matchTarget finds an existing layer owned by this sync namespace.
		// When IDPrefix is set, only layers matching that prefixed ID or
		// target GroupID+Name count as already synced (leaving original vector
		// layers untouched in their own group).
		matchTarget := func(partName string) (int, bool) {
			san := sanitizeID(partName, partName)
			if opts.IDPrefix != "" {
				if idx, ok := byID[opts.IDPrefix+san]; ok {
					return idx, true
				}
				if targetGroup != "" {
					if idx, ok := byTargetGroupName[partName]; ok {
						return idx, true
					}
				}
				return -1, false
			}
			if idx, ok := byID[partName]; ok {
				return idx, true
			}
			if idx, ok := byID[san]; ok {
				return idx, true
			}
			if nameCount[partName] == 1 {
				return byName[partName], true
			}
			return -1, false
		}

		// matchAnchor finds the best existing layer for z-order interleaving,
		// preferring AnchorGroup when supplied. When IDPrefix is set without an
		// explicit AnchorGroup, stay inside the prefixed/target namespace so
		// unrelated unprefixed layers (whose order may differ from .inp) cannot
		// pull synced layers out of their true RestZSort order.
		matchAnchor := func(partName string) (int, bool) {
			san := sanitizeID(partName, partName)
			if anchorGroup != "" {
				if idx, ok := byAnchorGroupName[partName]; ok {
					return idx, true
				}
				return -1, false
			}
			if opts.IDPrefix != "" {
				if idx, ok := byID[opts.IDPrefix+san]; ok {
					return idx, true
				}
				if targetGroup != "" {
					if idx, ok := byTargetGroupName[partName]; ok {
						return idx, true
					}
				}
				return -1, false
			}
			if idx, ok := byID[partName]; ok {
				return idx, true
			}
			if idx, ok := byID[san]; ok {
				return idx, true
			}
			if nameCount[partName] == 1 {
				return byName[partName], true
			}
			return -1, false
		}

		// Build full-scene anchor ID map BEFORE applying OnlyParts/ExcludeParts
		// filtering so filtered back layers keep their exact z-order relative to
		// existing layers.
		sceneAnchorIDs := make([]string, len(scene.Parts))
		for i, part := range scene.Parts {
			if idx, ok := matchAnchor(part.Name); ok {
				sceneAnchorIDs[i] = rev.Layers[idx].ID
			}
		}

		var changed []string
		var actions []HistoryAction
		var newVisibleIDs []string
		var newlyHiddenIDs []string
		var syncedOrderIDs []string

		type pendingInsert struct {
			sceneIdx      int
			afterLayerID  string
			beforeLayerID string
			layer         pilot.Layer
			markID        string
		}
		var pending []pendingInsert

		updateMP := len(rev.MotionParts) > 0
		if opts.UpdateMotionParts != nil {
			updateMP = *opts.UpdateMotionParts
		}
		mpByID := make(map[string]int, len(rev.MotionParts))
		usedMP := make(map[string]bool, len(rev.MotionParts))
		for i, mp := range rev.MotionParts {
			mpByID[mp.ID] = i
			usedMP[mp.ID] = true
		}

		for pi, part := range scene.Parts {
			if len(onlySet) > 0 && !onlySet[part.Name] {
				continue
			}
			if excludeSet[part.Name] {
				continue
			}
			if part.IsEmpty || part.Image == nil {
				continue
			}

			blend, warn := mapINPBlendMode(part.BlendMode)
			if warn != "" {
				report.Warnings = append(report.Warnings, fmt.Sprintf("part %q: %s", part.Name, warn))
			}

			var opPtr *uint16
			isAlt := !part.Enabled || part.RestOpacity <= 0.001
			if !isAlt && part.RestOpacity < 0.9999 {
				v := uint16(math.Round(part.RestOpacity * 65535.0))
				opPtr = &v
			}

			fx := part.WorldRect[0]/float64(scale) + float64(rev.Width)/2.0
			fy := part.WorldRect[1]/float64(scale) + float64(rev.Height)/2.0
			fw := (part.WorldRect[2] - part.WorldRect[0]) / float64(scale)
			fh := (part.WorldRect[3] - part.WorldRect[1]) / float64(scale)
			floatRect := [4]float64{fx, fy, fw, fh}

			matchIdx, matched := matchTarget(part.Name)
			if matched && mode == "merge" {
				lid := rev.Layers[matchIdx].ID
				syncedOrderIDs = append(syncedOrderIDs, lid)
				report.PreservedVectorLayers = append(report.PreservedVectorLayers, lid)
				continue
			}

			if matched && (mode == "overwrite" || mode == "replace_all") {
				l := rev.Layers[matchIdx]
				markID := uniqueID(l.ID+"-inp-img", usedMarkIDs)
				mark, ok, err := encodeTightRasterMark(markID, part.Image, image.Rectangle{}, &floatRect, part.AngleDeg)
				if err != nil {
					return nil, nil, err
				}
				if !ok {
					continue
				}
				l.Marks = []pilot.Mark{mark}
				l.BlendMode = blend
				l.Opacity = opPtr
				l.Alternate = isAlt
				if targetGroup != "" {
					l.Group = targetGroup
				}
				rev.Layers[matchIdx] = l
				syncedOrderIDs = append(syncedOrderIDs, l.ID)
				report.UpdatedLayers = append(report.UpdatedLayers, l.ID)
				if !isAlt {
					newVisibleIDs = append(newVisibleIDs, l.ID)
				}
				changed = append(changed, l.ID, mark.ID)
				actions = append(actions, HistoryAction{Op: "sync_inp_update_layer", LayerID: l.ID, MarkIDs: []string{mark.ID}})
				if updateMP {
					if mi, ok := mpByID[l.ID]; ok {
						rev.MotionParts[mi].Marks = []string{mark.ID}
						rev.MotionParts[mi].ExportEnabled = !isAlt && !l.Hidden
					} else if mi, ok := findMPByName(rev.MotionParts, l.Name); ok {
						rev.MotionParts[mi].Marks = []string{mark.ID}
						rev.MotionParts[mi].ExportEnabled = !isAlt && !l.Hidden
					} else {
						mpID := ensureUniqueMotionUUID(l.ID, usedMP)
						rev.MotionParts = append(rev.MotionParts, pilot.MotionPart{
							ID:            mpID,
							Name:          l.Name,
							ExportEnabled: !isAlt && !l.Hidden,
							Marks:         []string{mark.ID},
						})
						mpByID[mpID] = len(rev.MotionParts) - 1
						report.MotionPartsAdded = append(report.MotionPartsAdded, mpID)
					}
				}
				continue
			}

			// New / split part not yet in drawing project.
			baseName := sanitizeID(part.Name, fmt.Sprintf("inp_part_%d", pi+1))
			if opts.IDPrefix != "" {
				baseName = sanitizeID(opts.IDPrefix+baseName, baseName)
			}
			layerID := uniqueID(baseName, usedLayerIDs)
			markID := uniqueID(layerID+"-img", usedMarkIDs)
			mark, ok, err := encodeTightRasterMark(markID, part.Image, image.Rectangle{}, &floatRect, part.AngleDeg)
			if err != nil {
				return nil, nil, err
			}
			if !ok {
				continue
			}
			newLayer := pilot.Layer{
				ID:        layerID,
				Name:      part.Name,
				BlendMode: blend,
				Opacity:   opPtr,
				Alternate: isAlt,
				Group:     targetGroup,
				Marks:     []pilot.Mark{mark},
			}
			// Find nearest preceding and succeeding matched anchor layers in FULL scene order.
			prevID := ""
			for j := pi - 1; j >= 0; j-- {
				if sceneAnchorIDs[j] != "" {
					prevID = sceneAnchorIDs[j]
					break
				}
			}
			nextID := ""
			if prevID == "" {
				for k := pi + 1; k < len(scene.Parts); k++ {
					if sceneAnchorIDs[k] != "" {
						nextID = sceneAnchorIDs[k]
						break
					}
				}
			}
			pending = append(pending, pendingInsert{
				sceneIdx:      pi,
				afterLayerID:  prevID,
				beforeLayerID: nextID,
				layer:         newLayer,
				markID:        mark.ID,
			})
			// Record newly queued layer as anchor for subsequent consecutive layers in the same gap.
			sceneAnchorIDs[pi] = layerID
			syncedOrderIDs = append(syncedOrderIDs, layerID)
			report.AddedLayers = append(report.AddedLayers, layerID)
			if !isAlt {
				newVisibleIDs = append(newVisibleIDs, layerID)
			}
			changed = append(changed, layerID, mark.ID)
			actions = append(actions, HistoryAction{Op: "sync_inp_add_layer", LayerID: layerID, MarkIDs: []string{mark.ID}})
		}

		// Insert pending new layers respecting exact back-to-front painter's order.
		for _, p := range pending {
			insertAt := len(rev.Layers)
			if p.afterLayerID != "" {
				for i := range rev.Layers {
					if rev.Layers[i].ID == p.afterLayerID {
						insertAt = i + 1
						break
					}
				}
			} else if p.beforeLayerID != "" {
				for i := range rev.Layers {
					if rev.Layers[i].ID == p.beforeLayerID {
						insertAt = i
						break
					}
				}
			}
			rev.Layers = slices.Insert(rev.Layers, insertAt, p.layer)
			if updateMP {
				mpID := ensureUniqueMotionUUID(p.layer.ID, usedMP)
				rev.MotionParts = append(rev.MotionParts, pilot.MotionPart{
					ID:            mpID,
					Name:          p.layer.Name,
					ExportEnabled: !p.layer.Alternate && !p.layer.Hidden,
					Marks:         []string{p.markID},
				})
				mpByID[mpID] = len(rev.MotionParts) - 1
				report.MotionPartsAdded = append(report.MotionPartsAdded, mpID)
			}
		}

		// In replace_all mode, ensure synced layers sit in exact scene.Parts order.
		if mode == "replace_all" && len(syncedOrderIDs) > 0 {
			syncedSet := make(map[string]bool, len(syncedOrderIDs))
			for _, id := range syncedOrderIDs {
				syncedSet[id] = true
			}
			byCurID := make(map[string]pilot.Layer, len(rev.Layers))
			for _, l := range rev.Layers {
				byCurID[l.ID] = l
			}
			reordered := make([]pilot.Layer, 0, len(rev.Layers))
			for _, l := range rev.Layers {
				if !syncedSet[l.ID] {
					reordered = append(reordered, l)
				}
			}
			for _, id := range syncedOrderIDs {
				if l, ok := byCurID[id]; ok {
					reordered = append(reordered, l)
				}
			}
			rev.Layers = reordered
		}

		// Optional hide_replaced, replace_all, and auto_hide_parents.
		hideSet := make(map[string]bool, len(opts.HideReplaced))
		for _, id := range opts.HideReplaced {
			if s := strings.TrimSpace(id); s != "" {
				hideSet[s] = true
			}
		}
		if opts.AutoHideParents {
			existingIDs := make(map[string]bool, len(rev.Layers))
			for _, l := range rev.Layers {
				existingIDs[l.ID] = true
			}
			for _, addedID := range report.AddedLayers {
				if stem := inferSplitParentStem(addedID); stem != "" && stem != addedID && existingIDs[stem] {
					hideSet[stem] = true
				}
			}
		}
		if mode == "replace_all" {
			syncedSet := make(map[string]bool, len(report.AddedLayers)+len(report.UpdatedLayers))
			for _, id := range report.AddedLayers {
				syncedSet[id] = true
			}
			for _, id := range report.UpdatedLayers {
				syncedSet[id] = true
			}
			for _, l := range rev.Layers {
				if !syncedSet[l.ID] {
					hideSet[l.ID] = true
				}
			}
		}
		for i := range rev.Layers {
			if hideSet[rev.Layers[i].ID] && !rev.Layers[i].Hidden {
				rev.Layers[i].Hidden = true
				report.HiddenLayers = append(report.HiddenLayers, rev.Layers[i].ID)
				newlyHiddenIDs = append(newlyHiddenIDs, rev.Layers[i].ID)
				changed = append(changed, rev.Layers[i].ID)
				actions = append(actions, HistoryAction{Op: "sync_inp_hide_layer", LayerID: rev.Layers[i].ID})
			}
		}

		// Update named RigPreset visibility rules if specified and present.
		if pName := strings.TrimSpace(opts.RigPreset); pName != "" {
			if rev.RigPresets != nil {
				if preset, ok := rev.RigPresets[pName]; ok {
					if g := strings.TrimSpace(opts.GroupID); g != "" {
						preset.ActiveGroups = appendUniqueStrings(preset.ActiveGroups, g)
					}
					if len(newVisibleIDs) > 0 {
						preset.VisibleLayers = appendUniqueStrings(preset.VisibleLayers, newVisibleIDs...)
					}
					if len(newlyHiddenIDs) > 0 {
						preset.HiddenLayers = appendUniqueStrings(preset.HiddenLayers, newlyHiddenIDs...)
					}
					rev.RigPresets[pName] = preset
					report.RigPresetUpdated = pName
					changed = append(changed, "rig_preset:"+pName)
				} else {
					report.Warnings = append(report.Warnings, fmt.Sprintf("rig_preset %q not found in project", pName))
				}
			} else {
				report.Warnings = append(report.Warnings, fmt.Sprintf("rig_preset %q not found (project has no rig_presets)", pName))
			}
		}

		return changed, actions, nil
	}

	if opts.DryRun {
		_, snaps, err := store.ReadSnapshots(ctx, "")
		if err != nil {
			return nil, err
		}
		tmp := cloneRevisionForDirectCommit(snaps[0].Revision)
		if _, _, err := applyFn(&tmp); err != nil {
			return nil, err
		}
		report.RevisionID = snaps[0].Revision.ID
		return report, nil
	}

	summary := fmt.Sprintf("sync from INP (%s, mode=%s)", opts.INPPath, mode)
	receipt, newRevID, err := store.commitDirect(ctx, opts.RequestID, summary, applyFn)
	if err != nil {
		return nil, err
	}
	report.RevisionID = newRevID
	report.Receipt = &receipt
	return report, nil
}
