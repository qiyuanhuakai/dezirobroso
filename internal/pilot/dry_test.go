package pilot

import (
	"bytes"
	"image"
	"image/color"
	"slices"
	"testing"
)

func TestUnavailableDryGeneratorReplaysFrozenGrains(t *testing.T) {
	rev := New().Revisions[0]
	brush := DryBrush{
		Generator: DryGenerator, Random: DryRandom, CoordinateSpace: "document",
		Seed: 77123, GrainsPerStamp: 16, Diameter: 1.4, Opacity: 21000,
		Centers: []DryCenter{{ID: "fold-a", X: 243.5, Y: 503.25, Spread: 9}},
	}
	mark := Mark{ID: "coat-grain", Stage: Shade, Color: "#29413d", Clip: "coat", Dry: &brush}
	layers := []Layer{{ID: "dry-layer", Name: "衣褶颗粒", Marks: []Mark{mark}}}
	rev, err := rev.RebuildDrawing(rev.Shapes, layers)
	if err != nil {
		t.Fatal(err)
	}
	want := renderTest(t, rev)

	// Simulate a saved version whose generator is absent from this runtime.
	brush.Generator = "dry-grain.retired"
	rev.Frozen[0], err = bindOperation(rev, mark, rev.Frozen[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want.Pix, renderTest(t, rev).Pix) {
		t.Fatal("unavailable generator changed frozen pixels")
	}
	if _, err := brush.freeze(mark.ID); err == nil {
		t.Fatal("unavailable generator was used to produce new grains")
	}
}

func TestDryGrainIdentityAndDensity(t *testing.T) {
	brush := DryBrush{
		Generator: DryGenerator, Random: DryRandom, CoordinateSpace: "document",
		Seed: 77123, GrainsPerStamp: 2, Diameter: 1.4, Opacity: 21000,
		Centers: []DryCenter{{ID: "fold-a", X: 243.5, Y: 503.25, Spread: 9}},
	}
	grains, err := brush.freeze("coat-grain")
	if err != nil {
		t.Fatal(err)
	}
	want := DryGrain{CenterID: "fold-a", Slot: 0, X: 63026, Y: 130747, Radius: 120, Opacity: 7498}
	if len(grains) != 2 || grains[0] != want {
		t.Fatalf("unexpected versioned grains: %v", grains)
	}

	brush.Centers = []DryCenter{{ID: "fold-b", X: 254, Y: 502, Spread: 6}, brush.Centers[0]}
	brush.GrainsPerStamp = 4
	dense, err := brush.freeze("coat-grain")
	if err != nil {
		t.Fatal(err)
	}
	if len(dense) != 8 || !slices.Equal(grains, dense[4:6]) {
		t.Fatalf("adding a center and raising density changed earlier samples: %v", dense)
	}
	brush.Epoch++
	reseeded, err := brush.freeze("coat-grain")
	if err != nil {
		t.Fatal(err)
	}
	for i, grain := range reseeded {
		before := dense[i]
		if grain.CenterID != before.CenterID || grain.Slot != before.Slot ||
			(grain.X == before.X && grain.Y == before.Y) {
			t.Fatalf("unexpected reseeded sample change: %v to %v", before, grain)
		}
	}
}

func TestDryGrainCombinesCoverageOpacityAndClip(t *testing.T) {
	const px = 2
	dst := image.NewRGBA64(image.Rect(0, 0, 5, 5))
	mask := image.NewAlpha16(dst.Bounds())
	mask.SetAlpha16(px, px, color.Alpha16{A: 32768})
	grain := DryGrain{X: px*dryGrid + dryGrid/2, Y: px*dryGrid + dryGrid/2, Radius: 96, Opacity: 32768}
	drawDryGrain(dst, mask, grain, 65535, 0, 0)
	if got := dst.RGBA64At(px, px); got != (color.RGBA64{R: 4096, A: 4096}) {
		t.Fatalf("expected four covered subcells, half opacity and half clip: %v", got)
	}
	grain.Radius = 256 // Fully covers the center and overlaps masked-out neighbors.
	dst = image.NewRGBA64(dst.Bounds())
	drawDryGrain(dst, mask, grain, 65535, 0, 0)
	if got := dst.RGBA64At(px, px); got != (color.RGBA64{R: 16384, A: 16384}) {
		t.Fatalf("full geometric coverage used the wrong opacity or clip: %v", got)
	}
	if got := dst.RGBA64At(px+1, px); got != (color.RGBA64{}) {
		t.Fatalf("grain extended outside the mask: %v", got)
	}
}

func TestDryFiberAxisChangePreservesFrozenPlacement(t *testing.T) {
	brush := DryBrush{
		Generator: DryFiberGenerator, Random: DryRandom, CoordinateSpace: "document",
		Seed: 77123, GrainsPerStamp: 3, Diameter: 1.2, Opacity: 21000,
		Centers:   []DryCenter{{ID: "warp", X: 6.5, Y: 6.5, Spread: 1}},
		FiberAxis: "horizontal", FiberAspect: 3,
	}
	horizontal, err := brush.freeze("silk")
	if err != nil {
		t.Fatal(err)
	}
	brush.FiberAxis = "vertical"
	vertical, err := brush.freeze("silk")
	if err != nil {
		t.Fatal(err)
	}
	for i, grain := range horizontal {
		if grain.RadiusX != 3*grain.Radius || grain.RadiusY != 0 {
			t.Fatalf("width of horizontal fiber: %+v", grain)
		}
		grain.RadiusX, grain.RadiusY = grain.RadiusY, grain.RadiusX
		if grain != vertical[i] {
			t.Fatal("changing the fiber axis moved or regenerated the grain")
		}
	}
	if brush.checkFrozen(horizontal) == nil || brush.checkFrozen(vertical) != nil {
		t.Fatal("frozen grains must agree with the prescribed fiber axis")
	}

	dst := image.NewRGBA64(image.Rect(0, 0, 8, 8))
	grain := DryGrain{X: 3*dryGrid + dryGrid/2, Y: 3*dryGrid + dryGrid/2,
		Radius: 96, RadiusX: 384, Opacity: 32768}
	drawDryGrain(dst, nil, grain, 0, 0, 0)
	if dst.RGBA64At(4, 3).A == 0 || dst.RGBA64At(3, 4).A != 0 {
		t.Fatal("fiber coverage must extend along the prescribed axis")
	}
}

func TestAngledDryFiberKeepsTheGrainAndRotatesItsCoverage(t *testing.T) {
	angle := 45.0
	brush := DryBrush{
		Generator: DryAngledFiberGenerator, Random: DryRandom, CoordinateSpace: "document",
		Seed: 77123, GrainsPerStamp: 1, Diameter: 1.2, Opacity: 21000,
		Centers:     []DryCenter{{ID: "grain", X: 3.5, Y: 3.5, Spread: 1}},
		FiberAspect: 4, FiberAngle: &angle,
	}
	down, err := brush.freeze("wood")
	if err != nil {
		t.Fatal(err)
	}
	angle = -45
	up, err := brush.freeze("wood")
	if err != nil {
		t.Fatal(err)
	}
	if down[0].Angle != 45*dryGrid || up[0].Angle != -45*dryGrid || brush.checkFrozen(down) == nil || brush.checkFrozen(up) != nil {
		t.Fatal("the frozen angle must agree with the recipe")
	}
	down[0].Angle = up[0].Angle
	if down[0] != up[0] {
		t.Fatal("changing the angle changed the grain's placement or material")
	}

	grain := DryGrain{X: 3*dryGrid + dryGrid/2, Y: 3*dryGrid + dryGrid/2,
		Radius: 128, RadiusX: 512, Opacity: 32768, Angle: 45 * dryGrid}
	for _, scale := range []int{1, 3} {
		dst := image.NewRGBA64(image.Rect(0, 0, 8*scale, 8*scale))
		drawDryGrain(dst, nil, scaledDryGrain(grain, scale), 0, 0, 0)
		if dst.RGBA64At(4*scale, 4*scale).A == 0 || dst.RGBA64At(4*scale, 2*scale).A != 0 {
			t.Fatalf("fiber coverage must follow the downwards diagonal at scale %d", scale)
		}
	}
}
