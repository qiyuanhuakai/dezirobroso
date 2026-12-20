package pilot

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
)

const (
	DryGenerator            = "dry-grain.v1"
	DryFiberGenerator       = "dry-fiber.v1"
	DryAngledFiberGenerator = "dry-fiber-angle.v1"
	DryPathGenerator        = "dry-path.v1"
	DryRandom               = "sha256-keyed.v1"
	MaxDryGrains            = 8192
	maxDrySpread            = 64
	dryGrid                 = 256
	dryEmptyPath            = "M 0 0 Z"
)

type DryCenter struct {
	ID     string  `json:"id"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Spread float64 `json:"spread_px"`
}

func (c DryCenter) MarshalJSON() ([]byte, error) {
	type wire DryCenter
	if c.X == 0 {
		c.X = 0
	}
	if c.Y == 0 {
		c.Y = 0
	}
	return json.Marshal(wire(c))
}

type DryBrush struct {
	Generator       string      `json:"generator"`
	Random          string      `json:"random_algorithm"`
	CoordinateSpace string      `json:"coordinate_space"`
	Seed            uint32      `json:"seed"`
	Epoch           uint32      `json:"random_epoch"`
	Centers         []DryCenter `json:"centers,omitempty"`
	GrainsPerStamp  int         `json:"grains_per_stamp"`
	Diameter        float64     `json:"grain_diameter_px"`
	Opacity         uint16      `json:"opacity_q16"`
	FiberAxis       string      `json:"fiber_axis,omitempty"`
	FiberAspect     float64     `json:"fiber_aspect_ratio,omitempty"`
	FiberAngle      *float64    `json:"fiber_angle_degrees,omitempty"`
	Path            string      `json:"path,omitempty"`
	Spacing         float64     `json:"spacing_px,omitempty"`
	Spread          float64     `json:"spread_px,omitempty"`
	TangentAlign    bool        `json:"tangent_align,omitempty"`
	PressureWidth   []float64        `json:"pressure_width,omitempty"`
	HueJitter       float64          `json:"hue_jitter_deg,omitempty"`
	ValueJitter     float64          `json:"value_jitter,omitempty"`
	StampSymbol     string           `json:"stamp_symbol,omitempty"`
	StampImage      *RasterImageSpec `json:"stamp_image,omitempty"`
}

// Clone returns a deep copy of DryBrush.
func (d *DryBrush) Clone() *DryBrush {
	if d == nil {
		return nil
	}
	cp := *d
	if d.Centers != nil {
		cp.Centers = slices.Clone(d.Centers)
	}
	if d.FiberAngle != nil {
		v := *d.FiberAngle
		cp.FiberAngle = &v
	}
	if d.PressureWidth != nil {
		cp.PressureWidth = slices.Clone(d.PressureWidth)
	}
	cp.StampImage = d.StampImage.Clone()
	return &cp
}

// Equal reports whether two DryBrush values are structurally and numerically identical.
func (d *DryBrush) Equal(other *DryBrush) bool {
	if d == nil || other == nil {
		return d == other
	}
	angleEq := (d.FiberAngle == nil && other.FiberAngle == nil) ||
		(d.FiberAngle != nil && other.FiberAngle != nil && *d.FiberAngle == *other.FiberAngle)
	return d.Generator == other.Generator &&
		d.Random == other.Random &&
		d.CoordinateSpace == other.CoordinateSpace &&
		d.Seed == other.Seed &&
		d.Epoch == other.Epoch &&
		slices.Equal(d.Centers, other.Centers) &&
		d.GrainsPerStamp == other.GrainsPerStamp &&
		d.Diameter == other.Diameter &&
		d.Opacity == other.Opacity &&
		d.FiberAxis == other.FiberAxis &&
		d.FiberAspect == other.FiberAspect &&
		angleEq &&
		d.Path == other.Path &&
		d.Spacing == other.Spacing &&
		d.Spread == other.Spread &&
		d.TangentAlign == other.TangentAlign &&
		slices.Equal(d.PressureWidth, other.PressureWidth) &&
		d.HueJitter == other.HueJitter &&
		d.ValueJitter == other.ValueJitter &&
		d.StampSymbol == other.StampSymbol &&
		d.StampImage.Equal(other.StampImage)
}

// Validate checks the DryBrush recipe including optional custom stamp tip fields.
func (d *DryBrush) Validate() error {
	if d == nil {
		return nil
	}
	return d.validate()
}

// DryGrain stores a circle or fiber on the document's 1/256-pixel grid.
type DryGrain struct {
	CenterID string `json:"center_id"`
	Slot     int    `json:"slot"`
	X        int32  `json:"x_q8"`
	Y        int32  `json:"y_q8"`
	Radius   int32  `json:"radius_q8"`
	RadiusX  int32  `json:"radius_x_q8,omitempty"`
	RadiusY  int32  `json:"radius_y_q8,omitempty"`
	Opacity  uint16 `json:"opacity_q16"`
	Angle    int32  `json:"angle_degrees_q8,omitempty"`
	HueShift int16  `json:"hue_shift_q4,omitempty"`
	ValShift int16  `json:"val_shift_q8,omitempty"`
}

func (op Operation) isDryStamp() bool {
	return op.DryBinding != "" && op.Path == dryEmptyPath
}

func (d DryBrush) Available() bool {
	return (d.Generator == DryGenerator || d.Generator == DryFiberGenerator ||
		d.Generator == DryAngledFiberGenerator || d.Generator == DryPathGenerator) && d.Random == DryRandom
}

func (d DryBrush) isPathMode() bool {
	if d.Generator == DryPathGenerator {
		return true
	}
	return d.Path != "" && len(d.Centers) == 0 &&
		d.Generator != DryGenerator && d.Generator != DryFiberGenerator && d.Generator != DryAngledFiberGenerator
}

func (d DryBrush) validate() error {
	if d.Generator == "" || d.Random == "" || d.CoordinateSpace != "document" ||
		!(d.Diameter >= 0.5 && d.Diameter <= 4) || d.Opacity == 0 {
		return errors.New("invalid document dry brush recipe")
	}
	if !(d.HueJitter >= 0 && d.HueJitter <= 60) {
		return errors.New("dry brush hue_jitter_deg must be in [0, 60]")
	}
	if !(d.ValueJitter >= 0 && d.ValueJitter <= 0.4) {
		return errors.New("dry brush value_jitter must be in [0, 0.4]")
	}
	if d.StampSymbol != "" && d.StampImage != nil {
		return errors.New("dry brush cannot specify both stamp_symbol and stamp_image")
	}
	if len(d.StampSymbol) > 128 {
		return errors.New("dry brush stamp_symbol exceeds 128 characters")
	}
	if d.StampImage != nil {
		if err := d.StampImage.Validate(); err != nil {
			return fmt.Errorf("dry brush stamp_image: %w", err)
		}
	}
	if d.isPathMode() {
		return d.validatePath()
	}
	if d.Path != "" || d.Spacing != 0 || d.Spread != 0 || d.TangentAlign || len(d.PressureWidth) != 0 {
		return errors.New("path, spacing_px, spread_px, tangent_align and pressure_width require dry-path.v1")
	}
	if d.Generator == DryAngledFiberGenerator {
		if d.FiberAxis != "" || d.FiberAngle == nil || !(*d.FiberAngle >= -180 && *d.FiberAngle <= 180) ||
			!(d.FiberAspect >= 1.25 && d.FiberAspect <= 4) {
			return errors.New("angled dry fiber requires an angle in [-180, 180] and an aspect ratio in [1.25, 4]")
		}
	} else if d.FiberAngle != nil {
		return errors.New("fiber_angle_degrees requires dry-fiber-angle.v1")
	} else if d.Generator == DryFiberGenerator || d.FiberAxis != "" || d.FiberAspect != 0 {
		if d.Generator == DryGenerator || (d.FiberAxis != "horizontal" && d.FiberAxis != "vertical") ||
			!(d.FiberAspect >= 1.25 && d.FiberAspect <= 4) {
			return errors.New("invalid dry fiber axis or aspect ratio")
		}
	}
	if len(d.Centers) == 0 || len(d.Centers) > 128 || d.GrainsPerStamp < 0 ||
		d.GrainsPerStamp > 128 || len(d.Centers)*d.GrainsPerStamp > MaxDryGrains {
		return fmt.Errorf("E_RESOURCE_LIMIT: dry brush accepts 1–128 centers, 0–128 grains per center and up to %d grains", MaxDryGrains)
	}
	seen := make(map[string]bool, len(d.Centers))
	for _, c := range d.Centers {
		if c.ID == "" || len(c.ID) > 128 || seen[c.ID] ||
			!(math.Abs(c.X) <= BrushCoordinateLimit && math.Abs(c.Y) <= BrushCoordinateLimit && c.Spread >= 1 && c.Spread <= maxDrySpread) {
			return fmt.Errorf("invalid or duplicate dry brush center %q", c.ID)
		}
		seen[c.ID] = true
	}
	return nil
}

func (d DryBrush) validatePath() error {
	if len(d.Centers) != 0 {
		return errors.New("dry-path.v1 cannot also specify centers")
	}
	if d.Path == "" {
		return errors.New("dry-path.v1 requires a path")
	}
	if _, err := parseContours(d.Path, true); err != nil {
		return fmt.Errorf("invalid dry-path.v1 path: %w", err)
	}
	if d.GrainsPerStamp < 1 || d.GrainsPerStamp > 64 {
		return errors.New("E_RESOURCE_LIMIT: dry-path.v1 requires 1–64 grains per stamp")
	}
	if d.Spacing != 0 && !(d.Spacing >= 0.5 && d.Spacing <= 64) {
		return errors.New("dry-path.v1 spacing_px must be 0 or in [0.5, 64]")
	}
	if !(d.Spread >= 0 && d.Spread <= maxDrySpread) {
		return errors.New("dry-path.v1 spread_px must be in [0, 64]")
	}
	if d.FiberAxis != "" {
		return errors.New("dry-path.v1 does not support fiber_axis; use tangent_align or fiber_angle_degrees")
	}
	if d.FiberAspect != 0 && !(d.FiberAspect >= 1.25 && d.FiberAspect <= 4) {
		return errors.New("dry-path.v1 fiber_aspect_ratio must be 0 or in [1.25, 4]")
	}
	if d.FiberAngle != nil && !(*d.FiberAngle >= -180 && *d.FiberAngle <= 180) {
		return errors.New("dry-path.v1 fiber_angle_degrees must be in [-180, 180]")
	}
	if len(d.PressureWidth) != 0 {
		if len(d.PressureWidth) < 2 || len(d.PressureWidth) > 64 {
			return errors.New("dry-path.v1 pressure_width requires 2–64 entries")
		}
		for i, w := range d.PressureWidth {
			if !(w >= 0.05 && w <= 1.5) {
				return fmt.Errorf("dry-path.v1 pressure_width[%d] must be in [0.05, 1.5]", i)
			}
		}
	}
	return nil
}

func (d DryBrush) ValidateForEditing() error {
	if err := d.validate(); err != nil {
		return err
	}
	if !d.Available() {
		return fmt.Errorf("E_UNSUPPORTED_GENERATOR: dry brush %q or random algorithm %q", d.Generator, d.Random)
	}
	if d.Generator == DryPathGenerator {
		if _, err := d.pathStations(); err != nil {
			return err
		}
	}
	return nil
}

type dryPathStation struct {
	x, y       float64
	tangentDeg float64
	arcT       float64
}

type dryPolyEdge struct {
	x0, y0     float64
	ux, uy     float64
	start, end float64
}

func (d DryBrush) effectiveSpacing() float64 {
	if d.Spacing > 0 {
		return d.Spacing
	}
	return max(1.0, d.Diameter*1.25)
}

func (d DryBrush) pathStations() ([]dryPathStation, error) {
	segments, err := parseContours(d.Path, true)
	if err != nil {
		return nil, err
	}
	subpaths := flattenStrokeSubpaths(segments)
	type poly struct {
		edges  []dryPolyEdge
		length float64
	}
	var polys []poly
	var totalLen float64
	for _, sp := range subpaths {
		if len(sp.pts) < 2 {
			continue
		}
		pts := sp.pts
		if sp.closed {
			pts = append(slices.Clone(sp.pts), sp.pts[0])
		}
		var edges []dryPolyEdge
		var subLen float64
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			dx, dy := float64(b.x)-float64(a.x), float64(b.y)-float64(a.y)
			l := math.Hypot(dx, dy)
			if l <= 1e-9 {
				continue
			}
			edges = append(edges, dryPolyEdge{
				x0: float64(a.x), y0: float64(a.y),
				ux: dx / l, uy: dy / l,
				start: subLen, end: subLen + l,
			})
			subLen += l
		}
		if len(edges) > 0 {
			polys = append(polys, poly{edges: edges, length: subLen})
			totalLen += subLen
		}
	}
	if len(polys) == 0 || totalLen <= 1e-9 {
		return nil, errors.New("dry-path.v1 path has zero length")
	}
	spacing := d.effectiveSpacing()
	totalStations := 0
	for _, p := range polys {
		totalStations += int(math.Floor(p.length/spacing)) + 1
	}
	if totalStations*d.GrainsPerStamp > MaxDryGrains {
		return nil, fmt.Errorf("E_RESOURCE_LIMIT: dry-path.v1 would generate %d grains, limit %d",
			totalStations*d.GrainsPerStamp, MaxDryGrains)
	}
	stations := make([]dryPathStation, 0, totalStations)
	var globalOffset float64
	for _, p := range polys {
		count := int(math.Floor(p.length/spacing)) + 1
		at := 0
		for k := range count {
			dist := min(float64(k)*spacing, p.length)
			for at+1 < len(p.edges) && dist >= p.edges[at].end {
				at++
			}
			e := p.edges[at]
			on := min(dist, e.end) - e.start
			x := e.x0 + on*e.ux
			y := e.y0 + on*e.uy
			tangentDeg := math.Atan2(e.uy, e.ux) * 180.0 / math.Pi
			arcT := (globalOffset + dist) / totalLen
			stations = append(stations, dryPathStation{
				x: x, y: y, tangentDeg: tangentDeg, arcT: arcT,
			})
		}
		globalOffset += p.length
	}
	return stations, nil
}

func (d DryBrush) samplePressureWidth(t float64) float64 {
	n := len(d.PressureWidth)
	if n < 2 {
		return 1.0
	}
	t = dryClamp01(t)
	pos := t * float64(n-1)
	idx := int(math.Floor(pos))
	if idx >= n-1 {
		return d.PressureWidth[n-1]
	}
	frac := pos - float64(idx)
	return d.PressureWidth[idx] + frac*(d.PressureWidth[idx+1]-d.PressureWidth[idx])
}

func (d DryBrush) freeze(markID string) ([]DryGrain, error) {
	if err := d.ValidateForEditing(); err != nil {
		return nil, err
	}
	if d.Generator == DryPathGenerator {
		return d.freezePath(markID)
	}
	if d.GrainsPerStamp == 0 {
		return nil, nil
	}
	grains := make([]DryGrain, 0, len(d.Centers)*d.GrainsPerStamp)
	angle := d.angleQ8()
	for _, c := range d.Centers {
		// Key order, UTF-8 framing and integer encoding are part of sha256-keyed.v1.
		var key []byte
		for _, field := range []string{d.Random, d.Generator, markID, c.ID} {
			key = binary.LittleEndian.AppendUint32(key, uint32(len(field)))
			key = append(key, field...)
		}
		key = binary.LittleEndian.AppendUint32(key, d.Seed)
		key = binary.LittleEndian.AppendUint32(key, d.Epoch)
		for slot := range d.GrainsPerStamp {
			key := binary.LittleEndian.AppendUint32(key, uint32(slot))
			radial := c.Spread * math.Sqrt(dryUnit(key, 0))
			sin, cos := math.Sincos(2 * math.Pi * dryUnit(key, 1))
			radius := int32(math.Round((0.5 + 0.75*dryUnit(key, 2)) * d.Diameter / 2 * dryGrid))
			radiusX, radiusY := d.fiberRadii(radius)
			hueShift, valShift := d.sampleJitter(key)
			grains = append(grains, DryGrain{
				CenterID: c.ID, Slot: slot,
				X:      int32(math.Round((c.X + radial*cos) * dryGrid)),
				Y:      int32(math.Round((c.Y + radial*sin) * dryGrid)),
				Radius: radius, RadiusX: radiusX, RadiusY: radiusY,
				Opacity:  uint16(math.Round((0.25 + 0.75*dryUnit(key, 3)) * float64(d.Opacity))),
				Angle:    angle,
				HueShift: hueShift,
				ValShift: valShift,
			})
		}
	}
	return grains, nil
}

func (d DryBrush) freezePath(markID string) ([]DryGrain, error) {
	stations, err := d.pathStations()
	if err != nil {
		return nil, err
	}
	grains := make([]DryGrain, 0, len(stations)*d.GrainsPerStamp)
	var baseAngleOffset float64
	if d.FiberAngle != nil {
		baseAngleOffset = *d.FiberAngle
	}
	for stIdx, st := range stations {
		centerID := fmt.Sprintf("p%d", stIdx)
		var key []byte
		for _, field := range []string{d.Random, d.Generator, markID, centerID} {
			key = binary.LittleEndian.AppendUint32(key, uint32(len(field)))
			key = append(key, field...)
		}
		key = binary.LittleEndian.AppendUint32(key, d.Seed)
		key = binary.LittleEndian.AppendUint32(key, d.Epoch)

		pressureMult := d.samplePressureWidth(st.arcT)
		effSpread := d.Spread * pressureMult
		effDiameter := d.Diameter * pressureMult

		var angleQ8 int32
		if d.TangentAlign || d.FiberAngle != nil {
			ang := baseAngleOffset
			if d.TangentAlign {
				ang += st.tangentDeg
			}
			angleQ8 = int32(math.Round(dryNormalizeAngleDeg(ang) * dryGrid))
		}

		for slot := range d.GrainsPerStamp {
			skey := binary.LittleEndian.AppendUint32(key, uint32(slot))
			var ox, oy float64
			if effSpread > 0 {
				radial := effSpread * math.Sqrt(dryUnit(skey, 0))
				sin, cos := math.Sincos(2 * math.Pi * dryUnit(skey, 1))
				ox, oy = radial*cos, radial*sin
			}
			radius := int32(math.Round((0.5 + 0.75*dryUnit(skey, 2)) * effDiameter / 2 * dryGrid))
			if radius < 1 {
				radius = 1
			}
			radiusX, radiusY := d.fiberRadii(radius)
			hueShift, valShift := d.sampleJitter(skey)
			grains = append(grains, DryGrain{
				CenterID: centerID, Slot: slot,
				X:        int32(math.Round((st.x + ox) * dryGrid)),
				Y:        int32(math.Round((st.y + oy) * dryGrid)),
				Radius:   radius,
				RadiusX:  radiusX,
				RadiusY:  radiusY,
				Opacity:  uint16(math.Round((0.25 + 0.75*dryUnit(skey, 3)) * float64(d.Opacity))),
				Angle:    angleQ8,
				HueShift: hueShift,
				ValShift: valShift,
			})
		}
	}
	return grains, nil
}

func (d DryBrush) sampleJitter(key []byte) (int16, int16) {
	var hueShift, valShift int16
	if d.HueJitter > 0 {
		dh := (dryUnit(key, 4)*2 - 1) * d.HueJitter
		hueShift = int16(math.Round(dh * 16))
	}
	if d.ValueJitter > 0 {
		dv := (dryUnit(key, 5)*2 - 1) * d.ValueJitter
		valShift = int16(math.Round(dv * 256))
	}
	return hueShift, valShift
}

func (d DryBrush) fiberRadii(radius int32) (int32, int32) {
	if d.Generator == DryAngledFiberGenerator || (d.isPathMode() && d.FiberAspect > 0) {
		return int32(math.Round(float64(radius) * d.FiberAspect)), 0
	}
	switch d.FiberAxis {
	case "horizontal":
		return int32(math.Round(float64(radius) * d.FiberAspect)), 0
	case "vertical":
		return 0, int32(math.Round(float64(radius) * d.FiberAspect))
	default:
		return 0, 0
	}
}

func (d DryBrush) angleQ8() int32 {
	if d.FiberAngle == nil {
		return 0
	}
	return int32(math.Round(*d.FiberAngle * dryGrid))
}

func dryUnit(key []byte, channel byte) float64 {
	sum := sha256.Sum256(append(key, channel))
	return float64(binary.LittleEndian.Uint32(sum[:4])) / (1 << 32)
}

func (d DryBrush) binding(id, path string, grains []DryGrain) (string, error) {
	data, err := json.Marshal(struct {
		ID     string     `json:"id"`
		Recipe DryBrush   `json:"recipe"`
		Path   string     `json:"path"`
		Grains []DryGrain `json:"grains,omitempty"`
	}{id, d, path, grains})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (d DryBrush) checkFrozen(grains []DryGrain) error {
	maxHue := int16(math.Ceil(d.HueJitter * 16))
	maxVal := int16(math.Ceil(d.ValueJitter * 256))
	if d.isPathMode() {
		if len(grains) == 0 || len(grains) > MaxDryGrains || d.GrainsPerStamp <= 0 || len(grains)%d.GrainsPerStamp != 0 {
			return errors.New("dry-path frozen grain count does not match its source")
		}
		const pathLimit = (PathCoordinateLimit + maxDrySpread*2) * dryGrid
		fixedAngle := d.angleQ8()
		for i, g := range grains {
			stIdx := i / d.GrainsPerStamp
			slot := i % d.GrainsPerStamp
			radiusX, radiusY := d.fiberRadii(g.Radius)
			if g.CenterID != fmt.Sprintf("p%d", stIdx) || g.Slot != slot ||
				g.X < -pathLimit || g.X > pathLimit || g.Y < -pathLimit || g.Y > pathLimit ||
				g.Radius < 1 || g.Radius > 4*dryGrid || g.Opacity > d.Opacity ||
				g.RadiusX != radiusX || g.RadiusY != radiusY ||
				g.Angle < -180*dryGrid || g.Angle > 180*dryGrid ||
				(!d.TangentAlign && g.Angle != fixedAngle) ||
				!dryShiftWithin(g.HueShift, maxHue, d.HueJitter > 0) ||
				!dryShiftWithin(g.ValShift, maxVal, d.ValueJitter > 0) {
				return errors.New("invalid frozen dry-path grain identity or geometry")
			}
		}
		return nil
	}
	if len(grains) != len(d.Centers)*d.GrainsPerStamp {
		return errors.New("dry brush frozen grain count does not match its source")
	}
	i := 0
	angle := d.angleQ8()
	const centerLimit = (BrushCoordinateLimit + maxDrySpread) * dryGrid
	for _, center := range d.Centers {
		for slot := range d.GrainsPerStamp {
			g := grains[i]
			radiusX, radiusY := d.fiberRadii(g.Radius)
			if g.CenterID != center.ID || g.Slot != slot || g.X < -centerLimit || g.X > centerLimit ||
				g.Y < -centerLimit || g.Y > centerLimit || g.Radius < 1 || g.Radius > 3*dryGrid || g.Opacity > d.Opacity ||
				g.RadiusX != radiusX || g.RadiusY != radiusY || g.Angle != angle ||
				!dryShiftWithin(g.HueShift, maxHue, d.HueJitter > 0) ||
				!dryShiftWithin(g.ValShift, maxVal, d.ValueJitter > 0) {
				return errors.New("invalid frozen dry grain identity or geometry")
			}
			i++
		}
	}
	return nil
}

func dryShiftWithin(shift, limit int16, allowed bool) bool {
	if !allowed {
		return shift == 0
	}
	return shift >= -limit && shift <= limit
}

// ApplyDryGrainJitter applies a frozen grain's optional hue (1/16 degree) and
// value (1/256 delta) shifts to a 16-bit sRGB color. When both shifts are zero,
// (r, g, b) is returned untouched.
func ApplyDryGrainJitter(r, g, b uint16, grain DryGrain) (uint16, uint16, uint16) {
	if grain.HueShift == 0 && grain.ValShift == 0 {
		return r, g, b
	}
	h, s, v := dryRGBToHSV(float64(r)/65535.0, float64(g)/65535.0, float64(b)/65535.0)
	if grain.HueShift != 0 {
		h = math.Mod(h+float64(grain.HueShift)/16.0, 360.0)
		if h < 0 {
			h += 360.0
		}
	}
	if grain.ValShift != 0 {
		v = dryClamp01(v + float64(grain.ValShift)/256.0)
	}
	rf, gf, bf := dryHSVToRGB(h, s, v)
	return clampU16Float(rf * 65535.0), clampU16Float(gf * 65535.0), clampU16Float(bf * 65535.0)
}

// TransformDryBrush returns a deep copy of d with its centers or path, spacing,
// spread, diameter, and fiber orientation transformed deterministically.
func TransformDryBrush(d *DryBrush, fn func(x, y float64) (float64, float64), scaleFactor float64, rotDeg float64, flipAxis string) (*DryBrush, error) {
	if d == nil {
		return nil, nil
	}
	out := *d
	if d.Centers != nil {
		out.Centers = make([]DryCenter, len(d.Centers))
		for i, c := range d.Centers {
			nx, ny := fn(c.X, c.Y)
			if !(math.Abs(nx) <= BrushCoordinateLimit && math.Abs(ny) <= BrushCoordinateLimit) {
				return nil, fmt.Errorf("transformed dry center %q exceeds ±%d px", c.ID, BrushCoordinateLimit)
			}
			c.X, c.Y = nx, ny
			if scaleFactor > 0 && scaleFactor != 1 {
				c.Spread = dryClampFloat(c.Spread*scaleFactor, 1, maxDrySpread)
			}
			out.Centers[i] = c
		}
	}
	if d.Path != "" {
		transformedPath, err := mapPathPoints(d.Path, "transformed", func(p PathPoint) (float64, float64) {
			return fn(float64(p.X), float64(p.Y))
		})
		if err != nil {
			return nil, err
		}
		out.Path = transformedPath
		if scaleFactor > 0 && scaleFactor != 1 {
			if out.Spacing > 0 {
				out.Spacing = dryClampFloat(out.Spacing*scaleFactor, 0.5, 64)
			}
			if out.Spread > 0 {
				out.Spread = dryClampFloat(out.Spread*scaleFactor, 0, maxDrySpread)
			}
		}
	}
	if d.PressureWidth != nil {
		out.PressureWidth = slices.Clone(d.PressureWidth)
	}
	out.StampImage = d.StampImage.Clone()
	if scaleFactor > 0 && scaleFactor != 1 {
		out.Diameter = dryClampFloat(out.Diameter*scaleFactor, 0.5, 4)
	}
	if d.FiberAngle != nil {
		ang := *d.FiberAngle
		if out.isPathMode() && out.TangentAlign {
			// Relative offset from local path tangent: rotation rotates the tangent itself;
			// reflection reverses handedness, negating the relative offset.
			if flipAxis != "" {
				ang = dryNormalizeAngleDeg(-ang)
			}
		} else {
			ang = dryTransformAbsAngle(ang, rotDeg, flipAxis)
		}
		out.FiberAngle = &ang
	} else if out.Generator == DryFiberGenerator && rotDeg != 0 {
		// Handle rotation on axis-aligned dry-fiber.v1.
		base := 0.0
		if out.FiberAxis == "vertical" {
			base = 90.0
		}
		rotated := dryNormalizeAngleDeg(base + rotDeg)
		mod180 := math.Mod(math.Abs(rotated), 180)
		if math.Abs(mod180) < 1e-6 {
			out.FiberAxis = "horizontal"
		} else if math.Abs(mod180-90) < 1e-6 {
			out.FiberAxis = "vertical"
		} else {
			out.Generator = DryAngledFiberGenerator
			out.FiberAxis = ""
			out.FiberAngle = &rotated
		}
	}
	return &out, nil
}

func dryTransformAbsAngle(ang, rotDeg float64, flipAxis string) float64 {
	switch flipAxis {
	case "horizontal", "x":
		ang = 180 - ang
	case "vertical", "y":
		ang = -ang
	}
	if rotDeg != 0 {
		ang += rotDeg
	}
	return dryNormalizeAngleDeg(ang)
}

func dryNormalizeAngleDeg(deg float64) float64 {
	deg = math.Mod(deg, 360)
	if deg > 180 {
		deg -= 360
	} else if deg < -180 {
		deg += 360
	}
	if deg == 0 {
		return 0
	}
	return deg
}

func dryClamp01(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func dryClampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func dryRGBToHSV(r, g, b float64) (h, s, v float64) {
	maxC := max(r, max(g, b))
	minC := min(r, min(g, b))
	delta := maxC - minC
	v = maxC
	if maxC > 0 {
		s = delta / maxC
	}
	if delta == 0 {
		return 0, s, v
	}
	switch maxC {
	case r:
		h = 60.0 * math.Mod((g-b)/delta, 6.0)
	case g:
		h = 60.0 * ((b-r)/delta + 2.0)
	default:
		h = 60.0 * ((r-g)/delta + 4.0)
	}
	if h < 0 {
		h += 360.0
	}
	return h, s, v
}

func dryHSVToRGB(h, s, v float64) (r, g, b float64) {
	if s <= 0 {
		return v, v, v
	}
	c := v * s
	hp := math.Mod(h/60.0, 6.0)
	if hp < 0 {
		hp += 6.0
	}
	x := c * (1.0 - math.Abs(math.Mod(hp, 2.0)-1.0))
	m := v - c
	var r1, g1, b1 float64
	switch int(hp) {
	case 0:
		r1, g1, b1 = c, x, 0
	case 1:
		r1, g1, b1 = x, c, 0
	case 2:
		r1, g1, b1 = 0, c, x
	case 3:
		r1, g1, b1 = 0, x, c
	case 4:
		r1, g1, b1 = x, 0, c
	default:
		r1, g1, b1 = c, 0, x
	}
	return r1 + m, g1 + m, b1 + m
}
