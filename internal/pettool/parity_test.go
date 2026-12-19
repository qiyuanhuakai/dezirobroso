package pettool

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func jsonEqualClose(t *testing.T, path string, got, want any) {
	t.Helper()
	switch w := want.(type) {
	case nil:
		if got != nil {
			t.Fatalf("%s: got %#v, want nil", path, got)
		}
	case bool:
		g, ok := got.(bool)
		if !ok || g != w {
			t.Fatalf("%s: got %#v, want %v", path, got, w)
		}
	case string:
		g, ok := got.(string)
		if !ok || g != w {
			t.Fatalf("%s: got %#v, want %q", path, got, w)
		}
	case float64:
		g, ok := got.(float64)
		if !ok || math.Abs(g-w) > 1e-12 {
			t.Fatalf("%s: got %#v, want %v (diff=%v)", path, got, w, math.Abs(g-w))
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			t.Fatalf("%s: len got %#v, want len %d", path, got, len(w))
		}
		for i := range w {
			jsonEqualClose(t, path+"["+strconv.Itoa(i)+"]", g[i], w[i])
		}
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok || len(g) != len(w) {
			t.Fatalf("%s: map got %#v, want %#v", path, got, want)
		}
		for k, wv := range w {
			gv, exists := g[k]
			if !exists {
				t.Fatalf("%s.%s: missing in got", path, k)
			}
			jsonEqualClose(t, path+"."+k, gv, wv)
		}
	default:
		t.Fatalf("%s: unsupported want type %T", path, want)
	}
}

func toGeneric(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

func TestPythonParityPetRig(t *testing.T) {
	fixturePath := filepath.Join("..", "pyparity", "testdata", "pet_rig.json")
	raw, err := os.ReadFile(fixturePath)
	if os.IsNotExist(err) {
		t.Skip("pyparity fixture not present")
	}
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var doc struct {
		Input    map[string]json.RawMessage `json:"input"`
		Expected map[string]any             `json:"expected"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}

	t.Run("edit_mesh", func(t *testing.T) {
		var in struct {
			Source       Rig     `json:"source"`
			PartID       string  `json:"part_id"`
			Triangles    []int   `json:"triangles"`
			Mirror       bool    `json:"mirror"`
			FreeVertices []int   `json:"free_vertices"`
			Travel       float64 `json:"travel"`
		}
		if err := json.Unmarshal(doc.Input["edit_mesh"], &in); err != nil {
			t.Fatal(err)
		}
		got, err := EditMesh(in.Source, in.PartID, in.Triangles, in.Mirror, in.FreeVertices, in.Travel)
		if err != nil {
			t.Fatal(err)
		}
		jsonEqualClose(t, "edit_mesh", toGeneric(t, got), doc.Expected["edit_mesh"])
	})

	t.Run("contour_mesh", func(t *testing.T) {
		var in struct {
			Source  Rig          `json:"source"`
			PartID  string       `json:"part_id"`
			Contour [][2]float64 `json:"contour"`
		}
		if err := json.Unmarshal(doc.Input["contour_mesh"], &in); err != nil {
			t.Fatal(err)
		}
		got, err := ContourMesh(in.Source, in.PartID, in.Contour)
		if err != nil {
			t.Fatal(err)
		}
		jsonEqualClose(t, "contour_mesh", toGeneric(t, got), doc.Expected["contour_mesh"])
	})

	t.Run("attach_part", func(t *testing.T) {
		var in struct {
			Source     Rig        `json:"source"`
			SourcePart string     `json:"source_part"`
			TargetPart string     `json:"target_part"`
			Point      [2]float64 `json:"point"`
			Travel     float64    `json:"travel"`
		}
		if err := json.Unmarshal(doc.Input["attach_part"], &in); err != nil {
			t.Fatal(err)
		}
		if in.Travel == 0 {
			in.Travel = 32.0
		}
		got, err := AttachPart(in.Source, in.SourcePart, in.TargetPart, in.Point, in.Travel)
		if err != nil {
			t.Fatal(err)
		}
		jsonEqualClose(t, "attach_part", toGeneric(t, got), doc.Expected["attach_part"])
	})

	t.Run("transfer_shape_anchor", func(t *testing.T) {
		var in struct {
			Source     Rig                `json:"source"`
			Parameter  string             `json:"parameter"`
			SourcePart string             `json:"source_part"`
			TargetPart string             `json:"target_part"`
			Anchor     map[string]float64 `json:"anchor"`
			Vertices   []int              `json:"vertices"`
		}
		if err := json.Unmarshal(doc.Input["transfer_shape_anchor"], &in); err != nil {
			t.Fatal(err)
		}
		var anchor []Sample
		for k, w := range in.Anchor {
			idx, err := strconv.Atoi(k)
			if err != nil {
				t.Fatal(err)
			}
			anchor = append(anchor, Sample{Vertex: idx, Weight: w})
		}
		got, err := TransferShape(in.Source, in.Parameter, in.SourcePart, in.TargetPart, TransferOptions{
			Anchor:   anchor,
			Vertices: in.Vertices,
		})
		if err != nil {
			t.Fatal(err)
		}
		jsonEqualClose(t, "transfer_shape_anchor", toGeneric(t, got), doc.Expected["transfer_shape_anchor"])
	})

	t.Run("transfer_shape_mirror", func(t *testing.T) {
		var in struct {
			Source     Rig         `json:"source"`
			Parameter  string      `json:"parameter"`
			SourcePart string      `json:"source_part"`
			TargetPart string      `json:"target_part"`
			Mirror     bool        `json:"mirror"`
			Center     *[2]float64 `json:"center"`
			Radius     float64     `json:"radius"`
		}
		if err := json.Unmarshal(doc.Input["transfer_shape_mirror"], &in); err != nil {
			t.Fatal(err)
		}
		got, err := TransferShape(in.Source, in.Parameter, in.SourcePart, in.TargetPart, TransferOptions{
			Mirror: in.Mirror,
			Center: in.Center,
			Radius: in.Radius,
		})
		if err != nil {
			t.Fatal(err)
		}
		jsonEqualClose(t, "transfer_shape_mirror", toGeneric(t, got), doc.Expected["transfer_shape_mirror"])
	})

	t.Run("accessory_template", func(t *testing.T) {
		var in struct {
			Source   Rig               `json:"source"`
			Parts    map[string]string `json:"parts"`
			Anchor   [2]float64        `json:"anchor"`
			Strength float64           `json:"strength"`
		}
		if err := json.Unmarshal(doc.Input["accessory_template"], &in); err != nil {
			t.Fatal(err)
		}
		rig, info, err := AccessoryTemplate(in.Source, in.Parts, in.Anchor, AccessoryOptions{Strength: in.Strength})
		if err != nil {
			t.Fatal(err)
		}
		jsonEqualClose(t, "accessory_template", toGeneric(t, map[string]any{"rig": rig, "info": info}), doc.Expected["accessory_template"])

		mrig, minfo, err := AccessoryTemplate(in.Source, in.Parts, in.Anchor, AccessoryOptions{Strength: in.Strength, Mirror: true})
		if err != nil {
			t.Fatal(err)
		}
		jsonEqualClose(t, "accessory_template_mirror", toGeneric(t, map[string]any{"rig": mrig, "info": minfo}), doc.Expected["accessory_template_mirror"])
	})

	t.Run("repair_folds", func(t *testing.T) {
		var in struct {
			Source  Rig               `json:"source"`
			Audit   AuditReport       `json:"audit"`
			PartIDs map[string]string `json:"part_ids"`
			Floor   float64           `json:"floor"`
		}
		if err := json.Unmarshal(doc.Input["repair_folds"], &in); err != nil {
			t.Fatal(err)
		}
		if in.Floor == 0 {
			in.Floor = DefaultRepairFloor
		}
		partIDs := make(map[int]string, len(in.PartIDs))
		for k, v := range in.PartIDs {
			id, err := strconv.Atoi(k)
			if err != nil {
				t.Fatal(err)
			}
			partIDs[id] = v
		}
		rig, changes, skipped, poses, err := RepairFolds(in.Source, in.Audit, partIDs, in.Floor)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]any{"rig": rig, "changes": changes, "skipped": skipped, "poses": poses}
		jsonEqualClose(t, "repair_folds", toGeneric(t, got), doc.Expected["repair_folds"])
	})
}
