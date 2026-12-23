package gripkit

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestResolveGripTopologyTwoHandRimBothFacings(t *testing.T) {
	// 1. screen_facing_user: thumb behind prop, ulnar/index on rim, opposite horizontal wraps.
	play, err := ResolveBilateralGripTopology(GraspTwoHandRim, PalmInwardMedial, PropScreenFacingUser)
	if err != nil {
		t.Fatalf("ResolveBilateralGripTopology(screen_facing_user): %v", err)
	}
	if !play.MirrorVerified {
		t.Fatalf("expected MirrorVerified=true, got false (%s)", play.Summary)
	}
	if !play.RecommendDedicatedPropRig {
		t.Fatalf("expected RecommendDedicatedPropRig=true for two_hand_rim")
	}
	if play.Right.ScreenSide != "screen_left" || play.Right.FourFingerWrap != WrapLeftToRight {
		t.Fatalf("unexpected right hand screen/wrap: %+v", play.Right)
	}
	if play.Left.ScreenSide != "screen_right" || play.Left.FourFingerWrap != WrapRightToLeft {
		t.Fatalf("unexpected left hand screen/wrap: %+v", play.Left)
	}
	thumbPlay, _ := play.Left.Channel("thumb")
	ulnarPlay, _ := play.Left.Channel("ulnar_fingers")
	if thumbPlay.Depth != DepthBehindProp || thumbPlay.ZSort <= play.Left.PropZSort || thumbPlay.MaskMode != "DodgeMask" {
		t.Fatalf("expected thumb behind prop with DodgeMask in screen_facing_user, got %+v", thumbPlay)
	}
	if ulnarPlay.Depth != DepthRimEdge || ulnarPlay.ZSort >= play.Left.PropZSort {
		t.Fatalf("expected ulnar_fingers at front rim in screen_facing_user, got %+v", ulnarPlay)
	}

	// 2. display_to_camera: thumb flips to front, ulnar_fingers flips behind prop.
	disp, err := ResolveBilateralGripTopology(GraspTwoHandRim, PalmInwardMedial, PropDisplayToCamera)
	if err != nil {
		t.Fatalf("ResolveBilateralGripTopology(display_to_camera): %v", err)
	}
	if !disp.MirrorVerified {
		t.Fatalf("expected MirrorVerified=true for display_to_camera")
	}
	thumbDisp, _ := disp.Left.Channel("thumb")
	ulnarDisp, _ := disp.Left.Channel("ulnar_fingers")
	if thumbDisp.Depth != DepthInFrontOfProp || thumbDisp.ZSort >= disp.Left.PropZSort {
		t.Fatalf("expected thumb in front of prop in display_to_camera, got %+v", thumbDisp)
	}
	if ulnarDisp.Depth != DepthBehindProp || ulnarDisp.ZSort <= disp.Left.PropZSort || ulnarDisp.MaskMode != "DodgeMask" {
		t.Fatalf("expected ulnar_fingers behind prop with DodgeMask in display_to_camera, got %+v", ulnarDisp)
	}
}

func TestResolveGripTopologyAllArchetypes(t *testing.T) {
	// power_cylinder flips ulnar_fingers behind prop when palm faces camera.
	self, err := ResolveGripTopology(SideRight, GraspPowerCylinder, PalmTowardSelf, PropFacingDefault)
	if err != nil {
		t.Fatalf("power_cylinder toward_self: %v", err)
	}
	ulnarSelf, _ := self.Channel("ulnar_fingers")
	if ulnarSelf.Depth != DepthInFrontOfProp {
		t.Fatalf("expected ulnar_fingers in front for toward_self, got %+v", ulnarSelf)
	}
	cam, err := ResolveGripTopology(SideRight, GraspPowerCylinder, PalmTowardCamera, PropFacingDefault)
	if err != nil {
		t.Fatalf("power_cylinder toward_camera: %v", err)
	}
	ulnarCam, _ := cam.Channel("ulnar_fingers")
	if ulnarCam.Depth != DepthBehindProp || ulnarCam.MaskMode != "DodgeMask" {
		t.Fatalf("expected ulnar_fingers behind with DodgeMask for toward_camera, got %+v", ulnarCam)
	}

	cases := []struct {
		grasp GraspKind
		want  WrapDirection
	}{
		{GraspPinchPrecision, WrapRightToLeft},
		{GraspCradlePalm, WrapBottomToTop},
		{GraspHookCarry, WrapTopToBottom},
		{GraspOpenPresent, WrapBottomToTop},
	}
	for _, tc := range cases {
		bi, err := ResolveBilateralGripTopology(tc.grasp, "", "")
		if err != nil {
			t.Fatalf("ResolveBilateralGripTopology(%s): %v", tc.grasp, err)
		}
		if !bi.MirrorVerified {
			t.Fatalf("expected MirrorVerified=true for %s", tc.grasp)
		}
		if bi.Left.FourFingerWrap != tc.want {
			t.Fatalf("%s left wrap got %s, want %s", tc.grasp, bi.Left.FourFingerWrap, tc.want)
		}
	}
}

func TestBuildAndInjectPropRig(t *testing.T) {
	bp, err := BuildPropRigBlueprint(PropRigOptions{
		PropID:          "Gamepad",
		PropNode:        "prop_gamepad_back_body",
		Grasp:           GraspTwoHandRim,
		PropFacing:      PropScreenFacingUser,
		EnableDodgeMask: true,
	})
	if err != nil {
		t.Fatalf("BuildPropRigBlueprint: %v", err)
	}
	if bp.RootName != "PropRig_Gamepad" {
		t.Fatalf("unexpected RootName: %q", bp.RootName)
	}
	hasWristL, hasWristR, hasThumbMask := false, false, false
	for _, n := range bp.Nodes {
		if n.Name == "wrist_attach_L" && n.NodeType == "Node" {
			hasWristL = true
		}
		if n.Name == "wrist_attach_R" && n.NodeType == "Node" {
			hasWristR = true
		}
		if strings.HasPrefix(n.Name, "prop_thumb_") && n.MaskMode == "DodgeMask" {
			hasThumbMask = true
		}
	}
	if !hasWristL || !hasWristR || !hasThumbMask {
		t.Fatalf("blueprint missing expected nodes/masks: wristL=%v wristR=%v thumbMask=%v", hasWristL, hasWristR, hasThumbMask)
	}

	// Build minimal synthetic .inp with TEX_SECT trailer and existing prop node.
	trailer := []byte("TEX_SECT\x00\x00\x00\x04PNG!")
	doc := map[string]any{
		"nodes": map[string]any{
			"uuid": 1,
			"name": "Root",
			"type": "Node",
			"children": []any{
				map[string]any{
					"uuid":    42,
					"name":    "prop_gamepad_back_body",
					"type":    "Part",
					"zsort":   -72.5,
					"opacity": 1.0,
					"mesh":    map[string]any{"verts": []float64{}, "uvs": []float64{}, "indices": []int{}},
				},
			},
		},
		"param": []any{},
	}
	inp, err := encodeINP(doc, trailer)
	if err != nil {
		t.Fatalf("encodeINP: %v", err)
	}

	out, rep, err := InjectPropRigIntoINPBytes(inp, PropRigOptions{
		PropID:          "Gamepad",
		PropNode:        "prop_gamepad_back_body",
		Grasp:           GraspTwoHandRim,
		PropFacing:      PropScreenFacingUser,
		EnableDodgeMask: true,
	})
	if err != nil {
		t.Fatalf("InjectPropRigIntoINPBytes: %v", err)
	}
	if rep.LinkedPropUUID != 42 {
		t.Fatalf("expected LinkedPropUUID=42, got %d", rep.LinkedPropUUID)
	}
	if rep.InjectedNodes != 12 {
		t.Fatalf("expected 12 injected nodes (1 root + 1 body + 5*2 hands), got %d", rep.InjectedNodes)
	}
	if rep.AddedBindings != 9 {
		t.Fatalf("expected 9 opacity toggle bindings (body + 4*2 parts), got %d", rep.AddedBindings)
	}

	jb, gotTrailer, err := parseINP(out)
	if err != nil {
		t.Fatalf("parseINP(out): %v", err)
	}
	if !bytes.Equal(gotTrailer, trailer) {
		t.Fatalf("TEX_SECT trailer altered: got %q want %q", gotTrailer, trailer)
	}
	if strings.Contains(string(jb), `"Stepped"`) {
		t.Fatalf("injected INP must never contain Stepped interpolate_mode")
	}

	var parsed map[string]any
	if err := json.Unmarshal(jb, &parsed); err != nil {
		t.Fatalf("unmarshal injected json: %v", err)
	}
	if len(asSlice(parsed["param"])) != 1 {
		t.Fatalf("expected 1 created parameter, got %d", len(asSlice(parsed["param"])))
	}

	// Idempotent second run should inject 0 new nodes/bindings.
	_, rep2, err := InjectPropRigIntoINPBytes(out, PropRigOptions{
		PropID:          "Gamepad",
		PropNode:        "prop_gamepad_back_body",
		Grasp:           GraspTwoHandRim,
		PropFacing:      PropScreenFacingUser,
		EnableDodgeMask: true,
	})
	if err != nil {
		t.Fatalf("second InjectPropRigIntoINPBytes: %v", err)
	}
	if rep2.InjectedNodes != 0 || rep2.AddedBindings != 0 {
		t.Fatalf("expected idempotent injection, got nodes=%d bindings=%d", rep2.InjectedNodes, rep2.AddedBindings)
	}
}
