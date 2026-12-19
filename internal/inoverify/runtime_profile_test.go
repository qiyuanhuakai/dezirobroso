package inoverify

import (
	"slices"
	"strings"
	"testing"
)

func TestVerifyINPRuntimeProfileStock(t *testing.T) {
	raw, _ := makeSampleINP(t, nil, nil, 1)
	doc, err := ParseINP(raw)
	if err != nil {
		t.Fatal(err)
	}
	children := doc.Root()["children"].([]any)
	// Add every remaining stock Inochi2D v0.8.7 node type.
	stockExtras := []string{"Puppet", "Mask", "Composite", "MeshGroup", "SimplePhysics", "Camera"}
	for i, typ := range stockExtras {
		children = append(children, map[string]any{
			"uuid":      uint32(100 + i),
			"name":      "Stock_" + typ,
			"type":      typ,
			"transform": map[string]any{"trans": []float64{0, 0, 0}},
		})
	}
	doc.Root()["children"] = children
	encoded, err := EncodeINP(doc)
	if err != nil {
		t.Fatal(err)
	}

	rep, err := VerifyINPBytes(encoded)
	if err != nil {
		t.Fatalf("VerifyINPBytes failed: %v", err)
	}
	if rep["ok"] != true || rep["valid"] != true {
		t.Fatalf("expected valid stock model, got errors=%v", rep["errors"])
	}
	if rep["runtime_profile"] != "stock-inochi-0.8" {
		t.Fatalf("expected runtime_profile=stock-inochi-0.8, got %v", rep["runtime_profile"])
	}
	if rep["required_backend"] != "inochi2d-0.8" {
		t.Fatalf("expected required_backend=inochi2d-0.8, got %v", rep["required_backend"])
	}
	feats, ok := rep["nijilive_features"].([]string)
	if !ok || len(feats) != 0 {
		t.Fatalf("expected empty nijilive_features slice, got %#v", rep["nijilive_features"])
	}
	warns := strings.Join(rep["warnings"].([]string), "\n")
	if strings.Contains(warns, "unknown node type") || strings.Contains(warns, "nijilive-ext") {
		t.Fatalf("unexpected warnings on stock model:\n%s", warns)
	}
}

func TestVerifyINPRuntimeProfileNijiliveNodeTypes(t *testing.T) {
	raw, _ := makeSampleINP(t, nil, nil, 1)
	doc, err := ParseINP(raw)
	if err != nil {
		t.Fatal(err)
	}
	children := doc.Root()["children"].([]any)
	extTypes := []string{"PathDeformer", "GridDeformer", "DynamicComposite", "DepthBone", "DepthRigRoot"}
	for i, typ := range extTypes {
		children = append(children, map[string]any{
			"uuid":      uint32(200 + i),
			"name":      "Niji_" + typ,
			"type":      typ,
			"transform": map[string]any{"trans": []float64{0, 0, 0}},
		})
	}
	doc.Root()["children"] = children
	encoded, err := EncodeINP(doc)
	if err != nil {
		t.Fatal(err)
	}

	rep, err := VerifyINPBytes(encoded)
	if err != nil {
		t.Fatalf("VerifyINPBytes failed: %v", err)
	}
	if rep["ok"] != true || rep["valid"] != true {
		t.Fatalf("expected structurally valid nijilive-ext model, got errors=%v", rep["errors"])
	}
	if rep["runtime_profile"] != "nijilive-ext" {
		t.Fatalf("expected runtime_profile=nijilive-ext, got %v", rep["runtime_profile"])
	}
	if rep["required_backend"] != "nijilive" {
		t.Fatalf("expected required_backend=nijilive, got %v", rep["required_backend"])
	}
	feats, ok := rep["nijilive_features"].([]string)
	if !ok {
		t.Fatalf("expected []string nijilive_features, got %T", rep["nijilive_features"])
	}
	for _, typ := range extTypes {
		if !slices.Contains(feats, "node type "+typ) {
			t.Errorf("missing feature %q in %v", "node type "+typ, feats)
		}
	}
	warns := strings.Join(rep["warnings"].([]string), "\n")
	if strings.Contains(warns, "unknown node type") {
		t.Errorf("known nijilive node types should not emit unknown node type warning:\n%s", warns)
	}
	if !strings.Contains(warns, "nijilive-ext") || !strings.Contains(warns, "Inochi Session 0.8") {
		t.Errorf("expected clear Inochi Session 0.8 incompatibility warning, got:\n%s", warns)
	}
}

func TestVerifyINPRuntimeProfileWeldingAndParamLink(t *testing.T) {
	raw, _ := makeSampleINP(t, nil, nil, 1)
	doc, err := ParseINP(raw)
	if err != nil {
		t.Fatal(err)
	}
	part := doc.Root()["children"].([]any)[0].(map[string]any)
	part["welded"] = []any{map[string]any{"target": uint32(1), "indices": []int{0, 1}}}

	params := doc.Payload["param"].([]any)
	p0 := params[0].(map[string]any)
	p0["bindings"] = append(p0["bindings"].([]any), map[string]any{
		"node":       part["uuid"],
		"param_name": "transform.t.y",
		"param-link": map[string]any{"source": uint32(10), "scale": 1.0},
	})
	encoded, err := EncodeINP(doc)
	if err != nil {
		t.Fatal(err)
	}

	rep, err := VerifyINPBytes(encoded)
	if err != nil {
		t.Fatalf("VerifyINPBytes failed: %v", err)
	}
	if rep["runtime_profile"] != "nijilive-ext" || rep["required_backend"] != "nijilive" {
		t.Fatalf("expected nijilive-ext profile, got profile=%v backend=%v", rep["runtime_profile"], rep["required_backend"])
	}
	feats := strings.Join(rep["nijilive_features"].([]string), "; ")
	if !strings.Contains(feats, "welded") || !strings.Contains(feats, "param-link") {
		t.Fatalf("expected welded and param-link in nijilive_features, got %q", feats)
	}
	warns := strings.Join(rep["warnings"].([]string), "\n")
	if !strings.Contains(warns, "nijilive-ext") {
		t.Fatalf("expected nijilive-ext warning, got:\n%s", warns)
	}
}
