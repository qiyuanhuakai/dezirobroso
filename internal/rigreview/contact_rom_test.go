package rigreview

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func packSyntheticINP(t *testing.T, m *model) []byte {
	t.Helper()
	payload, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal model: %v", err)
	}
	var buf bytes.Buffer
	buf.WriteString("TRNSRTS\x00")
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	buf.Write(lenBuf[:])
	buf.Write(payload)
	return buf.Bytes()
}

func makeRectPart(id uint32, name string, tx, ty, x0, y0, x1, y1 float64) *Part {
	p := &Part{
		ID:   id,
		Name: name,
		Type: "Part",
	}
	p.Transform.Trans = []float64{tx, ty, 0}
	p.Transform.Rot = []float64{0, 0, 0}
	p.Transform.Scale = []float64{1, 1}
	p.Mesh.Verts = []float64{
		x0, y0,
		x1, y0,
		x1, y1,
		x0, y1,
	}
	p.Mesh.Indices = []int{0, 1, 2, 0, 2, 3}
	return p
}

func hasContactRule(findings []ContactFinding, rule string) (*ContactFinding, bool) {
	for i := range findings {
		if findings[i].Rule == rule {
			return &findings[i], true
		}
	}
	return nil, false
}

func TestContactSeamsConnectedPasses(t *testing.T) {
	// calf_L and shoe_L share a generous 20px vertical overlap both at rest and under BodyCrouch.
	calf := makeRectPart(10, "spring_calf_L", 0, 0, -20, -60, 20, 20)
	shoe := makeRectPart(11, "spring_shoe_L", 0, 0, -22, 0, 22, 40)
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{calf, shoe},
		},
		Param: []parameter{
			{
				Name: "BodyCrouch",
				Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 10, Kind: "transform.t.y", Values: mustRaw(t, [][]float64{{0}, {10}})},
					{Node: 11, Kind: "transform.t.y", Values: mustRaw(t, [][]float64{{0}, {10}})},
				},
			},
		},
	}

	inp := packSyntheticINP(t, m)
	report, err := AuditContactSeamsReader(bytes.NewReader(inp), DefaultContactOptions())
	if err != nil {
		t.Fatalf("AuditContactSeamsReader failed: %v", err)
	}
	if report.PairsEvaluated != 1 {
		t.Fatalf("expected 1 evaluated pair, got %d", report.PairsEvaluated)
	}
	if !report.Passed {
		t.Fatalf("expected Passed=true, got findings: %+v", report.Findings)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("expected 0 findings, got %+v", report.Findings)
	}
}

func TestContactSeamsSeparatedAndZoomStrip(t *testing.T) {
	calf := makeRectPart(10, "calf_L", 0, 0, -20, -60, 20, 20)
	shoe := makeRectPart(11, "shoe_L", 0, 0, -22, 0, 22, 40)
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{calf, shoe},
		},
		Param: []parameter{
			{
				Name: "BodyJump",
				Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					// Move shoe down by 35px so the 20px overlap becomes a 15px gap.
					{Node: 11, Kind: "transform.t.y", Values: mustRaw(t, [][]float64{{0}, {35}})},
				},
			},
		},
	}

	inp := packSyntheticINP(t, m)
	opts := DefaultContactOptions()
	report, err := AuditContactSeamsReader(bytes.NewReader(inp), opts)
	if err != nil {
		t.Fatalf("AuditContactSeamsReader failed: %v", err)
	}
	if report.Passed {
		t.Fatalf("expected Passed=false for separated shoe/calf")
	}
	f, ok := hasContactRule(report.Findings, "joint_contact_separated")
	if !ok {
		t.Fatalf("expected joint_contact_separated finding, got %+v", report.Findings)
	}
	if f.Severity != "error" {
		t.Fatalf("expected error severity, got %q", f.Severity)
	}
	if f.GapDistancePx <= 0 {
		t.Fatalf("expected positive GapDistancePx, got %.3f", f.GapDistancePx)
	}

	// Render zoom strip to disk via RenderContactZoomStrip and verify PNG dimensions.
	tmpDir := t.TempDir()
	inpPath := filepath.Join(tmpDir, "sep.inp")
	outPath := filepath.Join(tmpDir, "strip.png")
	if err := os.WriteFile(inpPath, inp, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RenderContactZoomStrip(inpPath, &report, outPath, opts); err != nil {
		t.Fatalf("RenderContactZoomStrip failed: %v", err)
	}
	pngData, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(pngData))
	if err != nil {
		t.Fatalf("decode strip png: %v", err)
	}
	wantW := len(report.Results) * 256
	if cfg.Width != wantW || cfg.Height != 256 {
		t.Fatalf("unexpected strip PNG size: got %dx%d, want %dx256", cfg.Width, cfg.Height, wantW)
	}
}

func TestContactSeamsThinOverlap(t *testing.T) {
	// Rest overlap is 20px vertically (y in [0, 20]). Shifting shoe down by 16px leaves 4px (20% retention < 35%).
	calf := makeRectPart(10, "左小腿", 0, 0, -20, -60, 20, 20)
	shoe := makeRectPart(11, "左鞋", 0, 0, -20, 0, 20, 40)
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{calf, shoe},
		},
		Param: []parameter{
			{
				Name: "身体起伏与屈膝",
				Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 11, Kind: "transform.t.y", Values: mustRaw(t, [][]float64{{0}, {16}})},
				},
			},
		},
	}

	inp := packSyntheticINP(t, m)
	opts := DefaultContactOptions()
	opts.MaxSeamDriftPx = 25 // isolate joint_contact_thin
	report, err := AuditContactSeamsReader(bytes.NewReader(inp), opts)
	if err != nil {
		t.Fatalf("AuditContactSeamsReader failed: %v", err)
	}
	f, ok := hasContactRule(report.Findings, "joint_contact_thin")
	if !ok {
		t.Fatalf("expected joint_contact_thin finding, got %+v", report.Findings)
	}
	if f.Severity != "warn" {
		t.Fatalf("expected warn severity, got %q", f.Severity)
	}
	if f.OverlapRatio >= opts.MinOverlapRetention {
		t.Fatalf("expected overlap ratio < %.2f, got %.3f", opts.MinOverlapRetention, f.OverlapRatio)
	}
	if !report.Passed {
		t.Fatalf("expected Passed=true for warning-only thin overlap")
	}
}

func TestContactSeamsDrift(t *testing.T) {
	// Large horizontal slide keeps strong overlap while seam centroid drifts by 24px (> 16px limit).
	calf := makeRectPart(10, "calf_R", 0, 0, -40, -60, 40, 20)
	shoe := makeRectPart(11, "shoe_R", 0, 0, -40, 0, 40, 40)
	m := &model{
		Nodes: &Part{
			ID: 1, Name: "Root", Type: "Node",
			Children: []*Part{calf, shoe},
		},
		Param: []parameter{
			{
				Name: "KneeBend_R",
				Axis: [][]float64{{0, 1}, {0}},
				Bindings: []binding{
					{Node: 11, Kind: "transform.t.x", Values: mustRaw(t, [][]float64{{0}, {24}})},
				},
			},
		},
	}

	inp := packSyntheticINP(t, m)
	report, err := AuditContactSeamsReader(bytes.NewReader(inp), DefaultContactOptions())
	if err != nil {
		t.Fatalf("AuditContactSeamsReader failed: %v", err)
	}
	f, ok := hasContactRule(report.Findings, "joint_seam_drift")
	if !ok {
		t.Fatalf("expected joint_seam_drift finding, got %+v", report.Findings)
	}
	if f.SeamDriftPx <= 16.0 {
		t.Fatalf("expected SeamDriftPx > 16.0, got %.2f", f.SeamDriftPx)
	}
}

func degToRad(d float64) float64 {
	return d * math.Pi / 180.0
}

func TestAnatomicalROMCleanAndAllRules(t *testing.T) {
	buildRig := func(elbowRad, wristDeg, indexDeg, middleDeg, ringDeg, pinkyDeg, kneeRad, headDeg float64) *model {
		return &model{
			Nodes: &Part{
				ID: 1, Name: "Root", Type: "Node",
				Children: []*Part{
					{ID: 10, Name: "Elbow_L", Type: "Node"},
					{ID: 11, Name: "Wrist_L", Type: "Node"},
					{ID: 12, Name: "finger_index_L", Type: "Node"},
					{ID: 13, Name: "finger_middle_L", Type: "Node"},
					{ID: 14, Name: "finger_ring_L", Type: "Node"},
					{ID: 15, Name: "finger_pinky_L", Type: "Node"},
					{ID: 16, Name: "Knee_L", Type: "Node"},
					{ID: 17, Name: "Head", Type: "Node"},
				},
			},
			Param: []parameter{
				{
					Name: "ArmPose",
					Axis: [][]float64{{0, 1}, {0}},
					Bindings: []binding{
						{Node: 10, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {elbowRad}})},
						{Node: 11, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {degToRad(wristDeg)}})},
					},
				},
				{
					Name: "HandCurl_L",
					Axis: [][]float64{{0, 1}, {0}},
					Bindings: []binding{
						{Node: 12, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {degToRad(indexDeg)}})},
						{Node: 13, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {degToRad(middleDeg)}})},
						{Node: 14, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {degToRad(ringDeg)}})},
						{Node: 15, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {degToRad(pinkyDeg)}})},
					},
				},
				{
					Name: "KneeBend_L",
					Axis: [][]float64{{0, 1}, {0}},
					Bindings: []binding{
						{Node: 16, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {kneeRad}})},
					},
				},
				{
					Name: "HeadRoll",
					Axis: [][]float64{{0, 1}, {0}},
					Bindings: []binding{
						{Node: 17, Kind: "transform.r.z", Values: mustRaw(t, [][]float64{{0}, {degToRad(headDeg)}})},
					},
				},
			},
		}
	}

	// 1. Anatomical clean fixture passes with zero issues.
	cleanINP := packSyntheticINP(t, buildRig(1.2, 30, 40, 45, 50, 55, 0.08, 20))
	cleanRep, err := AuditAnatomicalROMReader(bytes.NewReader(cleanINP), DefaultROMOptions())
	if err != nil {
		t.Fatalf("clean ROM audit failed: %v", err)
	}
	if !cleanRep.Passed || len(cleanRep.Issues) != 0 {
		t.Fatalf("expected clean ROM report, got issues: %+v", cleanRep.Issues)
	}

	// 2. Each of the 6 ROM rules triggers accurately in isolation.
	cases := []struct {
		name string
		m    *model
		rule string
	}{
		{"elbow_overflex", buildRig(2.8, 10, 20, 20, 20, 20, 0.05, 10), "rom_elbow_overflex"},
		{"wrist_overtwist", buildRig(1.0, 75, 20, 20, 20, 20, 0.05, 10), "rom_wrist_overtwist"},
		{"finger_hyperextension_neg", buildRig(1.0, 10, -25, 20, 20, 20, 0.05, 10), "rom_finger_hyperextension"},
		{"finger_hyperextension_pos", buildRig(1.0, 10, 110, 20, 20, 20, 0.05, 10), "rom_finger_hyperextension"},
		{"finger_tendon_violation", buildRig(1.0, 10, 20, 80, 20, 20, 0.05, 10), "rom_finger_tendon_violation"},
		{"knee_overbow", buildRig(1.0, 10, 20, 20, 20, 20, 0.25, 10), "rom_knee_overbow"},
		{"head_overroll", buildRig(1.0, 10, 20, 20, 20, 20, 0.05, 50), "rom_head_overroll"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inp := packSyntheticINP(t, tc.m)
			rep, err := AuditAnatomicalROMReader(bytes.NewReader(inp), DefaultROMOptions())
			if err != nil {
				t.Fatalf("ROM audit failed: %v", err)
			}
			if rep.Passed {
				t.Fatalf("expected Passed=false for %s", tc.name)
			}
			if !hasRule(rep.Issues, tc.rule) {
				t.Fatalf("expected rule %q, got %+v", tc.rule, rep.Issues)
			}
		})
	}
}
