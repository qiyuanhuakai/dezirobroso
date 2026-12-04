package pilot

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const pixelGridPrompt = "Editable palette-grid pixel art"

var pixelRunPath = regexp.MustCompile(`^M ([0-9]+) ([0-9]+) L ([0-9]+) ([0-9]+) L ([0-9]+) ([0-9]+) L ([0-9]+) ([0-9]+) Z$`)

func (rev Revision) IsPixelGrid() bool {
	return rev.Brief.PixelCellSize > 0 || rev.Brief.Prompt == pixelGridPrompt
}

func pixelRun(mark Mark) (image.Rectangle, error) {
	badRun := fmt.Errorf("E_PIXEL_GRID: paint %q is not an opaque pixel run", mark.ID)
	coords := pixelRunPath.FindStringSubmatch(mark.Path)
	if coords == nil || mark.Stage != Base || mark.Source != "" || mark.OverridePath != "" ||
		mark.Clip != "" || len(mark.OccludedBy) != 0 || mark.Stroke != 0 || mark.Pressure != nil ||
		mark.Hatch != nil || mark.Dry != nil || (mark.Opacity != nil && *mark.Opacity != 65535) {
		return image.Rectangle{}, badRun
	}
	var corners [8]int
	for i, coord := range coords[1:] {
		n, err := strconv.Atoi(coord)
		if err != nil {
			return image.Rectangle{}, badRun
		}
		corners[i] = n
	}
	x, y, right, bottom := corners[0], corners[1], corners[2], corners[5]
	if corners != [8]int{x, y, right, y, right, bottom, x, bottom} || x >= right || y >= bottom {
		return image.Rectangle{}, badRun
	}
	return image.Rect(x, y, right, bottom), nil
}

// WritePixelAseprite writes one editable RGBA frame at the project's logical
// cell size. The drawing renderer's display magnification is never sampled.
func WritePixelAseprite(ctx context.Context, w io.Writer, rev Revision) ([2]int, error) {
	size, layers, err := pixelDrawingCels(ctx, rev)
	if err != nil {
		return [2]int{}, err
	}
	var chunks, frames bytes.Buffer
	var count uint16
	for index, layer := range layers {
		appendAsepriteLayer(&chunks, layer.name, layer.locked)
		count++
		if layer.pixels != nil {
			appendAsepriteCel(&chunks, layer.pixels, uint16(index))
			count++
		}
	}
	if err := ctx.Err(); err != nil {
		return [2]int{}, err
	}
	appendAsepriteFrame(&frames, &chunks, count, 100)
	return [2]int{size.X, size.Y}, writeAseprite(w, size, 1, 100, &frames)
}

type pixelDrawingLayer struct {
	name   string
	locked bool
	pixels *image.NRGBA
}

func pixelDrawingCels(ctx context.Context, rev Revision) (image.Point, []pixelDrawingLayer, error) {
	var empty image.Point
	if err := ctx.Err(); err != nil {
		return empty, nil, err
	}
	if !rev.IsPixelGrid() {
		return empty, nil, errors.New("E_PIXEL_GRID: open a saved pixel drawing to export Aseprite")
	}
	if err := rev.Validate(); err != nil {
		return empty, nil, err
	}
	cell := rev.Brief.PixelCellSize
	if cell == 0 {
		for _, layer := range rev.Layers {
			if !layer.ReferenceOnly && len(layer.Marks) != 0 {
				first, err := pixelRun(layer.Marks[0])
				if err != nil {
					return empty, nil, err
				}
				cell = first.Dy()
				break
			}
		}
	}
	if cell < 1 || cell > 64 || rev.Width%cell != 0 || rev.Height%cell != 0 ||
		rev.Width/cell > maxPixelSceneSide || rev.Height/cell > maxPixelSceneSide {
		return empty, nil, errors.New("E_PIXEL_GRID: a valid cell size is required for Aseprite export")
	}
	bounds := image.Rect(0, 0, rev.Width/cell, rev.Height/cell)
	var layers []pixelDrawingLayer
	names := make(map[string]bool)
	for _, layer := range rev.Layers {
		if layer.ReferenceOnly {
			continue
		}
		if err := ctx.Err(); err != nil {
			return empty, nil, err
		}
		number, err := strconv.Atoi(strings.TrimPrefix(layer.ID, "pixel-layer-"))
		if err != nil || number < 0 || !strings.HasPrefix(layer.ID, "pixel-layer-") {
			return empty, nil, fmt.Errorf("E_PIXEL_GRID: layer %q is not a pixel layer", layer.ID)
		}
		if len(layers) == maxPixelSceneLayers || strings.TrimSpace(layer.Name) == "" || len(layer.Name) > 65535 ||
			!utf8.ValidString(layer.Name) || names[layer.Name] {
			return empty, nil, fmt.Errorf("E_PIXEL_GRID: expected at most %d distinctly named pixel layers", maxPixelSceneLayers)
		}
		names[layer.Name] = true
		pixels := image.NewNRGBA(bounds)
		var coverage image.Rectangle
		for _, mark := range layer.Marks {
			run, err := pixelRun(mark)
			if err != nil {
				return empty, nil, err
			}
			left, y, right := run.Min.X/cell, run.Min.Y/cell, run.Max.X/cell
			if run.Dy() != cell || run.Min.X%cell != 0 || run.Min.Y%cell != 0 || run.Max.X%cell != 0 ||
				right > bounds.Dx() || y >= bounds.Dy() || mark.ID != fmt.Sprintf("pixel-%d-%d-%d", number, left, y) {
				return empty, nil, fmt.Errorf("E_PIXEL_GRID: paint %q does not align with the saved grid", mark.ID)
			}
			rgb, err := parseColor(mark.Color)
			if err != nil {
				return empty, nil, err
			}
			fill := color.NRGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 255}
			for x := left; x < right; x++ {
				if pixels.NRGBAAt(x, y).A != 0 {
					return empty, nil, fmt.Errorf("E_PIXEL_GRID: paint %q overlaps another run on its layer", mark.ID)
				}
				pixels.SetNRGBA(x, y, fill)
			}
			coverage = coverage.Union(image.Rect(left, y, right, y+1))
		}
		paint := pixelDrawingLayer{name: layer.Name, locked: layer.Locked}
		if !coverage.Empty() {
			paint.pixels = pixels.SubImage(coverage).(*image.NRGBA)
		}
		layers = append(layers, paint)
	}
	if len(layers) == 0 {
		return empty, nil, errors.New("E_PIXEL_GRID: Aseprite export requires a drawing layer")
	}
	return bounds.Size(), layers, nil
}

func appendAsepriteLayer(chunks *bytes.Buffer, name string, locked bool) {
	body := make([]byte, 18, 18+len(name))
	body[0], body[12] = 3, 255 // Visible, editable, full opacity.
	if locked {
		body[0] = 1
	}
	binary.LittleEndian.PutUint16(body[16:], uint16(len(name)))
	appendAsepriteChunk(chunks, 0x2004, append(body, name...))
}

func asepriteCelHeader(layer, kind uint16, offset image.Point) [16]byte {
	var data [16]byte
	le := binary.LittleEndian
	le.PutUint16(data[0:], layer)
	le.PutUint16(data[2:], uint16(offset.X))
	le.PutUint16(data[4:], uint16(offset.Y))
	data[6] = 255
	le.PutUint16(data[7:], kind)
	return data
}

func appendAsepriteCel(chunks *bytes.Buffer, pixels *image.NRGBA, layer uint16) {
	rect := pixels.Rect
	header := asepriteCelHeader(layer, 0, rect.Min)
	cel := make([]byte, 20, 20+rect.Dx()*rect.Dy()*4)
	copy(cel, header[:])
	binary.LittleEndian.PutUint16(cel[16:], uint16(rect.Dx()))
	binary.LittleEndian.PutUint16(cel[18:], uint16(rect.Dy()))
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		start := pixels.PixOffset(rect.Min.X, y)
		cel = append(cel, pixels.Pix[start:start+rect.Dx()*4]...)
	}
	appendAsepriteChunk(chunks, 0x2005, cel)
}

func appendAsepriteFrame(file, chunks *bytes.Buffer, count, duration uint16) {
	var frame [16]byte
	le := binary.LittleEndian
	le.PutUint32(frame[0:], uint32(len(frame)+chunks.Len()))
	le.PutUint16(frame[4:], 0xF1FA)
	le.PutUint16(frame[6:], count)
	le.PutUint16(frame[8:], duration)
	file.Write(frame[:])
	file.Write(chunks.Bytes())
}

func writeAseprite(w io.Writer, size image.Point, count int, duration uint16, frames *bytes.Buffer) error {
	// https://github.com/aseprite/aseprite/blob/main/docs/ase-file-specs.md
	var header [128]byte
	le := binary.LittleEndian
	le.PutUint32(header[0:], uint32(len(header)+frames.Len()))
	le.PutUint16(header[4:], 0xA5E0)
	le.PutUint16(header[6:], uint16(count))
	le.PutUint16(header[8:], uint16(size.X))
	le.PutUint16(header[10:], uint16(size.Y))
	le.PutUint16(header[12:], 32)
	le.PutUint32(header[14:], 1) // Layer opacity enabled.
	le.PutUint16(header[18:], duration)
	header[34], header[35] = 1, 1
	if _, err := w.Write(header[:]); err != nil {
		return err
	}
	_, err := frames.WriteTo(w)
	return err
}

func appendAsepriteChunk(out *bytes.Buffer, kind uint16, body []byte) {
	var header [6]byte
	binary.LittleEndian.PutUint32(header[:], uint32(len(body)+len(header)))
	binary.LittleEndian.PutUint16(header[4:], kind)
	out.Write(header[:])
	out.Write(body)
}
