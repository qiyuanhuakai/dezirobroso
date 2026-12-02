package pilot

import (
	"context"
	"encoding/binary"
	"image"
	"math"
	"strings"
)

const MaxOccludingShapes = 32

// occlusionKey identifies an ordered combination of validated path contours.
// The NUL prefix keeps composite masks separate from source path cache keys.
func occlusionKey(include string, paths []string) string {
	return "\x00" + include + "\x00" + strings.Join(paths, "\x00")
}

func (pass *rasterPass) operationClip(ctx context.Context, size image.Point, op Operation) (*image.Alpha16, error) {
	include, err := pass.clipMask(size, op.ClipPath)
	if err != nil || len(op.OcclusionPaths) == 0 {
		return include, err
	}
	key := occlusionKey(op.ClipPath, op.OcclusionPaths)
	if clip := pass.clips[key]; clip != nil {
		return clip, nil
	}
	bounds := image.Rectangle{Max: size}
	if include != nil {
		bounds = include.Rect
	}
	visible := image.NewAlpha16(bounds)
	if include == nil {
		for i := range visible.Pix {
			visible.Pix[i] = 0xff
		}
	} else {
		copy(visible.Pix, include.Pix)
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
