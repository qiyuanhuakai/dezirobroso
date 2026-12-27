package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"dezirobroso/internal/pilot"
)

// VectorSplitCommitOptions configures transactional commit of one or more
// pure-vector auto-splits into a directory drawing project.
type VectorSplitCommitOptions struct {
	RequestID string
	Summary   string
	DryRun    bool
}

// VectorSplitItemSummary records the outcome of one layer split inside a commit.
type VectorSplitItemSummary struct {
	Target          string   `json:"target"`
	SourceLayerID   string   `json:"source_layer_id"`
	Mode            string   `json:"mode"`
	ClipMode        string   `json:"clip_mode"`
	Children        []string `json:"children"`
	AddedShapes     int      `json:"added_shapes"`
	HideSource      bool     `json:"hide_source"`
	ZeroGapVerified bool     `json:"zero_gap_verified,omitempty"`
	FilledPixels    int      `json:"filled_pixels,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

// VectorSplitCommitReport summarizes a committed or dry-run vector auto-split.
type VectorSplitCommitReport struct {
	Status             string                   `json:"status"`
	Project            string                   `json:"project"`
	RevisionID         string                   `json:"revision_id,omitempty"`
	DryRun             bool                     `json:"dry_run,omitempty"`
	AllVector          bool                     `json:"all_vector"`
	AddedLayers        []string                 `json:"added_layers,omitempty"`
	AddedShapes        []string                 `json:"added_shapes,omitempty"`
	HiddenSourceLayers []string                 `json:"hidden_source_layers,omitempty"`
	MotionPartsAdded   []string                 `json:"motion_parts_added,omitempty"`
	MotionPartsDisabled []string                `json:"motion_parts_disabled,omitempty"`
	Items              []VectorSplitItemSummary `json:"items,omitempty"`
	Warnings           []string                 `json:"warnings,omitempty"`
	Receipt            *Receipt                 `json:"receipt,omitempty"`
}

// CommitVectorSplit transactionally applies a single pure-vector split to projectDir.
func CommitVectorSplit(ctx context.Context, projectDir string, opts pilot.VectorSplitOptions, commitOpts VectorSplitCommitOptions) (*VectorSplitCommitReport, error) {
	return CommitVectorSplitBatch(ctx, projectDir, []pilot.VectorSplitOptions{opts}, commitOpts)
}

// CommitVectorSplitBatch transactionally applies multiple pure-vector splits to
// projectDir in a single atomic revision, keeping 100% editable vector marks
// and shapes (zero Mark.Image rasterization).
func CommitVectorSplitBatch(ctx context.Context, projectDir string, items []pilot.VectorSplitOptions, commitOpts VectorSplitCommitOptions) (*VectorSplitCommitReport, error) {
	if len(items) == 0 {
		return nil, errors.New("E_SCHEMA: vector split batch is empty")
	}
	store := Store{Dir: projectDir}
	report := &VectorSplitCommitReport{
		Status:    "ok",
		Project:   projectDir,
		DryRun:    commitOpts.DryRun,
		AllVector: true,
	}

	summary := strings.TrimSpace(commitOpts.Summary)
	if summary == "" {
		if len(items) == 1 {
			summary = fmt.Sprintf("vector-split %s (%s)", items[0].Target, items[0].Mode)
		} else {
			summary = fmt.Sprintf("vector-split batch (%d items)", len(items))
		}
	}

	applyFn := func(rev *pilot.Revision) ([]string, []HistoryAction, error) {
		var changed []string
		var actions []HistoryAction

		if rev.Shapes == nil {
			rev.Shapes = make(map[string]pilot.Shape)
		}
		usedLayers := make(map[string]bool, len(rev.Layers))
		usedMarks := make(map[string]bool, len(rev.Frozen))
		for _, l := range rev.Layers {
			usedLayers[l.ID] = true
			for _, m := range l.Marks {
				usedMarks[m.ID] = true
			}
		}
		usedShapes := make(map[string]bool, len(rev.Shapes))
		for id := range rev.Shapes {
			usedShapes[id] = true
		}

		// Freeze a working snapshot of the current revision so planning renders
		// against up-to-date vector shapes and layer states.
		planRev := *rev
		if err := planRev.FreezePreserving(rev.Frozen); err != nil {
			return nil, nil, fmt.Errorf("E_VALIDATION: freeze before vector split: %w", err)
		}

		for _, item := range items {
			res, err := pilot.PlanVectorSplit(ctx, planRev, item)
			if err != nil {
				return nil, nil, err
			}

			// Locate current source layer index in rev.Layers.
			srcIdx := -1
			for i := range rev.Layers {
				if rev.Layers[i].ID == res.SourceLayerID {
					srcIdx = i
					break
				}
			}
			if srcIdx < 0 {
				return nil, nil, fmt.Errorf("E_SCHEMA: source layer %q vanished during batch split", res.SourceLayerID)
			}

			// 1. Register unique new shape IDs and build remap table.
			shapeRemap := make(map[string]string, len(res.Shapes))
			var newShapeIDs []string
			shapeKeys := make([]string, 0, len(res.Shapes))
			for k := range res.Shapes {
				shapeKeys = append(shapeKeys, k)
			}
			slices.Sort(shapeKeys)
			for _, origID := range shapeKeys {
				newID := uniqueID(origID, usedShapes)
				shapeRemap[origID] = newID
				rev.Shapes[newID] = res.Shapes[origID]
				planRev.Shapes[newID] = res.Shapes[origID]
				newShapeIDs = append(newShapeIDs, newID)
				report.AddedShapes = append(report.AddedShapes, newID)
			}

			remapShape := func(id string) string {
				if id == "" {
					return ""
				}
				if mapped, ok := shapeRemap[id]; ok {
					return mapped
				}
				return id
			}

			// 2. Materialize unique child layers & marks.
			grpOverride := strings.TrimSpace(item.GroupID)
			if grpOverride != "" {
				if _, err := ensureLayerGroup(rev, grpOverride, true); err != nil {
					return nil, nil, err
				}
			}

			var newLayers []pilot.Layer
			var childIDs []string
			var childMarkIDs [][]string
			var childInternalClips [][]string
			var childPivots []*[2]float32

			for _, ch := range res.Children {
				cid := uniqueID(sanitizeID(ch.ID, "vsplit"), usedLayers)
				cname := strings.TrimSpace(ch.Name)
				if cname == "" {
					cname = cid
				}
				grp := ch.Group
				if grpOverride != "" {
					grp = grpOverride
				}
				marks := make([]pilot.Mark, 0, len(ch.Marks))
				mids := make([]string, 0, len(ch.Marks))
				var internalClips []string
				for mi, m := range ch.Marks {
					if m.Image != nil {
						report.AllVector = false
					}
					mc := m
					baseMID := m.ID
					if baseMID == "" {
						baseMID = fmt.Sprintf("%s-m%d", cid, mi+1)
					}
					mc.ID = uniqueID(baseMID, usedMarks)
					mc.Source = remapShape(mc.Source)
					mc.Clip = remapShape(mc.Clip)
					if len(mc.Clips) > 0 {
						clips := make([]string, len(mc.Clips))
						for ci, c := range mc.Clips {
							clips[ci] = remapShape(c)
						}
						mc.Clips = clips
					}
					if mc.Mask != nil {
						mk := mc.Mask.Clone()
						if mk.Kind == pilot.MaskShape && mk.Shape != "" {
							mk.Shape = remapShape(mk.Shape)
						}
						mc.Mask = mk
					}
					if mc.Clip != "" && !slices.Contains(internalClips, mc.Clip) {
						internalClips = append(internalClips, mc.Clip)
					}
					marks = append(marks, mc)
					mids = append(mids, mc.ID)
				}

				var mask *pilot.AlphaMask
				if ch.Mask != nil {
					mask = ch.Mask.Clone()
					if mask.Kind == pilot.MaskShape && mask.Shape != "" {
						mask.Shape = remapShape(mask.Shape)
					}
				}
				var opPtr *uint16
				if ch.Opacity != nil {
					v := *ch.Opacity
					opPtr = &v
				}
				nl := pilot.Layer{
					ID:           cid,
					Name:         cname,
					Hidden:       ch.Hidden,
					Alternate:    ch.Alternate,
					VariantGroup: ch.VariantGroup,
					VariantName:  ch.VariantName,
					BlendMode:    ch.BlendMode,
					Opacity:      opPtr,
					Group:        grp,
					Mask:         mask,
					Marks:        marks,
				}
				newLayers = append(newLayers, nl)
				childIDs = append(childIDs, cid)
				childMarkIDs = append(childMarkIDs, mids)
				childInternalClips = append(childInternalClips, internalClips)
				childPivots = append(childPivots, ch.PivotXY)

				report.AddedLayers = append(report.AddedLayers, cid)
				changed = append(changed, cid)
				actions = append(actions, HistoryAction{Op: "add_vector_split_layer", LayerID: cid, MarkIDs: mids})
			}

			// 3. Insert children adjacent to source layer.
			insertAt := srcIdx + 1
			if res.InsertBeforeSource {
				insertAt = srcIdx
			}
			rev.Layers = slices.Insert(rev.Layers, insertAt, newLayers...)

			// 4. Hide replaced source layer non-destructively.
			actualSrcIdx := srcIdx
			if res.InsertBeforeSource {
				actualSrcIdx = srcIdx + len(newLayers)
			}
			hidden := false
			if res.HideSource && !item.KeepSourceVisible {
				if !rev.Layers[actualSrcIdx].Hidden {
					rev.Layers[actualSrcIdx].Hidden = true
					report.HiddenSourceLayers = append(report.HiddenSourceLayers, res.SourceLayerID)
					changed = append(changed, res.SourceLayerID)
					actions = append(actions, HistoryAction{Op: "hide_replaced_layer", LayerID: res.SourceLayerID})
					hidden = true
				}
			}

			// 5. Update RigPresets that explicitly enumerate VisibleLayers.
			if len(rev.RigPresets) > 0 {
				for pid, preset := range rev.RigPresets {
					if slices.Contains(preset.VisibleLayers, res.SourceLayerID) {
						updated := preset
						updated.VisibleLayers = slices.Clone(preset.VisibleLayers)
						updated.HiddenLayers = slices.Clone(preset.HiddenLayers)
						for _, cid := range childIDs {
							if !slices.Contains(updated.VisibleLayers, cid) {
								updated.VisibleLayers = append(updated.VisibleLayers, cid)
							}
						}
						if hidden {
							updated.VisibleLayers = slices.DeleteFunc(updated.VisibleLayers, func(id string) bool { return id == res.SourceLayerID })
							if !slices.Contains(updated.HiddenLayers, res.SourceLayerID) {
								updated.HiddenLayers = append(updated.HiddenLayers, res.SourceLayerID)
							}
						}
						rev.RigPresets[pid] = updated
					}
				}
			}

			// 6. Update MotionParts only if the project already defines MotionParts.
			if len(rev.MotionParts) > 0 {
				srcPartIdx := -1
				if res.SourcePartID != "" {
					for i := range rev.MotionParts {
						if rev.MotionParts[i].ID == res.SourcePartID {
							srcPartIdx = i
							if hidden && rev.MotionParts[i].ExportEnabled {
								rev.MotionParts[i].ExportEnabled = false
								report.MotionPartsDisabled = append(report.MotionPartsDisabled, rev.MotionParts[i].ID)
							}
							break
						}
					}
				}
				usedMP := make(map[string]bool, len(rev.MotionParts))
				for _, mp := range rev.MotionParts {
					usedMP[mp.ID] = true
				}
				var newMPs []pilot.MotionPart
				for i, cid := range childIDs {
					mpID := ensureUniqueMotionUUID(cid, usedMP)
					newMPs = append(newMPs, pilot.MotionPart{
						ID:            mpID,
						Name:          cid,
						ExportEnabled: true,
						Marks:         childMarkIDs[i],
						InternalClips: childInternalClips[i],
					})
					report.MotionPartsAdded = append(report.MotionPartsAdded, mpID)
					if rev.Rig != nil && childPivots[i] != nil {
						if rev.Rig.Pivots == nil {
							rev.Rig.Pivots = make(map[string][]float32)
						}
						rev.Rig.Pivots[mpID] = []float32{childPivots[i][0], childPivots[i][1]}
					}
				}
				if len(newMPs) > 0 {
					if srcPartIdx >= 0 {
						at := srcPartIdx + 1
						if res.InsertBeforeSource {
							at = srcPartIdx
						}
						rev.MotionParts = slices.Insert(rev.MotionParts, at, newMPs...)
					} else {
						rev.MotionParts = append(rev.MotionParts, newMPs...)
					}
				}
			}

			report.Items = append(report.Items, VectorSplitItemSummary{
				Target:          item.Target,
				SourceLayerID:   res.SourceLayerID,
				Mode:            string(res.Mode),
				ClipMode:        string(res.ClipMode),
				Children:        childIDs,
				AddedShapes:     len(newShapeIDs),
				HideSource:      hidden,
				ZeroGapVerified: res.ZeroGapVerified,
				FilledPixels:    res.FilledPixels,
				Warnings:        res.Warnings,
			})
			report.Warnings = append(report.Warnings, res.Warnings...)
		}

		if len(report.AddedLayers) == 0 {
			return nil, nil, errors.New("E_SCHEMA: vector split batch produced no new layers")
		}
		return changed, actions, nil
	}

	if commitOpts.DryRun {
		_, snaps, err := store.ReadSnapshots(ctx, "")
		if err != nil {
			return nil, err
		}
		tmp := cloneRevisionForDirectCommit(snaps[0].Revision)
		if _, _, err := applyFn(&tmp); err != nil {
			return nil, err
		}
		if err := tmp.FreezePreserving(snaps[0].Revision.Frozen); err != nil {
			return nil, fmt.Errorf("E_VALIDATION: dry-run freeze: %w", err)
		}
		if err := tmp.Validate(); err != nil {
			return nil, fmt.Errorf("E_VALIDATION: dry-run validate: %w", err)
		}
		report.RevisionID = snaps[0].Revision.ID
		return report, nil
	}

	receipt, newRevID, err := store.commitDirect(ctx, commitOpts.RequestID, summary, applyFn)
	if err != nil {
		return nil, err
	}
	report.RevisionID = newRevID
	report.Receipt = &receipt
	return report, nil
}
