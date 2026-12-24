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
		axis        int
		minimum     float32
	}{
		{"shell-notes", "hat", 210, 44, "b2c157bc-f4f5-5d70-b9ec-b1c106395ce8", "BlinkLeft", 0, .95},
		{"shell-notes", "bow", 146, 94, "086de937-b6e6-5b17-a826-588556eeda9e", "BlinkRight", 0, .95},
		{"shell-notes", "shell", 306, 209, "004ed88b-26ef-50f2-8704-c633ff6e64b1", "HeadRoll", 0, .68},
		{"shell-notes", "step", 223, 333, "f6b34cae-487c-5a54-aca4-0bdc3738bf5d", "Skel::Joint2D::826ad67d-ed97-597e-beb3-158ac75b4576", 1, 20},
		{"shell-notes", "charm", 258, 298, "de3b61d6-e5f6-5a5e-ad7d-3bba07550d2d", "BlinkLeft", 0, .95},
		{"shell-notes", "cheek", 189, 184, "a7b43070-86a1-58e2-9e4b-4eefff53317b", "HeartGlow", 0, .9},
		{"shell-notes", "kick", 180, 432, "1115ca83-be91-56e8-ad2f-2d6f599e668b", "KickL", 0, .24},
		{"shell-notes", "hop", 241, 436, "72cbaaef-31c1-5825-a1cd-0deefcfe7fce", "Hop", 0, .32},
		{"shell-notes", "point", 138, 226, "fe8a451c-4310-52de-b583-84d8e957b0d3", "Point", 0, .52},
		{"tide-light", "star", 233, 70, "ad694078-82e7-5189-89d0-21674fc77af6", "Wave", 0, .25},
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
			frames := 60
			switch c.label {
			case "step", "cheek", "kick":
				frames = 78
			case "point":
				frames = 90
			}
			for j := 0; j < frames; j++ {
				s := float64(j) / 30
				f.Pose = mix.Step(s, 1.0/30, s, 0, 0, false)
				next, err = r.Render(f)
				if err != nil {
					t.Fatal(err)
				}
				if j == 12 && (f.Pose[c.channel][c.axis] < c.minimum || c.label == "star" && f.Pose[c.channel][0] > .26) {
					t.Fatalf("unexpected %s %v", c.channel, f.Pose[c.channel])
				}
				if c.label == "step" {
					// The legs are two-bone joints now: the planted foot keeps its
					// knee near rest while the stepping foot folds well past the
					// crouch the body dip needs, and both settle at the end.
					l := f.Pose["Skel::Joint2D::826ad67d-ed97-597e-beb3-158ac75b4576"][1]
					r := f.Pose["Skel::Joint2D::5bf6cca1-0254-51ea-bd83-efa3e426b820"][1]
					if (j == 12 && !(l > 20 && r < 5)) || (j == 42 && !(r > 20 && l < 5)) || (j == 76 && (l > 5 || r > 5)) {
						t.Fatalf("unstable foot contact at frame %d: %v %v", j, l, r)
					}
					if j == 23 && f.Pose["HemSwing"][0] < .9 {
						t.Fatal("missing hem follow-through")
					}
				}
				if c.label == "charm" && j == 7 && (f.Pose["CharmSwing"][0] < .8 || f.Pose["HairDrift"][0] > -.7) {
					t.Fatal("missing accessory and hair motion")
				}
				if c.label == "hop" && ((j == 16 && f.Pose["Hop"][0] < .95) || (j >= 23 && f.Pose["Hop"][0] != 0)) {
					t.Fatal("invalid jump or landing", j)
				}
				if c.label == "kick" && f.Pose["KickR"][0] != 0 {
					t.Fatal("support foot lifted", j)
				}
				if c.label == "point" {
					v := f.Pose["Point"][0]
					if f.Pose["Relax"][0] < .8 || (j >= 81 && v != 0) || (j == 30 && (v < .99 || f.Pose["Reach"][0] < .85)) {
						t.Fatal("incorrect pointing pose", j, v)
					}
					if j > 0 {
						prev := take.Frames[j-1].Pose["Point"][0]
						if v-prev > .18 || prev-v > .18 {
							t.Fatal("abrupt index motion", j, prev, v)
						}
					}
				}
				if j >= 51 && (f.Pose["SparkGlow"][0] != 0 || f.Pose["HeartGlow"][0] != 0) {
					t.Fatal("effect reappears during fade", j)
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
