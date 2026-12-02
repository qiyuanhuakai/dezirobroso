package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestCheckProposalAuditsWithoutPublishing(t *testing.T) {
	project := pilot.New()
	rev := project.Revisions[0]
	store, head := setup(t, project)
	id := "left-eye-iris"
	req := geometryRequest(head, []string{id}, EditOperation{
		Op: "set_material_rgb", PartID: id, Slot: "base", RGB: []int{220, 128, 58},
	})
	req.PixelGuard = &PixelGuard{
		BaseRevisionSHA256: head.Current.Blob, RenderProfile: rev.Profile,
		AllowedRect: &[4]int{0, 0, rev.Width, rev.Height},
	}
	plan, err := store.Plan(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	expectCode(t, store.CheckProposal(t.Context(), plan), "E_PREVIEW_REQUIRED")
	proposal := preview(t, store, req)
	if err := store.CheckProposal(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}
	forged := proposal
	forged.ChangedIDs = []string{"right-eye-iris"}
	expectCode(t, store.CheckProposal(t.Context(), forged), "E_PROPOSAL_INVALID")
	current, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || current != head {
		t.Fatalf("checking proposals changed the head: %+v, %v", current, err)
	}
	if _, _, err := store.Commit(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}
	expectCode(t, store.CheckProposal(t.Context(), proposal), "E_REVISION_CONFLICT")
}

func TestExportInochiProposalMatchesCommittedModel(t *testing.T) {
	project := pilot.New()
	const iris = "left-eye-iris"
	const white = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
	project.Revisions[0].MotionParts = []pilot.MotionPart{
		{ID: white, Name: "眼白", ExportEnabled: true, Marks: []string{"left-eye-white"}},
		{ID: "ad7545fb-2ec7-4aed-ad81-4c4b6a8ba70d", Name: "虹膜", ExportEnabled: true, Marks: []string{iris},
			Clip: &pilot.MotionClip{TargetPartID: white, ShapeID: "left-eye"}},
	}
	store, head := setup(t, project)
	request := geometryRequest(head, []string{iris}, EditOperation{
		Op: "set_material_rgb", PartID: iris, Slot: "base", RGB: []int{220, 128, 58},
	})
	proposal := preview(t, store, request)
	outputs := t.TempDir()
	opts := ExportOptions{Format: "inp", Out: filepath.Join(outputs, "preview.inp"), Proposal: &proposal}
	report, err := ExportFile(t.Context(), store.Dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	if report.Revision != nil || report.Base == nil || *report.Base != head.Current ||
		report.CandidateDigest != proposal.CandidateDigest {
		t.Fatalf("incorrect source for trial model: %+v", report)
	}
	baseline, err := ExportFile(t.Context(), store.Dir, ExportOptions{Format: "inp", Out: filepath.Join(outputs, "base.inp")})
	if err != nil || baseline.Revision == nil || *baseline.Revision != head.Current || baseline.SHA256 == report.SHA256 {
		t.Fatalf("expected an unchanged base with a different texture: %+v, %v", baseline, err)
	}
	if _, _, err := store.Commit(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}
	saved, err := ExportFile(t.Context(), store.Dir, ExportOptions{Format: "inp", Out: filepath.Join(outputs, "saved.inp")})
	if err != nil || saved.SHA256 != report.SHA256 {
		t.Fatalf("committed export differs from trial model: %+v, %v", saved, err)
	}
	opts.Out = filepath.Join(outputs, "stale.inp")
	_, err = ExportFile(t.Context(), store.Dir, opts)
	expectCode(t, err, "E_REVISION_CONFLICT")
	if _, err := os.Stat(opts.Out); !os.IsNotExist(err) {
		t.Fatalf("stale candidate export created an output: %v", err)
	}
}
