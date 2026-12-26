package inochi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

func SavePNG(path string, img image.Image) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(f, 64*1024)
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	err = enc.Encode(bw, img)
	if flushErr := bw.Flush(); err == nil {
		err = flushErr
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

type Recording struct {
	ControlsHash string  `json:"desktop_controls_sha256,omitempty"`
	ModelHash    string  `json:"model_sha256"`
	CompareHash  string  `json:"compare_sha256,omitempty"`
	TimelineHash string  `json:"timeline_sha256,omitempty"`
	Runtime      string  `json:"runtime"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	FPS          float32 `json:"fps"`
	Feed         struct {
		Samples int `json:"samples"`
	} `json:"feed"`
	Dropped   map[string]int `json:"dropped"`
	Directory string         `json:"directory"`
}

type pngJob struct {
	index int
	img   *image.RGBA
}

// Capture renders every sample with a fixed simulation step using a pipelined
// multi-core PNG encoder pool with recycled pixel buffers; only complete frame
// sequences receive a receipt. Comparisons use separate physics states.
func Capture(ctx context.Context, m, other *Model, t Timeline, f Frame, out string) (Recording, error) {
	rec := Recording{ControlsHash: m.ControlsHash, ModelHash: m.Hash, TimelineHash: t.Hash, Runtime: "Inochi2D 0.8.7 · offline", Width: f.Width, Height: f.Height, FPS: t.FPS, Directory: out, Dropped: map[string]int{"renderSkippedFrames": 0, "outputSkippedFrames": 0}}
	if len(t.Frames) == 0 || t.FPS < 4 || t.FPS > 240 {
		return rec, fmt.Errorf("invalid replay")
	}
	models := []*Model{m}
	if other != nil {
		models = append(models, other)
		rec.CompareHash = other.Hash
		rec.Width *= 2
	}
	var renderers []*Renderer
	var tracks [][]Pose
	for _, model := range models {
		poses, err := model.Poses(t)
		if err != nil {
			return rec, err
		}
		tracks = append(tracks, poses)
		r, err := Start(ctx, model)
		if err != nil {
			return rec, err
		}
		defer r.Close()
		renderers = append(renderers, r)
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return rec, err
	}
	return captureWithRenderers(ctx, renderers, tracks, rec, f, other != nil)
}

func captureWithRenderers(ctx context.Context, renderers []*Renderer, tracks [][]Pose, rec Recording, f Frame, isCompare bool) (Recording, error) {
	nFrames := len(tracks[0])
	workers := runtime.NumCPU()
	if workers > 8 {
		workers = 8
	}
	if workers < 1 {
		workers = 1
	}
	if workers > nFrames {
		workers = nFrames
	}

	poolSize := workers * 2
	freeBufs := make(chan *image.RGBA, poolSize)
	for i := 0; i < poolSize; i++ {
		freeBufs <- image.NewRGBA(image.Rect(0, 0, rec.Width, rec.Height))
	}
	var subBuf *image.RGBA
	if isCompare {
		subBuf = image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	}

	pctx, pcancel := context.WithCancel(ctx)
	defer pcancel()

	jobs := make(chan pngJob, poolSize)
	var firstErr error
	var errOnce sync.Once
	setErr := func(err error) {
		if err == nil {
			return
		}
		errOnce.Do(func() {
			firstErr = err
			pcancel()
		})
	}

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if pctx.Err() == nil {
					if err := SavePNG(filepath.Join(rec.Directory, fmt.Sprintf("%06d.png", job.index+1)), job.img); err != nil {
						setErr(err)
					}
				}
				freeBufs <- job.img
			}
		}()
	}

	f.Delta = 1 / rec.FPS
	for j := 0; j < nFrames; j++ {
		if err := pctx.Err(); err != nil {
			setErr(err)
			break
		}
		var img *image.RGBA
		select {
		case img = <-freeBufs:
		case <-pctx.Done():
			setErr(pctx.Err())
		}
		if img == nil {
			break
		}
		ok := true
		for i, r := range renderers {
			f.Pose = tracks[i][j]
			f.Reset = j == 0
			if !isCompare {
				if _, err := r.renderFrameInto(pctx, f, img); err != nil {
					setErr(err)
					ok = false
					break
				}
			} else {
				next, err := r.renderFrameInto(pctx, f, subBuf)
				if err != nil {
					setErr(err)
					ok = false
					break
				}
				draw.Draw(img, next.Bounds().Add(image.Pt(i*f.Width, 0)), next, image.Point{}, draw.Src)
			}
		}
		if !ok {
			freeBufs <- img
			break
		}
		select {
		case jobs <- pngJob{index: j, img: img}:
			rec.Feed.Samples++
		case <-pctx.Done():
			freeBufs <- img
			setErr(pctx.Err())
		}
	}
	close(jobs)
	wg.Wait()

	if firstErr != nil {
		return rec, firstErr
	}
	if err := ctx.Err(); err != nil {
		return rec, err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return rec, err
	}
	return rec, os.WriteFile(filepath.Join(rec.Directory, "capture.json"), data, 0644)
}
