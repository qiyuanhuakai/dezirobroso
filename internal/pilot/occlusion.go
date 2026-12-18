package pilot

import (
	"context"
	"encoding/binary"
	"image"
	"math"
	"strings"
)

const MaxOccludingShapes = 32
const MaxClipShapes = 8

// occlusionKey identifies an ordered combination of validated path contours.
// The NUL prefix keeps composite masks separate from source path cache keys.
func occlusionKey(include string, paths []string) string {
	return "\x00" + include + "\x00" + strings.Join(paths, "\x00")
}

func compositeClipKey(include string, extraClips, occlusions []string) string {
	if len(extraClips) == 0 {
		return occlusionKey(include, occlusions)
	}
	return "\x00" + include + "\x01" + strings.Join(extraClips, "\x00") + "\x02" + strings.Join(occlusions, "\x00")
}

func (pass *rasterPass) operationClip(ctx context.Context, size image.Point, op Operation) (*image.Alpha16, error) {
	include, err := pass.clipMask(size, op.ClipPath)
	if err != nil || (len(op.ClipPaths) == 0 && len(op.OcclusionPaths) == 0) {
		return include, err
	}
	if op.ClipPath == "" && len(op.ClipPaths) == 1 && len(op.OcclusionPaths) == 0 {
		return pass.clipMask(size, op.ClipPaths[0])
	}
	key := compositeClipKey(op.ClipPath, op.ClipPaths, op.OcclusionPaths)
	if clip := pass.clips[key]; clip != nil {
		return clip, nil
	}
	var clipMasks []*image.Alpha16
	if include != nil {
		clipMasks = append(clipMasks, include)
	}
	for _, path := range op.ClipPaths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		mask, err := pass.clipMask(size, path)
		if err != nil {
			return nil, err
		}
		clipMasks = append(clipMasks, mask)
	}
	bounds := image.Rectangle{Max: size}
	for _, m := range clipMasks {
		bounds = bounds.Intersect(m.Rect)
	}
	if bounds.Empty() {
		empty := image.NewAlpha16(image.Rectangle{})
		pass.cacheClip(key, empty)
		return empty, nil
	}
	visible := image.NewAlpha16(bounds)
	if len(clipMasks) == 0 {
		for i := range visible.Pix {
			visible.Pix[i] = 0xff
		}
	} else {
		first := clipMasks[0]
		widthBytes := bounds.Dx() * 2
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			dstOff := visible.PixOffset(bounds.Min.X, y)
			srcOff := first.PixOffset(bounds.Min.X, y)
			copy(visible.Pix[dstOff:dstOff+widthBytes], first.Pix[srcOff:srcOff+widthBytes])
		}
		for _, m := range clipMasks[1:] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
				dstOff := visible.PixOffset(bounds.Min.X, y)
				srcOff := m.PixOffset(bounds.Min.X, y)
				output, extra := visible.Pix[dstOff:dstOff+widthBytes], m.Pix[srcOff:srcOff+widthBytes]
				for x := 0; x < widthBytes; x += 2 {
					a, b := binary.BigEndian.Uint16(output[x:]), binary.BigEndian.Uint16(extra[x:])
					binary.BigEndian.PutUint16(output[x:], mul16(a, b))
				}
			}
		}
	}
	for _, path := range op.OcclusionPaths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		mask, err := pass.clipMask(size, path)
		if err != nil {
			return nil, err
		}
		area := mask.Rect.Intersect(bounds)
		for y := area.Min.Y; y < area.Max.Y; y++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			width := area.Dx() * 2
			i, j := visible.PixOffset(area.Min.X, y), mask.PixOffset(area.Min.X, y)
			output, hidden := visible.Pix[i:i+width], mask.Pix[j:j+width]
			for x := 0; x < width; x += 2 {
				a, b := binary.BigEndian.Uint16(output[x:]), binary.BigEndian.Uint16(hidden[x:])
				binary.BigEndian.PutUint16(output[x:], mul16(a, math.MaxUint16-b))
			}
		}
	}
	pass.cacheClip(key, visible)
	return visible, nil
}
