package pet

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/rigreview"
)

func TestEditableCharacters(t *testing.T) {
	for _, name := range []string{"shell-notes", "tide-light"} {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(filepath.Join("..", "..", "examples", name, "plan.json"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			project, err := pilot.ReadPlan(f)
			if err != nil {
				t.Fatal(err)
			}
			rev := project.Revisions[0]
			var data bytes.Buffer
			if _, err = pilot.WriteInochi(t.Context(), &data, rev, *rev.Rig); err != nil {
				t.Fatal(err)
			}
			audit, err := rigreview.AuditReader(bytes.NewReader(data.Bytes()))
			if err != nil || audit.Risks != 0 || audit.Skipped != 0 || audit.Cells == 0 || audit.Samples != 25*audit.Cells {
				t.Fatal(err, audit)
			}
			model, err := inochi.Decode(data.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			roles, controls := petpack.FromRig(*rev.Rig)
			if err = petpack.Configure(model, roles, controls); err != nil {
				t.Fatal(err)
			}
			if len(controls.Anchors) > 0 {
				neutral := inochi.Pose{}
				model.Anchors.Apply(neutral)
				for _, anchor := range controls.Anchors {
					if neutral[anchor.Driver] != (inochi.Pair{}) {
						t.Fatal("neutral drift", anchor)
					}
				}
				extreme := inochi.Pose{"HeadYaw": {1, 0}, "Breath": {1, 0}, "HeadRoll": {.75, 0}}
				model.Anchors.Apply(extreme)
				for _, anchor := range controls.Anchors {
					v := extreme[anchor.Driver]
					if v == (inochi.Pair{}) || v[0] <= -1 || v[0] >= 1 || v[1] <= -1 || v[1] >= 1 {
						t.Fatal("inactive or saturated anchor", anchor, v)
					}
					model.Anchors.Apply(extreme)
					if extreme[anchor.Driver] != v {
						t.Fatal("feedback drift", v, extreme)
					}
				}
				bad := controls.Anchors[0]
				bad.Weights = []float64{1}
				bad.Vertices = []int{99999}
				if model.BindAnchors([]inochi.Anchor{bad}, roles) == nil {
					t.Fatal("accepted invalid source")
				}
			}
			m, err := NewMixer(model, roles)
			if err != nil || len(m.cloth) == 0 {
				t.Fatal(err)
			}
			moved := false
			for i := range 90 {
				time := float64(i) / 30
				pose := m.Step(time, 1./30, time-.1, 1, -1, i >= 45)
				if err = model.Validate(pose); err != nil {
					t.Fatal(err)
				}
				if i == 12 && !(pose["BlinkLeft"][0] > .9 && pose["BlinkRight"][0] < .1 && pose["Wave"][0] > 0) {
					t.Fatal("missing gesture", pose)
				}
				if i == 89 && (pose["BlinkLeft"][0] != 1 || pose["BlinkRight"][0] != 1 || pose["Wave"][0] != 0) {
					t.Fatal("sleep conflict", pose)
				}
				for key, v := range pose {
					if roles[key] == "ClothVertex" && v != (inochi.Pair{}) {
						moved = true
					}
				}
			}
			if !moved {
				t.Fatal("cloth did not respond")
			}
			pose := m.Step(7, 3, 5, 0, 0, false)
			for key, v := range pose {
				if roles[key] == "ClothVertex" && v != (inochi.Pair{}) {
					t.Fatal("stale cloth after resume", v)
				}
			}
			if err = m.Track(inochi.Timeline{FPS: 30, Frames: []inochi.Sample{{Pose: inochi.Pose{"MouthOpen": {.8, 0}}}}}); err != nil {
				t.Fatal(err)
			}
			for range 15 {
				pose = m.Step(8, 1./30, 3, 0, 0, false)
			}
			if pose["MouthOpen"][0] != .8 {
				t.Fatal("tracking lost", pose)
			}
		})
	}
}
