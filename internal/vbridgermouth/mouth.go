package vbridgermouth

import (
	"fmt"
	"math"
	"strings"
)

// MouthRole identifies the semantic role of a mouth rig layer.
type MouthRole string

const (
	RoleMouthCavity      MouthRole = "mouth_cavity"
	RoleMouthShadowUpper MouthRole = "mouth_shadow_upper"
	RoleTeethUpper       MouthRole = "teeth_upper"
	RoleTeethLower       MouthRole = "teeth_lower"
	RoleTongueBase       MouthRole = "tongue_base"
	RoleTongueTip        MouthRole = "tongue_tip"
	RoleLipUpper         MouthRole = "lip_upper"
	RoleLipLower         MouthRole = "lip_lower"
	RoleLipCornerL       MouthRole = "lip_corner_l"
	RoleLipCornerR       MouthRole = "lip_corner_r"
	RoleChinShadow       MouthRole = "chin_shadow"
	RoleCheekPuffL       MouthRole = "cheek_puff_l"
	RoleCheekPuffR       MouthRole = "cheek_puff_r"
	RoleMouthLegacy      MouthRole = "mouth_legacy"
)

// recommendedRoles lists the 13 core VBridger oral cavity roles used for coverage calculation.
var recommendedRoles = []MouthRole{
	RoleMouthCavity,
	RoleMouthShadowUpper,
	RoleTeethUpper,
	RoleTeethLower,
	RoleTongueBase,
	RoleTongueTip,
	RoleLipUpper,
	RoleLipLower,
	RoleLipCornerL,
	RoleLipCornerR,
	RoleChinShadow,
	RoleCheekPuffL,
	RoleCheekPuffR,
}

// maskedRoles are clipped against RoleMouthCavity when present.
var maskedRoles = []MouthRole{
	RoleMouthShadowUpper,
	RoleTeethUpper,
	RoleTeethLower,
	RoleTongueBase,
	RoleTongueTip,
}

// PartInput describes a single source layer/part fed into the VBridger mouth compiler.
type PartInput struct {
	PartID string
	Name   string
	Bounds [4]float64
	Pivot  [2]float64
	Role   MouthRole
}

// Options configures grid resolution, deformation amplitudes, and shadow styling.
type Options struct {
	GridCols           int
	GridRows           int
	MaxOpenPx          float64
	MaxWidePx          float64
	MaxTongueOutPx     float64
	EnableVBridgerAxes bool
	ShadowTint         [3]float64
	ShadowMaxOpacity   float64
}

// DefaultOptions returns the standard VBridger mouth compiler configuration.
func DefaultOptions() Options {
	return Options{
		GridCols:           3,
		GridRows:           3,
		MaxOpenPx:          28.0,
		MaxWidePx:          14.0,
		MaxTongueOutPx:     22.0,
		EnableVBridgerAxes: true,
		ShadowTint:         [3]float64{0.42, 0.25, 0.32},
		ShadowMaxOpacity:   0.55,
	}
}

// MaskSpec describes an Inochi2D mask attachment from PartID onto SourcePartID.
type MaskSpec struct {
	PartID       string
	SourcePartID string
	Mode         string
}

// StyleSpec describes blend-mode, opacity, and tint styling for a mouth part.
type StyleSpec struct {
	PartID      string
	BlendMode   string
	BaseOpacity float64
	Tint        *[3]float64
}

// ChannelSpec describes a single flattened parameter binding channel for a part property.
type ChannelSpec struct {
	PartID          string
	Property        string
	Values          []float32
	InterpolateMode string
}

// MouthParamSpec describes a 1D or 2D Inochi2D parameter with its binding channels.
type MouthParamSpec struct {
	Name           string
	IsVec2         bool
	KeysX          []float32
	KeysY          []float32
	DefaultX       float32
	DefaultY       float32
	TrackingSource string
	Channels       []ChannelSpec
}

// MouthPlan is the compiled output of CompileVBridgerMouth.
type MouthPlan struct {
	DetectedRoles      map[MouthRole]string
	Masks              []MaskSpec
	Styles             []StyleSpec
	Parameters         []MouthParamSpec
	VBridgerCoverage   float64
	MissingRecommended []MouthRole
}

type roleRule struct {
	role     MouthRole
	patterns []string
}

// Ordered from most specific to most general so e.g. "mouth-shadow-upper"
// matches before "mouth-cavity" or "mouth".
var autoClassifyRules = []roleRule{
	{RoleMouthShadowUpper, []string{"mouth-shadow-upper", "mouth-shadow", "cavity-shadow", "oral-shadow", "口腔阴影", "口腔影"}},
	{RoleMouthCavity, []string{"mouth-cavity", "mouth-inside", "mouth-inner", "oral-cavity", "口腔", "口内"}},
	{RoleTeethUpper, []string{"teeth-upper", "upper-teeth", "tooth-upper", "上牙", "上齿"}},
	{RoleTeethLower, []string{"teeth-lower", "lower-teeth", "tooth-lower", "下牙", "下齿"}},
	{RoleTongueBase, []string{"tongue-base", "tongue-root", "舌根"}},
	{RoleTongueTip, []string{"tongue-tip", "舌尖"}},
	{RoleLipCornerL, []string{"lip-corner-l", "mouth-corner-l", "corner-l", "左嘴角", "嘴角左"}},
	{RoleLipCornerR, []string{"lip-corner-r", "mouth-corner-r", "corner-r", "右嘴角", "嘴角右"}},
	{RoleLipUpper, []string{"lip-upper", "upper-lip", "上唇"}},
	{RoleLipLower, []string{"lip-lower", "lower-lip", "下唇"}},
	{RoleChinShadow, []string{"chin-shadow", "under-lip-shadow", "下巴阴影", "下巴影"}},
	{RoleCheekPuffL, []string{"cheek-puff-l", "puff-l", "左鼓腮", "鼓腮左"}},
	{RoleCheekPuffR, []string{"cheek-puff-r", "puff-r", "右鼓腮", "鼓腮右"}},
	{RoleMouthLegacy, []string{"mouth-legacy", "mouth-closed", "mouth-line", "mouth", "嘴巴", "嘴"}},
}

func normalizeName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	return s
}

func matchesRule(norm string, raw string, patterns []string) bool {
	for _, pat := range patterns {
		if strings.Contains(norm, pat) || strings.Contains(raw, pat) {
			return true
		}
	}
	return false
}

// ClassifyMouthParts maps detected MouthRoles to their PartID.
// Explicit PartInput.Role values always take precedence over name-based auto-classification.
func ClassifyMouthParts(parts []PartInput) map[MouthRole]string {
	roles := make(map[MouthRole]string)
	usedParts := make(map[string]bool)

	// Pass 1: honor explicit roles.
	for _, p := range parts {
		if p.PartID == "" || p.Role == "" {
			continue
		}
		if _, exists := roles[p.Role]; !exists {
			roles[p.Role] = p.PartID
			usedParts[p.PartID] = true
		}
	}

	// Pass 2: auto-classify remaining parts using EN + CJK rules.
	for _, p := range parts {
		if p.PartID == "" || usedParts[p.PartID] {
			continue
		}
		label := p.Name
		if strings.TrimSpace(label) == "" {
			label = p.PartID
		}
		norm := normalizeName(label)
		raw := strings.ToLower(strings.TrimSpace(label))

		matched := false
		for _, rule := range autoClassifyRules {
			if matchesRule(norm, raw, rule.patterns) {
				if _, exists := roles[rule.role]; !exists {
					roles[rule.role] = p.PartID
					usedParts[p.PartID] = true
				}
				matched = true
				break
			}
		}
		if matched {
			continue
		}

		// Generic tongue fallback ("tongue" / "舌") fills base then tip.
		if strings.Contains(norm, "tongue") || strings.Contains(raw, "舌") {
			if _, exists := roles[RoleTongueBase]; !exists {
				roles[RoleTongueBase] = p.PartID
				usedParts[p.PartID] = true
			} else if _, exists := roles[RoleTongueTip]; !exists {
				roles[RoleTongueTip] = p.PartID
				usedParts[p.PartID] = true
			}
		}
	}

	return roles
}

func normalizeOptions(opts Options) (Options, error) {
	def := DefaultOptions()
	if opts.GridCols < 0 || opts.GridRows < 0 {
		return opts, fmt.Errorf("vbridgermouth: grid dimensions must be non-negative (got %dx%d)", opts.GridCols, opts.GridRows)
	}
	if opts.GridCols == 0 {
		opts.GridCols = def.GridCols
	}
	if opts.GridRows == 0 {
		opts.GridRows = def.GridRows
	}
	if opts.GridCols < 2 || opts.GridRows < 2 {
		return opts, fmt.Errorf("vbridgermouth: grid dimensions must be >= 2 (got %dx%d)", opts.GridCols, opts.GridRows)
	}
	if opts.MaxOpenPx <= 0 {
		opts.MaxOpenPx = def.MaxOpenPx
	}
	if opts.MaxWidePx <= 0 {
		opts.MaxWidePx = def.MaxWidePx
	}
	if opts.MaxTongueOutPx <= 0 {
		opts.MaxTongueOutPx = def.MaxTongueOutPx
	}
	if opts.ShadowMaxOpacity <= 0 {
		opts.ShadowMaxOpacity = def.ShadowMaxOpacity
	}
	if opts.ShadowMaxOpacity > 1 {
		opts.ShadowMaxOpacity = 1
	}
	if opts.ShadowTint == ([3]float64{0, 0, 0}) {
		opts.ShadowTint = def.ShadowTint
	}
	return opts, nil
}

func linspace(minVal, maxVal float32, n int) []float32 {
	out := make([]float32, n)
	if n == 1 {
		out[0] = minVal
		return out
	}
	step := (maxVal - minVal) / float32(n-1)
	for i := range n {
		out[i] = minVal + float32(i)*step
	}
	out[n-1] = maxVal
	return out
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// CompileVBridgerMouth classifies mouth parts, assigns oral cavity masks and shadow styles,
// and compiles the 2D MouthForm×MouthOpen matrix plus optional VBridger 1D tracking axes.
func CompileVBridgerMouth(parts []PartInput, opts Options) (*MouthPlan, error) {
	if len(parts) == 0 {
		return nil, fmt.Errorf("vbridgermouth: at least one mouth part is required")
	}
	opts, err := normalizeOptions(opts)
	if err != nil {
		return nil, err
	}

	roles := ClassifyMouthParts(parts)
	if len(roles) == 0 {
		return nil, fmt.Errorf("vbridgermouth: no recognizable mouth roles found in %d parts", len(parts))
	}

	// Coverage & missing recommended roles.
	var missing []MouthRole
	presentRecommended := 0
	for _, r := range recommendedRoles {
		if _, ok := roles[r]; ok {
			presentRecommended++
		} else {
			missing = append(missing, r)
		}
	}
	coverage := float64(presentRecommended) / float64(len(recommendedRoles))

	// Masks: clip inner oral layers against mouth_cavity when present.
	var masks []MaskSpec
	if cavityID, hasCavity := roles[RoleMouthCavity]; hasCavity {
		for _, r := range maskedRoles {
			if pid, ok := roles[r]; ok {
				masks = append(masks, MaskSpec{
					PartID:       pid,
					SourcePartID: cavityID,
					Mode:         "Mask",
				})
			}
		}
	}

	// Styles: Multiply blend + shadow tint on shadow roles.
	var styles []StyleSpec
	if pid, ok := roles[RoleMouthShadowUpper]; ok {
		tint := opts.ShadowTint
		styles = append(styles, StyleSpec{
			PartID:      pid,
			BlendMode:   "Multiply",
			BaseOpacity: opts.ShadowMaxOpacity,
			Tint:        &tint,
		})
	}
	if pid, ok := roles[RoleChinShadow]; ok {
		tint := opts.ShadowTint
		styles = append(styles, StyleSpec{
			PartID:      pid,
			BlendMode:   "Multiply",
			BaseOpacity: opts.ShadowMaxOpacity * 0.7,
			Tint:        &tint,
		})
	}

	// Parameters: 2D MouthForm × MouthOpen grid first.
	params := []MouthParamSpec{
		buildMouthGridParam(roles, opts),
	}

	if opts.EnableVBridgerAxes {
		axes := buildVBridgerAxes(roles, opts)
		params = append(params, axes...)
	}

	return &MouthPlan{
		DetectedRoles:      roles,
		Masks:              masks,
		Styles:             styles,
		Parameters:         params,
		VBridgerCoverage:   coverage,
		MissingRecommended: missing,
	}, nil
}

// buildMouthGridParam constructs the 2D MouthForm (X: -1..1) × MouthOpen (Y: 0..1) parameter.
// Channels are flattened X-major (Y varies fastest) matching InochiParameter convention.
func buildMouthGridParam(roles map[MouthRole]string, opts Options) MouthParamSpec {
	keysX := linspace(-1.0, 1.0, opts.GridCols)
	keysY := linspace(0.0, 1.0, opts.GridRows)
	n := len(keysX) * len(keysY)

	newBuf := func() []float32 { return make([]float32, n) }
	addChan := func(channels *[]ChannelSpec, partID, prop string, vals []float32) {
		*channels = append(*channels, ChannelSpec{
			PartID:          partID,
			Property:        prop,
			Values:          vals,
			InterpolateMode: "Cubic",
		})
	}

	var channels []ChannelSpec

	// Mouth cavity: scales open vertically, narrows on U/O (negative form) and widens on I/E/smile (positive form).
	if pid, ok := roles[RoleMouthCavity]; ok {
		ty, sx, sy, op := newBuf(), newBuf(), newBuf(), newBuf()
		for xi, fx := range keysX {
			form := float64(fx)
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(open * opts.MaxOpenPx * 0.25)
				sx[idx] = float32(1.0 + form*0.22*(0.35+0.65*open))
				sy[idx] = float32(0.08 + open*0.92*(1.0-0.12*math.Max(0, form)))
				op[idx] = float32(clamp01(open*1.35 + 0.05))
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "transform.s.x", sx)
		addChan(&channels, pid, "transform.s.y", sy)
		addChan(&channels, pid, "opacity", op)
	}

	if pid, ok := roles[RoleMouthShadowUpper]; ok {
		ty, op := newBuf(), newBuf()
		for xi := range keysX {
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(-open * opts.MaxOpenPx * 0.12)
				op[idx] = float32(clamp01(open * opts.ShadowMaxOpacity))
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "opacity", op)
	}

	if pid, ok := roles[RoleTeethUpper]; ok {
		ty, sx := newBuf(), newBuf()
		for xi, fx := range keysX {
			form := float64(fx)
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(-open * opts.MaxOpenPx * 0.16)
				sx[idx] = float32(1.0 + form*0.10)
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "transform.s.x", sx)
	}

	if pid, ok := roles[RoleTeethLower]; ok {
		ty, sx := newBuf(), newBuf()
		for xi, fx := range keysX {
			form := float64(fx)
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(open * opts.MaxOpenPx * 0.42)
				sx[idx] = float32(1.0 + form*0.10)
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "transform.s.x", sx)
	}

	if pid, ok := roles[RoleTongueBase]; ok {
		ty, sx := newBuf(), newBuf()
		for xi, fx := range keysX {
			form := float64(fx)
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(open * opts.MaxOpenPx * 0.28)
				sx[idx] = float32(1.0 + form*0.08)
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "transform.s.x", sx)
	}

	if pid, ok := roles[RoleTongueTip]; ok {
		ty, sy := newBuf(), newBuf()
		for xi := range keysX {
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(open * opts.MaxOpenPx * 0.34)
				sy[idx] = float32(0.85 + open*0.25)
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "transform.s.y", sy)
	}

	if pid, ok := roles[RoleLipUpper]; ok {
		ty, sx := newBuf(), newBuf()
		for xi, fx := range keysX {
			form := float64(fx)
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(-open * opts.MaxOpenPx * 0.32)
				sx[idx] = float32(1.0 + form*0.18)
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "transform.s.x", sx)
	}

	if pid, ok := roles[RoleLipLower]; ok {
		ty, sx := newBuf(), newBuf()
		for xi, fx := range keysX {
			form := float64(fx)
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(open * opts.MaxOpenPx * 0.68)
				sx[idx] = float32(1.0 + form*0.16)
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "transform.s.x", sx)
	}

	if pid, ok := roles[RoleLipCornerL]; ok {
		tx, ty := newBuf(), newBuf()
		for xi, fx := range keysX {
			form := float64(fx)
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				tx[idx] = float32(-form * opts.MaxWidePx)
				ty[idx] = float32(-form*opts.MaxOpenPx*0.24 + open*opts.MaxOpenPx*0.16)
			}
		}
		addChan(&channels, pid, "transform.t.x", tx)
		addChan(&channels, pid, "transform.t.y", ty)
	}

	if pid, ok := roles[RoleLipCornerR]; ok {
		tx, ty := newBuf(), newBuf()
		for xi, fx := range keysX {
			form := float64(fx)
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				tx[idx] = float32(form * opts.MaxWidePx)
				ty[idx] = float32(-form*opts.MaxOpenPx*0.24 + open*opts.MaxOpenPx*0.16)
			}
		}
		addChan(&channels, pid, "transform.t.x", tx)
		addChan(&channels, pid, "transform.t.y", ty)
	}

	if pid, ok := roles[RoleChinShadow]; ok {
		ty, op := newBuf(), newBuf()
		for xi := range keysX {
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(open * opts.MaxOpenPx * 0.58)
				op[idx] = float32(clamp01((0.2 + 0.8*open) * opts.ShadowMaxOpacity * 0.7))
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "opacity", op)
	}

	// Legacy 2-layer fallback support.
	if pid, ok := roles[RoleMouthLegacy]; ok {
		ty, sx, sy := newBuf(), newBuf(), newBuf()
		for xi, fx := range keysX {
			form := float64(fx)
			for yi, fy := range keysY {
				open := float64(fy)
				idx := xi*len(keysY) + yi
				ty[idx] = float32(open * opts.MaxOpenPx * 0.25)
				sx[idx] = float32(1.0 + form*0.20)
				sy[idx] = float32(0.15 + open*0.85)
			}
		}
		addChan(&channels, pid, "transform.t.y", ty)
		addChan(&channels, pid, "transform.s.x", sx)
		addChan(&channels, pid, "transform.s.y", sy)
	}

	return MouthParamSpec{
		Name:           "Mouth",
		IsVec2:         true,
		KeysX:          keysX,
		KeysY:          keysY,
		DefaultX:       0,
		DefaultY:       0,
		TrackingSource: "mouthForm,mouthOpen",
		Channels:       channels,
	}
}

func buildVBridgerAxes(roles map[MouthRole]string, opts Options) []MouthParamSpec {
	unitKeys := []float32{0, 0.5, 1}
	biKeys := []float32{-1, 0, 1}

	add1D := func(channels *[]ChannelSpec, pid, prop string, v0, v1, v2 float32, mode string) {
		*channels = append(*channels, ChannelSpec{
			PartID:          pid,
			Property:        prop,
			Values:          []float32{v0, v1, v2},
			InterpolateMode: mode,
		})
	}

	openPx := float32(opts.MaxOpenPx)
	widePx := float32(opts.MaxWidePx)
	tonguePx := float32(opts.MaxTongueOutPx)

	var axes []MouthParamSpec

	// 1. MouthFunnel
	{
		var ch []ChannelSpec
		if pid, ok := roles[RoleMouthCavity]; ok {
			add1D(&ch, pid, "transform.s.x", 1, 0.85, 0.70, "Cubic")
			add1D(&ch, pid, "transform.s.y", 1, 1.12, 1.24, "Cubic")
		}
		if pid, ok := roles[RoleLipUpper]; ok {
			add1D(&ch, pid, "transform.t.y", 0, -openPx*0.10, -openPx*0.20, "Cubic")
			add1D(&ch, pid, "transform.s.x", 1, 0.88, 0.75, "Cubic")
		}
		if pid, ok := roles[RoleLipLower]; ok {
			add1D(&ch, pid, "transform.t.y", 0, openPx*0.12, openPx*0.24, "Cubic")
			add1D(&ch, pid, "transform.s.x", 1, 0.88, 0.75, "Cubic")
		}
		if pid, ok := roles[RoleLipCornerL]; ok {
			add1D(&ch, pid, "transform.t.x", 0, widePx*0.28, widePx*0.55, "Cubic")
		}
		if pid, ok := roles[RoleLipCornerR]; ok {
			add1D(&ch, pid, "transform.t.x", 0, -widePx*0.28, -widePx*0.55, "Cubic")
		}
		if pid, ok := roles[RoleMouthLegacy]; ok {
			add1D(&ch, pid, "transform.s.x", 1, 0.86, 0.72, "Cubic")
			add1D(&ch, pid, "transform.s.y", 1, 1.10, 1.20, "Cubic")
		}
		axes = append(axes, MouthParamSpec{
			Name:           "MouthFunnel",
			IsVec2:         false,
			KeysX:          unitKeys,
			DefaultX:       0,
			TrackingSource: "mouthFunnel",
			Channels:       ch,
		})
	}

	// 2. MouthPucker
	{
		var ch []ChannelSpec
		if pid, ok := roles[RoleMouthCavity]; ok {
			add1D(&ch, pid, "transform.s.x", 1, 0.78, 0.56, "Cubic")
			add1D(&ch, pid, "transform.s.y", 1, 0.88, 0.76, "Cubic")
		}
		if pid, ok := roles[RoleLipUpper]; ok {
			add1D(&ch, pid, "transform.s.x", 1, 0.80, 0.60, "Cubic")
			add1D(&ch, pid, "transform.t.y", 0, -openPx*0.04, -openPx*0.08, "Cubic")
		}
		if pid, ok := roles[RoleLipLower]; ok {
			add1D(&ch, pid, "transform.s.x", 1, 0.80, 0.60, "Cubic")
			add1D(&ch, pid, "transform.t.y", 0, openPx*0.04, openPx*0.08, "Cubic")
		}
		if pid, ok := roles[RoleLipCornerL]; ok {
			add1D(&ch, pid, "transform.t.x", 0, widePx*0.42, widePx*0.85, "Cubic")
		}
		if pid, ok := roles[RoleLipCornerR]; ok {
			add1D(&ch, pid, "transform.t.x", 0, -widePx*0.42, -widePx*0.85, "Cubic")
		}
		if pid, ok := roles[RoleMouthLegacy]; ok {
			add1D(&ch, pid, "transform.s.x", 1, 0.78, 0.56, "Cubic")
		}
		axes = append(axes, MouthParamSpec{
			Name:           "MouthPucker",
			IsVec2:         false,
			KeysX:          unitKeys,
			DefaultX:       0,
			TrackingSource: "mouthPucker",
			Channels:       ch,
		})
	}

	// 3. MouthShrugUpper
	{
		var ch []ChannelSpec
		if pid, ok := roles[RoleLipUpper]; ok {
			add1D(&ch, pid, "transform.t.y", 0, -openPx*0.18, -openPx*0.36, "Linear")
		}
		if pid, ok := roles[RoleTeethUpper]; ok {
			add1D(&ch, pid, "transform.t.y", 0, -openPx*0.08, -openPx*0.16, "Linear")
		}
		if pid, ok := roles[RoleMouthShadowUpper]; ok {
			add1D(&ch, pid, "transform.t.y", 0, -openPx*0.12, -openPx*0.24, "Linear")
		}
		axes = append(axes, MouthParamSpec{
			Name:           "MouthShrugUpper",
			IsVec2:         false,
			KeysX:          unitKeys,
			DefaultX:       0,
			TrackingSource: "mouthShrugUpper",
			Channels:       ch,
		})
	}

	// 4. MouthShrugLower
	{
		var ch []ChannelSpec
		if pid, ok := roles[RoleLipLower]; ok {
			add1D(&ch, pid, "transform.t.y", 0, -openPx*0.16, -openPx*0.32, "Linear")
		}
		if pid, ok := roles[RoleTeethLower]; ok {
			add1D(&ch, pid, "transform.t.y", 0, -openPx*0.08, -openPx*0.16, "Linear")
		}
		if pid, ok := roles[RoleChinShadow]; ok {
			add1D(&ch, pid, "transform.t.y", 0, -openPx*0.14, -openPx*0.28, "Linear")
		}
		axes = append(axes, MouthParamSpec{
			Name:           "MouthShrugLower",
			IsVec2:         false,
			KeysX:          unitKeys,
			DefaultX:       0,
			TrackingSource: "mouthShrugLower",
			Channels:       ch,
		})
	}

	// 5. MouthX
	{
		var ch []ChannelSpec
		shiftRoles := []MouthRole{
			RoleMouthCavity,
			RoleLipUpper,
			RoleLipLower,
			RoleLipCornerL,
			RoleLipCornerR,
			RoleTeethUpper,
			RoleTeethLower,
			RoleTongueBase,
			RoleTongueTip,
			RoleMouthLegacy,
		}
		for _, r := range shiftRoles {
			if pid, ok := roles[r]; ok {
				add1D(&ch, pid, "transform.t.x", -widePx*0.75, 0, widePx*0.75, "Linear")
			}
		}
		axes = append(axes, MouthParamSpec{
			Name:           "MouthX",
			IsVec2:         false,
			KeysX:          biKeys,
			DefaultX:       0,
			TrackingSource: "mouthX",
			Channels:       ch,
		})
	}

	// 6. TongueOut
	{
		var ch []ChannelSpec
		if pid, ok := roles[RoleTongueBase]; ok {
			add1D(&ch, pid, "transform.t.y", 0, tonguePx*0.35, tonguePx*0.65, "Cubic")
			add1D(&ch, pid, "opacity", 0, 0.75, 1.0, "Linear")
		}
		if pid, ok := roles[RoleTongueTip]; ok {
			add1D(&ch, pid, "transform.t.y", 0, tonguePx*0.55, tonguePx, "Cubic")
			add1D(&ch, pid, "transform.s.y", 0.85, 1.05, 1.25, "Cubic")
			add1D(&ch, pid, "opacity", 0, 0.85, 1.0, "Linear")
		}
		axes = append(axes, MouthParamSpec{
			Name:           "TongueOut",
			IsVec2:         false,
			KeysX:          unitKeys,
			DefaultX:       0,
			TrackingSource: "tongueOut",
			Channels:       ch,
		})
	}

	// 7. CheekPuff_L
	{
		var ch []ChannelSpec
		if pid, ok := roles[RoleCheekPuffL]; ok {
			add1D(&ch, pid, "transform.s.x", 1, 1.18, 1.35, "Cubic")
			add1D(&ch, pid, "transform.s.y", 1, 1.12, 1.22, "Cubic")
			add1D(&ch, pid, "opacity", 0, 0.65, 1.0, "Linear")
		}
		axes = append(axes, MouthParamSpec{
			Name:           "CheekPuff_L",
			IsVec2:         false,
			KeysX:          unitKeys,
			DefaultX:       0,
			TrackingSource: "cheekPuff",
			Channels:       ch,
		})
	}

	// 8. CheekPuff_R
	{
		var ch []ChannelSpec
		if pid, ok := roles[RoleCheekPuffR]; ok {
			add1D(&ch, pid, "transform.s.x", 1, 1.18, 1.35, "Cubic")
			add1D(&ch, pid, "transform.s.y", 1, 1.12, 1.22, "Cubic")
			add1D(&ch, pid, "opacity", 0, 0.65, 1.0, "Linear")
		}
		axes = append(axes, MouthParamSpec{
			Name:           "CheekPuff_R",
			IsVec2:         false,
			KeysX:          unitKeys,
			DefaultX:       0,
			TrackingSource: "cheekPuff",
			Channels:       ch,
		})
	}

	return axes
}
