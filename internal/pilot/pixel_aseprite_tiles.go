package pilot

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math/bits"
)

const (
	aseExternalTiles = 1
	aseEmbeddedTiles = 2
	aseZeroIsEmpty   = 4
)

type aseTileset struct {
	size       image.Point
	count      uint32
	flags      uint32
	compressed []byte
	pixels     []byte
}

type aseTileBits struct {
	id, flipX, flipY, diagonal uint32
	shift                      int
}

func readAseTileBits(data []byte) (aseTileBits, []byte, error) {
	if len(data) < 28 {
		return aseTileBits{}, nil, errAseprite
	}
	if width := ase16(data); width != 32 {
		return aseTileBits{}, nil, fmt.Errorf("当前预览支持 32 位瓦片编号，此文件使用 %d 位。", width)
	}
	var masks [4]uint32
	var used uint32
	for i := range masks {
		mask := binary.LittleEndian.Uint32(data[2+i*4:])
		if used&mask != 0 {
			return aseTileBits{}, nil, errAseprite
		}
		masks[i] = mask
		used |= mask
	}
	if masks[0] == 0 {
		return aseTileBits{}, nil, errAseprite
	}
	return aseTileBits{id: masks[0], flipX: masks[1], flipY: masks[2], diagonal: masks[3], shift: bits.TrailingZeros32(masks[0])}, data[28:], nil
}

func (r *aseReader) readTileset(data []byte) error {
	if len(data) < 34 {
		return errAseprite
	}
	id := binary.LittleEndian.Uint32(data)
	flags := binary.LittleEndian.Uint32(data[4:])
	count := binary.LittleEndian.Uint32(data[8:])
	size := image.Pt(ase16(data[12:]), ase16(data[14:]))
	_, payload, err := aseString(data[32:])
	if err != nil || size.X == 0 || size.Y == 0 || r.tilesets[id] != nil {
		return errAseprite
	}
	if flags&aseExternalTiles != 0 {
		if len(payload) < 8 {
			return errAseprite
		}
		payload = payload[8:]
	}
	tileset := &aseTileset{size: size, count: count, flags: flags}
	if flags&aseEmbeddedTiles != 0 && (count > 0 || len(payload) > 0) {
		if len(payload) < 4 || uint64(binary.LittleEndian.Uint32(payload)) > uint64(len(payload)-4) {
			return errAseprite
		}
		tileset.compressed = payload[4 : 4+ase32(payload)]
	}
	if r.tilesets == nil {
		r.tilesets = make(map[uint32]*aseTileset)
	}
	r.tilesets[id] = tileset
	return nil
}

func (r *aseReader) loadTileset(layer aseLayer) (*aseTileset, error) {
	tileset, ok := r.tilesets[layer.tilesetID]
	if !ok {
		return nil, fmt.Errorf("图层 %q 找不到瓦片集 %d。", layer.name, layer.tilesetID)
	}
	if tileset.flags&aseEmbeddedTiles == 0 {
		return nil, fmt.Errorf("图层 %q 缺少嵌入瓦片，请在 Aseprite 中将瓦片集嵌入文件后重新打开。", layer.name)
	}
	if tileset.pixels == nil && tileset.count > 0 {
		tileBytes := int64(tileset.size.X) * int64(tileset.size.Y) * int64(r.depth/8)
		if int64(tileset.count) > int64(aseDataLimit-r.decoded)/tileBytes {
			return nil, errors.New("Aseprite 素材解码后超过 96 MiB。")
		}
		pixels, err := r.decodePixels(tileset.compressed, int(int64(tileset.count)*tileBytes), true)
		if err != nil {
			return nil, err
		}
		tileset.pixels = pixels
	}
	return tileset, nil
}

func (r *aseReader) renderTileCel(cel, placement aseCel, bounds image.Rectangle, palette *[256]color.NRGBA, layer aseLayer, tileset *aseTileset) *image.NRGBA {
	img := image.NewNRGBA(bounds)
	if tileset.count == 0 {
		return img
	}
	opacity := (int(layer.opacity)*int(placement.opacity) + 127) / 255
	stride := r.depth / 8
	w, h := tileset.size.X, tileset.size.Y
	tileBytes := w * h * stride
	start, end := bounds.Min.Sub(placement.position), bounds.Max.Sub(placement.position)
	for row := start.Y / h; row <= (end.Y-1)/h; row++ {
		for col := start.X / w; col <= (end.X-1)/w; col++ {
			offset := (row*cel.size.X + col) * 4
			word := binary.LittleEndian.Uint32(cel.pixels[offset:])
			id := (word & cel.tileBits.id) >> cel.tileBits.shift
			if id >= tileset.count || aseEmptyTile(tileset, id, word) {
				continue
			}
			origin := placement.position.Add(image.Pt(col*w, row*h))
			tileBounds := image.Rectangle{Min: origin, Max: origin.Add(tileset.size)}.Intersect(bounds).Sub(origin)
			tile := tileset.pixels[int(id)*tileBytes : (int(id)+1)*tileBytes]
			flipX := aseTileHasFlag(word, cel.tileBits.flipX)
			flipY := aseTileHasFlag(word, cel.tileBits.flipY)
			diagonal := aseTileHasFlag(word, cel.tileBits.diagonal)
			for y := tileBounds.Min.Y; y < tileBounds.Max.Y; y++ {
				for x := tileBounds.Min.X; x < tileBounds.Max.X; x++ {
					srcX, srcY := x, y
					if flipX {
						srcX = w - 1 - srcX
					}
					if flipY {
						srcY = h - 1 - srcY
					}
					if diagonal {
						srcX, srcY = srcY, srcX
						if srcX >= w || srcY >= h {
							continue
						}
					}
					pixel := (srcY*w + srcX) * stride
					img.SetNRGBA(origin.X+x, origin.Y+y, r.pixelColor(tile[pixel:pixel+stride], palette, layer.background, opacity))
				}
			}
		}
	}
	return img
}

func aseTileHasFlag(word, mask uint32) bool {
	return mask != 0 && word&mask == mask
}

func aseEmptyTile(tileset *aseTileset, id, word uint32) bool {
	if tileset.flags&aseZeroIsEmpty != 0 {
		return id == 0
	}
	return word == ^uint32(0)
}
