package pet

import (
	"math"
	"sync"

	"dezirobroso/internal/inochi"
)

// MotionSyncConfig tunes pure-Go audio lip-sync analysis and envelope smoothing.
type MotionSyncConfig struct {
	// NoiseGate is the minimum RMS energy (in [0, 1]) treated as active speech.
	NoiseGate float64
	// Gain scales RMS above the noise gate into [0, 1] openness.
	Gain float64
	// AttackSec is the exponential attack time constant in seconds when opening.
	AttackSec float64
	// ReleaseSec is the exponential release time constant in seconds when closing.
	ReleaseSec float64
	// VowelSmoothSec is the exponential smoothing time constant for vowel weights
	// and MouthForm.
	VowelSmoothSec float64
	// MinOpen and MaxOpen bound MouthOpen inside [0, 1].
	MinOpen float64
	MaxOpen float64
}

// DefaultMotionSyncConfig returns calibrated speech defaults suitable for 16k-48kHz voice audio.
func DefaultMotionSyncConfig() MotionSyncConfig {
	return MotionSyncConfig{
		NoiseGate:      0.015,
		Gain:           4.5,
		AttackSec:      0.025,
		ReleaseSec:     0.095,
		VowelSmoothSec: 0.055,
		MinOpen:        0.0,
		MaxOpen:        1.0,
	}
}

func (c MotionSyncConfig) normalized() MotionSyncConfig {
	d := DefaultMotionSyncConfig()
	if c.NoiseGate < 0 || math.IsNaN(c.NoiseGate) {
		c.NoiseGate = d.NoiseGate
	}
	if c.Gain <= 0 || math.IsNaN(c.Gain) {
		c.Gain = d.Gain
	}
	if c.AttackSec <= 0 || math.IsNaN(c.AttackSec) {
		c.AttackSec = d.AttackSec
	}
	if c.ReleaseSec <= 0 || math.IsNaN(c.ReleaseSec) {
		c.ReleaseSec = d.ReleaseSec
	}
	if c.VowelSmoothSec <= 0 || math.IsNaN(c.VowelSmoothSec) {
		c.VowelSmoothSec = d.VowelSmoothSec
	}
	if math.IsNaN(c.MinOpen) || c.MinOpen < 0 {
		c.MinOpen = 0
	}
	if math.IsNaN(c.MaxOpen) || c.MaxOpen <= 0 || c.MaxOpen > 1 {
		c.MaxOpen = 1
	}
	if c.MinOpen > c.MaxOpen {
		c.MinOpen = c.MaxOpen
	}
	return c
}

// VowelWeights holds smoothed lip-sync vowel activations in [0, 1].
type VowelWeights struct {
	A float32 `json:"A"`
	I float32 `json:"I"`
	U float32 `json:"U"`
	E float32 `json:"E"`
	O float32 `json:"O"`
}

// MotionSyncFrame is the processed audio lip-sync output for a frame.
type MotionSyncFrame struct {
	MouthOpen     float32      `json:"mouthOpen"`
	MouthForm     float32      `json:"mouthForm"`
	Vowels        VowelWeights `json:"vowels"`
	DominantVowel string       `json:"dominantVowel,omitempty"`
	RMS           float64      `json:"rms"`
	ZCR           float64      `json:"zcr"`
	Speaking      bool         `json:"speaking"`
}

// MotionSyncProcessor computes pure-Go audio lip-sync from mono PCM frames
// using RMS energy, zero-crossing rate, and windowed Goertzel formant band
// ratios with attack/release envelope smoothing and a noise gate.
type MotionSyncProcessor struct {
	mu      sync.Mutex
	cfg     MotionSyncConfig
	open    float64
	form    float64
	vowels  [5]float64 // A, I, U, E, O
	current MotionSyncFrame
	work    []float64
}

// NewMotionSyncProcessor creates a MotionSyncProcessor with normalized defaults.
func NewMotionSyncProcessor(cfg MotionSyncConfig) *MotionSyncProcessor {
	return &MotionSyncProcessor{
		cfg: cfg.normalized(),
	}
}

// Reset clears the envelope and vowel history.
func (p *MotionSyncProcessor) Reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.open = 0
	p.form = 0
	p.vowels = [5]float64{}
	p.current = MotionSyncFrame{}
}

// Current returns the most recently computed lip-sync frame.
func (p *MotionSyncProcessor) Current() MotionSyncFrame {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.current
}

// ProcessInt16 converts mono 16-bit signed PCM frames to normalized float samples
// and updates the lip-sync envelope and vowel weights.
func (p *MotionSyncProcessor) ProcessInt16(samples []int16, sampleRate int) MotionSyncFrame {
	if len(samples) == 0 || sampleRate <= 0 {
		return p.Current()
	}
	f32 := make([]float32, len(samples))
	const inv = 1.0 / 32768.0
	for i, s := range samples {
		f32[i] = float32(float64(s) * inv)
	}
	return p.ProcessFloat32(f32, sampleRate)
}

// ProcessFloat32 analyzes a mono float32 PCM frame (nominally in [-1, 1]) at
// sampleRate Hz and returns the smoothed MotionSyncFrame.
func (p *MotionSyncProcessor) ProcessFloat32(samples []float32, sampleRate int) MotionSyncFrame {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(samples) == 0 || sampleRate <= 0 {
		return p.current
	}

	n := len(samples)
	if cap(p.work) < n {
		p.work = make([]float64, n)
	} else {
		p.work = p.work[:n]
	}

	var sumSq float64
	var crossings int
	var prev float64
	for i, s := range samples {
		v := float64(s)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 0
		}
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		sumSq += v * v
		if i > 0 && ((prev >= 0 && v < 0) || (prev < 0 && v >= 0)) {
			crossings++
		}
		prev = v
		// Apply Hann window into analysis buffer to minimize Goertzel leakage.
		w := 1.0
		if n > 1 {
			w = 0.5 * (1 - math.Cos(2*math.Pi*float64(i)/float64(n-1)))
		}
		p.work[i] = v * w
	}

	rms := math.Sqrt(sumSq / float64(n))
	zcr := 0.0
	if n > 1 {
		zcr = float64(crossings) / float64(n-1)
	}
	dt := float64(n) / float64(sampleRate)
	if dt <= 0 {
		dt = 1.0 / 60.0
	}

	speaking := rms > p.cfg.NoiseGate
	targetOpen := p.cfg.MinOpen
	var targetVowels [5]float64
	targetForm := 0.0

	if speaking {
		// Map energy above noise gate with soft compression.
		above := (rms - p.cfg.NoiseGate) * p.cfg.Gain
		rawOpen := above / (1.0 + 0.35*above)
		if rawOpen > 1 {
			rawOpen = 1
		}

		bands := formantBands(p.work, float64(sampleRate))
		// Unvoiced sibilants / high-ZCR consonants narrow jaw opening.
		sibilance := 0.0
		totalBand := bands[0] + bands[1] + bands[2] + bands[3] + bands[4] + bands[5]
		if totalBand > 1e-12 {
			sibilance = bands[5] / totalBand
		}
		fricativeDamp := 1.0
		if zcr > 0.28 || sibilance > 0.55 {
			fricativeDamp = 0.55
		}
		targetOpen = p.cfg.MinOpen + (p.cfg.MaxOpen-p.cfg.MinOpen)*rawOpen*fricativeDamp

		targetVowels = classifyVowels(bands, zcr)
		// MouthForm: +1 spread (I/E), -1 rounded/puckered (U/O), ~0 open central (A).
		targetForm = Clamp(
			0.90*targetVowels[1] +
				0.55*targetVowels[3] +
				0.05*targetVowels[0] -
				0.55*targetVowels[4] -
				0.90*targetVowels[2],
		)
	}

	// Asymmetric attack / release envelope on MouthOpen.
	tau := p.cfg.ReleaseSec
	if targetOpen > p.open {
		tau = p.cfg.AttackSec
	}
	openAlpha := expAlpha(dt, tau)
	p.open += (targetOpen - p.open) * openAlpha
	p.open = clamp01(p.open)

	// Smooth vowel weights and MouthForm.
	vAlpha := expAlpha(dt, p.cfg.VowelSmoothSec)
	for i := range p.vowels {
		p.vowels[i] += (targetVowels[i] - p.vowels[i]) * vAlpha
		p.vowels[i] = clamp01(p.vowels[i])
	}
	p.form += (targetForm - p.form) * vAlpha
	p.form = Clamp(p.form)

	dominant := ""
	bestVal := 0.08
	vowelNames := [5]string{"A", "I", "U", "E", "O"}
	for i, v := range p.vowels {
		if v > bestVal {
			bestVal = v
			dominant = vowelNames[i]
		}
	}

	p.current = MotionSyncFrame{
		MouthOpen: float32(p.open),
		MouthForm: float32(p.form),
		Vowels: VowelWeights{
			A: float32(p.vowels[0]),
			I: float32(p.vowels[1]),
			U: float32(p.vowels[2]),
			E: float32(p.vowels[3]),
			O: float32(p.vowels[4]),
		},
		DominantVowel: dominant,
		RMS:           rms,
		ZCR:           zcr,
		Speaking:      speaking,
	}
	return p.current
}

// Parameters returns a flat Inochi2D parameter map from the current frame.
func (p *MotionSyncProcessor) Parameters() map[string]float32 {
	f := p.Current()
	return map[string]float32{
		"MouthOpen": f.MouthOpen,
		"MouthForm": f.MouthForm,
		"VowelA":    f.Vowels.A,
		"VowelI":    f.Vowels.I,
		"VowelU":    f.Vowels.U,
		"VowelE":    f.Vowels.E,
		"VowelO":    f.Vowels.O,
	}
}

// ApplyPose writes the current lip-sync channels into an Inochi2D Pose.
func (p *MotionSyncProcessor) ApplyPose(pose inochi.Pose) {
	if pose == nil {
		return
	}
	for k, v := range p.Parameters() {
		pose[k] = inochi.Pair{v, 0}
	}
}

// formantBands measures acoustic energy across 6 speech formant sub-bands via Goertzel:
//
//	0: Low F1        (260-380 Hz)  -> /i/, /u/
//	1: Mid F1        (450-590 Hz)  -> /e/, /o/
//	2: High F1/Lo F2 (680-950 Hz)  -> /a/ F1, /u/ F2, /o/ F2
//	3: Mid F2        (1080-1500 Hz)-> /a/ F2
//	4: High F2       (1750-2600 Hz)-> /i/ F2, /e/ F2
//	5: Sibilant      (3000-4400 Hz)-> /s/, /sh/ fricatives
func formantBands(windowed []float64, sampleRate float64) [6]float64 {
	// Dense overlapping probe grid so 15-30ms Hann-windowed frames have no spectral notches.
	probes := [6][]float64{
		{250, 290, 330, 375},
		{440, 485, 530, 580},
		{680, 740, 800, 860, 920},
		{1060, 1140, 1220, 1300, 1390, 1480},
		{1750, 1870, 1990, 2110, 2240, 2380, 2520},
		{2950, 3300, 3650, 4050, 4450},
	}
	nyquist := 0.48 * sampleRate
	var bands [6]float64
	for b, freqs := range probes {
		var peak float64
		for _, f := range freqs {
			if f >= nyquist {
				continue
			}
			m := goertzelMagnitude(windowed, sampleRate, f)
			if m > peak {
				peak = m
			}
		}
		bands[b] = peak
	}
	return bands
}

// goertzelMagnitude computes the normalized DFT bin magnitude at freq Hz.
func goertzelMagnitude(samples []float64, sampleRate, freq float64) float64 {
	n := len(samples)
	if n == 0 || sampleRate <= 0 || freq <= 0 || freq >= sampleRate*0.5 {
		return 0
	}
	omega := 2.0 * math.Pi * freq / sampleRate
	coeff := 2.0 * math.Cos(omega)
	var s1, s2 float64
	for _, x := range samples {
		s0 := x + coeff*s1 - s2
		s2 = s1
		s1 = s0
	}
	power := s1*s1 + s2*s2 - coeff*s1*s2
	if power < 0 {
		power = 0
	}
	return math.Sqrt(power) / float64(n)
}

// classifyVowels converts the 6 formant band magnitudes into normalized [A, I, U, E, O] weights.
func classifyVowels(bands [6]float64, zcr float64) [5]float64 {
	sum := bands[0] + bands[1] + bands[2] + bands[3] + bands[4]
	if sum <= 1e-12 {
		return [5]float64{}
	}
	var b [5]float64
	for i := 0; i < 5; i++ {
		b[i] = bands[i] / sum
	}

	// Each Japanese/English cardinal vowel activates a distinct (F1, F2) band pair:
	//   A: High F1 (b[2]) + Mid F2 (b[3])
	//   I: Low F1  (b[0]) + High F2 (b[4])
	//   U: Low F1  (b[0]) + Low F2  (b[2])
	//   E: Mid F1  (b[1]) + High F2 (b[4])
	//   O: Mid F1  (b[1]) + Low F2  (b[2])
	// Combine geometric pair resonance with a small linear support term while
	// penalizing incompatible out-of-vowel bands.
	pairScore := func(f1, f2, anti float64) float64 {
		g := math.Sqrt(f1 * f2)
		s := g + 0.12*(f1+f2) - 0.35*anti
		if s < 0 {
			return 0
		}
		return s * s
	}

	raw := [5]float64{
		pairScore(b[2], b[3], b[0]+b[4]), // A
		pairScore(b[0], b[4], b[1]+b[2]), // I
		pairScore(b[0], b[2], b[3]+b[4]), // U
		pairScore(b[1], b[4], b[0]+b[2]), // E
		pairScore(b[1], b[2], b[0]+b[4]), // O
	}

	// Very high ZCR with strong high-band energy biases slightly toward spread /i/ shape.
	if zcr > 0.30 && bands[5] > 0.5*sum {
		raw[1] += 0.15
	}

	var total float64
	for _, v := range raw {
		total += v
	}
	if total <= 1e-12 {
		// Fallback to neutral open vowel A when energy is flat.
		return [5]float64{1, 0, 0, 0, 0}
	}
	for i := range raw {
		raw[i] /= total
	}
	return raw
}

func expAlpha(dt, tau float64) float64 {
	if dt <= 0 {
		return 0
	}
	if tau <= 1e-9 {
		return 1
	}
	return 1 - math.Exp(-dt/tau)
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
