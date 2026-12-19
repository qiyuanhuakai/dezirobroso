// Package autorig implements an iki-style deterministic Inochi2D auto-rigger,
// multi-language layer role classifier, pixel geometry health analyzer, and
// alpha-contour constrained Delaunay triangulation (CDT) auto-mesher.
package autorig

import (
	"slices"
	"strings"
	"unicode"
)

// Role identifies the canonical semantic anatomy role of a character layer.
type Role string

const (
	RoleFace      Role = "face"
	RoleEyeL      Role = "eye_L"
	RoleEyeR      Role = "eye_R"
	RoleIrisL     Role = "iris_L"
	RoleIrisR     Role = "iris_R"
	RoleLashL     Role = "lash_L"
	RoleLashR     Role = "lash_R"
	RoleBrowL     Role = "brow_L"
	RoleBrowR     Role = "brow_R"
	RoleMouth     Role = "mouth"
	RoleNose      Role = "nose"
	RoleBlush     Role = "blush"
	RoleHairFront Role = "hair_front"
	RoleHairSideL Role = "hair_side_L"
	RoleHairSideR Role = "hair_side_R"
	RoleHairBack  Role = "hair_back"
	RoleNeck      Role = "neck"
	RoleTorso     Role = "torso"
	RoleArmL      Role = "arm_L"
	RoleArmR      Role = "arm_R"
	RoleAccessory Role = "accessory"
	RoleUnknown   Role = "unknown"
)

// AllRoles lists every canonical role in deterministic order.
var AllRoles = []Role{
	RoleFace,
	RoleEyeL, RoleEyeR,
	RoleIrisL, RoleIrisR,
	RoleLashL, RoleLashR,
	RoleBrowL, RoleBrowR,
	RoleMouth, RoleNose, RoleBlush,
	RoleHairFront, RoleHairSideL, RoleHairSideR, RoleHairBack,
	RoleNeck, RoleTorso, RoleArmL, RoleArmR,
	RoleAccessory, RoleUnknown,
}

// RequiredRoles lists the minimal anatomy roles expected for a standard character rig.
var RequiredRoles = []Role{
	RoleFace,
	RoleEyeL,
	RoleEyeR,
	RoleMouth,
}

// IsValid reports whether r is one of the canonical Role constants.
func (r Role) IsValid() bool {
	return slices.Contains(AllRoles, r)
}

// IsPhysicsDriven reports whether the role should receive secondary pendulum physics.
func (r Role) IsPhysicsDriven() bool {
	switch r {
	case RoleHairFront, RoleHairSideL, RoleHairSideR, RoleHairBack, RoleAccessory:
		return true
	}
	return false
}

// IsPaired reports whether the role has a Left/Right sibling.
func (r Role) IsPaired() bool {
	switch r {
	case RoleEyeL, RoleEyeR, RoleIrisL, RoleIrisR, RoleLashL, RoleLashR,
		RoleBrowL, RoleBrowR, RoleHairSideL, RoleHairSideR, RoleArmL, RoleArmR:
		return true
	}
	return false
}

// PairWithSide returns the L or R variant of a paired role (or r unchanged if unpaired).
func (r Role) PairWithSide(right bool) Role {
	switch r {
	case RoleEyeL, RoleEyeR:
		if right {
			return RoleEyeR
		}
		return RoleEyeL
	case RoleIrisL, RoleIrisR:
		if right {
			return RoleIrisR
		}
		return RoleIrisL
	case RoleLashL, RoleLashR:
		if right {
			return RoleLashR
		}
		return RoleLashL
	case RoleBrowL, RoleBrowR:
		if right {
			return RoleBrowR
		}
		return RoleBrowL
	case RoleHairSideL, RoleHairSideR:
		if right {
			return RoleHairSideR
		}
		return RoleHairSideL
	case RoleArmL, RoleArmR:
		if right {
			return RoleArmR
		}
		return RoleArmL
	}
	return r
}

type sideKind int

const (
	sideNone sideKind = iota
	sideLeft
	sideRight
)

type classifyResult struct {
	role         Role
	sideExplicit bool
	overridden   bool
}

// ClassifyLayer deterministically classifies a layer into a canonical Role using
// explicit overrides, multi-language matching (iki English, Live2D naming,
// Simplified/Traditional Chinese, and Japanese), and optional enclosing groupPath context.
func ClassifyLayer(name string, groupPath []string, overrides map[string]Role) Role {
	return classifyLayerDetail("", name, groupPath, overrides).role
}

func classifyLayerDetail(id, name string, groupPath []string, overrides map[string]Role) classifyResult {
	if len(overrides) > 0 {
		if id != "" {
			if r, ok := overrides[id]; ok && r.IsValid() {
				return classifyResult{role: r, sideExplicit: true, overridden: true}
			}
		}
		if r, ok := overrides[name]; ok && r.IsValid() {
			return classifyResult{role: r, sideExplicit: true, overridden: true}
		}
		trimmed := strings.TrimSpace(name)
		lower := strings.ToLower(trimmed)
		keys := make([]string, 0, len(overrides))
		for k := range overrides {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			v := overrides[k]
			if strings.ToLower(strings.TrimSpace(k)) == lower && v.IsValid() {
				return classifyResult{role: v, sideExplicit: true, overridden: true}
			}
		}
	}

	nameTokens := tokenizeName(name)
	groupTokens := make([]string, 0, len(groupPath)*2)
	for _, g := range groupPath {
		groupTokens = append(groupTokens, tokenizeName(g)...)
	}

	// Detect side from layer name first, then enclosing group path.
	side := detectSide(name, nameTokens)
	if side == sideNone {
		for i := len(groupPath) - 1; i >= 0; i-- {
			if s := detectSide(groupPath[i], tokenizeName(groupPath[i])); s != sideNone {
				side = s
				break
			}
		}
	}

	role := matchSemanticRole(name, nameTokens, groupPath, groupTokens, side)
	return classifyResult{
		role:         role,
		sideExplicit: side != sideNone,
	}
}

// tokenizeName splits ASCII identifiers on punctuation and camelCase boundaries
// (e.g. "PartEyeBallL" -> ["part", "eye", "ball", "l"], "hair_side_R" -> ["hair", "side", "r"]).
func tokenizeName(s string) []string {
	runes := []rune(s)
	var tokens []string
	var cur []rune
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	for i, r := range runes {
		if r == '_' || r == '-' || r == '.' || r == '/' || r == '\\' || r == ':' || unicode.IsSpace(r) || r == '(' || r == ')' || r == '[' || r == ']' {
			flush()
			continue
		}
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			flush()
			continue
		}
		if len(cur) > 0 && unicode.IsUpper(r) {
			prev := runes[i-1]
			nextIsLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextIsLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return tokens
}

func detectSide(raw string, tokens []string) sideKind {
	// CJK explicit markers
	hasLeftCJK := strings.Contains(raw, "左")
	hasRightCJK := strings.Contains(raw, "右")
	if hasLeftCJK && !hasRightCJK {
		return sideLeft
	}
	if hasRightCJK && !hasLeftCJK {
		return sideRight
	}

	// Token-level markers ("l", "left", "r", "right")
	hasL, hasR := false, false
	for _, tok := range tokens {
		switch tok {
		case "l", "left", "lt":
			hasL = true
		case "r", "right", "rt":
			hasR = true
		}
	}
	if hasL && !hasR {
		return sideLeft
	}
	if hasR && !hasL {
		return sideRight
	}
	return sideNone
}

func hasAnyToken(tokens []string, candidates ...string) bool {
	for _, t := range tokens {
		for _, c := range candidates {
			if t == c {
				return true
			}
		}
	}
	return false
}

func hasAnySubstr(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func pickPaired(leftRole, rightRole Role, side sideKind) Role {
	if side == sideRight {
		return rightRole
	}
	return leftRole
}

func matchSemanticRole(raw string, tokens []string, groupPath []string, groupTokens []string, side sideKind) Role {
	rawLower := strings.ToLower(raw)
	groupRaw := strings.Join(groupPath, "/")

	// 1. Iris / Pupil / Eyeball (check before generic Eye!)
	if hasAnyToken(tokens, "iris", "pupil", "eyeball", "cornea") ||
		(hasAnyToken(tokens, "eye") && hasAnyToken(tokens, "ball", "highlight", "shine", "dot")) ||
		hasAnySubstr(raw, "瞳孔", "瞳", "眼珠", "眼球", "黒目", "黑目", "虹彩") {
		return pickPaired(RoleIrisL, RoleIrisR, side)
	}

	// 2. Eyelash / Eyelid (check before generic Eye!)
	if hasAnyToken(tokens, "lash", "lashes", "eyelash", "eyelashes", "eyelid", "lid", "eyeline") ||
		hasAnySubstr(raw, "睫毛", "眼睫", "眼线", "眼線", "まつげ", "まつ毛", "瞼", "まぶた", "眼皮") {
		return pickPaired(RoleLashL, RoleLashR, side)
	}

	// 3. Eyebrow (check before generic Eye!)
	if hasAnyToken(tokens, "brow", "brows", "eyebrow", "eyebrows") ||
		hasAnySubstr(raw, "眉毛", "眉", "まゆ") {
		return pickPaired(RoleBrowL, RoleBrowR, side)
	}

	// 4. Eye / Sclera
	if hasAnyToken(tokens, "eye", "eyes", "sclera", "eyewhite") ||
		hasAnySubstr(raw, "眼睛", "眼白", "白目", "眼", "目") {
		return pickPaired(RoleEyeL, RoleEyeR, side)
	}

	// 5. Mouth / Lips
	if hasAnyToken(tokens, "mouth", "lip", "lips", "tongue", "teeth", "jaw") ||
		hasAnySubstr(raw, "嘴巴", "嘴", "唇", "口") {
		return RoleMouth
	}

	// 6. Nose
	if hasAnyToken(tokens, "nose", "nostril") ||
		hasAnySubstr(raw, "鼻子", "鼻") {
		return RoleNose
	}

	// 7. Blush / Cheek
	if hasAnyToken(tokens, "blush", "cheek", "cheeks", "flush") ||
		hasAnySubstr(raw, "腮红", "腮紅", "頬紅", "頬", "チーク", "红晕", "紅暈") {
		return RoleBlush
	}

	// 8. Hair (front / side / back)
	isHair := hasAnyToken(tokens, "hair", "bang", "bangs", "fringe", "sidelock", "sidelocks", "twintail", "ponytail", "braid", "lock", "locks") ||
		hasAnySubstr(raw, "前发", "前發", "刘海", "劉海", "前髪", "侧发", "側發", "鬓发", "鬢髮", "横髪", "サイド髪", "后发", "後發", "後髪", "後ろ髪", "头发", "頭髮", "髪")
	if isHair {
		if hasAnyToken(tokens, "front", "bang", "bangs", "fringe", "fore") ||
			hasAnySubstr(raw, "前发", "前發", "刘海", "劉海", "前髪") ||
			hasAnyToken(groupTokens, "front", "bang", "bangs") {
			return RoleHairFront
		}
		if hasAnyToken(tokens, "back", "rear", "behind", "base", "long") ||
			hasAnySubstr(raw, "后发", "後發", "後髪", "後ろ髪") ||
			hasAnyToken(groupTokens, "back", "rear") {
			return RoleHairBack
		}
		if hasAnyToken(tokens, "side", "sidelock", "sidelocks", "lock", "locks", "twin", "twintail", "braid") ||
			hasAnySubstr(raw, "侧发", "側發", "鬓发", "鬢髮", "横髪", "サイド髪") ||
			side != sideNone ||
			hasAnyToken(groupTokens, "side") {
			return pickPaired(RoleHairSideL, RoleHairSideR, side)
		}
		// Generic hair fallback using group hint if available.
		if hasAnySubstr(groupRaw, "前", "刘海") {
			return RoleHairFront
		}
		if hasAnySubstr(groupRaw, "后", "後") {
			return RoleHairBack
		}
		return RoleHairBack
	}

	// 9. Neck
	if hasAnyToken(tokens, "neck", "throat") ||
		hasAnySubstr(raw, "脖子", "颈", "頸", "首") {
		return RoleNeck
	}

	// 10. Arm / Hand / Sleeve
	if hasAnyToken(tokens, "arm", "arms", "hand", "hands", "sleeve", "sleeves", "forearm", "upperarm", "shoulder") ||
		hasAnySubstr(raw, "手臂", "胳膊", "臂", "腕", "手", "袖") {
		return pickPaired(RoleArmL, RoleArmR, side)
	}

	// 11. Accessory (check before Torso so bow/ribbon/hat/ears aren't swallowed by clothes)
	if hasAnyToken(tokens, "accessory", "accessories", "acc", "hat", "cap", "bow", "ribbon", "ear", "ears",
		"tail", "glasses", "wing", "wings", "hairpin", "clip", "horn", "horns", "bell", "halo", "flower", "badge", "ahoge", "choker", "tie") ||
		hasAnySubstr(raw, "饰品", "飾品", "配饰", "配飾", "发饰", "髮飾", "帽", "耳", "眼镜", "眼鏡", "蝴蝶结", "蝴蝶結", "呆毛", "尾巴", "翅膀", "角", "アクセ", "飾り", "リボン") {
		return RoleAccessory
	}

	// 12. Torso / Body / Clothes
	if hasAnyToken(tokens, "torso", "body", "chest", "bust", "clothes", "cloth", "shirt", "dress", "coat", "jacket", "collar", "outfit", "upper", "waist") ||
		hasAnySubstr(raw, "身体", "身體", "躯干", "軀幹", "上身", "胸", "衣服", "服", "体", "胴") {
		return RoleTorso
	}

	// 13. Face / Head
	if hasAnyToken(tokens, "face", "head", "skin", "contour", "basehead") ||
		hasAnySubstr(raw, "脸", "臉", "头", "頭", "顔", "面") {
		return RoleFace
	}

	// 14. Group-path contextual fallback for generic layer names like "Layer 1" inside "Eyes/L" or "Mouth".
	if len(groupPath) > 0 && !strings.Contains(rawLower, "bg") && !strings.Contains(rawLower, "background") {
		if r := matchSemanticRole(groupPath[len(groupPath)-1], groupTokens, nil, nil, side); r != RoleUnknown {
			return r
		}
	}

	return RoleUnknown
}
