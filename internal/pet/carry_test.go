package pet

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/pilot"
)

func shellNotes(t *testing.T) (*inochi.Model, Mixer) {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "examples", "shell-notes", "plan.json"))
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
	model, err := inochi.Decode(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	roles, controls := petpack.FromRig(*rev.Rig)
	if err = petpack.Configure(model, roles, controls); err != nil {
		t.Fatal(err)
	}
	mixer, err := NewMixer(model, roles)
	if err != nil {
		t.Fatal(err)
	}
	return model, mixer
}

// A carried pet leaves the ground, lands with a squash and stretches awake.
func TestCarriedPet(t *testing.T) {
	model, m := shellNotes(t)
	idle := m.Drive(0, 1./30, Drive{Tap: -1})
	if idle["Hop"][0] != 0 {
		t.Fatal("an idle pet stands on the ground", idle["Hop"])
	}
	m.Walk(1, false)
	for range 10 {
		m.Drive(0, 1./30, Drive{Tap: -1})
	}
	if !m.Walking() {
		t.Fatal("pet should be walking")
	}
	m.Grab()
	if m.Walking() {
		t.Fatal("a picked up pet must stop walking")
	}
	var carried, landed, stretched inochi.Pose
	for i := range 45 {
		pose := m.Drive(float64(i)/30, 1./30, Drive{Tap: -1, VX: 1.2})
		if err := model.Validate(pose); err != nil {
			t.Fatal(err)
		}
		if i == 30 {
			carried = pose
		}
	}
	if carried["Hop"][0] < .1 || carried["MouthOpen"][0] < .5 || carried["BlinkLeft"][0] != 0 {
		t.Fatal("carried pose", carried["Hop"], carried["MouthOpen"], carried["BlinkLeft"])
	}
	if carried["HairDrift"][0] <= idle["HairDrift"][0] {
		t.Fatal("hair must trail a pointer moving right", carried["HairDrift"], idle["HairDrift"])
	}
	// The frame itself swings about the grabbed point in the same direction.
	var swing Swing
	for range 30 {
		swing.Step(1./30, 1.2, true)
	}
	if swing.Angle <= 0 {
		t.Fatal("body must trail a pointer moving right", swing.Angle)
	}
	m.Land()
	squash := float32(0)
	for i := range 60 {
		pose := m.Drive(1.5+float64(i)/30, 1./30, Drive{Tap: -1})
		if err := model.Validate(pose); err != nil {
			t.Fatal(err)
		}
		squash = max(squash, pose["KneeBend"][0])
		landed = pose
	}
	if squash < .8 || landed["Hop"][0] != 0 || landed["KneeBend"][0] > .2 {
		t.Fatal("landing", squash, landed["Hop"], landed["KneeBend"])
	}
	for i := range 40 {
		m.Drive(4+float64(i)/30, 1./30, Drive{Tap: -1, Sleep: true})
	}
	for i := range 80 {
		pose := m.Drive(6+float64(i)/30, 1./30, Drive{Tap: -1})
		stretched = pose
		if i == 36 && pose["MouthOpen"][0] < .8 {
			t.Fatal("waking pet must yawn", pose["MouthOpen"])
		}
	}
	if stretched["Relax"][0] < .9 || stretched["BlinkLeft"][0] != 0 {
		t.Fatal("awake pet", stretched["Relax"], stretched["BlinkLeft"])
	}
}

// The legs are two-bone joints baked from the skeleton, so a walk is read from
// the joint angles: axis 0 is the thigh, axis 1 the shin, and a folded shin is
// the foot leaving the ground.
const (
	rightLeg = "Skel::Joint2D::5bf6cca1-0254-51ea-bd83-efa3e426b820"
	leftLeg  = "Skel::Joint2D::826ad67d-ed97-597e-beb3-158ac75b4576"
)

// Hosts call Walk every frame; the loop must keep advancing.
func TestWalkPerFrame(t *testing.T) {
	model, m := shellNotes(t)
	stepped := false
	for i := range 40 {
		m.Walk(1, false)
		pose := m.Drive(float64(i)/30, 1./30, Drive{Tap: -1})
		if err := model.Validate(pose); err != nil {
			t.Fatal(err)
		}
		if pose[rightLeg][1] > 15 || pose[leftLeg][1] > 15 {
			stepped = true
		}
		if i == 39 && pose["HeadYaw"][0] < .2 {
			t.Fatal("walking pet must look where it goes", pose["HeadYaw"])
		}
	}
	if !stepped {
		t.Fatal("a pet that is told to walk every frame never stepped")
	}
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// A host that moves the pet itself holds the loop at a phase of its choosing.
func TestWalkPhase(t *testing.T) {
	model, m := shellNotes(t)
	var pose inochi.Pose
	settle := func(direction int, phase float64, floating bool) {
		m.WalkPhase(direction, phase, floating)
		for range 12 {
			// The loop holds its phase while the pose fades in.
			pose = m.Drive(0, 1./30, Drive{Tap: -1})
		}
		if err := model.Validate(pose); err != nil {
			t.Fatal(err)
		}
	}
	// Stepping out to the right: at the hand-over the right foot has landed
	// out in front, the left one trails behind, and both are planted.
	settle(1, .5, false)
	if r, l := pose[rightLeg], pose[leftLeg]; r[0] > -8 || l[0] < 8 || r[1] > 5 || l[1] > 5 {
		t.Fatal("phase 0.5 to the right", r, l)
	}
	settle(1, .25, false)
	if r, l := pose[rightLeg], pose[leftLeg]; r[1] < 25 || l[1] > 5 {
		t.Fatal("phase 0.25 must lift the leading foot", r, l)
	}
	// Closing up: the trailing foot is the one in the air.
	settle(1, .75, false)
	if r, l := pose[rightLeg], pose[leftLeg]; l[1] < 25 || r[1] > 5 {
		t.Fatal("phase 0.75 to the right", l, r)
	}
	// Walking left the roles swap, and the body leans and looks left.
	settle(-1, .5, false)
	if r, l := pose[rightLeg], pose[leftLeg]; l[0] > -8 || r[0] < 8 || pose["Lean"][0] <= 0 || pose["HeadYaw"][0] >= 0 {
		t.Fatal("phase 0.5 to the left", l, r, pose["Lean"], pose["HeadYaw"])
	}
	// A floating pet bobs instead of stepping.
	settle(1, .5, true)
	if pose["Hop"][0] < .2 || pose["Hop"][0] > .8 || abs(pose[rightLeg][1]) > 12 {
		t.Fatal("a floating pet only bobs", pose["Hop"], pose[rightLeg])
	}
	if stride, travel := m.WalkMotion(1, false); math.Abs(stride-.1624) > 1e-3 || len(travel) != 3 {
		t.Fatal("declared motion", stride, travel)
	}
	if m.WalkPeriod(1, false) != .7 || m.WalkPeriod(1, true) != 1.6 {
		t.Fatal("walking loop length", m.WalkPeriod(1, false), m.WalkPeriod(1, true))
	}
}

// Appearing somewhere else pops a sparkle and a little squash.
func TestBlink(t *testing.T) {
	model, m := shellNotes(t)
	if pose := m.Drive(0, 1./30, Drive{Tap: -1}); pose["SparkGlow"][0] != 0 {
		t.Fatal("no sparkle before a blink", pose["SparkGlow"])
	}
	m.Blink()
	var pose inochi.Pose
	for range 6 {
		pose = m.Drive(0, 1./30, Drive{Tap: -1})
		if err := model.Validate(pose); err != nil {
			t.Fatal(err)
		}
	}
	if pose["SparkGlow"][0] < .8 || pose["FanOut"][0] < .3 {
		t.Fatal("blink effect", pose["SparkGlow"], pose["FanOut"])
	}
	for range 40 {
		pose = m.Drive(0, 1./30, Drive{Tap: -1})
	}
	if pose["SparkGlow"][0] != 0 || pose["FanOut"][0] != 0 {
		t.Fatal("the blink effect must end", pose["SparkGlow"], pose["FanOut"])
	}
}

// Without an authored stroke the pointer only has to move over the pet.
func TestRubNeedsAnAuthoredPart(t *testing.T) {
	_, m := shellNotes(t)
	if started, err := m.Rub(nil, 10, 10, 400, 1./30); err != nil || started {
		t.Fatal("rub without a renderer", started, err)
	}
}
