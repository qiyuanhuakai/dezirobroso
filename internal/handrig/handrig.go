package handrig

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"dezirobroso/internal/skeleton"
)

type fingerTokenDef struct {
	id     FingerID
	tokens []string
}

var fingerTokens = []fingerTokenDef{
	{id: FingerThumb, tokens: []string{"thumb", "大拇指", "拇指"}},
	{id: FingerIndex, tokens: []string{"index", "forefinger", "食指"}},
	{id: FingerMiddle, tokens: []string{"middle", "中指"}},
	{id: FingerRing, tokens: []string{"ring", "无名指"}},
	{id: FingerPinky, tokens: []string{"pinky", "little", "小拇指", "小指"}},
}

var proxTokens = []string{"proximal", "prox", "base", "root", "seg1", "近端", "近节", "根部"}
var distTokens = []string{"distal", "dist", "tip", "mid", "seg2", "远端", "远节", "指尖", "末节"}
var propTokens = []string{"microphone", "mic", "prop", "wand", "staff", "mug", "cup", "pen", "sword", "item", "麦克风", "话筒", "麦", "道具"}

func containsAny(s string, tokens []string) bool {
	for _, tok := range tokens {
		if strings.Contains(s, tok) {
			return true
		}
	}
	return false
}

func isOppositeSideName(lower string, side Side) bool {
	if side == SideRight {
		if strings.Contains(lower, "left") || strings.Contains(lower, "左") ||
			strings.HasSuffix(lower, "_l") || strings.HasSuffix(lower, "-l") ||
			strings.Contains(lower, "_l_") || strings.Contains(lower, "-l-") {
			return true
		}
	} else if side == SideLeft {
		if strings.Contains(lower, "right") || strings.Contains(lower, "右") ||
			strings.HasSuffix(lower, "_r") || strings.HasSuffix(lower, "-r") ||
			strings.Contains(lower, "_r_") || strings.Contains(lower, "-r-") {
			return true
		}
	}
	return false
}

func matchesSide(p PartInput, side Side) bool {
	if p.Side != "" {
		return p.Side == side
	}
	return !isOppositeSideName(strings.ToLower(p.Name), side)
}

func detectSegment(lower string) string {
	hasProx := containsAny(lower, proxTokens)
	hasDist := containsAny(lower, distTokens)
	if hasDist && !hasProx {
		return "dist"
	}
	if hasProx && !hasDist {
		return "prox"
	}
	if strings.HasSuffix(lower, "_2") || strings.HasSuffix(lower, "-2") || strings.HasSuffix(lower, "2") {
		return "dist"
	}
	if strings.HasSuffix(lower, "_1") || strings.HasSuffix(lower, "-1") || strings.HasSuffix(lower, "1") {
		return "prox"
	}
	return ""
}

// ClassifyHandParts maps EN+CJK hand/finger/prop part names onto semantic roles
// for the requested side. Returned map is semantic role -> PartID.
func ClassifyHandParts(parts []PartInput, side Side) map[string]string {
	if side == "" {
		side = SideRight
	}
	result := make(map[string]string)
	usedIDs := make(map[string]bool)

	assign := func(role, partID string) bool {
		if partID == "" || usedIDs[partID] {
			return false
		}
		if _, exists := result[role]; exists {
			return false
		}
		result[role] = partID
		usedIDs[partID] = true
		return true
	}

	filtered := make([]PartInput, 0, len(parts))
	for _, p := range parts {
		if p.PartID == "" {
			continue
		}
		if matchesSide(p, side) {
			filtered = append(filtered, p)
		}
	}

	// Pass 1: Specific palm sub-roles (palm_back, palm_inner, thenar) and grip_front.
	for _, p := range filtered {
		if usedIDs[p.PartID] {
			continue
		}
		lower := strings.ToLower(p.Name)
		switch {
		case containsAny(lower, []string{"palm_back", "palmback", "back_of_hand", "hand_back", "dorsal", "手背"}):
			assign("palm_back", p.PartID)
		case containsAny(lower, []string{"palm_inner", "palminner", "palm_front", "hand_inner", "手心", "掌心"}):
			assign("palm_inner", p.PartID)
		case containsAny(lower, []string{"thenar", "thumb_pad", "大鱼际", "鱼际"}):
			assign("thenar", p.PartID)
		case containsAny(lower, []string{"grip_front", "front_grip", "front_fingers", "fingers_front", "finger_front", "grip", "握持", "抓握", "前景手指"}):
			assign("grip_front", p.PartID)
		}
	}

	// Pass 2: Fingers with explicit prox/dist segments.
	for _, p := range filtered {
		if usedIDs[p.PartID] {
			continue
		}
		lower := strings.ToLower(p.Name)
		seg := detectSegment(lower)
		if seg == "" {
			continue
		}
		for _, ft := range fingerTokens {
			if containsAny(lower, ft.tokens) {
				role := string(ft.id) + "_" + seg
				assign(role, p.PartID)
				break
			}
		}
	}

	// Pass 3: Fingers without explicit segment token (fill prox first, then dist).
	for _, p := range filtered {
		if usedIDs[p.PartID] {
			continue
		}
		lower := strings.ToLower(p.Name)
		for _, ft := range fingerTokens {
			if containsAny(lower, ft.tokens) {
				if !assign(string(ft.id)+"_prox", p.PartID) {
					assign(string(ft.id)+"_dist", p.PartID)
				}
				break
			}
		}
	}

	// Pass 4: Props (mic/prop/item/etc.).
	for _, p := range filtered {
		if usedIDs[p.PartID] {
			continue
		}
		lower := strings.ToLower(p.Name)
		if containsAny(lower, propTokens) {
			assign("prop", p.PartID)
		}
	}

	// Pass 5: Discrete gesture swaps (Tier A).
	for _, p := range filtered {
		if usedIDs[p.PartID] {
			continue
		}
		lower := strings.ToLower(p.Name)
		switch {
		case containsAny(lower, []string{"hand-wave", "hand_wave", "wave", "挥手"}):
			assign("gesture_wave", p.PartID)
		case containsAny(lower, []string{"fist", "punch", "握拳", "拳头"}):
			assign("gesture_fist", p.PartID)
		case containsAny(lower, []string{"pinch", "比心", "捏"}):
			assign("gesture_pinch", p.PartID)
		case containsAny(lower, []string{"peace", "victory", "v_sign", "剪刀手", "比耶"}):
			assign("gesture_peace", p.PartID)
		case containsAny(lower, []string{"point", "指"}):
			assign("gesture_point", p.PartID)
		case containsAny(lower, []string{"hand_open", "hand-open", "open_hand", "open", "张开"}):
			assign("gesture_open", p.PartID)
		}
	}

	// Pass 6: Palm base and generic "hand" fallback.
	for _, p := range filtered {
		if usedIDs[p.PartID] {
			continue
		}
		lower := strings.ToLower(p.Name)
		if containsAny(lower, []string{"palm", "手掌"}) {
			assign("palm", p.PartID)
		}
	}
	if _, ok := result["palm"]; !ok {
		for _, p := range filtered {
			if usedIDs[p.PartID] {
				continue
			}
			lower := strings.ToLower(p.Name)
			if containsAny(lower, []string{"hand", "手"}) {
				assign("palm", p.PartID)
				break
			}
		}
	}

	return result
}

func partCenter(p PartInput) [2]float64 {
	return [2]float64{
		(p.Bounds[0] + p.Bounds[2]) * 0.5,
		(p.Bounds[1] + p.Bounds[3]) * 0.5,
	}
}

func partAnchor(p PartInput) [2]float64 {
	if p.Pivot[0] != 0 || p.Pivot[1] != 0 {
		return p.Pivot
	}
	return partCenter(p)
}

func partByID(parts []PartInput) map[string]PartInput {
	m := make(map[string]PartInput, len(parts))
	for _, p := range parts {
		if p.PartID != "" {
			m[p.PartID] = p
		}
	}
	return m
}

func appendUnique(dst []string, id string) []string {
	if id == "" {
		return dst
	}
	for _, existing := range dst {
		if existing == id {
			return dst
		}
	}
	return append(dst, id)
}

func fingerBonePrefix(f FingerID) string {
	switch f {
	case FingerThumb:
		return "Thumb"
	case FingerIndex:
		return "Index"
	case FingerMiddle:
		return "Middle"
	case FingerRing:
		return "Ring"
	case FingerPinky:
		return "Pinky"
	default:
		return string(f)
	}
}

func buildBonesTierA(detected map[string]string, partsMap map[string]PartInput) []skeleton.Bone {
	var wristPos [2]float64
	if id, ok := detected["palm"]; ok {
		wristPos = partAnchor(partsMap[id])
	} else if id, ok := detected["palm_back"]; ok {
		wristPos = partAnchor(partsMap[id])
	} else if id, ok := detected["grip_front"]; ok {
		wristPos = partAnchor(partsMap[id])
	}
	return []skeleton.Bone{
		{
			Name:   "Wrist",
			Parent: "",
			X:      wristPos[0],
			Y:      wristPos[1],
			ScaleX: 1,
			ScaleY: 1,
			Length: 0,
		},
	}
}

func buildBonesTierB(detected map[string]string, partsMap map[string]PartInput) []skeleton.Bone {
	var wristPos [2]float64
	switch {
	case detected["palm"] != "":
		wristPos = partAnchor(partsMap[detected["palm"]])
	case detected["palm_back"] != "":
		wristPos = partAnchor(partsMap[detected["palm_back"]])
	case detected["palm_inner"] != "":
		wristPos = partAnchor(partsMap[detected["palm_inner"]])
	case detected["middle_prox"] != "":
		wristPos = partAnchor(partsMap[detected["middle_prox"]])
	}

	bones := make([]skeleton.Bone, 0, 11)
	bones = append(bones, skeleton.Bone{
		Name:   "Wrist",
		Parent: "",
		X:      wristPos[0],
		Y:      wristPos[1],
		ScaleX: 1,
		ScaleY: 1,
		Length: 0,
	})

	for idx, f := range AllFingers {
		prefix := fingerBonePrefix(f)
		rootName := prefix + "Root"
		midName := prefix + "Mid"

		proxPos := [2]float64{wristPos[0] + float64(idx-2)*12, wristPos[1] - 24}
		proxLen := 20.0
		if id, ok := detected[string(f)+"_prox"]; ok {
			p := partsMap[id]
			proxPos = partAnchor(p)
			w := math.Abs(p.Bounds[2] - p.Bounds[0])
			h := math.Abs(p.Bounds[3] - p.Bounds[1])
			proxLen = math.Max(w, h)
		}

		midPos := [2]float64{proxPos[0], proxPos[1] - proxLen}
		midLen := 16.0
		if id, ok := detected[string(f)+"_dist"]; ok {
			p := partsMap[id]
			midPos = partAnchor(p)
			w := math.Abs(p.Bounds[2] - p.Bounds[0])
			h := math.Abs(p.Bounds[3] - p.Bounds[1])
			midLen = math.Max(w, h)
		}

		bones = append(bones,
			skeleton.Bone{
				Name:   rootName,
				Parent: "Wrist",
				X:      proxPos[0] - wristPos[0],
				Y:      proxPos[1] - wristPos[1],
				ScaleX: 1,
				ScaleY: 1,
				Length: proxLen,
			},
			skeleton.Bone{
				Name:   midName,
				Parent: rootName,
				X:      midPos[0] - proxPos[0],
				Y:      midPos[1] - proxPos[1],
				ScaleX: 1,
				ScaleY: 1,
				Length: midLen,
			},
		)
	}

	return bones
}

func computeCapsuleWarnings(detected map[string]string, partsMap map[string]PartInput, minRatio float64) []string {
	var warnings []string
	for _, f := range AllFingers {
		proxID, okP := detected[string(f)+"_prox"]
		distID, okD := detected[string(f)+"_dist"]
		if !okP || !okD {
			continue
		}
		a := partsMap[proxID]
		b := partsMap[distID]

		wA := math.Abs(a.Bounds[2] - a.Bounds[0])
		hA := math.Abs(a.Bounds[3] - a.Bounds[1])
		wB := math.Abs(b.Bounds[2] - b.Bounds[0])
		hB := math.Abs(b.Bounds[3] - b.Bounds[1])
		if wA == 0 || hA == 0 || wB == 0 || hB == 0 {
			continue
		}

		minAX, maxAX := math.Min(a.Bounds[0], a.Bounds[2]), math.Max(a.Bounds[0], a.Bounds[2])
		minAY, maxAY := math.Min(a.Bounds[1], a.Bounds[3]), math.Max(a.Bounds[1], a.Bounds[3])
		minBX, maxBX := math.Min(b.Bounds[0], b.Bounds[2]), math.Max(b.Bounds[0], b.Bounds[2])
		minBY, maxBY := math.Min(b.Bounds[1], b.Bounds[3]), math.Max(b.Bounds[1], b.Bounds[3])

		ovX := math.Max(0, math.Min(maxAX, maxBX)-math.Max(minAX, minBX))
		ovY := math.Max(0, math.Min(maxAY, maxBY)-math.Max(minAY, minBY))

		cA := partCenter(a)
		cB := partCenter(b)
		dX := math.Abs(cB[0] - cA[0])
		dY := math.Abs(cB[1] - cA[1])

		ratio := 0.0
		if ovX > 0 && ovY > 0 {
			if dY >= dX {
				jointDiameter := math.Min(wA, wB)
				ratio = ovY / jointDiameter
			} else {
				jointDiameter := math.Min(hA, hB)
				ratio = ovX / jointDiameter
			}
		}

		if ratio < minRatio {
			warnings = append(warnings, fmt.Sprintf(
				"finger %s segments %s/%s capsule overlap ratio %.2f < minimum %.2f",
				f, proxID, distID, ratio, minRatio,
			))
		}
	}
	return warnings
}

func buildSocket(parts []PartInput, detected map[string]string, partsMap map[string]PartInput, tier string, opts Options) SocketSpec {
	socket := SocketSpec{
		Name:       "HandSocket" + opts.Side.suffix(),
		ParentBone: "Wrist",
		ZSort:      opts.SocketZSort,
	}

	// Anchor priority: prop -> grip_front -> palm -> palm_back -> middle_prox.
	for _, role := range []string{"prop", "grip_front", "palm", "palm_back", "palm_inner", "middle_prox"} {
		if id, ok := detected[role]; ok {
			socket.Anchor = partAnchor(partsMap[id])
			break
		}
	}

	// Back layer parts.
	for _, role := range []string{"palm_back", "palm", "palm_inner", "thenar"} {
		if id, ok := detected[role]; ok {
			socket.BackPartIDs = appendUnique(socket.BackPartIDs, id)
		}
	}

	// Front layer parts.
	if id, ok := detected["grip_front"]; ok {
		socket.FrontPartIDs = appendUnique(socket.FrontPartIDs, id)
	}
	if tier == TierB5Finger {
		for _, f := range AllFingers {
			if id, ok := detected[string(f)+"_prox"]; ok {
				socket.FrontPartIDs = appendUnique(socket.FrontPartIDs, id)
			}
			if id, ok := detected[string(f)+"_dist"]; ok {
				socket.FrontPartIDs = appendUnique(socket.FrontPartIDs, id)
			}
		}
	}

	// Prop parts (primary detected prop plus any other side-matching prop parts).
	if id, ok := detected["prop"]; ok {
		socket.PropPartIDs = appendUnique(socket.PropPartIDs, id)
	}
	for _, p := range parts {
		if p.PartID == "" || !matchesSide(p, opts.Side) {
			continue
		}
		if containsAny(strings.ToLower(p.Name), propTokens) {
			socket.PropPartIDs = appendUnique(socket.PropPartIDs, p.PartID)
		}
	}

	// Strict Inochi2D z-order check (more negative renders closer / in front).
	zOrderOK := opts.PalmBackZSort > opts.SocketZSort &&
		opts.SocketZSort > opts.FrontGripZSort &&
		opts.ThumbFrontZSort <= opts.FrontGripZSort
	socket.SandwichValid = zOrderOK && len(socket.BackPartIDs) > 0 && len(socket.FrontPartIDs) > 0
	return socket
}

func buildParamsTierA(detected map[string]string, socket SocketSpec, opts Options) []ParamBindingSpec {
	suf := opts.Side.suffix()
	tp := opts.Side.trackingPrefix()
	sign := float32(1)
	if opts.Side == SideLeft {
		sign = -1
	}

	var params []ParamBindingSpec

	// HandGrip (Linear).
	gripChannels := make([]ChannelSpec, 0, 4)
	if id, ok := detected["grip_front"]; ok {
		gripChannels = append(gripChannels,
			ChannelSpec{
				PartID:          id,
				Property:        "zSort",
				Values:          []float32{float32(opts.FrontGripZSort), float32(opts.FrontGripZSort)},
				InterpolateMode: interpLinear,
			},
			ChannelSpec{
				PartID:          id,
				Property:        "transform.r.z",
				Values:          []float32{0, float32(opts.MaxCurlDeg*0.25) * sign},
				InterpolateMode: interpLinear,
			},
		)
	}
	if id, ok := detected["palm"]; ok {
		gripChannels = append(gripChannels, ChannelSpec{
			PartID:          id,
			Property:        "zSort",
			Values:          []float32{float32(opts.PalmBackZSort), float32(opts.PalmBackZSort)},
			InterpolateMode: interpLinear,
		})
	}
	if id, ok := detected["palm_back"]; ok {
		gripChannels = append(gripChannels, ChannelSpec{
			PartID:          id,
			Property:        "zSort",
			Values:          []float32{float32(opts.PalmBackZSort), float32(opts.PalmBackZSort)},
			InterpolateMode: interpLinear,
		})
	}
	params = append(params, ParamBindingSpec{
		Name:            "HandGrip" + suf,
		Keys:            []float32{0, 1},
		Default:         0,
		InterpolateMode: interpLinear,
		Channels:        gripChannels,
		TrackingSource:  tp + "grip",
	})

	// HandHoldProp (Linear).
	holdChannels := make([]ChannelSpec, 0, len(socket.PropPartIDs)*2+1)
	for _, propID := range socket.PropPartIDs {
		holdChannels = append(holdChannels,
			ChannelSpec{
				PartID:          propID,
				Property:        "opacity",
				Values:          []float32{0, 1},
				InterpolateMode: interpLinear,
			},
			ChannelSpec{
				PartID:          propID,
				Property:        "zSort",
				Values:          []float32{float32(opts.SocketZSort), float32(opts.SocketZSort)},
				InterpolateMode: interpLinear,
			},
		)
	}
	if id, ok := detected["grip_front"]; ok {
		holdChannels = append(holdChannels, ChannelSpec{
			PartID:          id,
			Property:        "zSort",
			Values:          []float32{float32(opts.FrontGripZSort), float32(opts.FrontGripZSort)},
			InterpolateMode: interpLinear,
		})
	}
	params = append(params, ParamBindingSpec{
		Name:            "HandHoldProp" + suf,
		Keys:            []float32{0, 1},
		Default:         0,
		InterpolateMode: interpLinear,
		Channels:        holdChannels,
		TrackingSource:  tp + "hold_prop",
	})

	// HandGesture (Nearest discrete swap).
	gestureOrder := []string{"palm", "gesture_open", "gesture_fist", "gesture_pinch", "gesture_wave", "gesture_peace", "gesture_point"}
	activeGestures := make([]string, 0, len(gestureOrder))
	seen := make(map[string]bool)
	for _, role := range gestureOrder {
		if id, ok := detected[role]; ok && !seen[id] {
			seen[id] = true
			activeGestures = append(activeGestures, id)
		}
	}
	gestureKeys := make([]float32, 0, len(activeGestures))
	for i := range activeGestures {
		gestureKeys = append(gestureKeys, float32(i))
	}
	if len(gestureKeys) == 0 {
		gestureKeys = []float32{0}
	}
	gestureChannels := make([]ChannelSpec, 0, len(activeGestures))
	for i, partID := range activeGestures {
		vals := make([]float32, len(activeGestures))
		vals[i] = 1
		gestureChannels = append(gestureChannels, ChannelSpec{
			PartID:          partID,
			Property:        "opacity",
			Values:          vals,
			InterpolateMode: interpNearest,
		})
	}
	params = append(params, ParamBindingSpec{
		Name:            "HandGesture" + suf,
		Keys:            gestureKeys,
		Default:         0,
		InterpolateMode: interpNearest,
		Channels:        gestureChannels,
		TrackingSource:  tp + "gesture",
	})

	// Optional dual-face HandFlip (Nearest).
	if opts.IncludeFlip {
		flipChannels := buildFlipChannels(detected)
		params = append(params, ParamBindingSpec{
			Name:            "HandFlip" + suf,
			Keys:            []float32{0, 1},
			Default:         0,
			InterpolateMode: interpNearest,
			Channels:        flipChannels,
			TrackingSource:  tp + "flip",
		})
	}

	return params
}

func buildFlipChannels(detected map[string]string) []ChannelSpec {
	var channels []ChannelSpec
	backID, hasBack := detected["palm_back"]
	innerID, hasInner := detected["palm_inner"]
	palmID, hasPalm := detected["palm"]

	switch {
	case hasBack && hasInner:
		channels = append(channels,
			ChannelSpec{PartID: innerID, Property: "opacity", Values: []float32{1, 0}, InterpolateMode: interpNearest},
			ChannelSpec{PartID: backID, Property: "opacity", Values: []float32{0, 1}, InterpolateMode: interpNearest},
		)
	case hasBack && hasPalm:
		channels = append(channels,
			ChannelSpec{PartID: palmID, Property: "opacity", Values: []float32{1, 0}, InterpolateMode: interpNearest},
			ChannelSpec{PartID: backID, Property: "opacity", Values: []float32{0, 1}, InterpolateMode: interpNearest},
		)
	case hasPalm:
		channels = append(channels,
			ChannelSpec{PartID: palmID, Property: "transform.s.x", Values: []float32{1, -1}, InterpolateMode: interpNearest},
		)
	}
	return channels
}

func fingerCurlAmount(f FingerID, opts Options) float32 {
	deg := opts.MaxCurlDeg
	switch f {
	case FingerRing:
		deg += opts.RingPinkyStaggerDeg * 0.5
	case FingerPinky:
		deg += opts.RingPinkyStaggerDeg
	}
	return float32(deg)
}

func buildFingerCurlChannels(f FingerID, detected map[string]string, opts Options, sign float32) []ChannelSpec {
	curl := fingerCurlAmount(f, opts) * sign
	var channels []ChannelSpec
	if id, ok := detected[string(f)+"_prox"]; ok {
		channels = append(channels, ChannelSpec{
			PartID:          id,
			Property:        "transform.r.z",
			Values:          []float32{0, curl * 0.6},
			InterpolateMode: interpLinear,
		})
	}
	if id, ok := detected[string(f)+"_dist"]; ok {
		channels = append(channels, ChannelSpec{
			PartID:          id,
			Property:        "transform.r.z",
			Values:          []float32{0, curl},
			InterpolateMode: interpLinear,
		})
		if f == FingerThumb {
			channels = append(channels, ChannelSpec{
				PartID:          id,
				Property:        "zSort",
				Values:          []float32{float32(opts.FrontGripZSort), float32(opts.ThumbFrontZSort)},
				InterpolateMode: interpLinear,
			})
		}
	}
	return channels
}

func buildParamsTierB(detected map[string]string, socket SocketSpec, opts Options) []ParamBindingSpec {
	suf := opts.Side.suffix()
	tp := opts.Side.trackingPrefix()
	sign := float32(1)
	if opts.Side == SideLeft {
		sign = -1
	}

	params := make([]ParamBindingSpec, 0, 12)

	// 5 individual finger curl parameters.
	for _, f := range AllFingers {
		params = append(params, ParamBindingSpec{
			Name:            fingerBonePrefix(f) + "Curl" + suf,
			Keys:            []float32{0, 1},
			Default:         0,
			InterpolateMode: interpLinear,
			Channels:        buildFingerCurlChannels(f, detected, opts, sign),
			TrackingSource:  tp + string(f) + "_curl",
		})
	}

	// FingerSpread (Linear, -1..0..1).
	spreadOffsets := map[FingerID]float32{
		FingerIndex:  -12,
		FingerMiddle: -3,
		FingerRing:   5,
		FingerPinky:  14,
	}
	spreadChannels := make([]ChannelSpec, 0, 4)
	for _, f := range []FingerID{FingerIndex, FingerMiddle, FingerRing, FingerPinky} {
		if id, ok := detected[string(f)+"_prox"]; ok {
			off := spreadOffsets[f] * sign
			spreadChannels = append(spreadChannels, ChannelSpec{
				PartID:          id,
				Property:        "transform.r.z",
				Values:          []float32{-off * 0.4, 0, off},
				InterpolateMode: interpLinear,
			})
		}
	}
	params = append(params, ParamBindingSpec{
		Name:            "FingerSpread" + suf,
		Keys:            []float32{-1, 0, 1},
		Default:         0,
		InterpolateMode: interpLinear,
		Channels:        spreadChannels,
		TrackingSource:  tp + "finger_spread",
	})

	// Helper to compose a macro gesture curl across a selected subset of fingers.
	macroCurl := func(selected map[FingerID]float32) []ChannelSpec {
		var chs []ChannelSpec
		for _, f := range AllFingers {
			weight, ok := selected[f]
			if !ok || weight == 0 {
				continue
			}
			for _, ch := range buildFingerCurlChannels(f, detected, opts, sign) {
				if ch.Property == "transform.r.z" && len(ch.Values) == 2 {
					ch.Values[1] *= weight
				}
				chs = append(chs, ch)
			}
		}
		return chs
	}

	// 6 macro gestures: HandGrip, HandPinch, HandPoint, HandPeace, HandHoldProp, HandFlip.
	params = append(params,
		ParamBindingSpec{
			Name:            "HandGrip" + suf,
			Keys:            []float32{0, 1},
			Default:         0,
			InterpolateMode: interpLinear,
			Channels: macroCurl(map[FingerID]float32{
				FingerThumb: 0.8, FingerIndex: 1.0, FingerMiddle: 1.0, FingerRing: 1.0, FingerPinky: 1.0,
			}),
			TrackingSource: tp + "grip",
		},
		ParamBindingSpec{
			Name:            "HandPinch" + suf,
			Keys:            []float32{0, 1},
			Default:         0,
			InterpolateMode: interpLinear,
			Channels: macroCurl(map[FingerID]float32{
				FingerThumb: 0.75, FingerIndex: 0.7,
			}),
			TrackingSource: tp + "pinch",
		},
		ParamBindingSpec{
			Name:            "HandPoint" + suf,
			Keys:            []float32{0, 1},
			Default:         0,
			InterpolateMode: interpLinear,
			Channels: macroCurl(map[FingerID]float32{
				FingerThumb: 0.6, FingerMiddle: 1.0, FingerRing: 1.0, FingerPinky: 1.0,
			}),
			TrackingSource: tp + "point",
		},
		ParamBindingSpec{
			Name:            "HandPeace" + suf,
			Keys:            []float32{0, 1},
			Default:         0,
			InterpolateMode: interpLinear,
			Channels: macroCurl(map[FingerID]float32{
				FingerThumb: 0.65, FingerRing: 1.0, FingerPinky: 1.0,
			}),
			TrackingSource: tp + "peace",
		},
	)

	holdChannels := macroCurl(map[FingerID]float32{
		FingerThumb: 0.7, FingerIndex: 0.85, FingerMiddle: 0.85, FingerRing: 0.9, FingerPinky: 0.95,
	})
	for _, propID := range socket.PropPartIDs {
		holdChannels = append(holdChannels,
			ChannelSpec{PartID: propID, Property: "opacity", Values: []float32{0, 1}, InterpolateMode: interpLinear},
			ChannelSpec{PartID: propID, Property: "zSort", Values: []float32{float32(opts.SocketZSort), float32(opts.SocketZSort)}, InterpolateMode: interpLinear},
		)
	}
	params = append(params, ParamBindingSpec{
		Name:            "HandHoldProp" + suf,
		Keys:            []float32{0, 1},
		Default:         0,
		InterpolateMode: interpLinear,
		Channels:        holdChannels,
		TrackingSource:  tp + "hold_prop",
	})

	var flipChannels []ChannelSpec
	if opts.IncludeFlip {
		flipChannels = buildFlipChannels(detected)
	}
	params = append(params, ParamBindingSpec{
		Name:            "HandFlip" + suf,
		Keys:            []float32{0, 1},
		Default:         0,
		InterpolateMode: interpNearest,
		Channels:        flipChannels,
		TrackingSource:  tp + "flip",
	})

	return params
}

func collectMissing(detected map[string]string, tier string) []string {
	var missing []string
	if tier == TierB5Finger {
		for _, f := range AllFingers {
			for _, seg := range []string{"prox", "dist"} {
				role := string(f) + "_" + seg
				if _, ok := detected[role]; !ok {
					missing = append(missing, role)
				}
			}
		}
		if _, ok := detected["palm_back"]; !ok {
			missing = append(missing, "palm_back")
		}
		if _, ok := detected["thenar"]; !ok {
			missing = append(missing, "thenar")
		}
	} else {
		for _, role := range []string{"palm", "grip_front", "prop"} {
			if _, ok := detected[role]; !ok {
				missing = append(missing, role)
			}
		}
	}
	sort.Strings(missing)
	return missing
}

// BuildHandRigPlan constructs a complete pure-Go hand rig plan (FK bones,
// universal HandSocket prop sandwich, parameter bindings, capsule overlap
// warnings, and missing-part diagnostics) from input hand parts.
func BuildHandRigPlan(parts []PartInput, opts Options) (*HandRigPlan, error) {
	if opts.Side == "" {
		opts.Side = SideRight
	}
	if opts.Side != SideLeft && opts.Side != SideRight {
		return nil, fmt.Errorf("invalid hand side %q (must be %q or %q)", opts.Side, SideLeft, SideRight)
	}
	if opts.MinCapsuleOverlapRatio <= 0 {
		opts.MinCapsuleOverlapRatio = DefaultOptions().MinCapsuleOverlapRatio
	}
	if opts.MaxCurlDeg == 0 {
		opts.MaxCurlDeg = DefaultOptions().MaxCurlDeg
	}

	detected := ClassifyHandParts(parts, opts.Side)
	partsMap := partByID(parts)

	// Determine tier: Tier B requires all 5 fingers present.
	fingersPresent := 0
	for _, f := range AllFingers {
		if _, hasProx := detected[string(f)+"_prox"]; hasProx {
			fingersPresent++
		} else if _, hasDist := detected[string(f)+"_dist"]; hasDist {
			fingersPresent++
		}
	}
	tier := TierASocket
	if fingersPresent == len(AllFingers) {
		tier = TierB5Finger
	}

	var bones []skeleton.Bone
	if tier == TierB5Finger {
		bones = buildBonesTierB(detected, partsMap)
	} else {
		bones = buildBonesTierA(detected, partsMap)
	}

	socket := buildSocket(parts, detected, partsMap, tier, opts)

	var params []ParamBindingSpec
	var warnings []string
	if tier == TierB5Finger {
		params = buildParamsTierB(detected, socket, opts)
		warnings = computeCapsuleWarnings(detected, partsMap, opts.MinCapsuleOverlapRatio)
	} else {
		params = buildParamsTierA(detected, socket, opts)
	}

	return &HandRigPlan{
		Side:               opts.Side,
		Tier:               tier,
		DetectedParts:      detected,
		Bones:              bones,
		Socket:             socket,
		Parameters:         params,
		CapsuleWarnings:    warnings,
		MissingRecommended: collectMissing(detected, tier),
	}, nil
}
