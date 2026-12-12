package main

import (
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func TestStudioLayerLockAndUnlock(t *testing.T) {
	store := workspace.Store{Dir: filepath.Join(t.TempDir(), "project")}
	project := pilot.New()
	head, err := store.Init(project)
	if err != nil {
		t.Fatal(err)
	}
	mark := pilot.Scope{Kind: "mark", ID: "left-eye-iris"}
	object, err := project.Revisions[0].ScopeObject(mark)
	if err != nil {
		t.Fatal(err)
	}
	layer := pilot.Scope{Kind: "layer", ID: object.LayerID}
	s := newStudio()
	s.open(store.Dir, "")
	t.Cleanup(func() { s.cancel() })
	runStudioJob(t, s)
	s.selectObject(layer)
	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("锁定图层")
	runStudioJob(t, s)
	tester.Frame()
	if s.edit == nil || s.edit.candidate == nil || s.edit.candidate.diff.Changed != 0 || !tester.HasText("已锁定") {
		t.Fatal("missing metadata-only lock preview")
	}
	current, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || current != head {
		t.Fatalf("lock preview advanced the saved version: %+v, %v", current, err)
	}
	click("提交修改")
	runStudioJob(t, s)
	s.selectObject(mark)
	s.refresh()
	tester.Frame()
	if s.frame.snapshot.Ref.Number != 2 || !tester.HasText("已锁定") || tester.HasText("修改底色") {
		t.Fatal("locked paint was still editable in the studio")
	}
	s.selectObject(layer)
	s.refresh()
	tester.Frame()
	click("解锁图层")
	runStudioJob(t, s)
	tester.Frame()
	click("提交修改")
	runStudioJob(t, s)
	s.selectObject(mark)
	s.refresh()
	tester.Frame()
	if s.frame.snapshot.Ref.Number != 3 || !tester.HasText("修改底色") {
		t.Fatal("unlock did not restore editing")
	}
}
