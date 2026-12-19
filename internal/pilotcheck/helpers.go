package pilotcheck

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// FileRecord identifies a file on disk and its SHA-256 digest.
type FileRecord struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// EngineJSONFunc invokes the project engine CLI with arguments and parses its JSON object output.
type EngineJSONFunc func(args ...string) (map[string]any, error)

// OverlayHighlight pairs a hex or named color with a binary mask image (255 = highlighted).
type OverlayHighlight struct {
	Color string
	Mask  *image.Gray
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fileRecord(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": path, "sha256": sha256Hex(data)}, nil
}

func uuid4Hex() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[:])
}

// pyJSONDumps encodes v with sorted object keys, ensure_ascii=False, and either Python's default
// separators (", ", ": ") when compact is false or (",", ":") when compact is true.
func pyJSONDumps(v any, compact bool) ([]byte, error) {
	var buf bytes.Buffer
	if err := writePyJSON(&buf, v, compact); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writePyJSON(buf *bytes.Buffer, v any, compact bool) error {
	itemSep, kvSep := ", ", ": "
	if compact {
		itemSep, kvSep = ",", ":"
	}
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		writeJSONString(buf, x)
	case json.Number:
		buf.WriteString(x.String())
	case int:
		buf.WriteString(strconv.Itoa(x))
	case int64:
		buf.WriteString(strconv.FormatInt(x, 10))
	case uint64:
		buf.WriteString(strconv.FormatUint(x, 10))
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return fmt.Errorf("non-finite float in JSON: %v", x)
		}
		buf.WriteString(formatPyFloat(float64(x)))
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Errorf("non-finite float in JSON: %v", x)
		}
		buf.WriteString(formatPyFloat(x))
	case []any:
		buf.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				buf.WriteString(itemSep)
			}
			if err := writePyJSON(buf, item, compact); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case []string:
		buf.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				buf.WriteString(itemSep)
			}
			writeJSONString(buf, item)
		}
		buf.WriteByte(']')
	case []int:
		buf.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				buf.WriteString(itemSep)
			}
			buf.WriteString(strconv.Itoa(item))
		}
		buf.WriteByte(']')
	case []float64:
		buf.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				buf.WriteString(itemSep)
			}
			if math.IsNaN(item) || math.IsInf(item, 0) {
				return fmt.Errorf("non-finite float in JSON: %v", item)
			}
			buf.WriteString(formatPyFloat(item))
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteString(itemSep)
			}
			writeJSONString(buf, k)
			buf.WriteString(kvSep)
			if err := writePyJSON(buf, x[k], compact); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		var raw bytes.Buffer
		enc := json.NewEncoder(&raw)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(v); err != nil {
			return err
		}
		dec := json.NewDecoder(bytes.NewReader(raw.Bytes()))
		dec.UseNumber()
		var generic any
		if err := dec.Decode(&generic); err != nil {
			return err
		}
		return writePyJSON(buf, generic, compact)
	}
	return nil
}

func formatPyFloat(f float64) string {
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func writeJSONString(buf *bytes.Buffer, s string) {
	var raw bytes.Buffer
	enc := json.NewEncoder(&raw)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	b := raw.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	buf.Write(b)
}

func deepCloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return deepCloneMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = deepCloneValue(item)
		}
		return out
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out
	case []int:
		out := make([]int, len(x))
		copy(out, x)
		return out
	case []float64:
		out := make([]float64, len(x))
		copy(out, x)
		return out
	case []map[string]any:
		out := make([]map[string]any, len(x))
		for i, item := range x {
			out[i] = deepCloneMap(item)
		}
		return out
	default:
		return v
	}
}

func deepCloneMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = deepCloneValue(v)
	}
	return out
}

func jsonEqual(a, b any) bool {
	ja, errA := pyJSONDumps(a, true)
	jb, errB := pyJSONDumps(b, true)
	if errA != nil || errB != nil {
		return false
	}
	return bytes.Equal(ja, jb)
}

func asFloat64(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint64:
		return float64(x), true
	case uint32:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func asStrictInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case int32:
		return int(x), true
	case json.Number:
		i, err := x.Int64()
		return int(i), err == nil
	case float64:
		if math.Trunc(x) == x && !math.IsNaN(x) && !math.IsInf(x, 0) {
			return int(x), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func asBool(v any) (bool, bool) {
	b, ok := v.(bool)
	return b, ok
}

func asString(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func asSliceOfMaps(v any) ([]map[string]any, bool) {
	switch x := v.(type) {
	case []map[string]any:
		return x, true
	case []any:
		out := make([]map[string]any, len(x))
		for i, item := range x {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, false
			}
			out[i] = m
		}
		return out, true
	default:
		return nil, false
	}
}

func asStringSlice(v any) ([]string, bool) {
	switch x := v.(type) {
	case []string:
		return x, true
	case []any:
		out := make([]string, len(x))
		for i, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, false
			}
			out[i] = s
		}
		return out, true
	default:
		return nil, false
	}
}

func isTruthy(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x != ""
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case float32:
		return x != 0
	case json.Number:
		f, err := x.Float64()
		return err == nil && f != 0
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	case []map[string]any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}

func snapshotIdentity(report map[string]any) (map[string]any, error) {
	keys := []string{"project_id", "revision_id", "revision", "render_profile"}
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		v, ok := report[k]
		if !ok || !isTruthy(v) {
			return nil, errors.New("the engine must return an identified directory project revision")
		}
		out[k] = v
	}
	return out, nil
}

func validateBox(box []int, label string, width, height int) error {
	if len(box) != 4 {
		return fmt.Errorf("invalid rectangle for %s", label)
	}
	left, top, right, bottom := box[0], box[1], box[2], box[3]
	if !(0 <= left && left < right && right <= width && 0 <= top && top < bottom && bottom <= height) {
		return fmt.Errorf("%s must fit inside %d × %d", label, width, height)
	}
	return nil
}

func toNRGBA(img image.Image) *image.NRGBA {
	if n, ok := img.(*image.NRGBA); ok {
		b := n.Bounds()
		if b.Min.X == 0 && b.Min.Y == 0 && n.Stride == b.Dx()*4 {
			return n
		}
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	return out
}

func readRGBA(path string) (*image.NRGBA, FileRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, FileRecord{}, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, FileRecord{}, err
	}
	return toNRGBA(img), FileRecord{Path: path, SHA256: sha256Hex(data)}, nil
}

func savePNG(path string, img image.Image) error {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func alphaCompositeNRGBA(dst, src *image.NRGBA) *image.NRGBA {
	b := dst.Bounds()
	out := image.NewNRGBA(b)
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			off := y*out.Stride + x*4
			dr, dg, db, da := float64(dst.Pix[off])/255, float64(dst.Pix[off+1])/255, float64(dst.Pix[off+2])/255, float64(dst.Pix[off+3])/255
			sr, sg, sb, sa := float64(src.Pix[off])/255, float64(src.Pix[off+1])/255, float64(src.Pix[off+2])/255, float64(src.Pix[off+3])/255
			oa := sa + da*(1-sa)
			if oa <= 0 {
				continue
			}
			or := (sr*sa + dr*da*(1-sa)) / oa
			og := (sg*sa + dg*da*(1-sa)) / oa
			ob := (sb*sa + db*da*(1-sa)) / oa
			out.Pix[off] = uint8(math.Round(or * 255))
			out.Pix[off+1] = uint8(math.Round(og * 255))
			out.Pix[off+2] = uint8(math.Round(ob * 255))
			out.Pix[off+3] = uint8(math.Round(oa * 255))
		}
	}
	return out
}

func comparisonRGB(rgba *image.NRGBA, background color.NRGBA, alphaMode string) *image.NRGBA {
	b := rgba.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	if alphaMode == "stored-rgb" {
		copy(out.Pix, rgba.Pix)
		for i := 3; i < len(out.Pix); i += 4 {
			out.Pix[i] = 255
		}
		return out
	}
	bg := image.NewNRGBA(out.Bounds())
	for i := 0; i < len(bg.Pix); i += 4 {
		bg.Pix[i] = background.R
		bg.Pix[i+1] = background.G
		bg.Pix[i+2] = background.B
		bg.Pix[i+3] = 255
	}
	return alphaCompositeNRGBA(bg, rgba)
}

func thresholdMask(img *image.Gray, threshold uint8) *image.Gray {
	b := img.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			v := img.GrayAt(b.Min.X+x, b.Min.Y+y).Y
			if v >= threshold {
				out.Pix[y*out.Stride+x] = 255
			}
		}
	}
	return out
}

func alphaChannel(img *image.NRGBA) *image.Gray {
	b := img.Bounds()
	out := image.NewGray(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Pix[y*out.Stride+x] = img.Pix[y*img.Stride+x*4+3]
		}
	}
	return out
}

func changedPixelMask(a, b *image.NRGBA) *image.Gray {
	ba := a.Bounds()
	out := image.NewGray(image.Rect(0, 0, ba.Dx(), ba.Dy()))
	for y := 0; y < ba.Dy(); y++ {
		for x := 0; x < ba.Dx(); x++ {
			oa := y*a.Stride + x*4
			ob := y*b.Stride + x*4
			if a.Pix[oa] != b.Pix[ob] || a.Pix[oa+1] != b.Pix[ob+1] || a.Pix[oa+2] != b.Pix[ob+2] || a.Pix[oa+3] != b.Pix[ob+3] {
				out.Pix[y*out.Stride+x] = 255
			}
		}
	}
	return out
}

func darkerMask(a, b *image.Gray) *image.Gray {
	ba := a.Bounds()
	out := image.NewGray(image.Rect(0, 0, ba.Dx(), ba.Dy()))
	for y := 0; y < ba.Dy(); y++ {
		for x := 0; x < ba.Dx(); x++ {
			va := a.Pix[y*a.Stride+x]
			vb := b.Pix[y*b.Stride+x]
			if va < vb {
				out.Pix[y*out.Stride+x] = va
			} else {
				out.Pix[y*out.Stride+x] = vb
			}
		}
	}
	return out
}

func pixelCount(mask *image.Gray) int {
	b := mask.Bounds()
	n := 0
	for y := 0; y < b.Dy(); y++ {
		row := mask.Pix[y*mask.Stride : y*mask.Stride+b.Dx()]
		for _, v := range row {
			if v == 255 {
				n++
			}
		}
	}
	return n
}

func maskBounds(mask *image.Gray) (image.Rectangle, bool) {
	b := mask.Bounds()
	minX, minY := b.Dx(), b.Dy()
	maxX, maxY := -1, -1
	for y := 0; y < b.Dy(); y++ {
		row := mask.Pix[y*mask.Stride : y*mask.Stride+b.Dx()]
		for x, v := range row {
			if v != 0 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < 0 {
		return image.Rectangle{}, false
	}
	return image.Rect(b.Min.X+minX, b.Min.Y+minY, b.Min.X+maxX+1, b.Min.Y+maxY+1), true
}

func cropNRGBA(img *image.NRGBA, box image.Rectangle) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, box.Dx(), box.Dy()))
	draw.Draw(out, out.Bounds(), img, box.Min, draw.Src)
	return out
}

func cropGray(img *image.Gray, box image.Rectangle) *image.Gray {
	out := image.NewGray(image.Rect(0, 0, box.Dx(), box.Dy()))
	for y := 0; y < box.Dy(); y++ {
		srcY := box.Min.Y - img.Bounds().Min.Y + y
		srcX := box.Min.X - img.Bounds().Min.X
		copy(out.Pix[y*out.Stride:y*out.Stride+box.Dx()], img.Pix[srcY*img.Stride+srcX:srcY*img.Stride+srcX+box.Dx()])
	}
	return out
}

func parseHexColor(s string) (color.NRGBA, error) {
	t := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "#")
	if len(t) == 6 {
		b, err := hex.DecodeString(t)
		if err != nil {
			return color.NRGBA{}, err
		}
		return color.NRGBA{R: b[0], G: b[1], B: b[2], A: 255}, nil
	}
	switch t {
	case "black":
		return color.NRGBA{0, 0, 0, 255}, nil
	case "white":
		return color.NRGBA{255, 255, 255, 255}, nil
	case "magenta":
		return color.NRGBA{255, 0, 255, 255}, nil
	default:
		return color.NRGBA{}, fmt.Errorf("unsupported color: %q", s)
	}
}

func rgbToGray(r, g, b uint8) uint8 {
	// ITU-R 601-2 luma transform matching PIL convert("L").
	return uint8((299*uint32(r) + 587*uint32(g) + 114*uint32(b) + 500) / 1000)
}

func overlay(draft *image.NRGBA, highlights []OverlayHighlight) *image.NRGBA {
	b := draft.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	bg := color.NRGBA{R: 0x20, G: 0x20, B: 0x28, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := y*draft.Stride + x*4
			l := float64(rgbToGray(draft.Pix[off], draft.Pix[off+1], draft.Pix[off+2]))
			out.Pix[off] = uint8(math.Round(float64(bg.R)*0.45 + l*0.55))
			out.Pix[off+1] = uint8(math.Round(float64(bg.G)*0.45 + l*0.55))
			out.Pix[off+2] = uint8(math.Round(float64(bg.B)*0.45 + l*0.55))
			out.Pix[off+3] = 255
		}
	}
	for _, hl := range highlights {
		c, err := parseHexColor(hl.Color)
		if err != nil {
			continue
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if hl.Mask.Pix[y*hl.Mask.Stride+x] != 0 {
					off := y*out.Stride + x*4
					out.Pix[off] = c.R
					out.Pix[off+1] = c.G
					out.Pix[off+2] = c.B
					out.Pix[off+3] = 255
				}
			}
		}
	}
	return out
}

func makeBoard(images []*image.NRGBA, box image.Rectangle, labels []string) *image.NRGBA {
	crops := make([]*image.NRGBA, len(images))
	for i, img := range images {
		crops[i] = cropNRGBA(img, box)
	}
	size := crops[0].Bounds().Size()
	scale := math.Min(1.5, math.Min(460.0/float64(size.X), 720.0/float64(size.Y)))
	width := max(1, int(math.RoundToEven(float64(size.X)*scale)))
	height := max(1, int(math.RoundToEven(float64(size.Y)*scale)))
	column := max(width, 64)
	gutter, header := 12, 24
	board := image.NewNRGBA(image.Rect(0, 0, len(crops)*(column+gutter)-gutter, height+header))
	bg := color.NRGBA{R: 0x20, G: 0x20, B: 0x28, A: 255}
	draw.Draw(board, board.Bounds(), &image.Uniform{bg}, image.Point{}, draw.Src)
	face := basicfont.Face7x13
	for i, crop := range crops {
		x := i * (column + gutter)
		d := &font.Drawer{
			Dst:  board,
			Src:  image.NewUniform(color.NRGBA{255, 255, 255, 255}),
			Face: face,
			Dot:  fixed.P(x+6, 17),
		}
		if i < len(labels) {
			d.DrawString(labels[i])
		}
		resized := image.NewNRGBA(image.Rect(0, 0, width, height))
		xdraw.CatmullRom.Scale(resized, resized.Bounds(), crop, crop.Bounds(), xdraw.Src, nil)
		draw.Draw(board, image.Rect(x, header, x+width, header+height), resized, image.Point{}, draw.Src)
	}
	return board
}

func sampleErrorPixels(mask *image.Gray, box [4]int, origin [2]int, limit int) [][2]int {
	crop := cropGray(mask, image.Rect(box[0]-origin[0], box[1]-origin[1], box[2]-origin[0], box[3]-origin[1]))
	total := pixelCount(crop)
	count := min(total, limit)
	if count == 0 {
		return [][2]int{}
	}
	indices := make(map[int]struct{}, count)
	for i := 0; i < count; i++ {
		idx := ((2*i + 1) * total) / (2 * count)
		indices[idx] = struct{}{}
	}
	points := make([][2]int, 0, count)
	seen := 0
	w := crop.Bounds().Dx()
	h := crop.Bounds().Dy()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if crop.Pix[y*crop.Stride+x] != 255 {
				continue
			}
			if _, ok := indices[seen]; ok {
				points = append(points, [2]int{box[0] + x, box[1] + y})
			}
			seen++
		}
	}
	return points
}
