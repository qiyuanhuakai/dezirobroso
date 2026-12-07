package workspace

import (
	"bytes"
	"encoding/json"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestRigRevision(t *testing.T) {
	const id = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
	project := pilot.New()
	project.Revisions[0].MotionParts = []pilot.MotionPart{{ID: id, Name: "eye", Marks: []string{"left-eye-white"}, ExportEnabled: true}}
	store, head := setup(t, project)
	rig := pilot.InochiRig{Meshes: map[string]pilot.InochiGrid{id: {Rows: 2, Columns: 3}}, Parameters: []pilot.InochiParameter{
		{Name: "Blink", Channels: []pilot.InochiChannel{{PartID: id, Property: "opacity", Values: []float32{1, 1, 0}}}},
	}}
	req := geometryRequest(head, []string{RigMappingID}, EditOperation{Op: "set_inochi_rig", PartID: RigMappingID, Rig: &rig})
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	req, err = ReadRequest(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	trial := preview(t, store, req)
	if !trial.Candidate.Edit.RigChanged || trial.Candidate.Rig.Parameters[0].ID != "Blink" || trial.Candidate.Rig.Rest[id].Geometry == "" {
		t.Fatal("missing rig migration or registration")
	}
	trial.Candidate.Rig.Parameters[0].Name = "forged"
	_, _, err = store.Commit(t.Context(), trial)
	expectCode(t, err, "E_WRITE_SCOPE")
	trial.Candidate.Rig.Parameters[0].Name = "Blink"
	if _, _, err = store.Commit(t.Context(), trial); err != nil {
		t.Fatal(err)
	}
	saved, proj, err := store.Read()
	if err != nil {
		t.Fatal(err)
	}
	rev := proj.Revisions[1]
	if rev.Rig == nil || rev.Rig.Parameters[0].ID != "Blink" {
		t.Fatal("rig not restored")
	}
	rev.Rig.Meshes[id] = pilot.InochiGrid{Rows: 3, Columns: 2}
	expectCode(t, rev.Validate(), "E_REBIND")
	clear := geometryRequest(saved, []string{RigMappingID}, EditOperation{Op: "clear_inochi_rig", PartID: RigMappingID})
	clear.RequestID = "clear-rig"
	if _, _, err = store.Commit(t.Context(), preview(t, store, clear)); err != nil {
		t.Fatal(err)
	}
	current, proj, err := store.Read()
	if err != nil || proj.Revisions[2].Rig != nil {
		t.Fatal("clear failed", err)
	}
	_, _, err = store.Restore(t.Context(), RestoreRequest{ProtocolVersion: "0.1", RequestID: "restore-rig", ProjectID: head.ProjectID, Base: current.Current, Source: saved.Current})
	if err != nil {
		t.Fatal(err)
	}
	_, proj, err = store.Read()
	if err != nil || proj.Revisions[3].Rig == nil || proj.Revisions[3].Rig.Rest[id].Geometry != trial.Candidate.Rig.Rest[id].Geometry {
		t.Fatal("lost rig on restore", err)
	}
}
