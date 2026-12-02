package pilot

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image/color"
)

type aseSequenceChunk struct {
	kind int
	body []byte
}

type aseSequenceFrame struct {
	chunks []aseSequenceChunk
	cels   map[int][]byte
}

func (p *PixelAnimation) sequenceAseprite(ctx context.Context, result *PixelAnimation, order []int) ([]byte, error) {
	source := p.asepriteSource
	depth := ase16(source[12:])
	frames, globals, err := sequenceSourceFrames(source)
	if err != nil {
		return nil, err
	}
	var colors []aseFrame
	if depth == 8 {
		_, _, colors, err = decodeAseprite(ctx, source)
		if err != nil {
			return nil, err
		}
	}
	var newFrames bytes.Buffer
	for i, original := range order {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		index := original - 1
		var chunks bytes.Buffer
		count := 0
		add := func(chunk aseSequenceChunk) {
			appendAsepriteChunk(&chunks, uint16(chunk.kind), chunk.body)
			count++
		}
		if i == 0 {
			for _, chunk := range globals {
				if chunk.kind == 0x2022 {
					body, err := sequenceSlice(chunk.body, order, len(frames))
					if err != nil {
						return nil, err
					}
					chunk.body = body
				}
				add(chunk)
			}
			appendAsepriteTags(&chunks, result.Actions)
			count++
		}
		if depth == 8 && (i == 0 || colors[index].palette != colors[order[i-1]-1].palette) {
			add(aseSequenceChunk{0x0004, sequenceLegacyPalette(colors[index].palette)})
			add(aseSequenceChunk{0x2019, sequencePalette(colors[index].palette)})
		}
		for _, chunk := range frames[index].chunks {
			if chunk.kind == 0x2005 && ase16(chunk.body[7:]) == 1 {
				body, err := independentSequenceCel(frames, chunk.body)
				if err != nil {
					return nil, err
				}
				chunk.body = body
			}
			add(chunk)
		}
		if chunks.Len()+newFrames.Len()+144 > aseFileLimit || count >= 65535 {
			return nil, errors.New("拼接后的 Aseprite 文件超过了工作台支持的大小。")
		}
		appendAsepriteFrame(&newFrames, &chunks, uint16(count), uint16(result.Frames[i].DurationMS))
	}
	header := bytes.Clone(source[:128])
	binary.LittleEndian.PutUint32(header, uint32(len(header)+newFrames.Len()))
	binary.LittleEndian.PutUint16(header[6:], uint16(len(order)))
	assembled := append(header, newFrames.Bytes()...)
	// Materializing linked cels can exceed the decoded-data budget even when
	// the compressed output stays within the file-size limit.
	reader, size, decoded, err := decodeAseprite(ctx, assembled)
	if err != nil {
		return nil, err
	}
	if _, err := reader.animation(ctx, size, decoded); err != nil {
		return nil, err
	}
	return assembled, nil
}

// The source container has been validated by the reader. Hidden cels are
// retained here because the sequence may be opened and edited layer by layer.
func sequenceSourceFrames(source []byte) ([]aseSequenceFrame, []aseSequenceChunk, error) {
	remaining := source[128:]
	frames := make([]aseSequenceFrame, ase16(source[6:]))
	var globals []aseSequenceChunk
	for i := range frames {
		frame := remaining[:ase32(remaining)]
		remaining = remaining[len(frame):]
		frames[i].cels = make(map[int][]byte)
		parent := 0
		for data := frame[16:]; len(data) > 0; {
			raw := data[:ase32(data)]
			data = data[len(raw):]
			chunk := aseSequenceChunk{ase16(raw[4:]), raw[6:]}
			switch chunk.kind {
			case 0x2004, 0x2007, 0x2008, 0x2022, 0x2023:
				globals = append(globals, chunk)
				parent = 1
			case 0x2005, 0x2006:
				if chunk.kind == 0x2005 {
					if len(chunk.body) < 16 {
						return nil, nil, errAseprite
					}
					frames[i].cels[ase16(chunk.body)] = chunk.body
				}
				frames[i].chunks = append(frames[i].chunks, chunk)
				parent = 2
			case 0x2020:
				if parent == 1 {
					globals = append(globals, chunk)
				} else if parent == 2 {
					frames[i].chunks = append(frames[i].chunks, chunk)
				}
			case 0x0004, 0x0011, 0x2019:
				if ase16(source[12:]) != 8 {
					globals = append(globals, chunk)
					parent = 1
				} else {
					parent = 0
				}
			default:
				parent = 0
			}
		}
	}
	return frames, globals, nil
}

func independentSequenceCel(frames []aseSequenceFrame, original []byte) ([]byte, error) {
	layer := ase16(original)
	ref := original
	for steps := 0; ase16(ref[7:]) == 1; steps++ {
		if steps == len(frames) || len(ref) != 18 || ase16(ref[16:]) >= len(frames) {
			return nil, errAseprite
		}
		ref = frames[ase16(ref[16:])].cels[layer]
		if len(ref) < 16 {
			return nil, errAseprite
		}
	}
	out := append(bytes.Clone(original[:16]), ref[16:]...)
	copy(out[7:9], ref[7:9])
	return out, nil
}

func sequencePalette(palette [256]color.NRGBA) []byte {
	body := make([]byte, 20, 20+256*6)
	binary.LittleEndian.PutUint32(body, 256)
	binary.LittleEndian.PutUint32(body[8:], 255)
	for _, entry := range palette {
		body = append(body, 0, 0, entry.R, entry.G, entry.B, entry.A)
	}
	return body
}

func sequenceLegacyPalette(palette [256]color.NRGBA) []byte {
	body := make([]byte, 4, 4+256*3)
	body[0] = 1 // One packet; an entry count of zero encodes all 256 colors.
	for _, entry := range palette {
		body = append(body, entry.R, entry.G, entry.B)
	}
	return body
}

func sequenceSlice(body []byte, order []int, frameCount int) ([]byte, error) {
	if len(body) < 14 {
		return nil, errAseprite
	}
	count, flags := ase32(body), ase32(body[4:])
	_, keys, err := aseString(body[12:])
	if err != nil {
		return nil, err
	}
	stride := 20
	if flags&1 != 0 {
		stride += 16
	}
	if flags&2 != 0 {
		stride += 8
	}
	if count != len(keys)/stride || len(keys)%stride != 0 {
		return nil, errAseprite
	}
	state := make([][]byte, frameCount)
	last := -1
	for i := 0; i < count; i++ {
		key := keys[i*stride : (i+1)*stride]
		frame := ase32(key)
		if frame <= last || frame >= frameCount {
			return nil, errAseprite
		}
		state[frame] = key[4:]
		last = frame
	}
	for i := 1; i < len(state); i++ {
		if state[i] == nil {
			state[i] = state[i-1]
		}
	}
	out := bytes.Clone(body[:len(body)-len(keys)])
	var previous []byte
	count = 0
	for i, frame := range order {
		selected := state[frame-1]
		if bytes.Equal(previous, selected) {
			continue
		}
		out = binary.LittleEndian.AppendUint32(out, uint32(i))
		if selected == nil {
			out = append(out, make([]byte, stride-4)...)
		} else {
			out = append(out, selected...)
		}
		previous = selected
		count++
	}
	binary.LittleEndian.PutUint32(out, uint32(count))
	return out, nil
}
