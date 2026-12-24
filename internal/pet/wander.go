package pet

import (
	"math"
	"math/rand"
)

// Mode is what the pet is doing on its own.
type Mode int

const (
	Still Mode = iota
	Falling
	Walking
	// Climbing is the pet going up or down a screen edge instead of turning
	// round at it.
	Climbing
)

// Platform is a surface the pet can stand on besides the floor: the top edge
// of a window, in the same coordinates as the wander's bounds.
type Platform struct{ Left, Right, Top float64 }

// lift is how far above the feet a surface may rise and still count as the
// one the pet stands on, so a window that moves up carries the pet with it.
const lift = 32

// Wander moves the pet without the pointer: a released pet falls to the
// floor, lands, and strolls along it, turning at the edges. It works in the
// coordinates of the pet frame, not of the layered window that hosts it.
type Wander struct {
	Mode               Mode
	Direction          int // +1 walks right, -1 walks left
	X, Y               float64
	Width, Height      float64
	Left, Right, Floor float64
	VY                 float64 // fall speed in pixels per second
	// Period is the length of the model's walking loop in seconds and Phase
	// the position inside it. Stride is the distance one cycle covers, as a
	// fraction of the pet's height, and Travel the share of it covered by
	// each phase; the walk action declares both, so the feet and the body
	// move together.
	Period, Phase float64
	Stride        float64
	Travel        [][2]float64
	// Float keeps the pet in the air: it never falls and strolls at whatever
	// height the pointer left it.
	Float bool
	// Platforms are the surfaces the host found besides the floor. The pet
	// falls onto the highest one under its middle and walks off its edges.
	Platforms []Platform
	// plat records that the pet rests on a platform rather than the floor, so
	// a window that moves a long way still carries it.
	plat bool
	// BlinkEvery is the average number of seconds of walking between two
	// blinks, and BlinkGap the least time between them. A blink teleports
	// the pet to another place at the same height. A blink is a rare treat:
	// about two minutes of walking apart, never closer than half a minute.
	BlinkEvery, BlinkGap float64
	// Climb lets the pet go up or down a screen edge instead of turning round
	// at it. Top is the highest the pet may climb to and ClimbSpeed the
	// climb rate as a fraction of its height per second.
	Climb      bool
	Top        float64
	ClimbSpeed float64
	// ClimbSide is -1 while it climbs the left edge and 1 the right one, and
	// ClimbUp 1 while it goes up and -1 while it goes down.
	ClimbSide, ClimbUp int
	walked, wait       float64
	blinkWait          float64
	climbLeft          float64
	random             *rand.Rand
}

// NewWander returns a pet that stands still for a few seconds before it
// first sets off on its own.
func NewWander(seed int64) Wander {
	w := Wander{random: rand.New(rand.NewSource(seed)), Period: .7, Stride: .12, BlinkEvery: 120, BlinkGap: 30, ClimbSpeed: .28}
	w.wait = w.pause(3, 6)
	return w
}

func (w *Wander) pause(low, high float64) float64 { return low + (high-low)*w.random.Float64() }

// SetBounds records the area the pet frame may use. Right and Floor are the
// far edges of that area, not the last usable coordinate.
func (w *Wander) SetBounds(left, right, floor float64) {
	w.Left, w.Right, w.Floor = left, right, floor
	w.settle()
}

// Place records where the pointer put the pet.
func (w *Wander) Place(x, y float64) {
	w.X, w.Y = x, y
	w.settle()
}

func (w *Wander) settle() {
	if w.Right-w.Left > w.Width {
		w.X = max(w.Left, min(w.Right-w.Width, w.X))
	}
	if w.Floor > w.Height {
		w.Y = min(w.Floor-w.Height, w.Y)
	}
}

// SetPlatforms records the surfaces the pet may stand on besides the floor.
func (w *Wander) SetPlatforms(list []Platform) { w.Platforms = append(w.Platforms[:0], list...) }

// surface returns the top of the surface under the pet's middle: the highest
// platform at or below the feet, or the floor. A platform that rose into the
// feet by less than lift still counts, so a window moving up lifts the pet
// instead of letting it sink through.
func (w *Wander) surface(x, feet float64) float64 {
	best := w.Floor
	carry := float64(lift)
	if w.plat {
		// A window the pet already stands on may move further than a window
		// that merely opens above it, and the pet rides along.
		carry = w.Height
	}
	for _, p := range w.Platforms {
		if x < p.Left || x > p.Right || p.Top < feet-carry || p.Top >= best {
			continue
		}
		best = p.Top
	}
	return best
}

// Release is the pointer letting go: the pet falls if it is above the floor,
// unless it floats.
func (w *Wander) Release() {
	w.VY = 0
	top := w.surface(w.X+w.Width/2, w.Y+w.Height)
	if !w.Float && w.Y+w.Height < top-1 {
		w.Mode, w.plat = Falling, false
		return
	}
	w.Mode = Still
	w.plat = top != w.Floor
	w.wait = w.pause(1.5, 4)
}

// Interrupt makes the pet stand still for a while, for a tap or a menu
// action that should not be walked away from.
func (w *Wander) Interrupt(seconds float64) {
	if w.Mode == Walking {
		w.Mode = Still
	}
	w.wait = max(w.wait, seconds)
}

// Step advances the pet. It reports the frame in which a fall ends and the
// frame in which the pet blinks somewhere else. A held pet never moves on
// its own, and a model without a walking loop only falls.
func (w *Wander) Step(dt float64, held, canWalk bool) (landed, blinked bool) {
	if held || dt <= 0 {
		return false, false
	}
	switch w.Mode {
	case Falling:
		if w.Float {
			// Falling was switched off in mid-air: hover from here.
			w.Mode, w.VY, w.wait = Still, 0, w.pause(1.5, 4)
			return false, false
		}
		w.VY = min(w.VY+2*w.Height*dt, 3.2*w.Height)
		w.Y += w.VY * dt
		if top := w.surface(w.X+w.Width/2, w.Y+w.Height); w.Y+w.Height >= top {
			w.Y, w.VY, w.Mode = top-w.Height, 0, Still
			w.plat = top != w.Floor
			w.wait = w.pause(1.2, 3.5)
			return true, false
		}
	case Walking:
		// The walk action says how far the body has come by each phase, so
		// the body moves exactly when the animation says it does.
		before := w.travel(w.Phase)
		w.Phase = math.Mod(w.Phase+dt/max(.2, w.Period), 1)
		after := w.travel(w.Phase)
		if after < before {
			after++
		}
		w.X += float64(w.Direction) * (after - before) * w.Stride * w.Height
		w.walked -= dt
		if w.BlinkEvery > 0 {
			w.blinkWait -= dt
			if w.blinkWait <= 0 && w.random.Float64() < dt/w.BlinkEvery {
				w.blinkWait = w.BlinkGap
				if w.teleport() {
					blinked = true
				}
			}
		}
		if w.X <= w.Left {
			w.X = w.Left
			if w.Climb {
				w.startClimb(-1)
			} else {
				w.Direction = 1
			}
		}
		if w.X+w.Width >= w.Right && w.Mode == Walking {
			w.X = w.Right - w.Width
			if w.Climb {
				w.startClimb(1)
			} else {
				w.Direction = -1
			}
		}
		// Walking off the end of a window drops the pet to whatever is
		// below. A floating pet keeps its height instead.
		if !w.Float {
			if top := w.surface(w.X+w.Width/2, w.Y+w.Height); top > w.Y+w.Height+1 {
				w.Mode, w.VY, w.plat = Falling, 0, false
			} else {
				w.Y = top - w.Height
				w.plat = top != w.Floor
			}
		}
		if w.walked <= 0 && w.Mode == Walking {
			w.Mode = Still
			w.wait = w.pause(2, 6)
		}
	case Climbing:
		// The legs keep cycling while the body moves along the edge.
		w.Phase = math.Mod(w.Phase+dt/max(.2, w.Period), 1)
		w.Y -= float64(w.ClimbUp) * w.ClimbSpeed * w.Height * dt
		if w.Y < w.Top {
			w.Y, w.ClimbUp = w.Top, -1
		}
		if w.Y+w.Height > w.Floor {
			w.Y, w.ClimbUp = w.Floor-w.Height, 1
		}
		w.climbLeft -= dt
		if w.climbLeft <= 0 {
			w.Mode = Still
			w.wait = w.pause(1.2, 3)
			// Walk away from the edge it just climbed.
			w.Direction = -w.ClimbSide
		}
	case Still:
		// The window it stood on may have moved or closed.
		if !w.Float {
			top := w.surface(w.X+w.Width/2, w.Y+w.Height)
			if top > w.Y+w.Height+1 {
				w.Mode, w.VY, w.plat = Falling, 0, false
				return false, false
			}
			w.Y = top - w.Height
			w.plat = top != w.Floor
		}
		w.wait -= dt
		if w.wait > 0 {
			return false, false
		}
		if !canWalk || w.Right-w.Left <= w.Width {
			w.wait = w.pause(2, 6)
			return false, false
		}
		w.Mode = Walking
		w.Direction = w.pick()
		w.Phase = 0
		w.walked = w.pause(1.5, 4)
	}
	return false, blinked
}

// startClimb begins a climb on the given edge, going up or down at random.
func (w *Wander) startClimb(side int) {
	w.Mode = Climbing
	w.ClimbSide = side
	w.ClimbUp = 1
	if w.random.Float64() < .5 {
		w.ClimbUp = -1
	}
	w.climbLeft = w.pause(1.5, 3.5)
}

// travel returns the share of a stride covered by a phase of the cycle.
func (w *Wander) travel(phase float64) float64 {
	if len(w.Travel) == 0 {
		return phase
	}
	for i := 1; i < len(w.Travel); i++ {
		a, b := w.Travel[i-1], w.Travel[i]
		if phase <= b[0] {
			return a[1] + (b[1]-a[1])*(phase-a[0])/(b[0]-a[0])
		}
	}
	return 1
}

// Blink teleports the pet on demand, for a menu command or a showcase.
// It reports whether there was room to do so.
func (w *Wander) Blink() bool { return w.teleport() }

// teleport moves the pet to another place at the same height, far enough
// to read as a blink. It reports whether it found room to do so.
func (w *Wander) teleport() bool {
	span := w.Right - w.Width - w.Left
	if span < 2*w.Width {
		return false
	}
	for range 12 {
		x := w.Left + w.random.Float64()*span
		if math.Abs(x-w.X) >= 1.5*w.Width {
			w.X = x
			return true
		}
	}
	return false
}

// pick walks away from a nearby edge and otherwise chooses at random.
func (w *Wander) pick() int {
	nearLeft := w.X-w.Left < w.Width
	nearRight := w.Right-w.Width-w.X < w.Width
	// A pet that may climb sometimes walks into the edge instead of turning
	// away from it.
	if w.Climb {
		if nearLeft && w.random.Float64() < .25 {
			return -1
		}
		if nearRight && w.random.Float64() < .25 {
			return 1
		}
	}
	if nearLeft {
		return 1
	}
	if nearRight {
		return -1
	}
	if w.random.Intn(2) == 0 {
		return -1
	}
	return 1
}
