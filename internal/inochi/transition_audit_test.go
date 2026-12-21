package inochi

import (
	"encoding/binary"
	"image"
	"image/color"
	"strings"
	"testing"
)

func drawBox(img *image.NRGBA, x0, y0, x1, y1 int, col color.NRGBA) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			img.SetNRGBA(x, y, col)
		}
	}
}

func TestTransitionAuditCatchesPopAndDoubleContour(t *testing.T) {
	w, h := 120, 120
	crop := image.Rect(0, 0, w, h)

	// 1. Smooth sliding bar -> should PASS with low pop_ratio & edge_inflation ~1.0!
	smooth := make([]*image.NRGBA, 12)
	for i := range smooth {
		im := image.NewNRGBA(crop)
		drawBox(im, 20+i*4, 30, 50+i*4, 90, color.NRGBA{240, 210, 200, 255})
		smooth[i] = im
	}
	repSmooth, err := AuditTransitionImages(smooth, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	if repSmooth.Status != "pass" {
		t.Fatalf("expected smooth slide to PASS, got %s (pop=%.2f, infl=%.2f, findings=%+v)",
			repSmooth.Status, repSmooth.PopRatio, repSmooth.PeakEdgeInflation, repSmooth.Findings)
	}

	// 2. Double-contour crossfade (two offset bars visible simultaneously at midpoint!) -> must catch DOUBLE_CONTOUR!
	ghost := make([]*image.NRGBA, 11)
	for i := range ghost {
		im := image.NewNRGBA(crop)
		if i <= 6 {
			drawBox(im, 15, 30, 45, 90, color.NRGBA{240, 210, 200, 255})
		}
		if i >= 4 {
			drawBox(im, 70, 30, 100, 90, color.NRGBA{240, 210, 200, 255})
		}
		ghost[i] = im
	}
	repGhost, err := AuditTransitionImages(ghost, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	if repGhost.Status == "pass" || repGhost.PeakEdgeInflation < 1.5 {
		t.Fatalf("expected double-contour crossfade to FAIL with edge inflation >1.5, got status=%s infl=%.2f",
			repGhost.Status, repGhost.PeakEdgeInflation)
	}

	// 3. Additive double-limb (old limb never disappears while a second limb appears -> sleeve clipping!)
	dbl := make([]*image.NRGBA, 8)
	for i := range dbl {
		im := image.NewNRGBA(crop)
		drawBox(im, 20, 20, 50, 100, color.NRGBA{240, 210, 200, 255}) // unhidden old sleeve!
		if i >= 4 {
			drawBox(im, 55, 20, 85, 95, color.NRGBA{255, 225, 210, 255}) // new bent limb shoots out beside it!
		}
		dbl[i] = im
	}
	repDbl, err := AuditTransitionImages(dbl, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	foundAdd := false
	for _, f := range repDbl.Findings {
		if f.Code == "FAIL_ADDITIVE_DOUBLE_LIMB" {
			foundAdd = true
		}
	}
	if !foundAdd {
		t.Fatalf("expected FAIL_ADDITIVE_DOUBLE_LIMB, got findings=%+v", repDbl.Findings)
	}

	// 4. Limb thickness mismatch (30px old arm replaced by skinny 12px arm!)
	skinny := make([]*image.NRGBA, 8)
	for i := range skinny {
		im := image.NewNRGBA(crop)
		if i < 4 {
			drawBox(im, 15, 20, 47, 100, color.NRGBA{240, 210, 200, 255}) // 32px thick old arm
		} else {
			drawBox(im, 70, 20, 82, 100, color.NRGBA{240, 210, 200, 255}) // 12px skinny swapped arm
		}
		skinny[i] = im
	}
	repSkinny, err := AuditTransitionImages(skinny, crop, "")
	if err != nil {
		t.Fatal(err)
	}
	foundThick := false
	for _, f := range repSkinny.Findings {
		if f.Code == "FAIL_LIMB_THICKNESS_MISMATCH" {
			foundThick = true
		}
	}
	if !foundThick {
		t.Fatalf("expected FAIL_LIMB_THICKNESS_MISMATCH, got thickR=%.2f findings=%+v", repSkinny.EndpointThicknessRatio, repSkinny.Findings)
	}
}

func TestSDKMotionAuditCatchesClampPlateau(t *testing.T) {
	// Simulate 40 frames where driver moves continuously but hair tip hits hard clamp wall at 40px for 12 frames.
	poses := make([]Pose, 40)
	sp := &sampledPart{
		node:  &Node{ID: 7, Name: "rear-left"},
		tipDX: make([]float64, 40),
		tipDY: make([]float64, 40),
	}
	for i := range poses {
		poses[i] = Pose{"HeadYaw": Pair{float32(i) / 39.0, 0}}
		if i < 14 {
			sp.tipDX[i] = float64(i) * 3.0
		} else if i < 28 {
			sp.tipDX[i] = 40.0 // flat hard-clamp plateau!
		} else {
			sp.tipDX[i] = 40.0 - float64(i-27)*3.0
		}
	}
	findings := auditSDKMotionTrajectories(map[uint32]*sampledPart{7: sp}, poses)
	found := false
	for _, f := range findings {
		if f.Code == "FAIL_PHYSICS_CLAMP_PLATEAU" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected FAIL_PHYSICS_CLAMP_PLATEAU, got %+v", findings)
	}
}

func TestRigSwapAuditCatchesStructuralArmAndPropBugs(t *testing.T) {
	payload := []byte(`{
		"nodes": {
			"uuid": 1, "name": "Root", "type": "Node", "zsort": 0,
			"children": [
				{"uuid": 10, "name": "ArmRoot_R", "type": "Node", "zsort": -5, "children": [
					{"uuid": 11, "name": "petal-upper-sleeve-right", "type": "Part", "zsort": -10, "mesh": {"verts": [0,0, 10,0, 10,10]}},
					{"uuid": 12, "name": "Elbow_R", "type": "Node", "zsort": -5, "children": [
						{"uuid": 13, "name": "petal-lower-sleeve-right", "type": "Part", "zsort": -10, "mesh": {"verts": [0,0, 10,0, 10,10]}},
						{"uuid": 14, "name": "cuff-reverse-right", "type": "Part", "zsort": -10, "mesh": {"verts": [0,0, 10,0, 10,10]}},
						{"uuid": 15, "name": "petal-right-hand-mic", "type": "Part", "zsort": -10, "mesh": {"verts": [0,0, 10,0, 10,10]}}
					]}
				]},
				{"uuid": 20, "name": "long-lock-right", "type": "Part", "zsort": -40, "mesh": {"verts": [0,0, 10,0, 10,10]}}
			]
		},
		"param": [{
			"name": "ArmPoseR",
			"min": [0,0], "max": [1,1], "defaults": [0,0],
			"axis_points": [[0, 1], [0]],
			"bindings": [{
				"node": 12,
				"param_name": "transform.r.z",
				"values": [[0.0], [3.228859]]
			}]
		}]
	}`)
	texSect := []byte("TEX_SECT\x00\x00\x00\x00")
	buf := make([]byte, 12+len(payload)+len(texSect))
	copy(buf[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(buf[8:12], uint32(len(payload)))
	copy(buf[12:12+len(payload)], payload)
	copy(buf[12+len(payload):], texSect)
	findings := (&Model{data: buf}).auditRigSwaps()
	want := map[string]bool{
		"FAIL_HAIRPIN_ELBOW_OVERLAP": false,
		"FAIL_SLEEVE_JOINT_SPLIT":    false,
		"FAIL_CUFF_PARENT_MISMATCH":  false,
		"FAIL_PROP_OCCLUDED_BY_HAIR": false,
	}
	for _, f := range findings {
		if _, ok := want[f.Code]; ok {
			want[f.Code] = true
		}
	}
	for code, seen := range want {
		if !seen {
			t.Fatalf("expected structural audit finding %s, got %+v", code, findings)
		}
	}

	// Also verify Round-3 structural detectors: shoulder shift, cuff behind hand, limb occluded by hair, rigid ear yaw!
	payload3 := []byte(`{
		"nodes": {
			"uuid": 1, "name": "Root", "type": "Node", "zsort": 0,
			"children": [
				{"uuid": 10, "name": "ArmRoot_R", "type": "Node", "zsort": 0, "children": [
					{"uuid": 11, "name": "ball-right-sleeve", "type": "Part", "zsort": -22.5, "mesh": {"verts": [0,0, 10,0, 10,10]}},
					{"uuid": 12, "name": "petal-right-hand-mic", "type": "Part", "zsort": -72.0, "mesh": {"verts": [0,0, 10,0, 10,10]}}
				]},
				{"uuid": 20, "name": "long-lock-right", "type": "Part", "zsort": -53.0, "mesh": {"verts": [0,0, 10,0, 10,10]}},
				{"uuid": 30, "name": "ear-left", "type": "Part", "zsort": -10.0, "mesh": {"verts": [0,0, 40,0, 40,40, 0,40]}}
			]
		},
		"param": [
			{
				"name": "右手持麦演唱", "min": [0,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 1], [0]],
				"bindings": [{"node": 10, "param_name": "transform.t.y", "values": [[0.0], [-72.0]]}]
			},
			{
				"name": "头部左右", "min": [-1,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 0.5, 1], [0]],
				"bindings": [{"node": 30, "param_name": "deform", "values": [[[[10,0],[10,0],[10,0],[10,0]]], [[[0,0],[0,0],[0,0],[0,0]]], [[[-10,0],[-10,0],[-10,0],[-10,0]]]]}]
			}
		]
	}`)
	buf3 := make([]byte, 12+len(payload3)+len(texSect))
	copy(buf3[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(buf3[8:12], uint32(len(payload3)))
	copy(buf3[12:12+len(payload3)], payload3)
	copy(buf3[12+len(payload3):], texSect)
	f3 := (&Model{data: buf3}).auditRigSwaps()
	want3 := map[string]bool{
		"FAIL_SHOULDER_DETACH_SHIFT":  false,
		"FAIL_CUFF_BEHIND_HAND_SWAP":  false,
		"FAIL_LIMB_OCCLUDED_BY_HAIR":  false,
		"FAIL_EAR_YAW_NO_FORESHORTEN": false,
	}
	for _, f := range f3 {
		if _, ok := want3[f.Code]; ok {
			want3[f.Code] = true
		}
	}
	for code, seen := range want3 {
		if !seen {
			t.Fatalf("expected round-3 audit finding %s, got %+v", code, f3)
		}
	}

	// Verify v0.4.12 structural detectors: rest sleeve over hair, hairpin physics slide & yaw lag, limb scale shrink, bare-shoulder clavicle notch!
	payload4 := []byte(`{
		"nodes": {
			"uuid": 1, "name": "Root", "type": "Node", "zsort": 0,
			"children": [
				{"uuid": 10, "name": "ArmRoot_R", "type": "Node", "zsort": 0, "transform": {"trans": [140, 200, 0]}, "children": [
					{"uuid": 11, "name": "ball-right-sleeve", "type": "Part", "zsort": -72.0, "mesh": {"verts": [0,0, 10,0, 10,10]}},
					{"uuid": 12, "name": "Elbow_R", "type": "Node", "zsort": 0, "children": [
						{"uuid": 13, "name": "petal-right-hand-mic", "type": "Part", "zsort": 1.0, "mesh": {"verts": [0,0, 10,0, 10,10]}}
					]}
				]},
				{"uuid": 20, "name": "long-lock-right", "type": "Part", "zsort": -53.0, "mesh": {"verts": [0,0, 10,0, 10,10]}},
				{"uuid": 30, "name": "temple-left", "type": "Part", "zsort": -50.0, "mesh": {"verts": [-100,0, -60,0, -60,40, -100,40]}},
				{"uuid": 31, "name": "pin-main", "type": "Part", "zsort": -60.0, "mesh": {"verts": [-95,0, -75,0, -75,20, -95,20]}},
				{"uuid": 40, "name": "chest-skin", "type": "Part", "zsort": -5.0, "mesh": {"verts": [-140,200, 140,200, 140,280, -140,280]}},
				{"uuid": 50, "name": "PhysicsFlower", "type": "SimplePhysics", "param": 501}
			]
		},
		"param": [
			{
				"uuid": 501, "name": "花饰物理", "min": [-1,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 0.5, 1], [0]],
				"bindings": [{"node": 31, "param_name": "deform", "values": [[[[12,0],[12,0],[12,0],[12,0]]], [[[0,0],[0,0],[0,0],[0,0]]], [[[-12,0],[-12,0],[-12,0],[-12,0]]]]}]
			},
			{
				"uuid": 502, "name": "头部左右", "min": [-1,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 0.5, 1], [0]],
				"bindings": [
					{"node": 30, "param_name": "deform", "values": [[[[40,0],[40,0],[40,0],[40,0]]], [[[0,0],[0,0],[0,0],[0,0]]], [[[-40,0],[-40,0],[-40,0],[-40,0]]]]},
					{"node": 31, "param_name": "deform", "values": [[[[4,0],[4,0],[4,0],[4,0]]], [[[0,0],[0,0],[0,0],[0,0]]], [[[-4,0],[-4,0],[-4,0],[-4,0]]]]}
				]
			},
			{
				"uuid": 503, "name": "右手持麦演唱", "min": [0,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 1], [0]],
				"bindings": [
					{"node": 10, "param_name": "transform.s.x", "values": [[1.0], [0.74]]},
					{"node": 12, "param_name": "transform.s.x", "values": [[1.0], [0.92]]},
					{"node": 10, "param_name": "transform.t.y", "values": [[0.0], [-20.0]]},
					{"node": 40, "param_name": "deform", "values": [[[[0,0],[0,0],[0,0],[0,0]]], [[[0,0],[0,-13.0],[0,-13.0],[0,0]]]]}
				]
			}
		]
	}`)
	buf4 := make([]byte, 12+len(payload4)+len(texSect))
	copy(buf4[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(buf4[8:12], uint32(len(payload4)))
	copy(buf4[12:12+len(payload4)], payload4)
	copy(buf4[12+len(payload4):], texSect)
	f4 := (&Model{data: buf4}).auditRigSwaps()
	want4 := map[string]bool{
		"FAIL_REST_SLEEVE_OCCLUDES_HAIR":  false,
		"FAIL_HAIRPIN_PHYSICS_SLIDE":      false,
		"FAIL_HAIRPIN_YAW_LAG":            false,
		"FAIL_LIMB_SCALE_SHRINK":          false,
		"FAIL_SHOULDER_CLAVICLE_MISMATCH": false,
	}
	for _, f := range f4 {
		if _, ok := want4[f.Code]; ok {
			want4[f.Code] = true
		}
	}
	for code, seen := range want4 {
		if !seen {
			t.Fatalf("expected v0.4.12 audit finding %s, got %+v", code, f4)
		}
	}

	// Verify fixed model with Tier-1 animatable zSort (+30 -> 0), rigid hairpin, 1.0x scale & 1.0x clavicle lock yields ZERO findings!
	payloadClean := []byte(`{
		"nodes": {
			"uuid": 1, "name": "Root", "type": "Node", "zsort": 0,
			"children": [
				{"uuid": 10, "name": "ArmRoot_R", "type": "Node", "zsort": 0, "transform": {"trans": [140, 200, 0]}, "children": [
					{"uuid": 11, "name": "ball-right-sleeve", "type": "Part", "zsort": -72.0, "mesh": {"verts": [0,0, 10,0, 10,10]}},
					{"uuid": 12, "name": "Elbow_R", "type": "Node", "zsort": 0, "children": [
						{"uuid": 13, "name": "petal-right-hand-mic", "type": "Part", "zsort": -71.0, "mesh": {"verts": [0,0, 10,0, 10,10]}}
					]}
				]},
				{"uuid": 20, "name": "long-lock-right", "type": "Part", "zsort": -53.0, "mesh": {"verts": [0,0, 10,0, 10,10]}},
				{"uuid": 30, "name": "temple-left", "type": "Part", "zsort": -50.0, "mesh": {"verts": [-100,0, -60,0, -60,40, -100,40]}},
				{"uuid": 31, "name": "pin-main", "type": "Part", "zsort": -60.0, "mesh": {"verts": [-95,0, -75,0, -75,20, -95,20]}},
				{"uuid": 40, "name": "chest-skin", "type": "Part", "zsort": -5.0, "mesh": {"verts": [-140,200, 140,200, 140,280, -140,280]}},
				{"uuid": 50, "name": "PhysicsFlower", "type": "SimplePhysics", "param": 501}
			]
		},
		"param": [
			{
				"uuid": 501, "name": "花饰物理", "min": [-1,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 0.5, 1], [0]],
				"bindings": []
			},
			{
				"uuid": 502, "name": "头部左右", "min": [-1,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 0.5, 1], [0]],
				"bindings": [
					{"node": 30, "param_name": "deform", "values": [[[[40,0],[40,0],[40,0],[40,0]]], [[[0,0],[0,0],[0,0],[0,0]]], [[[-40,0],[-40,0],[-40,0],[-40,0]]]]},
					{"node": 31, "param_name": "deform", "values": [[[[38,0],[38,0],[38,0],[38,0]]], [[[0,0],[0,0],[0,0],[0,0]]], [[[-38,0],[-38,0],[-38,0],[-38,0]]]]}
				]
			},
			{
				"uuid": 503, "name": "右手持麦演唱", "min": [0,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 1], [0]],
				"bindings": [
					{"node": 11, "param_name": "zSort", "interpolate_mode": "Nearest", "values": [[30.0], [0.0]]},
					{"node": 10, "param_name": "transform.s.x", "values": [[1.0], [1.0]]},
					{"node": 10, "param_name": "transform.t.y", "values": [[0.0], [-20.0]]},
					{"node": 40, "param_name": "deform", "values": [[[[0,0],[0,0],[0,0],[0,0]]], [[[0,0],[0,-20.0],[0,-20.0],[0,0]]]]}
				]
			}
		]
	}`)
	bufClean := make([]byte, 12+len(payloadClean)+len(texSect))
	copy(bufClean[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(bufClean[8:12], uint32(len(payloadClean)))
	copy(bufClean[12:12+len(payloadClean)], payloadClean)
	copy(bufClean[12+len(payloadClean):], texSect)
	if fClean := (&Model{data: bufClean}).auditRigSwaps(); len(fClean) != 0 {
		t.Fatalf("expected clean fixed rig to yield 0 structural findings, got %+v", fClean)
	}

	// Verify FAIL_EYE_SUBPART_BLINK_LEAK catches floating pupil/highlight staying opaque when iris closes!
	payloadBlink := []byte(`{
		"nodes": {
			"uuid": 1, "name": "Root", "type": "Node", "zsort": 0,
			"children": [
				{"uuid": 10, "name": "iris-left", "type": "Part", "zsort": -40.0, "mesh": {"verts": [0,0, 10,0, 10,10]}},
				{"uuid": 11, "name": "eye-pupil-left", "type": "Part", "zsort": -40.3, "mesh": {"verts": [0,0, 10,0, 10,10]}},
				{"uuid": 12, "name": "eye-hi-left", "type": "Part", "zsort": -40.6, "mesh": {"verts": [0,0, 10,0, 10,10]}}
			]
		},
		"param": [{
			"uuid": 601, "name": "画面左眼眨眼", "min": [0,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 1], [0]],
			"bindings": [
				{"node": 10, "param_name": "opacity", "values": [[1.0], [0.0]]},
				{"node": 12, "param_name": "opacity", "values": [[1.0], [0.15]]}
			]
		}]
	}`)
	bufBlink := make([]byte, 12+len(payloadBlink)+len(texSect))
	copy(bufBlink[:8], "TRNSRTS\x00")
	binary.BigEndian.PutUint32(bufBlink[8:12], uint32(len(payloadBlink)))
	copy(bufBlink[12:12+len(payloadBlink)], payloadBlink)
	copy(bufBlink[12+len(payloadBlink):], texSect)
	fBlink := (&Model{data: bufBlink}).auditRigSwaps()
	seenPupil, seenHi := false, false
	for _, f := range fBlink {
		if f.Code == "FAIL_EYE_SUBPART_BLINK_LEAK" && f.Part == "eye-pupil-left" {
			seenPupil = true
		}
		if f.Code == "FAIL_EYE_SUBPART_BLINK_LEAK" && f.Part == "eye-hi-left" {
			seenHi = true
		}
	}
	if !seenPupil || !seenHi {
		t.Fatalf("expected FAIL_EYE_SUBPART_BLINK_LEAK for both eye-pupil-left and eye-hi-left, got %+v", fBlink)
	}
}

func TestV0427JointAndHierarchyAudits(t *testing.T) {
	texSect := []byte("TEX_SECT\x00\x00\x00\x00")
	mkINP := func(payload string) *Model {
		p := []byte(payload)
		buf := make([]byte, 12+len(p)+len(texSect))
		copy(buf[:8], "TRNSRTS\x00")
		binary.BigEndian.PutUint32(buf[8:12], uint32(len(p)))
		copy(buf[12:12+len(p)], p)
		copy(buf[12+len(p):], texSect)
		return &Model{data: buf}
	}

	// 1. Broken bare-arm rig: non-uniform Elbow_R scale + upper-arm in front of chest-skin +
	//    shoulder-cap deform pinch + Breath shoulder drift + inverted rear-interior zSort!
	broken := mkINP(`{
		"nodes": {
			"uuid": 1, "name": "Root", "type": "Node", "zsort": 0,
			"children": [
				{"uuid": 10, "name": "ArmRoot_R", "type": "Node", "zsort": 0, "transform": {"trans": [200, 100, 0]}, "children": [
					{"uuid": 11, "name": "spring-right-upper-arm-anat", "type": "Part", "zsort": -10.5, "mesh": {"verts": [-10,-10, 10,-10, 10,80, -10,80]}},
					{"uuid": 12, "name": "Elbow_R", "type": "Node", "zsort": 0, "transform": {"trans": [0, 100, 0]}, "children": [
						{"uuid": 13, "name": "spring-right-forearm-default", "type": "Part", "zsort": -10.6, "mesh": {"verts": [-10,0, 10,0, 10,100, -10,100]}}
					]}
				]},
				{"uuid": 20, "name": "chest-skin", "type": "Part", "zsort": -10.0, "mesh": {"verts": [190,90, 210,90, 210,140, 190,140]}},
				{"uuid": 30, "name": "rear-interior", "type": "Part", "zsort": -2.5, "mesh": {"verts": [0,0, 50,0, 50,50]}},
				{"uuid": 31, "name": "rear-left", "type": "Part", "zsort": -1.0, "mesh": {"verts": [0,0, 50,0, 50,50]}}
			]
		},
		"param": [
			{
				"uuid": 701, "name": "右臂胸前内收", "min": [0,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 1], [0]],
				"bindings": [
					{"node": 12, "param_name": "transform.s.x", "values": [[1.0], [1.03]]},
					{"node": 12, "param_name": "transform.s.y", "values": [[1.0], [0.92]]},
					{"node": 11, "param_name": "deform", "values": [[[[0,0],[0,0],[0,0],[0,0]]], [[[14,0],[14,0],[0,0],[0,0]]]]}
				]
			},
			{
				"uuid": 702, "name": "呼吸", "min": [0,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 1], [0]],
				"bindings": [
					{"node": 10, "param_name": "transform.t.y", "values": [[0.0], [-10.0]]},
					{"node": 20, "param_name": "deform", "values": [[[[0,0],[0,0],[0,0],[0,0]]], [[[0,-2.0],[0,-2.0],[0,-2.0],[0,-2.0]]]]}
				]
			}
		]
	}`)
	findings := broken.auditRigSwaps()
	wantCodes := map[string]bool{
		"FAIL_BARE_ELBOW_NONUNIFORM_SCALE":     false,
		"FAIL_UPPER_ARM_SHOULDER_CAP_PINCH":    false,
		"FAIL_BARE_UPPER_ARM_IN_FRONT_OF_CHEST": false,
		"FAIL_SHOULDER_CLAVICLE_MISMATCH":      false,
		"FAIL_BACK_HAIR_ZORDER_INVERTED":       false,
	}
	for _, f := range findings {
		if _, ok := wantCodes[f.Code]; ok {
			wantCodes[f.Code] = true
		}
	}
	for code, hit := range wantCodes {
		if !hit {
			t.Fatalf("expected %s to trigger on broken rig, got findings: %+v", code, findings)
		}
	}

	// 2. Verify CheckOverridesForRotatedJoints catches local VertexOverrides targeting arm/elbow child parts!
	warns := broken.CheckOverridesForRotatedJoints([]VertexOverride{
		{PartUUID: 13, Deltas: [][2]float32{{0, 12.0}, {0, 12.0}, {0, 12.0}, {0, 12.0}}},
		{PartUUID: 31, Deltas: [][2]float32{{8.0, 0}, {8.0, 0}, {8.0, 0}}},
	})
	if len(warns) != 1 || !strings.Contains(warns[0], "spring-right-forearm-default") {
		t.Fatalf("expected exactly 1 rotated-joint override warning for forearm, got %+v", warns)
	}

	// 3. Clean fixed rig passes all v0.4.27 checks with 0 findings!
	clean := mkINP(`{
		"nodes": {
			"uuid": 1, "name": "Root", "type": "Node", "zsort": 0,
			"children": [
				{"uuid": 10, "name": "ArmRoot_R", "type": "Node", "zsort": 0, "transform": {"trans": [200, 100, 0]}, "children": [
					{"uuid": 11, "name": "spring-right-upper-arm-anat", "type": "Part", "zsort": -9.6, "mesh": {"verts": [-10,-10, 10,-10, 10,160, -10,160]}},
					{"uuid": 12, "name": "Elbow_R", "type": "Node", "zsort": 0, "transform": {"trans": [0, 160, 0]}, "children": [
						{"uuid": 13, "name": "spring-right-forearm-default", "type": "Part", "zsort": -9.65, "mesh": {"verts": [-10,0, 10,0, 10,100, -10,100]}}
					]}
				]},
				{"uuid": 20, "name": "chest-skin", "type": "Part", "zsort": -10.0, "mesh": {"verts": [190,90, 210,90, 210,140, 190,140]}},
				{"uuid": 30, "name": "rear-interior", "type": "Part", "zsort": 0.0, "mesh": {"verts": [0,0, 50,0, 50,50]}},
				{"uuid": 31, "name": "rear-left", "type": "Part", "zsort": -2.0, "mesh": {"verts": [0,0, 50,0, 50,50]}}
			]
		},
		"param": [
			{
				"uuid": 701, "name": "右臂胸前内收", "min": [0,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 1], [0]],
				"bindings": [
					{"node": 12, "param_name": "transform.s.x", "values": [[1.0], [1.0]]},
					{"node": 12, "param_name": "transform.s.y", "values": [[1.0], [1.0]]},
					{"node": 11, "param_name": "deform", "values": [[[[0,0],[0,0],[0,0],[0,0]]], [[[0,0],[0,0],[12,0],[12,0]]]]}
				]
			},
			{
				"uuid": 702, "name": "呼吸", "min": [0,0], "max": [1,1], "defaults": [0,0], "axis_points": [[0, 1], [0]],
				"bindings": [
					{"node": 10, "param_name": "transform.t.y", "values": [[0.0], [-8.4]]},
					{"node": 20, "param_name": "deform", "values": [[[[0,0],[0,0],[0,0],[0,0]]], [[[0,-8.4],[0,-8.4],[0,-8.4],[0,-8.4]]]]}
				]
			}
		]
	}`)
	if fClean := clean.auditRigSwaps(); len(fClean) != 0 {
		t.Fatalf("expected clean v0.4.27 rig to have 0 findings, got %+v", fClean)
	}
}
