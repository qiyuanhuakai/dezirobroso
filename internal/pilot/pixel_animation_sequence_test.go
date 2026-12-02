package pilot

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestJoinSequencePreservesPaletteChangesAndIndependentCels(t *testing.T) {
	var frames, chunks, file bytes.Buffer
	var palette [256]color.NRGBA
	palette[1] = color.NRGBA{R: 220, A: 255}
	appendAsepriteLayer(&chunks, "阴影", true)
	appendAsepriteChunk(&chunks, 0x2019, sequencePalette(palette))
	header := asepriteCelHeader(0, 0, image.Point{})
	appendAsepriteChunk(&chunks, 0x2005, append(header[:], 1, 0, 1, 0, 1))
	appendAsepriteFrame(&frames, &chunks, 3, 81)
	chunks.Reset()
	palette[1] = color.NRGBA{G: 190, A: 255}
	appendAsepriteChunk(&chunks, 0x2019, sequencePalette(palette))
	header = asepriteCelHeader(0, 1, image.Pt(1, 1))
	header[6] = 160
	binary.LittleEndian.PutUint16(header[9:], 1)
	appendAsepriteChunk(&chunks, 0x2005, append(header[:], 0, 0))
	appendAsepriteFrame(&frames, &chunks, 2, 119)
	if err := writeAseprite(&file, image.Pt(4, 3), 2, 81, &frames); err != nil {
		t.Fatal(err)
	}
	file.Bytes()[12] = 8
	in := filepath.Join(t.TempDir(), "indexed.aseprite")
	if err := os.WriteFile(in, file.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	src, err := OpenPixelAnimation(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	src.Actions = []PixelAction{{Name: "反向", To: 1, Direction: "reverse"}}
	seq, order, err := src.JoinSequence(t.Context(), "组合", []PixelSequenceSegment{
		{Action: "反向", Repeat: 2}, {FrameRange: []int{2, 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []int{2, 1, 2, 1, 2}) {
		t.Fatalf("unexpected playback order: %v", order)
	}
	raw, _, decoded, err := decodeAseprite(t.Context(), seq.asepriteSource)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := raw.animation(t.Context(), seq.Size, decoded)
	if err != nil {
		t.Fatal(err)
	}
	if !raw.layers[0].locked || len(reopened.Actions) != 1 || reopened.Actions[0].Loop || reopened.Actions[0].To != 4 {
		t.Fatalf("unexpected layer or action: %+v, %+v", raw.layers, reopened.Actions)
	}
	for i, original := range order {
		frame := src.Frames[original-1]
		cel := decoded[i].cels[0]
		if cel.link != -1 || frame.DurationMS != reopened.Frames[i].DurationMS ||
			!bytes.Equal(src.FrameImage(original-1).Pix, reopened.FrameImage(i).Pix) {
			t.Fatalf("frame %d changed its palette, placement, duration or editing independence", i+1)
		}
	}
	if _, _, err := src.JoinSequence(t.Context(), "组合", []PixelSequenceSegment{{Action: "反向", Repeat: 257}}); err == nil {
		t.Fatal("sequences exceeding the openable frame limit must be rejected")
	}
}

func TestSequenceSliceTracksTheEffectiveKeyAcrossReorderedFrames(t *testing.T) {
	var body [15]byte
	binary.LittleEndian.PutUint32(body[:], 2)
	body[12], body[14] = 1, 'a'
	binary.LittleEndian.PutUint32(body[4:], 2) // The keys also carry a pivot.
	payload := append([]byte(nil), body[:]...)
	for _, pair := range [][2]uint32{{1, 3}, {4, 8}} {
		var key [28]byte
		binary.LittleEndian.PutUint32(key[:], pair[0])
		binary.LittleEndian.PutUint32(key[4:], pair[1])
		binary.LittleEndian.PutUint32(key[12:], 1)
		binary.LittleEndian.PutUint32(key[20:], pair[1]+1)
		payload = append(payload, key[:]...)
	}
	result, err := sequenceSlice(payload, []int{6, 1, 3, 4, 6}, 6)
	if err != nil {
		t.Fatal(err)
	}
	if ase32(result) != 4 || len(result) != 15+4*28 {
		t.Fatalf("unexpected slice keys: %v", result)
	}
	for i, want := range [][3]int{{0, 8, 9}, {1, 0, 0}, {2, 3, 4}, {4, 8, 9}} {
		key := result[15+i*28:]
		if got := [3]int{ase32(key), ase32(key[4:]), ase32(key[20:])}; got != want {
			t.Fatalf("slice key %d = %v, want %v", i, got, want)
		}
	}
}
