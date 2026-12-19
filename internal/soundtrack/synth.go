package soundtrack

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
)

// Supported styles.
const (
	StyleAmbient = "ambient"
	StyleSketch  = "sketch"
	StyleFoley   = "foley"
)

const (
	DefaultSampleRate      = 44100
	DefaultGain            = 0.55
	DefaultBrushGain       = 0.045
	DefaultFoleyBrushGain  = 0.09
	DefaultTempo           = 56.0

	maxDurationMS = 20 * 60 * 1000
)

// Options configures the deterministic soundtrack synthesizer.
type Options struct {
	SampleRate int
	Style      string // ambient (default) or sketch
	Key        string // root note name, default D
	Minor      bool
	Seed       int64
	Gain       float64 // master gain, default 0.55
	Brush      bool    // paint brush foley on brush events
	BrushGain  float64 // brush foley gain, default 0.06
	Tempo      float64 // arpeggio notes per minute, default 56
}

func (o Options) resolved() Options {
	if o.SampleRate <= 0 {
		o.SampleRate = DefaultSampleRate
	}
	if o.Style == "" {
		o.Style = StyleAmbient
	}
	if strings.TrimSpace(o.Key) == "" {
		o.Key = "D"
	}
	if o.Gain <= 0 {
		o.Gain = DefaultGain
	}
	if o.BrushGain <= 0 {
		if o.Style == StyleFoley {
			o.BrushGain = DefaultFoleyBrushGain
		} else {
			o.BrushGain = DefaultBrushGain
		}
	}
	if o.Tempo <= 0 {
		o.Tempo = DefaultTempo
	}
	return o
}

// Validate checks option ranges before synthesis.
func (o Options) Validate() error {
	if o.SampleRate != 0 && (o.SampleRate < 22050 || o.SampleRate > 96000) {
		return errors.New("E_SCHEMA: -sample-rate must be in [22050, 96000]")
	}
	switch o.Style {
	case "", StyleAmbient, StyleSketch, StyleFoley:
	default:
		return fmt.Errorf("E_SCHEMA: unsupported style %q (use ambient, sketch, or foley)", o.Style)
	}
	if strings.TrimSpace(o.Key) != "" {
		if _, ok := keySemitone(o.Key); !ok {
			return fmt.Errorf("E_SCHEMA: unsupported key %q (use C, C#, D, Eb, E, F, F#, G, Ab, A, Bb, B)", o.Key)
		}
	}
	if o.Gain < 0 || o.Gain > 2 {
		return errors.New("E_SCHEMA: -gain must be in [0, 2]")
	}
	if o.BrushGain < 0 || o.BrushGain > 2 {
		return errors.New("E_SCHEMA: -brush-gain must be in [0, 2]")
	}
	if o.Tempo < 0 || o.Tempo > 240 {
		return errors.New("E_SCHEMA: -tempo must be in [0, 240]")
	}
	return nil
}

// Track is a rendered stereo soundtrack.
type Track struct {
	SampleRate int
	Left       []float32
	Right      []float32
}

// DurationMS returns the rendered length in milliseconds.
func (t *Track) DurationMS() int64 {
	if t == nil || t.SampleRate <= 0 {
		return 0
	}
	return int64(len(t.Left)) * 1000 / int64(t.SampleRate)
}

func (t *Track) stats() (peak, rms float64) {
	if t == nil || len(t.Left) == 0 {
		return 0, 0
	}
	var sum float64
	for i := range t.Left {
		l := math.Abs(float64(t.Left[i]))
		r := math.Abs(float64(t.Right[i]))
		if l > peak {
			peak = l
		}
		if r > peak {
			peak = r
		}
		sum += float64(t.Left[i])*float64(t.Left[i]) + float64(t.Right[i])*float64(t.Right[i])
	}
	return peak, math.Sqrt(sum / float64(2*len(t.Left)))
}

// SectionReport describes how one timeline section was scored.
type SectionReport struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	StartMS int64  `json:"start_ms"`
	EndMS   int64  `json:"end_ms"`
	Chord   string `json:"chord,omitempty"`
}

// Report summarizes a synthesized soundtrack.
type Report struct {
	Style      string          `json:"style"`
	Key        string          `json:"key"`
	Minor      bool            `json:"minor"`
	Seed       int64           `json:"seed"`
	SampleRate int             `json:"sample_rate"`
	DurationMS int64           `json:"duration_ms"`
	Peak       float64         `json:"peak"`
	RMS        float64         `json:"rms"`
	Strokes    int             `json:"strokes"`
	Sections   []SectionReport `json:"sections"`
}

var noteSemitones = map[string]int{
	"C": 0, "C#": 1, "Db": 1, "D": 2, "D#": 3, "Eb": 3, "E": 4, "F": 5,
	"F#": 6, "Gb": 6, "G": 7, "G#": 8, "Ab": 8, "A": 9, "A#": 10, "Bb": 10, "B": 11,
}

var noteNames = []string{"C", "C#", "D", "Eb", "E", "F", "F#", "G", "Ab", "A", "Bb", "B"}

func keySemitone(name string) (int, bool) {
	s, ok := noteSemitones[strings.TrimSpace(name)]
	return s, ok
}

func midiFreq(m int) float64 {
	return 440.0 * math.Pow(2, float64(m-69)/12.0)
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) || v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

type chord struct {
	root  int // semitones above the key root
	third int // 4 = major, 3 = minor
}

func (c chord) name(keySemi int) string {
	n := noteNames[(keySemi+c.root)%12]
	if c.third == 3 {
		return n + "m"
	}
	return n
}

func progression(minor bool) []chord {
	if minor {
		return []chord{{0, 3}, {8, 4}, {5, 3}, {7, 3}}
	}
	return []chord{{0, 4}, {9, 3}, {5, 4}, {7, 4}}
}

func pentatonic(minor bool) []int {
	if minor {
		return []int{0, 3, 5, 7, 10}
	}
	return []int{0, 2, 4, 7, 9}
}

func chordNotes(root int, c chord) []int {
	return []int{root + c.root, root + c.root + c.third, root + c.root + 7, root + c.root + 12}
}

func chordTones(root int, c chord) []int {
	return []int{root + 12 + c.root, root + 12 + c.root + c.third, root + 12 + c.root + 7, root + 24 + c.root, root + 24 + c.root + c.third}
}

var arpPattern = []int{0, 1, 2, 3, 4, 3, 2, 1}

type mixer struct {
	sr        int
	l, r      []float32
	rnd       *rand.Rand
	brushGain float64
}

func newMixer(samples, sr int, seed int64, brushGain float64) *mixer {
	return &mixer{
		sr:        sr,
		l:         make([]float32, samples),
		r:         make([]float32, samples),
		rnd:       rand.New(rand.NewSource(seed)),
		brushGain: brushGain,
	}
}

func (m *mixer) ms(v int64) int {
	if v <= 0 {
		return 0
	}
	return int(float64(v) / 1000.0 * float64(m.sr))
}

func panGains(pan float64) (float64, float64) {
	a := (clamp(pan, -1, 1) + 1) * math.Pi / 4
	return math.Cos(a), math.Sin(a)
}

// pad sustains a soft chord with a slow attack and a release tail that overlaps the next section.
func (m *mixer) pad(notes []int, startMS, endMS int64, amp float64) {
	start := m.ms(startMS)
	dur := m.ms(endMS) - start
	if dur <= 0 || len(notes) == 0 {
		return
	}
	sr := float64(m.sr)
	attack := int(0.9 * sr)
	release := int(1.6 * sr)
	total := dur + release
	for i, note := range notes {
		f := midiFreq(note)
		pan := 0.0
		if len(notes) > 1 {
			pan = -0.6 + 1.2*float64(i)/float64(len(notes)-1)
		}
		gl, gr := panGains(pan)
		gain := amp / float64(len(notes))
		for _, det := range []float64{-0.003, 0.003} {
			phase := m.rnd.Float64() * 2 * math.Pi
			w := 2 * math.Pi * f * (1 + det) / sr
			for s := 0; s < total; s++ {
				idx := start + s
				if idx >= len(m.l) {
					break
				}
				env := 1.0
				switch {
				case s < attack:
					env = float64(s) / float64(attack)
				case s > dur:
					env = 1 - float64(s-dur)/float64(release)
					if env < 0 {
						env = 0
					}
				}
				ph := w*float64(s) + phase
				v := (math.Sin(ph) + 0.32*math.Sin(2*ph)) * env * gain
				m.l[idx] += float32(v * gl)
				m.r[idx] += float32(v * gr)
			}
		}
	}
}

// bell plays a short FM bell that marks section boundaries.
func (m *mixer) bell(note int, startMS int64, amp, pan float64) {
	f := midiFreq(note)
	start := m.ms(startMS)
	n := int(2.2 * float64(m.sr))
	gl, gr := panGains(pan)
	for s := 0; s < n; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		t := float64(s) / float64(m.sr)
		mod := math.Exp(-t*3.0) * 1.1
		v := math.Sin(2*math.Pi*f*t + mod*math.Sin(2*math.Pi*f*3.51*t))
		env := math.Exp(-t*2.4) * math.Min(1, t/0.004)
		v *= env * amp
		m.l[idx] += float32(v * gl)
		m.r[idx] += float32(v * gr)
	}
}

// pluck plays a soft decaying note used by the arpeggio and the reassemble descent.
func (m *mixer) pluck(note int, startMS int64, amp, pan float64) {
	f := midiFreq(note)
	start := m.ms(startMS)
	n := int(1.1 * float64(m.sr))
	gl, gr := panGains(pan)
	for s := 0; s < n; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		t := float64(s) / float64(m.sr)
		env := math.Exp(-t*4.5) * math.Min(1, t/0.003)
		v := (math.Sin(2*math.Pi*f*t) + 0.28*math.Sin(4*math.Pi*f*t)) * env * amp
		m.l[idx] += float32(v * gl)
		m.r[idx] += float32(v * gr)
	}
}

// arp sprinkles sparse plucked chord tones across a section.
func (m *mixer) arp(tones []int, startMS, endMS int64, o Options, intensity float64) {
	if len(tones) == 0 {
		return
	}
	interval := 60.0 / o.Tempo
	if o.Style == StyleSketch {
		interval /= 2
	}
	start := float64(startMS) / 1000.0
	end := float64(endMS) / 1000.0
	step := 0
	for t := start + interval*0.5; t < end-0.15; t += interval {
		note := tones[arpPattern[step%len(arpPattern)]%len(tones)]
		amp := (0.09 + 0.06*intensity) * (0.8 + 0.4*m.rnd.Float64())
		pan := m.rnd.Float64()*1.2 - 0.6
		m.pluck(note, int64(t*1000), amp, pan)
		step++
	}
}

// brush renders a short filtered-noise burst for one painting stroke.
func (m *mixer) brush(st Stroke) {
	start := m.ms(st.StartMS)
	dur := int(clamp(st.Weight*0.09, 0.025, 0.11) * float64(m.sr))
	if dur <= 0 {
		return
	}
	amp := m.brushGain * (0.35 + 0.65*st.Weight)
	gl, gr := panGains(m.rnd.Float64()*1.2 - 0.6)
	cutoff := 900.0 + 1400.0*st.Weight
	a := 1 - math.Exp(-2*math.Pi*cutoff/float64(m.sr))
	var lp, prev float64
	for s := 0; s < dur; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		x := m.rnd.Float64()*2 - 1
		lp += a * (x - lp)
		hp := lp - prev
		prev = lp
		env := math.Min(1, float64(s)/(0.004*float64(m.sr))) * (1 - float64(s)/float64(dur))
		v := hp * env * amp
		m.l[idx] += float32(v * gl)
		m.r[idx] += float32(v * gr)
	}
}

// brushFoley renders stage-aware physical painting foley (pencil/fineliner grain for
// guides/lineart, soft wet wash for fills/shadows, airy stipple shimmer for highlights/textures).
func (m *mixer) brushFoley(st Stroke) {
	start := m.ms(st.StartMS)
	stage := strings.ToLower(st.Stage)
	var minDur, maxDur, loCut, hiCut, gainScale float64
	switch {
	case strings.Contains(stage, "guide") || strings.Contains(stage, "structure") || strings.Contains(stage, "line"):
		// Crisp graphite / fineliner scratch on paper
		minDur, maxDur = 0.03, 0.14
		loCut, hiCut = 1500, 3800
		gainScale = 1.0
	case strings.Contains(stage, "base") || strings.Contains(stage, "fill") || strings.Contains(stage, "shadow"):
		// Broader soft brush / watercolor wash sweep
		minDur, maxDur = 0.06, 0.22
		loCut, hiCut = 420, 1450
		gainScale = 0.85
	case strings.Contains(stage, "highlight") || strings.Contains(stage, "texture") || strings.Contains(stage, "variant"):
		// Delicate stipple / airy sparkle brush touch
		minDur, maxDur = 0.03, 0.12
		loCut, hiCut = 2400, 5400
		gainScale = 0.78
	default:
		minDur, maxDur = 0.035, 0.14
		loCut, hiCut = 1000, 2600
		gainScale = 0.9
	}
	dur := int(clamp(st.Weight*maxDur, minDur, maxDur) * float64(m.sr))
	if dur <= 0 {
		return
	}
	amp := m.brushGain * gainScale * (0.38 + 0.62*st.Weight)
	gl, gr := panGains(m.rnd.Float64()*1.3 - 0.65)
	sr := float64(m.sr)
	aHi := 1 - math.Exp(-2*math.Pi*hiCut/sr)
	aLo := 1 - math.Exp(-2*math.Pi*loCut/sr)
	var lpHi, lpLo float64
	grainFreq := 18.0 + 36.0*m.rnd.Float64()
	grainPhase := m.rnd.Float64() * 2 * math.Pi
	for s := 0; s < dur; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		x := m.rnd.Float64()*2 - 1
		lpHi += aHi * (x - lpHi)
		lpLo += aLo * (x - lpLo)
		bp := lpHi - lpLo
		p := float64(s) / float64(dur)
		// Smooth paper-grain amplitude modulation for tactile realism.
		grain := 0.75 + 0.25*math.Sin(2*math.Pi*grainFreq*(float64(s)/sr)+grainPhase)
		env := math.Min(1, p/0.14) * math.Pow(1-p, 1.3)
		v := bp * env * grain * amp
		m.l[idx] += float32(v * gl)
		m.r[idx] += float32(v * gr)
	}
}

// stageSwish adds a harmony-free soft paper-turn / air swish at stage boundaries.
func (m *mixer) stageSwish(startMS int64, intensity float64) {
	start := m.ms(startMS)
	sr := float64(m.sr)
	dur := int(0.28 * sr)
	if dur <= 0 {
		return
	}
	amp := 0.08 + 0.04*intensity
	pan := -0.25 + 0.5*intensity
	gl, gr := panGains(pan)
	var lpHi, lpLo float64
	for s := 0; s < dur; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		p := float64(s) / float64(dur)
		hiCut := 900.0 + 2200.0*math.Sin(math.Pi*p)
		loCut := 260.0 + 500.0*p
		aHi := 1 - math.Exp(-2*math.Pi*hiCut/sr)
		aLo := 1 - math.Exp(-2*math.Pi*loCut/sr)
		x := m.rnd.Float64()*2 - 1
		lpHi += aHi * (x - lpHi)
		lpLo += aLo * (x - lpLo)
		env := math.Sin(math.Pi * p)
		v := (lpHi - lpLo) * env * env * amp
		m.l[idx] += float32(v * gl)
		m.r[idx] += float32(v * gr)
	}
}

// foleyReveal marks the finished artwork reveal with a clean, pitch-neutral air bloom and soft click.
func (m *mixer) foleyReveal(startMS int64) {
	start := m.ms(startMS)
	sr := float64(m.sr)
	// Crisp shutter-like transient (18ms)
	clickN := int(0.022 * sr)
	var prev float64
	for s := 0; s < clickN; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		t := float64(s) / sr
		x := m.rnd.Float64()*2 - 1
		hp := x - prev
		prev = x
		v := hp * math.Exp(-t*180) * 0.18
		m.l[idx] += float32(v)
		m.r[idx] += float32(v)
	}
	// Warm stereo air bloom (650ms)
	bloomN := int(0.65 * sr)
	var lpL, lpR float64
	for s := 0; s < bloomN; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		p := float64(s) / float64(bloomN)
		cut := 1800.0 * math.Exp(-p*2.0) + 320.0
		a := 1 - math.Exp(-2*math.Pi*cut/sr)
		lpL += a * ((m.rnd.Float64()*2 - 1) - lpL)
		lpR += a * ((m.rnd.Float64()*2 - 1) - lpR)
		env := math.Min(1, p/0.12) * math.Exp(-p*3.4)
		m.l[idx] += float32(lpL * env * 0.20)
		m.r[idx] += float32(lpR * env * 0.20)
	}
}

// foleyRiser renders a pitch-neutral bandpass air riser + low sub swell into explode_peak.
func (m *mixer) foleyRiser(startMS, endMS int64) {
	start := m.ms(startMS)
	n := m.ms(endMS) - start
	if n <= 0 {
		return
	}
	sr := float64(m.sr)
	var lpHiL, lpLoL, lpHiR, lpLoR, subPhase float64
	for s := 0; s < n; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		p := float64(s) / float64(n)
		curve := p * p
		hiCut := 350.0 + 4400.0*curve
		loCut := 140.0 + 1200.0*curve
		aHi := 1 - math.Exp(-2*math.Pi*hiCut/sr)
		aLo := 1 - math.Exp(-2*math.Pi*loCut/sr)
		xL := m.rnd.Float64()*2 - 1
		xR := m.rnd.Float64()*2 - 1
		lpHiL += aHi * (xL - lpHiL)
		lpLoL += aLo * (xL - lpLoL)
		lpHiR += aHi * (xR - lpHiR)
		lpLoR += aLo * (xR - lpLoR)

		subFreq := 42.0 + 38.0*curve
		subPhase += 2 * math.Pi * subFreq / sr
		sub := math.Sin(subPhase) * 0.14 * curve

		env := curve * math.Min(1, (1-p)/0.02+0.2)
		m.l[idx] += float32((lpHiL-lpLoL)*0.26*env + sub)
		m.r[idx] += float32((lpHiR-lpLoR)*0.26*env + sub)
	}
}

// foleyImpact delivers a key-agnostic cinematic sub-drop + crisp cel-card spread burst at explode_peak.
func (m *mixer) foleyImpact(startMS int64) {
	start := m.ms(startMS)
	sr := float64(m.sr)
	// Sub-bass punch (75Hz -> 34Hz pitch drop over 0.7s, harmony-neutral)
	subN := int(0.75 * sr)
	var phase float64
	for s := 0; s < subN; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		t := float64(s) / sr
		freq := 34.0 + 44.0*math.Exp(-t*9.5)
		phase += 2 * math.Pi * freq / sr
		env := math.Min(1, t/0.005) * math.Exp(-t*4.8)
		v := math.Sin(phase) * env * 0.48
		m.l[idx] += float32(v)
		m.r[idx] += float32(v)
	}
	// Stereo air/glass card fan-out burst (0.9s)
	airN := int(0.9 * sr)
	var lpL, lpR float64
	for s := 0; s < airN; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		t := float64(s) / sr
		cut := 4800.0*math.Exp(-t*3.5) + 450.0
		a := 1 - math.Exp(-2*math.Pi*cut/sr)
		lpL += a * ((m.rnd.Float64()*2 - 1) - lpL)
		lpR += a * ((m.rnd.Float64()*2 - 1) - lpR)
		env := math.Min(1, t/0.008) * math.Exp(-t*3.6)
		m.l[idx] += float32(lpL * env * 0.30)
		m.r[idx] += float32(lpR * env * 0.30)
	}
}

// foleyReassemble renders a reverse-pull air whoosh ending in a tactile magnetic lock-in snap.
func (m *mixer) foleyReassemble(startMS, endMS int64) {
	start := m.ms(startMS)
	n := m.ms(endMS) - start
	if n <= 0 {
		return
	}
	sr := float64(m.sr)
	var lpHi, lpLo float64
	for s := 0; s < n; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		p := float64(s) / float64(n)
		hiCut := 3400.0*(1-0.65*p) + 400.0
		loCut := 300.0 + 700.0*p
		aHi := 1 - math.Exp(-2*math.Pi*hiCut/sr)
		aLo := 1 - math.Exp(-2*math.Pi*loCut/sr)
		x := m.rnd.Float64()*2 - 1
		lpHi += aHi * (x - lpHi)
		lpLo += aLo * (x - lpLo)
		env := math.Pow(p, 1.5) * math.Min(1, (1-p)/0.04+0.15)
		v := (lpHi - lpLo) * env * 0.24
		m.l[idx] += float32(v)
		m.r[idx] += float32(v)
	}
	// Tactile lock-in thump + crisp click at EndMS
	lockStart := m.ms(endMS)
	lockN := int(0.16 * sr)
	var phase float64
	for s := 0; s < lockN; s++ {
		idx := lockStart + s
		if idx >= len(m.l) {
			break
		}
		t := float64(s) / sr
		freq := 68.0 + 90.0*math.Exp(-t*45.0)
		phase += 2 * math.Pi * freq / sr
		thump := math.Sin(phase) * math.Exp(-t*22.0) * 0.28
		click := (m.rnd.Float64()*2 - 1) * math.Exp(-t*140.0) * 0.14
		v := thump + click
		m.l[idx] += float32(v)
		m.r[idx] += float32(v)
	}
}

// riser builds tension into the exploded-layer peak.
func (m *mixer) riser(startMS, endMS int64, root int) {
	start := m.ms(startMS)
	n := m.ms(endMS) - start
	if n <= 0 {
		return
	}
	f0, f1 := midiFreq(root+12), midiFreq(root+24)
	sr := float64(m.sr)
	var lp, phase float64
	for s := 0; s < n; s++ {
		idx := start + s
		if idx >= len(m.l) {
			break
		}
		p := float64(s) / float64(n)
		cut := 400.0 + 3200.0*p*p
		a := 1 - math.Exp(-2*math.Pi*cut/sr)
		lp += a * ((m.rnd.Float64()*2 - 1) - lp)
		freq := f0 + (f1-f0)*p*p
		phase += 2 * math.Pi * freq / sr
		v := (lp*0.45 + math.Sin(phase)*0.4) * 0.18 * p * p
		m.l[idx] += float32(v)
		m.r[idx] += float32(v)
	}
}

// impact marks the exploded-layer peak with a wide chord and a shimmer of high bells.
func (m *mixer) impact(root int, startMS int64) {
	start := m.ms(startMS)
	n := int(3.2 * float64(m.sr))
	for i, note := range []int{root, root + 12, root + 19, root + 24} {
		f := midiFreq(note)
		gl, gr := panGains(-0.5 + 0.33*float64(i))
		for s := 0; s < n; s++ {
			idx := start + s
			if idx >= len(m.l) {
				break
			}
			t := float64(s) / float64(m.sr)
			env := math.Exp(-t*1.2) * math.Min(1, t/0.006)
			v := (math.Sin(2*math.Pi*f*t) + 0.4*math.Sin(4*math.Pi*f*t)) * env * 0.14
			m.l[idx] += float32(v * gl)
			m.r[idx] += float32(v * gr)
		}
	}
	for i := 0; i < 5; i++ {
		at := startMS + int64(i)*240 + int64(m.rnd.Float64()*60)
		m.bell(root+24+pentatonic(false)[i%5], at, 0.08, m.rnd.Float64()*1.4-0.7)
	}
}

// descent plays a falling pentatonic run while the layers reassemble.
func (m *mixer) descent(root int, startMS, endMS int64, minor bool) {
	span := endMS - startMS
	if span <= 0 {
		return
	}
	scale := pentatonic(minor)
	steps := 6
	for i := 0; i < steps; i++ {
		at := startMS + span*int64(i)/int64(steps)
		note := root + 24 - scale[(steps-1-i)%len(scale)]
		m.pluck(note, at, 0.14, m.rnd.Float64()*1.2-0.6)
	}
	m.bell(root+24, endMS, 0.2, 0)
}

// reverbChannel applies a small Schroeder reverb for space.
func reverbChannel(in []float32, sr, offset int) []float32 {
	out := make([]float32, len(in))
	scale := float64(sr) / 44100.0
	const fb, damp = 0.84, 0.2
	for _, d := range []int{1557, 1617, 1491, 1422, 1277, 1356} {
		D := int(float64(d+offset) * scale)
		if D < 1 {
			continue
		}
		buf := make([]float32, D)
		idx := 0
		var store float32
		for i := range in {
			y := buf[idx]
			store = y*(1-damp) + store*damp
			buf[idx] = in[i] + store*fb
			out[i] += y
			idx++
			if idx == D {
				idx = 0
			}
		}
	}
	for _, d := range []int{225, 556, 441} {
		D := int(float64(d+offset) * scale)
		if D < 1 {
			continue
		}
		buf := make([]float32, D)
		idx := 0
		for i := range out {
			bo := buf[idx]
			x := out[i]
			y := -0.5*x + bo
			buf[idx] = x + 0.5*y
			out[i] = y
			idx++
			if idx == D {
				idx = 0
			}
		}
	}
	return out
}

func (m *mixer) finish(o Options) *Track {
	wet := float32(0.34)
	if o.Style == StyleFoley {
		// Keep physical foley dry and intimate so it sits cleanly over an external BGM track.
		wet = 0.14
	}
	rl := reverbChannel(m.l, m.sr, 0)
	rr := reverbChannel(m.r, m.sr, 23)
	n := len(m.l)
	l := make([]float32, n)
	r := make([]float32, n)
	var peak float64
	for i := 0; i < n; i++ {
		l[i] = m.l[i]*(1-wet) + rl[i]*wet
		r[i] = m.r[i]*(1-wet) + rr[i]*wet
		peak = math.Max(peak, math.Max(math.Abs(float64(l[i])), math.Abs(float64(r[i]))))
	}
	scale := 1.0
	if peak > 0 {
		scale = 0.9 * o.Gain / peak
	}
	fadeIn := int(0.03 * float64(m.sr))
	fadeOut := int(math.Min(1.5, float64(n)/float64(m.sr)*0.15) * float64(m.sr))
	for i := 0; i < n; i++ {
		g := scale
		if fadeIn > 0 && i < fadeIn {
			g *= float64(i) / float64(fadeIn)
		}
		if fadeOut > 0 && i > n-fadeOut {
			g *= float64(n-i) / float64(fadeOut)
		}
		l[i] = float32(clamp(float64(l[i])*g, -1, 1))
		r[i] = float32(clamp(float64(r[i])*g, -1, 1))
	}
	return &Track{SampleRate: m.sr, Left: l, Right: r}
}

// Synthesize renders a deterministic soundtrack aligned to the score's sections and strokes.
func Synthesize(score Score, opts Options) (*Track, Report, error) {
	if err := opts.Validate(); err != nil {
		return nil, Report{}, err
	}
	o := opts.resolved()
	if score.TotalMS <= 0 {
		return nil, Report{}, errors.New("E_SCHEMA: timeline duration must be positive")
	}
	if score.TotalMS > maxDurationMS {
		return nil, Report{}, fmt.Errorf("E_RESOURCE_LIMIT: timeline longer than %d ms is not supported", int64(maxDurationMS))
	}
	sr := o.SampleRate
	samples := int(float64(score.TotalMS)/1000.0*float64(sr)) + sr
	m := newMixer(samples, sr, o.Seed, o.BrushGain)
	keySemi, _ := keySemitone(o.Key)
	root := 48 + keySemi // octave 3
	prog := progression(o.Minor)

	paintSections := 0
	for _, s := range score.Sections {
		if s.Kind == KindPaint {
			paintSections++
		}
	}

	report := Report{Style: o.Style, Key: o.Key, Minor: o.Minor, Seed: o.Seed, SampleRate: sr}
	paintIdx := 0
	for _, s := range score.Sections {
		sec := SectionReport{ID: s.ID, Kind: s.Kind, StartMS: s.StartMS, EndMS: s.EndMS}
		if o.Style == StyleFoley {
			switch s.Kind {
			case KindPaint:
				intensity := 0.0
				if paintSections > 1 {
					intensity = float64(paintIdx) / float64(paintSections-1)
				}
				if paintIdx > 0 {
					m.stageSwish(s.StartMS, intensity)
				}
				sec.Chord = "foley"
				paintIdx++
			case KindReveal:
				m.foleyReveal(s.StartMS)
				sec.Chord = "reveal_bloom"
			case KindExplodeStart:
				m.foleyRiser(s.StartMS, s.EndMS)
				sec.Chord = "air_riser"
			case KindExplodePeak:
				m.foleyImpact(s.StartMS)
				sec.Chord = "sub_impact"
			case KindExplodeReassemble:
				m.foleyReassemble(s.StartMS, s.EndMS)
				sec.Chord = "lock_reassemble"
			case KindExplode:
				sec.Chord = "explode_bed"
			}
		} else {
			switch s.Kind {
			case KindPaint:
				c := prog[paintIdx%len(prog)]
				intensity := 0.0
				if paintSections > 1 {
					intensity = float64(paintIdx) / float64(paintSections-1)
				}
				m.pad(chordNotes(root, c), s.StartMS, s.EndMS, 0.34+0.22*intensity)
				m.bell(root+24+c.root, s.StartMS, 0.17+0.08*intensity, 0)
				m.arp(chordTones(root, c), s.StartMS, s.EndMS, o, intensity)
				sec.Chord = c.name(keySemi)
				paintIdx++
			case KindReveal:
				c := prog[0]
				m.pad(chordNotes(root, c), s.StartMS, s.EndMS, 0.42)
				m.bell(root+24, s.StartMS, 0.22, 0)
				sec.Chord = c.name(keySemi)
			case KindExplodeStart:
				m.riser(s.StartMS, s.EndMS, root)
				sec.Chord = "riser"
			case KindExplodePeak:
				m.impact(root, s.StartMS)
				m.pad(chordNotes(root, prog[0]), s.StartMS, s.EndMS, 0.44)
				sec.Chord = prog[0].name(keySemi)
			case KindExplodeReassemble:
				m.descent(root, s.StartMS, s.EndMS, o.Minor)
				sec.Chord = "descent"
			case KindExplode:
				m.pad(chordNotes(root, prog[0]), s.StartMS, s.EndMS, 0.38)
				sec.Chord = prog[0].name(keySemi)
			}
		}
		report.Sections = append(report.Sections, sec)
	}
	if o.Brush {
		for _, st := range score.Strokes {
			if o.Style == StyleFoley {
				m.brushFoley(st)
			} else {
				m.brush(st)
			}
		}
		report.Strokes = len(score.Strokes)
	}
	track := m.finish(o)
	report.DurationMS = track.DurationMS()
	report.Peak, report.RMS = track.stats()
	return track, report, nil
}