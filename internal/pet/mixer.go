package pet

import (
	"encoding/json"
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
	hit                              string
	Live, Camera                     *Receiver
	idle                             attention
	frames                           []inochi.Pose
	fps                              float64
	model                            *inochi.Model
	roles                            map[string]string
	cloth                            []*inochi.ClothPlayer
	headX, headY, eyesX, eyesY, rest float64
}

func NewMixer(model *inochi.Model, roles map[string]string) (Mixer, error) {
	cloth, err := model.ClothPlayers(roles)
	return Mixer{model: model, roles: roles, cloth: cloth}, err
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

// Faster eyes lead the head. Rest fades out pointer and greeting inputs.
// Both eyelids share spontaneous blinks, only one receives a greeting wink.
func (m *Mixer) Step(t, dt, tap, x, y float64, sleep bool) inochi.Pose {
	d := min(.1, dt)
	if sleep {
		m.rest = min(1, m.rest+d/.52)
	} else {
		m.rest = max(0, m.rest-d/.34)
	}
	r := smooth(m.rest)
	follow := func(current, target, rate float64) float64 { return current + (target-current)*(1-math.Exp(-d*rate)) }
	x, y = m.idle.target(x, y, d, sleep || dt > .25 || (tap >= 0 && tap < 1.5))
	m.eyesX = follow(m.eyesX, x, 22)
	m.eyesY = follow(m.eyesY, y, 22)
	m.headX = follow(m.headX, x, 5)
	m.headY = follow(m.headY, y, 5)
	baseTap := tap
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
	petmotion.ApplyHit(m.model.Actions, pose, t, tap, r, m.hit)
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
	petmotion.Correct(m.model.Actions, pose)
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
