package pet

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"dezirobroso/internal/inochi"
)

func synthFormantPCM(sampleRate, numSamples int, f1, f2, amp float64) []float32 {
	out := make([]float32, numSamples)
	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		v := amp * (0.55*math.Sin(2*math.Pi*f1*t) + 0.45*math.Sin(2*math.Pi*f2*t))
		out[i] = float32(v)
	}
	return out
}

func oscMessage(addr, tags string, args ...any) []byte {
	pad := func(b []byte, s string) []byte {
		b = append(b, s...)
		b = append(b, make([]byte, 4-len(s)%4)...)
		return b
	}
	var msg []byte
	msg = pad(msg, addr)
	msg = pad(msg, tags)
	for _, a := range args {
		switch v := a.(type) {
		case string:
			msg = pad(msg, v)
		case float32:
			msg = binary.BigEndian.AppendUint32(msg, math.Float32bits(v))
		case float64:
			msg = binary.BigEndian.AppendUint32(msg, math.Float32bits(float32(v)))
		case int32:
			msg = binary.BigEndian.AppendUint32(msg, uint32(v))
		case int:
			msg = binary.BigEndian.AppendUint32(msg, uint32(int32(v)))
		default:
			panic("unsupported OSC arg type")
		}
	}
	return msg
}

func oscBundle(packets ...[]byte) []byte {
	var b []byte
	b = append(b, "#bundle\x00"...)
	b = append(b, make([]byte, 8)...) // timetag
	for _, p := range packets {
		b = binary.BigEndian.AppendUint32(b, uint32(len(p)))
		b = append(b, p...)
	}
	return b
}

func TestMotionSyncVowelsAndEnvelope(t *testing.T) {
	const sr = 48000
	const frameLen = 1024 // ~21.3ms

	// 1. Noise gate suppresses silence / low background hum.
	p := NewMotionSyncProcessor(DefaultMotionSyncConfig())
	quiet := synthFormantPCM(sr, frameLen, 400, 900, 0.005)
	for i := 0; i < 10; i++ {
		f := p.ProcessFloat32(quiet, sr)
		if f.Speaking || f.MouthOpen != 0 {
			t.Fatalf("expected gated silence, got %+v", f)
		}
	}

	// 2. Verify all 5 cardinal vowels via synthetic (F1, F2) formant pairs.
	cases := []struct {
		vowel    string
		f1, f2   float64
		wantForm int // +1 positive (spread), -1 negative (rounded), 0 neutral
	}{
		{"A", 750, 1220, 0},
		{"I", 300, 2250, +1},
		{"U", 310, 840, -1},
		{"E", 520, 2000, +1},
		{"O", 510, 860, -1},
	}

	for _, tc := range cases {
		proc := NewMotionSyncProcessor(DefaultMotionSyncConfig())
		pcm := synthFormantPCM(sr, frameLen, tc.f1, tc.f2, 0.35)
		var frame MotionSyncFrame
		for i := 0; i < 18; i++ {
			frame = proc.ProcessFloat32(pcm, sr)
		}
		if !frame.Speaking || frame.MouthOpen < 0.35 {
			t.Fatalf("vowel %s: expected active mouth open, got %+v", tc.vowel, frame)
		}
		if frame.DominantVowel != tc.vowel {
			t.Fatalf("vowel %s: got dominant %q (vowels=%+v)", tc.vowel, frame.DominantVowel, frame.Vowels)
		}
		if tc.wantForm > 0 && frame.MouthForm <= 0.2 {
			t.Fatalf("vowel %s: expected positive MouthForm (spread), got %f", tc.vowel, frame.MouthForm)
		}
		if tc.wantForm < 0 && frame.MouthForm >= -0.2 {
			t.Fatalf("vowel %s: expected negative MouthForm (rounded), got %f", tc.vowel, frame.MouthForm)
		}
	}

	// 3. Verify asymmetric attack (faster) vs release (slower) envelope.
	cfg := DefaultMotionSyncConfig()
	cfg.AttackSec = 0.02
	cfg.ReleaseSec = 0.14
	env := NewMotionSyncProcessor(cfg)
	loud := synthFormantPCM(sr, frameLen, 750, 1220, 0.45)
	silence := make([]float32, frameLen)

	firstAttack := env.ProcessFloat32(loud, sr)
	var peak MotionSyncFrame
	for i := 0; i < 20; i++ {
		peak = env.ProcessFloat32(loud, sr)
	}
	firstRelease := env.ProcessFloat32(silence, sr)
	attackStep := firstAttack.MouthOpen
	releaseDrop := peak.MouthOpen - firstRelease.MouthOpen
	if attackStep <= releaseDrop {
		t.Fatalf("expected faster attack than release: attackStep=%f releaseDrop=%f (peak=%f)", attackStep, releaseDrop, peak.MouthOpen)
	}
	// After extended silence, mouth closes back near 0.
	var closed MotionSyncFrame
	for i := 0; i < 40; i++ {
		closed = env.ProcessFloat32(silence, sr)
	}
	if closed.MouthOpen > 0.02 {
		t.Fatalf("expected mouth to close on silence, got %f", closed.MouthOpen)
	}

	// 4. Verify int16 input parity and ApplyPose.
	pFloat := NewMotionSyncProcessor(DefaultMotionSyncConfig())
	pInt := NewMotionSyncProcessor(DefaultMotionSyncConfig())
	i16 := make([]int16, frameLen)
	for i, s := range loud {
		i16[i] = int16(s * 32767)
	}
	ff := pFloat.ProcessFloat32(loud, sr)
	fi := pInt.ProcessInt16(i16, sr)
	if math.Abs(float64(ff.MouthOpen-fi.MouthOpen)) > 0.002 || ff.DominantVowel != fi.DominantVowel {
		t.Fatalf("int16/float32 mismatch: float=%+v int16=%+v", ff, fi)
	}
	pose := inochi.Pose{}
	pInt.ApplyPose(pose)
	if pose["MouthOpen"][0] != fi.MouthOpen || pose["VowelA"][0] != fi.Vowels.A {
		t.Fatalf("ApplyPose mismatch: %v", pose)
	}

	// 5. Verify high-ZCR sibilant attenuates MouthOpen vs voiced vowel of equal RMS.
	voicedProc := NewMotionSyncProcessor(DefaultMotionSyncConfig())
	sibProc := NewMotionSyncProcessor(DefaultMotionSyncConfig())
	sib := make([]float32, frameLen)
	// Alternating high-frequency 10 kHz / 4 kHz signal with high ZCR.
	for i := 0; i < frameLen; i++ {
		t := float64(i) / float64(sr)
		sib[i] = float32(0.32 * math.Sin(2*math.Pi*9000*t))
	}
	voiced := make([]float32, frameLen)
	for i := 0; i < frameLen; i++ {
		t := float64(i) / float64(sr)
		voiced[i] = float32(0.32 * math.Sin(2*math.Pi*750*t))
	}
	var vf, sf MotionSyncFrame
	for i := 0; i < 15; i++ {
		vf = voicedProc.ProcessFloat32(voiced, sr)
		sf = sibProc.ProcessFloat32(sib, sr)
	}
	if sf.ZCR <= 0.30 || sf.MouthOpen >= vf.MouthOpen {
		t.Fatalf("expected sibilant ZCR dampening: voiced=%+v sib=%+v", vf, sf)
	}
}

func TestDisplayLightSmoothingClampsAndImage(t *testing.T) {
	cfg := DefaultDisplayLightConfig()
	cfg.SmoothingSec = 0.25
	cfg.LuminanceFloor = 0.30
	cfg.LuminanceCeiling = 0.85
	cfg.MaxSaturation = 0.50

	ctrl := NewDisplayLightController(cfg)

	// 1. RGB shift smoothing: start warm orange, shift smoothly to cool blue.
	warm := RGB{R: 1.0, G: 0.45, B: 0.10}
	cool := RGB{R: 0.10, G: 0.45, B: 1.0}
	ctrl.Snap(warm)
	s0 := ctrl.State()
	if s0.MultiplyTint.R <= s0.MultiplyTint.B {
		t.Fatalf("expected warm tint R>B, got %+v", s0.MultiplyTint)
	}

	// One short frame moves partway toward cool, not instantly.
	s1 := ctrl.UpdateRGB(cool, 0.05)
	if !(s1.SmoothedRGB.R < s0.SmoothedRGB.R && s1.SmoothedRGB.B > s0.SmoothedRGB.B) {
		t.Fatalf("expected gradual RGB shift from %+v to %+v", s0.SmoothedRGB, s1.SmoothedRGB)
	}
	if s1.SmoothedRGB.B >= 0.80 {
		t.Fatalf("expected temporal EMA lag, jumped too fast: %+v", s1.SmoothedRGB)
	}

	// Converge over 2.5 seconds.
	var sFinal DisplayLightState
	for i := 0; i < 100; i++ {
		sFinal = ctrl.UpdateRGB(cool, 0.025)
	}
	if sFinal.MultiplyTint.B <= sFinal.MultiplyTint.R || sFinal.ScreenTint.B <= sFinal.ScreenTint.R {
		t.Fatalf("expected converged cool multiply & screen tints B>R, got mult=%+v scr=%+v", sFinal.MultiplyTint, sFinal.ScreenTint)
	}

	// 2. Luminance floor & ceiling and saturation cap.
	dark := ctrl.Snap(RGB{R: 0, G: 0, B: 0})
	if dark.Luminance < cfg.LuminanceFloor-1e-6 {
		t.Fatalf("luminance floor violated: got %f < %f", dark.Luminance, cfg.LuminanceFloor)
	}
	bright := ctrl.Snap(RGB{R: 1, G: 1, B: 1})
	if bright.Luminance > cfg.LuminanceCeiling+1e-6 {
		t.Fatalf("luminance ceiling violated: got %f > %f", bright.Luminance, cfg.LuminanceCeiling)
	}
	neon := ctrl.Snap(RGB{R: 1, G: 0, B: 0})
	if sat := neon.SmoothedRGB.Saturation(); sat > cfg.MaxSaturation+1e-6 {
		t.Fatalf("saturation cap violated: got %f > %f", sat, cfg.MaxSaturation)
	}

	// 3. Color temperature (Kelvin): 2700K warm vs 9500K cool.
	ctrl.Reset()
	for i := 0; i < 80; i++ {
		ctrl.UpdateColorTemp(2700, 0.8, 0.03)
	}
	warmKelvin := ctrl.State()
	for i := 0; i < 80; i++ {
		ctrl.UpdateColorTemp(9500, 0.8, 0.03)
	}
	coolKelvin := ctrl.State()
	if warmKelvin.SmoothedRGB.R <= warmKelvin.SmoothedRGB.B {
		t.Fatalf("2700K should be warm (R>B), got %+v", warmKelvin.SmoothedRGB)
	}
	if coolKelvin.SmoothedRGB.B <= coolKelvin.SmoothedRGB.R {
		t.Fatalf("9500K should be cool (B>R), got %+v", coolKelvin.SmoothedRGB)
	}

	// 4. Downsampled image.Image region sampling + Pose emission.
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			if x < 16 {
				img.SetRGBA(x, y, color.RGBA{R: 240, G: 40, B: 40, A: 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{R: 40, G: 200, B: 240, A: 255})
			}
		}
	}
	ctrl.Reset()
	for i := 0; i < 80; i++ {
		ctrl.UpdateImage(img, image.Rect(16, 0, 32, 32), 0.03)
	}
	params := ctrl.Parameters()
	if params["tint.b"] <= params["tint.r"] || params["screenTint.b"] <= params["screenTint.r"] {
		t.Fatalf("expected cyan right half to produce blue-dominant tints, got %v", params)
	}
	pose := inochi.Pose{}
	ctrl.ApplyPose(pose)
	for _, k := range []string{"tint.r", "tint.g", "tint.b", "screenTint.r", "screenTint.g", "screenTint.b"} {
		if pose[k][0] != params[k] {
			t.Fatalf("pose[%s]=%f != params=%f", k, pose[k][0], params[k])
		}
	}
}

func TestVBridgerARKit52FormulasAndDecoders(t *testing.T) {
	if len(ARKit52Names) != 52 {
		t.Fatalf("expected 52 canonical ARKit blendshapes, got %d", len(ARKit52Names))
	}

	// 1. Curve deadzone + exponent + sensitivity.
	curve := BlendCurve{Deadzone: 0.10, Sensitivity: 1.2, Exponent: 2.0}
	if got := curve.Apply(0.08); got != 0 {
		t.Fatalf("expected deadzone to zero 0.08, got %f", got)
	}
	mid := curve.Apply(0.55) // normalized (0.45/0.9)=0.5 -> 0.5^2 * 1.2 = 0.30
	if math.Abs(mid-0.30) > 1e-6 {
		t.Fatalf("expected curved 0.30, got %f", mid)
	}

	// 2. Asymmetric mouth & brow cross-mixing (zero smoothing for exact formula verification).
	cfg := DefaultVBridgerConfig()
	cfg.SmoothingSec = 0
	mixer := NewVBridgerMixer(cfg)

	// Jaw open cancelled by mouthClose.
	pOpen := mixer.Update(map[string]float32{"jawOpen": 0.8}, 1.0/60)
	pClosed := mixer.Update(map[string]float32{"jawOpen": 0.8, "mouthClose": 0.9}, 1.0/60)
	if pClosed["MouthOpen"] >= pOpen["MouthOpen"]*0.35 {
		t.Fatalf("expected mouthClose to cancel jawOpen: open=%f closed=%f", pOpen["MouthOpen"], pClosed["MouthOpen"])
	}

	// Asymmetric smile right + jawRight + browOuterUpLeft + browDownRight + cheekPuff.
	asym := mixer.Update(map[string]float32{
		"mouthSmileRight": 0.85,
		"mouthSmileLeft":  0.10,
		"mouthRight":      0.30,
		"browOuterUpLeft": 0.80,
		"browDownRight":   0.75,
		"cheekPuff":       0.70,
		"eyeSquintLeft":   0.60,
		"eyeBlinkRight":   0.90,
	}, 1.0/60)
	if asym["MouthX"] <= 0.35 {
		t.Fatalf("expected positive MouthX for right smile/shift, got %f", asym["MouthX"])
	}
	if asym["MouthSmileR"] <= asym["MouthSmileL"] {
		t.Fatalf("expected asymmetric smile R>L, got L=%f R=%f", asym["MouthSmileL"], asym["MouthSmileR"])
	}
	if asym["BrowYL"] <= 0.30 || asym["BrowYR"] >= -0.50 {
		t.Fatalf("expected asymmetric brows BrowYL>0 and BrowYR<0, got L=%f R=%f", asym["BrowYL"], asym["BrowYR"])
	}
	if asym["CheekPuff"] < 0.65 || asym["EyeBlinkR"] < 0.85 || asym["EyeSquintL"] < 0.55 {
		t.Fatalf("unexpected cheek/eye outputs: %+v", asym)
	}

	// Pucker drives negative MouthForm and attenuates when jaw opens wide.
	pPuckClosed := mixer.Update(map[string]float32{"mouthPucker": 0.8}, 1.0/60)
	pPuckOpen := mixer.Update(map[string]float32{"mouthPucker": 0.8, "jawOpen": 0.9}, 1.0/60)
	if pPuckClosed["MouthForm"] >= -0.25 {
		t.Fatalf("expected negative MouthForm on pucker, got %f", pPuckClosed["MouthForm"])
	}
	if pPuckOpen["MouthPucker"] >= pPuckClosed["MouthPucker"] {
		t.Fatalf("expected jawOpen to attenuate pucker: closed=%f open=%f", pPuckClosed["MouthPucker"], pPuckOpen["MouthPucker"])
	}

	// 3. Temporal smoothing ramps gradually when SmoothingSec > 0.
	smoothCfg := DefaultVBridgerConfig()
	smoothCfg.SmoothingSec = 0.08
	sm := NewVBridgerMixer(smoothCfg)
	step1 := sm.Update(map[string]float32{"jawOpen": 0.9}, 0.016)
	step2 := sm.Update(map[string]float32{"jawOpen": 0.9}, 0.016)
	if !(step1["MouthOpen"] > 0 && step2["MouthOpen"] > step1["MouthOpen"] && step1["MouthOpen"] < 0.5) {
		t.Fatalf("expected smooth exponential ramp: step1=%f step2=%f", step1["MouthOpen"], step2["MouthOpen"])
	}

	// 4. JSON decoding across flat, wrapped, and array formats.
	jsonPayloads := []string{
		`{"JawOpen": 0.75, "mouthSmileLeft": 0.5}`,
		`{"blendshapes": {"jawOpen": 0.75, "mouthSmileLeft": 0.5}}`,
		`{"blendshapes": [{"k": "jawOpen", "v": 0.75}, {"name": "mouthSmileLeft", "value": 0.5}]}`,
	}
	for i, js := range jsonPayloads {
		raw, err := DecodeVBridgerJSON([]byte(js))
		if err != nil {
			t.Fatalf("payload %d failed: %v", i, err)
		}
		if math.Abs(float64(raw["jawOpen"]-0.75)) > 1e-5 || math.Abs(float64(raw["mouthSmileLeft"]-0.5)) > 1e-5 {
			t.Fatalf("payload %d decoded wrong values: %v", i, raw)
		}
	}

	// 5. OSC decoding (#bundle with VMC + VBridger + ARKit paths) & ToSample/ApplyPose.
	pkt := oscBundle(
		oscMessage("/VMC/Ext/Blend/Val", ",sf", "jawOpen", float32(0.7)),
		oscMessage("/VBridger/Blend", ",sf", "MouthFunnel", float32(0.6)),
		oscMessage("/ARKit/cheekPuff", ",f", float32(0.55)),
	)
	out, err := mixer.UpdateOSC(pkt, 1.0/60)
	if err != nil {
		t.Fatalf("UpdateOSC failed: %v", err)
	}
	if out["MouthOpen"] <= 0.5 || out["MouthFunnel"] <= 0.5 || out["CheekPuff"] <= 0.5 {
		t.Fatalf("unexpected UpdateOSC output: %v", out)
	}
	sample := mixer.ToSample()
	if sample.Weights["cheekPuff"] <= 0.5 || sample.Pose["CheekPuff"][0] != out["CheekPuff"] {
		t.Fatalf("ToSample mismatch: %+v", sample)
	}
}

// syntheticHand builds deterministic 21-point MediaPipe hand landmarks for testing.
func syntheticHand(thumbExt, idxExt, midExt, rngExt, pnkExt bool) [21]Vec3 {
	var lm [21]Vec3
	// Wrist at bottom center of [0,1] image space (Y down in MediaPipe image coords).
	lm[0] = Vec3{X: 0.50, Y: 0.80, Z: 0}

	// Fingers: (mcpIdx, baseX)
	placeFinger := func(base int, x float64, extended bool) {
		lm[base] = Vec3{X: x, Y: 0.58, Z: 0} // MCP
		if extended {
			lm[base+1] = Vec3{X: x, Y: 0.44, Z: 0} // PIP
			lm[base+2] = Vec3{X: x, Y: 0.34, Z: 0} // DIP
			lm[base+3] = Vec3{X: x, Y: 0.24, Z: 0} // TIP (far from wrist)
		} else {
			lm[base+1] = Vec3{X: x, Y: 0.52, Z: 0} // PIP
			lm[base+2] = Vec3{X: x, Y: 0.60, Z: 0} // DIP curled back
			lm[base+3] = Vec3{X: x, Y: 0.66, Z: 0} // TIP closer to wrist than PIP
		}
	}
	placeFinger(5, 0.42, idxExt)
	placeFinger(9, 0.49, midExt)
	placeFinger(13, 0.56, rngExt)
	placeFinger(17, 0.63, pnkExt)

	// Thumb (1=CMC, 2=MCP, 3=IP, 4=TIP)
	lm[1] = Vec3{X: 0.43, Y: 0.72, Z: 0}
	lm[2] = Vec3{X: 0.37, Y: 0.64, Z: 0}
	if thumbExt {
		lm[3] = Vec3{X: 0.30, Y: 0.54, Z: 0}
		lm[4] = Vec3{X: 0.23, Y: 0.44, Z: 0} // extended far out & up
	} else {
		lm[3] = Vec3{X: 0.44, Y: 0.61, Z: 0}
		lm[4] = Vec3{X: 0.49, Y: 0.62, Z: 0} // tucked across palm
	}
	return lm
}

func TestMediaPipeOSCGesturesAndIKPinning(t *testing.T) {
	// 1. Deterministic 21-landmark classification for all 5 gestures.
	gestureCases := []struct {
		name                             string
		thumb, idx, mid, rng, pnk        bool
		want                             HandGesture
	}{
		{"open_palm", true, true, true, true, true, GestureOpenPalm},
		{"peace", false, true, true, false, false, GesturePeace},
		{"fist", false, false, false, false, false, GestureFist},
		{"thumbs_up", true, false, false, false, false, GestureThumbsUp},
		{"point", false, true, false, false, false, GesturePoint},
	}
	for _, tc := range gestureCases {
		lm := syntheticHand(tc.thumb, tc.idx, tc.mid, tc.rng, tc.pnk)
		got, conf := ClassifyHandGesture(lm)
		if got != tc.want || conf < 0.7 {
			t.Fatalf("%s: got gesture=%q conf=%f, want %q", tc.name, got, conf, tc.want)
		}
	}

	// 2. OSC parsing: face blendshapes, head angles, explicit hand gesture, bulk 21 landmarks, IK targets.
	ctrl := NewMediaPipeController(DefaultMediaPipeConfig())
	peaceLM := syntheticHand(false, true, true, false, false)
	bulkArgs := make([]any, 0, 63)
	for _, pt := range peaceLM {
		bulkArgs = append(bulkArgs, float32(pt.X), float32(pt.Y), float32(pt.Z))
	}
	bulkTags := "," + strings.Repeat("f", 63)

	bundle := oscBundle(
		oscMessage("/nijitrack/face/blend", ",sf", "jawOpen", float32(0.65)),
		oscMessage("/mediapipe/face/eyeBlinkLeft", ",f", float32(0.8)),
		oscMessage("/nijitrack/face/head", ",fff", float32(5.0), float32(-3.0), float32(12.0)),
		oscMessage("/nijitrack/hand/left/gesture", ",sf", "thumbs_up", float32(0.92)),
		oscMessage("/mediapipe/hand/right/landmarks", bulkTags, bulkArgs...),
		oscMessage("/nijitrack/ik/hand_L", ",ff", float32(-0.6), float32(0.4)),
		oscMessage("/mediapipe/ik/look_at", ",ff", float32(0.35), float32(-0.2)),
	)

	n, err := ctrl.IngestOSC(bundle)
	if err != nil || n != 7 {
		t.Fatalf("IngestOSC got n=%d err=%v, want n=7 nil", n, err)
	}
	for i := 0; i < 60; i++ {
		ctrl.Step(0.02)
	}

	blends := ctrl.FaceBlendshapes()
	if math.Abs(float64(blends["jawOpen"]-0.65)) > 0.02 || math.Abs(float64(blends["eyeBlinkLeft"]-0.8)) > 0.02 {
		t.Fatalf("unexpected smoothed face blendshapes: %v", blends)
	}
	leftHand := ctrl.Hand(HandLeft)
	if leftHand.Gesture != GestureThumbsUp || math.Abs(float64(leftHand.GestureConfidence-0.92)) > 1e-4 {
		t.Fatalf("unexpected left hand state: %+v", leftHand)
	}
	rightHand := ctrl.Hand(HandRight)
	if !rightHand.HasLandmarks || rightHand.Gesture != GesturePeace {
		t.Fatalf("expected right hand landmarks to classify peace, got %+v", rightHand)
	}

	// 3. Smooth IK target-locking / pinning & unpinning (Cubism Parameter Controller style).
	effBefore, ok := ctrl.IKEffector(IKTargetHandL)
	if !ok || math.Abs(effBefore.Current.X-(-0.6)) > 0.03 || math.Abs(effBefore.Current.Y-0.4) > 0.03 {
		t.Fatalf("hand_L did not converge to (-0.6, 0.4): %+v", effBefore)
	}

	// Pin hand_L to (0.5, -0.5) via OSC pin message while live tracking jumps to (-0.9, 0.9).
	pinPkt := oscBundle(
		oscMessage("/nijitrack/ik/hand_L/pin", ",fff", float32(1.0), float32(0.5), float32(-0.5)),
		oscMessage("/nijitrack/ik/hand_L", ",ff", float32(-0.9), float32(0.9)),
	)
	if _, err := ctrl.IngestOSC(pinPkt); err != nil {
		t.Fatal(err)
	}

	// Single short step should blend smoothly without teleporting.
	ctrl.Step(0.02)
	effMid, _ := ctrl.IKEffector(IKTargetHandL)
	if !(effMid.PinWeight > 0 && effMid.PinWeight < 0.5) {
		t.Fatalf("expected smooth pin ramp, got PinWeight=%f", effMid.PinWeight)
	}

	// After settling, hand_L locks tightly onto PinPos (0.5, -0.5) despite live Raw=(-0.9, 0.9).
	for i := 0; i < 80; i++ {
		ctrl.Step(0.02)
	}
	effPinned, _ := ctrl.IKEffector(IKTargetHandL)
	if effPinned.PinWeight < 0.99 || math.Abs(effPinned.Current.X-0.5) > 0.02 || math.Abs(effPinned.Current.Y-(-0.5)) > 0.02 {
		t.Fatalf("expected hand_L locked at pin (0.5, -0.5), got %+v", effPinned)
	}

	// Unpin via OSC (,i 0) and confirm smooth glide back to live Raw (-0.9, 0.9).
	if _, err := ctrl.IngestOSC(oscMessage("/nijitrack/ik/hand_L/pin", ",i", 0)); err != nil {
		t.Fatal(err)
	}
	ctrl.Step(0.02)
	effUnpinMid, _ := ctrl.IKEffector(IKTargetHandL)
	if !(effUnpinMid.PinWeight > 0.5 && effUnpinMid.PinWeight < 1.0) {
		t.Fatalf("expected smooth unpin release, got PinWeight=%f", effUnpinMid.PinWeight)
	}
	for i := 0; i < 90; i++ {
		ctrl.Step(0.02)
	}
	effReleased, _ := ctrl.IKEffector(IKTargetHandL)
	if effReleased.PinWeight != 0 || math.Abs(effReleased.Current.X-(-0.9)) > 0.02 || math.Abs(effReleased.Current.Y-0.9) > 0.02 {
		t.Fatalf("expected hand_L to glide back to live (-0.9, 0.9), got %+v", effReleased)
	}

	// 4. Partial pinning (0.5 weight) holds look_at halfway between Raw and PinPos.
	ctrl.SetIKTarget(IKTargetLookAt, Vec2{X: -0.6, Y: 0.0})
	ctrl.PinTarget(IKTargetLookAt, Vec2{X: 0.6, Y: 0.8})
	ctrl.SetPinWeight(IKTargetLookAt, 0.5)
	for i := 0; i < 90; i++ {
		ctrl.Step(0.02)
	}
	lookEff, _ := ctrl.IKEffector(IKTargetLookAt)
	if math.Abs(lookEff.Current.X-0.0) > 0.02 || math.Abs(lookEff.Current.Y-0.4) > 0.02 {
		t.Fatalf("expected 50%% partial pin at (0.0, 0.4), got %+v", lookEff)
	}

	// 5. Parameters & ApplyPose emit IK pairs and gestures, and truncated OSC packets do not panic.
	params := ctrl.Parameters()
	if params["HeadYaw"] != 12.0 || params["hand.L.gesture.thumbs_up"] < 0.9 || params["hand.R.gesture.peace"] < 0.7 {
		t.Fatalf("unexpected MediaPipe Parameters: %v", params)
	}
	pose := inochi.Pose{}
	ctrl.ApplyPose(pose)
	if math.Abs(float64(pose["IKHandL"][0])-effReleased.Current.X) > 1e-4 ||
		math.Abs(float64(pose["IKLookAt"][1])-lookEff.Current.Y) > 1e-4 {
		t.Fatalf("ApplyPose IK mismatch: %v", pose)
	}
	for i := 1; i < len(bundle); i++ {
		_, _ = ctrl.IngestOSC(bundle[:i])
	}

	// 6. Single-landmark OSC streaming (0..20) + VMC Head bone quaternion.
	ctrl2 := NewMediaPipeController(DefaultMediaPipeConfig())
	pointLM := syntheticHand(false, true, false, false, false)
	msgs := make([][]byte, 0, 22)
	for i, pt := range pointLM {
		msgs = append(msgs, oscMessage("/nijitrack/hand/left/landmark", ",ifff", i, float32(pt.X), float32(pt.Y), float32(pt.Z)))
	}
	msgs = append(msgs, oscMessage("/VMC/Ext/Bone/Pos", ",sfffffff", "Head", float32(0), float32(0), float32(0), float32(0), float32(0), float32(-0.1305262), float32(0.99144486)))
	cnt, err := ctrl2.IngestOSC(oscBundle(msgs...))
	if err != nil || cnt != 22 {
		t.Fatalf("single-landmark + head bundle got cnt=%d err=%v", cnt, err)
	}
	if h := ctrl2.Hand(HandLeft); !h.HasLandmarks || h.Gesture != GesturePoint {
		t.Fatalf("expected streamed left landmarks to classify point, got %+v", h)
	}
	if roll := ctrl2.Parameters()["HeadRoll"]; math.Abs(float64(roll)-15.0) > 0.1 {
		t.Fatalf("expected ~15deg HeadRoll from VMC quaternion, got %f", roll)
	}
}

func TestLiveControllersEdgeCasesAndSafety(t *testing.T) {
	// MotionSync NaN/Inf + Reset.
	ms := NewMotionSyncProcessor(DefaultMotionSyncConfig())
	bad := []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 0}
	f := ms.ProcessFloat32(bad, 48000)
	if math.IsNaN(float64(f.MouthOpen)) || math.IsNaN(f.RMS) {
		t.Fatalf("MotionSync leaked NaN: %+v", f)
	}
	ms.Reset()
	if cur := ms.Current(); cur.MouthOpen != 0 || cur.Speaking {
		t.Fatalf("MotionSync Reset failed: %+v", cur)
	}

	// DisplayLight Strength=0 identity & nil image safety.
	dcfg := DefaultDisplayLightConfig()
	dcfg.Strength = 0
	dl := NewDisplayLightController(dcfg)
	dl.Snap(RGB{R: 0.2, G: 0.5, B: 0.9})
	p := dl.Parameters()
	if p["tint.r"] != 1 || p["tint.g"] != 1 || p["tint.b"] != 1 || p["screenTint.r"] != 0 || p["screenTint.g"] != 0 || p["screenTint.b"] != 0 {
		t.Fatalf("Strength=0 should yield neutral multiply (1,1,1) and screen (0,0,0), got %v", p)
	}
	_ = dl.UpdateImage(nil, image.Rectangle{}, 0.016)

	// VBridger invalid JSON/OSC errors + NaN input resilience + Reset.
	if _, err := DecodeVBridgerJSON([]byte(`{}`)); err == nil {
		t.Fatal("expected error for empty ARKit JSON")
	}
	if _, err := DecodeVBridgerOSC([]byte("bad")); err == nil {
		t.Fatal("expected error for invalid OSC framing")
	}
	vb := NewVBridgerMixer(DefaultVBridgerConfig())
	out := vb.Update(map[string]float32{"jawOpen": float32(math.NaN())}, 0.016)
	if math.IsNaN(float64(out["MouthOpen"])) {
		t.Fatalf("VBridger leaked NaN: %v", out)
	}
	vb.Reset()
	if vb.Parameters()["MouthOpen"] != 0 {
		t.Fatalf("VBridger Reset failed: %v", vb.Parameters())
	}
}
