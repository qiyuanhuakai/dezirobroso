package pilot

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenAsepriteTilemapWithLinkedCel(t *testing.T) {
	const tilesetID = 703
	const flipX, flipY, diagonal uint32 = 1 << 31, 1 << 30, 1 << 29
	ink := [5]color.NRGBA{{}, {R: 211, A: 255}, {G: 199, A: 255}, {B: 181, A: 255}, {R: 97, G: 133, A: 255}}
	var chunks, frames bytes.Buffer
	layer := make([]byte, 18)
	layer[0], layer[2], layer[12], layer[16] = 1, 2, 255, 3
	layer = binary.LittleEndian.AppendUint32(append(layer, "map"...), tilesetID)
	const flags = aseExternalTiles | aseEmbeddedTiles | aseZeroIsEmpty
	var tileset [42]byte
	binary.LittleEndian.PutUint32(tileset[:], tilesetID)
	tileset[4], tileset[8], tileset[12], tileset[14] = flags, 2, 2, 2
	// Include a valid embedded copy after the external reference. Tile zero
	// deliberately has visible pixels so its special meaning can be checked.
	var tilePixels []byte
	for _, pixel := range []color.NRGBA{ink[1], ink[1], ink[1], ink[1], ink[1], ink[2], ink[3], ink[4]} {
		tilePixels = append(tilePixels, pixel.R, pixel.G, pixel.B, pixel.A)
	}
	compressedTiles := compressAseTileTest(t, tilePixels)
	tilesetChunk := binary.LittleEndian.AppendUint32(tileset[:], uint32(len(compressedTiles)))
	appendAsepriteChunk(&chunks, 0x2023, append(tilesetChunk, compressedTiles...))
	appendAsepriteChunk(&chunks, 0x2004, layer)
	var grid []byte
	for _, tile := range []uint32{16, 16 | flipX, 16 | flipY, 16 | diagonal, 16 | flipX | flipY | diagonal, 0, 32} {
		grid = binary.LittleEndian.AppendUint32(grid, tile)
	}
	cel := asepriteCelHeader(0, 3, image.Point{})
	cell := append(cel[:], 7, 0, 1, 0, 32, 0)
	for _, mask := range []uint32{0x0000fff0, flipX, flipY, diagonal} {
		cell = binary.LittleEndian.AppendUint32(cell, mask)
	}
	cell = append(cell, make([]byte, 10)...)
	appendAsepriteChunk(&chunks, 0x2005, append(cell, compressAseTileTest(t, grid)...))
	appendAsepriteFrame(&frames, &chunks, 3, 120)
	chunks.Reset()
	link := asepriteCelHeader(0, 1, image.Pt(-1, 0))
	link[6] = 131
	appendAsepriteChunk(&chunks, 0x2005, append(link[:], 0, 0))
	appendAsepriteFrame(&frames, &chunks, 1, 70)
	var file bytes.Buffer
	if err := writeAseprite(&file, image.Pt(14, 2), 2, 120, &frames); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "animation.aseprite")
	if err := os.WriteFile(path, file.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	drawing, err := OpenPixelAnimation(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if len(drawing.Layers) != 1 || drawing.Layers[0] != "map" || drawing.Frames[1].DurationMS != 70 {
		t.Fatalf("unexpected animation: %v %v", drawing.Layers, drawing.Frames[1].DurationMS)
	}
	expected := [2][]int{{1, 2, 2, 1, 3, 4, 1, 3, 4, 2, 0, 0, 0, 0}, {3, 4, 4, 3, 1, 2, 2, 4, 3, 1, 0, 0, 0, 0}}
	for i := range 2 {
		img := drawing.FrameImage(i)
		for y, row := range expected {
			for x := range row {
				var want color.NRGBA
				if x+i < len(row) {
					want = ink[row[x+i]]
				}
				if i == 1 && want.A != 0 {
					want.A = 131
				}
				if got := img.NRGBAAt(x, y); got != want {
					t.Fatalf("frame %d pixel (%d,%d) = %v, want %v", i, x, y, got, want)
				}
			}
		}
	}
	var resaved bytes.Buffer
	if err := drawing.WriteAseprite(t.Context(), &resaved); err != nil || !bytes.Equal(resaved.Bytes(), file.Bytes()) {
		t.Fatalf("saving should preserve embedded tilesets and linked cels: %v", err)
	}
	// Use the same animation with the embedded flag cleared.
	file.Bytes()[128+16+6+4] = aseExternalTiles | aseZeroIsEmpty
	if err := os.WriteFile(path, file.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenPixelAnimation(t.Context(), path); err == nil || !strings.Contains(err.Error(), "缺少嵌入瓦片") {
		t.Fatalf("external-only tileset: %v", err)
	}
}

func compressAseTileTest(t *testing.T, data []byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}
