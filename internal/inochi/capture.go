package inochi

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
)

func SavePNG(path string, img image.Image) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	err = enc.Encode(f, img)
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

// Capture renders every sample with a fixed simulation step; only complete
// frame sequences receive a receipt. Comparisons use separate physics states.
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
	f.Delta = 1 / t.FPS
	for j := range t.Frames {
		if err := ctx.Err(); err != nil {
			return rec, err
		}
		var img *image.RGBA
		for i, r := range renderers {
			f.Pose = tracks[i][j]
			f.Reset = j == 0
			next, err := r.Render(f)
			if err != nil {
				return rec, err
			}
			if other == nil {
				img = next
			} else {
				if img == nil {
					img = image.NewRGBA(image.Rect(0, 0, rec.Width, rec.Height))
				}
				draw.Draw(img, next.Bounds().Add(image.Pt(i*f.Width, 0)), next, image.Point{}, draw.Src)
			}
		}
		if err := SavePNG(filepath.Join(out, fmt.Sprintf("%06d.png", j+1)), img); err != nil {
			return rec, err
		}
		rec.Feed.Samples++
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return rec, err
	}
	return rec, os.WriteFile(filepath.Join(out, "capture.json"), data, 0644)
}
