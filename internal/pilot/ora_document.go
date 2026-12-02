package pilot

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
)

const maxORAPNGBytes = 256 << 20
const maxORAItems = 4096

// RasterDocument is an editable OpenRaster stack. Layer PNGs stay in their
// original encoding, including pixels outside the canvas.
type RasterDocument struct {
	stack  oraImage
	items  []*oraItem
	pngs   map[string][]byte
	merged []byte
}

type RasterLayer struct {
	ID      int         `json:"id"`
	Depth   int         `json:"depth"`
	Name    string      `json:"name"`
	Group   bool        `json:"group"`
	Visible bool        `json:"visible"`
	Opacity float64     `json:"opacity"`
	Offset  image.Point `json:"offset"`
	Blend   string      `json:"composite_op"`
}

func OpenORA(path string) (*RasterDocument, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}
	return ReadORA(file, stat.Size())
}

func ReadORA(reader io.ReaderAt, size int64) (*RasterDocument, error) {
	archive, err := zip.NewReader(reader, size)
	if err != nil {
		return nil, err
	}
	entries := make(map[string]*zip.File, len(archive.File))
	for _, entry := range archive.File {
		if _, duplicate := entries[entry.Name]; duplicate {
			return nil, fmt.Errorf("duplicate OpenRaster entry %q", entry.Name)
		}
		entries[entry.Name] = entry
	}
	mime, err := readORAEntry(entries["mimetype"], 64)
	if err != nil || string(mime) != openRasterMIME {
		return nil, errors.New("invalid OpenRaster mimetype")
	}
	stack, err := readORAEntry(entries["stack.xml"], 8<<20)
	if err != nil {
		return nil, fmt.Errorf("read stack.xml: %w", err)
	}
	doc := &RasterDocument{pngs: make(map[string][]byte)}
	if err := xml.Unmarshal(stack, &doc.stack); err != nil {
		return nil, fmt.Errorf("read stack.xml: %w", err)
	}
	if len(doc.stack.Stacks) != 1 || !supportedCanvas(doc.stack.Width, doc.stack.Height) {
		return nil, fmt.Errorf("OpenRaster needs one stack and a canvas up to %d px per side", MaxCanvasDimension)
	}
	remaining := uint64(maxORAPNGBytes)
	var load func([]*oraItem, int) error
	load = func(items []*oraItem, depth int) error {
		if depth > 64 || len(doc.items)+len(items) > maxORAItems {
			return errors.New("OpenRaster stack contains too many layers or nested groups")
		}
		for _, item := range items {
			if len(doc.items) >= maxORAItems {
				return errors.New("OpenRaster stack contains too many layers or nested groups")
			}
			doc.items = append(doc.items, item)
			if _, err := oraOpacity(item.Opacity); err != nil {
				return err
			}
			switch item.XMLName.Local {
			case "stack":
				if err := load(item.Items, depth+1); err != nil {
					return err
				}
			case "layer":
				if item.Source == "" || len(item.Items) > 0 || item.X < math.MinInt32 || item.X > math.MaxInt32 || item.Y < math.MinInt32 || item.Y > math.MaxInt32 {
					return fmt.Errorf("invalid OpenRaster layer %q", item.Name)
				}
				if _, loaded := doc.pngs[item.Source]; loaded {
					continue
				}
				data, err := readORAEntry(entries[item.Source], remaining)
				if err != nil {
					return fmt.Errorf("read layer %q: %w", item.Name, err)
				}
				config, err := png.DecodeConfig(bytes.NewReader(data))
				if err != nil || !supportedCanvas(config.Width, config.Height) {
					return fmt.Errorf("layer %q must have PNG pixels up to %d px per side", item.Name, MaxCanvasDimension)
				}
				remaining -= uint64(len(data))
				doc.pngs[item.Source] = data
			default:
				return fmt.Errorf("unsupported OpenRaster element %q", item.XMLName.Local)
			}
		}
		return nil
	}
	if err := load(doc.stack.Stacks[0].Items, 0); err != nil {
		return nil, err
	}
	if entry := entries["mergedimage.png"]; entry != nil {
		merged, err := readORAEntry(entry, remaining)
		if err != nil {
			return nil, fmt.Errorf("read mergedimage.png: %w", err)
		}
		config, err := png.DecodeConfig(bytes.NewReader(merged))
		if err != nil || config.Width != doc.stack.Width || config.Height != doc.stack.Height {
			return nil, errors.New("mergedimage.png does not match the OpenRaster canvas")
		}
		doc.merged = merged
	}
	return doc, nil
}

func readORAEntry(entry *zip.File, limit uint64) ([]byte, error) {
	if entry == nil {
		return nil, errors.New("required entry is missing")
	}
	if entry.UncompressedSize64 > limit {
		return nil, fmt.Errorf("entry %q exceeds the OpenRaster size limit", entry.Name)
	}
	file, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if uint64(len(data)) > limit {
		return nil, fmt.Errorf("entry %q exceeds the OpenRaster size limit", entry.Name)
	}
	return data, err
}

func oraOpacity(value string) (float64, error) {
	if value == "" {
		return 1, nil
	}
	opacity, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(opacity) || opacity < 0 || opacity > 1 {
		return 0, fmt.Errorf("invalid OpenRaster opacity %q", value)
	}
	return opacity, nil
}

func (d *RasterDocument) Name() string { return d.stack.Name }

func (d *RasterDocument) Bounds() image.Rectangle {
	return image.Rect(0, 0, d.stack.Width, d.stack.Height)
}

func (d *RasterDocument) Layers() []RasterLayer {
	result := make([]RasterLayer, 0, len(d.items))
	var visit func([]*oraItem, int)
	visit = func(items []*oraItem, depth int) {
		for _, item := range items {
			opacity, _ := oraOpacity(item.Opacity)
			result = append(result, RasterLayer{ID: len(result) + 1, Depth: depth, Name: item.Name,
				Group: item.XMLName.Local == "stack", Visible: item.Visibility != "hidden", Opacity: opacity,
				Offset: image.Pt(item.X, item.Y), Blend: item.CompositeOp})
			visit(item.Items, depth+1)
		}
	}
	visit(d.stack.Stacks[0].Items, 0)
	return result
}

func (d *RasterDocument) layer(id int) (*oraItem, error) {
	if id <= 0 || id > len(d.items) {
		return nil, errors.New("OpenRaster layer does not exist")
	}
	return d.items[id-1], nil
}

func (d *RasterDocument) SetVisible(ctx context.Context, id int, visible bool) (image.Image, error) {
	item, err := d.layer(id)
	if err != nil {
		return nil, err
	}
	previous, merged := item.Visibility, d.merged
	if visible {
		item.Visibility = "visible"
	} else {
		item.Visibility = "hidden"
	}
	d.merged = nil
	img, err := d.RenderORA(ctx, 0)
	if err != nil {
		item.Visibility, d.merged = previous, merged
	}
	return img, err
}

func (d *RasterDocument) SetName(id int, name string) error {
	item, err := d.layer(id)
	if err == nil {
		item.Name = name
	}
	return err
}

// RenderORA shows either the whole document (id 0) or one isolated layer or
// group. A hidden layer can be inspected on its own.
func (d *RasterDocument) RenderORA(ctx context.Context, id int) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if id == 0 && d.merged != nil {
		return png.Decode(bytes.NewReader(d.merged))
	}
	canvas := image.NewNRGBA(d.Bounds())
	if id == 0 {
		return canvas, d.drawStack(ctx, canvas, d.stack.Stacks[0].Items)
	}
	item, err := d.layer(id)
	if err != nil {
		return nil, err
	}
	return canvas, d.drawLayer(ctx, canvas, item, true)
}

func (d *RasterDocument) drawStack(ctx context.Context, target draw.Image, items []*oraItem) error {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Visibility != "hidden" {
			if err := d.drawLayer(ctx, target, items[i], false); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *RasterDocument) drawLayer(ctx context.Context, target draw.Image, item *oraItem, isolated bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	opacity, _ := oraOpacity(item.Opacity)
	if opacity == 0 {
		return nil
	}
	if !isolated && item.CompositeOp != "" && item.CompositeOp != "svg:src-over" {
		return fmt.Errorf("OpenRaster blend mode %q cannot be recomposited", item.CompositeOp)
	}
	var pixels image.Image
	var offset image.Point
	if item.XMLName.Local == "stack" {
		if opacity == 1 {
			// With only source-over operations, compositing an opaque group
			// directly gives the same result and avoids a full-canvas buffer.
			return d.drawStack(ctx, target, item.Items)
		}
		group := image.NewNRGBA(d.Bounds())
		if err := d.drawStack(ctx, group, item.Items); err != nil {
			return err
		}
		pixels = group
	} else {
		var err error
		pixels, err = png.Decode(bytes.NewReader(d.pngs[item.Source]))
		if err != nil {
			return fmt.Errorf("decode layer %q: %w", item.Name, err)
		}
		offset = image.Pt(item.X, item.Y)
	}
	mask := image.NewUniform(color.Alpha16{A: uint16(math.Round(opacity * 65535))})
	draw.DrawMask(target, pixels.Bounds().Add(offset), pixels, pixels.Bounds().Min, mask, image.Point{}, draw.Over)
	return nil
}

// WriteLayerPNG extracts an individual layer at its native bounds or renders
// a group on the document canvas. Use Layers to retrieve the layer offset.
func (d *RasterDocument) WriteLayerPNG(ctx context.Context, out io.Writer, id int) error {
	item, err := d.layer(id)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if item.XMLName.Local == "layer" {
		_, err := out.Write(d.pngs[item.Source])
		return err
	}
	img, err := d.RenderORA(ctx, id)
	if err != nil {
		return err
	}
	return EncodePNG(out, img)
}

// WriteORA writes the edited layer stack, PNG layers and regenerated previews.
func (d *RasterDocument) WriteORA(ctx context.Context, out io.Writer) (err error) {
	merged, err := d.RenderORA(ctx, 0)
	if err != nil {
		return err
	}
	archive := zip.NewWriter(out)
	defer func() { err = errors.Join(err, archive.Close()) }()
	if err := writeORAMime(archive); err != nil {
		return err
	}
	// Store image data in stack order for deterministic exports.
	stack := d.stack
	stack.Version = "0.0.6"
	// Give every layer payload a portable, collision-free archive path.
	var writeItems func([]*oraItem) ([]*oraItem, error)
	names := make(map[string]string, len(d.pngs))
	writeItems = func(items []*oraItem) ([]*oraItem, error) {
		result := slices.Clone(items)
		for i, item := range items {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			updated := *item
			if item.XMLName.Local == "stack" {
				updated.X, updated.Y = 0, 0
				children, err := writeItems(item.Items)
				if err != nil {
					return nil, err
				}
				updated.Items = children
			} else {
				if names[item.Source] == "" {
					name := fmt.Sprintf("data/layer%04d.png", len(names)+1)
					entry, err := archive.Create(name)
					if err != nil {
						return nil, err
					}
					if _, err := entry.Write(d.pngs[item.Source]); err != nil {
						return nil, err
					}
					names[item.Source] = name
				}
				updated.Source = names[item.Source]
			}
			result[i] = &updated
		}
		return result, nil
	}
	items, err := writeItems(d.stack.Stacks[0].Items)
	if err != nil {
		return err
	}
	stack.Stacks = []oraStack{{Items: items}}
	return writeORAPreview(archive, stack, merged)
}
