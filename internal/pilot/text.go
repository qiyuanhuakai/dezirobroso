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

	MaxTextLength = 1024
)

// TextSpec defines deterministic vector text rendered directly into closed Bézier contours.
type TextSpec struct {
	Content       string  `json:"content"`
	X             float64 `json:"x"`
	Y             float64 `json:"y"`
	Size          float64 `json:"size_px"`
	Align         string  `json:"align,omitempty"`
	LineHeight    float64 `json:"line_height,omitempty"`
	LetterSpacing float64 `json:"letter_spacing_px,omitempty"`
	Font          string  `json:"font,omitempty"`
	MaxWidth      float64 `json:"max_width_px,omitempty"`
	FontFile      string  `json:"font_file,omitempty"`
	Vertical      bool    `json:"vertical,omitempty"`
	FollowPath    string  `json:"follow_path,omitempty"`
	FollowShape   string  `json:"follow_shape,omitempty"`
}

// Clone returns a copy of TextSpec.
func (t *TextSpec) Clone() *TextSpec {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

// Equal reports whether two TextSpec values are identical.
func (t *TextSpec) Equal(other *TextSpec) bool {
	if t == nil || other == nil {
		return t == other
	}
	return *t == *other
}

// Validate checks content length, font, alignment, size, coordinates, and spacing fields.
func (t *TextSpec) Validate() error {
	if t == nil {
		return nil
	}
	if t.Content == "" {
		return fmt.Errorf("text content must not be empty")
	}
	if utf8.RuneCountInString(t.Content) > MaxTextLength {
		return fmt.Errorf("text content exceeds max length %d", MaxTextLength)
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
	return nil
}

// Transform translates and scales TextSpec in place (if non-nil).
func (t *TextSpec) Transform(dx, dy, sx, sy float64) {
	if t == nil {
		return
	}
	t.X = t.X*sx + dx
	t.Y = t.Y*sy + dy
	if sy != 0 {
		t.Size *= math.Abs(sy)
	}
	if sx != 0 {
		t.LetterSpacing *= math.Abs(sx)
		if t.MaxWidth > 0 {
			t.MaxWidth *= math.Abs(sx)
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

// CompilePath converts TextSpec into a deterministic closed vector path ("M ... Q ... L ... Z")
// supporting horizontal, vertical (top-to-bottom right-to-left CJK/manga), and text-on-path layouts.
func (t *TextSpec) CompilePath() (string, error) {
	if t == nil {
		return "", fmt.Errorf("text spec is nil")
	}
	if err := t.Validate(); err != nil {
		return "", err
	}
	if t.FollowPath == "" && t.FollowShape != "" {
		return "", fmt.Errorf("text follow_shape %q must be resolved to follow_path before compiling", t.FollowShape)
	}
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
			// Flip TTF Y-up to document Y-down around baseline.
			xf := ttfAffine{
				a: scale,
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

			// Rotate glyph around its baseline center (adv*0.5, 0) to align with tangent (tx, ty).
			xf := ttfAffine{
				a: scale * tx,
				b: scale * ty,
				c: scale * ty,
				d: -scale * tx,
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
