package refdiag

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	_ "golang.org/x/image/webp"
)

// FileRecord identifies an input or output file by path and SHA-256 digest.
type FileRecord struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// FocusMaskInfo describes a loaded focus mask.
type FocusMaskInfo struct {
	Path         string `json:"path"`
	SHA256       string `json:"sha256"`
	Channel      string `json:"channel"`
	IncludedFrom int    `json:"included_from"`
}

// ReadFileRecord hashes path with SHA-256.
func ReadFileRecord(path string) (FileRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return FileRecord{}, err
	}
	sum := sha256.Sum256(data)
	return FileRecord{Path: path, SHA256: hex.EncodeToString(sum[:])}, nil
}

// SHA256Hex returns the hex-encoded SHA-256 of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// jpegEXIFOrientation parses the TIFF orientation tag (0x0112) from a JPEG APP1 segment.
// Returns 1 when not a JPEG or when no orientation tag is present.
func jpegEXIFOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			break
		}
		marker := data[pos+1]
		if marker == 0xDA || marker == 0xD9 {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos+2 : pos+4]))
		if segLen < 2 || pos+2+segLen > len(data) {
			break
		}
		if marker == 0xE1 && segLen >= 16 && string(data[pos+4:pos+10]) == "Exif\x00\x00" {
			tiff := data[pos+10 : pos+2+segLen]
			if len(tiff) < 8 {
				return 1
			}
			var bo binary.ByteOrder
			switch string(tiff[:2]) {
			case "II":
				bo = binary.LittleEndian
			case "MM":
				bo = binary.BigEndian
			default:
				return 1
			}
			if bo.Uint16(tiff[2:4]) != 42 {
				return 1
			}
			ifdOff := int(bo.Uint32(tiff[4:8]))
			if ifdOff < 0 || ifdOff+2 > len(tiff) {
				return 1
			}
			entries := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
			for i := 0; i < entries; i++ {
				e := ifdOff + 2 + i*12
				if e+12 > len(tiff) {
					break
				}
				if bo.Uint16(tiff[e:e+2]) == 0x0112 {
					return int(bo.Uint16(tiff[e+8 : e+10]))
				}
			}
			return 1
		}
		pos += 2 + segLen
	}
	return 1
}

// applyEXIFOrientation transforms an RGBA image according to EXIF orientation 1..8.
func applyEXIFOrientation(src *RGBA, orient int) *RGBA {
	if orient <= 1 || orient > 8 {
		return src
	}
	w, h := src.W, src.H
	var dst *RGBA
	if orient >= 5 {
		dst = NewRGBA(h, w)
	} else {
		dst = NewRGBA(w, h)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch orient {
			case 2:
				nx, ny = w-1-x, y
			case 3:
				nx, ny = w-1-x, h-1-y
			case 4:
				nx, ny = x, h-1-y
			case 5:
				nx, ny = y, x
			case 6:
				nx, ny = h-1-y, x
			case 7:
				nx, ny = h-1-y, w-1-x
			case 8:
				nx, ny = y, w-1-x
			}
			copy(dst.Pix[(ny*dst.W+nx)*4:(ny*dst.W+nx)*4+4], src.Pix[(y*w+x)*4:(y*w+x)*4+4])
		}
	}
	return dst
}

// ReadRGBABytes decodes image bytes into straight-alpha RGBA applying EXIF orientation.
func ReadRGBABytes(data []byte) (*RGBA, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	rgba := FromImage(img)
	orient := jpegEXIFOrientation(data)
	return applyEXIFOrientation(rgba, orient), nil
}

// ReadRGBA reads an image file, applies EXIF orientation, and returns RGBA + FileRecord.
func ReadRGBA(path string) (*RGBA, FileRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, FileRecord{}, err
	}
	rgba, err := ReadRGBABytes(data)
	if err != nil {
		return nil, FileRecord{}, err
	}
	return rgba, FileRecord{Path: path, SHA256: SHA256Hex(data)}, nil
}

// ReadFrame reads an image enforcing the likeness/motion 8 MP and 4096 px limit.
func ReadFrame(path string) (*RGBA, FileRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, FileRecord{}, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, FileRecord{}, err
	}
	if max(cfg.Width, cfg.Height) > 4096 || cfg.Width*cfg.Height > 8_000_000 {
		return nil, FileRecord{}, fmt.Errorf("Likeness review supports up to 8 MP and a 4096 px side")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, FileRecord{}, err
	}
	return FromImage(img), FileRecord{Path: path, SHA256: SHA256Hex(data)}, nil
}

// ReadFocusMask loads an aligned grayscale or alpha focus mask thresholded at 128.
func ReadFocusMask(path string, w, h int) (*Gray, FocusMaskInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, FocusMaskInfo{}, err
	}
	raw, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, FocusMaskInfo{}, err
	}
	orient := jpegEXIFOrientation(data)
	rgba := applyEXIFOrientation(FromImage(raw), orient)
	if rgba.W != w || rgba.H != h {
		return nil, FocusMaskInfo{}, fmt.Errorf("focus mask must have the same pixel size as the images: (%d, %d) vs (%d, %d)", rgba.W, rgba.H, w, h)
	}
	var ch *Gray
	var chName string
	switch raw.(type) {
	case *image.NRGBA, *image.NRGBA64, *image.RGBA, *image.RGBA64, *image.Alpha, *image.Alpha16:
		ch = rgba.Channel(3)
		chName = "alpha"
	case *image.Paletted:
		hasAlpha := false
		for _, c := range raw.(*image.Paletted).Palette {
			_, _, _, a := c.RGBA()
			if a != 0xFFFF {
				hasAlpha = true
				break
			}
		}
		if hasAlpha {
			ch = rgba.Channel(3)
			chName = "alpha"
		} else {
			return nil, FocusMaskInfo{}, errors.New("focus mask needs a grayscale or alpha channel")
		}
	case *image.Gray, *image.Gray16:
		ch = rgba.L()
		chName = "grayscale"
	default:
		return nil, FocusMaskInfo{}, errors.New("focus mask needs a grayscale or alpha channel")
	}
	return ch.Threshold(128), FocusMaskInfo{
		Path:         path,
		SHA256:       SHA256Hex(data),
		Channel:      chName,
		IncludedFrom: 128,
	}, nil
}

var pngBufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

// WritePNG writes an image.Image to path as PNG, creating parent directories.
// Uses png.BestSpeed to avoid slow zlib level-6/9 compression on diagnostic outputs.
func WritePNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	buf := pngBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	defer pngBufPool.Put(buf)
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

type pngWriteJob struct {
	path string
	img  image.Image
}

// writePNGsParallel encodes and writes multiple PNG files concurrently.
func writePNGsParallel(jobs []pngWriteJob) error {
	if len(jobs) == 0 {
		return nil
	}
	if len(jobs) == 1 {
		return WritePNG(jobs[0].path, jobs[0].img)
	}
	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		go func(i int, j pngWriteJob) {
			defer wg.Done()
			errs[i] = WritePNG(j.path, j.img)
		}(i, j)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// WriteJSON writes indented UTF-8 JSON with trailing newline.
func WriteJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := marshalNoEscape(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// WriteJSONExclusive writes JSON only if path does not already exist.
func WriteJSONExclusive(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := marshalNoEscape(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ComparisonRGB converts RGBA to RGB using either "composite" or "stored-rgb" alpha mode.
func ComparisonRGB(rgba *RGBA, bg [3]uint8, alphaMode string) *RGB {
	if alphaMode == "stored-rgb" {
		return rgba.RGB()
	}
	return rgba.CompositeOver(bg)
}

// ValidateBox validates a [left, top, right, bottom) box inside width x height.
func ValidateBox(box Box, label string, w, h int) error {
	if !(0 <= box[0] && box[0] < box[2] && box[2] <= w && 0 <= box[1] && box[1] < box[3] && box[3] <= h) {
		return fmt.Errorf("%s must fit inside %d × %d", label, w, h)
	}
	return nil
}

// ValidateSampleScale enforces sample_scale in 1..4.
func ValidateSampleScale(scale int) error {
	if scale < 1 || scale > 4 {
		return errors.New("sample_scale must be an integer from 1 to 4")
	}
	return nil
}

// ReadRegionsJSON parses a JSON object mapping non-blank names to [l, t, r, b] boxes.
func ReadRegionsJSON(path string, w, h int) (map[string]Box, []string, error) {
	if path == "" {
		return map[string]Box{}, nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	data = stripUTF8BOM(data)
	var raw map[string][]int
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, nil, errors.New("regions must be a JSON object mapping names to [left, top, right, bottom]")
	}
	order := orderedJSONKeys(data)
	out := make(map[string]Box, len(raw))
	for _, name := range order {
		coords, ok := raw[name]
		if !ok {
			continue
		}
		if strings.TrimSpace(name) == "" {
			return nil, nil, errors.New("region name cannot be blank")
		}
		if len(coords) != 4 {
			return nil, nil, fmt.Errorf("invalid rectangle for region %q", name)
		}
		box := Box{coords[0], coords[1], coords[2], coords[3]}
		if err := ValidateBox(box, fmt.Sprintf("region %q", name), w, h); err != nil {
			return nil, nil, err
		}
		out[name] = box
	}
	return out, order, nil
}

func stripUTF8BOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}

// orderedJSONKeys extracts top-level object keys in file order.
func orderedJSONKeys(data []byte) []string {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			break
		}
		if s, ok := k.(string); ok {
			keys = append(keys, s)
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			break
		}
	}
	return keys
}

// RoundN rounds v to n decimal places using round-half-to-even (matching Python round).
func RoundN(v float64, n int) float64 {
	if n == 0 {
		return math.RoundToEven(v)
	}
	p := math.Pow(10, float64(n))
	return math.RoundToEven(v*p) / p
}

// ---------------------------------------------------------------------------
// Resampling (Pillow-compatible AFFINE BICUBIC / BILINEAR / LANCZOS / NEAREST).

// cubicWeight is Pillow's Catmull-Rom bicubic filter (a = -0.5).
func cubicWeight(x float64) float64 {
	if x < 0 {
		x = -x
	}
	const a = -0.5
	if x < 1 {
		return ((a+2)*x-(a+3))*x*x + 1
	}
	if x < 2 {
		return (((a*x-5*a)*x)+8*a)*x - 4*a
	}
	return 0
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Floor(v + 0.5))
}

// AffineTransformRGBA applies an affine inverse mapping (sx = a*(x+0.5)+b*(y+0.5)+c,
// sy = d*(x+0.5)+e*(y+0.5)+f) matching Pillow's Image.transform(size, AFFINE, coeffs, BICUBIC/BILINEAR).
func AffineTransformRGBA(src *RGBA, w, h int, coeffs [6]float64, bicubic bool) *RGBA {
	dst := NewRGBA(w, h)
	a, b, c, d, e, f := coeffs[0], coeffs[1], coeffs[2], coeffs[3], coeffs[4], coeffs[5]
	sw, sh := src.W, src.H
	parallelPixels(w, h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			cy := float64(y) + 0.5
			for x := 0; x < w; x++ {
				cx := float64(x) + 0.5
				sx := a*cx + b*cy + c
				sy := d*cx + e*cy + f
				if sx < 0 || sx >= float64(sw) || sy < 0 || sy >= float64(sh) {
					continue
				}
				di := (y*w + x) * 4
				if !bicubic {
					ux := sx - 0.5
					uy := sy - 0.5
					x0 := int(math.Floor(ux))
					y0 := int(math.Floor(uy))
					fx := ux - float64(x0)
					fy := uy - float64(y0)
					ix0, ix1 := clampInt(x0, 0, sw-1), clampInt(x0+1, 0, sw-1)
					iy0, iy1 := clampInt(y0, 0, sh-1), clampInt(y0+1, 0, sh-1)
					p00 := (iy0*sw + ix0) * 4
					p10 := (iy0*sw + ix1) * 4
					p01 := (iy1*sw + ix0) * 4
					p11 := (iy1*sw + ix1) * 4
					for ch := 0; ch < 4; ch++ {
						top := float64(src.Pix[p00+ch])*(1-fx) + float64(src.Pix[p10+ch])*fx
						bot := float64(src.Pix[p01+ch])*(1-fx) + float64(src.Pix[p11+ch])*fx
						dst.Pix[di+ch] = clampU8(top*(1-fy) + bot*fy)
					}
					continue
				}
				ux := sx - 0.5
				uy := sy - 0.5
				x0 := int(math.Floor(ux))
				y0 := int(math.Floor(uy))
				fx := ux - float64(x0)
				fy := uy - float64(y0)
				var wx, wy [4]float64
				for k := 0; k < 4; k++ {
					wx[k] = cubicWeight(float64(k-1) - fx)
					wy[k] = cubicWeight(float64(k-1) - fy)
				}
				var acc [4]float64
				for ky := 0; ky < 4; ky++ {
					iy := clampInt(y0+ky-1, 0, sh-1)
					wyk := wy[ky]
					for kx := 0; kx < 4; kx++ {
						ix := clampInt(x0+kx-1, 0, sw-1)
						wt := wyk * wx[kx]
						si := (iy*sw + ix) * 4
						acc[0] += float64(src.Pix[si]) * wt
						acc[1] += float64(src.Pix[si+1]) * wt
						acc[2] += float64(src.Pix[si+2]) * wt
						acc[3] += float64(src.Pix[si+3]) * wt
					}
				}
				dst.Pix[di] = clampU8(acc[0])
				dst.Pix[di+1] = clampU8(acc[1])
				dst.Pix[di+2] = clampU8(acc[2])
				dst.Pix[di+3] = clampU8(acc[3])
			}
		}
	})
	return dst
}

// OffsetGray shifts g by (dx, dy) using Pillow's AFFINE BILINEAR transform:
// out[x, y] = src[x + dx, y + dy], with 0 outside [0, W) x [0, H).
func OffsetGray(g *Gray, dx, dy float64) *Gray {
	w, h := g.W, g.H
	dst := NewGray(w, h)
	parallelRows(h, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			sy := float64(y) + 0.5 + dy
			if sy < 0 || sy >= float64(h) {
				continue
			}
			uy := sy - 0.5
			y0 := int(math.Floor(uy))
			fy := uy - float64(y0)
			iy0, iy1 := clampInt(y0, 0, h-1), clampInt(y0+1, 0, h-1)
			row0 := g.Pix[iy0*w : (iy0+1)*w]
			row1 := g.Pix[iy1*w : (iy1+1)*w]
			outRow := dst.Pix[y*w : (y+1)*w]
			for x := 0; x < w; x++ {
				sx := float64(x) + 0.5 + dx
				if sx < 0 || sx >= float64(w) {
					continue
				}
				ux := sx - 0.5
				x0 := int(math.Floor(ux))
				fx := ux - float64(x0)
				ix0, ix1 := clampInt(x0, 0, w-1), clampInt(x0+1, 0, w-1)
				top := float64(row0[ix0])*(1-fx) + float64(row0[ix1])*fx
				bot := float64(row1[ix0])*(1-fx) + float64(row1[ix1])*fx
				outRow[x] = uint8(math.Floor(top*(1-fy) + bot*fy + 0.5))
			}
		}
	})
	return dst
}

// ResizeNearest scales an RGB image with nearest-neighbor resampling.
func ResizeNearest(src *RGB, dw, dh int) *RGB {
	dst := &RGB{W: dw, H: dh, Pix: make([]uint8, dw*dh*3)}
	for y := 0; y < dh; y++ {
		sy := (y * src.H) / dh
		for x := 0; x < dw; x++ {
			sx := (x * src.W) / dw
			si := (sy*src.W + sx) * 3
			di := (y*dw + x) * 3
			dst.Pix[di], dst.Pix[di+1], dst.Pix[di+2] = src.Pix[si], src.Pix[si+1], src.Pix[si+2]
		}
	}
	return dst
}

func sinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	px := math.Pi * x
	return math.Sin(px) / px
}

func lanczosKernel(x float64) float64 {
	ax := math.Abs(x)
	if ax >= 3 {
		return 0
	}
	return sinc(ax) * sinc(ax/3)
}

func triangleKernel(x float64) float64 {
	ax := math.Abs(x)
	if ax >= 1 {
		return 0
	}
	return 1 - ax
}

// ResizeLanczosRGB resizes an RGB image with separable 3-lobe Lanczos resampling (matching Pillow LANCZOS).
func ResizeLanczosRGB(src *RGB, dw, dh int) *RGB {
	if dw == src.W && dh == src.H {
		return src.Clone()
	}
	if dw <= 0 || dh <= 0 {
		return &RGB{W: dw, H: dh}
	}
	// Horizontal pass into float64 buffer.
	tmp := make([]float64, dw*src.H*3)
	scaleX := float64(src.W) / float64(dw)
	filterScaleX := max(1.0, scaleX)
	supportX := 3.0 * filterScaleX
	parallelRows(src.H, func(lo, hi int) {
		for x := 0; x < dw; x++ {
			center := (float64(x) + 0.5) * scaleX
			xmin := max(0, int(math.Floor(center-supportX)))
			xmax := min(src.W, int(math.Ceil(center+supportX)))
			var wsum float64
			ws := make([]float64, xmax-xmin)
			for i := xmin; i < xmax; i++ {
				wt := lanczosKernel((float64(i) + 0.5 - center) / filterScaleX)
				ws[i-xmin] = wt
				wsum += wt
			}
			if wsum == 0 {
				wsum = 1
			}
			for y := lo; y < hi; y++ {
				var r, g, b float64
				row := y * src.W * 3
				for i := xmin; i < xmax; i++ {
					wt := ws[i-xmin]
					si := row + i*3
					r += float64(src.Pix[si]) * wt
					g += float64(src.Pix[si+1]) * wt
					b += float64(src.Pix[si+2]) * wt
				}
				ti := (y*dw + x) * 3
				tmp[ti], tmp[ti+1], tmp[ti+2] = r/wsum, g/wsum, b/wsum
			}
		}
	})
	// Vertical pass.
	dst := &RGB{W: dw, H: dh, Pix: make([]uint8, dw*dh*3)}
	scaleY := float64(src.H) / float64(dh)
	filterScaleY := max(1.0, scaleY)
	supportY := 3.0 * filterScaleY
	parallelRows(dh, func(lo, hi int) {
		for y := lo; y < hi; y++ {
			center := (float64(y) + 0.5) * scaleY
			ymin := max(0, int(math.Floor(center-supportY)))
			ymax := min(src.H, int(math.Ceil(center+supportY)))
			var wsum float64
			ws := make([]float64, ymax-ymin)
			for j := ymin; j < ymax; j++ {
				wt := lanczosKernel((float64(j) + 0.5 - center) / filterScaleY)
				ws[j-ymin] = wt
				wsum += wt
			}
			if wsum == 0 {
				wsum = 1
			}
			for x := 0; x < dw; x++ {
				var r, g, b float64
				for j := ymin; j < ymax; j++ {
					wt := ws[j-ymin]
					ti := (j*dw + x) * 3
					r += tmp[ti] * wt
					g += tmp[ti+1] * wt
					b += tmp[ti+2] * wt
				}
				di := (y*dw + x) * 3
				dst.Pix[di] = clampU8(r / wsum)
				dst.Pix[di+1] = clampU8(g / wsum)
				dst.Pix[di+2] = clampU8(b / wsum)
			}
		}
	})
	return dst
}

// ThumbnailRGB scales m down (never up) to fit within maxW x maxH preserving aspect ratio.
func ThumbnailRGB(m *RGB, maxW, maxH int) *RGB {
	if m.W <= maxW && m.H <= maxH {
		return m.Clone()
	}
	x, y := float64(m.W), float64(m.H)
	if x > float64(maxW) {
		y = max(math.Floor(y*float64(maxW)/x+0.5), 1)
		x = float64(maxW)
	}
	if y > float64(maxH) {
		x = max(math.Floor(x*float64(maxH)/y+0.5), 1)
		y = float64(maxH)
	}
	return ResizeLanczosRGB(m, max(1, int(x)), max(1, int(y)))
}

// ResizeBilinearF64 resizes a float64 plane using Pillow's separable triangle (BILINEAR) filter.
func ResizeBilinearF64(src []float64, sw, sh, dw, dh int) []float64 {
	if sw == dw && sh == dh {
		return append([]float64(nil), src...)
	}
	tmp := make([]float64, dw*sh)
	scaleX := float64(sw) / float64(dw)
	fsX := max(1.0, scaleX)
	for x := 0; x < dw; x++ {
		center := (float64(x) + 0.5) * scaleX
		xmin := max(0, int(math.Floor(center-fsX)))
		xmax := min(sw, int(math.Ceil(center+fsX)))
		ws := make([]float64, xmax-xmin)
		var wsum float64
		for i := xmin; i < xmax; i++ {
			wt := triangleKernel((float64(i) + 0.5 - center) / fsX)
			ws[i-xmin] = wt
			wsum += wt
		}
		if wsum == 0 {
			wsum = 1
		}
		for y := 0; y < sh; y++ {
			var acc float64
			row := y * sw
			for i := xmin; i < xmax; i++ {
				acc += src[row+i] * ws[i-xmin]
			}
			tmp[y*dw+x] = acc / wsum
		}
	}
	dst := make([]float64, dw*dh)
	scaleY := float64(sh) / float64(dh)
	fsY := max(1.0, scaleY)
	for y := 0; y < dh; y++ {
		center := (float64(y) + 0.5) * scaleY
		ymin := max(0, int(math.Floor(center-fsY)))
		ymax := min(sh, int(math.Ceil(center+fsY)))
		ws := make([]float64, ymax-ymin)
		var wsum float64
		for j := ymin; j < ymax; j++ {
			wt := triangleKernel((float64(j) + 0.5 - center) / fsY)
			ws[j-ymin] = wt
			wsum += wt
		}
		if wsum == 0 {
			wsum = 1
		}
		for x := 0; x < dw; x++ {
			var acc float64
			for j := ymin; j < ymax; j++ {
				acc += tmp[j*dw+x] * ws[j-ymin]
			}
			dst[y*dw+x] = acc / wsum
		}
	}
	return dst
}

// ---------------------------------------------------------------------------
// Drawing helpers on RGB / masks.

// DrawText renders ASCII text onto m with basicfont.Face7x13 at top-left (x, y).
func DrawText(m *RGB, x, y int, text string, c [3]uint8) {
	dst := &rgbDrawTarget{m: m}
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(color.RGBA{R: c[0], G: c[1], B: c[2], A: 255}),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(x, y+11),
	}
	d.DrawString(text)
}

type rgbDrawTarget struct{ m *RGB }

func (t *rgbDrawTarget) ColorModel() color.Model { return color.RGBAModel }
func (t *rgbDrawTarget) Bounds() image.Rectangle { return image.Rect(0, 0, t.m.W, t.m.H) }
func (t *rgbDrawTarget) At(x, y int) color.Color {
	if x < 0 || y < 0 || x >= t.m.W || y >= t.m.H {
		return color.RGBA{}
	}
	i := (y*t.m.W + x) * 3
	return color.RGBA{R: t.m.Pix[i], G: t.m.Pix[i+1], B: t.m.Pix[i+2], A: 255}
}
func (t *rgbDrawTarget) Set(x, y int, c color.Color) {
	if x < 0 || y < 0 || x >= t.m.W || y >= t.m.H {
		return
	}
	r, g, b, a := c.RGBA()
	if a == 0 {
		return
	}
	i := (y*t.m.W + x) * 3
	t.m.Pix[i], t.m.Pix[i+1], t.m.Pix[i+2] = uint8(r>>8), uint8(g>>8), uint8(b>>8)
}

// DrawRectOutline draws a 1 px inclusive outline [x0..x1, y0..y1] matching Pillow ImageDraw.rectangle.
func DrawRectOutline(m *RGB, x0, y0, x1, y1 int, c [3]uint8) {
	plot := func(x, y int) {
		if x >= 0 && y >= 0 && x < m.W && y < m.H {
			i := (y*m.W + x) * 3
			m.Pix[i], m.Pix[i+1], m.Pix[i+2] = c[0], c[1], c[2]
		}
	}
	for x := x0; x <= x1; x++ {
		plot(x, y0)
		plot(x, y1)
	}
	for y := y0; y <= y1; y++ {
		plot(x0, y)
		plot(x1, y)
	}
}

// DrawPolyline draws a thick polyline onto m.
func DrawPolyline(m *RGB, pts [][2]float64, c [3]uint8, width int) {
	if width < 1 {
		width = 1
	}
	r := float64(width) * 0.5
	r2 := r * r
	plot := func(cx, cy float64) {
		ix0 := max(0, int(math.Floor(cx-r)))
		ix1 := min(m.W-1, int(math.Ceil(cx+r)))
		iy0 := max(0, int(math.Floor(cy-r)))
		iy1 := min(m.H-1, int(math.Ceil(cy+r)))
		for y := iy0; y <= iy1; y++ {
			dy := float64(y) - cy
			for x := ix0; x <= ix1; x++ {
				dx := float64(x) - cx
				if dx*dx+dy*dy <= r2+0.25 {
					i := (y*m.W + x) * 3
					m.Pix[i], m.Pix[i+1], m.Pix[i+2] = c[0], c[1], c[2]
				}
			}
		}
	}
	for i := 0; i+1 < len(pts); i++ {
		x0, y0 := pts[i][0], pts[i][1]
		x1, y1 := pts[i+1][0], pts[i+1][1]
		steps := max(1, int(math.Ceil(math.Hypot(x1-x0, y1-y0)*2)))
		for s := 0; s <= steps; s++ {
			t := float64(s) / float64(steps)
			plot(x0+(x1-x0)*t, y0+(y1-y0)*t)
		}
	}
}

// RasterizePolygon fills a polygon into a w x h boolean mask using scanline
// even-odd fill (matching Pillow ImageDraw.polygon).
func RasterizePolygon(w, h int, poly [][2]float64) []bool {
	mask := make([]bool, w*h)
	n := len(poly)
	if n < 3 {
		return mask
	}
	var xs []float64
	for y := 0; y < h; y++ {
		yf := float64(y) + 0.5
		xs = xs[:0]
		for i := 0; i < n; i++ {
			a := poly[i]
			b := poly[(i+1)%n]
			if (a[1] <= yf && b[1] > yf) || (b[1] <= yf && a[1] > yf) {
				t := (yf - a[1]) / (b[1] - a[1])
				xs = append(xs, a[0]+t*(b[0]-a[0]))
			}
		}
		// Insertion sort xs (polygons have at most 256 vertices).
		for i := 1; i < len(xs); i++ {
			v := xs[i]
			j := i - 1
			for j >= 0 && xs[j] > v {
				xs[j+1] = xs[j]
				j--
			}
			xs[j+1] = v
		}
		row := y * w
		for i := 0; i+1 < len(xs); i += 2 {
			x0 := max(0, int(math.Ceil(xs[i]-0.5)))
			x1 := min(w-1, int(math.Floor(xs[i+1]-0.5)))
			for x := x0; x <= x1; x++ {
				mask[row+x] = true
			}
		}
	}
	return mask
}
