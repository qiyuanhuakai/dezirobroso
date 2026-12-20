package pilot

import (
	"strings"
	"testing"
)

func TestTextSpecValidateAndLifecycle(t *testing.T) {
	ts := &TextSpec{
		Content:       "Hello World",
		X:             50,
		Y:             80,
		Size:          24,
		Align:         TextAlignCenter,
		LineHeight:    1.3,
		LetterSpacing: 1.5,
		Font:          FontSans,
		MaxWidth:      200,
	}
	if err := ts.Validate(); err != nil {
		t.Fatalf("validate failed: %v", err)
	}
	cp := ts.Clone()
	if !ts.Equal(cp) {
		t.Fatal("clone should equal original")
	}
	cp.Transform(10, 20, 2, 2)
	if cp.X != 110 || cp.Y != 180 || cp.Size != 48 || cp.LetterSpacing != 3 || cp.MaxWidth != 400 {
		t.Fatalf("unexpected transformed text spec: %+v", cp)
	}
	if ts.Equal(cp) {
		t.Fatal("transforming clone should not mutate original")
	}

	bad := []*TextSpec{
		{Content: "", X: 0, Y: 0, Size: 12},
		{Content: strings.Repeat("a", MaxTextLength+1), X: 0, Y: 0, Size: 12},
		{Content: "hi", X: 0, Y: 0, Size: 0},
		{Content: "hi", X: 0, Y: 0, Size: 12, Align: "justify"},
		{Content: "hi", X: 0, Y: 0, Size: 12, Font: "comic"},
		{Content: "hi", X: 0, Y: 0, Size: 12, LineHeight: -1},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}

func TestTextSpecCompilePathAllFontsAndWrap(t *testing.T) {
	for _, font := range []string{FontSans, FontBold, FontMono} {
		ts := &TextSpec{
			Content: "Dezirobroso 123",
			X:       20,
			Y:       60,
			Size:    28,
			Font:    font,
		}
		path, err := ts.CompilePath()
		if err != nil {
			t.Fatalf("font %s CompilePath failed: %v", font, err)
		}
		if !strings.HasPrefix(path, "M ") || !strings.HasSuffix(path, " Z") {
			t.Fatalf("font %s expected closed path M ... Z", font)
		}
		// Must parse cleanly and rasterize with non-zero coverage.
		mask, err := pathMask(path, 0, 320, 100)
		if err != nil {
			t.Fatalf("font %s rasterize failed: %v", font, err)
		}
		var nonZero int
		for i := 0; i < len(mask.Pix); i += 2 {
			if mask.Pix[i] != 0 || mask.Pix[i+1] != 0 {
				nonZero++
			}
		}
		if nonZero < 50 {
			t.Fatalf("font %s expected visible glyph pixels, got %d", font, nonZero)
		}
	}

	// Alignment check: left starts at X, right ends at X, center straddles X.
	base := TextSpec{Content: "AB", X: 100, Y: 50, Size: 24, Font: FontMono}
	left := base
	left.Align = TextAlignLeft
	center := base
	center.Align = TextAlignCenter
	right := base
	right.Align = TextAlignRight

	pL, err := left.CompilePath()
	if err != nil {
		t.Fatal(err)
	}
	pC, err := center.CompilePath()
	if err != nil {
		t.Fatal(err)
	}
	pR, err := right.CompilePath()
	if err != nil {
		t.Fatal(err)
	}
	bL, _ := PathBounds(pL)
	bC, _ := PathBounds(pC)
	bR, _ := PathBounds(pR)
	if !(bR.MinX < bC.MinX && bC.MinX < bL.MinX) {
		t.Fatalf("alignment order unexpected: left=%g center=%g right=%g", bL.MinX, bC.MinX, bR.MinX)
	}

	// Multi-line wrapping increases vertical height significantly.
	single := TextSpec{Content: "one two three four", X: 10, Y: 40, Size: 20, Font: FontSans}
	wrapped := single
	wrapped.MaxWidth = 80
	pSingle, err := single.CompilePath()
	if err != nil {
		t.Fatal(err)
	}
	pWrap, err := wrapped.CompilePath()
	if err != nil {
		t.Fatal(err)
	}
	bSingle, _ := PathBounds(pSingle)
	bWrap, _ := PathBounds(pWrap)
	if bWrap.Height <= bSingle.Height*1.5 {
		t.Fatalf("expected wrapped height (%g) > 1.5x single line (%g)", bWrap.Height, bSingle.Height)
	}

	// Letter spacing increases width.
	spaced := single
	spaced.LetterSpacing = 8
	pSpaced, err := spaced.CompilePath()
	if err != nil {
		t.Fatal(err)
	}
	bSpaced, _ := PathBounds(pSpaced)
	if bSpaced.Width <= bSingle.Width {
		t.Fatalf("expected spaced width (%g) > base width (%g)", bSpaced.Width, bSingle.Width)
	}

	// Determinism check.
	pAgain, err := single.CompilePath()
	if err != nil || pAgain != pSingle {
		t.Fatal("CompilePath must be deterministic")
	}
}
