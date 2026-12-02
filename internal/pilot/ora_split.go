package pilot

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"slices"
	"strings"
)

const MaxRasterPolygonVertices = 1024

// RasterSelection describes a hard selection in document pixels. A mask
// selects pixels with alpha at least 128. A polygon uses the even-odd rule
// at pixel centers and is an alternative to a box or mask.
type RasterSelection struct {
	Area    image.Rectangle
	Mask    *image.Alpha
	Polygon []image.Point
}

// SplitLayer moves selected pixels into the layer directly above their source,
// inside the same group. The two layers keep the source visibility and opacity.
// It returns the new layer's one-based ID in the updated stack.
func (d *RasterDocument) SplitLayer(ctx context.Context, id int, name string, selection RasterSelection) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	item, err := d.layer(id)
	if err != nil {
		return 0, err
	}
	if item.XMLName.Local != "layer" || (item.CompositeOp != "" && item.CompositeOp != "svg:src-over") {
		return 0, errors.New("select a normal-blend OpenRaster paint layer to split")
	}
	if len(d.items) >= maxORAItems {
		return 0, errors.New("OpenRaster stack already has the maximum number of layers")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "选区"
	}
	area := selection.Area
	if selection.Polygon != nil {
		if !area.Empty() || selection.Mask != nil {
			return 0, errors.New("choose a polygon or a rectangle or mask for splitting")
		}
		area, err = rasterPolygonBounds(selection.Polygon, d.Bounds())
		if err != nil {
			return 0, err
		}
	}
	if selection.Mask != nil {
		if selection.Mask.Bounds() != d.Bounds() {
			return 0, errors.New("OpenRaster selection mask must match the document canvas")
		}
		if area.Empty() {
			area = d.Bounds()
		}
	}
	source := d.pngs[item.Source]
	pixels, err := png.Decode(bytes.NewReader(source))
	if err != nil {
		return 0, fmt.Errorf("decode layer %q: %w", item.Name, err)
	}
	offset := image.Pt(item.X, item.Y)
	area = area.Intersect(d.Bounds()).Intersect(pixels.Bounds().Add(offset))
	if area.Empty() {
		return 0, errors.New("selection contains no pixels from the chosen layer")
	}
	colorChunks, err := splitPNGColorChunks(source)
	if err != nil {
		return 0, err
	}
	original := pixels.Bounds()
	local := area.Sub(offset)
	var remaining, extracted draw.Image
	if source[24] == 16 {
		remaining, extracted = image.NewNRGBA64(original), image.NewNRGBA64(local)
	} else {
		remaining, extracted = image.NewNRGBA(original), image.NewNRGBA(local)
	}
	draw.Draw(remaining, original, pixels, original.Min, draw.Src)
	switch {
	case selection.Polygon != nil:
		if err := splitRasterPolygon(ctx, remaining, extracted, area, offset, selection.Polygon); err != nil {
			return 0, err
		}
	case selection.Mask == nil:
		moveRasterPixels(remaining, extracted, local)
	default:
		for y := local.Min.Y; y < local.Max.Y; y++ {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			for x := local.Min.X; x < local.Max.X; x++ {
				if selection.Mask.AlphaAt(x+offset.X, y+offset.Y).A >= 128 {
					extracted.Set(x, y, remaining.At(x, y))
					remaining.Set(x, y, color.Transparent)
				}
			}
		}
	}
	if !rasterHasPaint(extracted) {
		return 0, errors.New("selection contains no painted pixels from the chosen layer")
	}
	newPNG, err := encodeSplitPNG(extracted, colorChunks)
	if err != nil {
		return 0, err
	}
	oldPNG, err := encodeSplitPNG(remaining, colorChunks)
	if err != nil {
		return 0, err
	}
	shared := false
	for _, other := range d.items {
		shared = shared || (other != item && other.Source == item.Source)
	}
	total := len(newPNG) + len(oldPNG) + len(d.merged)
	for key, data := range d.pngs {
		if key != item.Source || shared {
			total += len(data)
		}
	}
	if total > maxORAPNGBytes {
		return 0, errors.New("splitting this layer would exceed the OpenRaster size limit")
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	parent, index := findORAParent(&d.stack.Stacks[0].Items, item)
	if parent == nil {
		return 0, errors.New("OpenRaster layer is missing from its stack")
	}
	newLayer := *item
	newLayer.Name, newLayer.X, newLayer.Y = name, area.Min.X, area.Min.Y
	newLayer.Source = d.storeSplitPNG(newPNG)
	prior := item.Source
	item.Source = d.storeSplitPNG(oldPNG)
	if !shared {
		delete(d.pngs, prior)
	}
	*parent = slices.Insert(*parent, index, &newLayer)
	d.items = slices.Insert(d.items, id-1, &newLayer)
	return id, nil
}

func rasterPolygonBounds(points []image.Point, canvas image.Rectangle) (image.Rectangle, error) {
	if len(points) < 3 || len(points) > MaxRasterPolygonVertices {
		return image.Rectangle{}, fmt.Errorf("a polygon needs 3 to %d vertices", MaxRasterPolygonVertices)
	}
	low, high := points[0], points[0]
	for _, point := range points {
		if point.X < canvas.Min.X || point.X > canvas.Max.X || point.Y < canvas.Min.Y || point.Y > canvas.Max.Y {
			return image.Rectangle{}, errors.New("polygon vertices must lie on or inside the canvas edges")
		}
		low = image.Pt(min(low.X, point.X), min(low.Y, point.Y))
		high = image.Pt(max(high.X, point.X), max(high.Y, point.Y))
	}
	return image.Rectangle{Min: low, Max: high}, nil
}

func moveRasterPixels(remaining, extracted draw.Image, area image.Rectangle) {
	draw.Draw(extracted, area, remaining, area.Min, draw.Src)
	draw.Draw(remaining, area, image.Transparent, image.Point{}, draw.Src)
}

func splitRasterPolygon(ctx context.Context, remaining, extracted draw.Image, area image.Rectangle, offset image.Point, polygon []image.Point) error {
	crossings := make([]float64, 0, len(polygon))
	for y := area.Min.Y; y < area.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		crossings = crossings[:0]
		mid := float64(y) + .5
		a := polygon[len(polygon)-1]
		for _, b := range polygon {
			if (a.Y <= y) != (b.Y <= y) {
				x := float64(a.X) + (mid-float64(a.Y))*float64(b.X-a.X)/float64(b.Y-a.Y)
				crossings = append(crossings, x)
			}
			a = b
		}
		slices.Sort(crossings)
		for i := 0; i+1 < len(crossings); i += 2 {
			left := max(area.Min.X, int(math.Ceil(crossings[i]-.5)))
			right := min(area.Max.X, int(math.Ceil(crossings[i+1]-.5)))
			if left < right {
				moveRasterPixels(remaining, extracted, image.Rect(left, y, right, y+1).Sub(offset))
			}
		}
	}
	return nil
}

func findORAParent(items *[]*oraItem, target *oraItem) (*[]*oraItem, int) {
	for i, item := range *items {
		if item == target {
			return items, i
		}
		if parent, index := findORAParent(&item.Items, target); parent != nil {
			return parent, index
		}
	}
	return nil, 0
}

func (d *RasterDocument) storeSplitPNG(data []byte) string {
	for i := len(d.pngs) + 1; ; i++ {
		key := fmt.Sprintf("split/%d.png", i)
		if _, used := d.pngs[key]; !used {
			d.pngs[key] = data
			return key
		}
	}
}

func rasterHasPaint(img image.Image) bool {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a != 0 {
				return true
			}
		}
	}
	return false
}

// Copy color interpretation and pixel density from the PNG's header. Transparency
// is already represented in the decoded pixels and is written by the encoder.
func splitPNGColorChunks(source []byte) ([][]byte, error) {
	var chunks [][]byte
	for rest := source[33:]; len(rest) >= 12; {
		size := int(binary.BigEndian.Uint32(rest[:4]))
		if size < 0 || size > len(rest)-12 {
			return nil, errors.New("invalid OpenRaster source PNG chunk")
		}
		block := rest[:size+12]
		kind := string(block[4:8])
		switch kind {
		case "IDAT":
			return chunks, nil
		case "iCCP":
			if source[25] == 0 || source[25] == 4 {
				return nil, errors.New("convert this grayscale ICC layer to RGB before splitting")
			}
			chunks = append(chunks, block)
		case "cHRM", "gAMA", "sRGB", "cICP", "mDCV", "cLLI", "pHYs":
			chunks = append(chunks, block)
		}
		rest = rest[len(block):]
	}
	return chunks, nil
}

// ReadRasterSelectionMask reads a canvas-sized PNG. Transparent masks use
// their alpha channel. Opaque masks use brightness.
func ReadRasterSelectionMask(r io.Reader, bounds image.Rectangle) (*image.Alpha, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxORAPNGBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxORAPNGBytes {
		return nil, errors.New("selection mask exceeds the PNG size limit")
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != bounds.Dx() || config.Height != bounds.Dy() {
		return nil, errors.New("selection mask must be a PNG matching the document canvas")
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	mask := image.NewAlpha(bounds)
	draw.Draw(mask, bounds, src, src.Bounds().Min, draw.Src)
	if mask.Opaque() {
		for y := range bounds.Dy() {
			for x := range bounds.Dx() {
				mask.SetAlpha(x+bounds.Min.X, y+bounds.Min.Y, color.Alpha{
					A: color.GrayModel.Convert(src.At(x, y)).(color.Gray).Y,
				})
			}
		}
	}
	return mask, nil
}

func encodeSplitPNG(img image.Image, chunks [][]byte) ([]byte, error) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		return encoded.Bytes(), nil
	}
	var result bytes.Buffer
	data := encoded.Bytes()
	result.Write(data[:33])
	for _, chunk := range chunks {
		result.Write(chunk)
	}
	result.Write(data[33:])
	return result.Bytes(), nil
}
