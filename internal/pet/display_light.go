package pet

import (
	"image"
	"math"
	"sync"

	"dezirobroso/internal/inochi"
)

// RGB is a normalized color triple with components in [0, 1].
type RGB struct {
	R float64 `json:"r"`
	G float64 `json:"g"`
	B float64 `json:"b"`
}

func (c RGB) clamped() RGB {
	return RGB{R: clamp01(c.R), G: clamp01(c.G), B: clamp01(c.B)}
}

// Luminance returns Rec.709 relative luminance in [0, 1].
func (c RGB) Luminance() float64 {
	return 0.2126*c.R + 0.7152*c.G + 0.0722*c.B
}

// Saturation returns HSV saturation in [0, 1].
func (c RGB) Saturation() float64 {
	mx := max(c.R, max(c.G, c.B))
	if mx <= 1e-12 {
		return 0
	}
	mn := min(c.R, min(c.G, c.B))
	return (mx - mn) / mx
}

// DisplayLightConfig configures ambient screen-color lighting overlay behavior
// matching VTube Studio's ambient screen lighting feel for Inochi2D models.
type DisplayLightConfig struct {
	// SmoothingSec is the EMA time constant in seconds for ambient color transitions.
	SmoothingSec float64
	// LuminanceFloor prevents dark screens from crushing the avatar to black.
	LuminanceFloor float64
	// LuminanceCeiling caps extreme bright flashes.
	LuminanceCeiling float64
	// MaxSaturation limits chroma so neon screens do not oversaturate skin tones.
	MaxSaturation float64
	// Strength is the overall lighting mix in [0, 1].
	Strength float64
	// MultiplyIntensity controls how strongly the screen color tints tint.r/g/b.
	MultiplyIntensity float64
	// ScreenIntensity controls how strongly the screen glow lifts screenTint.r/g/b.
	ScreenIntensity float64
	// SampleStride is the pixel decimation step used by UpdateImage (default 4).
	SampleStride int
}

// DefaultDisplayLightConfig returns balanced defaults for desktop/VTuber ambient light.
func DefaultDisplayLightConfig() DisplayLightConfig {
	return DisplayLightConfig{
		SmoothingSec:      0.35,
		LuminanceFloor:    0.25,
		LuminanceCeiling:  0.95,
		MaxSaturation:     0.55,
		Strength:          0.70,
		MultiplyIntensity: 0.60,
		ScreenIntensity:   0.25,
		SampleStride:      4,
	}
}

func (c DisplayLightConfig) normalized() DisplayLightConfig {
	d := DefaultDisplayLightConfig()
	if c.SmoothingSec <= 0 || math.IsNaN(c.SmoothingSec) {
		c.SmoothingSec = d.SmoothingSec
	}
	if math.IsNaN(c.LuminanceFloor) || c.LuminanceFloor < 0 {
		c.LuminanceFloor = 0
	}
	if math.IsNaN(c.LuminanceCeiling) || c.LuminanceCeiling <= 0 || c.LuminanceCeiling > 1 {
		c.LuminanceCeiling = d.LuminanceCeiling
	}
	if c.LuminanceFloor > c.LuminanceCeiling {
		c.LuminanceFloor = c.LuminanceCeiling
	}
	if math.IsNaN(c.MaxSaturation) || c.MaxSaturation < 0 || c.MaxSaturation > 1 {
		c.MaxSaturation = d.MaxSaturation
	}
	if math.IsNaN(c.Strength) || c.Strength < 0 {
		c.Strength = 0
	} else if c.Strength > 1 {
		c.Strength = 1
	}
	if math.IsNaN(c.MultiplyIntensity) || c.MultiplyIntensity < 0 {
		c.MultiplyIntensity = 0
	} else if c.MultiplyIntensity > 1 {
		c.MultiplyIntensity = 1
	}
	if math.IsNaN(c.ScreenIntensity) || c.ScreenIntensity < 0 {
		c.ScreenIntensity = 0
	} else if c.ScreenIntensity > 1 {
		c.ScreenIntensity = 1
	}
	if c.SampleStride <= 0 {
		c.SampleStride = d.SampleStride
	}
	return c
}

// DisplayLightState holds the current ambient screen light state and emitted
// Inochi2D Multiply and Screen tint values.
type DisplayLightState struct {
	SourceRGB    RGB     `json:"sourceRGB"`
	SmoothedRGB  RGB     `json:"smoothedRGB"`
	Luminance    float64 `json:"luminance"`
	MultiplyTint RGB     `json:"multiplyTint"`
	ScreenTint   RGB     `json:"screenTint"`
}

// DisplayLightController ingests sampled screen RGB, color temperature, or
// image regions and outputs temporally smoothed Inochi2D Multiply (`tint.r/g/b`)
// and Screen (`screenTint.r/g/b`) parameters.
type DisplayLightController struct {
	mu       sync.Mutex
	cfg      DisplayLightConfig
	smoothed RGB
	state    DisplayLightState
}

// NewDisplayLightController creates a controller initialized to neutral lighting.
func NewDisplayLightController(cfg DisplayLightConfig) *DisplayLightController {
	c := &DisplayLightController{
		cfg:      cfg.normalized(),
		smoothed: RGB{R: 1, G: 1, B: 1},
	}
	c.state = c.computeState(RGB{R: 1, G: 1, B: 1})
	return c
}

// Reset restores neutral lighting (Multiply = 1,1,1; Screen = 0,0,0 when strength=0,
// or neutral white baseline).
func (d *DisplayLightController) Reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.smoothed = RGB{R: 1, G: 1, B: 1}
	d.state = d.computeState(RGB{R: 1, G: 1, B: 1})
}

// Snap immediately sets the internal smoothed ambient color after clamping
// saturation and luminance, bypassing EMA lag.
func (d *DisplayLightController) Snap(rgb RGB) DisplayLightState {
	d.mu.Lock()
	defer d.mu.Unlock()
	src := rgb.clamped()
	d.smoothed = d.conditionColor(src)
	d.state = d.computeState(src)
	return d.state
}

// UpdateRGB ingests a sampled screen RGB color and advances temporal EMA smoothing by dt seconds.
func (d *DisplayLightController) UpdateRGB(rgb RGB, dt float64) DisplayLightState {
	d.mu.Lock()
	defer d.mu.Unlock()
	src := rgb.clamped()
	target := d.conditionColor(src)
	alpha := expAlpha(dt, d.cfg.SmoothingSec)
	d.smoothed = RGB{
		R: clamp01(d.smoothed.R + (target.R-d.smoothed.R)*alpha),
		G: clamp01(d.smoothed.G + (target.G-d.smoothed.G)*alpha),
		B: clamp01(d.smoothed.B + (target.B-d.smoothed.B)*alpha),
	}
	d.state = d.computeState(src)
	return d.state
}

// UpdateColorTemp ingests a correlated color temperature in Kelvin (e.g. 2700K warm
// tungsten to 10000K cool daylight/sky) and luminance in [0, 1].
func (d *DisplayLightController) UpdateColorTemp(kelvin, luminance, dt float64) DisplayLightState {
	base := KelvinToRGB(kelvin)
	l := clamp01(luminance)
	return d.UpdateRGB(RGB{R: base.R * l, G: base.G * l, B: base.B * l}, dt)
}

// UpdateImage downsamples an image.Image within region (or the full bounds if
// region is empty) and updates the ambient lighting state.
func (d *DisplayLightController) UpdateImage(img image.Image, region image.Rectangle, dt float64) DisplayLightState {
	if img == nil {
		return d.State()
	}
	bounds := img.Bounds()
	if region.Empty() {
		region = bounds
	} else {
		region = region.Intersect(bounds)
	}
	if region.Empty() {
		return d.State()
	}

	d.mu.Lock()
	stride := d.cfg.SampleStride
	d.mu.Unlock()
	if stride < 1 {
		stride = 1
	}

	var sumR, sumG, sumB float64
	var count int
	const inv16 = 1.0 / 65535.0
	for y := region.Min.Y; y < region.Max.Y; y += stride {
		for x := region.Min.X; x < region.Max.X; x += stride {
			r, g, b, _ := img.At(x, y).RGBA()
			sumR += float64(r) * inv16
			sumG += float64(g) * inv16
			sumB += float64(b) * inv16
			count++
		}
	}
	if count == 0 {
		return d.State()
	}
	avg := RGB{
		R: sumR / float64(count),
		G: sumG / float64(count),
		B: sumB / float64(count),
	}
	return d.UpdateRGB(avg, dt)
}

// State returns the latest DisplayLightState.
func (d *DisplayLightController) State() DisplayLightState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state
}

// Parameters emits Inochi2D Multiply (`tint.r/g/b`) and Screen (`screenTint.r/g/b`) values.
func (d *DisplayLightController) Parameters() map[string]float32 {
	st := d.State()
	return map[string]float32{
		"tint.r":       float32(st.MultiplyTint.R),
		"tint.g":       float32(st.MultiplyTint.G),
		"tint.b":       float32(st.MultiplyTint.B),
		"screenTint.r": float32(st.ScreenTint.R),
		"screenTint.g": float32(st.ScreenTint.G),
		"screenTint.b": float32(st.ScreenTint.B),
	}
}

// ApplyPose writes the Multiply and Screen tint parameters into an Inochi2D Pose.
func (d *DisplayLightController) ApplyPose(pose inochi.Pose) {
	if pose == nil {
		return
	}
	for k, v := range d.Parameters() {
		pose[k] = inochi.Pair{v, 0}
	}
}

func (d *DisplayLightController) conditionColor(c RGB) RGB {
	// 1. Cap HSV saturation to protect character palette fidelity.
	mx := max(c.R, max(c.G, c.B))
	mn := min(c.R, min(c.G, c.B))
	if mx > 1e-12 {
		sat := (mx - mn) / mx
		if sat > d.cfg.MaxSaturation {
			scale := d.cfg.MaxSaturation / sat
			c.R = mx - (mx-c.R)*scale
			c.G = mx - (mx-c.G)*scale
			c.B = mx - (mx-c.B)*scale
		}
	}

	// 2. Enforce luminance floor and ceiling.
	luma := c.Luminance()
	if luma < d.cfg.LuminanceFloor {
		if luma > 1e-6 {
			// Lift proportionally toward floor while preserving hue; if a channel
			// would clip at 1.0, blend toward gray at floor luminance.
			ratio := d.cfg.LuminanceFloor / luma
			if c.R*ratio <= 1 && c.G*ratio <= 1 && c.B*ratio <= 1 {
				c.R *= ratio
				c.G *= ratio
				c.B *= ratio
			} else {
				delta := d.cfg.LuminanceFloor - luma
				c.R = clamp01(c.R + delta)
				c.G = clamp01(c.G + delta)
				c.B = clamp01(c.B + delta)
			}
		} else {
			c = RGB{R: d.cfg.LuminanceFloor, G: d.cfg.LuminanceFloor, B: d.cfg.LuminanceFloor}
		}
	} else if luma > d.cfg.LuminanceCeiling {
		ratio := d.cfg.LuminanceCeiling / luma
		c.R *= ratio
		c.G *= ratio
		c.B *= ratio
	}

	// Re-enforce saturation cap in case luminance lifting shifted chroma.
	mx = max(c.R, max(c.G, c.B))
	mn = min(c.R, min(c.G, c.B))
	if mx > 1e-12 {
		sat := (mx - mn) / mx
		if sat > d.cfg.MaxSaturation {
			scale := d.cfg.MaxSaturation / sat
			c.R = mx - (mx-c.R)*scale
			c.G = mx - (mx-c.G)*scale
			c.B = mx - (mx-c.B)*scale
		}
	}
	return c.clamped()
}

func (d *DisplayLightController) computeState(src RGB) DisplayLightState {
	mWeight := d.cfg.Strength * d.cfg.MultiplyIntensity
	sWeight := d.cfg.Strength * d.cfg.ScreenIntensity

	// Multiply tint approaches white (1,1,1) as intensity decreases.
	mult := RGB{
		R: clamp01(1.0 - mWeight*(1.0-d.smoothed.R)),
		G: clamp01(1.0 - mWeight*(1.0-d.smoothed.G)),
		B: clamp01(1.0 - mWeight*(1.0-d.smoothed.B)),
	}
	// Screen tint adds soft ambient bounce proportional to smoothed color and luminance.
	scr := RGB{
		R: clamp01(sWeight * d.smoothed.R),
		G: clamp01(sWeight * d.smoothed.G),
		B: clamp01(sWeight * d.smoothed.B),
	}
	return DisplayLightState{
		SourceRGB:    src,
		SmoothedRGB:  d.smoothed,
		Luminance:    d.smoothed.Luminance(),
		MultiplyTint: mult,
		ScreenTint:   scr,
	}
}

// KelvinToRGB converts a color temperature in Kelvin (clamped to 1000..40000K)
// to normalized sRGB using Tanner Helland's Planckian locus approximation.
func KelvinToRGB(kelvin float64) RGB {
	if math.IsNaN(kelvin) || kelvin < 1000 {
		kelvin = 1000
	} else if kelvin > 40000 {
		kelvin = 40000
	}
	temp := kelvin / 100.0
	var r, g, b float64

	if temp <= 66 {
		r = 255
	} else {
		r = 329.698727446 * math.Pow(temp-60, -0.1332047592)
	}

	if temp <= 66 {
		g = 99.4708025861*math.Log(temp) - 161.1195681661
	} else {
		g = 288.1221695283 * math.Pow(temp-60, -0.0755148492)
	}

	if temp >= 66 {
		b = 255
	} else if temp <= 19 {
		b = 0
	} else {
		b = 138.5177312231*math.Log(temp-10) - 305.0447927307
	}

	return RGB{
		R: clamp01(r / 255.0),
		G: clamp01(g / 255.0),
		B: clamp01(b / 255.0),
	}
}
