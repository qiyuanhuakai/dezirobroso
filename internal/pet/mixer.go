package pet

import (
	"encoding/json"
	"image"
	"math"
	"os"
	"time"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petmotion"
)

func smooth(t float64) float64 {
	t = max(0, min(1, t))
	return t * t * (3 - 2*t)
}
func mapped(p inochi.Parameter, k int, v float64) float32 {
	end := p.Max[k]
	if v < 0 {
		end = p.Min[k]
	}
	return p.Defaults[k] + float32(min(1, math.Abs(v)))*(end-p.Defaults[k])
}

type Mixer struct {
	hit, strokeHit                   string
	Live, Camera                     *Receiver
	EnvIK                            *EnvIKDriver
	idle                             attention
	frames                           []inochi.Pose
	fps                              float64
	model                            *inochi.Model
	roles                            map[string]string
	cloth                            []*inochi.ClothPlayer
	headX, headY, eyesX, eyesY, rest float64
	held, asleep, walking, walkFloat bool
	walkDir                          int
	holdT, holdW, walkT, walkW       float64
	climbing                         bool
	climbDir                         int
	climbPhase, climbT, climbW       float64
	walkPhase                        float64
	dropT, strokeT, wakeT, blinkT    float64
	rubAt                            image.Point
	rubTravel, rubCool               float64
	lag, lagV, lift                  float64
	// yaw is the turnaround angle in degrees: the pet faces the way it walks
	// and returns to the front view when it stops.
	yaw float64
}

// Drive is one frame of host input. VX and VY are pointer velocities in
// window widths and heights per second; they only move secondary motion.
type Drive struct {
	Tap    float64
	X, Y   float64
	Sleep  bool
	VX, VY float64
	// Peek hides everything below the head, for a pet that burrows under a
	// window and only shows its face.
	Peek float64
	// Env supplies optional desktop environment signals for runtime IK adaptation.
	Env *EnvContext
}

// inertia lists the authored channels that trail pointer motion, with the
// share of the lag each one takes. The pet is a body, not a sticker.
var inertia = map[string]float64{"HairDrift": 1, "HemSwing": .85, "CharmSwing": .9, "Lean": .3}

// lead turns the head and the eyes towards the way the pet is walking and
// leans the body into it. Lean is positive towards the left of the picture.
var lead = map[string]float64{"HeadYaw": .45, "GazeX": .5, "Lean": -.28}

func NewMixer(model *inochi.Model, roles map[string]string) (Mixer, error) {
	cloth, err := model.ClothPlayers(roles)
	return Mixer{model: model, roles: roles, cloth: cloth, dropT: -1, strokeT: -1, wakeT: -1, blinkT: -1, walkPhase: -1}, err
}

// Tap selects an authored reaction for the visible surface. Passing nil
// clears the selection for menu greetings and generic taps.
func (m *Mixer) Tap(renderer *inochi.Renderer, x, y int) error {
	m.hit = ""
	if renderer == nil || len(m.model.HitParts) == 0 {
		return nil
	}
	id, err := renderer.Pick(x, y)
	if err == nil {
		m.hit = m.model.HitParts[id]
	}
	return err
}

// Grab starts the hanging pose. Hosts call it once the pointer has begun to
// drag, so a click never flashes the reaction.
func (m *Mixer) Grab() { m.hang() }

// Fall hangs the pet in the air on its own, as Grab does for the pointer.
func (m *Mixer) Fall() { m.hang() }

// Let ends the hanging pose without a landing, for a pet that stays in the
// air after the pointer lets go.
func (m *Mixer) Let() { m.held = false }

// Land ends the hanging pose and starts the landing response.
func (m *Mixer) Land() { m.land() }

// Hanging reports whether the pet is still in the air.
func (m *Mixer) Hanging() bool { return m.held }

// CanWalk reports whether the model authors a walking loop.
func (m *Mixer) CanWalk() bool { return m.model.Actions.HasWalk() }

// Blink plays the effect that marks a pet appearing somewhere else.
func (m *Mixer) Blink() { m.blinkT = 0 }

// Walk keeps the walking loop running towards the right of the screen when
// direction is positive, advancing the loop by time. Hosts call it every
// frame, so it only starts the clock when the pet was not already walking.
// Models without a walking loop stay as they are.
func (m *Mixer) Walk(direction int, floating bool) { m.WalkPhase(direction, -1, floating) }

// WalkPhase is Walk with the loop held at a phase in [0,1) chosen by the
// host, so the steps stay locked to the distance the pet covers.
func (m *Mixer) WalkPhase(direction int, phase float64, floating bool) {
	if !m.model.Actions.HasWalk() {
		return
	}
	if !m.walking {
		m.walkT = 0
	}
	m.walking, m.walkDir, m.walkPhase, m.walkFloat = true, direction, phase, floating
}

// WalkMotion returns the distance a walk covers per cycle, as a fraction of
// the pet's height, and the share of it covered by each phase.
func (m *Mixer) WalkMotion(direction int, floating bool) (float64, [][2]float64) {
	return m.model.Actions.WalkMotion(direction, floating)
}

// WalkPeriod returns the length of the walking loop for a direction.
func (m *Mixer) WalkPeriod(direction int, floating bool) float64 {
	return m.model.Actions.WalkDuration(direction, floating)
}

// Halt ends the walking and climbing loops.
func (m *Mixer) Halt() { m.walking, m.climbing = false, false }

// CanClimb reports whether the model authors a climbing loop.
func (m *Mixer) CanClimb() bool { return m.model.Actions.HasClimb() }

// ClimbPhase keeps the climbing loop running towards the edge the pet is on,
// held at a phase in [0,1) chosen by the host so the reaches stay locked to
// the distance it covers. Models without a climbing loop fall back to the
// walking loop.
func (m *Mixer) ClimbPhase(side int, phase float64) {
	if !m.model.Actions.HasClimb() {
		m.WalkPhase(side, phase, false)
		return
	}
	if !m.climbing {
		m.climbT = 0
	}
	m.climbing, m.climbDir, m.climbPhase = true, side, phase
}

// ClimbPeriod returns the length of the climbing loop for a side.
func (m *Mixer) ClimbPeriod(side int) float64 { return m.model.Actions.ClimbDuration(side) }

// Walking reports whether the walking loop is running.
func (m *Mixer) Walking() bool { return m.walking }

func (m *Mixer) hang() {
	m.held, m.holdT, m.dropT, m.strokeT, m.hit = true, 0, -1, -1, ""
	m.blinkT = -1
	// A pet that is picked up or falls stops walking.
	m.walking, m.climbing = false, false
}

func (m *Mixer) land() {
	if m.held {
		m.held, m.dropT = false, 0
	}
}

// Rub accumulates pointer travel over the pet while no button is down and
// starts the authored stroke response of the part under the pointer. It
// reports whether a response started. Width is the rendered frame width in
// pixels, which sets how far the pointer has to travel.
func (m *Mixer) Rub(renderer *inochi.Renderer, x, y, width int, dt float64) (bool, error) {
	if renderer == nil || m.model.Actions == nil || len(m.model.HitParts) == 0 || width <= 0 {
		return false, nil
	}
	m.rubCool = max(0, m.rubCool-dt)
	if m.rubAt != (image.Point{}) {
		m.rubTravel += math.Hypot(float64(x-m.rubAt.X), float64(y-m.rubAt.Y))
	}
	m.rubAt = image.Point{X: x, Y: y}
	if m.rubTravel < .2*float64(width) || m.rubCool > 0 {
		return false, nil
	}
	m.rubTravel, m.rubCool = 0, .3
	id, err := renderer.Pick(x, y)
	if err != nil {
		return false, err
	}
	part := m.model.HitParts[id]
	if !m.model.Actions.Strokes(part) || m.model.Actions.StrokeActive(part, m.strokeT) {
		return false, nil
	}
	m.strokeHit, m.strokeT = part, 0
	return true, nil
}

func tick(clock, dt float64) float64 {
	if clock < 0 {
		return -1
	}
	return clock + dt
}

// Faster eyes lead the head. Rest fades out pointer and greeting inputs.
// Both eyelids share spontaneous blinks, only one receives a greeting wink.
func (m *Mixer) Step(t, dt, tap, x, y float64, sleep bool) inochi.Pose {
	return m.Drive(t, dt, Drive{Tap: tap, X: x, Y: y, Sleep: sleep})
}

func (m *Mixer) Drive(t, dt float64, d Drive) inochi.Pose {
	step := min(.1, dt)
	if d.Sleep {
		m.rest = min(1, m.rest+step/.52)
	} else {
		m.rest = max(0, m.rest-step/.34)
		if m.asleep {
			m.wakeT = 0
		}
	}
	m.asleep = d.Sleep
	if m.held {
		m.holdT += step
		m.holdW = min(1, m.holdW+step/.18)
	} else {
		m.holdW = max(0, m.holdW-step/.24)
	}
	if m.walking {
		if m.walkPhase >= 0 {
			m.walkT = m.walkPhase * m.model.Actions.WalkDuration(m.walkDir, m.walkFloat)
		} else {
			m.walkT += step
		}
		m.walkW = min(1, m.walkW+step/.2)
	} else {
		m.walkW = max(0, m.walkW-step/.25)
	}
	if m.climbing {
		if m.climbPhase >= 0 {
			m.climbT = m.climbPhase * m.model.Actions.ClimbDuration(m.climbDir)
		} else {
			m.climbT += step
		}
		m.climbW = min(1, m.climbW+step/.2)
	} else {
		m.climbW = max(0, m.climbW-step/.25)
	}
	m.dropT, m.strokeT, m.wakeT, m.blinkT = tick(m.dropT, step), tick(m.strokeT, step), tick(m.wakeT, step), tick(m.blinkT, step)
	// Hair, hem and charms trail the pointer and settle with a little overshoot.
	// Positive channels swing towards the left of the picture, so a body
	// carried to the right trails with positive values.
	m.lagV += (64*(Clamp(d.VX*.6)-m.lag) - 10*m.lagV) * step
	m.lag += m.lagV * step
	m.lift += (Clamp(d.VY*.6) - m.lift) * (1 - math.Exp(-step*10))
	r := smooth(m.rest)
	follow := func(current, target, rate float64) float64 {
		return current + (target-current)*(1-math.Exp(-step*rate))
	}
	x, y := m.idle.target(d.X, d.Y, step, d.Sleep || dt > .25 || (d.Tap >= 0 && d.Tap < 1.5) || m.held)
	m.eyesX = follow(m.eyesX, x, 22)
	m.eyesY = follow(m.eyesY, y, 22)
	m.headX = follow(m.headX, x, 5)
	m.headY = follow(m.headY, y, 5)
	baseTap := d.Tap
	if m.hit != "" {
		baseTap = -1
	}
	v := sample(t, baseTap, m.headX, m.headY, false)
	v.eyesX = m.eyesX * (1 - r)
	v.eyesY = m.eyesY * (1 - r)
	v.bowX = Clamp(v.bowX + .7*(m.headX-m.eyesX))
	v.bowY = Clamp(v.bowY + .65*(m.headY-m.eyesY))
	v.sleep = r
	v.blink = max(v.blink, smooth(r*1.6))
	v.x *= 1 - r
	v.y = v.y*(1-r) + .58*r
	v.pleased *= 1 - r
	v.wave *= 1 - r
	v.wrist *= 1 - r
	v.mouth *= 1 - r
	v.wink *= 1 - r
	v.tilt = v.tilt*(1-r) + .38*r
	v.breath = v.breath*(1-r) + .6*r*math.Sin(t*1.25)
	v.sway *= 1 - .7*r
	pose := v.poseWithRoles(m.model, m.roles)
	petmotion.ApplyState(m.model.Actions, pose, petmotion.State{
		Clock: t, Rest: r, Hold: m.holdW, Held: m.holdT, Walk: m.walkW, Walking: m.walkT,
		WalkDirection: m.walkDir, WalkFloat: m.walkFloat,
		Climb: m.climbW, Climbing: m.climbT, ClimbDirection: m.climbDir,
		Tap: d.Tap, Drop: m.dropT, Stroke: m.strokeT, Wake: m.wakeT, Blink: m.blinkT,
		Hit: m.hit, StrokeHit: m.strokeHit,
	})
	// A turnaround model can face the way the pet walks or climbs; the front
	// view comes back as soon as it stops.
	if p, ok := m.model.Lookup("Turnaround::Yaw"); ok {
		target := 0.
		if (m.walking || m.climbing) && !m.held {
			dir := m.walkDir
			if m.climbing {
				dir = m.climbDir
			}
			target = float64(dir) * 90
		}
		m.yaw = follow(m.yaw, target, 7)
		v := p.Defaults
		v[0] = float32(max(float64(p.Min[0]), min(float64(p.Max[0]), m.yaw)))
		pose[m.model.Key(p)] = v
	}
	if d.Peek > 0 {
		if p, ok := m.model.Lookup("Peek"); ok {
			v := p.Defaults
			v[0] = mapped(p, 0, d.Peek)
			pose[m.model.Key(p)] = v
		}
	}
	// Tracking overrides only its own channels. Rest smoothly returns control
	// to the sleeping pose. Physics owns all cloth vertex channels.
	if len(m.frames) > 0 {
		f := int(t*m.fps) % len(m.frames)
		for name, value := range m.frames[f] {
			base, ok := pose[name]
			if !ok {
				p, _ := m.model.Lookup(name)
				base = p.Defaults
			}
			for k := range base {
				base[k] = base[k]*float32(r) + value[k]*float32(1-r)
			}
			pose[name] = base
		}
	}
	if m.Camera != nil || m.Live != nil {
		now := time.Now()
		m.Camera.mix(pose, m.roles, now, r)
		m.Live.mix(pose, m.roles, now, r)
	}
	if m.lag != 0 || m.lift != 0 || m.walkW > 0 {
		for _, p := range m.model.Parameters {
			gain, ok := inertia[p.Name]
			lift := p.Name == "FanOut"
			ahead, leads := lead[p.Name]
			if !ok && !lift && !leads {
				continue
			}
			key := m.model.Key(p)
			v, ok := pose[key]
			if !ok {
				v = p.Defaults
			}
			next := float64(v[0]) + m.lag*gain
			if lift {
				// Falling lifts the skirt and hair; rising presses them down.
				next += m.lift
			}
			if leads {
				next += float64(m.walkDir) * m.walkW * ahead
			}
			v[0] = float32(max(float64(p.Min[0]), min(float64(p.Max[0]), next)))
			pose[key] = v
		}
	}
	petmotion.Correct(m.model.Actions, pose)
	if m.EnvIK != nil && d.Env != nil {
		m.EnvIK.Step(m.model, step, *d.Env, pose)
	}
	m.model.Anchors.Apply(pose)
	for _, piece := range m.cloth {
		piece.Apply(pose, dt)
	}
	return pose
}

// A directional Session blendshape already moves the eyes. Neutralize
// the corresponding pointer channels on that sample so tracking can own
// one axis while the other continues to follow the cursor.
func reserveGaze(model *inochi.Model, s inochi.Sample, pose inochi.Pose) {
	var x, y bool
	for _, b := range model.Bindings {
		if _, ok := s.Weights[b.Source]; !ok {
			continue
		}
		switch b.Source {
		case "eyeLookInLeft", "eyeLookOutLeft", "eyeLookInRight", "eyeLookOutRight":
			x = true
		case "eyeLookUpLeft", "eyeLookDownLeft", "eyeLookUpRight", "eyeLookDownRight":
			y = true
		}
	}
	if !x && !y {
		return
	}
	for _, p := range model.Parameters {
		key := model.Key(p)
		role := model.DesktopRoles[key]
		if role == "" {
			role = key
		}
		if role == "GazeXY" || x && role == "GazeX" || y && role == "GazeY" {
			if _, ok := pose[key]; !ok {
				pose[key] = p.Defaults
			}
		}
	}
}

func (m *Mixer) Track(t inochi.Timeline) error {
	frames, err := m.model.Poses(t)
	if err != nil {
		return err
	}
	for i, frame := range frames {
		normalized := inochi.Pose{}
		for key, v := range frame {
			p, _ := m.model.Lookup(key)
			if m.roles[p.Name] != "ClothVertex" {
				normalized[m.model.Key(p)] = v
			}
		}
		reserveGaze(m.model, t.Frames[i], normalized)
		frames[i] = normalized
	}
	m.frames, m.fps = frames, float64(t.FPS)
	return nil
}

// The Demo exercises the live Mixer at a fixed rate without opening a window.
func (m *Mixer) Demo(path string) error {
	take, err := m.DemoTimeline()
	if err != nil {
		return err
	}
	return WriteTake(path, take)
}

func (m *Mixer) DemoTimeline() (inochi.Timeline, error) {
	take := inochi.Timeline{FPS: 30}
	for i := range 180 {
		t := float64(i) / 30
		x := .94 * (smooth(t/.54) - 2*smooth((t-1.65)/.7) + smooth((t-2.85)/.62))
		y := -.62 * math.Sin(t*2.2) * (1 - smooth((t-3.1)/.45))
		pose := m.Step(t, 1./30, t-.57, x, y, t >= 3.6 && t < 4.85)
		if err := m.model.Validate(pose); err != nil {
			return inochi.Timeline{}, err
		}
		take.Frames = append(take.Frames, inochi.Sample{Pose: pose})
	}
	return take, nil
}

// Idle renders one complete attention cycle with a stationary pointer.
func (m *Mixer) Idle(path string) error {
	take, err := m.IdleTimeline()
	if err != nil {
		return err
	}
	return WriteTake(path, take)
}

func (m *Mixer) IdleTimeline() (inochi.Timeline, error) {
	take := inochi.Timeline{FPS: 30}
	for i := range 480 {
		pose := m.Step(float64(i)/30, 1./30, -1, 0, 0, false)
		if err := m.model.Validate(pose); err != nil {
			return inochi.Timeline{}, err
		}
		take.Frames = append(take.Frames, inochi.Sample{Pose: pose})
	}
	return take, nil
}
func WriteTake(path string, take inochi.Timeline) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(take)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}
