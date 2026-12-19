package pet

import (
	"math"
	"os"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

// Both sleeve segments share the elbow pivot. Their ink must be below
// both fills or a black arc will appear inside the bend.
func TestShellNotesSleeveSeam(t *testing.T) {
	f, err := os.Open("../../examples/shell-notes/plan.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	project, err := pilot.ReadPlan(f)
	if err != nil {
		t.Fatal(err)
	}
	rig := project.Revisions[0].Rig
	groups := map[string]pilot.InochiGroup{}
	for _, g := range rig.Groups {
		groups[g.ID] = g
	}
	chainIDs := [][3]string{
		{"0baefce1-7ee0-519c-bc11-481e96bc0a80", "175ee2e6-8368-58f2-91c5-7170daef9fbd", "37e1b6bf-b8b3-5564-b409-952275f14a96"},
		{"5c029bfc-f311-5ee7-aa79-8edcefbb3600", "cba64d42-47b9-55c4-b77b-4da7a05b8f30", "636695f5-44b5-5e7a-8b0c-cf531bfa2d9e"},
	}
	// The eyebrow follows the facial features and stays behind all hair
	// in both the static source and the SDK drawing order.
	order := map[string]int{}
	for i, part := range project.Revisions[0].MotionParts {
		for _, mark := range part.Marks {
			order[mark] = i
		}
	}
	layers := map[string]int{}
	for i, layer := range project.Revisions[0].Layers {
		layers[layer.ID] = i
	}
	for hair, mark := range map[string]string{"fringe": "fringe-shape", "temple-l": "temple-l-01", "temple-r": "temple-r-01"} {
		if order["brow-front-01"] == 0 || layers["brow-front"] == 0 || order["brow-front-01"] >= order[mark] || layers["brow-front"] >= layers[hair] {
			t.Fatal("eyebrow overlaps hair", hair)
		}
	}
	for _, chain := range chainIDs {
		shoulder, elbow, wrist := groups[chain[0]], groups[chain[1]], groups[chain[2]]
		expectedHands := 2
		if shoulder.ID == chainIDs[0][0] {
			expectedHands = 8
			// Relax turns the hand over once. All fingers must change
			// visibility together, opposite to the back of the hand.
			const index = "47762ee2-4449-5b6e-b672-f683feb7527a"
			const back = "c365200e-7391-5ab0-b6a5-896845238d9c"
			faces := map[string][]float32{}
			fingers := map[string]bool{}
			for _, param := range rig.Parameters {
				for _, ch := range param.Channels {
					if !slices.Contains(wrist.Parts, ch.PartID) {
						continue
					}
					if ch.Property == "opacity" {
						if param.Name == "Peek" {
							// Peek hides the whole body, hands included; that
							// is not a hand swap.
							continue
						}
						if param.Name != "Relax" {
							t.Fatalf("%s swaps hand artwork", param.Name)
						}
						faces[ch.PartID] = ch.Values
					}
					if param.Name == "Wave" && ch.Property == "rotate_z" && ch.Values[0] != ch.Values[len(ch.Values)-1] {
						fingers[ch.PartID] = true
					}
				}
			}
			v := faces[back]
			if len(faces) != 8 || !slices.Equal(faces[index], v) || len(v) < 2 || v[0] != 0 || v[len(v)-1] != 1 || !slices.IsSorted(v) {
				t.Fatal("invalid hand turn", v)
			}
			for id, opacity := range faces {
				if id == back || id == index {
					continue
				}
				for i, value := range opacity {
					if value+v[i] != 1 {
						t.Fatal("hand layers out of sync", id, i)
					}
				}
			}
			if len(fingers) != 5 {
				t.Fatal("expected five independently rotating fingers", len(fingers))
			}
		}
		if shoulder.ID == "" || elbow.Parent != shoulder.ID || wrist.Parent != elbow.ID || len(shoulder.Parts) != 2 || len(elbow.Parts) != 2 || len(wrist.Parts) != expectedHands {
			t.Fatalf("broken arm hierarchy %v", chain)
		}
		x, y := float64(elbow.Pivot[0]-shoulder.Pivot[0]), float64(elbow.Pivot[1]-shoulder.Pivot[1])
		length := math.Hypot(x, y)
		lower := math.Hypot(float64(wrist.Pivot[0]-elbow.Pivot[0]), float64(wrist.Pivot[1]-elbow.Pivot[1]))
		if y <= 0 || elbow.Pivot[1] <= wrist.Pivot[1] || lower/length < .8 || lower/length > 1.2 {
			t.Fatal("elbow misplaced", elbow.Name)
		}

		order := map[string]int{}
		for i, part := range project.Revisions[0].MotionParts {
			order[part.ID] = i
		}
		for _, arm := range []pilot.InochiGroup{shoulder, elbow} {
			if order[arm.Parts[1]] >= min(order[shoulder.Parts[0]], order[elbow.Parts[0]]) {
				t.Fatal("sleeve outline overlaps a fill", arm.Name)
			}
		}
		if x > 0 && float64(elbow.Pivot[0])-float64(rig.Rest[elbow.Parts[0]].Crop[0]) > x-27 {
			t.Fatal("shell sleeve crowds torso")
		}
		active := map[string]bool{}
		for _, p := range rig.Parameters {
			for _, c := range p.Channels {
				switch c.PartID {
				case shoulder.Parts[0], shoulder.Parts[1], elbow.Parts[0], elbow.Parts[1]:
					// Peek only hides the body, outline and fill together;
					// the sleeve still must never be moved on its own.
					if c.Property != "opacity" {
						t.Fatal("sleeve moves independently of joint", p.Name)
					}
				case shoulder.ID, elbow.ID, wrist.ID:
					if c.Property != "rotate_z" {
						t.Fatal("joint can slide", p.Name)
					}
					if c.PartID == elbow.ID && c.Values[0] != c.Values[len(c.Values)-1] {
						active[p.Name] = true
					}
				}
			}
			for _, def := range p.Deformations {
				switch def.PartID {
				case shoulder.Parts[0], shoulder.Parts[1], elbow.Parts[0], elbow.Parts[1]:
					t.Fatal("deformation separates ink and fill", p.Name)
				}
			}
		}
		if !active["Wave"] || (x < 0 && !active["Relax"]) || (x > 0 && (!active["Carry"] || !active["Breath"])) {
			t.Fatal("missing elbow motion", elbow.Name)
		}
	}
}
