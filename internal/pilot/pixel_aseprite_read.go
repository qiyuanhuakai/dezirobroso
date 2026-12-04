package pilot

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// Aseprite's documented ASE format stores one frame header followed by bounded chunks.
// https://github.com/aseprite/aseprite/blob/main/docs/ase-file-specs.md
var errAseprite = errors.New("Aseprite 文件结构不完整或无效。")

const aseDataLimit = 96 << 20
const aseFileLimit = 64 << 20
const aseCompositeGroups = 2

type aseLayer struct {
	name       string
	depth      int
	parent     int
	group      bool
	tilemap    bool
	tilesetID  uint32
	visible    bool
	locked     bool
	background bool
	opacity    byte
	blend      aseBlendMode
}

type aseCel struct {
	position image.Point
	size     image.Point
	opacity  byte
	zIndex   int
	link     int
	pixels   []byte
	tileBits aseTileBits
}

type aseFrame struct {
	duration int
	cels     map[int]aseCel
	palette  [256]color.NRGBA
}

type aseReader struct {
	depth, flags, transparent, decoded int
	modernPalette                      bool
	layers                             []aseLayer
	actions                            []PixelAction
	tilesets                           map[uint32]*aseTileset
}

func IsAsepriteFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".aseprite" || ext == ".ase"
}

func ase16(data []byte) int { return int(binary.LittleEndian.Uint16(data)) }
func ase32(data []byte) int { return int(binary.LittleEndian.Uint32(data)) }

func aseDuration(data []byte, fallback int) int {
	if value := ase16(data); value > 0 {
		return value
	}
	return fallback
}

func aseString(data []byte) (string, []byte, error) {
	if len(data) < 2 {
		return "", nil, errAseprite
	}
	size := ase16(data)
	if size > len(data)-2 || !utf8.Valid(data[2:2+size]) {
		return "", nil, errAseprite
	}
	return string(data[2 : 2+size]), data[2+size:], nil
}

func openAseprite(ctx context.Context, path string) (*PixelAnimation, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() || stat.Size() > aseFileLimit {
		return nil, errors.New("请选择不超过 64 MiB 的 Aseprite 文件。")
	}
	data, err := io.ReadAll(io.LimitReader(file, aseFileLimit+1))
	if err != nil {
		return nil, err
	}
	reader, size, frames, err := decodeAseprite(ctx, data)
	if err != nil {
		return nil, err
	}
	result, err := reader.animation(ctx, size, frames)
	if err == nil {
		result.asepriteSource = data
		// Timelines beyond the workbench's original sprite limits use the
		// full-story view when reopened as Aseprite.
		result.Scene = len(frames) > 512 || max(size.X, size.Y) > 512
	}
	return result, err
}

func decodeAseprite(ctx context.Context, data []byte) (*aseReader, image.Point, []aseFrame, error) {
	if len(data) < 128 || len(data) > aseFileLimit || ase32(data) != len(data) || ase16(data[4:]) != 0xA5E0 {
		return nil, image.Point{}, nil, errAseprite
	}
	size := image.Pt(ase16(data[8:]), ase16(data[10:]))
	count := ase16(data[6:])
	if count < 1 || count > maxPixelSceneFrames || min(size.X, size.Y) < 1 || max(size.X, size.Y) > maxPixelSceneSide {
		return nil, size, nil, fmt.Errorf("Aseprite 动画须不超过 %d 帧，画布须不超过 %d × %d。", maxPixelSceneFrames, maxPixelSceneSide, maxPixelSceneSide)
	}
	depth := ase16(data[12:])
	if depth != 8 && depth != 16 && depth != 32 {
		return nil, size, nil, errors.New("Aseprite 动画须使用索引、灰度或 RGBA 色彩模式。")
	}
	reader := aseReader{depth: depth, flags: ase32(data[14:]), transparent: int(data[28])}
	defaultDuration := aseDuration(data[18:], 100)
	var palette [256]color.NRGBA
	frames := make([]aseFrame, 0, count)
	remaining := data[128:]
	for i := range count {
		if err := ctx.Err(); err != nil {
			return nil, size, nil, err
		}
		if len(remaining) < 16 || ase16(remaining[4:]) != 0xF1FA {
			return nil, size, nil, errAseprite
		}
		length := ase32(remaining)
		if length < 16 || length > len(remaining) {
			return nil, size, nil, errAseprite
		}
		frame, err := reader.readFrame(remaining[:length], palette, defaultDuration, i == 0)
		if err != nil {
			return nil, size, nil, fmt.Errorf("Aseprite 第 %d 帧：%w", i+1, err)
		}
		frames = append(frames, frame)
		palette = frame.palette
		remaining = remaining[length:]
	}
	if len(remaining) != 0 {
		return nil, size, nil, errAseprite
	}
	return &reader, size, frames, nil
}

func (r *aseReader) readFrame(data []byte, palette [256]color.NRGBA, defaultDuration int, first bool) (aseFrame, error) {
	frame := aseFrame{duration: aseDuration(data[8:], defaultDuration), cels: make(map[int]aseCel), palette: palette}
	count := ase32(data[12:])
	if count == 0 {
		count = ase16(data[6:])
	}
	data = data[16:]
	for range count {
		if len(data) < 6 {
			return aseFrame{}, errAseprite
		}
		size := ase32(data)
		if size < 6 || size > len(data) {
			return aseFrame{}, errAseprite
		}
		chunk := data[6:size]
		var err error
		switch kind := ase16(data[4:]); kind {
		case 0x2004:
			if !first || len(r.layers) >= 256 {
				return aseFrame{}, errAseprite
			}
			err = r.readLayer(chunk)
		case 0x2005:
			err = r.readCel(&frame, chunk)
		case 0x2018:
			err = r.readTags(chunk)
		case 0x2019:
			if r.depth == 8 {
				err = readAsePalette(chunk, &frame.palette)
				r.modernPalette = true
			}
		case 0x2023:
			err = r.readTileset(chunk)
		case 0x0004, 0x0011:
			if r.depth == 8 && !r.modernPalette {
				err = readOldAsePalette(chunk, &frame.palette, kind == 0x0011)
			}
		}
		if err != nil {
			return aseFrame{}, err
		}
		data = data[size:]
	}
	if len(data) != 0 {
		return aseFrame{}, errAseprite
	}
	return frame, nil
}

func (r *aseReader) readLayer(data []byte) error {
	if len(data) < 18 {
		return errAseprite
	}
	name, extra, err := aseString(data[16:])
	if err != nil {
		return err
	}
	flags, kind, depth, blend := ase16(data), ase16(data[2:]), ase16(data[4:]), ase16(data[10:])
	layer := aseLayer{name: name, depth: depth, parent: -1, group: kind == 1, visible: flags&1 != 0 && flags&64 == 0, locked: flags&2 == 0,
		background: flags&8 != 0, opacity: 255, blend: aseBlendMode(blend)}
	if kind == 2 {
		if len(extra) < 4 {
			return errAseprite
		}
		layer.tilemap = true
		layer.tilesetID = binary.LittleEndian.Uint32(extra)
	}
	if depth > 0 {
		parent := len(r.layers) - 1
		for parent >= 0 && r.layers[parent].depth >= depth {
			parent--
		}
		if parent < 0 || r.layers[parent].depth != depth-1 || !r.layers[parent].group {
			return errAseprite
		}
		layer.parent = parent
		layer.visible = layer.visible && r.layers[parent].visible
	}
	if (layer.group && r.flags&aseCompositeGroups != 0) || (!layer.group && r.flags&1 != 0) {
		layer.opacity = data[12]
	}
	if layer.group && r.flags&aseCompositeGroups == 0 {
		layer.blend, layer.opacity = aseNormal, 255
	}
	if layer.visible && kind > 2 {
		return fmt.Errorf("图层 %q 使用了当前预览不支持的图层类型 %d。", name, kind)
	}
	if layer.visible && layer.blend > aseDivide {
		return fmt.Errorf("图层 %q 使用了当前预览无法还原的混合模式 %d。", name, blend)
	}
	r.layers = append(r.layers, layer)
	return nil
}

func (r *aseReader) readCel(frame *aseFrame, data []byte) error {
	if len(data) < 16 {
		return errAseprite
	}
	index := ase16(data)
	if index >= len(r.layers) {
		return errAseprite
	}
	if !r.layers[index].visible {
		return nil
	}
	if _, exists := frame.cels[index]; exists || r.layers[index].group {
		return errAseprite
	}
	cel := aseCel{position: image.Pt(int(int16(ase16(data[2:]))), int(int16(ase16(data[4:])))),
		opacity: data[6], zIndex: int(int16(ase16(data[9:]))), link: -1}
	kind := ase16(data[7:])
	if kind == 1 {
		if len(data) != 18 {
			return errAseprite
		}
		cel.link = ase16(data[16:])
	} else {
		if len(data) < 20 || (kind != 0 && kind != 2 && kind != 3) || (kind == 3) != r.layers[index].tilemap {
			return errAseprite
		}
		cel.size = image.Pt(ase16(data[16:]), ase16(data[18:]))
		if min(cel.size.X, cel.size.Y) < 1 || max(cel.size.X, cel.size.Y) > 4096 {
			return errAseprite
		}
		stride := r.depth / 8
		payload := data[20:]
		var err error
		if kind == 3 {
			cel.tileBits, payload, err = readAseTileBits(payload)
			if err != nil {
				return err
			}
			stride = 4
		}
		cel.pixels, err = r.decodePixels(payload, cel.size.X*cel.size.Y*stride, kind != 0)
		if err != nil {
			return err
		}
	}
	frame.cels[index] = cel
	return nil
}

func (r *aseReader) decodePixels(payload []byte, size int, compressed bool) ([]byte, error) {
	if size > aseDataLimit-r.decoded {
		return nil, errors.New("Aseprite 素材解码后超过 96 MiB。")
	}
	r.decoded += size
	if compressed {
		decoder, err := zlib.NewReader(bytes.NewReader(payload))
		if err != nil {
			return nil, errAseprite
		}
		payload, err = io.ReadAll(io.LimitReader(decoder, int64(size)+1))
		decoder.Close()
		if err != nil {
			return nil, errAseprite
		}
	}
	if len(payload) != size {
		return nil, errAseprite
	}
	return payload, nil
}

func (r *aseReader) readTags(data []byte) error {
	if len(data) < 10 || len(r.actions) != 0 || ase16(data) > 512 {
		return errAseprite
	}
	count := ase16(data)
	data = data[10:]
	directions := [...]string{"", "reverse", "pingpong", "pingpong_reverse"}
	for range count {
		if len(data) < 19 || int(data[4]) >= len(directions) {
			return errAseprite
		}
		name, tail, err := aseString(data[17:])
		if err != nil || !validTimelineName(name) {
			return errAseprite
		}
		repeat := ase16(data[5:])
		r.actions = append(r.actions, PixelAction{Name: name, From: ase16(data), To: ase16(data[2:]),
			Direction: directions[data[4]], Loop: repeat == 0, Repeat: repeat})
		data = tail
	}
	return nil
}

func readAsePalette(data []byte, palette *[256]color.NRGBA) error {
	if len(data) < 20 {
		return errAseprite
	}
	size, start, end := ase32(data), ase32(data[4:]), ase32(data[8:])
	if size < 1 || size > len(palette) || start < 0 || end < start || end >= size {
		return errAseprite
	}
	clear(palette[size:])
	data = data[20:]
	for i := start; i <= end; i++ {
		if len(data) < 6 {
			return errAseprite
		}
		flags := ase16(data)
		palette[i] = color.NRGBA{R: data[2], G: data[3], B: data[4], A: data[5]}
		data = data[6:]
		if flags&1 != 0 {
			var err error
			_, data, err = aseString(data)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func readOldAsePalette(data []byte, palette *[256]color.NRGBA, sixBit bool) error {
	if len(data) < 2 {
		return errAseprite
	}
	packets, start := ase16(data), 0
	data = data[2:]
	for range packets {
		if len(data) < 2 {
			return errAseprite
		}
		start += int(data[0])
		count := int(data[1])
		if count == 0 {
			count = 256
		}
		data = data[2:]
		if start+count > len(palette) || len(data) < count*3 {
			return errAseprite
		}
		for i := start; i < start+count; i++ {
			r, g, b := data[0], data[1], data[2]
			if sixBit {
				r, g, b = r<<2|r>>4, g<<2|g>>4, b<<2|b>>4
			}
			palette[i] = color.NRGBA{R: r, G: g, B: b, A: 255}
			data = data[3:]
		}
		start += count
	}
	return nil
}

func resolveAseCel(frames []aseFrame, layer int, cel aseCel) (aseCel, error) {
	for links := 0; cel.link >= 0; links++ {
		if cel.link >= len(frames) || links >= len(frames) {
			return aseCel{}, errAseprite
		}
		var ok bool
		cel, ok = frames[cel.link].cels[layer]
		if !ok {
			return aseCel{}, errAseprite
		}
	}
	return cel, nil
}

func (r *aseReader) animation(ctx context.Context, size image.Point, frames []aseFrame) (*PixelAnimation, error) {
	result := &PixelAnimation{Size: size, Actions: r.actions}
	var layers []int
	flat := true
	layerIndices := make([]int, len(r.layers))
	for i, layer := range r.layers {
		if !layer.visible {
			continue
		}
		flat = flat && !layer.group && layer.blend == aseNormal && layer.opacity == 255
		if !layer.group {
			layerIndices[i] = len(layers)
			layers = append(layers, i)
			result.Layers = append(result.Layers, layer.name)
			result.flatLayerLocks = append(result.flatLayerLocks, layer.locked)
		}
	}
	if !flat {
		result.flatLayerLocks = nil
	}
	if len(layers) == 0 {
		return nil, errors.New("Aseprite 文件没有可见的绘画图层。")
	}
	groups, root := r.paintScopes()
	type previewKey struct {
		pixels   *byte
		position image.Point
		layer    int
		opacity  byte
	}
	// Linked RGBA cels in flat timelines share identical render bytes.
	// Group rendering can change the pixels, and indexed colors use the
	// current frame's palette, so those paths keep separate previews.
	previews := make(map[previewKey]*image.NRGBA)
	var previewBytes int
	for i, frame := range frames {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		painted := make([]*image.NRGBA, len(r.layers))
		for _, index := range layers {
			layer := r.layers[index]
			placement, exists := frame.cels[index]
			if !exists {
				continue
			}
			cel, err := resolveAseCel(frames, index, placement)
			if err != nil {
				return nil, err
			}
			var tileset *aseTileset
			celSize := cel.size
			if layer.tilemap {
				tileset, err = r.loadTileset(layer)
				if err != nil {
					return nil, err
				}
				celSize = image.Pt(cel.size.X*tileset.size.X, cel.size.Y*tileset.size.Y)
			}
			bounds := image.Rectangle{Min: placement.position, Max: placement.position.Add(celSize)}.Intersect(image.Rectangle{Max: size})
			if bounds.Empty() {
				continue
			}
			var key previewKey
			if r.depth == 32 && len(groups) == 0 && tileset == nil && len(cel.pixels) != 0 {
				key = previewKey{&cel.pixels[0], placement.position, index, placement.opacity}
				if preview := previews[key]; preview != nil {
					painted[index] = preview
					continue
				}
			}
			previewBytes += bounds.Dx() * bounds.Dy() * 4
			if previewBytes > aseDataLimit {
				return nil, errors.New("Aseprite 预览像素超过 96 MiB。")
			}
			if tileset != nil {
				painted[index] = r.renderTileCel(cel, placement, bounds, &frame.palette, layer, tileset)
			} else {
				painted[index] = r.renderCel(cel, placement, bounds, &frame.palette, layer)
				if key.pixels != nil {
					previews[key] = painted[index]
				}
			}
		}
		for _, group := range groups {
			var err error
			previewBytes, err = group.composite(painted, frame.cels, r.layers, previewBytes)
			if err != nil {
				return nil, err
			}
		}
		out := PixelFrame{Pose: fmt.Sprintf("第 %d 帧", i+1), DurationMS: frame.duration}
		for _, index := range orderedAseCels(root, painted, frame.cels) {
			out.cels = append(out.cels, painted[index])
			out.blends = append(out.blends, r.layers[index].blend)
			if flat {
				out.layerOrder = append(out.layerOrder, layerIndices[index])
			}
		}
		result.Frames = append(result.Frames, out)
	}
	covered := make([]bool, len(frames))
	for _, action := range result.Actions {
		if action.From > action.To || action.To >= len(frames) {
			return nil, errAseprite
		}
		for i := action.From; i <= action.To; i++ {
			covered[i] = true
		}
	}
	for _, inAction := range covered {
		if !inAction {
			result.Actions = append(result.Actions, PixelAction{Name: "全部帧", To: len(frames) - 1, Loop: true})
			break
		}
	}
	return result, nil
}

type asePaintScope struct {
	index    int
	children []int
	opacity  byte
}

func (r *aseReader) paintScopes() ([]asePaintScope, []int) {
	if r.flags&aseCompositeGroups == 0 {
		root := make([]int, len(r.layers))
		for i := range root {
			root[i] = i
		}
		return nil, root
	}
	children := make([][]int, len(r.layers)+1)
	for i, layer := range r.layers {
		slot := layer.parent + 1 // Slot zero is the root scope.
		children[slot] = append(children[slot], i)
	}
	var groups []asePaintScope
	// Children always follow their parent in the layer chunks.
	for index := len(r.layers) - 1; index >= 0; index-- {
		layer := r.layers[index]
		if layer.group && layer.visible {
			groups = append(groups, asePaintScope{index: index, children: children[index+1], opacity: layer.opacity})
		}
	}
	return groups, children[0]
}

// Aseprite sorts by sibling position plus the current cel's z-index, with the
// signed offset breaking ties. Hidden and empty siblings still reserve slots.
func orderedAseCels(layers []int, painted []*image.NRGBA, placements map[int]aseCel) []int {
	type entry struct {
		index, order, zIndex int
	}
	ordering := make([]entry, 0, len(layers))
	var shifted bool
	for position, index := range layers {
		if painted[index] != nil {
			z := placements[index].zIndex
			shifted = shifted || z != 0
			ordering = append(ordering, entry{index: index, order: position + z, zIndex: z})
		}
	}
	if shifted {
		slices.SortFunc(ordering, func(a, b entry) int {
			if a.order != b.order {
				return a.order - b.order
			}
			return a.zIndex - b.zIndex
		})
	}
	result := make([]int, 0, len(ordering))
	for _, item := range ordering {
		result = append(result, item.index)
	}
	return result
}

// Replace the visible subtree by one cropped image for preview and export.
// Saving an Aseprite copy uses the original chunks and preserves its layer tree.
func (g asePaintScope) composite(cels []*image.NRGBA, placements map[int]aseCel, layers []aseLayer, previewBytes int) (int, error) {
	children := orderedAseCels(g.children, cels, placements)
	var bounds image.Rectangle
	for _, index := range children {
		cel := cels[index]
		bounds = bounds.Union(cel.Rect)
		previewBytes -= len(cel.Pix)
	}
	var composite *image.NRGBA
	if len(children) > 0 && g.opacity != 0 {
		previewBytes += bounds.Dx() * bounds.Dy() * 4
		if previewBytes > aseDataLimit {
			return 0, errors.New("Aseprite 组的合成预览超过 96 MiB。")
		}
		composite = cels[children[0]]
		if len(children) > 1 {
			composite = image.NewNRGBA(bounds)
			for _, index := range children {
				drawPixelCel(composite, cels[index], image.Point{}, layers[index].blend)
			}
		}
		if g.opacity != 255 {
			for i := 3; i < len(composite.Pix); i += 4 {
				composite.Pix[i] = byte((uint16(composite.Pix[i])*uint16(g.opacity) + 127) / 255)
			}
		}
	}
	for _, index := range g.children {
		cels[index] = nil
	}
	cels[g.index] = composite
	return previewBytes, nil
}

func (r *aseReader) renderCel(cel, placement aseCel, bounds image.Rectangle, palette *[256]color.NRGBA, layer aseLayer) *image.NRGBA {
	img := image.NewNRGBA(bounds)
	opacity := (int(layer.opacity)*int(placement.opacity) + 127) / 255
	stride := r.depth / 8
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			index := ((y-placement.position.Y)*cel.size.X + x - placement.position.X) * stride
			img.SetNRGBA(x, y, r.pixelColor(cel.pixels[index:index+stride], palette, layer.background, opacity))
		}
	}
	return img
}

func (r *aseReader) pixelColor(p []byte, palette *[256]color.NRGBA, background bool, opacity int) color.NRGBA {
	var rgba color.NRGBA
	switch len(p) {
	case 1:
		if int(p[0]) != r.transparent || background {
			rgba = palette[p[0]]
		}
	case 2:
		rgba = color.NRGBA{R: p[0], G: p[0], B: p[0], A: p[1]}
	case 4:
		rgba = color.NRGBA{R: p[0], G: p[1], B: p[2], A: p[3]}
	}
	rgba.A = byte((int(rgba.A)*opacity + 127) / 255)
	return rgba
}
