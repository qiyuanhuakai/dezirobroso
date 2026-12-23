// Package propik implements pure-Go single-hand (Hand -> Prop) and dual-arm
// closed-chain (Prop -> Dual-Arm 2-Bone IK) prop motion solving and stock
// Inochi2D v0.8.7 .inp baking.
package propik

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
)

// Mode selects single-hand or dual-arm prop IK solving.
type Mode string

const (
	ModeOneHand Mode = "one_hand"
	ModeDualArm Mode = "dual_arm"
)

// Default joint limits and solver settings.
const (
	DefaultFPS            = 30.0
	DefaultMaxShoulderRad = 2.6
	DefaultMaxElbowRad    = 2.6
	DefaultMaxWristRad    = 1.6
	ZeroSlipThresholdPx   = 0.5
	reachMarginPx         = 1e-4
)

// ArmChain describes a 2-bone arm rig in Inochi2D screen-down (+Y) coordinates.
type ArmChain struct {
	Side           string     `json:"side"`
	ShoulderNode   string     `json:"shoulder_node"`
	ElbowNode      string     `json:"elbow_node"`
	WristNode      string     `json:"wrist_node"`
	ShoulderPos    [2]float64 `json:"shoulder_pos"`
	ElbowOffset    [2]float64 `json:"elbow_offset"`
	WristOffset    [2]float64 `json:"wrist_offset"`
	BendSign       float64    `json:"bend_sign"`
	MaxShoulderRad float64    `json:"max_shoulder_rad"`
	MaxElbowRad    float64    `json:"max_elbow_rad"`
	MaxWristRad    float64    `json:"max_wrist_rad"`
}

// PropSpec describes the prop node and its rest-space grip anchors relative to RestPos.
type PropSpec struct {
	PropNode    string     `json:"prop_node"`
	RestPos     [2]float64 `json:"rest_pos"`
	GripAnchorL [2]float64 `json:"grip_anchor_l"`
	GripAnchorR [2]float64 `json:"grip_anchor_r"`
}

// Keyframe defines one prop pose sample along a parameter curve.
type Keyframe struct {
	TimeSec       float64    `json:"time_sec"`
	ParamValue    float64    `json:"param_value"`
	PropOffset    [2]float64 `json:"prop_offset"`
	PropRotDeg    float64    `json:"prop_rot_deg"`
	WristBiasDegL float64    `json:"wrist_bias_deg_l"`
	WristBiasDegR float64    `json:"wrist_bias_deg_r"`
}

// SolveRequest configures a prop IK solve or .inp bake operation.
type SolveRequest struct {
	Mode      Mode       `json:"mode"`
	ParamName string     `json:"param_name"`
	FPS       float64    `json:"fps"`
	Prop      PropSpec   `json:"prop"`
	LeftArm   *ArmChain  `json:"left_arm,omitempty"`
	RightArm  *ArmChain  `json:"right_arm,omitempty"`
	Keyframes []Keyframe `json:"keyframes"`
}

// SolvedFrame contains the solved prop and arm transform deltas for one keyframe.
type SolvedFrame struct {
	TimeSec          float64 `json:"time_sec"`
	ParamValue       float64 `json:"param_value"`
	PropTX           float64 `json:"prop_tx"`
	PropTY           float64 `json:"prop_ty"`
	PropRZRad        float64 `json:"prop_rz_rad"`
	LeftShoulderRZ   float64 `json:"left_shoulder_rz"`
	LeftElbowRZ      float64 `json:"left_elbow_rz"`
	LeftWristRZ      float64 `json:"left_wrist_rz"`
	RightShoulderRZ  float64 `json:"right_shoulder_rz"`
	RightElbowRZ     float64 `json:"right_elbow_rz"`
	RightWristRZ     float64 `json:"right_wrist_rz"`
	LeftGripErrorPx  float64 `json:"left_grip_error_px"`
	RightGripErrorPx float64 `json:"right_grip_error_px"`
	ReachClamped     bool    `json:"reach_clamped"`
}

// SolveReport summarizes the solved trajectory and grip error metrics.
type SolveReport struct {
	Mode             Mode          `json:"mode"`
	ParamName        string        `json:"param_name"`
	Frames           []SolvedFrame `json:"frames"`
	MaxGripErrorPx   float64       `json:"max_grip_error_px"`
	ClampedFrames    int           `json:"clamped_frames"`
	ZeroSlipVerified bool          `json:"zero_slip_verified"`
	Summary          string        `json:"summary"`
}

func rot2(v [2]float64, rad float64) [2]float64 {
	c, s := math.Cos(rad), math.Sin(rad)
	return [2]float64{v[0]*c - v[1]*s, v[0]*s + v[1]*c}
}

func wrapPi(rad float64) float64 {
	for rad > math.Pi {
		rad -= 2 * math.Pi
	}
	for rad < -math.Pi {
		rad += 2 * math.Pi
	}
	return rad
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

func applyArmDefaults(arm ArmChain) ArmChain {
	if arm.MaxShoulderRad <= 0 {
		arm.MaxShoulderRad = DefaultMaxShoulderRad
	}
	if arm.MaxElbowRad <= 0 {
		arm.MaxElbowRad = DefaultMaxElbowRad
	}
	if arm.MaxWristRad <= 0 {
		arm.MaxWristRad = DefaultMaxWristRad
	}
	return arm
}

// ForwardKinematicsWrist returns the wrist world position for the given relative
// shoulder and elbow rotation deltas in radians.
func ForwardKinematicsWrist(arm ArmChain, shoulderDeltaRad, elbowDeltaRad float64) [2]float64 {
	elbow := rot2(arm.ElbowOffset, shoulderDeltaRad)
	wrist := rot2(arm.WristOffset, shoulderDeltaRad+elbowDeltaRad)
	return [2]float64{
		arm.ShoulderPos[0] + elbow[0] + wrist[0],
		arm.ShoulderPos[1] + elbow[1] + wrist[1],
	}
}

// SolveTwoBoneArm solves analytical 2-bone law-of-cosines IK in Inochi2D screen-down (+Y)
// coordinates. Returned joint angles are relative to the arm's rest pose and wrapped to [-pi, pi].
func SolveTwoBoneArm(arm ArmChain, targetWorld [2]float64, desiredWristWorldAngle float64) (shoulderDeltaRad, elbowDeltaRad, wristDeltaRad, errPx float64, clamped bool) {
	arm = applyArmDefaults(arm)

	l1 := math.Hypot(arm.ElbowOffset[0], arm.ElbowOffset[1])
	l2 := math.Hypot(arm.WristOffset[0], arm.WristOffset[1])
	if l1 < 1e-9 || l2 < 1e-9 {
		pWrist := ForwardKinematicsWrist(arm, 0, 0)
		return 0, 0, 0, math.Hypot(pWrist[0]-targetWorld[0], pWrist[1]-targetWorld[1]), true
	}

	restUpperAngle := math.Atan2(arm.ElbowOffset[1], arm.ElbowOffset[0])
	restForeAngle := math.Atan2(arm.WristOffset[1], arm.WristOffset[0])
	restRelElbow := wrapPi(restForeAngle - restUpperAngle)

	s := arm.BendSign
	if s > 0 {
		s = 1
	} else if s < 0 {
		s = -1
	} else {
		if restRelElbow < 0 {
			s = -1
		} else {
			s = 1
		}
	}

	dx := targetWorld[0] - arm.ShoulderPos[0]
	dy := targetWorld[1] - arm.ShoulderPos[1]
	dist := math.Hypot(dx, dy)
	targetAngle := math.Atan2(dy, dx)

	minReach := math.Abs(l1-l2) + reachMarginPx
	maxReach := l1 + l2 - reachMarginPx
	if maxReach <= minReach {
		dist = minReach
		clamped = true
	} else if dist < minReach {
		dist = minReach
		clamped = true
	} else if dist > maxReach {
		dist = maxReach
		clamped = true
	}

	cosAlpha := clamp((l1*l1+dist*dist-l2*l2)/(2*l1*dist), -1, 1)
	alpha := math.Acos(cosAlpha)

	cosBeta := clamp((l1*l1+l2*l2-dist*dist)/(2*l1*l2), -1, 1)
	beta := math.Acos(cosBeta)

	upperAngle := targetAngle - s*alpha
	targetRelElbow := wrapPi(s * (math.Pi - beta))

	dS := wrapPi(upperAngle - restUpperAngle)
	dE := wrapPi(targetRelElbow - restRelElbow)

	clampedS := clamp(dS, -arm.MaxShoulderRad, arm.MaxShoulderRad)
	clampedE := clamp(dE, -arm.MaxElbowRad, arm.MaxElbowRad)
	if clampedS != dS || clampedE != dE {
		clamped = true
	}
	dS = wrapPi(clampedS)
	dE = wrapPi(clampedE)

	foreWorldAngle := restForeAngle + dS + dE
	dW := wrapPi(desiredWristWorldAngle - foreWorldAngle)
	clampedW := clamp(dW, -arm.MaxWristRad, arm.MaxWristRad)
	dW = wrapPi(clampedW)

	pWrist := ForwardKinematicsWrist(arm, dS, dE)
	errPx = math.Hypot(pWrist[0]-targetWorld[0], pWrist[1]-targetWorld[1])
	return dS, dE, dW, errPx, clamped
}

// PresetTrajectory returns a built-in prop motion curve scaled by amplitude.
// If amplitude <= 0, it defaults to 1.0.
func PresetTrajectory(preset string, amplitude float64) ([]Keyframe, Mode, error) {
	if amplitude <= 0 {
		amplitude = 1.0
	}

	scale := func(kfs []Keyframe) []Keyframe {
		out := make([]Keyframe, len(kfs))
		for i, kf := range kfs {
			out[i] = Keyframe{
				TimeSec:       kf.TimeSec,
				ParamValue:    kf.ParamValue,
				PropOffset:    [2]float64{kf.PropOffset[0] * amplitude, kf.PropOffset[1] * amplitude},
				PropRotDeg:    kf.PropRotDeg * amplitude,
				WristBiasDegL: kf.WristBiasDegL * amplitude,
				WristBiasDegR: kf.WristBiasDegR * amplitude,
			}
		}
		return out
	}

	switch preset {
	case "gamepad_play":
		return scale([]Keyframe{
			{TimeSec: 0.0, ParamValue: 0.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegL: 0, WristBiasDegR: 0},
			{TimeSec: 0.25, ParamValue: 0.25, PropOffset: [2]float64{-6, -8}, PropRotDeg: -5, WristBiasDegL: -2, WristBiasDegR: 2},
			{TimeSec: 0.50, ParamValue: 0.50, PropOffset: [2]float64{0, -14}, PropRotDeg: 0, WristBiasDegL: 0, WristBiasDegR: 0},
			{TimeSec: 0.75, ParamValue: 0.75, PropOffset: [2]float64{6, -8}, PropRotDeg: 5, WristBiasDegL: 2, WristBiasDegR: -2},
			{TimeSec: 1.00, ParamValue: 1.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegL: 0, WristBiasDegR: 0},
		}), ModeDualArm, nil
	case "sword_flourish":
		return scale([]Keyframe{
			{TimeSec: 0.0, ParamValue: 0.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegR: 0},
			{TimeSec: 0.25, ParamValue: 0.25, PropOffset: [2]float64{10, -12}, PropRotDeg: -12, WristBiasDegR: -6},
			{TimeSec: 0.50, ParamValue: 0.50, PropOffset: [2]float64{16, -24}, PropRotDeg: 18, WristBiasDegR: 8},
			{TimeSec: 0.75, ParamValue: 0.75, PropOffset: [2]float64{6, -10}, PropRotDeg: 10, WristBiasDegR: 4},
			{TimeSec: 1.00, ParamValue: 1.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegR: 0},
		}), ModeOneHand, nil
	case "mic_sway":
		return scale([]Keyframe{
			{TimeSec: 0.0, ParamValue: 0.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegR: 0},
			{TimeSec: 0.25, ParamValue: 0.25, PropOffset: [2]float64{-6, -6}, PropRotDeg: -6, WristBiasDegR: -3},
			{TimeSec: 0.50, ParamValue: 0.50, PropOffset: [2]float64{0, -10}, PropRotDeg: 0, WristBiasDegR: 0},
			{TimeSec: 0.75, ParamValue: 0.75, PropOffset: [2]float64{6, -6}, PropRotDeg: 6, WristBiasDegR: 3},
			{TimeSec: 1.00, ParamValue: 1.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegR: 0},
		}), ModeOneHand, nil
	case "cup_sip":
		return scale([]Keyframe{
			{TimeSec: 0.0, ParamValue: 0.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegR: 0},
			{TimeSec: 0.30, ParamValue: 0.30, PropOffset: [2]float64{-8, -16}, PropRotDeg: -6, WristBiasDegR: -4},
			{TimeSec: 0.55, ParamValue: 0.55, PropOffset: [2]float64{-12, -26}, PropRotDeg: -18, WristBiasDegR: -8},
			{TimeSec: 0.80, ParamValue: 0.80, PropOffset: [2]float64{-8, -14}, PropRotDeg: -5, WristBiasDegR: -2},
			{TimeSec: 1.00, ParamValue: 1.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegR: 0},
		}), ModeOneHand, nil
	case "two_hand_slash":
		return scale([]Keyframe{
			{TimeSec: 0.0, ParamValue: 0.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegL: 0, WristBiasDegR: 0},
			{TimeSec: 0.25, ParamValue: 0.25, PropOffset: [2]float64{-14, -18}, PropRotDeg: -20, WristBiasDegL: -6, WristBiasDegR: -6},
			{TimeSec: 0.50, ParamValue: 0.50, PropOffset: [2]float64{0, -24}, PropRotDeg: 0, WristBiasDegL: 0, WristBiasDegR: 0},
			{TimeSec: 0.75, ParamValue: 0.75, PropOffset: [2]float64{16, -8}, PropRotDeg: 22, WristBiasDegL: 6, WristBiasDegR: 6},
			{TimeSec: 1.00, ParamValue: 1.00, PropOffset: [2]float64{0, 0}, PropRotDeg: 0, WristBiasDegL: 0, WristBiasDegR: 0},
		}), ModeDualArm, nil
	default:
		return nil, "", fmt.Errorf("propik: unknown preset %q", preset)
	}
}

func activeArms(req SolveRequest) (useLeft, useRight bool) {
	switch req.Mode {
	case ModeOneHand:
		if req.RightArm != nil {
			return false, true
		}
		if req.LeftArm != nil {
			return true, false
		}
		return false, false
	default:
		return req.LeftArm != nil, req.RightArm != nil
	}
}

// SolvePropIK solves prop grip targets and arm joint rotations for all keyframes.
func SolvePropIK(req SolveRequest) (*SolveReport, error) {
	if len(req.Keyframes) == 0 {
		return nil, errors.New("propik: at least one keyframe is required")
	}
	if req.FPS <= 0 {
		req.FPS = DefaultFPS
	}
	if req.Mode == "" {
		if req.LeftArm != nil && req.RightArm != nil {
			req.Mode = ModeDualArm
		} else {
			req.Mode = ModeOneHand
		}
	}
	if req.Mode != ModeOneHand && req.Mode != ModeDualArm {
		return nil, fmt.Errorf("propik: unsupported mode %q", req.Mode)
	}

	useLeft, useRight := activeArms(req)
	if !useLeft && !useRight {
		return nil, errors.New("propik: at least one arm chain is required")
	}

	report := &SolveReport{
		Mode:      req.Mode,
		ParamName: req.ParamName,
		Frames:    make([]SolvedFrame, len(req.Keyframes)),
	}

	for i, kf := range req.Keyframes {
		propRZ := kf.PropRotDeg * math.Pi / 180.0
		sf := SolvedFrame{
			TimeSec:    kf.TimeSec,
			ParamValue: kf.ParamValue,
			PropTX:     kf.PropOffset[0],
			PropTY:     kf.PropOffset[1],
			PropRZRad:  propRZ,
		}

		if useLeft {
			off := rot2(req.Prop.GripAnchorL, propRZ)
			targetL := [2]float64{
				req.Prop.RestPos[0] + kf.PropOffset[0] + off[0],
				req.Prop.RestPos[1] + kf.PropOffset[1] + off[1],
			}
			restForeL := math.Atan2(req.LeftArm.WristOffset[1], req.LeftArm.WristOffset[0])
			desiredWL := restForeL + propRZ + kf.WristBiasDegL*math.Pi/180.0
			dS, dE, dW, errL, clampL := SolveTwoBoneArm(*req.LeftArm, targetL, desiredWL)
			sf.LeftShoulderRZ = dS
			sf.LeftElbowRZ = dE
			sf.LeftWristRZ = dW
			sf.LeftGripErrorPx = errL
			if clampL {
				sf.ReachClamped = true
			}
			if errL > report.MaxGripErrorPx {
				report.MaxGripErrorPx = errL
			}
		}

		if useRight {
			off := rot2(req.Prop.GripAnchorR, propRZ)
			targetR := [2]float64{
				req.Prop.RestPos[0] + kf.PropOffset[0] + off[0],
				req.Prop.RestPos[1] + kf.PropOffset[1] + off[1],
			}
			restForeR := math.Atan2(req.RightArm.WristOffset[1], req.RightArm.WristOffset[0])
			desiredWR := restForeR + propRZ + kf.WristBiasDegR*math.Pi/180.0
			dS, dE, dW, errR, clampR := SolveTwoBoneArm(*req.RightArm, targetR, desiredWR)
			sf.RightShoulderRZ = dS
			sf.RightElbowRZ = dE
			sf.RightWristRZ = dW
			sf.RightGripErrorPx = errR
			if clampR {
				sf.ReachClamped = true
			}
			if errR > report.MaxGripErrorPx {
				report.MaxGripErrorPx = errR
			}
		}

		if sf.ReachClamped {
			report.ClampedFrames++
		}
		report.Frames[i] = sf
	}

	report.ZeroSlipVerified = report.MaxGripErrorPx < ZeroSlipThresholdPx && report.ClampedFrames == 0
	report.Summary = fmt.Sprintf("mode=%s frames=%d max_err=%.4fpx clamped=%d zero_slip=%t",
		report.Mode, len(report.Frames), report.MaxGripErrorPx, report.ClampedFrames, report.ZeroSlipVerified)
	return report, nil
}

// --- Stock Inochi2D v0.8.7 .inp parsing & baking ---

func splitINP(data []byte) (jsonBytes, tail []byte, err error) {
	if len(data) < 20 || string(data[:8]) != "TRNSRTS\x00" {
		return nil, nil, errors.New("propik: invalid Inochi2D signature")
	}
	jsonLen := int(binary.BigEndian.Uint32(data[8:12]))
	end := 12 + jsonLen
	if jsonLen <= 0 || end > len(data)-8 || string(data[end:end+8]) != "TEX_SECT" {
		return nil, nil, errors.New("propik: invalid INP metadata or TEX_SECT boundary")
	}
	return data[12:end], data[end:], nil
}

func decodeJSONUseNumber(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("propik: decode puppet JSON: %w", err)
	}
	return doc, nil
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
	case int64:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	default:
		return 0, false
	}
}

func toUint32(v any) (uint32, bool) {
	switch x := v.(type) {
	case json.Number:
		u, err := strconv.ParseUint(x.String(), 10, 32)
		if err == nil {
			return uint32(u), true
		}
		f, err := x.Float64()
		if err == nil && f >= 0 && f <= math.MaxUint32 {
			return uint32(f), true
		}
		return 0, false
	case uint32:
		return x, true
	case float64:
		if x >= 0 && x <= math.MaxUint32 {
			return uint32(x), true
		}
		return 0, false
	default:
		return 0, false
	}
}

type nodeInfo struct {
	name       string
	uuid       uint32
	parentName string
	worldPos   [2]float64
}

func collectNodes(node any, parentName string, parentWorld [2]float64, byName map[string]nodeInfo, maxUUID *uint32) {
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	local := [2]float64{}
	if tr, ok := m["transform"].(map[string]any); ok {
		if trans, ok := tr["trans"].([]any); ok && len(trans) >= 2 {
			if x, ok := toFloat64(trans[0]); ok {
				local[0] = x
			}
			if y, ok := toFloat64(trans[1]); ok {
				local[1] = y
			}
		}
	}
	world := [2]float64{parentWorld[0] + local[0], parentWorld[1] + local[1]}

	var id uint32
	if u, ok := toUint32(m["uuid"]); ok {
		id = u
		if id > *maxUUID {
			*maxUUID = id
		}
	}
	curName := ""
	if name, ok := m["name"].(string); ok && name != "" {
		curName = name
		byName[name] = nodeInfo{name: name, uuid: id, parentName: parentName, worldPos: world}
	}
	if children, ok := m["children"].([]any); ok {
		for _, ch := range children {
			collectNodes(ch, curName, world, byName, maxUUID)
		}
	}
}

func isDescendantOfName(byName map[string]nodeInfo, nodeName, ancName string) bool {
	cur, ok := byName[nodeName]
	if !ok {
		return false
	}
	for steps := 0; steps < 64 && cur.parentName != ""; steps++ {
		if cur.parentName == ancName {
			return true
		}
		next, okN := byName[cur.parentName]
		if !okN {
			break
		}
		cur = next
	}
	return false
}

func buildArmFromNodes(side, shoulder, elbow, wrist string, byName map[string]nodeInfo) *ArmChain {
	ns, okS := byName[shoulder]
	ne, okE := byName[elbow]
	nw, okW := byName[wrist]
	if !okS || !okE || !okW {
		return nil
	}
	eo := [2]float64{ne.worldPos[0] - ns.worldPos[0], ne.worldPos[1] - ns.worldPos[1]}
	wo := [2]float64{nw.worldPos[0] - ne.worldPos[0], nw.worldPos[1] - ne.worldPos[1]}
	// In Inochi2D screen-down (+Y) coordinates atan2 increases clockwise,
	// so anatomical outward elbows require L=-1.0 (down-left) and R=+1.0 (down-right).
	bendSign := 1.0
	if side == "L" {
		bendSign = -1.0
	}
	return &ArmChain{
		Side:           side,
		ShoulderNode:   shoulder,
		ElbowNode:      elbow,
		WristNode:      wrist,
		ShoulderPos:    ns.worldPos,
		ElbowOffset:    eo,
		WristOffset:    wo,
		BendSign:       bendSign,
		MaxShoulderRad: DefaultMaxShoulderRad,
		MaxElbowRad:    DefaultMaxElbowRad,
		MaxWristRad:    DefaultMaxWristRad,
	}
}

func extractFromDoc(doc map[string]any, propNode string) (leftArm, rightArm *ArmChain, prop *PropSpec, byName map[string]nodeInfo, maxUUID uint32, err error) {
	byName = make(map[string]nodeInfo)
	if nodes, ok := doc["nodes"]; ok {
		collectNodes(nodes, "", [2]float64{}, byName, &maxUUID)
	}
	leftArm = buildArmFromNodes("L", "ArmRoot_L", "Elbow_L", "Wrist_L", byName)
	rightArm = buildArmFromNodes("R", "ArmRoot_R", "Elbow_R", "Wrist_R", byName)

	if propNode != "" {
		np, ok := byName[propNode]
		if !ok {
			return leftArm, rightArm, nil, byName, maxUUID, fmt.Errorf("propik: prop node %q not found in INP", propNode)
		}
		ps := &PropSpec{
			PropNode: propNode,
			RestPos:  np.worldPos,
		}
		if leftArm != nil {
			lw := byName[leftArm.WristNode].worldPos
			ps.GripAnchorL = [2]float64{lw[0] - np.worldPos[0], lw[1] - np.worldPos[1]}
		}
		if rightArm != nil {
			rw := byName[rightArm.WristNode].worldPos
			ps.GripAnchorR = [2]float64{rw[0] - np.worldPos[0], rw[1] - np.worldPos[1]}
		}
		prop = ps
	}
	return leftArm, rightArm, prop, byName, maxUUID, nil
}

// ExtractArmsFromINPBytes inspects a stock Inochi2D v0.8.7 .inp payload using stdlib
// only and extracts ArmRoot_L/Elbow_L/Wrist_L, ArmRoot_R/Elbow_R/Wrist_R, and propNode
// world positions by summing parent transforms. GripAnchorL/R default to rest wrist
// minus prop rest position so rest pose yields exactly zero error.
func ExtractArmsFromINPBytes(data []byte, propNode string) (leftArm, rightArm *ArmChain, prop *PropSpec, err error) {
	jsonBytes, _, err := splitINP(data)
	if err != nil {
		return nil, nil, nil, err
	}
	doc, err := decodeJSONUseNumber(jsonBytes)
	if err != nil {
		return nil, nil, nil, err
	}
	leftArm, rightArm, prop, _, _, err = extractFromDoc(doc, propNode)
	return leftArm, rightArm, prop, err
}

func makeLinearBinding(nodeUUID uint32, paramName string, vals []float64) map[string]any {
	vGrid := make([][]float64, len(vals))
	sGrid := make([][]bool, len(vals))
	for i, v := range vals {
		vGrid[i] = []float64{v}
		sGrid[i] = []bool{true}
	}
	return map[string]any{
		"node":             nodeUUID,
		"param_name":       paramName,
		"values":           vGrid,
		"isSet":            sGrid,
		"interpolate_mode": "Linear",
	}
}

// BakePropIKIntoINPBytes solves prop IK and upserts a stock Inochi2D v0.8.7 1D parameter
// using strictly "Linear" interpolation, preserving trailing TEX_SECT/EXT_SECT bytes verbatim.
func BakePropIKIntoINPBytes(data []byte, req SolveRequest) ([]byte, *SolveReport, error) {
	jsonBytes, tail, err := splitINP(data)
	if err != nil {
		return nil, nil, err
	}
	doc, err := decodeJSONUseNumber(jsonBytes)
	if err != nil {
		return nil, nil, err
	}

	autoL, autoR, autoProp, byName, _, err := extractFromDoc(doc, req.Prop.PropNode)
	if err != nil {
		return nil, nil, err
	}
	if req.LeftArm == nil {
		req.LeftArm = autoL
	}
	if req.RightArm == nil {
		req.RightArm = autoR
	}
	if autoProp != nil {
		if req.Prop.RestPos == ([2]float64{}) {
			req.Prop.RestPos = autoProp.RestPos
		}
		if req.Prop.GripAnchorL == ([2]float64{}) {
			req.Prop.GripAnchorL = autoProp.GripAnchorL
		}
		if req.Prop.GripAnchorR == ([2]float64{}) {
			req.Prop.GripAnchorR = autoProp.GripAnchorR
		}
	}

	isSocketChildL := req.Prop.PropNode != "" && isDescendantOfName(byName, req.Prop.PropNode, "Wrist_L")
	isSocketChildR := req.Prop.PropNode != "" && isDescendantOfName(byName, req.Prop.PropNode, "Wrist_R")
	if req.Mode == ModeOneHand {
		if isSocketChildL {
			req.RightArm = nil
		} else if isSocketChildR {
			req.LeftArm = nil
		}
	}

	if req.ParamName == "" {
		req.ParamName = "PropIK"
	}
	report, err := SolvePropIK(req)
	if err != nil {
		return nil, nil, err
	}

	// Sort frames by ParamValue ascending for monotonic axis_points.
	sortedFrames := make([]SolvedFrame, len(report.Frames))
	copy(sortedFrames, report.Frames)
	sort.SliceStable(sortedFrames, func(i, j int) bool {
		return sortedFrames[i].ParamValue < sortedFrames[j].ParamValue
	})

	minV := sortedFrames[0].ParamValue
	maxV := sortedFrames[len(sortedFrames)-1].ParamValue
	var axesX []float64
	if maxV <= minV {
		// Ensure a valid 2-point axis in [0, 1].
		maxV = minV + 1.0
		axesX = []float64{0, 1}
		sortedFrames = append(sortedFrames, sortedFrames[0])
		sortedFrames[1].ParamValue = maxV
	} else {
		// Deduplicate exact duplicate ParamValue entries while keeping order.
		dedup := make([]SolvedFrame, 0, len(sortedFrames))
		for _, f := range sortedFrames {
			if len(dedup) > 0 && f.ParamValue == dedup[len(dedup)-1].ParamValue {
				dedup[len(dedup)-1] = f
				continue
			}
			dedup = append(dedup, f)
		}
		sortedFrames = dedup
		axesX = make([]float64, len(sortedFrames))
		span := maxV - minV
		for i, f := range sortedFrames {
			axesX[i] = (f.ParamValue - minV) / span
		}
		axesX[0] = 0
		axesX[len(axesX)-1] = 1
	}

	n := len(sortedFrames)
	propTX := make([]float64, n)
	propTY := make([]float64, n)
	propRZ := make([]float64, n)
	lS := make([]float64, n)
	lE := make([]float64, n)
	lW := make([]float64, n)
	rS := make([]float64, n)
	rE := make([]float64, n)
	rW := make([]float64, n)
	for i, f := range sortedFrames {
		propTX[i] = f.PropTX
		propTY[i] = f.PropTY
		propRZ[i] = f.PropRZRad
		lS[i] = f.LeftShoulderRZ
		lE[i] = f.LeftElbowRZ
		lW[i] = f.LeftWristRZ
		rS[i] = f.RightShoulderRZ
		rE[i] = f.RightElbowRZ
		rW[i] = f.RightWristRZ
	}

	bindings := make([]any, 0, 9)
	skipPropTransform := req.Mode == ModeOneHand && (isSocketChildL || isSocketChildR)
	if req.Prop.PropNode != "" && !skipPropTransform {
		np, ok := byName[req.Prop.PropNode]
		if !ok {
			return nil, nil, fmt.Errorf("propik: prop node %q not found in INP", req.Prop.PropNode)
		}
		bindings = append(bindings,
			makeLinearBinding(np.uuid, "transform.t.x", propTX),
			makeLinearBinding(np.uuid, "transform.t.y", propTY),
			makeLinearBinding(np.uuid, "transform.r.z", propRZ),
		)
	}

	useLeft, useRight := activeArms(req)
	addArmBindings := func(arm *ArmChain, sVals, eVals, wVals []float64) error {
		for _, pair := range []struct {
			name string
			vals []float64
		}{
			{arm.ShoulderNode, sVals},
			{arm.ElbowNode, eVals},
			{arm.WristNode, wVals},
		} {
			ni, ok := byName[pair.name]
			if !ok {
				return fmt.Errorf("propik: arm node %q not found in INP", pair.name)
			}
			bindings = append(bindings, makeLinearBinding(ni.uuid, "transform.r.z", pair.vals))
		}
		return nil
	}
	if useLeft {
		if err := addArmBindings(req.LeftArm, lS, lE, lW); err != nil {
			return nil, nil, err
		}
	}
	if useRight {
		if err := addArmBindings(req.RightArm, rS, rE, rW); err != nil {
			return nil, nil, err
		}
	}

	var params []any
	if existing, ok := doc["param"].([]any); ok {
		params = existing
	}

	used := make(map[uint32]bool, len(params))
	replaceIdx := -1
	var paramUUID uint32
	for i, rawP := range params {
		pm, ok := rawP.(map[string]any)
		if !ok {
			continue
		}
		if u, ok := toUint32(pm["uuid"]); ok {
			used[u] = true
			if name, ok := pm["name"].(string); ok && name == req.ParamName {
				replaceIdx = i
				paramUUID = u
			}
		} else if name, ok := pm["name"].(string); ok && name == req.ParamName {
			replaceIdx = i
		}
	}
	if paramUUID == 0 || paramUUID == math.MaxUint32 {
		cand := uint32(100101)
		for used[cand] || cand == math.MaxUint32 {
			cand++
		}
		paramUUID = cand
	}

	paramObj := map[string]any{
		"uuid":        paramUUID,
		"name":        req.ParamName,
		"is_vec2":     false,
		"min":         []float64{minV, 0},
		"max":         []float64{maxV, 1},
		"defaults":    []float64{minV, 0},
		"axis_points": [][]float64{axesX, {0}},
		"merge_mode":  "Additive",
		"bindings":    bindings,
	}

	if replaceIdx >= 0 {
		params[replaceIdx] = paramObj
	} else {
		params = append(params, paramObj)
	}
	doc["param"] = params

	newJSON, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("propik: marshal puppet JSON: %w", err)
	}

	out := make([]byte, 12+len(newJSON)+len(tail))
	copy(out[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(out[8:12], uint32(len(newJSON)))
	copy(out[12:12+len(newJSON)], newJSON)
	copy(out[12+len(newJSON):], tail)
	return out, report, nil
}
