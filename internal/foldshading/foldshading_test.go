package foldshading

import (
	"math"
	"testing"
)

func buildStripMesh(rows, cols int, width, height float64) ([][2]float64, [][3]int) {
	verts := make([][2]float64, 0, rows*cols)
	for r := 0; r < rows; r++ {
		y := (float64(r)/float64(rows-1) - 0.5) * height
		for c := 0; c < cols; c++ {
			x := (float64(c)/float64(cols-1) - 0.5) * width
			verts = append(verts, [2]float64{x, y})
		}
	}
	tris := make([][3]int, 0, (rows-1)*(cols-1)*2)
	for r := 0; r < rows-1; r++ {
		for c := 0; c < cols-1; c++ {
			i0 := r*cols + c
			i1 := i0 + 1
			i2 := i0 + cols
			i3 := i2 + 1
			tris = append(tris, [3]int{i0, i1, i2}, [3]int{i1, i3, i2})
		}
	}
	return verts, tris
}

func transformRigid(verts [][2]float64, angleRad, tx, ty float64) [][2]float64 {
	c := math.Cos(angleRad)
	s := math.Sin(angleRad)
	out := make([][2]float64, len(verts))
	for i, v := range verts {
		out[i] = [2]float64{
			c*v[0] - s*v[1] + tx,
			s*v[0] + c*v[1] + ty,
		}
	}
	return out
}

func bendStrip(verts [][2]float64, height, amplitude float64) [][2]float64 {
	out := make([][2]float64, len(verts))
	halfH := height * 0.5
	for i, v := range verts {
		yn := v[1] / halfH // -1..1
		dx := amplitude * (yn * yn)
		// Subtle arc foreshortening along y to mimic realistic cloth/hair fold compression.
		dy := -math.Abs(amplitude) * 0.12 * (yn * yn) * yn
		out[i] = [2]float64{v[0] + dx, v[1] + dy}
	}
	return out
}

func TestRigidBodyInvariance(t *testing.T) {
	rest, tris := buildStripMesh(7, 3, 24, 120)

	cases := []struct {
		name  string
		angle float64
		tx    float64
		ty    float64
	}{
		{"identity", 0, 0, 0},
		{"translation_only", 0, 145.5, -83.25},
		{"rotation_small", 0.25, 0, 0},
		{"rotation_large", 1.85, 0, 0},
		{"rotation_and_translation", -2.35, -312.7, 94.1},
		{"full_flip", math.Pi, 50, -50},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			def := transformRigid(rest, tc.angle, tc.tx, tc.ty)
			m, err := ComputeFoldCurvature(rest, tris, def, 1.0)
			if err != nil {
				t.Fatalf("ComputeFoldCurvature failed: %v", err)
			}
			if m.FoldIntensity >= 1e-4 {
				t.Errorf("expected FoldIntensity < 1e-4 for rigid transform, got %g", m.FoldIntensity)
			}
			if m.MeanCurvature >= 1e-4 || m.MaxCurvature >= 1e-4 {
				t.Errorf("expected near-zero curvatures, got mean=%g max=%g", m.MeanCurvature, m.MaxCurvature)
			}
			if math.Abs(m.SignedBend) >= 1e-4 {
				t.Errorf("expected SignedBend ~0, got %g", m.SignedBend)
			}
			if math.Hypot(m.TangentShift[0], m.TangentShift[1]) >= 1e-4 {
				t.Errorf("expected TangentShift ~0, got %v", m.TangentShift)
			}
		})
	}
}

func TestProgressiveBendMonotonicAndSigned(t *testing.T) {
	rest, tris := buildStripMesh(9, 3, 24, 120)
	amps := []float64{0, 4, 10, 20, 35, 55}

	prevIntensity := -1.0
	for _, amp := range amps {
		def := bendStrip(rest, 120, amp)
		m, err := ComputeFoldCurvature(rest, tris, def, 1.0)
		if err != nil {
			t.Fatalf("amp=%v failed: %v", amp, err)
		}
		if m.FoldIntensity < 0 || m.FoldIntensity > 1 {
			t.Fatalf("FoldIntensity out of [0,1]: %v", m.FoldIntensity)
		}
		if amp > 0 && m.FoldIntensity <= prevIntensity {
			t.Errorf("FoldIntensity not strictly increasing at amp=%v: prev=%v cur=%v", amp, prevIntensity, m.FoldIntensity)
		}
		prevIntensity = m.FoldIntensity

		// Bend invariance check under added rigid transform.
		defRigid := transformRigid(def, 0.7, 80, -45)
		mr, err := ComputeFoldCurvature(rest, tris, defRigid, 1.0)
		if err != nil {
			t.Fatalf("amp=%v rigid failed: %v", amp, err)
		}
		if math.Abs(m.FoldIntensity-mr.FoldIntensity) > 1e-9 {
			t.Errorf("FoldIntensity changed under rigid transform: %v vs %v", m.FoldIntensity, mr.FoldIntensity)
		}
	}

	pos, err := ComputeFoldCurvature(rest, tris, bendStrip(rest, 120, 18), 1.0)
	if err != nil {
		t.Fatalf("positive bend failed: %v", err)
	}
	neg, err := ComputeFoldCurvature(rest, tris, bendStrip(rest, 120, -18), 1.0)
	if err != nil {
		t.Fatalf("negative bend failed: %v", err)
	}
	if pos.SignedBend*neg.SignedBend >= 0 {
		t.Errorf("expected opposite SignedBend signs, got pos=%v neg=%v", pos.SignedBend, neg.SignedBend)
	}
	if math.Abs(pos.SignedBend+neg.SignedBend) > 1e-9 {
		t.Errorf("expected symmetric SignedBend magnitudes, got pos=%v neg=%v", pos.SignedBend, neg.SignedBend)
	}
	if math.Hypot(pos.TangentShift[0], pos.TangentShift[1]) <= 0 {
		t.Errorf("expected non-zero TangentShift for bent mesh, got %v", pos.TangentShift)
	}
}

func TestCompileFoldShadingPlan(t *testing.T) {
	rest, tris := buildStripMesh(9, 3, 24, 120)

	// Intentionally supply keyforms out of KeyIndex order to verify sorting.
	parts := []PartInput{
		{
			PartID:          "hair_front",
			Name:            "Front Hair",
			Role:            "hair",
			RestVerts:       rest,
			Tris:            tris,
			ShadowPartID:    "hair_front_fold_shadow",
			HighlightPartID: "hair_front_angel_ring",
			Keyforms: []KeyformState{
				{ParamName: "Hair_Sway", KeyIndex: 2, KeyValue: 1.0, DeformedVerts: bendStrip(rest, 120, 80)},
				{ParamName: "Hair_Sway", KeyIndex: 0, KeyValue: -1.0, DeformedVerts: bendStrip(rest, 120, -30)},
				{ParamName: "Hair_Sway", KeyIndex: 1, KeyValue: 0.0, DeformedVerts: transformRigid(rest, 0.3, 20, -10)},
			},
		},
		{
			PartID:       "skirt_main",
			Name:         "Skirt",
			Role:         "skirt",
			RestVerts:    rest,
			Tris:         tris,
			ShadowPartID: "skirt_fold_shadow",
			Keyforms: []KeyformState{
				{ParamName: "Skirt_Swing", KeyIndex: 0, KeyValue: 0.0, DeformedVerts: rest},
				{ParamName: "Skirt_Swing", KeyIndex: 1, KeyValue: 1.0, DeformedVerts: bendStrip(rest, 120, 28)},
			},
		},
	}

	opts := DefaultOptions()
	opts.HighlightBlendMode = "AddGlow"
	opts.MaxSlidePx = 12.0

	plan, err := CompileFoldShadingPlan(parts, opts)
	if err != nil {
		t.Fatalf("CompileFoldShadingPlan failed: %v", err)
	}

	if len(plan.Parts) != 2 {
		t.Fatalf("expected 2 part summaries, got %d", len(plan.Parts))
	}
	if len(plan.Styles) != 3 {
		t.Fatalf("expected 3 styles, got %d", len(plan.Styles))
	}
	if len(plan.OpacityChannels) != 2 {
		t.Fatalf("expected 2 opacity channels, got %d", len(plan.OpacityChannels))
	}
	if len(plan.SlideChannels) != 2 {
		t.Fatalf("expected 2 slide channels (tx/ty), got %d", len(plan.SlideChannels))
	}

	// Verify stock blend modes, masks, and tints.
	for _, st := range plan.Styles {
		switch st.PartID {
		case "hair_front_fold_shadow":
			if st.BlendMode != "Multiply" || st.MaskTargetPartID != "hair_front" {
				t.Errorf("unexpected shadow style: %+v", st)
			}
			if st.Tint == nil || *st.Tint != opts.ShadowTint {
				t.Errorf("unexpected shadow tint: %+v", st.Tint)
			}
			if st.BaseOpacity != opts.ShadowBaseOpacity {
				t.Errorf("unexpected shadow BaseOpacity: %v", st.BaseOpacity)
			}
		case "skirt_fold_shadow":
			if st.BlendMode != "Multiply" || st.MaskTargetPartID != "skirt_main" {
				t.Errorf("unexpected skirt shadow style: %+v", st)
			}
		case "hair_front_angel_ring":
			if st.BlendMode != "AddGlow" || st.MaskTargetPartID != "hair_front" {
				t.Errorf("unexpected highlight style: %+v", st)
			}
			if st.BaseOpacity != 1.0 {
				t.Errorf("unexpected highlight BaseOpacity: %v", st.BaseOpacity)
			}
		default:
			t.Errorf("unexpected style part ID: %q", st.PartID)
		}
	}

	// Verify opacity channels: Linear mode, clamped within [Base, Max], sorted keyforms.
	for _, ch := range plan.OpacityChannels {
		if ch.InterpolateMode != "Linear" {
			t.Errorf("expected Linear interpolate mode, got %q", ch.InterpolateMode)
		}
		for i, v := range ch.Values {
			if v < float32(opts.ShadowBaseOpacity) || v > float32(opts.ShadowMaxOpacity) {
				t.Errorf("channel %s[%d] opacity %v outside [%v, %v]", ch.TargetPartID, i, v, opts.ShadowBaseOpacity, opts.ShadowMaxOpacity)
			}
		}
		if ch.TargetPartID == "hair_front_fold_shadow" {
			if len(ch.Values) != 3 {
				t.Fatalf("expected 3 values, got %d", len(ch.Values))
			}
			// KeyIndex 1 is a pure rigid transform so its opacity must stay at base.
			if math.Abs(float64(ch.Values[1])-opts.ShadowBaseOpacity) > 1e-4 {
				t.Errorf("expected rigid keyform opacity ~%v, got %v", opts.ShadowBaseOpacity, ch.Values[1])
			}
			if ch.Values[2] <= ch.Values[1] {
				t.Errorf("expected bent keyform opacity > rigid keyform opacity: %v <= %v", ch.Values[2], ch.Values[1])
			}
		}
	}

	// Verify slide channels: Linear mode, translate_x / translate_y, magnitude bounded by MaxSlidePx.
	var txCh, tyCh *SlideChannelSpec
	for i := range plan.SlideChannels {
		ch := &plan.SlideChannels[i]
		if ch.InterpolateMode != "Linear" {
			t.Errorf("expected Linear interpolate mode, got %q", ch.InterpolateMode)
		}
		switch ch.Property {
		case "translate_x":
			txCh = ch
		case "translate_y":
			tyCh = ch
		default:
			t.Errorf("unexpected slide property %q", ch.Property)
		}
	}
	if txCh == nil || tyCh == nil {
		t.Fatalf("missing translate_x or translate_y channel")
	}
	if len(txCh.Values) != 3 || len(tyCh.Values) != 3 {
		t.Fatalf("expected 3 slide values each, got tx=%d ty=%d", len(txCh.Values), len(tyCh.Values))
	}
	// KeyIndex 1 (rigid) should have ~0 slide.
	if math.Hypot(float64(txCh.Values[1]), float64(tyCh.Values[1])) >= 1e-4 {
		t.Errorf("expected rigid keyform slide ~0, got (%v, %v)", txCh.Values[1], tyCh.Values[1])
	}
	for i := range txCh.Values {
		mag := math.Hypot(float64(txCh.Values[i]), float64(tyCh.Values[i]))
		if mag > opts.MaxSlidePx {
			t.Errorf("key[%d] slide magnitude %v exceeds MaxSlidePx %v", i, mag, opts.MaxSlidePx)
		}
	}
	// Extreme bend (80px) should saturate cleanly at MaxSlidePx.
	extremeMag := math.Hypot(float64(txCh.Values[2]), float64(tyCh.Values[2]))
	if extremeMag < opts.MaxSlidePx*0.99 {
		t.Errorf("expected extreme bend slide clamped near %v, got %v", opts.MaxSlidePx, extremeMag)
	}
	if plan.Parts[0].PeakSlidePx > opts.MaxSlidePx {
		t.Errorf("summary PeakSlidePx %v exceeds MaxSlidePx %v", plan.Parts[0].PeakSlidePx, opts.MaxSlidePx)
	}
}

func TestValidationAndDefaultBlendMode(t *testing.T) {
	rest, tris := buildStripMesh(4, 2, 10, 40)

	if _, err := ComputeFoldCurvature(nil, tris, nil, 1.0); err == nil {
		t.Error("expected error for empty restVerts")
	}
	if _, err := ComputeFoldCurvature(rest, tris, rest[:len(rest)-1], 1.0); err == nil {
		t.Error("expected error for mismatched vertex count")
	}

	opts := DefaultOptions()
	if opts.HighlightBlendMode != "Screen" {
		t.Errorf("expected default HighlightBlendMode Screen, got %q", opts.HighlightBlendMode)
	}
	opts.HighlightBlendMode = "SoftLight"
	if _, err := CompileFoldShadingPlan([]PartInput{{PartID: "p", RestVerts: rest, Tris: tris, HighlightPartID: "h"}}, opts); err == nil {
		t.Error("expected error for unsupported HighlightBlendMode")
	}

	opts = DefaultOptions()
	opts.ShadowBaseOpacity = 0.8
	opts.ShadowMaxOpacity = 0.2
	if _, err := CompileFoldShadingPlan(nil, opts); err == nil {
		t.Error("expected error when ShadowBaseOpacity > ShadowMaxOpacity")
	}
}
