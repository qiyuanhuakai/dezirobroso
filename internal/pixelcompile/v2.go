package pixelcompile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
)

// ResolutionPreset configures resolution-adaptive semantic pixel reconstruction.
type ResolutionPreset string

const (
	PresetNone ResolutionPreset = ""
	PresetAuto ResolutionPreset = "auto"
	Preset32   ResolutionPreset = "32"
	Preset64   ResolutionPreset = "64"
	Preset128  ResolutionPreset = "128"
)

// TemporalOptions configures cross-frame anti-flicker stabilization, support-foot
// locking, anchor snapping, and identical-frame merging.
type TemporalOptions struct {
	AnchorSnapGrid    bool    `json:"anchor_snap_grid,omitempty"`
	Hysteresis        float64 `json:"hysteresis,omitempty"` // OKLab*100 / RGB distance threshold; default 12.0
	SupportFootLayer  string  `json:"support_foot_layer,omitempty"`
	DeduplicateFrames bool    `json:"deduplicate_frames,omitempty"`
}

// V2Options combines adaptive semantic reconstruction, temporal stabilization,
// and optional human patch preservation.
type V2Options struct {
	Preset            ResolutionPreset `json:"preset,omitempty"`
	MergeHairStrands  bool             `json:"merge_hair_strands,omitempty"`
	DropMicroDetails  bool             `json:"drop_micro_details,omitempty"`
	Temporal          TemporalOptions  `json:"temporal,omitempty"`
	ApplyPatches      *PixelPatchSet   `json:"apply_patches,omitempty"`
}

// TemporalStabilityReport summarizes stabilization metrics from CompileSequenceV2.
type TemporalStabilityReport struct {
	TotalFrames             int `json:"total_frames"`
	OutputFrames            int `json:"output_frames"`
	MergedFrames            int `json:"merged_frames"`
	FlickerPixelsStabilized int `json:"flicker_pixels_stabilized"`
	FootLockedFrames        int `json:"foot_locked_frames"`
	HairStrandsMerged       int `json:"hair_strands_merged,omitempty"`
	MicroDetailsDropped     int `json:"micro_details_dropped,omitempty"`
}

// PixelPatch captures a single human/agent edit anchored relative to a semantic
// layer's tight-cropped cel origin (AtX, AtY), allowing edits to survive
// recompilation after skeletal motion changes.
type PixelPatch struct {
	FrameIndex int         `json:"frame_index"`
	LayerName  string      `json:"layer_name"`
	AnchorDX   int         `json:"anchor_dx"`
	AnchorDY   int         `json:"anchor_dy"`
	Color      color.NRGBA `json:"color"`
	Erase      bool        `json:"erase,omitempty"`
}

// PixelPatchSet is a JSON-serializable collection of anchor-relative pixel edits.
type PixelPatchSet struct {
	Version string       `json:"version"`
	Width   int          `json:"width"`
	Height  int          `json:"height"`
	Patches []PixelPatch `json:"patches"`
}

// PatchReapplyReport reports how many edits were restored after recompilation.
type PatchReapplyReport struct {
	Applied       int      `json:"applied"`
	Skipped       int      `json:"skipped"`
	LayersTouched []string `json:"layers_touched,omitempty"`
}

// ClassifySemanticRole maps a layer name (EN/ZH/JP) to a coarse semantic role
// used for resolution-adaptive feature preservation.
func ClassifySemanticRole(layerName string) string {
	l := strings.ToLower(strings.TrimSpace(layerName))
	switch {
	case strings.Contains(l, "pupil") || strings.Contains(l, "iris") || strings.Contains(l, "瞳") || strings.Contains(l, "虹膜"):
		return "pupil"
	case strings.Contains(l, "eye") || strings.Contains(l, "lash") || strings.Contains(l, "brow") ||
		strings.Contains(l, "眼") || strings.Contains(l, "睫") || strings.Contains(l, "眉"):
		return "eye"
	case strings.Contains(l, "face") || strings.Contains(l, "head") || strings.Contains(l, "mouth") ||
		strings.Contains(l, "脸") || strings.Contains(l, "头") || strings.Contains(l, "口") || strings.Contains(l, "嘴"):
		return "face"
	case strings.Contains(l, "hair") || strings.Contains(l, "bang") || strings.Contains(l, "fringe") ||
		strings.Contains(l, "发") || strings.Contains(l, "髪") || strings.Contains(l, "刘海"):
		return "hair"
	case strings.Contains(l, "acc") || strings.Contains(l, "pin") || strings.Contains(l, "earring") ||
		strings.Contains(l, "ribbon") || strings.Contains(l, "bow") || strings.Contains(l, "tassel") ||
		strings.Contains(l, "饰") || strings.Contains(l, "簪") || strings.Contains(l, "结") || strings.Contains(l, "耳坠"):
		return "accessory"
	case strings.Contains(l, "shoe") || strings.Contains(l, "foot") || strings.Contains(l, "leg") ||
		strings.Contains(l, "arm") || strings.Contains(l, "hand") ||
		strings.Contains(l, "鞋") || strings.Contains(l, "脚") || strings.Contains(l, "腿") || strings.Contains(l, "臂") || strings.Contains(l, "手"):
		return "limb"
	case strings.Contains(l, "prop") || strings.Contains(l, "mic") || strings.Contains(l, "sword") ||
		strings.Contains(l, "gamepad") || strings.Contains(l, "道具") || strings.Contains(l, "剑") || strings.Contains(l, "麦"):
		return "prop"
	default:
		return "body"
	}
}

func effectivePreset(preset ResolutionPreset, w, h int) ResolutionPreset {
	if preset == Preset32 || preset == Preset64 || preset == Preset128 {
		return preset
	}
	if preset == PresetAuto {
		m := max(w, h)
		switch {
		case m <= 48:
			return Preset32
		case m <= 80:
			return Preset64
		default:
			return Preset128
		}
	}
	return PresetNone
}

func countOpaquePixels(img *image.NRGBA) int {
	if img == nil {
		return 0
	}
	n := 0
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] > 16 {
			n++
		}
	}
	return n
}

func compositeHash(img *image.NRGBA) string {
	if img == nil {
		return ""
	}
	h := sha256.New()
	var buf [4]byte
	buf[0], buf[1] = byte(img.Bounds().Dx()>>8), byte(img.Bounds().Dx())
	buf[2], buf[3] = byte(img.Bounds().Dy()>>8), byte(img.Bounds().Dy())
	h.Write(buf[:])
	h.Write(img.Pix)
	return hex.EncodeToString(h.Sum(nil))
}

func mergeImagesOver(dst, src *image.NRGBA) {
	if dst == nil || src == nil {
		return
	}
	compositeLayerOver(dst, src)
}

func preprocessAdaptiveLayers(layers []LayerFrame, opts Options, v2 V2Options) ([]LayerFrame, int, int) {
	preset := effectivePreset(v2.Preset, opts.TargetWidth, opts.TargetHeight)
	if preset == PresetNone {
		return layers, 0, 0
	}

	mergeHair := v2.MergeHairStrands || preset == Preset32 || preset == Preset64
	dropMicro := v2.DropMicroDetails || preset == Preset32
	minAccPixels := 0
	if dropMicro {
		minAccPixels = 2
	}

	out := make([]LayerFrame, 0, len(layers))
	hairIdx := -1
	hairMerged := 0
	microDropped := 0

	for _, lf := range layers {
		role := ClassifySemanticRole(lf.Name)
		if mergeHair && role == "hair" && lf.Image != nil {
			if hairIdx < 0 {
				cp := image.NewNRGBA(lf.Image.Bounds())
				copy(cp.Pix, lf.Image.Pix)
				lf.Image = cp
				hairIdx = len(out)
				out = append(out, lf)
			} else {
				mergeImagesOver(out[hairIdx].Image, lf.Image)
				if lf.ZOrder > out[hairIdx].ZOrder {
					out[hairIdx].ZOrder = lf.ZOrder
				}
				hairMerged++
			}
			continue
		}
		if minAccPixels > 0 && role == "accessory" && lf.Image != nil {
			// Estimate projected target pixel area.
			sw, sh := max(1, lf.Image.Bounds().Dx()), max(1, lf.Image.Bounds().Dy())
			srcOpaque := countOpaquePixels(lf.Image)
			estTargetPx := float64(srcOpaque) * float64(opts.TargetWidth*opts.TargetHeight) / float64(sw*sh)
			if estTargetPx < float64(minAccPixels) {
				microDropped++
				continue
			}
		}
		out = append(out, lf)
	}
	return out, hairMerged, microDropped
}

func preserveFocalEyePixel(src *image.NRGBA, dst *image.NRGBA, pal *okPalette) {
	if src == nil || dst == nil || countOpaquePixels(dst) > 0 {
		return
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return
	}
	// Find centroid of visible high-res eye/pupil pixels and place one snapped pixel.
	var sx, sy, cnt float64
	var sr, sg, sbSum float64
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			c := src.NRGBAAt(sb.Min.X+x, sb.Min.Y+y)
			if c.A > 64 {
				sx += float64(x)
				sy += float64(y)
				sr += float64(c.R)
				sg += float64(c.G)
				sbSum += float64(c.B)
				cnt++
			}
		}
	}
	if cnt == 0 {
		return
	}
	dw, dh := dst.Bounds().Dx(), dst.Bounds().Dy()
	tx := int(math.Round((sx / cnt) / float64(sw) * float64(dw-1)))
	ty := int(math.Round((sy / cnt) / float64(sh) * float64(dh-1)))
	if tx < 0 {
		tx = 0
	} else if tx >= dw {
		tx = dw - 1
	}
	if ty < 0 {
		ty = 0
	} else if ty >= dh {
		ty = dh - 1
	}
	avg := color.NRGBA{
		R: uint8(math.Round(sr / cnt)),
		G: uint8(math.Round(sg / cnt)),
		B: uint8(math.Round(sbSum / cnt)),
		A: 255,
	}
	if pal != nil {
		avg = pal.nearestLab(RGBToOKLab(avg))
	}
	dst.SetNRGBA(tx, ty, avg)
}

// CompileFrameAdaptive compiles one frame with resolution-adaptive semantic
// preservation (eye/pupil focal retention, hair strand merging, micro-accessory
// simplification).
func CompileFrameAdaptive(layers []LayerFrame, opts Options, v2 V2Options) (*CompiledFrame, error) {
	prep, _, _ := preprocessAdaptiveLayers(layers, opts, v2)
	preset := effectivePreset(v2.Preset, opts.TargetWidth, opts.TargetHeight)

	// Compile normally first with lowered alpha threshold for eyes/pupils if small preset.
	baseOpts := opts
	if preset == Preset32 || preset == Preset64 {
		if baseOpts.AlphaThreshold <= 0 {
			baseOpts.AlphaThreshold = defaultAlphaThreshold
		}
	}
	cf, err := CompileFrame(prep, baseOpts)
	if err != nil {
		return nil, err
	}
	if preset == Preset32 || preset == Preset64 {
		srcByName := make(map[string]*image.NRGBA, len(prep))
		for _, lf := range prep {
			srcByName[lf.Name] = lf.Image
		}
		pal := newOKPalette(cf.Palette)
		recomposite := false
		for i := range cf.Layers {
			cl := &cf.Layers[i]
			role := ClassifySemanticRole(cl.Name)
			if (role == "eye" || role == "pupil") && countOpaquePixels(cl.Full) == 0 {
				preserveFocalEyePixel(srcByName[cl.Name], cl.Full, &pal)
				cl.Cel, cl.AtX, cl.AtY, cl.Hash = cropAndHashCel(cl.Full)
				recomposite = true
			}
		}
		if recomposite {
			comp := image.NewNRGBA(image.Rect(0, 0, cf.Width, cf.Height))
			for _, cl := range cf.Layers {
				compositeLayerOver(comp, cl.Full)
			}
			cf.Composite = comp
		}
	}
	return cf, nil
}

func rgbDist(a, b color.NRGBA) float64 {
	dr := float64(a.R) - float64(b.R)
	dg := float64(a.G) - float64(b.G)
	db := float64(a.B) - float64(b.B)
	return math.Sqrt(dr*dr + dg*dg + db*db)
}

func lowestOpaqueY(img *image.NRGBA) int {
	if img == nil {
		return -1
	}
	b := img.Bounds()
	for y := b.Max.Y - 1; y >= b.Min.Y; y-- {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.NRGBAAt(x, y).A > 128 {
				return y
			}
		}
	}
	return -1
}

func shiftImageY(img *image.NRGBA, dy int) *image.NRGBA {
	if img == nil || dy == 0 {
		return img
	}
	b := img.Bounds()
	dst := image.NewNRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		sy := y - dy
		if sy < b.Min.Y || sy >= b.Max.Y {
			continue
		}
		for x := b.Min.X; x < b.Max.X; x++ {
			dst.SetNRGBA(x, y, img.NRGBAAt(x, sy))
		}
	}
	return dst
}

// CompileSequenceV2 compiles a multi-frame animation with resolution-adaptive
// semantic reconstruction, temporal hysteresis anti-flicker stabilization,
// optional support-foot vertical locking, duplicate-frame merging, and optional
// anchor-relative human edit patch reapplication.
func CompileSequenceV2(frames []SequenceFrame, opts Options, v2 V2Options) (*CompiledSequence, *TemporalStabilityReport, error) {
	if len(frames) == 0 {
		return nil, nil, errors.New("pixelcompile: sequence must contain at least one frame")
	}
	rep := &TemporalStabilityReport{TotalFrames: len(frames)}

	// Build shared palette across all frames.
	seqOpts := opts
	if len(seqOpts.Palette) == 0 {
		var allImgs []*image.NRGBA
		for _, sf := range frames {
			for _, lf := range sf.Layers {
				if lf.Image != nil {
					allImgs = append(allImgs, lf.Image)
				}
			}
		}
		seqOpts.Palette = ExtractPalette(allImgs, normalizeMaxColors(opts.MaxColors))
	}

	hyst := v2.Temporal.Hysteresis
	if hyst <= 0 {
		hyst = 12.0
	}

	var prevLayers map[string]*image.NRGBA
	refFootY := -1
	var compiledFrames []*CompiledFrame

	for i, sf := range frames {
		prep, hm, md := preprocessAdaptiveLayers(sf.Layers, seqOpts, v2)
		rep.HairStrandsMerged += hm
		rep.MicroDetailsDropped += md

		cf, err := CompileFrameAdaptive(prep, seqOpts, V2Options{Preset: v2.Preset})
		if err != nil {
			return nil, nil, fmt.Errorf("pixelcompile v2 frame %d: %w", i, err)
		}
		dur := sf.DurationMS
		if dur <= 0 {
			dur = defaultDurationMS
		}
		cf.DurationMS = dur
		name := strings.TrimSpace(sf.Name)
		if name == "" {
			name = fmt.Sprintf("frame_%03d", i)
		}
		cf.Name = name

		// Support-foot vertical lock (snaps grounded foot jitter to frame 0 baseline).
		if v2.Temporal.SupportFootLayer != "" {
			for li := range cf.Layers {
				cl := &cf.Layers[li]
				if cl.Name != v2.Temporal.SupportFootLayer {
					continue
				}
				ly := lowestOpaqueY(cl.Full)
				if ly >= 0 {
					if refFootY < 0 {
						refFootY = ly
					} else if dy := refFootY - ly; dy != 0 && math.Abs(float64(dy)) <= 2 {
						cl.Full = shiftImageY(cl.Full, dy)
						cl.Cel, cl.AtX, cl.AtY, cl.Hash = cropAndHashCel(cl.Full)
						rep.FootLockedFrames++
					}
				}
			}
		}

		// Temporal hysteresis against previous frame per layer (suppresses 1px color flicker).
		if prevLayers != nil && hyst > 0 {
			for li := range cf.Layers {
				cl := &cf.Layers[li]
				prev, ok := prevLayers[cl.Name]
				if !ok || prev.Bounds() != cl.Full.Bounds() {
					continue
				}
				b := cl.Full.Bounds()
				changed := false
				for y := b.Min.Y; y < b.Max.Y; y++ {
					for x := b.Min.X; x < b.Max.X; x++ {
						pc := prev.NRGBAAt(x, y)
						cc := cl.Full.NRGBAAt(x, y)
						if pc.A == cc.A && pc != cc && pc.A > 128 && rgbDist(pc, cc) <= hyst {
							cl.Full.SetNRGBA(x, y, pc)
							rep.FlickerPixelsStabilized++
							changed = true
						}
					}
				}
				if changed {
					cl.Cel, cl.AtX, cl.AtY, cl.Hash = cropAndHashCel(cl.Full)
				}
			}
		}

		// Recomposite frame after stabilization / foot lock.
		comp := image.NewNRGBA(image.Rect(0, 0, cf.Width, cf.Height))
		for _, cl := range cf.Layers {
			compositeLayerOver(comp, cl.Full)
		}
		cf.Composite = comp
		cf.ContactViolations = evaluateContacts(seqOpts.Contacts, cf.Layers)

		prevLayers = make(map[string]*image.NRGBA, len(cf.Layers))
		for _, cl := range cf.Layers {
			cp := image.NewNRGBA(cl.Full.Bounds())
			copy(cp.Pix, cl.Full.Pix)
			prevLayers[cl.Name] = cp
		}

		// Merge consecutive identical composite frames.
		if v2.Temporal.DeduplicateFrames && len(compiledFrames) > 0 {
			last := compiledFrames[len(compiledFrames)-1]
			if bytes.Equal(last.Composite.Pix, cf.Composite.Pix) && last.DurationMS+cf.DurationMS <= maxDurationMS {
				last.DurationMS += cf.DurationMS
				rep.MergedFrames++
				continue
			}
		}
		compiledFrames = append(compiledFrames, cf)
	}

	// Build deduplicated cel table & canonical layer order.
	uniqueCels := make(map[string]*UniqueCel)
	var celOrder []string
	var layerNames []string
	seenLayers := make(map[string]bool)
	for _, cf := range compiledFrames {
		for _, cl := range cf.Layers {
			if !seenLayers[cl.Name] {
				seenLayers[cl.Name] = true
				layerNames = append(layerNames, cl.Name)
			}
			if cl.Cel == nil || cl.Hash == "" {
				continue
			}
			if _, exists := uniqueCels[cl.Hash]; !exists {
				short := cl.Hash
				if len(short) > 12 {
					short = short[:12]
				}
				uniqueCels[cl.Hash] = &UniqueCel{
					Hash:     cl.Hash,
					Filename: fmt.Sprintf("cels/cel_%s.png", short),
					Image:    cl.Cel,
				}
				celOrder = append(celOrder, cl.Hash)
			}
		}
	}

	seq := &CompiledSequence{
		Width:      opts.TargetWidth,
		Height:     opts.TargetHeight,
		Palette:    seqOpts.Palette,
		LayerNames: layerNames,
		Contacts:   opts.Contacts,
		Frames:     compiledFrames,
		UniqueCels: uniqueCels,
		CelOrder:   celOrder,
	}
	if v2.ApplyPatches != nil {
		if _, err := ApplyPixelPatches(seq, v2.ApplyPatches); err != nil {
			return nil, nil, err
		}
	}
	rep.OutputFrames = len(seq.Frames)
	return seq, rep, nil
}

// ExtractPixelPatches diffs edited composite frames against compiled and records
// each changed pixel relative to the topmost visible semantic layer's (AtX, AtY)
// anchor so human edits survive subsequent skeletal tweaks & recompilation.
func ExtractPixelPatches(compiled *CompiledSequence, editedComposites map[int]*image.NRGBA) (*PixelPatchSet, error) {
	if compiled == nil {
		return nil, errors.New("pixelcompile: compiled sequence is nil")
	}
	ps := &PixelPatchSet{
		Version: "v1",
		Width:   compiled.Width,
		Height:  compiled.Height,
	}
	for fi, cf := range compiled.Frames {
		edited, ok := editedComposites[fi]
		if !ok || edited == nil || cf.Composite == nil {
			continue
		}
		b := cf.Composite.Bounds()
		if edited.Bounds().Dx() != b.Dx() || edited.Bounds().Dy() != b.Dy() {
			return nil, fmt.Errorf("frame %d edited dimensions %v != compiled %v", fi, edited.Bounds(), b)
		}
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				orig := cf.Composite.NRGBAAt(x, y)
				ed := edited.NRGBAAt(edited.Bounds().Min.X+x, edited.Bounds().Min.Y+y)
				if orig == ed {
					continue
				}
				// Find topmost semantic layer containing (x, y); fall back to topmost non-empty layer.
				targetLayer := ""
				anchorX, anchorY := 0, 0
				for li := len(cf.Layers) - 1; li >= 0; li-- {
					cl := cf.Layers[li]
					if cl.Full != nil && cl.Full.NRGBAAt(x, y).A > 16 {
						targetLayer = cl.Name
						anchorX, anchorY = cl.AtX, cl.AtY
						break
					}
				}
				if targetLayer == "" {
					for li := len(cf.Layers) - 1; li >= 0; li-- {
						cl := cf.Layers[li]
						if cl.Cel != nil {
							targetLayer = cl.Name
							anchorX, anchorY = cl.AtX, cl.AtY
							break
						}
					}
				}
				if targetLayer == "" && len(cf.Layers) > 0 {
					targetLayer = cf.Layers[len(cf.Layers)-1].Name
				}
				if targetLayer == "" {
					continue
				}
				ps.Patches = append(ps.Patches, PixelPatch{
					FrameIndex: fi,
					LayerName:  targetLayer,
					AnchorDX:   x - anchorX,
					AnchorDY:   y - anchorY,
					Color:      ed,
					Erase:      ed.A < 16,
				})
			}
		}
	}
	return ps, nil
}

// ApplyPixelPatches reapplies anchor-relative human edits onto a recompiled
// sequence, shifting each edit automatically with its semantic layer's new
// (AtX, AtY) cel origin and rebuilding affected composites & cels.
func ApplyPixelPatches(recompiled *CompiledSequence, patches *PixelPatchSet) (*PatchReapplyReport, error) {
	if recompiled == nil || patches == nil {
		return &PatchReapplyReport{}, nil
	}
	rep := &PatchReapplyReport{}
	touchedSet := make(map[string]bool)
	dirtyFrames := make(map[int]bool)

	for _, pt := range patches.Patches {
		if pt.FrameIndex < 0 || pt.FrameIndex >= len(recompiled.Frames) {
			rep.Skipped++
			continue
		}
		cf := recompiled.Frames[pt.FrameIndex]
		var target *CompiledLayer
		for li := range cf.Layers {
			if cf.Layers[li].Name == pt.LayerName {
				target = &cf.Layers[li]
				break
			}
		}
		if target == nil || target.Full == nil {
			rep.Skipped++
			continue
		}
		tx := target.AtX + pt.AnchorDX
		ty := target.AtY + pt.AnchorDY
		if tx < 0 || tx >= cf.Width || ty < 0 || ty >= cf.Height {
			rep.Skipped++
			continue
		}
		if pt.Erase {
			target.Full.SetNRGBA(tx, ty, color.NRGBA{})
		} else {
			target.Full.SetNRGBA(tx, ty, pt.Color)
		}
		touchedSet[pt.LayerName] = true
		dirtyFrames[pt.FrameIndex] = true
		rep.Applied++
	}

	for fi := range dirtyFrames {
		cf := recompiled.Frames[fi]
		comp := image.NewNRGBA(image.Rect(0, 0, cf.Width, cf.Height))
		for li := range cf.Layers {
			cl := &cf.Layers[li]
			if touchedSet[cl.Name] {
				cl.Cel, cl.AtX, cl.AtY, cl.Hash = cropAndHashCel(cl.Full)
				if cl.Cel != nil && cl.Hash != "" {
					if _, exists := recompiled.UniqueCels[cl.Hash]; !exists {
						short := cl.Hash
						if len(short) > 12 {
							short = short[:12]
						}
						recompiled.UniqueCels[cl.Hash] = &UniqueCel{
							Hash:     cl.Hash,
							Filename: fmt.Sprintf("cels/cel_%s.png", short),
							Image:    cl.Cel,
						}
						recompiled.CelOrder = append(recompiled.CelOrder, cl.Hash)
					}
				}
			}
			compositeLayerOver(comp, cl.Full)
		}
		cf.Composite = comp
	}
	for name := range touchedSet {
		rep.LayersTouched = append(rep.LayersTouched, name)
	}
	return rep, nil
}
