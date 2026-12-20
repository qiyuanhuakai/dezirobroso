package pilot

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
)

const (
	ImageFilterBilinear       = "bilinear"
	ImageFilterNearest        = "nearest"
	MaxRasterImageBase64Bytes = 12 << 20
	MaxRasterImagePixels      = 4096 * 4096
)

// RasterImageSpec defines an embedded base64-encoded raster image placed on the canvas.
type RasterImageSpec struct {
	DataBase64 string  `json:"data_base64"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
	Angle      float64 `json:"angle_degrees,omitempty"`
	Filter     string  `json:"filter,omitempty"`
}

// Clone returns a copy of RasterImageSpec.
func (s *RasterImageSpec) Clone() *RasterImageSpec {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

// Equal reports whether two RasterImageSpec values are identical.
func (s *RasterImageSpec) Equal(other *RasterImageSpec) bool {
	if s == nil || other == nil {
		return s == other
	}
	return *s == *other
}

// Validate checks base64 size, placement coordinates, dimensions, angle, and filter.
func (s *RasterImageSpec) Validate() error {
	if s == nil {
		return nil
	}
	if s.DataBase64 == "" {
		return fmt.Errorf("raster image data_base64 must not be empty")
	}
	if len(s.DataBase64) > MaxRasterImageBase64Bytes {
		return fmt.Errorf("raster image data_base64 exceeds %d bytes", MaxRasterImageBase64Bytes)
	}
	if !finiteCoord(s.X) || !finiteCoord(s.Y) {
		return fmt.Errorf("raster image coordinates out of range")
	}
	if math.IsNaN(s.Width) || math.IsInf(s.Width, 0) || s.Width <= 0 || s.Width > PathCoordinateLimit {
		return fmt.Errorf("raster image width must be in (0, %d]", PathCoordinateLimit)
	}
	if math.IsNaN(s.Height) || math.IsInf(s.Height, 0) || s.Height <= 0 || s.Height > PathCoordinateLimit {
		return fmt.Errorf("raster image height must be in (0, %d]", PathCoordinateLimit)
	}
	if math.IsNaN(s.Angle) || math.IsInf(s.Angle, 0) || math.Abs(s.Angle) > 3600 {
		return fmt.Errorf("raster image angle_degrees must be finite and in [-3600, 3600]")
	}
	switch s.Filter {
	case "", ImageFilterBilinear, ImageFilterNearest:
	default:
		return fmt.Errorf("unsupported raster image filter %q", s.Filter)
	}
	return nil
}

// Decode decodes the embedded PNG/JPEG/GIF payload into an NRGBA image with dimension guards.
func (s *RasterImageSpec) Decode() (*image.NRGBA, error) {
	if s == nil {
		return nil, fmt.Errorf("raster image spec is nil")
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(s.DataBase64)
	if err != nil {
		return nil, fmt.Errorf("decode raster image base64: %w", err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode raster image config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, fmt.Errorf("raster image has invalid dimensions %dx%d", cfg.Width, cfg.Height)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxRasterImagePixels {
		return nil, fmt.Errorf("raster image exceeds max pixel count %d", MaxRasterImagePixels)
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("decode raster image: %w", err)
	}
	if nrgba, ok := src.(*image.NRGBA); ok {
		return nrgba, nil
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := range b.Dy() {
		for x := range b.Dx() {
			dst.Set(x, y, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst, nil
}

func sampleNRGBAPixel(src *image.NRGBA, x, y int) (r, g, b, a float64) {
	off := src.PixOffset(x, y)
	p := src.Pix[off : off+4 : off+4]
	const inv255 = 1.0 / 255.0
	return float64(p[0]) * inv255, float64(p[1]) * inv255, float64(p[2]) * inv255, float64(p[3]) * inv255
}

func sampleNRGBABilinear(src *image.NRGBA, u, v float64) (r16, g16, b16, a16 uint16) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	fx := u - 0.5
	fy := v - 0.5
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)
	x1 := x0 + 1
	y1 := y0 + 1

	clampX := func(x int) int {
		if x < 0 {
			return 0
		}
		if x >= w {
			return w - 1
		}
		return x
	}
	clampY := func(y int) int {
		if y < 0 {
			return 0
		}
		if y >= h {
			return h - 1
		}
		return y
	}

	cx0, cx1 := clampX(x0), clampX(x1)
	cy0, cy1 := clampY(y0), clampY(y1)

	r00, g00, b00, a00 := sampleNRGBAPixel(src, src.Rect.Min.X+cx0, src.Rect.Min.Y+cy0)
	r10, g10, b10, a10 := sampleNRGBAPixel(src, src.Rect.Min.X+cx1, src.Rect.Min.Y+cy0)
	r01, g01, b01, a01 := sampleNRGBAPixel(src, src.Rect.Min.X+cx0, src.Rect.Min.Y+cy1)
	r11, g11, b11, a11 := sampleNRGBAPixel(src, src.Rect.Min.X+cx1, src.Rect.Min.Y+cy1)

	w00 := (1 - tx) * (1 - ty)
	w10 := tx * (1 - ty)
	w01 := (1 - tx) * ty
	w11 := tx * ty

	// Premultiplied bilinear interpolation prevents dark fringes near transparency.
	a := w00*a00 + w10*a10 + w01*a01 + w11*a11
	if a <= 1e-12 {
		return 0, 0, 0, 0
	}
	pr := w00*r00*a00 + w10*r10*a10 + w01*r01*a01 + w11*r11*a11
	pg := w00*g00*a00 + w10*g10*a10 + w01*g01*a01 + w11*g11*a11
	pb := w00*b00*a00 + w10*b10*a10 + w01*b01*a01 + w11*b11*a11

	invA := 1.0 / a
	return clampU16Float(clamp01(pr*invA) * 65535.0),
		clampU16Float(clamp01(pg*invA) * 65535.0),
		clampU16Float(clamp01(pb*invA) * 65535.0),
		clampU16Float(clamp01(a) * 65535.0)
}

// RenderInto composites the raster image onto dst using rotated affine sampling,
// optional clip mask, opacity, blend mode, and working color space.
func (s *RasterImageSpec) RenderInto(ctx context.Context, dst *image.RGBA64, clip *image.Alpha16, opacity uint16, mode, colorSpace string, scale int) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if s == nil {
		return fmt.Errorf("raster image spec is nil")
	}
	if dst == nil {
		return fmt.Errorf("destination image is nil")
	}
	if opacity == 0 {
		return nil
	}
	if err := ValidateBlendMode(mode); err != nil {
		return err
	}
	if err := ValidateColorSpace(colorSpace); err != nil {
		return err
	}
	src, err := s.Decode()
	if err != nil {
		return err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	sc := float64(max(1, scale))
	dw := s.Width * sc
	dh := s.Height * sc
	cx := (s.X + s.Width*0.5) * sc
	cy := (s.Y + s.Height*0.5) * sc
	sin, cos := math.Sincos(s.Angle * math.Pi / 180.0)

	hw, hh := dw*0.5, dh*0.5
	extX := math.Abs(hw*cos) + math.Abs(hh*sin)
	extY := math.Abs(hw*sin) + math.Abs(hh*cos)

	area := image.Rect(
		int(math.Floor(cx-extX)),
		int(math.Floor(cy-extY)),
		int(math.Ceil(cx+extX)),
		int(math.Ceil(cy+extY)),
	).Intersect(dst.Bounds())
	if clip != nil {
		area = area.Intersect(clip.Rect)
	}
	if area.Empty() {
		return nil
	}

	srcW := src.Rect.Dx()
	srcH := src.Rect.Dy()
	srcWF := float64(srcW)
	srcHF := float64(srcH)
	invDW := srcWF / dw
	invDH := srcHF / dh
	nearest := s.Filter == ImageFilterNearest

	parallelRows(area.Min.Y, area.Max.Y, area.Dx()*4, func(y0, y1 int) {
		for py := y0; py < y1; py++ {
			dy := (float64(py) + 0.5) - cy
			for px := area.Min.X; px < area.Max.X; px++ {
				var maskA uint16 = 65535
				if clip != nil {
					maskA = clip.Alpha16At(px, py).A
					if maskA == 0 {
						continue
					}
				}
				dx := (float64(px) + 0.5) - cx
				// Inverse rotation (clockwise Angle -> rotate by -Angle).
				lx := dx*cos + dy*sin
				ly := -dx*sin + dy*cos

				u := (lx + hw) * invDW
				v := (ly + hh) * invDH
				if u < 0 || u >= srcWF || v < 0 || v >= srcHF {
					continue
				}

				var r16, g16, b16, a16 uint16
				if nearest {
					sx := min(srcW-1, max(0, int(math.Floor(u))))
					sy := min(srcH-1, max(0, int(math.Floor(v))))
					off := src.PixOffset(src.Rect.Min.X+sx, src.Rect.Min.Y+sy)
					p := src.Pix[off : off+4 : off+4]
					r16 = uint16(p[0]) * 257
					g16 = uint16(p[1]) * 257
					b16 = uint16(p[2]) * 257
					a16 = uint16(p[3]) * 257
				} else {
					r16, g16, b16, a16 = sampleNRGBABilinear(src, u, v)
				}
				if a16 == 0 {
					continue
				}
				if opacity != 65535 {
					a16 = mul16(a16, opacity)
				}
				if clip != nil {
					a16 = mul16(a16, maskA)
				}
				if a16 == 0 {
					continue
				}
				BlendPixelInSpace(dst, px, py, r16, g16, b16, a16, mode, colorSpace)
			}
		}
	})
	return nil
}
