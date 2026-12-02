package workspace

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestMotionMappingIsScopedAndPreservesFrozenDrawing(t *testing.T) {
	const whiteID = "53c8ddec-c3ad-4d9b-8849-1938be7be7e2"
	const irisID = "ad7545fb-2ec7-4aed-ad81-4c4b6a8ba70d"
	project := pilot.New()
	store, head := setup(t, project)
	parts := []pilot.MotionPart{
		{ID: whiteID, Name: "眼白", ExportEnabled: true, Marks: []string{"left-eye-white"}},
		{ID: irisID, Name: "虹膜", ExportEnabled: true, Marks: []string{"left-eye-iris"},
			Clip: &pilot.MotionClip{TargetPartID: whiteID, ShapeID: "left-eye"}},
	}
	request := geometryRequest(head, []string{MotionMappingID}, EditOperation{
		Op: "set_motion_parts", PartID: MotionMappingID, MotionParts: &parts,
	})
	_, err := store.Plan(t.Context(), request)
	expectCode(t, err, "E_WRITE_SCOPE")
	request.AllowedWriteIDs = append(request.AllowedWriteIDs, "motion-part:"+whiteID, "motion-part:"+irisID)
	wire, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	request, err = ReadRequest(bytes.NewReader(wire))
	if err != nil {
		t.Fatal(err)
	}
	candidate := preview(t, store, request)
	if !slices.Equal(candidate.ChangedIDs, request.AllowedWriteIDs) ||
		!candidate.Candidate.Edit.MotionOrderChanged ||
		!reflect.DeepEqual(candidate.Candidate.Frozen, project.Revisions[0].Frozen) {
		t.Fatalf("motion mapping produced unexpected drawing changes: %+v", candidate.Candidate.Edit)
	}
	forged := candidate
	forged.Candidate.MotionParts = slices.Clone(candidate.Candidate.MotionParts)
	forged.Candidate.MotionParts[0].Name = "另一个名字"
	_, _, err = store.Commit(t.Context(), forged)
	expectCode(t, err, "E_WRITE_SCOPE")
	added, _, err := store.Commit(t.Context(), candidate)
	if err != nil {
		t.Fatal(err)
	}
	head, reopened, err := store.Read()
	if err != nil || !reflect.DeepEqual(reopened.Revisions[1].MotionParts, parts) {
		t.Fatalf("saved motion map did not reopen: %v", err)
	}

	badOrder := []pilot.MotionPart{parts[1], parts[0]}
	bad := geometryRequest(head, []string{MotionMappingID}, EditOperation{
		Op: "set_motion_parts", PartID: MotionMappingID, MotionParts: &badOrder,
	})
	_, err = store.Plan(t.Context(), bad)
	expectCode(t, err, "E_MOTION_MAPPING")

	empty := []pilot.MotionPart{}
	remove := geometryRequest(head, request.AllowedWriteIDs, EditOperation{
		Op: "set_motion_parts", PartID: MotionMappingID, MotionParts: &empty,
	})
	remove.RequestID = "remove-motion-map"
	proposal := preview(t, store, remove)
	view, err := pilot.PreviewMotionChange(t.Context(), reopened.Revisions[1], proposal.Candidate)
	if err != nil || !slices.Equal(view.Comparison.Removed, []string{whiteID, irisID}) {
		t.Fatalf("missing removal comparison: %v", err)
	}
	cleared, _, err := store.Commit(t.Context(), proposal)
	if err != nil || added.IRDigest != cleared.IRDigest {
		t.Fatalf("clearing the motion map changed the drawing IR: %v", err)
	}
	_, reopened, err = store.Read()
	if err != nil || reopened.Revisions[2].MotionParts != nil || len(reopened.Revisions[1].MotionParts) != 2 {
		t.Fatalf("clearing the map changed historical content: %v", err)
	}
}
