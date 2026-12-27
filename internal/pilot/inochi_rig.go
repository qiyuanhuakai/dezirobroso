package pilot

import (
	"bytes"
	"dezirobroso/internal/castshadow"
	"dezirobroso/internal/normalmap"
	"dezirobroso/internal/petmotion"
	"dezirobroso/internal/skeleton"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"math"
	"strconv"
	"strings"
)

// InochiRig describes one- and two-dimensional controls and optional part pivots.
type InochiRig struct {
	Masks           map[string][]InochiMaskSource `json:"masks,omitempty"`
	Attachments     []Attachment                  `json:"attachments,omitempty"`
	Correctives     []petmotion.Corrective        `json:"correctives,omitempty"`
	Actions         petmotion.Program             `json:"actions,omitempty"`
	Rest            map[string]InochiRest         `json:"rest_v1,omitempty"`
	Pendulums       []InochiPendulum              `json:"pendulums,omitempty"`
	Parameters      []InochiParameter             `json:"parameters"`
	Pivots          map[string][]float32          `json:"pivots_xy_px,omitempty"`
	Groups          []InochiGroup                 `json:"groups,omitempty"`
	Meshes          map[string]InochiGrid         `json:"meshes,omitempty"`
	PartStyles      []InochiPartStyle             `json:"part_styles,omitempty"`
	Animations      []InochiAnimation             `json:"animations,omitempty"`
	Skeleton        *skeleton.Skeleton            `json:"skeleton,omitempty"`
	AutoCastShadows bool                          `json:"auto_cast_shadows,omitempty"`
	CastShadows     []InochiCastShadowRule        `json:"cast_shadows,omitempty"`
}

// InochiCastShadowRule configures a stock Inochi2D v0.8.7 dynamic cast-shadow
// (Multiply + Mask Part) between a caster part and a receiver part.
type InochiCastShadowRule struct {
	Name           string   `json:"name,omitempty"`
	CasterID       string   `json:"caster_id"`
	ReceiverID     string   `json:"receiver_id"`
	ShadowColor    string   `json:"shadow_color,omitempty"`
	Opacity        *float64 `json:"opacity,omitempty"`
	OffsetX        float64  `json:"offset_x,omitempty"`
	OffsetY        float64  `json:"offset_y,omitempty"`
	BlurRadiusPx   *int     `json:"blur_radius_px,omitempty"`
	LightShiftPx   *float64 `json:"light_shift_px,omitempty"`
	InheritDeforms *bool    `json:"inherit_deforms,omitempty"`
}

// ToCastRule converts an InochiCastShadowRule into a normalized castshadow.CastRule.
func (r InochiCastShadowRule) ToCastRule() (castshadow.CastRule, error) {
	c := castshadow.DefaultShadowColor
	if strings.TrimSpace(r.ShadowColor) != "" {
		parsed, err := parseCastShadowHexColor(r.ShadowColor)
		if err != nil {
			return castshadow.CastRule{}, err
		}
		c = parsed
	}
	opacity := castshadow.DefaultOpacity
	if r.Opacity != nil {
		opacity = *r.Opacity
	}
	blur := castshadow.DefaultBlurRadiusPx
	if r.BlurRadiusPx != nil {
		blur = *r.BlurRadiusPx
	}
	lightShift := castshadow.DefaultLightShiftPx
	if r.LightShiftPx != nil {
		lightShift = *r.LightShiftPx
	}
	inheritDeforms := true
	if r.InheritDeforms != nil {
		inheritDeforms = *r.InheritDeforms
	}
	rule := castshadow.CastRule{
		Name:           strings.TrimSpace(r.Name),
		CasterID:       strings.TrimSpace(r.CasterID),
		ReceiverID:     strings.TrimSpace(r.ReceiverID),
		ShadowColor:    c,
		Opacity:        opacity,
		OffsetX:        r.OffsetX,
		OffsetY:        r.OffsetY,
		BlurRadiusPx:   blur,
		LightShiftPx:   lightShift,
		InheritDeforms: inheritDeforms,
	}
	if err := rule.Validate(); err != nil {
		return castshadow.CastRule{}, err
	}
	if rule.Name == "" {
		rule.Name = fmt.Sprintf("cast_%s_to_%s", rule.CasterID, rule.ReceiverID)
	}
	return rule, nil
}

// InochiCastShadowRuleFromCastRule converts a castshadow.CastRule into an
// InochiRig-serializable InochiCastShadowRule.
func InochiCastShadowRuleFromCastRule(r castshadow.CastRule) InochiCastShadowRule {
	n := r.Normalized()
	op := n.Opacity
	blur := n.BlurRadiusPx
	shift := n.LightShiftPx
	inherit := n.InheritDeforms
	hex := fmt.Sprintf("#%02X%02X%02X", n.ShadowColor.R, n.ShadowColor.G, n.ShadowColor.B)
	if n.ShadowColor.A != 0xFF {
		hex = fmt.Sprintf("#%02X%02X%02X%02X", n.ShadowColor.R, n.ShadowColor.G, n.ShadowColor.B, n.ShadowColor.A)
	}
	return InochiCastShadowRule{
		Name:           n.Name,
		CasterID:       n.CasterID,
		ReceiverID:     n.ReceiverID,
		ShadowColor:    hex,
		Opacity:        &op,
		OffsetX:        n.OffsetX,
		OffsetY:        n.OffsetY,
		BlurRadiusPx:   &blur,
		LightShiftPx:   &shift,
		InheritDeforms: &inherit,
	}
}

func parseCastShadowHexColor(raw string) (color.NRGBA, error) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	switch len(s) {
	case 3:
		r, err1 := strconv.ParseUint(s[0:1], 16, 8)
		g, err2 := strconv.ParseUint(s[1:2], 16, 8)
		b, err3 := strconv.ParseUint(s[2:3], 16, 8)
		if err1 != nil || err2 != nil || err3 != nil {
			return color.NRGBA{}, fmt.Errorf("invalid hex shadow_color %q", raw)
		}
		return color.NRGBA{R: uint8(r * 17), G: uint8(g * 17), B: uint8(b * 17), A: 0xFF}, nil
	case 6:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return color.NRGBA{}, fmt.Errorf("invalid hex shadow_color %q", raw)
		}
		return color.NRGBA{R: uint8(v >> 16), G: uint8((v >> 8) & 0xFF), B: uint8(v & 0xFF), A: 0xFF}, nil
	case 8:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return color.NRGBA{}, fmt.Errorf("invalid hex shadow_color %q", raw)
		}
		return color.NRGBA{R: uint8(v >> 24), G: uint8((v >> 16) & 0xFF), B: uint8((v >> 8) & 0xFF), A: uint8(v & 0xFF)}, nil
	default:
		return color.NRGBA{}, fmt.Errorf("invalid hex shadow_color %q (expected #RGB, #RRGGBB, or #RRGGBBAA)", raw)
	}
}

func (rig InochiRig) checkCastShadows(targets map[string]inochiTarget) error {
	if len(rig.CastShadows) == 0 {
		return nil
	}
	seenNames := make(map[string]bool, len(rig.CastShadows))
	for i, raw := range rig.CastShadows {
		if strings.ContainsRune(raw.Name, 0) {
			return fmt.Errorf("E_INOCHI_RIG: cast_shadows[%d] has invalid name", i)
		}
		rule, err := raw.ToCastRule()
		if err != nil {
			return fmt.Errorf("E_INOCHI_RIG: cast_shadows[%d]: %w", i, err)
		}
		caster := targets[rule.CasterID]
		if caster.ID == 0 || caster.Group {
			return fmt.Errorf("E_INOCHI_RIG: cast_shadows[%d] requires an enabled caster part %q", i, rule.CasterID)
		}
		receiver := targets[rule.ReceiverID]
		if receiver.ID == 0 || receiver.Group {
			return fmt.Errorf("E_INOCHI_RIG: cast_shadows[%d] requires an enabled receiver part %q", i, rule.ReceiverID)
		}
		if rule.BlurRadiusPx < 0 || rule.BlurRadiusPx > 128 {
			return fmt.Errorf("E_INOCHI_RIG: cast_shadows[%d] blur_radius_px must be in [0, 128]", i)
		}
		if math.Abs(rule.OffsetX) > float64(MaxCanvasDimension) || math.Abs(rule.OffsetY) > float64(MaxCanvasDimension) {
			return fmt.Errorf("E_INOCHI_RIG: cast_shadows[%d] offset exceeds canvas bounds", i)
		}
		if rule.LightShiftPx > float64(MaxCanvasDimension) {
			return fmt.Errorf("E_INOCHI_RIG: cast_shadows[%d] light_shift_px exceeds canvas bounds", i)
		}
		if seenNames[rule.Name] {
			return fmt.Errorf("E_INOCHI_RIG: duplicate cast_shadows rule name %q", rule.Name)
		}
		seenNames[rule.Name] = true
	}
	return nil
}

// InochiAutoNormal configures automatic 2.5D tangent-space normal/bump map
// generation for an enabled Part (embedded into INP TEX_SECT slot 2).
type InochiAutoNormal struct {
	Enabled             bool    `json:"enabled"`
	Profile             string  `json:"profile,omitempty"`
	Mode                string  `json:"mode,omitempty"`
	FaceMode            string  `json:"face_mode,omitempty"`
	SilhouetteWeight    float64 `json:"silhouette_weight,omitempty"`
	LocalReliefStrength float64 `json:"local_relief_strength,omitempty"`
	RadiusPx            float64 `json:"radius_px,omitempty"`
	Strength            float64 `json:"strength,omitempty"`
	InvertY             bool    `json:"invert_y,omitempty"`
	StrokeAngleDeg      float64 `json:"stroke_angle_deg,omitempty"`
	Anisotropy          float64 `json:"anisotropy,omitempty"`
	DepthBias           float64 `json:"depth_bias,omitempty"`
	BlurPasses          int     `json:"blur_passes,omitempty"`
}

func validateInochiAutoNormal(label string, cfg *InochiAutoNormal) error {
	if cfg == nil {
		return nil
	}
	switch normalmap.Profile(cfg.Profile) {
	case "", normalmap.ProfileDome, normalmap.ProfilePillow, normalmap.ProfileBevel,
		normalmap.ProfileCylinder, normalmap.ProfileFlat, normalmap.ProfileFaceSDF:
	default:
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal has unknown profile %q", label, cfg.Profile)
	}
	switch normalmap.CompositeMode(cfg.Mode) {
	case "", normalmap.CompositeModeUnified, normalmap.CompositeModePerLayer:
	default:
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal has unknown mode %q", label, cfg.Mode)
	}
	switch normalmap.FaceMode(cfg.FaceMode) {
	case "", normalmap.FaceModeFlat, normalmap.FaceModeSDFShadow, normalmap.FaceModeRimOnly, normalmap.FaceModeDome:
	default:
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal has unknown face_mode %q", label, cfg.FaceMode)
	}
	if !finiteInochi64(cfg.SilhouetteWeight) || cfg.SilhouetteWeight < 0 || cfg.SilhouetteWeight > 1 {
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal silhouette_weight must be in [0, 1]", label)
	}
	if !finiteInochi64(cfg.LocalReliefStrength) || cfg.LocalReliefStrength < 0 || cfg.LocalReliefStrength > 1 {
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal local_relief_strength must be in [0, 1]", label)
	}
	if !finiteInochi64(cfg.RadiusPx) || cfg.RadiusPx < 0 || cfg.RadiusPx > float64(MaxCanvasDimension) {
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal radius_px must be in [0, %d]", label, MaxCanvasDimension)
	}
	if !finiteInochi64(cfg.Strength) || cfg.Strength < 0 || cfg.Strength > 64 {
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal strength must be in [0, 64]", label)
	}
	if !finiteInochi64(cfg.StrokeAngleDeg) {
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal stroke_angle_deg must be finite", label)
	}
	if !finiteInochi64(cfg.Anisotropy) || cfg.Anisotropy < 0 || cfg.Anisotropy > 1 {
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal anisotropy must be in [0, 1]", label)
	}
	if !finiteInochi64(cfg.DepthBias) || cfg.DepthBias < -1 || cfg.DepthBias > 1 {
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal depth_bias must be in [-1, 1]", label)
	}
	if cfg.BlurPasses < 0 || cfg.BlurPasses > 32 {
		return fmt.Errorf("E_INOCHI_RIG: %s auto_normal blur_passes must be in [0, 32]", label)
	}
	return nil
}

func (cfg *InochiAutoNormal) toNormalMapOptions() normalmap.Options {
	if cfg == nil {
		return normalmap.Options{Profile: normalmap.ProfilePillow}
	}
	profile := normalmap.Profile(cfg.Profile)
	if profile == "" {
		profile = normalmap.ProfilePillow
	}
	return normalmap.Options{
		Profile:        profile,
		RadiusPx:       cfg.RadiusPx,
		Strength:       cfg.Strength,
		InvertY:        cfg.InvertY,
		StrokeAngleRad: cfg.StrokeAngleDeg * math.Pi / 180.0,
		Anisotropy:     cfg.Anisotropy,
		DepthBias:      cfg.DepthBias,
		BlurPasses:     cfg.BlurPasses,
	}
}

func (cfg *InochiAutoNormal) toCompositeOptions() normalmap.CompositeOptions {
	out := normalmap.DefaultCompositeOptions()
	if cfg == nil {
		return out
	}
	if cfg.Mode != "" {
		out.Mode = normalmap.CompositeMode(cfg.Mode)
	}
	if cfg.FaceMode != "" {
		out.FaceMode = normalmap.FaceMode(cfg.FaceMode)
	}
	if cfg.SilhouetteWeight > 0 {
		out.SilhouetteWeight = cfg.SilhouetteWeight
	}
	if cfg.LocalReliefStrength > 0 {
		out.LocalReliefStrength = cfg.LocalReliefStrength
	}
	out.BaseOptions = normalmap.Options{
		Profile:        normalmap.Profile(cfg.Profile),
		RadiusPx:       cfg.RadiusPx,
		Strength:       cfg.Strength,
		InvertY:        cfg.InvertY,
		StrokeAngleRad: cfg.StrokeAngleDeg * math.Pi / 180.0,
		Anisotropy:     cfg.Anisotropy,
		DepthBias:      cfg.DepthBias,
		BlurPasses:     cfg.BlurPasses,
	}
	return out
}

// InochiPartStyle configures static stock Inochi2D v0.8.7 appearance properties
// and optional emissive/bumpmap PNG textures for an enabled Part.
type InochiPartStyle struct {
	PartID           string            `json:"part_id"`
	BlendMode        string            `json:"blend_mode,omitempty"`
	Opacity          *float64          `json:"opacity,omitempty"`
	Tint             *[3]float64       `json:"tint,omitempty"`
	ScreenTint       *[3]float64       `json:"screen_tint,omitempty"`
	EmissionStrength *float64          `json:"emission_strength,omitempty"`
	AlphaThreshold   *float64          `json:"alpha_threshold,omitempty"`
	EmissivePNG      string            `json:"emissive_png,omitempty"`
	BumpPNG          string            `json:"bump_png,omitempty"`
	AutoNormal       *InochiAutoNormal `json:"auto_normal,omitempty"`
	ZSort            *float64          `json:"z_sort,omitempty"`
	CropPx           *[4]int           `json:"crop_px,omitempty"`
}

// ValidInochiBlendMode reports whether mode is a stock Inochi2D v0.8.7 BlendMode.
func ValidInochiBlendMode(mode string) bool {
	switch mode {
	case "Normal", "Multiply", "Screen", "Overlay", "Darken", "Lighten",
		"ColorDodge", "LinearDodge", "AddGlow", "ColorBurn", "HardLight",
		"SoftLight", "Difference", "Exclusion", "Subtract", "Inverse",
		"DestinationIn", "ClipToLower", "SliceFromLower":
		return true
	}
	return false
}

func validInochiMergeMode(mode string, allowPassthrough bool) bool {
	switch mode {
	case "", "Additive", "Weighted", "Multiplicative", "Forced":
		return true
	case "Passthrough":
		return allowPassthrough
	}
	return false
}

func validInochiInterpolateMode(mode string, allowBezier bool) bool {
	switch mode {
	case "", "Linear", "Cubic", "Nearest", "Stepped":
		return true
	case "Bezier":
		return allowBezier
	}
	return false
}

// normalizeInochiBindingInterpolateMode maps "Stepped" to "Nearest" when
// emitting parameter bindings into .inp JSON. Stock Inochi2D v0.8.7 accepts
// "Stepped" on animation lanes but only implements Nearest/Linear/Cubic on
// parameter bindings (binding.d switch hits assert(0) on "Stepped").
func normalizeInochiBindingInterpolateMode(mode string) string {
	if mode == "Stepped" {
		return "Nearest"
	}
	return mode
}

func validInochiRGB(rgb [3]float64) bool {
	for _, c := range rgb {
		if !finiteInochi64(c) || c < 0 || c > 1 {
			return false
		}
	}
	return true
}

func (rig InochiRig) checkPartStyles(targets map[string]inochiTarget) (map[string]InochiPartStyle, error) {
	if len(rig.PartStyles) == 0 {
		return nil, nil
	}
	styles := make(map[string]InochiPartStyle, len(rig.PartStyles))
	for _, style := range rig.PartStyles {
		target := targets[style.PartID]
		if target.ID == 0 || target.Group {
			return nil, fmt.Errorf("E_INOCHI_RIG: part_style requires an enabled part %q", style.PartID)
		}
		if _, dup := styles[style.PartID]; dup {
			return nil, fmt.Errorf("E_INOCHI_RIG: duplicate part_style for %q", style.PartID)
		}
		if style.BlendMode != "" && !ValidInochiBlendMode(style.BlendMode) {
			return nil, fmt.Errorf("E_INOCHI_RIG: part_style %q has unknown blend_mode %q", style.PartID, style.BlendMode)
		}
		if style.Opacity != nil && (!finiteInochi64(*style.Opacity) || *style.Opacity < 0 || *style.Opacity > 1) {
			return nil, fmt.Errorf("E_INOCHI_RIG: part_style %q opacity must be in [0, 1]", style.PartID)
		}
		if style.Tint != nil && !validInochiRGB(*style.Tint) {
			return nil, fmt.Errorf("E_INOCHI_RIG: part_style %q tint channels must be in [0, 1]", style.PartID)
		}
		if style.ScreenTint != nil && !validInochiRGB(*style.ScreenTint) {
			return nil, fmt.Errorf("E_INOCHI_RIG: part_style %q screen_tint channels must be in [0, 1]", style.PartID)
		}
		if style.EmissionStrength != nil && (!finiteInochi64(*style.EmissionStrength) || *style.EmissionStrength < 0 || *style.EmissionStrength > 100) {
			return nil, fmt.Errorf("E_INOCHI_RIG: part_style %q emission_strength must be in [0, 100]", style.PartID)
		}
		if style.AlphaThreshold != nil && (!finiteInochi64(*style.AlphaThreshold) || *style.AlphaThreshold < 0 || *style.AlphaThreshold > 1) {
			return nil, fmt.Errorf("E_INOCHI_RIG: part_style %q alpha_threshold must be in [0, 1]", style.PartID)
		}
		if strings.ContainsRune(style.EmissivePNG, 0) || strings.ContainsRune(style.BumpPNG, 0) {
			return nil, fmt.Errorf("E_INOCHI_RIG: part_style %q has invalid texture path", style.PartID)
		}
		if err := validateInochiAutoNormal(fmt.Sprintf("part_style %q", style.PartID), style.AutoNormal); err != nil {
			return nil, err
		}
		if style.ZSort != nil && (!finiteInochi64(*style.ZSort) || *style.ZSort < -10000 || *style.ZSort > 10000) {
			return nil, fmt.Errorf("E_INOCHI_RIG: part_style %q z_sort must be in [-10000, 10000]", style.PartID)
		}
		if style.CropPx != nil {
			c := *style.CropPx
			if c[0] < 0 || c[1] < 0 || c[2] <= c[0] || c[3] <= c[1] || c[2] > MaxCanvasDimension || c[3] > MaxCanvasDimension {
				return nil, fmt.Errorf("E_INOCHI_RIG: part_style %q crop_px %v is invalid", style.PartID, c)
			}
		}
		styles[style.PartID] = style
	}
	return styles, nil
}

// InochiMaskSource addresses the independent alpha of another part.
// Mask entries add coverage, subsequent DodgeMask entries remove coverage.
type InochiMaskSource struct {
	Part string `json:"part_id"`
	Mode string `json:"mode"`
}

func (rig InochiRig) checkMasks(layout motionLayout) error {
	parts := map[string]MotionPart{}
	for _, d := range layout.drawings {
		parts[d.part.ID] = d.part
	}
	deps := make(map[string][]string, len(rig.Masks)+len(parts))
	for id, part := range parts {
		if part.Clip != nil {
			deps[id] = append(deps[id], part.Clip.TargetPartID)
		}
	}
	for id, list := range rig.Masks {
		dst, ok := parts[id]
		if !ok || len(list) == 0 || len(list) > 32 {
			return fmt.Errorf("E_INOCHI_RIG: expected enabled mask destination %q and 1-32 sources", id)
		}
		seen := map[string]bool{id: true}
		if dst.Clip != nil {
			seen[dst.Clip.TargetPartID] = true
		}
		dodge := false
		for _, src := range list {
			if _, ok := parts[src.Part]; !ok || seen[src.Part] {
				return fmt.Errorf("E_INOCHI_RIG: mask %s requires unique enabled part %q", id, src.Part)
			}
			seen[src.Part] = true
			switch src.Mode {
			case "Mask":
				if dodge {
					return fmt.Errorf("E_INOCHI_RIG: %s Mask must precede DodgeMask", id)
				}
			case "DodgeMask":
				dodge = true
			default:
				return fmt.Errorf("E_INOCHI_RIG: %s unknown mask mode %q", id, src.Mode)
			}
			deps[id] = append(deps[id], src.Part)
		}
	}
	// Reject cycles in the combined Clip + Masks dependency graph while permitting
	// acyclic chained masks (e.g. iris -> sclera -> face).
	state := make(map[string]uint8, len(deps))
	var visit func(id string) error
	visit = func(id string) error {
		switch state[id] {
		case 1:
			return fmt.Errorf("E_INOCHI_RIG: cyclic mask dependency involving %q", id)
		case 2:
			return nil
		}
		state[id] = 1
		for _, dep := range deps[id] {
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	for id := range deps {
		if err := visit(id); err != nil {
			return err
		}
	}
	return nil
}

type InochiGrid struct {
	Topology *InochiTopology `json:"topology,omitempty"`
	Columns  int             `json:"columns"`
	Rows     int             `json:"rows"`
}

type InochiParameter struct {
	// Values and offsets are flattened in X-major order (Y varies fastest).
	KeysY           []float32           `json:"keys_y,omitempty"`
	DefaultY        *float32            `json:"default_y,omitempty"`
	PetRole         string              `json:"pet_role,omitempty"`
	ID              string              `json:"id,omitempty"`
	Name            string              `json:"name"`
	MergeMode       string              `json:"merge_mode,omitempty"`
	InterpolateMode string              `json:"interpolate_mode,omitempty"`
	Translations    []InochiTranslation `json:"translations,omitempty"`
	Keys            []float32           `json:"keys,omitempty"`
	Default         *float32            `json:"default,omitempty"`
	Channels        []InochiChannel     `json:"channels,omitempty"`
	Deformations    []InochiDeformation `json:"deformations,omitempty"`
	Tracking        *InochiTracking     `json:"tracking,omitempty"`
	AllowEmpty      bool                `json:"allow_empty,omitempty"`
}

// InochiDeformation stores one xy offset per grid vertex, for every parameter key.
type InochiDeformation struct {
	PartID          string        `json:"part_id"`
	Offsets         [][][]float32 `json:"offsets_xy_px"`
	InterpolateMode string        `json:"interpolate_mode,omitempty"`
}

type InochiChannel struct {
	PartID          string    `json:"part_id"`
	Property        string    `json:"property"`
	Values          []float32 `json:"values"`
	InterpolateMode string    `json:"interpolate_mode,omitempty"`
}

type InochiTracking struct {
	Source      string    `json:"source"`
	Kind        string    `json:"kind,omitempty"`
	InputRange  []float32 `json:"input_range,omitempty"`
	Inverse     bool      `json:"inverse,omitempty"`
	Invert      bool      `json:"invert,omitempty"`
	DampenLevel int       `json:"dampen_level,omitempty"`
	Axis        int       `json:"axis,omitempty"`
	InMin       *float32  `json:"in_min,omitempty"`
	InMax       *float32  `json:"in_max,omitempty"`
	OutMin      *float32  `json:"out_min,omitempty"`
	OutMax      *float32  `json:"out_max,omitempty"`
}

type InochiTranslation struct {
	PartID   string    `json:"part_id"`
	Negative []float32 `json:"at_negative_xy_px"`
	Positive []float32 `json:"at_positive_xy_px"`
}

const MaxInochiRigBytes = 64 << 20

func ReadInochiRig(r io.Reader) (InochiRig, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxInochiRigBytes+1))
	if err != nil {
		return InochiRig{}, err
	}
	if len(data) > MaxInochiRigBytes {
		return InochiRig{}, errors.New("E_RESOURCE_LIMIT: Inochi rig exceeds 64 MiB")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var rig InochiRig
	if err := decoder.Decode(&rig); err != nil {
		return InochiRig{}, fmt.Errorf("E_INOCHI_RIG: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return InochiRig{}, errors.New("E_INOCHI_RIG: expected one JSON object")
	}
	if len(rig.Parameters) == 0 && (rig.Skeleton == nil || len(rig.Skeleton.Bones) == 0) {
		return InochiRig{}, errors.New("E_INOCHI_RIG: expected at least one parameter")
	}
	return rig, nil
}

type inochiParameter struct {
	ID        uint32          `json:"uuid"`
	Name      string          `json:"name"`
	Vector    bool            `json:"is_vec2"`
	Min       [2]float32      `json:"min"`
	Max       [2]float32      `json:"max"`
	Defaults  [2]float32      `json:"defaults"`
	Axes      [2][]float32    `json:"axis_points"`
	MergeMode string          `json:"merge_mode,omitempty"`
	Bindings  []inochiBinding `json:"bindings"`
}

type inochiBinding struct {
	NodeID          uint32           `json:"node"`
	Name            string           `json:"param_name"`
	Values          [][]float32      `json:"values"`
	IsSet           [][]bool         `json:"isSet"`
	InterpolateMode string           `json:"interpolate_mode,omitempty"`
	DeformValues    [][][][2]float32 `json:"-"`
}

func (binding inochiBinding) MarshalJSON() ([]byte, error) {
	type wire inochiBinding
	if binding.DeformValues == nil {
		return json.Marshal(wire(binding))
	}
	return json.Marshal(struct {
		wire
		Offsets [][][][2]float32 `json:"values"`
	}{wire(binding), binding.DeformValues})
}

type inochiSessionBinding struct {
	Name        string     `json:"name"`
	Source      string     `json:"sourceName"`
	SourceType  string     `json:"sourceType"`
	Type        string     `json:"bindingType"`
	ParameterID uint32     `json:"param"`
	Axis        int        `json:"axis,omitempty"`
	InputRange  []float32  `json:"inRange"`
	OutputRange [2]float32 `json:"outRange"`
	Inverse     bool       `json:"inverse"`
	DampenLevel int        `json:"dampenLevel,omitempty"`
}

func resolveInochiTarget(id string, targets map[string]inochiTarget, groupNames map[string]string) inochiTarget {
	if t, ok := targets[id]; ok && t.ID != 0 {
		return t
	}
	if resolved := groupNames[id]; resolved != "" {
		return targets[resolved]
	}
	return inochiTarget{}
}

func (rig InochiRig) compile(targets map[string]inochiTarget, groupNames map[string]string) ([]inochiParameter, []inochiSessionBinding, map[string]inochiAnimation, error) {
	result := make([]inochiParameter, 0, len(rig.Parameters))
	var tracking []inochiSessionBinding
	names := make(map[string]bool, len(rig.Parameters))
	ids := map[uint32]bool{}
	for index, source := range rig.Parameters {
		name := strings.TrimSpace(source.Name)
		if name == "" || name != source.Name || strings.ContainsRune(name, 0) || names[name] {
			return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: parameter %q needs a unique nonempty name", source.Name)
		}
		names[name] = true
		id := 1<<31 + uint32(index)
		if source.ID != "" {
			if strings.TrimSpace(source.ID) != source.ID || strings.ContainsRune(source.ID, 0) {
				return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: invalid parameter id %q", source.ID)
			}
			id = 1<<31 | psdFileID("inochi-parameter", source.ID)
		}
		if ids[id] || id >= inochiUnsetID-2 {
			return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: duplicate or reserved parameter ID for %q", name)
		}
		ids[id] = true
		parameter, err := source.compile(id, targets, groupNames)
		if err != nil {
			return nil, nil, nil, err
		}
		result = append(result, parameter)
		if input := source.Tracking; input != nil {
			kind := inochiSessionSource(input.Kind)
			if input.Axis < 0 || input.Axis > 1 || (input.Axis == 1 && !parameter.Vector) {
				return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: %q tracking axis %d is invalid", name, input.Axis)
			}
			if input.DampenLevel < 0 || input.DampenLevel > 10 {
				return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: %q tracking dampen_level %d must be in [0, 10]", name, input.DampenLevel)
			}
			var inRange []float32
			switch {
			case len(input.InputRange) == 2:
				inRange = []float32{input.InputRange[0], input.InputRange[1]}
				if input.InMin != nil {
					inRange[0] = *input.InMin
				}
				if input.InMax != nil {
					inRange[1] = *input.InMax
				}
			case len(input.InputRange) == 0 && input.InMin != nil && input.InMax != nil:
				inRange = []float32{*input.InMin, *input.InMax}
			}
			if strings.TrimSpace(input.Source) != input.Source || input.Source == "" || strings.ContainsRune(input.Source, 0) ||
				len(inRange) != 2 || !finiteInochi(inRange[0]) || !finiteInochi(inRange[1]) ||
				inRange[0] >= inRange[1] || !finiteInochi(inRange[1]-inRange[0]) {
				return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: %q needs a tracker source and an increasing input range", name)
			}
			if kind == "" {
				return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: %q has an unknown tracker kind %q", name, input.Kind)
			}
			outRange := [2]float32{parameter.Min[input.Axis], parameter.Max[input.Axis]}
			if input.OutMin != nil || input.OutMax != nil {
				if input.OutMin == nil || input.OutMax == nil || !finiteInochi(*input.OutMin) || !finiteInochi(*input.OutMax) || *input.OutMin >= *input.OutMax {
					return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: %q tracking out_min/out_max must be finite and increasing", name)
				}
				outRange = [2]float32{*input.OutMin, *input.OutMax}
			}
			tracking = append(tracking, inochiSessionBinding{
				Name:        name,
				Source:      input.Source,
				SourceType:  kind,
				Type:        "RatioBinding",
				ParameterID: parameter.ID,
				Axis:        input.Axis,
				InputRange:  inRange,
				OutputRange: outRange,
				Inverse:     input.Inverse || input.Invert,
				DampenLevel: input.DampenLevel,
			})
		}
	}
	params := map[string]petmotion.Range{}
	for i, source := range rig.Parameters {
		if source.PetRole == "ClothVertex" || source.ID == "" {
			continue
		}
		p := result[i]
		r := petmotion.Range{Name: source.Name, Dual: len(source.KeysY) > 0}
		for k := range 2 {
			r.Min[k] = float64(p.Min[k])
			r.Max[k] = float64(p.Max[k])
			r.Default[k] = float64(p.Defaults[k])
		}
		params[source.ID] = r
		// Skeleton-baked joint parameters carry a generated ID, and the
		// actions drive them by the name the bake prints.
		if source.Name != "" && source.Name != source.ID {
			params[source.Name] = r
		}
	}
	for _, a := range rig.Actions {
		for _, id := range a.HitParts {
			if t, ok := targets[id]; !ok || t.Group {
				return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: action %q needs an enabled hit part %q", a.ID, id)
			}
		}
	}
	// Joint parameters are lowered from rig.Skeleton at write time, so an
	// action may already drive one by name while the plan still has no such
	// parameter. Accept the baked names here with the range the skeleton
	// bake uses; the write path validates the action against the compiled
	// rig, where a misspelled name still fails.
	if rig.Skeleton != nil {
		for _, a := range rig.Actions {
			for _, t := range a.Tracks {
				if _, ok := params[t.Parameter]; ok || !strings.HasPrefix(t.Parameter, "Skel::") {
					continue
				}
				r := petmotion.Range{Name: t.Parameter, Dual: strings.Contains(t.Parameter, "Joint2D")}
				for k := range 2 {
					r.Min[k], r.Max[k], r.Default[k] = -60, 60, 0
				}
				params[t.Parameter] = r
			}
		}
	}
	player, err := petmotion.New(rig.Actions, params)
	if err == nil {
		err = player.Bind(rig.Correctives)
	}
	if err != nil {
		return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: %w", err)
	}
	if err := rig.checkAttachments(targets); err != nil {
		return nil, nil, nil, err
	}
	animations, err := compileInochiAnimations(rig.Animations, rig.Parameters, result)
	if err != nil {
		return nil, nil, nil, err
	}
	return result, tracking, animations, nil
}

func (source InochiParameter) compile(id uint32, targets map[string]inochiTarget, groupNames map[string]string) (inochiParameter, error) {
	if !validInochiMergeMode(source.MergeMode, false) {
		return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q has unknown merge_mode %q", source.Name, source.MergeMode)
	}
	if !validInochiInterpolateMode(source.InterpolateMode, false) {
		return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q has unknown interpolate_mode %q", source.Name, source.InterpolateMode)
	}
	keys := source.Keys
	if len(keys) == 0 {
		keys = []float32{-1, 0, 1}
	}
	if len(keys) < 2 {
		return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q needs at least two keys", source.Name)
	}
	parameter := inochiParameter{
		ID:        id,
		Name:      source.Name,
		Max:       [2]float32{1, 1},
		Axes:      [2][]float32{nil, {0}},
		MergeMode: source.MergeMode,
	}
	if len(source.KeysY) == 0 && source.DefaultY != nil {
		return parameter, fmt.Errorf("E_INOCHI_RIG: %q default_y requires keys_y", source.Name)
	}
	parameter.Vector = len(source.KeysY) > 0
	if parameter.Vector && (len(source.KeysY) < 2 || len(source.Translations) > 0) {
		return parameter, fmt.Errorf("E_INOCHI_RIG: %q needs at least two Y keys and explicit channels", source.Name)
	}
	if len(source.Translations) > 0 && (len(source.Keys) > 0 || source.Default != nil && *source.Default != 0) {
		return parameter, fmt.Errorf("E_INOCHI_RIG: %q endpoint translations require default keys and neutral value", source.Name)
	}
	for k, points := range [][]float32{keys, source.KeysY} {
		if len(points) == 0 {
			continue
		}
		lo, hi := points[0], points[len(points)-1]
		neutral := float32(0)
		if value := []*float32{source.Default, source.DefaultY}[k]; value != nil {
			neutral = *value
		}
		if !(lo < hi && neutral >= lo && neutral <= hi && finiteInochi(hi-lo)) {
			return parameter, fmt.Errorf("E_INOCHI_RIG: %q invalid axis %d range/default", source.Name, k)
		}
		axis := make([]float32, len(points))
		for i, key := range points {
			axis[i] = (key - lo) / (hi - lo)
			if !finiteInochi(axis[i]) || i > 0 && axis[i] <= axis[i-1] {
				return parameter, fmt.Errorf("E_INOCHI_RIG: %q axis %d keys must increase after normalization", source.Name, k)
			}
		}
		parameter.Min[k], parameter.Max[k], parameter.Defaults[k], parameter.Axes[k] = lo, hi, neutral, axis
	}
	ny := len(parameter.Axes[1])
	count := len(keys) * ny
	if count > 65536 {
		return parameter, fmt.Errorf("E_RESOURCE_LIMIT: too many keys for %q", source.Name)
	}
	channels := append([]InochiChannel(nil), source.Channels...)
	translations := make(map[uint32]bool)
	for _, translation := range source.Translations {
		target := resolveInochiTarget(translation.PartID, targets, groupNames)
		if target.ID == 0 || translations[target.ID] ||
			len(translation.Negative) != 2 || len(translation.Positive) != 2 {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q needs two endpoint offsets for unique enabled part %q", source.Name, translation.PartID)
		}
		translations[target.ID] = true
		for index, property := range []string{"translate_x", "translate_y"} {
			n, p := translation.Negative[index], translation.Positive[index]
			if n != 0 || p != 0 {
				channels = append(channels, InochiChannel{PartID: translation.PartID, Property: property, Values: []float32{n, 0, p}})
			}
		}
	}
	type channelKey struct {
		node uint32
		prop string
	}
	seen := make(map[channelKey]bool, len(channels))
	for _, channel := range channels {
		target := resolveInochiTarget(channel.PartID, targets, groupNames)
		property, low, high := inochiChannelProperty(channel.Property)
		key := channelKey{node: target.ID, prop: property}
		if target.ID == 0 || property == "" || !inochiChannelAllowedForTarget(property, target) || seen[key] || len(channel.Values) != count {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q has an invalid or repeated %q channel for %q (target %d, property %q, repeated %v, values %d, keys %d)", source.Name, channel.Property, channel.PartID, target.ID, property, seen[key], len(channel.Values), count)
		}
		interp := channel.InterpolateMode
		if interp == "" {
			interp = source.InterpolateMode
		}
		if !validInochiInterpolateMode(interp, false) {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q channel %q has unknown interpolate_mode %q", source.Name, channel.Property, interp)
		}
		seen[key] = true
		binding := inochiBinding{NodeID: target.ID, Name: property, InterpolateMode: normalizeInochiBindingInterpolateMode(interp)}
		for i, value := range channel.Values {
			if !(value >= low && value <= high) {
				return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q channel %q value is outside [%g, %g]", source.Name, channel.Property, low, high)
			}
			if i%ny == 0 {
				binding.Values = append(binding.Values, append([]float32(nil), channel.Values[i:i+ny]...))
			}
			if i%ny == 0 {
				binding.IsSet = append(binding.IsSet, make([]bool, ny))
			}
			binding.IsSet[i/ny][i%ny] = true
		}
		parameter.Bindings = append(parameter.Bindings, binding)
	}
	deformed := make(map[uint32]bool, len(source.Deformations))
	for _, deform := range source.Deformations {
		target := resolveInochiTarget(deform.PartID, targets, groupNames)
		if target.MeshVertices == 0 || deformed[target.ID] || len(deform.Offsets) != count {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q needs one deformation per key for a unique gridded part %q", source.Name, deform.PartID)
		}
		interp := deform.InterpolateMode
		if interp == "" {
			interp = source.InterpolateMode
		}
		if !validInochiInterpolateMode(interp, false) {
			return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q deformation for %q has unknown interpolate_mode %q", source.Name, deform.PartID, interp)
		}
		deformed[target.ID] = true
		binding := inochiBinding{NodeID: target.ID, Name: "deform", InterpolateMode: normalizeInochiBindingInterpolateMode(interp)}
		for i, frame := range deform.Offsets {
			if len(frame) != target.MeshVertices {
				return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: deformation for %q needs %d vertex offsets per key", deform.PartID, target.MeshVertices)
			}
			offsets := make([][2]float32, 0, len(frame))
			for _, offset := range frame {
				if len(offset) != 2 || !(offset[0] >= -MaxCanvasDimension && offset[0] <= MaxCanvasDimension) ||
					!(offset[1] >= -MaxCanvasDimension && offset[1] <= MaxCanvasDimension) {
					return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: deformation for %q has an invalid vertex offset", deform.PartID)
				}
				offsets = append(offsets, [2]float32{offset[0], offset[1]})
			}
			if i%ny == 0 {
				binding.DeformValues = append(binding.DeformValues, make([][][2]float32, ny))
			}
			binding.DeformValues[i/ny][i%ny] = offsets
			if i%ny == 0 {
				binding.IsSet = append(binding.IsSet, make([]bool, ny))
			}
			binding.IsSet[i/ny][i%ny] = true
		}
		parameter.Bindings = append(parameter.Bindings, binding)
	}
	if len(parameter.Bindings) == 0 && !source.AllowEmpty {
		return inochiParameter{}, fmt.Errorf("E_INOCHI_RIG: %q has no active channels", source.Name)
	}
	return parameter, nil
}

func inochiChannelAllowedForTarget(property string, target inochiTarget) bool {
	switch property {
	case "opacity":
		return !target.Group || target.Kind == "Composite" || target.Kind == "Node"
	case "tint.r", "tint.g", "tint.b", "screenTint.r", "screenTint.g", "screenTint.b":
		return !target.Group || target.Kind == "Composite"
	case "alphaThreshold", "emissionStrength":
		return !target.Group
	default:
		return true
	}
}

func inochiSessionSource(kind string) string {
	switch kind {
	case "", "blendshape", "Blendshape":
		return "Blendshape"
	case "bone_roll", "BoneRotRoll":
		return "BoneRotRoll"
	case "bone_pitch", "BoneRotPitch":
		return "BoneRotPitch"
	case "bone_yaw", "BoneRotYaw":
		return "BoneRotYaw"
	case "bone_pos_x", "BonePosX":
		return "BonePosX"
	case "bone_pos_y", "BonePosY":
		return "BonePosY"
	case "bone_pos_z", "BonePosZ":
		return "BonePosZ"
	}
	return ""
}

func inochiChannelProperty(name string) (property string, min, max float32) {
	switch name {
	case "translate_x":
		return "transform.t.x", -MaxCanvasDimension, MaxCanvasDimension
	case "translate_y":
		return "transform.t.y", -MaxCanvasDimension, MaxCanvasDimension
	case "translate_z":
		return "transform.t.z", -MaxCanvasDimension, MaxCanvasDimension
	case "scale_x":
		return "transform.s.x", 0.001, 8
	case "scale_y":
		return "transform.s.y", 0.001, 8
	case "rotate_x":
		return "transform.r.x", -math.Pi, math.Pi
	case "rotate_y":
		return "transform.r.y", -math.Pi, math.Pi
	case "rotate_z":
		return "transform.r.z", -math.Pi, math.Pi
	case "z_sort":
		return "zSort", -10000, 10000
	case "opacity":
		return "opacity", 0, 1
	case "tint_r":
		return "tint.r", 0, 1
	case "tint_g":
		return "tint.g", 0, 1
	case "tint_b":
		return "tint.b", 0, 1
	case "screen_tint_r":
		return "screenTint.r", 0, 1
	case "screen_tint_g":
		return "screenTint.g", 0, 1
	case "screen_tint_b":
		return "screenTint.b", 0, 1
	case "emission_strength":
		return "emissionStrength", 0, 100
	case "alpha_threshold":
		return "alphaThreshold", 0, 1
	}
	return "", 0, 0
}

func finiteInochi(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func finiteInochi64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// ARKit52TrackingPresets returns Inochi Session tracking presets for all 52
// standard Apple ARKit facial blendshapes.
func ARKit52TrackingPresets() map[string]InochiTracking {
	type spec struct {
		name   string
		dampen int
	}
	specs := []spec{
		// Eyes (14)
		{"eyeBlinkLeft", 1},
		{"eyeBlinkRight", 1},
		{"eyeLookDownLeft", 2},
		{"eyeLookDownRight", 2},
		{"eyeLookInLeft", 2},
		{"eyeLookInRight", 2},
		{"eyeLookOutLeft", 2},
		{"eyeLookOutRight", 2},
		{"eyeLookUpLeft", 2},
		{"eyeLookUpRight", 2},
		{"eyeSquintLeft", 2},
		{"eyeSquintRight", 2},
		{"eyeWideLeft", 2},
		{"eyeWideRight", 2},
		// Jaw (4)
		{"jawForward", 2},
		{"jawLeft", 2},
		{"jawRight", 2},
		{"jawOpen", 1},
		// Mouth (23)
		{"mouthClose", 2},
		{"mouthFunnel", 2},
		{"mouthPucker", 2},
		{"mouthLeft", 2},
		{"mouthRight", 2},
		{"mouthSmileLeft", 2},
		{"mouthSmileRight", 2},
		{"mouthFrownLeft", 2},
		{"mouthFrownRight", 2},
		{"mouthDimpleLeft", 2},
		{"mouthDimpleRight", 2},
		{"mouthStretchLeft", 2},
		{"mouthStretchRight", 2},
		{"mouthRollLower", 2},
		{"mouthRollUpper", 2},
		{"mouthShrugLower", 2},
		{"mouthShrugUpper", 2},
		{"mouthPressLeft", 2},
		{"mouthPressRight", 2},
		{"mouthLowerDownLeft", 2},
		{"mouthLowerDownRight", 2},
		{"mouthUpperUpLeft", 2},
		{"mouthUpperUpRight", 2},
		// Brow (5)
		{"browDownLeft", 2},
		{"browDownRight", 2},
		{"browInnerUp", 2},
		{"browOuterUpLeft", 2},
		{"browOuterUpRight", 2},
		// Cheek (3)
		{"cheekPuff", 2},
		{"cheekSquintLeft", 2},
		{"cheekSquintRight", 2},
		// Nose (2)
		{"noseSneerLeft", 2},
		{"noseSneerRight", 2},
		// Tongue (1)
		{"tongueOut", 1},
	}
	presets := make(map[string]InochiTracking, len(specs))
	for _, s := range specs {
		inMin, inMax := float32(0), float32(1)
		outMin, outMax := float32(0), float32(1)
		presets[s.name] = InochiTracking{
			Source:      s.name,
			Kind:        "blendshape",
			InputRange:  []float32{0, 1},
			DampenLevel: s.dampen,
			InMin:       &inMin,
			InMax:       &inMax,
			OutMin:      &outMin,
			OutMax:      &outMax,
		}
	}
	return presets
}
