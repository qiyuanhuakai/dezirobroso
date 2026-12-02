package pilot

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
)

func TestAsepriteFrameCopyPreservesLinkedFramesAndOffCanvasPixels(t *testing.T) {
	var chunks, frames, file bytes.Buffer
	appendAsepriteLayer(&chunks, "手套", false)
	appendAsepriteTags(&chunks, []PixelAction{{Name: "跑步", From: 0, To: 2, Loop: true}})
	cel := image.NewNRGBA(image.Rect(-1, 0, 1, 1))
	outside, red := color.NRGBA{G: 128, A: 255}, color.NRGBA{R: 240, A: 255}
	cel.SetNRGBA(-1, 0, outside)
	cel.SetNRGBA(0, 0, red)
	appendAsepriteCel(&chunks, cel, 0)
	appendAsepriteFrame(&frames, &chunks, 3, 95)
	for i := 1; i <= 2; i++ {
		chunks.Reset()
		link := asepriteCelHeader(0, 1, image.Pt(i, 0))
		appendAsepriteChunk(&chunks, 0x2005, binary.LittleEndian.AppendUint16(link[:], uint16(i-1)))
		appendAsepriteFrame(&frames, &chunks, 1, uint16(100+i))
	}
	if err := writeAseprite(&file, image.Pt(4, 3), 3, 95, &frames); err != nil {
		t.Fatal(err)
	}
	open := func(name string, data []byte) *PixelAnimation {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		animation, err := OpenPixelAnimation(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		return animation
	}
	drawing := open("source.aseprite", file.Bytes())
	project, err := drawing.FrameProject(t.Context(), 1, 3, "光线调整")
	if err != nil {
		t.Fatal(err)
	}
	var noop bytes.Buffer
	if _, err := drawing.WriteAsepriteFrameCopy(t.Context(), &noop, 1, project.Revisions[0]); err != nil || !bytes.Equal(noop.Bytes(), file.Bytes()) {
		t.Fatalf("no-op write-back should preserve source bytes: %v", err)
	}
	rev := project.Revisions[0]
	rev.Layers[0].Marks[0].Color = "#0000fa"
	rev.Frozen = nil
	if err := rev.freezeAll(); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	report, err := drawing.WriteAsepriteFrameCopy(t.Context(), &output, 1, rev)
	if err != nil || report.MaterializedLinks != 1 || len(report.ChangedLayers) != 1 {
		t.Fatalf("expected exactly one direct link detached: %+v, %v", report, err)
	}
	result := open("changed.aseprite", output.Bytes())
	if result.FrameImage(0).NRGBAAt(0, 0) != (color.NRGBA{B: 250, A: 255}) {
		t.Fatal("edited pixel was not saved")
	}
	for i := 1; i <= 2; i++ {
		if !bytes.Equal(result.FrameImage(i).Pix, drawing.FrameImage(i).Pix) || result.Frames[i].DurationMS != drawing.Frames[i].DurationMS {
			t.Fatalf("frame %d changed when editing its referenced frame", i+1)
		}
	}
	if len(result.Actions) != 1 || result.Actions[0] != drawing.Actions[0] {
		t.Fatalf("action changed: %+v", result.Actions)
	}
	_, _, savedFrames, err := decodeAseprite(t.Context(), output.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if got := savedFrames[0].cels[0]; got.position.X != -1 || !bytes.Equal(got.pixels[:4], []byte{0, 128, 0, 255}) {
		t.Fatal("off-canvas sprite data was lost")
	}
	if savedFrames[1].cels[0].link != -1 || savedFrames[2].cels[0].link != 1 {
		t.Fatal("links not directly affected must remain links")
	}
}
