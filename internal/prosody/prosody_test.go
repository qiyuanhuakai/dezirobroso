package prosody

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// synthHarmonicPhrase synthesizes a speech-like harmonic vowel glide from fStart to fEnd
// with smooth syllable envelope.
func synthHarmonicPhrase(sampleRate int, durSec, fStart, fEnd, amp float64) []float32 {
	n := int(math.Round(float64(sampleRate) * durSec))
	out := make([]float32, n)
	phase := 0.0
	for i := 0; i < n; i++ {
		u := float64(i) / float64(n)
		// Exponential pitch glide from fStart to fEnd.
		freq := fStart * math.Pow(fEnd/fStart, u)
		phase += 2.0 * math.Pi * freq / float64(sampleRate)

		// Harmonic glottal spectrum (fundamental + 2nd, 3rd, 4th harmonics).
		sig := 0.58*math.Sin(phase) +
			0.26*math.Sin(2*phase) +
			0.11*math.Sin(3*phase) +
			0.05*math.Sin(4*phase)

		// Smooth 30ms fade-in and fade-out envelope.
		env := 1.0
		fadeN := 0.03 * float64(sampleRate)
		if float64(i) < fadeN {
			env = float64(i) / fadeN
		} else if float64(n-1-i) < fadeN {
			env = float64(n-1-i) / fadeN
		}
		out[i] = float32(amp * env * sig)
	}
	return out
}

// synthDrumTrack synthesizes a periodic percussive track at targetBPM.
func synthDrumTrack(sampleRate int, durSec, targetBPM float64) []float32 {
	n := int(math.Round(float64(sampleRate) * durSec))
	out := make([]float32, n)
	periodSec := 60.0 / targetBPM
	var noiseState uint64 = 0x123456789abcdef

	for beatStart := 0.0; beatStart < durSec; beatStart += periodSec {
		startIdx := int(math.Round(beatStart * float64(sampleRate)))
		hitLen := int(math.Round(0.14 * float64(sampleRate)))
		phase := 0.0
		for j := 0; j < hitLen && startIdx+j < n; j++ {
			t := float64(j) / float64(sampleRate)
			// Kick pitch sweep 160 Hz -> 55 Hz + snappy transient burst.
			freq := 55.0 + 105.0*math.Exp(-t/0.025)
			phase += 2.0 * math.Pi * freq / float64(sampleRate)
			kickEnv := math.Exp(-t / 0.045)
			kick := 0.72 * kickEnv * math.Sin(phase)

			// Deterministic short percussive attack click for sharp spectral flux.
			noiseState ^= noiseState << 13
			noiseState ^= noiseState >> 7
			noiseState ^= noiseState << 17
			rnd := float64(int64(noiseState>>11))/float64(1<<52) - 1.0
			click := 0.35 * math.Exp(-t/0.008) * rnd

			v := float64(out[startIdx+j]) + kick + click
			out[startIdx+j] = float32(clamp(v, -0.98, 0.98))
		}
	}
	return out
}

func makeStereoFloat32WAV(left, right []float32, sampleRate int) []byte {
	n := len(left)
	dataSize := uint32(n * 2 * 4)
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(3)) // IEEE float
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2)) // stereo
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2*4))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(8))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataSize)
	for i := 0; i < n; i++ {
		_ = binary.Write(&buf, binary.LittleEndian, math.Float32bits(left[i]))
		_ = binary.Write(&buf, binary.LittleEndian, math.Float32bits(right[i]))
	}
	return buf.Bytes()
}

func TestWAVRoundTripAndFloat32Stereo(t *testing.T) {
	const sr = 22050
	// Quantized 16-bit values must round-trip bit-for-bit identically through WriteWAV16 -> ReadWAV.
	orig := make([]float32, 256)
	for i := range orig {
		q := int16(-32768 + i*256)
		orig[i] = float32(float64(q) / 32768.0)
	}

	var buf bytes.Buffer
	if err := WriteWAV16(&buf, orig, sr); err != nil {
		t.Fatalf("WriteWAV16 failed: %v", err)
	}
	got, gotSR, err := ReadWAV(&buf)
	if err != nil {
		t.Fatalf("ReadWAV failed: %v", err)
	}
	if gotSR != sr {
		t.Fatalf("sampleRate = %d, want %d", gotSR, sr)
	}
	if len(got) != len(orig) {
		t.Fatalf("len(samples) = %d, want %d", len(got), len(orig))
	}
	for i := range orig {
		if got[i] != orig[i] {
			t.Fatalf("sample[%d] = %.8f, want exact %.8f", i, got[i], orig[i])
		}
	}

	// Verify ReadWAVFile as well.
	tmpPath := filepath.Join(t.TempDir(), "roundtrip.wav")
	var fileBuf bytes.Buffer
	if err := WriteWAV16(&fileBuf, orig, sr); err != nil {
		t.Fatalf("WriteWAV16 for file failed: %v", err)
	}
	if err := os.WriteFile(tmpPath, fileBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write temp wav: %v", err)
	}
	fromFile, fileSR, err := ReadWAVFile(tmpPath)
	if err != nil {
		t.Fatalf("ReadWAVFile failed: %v", err)
	}
	if fileSR != sr || len(fromFile) != len(orig) {
		t.Fatalf("ReadWAVFile mismatch: sr=%d len=%d", fileSR, len(fromFile))
	}

	// Verify IEEE float 32-bit stereo downmix to mono.
	left := []float32{0.8, -0.4, 0.2, 0.0}
	right := []float32{0.2, -0.6, -0.2, 1.0}
	wav32 := makeStereoFloat32WAV(left, right, 16000)
	mono, sr32, err := ReadWAV(bytes.NewReader(wav32))
	if err != nil {
		t.Fatalf("ReadWAV float32 stereo failed: %v", err)
	}
	if sr32 != 16000 || len(mono) != len(left) {
		t.Fatalf("float32 stereo mismatch: sr=%d len=%d", sr32, len(mono))
	}
	for i := range left {
		want := 0.5 * (left[i] + right[i])
		if math.Abs(float64(mono[i]-want)) > 1e-6 {
			t.Fatalf("mono[%d] = %f, want %f", i, mono[i], want)
		}
	}
}

func TestYINPitchAccuracy(t *testing.T) {
	const sr = 16000
	targets := []float64{110.0, 220.0, 275.0, 330.0, 440.0}
	winLen := int(0.045 * sr)
	for _, targetHz := range targets {
		// Take a steady 45ms frame from the center of a 200ms vowel phrase.
		phrase := synthHarmonicPhrase(sr, 0.20, targetHz, targetHz, 0.6)
		start := (len(phrase) - winLen) / 2
		frame := phrase[start : start+winLen]
		f0, conf := EstimatePitchYIN(frame, sr, 75, 500)
		relErr := math.Abs(f0-targetHz) / targetHz
		if relErr > 0.03 {
			t.Errorf("EstimatePitchYIN(%.1f Hz) = %.2f Hz (err %.2f%% > 3%%), conf=%.3f",
				targetHz, f0, relErr*100, conf)
		}
		if conf < 0.90 {
			t.Errorf("EstimatePitchYIN(%.1f Hz) low confidence %.3f", targetHz, conf)
		}
	}

	// Silence should yield 0 Hz, 0 confidence.
	silence := make([]float32, 640)
	if f0, conf := EstimatePitchYIN(silence, sr, 75, 500); f0 != 0 || conf != 0 {
		t.Errorf("EstimatePitchYIN(silence) = (%.2f, %.2f), want (0, 0)", f0, conf)
	}
}

func TestSpeechProsodyRisingPitchPauseAndAccent(t *testing.T) {
	const sr = 16000
	// 1. Rising-pitch voiced speech phrase: 1.2s gliding 220Hz -> 330Hz.
	phrase1 := synthHarmonicPhrase(sr, 1.20, 220.0, 330.0, 0.45)
	// 2. 0.5s silence breath pause.
	pause := make([]float32, int(0.50*sr))
	// 3. Accented syllable: louder 0.35s voiced burst at 310Hz with crisp onset.
	accent := synthHarmonicPhrase(sr, 0.35, 310.0, 290.0, 0.85)
	// 4. Short trailing release.
	tail := make([]float32, int(0.15*sr))

	pcm := make([]float32, 0, len(phrase1)+len(pause)+len(accent)+len(tail))
	pcm = append(pcm, phrase1...)
	pcm = append(pcm, pause...)
	pcm = append(pcm, accent...)
	pcm = append(pcm, tail...)

	// Round-trip through in-memory 16-bit WAV.
	var wavBuf bytes.Buffer
	if err := WriteWAV16(&wavBuf, pcm, sr); err != nil {
		t.Fatalf("WriteWAV16: %v", err)
	}
	decoded, decodedSR, err := ReadWAV(&wavBuf)
	if err != nil {
		t.Fatalf("ReadWAV: %v", err)
	}
	if decodedSR != sr || len(decoded) != len(pcm) {
		t.Fatalf("WAV round-trip mismatch: sr=%d len=%d", decodedSR, len(decoded))
	}
	for i := range pcm {
		if math.Abs(float64(decoded[i]-pcm[i])) > 1.0/32768.0+1e-6 {
			t.Fatalf("WAV round-trip sample %d diff too large: got %f want %f", i, decoded[i], pcm[i])
		}
	}

	track, err := AnalyzePCM(decoded, decodedSR, AnalyzeOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCM: %v", err)
	}

	// Verify YIN tracked the 220Hz -> 330Hz glide within 3% at early (~0.15s) and late (~1.05s) phrase1.
	earlyF0 := meanF0InRange(track.Frames, 0.12, 0.22)
	lateF0 := meanF0InRange(track.Frames, 1.00, 1.10)
	// Expected exponential glide values at t=0.17s and t=1.05s out of 1.20s.
	wantEarly := 220.0 * math.Pow(330.0/220.0, 0.17/1.20)
	wantLate := 220.0 * math.Pow(330.0/220.0, 1.05/1.20)
	if math.Abs(earlyF0-wantEarly)/wantEarly > 0.03 {
		t.Errorf("early phrase F0 = %.2f Hz, want %.2f Hz (±3%%)", earlyF0, wantEarly)
	}
	if math.Abs(lateF0-wantLate)/wantLate > 0.03 {
		t.Errorf("late phrase F0 = %.2f Hz, want %.2f Hz (±3%%)", lateF0, wantLate)
	}

	// Verify breath pause detection during [1.20s, 1.70s] and stress peak near accented syllable (~1.70s..1.90s).
	pauseFrames := 0
	accentStress := false
	for _, f := range track.Frames {
		if f.TimeSec >= 1.25 && f.TimeSec <= 1.65 && f.IsBreathPause {
			pauseFrames++
		}
		if f.TimeSec >= 1.68 && f.TimeSec <= 1.95 && f.IsStressPeak {
			accentStress = true
		}
	}
	if pauseFrames < 10 {
		t.Errorf("expected breath pause frames in [1.25, 1.65]s, got %d", pauseFrames)
	}
	if !accentStress {
		t.Errorf("expected IsStressPeak on accented syllable in [1.68, 1.95]s")
	}

	// Choreograph performance and verify expressive behaviors.
	perf, err := Choreograph(track, ChoreographOptions{
		Mode: ModeSpeech,
		Seed: 42,
		FPS:  30,
	})
	if err != nil {
		t.Fatalf("Choreograph: %v", err)
	}
	if perf.ResolvedMode != ModeSpeech {
		t.Errorf("ResolvedMode = %q, want %q", perf.ResolvedMode, ModeSpeech)
	}

	// 1. Rising pitch raises Brow::YL and Brow::YR clearly compared to the start of the phrase.
	browLEarly := meanValInRange(perf.Channels[ChanBrowYL], 0.10, 0.30)
	browLLate := meanValInRange(perf.Channels[ChanBrowYL], 0.90, 1.18)
	browREarly := meanValInRange(perf.Channels[ChanBrowYR], 0.10, 0.30)
	browRLate := meanValInRange(perf.Channels[ChanBrowYR], 0.90, 1.18)
	if browLLate <= browLEarly+0.15 {
		t.Errorf("rising pitch did not raise Brow::YL: early=%.3f late=%.3f", browLEarly, browLLate)
	}
	if browRLate <= browREarly+0.15 {
		t.Errorf("rising pitch did not raise Brow::YR: early=%.3f late=%.3f", browREarly, browRLate)
	}

	// 2. Silence pause triggers deeper Body::Breath inhale.
	breathPre := maxValInRange(perf.Channels[ChanBodyBreath], 0.20, 1.10)
	breathPause := maxValInRange(perf.Channels[ChanBodyBreath], 1.20, 1.75)
	if breathPause <= breathPre+0.15 {
		t.Errorf("pause did not trigger deeper Body::Breath inhale: preMax=%.3f pauseMax=%.3f", breathPre, breathPause)
	}

	// 3. Pause triggers blink and/or thinking-pause gaze micro-saccade.
	blinkPauseMax := maxValInRange(perf.Channels[ChanEyeBlinkL], 1.20, 1.75)
	gazePauseMag := maxAbsValInRange(perf.Channels[ChanEyeGazeX], 1.20, 1.75) +
		maxAbsValInRange(perf.Channels[ChanEyeGazeY], 1.20, 1.75)
	if blinkPauseMax < 0.50 {
		t.Errorf("expected phrase-boundary blink during 0.5s pause, got max Eye::BlinkL=%.3f", blinkPauseMax)
	}
	if gazePauseMag < 0.20 {
		t.Errorf("expected thinking-pause gaze saccade during 0.5s pause, got combined |GazeX|+|GazeY|=%.3f", gazePauseMag)
	}

	// 4. Accented syllable triggers Gesture::Emphasis.
	emphAccent := maxValInRange(perf.Channels[ChanGestureEmphasis], 1.65, 2.05)
	if emphAccent < 0.25 {
		t.Errorf("expected Gesture::Emphasis impulse on accented syllable, got %.3f", emphAccent)
	}

	// Verify all keyframes are finite and within bounds.
	assertPerformanceBounded(t, perf)
}

func TestMusic120BPMDetectionAndHeadSway(t *testing.T) {
	const sr = 22050
	pcm := synthDrumTrack(sr, 5.0, 120.0)

	var wavBuf bytes.Buffer
	if err := WriteWAV16(&wavBuf, pcm, sr); err != nil {
		t.Fatalf("WriteWAV16: %v", err)
	}
	decoded, decodedSR, err := ReadWAV(&wavBuf)
	if err != nil {
		t.Fatalf("ReadWAV: %v", err)
	}

	track, err := AnalyzePCM(decoded, decodedSR, AnalyzeOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCM: %v", err)
	}

	if math.Abs(track.EstimatedBPM-120.0) > 2.0 {
		t.Fatalf("EstimatedBPM = %.2f, want 120 ± 2 BPM (musicConf=%.3f)", track.EstimatedBPM, track.MusicConfidence)
	}
	if track.MusicConfidence < 0.50 {
		t.Fatalf("MusicConfidence = %.3f, want >= 0.50 for periodic 120 BPM drum track", track.MusicConfidence)
	}

	beatCount := 0
	for _, f := range track.Frames {
		if f.IsBeat {
			beatCount++
		}
	}
	if beatCount < 7 || beatCount > 13 {
		t.Errorf("beatCount over 5s at 120 BPM = %d, expected ~10", beatCount)
	}

	perf, err := Choreograph(track, ChoreographOptions{
		Mode: ModeAuto,
		Seed: 7,
		FPS:  30,
	})
	if err != nil {
		t.Fatalf("Choreograph: %v", err)
	}
	if perf.ResolvedMode != ModeMusic {
		t.Errorf("ResolvedMode = %q, want %q", perf.ResolvedMode, ModeMusic)
	}

	// Verify rhythmic Head::Roll and Head::Pitch sway with clear positive and negative excursions.
	rollMin, rollMax := minMaxValInRange(perf.Channels[ChanHeadRoll], 0.5, 4.5)
	pitchMin, pitchMax := minMaxValInRange(perf.Channels[ChanHeadPitch], 0.5, 4.5)
	if rollMax-rollMin < 0.45 {
		t.Errorf("expected rhythmic Head::Roll sway range >= 0.45, got [%.3f, %.3f]", rollMin, rollMax)
	}
	if rollMax <= 0.15 || rollMin >= -0.15 {
		t.Errorf("expected Head::Roll to alternate left/right, got [%.3f, %.3f]", rollMin, rollMax)
	}
	if pitchMax-pitchMin < 0.30 {
		t.Errorf("expected rhythmic Head::Pitch bob range >= 0.30, got [%.3f, %.3f]", pitchMin, pitchMax)
	}

	assertPerformanceBounded(t, perf)
}

func TestStreamChoreographerBoundedFinite(t *testing.T) {
	const sr = 16000
	sc := NewStreamChoreographer(ChoreographOptions{
		Mode: ModeAuto,
		Seed: 99,
	})

	// Edge cases: empty slice, invalid rate, NaN/Inf poison samples.
	outEmpty := sc.Step(nil, sr)
	assertFrameBounded(t, "empty", outEmpty)

	outBadRate := sc.Step([]float32{0.1, 0.2}, 0)
	assertFrameBounded(t, "badRate", outBadRate)

	poison := []float32{
		float32(math.NaN()),
		float32(math.Inf(1)),
		float32(math.Inf(-1)),
		10.0, -10.0, 0.5, -0.5, 0.0,
	}
	assertFrameBounded(t, "poison", sc.Step(poison, sr))

	// Stream a realistic sequence: speech -> silence -> 120 BPM drums in 20ms chunks.
	speech := synthHarmonicPhrase(sr, 1.0, 200.0, 320.0, 0.6)
	silence := make([]float32, sr/2)
	drums := synthDrumTrack(sr, 2.0, 120.0)
	full := append(append(speech, silence...), drums...)

	chunkSize := sr / 50 // 20ms chunks
	var maxMouth, maxBreath float64
	for offset := 0; offset < len(full); offset += chunkSize {
		end := offset + chunkSize
		if end > len(full) {
			end = len(full)
		}
		vals := sc.Step(full[offset:end], sr)
		assertFrameBounded(t, "stream", vals)
		if vals[ChanMouthOpen] > maxMouth {
			maxMouth = vals[ChanMouthOpen]
		}
		if vals[ChanBodyBreath] > maxBreath {
			maxBreath = vals[ChanBodyBreath]
		}
	}
	if maxMouth < 0.30 {
		t.Errorf("expected streaming Mouth::Open to respond to speech, max=%.3f", maxMouth)
	}
	if maxBreath < 0.50 {
		t.Errorf("expected streaming Body::Breath to rise on pause, max=%.3f", maxBreath)
	}
}

func TestBlinkSuppressedDuringStressAndDeterministic(t *testing.T) {
	// Construct a track where blink would otherwise be overdue, with continuous stress peaks.
	frames := make([]ProsodyFrame, 120) // 2.4s at 50 Hz
	for i := range frames {
		frames[i] = ProsodyFrame{
			TimeSec:      float64(i) * 0.02,
			RMS:          0.4,
			IsSpeaking:   true,
			IsStressPeak: i >= 20 && i <= 80 && i%10 == 0,
		}
	}
	track := &ProsodyTrack{
		SampleRate:  16000,
		DurationSec: 2.4,
		HopSec:      0.02,
		PeakRMS:     0.5,
		Frames:      frames,
	}

	opts := ChoreographOptions{
		Mode:             ModeSpeech,
		Seed:             12345,
		BlinkIntervalSec: 0.6,
		FPS:              30,
	}
	perfA, err := Choreograph(track, opts)
	if err != nil {
		t.Fatalf("Choreograph A: %v", err)
	}
	perfB, err := Choreograph(track, opts)
	if err != nil {
		t.Fatalf("Choreograph B: %v", err)
	}

	// Deterministic output for identical seed.
	for _, ch := range AllChannels() {
		a, b := perfA.Channels[ch], perfB.Channels[ch]
		if len(a) != len(b) {
			t.Fatalf("determinism len mismatch on %s", ch)
		}
		for i := range a {
			if a[i] != b[i] {
				t.Fatalf("non-deterministic %s[%d]: %v != %v", ch, i, a[i], b[i])
			}
		}
	}

	// No blink should initiate during the continuous stress-peak window [0.45s, 1.60s].
	blinkDuringStress := maxValInRange(perfA.Channels[ChanEyeBlinkL], 0.50, 1.60)
	if blinkDuringStress > 0.05 {
		t.Errorf("blink was not suppressed during stress peaks: max=%.3f", blinkDuringStress)
	}
	// Once stress subsides after 1.60s, the overdue blink should occur.
	blinkAfterStress := maxValInRange(perfA.Channels[ChanEyeBlinkL], 1.65, 2.40)
	if blinkAfterStress < 0.50 {
		t.Errorf("expected overdue blink to fire after stress peaks end: max=%.3f", blinkAfterStress)
	}
}

func meanF0InRange(frames []ProsodyFrame, t0, t1 float64) float64 {
	var sum float64
	var count int
	for _, f := range frames {
		if f.TimeSec >= t0 && f.TimeSec <= t1 && f.F0Hz > 0 {
			sum += f.F0Hz
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func meanValInRange(keys []Keyframe, t0, t1 float64) float64 {
	var sum float64
	var count int
	for _, k := range keys {
		if k.TimeSec >= t0 && k.TimeSec <= t1 {
			sum += k.Value
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func maxValInRange(keys []Keyframe, t0, t1 float64) float64 {
	best := -math.MaxFloat64
	for _, k := range keys {
		if k.TimeSec >= t0 && k.TimeSec <= t1 && k.Value > best {
			best = k.Value
		}
	}
	if best == -math.MaxFloat64 {
		return 0
	}
	return best
}

func maxAbsValInRange(keys []Keyframe, t0, t1 float64) float64 {
	best := 0.0
	for _, k := range keys {
		if k.TimeSec >= t0 && k.TimeSec <= t1 {
			if a := math.Abs(k.Value); a > best {
				best = a
			}
		}
	}
	return best
}

func minMaxValInRange(keys []Keyframe, t0, t1 float64) (minV, maxV float64) {
	minV = math.MaxFloat64
	maxV = -math.MaxFloat64
	for _, k := range keys {
		if k.TimeSec >= t0 && k.TimeSec <= t1 {
			if k.Value < minV {
				minV = k.Value
			}
			if k.Value > maxV {
				maxV = k.Value
			}
		}
	}
	if minV == math.MaxFloat64 {
		return 0, 0
	}
	return minV, maxV
}

func channelBounds(ch string) (lo, hi float64) {
	switch ch {
	case ChanMouthOpen, ChanEyeBlinkL, ChanEyeBlinkR, ChanBodyBreath, ChanGestureEmphasis:
		return 0.0, 1.0
	default:
		return -1.0, 1.0
	}
}

func assertFrameBounded(t *testing.T, label string, vals map[string]float64) {
	t.Helper()
	for _, ch := range AllChannels() {
		v, ok := vals[ch]
		if !ok {
			t.Fatalf("%s: missing channel %q", label, ch)
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			t.Fatalf("%s: channel %q is non-finite: %v", label, ch, v)
		}
		lo, hi := channelBounds(ch)
		if v < lo-1e-9 || v > hi+1e-9 {
			t.Fatalf("%s: channel %q = %f out of bounds [%.1f, %.1f]", label, ch, v, lo, hi)
		}
	}
}

func assertPerformanceBounded(t *testing.T, perf *Performance) {
	t.Helper()
	expectedLen := -1
	for _, ch := range AllChannels() {
		keys, ok := perf.Channels[ch]
		if !ok {
			t.Fatalf("missing channel %q", ch)
		}
		if expectedLen < 0 {
			expectedLen = len(keys)
		} else if len(keys) != expectedLen {
			t.Fatalf("channel %q len=%d, want %d", ch, len(keys), expectedLen)
		}
		lo, hi := channelBounds(ch)
		for i, k := range keys {
			if math.IsNaN(k.Value) || math.IsInf(k.Value, 0) {
				t.Fatalf("channel %q frame %d non-finite: %v", ch, i, k.Value)
			}
			if k.Value < lo-1e-9 || k.Value > hi+1e-9 {
				t.Fatalf("channel %q frame %d = %f out of bounds [%.1f, %.1f]", ch, i, k.Value, lo, hi)
			}
		}
	}
}
