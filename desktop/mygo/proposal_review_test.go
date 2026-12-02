package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func TestStudioReviewsAndCommitsFrozenExternalProposal(t *testing.T) {
	root := t.TempDir()
	store := workspace.Store{Dir: filepath.Join(root, "project")}
	project := pilot.New()
	head, err := store.Init(project)
	if err != nil {
		t.Fatal(err)
	}
	rev := project.Revisions[0]
	mark := "left-eye-iris"
	proposal, err := store.Preview(t.Context(), workspace.Request{
		ProtocolVersion: "0.1", RequestID: "external-preview", ProjectID: head.ProjectID, BaseRevision: 1,
		AllowedWriteIDs: []string{mark},
		Ops:             []workspace.EditOperation{{Op: "set_material_rgb", PartID: mark, Slot: "base", RGB: []int{230, 190, 120}}},
		PixelGuard: &workspace.PixelGuard{
			BaseRevisionSHA256: head.Current.Blob, RenderProfile: rev.Profile,
			AllowedRect: &[4]int{0, 0, rev.Width, rev.Height},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	save := func(name string, p workspace.Proposal) string {
		t.Helper()
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	path := save("proposal.json", proposal)
	forged := proposal
	forged.CandidateDigest = "forged"
	s := newStudio()
	s.open(store.Dir, "")
	t.Cleanup(func() { s.cancel() })
	runStudioJob(t, s)
	tester := ui.NewTester(s.view, 1160, 760)
	s.beginProposalReview(save("forged.json", forged))
	runStudioJob(t, s)
	tester.Frame()
	if s.edit.candidate != nil || s.edit.message == "" || tester.HasText("提交修改") {
		t.Fatal("invalid proposal entered review")
	}
	if err := tester.Click("关闭审阅"); err != nil {
		t.Fatal(err)
	}
	s.beginProposalReview(path)
	runStudioJob(t, s)
	tester.Frame()
	if s.edit == nil || s.edit.candidate == nil {
		t.Fatal("issued proposal was not displayed")
	}
	if !tester.HasText("审阅候选") || !tester.HasText("修改影响") || !tester.HasText("允许区外无变化") ||
		s.edit.candidate.proposal.CandidateDigest != proposal.CandidateDigest {
		t.Fatal("review did not show the exact proposal and guard")
	}
	if current, _, err := store.ReadSnapshots(t.Context(), ""); err != nil || current != head {
		t.Fatalf("loading a proposal advanced the project: %+v, %v", current, err)
	}
	digest := pilot.RenderDigest(rev.Profile, s.edit.candidate.after)
	if err := tester.Click("提交修改"); err != nil {
		t.Fatal(err)
	}
	runStudioJob(t, s)
	if s.frame.snapshot.Ref.Number != 2 || s.frame.snapshot.Receipt.CandidateDigest != proposal.CandidateDigest ||
		s.frame.digest != digest || s.edit != nil {
		t.Fatal("published result differs from the reviewed proposal")
	}
}
