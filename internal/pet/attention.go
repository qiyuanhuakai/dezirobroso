package pet

import "math"

// Use elapsed simulation time, never wall-clock randomness. With a stationary
// pointer alternate short glances with longer periods of eye contact.
type attention struct{ x, y, still float64 }

func (a *attention) target(x, y, dt float64, busy bool) (float64, float64) {
	if busy || math.Hypot(x-a.x, y-a.y) > .025 {
		*a = attention{x: x, y: y}
		return x, y
	}
	a.still += dt
	t := math.Mod(a.still, 16)
	glance := func(start, hold float64) float64 {
		return smooth((t-start)/.15) * (1 - smooth((t-start-hold)/.32))
	}
	down, side, up := glance(3.2, .93), glance(8.1, .62), glance(13.3, .8)
	strength := down + side + up
	return x*(1-.44*strength) - .17*down + .29*side - .22*up, y*(1-.44*strength) + .34*down - .1*side - .21*up
}
