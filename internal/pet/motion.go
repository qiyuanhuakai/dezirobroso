package pet

import (
	"dezirobroso/internal/inochi"
	"math"
)

// Evaluate the same motion controls against each model's own ranges.
// Unmatched channels retain the defaults encoded by the artist.
type motion struct {
	x, y, blink, pleased, wave, sleep, breath, sway    float64
	eyesX, eyesY, wrist, wink, mouth, bowX, bowY, tilt float64
}

func Clamp(v float64) float64 { return min(1, max(-1, v)) }
func pulse(t, d float64) float64 {
	if t < 0 || t >= d {
		return 0
	}
	return math.Sin(math.Pi * t / d)
}

// breath is a resting breath in [0, 1]: a quick inhale, a slower exhale and a
// short pause at rest, so the chest never snaps back the way a sine does.
func breath(t, period float64) float64 {
	p := math.Mod(t, period) / period
	switch {
	case p < .42:
		return .5 - .5*math.Cos(p/.42*math.Pi)
	case p < .9:
		return .5 + .5*math.Cos((p-.42)/.48*math.Pi)
	}
	return 0
}
func sample(t, elapsed, dx, dy float64, sleep bool) motion {
	v := motion{x: Clamp(dx), y: Clamp(dy), breath: breath(t, 3.8), sway: math.Sin(t*1.74) * .24}
	v.eyesX, v.eyesY = v.x, v.y
	v.blink = max(pulse(math.Mod(t+1.5, 4.1), .19), pulse(math.Mod(t+.6, 6.7), .18))
	v.pleased = pulse(elapsed, 1.2)
	v.wave = pulse(elapsed-.035, 1.15)
	v.wrist = v.wave * math.Sin((elapsed-.12)*math.Pi*4.6)
	v.wink = smooth((elapsed-.2)/.09) * (1 - smooth((elapsed-.52)/.14))
	v.mouth = .68*pulse(elapsed-.12, .34) + .42*pulse(elapsed-.5, .37)
	v.tilt = .31*v.pleased - .07*v.wrist
	v.bowX = .28*v.sway + .55*v.wrist
	v.bowY = .3*v.breath + .6*v.pleased
	if sleep {
		v.sleep = 1
		v.blink = 1
		v.x = 0
		v.y = .24
		v.wave = 0
		v.pleased = 0
		v.wrist, v.wink, v.mouth, v.tilt = 0, 0, 0, .38
		v.eyesX, v.eyesY = 0, 0
		v.breath = .6 * breath(t, 5.2)
		v.sway *= .3
	}
	return v
}
func (v motion) pose(m *inochi.Model) inochi.Pose {
	return v.poseWithRoles(m, nil)
}
func (v motion) poseWithRoles(m *inochi.Model, roles map[string]string) inochi.Pose {
	p := inochi.Pose{}
	for _, a := range m.Parameters {
		var u, second float64
		key := m.Key(a)
		role := roles[key]
		if role == "" {
			role = key
		}
		switch role {
		case "HeadYaw", "Head Yaw", "LookX", "头部左右", "ParamAngleX":
			u = .64 * v.x
		case "HeadPitch", "Head Pitch", "LookY", "头部俯仰", "ParamAngleY":
			u = .40 * v.y
		case "HeadXY":
			if !a.Dual {
				continue
			}
			u, second = .64*v.x, .40*v.y
		case "GazeXY":
			if !a.Dual {
				continue
			}
			u, second = .9*v.eyesX, .8*v.eyesY
		case "BowFollow":
			if !a.Dual {
				continue
			}
			u, second = v.bowX, v.bowY
		case "Wrist":
			u = v.wrist
		case "GazeX", "ParamEyeBallX":
			u = .9 * v.eyesX
		case "GazeY":
			u = .8 * v.eyesY
		case "ParamEyeBallY":
			u = -.8 * v.eyesY
		case "向左看":
			u = max(0, -v.x) * .64
		case "向右看":
			u = max(0, v.x) * .64
		case "向上看":
			u = max(0, -v.y) * .64
		case "向下看":
			u = max(0, v.y) * .64
		case "BlinkLeft", "画面左眼眨眼":
			u = max(v.blink, v.wink)
		case "Blink", "BlinkRight", "画面右眼眨眼":
			u = v.blink
		case "EyeOpenLeft", "ParamEyeLOpen":
			u = -max(v.blink, v.wink)
		case "EyeOpenRight", "ParamEyeROpen":
			u = -v.blink
		case "Smile", "左嘴角上扬", "右嘴角上扬":
			u = v.pleased
		case "张口", "MouthOpen", "ParamMouthOpenY":
			u = v.mouth
		case "Wave", "挥手":
			u = v.wave
		case "左肩抬起", "右肩抬起":
			u = .2 * v.wave
		case "Sleep", "休息":
			u = v.sleep
		case "Breathe", "Breath", "呼吸", "ParamBreath":
			u = (1 + v.breath) * .5
		case "BodyLean", "胸廓侧倾":
			u = v.sway * .29
		case "HeadRoll", "头部侧倾", "ParamAngleZ":
			u = v.sway*.34 + v.tilt
		default:
			continue
		}
		val := a.Defaults
		u = Clamp(u)
		if a.Dual {
			val[1] = mapped(a, 1, second)
		}
		val[0] = mapped(a, 0, u)
		p[key] = val
	}
	return p
}
