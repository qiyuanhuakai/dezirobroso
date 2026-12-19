package pet

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"sync"

	"dezirobroso/internal/inochi"
)

// ARKit52Names lists all 52 canonical Apple ARKit FACS blendshape keys.
var ARKit52Names = []string{
	"browDownLeft", "browDownRight", "browInnerUp", "browOuterUpLeft", "browOuterUpRight",
	"cheekPuff", "cheekSquintLeft", "cheekSquintRight",
	"eyeBlinkLeft", "eyeBlinkRight", "eyeLookDownLeft", "eyeLookDownRight",
	"eyeLookInLeft", "eyeLookInRight", "eyeLookOutLeft", "eyeLookOutRight",
	"eyeLookUpLeft", "eyeLookUpRight", "eyeSquintLeft", "eyeSquintRight",
	"eyeWideLeft", "eyeWideRight",
	"jawForward", "jawLeft", "jawOpen", "jawRight",
	"mouthClose", "mouthDimpleLeft", "mouthDimpleRight", "mouthFrownLeft", "mouthFrownRight",
	"mouthFunnel", "mouthLeft", "mouthLowerDownLeft", "mouthLowerDownRight",
	"mouthPressLeft", "mouthPressRight", "mouthPucker", "mouthRight",
	"mouthRollLower", "mouthRollUpper", "mouthShrugLower", "mouthShrugUpper",
	"mouthSmileLeft", "mouthSmileRight", "mouthStretchLeft", "mouthStretchRight",
	"mouthUpperUpLeft", "mouthUpperUpRight",
	"noseSneerLeft", "noseSneerRight",
	"tongueOut",
}

var arkitCanonical = func() map[string]string {
	m := make(map[string]string, len(ARKit52Names))
	for _, n := range ARKit52Names {
		m[strings.ToLower(n)] = n
	}
	return m
}()

// CanonicalARKitName normalizes a blendshape name (case-insensitively) to its
// canonical ARKit-52 key.
func CanonicalARKitName(name string) (string, bool) {
	c, ok := arkitCanonical[strings.ToLower(strings.TrimSpace(name))]
	return c, ok
}

// BlendCurve shapes a single [0, 1] FACS blendshape value with deadzone,
// sensitivity gain, and a non-linear power curve.
type BlendCurve struct {
	// Deadzone zeroes values below this threshold and rescales the remainder to [0, 1].
	Deadzone float64
	// Sensitivity multiplies the shaped value before clamping to [0, 1].
	Sensitivity float64
	// Exponent applies a gamma curve: 1.0 linear, >1 softens small motions, <1 boosts sensitivity.
	Exponent float64
}

// Apply evaluates the curve on a raw blendshape float in [0, 1].
func (c BlendCurve) Apply(raw float64) float64 {
	v := clamp01(raw)
	dz := c.Deadzone
	if dz < 0 || math.IsNaN(dz) {
		dz = 0
	} else if dz >= 0.99 {
		dz = 0.99
	}
	if v <= dz {
		return 0
	}
	v = (v - dz) / (1.0 - dz)

	exp := c.Exponent
	if exp <= 0 || math.IsNaN(exp) {
		exp = 1
	}
	if exp != 1 {
		v = math.Pow(v, exp)
	}

	sens := c.Sensitivity
	if sens <= 0 || math.IsNaN(sens) {
		sens = 1
	}
	return clamp01(v * sens)
}

// VBridgerConfig tunes ARKit-52 curve shaping, smoothing, and asymmetric cross-mixing.
type VBridgerConfig struct {
	// DefaultCurve is used for any ARKit blendshape without an explicit Curves entry.
	DefaultCurve BlendCurve
	// Curves overrides per-ARKit blendshape shaping (e.g. "jawOpen", "mouthSmileLeft").
	Curves map[string]BlendCurve
	// SmoothingSec is the EMA smoothing time constant in seconds.
	SmoothingSec float64
	// JawCloseCancel determines how strongly mouthClose cancels jawOpen (default 0.85).
	JawCloseCancel float64
	// SmileAsymmetryGain weights left/right smile asymmetry into MouthX (default 0.25).
	SmileAsymmetryGain float64
	// BrowInnerWeight, BrowOuterWeight, BrowDownWeight weight vertical brow mixing.
	BrowInnerWeight float64
	BrowOuterWeight float64
	BrowDownWeight  float64
	// EyeSquintBlinkCross mixes eyeSquint slightly into smiling blink closure.
	EyeSquintBlinkCross float64
}

// DefaultVBridgerConfig returns expressive VBridger-style defaults.
func DefaultVBridgerConfig() VBridgerConfig {
	return VBridgerConfig{
		DefaultCurve: BlendCurve{
			Deadzone:    0.02,
			Sensitivity: 1.0,
			Exponent:    1.0,
		},
		Curves: map[string]BlendCurve{
			"jawOpen":         {Deadzone: 0.03, Sensitivity: 1.15, Exponent: 0.90},
			"mouthSmileLeft":  {Deadzone: 0.02, Sensitivity: 1.10, Exponent: 0.95},
			"mouthSmileRight": {Deadzone: 0.02, Sensitivity: 1.10, Exponent: 0.95},
			"mouthPucker":     {Deadzone: 0.03, Sensitivity: 1.10, Exponent: 1.05},
			"mouthFunnel":     {Deadzone: 0.03, Sensitivity: 1.10, Exponent: 1.0},
			"cheekPuff":       {Deadzone: 0.04, Sensitivity: 1.20, Exponent: 1.05},
		},
		SmoothingSec:        0.045,
		JawCloseCancel:      0.85,
		SmileAsymmetryGain:  0.25,
		BrowInnerWeight:     0.65,
		BrowOuterWeight:     0.55,
		BrowDownWeight:      0.95,
		EyeSquintBlinkCross: 0.15,
	}
}

func (c VBridgerConfig) normalized() VBridgerConfig {
	d := DefaultVBridgerConfig()
	if c.DefaultCurve.Sensitivity <= 0 || math.IsNaN(c.DefaultCurve.Sensitivity) {
		c.DefaultCurve.Sensitivity = d.DefaultCurve.Sensitivity
	}
	if c.DefaultCurve.Exponent <= 0 || math.IsNaN(c.DefaultCurve.Exponent) {
		c.DefaultCurve.Exponent = d.DefaultCurve.Exponent
	}
	if c.DefaultCurve.Deadzone < 0 || math.IsNaN(c.DefaultCurve.Deadzone) {
		c.DefaultCurve.Deadzone = d.DefaultCurve.Deadzone
	}
	if c.SmoothingSec < 0 || math.IsNaN(c.SmoothingSec) {
		c.SmoothingSec = d.SmoothingSec
	}
	if c.JawCloseCancel <= 0 || math.IsNaN(c.JawCloseCancel) {
		c.JawCloseCancel = d.JawCloseCancel
	}
	if c.SmileAsymmetryGain < 0 || math.IsNaN(c.SmileAsymmetryGain) {
		c.SmileAsymmetryGain = d.SmileAsymmetryGain
	}
	if c.BrowInnerWeight <= 0 || math.IsNaN(c.BrowInnerWeight) {
		c.BrowInnerWeight = d.BrowInnerWeight
	}
	if c.BrowOuterWeight <= 0 || math.IsNaN(c.BrowOuterWeight) {
		c.BrowOuterWeight = d.BrowOuterWeight
	}
	if c.BrowDownWeight <= 0 || math.IsNaN(c.BrowDownWeight) {
		c.BrowDownWeight = d.BrowDownWeight
	}
	if c.EyeSquintBlinkCross < 0 || math.IsNaN(c.EyeSquintBlinkCross) {
		c.EyeSquintBlinkCross = d.EyeSquintBlinkCross
	}
	curves := make(map[string]BlendCurve, len(c.Curves))
	for k, v := range c.Curves {
		if canon, ok := CanonicalARKitName(k); ok {
			curves[canon] = v
		} else {
			curves[k] = v
		}
	}
	c.Curves = curves
	return c
}

// VBridgerMixer transforms raw ARKit-52 FACS blendshapes into smoothed,
// asymmetrically cross-mixed Inochi2D facial parameters.
type VBridgerMixer struct {
	mu       sync.Mutex
	cfg      VBridgerConfig
	smoothed map[string]float64
	params   map[string]float32
}

// NewVBridgerMixer constructs an ARKit-52 VBridgerMixer.
func NewVBridgerMixer(cfg VBridgerConfig) *VBridgerMixer {
	m := &VBridgerMixer{
		cfg:      cfg.normalized(),
		smoothed: make(map[string]float64, len(ARKit52Names)),
		params:   make(map[string]float32, 32),
	}
	m.recomputeLocked()
	return m
}

// Reset zeroes all smoothed blendshapes and output parameters.
func (m *VBridgerMixer) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.smoothed {
		delete(m.smoothed, k)
	}
	m.recomputeLocked()
}

// Update ingests a map of raw ARKit-52 blendshapes, applies curves and exponential
// smoothing over dt seconds, and returns the computed Inochi2D parameter map.
func (m *VBridgerMixer) Update(raw map[string]float32, dt float64) map[string]float32 {
	m.mu.Lock()
	defer m.mu.Unlock()

	alpha := 1.0
	if m.cfg.SmoothingSec > 0 && dt > 0 {
		alpha = expAlpha(dt, m.cfg.SmoothingSec)
	}

	// Normalize incoming keys to canonical ARKit-52 names.
	incoming := make(map[string]float64, len(raw))
	for k, v := range raw {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			continue
		}
		if canon, ok := CanonicalARKitName(k); ok {
			incoming[canon] = float64(v)
		}
	}

	for _, name := range ARKit52Names {
		val, present := incoming[name]
		if !present {
			// Hold existing target at 0 only if no value was provided when smoothing toward rest,
			// or decay toward 0 if previously active.
			val = 0
		}
		curve := m.cfg.DefaultCurve
		if custom, ok := m.cfg.Curves[name]; ok {
			curve = custom
		}
		shaped := curve.Apply(val)
		prev := m.smoothed[name]
		m.smoothed[name] = prev + (shaped-prev)*alpha
	}

	m.recomputeLocked()
	return m.cloneParamsLocked()
}

// UpdateJSON decodes a JSON ARKit-52 payload and runs Update.
func (m *VBridgerMixer) UpdateJSON(data []byte, dt float64) (map[string]float32, error) {
	raw, err := DecodeVBridgerJSON(data)
	if err != nil {
		return nil, err
	}
	return m.Update(raw, dt), nil
}

// UpdateOSC decodes an OSC ARKit-52 packet (single message or #bundle) and runs Update.
func (m *VBridgerMixer) UpdateOSC(packet []byte, dt float64) (map[string]float32, error) {
	raw, err := DecodeVBridgerOSC(packet)
	if err != nil {
		return nil, err
	}
	return m.Update(raw, dt), nil
}

// Parameters returns a copy of the latest mixed Inochi2D parameter map.
func (m *VBridgerMixer) Parameters() map[string]float32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cloneParamsLocked()
}

// ApplyPose writes the mixed VBridger parameters into an Inochi2D Pose.
func (m *VBridgerMixer) ApplyPose(pose inochi.Pose) {
	if pose == nil {
		return
	}
	for k, v := range m.Parameters() {
		pose[k] = inochi.Pair{v, 0}
	}
}

// ToSample returns an inochi.Sample containing both the smoothed ARKit weights
// and the mixed Inochi2D Pose.
func (m *VBridgerMixer) ToSample() inochi.Sample {
	m.mu.Lock()
	defer m.mu.Unlock()
	weights := make(map[string]float32, len(m.smoothed))
	for k, v := range m.smoothed {
		if v > 0 {
			weights[k] = float32(v)
		}
	}
	pose := make(inochi.Pose, len(m.params))
	for k, v := range m.params {
		pose[k] = inochi.Pair{v, 0}
	}
	return inochi.Sample{
		Weights: weights,
		Pose:    pose,
	}
}

func (m *VBridgerMixer) cloneParamsLocked() map[string]float32 {
	out := make(map[string]float32, len(m.params))
	for k, v := range m.params {
		out[k] = v
	}
	return out
}

func (m *VBridgerMixer) get(name string) float64 {
	return m.smoothed[name]
}

func (m *VBridgerMixer) recomputeLocked() {
	g := m.get

	jawOpen := g("jawOpen")
	jawForward := g("jawForward")
	jawLeft := g("jawLeft")
	jawRight := g("jawRight")

	mouthClose := g("mouthClose")
	mouthFunnel := g("mouthFunnel")
	mouthPucker := g("mouthPucker")
	mouthLeft := g("mouthLeft")
	mouthRight := g("mouthRight")
	smileL := g("mouthSmileLeft")
	smileR := g("mouthSmileRight")
	frownL := g("mouthFrownLeft")
	frownR := g("mouthFrownRight")
	dimpleL := g("mouthDimpleLeft")
	dimpleR := g("mouthDimpleRight")
	stretchL := g("mouthStretchLeft")
	stretchR := g("mouthStretchRight")
	pressL := g("mouthPressLeft")
	pressR := g("mouthPressRight")
	shrugU := g("mouthShrugUpper")
	shrugL := g("mouthShrugLower")
	rollU := g("mouthRollUpper")
	rollL := g("mouthRollLower")
	upperUp := 0.5 * (g("mouthUpperUpLeft") + g("mouthUpperUpRight"))
	lowerDown := 0.5 * (g("mouthLowerDownLeft") + g("mouthLowerDownRight"))

	cheekPuff := g("cheekPuff")
	cheekSquintL := g("cheekSquintLeft")
	cheekSquintR := g("cheekSquintRight")
	tongueOut := g("tongueOut")

	blinkL := g("eyeBlinkLeft")
	blinkR := g("eyeBlinkRight")
	squintL := g("eyeSquintLeft")
	squintR := g("eyeSquintRight")
	wideL := g("eyeWideLeft")
	wideR := g("eyeWideRight")

	browInnerUp := g("browInnerUp")
	browOuterL := g("browOuterUpLeft")
	browOuterR := g("browOuterUpRight")
	browDownL := g("browDownLeft")
	browDownR := g("browDownRight")

	// Cross-mixed MouthOpen: jawOpen cancelled by mouthClose & lip press,
	// subtly assisted by funnel/lip separation.
	lipPress := 0.5 * (pressL + pressR)
	mouthOpen := clamp01(jawOpen*(1.0-m.cfg.JawCloseCancel*mouthClose)*(1.0-0.35*lipPress) + 0.12*mouthFunnel + 0.08*(upperUp+lowerDown))

	// Cross-mixed MouthForm in [-1, 1]: smile/dimple positive, frown/pucker negative.
	avgSmile := 0.5 * (smileL + smileR)
	avgFrown := 0.5 * (frownL + frownR)
	avgDimple := 0.5 * (dimpleL + dimpleR)
	avgStretch := 0.5 * (stretchL + stretchR)
	mouthForm := Clamp(avgSmile + 0.25*avgDimple + 0.15*avgStretch - avgFrown - 0.55*mouthPucker - 0.15*mouthFunnel)

	// Asymmetric horizontal mouth shift MouthX in [-1, 1].
	jawX := Clamp(jawRight - jawLeft)
	mouthX := Clamp((mouthRight - mouthLeft) + 0.45*jawX + m.cfg.SmileAsymmetryGain*(smileR-smileL) - 0.15*(frownR-frownL))

	// Pucker attenuates slightly when jaw is wide open (anatomical lip tension).
	effectivePucker := clamp01(mouthPucker * (1.0 - 0.35*jawOpen))

	// Asymmetric vertical brows in [-1, 1]: BrowYL and BrowYR respond independently
	// to left/right outer-up and down channels while sharing browInnerUp.
	browYL := Clamp(m.cfg.BrowInnerWeight*browInnerUp + m.cfg.BrowOuterWeight*browOuterL - m.cfg.BrowDownWeight*browDownL)
	browYR := Clamp(m.cfg.BrowInnerWeight*browInnerUp + m.cfg.BrowOuterWeight*browOuterR - m.cfg.BrowDownWeight*browDownR)

	// Asymmetric brow tilt/form in [-1, 1] (+ worried/raised inner, - angry/lowered inner).
	browFormL := Clamp(0.75*browInnerUp - 0.55*browOuterL - 0.70*browDownL)
	browFormR := Clamp(0.75*browInnerUp - 0.55*browOuterR - 0.70*browDownR)

	// Eye blink + squint cross-mix (keeps wide-eye suppression).
	eyeBlinkL := clamp01(blinkL + m.cfg.EyeSquintBlinkCross*squintL*(1.0-wideL))
	eyeBlinkR := clamp01(blinkR + m.cfg.EyeSquintBlinkCross*squintR*(1.0-wideR))

	// Eye gaze in [-1, 1].
	eyeX := Clamp(0.5 * ((g("eyeLookOutRight") - g("eyeLookInRight")) + (g("eyeLookInLeft") - g("eyeLookOutLeft"))))
	eyeY := Clamp(0.5 * ((g("eyeLookUpLeft") + g("eyeLookUpRight")) - (g("eyeLookDownLeft") + g("eyeLookDownRight"))))

	m.params["MouthOpen"] = float32(mouthOpen)
	m.params["MouthForm"] = float32(mouthForm)
	m.params["MouthX"] = float32(mouthX)
	m.params["MouthPucker"] = float32(effectivePucker)
	m.params["MouthFunnel"] = float32(mouthFunnel)
	m.params["MouthSmileL"] = float32(smileL)
	m.params["MouthSmileR"] = float32(smileR)
	m.params["MouthFrownL"] = float32(frownL)
	m.params["MouthFrownR"] = float32(frownR)
	m.params["MouthShrugUpper"] = float32(shrugU)
	m.params["MouthShrugLower"] = float32(shrugL)
	m.params["MouthPress"] = float32(lipPress)
	m.params["MouthRoll"] = float32(0.5 * (rollU + rollL))
	m.params["JawOpen"] = float32(jawOpen)
	m.params["JawForward"] = float32(jawForward)
	m.params["JawX"] = float32(jawX)
	m.params["CheekPuff"] = float32(cheekPuff)
	m.params["CheekSquintL"] = float32(cheekSquintL)
	m.params["CheekSquintR"] = float32(cheekSquintR)
	m.params["TongueOut"] = float32(tongueOut)
	m.params["EyeBlinkL"] = float32(eyeBlinkL)
	m.params["EyeBlinkR"] = float32(eyeBlinkR)
	m.params["EyeSquintL"] = float32(squintL)
	m.params["EyeSquintR"] = float32(squintR)
	m.params["EyeWideL"] = float32(wideL)
	m.params["EyeWideR"] = float32(wideR)
	m.params["EyeX"] = float32(eyeX)
	m.params["EyeY"] = float32(eyeY)
	m.params["BrowYL"] = float32(browYL)
	m.params["BrowYR"] = float32(browYR)
	m.params["BrowFormL"] = float32(browFormL)
	m.params["BrowFormR"] = float32(browFormR)
	m.params["NoseSneerL"] = float32(g("noseSneerLeft"))
	m.params["NoseSneerR"] = float32(g("noseSneerRight"))
}

// DecodeVBridgerJSON decodes ARKit-52 blendshape payloads from common JSON shapes:
//   - Flat object: {"jawOpen": 0.6, "mouthSmileLeft": 0.4}
//   - Wrapped object: {"blendshapes": {...}} or {"weights": {...}}
//   - Array envelope: {"blendshapes": [{"k":"jawOpen","v":0.6}]} or [{"name":"jawOpen","value":0.6}]
func DecodeVBridgerJSON(data []byte) (map[string]float32, error) {
	if len(data) == 0 {
		return nil, errors.New("empty VBridger JSON payload")
	}
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	out := make(map[string]float32)
	extract := func(obj map[string]any) {
		for k, v := range obj {
			num, ok := v.(float64)
			if !ok {
				continue
			}
			if canon, ok := CanonicalARKitName(k); ok {
				out[canon] = float32(num)
			}
		}
	}
	extractList := func(list []any) {
		for _, item := range list {
			entry, ok := item.(map[string]any)
			if !ok {
				continue
			}
			var key string
			if s, ok := entry["k"].(string); ok {
				key = s
			} else if s, ok := entry["name"].(string); ok {
				key = s
			} else if s, ok := entry["key"].(string); ok {
				key = s
			}
			var val float64
			var hasVal bool
			if n, ok := entry["v"].(float64); ok {
				val, hasVal = n, true
			} else if n, ok := entry["value"].(float64); ok {
				val, hasVal = n, true
			}
			if hasVal {
				if canon, ok := CanonicalARKitName(key); ok {
					out[canon] = float32(val)
				}
			}
		}
	}

	switch typed := root.(type) {
	case map[string]any:
		extract(typed)
		for _, wrapperKey := range []string{"blendshapes", "weights", "BlendShapes", "data"} {
			if sub, ok := typed[wrapperKey]; ok {
				switch s := sub.(type) {
				case map[string]any:
					extract(s)
				case []any:
					extractList(s)
				}
			}
		}
	case []any:
		extractList(typed)
	default:
		return nil, errors.New("unsupported VBridger JSON structure")
	}
	if len(out) == 0 {
		return nil, errors.New("no recognized ARKit-52 blendshapes in JSON")
	}
	return out, nil
}

// DecodeVBridgerOSC parses an OSC packet (single message or #bundle) for
// VBridger / VMC / ARKit-52 blendshape messages.
// Supported address patterns:
//   - /VMC/Ext/Blend/Val ,sf <name> <val>
//   - /VBridger/Blend or /vbridger/blend ,sf <name> <val>
//   - /ARKit/<name>, /arkit/<name>, /vbridger/<name>, /face/<name> ,f <val>
func DecodeVBridgerOSC(packet []byte) (map[string]float32, error) {
	if len(packet) == 0 || len(packet)%4 != 0 {
		return nil, errors.New("invalid OSC packet framing")
	}
	out := make(map[string]float32)
	parseVBridgerOSC(packet, 0, out)
	if len(out) == 0 {
		return nil, errors.New("no recognized ARKit-52 blendshapes in OSC packet")
	}
	return out, nil
}

func parseVBridgerOSC(b []byte, depth int, out map[string]float32) {
	if depth > 8 || len(b) == 0 || len(b)%4 != 0 {
		return
	}
	addr, rest := oscString(b)
	if addr == "" {
		return
	}
	if addr == "#bundle" {
		if len(rest) < 8 {
			return
		}
		for rest = rest[8:]; len(rest) >= 4; {
			size := int(binary.BigEndian.Uint32(rest))
			rest = rest[4:]
			if size <= 0 || size > len(rest) {
				return
			}
			parseVBridgerOSC(rest[:size], depth+1, out)
			rest = rest[size:]
		}
		return
	}

	tags, args := oscString(rest)
	readF32 := func(buf []byte) (float32, bool) {
		if len(buf) < 4 {
			return 0, false
		}
		v := math.Float32frombits(binary.BigEndian.Uint32(buf[:4]))
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || math.Abs(float64(v)) > 1e4 {
			return 0, false
		}
		return v, true
	}

	lowerAddr := strings.ToLower(addr)
	switch {
	case (addr == "/VMC/Ext/Blend/Val" || lowerAddr == "/vbridger/blend") && tags == ",sf":
		name, rem := oscString(args)
		if v, ok := readF32(rem); ok {
			if canon, ok := CanonicalARKitName(name); ok {
				out[canon] = v
			}
		}
	case tags == ",f":
		for _, prefix := range []string{"/arkit/", "/vbridger/", "/face/", "/ht/blend/"} {
			if strings.HasPrefix(lowerAddr, prefix) {
				name := addr[len(prefix):]
				if v, ok := readF32(args); ok {
					if canon, ok := CanonicalARKitName(name); ok {
						out[canon] = v
					}
				}
				break
			}
		}
	}
}
