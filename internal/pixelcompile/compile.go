package pixelcompile

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// PixelSceneFormat is the manifest format identifier for dezirobroso layered pixel scenes.
	PixelSceneFormat = "dezirobroso-pixel-scene-v1"

	defaultAlphaThreshold = 0.45
	defaultMaxColors      = 16
	defaultDurationMS     = 100
	maxDurationMS         = 65535
)

// LayerFrame represents a single high-resolution semantic layer on a uniform canvas.
type LayerFrame struct {
	Name         string
	Image        *image.NRGBA
	OutlineColor *color.NRGBA
	ZOrder       int
}

// ContactRule requires Part to stay connected to Joint and retain at least MinVisible
// unoccluded pixels after higher-Z layers are composited.
type ContactRule struct {
	Part       string `json:"part"`
	Joint      string `json:"joint"`
	MinVisible int    `json:"min_visible"`
}

// ContactViolation reports a failed ContactRule evaluation on a compiled frame.
type ContactViolation struct {
	Rule       ContactRule `json:"rule"`
	Connected  bool        `json:"connected"`
	Visible    int         `json:"visible"`
	MinVisible int         `json:"min_visible"`
	Reason     string      `json:"reason"`
}

// Options configures semantic layer downsampling, palette snapping, cleanup, and checks.
type Options struct {
	TargetWidth    int
	TargetHeight   int
	Palette        []color.NRGBA
	MaxColors      int
	AlphaThreshold float64 // defaults to 0.45 when <= 0
	CleanOutline   bool
	RemoveOrphans  bool
	AutoOutline    bool
	OutlineColor   color.NRGBA
	DitherStrength float64
	BayerSize      int // 2 for 2x2 Bayer, 0 or 4 for 4x4 Bayer
	Contacts       []ContactRule
}

// CompiledLayer holds a compiled pixel-art layer in both full-canvas and tight-cropped cel form.
type CompiledLayer struct {
	Name   string
	ZOrder int
	Full   *image.NRGBA
	Cel    *image.NRGBA // tight-cropped to opaque bounding box with origin (0,0); nil if empty
	AtX    int
	AtY    int
	Hash   string // SHA-256 hex digest of cropped cel dimensions + RGBA pixels; empty if Cel == nil
}

// CompiledFrame is the output of compiling one layered frame.
type CompiledFrame struct {
	Name              string
	DurationMS        int
	Width             int
	Height            int
	Palette           []color.NRGBA
	Layers            []CompiledLayer // back-to-front sorted by ZOrder ascending
	Composite         *image.NRGBA
	ContactViolations []ContactViolation
}

// SequenceFrame defines one frame of a multi-frame animation input to CompileSequence.
type SequenceFrame struct {
	Name       string
	DurationMS int
	Layers     []LayerFrame
}

// UniqueCel represents a deduplicated cropped layer cel ready to be written to disk.
type UniqueCel struct {
	Hash     string
	Filename string // relative slash path inside scene directory, e.g. "cels/cel_<hash>.png"
	Image    *image.NRGBA
}

// CompiledSequence holds a compiled multi-frame pixel animation with deduplicated cels.
type CompiledSequence struct {
	ActionName string
	Loop       bool
	Width      int
	Height     int
	Palette    []color.NRGBA
	LayerNames []string // canonical back-to-front layer order across the sequence
	Contacts   []ContactRule
	Frames     []*CompiledFrame
	UniqueCels map[string]*UniqueCel
	CelOrder   []string // deterministic write order of cel hashes
}

// SceneCelRef is a dezirobroso-pixel-scene-v1 pose layer reference.
type SceneCelRef struct {
	PNG string `json:"png"`
	At  [2]int `json:"at"`
}

// SceneActionFrame is a single timed pose entry inside a SceneAction.
type SceneActionFrame struct {
	Pose       string `json:"pose"`
	DurationMS int    `json:"duration_ms"`
}

// SceneAction is a named animation clip in a dezirobroso-pixel-scene-v1 manifest.
type SceneAction struct {
	Name   string             `json:"name"`
	Loop   bool               `json:"loop"`
	Frames []SceneActionFrame `json:"frames"`
}

// PixelSceneDocument is the serialized JSON schema for dezirobroso-pixel-scene-v1.
type PixelSceneDocument struct {
	Format   string                            `json:"format"`
	Size     [2]int                            `json:"size"`
	Layers   []string                          `json:"layers"`
	Contacts []ContactRule                     `json:"contacts,omitempty"`
	Poses    map[string]map[string]SceneCelRef `json:"poses"`
	Actions  []SceneAction                     `json:"actions"`
}

func normalizeAlphaThreshold(v float64) float64 {
	if v <= 0 {
		return defaultAlphaThreshold
	}
	if v > 1 {
		return 1
	}
	return v
}

func normalizeMaxColors(v int) int {
	if v <= 0 {
		return defaultMaxColors
	}
	return v
}

// CompileFrame downsamples each semantic layer independently via box-coverage sampling,
// applies hard binary alpha, OKLab palette quantization (with optional Bayer dithering),
// optional orphan removal, 1px outline synthesis, L-corner jaggy cleanup, compositing,
// tight cel cropping, and contact rule verification.
func CompileFrame(layers []LayerFrame, opts Options) (*CompiledFrame, error) {
	if opts.TargetWidth < 1 || opts.TargetHeight < 1 {
		return nil, fmt.Errorf("pixelcompile: target dimensions must be positive (got %dx%d)", opts.TargetWidth, opts.TargetHeight)
	}

	sorted := make([]LayerFrame, len(layers))
	copy(sorted, layers)
	seenNames := make(map[string]struct{}, len(sorted))
	for i, lf := range sorted {
		if strings.TrimSpace(lf.Name) == "" {
			return nil, fmt.Errorf("pixelcompile: layer at index %d has an empty name", i)
		}
		if _, dup := seenNames[lf.Name]; dup {
			return nil, fmt.Errorf("pixelcompile: duplicate layer name %q", lf.Name)
		}
		seenNames[lf.Name] = struct{}{}
	}
	slices.SortStableFunc(sorted, func(a, b LayerFrame) int {
		if a.ZOrder < b.ZOrder {
			return -1
		}
		if a.ZOrder > b.ZOrder {
			return 1
		}
		return 0
	})

	alphaThresh := normalizeAlphaThreshold(opts.AlphaThreshold)
	basePalette := opts.Palette
	if len(basePalette) == 0 {
		imgs := make([]*image.NRGBA, 0, len(sorted))
		for _, lf := range sorted {
			if lf.Image != nil {
				imgs = append(imgs, lf.Image)
			}
		}
		basePalette = ExtractPalette(imgs, normalizeMaxColors(opts.MaxColors))
	}
	pal := newOKPalette(basePalette)
	usedPalette := pal.colors()
	usedPaletteSet := make(map[uint32]struct{}, len(usedPalette))
	for _, c := range usedPalette {
		usedPaletteSet[rgbKey(c)] = struct{}{}
	}

	compiledLayers := make([]CompiledLayer, len(sorted))
	composite := image.NewNRGBA(image.Rect(0, 0, opts.TargetWidth, opts.TargetHeight))

	for i, lf := range sorted {
		full := downsampleLayer(lf.Image, opts.TargetWidth, opts.TargetHeight, alphaThresh, pal, opts.DitherStrength, opts.BayerSize)

		if opts.RemoveOrphans {
			removeOrphanPixels(full)
		}

		var outlineColorPtr *color.NRGBA
		if lf.OutlineColor != nil {
			oc := color.NRGBA{R: lf.OutlineColor.R, G: lf.OutlineColor.G, B: lf.OutlineColor.B, A: 255}
			outlineColorPtr = &oc
		} else if opts.AutoOutline {
			var oc color.NRGBA
			if opts.OutlineColor.A > 0 {
				oc = color.NRGBA{R: opts.OutlineColor.R, G: opts.OutlineColor.G, B: opts.OutlineColor.B, A: 255}
			} else {
				oc = pal.darkest()
			}
			outlineColorPtr = &oc
		}

		if outlineColorPtr != nil {
			if added := synthesizeOutline(full, *outlineColorPtr); added {
				k := rgbKey(*outlineColorPtr)
				if _, ok := usedPaletteSet[k]; !ok {
					usedPaletteSet[k] = struct{}{}
					usedPalette = append(usedPalette, *outlineColorPtr)
				}
			}
		}

		if opts.CleanOutline {
			cleanOutlineLPoints(full, outlineColorPtr)
		}

		cel, atX, atY, hash := cropAndHashCel(full)
		compiledLayers[i] = CompiledLayer{
			Name:   lf.Name,
			ZOrder: lf.ZOrder,
			Full:   full,
			Cel:    cel,
			AtX:    atX,
			AtY:    atY,
			Hash:   hash,
		}

		compositeLayerOver(composite, full)
	}

	violations := evaluateContacts(opts.Contacts, compiledLayers)

	return &CompiledFrame{
		Width:             opts.TargetWidth,
		Height:            opts.TargetHeight,
		Palette:           usedPalette,
		Layers:            compiledLayers,
		Composite:         composite,
		ContactViolations: violations,
	}, nil
}

// CompileSequence compiles a multi-frame layered animation with a shared palette,
// deduplicates identical tight-cropped cels by SHA-256 hash, and returns a CompiledSequence
// ready for WritePixelScene.
func CompileSequence(frames []SequenceFrame, opts Options) (*CompiledSequence, error) {
	if len(frames) == 0 {
		return nil, errors.New("pixelcompile: sequence must contain at least one frame")
	}
	if opts.TargetWidth < 1 || opts.TargetHeight < 1 {
		return nil, fmt.Errorf("pixelcompile: target dimensions must be positive (got %dx%d)", opts.TargetWidth, opts.TargetHeight)
	}

	// Build a single shared palette across all frames if the caller did not supply one.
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

	type layerOrderEntry struct {
		name      string
		minZOrder int
		firstSeen int
	}
	layerMeta := make(map[string]*layerOrderEntry)
	seenSeq := 0

	compiledFrames := make([]*CompiledFrame, len(frames))
	uniqueCels := make(map[string]*UniqueCel)
	var celOrder []string
	usedFilenames := make(map[string]string) // filename -> hash

	for i, sf := range frames {
		dur := sf.DurationMS
		if dur <= 0 {
			dur = defaultDurationMS
		}
		if dur > maxDurationMS {
			return nil, fmt.Errorf("pixelcompile: frame %d duration %d exceeds max %d ms", i, dur, maxDurationMS)
		}

		cf, err := CompileFrame(sf.Layers, seqOpts)
		if err != nil {
			return nil, fmt.Errorf("pixelcompile: frame %d: %w", i, err)
		}
		name := strings.TrimSpace(sf.Name)
		if name == "" {
			name = fmt.Sprintf("frame_%03d", i)
		}
		cf.Name = name
		cf.DurationMS = dur
		compiledFrames[i] = cf

		for _, cl := range cf.Layers {
			if entry, exists := layerMeta[cl.Name]; exists {
				if cl.ZOrder < entry.minZOrder {
					entry.minZOrder = cl.ZOrder
				}
			} else {
				layerMeta[cl.Name] = &layerOrderEntry{
					name:      cl.Name,
					minZOrder: cl.ZOrder,
					firstSeen: seenSeq,
				}
				seenSeq++
			}

			if cl.Cel != nil && cl.Hash != "" {
				if _, exists := uniqueCels[cl.Hash]; !exists {
					filename := fmt.Sprintf("cels/cel_%s.png", cl.Hash[:16])
					if prevHash, clash := usedFilenames[filename]; clash && prevHash != cl.Hash {
						filename = fmt.Sprintf("cels/cel_%s.png", cl.Hash)
					}
					usedFilenames[filename] = cl.Hash
					uniqueCels[cl.Hash] = &UniqueCel{
						Hash:     cl.Hash,
						Filename: filename,
						Image:    cl.Cel,
					}
					celOrder = append(celOrder, cl.Hash)
				}
			}
		}
	}

	if len(layerMeta) == 0 {
		return nil, errors.New("pixelcompile: sequence must contain at least one layer")
	}

	entries := make([]*layerOrderEntry, 0, len(layerMeta))
	for _, e := range layerMeta {
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b *layerOrderEntry) int {
		if a.minZOrder != b.minZOrder {
			if a.minZOrder < b.minZOrder {
				return -1
			}
			return 1
		}
		if a.firstSeen < b.firstSeen {
			return -1
		}
		if a.firstSeen > b.firstSeen {
			return 1
		}
		return 0
	})
	layerNames := make([]string, len(entries))
	for i, e := range entries {
		layerNames[i] = e.name
	}

	// Merge effective palette across compiled frames (preserving deterministic order).
	palSeen := make(map[uint32]struct{})
	var mergedPalette []color.NRGBA
	for _, cf := range compiledFrames {
		for _, c := range cf.Palette {
			k := rgbKey(c)
			if _, ok := palSeen[k]; !ok {
				palSeen[k] = struct{}{}
				mergedPalette = append(mergedPalette, c)
			}
		}
	}

	var contacts []ContactRule
	if len(opts.Contacts) > 0 {
		contacts = make([]ContactRule, len(opts.Contacts))
		copy(contacts, opts.Contacts)
	}

	return &CompiledSequence{
		ActionName: "clip",
		Loop:       true,
		Width:      opts.TargetWidth,
		Height:     opts.TargetHeight,
		Palette:    mergedPalette,
		LayerNames: layerNames,
		Contacts:   contacts,
		Frames:     compiledFrames,
		UniqueCels: uniqueCels,
		CelOrder:   celOrder,
	}, nil
}

// WritePixelScene writes deduplicated cropped cel PNGs into outDir/cels/ and emits
// a dezirobroso-pixel-scene-v1 manifest at outDir/scene.json.
func WritePixelScene(seq *CompiledSequence, outDir string) (string, error) {
	if seq == nil {
		return "", errors.New("pixelcompile: compiled sequence is nil")
	}
	if strings.TrimSpace(outDir) == "" {
		return "", errors.New("pixelcompile: output directory is required")
	}
	if len(seq.Frames) == 0 {
		return "", errors.New("pixelcompile: compiled sequence has no frames")
	}
	if len(seq.LayerNames) == 0 {
		return "", errors.New("pixelcompile: compiled sequence has no layers")
	}
	if seq.Width < 1 || seq.Height < 1 {
		return "", fmt.Errorf("pixelcompile: invalid sequence size %dx%d", seq.Width, seq.Height)
	}

	if err := os.MkdirAll(filepath.Join(outDir, "cels"), 0o755); err != nil {
		return "", fmt.Errorf("pixelcompile: create cels directory: %w", err)
	}

	for _, hash := range seq.CelOrder {
		uc := seq.UniqueCels[hash]
		if uc == nil || uc.Image == nil {
			continue
		}
		dstPath := filepath.Join(outDir, filepath.FromSlash(uc.Filename))
		if err := writePNG(dstPath, uc.Image); err != nil {
			return "", fmt.Errorf("pixelcompile: write cel %s: %w", uc.Filename, err)
		}
	}

	poses := make(map[string]map[string]SceneCelRef, len(seq.Frames))
	actionFrames := make([]SceneActionFrame, 0, len(seq.Frames))

	for i, cf := range seq.Frames {
		poseMap := make(map[string]SceneCelRef, len(cf.Layers))
		for _, cl := range cf.Layers {
			if cl.Cel == nil || cl.Hash == "" {
				continue
			}
			uc, ok := seq.UniqueCels[cl.Hash]
			if !ok {
				return "", fmt.Errorf("pixelcompile: missing unique cel for hash %s", cl.Hash)
			}
			poseMap[cl.Name] = SceneCelRef{
				PNG: uc.Filename,
				At:  [2]int{cl.AtX, cl.AtY},
			}
		}

		poseName := strings.TrimSpace(cf.Name)
		if poseName == "" {
			poseName = fmt.Sprintf("frame_%03d", i)
		}
		if existing, dup := poses[poseName]; dup {
			if !poseMapsEqual(existing, poseMap) {
				base := poseName
				for suffix := 1; ; suffix++ {
					candidate := fmt.Sprintf("%s_%d", base, suffix)
					if _, taken := poses[candidate]; !taken {
						poseName = candidate
						break
					}
				}
				poses[poseName] = poseMap
			}
		} else {
			poses[poseName] = poseMap
		}

		dur := cf.DurationMS
		if dur <= 0 {
			dur = defaultDurationMS
		}
		actionFrames = append(actionFrames, SceneActionFrame{
			Pose:       poseName,
			DurationMS: dur,
		})
	}

	actionName := strings.TrimSpace(seq.ActionName)
	if actionName == "" {
		actionName = "clip"
	}

	doc := PixelSceneDocument{
		Format:   PixelSceneFormat,
		Size:     [2]int{seq.Width, seq.Height},
		Layers:   seq.LayerNames,
		Contacts: seq.Contacts,
		Poses:    poses,
		Actions: []SceneAction{
			{
				Name:   actionName,
				Loop:   seq.Loop,
				Frames: actionFrames,
			},
		},
	}

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", fmt.Errorf("pixelcompile: marshal scene manifest: %w", err)
	}
	encoded = append(encoded, '\n')

	scenePath := filepath.Join(outDir, "scene.json")
	if err := os.WriteFile(scenePath, encoded, 0o644); err != nil {
		return "", fmt.Errorf("pixelcompile: write scene.json: %w", err)
	}
	return scenePath, nil
}

func poseMapsEqual(a, b map[string]SceneCelRef) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		if vb, ok := b[k]; !ok || va != vb {
			return false
		}
	}
	return true
}

func writePNG(path string, img *image.NRGBA) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// downsampleLayer performs exact fractional box-coverage downsampling, enforces hard binary alpha,
// and snaps opaque pixels to the perceptual OKLab palette (with optional Bayer dithering).
func downsampleLayer(src *image.NRGBA, dstW, dstH int, alphaThresh float64, pal okPalette, ditherStrength float64, bayerSize int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if src == nil || src.Bounds().Empty() {
		return dst
	}
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)

	for ty := 0; ty < dstH; ty++ {
		sy0 := float64(ty) * scaleY
		sy1 := float64(ty+1) * scaleY
		iy0 := int(math.Floor(sy0))
		iy1 := int(math.Ceil(sy1)) - 1
		if iy0 < 0 {
			iy0 = 0
		}
		if iy1 >= srcH {
			iy1 = srcH - 1
		}

		dstRow := ty * dst.Stride
		for tx := 0; tx < dstW; tx++ {
			sx0 := float64(tx) * scaleX
			sx1 := float64(tx+1) * scaleX
			ix0 := int(math.Floor(sx0))
			ix1 := int(math.Ceil(sx1)) - 1
			if ix0 < 0 {
				ix0 = 0
			}
			if ix1 >= srcW {
				ix1 = srcW - 1
			}

			boxArea := (sx1 - sx0) * (sy1 - sy0)
			if boxArea <= 0 {
				continue
			}

			var covSum, alphaWeightSum float64
			var rLinSum, gLinSum, bLinSum float64

			for iy := iy0; iy <= iy1; iy++ {
				oy := math.Min(float64(iy+1), sy1) - math.Max(float64(iy), sy0)
				if oy <= 0 {
					continue
				}
				srcRow := (sb.Min.Y + iy - src.Rect.Min.Y) * src.Stride
				for ix := ix0; ix <= ix1; ix++ {
					ox := math.Min(float64(ix+1), sx1) - math.Max(float64(ix), sx0)
					if ox <= 0 {
						continue
					}
					off := srcRow + (sb.Min.X+ix-src.Rect.Min.X)*4
					aByte := src.Pix[off+3]
					if aByte == 0 {
						continue
					}
					w := ox * oy
					a := float64(aByte) / 255.0
					wa := w * a
					covSum += wa
					alphaWeightSum += wa
					rLinSum += wa * SRGBToLinear(src.Pix[off])
					gLinSum += wa * SRGBToLinear(src.Pix[off+1])
					bLinSum += wa * SRGBToLinear(src.Pix[off+2])
				}
			}

			if alphaWeightSum <= 0 || covSum/boxArea < alphaThresh {
				continue
			}

			lab := LinearRGBToOKLab(
				rLinSum/alphaWeightSum,
				gLinSum/alphaWeightSum,
				bLinSum/alphaWeightSum,
			)
			if ditherStrength > 0 {
				lab = applyOKLabDither(lab, tx, ty, ditherStrength, bayerSize)
			}
			snapped := pal.nearestLab(lab)
			off := dstRow + tx*4
			dst.Pix[off] = snapped.R
			dst.Pix[off+1] = snapped.G
			dst.Pix[off+2] = snapped.B
			dst.Pix[off+3] = 255
		}
	}
	return dst
}

// removeOrphanPixels clears isolated 1px noise specks (0 opaque neighbors in their 8-neighborhood)
// unless the layer's total opaque area is <= 4 pixels (protecting tiny eyes/highlights).
func removeOrphanPixels(img *image.NRGBA) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	area := 0
	for y := 0; y < h; y++ {
		row := y * img.Stride
		for x := 0; x < w; x++ {
			if img.Pix[row+x*4+3] != 0 {
				area++
			}
		}
	}
	if area <= 4 {
		return
	}

	var toClear []image.Point
	for y := 0; y < h; y++ {
		row := y * img.Stride
		for x := 0; x < w; x++ {
			if img.Pix[row+x*4+3] == 0 {
				continue
			}
			hasNeighbor := false
			for dy := -1; dy <= 1 && !hasNeighbor; dy++ {
				ny := y + dy
				if ny < 0 || ny >= h {
					continue
				}
				nRow := ny * img.Stride
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					nx := x + dx
					if nx < 0 || nx >= w {
						continue
					}
					if img.Pix[nRow+nx*4+3] != 0 {
						hasNeighbor = true
						break
					}
				}
			}
			if !hasNeighbor {
				toClear = append(toClear, image.Pt(x, y))
			}
		}
	}

	for _, pt := range toClear {
		off := pt.Y*img.Stride + pt.X*4
		img.Pix[off] = 0
		img.Pix[off+1] = 0
		img.Pix[off+2] = 0
		img.Pix[off+3] = 0
	}
}

// synthesizeOutline adds a crisp 1px 4-connected exterior outline around opaque pixels.
// Returns true if at least one outline pixel was added.
func synthesizeOutline(img *image.NRGBA, outlineColor color.NRGBA) bool {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	mask := make([]bool, w*h)
	for y := 0; y < h; y++ {
		row := y * img.Stride
		for x := 0; x < w; x++ {
			if img.Pix[row+x*4+3] != 0 {
				mask[y*w+x] = true
			}
		}
	}

	added := false
	for y := 0; y < h; y++ {
		row := y * img.Stride
		for x := 0; x < w; x++ {
			if mask[y*w+x] {
				continue
			}
			adjacent := (x > 0 && mask[y*w+(x-1)]) ||
				(x+1 < w && mask[y*w+(x+1)]) ||
				(y > 0 && mask[(y-1)*w+x]) ||
				(y+1 < h && mask[(y+1)*w+x])
			if adjacent {
				off := row + x*4
				img.Pix[off] = outlineColor.R
				img.Pix[off+1] = outlineColor.G
				img.Pix[off+2] = outlineColor.B
				img.Pix[off+3] = 255
				added = true
			}
		}
	}
	return added
}

type lCornerPattern struct {
	arm1  image.Point
	arm2  image.Point
	outer1 image.Point
	outer2 image.Point
	inner image.Point
}

var lCornerPatterns = [4]lCornerPattern{
	{arm1: image.Pt(0, -1), arm2: image.Pt(1, 0), outer1: image.Pt(0, 1), outer2: image.Pt(-1, 0), inner: image.Pt(1, -1)},   // N & E
	{arm1: image.Pt(1, 0), arm2: image.Pt(0, 1), outer1: image.Pt(-1, 0), outer2: image.Pt(0, -1), inner: image.Pt(1, 1)},   // E & S
	{arm1: image.Pt(0, 1), arm2: image.Pt(-1, 0), outer1: image.Pt(0, -1), outer2: image.Pt(1, 0), inner: image.Pt(-1, 1)},  // S & W
	{arm1: image.Pt(-1, 0), arm2: image.Pt(0, -1), outer1: image.Pt(1, 0), outer2: image.Pt(0, 1), inner: image.Pt(-1, -1)}, // W & N
}

// cleanOutlineLPoints removes L-shaped double-thick "jaggy" corner pixels from 1px contours
// while strictly preserving 8-connectivity of both the contour and overall opaque silhouette.
func cleanOutlineLPoints(img *image.NRGBA, outlineColor *color.NRGBA) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w == 0 || h == 0 {
		return
	}

	pixelAt := func(x, y int) (color.NRGBA, bool) {
		if x < 0 || y < 0 || x >= w || y >= h {
			return color.NRGBA{}, false
		}
		off := y*img.Stride + x*4
		a := img.Pix[off+3]
		if a == 0 {
			return color.NRGBA{}, false
		}
		return color.NRGBA{
			R: img.Pix[off],
			G: img.Pix[off+1],
			B: img.Pix[off+2],
			A: a,
		}, true
	}

	const maxPasses = 4
	for pass := 0; pass < maxPasses; pass++ {
		changed := false
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				cp, ok := pixelAt(x, y)
				if !ok {
					continue
				}
				if outlineColor != nil && cp != *outlineColor {
					continue
				}

				isRemovableL := false
				for _, pat := range lCornerPatterns {
					// Outer two cardinal sides must be transparent.
					if _, o1 := pixelAt(x+pat.outer1.X, y+pat.outer1.Y); o1 {
						continue
					}
					if _, o2 := pixelAt(x+pat.outer2.X, y+pat.outer2.Y); o2 {
						continue
					}
					// Both L-arms must be opaque pixels of the same contour color.
					c1, ok1 := pixelAt(x+pat.arm1.X, y+pat.arm1.Y)
					c2, ok2 := pixelAt(x+pat.arm2.X, y+pat.arm2.Y)
					if !ok1 || !ok2 || c1 != cp || c2 != cp {
						continue
					}
					// Inner corner diagonal must either be empty (pure 1px stroke staircase)
					// or a different color (interior fill enclosed by an 8-connected thick outline).
					// If the inner corner is opaque with the SAME color, this is a solid box corner, not a jaggy.
					cIn, okIn := pixelAt(x+pat.inner.X, y+pat.inner.Y)
					if okIn && cIn == cp {
						continue
					}
					isRemovableL = true
					break
				}
				if !isRemovableL {
					continue
				}

				// Strictly preserve 8-connectivity in the 3x3 neighborhood for both
				// all opaque pixels and same-color contour pixels.
				if !isLocally8Connected(img, x, y, nil) || !isLocally8Connected(img, x, y, &cp) {
					continue
				}

				off := y*img.Stride + x*4
				img.Pix[off] = 0
				img.Pix[off+1] = 0
				img.Pix[off+2] = 0
				img.Pix[off+3] = 0
				changed = true
			}
		}
		if !changed {
			break
		}
	}
}

// isLocally8Connected checks that all opaque pixels (optionally matching matchColor) in the
// 3x3 neighborhood around (cx, cy) excluding (cx, cy) form a single 8-connected component.
func isLocally8Connected(img *image.NRGBA, cx, cy int, matchColor *color.NRGBA) bool {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	var pts [8]image.Point
	n := 0
	for dy := -1; dy <= 1; dy++ {
		ny := cy + dy
		if ny < 0 || ny >= h {
			continue
		}
		row := ny * img.Stride
		for dx := -1; dx <= 1; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			nx := cx + dx
			if nx < 0 || nx >= w {
				continue
			}
			off := row + nx*4
			if img.Pix[off+3] == 0 {
				continue
			}
			if matchColor != nil {
				if img.Pix[off] != matchColor.R || img.Pix[off+1] != matchColor.G || img.Pix[off+2] != matchColor.B || img.Pix[off+3] != matchColor.A {
					continue
				}
			}
			pts[n] = image.Pt(nx, ny)
			n++
		}
	}
	if n == 0 {
		return false
	}
	if n == 1 {
		return true
	}

	var visited [8]bool
	var queue [8]int
	visited[0] = true
	queue[0] = 0
	head, tail := 0, 1
	for head < tail {
		cur := pts[queue[head]]
		head++
		for i := 0; i < n; i++ {
			if visited[i] {
				continue
			}
			dx := cur.X - pts[i].X
			dy := cur.Y - pts[i].Y
			if dx >= -1 && dx <= 1 && dy >= -1 && dy <= 1 {
				visited[i] = true
				queue[tail] = i
				tail++
			}
		}
	}
	return tail == n
}

func cropAndHashCel(full *image.NRGBA) (cel *image.NRGBA, atX, atY int, hash string) {
	w, h := full.Rect.Dx(), full.Rect.Dy()
	minX, minY := w, h
	maxX, maxY := -1, -1
	for y := 0; y < h; y++ {
		row := y * full.Stride
		for x := 0; x < w; x++ {
			if full.Pix[row+x*4+3] != 0 {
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
		return nil, 0, 0, ""
	}

	cw := maxX - minX + 1
	ch := maxY - minY + 1
	cel = image.NewNRGBA(image.Rect(0, 0, cw, ch))
	for y := 0; y < ch; y++ {
		srcOff := (minY+y)*full.Stride + minX*4
		dstOff := y * cel.Stride
		copy(cel.Pix[dstOff:dstOff+cw*4], full.Pix[srcOff:srcOff+cw*4])
	}

	h256 := sha256.New()
	var dimBuf [8]byte
	binary.BigEndian.PutUint32(dimBuf[0:4], uint32(cw))
	binary.BigEndian.PutUint32(dimBuf[4:8], uint32(ch))
	h256.Write(dimBuf[:])
	h256.Write(cel.Pix)
	return cel, minX, minY, hex.EncodeToString(h256.Sum(nil))
}

func compositeLayerOver(dst, src *image.NRGBA) {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	for y := 0; y < h; y++ {
		dRow := y * dst.Stride
		sRow := y * src.Stride
		for x := 0; x < w; x++ {
			sOff := sRow + x*4
			if src.Pix[sOff+3] == 0 {
				continue
			}
			dOff := dRow + x*4
			dst.Pix[dOff] = src.Pix[sOff]
			dst.Pix[dOff+1] = src.Pix[sOff+1]
			dst.Pix[dOff+2] = src.Pix[sOff+2]
			dst.Pix[dOff+3] = 255
		}
	}
}

// evaluateContacts verifies each ContactRule against back-to-front sorted layers:
// Part must touch or overlap Joint (8-neighborhood including overlap) and keep at least
// MinVisible pixels unoccluded by higher-Z layers.
func evaluateContacts(rules []ContactRule, layers []CompiledLayer) []ContactViolation {
	if len(rules) == 0 {
		return nil
	}
	indexByName := make(map[string]int, len(layers))
	for i, cl := range layers {
		indexByName[cl.Name] = i
	}

	var violations []ContactViolation
	for _, rule := range rules {
		if strings.TrimSpace(rule.Part) == "" || strings.TrimSpace(rule.Joint) == "" || rule.Part == rule.Joint || rule.MinVisible < 1 {
			violations = append(violations, ContactViolation{
				Rule:       rule,
				Connected:  false,
				Visible:    0,
				MinVisible: rule.MinVisible,
				Reason:     "contact rule requires two distinct layer names and min_visible >= 1",
			})
			continue
		}
		partIdx, hasPart := indexByName[rule.Part]
		jointIdx, hasJoint := indexByName[rule.Joint]
		if !hasPart || !hasJoint {
			violations = append(violations, ContactViolation{
				Rule:       rule,
				Connected:  false,
				Visible:    0,
				MinVisible: rule.MinVisible,
				Reason:     fmt.Sprintf("missing contact layer (part %q present=%v, joint %q present=%v)", rule.Part, hasPart, rule.Joint, hasJoint),
			})
			continue
		}

		partImg := layers[partIdx].Full
		jointImg := layers[jointIdx].Full
		w, h := partImg.Rect.Dx(), partImg.Rect.Dy()

		connected := false
		visible := 0

		for y := 0; y < h; y++ {
			pRow := y * partImg.Stride
			for x := 0; x < w; x++ {
				if partImg.Pix[pRow+x*4+3] == 0 {
					continue
				}

				if !connected {
					for dy := -1; dy <= 1 && !connected; dy++ {
						ny := y + dy
						if ny < 0 || ny >= h {
							continue
						}
						jRow := ny * jointImg.Stride
						for dx := -1; dx <= 1; dx++ {
							nx := x + dx
							if nx < 0 || nx >= w {
								continue
							}
							if jointImg.Pix[jRow+nx*4+3] != 0 {
								connected = true
								break
							}
						}
					}
				}

				occluded := false
				for k := partIdx + 1; k < len(layers); k++ {
					above := layers[k].Full
					if above.Pix[y*above.Stride+x*4+3] != 0 {
						occluded = true
						break
					}
				}
				if !occluded {
					visible++
				}
			}
		}

		if !connected {
			violations = append(violations, ContactViolation{
				Rule:       rule,
				Connected:  false,
				Visible:    visible,
				MinVisible: rule.MinVisible,
				Reason:     fmt.Sprintf("%s is disconnected from %s", rule.Part, rule.Joint),
			})
		} else if visible < rule.MinVisible {
			violations = append(violations, ContactViolation{
				Rule:       rule,
				Connected:  true,
				Visible:    visible,
				MinVisible: rule.MinVisible,
				Reason:     fmt.Sprintf("%s has only %d visible pixels (min_visible=%d)", rule.Part, visible, rule.MinVisible),
			})
		}
	}
	return violations
}
