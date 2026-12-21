// Package sideguide implements a pure-Go side-view anatomical projection
// guide generator for 2D anime character rigs.
//
// Given front-view canvas dimensions, per-part bounding boxes
// [minX, minY, maxX, maxY], semantic roles, and an optional named $token
// palette, it computes exact horizontal anatomical level lines aligned to the
// front view, projects every part into a foreshortened 2.5D side-view box
// (facing right or left) while preserving exact vertical anatomy, assigns
// clean back-to-front Z-order, and renders a deterministic visual scaffold PNG.
package sideguide

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Facing selects the horizontal direction the generated side-view guide faces.
type Facing string

const (
	// FacingRight projects a right-facing profile (+X forward, default).
	FacingRight Facing = "right"
	// FacingLeft projects a left-facing profile (-X forward).
	FacingLeft Facing = "left"
)

// Canonical anatomical level line names in top-to-bottom order.
var canonicalLevelOrder = []string{
	"crown",
	"brow",
	"eye",
	"nose",
	"mouth",
	"chin",
	"shoulder",
	"waist",
	"hem",
	"ground",
}

// LevelLine represents a single horizontal anatomical guide line whose Y
// coordinate matches the front-view character bounds.
type LevelLine struct {
	Name       string  `json:"name"`
	Y          float64 `json:"y"`
	SourceRole string  `json:"source_role"`
}

// ProjectedPart describes one front-view character part projected into a
// foreshortened 2.5D side-view bounding box.
type ProjectedPart struct {
	SourceID          string     `json:"source_id"`
	SuggestedID       string     `json:"suggested_id"`
	SuggestedName     string     `json:"suggested_name"`
	Role              string     `json:"role"`
	FrontBounds       [4]float64 `json:"front_bounds"`
	SideBounds        [4]float64 `json:"side_bounds"`
	DepthScale        float64    `json:"depth_scale"`
	VisibleInSide     bool       `json:"visible_in_side"`
	TokenColor        string     `json:"token_color,omitempty"`
	RecommendedZOrder int        `json:"recommended_z_order"`
}

// GuideInput supplies front-view character metadata for side-view projection.
type GuideInput struct {
	CanvasWidth  int                   `json:"canvas_width"`
	CanvasHeight int                   `json:"canvas_height"`
	PartBounds   map[string][4]float64 `json:"part_bounds"`
	PartRoles    map[string]string     `json:"part_roles"`
	PartColors   map[string]string     `json:"part_colors,omitempty"`
	Palette      map[string]string     `json:"palette,omitempty"`
	Facing       Facing                `json:"facing,omitempty"`
}

// GuideResult holds the complete anatomical projection plan and palette metadata.
type GuideResult struct {
	CanvasWidth       int               `json:"canvas_width"`
	CanvasHeight      int               `json:"canvas_height"`
	Facing            Facing            `json:"facing"`
	CenterX           float64           `json:"center_x"`
	Levels            []LevelLine       `json:"levels"`
	ProjectedParts    []ProjectedPart   `json:"projected_parts"`
	RecommendedLayers []string          `json:"recommended_layers"`
	Palette           map[string]string `json:"palette,omitempty"`
	Warnings          []string          `json:"warnings,omitempty"`
}

type partRecord struct {
	id       string
	role     string
	baseRole string
	sideHint string // "L", "R", or ""
	bounds   [4]float64
	color    string
}

func (p partRecord) width() float64  { return p.bounds[2] - p.bounds[0] }
func (p partRecord) height() float64 { return p.bounds[3] - p.bounds[1] }
func (p partRecord) cx() float64     { return 0.5 * (p.bounds[0] + p.bounds[2]) }
func (p partRecord) cy() float64     { return 0.5 * (p.bounds[1] + p.bounds[3]) }

type bbox struct {
	minX, minY, maxX, maxY float64
	valid                  bool
}

func (b *bbox) include(r [4]float64) {
	if !b.valid {
		*b = bbox{minX: r[0], minY: r[1], maxX: r[2], maxY: r[3], valid: true}
		return
	}
	b.minX = math.Min(b.minX, r[0])
	b.minY = math.Min(b.minY, r[1])
	b.maxX = math.Max(b.maxX, r[2])
	b.maxY = math.Max(b.maxY, r[3])
}

func (b bbox) width() float64  { return b.maxX - b.minX }
func (b bbox) height() float64 { return b.maxY - b.minY }
func (b bbox) cx() float64     { return 0.5 * (b.minX + b.maxX) }

func normalizeBounds(raw [4]float64) ([4]float64, bool) {
	for _, v := range raw {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return [4]float64{}, false
		}
	}
	x0, y0, x1, y1 := raw[0], raw[1], raw[2], raw[3]
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	if x1-x0 <= 0 || y1-y0 <= 0 {
		return [4]float64{}, false
	}
	return [4]float64{x0, y0, x1, y1}, true
}

func parseFacing(f Facing) (Facing, error) {
	if f == "" {
		return FacingRight, nil
	}
	switch Facing(strings.ToLower(strings.TrimSpace(string(f)))) {
	case FacingRight:
		return FacingRight, nil
	case FacingLeft:
		return FacingLeft, nil
	default:
		return "", fmt.Errorf("sideguide: invalid facing %q (want %q or %q)", f, FacingRight, FacingLeft)
	}
}

// canonicalizeRole normalizes a role or ID string into a base semantic anatomy
// category plus an optional lateral side suffix ("L" or "R").
func canonicalizeRole(raw string) (base string, side string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "generic", ""
	}
	lower := strings.ToLower(s)
	lower = strings.ReplaceAll(lower, "-", "_")
	lower = strings.ReplaceAll(lower, " ", "_")

	tokens := strings.FieldsFunc(lower, func(r rune) bool { return r == '_' || r == '/' || r == '.' })
	if len(tokens) == 0 {
		return "generic", ""
	}

	// Extract explicit side indicator.
	for i := len(tokens) - 1; i >= 0; i-- {
		switch tokens[i] {
		case "l", "left":
			if side == "" {
				side = "L"
			}
		case "r", "right":
			if side == "" {
				side = "R"
			}
		}
	}

	joined := strings.Join(tokens, "_")
	has := func(subs ...string) bool {
		for _, sub := range subs {
			if strings.Contains(joined, sub) {
				return true
			}
		}
		return false
	}

	switch {
	case has("ahoge"):
		return "ahoge", side
	case has("hair_back", "back_hair", "ponytail", "twintail", "twin_tail", "braid", "rear_hair"):
		return "hair_back", side
	case has("hair_side", "side_hair", "sidelock", "side_lock", "lock", "temple_hair"):
		return "hair_side", side
	case has("hair_front", "front_hair", "bang", "fringe", "hair_top", "top_hair"):
		return "hair_front", side
	case has("hair_acc", "hairpin", "hair_clip", "hairclip", "hair_ribbon", "bow", "headband", "tiara"):
		return "hair_acc", side
	case has("hat", "cap", "beret", "crown", "horn"):
		return "hat", side
	case has("brow", "eyebrow"):
		return "brow", side
	case has("lash", "eyelash", "eyelid", "lid"):
		return "lash", side
	case has("iris", "pupil", "highlight"):
		return "iris", side
	case has("eye"):
		return "eye", side
	case has("nose"):
		return "nose", side
	case has("mouth", "lip", "teeth", "tongue"):
		return "mouth", side
	case has("ear"):
		return "ear", side
	case has("cheek", "blush"):
		return "cheek", side
	case has("face", "head", "jaw", "chin"):
		return "face", side
	case has("neck", "throat"):
		return "neck", side
	case has("collar", "tie", "scarf", "necklace", "choker"):
		return "collar", side
	case has("sleeve"):
		return "sleeve", side
	case has("hand", "palm", "finger", "wrist"):
		return "hand", side
	case has("arm", "forearm", "shoulder"):
		return "arm", side
	case has("skirt", "hem", "dress", "apron", "coat_tail", "frill", "pleat"):
		return "skirt", side
	case has("foot", "feet", "shoe", "boot", "sock", "ankle"):
		return "foot", side
	case has("leg", "thigh", "knee", "calf", "shin"):
		return "leg", side
	case has("tail"):
		return "tail", side
	case has("wing", "cape", "cloak", "backpack"):
		return "wing", side
	case has("torso", "body", "chest", "bust", "waist", "hip", "pelvis", "shirt", "top", "jacket", "vest", "coat", "uniform", "outfit"):
		return "torso", side
	case has("hair"):
		return "hair_back", side
	default:
		return "generic", side
	}
}

func isOccludedFarRole(base string) bool {
	switch base {
	case "eye", "iris", "lash", "brow", "ear", "cheek":
		return true
	default:
		return false
	}
}

func isLateralRole(base string) bool {
	switch base {
	case "eye", "iris", "lash", "brow", "ear", "cheek", "hair_side", "arm", "sleeve", "hand", "leg", "foot":
		return true
	default:
		return false
	}
}

// isNearSide determines whether a lateral part sits on the viewer-facing
// (near) side when the character turns to face the given direction.
//
// In viewer-relative anatomy (standing facing camera):
//   - Screen-left (cx < centerX) is the character's right side; when the
//     character turns to face screen-RIGHT (+X), that side turns toward the
//     camera (near side), while screen-right (cx > centerX) turns away (far).
//   - Facing screen-LEFT (-X) is the exact horizontal mirror.
func isNearSide(p partRecord, centerX float64, facing Facing) (near bool, lateral bool) {
	if !isLateralRole(p.baseRole) && p.sideHint == "" {
		return true, false
	}
	dx := p.cx() - centerX
	const eps = 1e-3
	if math.Abs(dx) > eps {
		if facing == FacingRight {
			return dx < 0, true
		}
		return dx > 0, true
	}
	if p.sideHint != "" {
		if facing == FacingRight {
			return p.sideHint == "R", true
		}
		return p.sideHint == "L", true
	}
	return true, false
}

func sanitizeID(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastUnderscore := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastUnderscore = false
		} else if !lastUnderscore && b.Len() > 0 {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "part"
	}
	return out
}

func titleWords(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '_' || r == '-' || r == ' ' })
	for i, w := range parts {
		if len(w) == 0 {
			continue
		}
		if len(w) == 1 && (w == "l" || w == "r") {
			parts[i] = strings.ToUpper(w)
			continue
		}
		parts[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
	}
	if len(parts) == 0 {
		return "Part"
	}
	return strings.Join(parts, " ")
}

func lookupPaletteColor(token string, palette map[string]string) (string, bool) {
	if token == "" || len(palette) == 0 {
		return "", false
	}
	if c, ok := palette[token]; ok && strings.TrimSpace(c) != "" {
		return strings.TrimSpace(c), true
	}
	trimmed := strings.TrimPrefix(token, "$")
	if c, ok := palette[trimmed]; ok && strings.TrimSpace(c) != "" {
		return strings.TrimSpace(c), true
	}
	if c, ok := palette["$"+trimmed]; ok && strings.TrimSpace(c) != "" {
		return strings.TrimSpace(c), true
	}
	return "", false
}

// Generate computes exact front-aligned anatomical level lines, 2.5D side-view
// bounding-box projections, visibility flags, palette token propagation, and
// back-to-front Z-order recommendations for a character.
func Generate(input GuideInput) (*GuideResult, error) {
	facing, err := parseFacing(input.Facing)
	if err != nil {
		return nil, err
	}
	if len(input.PartBounds) == 0 {
		return nil, errors.New("sideguide: PartBounds must not be empty")
	}

	var warnings []string

	// Copy palette deterministically so caller mutation cannot affect result.
	var palette map[string]string
	if len(input.Palette) > 0 {
		palette = make(map[string]string, len(input.Palette))
		for k, v := range input.Palette {
			palette[k] = strings.TrimSpace(v)
		}
	}

	// Collect and validate part records in deterministic ID order.
	ids := make([]string, 0, len(input.PartBounds))
	for id := range input.PartBounds {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	records := make([]partRecord, 0, len(ids))
	var overall, faceBox, headBox, torsoBox bbox
	for _, id := range ids {
		norm, ok := normalizeBounds(input.PartBounds[id])
		if !ok {
			warnings = append(warnings, fmt.Sprintf("skipped invalid or zero-area bounds for part %q", id))
			continue
		}
		role := strings.TrimSpace(input.PartRoles[id])
		if role == "" {
			role = id
		}
		baseRole, sideHint := canonicalizeRole(role)
		if baseRole == "generic" {
			// Try inferring from part ID if explicit role was unhelpful.
			if idBase, idSide := canonicalizeRole(id); idBase != "generic" {
				baseRole = idBase
				if sideHint == "" {
					sideHint = idSide
				}
			} else if strings.TrimSpace(input.PartRoles[id]) == "" {
				warnings = append(warnings, fmt.Sprintf("part %q has no recognized role; using generic projection", id))
			}
		}

		tokenColor := strings.TrimSpace(input.PartColors[id])
		if strings.HasPrefix(tokenColor, "$") {
			if _, ok := lookupPaletteColor(tokenColor, palette); !ok {
				warnings = append(warnings, fmt.Sprintf("part %q references unknown palette token %q", id, tokenColor))
			}
		}

		rec := partRecord{
			id:       id,
			role:     role,
			baseRole: baseRole,
			sideHint: sideHint,
			bounds:   norm,
			color:    tokenColor,
		}
		records = append(records, rec)
		overall.include(norm)
		switch baseRole {
		case "face":
			faceBox.include(norm)
			headBox.include(norm)
		case "hair_front", "hair_back", "hair_side", "ahoge", "hat":
			headBox.include(norm)
		case "torso":
			torsoBox.include(norm)
		}
	}

	if len(records) == 0 {
		return nil, errors.New("sideguide: no valid part bounding boxes remain")
	}

	// Determine canvas dimensions (auto-infer if missing).
	cw, ch := input.CanvasWidth, input.CanvasHeight
	if cw <= 0 {
		cw = int(math.Ceil(overall.maxX + 64))
		if cw < 256 {
			cw = 256
		}
		warnings = append(warnings, fmt.Sprintf("CanvasWidth not provided; inferred %d", cw))
	}
	if ch <= 0 {
		ch = int(math.Ceil(overall.maxY + 64))
		if ch < 256 {
			ch = 256
		}
		warnings = append(warnings, fmt.Sprintf("CanvasHeight not provided; inferred %d", ch))
	}

	// CenterX anchors on the face midline when available, else torso, else overall bounds.
	centerX := overall.cx()
	if torsoBox.valid {
		centerX = torsoBox.cx()
	}
	if faceBox.valid {
		centerX = faceBox.cx()
	}

	// Reference head width/height for proportional facial placement.
	headW, headH := overall.width()*0.42, overall.height()*0.25
	if headW <= 0 {
		headW = 100
	}
	if headH <= 0 {
		headH = 110
	}
	if faceBox.valid {
		headW = faceBox.width()
		headH = faceBox.height()
	} else if headBox.valid {
		headW = headBox.width() * 0.72
		headH = headBox.height() * 0.65
	}

	// Exact anatomical horizontal levels.
	levels := computeLevels(records, overall, faceBox, headBox, torsoBox, headH)

	// Project every part into side-view space using normalized forward-positive dx.
	// FacingRight: [centerX + dx0, centerX + dx1]
	// FacingLeft:  [centerX - dx1, centerX - dx0]
	type rankedPart struct {
		part    ProjectedPart
		sortKey int
	}

	projected := make([]rankedPart, 0, len(records))
	usedIDs := make(map[string]int, len(records))
	facingTag := "R"
	if facing == FacingLeft {
		facingTag = "L"
	}

	for _, rec := range records {
		near, lateral := isNearSide(rec, centerX, facing)
		visible := true
		if lateral && !near && isOccludedFarRole(rec.baseRole) {
			visible = false
		}

		// Compute forward-positive relative bounds in FacingRight frame.
		dx0, dx1, depthScale := projectHorizontal(rec, centerX, headW, near, lateral, facing)

		var sideMinX, sideMaxX float64
		if facing == FacingRight {
			sideMinX = centerX + dx0
			sideMaxX = centerX + dx1
		} else {
			sideMinX = centerX - dx1
			sideMaxX = centerX - dx0
		}

		// Guarantee exact Y preservation from front-view bounds.
		sideBounds := [4]float64{sideMinX, rec.bounds[1], sideMaxX, rec.bounds[3]}

		sugID := "side_" + sanitizeID(rec.id)
		if count := usedIDs[sugID]; count > 0 {
			sugID = fmt.Sprintf("%s_%d", sugID, count+1)
		}
		usedIDs[sugID]++

		sugName := fmt.Sprintf("Side %s (%s)", titleWords(rec.role), facingTag)
		zKey := sideZSortKey(rec.baseRole, near, lateral)

		pp := ProjectedPart{
			SourceID:          rec.id,
			SuggestedID:       sugID,
			SuggestedName:     sugName,
			Role:              rec.role,
			FrontBounds:       rec.bounds,
			SideBounds:        sideBounds,
			DepthScale:        depthScale,
			VisibleInSide:     visible,
			TokenColor:        rec.color,
			RecommendedZOrder: -1,
		}
		projected = append(projected, rankedPart{part: pp, sortKey: zKey})
	}

	// Deterministic back-to-front sort: by zSortKey, then SourceID.
	sort.Slice(projected, func(i, j int) bool {
		if projected[i].part.VisibleInSide != projected[j].part.VisibleInSide {
			return projected[i].part.VisibleInSide
		}
		if projected[i].sortKey != projected[j].sortKey {
			return projected[i].sortKey < projected[j].sortKey
		}
		return projected[i].part.SourceID < projected[j].part.SourceID
	})

	parts := make([]ProjectedPart, len(projected))
	layers := make([]string, 0, len(projected))
	zIdx := 0
	for i := range projected {
		pp := projected[i].part
		if pp.VisibleInSide {
			pp.RecommendedZOrder = zIdx
			zIdx++
			layers = append(layers, pp.SuggestedID)
		} else {
			pp.RecommendedZOrder = -1
		}
		parts[i] = pp
	}

	return &GuideResult{
		CanvasWidth:       cw,
		CanvasHeight:      ch,
		Facing:            facing,
		CenterX:           centerX,
		Levels:            levels,
		ProjectedParts:    parts,
		RecommendedLayers: layers,
		Palette:           palette,
		Warnings:          warnings,
	}, nil
}

// projectHorizontal computes [dx0, dx1] relative to centerX in a canonical
// forward-positive frame (+dx = toward the direction the character faces),
// plus the effective DepthScale (sideWidth / frontWidth).
func projectHorizontal(p partRecord, centerX, headW float64, near, lateral bool, facing Facing) (dx0, dx1, depthScale float64) {
	w := p.width()
	if headW <= 0 {
		headW = math.Max(w, 64)
	}

	centerBox := func(cx, width float64) (float64, float64, float64) {
		half := 0.5 * width
		ds := 1.0
		if w > 0 {
			ds = width / w
		}
		return cx - half, cx + half, ds
	}

	switch p.baseRole {
	case "face":
		// Side skull oval: extends slightly farther backward than forward.
		sw := w * 0.88
		return centerBox(-0.04*headW, sw)

	case "nose":
		// Projects strictly outward past the front edge of the face profile.
		innerX := 0.34 * headW
		protrusion := math.Max(w*0.85, headW*0.18)
		outerX := innerX + protrusion
		ds := 1.0
		if w > 0 {
			ds = (outerX - innerX) / w
		}
		return innerX, outerX, ds

	case "mouth":
		// Anchored directly along the front lower profile beneath the nose.
		sw := math.Max(w*0.58, headW*0.12)
		outerX := 0.40 * headW
		innerX := outerX - sw
		ds := 1.0
		if w > 0 {
			ds = sw / w
		}
		return innerX, outerX, ds

	case "eye", "iris", "lash":
		// Foreshortened near-profile eye near the front quarter of the head.
		sw := w * 0.58
		outerX := 0.33 * headW
		if p.baseRole == "iris" {
			sw = w * 0.55
			outerX = 0.32 * headW
		}
		innerX := outerX - sw
		ds := 1.0
		if w > 0 {
			ds = sw / w
		}
		return innerX, outerX, ds

	case "brow":
		sw := w * 0.62
		outerX := 0.35 * headW
		innerX := outerX - sw
		ds := 1.0
		if w > 0 {
			ds = sw / w
		}
		return innerX, outerX, ds

	case "ear":
		sw := w * 0.85
		return centerBox(-0.08*headW, sw)

	case "cheek":
		sw := w * 0.60
		return centerBox(0.16*headW, sw)

	case "hair_front":
		sw := w * 0.85
		// Bangs drape slightly past the forehead edge.
		return centerBox(0.08*headW, sw)

	case "hair_side":
		sw := w * 0.72
		if lateral && !near {
			return centerBox(0.14*headW, sw*0.92)
		}
		return centerBox(-0.02*headW, sw)

	case "hair_back":
		sw := w * 0.88
		// Sweeps behind the skull and neck.
		return centerBox(-0.22*headW, sw)

	case "ahoge", "hair_acc", "hat":
		sw := w * 0.84
		return centerBox(0.02*headW, sw)

	case "neck":
		sw := w * 0.82
		return centerBox(-0.08*headW, sw)

	case "torso":
		// Side ribcage depth is noticeably narrower than frontal shoulder width.
		sw := w * 0.60
		return centerBox(-0.04*headW, sw)

	case "collar":
		sw := w * 0.64
		return centerBox(-0.02*headW, sw)

	case "arm", "sleeve", "hand":
		sw := w * 0.65
		if lateral && !near {
			// Far arm shifts slightly forward behind the torso.
			return centerBox(0.09*headW, sw)
		}
		return centerBox(-0.04*headW, sw)

	case "skirt":
		// Flared bell silhouette maintains graceful volume in profile.
		sw := w * 0.78
		return centerBox(-0.04*headW, sw)

	case "leg", "foot":
		sw := w * 0.72
		if p.baseRole == "foot" {
			// Feet point slightly forward in the facing direction.
			outerX := 0.16 * headW
			if lateral && !near {
				outerX += 0.10 * headW
			}
			innerX := outerX - sw
			ds := 1.0
			if w > 0 {
				ds = sw / w
			}
			return innerX, outerX, ds
		}
		if lateral && !near {
			return centerBox(0.07*headW, sw)
		}
		return centerBox(-0.04*headW, sw)

	case "tail", "wing":
		sw := w * 0.88
		return centerBox(-0.32*headW, sw)

	default:
		// Generic fallback: preserve signed forward offset scaled for 2.5D depth.
		dir := 1.0
		if facing == FacingLeft {
			dir = -1.0
		}
		relCenter := (p.cx() - centerX) * dir * 0.65
		sw := w * 0.65
		return centerBox(relCenter, sw)
	}
}

// sideZSortKey returns a deterministic back-to-front painter's order key.
func sideZSortKey(base string, near, lateral bool) int {
	switch base {
	case "tail", "wing":
		return 10
	case "hair_back":
		return 20
	case "arm", "sleeve", "hand":
		if lateral && !near {
			return 30
		}
		return 125
	case "leg":
		if lateral && !near {
			return 35
		}
		return 74
	case "foot":
		if lateral && !near {
			return 36
		}
		return 76
	case "hair_side":
		if lateral && !near {
			return 40
		}
		return 108
	case "neck":
		return 50
	case "torso":
		return 60
	case "collar":
		return 65
	case "skirt":
		return 70
	case "face":
		return 80
	case "cheek":
		return 85
	case "ear":
		return 88
	case "nose":
		return 92
	case "mouth":
		return 94
	case "eye":
		return 98
	case "iris":
		return 99
	case "lash":
		return 100
	case "brow":
		return 103
	case "hair_front":
		return 112
	case "ahoge", "hair_acc", "hat":
		return 118
	default:
		return 78
	}
}

// computeLevels extracts exact horizontal anatomical guide lines aligned to
// front-view coordinates, falling back cleanly when optional roles are absent.
func computeLevels(records []partRecord, overall, faceBox, headBox, torsoBox bbox, headH float64) []LevelLine {
	type anchor struct {
		y    float64
		role string
		ok   bool
	}
	found := make(map[string]anchor, len(canonicalLevelOrder))

	// Helper to update minY / maxY / mean centerY anchors.
	setMin := func(name string, y float64, role string) {
		if cur, ok := found[name]; !ok || y < cur.y {
			found[name] = anchor{y: y, role: role, ok: true}
		}
	}
	setMax := func(name string, y float64, role string) {
		if cur, ok := found[name]; !ok || y > cur.y {
			found[name] = anchor{y: y, role: role, ok: true}
		}
	}

	type avgAcc struct {
		sum  float64
		n    int
		role string
	}
	avgs := make(map[string]*avgAcc)
	addAvg := func(name string, y float64, role string) {
		acc, ok := avgs[name]
		if !ok {
			acc = &avgAcc{role: role}
			avgs[name] = acc
		}
		acc.sum += y
		acc.n++
		if role < acc.role {
			acc.role = role
		}
	}

	for _, r := range records {
		switch r.baseRole {
		case "hair_front", "hair_back", "hair_side", "ahoge", "hat":
			setMin("crown", r.bounds[1], r.role)
		case "brow":
			addAvg("brow", r.cy(), r.role)
		case "eye":
			addAvg("eye", r.cy(), r.role)
		case "iris", "lash":
			if _, hasEye := avgs["eye"]; !hasEye {
				addAvg("eye", r.cy(), r.role)
			}
		case "nose":
			addAvg("nose", r.cy(), r.role)
		case "mouth":
			addAvg("mouth", r.cy(), r.role)
		case "face":
			setMax("chin", r.bounds[3], r.role)
		case "torso":
			setMin("shoulder", r.bounds[1], r.role)
			setMax("waist", r.bounds[3], r.role)
		case "arm":
			if !torsoBox.valid {
				setMin("shoulder", r.bounds[1], r.role)
			}
		case "skirt":
			setMax("hem", r.bounds[3], r.role)
			if !torsoBox.valid {
				setMin("waist", r.bounds[1], r.role)
			}
		case "foot", "leg":
			setMax("ground", r.bounds[3], r.role)
		}
	}

	// Commit averaged facial center lines.
	for name, acc := range avgs {
		found[name] = anchor{y: acc.sum / float64(acc.n), role: acc.role, ok: true}
	}

	// Exact anatomical fallbacks anchored on real available geometry.
	if !found["crown"].ok {
		if headBox.valid {
			found["crown"] = anchor{y: headBox.minY, role: "estimated:head", ok: true}
		} else if faceBox.valid {
			found["crown"] = anchor{y: math.Max(0, faceBox.minY-0.30*headH), role: "estimated:face", ok: true}
		} else {
			found["crown"] = anchor{y: overall.minY, role: "estimated:overall", ok: true}
		}
	}

	if !found["chin"].ok {
		if faceBox.valid {
			found["chin"] = anchor{y: faceBox.maxY, role: "estimated:face", ok: true}
		} else if headBox.valid {
			found["chin"] = anchor{y: headBox.maxY, role: "estimated:head", ok: true}
		} else {
			found["chin"] = anchor{y: found["crown"].y + headH, role: "estimated:crown", ok: true}
		}
	}

	faceTop := found["chin"].y - headH
	if faceBox.valid {
		faceTop = faceBox.minY
	}

	if !found["eye"].ok {
		found["eye"] = anchor{y: faceTop + 0.48*headH, role: "estimated:face", ok: true}
	}
	if !found["brow"].ok {
		found["brow"] = anchor{y: found["eye"].y - 0.14*headH, role: "estimated:eye", ok: true}
	}
	if !found["nose"].ok {
		found["nose"] = anchor{y: faceTop + 0.65*headH, role: "estimated:face", ok: true}
	}
	if !found["mouth"].ok {
		found["mouth"] = anchor{y: faceTop + 0.80*headH, role: "estimated:face", ok: true}
	}
	if !found["shoulder"].ok {
		found["shoulder"] = anchor{y: found["chin"].y + 0.16*headH, role: "estimated:chin", ok: true}
	}
	if !found["ground"].ok {
		found["ground"] = anchor{y: overall.maxY, role: "estimated:overall", ok: true}
	}
	if !found["waist"].ok {
		if found["hem"].ok {
			found["waist"] = anchor{y: found["shoulder"].y + 0.55*(found["hem"].y-found["shoulder"].y), role: "estimated:torso", ok: true}
		} else {
			found["waist"] = anchor{y: found["shoulder"].y + 0.40*(found["ground"].y-found["shoulder"].y), role: "estimated:torso", ok: true}
		}
	}
	if !found["hem"].ok {
		found["hem"] = anchor{y: math.Max(found["waist"].y, found["ground"].y-0.25*(found["ground"].y-found["waist"].y)), role: "estimated:ground", ok: true}
	}

	levels := make([]LevelLine, 0, len(canonicalLevelOrder))
	for _, name := range canonicalLevelOrder {
		a := found[name]
		levels = append(levels, LevelLine{
			Name:       name,
			Y:          a.y,
			SourceRole: a.role,
		})
	}
	return levels
}
