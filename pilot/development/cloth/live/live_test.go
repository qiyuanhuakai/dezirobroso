package main

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
	"time"

	"dezirobroso/internal/cloth"
)

func TestBundleKeepsAllPieceChannelsAndRefreshesValues(t *testing.T) {
	const vertices = 72
	piece := clothPiece{prefix: "drCloth012345abcdef"}
	signals := make([][]byte, 0, vertices*2)
	for i := range vertices {
		for axis := range 2 {
			signals = append(signals, blendMessage(piece.channel(i, axis)))
		}
	}
	packet := appendBundle(nil, signals)
	last := signals[len(signals)-1]
	binary.BigEndian.PutUint32(last[len(last)-4:], math.Float32bits(0.75))
	updated := appendBundle(packet[:0], signals)
	if len(updated) != len(packet) || len(updated) > 65507 || &updated[0] != &packet[0] {
		t.Fatalf("cloth frames must fit one UDP datagram and reuse the packet space, got %d bytes", len(updated))
	}
	if binary.BigEndian.Uint64(updated[8:16]) != 1 {
		t.Fatal("the bundle must use the immediate OSC timetag")
	}
	count := 0
	visit(updated, 0, func(address, tags string, data []byte) {
		name, payload := stringField(data)
		if address != "/VMC/Ext/Blend/Val" || tags != ",sf" || name != piece.channel(count/2, count%2) {
			t.Fatalf("wrong OSC message at %d: %s %s %s", count, address, tags, name)
		}
		want := 0.0
		if count == len(signals)-1 {
			want = 0.75
		}
		if readFloat(payload) != want {
			t.Fatalf("wrong value at %d: got %v, want %v", count, readFloat(payload), want)
		}
		count++
	})
	if count != len(signals) {
		t.Fatalf("got %d messages, want %d", count, len(signals))
	}
}

func TestPieceRefreshComparesWithLastSentPose(t *testing.T) {
	state := liveCloth{piece: singlePiece(defaultRecipe(100, 200))[0],
		signals: [][]byte{blendMessage("moving"), blendMessage("fixed")}, sent: make([]float64, 2)}
	start := time.Unix(100, 0)
	setOffset := func(px float64) {
		msg := state.signals[0]
		binary.BigEndian.PutUint32(msg[len(msg)-4:], math.Float32bits(float32(.5+px/(2*state.piece.MaxOffset))))
	}
	setOffset(0)
	if packet := state.updatePacket(start); len(packet) == 0 || len(state.pending) != 2 {
		t.Fatal("Session must receive the full first pose")
	}
	setOffset(.025)
	if len(state.updatePacket(start.Add(16*time.Millisecond))) > 0 {
		t.Fatal("a subpixel change should not trigger an immediate packet")
	}
	setOffset(.10)
	if packet := state.updatePacket(start.Add(32 * time.Millisecond)); len(packet) == 0 || len(state.pending) != 1 {
		t.Fatal("consecutive small updates must accumulate relative to the pose last sent")
	}
	if packet := state.updatePacket(start.Add(pieceRefreshInterval)); len(packet) == 0 || len(state.pending) != 2 {
		t.Fatal("a stationary pose must still refresh every channel")
	}
	visit([]byte(vmcKeepalive), 0, func(address, tags string, data []byte) {
		if address != "/VMC/Ext/Blend/Apply" || tags != "," || len(data) != 0 {
			t.Fatalf("invalid VMC keepalive: %q %q %v", address, tags, data)
		}
	})
}

func TestClothInputEasesThroughLossAndReconnection(t *testing.T) {
	start := time.Unix(100, 0)
	var head, wind clothInput
	want := func(label string, got, expected float64) {
		t.Helper()
		if math.Abs(got-expected) > 1e-6 {
			t.Fatalf("%s = %g, want %g", label, got, expected)
		}
	}
	want("before any input", wind.at(start), 0)
	wind.receive(.8, start)
	want("first sample", wind.at(start), 0)
	want("midway through startup", wind.at(start.Add(inputRecovery/2)), .4)
	want("short packet gap", wind.at(start.Add(inputHold)), .8)
	reconnect := start.Add(inputHold + inputRelease/2)
	want("midway through release", wind.at(reconnect), .4)
	head.receive(12, reconnect)
	want("fresh head with stale wind", wind.at(start.Add(inputHold+inputRelease)), 0)
	want("independent head settles", head.at(reconnect.Add(inputRecovery)), 12)
	wind.receive(-.6, reconnect)
	want("no jump on reconnect", wind.at(reconnect), .4)
	wind.receive(-.6, reconnect.Add(inputRecovery/3))
	want("fresh samples don't restart recovery", wind.at(reconnect.Add(inputRecovery/2)), -.1)
	want("restored wind", wind.at(reconnect.Add(inputRecovery)), -.6)
}

func TestClothRollReducesNoiseAndTracksDeliberateTilts(t *testing.T) {
	roll := 0.0
	peak := 0.0
	for frame := range 240 {
		second := float64(frame) / 60
		tracking := .34*math.Sin(second*2*math.Pi*3) + .14*math.Sin(second*2*math.Pi*7)
		roll = advanceClothRoll(roll, tracking)
		if frame >= 60 {
			peak = max(peak, math.Abs(roll))
		}
	}
	if peak > .14 {
		t.Fatalf("quiet tracking peak %.3f°", peak)
	}
	for _, target := range []float64{13, -12, 0} {
		for frame := range 120 {
			previous := roll
			roll = advanceClothRoll(roll, target)
			if math.Abs(roll-previous) > 1.000001 {
				t.Fatalf("cloth roll jumped %.3f° toward %.1f° at frame %d", roll-previous, target, frame)
			}
			if frame == 30 && math.Abs(roll-target) > .35 {
				t.Fatalf("roll %.3f° does not follow %.1f° promptly", roll, target)
			}
		}
		if math.Abs(roll-target) > .001 {
			t.Fatalf("roll %.3f° did not settle at %.1f°", roll, target)
		}
	}
}

func TestClothAnchorBoneConfiguration(t *testing.T) {
	config := defaultRecipe(131, 233)
	config.PartID = "ribbon"
	for _, bone := range []string{"", "Head", "Chest", "UpperChest"} {
		config.AnchorBone = bone
		data, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		pieces, err := decodePieces(data)
		if err != nil {
			t.Fatal(err)
		}
		want := bone
		if want == "" {
			want = "Head"
		}
		if got := pieces[0].anchorBone(); got != want {
			t.Fatalf("anchor bone %q resolved to %q, want %q", bone, got, want)
		}
		if pieces[0].channel(41, 0) != "drRibbon041x" || describePieces(pieces)[0].AnchorBone != bone {
			t.Fatalf("channel names or declared configuration changed for %q", bone)
		}
	}
	config.AnchorBone = "LeftHand"
	if err := config.validate(); err == nil {
		t.Fatal("an unsupported anchor bone must be rejected")
	}
}

func TestMultiClothChannelsAreStableAndIndependent(t *testing.T) {
	shawl, tassel := defaultRecipe(214, 259.5), defaultRecipe(69, 112)
	shawl.PartID, tassel.PartID = "shawl", "tassel"
	tassel.Columns, tassel.Rows, tassel.PinnedRows = 4, 9, 6
	tassel.HeadTug, tassel.Wind, tassel.Collider = .9, 110, nil
	config := func(pieces ...recipe) []byte {
		data, err := json.Marshal(struct {
			Version int      `json:"version"`
			Pieces  []recipe `json:"pieces"`
		}{Version: 2, Pieces: pieces})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	pieces, err := decodePieces(config(shawl, tassel))
	if err != nil {
		t.Fatal(err)
	}
	reversed, err := decodePieces(config(tassel, shawl))
	if err != nil {
		t.Fatal(err)
	}
	if pieces[0].channel(57, 0) != reversed[1].channel(57, 0) ||
		pieces[0].channel(57, 0) == pieces[1].channel(57, 0) {
		t.Fatal("each outfit piece needs its own stable channel names")
	}
	if _, err := decodePieces(config(shawl, shawl)); err == nil {
		t.Fatal("repeated motion part was accepted")
	}
	first, err := newLiveCloth(pieces[0])
	if err != nil {
		t.Fatal(err)
	}
	second, err := newLiveCloth(pieces[1])
	if err != nil {
		t.Fatal(err)
	}
	for range 60 {
		a, b := first.step(11, .4), second.step(11, .4)
		if a.PartID != "shawl" || b.PartID != "tassel" {
			t.Fatal("piece identities were lost in frame measurements")
		}
	}
	a, b := first.step(11, .4), second.step(11, .4)
	if math.Abs(a.TipX-b.TipX) < .05 || a.MaxOffset <= 0 || b.MaxOffset <= 0 {
		t.Fatal("live pieces should have independent, visible motion")
	}
	data, err := json.Marshal(shawl)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := decodePieces(data)
	if err != nil || len(legacy) != 1 || legacy[0].channel(57, 0) != "drRibbon057x" {
		t.Fatalf("version 1 configuration lost its original channel names: %v", err)
	}
}

func TestWaistRibbonShearKeepsPinsAndAllowsVisibleSwing(t *testing.T) {
	config := defaultRecipe(214.5, 441.5)
	config.PartID = "waist-ribbon"
	config.Columns, config.Rows, config.PinnedRows = 7, 19, 12
	config.Collider, config.HeadTug, config.Wind, config.Gravity, config.MaxOffset = nil, .16, 150, 460, 24
	stiff, err := newRibbon(config)
	if err != nil {
		t.Fatal(err)
	}
	compliance := .0027
	config.Shear = &compliance
	flexible, err := newRibbon(config)
	if err != nil {
		t.Fatal(err)
	}
	tip := config.vertexCount() - config.Columns + config.Columns/2
	var peak, defaultPeak, previous float64
	for frame := range 400 {
		wind := 0.0
		if frame < 120 {
			wind = .82
		}
		stiff.step(0, wind)
		flexible.step(0, wind)
		now := flexible.offset(tip).X
		peak = max(peak, math.Abs(now))
		defaultPeak = max(defaultPeak, math.Abs(stiff.offset(tip).X))
		if step := math.Abs(now - previous); step > 1.0 {
			t.Fatalf("frame %d moves the tip by %.3f pixels", frame, step)
		}
		previous = now
		measured := flexible.mesh.Measure(cloth.Controls{})
		if measured.PinError != 0 || measured.FlippedFaces != 0 {
			t.Fatalf("frame %d lost pins or flipped triangles: %+v", frame, measured)
		}
	}
	if peak < 4 || peak < 3*defaultPeak || peak >= config.MaxOffset || math.Abs(previous) > .75 {
		t.Fatalf("tear-free swing or settling exceeded its target: peak %.3f, stiff %.3f, final %.3f", peak, defaultPeak, previous)
	}
}

func TestWaistRibbonDampingShortensTheReturnAfterWind(t *testing.T) {
	config := defaultRecipe(214.5, 441.5)
	config.PartID = "waist-ribbon"
	config.Columns, config.Rows, config.PinnedRows = 7, 19, 12
	config.Collider, config.HeadTug, config.Wind, config.Gravity, config.MaxOffset = nil, .16, 150, 460, 24
	compliance := .0027
	config.Shear = &compliance
	baseline, err := newLiveCloth(singlePiece(config)[0])
	if err != nil {
		t.Fatal(err)
	}
	config.Damping = 6
	damped, err := newLiveCloth(singlePiece(config)[0])
	if err != nil {
		t.Fatal(err)
	}
	wind, peak, maximumStep, previous, overshoot := 0.0, 0.0, 0.0, 0.0, 0.0
	lastBaselineMotion, lastDampedMotion := 0, 0
	const release = 144
	for frame := range 420 {
		target := 0.0
		if frame < release {
			target = .73 * (1 - math.Cos(math.Pi*min(1, float64(frame)/21))) / 2
		}
		wind = approach(wind, target, 5.0/60)
		original := baseline.step(0, wind)
		tuned := damped.step(0, wind)
		if tuned.Clipped != 0 {
			t.Fatalf("damped ribbon clipped at frame %d", frame)
		}
		maximumStep = max(maximumStep, math.Abs(previous-tuned.TipX))
		previous = tuned.TipX
		if frame < release {
			peak = max(peak, tuned.TipX)
			continue
		}
		overshoot = min(overshoot, tuned.TipX)
		if math.Abs(original.TipX) > .2 {
			lastBaselineMotion = frame - release + 1
		}
		if math.Abs(tuned.TipX) > .2 {
			lastDampedMotion = frame - release + 1
		}
	}
	if peak < 5 || maximumStep > .3 || overshoot < -.2 ||
		lastDampedMotion > 60 || lastBaselineMotion < 2*lastDampedMotion {
		t.Fatalf("wind release: peak %.3f px, max step %.3f px, overshoot %.3f px, settle %d -> %d frames",
			peak, maximumStep, overshoot, lastBaselineMotion, lastDampedMotion)
	}
	mesh := damped.mesh.mesh.Measure(cloth.Controls{})
	if mesh.PinError != 0 || mesh.FlippedFaces != 0 {
		t.Fatalf("damped ribbon lost pins or flipped triangles: %+v", mesh)
	}
	config.Damping = -1
	if err := config.validate(); err == nil {
		t.Fatal("negative damping was accepted")
	}
}

func TestMovableSleeveRegionsKeepCollarAndCuffsPinned(t *testing.T) {
	config := defaultRecipe(523.5, 345.5)
	config.PartID, config.Columns, config.Rows, config.PinnedRows = "sleeves", 14, 11, 3
	config.Collider, config.HeadTug, config.Wind, config.Gravity = nil, .85, 660, 370
	config.MaxOffset = 6
	stretch, shear := .0006, .008
	config.Stretch, config.Shear = &stretch, &shear
	config.MovableRegions = [][]int{{3, 3, 5, 5}, {2, 5, 4, 7}, {1, 7, 3, 8},
		{9, 3, 11, 5}, {10, 5, 12, 7}, {11, 7, 13, 8}}
	state, err := newLiveCloth(singlePiece(config)[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(state.active) != 20 || len(state.signals) != 40 || state.probe >= 8*config.Columns {
		t.Fatalf("wrong movable sleeve vertices or signals: %v", state.active)
	}
	for _, index := range state.active {
		if col := index % config.Columns; col >= 5 && col <= 8 {
			t.Fatalf("an invisible middle vertex was emitted: %d", index)
		}
	}
	previous := make([]cloth.Point, len(state.active))
	var peak, last, maxStep, roll, wind float64
	for frame := range 360 {
		targetRoll, targetWind := 0.0, 0.0
		if frame < 90 {
			targetRoll, targetWind = 17, .8
		} else if frame < 150 {
			targetRoll, targetWind = -17, -.8
		}
		roll = approach(roll, targetRoll, 1)
		wind = approach(wind, targetWind, 5.0/60)
		measured := state.step(roll, wind)
		peak = max(peak, measured.MaxOffset)
		last = measured.MaxOffset
		for i, v := range state.active {
			point := state.mesh.offset(v)
			maxStep = max(maxStep, point.Sub(previous[i]).Length())
			previous[i] = point
		}
		mesh := state.mesh.mesh.Measure(cloth.Controls{AnchorOffset: cloth.Point{X: state.mesh.anchor}})
		if mesh.PinError != 0 || mesh.FlippedFaces != 0 || mesh.StretchError > .035 {
			t.Fatalf("bad sleeve mesh at frame %d: %+v", frame, mesh)
		}
		if measured.Clipped != 0 {
			t.Fatalf("sleeve motion clipped at frame %d", frame)
		}
	}
	if peak < .15 || last > .05 || maxStep > .6 {
		t.Fatalf("sleeve motion outside its range: peak %.3f, final %.3f, largest step %.3f", peak, last, maxStep)
	}
	t.Logf("sleeve motion peak %.3f px, settled %.3f px, largest step %.3f px", peak, last, maxStep)
	config.MovableRegions = [][]int{{4, 1, 6, 5}}
	if err := config.validate(); err == nil {
		t.Fatal("a movable region intersecting pinned rows was accepted")
	}
}

func TestReadVMCBundleAndHeadRoll(t *testing.T) {
	wind := blendMessage(windSignal)
	binary.BigEndian.PutUint32(wind[len(wind)-4:], math.Float32bits(-.5))
	const target = 17
	a := math.Pi * target / 360
	pose := make([]byte, 28)
	binary.BigEndian.PutUint32(pose[20:24], math.Float32bits(float32(-math.Sin(a))))
	binary.BigEndian.PutUint32(pose[24:28], math.Float32bits(float32(math.Cos(a))))
	head := []byte("/VMC/Ext/Bone/Pos\x00\x00\x00,sfffffff\x00\x00\x00Head\x00\x00\x00\x00")
	// The address is 17 characters and has three bytes of padding.
	head = append(head, pose...)
	seen := 0
	visit(appendBundle(nil, [][]byte{head, wind}), 0, func(address, tags string, data []byte) {
		switch address {
		case "/VMC/Ext/Bone/Pos":
			bone, payload := stringField(data)
			roll, ok := rollDegrees(payload)
			if bone != "Head" || tags != ",sfffffff" || !ok || math.Abs(roll-target) > .001 {
				t.Fatalf("incorrect head sample: %s %s %g", bone, tags, roll)
			}
		case "/VMC/Ext/Blend/Val":
			name, payload := stringField(data)
			if name != windSignal || tags != ",sf" || readFloat(payload) != -.5 {
				t.Fatalf("incorrect wind sample: %s %s", name, tags)
			}
		default:
			t.Fatalf("unexpected message: %q", address)
		}
		seen++
	})
	if seen != 2 {
		t.Fatalf("expected both VMC messages, got %d", seen)
	}
}

func TestShawlConfigPutsContactOnTheOppositeSide(t *testing.T) {
	config := defaultRecipe(214, 259.5)
	config.Columns, config.Rows, config.PinnedRows = 7, 13, 6
	config.Gravity, config.Wind = 342, 760
	config.Collider = &cloth.Capsule{X: -22.3, Top: 126, Bottom: 215, Radius: 22}
	withContact, err := newRibbon(config)
	if err != nil {
		t.Fatal(err)
	}
	if config.firstFree() != 42 || config.freeVertices() != 49 {
		t.Fatalf("unexpected shawl grid: %+v", config)
	}
	config.Collider = nil
	withoutContact, err := newRibbon(config)
	if err != nil {
		t.Fatal(err)
	}
	contacts := 0
	for range 120 {
		contacts += withContact.step(0, -.95)
		withoutContact.step(0, -.95)
	}
	leftEdge := (config.Rows - 3) * config.Columns
	if contacts == 0 || withContact.offset(leftEdge).X <= withoutContact.offset(leftEdge).X {
		t.Fatal("an inward wind should contact the left capsule and limit the edge displacement")
	}
	config.Collider = &cloth.Capsule{X: 3, Top: 126, Bottom: 215, Radius: 22}
	if err := config.validate(); err == nil {
		t.Fatal("a capsule intersecting neutral fabric should be rejected")
	}
}

func TestRibbonHeadHistoryAndContact(t *testing.T) {
	config := defaultRecipe(131, 233)
	moving, err := newRibbon(config)
	if err != nil {
		t.Fatal(err)
	}
	still, err := newRibbon(config)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 26 {
		moving.step(-18*float64(i+1)/26, 0)
		still.step(-18, 0)
	}
	index := config.vertexCount() - config.Columns/2
	before := moving.offset(index).X
	for range 25 {
		moving.step(-18, 0)
		still.step(-18, 0)
	}
	if math.Abs(moving.offset(index).X-before) < .18 || math.Abs(moving.offset(index).X-still.offset(index).X) < .04 {
		t.Fatal("silk position should depend on the motion leading into a held pose")
	}
	contacts := 0
	for range 120 {
		contacts += moving.step(0, .95)
	}
	if contacts == 0 {
		t.Fatal("the wind trial should hit the authoring capsule")
	}
}
