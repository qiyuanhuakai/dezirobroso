package petpack_test

import (
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pet"
	"dezirobroso/internal/petpack"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// Opt-in GPU regression for the carried, rubbed and waking reactions of the
// two examples built by the packaging scripts.
func TestCarriedExamples(t *testing.T) {
	dir := os.Getenv("DEZIROBROSO_PICK_EXAMPLES")
	if dir == "" {
		t.Skip("provide DEZIROBROSO_PICK_EXAMPLES and SDK")
	}
	out := os.Getenv("DEZIROBROSO_PICK_OUTPUT")
	cases := []struct {
		name, label string
		x, y        int
		frames      int
		prepare     func(*pet.Mixer, int)
		check       func(*testing.T, int, inochi.Pose)
	}{
		{"shell-notes", "grab", 210, 44, 75, func(m *pet.Mixer, i int) {
			if i == 15 {
				m.Grab()
			}
		}, func(t *testing.T, i int, pose inochi.Pose) {
			if i == 45 && (pose["Hop"][0] < .1 || pose["MouthOpen"][0] < .5 || pose["BlinkLeft"][0] != 0) {
				t.Fatal("carried pose", pose["Hop"], pose["MouthOpen"], pose["BlinkLeft"])
			}
		}},
		{"shell-notes", "drop", 210, 44, 75, func(m *pet.Mixer, i int) {
			switch i {
			case 5:
				m.Grab()
			case 25:
				m.Land()
			}
		}, func(t *testing.T, i int, pose inochi.Pose) {
			if i == 28 && pose["KneeBend"][0] < .8 {
				t.Fatal("landing squash", pose["KneeBend"])
			}
			if i == 74 && (pose["Hop"][0] != 0 || pose["FanOut"][0] > .2) {
				t.Fatal("pet did not settle", pose["Hop"], pose["FanOut"])
			}
		}},
		{"shell-notes", "rub", 210, 44, 70, func(*pet.Mixer, int) {}, func(t *testing.T, i int, pose inochi.Pose) {
			if i == 30 && (pose["BlinkLeft"][0] < .9 || pose["Smile"][0] < .8) {
				t.Fatal("head rub", pose["BlinkLeft"], pose["Smile"])
			}
			if i == 45 && pose["HeartGlow"][0] < .9 {
				t.Fatal("head rub heart", pose["HeartGlow"])
			}
		}},
		{"shell-notes", "wake", 210, 44, 120, func(*pet.Mixer, int) {}, func(t *testing.T, i int, pose inochi.Pose) {
			if i == 66 && pose["MouthOpen"][0] < .8 {
				t.Fatal("waking yawn", pose["MouthOpen"])
			}
			if i == 119 && (pose["Relax"][0] < .9 || pose["BlinkLeft"][0] != 0) {
				t.Fatal("pet did not wake", pose["Relax"], pose["BlinkLeft"])
			}
		}},
		{"shell-notes", "walk", 210, 44, 60, func(m *pet.Mixer, i int) {
			switch i {
			case 5:
				m.Walk(1, false)
			case 45:
				m.Halt()
			}
		}, func(t *testing.T, i int, pose inochi.Pose) {
			// The legs are two-bone joints now: the swinging foot folds its knee
			// while the supporting one stays straight.
			l := pose["Skel::Joint2D::826ad67d-ed97-597e-beb3-158ac75b4576"]
			r := pose["Skel::Joint2D::5bf6cca1-0254-51ea-bd83-efa3e426b820"]
			if i == 10 && (r[1] < 20 || l[1] > 5 || pose["HeadYaw"][0] < .2) {
				t.Fatal("stepping out", r, l, pose["HeadYaw"])
			}
			if i == 14 && (r[0] > -5 || l[0] < 5 || r[1] > 15) {
				t.Fatal("leading foot planted wide", r, l)
			}
			if i == 59 && (pose["Smile"][0] > .3 || r[1] > 15 || l[1] > 15) {
				t.Fatal("pet did not stop walking", pose["Smile"], r, l)
			}
		}},
		{"shell-notes", "blink", 210, 44, 45, func(m *pet.Mixer, i int) {
			if i == 5 {
				m.Blink()
			}
		}, func(t *testing.T, i int, pose inochi.Pose) {
			if i == 4 && pose["SparkGlow"][0] != 0 {
				t.Fatal("no sparkle before the blink", pose["SparkGlow"])
			}
			if i == 9 && (pose["SparkGlow"][0] < .8 || pose["HeartGlow"][0] < .8 || pose["FanOut"][0] < .5 || pose["KneeBend"][0] < .5) {
				t.Fatal("blink effect", pose["SparkGlow"], pose["HeartGlow"], pose["FanOut"], pose["KneeBend"])
			}
			if i == 44 && (pose["SparkGlow"][0] != 0 || pose["HeartGlow"][0] != 0 || pose["FanOut"][0] != 0) {
				t.Fatal("the blink effect must end", pose["SparkGlow"], pose["HeartGlow"], pose["FanOut"])
			}
		}},
		{"tide-light", "tide-walk", 233, 70, 60, func(m *pet.Mixer, i int) {
			switch i {
			case 5:
				m.Walk(-1, false)
			case 45:
				m.Halt()
			}
		}, func(t *testing.T, i int, pose inochi.Pose) {
			if i == 20 && (pose["Wave"][0] < .25 || pose["Smile"][0] < .4) {
				t.Fatal("walking pose", pose["Wave"], pose["Smile"])
			}
			if i == 59 && pose["MouthOpen"][0] > .2 {
				t.Fatal("pet did not stop walking", pose["MouthOpen"])
			}
		}},
		{"tide-light", "tide-grab", 233, 70, 60, func(m *pet.Mixer, i int) {
			if i == 10 {
				m.Grab()
			}
		}, func(t *testing.T, i int, pose inochi.Pose) {
			if i == 40 && (pose["Wave"][0] < .4 || pose["MouthOpen"][0] < .4) {
				t.Fatal("carried pose", pose["Wave"], pose["MouthOpen"])
			}
		}},
		{"tide-light", "tide-drop", 233, 70, 60, func(m *pet.Mixer, i int) {
			switch i {
			case 5:
				m.Grab()
			case 20:
				m.Land()
			}
		}, func(t *testing.T, i int, pose inochi.Pose) {
			if i == 24 && pose["BlinkLeft"][0] < .9 {
				t.Fatal("landing blink", pose["BlinkLeft"])
			}
			if i == 59 && (pose["Wave"][0] > .2 || pose["MouthOpen"][0] > .2) {
				t.Fatal("pet did not settle", pose["Wave"], pose["MouthOpen"])
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name+"/"+c.label, func(t *testing.T) {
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
			take := inochi.Timeline{FPS: 30}
			rubbed := false
			for j := 0; j < c.frames; j++ {
				s := float64(j) / 30
				drive := pet.Drive{Tap: -1, Sleep: c.label == "wake" && j < 35}
				switch c.label {
				case "grab", "drop", "tide-grab", "tide-drop":
					// Carry the pet to the right, then back, then hold still.
					drive.VX = 1.4 * math.Sin(s*2.6)
				case "walk", "tide-walk":
					// A stroll moves the window at a steady pace.
					drive.VX = .25
				}
				c.prepare(&mix, j)
				if c.label == "rub" {
					x := c.x + int(28*math.Sin(s*9))
					started, err := mix.Rub(r, x, c.y, f.Width, 1./30)
					if err != nil {
						t.Fatal(err)
					}
					rubbed = rubbed || started
				}
				f.Pose = mix.Drive(s, 1./30, drive)
				f.Reset = j == 0
				img, err := r.Render(f)
				if err != nil {
					t.Fatal(err)
				}
				c.check(t, j, f.Pose)
				take.Frames = append(take.Frames, inochi.Sample{Pose: f.Pose})
				if out != "" {
					file, err := os.Create(filepath.Join(out, fmt.Sprintf("%s-%02d.png", c.label, j)))
					if err != nil {
						t.Fatal(err)
					}
					err = png.Encode(file, img)
					if e := file.Close(); err != nil || e != nil {
						t.Fatal(err, e)
					}
				}
			}
			if c.label == "rub" && !rubbed {
				t.Fatal("rubbing the hat never started a response")
			}
			audit, err := m.AuditPoses(take)
			if err != nil || audit.Risks != 0 || audit.Triangles == 0 {
				t.Fatalf("carried audit failed: %+v %v", audit, err)
			}
			if out != "" {
				if err = pet.WriteTake(filepath.Join(out, c.label+".json"), take); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
