package inochi

import (
	"context"
	"fmt"
	"image"
	"math"
)

const (
	// NodeOverride mask bits for DZI6 dynamic Node transform/zSort overrides.
	NodeMaskTrans uint32 = 1
	NodeMaskRot   uint32 = 2
	NodeMaskScale uint32 = 4
	NodeMaskZSort uint32 = 8
)

// NodeOverride specifies per-frame dynamic Node transform and/or relative zSort
// overrides applied on DZI6+ native runtimes. Baselines are snapshotted before
// application and restored after puppet.draw() so frames without overrides have
// zero state leakage.
type NodeOverride struct {
	UUID  uint32
	Mask  uint32
	Trans [3]float32
	Rot   [3]float32
	Scale [2]float32
	ZSort float32
}

func (ov NodeOverride) toWireVals() [9]float32 {
	return [9]float32{
		ov.Trans[0], ov.Trans[1], ov.Trans[2],
		ov.Rot[0], ov.Rot[1], ov.Rot[2],
		ov.Scale[0], ov.Scale[1],
		ov.ZSort,
	}
}

// PostFXConfig configures the fixed 48-byte (12×float32) zero-conflict post-FX
// pass applied directly to premultiplied RGBA8 viewport pixels on DZI6+ native
// runtimes (outer-silhouette rim lift, high-threshold bloom, premultiplied FXAA).
type PostFXConfig struct {
	LightDirX      float32
	LightDirY      float32
	RimR           float32
	RimG           float32
	RimB           float32
	RimStrength    float32
	RimWidthPx     float32
	BloomThreshold float32
	BloomStrength  float32
	BloomRadiusPx  float32
	FXAAStrength   float32
	Reserved       float32
}

// DefaultPostFXConfig returns conservative, non-darkening defaults:
// outer-silhouette rim ready, high-threshold bloom (0.92), and FXAA disabled
// (0.0) so pixel art remains crisp unless explicitly requested.
func DefaultPostFXConfig() PostFXConfig {
	return PostFXConfig{
		LightDirX:      0.70710677,
		LightDirY:      -0.70710677,
		RimR:           1.0,
		RimG:           0.98,
		RimB:           0.92,
		RimStrength:    0.0,
		RimWidthPx:     2.0,
		BloomThreshold: 0.92,
		BloomStrength:  0.0,
		BloomRadiusPx:  4.0,
		FXAAStrength:   0.0,
		Reserved:       0.0,
	}
}

func (c PostFXConfig) toWireArray() [12]float32 {
	return [12]float32{
		c.LightDirX, c.LightDirY,
		c.RimR, c.RimG, c.RimB, c.RimStrength, c.RimWidthPx,
		c.BloomThreshold, c.BloomStrength, c.BloomRadiusPx,
		c.FXAAStrength, c.Reserved,
	}
}

func (c PostFXConfig) validate() error {
	for i, v := range c.toWireArray() {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("non-finite PostFXConfig field[%d]", i)
		}
	}
	return nil
}

// LightState is the unified lighting bus distributing consistent direction,
// color, and rim intensity to DZI6 PostFXConfig, castshadow (Light::X / Light::Y),
// and DisplayLightController tint hints (Tint / ScreenTint).
type LightState struct {
	LightDir    [2]float32
	LightRGB    [3]float32
	RimStrength float32

	PostFX PostFXConfig

	// Castshadow parameter hints matching normalized Light::X / Light::Y in [-1, 1].
	LightX float32
	LightY float32

	// DisplayLightController tint hints (Multiply Tint and Screen ScreenTint in [0, 1]).
	Tint       [3]float32
	ScreenTint [3]float32
}

func clamp01f64(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// SyncLightState normalizes the light inputs and produces aligned lighting
// outputs for DZI6 post-FX rim lift, castshadow Light::X/Light::Y parameters,
// and DisplayLightController Tint/ScreenTint hints.
func SyncLightState(lightDir [2]float32, lightRGB [3]float32, rimStrength float32) LightState {
	dx, dy := float64(lightDir[0]), float64(lightDir[1])
	if math.IsNaN(dx) || math.IsInf(dx, 0) {
		dx = 0
	}
	if math.IsNaN(dy) || math.IsInf(dy, 0) {
		dy = 0
	}
	var nx, ny float32
	if mag := math.Hypot(dx, dy); mag > 1e-6 {
		nx = float32(dx / mag)
		ny = float32(dy / mag)
	}

	var rgb [3]float32
	for i := 0; i < 3; i++ {
		v := float64(lightRGB[i])
		if math.IsNaN(v) || math.IsInf(v, 0) {
			v = 1
		}
		rgb[i] = float32(clamp01f64(v))
	}

	rim := float32(clamp01f64(float64(rimStrength)))

	fx := DefaultPostFXConfig()
	fx.LightDirX = nx
	fx.LightDirY = ny
	fx.RimR = rgb[0]
	fx.RimG = rgb[1]
	fx.RimB = rgb[2]
	fx.RimStrength = rim

	// Compute Multiply Tint with a luminance floor (0.25) and mix matching
	// DisplayLightController defaults (Strength=0.70, MultiplyIntensity=0.60, ScreenIntensity=0.25).
	r, g, b := float64(rgb[0]), float64(rgb[1]), float64(rgb[2])
	lum := 0.2126*r + 0.7152*g + 0.0722*b
	const lumFloor = 0.25
	if lum < lumFloor {
		if lum > 1e-5 {
			s := lumFloor / lum
			r = clamp01f64(r * s)
			g = clamp01f64(g * s)
			b = clamp01f64(b * s)
		} else {
			r, g, b = lumFloor, lumFloor, lumFloor
		}
	}
	const multiplyMix = 0.70 * 0.60
	tint := [3]float32{
		float32(clamp01f64(1.0 + (r-1.0)*multiplyMix)),
		float32(clamp01f64(1.0 + (g-1.0)*multiplyMix)),
		float32(clamp01f64(1.0 + (b-1.0)*multiplyMix)),
	}
	screenScale := 0.70 * 0.25 * (0.35 + 0.65*float64(rim))
	screenTint := [3]float32{
		float32(clamp01f64(float64(rgb[0]) * screenScale)),
		float32(clamp01f64(float64(rgb[1]) * screenScale)),
		float32(clamp01f64(float64(rgb[2]) * screenScale)),
	}

	return LightState{
		LightDir:    [2]float32{nx, ny},
		LightRGB:    rgb,
		RimStrength: rim,
		PostFX:      fx,
		LightX:      nx,
		LightY:      ny,
		Tint:        tint,
		ScreenTint:  screenTint,
	}
}

// SupportsDZI6 reports whether the connected native runtime spoke DZI6 or newer
// and accepts dynamic Node transform/zSort overrides and zero-conflict post-FX.
func (r *Renderer) SupportsDZI6() bool {
	return r != nil && r.ProtocolVersion >= 6
}

// RenderWithDZI6 renders a frame with optional live vertex deformation overrides,
// dynamic Node transform/zSort overrides, and zero-conflict post-FX. Returns a
// clear error if the connected native runtime speaks a protocol older than DZI6.
func (r *Renderer) RenderWithDZI6(
	ctx context.Context,
	frame Frame,
	deformOverrides []VertexOverride,
	nodeOverrides []NodeOverride,
	postFX *PostFXConfig,
) (*image.RGBA, error) {
	if r == nil || r.closed {
		return nil, fmt.Errorf("renderer closed")
	}
	if !r.SupportsDZI6() {
		return nil, fmt.Errorf(
			"DZI6 features require DZI6 runtime (connected %s runtime speaks DZI%d); rebuild %s",
			r.Backend(), r.ProtocolVersion, sidecarBinaryName(r.Backend()),
		)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if len(deformOverrides) > 0 {
		frame.DeformOverrides = deformOverrides
	}
	if len(nodeOverrides) > 0 {
		frame.NodeOverrides = nodeOverrides
	}
	if postFX != nil {
		cfg := *postFX
		frame.PostFX = &cfg
	}
	return r.renderFrame(ctx, frame)
}
