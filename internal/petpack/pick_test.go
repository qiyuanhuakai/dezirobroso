package petpack_test

import (
	"bytes"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pet"
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/pilot"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Opt-in GPU regression on the two examples built by the packaging scripts.
func TestExamplePicking(t *testing.T) {
	dir := os.Getenv("DEZIROBROSO_PICK_EXAMPLES")
	if dir == "" {
		t.Skip("provide DEZIROBROSO_PICK_EXAMPLES and SDK")
	}
	cases := []struct {
		name, label string
		x, y        int
		part        string
		channel     string
		minimum     float32
	}{
		{"shell-notes", "hat", 210, 44, "b2c157bc-f4f5-5d70-b9ec-b1c106395ce8", "BlinkLeft", .95},
		{"shell-notes", "bow", 146, 94, "086de937-b6e6-5b17-a826-588556eeda9e", "BlinkRight", .95},
		{"shell-notes", "shell", 306, 209, "004ed88b-26ef-50f2-8704-c633ff6e64b1", "HeadRoll", .68},
		{"tide-light", "star", 233, 70, "ad694078-82e7-5189-89d0-21674fc77af6", "Wave", .25},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			path := filepath.Join(dir, c.name, c.name+".dzpet")
			if _, err := os.Stat(path); os.IsNotExist(err) {
				path = filepath.Join(dir, c.name+".dzpet")
			}
			m, roles, err := petpack.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			mix, err := pet.NewMixer(m, roles)
			if err != nil {
				t.Fatal(err)
			}
			r, err := inochi.Start(t.Context(), m)
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			f := inochi.Frame{Width: 432, Height: 480, Zoom: .94, Delta: 1.0 / 30, Reset: true}
			img, err := r.Render(f)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			id, err := r.Pick(c.x, c.y)
			if err != nil || id != pilot.PartNodeID(c.part) || m.HitParts[id] != c.part {
				t.Fatalf("hit %d want %d (%s) err=%v", id, pilot.PartNodeID(c.part), c.part, err)
			}
			t.Logf("pick %s", time.Since(start))
			if id, err = r.Pick(0, 0); err != nil || id != 0 {
				t.Fatalf("corner %d %v", id, err)
			}
			if err = mix.Tap(r, c.x, c.y); err != nil {
				t.Fatal(err)
			}
			f.Reset = false
			f.Delta = 0
			next, err := r.Render(f)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(next.Pix, img.Pix) {
				t.Fatal("pick changed the rendered pose")
			}
			f.Delta = 1.0 / 30
			take := inochi.Timeline{FPS: 30}
			for j := 0; j < 60; j++ {
				s := float64(j) / 30
				f.Pose = mix.Step(s, 1.0/30, s, 0, 0, false)
				next, err = r.Render(f)
				if err != nil {
					t.Fatal(err)
				}
				if j == 12 && (f.Pose[c.channel][0] < c.minimum || c.label == "star" && f.Pose[c.channel][0] > .26) {
					t.Fatalf("unexpected %s %v", c.channel, f.Pose[c.channel])
				}
				take.Frames = append(take.Frames, inochi.Sample{Pose: f.Pose})
				if out := os.Getenv("DEZIROBROSO_PICK_OUTPUT"); out != "" && (j == 12 || j == 18 || os.Getenv("DEZIROBROSO_PICK_SEQUENCE") == "1") {
					file, err := os.Create(filepath.Join(out, fmt.Sprintf("%s-%02d.png", c.label, j)))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(file, next)
					if e := file.Close(); err != nil || e != nil {
						t.Fatal(err, e)
					}
				}
			}
			audit, err := m.AuditPoses(take)
			if err != nil || audit.Risks != 0 || audit.Triangles == 0 {
				t.Fatalf("tap audit failed: %+v %v", audit, err)
			}
			t.Logf("samples=%d", audit.Triangles)
			if out := os.Getenv("DEZIROBROSO_PICK_OUTPUT"); out != "" {
				if err = pet.WriteTake(filepath.Join(out, c.label+".json"), take); err != nil {
					t.Fatal(err)
				}
			}

		})
	}
}
