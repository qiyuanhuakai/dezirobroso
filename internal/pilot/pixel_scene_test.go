package pilot

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestPixelSceneCelPlacementSurvivesAsepriteExport(t *testing.T) {
	dir := t.TempDir()
	sprite := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	red, pink := color.NRGBA{R: 220, A: 255}, color.NRGBA{R: 240, B: 160, A: 255}
	sprite.SetNRGBA(0, 0, red)
	sprite.SetNRGBA(1, 0, pink)
	var buf bytes.Buffer
	if err := png.Encode(&buf, sprite); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "actor.png"), buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "scene.json")
	data := []byte(`{
	  "format":"dezirobroso-pixel-scene-v1","size":[256,144],
	  "layers":["actor"],"poses":{
	    "edge":{"actor":{"png":"actor.png","at":[-1,4]}},
	    "within":{"actor":{"png":"actor.png","at":[40,50]}}
	  },"actions":[{"name":"arrival","loop":false,"frames":[
	    {"pose":"edge","duration_ms":80},{"pose":"within","duration_ms":120}
	  ]}]
	}`)
	if err := os.WriteFile(manifest, data, 0600); err != nil {
		t.Fatal(err)
	}
	p, err := OpenPixelAnimation(t.Context(), manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Scene || p.FrameImage(0).NRGBAAt(0, 4) != pink || p.FrameImage(1).NRGBAAt(40, 50) != red {
		t.Fatal("scene placement or clipping was incorrect")
	}
	buf.Reset()
	if err := p.WriteAseprite(t.Context(), &buf); err != nil {
		t.Fatal(err)
	}
	export := filepath.Join(dir, "scene.aseprite")
	if err := os.WriteFile(export, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenPixelAnimation(t.Context(), export)
	if err != nil {
		t.Fatal(err)
	}
	for i, duration := range []int{80, 120} {
		if restored.Frames[i].DurationMS != duration || !bytes.Equal(p.FrameImage(i).Pix, restored.FrameImage(i).Pix) {
			t.Fatalf("frame %d changed during Aseprite export", i+1)
		}
	}
}
