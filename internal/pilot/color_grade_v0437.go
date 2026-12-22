package pilot

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	MaxSelectiveColorRules        = 12
	DefaultSelectiveColorHueRange = 45.0
	MinLUT3DSize                  = 2
	MaxLUT3DSize                  = 65
	MinLUT1DSize                  = 2
	MaxLUT1DSize                  = 4096
)

func smoothstep01(edge0, edge1, x float64) float64 {
	if edge0 == edge1 {
		if x < edge0 {
			return 0
		}
		return 1
	}
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3.0 - 2.0*t)
}

func rec709Lum(r, g, b float64) float64 {
	return 0.2126*r + 0.7152*g + 0.0722*b
}

// setRec709Lum adjusts (r, g, b) to match targetL under Rec.709 luminance
// while clipping out-of-gamut channels toward targetL so luminance is preserved.
func setRec709Lum(r, g, b, targetL float64) (float64, float64, float64) {
	d := targetL - rec709Lum(r, g, b)
	r += d
	g += d
	b += d
	l := rec709Lum(r, g, b)
	mn := min(r, g, b)
	mx := max(r, g, b)
	if mn < 0 && l > mn {
		f := l / (l - mn)
		r = l + (r-l)*f
		g = l + (g-l)*f
		b = l + (b-l)*f
	}
	if mx > 1 && mx > l {
		f := (1.0 - l) / (mx - l)
		r = l + (r-l)*f
		g = l + (g-l)*f
		b = l + (b-l)*f
	}
	return clamp01(r), clamp01(g), clamp01(b)
}

// ---------------------------------------------------------------------------
// ColorBalanceSpec
// ---------------------------------------------------------------------------

// ColorBalanceSpec adjusts Cyan/Red, Magenta/Green, and Yellow/Blue balance
// independently across smooth Shadows, Midtones, and Highlights tonal zones.
type ColorBalanceSpec struct {
	Shadows      [3]float64 `json:"shadows,omitempty"`
	Midtones     [3]float64 `json:"midtones,omitempty"`
	Highlights   [3]float64 `json:"highlights,omitempty"`
	PreserveLuma *bool      `json:"preserve_luminosity,omitempty"`
}

func (cb *ColorBalanceSpec) preserveLuma() bool {
	if cb == nil || cb.PreserveLuma == nil {
		return true
	}
	return *cb.PreserveLuma
}

// Clone returns a deep copy of ColorBalanceSpec.
func (cb *ColorBalanceSpec) Clone() *ColorBalanceSpec {
	if cb == nil {
		return nil
	}
	cp := *cb
	if cb.PreserveLuma != nil {
		v := *cb.PreserveLuma
		cp.PreserveLuma = &v
	}
	return &cp
}

// Equal reports whether two ColorBalanceSpec values are identical.
func (cb *ColorBalanceSpec) Equal(other *ColorBalanceSpec) bool {
	if cb == nil || other == nil {
		return cb == other
	}
	return cb.Shadows == other.Shadows &&
		cb.Midtones == other.Midtones &&
		cb.Highlights == other.Highlights &&
		cb.preserveLuma() == other.preserveLuma()
}

// IsZero reports whether ColorBalanceSpec performs no change.
func (cb *ColorBalanceSpec) IsZero() bool {
	return cb == nil || (cb.Shadows == [3]float64{} && cb.Midtones == [3]float64{} && cb.Highlights == [3]float64{})
}

// Validate checks that all ColorBalanceSpec channel offsets are finite and in [-1, 1].
func (cb *ColorBalanceSpec) Validate() error {
	if cb == nil {
		return nil
	}
	zones := []struct {
		name string
		vals [3]float64
	}{
		{"shadows", cb.Shadows},
		{"midtones", cb.Midtones},
		{"highlights", cb.Highlights},
	}
	for _, z := range zones {
		for i, v := range z.vals {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < -1 || v > 1 {
				return fmt.Errorf("color_balance.%s[%d] must be in [-1, 1]", z.name, i)
			}
		}
	}
	return nil
}

func applyColorBalancePixel(r, g, b float64, cb *ColorBalanceSpec) (float64, float64, float64) {
	lum := clamp01(rec709Lum(r, g, b))
	wSh := 1.0 - smoothstep01(0.0, 0.5, lum)
	wHi := smoothstep01(0.5, 1.0, lum)
	wMid := max(0.0, 1.0-wSh-wHi)

	const shiftScale = 0.5
	dr := (wSh*cb.Shadows[0] + wMid*cb.Midtones[0] + wHi*cb.Highlights[0]) * shiftScale
	dg := (wSh*cb.Shadows[1] + wMid*cb.Midtones[1] + wHi*cb.Highlights[1]) * shiftScale
	db := (wSh*cb.Shadows[2] + wMid*cb.Midtones[2] + wHi*cb.Highlights[2]) * shiftScale

	nr := clamp01(r + dr)
	ng := clamp01(g + dg)
	nb := clamp01(b + db)
	if cb.preserveLuma() {
		return setRec709Lum(nr, ng, nb, lum)
	}
	return nr, ng, nb
}

// ---------------------------------------------------------------------------
// SelectiveColorRule
// ---------------------------------------------------------------------------

// SelectiveColorRule targets a specific hue band or tonal range with smooth
// cosine weighting to adjust CMY balance and HSL attributes independently.
type SelectiveColorRule struct {
	Target     string  `json:"target"`
	HueCenter  float64 `json:"hue_center_deg,omitempty"`
	HueRange   float64 `json:"hue_range_deg,omitempty"`
	HueShift   float64 `json:"hue_shift_deg,omitempty"`
	Saturation float64 `json:"saturation,omitempty"`
	Lightness  float64 `json:"lightness,omitempty"`
	Cyan       float64 `json:"cyan,omitempty"`
	Magenta    float64 `json:"magenta,omitempty"`
	Yellow     float64 `json:"yellow,omitempty"`
}

func (r SelectiveColorRule) effectiveHueRange() float64 {
	if r.HueRange <= 0 {
		return DefaultSelectiveColorHueRange
	}
	return r.HueRange
}

// IsZero reports whether the rule makes no color adjustment.
func (r SelectiveColorRule) IsZero() bool {
	return r.HueShift == 0 && r.Saturation == 0 && r.Lightness == 0 &&
		r.Cyan == 0 && r.Magenta == 0 && r.Yellow == 0
}

// Validate checks that target and numeric fields are finite and within bounds.
func (r SelectiveColorRule) Validate() error {
	switch r.Target {
	case "reds", "yellows", "greens", "cyans", "blues", "magentas",
		"neutrals", "whites", "blacks", "custom":
	default:
		return fmt.Errorf("selective_color unsupported target %q", r.Target)
	}
	if math.IsNaN(r.HueCenter) || math.IsInf(r.HueCenter, 0) || r.HueCenter < -360 || r.HueCenter > 360 {
		return fmt.Errorf("selective_color hue_center_deg must be in [-360, 360]")
	}
	if math.IsNaN(r.HueRange) || math.IsInf(r.HueRange, 0) || r.HueRange < 0 || r.HueRange > 180 {
		return fmt.Errorf("selective_color hue_range_deg must be in [0, 180]")
	}
	if math.IsNaN(r.HueShift) || math.IsInf(r.HueShift, 0) || r.HueShift < -180 || r.HueShift > 180 {
		return fmt.Errorf("selective_color hue_shift_deg must be in [-180, 180]")
	}
	unitFields := []struct {
		name string
		val  float64
	}{
		{"saturation", r.Saturation},
		{"lightness", r.Lightness},
		{"cyan", r.Cyan},
		{"magenta", r.Magenta},
		{"yellow", r.Yellow},
	}
	for _, f := range unitFields {
		if math.IsNaN(f.val) || math.IsInf(f.val, 0) || f.val < -1 || f.val > 1 {
			return fmt.Errorf("selective_color %s must be in [-1, 1]", f.name)
		}
	}
	return nil
}

func selectiveColorRulesEqual(a, b []SelectiveColorRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func selectiveColorRulesZero(rules []SelectiveColorRule) bool {
	for _, r := range rules {
		if !r.IsZero() {
			return false
		}
	}
	return true
}

func validateSelectiveColorRules(rules []SelectiveColorRule) error {
	if len(rules) > MaxSelectiveColorRules {
		return fmt.Errorf("selective_color supports at most %d rules, got %d", MaxSelectiveColorRules, len(rules))
	}
	for i, rule := range rules {
		if err := rule.Validate(); err != nil {
			return fmt.Errorf("selective_color[%d]: %w", i, err)
		}
	}
	return nil
}

func cosineRamp(t float64) float64 {
	t = clamp01(t)
	return 0.5 * (1.0 - math.Cos(math.Pi*t))
}

func selectiveColorWeight(r, g, b float64, rule SelectiveColorRule) float64 {
	mn := min(r, g, b)
	mx := max(r, g, b)
	switch rule.Target {
	case "whites":
		if mn <= 0.5 {
			return 0
		}
		return cosineRamp((mn - 0.5) * 2.0)
	case "blacks":
		if mx >= 0.5 {
			return 0
		}
		return cosineRamp((0.5 - mx) * 2.0)
	case "neutrals":
		t := 1.0 - (math.Abs(mx-0.5) + math.Abs(mn-0.5))
		if t <= 0 {
			return 0
		}
		return cosineRamp(t)
	}

	var center float64
	switch rule.Target {
	case "reds":
		center = 0.0
	case "yellows":
		center = 60.0
	case "greens":
		center = 120.0
	case "cyans":
		center = 180.0
	case "blues":
		center = 240.0
	case "magentas":
		center = 300.0
	case "custom":
		center = math.Mod(rule.HueCenter, 360.0)
		if center < 0 {
			center += 360.0
		}
	default:
		return 0
	}

	h, s, _ := rgbToHSL(r, g, b)
	if s <= 1e-6 {
		return 0
	}
	hDeg := h * 360.0
	dist := math.Mod(math.Abs(hDeg-center), 360.0)
	if dist > 180.0 {
		dist = 360.0 - dist
	}
	halfRange := rule.effectiveHueRange()
	if dist >= halfRange {
		return 0
	}
	wHue := 0.5 * (1.0 + math.Cos(math.Pi*dist/halfRange))
	wSat := cosineRamp(s / 0.15)
	return wHue * wSat
}

func applySelectiveColorPixel(r, g, b float64, rules []SelectiveColorRule) (float64, float64, float64) {
	// Evaluate band/tonal masks against the input pixel so rules targeting
	// different bands remain orthogonal and don't bleed into each other.
	r0, g0, b0 := r, g, b
	for _, rule := range rules {
		if rule.IsZero() {
			continue
		}
		w := selectiveColorWeight(r0, g0, b0, rule)
		if w <= 1e-9 {
			continue
		}
		if rule.Cyan != 0 || rule.Magenta != 0 || rule.Yellow != 0 {
			const cmyScale = 0.5
			r = clamp01(r - rule.Cyan*w*cmyScale)
			g = clamp01(g - rule.Magenta*w*cmyScale)
			b = clamp01(b - rule.Yellow*w*cmyScale)
		}
		if rule.HueShift != 0 || rule.Saturation != 0 || rule.Lightness != 0 {
			h, s, l := rgbToHSL(r, g, b)
			if rule.HueShift != 0 {
				h = math.Mod(h+(rule.HueShift/360.0)*w, 1.0)
				if h < 0 {
					h += 1.0
				}
			}
			if rule.Saturation != 0 {
				s = clamp01(s * (1.0 + rule.Saturation*w))
			}
			if rule.Lightness != 0 {
				l = clamp01(l + rule.Lightness*w)
			}
			r, g, b = hslToRGB(h, s, l)
		}
	}
	return r, g, b
}

// ---------------------------------------------------------------------------
// Adobe .cube 1D / 3D LUT Parser, Cache, and Tetrahedral Interpolation
// ---------------------------------------------------------------------------

// CubeLUT holds a parsed Adobe .cube 1D or 3D color lookup table.
// For 3D LUTs, Table is indexed in Adobe .cube order (Red varies fastest,
// Blue varies slowest): idx = (b*Size + g)*Size + r.
type CubeLUT struct {
	Title     string
	Is3D      bool
	Size      int
	DomainMin [3]float64
	DomainMax [3]float64
	Table     [][3]float64
}

// ParseCubeLUT parses an Adobe .cube format string supporting both 3D
// (LUT_3D_SIZE 2..65) and 1D (LUT_1D_SIZE 2..4096) LUTs, DOMAIN_MIN/MAX,
// TITLE, and # comments.
func ParseCubeLUT(data string) (*CubeLUT, error) {
	lut := &CubeLUT{
		DomainMin: [3]float64{0, 0, 0},
		DomainMax: [3]float64{1, 1, 1},
	}
	var has1D, has3D bool
	scanner := bufio.NewScanner(strings.NewReader(data))
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Handle TITLE before stripping inline '#' so titles containing '#' survive.
		upperPrefix := strings.ToUpper(line)
		if strings.HasPrefix(upperPrefix, "TITLE") && (len(line) == 5 || line[5] == ' ' || line[5] == '\t') {
			rest := strings.TrimSpace(line[5:])
			if len(rest) >= 2 && rest[0] == '"' && rest[len(rest)-1] == '"' {
				rest = rest[1 : len(rest)-1]
			}
			lut.Title = rest
			continue
		}
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
			if line == "" {
				continue
			}
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		key := strings.ToUpper(fields[0])
		switch key {
		case "LUT_3D_SIZE":
			if has3D || has1D {
				return nil, fmt.Errorf("cube lut line %d: duplicate or conflicting LUT size declaration", lineNum)
			}
			if len(fields) != 2 {
				return nil, fmt.Errorf("cube lut line %d: LUT_3D_SIZE expects 1 integer argument", lineNum)
			}
			n, err := strconv.Atoi(fields[1])
			if err != nil || n < MinLUT3DSize || n > MaxLUT3DSize {
				return nil, fmt.Errorf("cube lut line %d: LUT_3D_SIZE must be in [%d, %d]", lineNum, MinLUT3DSize, MaxLUT3DSize)
			}
			has3D = true
			lut.Is3D = true
			lut.Size = n
			lut.Table = make([][3]float64, 0, n*n*n)
		case "LUT_1D_SIZE":
			if has3D || has1D {
				return nil, fmt.Errorf("cube lut line %d: duplicate or conflicting LUT size declaration", lineNum)
			}
			if len(fields) != 2 {
				return nil, fmt.Errorf("cube lut line %d: LUT_1D_SIZE expects 1 integer argument", lineNum)
			}
			n, err := strconv.Atoi(fields[1])
			if err != nil || n < MinLUT1DSize || n > MaxLUT1DSize {
				return nil, fmt.Errorf("cube lut line %d: LUT_1D_SIZE must be in [%d, %d]", lineNum, MinLUT1DSize, MaxLUT1DSize)
			}
			has1D = true
			lut.Is3D = false
			lut.Size = n
			lut.Table = make([][3]float64, 0, n)
		case "DOMAIN_MIN":
			if len(fields) != 4 {
				return nil, fmt.Errorf("cube lut line %d: DOMAIN_MIN expects 3 floats", lineNum)
			}
			v, err := parseCubeTriplet(fields[1:], lineNum)
			if err != nil {
				return nil, err
			}
			lut.DomainMin = v
		case "DOMAIN_MAX":
			if len(fields) != 4 {
				return nil, fmt.Errorf("cube lut line %d: DOMAIN_MAX expects 3 floats", lineNum)
			}
			v, err := parseCubeTriplet(fields[1:], lineNum)
			if err != nil {
				return nil, err
			}
			lut.DomainMax = v
		default:
			if len(fields) != 3 {
				return nil, fmt.Errorf("cube lut line %d: unexpected token %q", lineNum, fields[0])
			}
			v, err := parseCubeTriplet(fields, lineNum)
			if err != nil {
				return nil, err
			}
			lut.Table = append(lut.Table, v)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("cube lut read error: %w", err)
	}
	if !has1D && !has3D {
		return nil, fmt.Errorf("cube lut missing LUT_1D_SIZE or LUT_3D_SIZE")
	}
	for c := range 3 {
		if lut.DomainMax[c]-lut.DomainMin[c] <= 1e-12 {
			return nil, fmt.Errorf("cube lut DOMAIN_MAX[%d] (%g) must be greater than DOMAIN_MIN[%d] (%g)",
				c, lut.DomainMax[c], c, lut.DomainMin[c])
		}
	}
	expected := lut.Size
	if lut.Is3D {
		expected = lut.Size * lut.Size * lut.Size
	}
	if len(lut.Table) != expected {
		return nil, fmt.Errorf("cube lut expected %d entries, got %d", expected, len(lut.Table))
	}
	return lut, nil
}

func parseCubeTriplet(fields []string, lineNum int) ([3]float64, error) {
	var out [3]float64
	for i := range 3 {
		v, err := strconv.ParseFloat(fields[i], 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return out, fmt.Errorf("cube lut line %d: invalid float %q", lineNum, fields[i])
		}
		out[i] = v
	}
	return out, nil
}

type cachedCubeLUT struct {
	modTime int64
	size    int64
	lut     *CubeLUT
}

var cubeLUTFileCache sync.Map // map[string]cachedCubeLUT

// LoadCubeLUTFile loads and parses an Adobe .cube file from disk using a
// thread-safe sync.Map cache invalidated automatically on mtime/size changes.
func LoadCubeLUTFile(path string) (*CubeLUT, error) {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." {
		return nil, fmt.Errorf("cube lut file path is empty")
	}
	st, err := os.Stat(clean)
	if err != nil {
		return nil, fmt.Errorf("cube lut stat %q: %w", clean, err)
	}
	if st.IsDir() {
		return nil, fmt.Errorf("cube lut path %q is a directory", clean)
	}
	mtime := st.ModTime().UnixNano()
	fsize := st.Size()
	if v, ok := cubeLUTFileCache.Load(clean); ok {
		entry := v.(cachedCubeLUT)
		if entry.modTime == mtime && entry.size == fsize && entry.lut != nil {
			return entry.lut, nil
		}
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return nil, fmt.Errorf("cube lut read %q: %w", clean, err)
	}
	lut, err := ParseCubeLUT(string(raw))
	if err != nil {
		return nil, fmt.Errorf("cube lut %q: %w", clean, err)
	}
	cubeLUTFileCache.Store(clean, cachedCubeLUT{
		modTime: mtime,
		size:    fsize,
		lut:     lut,
	})
	return lut, nil
}

// Eval evaluates the CubeLUT at (r, g, b) using exact tetrahedral interpolation
// for 3D LUTs and per-channel linear interpolation for 1D LUTs.
func (lut *CubeLUT) Eval(r, g, b float64) (float64, float64, float64) {
	if lut == nil || lut.Size < 2 || len(lut.Table) == 0 {
		return clamp01(r), clamp01(g), clamp01(b)
	}
	uR := clamp01((r - lut.DomainMin[0]) / (lut.DomainMax[0] - lut.DomainMin[0]))
	uG := clamp01((g - lut.DomainMin[1]) / (lut.DomainMax[1] - lut.DomainMin[1]))
	uB := clamp01((b - lut.DomainMin[2]) / (lut.DomainMax[2] - lut.DomainMin[2]))
	if !lut.Is3D {
		return lut.eval1D(uR, uG, uB)
	}
	return lut.eval3DTetrahedral(uR, uG, uB)
}

func (lut *CubeLUT) eval1D(uR, uG, uB float64) (float64, float64, float64) {
	scale := float64(lut.Size - 1)
	sampleCh := func(u float64, ch int) float64 {
		f := u * scale
		i0 := int(f)
		if i0 >= lut.Size-1 {
			return clamp01(lut.Table[lut.Size-1][ch])
		}
		frac := f - float64(i0)
		v0 := lut.Table[i0][ch]
		v1 := lut.Table[i0+1][ch]
		return clamp01(v0 + frac*(v1-v0))
	}
	return sampleCh(uR, 0), sampleCh(uG, 1), sampleCh(uB, 2)
}

func (lut *CubeLUT) eval3DTetrahedral(uR, uG, uB float64) (float64, float64, float64) {
	n := lut.Size
	scale := float64(n - 1)
	fr := uR * scale
	fg := uG * scale
	fb := uB * scale

	r0 := min(int(fr), n-1)
	g0 := min(int(fg), n-1)
	b0 := min(int(fb), n-1)
	r1 := min(r0+1, n-1)
	g1 := min(g0+1, n-1)
	b1 := min(b0+1, n-1)

	dr := fr - float64(r0)
	dg := fg - float64(g0)
	db := fb - float64(b0)

	tbl := lut.Table
	at := func(ri, gi, bi int) [3]float64 {
		return tbl[(bi*n+gi)*n+ri]
	}

	c000 := at(r0, g0, b0)
	c111 := at(r1, g1, b1)

	var out [3]float64
	if dr >= dg {
		if dg >= db {
			// Tetrahedron 1: dr >= dg >= db
			c100 := at(r1, g0, b0)
			c110 := at(r1, g1, b0)
			w0 := 1.0 - dr
			w1 := dr - dg
			w2 := dg - db
			w3 := db
			for c := range 3 {
				out[c] = w0*c000[c] + w1*c100[c] + w2*c110[c] + w3*c111[c]
			}
		} else if dr >= db {
			// Tetrahedron 2: dr >= db > dg
			c100 := at(r1, g0, b0)
			c101 := at(r1, g0, b1)
			w0 := 1.0 - dr
			w1 := dr - db
			w2 := db - dg
			w3 := dg
			for c := range 3 {
				out[c] = w0*c000[c] + w1*c100[c] + w2*c101[c] + w3*c111[c]
			}
		} else {
			// Tetrahedron 3: db > dr >= dg
			c001 := at(r0, g0, b1)
			c101 := at(r1, g0, b1)
			w0 := 1.0 - db
			w1 := db - dr
			w2 := dr - dg
			w3 := dg
			for c := range 3 {
				out[c] = w0*c000[c] + w1*c001[c] + w2*c101[c] + w3*c111[c]
			}
		}
	} else {
		if dr >= db {
			// Tetrahedron 4: dg > dr >= db
			c010 := at(r0, g1, b0)
			c110 := at(r1, g1, b0)
			w0 := 1.0 - dg
			w1 := dg - dr
			w2 := dr - db
			w3 := db
			for c := range 3 {
				out[c] = w0*c000[c] + w1*c010[c] + w2*c110[c] + w3*c111[c]
			}
		} else if dg >= db {
			// Tetrahedron 5: dg >= db > dr
			c010 := at(r0, g1, b0)
			c011 := at(r0, g1, b1)
			w0 := 1.0 - dg
			w1 := dg - db
			w2 := db - dr
			w3 := dr
			for c := range 3 {
				out[c] = w0*c000[c] + w1*c010[c] + w2*c011[c] + w3*c111[c]
			}
		} else {
			// Tetrahedron 6: db > dg > dr
			c001 := at(r0, g0, b1)
			c011 := at(r0, g1, b1)
			w0 := 1.0 - db
			w1 := db - dg
			w2 := dg - dr
			w3 := dr
			for c := range 3 {
				out[c] = w0*c000[c] + w1*c001[c] + w2*c011[c] + w3*c111[c]
			}
		}
	}
	return clamp01(out[0]), clamp01(out[1]), clamp01(out[2])
}

// ---------------------------------------------------------------------------
// LUT3DSpec
// ---------------------------------------------------------------------------

// LUT3DSpec references an Adobe .cube 3D (or 1D) color LUT either on disk or
// inline, blended with Strength in [0, 1] (default 1.0).
type LUT3DSpec struct {
	File       string  `json:"file,omitempty"`
	InlineCube string  `json:"inline_cube,omitempty"`
	Strength   float64 `json:"strength,omitempty"`
}

func (l *LUT3DSpec) effectiveStrength() float64 {
	if l == nil || l.IsZero() {
		return 0
	}
	if l.Strength == 0 {
		return 1.0
	}
	return l.Strength
}

// Clone returns a deep copy of LUT3DSpec.
func (l *LUT3DSpec) Clone() *LUT3DSpec {
	if l == nil {
		return nil
	}
	cp := *l
	return &cp
}

// Equal reports whether two LUT3DSpec values are identical.
func (l *LUT3DSpec) Equal(other *LUT3DSpec) bool {
	if l == nil || other == nil {
		return l == other
	}
	return l.File == other.File &&
		l.InlineCube == other.InlineCube &&
		l.effectiveStrength() == other.effectiveStrength()
}

// IsZero reports whether LUT3DSpec has no LUT configured.
func (l *LUT3DSpec) IsZero() bool {
	return l == nil || (strings.TrimSpace(l.File) == "" && strings.TrimSpace(l.InlineCube) == "")
}

// Resolve loads or parses the configured CubeLUT.
func (l *LUT3DSpec) Resolve() (*CubeLUT, error) {
	if l.IsZero() {
		return nil, nil
	}
	hasFile := strings.TrimSpace(l.File) != ""
	hasInline := strings.TrimSpace(l.InlineCube) != ""
	if hasFile && hasInline {
		return nil, fmt.Errorf("lut_3d cannot specify both file and inline_cube")
	}
	if hasInline {
		return ParseCubeLUT(l.InlineCube)
	}
	return LoadCubeLUTFile(l.File)
}

// Validate checks LUT3DSpec bounds and verifies that the referenced .cube LUT parses cleanly.
func (l *LUT3DSpec) Validate() error {
	if l == nil {
		return nil
	}
	if math.IsNaN(l.Strength) || math.IsInf(l.Strength, 0) || l.Strength < 0 || l.Strength > 1 {
		return fmt.Errorf("lut_3d.strength must be in [0, 1]")
	}
	if l.IsZero() {
		return nil
	}
	_, err := l.Resolve()
	return err
}
