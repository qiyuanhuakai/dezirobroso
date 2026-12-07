package main

import (
	"context"
	"dezirobroso/internal/inochi"
	"image"
)

// Owned by the render worker. The UI may replace its timeline during a seek,
// so jobs hold the immutable slice they were submitted with.
type stageJob struct {
	view  inochi.Frame
	poses []inochi.Pose
	fps   float32
	index int
}
type replayView struct {
	first           *inochi.Pose
	fps, zoom       float32
	width, height   int
	half, noPhysics bool
}

func (j stageJob) key() replayView {
	if len(j.poses) == 0 {
		return replayView{}
	}
	f := j.view
	return replayView{&j.poses[0], j.fps, f.Zoom, f.Width, f.Height, f.Half, f.NoPhysics}
}

type stageHistory struct {
	key    replayView
	next   int
	used   bool
	recent [6]*image.RGBA
}

// Advance each time step exactly once. Keep a short pixel history to step
// backwards without mutating the SDK. A larger rewind starts with a fresh
// instance, matching Capture including the SDK clock and pendulum state.
// Bound work between UI updates so a newer seek can supersede this one.
func (a *stageModel) evaluate(ctx context.Context, j stageJob) (*image.RGBA, error) {
	h := &a.history
	key := j.key()
	if key.first == nil {
		*h = stageHistory{used: true}
		return a.renderer.Render(j.view)
	}
	if key == h.key && j.index < h.next && h.next-j.index <= len(h.recent) {
		return h.recent[j.index%len(h.recent)], nil
	}
	if key != h.key || j.index < h.next {
		if h.used {
			a.renderer.Close()
			next, err := inochi.Start(ctx, a.model)
			if err != nil {
				return nil, err
			}
			a.renderer = next
		}
		*h = stageHistory{key: key, used: true}
	}
	end := min(j.index+1, h.next+8)
	for h.next < end {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f := j.view
		f.Delta = 1 / j.fps
		f.Reset = h.next == 0
		f.Pose = j.poses[h.next]
		img, err := a.renderer.Render(f)
		if err != nil {
			return nil, err
		}
		h.recent[h.next%len(h.recent)] = img
		h.next++
	}
	if h.next <= j.index {
		return nil, nil
	}
	return h.recent[j.index%len(h.recent)], nil
}
