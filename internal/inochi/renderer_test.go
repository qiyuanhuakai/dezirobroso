package inochi

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestSDK(t *testing.T) {
	root := os.Getenv("INP_TEST_ROOT")
	if root == "" {
		t.Skip("set INP_TEST_ROOT for native SDK integration")
	}
	out := os.Getenv("INP_TEST_OUT")
	if out == "" {
		out = t.TempDir()
	}
	for _, o := range []string{"spring", "petal"} {
		m, e := Open(filepath.Join(root, o, "model.inp"))
		if e != nil {
			t.Fatal(e)
		}
		r, e := Start(context.Background(), m)
		if e != nil {
			t.Fatal(e)
		}
		t.Log(o, r.Bounds, m.Hash)
		var prior []byte
		for i, n := range []float32{0, -1, 1} {
			img, e := r.Render(Frame{Width: 720, Height: 780, Half: true, Delta: 1.0 / 60, Pose: Pose{"头部左右": {n, 0}}})
			if e != nil {
				t.Fatal(e)
			}
			if bytes.Equal(img.Pix, prior) {
				t.Fatal("pose did not change")
			}
			prior = img.Pix
			if img.RGBAAt(360, 300).A < 230 || img.RGBAAt(0, 0).A != 0 {
				t.Errorf("bad framing or alpha: %v %v", img.RGBAAt(360, 300), img.RGBAAt(0, 0))
			}
			f, e := os.Create(filepath.Join(out, o+string(rune('0'+i))+".png"))
			if e != nil {
				t.Fatal(e)
			}
			if e = png.Encode(f, img); e != nil {
				t.Fatal(e)
			}
			f.Close()
		}
		r.Close()
	}
}
