package petimport

import (
	"archive/zip"
	"bytes"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pet"
	"dezirobroso/internal/petpack"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// The external projects are fetched separately, never redistributed in the
// desktop release. Pin the unmodified LFS content and expected feature counts.
func TestOfficialCreatorProjects(t *testing.T) {
	dir := os.Getenv("DEZIROBROSO_TEST_CREATOR_MODELS")
	if dir == "" {
		t.Skip("set DEZIROBROSO_TEST_CREATOR_MODELS to the checked official samples")
	}
	for _, tc := range []struct {
		name, sha                            string
		parts, physics, masks, groups, cubic int
	}{
		{"Aka", "dbf82ffb86d1c761bca883ad37ec1c47487a447f8104290b459ce60aaee81e0f", 76, 19, 22, 0, 0},
		{"Midori", "bfa33997dad3b7b94bca3a0dc61241fd5f2464ed9e3d28381bafc8ad5fcc870a", 81, 20, 24, 8, 14},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			src := filepath.Join(dir, tc.name+".inx")
			original, err := inochi.Open(src)
			if err != nil {
				t.Fatal(err)
			}
			if original.Hash != tc.sha {
				t.Fatal("unexpected model digest")
			}
			tmp := t.TempDir()
			roles := filepath.Join(tmp, "roles.json")
			if err := os.WriteFile(roles, []byte(`{"Head:: Yaw-Pitch":"HeadXY","Head:: Roll":"HeadRoll","Eye:: Right:: Blink":"BlinkRight","Eye:: Left:: Blink":"BlinkLeft","Breath":"Breath"}`), 0600); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(tmp, "pet.dzpet")
			report, err := Import(ctx, src, roles, out)
			if err != nil {
				t.Fatal(err)
			}
			profile := report["compatibility"].(inochi.ImportReport)
			if profile.Nodes["Part"] != tc.parts || profile.Nodes["SimplePhysics"] != tc.physics || profile.Nodes["MeshGroup"] != tc.groups || profile.Masks["Mask"] != tc.masks || profile.Interpolation["Cubic"] != tc.cubic {
				t.Fatalf("profile mismatch %+v", profile.Nodes)
			}
			z, err := zip.OpenReader(out)
			if err != nil {
				t.Fatal(err)
			}
			defer z.Close()
			f, err := z.Open("model.inp")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			before, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			after, err := io.ReadAll(f)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("model byte drift", err)
			}
			packed, controls, err := petpack.Open(out)
			if err != nil {
				t.Fatal(err)
			}
			mixer, err := pet.NewMixer(packed, controls)
			if err != nil {
				t.Fatal(err)
			}
			take, err := mixer.DemoTimeline()
			if err != nil {
				t.Fatal(err)
			}
			a, err := inochi.Start(ctx, original)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			b, err := inochi.Start(ctx, packed)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			changed := 0
			var previous []byte
			compare := func(i int, frame inochi.Frame) []byte {
				x, err := a.Render(frame)
				if err != nil {
					t.Fatal(err)
				}
				y, err := b.Render(frame)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(x.Pix, y.Pix) {
					t.Fatalf("raw vs packed frame %d differs", i)
				}
				return x.Pix
			}
			for i, s := range take.Frames {
				pix := compare(i, inochi.Frame{Width: 288, Height: 320, Zoom: .94, Delta: 1.0 / 30, Reset: i == 0, Pose: s.Pose})
				if previous != nil && !bytes.Equal(previous, pix) {
					changed++
				}
				previous = pix
			}
			if len(take.Frames) != 180 || changed < 150 {
				t.Fatalf("only %d moving frames", changed)
			}
			// Isolate the four assigned directions from autonomous motion.
			f0 := inochi.Frame{Width: 288, Height: 320, Zoom: .94, NoPhysics: true, Reset: true}
			neutral := compare(180, f0)
			for j, xy := range []inochi.Pair{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				f0.Pose = inochi.Pose{"Head:: Yaw-Pitch": xy}
				if bytes.Equal(neutral, compare(181+j, f0)) {
					t.Fatalf("no response at %v", xy)
				}
			}
			t.Logf("%d vertices, %d triangles, 185 equal raw/packed frames, %d motion transitions", profile.Vertices, profile.Triangles, changed)
		})
	}
}
