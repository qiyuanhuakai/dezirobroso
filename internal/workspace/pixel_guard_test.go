package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestPixelGuardRectangleProofSurvivesCommitAndRetry(t *testing.T) {
	store, head := setup(t, pilot.New())
	req := request(head, "guarded-color", 60)
	req.PixelGuard = &PixelGuard{BaseRevisionSHA256: head.Current.Blob, RenderProfile: pilot.RenderProfile,
		AllowedRect: &[4]int{0, 0, 1, 1}}
	_, err := store.Preview(t.Context(), req)
	rejected := pixelViolation(t, err)
	if rejected.Changed.Changed == 0 || rejected.Outside != rejected.Changed {
		t.Fatalf("all visible iris pixels should be out of bounds: %+v", rejected)
	}

	unprotected := req
	unprotected.PixelGuard = nil
	candidateWithoutGuard, err := store.Plan(t.Context(), unprotected)
	if err != nil {
		t.Fatal(err)
	}
	// A preview cache record cannot substitute for checking the candidate.
	candidateWithoutGuard.Request, candidateWithoutGuard.Version = req, 2
	candidateWithoutGuard.RequestDigest, _, err = proposalDigests(req, candidateWithoutGuard.Candidate)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.issue(t.Context(), candidateWithoutGuard); err != nil {
		t.Fatal(err)
	}
	_, _, err = store.Commit(t.Context(), candidateWithoutGuard)
	if report := pixelViolation(t, err); !reflect.DeepEqual(report, rejected) {
		t.Fatalf("commit and preview measured different out-of-bounds pixels: %+v", report)
	}

	req.PixelGuard.AllowedRect = &rejected.Changed.Bounds
	plan, err := store.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Version != 2 || plan.PixelGuard.Outside.Changed != 0 || plan.PixelGuard.Changed != rejected.Changed {
		t.Fatalf("unanticipated protected plan: %+v", plan.PixelGuard)
	}
	_, _, err = store.Commit(t.Context(), plan)
	expectCode(t, err, "E_PREVIEW_REQUIRED")

	candidate := preview(t, store, req)
	wire, err := json.Marshal(candidate)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err = ReadProposal(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	forged := candidate
	altered := *candidate.PixelGuard
	altered.Changed.Changed--
	forged.PixelGuard = &altered
	_, _, err = store.Commit(t.Context(), forged)
	expectCode(t, err, "E_PROPOSAL_INVALID")

	receipt, replayed, err := store.Commit(t.Context(), candidate)
	if err != nil || replayed || !reflect.DeepEqual(receipt.PixelGuard, candidate.PixelGuard) {
		t.Fatalf("guard report was not committed: %+v, %v", receipt, err)
	}
	_, saved, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || saved[0].Receipt == nil || !reflect.DeepEqual(saved[0].Receipt.PixelGuard, receipt.PixelGuard) {
		t.Fatalf("guard report did not survive opening the revision: %v", err)
	}
	retry, replayed, err := store.Commit(t.Context(), candidate)
	if err != nil || !replayed || !reflect.DeepEqual(retry, receipt) {
		t.Fatalf("guarded retry returned a different receipt: %+v, %v", retry, err)
	}
}

func TestPixelGuardChecksOldFootprintAndLocksMaskToBaseline(t *testing.T) {
	plan := pilot.Plan{
		Format: pilot.PlanFormat, Canvas: [2]int{pilot.Width, pilot.Height},
		Brief: pilot.Brief{Title: "像素保护", Prompt: "测试轮廓和遮罩"},
		Shapes: map[string]pilot.Shape{
			"patch":    {Path: "M 10 10 L 22 10 L 22 22 L 10 22 Z"},
			"triangle": {Path: "M 10 10 L 22 10 L 10 22 Z"},
		},
		Layers: []pilot.Layer{{ID: "fabric", Name: "布料", Marks: []pilot.Mark{
			{ID: "paint", Stage: pilot.Base, Source: "patch", Color: "#a08080"},
		}}},
	}
	wire, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	project, err := pilot.ReadPlan(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	store, head := setup(t, project)
	mask := &PixelGuard{BaseRevisionSHA256: head.Current.Blob, RenderProfile: pilot.RenderProfile, AllowedMaskShapeID: "patch"}
	move := geometryRequest(head, []string{"patch", "paint"}, EditOperation{
		Op: "set_path", PartID: "patch", Path: &PathEdit{Target: "shape", Value: "M 16 10 L 30 10 L 30 22 L 16 22 Z"},
	})
	move.PixelGuard = mask
	_, err = store.Preview(t.Context(), move)
	report := pixelViolation(t, err)
	if report.Outside != (pilot.PixelDiff{Changed: 96, Bounds: [4]int{22, 10, 8, 12}}) {
		t.Fatalf("candidate expanded its own mask: %+v", report.Outside)
	}
	move.PixelGuard = &PixelGuard{BaseRevisionSHA256: head.Current.Blob, RenderProfile: pilot.RenderProfile,
		AllowedRect: &[4]int{16, 10, 14, 12}}
	_, err = store.Preview(t.Context(), move)
	report = pixelViolation(t, err)
	if report.Outside != (pilot.PixelDiff{Changed: 72, Bounds: [4]int{10, 10, 6, 12}}) {
		t.Fatalf("erased pixels from the old footprint were not checked: %+v", report.Outside)
	}

	recolor := geometryRequest(head, []string{"paint"}, EditOperation{
		Op: "set_material_rgb", PartID: "paint", Slot: "base", RGB: []int{200, 80, 80},
	})
	recolor.PixelGuard = mask
	candidate := preview(t, store, recolor)
	if candidate.PixelGuard.Changed.Changed != 144 || candidate.PixelGuard.Outside.Changed != 0 {
		t.Fatalf("baseline mask should permit a recolor of its full fill: %+v", candidate.PixelGuard)
	}
	triangle := *mask
	triangle.AllowedMaskShapeID = "triangle"
	recolor.PixelGuard = &triangle
	_, err = store.Preview(t.Context(), recolor)
	report = pixelViolation(t, err)
	if report.Outside.Changed == 0 || report.Outside.Changed >= report.Changed.Changed {
		t.Fatalf("triangular coverage was not used as the mask: %+v", report)
	}
	active, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || active != head {
		t.Fatalf("preview changed the accepted revision: %+v, %v", active, err)
	}
}

func TestPixelGuardRejectsIllDefinedScopes(t *testing.T) {
	store, head := setup(t, pilot.New())
	req := request(head, "guard-invalid", 60)
	wire, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{
		`null`,
		`{"base_revision_sha256":"SHA","render_profile":"PROFILE","allowed_rect_xywh":[null,0,1,1]}`,
		`{"base_revision_sha256":"SHA","render_profile":"PROFILE","allowed_rect_xywh":[0,0,1]}`,
		`{"base_revision_sha256":"SHA","render_profile":"PROFILE","allowed_rect_xywh":[0,0,1,1,2]}`,
		`{"base_revision_sha256":"SHA","render_profile":"PROFILE","allowed_rect_xywh":[0,0,1,1],"allowed_mask_shape_id":"left-eye"}`,
		`{"base_revision_sha256":"SHA","render_profile":"PROFILE","allowed_mask_shape_id":"left-eye","extra":1}`,
	} {
		scope = strings.NewReplacer("SHA", head.Current.Blob, "PROFILE", pilot.RenderProfile).Replace(scope)
		_, err := ReadRequest(strings.NewReader(string(wire[:len(wire)-1]) + `,"pixel_guard":` + scope + "}"))
		expectCode(t, err, "E_SCHEMA")
	}
	req.PixelGuard = &PixelGuard{BaseRevisionSHA256: strings.Repeat("0", 64), RenderProfile: pilot.RenderProfile,
		AllowedRect: &[4]int{0, 0, 1, 1}}
	_, err = store.Plan(t.Context(), req)
	expectCode(t, err, "E_REVISION_CONFLICT")
	req.PixelGuard.BaseRevisionSHA256 = head.Current.Blob
	req.PixelGuard.RenderProfile = "unsupported-rgba8"
	_, err = store.Plan(t.Context(), req)
	expectCode(t, err, "E_PIXEL_PROFILE")
	req.PixelGuard.RenderProfile = pilot.RenderProfile
	req.PixelGuard.AllowedRect = &[4]int{pilot.Width - 1, 0, 2, 1}
	_, err = store.Plan(t.Context(), req)
	expectCode(t, err, "E_SCHEMA")
	req.PixelGuard.AllowedRect, req.PixelGuard.AllowedMaskShapeID = nil, "unknown"
	_, err = store.Plan(t.Context(), req)
	expectCode(t, err, "E_ID")
}

func pixelViolation(t *testing.T, err error) PixelGuardReport {
	t.Helper()
	var violation *PixelGuardViolation
	if !errors.As(err, &violation) {
		t.Fatalf("expected a pixel guard violation, got %v", err)
	}
	return violation.Report
}
