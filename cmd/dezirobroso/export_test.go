package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func TestExportTimeoutControlsTheDeadline(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	if _, err := (workspace.Store{Dir: project}).Init(pilot.New()); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "drawing.png")
	args := []string{"export", "-format", "png", "-out", out, "-timeout", "1ns", project}
	if err := runWorkspace(args); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired deadline: got %v", err)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("output on timeout: got %v", err)
	}
	args[6] = "2m"
	if err := runWorkspace(args); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(out); err != nil || info.Size() == 0 {
		t.Fatalf("missing successful PNG: info=%v error=%v", info, err)
	}
}

func TestExportScaledOpenRasterKeepsEditableLayers(t *testing.T) {
	dir := t.TempDir()
	project := pilot.New()
	rev, err := project.Revisions[0].RebuildDrawing(nil, []pilot.Layer{
		{ID: "guide", Name: "参考", ReferenceOnly: true, Marks: []pilot.Mark{
			{ID: "guide-mark", Stage: pilot.Base, Path: "M 0 0 L 20 0 L 20 30 L 0 30 Z", Color: "#ff0000"},
		}},
		{ID: "body", Name: "衣摆", Marks: []pilot.Mark{
			{ID: "shape", Stage: pilot.Base, Path: "M 8 10 L 18 10 Q 24 17 17 25 L 8 25 Z", Color: "#667588"},
		}},
		{ID: "empty", Name: "留白"},
	})
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = rev
	path := filepath.Join(dir, "project")
	if _, err := (workspace.Store{Dir: path}).Init(project); err != nil {
		t.Fatal(err)
	}
	ora := filepath.Join(dir, "drawing.ora")
	if err := runWorkspace([]string{"export", "-format", "ora", "-scale", "3", "-out", ora, path}); err != nil {
		t.Fatal(err)
	}
	doc, err := pilot.OpenORA(ora)
	if err != nil {
		t.Fatal(err)
	}
	layers := doc.Layers()
	if len(layers) != 2 || layers[0].Name != "留白" || layers[1].Name != "衣摆" ||
		layers[1].Offset != image.Pt(24, 30) {
		t.Fatalf("incorrect scaled drawing stack: %+v", layers)
	}
	want, err := pilot.RenderDrawingAtScale(t.Context(), rev, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(ora)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	entry, err := archive.Open("mergedimage.png")
	if err != nil {
		t.Fatal(err)
	}
	defer entry.Close()
	composite, err := png.Decode(entry)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := composite.(*image.NRGBA)
	if !ok || !got.Bounds().Eq(image.Rect(0, 0, rev.Width*3, rev.Height*3)) || !bytes.Equal(got.Pix, want.Pix) {
		t.Fatalf("ORA preview differs from the 3× drawing, bounds %v", composite.Bounds())
	}
}
