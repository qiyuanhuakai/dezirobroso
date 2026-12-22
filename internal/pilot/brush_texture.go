package pilot

import (
	"fmt"
	"math"
)

const (
	BrushTexPencil     = "pencil"
	BrushTexCharcoal   = "charcoal"
	BrushTexDryBristle = "dry-bristle"
	BrushTexCrayon     = "crayon"
	BrushTexChalk      = "chalk"

	minBrushGrainScale   = 0.5
	maxBrushGrainScale   = 64.0
	minBrushBristleCount = 2
	maxBrushBristleCount = 64
)

// BrushTextureSpec configures deterministic along-stroke UV dry-media brush tooth
// combining canvas-locked paper grain with longitudinal bristle fibers and streak fade.
type BrushTextureSpec struct {
	Kind          string  `json:"kind"`
	GrainScale    float64 `json:"grain_scale_px,omitempty"`
	ToothStrength float64 `json:"tooth_strength,omitempty"`
	BristleCount  int     `json:"bristle_count,omitempty"`
	StreakFade    float64 `json:"streak_fade,omitempty"`
	Seed          uint32  `json:"seed,omitempty"`
}

// Clone returns a deep copy of BrushTextureSpec.
func (b *BrushTextureSpec) Clone() *BrushTextureSpec {
	if b == nil {
		return nil
	}
	cp := *b
	return &cp
}

// Equal reports whether two BrushTextureSpec values are structurally and numerically identical.
func (b *BrushTextureSpec) Equal(other *BrushTextureSpec) bool {
	if b == nil || other == nil {
		return b == other
	}
	return *b == *other
}

// Validate checks kind, grain_scale_px, tooth_strength, bristle_count, and streak_fade.
func (b *BrushTextureSpec) Validate() error {
	if b == nil {
		return nil
	}
	switch b.Kind {
	case BrushTexPencil, BrushTexCharcoal, BrushTexDryBristle, BrushTexCrayon, BrushTexChalk:
	default:
		return fmt.Errorf("unsupported brush texture kind %q", b.Kind)
	}
	if math.IsNaN(b.GrainScale) || math.IsInf(b.GrainScale, 0) ||
		(b.GrainScale != 0 && (b.GrainScale < minBrushGrainScale || b.GrainScale > maxBrushGrainScale)) {
		return fmt.Errorf("brush texture grain_scale_px must be 0 or in [%g, %g]", minBrushGrainScale, maxBrushGrainScale)
	}
	if math.IsNaN(b.ToothStrength) || math.IsInf(b.ToothStrength, 0) || b.ToothStrength < 0 || b.ToothStrength > 1 {
		return fmt.Errorf("brush texture tooth_strength must be in [0, 1]")
	}
	if b.BristleCount != 0 && (b.BristleCount < minBrushBristleCount || b.BristleCount > maxBrushBristleCount) {
		return fmt.Errorf("brush texture bristle_count must be 0 or in [%d, %d]", minBrushBristleCount, maxBrushBristleCount)
	}
	if math.IsNaN(b.StreakFade) || math.IsInf(b.StreakFade, 0) || b.StreakFade < 0 || b.StreakFade > 1 {
		return fmt.Errorf("brush texture streak_fade must be in [0, 1]")
	}
	return nil
}

func (b *BrushTextureSpec) defaults() (grainScale, toothStrength float64, bristleCount int) {
	switch b.Kind {
	case BrushTexPencil:
		grainScale, toothStrength, bristleCount = 2.5, 0.72, 12
	case BrushTexCharcoal:
		grainScale, toothStrength, bristleCount = 4.2, 0.80, 10
	case BrushTexDryBristle:
		grainScale, toothStrength, bristleCount = 3.0, 0.82, 16
	case BrushTexCrayon:
		grainScale, toothStrength, bristleCount = 5.0, 0.85, 8
	case BrushTexChalk:
		grainScale, toothStrength, bristleCount = 4.5, 0.78, 10
	default:
		grainScale, toothStrength, bristleCount = 3.0, 0.72, 12
	}
	if b.GrainScale > 0 {
		grainScale = b.GrainScale
	}
	if b.ToothStrength > 0 {
		toothStrength = b.ToothStrength
	}
	if b.BristleCount > 0 {
		bristleCount = b.BristleCount
	}
	return grainScale, toothStrength, bristleCount
}

// EvaluateCoverage returns a deterministic coverage multiplier in [0, 1] combining
// canvas-space paper tooth heightfield at (docX, docY) with longitudinal along-stroke
// UV bristle fibers at (uPx, vNorm), modulated by pressureNorm and StreakFade * strokeProgress.
func (b *BrushTextureSpec) EvaluateCoverage(docX, docY, uPx, vNorm, pressureNorm, strokeProgress float64) float64 {
	if b == nil {
		return 1.0
	}
	grainScale, toothStrength, bristleCount := b.defaults()

	p := clamp01(pressureNorm)
	if p <= 1e-6 {
		return 0.0
	}
	prog := clamp01(strokeProgress)
	fade := clamp01(b.StreakFade) * prog
	vClamped := math.Max(-1.0, math.Min(1.0, vNorm))
	absV := math.Abs(vClamped)

	// Canvas-locked multi-octave paper tooth heightfield in [0, 1].
	gx := docX / grainScale
	gy := docY / grainScale
	n1 := valueNoise2D(gx, gy, b.Seed)
	n2 := valueNoise2D(gx*2.07+13.7, gy*2.07+29.3, b.Seed^0x9e3779b9)
	n3 := valueNoise2D(gx*4.19+41.1, gy*4.19+7.9, b.Seed^0x85ebca6b)
	weave := 0.5 * (valueNoise2D(gx*0.75, gy*2.6, b.Seed^0xc2b2ae35) + valueNoise2D(gx*2.6, gy*0.75, b.Seed^0x27d4eb2f))

	// Along-stroke longitudinal bristle lanes indexed by vNorm and drifting slowly along uPx.
	laneCount := float64(bristleCount)
	longScale := grainScale * 22.0
	if b.Kind == BrushTexDryBristle {
		longScale = grainScale * 36.0
	}
	uCoord := uPx / longScale
	lanePos := (vClamped*0.5 + 0.5) * laneCount
	// Gentle wandering of bristles along stroke length.
	wander := (valueNoise2D(uCoord*0.35, lanePos*0.25, b.Seed^0x165667b1) - 0.5) * 0.45
	lane := lanePos + wander
	laneIdx := int32(math.Floor(lane))
	laneFrac := lane - math.Floor(lane)
	// Per-bristle deterministic thickness and ink capacity.
	bristleBias := hash2D(laneIdx, 7, b.Seed^0x517cc1b7)
	bristleDryRate := 0.4 + 0.6*hash2D(laneIdx, 23, b.Seed^0x94d049bb)
	// Smooth ridge peaked at center of each bristle lane (laneFrac = 0.5).
	ridge := 0.5 - 0.5*math.Cos(2.0*math.Pi*laneFrac)
	// Slow longitudinal ink variation along the individual bristle.
	alongNoise := valueNoise2D(uCoord, float64(laneIdx)*1.37+3.1, b.Seed^0x7f4a7c15)
	bristleField := clamp01((0.55*ridge + 0.45*alongNoise) * (0.55 + 0.45*bristleBias))

	var height float64
	var softness float64
	var edgeFalloff float64
	var dryDrop float64

	switch b.Kind {
	case BrushTexPencil:
		// Crisp fine graphite paper tooth with subtle longitudinal graphite streaks.
		paper := 0.45*n1 + 0.35*n2 + 0.20*n3
		height = 0.72*paper + 0.28*bristleField
		softness = 0.26
		edgeFalloff = 0.18 * smoothstep5(clamp01((absV-0.70)/0.30))
		dryDrop = 0.68 * fade

	case BrushTexCharcoal:
		// Coarse velvety paper tooth with dusty feathered edges and heavy pressure grab.
		paper := 0.58*n1 + 0.24*n2 + 0.08*n3 + 0.10*weave
		height = 0.68*paper + 0.32*bristleField
		softness = 0.34
		edgeFalloff = 0.42 * smoothstep5(clamp01((absV-0.45)/0.55))
		dryDrop = 0.76 * fade

	case BrushTexDryBristle:
		// Pronounced longitudinal bristle separation that splits and dries out along stroke.
		paper := 0.50*n1 + 0.30*n2 + 0.20*weave
		// Emphasize distinct bristle grooves across vNorm while keeping uPx very coherent.
		bristleStreak := clamp01(0.75*ridge*(0.45+0.55*bristleBias) + 0.25*alongNoise)
		height = 0.22*paper + 0.78*bristleStreak
		softness = 0.22
		edgeFalloff = 0.30 * smoothstep5(clamp01((absV-0.60)/0.40))
		dryDrop = 0.85 * fade * bristleDryRate

	case BrushTexCrayon:
		// Waxy chunky paper peaks with sharp high-contrast valley dropouts.
		paper := 0.65*n1 + 0.25*n2 + 0.10*weave
		height = 0.80*paper + 0.20*bristleField
		softness = 0.14
		edgeFalloff = 0.22 * smoothstep5(clamp01((absV-0.68)/0.32))
		dryDrop = 0.72 * fade

	case BrushTexChalk:
		// Powdery porous speckles with wide soft edges and dusty valley cutouts.
		paper := 0.42*n1 + 0.28*n2 + 0.22*n3 + 0.08*weave
		speckle := valueNoise2D(gx*5.3+19.1, gy*5.3+47.7, b.Seed^0xd1b54a35)
		height = 0.58*paper + 0.22*bristleField + 0.20*speckle
		softness = 0.28
		edgeFalloff = 0.45 * smoothstep5(clamp01((absV-0.40)/0.60))
		dryDrop = 0.74 * fade

	default:
		height = 0.5*n1 + 0.5*bristleField
		softness = 0.25
		edgeFalloff = 0.20 * smoothstep5(clamp01((absV-0.65)/0.35))
		dryDrop = 0.70 * fade
	}

	// Effective pigment load combines pressure, edge falloff, and longitudinal dry fade.
	inkLoad := clamp01(p*(1.0-dryDrop) - edgeFalloff*(1.0-0.45*p))

	// Threshold the heightfield against (1 - inkLoad): higher pressure fills deeper valleys.
	threshold := 1.0 - inkLoad
	lo := threshold - softness
	hi := threshold + softness
	var rawCov float64
	if height <= lo {
		rawCov = 0.0
	} else if height >= hi {
		rawCov = 1.0
	} else {
		rawCov = smoothstep5((height - lo) / (hi - lo))
	}

	// Blend between uniform coverage (1.0 when toothStrength==0) and textured coverage,
	// while still honoring streak fade and edge softening when toothStrength is moderate.
	baseCov := clamp01(1.0 - 0.55*dryDrop - 0.35*edgeFalloff)
	cov := baseCov*(1.0-toothStrength) + rawCov*toothStrength
	return clamp01(cov)
}
