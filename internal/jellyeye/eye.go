// Package jellyeye provides a pure-Go commercial jelly-eye rigging compiler
// for Inochi2D models. It classifies eye layers (EN + CJK), builds clipping
// masks onto the sclera, assigns commercial blend modes, generates phase-lagged
// 3-segment wave-blink and layered parallax parameters, emits emotion toggle
// parameters, and creates detuned SpringPendulum specs for asynchronous
// highlight jelly motion.
package jellyeye

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
)

// EyeSide identifies the left or right eye of a character.
type EyeSide string

const (
	EyeLeft  EyeSide = "left"
	EyeRight EyeSide = "right"
)

// EyeRole identifies the functional role of an eye layer.
type EyeRole string

const (
	RoleSclera         EyeRole = "sclera"
	RoleScleraShadow   EyeRole = "sclera_shadow"
	RoleIrisBase       EyeRole = "iris_base"
	RoleIrisOuter      EyeRole = "iris_outer"
	RoleIrisGlow       EyeRole = "iris_glow"
	RolePupil          EyeRole = "pupil"
	RoleHiMain         EyeRole = "hi_main"
	RoleHiSub          EyeRole = "hi_sub"
	RoleHiCrescent     EyeRole = "hi_crescent"
	RoleLashUpperInner EyeRole = "lash_upper_inner"
	RoleLashUpperMid   EyeRole = "lash_upper_mid"
	RoleLashUpperOuter EyeRole = "lash_upper_outer"
	RoleLashUpper      EyeRole = "lash_upper"
	RoleLashLower      EyeRole = "lash_lower"
	RoleEyelidCrease   EyeRole = "eyelid_crease"
	RoleAegyoSal       EyeRole = "aegyo_sal"
	RoleClosed         EyeRole = "closed"
	RoleHappy          EyeRole = "happy"
	RoleFxTear         EyeRole = "fx_tear"
	RoleFxSparkle      EyeRole = "fx_sparkle"
	RoleFxHeart        EyeRole = "fx_heart"
	RoleFxStar         EyeRole = "fx_star"
	RoleFxDark         EyeRole = "fx_dark"
)

// PartInput describes an input eye layer extracted from a layered character PSD.
type PartInput struct {
	PartID string
	Name   string
	Bounds [4]float64
	Pivot  [2]float64
	Side   EyeSide
	Role   EyeRole
}

// Options configures jelly-eye rigging parameters.
type Options struct {
	WavePhaseLag           float64
	JellyFrequency         float64
	JellyDamping           float64
	HighlightDetune        float64
	IrisParallaxPx         float64
	PupilParallaxScale     float64
	HighlightParallaxScale float64
	BlinkCloseScaleY       float64
}

// DefaultOptions returns commercial jelly-eye default options.
func DefaultOptions() Options {
	return Options{
		WavePhaseLag:           0.18,
		JellyFrequency:         3.2,
		JellyDamping:           0.32,
		HighlightDetune:        0.15,
		IrisParallaxPx:         10.0,
		PupilParallaxScale:     1.25,
		HighlightParallaxScale: 0.72,
		BlinkCloseScaleY:       0.08,
	}
}

func normalizeOptions(opts Options) Options {
	def := DefaultOptions()
	if opts.WavePhaseLag < 0 {
		opts.WavePhaseLag = def.WavePhaseLag
	}
	if opts.JellyFrequency <= 0 {
		opts.JellyFrequency = def.JellyFrequency
	}
	if opts.JellyDamping <= 0 || opts.JellyDamping > 1 {
		opts.JellyDamping = def.JellyDamping
	}
	if opts.HighlightDetune < 0 {
		opts.HighlightDetune = def.HighlightDetune
	}
	if opts.IrisParallaxPx <= 0 {
		opts.IrisParallaxPx = def.IrisParallaxPx
	}
	if opts.PupilParallaxScale <= 0 {
		opts.PupilParallaxScale = def.PupilParallaxScale
	}
	if opts.HighlightParallaxScale <= 0 {
		opts.HighlightParallaxScale = def.HighlightParallaxScale
	}
	if opts.BlinkCloseScaleY <= 0 || opts.BlinkCloseScaleY >= 1 {
		opts.BlinkCloseScaleY = def.BlinkCloseScaleY
	}
	return opts
}

// MaskSpec describes a clipping mask binding onto a source part (typically sclera).
type MaskSpec struct {
	PartID       string
	SourcePartID string
	Mode         string
}

// StyleSpec describes a blend mode and base opacity assignment for a part.
type StyleSpec struct {
	PartID      string
	BlendMode   string
	BaseOpacity float64
}

// ChannelSpec describes a single animated property channel driven by a parameter.
// InterpolateMode is strictly "Linear" or "Nearest" (never "Stepped").
type ChannelSpec struct {
	PartID          string
	Property        string
	Values          []float32
	InterpolateMode string
}

// EyeParamSpec describes a generated eye rigging parameter and its driven channels.
type EyeParamSpec struct {
	Name           string
	Keys           []float32
	Default        float32
	TrackingSource string
	Channels       []ChannelSpec
}

// JellyPendulumSpec describes a detuned SpringPendulum physics node for eye jelly motion.
type JellyPendulumSpec struct {
	ID            string
	Name          string
	Side          EyeSide
	Role          EyeRole
	ParameterName string
	Anchor        [2]float64
	LengthPx      float64
	ModelType     string
	MapMode       string
	Frequency     float64
	AngleDamping  float64
	LengthDamping float64
	Gravity       float64
	Gain          float64
	OutputScale   [2]float64
}

// EyeSidePlan summarizes the detected roles and structural capabilities of one eye.
type EyeSidePlan struct {
	Side               EyeSide
	DetectedRoles      map[EyeRole]string
	HasThreeSegLash    bool
	HasMultiHighlight  bool
	MissingRecommended []EyeRole
}

// JellyEyePlan is the compiled output of CompileJellyEye.
type JellyEyePlan struct {
	Sides              map[EyeSide]*EyeSidePlan
	Masks              []MaskSpec
	Styles             []StyleSpec
	Parameters         []EyeParamSpec
	Pendulums          []JellyPendulumSpec
	CompletenessScore  float64
	MissingRecommended []string
}

var recommendedRoles = []EyeRole{
	RoleSclera,
	RoleScleraShadow,
	RoleIrisBase,
	RoleIrisOuter,
	RoleIrisGlow,
	RolePupil,
	RoleHiMain,
	RoleHiSub,
	RoleHiCrescent,
	RoleLashUpperInner,
	RoleLashUpperMid,
	RoleLashUpperOuter,
	RoleLashLower,
	RoleEyelidCrease,
	RoleAegyoSal,
	RoleClosed,
	RoleHappy,
}

var maskRoles = []EyeRole{
	RoleScleraShadow,
	RoleIrisBase,
	RoleIrisOuter,
	RoleIrisGlow,
	RolePupil,
	RoleHiMain,
	RoleHiSub,
	RoleHiCrescent,
}

type roleRule struct {
	role     EyeRole
	keywords []string
}

// roleRules are ordered from most specific to least specific so composite names
// like "sclera_shadow", "lash_upper_inner", and "hi_crescent" match before
// shorter generic tokens like "sclera", "lash", or "highlight".
var roleRules = []roleRule{
	{RoleFxTear, []string{"fx_tear", "teardrop", "tears", "tear", "眼泪", "泪滴", "泪水", "泪", "哭"}},
	{RoleFxSparkle, []string{"fx_sparkle", "sparkle", "twinkle", "kirakira", "bling", "星光", "闪光", "闪亮", "闪"}},
	{RoleFxHeart, []string{"fx_heart", "heart", "爱心", "心形", "桃心"}},
	{RoleFxStar, []string{"fx_star", "star", "五角星", "星星"}},
	{RoleFxDark, []string{"fx_dark", "despair", "yandere", "dead_eye", "dark_eye", "dark", "void", "黑化", "失去高光", "空洞", "阴影眼", "暗眼"}},

	{RoleHiCrescent, []string{"hi_crescent", "crescent", "hi_arc", "moon_hi", "月牙", "新月", "弯月", "弧形高光"}},
	{RoleHiSub, []string{"hi_sub", "highlight_sub", "sub_highlight", "sub_hi", "secondary_hi", "highlight_2", "highlight2", "hi_2", "hi2", "副高光", "次高光", "小高光", "高光2", "高光二"}},
	{RoleHiMain, []string{"hi_main", "highlight_main", "main_highlight", "main_hi", "highlight_1", "highlight1", "hi_1", "hi1", "highlight", "specular", "glint", "主高光", "大高光", "高光1", "高光一", "高光", "反光"}},

	{RoleScleraShadow, []string{"sclera_shadow", "eyeball_shadow", "eye_white_shadow", "whites_shadow", "eye_shadow", "眼白阴影", "眼白暗部", "眼球阴影", "眼影"}},
	{RoleSclera, []string{"sclera", "eyewhite", "eye_white", "eyeball", "眼白", "白眼球", "眼球"}},

	{RoleIrisGlow, []string{"iris_glow", "eye_glow", "caustic", "glow", "虹膜发光", "虹膜光", "辉光", "发光", "底光"}},
	{RoleIrisOuter, []string{"iris_outer", "outer_iris", "iris_ring", "iris_rim", "limbal", "虹膜外圈", "瞳孔外圈", "外圈", "外环", "眼圈"}},
	{RoleIrisBase, []string{"iris_base", "iris", "cornea", "虹膜", "瞳色", "眼珠", "瞳仁"}},
	{RolePupil, []string{"pupil", "瞳孔", "黑瞳", "瞳心"}},

	{RoleLashUpperInner, []string{"lash_upper_inner", "upper_lash_inner", "eyelash_upper_inner", "lash_inner", "inner_lash", "上睫毛内", "内眼角睫毛", "内侧睫毛", "内睫毛"}},
	{RoleLashUpperMid, []string{"lash_upper_mid", "upper_lash_mid", "eyelash_upper_mid", "lash_mid", "mid_lash", "lash_center", "center_lash", "上睫毛中", "中央睫毛", "中间睫毛", "中睫毛"}},
	{RoleLashUpperOuter, []string{"lash_upper_outer", "upper_lash_outer", "eyelash_upper_outer", "lash_outer", "outer_lash", "上睫毛外", "外眼角睫毛", "外侧睫毛", "外睫毛", "眼尾睫毛"}},
	{RoleLashLower, []string{"lash_lower", "lower_lash", "eyelash_lower", "lower_eyelash", "下睫毛", "下眼睑", "下眼皮", "下眼线"}},
	{RoleLashUpper, []string{"lash_upper", "upper_lash", "eyelash_upper", "upper_eyelash", "eyelashes", "lashes", "eyelash", "lash", "上睫毛", "睫毛", "上眼睑", "上眼皮"}},

	{RoleEyelidCrease, []string{"eyelid_crease", "double_eyelid", "crease", "eyelid_fold", "fold", "双眼皮", "眼褶", "眼皮折线", "上眼皮折"}},
	{RoleAegyoSal, []string{"aegyo_sal", "aegyosal", "eye_bag", "eyebag", "tear_trough", "lie_silk", "卧蚕"}},
	{RoleClosed, []string{"closed_eye", "eye_closed", "closed", "blink", "close", "闭眼", "闭合", "眨眼"}},
	{RoleHappy, []string{"happy_eye", "smile_eye", "happy", "smile", "laugh", "joy", "笑眼", "微笑", "开心", "弯眼", "眯眼"}},
}

func detectSide(name string) EyeSide {
	if strings.Contains(name, "左") {
		return EyeLeft
	}
	if strings.Contains(name, "右") {
		return EyeRight
	}

	lower := strings.ToLower(name)
	tokens := splitTokens(lower)
	for _, tok := range tokens {
		if tok == "left" || tok == "lt" {
			return EyeLeft
		}
		if tok == "right" || tok == "rt" {
			return EyeRight
		}
	}
	for _, tok := range tokens {
		if tok == "l" {
			return EyeLeft
		}
		if tok == "r" {
			return EyeRight
		}
	}
	return ""
}

func splitTokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func detectRole(name string) EyeRole {
	lower := strings.ToLower(name)
	for _, rule := range roleRules {
		for _, kw := range rule.keywords {
			if strings.Contains(lower, kw) {
				return rule.role
			}
		}
	}
	return ""
}

func isFxRole(r EyeRole) bool {
	switch r {
	case RoleFxTear, RoleFxSparkle, RoleFxHeart, RoleFxStar, RoleFxDark:
		return true
	default:
		return false
	}
}

// ClassifyEyeParts auto-classifies input layers into left/right eye role maps
// using explicit Side/Role fields when present and falling back to EN+CJK name
// matching.
func ClassifyEyeParts(parts []PartInput) map[EyeSide]map[EyeRole]string {
	result := map[EyeSide]map[EyeRole]string{
		EyeLeft:  {},
		EyeRight: {},
	}
	explicit := map[EyeSide]map[EyeRole]bool{
		EyeLeft:  {},
		EyeRight: {},
	}

	for _, p := range parts {
		if p.PartID == "" && p.Name == "" {
			continue
		}
		id := p.PartID
		if id == "" {
			id = p.Name
		}

		side := p.Side
		if side == "" {
			side = detectSide(p.Name)
		}
		if side != EyeLeft && side != EyeRight {
			continue
		}

		role := p.Role
		wasExplicit := role != ""
		if !wasExplicit {
			role = detectRole(p.Name)
		}
		if role == "" {
			continue
		}

		if _, exists := result[side][role]; exists && !wasExplicit {
			continue
		}
		if explicit[side][role] && !wasExplicit {
			continue
		}

		result[side][role] = id
		if wasExplicit {
			explicit[side][role] = true
		}
	}

	return result
}

func partAnchor(p PartInput) [2]float64 {
	if p.Pivot[0] != 0 || p.Pivot[1] != 0 {
		return p.Pivot
	}
	w := p.Bounds[2]
	h := p.Bounds[3]
	if w > 0 && h > 0 {
		return [2]float64{p.Bounds[0] + w*0.5, p.Bounds[1] + h*0.5}
	}
	return [2]float64{p.Bounds[0], p.Bounds[1]}
}

func partLengthPx(p PartInput) float64 {
	h := math.Abs(p.Bounds[3])
	if h <= 0 {
		return 8.0
	}
	length := h * 0.65
	if length < 4.0 {
		return 4.0
	}
	if length > 24.0 {
		return 24.0
	}
	return length
}

func sideSuffix(side EyeSide) string {
	if side == EyeLeft {
		return "L"
	}
	return "R"
}

func trackingSuffix(side EyeSide) string {
	if side == EyeLeft {
		return "Left"
	}
	return "Right"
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

// CompileJellyEye compiles a set of layered eye parts into a commercial
// jelly-eye plan containing clipping masks, blend-mode styles, wave-blink and
// parallax parameters, emotion toggles, and detuned highlight pendulums.
func CompileJellyEye(parts []PartInput, opts Options) (*JellyEyePlan, error) {
	if len(parts) == 0 {
		return nil, errors.New("jellyeye: no input parts provided")
	}
	opts = normalizeOptions(opts)

	classified := ClassifyEyeParts(parts)
	partByID := make(map[string]PartInput, len(parts))
	sharedFX := make(map[EyeRole][]string)
	for _, p := range parts {
		id := p.PartID
		if id == "" {
			id = p.Name
		}
		if id != "" {
			partByID[id] = p
		}
		side := p.Side
		if side == "" {
			side = detectSide(p.Name)
		}
		if side != EyeLeft && side != EyeRight {
			role := p.Role
			if role == "" {
				role = detectRole(p.Name)
			}
			if isFxRole(role) && id != "" {
				sharedFX[role] = append(sharedFX[role], id)
			}
		}
	}

	if len(classified[EyeLeft]) == 0 && len(classified[EyeRight]) == 0 && len(sharedFX) == 0 {
		return nil, errors.New("jellyeye: no recognizable eye layers found")
	}

	plan := &JellyEyePlan{
		Sides: make(map[EyeSide]*EyeSidePlan, 2),
	}

	sidesPresent := make([]EyeSide, 0, 2)
	for _, side := range []EyeSide{EyeLeft, EyeRight} {
		roles := classified[side]
		if len(roles) == 0 {
			continue
		}
		sidesPresent = append(sidesPresent, side)

		_, hasInner := roles[RoleLashUpperInner]
		_, hasMid := roles[RoleLashUpperMid]
		_, hasOuter := roles[RoleLashUpperOuter]
		hasThreeSeg := hasInner && hasMid && hasOuter

		hiCount := 0
		for _, hr := range []EyeRole{RoleHiMain, RoleHiSub, RoleHiCrescent} {
			if _, ok := roles[hr]; ok {
				hiCount++
			}
		}

		missing := make([]EyeRole, 0)
		for _, req := range recommendedRoles {
			if _, ok := roles[req]; !ok {
				missing = append(missing, req)
				plan.MissingRecommended = append(plan.MissingRecommended, fmt.Sprintf("%s:%s", side, req))
			}
		}

		plan.Sides[side] = &EyeSidePlan{
			Side:               side,
			DetectedRoles:      roles,
			HasThreeSegLash:    hasThreeSeg,
			HasMultiHighlight:  hiCount >= 2,
			MissingRecommended: missing,
		}

		// Clipping masks onto sclera.
		if scleraID, ok := roles[RoleSclera]; ok {
			for _, mr := range maskRoles {
				if targetID, ok := roles[mr]; ok {
					plan.Masks = append(plan.Masks, MaskSpec{
						PartID:       targetID,
						SourcePartID: scleraID,
						Mode:         "Mask",
					})
				}
			}
		}

		// Blend mode styles.
		styleSpecs := []struct {
			role    EyeRole
			mode    string
			opacity float64
		}{
			{RoleScleraShadow, "Multiply", 0.72},
			{RoleAegyoSal, "Multiply", 0.55},
			{RoleIrisGlow, "Screen", 0.85},
			{RoleHiCrescent, "Screen", 0.80},
			{RoleHiMain, "AddGlow", 0.95},
			{RoleHiSub, "AddGlow", 0.85},
			{RoleFxSparkle, "AddGlow", 0.90},
		}
		for _, st := range styleSpecs {
			if id, ok := roles[st.role]; ok {
				plan.Styles = append(plan.Styles, StyleSpec{
					PartID:      id,
					BlendMode:   st.mode,
					BaseOpacity: st.opacity,
				})
			}
		}

		// Per-side parameters.
		sfx := sideSuffix(side)
		tsfx := trackingSuffix(side)

		if p := buildBlinkParam(side, roles, hasThreeSeg, opts, sfx, tsfx); p != nil {
			plan.Parameters = append(plan.Parameters, *p)
		}
		if p := buildLookParam(roles, opts, "EyeLookX_"+sfx, "eyeLookX", "transform.t.x", 1.0); p != nil {
			plan.Parameters = append(plan.Parameters, *p)
		}
		if p := buildLookParam(roles, opts, "EyeLookY_"+sfx, "eyeLookY", "transform.t.y", 0.75); p != nil {
			plan.Parameters = append(plan.Parameters, *p)
		}
		if pupilID, ok := roles[RolePupil]; ok {
			plan.Parameters = append(plan.Parameters, EyeParamSpec{
				Name:           "PupilScale_" + sfx,
				Keys:           []float32{0.0, 0.5, 1.0},
				Default:        0.5,
				TrackingSource: "pupilDilation",
				Channels: []ChannelSpec{
					{
						PartID:          pupilID,
						Property:        "transform.s.x",
						Values:          []float32{0.70, 1.0, 1.35},
						InterpolateMode: "Linear",
					},
					{
						PartID:          pupilID,
						Property:        "transform.s.y",
						Values:          []float32{0.70, 1.0, 1.35},
						InterpolateMode: "Linear",
					},
				},
			})
		}
		if p := buildSmileParam(roles, sfx, tsfx); p != nil {
			plan.Parameters = append(plan.Parameters, *p)
		}

		// Detuned highlight jelly pendulums.
		pendulumDefs := []struct {
			role        EyeRole
			freqOffsetL float64
			freqOffsetR float64
			gain        float64
			outScale    [2]float64
		}{
			{RoleHiMain, -0.5, 0.5, 1.0, [2]float64{2.5, 2.5}},
			{RoleHiSub, 1.0, 1.7, 1.2, [2]float64{3.2, 3.2}},
			{RoleHiCrescent, -1.0, -1.5, 0.9, [2]float64{2.0, 2.0}},
			{RoleIrisGlow, -2.0, -2.4, 0.6, [2]float64{1.8, 1.8}},
		}
		for _, pd := range pendulumDefs {
			partID, ok := roles[pd.role]
			if !ok {
				continue
			}
			part := partByID[partID]
			offset := pd.freqOffsetL
			if side == EyeRight {
				offset = pd.freqOffsetR
			}
			freq := opts.JellyFrequency * (1.0 + offset*opts.HighlightDetune)
			if freq < 0.4 {
				freq = 0.4
			}
			angleDamp := math.Min(1.0, math.Max(0.05, opts.JellyDamping))
			lengthDamp := math.Min(1.0, math.Max(0.05, opts.JellyDamping*1.15))

			plan.Pendulums = append(plan.Pendulums, JellyPendulumSpec{
				ID:            fmt.Sprintf("jelly_%s_%s", pd.role, sfx),
				Name:          fmt.Sprintf("Jelly_%s_%s", pd.role, sfx),
				Side:          side,
				Role:          pd.role,
				ParameterName: fmt.Sprintf("EyeJelly_%s_%s", pd.role, sfx),
				Anchor:        partAnchor(part),
				LengthPx:      partLengthPx(part),
				ModelType:     "SpringPendulum",
				MapMode:       "XY",
				Frequency:     freq,
				AngleDamping:  angleDamp,
				LengthDamping: lengthDamp,
				Gravity:       1.0,
				Gain:          pd.gain,
				OutputScale:   pd.outScale,
			})
		}
	}

	// Shared FX styles for unsided sparkle layers.
	for _, id := range sharedFX[RoleFxSparkle] {
		plan.Styles = append(plan.Styles, StyleSpec{
			PartID:      id,
			BlendMode:   "AddGlow",
			BaseOpacity: 0.90,
		})
	}

	// Emotion toggle parameters.
	fxDefs := []struct {
		role  EyeRole
		param string
		track string
	}{
		{RoleFxTear, "EyeFxTear", "emotionTear"},
		{RoleFxSparkle, "EyeFxSparkle", "emotionSparkle"},
		{RoleFxHeart, "EyeFxHeart", "emotionHeart"},
		{RoleFxStar, "EyeFxStar", "emotionStar"},
		{RoleFxDark, "EyeFxDark", "emotionDark"},
	}
	for _, fx := range fxDefs {
		var channels []ChannelSpec
		seen := make(map[string]bool)
		for _, side := range sidesPresent {
			if id, ok := plan.Sides[side].DetectedRoles[fx.role]; ok && !seen[id] {
				seen[id] = true
				channels = append(channels, ChannelSpec{
					PartID:          id,
					Property:        "opacity",
					Values:          []float32{0.0, 1.0},
					InterpolateMode: "Linear",
				})
			}
		}
		for _, id := range sharedFX[fx.role] {
			if !seen[id] {
				seen[id] = true
				channels = append(channels, ChannelSpec{
					PartID:          id,
					Property:        "opacity",
					Values:          []float32{0.0, 1.0},
					InterpolateMode: "Linear",
				})
			}
		}
		if len(channels) > 0 {
			plan.Parameters = append(plan.Parameters, EyeParamSpec{
				Name:           fx.param,
				Keys:           []float32{0.0, 1.0},
				Default:        0.0,
				TrackingSource: fx.track,
				Channels:       channels,
			})
		}
	}

	// Compute completeness score across detected sides.
	if len(sidesPresent) > 0 && len(recommendedRoles) > 0 {
		totalScore := 0.0
		for _, side := range sidesPresent {
			detected := len(recommendedRoles) - len(plan.Sides[side].MissingRecommended)
			totalScore += float64(detected) / float64(len(recommendedRoles))
		}
		plan.CompletenessScore = clamp01(totalScore / float64(len(sidesPresent)))
	}

	return plan, nil
}

func buildBlinkParam(side EyeSide, roles map[EyeRole]string, hasThreeSeg bool, opts Options, sfx, tsfx string) *EyeParamSpec {
	_ = side
	keys := []float32{0.0, 0.25, 0.5, 0.75, 1.0}
	var channels []ChannelSpec

	waveScaleY := func(lag float64) []float32 {
		vals := make([]float32, len(keys))
		for i, k := range keys {
			var open float64
			if k <= 0 {
				open = 0.0
			} else if k >= 1 {
				open = 1.0
			} else {
				open = clamp01(float64(k) + lag)
			}
			vals[i] = float32(opts.BlinkCloseScaleY + (1.0-opts.BlinkCloseScaleY)*open)
		}
		return vals
	}
	waveShiftY := func(lag, maxDrop float64) []float32 {
		vals := make([]float32, len(keys))
		for i, k := range keys {
			var open float64
			if k <= 0 {
				open = 0.0
			} else if k >= 1 {
				open = 1.0
			} else {
				open = clamp01(float64(k) + lag)
			}
			vals[i] = float32((1.0 - open) * maxDrop)
		}
		return vals
	}

	if hasThreeSeg {
		segs := []struct {
			role EyeRole
			lag  float64
			drop float64
		}{
			{RoleLashUpperInner, 0.0, 6.0},
			{RoleLashUpperMid, opts.WavePhaseLag, 7.5},
			{RoleLashUpperOuter, opts.WavePhaseLag * 2.0, 6.5},
		}
		for _, seg := range segs {
			id := roles[seg.role]
			channels = append(channels,
				ChannelSpec{
					PartID:          id,
					Property:        "transform.s.y",
					Values:          waveScaleY(seg.lag),
					InterpolateMode: "Linear",
				},
				ChannelSpec{
					PartID:          id,
					Property:        "transform.t.y",
					Values:          waveShiftY(seg.lag, seg.drop),
					InterpolateMode: "Linear",
				},
			)
		}
	} else if upperID, ok := roles[RoleLashUpper]; ok {
		channels = append(channels,
			ChannelSpec{
				PartID:          upperID,
				Property:        "transform.s.y",
				Values:          waveScaleY(0.0),
				InterpolateMode: "Linear",
			},
			ChannelSpec{
				PartID:          upperID,
				Property:        "transform.t.y",
				Values:          waveShiftY(0.0, 7.0),
				InterpolateMode: "Linear",
			},
		)
	}

	if scleraID, ok := roles[RoleSclera]; ok {
		channels = append(channels, ChannelSpec{
			PartID:          scleraID,
			Property:        "transform.s.y",
			Values:          waveScaleY(0.0),
			InterpolateMode: "Linear",
		})
	}
	if closedID, ok := roles[RoleClosed]; ok {
		channels = append(channels, ChannelSpec{
			PartID:          closedID,
			Property:        "opacity",
			Values:          []float32{1.0, 0.35, 0.0, 0.0, 0.0},
			InterpolateMode: "Linear",
		})
	}
	for _, r := range []EyeRole{RoleScleraShadow, RoleIrisBase, RoleIrisOuter, RoleIrisGlow, RolePupil, RoleHiMain, RoleHiSub, RoleHiCrescent} {
		if id, ok := roles[r]; ok {
			channels = append(channels, ChannelSpec{
				PartID:          id,
				Property:        "opacity",
				Values:          []float32{0.0, 0.65, 1.0, 1.0, 1.0},
				InterpolateMode: "Linear",
			})
		}
	}

	if len(channels) == 0 {
		return nil
	}
	return &EyeParamSpec{
		Name:           "EyeBlink_" + sfx,
		Keys:           keys,
		Default:        1.0,
		TrackingSource: "eyeBlink" + tsfx,
		Channels:       channels,
	}
}

func buildLookParam(roles map[EyeRole]string, opts Options, name, track, prop string, axisScale float64) *EyeParamSpec {
	irisPx := float32(opts.IrisParallaxPx * axisScale)
	pupilPx := float32(opts.IrisParallaxPx * opts.PupilParallaxScale * axisScale)
	hiPx := float32(opts.IrisParallaxPx * opts.HighlightParallaxScale * axisScale)

	var channels []ChannelSpec
	for _, r := range []EyeRole{RoleIrisBase, RoleIrisOuter, RoleIrisGlow} {
		if id, ok := roles[r]; ok {
			channels = append(channels, ChannelSpec{
				PartID:          id,
				Property:        prop,
				Values:          []float32{-irisPx, 0.0, irisPx},
				InterpolateMode: "Linear",
			})
		}
	}
	if id, ok := roles[RolePupil]; ok {
		channels = append(channels, ChannelSpec{
			PartID:          id,
			Property:        prop,
			Values:          []float32{-pupilPx, 0.0, pupilPx},
			InterpolateMode: "Linear",
		})
	}
	for _, r := range []EyeRole{RoleHiMain, RoleHiSub, RoleHiCrescent} {
		if id, ok := roles[r]; ok {
			channels = append(channels, ChannelSpec{
				PartID:          id,
				Property:        prop,
				Values:          []float32{-hiPx, 0.0, hiPx},
				InterpolateMode: "Linear",
			})
		}
	}

	if len(channels) == 0 {
		return nil
	}
	return &EyeParamSpec{
		Name:           name,
		Keys:           []float32{-1.0, 0.0, 1.0},
		Default:        0.0,
		TrackingSource: track,
		Channels:       channels,
	}
}

func buildSmileParam(roles map[EyeRole]string, sfx, tsfx string) *EyeParamSpec {
	var channels []ChannelSpec
	if id, ok := roles[RoleLashLower]; ok {
		channels = append(channels, ChannelSpec{
			PartID:          id,
			Property:        "transform.t.y",
			Values:          []float32{0.0, -4.0},
			InterpolateMode: "Linear",
		})
	}
	if id, ok := roles[RoleAegyoSal]; ok {
		channels = append(channels,
			ChannelSpec{
				PartID:          id,
				Property:        "opacity",
				Values:          []float32{0.0, 1.0},
				InterpolateMode: "Linear",
			},
			ChannelSpec{
				PartID:          id,
				Property:        "transform.t.y",
				Values:          []float32{2.0, -1.5},
				InterpolateMode: "Linear",
			},
		)
	}
	if id, ok := roles[RoleHappy]; ok {
		channels = append(channels, ChannelSpec{
			PartID:          id,
			Property:        "opacity",
			Values:          []float32{0.0, 1.0},
			InterpolateMode: "Linear",
		})
	}
	if len(channels) == 0 {
		return nil
	}
	return &EyeParamSpec{
		Name:           "EyeSmile_" + sfx,
		Keys:           []float32{0.0, 1.0},
		Default:        0.0,
		TrackingSource: "mouthSmile" + tsfx,
		Channels:       channels,
	}
}
