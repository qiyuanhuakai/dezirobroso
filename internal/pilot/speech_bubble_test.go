package pilot

import (
	"strings"
	"testing"
)

func TestSpeechBubbleSpecLifecycleValidatePaletteAndTransform(t *testing.T) {
	tx, ty := 190.0, 170.0
	spec := &SpeechBubbleSpec{
		Kind:         BubbleOval,
		X:            40,
		Y:            30,
		Width:        140,
		Height:       80,
		TailX:        &tx,
		TailY:        &ty,
		TailWidth:    18,
		Spikes:       12,
		Padding:      12,
		FillColor:    "$paper",
		OutlineColor: "$ink",
		OutlineWidth: 2.5,
		Seed:         7,
	}
	resolved, err := spec.ResolvePalette(map[string]string{
		"paper": "#ffffff",
		"ink":   "#111111",
	})
	if err != nil {
		t.Fatalf("ResolvePalette failed: %v", err)
	}
	if err := resolved.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	cp := resolved.Clone()
	if !resolved.Equal(cp) {
		t.Fatal("Clone should equal original")
	}
	*cp.TailX = 250
	if resolved.Equal(cp) {
		t.Fatal("Clone must deep-copy TailX/TailY pointers")
	}

	tr, err := resolved.Transform(func(x, y float64) (float64, float64) { return x + 50, y + 40 }, 2.0)
	if err != nil {
		t.Fatalf("Transform failed: %v", err)
	}
	if tr.X != 90 || tr.Y != 70 || *tr.TailX != 240 || *tr.TailY != 210 || tr.TailWidth != 36 {
		t.Fatalf("unexpected transformed speech bubble: %+v tail=(%g,%g)", tr, *tr.TailX, *tr.TailY)
	}

	bad := []*SpeechBubbleSpec{
		{Kind: "square", X: 0, Y: 0, Width: 100, Height: 60},
		{Kind: BubbleOval, X: 0, Y: 0, Width: 100, Height: 0},
		{Kind: BubbleOval, X: 0, Y: 0, Width: 100, Height: 60, TailX: &tx},
		{Kind: BubbleShout, X: 0, Y: 0, Width: 100, Height: 60, Spikes: 2},
		{Kind: BubbleOval, X: 0, Y: 0, Width: 100, Height: 60, OutlineWidth: 100},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}

func TestSpeechBubbleCompilePathAllKindsAndAutoBounds(t *testing.T) {
	tx, ty := 200.0, 185.0
	kinds := []string{
		BubbleOval,
		BubbleRounded,
		BubbleCloud,
		BubbleShout,
		BubbleFlash,
	}

	for _, kind := range kinds {
		spec := &SpeechBubbleSpec{
			Kind:      kind,
			X:         40,
			Y:         30,
			Width:     140,
			Height:    80,
			TailX:     &tx,
			TailY:     &ty,
			TailWidth: 20,
			Seed:      42,
		}
		path, err := spec.CompilePath(nil)
		if err != nil {
			t.Fatalf("kind %s CompilePath failed: %v", kind, err)
		}
		if !strings.HasPrefix(path, "M ") || !strings.HasSuffix(path, " Z") {
			t.Fatalf("kind %s expected closed path, got %q", kind, path)
		}
		// Determinism check.
		again, err := spec.CompilePath(nil)
		if err != nil || again != path {
			t.Fatalf("kind %s CompilePath must be deterministic", kind)
		}

		bounds, err := PathBounds(path)
		if err != nil {
			t.Fatalf("kind %s PathBounds failed: %v", kind, err)
		}
		// Tail reaches toward (200, 185), extending well beyond bubble bottom y=110.
		if bounds.MaxY < 165 || bounds.MaxX < 185 {
			t.Fatalf("kind %s tail should extend bounds toward (200, 185), got %+v", kind, bounds)
		}

		// Cloud bubble emits main cloud + 3 descending thought dots (4 closed contours).
		// Speech bubbles (oval/rounded/shout/flash) smoothly union tail into 1 unified contour.
		zCount := strings.Count(path, " Z")
		if kind == BubbleCloud {
			if zCount != 4 {
				t.Fatalf("cloud bubble expected 4 contours (body + 3 thought dots), got %d", zCount)
			}
		} else {
			if zCount != 1 {
				t.Fatalf("kind %s expected tail unioned into 1 single contour, got %d", kind, zCount)
			}
		}

		// Must rasterize cleanly with visible interior pixels.
		mask, err := pathMask(path, 0, 260, 220)
		if err != nil {
			t.Fatalf("kind %s rasterize failed: %v", kind, err)
		}
		if mask.Alpha16At(110, 70).A == 0 {
			t.Fatalf("kind %s bubble center (110,70) should be filled", kind)
		}
	}

	// AutoBounds sizing when Width == 0 && Height == 0.
	auto := &SpeechBubbleSpec{
		Kind:    BubbleRounded,
		Padding: 15,
	}
	textBox := BoundsInfo{MinX: 60, MinY: 50, MaxX: 140, MaxY: 80, Width: 80, Height: 30}
	autoPath, err := auto.CompilePath(&textBox)
	if err != nil {
		t.Fatalf("autoBounds CompilePath failed: %v", err)
	}
	ab, err := PathBounds(autoPath)
	if err != nil {
		t.Fatal(err)
	}
	if ab.MinX > textBox.MinX-14 || ab.MaxX < textBox.MaxX+14 || ab.MinY > textBox.MinY-14 || ab.MaxY < textBox.MaxY+14 {
		t.Fatalf("autoBounds bubble did not pad around textBox: bubble=%+v text=%+v", ab, textBox)
	}
}
