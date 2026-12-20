package pilot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
)

const (
	MaxLayerGroupDepth = 8
	MaxSymbolInstances = 512
)

// LayerGroup organizes layers into nested folders with shared visibility,
// opacity, blend mode, working color space, blur, color adjustment, effects, and mask.
type LayerGroup struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	ParentID    string           `json:"parent_id,omitempty"`
	Hidden      bool             `json:"hidden,omitempty"`
	Locked      bool             `json:"locked,omitempty"`
	Opacity     *uint16          `json:"opacity_q16,omitempty"`
	BlendMode   string           `json:"blend_mode,omitempty"`
	ColorSpace  string           `json:"color_space,omitempty"`
	BlurRadius  float32          `json:"blur_radius_px,omitempty"`
	ColorAdjust *ColorAdjust     `json:"color_adjust,omitempty"`
	Effects     []LayerEffect    `json:"effects,omitempty"`
	Mask        *AlphaMask       `json:"mask,omitempty"`
	LineartTint *LineartTintSpec `json:"lineart_tint,omitempty"`
	Symmetry    *SymmetrySpec    `json:"symmetry,omitempty"`
	Warp        *WarpSpec        `json:"warp,omitempty"`
}

func (g LayerGroup) opacity() uint16 {
	if g.Opacity == nil {
		return 65535
	}
	return *g.Opacity
}

// Clone returns a deep copy of LayerGroup.
func (g LayerGroup) Clone() LayerGroup {
	cp := g
	if g.Opacity != nil {
		v := *g.Opacity
		cp.Opacity = &v
	}
	cp.ColorAdjust = g.ColorAdjust.Clone()
	cp.Effects = CloneLayerEffects(g.Effects)
	cp.Mask = g.Mask.Clone()
	cp.LineartTint = g.LineartTint.Clone()
	cp.Symmetry = g.Symmetry.Clone()
	cp.Warp = g.Warp.Clone()
	return cp
}

// Equal reports whether two LayerGroups are structurally and numerically identical.
func (g LayerGroup) Equal(other LayerGroup) bool {
	return g.ID == other.ID && g.Name == other.Name && g.ParentID == other.ParentID &&
		g.Hidden == other.Hidden && g.Locked == other.Locked &&
		g.opacity() == other.opacity() && g.BlendMode == other.BlendMode &&
		g.ColorSpace == other.ColorSpace && g.BlurRadius == other.BlurRadius &&
		g.ColorAdjust.Equal(other.ColorAdjust) && LayerEffectsEqual(g.Effects, other.Effects) &&
		g.Mask.Equal(other.Mask) && g.LineartTint.Equal(other.LineartTint) &&
		g.Symmetry.Equal(other.Symmetry) && g.Warp.Equal(other.Warp)
}

func effectsNeedUnderneath(effects []LayerEffect) bool {
	for _, eff := range effects {
		if eff.Kind == EffectLightWrap {
			return true
		}
	}
	return false
}

func (g LayerGroup) hasPostProcess() bool {
	return g.BlurRadius > 0 || !g.ColorAdjust.IsZero() || len(g.Effects) > 0 || g.Mask != nil ||
		!g.LineartTint.IsZero() || g.Symmetry != nil || g.Warp != nil
}

func (g LayerGroup) needsUnderneath() bool {
	return !g.LineartTint.IsZero() || effectsNeedUnderneath(g.Effects)
}

func (g LayerGroup) needsOffscreen() bool {
	return !isNormalBlend(g.BlendMode) || g.opacity() < 65535 || g.hasPostProcess() ||
		(g.ColorSpace != "" && g.ColorSpace != ColorSpaceSRGB)
}

// CloneLayerEffects returns a deep copy of a LayerEffect slice.
func CloneLayerEffects(effects []LayerEffect) []LayerEffect {
	if len(effects) == 0 {
		return nil
	}
	out := make([]LayerEffect, len(effects))
	for i := range effects {
		out[i] = *effects[i].Clone()
	}
	return out
}

// LayerEffectsEqual reports whether two LayerEffect slices are identical.
func LayerEffectsEqual(a, b []LayerEffect) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Equal(&b[i]) {
			return false
		}
	}
	return true
}

// ResolveLayerEffects clones and resolves "$token" colors in effects against palette.
func ResolveLayerEffects(effects []LayerEffect, palette map[string]string) ([]LayerEffect, error) {
	if len(effects) == 0 {
		return nil, nil
	}
	if len(effects) > MaxLayerEffects {
		return nil, fmt.Errorf("too many layer effects: %d (max %d)", len(effects), MaxLayerEffects)
	}
	out := make([]LayerEffect, len(effects))
	for i, eff := range effects {
		resolved, err := eff.ResolvePalette(palette)
		if err != nil {
			return nil, fmt.Errorf("effect %d: %w", i, err)
		}
		if err := resolved.Validate(); err != nil {
			return nil, fmt.Errorf("effect %d: %w", i, err)
		}
		out[i] = resolved
	}
	return out, nil
}

func validateLayerEffects(effects []LayerEffect) error {
	if len(effects) > MaxLayerEffects {
		return fmt.Errorf("too many layer effects: %d (max %d)", len(effects), MaxLayerEffects)
	}
	for i, eff := range effects {
		if err := eff.Validate(); err != nil {
			return fmt.Errorf("effect %d: %w", i, err)
		}
	}
	return nil
}

func resolveAlphaMask(mask *AlphaMask, shapes map[string]Shape) (*AlphaMask, error) {
	if mask == nil {
		return nil, nil
	}
	out := mask.Clone()
	if out.Kind == MaskShape && out.Shape != "" {
		shape, ok := shapes[out.Shape]
		if !ok || shape.Path == "" {
			return nil, fmt.Errorf("alpha mask references missing shape %q", out.Shape)
		}
		out.Path = shape.Path
	}
	if err := out.Validate(); err != nil {
		return nil, err
	}
	return out, nil
}

func resolveLayerGroups(groups []LayerGroup, shapes map[string]Shape, palette map[string]string) ([]LayerGroup, error) {
	if len(groups) == 0 {
		return groups, nil
	}
	out := make([]LayerGroup, len(groups))
	for i, g := range groups {
		cg := g.Clone()
		if cg.ColorAdjust != nil {
			resolvedAdj, err := cg.ColorAdjust.ResolvePalette(palette)
			if err != nil {
				return nil, fmt.Errorf("group %q: %w", cg.ID, err)
			}
			cg.ColorAdjust = resolvedAdj
		}
		if len(cg.Effects) > 0 {
			resolved, err := ResolveLayerEffects(cg.Effects, palette)
			if err != nil {
				return nil, fmt.Errorf("group %q: %w", cg.ID, err)
			}
			cg.Effects = resolved
		}
		if cg.Mask != nil {
			resolvedMask, err := resolveAlphaMask(cg.Mask, shapes)
			if err != nil {
				return nil, fmt.Errorf("group %q: %w", cg.ID, err)
			}
			cg.Mask = resolvedMask
		}
		out[i] = cg
	}
	if err := validateLayerGroups(out, shapes, palette); err != nil {
		return nil, err
	}
	return out, nil
}

func validateLayerGroups(groups []LayerGroup, shapes map[string]Shape, palette map[string]string) error {
	if len(groups) == 0 {
		return nil
	}
	byID := make(map[string]LayerGroup, len(groups))
	for _, g := range groups {
		if g.ID == "" {
			return errors.New("layer group ID is required")
		}
		if _, dup := byID[g.ID]; dup {
			return fmt.Errorf("duplicate layer group ID %q", g.ID)
		}
		if err := ValidateBlendMode(g.BlendMode); err != nil {
			return fmt.Errorf("group %q: %w", g.ID, err)
		}
		if err := ValidateColorSpace(g.ColorSpace); err != nil {
			return fmt.Errorf("group %q: %w", g.ID, err)
		}
		if err := ValidateBlurRadius(g.BlurRadius); err != nil {
			return fmt.Errorf("group %q: %w", g.ID, err)
		}
		if g.ColorAdjust != nil {
			resolvedAdj, err := g.ColorAdjust.ResolvePalette(palette)
			if err != nil {
				return fmt.Errorf("group %q: %w", g.ID, err)
			}
			if err := resolvedAdj.Validate(); err != nil {
				return fmt.Errorf("group %q: %w", g.ID, err)
			}
		}
		if err := g.LineartTint.Validate(); err != nil {
			return fmt.Errorf("group %q: %w", g.ID, err)
		}
		if err := g.Symmetry.Validate(); err != nil {
			return fmt.Errorf("group %q: %w", g.ID, err)
		}
		if err := g.Warp.Validate(); err != nil {
			return fmt.Errorf("group %q: %w", g.ID, err)
		}
		if len(g.Effects) > 0 {
			if _, err := ResolveLayerEffects(g.Effects, palette); err != nil {
				return fmt.Errorf("group %q: %w", g.ID, err)
			}
		}
		if g.Mask != nil {
			if _, err := resolveAlphaMask(g.Mask, shapes); err != nil {
				return fmt.Errorf("group %q: %w", g.ID, err)
			}
		}
		byID[g.ID] = g
	}
	// Validate parent chain: existence, acyclicity, and max depth.
	for _, g := range groups {
		cur := g.ParentID
		seen := map[string]bool{g.ID: true}
		depth := 1
		for cur != "" {
			if seen[cur] {
				return fmt.Errorf("layer group %q has cyclic parent chain through %q", g.ID, cur)
			}
			parent, ok := byID[cur]
			if !ok {
				return fmt.Errorf("layer group %q references unknown parent %q", g.ID, cur)
			}
			seen[cur] = true
			depth++
			if depth > MaxLayerGroupDepth {
				return fmt.Errorf("E_RESOURCE_LIMIT: layer group %q exceeds max nesting depth %d", g.ID, MaxLayerGroupDepth)
			}
			cur = parent.ParentID
		}
	}
	return nil
}

func indexLayerGroups(groups []LayerGroup) map[string]LayerGroup {
	if len(groups) == 0 {
		return nil
	}
	m := make(map[string]LayerGroup, len(groups))
	for _, g := range groups {
		m[g.ID] = g
	}
	return m
}

// groupChain returns the ancestor chain from outermost root group to groupID (inclusive).
func groupChain(groupID string, byID map[string]LayerGroup) []string {
	if groupID == "" || len(byID) == 0 {
		return nil
	}
	var rev []string
	cur := groupID
	for cur != "" && len(rev) < MaxLayerGroupDepth {
		g, ok := byID[cur]
		if !ok {
			break
		}
		rev = append(rev, cur)
		cur = g.ParentID
	}
	slices.Reverse(rev)
	return rev
}

func isGroupHiddenInMap(groupID string, byID map[string]LayerGroup) bool {
	if groupID == "" || len(byID) == 0 {
		return false
	}
	cur := groupID
	for step := 0; cur != "" && step <= MaxLayerGroupDepth; step++ {
		g, ok := byID[cur]
		if !ok {
			return false
		}
		if g.Hidden {
			return true
		}
		cur = g.ParentID
	}
	return false
}

// IsGroupHidden reports whether groupID or any of its ancestor groups is marked Hidden.
func (rev Revision) IsGroupHidden(groupID string) bool {
	if groupID == "" || len(rev.Groups) == 0 {
		return false
	}
	return isGroupHiddenInMap(groupID, indexLayerGroups(rev.Groups))
}

func (rev Revision) isLayerEffectivelyHidden(layer Layer) bool {
	return layer.Hidden || layer.Alternate || rev.IsGroupHidden(layer.Group)
}

func effectiveColorSpaceForLayer(layer Layer, byID map[string]LayerGroup, briefCS string) string {
	if layer.ColorSpace != "" {
		return layer.ColorSpace
	}
	if layer.Group != "" {
		if cs := effectiveColorSpaceForGroup(layer.Group, byID, briefCS); cs != "" {
			return cs
		}
	}
	if briefCS != "" {
		return briefCS
	}
	return ColorSpaceSRGB
}

func effectiveColorSpaceForGroup(groupID string, byID map[string]LayerGroup, briefCS string) string {
	cur := groupID
	for step := 0; cur != "" && step <= MaxLayerGroupDepth; step++ {
		g, ok := byID[cur]
		if !ok {
			break
		}
		if g.ColorSpace != "" {
			return g.ColorSpace
		}
		cur = g.ParentID
	}
	if briefCS != "" {
		return briefCS
	}
	return ColorSpaceSRGB
}

func (rev Revision) effectiveColorSpace(layer Layer) string {
	return effectiveColorSpaceForLayer(layer, indexLayerGroups(rev.Groups), rev.Brief.ColorSpace)
}

// Symbol defines a reusable collection of marks in local coordinates that can be
// stamped multiple times via SymbolStamp. Nested symbols are disallowed.
type Symbol struct {
	Marks []Mark `json:"marks"`
}

// SymbolInstance places one transformed, optionally tinted and semi-transparent
// copy of a Symbol on the canvas.
type SymbolInstance struct {
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	ScaleX  float64 `json:"scale_x,omitempty"`
	ScaleY  float64 `json:"scale_y,omitempty"`
	Angle   float64 `json:"angle_degrees,omitempty"`
	Opacity *uint16 `json:"opacity_q16,omitempty"`
	Tint    string  `json:"tint,omitempty"`
}

func (si SymbolInstance) scaleX() float64 {
	if si.ScaleX == 0 {
		return 1.0
	}
	return si.ScaleX
}

func (si SymbolInstance) scaleY() float64 {
	if si.ScaleY == 0 {
		return 1.0
	}
	return si.ScaleY
}

func (si SymbolInstance) opacity() uint16 {
	if si.Opacity == nil {
		return 65535
	}
	return *si.Opacity
}

func (si SymbolInstance) Equal(other SymbolInstance) bool {
	return si.X == other.X && si.Y == other.Y &&
		si.scaleX() == other.scaleX() && si.scaleY() == other.scaleY() &&
		si.Angle == other.Angle && si.opacity() == other.opacity() &&
		si.Tint == other.Tint
}

// SymbolStamp places up to MaxSymbolInstances instances of a declared Symbol.
type SymbolStamp struct {
	SymbolID  string           `json:"symbol_id"`
	Instances []SymbolInstance `json:"instances"`
}

// Clone returns a deep copy of SymbolStamp.
func (s *SymbolStamp) Clone() *SymbolStamp {
	if s == nil {
		return nil
	}
	cp := *s
	if s.Instances != nil {
		cp.Instances = make([]SymbolInstance, len(s.Instances))
		for i, inst := range s.Instances {
			cp.Instances[i] = inst
			if inst.Opacity != nil {
				v := *inst.Opacity
				cp.Instances[i].Opacity = &v
			}
		}
	}
	return &cp
}

// Equal reports whether two SymbolStamps are structurally and numerically identical.
func (s *SymbolStamp) Equal(other *SymbolStamp) bool {
	if s == nil || other == nil {
		return s == other
	}
	if s.SymbolID != other.SymbolID || len(s.Instances) != len(other.Instances) {
		return false
	}
	for i := range s.Instances {
		if !s.Instances[i].Equal(other.Instances[i]) {
			return false
		}
	}
	return true
}

// ResolvePalette returns a cloned SymbolStamp with "$token" Tint colors resolved.
func (s *SymbolStamp) ResolvePalette(palette map[string]string) (*SymbolStamp, error) {
	if s == nil {
		return nil, nil
	}
	out := s.Clone()
	for i := range out.Instances {
		if out.Instances[i].Tint == "" {
			continue
		}
		resolved, err := resolvePaletteColor(palette, out.Instances[i].Tint)
		if err != nil {
			return nil, fmt.Errorf("symbol instance %d tint: %w", i, err)
		}
		out.Instances[i].Tint = resolved
	}
	return out, nil
}

// Validate checks SymbolID, instance count, coordinates, scales, angle, and tint color.
func (s *SymbolStamp) Validate() error {
	if s == nil {
		return nil
	}
	if s.SymbolID == "" {
		return errors.New("symbol stamp requires symbol_id")
	}
	if len(s.Instances) == 0 || len(s.Instances) > MaxSymbolInstances {
		return fmt.Errorf("E_RESOURCE_LIMIT: symbol stamp requires 1–%d instances, got %d", MaxSymbolInstances, len(s.Instances))
	}
	for i, inst := range s.Instances {
		if !finiteCoord(inst.X) || !finiteCoord(inst.Y) {
			return fmt.Errorf("symbol instance %d coordinates out of range", i)
		}
		if inst.ScaleX != 0 && (math.IsNaN(inst.ScaleX) || math.IsInf(inst.ScaleX, 0) || math.Abs(inst.ScaleX) < 0.01 || math.Abs(inst.ScaleX) > 64) {
			return fmt.Errorf("symbol instance %d scale_x must be 0 or have magnitude in [0.01, 64]", i)
		}
		if inst.ScaleY != 0 && (math.IsNaN(inst.ScaleY) || math.IsInf(inst.ScaleY, 0) || math.Abs(inst.ScaleY) < 0.01 || math.Abs(inst.ScaleY) > 64) {
			return fmt.Errorf("symbol instance %d scale_y must be 0 or have magnitude in [0.01, 64]", i)
		}
		if math.IsNaN(inst.Angle) || math.IsInf(inst.Angle, 0) || math.Abs(inst.Angle) > 3600 {
			return fmt.Errorf("symbol instance %d angle_degrees must be finite and in [-3600, 3600]", i)
		}
		if inst.Tint != "" {
			if _, err := parseColor(inst.Tint); err != nil {
				return fmt.Errorf("symbol instance %d tint: %w", i, err)
			}
		}
	}
	return nil
}

// TransformSymbolStamp returns a deep copy of s with every instance's position,
// scale, rotation, and reflection updated deterministically.
func TransformSymbolStamp(s *SymbolStamp, fn func(x, y float64) (float64, float64), scaleFactor, rotDeg float64, flipAxis string) *SymbolStamp {
	if s == nil {
		return nil
	}
	out := s.Clone()
	for i := range out.Instances {
		inst := &out.Instances[i]
		if fn != nil {
			inst.X, inst.Y = fn(inst.X, inst.Y)
		}
		sx, sy := inst.scaleX(), inst.scaleY()
		changedScale := false
		if scaleFactor > 0 && scaleFactor != 1 {
			sx *= scaleFactor
			sy *= scaleFactor
			changedScale = true
		}
		ang := inst.Angle
		switch flipAxis {
		case "horizontal", "x":
			sx = -sx
			ang = -ang
			changedScale = true
		case "vertical", "y":
			sy = -sy
			ang = -ang
			changedScale = true
		}
		if rotDeg != 0 {
			ang += rotDeg
		}
		if changedScale {
			inst.ScaleX = sx
			inst.ScaleY = sy
		}
		if rotDeg != 0 || flipAxis != "" {
			inst.Angle = dryNormalizeAngleDeg(ang)
		}
	}
	return out
}

func validateSymbols(symbols map[string]Symbol) error {
	for id, sym := range symbols {
		if id == "" {
			return errors.New("symbol ID is required")
		}
		if len(sym.Marks) == 0 {
			return fmt.Errorf("symbol %q requires at least one mark", id)
		}
		seen := make(map[string]bool, len(sym.Marks))
		for _, m := range sym.Marks {
			if m.ID == "" || seen[m.ID] {
				return fmt.Errorf("symbol %q has missing or duplicate mark ID %q", id, m.ID)
			}
			if m.Symbol != nil {
				return fmt.Errorf("symbol %q mark %q: nested symbols are not supported", id, m.ID)
			}
			seen[m.ID] = true
		}
	}
	return nil
}

func symbolInstanceTransformFn(inst SymbolInstance) (func(x, y float64) (float64, float64), float64, string) {
	sx, sy := inst.scaleX(), inst.scaleY()
	sin, cos := math.Sincos(inst.Angle * math.Pi / 180.0)
	tx, ty := inst.X, inst.Y
	fn := func(x, y float64) (float64, float64) {
		u := x * sx
		v := y * sy
		return tx + u*cos - v*sin, ty + u*sin + v*cos
	}
	avgScale := 0.5 * (math.Abs(sx) + math.Abs(sy))
	flipAxis := ""
	if sx < 0 && sy > 0 {
		flipAxis = "horizontal"
	} else if sy < 0 && sx > 0 {
		flipAxis = "vertical"
	}
	return fn, avgScale, flipAxis
}

func transformOperationForInstance(subOp Operation, inst SymbolInstance) (Operation, error) {
	fn, avgScale, flipAxis := symbolInstanceTransformFn(inst)
	out := subOp
	mapPath := func(p string) (string, error) {
		if p == "" {
			return "", nil
		}
		return mapPathPoints(p, "symbol instance", func(pt PathPoint) (float64, float64) {
			return fn(float64(pt.X), float64(pt.Y))
		})
	}
	var err error
	if subOp.Path != "" && !subOp.isDryStamp() && subOp.Image == nil {
		out.Path, err = mapPath(subOp.Path)
		if err != nil {
			return Operation{}, err
		}
	}
	if subOp.ClipPath != "" {
		out.ClipPath, err = mapPath(subOp.ClipPath)
		if err != nil {
			return Operation{}, err
		}
	}
	if len(subOp.ClipPaths) > 0 {
		out.ClipPaths = make([]string, len(subOp.ClipPaths))
		for i, cp := range subOp.ClipPaths {
			out.ClipPaths[i], err = mapPath(cp)
			if err != nil {
				return Operation{}, err
			}
		}
	}
	if len(subOp.OcclusionPaths) > 0 {
		out.OcclusionPaths = make([]string, len(subOp.OcclusionPaths))
		for i, opPath := range subOp.OcclusionPaths {
			out.OcclusionPaths[i], err = mapPath(opPath)
			if err != nil {
				return Operation{}, err
			}
		}
	}
	if len(subOp.PressureSpans) > 0 {
		out.PressureSpans = make([]PressureSpan, len(subOp.PressureSpans))
		for i, sp := range subOp.PressureSpans {
			p, err := mapPath(sp.Path)
			if err != nil {
				return Operation{}, err
			}
			out.PressureSpans[i] = PressureSpan{Path: p, Opacity: sp.Opacity, T: sp.T}
		}
	}
	if subOp.Stroke > 0 && avgScale != 1 {
		out.Stroke = float32(min(float64(MaxStrokeWidth), float64(subOp.Stroke)*avgScale))
	}
	if len(subOp.StrokeDash) > 0 {
		out.StrokeDash = make([]float32, len(subOp.StrokeDash))
		for i, d := range subOp.StrokeDash {
			out.StrokeDash[i] = float32(float64(d) * avgScale)
		}
	}
	if subOp.BlurRadius > 0 && avgScale != 1 {
		out.BlurRadius = float32(min(float64(MaxBlurRadius), float64(subOp.BlurRadius)*avgScale))
	}
	if subOp.Gradient != nil {
		out.Gradient = TransformGradient(subOp.Gradient, fn, avgScale, inst.Angle, flipAxis)
	}
	if subOp.Mask != nil {
		out.Mask = subOp.Mask.Transform(fn)
		if out.Mask.Feather > 0 && avgScale != 1 {
			out.Mask.Feather = float32(min(float64(MaxBlurRadius), float64(out.Mask.Feather)*avgScale))
		}
	}
	if len(subOp.Effects) > 0 {
		sx, sy := inst.scaleX(), inst.scaleY()
		sin, cos := math.Sincos(inst.Angle * math.Pi / 180.0)
		out.Effects = CloneLayerEffects(subOp.Effects)
		for i := range out.Effects {
			ox := float64(out.Effects[i].OffsetX) * sx
			oy := float64(out.Effects[i].OffsetY) * sy
			out.Effects[i].OffsetX = float32(ox*cos - oy*sin)
			out.Effects[i].OffsetY = float32(ox*sin + oy*cos)
			if out.Effects[i].BlurRadius > 0 && avgScale != 1 {
				out.Effects[i].BlurRadius = float32(min(float64(MaxBlurRadius), float64(out.Effects[i].BlurRadius)*avgScale))
			}
			if out.Effects[i].Spread > 0 && avgScale != 1 {
				out.Effects[i].Spread = float32(min(float64(MaxEffectSpread), float64(out.Effects[i].Spread)*avgScale))
			}
		}
	}
	if len(subOp.DryGrains) > 0 {
		out.DryGrains = make([]DryGrain, len(subOp.DryGrains))
		for i, g := range subOp.DryGrains {
			gx, gy := fn(float64(g.X)/dryGrid, float64(g.Y)/dryGrid)
			g.X = int32(math.Round(gx * dryGrid))
			g.Y = int32(math.Round(gy * dryGrid))
			g.Radius = max(1, int32(math.Round(float64(g.Radius)*avgScale)))
			if g.RadiusX != 0 {
				g.RadiusX = max(1, int32(math.Round(float64(g.RadiusX)*avgScale)))
			}
			if g.RadiusY != 0 {
				g.RadiusY = max(1, int32(math.Round(float64(g.RadiusY)*avgScale)))
			}
			if inst.Angle != 0 || flipAxis != "" {
				ang := float64(g.Angle) / dryGrid
				ang = dryTransformAbsAngle(ang, inst.Angle, flipAxis)
				g.Angle = int32(math.Round(ang * dryGrid))
			}
			out.DryGrains[i] = g
		}
	}
	if subOp.Image != nil {
		img := subOp.Image.Clone()
		cx, cy := fn(img.X+img.Width*0.5, img.Y+img.Height*0.5)
		w := img.Width * math.Abs(inst.scaleX())
		h := img.Height * math.Abs(inst.scaleY())
		img.X = cx - w*0.5
		img.Y = cy - h*0.5
		img.Width = w
		img.Height = h
		img.Angle = dryNormalizeAngleDeg(img.Angle + inst.Angle)
		out.Image = img
	}
	if subOp.Pattern != nil {
		out.Pattern = subOp.Pattern.Transform(fn, avgScale, inst.Angle, flipAxis)
	}
	if subOp.Smudge != nil {
		trSmudge, err := subOp.Smudge.Transform(fn, avgScale)
		if err != nil {
			return Operation{}, err
		}
		out.Smudge = trSmudge
	}
	if subOp.Symmetry != nil {
		out.Symmetry = subOp.Symmetry.Transform(fn, avgScale, inst.Angle, flipAxis)
	}
	if subOp.Warp != nil {
		out.Warp = subOp.Warp.Clone()
	}
	if subOp.StampImage != nil {
		out.StampImage = subOp.StampImage.Clone()
	}
	return out, nil
}

func applyTintRGBA64In(buf *image.RGBA64, bounds image.Rectangle, tintHex string) error {
	if buf == nil || tintHex == "" {
		return nil
	}
	rgb, err := parseColor(tintHex)
	if err != nil {
		return err
	}
	tr := uint16(rgb>>16) * 257
	tg := uint16(rgb>>8&255) * 257
	tb := uint16(rgb&255) * 257
	bounds = bounds.Intersect(buf.Bounds())
	if bounds.Empty() {
		return nil
	}
	parallelRows(bounds.Min.Y, bounds.Max.Y, bounds.Dx(), func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			off := buf.PixOffset(bounds.Min.X, y)
			row := buf.Pix[off : off+8*bounds.Dx()]
			for i := 0; i < len(row); i += 8 {
				p := row[i : i+8 : i+8]
				pa := uint16(p[6])<<8 | uint16(p[7])
				if pa == 0 {
					continue
				}
				r := mul16(uint16(p[0])<<8|uint16(p[1]), tr)
				g := mul16(uint16(p[2])<<8|uint16(p[3]), tg)
				b := mul16(uint16(p[4])<<8|uint16(p[5]), tb)
				p[0], p[1] = uint8(r>>8), uint8(r)
				p[2], p[3] = uint8(g>>8), uint8(g)
				p[4], p[5] = uint8(b>>8), uint8(b)
			}
		}
	})
	return nil
}

// applyBufferPostProcessing runs the standardized post-processing pipeline on a
// premultiplied RGBA64 buffer: Blur -> Texture -> ColorAdjust -> Mask -> Effects.
func applyBufferPostProcessing(
	ctx context.Context,
	buf *image.RGBA64,
	active image.Rectangle,
	pooled bool,
	blurRadius float32,
	tex *TextureOverlay,
	adj *ColorAdjust,
	mask *AlphaMask,
	effects []LayerEffect,
	scale int,
) (*image.RGBA64, image.Rectangle, bool, error) {
	return applyBufferPostProcessingWithUnderneath(
		ctx, buf, active, pooled,
		blurRadius, tex, adj, nil, nil, nil, mask, effects, nil, 0, 0, scale,
	)
}

// applyBufferPostProcessingWithUnderneath runs the full v0.4.25 standardized
// post-processing pipeline in exact order:
// BlurRadius -> Texture -> ColorAdjust -> LineartTint -> Symmetry -> Warp -> Mask -> Effects.
func applyBufferPostProcessingWithUnderneath(
	ctx context.Context,
	buf *image.RGBA64,
	active image.Rectangle,
	pooled bool,
	blurRadius float32,
	tex *TextureOverlay,
	adj *ColorAdjust,
	tint *LineartTintSpec,
	sym *SymmetrySpec,
	warp *WarpSpec,
	mask *AlphaMask,
	effects []LayerEffect,
	underneath *image.RGBA64,
	canvasW, canvasH int,
	scale int,
) (*image.RGBA64, image.Rectangle, bool, error) {
	if buf == nil || active.Empty() {
		return buf, image.Rectangle{}, pooled, nil
	}
	sc := max(1, scale)
	if canvasW <= 0 {
		canvasW = max(1, buf.Bounds().Dx()/sc)
	}
	if canvasH <= 0 {
		canvasH = max(1, buf.Bounds().Dy()/sc)
	}
	dirty := active
	if blurRadius > 0 {
		active = blurRGBA64In(buf, active, float64(blurRadius)*float64(sc))
		dirty = dirty.Union(active)
	}
	if tex != nil && tex.Strength > 0 {
		applyTextureRGBA64In(buf, active, tex, sc)
	}
	if !adj.IsZero() {
		adj.ApplyRGBA64(buf)
	}
	if !tint.IsZero() && underneath != nil {
		if err := ApplyLineartTint(ctx, buf, underneath, tint, sc); err != nil {
			return buf, dirty, pooled, err
		}
	}
	if sym != nil {
		symBuf := ApplySymmetryToBuffer(buf, sym, canvasW, canvasH, sc)
		if pooled {
			putRGBA64(buf, dirty)
		}
		buf = symBuf
		pooled = false
		dirty = buf.Rect
		active = rgba64AlphaBounds(buf)
		if active.Empty() {
			return buf, image.Rectangle{}, false, nil
		}
	}
	if warp != nil {
		defaultRect := [4]float64{0, 0, float64(canvasW), float64(canvasH)}
		warped, err := warp.WarpRGBA64(ctx, buf, defaultRect, sc)
		if err != nil {
			return buf, dirty, pooled, err
		}
		if pooled {
			putRGBA64(buf, dirty)
		}
		buf = warped
		pooled = false
		dirty = buf.Rect
		active = rgba64AlphaBounds(buf)
		if active.Empty() {
			return buf, image.Rectangle{}, false, nil
		}
	}
	if mask != nil {
		alphaMask, err := RenderAlphaMask(ctx, mask, buf.Bounds().Size(), sc)
		if err != nil {
			return buf, dirty, pooled, err
		}
		ApplyAlphaMaskToRGBA64(buf, alphaMask)
		active = rgba64AlphaBoundsIn(buf, dirty)
		if active.Empty() {
			return buf, image.Rectangle{}, pooled, nil
		}
	}
	if len(effects) > 0 {
		withEffects, err := ApplyEffectsToBufferWithUnderneath(ctx, buf, underneath, effects, sc)
		if err != nil {
			return buf, dirty, pooled, err
		}
		if pooled {
			putRGBA64(buf, dirty)
		}
		buf = withEffects
		pooled = false
		active = rgba64AlphaBounds(buf)
		return buf, active, pooled, nil
	}
	active = rgba64AlphaBoundsIn(buf, dirty)
	return buf, active, pooled, nil
}

func rasterImageBounds(img *RasterImageSpec) BoundsInfo {
	if img == nil {
		return BoundsInfo{Empty: true}
	}
	cx := img.X + img.Width*0.5
	cy := img.Y + img.Height*0.5
	hw, hh := img.Width*0.5, img.Height*0.5
	sin, cos := math.Sincos(img.Angle * math.Pi / 180.0)
	extX := math.Abs(hw*cos) + math.Abs(hh*sin)
	extY := math.Abs(hw*sin) + math.Abs(hh*cos)
	var acc boundsAcc
	acc.add(cx-extX, cy-extY)
	acc.add(cx+extX, cy+extY)
	return acc.finish([2]float64{cx, cy})
}

func symbolInstanceBounds(op Operation) BoundsInfo {
	if op.Symbol == nil || len(op.Symbol.Instances) == 0 || len(op.SymbolOps) == 0 {
		return BoundsInfo{Empty: true}
	}
	items := make([]BoundsInfo, 0, len(op.Symbol.Instances)*len(op.SymbolOps))
	for _, inst := range op.Symbol.Instances {
		for _, sub := range op.SymbolOps {
			tOp, err := transformOperationForInstance(sub, inst)
			if err != nil {
				continue
			}
			b := operationBounds(tOp)
			if !b.Empty {
				items = append(items, b)
			}
		}
	}
	return UnionBounds(items...)
}
