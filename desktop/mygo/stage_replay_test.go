package main

import (
	"bytes"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petpack"
	"os"
	"path/filepath"
	"testing"
)

func TestWavingReplay(t *testing.T) {
	dir := os.Getenv("DEZIROBROSO_TEST_SHELL_NOTES")
	if dir == "" {
		t.Skip("set DEZIROBROSO_TEST_SHELL_NOTES to the packaged character directory")
	}
	m, err := petpack.Load(filepath.Join(dir, "shell-notes.dzpet"))
	if err != nil {
		t.Fatal(err)
	}
	take, err := inochi.ReadTimeline(filepath.Join(dir, "demo.json"))
	if err != nil {
		t.Fatal(err)
	}
	poses, err := m.Poses(take)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	reference, err := inochi.Start(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	defer reference.Close()
	actor := stageModel{model: m}
	actor.renderer, err = inochi.Start(ctx, m)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { actor.renderer.Close() }()
	job := stageJob{view: inochi.Frame{Width: 324, Height: 360, Zoom: .94}, fps: take.FPS, poses: poses}
	var want [][]byte
	for i := 0; i <= 61; i++ {
		f := job.view
		f.Reset = i == 0
		f.Delta = 1 / take.FPS
		f.Pose = poses[i]
		img, err := reference.Render(f)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, img.Pix)
	}
	for _, i := range []int{0, 20, 21, 28, 28, 28, 27, 29, 58, 59, 61, 20, 21} {
		job.index = i
		for tries := 0; ; tries++ {
			img, err := actor.evaluate(ctx, job)
			if err != nil {
				t.Fatal(err)
			}
			if img == nil && tries < 10 {
				continue
			}
			if img == nil || !bytes.Equal(img.Pix, want[i]) {
				t.Fatalf("different SDK output at frame %d", i+1)
			}
			break
		}
	}
}
