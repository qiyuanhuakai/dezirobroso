package pet

import (
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"sync"

	"dezirobroso/internal/inochi"
)

// Vec2 is a 2D effector coordinate (typically normalized in [-1, 1]).
type Vec2 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Vec3 is a 3D landmark coordinate (MediaPipe normalized image space).
type Vec3 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

// HandSide identifies the left or right tracked hand.
type HandSide string

const (
	HandLeft  HandSide = "left"
	HandRight HandSide = "right"
)

// HandGesture names the canonical MediaPipe hand gestures supported by MediaPipeController.
type HandGesture string

const (
	GestureUnknown  HandGesture = ""
	GestureOpenPalm HandGesture = "open_palm"
	GesturePeace    HandGesture = "peace"
	GestureFist     HandGesture = "fist"
	GestureThumbsUp HandGesture = "thumbs_up"
	GesturePoint    HandGesture = "point"
)

// Standard 2D IK effector names.
const (
	IKTargetHandL  = "hand_L"
	IKTargetHandR  = "hand_R"
	IKTargetLookAt = "look_at"
)

// HandState tracks a hand's 21 MediaPipe landmarks, wrist/palm position, and gesture.
type HandState struct {
	Landmarks         [21]Vec3    `json:"landmarks"`
	HasLandmarks      bool        `json:"hasLandmarks"`
	Position          Vec3        `json:"position"`
	Gesture           HandGesture `json:"gesture"`
	GestureConfidence float32     `json:"gestureConfidence"`
	Tracked           bool        `json:"tracked"`
	landmarkMask      uint32
}

// IKEffectorState holds the live and pinned 2D state for a single IK target.
type IKEffectorState struct {
	Name            string  `json:"name"`
	Raw             Vec2    `json:"raw"`
	PinPos          Vec2    `json:"pinPos"`
	Current         Vec2    `json:"current"`
	PinWeight       float64 `json:"pinWeight"`
	TargetPinWeight float64 `json:"targetPinWeight"`
	Pinned          bool    `json:"pinned"`
	Tracked         bool    `json:"tracked"`
}

// MediaPipeConfig configures smoothing and bounds for MediaPipeController.
type MediaPipeConfig struct {
	// IKSmoothSec is the EMA time constant in seconds for 2D IK target motion.
	IKSmoothSec float64
	// PinBlendSec is the EMA time constant in seconds for locking/unlocking IK pins.
	PinBlendSec float64
	// BlendSmoothSec is the EMA time constant in seconds for face blendshapes.
	BlendSmoothSec float64
	// TargetMin and TargetMax clamp 2D IK effector positions.
	TargetMin Vec2
	TargetMax Vec2
}

// DefaultMediaPipeConfig returns responsive defaults for live VTuber tracking.
func DefaultMediaPipeConfig() MediaPipeConfig {
	return MediaPipeConfig{
		IKSmoothSec:    0.075,
		PinBlendSec:    0.14,
		BlendSmoothSec: 0.045,
		TargetMin:      Vec2{X: -1, Y: -1},
		TargetMax:      Vec2{X: 1, Y: 1},
	}
}

func (c MediaPipeConfig) normalized() MediaPipeConfig {
	d := DefaultMediaPipeConfig()
	if c.IKSmoothSec <= 0 || math.IsNaN(c.IKSmoothSec) {
		c.IKSmoothSec = d.IKSmoothSec
	}
	if c.PinBlendSec <= 0 || math.IsNaN(c.PinBlendSec) {
		c.PinBlendSec = d.PinBlendSec
	}
	if c.BlendSmoothSec <= 0 || math.IsNaN(c.BlendSmoothSec) {
		c.BlendSmoothSec = d.BlendSmoothSec
	}
	if c.TargetMin.X >= c.TargetMax.X {
		c.TargetMin.X, c.TargetMax.X = d.TargetMin.X, d.TargetMax.X
	}
	if c.TargetMin.Y >= c.TargetMax.Y {
		c.TargetMin.Y, c.TargetMax.Y = d.TargetMin.Y, d.TargetMax.Y
	}
	return c
}

// MediaPipeController handles nijitrack / MediaPipe OSC packets for face
// blendshapes, left/right hand landmarks and gestures, and 2D IK effector
// targets (`hand_L`, `hand_R`, `look_at`) with Cubism-style smooth target pinning.
type MediaPipeController struct {
	mu           sync.Mutex
	cfg          MediaPipeConfig
	rawBlends    map[string]float64
	smoothBlends map[string]float64
	headAngles   [3]float32 // roll, pitch, yaw (degrees)
	hasHead      bool
	hands        map[HandSide]*HandState
	ik           map[string]*IKEffectorState
}

// NewMediaPipeController creates a controller pre-initialized with the
// canonical `hand_L`, `hand_R`, and `look_at` 2D IK effectors.
func NewMediaPipeController(cfg MediaPipeConfig) *MediaPipeController {
	c := &MediaPipeController{
		cfg:          cfg.normalized(),
		rawBlends:    make(map[string]float64, 52),
		smoothBlends: make(map[string]float64, 52),
		hands: map[HandSide]*HandState{
			HandLeft:  {},
			HandRight: {},
		},
		ik: make(map[string]*IKEffectorState, 4),
	}
	for _, name := range []string{IKTargetHandL, IKTargetHandR, IKTargetLookAt} {
		c.ik[name] = &IKEffectorState{Name: name}
	}
	return c
}

// Reset clears all tracked face, hand, and IK state.
func (c *MediaPipeController) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rawBlends = make(map[string]float64, 52)
	c.smoothBlends = make(map[string]float64, 52)
	c.headAngles = [3]float32{}
	c.hasHead = false
	c.hands[HandLeft] = &HandState{}
	c.hands[HandRight] = &HandState{}
	c.ik = map[string]*IKEffectorState{
		IKTargetHandL:  {Name: IKTargetHandL},
		IKTargetHandR:  {Name: IKTargetHandR},
		IKTargetLookAt: {Name: IKTargetLookAt},
	}
}

// IngestOSC parses a single OSC message or nested #bundle matching nijitrack,
// MediaPipe, or VMC conventions, returning the number of handled messages.
func (c *MediaPipeController) IngestOSC(packet []byte) (int, error) {
	if len(packet) == 0 || len(packet)%4 != 0 {
		return 0, errors.New("invalid OSC packet framing")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.parseOSCLocked(packet, 0)
	return n, nil
}

// Step advances exponential smoothing for face blendshapes and 2D IK effectors,
// including smooth target-locking / pin-weight interpolation.
func (c *MediaPipeController) Step(dt float64) {
	if dt <= 0 || math.IsNaN(dt) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	blendAlpha := expAlpha(dt, c.cfg.BlendSmoothSec)
	for k, target := range c.rawBlends {
		prev := c.smoothBlends[k]
		c.smoothBlends[k] = prev + (target-prev)*blendAlpha
	}

	pinAlpha := expAlpha(dt, c.cfg.PinBlendSec)
	ikAlpha := expAlpha(dt, c.cfg.IKSmoothSec)
	for _, eff := range c.ik {
		eff.PinWeight += (eff.TargetPinWeight - eff.PinWeight) * pinAlpha
		if eff.PinWeight < 1e-4 && eff.TargetPinWeight == 0 {
			eff.PinWeight = 0
		} else if eff.PinWeight > 1-1e-4 && eff.TargetPinWeight == 1 {
			eff.PinWeight = 1
		}
		eff.PinWeight = clamp01(eff.PinWeight)

		desiredX := eff.Raw.X*(1.0-eff.PinWeight) + eff.PinPos.X*eff.PinWeight
		desiredY := eff.Raw.Y*(1.0-eff.PinWeight) + eff.PinPos.Y*eff.PinWeight
		desired := c.clampTargetLocked(Vec2{X: desiredX, Y: desiredY})

		eff.Current.X += (desired.X - eff.Current.X) * ikAlpha
		eff.Current.Y += (desired.Y - eff.Current.Y) * ikAlpha
		eff.Current = c.clampTargetLocked(eff.Current)
	}
}

// SetFaceBlendshape updates a raw face blendshape target value.
func (c *MediaPipeController) SetFaceBlendshape(name string, value float32) {
	if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setFaceBlendLocked(name, float64(value))
}

// SetHandLandmarks updates all 21 MediaPipe hand landmarks, classifies the hand
// gesture, and updates the corresponding 2D hand IK target.
func (c *MediaPipeController) SetHandLandmarks(side HandSide, landmarks [21]Vec3) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setHandLandmarksLocked(side, landmarks)
}

// SetHandGesture sets an explicit hand gesture and confidence in [0, 1].
func (c *MediaPipeController) SetHandGesture(side HandSide, gesture HandGesture, confidence float32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.handLocked(side)
	h.Gesture = normalizeGesture(string(gesture))
	h.GestureConfidence = float32(clamp01(float64(confidence)))
	h.Tracked = true
}

// SetIKTarget updates the live tracked 2D target for an IK effector.
func (c *MediaPipeController) SetIKTarget(name string, pos Vec2) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setIKRawLocked(name, pos)
}

// PinTarget locks an IK effector smoothly toward a fixed 2D position.
func (c *MediaPipeController) PinTarget(name string, pos Vec2) {
	c.mu.Lock()
	defer c.mu.Unlock()
	eff := c.ikLocked(name)
	eff.PinPos = c.clampTargetLocked(pos)
	eff.Pinned = true
	eff.TargetPinWeight = 1.0
}

// PinCurrent locks an IK effector at its current smoothed 2D position.
func (c *MediaPipeController) PinCurrent(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	eff := c.ikLocked(name)
	eff.PinPos = eff.Current
	eff.Pinned = true
	eff.TargetPinWeight = 1.0
}

// SetPinWeight sets a partial or full pin blend weight in [0, 1].
func (c *MediaPipeController) SetPinWeight(name string, weight float64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	eff := c.ikLocked(name)
	w := clamp01(weight)
	eff.TargetPinWeight = w
	eff.Pinned = w > 0
}

// UnpinTarget smoothly releases a pinned IK effector back to live tracking.
func (c *MediaPipeController) UnpinTarget(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	eff := c.ikLocked(name)
	eff.Pinned = false
	eff.TargetPinWeight = 0
}

// Hand returns a snapshot of the left or right hand state.
func (c *MediaPipeController) Hand(side HandSide) HandState {
	c.mu.Lock()
	defer c.mu.Unlock()
	if h, ok := c.hands[side]; ok {
		return *h
	}
	return HandState{}
}

// IKEffector returns a snapshot of a named 2D IK effector.
func (c *MediaPipeController) IKEffector(name string) (IKEffectorState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	eff, ok := c.ik[name]
	if !ok {
		return IKEffectorState{}, false
	}
	return *eff, true
}

// FaceBlendshapes returns a copy of the smoothed face blendshape map.
func (c *MediaPipeController) FaceBlendshapes() map[string]float32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]float32, len(c.smoothBlends))
	for k, v := range c.smoothBlends {
		out[k] = float32(v)
	}
	return out
}

// Parameters returns a flat parameter map combining IK targets, hand gestures,
// head orientation, and smoothed face blendshapes.
func (c *MediaPipeController) Parameters() map[string]float32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]float32, len(c.smoothBlends)+len(c.ik)*3+12)
	for k, v := range c.smoothBlends {
		out[k] = float32(v)
	}
	if c.hasHead {
		out["HeadRoll"] = c.headAngles[0]
		out["HeadPitch"] = c.headAngles[1]
		out["HeadYaw"] = c.headAngles[2]
	}
	for name, eff := range c.ik {
		out["ik."+name+".x"] = float32(eff.Current.X)
		out["ik."+name+".y"] = float32(eff.Current.Y)
		out["ik."+name+".pin"] = float32(eff.PinWeight)
	}
	emitHand := func(prefix string, h *HandState) {
		for _, g := range []HandGesture{GestureOpenPalm, GesturePeace, GestureFist, GestureThumbsUp, GesturePoint} {
			val := float32(0)
			if h.Tracked && h.Gesture == g {
				val = h.GestureConfidence
			}
			out[prefix+".gesture."+string(g)] = val
		}
	}
	emitHand("hand.L", c.hands[HandLeft])
	emitHand("hand.R", c.hands[HandRight])
	return out
}

// ApplyPose writes 2D IK effectors (as vec2 Pairs `IKHandL`, `IKHandR`, `IKLookAt`),
// hand gesture weights, and smoothed face channels into an Inochi2D Pose.
func (c *MediaPipeController) ApplyPose(pose inochi.Pose) {
	if pose == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if eff, ok := c.ik[IKTargetHandL]; ok {
		pose["IKHandL"] = inochi.Pair{float32(eff.Current.X), float32(eff.Current.Y)}
	}
	if eff, ok := c.ik[IKTargetHandR]; ok {
		pose["IKHandR"] = inochi.Pair{float32(eff.Current.X), float32(eff.Current.Y)}
	}
	if eff, ok := c.ik[IKTargetLookAt]; ok {
		pose["IKLookAt"] = inochi.Pair{float32(eff.Current.X), float32(eff.Current.Y)}
	}
	for k, v := range c.smoothBlends {
		pose[k] = inochi.Pair{float32(v), 0}
	}
	if h := c.hands[HandLeft]; h.Tracked && h.Gesture != GestureUnknown {
		pose["HandLGesture_"+string(h.Gesture)] = inochi.Pair{h.GestureConfidence, 0}
	}
	if h := c.hands[HandRight]; h.Tracked && h.Gesture != GestureUnknown {
		pose["HandRGesture_"+string(h.Gesture)] = inochi.Pair{h.GestureConfidence, 0}
	}
}

func (c *MediaPipeController) clampTargetLocked(v Vec2) Vec2 {
	if math.IsNaN(v.X) || math.IsInf(v.X, 0) {
		v.X = 0
	}
	if math.IsNaN(v.Y) || math.IsInf(v.Y, 0) {
		v.Y = 0
	}
	v.X = max(c.cfg.TargetMin.X, min(c.cfg.TargetMax.X, v.X))
	v.Y = max(c.cfg.TargetMin.Y, min(c.cfg.TargetMax.Y, v.Y))
	return v
}

func (c *MediaPipeController) ikLocked(name string) *IKEffectorState {
	eff, ok := c.ik[name]
	if !ok {
		eff = &IKEffectorState{Name: name}
		c.ik[name] = eff
	}
	return eff
}

func (c *MediaPipeController) handLocked(side HandSide) *HandState {
	if side != HandLeft && side != HandRight {
		side = HandRight
	}
	h, ok := c.hands[side]
	if !ok {
		h = &HandState{}
		c.hands[side] = h
	}
	return h
}

func (c *MediaPipeController) setFaceBlendLocked(name string, v float64) {
	if canon, ok := CanonicalARKitName(name); ok {
		name = canon
	}
	c.rawBlends[name] = clamp01(v)
}

func (c *MediaPipeController) setIKRawLocked(name string, pos Vec2) {
	eff := c.ikLocked(name)
	eff.Raw = c.clampTargetLocked(pos)
	eff.Tracked = true
}

func (c *MediaPipeController) setHandLandmarksLocked(side HandSide, landmarks [21]Vec3) {
	h := c.handLocked(side)
	h.Landmarks = landmarks
	h.HasLandmarks = true
	h.Tracked = true
	h.landmarkMask = (1 << 21) - 1
	// Palm center = midpoint of wrist (0) and middle MCP (9).
	h.Position = Vec3{
		X: 0.5 * (landmarks[0].X + landmarks[9].X),
		Y: 0.5 * (landmarks[0].Y + landmarks[9].Y),
		Z: 0.5 * (landmarks[0].Z + landmarks[9].Z),
	}
	h.Gesture, h.GestureConfidence = ClassifyHandGesture(landmarks)

	// Map MediaPipe [0, 1] image space to [-1, 1] 2D IK space (Y flipped upward).
	ikPos := Vec2{X: h.Position.X*2 - 1, Y: 1 - h.Position.Y*2}
	if side == HandLeft {
		c.setIKRawLocked(IKTargetHandL, ikPos)
	} else {
		c.setIKRawLocked(IKTargetHandR, ikPos)
	}
}

func (c *MediaPipeController) parseOSCLocked(b []byte, depth int) int {
	if depth > 8 || len(b) == 0 || len(b)%4 != 0 {
		return 0
	}
	addr, rest := oscString(b)
	if addr == "" {
		return 0
	}
	if addr == "#bundle" {
		if len(rest) < 8 {
			return 0
		}
		count := 0
		for rest = rest[8:]; len(rest) >= 4; {
			size := int(binary.BigEndian.Uint32(rest))
			rest = rest[4:]
			if size <= 0 || size > len(rest) {
				return count
			}
			count += c.parseOSCLocked(rest[:size], depth+1)
			rest = rest[size:]
		}
		return count
	}

	tags, args := oscString(rest)
	if !strings.HasPrefix(tags, ",") {
		return 0
	}

	readF32 := func(buf []byte) (float64, []byte, bool) {
		if len(buf) < 4 {
			return 0, nil, false
		}
		v := float64(math.Float32frombits(binary.BigEndian.Uint32(buf[:4])))
		if math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e5 {
			return 0, nil, false
		}
		return v, buf[4:], true
	}
	readI32 := func(buf []byte) (int32, []byte, bool) {
		if len(buf) < 4 {
			return 0, nil, false
		}
		return int32(binary.BigEndian.Uint32(buf[:4])), buf[4:], true
	}

	// Normalize /nijitrack/... and /mediapipe/... namespaces identically.
	normAddr := addr
	lower := strings.ToLower(addr)
	switch {
	case strings.HasPrefix(lower, "/nijitrack/"):
		normAddr = "/" + addr[len("/nijitrack/"):]
	case strings.HasPrefix(lower, "/mediapipe/"):
		normAddr = "/" + addr[len("/mediapipe/"):]
	}
	normLower := strings.ToLower(normAddr)

	switch {
	// Face blendshapes (VMC or nijitrack/mediapipe)
	case (addr == "/VMC/Ext/Blend/Val" || normLower == "/face/blend") && tags == ",sf":
		name, rem := oscString(args)
		if v, _, ok := readF32(rem); ok && name != "" {
			c.setFaceBlendLocked(name, v)
			return 1
		}
	case strings.HasPrefix(normLower, "/face/") && tags == ",f":
		name := normAddr[len("/face/"):]
		if name != "" && !strings.Contains(name, "/") {
			if v, _, ok := readF32(args); ok {
				c.setFaceBlendLocked(name, v)
				return 1
			}
		}

	// Head pose (VMC quaternion or nijitrack Euler/quaternion)
	case addr == "/VMC/Ext/Bone/Pos" && tags == ",sfffffff":
		bone, rem := oscString(args)
		if bone == "Head" && len(rem) == 28 {
			var vals [7]float64
			for i := 0; i < 7; i++ {
				v, next, ok := readF32(rem)
				if !ok {
					return 0
				}
				vals[i], rem = v, next
			}
			if ang := headAngles(-vals[5], vals[3], -vals[4], vals[6]); len(ang) == 3 {
				c.headAngles = [3]float32{ang[0], ang[1], ang[2]}
				c.hasHead = true
				return 1
			}
		}
	case normLower == "/face/head" && tags == ",fff":
		roll, r1, ok1 := readF32(args)
		pitch, r2, ok2 := readF32(r1)
		yaw, _, ok3 := readF32(r2)
		if ok1 && ok2 && ok3 {
			c.headAngles = [3]float32{float32(roll), float32(pitch), float32(yaw)}
			c.hasHead = true
			return 1
		}

	// Hand gesture: /hand/{left|right}/gesture ,s or ,sf
	case (normLower == "/hand/left/gesture" || normLower == "/hand/right/gesture") && (tags == ",s" || tags == ",sf"):
		side := HandLeft
		if strings.Contains(normLower, "/right/") {
			side = HandRight
		}
		gName, rem := oscString(args)
		conf := 1.0
		if tags == ",sf" {
			v, _, ok := readF32(rem)
			if !ok {
				return 0
			}
			conf = v
		}
		h := c.handLocked(side)
		h.Gesture = normalizeGesture(gName)
		h.GestureConfidence = float32(clamp01(conf))
		h.Tracked = true
		return 1

	// Hand single landmark: /hand/{left|right}/landmark ,ifff or ,iff
	case (normLower == "/hand/left/landmark" || normLower == "/hand/right/landmark") && (tags == ",ifff" || tags == ",iff"):
		side := HandLeft
		if strings.Contains(normLower, "/right/") {
			side = HandRight
		}
		idx, r1, ok0 := readI32(args)
		x, r2, ok1 := readF32(r1)
		y, r3, ok2 := readF32(r2)
		z := 0.0
		ok3 := true
		if tags == ",ifff" {
			z, _, ok3 = readF32(r3)
		}
		if ok0 && ok1 && ok2 && ok3 && idx >= 0 && idx < 21 {
			h := c.handLocked(side)
			h.Landmarks[idx] = Vec3{X: x, Y: y, Z: z}
			h.landmarkMask |= 1 << uint(idx)
			h.Tracked = true
			if h.landmarkMask == (1<<21)-1 {
				c.setHandLandmarksLocked(side, h.Landmarks)
			} else if idx == 0 || idx == 9 {
				h.Position = h.Landmarks[idx]
				ikPos := Vec2{X: x*2 - 1, Y: 1 - y*2}
				if side == HandLeft {
					c.setIKRawLocked(IKTargetHandL, ikPos)
				} else {
					c.setIKRawLocked(IKTargetHandR, ikPos)
				}
			}
			return 1
		}

	// Hand bulk 21 landmarks: /hand/{left|right}/landmarks ,fff...(63 floats)
	case (normLower == "/hand/left/landmarks" || normLower == "/hand/right/landmarks") && len(tags) == 64:
		side := HandLeft
		if strings.Contains(normLower, "/right/") {
			side = HandRight
		}
		var lms [21]Vec3
		rem := args
		for i := 0; i < 21; i++ {
			x, r1, ok1 := readF32(rem)
			y, r2, ok2 := readF32(r1)
			z, r3, ok3 := readF32(r2)
			if !ok1 || !ok2 || !ok3 {
				return 0
			}
			lms[i] = Vec3{X: x, Y: y, Z: z}
			rem = r3
		}
		c.setHandLandmarksLocked(side, lms)
		return 1

	// Hand palm/wrist position: /hand/{left|right}/pos ,ff or ,fff
	case (normLower == "/hand/left/pos" || normLower == "/hand/right/pos") && (tags == ",ff" || tags == ",fff"):
		side := HandLeft
		if strings.Contains(normLower, "/right/") {
			side = HandRight
		}
		x, r1, ok1 := readF32(args)
		y, r2, ok2 := readF32(r1)
		z := 0.0
		ok3 := true
		if tags == ",fff" {
			z, _, ok3 = readF32(r2)
		}
		if ok1 && ok2 && ok3 {
			h := c.handLocked(side)
			h.Position = Vec3{X: x, Y: y, Z: z}
			h.Tracked = true
			if side == HandLeft {
				c.setIKRawLocked(IKTargetHandL, Vec2{X: x, Y: y})
			} else {
				c.setIKRawLocked(IKTargetHandR, Vec2{X: x, Y: y})
			}
			return 1
		}

	// 2D IK targets & pin controls:
	//   /ik/<name> ,ff           -> set raw 2D target
	//   /ik/<name>/pin ,i or ,f  -> set pin weight (0 unpin, >0 pin at current)
	//   /ik/<name>/pin ,fff      -> set pin weight + explicit pin X, Y
	case strings.HasPrefix(normLower, "/ik/"):
		sub := normAddr[len("/ik/"):]
		if strings.HasSuffix(strings.ToLower(sub), "/pin") {
			targetName := canonicalIKName(sub[:len(sub)-len("/pin")])
			if targetName == "" {
				return 0
			}
			eff := c.ikLocked(targetName)
			switch tags {
			case ",i":
				v, _, ok := readI32(args)
				if !ok {
					return 0
				}
				if v != 0 {
					eff.PinPos = eff.Current
					eff.Pinned = true
					eff.TargetPinWeight = 1.0
				} else {
					eff.Pinned = false
					eff.TargetPinWeight = 0
				}
				return 1
			case ",f":
				w, _, ok := readF32(args)
				if !ok {
					return 0
				}
				w = clamp01(w)
				if w > 0 && !eff.Pinned {
					eff.PinPos = eff.Current
				}
				eff.TargetPinWeight = w
				eff.Pinned = w > 0
				return 1
			case ",fff":
				w, r1, ok1 := readF32(args)
				px, r2, ok2 := readF32(r1)
				py, _, ok3 := readF32(r2)
				if ok1 && ok2 && ok3 {
					w = clamp01(w)
					eff.PinPos = c.clampTargetLocked(Vec2{X: px, Y: py})
					eff.TargetPinWeight = w
					eff.Pinned = w > 0
					return 1
				}
			}
		} else if tags == ",ff" || tags == ",fff" {
			targetName := canonicalIKName(sub)
			x, r1, ok1 := readF32(args)
			y, _, ok2 := readF32(r1)
			if targetName != "" && ok1 && ok2 {
				c.setIKRawLocked(targetName, Vec2{X: x, Y: y})
				return 1
			}
		}
	}
	return 0
}

func canonicalIKName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "hand_l", "handl", "left_hand", "lefthand":
		return IKTargetHandL
	case "hand_r", "handr", "right_hand", "righthand":
		return IKTargetHandR
	case "look_at", "lookat", "gaze":
		return IKTargetLookAt
	default:
		return strings.TrimSpace(name)
	}
}

func normalizeGesture(name string) HandGesture {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "open_palm", "openpalm", "open", "palm":
		return GestureOpenPalm
	case "peace", "victory", "v":
		return GesturePeace
	case "fist", "closed_fist", "closedfist":
		return GestureFist
	case "thumbs_up", "thumbsup", "thumb_up":
		return GestureThumbsUp
	case "point", "pointing", "pointing_up", "index":
		return GesturePoint
	default:
		return GestureUnknown
	}
}

// ClassifyHandGesture classifies a 21-point MediaPipe hand landmark skeleton
// into one of the canonical gestures (`open_palm`, `peace`, `fist`, `thumbs_up`,
// `point`) along with a deterministic confidence score in [0, 1].
//
// MediaPipe 21-landmark indices:
//
//	0: Wrist
//	1-4: Thumb (CMC, MCP, IP, TIP)
//	5-8: Index (MCP, PIP, DIP, TIP)
//	9-12: Middle (MCP, PIP, DIP, TIP)
//	13-16: Ring (MCP, PIP, DIP, TIP)
//	17-20: Pinky (MCP, PIP, DIP, TIP)
func ClassifyHandGesture(lm [21]Vec3) (HandGesture, float32) {
	dist := func(a, b Vec3) float64 {
		dx, dy, dz := a.X-b.X, a.Y-b.Y, a.Z-b.Z
		return math.Sqrt(dx*dx + dy*dy + dz*dz)
	}

	palmScale := dist(lm[0], lm[9])
	if palmScale < 1e-6 {
		return GestureUnknown, 0
	}

	// A finger is extended when its tip is significantly farther from the wrist
	// than its PIP joint.
	fingerExtended := func(mcp, pip, tip int) (bool, float64) {
		dTip := dist(lm[0], lm[tip])
		dPip := dist(lm[0], lm[pip])
		dMcp := dist(lm[0], lm[mcp])
		ratio := dTip / max(dPip, 1e-6)
		ext := dTip > dPip*1.12 && dTip > dMcp*1.20
		return ext, ratio
	}

	idxExt, idxR := fingerExtended(5, 6, 8)
	midExt, midR := fingerExtended(9, 10, 12)
	rngExt, rngR := fingerExtended(13, 14, 16)
	pnkExt, pnkR := fingerExtended(17, 18, 20)

	// Thumb extension: tip (4) far from index MCP (5) and pinky MCP (17) relative to palm scale,
	// and tip farther from wrist than thumb IP (3).
	thumbTipFromPinky := dist(lm[4], lm[17])
	thumbIPFromPinky := dist(lm[3], lm[17])
	thumbTipFromIndex := dist(lm[4], lm[5])
	thumbExt := thumbTipFromPinky > thumbIPFromPinky*1.08 && thumbTipFromIndex > palmScale*0.42

	switch {
	case idxExt && midExt && rngExt && pnkExt && thumbExt:
		conf := clamp01(0.75 + 0.06*(idxR+midR+rngR+pnkR-4.0))
		return GestureOpenPalm, float32(conf)
	case idxExt && midExt && !rngExt && !pnkExt:
		conf := clamp01(0.80 + 0.08*(idxR+midR-2.0))
		return GesturePeace, float32(conf)
	case idxExt && !midExt && !rngExt && !pnkExt:
		conf := clamp01(0.82 + 0.10*(idxR-1.0))
		return GesturePoint, float32(conf)
	case !idxExt && !midExt && !rngExt && !pnkExt && thumbExt:
		// Confirm thumb points away from the closed fingers (upward or outward).
		conf := clamp01(0.78 + 0.15*(thumbTipFromIndex/palmScale))
		return GestureThumbsUp, float32(conf)
	case !idxExt && !midExt && !rngExt && !pnkExt && !thumbExt:
		return GestureFist, 0.90
	default:
		return GestureUnknown, 0
	}
}
