// Package castshadow implements a pure-Go dynamic cast-shadow and
// self-shadowing compiler compatible with stock Inochi2D v0.8.7
// (BlendMode: Multiply + native Mask, warm anime shadow tints, zero custom
// shaders).
package castshadow

import (
	"errors"
	"fmt"
	"image/color"
	"math"
	"slices"
	"strings"
)

const (
	// DefaultBlendMode is the stock Inochi2D v0.8.7 blend mode used for cast shadows.
	DefaultBlendMode = "Multiply"
	// DefaultMaskMode is the stock Inochi2D v0.8.7 mask mode clipping a shadow to its receiver.
	DefaultMaskMode = "Mask"
	// DefaultZSortOffset places a cast-shadow Part directly in front of its
	// receiver in Inochi2D zSort coordinates (more negative draws closer to camera)
	// while remaining strictly behind the next integer layer.
	DefaultZSortOffset = -0.05

	// DefaultOpacity is the default warm cast-shadow opacity.
	DefaultOpacity = 0.42
	// DefaultBlurRadiusPx is the default Gaussian shadow blur radius in pixels.
	DefaultBlurRadiusPx = 4
	// DefaultLightShiftPx is the default dynamic shadow translation amplitude
	// driven by Light::X / Light::Y parameters.
	DefaultLightShiftPx = 12.0
)

// DefaultShadowColor is a warm anime peach-rose shadow tint (#C88A94).
// Anime cast shadows use warm rose/peach hues rather than cold grey or black
// so skin and fabric keep vibrant cel-shaded clarity under Multiply blending.
var DefaultShadowColor = color.NRGBA{R: 0xC8, G: 0x8A, B: 0x94, A: 0xFF}

var (
	colorBangsToFace = DefaultShadowColor                                   // #C88A94 warm peach-rose
	colorSideHair    = color.NRGBA{R: 0xCC, G: 0x8F, B: 0x98, A: 0xFF}      // #CC8F98 soft rosy peach
	colorHeadToNeck  = color.NRGBA{R: 0xBF, G: 0x7B, B: 0x88, A: 0xFF}      // #BF7B88 warm jaw shadow
	colorNeckToTorso = color.NRGBA{R: 0xB8, G: 0x78, B: 0x86, A: 0xFF}      // #B87886 warm collar shadow
)

// CastRule defines a single caster-to-receiver cast-shadow relationship.
type CastRule struct {
	Name           string      `json:"name"`
	CasterID       string      `json:"caster_id"`
	ReceiverID     string      `json:"receiver_id"`
	ShadowColor    color.NRGBA `json:"shadow_color"`
	Opacity        float64     `json:"opacity"`
	OffsetX        float64     `json:"offset_x"`
	OffsetY        float64     `json:"offset_y"`
	BlurRadiusPx   int         `json:"blur_radius_px"`
	LightShiftPx   float64     `json:"light_shift_px"`
	InheritDeforms bool        `json:"inherit_deforms"`
}

// DefaultCastRule returns a CastRule pre-populated with warm anime defaults.
func DefaultCastRule(casterID, receiverID string) CastRule {
	name := ""
	if casterID != "" && receiverID != "" {
		name = fmt.Sprintf("cast_%s_to_%s", casterID, receiverID)
	}
	return CastRule{
		Name:           name,
		CasterID:       casterID,
		ReceiverID:     receiverID,
		ShadowColor:    DefaultShadowColor,
		Opacity:        DefaultOpacity,
		OffsetX:        3,
		OffsetY:        8,
		BlurRadiusPx:   DefaultBlurRadiusPx,
		LightShiftPx:   DefaultLightShiftPx,
		InheritDeforms: true,
	}
}

// Normalized returns a copy of r with unset or invalid numeric/color fields
// replaced by safe warm anime defaults.
func (r CastRule) Normalized() CastRule {
	out := r
	if out.Name == "" && out.CasterID != "" && out.ReceiverID != "" {
		out.Name = fmt.Sprintf("cast_%s_to_%s", out.CasterID, out.ReceiverID)
	}
	if out.ShadowColor == (color.NRGBA{}) {
		out.ShadowColor = DefaultShadowColor
	} else if out.ShadowColor.A == 0 {
		out.ShadowColor.A = 0xFF
	}
	if math.IsNaN(out.Opacity) || math.IsInf(out.Opacity, 0) || out.Opacity <= 0 {
		out.Opacity = DefaultOpacity
	} else if out.Opacity > 1 {
		out.Opacity = 1
	}
	if math.IsNaN(out.OffsetX) || math.IsInf(out.OffsetX, 0) {
		out.OffsetX = 0
	}
	if math.IsNaN(out.OffsetY) || math.IsInf(out.OffsetY, 0) {
		out.OffsetY = 0
	}
	if out.BlurRadiusPx <= 0 {
		out.BlurRadiusPx = DefaultBlurRadiusPx
	}
	if math.IsNaN(out.LightShiftPx) || math.IsInf(out.LightShiftPx, 0) || out.LightShiftPx <= 0 {
		out.LightShiftPx = DefaultLightShiftPx
	}
	return out
}

// Validate checks that r has valid non-empty distinct caster and receiver IDs
// and finite parameters.
func (r CastRule) Validate() error {
	if strings.TrimSpace(r.CasterID) == "" {
		return errors.New("castshadow: caster_id is required")
	}
	if strings.TrimSpace(r.ReceiverID) == "" {
		return errors.New("castshadow: receiver_id is required")
	}
	if r.CasterID == r.ReceiverID {
		return fmt.Errorf("castshadow: caster_id and receiver_id must differ (%q)", r.CasterID)
	}
	if math.IsNaN(r.Opacity) || math.IsInf(r.Opacity, 0) || r.Opacity < 0 || r.Opacity > 1 {
		return fmt.Errorf("castshadow: opacity %v out of [0, 1]", r.Opacity)
	}
	if math.IsNaN(r.OffsetX) || math.IsInf(r.OffsetX, 0) || math.IsNaN(r.OffsetY) || math.IsInf(r.OffsetY, 0) {
		return errors.New("castshadow: offset must be finite")
	}
	if r.BlurRadiusPx < 0 {
		return fmt.Errorf("castshadow: blur_radius_px %d must be >= 0", r.BlurRadiusPx)
	}
	if math.IsNaN(r.LightShiftPx) || math.IsInf(r.LightShiftPx, 0) || r.LightShiftPx < 0 {
		return fmt.Errorf("castshadow: light_shift_px %v must be finite and >= 0", r.LightShiftPx)
	}
	return nil
}

// ShadowOffset computes the total shadow translation (dx, dy) in canvas pixels
// for a given normalized light direction lightShift = (Light::X, Light::Y).
// Light::X > 0 places the light to the right (pushing the shadow left, -X);
// Light::Y > 0 places the light above (pushing the shadow downward, +Y in
// canvas coordinates).
func ShadowOffset(rule CastRule, lightShift [2]float64) (dx, dy float64) {
	n := rule.Normalized()
	lx, ly := lightShift[0], lightShift[1]
	if math.IsNaN(lx) || math.IsInf(lx, 0) {
		lx = 0
	}
	if math.IsNaN(ly) || math.IsInf(ly, 0) {
		ly = 0
	}
	dx = n.OffsetX - lx*n.LightShiftPx
	dy = n.OffsetY + ly*n.LightShiftPx
	return dx, dy
}

type roleTemplate struct {
	shadowColor  color.NRGBA
	opacity      float64
	offsetX      float64
	offsetY      float64
	blurRadiusPx int
	lightShiftPx float64
}

// DefaultAnimeCastRules deterministically discovers standard anime cast-shadow
// pairs from a map of partID -> semantic role:
//   - hair_front  -> face (or head fallback)
//   - hair_side_L -> face (or head fallback)
//   - hair_side_R -> face (or head fallback)
//   - face / head -> neck
//   - neck / head -> torso
//
// Each discovered rule uses role-tuned warm anime shadow tints, base offsets,
// blur radii, and dynamic Light::X/Light::Y shift amplitudes.
func DefaultAnimeCastRules(partRoles map[string]string) []CastRule {
	if len(partRoles) == 0 {
		return nil
	}

	byRole := make(map[string][]string)
	for partID, rawRole := range partRoles {
		if strings.TrimSpace(partID) == "" {
			continue
		}
		role := canonicalRole(rawRole)
		if role == "" {
			continue
		}
		byRole[role] = append(byRole[role], partID)
	}
	for role := range byRole {
		slices.Sort(byRole[role])
	}

	faceReceivers := byRole["face"]
	if len(faceReceivers) == 0 {
		faceReceivers = byRole["head"]
	}

	headCasters := byRole["face"]
	if len(headCasters) == 0 {
		headCasters = byRole["head"]
	}

	neckOrHeadCasters := byRole["neck"]
	if len(neckOrHeadCasters) == 0 {
		neckOrHeadCasters = byRole["head"]
	}

	type pairKey struct {
		caster   string
		receiver string
	}
	seen := make(map[pairKey]bool)
	var rules []CastRule

	appendPairs := func(casters, receivers []string, tpl roleTemplate) {
		for _, c := range casters {
			for _, r := range receivers {
				if c == r {
					continue
				}
				k := pairKey{caster: c, receiver: r}
				if seen[k] {
					continue
				}
				seen[k] = true
				rules = append(rules, CastRule{
					Name:           fmt.Sprintf("cast_%s_to_%s", c, r),
					CasterID:       c,
					ReceiverID:     r,
					ShadowColor:    tpl.shadowColor,
					Opacity:        tpl.opacity,
					OffsetX:        tpl.offsetX,
					OffsetY:        tpl.offsetY,
					BlurRadiusPx:   tpl.blurRadiusPx,
					LightShiftPx:   tpl.lightShiftPx,
					InheritDeforms: true,
				})
			}
		}
	}

	// 1. Front bangs -> face
	appendPairs(byRole["hair_front"], faceReceivers, roleTemplate{
		shadowColor:  colorBangsToFace,
		opacity:      DefaultOpacity,
		offsetX:      3,
		offsetY:      8,
		blurRadiusPx: 4,
		lightShiftPx: 12,
	})

	// 2. Left side-hair -> face
	appendPairs(byRole["hair_side_l"], faceReceivers, roleTemplate{
		shadowColor:  colorSideHair,
		opacity:      0.36,
		offsetX:      5,
		offsetY:      6,
		blurRadiusPx: 5,
		lightShiftPx: 12,
	})

	// 3. Right side-hair -> face
	appendPairs(byRole["hair_side_r"], faceReceivers, roleTemplate{
		shadowColor:  colorSideHair,
		opacity:      0.36,
		offsetX:      -5,
		offsetY:      6,
		blurRadiusPx: 5,
		lightShiftPx: 12,
	})

	// 4. Face/head -> neck (chin shadow)
	appendPairs(headCasters, byRole["neck"], roleTemplate{
		shadowColor:  colorHeadToNeck,
		opacity:      0.48,
		offsetX:      0,
		offsetY:      10,
		blurRadiusPx: 5,
		lightShiftPx: 10,
	})

	// 5. Neck/head -> torso (collar / clavicle shadow)
	appendPairs(neckOrHeadCasters, byRole["torso"], roleTemplate{
		shadowColor:  colorNeckToTorso,
		opacity:      0.34,
		offsetX:      0,
		offsetY:      9,
		blurRadiusPx: 6,
		lightShiftPx: 10,
	})

	return rules
}

func canonicalRole(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	norm = strings.ReplaceAll(norm, "-", "_")
	norm = strings.ReplaceAll(norm, " ", "_")
	switch norm {
	case "hair_front", "front_hair", "bangs", "fringe":
		return "hair_front"
	case "hair_side_l", "side_hair_l", "hair_side_left", "side_hair_left":
		return "hair_side_l"
	case "hair_side_r", "side_hair_r", "hair_side_right", "side_hair_right":
		return "hair_side_r"
	case "face", "face_base", "skin_face":
		return "face"
	case "head", "head_base":
		return "head"
	case "neck", "neck_base":
		return "neck"
	case "torso", "body", "chest", "upper_body":
		return "torso"
	default:
		return ""
	}
}
