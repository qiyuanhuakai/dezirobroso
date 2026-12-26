package inochi

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Strip uses one-based frame numbers, matching the stage and PNG filenames.
type Strip struct {
	Path     string          `json:"sheet"`
	Focus    int             `json:"focus"`
	Frames   []int           `json:"frames"`
	Region   image.Rectangle `json:"region"`
	FPS      float32         `json:"fps"`
	Model    string          `json:"model_sha256"`
	Timeline string          `json:"timeline_sha256,omitempty"`
	Controls string          `json:"desktop_controls_sha256,omitempty"`
}

func stripLayout(n, focus int, view Frame, region image.Rectangle) ([]int, image.Point, error) {
	if focus < 1 || focus > n || view.Width < 1 || view.Height < 1 || view.Width > 4096 || view.Height > 4096 || region.Empty() || !region.In(image.Rect(0, 0, view.Width, view.Height)) {
		return nil, image.Point{}, fmt.Errorf("expected frame 1..%d and a positive region inside %dx%d", n, view.Width, view.Height)
	}
	count := min(n, 9)
	start := max(1, min(focus-4, n-count+1))
	frames := make([]int, count)
	for i := range frames {
		frames[i] = start + i
	}
	size := image.Pt(min(3, count)*max(96, region.Dx()), ((count+2)/3)*(region.Dy()+22))
	if size.X*size.Y > 32<<20 {
		return nil, image.Point{}, fmt.Errorf("sheet exceeds 32 megapixels; reduce viewport or crop")
	}
	return frames, size, nil
}

// RenderStrip replays the prefix in an isolated SDK process so cloth and
// pendulums have the same history as a complete capture. No skipped frames
// are presented as an audited capture.
func RenderStrip(ctx context.Context, m *Model, t Timeline, f Frame, focus int, region image.Rectangle, path string) (Strip, error) {
	frames, size, err := stripLayout(len(t.Frames), focus, f, region)
	info := Strip{path, focus, frames, region, t.FPS, m.Hash, t.Hash, m.ControlsHash}
	if err != nil {
		return info, err
	}
	if t.FPS < 4 || t.FPS > 240 {
		return info, fmt.Errorf("invalid replay rate")
	}
	t.Frames = t.Frames[:frames[len(frames)-1]]
	poses, err := m.Poses(t)
	if err != nil {
		return info, err
	}
	r, err := Start(ctx, m)
	if err != nil {
		return info, err
	}
	defer r.Close()
	sheet := image.NewRGBA(image.Rectangle{Max: size})
	frameBuf := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	f.Delta = 1 / t.FPS
	for i, pose := range poses {
		if err := ctx.Err(); err != nil {
			return info, err
		}
		f.Reset = i == 0
		f.Pose = pose
		if i+1 < frames[0] {
			if err := r.Step(ctx, f); err != nil {
				return info, err
			}
			continue
		}
		img, err := r.renderFrameInto(ctx, f, frameBuf)
		if err != nil {
			return info, err
		}
		tile(sheet, img, region, i+1-frames[0], i+1, focus)
	}
	if err := ctx.Err(); err != nil {
		return info, err
	}
	return info, SavePNG(path, sheet)
}

func tile(dst, src *image.RGBA, region image.Rectangle, index, number, focus int) {
	w, h := max(96, region.Dx()), region.Dy()
	at := image.Pt(index%3*w, index/3*(h+22))
	bar := color.RGBA{41, 49, 61, 255}
	if number == focus {
		bar = color.RGBA{0, 112, 105, 255}
	}
	draw.Draw(dst, image.Rect(0, 0, w, 22).Add(at), image.NewUniform(bar), image.Point{}, draw.Src)
	label := font.Drawer{Dst: dst, Src: image.White, Face: basicfont.Face7x13, Dot: fixed.P(at.X+7, at.Y+16)}
	label.DrawString(fmt.Sprintf("#%06d", number))
	to := image.Rectangle{Max: region.Size()}.Add(at.Add(image.Pt((w-region.Dx())/2, 22)))
	draw.Draw(dst, to, src, region.Min, draw.Src)
}
