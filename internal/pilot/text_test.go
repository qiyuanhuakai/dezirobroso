package pilot

import (
	"os"
	"path/filepath"
	"runtime"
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

func TestTextSpecVerticalAndFollowPathAndValidation(t *testing.T) {
	// Vertical layout: height >> width for multi-char text, and multiple columns flow right-to-left.
	vert := &TextSpec{
		Content:  "ABCD",
		X:        120,
		Y:        20,
		Size:     20,
		Font:     FontMono,
		Vertical: true,
	}
	pVert, err := vert.CompilePath()
	if err != nil {
		t.Fatalf("vertical CompilePath failed: %v", err)
	}
	bVert, err := PathBounds(pVert)
	if err != nil {
		t.Fatal(err)
	}
	if bVert.Height <= bVert.Width*2.5 {
		t.Fatalf("expected vertical layout height (%g) >> width (%g)", bVert.Height, bVert.Width)
	}

	// Multi-column vertical text flows right-to-left: adding a 2nd column expands MinX leftward!
	vertTwo := vert.Clone()
	vertTwo.Content = "AB\nCD"
	pVertTwo, err := vertTwo.CompilePath()
	if err != nil {
		t.Fatalf("vertical two-col CompilePath failed: %v", err)
	}
	bVertTwo, _ := PathBounds(pVertTwo)
	if !(bVertTwo.MinX < bVert.MinX-10) {
		t.Fatalf("expected 2nd vertical column to shift leftward: single MinX=%g two-col MinX=%g", bVert.MinX, bVertTwo.MinX)
	}

	// Text-on-path along an upward-curving quadratic Bézier.
	curved := &TextSpec{
		Content:    "ARC TEXT",
		X:          0,
		Y:          0,
		Size:       18,
		Font:       FontSans,
		Align:      TextAlignCenter,
		FollowPath: "M 20 120 Q 120 20 220 120",
	}
	pCurve, err := curved.CompilePath()
	if err != nil {
		t.Fatalf("FollowPath CompilePath failed: %v", err)
	}
	if !strings.HasPrefix(pCurve, "M ") || !strings.HasSuffix(pCurve, " Z") {
		t.Fatal("FollowPath output must be closed M ... Z contours")
	}
	bCurve, err := PathBounds(pCurve)
	if err != nil {
		t.Fatal(err)
	}
	// Curved arc rises well above y=100 near the midpoint.
	if bCurve.MinY >= 95 || bCurve.Width < 50 {
		t.Fatalf("expected curved FollowPath bounds to rise along arc, got %+v", bCurve)
	}

	// Transform updates FollowPath coordinates too.
	curvedCopy := curved.Clone()
	curvedCopy.Transform(50, 30, 1, 1)
	pCurveMoved, err := curvedCopy.CompilePath()
	if err != nil {
		t.Fatal(err)
	}
	bMoved, _ := PathBounds(pCurveMoved)
	if bMoved.MinX < bCurve.MinX+45 || bMoved.MinY < bCurve.MinY+25 {
		t.Fatalf("Transform should translate FollowPath: before=%+v after=%+v", bCurve, bMoved)
	}

	// Unresolved FollowShape must return a clear error when compiling directly.
	unresolved := &TextSpec{Content: "Hi", X: 10, Y: 20, Size: 16, FollowShape: "ribbon"}
	if err := unresolved.Validate(); err != nil {
		t.Fatalf("unresolved FollowShape should pass Validate: %v", err)
	}
	if _, err := unresolved.CompilePath(); err == nil {
		t.Fatal("unresolved FollowShape without FollowPath should fail CompilePath")
	}

	// Invalid FontFile extension & invalid FollowPath rejected by Validate.
	if err := (&TextSpec{Content: "A", X: 0, Y: 0, Size: 12, FontFile: "bad.otf"}).Validate(); err == nil {
		t.Fatal("expected error for unsupported .otf font_file")
	}
	if err := (&TextSpec{Content: "A", X: 0, Y: 0, Size: 12, FollowPath: "BAD"}).Validate(); err == nil {
		t.Fatal("expected error for invalid follow_path")
	}
}

func TestTextSpecLocalTTFAndTTCAndCJKFonts(t *testing.T) {
	// Test local .ttf file loading + sync.Map cache via temp file.
	tmpDir := t.TempDir()
	ttfPath := filepath.Join(tmpDir, "local_test.ttf")
	baseFont, err := loadBuiltinFont(FontSans)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ttfPath, baseFont.data, 0o600); err != nil {
		t.Fatal(err)
	}
	tsTTF := &TextSpec{
		Content:  "LocalTTF",
		X:        10,
		Y:        40,
		Size:     22,
		FontFile: ttfPath,
	}
	pTTF, err := tsTTF.CompilePath()
	if err != nil {
		t.Fatalf("local .ttf CompilePath failed: %v", err)
	}
	// Second compile hits sync.Map cache and produces identical output.
	pTTF2, err := tsTTF.CompilePath()
	if err != nil || pTTF2 != pTTF {
		t.Fatal("cached .ttf CompilePath mismatch")
	}

	// Build a valid synthetic .ttc wrapping the embedded TTF (1 font at offset 16)
	// with table offsets shifted by +16, verifying TTC header parsing works on all OSes.
	raw := baseFont.data
	const hdrLen = 16
	ttc := make([]byte, hdrLen+len(raw))
	copy(ttc[0:4], "ttcf")
	ttc[5] = 1  // majorVersion = 1
	ttc[11] = 1 // numFonts = 1
	ttc[15] = hdrLen
	copy(ttc[hdrLen:], raw)
	// Shift every table offset in the embedded font's table directory by +hdrLen.
	numTables := int(ttc[hdrLen+4])<<8 | int(ttc[hdrLen+5])
	for i := range numTables {
		rec := hdrLen + 12 + i*16
		oldOff := uint32(ttc[rec+8])<<24 | uint32(ttc[rec+9])<<16 | uint32(ttc[rec+10])<<8 | uint32(ttc[rec+11])
		newOff := oldOff + hdrLen
		ttc[rec+8] = byte(newOff >> 24)
		ttc[rec+9] = byte(newOff >> 16)
		ttc[rec+10] = byte(newOff >> 8)
		ttc[rec+11] = byte(newOff)
	}
	ttcPath := filepath.Join(tmpDir, "local_test.ttc")
	if err := os.WriteFile(ttcPath, ttc, 0o600); err != nil {
		t.Fatal(err)
	}
	tsTTC := &TextSpec{
		Content:  "LocalTTC",
		X:        10,
		Y:        40,
		Size:     22,
		FontFile: ttcPath,
	}
	pTTC, err := tsTTC.CompilePath()
	if err != nil {
		t.Fatalf("synthetic .ttc CompilePath failed: %v", err)
	}
	if !strings.HasPrefix(pTTC, "M ") || !strings.HasSuffix(pTTC, " Z") {
		t.Fatal("synthetic .ttc produced invalid path")
	}

	// On Windows, verify real system CJK fonts (cjk-sans & cjk-serif, including .ttc like simsun.ttc/msyh.ttc)
	// render real Chinese & Japanese glyphs both horizontally and vertically!
	if runtime.GOOS == "windows" {
		for _, fontKind := range []string{FontCJKSans, FontCJKSerif} {
			tsCJK := &TextSpec{
				Content:  "漫画効果音\n縦書き",
				X:        160,
				Y:        20,
				Size:     28,
				Font:     fontKind,
				Vertical: true,
			}
			pCJK, err := tsCJK.CompilePath()
			if err != nil {
				t.Fatalf("Windows %s vertical CompilePath failed: %v", fontKind, err)
			}
			mask, err := pathMask(pCJK, 0, 220, 220)
			if err != nil {
				t.Fatalf("Windows %s rasterize failed: %v", fontKind, err)
			}
			var nonZero int
			for i := 0; i < len(mask.Pix); i += 2 {
				if mask.Pix[i] != 0 || mask.Pix[i+1] != 0 {
					nonZero++
				}
			}
			if nonZero < 200 {
				t.Fatalf("Windows %s expected visible CJK glyph pixels, got %d", fontKind, nonZero)
			}
		}
	}
}


func TestTextSpecRichSpansSkewOutlineAndPalette(t *testing.T) {
	ts := &TextSpec{
		X:            20,
		Y:            60,
		Size:         20,
		Font:         FontSans,
		SkewX:        12,
		OutlineColor: "$outline",
		OutlineWidth: 2.5,
		Spans: []TextSpan{
			{Content: "Hello ", Color: "$primary"},
			{Content: "BOOM", Color: "$accent", Size: 32, Font: FontBold, OffsetY: -6, SkewX: 20},
			{Content: "!", Size: 20, Font: FontMono},
		},
	}
	resolved, err := ts.ResolvePalette(map[string]string{
		"outline": "#111111",
		"primary": "#223344",
		"accent":  "#ee2244",
	})
	if err != nil {
		t.Fatalf("ResolvePalette failed: %v", err)
	}
	if resolved.OutlineColor != "#111111" || resolved.Spans[0].Color != "#223344" || resolved.Spans[1].Color != "#ee2244" {
		t.Fatalf("unexpected resolved text palette: %+v", resolved)
	}
	if err := resolved.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	cp := resolved.Clone()
	if !resolved.Equal(cp) {
		t.Fatal("Clone should equal original")
	}
	cp.Spans[1].Size = 40
	if resolved.Equal(cp) {
		t.Fatal("Clone must deep-copy Spans")
	}

	compiled, err := resolved.CompileSpans()
	if err != nil {
		t.Fatalf("CompileSpans failed: %v", err)
	}
	if len(compiled) != 3 {
		t.Fatalf("expected 3 compiled spans, got %d", len(compiled))
	}
	if compiled[0].Color != "#223344" || compiled[1].Color != "#ee2244" || compiled[2].Color != "" {
		t.Fatalf("unexpected compiled span colors: %+v", compiled)
	}

	// Verify continuous baseline advance: span 0 < span 1 < span 2 horizontally,
	// and span 1 is taller & shifted upward due to Size=32 and OffsetY=-6.
	b0, err := PathBounds(compiled[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	b1, err := PathBounds(compiled[1].Path)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := PathBounds(compiled[2].Path)
	if err != nil {
		t.Fatal(err)
	}
	if !(b0.MaxX < b1.MinX+2 && b1.MaxX < b2.MinX+2) {
		t.Fatalf("spans should advance continuously left-to-right: b0=[%g..%g] b1=[%g..%g] b2=[%g..%g]",
			b0.MinX, b0.MaxX, b1.MinX, b1.MaxX, b2.MinX, b2.MaxX)
	}
	if !(b1.Height > b0.Height*1.3 && b1.MinY < b0.MinY-6) {
		t.Fatalf("span 1 expected taller and shifted up: b0=%+v b1=%+v", b0, b1)
	}

	// CompilePath joins all span paths seamlessly for backward compatibility.
	joined, err := resolved.CompilePath()
	if err != nil {
		t.Fatalf("CompilePath failed: %v", err)
	}
	bJoined, err := PathBounds(joined)
	if err != nil {
		t.Fatal(err)
	}
	if bJoined.MinX > b0.MinX+1 || bJoined.MaxX < b2.MaxX-1 {
		t.Fatalf("joined CompilePath bounds should cover all spans: joined=%+v", bJoined)
	}

	// SkewX shifts the top of tall glyphs rightward relative to unskewed glyphs.
	upright := &TextSpec{Content: "I", X: 40, Y: 80, Size: 40, Font: FontSans}
	skewed := upright.Clone()
	skewed.SkewX = 25
	pUp, err := upright.CompilePath()
	if err != nil {
		t.Fatal(err)
	}
	pSk, err := skewed.CompilePath()
	if err != nil {
		t.Fatal(err)
	}
	bUp, _ := PathBounds(pUp)
	bSk, _ := PathBounds(pSk)
	if !(bSk.MaxX > bUp.MaxX+8) {
		t.Fatalf("positive SkewX=25 should slant glyph top rightward: upright MaxX=%g skewed MaxX=%g", bUp.MaxX, bSk.MaxX)
	}

	// Rich spans along a curved path and in vertical mode compile cleanly too.
	onPath := resolved.Clone()
	onPath.FollowPath = "M 10 120 Q 120 20 230 120"
	onPathSpans, err := onPath.CompileSpans()
	if err != nil || len(onPathSpans) != 3 {
		t.Fatalf("rich spans FollowPath failed: len=%d err=%v", len(onPathSpans), err)
	}
	vertRich := resolved.Clone()
	vertRich.Vertical = true
	vertSpans, err := vertRich.CompileSpans()
	if err != nil || len(vertSpans) != 3 {
		t.Fatalf("rich spans Vertical failed: len=%d err=%v", len(vertSpans), err)
	}

	// Validation rejects out-of-range skew, outline_width, or empty span content.
	bad := []*TextSpec{
		{Content: "hi", X: 0, Y: 0, Size: 16, SkewX: 60},
		{Content: "hi", X: 0, Y: 0, Size: 16, OutlineWidth: 40},
		{X: 0, Y: 0, Size: 16, Spans: []TextSpan{{Content: ""}}},
		{X: 0, Y: 0, Size: 16, Spans: []TextSpan{{Content: "a", SkewX: -50}}},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, b)
		}
	}
}
