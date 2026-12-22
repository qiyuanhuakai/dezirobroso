package windtunnel

import (
	"fmt"
	"math"
	"slices"

	"dezirobroso/internal/collision2d"
)

// Diagnostic finding codes emitted by Simulate.
const (
	FindingExcessiveOscillation = "EXCESSIVE_OSCILLATION"
	FindingSlowSettling         = "SLOW_SETTLING"
	FindingRootDetach           = "ROOT_DETACH"
	FindingShoulderClipping     = "SHOULDER_CLIPPING"
	FindingStiffBoard           = "STIFF_BOARD"
	FindingUnstableDivergence   = "UNSTABLE_DIVERGENCE"
)

// Quantitative diagnostic thresholds.
const (
	maxReboundWarnThreshold        = 4
	maxSettlingWarnSec             = 1.2
	maxRootDriftErrorPx            = 2.0
	maxShoulderClipErrorPx         = 1.0
	stiffBoardMaxTipDispPx         = 2.0
	stiffBoardMaxTipBendDeg        = 1.5
	settlingAmplitudeRatio         = 0.05
	reboundDeadzoneAmplitudeRatio  = 0.03
	pendulumSubstepsPerFrame       = 8
	pendulumMaxAngularVelocityRadS = 1e4
	pendulumWindCoupling           = 3.0
)

// PendulumInput describes a single Inochi2D-style pendulum/spring-pendulum chain element.
type PendulumInput struct {
	ID            string     `json:"id"`
	PartID        string     `json:"part_id"`
	Anchor        [2]float64 `json:"anchor"`
	LengthPx      float64    `json:"length_px"`
	Frequency     float64    `json:"frequency"`
	AngleDamping  float64    `json:"angle_damping"`
	LengthDamping float64    `json:"length_damping"`
	Gravity       float64    `json:"gravity"`
	Gain          float64    `json:"gain"`
	ModelType     string     `json:"model_type"`
	StageIndex    int        `json:"stage_index"`
}

// ChainInput describes a 2D XPBD hair/ribbon chain simulated via collision2d.ChainSolver.
type ChainInput struct {
	PartID string                  `json:"part_id"`
	Config collision2d.ChainConfig `json:"config"`
}

// SimulationRequest configures a virtual wind-tunnel run.
type SimulationRequest struct {
	Impulse      ImpulseKind         `json:"impulse"`
	DurationSec  float64             `json:"duration_sec"`
	FPS          float64             `json:"fps"`
	Amplitude    float64             `json:"amplitude"`
	Pendulums    []PendulumInput     `json:"pendulums"`
	Chains       []ChainInput        `json:"chains"`
	Colliders    *collision2d.Field  `json:"colliders,omitempty"`
	CanvasWidth  int                 `json:"canvas_width"`
	CanvasHeight int                 `json:"canvas_height"`
}

// FrameSnapshot captures the kinematic and collision state at a single simulation frame.
type FrameSnapshot struct {
	TimeSec          float64                   `json:"time_sec"`
	Impulse          ImpulseSample             `json:"impulse"`
	ChainPoints      map[string][][2]float64   `json:"chain_points,omitempty"`
	PendulumTips     map[string][2]float64     `json:"pendulum_tips,omitempty"`
	MaxPenetrationPx float64                   `json:"max_penetration_px"`
	RootDriftPx      float64                   `json:"root_drift_px"`
}

// Finding represents a single diagnostic warning or error for a simulated part.
type Finding struct {
	Code      string  `json:"code"`
	Severity  string  `json:"severity"` // "warn" or "error"
	PartID    string  `json:"part_id"`
	Message   string  `json:"message"`
	Value     float64 `json:"value"`
	Threshold float64 `json:"threshold"`
}

// PartMetrics summarizes quantitative response metrics for a single part.
type PartMetrics struct {
	PartID                   string    `json:"part_id"`
	SettlingTimeSec          float64   `json:"settling_time_sec"`
	ReboundCount             int       `json:"rebound_count"`
	MaxRootDriftPx           float64   `json:"max_root_drift_px"`
	MaxTipBendDeg            float64   `json:"max_tip_bend_deg"`
	PeakTipDispPx            float64   `json:"peak_tip_disp_px"`
	MaxShoulderPenetrationPx float64   `json:"max_shoulder_penetration_px"`
	Unstable                 bool      `json:"unstable"`
	Findings                 []Finding `json:"findings,omitempty"`
}

// Report is the complete quantitative output of a wind-tunnel simulation.
type Report struct {
	Impulse                  ImpulseKind     `json:"impulse"`
	DurationSec              float64         `json:"duration_sec"`
	FPS                      float64         `json:"fps"`
	FrameCount               int             `json:"frame_count"`
	Passed                   bool            `json:"passed"`
	MaxSettlingTimeSec       float64         `json:"max_settling_time_sec"`
	MaxReboundCount          int             `json:"max_rebound_count"`
	MaxRootDriftPx           float64         `json:"max_root_drift_px"`
	MaxTipBendDeg            float64         `json:"max_tip_bend_deg"`
	MaxShoulderPenetrationPx float64         `json:"max_shoulder_penetration_px"`
	Parts                    []PartMetrics   `json:"parts"`
	Findings                 []Finding       `json:"findings,omitempty"`
	Frames                   []FrameSnapshot `json:"frames,omitempty"`
	Waveform                 []float64       `json:"waveform"`
}

type pendulumState struct {
	input    PendulumInput
	key      string
	partID   string
	length   float64
	freq     float64
	angDamp  float64
	lenDamp  float64
	gravity  float64
	gain     float64
	theta    float64
	thetaDot float64
	rOff     float64
	rDot     float64
	unstable bool
	restRel  [2]float64
	relHist  [][2]float64
	bendMax  float64
	penMax   float64
	driftMax float64
}

type chainState struct {
	input     ChainInput
	partID    string
	solver    *collision2d.ChainSolver
	shadow    *collision2d.ChainSolver
	damping   float64
	windVel   [2]float64
	windDisp  [2]float64
	shadowVel [2]float64
	shadowPos [2]float64
	restRel   [2]float64
	restDir   [2]float64
	relHist   [][2]float64
	bendMax   float64
	penMax    float64
	driftMax  float64
	unstable  bool
}

// Simulate runs the virtual wind-tunnel simulation for req and returns quantitative diagnostics.
func Simulate(req SimulationRequest) (*Report, error) {
	if !isValidImpulse(req.Impulse) {
		return nil, fmt.Errorf("windtunnel: unknown impulse kind %q", req.Impulse)
	}

	duration := req.DurationSec
	if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
		duration = 2.0
	}
	fps := req.FPS
	if fps <= 0 || math.IsNaN(fps) || math.IsInf(fps, 0) {
		fps = 30.0
	}
	amplitude := req.Amplitude
	if amplitude == 0 || math.IsNaN(amplitude) || math.IsInf(amplitude, 0) {
		amplitude = 1.0
	}

	dt := 1.0 / fps
	frameCount := int(math.Round(duration * fps))
	if frameCount < 2 {
		frameCount = 2
	}
	hasColliders := req.Colliders != nil && len(req.Colliders.Colliders) > 0

	// Initialize pendulum states.
	pendulums := make([]*pendulumState, 0, len(req.Pendulums))
	for i, p := range req.Pendulums {
		key := p.ID
		if key == "" {
			if p.PartID != "" {
				key = p.PartID
			} else {
				key = fmt.Sprintf("pendulum_%d", i)
			}
		}
		partID := p.PartID
		if partID == "" {
			partID = key
		}
		length := p.LengthPx
		if length <= 0 || math.IsNaN(length) || math.IsInf(length, 0) {
			length = 80.0
		}
		freq := p.Frequency
		if freq == 0 || math.IsNaN(freq) || math.IsInf(freq, 0) {
			freq = 1.5
		}
		grav := p.Gravity
		if grav == 0 || math.IsNaN(grav) || math.IsInf(grav, 0) {
			grav = 1.0
		}
		gain := p.Gain
		if gain == 0 || math.IsNaN(gain) || math.IsInf(gain, 0) {
			gain = 1.0
		}
		ps := &pendulumState{
			input:   p,
			key:     key,
			partID:  partID,
			length:  length,
			freq:    freq,
			angDamp: p.AngleDamping,
			lenDamp: p.LengthDamping,
			gravity: grav,
			gain:    gain,
			restRel: [2]float64{0, length},
			relHist: make([][2]float64, 0, frameCount),
		}
		if !isFinite2(p.Anchor) || math.IsInf(p.AngleDamping, 0) || math.IsNaN(p.AngleDamping) ||
			math.IsNaN(p.LengthDamping) || math.IsInf(p.LengthDamping, 0) ||
			math.IsNaN(p.Frequency) || math.IsInf(p.Frequency, 0) ||
			p.Frequency < 0 || p.LengthPx < 0 {
			ps.unstable = true
		}
		pendulums = append(pendulums, ps)
	}

	// Initialize chain states.
	chains := make([]*chainState, 0, len(req.Chains))
	for i, c := range req.Chains {
		partID := c.PartID
		if partID == "" {
			partID = fmt.Sprintf("chain_%d", i)
		}
		solver, err := collision2d.NewChainSolver(c.Config)
		if err != nil {
			return nil, fmt.Errorf("windtunnel: chain %q: %w", partID, err)
		}
		var shadow *collision2d.ChainSolver
		if hasColliders {
			shadow, err = collision2d.NewChainSolver(c.Config)
			if err != nil {
				return nil, fmt.Errorf("windtunnel: shadow chain %q: %w", partID, err)
			}
		}
		rest := c.Config.RestPoints
		last := rest[len(rest)-1]
		restRel := [2]float64{last[0] - rest[0][0], last[1] - rest[0][1]}
		restLen := math.Hypot(restRel[0], restRel[1])
		restDir := [2]float64{0, 1}
		if restLen > 1e-9 {
			restDir = [2]float64{restRel[0] / restLen, restRel[1] / restLen}
		}
		chains = append(chains, &chainState{
			input:   c,
			partID:  partID,
			solver:  solver,
			shadow:  shadow,
			damping: c.Config.Damping,
			restRel: restRel,
			restDir: restDir,
			relHist: make([][2]float64, 0, frameCount),
		})
	}

	frames := make([]FrameSnapshot, 0, frameCount)
	waveform := make([]float64, 0, frameCount)
	exEndSec := 0.0
	hasExcitation := false

	for fi := 0; fi < frameCount; fi++ {
		t := float64(fi) * dt
		if t > duration {
			t = duration
		}
		sample := SampleImpulse(req.Impulse, t, amplitude)
		if sample.ExcitationActive {
			exEndSec = t
			hasExcitation = true
		}

		snap := FrameSnapshot{
			TimeSec:      t,
			Impulse:      sample,
			ChainPoints:  make(map[string][][2]float64, len(chains)),
			PendulumTips: make(map[string][2]float64, len(pendulums)),
		}

		// Step pendulums using sub-stepped semi-implicit Euler.
		if fi > 0 {
			h := dt / float64(pendulumSubstepsPerFrame)
			for sub := 0; sub < pendulumSubstepsPerFrame; sub++ {
				tSub := t - dt + float64(sub+1)*h
				sSub := SampleImpulse(req.Impulse, tSub, amplitude)
				rootAccel := sampleRootAccel(req.Impulse, tSub, amplitude)
				for _, ps := range pendulums {
					stepPendulum(ps, h, rootAccel, sSub.Wind)
				}
			}
		}

		// Record pendulum snapshots & penetration checks.
		maxFrameDisp := 0.0
		for _, ps := range pendulums {
			pivot := [2]float64{
				ps.input.Anchor[0] + sample.RootOffset[0],
				ps.input.Anchor[1] + sample.RootOffset[1],
			}
			curLen := ps.length + ps.rOff
			if !isFinite(curLen) || curLen < 1.0 {
				curLen = math.Max(1.0, ps.length)
			}
			rel := [2]float64{
				curLen * math.Sin(ps.theta),
				curLen * math.Cos(ps.theta),
			}
			if !isFinite2(rel) {
				ps.unstable = true
				rel = ps.restRel
			}
			tip := [2]float64{pivot[0] + rel[0], pivot[1] + rel[1]}
			snap.PendulumTips[ps.key] = tip
			ps.relHist = append(ps.relHist, rel)

			bendDeg := math.Abs(ps.theta) * 180.0 / math.Pi
			if isFinite(bendDeg) && bendDeg > ps.bendMax {
				ps.bendMax = bendDeg
			}

			disp := math.Hypot(rel[0]-ps.restRel[0], rel[1]-ps.restRel[1])
			if isFinite(disp) && disp > maxFrameDisp {
				maxFrameDisp = disp
			}

			if hasColliders {
				// Sample mid and tip points along the pendulum rod for shoulder clipping checks.
				for _, frac := range []float64{0.5, 0.75, 1.0} {
					pt := [2]float64{pivot[0] + rel[0]*frac, pivot[1] + rel[1]*frac}
					_, _, pen := req.Colliders.ResolvePoint(pt, 0)
					if pen > ps.penMax {
						ps.penMax = pen
					}
					if pen > snap.MaxPenetrationPx {
						snap.MaxPenetrationPx = pen
					}
				}
			}
		}

		// Step XPBD chains & shadow unprojected chains (for true pre-resolution penetration).
		for _, cs := range chains {
			rest0 := cs.input.Config.RestPoints[0]
			expectedRoot := [2]float64{
				rest0[0] + sample.RootOffset[0],
				rest0[1] + sample.RootOffset[1],
			}

			var pts [][2]float64
			if fi == 0 {
				pts = cs.solver.Points()
				if cs.shadow != nil {
					_ = cs.shadow.Points()
				}
			} else {
				// Apply dynamic sample.Wind via the exact shifted-frame ODE substitution:
				// dv_r/dt = -damping*v_r - wind, dp_r/dt = v_r.
				// In the shifted frame, relative velocity obeys du/dt = g - damping*u + wind.
				updateWindShift(&cs.windVel, &cs.windDisp, cs.damping, sample.Wind, dt)
				virtualRoot := [2]float64{
					expectedRoot[0] + cs.windDisp[0],
					expectedRoot[1] + cs.windDisp[1],
				}
				fieldForStep := req.Colliders
				if hasColliders && (cs.windDisp[0] != 0 || cs.windDisp[1] != 0) {
					fieldForStep = translateField(req.Colliders, cs.windDisp)
				}
				rawPts := cs.solver.Step(dt, virtualRoot, sample.RootAngleRad, fieldForStep)
				pts = translatePoints(rawPts, [2]float64{-cs.windDisp[0], -cs.windDisp[1]})

				if cs.shadow != nil {
					updateWindShift(&cs.shadowVel, &cs.shadowPos, cs.damping, sample.Wind, dt)
					shadowRoot := [2]float64{
						expectedRoot[0] + cs.shadowPos[0],
						expectedRoot[1] + cs.shadowPos[1],
					}
					rawShadow := cs.shadow.Step(dt, shadowRoot, sample.RootAngleRad, nil)
					shadowPts := translatePoints(rawShadow, [2]float64{-cs.shadowPos[0], -cs.shadowPos[1]})
					pr := cs.input.Config.ParticleRadius
					for pi := 1; pi < len(shadowPts); pi++ {
						if !isFinite2(shadowPts[pi]) {
							cs.unstable = true
							continue
						}
						_, _, pen := req.Colliders.ResolvePoint(shadowPts[pi], pr)
						if pen > cs.penMax {
							cs.penMax = pen
						}
						if pen > snap.MaxPenetrationPx {
							snap.MaxPenetrationPx = pen
						}
					}
				}
			}

			// Guard against NaN/Inf and check residual penetration on projected points too.
			for pi, pt := range pts {
				if !isFinite2(pt) {
					cs.unstable = true
					pts[pi] = cs.input.Config.RestPoints[pi]
				}
			}
			if hasColliders {
				pr := cs.input.Config.ParticleRadius
				for pi := 1; pi < len(pts); pi++ {
					pen, _ := req.Colliders.MaxPenetration(pts[pi], pr)
					if pen > cs.penMax {
						cs.penMax = pen
					}
					if pen > snap.MaxPenetrationPx {
						snap.MaxPenetrationPx = pen
					}
				}
			}

			drift := math.Hypot(pts[0][0]-expectedRoot[0], pts[0][1]-expectedRoot[1])
			if drift > cs.driftMax {
				cs.driftMax = drift
			}
			if drift > snap.RootDriftPx {
				snap.RootDriftPx = drift
			}

			tip := pts[len(pts)-1]
			rel := [2]float64{tip[0] - pts[0][0], tip[1] - pts[0][1]}
			cs.relHist = append(cs.relHist, rel)

			bendDeg := angleBetweenDeg(cs.restDir, rel)
			if isFinite(bendDeg) && bendDeg > cs.bendMax {
				cs.bendMax = bendDeg
			}

			disp := math.Hypot(rel[0]-cs.restRel[0], rel[1]-cs.restRel[1])
			if isFinite(disp) && disp > maxFrameDisp {
				maxFrameDisp = disp
			}

			snap.ChainPoints[cs.partID] = pts
		}

		frames = append(frames, snap)
		waveform = append(waveform, maxFrameDisp)
	}

	if !hasExcitation {
		exEndSec = 0
	}

	report := &Report{
		Impulse:     req.Impulse,
		DurationSec: duration,
		FPS:         fps,
		FrameCount:  len(frames),
		Passed:      true,
		Frames:      frames,
		Waveform:    waveform,
	}

	isSteady := req.Impulse == ImpulseSteadyBreeze
	exActive := hasExcitation && math.Abs(amplitude) >= 0.25

	// Aggregate metrics for pendulums.
	for _, ps := range pendulums {
		pm := computePartMetrics(ps.partID, ps.restRel, ps.relHist, frames, exEndSec, duration, isSteady, exActive)
		pm.MaxRootDriftPx = ps.driftMax
		pm.MaxTipBendDeg = math.Max(pm.MaxTipBendDeg, ps.bendMax)
		pm.MaxShoulderPenetrationPx = ps.penMax
		pm.Unstable = ps.unstable
		pm.Findings = evaluateFindings(pm, duration-exEndSec, exActive)
		appendPartMetrics(report, pm)
	}

	// Aggregate metrics for chains.
	for _, cs := range chains {
		pm := computePartMetrics(cs.partID, cs.restRel, cs.relHist, frames, exEndSec, duration, isSteady, exActive)
		pm.MaxRootDriftPx = cs.driftMax
		pm.MaxTipBendDeg = math.Max(pm.MaxTipBendDeg, cs.bendMax)
		pm.MaxShoulderPenetrationPx = cs.penMax
		pm.Unstable = cs.unstable
		pm.Findings = evaluateFindings(pm, duration-exEndSec, exActive)
		appendPartMetrics(report, pm)
	}

	slices.SortFunc(report.Parts, func(a, b PartMetrics) int {
		if a.PartID < b.PartID {
			return -1
		}
		if a.PartID > b.PartID {
			return 1
		}
		return 0
	})

	report.Passed = len(report.Findings) == 0
	return report, nil
}

func appendPartMetrics(report *Report, pm PartMetrics) {
	report.Parts = append(report.Parts, pm)
	if pm.SettlingTimeSec > report.MaxSettlingTimeSec {
		report.MaxSettlingTimeSec = pm.SettlingTimeSec
	}
	if pm.ReboundCount > report.MaxReboundCount {
		report.MaxReboundCount = pm.ReboundCount
	}
	if pm.MaxRootDriftPx > report.MaxRootDriftPx {
		report.MaxRootDriftPx = pm.MaxRootDriftPx
	}
	if pm.MaxTipBendDeg > report.MaxTipBendDeg {
		report.MaxTipBendDeg = pm.MaxTipBendDeg
	}
	if pm.MaxShoulderPenetrationPx > report.MaxShoulderPenetrationPx {
		report.MaxShoulderPenetrationPx = pm.MaxShoulderPenetrationPx
	}
	report.Findings = append(report.Findings, pm.Findings...)
}

func stepPendulum(ps *pendulumState, h float64, rootAccel, wind [2]float64) {
	if ps.unstable {
		return
	}
	omega := 2.0 * math.Pi * ps.freq
	if !isFinite(omega) || omega < 0 {
		ps.unstable = true
		return
	}

	// Effective forcing length prevents tiny bangs from flipping upside down under sharp flicks.
	effLen := math.Max(ps.length, 110.0)
	// Gravity scales restoring stiffness subtly around nominal 1.0 when supplied in Inochi2D units.
	gravScale := ps.gravity
	if gravScale > 20.0 {
		gravScale = gravScale / 980.0
	}
	if gravScale < 0 {
		ps.unstable = true
		return
	}
	omegaSq := omega * omega * math.Max(0.25, math.Min(4.0, gravScale))
	omegaEff := math.Sqrt(omegaSq)

	fx := (wind[0]*pendulumWindCoupling - rootAccel[0]) * ps.gain
	fy := (wind[1]*pendulumWindCoupling - rootAccel[1]) * ps.gain

	cosT, sinT := math.Cos(ps.theta), math.Sin(ps.theta)
	// Angular equation of motion: damped harmonic pendulum driven by inertial acceleration and wind.
	angAccel := -omegaSq*sinT - 2.0*ps.angDamp*omegaEff*ps.thetaDot + (fx*cosT-fy*sinT)/effLen

	ps.thetaDot += angAccel * h
	ps.theta += ps.thetaDot * h

	// Radial spring-pendulum extension mode (light coupling for jump_land bounce).
	omegaR := 1.8 * omegaEff
	radialDrive := (fx*sinT + fy*cosT) * 0.08
	rAccel := -omegaR*omegaR*ps.rOff - 2.0*ps.lenDamp*omegaR*ps.rDot + radialDrive
	ps.rDot += rAccel * h
	ps.rOff += ps.rDot * h

	// Clamp mild radial stretch so visual tip remains anchored nicely.
	maxStretch := 0.35 * ps.length
	if isFinite(ps.rOff) {
		if ps.rOff > maxStretch {
			ps.rOff = maxStretch
			if ps.rDot > 0 {
				ps.rDot = 0
			}
		} else if ps.rOff < -maxStretch {
			ps.rOff = -maxStretch
			if ps.rDot < 0 {
				ps.rDot = 0
			}
		}
	}

	// Detect divergence or NaN/Inf.
	if !isFinite(ps.theta) || !isFinite(ps.thetaDot) || !isFinite(ps.rOff) || !isFinite(ps.rDot) ||
		math.Abs(ps.theta) > 4.0*math.Pi || math.Abs(ps.thetaDot) > pendulumMaxAngularVelocityRadS {
		ps.unstable = true
		ps.theta = clampFloat(ps.theta, -math.Pi, math.Pi)
		ps.thetaDot = 0
		ps.rOff = 0
		ps.rDot = 0
	}
}

func sampleRootAccel(kind ImpulseKind, tSec, amplitude float64) [2]float64 {
	const eps = 1e-3
	t0 := tSec - eps
	if t0 < 0 {
		t0 = 0
	}
	t1 := tSec + eps
	s0 := SampleImpulse(kind, t0, amplitude)
	sm := SampleImpulse(kind, 0.5*(t0+t1), amplitude)
	s1 := SampleImpulse(kind, t1, amplitude)
	h := 0.5 * (t1 - t0)
	if h <= 1e-9 {
		return [2]float64{}
	}
	invH2 := 1.0 / (h * h)
	return [2]float64{
		(s1.RootOffset[0] - 2.0*sm.RootOffset[0] + s0.RootOffset[0]) * invH2,
		(s1.RootOffset[1] - 2.0*sm.RootOffset[1] + s0.RootOffset[1]) * invH2,
	}
}

func updateWindShift(vel, pos *[2]float64, damping float64, wind [2]float64, dt float64) {
	if dt <= 0 {
		return
	}
	if damping > 0 {
		// Exact exponential integration for dv/dt + damping*v = -wind over constant wind step.
		decay := math.Exp(-damping * dt)
		vInfX := -wind[0] / damping
		vInfY := -wind[1] / damping
		newVX := vInfX + (vel[0]-vInfX)*decay
		newVY := vInfY + (vel[1]-vInfY)*decay
		// Trapezoidal position update keeps shift smooth.
		pos[0] += 0.5 * (vel[0] + newVX) * dt
		pos[1] += 0.5 * (vel[1] + newVY) * dt
		vel[0], vel[1] = newVX, newVY
	} else {
		vel[0] -= wind[0] * dt
		vel[1] -= wind[1] * dt
		pos[0] += vel[0] * dt
		pos[1] += vel[1] * dt
	}
}

func translateField(f *collision2d.Field, delta [2]float64) *collision2d.Field {
	if f == nil || len(f.Colliders) == 0 {
		return f
	}
	out := make([]collision2d.Collider, len(f.Colliders))
	for i, c := range f.Colliders {
		c.A = [2]float64{c.A[0] + delta[0], c.A[1] + delta[1]}
		c.B = [2]float64{c.B[0] + delta[0], c.B[1] + delta[1]}
		out[i] = c
	}
	return &collision2d.Field{Colliders: out}
}

func translatePoints(pts [][2]float64, delta [2]float64) [][2]float64 {
	if len(pts) == 0 || (delta[0] == 0 && delta[1] == 0) {
		return pts
	}
	out := make([][2]float64, len(pts))
	for i, p := range pts {
		out[i] = [2]float64{p[0] + delta[0], p[1] + delta[1]}
	}
	return out
}

func computePartMetrics(
	partID string,
	restRel [2]float64,
	relHist [][2]float64,
	frames []FrameSnapshot,
	exEndSec float64,
	duration float64,
	isSteady bool,
	_ bool,
) PartMetrics {
	pm := PartMetrics{PartID: partID}
	n := len(relHist)
	if n == 0 || len(frames) != n {
		return pm
	}

	// Peak displacement from rest pose across entire simulation.
	peakIdx := 0
	peakFromRest := 0.0
	for i, rel := range relHist {
		d := math.Hypot(rel[0]-restRel[0], rel[1]-restRel[1])
		if isFinite(d) && d > peakFromRest {
			peakFromRest = d
			peakIdx = i
		}
	}
	pm.PeakTipDispPx = peakFromRest

	// Equilibrium vector: rest pose for transient impulses, trailing mean for steady breeze.
	eqRel := restRel
	if isSteady && n >= 4 {
		start := n * 3 / 4
		var sx, sy float64
		count := float64(n - start)
		for i := start; i < n; i++ {
			sx += relHist[i][0]
			sy += relHist[i][1]
		}
		eqRel = [2]float64{sx / count, sy / count}
	}

	// Compute magnitudes relative to equilibrium for settling & rebound metrics.
	mags := make([]float64, n)
	peakEq := 0.0
	peakEqIdx := peakIdx
	for i, rel := range relHist {
		d := math.Hypot(rel[0]-eqRel[0], rel[1]-eqRel[1])
		mags[i] = d
		if isFinite(d) && d > peakEq {
			peakEq = d
			peakEqIdx = i
		}
	}

	if peakEq <= 1e-6 {
		return pm
	}

	// Primary swing axis for signed zero-crossing rebound counting.
	ax := relHist[peakEqIdx][0] - eqRel[0]
	ay := relHist[peakEqIdx][1] - eqRel[1]
	aLen := math.Hypot(ax, ay)
	if aLen > 1e-9 {
		ax /= aLen
		ay /= aLen
	} else {
		ax, ay = 1, 0
	}

	// Find first frame strictly after excitation ends.
	postStart := 0
	for i, f := range frames {
		if f.TimeSec > exEndSec+1e-9 {
			postStart = i
			break
		}
		postStart = i
	}

	// Settling time: time after excitation ends until displacement stays within 5% of peak.
	settleTol := settlingAmplitudeRatio * peakEq
	if mags[n-1] > settleTol {
		pm.SettlingTimeSec = math.Max(0, duration-exEndSec)
	} else {
		lastAbove := -1
		for i := n - 1; i >= postStart; i-- {
			if mags[i] > settleTol {
				lastAbove = i
				break
			}
		}
		if lastAbove < 0 {
			pm.SettlingTimeSec = 0
		} else if lastAbove+1 < n {
			pm.SettlingTimeSec = math.Max(0, frames[lastAbove+1].TimeSec-exEndSec)
		} else {
			pm.SettlingTimeSec = math.Max(0, duration-exEndSec)
		}
	}

	// Rebound count: sign reversals of primary signed displacement after excitation ends.
	deadzone := reboundDeadzoneAmplitudeRatio * peakEq
	lastSign := 0
	rebounds := 0
	for i := postStart; i < n; i++ {
		proj := (relHist[i][0]-eqRel[0])*ax + (relHist[i][1]-eqRel[1])*ay
		if math.Abs(proj) <= deadzone {
			continue
		}
		sign := 1
		if proj < 0 {
			sign = -1
		}
		if lastSign != 0 && sign != lastSign {
			rebounds++
		}
		lastSign = sign
	}
	pm.ReboundCount = rebounds

	return pm
}

func evaluateFindings(pm PartMetrics, postExDuration float64, exActive bool) []Finding {
	var out []Finding
	if pm.Unstable {
		out = append(out, Finding{
			Code:      FindingUnstableDivergence,
			Severity:  "error",
			PartID:    pm.PartID,
			Message:   fmt.Sprintf("part %s diverged numerically or exceeded stability bounds", pm.PartID),
			Value:     1,
			Threshold: 0,
		})
	}
	if pm.MaxRootDriftPx > maxRootDriftErrorPx {
		out = append(out, Finding{
			Code:      FindingRootDetach,
			Severity:  "error",
			PartID:    pm.PartID,
			Message:   fmt.Sprintf("root drifted %.2f px from anchor (limit %.2f px)", pm.MaxRootDriftPx, maxRootDriftErrorPx),
			Value:     pm.MaxRootDriftPx,
			Threshold: maxRootDriftErrorPx,
		})
	}
	if pm.MaxShoulderPenetrationPx > maxShoulderClipErrorPx {
		out = append(out, Finding{
			Code:      FindingShoulderClipping,
			Severity:  "error",
			PartID:    pm.PartID,
			Message:   fmt.Sprintf("collider penetration reached %.2f px (limit %.2f px)", pm.MaxShoulderPenetrationPx, maxShoulderClipErrorPx),
			Value:     pm.MaxShoulderPenetrationPx,
			Threshold: maxShoulderClipErrorPx,
		})
	}
	if pm.ReboundCount > maxReboundWarnThreshold {
		out = append(out, Finding{
			Code:      FindingExcessiveOscillation,
			Severity:  "warn",
			PartID:    pm.PartID,
			Message:   fmt.Sprintf("rebounded %d times after excitation (limit %d)", pm.ReboundCount, maxReboundWarnThreshold),
			Value:     float64(pm.ReboundCount),
			Threshold: maxReboundWarnThreshold,
		})
	}
	settleThresh := maxSettlingWarnSec
	if postExDuration > 0 && postExDuration < settleThresh {
		settleThresh = 0.85 * postExDuration
	}
	if pm.SettlingTimeSec > settleThresh {
		out = append(out, Finding{
			Code:      FindingSlowSettling,
			Severity:  "warn",
			PartID:    pm.PartID,
			Message:   fmt.Sprintf("settled in %.2fs after excitation (limit %.2fs)", pm.SettlingTimeSec, settleThresh),
			Value:     pm.SettlingTimeSec,
			Threshold: settleThresh,
		})
	}
	if exActive && !pm.Unstable && pm.PeakTipDispPx < stiffBoardMaxTipDispPx && pm.MaxTipBendDeg < stiffBoardMaxTipBendDeg {
		out = append(out, Finding{
			Code:      FindingStiffBoard,
			Severity:  "warn",
			PartID:    pm.PartID,
			Message:   fmt.Sprintf("part barely deformed (%.2f px, %.2f deg); rigging feels rigid", pm.PeakTipDispPx, pm.MaxTipBendDeg),
			Value:     pm.MaxTipBendDeg,
			Threshold: stiffBoardMaxTipBendDeg,
		})
	}
	return out
}

func angleBetweenDeg(a, b [2]float64) float64 {
	la := math.Hypot(a[0], a[1])
	lb := math.Hypot(b[0], b[1])
	if la <= 1e-9 || lb <= 1e-9 {
		return 0
	}
	dot := (a[0]*b[0] + a[1]*b[1]) / (la * lb)
	if dot > 1 {
		dot = 1
	} else if dot < -1 {
		dot = -1
	}
	return math.Acos(dot) * 180.0 / math.Pi
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func isFinite2(v [2]float64) bool {
	return isFinite(v[0]) && isFinite(v[1])
}

func clampFloat(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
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
