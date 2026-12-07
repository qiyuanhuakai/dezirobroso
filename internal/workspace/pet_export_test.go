package workspace

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/petpack"
	"dezirobroso/internal/pilot"
)

func TestPetExportUsesRevisionRig(t *testing.T) {
	const id = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
	project := pilot.New()
	rev := &project.Revisions[0]
	rev.MotionParts = []pilot.MotionPart{{ID: id, Name: "Eye", Marks: []string{"left-eye-white"}, ExportEnabled: true}}
	var err error
	rev.Rig, err = rev.BindInochiRig(t.Context(), pilot.InochiRig{Parameters: []pilot.InochiParameter{
		{Name: "Eye Close", PetRole: "Blink", Channels: []pilot.InochiChannel{{PartID: id, Property: "opacity", Values: []float32{1, 1, 0}}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	store, _ := setup(t, project)
	dst := filepath.Join(t.TempDir(), "test.dzpet")
	report, err := ExportFile(t.Context(), store.Dir, ExportOptions{Format: "dzpet", Out: dst})
	if err != nil {
		t.Fatal(err)
	}
	model, roles, err := petpack.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	if report.Inochi.Parameters != 1 || len(model.Parameters) != 1 || roles[model.Parameters[0].Name] != "Blink" {
		t.Fatal("missing control mapping")
	}
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	at := bytes.Index(data, []byte("TRNSRTS"))
	if at < 0 {
		t.Fatal("missing model")
	}
	data[at] ^= 1
	if err = os.WriteFile(dst, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = petpack.Open(dst); err == nil {
		t.Fatal("accepted damaged package")
	}
}
