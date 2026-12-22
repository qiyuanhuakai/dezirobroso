package pilot

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	ArtBrushStretch = "stretch"
	ArtBrushRepeat  = "repeat"

	minArtBrushWidth   = 0.5
	maxArtBrushWidth   = 512.0
	maxArtBrushRepeats = 256
)

// ArtBrushSpec deforms vector contours of a reusable symbol continuously along a target path.
type ArtBrushSpec struct {
	Path          string    `json:"path"`
	SymbolID      string    `json:"symbol_id"`
	Mode          string    `json:"mode,omitempty"`
	Width         float64   `json:"width_px,omitempty"`
	FlipNormal    bool      `json:"flip_normal,omitempty"`
	PressureWidth []float64 `json:"pressure_width,omitempty"`
}

// Clone returns a deep copy of ArtBrushSpec.
func (a *ArtBrushSpec) Clone() *ArtBrushSpec {
	if a == nil {
		return nil
	}
	cp := *a
	if a.PressureWidth != nil {
		cp.PressureWidth = slices.Clone(a.PressureWidth)
	}
	return &cp
}

// Equal reports whether two ArtBrushSpec values are structurally and numerically identical.
func (a *ArtBrushSpec) Equal(other *ArtBrushSpec) bool {
	if a == nil || other == nil {
		return a == other
	}
	return a.Path == other.Path &&
		a.SymbolID == other.SymbolID &&
		a.Mode == other.Mode &&
		a.Width == other.Width &&
		a.FlipNormal == other.FlipNormal &&
		slices.Equal(a.PressureWidth, other.PressureWidth)
}

// Validate checks target path, symbol_id, mode, width_px, and pressure_width.
func (a *ArtBrushSpec) Validate() error {
	if a == nil {
		return nil
	}
	if a.Path == "" {
		return fmt.Errorf("art brush requires a path")
	}
	if _, err := parseContours(a.Path, true); err != nil {
		return fmt.Errorf("invalid art brush path: %w", err)
	}
	if a.SymbolID == "" || len(a.SymbolID) > 128 {
		return fmt.Errorf("art brush requires a non-empty symbol_id (max 128 chars)")
	}
	switch a.Mode {
	case "", ArtBrushStretch, ArtBrushRepeat:
	default:
		return fmt.Errorf("unsupported art brush mode %q", a.Mode)
	}
	if math.IsNaN(a.Width) || math.IsInf(a.Width, 0) ||
		(a.Width != 0 && (a.Width < minArtBrushWidth || a.Width > maxArtBrushWidth)) {
		return fmt.Errorf("art brush width_px must be 0 or in [%g, %g]", minArtBrushWidth, maxArtBrushWidth)
	}
	if len(a.PressureWidth) != 0 {
		if len(a.PressureWidth) < 2 || len(a.PressureWidth) > 64 {
			return fmt.Errorf("art brush pressure_width requires 2–64 entries")
		}
		for i, w := range a.PressureWidth {
			if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 || w > 2.0 {
				return fmt.Errorf("art brush pressure_width[%d] must be in [0, 2]", i)
			}
		}
	}
	return nil
}

// Transform returns a deep copy of a with its target path and width transformed deterministically.
func (a *ArtBrushSpec) Transform(fn func(x, y float64) (float64, float64), scaleFactor float64) (*ArtBrushSpec, error) {
	if a == nil {
		return nil, nil
	}
	out := a.Clone()
	if a.Path != "" && fn != nil {
		transformed, err := mapPathPoints(a.Path, "transformed", func(p PathPoint) (float64, float64) {
			return fn(float64(p.X), float64(p.Y))
		})
		if err != nil {
			return nil, err
		}
		out.Path = transformed
	}
	if scaleFactor > 0 && scaleFactor != 1 && out.Width > 0 {
		out.Width = dryClampFloat(out.Width*scaleFactor, minArtBrushWidth, maxArtBrushWidth)
	}
	return out, nil
}

func (a *ArtBrushSpec) pressureMult(t float64) float64 {
	n := len(a.PressureWidth)
	if n < 2 {
		return 1.0
	}
	t = clamp01(t)
	pos := t * float64(n-1)
	idx := int(math.Floor(pos))
	if idx >= n-1 {
		return a.PressureWidth[n-1]
	}
	frac := pos - float64(idx)
	return a.PressureWidth[idx] + frac*(a.PressureWidth[idx+1]-a.PressureWidth[idx])
}

// frenetSpine stores a flattened path with arc-length table and smoothed per-vertex tangents.
type frenetSpine struct {
	pts      []vec2
	tangents []vec2
	cumLen   []float64
	totalLen float64
}

func buildFrenetSpine(pathData string) (*frenetSpine, error) {
	subpaths, err := flattenPathSubpathsFloat(pathData, 0.2)
	if err != nil {
		return nil, err
	}
	// Pick the longest subpath (or concatenate if single contour) for continuous Frenet frame.
	var best *flatSubpath
	var bestLen float64
	for i := range subpaths {
		sp := &subpaths[i]
		pts := sp.pts
		if len(pts) < 2 {
			continue
		}
		var l float64
		for j := 1; j < len(pts); j++ {
			l += distVec2(pts[j-1], pts[j])
		}
		if sp.closed {
			l += distVec2(pts[len(pts)-1], pts[0])
		}
		if l > bestLen {
			bestLen = l
			best = sp
		}
	}
	if best == nil || bestLen <= 1e-6 {
		return nil, fmt.Errorf("art brush target path has zero length")
	}

	pts := slices.Clone(best.pts)
	if best.closed {
		pts = append(pts, best.pts[0])
	}
	n := len(pts)
	cum := make([]float64, n)
	for i := 1; i < n; i++ {
		cum[i] = cum[i-1] + distVec2(pts[i-1], pts[i])
	}
	total := cum[n-1]
	if total <= 1e-6 {
		return nil, fmt.Errorf("art brush target path has zero length")
	}

	tangents := make([]vec2, n)
	for i := range n {
		var tx, ty float64
		if i > 0 {
			d := unitDirVec2(pts[i-1], pts[i])
			tx += d.x
			ty += d.y
		}
		if i < n-1 {
			d := unitDirVec2(pts[i], pts[i+1])
			tx += d.x
			ty += d.y
		}
		if best.closed && (i == 0 || i == n-1) {
			d0 := unitDirVec2(pts[n-2], pts[n-1])
			d1 := unitDirVec2(pts[0], pts[1])
			tx = d0.x + d1.x
			ty = d0.y + d1.y
		}
		l := math.Hypot(tx, ty)
		if l <= 1e-9 {
			if i < n-1 {
				tangents[i] = unitDirVec2(pts[i], pts[i+1])
			} else {
				tangents[i] = unitDirVec2(pts[i-1], pts[i])
			}
		} else {
			tangents[i] = vec2{tx / l, ty / l}
		}
	}
	return &frenetSpine{
		pts:      pts,
		tangents: tangents,
		cumLen:   cum,
		totalLen: total,
	}, nil
}

func (f *frenetSpine) sample(u float64, flipNormal bool) (pos, norm vec2) {
	if u <= 0 {
		t := f.tangents[0]
		pos = f.pts[0].add(t.mul(u))
		norm = vec2{-t.y, t.x}
	} else if u >= f.totalLen {
		last := len(f.pts) - 1
		t := f.tangents[last]
		pos = f.pts[last].add(t.mul(u - f.totalLen))
		norm = vec2{-t.y, t.x}
	} else {
		lo, hi := 0, len(f.pts)-1
		for lo+1 < hi {
			mid := (lo + hi) / 2
			if f.cumLen[mid] <= u {
				lo = mid
			} else {
				hi = mid
			}
		}
		segLen := f.cumLen[hi] - f.cumLen[lo]
		frac := 0.0
		if segLen > 1e-12 {
			frac = (u - f.cumLen[lo]) / segLen
		}
		a, b := f.pts[lo], f.pts[hi]
		pos = vec2{a.x + frac*(b.x-a.x), a.y + frac*(b.y-a.y)}
		ta, tb := f.tangents[lo], f.tangents[hi]
		tx := ta.x + frac*(tb.x-ta.x)
		ty := ta.y + frac*(tb.y-ta.y)
		tl := math.Hypot(tx, ty)
		if tl <= 1e-9 {
			d := unitDirVec2(a, b)
			tx, ty = d.x, d.y
		} else {
			tx /= tl
			ty /= tl
		}
		norm = vec2{-ty, tx}
	}
	if flipNormal {
		norm = norm.mul(-1)
	}
	return pos, norm
}

// CompileArtBrushPaths continuously bends every vector contour in symbolPaths along
// spec.Path's Frenet frame (pos(u) + v * normal(u)) in either "stretch" or "repeat" mode.
// The returned slice has the same length as symbolPaths so each entry preserves 1-to-1
// correspondence with its source symbol mark's styling.
func CompileArtBrushPaths(spec *ArtBrushSpec, symbolPaths []string, symbolBounds BoundsInfo) ([]string, error) {
	if spec == nil {
		return nil, fmt.Errorf("art brush spec is nil")
	}
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	if len(symbolPaths) == 0 {
		return nil, fmt.Errorf("art brush requires at least one symbol path")
	}
	if symbolBounds.Empty || symbolBounds.Width <= 1e-6 || symbolBounds.Height <= 1e-6 {
		return nil, fmt.Errorf("art brush requires non-empty symbol bounds with positive width and height")
	}

	spine, err := buildFrenetSpine(spec.Path)
	if err != nil {
		return nil, err
	}

	targetWidth := spec.Width
	if targetWidth == 0 {
		targetWidth = symbolBounds.Height
	}
	scaleV := targetWidth / symbolBounds.Height
	midY := 0.5 * (symbolBounds.MinY + symbolBounds.MaxY)

	mode := spec.Mode
	if mode == "" {
		mode = ArtBrushStretch
	}

	repeats := 1
	tileLen := spine.totalLen
	if mode == ArtBrushRepeat {
		naturalTileLen := symbolBounds.Width * scaleV
		if naturalTileLen > 1e-6 {
			repeats = max(1, min(maxArtBrushRepeats, int(math.Round(spine.totalLen/naturalTileLen))))
		}
		tileLen = spine.totalLen / float64(repeats)
	}

	// Subdivide symbol edges finely enough so straight segments bend smoothly along tight curves.
	symMaxStep := max(0.5, min(symbolBounds.Width/24.0, symbolBounds.Width*0.1))

	results := make([]string, len(symbolPaths))
	for pi, symPath := range symbolPaths {
		if strings.TrimSpace(symPath) == "" {
			results[pi] = ""
			continue
		}
		subpaths, err := flattenPathSubpathsFloat(symPath, 0.2)
		if err != nil {
			return nil, fmt.Errorf("art brush symbol path[%d]: %w", pi, err)
		}
		var out strings.Builder
		for rep := range repeats {
			uBase := float64(rep) * tileLen
			for _, sp := range subpaths {
				dense := subdividePolylineMaxStep(sp.pts, sp.closed, symMaxStep)
				if len(dense) < 2 {
					continue
				}
				mapped := make([]vec2, len(dense))
				for i, pt := range dense {
					uNorm := (pt.x - symbolBounds.MinX) / symbolBounds.Width
					u := uBase + uNorm*tileLen
					tGlobal := clamp01(u / spine.totalLen)
					v := (pt.y - midY) * scaleV * spec.pressureMult(tGlobal)
					pos, norm := spine.sample(u, spec.FlipNormal)
					mapped[i] = pos.add(norm.mul(v))
				}
				if sp.closed {
					if err := formatClosedArtContour(&out, mapped); err != nil {
						return nil, err
					}
				} else {
					if err := formatOpenArtContour(&out, mapped); err != nil {
						return nil, err
					}
				}
			}
		}
		results[pi] = out.String()
	}
	return results, nil
}

func formatClosedArtContour(out *strings.Builder, pts []vec2) error {
	if len(pts) < 3 {
		return nil
	}
	for i, p := range pts {
		if !validPathPoint(p.x, p.y) {
			return fmt.Errorf("art brush coordinates exceed ±%d px", PathCoordinateLimit)
		}
		if i == 0 {
			if out.Len() > 0 {
				out.WriteByte(' ')
			}
			out.WriteString("M ")
		} else {
			out.WriteString(" L ")
		}
		out.WriteString(fmtPathNum(p.x))
		out.WriteByte(' ')
		out.WriteString(fmtPathNum(p.y))
	}
	out.WriteString(" Z")
	return nil
}

func formatOpenArtContour(out *strings.Builder, pts []vec2) error {
	if len(pts) < 2 {
		return nil
	}
	for i, p := range pts {
		if !validPathPoint(p.x, p.y) {
			return fmt.Errorf("art brush coordinates exceed ±%d px", PathCoordinateLimit)
		}
		if i == 0 {
			if out.Len() > 0 {
				out.WriteByte(' ')
			}
			out.WriteString("M ")
		} else {
			out.WriteString(" L ")
		}
		out.WriteString(fmtPathNum(p.x))
		out.WriteByte(' ')
		out.WriteString(fmtPathNum(p.y))
	}
	return nil
}
