package pixel

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pixeltool"
)

func TestEaseLerpTransitHermite(t *testing.T) {
	if Ease(-1) != 0 || Ease(0) != 0 || Ease(1) != 1 || Ease(2) != 1 {
		t.Fatalf("Ease boundary mismatch")
	}
	if math.Abs(Ease(0.5)-0.5) > 1e-9 {
		t.Fatalf("Ease(0.5) = %v, want 0.5", Ease(0.5))
	}
	if Lerp(10, 20, 0.25) != 12.5 {
		t.Fatalf("Lerp mismatch")
	}
	if Transit(0, 1, 5, 10, 50) != 10 || Transit(6, 1, 5, 10, 50) != 50 {
		t.Fatalf("Transit clamp mismatch")
	}
	if math.Abs(Transit(3, 1, 5, 10, 50)-30) > 1e-6 {
		t.Fatalf("Transit midpoint = %v, want 30", Transit(3, 1, 5, 10, 50))
	}
	if math.Abs(Hermite(0, 10, 0, 0, 0, 1)-0) > 1e-9 || math.Abs(Hermite(0, 10, 0, 0, 1, 1)-10) > 1e-9 {
		t.Fatalf("Hermite endpoint mismatch")
	}
}

func TestCelPlacementAndSplit(t *testing.T) {
	body, eyes := syntheticPeachSprite()
	ll, rl := SplitLegs(body)
	if _, ok := GetBBox(ll); !ok {
		t.Fatal("left leg cel empty")
	}
	if _, ok := GetBBox(rl); !ok {
		t.Fatal("right leg cel empty")
	}
	le, re := SplitEyes(eyes)
	if _, ok := GetBBox(le); !ok {
		t.Fatal("left eye cel empty")
	}
	if _, ok := GetBBox(re); !ok {
		t.Fatal("right eye cel empty")
	}
	placed := Place(ll, Pt{2, -1})
	if placed.Rect.Dx() != ChibiSize.X || placed.Rect.Dy() != ChibiSize.Y {
		t.Fatalf("unexpected placed size: %v", placed.Rect.Size())
	}
	bent := FlexibleCel(ll, 58, 2, 1)
	if _, ok := GetBBox(bent); !ok {
		t.Fatal("flexible cel empty")
	}
	leg, boot := PlantedLeg(ll, NewRGBA(47, 70), -1, 1, 0)
	if leg.Rect.Size() != boot.Rect.Size() {
		t.Fatalf("planted leg/boot size mismatch")
	}
}

func TestSleeveSplitAndPose(t *testing.T) {
	body, eyes := syntheticPeachSprite()
	_, _, trunk, sleeves, _, _ := separatedFromImages(body, eyes)
	arm := SplitArm(body, trunk, sleeves[0], 0)
	if arm.Cap == nil || arm.Puff == nil || arm.Palm == nil {
		t.Fatal("split arm returned nil part")
	}
	h, s := arm.Pose(ArmAngles["high"])
	if _, ok := GetBBox(h); !ok {
		t.Fatal("posed hand empty")
	}
	if _, ok := GetBBox(s); !ok {
		t.Fatal("posed sleeve empty")
	}
}

func TestStoryShotsAndCreekWater(t *testing.T) {
	if len(Shots) != 8 {
		t.Fatalf("got %d shots, want 8", len(Shots))
	}
	totalFrames := 0
	for _, sh := range Shots {
		if sh.Name == "" || sh.Frames <= 0 {
			t.Fatalf("invalid shot: %+v", sh)
		}
		totalFrames += sh.Frames
	}
	if totalFrames != 750 {
		t.Fatalf("got %d total frames, want 750", totalFrames)
	}
	if InsideWater(0, 50) {
		t.Fatal("above creek start should not be water")
	}
	cy := CreekCenter(130)
	if !InsideWater(cy, 130) {
		t.Fatalf("expected water at creek center (%.1f, 130)", cy)
	}
	// Center of stone 0 must not be water.
	st := CreekStones[0]
	if InsideWater(st.X, st.Y) {
		t.Fatalf("stone center (%.1f, %.1f) should not be water", st.X, st.Y)
	}
}

func TestReadActorRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "actor.aseprite")
	img := NewRGBA(8, 8)
	FillRect(img, 1, 1, 4, 4, MustHex("#ff88aa"))
	frames := []ActorFrame{{"body": {Img: img, At: Pt{2, 3}}}}
	if err := writeAsepriteActor(path, Pt{16, 16}, []string{"body"}, frames); err != nil {
		t.Fatalf("writeAsepriteActor: %v", err)
	}
	sz, got, err := ReadActor(path)
	if err != nil {
		t.Fatalf("ReadActor: %v", err)
	}
	if sz != (Pt{16, 16}) || len(got) != 1 {
		t.Fatalf("unexpected header: %v %d", sz, len(got))
	}
	cp, ok := got[0]["body"]
	if !ok || cp.At != (Pt{2, 3}) || !ImageBytesEqual(cp.Img, img) {
		t.Fatalf("roundtrip cel mismatch")
	}
}

func TestWAVHeaderAndLength(t *testing.T) {
	dir := t.TempDir()
	wavPath := filepath.Join(dir, "test.wav")
	durs := []float64{1.0, 1.0, 1.0, 1.0, 0.5, 0.5, 0.5, 0.5}
	if err := Soundtrack(wavPath, durs, []Footstep{{At: 0.2, Pan: 0, Shot: 0}}, DefaultSoundOptions()); err != nil {
		t.Fatalf("Soundtrack: %v", err)
	}
	data, err := os.ReadFile(wavPath)
	if err != nil {
		t.Fatalf("read wav: %v", err)
	}
	if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		t.Fatalf("bad RIFF/WAVE header")
	}
	rate := binary.LittleEndian.Uint32(data[24:28])
	channels := binary.LittleEndian.Uint16(data[22:24])
	if rate != SoundRate || channels != 2 {
		t.Fatalf("unexpected format rate=%d ch=%d", rate, channels)
	}
	wantBytes := 44 + int(math.Round(6.0*SoundRate))*2*2
	if len(data) != wantBytes {
		t.Fatalf("wav length = %d, want %d", len(data), wantBytes)
	}
}

func TestGenerateLanternRabbit(t *testing.T) {
	dir := t.TempDir()
	if err := GenerateLanternRabbit(dir); err != nil {
		t.Fatalf("GenerateLanternRabbit: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "lantern-rabbit.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc pixeltool.GridDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Format != "dezirobroso-pixel-grid-v1" || len(doc.Layers) != 2 {
		t.Fatalf("unexpected doc: format=%s layers=%d", doc.Format, len(doc.Layers))
	}
	if len(doc.Layers[0].Rows) != LanternRabbitSize.Y {
		t.Fatalf("row count = %d, want %d", len(doc.Layers[0].Rows), LanternRabbitSize.Y)
	}
}

func TestGeneratePeachChibiAnimation(t *testing.T) {
	dir := t.TempDir()
	if err := GeneratePeachChibiAnimation(dir); err != nil {
		t.Fatalf("GeneratePeachChibiAnimation: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "timeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["format"] != pixeltool.AnimationFormat {
		t.Fatalf("format = %v, want %s", doc["format"], pixeltool.AnimationFormat)
	}
}

func TestGeneratePeachFairyWalk(t *testing.T) {
	dir := t.TempDir()
	if err := GeneratePeachFairyWalk(dir); err != nil {
		t.Fatalf("GeneratePeachFairyWalk: %v", err)
	}
	for _, f := range []string{"poses.json", "pose-00.json", "pose-08.json", "步态八帧.png"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
	}
}

func TestGeneratePeachFairyJump(t *testing.T) {
	dir := t.TempDir()
	if err := GeneratePeachFairyJump(dir); err != nil {
		t.Fatalf("GeneratePeachFairyJump: %v", err)
	}
	for _, f := range []string{"poses.json", "pose-00.json", "pose-14.json", "起跳逐帧.png"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
	}
}

func TestGeneratePeachSleeves(t *testing.T) {
	dir := t.TempDir()
	if err := GeneratePeachSleeves(dir); err != nil {
		t.Fatalf("GeneratePeachSleeves: %v", err)
	}
	for _, f := range []string{"sleeves-rest.png", "sleeves-low.png", "sleeves-wide.png", "sleeves-high.png"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
	}
}

func TestGeneratePeachLiveCheer(t *testing.T) {
	dir := t.TempDir()
	if err := GeneratePeachLiveCheer(dir); err != nil {
		t.Fatalf("GeneratePeachLiveCheer: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "timeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["format"] != pixeltool.AnimationFormat {
		t.Fatalf("format = %v", doc["format"])
	}
}

func TestGeneratePeachStoryCreek(t *testing.T) {
	dir := t.TempDir()
	if err := GeneratePeachStoryCreek(dir); err != nil {
		t.Fatalf("GeneratePeachStoryCreek: %v", err)
	}
	for _, f := range []string{"creek-wide.png", "creek-close.png", "creek-surface.png", "creek-ripple.png"} {
		img, err := LoadPNG(filepath.Join(dir, f))
		if err != nil {
			t.Fatalf("load %s: %v", f, err)
		}
		if img.Rect.Dx() != CreekSize.X || img.Rect.Dy() != CreekSize.Y {
			t.Fatalf("%s size = %v, want %v", f, img.Rect.Size(), CreekSize)
		}
	}
}

func TestGeneratePeachStory(t *testing.T) {
	dir := t.TempDir()
	if err := GeneratePeachStory(dir); err != nil {
		t.Fatalf("GeneratePeachStory: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "拾春.scene.json"))
	if err != nil {
		t.Fatal(err)
	}
	var scene SceneJSON
	if err := json.Unmarshal(raw, &scene); err != nil {
		t.Fatal(err)
	}
	if scene.Format != "dezirobroso-pixel-scene-v1" || len(scene.Actions) != 3 || len(scene.Poses) != 750 {
		t.Fatalf("unexpected scene: fmt=%s actions=%d poses=%d", scene.Format, len(scene.Actions), len(scene.Poses))
	}
}

func TestGeneratePeachStoryRecut(t *testing.T) {
	dir := t.TempDir()
	if err := GeneratePeachStoryRecut(dir); err != nil {
		t.Fatalf("GeneratePeachStoryRecut: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "拾春-修订版.scene.json"))
	if err != nil {
		t.Fatal(err)
	}
	var scene SceneJSON
	if err := json.Unmarshal(raw, &scene); err != nil {
		t.Fatal(err)
	}
	if scene.Format != "dezirobroso-pixel-scene-v1" || len(scene.Actions) != 8 || len(scene.Poses) != 750 {
		t.Fatalf("unexpected recut: fmt=%s actions=%d poses=%d", scene.Format, len(scene.Actions), len(scene.Poses))
	}
	if _, err := os.Stat(filepath.Join(dir, scene.Soundtrack)); err != nil {
		t.Fatalf("missing soundtrack: %v", err)
	}
}

func TestGeneratePeachStoryPolish(t *testing.T) {
	dir := t.TempDir()
	if err := GeneratePeachStoryPolish(dir); err != nil {
		t.Fatalf("GeneratePeachStoryPolish: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "拾春-定稿.scene.json"))
	if err != nil {
		t.Fatal(err)
	}
	var scene SceneJSON
	if err := json.Unmarshal(raw, &scene); err != nil {
		t.Fatal(err)
	}
	if scene.Format != "dezirobroso-pixel-scene-v1" || scene.Size != [2]int{640, 360} || len(scene.Actions) != 8 {
		t.Fatalf("unexpected polish scene: %+v", scene.Size)
	}
	if _, err := os.Stat(filepath.Join(dir, "motion-audit.json")); err != nil {
		t.Fatalf("missing motion-audit.json: %v", err)
	}
}

func TestGenerateSoundtrack(t *testing.T) {
	dir := t.TempDir()
	if err := GenerateSoundtrack(dir); err != nil {
		t.Fatalf("GenerateSoundtrack: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, "拾春-声音.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() <= 44 {
		t.Fatalf("wav too small: %d", info.Size())
	}
}

func BenchmarkShorelinePlate(b *testing.B) {
	cam := Camera{121, 0, 1}
	for i := 0; i < b.N; i++ {
		_ = ShorelinePlate(cam, false)
	}
}

func BenchmarkGroundSet(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_ = GroundSet(0, true)
	}
}

func BenchmarkSynthesizeSoundtrack(b *testing.B) {
	durs := []float64{2.0, 2.0, 2.0, 2.0, 1.0, 1.0, 1.0, 1.0}
	steps := []Footstep{{At: 0.5, Pan: -0.2, Shot: 0}, {At: 2.3, Pan: 0.2, Shot: 1}}
	opts := DefaultSoundOptions()
	for i := 0; i < b.N; i++ {
		_ = SynthesizeSoundtrack(durs, steps, opts)
	}
}
