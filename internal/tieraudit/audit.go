// Package tieraudit provides a pure-Go commercial Live2D / Inochi2D
// B / A / S / S+ maturity scorecard and actionable gap auditor.
package tieraudit

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"regexp"
	"sort"
	"strings"
)

// TierGrade classifies overall commercial rig maturity.
type TierGrade string

const (
	GradeB     TierGrade = "B"
	GradeA     TierGrade = "A"
	GradeS     TierGrade = "S"
	GradeSPlus TierGrade = "S+"
)

// PartSummary describes a single drawable/part node in a model hierarchy.
type PartSummary struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	ParentName    string  `json:"parent_name,omitempty"`
	Depth         int     `json:"depth"`
	VertexCount   int     `json:"vertex_count"`
	TriangleCount int     `json:"triangle_count"`
	BlendMode     string  `json:"blend_mode,omitempty"`
	MaskCount     int     `json:"mask_count"`
	TextureIndex  int     `json:"texture_index"`
	TextureSHA256 string  `json:"texture_sha256,omitempty"`
	ZSort         float64 `json:"z_sort"`
}

// ModelSnapshot captures structural, asset, and rigging metrics for scoring.
type ModelSnapshot struct {
	Title                 string        `json:"title"`
	Parts                 []PartSummary `json:"parts"`
	ParamNames            []string      `json:"param_names"`
	PhysicsCount          int           `json:"physics_count"`
	AnimationCount        int           `json:"animation_count"`
	RootDirectChildren    int           `json:"root_direct_children"`
	TotalTextureBytes     int           `json:"total_texture_bytes"`
	EstimatedVRAMMB       float64       `json:"estimated_vram_mb"`
	DuplicateTextureCount int           `json:"duplicate_texture_count"`
	HasTurnaroundViews    bool          `json:"has_turnaround_views"`
	HasSkeleton           bool          `json:"has_skeleton"`
}

// CategoryScore holds the evaluation for a single maturity dimension.
type CategoryScore struct {
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Score        float64  `json:"score"`
	Weight       float64  `json:"weight"`
	Status       string   `json:"status"` // "pass" | "warn" | "gap"
	CurrentCount int      `json:"current_count"`
	TargetSPlus  int      `json:"target_s_plus"`
	Summary      string   `json:"summary"`
	Findings     []string `json:"findings,omitempty"`
}

// TierReport is the complete maturity scorecard produced by EvaluateModel.
type TierReport struct {
	Title                 string          `json:"title"`
	OverallScore          float64         `json:"overall_score"`
	Grade                 TierGrade       `json:"grade"`
	TotalParts            int             `json:"total_parts"`
	TotalVertices         int             `json:"total_vertices"`
	TotalTriangles        int             `json:"total_triangles"`
	EstimatedVRAMMB       float64         `json:"estimated_vram_mb"`
	DuplicateTextureCount int             `json:"duplicate_texture_count"`
	RootDirectChildren    int             `json:"root_direct_children"`
	ARKit52Coverage       float64         `json:"arkit52_coverage"`
	VBridgerCoverage      float64         `json:"vbridger_coverage"`
	HandTrackingCoverage  float64         `json:"hand_tracking_coverage"`
	Categories            []CategoryScore `json:"categories"`
	ActionableTodo        []string        `json:"actionable_todo,omitempty"`
}

const (
	inpMagic   = "TRNSRTS\x00"
	texMagic   = "TEX_SECT"
	extMagic   = "EXT_SECT"
	maxJSONLen = 64 << 20
	maxTexNum  = 65536
)

type inpDocument struct {
	Meta struct {
		Name string `json:"name"`
	} `json:"meta"`
	Param []struct {
		Name string `json:"name"`
	} `json:"param"`
	Physics    json.RawMessage `json:"physics"`
	Animations json.RawMessage `json:"animations"`
	Nodes      *inpNode          `json:"nodes"`
}

type inpNode struct {
	UUID      json.RawMessage `json:"uuid"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	ZSort     float64         `json:"zsort"`
	BlendMode string          `json:"blend_mode"`
	Masks     []json.RawMessage `json:"masks"`
	Textures  []int           `json:"textures"`
	Mesh      struct {
		Verts   []float64 `json:"verts"`
		Indices []int     `json:"indices"`
	} `json:"mesh"`
	Children []*inpNode `json:"children"`
}

type texInfo struct {
	sha256 string
	bytes  int
	vramMB float64
}

// SnapshotFromINPBytes parses an Inochi2D .inp binary payload using only the
// Go standard library (TRNSRTS\x00 + uint32BE JSON + optional TEX_SECT/EXT_SECT).
func SnapshotFromINPBytes(data []byte) (ModelSnapshot, error) {
	if len(data) < 12 || string(data[:8]) != inpMagic {
		return ModelSnapshot{}, errors.New("tieraudit: invalid INP signature (expected TRNSRTS\\x00)")
	}
	jsonLen := binary.BigEndian.Uint32(data[8:12])
	if jsonLen == 0 || uint64(jsonLen) > maxJSONLen || 12+uint64(jsonLen) > uint64(len(data)) {
		return ModelSnapshot{}, fmt.Errorf("tieraudit: invalid INP JSON section length %d", jsonLen)
	}
	jsonEnd := 12 + int(jsonLen)

	var doc inpDocument
	if err := json.Unmarshal(data[12:jsonEnd], &doc); err != nil {
		return ModelSnapshot{}, fmt.Errorf("tieraudit: decode INP puppet JSON: %w", err)
	}

	snap := ModelSnapshot{
		Title: strings.TrimSpace(doc.Meta.Name),
	}
	if len(doc.Physics) > 0 {
		var physSlice []json.RawMessage
		if err := json.Unmarshal(doc.Physics, &physSlice); err == nil {
			snap.PhysicsCount = len(physSlice)
		}
	}

	// Count animations (map in standard Inochi2D, tolerate array as well).
	if len(doc.Animations) > 0 {
		var animMap map[string]json.RawMessage
		if err := json.Unmarshal(doc.Animations, &animMap); err == nil {
			snap.AnimationCount = len(animMap)
		} else {
			var animSlice []json.RawMessage
			if err := json.Unmarshal(doc.Animations, &animSlice); err == nil {
				snap.AnimationCount = len(animSlice)
			}
		}
	}

	for _, p := range doc.Param {
		if name := strings.TrimSpace(p.Name); name != "" {
			snap.ParamNames = append(snap.ParamNames, name)
			lower := strings.ToLower(name)
			if strings.Contains(lower, "turnaround::yaw") || strings.Contains(lower, "turnaround_yaw") {
				snap.HasTurnaroundViews = true
			}
		}
	}

	// Optional TEX_SECT parsing.
	var textures []texInfo
	pos := jsonEnd
	if pos+12 <= len(data) && string(data[pos:pos+8]) == texMagic {
		n := int(binary.BigEndian.Uint32(data[pos+8 : pos+12]))
		if n < 0 || n > maxTexNum {
			return ModelSnapshot{}, fmt.Errorf("tieraudit: invalid TEX_SECT count %d", n)
		}
		pos += 12
		seen := make(map[string]bool, n)
		for i := 0; i < n; i++ {
			if pos+5 > len(data) {
				return ModelSnapshot{}, fmt.Errorf("tieraudit: truncated TEX_SECT entry %d", i)
			}
			size := int(binary.BigEndian.Uint32(data[pos : pos+4]))
			// data[pos+4] is encoding byte (PNG/TGA/BC7).
			pos += 5
			if size < 0 || pos+size > len(data) {
				return ModelSnapshot{}, fmt.Errorf("tieraudit: truncated TEX_SECT payload %d", i)
			}
			blob := data[pos : pos+size]
			pos += size

			sum := sha256.Sum256(blob)
			hexHash := hex.EncodeToString(sum[:])
			if seen[hexHash] {
				snap.DuplicateTextureCount++
			} else {
				seen[hexHash] = true
			}

			var vramMB float64
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(blob)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
				vramMB = float64(cfg.Width) * float64(cfg.Height) * 4.0 / (1024.0 * 1024.0)
			} else {
				// Conservative RGBA fallback when texture encoding isn't PNG/JPEG (e.g. TGA/BC7).
				vramMB = float64(len(blob)) * 4.0 / (1024.0 * 1024.0)
			}

			textures = append(textures, texInfo{
				sha256: hexHash,
				bytes:  len(blob),
				vramMB: vramMB,
			})
			snap.TotalTextureBytes += len(blob)
			snap.EstimatedVRAMMB += vramMB
		}
	}

	// Optional EXT_SECT scanning for skeleton extension metadata.
	if pos+12 <= len(data) && string(data[pos:pos+8]) == extMagic {
		extCount := int(binary.BigEndian.Uint32(data[pos+8 : pos+12]))
		pos += 12
		if extCount >= 0 && extCount <= 4096 {
			for i := 0; i < extCount; i++ {
				if pos+4 > len(data) {
					break
				}
				nameLen := int(binary.BigEndian.Uint32(data[pos : pos+4]))
				pos += 4
				if nameLen < 0 || pos+nameLen+4 > len(data) {
					break
				}
				extName := strings.ToLower(string(data[pos : pos+nameLen]))
				pos += nameLen
				payloadLen := int(binary.BigEndian.Uint32(data[pos : pos+4]))
				pos += 4
				if payloadLen < 0 || pos+payloadLen > len(data) {
					break
				}
				pos += payloadLen
				if strings.Contains(extName, "skeleton") {
					snap.HasSkeleton = true
				}
			}
		}
	}

	// Walk node tree.
	if doc.Nodes != nil {
		snap.RootDirectChildren = countRootDirectChildren(doc.Nodes)
		walkINPNode(doc.Nodes, "", 0, textures, &snap)
	}

	return snap, nil
}

func countRootDirectChildren(root *inpNode) int {
	if root == nil {
		return 0
	}
	if strings.EqualFold(strings.TrimSpace(root.Name), "Session Stage") {
		for _, ch := range root.Children {
			if strings.EqualFold(strings.TrimSpace(ch.Name), "Root") {
				return len(ch.Children)
			}
		}
	}
	return len(root.Children)
}

func walkINPNode(node *inpNode, parentName string, depth int, textures []texInfo, snap *ModelSnapshot) {
	if node == nil {
		return
	}
	name := strings.TrimSpace(node.Name)
	lowerName := strings.ToLower(name)
	lowerType := strings.ToLower(strings.TrimSpace(node.Type))

	if strings.Contains(lowerName, "siderightrig") || strings.Contains(lowerName, "sideleftrig") {
		snap.HasTurnaroundViews = true
	}
	if strings.Contains(lowerType, "bone") || strings.Contains(lowerType, "joint") || strings.Contains(lowerType, "skeleton") {
		snap.HasSkeleton = true
	}
	if strings.Contains(lowerType, "simplephysics") || strings.Contains(lowerType, "physics") {
		if lowerType == "simplephysics" {
			snap.PhysicsCount++
		}
	}

	isPart := lowerType == "part" || lowerType == "mask" || len(node.Mesh.Verts) > 0
	if isPart {
		id := strings.Trim(string(node.UUID), `" `)
		texIdx := -1
		texHash := ""
		for _, ti := range node.Textures {
			if ti >= 0 {
				texIdx = ti
				if ti < len(textures) {
					texHash = textures[ti].sha256
				}
				break
			}
		}
		snap.Parts = append(snap.Parts, PartSummary{
			ID:            id,
			Name:          name,
			ParentName:    parentName,
			Depth:         depth,
			VertexCount:   len(node.Mesh.Verts) / 2,
			TriangleCount: len(node.Mesh.Indices) / 3,
			BlendMode:     node.BlendMode,
			MaskCount:     len(node.Masks),
			TextureIndex:  texIdx,
			TextureSHA256: texHash,
			ZSort:         node.ZSort,
		})
	}

	for _, ch := range node.Children {
		walkINPNode(ch, name, depth+1, textures, snap)
	}
}

// EvaluateModel scores a ModelSnapshot across 8 weighted maturity categories.
func EvaluateModel(snap ModelSnapshot) (*TierReport, error) {
	if snap.PhysicsCount < 0 || snap.AnimationCount < 0 || snap.RootDirectChildren < 0 {
		return nil, errors.New("tieraudit: negative count in ModelSnapshot")
	}

	totalVerts := 0
	totalTris := 0
	for _, p := range snap.Parts {
		totalVerts += p.VertexCount
		totalTris += p.TriangleCount
	}

	arkitCov := computeCoverage(snap.ParamNames, arkit52Specs)
	vbridgerCov := computeCoverage(snap.ParamNames, vbridgerSpecs)
	handCov := computeCoverage(snap.ParamNames, handTrackingSpecs)

	categories := []CategoryScore{
		scoreHandsProps(snap, handCov),
		scoreMouthVBridger(snap, vbridgerCov),
		scoreEyesJelly(snap),
		scoreHairLayers(snap),
		scoreFaceVolume(snap),
		scoreBodyLimbsCloth(snap),
		scoreHierarchyDedup(snap),
		scoreTrackingBudget(snap, totalVerts, totalTris, arkitCov, vbridgerCov, handCov),
	}

	var overall float64
	for _, c := range categories {
		overall += c.Score * c.Weight
	}
	overall = clamp(round1(overall), 0, 100)

	grade := GradeB
	switch {
	case overall >= 85:
		grade = GradeSPlus
	case overall >= 70:
		grade = GradeS
	case overall >= 50:
		grade = GradeA
	}

	rep := &TierReport{
		Title:                 snap.Title,
		OverallScore:          overall,
		Grade:                 grade,
		TotalParts:            len(snap.Parts),
		TotalVertices:         totalVerts,
		TotalTriangles:        totalTris,
		EstimatedVRAMMB:       round2(snap.EstimatedVRAMMB),
		DuplicateTextureCount: snap.DuplicateTextureCount,
		RootDirectChildren:    snap.RootDirectChildren,
		ARKit52Coverage:       round3(arkitCov),
		VBridgerCoverage:      round3(vbridgerCov),
		HandTrackingCoverage:  round3(handCov),
		Categories:            categories,
		ActionableTodo:        buildActionableTodo(categories),
	}
	return rep, nil
}

func scoreHandsProps(snap ModelSnapshot, handCov float64) CategoryScore {
	handParts := 0
	fingerParts := 0
	hasSocket := false
	hasIndependentHand := false
	hasPalm := false
	hasProp := false

	for _, p := range snap.Parts {
		n := strings.ToLower(p.Name)
		par := strings.ToLower(p.ParentName)
		if containsAny(n, "handsocket", "hand_socket", "propsocket", "prop_socket") {
			hasSocket = true
		}
		if containsAny(n, "finger", "thumb", "index", "middle", "ring", "pinky", "digit", "knuckle", "手指", "拇指", "食指", "中指", "无名指", "小指") {
			fingerParts++
			handParts++
			continue
		}
		if containsAny(n, "palm", "hand", "wrist", "fist", "手掌", "手部", "手腕", "右手", "左手") && !containsAny(n, "handle", "handbag") {
			handParts++
			if containsAny(n, "palm", "手掌") {
				hasPalm = true
			}
			if containsAny(par, "forearm", "lowerarm", "arm", "wrist", "handrig", "hand_", "小臂", "前臂") {
				hasIndependentHand = true
			}
		}
		if containsAny(n, "prop", "mic", "cup", "phone", "pen", "fan", "book", "weapon", "staff", "wand", "mug", "道具", "麦克风") {
			hasProp = true
		}
	}

	gestureParams := countParamMatches(snap.ParamNames, "curl", "gesture", "grip", "pinch", "spread", "finger", "thumb", "index", "middle", "ring", "pinky", "hand")

	score := 0.0
	if hasIndependentHand {
		score += 22
	} else if handParts > 0 {
		score += 10
	}
	if hasSocket || (hasProp && hasPalm) {
		score += 18
	} else if hasProp {
		score += 8
	}
	score += ratioScore(fingerParts, 10, 30)
	score += ratioScore(gestureParams, 8, 20)
	score += handCov * 10
	score = clamp(round1(score), 0, 100)

	var findings []string
	if !hasIndependentHand {
		findings = append(findings, "缺少挂在前臂下的独立手部节点")
	}
	if fingerParts < 6 {
		findings = append(findings, fmt.Sprintf("手指分段图层不足（当前 %d，S+ 建议 ≥ 10）", fingerParts))
	}
	if !hasSocket {
		findings = append(findings, "缺少 HandSocket / 道具夹层挂点")
	}
	if gestureParams < 6 {
		findings = append(findings, fmt.Sprintf("手势与卷曲参数偏少（当前 %d，S+ 建议 ≥ 8）", gestureParams))
	}

	return CategoryScore{
		ID:           "hands_props",
		Label:        "手部与道具",
		Score:        score,
		Weight:       0.18,
		Status:       statusForScore(score),
		CurrentCount: handParts,
		TargetSPlus:  24,
		Summary:      fmt.Sprintf("手部相关 %d 层（手指分段 %d，手势参数 %d）", handParts, fingerParts, gestureParams),
		Findings:     findings,
	}
}

func scoreMouthVBridger(snap ModelSnapshot, vbridgerCov float64) CategoryScore {
	mouthParts := 0
	hasCavity := false
	hasUpperTeeth := false
	hasLowerTeeth := false
	hasTongue := false
	hasUpperLip := false
	hasLowerLip := false
	hasCheekPuff := false

	for _, p := range snap.Parts {
		n := strings.ToLower(p.Name)
		if !containsAny(n, "mouth", "oral", "cavity", "tooth", "teeth", "tongue", "lip", "cheek_puff", "cheekpuff", "嘴", "口", "牙", "舌", "唇", "腮") {
			continue
		}
		mouthParts++
		if containsAny(n, "cavity", "oral", "inside", "inner_mouth", "mouth_in", "mouth_bg", "口腔", "嘴内") {
			hasCavity = true
		}
		if containsAny(n, "upper_teeth", "teeth_up", "teeth_upper", "top_teeth", "tooth_up", "上牙") {
			hasUpperTeeth = true
		}
		if containsAny(n, "lower_teeth", "teeth_low", "teeth_lower", "bottom_teeth", "tooth_low", "下牙") {
			hasLowerTeeth = true
		}
		if containsAny(n, "tongue", "舌") {
			hasTongue = true
		}
		if containsAny(n, "upper_lip", "lip_up", "lip_upper", "top_lip", "上唇") {
			hasUpperLip = true
		}
		if containsAny(n, "lower_lip", "lip_low", "lip_lower", "bottom_lip", "下唇") {
			hasLowerLip = true
		}
		if containsAny(n, "cheek_puff", "cheekpuff", "puff", "鼓腮") {
			hasCheekPuff = true
		}
	}

	vbParams := countParamMatches(snap.ParamNames, "mouth", "jaw", "tongue", "cheekpuff", "puff", "funnel", "pucker", "lip", "shrug", "sneer", "vbridger", "mouthx", "mouthopen", "mouthform")

	score := 0.0
	if hasCavity {
		score += 14
	}
	if hasUpperTeeth {
		score += 12
	}
	if hasLowerTeeth {
		score += 10
	}
	if hasTongue {
		score += 14
	}
	if hasUpperLip {
		score += 10
	}
	if hasLowerLip {
		score += 10
	}
	if hasCheekPuff || countParamMatches(snap.ParamNames, "cheekpuff", "puff") > 0 {
		score += 6
	}
	score += vbridgerCov * 24
	if mouthParts <= 2 && score > 35 {
		score = 35
	}
	score = clamp(round1(score), 0, 100)

	var findings []string
	if mouthParts <= 2 {
		findings = append(findings, fmt.Sprintf("嘴部图层过于简化（当前 %d 层，S+ 建议 ≥ 8 层）", mouthParts))
	}
	if !hasCavity {
		findings = append(findings, "缺少口腔内腔层")
	}
	if !hasUpperTeeth || !hasLowerTeeth {
		findings = append(findings, "缺少上下牙分层")
	}
	if !hasTongue {
		findings = append(findings, "缺少独立舌头层")
	}
	if !hasUpperLip || !hasLowerLip {
		findings = append(findings, "缺少上下唇分层")
	}
	if vbridgerCov < 0.6 {
		findings = append(findings, fmt.Sprintf("VBridger 参数覆盖偏低（%.0f%%）", vbridgerCov*100))
	}
	_ = vbParams

	return CategoryScore{
		ID:           "mouth_vbridger",
		Label:        "嘴部与 VBridger",
		Score:        score,
		Weight:       0.16,
		Status:       statusForScore(score),
		CurrentCount: mouthParts,
		TargetSPlus:  10,
		Summary:      fmt.Sprintf("嘴部 %d 层，VBridger 覆盖 %.0f%%", mouthParts, vbridgerCov*100),
		Findings:     findings,
	}
}

func scoreEyesJelly(snap ModelSnapshot) CategoryScore {
	eyeParts := 0
	scleraCount := 0
	irisCount := 0
	pupilCount := 0
	highlightCount := 0
	lashSegCount := 0
	lowerLashCount := 0
	doubleLidCount := 0
	aegyoSalCount := 0
	eyeFXCount := 0

	for _, p := range snap.Parts {
		n := strings.ToLower(p.Name)
		if !containsAny(n, "eye", "sclera", "iris", "pupil", "lash", "lid", "aegyo", "eyeball", "tear", "glint", "sparkle", "眼", "瞳", "虹膜", "睫毛", "眼白", "眼皮", "卧蚕") {
			continue
		}
		eyeParts++
		if containsAny(n, "sclera", "eyewhite", "eye_white", "眼白") {
			scleraCount++
		}
		if containsAny(n, "iris", "虹膜") {
			irisCount++
		}
		if containsAny(n, "pupil", "瞳孔") {
			pupilCount++
		}
		if containsAny(n, "highlight", "hl", "glint", "spec", "catchlight", "高光") {
			highlightCount++
		}
		if containsAny(n, "lower_lash", "lash_low", "lowerlash", "bot_lash", "下睫毛") {
			lowerLashCount++
		} else if containsAny(n, "lash", "睫毛") {
			lashSegCount++
		}
		if containsAny(n, "double_lid", "doublelid", "crease", "eyelid", "fold", "双眼皮", "眼睑") {
			doubleLidCount++
		}
		if containsAny(n, "aegyo", "aegyosal", "undereye_bag", "卧蚕") {
			aegyoSalCount++
		}
		if containsAny(n, "fx", "sparkle", "star", "heart", "tear", "glow", "effect", "特效", "泪") {
			eyeFXCount++
		}
	}

	score := 0.0
	if scleraCount >= 2 {
		score += 12
	} else if scleraCount >= 1 {
		score += 6
	}
	score += ratioScore(irisCount, 4, 16)
	score += ratioScore(pupilCount, 2, 10)
	score += ratioScore(highlightCount, 4, 14)
	score += ratioScore(lashSegCount, 6, 20)
	if lowerLashCount >= 2 {
		score += 8
	} else if lowerLashCount >= 1 {
		score += 4
	}
	if doubleLidCount >= 2 {
		score += 8
	} else if doubleLidCount >= 1 {
		score += 4
	}
	if aegyoSalCount >= 1 {
		score += 6
	}
	score += ratioScore(eyeFXCount, 2, 6)
	score = clamp(round1(score), 0, 100)

	var findings []string
	if irisCount < 4 {
		findings = append(findings, fmt.Sprintf("虹膜分层不足（当前 %d，S+ 建议 ≥ 4）", irisCount))
	}
	if highlightCount < 4 {
		findings = append(findings, fmt.Sprintf("眼部高光数量偏少（当前 %d，S+ 建议 ≥ 4）", highlightCount))
	}
	if lashSegCount < 6 {
		findings = append(findings, fmt.Sprintf("上睫毛分段不足（当前 %d，S+ 建议左右各 3 段）", lashSegCount))
	}
	if lowerLashCount == 0 {
		findings = append(findings, "缺少下睫毛")
	}
	if aegyoSalCount == 0 {
		findings = append(findings, "缺少卧蚕 / 眼睑立体层")
	}
	if eyeFXCount == 0 {
		findings = append(findings, "缺少眼神光/泪光/星星等眼部 FX")
	}

	return CategoryScore{
		ID:           "eyes_jelly",
		Label:        "眼部与果冻眼",
		Score:        score,
		Weight:       0.14,
		Status:       statusForScore(score),
		CurrentCount: eyeParts,
		TargetSPlus:  30,
		Summary:      fmt.Sprintf("眼部 %d 层（虹膜 %d / 高光 %d / 睫毛段 %d）", eyeParts, irisCount, highlightCount, lashSegCount),
		Findings:     findings,
	}
}

func scoreHairLayers(snap ModelSnapshot) CategoryScore {
	hairParts := 0
	bangsCount := 0
	angelRingCount := 0
	foreheadShadow := false

	for _, p := range snap.Parts {
		n := strings.ToLower(p.Name)
		if containsAny(n, "forehead_shadow", "hair_shadow", "bang_shadow", "bangs_shadow", "刘海阴影", "额头阴影") {
			foreheadShadow = true
		}
		if !containsAny(n, "hair", "bang", "strand", "ahoge", "ponytail", "twintail", "braid", "sidelock", "angel", "头发", "刘海", "发丝", "马尾", "呆毛", "后发", "前发") {
			continue
		}
		hairParts++
		if containsAny(n, "bang", "fringe", "front_hair", "刘海", "前发") {
			bangsCount++
		}
		if containsAny(n, "angel", "halo", "ring", "highlight", "hl", "天使环", "高光") {
			angelRingCount++
		}
	}

	score := 0.0
	score += ratioScore(hairParts, 45, 42)
	score += ratioScore(bangsCount, 10, 20)
	score += ratioScore(angelRingCount, 3, 10)
	if foreheadShadow {
		score += 10
	}
	score += ratioScore(snap.PhysicsCount, 10, 18)
	score = clamp(round1(score), 0, 100)

	var findings []string
	if hairParts < 25 {
		findings = append(findings, fmt.Sprintf("发丝分层偏少（当前 %d，S+ 建议 ≥ 60）", hairParts))
	}
	if bangsCount < 8 {
		findings = append(findings, fmt.Sprintf("刘海碎发分段不足（当前 %d，S+ 建议 ≥ 12）", bangsCount))
	}
	if angelRingCount < 2 {
		findings = append(findings, "缺少天使环高光层")
	}
	if !foreheadShadow {
		findings = append(findings, "缺少刘海投影 / 额头阴影")
	}
	if snap.PhysicsCount < 6 {
		findings = append(findings, fmt.Sprintf("物理节点偏少（当前 %d，S+ 建议 ≥ 10）", snap.PhysicsCount))
	}

	return CategoryScore{
		ID:           "hair_layers",
		Label:        "头发分层与物理",
		Score:        score,
		Weight:       0.14,
		Status:       statusForScore(score),
		CurrentCount: hairParts,
		TargetSPlus:  60,
		Summary:      fmt.Sprintf("头发 %d 层（刘海 %d，天使环 %d，物理 %d）", hairParts, bangsCount, angelRingCount, snap.PhysicsCount),
		Findings:     findings,
	}
}

func scoreFaceVolume(snap ModelSnapshot) CategoryScore {
	faceParts := 0
	hasBase := false
	sliceCount := 0
	cheekShade := false
	noseShade := false
	neckShade := false

	for _, p := range snap.Parts {
		n := strings.ToLower(p.Name)
		if !containsAny(n, "face", "cheek", "nose", "neck", "jaw", "chin", "blush", "forehead", "skin", "脸", "面部", "面颊", "腮红", "鼻", "颈", "下巴") {
			continue
		}
		faceParts++
		if containsAny(n, "face_base", "facebase", "head_base", "脸部基底", "脸底") || n == "face" {
			hasBase = true
		}
		if containsAny(n, "slice", "volume", "cel", "shade", "shadow", "highlight", "plane", "tone", "阴影", "切片", "高光", "体积") {
			sliceCount++
		}
		if containsAny(n, "cheek", "blush", "面颊", "腮红") {
			cheekShade = true
		}
		if containsAny(n, "nose", "鼻") {
			noseShade = true
		}
		if containsAny(n, "neck", "chin", "jaw", "颈", "下巴") {
			neckShade = true
		}
	}

	score := 0.0
	if hasBase {
		score += 20
	} else if faceParts > 0 {
		score += 10
	}
	score += ratioScore(sliceCount, 8, 35)
	if cheekShade {
		score += 15
	}
	if noseShade {
		score += 15
	}
	if neckShade {
		score += 15
	}
	score = clamp(round1(score), 0, 100)

	var findings []string
	if !hasBase {
		findings = append(findings, "未明确识别脸部基底图层")
	}
	if sliceCount < 4 {
		findings = append(findings, fmt.Sprintf("面部体积/赛璐璐切片不足（当前 %d，S+ 建议 ≥ 8）", sliceCount))
	}
	if !noseShade {
		findings = append(findings, "缺少鼻部立体阴影/高光")
	}
	if !neckShade {
		findings = append(findings, "缺少下颌/颈部投影")
	}

	return CategoryScore{
		ID:           "face_volume",
		Label:        "面部体积与光影",
		Score:        score,
		Weight:       0.08,
		Status:       statusForScore(score),
		CurrentCount: faceParts,
		TargetSPlus:  12,
		Summary:      fmt.Sprintf("面部相关 %d 层（体积切片 %d）", faceParts, sliceCount),
		Findings:     findings,
	}
}

func scoreBodyLimbsCloth(snap ModelSnapshot) CategoryScore {
	bodyParts := 0
	thighCount := 0
	calfCount := 0
	kneeCount := 0
	skirtCount := 0
	collarCount := 0
	liningCount := 0
	shoeCount := 0

	for _, p := range snap.Parts {
		n := strings.ToLower(p.Name)
		if !containsAny(n, "body", "torso", "chest", "waist", "hip", "arm", "thigh", "calf", "shin", "knee", "leg", "skirt", "pleat", "dress", "collar", "lapel", "lining", "sleeve", "cuff", "coat", "jacket", "ribbon", "bow", "shoe", "boot", "sole", "outsole", "heel", "sock", "身体", "大腿", "小腿", "膝", "裙", "领", "内衬", "袖", "鞋", "靴") {
			continue
		}
		bodyParts++
		if containsAny(n, "thigh", "大腿") {
			thighCount++
		}
		if containsAny(n, "calf", "shin", "小腿") {
			calfCount++
		}
		if containsAny(n, "knee", "膝") {
			kneeCount++
		}
		if containsAny(n, "skirt", "pleat", "裙") {
			skirtCount++
		}
		if containsAny(n, "collar", "lapel", "领") {
			collarCount++
		}
		if containsAny(n, "lining", "inner_skirt", "underskirt", "inner_coat", "内衬", "里布") {
			liningCount++
		}
		if containsAny(n, "shoe", "boot", "sole", "outsole", "heel", "鞋", "靴") {
			shoeCount++
		}
	}

	score := 0.0
	score += ratioScore(bodyParts, 35, 22)
	if thighCount >= 2 {
		score += 12
	}
	if calfCount >= 2 {
		score += 12
	}
	if kneeCount >= 2 {
		score += 8
	}
	score += ratioScore(skirtCount, 6, 18)
	if collarCount >= 1 {
		score += 8
	}
	if liningCount >= 1 {
		score += 8
	}
	score += ratioScore(shoeCount, 4, 12)
	score = clamp(round1(score), 0, 100)

	var findings []string
	if thighCount < 2 || calfCount < 2 || kneeCount < 2 {
		findings = append(findings, "腿部缺少大腿/膝盖/小腿独立拆件")
	}
	if skirtCount < 4 {
		findings = append(findings, fmt.Sprintf("裙摆片数偏少（当前 %d，S+ 建议 ≥ 8）", skirtCount))
	}
	if liningCount == 0 {
		findings = append(findings, "缺少服饰内衬/里布层")
	}
	if shoeCount < 2 {
		findings = append(findings, "鞋履/鞋底拆分不足")
	}

	return CategoryScore{
		ID:           "body_limbs_cloth",
		Label:        "躯体四肢与服饰",
		Score:        score,
		Weight:       0.10,
		Status:       statusForScore(score),
		CurrentCount: bodyParts,
		TargetSPlus:  50,
		Summary:      fmt.Sprintf("躯体服饰 %d 层（裙片 %d，鞋履 %d）", bodyParts, skirtCount, shoeCount),
		Findings:     findings,
	}
}

var redundantPrefixRE = regexp.MustCompile(`^(?i)(summer_rear-|summer_front-|winter_rear-|dup_|copy_of_|unused_)`)

func scoreHierarchyDedup(snap ModelSnapshot) CategoryScore {
	redundantCount := 0
	maxDepth := 0
	for _, p := range snap.Parts {
		if p.Depth > maxDepth {
			maxDepth = p.Depth
		}
		if redundantPrefixRE.MatchString(p.Name) {
			redundantCount++
		}
	}

	score := 100.0
	var findings []string

	// Penalize flat Root hierarchies (> 40 direct children).
	if snap.RootDirectChildren > 40 {
		excess := snap.RootDirectChildren - 40
		penalty := clamp(float64(excess)*0.6, 10, 40)
		score -= penalty
		findings = append(findings, fmt.Sprintf("Root 直属子节点过多（当前 %d，建议 ≤ 25 并按部位分组）", snap.RootDirectChildren))
	} else if snap.RootDirectChildren > 25 {
		score -= 10
		findings = append(findings, fmt.Sprintf("Root 直属子节点偏多（当前 %d，建议 ≤ 25）", snap.RootDirectChildren))
	}

	// Penalize duplicate textures.
	if snap.DuplicateTextureCount > 0 {
		penalty := clamp(float64(snap.DuplicateTextureCount)*4.0, 4, 30)
		score -= penalty
		findings = append(findings, fmt.Sprintf("存在 %d 张重复贴图（SHA256 相同），建议合并图集或去重", snap.DuplicateTextureCount))
	}

	// Penalize redundant outfit prefixes.
	if redundantCount > 0 {
		penalty := clamp(float64(redundantCount)*2.5, 4, 25)
		score -= penalty
		findings = append(findings, fmt.Sprintf("检测到 %d 个冗余命名前缀图层（如 Summer_rear-*）", redundantCount))
	}

	// Reward deeper structured grouping gently when root isn't already penalized as flat.
	if maxDepth < 2 && len(snap.Parts) > 20 && snap.RootDirectChildren <= 40 {
		score -= 15
		findings = append(findings, fmt.Sprintf("层级过浅（最大深度 %d），缺少骨架/部位分组", maxDepth))
	}

	score = clamp(round1(score), 0, 100)

	return CategoryScore{
		ID:           "hierarchy_dedup",
		Label:        "层级结构与去重",
		Score:        score,
		Weight:       0.10,
		Status:       statusForScore(score),
		CurrentCount: snap.RootDirectChildren,
		TargetSPlus:  20,
		Summary:      fmt.Sprintf("Root 直属 %d 节点，最大深度 %d，重复贴图 %d，冗余前缀 %d", snap.RootDirectChildren, maxDepth, snap.DuplicateTextureCount, redundantCount),
		Findings:     findings,
	}
}

func scoreTrackingBudget(snap ModelSnapshot, totalVerts, totalTris int, arkitCov, vbridgerCov, handCov float64) CategoryScore {
	trackingScore := (arkitCov*0.45 + vbridgerCov*0.30 + handCov*0.25) * 65.0

	budgetScore := 35.0
	var findings []string

	if arkitCov < 0.7 {
		findings = append(findings, fmt.Sprintf("ARKit52 面捕覆盖率 %.0f%%（S+ 建议 ≥ 85%%）", arkitCov*100))
	}
	if vbridgerCov < 0.6 {
		findings = append(findings, fmt.Sprintf("VBridger 覆盖率 %.0f%%（S+ 建议 ≥ 75%%）", vbridgerCov*100))
	}
	if handCov < 0.5 {
		findings = append(findings, fmt.Sprintf("手部追踪覆盖率 %.0f%%（S+ 建议 ≥ 70%%）", handCov*100))
	}

	// VRAM budget (<= 512MB ideal for live streaming, penalize > 1024MB).
	if snap.EstimatedVRAMMB > 1024 {
		budgetScore -= 15
		findings = append(findings, fmt.Sprintf("预估显存偏高（%.1f MB，建议 ≤ 512 MB）", snap.EstimatedVRAMMB))
	} else if snap.EstimatedVRAMMB > 512 {
		budgetScore -= 7
		findings = append(findings, fmt.Sprintf("预估显存略高（%.1f MB，建议 ≤ 512 MB）", snap.EstimatedVRAMMB))
	}

	// Vertex / triangle budget.
	if totalVerts > 120000 {
		budgetScore -= 10
		findings = append(findings, fmt.Sprintf("顶点数过高（%d，建议 ≤ 80,000）", totalVerts))
	} else if totalVerts > 80000 {
		budgetScore -= 4
	}
	if totalTris > 180000 {
		budgetScore -= 10
		findings = append(findings, fmt.Sprintf("三角形数过高（%d，建议 ≤ 120,000）", totalTris))
	} else if totalTris > 120000 {
		budgetScore -= 4
	}

	// Bonus for turnaround/skeleton readiness.
	if snap.HasTurnaroundViews {
		budgetScore += 3
	}
	if snap.HasSkeleton {
		budgetScore += 3
	}

	score := clamp(round1(trackingScore+clamp(budgetScore, 0, 35)), 0, 100)

	return CategoryScore{
		ID:           "tracking_budget",
		Label:        "面捕追踪与性能预算",
		Score:        score,
		Weight:       0.10,
		Status:       statusForScore(score),
		CurrentCount: len(snap.ParamNames),
		TargetSPlus:  80,
		Summary:      fmt.Sprintf("ARKit %.0f%% / VB %.0f%% / 手追 %.0f%%，顶点 %d / 显存 %.1fMB", arkitCov*100, vbridgerCov*100, handCov*100, totalVerts, snap.EstimatedVRAMMB),
		Findings:     findings,
	}
}

func buildActionableTodo(categories []CategoryScore) []string {
	type weightedGap struct {
		cat CategoryScore
		gap float64
	}
	var items []weightedGap
	for _, c := range categories {
		if c.Score < 85 {
			items = append(items, weightedGap{
				cat: c,
				gap: (100.0 - c.Score) * c.Weight,
			})
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].gap != items[j].gap {
			return items[i].gap > items[j].gap
		}
		return items[i].cat.ID < items[j].cat.ID
	})

	todos := make([]string, 0, len(items))
	for _, it := range items {
		c := it.cat
		if len(c.Findings) > 0 {
			todos = append(todos, fmt.Sprintf("[%s %.1f分] %s", c.Label, c.Score, strings.Join(c.Findings, "；")))
		} else {
			todos = append(todos, fmt.Sprintf("[%s %.1f分] 补齐至 S+ 目标（当前 %d / 目标 %d）", c.Label, c.Score, c.CurrentCount, c.TargetSPlus))
		}
	}
	return todos
}

// RenderMarkdownReport renders a clean Chinese GFM scorecard & checklist.
func RenderMarkdownReport(rep *TierReport) string {
	if rep == nil {
		return ""
	}
	title := rep.Title
	if title == "" {
		title = "未命名模型"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# %s 分级体检报告\n\n", title)

	b.WriteString("## 总览\n\n")
	b.WriteString("| 指标 | 数值 |\n")
	b.WriteString("| --- | --- |\n")
	fmt.Fprintf(&b, "| 综合等级 | **%s** |\n", rep.Grade)
	fmt.Fprintf(&b, "| 综合得分 | **%.1f / 100** |\n", rep.OverallScore)
	fmt.Fprintf(&b, "| 部件总数 | %d |\n", rep.TotalParts)
	fmt.Fprintf(&b, "| 顶点 / 三角形 | %d / %d |\n", rep.TotalVertices, rep.TotalTriangles)
	fmt.Fprintf(&b, "| 预估显存 | %.2f MB |\n", rep.EstimatedVRAMMB)
	fmt.Fprintf(&b, "| 重复贴图数 | %d |\n", rep.DuplicateTextureCount)
	fmt.Fprintf(&b, "| Root 直属子节点 | %d |\n", rep.RootDirectChildren)
	fmt.Fprintf(&b, "| ARKit52 覆盖率 | %.1f%% |\n", rep.ARKit52Coverage*100)
	fmt.Fprintf(&b, "| VBridger 覆盖率 | %.1f%% |\n", rep.VBridgerCoverage*100)
	fmt.Fprintf(&b, "| 手部追踪覆盖率 | %.1f%% |\n\n", rep.HandTrackingCoverage*100)

	b.WriteString("## 八维评分卡\n\n")
	b.WriteString("| 维度 | 权重 | 得分 | 状态 | 当前/S+目标 | 摘要 |\n")
	b.WriteString("| --- | ---: | ---: | :---: | ---: | --- |\n")
	for _, c := range rep.Categories {
		statusBadge := "达标"
		switch c.Status {
		case "warn":
			statusBadge = "待补强"
		case "gap":
			statusBadge = "缺口"
		}
		fmt.Fprintf(&b, "| %s (`%s`) | %.0f%% | %.1f | %s | %d / %d | %s |\n",
			c.Label, c.ID, c.Weight*100, c.Score, statusBadge, c.CurrentCount, c.TargetSPlus, c.Summary)
	}
	b.WriteString("\n")

	b.WriteString("## 优先升级清单\n\n")
	if len(rep.ActionableTodo) == 0 {
		b.WriteString("- [x] 当前已达到 S+ 商业级标准，无高优先级缺口。\n")
	} else {
		for _, item := range rep.ActionableTodo {
			fmt.Fprintf(&b, "- [ ] %s\n", item)
		}
	}
	return b.String()
}

// --- Coverage specs & helpers ---

func normalizeParam(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func computeCoverage(params []string, specs [][]string) float64 {
	if len(specs) == 0 {
		return 0
	}
	norm := make([]string, 0, len(params))
	for _, p := range params {
		if np := normalizeParam(p); np != "" {
			norm = append(norm, np)
		}
	}
	matched := 0
	for _, aliases := range specs {
		found := false
		for _, p := range norm {
			for _, a := range aliases {
				if strings.Contains(p, a) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if found {
			matched++
		}
	}
	return float64(matched) / float64(len(specs))
}

func countParamMatches(params []string, keywords ...string) int {
	count := 0
	for _, p := range params {
		l := strings.ToLower(p)
		if containsAny(l, keywords...) {
			count++
		}
	}
	return count
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func ratioScore(val, target int, maxPts float64) float64 {
	if target <= 0 || val <= 0 {
		return 0
	}
	if val >= target {
		return maxPts
	}
	return (float64(val) / float64(target)) * maxPts
}

func statusForScore(score float64) string {
	switch {
	case score >= 80:
		return "pass"
	case score >= 50:
		return "warn"
	default:
		return "gap"
	}
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

// arkit52Specs maps all 52 ARKit blendshapes to normalized substrings.
var arkit52Specs = [][]string{
	{"eyeblinkleft", "eyeblinkl"}, {"eyelookdownleft", "eyelookdownl"}, {"eyelookinleft", "eyelookinl"},
	{"eyelookoutleft", "eyelookoutl"}, {"eyelookupleft", "eyelookupl"}, {"eyesquintleft", "eyesquintl"},
	{"eyewideleft", "eyewidel"},
	{"eyeblinkright", "eyeblinkr"}, {"eyelookdownright", "eyelookdownr"}, {"eyelookinright", "eyelookinr"},
	{"eyelookoutright", "eyelookoutr"}, {"eyelookupright", "eyelookupr"}, {"eyesquintright", "eyesquintr"},
	{"eyewideright", "eyewider"},
	{"jawforward"}, {"jawleft"}, {"jawright"}, {"jawopen"},
	{"mouthclose"}, {"mouthfunnel"}, {"mouthpucker"}, {"mouthleft"}, {"mouthright"},
	{"mouthsmileleft", "mouthsmilel"}, {"mouthsmileright", "mouthsmiler"},
	{"mouthfrownleft", "mouthfrownl"}, {"mouthfrownright", "mouthfrownr"},
	{"mouthdimpleleft", "mouthdimplel"}, {"mouthdimpleright", "mouthdimpler"},
	{"mouthstretchleft", "mouthstretchl"}, {"mouthstretchright", "mouthstretchr"},
	{"mouthrolllower"}, {"mouthrollupper"}, {"mouthshruglower"}, {"mouthshrugupper"},
	{"mouthpressleft", "mouthpressl"}, {"mouthpressright", "mouthpressr"},
	{"mouthlowerdownleft", "mouthlowerdownl"}, {"mouthlowerdownright", "mouthlowerdownr"},
	{"mouthupperupleft", "mouthupperupl"}, {"mouthupperupright", "mouthupperupr"},
	{"browdownleft", "browdownl"}, {"browdownright", "browdownr"},
	{"browinnerup"}, {"browouterupleft", "browouterupl"}, {"browouterupright", "browouterupr"},
	{"cheekpuff"}, {"cheeksquintleft", "cheeksquintl"}, {"cheeksquintright", "cheeksquintr"},
	{"nosesneerleft", "nosesneerl"}, {"nosesneerright", "nosesneerr"},
	{"tongueout"},
}

var vbridgerSpecs = [][]string{
	{"mouthopen"}, {"mouthform"}, {"mouthx"}, {"mouthy"},
	{"jawopen"}, {"jawforward"},
	{"mouthfunnel"}, {"mouthpucker"}, {"mouthpress"},
	{"mouthshrug"}, {"mouthroll"}, {"cheekpuff"},
	{"tongueout"}, {"tonguex"}, {"tonguey"},
	{"browinnerup"},
}

var handTrackingSpecs = [][]string{
	{"handl", "lefthand"}, {"handr", "righthand"},
	{"wristroll", "wrist"}, {"wristpitch"}, {"wristyaw"},
	{"thumbcurl", "thumb"}, {"indexcurl", "index"},
	{"middlecurl", "middle"}, {"ringcurl", "ring"},
	{"pinkycurl", "pinky"}, {"fingerspread", "spread"},
	{"handgesture", "gesture"}, {"handgrip", "grip"},
	{"handpinch", "pinch"},
}
