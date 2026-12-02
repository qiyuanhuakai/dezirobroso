package pilot

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

const (
	DryGenerator            = "dry-grain.v1"
	DryFiberGenerator       = "dry-fiber.v1"
	DryAngledFiberGenerator = "dry-fiber-angle.v1"
	DryRandom               = "sha256-keyed.v1"
	MaxDryGrains            = 4096
	maxDrySpread            = 64
	dryGrid                 = 256
	dryEmptyPath            = "M 0 0 Z"
)

type DryCenter struct {
	ID     string  `json:"id"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Spread float64 `json:"spread_px"`
}

func (c DryCenter) MarshalJSON() ([]byte, error) {
	type wire DryCenter
	if c.X == 0 {
		c.X = 0
	}
	if c.Y == 0 {
		c.Y = 0
	}
	return json.Marshal(wire(c))
}

type DryBrush struct {
	Generator       string      `json:"generator"`
	Random          string      `json:"random_algorithm"`
	CoordinateSpace string      `json:"coordinate_space"`
	Seed            uint32      `json:"seed"`
	Epoch           uint32      `json:"random_epoch"`
	Centers         []DryCenter `json:"centers"`
	GrainsPerStamp  int         `json:"grains_per_stamp"`
	Diameter        float64     `json:"grain_diameter_px"`
	Opacity         uint16      `json:"opacity_q16"`
	FiberAxis       string      `json:"fiber_axis,omitempty"`
	FiberAspect     float64     `json:"fiber_aspect_ratio,omitempty"`
	FiberAngle      *float64    `json:"fiber_angle_degrees,omitempty"`
}

// DryGrain stores a circle or fiber on the document's 1/256-pixel grid.
type DryGrain struct {
	CenterID string `json:"center_id"`
	Slot     int    `json:"slot"`
	X        int32  `json:"x_q8"`
	Y        int32  `json:"y_q8"`
	Radius   int32  `json:"radius_q8"`
	RadiusX  int32  `json:"radius_x_q8,omitempty"`
	RadiusY  int32  `json:"radius_y_q8,omitempty"`
	Opacity  uint16 `json:"opacity_q16"`
	Angle    int32  `json:"angle_degrees_q8,omitempty"`
}

func (op Operation) isDryStamp() bool {
	return op.DryBinding != "" && op.Path == dryEmptyPath
}

func (d DryBrush) Available() bool {
	return (d.Generator == DryGenerator || d.Generator == DryFiberGenerator || d.Generator == DryAngledFiberGenerator) && d.Random == DryRandom
}

func (d DryBrush) validate() error {
	if d.Generator == "" || d.Random == "" || d.CoordinateSpace != "document" ||
		!(d.Diameter >= 0.5 && d.Diameter <= 4) || d.Opacity == 0 {
		return errors.New("invalid document dry brush recipe")
	}
	if d.Generator == DryAngledFiberGenerator {
		if d.FiberAxis != "" || d.FiberAngle == nil || !(*d.FiberAngle >= -180 && *d.FiberAngle <= 180) ||
			!(d.FiberAspect >= 1.25 && d.FiberAspect <= 4) {
			return errors.New("angled dry fiber requires an angle in [-180, 180] and an aspect ratio in [1.25, 4]")
		}
	} else if d.FiberAngle != nil {
		return errors.New("fiber_angle_degrees requires dry-fiber-angle.v1")
	} else if d.Generator == DryFiberGenerator || d.FiberAxis != "" || d.FiberAspect != 0 {
		if d.Generator == DryGenerator || (d.FiberAxis != "horizontal" && d.FiberAxis != "vertical") ||
			!(d.FiberAspect >= 1.25 && d.FiberAspect <= 4) {
			return errors.New("invalid dry fiber axis or aspect ratio")
		}
	}
	if len(d.Centers) == 0 || len(d.Centers) > 128 || d.GrainsPerStamp < 0 ||
		d.GrainsPerStamp > 128 || len(d.Centers)*d.GrainsPerStamp > MaxDryGrains {
		return fmt.Errorf("E_RESOURCE_LIMIT: dry brush accepts 1–128 centers, 0–128 grains per center and up to %d grains", MaxDryGrains)
	}
	seen := make(map[string]bool, len(d.Centers))
	for _, c := range d.Centers {
		if c.ID == "" || len(c.ID) > 128 || seen[c.ID] ||
			!(math.Abs(c.X) <= BrushCoordinateLimit && math.Abs(c.Y) <= BrushCoordinateLimit && c.Spread >= 1 && c.Spread <= maxDrySpread) {
			return fmt.Errorf("invalid or duplicate dry brush center %q", c.ID)
		}
		seen[c.ID] = true
	}
	return nil
}

func (d DryBrush) ValidateForEditing() error {
	if err := d.validate(); err != nil {
		return err
	}
	if !d.Available() {
		return fmt.Errorf("E_UNSUPPORTED_GENERATOR: dry brush %q or random algorithm %q", d.Generator, d.Random)
	}
	return nil
}

func (d DryBrush) freeze(markID string) ([]DryGrain, error) {
	if err := d.ValidateForEditing(); err != nil {
		return nil, err
	}
	if d.GrainsPerStamp == 0 {
		return nil, nil
	}
	grains := make([]DryGrain, 0, len(d.Centers)*d.GrainsPerStamp)
	angle := d.angleQ8()
	for _, c := range d.Centers {
		// Key order, UTF-8 framing and integer encoding are part of sha256-keyed.v1.
		var key []byte
		for _, field := range []string{d.Random, d.Generator, markID, c.ID} {
			key = binary.LittleEndian.AppendUint32(key, uint32(len(field)))
			key = append(key, field...)
		}
		key = binary.LittleEndian.AppendUint32(key, d.Seed)
		key = binary.LittleEndian.AppendUint32(key, d.Epoch)
		for slot := range d.GrainsPerStamp {
			key := binary.LittleEndian.AppendUint32(key, uint32(slot))
			radial := c.Spread * math.Sqrt(dryUnit(key, 0))
			sin, cos := math.Sincos(2 * math.Pi * dryUnit(key, 1))
			radius := int32(math.Round((0.5 + 0.75*dryUnit(key, 2)) * d.Diameter / 2 * dryGrid))
			radiusX, radiusY := d.fiberRadii(radius)
			grains = append(grains, DryGrain{
				CenterID: c.ID, Slot: slot,
				X:      int32(math.Round((c.X + radial*cos) * dryGrid)),
				Y:      int32(math.Round((c.Y + radial*sin) * dryGrid)),
				Radius: radius, RadiusX: radiusX, RadiusY: radiusY,
				Opacity: uint16(math.Round((0.25 + 0.75*dryUnit(key, 3)) * float64(d.Opacity))), Angle: angle,
			})
		}
	}
	return grains, nil
}

func (d DryBrush) fiberRadii(radius int32) (int32, int32) {
	if d.Generator == DryAngledFiberGenerator {
		return int32(math.Round(float64(radius) * d.FiberAspect)), 0
	}
	switch d.FiberAxis {
	case "horizontal":
		return int32(math.Round(float64(radius) * d.FiberAspect)), 0
	case "vertical":
		return 0, int32(math.Round(float64(radius) * d.FiberAspect))
	default:
		return 0, 0
	}
}

func (d DryBrush) angleQ8() int32 {
	if d.FiberAngle == nil {
		return 0
	}
	return int32(math.Round(*d.FiberAngle * dryGrid))
}

func dryUnit(key []byte, channel byte) float64 {
	sum := sha256.Sum256(append(key, channel))
	return float64(binary.LittleEndian.Uint32(sum[:4])) / (1 << 32)
}

func (d DryBrush) binding(id, path string, grains []DryGrain) (string, error) {
	data, err := json.Marshal(struct {
		ID     string     `json:"id"`
		Recipe DryBrush   `json:"recipe"`
		Path   string     `json:"path"`
		Grains []DryGrain `json:"grains,omitempty"`
	}{id, d, path, grains})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func (d DryBrush) checkFrozen(grains []DryGrain) error {
	if len(grains) != len(d.Centers)*d.GrainsPerStamp {
		return errors.New("dry brush frozen grain count does not match its source")
	}
	i := 0
	angle := d.angleQ8()
	const centerLimit = (BrushCoordinateLimit + maxDrySpread) * dryGrid
	for _, center := range d.Centers {
		for slot := range d.GrainsPerStamp {
			g := grains[i]
			radiusX, radiusY := d.fiberRadii(g.Radius)
			if g.CenterID != center.ID || g.Slot != slot || g.X < -centerLimit || g.X > centerLimit ||
				g.Y < -centerLimit || g.Y > centerLimit || g.Radius < 1 || g.Radius > 3*dryGrid || g.Opacity > d.Opacity ||
				g.RadiusX != radiusX || g.RadiusY != radiusY || g.Angle != angle {
				return errors.New("invalid frozen dry grain identity or geometry")
			}
			i++
		}
	}
	return nil
}
