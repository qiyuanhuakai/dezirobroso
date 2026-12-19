package pixel

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
)

// SoundRate is the output audio sample rate (Hz) for peach_story_sound.
const SoundRate = 44100

// Footstep describes a timed footfall cue.
type Footstep struct {
	At   float64
	Pan  float64
	Shot int
}

// SoundOptions configures key event cue offsets in seconds.
type SoundOptions struct {
	SeedSplash  float64
	WindRelease float64
	SoilSet     float64
}

// DefaultSoundOptions returns the default cue timings from peach_story_sound.py.
func DefaultSoundOptions() SoundOptions {
	return SoundOptions{
		SeedSplash:  3.94,
		WindRelease: 5.25,
		SoilSet:     5.55,
	}
}

// Envelope returns the attack-decay amplitude envelope at time t.
func Envelope(t, attack, decay float64) float64 {
	a := t / attack
	if a > 1 {
		a = 1
	}
	return a * math.Exp(-t/decay)
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func makeTime(duration float64) []float64 {
	n := int(math.Round(duration * SoundRate))
	if n <= 0 {
		return nil
	}
	out := make([]float64, n)
	inv := 1.0 / SoundRate
	for i := range out {
		out[i] = float64(i) * inv
	}
	return out
}

func synthAir(rng *rand.Rand, t []float64, rate float64) []float64 {
	if len(t) == 0 {
		return nil
	}
	maxLeft := int(t[len(t)-1] * rate)
	knots := make([]float64, maxLeft+2)
	for i := range knots {
		knots[i] = rng.Float64()*2 - 1
	}
	out := make([]float64, len(t))
	for i, tv := range t {
		coord := tv * rate
		left := int(coord)
		blend := coord - float64(left)
		blend = blend * blend * (3 - 2*blend)
		out[i] = knots[left]*(1-blend) + knots[left+1]*blend
	}
	return out
}

// SynthesizeSoundtrack produces interleaved stereo 16-bit PCM samples for the story soundtrack.
func SynthesizeSoundtrack(durations []float64, footsteps []Footstep, opts SoundOptions) []int16 {
	rng := rand.New(rand.NewPCG(304, 0))
	cuts := make([]float64, len(durations)+1)
	for i, d := range durations {
		cuts[i+1] = cuts[i] + d
	}
	totalDur := cuts[len(cuts)-1]
	length := int(math.Round(totalDur * SoundRate))
	if length <= 0 {
		return nil
	}
	audio := make([]float32, length*2)

	mix := func(at float64, signal []float64, gain, pan float64) {
		start := int(math.Round(at * SoundRate))
		if start < 0 {
			start = 0
		}
		end := start + len(signal)
		if end > length {
			end = length
		}
		if start >= end {
			return
		}
		gl := float32(gain * math.Sqrt((1-pan)/2))
		gr := float32(gain * math.Sqrt((1+pan)/2))
		for i := start; i < end; i++ {
			s := float32(signal[i-start])
			audio[i*2] += s * gl
			audio[i*2+1] += s * gr
		}
	}

	clock := makeTime(totalDur)
	a155 := synthAir(rng, clock, 155)
	a620 := synthAir(rng, clock, 620)
	a1250 := synthAir(rng, clock, 1250)
	a275 := synthAir(rng, clock, 275)
	a1100 := synthAir(rng, clock, 1100)
	forest := make([]float64, len(clock))
	breeze := make([]float64, len(clock))
	for i, tv := range clock {
		fade := clampF(tv/0.4, 0, 1) * clampF((totalDur-tv)/1.2, 0, 1)
		f := 0.46*a155[i] + 0.18*a620[i] + 0.07*a1250[i]
		f *= 0.52 + 0.13*math.Sin(tv*1.6) + 0.06*math.Sin(tv*2.8+0.7)
		forest[i] = f * fade
		breeze[i] = (0.54*a275[i] + 0.10*a1100[i]) * fade
	}
	mix(0, forest, 0.155, -0.19)
	mix(0, breeze, 0.035, 0.53)

	// Creek takes over the stereo field through shots 1..3 if present.
	if len(cuts) > 4 {
		t := makeTime(cuts[4] - cuts[1] + 0.6)
		if len(t) > 0 {
			s320 := synthAir(rng, t, 320)
			s950 := synthAir(rng, t, 950)
			s2050 := synthAir(rng, t, 2050)
			s510 := synthAir(rng, t, 510)
			tEnd := t[len(t)-1]
			stream := make([]float64, len(t))
			leftBank := make([]float64, len(t))
			for i, tv := range t {
				rush := clampF(tv/1.12, 0, 1) * clampF((tEnd-tv)/1.35, 0, 1)
				stream[i] = (0.67*s320[i] + 0.18*s950[i] + 0.055*s2050[i]) * rush *
					(0.64 + 0.13*math.Sin(tv*2.7) + 0.08*math.Cos(tv*4.4))
				leftBank[i] = s510[i] * rush * (0.43 + 0.16*math.Sin(tv*2.1))
			}
			mix(cuts[1]-0.2, stream, 0.135, 0.37)
			mix(cuts[1]-0.2, leftBank, 0.047, -0.46)
		}
	}

	for _, step := range footsteps {
		t := makeTime(0.145)
		g1150 := synthAir(rng, t, 1150)
		g2200 := synthAir(rng, t, 2200)
		sig := make([]float64, len(t))
		for i, tv := range t {
			body := math.Sin(2 * math.Pi * (103*tv - 260*tv*tv))
			grit := 0.65*g1150[i] + 0.22*g2200[i]
			sig[i] = (0.65*body + 0.47*grit) * Envelope(tv, 0.008, 0.034)
		}
		baseGain := 0.073
		if step.Shot == 1 || step.Shot == 3 || step.Shot == 5 || step.Shot == 6 {
			baseGain = 0.12
		}
		gain := baseGain * (0.8 + rng.Float64()*(1.17-0.8))
		mix(step.At, sig, gain, step.Pan*0.62)
	}

	gusts := map[int][]float64{
		0: {5.42},
		1: {1.38, 3.35},
		3: {2.42},
		5: {6.43},
		6: {1.03, 2.58, 4.3},
		7: {1.1},
	}
	for shot := 0; shot < len(cuts)-1; shot++ {
		cues, ok := gusts[shot]
		if !ok {
			continue
		}
		gain := 0.15
		if shot == 6 {
			gain = 0.195
		}
		for _, cue := range cues {
			t := makeTime(1.31)
			n310 := synthAir(rng, t, 310)
			n730 := synthAir(rng, t, 730)
			n1350 := synthAir(rng, t, 1350)
			sig := make([]float64, len(t))
			for i, tv := range t {
				u := (tv - 0.58) / 0.25
				sig[i] = (0.60*n310[i] + 0.25*n730[i] + 0.075*n1350[i]) * math.Exp(-u*u)
			}
			mix(cuts[shot]+cue-0.53, sig, gain, 0.34)
		}
	}

	splash := func(at, pan, volume float64) {
		for i := 0; i < 4; i++ {
			t := makeTime(0.32 + float64(i)*0.06)
			freq := 420.0 + 120.0*float64(i)
			n2100 := synthAir(rng, t, 2100)
			n3550 := synthAir(rng, t, 3550)
			sig := make([]float64, len(t))
			for j, tv := range t {
				note := math.Sin(2 * math.Pi * (freq*tv - 290*tv*tv))
				sig[j] = (0.54*n2100[j] + 0.25*n3550[j] + 0.14*note) * Envelope(tv, 0.010, 0.064)
			}
			mix(at+float64(i)*0.043, sig, volume/(1+float64(i)*0.19), pan)
		}
	}
	if len(cuts) > 3 {
		splash(cuts[1]+opts.SeedSplash, 0.47, 0.18)
		splash(cuts[3]+2.24, -0.06, 0.25)
		splash(cuts[3]+3.84, 0.38, 0.29)
	}

	bell := func(at, pitch, gain, pan float64) {
		t := makeTime(1.7)
		sig := make([]float64, len(t))
		for i, tv := range t {
			body := math.Sin(2*math.Pi*pitch*tv) +
				0.17*math.Sin(2*math.Pi*pitch*2.006*tv)*math.Exp(-tv*4) +
				0.038*math.Sin(2*math.Pi*pitch*3.17*tv)*math.Exp(-tv*6)
			sig[i] = body * Envelope(tv, 0.052, 0.42)
		}
		mix(at, sig, gain*0.83, pan)
		mix(at+0.105, sig, gain*0.14, -pan*0.6)
	}

	if len(cuts) > 7 {
		cues := [][4]float64{
			{cuts[0] + opts.WindRelease, 659, 0.054, 0.12},
			{cuts[3] + 3.88, 784, 0.082, 0.36},
			{cuts[5] + opts.SoilSet, 587, 0.035, 0.28},
			{cuts[6] + 6.02, 523, 0.092, 0.01},
			{cuts[6] + 6.29, 659, 0.074, 0.30},
			{cuts[6] + 6.77, 880, 0.065, -0.17},
			{cuts[7] + 0.84, 784, 0.067, 0.14},
			{cuts[7] + 1.26, 988, 0.054, 0.42},
			{cuts[7] + 2.06, 1047, 0.041, -0.17},
			{cuts[7] + 10.37, 659, 0.04, 0.16},
		}
		for _, c := range cues {
			bell(c[0], c[1], c[2], c[3])
		}
	}

	var peak float64
	for _, s := range audio {
		a := math.Abs(float64(s))
		if a > peak {
			peak = a
		}
	}
	scale := 0.65 / math.Max(0.03, peak)
	if scale > 1.95 {
		scale = 1.95
	}
	out := make([]int16, len(audio))
	for i, s := range audio {
		v := clampF(float64(s)*scale, -1, 1) * 32767.0
		out[i] = int16(math.Round(v))
	}
	return out
}

// WriteWAV writes interleaved stereo 16-bit PCM samples as a RIFF/WAVE file.
func WriteWAV(path string, samples []int16, sampleRate int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	const channels = 2
	const bitsPerSample = 16
	dataLen := len(samples) * 2
	byteRate := sampleRate * channels * (bitsPerSample / 8)
	blockAlign := channels * (bitsPerSample / 8)

	buf := make([]byte, 44+dataLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataLen))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(byteRate))
	binary.LittleEndian.PutUint16(buf[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(buf[34:36], uint16(bitsPerSample))
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataLen))
	for i, s := range samples {
		binary.LittleEndian.PutUint16(buf[44+i*2:46+i*2], uint16(s))
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		return fmt.Errorf("write wav %s: %w", path, err)
	}
	return nil
}

// Soundtrack synthesizes and writes a stereo WAV soundtrack matching peach_story_sound.soundtrack.
func Soundtrack(path string, durations []float64, footsteps []Footstep, opts SoundOptions) error {
	samples := SynthesizeSoundtrack(durations, footsteps, opts)
	return WriteWAV(path, samples, SoundRate)
}

// GenerateSoundtrack writes the default 拾春-声音.wav into outDir.
func GenerateSoundtrack(outDir string) error {
	durations := make([]float64, len(Shots))
	for i, sh := range Shots {
		durations[i] = float64(sh.Frames*RecutStep) / 1000.0
	}
	footsteps := []Footstep{
		{At: 0.5, Pan: -0.4, Shot: 0},
		{At: 6.9, Pan: -0.2, Shot: 1},
		{At: 17.5, Pan: 0.1, Shot: 3},
	}
	return Soundtrack(filepath.Join(outDir, "拾春-声音.wav"), durations, footsteps, DefaultSoundOptions())
}
