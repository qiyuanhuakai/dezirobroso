package autorig

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
)

// LayerInput describes one layered artwork input for MeasureLayers.
type LayerInput struct {
	ID        string       // Optional stable part ID; synthesized deterministically if empty.
	Name      string       // Display / PSD layer name.
	GroupPath []string     // Optional enclosing group names (outermost to innermost).
	Image     *image.NRGBA // Layer pixels (cropped or full canvas).
	OffsetX   int          // Canvas X coordinate of Image.Bounds().Min.X.
	OffsetY   int          // Canvas Y coordinate of Image.Bounds().Min.Y.
	Hidden    bool         // True if layer is hidden in source document.
	Opacity   float64      // 0..1; <= 0 defaults to 1.0 unless ExplicitlyZero is set.
	BlendMode string       // Blend mode key (e.g. "norm", "mul ").
	ZOrder    int          // Draw order index (bottom-to-top; defaults to slice index if all 0).
}

// MeasureOptions configures pixel geometry scanning and health validation.
type MeasureOptions struct {
	CanvasWidth    int             // Canvas width in pixels; inferred from layers if <= 0.
	CanvasHeight   int             // Canvas height in pixels; inferred from layers if <= 0.
	AlphaThreshold uint8           // Pixels with A > AlphaThreshold are solid (default 8 if 0).
	RoleOverrides  map[string]Role // Explicit layer ID/Name -> Role overrides.
	MinPixelArea   int             // Minimum pixel count before tiny_layer warning (default 16).
	AsymmetryRatio float64         // Max relative L/R eye difference before eye_asymmetry warning (default 0.35).
	IrisTolerance  int             // Pixel tolerance when checking iris inside eye bbox (default 2).
	IncludeHidden  bool            // Include hidden layers in measurement & warnings.
}

// WarningSeverity classifies the importance of a HealthWarning.
type WarningSeverity string

const (
	SeverityError   WarningSeverity = "error"
	SeverityWarning WarningSeverity = "warning"
	SeverityInfo    WarningSeverity = "info"
)

// HealthWarning reports a structural or anatomical issue detected during MeasureLayers.
type HealthWarning struct {
	Code     string          `json:"code"`
	Severity WarningSeverity `json:"severity"`
	LayerID  string          `json:"layer_id,omitempty"`
	Role     Role            `json:"role,omitempty"`
	Message  string          `json:"message"`
}

// LayerMetrics stores measured pixel geometry and classification for one layer.
type LayerMetrics struct {
	ID                string          `json:"id"`
	Name              string          `json:"name"`
	GroupPath         []string        `json:"group_path,omitempty"`
	Role              Role            `json:"role"`
	ZOrder            int             `json:"z_order"`
	Hidden            bool            `json:"hidden,omitempty"`
	BlendMode         string          `json:"blend_mode,omitempty"`
	Opacity           float64         `json:"opacity"`
	TightBBox         image.Rectangle `json:"tight_bbox"`
	Centroid          [2]float64      `json:"centroid_xy_px"`
	PixelArea         int             `json:"pixel_area"`
	SuggestedPivot    [2]float64      `json:"suggested_pivot_xy_px"`
	TouchesCanvasEdge bool            `json:"touches_canvas_edge,omitempty"`
	Empty             bool            `json:"empty,omitempty"`
	CroppedImage      *image.NRGBA    `json:"-"`

	sideExplicit bool
}

// MeasureReport summarizes all measured character layers, role index, and health warnings.
type MeasureReport struct {
	CanvasWidth  int             `json:"canvas_width"`
	CanvasHeight int             `json:"canvas_height"`
	Layers       []LayerMetrics  `json:"layers"`
	ByRole       map[Role][]int  `json:"by_role"` // role -> indices into Layers
	Warnings     []HealthWarning `json:"warnings,omitempty"`
}

// FirstByRole returns the first non-empty LayerMetrics matching role, or nil.
func (r *MeasureReport) FirstByRole(role Role) *LayerMetrics {
	if r == nil {
		return nil
	}
	for _, idx := range r.ByRole[role] {
		if idx >= 0 && idx < len(r.Layers) && !r.Layers[idx].Empty {
			return &r.Layers[idx]
		}
	}
	return nil
}

// MeasureLayers scans non-transparent RGBA pixels across all layers, classifies
// roles (with spatial L/R disambiguation for unlabeled paired layers), computes
// tight bounding boxes, centroids, pixel areas, role-aware suggested pivots, and
// emits anatomical/structural health warnings.
func MeasureLayers(layers []LayerInput, opts MeasureOptions) (*MeasureReport, error) {
	if len(layers) == 0 {
		return nil, errors.New("autorig: MeasureLayers requires at least one layer")
	}

	alphaThresh := opts.AlphaThreshold
	if alphaThresh == 0 {
		alphaThresh = 8
	}
	minArea := opts.MinPixelArea
	if minArea <= 0 {
		minArea = 16
	}
	asymRatio := opts.AsymmetryRatio
	if asymRatio <= 0 {
		asymRatio = 0.35
	}
	irisTol := opts.IrisTolerance
	if irisTol < 0 {
		irisTol = 0
	} else if irisTol == 0 {
		irisTol = 2
	}

	// Infer canvas dimensions if not explicitly supplied.
	canvasW, canvasH := opts.CanvasWidth, opts.CanvasHeight
	if canvasW <= 0 || canvasH <= 0 {
		for _, in := range layers {
			if in.Image == nil {
				continue
			}
			b := in.Image.Bounds()
			rx := in.OffsetX + b.Dx()
			ry := in.OffsetY + b.Dy()
			if rx > canvasW {
				canvasW = rx
			}
			if ry > canvasH {
				canvasH = ry
			}
		}
	}
	if canvasW <= 0 || canvasH <= 0 {
		return nil, errors.New("autorig: cannot determine positive canvas dimensions")
	}

	// Check if caller supplied explicit ZOrder values.
	hasExplicitZ := false
	for _, in := range layers {
		if in.ZOrder != 0 {
			hasExplicitZ = true
			break
		}
	}

	usedIDs := make(map[string]int, len(layers))
	measured := make([]LayerMetrics, 0, len(layers))

	for i, in := range layers {
		if in.Hidden && !opts.IncludeHidden {
			continue
		}
		id := strings.TrimSpace(in.ID)
		if id == "" {
			id = sanitizeLayerID(in.Name, i)
		}
		if count := usedIDs[id]; count > 0 {
			usedIDs[id] = count + 1
			id = fmt.Sprintf("%s_%d", id, count+1)
		} else {
			usedIDs[id] = 1
		}

		z := in.ZOrder
		if !hasExplicitZ {
			z = i
		}
		opacity := in.Opacity
		if opacity <= 0 {
			opacity = 1.0
		} else if opacity > 1.0 {
			opacity = 1.0
		}
		blend := in.BlendMode
		if blend == "" {
			blend = "norm"
		}

		cls := classifyLayerDetail(id, in.Name, in.GroupPath, opts.RoleOverrides)
		m := LayerMetrics{
			ID:           id,
			Name:         in.Name,
			GroupPath:    append([]string(nil), in.GroupPath...),
			Role:         cls.role,
			ZOrder:       z,
			Hidden:       in.Hidden,
			BlendMode:    blend,
			Opacity:      opacity,
			sideExplicit: cls.sideExplicit,
		}

		scanLayerPixels(&m, in, alphaThresh, canvasW, canvasH)
		measured = append(measured, m)
	}

	// Resolve ambiguous L/R paired roles spatially using face centroid X (or canvas center X).
	resolveAmbiguousSides(measured, canvasW)

	// Compute role-aware suggested pivots after final roles are assigned.
	faceCenterX := float64(canvasW) * 0.5
	for i := range measured {
		if measured[i].Role == RoleFace && !measured[i].Empty {
			faceCenterX = measured[i].Centroid[0]
			break
		}
	}
	for i := range measured {
		measured[i].SuggestedPivot = computeSuggestedPivot(measured[i], faceCenterX, canvasW, canvasH)
	}

	byRole := make(map[Role][]int)
	for i, m := range measured {
		byRole[m.Role] = append(byRole[m.Role], i)
	}

	report := &MeasureReport{
		CanvasWidth:  canvasW,
		CanvasHeight: canvasH,
		Layers:       measured,
		ByRole:       byRole,
	}

	report.Warnings = runHealthChecks(report, minArea, asymRatio, irisTol)
	return report, nil
}

func scanLayerPixels(m *LayerMetrics, in LayerInput, alphaThresh uint8, canvasW, canvasH int) {
	img := in.Image
	if img == nil || img.Bounds().Empty() {
		m.Empty = true
		return
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()

	minX, minY := w, h
	maxX, maxY := -1, -1
	var sumX, sumY, sumW float64
	area := 0

	for y := 0; y < h; y++ {
		rowOff := img.PixOffset(b.Min.X, b.Min.Y+y)
		for x := 0; x < w; x++ {
			a := img.Pix[rowOff+4*x+3]
			if a > alphaThresh {
				area++
				wf := float64(a)
				sumX += (float64(in.OffsetX+x) + 0.5) * wf
				sumY += (float64(in.OffsetY+y) + 0.5) * wf
				sumW += wf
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

	if area == 0 || maxX < minX || maxY < minY {
		m.Empty = true
		return
	}

	cropW := maxX - minX + 1
	cropH := maxY - minY + 1
	cropped := image.NewNRGBA(image.Rect(0, 0, cropW, cropH))
	for cy := 0; cy < cropH; cy++ {
		srcOff := img.PixOffset(b.Min.X+minX, b.Min.Y+minY+cy)
		dstOff := cy * cropped.Stride
		copy(cropped.Pix[dstOff:dstOff+4*cropW], img.Pix[srcOff:srcOff+4*cropW])
	}

	tight := image.Rect(
		in.OffsetX+minX,
		in.OffsetY+minY,
		in.OffsetX+maxX+1,
		in.OffsetY+maxY+1,
	)

	m.TightBBox = tight
	m.CroppedImage = cropped
	m.PixelArea = area
	m.Centroid = [2]float64{sumX / sumW, sumY / sumW}
	m.TouchesCanvasEdge = tight.Min.X <= 0 || tight.Min.Y <= 0 || tight.Max.X >= canvasW || tight.Max.Y >= canvasH
}

func resolveAmbiguousSides(layers []LayerMetrics, canvasW int) {
	centerX := float64(canvasW) * 0.5
	for _, l := range layers {
		if l.Role == RoleFace && !l.Empty {
			centerX = l.Centroid[0]
			break
		}
	}

	// Track which explicit L/R roles are already occupied.
	occupied := make(map[Role]bool)
	for _, l := range layers {
		if !l.Empty && l.sideExplicit && l.Role.IsPaired() {
			occupied[l.Role] = true
		}
	}

	// Group ambiguous paired layers by their L base role in deterministic order.
	ambiguous := make(map[Role][]int)
	var baseOrder []Role
	for i, l := range layers {
		if !l.Empty && !l.sideExplicit && l.Role.IsPaired() {
			base := l.Role.PairWithSide(false)
			if len(ambiguous[base]) == 0 {
				baseOrder = append(baseOrder, base)
			}
			ambiguous[base] = append(ambiguous[base], i)
		}
	}

	for _, base := range baseOrder {
		idxs := ambiguous[base]
		leftRole := base.PairWithSide(false)
		rightRole := base.PairWithSide(true)
		if len(idxs) == 2 && !occupied[leftRole] && !occupied[rightRole] {
			a, b := idxs[0], idxs[1]
			if layers[a].Centroid[0] <= layers[b].Centroid[0] {
				layers[a].Role = leftRole
				layers[b].Role = rightRole
			} else {
				layers[a].Role = rightRole
				layers[b].Role = leftRole
			}
			continue
		}
		for _, idx := range idxs {
			isRight := layers[idx].Centroid[0] > centerX
			candidate := base.PairWithSide(isRight)
			if occupied[candidate] && !occupied[base.PairWithSide(!isRight)] {
				candidate = base.PairWithSide(!isRight)
			}
			layers[idx].Role = candidate
			occupied[candidate] = true
		}
	}
}

func computeSuggestedPivot(m LayerMetrics, faceCenterX float64, canvasW, canvasH int) [2]float64 {
	if m.Empty {
		return [2]float64{float64(canvasW) * 0.5, float64(canvasH) * 0.5}
	}
	b := m.TightBBox
	cx, cy := m.Centroid[0], m.Centroid[1]
	w, h := float64(b.Dx()), float64(b.Dy())

	var px, py float64
	switch m.Role {
	case RoleFace:
		// Pivot near lower jaw / neck hinge for natural head tilt.
		px = cx
		py = float64(b.Min.Y) + 0.80*h
	case RoleHairFront, RoleHairSideL, RoleHairSideR, RoleHairBack:
		// Root-anchored pivot near top of hair strand/mass.
		px = cx
		py = float64(b.Min.Y) + 0.12*h
	case RoleNeck:
		px = cx
		py = float64(b.Max.Y)
	case RoleTorso:
		px = cx
		py = float64(b.Max.Y) - 0.10*h
	case RoleArmL:
		// Shoulder anchor: top-inner edge closest to torso center.
		py = float64(b.Min.Y) + 0.15*h
		if cx < faceCenterX {
			px = float64(b.Max.X) - 0.15*w
		} else {
			px = float64(b.Min.X) + 0.15*w
		}
	case RoleArmR:
		py = float64(b.Min.Y) + 0.15*h
		if cx > faceCenterX {
			px = float64(b.Min.X) + 0.15*w
		} else {
			px = float64(b.Max.X) - 0.15*w
		}
	case RoleAccessory:
		px = cx
		py = float64(b.Min.Y) + 0.15*h
	default:
		px, py = cx, cy
	}

	// Clamp strictly inside canvas bounds [0, canvasW] x [0, canvasH].
	px = clampFloat(px, 0, float64(canvasW))
	py = clampFloat(py, 0, float64(canvasH))
	return [2]float64{px, py}
}

func runHealthChecks(r *MeasureReport, minArea int, asymRatio float64, irisTol int) []HealthWarning {
	var warnings []HealthWarning

	// 1. Missing required roles
	for _, req := range RequiredRoles {
		if r.FirstByRole(req) == nil {
			warnings = append(warnings, HealthWarning{
				Code:     "missing_required_role",
				Severity: SeverityError,
				Role:     req,
				Message:  fmt.Sprintf("required role %q is missing or empty", req),
			})
		}
	}

	// 2. Empty, tiny, and canvas-edge-cropped layers
	for _, l := range r.Layers {
		if l.Empty {
			warnings = append(warnings, HealthWarning{
				Code:     "empty_layer",
				Severity: SeverityWarning,
				LayerID:  l.ID,
				Role:     l.Role,
				Message:  fmt.Sprintf("layer %q (%s) has no non-transparent pixels", l.Name, l.ID),
			})
			continue
		}
		if l.PixelArea < minArea {
			warnings = append(warnings, HealthWarning{
				Code:     "tiny_layer",
				Severity: SeverityWarning,
				LayerID:  l.ID,
				Role:     l.Role,
				Message:  fmt.Sprintf("layer %q (%s) has only %d solid pixels (< %d)", l.Name, l.ID, l.PixelArea, minArea),
			})
		}
		if l.TouchesCanvasEdge {
			warnings = append(warnings, HealthWarning{
				Code:     "cropped_at_canvas_edge",
				Severity: SeverityWarning,
				LayerID:  l.ID,
				Role:     l.Role,
				Message:  fmt.Sprintf("layer %q (%s) touches canvas edge %v; movement may expose a hard cut", l.Name, l.ID, l.TightBBox),
			})
		}
	}

	// 3. Iris extending outside eye white bbox
	checkIris := func(irisRole, eyeRole Role) {
		iris := r.FirstByRole(irisRole)
		eye := r.FirstByRole(eyeRole)
		if iris == nil || eye == nil {
			return
		}
		eb := eye.TightBBox
		ib := iris.TightBBox
		if ib.Min.X < eb.Min.X-irisTol || ib.Min.Y < eb.Min.Y-irisTol ||
			ib.Max.X > eb.Max.X+irisTol || ib.Max.Y > eb.Max.Y+irisTol {
			warnings = append(warnings, HealthWarning{
				Code:     "iris_outside_eye",
				Severity: SeverityWarning,
				LayerID:  iris.ID,
				Role:     irisRole,
				Message:  fmt.Sprintf("%s bbox %v extends outside %s bbox %v", irisRole, ib, eyeRole, eb),
			})
		}
	}
	checkIris(RoleIrisL, RoleEyeL)
	checkIris(RoleIrisR, RoleEyeR)

	// 4. Extreme L/R eye asymmetry
	eyeL := r.FirstByRole(RoleEyeL)
	eyeR := r.FirstByRole(RoleEyeR)
	if eyeL != nil && eyeR != nil {
		maxArea := float64(max(eyeL.PixelArea, eyeR.PixelArea))
		areaDiff := math.Abs(float64(eyeL.PixelArea-eyeR.PixelArea)) / max(maxArea, 1)
		avgH := 0.5 * float64(eyeL.TightBBox.Dy()+eyeR.TightBBox.Dy())
		yDiff := math.Abs(eyeL.Centroid[1]-eyeR.Centroid[1]) / max(avgH, 1)
		maxW := float64(max(eyeL.TightBBox.Dx(), eyeR.TightBBox.Dx()))
		wDiff := math.Abs(float64(eyeL.TightBBox.Dx()-eyeR.TightBBox.Dx())) / max(maxW, 1)

		if areaDiff > asymRatio || yDiff > asymRatio || wDiff > asymRatio {
			warnings = append(warnings, HealthWarning{
				Code:     "eye_asymmetry",
				Severity: SeverityWarning,
				Role:     RoleEyeL,
				Message:  fmt.Sprintf("extreme L/R eye asymmetry detected (areaDiff=%.2f, widthDiff=%.2f, yDiff=%.2f > %.2f)", areaDiff, wDiff, yDiff, asymRatio),
			})
		}
	}

	return warnings
}

func sanitizeLayerID(name string, index int) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case r == '_' || r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), "_-")
	if s == "" {
		return fmt.Sprintf("layer_%03d", index)
	}
	return s
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
