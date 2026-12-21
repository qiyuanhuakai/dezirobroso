// Package retarget provides pure-Go cross-character 2D motion retargeting,
// proportion-adaptive IK/foot-lock solving, multi-language bone-role
// classification, and a normalized semantic gesture library built on top of
// dezirobroso/internal/skeleton.
package retarget

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"dezirobroso/internal/skeleton"
)

// BoneRole identifies a canonical semantic bone in a 2D humanoid rig.
type BoneRole string

const (
	RoleRoot      BoneRole = "root"
	RolePelvis    BoneRole = "pelvis"
	RoleSpine     BoneRole = "spine"
	RoleChest     BoneRole = "chest"
	RoleNeck      BoneRole = "neck"
	RoleHead      BoneRole = "head"
	RoleShoulderL BoneRole = "shoulder_L"
	RoleShoulderR BoneRole = "shoulder_R"
	RoleUpperArmL BoneRole = "upper_arm_L"
	RoleUpperArmR BoneRole = "upper_arm_R"
	RoleForearmL  BoneRole = "forearm_L"
	RoleForearmR  BoneRole = "forearm_R"
	RoleHandL     BoneRole = "hand_L"
	RoleHandR     BoneRole = "hand_R"
	RoleThighL    BoneRole = "thigh_L"
	RoleThighR    BoneRole = "thigh_R"
	RoleShinL     BoneRole = "shin_L"
	RoleShinR     BoneRole = "shin_R"
	RoleFootL     BoneRole = "foot_L"
	RoleFootR     BoneRole = "foot_R"
	RoleUnknown   BoneRole = "unknown"
)

// AllBoneRoles lists all canonical semantic bone roles in deterministic order.
var AllBoneRoles = []BoneRole{
	RoleRoot,
	RolePelvis,
	RoleSpine,
	RoleChest,
	RoleNeck,
	RoleHead,
	RoleShoulderL, RoleShoulderR,
	RoleUpperArmL, RoleUpperArmR,
	RoleForearmL, RoleForearmR,
	RoleHandL, RoleHandR,
	RoleThighL, RoleThighR,
	RoleShinL, RoleShinR,
	RoleFootL, RoleFootR,
}

// IsKnown reports whether r is one of the 20 canonical humanoid bone roles.
func (r BoneRole) IsKnown() bool {
	return slices.Contains(AllBoneRoles, r)
}

// IsValid reports whether r is a known canonical role or RoleUnknown.
func (r BoneRole) IsValid() bool {
	return r == RoleUnknown || r.IsKnown()
}

// IsPaired reports whether r is a left/right limb role.
func (r BoneRole) IsPaired() bool {
	switch r {
	case RoleShoulderL, RoleShoulderR,
		RoleUpperArmL, RoleUpperArmR,
		RoleForearmL, RoleForearmR,
		RoleHandL, RoleHandR,
		RoleThighL, RoleThighR,
		RoleShinL, RoleShinR,
		RoleFootL, RoleFootR:
		return true
	}
	return false
}

// Side returns "L", "R", or "" for unpaired roles.
func (r BoneRole) Side() string {
	s := string(r)
	if strings.HasSuffix(s, "_L") {
		return "L"
	}
	if strings.HasSuffix(s, "_R") {
		return "R"
	}
	return ""
}

// ScaleBasis selects which target-skeleton proportion metric scales an IK
// track's normalized target offsets.
type ScaleBasis string

const (
	ScaleBasisAuto  ScaleBasis = ""
	ScaleBasisTorso ScaleBasis = "torso"
	ScaleBasisArm   ScaleBasis = "arm"
	ScaleBasisArmL  ScaleBasis = "arm_L"
	ScaleBasisArmR  ScaleBasis = "arm_R"
	ScaleBasisLeg   ScaleBasis = "leg"
	ScaleBasisLegL  ScaleBasis = "leg_L"
	ScaleBasisLegR  ScaleBasis = "leg_R"
)

// BoneKeyIR stores one normalized rest-pose-relative bone keyframe in semantic
// Y-up space (+X right, +Y up, +DeltaRotDeg counter-clockwise).
type BoneKeyIR struct {
	Time        float64              `json:"time"`
	DeltaRotDeg float64              `json:"delta_rot_deg,omitempty"`
	NormDX      float64              `json:"norm_dx,omitempty"` // TorsoHeight units
	NormDY      float64              `json:"norm_dy,omitempty"` // TorsoHeight units (+Y = up)
	ScaleX      float64              `json:"scale_x,omitempty"` // 0 treated as 1.0
	ScaleY      float64              `json:"scale_y,omitempty"` // 0 treated as 1.0
	Interp      skeleton.InterpMode  `json:"interp,omitempty"`
	Curve       *skeleton.CubicCurve `json:"curve,omitempty"`
}

// BoneTrackIR stores normalized animation keyframes for one semantic bone role.
type BoneTrackIR struct {
	Role BoneRole    `json:"role"`
	Keys []BoneKeyIR `json:"keys"`
}

// IKKeyIR stores one proportion-normalized IK effector target keyframe relative
// to the track's anchor bone in semantic Y-up space.
type IKKeyIR struct {
	Time         float64              `json:"time"`
	NormX        float64              `json:"norm_x"` // normalized by ScaleBasis
	NormY        float64              `json:"norm_y"` // normalized by ScaleBasis (+Y = up)
	Mix          float64              `json:"mix"`    // [0, 1]
	BendPositive *bool                `json:"bend_positive,omitempty"`
	Interp       skeleton.InterpMode  `json:"interp,omitempty"`
	Curve        *skeleton.CubicCurve `json:"curve,omitempty"`
}

// IKTrackIR stores proportion-normalized IK target keyframes for one semantic
// limb effector (such as hand_L, hand_R, foot_L, foot_R).
type IKTrackIR struct {
	Name         string     `json:"name,omitempty"`
	EffectorRole BoneRole   `json:"effector_role"`
	AnchorRole   BoneRole   `json:"anchor_role,omitempty"` // defaults from EffectorRole
	ScaleBasis   ScaleBasis `json:"scale_basis,omitempty"` // defaults from EffectorRole
	BendPositive *bool      `json:"bend_positive,omitempty"`
	Keys         []IKKeyIR  `json:"keys"`
}

// FootLockInterval declares a time range during which FootRole must stay
// planted on the target skeleton's GroundY plane.
type FootLockInterval struct {
	FootRole  BoneRole `json:"foot_role"`
	StartTime float64  `json:"start_time"`
	EndTime   float64  `json:"end_time"`
	BlendIn   float64  `json:"blend_in,omitempty"`
	BlendOut  float64  `json:"blend_out,omitempty"`
}

// ParamKeyIR stores one scalar semantic expression/parameter keyframe (for
// tracks such as Head::Yaw, Eye::BlinkL, Mouth::Open, Body::Breath).
type ParamKeyIR struct {
	Time   float64              `json:"time"`
	Value  float64              `json:"value"`
	Interp skeleton.InterpMode  `json:"interp,omitempty"`
	Curve  *skeleton.CubicCurve `json:"curve,omitempty"`
}

// MotionClipIR is a skeleton-independent, proportion-normalized semantic
// animation clip ready to retarget onto any 2D humanoid rig.
type MotionClipIR struct {
	Name        string                  `json:"name"`
	Duration    float64                 `json:"duration"`
	Loop        bool                    `json:"loop,omitempty"`
	BoneTracks  []BoneTrackIR           `json:"bone_tracks,omitempty"`
	IKTracks    []IKTrackIR             `json:"ik_tracks,omitempty"`
	FootLocks   []FootLockInterval      `json:"foot_locks,omitempty"`
	ParamTracks map[string][]ParamKeyIR `json:"param_tracks,omitempty"`
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

// Validate checks structural and numeric validity of the MotionClipIR.
func (c *MotionClipIR) Validate() error {
	if c == nil {
		return errors.New("retarget: motion clip IR is nil")
	}
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("retarget: motion clip IR name is empty")
	}
	if !isFinite(c.Duration) || c.Duration < 0 {
		return fmt.Errorf("retarget: clip %q has invalid duration %g", c.Name, c.Duration)
	}
	for ti, bt := range c.BoneTracks {
		if !bt.Role.IsKnown() {
			return fmt.Errorf("retarget: clip %q bone track %d has unknown role %q", c.Name, ti, bt.Role)
		}
		for ki, k := range bt.Keys {
			if !isFinite(k.Time) || k.Time < 0 ||
				!isFinite(k.DeltaRotDeg) || !isFinite(k.NormDX) || !isFinite(k.NormDY) ||
				!isFinite(k.ScaleX) || !isFinite(k.ScaleY) {
				return fmt.Errorf("retarget: clip %q bone track %q key %d has non-finite or negative time", c.Name, bt.Role, ki)
			}
		}
	}
	for ti, it := range c.IKTracks {
		if !it.EffectorRole.IsKnown() {
			return fmt.Errorf("retarget: clip %q ik track %d has unknown effector role %q", c.Name, ti, it.EffectorRole)
		}
		if it.AnchorRole != "" && !it.AnchorRole.IsKnown() {
			return fmt.Errorf("retarget: clip %q ik track %d has unknown anchor role %q", c.Name, ti, it.AnchorRole)
		}
		for ki, k := range it.Keys {
			if !isFinite(k.Time) || k.Time < 0 || !isFinite(k.NormX) || !isFinite(k.NormY) || !isFinite(k.Mix) {
				return fmt.Errorf("retarget: clip %q ik track %q key %d has invalid numeric value", c.Name, it.EffectorRole, ki)
			}
			if k.Mix < 0 || k.Mix > 1 {
				return fmt.Errorf("retarget: clip %q ik track %q key %d mix %g outside [0, 1]", c.Name, it.EffectorRole, ki, k.Mix)
			}
		}
	}
	for fi, fl := range c.FootLocks {
		if fl.FootRole != RoleFootL && fl.FootRole != RoleFootR {
			return fmt.Errorf("retarget: clip %q foot lock %d has invalid foot role %q", c.Name, fi, fl.FootRole)
		}
		if !isFinite(fl.StartTime) || !isFinite(fl.EndTime) || !isFinite(fl.BlendIn) || !isFinite(fl.BlendOut) {
			return fmt.Errorf("retarget: clip %q foot lock %d has non-finite time", c.Name, fi)
		}
		if fl.StartTime < 0 || fl.EndTime < fl.StartTime || fl.BlendIn < 0 || fl.BlendOut < 0 {
			return fmt.Errorf("retarget: clip %q foot lock %d has invalid interval [%g, %g]", c.Name, fi, fl.StartTime, fl.EndTime)
		}
	}
	for pname, keys := range c.ParamTracks {
		if strings.TrimSpace(pname) == "" {
			return fmt.Errorf("retarget: clip %q has empty param track name", c.Name)
		}
		for ki, k := range keys {
			if !isFinite(k.Time) || k.Time < 0 || !isFinite(k.Value) {
				return fmt.Errorf("retarget: clip %q param %q key %d has invalid time or value", c.Name, pname, ki)
			}
		}
	}
	return nil
}

// Clone returns a deep copy of c.
func (c *MotionClipIR) Clone() *MotionClipIR {
	if c == nil {
		return nil
	}
	out := &MotionClipIR{
		Name:     c.Name,
		Duration: c.Duration,
		Loop:     c.Loop,
	}
	if len(c.BoneTracks) > 0 {
		out.BoneTracks = make([]BoneTrackIR, len(c.BoneTracks))
		for i, bt := range c.BoneTracks {
			keys := make([]BoneKeyIR, len(bt.Keys))
			for j, k := range bt.Keys {
				k.Curve = cloneCurve(k.Curve)
				keys[j] = k
			}
			out.BoneTracks[i] = BoneTrackIR{Role: bt.Role, Keys: keys}
		}
	}
	if len(c.IKTracks) > 0 {
		out.IKTracks = make([]IKTrackIR, len(c.IKTracks))
		for i, it := range c.IKTracks {
			keys := make([]IKKeyIR, len(it.Keys))
			for j, k := range it.Keys {
				k.BendPositive = cloneBoolPtr(k.BendPositive)
				k.Curve = cloneCurve(k.Curve)
				keys[j] = k
			}
			out.IKTracks[i] = IKTrackIR{
				Name:         it.Name,
				EffectorRole: it.EffectorRole,
				AnchorRole:   it.AnchorRole,
				ScaleBasis:   it.ScaleBasis,
				BendPositive: cloneBoolPtr(it.BendPositive),
				Keys:         keys,
			}
		}
	}
	if len(c.FootLocks) > 0 {
		out.FootLocks = append([]FootLockInterval(nil), c.FootLocks...)
	}
	if len(c.ParamTracks) > 0 {
		out.ParamTracks = make(map[string][]ParamKeyIR, len(c.ParamTracks))
		for name, keys := range c.ParamTracks {
			cp := make([]ParamKeyIR, len(keys))
			for j, k := range keys {
				k.Curve = cloneCurve(k.Curve)
				cp[j] = k
			}
			out.ParamTracks[name] = cp
		}
	}
	return out
}

func cloneCurve(c *skeleton.CubicCurve) *skeleton.CubicCurve {
	if c == nil {
		return nil
	}
	cp := *c
	return &cp
}

func cloneBoolPtr(b *bool) *bool {
	if b == nil {
		return nil
	}
	v := *b
	return &v
}

// ---------------------------------------------------------------------------
// Multi-language EN / ZH / JA / Live2D / Spine Bone Role Classifier
// ---------------------------------------------------------------------------

type sideKind uint8

const (
	sideNone sideKind = iota
	sideLeft
	sideRight
)

// ClassifyBoneRole deterministically maps a bone name in English, Simplified or
// Traditional Chinese, Japanese, Live2D, Spine, Mixamo, or Biped conventions to
// its canonical BoneRole. Explicit overrides take precedence.
func ClassifyBoneRole(boneName string, overrides map[string]BoneRole) BoneRole {
	if len(overrides) > 0 {
		if r, ok := overrides[boneName]; ok && r.IsValid() {
			return r
		}
		trimmed := strings.TrimSpace(boneName)
		lower := strings.ToLower(trimmed)
		keys := make([]string, 0, len(overrides))
		for k := range overrides {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if strings.ToLower(strings.TrimSpace(k)) == lower {
				if r := overrides[k]; r.IsValid() {
					return r
				}
			}
		}
	}

	raw := strings.TrimSpace(boneName)
	if raw == "" {
		return RoleUnknown
	}
	lower := strings.ToLower(raw)
	tokens := tokenizeBoneName(raw)
	side := detectBoneSide(raw, tokens)

	// 1. Check paired limb roles first (specific segments before generic ones).
	if side != sideNone {
		// Shoulder / clavicle.
		if hasAnyToken(tokens, "shoulder", "clavicle", "collar", "collarbone") ||
			containsAnySubstr(lower, "shoulder", "clavicle", "collarbone", "肩", "锁骨", "鎖骨", "かた", "ショルダー", "クラビクル") {
			return pairRole(RoleShoulderL, RoleShoulderR, side)
		}

		// Hand / wrist (check before arm/腕 because 手腕 contains 腕).
		if hasAnyToken(tokens, "hand", "wrist", "palm", "fist", "glove") ||
			containsAnySubstr(lower, "手首", "手掌", "手腕", "手", "てくび", "ハンド", "リスト") {
			return pairRole(RoleHandL, RoleHandR, side)
		}

		// Forearm / lower arm / elbow (check before upper arm / generic arm).
		if hasAnyToken(tokens, "forearm", "lowerarm", "elbow", "ulna", "radius") ||
			hasTokenPair(tokens, "lower", "arm") ||
			hasTokenPair(tokens, "arm", "lower") ||
			hasTokenPair(tokens, "fore", "arm") ||
			hasTokenPair(tokens, "arm", "2") ||
			hasAnyToken(tokens, "arm2") ||
			containsAnySubstr(lower, "forearm", "lower_arm", "lowerarm", "前臂", "小臂", "下臂", "前腕", "ぜんわん", "下腕", "肘", "ひじ", "ヒジ", "フォアアーム") {
			return pairRole(RoleForearmL, RoleForearmR, side)
		}

		// Upper arm / bicep / generic arm.
		if hasAnyToken(tokens, "upperarm", "bicep", "humerus", "arm", "arm1") ||
			hasTokenPair(tokens, "upper", "arm") ||
			hasTokenPair(tokens, "arm", "upper") ||
			hasTokenPair(tokens, "arm", "1") ||
			containsAnySubstr(lower, "upper_arm", "upperarm", "上臂", "大臂", "上腕", "じょうわん", "腕", "うで", "アーム") {
			return pairRole(RoleUpperArmL, RoleUpperArmR, side)
		}

		// Thigh / upper leg (check before foot/leg).
		if hasAnyToken(tokens, "thigh", "upperleg", "upleg", "femur", "leg1") ||
			hasTokenPair(tokens, "upper", "leg") ||
			hasTokenPair(tokens, "leg", "upper") ||
			hasTokenPair(tokens, "up", "leg") ||
			hasTokenPair(tokens, "leg", "1") ||
			containsAnySubstr(lower, "thigh", "upper_leg", "upperleg", "upleg", "大腿", "上腿", "太もも", "太腿", "ふともも", "もも", "モモ", "サイ") {
			return pairRole(RoleThighL, RoleThighR, side)
		}

		// Shin / calf / lower leg / knee (check before foot/leg).
		if hasAnyToken(tokens, "shin", "calf", "lowerleg", "knee", "tibia", "leg2") ||
			hasTokenPair(tokens, "lower", "leg") ||
			hasTokenPair(tokens, "leg", "lower") ||
			hasTokenPair(tokens, "leg", "2") ||
			containsAnySubstr(lower, "shin", "calf", "lower_leg", "lowerleg", "小腿", "下腿", "膝", "すね", "スネ", "ふくらはぎ", "ひざ", "ヒザ", "シン", "カーフ") {
			return pairRole(RoleShinL, RoleShinR, side)
		}

		// Foot / ankle / toe / shoe.
		if hasAnyToken(tokens, "foot", "feet", "ankle", "toe", "shoe", "boot", "heel", "sole") ||
			containsAnySubstr(lower, "foot", "ankle", "脚踝", "腳踝", "足首", "脚", "腳", "足", "あしくび", "あし", "くつ", "フット", "アンクル") {
			return pairRole(RoleFootL, RoleFootR, side)
		}

		// Generic "leg" / "腿" fallback -> thigh.
		if hasAnyToken(tokens, "leg") || containsAnySubstr(lower, "腿") {
			return pairRole(RoleThighL, RoleThighR, side)
		}
	}

	// 2. Central / axial roles (most specific first).

	// Head.
	if hasAnyToken(tokens, "head", "skull", "cranium", "face") ||
		containsAnySubstr(lower, "头部", "頭部", "头", "頭", "顔", "脸", "臉", "あたま", "かお", "ヘッド") {
		return RoleHead
	}

	// Neck.
	if hasAnyToken(tokens, "neck", "cervical") ||
		containsAnySubstr(lower, "颈部", "頸部", "颈", "頸", "脖子", "首", "くび", "ネック") {
		return RoleNeck
	}

	// Chest / upper spine (check before generic spine).
	if hasAnyToken(tokens, "chest", "thorax", "ribcage", "upperbody", "uppertorso", "spine2", "spine3", "breast") ||
		hasTokenPair(tokens, "upper", "body") ||
		hasTokenPair(tokens, "upper", "torso") ||
		hasTokenPair(tokens, "upper", "spine") ||
		hasTokenPair(tokens, "spine", "2") ||
		containsAnySubstr(lower, "chest", "胸部", "上胸", "上半身", "胸", "むね", "チェスト") {
		return RoleChest
	}

	// Pelvis / hips / waist (check before root so hip_root/waist_center land on pelvis).
	if hasAnyToken(tokens, "pelvis", "hips", "hip", "waist", "cog") ||
		containsAnySubstr(lower, "pelvis", "骨盆", "盆骨", "骨盤", "こつばん", "胯部", "胯", "臀", "下半身", "腰", "こし", "ヒップ") {
		return RolePelvis
	}

	// Spine / torso / trunk.
	if hasAnyToken(tokens, "spine", "spine1", "torso", "abdomen", "belly", "body", "trunk") ||
		hasTokenPair(tokens, "spine", "1") ||
		containsAnySubstr(lower, "spine", "torso", "脊柱", "脊椎", "躯干", "軀幹", "胴体", "胴部", "胴", "背骨", "せぼね", "体干", "腹部", "お腹", "ボディ") {
		return RoleSpine
	}

	// Root / master / origin.
	if hasAnyToken(tokens, "root", "master", "origin", "base", "center") ||
		containsAnySubstr(lower, "全ての親", "根节点", "根節點", "根骨", "根", "ルート", "センター") {
		return RoleRoot
	}

	return RoleUnknown
}

func pairRole(left, right BoneRole, side sideKind) BoneRole {
	if side == sideRight {
		return right
	}
	return left
}

// tokenizeBoneName splits ASCII words along delimiters and CamelCase boundaries
// (e.g. "mixamorig:LeftForeArm" -> ["mixamorig", "left", "fore", "arm"],
// "UpperArmL" -> ["upper", "arm", "l"], "leg_2_R" -> ["leg", "2", "r"]).
func tokenizeBoneName(name string) []string {
	var tokens []string
	var cur []rune
	runes := []rune(name)

	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}

	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if r > 127 {
			// Non-ASCII (CJK/Kana): flush ASCII word and skip (handled via substring checks).
			flush()
			continue
		}
		if len(cur) > 0 {
			prev := cur[len(cur)-1]
			// Split on lower->upper transition ("upperArm" -> "upper", "Arm"; "ArmL" -> "Arm", "L").
			if unicode.IsLower(prev) && unicode.IsUpper(r) {
				flush()
			} else if unicode.IsUpper(prev) && unicode.IsUpper(r) && i+1 < len(runes) && unicode.IsLower(runes[i+1]) {
				// Split acronym before next Capitalized word ("IKHand" -> "IK", "Hand").
				flush()
			} else if unicode.IsLetter(prev) && unicode.IsDigit(r) {
				// Keep short prefixes like "arm1", "spine2", "bip01" intact?
				// Splitting letter->digit lets "spine2" become ["spine","2"] AND we also keep joined form!
				flush()
			} else if unicode.IsDigit(prev) && unicode.IsLetter(r) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return tokens
}

func detectBoneSide(raw string, tokens []string) sideKind {
	// CJK / Kana side markers first.
	hasLeftCJK := strings.Contains(raw, "左") || strings.Contains(raw, "ひだり") || strings.Contains(raw, "ヒダリ")
	hasRightCJK := strings.Contains(raw, "右") || strings.Contains(raw, "みぎ") || strings.Contains(raw, "ミギ")
	if hasLeftCJK && !hasRightCJK {
		return sideLeft
	}
	if hasRightCJK && !hasLeftCJK {
		return sideRight
	}

	// Token-level side indicators (never substring-matched inside unrelated words).
	var foundLeft, foundRight bool
	for _, tok := range tokens {
		switch tok {
		case "l", "left", "lt":
			foundLeft = true
		case "r", "right", "rt":
			foundRight = true
		}
	}
	if foundLeft && !foundRight {
		return sideLeft
	}
	if foundRight && !foundLeft {
		return sideRight
	}
	return sideNone
}

func hasAnyToken(tokens []string, candidates ...string) bool {
	for _, tok := range tokens {
		for _, c := range candidates {
			if tok == c {
				return true
			}
		}
	}
	return false
}

func hasTokenPair(tokens []string, a, b string) bool {
	hasA, hasB := false, false
	for _, tok := range tokens {
		if tok == a {
			hasA = true
		}
		if tok == b {
			hasB = true
		}
	}
	return hasA && hasB
}

func containsAnySubstr(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
