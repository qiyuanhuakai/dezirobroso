package pilot

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
)

const (
	TextAlignLeft   = "left"
	TextAlignCenter = "center"
	TextAlignRight  = "right"

	FontSans     = "sans"
	FontBold     = "bold"
	FontMono     = "mono"
	FontCJKSans  = "cjk-sans"
	FontCJKSerif = "cjk-serif"

	MaxTextLength       = 1024
	maxTextSkewDeg      = 45.0
	maxTextOutlineWidth = 32.0
)

// TextSpan defines a styled inline run within a TextSpec sharing a continuous baseline.
type TextSpan struct {
	Content  string  `json:"content"`
	Color    string  `json:"color,omitempty"`
	Size     float64 `json:"size_px,omitempty"`
	Font     string  `json:"font,omitempty"`
	FontFile string  `json:"font_file,omitempty"`
	OffsetY  float64 `json:"offset_y_px,omitempty"`
	SkewX    float64 `json:"skew_x_deg,omitempty"`
}

// CompiledTextSpan holds the compiled closed vector contours and optional override fill color
// for a single styled text span (empty Color inherits the parent mark's color).
type CompiledTextSpan struct {
	Path  string
	Color string
}

// TextSpec defines deterministic vector text rendered directly into closed Bézier contours.
type TextSpec struct {
	Content       string     `json:"content"`
	Spans         []TextSpan `json:"spans,omitempty"`
	X             float64    `json:"x"`
	Y             float64    `json:"y"`
	Size          float64    `json:"size_px"`
	Align         string     `json:"align,omitempty"`
	LineHeight    float64    `json:"line_height,omitempty"`
	LetterSpacing float64    `json:"letter_spacing_px,omitempty"`
	Font          string     `json:"font,omitempty"`
	MaxWidth      float64    `json:"max_width_px,omitempty"`
	FontFile      string     `json:"font_file,omitempty"`
	Vertical      bool       `json:"vertical,omitempty"`
	FollowPath    string     `json:"follow_path,omitempty"`
	FollowShape   string     `json:"follow_shape,omitempty"`
	SkewX         float64    `json:"skew_x_deg,omitempty"`
	OutlineColor  string     `json:"outline_color,omitempty"`
	OutlineWidth  float32    `json:"outline_width_px,omitempty"`
}

// Clone returns a deep copy of TextSpec.
func (t *TextSpec) Clone() *TextSpec {
	if t == nil {
		return nil
	}
	cp := *t
	if t.Spans != nil {
		cp.Spans = slices.Clone(t.Spans)
	}
	return &cp
}

// Equal reports whether two TextSpec values are identical.
func (t *TextSpec) Equal(other *TextSpec) bool {
	if t == nil || other == nil {
		return t == other
	}
	return t.Content == other.Content &&
		slices.Equal(t.Spans, other.Spans) &&
		t.X == other.X &&
		t.Y == other.Y &&
		t.Size == other.Size &&
		t.Align == other.Align &&
		t.LineHeight == other.LineHeight &&
		t.LetterSpacing == other.LetterSpacing &&
		t.Font == other.Font &&
		t.MaxWidth == other.MaxWidth &&
		t.FontFile == other.FontFile &&
		t.Vertical == other.Vertical &&
		t.FollowPath == other.FollowPath &&
		t.FollowShape == other.FollowShape &&
		t.SkewX == other.SkewX &&
		t.OutlineColor == other.OutlineColor &&
		t.OutlineWidth == other.OutlineWidth
}

// Validate checks content/spans length, font, alignment, size, coordinates, skew, outline, and spacing fields.
func (t *TextSpec) Validate() error {
	if t == nil {
		return nil
	}
	if len(t.Spans) == 0 {
		if t.Content == "" {
			return fmt.Errorf("text content must not be empty")
		}
		if utf8.RuneCountInString(t.Content) > MaxTextLength {
			return fmt.Errorf("text content exceeds max length %d", MaxTextLength)
		}
	} else {
		totalRunes := 0
		for i, sp := range t.Spans {
			if sp.Content == "" {
				return fmt.Errorf("text span[%d] content must not be empty", i)
			}
			totalRunes += utf8.RuneCountInString(sp.Content)
			if sp.Color != "" {
				if _, err := parseColor(sp.Color); err != nil {
					return fmt.Errorf("text span[%d] color: %w", i, err)
				}
			}
			if math.IsNaN(sp.Size) || math.IsInf(sp.Size, 0) || (sp.Size != 0 && (sp.Size <= 0 || sp.Size > 1024)) {
				return fmt.Errorf("text span[%d] size_px must be 0 or in (0, 1024]", i)
			}
			switch sp.Font {
			case "", FontSans, FontBold, FontMono, FontCJKSans, FontCJKSerif:
			default:
				return fmt.Errorf("unsupported text span[%d] font %q", i, sp.Font)
			}
			if sp.FontFile != "" {
				if len(sp.FontFile) > 1024 || strings.ContainsRune(sp.FontFile, 0) {
					return fmt.Errorf("invalid text span[%d] font_file path", i)
				}
				ext := strings.ToLower(filepath.Ext(sp.FontFile))
				if ext != ".ttf" && ext != ".ttc" {
					return fmt.Errorf("text span[%d] font_file must be a .ttf or .ttc file, got %q", i, ext)
				}
			}
			if math.IsNaN(sp.OffsetY) || math.IsInf(sp.OffsetY, 0) || math.Abs(sp.OffsetY) > 1024 {
				return fmt.Errorf("text span[%d] offset_y_px must be in [-1024, 1024]", i)
			}
			if math.IsNaN(sp.SkewX) || math.IsInf(sp.SkewX, 0) || math.Abs(sp.SkewX) > maxTextSkewDeg {
				return fmt.Errorf("text span[%d] skew_x_deg must be in [-%g, %g]", i, maxTextSkewDeg, maxTextSkewDeg)
			}
		}
		if totalRunes > MaxTextLength {
			return fmt.Errorf("text spans total length exceeds max length %d", MaxTextLength)
		}
	}
	if !finiteCoord(t.X) || !finiteCoord(t.Y) {
		return fmt.Errorf("text coordinates out of range")
	}
	if math.IsNaN(t.Size) || math.IsInf(t.Size, 0) || t.Size <= 0 || t.Size > 1024 {
		return fmt.Errorf("text size_px must be in (0, 1024]")
	}
	switch t.Align {
	case "", TextAlignLeft, TextAlignCenter, TextAlignRight:
	default:
		return fmt.Errorf("unsupported text align %q", t.Align)
	}
	switch t.Font {
	case "", FontSans, FontBold, FontMono, FontCJKSans, FontCJKSerif:
	default:
		return fmt.Errorf("unsupported text font %q", t.Font)
	}
	if t.FontFile != "" {
		if len(t.FontFile) > 1024 || strings.ContainsRune(t.FontFile, 0) {
			return fmt.Errorf("invalid text font_file path")
		}
		ext := strings.ToLower(filepath.Ext(t.FontFile))
		if ext != ".ttf" && ext != ".ttc" {
			return fmt.Errorf("text font_file must be a .ttf or .ttc file, got %q", ext)
		}
	}
	if t.FollowPath != "" {
		if _, err := parseContours(t.FollowPath, true); err != nil {
			return fmt.Errorf("invalid text follow_path: %w", err)
		}
	}
	if len(t.FollowShape) > 128 {
		return fmt.Errorf("text follow_shape exceeds 128 characters")
	}
	if math.IsNaN(t.LineHeight) || math.IsInf(t.LineHeight, 0) || t.LineHeight < 0 || t.LineHeight > 10 {
		return fmt.Errorf("text line_height must be in [0, 10]")
	}
	if math.IsNaN(t.LetterSpacing) || math.IsInf(t.LetterSpacing, 0) || math.Abs(t.LetterSpacing) > 256 {
		return fmt.Errorf("text letter_spacing_px must be in [-256, 256]")
	}
	if math.IsNaN(t.MaxWidth) || math.IsInf(t.MaxWidth, 0) || t.MaxWidth < 0 || t.MaxWidth > PathCoordinateLimit {
		return fmt.Errorf("text max_width_px must be in [0, %d]", PathCoordinateLimit)
	}
	if math.IsNaN(t.SkewX) || math.IsInf(t.SkewX, 0) || math.Abs(t.SkewX) > maxTextSkewDeg {
		return fmt.Errorf("text skew_x_deg must be in [-%g, %g]", maxTextSkewDeg, maxTextSkewDeg)
	}
	if t.OutlineColor != "" {
		if _, err := parseColor(t.OutlineColor); err != nil {
			return fmt.Errorf("text outline_color: %w", err)
		}
	}
	if math.IsNaN(float64(t.OutlineWidth)) || math.IsInf(float64(t.OutlineWidth), 0) || t.OutlineWidth < 0 || t.OutlineWidth > maxTextOutlineWidth {
		return fmt.Errorf("text outline_width_px must be in [0, %g]", maxTextOutlineWidth)
	}
	return nil
}

// ResolvePalette returns a cloned TextSpec with "$token" outline_color and per-span colors resolved.
func (t *TextSpec) ResolvePalette(palette map[string]string) (*TextSpec, error) {
	if t == nil {
		return nil, nil
	}
	out := t.Clone()
	if out.OutlineColor != "" {
		resolved, err := resolvePaletteColor(palette, out.OutlineColor)
		if err != nil {
			return nil, fmt.Errorf("text outline_color: %w", err)
		}
		out.OutlineColor = resolved
	}
	for i := range out.Spans {
		if out.Spans[i].Color != "" {
			resolved, err := resolvePaletteColor(palette, out.Spans[i].Color)
			if err != nil {
				return nil, fmt.Errorf("text span[%d] color: %w", i, err)
			}
			out.Spans[i].Color = resolved
		}
	}
	return out, nil
}

// Transform translates and scales TextSpec in place (if non-nil).
func (t *TextSpec) Transform(dx, dy, sx, sy float64) {
	if t == nil {
		return
	}
	t.X = t.X*sx + dx
	t.Y = t.Y*sy + dy
	if sy != 0 {
		absY := math.Abs(sy)
		t.Size *= absY
		for i := range t.Spans {
			if t.Spans[i].Size > 0 {
				t.Spans[i].Size *= absY
			}
			if t.Spans[i].OffsetY != 0 {
				t.Spans[i].OffsetY *= absY
			}
		}
	}
	if sx != 0 {
		t.LetterSpacing *= math.Abs(sx)
		if t.MaxWidth > 0 {
			t.MaxWidth *= math.Abs(sx)
		}
	}
	if t.OutlineWidth > 0 && (sx != 0 || sy != 0) {
		avgScale := 0.5 * (math.Abs(sx) + math.Abs(sy))
		if avgScale > 0 {
			t.OutlineWidth = float32(dryClampFloat(float64(t.OutlineWidth)*avgScale, 0.25, maxTextOutlineWidth))
		}
	}
	if t.FollowPath != "" {
		if transformed, err := mapPathPoints(t.FollowPath, "transformed", func(p PathPoint) (float64, float64) {
			return float64(p.X)*sx + dx, float64(p.Y)*sy + dy
		}); err == nil {
			t.FollowPath = transformed
		}
	}
}

// Minimal pure-Go TrueType outline parser for embedded gofont TTF data.
// Avoids golang.org/x/image/font/sfnt so no extra go.mod/go.sum dependencies are needed.

type ttfTable struct {
	offset uint32
	length uint32
}

type ttfFont struct {
	data             []byte
	unitsPerEm       float64
	ascender         float64
	descender        float64
	indexToLocFormat int16
	numGlyphs        int
	numHMetrics      int
	hmtxOffset       uint32
	locaOffset       uint32
	glyfOffset       uint32
	cmapOffset       uint32
	cmapFormat       uint16
	cmap4Offset      uint32
	cmap12Offset     uint32
}

type ttfPoint struct {
	x, y    float64
	onCurve bool
}

type ttfAffine struct {
	a, b, c, d, e, f float64
}

func (m ttfAffine) apply(x, y float64) (float64, float64) {
	return m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f
}

func (m ttfAffine) mul(n ttfAffine) ttfAffine {
	return ttfAffine{
		a: m.a*n.a + m.c*n.b,
		b: m.b*n.a + m.d*n.b,
		c: m.a*n.c + m.c*n.d,
		d: m.b*n.c + m.d*n.d,
		e: m.a*n.e + m.c*n.f + m.e,
		f: m.b*n.e + m.d*n.f + m.f,
	}
}

var (
	fontSansOnce sync.Once
	fontSansData *ttfFont
	fontSansErr  error

	fontBoldOnce sync.Once
	fontBoldData *ttfFont
	fontBoldErr  error

	fontMonoOnce sync.Once
	fontMonoData *ttfFont
	fontMonoErr  error

	fontFileCache sync.Map // map[string]*ttfFont
)

func loadFontForSpec(t *TextSpec) (*ttfFont, error) {
	if t.FontFile != "" {
		return loadFontFile(t.FontFile)
	}
	return loadBuiltinFont(t.Font)
}

func loadFontFile(path string) (*ttfFont, error) {
	clean := filepath.Clean(path)
	if v, ok := fontFileCache.Load(clean); ok {
		return v.(*ttfFont), nil
	}
	data, err := os.ReadFile(clean)
	if err != nil {
		return nil, fmt.Errorf("read font file %q: %w", clean, err)
	}
	f, err := parseTTFFont(data)
	if err != nil {
		return nil, fmt.Errorf("parse font file %q: %w", clean, err)
	}
	actual, _ := fontFileCache.LoadOrStore(clean, f)
	return actual.(*ttfFont), nil
}

func cjkFontCandidates(kind string) ([]string, []string) {
	switch runtime.GOOS {
	case "windows":
		dirs := []string{`C:\Windows\Fonts`}
		if localApp := os.Getenv("LOCALAPPDATA"); localApp != "" {
			dirs = append(dirs, filepath.Join(localApp, "Microsoft", "Windows", "Fonts"))
		}
		if kind == FontCJKSerif {
			return dirs, []string{
				"simsun.ttc", "simkai.ttf", "NotoSerifSC-VF.ttf", "mingliub.ttc", "simfang.ttf", "yumin.ttf",
			}
		}
		return dirs, []string{
			"simhei.ttf", "Deng.ttf", "msyh.ttc", "NotoSansSC-VF.ttf", "YuGothR.ttc", "malgun.ttf", "meiryo.ttc",
		}
	case "darwin":
		dirs := []string{"/System/Library/Fonts", "/System/Library/Fonts/Supplemental", "/Library/Fonts"}
		if kind == FontCJKSerif {
			return dirs, []string{"Songti.ttc", "STSong.ttf", "Hiragino Mincho ProN.ttc"}
		}
		return dirs, []string{"PingFang.ttc", "STHeiti Light.ttc", "Hiragino Sans GB.ttc", "NotoSansCJK-Regular.ttc"}
	default:
		dirs := []string{"/usr/share/fonts", "/usr/local/share/fonts"}
		if kind == FontCJKSerif {
			return dirs, []string{
				"opentype/noto/NotoSerifCJK-Regular.ttc",
				"truetype/noto/NotoSerifCJK-Regular.ttc",
				"truetype/arphic/uming.ttc",
			}
		}
		return dirs, []string{
			"opentype/noto/NotoSansCJK-Regular.ttc",
			"truetype/noto/NotoSansCJK-Regular.ttc",
			"truetype/wqy/wqy-zenhei.ttc",
			"truetype/droid/DroidSansFallbackFull.ttf",
		}
	}
}

func resolveCJKFont(kind string) (*ttfFont, error) {
	cacheKey := "builtin:" + kind
	if v, ok := fontFileCache.Load(cacheKey); ok {
		return v.(*ttfFont), nil
	}
	dirs, names := cjkFontCandidates(kind)
	var lastErr error
	for _, dir := range dirs {
		for _, name := range names {
			full := filepath.Join(dir, name)
			info, err := os.Stat(full)
			if err != nil || info.IsDir() {
				continue
			}
			f, err := loadFontFile(full)
			if err == nil {
				actual, _ := fontFileCache.LoadOrStore(cacheKey, f)
				return actual.(*ttfFont), nil
			}
			lastErr = err
		}
	}
	if lastErr != nil {
		return nil, fmt.Errorf("no usable system font found for %q (last error: %v); specify font_file", kind, lastErr)
	}
	return nil, fmt.Errorf("no system CJK font found for %q; specify font_file pointing to a local .ttf or .ttc", kind)
}

func loadBuiltinFont(name string) (*ttfFont, error) {
	switch name {
	case "", FontSans:
		fontSansOnce.Do(func() { fontSansData, fontSansErr = parseTTFFont(goregular.TTF) })
		return fontSansData, fontSansErr
	case FontBold:
		fontBoldOnce.Do(func() { fontBoldData, fontBoldErr = parseTTFFont(gobold.TTF) })
		return fontBoldData, fontBoldErr
	case FontMono:
		fontMonoOnce.Do(func() { fontMonoData, fontMonoErr = parseTTFFont(gomono.TTF) })
		return fontMonoData, fontMonoErr
	case FontCJKSans, FontCJKSerif:
		return resolveCJKFont(name)
	default:
		return nil, fmt.Errorf("unsupported text font %q", name)
	}
}

func parseTTFFont(data []byte) (*ttfFont, error) {
	if len(data) < 12 {
		return nil, fmt.Errorf("ttf too short")
	}
	// TrueType Collection (.ttc): header tag "ttcf", pick font index 0 (or first TrueType glyf face).
	if string(data[0:4]) == "ttcf" {
		numFonts := int(binary.BigEndian.Uint32(data[8:12]))
		if numFonts <= 0 || uint64(12)+uint64(numFonts)*4 > uint64(len(data)) {
			return nil, fmt.Errorf("invalid ttc collection header")
		}
		limit := min(numFonts, 16)
		var firstErr error
		for i := range limit {
			dirOff := binary.BigEndian.Uint32(data[12+i*4 : 16+i*4])
			f, err := parseTTFFontAt(data, dirOff)
			if err == nil {
				return f, nil
			}
			if firstErr == nil {
				firstErr = err
			}
		}
		return nil, firstErr
	}
	return parseTTFFontAt(data, 0)
}

func parseTTFFontAt(data []byte, dirOffset uint32) (*ttfFont, error) {
	base := uint64(dirOffset)
	if base+12 > uint64(len(data)) {
		return nil, fmt.Errorf("ttf directory offset out of range")
	}
	numTables := int(binary.BigEndian.Uint16(data[base+4 : base+6]))
	if base+12+uint64(numTables)*16 > uint64(len(data)) {
		return nil, fmt.Errorf("ttf table directory truncated")
	}
	tables := make(map[string]ttfTable, numTables)
	for i := range numTables {
		off := base + 12 + uint64(i)*16
		tag := string(data[off : off+4])
		tOff := binary.BigEndian.Uint32(data[off+8 : off+12])
		tLen := binary.BigEndian.Uint32(data[off+12 : off+16])
		tables[tag] = ttfTable{offset: tOff, length: tLen}
	}
	require := func(tag string, minLen uint32) (ttfTable, error) {
		tb, ok := tables[tag]
		if !ok || tb.length < minLen || uint64(tb.offset)+uint64(tb.length) > uint64(len(data)) {
			return ttfTable{}, fmt.Errorf("ttf missing or invalid table %q", tag)
		}
		return tb, nil
	}
	head, err := require("head", 54)
	if err != nil {
		return nil, err
	}
	hhea, err := require("hhea", 36)
	if err != nil {
		return nil, err
	}
	maxp, err := require("maxp", 6)
	if err != nil {
		return nil, err
	}
	hmtx, err := require("hmtx", 4)
	if err != nil {
		return nil, err
	}
	loca, err := require("loca", 4)
	if err != nil {
		return nil, err
	}
	glyf, err := require("glyf", 0)
	if err != nil {
		return nil, err
	}
	cmap, err := require("cmap", 4)
	if err != nil {
		return nil, err
	}

	f := &ttfFont{
		data:             data,
		unitsPerEm:       float64(binary.BigEndian.Uint16(data[head.offset+18 : head.offset+20])),
		ascender:         float64(int16(binary.BigEndian.Uint16(data[hhea.offset+4 : hhea.offset+6]))),
		descender:        float64(int16(binary.BigEndian.Uint16(data[hhea.offset+6 : hhea.offset+8]))),
		indexToLocFormat: int16(binary.BigEndian.Uint16(data[head.offset+50 : head.offset+52])),
		numGlyphs:        int(binary.BigEndian.Uint16(data[maxp.offset+4 : maxp.offset+6])),
		numHMetrics:      int(binary.BigEndian.Uint16(data[hhea.offset+34 : hhea.offset+36])),
		hmtxOffset:       hmtx.offset,
		locaOffset:       loca.offset,
		glyfOffset:       glyf.offset,
		cmapOffset:       cmap.offset,
	}
	if f.unitsPerEm <= 0 || f.numGlyphs <= 0 || f.numHMetrics <= 0 {
		return nil, fmt.Errorf("invalid ttf header metrics")
	}

	// Select best Unicode cmap subtable (prefer format 12, then format 4).
	numSub := int(binary.BigEndian.Uint16(data[cmap.offset+2 : cmap.offset+4]))
	for i := range numSub {
		rec := int(cmap.offset) + 4 + i*8
		if rec+8 > len(data) {
			break
		}
		platID := binary.BigEndian.Uint16(data[rec : rec+2])
		encID := binary.BigEndian.Uint16(data[rec+2 : rec+4])
		subOff := cmap.offset + binary.BigEndian.Uint32(data[rec+4:rec+8])
		if int(subOff)+2 > len(data) {
			continue
		}
		format := binary.BigEndian.Uint16(data[subOff : subOff+2])
		if (platID == 3 && (encID == 1 || encID == 10)) || (platID == 0) {
			if format == 12 && f.cmap12Offset == 0 {
				f.cmap12Offset = subOff
				f.cmapFormat = 12
			} else if format == 4 && f.cmap4Offset == 0 {
				f.cmap4Offset = subOff
				if f.cmapFormat == 0 {
					f.cmapFormat = 4
				}
			}
		}
	}
	if f.cmap4Offset == 0 && f.cmap12Offset == 0 {
		return nil, fmt.Errorf("ttf has no supported unicode cmap subtable")
	}
	return f, nil
}

func (f *ttfFont) glyphIndex(r rune) uint16 {
	if f.cmap12Offset != 0 {
		off := int(f.cmap12Offset)
		if off+16 <= len(f.data) {
			numGroups := int(binary.BigEndian.Uint32(f.data[off+12 : off+16]))
			code := uint32(r)
			lo, hi := 0, numGroups-1
			for lo <= hi {
				mid := (lo + hi) / 2
				gOff := off + 16 + mid*12
				if gOff+12 > len(f.data) {
					break
				}
				startC := binary.BigEndian.Uint32(f.data[gOff : gOff+4])
				endC := binary.BigEndian.Uint32(f.data[gOff+4 : gOff+8])
				startG := binary.BigEndian.Uint32(f.data[gOff+8 : gOff+12])
				if code < startC {
					hi = mid - 1
				} else if code > endC {
					lo = mid + 1
				} else {
					return uint16(startG + (code - startC))
				}
			}
		}
	}
	if f.cmap4Offset != 0 && r <= 0xFFFF {
		off := int(f.cmap4Offset)
		if off+16 <= len(f.data) {
			segCountX2 := int(binary.BigEndian.Uint16(f.data[off+6 : off+8]))
			segCount := segCountX2 / 2
			endBase := off + 14
			startBase := endBase + segCountX2 + 2
			deltaBase := startBase + segCountX2
			rangeBase := deltaBase + segCountX2
			code := uint16(r)
			for i := range segCount {
				endC := binary.BigEndian.Uint16(f.data[endBase+i*2 : endBase+i*2+2])
				if code > endC {
					continue
				}
				startC := binary.BigEndian.Uint16(f.data[startBase+i*2 : startBase+i*2+2])
				if code < startC {
					return 0
				}
				idDelta := int16(binary.BigEndian.Uint16(f.data[deltaBase+i*2 : deltaBase+i*2+2]))
				roPos := rangeBase + i*2
				idRangeOff := binary.BigEndian.Uint16(f.data[roPos : roPos+2])
				if idRangeOff == 0 {
					return uint16(int32(code) + int32(idDelta))
				}
				gPos := roPos + int(idRangeOff) + int(code-startC)*2
				if gPos+2 > len(f.data) {
					return 0
				}
				gid := binary.BigEndian.Uint16(f.data[gPos : gPos+2])
				if gid == 0 {
					return 0
				}
				return uint16(int32(gid) + int32(idDelta))
			}
		}
	}
	return 0
}

func (f *ttfFont) advanceWidth(gid uint16) float64 {
	idx := int(gid)
	if idx >= f.numHMetrics {
		idx = f.numHMetrics - 1
	}
	off := int(f.hmtxOffset) + idx*4
	if off+2 > len(f.data) {
		return f.unitsPerEm * 0.5
	}
	return float64(binary.BigEndian.Uint16(f.data[off : off+2]))
}

func (f *ttfFont) glyphRange(gid uint16) (start, end uint32, ok bool) {
	if int(gid) >= f.numGlyphs {
		return 0, 0, false
	}
	if f.indexToLocFormat == 0 {
		off := int(f.locaOffset) + int(gid)*2
		if off+4 > len(f.data) {
			return 0, 0, false
		}
		start = uint32(binary.BigEndian.Uint16(f.data[off:off+2])) * 2
		end = uint32(binary.BigEndian.Uint16(f.data[off+2:off+4])) * 2
	} else {
		off := int(f.locaOffset) + int(gid)*4
		if off+8 > len(f.data) {
			return 0, 0, false
		}
		start = binary.BigEndian.Uint32(f.data[off : off+4])
		end = binary.BigEndian.Uint32(f.data[off+4 : off+8])
	}
	if end <= start {
		return 0, 0, true // empty glyph (e.g. space)
	}
	s := f.glyfOffset + start
	e := f.glyfOffset + end
	if int(e) > len(f.data) {
		return 0, 0, false
	}
	return s, e, true
}

func f2dot14(v int16) float64 {
	return float64(v) / 16384.0
}

func (f *ttfFont) extractGlyphContours(gid uint16, xform ttfAffine, depth int, out *[][]ttfPoint) {
	if depth > 8 {
		return
	}
	start, end, ok := f.glyphRange(gid)
	if !ok || end <= start || int(start)+10 > len(f.data) {
		return
	}
	numContours := int(int16(binary.BigEndian.Uint16(f.data[start : start+2])))
	pos := int(start) + 10

	if numContours >= 0 {
		if numContours == 0 || pos+numContours*2+2 > int(end) {
			return
		}
		endPts := make([]int, numContours)
		for i := range numContours {
			endPts[i] = int(binary.BigEndian.Uint16(f.data[pos+i*2 : pos+i*2+2]))
		}
		pos += numContours * 2
		instrLen := int(binary.BigEndian.Uint16(f.data[pos : pos+2]))
		pos += 2 + instrLen
		numPts := endPts[numContours-1] + 1
		if numPts <= 0 || pos > int(end) {
			return
		}
		flags := make([]byte, numPts)
		for i := 0; i < numPts; {
			if pos >= int(end) {
				return
			}
			fl := f.data[pos]
			pos++
			flags[i] = fl
			i++
			if fl&0x08 != 0 {
				if pos >= int(end) {
					return
				}
				rep := int(f.data[pos])
				pos++
				for range rep {
					if i >= numPts {
						break
					}
					flags[i] = fl
					i++
				}
			}
		}
		xs := make([]int32, numPts)
		var cx int32
		for i := range numPts {
			fl := flags[i]
			if fl&0x02 != 0 {
				if pos >= int(end) {
					return
				}
				d := int32(f.data[pos])
				pos++
				if fl&0x10 == 0 {
					d = -d
				}
				cx += d
			} else if fl&0x10 == 0 {
				if pos+2 > int(end) {
					return
				}
				cx += int32(int16(binary.BigEndian.Uint16(f.data[pos : pos+2])))
				pos += 2
			}
			xs[i] = cx
		}
		ys := make([]int32, numPts)
		var cy int32
		for i := range numPts {
			fl := flags[i]
			if fl&0x04 != 0 {
				if pos >= int(end) {
					return
				}
				d := int32(f.data[pos])
				pos++
				if fl&0x20 == 0 {
					d = -d
				}
				cy += d
			} else if fl&0x20 == 0 {
				if pos+2 > int(end) {
					return
				}
				cy += int32(int16(binary.BigEndian.Uint16(f.data[pos : pos+2])))
				pos += 2
			}
			ys[i] = cy
		}

		cStart := 0
		for _, cEnd := range endPts {
			if cEnd < cStart || cEnd >= numPts {
				continue
			}
			pts := make([]ttfPoint, 0, cEnd-cStart+1)
			for i := cStart; i <= cEnd; i++ {
				tx, ty := xform.apply(float64(xs[i]), float64(ys[i]))
				pts = append(pts, ttfPoint{x: tx, y: ty, onCurve: flags[i]&0x01 != 0})
			}
			if len(pts) >= 2 {
				*out = append(*out, pts)
			}
			cStart = cEnd + 1
		}
		return
	}

	// Composite glyph (numContours == -1).
	const (
		arg1And2AreWords = 0x0001
		argsAreXYValues  = 0x0002
		weHaveAScale     = 0x0008
		moreComponents   = 0x0020
		weHaveXYScale    = 0x0040
		weHaveTwoByTwo   = 0x0080
	)
	for {
		if pos+4 > int(end) {
			return
		}
		flags := binary.BigEndian.Uint16(f.data[pos : pos+2])
		subGID := binary.BigEndian.Uint16(f.data[pos+2 : pos+4])
		pos += 4

		var arg1, arg2 int16
		if flags&arg1And2AreWords != 0 {
			if pos+4 > int(end) {
				return
			}
			arg1 = int16(binary.BigEndian.Uint16(f.data[pos : pos+2]))
			arg2 = int16(binary.BigEndian.Uint16(f.data[pos+2 : pos+4]))
			pos += 4
		} else {
			if pos+2 > int(end) {
				return
			}
			arg1 = int16(int8(f.data[pos]))
			arg2 = int16(int8(f.data[pos+1]))
			pos += 2
		}

		sub := ttfAffine{a: 1, d: 1}
		if flags&argsAreXYValues != 0 {
			sub.e = float64(arg1)
			sub.f = float64(arg2)
		}
		if flags&weHaveAScale != 0 {
			if pos+2 > int(end) {
				return
			}
			sc := f2dot14(int16(binary.BigEndian.Uint16(f.data[pos : pos+2])))
			sub.a, sub.d = sc, sc
			pos += 2
		} else if flags&weHaveXYScale != 0 {
			if pos+4 > int(end) {
				return
			}
			sub.a = f2dot14(int16(binary.BigEndian.Uint16(f.data[pos : pos+2])))
			sub.d = f2dot14(int16(binary.BigEndian.Uint16(f.data[pos+2 : pos+4])))
			pos += 4
		} else if flags&weHaveTwoByTwo != 0 {
			if pos+8 > int(end) {
				return
			}
			sub.a = f2dot14(int16(binary.BigEndian.Uint16(f.data[pos : pos+2])))
			sub.b = f2dot14(int16(binary.BigEndian.Uint16(f.data[pos+2 : pos+4])))
			sub.c = f2dot14(int16(binary.BigEndian.Uint16(f.data[pos+4 : pos+6])))
			sub.d = f2dot14(int16(binary.BigEndian.Uint16(f.data[pos+6 : pos+8])))
			pos += 8
		}

		f.extractGlyphContours(subGID, xform.mul(sub), depth+1, out)
		if flags&moreComponents == 0 {
			break
		}
	}
}

func fmtPathNum(v float64) string {
	return strconv.FormatFloat(float64(float32(v)), 'f', -1, 32)
}

func writeContourPath(out *strings.Builder, pts []ttfPoint) error {
	if len(pts) < 2 {
		return nil
	}
	n := len(pts)
	// Determine starting on-curve point (synthesize midpoint if all off-curve).
	var startIdx int
	var startX, startY float64
	if pts[0].onCurve {
		startX, startY = pts[0].x, pts[0].y
		startIdx = 1
	} else if pts[n-1].onCurve {
		startX, startY = pts[n-1].x, pts[n-1].y
		startIdx = 0
	} else {
		startX = 0.5 * (pts[n-1].x + pts[0].x)
		startY = 0.5 * (pts[n-1].y + pts[0].y)
		startIdx = 0
	}
	if !validPathPoint(startX, startY) {
		return fmt.Errorf("text path coordinates exceed ±%d px", PathCoordinateLimit)
	}
	if out.Len() > 0 {
		out.WriteByte(' ')
	}
	out.WriteString("M ")
	out.WriteString(fmtPathNum(startX))
	out.WriteByte(' ')
	out.WriteString(fmtPathNum(startY))

	i := startIdx
	limit := n
	if pts[0].onCurve {
		limit = n - 1
	} else if pts[n-1].onCurve {
		limit = n - 1
	}
	count := 0
	for count < limit {
		cur := pts[i%n]
		if cur.onCurve {
			if !validPathPoint(cur.x, cur.y) {
				return fmt.Errorf("text path coordinates exceed ±%d px", PathCoordinateLimit)
			}
			out.WriteString(" L ")
			out.WriteString(fmtPathNum(cur.x))
			out.WriteByte(' ')
			out.WriteString(fmtPathNum(cur.y))
			i++
			count++
		} else {
			next := pts[(i+1)%n]
			var ex, ey float64
			if next.onCurve {
				ex, ey = next.x, next.y
				i += 2
				count += 2
			} else {
				ex = 0.5 * (cur.x + next.x)
				ey = 0.5 * (cur.y + next.y)
				i++
				count++
			}
			if !validPathPoint(cur.x, cur.y) || !validPathPoint(ex, ey) {
				return fmt.Errorf("text path coordinates exceed ±%d px", PathCoordinateLimit)
			}
			out.WriteString(" Q ")
			out.WriteString(fmtPathNum(cur.x))
			out.WriteByte(' ')
			out.WriteString(fmtPathNum(cur.y))
			out.WriteByte(' ')
			out.WriteString(fmtPathNum(ex))
			out.WriteByte(' ')
			out.WriteString(fmtPathNum(ey))
		}
	}
	out.WriteString(" Z")
	return nil
}

func (f *ttfFont) measureLine(line string, scale, letterSpacing float64) float64 {
	var w float64
	runes := []rune(line)
	for i, r := range runes {
		w += f.advanceWidth(f.glyphIndex(r)) * scale
		if i < len(runes)-1 {
			w += letterSpacing
		}
	}
	return w
}

func (f *ttfFont) wrapLines(content string, maxWidth, scale, letterSpacing float64) []string {
	paragraphs := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if maxWidth <= 0 {
		return paragraphs
	}
	var lines []string
	for _, para := range paragraphs {
		if para == "" {
			lines = append(lines, "")
			continue
		}
		words := strings.Fields(para)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		cur := ""
		for _, word := range words {
			candidate := word
			if cur != "" {
				candidate = cur + " " + word
			}
			if cur != "" && f.measureLine(candidate, scale, letterSpacing) <= maxWidth {
				cur = candidate
				continue
			}
			if cur != "" {
				lines = append(lines, cur)
				cur = ""
			}
			if f.measureLine(word, scale, letterSpacing) <= maxWidth {
				cur = word
				continue
			}
			// Break overlong word by rune.
			var chunk strings.Builder
			for _, r := range word {
				rs := string(r)
				if chunk.Len() > 0 && f.measureLine(chunk.String()+rs, scale, letterSpacing) > maxWidth {
					lines = append(lines, chunk.String())
					chunk.Reset()
				}
				chunk.WriteString(rs)
			}
			cur = chunk.String()
		}
		if cur != "" {
			lines = append(lines, cur)
		}
	}
	return lines
}

// CompileSpans compiles TextSpec (including rich inline Spans with per-span size/font/
// skew/offsetY/color) into per-span closed vector paths sharing continuous baseline advance.
func (t *TextSpec) CompileSpans() ([]CompiledTextSpan, error) {
	if t == nil {
		return nil, fmt.Errorf("text spec is nil")
	}
	if err := t.Validate(); err != nil {
		return nil, err
	}
	if t.FollowPath == "" && t.FollowShape != "" {
		return nil, fmt.Errorf("text follow_shape %q must be resolved to follow_path before compiling", t.FollowShape)
	}
	if len(t.Spans) == 0 {
		path, err := t.compileSingleRun()
		if err != nil {
			return nil, err
		}
		return []CompiledTextSpan{{Path: path}}, nil
	}
	return t.compileRichSpans()
}

// CompilePath converts TextSpec into a deterministic closed vector path ("M ... Q ... L ... Z")
// supporting horizontal, vertical (top-to-bottom right-to-left CJK/manga), text-on-path,
// skew, and rich multi-span layouts (joining all span paths seamlessly for backward compatibility).
func (t *TextSpec) CompilePath() (string, error) {
	spans, err := t.CompileSpans()
	if err != nil {
		return "", err
	}
	if len(spans) == 1 {
		return spans[0].Path, nil
	}
	var joined strings.Builder
	for _, sp := range spans {
		if sp.Path == "" {
			continue
		}
		if joined.Len() > 0 {
			joined.WriteByte(' ')
		}
		joined.WriteString(sp.Path)
	}
	if joined.Len() == 0 {
		return "", fmt.Errorf("text produced no visible glyph contours")
	}
	return joined.String(), nil
}

func (t *TextSpec) compileSingleRun() (string, error) {
	font, err := loadFontForSpec(t)
	if err != nil {
		return "", err
	}
	scale := t.Size / font.unitsPerEm
	lineHeight := t.LineHeight
	if lineHeight == 0 {
		lineHeight = 1.2
	}
	lineStep := t.Size * lineHeight

	if t.FollowPath != "" {
		return t.compileOnPath(font, scale, lineStep)
	}
	if t.Vertical {
		return t.compileVertical(font, scale, lineStep)
	}

	shear := math.Tan(t.SkewX * math.Pi / 180.0)
	lines := font.wrapLines(t.Content, t.MaxWidth, scale, t.LetterSpacing)
	var out strings.Builder

	for li, line := range lines {
		lineW := font.measureLine(line, scale, t.LetterSpacing)
		cursorX := t.X
		switch t.Align {
		case TextAlignCenter:
			cursorX -= lineW * 0.5
		case TextAlignRight:
			cursorX -= lineW
		}
		baselineY := t.Y + float64(li)*lineStep

		runes := []rune(line)
		for ri, r := range runes {
			gid := font.glyphIndex(r)
			// Flip TTF Y-up to document Y-down around baseline, applying optional italic skew.
			xf := ttfAffine{
				a: scale,
				c: scale * shear,
				d: -scale,
				e: cursorX,
				f: baselineY,
			}
			var contours [][]ttfPoint
			font.extractGlyphContours(gid, xf, 0, &contours)
			for _, c := range contours {
				if err := writeContourPath(&out, c); err != nil {
					return "", err
				}
			}
			cursorX += font.advanceWidth(gid) * scale
			if ri < len(runes)-1 {
				cursorX += t.LetterSpacing
			}
		}
	}
	if out.Len() == 0 {
		return "", fmt.Errorf("text produced no visible glyph contours")
	}
	return out.String(), nil
}

type resolvedTextSpan struct {
	index   int
	content string
	color   string
	size    float64
	font    *ttfFont
	scale   float64
	offsetY float64
	shear   float64
}

type styledGlyph struct {
	spanIdx int
	r       rune
	gid     uint16
	font    *ttfFont
	scale   float64
	size    float64
	adv     float64
	offsetY float64
	shear   float64
}

func (t *TextSpec) resolveRichSpans() ([]resolvedTextSpan, error) {
	resolved := make([]resolvedTextSpan, len(t.Spans))
	for i, sp := range t.Spans {
		size := sp.Size
		if size == 0 {
			size = t.Size
		}
		fontFile := sp.FontFile
		if fontFile == "" && sp.Font == "" {
			fontFile = t.FontFile
		}
		fontName := sp.Font
		if fontName == "" && fontFile == "" {
			fontName = t.Font
		}
		var font *ttfFont
		var err error
		if fontFile != "" {
			font, err = loadFontFile(fontFile)
		} else {
			font, err = loadBuiltinFont(fontName)
		}
		if err != nil {
			return nil, fmt.Errorf("text span[%d]: %w", i, err)
		}
		skewDeg := sp.SkewX
		if skewDeg == 0 {
			skewDeg = t.SkewX
		}
		resolved[i] = resolvedTextSpan{
			index:   i,
			content: sp.Content,
			color:   sp.Color,
			size:    size,
			font:    font,
			scale:   size / font.unitsPerEm,
			offsetY: sp.OffsetY,
			shear:   math.Tan(skewDeg * math.Pi / 180.0),
		}
	}
	return resolved, nil
}

func (t *TextSpec) splitRichLines(spans []resolvedTextSpan) [][]styledGlyph {
	var paragraphs [][]styledGlyph
	var cur []styledGlyph
	for _, sp := range spans {
		norm := strings.ReplaceAll(sp.content, "\r\n", "\n")
		for _, r := range norm {
			if r == '\n' {
				paragraphs = append(paragraphs, cur)
				cur = nil
				continue
			}
			gid := sp.font.glyphIndex(r)
			cur = append(cur, styledGlyph{
				spanIdx: sp.index,
				r:       r,
				gid:     gid,
				font:    sp.font,
				scale:   sp.scale,
				size:    sp.size,
				adv:     sp.font.advanceWidth(gid) * sp.scale,
				offsetY: sp.offsetY,
				shear:   sp.shear,
			})
		}
	}
	paragraphs = append(paragraphs, cur)
	if t.MaxWidth <= 0 || t.FollowPath != "" || t.Vertical {
		return paragraphs
	}

	measureRun := func(gs []styledGlyph) float64 {
		var w float64
		for i, g := range gs {
			w += g.adv
			if i < len(gs)-1 {
				w += t.LetterSpacing
			}
		}
		return w
	}

	var lines [][]styledGlyph
	for _, para := range paragraphs {
		if len(para) == 0 {
			lines = append(lines, nil)
			continue
		}
		var line []styledGlyph
		for _, g := range para {
			cand := append(slices.Clone(line), g)
			if len(line) > 0 && measureRun(cand) > t.MaxWidth {
				lines = append(lines, line)
				line = []styledGlyph{g}
			} else {
				line = cand
			}
		}
		if len(line) > 0 {
			lines = append(lines, line)
		}
	}
	return lines
}

func (t *TextSpec) compileRichSpans() ([]CompiledTextSpan, error) {
	spans, err := t.resolveRichSpans()
	if err != nil {
		return nil, err
	}
	lineHeight := t.LineHeight
	if lineHeight == 0 {
		lineHeight = 1.2
	}
	builders := make([]strings.Builder, len(spans))
	lines := t.splitRichLines(spans)

	if t.FollowPath != "" {
		edges, totalLen, err := buildTextPathEdges(t.FollowPath)
		if err != nil {
			return nil, err
		}
		normalOff := 0.0
		for li, line := range lines {
			var lineW float64
			maxSize := t.Size
			for i, g := range line {
				lineW += g.adv
				if i < len(line)-1 {
					lineW += t.LetterSpacing
				}
				if g.size > maxSize {
					maxSize = g.size
				}
			}
			if li > 0 {
				normalOff += maxSize * lineHeight
			}
			cursorDist := 0.0
			switch t.Align {
			case TextAlignCenter:
				cursorDist = (totalLen - lineW) * 0.5
			case TextAlignRight:
				cursorDist = totalLen - lineW
			}
			for i, g := range line {
				sampleDist := cursorDist + g.adv*0.5
				px, py, tx, ty := sampleTextPathEdge(edges, sampleDist)
				effNormal := normalOff + g.offsetY
				ox := px + (-ty)*effNormal
				oy := py + tx*effNormal
				xf := ttfAffine{
					a: g.scale * tx,
					b: g.scale * ty,
					c: g.scale * (g.shear*tx + ty),
					d: g.scale * (g.shear*ty - tx),
					e: ox - 0.5*g.adv*tx,
					f: oy - 0.5*g.adv*ty,
				}
				var contours [][]ttfPoint
				g.font.extractGlyphContours(g.gid, xf, 0, &contours)
				for _, c := range contours {
					if err := writeContourPath(&builders[g.spanIdx], c); err != nil {
						return nil, err
					}
				}
				cursorDist += g.adv
				if i < len(line)-1 {
					cursorDist += t.LetterSpacing
				}
			}
		}
	} else if t.Vertical {
		colX := t.X
		for ci, col := range lines {
			maxSize := t.Size
			var colH float64
			for i, g := range col {
				if g.size > maxSize {
					maxSize = g.size
				}
				colH += g.size
				if i < len(col)-1 {
					colH += t.LetterSpacing
				}
			}
			if ci > 0 {
				colX -= maxSize * lineHeight
			}
			cursorY := t.Y
			switch t.Align {
			case TextAlignCenter:
				cursorY -= colH * 0.5
			case TextAlignRight:
				cursorY -= colH
			}
			for i, g := range col {
				ascentPx := g.font.ascender * g.scale
				if ascentPx <= 0 {
					ascentPx = g.size * 0.85
				}
				gx := colX - g.adv*0.5
				gy := cursorY + ascentPx + g.offsetY
				xf := ttfAffine{
					a: g.scale,
					c: g.scale * g.shear,
					d: -g.scale,
					e: gx,
					f: gy,
				}
				var contours [][]ttfPoint
				g.font.extractGlyphContours(g.gid, xf, 0, &contours)
				for _, c := range contours {
					if err := writeContourPath(&builders[g.spanIdx], c); err != nil {
						return nil, err
					}
				}
				if i < len(col)-1 {
					step := g.size + t.LetterSpacing
					if step < g.size*0.1 {
						step = g.size * 0.1
					}
					cursorY += step
				}
			}
		}
	} else {
		baselineY := t.Y
		for li, line := range lines {
			var lineW float64
			maxSize := t.Size
			for i, g := range line {
				lineW += g.adv
				if i < len(line)-1 {
					lineW += t.LetterSpacing
				}
				if g.size > maxSize {
					maxSize = g.size
				}
			}
			if li > 0 {
				baselineY += maxSize * lineHeight
			}
			cursorX := t.X
			switch t.Align {
			case TextAlignCenter:
				cursorX -= lineW * 0.5
			case TextAlignRight:
				cursorX -= lineW
			}
			for i, g := range line {
				xf := ttfAffine{
					a: g.scale,
					c: g.scale * g.shear,
					d: -g.scale,
					e: cursorX,
					f: baselineY + g.offsetY,
				}
				var contours [][]ttfPoint
				g.font.extractGlyphContours(g.gid, xf, 0, &contours)
				for _, c := range contours {
					if err := writeContourPath(&builders[g.spanIdx], c); err != nil {
						return nil, err
					}
				}
				cursorX += g.adv
				if i < len(line)-1 {
					cursorX += t.LetterSpacing
				}
			}
		}
	}

	var result []CompiledTextSpan
	for i, sp := range spans {
		if builders[i].Len() == 0 {
			continue
		}
		result = append(result, CompiledTextSpan{
			Path:  builders[i].String(),
			Color: sp.color,
		})
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("text produced no visible glyph contours")
	}
	return result, nil
}

func (t *TextSpec) wrapVerticalColumns(content string, maxHeight, glyphStep float64) []string {
	paragraphs := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if maxHeight <= 0 || glyphStep <= 0 {
		return paragraphs
	}
	var cols []string
	for _, para := range paragraphs {
		if para == "" {
			cols = append(cols, "")
			continue
		}
		runes := []rune(para)
		var cur []rune
		for _, r := range runes {
			nextH := float64(len(cur)+1)*t.Size + float64(len(cur))*t.LetterSpacing
			if len(cur) > 0 && nextH > maxHeight {
				cols = append(cols, string(cur))
				cur = nil
			}
			cur = append(cur, r)
		}
		if len(cur) > 0 {
			cols = append(cols, string(cur))
		}
	}
	return cols
}

func (t *TextSpec) compileVertical(font *ttfFont, scale, colStep float64) (string, error) {
	glyphStep := t.Size + t.LetterSpacing
	if glyphStep < t.Size*0.1 {
		glyphStep = t.Size * 0.1
	}
	cols := t.wrapVerticalColumns(t.Content, t.MaxWidth, glyphStep)
	ascentPx := font.ascender * scale
	if ascentPx <= 0 {
		ascentPx = t.Size * 0.85
	}

	shear := math.Tan(t.SkewX * math.Pi / 180.0)
	var out strings.Builder
	for ci, col := range cols {
		// Traditional CJK/manga vertical layout: columns flow right-to-left.
		colX := t.X - float64(ci)*colStep
		runes := []rune(col)
		colH := 0.0
		if len(runes) > 0 {
			colH = float64(len(runes))*t.Size + float64(len(runes)-1)*t.LetterSpacing
		}
		cursorY := t.Y
		switch t.Align {
		case TextAlignCenter:
			cursorY -= colH * 0.5
		case TextAlignRight:
			cursorY -= colH
		}

		for ri, r := range runes {
			gid := font.glyphIndex(r)
			advW := font.advanceWidth(gid) * scale
			gx := colX - advW*0.5
			gy := cursorY + ascentPx
			xf := ttfAffine{
				a: scale,
				c: scale * shear,
				d: -scale,
				e: gx,
				f: gy,
			}
			var contours [][]ttfPoint
			font.extractGlyphContours(gid, xf, 0, &contours)
			for _, c := range contours {
				if err := writeContourPath(&out, c); err != nil {
					return "", err
				}
			}
			if ri < len(runes)-1 {
				cursorY += glyphStep
			}
		}
	}
	if out.Len() == 0 {
		return "", fmt.Errorf("text produced no visible glyph contours")
	}
	return out.String(), nil
}

func buildTextPathEdges(pathData string) ([]dryPolyEdge, float64, error) {
	segments, err := parseContours(pathData, true)
	if err != nil {
		return nil, 0, err
	}
	subpaths := flattenStrokeSubpaths(segments)
	var edges []dryPolyEdge
	var totalLen float64
	for _, sp := range subpaths {
		if len(sp.pts) < 2 {
			continue
		}
		pts := sp.pts
		if sp.closed {
			pts = append(slices.Clone(sp.pts), sp.pts[0])
		}
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			dx, dy := float64(b.x)-float64(a.x), float64(b.y)-float64(a.y)
			l := math.Hypot(dx, dy)
			if l <= 1e-9 {
				continue
			}
			edges = append(edges, dryPolyEdge{
				x0: float64(a.x), y0: float64(a.y),
				ux: dx / l, uy: dy / l,
				start: totalLen, end: totalLen + l,
			})
			totalLen += l
		}
	}
	if len(edges) == 0 || totalLen <= 1e-9 {
		return nil, 0, fmt.Errorf("text follow_path has zero length")
	}
	return edges, totalLen, nil
}

func sampleTextPathEdge(edges []dryPolyEdge, dist float64) (px, py, tx, ty float64) {
	if dist <= 0 {
		e := edges[0]
		return e.x0 + dist*e.ux, e.y0 + dist*e.uy, e.ux, e.uy
	}
	last := edges[len(edges)-1]
	if dist >= last.end {
		on := dist - last.start
		return last.x0 + on*last.ux, last.y0 + on*last.uy, last.ux, last.uy
	}
	lo, hi := 0, len(edges)-1
	for lo < hi {
		mid := (lo + hi) / 2
		if dist < edges[mid].end {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	e := edges[lo]
	on := dist - e.start
	return e.x0 + on*e.ux, e.y0 + on*e.uy, e.ux, e.uy
}

func (t *TextSpec) compileOnPath(font *ttfFont, scale, lineStep float64) (string, error) {
	edges, totalLen, err := buildTextPathEdges(t.FollowPath)
	if err != nil {
		return "", err
	}
	shear := math.Tan(t.SkewX * math.Pi / 180.0)
	lines := strings.Split(strings.ReplaceAll(t.Content, "\r\n", "\n"), "\n")
	var out strings.Builder

	for li, line := range lines {
		lineW := font.measureLine(line, scale, t.LetterSpacing)
		cursorDist := 0.0
		switch t.Align {
		case TextAlignCenter:
			cursorDist = (totalLen - lineW) * 0.5
		case TextAlignRight:
			cursorDist = totalLen - lineW
		}
		normalOff := float64(li) * lineStep

		runes := []rune(line)
		for ri, r := range runes {
			gid := font.glyphIndex(r)
			adv := font.advanceWidth(gid) * scale
			sampleDist := cursorDist + adv*0.5
			px, py, tx, ty := sampleTextPathEdge(edges, sampleDist)

			// Downward normal relative to path direction in Y-down document space is (-ty, tx).
			ox := px + (-ty)*normalOff
			oy := py + tx*normalOff

			// Rotate glyph around its baseline center (adv*0.5, 0) to align with tangent (tx, ty) + optional skew.
			xf := ttfAffine{
				a: scale * tx,
				b: scale * ty,
				c: scale * (shear*tx + ty),
				d: scale * (shear*ty - tx),
				e: ox - 0.5*adv*tx,
				f: oy - 0.5*adv*ty,
			}
			var contours [][]ttfPoint
			font.extractGlyphContours(gid, xf, 0, &contours)
			for _, c := range contours {
				if err := writeContourPath(&out, c); err != nil {
					return "", err
				}
			}
			cursorDist += adv
			if ri < len(runes)-1 {
				cursorDist += t.LetterSpacing
			}
		}
	}
	if out.Len() == 0 {
		return "", fmt.Errorf("text produced no visible glyph contours")
	}
	return out.String(), nil
}
