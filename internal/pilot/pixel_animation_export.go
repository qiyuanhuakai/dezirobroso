package pilot

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
)

func (p *PixelAnimation) WriteAseprite(ctx context.Context, w io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.asepriteSource != nil {
		return p.writeAsepriteTimings(ctx, w)
	}
	var frames bytes.Buffer
	previous := make([]map[*image.NRGBA]uint16, len(p.Layers))
	for i := range p.Layers {
		previous[i] = make(map[*image.NRGBA]uint16)
	}
	for frameIndex, frame := range p.Frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		var chunks bytes.Buffer
		var count uint16
		if frameIndex == 0 {
			for _, layer := range p.Layers {
				appendAsepriteLayer(&chunks, layer, false)
				count++
			}
			appendAsepriteTags(&chunks, p.Actions)
			count++
		}
		for index, cel := range frame.cels {
			if cel == nil {
				continue
			}
			if original, ok := previous[index][cel]; ok {
				header := asepriteCelHeader(uint16(index), 1, cel.Rect.Min)
				body := binary.LittleEndian.AppendUint16(header[:], original)
				appendAsepriteChunk(&chunks, 0x2005, body)
			} else {
				if p.Scene {
					if err := appendCompressedSceneCel(&chunks, cel, index); err != nil {
						return err
					}
				} else {
					appendAsepriteCel(&chunks, cel, uint16(index))
				}
				previous[index][cel] = uint16(frameIndex)
			}
			count++
		}
		appendAsepriteFrame(&frames, &chunks, count, uint16(frame.DurationMS))
	}
	return writeAseprite(w, p.Size, len(p.Frames), uint16(p.Frames[0].DurationMS), &frames)
}

func appendCompressedSceneCel(chunks *bytes.Buffer, cel *image.NRGBA, layer int) error {
	rect := cel.Bounds()
	raw := make([]byte, 0, rect.Dx()*rect.Dy()*4)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		start := cel.PixOffset(rect.Min.X, y)
		raw = append(raw, cel.Pix[start:start+rect.Dx()*4]...)
	}
	body, err := packEditedCel(aseCel{
		position: rect.Min, size: rect.Size(), pixels: raw, opacity: 255,
	}, layer)
	if err != nil {
		return err
	}
	appendAsepriteChunk(chunks, 0x2005, body)
	return nil
}

// Preserve the original container, updating only frame headers whose effective
// duration changed. A legacy zero duration still inherits the original speed.
func (p *PixelAnimation) writeAsepriteTimings(ctx context.Context, w io.Writer) error {
	source := p.asepriteSource
	if len(p.Frames) != ase16(source[6:]) {
		return errAseprite
	}
	fallback := aseDuration(source[18:], 100)
	start, offset := 0, 128
	for _, frame := range p.Frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		if frame.DurationMS < 1 || frame.DurationMS > maxPixelFrameDurationMS {
			return errAseprite
		}
		if aseDuration(source[offset+8:], fallback) != frame.DurationMS {
			if _, err := w.Write(source[start : offset+8]); err != nil {
				return err
			}
			var duration [2]byte
			binary.LittleEndian.PutUint16(duration[:], uint16(frame.DurationMS))
			if _, err := w.Write(duration[:]); err != nil {
				return err
			}
			start = offset + 10
		}
		offset += ase32(source[offset:])
	}
	_, err := w.Write(source[start:])
	return err
}

func appendAsepriteTags(chunks *bytes.Buffer, actions []PixelAction) {
	body := make([]byte, 10)
	binary.LittleEndian.PutUint16(body, uint16(len(actions)))
	for _, action := range actions {
		var tag [19]byte
		le := binary.LittleEndian
		le.PutUint16(tag[0:], uint16(action.From))
		le.PutUint16(tag[2:], uint16(action.To))
		if !action.Loop {
			le.PutUint16(tag[5:], 1) // Play once. Zero leaves the repeat count open.
		}
		le.PutUint16(tag[17:], uint16(len(action.Name)))
		body = append(body, tag[:]...)
		body = append(body, action.Name...)
	}
	appendAsepriteChunk(chunks, 0x2018, body)
}

type spriteSheetSize struct {
	W int `json:"w"`
	H int `json:"h"`
}

type spriteSheetRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	spriteSheetSize
}

type spriteSheetFrame struct {
	Filename         string          `json:"filename"`
	Frame            spriteSheetRect `json:"frame"`
	Rotated          bool            `json:"rotated"`
	Trimmed          bool            `json:"trimmed"`
	SpriteSourceSize spriteSheetRect `json:"spriteSourceSize"`
	SourceSize       spriteSheetSize `json:"sourceSize"`
	Duration         int             `json:"duration"`
}

func (p *PixelAnimation) WriteSpriteSheet(ctx context.Context, pngOut, jsonOut io.Writer, imageName string) error {
	width, height := p.Size.X, p.Size.Y
	columns := min(8, len(p.Frames))
	rows := (len(p.Frames) + columns - 1) / columns
	sheet := image.NewNRGBA(image.Rect(0, 0, width*columns, height*rows))
	spriteSize := spriteSheetSize{W: width, H: height}
	frames := make([]spriteSheetFrame, 0, len(p.Frames))
	for i, frame := range p.Frames {
		if err := ctx.Err(); err != nil {
			return err
		}
		x, y := i%columns*width, i/columns*height
		frame.drawInto(sheet, image.Pt(x, y))
		frames = append(frames, spriteSheetFrame{
			Filename: fmt.Sprintf("frame-%03d", i), Frame: spriteSheetRect{X: x, Y: y, spriteSheetSize: spriteSize},
			SpriteSourceSize: spriteSheetRect{spriteSheetSize: spriteSize}, SourceSize: spriteSize,
			Duration: frame.DurationMS,
		})
	}
	type sheetTag struct {
		PixelAction
		Direction string `json:"direction"`
	}
	tags := make([]sheetTag, 0, len(p.Actions))
	for _, action := range p.Actions {
		direction := action.Direction
		if direction == "" {
			direction = "forward"
		}
		tags = append(tags, sheetTag{PixelAction: action, Direction: direction})
	}
	if err := png.Encode(pngOut, sheet); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data := map[string]any{"frames": frames, "meta": map[string]any{
		"app": "dezirobroso", "image": imageName, "format": "RGBA8888",
		"size": spriteSheetSize{W: sheet.Rect.Dx(), H: sheet.Rect.Dy()}, "scale": "1", "frameTags": tags,
	}}
	encoder := json.NewEncoder(jsonOut)
	encoder.SetIndent("", "  ")
	return encoder.Encode(data)
}
