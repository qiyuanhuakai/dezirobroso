package pilot

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"math"
	"slices"
	"sort"
	"strings"

	"dezirobroso/internal/jointcap"
	"dezirobroso/internal/partinpaint"
)

// VectorSplitMode identifies the upstream vector-native auto-splitting algorithm.
type VectorSplitMode string

const (
	VectorSplitCapsule    VectorSplitMode = "capsule"
	VectorSplitStrips     VectorSplitMode = "strips"
	VectorSplitCutline    VectorSplitMode = "cutline"
	VectorSplitPolygons   VectorSplitMode = "polygons"
	VectorSplitComponents VectorSplitMode = "components"
	VectorSplitUnderpaint VectorSplitMode = "underpaint"
)

// VectorClipMode controls how split regions clip vector marks without rasterizing.
type VectorClipMode string

const (
	VectorClipAuto    VectorClipMode = "auto"
	VectorClipMask    VectorClipMode = "mask"
	VectorClipPath    VectorClipMode = "clip"
	VectorClipBoolean VectorClipMode = "boolean"
)

// VectorPolygonRegion defines a single named vector polygon cut region.
type VectorPolygonRegion struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Path string `json:"path"`
}

// VectorSplitOptions configures PlanVectorSplit for one target layer or motion part.
type VectorSplitOptions struct {
	Target            string                `json:"target"`
	Mode              VectorSplitMode       `json:"mode"`
	ClipMode          VectorClipMode        `json:"clip_mode,omitempty"`
	Capsule           jointcap.Options      `json:"capsule,omitempty"`
	Count             int                   `json:"count,omitempty"`
	Direction         string                `json:"direction,omitempty"` // auto | vertical | horizontal
	AngleDeg          float64               `json:"angle_deg,omitempty"`
	OverlapPx         float64               `json:"overlap_px,omitempty"`
	FeatherPx         float32               `json:"feather_px,omitempty"`
	GapPx             float64               `json:"gap_px,omitempty"`
	Cutline           [][2]float64          `json:"cutline,omitempty"`
	Polygons          []VectorPolygonRegion `json:"polygons,omitempty"`
	Names             []string              `json:"names,omitempty"`
	OccluderTarget    string                `json:"occluder_target,omitempty"`
	Inpaint           partinpaint.Options   `json:"inpaint,omitempty"`
	GroupID           string                `json:"group_id,omitempty"`
	KeepSourceVisible bool                  `json:"keep_source_visible,omitempty"`
}

// VectorSplitChild represents one resulting pure-vector layer produced by PlanVectorSplit.
type VectorSplitChild struct {
	ID           string      `json:"id"`
	Name         string      `json:"name"`
	BlendMode    string      `json:"blend_mode,omitempty"`
	Group        string      `json:"group,omitempty"`
	VariantGroup string      `json:"variant_group,omitempty"`
	VariantName  string      `json:"variant_name,omitempty"`
	Opacity      *uint16     `json:"opacity_q16,omitempty"`
	Marks        []Mark      `json:"marks"`
	Mask         *AlphaMask  `json:"mask,omitempty"`
	PivotXY      *[2]float32 `json:"pivot_xy,omitempty"`
	Hidden       bool        `json:"hidden,omitempty"`
	Alternate    bool        `json:"alternate,omitempty"`
}

// VectorSplitResult holds the planned pure-vector shapes and child layers.
type VectorSplitResult struct {
	Mode               VectorSplitMode    `json:"mode"`
	ClipMode           VectorClipMode     `json:"clip_mode"`
	SourceLayerID      string             `json:"source_layer_id"`
	SourcePartID       string             `json:"source_part_id,omitempty"`
	Shapes             map[string]Shape   `json:"shapes,omitempty"`
	Children           []VectorSplitChild `json:"children"`
	InsertBeforeSource bool               `json:"insert_before_source,omitempty"`
	HideSource         bool               `json:"hide_source"`
	JointCenter        *[2]float64        `json:"joint_center,omitempty"`
	AxisDir            *[2]float64        `json:"axis_dir,omitempty"`
	RadiusPx           float64            `json:"radius_px,omitempty"`
	ZeroGapVerified    bool               `json:"zero_gap_verified,omitempty"`
	FilledPixels       int                `json:"filled_pixels,omitempty"`
	Warnings           []string           `json:"warnings,omitempty"`
}

// IsVectorLayer reports whether layer contains at least one mark and no embedded raster images.
func IsVectorLayer(l Layer) bool {
	if len(l.Marks) == 0 {
		return false
	}
	for _, m := range l.Marks {
		if m.Image != nil {
			return false
		}
	}
	return true
}

// cropToAlphaBounds crops img to its tight non-zero alpha bounding box.
func cropToAlphaBounds(img *image.NRGBA) (image.Rectangle, *image.NRGBA) {
	if img == nil || img.Bounds().Empty() {
		return image.Rectangle{}, nil
	}
	b := alphaBounds(img)
	if b.Empty() {
		return image.Rectangle{}, nil
	}
	crop := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(crop, crop.Bounds(), img, b.Min, draw.Src)
	return b, crop
}

// ResolveLayerOrMotionPart resolves a target ID or name against enabled MotionParts first
// (returning the primary owning layer and motion part ID), then falls back to Revision.Layers.
func ResolveLayerOrMotionPart(rev Revision, target string) (layerIdx int, layer Layer, motionPartID string, err error) {
	t := strings.TrimSpace(target)
	if t == "" {
		return -1, Layer{}, "", fmt.Errorf("E_SCHEMA: target layer or motion part id is required")
	}

	if len(rev.MotionParts) > 0 {
		for _, mp := range rev.MotionParts {
			if !mp.ExportEnabled {
				continue
			}
			if mp.ID == t || strings.EqualFold(mp.Name, t) {
				layerIDs := resolveSourceLayerIDsForPart(rev, mp)
				if len(layerIDs) > 0 {
					for i, l := range rev.Layers {
						if l.ID == layerIDs[0] {
							return i, l, mp.ID, nil
						}
					}
				}
				break
			}
		}
	}

	for i, l := range rev.Layers {
		if l.ID == t {
			return i, l, "", nil
		}
	}
	for i, l := range rev.Layers {
		if strings.EqualFold(l.Name, t) {
			return i, l, "", nil
		}
	}
	return -1, Layer{}, "", fmt.Errorf("E_SCHEMA: layer or enabled motion part %q not found", t)
}

func resolveVectorClipMode(mode VectorClipMode, featherPx float32) VectorClipMode {
	switch strings.ToLower(strings.TrimSpace(string(mode))) {
	case string(VectorClipMask):
		return VectorClipMask
	case string(VectorClipPath):
		return VectorClipPath
	case string(VectorClipBoolean):
		return VectorClipBoolean
	default:
		if featherPx > 0 {
			return VectorClipMask
		}
		return VectorClipPath
	}
}

// PlanVectorSplit computes a pure-vector layer split (zero Mark.Image) for opts.Target.
func PlanVectorSplit(ctx context.Context, rev Revision, opts VectorSplitOptions) (*VectorSplitResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	_, srcLayer, mpID, err := ResolveLayerOrMotionPart(rev, opts.Target)
	if err != nil {
		return nil, err
	}
	if !IsVectorLayer(srcLayer) {
		return nil, fmt.Errorf("E_SCHEMA: layer %q is not a pure vector layer (contains raster image marks or is empty)", srcLayer.ID)
	}

	mode := VectorSplitMode(strings.ToLower(strings.TrimSpace(string(opts.Mode))))
	if mode == "" {
		mode = VectorSplitCapsule
	}

	group := strings.TrimSpace(opts.GroupID)
	if group == "" {
		group = srcLayer.Group
	}

	switch mode {
	case VectorSplitCapsule:
		return planVectorCapsule(ctx, rev, srcLayer, mpID, group, opts)
	case VectorSplitStrips:
		return planVectorStrips(ctx, rev, srcLayer, mpID, group, opts)
	case VectorSplitCutline:
		return planVectorCutline(ctx, rev, srcLayer, mpID, group, opts)
	case VectorSplitPolygons:
		return planVectorPolygons(ctx, rev, srcLayer, mpID, group, opts)
	case VectorSplitComponents:
		return planVectorComponents(rev, srcLayer, mpID, group, opts)
	case VectorSplitUnderpaint:
		return planVectorUnderpaint(ctx, rev, srcLayer, mpID, group, opts)
	default:
		return nil, fmt.Errorf("E_SCHEMA: unsupported vector split mode %q (expected capsule|strips|cutline|polygons|components|underpaint)", opts.Mode)
	}
}

type fRect struct {
	minX, minY, maxX, maxY float64
	valid                  bool
}

func (r fRect) expand(pad float64) fRect {
	if !r.valid {
		return r
	}
	return fRect{minX: r.minX - pad, minY: r.minY - pad, maxX: r.maxX + pad, maxY: r.maxY + pad, valid: true}
}

func (r fRect) intersects(o fRect) bool {
	if !r.valid || !o.valid {
		return true
	}
	return r.minX <= o.maxX && r.maxX >= o.minX && r.minY <= o.maxY && r.maxY >= o.minY
}

func (r fRect) union(o fRect) fRect {
	if !r.valid {
		return o
	}
	if !o.valid {
		return r
	}
	return fRect{
		minX:  min(r.minX, o.minX),
		minY:  min(r.minY, o.minY),
		maxX:  max(r.maxX, o.maxX),
		maxY:  max(r.maxY, o.maxY),
		valid: true,
	}
}

func (r fRect) intersect(o fRect) fRect {
	if !r.valid {
		return o
	}
	if !o.valid {
		return r
	}
	nx0, ny0 := max(r.minX, o.minX), max(r.minY, o.minY)
	nx1, ny1 := min(r.maxX, o.maxX), min(r.maxY, o.maxY)
	if nx1 < nx0 || ny1 < ny0 {
		return fRect{minX: nx0, minY: ny0, maxX: nx0, maxY: ny0, valid: true}
	}
	return fRect{minX: nx0, minY: ny0, maxX: nx1, maxY: ny1, valid: true}
}

func (r fRect) center() (float64, float64) {
	return (r.minX + r.maxX) * 0.5, (r.minY + r.maxY) * 0.5
}

func pathStaticBounds(path string) fRect {
	if strings.TrimSpace(path) == "" {
		return fRect{}
	}
	segs, err := parseContours(path, true)
	if err != nil || len(segs) == 0 {
		return fRect{}
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	found := false
	for _, s := range segs {
		cnt := pathPointCount(s.kind)
		for i := 0; i < cnt && i < len(s.points); i++ {
			p := s.points[i]
			x, y := float64(p.x), float64(p.y)
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x > maxX {
				maxX = x
			}
			if y > maxY {
				maxY = y
			}
			found = true
		}
	}
	if !found {
		return fRect{}
	}
	return fRect{minX: minX, minY: minY, maxX: maxX, maxY: maxY, valid: true}
}

func markStaticBounds(rev Revision, m Mark) fRect {
	p := m.Path
	if m.OverridePath != "" {
		p = m.OverridePath
	} else if p == "" && m.Source != "" {
		if sh, ok := rev.Shapes[m.Source]; ok {
			p = sh.Path
		}
	}
	b := pathStaticBounds(p)
	if m.Clip != "" {
		if sh, ok := rev.Shapes[m.Clip]; ok {
			cb := pathStaticBounds(sh.Path)
			if cb.valid {
				b = b.intersect(cb)
			}
		}
	}
	for _, cid := range m.Clips {
		if sh, ok := rev.Shapes[cid]; ok {
			cb := pathStaticBounds(sh.Path)
			if cb.valid {
				b = b.intersect(cb)
			}
		}
	}
	if b.valid {
		pad := max(float64(m.Stroke)*0.5, float64(m.BlurRadius)*3.0)
		if pad > 0 {
			b = b.expand(pad)
		}
	}
	return b
}

func cloneMarkForChild(m Mark, suffix string, idx int) Mark {
	cp := m
	if m.ID != "" {
		cp.ID = fmt.Sprintf("%s_%s_%d", m.ID, suffix, idx)
	}
	if m.Clips != nil {
		cp.Clips = slices.Clone(m.Clips)
	}
	if m.OccludedBy != nil {
		cp.OccludedBy = slices.Clone(m.OccludedBy)
	}
	if m.StrokeDash != nil {
		cp.StrokeDash = slices.Clone(m.StrokeDash)
	}
	if m.Gradient != nil {
		cp.Gradient = m.Gradient.Clone()
	}
	if m.Mask != nil {
		cp.Mask = m.Mask.Clone()
	}
	if m.Opacity != nil {
		v := *m.Opacity
		cp.Opacity = &v
	}
	return cp
}

func buildClippedVectorChild(
	rev Revision,
	src Layer,
	childID, childName, group string,
	regionPath string,
	clipMode VectorClipMode,
	featherPx float32,
	shapeOut map[string]Shape,
	warnings *[]string,
) VectorSplitChild {
	shapeID := "vsplit_" + childID
	regBounds := pathStaticBounds(regionPath).expand(float64(featherPx)*3.0 + 8.0)

	child := VectorSplitChild{
		ID:           childID,
		Name:         childName,
		BlendMode:    src.BlendMode,
		Group:        group,
		VariantGroup: src.VariantGroup,
		VariantName:  src.VariantName,
	}
	if src.Opacity != nil {
		op := *src.Opacity
		child.Opacity = &op
	}

	var childMarks []Mark
	needLayerMaskFallback := false
	for i, m := range src.Marks {
		mb := markStaticBounds(rev, m)
		if mb.valid && regBounds.valid && !mb.intersects(regBounds) {
			continue
		}
		cm := cloneMarkForChild(m, childID, i+1)
		switch clipMode {
		case VectorClipPath:
			if len(cm.Clips) < MaxClipShapes && cm.Clip != shapeID && !slices.Contains(cm.Clips, shapeID) {
				cm.Clips = append(cm.Clips, shapeID)
			} else {
				needLayerMaskFallback = true
			}
		case VectorClipBoolean:
			applied := false
			if cm.Stroke == 0 && cm.Path != "" && cm.OverridePath == "" {
				if outPath, err := BooleanPath(cm.Path, regionPath, BoolIntersect); err == nil && strings.TrimSpace(outPath) != "" {
					cm.Path = outPath
					applied = true
				} else if err != nil && warnings != nil && !strings.Contains(err.Error(), "empty") {
					*warnings = append(*warnings, fmt.Sprintf("boolean clip fallback to clip path on mark %q: %v", m.ID, err))
				} else if err != nil && strings.Contains(err.Error(), "empty") {
					continue
				}
			}
			if !applied {
				if len(cm.Clips) < MaxClipShapes && cm.Clip != shapeID && !slices.Contains(cm.Clips, shapeID) {
					cm.Clips = append(cm.Clips, shapeID)
				} else {
					needLayerMaskFallback = true
				}
			}
		}
		childMarks = append(childMarks, cm)
	}

	if clipMode == VectorClipMask || needLayerMaskFallback {
		finalShapeID := shapeID
		finalPath := regionPath
		if src.Mask != nil && src.Mask.Kind == MaskShape {
			oldPath := src.Mask.Path
			if oldPath == "" && src.Mask.Shape != "" {
				oldPath = rev.Shapes[src.Mask.Shape].Path
			}
			if oldPath != "" {
				if inter, err := BooleanPath(oldPath, regionPath, BoolIntersect); err == nil && strings.TrimSpace(inter) != "" {
					finalPath = inter
				} else if warnings != nil {
					*warnings = append(*warnings, fmt.Sprintf("layer %q already has shape mask; keeping split mask without boolean intersection", src.ID))
				}
			}
		}
		shapeOut[finalShapeID] = Shape{Path: finalPath}
		f := featherPx
		if clipMode != VectorClipMask {
			f = 0
		}
		child.Mask = &AlphaMask{
			Kind:    MaskShape,
			Shape:   finalShapeID,
			Feather: f,
		}
	} else if src.Mask != nil {
		child.Mask = src.Mask.Clone()
	}

	// Register clip shape if any mark references shapeID.
	usesShape := false
	for _, cm := range childMarks {
		if slices.Contains(cm.Clips, shapeID) {
			usesShape = true
			break
		}
	}
	if usesShape {
		shapeOut[shapeID] = Shape{Path: regionPath}
	}

	child.Marks = childMarks
	return child
}

// buildCapsuleHalfPath builds a closed analytical half-plane path with a semicircular
// endcap of radius centered at center along axis (+axis for distal, -axis for proximal).
// Uses two exact 90° cubic Bézier segments (kappa = 0.552284749831) for the semicircle.
func buildCapsuleHalfPath(center, axis [2]float64, radius, extent float64, isProximal bool) string {
	ax, ay := axis[0], axis[1]
	l := math.Hypot(ax, ay)
	if l < 1e-6 {
		ax, ay = 0, 1
	} else {
		ax, ay = ax/l, ay/l
	}
	// Unit perpendicular pointing left of axis.
	px, py := -ay, ax
	// dir points into the kept half-plane; opp points toward the rounded cap bulge.
	dir := 1.0
	if isProximal {
		dir = -1.0
	}
	dx, dy := ax*dir, ay*dir
	ox, oy := -dx, -dy

	cx, cy := center[0], center[1]
	const kappa = 0.5522847498307975

	// Semicircle starts at P0 = C + p*R, peaks at P1 = C + o*R, ends at P2 = C - p*R.
	p0x, p0y := cx+px*radius, cy+py*radius
	p1x, p1y := cx+ox*radius, cy+oy*radius
	p2x, p2y := cx-px*radius, cy-py*radius

	c1x, c1y := p0x+ox*radius*kappa, p0y+oy*radius*kappa
	c2x, c2y := p1x+px*radius*kappa, p1y+py*radius*kappa
	c3x, c3y := p1x-px*radius*kappa, p1y-py*radius*kappa
	c4x, c4y := p2x+ox*radius*kappa, p2y+oy*radius*kappa

	// Far box edges enclosing the entire half-plane.
	f1x, f1y := cx-px*extent+dx*extent, cy-py*extent+dy*extent
	f2x, f2y := cx+px*extent+dx*extent, cy+py*extent+dy*extent
	s1x, s1y := cx-px*extent, cy-py*extent
	s2x, s2y := cx+px*extent, cy+py*extent

	return fmt.Sprintf(
		"M %.2f %.2f L %.2f %.2f C %.2f %.2f %.2f %.2f %.2f %.2f C %.2f %.2f %.2f %.2f %.2f %.2f L %.2f %.2f L %.2f %.2f L %.2f %.2f Z",
		s2x, s2y,
		p0x, p0y,
		c1x, c1y, c2x, c2y, p1x, p1y,
		c3x, c3y, c4x, c4y, p2x, p2y,
		s1x, s1y,
		f1x, f1y,
		f2x, f2y,
	)
}

func buildCirclePath(cx, cy, r float64) string {
	const kappa = 0.5522847498307975
	k := r * kappa
	return fmt.Sprintf(
		"M %.2f %.2f C %.2f %.2f %.2f %.2f %.2f %.2f C %.2f %.2f %.2f %.2f %.2f %.2f C %.2f %.2f %.2f %.2f %.2f %.2f C %.2f %.2f %.2f %.2f %.2f %.2f Z",
		cx+r, cy,
		cx+r, cy+k, cx+k, cy+r, cx, cy+r,
		cx-k, cy+r, cx-r, cy+k, cx-r, cy,
		cx-r, cy-k, cx-k, cy-r, cx, cy-r,
		cx+k, cy-r, cx+r, cy-k, cx+r, cy,
	)
}

func buildLensCreasePath(center, axis [2]float64, halfWidth, halfThick float64) string {
	ax, ay := axis[0], axis[1]
	l := math.Hypot(ax, ay)
	if l < 1e-6 {
		ax, ay = 0, 1
	} else {
		ax, ay = ax/l, ay/l
	}
	px, py := -ay, ax
	cx, cy := center[0], center[1]

	lx, ly := cx-px*halfWidth, cy-py*halfWidth
	rx, ry := cx+px*halfWidth, cy+py*halfWidth
	ux, uy := cx-ax*halfThick*1.35, cy-ay*halfThick*1.35
	dx, dy := cx+ax*halfThick*1.35, cy+ay*halfThick*1.35
	return fmt.Sprintf(
		"M %.2f %.2f Q %.2f %.2f %.2f %.2f Q %.2f %.2f %.2f %.2f Z",
		lx, ly, ux, uy, rx, ry, dx, dy, lx, ly,
	)
}

func buildRectPath(x0, y0, x1, y1 float64) string {
	return fmt.Sprintf("M %.2f %.2f L %.2f %.2f L %.2f %.2f L %.2f %.2f Z", x0, y0, x1, y0, x1, y1, x0, y1)
}

func buildPolygonPath(pts [][2]float64) string {
	if len(pts) < 3 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "M %.2f %.2f", pts[0][0], pts[0][1])
	for _, p := range pts[1:] {
		fmt.Fprintf(&b, " L %.2f %.2f", p[0], p[1])
	}
	b.WriteString(" Z")
	return b.String()
}

func planVectorCapsule(ctx context.Context, rev Revision, src Layer, mpID, group string, opts VectorSplitOptions) (*VectorSplitResult, error) {
	fullImg, err := RenderDrawingAtScale(ctx, rev, src.ID, 1)
	if err != nil {
		return nil, err
	}
	crop, cropImg := cropToAlphaBounds(fullImg)
	if crop.Empty() || cropImg == nil {
		return nil, fmt.Errorf("E_SCHEMA: vector layer %q renders empty pixels", src.ID)
	}

	capOpts := opts.Capsule
	if capOpts.Kind == "" && capOpts.OverlapRatio == 0 && capOpts.FeatherPx == 0 && capOpts.BleedMarginPx == 0 && !capOpts.GenerateCrease && capOpts.CreaseOpacity == 0 {
		capOpts = jointcap.DefaultOptions()
	}
	// Convert explicit canvas-space JointCenter to crop-local space when provided.
	if !capOpts.AutoCenter && (capOpts.JointCenter[0] != 0 || capOpts.JointCenter[1] != 0) {
		capOpts.JointCenter = [2]float64{
			capOpts.JointCenter[0] - float64(crop.Min.X),
			capOpts.JointCenter[1] - float64(crop.Min.Y),
		}
	}

	capRes, err := jointcap.SplitJointCapsule(cropImg, capOpts)
	if err != nil {
		return nil, fmt.Errorf("E_INOCHI_RIG: vector capsule split for %q: %w", src.ID, err)
	}

	canvasCenter := [2]float64{
		float64(crop.Min.X) + capRes.JointCenter[0],
		float64(crop.Min.Y) + capRes.JointCenter[1],
	}
	axis := capRes.AxisDir
	radius := capRes.RadiusPx
	extent := math.Hypot(float64(rev.Width), float64(rev.Height)) + radius*2 + 64

	feather := opts.FeatherPx
	if feather == 0 && opts.ClipMode != VectorClipPath && opts.ClipMode != VectorClipBoolean {
		if capOpts.FeatherPx > 0 {
			feather = float32(capOpts.FeatherPx)
		} else {
			feather = 2.0
		}
	}
	clipMode := resolveVectorClipMode(opts.ClipMode, feather)

	proxID, distID, creaseID := src.ID+"_proximal", src.ID+"_distal", src.ID+"_crease"
	if len(opts.Names) >= 1 && strings.TrimSpace(opts.Names[0]) != "" {
		proxID = strings.TrimSpace(opts.Names[0])
	}
	if len(opts.Names) >= 2 && strings.TrimSpace(opts.Names[1]) != "" {
		distID = strings.TrimSpace(opts.Names[1])
	}
	if len(opts.Names) >= 3 && strings.TrimSpace(opts.Names[2]) != "" {
		creaseID = strings.TrimSpace(opts.Names[2])
	}

	shapes := make(map[string]Shape)
	var warnings []string

	proxPath := buildCapsuleHalfPath(canvasCenter, axis, radius, extent, true)
	distPath := buildCapsuleHalfPath(canvasCenter, axis, radius, extent, false)

	proxChild := buildClippedVectorChild(rev, src, proxID, proxID, group, proxPath, clipMode, feather, shapes, &warnings)
	distChild := buildClippedVectorChild(rev, src, distID, distID, group, distPath, clipMode, feather, shapes, &warnings)
	pivot := [2]float32{float32(canvasCenter[0]), float32(canvasCenter[1])}
	distChild.PivotXY = &pivot

	children := []VectorSplitChild{proxChild, distChild}

	if capOpts.GenerateCrease {
		cc := capOpts.CreaseColor
		if cc == [3]uint8{0, 0, 0} {
			cc = [3]uint8{96, 70, 92}
		}
		co := capOpts.CreaseOpacity
		if co <= 0 {
			co = 0.38
		}
		opQ := uint16(math.Round(clampF64(co, 0.05, 1.0) * 65535))
		circleID := "vsplit_" + creaseID + "_clip"
		shapes[circleID] = Shape{Path: buildCirclePath(canvasCenter[0], canvasCenter[1], max(radius*1.05, 4))}
		halfW := max(capRes.LimbWidthPx*0.36, 4)
		halfT := max(radius*0.12, 1.8)
		blur := float32(clampF64(radius*0.18, 1.5, 8.0))
		creaseChild := VectorSplitChild{
			ID:        creaseID,
			Name:      creaseID,
			BlendMode: "multiply",
			Group:     group,
			Alternate: true,
			Marks: []Mark{{
				ID:         creaseID + "-mark",
				Stage:      Shade,
				Path:       buildLensCreasePath(canvasCenter, axis, halfW, halfT),
				Clip:       circleID,
				Color:      fmt.Sprintf("#%02x%02x%02x", cc[0], cc[1], cc[2]),
				Opacity:    &opQ,
				BlurRadius: blur,
			}},
		}
		children = append(children, creaseChild)
	}

	return &VectorSplitResult{
		Mode:            VectorSplitCapsule,
		ClipMode:        clipMode,
		SourceLayerID:   src.ID,
		SourcePartID:    mpID,
		Shapes:          shapes,
		Children:        children,
		HideSource:      !opts.KeepSourceVisible,
		JointCenter:     &canvasCenter,
		AxisDir:         &axis,
		RadiusPx:        radius,
		ZeroGapVerified: capRes.ZeroGapVerified,
		Warnings:        warnings,
	}, nil
}

func planVectorStrips(ctx context.Context, rev Revision, src Layer, mpID, group string, opts VectorSplitOptions) (*VectorSplitResult, error) {
	count := opts.Count
	if count <= 0 {
		count = 3
	}
	if count < 2 {
		return nil, fmt.Errorf("E_SCHEMA: strips split requires count >= 2, got %d", count)
	}
	if count > 32 {
		count = 32
	}

	fullImg, err := RenderDrawingAtScale(ctx, rev, src.ID, 1)
	if err != nil {
		return nil, err
	}
	b := alphaBounds(fullImg)
	if b.Empty() {
		return nil, fmt.Errorf("E_SCHEMA: vector layer %q renders empty pixels", src.ID)
	}

	dir := strings.ToLower(strings.TrimSpace(opts.Direction))
	if dir == "" || dir == "auto" {
		if float64(b.Dx()) >= float64(b.Dy())*0.45 {
			dir = "vertical"
		} else {
			dir = "horizontal"
		}
	}
	if dir != "vertical" && dir != "horizontal" {
		return nil, fmt.Errorf("E_SCHEMA: invalid strips direction %q (expected auto|vertical|horizontal)", opts.Direction)
	}

	overlap := opts.OverlapPx
	if overlap <= 0 {
		overlap = 6.0
	}
	feather := opts.FeatherPx
	if feather == 0 && opts.ClipMode != VectorClipPath && opts.ClipMode != VectorClipBoolean {
		feather = 1.5
	}
	clipMode := resolveVectorClipMode(opts.ClipMode, feather)

	// Compute alpha-mass-balanced cut positions along the strip axis.
	var spanLen int
	var mass []int64
	var origin int
	if dir == "vertical" {
		spanLen = b.Dx()
		origin = b.Min.X
		mass = make([]int64, spanLen)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if fullImg.NRGBAAt(x, y).A > 8 {
					mass[x-origin]++
				}
			}
		}
	} else {
		spanLen = b.Dy()
		origin = b.Min.Y
		mass = make([]int64, spanLen)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if fullImg.NRGBAAt(x, y).A > 8 {
					mass[y-origin]++
				}
			}
		}
	}

	var totalMass int64
	for _, m := range mass {
		totalMass += m
	}
	cuts := make([]float64, count+1)
	cuts[0] = float64(origin)
	cuts[count] = float64(origin + spanLen)
	if totalMass > 0 {
		var cum int64
		ci := 1
		for i, m := range mass {
			cum += m
			target := (totalMass * int64(ci)) / int64(count)
			if ci < count && cum >= target {
				cuts[ci] = float64(origin + i + 1)
				ci++
			}
		}
		for ; ci < count; ci++ {
			cuts[ci] = float64(origin) + float64(spanLen)*float64(ci)/float64(count)
		}
	} else {
		for ci := 1; ci < count; ci++ {
			cuts[ci] = float64(origin) + float64(spanLen)*float64(ci)/float64(count)
		}
	}

	shapes := make(map[string]Shape)
	var warnings []string
	var children []VectorSplitChild
	const perpPad = 32.0

	for i := 0; i < count; i++ {
		c0, c1 := cuts[i], cuts[i+1]
		if i > 0 {
			c0 -= overlap * 0.5
		} else {
			c0 -= perpPad
		}
		if i < count-1 {
			c1 += overlap * 0.5
		} else {
			c1 += perpPad
		}
		var regionPath string
		if dir == "vertical" {
			regionPath = buildRectPath(c0, float64(b.Min.Y)-perpPad, c1, float64(b.Max.Y)+perpPad)
		} else {
			regionPath = buildRectPath(float64(b.Min.X)-perpPad, c0, float64(b.Max.X)+perpPad, c1)
		}
		cid := fmt.Sprintf("%s_strip_%d", src.ID, i+1)
		if i < len(opts.Names) && strings.TrimSpace(opts.Names[i]) != "" {
			cid = strings.TrimSpace(opts.Names[i])
		}
		child := buildClippedVectorChild(rev, src, cid, cid, group, regionPath, clipMode, feather, shapes, &warnings)
		if len(child.Marks) == 0 {
			warnings = append(warnings, fmt.Sprintf("skipped empty strip %q", cid))
			continue
		}
		children = append(children, child)
	}
	if len(children) == 0 {
		return nil, fmt.Errorf("E_SCHEMA: strips split for %q produced no non-empty child layers", src.ID)
	}

	return &VectorSplitResult{
		Mode:          VectorSplitStrips,
		ClipMode:      clipMode,
		SourceLayerID: src.ID,
		SourcePartID:  mpID,
		Shapes:        shapes,
		Children:      children,
		HideSource:    !opts.KeepSourceVisible,
		Warnings:      warnings,
	}, nil
}

func planVectorCutline(ctx context.Context, rev Revision, src Layer, mpID, group string, opts VectorSplitOptions) (*VectorSplitResult, error) {
	if len(opts.Cutline) < 2 {
		return nil, fmt.Errorf("E_SCHEMA: cutline split requires at least 2 points")
	}
	extent := math.Hypot(float64(rev.Width), float64(rev.Height)) + 128
	overlap := opts.OverlapPx
	if overlap <= 0 {
		overlap = 4.0
	}
	feather := opts.FeatherPx
	clipMode := resolveVectorClipMode(opts.ClipMode, feather)

	pts := make([][2]float64, len(opts.Cutline))
	copy(pts, opts.Cutline)
	// Extend start and end rays far past canvas bounds.
	startDir := unit2(pts[0][0]-pts[1][0], pts[0][1]-pts[1][1])
	endDir := unit2(pts[len(pts)-1][0]-pts[len(pts)-2][0], pts[len(pts)-1][1]-pts[len(pts)-2][1])
	extStart := [2]float64{pts[0][0] + startDir[0]*extent, pts[0][1] + startDir[1]*extent}
	extEnd := [2]float64{pts[len(pts)-1][0] + endDir[0]*extent, pts[len(pts)-1][1] + endDir[1]*extent}

	line := make([][2]float64, 0, len(pts)+2)
	line = append(line, extStart)
	line = append(line, pts...)
	line = append(line, extEnd)

	// Offset normals for overlap.
	buildHalf := func(sign float64) string {
		half := make([][2]float64, 0, len(line)+2)
		for i, p := range line {
			var dx, dy float64
			if i == 0 {
				dx, dy = line[1][0]-p[0], line[1][1]-p[1]
			} else if i == len(line)-1 {
				dx, dy = p[0]-line[i-1][0], p[1]-line[i-1][1]
			} else {
				dx, dy = line[i+1][0]-line[i-1][0], line[i+1][1]-line[i-1][1]
			}
			u := unit2(dx, dy)
			nx, ny := -u[1]*sign, u[0]*sign
			half = append(half, [2]float64{p[0] - nx*overlap*0.5, p[1] - ny*overlap*0.5})
		}
		eu := unit2(line[len(line)-1][0]-line[0][0], line[len(line)-1][1]-line[0][1])
		nx, ny := -eu[1]*sign, eu[0]*sign
		half = append(half,
			[2]float64{line[len(line)-1][0] + nx*extent, line[len(line)-1][1] + ny*extent},
			[2]float64{line[0][0] + nx*extent, line[0][1] + ny*extent},
		)
		return buildPolygonPath(half)
	}

	idA, idB := src.ID+"_side_a", src.ID+"_side_b"
	if len(opts.Names) >= 1 && strings.TrimSpace(opts.Names[0]) != "" {
		idA = strings.TrimSpace(opts.Names[0])
	}
	if len(opts.Names) >= 2 && strings.TrimSpace(opts.Names[1]) != "" {
		idB = strings.TrimSpace(opts.Names[1])
	}

	shapes := make(map[string]Shape)
	var warnings []string
	childA := buildClippedVectorChild(rev, src, idA, idA, group, buildHalf(1), clipMode, feather, shapes, &warnings)
	childB := buildClippedVectorChild(rev, src, idB, idB, group, buildHalf(-1), clipMode, feather, shapes, &warnings)
	return &VectorSplitResult{
		Mode:          VectorSplitCutline,
		ClipMode:      clipMode,
		SourceLayerID: src.ID,
		SourcePartID:  mpID,
		Shapes:        shapes,
		Children:      []VectorSplitChild{childA, childB},
		HideSource:    !opts.KeepSourceVisible,
		Warnings:      warnings,
	}, nil
}

func planVectorPolygons(ctx context.Context, rev Revision, src Layer, mpID, group string, opts VectorSplitOptions) (*VectorSplitResult, error) {
	if len(opts.Polygons) == 0 {
		return nil, fmt.Errorf("E_SCHEMA: polygons split requires at least one polygon region")
	}
	feather := opts.FeatherPx
	clipMode := resolveVectorClipMode(opts.ClipMode, feather)
	shapes := make(map[string]Shape)
	var warnings []string
	var children []VectorSplitChild

	for i, poly := range opts.Polygons {
		if _, err := parseContours(poly.Path, false); err != nil {
			return nil, fmt.Errorf("E_SCHEMA: polygon %d (%q) invalid path: %w", i, poly.ID, err)
		}
		cid := strings.TrimSpace(poly.ID)
		if cid == "" {
			cid = fmt.Sprintf("%s_poly_%d", src.ID, i+1)
		}
		cname := strings.TrimSpace(poly.Name)
		if cname == "" {
			cname = cid
		}
		child := buildClippedVectorChild(rev, src, cid, cname, group, poly.Path, clipMode, feather, shapes, &warnings)
		if len(child.Marks) == 0 {
			warnings = append(warnings, fmt.Sprintf("skipped empty polygon region %q", cid))
			continue
		}
		children = append(children, child)
	}
	if len(children) == 0 {
		return nil, fmt.Errorf("E_SCHEMA: polygons split for %q produced no non-empty child layers", src.ID)
	}
	return &VectorSplitResult{
		Mode:          VectorSplitPolygons,
		ClipMode:      clipMode,
		SourceLayerID: src.ID,
		SourcePartID:  mpID,
		Shapes:        shapes,
		Children:      children,
		HideSource:    !opts.KeepSourceVisible,
		Warnings:      warnings,
	}, nil
}

func planVectorComponents(rev Revision, src Layer, mpID, group string, opts VectorSplitOptions) (*VectorSplitResult, error) {
	n := len(src.Marks)
	if n < 2 {
		return nil, fmt.Errorf("E_SCHEMA: components split requires at least 2 marks in %q, got %d", src.ID, n)
	}
	gap := opts.GapPx
	if gap <= 0 {
		gap = 2.0
	}

	bounds := make([]fRect, n)
	var overall fRect
	for i, m := range src.Marks {
		b := markStaticBounds(rev, m)
		bounds[i] = b
		overall = overall.union(b)
	}

	var clusters [][]int
	if opts.Count >= 2 && opts.Count <= n {
		order := make([]int, n)
		for i := range order {
			order[i] = i
		}
		useX := !overall.valid || (overall.maxX-overall.minX) >= (overall.maxY-overall.minY)
		sort.SliceStable(order, func(a, b int) bool {
			ax, ay := bounds[order[a]].center()
			bx, by := bounds[order[b]].center()
			if useX {
				return ax < bx
			}
			return ay < by
		})
		clusters = make([][]int, opts.Count)
		for pos, idx := range order {
			bucket := (pos * opts.Count) / n
			clusters[bucket] = append(clusters[bucket], idx)
		}
	} else {
		parent := make([]int, n)
		for i := range parent {
			parent[i] = i
		}
		var find func(int) int
		find = func(x int) int {
			if parent[x] != x {
				parent[x] = find(parent[x])
			}
			return parent[x]
		}
		union := func(a, b int) {
			ra, rb := find(a), find(b)
			if ra != rb {
				parent[rb] = ra
			}
		}
		for i := 0; i < n; i++ {
			bi := bounds[i].expand(gap)
			for j := i + 1; j < n; j++ {
				if bounds[i].valid && bounds[j].valid && bi.intersects(bounds[j].expand(gap)) {
					union(i, j)
				}
			}
		}
		byRoot := make(map[int][]int)
		var roots []int
		for i := 0; i < n; i++ {
			r := find(i)
			if _, ok := byRoot[r]; !ok {
				roots = append(roots, r)
			}
			byRoot[r] = append(byRoot[r], i)
		}
		for _, r := range roots {
			clusters = append(clusters, byRoot[r])
		}
		useX := !overall.valid || (overall.maxX-overall.minX) >= (overall.maxY-overall.minY)
		sort.SliceStable(clusters, func(a, b int) bool {
			var ba, bb fRect
			for _, i := range clusters[a] {
				ba = ba.union(bounds[i])
			}
			for _, i := range clusters[b] {
				bb = bb.union(bounds[i])
			}
			ax, ay := ba.center()
			bx, by := bb.center()
			if useX {
				return ax < bx
			}
			return ay < by
		})
	}

	var children []VectorSplitChild
	for ci, idxs := range clusters {
		if len(idxs) == 0 {
			continue
		}
		sort.Ints(idxs)
		cid := fmt.Sprintf("%s_comp_%d", src.ID, ci+1)
		if ci < len(opts.Names) && strings.TrimSpace(opts.Names[ci]) != "" {
			cid = strings.TrimSpace(opts.Names[ci])
		}
		var marks []Mark
		for k, mi := range idxs {
			marks = append(marks, cloneMarkForChild(src.Marks[mi], cid, k+1))
		}
		child := VectorSplitChild{
			ID:           cid,
			Name:         cid,
			BlendMode:    src.BlendMode,
			Group:        group,
			VariantGroup: src.VariantGroup,
			VariantName:  src.VariantName,
			Marks:        marks,
			Mask:         src.Mask.Clone(),
		}
		if src.Opacity != nil {
			op := *src.Opacity
			child.Opacity = &op
		}
		children = append(children, child)
	}

	return &VectorSplitResult{
		Mode:          VectorSplitComponents,
		ClipMode:      VectorClipPath,
		SourceLayerID: src.ID,
		SourcePartID:  mpID,
		Children:      children,
		HideSource:    !opts.KeepSourceVisible,
	}, nil
}

func planVectorUnderpaint(ctx context.Context, rev Revision, src Layer, mpID, group string, opts VectorSplitOptions) (*VectorSplitResult, error) {
	inRes, unionRect, _, _, err := InpaintPartOnRevisionWithBounds(ctx, rev, PartInpaintRigOptions{
		PartID:         src.ID,
		OccluderPartID: opts.OccluderTarget,
		Inpaint:        opts.Inpaint,
	})
	if err != nil {
		return nil, err
	}
	if inRes == nil || inRes.Filled == nil || inRes.FilledPixels == 0 {
		return nil, fmt.Errorf("E_SCHEMA: vector underpaint for %q found no occluded pixels to fill", src.ID)
	}

	fullBase, err := RenderDrawingAtScale(ctx, rev, src.ID, 1)
	if err != nil {
		return nil, err
	}
	w, h := unionRect.Dx(), unionRect.Dy()
	alphaThresh := opts.Inpaint.AlphaThreshold
	if alphaThresh == 0 {
		alphaThresh = partinpaint.DefaultOptions().AlphaThreshold
	}

	// Build binary mask of newly filled pixels.
	newFill := make([]uint8, w*h)
	filledAll := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := unionRect.Min.X+x, unionRect.Min.Y+y
			fa := inRes.Filled.NRGBAAt(fx, fy).A
			if fa > alphaThresh {
				filledAll[y*w+x] = 1
				if fullBase.NRGBAAt(fx, fy).A <= alphaThresh {
					newFill[y*w+x] = 1
				}
			}
		}
	}

	// Dilate newFill by 2px into filledAll so the vector backing patch tucks cleanly beneath src.
	dilated := make([]uint8, w*h)
	copy(dilated, newFill)
	for iter := 0; iter < 2; iter++ {
		next := make([]uint8, w*h)
		copy(next, dilated)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if filledAll[y*w+x] == 0 || dilated[y*w+x] == 1 {
					continue
				}
				found := false
				for dy := -1; dy <= 1 && !found; dy++ {
					ny := y + dy
					if ny < 0 || ny >= h {
						continue
					}
					for dx := -1; dx <= 1; dx++ {
						nx := x + dx
						if nx < 0 || nx >= w {
							continue
						}
						if dilated[ny*w+nx] == 1 {
							found = true
							break
						}
					}
				}
				if found {
					next[y*w+x] = 1
				}
			}
		}
		dilated = next
	}

	contours := floodTraceMarchingSquares(dilated, w, h, 0, 0, w, h, unionRect.Min.X, unionRect.Min.Y)
	if len(contours) == 0 {
		return nil, fmt.Errorf("E_SCHEMA: vector underpaint contour trace for %q produced no loops", src.ID)
	}

	childID := src.ID + "_underpaint"
	if len(opts.Names) >= 1 && strings.TrimSpace(opts.Names[0]) != "" {
		childID = strings.TrimSpace(opts.Names[0])
	}

	var marks []Mark
	var warnings []string
	// Group outer contours and skip tiny speckle noise (< 6 px^2).
	for ci, loop := range contours {
		area := math.Abs(vec2SignedArea(loop))
		if area < 6.0 {
			continue
		}
		clean := floodRemoveCollinear(loop)
		simp := floodSimplifyClosedLoop(clean, 0.8)
		if len(simp) < 3 {
			simp = clean
		}
		if len(simp) < 3 {
			continue
		}
		svgPath := floodContoursToSVGPath([][]vec2{simp})
		if smoothed, serr := SmoothPath(svgPath, 1.2, 1); serr == nil && strings.TrimSpace(smoothed) != "" {
			svgPath = smoothed
		}

		avgHex, grad := sampleContourColorAndGradient(inRes.Filled, dilated, w, h, unionRect.Min, simp)
		mark := Mark{
			ID:       fmt.Sprintf("%s-patch-%d", childID, ci+1),
			Stage:    Base,
			Path:     svgPath,
			Color:    avgHex,
			Gradient: grad,
		}
		marks = append(marks, mark)
	}
	if len(marks) == 0 {
		warnings = append(warnings, fmt.Sprintf("underpaint contours for %q were smaller than 6px^2", src.ID))
		return nil, fmt.Errorf("E_SCHEMA: vector underpaint for %q produced no significant vector patches", src.ID)
	}

	return &VectorSplitResult{
		Mode:               VectorSplitUnderpaint,
		ClipMode:           VectorClipPath,
		SourceLayerID:      src.ID,
		SourcePartID:       mpID,
		Children:           []VectorSplitChild{{ID: childID, Name: childID, Group: group, VariantGroup: src.VariantGroup, VariantName: src.VariantName, Marks: marks}},
		InsertBeforeSource: true,
		HideSource:         false,
		FilledPixels:       inRes.FilledPixels,
		Warnings:           warnings,
	}, nil
}

func sampleContourColorAndGradient(img *image.NRGBA, mask []uint8, w, h int, origin image.Point, loop []vec2) (string, *Gradient) {
	var minX, minY = math.Inf(1), math.Inf(1)
	var maxX, maxY = math.Inf(-1), math.Inf(-1)
	for _, p := range loop {
		minX = min(minX, p.x)
		minY = min(minY, p.y)
		maxX = max(maxX, p.x)
		maxY = max(maxY, p.y)
	}
	x0 := max(0, int(math.Floor(minX))-origin.X)
	y0 := max(0, int(math.Floor(minY))-origin.Y)
	x1 := min(w-1, int(math.Ceil(maxX))-origin.X)
	y1 := min(h-1, int(math.Ceil(maxY))-origin.Y)

	useX := (maxX - minX) >= (maxY - minY)
	mid := (minY + maxY) * 0.5
	if useX {
		mid = (minX + maxX) * 0.5
	}

	var sumR, sumG, sumB, cnt float64
	var loR, loG, loB, loN float64
	var hiR, hiG, hiB, hiN float64
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			if mask[y*w+x] == 0 {
				continue
			}
			c := img.NRGBAAt(origin.X+x, origin.Y+y)
			if c.A < 32 {
				continue
			}
			r, g, b := float64(c.R), float64(c.G), float64(c.B)
			sumR += r
			sumG += g
			sumB += b
			cnt++
			pos := float64(origin.Y + y)
			if useX {
				pos = float64(origin.X + x)
			}
			if pos < mid {
				loR += r
				loG += g
				loB += b
				loN++
			} else {
				hiR += r
				hiG += g
				hiB += b
				hiN++
			}
		}
	}
	if cnt == 0 {
		return "#e8d8d0", nil
	}
	avgHex := fmt.Sprintf("#%02x%02x%02x", uint8(math.Round(sumR/cnt)), uint8(math.Round(sumG/cnt)), uint8(math.Round(sumB/cnt)))
	if loN > 0 && hiN > 0 {
		r0, g0, b0 := loR/loN, loG/loN, loB/loN
		r1, g1, b1 := hiR/hiN, hiG/hiN, hiB/hiN
		dist := math.Sqrt((r1-r0)*(r1-r0) + (g1-g0)*(g1-g0) + (b1-b0)*(b1-b0))
		if dist > 12.0 {
			hex0 := fmt.Sprintf("#%02x%02x%02x", uint8(math.Round(r0)), uint8(math.Round(g0)), uint8(math.Round(b0)))
			hex1 := fmt.Sprintf("#%02x%02x%02x", uint8(math.Round(r1)), uint8(math.Round(g1)), uint8(math.Round(b1)))
			var start, end [2]float64
			if useX {
				cy := (minY + maxY) * 0.5
				start = [2]float64{minX, cy}
				end = [2]float64{maxX, cy}
			} else {
				cx := (minX + maxX) * 0.5
				start = [2]float64{cx, minY}
				end = [2]float64{cx, maxY}
			}
			return avgHex, &Gradient{
				Kind:  "linear",
				Start: start,
				End:   end,
				Stops: []GradientStop{
					{Offset: 0, Color: hex0},
					{Offset: 1, Color: hex1},
				},
			}
		}
	}
	return avgHex, nil
}

// BuildAutoVectorSplitBatch inspects rev.Layers and produces a semantic vector-native
// auto-splitting plan (capsule legs/single-piece arms, strand strips for hair/bangs,
// pleat strips for skirts) while skipping already-split or non-vector layers.
func BuildAutoVectorSplitBatch(rev Revision, filterGroups, filterLayers []string) []VectorSplitOptions {
	groupSet := make(map[string]bool, len(filterGroups))
	for _, g := range filterGroups {
		if g = strings.TrimSpace(g); g != "" {
			groupSet[g] = true
		}
	}
	layerSet := make(map[string]bool, len(filterLayers))
	for _, l := range filterLayers {
		if l = strings.TrimSpace(l); l != "" {
			layerSet[l] = true
		}
	}
	existing := make(map[string]bool, len(rev.Layers))
	for _, l := range rev.Layers {
		existing[l.ID] = true
	}

	alreadySplitSuffixes := []string{
		"_proximal", "_distal", "_thigh", "_calf", "_upper", "_forearm",
		"_crease", "_knee_crease", "_elbow_crease", "_underpaint", "_inpainted",
	}

	var out []VectorSplitOptions
	for _, l := range rev.Layers {
		if l.Hidden || l.Alternate || l.ReferenceOnly || !IsVectorLayer(l) {
			continue
		}
		if len(groupSet) > 0 && !groupSet[l.Group] {
			continue
		}
		if len(layerSet) > 0 && !layerSet[l.ID] {
			continue
		}
		low := strings.ToLower(l.ID)
		lowName := strings.ToLower(l.Name)
		key := low + " " + lowName

		skip := false
		for _, suf := range alreadySplitSuffixes {
			if strings.HasSuffix(low, suf) {
				skip = true
				break
			}
		}
		if strings.Contains(low, "_strand_") || strings.Contains(low, "_pleat_") || strings.Contains(low, "_strip_") {
			skip = true
		}
		if existing[l.ID+"_thigh"] || existing[l.ID+"_proximal"] || existing[l.ID+"_upper"] ||
			existing[l.ID+"_strand_1"] || existing[l.ID+"_pleat_1"] {
			skip = true
		}
		if skip {
			continue
		}

		// 1. Legs -> Knee capsule split.
		if strings.Contains(key, "leg") &&
			!strings.Contains(key, "thigh") && !strings.Contains(key, "calf") &&
			!strings.Contains(key, "foot") && !strings.Contains(key, "knee") &&
			!strings.Contains(key, "shoe") && !strings.Contains(key, "outsole") {
			capOpts := jointcap.DefaultOptions()
			capOpts.Kind = jointcap.JointKnee
			capOpts.OverlapRatio = 0.58
			capOpts.FeatherPx = 2.0
			capOpts.GenerateCrease = true
			out = append(out, VectorSplitOptions{
				Target:    l.ID,
				Mode:      VectorSplitCapsule,
				ClipMode:  VectorClipMask,
				FeatherPx: 2.0,
				Capsule:   capOpts,
				Names:     []string{l.ID + "_thigh", l.ID + "_calf", l.ID + "_knee_crease"},
				GroupID:   l.Group,
			})
			continue
		}

		// 2. Single-piece arms -> Elbow capsule split.
		if strings.Contains(key, "arm") &&
			!strings.Contains(key, "upper") && !strings.Contains(key, "forearm") &&
			!strings.Contains(key, "hand") && !strings.Contains(key, "wave") &&
			!strings.Contains(key, "fist") && !strings.Contains(key, "mic") &&
			!strings.Contains(key, "elbow") && !strings.Contains(key, "wrist") &&
			!strings.Contains(key, "sleeve") {
			capOpts := jointcap.DefaultOptions()
			capOpts.Kind = jointcap.JointElbow
			capOpts.OverlapRatio = 0.58
			capOpts.FeatherPx = 2.0
			capOpts.GenerateCrease = true
			out = append(out, VectorSplitOptions{
				Target:    l.ID,
				Mode:      VectorSplitCapsule,
				ClipMode:  VectorClipMask,
				FeatherPx: 2.0,
				Capsule:   capOpts,
				Names:     []string{l.ID + "_upper", l.ID + "_forearm", l.ID + "_elbow_crease"},
				GroupID:   l.Group,
			})
			continue
		}

		// 3. Hair strands / bangs -> vertical alpha-balanced strips.
		var hairCount int
		switch {
		case strings.HasPrefix(low, "fringe-") || strings.Contains(low, "bang"):
			hairCount = 3
		case strings.Contains(low, "rear-outer-"):
			hairCount = 3
		case strings.Contains(low, "rear-left") || strings.Contains(low, "rear-right") || strings.Contains(low, "hair_back"):
			hairCount = 4
		case strings.Contains(low, "long-lock-") || strings.Contains(low, "lock-left") || strings.Contains(low, "lock-right"):
			hairCount = 2
		}
		if hairCount > 0 {
			names := make([]string, hairCount)
			for i := 0; i < hairCount; i++ {
				names[i] = fmt.Sprintf("%s_strand_%d", l.ID, i+1)
			}
			out = append(out, VectorSplitOptions{
				Target:    l.ID,
				Mode:      VectorSplitStrips,
				ClipMode:  VectorClipMask,
				Count:     hairCount,
				Direction: "vertical",
				OverlapPx: 6.0,
				FeatherPx: 1.5,
				Names:     names,
				GroupID:   l.Group,
			})
			continue
		}

		// 4. Skirts -> vertical pleat strips.
		if strings.Contains(key, "skirt") &&
			!strings.Contains(key, "undershadow") && !strings.Contains(key, "lining") &&
			!strings.Contains(key, "back") && !strings.Contains(key, "overlay") &&
			!strings.Contains(key, "pleat") && !strings.Contains(key, "hem") {
			const pleatCount = 4
			names := make([]string, pleatCount)
			for i := 0; i < pleatCount; i++ {
				names[i] = fmt.Sprintf("%s_pleat_%d", l.ID, i+1)
			}
			out = append(out, VectorSplitOptions{
				Target:    l.ID,
				Mode:      VectorSplitStrips,
				ClipMode:  VectorClipMask,
				Count:     pleatCount,
				Direction: "vertical",
				OverlapPx: 8.0,
				FeatherPx: 2.0,
				Names:     names,
				GroupID:   l.Group,
			})
			continue
		}
	}
	return out
}

func unit2(x, y float64) [2]float64 {
	l := math.Hypot(x, y)
	if l < 1e-9 {
		return [2]float64{1, 0}
	}
	return [2]float64{x / l, y / l}
}

func clampF64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
