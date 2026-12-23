// Package legik implements a pure-Go 2.5D front-view foot-pinned crouch
// solver, 4-phase jump dynamics arc solver, and stock Inochi2D v0.8.7 .inp
// parameter baker.
package legik

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

const (
	trnsrtsMagic = "TRNSRTS\x00"
	texSectMagic = "TEX_SECT"

	defaultMaxDropPx       = 140.0
	defaultMaxBowRad       = 0.06
	maxAllowedBowRad       = 0.12
	defaultThighShare      = 0.58
	minThighShare          = 0.30
	maxThighShare          = 0.80
	defaultCreaseOpacity   = 0.45
	defaultCrouchKeyCount  = 5
	minCrouchKeyCount      = 3
	maxCrouchKeyCount      = 9
	defaultCrouchParamName = "BodyCrouch"

	defaultAnticipationDropPx = 75.0
	defaultJumpHeightPx       = 180.0
	defaultAirTuckScale       = 0.86
	minAirTuckScale           = 0.65
	maxAirTuckScale           = 1.00
	defaultAirToePointRad     = 0.18
	defaultLandingSettlePx    = 45.0
	defaultJumpParamName      = "BodyJump"

	footDriftTolerancePx    = 0.05
	shoeSquashTolerance     = 0.002
	groundShadowApexScale   = 0.55
	groundShadowApexOpacity = 0.35
)

// LegChain describes a front-view Hip -> Knee -> Ankle kinematic chain.
type LegChain struct {
	Side           string     `json:"side"`
	HipNode        string     `json:"hip_node"`
	KneeNode       string     `json:"knee_node"`
	AnkleNode      string     `json:"ankle_node"`
	KneeCreaseNode string     `json:"knee_crease_node,omitempty"`
	HipPos         [2]float64 `json:"hip_pos"`
	KneeOffset     [2]float64 `json:"knee_offset"`
	AnkleOffset    [2]float64 `json:"ankle_offset"`
}

// CrouchOptions configures the 2.5D foot-pinned crouch solver.
type CrouchOptions struct {
	MaxDropPx        float64 `json:"max_drop_px"`
	MaxBowRad        float64 `json:"max_bow_rad"`
	ThighShare       float64 `json:"thigh_share"`
	CreaseMaxOpacity float64 `json:"crease_max_opacity"`
	KeyCount         int     `json:"key_count"`
	ParamName        string  `json:"param_name"`
}

// JumpOptions configures the 4-phase jump dynamics arc solver.
type JumpOptions struct {
	AnticipationDropPx float64 `json:"anticipation_drop_px"`
	JumpHeightPx       float64 `json:"jump_height_px"`
	AirTuckScale       float64 `json:"air_tuck_scale"`
	AirToePointRad     float64 `json:"air_toe_point_rad"`
	LandingSettlePx    float64 `json:"landing_settle_px"`
	ParamName          string  `json:"param_name"`
	GroundShadowNode   string  `json:"ground_shadow_node,omitempty"`
}

// LegFrame holds the solved kinematic state for one leg at one parameter key.
type LegFrame struct {
	Phase         string  `json:"phase"`
	ParamValue    float64 `json:"param_value"`
	PelvisTY      float64 `json:"pelvis_ty"`
	HipTY         float64 `json:"hip_ty"`
	HipRZ         float64 `json:"hip_rz"`
	HipSY         float64 `json:"hip_sy"`
	KneeRZ        float64 `json:"knee_rz"`
	KneeSY        float64 `json:"knee_sy"`
	AnkleRZ       float64 `json:"ankle_rz"`
	AnkleSY       float64 `json:"ankle_sy"`
	CreaseOpacity float64 `json:"crease_opacity"`
	AnkleDriftPx  float64 `json:"ankle_drift_px"`
	NetShoeScaleY float64 `json:"net_shoe_scale_y"`
	ShadowScale   float64 `json:"shadow_scale"`
	ShadowOpacity float64 `json:"shadow_opacity"`
}

// LegReport summarizes solved and baked leg IK verification metrics.
type LegReport struct {
	Mode               string     `json:"mode"`
	CrouchParam        string     `json:"crouch_param,omitempty"`
	JumpParam          string     `json:"jump_param,omitempty"`
	CrouchFrames       []LegFrame `json:"crouch_frames,omitempty"`
	JumpFrames         []LegFrame `json:"jump_frames,omitempty"`
	MaxFootDriftPx     float64    `json:"max_foot_drift_px"`
	MaxShoeSquashErr   float64    `json:"max_shoe_squash_err"`
	MaxKneeBowRad      float64    `json:"max_knee_bow_rad"`
	FootPinnedVerified bool       `json:"foot_pinned_verified"`
	Summary            string     `json:"summary"`
}

// DefaultCrouchOptions returns the default 2.5D crouch solver settings.
func DefaultCrouchOptions() CrouchOptions {
	return CrouchOptions{
		MaxDropPx:        defaultMaxDropPx,
		MaxBowRad:        defaultMaxBowRad,
		ThighShare:       defaultThighShare,
		CreaseMaxOpacity: defaultCreaseOpacity,
		KeyCount:         defaultCrouchKeyCount,
		ParamName:        defaultCrouchParamName,
	}
}

// DefaultJumpOptions returns the default 4-phase jump solver settings.
func DefaultJumpOptions() JumpOptions {
	return JumpOptions{
		AnticipationDropPx: defaultAnticipationDropPx,
		JumpHeightPx:       defaultJumpHeightPx,
		AirTuckScale:       defaultAirTuckScale,
		AirToePointRad:     defaultAirToePointRad,
		LandingSettlePx:    defaultLandingSettlePx,
		ParamName:          defaultJumpParamName,
	}
}

func normalizeCrouchOptions(opts CrouchOptions) CrouchOptions {
	if opts.MaxDropPx <= 0 {
		opts.MaxDropPx = defaultMaxDropPx
	}
	if opts.MaxBowRad == 0 {
		opts.MaxBowRad = defaultMaxBowRad
	}
	opts.MaxBowRad = clamp(opts.MaxBowRad, 0, maxAllowedBowRad)
	if opts.ThighShare == 0 {
		opts.ThighShare = defaultThighShare
	}
	opts.ThighShare = clamp(opts.ThighShare, minThighShare, maxThighShare)
	if opts.CreaseMaxOpacity == 0 {
		opts.CreaseMaxOpacity = defaultCreaseOpacity
	}
	opts.CreaseMaxOpacity = clamp(opts.CreaseMaxOpacity, 0, 1)
	if opts.KeyCount == 0 {
		opts.KeyCount = defaultCrouchKeyCount
	}
	if opts.KeyCount < minCrouchKeyCount {
		opts.KeyCount = minCrouchKeyCount
	} else if opts.KeyCount > maxCrouchKeyCount {
		opts.KeyCount = maxCrouchKeyCount
	}
	if strings.TrimSpace(opts.ParamName) == "" {
		opts.ParamName = defaultCrouchParamName
	}
	return opts
}

func normalizeJumpOptions(opts JumpOptions) JumpOptions {
	if opts.AnticipationDropPx <= 0 {
		opts.AnticipationDropPx = defaultAnticipationDropPx
	}
	if opts.JumpHeightPx <= 0 {
		opts.JumpHeightPx = defaultJumpHeightPx
	}
	if opts.AirTuckScale == 0 {
		opts.AirTuckScale = defaultAirTuckScale
	}
	opts.AirTuckScale = clamp(opts.AirTuckScale, minAirTuckScale, maxAirTuckScale)
	if opts.AirToePointRad == 0 {
		opts.AirToePointRad = defaultAirToePointRad
	}
	if opts.LandingSettlePx <= 0 {
		opts.LandingSettlePx = defaultLandingSettlePx
	}
	if strings.TrimSpace(opts.ParamName) == "" {
		opts.ParamName = defaultJumpParamName
	}
	return opts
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

// rotY matches rigreview Rule 3 in screen-down +Y coordinates:
// rotY(x, y, rz) = x*sin(rz) + y*cos(rz).
func rotY(x, y, rz float64) float64 {
	return x*math.Sin(rz) + y*math.Cos(rz)
}

func legBowSign(side string) float64 {
	s := strings.ToUpper(strings.TrimSpace(side))
	if s == "R" || s == "RIGHT" || strings.HasSuffix(s, "_R") {
		return -1.0
	}
	return 1.0
}

// solveFootPinnedPose computes exact HipSY, KneeSY, and AnkleSY so that the
// ankle remains pinned to restAnkY under hip drop and subtle front-view knee bow.
//
// Parameterizing hipSY = u^thighShare and kneeSY = u^(1-thighShare) guarantees:
//   - hipSY * kneeSY == u
//   - thigh foreshortens more than calf when thighShare > 0.5
//   - ankleSY = 1 / u yields NetShoeScaleY == 1.000 exactly
//   - strictly monotonic ankle Y with respect to u for accurate bisection
func solveFootPinnedPose(leg LegChain, drop, bowAbs, thighShare float64) (hipRZ, hipSY, kneeRZ, kneeSY, ankleRZ, ankleSY, ankleDrift float64, err error) {
	kTx, kTy := leg.KneeOffset[0], leg.KneeOffset[1]
	aTx, aTy := leg.AnkleOffset[0], leg.AnkleOffset[1]
	restAnkY := kTy + aTy
	if restAnkY <= 0 {
		return 0, 1, 0, 1, 0, 1, 0, fmt.Errorf("legik: invalid leg geometry for %q: rest ankle Y must be > 0 (got %.3f)", leg.HipNode, restAnkY)
	}
	if kTy <= 0 || aTy <= 0 {
		return 0, 1, 0, 1, 0, 1, 0, fmt.Errorf("legik: invalid leg segment lengths for %q: kneeOffsetY=%.3f ankleOffsetY=%.3f", leg.HipNode, kTy, aTy)
	}

	if math.Abs(drop) < 1e-12 && math.Abs(bowAbs) < 1e-12 {
		return 0, 1, 0, 1, 0, 1, 0, nil
	}

	bowAbs = clamp(bowAbs, 0, maxAllowedBowRad/2.0) // guarantees |KneeRZ| = 2*bow <= maxAllowedBowRad
	bow := legBowSign(leg.Side) * bowAbs
	hipRZ = bow
	kneeRZ = -2.0 * bow
	ankleRZ = bow // sum == 0 keeps shoe flat on floor

	target := restAnkY - drop
	if target <= 0.02*restAnkY {
		return 0, 1, 0, 1, 0, 1, 0, fmt.Errorf("legik: drop %.2f px exceeds solvable range for leg length %.2f px", drop, restAnkY)
	}

	eval := func(u float64) float64 {
		hsy := math.Pow(u, thighShare)
		return rotY(kTx, kTy*hsy, hipRZ) + rotY(aTx, aTy*u, hipRZ+kneeRZ)
	}

	lo := 0.01
	hi := 1.25
	for eval(lo) > target && lo > 1e-6 {
		lo *= 0.5
	}
	for eval(hi) < target && hi < 4.0 {
		hi *= 1.5
	}

	u := 0.5 * (lo + hi)
	for i := 0; i < 80; i++ {
		mid := 0.5 * (lo + hi)
		v := eval(mid)
		if v < target {
			lo = mid
		} else {
			hi = mid
		}
		u = mid
	}

	hipSY = math.Pow(u, thighShare)
	kneeSY = math.Pow(u, 1.0-thighShare)
	ankleSY = 1.0 / (hipSY * kneeSY)

	curAnkY := drop + rotY(kTx, kTy*hipSY, hipRZ) + rotY(aTx, aTy*hipSY*kneeSY, hipRZ+kneeRZ)
	ankleDrift = math.Abs(curAnkY - restAnkY)
	return hipRZ, hipSY, kneeRZ, kneeSY, ankleRZ, ankleSY, ankleDrift, nil
}

// SolveCrouch25D generates a foot-pinned 2.5D front-view crouch curve over [0..1].
func SolveCrouch25D(leg LegChain, opts CrouchOptions) ([]LegFrame, error) {
	opts = normalizeCrouchOptions(opts)
	frames := make([]LegFrame, opts.KeyCount)

	// Per-joint KneeRZ = -2*bow, so cap bow at min(MaxBowRad, maxAllowedBowRad/2)
	// to guarantee |KneeRZ| <= 0.12 rad across the entire curve.
	effectiveBow := math.Min(opts.MaxBowRad, maxAllowedBowRad/2.0)

	for i := 0; i < opts.KeyCount; i++ {
		t := float64(i) / float64(opts.KeyCount-1)
		drop := t * opts.MaxDropPx
		bowAbs := t * effectiveBow

		hipRZ, hipSY, kneeRZ, kneeSY, ankleRZ, ankleSY, drift, err := solveFootPinnedPose(leg, drop, bowAbs, opts.ThighShare)
		if err != nil {
			return nil, fmt.Errorf("crouch key %d (t=%.3f): %w", i, t, err)
		}

		phase := "crouch_mid"
		switch {
		case i == 0:
			phase = "rest"
		case i == opts.KeyCount-1:
			phase = "crouch_full"
		}

		frames[i] = LegFrame{
			Phase:         phase,
			ParamValue:    t,
			PelvisTY:      drop,
			HipTY:         drop,
			HipRZ:         hipRZ,
			HipSY:         hipSY,
			KneeRZ:        kneeRZ,
			KneeSY:        kneeSY,
			AnkleRZ:       ankleRZ,
			AnkleSY:       ankleSY,
			CreaseOpacity: t * opts.CreaseMaxOpacity,
			AnkleDriftPx:  drift,
			NetShoeScaleY: hipSY * kneeSY * ankleSY,
			ShadowScale:   1.0 + 0.08*t,
			ShadowOpacity: 1.0,
		}
	}
	return frames, nil
}

// SolveJumpArc generates a 5-key, 4-phase jump dynamics curve across [0, 0.25, 0.50, 0.75, 1.0].
func SolveJumpArc(leg LegChain, opts JumpOptions) ([]LegFrame, error) {
	opts = normalizeJumpOptions(opts)
	frames := make([]LegFrame, 5)

	// 0.00 rest
	frames[0] = LegFrame{
		Phase:         "rest",
		ParamValue:    0.00,
		HipSY:         1.0,
		KneeSY:        1.0,
		AnkleSY:       1.0,
		NetShoeScaleY: 1.0,
		ShadowScale:   1.0,
		ShadowOpacity: 1.0,
	}

	// 0.25 anticipation_crouch (exact foot-pinning)
	{
		drop := opts.AnticipationDropPx
		hipRZ, hipSY, kneeRZ, kneeSY, ankleRZ, ankleSY, drift, err := solveFootPinnedPose(leg, drop, 0.04, defaultThighShare)
		if err != nil {
			return nil, fmt.Errorf("jump anticipation_crouch: %w", err)
		}
		frames[1] = LegFrame{
			Phase:         "anticipation_crouch",
			ParamValue:    0.25,
			PelvisTY:      drop,
			HipTY:         drop,
			HipRZ:         hipRZ,
			HipSY:         hipSY,
			KneeRZ:        kneeRZ,
			KneeSY:        kneeSY,
			AnkleRZ:       ankleRZ,
			AnkleSY:       ankleSY,
			CreaseOpacity: 0.30,
			AnkleDriftPx:  drift,
			NetShoeScaleY: hipSY * kneeSY * ankleSY,
			ShadowScale:   1.08,
			ShadowOpacity: 1.0,
		}
	}

	// 0.50 apex_airborne (pelvis lifted -JumpHeightPx, gentle tuck, symmetric outward separation)
	{
		hipSY := opts.AirTuckScale
		kneeSY := opts.AirTuckScale
		ankleSY := 1.0 / (hipSY * kneeSY)
		hipRZ := legBowSign(leg.Side) * 0.032
		ankleRZ := legBowSign(leg.Side) * math.Min(opts.AirToePointRad, 0.045)
		frames[2] = LegFrame{
			Phase:         "apex_airborne",
			ParamValue:    0.50,
			PelvisTY:      -opts.JumpHeightPx,
			HipTY:         -opts.JumpHeightPx,
			HipRZ:         hipRZ,
			HipSY:         hipSY,
			KneeRZ:        0,
			KneeSY:        kneeSY,
			AnkleRZ:       ankleRZ,
			AnkleSY:       ankleSY,
			CreaseOpacity: 0.15,
			AnkleDriftPx:  0,
			NetShoeScaleY: hipSY * kneeSY * ankleSY,
			ShadowScale:   groundShadowApexScale,
			ShadowOpacity: groundShadowApexOpacity,
		}
	}

	// 0.75 landing_settle (exact foot-pinning to absorb impact)
	{
		drop := opts.LandingSettlePx
		hipRZ, hipSY, kneeRZ, kneeSY, ankleRZ, ankleSY, drift, err := solveFootPinnedPose(leg, drop, 0.03, defaultThighShare)
		if err != nil {
			return nil, fmt.Errorf("jump landing_settle: %w", err)
		}
		frames[3] = LegFrame{
			Phase:         "landing_settle",
			ParamValue:    0.75,
			PelvisTY:      drop,
			HipTY:         drop,
			HipRZ:         hipRZ,
			HipSY:         hipSY,
			KneeRZ:        kneeRZ,
			KneeSY:        kneeSY,
			AnkleRZ:       ankleRZ,
			AnkleSY:       ankleSY,
			CreaseOpacity: 0.22,
			AnkleDriftPx:  drift,
			NetShoeScaleY: hipSY * kneeSY * ankleSY,
			ShadowScale:   1.05,
			ShadowOpacity: 1.0,
		}
	}

	// 1.00 rest_recovered
	frames[4] = LegFrame{
		Phase:         "rest_recovered",
		ParamValue:    1.00,
		HipSY:         1.0,
		KneeSY:        1.0,
		AnkleSY:       1.0,
		NetShoeScaleY: 1.0,
		ShadowScale:   1.0,
		ShadowOpacity: 1.0,
	}

	return frames, nil
}

type inpContainer struct {
	jsonBytes []byte
	tailBytes []byte // TEX_SECT + optional EXT_SECT verbatim
	doc       map[string]any
}

func parseINPContainer(data []byte) (*inpContainer, error) {
	if len(data) < 20 || string(data[:len(trnsrtsMagic)]) != trnsrtsMagic {
		return nil, errors.New("legik: invalid INP header (missing TRNSRTS\\x00)")
	}
	jsonLen := int(binary.BigEndian.Uint32(data[8:12]))
	jsonEnd := 12 + jsonLen
	if jsonLen <= 0 || jsonEnd > len(data)-len(texSectMagic) {
		return nil, errors.New("legik: invalid INP JSON section length")
	}
	if string(data[jsonEnd:jsonEnd+len(texSectMagic)]) != texSectMagic {
		return nil, errors.New("legik: missing TEX_SECT marker after JSON")
	}

	jsonBytes := data[12:jsonEnd]
	dec := json.NewDecoder(bytes.NewReader(jsonBytes))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("legik: decode INP JSON: %w", err)
	}
	tail := make([]byte, len(data)-jsonEnd)
	copy(tail, data[jsonEnd:])
	return &inpContainer{
		jsonBytes: jsonBytes,
		tailBytes: tail,
		doc:       doc,
	}, nil
}

func serializeINPContainer(c *inpContainer) ([]byte, error) {
	encoded, err := json.Marshal(c.doc)
	if err != nil {
		return nil, fmt.Errorf("legik: encode INP JSON: %w", err)
	}
	var out bytes.Buffer
	out.Grow(12 + len(encoded) + len(c.tailBytes))
	out.WriteString(trnsrtsMagic)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(encoded)))
	out.Write(lenBuf[:])
	out.Write(encoded)
	out.Write(c.tailBytes)
	return out.Bytes(), nil
}

type nodeInfo struct {
	uuid     uint32
	name     string
	localPos [2]float64
	worldPos [2]float64
	parent   *nodeInfo
	children []*nodeInfo
}

func toFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case float64:
		return x, true
	case int:
		return float64(x), true
	case uint32:
		return float64(x), true
	default:
		return 0, false
	}
}

func toUint32(v any) (uint32, bool) {
	switch x := v.(type) {
	case json.Number:
		if u, err := x.Int64(); err == nil && u >= 0 {
			return uint32(u), true
		}
		if f, err := x.Float64(); err == nil && f >= 0 {
			return uint32(f), true
		}
		return 0, false
	case float64:
		if x >= 0 {
			return uint32(x), true
		}
		return 0, false
	case uint32:
		return x, true
	case int:
		if x >= 0 {
			return uint32(x), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func readLocalTrans(m map[string]any) [2]float64 {
	var pos [2]float64
	// Stock Inochi2D v0.8.7 stores node local transform under "transform" -> "trans".
	trRaw, ok := m["transform"]
	if !ok {
		trRaw, ok = m["local_transform"]
	}
	if !ok {
		return pos
	}
	tr, ok := trRaw.(map[string]any)
	if !ok {
		return pos
	}
	transRaw, ok := tr["trans"].([]any)
	if !ok || len(transRaw) < 2 {
		return pos
	}
	if x, okX := toFloat64(transRaw[0]); okX {
		pos[0] = x
	}
	if y, okY := toFloat64(transRaw[1]); okY {
		pos[1] = y
	}
	return pos
}

func buildNodeTree(m map[string]any, parentWorld [2]float64, byName map[string]*nodeInfo, allNodes *[]*nodeInfo) *nodeInfo {
	n := &nodeInfo{}
	if name, ok := m["name"].(string); ok {
		n.name = name
	}
	if id, ok := toUint32(m["uuid"]); ok {
		n.uuid = id
	}
	n.localPos = readLocalTrans(m)
	n.worldPos = [2]float64{
		parentWorld[0] + n.localPos[0],
		parentWorld[1] + n.localPos[1],
	}
	if n.name != "" {
		if _, exists := byName[n.name]; !exists {
			byName[n.name] = n
		}
	}
	*allNodes = append(*allNodes, n)

	if chRaw, ok := m["children"].([]any); ok {
		for _, item := range chRaw {
			if cm, ok := item.(map[string]any); ok {
				ch := buildNodeTree(cm, n.worldPos, byName, allNodes)
				ch.parent = n
				n.children = append(n.children, ch)
			}
		}
	}
	return n
}

func extractLegFromNodes(side string, allNodes []*nodeInfo) *LegChain {
	hipSuffix := "Hip_" + side
	kneeSub := "Knee_" + side
	ankleSub := "Ankle_" + side
	creaseSuffix := "knee_crease_" + side

	var hip, knee, ankle, crease *nodeInfo
	for _, n := range allNodes {
		if crease == nil && strings.HasSuffix(strings.ToLower(n.name), strings.ToLower(creaseSuffix)) {
			crease = n
		}
		if hip == nil && (n.name == hipSuffix || strings.HasSuffix(n.name, hipSuffix)) {
			var foundKnee, foundAnkle *nodeInfo
			for _, c := range n.children {
				if strings.Contains(c.name, kneeSub) {
					foundKnee = c
					for _, gc := range c.children {
						if strings.Contains(gc.name, ankleSub) {
							foundAnkle = gc
							break
						}
					}
					break
				}
			}
			if foundKnee != nil && foundAnkle != nil {
				hip, knee, ankle = n, foundKnee, foundAnkle
			}
		}
	}
	if hip == nil || knee == nil || ankle == nil {
		return nil
	}
	chain := &LegChain{
		Side:        side,
		HipNode:     hip.name,
		KneeNode:    knee.name,
		AnkleNode:   ankle.name,
		HipPos:      hip.worldPos,
		KneeOffset:  knee.localPos,
		AnkleOffset: ankle.localPos,
	}
	if crease != nil {
		chain.KneeCreaseNode = crease.name
	}
	return chain
}

// ExtractLegsFromINPBytes parses a stock Inochi2D v0.8.7 .inp byte slice and
// locates the left and right Hip -> Knee -> Ankle chains (plus optional knee crease nodes).
func ExtractLegsFromINPBytes(data []byte) (left, right *LegChain, err error) {
	c, err := parseINPContainer(data)
	if err != nil {
		return nil, nil, err
	}
	puppet, ok := c.doc["nodes"].(map[string]any)
	if !ok {
		puppet, ok = c.doc["puppet"].(map[string]any)
	}
	if !ok {
		return nil, nil, errors.New("legik: missing nodes/puppet object in INP JSON")
	}
	byName := make(map[string]*nodeInfo)
	var allNodes []*nodeInfo
	buildNodeTree(puppet, [2]float64{}, byName, &allNodes)

	left = extractLegFromNodes("L", allNodes)
	right = extractLegFromNodes("R", allNodes)
	if left == nil && right == nil {
		return nil, nil, errors.New("legik: no Hip_L/Knee_L/Ankle_L or Hip_R/Knee_R/Ankle_R leg chains found")
	}
	return left, right, nil
}

func makeScalarBinding(nodeID uint32, paramName string, vals []float64) map[string]any {
	valueMatrix := make([][]float64, len(vals))
	isSetMatrix := make([][]bool, len(vals))
	for i, v := range vals {
		valueMatrix[i] = []float64{v}
		isSetMatrix[i] = []bool{true}
	}
	return map[string]any{
		"node":             nodeID,
		"param_name":       paramName,
		"values":           valueMatrix,
		"isSet":            isSetMatrix,
		"interpolate_mode": "Linear",
	}
}

func upsertParam(doc map[string]any, name string, axisPoints []float64, bindings []map[string]any) {
	var params []any
	if existing, ok := doc["param"].([]any); ok {
		params = existing
	}

	used := make(map[uint32]bool, len(params))
	existingIdx := -1
	var existingUUID uint32
	for i, pRaw := range params {
		pm, ok := pRaw.(map[string]any)
		if !ok {
			continue
		}
		if id, okID := toUint32(pm["uuid"]); okID {
			used[id] = true
			if pName, okN := pm["name"].(string); okN && pName == name {
				existingIdx = i
				existingUUID = id
			}
		} else if pName, okN := pm["name"].(string); okN && pName == name {
			existingIdx = i
		}
	}

	if existingIdx < 0 || existingUUID == 0 || existingUUID == math.MaxUint32 {
		cand := uint32(100001)
		for used[cand] || cand == math.MaxUint32 {
			cand++
		}
		existingUUID = cand
	}

	bAny := make([]any, len(bindings))
	for i, b := range bindings {
		bAny[i] = b
	}
	paramObj := map[string]any{
		"uuid":        existingUUID,
		"name":        name,
		"is_vec2":     false,
		"min":         []float64{0, 0},
		"max":         []float64{1, 0},
		"defaults":    []float64{0, 0},
		"axis_points": []any{axisPoints, []float64{0}},
		"bindings":    bAny,
	}

	if existingIdx >= 0 {
		params[existingIdx] = paramObj
	} else {
		params = append(params, paramObj)
	}
	doc["param"] = params
}

func buildParamBindingsForFrames(
	framesByLeg map[string][]LegFrame,
	legs []*LegChain,
	byName map[string]*nodeInfo,
	groundShadowNode string,
) []map[string]any {
	var bindings []map[string]any
	if len(legs) == 0 {
		return bindings
	}

	// Drive upper-body PelvisTY nodes seamlessly with the legs.
	refFrames := framesByLeg[legs[0].Side]
	pelvisTYVals := make([]float64, len(refFrames))
	shadowScaleVals := make([]float64, len(refFrames))
	shadowOpacityVals := make([]float64, len(refFrames))
	for i, f := range refFrames {
		pelvisTYVals[i] = f.PelvisTY
		shadowScaleVals[i] = f.ShadowScale
		shadowOpacityVals[i] = f.ShadowOpacity
	}

	upperBodyNames := []string{"TorsoRoot", "Chest", "ArmRoot_L", "ArmRoot_R"}
	drivenUpper := make(map[uint32]bool)
	hasDrivenAncestor := func(n *nodeInfo) bool {
		for p := n.parent; p != nil; p = p.parent {
			if drivenUpper[p.uuid] {
				return true
			}
		}
		return false
	}
	for _, ubName := range upperBodyNames {
		if n, ok := byName[ubName]; ok {
			if hasDrivenAncestor(n) {
				continue
			}
			bindings = append(bindings, makeScalarBinding(n.uuid, "transform.t.y", pelvisTYVals))
			drivenUpper[n.uuid] = true
		}
	}

	if groundShadowNode != "" {
		if n, ok := byName[groundShadowNode]; ok {
			bindings = append(bindings, makeScalarBinding(n.uuid, "transform.s.x", shadowScaleVals))
			bindings = append(bindings, makeScalarBinding(n.uuid, "transform.s.y", shadowScaleVals))
			bindings = append(bindings, makeScalarBinding(n.uuid, "opacity", shadowOpacityVals))
		}
	}

	for _, leg := range legs {
		frames := framesByLeg[leg.Side]
		n := len(frames)
		hipTY := make([]float64, n)
		hipRZ := make([]float64, n)
		hipSY := make([]float64, n)
		kneeRZ := make([]float64, n)
		kneeSY := make([]float64, n)
		ankleRZ := make([]float64, n)
		ankleSY := make([]float64, n)
		creaseOp := make([]float64, n)

		for i, f := range frames {
			hipTY[i] = f.HipTY
			hipRZ[i] = f.HipRZ
			hipSY[i] = f.HipSY
			kneeRZ[i] = f.KneeRZ
			kneeSY[i] = f.KneeSY
			ankleRZ[i] = f.AnkleRZ
			ankleSY[i] = f.AnkleSY
			creaseOp[i] = f.CreaseOpacity
		}

		if hipNode, ok := byName[leg.HipNode]; ok {
			if hasDrivenAncestor(hipNode) {
				adjHipTY := make([]float64, n)
				for i := range adjHipTY {
					adjHipTY[i] = hipTY[i] - pelvisTYVals[i]
				}
				bindings = append(bindings, makeScalarBinding(hipNode.uuid, "transform.t.y", adjHipTY))
			} else {
				bindings = append(bindings, makeScalarBinding(hipNode.uuid, "transform.t.y", hipTY))
			}
			bindings = append(bindings, makeScalarBinding(hipNode.uuid, "transform.r.z", hipRZ))
			bindings = append(bindings, makeScalarBinding(hipNode.uuid, "transform.s.y", hipSY))
		}
		if kneeNode, ok := byName[leg.KneeNode]; ok {
			bindings = append(bindings, makeScalarBinding(kneeNode.uuid, "transform.r.z", kneeRZ))
			bindings = append(bindings, makeScalarBinding(kneeNode.uuid, "transform.s.y", kneeSY))
		}
		if ankleNode, ok := byName[leg.AnkleNode]; ok {
			bindings = append(bindings, makeScalarBinding(ankleNode.uuid, "transform.r.z", ankleRZ))
			bindings = append(bindings, makeScalarBinding(ankleNode.uuid, "transform.s.y", ankleSY))
		}
		if leg.KneeCreaseNode != "" {
			if crNode, ok := byName[leg.KneeCreaseNode]; ok {
				bindings = append(bindings, makeScalarBinding(crNode.uuid, "opacity", creaseOp))
			}
		}
	}

	return bindings
}

// BakeLegIKIntoINPBytes solves crouch and/or jump leg IK from the input .inp
// model, upserts BodyCrouch / BodyJump parameters with strictly Linear
// interpolation, and preserves trailing TEX_SECT / EXT_SECT bytes verbatim.
func BakeLegIKIntoINPBytes(data []byte, mode string, crouchOpts CrouchOptions, jumpOpts JumpOptions) ([]byte, *LegReport, error) {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" {
		mode = "both"
	}
	if mode != "crouch" && mode != "jump" && mode != "both" {
		return nil, nil, fmt.Errorf("legik: unsupported mode %q (expected crouch, jump, or both)", mode)
	}

	crouchOpts = normalizeCrouchOptions(crouchOpts)
	jumpOpts = normalizeJumpOptions(jumpOpts)

	c, err := parseINPContainer(data)
	if err != nil {
		return nil, nil, err
	}
	puppet, ok := c.doc["nodes"].(map[string]any)
	if !ok {
		puppet, ok = c.doc["puppet"].(map[string]any)
	}
	if !ok {
		return nil, nil, errors.New("legik: missing nodes/puppet object in INP JSON")
	}

	byName := make(map[string]*nodeInfo)
	var allNodes []*nodeInfo
	buildNodeTree(puppet, [2]float64{}, byName, &allNodes)

	var legs []*LegChain
	if l := extractLegFromNodes("L", allNodes); l != nil {
		legs = append(legs, l)
	}
	if r := extractLegFromNodes("R", allNodes); r != nil {
		legs = append(legs, r)
	}
	if len(legs) == 0 {
		return nil, nil, errors.New("legik: no Hip_L/Knee_L/Ankle_L or Hip_R/Knee_R/Ankle_R leg chains found")
	}

	report := &LegReport{Mode: mode}
	recordMetrics := func(frames []LegFrame, isJump bool) {
		for _, f := range frames {
			if !isJump || f.Phase != "apex_airborne" {
				if f.AnkleDriftPx > report.MaxFootDriftPx {
					report.MaxFootDriftPx = f.AnkleDriftPx
				}
			}
			squashErr := math.Abs(f.NetShoeScaleY - 1.0)
			if squashErr > report.MaxShoeSquashErr {
				report.MaxShoeSquashErr = squashErr
			}
			if math.Abs(f.KneeRZ) > report.MaxKneeBowRad {
				report.MaxKneeBowRad = math.Abs(f.KneeRZ)
			}
		}
	}

	if mode == "crouch" || mode == "both" {
		framesByLeg := make(map[string][]LegFrame, len(legs))
		for _, leg := range legs {
			frames, err := SolveCrouch25D(*leg, crouchOpts)
			if err != nil {
				return nil, nil, err
			}
			framesByLeg[leg.Side] = frames
			recordMetrics(frames, false)
		}
		ref := framesByLeg[legs[0].Side]
		axis := make([]float64, len(ref))
		for i, f := range ref {
			axis[i] = f.ParamValue
		}
		bindings := buildParamBindingsForFrames(framesByLeg, legs, byName, "")
		upsertParam(c.doc, crouchOpts.ParamName, axis, bindings)
		report.CrouchParam = crouchOpts.ParamName
		report.CrouchFrames = ref
	}

	if mode == "jump" || mode == "both" {
		framesByLeg := make(map[string][]LegFrame, len(legs))
		for _, leg := range legs {
			frames, err := SolveJumpArc(*leg, jumpOpts)
			if err != nil {
				return nil, nil, err
			}
			framesByLeg[leg.Side] = frames
			recordMetrics(frames, true)
		}
		ref := framesByLeg[legs[0].Side]
		axis := make([]float64, len(ref))
		for i, f := range ref {
			axis[i] = f.ParamValue
		}
		bindings := buildParamBindingsForFrames(framesByLeg, legs, byName, jumpOpts.GroundShadowNode)
		upsertParam(c.doc, jumpOpts.ParamName, axis, bindings)
		report.JumpParam = jumpOpts.ParamName
		report.JumpFrames = ref
	}

	report.FootPinnedVerified = report.MaxFootDriftPx < footDriftTolerancePx &&
		report.MaxShoeSquashErr < shoeSquashTolerance &&
		report.MaxKneeBowRad <= maxAllowedBowRad
	report.Summary = fmt.Sprintf(
		"mode=%s legs=%d maxFootDrift=%.5fpx maxShoeSquashErr=%.6f maxKneeBow=%.4frad verified=%v",
		mode, len(legs), report.MaxFootDriftPx, report.MaxShoeSquashErr, report.MaxKneeBowRad, report.FootPinnedVerified,
	)

	out, err := serializeINPContainer(c)
	if err != nil {
		return nil, nil, err
	}
	return out, report, nil
}
