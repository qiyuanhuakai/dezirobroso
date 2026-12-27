package pilot

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"
)

// RevealStyle controls how an individual mark is revealed as Progress moves from 0 to 1.
type RevealStyle string

const (
	RevealAuto    RevealStyle = ""
	RevealStroke  RevealStyle = "stroke"  // Arc-length draw (uniform stroke, pressure stroke, hatch lines, dry grains)
	RevealWipe    RevealStyle = "wipe"    // Soft-feathered directional wash across filled shape
	RevealContour RevealStyle = "contour" // Principal-axis sweep for filled lineart ribbons & filled guides
	RevealRadial  RevealStyle = "radial"  // Centroid-outward radial reveal
	RevealFade    RevealStyle = "fade"    // Uniform alpha ramp 0..1
	RevealPop     RevealStyle = "pop"     // Instant at progress > 0
)

// ProgressiveEntry is one draw item in exact bottom-to-top compositing order.
type ProgressiveEntry struct {
	Key          string      // Stable cache key e.g. "r003:face-fill"; empty disables caching
	LayerID      string      // Owning layer ID
	Mark         Mark        // Source mark metadata (for Pressure/Hatch/Dry detection)
	Op           Operation   // Frozen operation to rasterize
	Progress     float64     // [0, 1]; <=0 skipped; >=1 && FadeOut==0 uses exact full draw/cache
	FadeOut      float64     // [0, 1]; default 0 = full opacity, 1 = transparent
	Style        RevealStyle // RevealAuto selects by geometry & stage
	WipeAngleDeg float64     // Optional wipe direction angle in degrees
	AutoAngle    bool        // Compute wipe/contour direction from geometry
	Reverse      bool        // Retract/erase direction
}

// GuideProgress controls the reveal and overlay opacity of one composition guide.
type GuideProgress struct {
	Index    int
	Guide    Guide
	Progress float64 // [0, 1]
	Opacity  float64 // [0, 1]; <=0 skipped completely (guaranteed 0 at t=1.0)
	Color    string  // Default "#91a99e"
}

// ProgressiveFrame describes one frame to composite in strict bottom-to-top order.
type ProgressiveFrame struct {
	Width   int
	Height  int
	Scale   int // 1..MaxRasterExportScale
	Entries []ProgressiveEntry
	Guides  []GuideProgress
	// Layers optionally provides layer-level compositing properties (opacity,
	// blend_mode, blur_radius_px, clip_to_below, texture, group, color_space,
	// color_adjust, effects, mask) keyed by Layer.ID.
	Layers map[string]Layer
	// Groups optionally provides nested LayerGroup definitions.
	Groups []LayerGroup
	// ColorSpace optionally provides document-level working color space ("", "srgb", "linear", "oklab").
	ColorSpace string
}

// ProgressiveFrameFromRevision builds a ProgressiveFrame for all visible non-reference,
// non-alternate layers of rev at uniform progress in [0, 1], preserving layer and group compositing settings.
func ProgressiveFrameFromRevision(rev Revision, scale int, progress float64) ProgressiveFrame {
	if scale == 0 {
		scale = 1
	}
	frame := ProgressiveFrame{
		Width:      rev.Width,
		Height:     rev.Height,
		Scale:      scale,
		Layers:     make(map[string]Layer, len(rev.Layers)),
		Groups:     rev.Groups,
		ColorSpace: rev.Brief.ColorSpace,
	}
	index := 0
	for _, layer := range rev.Layers {
		ops := rev.Frozen[index : index+len(layer.Marks)]
		index += len(layer.Marks)
		if layer.ReferenceOnly || rev.isLayerEffectivelyHidden(layer) {
			continue
		}
		frame.Layers[layer.ID] = layer
		for j, mark := range layer.Marks {
			frame.Entries = append(frame.Entries, ProgressiveEntry{
				Key:      rev.ID + ":" + mark.ID,
				LayerID:  layer.ID,
				Mark:     mark,
				Op:       ops[j],
				Progress: progress,
			})
		}
	}
	return frame
}

// MarkMetrics summarizes document-space geometry for timeline choreography and pacing.
type MarkMetrics struct {
	Bounds      image.Rectangle
	ArcLength   float64
	Area        float64
	AspectRatio float64 // >= 1.0
	MajorAngle  float64 // Degrees [-90, 90]
	SubCount    int     // Hatch lines, dry grains, or contours
}

// StrokeTip describes the instantaneous canvas-space drawing tip position, tangent, and suggested radius.
type StrokeTip struct {
	X, Y       float64 // Canvas-space coordinates (before scale)
	DirX, DirY float64 // Approximate tangent direction (unit vector if known)
	Radius     float64 // Suggested brush radius in canvas px
	Valid      bool
}

const (
	defaultGuideColor   = "#91a99e"
	maxCachedMarkBytes  = 128 << 20
	maxPrefixCacheBytes = 64 << 20
	maxLayerCacheBytes  = 256 << 20
	wipeFeatherRatio    = 0.08
	contourFeatherRatio = 0.03
	radialFeatherRatio  = 0.08
)

type flatContour struct {
	points []point
	cumLen []float64
	length float64
	offset float64
}

type cachedMarkMask struct {
	mask           *image.Alpha16
	r, g, b        uint16
	color          string
	gradient       *Gradient
	pg             *preparedGradient
	opacity        uint16
	blendMode      string
	blurRadius     float32
	texture        *TextureOverlay
	stroke         float32
	strokeCap      string
	strokeJoin     string
	strokeDash     []float32
	fillRule       string
	scale          int
	path           string
	pressureSpans  []PressureSpan
	brushTexture   *BrushTextureSpec
	clipPath       string
	clipPaths      []string
	occlusionPaths []string
	cx, cy         float64
	maxR           float64
	axisX, axisY   float64
	axisMin        float64
	axisMax        float64
}

func (m *cachedMarkMask) matches(op Operation) bool {
	return m != nil && m.color == op.Color && m.gradient.Equal(op.Gradient) &&
		m.opacity == op.opacity() && m.blendMode == op.BlendMode &&
		m.blurRadius == op.BlurRadius && m.texture.Equal(op.Texture) &&
		m.stroke == op.Stroke && m.strokeCap == op.StrokeCap &&
		m.strokeJoin == op.StrokeJoin && slices.Equal(m.strokeDash, op.StrokeDash) &&
		m.fillRule == op.FillRule && m.path == op.Path &&
		slices.Equal(m.pressureSpans, op.PressureSpans) && m.brushTexture.Equal(op.BrushTexture) && m.clipPath == op.ClipPath &&
		slices.Equal(m.clipPaths, op.ClipPaths) && slices.Equal(m.occlusionPaths, op.OcclusionPaths)
}

func (m *cachedMarkMask) isSimpleBlend() bool {
	return m.pg == nil && (m.texture == nil || m.texture.Strength == 0) && isNormalBlend(m.blendMode)
}

type cachedMarkGeom struct {
	path            string
	stroke          float32
	pressureBinding string
	hatchBinding    string
	contours        []flatContour
	totalLen        float64
	pressurePoints  []PressureSample
	pressureCumLen  []float64
	pressureTotal   float64
	hatchLines      []string
}

type entrySig struct {
	key             string
	progress        float64
	fadeOut         float64
	style           RevealStyle
	wipeAngleDeg    float64
	autoAngle       bool
	reverse         bool
	color           string
	gradientKey     string
	opacity         uint16
	blendMode       string
	blurRadius      float32
	textureKey      string
	stroke          float32
	strokeCap       string
	strokeJoin      string
	strokeDashKey   string
	fillRule        string
	path            string
	clipPath        string
	clipPathsKey    string
	occlusionKey    string
	pressureBinding string
	pressureSpans   int
	dryBinding      string
	dryCount        int
	maskKey         string
	colorAdjustKey  string
	effectsKey      string
	imageKey        string
	symbolKey       string
	smudgeKey       string
	patternKey      string
	stampKey        string
	symmetryKey     string
	warpKey         string
	brushTextureKey string
	ribbonKey       string
	artBrushKey     string
	pathBlendKey    string
	bubbleKey       string
	richTextKey     string
}

type prefixCheckpoint struct {
	sigs     []entrySig
	canvas   *image.RGBA64
	lastUsed uint64
}

type layerEffectSig struct {
	layerID        string
	blurRadius     float32
	textureKey     string
	colorAdjustKey string
	effectsKey     string
	maskKey        string
	lineartTintKey string
	symmetryKey    string
	warpKey        string
	colorSpace     string
	scale          int
}

type layerRunSig struct {
	effect      layerEffectSig
	opacity     uint16
	blendMode   string
	clipToBelow bool
	group       string
	entries     []entrySig
}

func (a layerRunSig) equal(b layerRunSig) bool {
	return a.effect == b.effect &&
		a.opacity == b.opacity &&
		a.blendMode == b.blendMode &&
		a.clipToBelow == b.clipToBelow &&
		a.group == b.group &&
		slices.Equal(a.entries, b.entries)
}

type cachedOffscreenLayer struct {
	effect   layerEffectSig
	entries  []entrySig
	buf      *image.RGBA64 // compact Rect = active bounds; nil if empty
	lastUsed uint64
}

type layerPrefixCheckpoint struct {
	runs     []layerRunSig
	canvas   *image.RGBA64
	clipBase *image.RGBA64 // immutable compact clipBase at end of prefix, or nil
	lastUsed uint64
}

// ProgressiveSession owns reusable rasterization buffers and a multi-level cache
// for fast sequential playback and random scrubbing.
type ProgressiveSession struct {
	width            int
	height           int
	scale            int
	pass             rasterPass
	workCanvas       *image.RGBA64
	markMasks        map[string]*cachedMarkMask
	maskBytes        int
	markGeom         map[string]*cachedMarkGeom
	rasterCache      map[string]*image.NRGBA
	checkpoints      []prefixCheckpoint
	prefixBytes      int
	layerCache       map[string]*cachedOffscreenLayer
	layerCacheBytes  int
	layerCheckpoints []layerPrefixCheckpoint
	layerPrefixBytes int
	tick             uint64
}

// NewProgressiveSession creates a reusable progressive renderer for a fixed canvas and scale.
func NewProgressiveSession(width, height, scale int) (*ProgressiveSession, error) {
	if scale == 0 {
		scale = 1
	}
	if !supportedCanvas(width, height) {
		return nil, errors.New("unsupported canvas dimensions")
	}
	if scale < 1 || scale > MaxRasterExportScale || !supportedCanvas(width*scale, height*scale) {
		return nil, fmt.Errorf("E_RESOURCE_LIMIT: raster scale must be 1 to %d and output dimensions at most %d pixels",
			MaxRasterExportScale, MaxCanvasDimension)
	}
	return &ProgressiveSession{
		width:      width,
		height:     height,
		scale:      scale,
		pass:       rasterPass{scale: scale},
		workCanvas: image.NewRGBA64(image.Rect(0, 0, width*scale, height*scale)),
		markMasks:   make(map[string]*cachedMarkMask),
		markGeom:    make(map[string]*cachedMarkGeom),
		rasterCache: make(map[string]*image.NRGBA),
		layerCache:  make(map[string]*cachedOffscreenLayer),
	}, nil
}

// ResetCache clears all cached masks, parsed geometry, clips, layer buffers, and prefix checkpoints.
func (s *ProgressiveSession) ResetCache() {
	clear(s.markMasks)
	s.maskBytes = 0
	clear(s.markGeom)
	clear(s.rasterCache)
	s.checkpoints = nil
	s.prefixBytes = 0
	clear(s.layerCache)
	s.layerCacheBytes = 0
	s.layerCheckpoints = nil
	s.layerPrefixBytes = 0
	clear(s.pass.clips)
	s.pass.clipBytes = 0
	s.tick = 0
}

// RenderProgressive renders a single progressive frame without retaining session state.
func RenderProgressive(ctx context.Context, frame ProgressiveFrame) (*image.NRGBA, error) {
	scale := frame.Scale
	if scale == 0 {
		scale = 1
	}
	session, err := NewProgressiveSession(frame.Width, frame.Height, scale)
	if err != nil {
		return nil, err
	}
	return session.RenderFrame(ctx, frame)
}

// RenderFrame composites frame onto the session canvas and returns straight-alpha NRGBA pixels.
func (s *ProgressiveSession) RenderFrame(ctx context.Context, frame ProgressiveFrame) (*image.NRGBA, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	scale := frame.Scale
	if scale == 0 {
		scale = s.scale
	}
	if frame.Width != s.width || frame.Height != s.height || scale != s.scale {
		return nil, fmt.Errorf("progressive frame (%dx%d@%dx) does not match session (%dx%d@%dx)",
			frame.Width, frame.Height, scale, s.width, s.height, s.scale)
	}

	hasOffscreenLayers := frame.ColorSpace != "" && frame.ColorSpace != ColorSpaceSRGB
	if !hasOffscreenLayers {
		for _, g := range frame.Groups {
			if groupNeedsOffscreen(g) {
				hasOffscreenLayers = true
				break
			}
		}
	}
	if !hasOffscreenLayers {
		for _, layer := range frame.Layers {
			if layer.needsOffscreen() || layer.needsUnderneath() || (layer.ColorSpace != "" && layer.ColorSpace != ColorSpaceSRGB) {
				hasOffscreenLayers = true
				break
			}
		}
	}
	if !hasOffscreenLayers {
		for _, entry := range frame.Entries {
			if entry.Op.BlendMode == BlendErase || effectsNeedUnderneath(entry.Op.Effects) {
				hasOffscreenLayers = true
				break
			}
		}
	}

	canvas := s.workCanvas
	if hasOffscreenLayers {
		if err := s.renderEntriesWithLayers(ctx, canvas, frame); err != nil {
			return nil, err
		}
		for _, g := range frame.Guides {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if err := s.drawGuide(ctx, canvas, g); err != nil {
				return nil, err
			}
		}
		return toStraightAlpha(ctx, canvas)
	}

	sigs := make([]entrySig, len(frame.Entries))
	firstActive := -1
	for i, entry := range frame.Entries {
		sig := makeEntrySig(entry)
		sigs[i] = sig
		if firstActive < 0 {
			if (sig.progress > 0 && sig.progress < 1) || (sig.progress > 0 && sig.fadeOut > 0 && sig.fadeOut < 1) {
				firstActive = i
			}
		}
	}

	startIdx := 0
	if cp := s.matchCheckpoint(sigs); cp != nil {
		copy(canvas.Pix, cp.canvas.Pix)
		startIdx = len(cp.sigs)
		s.tick++
		cp.lastUsed = s.tick
	} else {
		clear(canvas.Pix)
	}

	saveAt := -1
	if firstActive > startIdx {
		saveAt = firstActive
	} else if firstActive < 0 && len(frame.Entries) > startIdx {
		saveAt = len(frame.Entries)
	}
	if saveAt > 0 && !canCheckpoint(sigs[:saveAt]) {
		saveAt = -1
	}

	for i := startIdx; i < len(frame.Entries); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if i == saveAt {
			s.saveCheckpoint(sigs[:i], canvas)
		}
		if err := s.drawEntry(ctx, canvas, frame.Entries[i]); err != nil {
			return nil, err
		}
	}
	if saveAt == len(frame.Entries) && saveAt > startIdx {
		s.saveCheckpoint(sigs[:saveAt], canvas)
	}

	for _, g := range frame.Guides {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := s.drawGuide(ctx, canvas, g); err != nil {
			return nil, err
		}
	}

	return toStraightAlpha(ctx, canvas)
}

func compactRGBA64(src *image.RGBA64, active image.Rectangle) *image.RGBA64 {
	if src == nil {
		return nil
	}
	active = active.Intersect(src.Rect)
	if active.Empty() {
		return nil
	}
	dst := image.NewRGBA64(active)
	rowBytes := active.Dx() * 8
	for y := active.Min.Y; y < active.Max.Y; y++ {
		srcOff := src.PixOffset(active.Min.X, y)
		dstOff := dst.PixOffset(active.Min.X, y)
		copy(dst.Pix[dstOff:dstOff+rowBytes], src.Pix[srcOff:srcOff+rowBytes])
	}
	return dst
}

func cloneRGBA64(src *image.RGBA64) *image.RGBA64 {
	if src == nil {
		return nil
	}
	dst := image.NewRGBA64(src.Rect)
	copy(dst.Pix, src.Pix)
	return dst
}

func (s *ProgressiveSession) putCachedLayer(key string, eff layerEffectSig, entries []entrySig, buf *image.RGBA64) {
	if s.layerCache == nil {
		s.layerCache = make(map[string]*cachedOffscreenLayer)
	}
	newBytes := 0
	if buf != nil {
		newBytes = len(buf.Pix)
	}
	if newBytes > maxLayerCacheBytes {
		return
	}
	if prev := s.layerCache[key]; prev != nil {
		if prev.buf != nil {
			s.layerCacheBytes -= len(prev.buf.Pix)
		}
		delete(s.layerCache, key)
	}
	for len(s.layerCache) > 0 && s.layerCacheBytes+newBytes > maxLayerCacheBytes {
		var oldestKey string
		var oldestTick uint64
		first := true
		for k, v := range s.layerCache {
			if first || v.lastUsed < oldestTick {
				oldestKey, oldestTick, first = k, v.lastUsed, false
			}
		}
		if prev := s.layerCache[oldestKey]; prev != nil && prev.buf != nil {
			s.layerCacheBytes -= len(prev.buf.Pix)
		}
		delete(s.layerCache, oldestKey)
	}
	s.tick++
	s.layerCache[key] = &cachedOffscreenLayer{
		effect:   eff,
		entries:  slices.Clone(entries),
		buf:      buf,
		lastUsed: s.tick,
	}
	s.layerCacheBytes += newBytes
}

func canCheckpointRuns(runs []layerRunSig) bool {
	if len(runs) == 0 {
		return false
	}
	for _, r := range runs {
		for _, sig := range r.entries {
			if sig.key == "" {
				return false
			}
		}
	}
	return true
}

func (s *ProgressiveSession) matchLayerCheckpoint(runs []layerRunSig) *layerPrefixCheckpoint {
	var best *layerPrefixCheckpoint
	bestLen := 0
	for i := range s.layerCheckpoints {
		cp := &s.layerCheckpoints[i]
		n := len(cp.runs)
		if n <= bestLen || n > len(runs) {
			continue
		}
		match := true
		for j := range n {
			if !cp.runs[j].equal(runs[j]) {
				match = false
				break
			}
		}
		if match {
			best = cp
			bestLen = n
		}
	}
	return best
}

func cloneLayerRunSigs(runs []layerRunSig) []layerRunSig {
	out := make([]layerRunSig, len(runs))
	for i, r := range runs {
		r.entries = slices.Clone(r.entries)
		out[i] = r
	}
	return out
}

func (s *ProgressiveSession) saveLayerCheckpoint(runs []layerRunSig, canvas *image.RGBA64, clipBase *image.RGBA64) {
	frameBytes := len(canvas.Pix)
	if frameBytes == 0 || frameBytes > maxPrefixCacheBytes {
		return
	}
	for i := range s.layerCheckpoints {
		cp := &s.layerCheckpoints[i]
		if len(cp.runs) == len(runs) {
			same := true
			for j := range runs {
				if !cp.runs[j].equal(runs[j]) {
					same = false
					break
				}
			}
			if same {
				copy(cp.canvas.Pix, canvas.Pix)
				cp.clipBase = clipBase
				s.tick++
				cp.lastUsed = s.tick
				return
			}
		}
	}
	for len(s.layerCheckpoints) > 0 && s.layerPrefixBytes+frameBytes > maxPrefixCacheBytes {
		oldestIdx := 0
		for i := 1; i < len(s.layerCheckpoints); i++ {
			if s.layerCheckpoints[i].lastUsed < s.layerCheckpoints[oldestIdx].lastUsed {
				oldestIdx = i
			}
		}
		s.layerPrefixBytes -= len(s.layerCheckpoints[oldestIdx].canvas.Pix)
		s.layerCheckpoints = slices.Delete(s.layerCheckpoints, oldestIdx, oldestIdx+1)
	}
	cpCanvas := image.NewRGBA64(canvas.Bounds())
	copy(cpCanvas.Pix, canvas.Pix)
	s.tick++
	s.layerCheckpoints = append(s.layerCheckpoints, layerPrefixCheckpoint{
		runs:     cloneLayerRunSigs(runs),
		canvas:   cpCanvas,
		clipBase: clipBase,
		lastUsed: s.tick,
	})
	s.layerPrefixBytes += frameBytes
}

func (s *ProgressiveSession) renderEntriesWithLayers(ctx context.Context, canvas *image.RGBA64, frame ProgressiveFrame) error {
	groupsByID := indexLayerGroups(frame.Groups)
	useGroups := len(frame.Groups) > 0

	type layerRun struct {
		layerID         string
		cacheKey        string
		start           int
		end             int
		sig             layerRunSig
		hasVisible      bool
		hasPartial      bool
		runHasErase     bool
		needsUnderneath bool
	}
	var runs []layerRun
	seenCounts := make(map[string]int, len(frame.Layers))
	for i, entry := range frame.Entries {
		if len(runs) > 0 && runs[len(runs)-1].layerID == entry.LayerID {
			runs[len(runs)-1].end = i + 1
		} else {
			occ := seenCounts[entry.LayerID]
			seenCounts[entry.LayerID] = occ + 1
			ck := entry.LayerID
			if occ > 0 {
				ck = entry.LayerID + "#" + strconv.Itoa(occ)
			}
			runs = append(runs, layerRun{layerID: entry.LayerID, cacheKey: ck, start: i, end: i + 1})
		}
	}
	lastClipRun := -1
	for i, run := range runs {
		if layer, ok := frame.Layers[run.layerID]; ok && layer.ClipToBelow {
			lastClipRun = i
		}
	}

	runSigs := make([]layerRunSig, len(runs))
	firstActiveRun := -1
	for ri := range runs {
		run := &runs[ri]
		layer := frame.Layers[run.layerID]
		effCS := effectiveColorSpaceForLayer(layer, groupsByID, frame.ColorSpace)
		eff := layerEffectSig{
			layerID:        run.layerID,
			blurRadius:     layer.BlurRadius,
			textureKey:     textureCacheKey(layer.Texture),
			colorAdjustKey: colorAdjustCacheKey(layer.ColorAdjust),
			effectsKey:     effectsCacheKey(layer.Effects),
			maskKey:        maskCacheKey(layer.Mask),
			lineartTintKey: lineartTintCacheKey(layer.LineartTint),
			symmetryKey:    symmetryCacheKey(layer.Symmetry),
			warpKey:        warpCacheKey(layer.Warp),
			colorSpace:     effCS,
			scale:          s.scale,
		}
		run.needsUnderneath = layer.needsUnderneath()
		var visibleSigs []entrySig
		for i := run.start; i < run.end; i++ {
			entry := frame.Entries[i]
			if entry.Op.BlendMode == BlendErase {
				run.runHasErase = true
			}
			if effectsNeedUnderneath(entry.Op.Effects) || entry.Op.Smudge != nil {
				run.needsUnderneath = true
			}
			sig := makeEntrySig(entry)
			if sig.progress <= 0 {
				continue
			}
			run.hasVisible = true
			visibleSigs = append(visibleSigs, sig)
			if (sig.progress > 0 && sig.progress < 1) || (sig.fadeOut > 0 && sig.fadeOut < 1) {
				run.hasPartial = true
			}
		}
		if run.hasPartial && firstActiveRun < 0 {
			firstActiveRun = ri
		}
		run.sig = layerRunSig{
			effect:      eff,
			opacity:     layer.opacity(),
			blendMode:   layer.BlendMode,
			clipToBelow: layer.ClipToBelow,
			group:       layer.Group,
			entries:     visibleSigs,
		}
		runSigs[ri] = run.sig
	}

	startRun := 0
	var topClipBase *image.RGBA64
	if !useGroups {
		if cp := s.matchLayerCheckpoint(runSigs); cp != nil {
			copy(canvas.Pix, cp.canvas.Pix)
			topClipBase = cp.clipBase
			startRun = len(cp.runs)
			s.tick++
			cp.lastUsed = s.tick
		} else {
			clear(canvas.Pix)
		}
	} else {
		clear(canvas.Pix)
	}

	saveRun := -1
	if !useGroups {
		if firstActiveRun > startRun {
			saveRun = firstActiveRun
		} else if firstActiveRun < 0 && len(runs) > startRun {
			saveRun = len(runs)
		}
		if saveRun > 0 && !canCheckpointRuns(runSigs[:saveRun]) {
			saveRun = -1
		}
	}

	type progGroupFrame struct {
		group    LayerGroup
		buf      *image.RGBA64
		clipBase *image.RGBA64
	}
	var groupStack []progGroupFrame
	defer func() {
		for i := range groupStack {
			if groupStack[i].buf != nil {
				putRGBA64(groupStack[i].buf, groupStack[i].buf.Rect)
			}
		}
	}()
	ensureTarget := func() *image.RGBA64 {
		if len(groupStack) == 0 {
			return canvas
		}
		top := &groupStack[len(groupStack)-1]
		if top.buf == nil {
			top.buf = getRGBA64(canvas.Bounds())
		}
		return top.buf
	}
	getClipBase := func() *image.RGBA64 {
		if len(groupStack) == 0 {
			return topClipBase
		}
		return groupStack[len(groupStack)-1].clipBase
	}
	setClipBase := func(cb *image.RGBA64) {
		if len(groupStack) == 0 {
			topClipBase = cb
			return
		}
		groupStack[len(groupStack)-1].clipBase = cb
	}
	snapshotUnderneath := func(stackDepth int) (*image.RGBA64, bool) {
		if stackDepth <= 0 {
			return canvas, false
		}
		hasNonNil := false
		for i := range stackDepth {
			if groupStack[i].buf != nil {
				hasNonNil = true
				break
			}
		}
		if !hasNonNil {
			return canvas, false
		}
		snap := getRGBA64(canvas.Bounds())
		copy(snap.Pix, canvas.Pix)
		for i := range stackDepth {
			if groupStack[i].buf == nil {
				continue
			}
			active := rgba64AlphaBounds(groupStack[i].buf)
			if !active.Empty() {
				g := groupStack[i].group
				groupCS := effectiveColorSpaceForGroup(g.ID, groupsByID, frame.ColorSpace)
				compositeOffscreenLayerInSpace(snap, groupStack[i].buf, active, g.opacity(), g.BlendMode, groupCS, nil)
			}
		}
		return snap, true
	}
	closeGroupsTo := func(targetLen int) error {
		for len(groupStack) > targetLen {
			gf := groupStack[len(groupStack)-1]
			groupStack = groupStack[:len(groupStack)-1]
			if gf.buf == nil {
				continue
			}
			g := gf.group
			active := rgba64AlphaBounds(gf.buf)
			buf := gf.buf
			pooled := true
			if !active.Empty() && g.hasPostProcess() {
				var under *image.RGBA64
				var ownedUnder bool
				if g.needsUnderneath() {
					under, ownedUnder = snapshotUnderneath(len(groupStack))
				}
				var err error
				buf, active, pooled, err = applyBufferPostProcessingWithUnderneath(
					ctx, buf, active, pooled,
					g.BlurRadius, nil, g.ColorAdjust,
					g.LineartTint, g.Symmetry, g.Warp,
					g.Mask, g.Effects, under, frame.Width, frame.Height, s.scale,
				)
				if ownedUnder {
					putRGBA64(under, under.Rect)
				}
				if err != nil {
					if pooled {
						putRGBA64(buf, buf.Rect)
					}
					return fmt.Errorf("group %q: %w", g.ID, err)
				}
			}
			if !active.Empty() {
				groupCS := effectiveColorSpaceForGroup(g.ID, groupsByID, frame.ColorSpace)
				parentTarget := ensureTarget()
				compositeOffscreenLayerInSpace(parentTarget, buf, active, g.opacity(), g.BlendMode, groupCS, nil)
			}
			if pooled {
				putRGBA64(buf, active)
			}
		}
		return nil
	}

	for ri := startRun; ri < len(runs); ri++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if ri == saveRun {
			s.saveLayerCheckpoint(runSigs[:ri], canvas, topClipBase)
		}
		run := runs[ri]
		if !run.hasVisible {
			continue
		}
		layer := frame.Layers[run.layerID]
		if useGroups {
			chain := groupChain(layer.Group, groupsByID)
			lcp := 0
			for lcp < len(groupStack) && lcp < len(chain) && groupStack[lcp].group.ID == chain[lcp] {
				lcp++
			}
			if err := closeGroupsTo(lcp); err != nil {
				return err
			}
			for _, gid := range chain[lcp:] {
				groupStack = append(groupStack, progGroupFrame{group: groupsByID[gid]})
			}
		}

		effCS := effectiveColorSpaceForLayer(layer, groupsByID, frame.ColorSpace)
		needClipCapture := ri < lastClipRun && !layer.ClipToBelow
		if !layer.needsOffscreen() && !run.runHasErase && !needClipCapture {
			target := ensureTarget()
			prevCS := s.pass.colorSpace
			s.pass.colorSpace = effCS
			for i := run.start; i < run.end; i++ {
				if err := ctx.Err(); err != nil {
					s.pass.colorSpace = prevCS
					return err
				}
				var ownedUnder bool
				if effectsNeedUnderneath(frame.Entries[i].Op.Effects) {
					s.pass.underneath, ownedUnder = snapshotUnderneath(len(groupStack))
				}
				err := s.drawEntry(ctx, target, frame.Entries[i])
				if ownedUnder {
					putRGBA64(s.pass.underneath, s.pass.underneath.Rect)
				}
				s.pass.underneath = nil
				if err != nil {
					s.pass.colorSpace = prevCS
					return err
				}
			}
			s.pass.colorSpace = prevCS
			continue
		}

		layerOpacity := layer.opacity()
		cacheable := canCheckpoint(run.sig.entries) && !run.needsUnderneath
		var compact *image.RGBA64
		cacheHit := false
		if cacheable {
			if cached := s.layerCache[run.cacheKey]; cached != nil &&
				cached.effect == run.sig.effect &&
				slices.Equal(cached.entries, run.sig.entries) {
				s.tick++
				cached.lastUsed = s.tick
				compact = cached.buf
				cacheHit = true
			}
		}
		if !cacheHit {
			layerBuf := getRGBA64(canvas.Bounds())
			prevCS := s.pass.colorSpace
			s.pass.colorSpace = effCS
			var under *image.RGBA64
			var ownedUnder bool
			if run.needsUnderneath {
				under, ownedUnder = snapshotUnderneath(len(groupStack))
				s.pass.underneath = under
			}
			for i := run.start; i < run.end; i++ {
				if err := ctx.Err(); err != nil {
					s.pass.colorSpace = prevCS
					s.pass.underneath = nil
					if ownedUnder {
						putRGBA64(under, under.Rect)
					}
					putRGBA64(layerBuf, layerBuf.Rect)
					return err
				}
				if err := s.drawEntry(ctx, layerBuf, frame.Entries[i]); err != nil {
					s.pass.colorSpace = prevCS
					s.pass.underneath = nil
					if ownedUnder {
						putRGBA64(under, under.Rect)
					}
					putRGBA64(layerBuf, layerBuf.Rect)
					return err
				}
			}
			s.pass.colorSpace = prevCS
			s.pass.underneath = nil
			active := rgba64AlphaBounds(layerBuf)
			pooled := true
			if !active.Empty() {
				var err error
				layerBuf, active, pooled, err = applyBufferPostProcessingWithUnderneath(
					ctx, layerBuf, active, pooled,
					layer.BlurRadius, layer.Texture, layer.ColorAdjust,
					layer.LineartTint, layer.Symmetry, layer.Warp,
					layer.Mask, layer.Effects, under, frame.Width, frame.Height, s.scale,
				)
				if err != nil {
					if ownedUnder {
						putRGBA64(under, under.Rect)
					}
					if pooled {
						putRGBA64(layerBuf, layerBuf.Rect)
					}
					return err
				}
			}
			if ownedUnder {
				putRGBA64(under, under.Rect)
			}
			if !active.Empty() {
				if cacheable || (needClipCapture && !layer.ClipToBelow && layerOpacity > 0) {
					compact = compactRGBA64(layerBuf, active)
				} else {
					target := ensureTarget()
					if layer.ClipToBelow {
						if cb := getClipBase(); cb != nil {
							compositeOffscreenLayerInSpace(target, layerBuf, active, layerOpacity, layer.BlendMode, effCS, cb)
						}
					} else {
						compositeOffscreenLayerInSpace(target, layerBuf, active, layerOpacity, layer.BlendMode, effCS, nil)
					}
					if pooled {
						putRGBA64(layerBuf, active)
					}
					continue
				}
			}
			if pooled {
				putRGBA64(layerBuf, active)
			}
			if cacheable {
				s.putCachedLayer(run.cacheKey, run.sig.effect, run.sig.entries, compact)
			}
		}
		if compact == nil {
			continue
		}
		target := ensureTarget()
		if layer.ClipToBelow {
			if cb := getClipBase(); cb != nil {
				compositeOffscreenLayerInSpace(target, compact, compact.Rect, layerOpacity, layer.BlendMode, effCS, cb)
			}
		} else {
			compositeOffscreenLayerInSpace(target, compact, compact.Rect, layerOpacity, layer.BlendMode, effCS, nil)
			if needClipCapture && layerOpacity > 0 {
				if layerOpacity < 65535 {
					scaled := cloneRGBA64(compact)
					applyLayerOpacityRGBA64In(scaled, scaled.Rect, layerOpacity)
					setClipBase(scaled)
				} else {
					setClipBase(compact)
				}
			}
		}
	}
	if err := closeGroupsTo(0); err != nil {
		return err
	}
	if !useGroups && saveRun == len(runs) && saveRun > startRun {
		s.saveLayerCheckpoint(runSigs[:saveRun], canvas, topClipBase)
	}
	return ctx.Err()
}

func strokeDashCacheKey(dash []float32) string {
	if len(dash) == 0 {
		return ""
	}
	var b strings.Builder
	for i, v := range dash {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(v), 'g', -1, 32))
	}
	return b.String()
}

func maskCacheKey(m *AlphaMask) string {
	if m == nil {
		return ""
	}
	var b []byte
	b = fmt.Appendf(b, "%s:%.6g,%.6g:%.6g,%.6g:%.6g:%s:%s:%.6g:%t",
		m.Kind, m.Start[0], m.Start[1], m.End[0], m.End[1], m.Radius, m.Shape, m.Path, m.Feather, m.Invert)
	for _, s := range m.Stops {
		b = fmt.Appendf(b, "|%.6g:%.6g", s.Offset, s.Alpha)
	}
	return string(b)
}

func colorAdjustCacheKey(c *ColorAdjust) string {
	if c.IsZero() {
		return ""
	}
	var b []byte
	b = fmt.Appendf(b, "%.6g,%.6g,%.6g,%.6g,%.6g|%.6g:%s",
		c.HueShift, c.Saturation, c.Lightness, c.Contrast, c.Temperature,
		c.GradientMapStrength, c.GradientMapSpace)
	for _, s := range c.GradientMap {
		b = fmt.Appendf(b, "|%.6g:%s:%d", s.Offset, s.Color, s.opacity())
	}
	if !c.Levels.IsZero() {
		ib, iw, g, ob, ow := c.Levels.effective()
		b = fmt.Appendf(b, "|L:%.6g,%.6g,%.6g,%.6g,%.6g", ib, iw, g, ob, ow)
	}
	if !c.Curves.IsZero() {
		appendPts := func(tag string, pts []CurvePoint) {
			if len(pts) == 0 {
				return
			}
			b = fmt.Appendf(b, "|%s:", tag)
			for _, pt := range pts {
				b = fmt.Appendf(b, "%.6g,%.6g;", pt.X, pt.Y)
			}
		}
		appendPts("M", c.Curves.Master)
		appendPts("R", c.Curves.Red)
		appendPts("G", c.Curves.Green)
		appendPts("B", c.Curves.Blue)
	}
	if !c.ColorBalance.IsZero() {
		cb := c.ColorBalance
		b = fmt.Appendf(b, "|CB:%.6g,%.6g,%.6g;%.6g,%.6g,%.6g;%.6g,%.6g,%.6g;%t",
			cb.Shadows[0], cb.Shadows[1], cb.Shadows[2],
			cb.Midtones[0], cb.Midtones[1], cb.Midtones[2],
			cb.Highlights[0], cb.Highlights[1], cb.Highlights[2],
			cb.preserveLuma())
	}
	for _, r := range c.SelectiveColor {
		b = fmt.Appendf(b, "|SC:%s:%.6g,%.6g,%.6g,%.6g,%.6g,%.6g,%.6g,%.6g",
			r.Target, r.HueCenter, r.HueRange, r.HueShift, r.Saturation, r.Lightness, r.Cyan, r.Magenta, r.Yellow)
	}
	if !c.LUT3D.IsZero() {
		b = fmt.Appendf(b, "|LUT:%s:%d:%.6g", c.LUT3D.File, len(c.LUT3D.InlineCube), c.LUT3D.effectiveStrength())
	}
	return string(b)
}

func effectsCacheKey(effects []LayerEffect) string {
	if len(effects) == 0 {
		return ""
	}
	var b []byte
	for i, e := range effects {
		if i > 0 {
			b = append(b, ';')
		}
		cx, cy := math.NaN(), math.NaN()
		if e.CenterX != nil {
			cx = *e.CenterX
		}
		if e.CenterY != nil {
			cy = *e.CenterY
		}
		b = fmt.Appendf(b, "%s:%s:%d:%.6g,%.6g:%.6g:%.6g:%.6g:%.6g:%.6g,%.6g:%s:%.6g:%d:%.6g:%d:%.6g:%t",
			e.Kind, e.Color, e.opacity(), e.OffsetX, e.OffsetY, e.BlurRadius, e.Spread,
			e.Threshold, e.Angle, cx, cy, e.Mode, e.Strength,
			e.Sides, e.HighlightGain, e.Seed, e.Decay, e.Invert)
	}
	return string(b)
}

func lineartTintCacheKey(s *LineartTintSpec) string {
	if s.IsZero() {
		return ""
	}
	return fmt.Sprintf("%.6g,%.6g,%.6g,%.6g,%.6g", s.Radius, s.Darken, s.SaturationBoost, s.HueShift, s.Strength)
}

func symmetryCacheKey(s *SymmetrySpec) string {
	if s == nil {
		return ""
	}
	ax, ay := math.NaN(), math.NaN()
	if s.AxisX != nil {
		ax = *s.AxisX
	}
	if s.AxisY != nil {
		ay = *s.AxisY
	}
	return fmt.Sprintf("%s:%.6g,%.6g:%.6g:%d", s.Kind, ax, ay, s.Angle, s.Folds)
}

func warpCacheKey(w *WarpSpec) string {
	if w == nil {
		return ""
	}
	var b []byte
	b = fmt.Appendf(b, "%s:%dx%d", w.Kind, w.Cols, w.Rows)
	if w.SrcRect != nil {
		b = fmt.Appendf(b, ":%.6g,%.6g,%.6g,%.6g", w.SrcRect[0], w.SrcRect[1], w.SrcRect[2], w.SrcRect[3])
	}
	for _, pt := range w.DstQuad {
		b = fmt.Appendf(b, "|%.6g,%.6g", pt[0], pt[1])
	}
	for _, pt := range w.Points {
		b = fmt.Appendf(b, ";%.6g,%.6g", pt[0], pt[1])
	}
	return string(b)
}

func smudgeCacheKey(s *SmudgeBrush) string {
	if s == nil {
		return ""
	}
	var b []byte
	b = fmt.Appendf(b, "%s:%.6g:%.6g:%.6g:%.6g:%.6g", s.Path, s.Radius, s.Strength, s.Spacing, s.Hardness, s.Charge)
	for _, w := range s.PressureWidth {
		b = fmt.Appendf(b, ",%.6g", w)
	}
	return string(b)
}

func patternCacheKey(p *PatternFill, ops []Operation) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%s:%.6g,%.6g:%.6g:%.6g:%.6g,%.6g:%s:%s:%.6g:%.6g,%.6g,%.6g,%.6g:%s:%s:%d",
		p.Kind, p.TileWidth, p.TileHeight, p.Scale, p.Angle, p.OffsetX, p.OffsetY,
		p.Foreground, p.Background, p.Density, p.RampStart, p.RampEnd, p.RampSpan, p.RampAngle,
		p.SymbolID, rasterImageCacheKey(p.Image), len(ops))
}

func brushTextureCacheKey(b *BrushTextureSpec) string {
	if b == nil {
		return ""
	}
	return fmt.Sprintf("%s:%.6g:%.6g:%d:%.6g:%d", b.Kind, b.GrainScale, b.ToothStrength, b.BristleCount, b.StreakFade, b.Seed)
}

func ribbonCacheKey(r *RibbonBrush, fillPath, outPath string) string {
	if r == nil {
		return ""
	}
	return fmt.Sprintf("%.6g:%.6g:%s:%s:%s:%t:%d:%d", r.Width, r.OutlineWidth, r.OutlineColor, r.OutlineCap, r.OutlineJoin, r.DoubleLine, len(fillPath), len(outPath))
}

func artBrushCacheKey(a *ArtBrushSpec, ops []Operation) string {
	if a == nil {
		return ""
	}
	return fmt.Sprintf("%s:%s:%.6g:%t:%d", a.SymbolID, a.Mode, a.Width, a.FlipNormal, len(ops))
}

func pathBlendCacheKey(b *PathBlendSpec, steps []Operation) string {
	if b == nil {
		return ""
	}
	return fmt.Sprintf("%d:%s:%s:%s:%.6g:%.6g:%d", b.Steps, b.ColorStart, b.ColorEnd, b.ColorSpace, b.StrokeStart, b.StrokeEnd, len(steps))
}

func bubbleCacheKey(b *SpeechBubbleSpec, path string) string {
	if b == nil {
		return ""
	}
	return fmt.Sprintf("%s:%s:%s:%.6g:%d", b.Kind, b.FillColor, b.OutlineColor, b.OutlineWidth, len(path))
}

func richTextCacheKey(t *TextSpec, spans []CompiledTextSpan) string {
	if t == nil || (len(spans) == 0 && t.OutlineWidth == 0 && t.OutlineColor == "") {
		return ""
	}
	return fmt.Sprintf("%s:%.6g:%.6g:%d", t.OutlineColor, t.OutlineWidth, t.SkewX, len(spans))
}

func stampCacheKey(ops []Operation, img *RasterImageSpec) string {
	if len(ops) == 0 && img == nil {
		return ""
	}
	return fmt.Sprintf("%d:%s", len(ops), rasterImageCacheKey(img))
}

func rasterImageCacheKey(img *RasterImageSpec) string {
	if img == nil {
		return ""
	}
	return fmt.Sprintf("%.6g,%.6g,%.6g,%.6g,%.6g:%s:%d",
		img.X, img.Y, img.Width, img.Height, img.Angle, img.Filter, len(img.DataBase64))
}

func symbolCacheKey(s *SymbolStamp) string {
	if s == nil {
		return ""
	}
	var b []byte
	b = fmt.Appendf(b, "%s:%d", s.SymbolID, len(s.Instances))
	for _, inst := range s.Instances {
		b = fmt.Appendf(b, "|%.6g,%.6g,%.6g,%.6g,%.6g,%d,%s",
			inst.X, inst.Y, inst.scaleX(), inst.scaleY(), inst.Angle, inst.opacity(), inst.Tint)
	}
	return string(b)
}

func makeEntrySig(entry ProgressiveEntry) entrySig {
	p := clamp01(entry.Progress)
	fade := clamp01(entry.FadeOut)
	if p <= 0 || fade >= 1 || entry.Op.opacity() == 0 {
		return entrySig{key: entry.Key, progress: 0}
	}
	sig := entrySig{
		key:             entry.Key,
		progress:        p,
		color:           entry.Op.Color,
		gradientKey:     gradientCacheKey(entry.Op.Gradient),
		opacity:         entry.Op.opacity(),
		blendMode:       entry.Op.BlendMode,
		blurRadius:      entry.Op.BlurRadius,
		textureKey:      textureCacheKey(entry.Op.Texture),
		stroke:          entry.Op.Stroke,
		strokeCap:       entry.Op.StrokeCap,
		strokeJoin:      entry.Op.StrokeJoin,
		strokeDashKey:   strokeDashCacheKey(entry.Op.StrokeDash),
		fillRule:        entry.Op.FillRule,
		path:            entry.Op.Path,
		clipPath:        entry.Op.ClipPath,
		clipPathsKey:    strings.Join(entry.Op.ClipPaths, "\x00"),
		occlusionKey:    strings.Join(entry.Op.OcclusionPaths, "\x00"),
		pressureBinding: entry.Op.PressureBinding,
		pressureSpans:   len(entry.Op.PressureSpans),
		dryBinding:      entry.Op.DryBinding,
		dryCount:        len(entry.Op.DryGrains),
		maskKey:         maskCacheKey(entry.Op.Mask),
		colorAdjustKey:  colorAdjustCacheKey(entry.Op.ColorAdjust),
		effectsKey:      effectsCacheKey(entry.Op.Effects),
		imageKey:        rasterImageCacheKey(entry.Op.Image),
		symbolKey:       symbolCacheKey(entry.Op.Symbol),
		smudgeKey:       smudgeCacheKey(entry.Op.Smudge),
		patternKey:      patternCacheKey(entry.Op.Pattern, entry.Op.PatternOps),
		stampKey:        stampCacheKey(entry.Op.StampOps, entry.Op.StampImage),
		symmetryKey:     symmetryCacheKey(entry.Op.Symmetry),
		warpKey:         warpCacheKey(entry.Op.Warp),
		brushTextureKey: brushTextureCacheKey(entry.Op.BrushTexture),
		ribbonKey:       ribbonCacheKey(entry.Op.Ribbon, entry.Op.RibbonFillPath, entry.Op.RibbonOutlinePath),
		artBrushKey:     artBrushCacheKey(entry.Op.ArtBrush, entry.Op.ArtBrushOps),
		pathBlendKey:    pathBlendCacheKey(entry.Op.PathBlend, entry.Op.BlendSteps),
		bubbleKey:       bubbleCacheKey(entry.Op.Bubble, entry.Op.BubblePath),
		richTextKey:     richTextCacheKey(entry.Op.Text, entry.Op.TextSpans),
	}
	if p >= 1 && fade == 0 {
		sig.progress = 1
		return sig
	}
	sig.fadeOut = fade
	sig.style = entry.Style
	sig.wipeAngleDeg = sanitizeFloat(entry.WipeAngleDeg)
	sig.autoAngle = entry.AutoAngle
	sig.reverse = entry.Reverse
	return sig
}

func canCheckpoint(sigs []entrySig) bool {
	if len(sigs) == 0 {
		return false
	}
	for _, sig := range sigs {
		if sig.key == "" {
			return false
		}
	}
	return true
}

func (s *ProgressiveSession) matchCheckpoint(sigs []entrySig) *prefixCheckpoint {
	var best *prefixCheckpoint
	bestLen := 0
	for i := range s.checkpoints {
		cp := &s.checkpoints[i]
		n := len(cp.sigs)
		if n <= bestLen || n > len(sigs) {
			continue
		}
		match := true
		for j := range n {
			if cp.sigs[j].key == "" || cp.sigs[j] != sigs[j] {
				match = false
				break
			}
		}
		if match {
			best = cp
			bestLen = n
		}
	}
	return best
}

func (s *ProgressiveSession) saveCheckpoint(sigs []entrySig, canvas *image.RGBA64) {
	frameBytes := len(canvas.Pix)
	if frameBytes == 0 || frameBytes > maxPrefixCacheBytes {
		return
	}
	for i := range s.checkpoints {
		if slices.Equal(s.checkpoints[i].sigs, sigs) {
			copy(s.checkpoints[i].canvas.Pix, canvas.Pix)
			s.tick++
			s.checkpoints[i].lastUsed = s.tick
			return
		}
	}
	for len(s.checkpoints) > 0 && s.prefixBytes+frameBytes > maxPrefixCacheBytes {
		oldestIdx := 0
		for i := 1; i < len(s.checkpoints); i++ {
			if s.checkpoints[i].lastUsed < s.checkpoints[oldestIdx].lastUsed {
				oldestIdx = i
			}
		}
		s.prefixBytes -= len(s.checkpoints[oldestIdx].canvas.Pix)
		s.checkpoints = slices.Delete(s.checkpoints, oldestIdx, oldestIdx+1)
	}
	cpCanvas := image.NewRGBA64(canvas.Bounds())
	copy(cpCanvas.Pix, canvas.Pix)
	s.tick++
	s.checkpoints = append(s.checkpoints, prefixCheckpoint{
		sigs:     slices.Clone(sigs),
		canvas:   cpCanvas,
		lastUsed: s.tick,
	})
	s.prefixBytes += frameBytes
}

func (s *ProgressiveSession) drawEntry(ctx context.Context, dst *image.RGBA64, entry ProgressiveEntry) error {
	p := clamp01(entry.Progress)
	fade := clamp01(entry.FadeOut)
	if p <= 0 || fade >= 1 || entry.Op.opacity() == 0 {
		return nil
	}
	alphaScale := 1 - fade

	// Smudge operations drag live pixels progressively up to p (t=1.0 is exact 0-diff).
	if entry.Op.Smudge != nil {
		clip, err := s.pass.operationClip(ctx, dst.Bounds().Size(), entry.Op)
		if err != nil {
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		opMod := entry.Op.opacity()
		if alphaScale < 1 {
			opMod = mul16(opMod, scaleQ16(alphaScale))
		}
		prog := p
		if entry.Style == RevealPop {
			prog = 1.0
		}
		if err := s.pass.drawSmudgeOperation(ctx, dst, clip, entry.Op, opMod, prog, s.scale); err != nil {
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		return ctx.Err()
	}

	// DryBrush operations render directly grain-by-grain so t=1.0 is bit-for-bit exact.
	if entry.Op.isDryStamp() {
		return s.drawDryEntry(ctx, dst, entry, p, alphaScale)
	}

	// Plain embedded raster Image marks (e.g. imported Inochi2D .inp layers) use a cached
	// decoded bitmap and smooth directional feathered brush wipe during partial progress.
	if entry.Op.Image != nil && entry.Op.ClipPath == "" && len(entry.Op.ClipPaths) == 0 && len(entry.Op.OcclusionPaths) == 0 &&
		entry.Op.BlurRadius == 0 && entry.Op.Mask == nil && entry.Op.ColorAdjust.IsZero() &&
		len(entry.Op.Effects) == 0 && entry.Op.Symmetry == nil && entry.Op.Warp == nil {
		return s.drawRasterEntry(ctx, dst, entry, p, alphaScale)
	}

	// Operations with mark-level post-processing (Symmetry/Warp/Mask/ColorAdjust/Effects),
	// Pattern fills, AlongStroke gradients, embedded raster images, symbols, or non-sRGB
	// color space route through drawOperation so t=1.0 is guaranteed 0-pixel-diff against RenderAtScale.
	useDirectOp := entry.Op.Image != nil || entry.Op.Symbol != nil || entry.Op.Mask != nil ||
		!entry.Op.ColorAdjust.IsZero() || len(entry.Op.Effects) > 0 ||
		entry.Op.Pattern != nil || entry.Op.Symmetry != nil || entry.Op.Warp != nil ||
		entry.Op.isCompositeVector() ||
		(entry.Op.Gradient != nil && entry.Op.Gradient.AlongStroke) ||
		(s.pass.colorSpace != "" && s.pass.colorSpace != ColorSpaceSRGB)
	if entry.Op.BrushTexture != nil && p >= 1 && fade == 0 {
		if err := s.pass.drawOperation(ctx, dst, entry.Op); err != nil {
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		return ctx.Err()
	}
	if useDirectOp {
		if p >= 1 && fade == 0 {
			if err := s.pass.drawOperation(ctx, dst, entry.Op); err != nil {
				return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
			}
			return ctx.Err()
		}
		tmp := getRGBA64(dst.Bounds())
		tmpOp := entry.Op
		tmpOp.BlendMode = ""
		prevCS := s.pass.colorSpace
		s.pass.colorSpace = ""
		err := s.pass.drawOperation(ctx, tmp, tmpOp)
		s.pass.colorSpace = prevCS
		if err != nil {
			putRGBA64(tmp, tmp.Rect)
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		active := rgba64AlphaBounds(tmp)
		if !active.Empty() {
			mod := alphaScale
			if p < 1 && entry.Style != RevealPop {
				mod *= p
			}
			compositeOffscreenLayerInSpace(dst, tmp, active, scaleQ16(mod), entry.Op.BlendMode, prevCS, nil)
		}
		putRGBA64(tmp, active)
		return ctx.Err()
	}

	// Full completion with zero fade uses exact cached compact mask (bit-for-bit identical to drawOperation).
	if p >= 1 && fade == 0 {
		mask, err := s.markMask(ctx, entry.Key, entry.Op)
		if err != nil {
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		blendMaskFull(dst, mask)
		return nil
	}

	// Completed geometry that is only fading out reuses the full cached mask.
	if p >= 1 {
		mask, err := s.markMask(ctx, entry.Key, entry.Op)
		if err != nil {
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		blendMaskScaled(dst, mask, scaleQ16(alphaScale))
		return nil
	}

	// Partial progress 0 < p < 1: dispatch by primitive type and reveal style.
	if entry.Style == RevealPop {
		mask, err := s.markMask(ctx, entry.Key, entry.Op)
		if err != nil {
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		blendMaskScaled(dst, mask, scaleQ16(alphaScale))
		return nil
	}
	if entry.Style == RevealFade {
		mask, err := s.markMask(ctx, entry.Key, entry.Op)
		if err != nil {
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		blendMaskScaled(dst, mask, scaleQ16(p*alphaScale))
		return nil
	}

	// Explicit geometric stroke primitives.
	useStroke := entry.Style == RevealAuto || entry.Style == RevealStroke
	if useStroke {
		if entry.Mark.Hatch != nil && entry.Mark.OverridePath == "" && len(entry.Op.HatchSlots) > 0 {
			return s.drawPartialHatch(ctx, dst, entry, p, alphaScale)
		}
		if entry.Mark.Pressure != nil && entry.Mark.OverridePath == "" && entry.Mark.Pressure.Available() {
			return s.drawPartialPressure(ctx, dst, entry, p, alphaScale)
		}
		if entry.Op.Stroke > 0 {
			return s.drawPartialStroke(ctx, dst, entry.Key, entry.Op, p, alphaScale, entry.Reverse)
		}
	}

	// Filled vector paths, shapes, shadows, highlights, overrides, or explicit wipe/contour/radial styles.
	mask, err := s.markMask(ctx, entry.Key, entry.Op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
	}
	style := entry.Style
	if style == RevealAuto || style == RevealStroke {
		if entry.Mark.Stage == Lineart {
			style = RevealContour
		} else {
			style = RevealWipe
		}
	}
	return blendMaskModulated(ctx, dst, mask, p, alphaScale, style, entry.WipeAngleDeg, entry.AutoAngle, entry.Reverse)
}

func (s *ProgressiveSession) cachedRasterImage(entryKey string, spec *RasterImageSpec) (*image.NRGBA, error) {
	if spec == nil {
		return nil, errors.New("raster image spec is nil")
	}
	cacheKey := entryKey
	if cacheKey == "" {
		cacheKey = rasterImageCacheKey(spec)
	}
	if src, ok := s.rasterCache[cacheKey]; ok {
		return src, nil
	}
	src, err := spec.Decode()
	if err != nil {
		return nil, err
	}
	if s.rasterCache == nil {
		s.rasterCache = make(map[string]*image.NRGBA)
	}
	s.rasterCache[cacheKey] = src
	return src, nil
}

func resolveRasterWipeDir(spec *RasterImageSpec, wipeAngleDeg float64, autoAngle, reverse bool) (dx, dy float64) {
	if autoAngle && sanitizeFloat(wipeAngleDeg) == 0 {
		// Tall layers sweep top-to-bottom (90°); wide layers sweep left-to-right (0°).
		if spec.Height >= spec.Width*0.85 {
			dx, dy = 0, 1
		} else {
			dx, dy = 1, 0
		}
	} else {
		rad := sanitizeFloat(wipeAngleDeg) * math.Pi / 180.0
		dx, dy = math.Cos(rad), math.Sin(rad)
	}
	if reverse {
		dx, dy = -dx, -dy
	}
	return dx, dy
}

func (s *ProgressiveSession) drawRasterEntry(ctx context.Context, dst *image.RGBA64, entry ProgressiveEntry, p, alphaScale float64) error {
	spec := entry.Op.Image
	src, err := s.cachedRasterImage(entry.Key, spec)
	if err != nil {
		return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	opacity := entry.Op.opacity()
	useWipe := p < 1 && entry.Style != RevealFade && entry.Style != RevealPop
	if p >= 1 || entry.Style == RevealPop {
		opacity = mul16(opacity, scaleQ16(alphaScale))
	} else if entry.Style == RevealFade {
		opacity = mul16(opacity, scaleQ16(p*alphaScale))
	} else {
		opacity = mul16(opacity, scaleQ16(alphaScale))
	}
	if opacity == 0 {
		return nil
	}

	sc := float64(max(1, s.scale))
	dw := spec.Width * sc
	dh := spec.Height * sc
	cx := (spec.X + spec.Width*0.5) * sc
	cy := (spec.Y + spec.Height*0.5) * sc
	sin, cos := math.Sincos(spec.Angle * math.Pi / 180.0)
	hw, hh := dw*0.5, dh*0.5
	extX := math.Abs(hw*cos) + math.Abs(hh*sin)
	extY := math.Abs(hw*sin) + math.Abs(hh*cos)

	area := image.Rect(
		int(math.Floor(cx-extX)),
		int(math.Floor(cy-extY)),
		int(math.Ceil(cx+extX)),
		int(math.Ceil(cy+extY)),
	).Intersect(dst.Bounds())
	if area.Empty() {
		return nil
	}

	var wdx, wdy, minProj, spanProj, feather float64
	if useWipe {
		wdx, wdy = resolveRasterWipeDir(spec, entry.WipeAngleDeg, entry.AutoAngle, entry.Reverse)
		// Compute projected span over the placed box corners (in viewport px).
		corners := [4][2]float64{
			{cx - extX, cy - extY},
			{cx + extX, cy - extY},
			{cx - extX, cy + extY},
			{cx + extX, cy + extY},
		}
		minProj, maxProj := math.Inf(1), math.Inf(-1)
		for _, c := range corners {
			pr := c[0]*wdx + c[1]*wdy
			if pr < minProj {
				minProj = pr
			}
			if pr > maxProj {
				maxProj = pr
			}
		}
		spanProj = maxProj - minProj
		feather = max(6.0, spanProj*0.14)
	}

	_ = wdx
	_ = wdy
	_ = minProj
	_ = spanProj
	_ = feather
	srcW := src.Rect.Dx()
	srcH := src.Rect.Dy()
	srcWF := float64(srcW)
	srcHF := float64(srcH)
	invDW := srcWF / dw
	invDH := srcHF / dh
	nearest := spec.Filter == ImageFilterNearest
	mode := entry.Op.BlendMode
	colorSpace := s.pass.colorSpace
	var strokeField *rasterStrokeField
	var strokeFeather float32 = 0.065
	if useWipe {
		rMode := resolveRasterStrokeMode(entry.Style, entry.Mark.Stage)
		strokeField = getRasterStrokeFieldCached(spec, src, rMode)
		if rMode == rasterStrokeContour {
			strokeFeather = 0.038
		}
	}

	parallelRows(area.Min.Y, area.Max.Y, area.Dx()*4, func(y0, y1 int) {
		for py := y0; py < y1; py++ {
			fpy := float64(py) + 0.5
			dy := fpy - cy
			for px := area.Min.X; px < area.Max.X; px++ {
				fpx := float64(px) + 0.5
				dx := fpx - cx
				lx := dx*cos + dy*sin
				ly := -dx*sin + dy*cos
				u := (lx + hw) * invDW
				v := (ly + hh) * invDH
				if u < 0 || u >= srcWF || v < 0 || v >= srcHF {
					continue
				}
				var wipeMul uint16 = 65535
				if useWipe && strokeField != nil {
					tCell := strokeField.sampleTime(u/srcWF, v/srcHF)
					pf := float32(p)
					if tCell >= pf {
						continue
					}
					if diff := pf - tCell; diff < strokeFeather {
						t := float64(diff / strokeFeather)
						sVal := t * t * (3 - 2*t)
						wipeMul = clampU16Float(sVal * 65535.0)
						if wipeMul == 0 {
							continue
						}
					}
				}
				var r16, g16, b16, a16 uint16
				if nearest {
					sx := min(srcW-1, max(0, int(math.Floor(u))))
					sy := min(srcH-1, max(0, int(math.Floor(v))))
					off := src.PixOffset(src.Rect.Min.X+sx, src.Rect.Min.Y+sy)
					p4 := src.Pix[off : off+4 : off+4]
					r16 = uint16(p4[0]) * 257
					g16 = uint16(p4[1]) * 257
					b16 = uint16(p4[2]) * 257
					a16 = uint16(p4[3]) * 257
				} else {
					r16, g16, b16, a16 = sampleNRGBABilinear(src, u, v)
				}
				if a16 == 0 {
					continue
				}
				if opacity != 65535 {
					a16 = mul16(a16, opacity)
				}
				if useWipe && wipeMul != 65535 {
					a16 = mul16(a16, wipeMul)
				}
				if a16 == 0 {
					continue
				}
				BlendPixelInSpace(dst, px, py, r16, g16, b16, a16, mode, colorSpace)
			}
		}
	})
	return ctx.Err()
}

func (s *ProgressiveSession) drawDryEntry(ctx context.Context, dst *image.RGBA64, entry ProgressiveEntry, p, alphaScale float64) error {
	grains := entry.Op.DryGrains
	n := len(grains)
	if n == 0 {
		return nil
	}

	// Exact unmodified path at full progress (or RevealPop) with no fade.
	if (p >= 1 || entry.Style == RevealPop) && alphaScale >= 1 {
		if err := s.pass.drawOperation(ctx, dst, entry.Op); err != nil {
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		return ctx.Err()
	}

	needsStyledDry := entry.Op.BlurRadius > 0 || entry.Op.Gradient != nil || entry.Op.Pattern != nil ||
		len(entry.Op.StampOps) > 0 || entry.Op.StampImage != nil ||
		(entry.Op.Texture != nil && entry.Op.Texture.Strength > 0) || !isNormalBlend(entry.Op.BlendMode) ||
		entry.Op.Mask != nil || !entry.Op.ColorAdjust.IsZero() || len(entry.Op.Effects) > 0 ||
		entry.Op.Symmetry != nil || entry.Op.Warp != nil ||
		(s.pass.colorSpace != "" && s.pass.colorSpace != ColorSpaceSRGB)
	if needsStyledDry {
		var partialGrains []DryGrain
		alphaQ16 := scaleQ16(alphaScale)
		if p >= 1 || entry.Style == RevealPop {
			for _, grain := range grains {
				grain.Opacity = mul16(grain.Opacity, alphaQ16)
				if grain.Opacity != 0 {
					partialGrains = append(partialGrains, grain)
				}
			}
		} else if entry.Style == RevealFade {
			mod := scaleQ16(p * alphaScale)
			for _, grain := range grains {
				grain.Opacity = mul16(grain.Opacity, mod)
				if grain.Opacity != 0 {
					partialGrains = append(partialGrains, grain)
				}
			}
		} else {
			f := p * float64(n)
			full := min(n, int(math.Floor(f)))
			frac := f - float64(full)
			if full == n {
				frac = 0
			}
			if !entry.Reverse {
				for i := range full {
					g := grains[i]
					if alphaQ16 != 65535 {
						g.Opacity = mul16(g.Opacity, alphaQ16)
					}
					if g.Opacity != 0 {
						partialGrains = append(partialGrains, g)
					}
				}
				if frac > 0 && full < n {
					g := grains[full]
					g.Opacity = mul16(g.Opacity, scaleQ16(frac*alphaScale))
					if g.Opacity != 0 {
						partialGrains = append(partialGrains, g)
					}
				}
			} else {
				start := n - full
				for i := start; i < n; i++ {
					g := grains[i]
					if alphaQ16 != 65535 {
						g.Opacity = mul16(g.Opacity, alphaQ16)
					}
					if g.Opacity != 0 {
						partialGrains = append(partialGrains, g)
					}
				}
				if frac > 0 && start > 0 {
					g := grains[start-1]
					g.Opacity = mul16(g.Opacity, scaleQ16(frac*alphaScale))
					if g.Opacity != 0 {
						partialGrains = append(partialGrains, g)
					}
				}
			}
		}
		if len(partialGrains) == 0 {
			return nil
		}
		partialOp := entry.Op
		partialOp.DryGrains = partialGrains
		if err := s.pass.drawOperation(ctx, dst, partialOp); err != nil {
			return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
		}
		return ctx.Err()
	}

	rgb, err := paintRGB(entry.Op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
	}
	size := dst.Bounds().Size()
	clip, err := s.pass.operationClip(ctx, size, entry.Op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
	}
	r, g, b := rgbTo16(rgb)

	alphaQ16 := scaleQ16(alphaScale)
	if p >= 1 || entry.Style == RevealPop {
		for _, grain := range grains {
			if err := ctx.Err(); err != nil {
				return err
			}
			sg := scaledDryGrain(grain, s.pass.scale)
			sg.Opacity = mul16(sg.Opacity, alphaQ16)
			if sg.Opacity != 0 {
				drawDryGrain(dst, clip, sg, r, g, b)
			}
		}
		return ctx.Err()
	}

	if entry.Style == RevealFade {
		mod := scaleQ16(p * alphaScale)
		for _, grain := range grains {
			if err := ctx.Err(); err != nil {
				return err
			}
			sg := scaledDryGrain(grain, s.pass.scale)
			sg.Opacity = mul16(sg.Opacity, mod)
			if sg.Opacity != 0 {
				drawDryGrain(dst, clip, sg, r, g, b)
			}
		}
		return ctx.Err()
	}

	f := p * float64(n)
	full := int(math.Floor(f))
	frac := f - float64(full)
	if full > n {
		full = n
		frac = 0
	}

	if !entry.Reverse {
		for i := range full {
			if err := ctx.Err(); err != nil {
				return err
			}
			sg := scaledDryGrain(grains[i], s.pass.scale)
			if alphaQ16 != 65535 {
				sg.Opacity = mul16(sg.Opacity, alphaQ16)
			}
			if sg.Opacity != 0 {
				drawDryGrain(dst, clip, sg, r, g, b)
			}
		}
		if frac > 0 && full < n {
			sg := scaledDryGrain(grains[full], s.pass.scale)
			sg.Opacity = mul16(sg.Opacity, scaleQ16(frac*alphaScale))
			if sg.Opacity != 0 {
				drawDryGrain(dst, clip, sg, r, g, b)
			}
		}
	} else {
		start := n - full
		for i := start; i < n; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			sg := scaledDryGrain(grains[i], s.pass.scale)
			if alphaQ16 != 65535 {
				sg.Opacity = mul16(sg.Opacity, alphaQ16)
			}
			if sg.Opacity != 0 {
				drawDryGrain(dst, clip, sg, r, g, b)
			}
		}
		if frac > 0 && start > 0 {
			sg := scaledDryGrain(grains[start-1], s.pass.scale)
			sg.Opacity = mul16(sg.Opacity, scaleQ16(frac*alphaScale))
			if sg.Opacity != 0 {
				drawDryGrain(dst, clip, sg, r, g, b)
			}
		}
	}
	return ctx.Err()
}

func (s *ProgressiveSession) drawPartialHatch(ctx context.Context, dst *image.RGBA64, entry ProgressiveEntry, p, alphaScale float64) error {
	geom, err := s.getGeom(entry.Key, entry.Mark, entry.Op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
	}
	lines := geom.hatchLines
	n := len(lines)
	if n == 0 {
		return nil
	}
	f := p * float64(n)
	full := int(math.Floor(f))
	frac := f - float64(full)
	if full > n {
		full = n
		frac = 0
	}

	var combined strings.Builder
	writeLine := func(line string) {
		if line == "" {
			return
		}
		if combined.Len() != 0 {
			combined.WriteByte('\n')
		}
		combined.WriteString(line)
	}
	if !entry.Reverse {
		for i := range full {
			writeLine(lines[i])
		}
		if frac > 1e-4 && full < n {
			writeLine(partialHatchLine(lines[full], frac, false))
		}
	} else {
		start := n - full
		if frac > 1e-4 && start > 0 {
			writeLine(partialHatchLine(lines[start-1], frac, true))
		}
		for i := start; i < n; i++ {
			writeLine(lines[i])
		}
	}
	if combined.Len() == 0 {
		return nil
	}

	partialOp := entry.Op
	partialOp.Path = combined.String()
	partialOp.Stroke = 0
	return s.rasterizeAndBlendOp(ctx, dst, partialOp, alphaScale)
}

func partialHatchLine(line string, frac float64, reverse bool) string {
	segs, err := parsePath(line)
	if err != nil || len(segs) != 5 || segs[0].kind != "M" || segs[4].kind != "Z" {
		return line
	}
	t := float32(clamp01(frac))
	// Straight quad: M p0 L p1 L p2 L p3 Z
	if segs[1].kind == "L" && segs[2].kind == "L" && segs[3].kind == "L" {
		p0, p1, p2, p3 := segs[0].points[0], segs[1].points[0], segs[2].points[0], segs[3].points[0]
		var out strings.Builder
		if !reverse {
			q1 := lerpPoint(p0, p1, t)
			q2 := lerpPoint(p3, p2, t)
			writeQuadPath(&out, p0, q1, q2, p3)
		} else {
			q0 := lerpPoint(p1, p0, t)
			q3 := lerpPoint(p2, p3, t)
			writeQuadPath(&out, q0, p1, p2, q3)
		}
		return out.String()
	}
	// Bowed band cubic: M p0 C c1 c2 p1 L p2 C c3 c4 p3 Z
	if segs[1].kind == "C" && segs[2].kind == "L" && segs[3].kind == "C" {
		p0 := segs[0].points[0]
		c1, c2, p1 := segs[1].points[0], segs[1].points[1], segs[1].points[2]
		p2 := segs[2].points[0]
		c3, c4, p3 := segs[3].points[0], segs[3].points[1], segs[3].points[2]
		var out strings.Builder
		if !reverse {
			l0, l1, l2, l3, _, _, _ := splitCubic(p0, c1, c2, p1, t)
			_, _, _, r0, r1, r2, r3 := splitCubic(p2, c3, c4, p3, 1-t)
			writeBowedPath(&out, l0, l1, l2, l3, r0, r1, r2, r3)
		} else {
			_, _, _, r0, r1, r2, r3 := splitCubic(p0, c1, c2, p1, 1-t)
			l0, l1, l2, l3, _, _, _ := splitCubic(p2, c3, c4, p3, t)
			writeBowedPath(&out, r0, r1, r2, r3, l0, l1, l2, l3)
		}
		return out.String()
	}
	return line
}

func splitCubic(p0, p1, p2, p3 point, t float32) (l0, l1, l2, mid, r1, r2, r3 point) {
	ab := lerpPoint(p0, p1, t)
	bc := lerpPoint(p1, p2, t)
	cd := lerpPoint(p2, p3, t)
	abc := lerpPoint(ab, bc, t)
	bcd := lerpPoint(bc, cd, t)
	m := lerpPoint(abc, bcd, t)
	return p0, ab, abc, m, bcd, cd, p3
}

func writeQuadPath(out *strings.Builder, p0, p1, p2, p3 point) {
	fmt.Fprintf(out, "M %s %s L %s %s L %s %s L %s %s Z",
		fmtCoord(p0.x), fmtCoord(p0.y), fmtCoord(p1.x), fmtCoord(p1.y),
		fmtCoord(p2.x), fmtCoord(p2.y), fmtCoord(p3.x), fmtCoord(p3.y))
}

func writeBowedPath(out *strings.Builder, a0, a1, a2, a3, b0, b1, b2, b3 point) {
	fmt.Fprintf(out, "M %s %s C %s %s %s %s %s %s L %s %s C %s %s %s %s %s %s Z",
		fmtCoord(a0.x), fmtCoord(a0.y), fmtCoord(a1.x), fmtCoord(a1.y),
		fmtCoord(a2.x), fmtCoord(a2.y), fmtCoord(a3.x), fmtCoord(a3.y),
		fmtCoord(b0.x), fmtCoord(b0.y), fmtCoord(b1.x), fmtCoord(b1.y),
		fmtCoord(b2.x), fmtCoord(b2.y), fmtCoord(b3.x), fmtCoord(b3.y))
}

func fmtCoord(v float32) string {
	return strconv.FormatFloat(float64(v), 'f', -1, 32)
}

func (s *ProgressiveSession) drawPartialPressure(ctx context.Context, dst *image.RGBA64, entry ProgressiveEntry, p, alphaScale float64) error {
	geom, err := s.getGeom(entry.Key, entry.Mark, entry.Op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", entry.Op.ID, err)
	}
	pts := geom.pressurePoints
	if len(pts) == 0 {
		return nil
	}
	maxWidth := entry.Mark.Pressure.MaxWidth
	var path strings.Builder
	var partialSpans []PressureSpan
	if len(pts) == 1 || geom.pressureTotal == 0 {
		radius := pts[0][2] * maxWidth / 2 * p
		if radius <= 0 {
			return nil
		}
		if entry.Mark.Pressure.Brush == PressureFlatBrush {
			sin, cos := math.Sincos(entry.Mark.Pressure.TipAngle * math.Pi / 180)
			appendFlatNib(&path, pts[0], radius, entry.Mark.Pressure.TipAspect, cos, sin)
		} else {
			appendPressureCircle(&path, pts[0], radius)
		}
		if entry.Mark.Pressure.BrushTexture != nil {
			scaled := PressureSample{pts[0][0], pts[0][1], pts[0][2] * p}
			partialSpans = entry.Mark.Pressure.buildAlongStrokeSpans([]PressureSample{scaled})
			if len(partialSpans) == 0 {
				return nil
			}
		} else if entry.Mark.Pressure.OpacityPressure {
			scaled := PressureSample{pts[0][0], pts[0][1], pts[0][2] * p}
			partialSpans = entry.Mark.Pressure.buildSpans([]PressureSample{scaled})
			if len(partialSpans) == 0 {
				return nil
			}
		}
	} else {
		lo, hi := 0.0, p*geom.pressureTotal
		if entry.Reverse {
			lo, hi = (1-p)*geom.pressureTotal, geom.pressureTotal
		}
		sliced := slicePressurePolyline(pts, geom.pressureCumLen, lo, hi)
		if len(sliced) == 0 {
			return nil
		}
		entry.Mark.Pressure.appendPolylineOutline(&path, sliced)
		if entry.Mark.Pressure.BrushTexture != nil {
			partialSpans = entry.Mark.Pressure.buildAlongStrokeSpans(sliced)
			if len(partialSpans) == 0 {
				return nil
			}
		} else if entry.Mark.Pressure.OpacityPressure {
			partialSpans = entry.Mark.Pressure.buildSpans(sliced)
			if len(partialSpans) == 0 {
				return nil
			}
		}
	}
	if path.Len() == 0 {
		return nil
	}
	partialOp := entry.Op
	partialOp.Path = path.String()
	partialOp.Stroke = 0
	partialOp.PressureSpans = partialSpans
	return s.rasterizeAndBlendOp(ctx, dst, partialOp, alphaScale)
}

func slicePressurePolyline(pts []PressureSample, cumLen []float64, lo, hi float64) []PressureSample {
	if len(pts) == 0 || hi <= lo {
		return nil
	}
	out := make([]PressureSample, 0, len(pts))
	appendUnique := func(sample PressureSample) {
		if len(out) == 0 || out[len(out)-1] != sample {
			out = append(out, sample)
		}
	}
	for i := 1; i < len(pts); i++ {
		segStart, segEnd := cumLen[i-1], cumLen[i]
		if segEnd <= lo {
			continue
		}
		if segStart >= hi {
			break
		}
		segLen := segEnd - segStart
		a := max(lo, segStart)
		b := min(hi, segEnd)
		if segLen == 0 {
			appendUnique(pts[i-1])
			continue
		}
		t0 := (a - segStart) / segLen
		t1 := (b - segStart) / segLen
		appendUnique(lerpPressure(pts[i-1], pts[i], t0))
		appendUnique(lerpPressure(pts[i-1], pts[i], t1))
	}
	return out
}

func lerpPressure(a, b PressureSample, t float64) PressureSample {
	return PressureSample{
		a[0] + t*(b[0]-a[0]),
		a[1] + t*(b[1]-a[1]),
		a[2] + t*(b[2]-a[2]),
	}
}

func (s *ProgressiveSession) drawPartialStroke(ctx context.Context, dst *image.RGBA64, key string, op Operation, p, alphaScale float64, reverse bool) error {
	if _, err := paintRGB(op); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	geom, err := s.getGeom(key, Mark{}, op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	size := dst.Bounds().Size()
	clip, err := s.pass.operationClip(ctx, size, op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	scale := max(1, s.pass.scale)
	scaleF := float32(scale)
	radius := op.Stroke * scaleF / 2
	if radius <= 0 {
		return nil
	}

	styledStroke := (op.StrokeCap != "" && op.StrokeCap != StrokeCapRound) ||
		(op.StrokeJoin != "" && op.StrokeJoin != StrokeJoinRound) ||
		len(op.StrokeDash) > 0

	s.pass.raster.Reset(size.X, size.Y)
	if !styledStroke {
		if geom.totalLen == 0 {
			dotR := radius * float32(p)
			if dotR > 0 {
				for _, c := range geom.contours {
					if len(c.points) > 0 {
						disc(&s.pass.raster, c.points[0].mul(scaleF), dotR)
					}
				}
			}
		} else {
			lo, hi := 0.0, p*geom.totalLen
			if reverse {
				lo, hi = (1-p)*geom.totalLen, geom.totalLen
			}
			for _, c := range geom.contours {
				if len(c.points) == 0 {
					continue
				}
				if len(c.points) == 1 {
					if c.offset >= lo && c.offset <= hi {
						disc(&s.pass.raster, c.points[0].mul(scaleF), radius)
					}
					continue
				}
				if c.offset+c.length < lo || c.offset > hi {
					continue
				}
				started := false
				for i := 1; i < len(c.points); i++ {
					segStart := c.offset + c.cumLen[i-1]
					segEnd := c.offset + c.cumLen[i]
					if segEnd < lo {
						continue
					}
					if segStart > hi {
						break
					}
					segLen := segEnd - segStart
					u, v := c.points[i-1], c.points[i]
					if segLen == 0 {
						if !started {
							disc(&s.pass.raster, u.mul(scaleF), radius)
							started = true
						}
						continue
					}
					a := max(lo, segStart)
					b := min(hi, segEnd)
					if b < a {
						continue
					}
					t0 := float32((a - segStart) / segLen)
					t1 := float32((b - segStart) / segLen)
					p0 := lerpPoint(u, v, t0).mul(scaleF)
					p1 := lerpPoint(u, v, t1).mul(scaleF)
					if !started {
						disc(&s.pass.raster, p0, radius)
						started = true
					}
					strokeEdge(&s.pass.raster, p0, p1, radius)
				}
			}
		}
	} else {
		var subpaths []strokeSubpath
		if geom.totalLen == 0 {
			for _, c := range geom.contours {
				if len(c.points) > 0 {
					subpaths = append(subpaths, strokeSubpath{pts: []point{c.points[0].mul(scaleF)}})
				}
			}
		} else {
			lo, hi := 0.0, p*geom.totalLen
			if reverse {
				lo, hi = (1-p)*geom.totalLen, geom.totalLen
			}
			for _, c := range geom.contours {
				if len(c.points) == 0 {
					continue
				}
				if len(c.points) == 1 {
					if c.offset >= lo && c.offset <= hi {
						subpaths = append(subpaths, strokeSubpath{pts: []point{c.points[0].mul(scaleF)}})
					}
					continue
				}
				if c.offset+c.length < lo || c.offset > hi {
					continue
				}
				var pts []point
				for i := 1; i < len(c.points); i++ {
					segStart := c.offset + c.cumLen[i-1]
					segEnd := c.offset + c.cumLen[i]
					if segEnd < lo {
						continue
					}
					if segStart > hi {
						break
					}
					segLen := segEnd - segStart
					u, v := c.points[i-1], c.points[i]
					if segLen == 0 {
						if len(pts) == 0 {
							pts = append(pts, u.mul(scaleF))
						}
						continue
					}
					a := max(lo, segStart)
					b := min(hi, segEnd)
					if b < a {
						continue
					}
					t0 := float32((a - segStart) / segLen)
					t1 := float32((b - segStart) / segLen)
					p0 := lerpPoint(u, v, t0).mul(scaleF)
					p1 := lerpPoint(u, v, t1).mul(scaleF)
					if len(pts) == 0 || pts[len(pts)-1] != p0 {
						pts = append(pts, p0)
					}
					if pts[len(pts)-1] != p1 {
						pts = append(pts, p1)
					}
				}
				if len(pts) > 0 {
					subpaths = append(subpaths, strokeSubpath{pts: pts})
				}
			}
		}
		if len(op.StrokeDash) > 0 {
			subpaths = dashSubpaths(subpaths, scaleStrokeDash(op.StrokeDash, scale))
		}
		capStyle := op.StrokeCap
		if capStyle == "" {
			capStyle = StrokeCapRound
		}
		joinStyle := op.StrokeJoin
		if joinStyle == "" {
			joinStyle = StrokeJoinRound
		}
		for _, sp := range subpaths {
			strokeOneSubpath(&s.pass.raster, sp, radius, capStyle, joinStyle)
		}
	}

	samples := s.pass.raster.Coverage16()
	rowLo, rowHi := s.pass.raster.CoverageRows()
	if op.BlurRadius > 0 {
		samples, rowLo, rowHi = blurCoverage16Rows(samples, size.X, size.Y, rowLo, rowHi, float64(op.BlurRadius)*float64(scale))
	}
	return blendCoverageOp(ctx, dst, samples, rowLo, rowHi, clip, op, alphaScale, scale)
}

func (s *ProgressiveSession) drawGuide(ctx context.Context, dst *image.RGBA64, g GuideProgress) error {
	opac := clamp01(g.Opacity)
	p := clamp01(g.Progress)
	if opac <= 0 || p <= 0 {
		return nil
	}
	colorHex := g.Color
	if colorHex == "" {
		colorHex = defaultGuideColor
	}
	opacQ16 := scaleQ16(opac)
	if opacQ16 == 0 {
		return nil
	}
	// Keep op at full opacity so cached guide mask is reused across fade-out frames.
	op := Operation{
		ID:     fmt.Sprintf("guide-%d", g.Index),
		Path:   g.Guide.Path,
		Color:  colorHex,
		Stroke: g.Guide.Stroke,
	}
	key := fmt.Sprintf("\x01guide:%d", g.Index)
	if g.Guide.Stroke > 0 {
		if p >= 1 {
			mask, err := s.markMask(ctx, key, op)
			if err != nil {
				return err
			}
			blendMaskScaled(dst, mask, opacQ16)
			return nil
		}
		return s.drawPartialStroke(ctx, dst, key, op, p, opac, false)
	}
	// Filled composition guide: draw along its principal axis.
	mask, err := s.markMask(ctx, key, op)
	if err != nil {
		return err
	}
	if p >= 1 {
		blendMaskScaled(dst, mask, opacQ16)
		return nil
	}
	return blendMaskModulated(ctx, dst, mask, p, opac, RevealContour, 0, true, false)
}

func (s *ProgressiveSession) rasterizeAndBlendOp(ctx context.Context, dst *image.RGBA64, op Operation, alphaScale float64) error {
	if _, err := paintRGB(op); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	size := dst.Bounds().Size()
	clip, err := s.pass.operationClip(ctx, size, op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	scale := max(1, s.pass.scale)
	samples, rowLo, rowHi, err := s.pass.rasterizeOperationCoverage(size, op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if op.BlurRadius > 0 {
		samples, rowLo, rowHi = blurCoverage16Rows(samples, size.X, size.Y, rowLo, rowHi, float64(op.BlurRadius)*float64(scale))
	}
	return blendCoverageOp(ctx, dst, samples, rowLo, rowHi, clip, op, alphaScale, scale)
}

// blendCoverageOp blends coverage samples whose non-zero rows lie in [rowLo, rowHi).
func blendCoverageOp(ctx context.Context, dst *image.RGBA64, samples []uint32, rowLo, rowHi int, clip *image.Alpha16, op Operation, alphaScale float64, scale int) error {
	rgb, err := paintRGB(op)
	if err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	pg, err := prepareGradient(op.Gradient, scale)
	if err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	r, g, b := rgbTo16(rgb)
	opacity := op.opacity()
	if alphaScale < 1 {
		opacity = mul16(opacity, scaleQ16(alphaScale))
	}
	if opacity == 0 {
		return nil
	}
	hasTex := op.Texture != nil && op.Texture.Strength > 0
	if pg == nil && !hasTex && isNormalBlend(op.BlendMode) {
		return blendCoverageSamples(ctx, dst, samples, rowLo, rowHi, clip, r, g, b, opacity)
	}
	size := dst.Bounds().Size()
	area := image.Rectangle{Max: size}
	if clip != nil {
		area = area.Intersect(clip.Rect)
	}
	area = area.Intersect(image.Rect(0, rowLo, size.X, rowHi))
	parallelRows(area.Min.Y, area.Max.Y, area.Dx()*8, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			if ctx.Err() != nil {
				return
			}
			drawCoverageRow(dst, samples, nil, nil, size, area, y, clip, opacity, r, g, b, pg, nil, op, scale, hasTex, false, false, "")
		}
	})
	return ctx.Err()
}

func blendCoverageSamples(ctx context.Context, dst *image.RGBA64, samples []uint32, rowLo, rowHi int, clip *image.Alpha16, r, g, b, opacity uint16) error {
	if opacity == 0 {
		return nil
	}
	size := dst.Bounds().Size()
	area := image.Rectangle{Max: size}
	if clip != nil {
		area = area.Intersect(clip.Rect)
	}
	area = area.Intersect(image.Rect(0, rowLo, size.X, rowHi))
	parallelRows(area.Min.Y, area.Max.Y, area.Dx(), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			if ctx.Err() != nil {
				return
			}
			drawCoverageRow(dst, samples, nil, nil, size, area, y, clip, opacity, r, g, b, nil, nil, Operation{}, 1, false, true, false, "")
		}
	})
	return ctx.Err()
}

func (s *ProgressiveSession) markMask(ctx context.Context, key string, op Operation) (*cachedMarkMask, error) {
	if key != "" {
		if cached := s.markMasks[key]; cached.matches(op) {
			return cached, nil
		}
	}
	rgb, err := paintRGB(op)
	if err != nil {
		return nil, err
	}
	scale := max(1, s.pass.scale)
	pg, err := prepareGradient(op.Gradient, scale)
	if err != nil {
		return nil, err
	}
	if err := ValidateBlendMode(op.BlendMode); err != nil {
		return nil, err
	}
	if err := ValidateBlurRadius(op.BlurRadius); err != nil {
		return nil, err
	}
	if err := op.Texture.Validate(); err != nil {
		return nil, err
	}
	if err := ValidateStrokeStyle(op.StrokeCap, op.StrokeJoin, op.StrokeDash); err != nil {
		return nil, err
	}
	if err := ValidateFillRule(op.FillRule); err != nil {
		return nil, err
	}
	size := s.workCanvas.Bounds().Size()
	clip, err := s.pass.operationClip(ctx, size, op)
	if err != nil {
		return nil, err
	}
	samples, rowLo, rowHi, err := s.pass.rasterizeOperationCoverage(size, op)
	if err != nil {
		return nil, err
	}
	if op.BlurRadius > 0 {
		samples, rowLo, rowHi = blurCoverage16Rows(samples, size.X, size.Y, rowLo, rowHi, float64(op.BlurRadius)*float64(scale))
	}
	opacity := op.opacity()
	r, g, b := rgbTo16(rgb)

	area := image.Rectangle{Max: size}
	if clip != nil {
		area = area.Intersect(clip.Rect)
	}
	area = area.Intersect(image.Rect(0, rowLo, size.X, rowHi))

	left, top, right, bottom := area.Max.X, area.Max.Y, area.Min.X, area.Min.Y
	for y := area.Min.Y; y < area.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		start := y * size.X
		row := samples[start+area.Min.X : start+area.Max.X]
		var clipRow []byte
		if clip != nil {
			clipStart := clip.PixOffset(area.Min.X, y)
			clipRow = clip.Pix[clipStart : clipStart+2*len(row)]
		}
		for i, sample := range row {
			a := uint16(sample)
			if a == 0 {
				continue
			}
			if clipRow != nil {
				a = mul16(a, binary.BigEndian.Uint16(clipRow[2*i:2*i+2]))
			}
			if opacity != 65535 {
				a = mul16(a, opacity)
			}
			if a != 0 {
				x := area.Min.X + i
				left = min(left, x)
				right = max(right, x+1)
				top = min(top, y)
				bottom = max(bottom, y+1)
			}
		}
	}

	var compact *image.Alpha16
	if left >= right || top >= bottom {
		compact = image.NewAlpha16(image.Rectangle{})
	} else {
		compact = image.NewAlpha16(image.Rect(left, top, right, bottom))
		for y := top; y < bottom; y++ {
			start := y * size.X
			row := samples[start+left : start+right]
			var clipRow []byte
			if clip != nil {
				clipStart := clip.PixOffset(left, y)
				clipRow = clip.Pix[clipStart : clipStart+2*len(row)]
			}
			dstRow := compact.Pix[compact.PixOffset(left, y) : compact.PixOffset(left, y)+2*len(row)]
			for i, sample := range row {
				a := uint16(sample)
				if a == 0 {
					continue
				}
				if clipRow != nil {
					a = mul16(a, binary.BigEndian.Uint16(clipRow[2*i:2*i+2]))
				}
				if opacity != 65535 {
					a = mul16(a, opacity)
				}
				binary.BigEndian.PutUint16(dstRow[2*i:2*i+2], a)
			}
		}
	}

	m := &cachedMarkMask{
		mask:           compact,
		r:              r,
		g:              g,
		b:              b,
		color:          op.Color,
		gradient:       op.Gradient.Clone(),
		pg:             pg,
		opacity:        opacity,
		blendMode:      op.BlendMode,
		blurRadius:     op.BlurRadius,
		texture:        op.Texture.Clone(),
		stroke:         op.Stroke,
		strokeCap:      op.StrokeCap,
		strokeJoin:     op.StrokeJoin,
		strokeDash:     slices.Clone(op.StrokeDash),
		fillRule:       op.FillRule,
		scale:          scale,
		path:           op.Path,
		pressureSpans:  slices.Clone(op.PressureSpans),
		brushTexture:   op.BrushTexture.Clone(),
		clipPath:       op.ClipPath,
		clipPaths:      slices.Clone(op.ClipPaths),
		occlusionPaths: slices.Clone(op.OcclusionPaths),
	}
	computeMaskGeometry(m)

	if key != "" {
		if prev := s.markMasks[key]; prev != nil {
			s.maskBytes -= len(prev.mask.Pix)
		}
		if s.maskBytes+len(compact.Pix) > maxCachedMarkBytes {
			clear(s.markMasks)
			s.maskBytes = 0
		}
		s.markMasks[key] = m
		s.maskBytes += len(compact.Pix)
	}
	return m, nil
}

func computeMaskGeometry(m *cachedMarkMask) {
	rect := m.mask.Rect
	if rect.Empty() {
		m.axisX, m.axisY = 1, 0
		return
	}
	var sumW, sumX, sumY float64
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		rowStart := m.mask.PixOffset(rect.Min.X, y)
		row := m.mask.Pix[rowStart : rowStart+rect.Dx()*2]
		for i := range rect.Dx() {
			a := binary.BigEndian.Uint16(row[2*i : 2*i+2])
			if a == 0 {
				continue
			}
			w := float64(a)
			sumW += w
			sumX += w * float64(rect.Min.X+i)
			sumY += w * float64(y)
		}
	}
	if sumW == 0 {
		m.axisX, m.axisY = 1, 0
		return
	}
	m.cx = sumX / sumW
	m.cy = sumY / sumW

	var cxx, cyy, cxy, maxR2 float64
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		rowStart := m.mask.PixOffset(rect.Min.X, y)
		row := m.mask.Pix[rowStart : rowStart+rect.Dx()*2]
		dy := float64(y) - m.cy
		for i := range rect.Dx() {
			a := binary.BigEndian.Uint16(row[2*i : 2*i+2])
			if a == 0 {
				continue
			}
			dx := float64(rect.Min.X+i) - m.cx
			w := float64(a)
			cxx += w * dx * dx
			cyy += w * dy * dy
			cxy += w * dx * dy
			if r2 := dx*dx + dy*dy; r2 > maxR2 {
				maxR2 = r2
			}
		}
	}
	m.maxR = math.Sqrt(maxR2)
	angle := 0.5 * math.Atan2(2*cxy, cxx-cyy)
	ax, ay := math.Cos(angle), math.Sin(angle)
	// Orient deterministically top-to-bottom, or left-to-right when horizontal.
	if ay < -1e-6 || (math.Abs(ay) <= 1e-6 && ax < 0) {
		ax, ay = -ax, -ay
	}
	m.axisX, m.axisY = ax, ay

	minP, maxP := math.Inf(1), math.Inf(-1)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		rowStart := m.mask.PixOffset(rect.Min.X, y)
		row := m.mask.Pix[rowStart : rowStart+rect.Dx()*2]
		for i := range rect.Dx() {
			if binary.BigEndian.Uint16(row[2*i:2*i+2]) == 0 {
				continue
			}
			proj := float64(rect.Min.X+i)*ax + float64(y)*ay
			if proj < minP {
				minP = proj
			}
			if proj > maxP {
				maxP = proj
			}
		}
	}
	if !math.IsInf(minP, 1) {
		m.axisMin, m.axisMax = minP, maxP
	}
}

func blendMaskPixel(dst *image.RGBA64, x, y int, m *cachedMarkMask, a uint16) {
	pr, pgCol, pb := m.r, m.g, m.b
	if m.pg != nil {
		gr, gg, gb, ga := m.pg.sampleAt(x, y)
		pr, pgCol, pb = gr, gg, gb
		if ga != 65535 {
			a = mul16(a, ga)
		}
	}
	if m.texture != nil && m.texture.Strength > 0 && a != 0 {
		pr, pgCol, pb, a = m.texture.modulate(x, y, m.scale, pr, pgCol, pb, a)
	}
	if a != 0 {
		blendPixelMode(dst, x, y, pr, pgCol, pb, a, m.blendMode)
	}
}

func blendMaskFull(dst *image.RGBA64, m *cachedMarkMask) {
	rect := m.mask.Rect
	if rect.Empty() {
		return
	}
	w := rect.Dx()
	simple := m.isSimpleBlend()
	cost := w
	if !simple {
		cost = w * 6
	}
	parallelRows(rect.Min.Y, rect.Max.Y, cost, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			rowStart := m.mask.PixOffset(rect.Min.X, y)
			row := m.mask.Pix[rowStart : rowStart+w*2]
			if simple {
				for i := range w {
					a := binary.BigEndian.Uint16(row[2*i : 2*i+2])
					if a != 0 {
						blendPixel(dst, rect.Min.X+i, y, m.r, m.g, m.b, a)
					}
				}
				continue
			}
			for i := range w {
				a := binary.BigEndian.Uint16(row[2*i : 2*i+2])
				if a != 0 {
					blendMaskPixel(dst, rect.Min.X+i, y, m, a)
				}
			}
		}
	})
}

func blendMaskScaled(dst *image.RGBA64, m *cachedMarkMask, scale uint16) {
	rect := m.mask.Rect
	if rect.Empty() || scale == 0 {
		return
	}
	if scale == 65535 {
		blendMaskFull(dst, m)
		return
	}
	w := rect.Dx()
	simple := m.isSimpleBlend()
	cost := w
	if !simple {
		cost = w * 6
	}
	parallelRows(rect.Min.Y, rect.Max.Y, cost, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			rowStart := m.mask.PixOffset(rect.Min.X, y)
			row := m.mask.Pix[rowStart : rowStart+w*2]
			for i := range w {
				a := binary.BigEndian.Uint16(row[2*i : 2*i+2])
				if a != 0 {
					if sa := mul16(a, scale); sa != 0 {
						if simple {
							blendPixel(dst, rect.Min.X+i, y, m.r, m.g, m.b, sa)
						} else {
							blendMaskPixel(dst, rect.Min.X+i, y, m, sa)
						}
					}
				}
			}
		}
	})
}

func blendMaskModulated(ctx context.Context, dst *image.RGBA64, m *cachedMarkMask, p, alphaScale float64, style RevealStyle, wipeAngleDeg float64, autoAngle, reverse bool) error {
	rect := m.mask.Rect
	if rect.Empty() {
		return nil
	}
	simple := m.isSimpleBlend()
	cost := rect.Dx() * 4
	if !simple {
		cost = rect.Dx() * 8
	}
	if style == RevealRadial {
		maxR := m.maxR
		if maxR < 1e-6 {
			blendMaskScaled(dst, m, scaleQ16(p*alphaScale))
			return nil
		}
		feather := radialFeatherRatio * maxR
		if feather < 1 {
			feather = 1
		}
		w := rect.Dx()
		parallelRows(rect.Min.Y, rect.Max.Y, cost, func(y0, y1 int) {
			for y := y0; y < y1; y++ {
				if ctx.Err() != nil {
					return
				}
				rowStart := m.mask.PixOffset(rect.Min.X, y)
				row := m.mask.Pix[rowStart : rowStart+w*2]
				dy := float64(y) - m.cy
				for i := range w {
					a := binary.BigEndian.Uint16(row[2*i : 2*i+2])
					if a == 0 {
						continue
					}
					dist := math.Hypot(float64(rect.Min.X+i)-m.cx, dy)
					var factor float64
					if !reverse {
						edge := p * (maxR + feather)
						factor = clamp01((edge - dist) / feather)
					} else {
						edge := (1 - p) * (maxR + feather)
						factor = clamp01((dist - (edge - feather)) / feather)
					}
					if mod := scaleQ16(factor * alphaScale); mod != 0 {
						if sa := mul16(a, mod); sa != 0 {
							if simple {
								blendPixel(dst, rect.Min.X+i, y, m.r, m.g, m.b, sa)
							} else {
								blendMaskPixel(dst, rect.Min.X+i, y, m, sa)
							}
						}
					}
				}
			}
		})
		return ctx.Err()
	}

	// Directional wipe or contour sweep.
	featherRatio := wipeFeatherRatio
	if style == RevealContour {
		featherRatio = contourFeatherRatio
	}
	var dx, dy, minP, maxP float64
	usePrincipal := style == RevealContour || (autoAngle && sanitizeFloat(wipeAngleDeg) == 0)
	if usePrincipal {
		dx, dy = m.axisX, m.axisY
		minP, maxP = m.axisMin, m.axisMax
	} else {
		rad := sanitizeFloat(wipeAngleDeg) * math.Pi / 180
		dx, dy = math.Cos(rad), math.Sin(rad)
		minP, maxP = projectRectBounds(rect, dx, dy)
	}
	if reverse {
		dx, dy = -dx, -dy
		minP, maxP = -maxP, -minP
	}

	span := maxP - minP
	if span < 1e-6 {
		blendMaskScaled(dst, m, scaleQ16(p*alphaScale))
		return nil
	}
	feather := featherRatio * span
	if feather < 1 {
		feather = 1
	}
	edge := minP + p*(span+feather)
	w := rect.Dx()
	parallelRows(rect.Min.Y, rect.Max.Y, cost, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			if ctx.Err() != nil {
				return
			}
			rowStart := m.mask.PixOffset(rect.Min.X, y)
			row := m.mask.Pix[rowStart : rowStart+w*2]
			baseProj := float64(y) * dy
			for i := range w {
				a := binary.BigEndian.Uint16(row[2*i : 2*i+2])
				if a == 0 {
					continue
				}
				proj := float64(rect.Min.X+i)*dx + baseProj
				if proj >= edge {
					continue
				}
				var factor float64
				if proj <= edge-feather {
					factor = 1
				} else {
					factor = (edge - proj) / feather
				}
				if mod := scaleQ16(factor * alphaScale); mod != 0 {
					if sa := mul16(a, mod); sa != 0 {
						if simple {
							blendPixel(dst, rect.Min.X+i, y, m.r, m.g, m.b, sa)
						} else {
							blendMaskPixel(dst, rect.Min.X+i, y, m, sa)
						}
					}
				}
			}
		}
	})
	return ctx.Err()
}

func projectRectBounds(rect image.Rectangle, dx, dy float64) (minP, maxP float64) {
	corners := [4][2]float64{
		{float64(rect.Min.X), float64(rect.Min.Y)},
		{float64(rect.Max.X - 1), float64(rect.Min.Y)},
		{float64(rect.Min.X), float64(rect.Max.Y - 1)},
		{float64(rect.Max.X - 1), float64(rect.Max.Y - 1)},
	}
	minP, maxP = math.Inf(1), math.Inf(-1)
	for _, c := range corners {
		p := c[0]*dx + c[1]*dy
		if p < minP {
			minP = p
		}
		if p > maxP {
			maxP = p
		}
	}
	return minP, maxP
}

func (s *ProgressiveSession) getGeom(key string, mark Mark, op Operation) (*cachedMarkGeom, error) {
	if key != "" {
		if g := s.markGeom[key]; g != nil && g.path == op.Path && g.stroke == op.Stroke &&
			g.pressureBinding == op.PressureBinding && g.hatchBinding == op.HatchBinding {
			return g, nil
		}
	}
	g, err := buildMarkGeom(mark, op)
	if err != nil {
		return nil, err
	}
	if key != "" {
		s.markGeom[key] = g
	}
	return g, nil
}

func buildMarkGeom(mark Mark, op Operation) (*cachedMarkGeom, error) {
	g := &cachedMarkGeom{
		path:            op.Path,
		stroke:          op.Stroke,
		pressureBinding: op.PressureBinding,
		hatchBinding:    op.HatchBinding,
	}
	if mark.Hatch != nil && mark.OverridePath == "" && len(op.HatchSlots) > 0 {
		g.hatchLines = strings.Split(op.Path, "\n")
		return g, nil
	}
	if mark.Pressure != nil && mark.OverridePath == "" && mark.Pressure.Available() {
		samples := mark.Pressure.Samples
		if mark.Pressure.Sampling == PressureCubic {
			var err error
			samples, err = mark.Pressure.sampleCubics()
			if err != nil {
				return nil, err
			}
		}
		pts := simplifyPressure(samples)
		cum := make([]float64, len(pts))
		var total float64
		for i := 1; i < len(pts); i++ {
			total += math.Hypot(pts[i][0]-pts[i-1][0], pts[i][1]-pts[i-1][1])
			cum[i] = total
		}
		g.pressurePoints = pts
		g.pressureCumLen = cum
		g.pressureTotal = total
		return g, nil
	}
	segments, err := parseContours(op.Path, op.Stroke > 0)
	if err != nil {
		return nil, err
	}
	g.contours, g.totalLen = flattenContours(segments)
	return g, nil
}

// flattenContours expands M/L/Q/C/Z into polylines identically to strokeContours.
func flattenContours(segments []segment) ([]flatContour, float64) {
	var contours []flatContour
	var cur *flatContour
	var start, pen point
	var total float64

	pushPoint := func(p point) {
		if cur == nil {
			return
		}
		prev := cur.points[len(cur.points)-1]
		segLen := math.Hypot(float64(p.x-prev.x), float64(p.y-prev.y))
		cur.length += segLen
		cur.points = append(cur.points, p)
		cur.cumLen = append(cur.cumLen, cur.length)
	}

	for _, seg := range segments {
		a, b, c := seg.points[0], seg.points[1], seg.points[2]
		switch seg.kind {
		case "M":
			if cur != nil {
				total += cur.length
			}
			contours = append(contours, flatContour{
				points: []point{a},
				cumLen: []float64{0},
				offset: total,
			})
			cur = &contours[len(contours)-1]
			start, pen = a, a
		case "L":
			pushPoint(a)
			pen = a
		case "Q", "C":
			from := pen
			steps := curveFlattenSteps(seg, from)
			for i := 1; i <= steps; i++ {
				t := float32(i) / float32(steps)
				s := 1 - t
				p := from.mul(s * s).add(a.mul(2 * s * t)).add(b.mul(t * t))
				if seg.kind == "C" {
					p = from.mul(s * s * s).add(a.mul(3 * s * s * t)).add(b.mul(3 * s * t * t)).add(c.mul(t * t * t))
				}
				pushPoint(p)
				pen = p
			}
		case "Z":
			pushPoint(start)
			pen = start
		}
	}
	if cur != nil {
		total += cur.length
	}
	return contours, total
}

// MeasureOperation computes document-space bounding box, length, area, aspect ratio,
// principal angle, and sub-element count for timeline choreography and pacing.
func MeasureOperation(mark Mark, op Operation) (MarkMetrics, error) {
	if op.isDryStamp() {
		return measureDry(mark, op), nil
	}
	if op.isCompositeVector() {
		b := operationBounds(op)
		if b.Empty {
			return MarkMetrics{AspectRatio: 1.0}, nil
		}
		rect := image.Rect(int(math.Floor(b.MinX)), int(math.Floor(b.MinY)), int(math.Ceil(b.MaxX)), int(math.Ceil(b.MaxY)))
		subCount := len(op.compositeVectorSubOps())
		w, h := max(1.0, b.Width), max(1.0, b.Height)
		aspect := max(w, h) / min(w, h)
		return MarkMetrics{
			Bounds:      rect,
			ArcLength:   2 * (b.Width + b.Height),
			Area:        b.Width * b.Height,
			AspectRatio: aspect,
			SubCount:    max(1, subCount),
		}, nil
	}
	if mark.Pressure != nil && mark.OverridePath == "" && mark.Pressure.Available() {
		g, err := buildMarkGeom(mark, op)
		if err != nil {
			return MarkMetrics{}, err
		}
		pts := make([]point, len(g.pressurePoints))
		for i, sp := range g.pressurePoints {
			pts[i] = point{float32(sp[0]), float32(sp[1])}
		}
		halfW := mark.Pressure.MaxWidth / 2
		bounds := pointsBounds(pts, halfW)
		aspect, angle := pointsPCA(pts)
		area := g.pressureTotal * mark.Pressure.MaxWidth
		if area == 0 && len(pts) > 0 {
			r := g.pressurePoints[0][2] * halfW
			area = math.Pi * r * r
		}
		return MarkMetrics{
			Bounds:      bounds,
			ArcLength:   g.pressureTotal,
			Area:        area,
			AspectRatio: aspect,
			MajorAngle:  angle,
			SubCount:    len(pts),
		}, nil
	}

	segments, err := parseContours(op.Path, op.Stroke > 0)
	if err != nil {
		return MarkMetrics{}, err
	}
	contours, totalLen := flattenContours(segments)
	allPts := make([]point, 0, len(segments)*2)
	var polyArea float64
	for _, c := range contours {
		allPts = append(allPts, c.points...)
		if op.Stroke == 0 && len(c.points) >= 3 {
			polyArea += math.Abs(polygonSignedArea(c.points))
		}
	}
	pad := float64(op.Stroke) / 2
	bounds := pointsBounds(allPts, pad)
	aspect, angle := pointsPCA(allPts)

	subCount := len(contours)
	arcLen := totalLen
	area := polyArea
	if mark.Hatch != nil && mark.OverridePath == "" && len(op.HatchSlots) > 0 {
		subCount = len(op.HatchSlots)
		arcLen = totalLen / 2
		if area == 0 {
			area = float64(bounds.Dx() * bounds.Dy())
		}
	} else if op.Stroke > 0 {
		area = totalLen * float64(op.Stroke)
		if area == 0 {
			r := float64(op.Stroke) / 2
			area = math.Pi * r * r
		}
	} else if area == 0 {
		area = float64(bounds.Dx() * bounds.Dy())
	}

	return MarkMetrics{
		Bounds:      bounds,
		ArcLength:   arcLen,
		Area:        area,
		AspectRatio: aspect,
		MajorAngle:  angle,
		SubCount:    subCount,
	}, nil
}

func measureDry(mark Mark, op Operation) MarkMetrics {
	grains := op.DryGrains
	if len(grains) == 0 {
		return MarkMetrics{AspectRatio: 1}
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	pts := make([]point, 0, len(grains))
	var grainDiamSum float64
	for _, g := range grains {
		cx := float64(g.X) / dryGrid
		cy := float64(g.Y) / dryGrid
		rx := float64(max(g.Radius, g.RadiusX)) / dryGrid
		ry := float64(max(g.Radius, g.RadiusY)) / dryGrid
		r := math.Hypot(rx, ry)
		if g.Angle == 0 {
			minX, maxX = min(minX, cx-rx), max(maxX, cx+rx)
			minY, maxY = min(minY, cy-ry), max(maxY, cy+ry)
		} else {
			minX, maxX = min(minX, cx-r), max(maxX, cx+r)
			minY, maxY = min(minY, cy-r), max(maxY, cy+r)
		}
		pts = append(pts, point{float32(cx), float32(cy)})
		grainDiamSum += 2 * max(rx, ry)
	}
	bounds := image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY)))
	arcLen := grainDiamSum
	if mark.Dry != nil && len(mark.Dry.Centers) > 1 {
		arcLen = 0
		for i := 1; i < len(mark.Dry.Centers); i++ {
			a, b := mark.Dry.Centers[i-1], mark.Dry.Centers[i]
			arcLen += math.Hypot(b.X-a.X, b.Y-a.Y)
		}
	}
	aspect, angle := pointsPCA(pts)
	return MarkMetrics{
		Bounds:      bounds,
		ArcLength:   arcLen,
		Area:        float64(bounds.Dx() * bounds.Dy()),
		AspectRatio: aspect,
		MajorAngle:  angle,
		SubCount:    len(grains),
	}
}

func pointsBounds(pts []point, pad float64) image.Rectangle {
	if len(pts) == 0 {
		return image.Rectangle{}
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range pts {
		x, y := float64(p.x), float64(p.y)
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
	return image.Rect(
		int(math.Floor(minX-pad)),
		int(math.Floor(minY-pad)),
		int(math.Ceil(maxX+pad)),
		int(math.Ceil(maxY+pad)),
	)
}

func polygonSignedArea(pts []point) float64 {
	if len(pts) < 3 {
		return 0
	}
	var sum float64
	for i := range len(pts) {
		j := (i + 1) % len(pts)
		sum += float64(pts[i].x)*float64(pts[j].y) - float64(pts[j].x)*float64(pts[i].y)
	}
	return sum / 2
}

func pointsPCA(pts []point) (aspect float64, angleDeg float64) {
	n := float64(len(pts))
	if n == 0 {
		return 1, 0
	}
	var sumX, sumY float64
	for _, p := range pts {
		sumX += float64(p.x)
		sumY += float64(p.y)
	}
	cx, cy := sumX/n, sumY/n
	var cxx, cyy, cxy float64
	for _, p := range pts {
		dx := float64(p.x) - cx
		dy := float64(p.y) - cy
		cxx += dx * dx
		cyy += dy * dy
		cxy += dx * dy
	}
	cxx /= n
	cyy /= n
	cxy /= n
	angle := 0.5 * math.Atan2(2*cxy, cxx-cyy) * 180 / math.Pi
	tr := cxx + cyy
	disc := math.Hypot(cxx-cyy, 2*cxy)
	lam1 := 0.5 * (tr + disc)
	lam2 := max(0, 0.5*(tr-disc))
	if lam1 <= 1e-9 {
		return 1, 0
	}
	if lam2 <= 1e-9 {
		return 100, angle
	}
	aspect = math.Sqrt(lam1 / lam2)
	if aspect < 1 || math.IsNaN(aspect) || math.IsInf(aspect, 0) {
		aspect = 1
	}
	return aspect, angle
}

func lerpPoint(a, b point, t float32) point {
	return point{a.x + t*(b.x-a.x), a.y + t*(b.y-a.y)}
}

func rgbTo16(rgb uint64) (uint16, uint16, uint16) {
	return uint16(rgb>>16) * 257, uint16(rgb>>8&255) * 257, uint16(rgb&255) * 257
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func sanitizeFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func scaleQ16(f float64) uint16 {
	f = clamp01(f)
	if f >= 1 {
		return 65535
	}
	if f <= 0 {
		return 0
	}
	return uint16(math.Round(f * 65535))
}

// EstimateGuideTip computes the instantaneous canvas-space drawing tip for a composition guide.
func EstimateGuideTip(g Guide, progress float64) StrokeTip {
	style := RevealContour
	if g.Stroke > 0 {
		style = RevealStroke
	}
	return EstimateOperationTip(
		Mark{Stage: Lineart, Path: g.Path, Stroke: g.Stroke},
		Operation{Path: g.Path, Stroke: g.Stroke},
		progress,
		style,
		0,
		true,
		false,
	)
}

// EstimateOperationTip computes the instantaneous canvas-space drawing tip position, tangent,
// and suggested brush radius for any Dezirobroso mark primitive at progress in [0, 1].
func EstimateOperationTip(
	mark Mark,
	op Operation,
	progress float64,
	style RevealStyle,
	wipeAngleDeg float64,
	autoAngle bool,
	reverse bool,
) StrokeTip {
	p := clamp01(progress)
	if op.Image != nil {
		return estimateRasterImageTip(mark.Stage, op.Image, p, style, wipeAngleDeg, autoAngle, reverse)
	}
	if op.isDryStamp() {
		return estimateDryTip(op, p, reverse)
	}
	useStroke := style == RevealAuto || style == RevealStroke
	if useStroke {
		if mark.Hatch != nil && mark.OverridePath == "" && len(op.HatchSlots) > 0 {
			return estimateHatchTip(op, p, reverse)
		}
		if mark.Pressure != nil && mark.OverridePath == "" && mark.Pressure.Available() {
			return estimatePressureTip(mark, op, p, reverse)
		}
		if op.Stroke > 0 {
			return estimateUniformStrokeTip(op, p, reverse)
		}
	}
	effStyle := style
	if effStyle == RevealAuto || effStyle == RevealStroke {
		if mark.Stage == Lineart {
			effStyle = RevealContour
		} else {
			effStyle = RevealWipe
		}
	}
	return estimateFilledShapeTip(op, p, effStyle, wipeAngleDeg, autoAngle, reverse)
}

func estimateRasterImageTip(stage Stage, spec *RasterImageSpec, p float64, style RevealStyle, wipeAngleDeg float64, autoAngle, reverse bool) StrokeTip {
	if spec == nil || spec.Width <= 0 || spec.Height <= 0 {
		return StrokeTip{}
	}
	cx := spec.X + spec.Width*0.5
	cy := spec.Y + spec.Height*0.5
	rad := min(max(min(spec.Width, spec.Height)*0.08, 3.0), 18.0)
	if style == RevealFade || style == RevealPop {
		return StrokeTip{X: cx, Y: cy, DirX: 0, DirY: 1, Radius: rad, Valid: true}
	}
	// Query the exact same cached stroke field used by drawRasterEntry so tip and wet paint match 1:1.
	rMode := resolveRasterStrokeMode(style, stage)
	if field := getRasterStrokeFieldCached(spec, nil, rMode); field != nil {
		tp := p
		if reverse {
			tp = 1.0 - p
		}
		if u, v, du, dv, ok := field.tipAt(tp); ok {
			lx := (u - 0.5) * spec.Width
			ly := (v - 0.5) * spec.Height
			sin, cos := math.Sincos(spec.Angle * math.Pi / 180.0)
			x := cx + lx*cos - ly*sin
			y := cy + lx*sin + ly*cos
			dx := du*cos - dv*sin
			dy := du*sin + dv*cos
			return StrokeTip{
				X:      x,
				Y:      y,
				DirX:   dx,
				DirY:   dy,
				Radius: rad,
				Valid:  true,
			}
		}
	}
	dx, dy := resolveRasterWipeDir(spec, wipeAngleDeg, autoAngle, reverse)
	perpX, perpY := -dy, dx
	hw, hh := spec.Width*0.5, spec.Height*0.5
	sin, cos := math.Sincos(spec.Angle * math.Pi / 180.0)
	extX := math.Abs(hw*cos) + math.Abs(hh*sin)
	extY := math.Abs(hw*sin) + math.Abs(hh*cos)

	// Project half-extents onto sweep axis (dx, dy) and perpendicular axis.
	halfSpan := math.Abs(extX*dx) + math.Abs(extY*dy)
	halfPerp := math.Abs(extX*perpX) + math.Abs(extY*perpY)
	edgeOffset := (-1.0 + 2.0*p) * halfSpan
	// Gentle natural side-to-side brush oscillation across the layer sweep frontier.
	perpOffset := math.Sin(p*2.5*math.Pi) * halfPerp * 0.28
	x := min(max(cx+edgeOffset*dx+perpOffset*perpX, cx-extX), cx+extX)
	y := min(max(cy+edgeOffset*dy+perpOffset*perpY, cy-extY), cy+extY)
	return StrokeTip{
		X:      x,
		Y:      y,
		DirX:   dx,
		DirY:   dy,
		Radius: rad,
		Valid:  true,
	}
}

func estimateDryTip(op Operation, p float64, reverse bool) StrokeTip {
	grains := op.DryGrains
	n := len(grains)
	if n == 0 {
		return StrokeTip{}
	}
	idx := int(math.Floor(p * float64(n)))
	if idx >= n {
		idx = n - 1
	}
	if reverse {
		idx = max(0, n-1-idx)
	}
	g := grains[idx]
	x := float64(g.X) / dryGrid
	y := float64(g.Y) / dryGrid
	r := max(2.0, float64(max(g.Radius, max(g.RadiusX, g.RadiusY)))/dryGrid)
	var dx, dy float64
	if n > 1 {
		a := grains[max(0, idx-1)]
		b := grains[min(n-1, idx+1)]
		dx = float64(b.X-a.X) / dryGrid
		dy = float64(b.Y-a.Y) / dryGrid
		if reverse {
			dx, dy = -dx, -dy
		}
		dx, dy = normalizeVec2(dx, dy)
	}
	return StrokeTip{X: x, Y: y, DirX: dx, DirY: dy, Radius: r, Valid: true}
}

func estimateHatchTip(op Operation, p float64, reverse bool) StrokeTip {
	lines := strings.Split(op.Path, "\n")
	n := len(lines)
	if n == 0 {
		return StrokeTip{}
	}
	f := p * float64(n)
	full := int(math.Floor(f))
	frac := f - float64(full)
	idx := full
	if idx >= n {
		idx = n - 1
		frac = 1.0
	}
	if reverse {
		idx = max(0, n-1-idx)
	}
	segs, err := parsePath(lines[idx])
	if err != nil || len(segs) < 5 || segs[0].kind != "M" {
		return estimateFilledShapeTip(op, p, RevealContour, 0, true, reverse)
	}
	t := float32(clamp01(frac))
	if reverse {
		t = 1 - t
	}
	// Straight quad: M p0 L p1 L p2 L p3 Z
	if segs[1].kind == "L" && segs[2].kind == "L" && segs[3].kind == "L" {
		p0, p1, p2, p3 := segs[0].points[0], segs[1].points[0], segs[2].points[0], segs[3].points[0]
		a := point{(p0.x + p3.x) * 0.5, (p0.y + p3.y) * 0.5}
		b := point{(p1.x + p2.x) * 0.5, (p1.y + p2.y) * 0.5}
		pt := lerpPoint(a, b, t)
		dx, dy := float64(b.x-a.x), float64(b.y-a.y)
		if reverse {
			dx, dy = -dx, -dy
		}
		dx, dy = normalizeVec2(dx, dy)
		rad := max(1.0, math.Hypot(float64(p3.x-p0.x), float64(p3.y-p0.y))*0.5)
		return StrokeTip{X: float64(pt.x), Y: float64(pt.y), DirX: dx, DirY: dy, Radius: rad, Valid: true}
	}
	// Bowed cubic: M p0 C c1 c2 p1 L p2 C c3 c4 p3 Z
	if segs[1].kind == "C" && segs[2].kind == "L" && segs[3].kind == "C" {
		p0 := segs[0].points[0]
		c1, c2, p1 := segs[1].points[0], segs[1].points[1], segs[1].points[2]
		p2 := segs[2].points[0]
		c3, c4, p3 := segs[3].points[0], segs[3].points[1], segs[3].points[2]
		_, _, _, top, _, _, _ := splitCubic(p0, c1, c2, p1, t)
		_, _, _, bot, _, _, _ := splitCubic(p2, c3, c4, p3, 1-t)
		x := float64(top.x+bot.x) * 0.5
		y := float64(top.y+bot.y) * 0.5
		dx, dy := float64(p1.x-p0.x), float64(p1.y-p0.y)
		if reverse {
			dx, dy = -dx, -dy
		}
		dx, dy = normalizeVec2(dx, dy)
		rad := max(1.0, math.Hypot(float64(top.x-bot.x), float64(top.y-bot.y))*0.5)
		return StrokeTip{X: x, Y: y, DirX: dx, DirY: dy, Radius: rad, Valid: true}
	}
	return estimateFilledShapeTip(op, p, RevealContour, 0, true, reverse)
}

func estimatePressureTip(mark Mark, op Operation, p float64, reverse bool) StrokeTip {
	g, err := buildMarkGeom(mark, op)
	if err != nil || len(g.pressurePoints) == 0 {
		return StrokeTip{}
	}
	pts := g.pressurePoints
	maxW := mark.Pressure.MaxWidth
	if len(pts) == 1 || g.pressureTotal <= 1e-6 {
		return StrokeTip{
			X:      pts[0][0],
			Y:      pts[0][1],
			Radius: max(1.0, pts[0][2]*maxW*0.5),
			Valid:  true,
		}
	}
	target := p * g.pressureTotal
	if reverse {
		target = (1 - p) * g.pressureTotal
	}
	for i := 1; i < len(pts); i++ {
		s0, s1 := g.pressureCumLen[i-1], g.pressureCumLen[i]
		if target <= s1 || i == len(pts)-1 {
			segLen := s1 - s0
			t := 0.0
			if segLen > 1e-9 {
				t = clamp01((target - s0) / segLen)
			}
			sp := lerpPressure(pts[i-1], pts[i], t)
			dx, dy := pts[i][0]-pts[i-1][0], pts[i][1]-pts[i-1][1]
			if reverse {
				dx, dy = -dx, -dy
			}
			dx, dy = normalizeVec2(dx, dy)
			return StrokeTip{
				X:      sp[0],
				Y:      sp[1],
				DirX:   dx,
				DirY:   dy,
				Radius: max(1.0, sp[2]*maxW*0.5),
				Valid:  true,
			}
		}
	}
	last := pts[len(pts)-1]
	return StrokeTip{X: last[0], Y: last[1], Radius: max(1.0, last[2]*maxW*0.5), Valid: true}
}

func estimateUniformStrokeTip(op Operation, p float64, reverse bool) StrokeTip {
	segments, err := parseContours(op.Path, true)
	if err != nil {
		return StrokeTip{}
	}
	contours, totalLen := flattenContours(segments)
	if len(contours) == 0 {
		return StrokeTip{}
	}
	rad := max(1.0, float64(op.Stroke)*0.5)
	if totalLen <= 1e-6 {
		for _, c := range contours {
			if len(c.points) > 0 {
				return StrokeTip{X: float64(c.points[0].x), Y: float64(c.points[0].y), Radius: rad, Valid: true}
			}
		}
		return StrokeTip{}
	}
	target := p * totalLen
	if reverse {
		target = (1 - p) * totalLen
	}
	for ci, c := range contours {
		if len(c.points) == 0 {
			continue
		}
		if target > c.offset+c.length && ci < len(contours)-1 {
			continue
		}
		if len(c.points) == 1 || c.length <= 1e-6 {
			return StrokeTip{X: float64(c.points[0].x), Y: float64(c.points[0].y), Radius: rad, Valid: true}
		}
		local := clamp01((target-c.offset)/c.length) * c.length
		for i := 1; i < len(c.points); i++ {
			s0, s1 := c.cumLen[i-1], c.cumLen[i]
			if local <= s1 || i == len(c.points)-1 {
				segLen := s1 - s0
				t := float32(0)
				if segLen > 1e-9 {
					t = float32(clamp01((local - s0) / segLen))
				}
				u, v := c.points[i-1], c.points[i]
				pt := lerpPoint(u, v, t)
				dx, dy := float64(v.x-u.x), float64(v.y-u.y)
				if reverse {
					dx, dy = -dx, -dy
				}
				dx, dy = normalizeVec2(dx, dy)
				return StrokeTip{X: float64(pt.x), Y: float64(pt.y), DirX: dx, DirY: dy, Radius: rad, Valid: true}
			}
		}
	}
	lastC := contours[len(contours)-1]
	lastP := lastC.points[len(lastC.points)-1]
	return StrokeTip{X: float64(lastP.x), Y: float64(lastP.y), Radius: rad, Valid: true}
}

func estimateFilledShapeTip(op Operation, p float64, style RevealStyle, wipeAngleDeg float64, autoAngle, reverse bool) StrokeTip {
	segments, err := parseContours(op.Path, op.Stroke > 0)
	if err != nil {
		return StrokeTip{}
	}
	contours, _ := flattenContours(segments)
	var allPts []point
	for _, c := range contours {
		allPts = append(allPts, c.points...)
	}
	if len(allPts) == 0 {
		return StrokeTip{}
	}
	var sumX, sumY float64
	for _, pt := range allPts {
		sumX += float64(pt.x)
		sumY += float64(pt.y)
	}
	cx := sumX / float64(len(allPts))
	cy := sumY / float64(len(allPts))
	bounds := pointsBounds(allPts, 0)
	minDim := float64(min(max(bounds.Dx(), 1), max(bounds.Dy(), 1)))
	rad := min(max(minDim*0.10, 2.5), 16.0)

	if style == RevealFade || style == RevealPop {
		return StrokeTip{X: cx, Y: cy, Radius: rad, Valid: true}
	}
	if style == RevealRadial {
		var maxR float64
		for _, pt := range allPts {
			if d := math.Hypot(float64(pt.x)-cx, float64(pt.y)-cy); d > maxR {
				maxR = d
			}
		}
		rp := p
		if reverse {
			rp = 1 - p
		}
		angle := -math.Pi*0.25 + rp*math.Pi*1.15
		dist := rp * maxR * 0.65
		dx, dy := math.Cos(angle), math.Sin(angle)
		x := min(max(cx+dx*dist, float64(bounds.Min.X)), float64(bounds.Max.X))
		y := min(max(cy+dy*dist, float64(bounds.Min.Y)), float64(bounds.Max.Y))
		return StrokeTip{
			X:      x,
			Y:      y,
			DirX:   dx,
			DirY:   dy,
			Radius: rad,
			Valid:  true,
		}
	}

	// RevealWipe or RevealContour: glide cleanly along the moving sweep frontier inside the polygon.
	var dx, dy float64
	usePrincipal := style == RevealContour || (autoAngle && sanitizeFloat(wipeAngleDeg) == 0)
	if usePrincipal {
		_, angleDeg := pointsPCA(allPts)
		radAng := angleDeg * math.Pi / 180.0
		dx, dy = math.Cos(radAng), math.Sin(radAng)
		if dy < -1e-6 || (math.Abs(dy) <= 1e-6 && dx < 0) {
			dx, dy = -dx, -dy
		}
	} else {
		radAng := sanitizeFloat(wipeAngleDeg) * math.Pi / 180.0
		dx, dy = math.Cos(radAng), math.Sin(radAng)
	}
	if reverse {
		dx, dy = -dx, -dy
	}

	minP, maxP := math.Inf(1), math.Inf(-1)
	for _, pt := range allPts {
		proj := float64(pt.x)*dx + float64(pt.y)*dy
		if proj < minP {
			minP = proj
		}
		if proj > maxP {
			maxP = proj
		}
	}
	span := maxP - minP
	if span <= 1e-6 {
		return StrokeTip{X: cx, Y: cy, DirX: dx, DirY: dy, Radius: rad, Valid: true}
	}
	edge := minP + p*span
	// Intersect polygon edges with line x*dx + y*dy = edge so the brush stays strictly inside a filled span.
	perpX, perpY := -dy, dx
	var hits []float64
	for _, c := range contours {
		for i := 1; i < len(c.points); i++ {
			a, b := c.points[i-1], c.points[i]
			pa := float64(a.x)*dx + float64(a.y)*dy - edge
			pb := float64(b.x)*dx + float64(b.y)*dy - edge
			if (pa <= 0 && pb > 0) || (pb <= 0 && pa > 0) {
				denom := pa - pb
				t := 0.5
				if math.Abs(denom) > 1e-9 {
					t = clamp01(pa / denom)
				}
				ix := float64(a.x) + t*float64(b.x-a.x)
				iy := float64(a.y) + t*float64(b.y-a.y)
				hits = append(hits, ix*perpX+iy*perpY)
			}
		}
	}
	var x, y float64
	if len(hits) >= 2 {
		slices.Sort(hits)
		// Pick the widest even-odd filled interval [hits[2k], hits[2k+1]] so concave shapes never put the tip in empty space.
		bestLo, bestHi := hits[0], hits[1]
		bestSpan := bestHi - bestLo
		for k := 0; k+1 < len(hits); k += 2 {
			if spanQ := hits[k+1] - hits[k]; spanQ > bestSpan {
				bestSpan = spanQ
				bestLo, bestHi = hits[k], hits[k+1]
			}
		}
		midPerp := 0.5 * (bestLo + bestHi)
		if style == RevealWipe && bestSpan > 24 {
			midPerp += math.Sin(p*2.5*math.Pi) * bestSpan * 0.14
			midPerp = min(max(midPerp, bestLo), bestHi)
		}
		x = edge*dx + midPerp*perpX
		y = edge*dy + midPerp*perpY
	} else if len(hits) == 1 {
		x = edge*dx + hits[0]*perpX
		y = edge*dy + hits[0]*perpY
	} else {
		cProj := cx*dx + cy*dy
		x = cx + (edge-cProj)*dx
		y = cy + (edge-cProj)*dy
		x = min(max(x, float64(bounds.Min.X)), float64(bounds.Max.X))
		y = min(max(y, float64(bounds.Min.Y)), float64(bounds.Max.Y))
	}
	return StrokeTip{X: x, Y: y, DirX: dx, DirY: dy, Radius: rad, Valid: true}
}

func normalizeVec2(dx, dy float64) (float64, float64) {
	l := math.Hypot(dx, dy)
	if l <= 1e-9 || math.IsNaN(l) || math.IsInf(l, 0) {
		return 0, 0
	}
	return dx / l, dy / l
}
