package inochi

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func startSkipMockSidecar(t *testing.T, m *Model, magic string, onFrame func(pkt mockFramePacket, idx int, skip bool) []byte) (*Renderer, chan error, *atomic.Int64, *atomic.Int64) {
	t.Helper()
	clientToSrvR, clientToSrvW := io.Pipe()
	srvToClientR, srvToClientW := io.Pipe()
	errCh := make(chan error, 1)
	var skips atomic.Int64
	var draws atomic.Int64

	go func() {
		defer clientToSrvR.Close()
		defer srvToClientW.Close()
		var inpLen uint32
		if err := binary.Read(clientToSrvR, binary.LittleEndian, &inpLen); err != nil {
			errCh <- err
			return
		}
		inp := make([]byte, inpLen)
		if _, err := io.ReadFull(clientToSrvR, inp); err != nil {
			errCh <- err
			return
		}
		if _, err := srvToClientW.Write([]byte(magic)); err != nil {
			errCh <- err
			return
		}
		if err := binary.Write(srvToClientW, binary.LittleEndian, [4]float32{-10, -10, 10, 10}); err != nil {
			errCh <- err
			return
		}
		idx := 0
		for {
			var pkt mockFramePacket
			if err := binary.Read(clientToSrvR, binary.LittleEndian, &pkt); err != nil {
				if err == io.EOF || err == io.ErrClosedPipe {
					errCh <- nil
					return
				}
				errCh <- err
				return
			}
			vals := make([]mockParamValue, pkt.Count)
			for i := range vals {
				if err := binary.Read(clientToSrvR, binary.LittleEndian, &vals[i]); err != nil {
					errCh <- err
					return
				}
			}
			if pkt.Flags&frameFlagSkipReadback != 0 {
				skips.Add(1)
				if onFrame != nil {
					onFrame(pkt, idx, true)
				}
				if err := binary.Write(srvToClientW, binary.LittleEndian, skipReadbackAck); err != nil {
					errCh <- err
					return
				}
			} else {
				draws.Add(1)
				var pix []byte
				if onFrame != nil {
					pix = onFrame(pkt, idx, false)
				} else {
					pix = make([]byte, int(pkt.W)*int(pkt.H)*4)
				}
				if _, err := srvToClientW.Write(pix); err != nil {
					errCh <- err
					return
				}
			}
			idx++
		}
	}()

	r, err := startWithPipes(m, BackendInochi08, clientToSrvW, srvToClientR, func() {
		_ = clientToSrvW.Close()
		_ = srvToClientR.Close()
	})
	if err != nil {
		t.Fatal(err)
	}
	return r, errCh, &skips, &draws
}

func TestDZI7SkipReadbackAndBackwardCompat(t *testing.T) {
	m, err := Decode(buildTestINP(t, stockPayload(nil, nil)))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("dzi7_skips_readback", func(t *testing.T) {
		r, errCh, skips, draws := startSkipMockSidecar(t, m, "DZI7", nil)
		defer r.Close()
		if r.ProtocolVersion != 7 || !r.SupportsSkipReadback() || !r.SupportsDZI6() {
			t.Fatalf("unexpected DZI7 caps: ver=%d skip=%v dzi6=%v", r.ProtocolVersion, r.SupportsSkipReadback(), r.SupportsDZI6())
		}
		for i := 0; i < 4; i++ {
			if err := r.Step(context.Background(), Frame{Width: 16, Height: 16, Reset: i == 0}); err != nil {
				t.Fatalf("Step %d: %v", i, err)
			}
		}
		if _, err := r.Render(Frame{Width: 16, Height: 16}); err != nil {
			t.Fatalf("Render after Step: %v", err)
		}
		r.Close()
		if srvErr := <-errCh; srvErr != nil {
			t.Fatalf("mock err: %v", srvErr)
		}
		if skips.Load() != 4 || draws.Load() != 1 {
			t.Fatalf("expected 4 skips and 1 draw, got skips=%d draws=%d", skips.Load(), draws.Load())
		}
	})

	t.Run("dzi6_graceful_fallback", func(t *testing.T) {
		r, errCh, skips, draws := startSkipMockSidecar(t, m, "DZI6", nil)
		defer r.Close()
		if r.ProtocolVersion != 6 || r.SupportsSkipReadback() {
			t.Fatalf("unexpected DZI6 caps: ver=%d skip=%v", r.ProtocolVersion, r.SupportsSkipReadback())
		}
		for i := 0; i < 3; i++ {
			if err := r.Step(context.Background(), Frame{Width: 8, Height: 8, Reset: i == 0}); err != nil {
				t.Fatalf("DZI6 Step %d: %v", i, err)
			}
		}
		r.Close()
		if srvErr := <-errCh; srvErr != nil {
			t.Fatalf("mock err: %v", srvErr)
		}
		if skips.Load() != 0 || draws.Load() != 3 {
			t.Fatalf("expected 0 skips and 3 fallback draws, got skips=%d draws=%d", skips.Load(), draws.Load())
		}
	})
}

func TestParallelCapturePNG(t *testing.T) {
	m, err := Decode(buildTestINP(t, stockPayload(nil, nil)))
	if err != nil {
		t.Fatal(err)
	}
	r, errCh, _, _ := startSkipMockSidecar(t, m, "DZI7", func(pkt mockFramePacket, idx int, _ bool) []byte {
		pix := make([]byte, int(pkt.W)*int(pkt.H)*4)
		for i := 0; i < len(pix); i += 4 {
			pix[i] = byte(idx * 17)
			pix[i+1] = byte(40 + idx*9)
			pix[i+2] = byte(200 - idx*5)
			pix[i+3] = 255
		}
		return pix
	})
	defer r.Close()

	outDir := filepath.Join(t.TempDir(), "frames")
	if err := os.Mkdir(outDir, 0755); err != nil {
		t.Fatal(err)
	}
	const n = 10
	tracks := [][]Pose{make([]Pose, n)}
	rec := Recording{ModelHash: m.Hash, Width: 16, Height: 12, FPS: 30, Directory: outDir, Dropped: map[string]int{}}
	got, err := captureWithRenderers(context.Background(), []*Renderer{r}, tracks, rec, Frame{Width: 16, Height: 12}, false)
	if err != nil {
		t.Fatalf("captureWithRenderers: %v", err)
	}
	r.Close()
	if srvErr := <-errCh; srvErr != nil {
		t.Fatalf("mock err: %v", srvErr)
	}
	if got.Feed.Samples != n {
		t.Fatalf("expected %d samples, got %d", n, got.Feed.Samples)
	}
	for i := 0; i < n; i++ {
		raw, err := os.ReadFile(filepath.Join(outDir, fmt.Sprintf("%06d.png", i+1)))
		if err != nil {
			t.Fatalf("read frame %d: %v", i+1, err)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("decode frame %d: %v", i+1, err)
		}
		c := color.RGBAModel.Convert(img.At(3, 4)).(color.RGBA)
		want := color.RGBA{byte(i * 17), byte(40 + i*9), byte(200 - i*5), 255}
		if c != want {
			t.Fatalf("frame %d pixel mismatch: got %v want %v", i+1, c, want)
		}
	}
	if _, err := os.Stat(filepath.Join(outDir, "capture.json")); err != nil {
		t.Fatalf("missing capture.json: %v", err)
	}
}

func TestCompositePremulAndBackground(t *testing.T) {
	bg, hasBG, err := ParseBackground("white")
	if err != nil || !hasBG || bg != (color.NRGBA{255, 255, 255, 255}) {
		t.Fatalf("white parse: %v %v %v", bg, hasBG, err)
	}
	bg, hasBG, err = ParseBackground("#102030")
	if err != nil || !hasBG || bg != (color.NRGBA{0x10, 0x20, 0x30, 0xFF}) {
		t.Fatalf("hex parse: %v %v %v", bg, hasBG, err)
	}
	if _, hasBG, err = ParseBackground("transparent"); err != nil || hasBG {
		t.Fatalf("transparent parse: %v %v", hasBG, err)
	}
	if _, _, err = ParseBackground("badcolor"); err == nil {
		t.Fatal("expected error for bad background")
	}

	src := image.NewRGBA(image.Rect(0, 0, 4, 4))
	// Half-opaque pure red premultiplied = (128, 0, 0, 128)
	src.SetRGBA(1, 1, color.RGBA{128, 0, 0, 128})
	// Fully transparent pixel
	src.SetRGBA(2, 1, color.RGBA{0, 0, 0, 0})
	// Fully opaque green
	src.SetRGBA(1, 2, color.RGBA{0, 200, 50, 255})

	dst := make([]byte, 2*2*3)
	CompositePremulToRGB24(src, image.Rect(1, 1, 3, 3), color.NRGBA{255, 255, 255, 255}, dst)
	// (0,0) -> (1,1): 128 + (255*127+127)/255 = 255, 0+127=127, 0+127=127
	if dst[0] != 255 || dst[1] != 127 || dst[2] != 127 {
		t.Fatalf("premul over white mismatch: got %v", dst[:3])
	}
	// (1,0) -> (2,1): pure white
	if dst[3] != 255 || dst[4] != 255 || dst[5] != 255 {
		t.Fatalf("transparent over white mismatch: got %v", dst[3:6])
	}
	// (0,1) -> (1,2): opaque green
	if dst[6] != 0 || dst[7] != 200 || dst[8] != 50 {
		t.Fatalf("opaque mismatch: got %v", dst[6:9])
	}

	rgbaDst := make([]byte, 2*2*4)
	UnpremulToRGBA(src, image.Rect(1, 1, 3, 3), rgbaDst)
	if rgbaDst[0] != 255 || rgbaDst[1] != 0 || rgbaDst[2] != 0 || rgbaDst[3] != 128 {
		t.Fatalf("unpremul mismatch: got %v", rgbaDst[:4])
	}
}

func TestCaptureVideoPipeline(t *testing.T) {
	ffPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	m, err := Decode(buildTestINP(t, stockPayload(nil, nil)))
	if err != nil {
		t.Fatal(err)
	}
	r, errCh, _, _ := startSkipMockSidecar(t, m, "DZI7", func(pkt mockFramePacket, idx int, _ bool) []byte {
		pix := make([]byte, int(pkt.W)*int(pkt.H)*4)
		for y := 0; y < int(pkt.H); y++ {
			for x := 0; x < int(pkt.W); x++ {
				off := (y*int(pkt.W) + x) * 4
				if x >= idx*4 && x < idx*4+24 && y >= 12 && y < 52 {
					pix[off], pix[off+1], pix[off+2], pix[off+3] = 240, 140, 180, 255
				}
			}
		}
		return pix
	})
	defer r.Close()

	outMP4 := filepath.Join(t.TempDir(), "test.mp4")
	tracks := [][]Pose{make([]Pose, 12)}
	rec := VideoRecording{ModelHash: m.Hash, VideoPath: outMP4, FPS: 30}
	got, err := captureVideoWithRenderers(context.Background(), []*Renderer{r}, tracks, rec, Frame{Width: 64, Height: 64}, 64, false, VideoOptions{
		OutputPath:    outMP4,
		Background:    color.NRGBA{255, 255, 255, 255},
		HasBackground: true,
		Codec:         "libx264",
		CRF:           20,
		FFmpegPath:    ffPath,
	})
	if err != nil {
		t.Fatalf("captureVideoWithRenderers: %v", err)
	}
	r.Close()
	if srvErr := <-errCh; srvErr != nil {
		t.Fatalf("mock err: %v", srvErr)
	}
	if got.Frames != 12 || got.Bytes <= 0 || got.Width != 64 || got.Height != 64 {
		t.Fatalf("unexpected video rec: %+v", got)
	}
}
