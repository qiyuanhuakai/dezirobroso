package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"

	"dezirobroso/internal/pilot"
)

// SplitLayerSpec describes a single raster layer to add or update inside a
// drawing project revision during auto-split writeback.
type SplitLayerSpec struct {
	ID             string
	Name           string
	Image          *image.NRGBA
	CanvasRect     image.Rectangle
	FloatRect      *[4]float64 // optional sub-pixel [x, y, w, h] placement in canvas coordinates
	AngleDeg       float64
	BlendMode      string
	Opacity        *uint16
	Hidden         bool
	Alternate      bool
	VariantGroup   string
	VariantName    string
	Group          string
	MotionPartID   string
	MotionPartName string
	PivotXY        *[2]float32
}

// CommitSplitOptions configures CommitSplitLayers.
type CommitSplitOptions struct {
	RequestID          string
	Summary            string
	SourcePartID       string
	SourceLayerIDs     []string
	HideSources        bool
	AfterLayerID       string
	InsertBeforeSource bool
	GroupID            string
	CreateGroup        bool
	UpdateMotionParts  bool
	UpdateRigPivots    bool
	OverwriteExisting  bool
	DryRun             bool
}

// CommitSplitReport summarizes the revision committed by CommitSplitLayers.
type CommitSplitReport struct {
	Status              string   `json:"status"`
	Project             string   `json:"project"`
	RevisionID          string   `json:"revision_id,omitempty"`
	DryRun              bool     `json:"dry_run,omitempty"`
	AddedLayers         []string `json:"added_layers,omitempty"`
	UpdatedLayers       []string `json:"updated_layers,omitempty"`
	HiddenSourceLayers  []string `json:"hidden_source_layers,omitempty"`
	MotionPartsAdded    []string `json:"motion_parts_added,omitempty"`
	MotionPartsDisabled []string `json:"motion_parts_disabled,omitempty"`
	Warnings            []string `json:"warnings,omitempty"`
	Receipt             *Receipt `json:"receipt,omitempty"`
}

func cloneRevisionForDirectCommit(cur pilot.Revision) pilot.Revision {
	next := cur
	if cur.Shapes != nil {
		next.Shapes = maps.Clone(cur.Shapes)
	}
	next.Layers = make([]pilot.Layer, len(cur.Layers))
	for i, l := range cur.Layers {
		lc := l
		lc.Marks = slices.Clone(l.Marks)
		next.Layers[i] = lc
	}
	next.Groups = slices.Clone(cur.Groups)
	if len(cur.MotionParts) > 0 {
		next.MotionParts = make([]pilot.MotionPart, len(cur.MotionParts))
		for i, mp := range cur.MotionParts {
			mpc := mp
			mpc.Marks = slices.Clone(mp.Marks)
			mpc.InternalClips = slices.Clone(mp.InternalClips)
			next.MotionParts[i] = mpc
		}
	}
	if cur.RigPresets != nil {
		next.RigPresets = pilot.CloneInochiRigPresets(cur.RigPresets)
	}
	if cur.Rig != nil {
		rc := *cur.Rig
		if cur.Rig.Pivots != nil {
			rc.Pivots = maps.Clone(cur.Rig.Pivots)
		}
		if cur.Rig.Rest != nil {
			rc.Rest = maps.Clone(cur.Rig.Rest)
		}
		next.Rig = &rc
	}
	next.Frozen = slices.Clone(cur.Frozen)
	return next
}

func (s Store) commitDirect(
	ctx context.Context,
	requestID, summary string,
	mutate func(rev *pilot.Revision) (changedIDs []string, actions []HistoryAction, err error),
) (Receipt, string, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, "", err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return Receipt{}, "", err
	}
	defer release()

	head, err := s.head()
	if err != nil {
		return Receipt{}, "", err
	}
	rec, err := s.record(head.ProjectID, head.Current)
	if err != nil {
		return Receipt{}, "", err
	}
	cur, err := s.restore(rec)
	if err != nil {
		return Receipt{}, "", err
	}

	next := cloneRevisionForDirectCommit(cur)
	next.ID = revisionID(head.Current.Number + 1)
	next.Parent = cur.ID
	if strings.TrimSpace(summary) == "" {
		summary = "direct split commit"
	}
	next.Edit = &pilot.Edit{Request: summary}

	changedIDs, actions, err := mutate(&next)
	if err != nil {
		return Receipt{}, "", err
	}
	if err := next.FreezePreserving(cur.Frozen); err != nil {
		return Receipt{}, "", fmt.Errorf("E_VALIDATION: freeze revision: %w", err)
	}
	if err := next.Validate(); err != nil {
		return Receipt{}, "", fmt.Errorf("E_VALIDATION: %w", err)
	}

	irData, err := canonicalJSON(struct {
		Version int               `json:"version"`
		Frozen  []pilot.Operation `json:"frozen"`
	}{1, next.Frozen})
	if err != nil {
		return Receipt{}, "", err
	}
	planBytes, err := canonicalJSON(next.Plan())
	if err != nil {
		return Receipt{}, "", err
	}
	candDigest := digest(planBytes)
	if strings.TrimSpace(requestID) == "" {
		requestID = fmt.Sprintf("direct-%s-%s", next.ID, candDigest[:12])
	}
	reqDigest := digest([]byte(head.ProjectID + ":" + cur.ID + ":" + requestID + ":" + candDigest))

	receipt := Receipt{
		RequestID:       requestID,
		RequestDigest:   reqDigest,
		CandidateDigest: candDigest,
		Revision:        head.Current.Number + 1,
		ChangedIDs:      changedIDs,
		IRDigest:        digest(irData),
	}
	ref, err := s.stage(ctx, head, next, &receipt)
	if err != nil {
		return Receipt{}, "", err
	}
	if err := s.publishRevision(ctx, head, ref); err != nil {
		return Receipt{}, "", err
	}
	histRec := HistoryRecord{
		Kind:           "commit",
		Revision:       ref.Number,
		RevisionBlob:   ref.Blob,
		ParentRevision: head.Current.Number,
		RequestID:      receipt.RequestID,
		Actions:        actions,
	}
	_ = s.appendHistoryLocked(histRec)
	return receipt, next.ID, nil
}

func alphaBoundsNRGBA(img *image.NRGBA) image.Rectangle {
	if img == nil {
		return image.Rectangle{}
	}
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X-1, b.Min.Y-1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		off := (y - b.Min.Y) * img.Stride
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.Pix[off+(x-b.Min.X)*4+3] > 0 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}

func cropNRGBA(src *image.NRGBA, r image.Rectangle) *image.NRGBA {
	w, h := r.Dx(), r.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		si := (r.Min.Y+y-src.Rect.Min.Y)*src.Stride + (r.Min.X-src.Rect.Min.X)*4
		di := y * dst.Stride
		copy(dst.Pix[di:di+w*4], src.Pix[si:si+w*4])
	}
	return dst
}

// encodeTightRasterMark crops img to its non-zero alpha bounds, adjusts placement
// proportionally to canvasRect (or floatRect), and encodes a straight-alpha PNG
// RasterImageSpec mark.
func encodeTightRasterMark(markID string, img *image.NRGBA, canvasRect image.Rectangle, floatRect *[4]float64, angleDeg float64) (pilot.Mark, bool, error) {
	if img == nil {
		return pilot.Mark{}, false, nil
	}
	srcB := img.Bounds()
	if srcB.Empty() {
		return pilot.Mark{}, false, nil
	}
	ab := alphaBoundsNRGBA(img)
	if ab.Empty() {
		return pilot.Mark{}, false, nil
	}

	var x, y, w, h float64
	if floatRect != nil {
		x, y, w, h = floatRect[0], floatRect[1], floatRect[2], floatRect[3]
	} else {
		x = float64(canvasRect.Min.X)
		y = float64(canvasRect.Min.Y)
		w = float64(canvasRect.Dx())
		h = float64(canvasRect.Dy())
	}
	if w <= 0 || h <= 0 {
		return pilot.Mark{}, false, fmt.Errorf("invalid placement rect for mark %q: %.2fx%.2f", markID, w, h)
	}

	sx := w / float64(srcB.Dx())
	sy := h / float64(srcB.Dy())
	placeX := x + float64(ab.Min.X-srcB.Min.X)*sx
	placeY := y + float64(ab.Min.Y-srcB.Min.Y)*sy
	placeW := float64(ab.Dx()) * sx
	placeH := float64(ab.Dy()) * sy

	cropped := img
	if ab != srcB {
		cropped = cropNRGBA(img, ab)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, cropped); err != nil {
		return pilot.Mark{}, false, fmt.Errorf("encode PNG for mark %q: %w", markID, err)
	}
	b64 := base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	if len(b64) > pilot.MaxRasterImageBase64Bytes {
		return pilot.Mark{}, false, fmt.Errorf("E_RESOURCE_LIMIT: mark %q PNG base64 (%d) exceeds %d bytes", markID, len(b64), pilot.MaxRasterImageBase64Bytes)
	}

	mark := pilot.Mark{
		ID:    markID,
		Stage: pilot.Base,
		Color: "#000000",
		Image: &pilot.RasterImageSpec{
			DataBase64: b64,
			X:          math.Round(placeX*100) / 100,
			Y:          math.Round(placeY*100) / 100,
			Width:      math.Round(placeW*100) / 100,
			Height:     math.Round(placeH*100) / 100,
			Angle:      angleDeg,
		},
	}
	if mark.Image.Width <= 0 {
		mark.Image.Width = 1
	}
	if mark.Image.Height <= 0 {
		mark.Image.Height = 1
	}
	return mark, true, nil
}

func sanitizeID(raw, fallback string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' {
			b.WriteByte('_')
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteByte('_')
			continue
		}
		b.WriteRune(r)
	}
	s := strings.Trim(b.String(), "_.")
	if s == "" {
		return fallback
	}
	return s
}

func uniqueID(base string, used map[string]bool) string {
	if !used[base] {
		used[base] = true
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s_%d", base, i)
		if !used[cand] {
			used[cand] = true
			return cand
		}
	}
}

func isLowercaseUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return false
			}
		}
	}
	return true
}

func deterministicMotionUUID(key string) string {
	sum := sha256.Sum256([]byte("dezirobroso-motion-part:" + key))
	// RFC 4122 version 5 / variant 1 format, lowercase hex.
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func ensureUniqueMotionUUID(preferred string, used map[string]bool) string {
	cand := strings.ToLower(strings.TrimSpace(preferred))
	if isLowercaseUUID(cand) && !used[cand] {
		used[cand] = true
		return cand
	}
	for i := 1; ; i++ {
		key := preferred
		if i > 1 {
			key = fmt.Sprintf("%s#%d", preferred, i)
		}
		id := deterministicMotionUUID(key)
		if !used[id] {
			used[id] = true
			return id
		}
	}
}

func ensureLayerGroup(rev *pilot.Revision, groupID string, create bool) (bool, error) {
	if groupID == "" {
		return false, nil
	}
	for _, g := range rev.Groups {
		if g.ID == groupID {
			return false, nil
		}
	}
	if !create {
		return false, fmt.Errorf("E_SCHEMA: group %q does not exist (pass CreateGroup to add it)", groupID)
	}
	rev.Groups = append(rev.Groups, pilot.LayerGroup{
		ID:   groupID,
		Name: groupID,
	})
	return true, nil
}

// CommitSplitLayers transactionally adds or updates split raster layers inside
// a directory drawing project, optionally hiding replaced source layers,
// updating MotionParts, and recording Rig pivots.
func CommitSplitLayers(ctx context.Context, projectDir string, specs []SplitLayerSpec, opts CommitSplitOptions) (*CommitSplitReport, error) {
	if len(specs) == 0 {
		return nil, errors.New("E_SCHEMA: CommitSplitLayers requires at least one layer spec")
	}
	store := Store{Dir: projectDir}
	report := &CommitSplitReport{
		Status:  "ok",
		Project: projectDir,
		DryRun:  opts.DryRun,
	}

	applyFn := func(rev *pilot.Revision) ([]string, []HistoryAction, error) {
		var changed []string
		var actions []HistoryAction

		usedLayers := make(map[string]int, len(rev.Layers))
		usedMarks := make(map[string]bool, len(rev.Frozen))
		for i, l := range rev.Layers {
			usedLayers[l.ID] = i
			for _, m := range l.Marks {
				usedMarks[m.ID] = true
			}
		}
		usedLayerSet := make(map[string]bool, len(usedLayers))
		for id := range usedLayers {
			usedLayerSet[id] = true
		}

		// Determine default group from source layer if not explicitly provided.
		defaultGroup := strings.TrimSpace(opts.GroupID)
		if defaultGroup != "" {
			if _, err := ensureLayerGroup(rev, defaultGroup, opts.CreateGroup); err != nil {
				return nil, nil, err
			}
		} else if len(opts.SourceLayerIDs) > 0 {
			for _, srcID := range opts.SourceLayerIDs {
				if idx, ok := usedLayers[srcID]; ok && rev.Layers[idx].Group != "" {
					defaultGroup = rev.Layers[idx].Group
					break
				}
			}
		}

		// Locate anchor insertion index.
		insertIdx := len(rev.Layers)
		if opts.AfterLayerID != "" {
			if idx, ok := usedLayers[opts.AfterLayerID]; ok {
				insertIdx = idx + 1
			}
		} else if len(opts.SourceLayerIDs) > 0 {
			minIdx, maxIdx := len(rev.Layers), -1
			for _, srcID := range opts.SourceLayerIDs {
				if idx, ok := usedLayers[srcID]; ok {
					if idx < minIdx {
						minIdx = idx
					}
					if idx > maxIdx {
						maxIdx = idx
					}
				}
			}
			if maxIdx >= 0 {
				if opts.InsertBeforeSource {
					insertIdx = minIdx
				} else {
					insertIdx = maxIdx + 1
				}
			}
		}

		// Build new/updated layers and prepare MotionPart updates.
		type builtLayer struct {
			layer    pilot.Layer
			markID   string
			existing bool
			existIdx int
			spec     SplitLayerSpec
		}
		var built []builtLayer

		for idx, sp := range specs {
			if sp.Image == nil {
				report.Warnings = append(report.Warnings, fmt.Sprintf("skipped nil image for %q", sp.ID))
				continue
			}
			baseID := sanitizeID(sp.ID, fmt.Sprintf("split_%d", idx+1))
			name := strings.TrimSpace(sp.Name)
			if name == "" {
				name = baseID
			}
			grp := strings.TrimSpace(sp.Group)
			if grp == "" {
				grp = defaultGroup
			} else {
				if _, err := ensureLayerGroup(rev, grp, opts.CreateGroup); err != nil {
					return nil, nil, err
				}
			}

			existIdx, exists := usedLayers[baseID]
			if exists && opts.OverwriteExisting {
				markBase := baseID + "-img"
				markID := uniqueID(markBase, usedMarks)
				mark, ok, err := encodeTightRasterMark(markID, sp.Image, sp.CanvasRect, sp.FloatRect, sp.AngleDeg)
				if err != nil {
					return nil, nil, err
				}
				if !ok {
					report.Warnings = append(report.Warnings, fmt.Sprintf("skipped empty image for %q", baseID))
					continue
				}
				l := rev.Layers[existIdx]
				l.Name = name
				l.Marks = []pilot.Mark{mark}
				if sp.BlendMode != "" {
					l.BlendMode = sp.BlendMode
				}
				if sp.Opacity != nil {
					op := *sp.Opacity
					l.Opacity = &op
				}
				l.Hidden = sp.Hidden
				l.Alternate = sp.Alternate
				if sp.VariantGroup != "" {
					l.VariantGroup = sp.VariantGroup
				}
				if sp.VariantName != "" {
					l.VariantName = sp.VariantName
				}
				if grp != "" {
					l.Group = grp
				}
				rev.Layers[existIdx] = l
				built = append(built, builtLayer{layer: l, markID: mark.ID, existing: true, existIdx: existIdx, spec: sp})
				report.UpdatedLayers = append(report.UpdatedLayers, l.ID)
				changed = append(changed, l.ID, mark.ID)
				actions = append(actions, HistoryAction{Op: "replace_split_layer", LayerID: l.ID, MarkIDs: []string{mark.ID}})
				continue
			}

			layerID := uniqueID(baseID, usedLayerSet)
			markID := uniqueID(layerID+"-img", usedMarks)
			mark, ok, err := encodeTightRasterMark(markID, sp.Image, sp.CanvasRect, sp.FloatRect, sp.AngleDeg)
			if err != nil {
				return nil, nil, err
			}
			if !ok {
				report.Warnings = append(report.Warnings, fmt.Sprintf("skipped empty image for %q", layerID))
				continue
			}
			var opPtr *uint16
			if sp.Opacity != nil {
				op := *sp.Opacity
				opPtr = &op
			}
			newLayer := pilot.Layer{
				ID:           layerID,
				Name:         name,
				Hidden:       sp.Hidden,
				Alternate:    sp.Alternate,
				VariantGroup: sp.VariantGroup,
				VariantName:  sp.VariantName,
				BlendMode:    sp.BlendMode,
				Opacity:      opPtr,
				Group:        grp,
				Marks:        []pilot.Mark{mark},
			}
			built = append(built, builtLayer{layer: newLayer, markID: mark.ID, spec: sp})
			report.AddedLayers = append(report.AddedLayers, layerID)
			changed = append(changed, layerID, mark.ID)
			actions = append(actions, HistoryAction{Op: "add_split_layer", LayerID: layerID, MarkIDs: []string{mark.ID}})
		}

		// Insert newly added layers preserving order at insertIdx.
		var toInsert []pilot.Layer
		for _, b := range built {
			if !b.existing {
				toInsert = append(toInsert, b.layer)
			}
		}
		if len(toInsert) > 0 {
			if insertIdx < 0 {
				insertIdx = 0
			}
			if insertIdx > len(rev.Layers) {
				insertIdx = len(rev.Layers)
			}
			rev.Layers = slices.Insert(rev.Layers, insertIdx, toInsert...)
		}

		// Hide replaced source layers non-destructively.
		if opts.HideSources && len(opts.SourceLayerIDs) > 0 {
			hideSet := make(map[string]bool, len(opts.SourceLayerIDs))
			for _, id := range opts.SourceLayerIDs {
				hideSet[id] = true
			}
			for i := range rev.Layers {
				if hideSet[rev.Layers[i].ID] && !rev.Layers[i].Hidden {
					rev.Layers[i].Hidden = true
					report.HiddenSourceLayers = append(report.HiddenSourceLayers, rev.Layers[i].ID)
					changed = append(changed, rev.Layers[i].ID)
					actions = append(actions, HistoryAction{Op: "hide_replaced_layer", LayerID: rev.Layers[i].ID})
				}
			}
		}

		// Update MotionParts if requested and project already uses MotionParts.
		if opts.UpdateMotionParts && len(rev.MotionParts) > 0 {
			srcPartIdx := -1
			resolvedSrcMPID := opts.SourcePartID
			if opts.SourcePartID != "" {
				for i := range rev.MotionParts {
					if rev.MotionParts[i].ID == opts.SourcePartID || rev.MotionParts[i].Name == opts.SourcePartID {
						srcPartIdx = i
						resolvedSrcMPID = rev.MotionParts[i].ID
						if opts.HideSources && rev.MotionParts[i].ExportEnabled {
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
			var newParts []pilot.MotionPart
			for _, b := range built {
				mpRaw := strings.TrimSpace(b.spec.MotionPartID)
				if mpRaw == "" {
					mpRaw = b.layer.ID
				}
				if b.existing && usedMP[mpRaw] {
					for i := range rev.MotionParts {
						if rev.MotionParts[i].ID == mpRaw {
							rev.MotionParts[i].Marks = []string{b.markID}
							rev.MotionParts[i].ExportEnabled = !b.layer.Hidden
							break
						}
					}
					continue
				}
				mpID := ensureUniqueMotionUUID(mpRaw, usedMP)
				mpName := strings.TrimSpace(b.spec.MotionPartName)
				if mpName == "" {
					mpName = b.layer.Name
				}
				newParts = append(newParts, pilot.MotionPart{
					ID:            mpID,
					Name:          mpName,
					ExportEnabled: true,
					Marks:         []string{b.markID},
				})
				report.MotionPartsAdded = append(report.MotionPartsAdded, mpID)

				if opts.UpdateRigPivots && rev.Rig != nil && b.spec.PivotXY != nil {
					if rev.Rig.Pivots == nil {
						rev.Rig.Pivots = make(map[string][]float32)
					}
					rev.Rig.Pivots[mpID] = []float32{b.spec.PivotXY[0], b.spec.PivotXY[1]}
				}
				if opts.UpdateRigPivots && rev.Rig != nil && rev.Rig.Rest != nil {
					delete(rev.Rig.Rest, mpID)
				}
			}
			if opts.UpdateRigPivots && rev.Rig != nil && rev.Rig.Rest != nil && resolvedSrcMPID != "" {
				delete(rev.Rig.Rest, resolvedSrcMPID)
			}
			if len(newParts) > 0 {
				if srcPartIdx >= 0 {
					at := srcPartIdx + 1
					if opts.InsertBeforeSource {
						at = srcPartIdx
					}
					rev.MotionParts = slices.Insert(rev.MotionParts, at, newParts...)
				} else {
					rev.MotionParts = append(rev.MotionParts, newParts...)
				}
			}
		}

		if len(report.AddedLayers) == 0 && len(report.UpdatedLayers) == 0 && len(report.HiddenSourceLayers) == 0 {
			return nil, nil, errors.New("E_SCHEMA: no non-empty split layers to commit")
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

	receipt, newRevID, err := store.commitDirect(ctx, opts.RequestID, opts.Summary, applyFn)
	if err != nil {
		return nil, err
	}
	report.RevisionID = newRevID
	report.Receipt = &receipt
	return report, nil
}
