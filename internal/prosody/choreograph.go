package prosody

import (
	"errors"
	"math"
	"sort"
)

// Standard Inochi2D performance channel names emitted by the choreographer.
const (
	ChanMouthOpen       = "Mouth::Open"
	ChanMouthForm       = "Mouth::Form"
	ChanBrowYL          = "Brow::YL"
	ChanBrowYR          = "Brow::YR"
	ChanHeadPitch       = "Head::Pitch"
	ChanHeadYaw         = "Head::Yaw"
	ChanHeadRoll        = "Head::Roll"
	ChanEyeBlinkL       = "Eye::BlinkL"
	ChanEyeBlinkR       = "Eye::BlinkR"
	ChanEyeGazeX        = "Eye::GazeX"
	ChanEyeGazeY        = "Eye::GazeY"
	ChanBodyBreath      = "Body::Breath"
	ChanGestureEmphasis = "Gesture::Emphasis"
)

const (
	ModeSpeech = "speech"
	ModeMusic  = "music"
	ModeAuto   = "auto"

	defaultExpressiveness   = 1.0
	defaultBlinkIntervalSec = 3.8
	defaultFPS              = 30.0
	defaultSeed             = uint64(0x9e3779b97f4a7c15)
)

// ChoreographOptions configures prosody-to-performance synthesis.
type ChoreographOptions struct {
	Mode             string  `json:"mode"`               // "speech", "music", or "auto" (default "auto")
	Seed             uint64  `json:"seed"`               // Deterministic PRNG seed for organic micro-variations
	Expressiveness   float64 `json:"expressiveness"`     // Motion amplitude multiplier (default 1.0)
	BlinkIntervalSec float64 `json:"blink_interval_sec"` // Mean blink interval in seconds (default 3.8)
	FPS              float64 `json:"fps"`                // Output keyframe sample rate (default 30.0)
}

func (o ChoreographOptions) normalized() ChoreographOptions {
	switch o.Mode {
	case ModeSpeech, ModeMusic, ModeAuto:
	default:
		o.Mode = ModeAuto
	}
	if o.Seed == 0 {
		o.Seed = defaultSeed
	}
	if o.Expressiveness <= 0 {
		o.Expressiveness = defaultExpressiveness
	}
	if o.BlinkIntervalSec <= 0 {
		o.BlinkIntervalSec = defaultBlinkIntervalSec
	}
	if o.FPS <= 0 {
		o.FPS = defaultFPS
	}
	return o
}

// Keyframe is a single timestamped scalar parameter value.
type Keyframe struct {
	TimeSec float64 `json:"time_sec"`
	Value   float64 `json:"value"`
}

// Performance is a multi-channel Inochi2D animation generated from acoustic prosody.
type Performance struct {
	Mode            string                `json:"mode"`
	ResolvedMode    string                `json:"resolved_mode"`
	DurationSec     float64               `json:"duration_sec"`
	FPS             float64               `json:"fps"`
	EstimatedBPM    float64               `json:"estimated_bpm"`
	MusicConfidence float64               `json:"music_confidence"`
	Channels        map[string][]Keyframe `json:"channels"`
}

// AllChannels returns the canonical list of parameter channel names produced by Choreograph.
func AllChannels() []string {
	return []string{
		ChanMouthOpen,
		ChanMouthForm,
		ChanBrowYL,
		ChanBrowYR,
		ChanHeadPitch,
		ChanHeadYaw,
		ChanHeadRoll,
		ChanEyeBlinkL,
		ChanEyeBlinkR,
		ChanEyeGazeX,
		ChanEyeGazeY,
		ChanBodyBreath,
		ChanGestureEmphasis,
	}
}

// Choreograph converts an analyzed ProsodyTrack into smooth, organic multi-channel
// Inochi2D parameter timelines at opts.FPS.
func Choreograph(track *ProsodyTrack, opts ChoreographOptions) (*Performance, error) {
	if track == nil {
		return nil, errors.New("prosody: nil prosody track")
	}
	opts = opts.normalized()

	resolvedMode, musicWeight := resolveMode(opts.Mode, track.MusicConfidence)
	perf := &Performance{
		Mode:            opts.Mode,
		ResolvedMode:    resolvedMode,
		DurationSec:     track.DurationSec,
		FPS:             opts.FPS,
		EstimatedBPM:    track.EstimatedBPM,
		MusicConfidence: track.MusicConfidence,
		Channels:        make(map[string][]Keyframe, 13),
	}

	channelNames := AllChannels()
	if len(track.Frames) == 0 || track.DurationSec <= 0 {
		for _, ch := range channelNames {
			perf.Channels[ch] = nil
		}
		return perf, nil
	}

	dt := 1.0 / opts.FPS
	numOut := int(math.Floor(track.DurationSec*opts.FPS)) + 1
	if numOut < 1 {
		numOut = 1
	}
	for _, ch := range channelNames {
		perf.Channels[ch] = make([]Keyframe, numOut)
	}

	engine := newChoreoEngine(opts)
	peakRMS := math.Max(track.PeakRMS, 0.05)

	prevT := -1.0
	for k := 0; k < numOut; k++ {
		t := float64(k) * dt
		if t > track.DurationSec {
			t = track.DurationSec
		}
		f := sampleTrackFrame(track, prevT, t)
		prevT = t

		vals := engine.step(t, dt, f, peakRMS, track.EstimatedBPM, track.BeatPhaseOffset, musicWeight)
		for _, ch := range channelNames {
			perf.Channels[ch][k] = Keyframe{
				TimeSec: t,
				Value:   vals[ch],
			}
		}
	}

	return perf, nil
}

func resolveMode(mode string, musicConf float64) (resolved string, musicWeight float64) {
	switch mode {
	case ModeSpeech:
		return ModeSpeech, 0.0
	case ModeMusic:
		return ModeMusic, 1.0
	default:
		if musicConf >= 0.50 {
			w := clamp((musicConf-0.30)/0.45, 0.45, 1.0)
			return ModeMusic, w
		}
		if musicConf >= 0.35 {
			return ModeSpeech, clamp((musicConf-0.35)/0.45, 0.0, 0.35)
		}
		return ModeSpeech, 0.0
	}
}

func sampleTrackFrame(track *ProsodyTrack, prevT, t float64) ProsodyFrame {
	frames := track.Frames
	n := len(frames)
	if n == 1 || track.HopSec <= 0 {
		return frames[0]
	}

	pos := t / track.HopSec
	i0 := int(math.Floor(pos))
	if i0 < 0 {
		i0 = 0
	}
	if i0 >= n-1 {
		i0 = n - 1
	}
	i1 := i0 + 1
	if i1 >= n {
		i1 = n - 1
	}
	alpha := clamp(pos-float64(i0), 0, 1)

	a := frames[i0]
	b := frames[i1]
	out := ProsodyFrame{
		TimeSec:            t,
		RMS:                lerp(a.RMS, b.RMS, alpha),
		F0Hz:               lerp(a.F0Hz, b.F0Hz, alpha),
		VoicedConf:         lerp(a.VoicedConf, b.VoicedConf, alpha),
		PitchSemitoneRel:   lerp(a.PitchSemitoneRel, b.PitchSemitoneRel, alpha),
		SpectralCentroidHz: lerp(a.SpectralCentroidHz, b.SpectralCentroidHz, alpha),
		OnsetStrength:      lerp(a.OnsetStrength, b.OnsetStrength, alpha),
		BeatPhase:          b.BeatPhase,
	}

	// Pick nearest frame for state flags.
	nearest := i0
	if alpha >= 0.5 {
		nearest = i1
	}
	out.IsSpeaking = frames[nearest].IsSpeaking
	out.IsBreathPause = frames[nearest].IsBreathPause

	// Preserve discrete impulse events across the interval (prevT, t] so downsampling
	// from 50 Hz analysis to 30 Hz output never drops a stress peak or beat.
	startIdx := 0
	if prevT >= 0 {
		startIdx = int(math.Floor(prevT/track.HopSec)) + 1
	}
	endIdx := int(math.Floor(t / track.HopSec))
	if startIdx < 0 {
		startIdx = 0
	}
	if endIdx >= n {
		endIdx = n - 1
	}
	for i := startIdx; i <= endIdx; i++ {
		if frames[i].IsStressPeak {
			out.IsStressPeak = true
		}
		if frames[i].IsBeat {
			out.IsBeat = true
		}
	}
	return out
}

// choreoEngine encapsulates the stateful dynamical system driving all 13 channels.
type choreoEngine struct {
	opts ChoreographOptions
	rng  prng64

	mouthOpenEnv envFollower
	mouthFormEnv envFollower
	browLSpring  spring1D
	browRSpring  spring1D
	pitchSpring  spring1D
	yawSpring    spring1D
	rollSpring   spring1D
	gazeXSpring  spring1D
	gazeYSpring  spring1D
	breathSpring spring1D
	emphasisEnv  envFollower

	// Behavioral state machines.
	prevSpeaking    bool
	prevBreathPause bool
	yawTarget       float64
	gazeTargetX     float64
	gazeTargetY     float64
	gazeHoldTimer   float64
	breathInhale    float64
	breathPhase     float64
	stressSuppress  float64
	continuousBeats float64
	hasBeatInit     bool

	// Blink state.
	blinkActive      bool
	blinkElapsed     float64
	blinkCloseDur    float64
	blinkHoldDur     float64
	blinkOpenDur     float64
	blinkRightDelay  float64
	timeSinceBlink   float64
	nextBlinkDue     float64
	pendingPauseBlnk float64
}

func newChoreoEngine(opts ChoreographOptions) *choreoEngine {
	rng := prng64{state: opts.Seed}
	e := &choreoEngine{
		opts:         opts,
		rng:          rng,
		mouthOpenEnv: envFollower{attackSec: 0.025, releaseSec: 0.075},
		mouthFormEnv: envFollower{attackSec: 0.060, releaseSec: 0.140, val: 0.05},
		browLSpring:  spring1D{omega: 14.0, zeta: 0.85},
		browRSpring:  spring1D{omega: 13.5, zeta: 0.85},
		pitchSpring:  spring1D{omega: 16.0, zeta: 0.72},
		yawSpring:    spring1D{omega: 7.5, zeta: 0.90},
		rollSpring:   spring1D{omega: 9.0, zeta: 0.82},
		gazeXSpring:  spring1D{omega: 24.0, zeta: 0.92},
		gazeYSpring:  spring1D{omega: 24.0, zeta: 0.92},
		breathSpring: spring1D{omega: 6.5, zeta: 0.92, pos: 0.30},
		emphasisEnv:  envFollower{attackSec: 0.028, releaseSec: 0.220},
		// Begin mid-cycle so an early natural pause can blink organically.
		timeSinceBlink:   opts.BlinkIntervalSec * 0.55,
		nextBlinkDue:     opts.BlinkIntervalSec * (0.85 + 0.30*rng.float01()),
		gazeHoldTimer:    0.4 + 0.6*rng.float01(),
		pendingPauseBlnk: -1,
	}
	return e
}

func (e *choreoEngine) step(
	t, dt float64,
	f ProsodyFrame,
	peakRMS, bpm, beatOffset, musicWeight float64,
) map[string]float64 {
	if dt <= 0 || math.IsNaN(dt) || math.IsInf(dt, 0) {
		dt = 1.0 / e.opts.FPS
	}
	if dt > 0.1 {
		dt = 0.1
	}

	expr := e.opts.Expressiveness

	// --- 1. Mouth::Open & Mouth::Form ---
	normRMS := clamp(f.RMS/math.Max(peakRMS, 0.03), 0, 1)
	mouthTarget := 0.0
	if f.IsSpeaking || normRMS > 0.06 {
		mouthTarget = clamp(math.Pow(normRMS, 0.72)*expr, 0, 1)
	}
	mouthOpen := clamp(e.mouthOpenEnv.step(mouthTarget, dt), 0, 1)

	formTarget := 0.05 // subtle warm neutral when silent
	if f.IsSpeaking && f.SpectralCentroidHz > 0 {
		// Bright vowels (/i/, /e/) sit higher (~1800-3500Hz -> positive wide form),
		// rounded vowels (/o/, /u/) sit lower (~400-1100Hz -> negative rounded form).
		bright := clamp((f.SpectralCentroidHz-1350.0)/1400.0, -1, 1)
		formTarget = clamp(bright*0.85*expr, -1, 1)
	}
	mouthForm := clamp(e.mouthFormEnv.step(formTarget, dt), -1, 1)

	// --- 2. Brow::YL & Brow::YR (rising pitch -> expressive brow raise) ---
	browTarget := 0.0
	if f.IsSpeaking {
		if f.PitchSemitoneRel > 0 {
			// Positive pitch excursion lifts brows cleanly.
			browTarget += clamp(f.PitchSemitoneRel/6.0, 0, 0.92)
		} else if f.PitchSemitoneRel < -1.5 {
			// Deep pitch drop subtly knits/lowers brows.
			browTarget += clamp((f.PitchSemitoneRel+1.5)/10.0, -0.30, 0)
		}
		if f.IsStressPeak {
			browTarget += 0.22
		}
	}
	browTarget = clamp(browTarget*expr, -1, 1)
	// Subtle organic L/R asymmetry (~4%) so brows never look mechanically mirrored.
	asym := 0.03 * math.Sin(t*1.7+0.4)
	browL := clamp(e.browLSpring.step(browTarget+asym, dt), -1, 1)
	browR := clamp(e.browRSpring.step(browTarget-asym*0.7, dt), -1, 1)

	// --- 3. Stress suppression & Gesture::Emphasis ---
	if f.IsStressPeak {
		e.stressSuppress = 0.22
		// Downward micro-nod velocity impulse on stress peak.
		e.pitchSpring.vel -= 3.6 * expr
		// Subtle phrase turn shift on accented syllable.
		e.yawTarget = clamp((e.rng.float01()*2.0-1.0)*0.26*expr, -0.45, 0.45)
	} else {
		e.stressSuppress = math.Max(0, e.stressSuppress-dt)
	}

	emphTarget := 0.0
	if f.IsStressPeak {
		emphTarget = clamp((0.65+0.35*normRMS)*expr, 0, 1)
	} else if musicWeight > 0.3 && f.IsBeat {
		emphTarget = clamp(0.45*musicWeight*expr, 0, 1)
	}
	emphasis := clamp(e.emphasisEnv.step(emphTarget, dt), 0, 1)

	// --- 4. Continuous musical beat phase ---
	if bpm > 0 {
		if !e.hasBeatInit {
			e.continuousBeats = (t - beatOffset) * (bpm / 60.0)
			e.hasBeatInit = true
		} else {
			e.continuousBeats += dt * (bpm / 60.0)
		}
	}

	// --- 5. Head::Pitch, Head::Yaw, Head::Roll ---
	pitchTarget := 0.0
	if f.IsSpeaking && f.PitchSemitoneRel > 0 {
		// Rising pitch produces a subtle natural upward head lift.
		pitchTarget += clamp(f.PitchSemitoneRel/14.0, 0, 0.28) * expr
	}
	if musicWeight > 0 && bpm > 0 {
		// Beat-locked rhythmic head bob (down on beat, up on off-beat).
		beatAngle := 2.0 * math.Pi * e.continuousBeats
		pitchTarget += -0.34 * musicWeight * expr * math.Cos(beatAngle)
	}
	// Gentle organic drift when idle.
	pitchTarget += 0.025 * math.Sin(t*0.9+0.3)
	headPitch := clamp(e.pitchSpring.step(pitchTarget, dt), -1, 1)

	// Phrase onset refreshes gentle conversational yaw turn.
	if f.IsSpeaking && !e.prevSpeaking {
		e.yawTarget = clamp((e.rng.float01()*2.0-1.0)*0.24*expr, -0.45, 0.45)
	} else if f.IsBreathPause && !e.prevBreathPause {
		// Subtle reflective head turn during breath pause.
		dir := 1.0
		if e.rng.float01() < 0.5 {
			dir = -1.0
		}
		e.yawTarget = clamp(dir*(0.12+0.10*e.rng.float01())*expr, -0.40, 0.40)
	}
	yawTarget := e.yawTarget + 0.04*math.Sin(t*0.55)
	if musicWeight > 0 && bpm > 0 {
		yawTarget += 0.16 * musicWeight * expr * math.Sin(math.Pi*e.continuousBeats+0.5)
	}
	headYaw := clamp(e.yawSpring.step(yawTarget, dt), -1, 1)

	rollTarget := 0.0
	if f.IsSpeaking {
		// Expressive conversational head tilt gently tracks pitch contour.
		rollTarget += clamp(f.PitchSemitoneRel/18.0, -0.22, 0.22) * expr
	}
	if musicWeight > 0 && bpm > 0 {
		// Half-time musical BPM sway: alternates left on beat 1, right on beat 2.
		rollTarget += 0.46 * musicWeight * expr * math.Sin(math.Pi*e.continuousBeats)
	}
	rollTarget += 0.03 * math.Sin(t*0.75+1.1)
	headRoll := clamp(e.rollSpring.step(rollTarget, dt), -1, 1)

	// --- 6. Body::Breath (continuous tidal breath + deeper inhale on phrase pauses) ---
	e.breathPhase += dt * (2.0 * math.Pi * 0.24) // ~4.1s natural tidal cycle
	tidal := 0.30 + 0.16*math.Sin(e.breathPhase)
	if f.IsBreathPause {
		if !e.prevBreathPause {
			// Entering phrase pause: trigger a deep breath inhale.
			e.breathInhale = 0.58 * expr
		} else {
			// Hold and swell gently through the pause.
			e.breathInhale = clamp(e.breathInhale+dt*0.35, 0, 0.65*expr)
		}
	} else {
		// Exhale smoothly once speech resumes.
		e.breathInhale *= math.Exp(-dt / 0.35)
	}
	breathTarget := clamp(tidal+e.breathInhale, 0, 1)
	bodyBreath := clamp(e.breathSpring.step(breathTarget, dt), 0, 1)

	// --- 7. Eye::BlinkL & Eye::BlinkR (asymmetric duration, pause-biased, stress-suppressed) ---
	blinkL, blinkR := e.stepBlink(dt, f.IsBreathPause, f.IsStressPeak)

	// --- 8. Eye::GazeX & Eye::GazeY (organic micro-saccades during thinking pauses) ---
	if f.IsBreathPause && !e.prevBreathPause {
		// Thinking-pause glance slightly aside and up.
		dir := 1.0
		if e.rng.float01() < 0.5 {
			dir = -1.0
		}
		e.gazeTargetX = clamp(dir*(0.24+0.20*e.rng.float01())*expr, -0.75, 0.75)
		e.gazeTargetY = clamp((0.12+0.16*e.rng.float01())*expr, -0.50, 0.50)
		e.gazeHoldTimer = 0.35 + 0.35*e.rng.float01()
	} else if f.IsSpeaking && !e.prevSpeaking {
		// Return eye contact toward camera when resuming speech.
		e.gazeTargetX = (e.rng.float01()*2.0 - 1.0) * 0.06
		e.gazeTargetY = (e.rng.float01()*2.0 - 1.0) * 0.05
		e.gazeHoldTimer = 0.50 + 0.70*e.rng.float01()
	} else {
		e.gazeHoldTimer -= dt
		if e.gazeHoldTimer <= 0 {
			if f.IsBreathPause {
				e.gazeTargetX = clamp((e.rng.float01()*2.0-1.0)*0.36*expr, -0.75, 0.75)
				e.gazeTargetY = clamp((0.05+0.22*e.rng.float01())*expr, -0.50, 0.50)
				e.gazeHoldTimer = 0.30 + 0.45*e.rng.float01()
			} else {
				// Tiny natural fixation micro-saccades (prevents dead stare).
				e.gazeTargetX = (e.rng.float01()*2.0 - 1.0) * 0.08 * expr
				e.gazeTargetY = (e.rng.float01()*2.0 - 1.0) * 0.06 * expr
				e.gazeHoldTimer = 0.45 + 0.95*e.rng.float01()
			}
		}
	}
	gazeX := clamp(e.gazeXSpring.step(e.gazeTargetX, dt), -1, 1)
	gazeY := clamp(e.gazeYSpring.step(e.gazeTargetY, dt), -1, 1)

	e.prevSpeaking = f.IsSpeaking
	e.prevBreathPause = f.IsBreathPause

	return map[string]float64{
		ChanMouthOpen:       sanitize(mouthOpen, 0, 1),
		ChanMouthForm:       sanitize(mouthForm, -1, 1),
		ChanBrowYL:          sanitize(browL, -1, 1),
		ChanBrowYR:          sanitize(browR, -1, 1),
		ChanHeadPitch:       sanitize(headPitch, -1, 1),
		ChanHeadYaw:         sanitize(headYaw, -1, 1),
		ChanHeadRoll:        sanitize(headRoll, -1, 1),
		ChanEyeBlinkL:       sanitize(blinkL, 0, 1),
		ChanEyeBlinkR:       sanitize(blinkR, 0, 1),
		ChanEyeGazeX:        sanitize(gazeX, -1, 1),
		ChanEyeGazeY:        sanitize(gazeY, -1, 1),
		ChanBodyBreath:      sanitize(bodyBreath, 0, 1),
		ChanGestureEmphasis: sanitize(emphasis, 0, 1),
	}
}

func (e *choreoEngine) stepBlink(dt float64, isBreathPause, isStressPeak bool) (blinkL, blinkR float64) {
	e.timeSinceBlink += dt

	// Schedule a phrase-boundary blink shortly after entering a breath pause.
	if isBreathPause && !e.prevBreathPause && !e.blinkActive && e.timeSinceBlink >= 0.40 {
		e.pendingPauseBlnk = 0.04 + 0.04*e.rng.float01()
	}

	if e.pendingPauseBlnk >= 0 {
		e.pendingPauseBlnk -= dt
		if e.pendingPauseBlnk <= 0 {
			e.pendingPauseBlnk = -1
			if !e.blinkActive && !isStressPeak && e.stressSuppress <= 0 {
				e.startBlink()
			}
		}
	}

	// Regular periodic blink, strictly suppressed during stress peaks.
	if !e.blinkActive && !isStressPeak && e.stressSuppress <= 0 {
		due := e.nextBlinkDue
		if isBreathPause {
			// Bias blinks earlier during pauses.
			due *= 0.45
		}
		if e.timeSinceBlink >= due {
			e.startBlink()
		}
	}

	if !e.blinkActive {
		return 0, 0
	}

	e.blinkElapsed += dt
	totalDur := e.blinkCloseDur + e.blinkHoldDur + e.blinkOpenDur
	blinkL = evalAsymmetricBlink(e.blinkElapsed, e.blinkCloseDur, e.blinkHoldDur, e.blinkOpenDur)
	blinkR = evalAsymmetricBlink(e.blinkElapsed-e.blinkRightDelay, e.blinkCloseDur, e.blinkHoldDur, e.blinkOpenDur)

	if e.blinkElapsed >= totalDur+math.Abs(e.blinkRightDelay) {
		e.blinkActive = false
		e.timeSinceBlink = 0
		e.nextBlinkDue = e.opts.BlinkIntervalSec * (0.75 + 0.50*e.rng.float01())
	}
	return blinkL, blinkR
}

func (e *choreoEngine) startBlink() {
	e.blinkActive = true
	e.blinkElapsed = 0
	// Natural asymmetric blink: fast closure (~55-68ms), brief hold (~20-32ms), slower opening (~115-145ms).
	e.blinkCloseDur = 0.055 + 0.013*e.rng.float01()
	e.blinkHoldDur = 0.020 + 0.012*e.rng.float01()
	e.blinkOpenDur = 0.115 + 0.030*e.rng.float01()
	e.blinkRightDelay = (e.rng.float01()*2.0 - 1.0) * 0.006
}

func evalAsymmetricBlink(elapsed, closeDur, holdDur, openDur float64) float64 {
	if elapsed <= 0 {
		return 0
	}
	if elapsed < closeDur {
		u := elapsed / closeDur
		// Fast ease-in-out closure.
		return 0.5 * (1.0 - math.Cos(math.Pi*u))
	}
	elapsed -= closeDur
	if elapsed < holdDur {
		return 1.0
	}
	elapsed -= holdDur
	if elapsed < openDur {
		u := elapsed / openDur
		// Slower smooth opening curve.
		c := 0.5 * (1.0 + math.Cos(math.Pi*u))
		return c * c
	}
	return 0
}

// StreamChoreographer performs real-time prosody analysis and choreography on
// live streaming audio chunks for interactive `.dzpet` playback.
type StreamChoreographer struct {
	opts       ChoreographOptions
	analyzeOpt AnalyzeOptions
	engine     *choreoEngine

	sampleRate int
	timeSec    float64
	pcmBuf     []float32
	hann       []float64
	fftBuf     []complex128
	prevMag    []float64
	winSamples int

	peakRMS        float64
	noiseFloor     float64
	prevRMS        float64
	onsetMean      float64
	onsetVar       float64
	onsetPeak      float64
	silenceTime    float64
	seenSpeech     bool
	lastStressTime float64

	voicedF0Ring []float64
	voicedF0Idx  int
	voicedF0Full bool

	onsetRing    []float64
	onsetRingIdx int
	onsetRingLen int
	estBPM       float64
	musicConf    float64
	bpmCounter   int

	lastOut map[string]float64
}

// NewStreamChoreographer creates a real-time streaming prosody choreographer.
func NewStreamChoreographer(opts ChoreographOptions) *StreamChoreographer {
	opts = opts.normalized()
	aOpts := (AnalyzeOptions{}).normalized()
	sc := &StreamChoreographer{
		opts:           opts,
		analyzeOpt:     aOpts,
		engine:         newChoreoEngine(opts),
		peakRMS:        0.08,
		noiseFloor:     0.003,
		onsetPeak:      0.1,
		lastStressTime: -1.0,
		voicedF0Ring:   make([]float64, 64),
		onsetRing:      make([]float64, 150), // ~3s window at 50 Hz
		lastOut:        neutralOutput(),
	}
	return sc
}

// Step ingests the next mono float32 audio chunk at sampleRate and returns the
// instantaneous bounded Inochi2D parameter map.
func (s *StreamChoreographer) Step(samples []float32, sampleRate int) map[string]float64 {
	if sampleRate <= 0 || len(samples) == 0 {
		out := make(map[string]float64, len(s.lastOut))
		for k, v := range s.lastOut {
			out[k] = v
		}
		return out
	}

	if s.sampleRate != sampleRate {
		s.resetBuffersForRate(sampleRate)
	}

	// Sanitize and clamp incoming chunk to [-1, 1] before DSP so clipping/NaN/Inf
	// spikes can never corrupt running adaptive RMS envelopes.
	sanitized := make([]float32, len(samples))
	for i, v := range samples {
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			f = 0
		}
		sanitized[i] = float32(clamp(f, -1.0, 1.0))
	}
	s.pcmBuf = append(s.pcmBuf, sanitized...)
	if len(s.pcmBuf) > s.winSamples {
		s.pcmBuf = s.pcmBuf[len(s.pcmBuf)-s.winSamples:]
	}

	dt := float64(len(samples)) / float64(sampleRate)
	s.timeSec += dt

	// Build full analysis window (zero-padded on the left during initial warmup).
	win := make([]float32, s.winSamples)
	copy(win[s.winSamples-len(s.pcmBuf):], s.pcmBuf)

	rms := computeRMS(sanitized)
	if rms > s.peakRMS {
		s.peakRMS = math.Min(rms, 1.0)
	} else {
		// Slow peak decay (~6s time constant) adapts to volume shifts.
		s.peakRMS = math.Max(0.04, s.peakRMS*math.Exp(-dt/6.0))
	}
	if rms < s.noiseFloor {
		s.noiseFloor = lerp(s.noiseFloor, rms, 0.25)
	} else {
		s.noiseFloor = lerp(s.noiseFloor, rms, clamp(dt*0.05, 0, 0.05))
	}

	speechThresh := math.Max(math.Max(s.noiseFloor*2.5, s.peakRMS*0.08), 0.004)
	isSpeaking := rms >= speechThresh
	if isSpeaking {
		s.seenSpeech = true
		s.silenceTime = 0
	} else {
		s.silenceTime += dt
	}
	isBreathPause := s.seenSpeech && !isSpeaking && s.silenceTime >= 0.18

	f0, conf := EstimatePitchYIN(win, sampleRate, s.analyzeOpt.MinF0Hz, s.analyzeOpt.MaxF0Hz)
	centroid, flux := computeSpectralFeatures(win, sampleRate, s.hann, s.fftBuf, s.prevMag)

	rmsAttack := math.Max(0, rms-s.prevRMS)
	onset := flux + rmsAttack*18.0
	s.prevRMS = rms

	if onset > s.onsetPeak {
		s.onsetPeak = onset
	} else {
		s.onsetPeak = math.Max(0.05, s.onsetPeak*math.Exp(-dt/4.0))
	}

	// Update running speaker median F0.
	pitchSemi := 0.0
	if isSpeaking && f0 > 0 && conf >= 0.65 {
		s.voicedF0Ring[s.voicedF0Idx] = f0
		s.voicedF0Idx++
		if s.voicedF0Idx >= len(s.voicedF0Ring) {
			s.voicedF0Idx = 0
			s.voicedF0Full = true
		}
		med := s.medianVoicedF0()
		if med > 0 {
			pitchSemi = 12.0 * math.Log2(f0/med)
		}
	} else if !isSpeaking {
		f0 = 0
		conf = 0
	}

	// Online stress peak detection with adaptive threshold and 180ms refractory window.
	alphaStat := clamp(dt*1.5, 0.01, 0.25)
	diff := onset - s.onsetMean
	s.onsetMean += alphaStat * diff
	s.onsetVar = (1-alphaStat)*s.onsetVar + alphaStat*diff*diff
	onsetStd := math.Sqrt(math.Max(0, s.onsetVar))
	isStressPeak := false
	if isSpeaking && (s.timeSec-s.lastStressTime) >= 0.18 {
		if onset > s.onsetMean+1.2*onsetStd && onset > s.onsetPeak*0.42 {
			isStressPeak = true
			s.lastStressTime = s.timeSec
		}
	}

	// Track onset history for live tempo estimation.
	s.onsetRing[s.onsetRingIdx] = onset
	s.onsetRingIdx = (s.onsetRingIdx + 1) % len(s.onsetRing)
	if s.onsetRingLen < len(s.onsetRing) {
		s.onsetRingLen++
	}
	s.bpmCounter++
	if s.bpmCounter >= 10 && s.onsetRingLen >= 40 && dt > 0 {
		s.bpmCounter = 0
		s.updateLiveBPM(dt)
	}

	_, musicWeight := resolveMode(s.opts.Mode, s.musicConf)
	beatPhase := 0.0
	isBeat := false
	if s.estBPM > 0 {
		period := 60.0 / s.estBPM
		prevP := math.Mod((s.timeSec-dt)/period, 1.0)
		beatPhase = math.Mod(s.timeSec/period, 1.0)
		if beatPhase < 0 {
			beatPhase += 1.0
		}
		if s.musicConf >= 0.35 && beatPhase < prevP {
			isBeat = true
		}
	}

	frame := ProsodyFrame{
		TimeSec:            s.timeSec,
		RMS:                rms,
		F0Hz:               f0,
		VoicedConf:         conf,
		PitchSemitoneRel:   pitchSemi,
		SpectralCentroidHz: centroid,
		OnsetStrength:      onset,
		IsStressPeak:       isStressPeak,
		IsSpeaking:         isSpeaking,
		IsBreathPause:      isBreathPause,
		BeatPhase:          beatPhase,
		IsBeat:             isBeat,
	}

	out := s.engine.step(s.timeSec, dt, frame, s.peakRMS, s.estBPM, 0, musicWeight)
	s.lastOut = out
	return out
}

func (s *StreamChoreographer) resetBuffersForRate(sampleRate int) {
	s.sampleRate = sampleRate
	win := int(math.Round(float64(sampleRate) * (s.analyzeOpt.WindowMS / 1000.0)))
	minYin := int(math.Ceil(2.2 * float64(sampleRate) / s.analyzeOpt.MinF0Hz))
	if win < minYin {
		win = minYin
	}
	if win < 16 {
		win = 16
	}
	s.winSamples = win
	s.pcmBuf = make([]float32, 0, win)
	fftSize := nextPow2(win)
	s.hann = makeHannWindow(win)
	s.fftBuf = make([]complex128, fftSize)
	s.prevMag = make([]float64, fftSize/2+1)
}

func (s *StreamChoreographer) medianVoicedF0() float64 {
	count := s.voicedF0Idx
	if s.voicedF0Full {
		count = len(s.voicedF0Ring)
	}
	if count == 0 {
		return 0
	}
	tmp := make([]float64, count)
	copy(tmp, s.voicedF0Ring[:count])
	sort.Float64s(tmp)
	mid := count / 2
	if count%2 == 0 {
		return 0.5 * (tmp[mid-1] + tmp[mid])
	}
	return tmp[mid]
}

func (s *StreamChoreographer) updateLiveBPM(hopSec float64) {
	n := s.onsetRingLen
	ordered := make([]ProsodyFrame, n)
	start := 0
	if n == len(s.onsetRing) {
		start = s.onsetRingIdx
	}
	for i := 0; i < n; i++ {
		idx := (start + i) % len(s.onsetRing)
		ordered[i] = ProsodyFrame{
			TimeSec:       float64(i) * hopSec,
			OnsetStrength: s.onsetRing[idx],
		}
	}
	bpm, conf, _ := estimateBPMAndBeats(ordered, hopSec, s.analyzeOpt.MinBPM, s.analyzeOpt.MaxBPM)
	if bpm > 0 {
		if s.estBPM <= 0 {
			s.estBPM = bpm
		} else {
			s.estBPM = lerp(s.estBPM, bpm, 0.25)
		}
	}
	s.musicConf = lerp(s.musicConf, conf, 0.30)
}

func neutralOutput() map[string]float64 {
	out := make(map[string]float64, 13)
	for _, ch := range AllChannels() {
		out[ch] = 0
	}
	out[ChanBodyBreath] = 0.30
	out[ChanMouthForm] = 0.05
	return out
}

// --- Lightweight DSP & physics primitives ---

type envFollower struct {
	attackSec  float64
	releaseSec float64
	val        float64
}

func (f *envFollower) step(target, dt float64) float64 {
	tau := f.releaseSec
	if target > f.val {
		tau = f.attackSec
	}
	if tau <= 1e-6 {
		f.val = target
		return f.val
	}
	alpha := 1.0 - math.Exp(-dt/tau)
	f.val += alpha * (target - f.val)
	return f.val
}

type spring1D struct {
	omega float64 // natural angular frequency (rad/s)
	zeta  float64 // damping ratio
	pos   float64
	vel   float64
}

func (s *spring1D) step(target, dt float64) float64 {
	// Substep semi-implicit Euler for unconditional stability even at lower FPS.
	steps := 1
	if dt > 0.02 {
		steps = int(math.Ceil(dt / 0.015))
	}
	h := dt / float64(steps)
	w2 := s.omega * s.omega
	c := 2.0 * s.zeta * s.omega
	for i := 0; i < steps; i++ {
		acc := w2*(target-s.pos) - c*s.vel
		s.vel += acc * h
		s.pos += s.vel * h
	}
	return s.pos
}

type prng64 struct {
	state uint64
}

func (r *prng64) next() uint64 {
	if r.state == 0 {
		r.state = defaultSeed
	}
	x := r.state
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	r.state = x
	return x * 2685821657736338717
}

func (r *prng64) float01() float64 {
	return float64(r.next()>>11) * (1.0 / (1 << 53))
}

func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

func sanitize(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
