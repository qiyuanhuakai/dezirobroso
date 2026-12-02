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
	"slices"
)

type PixelFrameReplacement struct {
	Frame             int      `json:"frame"`
	ChangedLayers     []string `json:"changed_layers"`
	MaterializedLinks int      `json:"materialized_links"`
}

// WriteAsepriteFrameCopy applies a pixel revision to one frame of an existing
// sprite. Links that would inherit new pixels are made independent first.
func (p *PixelAnimation) WriteAsepriteFrameCopy(ctx context.Context, w io.Writer, frame int, rev Revision) (PixelFrameReplacement, error) {
	var empty PixelFrameReplacement
	if p.asepriteSource == nil {
		return empty, errors.New("请选择要更新一帧的 Aseprite 动画。")
	}
	if _, err := p.FrameRange(frame, frame); err != nil {
		return empty, err
	}
	size, paint, err := pixelDrawingCels(ctx, rev)
	if err != nil {
		return empty, err
	}
	if size != p.Size {
		return empty, errors.New("像素工程的原生格尺寸与动画画布不一致。")
	}
	target := frame - 1
	order, previous, err := p.editableFrameCels(target)
	if err != nil {
		return empty, err
	}
	if len(paint) != len(order) {
		return empty, errors.New("像素工程须保留该帧的全部可见图层。")
	}
	report := PixelFrameReplacement{Frame: frame, ChangedLayers: []string{}}
	changed := make(map[int]*image.NRGBA)
	for i, index := range order {
		layer := paint[i]
		if layer.name != p.Layers[index] {
			return empty, errors.New("像素工程的图层名和叠放顺序须与导入帧一致。")
		}
		if differentFramePaint(previous[index], layer.pixels) {
			changed[index] = layer.pixels
			report.ChangedLayers = append(report.ChangedLayers, layer.name)
		}
	}
	if len(changed) == 0 {
		return report, p.WriteAseprite(ctx, w)
	}
	reader, _, frames, err := decodeAseprite(ctx, p.asepriteSource)
	if err != nil {
		return empty, err
	}
	if !reader.replacementOrderMatches(p.Size, paint, frames[target].cels) {
		return empty, errors.New("该帧的图块顺序偏移让新增图块的叠放顺序发生变化，请在 Aseprite 中调整叠放顺序。")
	}
	replacements := make([]map[int][]byte, len(frames))
	patchBytes := 0
	queue := func(frame, layer int, body []byte, newPixelBytes int) error {
		patchBytes += len(body)
		reader.decoded += newPixelBytes - len(frames[frame].cels[layer].pixels)
		if patchBytes > aseFileLimit || reader.decoded > aseDataLimit {
			return errors.New("将链接图块独立保存后，动画超过大小上限。")
		}
		if replacements[frame] == nil {
			replacements[frame] = make(map[int][]byte)
		}
		replacements[frame][layer] = body
		return nil
	}
	visible := 0
	for index, layer := range reader.layers {
		if !layer.visible {
			continue
		}
		before := previous[visible]
		pixels, affected := changed[visible]
		visible++
		if !affected {
			continue
		}
		if layer.tilemap {
			return empty, fmt.Errorf("图层 %q 是瓦片层，请保留该层或在 Aseprite 将其转为像素图层。", layer.name)
		}
		if layer.locked {
			return empty, fmt.Errorf("图层 %q 已在动画中锁定。", layer.name)
		}
		placement, exists := frames[target].cels[index]
		var original aseCel
		if exists {
			original, err = resolveAseCel(frames, index, placement)
			if err != nil {
				return empty, err
			}
			if placement.opacity != 255 {
				return empty, fmt.Errorf("图层 %q 的当前图块有不透明度设置。", layer.name)
			}
		} else {
			placement.opacity = 255
		}
		cel, err := reader.editCel(ctx, p.Size, before, pixels, original, placement, layer, &frames[target].palette)
		if err != nil {
			return empty, err
		}
		body, err := packEditedCel(cel, index)
		if err != nil {
			return empty, err
		}
		if err := queue(target, index, body, len(cel.pixels)); err != nil {
			return empty, err
		}
		for i, frame := range frames {
			dependent, ok := frame.cels[index]
			if !ok || dependent.link != target {
				continue
			}
			if err := ctx.Err(); err != nil {
				return empty, err
			}
			dependent.size, dependent.pixels = original.size, original.pixels
			body, err := packEditedCel(dependent, index)
			if err != nil {
				return empty, err
			}
			if err := queue(i, index, body, len(dependent.pixels)); err != nil {
				return empty, err
			}
			report.MaterializedLinks++
		}
	}
	if err := p.writeEditedAseprite(ctx, w, target, replacements); err != nil {
		return empty, err
	}
	return report, nil
}

func (r *aseReader) replacementOrderMatches(size image.Point, paint []pixelDrawingLayer, placements map[int]aseCel) bool {
	byName := make(map[string]*image.NRGBA, len(paint))
	expected := image.NewNRGBA(image.Rectangle{Max: size})
	for _, layer := range paint {
		byName[layer.name] = layer.pixels
		if layer.pixels != nil {
			drawPixelCel(expected, layer.pixels, image.Point{}, aseNormal)
		}
	}
	cels := make([]*image.NRGBA, len(r.layers))
	for i, layer := range r.layers {
		if layer.visible {
			cels[i] = byName[layer.name]
		}
	}
	actual := image.NewNRGBA(expected.Rect)
	_, root := r.paintScopes()
	for _, i := range orderedAseCels(root, cels, placements) {
		drawPixelCel(actual, cels[i], image.Point{}, aseNormal)
	}
	return bytes.Equal(expected.Pix, actual.Pix)
}

func celValue(cel *image.NRGBA, x, y int) color.NRGBA {
	if cel == nil {
		return color.NRGBA{}
	}
	value := cel.NRGBAAt(x, y)
	if value.A == 0 {
		return color.NRGBA{}
	}
	return value
}

func differentFramePaint(before, after *image.NRGBA) bool {
	var box image.Rectangle
	for _, cel := range []*image.NRGBA{before, after} {
		if cel != nil {
			box = box.Union(cel.Rect)
		}
	}
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			if celValue(before, x, y) != celValue(after, x, y) {
				return true
			}
		}
	}
	return false
}

func (r *aseReader) editCel(ctx context.Context, canvas image.Point, before, after *image.NRGBA, original, placement aseCel,
	layer aseLayer, palette *[256]color.NRGBA) (aseCel, error) {
	oldBox := image.Rectangle{Min: placement.position, Max: placement.position.Add(original.size)}
	box := oldBox
	if after != nil {
		box = box.Union(after.Rect)
	}
	stride := r.depth / 8
	if max(box.Dx(), box.Dy()) > 4096 || box.Dx()*box.Dy()*stride > aseDataLimit {
		return aseCel{}, errors.New("图块范围过大，无法保留画布外的原像素。")
	}
	encode := r.celPixelEncoder(layer, palette)
	data := make([]byte, box.Dx()*box.Dy()*stride)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return aseCel{}, err
		}
		for x := box.Min.X; x < box.Max.X; x++ {
			pt := image.Pt(x, y)
			out := ((y-box.Min.Y)*box.Dx() + x - box.Min.X) * stride
			if pt.In(oldBox) && (!pt.In(image.Rectangle{Max: canvas}) || celValue(before, x, y) == celValue(after, x, y)) {
				in := ((y-oldBox.Min.Y)*oldBox.Dx() + x - oldBox.Min.X) * stride
				copy(data[out:out+stride], original.pixels[in:in+stride])
				continue
			}
			value := celValue(after, x, y)
			if !encode(data[out:out+stride], value) {
				return aseCel{}, fmt.Errorf("图层 %q 的格子 (%d, %d) 无法用该帧的调色板或灰度表示。", layer.name, x, y)
			}
		}
	}
	placement.position, placement.size, placement.pixels = box.Min, box.Size(), data
	return placement, nil
}

func (r *aseReader) celPixelEncoder(layer aseLayer, palette *[256]color.NRGBA) func([]byte, color.NRGBA) bool {
	switch r.depth {
	case 8:
		indices := make(map[color.NRGBA]byte)
		for i := range palette {
			index := byte(i)
			rgba := r.pixelColor([]byte{index}, palette, layer.background, 255)
			if rgba.A == 0 {
				rgba = color.NRGBA{}
			}
			if _, exists := indices[rgba]; !exists || i == r.transparent && !layer.background {
				indices[rgba] = index
			}
		}
		return func(out []byte, rgba color.NRGBA) bool {
			index, ok := indices[rgba]
			out[0] = index
			return ok
		}
	case 16:
		return func(out []byte, rgba color.NRGBA) bool {
			out[0], out[1] = rgba.R, rgba.A
			return rgba.R == rgba.G && rgba.G == rgba.B
		}
	default:
		return func(out []byte, rgba color.NRGBA) bool {
			out[0], out[1], out[2], out[3] = rgba.R, rgba.G, rgba.B, rgba.A
			return true
		}
	}
}

func packEditedCel(cel aseCel, layer int) ([]byte, error) {
	var body bytes.Buffer
	header := asepriteCelHeader(uint16(layer), 2, cel.position)
	header[6] = cel.opacity
	binary.LittleEndian.PutUint16(header[9:], uint16(int16(cel.zIndex)))
	body.Write(header[:])
	body.Write(binary.LittleEndian.AppendUint16(nil, uint16(cel.size.X)))
	body.Write(binary.LittleEndian.AppendUint16(nil, uint16(cel.size.Y)))
	zipper := zlib.NewWriter(&body)
	_, err := zipper.Write(cel.pixels)
	if err := errors.Join(err, zipper.Close()); err != nil {
		return nil, err
	}
	return body.Bytes(), nil
}

func (p *PixelAnimation) writeEditedAseprite(ctx context.Context, w io.Writer, target int, replacements []map[int][]byte) error {
	var output bytes.Buffer
	data := p.asepriteSource
	output.Write(data[:128])
	data = data[128:]
	fallback := aseDuration(p.asepriteSource[18:], 100)
	for i, patches := range replacements {
		if err := ctx.Err(); err != nil {
			return err
		}
		frame := data[:ase32(data)]
		data = data[len(frame):]
		if len(patches) != 0 {
			var err error
			frame, err = rewriteAseCelChunks(frame, patches, i == target)
			if err != nil {
				return err
			}
		}
		if duration := p.Frames[i].DurationMS; duration != aseDuration(frame[8:], fallback) {
			frame = bytes.Clone(frame)
			binary.LittleEndian.PutUint16(frame[8:], uint16(duration))
		}
		if len(frame) > aseFileLimit-output.Len() {
			return errors.New("更新后的 Aseprite 文件超过 64 MiB。")
		}
		output.Write(frame)
	}
	binary.LittleEndian.PutUint32(output.Bytes(), uint32(output.Len()))
	_, err := output.WriteTo(w)
	return err
}

func rewriteAseCelChunks(frame []byte, patches map[int][]byte, checkBounds bool) ([]byte, error) {
	var result bytes.Buffer
	result.Write(frame[:16])
	var affected bool
	count := 0
	updated := make(map[int]bool, len(patches))
	for chunks := frame[16:]; len(chunks) > 0; {
		chunk := chunks[:ase32(chunks)]
		chunks = chunks[len(chunk):]
		kind := ase16(chunk[4:])
		count++
		switch kind {
		case 0x2005:
			layer := ase16(chunk[6:])
			body, ok := patches[layer]
			affected = ok
			if ok {
				appendAsepriteChunk(&result, 0x2005, body)
				updated[layer] = true
				continue
			}
		case 0x2006:
			if checkBounds && affected && len(chunk) >= 10 && ase32(chunk[6:])&1 != 0 {
				return nil, errors.New("该图块使用了精确边界设置，请先在 Aseprite 中将其转为普通像素图块。")
			}
		}
		result.Write(chunk)
	}
	var added []int
	for layer := range patches {
		if !updated[layer] {
			added = append(added, layer)
		}
	}
	slices.Sort(added)
	for _, layer := range added {
		appendAsepriteChunk(&result, 0x2005, patches[layer])
		count++
	}
	data := result.Bytes()
	binary.LittleEndian.PutUint32(data, uint32(len(data)))
	if count < 65535 && ase32(frame[12:]) == 0 {
		binary.LittleEndian.PutUint16(data[6:], uint16(count))
	} else {
		binary.LittleEndian.PutUint16(data[6:], 65535)
		binary.LittleEndian.PutUint32(data[12:], uint32(count))
	}
	return data, nil
}
