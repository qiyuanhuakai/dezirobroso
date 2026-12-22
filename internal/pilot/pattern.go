package pilot

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"math"
)

const (
	PatternDots       = "dots"
	PatternStripes    = "stripes"
	PatternChecker    = "checker"
	PatternCrosshatch = "crosshatch"
	PatternScreentone = "screentone"
	PatternSymbol     = "symbol"
	PatternImage      = "image"

	minPatternTileSize = 1.0
	maxPatternTileSize = 1024.0
	minPatternScale    = 0.05
	maxPatternScale    = 32.0
)

// PatternFill defines a seamless repeating procedural, symbol, or image pattern fill.
type PatternFill struct {
	Kind       string           `json:"kind"`
	TileWidth  float64          `json:"tile_width_px"`
	TileHeight float64          `json:"tile_height_px"`
	Scale      float64          `json:"scale,omitempty"`
	Angle      float64          `json:"angle_degrees,omitempty"`
	OffsetX    float64          `json:"offset_x_px,omitempty"`
	OffsetY    float64          `json:"offset_y_px,omitempty"`
	Foreground string           `json:"foreground,omitempty"`
	Background string           `json:"background,omitempty"`
	Density    float64          `json:"density,omitempty"`
	RampStart  float64          `json:"ramp_start,omitempty"`
	RampEnd    float64          `json:"ramp_end,omitempty"`
	RampSpan   float64          `json:"ramp_span_px,omitempty"`
	RampAngle  float64          `json:"ramp_angle_degrees,omitempty"`
	SymbolID   string           `json:"symbol_id,omitempty"`
	Image      *RasterImageSpec `json:"image,omitempty"`
}

// Clone returns a deep copy of PatternFill.
func (p *PatternFill) Clone() *PatternFill {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Image = p.Image.Clone()
	return &cp
}

// Equal reports whether two PatternFill values are structurally and numerically identical.
func (p *PatternFill) Equal(other *PatternFill) bool {
	if p == nil || other == nil {
		return p == other
	}
	return p.Kind == other.Kind &&
		p.TileWidth == other.TileWidth &&
		p.TileHeight == other.TileHeight &&
		p.Scale == other.Scale &&
		p.Angle == other.Angle &&
		p.OffsetX == other.OffsetX &&
		p.OffsetY == other.OffsetY &&
		p.Foreground == other.Foreground &&
		p.Background == other.Background &&
		p.Density == other.Density &&
		p.RampStart == other.RampStart &&
		p.RampEnd == other.RampEnd &&
		p.RampSpan == other.RampSpan &&
		p.RampAngle == other.RampAngle &&
		p.SymbolID == other.SymbolID &&
		p.Image.Equal(other.Image)
}

// Validate checks pattern kind, tile dimensions, scale, angle, offsets, density, colors, symbol, and image.
func (p *PatternFill) Validate() error {
	if p == nil {
		return nil
	}
	switch p.Kind {
	case PatternDots, PatternStripes, PatternChecker, PatternCrosshatch, PatternScreentone, PatternSymbol, PatternImage:
	default:
		return fmt.Errorf("unsupported pattern kind %q", p.Kind)
	}
	if math.IsNaN(p.TileWidth) || math.IsInf(p.TileWidth, 0) || p.TileWidth < minPatternTileSize || p.TileWidth > maxPatternTileSize {
		return fmt.Errorf("pattern tile_width_px must be in [%g, %g]", minPatternTileSize, maxPatternTileSize)
	}
	if math.IsNaN(p.TileHeight) || math.IsInf(p.TileHeight, 0) || p.TileHeight < minPatternTileSize || p.TileHeight > maxPatternTileSize {
		return fmt.Errorf("pattern tile_height_px must be in [%g, %g]", minPatternTileSize, maxPatternTileSize)
	}
	if math.IsNaN(p.Scale) || math.IsInf(p.Scale, 0) || (p.Scale != 0 && (p.Scale < minPatternScale || p.Scale > maxPatternScale)) {
		return fmt.Errorf("pattern scale must be 0 or in [%g, %g]", minPatternScale, maxPatternScale)
	}
	if math.IsNaN(p.Angle) || math.IsInf(p.Angle, 0) || p.Angle < -360 || p.Angle > 360 {
		return fmt.Errorf("pattern angle_degrees must be in [-360, 360]")
	}
	if !finiteCoord(p.OffsetX) || !finiteCoord(p.OffsetY) {
		return fmt.Errorf("pattern offset coordinates out of range")
	}
	if math.IsNaN(p.Density) || math.IsInf(p.Density, 0) || p.Density < 0 || p.Density > 1 {
		return fmt.Errorf("pattern density must be in [0, 1]")
	}
	if math.IsNaN(p.RampStart) || math.IsInf(p.RampStart, 0) || p.RampStart < 0 || p.RampStart > 1 {
		return fmt.Errorf("pattern ramp_start must be in [0, 1]")
	}
	if math.IsNaN(p.RampEnd) || math.IsInf(p.RampEnd, 0) || p.RampEnd < 0 || p.RampEnd > 1 {
		return fmt.Errorf("pattern ramp_end must be in [0, 1]")
	}
	if math.IsNaN(p.RampSpan) || math.IsInf(p.RampSpan, 0) || (p.RampSpan != 0 && (p.RampSpan < 1 || p.RampSpan > float64(PathCoordinateLimit*2))) {
		return fmt.Errorf("pattern ramp_span_px must be 0 or in [1, %d]", PathCoordinateLimit*2)
	}
	if math.IsNaN(p.RampAngle) || math.IsInf(p.RampAngle, 0) || p.RampAngle < -360 || p.RampAngle > 360 {
		return fmt.Errorf("pattern ramp_angle_degrees must be in [-360, 360]")
	}
	if p.Foreground != "" {
		if _, err := parseColor(p.Foreground); err != nil {
			return fmt.Errorf("pattern foreground: %w", err)
		}
	}
	if p.Background != "" {
		if _, err := parseColor(p.Background); err != nil {
			return fmt.Errorf("pattern background: %w", err)
		}
	}
	switch p.Kind {
	case PatternSymbol:
		if p.SymbolID == "" || len(p.SymbolID) > 128 {
			return fmt.Errorf("symbol pattern requires a non-empty symbol_id (max 128 chars)")
		}
		if p.Image != nil {
			return fmt.Errorf("symbol pattern cannot also specify image")
		}
	case PatternImage:
		if p.Image == nil {
			return fmt.Errorf("image pattern requires an image spec")
		}
		if err := p.Image.Validate(); err != nil {
			return fmt.Errorf("image pattern: %w", err)
		}
		if p.SymbolID != "" {
			return fmt.Errorf("image pattern cannot also specify symbol_id")
		}
	default:
		if p.SymbolID != "" || p.Image != nil {
			return fmt.Errorf("procedural pattern %q cannot specify symbol_id or image", p.Kind)
		}
	}
	return nil
}

// ResolvePalette returns a cloned PatternFill with "$token" foreground/background colors resolved.
func (p *PatternFill) ResolvePalette(palette map[string]string) (*PatternFill, error) {
	if p == nil {
		return nil, nil
	}
	out := p.Clone()
	if out.Foreground != "" {
		resolved, err := resolvePaletteColor(palette, out.Foreground)
		if err != nil {
			return nil, fmt.Errorf("pattern foreground: %w", err)
		}
		out.Foreground = resolved
	}
	if out.Background != "" {
		resolved, err := resolvePaletteColor(palette, out.Background)
		if err != nil {
			return nil, fmt.Errorf("pattern background: %w", err)
		}
		out.Background = resolved
	}
	return out, nil
}

// Transform returns a deep copy of p with its offset, scale, and angle transformed deterministically.
func (p *PatternFill) Transform(fn func(x, y float64) (float64, float64), scaleFactor float64, rotDeg float64, flipAxis string) *PatternFill {
	if p == nil {
		return nil
	}
	out := p.Clone()
	if fn != nil {
		out.OffsetX, out.OffsetY = fn(out.OffsetX, out.OffsetY)
	}
	if scaleFactor > 0 && scaleFactor != 1 {
		baseScale := out.Scale
		if baseScale == 0 {
			baseScale = 1.0
		}
		out.Scale = dryClampFloat(baseScale*scaleFactor, minPatternScale, maxPatternScale)
		if out.RampSpan > 0 {
			out.RampSpan = dryClampFloat(out.RampSpan*scaleFactor, 1, float64(PathCoordinateLimit*2))
		}
	}
	if rotDeg != 0 || flipAxis != "" {
		out.Angle = dryTransformAbsAngle(out.Angle, rotDeg, flipAxis)
		if out.RampStart != 0 || out.RampEnd != 0 || out.RampAngle != 0 {
			out.RampAngle = dryTransformAbsAngle(out.RampAngle, rotDeg, flipAxis)
		}
	}
	return out
}

// PreparedPattern holds a pre-rendered seamless tile and inverse-transform parameters
// for fast deterministic rotated repeating sampling.
type PreparedPattern struct {
	tile    *image.RGBA64
	tileW   int
	tileH   int
	offsetX float64
	offsetY float64
	invW    float64 // tile pixel columns per output scaled pixel
	invH    float64 // tile pixel rows per output scaled pixel
	cos     float64
	sin     float64
	nearest bool

	// Directional screentone/procedural ramp fields (zero-cost when rampEnabled is false).
	rampEnabled bool
	kind        string
	fg          color.RGBA64
	bg          color.RGBA64
	periodX     float64
	periodY     float64
	rampStart   float64
	rampEnd     float64
	rampInvSpan float64
	rampCos     float64
	rampSin     float64
}

func (p *PatternFill) hasDirectionalRamp() bool {
	if p == nil || (p.RampStart == 0 && p.RampEnd == 0) {
		return false
	}
	switch p.Kind {
	case PatternScreentone, PatternDots, PatternStripes, PatternCrosshatch:
		return true
	default:
		return false
	}
}

// PreparePattern prepares a seamless tile and sampling parameters at the given render scale.
// For PatternSymbol, pass the pre-rendered symbol tile as tileImg.
// For PatternImage, tileImg may be nil (decoded automatically from p.Image).
// For procedural patterns, tileImg may be nil (synthesized deterministically).
func (p *PatternFill) PreparePattern(tileImg *image.RGBA64, scale int) (*PreparedPattern, error) {
	if p == nil {
		return nil, fmt.Errorf("pattern fill is nil")
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	sc := float64(max(1, scale))
	effScale := p.Scale
	if effScale == 0 {
		effScale = 1.0
	}

	if tileImg == nil && p.hasDirectionalRamp() {
		fg, err := parsePatternColor(p.Foreground, true)
		if err != nil {
			return nil, err
		}
		bg, err := parsePatternColor(p.Background, false)
		if err != nil {
			return nil, err
		}
		periodX := p.TileWidth * effScale * sc
		periodY := p.TileHeight * effScale * sc
		if periodX <= 1e-6 || periodY <= 1e-6 {
			return nil, fmt.Errorf("pattern tile period is too small")
		}
		rampSpan := p.RampSpan
		if rampSpan == 0 {
			rampSpan = p.TileHeight * 4.0
		}
		scaledSpan := rampSpan * effScale * sc
		if scaledSpan <= 1e-6 {
			return nil, fmt.Errorf("pattern ramp span is too small")
		}
		sin, cos := math.Sincos(p.Angle * math.Pi / 180.0)
		rSin, rCos := math.Sincos(p.RampAngle * math.Pi / 180.0)
		return &PreparedPattern{
			offsetX:     p.OffsetX * sc,
			offsetY:     p.OffsetY * sc,
			cos:         cos,
			sin:         sin,
			rampEnabled: true,
			kind:        p.Kind,
			fg:          fg,
			bg:          bg,
			periodX:     periodX,
			periodY:     periodY,
			rampStart:   p.RampStart,
			rampEnd:     p.RampEnd,
			rampInvSpan: 1.0 / scaledSpan,
			rampCos:     rCos,
			rampSin:     rSin,
		}, nil
	}

	var tile *image.RGBA64
	nearest := false
	if tileImg != nil {
		if tileImg.Bounds().Empty() {
			return nil, fmt.Errorf("pattern tile image is empty")
		}
		tile = tileImg
		if p.Image != nil && p.Image.Filter == ImageFilterNearest {
			nearest = true
		}
	} else {
		switch p.Kind {
		case PatternSymbol:
			return nil, fmt.Errorf("symbol pattern %q requires a pre-rendered tile image", p.SymbolID)
		case PatternImage:
			nrgba, err := p.Image.Decode()
			if err != nil {
				return nil, err
			}
			tile = nrgbaToRGBA64Tile(nrgba)
			nearest = p.Image.Filter == ImageFilterNearest
		default:
			var err error
			tile, err = p.synthesizeProceduralTile(max(1, scale))
			if err != nil {
				return nil, err
			}
		}
	}

	tw := tile.Bounds().Dx()
	th := tile.Bounds().Dy()
	periodX := p.TileWidth * effScale * sc
	periodY := p.TileHeight * effScale * sc
	if periodX <= 1e-6 || periodY <= 1e-6 {
		return nil, fmt.Errorf("pattern tile period is too small")
	}

	sin, cos := math.Sincos(p.Angle * math.Pi / 180.0)
	return &PreparedPattern{
		tile:    tile,
		tileW:   tw,
		tileH:   th,
		offsetX: p.OffsetX * sc,
		offsetY: p.OffsetY * sc,
		invW:    float64(tw) / periodX,
		invH:    float64(th) / periodY,
		cos:     cos,
		sin:     sin,
		nearest: nearest,
	}, nil
}

// Sample evaluates the premultiplied 16-bit RGBA64 color at output raster pixel (px, py)
// using rotated, offset, periodically wrapped bilinear or nearest sampling.
func (pp *PreparedPattern) Sample(px, py int) color.RGBA64 {
	if pp == nil {
		return color.RGBA64{}
	}
	if pp.rampEnabled {
		return pp.sampleRamped(px, py)
	}
	if pp.tile == nil || pp.tileW <= 0 || pp.tileH <= 0 {
		return color.RGBA64{}
	}
	dx := (float64(px) + 0.5) - pp.offsetX
	dy := (float64(py) + 0.5) - pp.offsetY
	// Inverse rotate by -Angle.
	lx := dx*pp.cos + dy*pp.sin
	ly := -dx*pp.sin + dy*pp.cos

	u := lx * pp.invW
	v := ly * pp.invH

	if pp.nearest {
		ix := wrapModInt(int(math.Floor(u)), pp.tileW)
		iy := wrapModInt(int(math.Floor(v)), pp.tileH)
		return pp.tilePixel(ix, iy)
	}

	// Premultiplied bilinear sampling with seamless periodic wrap.
	fx := u - 0.5
	fy := v - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	ix0 := wrapModInt(x0, pp.tileW)
	iy0 := wrapModInt(y0, pp.tileH)
	ix1 := ix0 + 1
	if ix1 >= pp.tileW {
		ix1 = 0
	}
	iy1 := iy0 + 1
	if iy1 >= pp.tileH {
		iy1 = 0
	}

	c00 := pp.tilePixel(ix0, iy0)
	c10 := pp.tilePixel(ix1, iy0)
	c01 := pp.tilePixel(ix0, iy1)
	c11 := pp.tilePixel(ix1, iy1)

	w00 := (1.0 - tx) * (1.0 - ty)
	w10 := tx * (1.0 - ty)
	w01 := (1.0 - tx) * ty
	w11 := tx * ty

	a := clampU16Float(w00*float64(c00.A) + w10*float64(c10.A) + w01*float64(c01.A) + w11*float64(c11.A))
	r := min(a, clampU16Float(w00*float64(c00.R)+w10*float64(c10.R)+w01*float64(c01.R)+w11*float64(c11.R)))
	g := min(a, clampU16Float(w00*float64(c00.G)+w10*float64(c10.G)+w01*float64(c01.G)+w11*float64(c11.G)))
	b := min(a, clampU16Float(w00*float64(c00.B)+w10*float64(c10.B)+w01*float64(c01.B)+w11*float64(c11.B)))
	return color.RGBA64{R: r, G: g, B: b, A: a}
}

func (pp *PreparedPattern) sampleRamped(px, py int) color.RGBA64 {
	// 2x2 subpixel supersampling evaluates smoothly graduated screentone/dots/stripes/crosshatch density.
	const ss = 2
	const invSS = 1.0 / float64(ss)
	const invSamples = 1.0 / float64(ss*ss)

	var cov float64
	for sy := range ss {
		sdy := (float64(py) + (float64(sy)+0.5)*invSS) - pp.offsetY
		for sx := range ss {
			sdx := (float64(px) + (float64(sx)+0.5)*invSS) - pp.offsetX
			rampProj := sdx*pp.rampCos + sdy*pp.rampSin
			t := clamp01(rampProj * pp.rampInvSpan)
			density := pp.rampStart + t*(pp.rampEnd-pp.rampStart)
			if density <= 1e-6 {
				continue
			}
			if density >= 1.0-1e-6 {
				cov += invSamples
				continue
			}
			lx := sdx*pp.cos + sdy*pp.sin
			ly := -sdx*pp.sin + sdy*pp.cos
			uRaw := lx / pp.periodX
			vRaw := ly / pp.periodY
			u := uRaw - math.Floor(uRaw)
			v := vRaw - math.Floor(vRaw)
			if patternSampleMask(pp.kind, u, v, pp.periodX, pp.periodY, density) {
				cov += invSamples
			}
		}
	}

	inv := 1.0 - cov
	a := clampU16Float(float64(pp.bg.A)*inv + float64(pp.fg.A)*cov)
	r := min(a, clampU16Float(float64(pp.bg.R)*inv+float64(pp.fg.R)*cov))
	g := min(a, clampU16Float(float64(pp.bg.G)*inv+float64(pp.fg.G)*cov))
	b := min(a, clampU16Float(float64(pp.bg.B)*inv+float64(pp.fg.B)*cov))
	return color.RGBA64{R: r, G: g, B: b, A: a}
}

func (pp *PreparedPattern) tilePixel(ix, iy int) color.RGBA64 {
	b := pp.tile.Bounds()
	off := pp.tile.PixOffset(b.Min.X+ix, b.Min.Y+iy)
	p := pp.tile.Pix[off : off+8 : off+8]
	return color.RGBA64{
		R: binary.BigEndian.Uint16(p[0:2]),
		G: binary.BigEndian.Uint16(p[2:4]),
		B: binary.BigEndian.Uint16(p[4:6]),
		A: binary.BigEndian.Uint16(p[6:8]),
	}
}

func wrapModInt(v, m int) int {
	r := v % m
	if r < 0 {
		r += m
	}
	return r
}

func nrgbaToRGBA64Tile(src *image.NRGBA) *image.RGBA64 {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA64(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			sOff := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			sp := src.Pix[sOff : sOff+4 : sOff+4]
			a16 := uint16(sp[3]) * 257
			r16 := mul16(uint16(sp[0])*257, a16)
			g16 := mul16(uint16(sp[1])*257, a16)
			b16 := mul16(uint16(sp[2])*257, a16)
			dOff := dst.PixOffset(x, y)
			dp := dst.Pix[dOff : dOff+8 : dOff+8]
			binary.BigEndian.PutUint16(dp[0:2], r16)
			binary.BigEndian.PutUint16(dp[2:4], g16)
			binary.BigEndian.PutUint16(dp[4:6], b16)
			binary.BigEndian.PutUint16(dp[6:8], a16)
		}
	}
	return dst
}

func parsePatternColor(hex string, defaultOpaque bool) (color.RGBA64, error) {
	if hex == "" {
		if defaultOpaque {
			return color.RGBA64{R: 0, G: 0, B: 0, A: 65535}, nil
		}
		return color.RGBA64{}, nil
	}
	rgb, err := parseColor(hex)
	if err != nil {
		return color.RGBA64{}, err
	}
	return color.RGBA64{
		R: uint16(rgb>>16) * 257,
		G: uint16((rgb>>8)&255) * 257,
		B: uint16(rgb&255) * 257,
		A: 65535,
	}, nil
}

func (p *PatternFill) synthesizeProceduralTile(scale int) (*image.RGBA64, error) {
	fg, err := parsePatternColor(p.Foreground, true)
	if err != nil {
		return nil, err
	}
	bg, err := parsePatternColor(p.Background, false)
	if err != nil {
		return nil, err
	}
	density := p.Density
	if density == 0 {
		density = 0.5
	}

	effScale := p.Scale
	if effScale == 0 {
		effScale = 1.0
	}
	tw := max(2, int(math.Round(p.TileWidth*effScale*float64(scale))))
	th := max(2, int(math.Round(p.TileHeight*effScale*float64(scale))))
	if tw > 2048 {
		tw = 2048
	}
	if th > 2048 {
		th = 2048
	}

	tile := image.NewRGBA64(image.Rect(0, 0, tw, th))
	twF := float64(tw)
	thF := float64(th)

	// 2x2 subpixel supersampling inside each tile pixel yields clean anti-aliased edges
	// with exact periodicity across tile boundaries.
	const ss = 2
	const invSS = 1.0 / float64(ss)
	const invSamples = 1.0 / float64(ss*ss)

	for y := range th {
		for x := range tw {
			var cov float64
			for sy := range ss {
				v := (float64(y) + (float64(sy)+0.5)*invSS) / thF
				for sx := range ss {
					u := (float64(x) + (float64(sx)+0.5)*invSS) / twF
					if patternSampleMask(p.Kind, u, v, twF, thF, density) {
						cov += invSamples
					}
				}
			}
			// Premultiplied lerp between bg and fg by coverage cov in [0, 1].
			inv := 1.0 - cov
			a := clampU16Float(float64(bg.A)*inv + float64(fg.A)*cov)
			r := min(a, clampU16Float(float64(bg.R)*inv+float64(fg.R)*cov))
			g := min(a, clampU16Float(float64(bg.G)*inv+float64(fg.G)*cov))
			b := min(a, clampU16Float(float64(bg.B)*inv+float64(fg.B)*cov))
			off := tile.PixOffset(x, y)
			dp := tile.Pix[off : off+8 : off+8]
			binary.BigEndian.PutUint16(dp[0:2], r)
			binary.BigEndian.PutUint16(dp[2:4], g)
			binary.BigEndian.PutUint16(dp[4:6], b)
			binary.BigEndian.PutUint16(dp[6:8], a)
		}
	}
	return tile, nil
}

func periodicDelta(a, b float64) float64 {
	d := math.Abs(a - b)
	if d > 0.5 {
		d = 1.0 - d
	}
	return d
}

func patternSampleMask(kind string, u, v, tw, th, density float64) bool {
	switch kind {
	case PatternDots:
		// Single centered circular dot per tile; area fraction = density.
		dx := periodicDelta(u, 0.5) * tw
		dy := periodicDelta(v, 0.5) * th
		radius := math.Sqrt(density * tw * th / math.Pi)
		return dx*dx+dy*dy <= radius*radius
	case PatternScreentone:
		// Classic staggered 45-degree halftone dot screen (2 dots per tile at (0.25,0.25) & (0.75,0.75)).
		// For density <= 0.5: dark circular dots; for density > 0.5: inverted light holes at (0.75,0.25) & (0.25,0.75).
		if density <= 0.5 {
			r2 := density * tw * th / (2.0 * math.Pi)
			d1x, d1y := periodicDelta(u, 0.25)*tw, periodicDelta(v, 0.25)*th
			if d1x*d1x+d1y*d1y <= r2 {
				return true
			}
			d2x, d2y := periodicDelta(u, 0.75)*tw, periodicDelta(v, 0.75)*th
			return d2x*d2x+d2y*d2y <= r2
		}
		invD := 1.0 - density
		r2 := invD * tw * th / (2.0 * math.Pi)
		d1x, d1y := periodicDelta(u, 0.75)*tw, periodicDelta(v, 0.25)*th
		if d1x*d1x+d1y*d1y <= r2 {
			return false
		}
		d2x, d2y := periodicDelta(u, 0.25)*tw, periodicDelta(v, 0.75)*th
		return d2x*d2x+d2y*d2y > r2
	case PatternStripes:
		return u < density
	case PatternChecker:
		return (u < 0.5) != (v < 0.5)
	case PatternCrosshatch:
		// Line width fraction w satisfies 2*w - w^2 = density -> w = 1 - sqrt(1 - density).
		w := 1.0 - math.Sqrt(max(0, 1.0-density))
		half := w * 0.5
		return periodicDelta(u, 0.5) <= half || periodicDelta(v, 0.5) <= half
	default:
		return false
	}
}
