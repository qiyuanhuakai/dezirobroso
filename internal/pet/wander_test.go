package pet

import (
	"math"
	"testing"
)

func placed(seed int64) Wander {
	w := NewWander(seed)
	w.Width, w.Height = 324, 360
	w.SetBounds(0, 1920, 1040)
	w.Place(800, 200)
	return w
}

func walk(w *Wander) bool {
	for range 900 {
		_, _ = w.Step(1./30, false, true)
		if w.Mode == Walking {
			return true
		}
	}
	return false
}

func TestWanderFallsAndLands(t *testing.T) {
	w := placed(1)
	w.Release()
	if w.Mode != Falling {
		t.Fatal("a pet released in the air must fall", w.Mode)
	}
	landed := 0
	for range 240 {
		if hit, _ := w.Step(1./30, false, true); hit {
			landed++
		}
		if w.Mode != Falling {
			break
		}
	}
	if landed != 1 || w.Mode == Falling || w.Y+w.Height != w.Floor {
		t.Fatal("fall", landed, w.Mode, w.Y)
	}
	// A pet released on the floor does not fall.
	w = placed(2)
	w.Place(800, 1040-360)
	w.Release()
	if w.Mode != Still {
		t.Fatal("a pet released on the floor stays", w.Mode)
	}
	// A held pet never moves on its own.
	x, y, mode := w.X, w.Y, w.Mode
	for range 120 {
		_, _ = w.Step(1./30, true, true)
	}
	if w.X != x || w.Y != y || w.Mode != mode {
		t.Fatal("held pet moved", w)
	}
}

func TestWanderStrollsInsideBounds(t *testing.T) {
	for seed := int64(1); seed <= 20; seed++ {
		w := placed(seed)
		w.Place(0, 1040-360)
		w.Release()
		walked, turned := false, false
		last := w.Direction
		for i := range 3600 {
			_, _ = w.Step(1./30, false, true)
			if w.X < w.Left || w.X+w.Width > w.Right || w.Y+w.Height > w.Floor {
				t.Fatal("left the work area", seed, i, w.X, w.Y)
			}
			if w.Mode == Walking {
				walked = true
				if w.Direction != last {
					turned = true
				}
				last = w.Direction
			}
		}
		if !walked {
			t.Fatal("pet never walked", seed)
		}
		if !turned {
			t.Fatal("pet never reached an edge", seed)
		}
	}
}

// The body moves as far as the walk action's travel curve says it does.
func TestWanderTravel(t *testing.T) {
	w := placed(6)
	w.Place(300, 1040-360)
	w.Release()
	if !walk(&w) {
		t.Fatal("pet never started to walk")
	}
	w.Stride = .08
	w.Travel = [][2]float64{{0, 0}, {.5, .3}, {1, 1}}
	period := max(.2, w.Period)
	start, first, second := w.X, 0., 0.
	for range 720 {
		before, phase := w.X, w.Phase
		_, _ = w.Step(1./240, false, true)
		if phase < .5 {
			first += w.X - before
		} else {
			second += w.X - before
		}
	}
	moved := w.X - start
	cycles := 3 / period
	if math.Abs(moved/cycles-w.Stride*w.Height) > .05*w.Stride*w.Height {
		t.Fatal("stride per cycle", moved/cycles, w.Stride*w.Height)
	}
	if share := first / (first + second); share < .25 || share > .35 {
		t.Fatal("a sidestep creeps then catches up", share)
	}
	// Without a curve the pet drifts at a constant speed.
	w = placed(7)
	w.Place(300, 1040-360)
	w.Release()
	if !walk(&w) {
		t.Fatal("pet never started to walk")
	}
	w.Stride, w.Travel = .12, nil
	slow, fast := 1e9, 0.
	for range 240 {
		before := w.X
		_, _ = w.Step(1./240, false, true)
		speed := (w.X - before) * 240 / (w.Stride * w.Height) * period
		slow, fast = min(slow, speed), max(fast, speed)
	}
	if fast-slow > .05 {
		t.Fatal("a walk without a travel curve is steady", slow, fast)
	}
}

func TestWanderFloats(t *testing.T) {
	w := placed(4)
	w.Float = true
	w.Release()
	if w.Mode != Still {
		t.Fatal("a floating pet must not fall", w.Mode)
	}
	walked := false
	for range 1800 {
		_, _ = w.Step(1./30, false, true)
		if w.Y != 200 || w.X < w.Left || w.X+w.Width > w.Right {
			t.Fatal("a floating pet must keep its height", w.X, w.Y)
		}
		walked = walked || w.Mode == Walking
	}
	if !walked {
		t.Fatal("a floating pet may still stroll")
	}
	// Switching falling off in mid-air stops the fall where it is.
	w = placed(5)
	w.Release()
	for range 10 {
		_, _ = w.Step(1./30, false, true)
	}
	w.Float = true
	height := w.Y
	_, _ = w.Step(1./30, false, true)
	if w.Mode != Still || w.Y != height {
		t.Fatal("fall must stop when floating is switched on", w.Mode, w.Y, height)
	}
}

// A blink teleports the pet sideways and never changes its height.
func TestWanderBlinks(t *testing.T) {
	w := placed(8)
	w.Place(400, 1040-360)
	w.Release()
	if !walk(&w) {
		t.Fatal("pet never started to walk")
	}
	w.BlinkEvery, w.BlinkGap = .5, 2
	blinks, last := 0, w.X
	steps := 0
	for range 3600 {
		before, y := w.X, w.Y
		_, blinked := w.Step(1./120, false, true)
		steps++
		if !blinked {
			continue
		}
		blinks++
		if w.Y != y || math.Abs(w.X-before) < 1.5*w.Width {
			t.Fatal("a blink must jump sideways at the same height", w.X-before, w.Y-y)
		}
		if w.X < w.Left || w.X+w.Width > w.Right {
			t.Fatal("a blink left the work area", w.X)
		}
		last = w.X
	}
	if blinks == 0 {
		t.Fatal("pet never blinked")
	}
	if blinks > 30/2+1 {
		t.Fatal("blinks came faster than the gap allows", blinks)
	}
	_ = last
	// A held pet never blinks.
	w = placed(9)
	w.Place(400, 1040-360)
	w.Release()
	if !walk(&w) {
		t.Fatal("pet never started to walk")
	}
	w.BlinkEvery = .01
	for range 600 {
		if _, blinked := w.Step(1./120, true, true); blinked {
			t.Fatal("a held pet must not blink")
		}
	}
}

func TestWanderRespectsItsModel(t *testing.T) {
	w := placed(3)
	w.Place(400, 1040-360)
	w.Release()
	for range 1200 {
		_, _ = w.Step(1./30, false, false)
		if w.Mode == Walking {
			t.Fatal("a model without a walking loop must not walk")
		}
	}
	w.Interrupt(5)
	for range 60 {
		_, _ = w.Step(1./30, false, true)
		if w.Mode == Walking {
			t.Fatal("an interrupted pet must stand still")
		}
	}
}

// A window top is a surface: the pet lands on it, walks off its end, and
// rides a window that moves up.
func TestWanderPlatforms(t *testing.T) {
	w := placed(3)
	w.Place(900, 300)
	w.SetPlatforms([]Platform{{Left: 800, Right: 1200, Top: 700}})
	w.Release()
	if w.Mode != Falling {
		t.Fatal("a pet released above a window must fall", w.Mode)
	}
	landed := false
	for range 240 {
		hit, _ := w.Step(1./30, false, true)
		landed = landed || hit
		if w.Mode != Falling {
			break
		}
	}
	if !landed || w.Y+w.Height != 700 {
		t.Fatal("the pet must land on the window top", landed, w.Y+w.Height)
	}
	// Walking past the end of the window drops it to the floor.
	w.Mode, w.Direction, w.Phase, w.walked = Walking, 1, 0, 5
	for range 600 {
		_, _ = w.Step(1./30, false, true)
		if w.Mode == Falling {
			break
		}
	}
	if w.Mode != Falling || w.X+w.Width/2 < 1200 {
		t.Fatal("the pet must fall off the end of the window", w.Mode, w.X)
	}
	for range 240 {
		if hit, _ := w.Step(1./30, false, true); hit {
			break
		}
	}
	if w.Y+w.Height != w.Floor {
		t.Fatal("the pet must end on the floor", w.Y+w.Height, w.Floor)
	}
	// A window that rises carries the pet standing on it.
	w = placed(4)
	w.Place(900, 700-w.Height)
	w.SetPlatforms([]Platform{{Left: 800, Right: 1200, Top: 700}})
	w.Release()
	if w.Mode != Still {
		t.Fatal("a pet released on a window top stays", w.Mode)
	}
	w.SetPlatforms([]Platform{{Left: 800, Right: 1200, Top: 650}})
	_, _ = w.Step(1./30, false, true)
	if w.Y+w.Height != 650 {
		t.Fatal("a rising window must lift the pet", w.Y+w.Height)
	}
	// A window that closes drops it.
	w.SetPlatforms(nil)
	_, _ = w.Step(1./30, false, true)
	if w.Mode != Falling {
		t.Fatal("a pet whose window closed must fall", w.Mode)
	}
}
