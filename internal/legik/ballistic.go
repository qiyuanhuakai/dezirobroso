package legik

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

// JumpStyle selects a preset ballistic jump profile.
type JumpStyle string

const (
	// JumpExcitedHop is a quick, snappy small hop.
	JumpExcitedHop JumpStyle = "excited_hop"
	// JumpCheerfulJump is a classic balanced energetic jump.
	JumpCheerfulJump JumpStyle = "cheerful_jump"
	// JumpBalletLeap is a high, graceful leap with extended hang time.
	JumpBalletLeap JumpStyle = "ballet_leap"
	// JumpHeavyLand uses deeper anticipation, heavier impact, and longer recovery.
	JumpHeavyLand JumpStyle = "heavy_land"
)

// BallisticOptions configures GenerateBallisticJump.
type BallisticOptions struct {
	Style              JumpStyle `json:"style"`
	HeightPx           float64   `json:"height_px"`
	DurationSec        float64   `json:"duration_sec"`
	FPS                int       `json:"fps"`
	AnticipationDropPx float64   `json:"anticipation_drop_px"`
	LandingSettlePx    float64   `json:"landing_settle_px"`
	HairLagFrames      int       `json:"hair_lag_frames"`
	JumpParam          string    `json:"jump_param"`
	CrouchParam        string    `json:"crouch_param"`
	ArmSwingParamL     string    `json:"arm_swing_param_l"`
	ArmSwingParamR     string    `json:"arm_swing_param_r"`
	HairParam          string    `json:"hair_param"`
	GroundShadowNode   string    `json:"ground_shadow_node"`
}

// BallisticFrame represents one sampled frame of a 5-phase ballistic jump.
type BallisticFrame struct {
	Index          int     `json:"index"`
	TimeSec        float64 `json:"time_sec"`
	Phase          string  `json:"phase"`
	FlightU        float64 `json:"flight_u"`
	BodyYPx        float64 `json:"body_y_px"`
	VelocityYPxSec float64 `json:"velocity_y_px_sec"`
	BodyJump       float64 `json:"body_jump"`
	BodyCrouch     float64 `json:"body_crouch"`
	ArmSwingL      float64 `json:"arm_swing_l"`
	ArmSwingR      float64 `json:"arm_swing_r"`
	HairFollow     float64 `json:"hair_follow"`
	ShadowScale    float64 `json:"shadow_scale"`
	ShadowOpacity  float64 `json:"shadow_opacity"`
	FootGrounded   bool    `json:"foot_grounded"`
	FootDriftPx    float64 `json:"foot_drift_px"`
}

// JumpKinematicsAudit captures physical quality checks for a ballistic jump timeline.
type JumpKinematicsAudit struct {
	SpeedRatio          float64  `json:"speed_ratio"`
	HangTimeRatio       float64  `json:"hang_time_ratio"`
	HairLagFrames       int      `json:"hair_lag_frames"`
	GroundedFootDriftPx float64  `json:"grounded_foot_drift_px"`
	Passed              bool     `json:"passed"`
	Issues              []string `json:"issues,omitempty"`
}

// BallisticTimeline holds a generated 5-phase parabolic jump, its audit report,
// and a ready-to-render Inochi2D timeline map (always using "Linear" interpolation).
type BallisticTimeline struct {
	Style          JumpStyle           `json:"style"`
	FPS            int                 `json:"fps"`
	DurationSec    float64             `json:"duration_sec"`
	HeightPx       float64             `json:"height_px"`
	Frames         []BallisticFrame    `json:"frames"`
	Audit          JumpKinematicsAudit `json:"audit"`
	InochiTimeline map[string]any      `json:"inochi_timeline"`
}

const (
	minAuditSpeedRatio    = 2.5
	minAuditHangTimeRatio = 0.25
	minAuditHairLagFrames = 2
	maxGroundedFootDrift  = 0.1
)

var jumpStyleOrder = []JumpStyle{
	JumpExcitedHop,
	JumpCheerfulJump,
	JumpBalletLeap,
	JumpHeavyLand,
}

// ListJumpStyles returns all 4 preset jump styles in deterministic order.
func ListJumpStyles() []JumpStyle {
	out := make([]JumpStyle, len(jumpStyleOrder))
	copy(out, jumpStyleOrder)
	return out
}

// GetJumpStyleDefaults returns sensible default BallisticOptions for a jump style.
func GetJumpStyleDefaults(style JumpStyle) BallisticOptions {
	base := BallisticOptions{
		Style:            style,
		FPS:              30,
		JumpParam:        defaultJumpParamName,
		CrouchParam:      defaultCrouchParamName,
		ArmSwingParamL:   "ArmSwing_L",
		ArmSwingParamR:   "ArmSwing_R",
		HairParam:        "HairFollowY",
		GroundShadowNode: "GroundShadow",
	}

	switch style {
	case JumpExcitedHop:
		base.HeightPx = 110.0
		base.DurationSec = 0.70
		base.AnticipationDropPx = 42.0
		base.LandingSettlePx = 28.0
		base.HairLagFrames = 3
	case JumpBalletLeap:
		base.HeightPx = 260.0
		base.DurationSec = 1.25
		base.AnticipationDropPx = 68.0
		base.LandingSettlePx = 44.0
		base.HairLagFrames = 5
	case JumpHeavyLand:
		base.HeightPx = 165.0
		base.DurationSec = 1.15
		base.AnticipationDropPx = 95.0
		base.LandingSettlePx = 78.0
		base.HairLagFrames = 4
	default: // JumpCheerfulJump
		base.Style = JumpCheerfulJump
		base.HeightPx = 180.0
		base.DurationSec = 0.95
		base.AnticipationDropPx = 64.0
		base.LandingSettlePx = 45.0
		base.HairLagFrames = 4
	}
	return base
}

func normalizeBallisticOptions(opts BallisticOptions) BallisticOptions {
	def := GetJumpStyleDefaults(opts.Style)
	if opts.Style == "" {
		opts.Style = def.Style
	}
	if opts.HeightPx <= 0 {
		opts.HeightPx = def.HeightPx
	}
	if opts.DurationSec <= 0 {
		opts.DurationSec = def.DurationSec
	}
	if opts.FPS <= 0 {
		opts.FPS = def.FPS
	}
	if opts.AnticipationDropPx <= 0 {
		opts.AnticipationDropPx = def.AnticipationDropPx
	}
	if opts.LandingSettlePx <= 0 {
		opts.LandingSettlePx = def.LandingSettlePx
	}
	if opts.HairLagFrames <= 0 {
		opts.HairLagFrames = def.HairLagFrames
	}
	if strings.TrimSpace(opts.JumpParam) == "" {
		opts.JumpParam = def.JumpParam
	}
	if strings.TrimSpace(opts.CrouchParam) == "" {
		opts.CrouchParam = def.CrouchParam
	}
	if strings.TrimSpace(opts.ArmSwingParamL) == "" {
		opts.ArmSwingParamL = def.ArmSwingParamL
	}
	if strings.TrimSpace(opts.ArmSwingParamR) == "" {
		opts.ArmSwingParamR = def.ArmSwingParamR
	}
	if strings.TrimSpace(opts.HairParam) == "" {
		opts.HairParam = def.HairParam
	}
	if strings.TrimSpace(opts.GroundShadowNode) == "" {
		opts.GroundShadowNode = def.GroundShadowNode
	}
	return opts
}

func phaseFractions(style JumpStyle) (ant, take, flight, impact float64) {
	switch style {
	case JumpExcitedHop:
		return 0.16, 0.08, 0.48, 0.10
	case JumpBalletLeap:
		return 0.15, 0.07, 0.56, 0.08
	case JumpHeavyLand:
		return 0.22, 0.07, 0.36, 0.14
	default: // JumpCheerfulJump
		return 0.18, 0.08, 0.46, 0.10
	}
}

func makeTrack(kfs []map[string]any) map[string]any {
	return map[string]any{
		"interpolate_mode": "Linear",
		"keyframes":        kfs,
	}
}

// GenerateBallisticJump generates a true 5-phase Newtonian parabolic jump
// timeline (anticipation, takeoff, flight, impact, recovery), runs
// AuditJumpKinematics automatically, and builds a Linear-interpolated
// InochiTimeline map ready for downstream baking or playback.
func GenerateBallisticJump(opts BallisticOptions) (*BallisticTimeline, error) {
	opts = normalizeBallisticOptions(opts)

	totalFrames := int(math.Round(opts.DurationSec * float64(opts.FPS)))
	if totalFrames < 15 {
		totalFrames = 15
	}
	dt := opts.DurationSec / float64(totalFrames-1)

	antFrac, takeFrac, flightFrac, impactFrac := phaseFractions(opts.Style)
	nAnt := int(math.Round(float64(totalFrames) * antFrac))
	nTake := int(math.Round(float64(totalFrames) * takeFrac))
	nFlight := int(math.Round(float64(totalFrames) * flightFrac))
	nImpact := int(math.Round(float64(totalFrames) * impactFrac))

	if nAnt < 2 {
		nAnt = 2
	}
	if nTake < 2 {
		nTake = 2
	}
	if nFlight < 7 {
		nFlight = 7
	}
	if nImpact < 2 {
		nImpact = 2
	}
	nRecov := totalFrames - (nAnt + nTake + nFlight + nImpact)
	if nRecov < 2 {
		deficit := 2 - nRecov
		nFlight -= deficit
		if nFlight < 5 {
			return nil, errors.New("legik: duration/fps too small for 5-phase ballistic jump")
		}
		nRecov = 2
	}

	frames := make([]BallisticFrame, totalFrames)
	flightDur := float64(nFlight-1) * dt
	if flightDur <= 0 {
		flightDur = dt
	}

	idx := 0
	// 1. Anticipation (crouch down smoothly; grounded, zero foot drift)
	for i := 0; i < nAnt; i++ {
		u := float64(i) / float64(nAnt-1)
		ease := math.Sin(u * math.Pi * 0.5)
		drop := opts.AnticipationDropPx * ease
		frames[idx] = BallisticFrame{
			Index:         idx,
			TimeSec:       float64(idx) * dt,
			Phase:         "anticipation",
			BodyYPx:       drop,
			BodyJump:      0.25 * u,
			BodyCrouch:    ease,
			ArmSwingL:     -0.45 * ease,
			ArmSwingR:     -0.45 * ease,
			ShadowScale:   1.0 + 0.08*ease,
			ShadowOpacity: 1.0,
			FootGrounded:  true,
			FootDriftPx:   0.0,
		}
		idx++
	}

	// 2. Takeoff (drive upward from anticipation crouch back to ground contact; grounded)
	for i := 0; i < nTake; i++ {
		u := float64(i+1) / float64(nTake)
		drop := opts.AnticipationDropPx * (1.0 - u)
		frames[idx] = BallisticFrame{
			Index:         idx,
			TimeSec:       float64(idx) * dt,
			Phase:         "takeoff",
			BodyYPx:       drop,
			BodyJump:      0.25 + 0.10*u,
			BodyCrouch:    1.0 - u,
			ArmSwingL:     -0.45 + 1.25*u,
			ArmSwingR:     -0.45 + 1.25*u,
			ShadowScale:   1.08 - 0.08*u,
			ShadowOpacity: 1.0,
			FootGrounded:  true,
			FootDriftPx:   0.0,
		}
		idx++
	}

	// 3. Flight (exact Newtonian parabola y(u) = -4*H*u*(1-u), negative = up)
	for i := 0; i < nFlight; i++ {
		u := float64(i) / float64(nFlight-1)
		y := -4.0 * opts.HeightPx * u * (1.0 - u)
		vel := (-4.0 * opts.HeightPx * (1.0 - 2.0*u)) / flightDur
		heightNorm := clamp(-y/opts.HeightPx, 0, 1)
		grounded := i == 0 || i == nFlight-1
		frames[idx] = BallisticFrame{
			Index:          idx,
			TimeSec:        float64(idx) * dt,
			Phase:          "flight",
			FlightU:        u,
			BodyYPx:        y,
			VelocityYPxSec: vel,
			BodyJump:       0.35 + 0.30*u,
			BodyCrouch:     0.0,
			ArmSwingL:      0.80 * math.Sin((1.0-u)*math.Pi*0.5),
			ArmSwingR:      0.80 * math.Sin((1.0-u)*math.Pi*0.5),
			ShadowScale:    1.0 - (1.0-groundShadowApexScale)*heightNorm,
			ShadowOpacity:  1.0 - (1.0-groundShadowApexOpacity)*heightNorm,
			FootGrounded:   grounded,
			FootDriftPx:    0.0,
		}
		idx++
	}

	// 4. Impact (absorb landing into crouch; grounded, zero foot drift)
	for i := 0; i < nImpact; i++ {
		u := float64(i+1) / float64(nImpact)
		ease := math.Sin(u * math.Pi * 0.5)
		drop := opts.LandingSettlePx * ease
		frames[idx] = BallisticFrame{
			Index:         idx,
			TimeSec:       float64(idx) * dt,
			Phase:         "impact",
			BodyYPx:       drop,
			BodyJump:      0.65 + 0.15*u,
			BodyCrouch:    0.85 * ease,
			ArmSwingL:     -0.30 * ease,
			ArmSwingR:     -0.30 * ease,
			ShadowScale:   1.0 + 0.06*ease,
			ShadowOpacity: 1.0,
			FootGrounded:  true,
			FootDriftPx:   0.0,
		}
		idx++
	}

	// 5. Recovery (settle cleanly back to rest; grounded, zero foot drift)
	for i := 0; i < nRecov; i++ {
		u := float64(i+1) / float64(nRecov)
		rem := math.Cos(u * math.Pi * 0.5)
		drop := opts.LandingSettlePx * rem
		frames[idx] = BallisticFrame{
			Index:         idx,
			TimeSec:       float64(idx) * dt,
			Phase:         "recovery",
			BodyYPx:       drop,
			BodyJump:      0.80 + 0.20*u,
			BodyCrouch:    0.85 * rem,
			ArmSwingL:     -0.30 * rem,
			ArmSwingR:     -0.30 * rem,
			ShadowScale:   1.0 + 0.06*rem,
			ShadowOpacity: 1.0,
			FootGrounded:  true,
			FootDriftPx:   0.0,
		}
		idx++
	}

	// Compute non-flight vertical velocity by finite differences so takeoff/impact
	// smoothly reflect body motion as well.
	for i := 0; i < len(frames); i++ {
		if frames[i].Phase == "flight" {
			continue
		}
		var v float64
		switch {
		case i == 0:
			v = (frames[1].BodyYPx - frames[0].BodyYPx) / dt
		case i == len(frames)-1:
			v = (frames[i].BodyYPx - frames[i-1].BodyYPx) / dt
		default:
			v = (frames[i+1].BodyYPx - frames[i-1].BodyYPx) / (2.0 * dt)
		}
		frames[i].VelocityYPxSec = v
	}

	// Delayed hair follow-through (shifted by opts.HairLagFrames relative to BodyYPx).
	lag := opts.HairLagFrames
	for i := range frames {
		src := i - lag
		if src < 0 {
			src = 0
		}
		frames[i].HairFollow = -frames[src].BodyYPx / opts.HeightPx
	}

	tl := &BallisticTimeline{
		Style:       opts.Style,
		FPS:         opts.FPS,
		DurationSec: opts.DurationSec,
		HeightPx:    opts.HeightPx,
		Frames:      frames,
	}
	tl.Audit = AuditJumpKinematics(tl)

	jumpKFs := make([]map[string]any, len(frames))
	crouchKFs := make([]map[string]any, len(frames))
	armLKFs := make([]map[string]any, len(frames))
	armRKFs := make([]map[string]any, len(frames))
	hairKFs := make([]map[string]any, len(frames))
	shadowScaleKFs := make([]map[string]any, len(frames))
	shadowOpacityKFs := make([]map[string]any, len(frames))

	for i, f := range frames {
		jumpKFs[i] = map[string]any{"time": f.TimeSec, "value": f.BodyJump}
		crouchKFs[i] = map[string]any{"time": f.TimeSec, "value": f.BodyCrouch}
		armLKFs[i] = map[string]any{"time": f.TimeSec, "value": f.ArmSwingL}
		armRKFs[i] = map[string]any{"time": f.TimeSec, "value": f.ArmSwingR}
		hairKFs[i] = map[string]any{"time": f.TimeSec, "value": f.HairFollow}
		shadowScaleKFs[i] = map[string]any{"time": f.TimeSec, "value": f.ShadowScale}
		shadowOpacityKFs[i] = map[string]any{"time": f.TimeSec, "value": f.ShadowOpacity}
	}

	shadowScaleKey := opts.GroundShadowNode + ".scale"
	shadowOpacityKey := opts.GroundShadowNode + ".opacity"
	tl.InochiTimeline = map[string]any{
		"fps":          opts.FPS,
		"duration_sec": opts.DurationSec,
		"loop":         false,
		"tracks": map[string]any{
			opts.JumpParam:      makeTrack(jumpKFs),
			opts.CrouchParam:    makeTrack(crouchKFs),
			opts.ArmSwingParamL: makeTrack(armLKFs),
			opts.ArmSwingParamR: makeTrack(armRKFs),
			opts.HairParam:      makeTrack(hairKFs),
			shadowScaleKey:      makeTrack(shadowScaleKFs),
			shadowOpacityKey:    makeTrack(shadowOpacityKFs),
		},
	}

	return tl, nil
}

// AuditJumpKinematics evaluates a BallisticTimeline against physical quality gates:
//   - SpeedRatio >= 2.5 (peak takeoff/landing speed / apex mid-flight speed)
//   - HangTimeRatio >= 0.25 (fraction of flight frames with |y| >= 0.75*H)
//   - HairLagFrames >= 2 (peak-to-peak lag between BodyYPx apex and HairFollow peak)
//   - GroundedFootDriftPx < 0.1 (max FootDriftPx on grounded frames)
func AuditJumpKinematics(tl *BallisticTimeline) JumpKinematicsAudit {
	audit := JumpKinematicsAudit{}
	if tl == nil || len(tl.Frames) == 0 {
		audit.Issues = []string{"timeline is empty"}
		return audit
	}

	var flightFrames []BallisticFrame
	apexIdx := 0
	minY := tl.Frames[0].BodyYPx
	hairPeakIdx := 0
	maxHair := tl.Frames[0].HairFollow

	for i, f := range tl.Frames {
		if f.BodyYPx < minY {
			minY = f.BodyYPx
			apexIdx = i
		}
		if f.HairFollow > maxHair {
			maxHair = f.HairFollow
			hairPeakIdx = i
		}
		if f.FootGrounded && f.FootDriftPx > audit.GroundedFootDriftPx {
			audit.GroundedFootDriftPx = f.FootDriftPx
		}
		if f.Phase == "flight" {
			flightFrames = append(flightFrames, f)
		}
	}

	height := tl.HeightPx
	if height <= 0 {
		height = math.Abs(minY)
	}

	// Hair lag (peak-to-peak frames).
	audit.HairLagFrames = hairPeakIdx - apexIdx

	if len(flightFrames) == 0 || height <= 0 {
		audit.Issues = append(audit.Issues, "missing flight phase frames or non-positive jump height")
	} else {
		// HangTimeRatio: fraction of flight frames near apex |y| >= 0.75*H.
		hangCount := 0
		var peakSpeed float64
		var midSpeedSum float64
		var midSpeedCount int
		for _, f := range flightFrames {
			if math.Abs(f.BodyYPx) >= 0.75*height {
				hangCount++
			}
			spd := math.Abs(f.VelocityYPxSec)
			if spd > peakSpeed {
				peakSpeed = spd
			}
			if math.Abs(f.FlightU-0.5) <= 0.15 {
				midSpeedSum += spd
				midSpeedCount++
			}
		}
		audit.HangTimeRatio = float64(hangCount) / float64(len(flightFrames))

		if midSpeedCount > 0 {
			avgMidSpeed := midSpeedSum / float64(midSpeedCount)
			if avgMidSpeed > 1e-6 {
				audit.SpeedRatio = peakSpeed / avgMidSpeed
			} else if peakSpeed > 0 {
				audit.SpeedRatio = math.Inf(1)
			}
		}
	}

	if audit.SpeedRatio < minAuditSpeedRatio {
		audit.Issues = append(audit.Issues, fmt.Sprintf(
			"speed ratio %.2f < %.2f (takeoff/landing must decelerate strongly toward apex)",
			audit.SpeedRatio, minAuditSpeedRatio,
		))
	}
	if audit.HangTimeRatio < minAuditHangTimeRatio {
		audit.Issues = append(audit.Issues, fmt.Sprintf(
			"hang time ratio %.2f < %.2f",
			audit.HangTimeRatio, minAuditHangTimeRatio,
		))
	}
	if audit.HairLagFrames < minAuditHairLagFrames {
		audit.Issues = append(audit.Issues, fmt.Sprintf(
			"hair lag %d frames < %d frames",
			audit.HairLagFrames, minAuditHairLagFrames,
		))
	}
	if audit.GroundedFootDriftPx >= maxGroundedFootDrift {
		audit.Issues = append(audit.Issues, fmt.Sprintf(
			"grounded foot drift %.3f px >= %.2f px",
			audit.GroundedFootDriftPx, maxGroundedFootDrift,
		))
	}

	audit.Passed = len(audit.Issues) == 0
	return audit
}
