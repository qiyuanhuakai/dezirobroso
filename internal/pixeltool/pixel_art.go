// Package pixeltool implements editable palette-grid pixel art round-tripping
// and layered pixel animation assembly/export with exact parity to pilot/pixel_art.py
// and pilot/pixel_animation.py.
package pixeltool

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	// GridFormat identifies a palette-grid pixel document.
	GridFormat = "dezirobroso-pixel-grid-v1"
	// PlanFormat identifies a p0b editable drawing plan document.
	PlanFormat = "dezirobroso-plan-p0b-v1"
	// GridPrompt is the default brief prompt written by PixelPlan.
	GridPrompt = "Editable palette-grid pixel art"
	// Symbols is the ordered ASCII palette symbol table (93 printable chars excluding '.').
	Symbols = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!\"#$%&'()*+,-/:;<=>?@[\\]^_`{|}~"

	maxGridSide     = 128
	maxCellSize     = 64
	maxCanvasSide   = 4096
	maxLayers       = 16
	maxORAMimeBytes = 64
	maxORAXMLBytes  = 1 << 20
	maxORAPNGBBytes = 65 << 20
	maxEditItems    = 256
	opaqueQ16       = 65535
)

var (
	rgbRe       = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	rectangleRe = regexp.MustCompile(`^M (\d+) (\d+) L (\d+) (\d+) L (\d+) (\d+) L (\d+) (\d+) Z$`)
	layerIDRe   = regexp.MustCompile(`^pixel-layer-(\d+)$`)
)

// GridLayer is a single named layer of palette-symbol rows.
type GridLayer struct {
	Name string   `json:"name"`
	Rows []string `json:"rows"`
}

// GridDocument represents a dezirobroso-pixel-grid-v1 document.
type GridDocument struct {
	Format  string            `json:"format"`
	Title   string            `json:"title"`
	Palette map[string]string `json:"palette"`
	Layers  []GridLayer       `json:"layers"`
}

// NamedCells pairs a layer name with a 2D grid of lowercase "#rrggbb" strings
// (empty string "" denotes a transparent cell).
type NamedCells struct {
	Name  string
	Cells [][]string
}

// PlanBrief stores drawing plan brief metadata.
type PlanBrief struct {
	Title         string         `json:"title"`
	Prompt        string         `json:"prompt"`
	Anchors       map[string]any `json:"anchors"`
	PixelCellSize *int           `json:"pixel_cell_size,omitempty"`
}

// PlanMark is a single paint mark in a p0b plan layer.
type PlanMark struct {
	ID         string         `json:"id"`
	Stage      string         `json:"stage"`
	Color      string         `json:"color"`
	Path       string         `json:"path"`
	OpacityQ16 *int           `json:"opacity_q16,omitempty"`
	Extra      map[string]any `json:"-"`
}

// UnmarshalJSON rejects unknown fields by recording them in Extra so mark validation matches Python.
func (m *PlanMark) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*m = PlanMark{}
	for k, v := range raw {
		switch k {
		case "id":
			if err := json.Unmarshal(v, &m.ID); err != nil {
				return err
			}
		case "stage":
			if err := json.Unmarshal(v, &m.Stage); err != nil {
				return err
			}
		case "color":
			if err := json.Unmarshal(v, &m.Color); err != nil {
				return err
			}
		case "path":
			if err := json.Unmarshal(v, &m.Path); err != nil {
				return err
			}
		case "opacity_q16":
			var val int
			if err := json.Unmarshal(v, &val); err != nil {
				return err
			}
			m.OpacityQ16 = &val
		default:
			if m.Extra == nil {
				m.Extra = make(map[string]any)
			}
			var anyVal any
			_ = json.Unmarshal(v, &anyVal)
			m.Extra[k] = anyVal
		}
	}
	return nil
}

// PlanLayer is a layer entry in a p0b drawing plan.
type PlanLayer struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Marks         []PlanMark `json:"marks"`
	Locked        bool       `json:"locked,omitempty"`
	ReferenceOnly bool       `json:"reference_only,omitempty"`
}

// PlanDocument represents a dezirobroso-plan-p0b-v1 drawing plan.
type PlanDocument struct {
	Format string         `json:"format"`
	Canvas [2]int         `json:"canvas"`
	Brief  PlanBrief      `json:"brief"`
	Shapes map[string]any `json:"shapes"`
	Layers []PlanLayer    `json:"layers"`
}

// PixelLayer is a decoded pixel grid layer from a PlanDocument.
type PixelLayer struct {
	ID     string
	Number int
	Name   string
	Locked bool
	Cells  [][]string
	Marks  []PlanMark
}

// RevisionRef identifies a saved drawing revision for edit guards.
type RevisionRef struct {
	Number     int    `json:"number"`
	BlobSHA256 string `json:"blob_sha256"`
}

// Identity describes the target project revision and render profile for an edit request.
type Identity struct {
	ProjectID     string      `json:"project_id"`
	Revision      RevisionRef `json:"revision"`
	RenderProfile string      `json:"render_profile"`
}

// CellEdit edits a single pixel cell; a nil Color erases the cell.
type CellEdit struct {
	X     int     `json:"x"`
	Y     int     `json:"y"`
	Color *string `json:"color"`
}

// SplitCell extracts a painted cell and replaces it with UnderColor (nil leaves transparent).
type SplitCell struct {
	X          int     `json:"x"`
	Y          int     `json:"y"`
	UnderColor *string `json:"under_color"`
}

// EditPath encodes the target path value for a set_path op.
type EditPath struct {
	Target string `json:"target"`
	Value  string `json:"value"`
}

// AddedLayer encodes the payload for an add_layer op.
type AddedLayer struct {
	Name         string     `json:"name"`
	AfterLayerID string     `json:"after_layer_id"`
	Marks        []PlanMark `json:"marks"`
}

// EditOp encodes one edit operation in an EditRequest.
type EditOp struct {
	Op     string      `json:"op"`
	PartID string      `json:"part_id"`
	Path   *EditPath   `json:"path,omitempty"`
	Slot   string      `json:"slot,omitempty"`
	RGB    *[3]int     `json:"rgb,omitempty"`
	Marks  []PlanMark  `json:"marks,omitempty"`
	Layer  *AddedLayer `json:"layer,omitempty"`
}

// PixelGuard constrains the revision hash, render profile, and dirty rectangle of an edit.
type PixelGuard struct {
	BaseRevisionSHA256 string `json:"base_revision_sha256"`
	RenderProfile      string `json:"render_profile"`
	AllowedRectXYWH    [4]int `json:"allowed_rect_xywh"`
}

// EditRequest is a protocol 0.1 pixel edit or layer split request.
type EditRequest struct {
	ProtocolVersion string     `json:"protocol_version"`
	RequestID       string     `json:"request_id"`
	ProjectID       string     `json:"project_id"`
	BaseRevision    int        `json:"base_revision"`
	AllowedWriteIDs []string   `json:"allowed_write_ids"`
	Ops             []EditOp   `json:"ops"`
	PixelGuard      PixelGuard `json:"pixel_guard"`
}

// SampleOption configures SamplePixelReference.
type SampleOption func(*sampleConfig)

type sampleConfig struct {
	colors         int
	alphaThreshold int
}

// WithColors sets the maximum quantized palette size (1..93, default 56).
func WithColors(colors int) SampleOption {
	return func(c *sampleConfig) { c.colors = colors }
}

// WithAlphaThreshold sets the alpha cutoff (1..255, default 150).
func WithAlphaThreshold(threshold int) SampleOption {
	return func(c *sampleConfig) { c.alphaThreshold = threshold }
}

// ValidateSize checks that cell size and grid dimensions fit the canvas limits.
func ValidateSize(width, height, cellSize int) error {
	if cellSize < 1 || cellSize > maxCellSize {
		return errors.New("Cell size must be an integer between 1 and 64")
	}
	maxSide := width
	if height > maxSide {
		maxSide = height
	}
	if width < 1 || width > maxGridSide || height < 1 || height > maxGridSide || maxSide*cellSize > maxCanvasSide {
		return errors.New("The grid exceeds the canvas limits")
	}
	return nil
}

func isPrintableNonDotASCII(s string) bool {
	return len(s) == 1 && s[0] >= '!' && s[0] <= '~' && s[0] != '.'
}

func paintRuns(layerNumber, y int, row []string, cellSize int) []PlanMark {
	var marks []PlanMark
	for x := 0; x < len(row); {
		color := row[x]
		end := x + 1
		for end < len(row) && row[end] == color {
			end++
		}
		if color != "" {
			x1, x2 := x*cellSize, end*cellSize
			y1, y2 := y*cellSize, (y+1)*cellSize
			marks = append(marks, PlanMark{
				ID:    fmt.Sprintf("pixel-%d-%d-%d", layerNumber, x, y),
				Stage: "base",
				Color: color,
				Path:  fmt.Sprintf("M %d %d L %d %d L %d %d L %d %d Z", x1, y1, x2, y1, x2, y2, x1, y2),
			})
		}
		x = end
	}
	return marks
}

// PixelPlan converts a validated GridDocument into an editable PlanDocument at cellSize.
func PixelPlan(source GridDocument, cellSize int) (PlanDocument, error) {
	if source.Format != GridFormat {
		return PlanDocument{}, errors.New("Expected a dezirobroso-pixel-grid-v1 document")
	}
	if cellSize < 1 || cellSize > maxCellSize {
		return PlanDocument{}, errors.New("Cell size must be an integer between 1 and 64")
	}
	if strings.TrimSpace(source.Title) == "" {
		return PlanDocument{}, errors.New("The grid needs a title")
	}
	if source.Palette == nil {
		return PlanDocument{}, errors.New("Palette keys must be single printable ASCII characters other than '.' with #RRGGBB colors")
	}
	for symbol, rgb := range source.Palette {
		if !isPrintableNonDotASCII(symbol) || !rgbRe.MatchString(rgb) {
			return PlanDocument{}, errors.New("Palette keys must be single printable ASCII characters other than '.' with #RRGGBB colors")
		}
	}
	if len(source.Layers) < 1 || len(source.Layers) > maxLayers {
		return PlanDocument{}, errors.New("Supply one to sixteen grid layers")
	}
	planned := make([]PlanLayer, 0, len(source.Layers))
	names := make(map[string]struct{}, len(source.Layers))
	var gridW, gridH int
	hasSize := false
	for i, layer := range source.Layers {
		layerNumber := i + 1
		if strings.TrimSpace(layer.Name) == "" {
			return PlanDocument{}, errors.New("Each grid layer needs a name")
		}
		if _, dup := names[layer.Name]; dup {
			return PlanDocument{}, errors.New("Grid layer names must be unique")
		}
		names[layer.Name] = struct{}{}
		if len(layer.Rows) == 0 {
			return PlanDocument{}, fmt.Errorf("Supply rows of palette symbols for %s", layer.Name)
		}
		rowRunes := make([][]rune, len(layer.Rows))
		for y, row := range layer.Rows {
			rowRunes[y] = []rune(row)
		}
		w, h := len(rowRunes[0]), len(rowRunes)
		if err := ValidateSize(w, h, cellSize); err != nil {
			return PlanDocument{}, err
		}
		if hasSize && (w != gridW || h != gridH) {
			return PlanDocument{}, errors.New("All grid layers must have equal rectangular dimensions")
		}
		for _, r := range rowRunes {
			if len(r) != w {
				return PlanDocument{}, errors.New("All grid layers must have equal rectangular dimensions")
			}
		}
		gridW, gridH = w, h
		hasSize = true
		marks := make([]PlanMark, 0)
		for y, r := range rowRunes {
			colors := make([]string, len(r))
			for x, sym := range r {
				if sym == '.' {
					colors[x] = ""
					continue
				}
				ch := string(sym)
				hexColor, ok := source.Palette[ch]
				if !ok {
					return PlanDocument{}, fmt.Errorf("Unknown palette symbol '%s' in %s, row %d", ch, layer.Name, y+1)
				}
				colors[x] = strings.ToLower(hexColor)
			}
			marks = append(marks, paintRuns(layerNumber, y, colors, cellSize)...)
		}
		planned = append(planned, PlanLayer{
			ID:    fmt.Sprintf("pixel-layer-%d", layerNumber),
			Name:  layer.Name,
			Marks: marks,
		})
	}
	cs := cellSize
	return PlanDocument{
		Format: PlanFormat,
		Canvas: [2]int{gridW * cellSize, gridH * cellSize},
		Brief: PlanBrief{
			Title:         source.Title,
			Prompt:        GridPrompt,
			Anchors:       map[string]any{},
			PixelCellSize: &cs,
		},
		Shapes: map[string]any{},
		Layers: planned,
	}, nil
}

func markRectangle(mark PlanMark) (x1, y1, x2, y2 int, err error) {
	m := rectangleRe.FindStringSubmatch(mark.Path)
	if m == nil || len(mark.Extra) > 0 || mark.Stage != "base" || !rgbRe.MatchString(mark.Color) ||
		(mark.OpacityQ16 != nil && *mark.OpacityQ16 != opaqueQ16) {
		return 0, 0, 0, 0, fmt.Errorf("Paint %s is not an opaque pixel run", mark.ID)
	}
	// Match backreferences in Python: M (\d+) (\d+) L (\d+) \2 L \3 (\d+) L \1 \4 Z
	if m[4] != m[2] || m[5] != m[3] || m[7] != m[1] || m[8] != m[6] {
		return 0, 0, 0, 0, fmt.Errorf("Paint %s is not an opaque pixel run", mark.ID)
	}
	x1, err1 := strconv.Atoi(m[1])
	y1, err2 := strconv.Atoi(m[2])
	x2, err3 := strconv.Atoi(m[3])
	y2, err4 := strconv.Atoi(m[6])
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
		return 0, 0, 0, 0, fmt.Errorf("Paint %s is not an opaque pixel run", mark.ID)
	}
	return x1, y1, x2, y2, nil
}

// ReadPixelLayers validates and extracts pixel grid layers from a PlanDocument.
// Pass a nil cellSize to use the stored brief pixel_cell_size (or infer from legacy paint).
func ReadPixelLayers(plan PlanDocument, cellSize *int) (int, []PixelLayer, error) {
	stored := plan.Brief.PixelCellSize
	if (stored == nil || *stored == 0) && plan.Brief.Prompt != GridPrompt {
		return 0, nil, errors.New("Open a pixel drawing created from a palette grid, PNG or ORA")
	}
	if cellSize != nil && stored != nil && *cellSize != *stored {
		return 0, nil, errors.New("Cell size differs from the saved pixel grid")
	}
	layers := make([]PlanLayer, 0, len(plan.Layers))
	nameSet := make(map[string]struct{}, len(plan.Layers))
	for _, layer := range plan.Layers {
		if layer.ReferenceOnly {
			continue
		}
		layers = append(layers, layer)
		nameSet[layer.Name] = struct{}{}
	}
	if len(layers) < 1 || len(layers) > maxLayers || len(nameSet) != len(layers) {
		return 0, nil, errors.New("The pixel grid needs one to sixteen distinctly named drawing layers")
	}
	var size int
	switch {
	case cellSize != nil:
		size = *cellSize
	case stored != nil:
		size = *stored
	default:
		found := false
		for _, layer := range layers {
			if len(layer.Marks) > 0 {
				_, y1, _, y2, err := markRectangle(layer.Marks[0])
				if err != nil {
					return 0, nil, err
				}
				size = y2 - y1
				found = true
				break
			}
		}
		if !found {
			return 0, nil, errors.New("Specify cell_size for a legacy grid with no paint")
		}
	}
	canvasW, canvasH := plan.Canvas[0], plan.Canvas[1]
	if size < 1 || canvasW%size != 0 || canvasH%size != 0 {
		return 0, nil, errors.New("The saved canvas does not contain whole cells of the given size")
	}
	width, height := canvasW/size, canvasH/size
	if err := ValidateSize(width, height, size); err != nil {
		return 0, nil, err
	}
	result := make([]PixelLayer, 0, len(layers))
	for _, layer := range layers {
		m := layerIDRe.FindStringSubmatch(layer.ID)
		if m == nil {
			return 0, nil, fmt.Errorf("Layer %s does not represent a palette grid", layer.ID)
		}
		number, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, nil, fmt.Errorf("Layer %s does not represent a palette grid", layer.ID)
		}
		cells := make([][]string, height)
		for y := range cells {
			cells[y] = make([]string, width)
		}
		for _, mark := range layer.Marks {
			x1, y1, x2, y2, err := markRectangle(mark)
			if err != nil {
				return 0, nil, err
			}
			x, y, end := x1/size, y1/size, x2/size
			if !(x < end && end <= width && y < height) ||
				x1%size != 0 || x2%size != 0 || y1%size != 0 || y2-y1 != size ||
				mark.ID != fmt.Sprintf("pixel-%d-%d-%d", number, x, y) {
				return 0, nil, fmt.Errorf("Paint %s is misaligned or overlaps another pixel run", mark.ID)
			}
			for cx := x; cx < end; cx++ {
				if cells[y][cx] != "" {
					return 0, nil, fmt.Errorf("Paint %s is misaligned or overlaps another pixel run", mark.ID)
				}
			}
			c := strings.ToLower(mark.Color)
			for cx := x; cx < end; cx++ {
				cells[y][cx] = c
			}
		}
		result = append(result, PixelLayer{
			ID:     layer.ID,
			Number: number,
			Name:   layer.Name,
			Locked: layer.Locked,
			Cells:  cells,
			Marks:  layer.Marks,
		})
	}
	return size, result, nil
}

// PaletteDocument builds a dezirobroso-pixel-grid-v1 document from named cell grids.
// Transparent pixels are represented as empty string ""; opaque pixels as "#rrggbb".
func PaletteDocument(title string, layers []NamedCells) (GridDocument, error) {
	colorSet := make(map[string]struct{})
	for _, layer := range layers {
		for _, row := range layer.Cells {
			for _, px := range row {
				if px != "" {
					colorSet[px] = struct{}{}
				}
			}
		}
	}
	if len(colorSet) > len(Symbols) {
		return GridDocument{}, fmt.Errorf("The palette grid supports up to %d colors", len(Symbols))
	}
	colors := make([]string, 0, len(colorSet))
	for c := range colorSet {
		colors = append(colors, c)
	}
	sort.Strings(colors)
	colorToSym := make(map[string]byte, len(colors))
	palette := make(map[string]string, len(colors))
	for i, c := range colors {
		sym := Symbols[i]
		colorToSym[c] = sym
		palette[string(sym)] = c
	}
	outLayers := make([]GridLayer, 0, len(layers))
	for _, layer := range layers {
		rows := make([]string, len(layer.Cells))
		for y, row := range layer.Cells {
			buf := make([]byte, len(row))
			for x, px := range row {
				if px == "" {
					buf[x] = '.'
				} else if sym, ok := colorToSym[px]; ok {
					buf[x] = sym
				} else {
					buf[x] = '.'
				}
			}
			rows[y] = string(buf)
		}
		outLayers = append(outLayers, GridLayer{Name: layer.Name, Rows: rows})
	}
	return GridDocument{
		Format:  GridFormat,
		Title:   title,
		Palette: palette,
		Layers:  outLayers,
	}, nil
}

func sourceGridSize(size image.Point, sourceCellSize int) (image.Point, error) {
	if sourceCellSize < 1 || sourceCellSize > maxCellSize {
		return image.Point{}, errors.New("Source cell size must be an integer between 1 and 64")
	}
	if size.X%sourceCellSize != 0 || size.Y%sourceCellSize != 0 {
		return image.Point{}, errors.New("The canvas size is not divisible by the source cell size")
	}
	grid := image.Pt(size.X/sourceCellSize, size.Y/sourceCellSize)
	if err := ValidateSize(grid.X, grid.Y, sourceCellSize); err != nil {
		return image.Point{}, err
	}
	return grid, nil
}

// toNRGBAComposited converts img to straight RGBA8 composited onto transparent black,
// matching Pillow's Image.alpha_composite(Image.new("RGBA", size), img.convert("RGBA")).
// Pixels with alpha 0 have RGB zeroed out.
func toNRGBAComposited(img image.Image) *image.NRGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	if src, ok := img.(*image.NRGBA); ok {
		for y := 0; y < h; y++ {
			so := (y + b.Min.Y - src.Rect.Min.Y) * src.Stride
			do := y * out.Stride
			for x := 0; x < w; x++ {
				si := so + (x+b.Min.X-src.Rect.Min.X)*4
				di := do + x*4
				a := src.Pix[si+3]
				if a == 0 {
					continue
				}
				out.Pix[di] = src.Pix[si]
				out.Pix[di+1] = src.Pix[si+1]
				out.Pix[di+2] = src.Pix[si+2]
				out.Pix[di+3] = a
			}
		}
		return out
	}
	draw.Draw(out, out.Bounds(), img, b.Min, draw.Src)
	for i := 0; i < len(out.Pix); i += 4 {
		if out.Pix[i+3] == 0 {
			out.Pix[i] = 0
			out.Pix[i+1] = 0
			out.Pix[i+2] = 0
		}
	}
	return out
}

// PixelRows downsamples an exact nearest-neighbor image into gridSize cells of "#rrggbb" or "".
// It returns an error if any cell has mixed colors or partially transparent pixels.
func PixelRows(img image.Image, gridSize image.Point) ([][]string, error) {
	rgba := toNRGBAComposited(img)
	w, h := rgba.Bounds().Dx(), rgba.Bounds().Dy()
	gw, gh := gridSize.X, gridSize.Y
	if gw < 1 || gh < 1 || w < 1 || h < 1 {
		return nil, errors.New("The grid exceeds the canvas limits")
	}
	// Verify every pixel matches the nearest-sampled cell pixel (exact Pillow behavior).
	for y := 0; y < h; y++ {
		cy := (y * gh) / h
		sy := int((float64(cy)+0.5)*float64(h)/float64(gh) - 0.5)
		if sy < 0 {
			sy = 0
		} else if sy >= h {
			sy = h - 1
		}
		for x := 0; x < w; x++ {
			cx := (x * gw) / w
			sx := int((float64(cx)+0.5)*float64(w)/float64(gw) - 0.5)
			if sx < 0 {
				sx = 0
			} else if sx >= w {
				sx = w - 1
			}
			// Fast exact path when w%gw == 0 && h%gh == 0 uses identical sample per block.
			if w%gw == 0 && h%gh == 0 {
				cellW, cellH := w/gw, h/gh
				bx := (x / cellW) * cellW
				by := (y / cellH) * cellH
				bi := by*rgba.Stride + bx*4
				pi := y*rgba.Stride + x*4
				if rgba.Pix[pi] != rgba.Pix[bi] || rgba.Pix[pi+1] != rgba.Pix[bi+1] ||
					rgba.Pix[pi+2] != rgba.Pix[bi+2] || rgba.Pix[pi+3] != rgba.Pix[bi+3] {
					return nil, errors.New("The PNG has mixed colors within a source cell")
				}
				continue
			}
			si := sy*rgba.Stride + sx*4
			pi := y*rgba.Stride + x*4
			if rgba.Pix[pi] != rgba.Pix[si] || rgba.Pix[pi+1] != rgba.Pix[si+1] ||
				rgba.Pix[pi+2] != rgba.Pix[si+2] || rgba.Pix[pi+3] != rgba.Pix[si+3] {
				return nil, errors.New("The PNG has mixed colors within a source cell")
			}
		}
	}
	rows := make([][]string, gh)
	for cy := 0; cy < gh; cy++ {
		var sy int
		if h%gh == 0 {
			sy = cy * (h / gh)
		} else {
			sy = int((float64(cy)+0.5)*float64(h)/float64(gh) - 0.5)
			if sy < 0 {
				sy = 0
			} else if sy >= h {
				sy = h - 1
			}
		}
		row := make([]string, gw)
		for cx := 0; cx < gw; cx++ {
			var sx int
			if w%gw == 0 {
				sx = cx * (w / gw)
			} else {
				sx = int((float64(cx)+0.5)*float64(w)/float64(gw) - 0.5)
				if sx < 0 {
					sx = 0
				} else if sx >= w {
					sx = w - 1
				}
			}
			i := sy*rgba.Stride + sx*4
			a := rgba.Pix[i+3]
			if a != 0 && a != 255 {
				return nil, errors.New("The PNG contains partially transparent pixels")
			}
			if a == 255 {
				row[cx] = fmt.Sprintf("#%02x%02x%02x", rgba.Pix[i], rgba.Pix[i+1], rgba.Pix[i+2])
			}
		}
		rows[cy] = row
	}
	return rows, nil
}

func isSinglePNG(data []byte) bool {
	const sig = "\x89PNG\r\n\x1a\n"
	if len(data) < 33 || string(data[:8]) != sig {
		return false
	}
	pos := 8
	for pos+8 <= len(data) {
		length := int(uint32(data[pos])<<24 | uint32(data[pos+1])<<16 | uint32(data[pos+2])<<8 | uint32(data[pos+3]))
		kind := string(data[pos+4 : pos+8])
		if kind == "acTL" {
			return false
		}
		if kind == "IDAT" || kind == "IEND" {
			break
		}
		next := pos + 12 + length
		if next <= pos || next > len(data) {
			break
		}
		pos = next
	}
	return true
}

func decodeSinglePNG(data []byte) (image.Image, error) {
	if !isSinglePNG(data) {
		return nil, errors.New("Choose a single PNG image")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("Choose a single PNG image: %w", err)
	}
	return img, nil
}

// PixelPNGGrid reads a single PNG image scaled by sourceCellSize into a GridDocument.
func PixelPNGGrid(path string, sourceCellSize int, title string) (GridDocument, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return GridDocument{}, err
	}
	img, err := decodeSinglePNG(data)
	if err != nil {
		return GridDocument{}, err
	}
	gridSize, err := sourceGridSize(img.Bounds().Size(), sourceCellSize)
	if err != nil {
		return GridDocument{}, err
	}
	rows, err := PixelRows(img, gridSize)
	if err != nil {
		return GridDocument{}, err
	}
	return PaletteDocument(title, []NamedCells{{Name: "像素图", Cells: rows}})
}

func readORAEntry(files map[string]*zip.File, name string, limit uint64) ([]byte, error) {
	entry, ok := files[name]
	if !ok {
		return nil, fmt.Errorf("ORA is missing '%s'", name)
	}
	if entry.UncompressedSize64 > limit {
		return nil, fmt.Errorf("ORA entry '%s' exceeds the size limit", name)
	}
	rc, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(data)) > limit {
		return nil, fmt.Errorf("ORA entry '%s' exceeds the size limit", name)
	}
	return data, nil
}

type oraNode struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Nodes   []oraNode  `xml:",any"`
}

func (n oraNode) attr(name string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}

func (n oraNode) attrOr(name, fallback string) string {
	if v, ok := n.attr(name); ok {
		return v
	}
	return fallback
}

// PixelORAGrid reads aligned, visible OpenRaster layers into a GridDocument.
func PixelORAGrid(path string, sourceCellSize int) (GridDocument, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return GridDocument{}, fmt.Errorf("Invalid ORA file: %w", err)
	}
	defer zr.Close()
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if _, dup := files[f.Name]; dup {
			return GridDocument{}, errors.New("ORA contains duplicate archive entries")
		}
		files[f.Name] = f
	}
	mime, err := readORAEntry(files, "mimetype", maxORAMimeBytes)
	if err != nil {
		return GridDocument{}, err
	}
	if string(mime) != "image/openraster" {
		return GridDocument{}, errors.New("Choose an OpenRaster (.ora) file")
	}
	xmlData, err := readORAEntry(files, "stack.xml", maxORAXMLBytes)
	if err != nil {
		return GridDocument{}, err
	}
	var root oraNode
	if err := xml.Unmarshal(xmlData, &root); err != nil {
		return GridDocument{}, fmt.Errorf("Invalid ORA file: %w", err)
	}
	if root.XMLName.Local != "image" || len(root.Nodes) != 1 || root.Nodes[0].XMLName.Local != "stack" {
		return GridDocument{}, errors.New("ORA needs one root layer stack")
	}
	stack := root.Nodes[0]
	if len(stack.Nodes) < 1 || len(stack.Nodes) > maxLayers {
		return GridDocument{}, errors.New("Pixel import requires one to sixteen PNG layers without nested groups")
	}
	for _, layer := range stack.Nodes {
		if layer.XMLName.Local != "layer" || len(layer.Nodes) > 0 {
			return GridDocument{}, errors.New("Pixel import requires one to sixteen PNG layers without nested groups")
		}
	}
	cw, errW := strconv.Atoi(root.attrOr("w", "0"))
	ch, errH := strconv.Atoi(root.attrOr("h", "0"))
	if errW != nil || errH != nil {
		return GridDocument{}, errors.New("The canvas size is not divisible by the source cell size")
	}
	canvas := image.Pt(cw, ch)
	gridSize, err := sourceGridSize(canvas, sourceCellSize)
	if err != nil {
		return GridDocument{}, err
	}
	layers := make([]NamedCells, 0, len(stack.Nodes))
	// OpenRaster stack.xml is ordered top-to-bottom; reverse for back-to-front order.
	for i := len(stack.Nodes) - 1; i >= 0; i-- {
		layer := stack.Nodes[i]
		index := len(stack.Nodes) - i
		name := layer.attrOr("name", "")
		if name == "" {
			name = fmt.Sprintf("图层 %d", index)
		}
		vis := layer.attrOr("visibility", "visible")
		opStr := layer.attrOr("opacity", "1")
		op, errOp := strconv.ParseFloat(opStr, 64)
		comp := layer.attrOr("composite-op", "svg:src-over")
		if vis != "visible" || errOp != nil || op != 1 || comp != "svg:src-over" {
			return GridDocument{}, fmt.Errorf("Layer '%s' must be visible with full opacity and normal blending", name)
		}
		rows, err := oraPixelRows(files, layer, canvas, gridSize)
		if err != nil {
			return GridDocument{}, fmt.Errorf("Layer '%s': %w", name, err)
		}
		layers = append(layers, NamedCells{Name: name, Cells: rows})
	}
	title := root.attrOr("name", "")
	if title == "" {
		base := filepath.Base(path)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}
	return PaletteDocument(title, layers)
}

func oraPixelRows(files map[string]*zip.File, layer oraNode, canvas, gridSize image.Point) ([][]string, error) {
	data, err := readORAEntry(files, layer.attrOr("src", ""), maxORAPNGBBytes)
	if err != nil {
		return nil, err
	}
	if !isSinglePNG(data) || data[24] > 8 {
		return nil, errors.New("Expected one PNG layer with at most 8 bits per channel and 4096 pixels per side")
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("Expected one PNG layer with at most 8 bits per channel and 4096 pixels per side")
	}
	sz := img.Bounds().Size()
	if sz.X > maxCanvasSide || sz.Y > maxCanvasSide {
		return nil, errors.New("Expected one PNG layer with at most 8 bits per channel and 4096 pixels per side")
	}
	rgba := toNRGBAComposited(img)
	ox, errX := strconv.Atoi(layer.attrOr("x", "0"))
	oy, errY := strconv.Atoi(layer.attrOr("y", "0"))
	if errX != nil || errY != nil {
		return nil, errors.New("Invalid layer offset")
	}
	minX, minY, maxX, maxY := sz.X, sz.Y, -1, -1
	for y := 0; y < sz.Y; y++ {
		off := y * rgba.Stride
		for x := 0; x < sz.X; x++ {
			if rgba.Pix[off+x*4+3] != 0 {
				if x < minX {
					minX = x
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y < minY {
					minY = y
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}
	full := image.NewNRGBA(image.Rect(0, 0, canvas.X, canvas.Y))
	if maxX > minX && maxY > minY {
		if !(0 <= ox+minX && ox+maxX <= canvas.X && 0 <= oy+minY && oy+maxY <= canvas.Y) {
			return nil, errors.New("Some painted pixels lie outside the canvas")
		}
		cropRect := image.Rect(minX, minY, maxX, maxY)
		dstRect := image.Rect(ox+minX, oy+minY, ox+maxX, oy+maxY)
		draw.Draw(full, dstRect, rgba, cropRect.Min, draw.Src)
	}
	return PixelRows(full, gridSize)
}

func medianByte(vals []byte) byte {
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	n := len(vals)
	if n%2 == 1 {
		return vals[n/2]
	}
	avg := float64(int(vals[n/2-1])+int(vals[n/2])) / 2.0
	return byte(math.RoundToEven(avg))
}

// medianCutQuantize quantizes rgb swatches to at most maxColors using median cut (no dithering).
// When the number of distinct colors is already <= maxColors, exact colors are preserved.
func medianCutQuantize(swatches [][3]byte, maxColors int) [][3]byte {
	unique := make(map[[3]byte]struct{}, len(swatches))
	for _, c := range swatches {
		unique[c] = struct{}{}
	}
	if len(unique) <= maxColors {
		out := make([][3]byte, len(swatches))
		copy(out, swatches)
		return out
	}

	type box struct {
		indices []int
		rMin    byte
		rMax    byte
		gMin    byte
		gMax    byte
		bMin    byte
		bMax    byte
	}
	makeBox := func(idxs []int) box {
		b := box{indices: idxs, rMin: 255, gMin: 255, bMin: 255}
		for _, i := range idxs {
			c := swatches[i]
			if c[0] < b.rMin {
				b.rMin = c[0]
			}
			if c[0] > b.rMax {
				b.rMax = c[0]
			}
			if c[1] < b.gMin {
				b.gMin = c[1]
			}
			if c[1] > b.gMax {
				b.gMax = c[1]
			}
			if c[2] < b.bMin {
				b.bMin = c[2]
			}
			if c[2] > b.bMax {
				b.bMax = c[2]
			}
		}
		return b
	}
	longestAxis := func(b box) (axis int, span int) {
		rSpan := int(b.rMax) - int(b.rMin)
		gSpan := int(b.gMax) - int(b.gMin)
		bSpan := int(b.bMax) - int(b.bMin)
		axis, span = 0, rSpan
		if gSpan > span {
			axis, span = 1, gSpan
		}
		if bSpan > span {
			axis, span = 2, bSpan
		}
		return axis, span
	}

	all := make([]int, len(swatches))
	for i := range all {
		all[i] = i
	}
	boxes := []box{makeBox(all)}
	for len(boxes) < maxColors {
		bestIdx := -1
		bestSpan := 0
		bestAxis := 0
		for i, b := range boxes {
			if len(b.indices) < 2 {
				continue
			}
			axis, span := longestAxis(b)
			if span > bestSpan {
				bestSpan = span
				bestIdx = i
				bestAxis = axis
			}
		}
		if bestIdx < 0 || bestSpan == 0 {
			break
		}
		target := boxes[bestIdx]
		sort.Slice(target.indices, func(i, j int) bool {
			return swatches[target.indices[i]][bestAxis] < swatches[target.indices[j]][bestAxis]
		})
		mid := len(target.indices) / 2
		left := makeBox(target.indices[:mid])
		right := makeBox(target.indices[mid:])
		boxes[bestIdx] = left
		boxes = append(boxes, right)
	}

	out := make([][3]byte, len(swatches))
	for _, b := range boxes {
		var rs, gs, bs int
		for _, idx := range b.indices {
			rs += int(swatches[idx][0])
			gs += int(swatches[idx][1])
			bs += int(swatches[idx][2])
		}
		n := len(b.indices)
		avg := [3]byte{byte((rs + n/2) / n), byte((gs + n/2) / n), byte((bs + n/2) / n)}
		for _, idx := range b.indices {
			out[idx] = avg
		}
	}
	return out
}

// SamplePixelReference samples a softened PNG reference along explicit x/y cell edges.
func SamplePixelReference(path string, xEdges, yEdges []int, title string, opts ...SampleOption) (GridDocument, error) {
	cfg := sampleConfig{colors: 56, alphaThreshold: 150}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	width, height := len(xEdges)-1, len(yEdges)-1
	if err := ValidateSize(width, height, 1); err != nil {
		return GridDocument{}, err
	}
	if cfg.colors < 1 || cfg.colors > len(Symbols) {
		return GridDocument{}, fmt.Errorf("Choose between 1 and %d palette colors", len(Symbols))
	}
	if cfg.alphaThreshold < 1 || cfg.alphaThreshold > 255 {
		return GridDocument{}, errors.New("Alpha threshold must be an integer from 1 to 255")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return GridDocument{}, err
	}
	if !isSinglePNG(data) {
		return GridDocument{}, errors.New("Choose a single PNG reference")
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return GridDocument{}, fmt.Errorf("Choose a single PNG reference: %w", err)
	}
	sz := src.Bounds().Size()
	for _, check := range []struct {
		edges []int
		bound int
	}{{xEdges, sz.X}, {yEdges, sz.Y}} {
		if check.edges[0] < 0 || check.edges[len(check.edges)-1] > check.bound {
			return GridDocument{}, errors.New("Cell boundaries must strictly increase inside the reference image")
		}
		for i := 1; i < len(check.edges); i++ {
			if check.edges[i] <= check.edges[i-1] {
				return GridDocument{}, errors.New("Cell boundaries must strictly increase inside the reference image")
			}
		}
	}
	rgba := image.NewNRGBA(image.Rect(0, 0, sz.X, sz.Y))
	draw.Draw(rgba, rgba.Bounds(), src, src.Bounds().Min, draw.Src)

	rows := make([][]string, height)
	for y := range rows {
		rows[y] = make([]string, width)
	}
	type loc struct{ x, y int }
	var locations []loc
	var swatches [][3]byte
	thresh := byte(cfg.alphaThreshold)

	var rs, gs, bs []byte
	for y := 0; y < height; y++ {
		top, bottom := yEdges[y], yEdges[y+1]
		for x := 0; x < width; x++ {
			left, right := xEdges[x], xEdges[x+1]
			opaqueCount := 0
			for py := top; py < bottom; py++ {
				off := py * rgba.Stride
				for px := left; px < right; px++ {
					if rgba.Pix[off+px*4+3] >= thresh {
						opaqueCount++
					}
				}
			}
			if float64(opaqueCount) < 0.48*float64(right-left)*float64(bottom-top) {
				continue
			}
			dx := int(math.RoundToEven(float64(right-left) * 0.17))
			dy := int(math.RoundToEven(float64(bottom-top) * 0.17))
			rs, gs, bs = rs[:0], gs[:0], bs[:0]
			for py := top + dy; py < bottom-dy; py++ {
				off := py * rgba.Stride
				for px := left + dx; px < right-dx; px++ {
					i := off + px*4
					if rgba.Pix[i+3] >= thresh {
						rs = append(rs, rgba.Pix[i])
						gs = append(gs, rgba.Pix[i+1])
						bs = append(bs, rgba.Pix[i+2])
					}
				}
			}
			if len(rs) == 0 {
				for py := top; py < bottom; py++ {
					off := py * rgba.Stride
					for px := left; px < right; px++ {
						i := off + px*4
						if rgba.Pix[i+3] >= thresh {
							rs = append(rs, rgba.Pix[i])
							gs = append(gs, rgba.Pix[i+1])
							bs = append(bs, rgba.Pix[i+2])
						}
					}
				}
			}
			swatches = append(swatches, [3]byte{medianByte(rs), medianByte(gs), medianByte(bs)})
			locations = append(locations, loc{x, y})
		}
	}
	if len(locations) == 0 {
		return GridDocument{}, errors.New("No selected cells contain enough opaque reference pixels")
	}
	quantized := medianCutQuantize(swatches, cfg.colors)
	for i, l := range locations {
		rgb := quantized[i]
		rows[l.y][l.x] = fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2])
	}
	return PaletteDocument(title, []NamedCells{{Name: "角色", Cells: rows}})
}

func randomHex16() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func markRowFromID(id string) int {
	idx := strings.LastIndexByte(id, '-')
	if idx < 0 {
		return -1
	}
	n, err := strconv.Atoi(id[idx+1:])
	if err != nil {
		return -1
	}
	return n
}

func pixelRunEdits(layer PixelLayer, size int, rows map[int]struct{}) ([]EditOp, error) {
	oldMarks := make(map[string]PlanMark)
	oldOrder := make([]string, 0)
	for _, mark := range layer.Marks {
		if _, ok := rows[markRowFromID(mark.ID)]; ok {
			if _, exists := oldMarks[mark.ID]; !exists {
				oldOrder = append(oldOrder, mark.ID)
			}
			oldMarks[mark.ID] = mark
		}
	}
	sortedRows := make([]int, 0, len(rows))
	for y := range rows {
		sortedRows = append(sortedRows, y)
	}
	sort.Ints(sortedRows)
	newMarks := make(map[string]PlanMark)
	newOrder := make([]string, 0)
	for _, y := range sortedRows {
		for _, mark := range paintRuns(layer.Number, y, layer.Cells[y], size) {
			newMarks[mark.ID] = mark
			newOrder = append(newOrder, mark.ID)
		}
	}
	var ops []EditOp
	for _, id := range oldOrder {
		if _, exists := newMarks[id]; !exists {
			ops = append(ops, EditOp{Op: "remove_mark", PartID: id})
		}
	}
	var added []PlanMark
	for _, id := range newOrder {
		mark := newMarks[id]
		old, exists := oldMarks[id]
		if !exists {
			added = append(added, mark)
			continue
		}
		if old.Path != mark.Path {
			ops = append(ops, EditOp{
				Op:     "set_path",
				PartID: id,
				Path:   &EditPath{Target: "paint", Value: mark.Path},
			})
		}
		if strings.ToLower(old.Color) != mark.Color {
			rgbBytes, err := hex.DecodeString(mark.Color[1:])
			if err != nil || len(rgbBytes) != 3 {
				return nil, fmt.Errorf("invalid hex color %q", mark.Color)
			}
			rgb := [3]int{int(rgbBytes[0]), int(rgbBytes[1]), int(rgbBytes[2])}
			ops = append(ops, EditOp{
				Op:     "set_material_rgb",
				PartID: id,
				Slot:   "base",
				RGB:    &rgb,
			})
		}
	}
	if len(added) > 0 {
		ops = append(ops, EditOp{Op: "add_marks", PartID: layer.ID, Marks: added})
	}
	return ops, nil
}

func pixelEditRequest(identity Identity, layerID string, size int, changed []image.Point, ops []EditOp) (EditRequest, error) {
	writeSet := map[string]struct{}{layerID: {}}
	for _, op := range ops {
		writeSet[op.PartID] = struct{}{}
		for _, m := range op.Marks {
			writeSet[m.ID] = struct{}{}
		}
		if op.Layer != nil {
			for _, m := range op.Layer.Marks {
				writeSet[m.ID] = struct{}{}
			}
		}
	}
	if len(writeSet) > maxEditItems || len(ops) > maxEditItems {
		return EditRequest{}, errors.New("This edit touches too many pixel runs for one preview")
	}
	writes := make([]string, 0, len(writeSet))
	for id := range writeSet {
		writes = append(writes, id)
	}
	sort.Strings(writes)
	minX, minY := changed[0].X, changed[0].Y
	maxX, maxY := changed[0].X, changed[0].Y
	for _, pt := range changed[1:] {
		if pt.X < minX {
			minX = pt.X
		}
		if pt.X > maxX {
			maxX = pt.X
		}
		if pt.Y < minY {
			minY = pt.Y
		}
		if pt.Y > maxY {
			maxY = pt.Y
		}
	}
	return EditRequest{
		ProtocolVersion: "0.1",
		RequestID:       "pixel-edit-" + randomHex16(),
		ProjectID:       identity.ProjectID,
		BaseRevision:    identity.Revision.Number,
		AllowedWriteIDs: writes,
		Ops:             ops,
		PixelGuard: PixelGuard{
			BaseRevisionSHA256: identity.Revision.BlobSHA256,
			RenderProfile:      identity.RenderProfile,
			AllowedRectXYWH: [4]int{
				minX * size,
				minY * size,
				(maxX - minX + 1) * size,
				(maxY - minY + 1) * size,
			},
		},
	}, nil
}

// MakePixelEdit constructs an EditRequest, updated GridDocument, and list of changed cells.
func MakePixelEdit(plan PlanDocument, identity Identity, layerID string, changes []CellEdit, cellSize *int) (EditRequest, GridDocument, []image.Point, error) {
	size, layers, err := ReadPixelLayers(plan, cellSize)
	if err != nil {
		return EditRequest{}, GridDocument{}, nil, err
	}
	layerIdx := -1
	for i := range layers {
		if layers[i].ID == layerID {
			layerIdx = i
			break
		}
	}
	if layerIdx < 0 || layers[layerIdx].Locked {
		return EditRequest{}, GridDocument{}, nil, errors.New("Choose an unlocked pixel layer")
	}
	layer := &layers[layerIdx]
	width, height := len(layer.Cells[0]), len(layer.Cells)
	seen := make(map[image.Point]struct{}, len(changes))
	var changed []image.Point
	for _, edit := range changes {
		if edit.X < 0 || edit.X >= width || edit.Y < 0 || edit.Y >= height {
			return EditRequest{}, GridDocument{}, nil, errors.New("Cell coordinates must be integers inside the grid")
		}
		pt := image.Pt(edit.X, edit.Y)
		if _, dup := seen[pt]; dup || (edit.Color != nil && !rgbRe.MatchString(*edit.Color)) {
			return EditRequest{}, GridDocument{}, nil, errors.New("Supply each cell once and use #RRGGBB or null")
		}
		seen[pt] = struct{}{}
		value := ""
		if edit.Color != nil {
			value = strings.ToLower(*edit.Color)
		}
		if layer.Cells[edit.Y][edit.X] != value {
			layer.Cells[edit.Y][edit.X] = value
			changed = append(changed, pt)
		}
	}
	if len(changed) == 0 {
		return EditRequest{}, GridDocument{}, nil, errors.New("No grid cells change")
	}
	named := make([]NamedCells, len(layers))
	for i, item := range layers {
		named[i] = NamedCells{Name: item.Name, Cells: item.Cells}
	}
	grid, err := PaletteDocument(plan.Brief.Title, named)
	if err != nil {
		return EditRequest{}, GridDocument{}, nil, err
	}
	rows := make(map[int]struct{}, len(changed))
	for _, pt := range changed {
		rows[pt.Y] = struct{}{}
	}
	ops, err := pixelRunEdits(*layer, size, rows)
	if err != nil {
		return EditRequest{}, GridDocument{}, nil, err
	}
	req, err := pixelEditRequest(identity, layer.ID, size, changed, ops)
	if err != nil {
		return EditRequest{}, GridDocument{}, nil, err
	}
	return req, grid, changed, nil
}

// MakePixelLayerSplit extracts painted cells into a new layer inserted directly above layerID.
func MakePixelLayerSplit(plan PlanDocument, identity Identity, layerID, newLayerName string, cells []SplitCell, cellSize *int) (EditRequest, GridDocument, string, error) {
	size, layers, err := ReadPixelLayers(plan, cellSize)
	if err != nil {
		return EditRequest{}, GridDocument{}, "", err
	}
	layerIdx := -1
	for i := range layers {
		if layers[i].ID == layerID {
			layerIdx = i
			break
		}
	}
	if layerIdx < 0 || layers[layerIdx].Locked {
		return EditRequest{}, GridDocument{}, "", errors.New("Choose an unlocked pixel layer")
	}
	name := strings.TrimSpace(newLayerName)
	if name == "" {
		return EditRequest{}, GridDocument{}, "", errors.New("Choose a distinct name for the extracted pixel layer")
	}
	for _, item := range layers {
		if item.Name == name {
			return EditRequest{}, GridDocument{}, "", errors.New("Choose a distinct name for the extracted pixel layer")
		}
	}
	if len(layers) == maxLayers {
		return EditRequest{}, GridDocument{}, "", errors.New("The pixel drawing already has sixteen layers")
	}
	layer := &layers[layerIdx]
	width, height := len(layer.Cells[0]), len(layer.Cells)
	extracted := make([][]string, height)
	for y := range extracted {
		extracted[y] = make([]string, width)
	}
	selected := make(map[image.Point]struct{}, len(cells))
	for _, cell := range cells {
		if cell.X < 0 || cell.X >= width || cell.Y < 0 || cell.Y >= height {
			return EditRequest{}, GridDocument{}, "", errors.New("Cell coordinates must be integers inside the grid")
		}
		pt := image.Pt(cell.X, cell.Y)
		if _, dup := selected[pt]; dup || (cell.UnderColor != nil && !rgbRe.MatchString(*cell.UnderColor)) {
			return EditRequest{}, GridDocument{}, "", errors.New("Supply each selected cell once and use #RRGGBB or null for its underpaint")
		}
		original := layer.Cells[cell.Y][cell.X]
		if original == "" {
			return EditRequest{}, GridDocument{}, "", fmt.Errorf("Selected cell (%d, %d) is transparent in the source layer", cell.X, cell.Y)
		}
		extracted[cell.Y][cell.X] = original
		if cell.UnderColor != nil {
			layer.Cells[cell.Y][cell.X] = strings.ToLower(*cell.UnderColor)
		} else {
			layer.Cells[cell.Y][cell.X] = ""
		}
		selected[pt] = struct{}{}
	}
	if len(selected) == 0 {
		return EditRequest{}, GridDocument{}, "", errors.New("Choose at least one painted cell to extract")
	}
	number := 0
	for _, item := range layers {
		if item.Number > number {
			number = item.Number
		}
	}
	number++
	reserved := make(map[string]struct{}, len(plan.Layers))
	for _, item := range plan.Layers {
		reserved[item.ID] = struct{}{}
	}
	for {
		if _, used := reserved[fmt.Sprintf("pixel-layer-%d", number)]; !used {
			break
		}
		number++
	}
	extractedID := fmt.Sprintf("pixel-layer-%d", number)
	rows := make(map[int]struct{}, len(selected))
	ordered := make([]image.Point, 0, len(selected))
	for pt := range selected {
		rows[pt.Y] = struct{}{}
		ordered = append(ordered, pt)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Y != ordered[j].Y {
			return ordered[i].Y < ordered[j].Y
		}
		return ordered[i].X < ordered[j].X
	})
	ops, err := pixelRunEdits(*layer, size, rows)
	if err != nil {
		return EditRequest{}, GridDocument{}, "", err
	}
	sortedRows := make([]int, 0, len(rows))
	for y := range rows {
		sortedRows = append(sortedRows, y)
	}
	sort.Ints(sortedRows)
	var newMarks []PlanMark
	for _, y := range sortedRows {
		newMarks = append(newMarks, paintRuns(number, y, extracted[y], size)...)
	}
	ops = append(ops, EditOp{
		Op:     "add_layer",
		PartID: extractedID,
		Layer: &AddedLayer{
			Name:         name,
			AfterLayerID: layer.ID,
			Marks:        newMarks,
		},
	})
	logical := make([]NamedCells, 0, len(layers)+1)
	for i, item := range layers {
		logical = append(logical, NamedCells{Name: item.Name, Cells: item.Cells})
		if i == layerIdx {
			logical = append(logical, NamedCells{Name: name, Cells: extracted})
		}
	}
	grid, err := PaletteDocument(plan.Brief.Title, logical)
	if err != nil {
		return EditRequest{}, GridDocument{}, "", err
	}
	req, err := pixelEditRequest(identity, layer.ID, size, ordered, ops)
	if err != nil {
		return EditRequest{}, GridDocument{}, "", err
	}
	return req, grid, extractedID, nil
}

// ParseHexRGB parses a "#rrggbb" / "#RRGGBB" color string into an opaque color.NRGBA.
func ParseHexRGB(s string) (color.NRGBA, error) {
	if !rgbRe.MatchString(s) {
		return color.NRGBA{}, fmt.Errorf("invalid #RRGGBB color %q", s)
	}
	b, err := hex.DecodeString(s[1:])
	if err != nil {
		return color.NRGBA{}, err
	}
	return color.NRGBA{R: b[0], G: b[1], B: b[2], A: 255}, nil
}
