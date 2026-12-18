package workspace

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
)

func TestVariantWorkflowCommitExportAndSheet(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	projDir := filepath.Join(dir, "proj")
	store := Store{Dir: projDir}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	_, snaps, err := store.ReadSnapshots(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	baseLayer := snaps[0].Revision.Layers[len(snaps[0].Revision.Layers)-1].ID

	// 1. Tag existing top layer as default in swap group "gesture" and add an alternate "heart" layer atomically!
	req := Request{
		ProtocolVersion: protocolVersion,
		RequestID:       "req-variant-01",
		ProjectID:       head.ProjectID,
		BaseRevision:    head.Current.Number,
		AllowedWriteIDs: []string{baseLayer, "gesture-heart", "heart-fill"},
		Ops: []EditOperation{
			{
				Op:     "set_layer_variant",
				PartID: baseLayer,
				Variant: &LayerVariant{
					Alternate:    false,
					VariantGroup: "gesture",
					VariantName:  "default",
				},
			},
			{
				Op:     "add_layer",
				PartID: "gesture-heart",
				Layer: &LayerAddition{
					Name:         "比心手势差分",
					AfterLayerID: baseLayer,
					Alternate:    true,
					VariantGroup: "gesture",
					VariantName:  "heart",
					Marks: []pilot.Mark{
						{
							ID:    "heart-fill",
							Stage: pilot.Base,
							Color: "#ff3366",
							Path:  "M 40 40 L 90 40 L 90 90 L 40 90 Z",
						},
					},
				},
			},
		},
	}
	prop, err := store.Preview(ctx, req)
	if err != nil {
		t.Fatalf("Preview failed: %v", err)
	}
	if _, _, err := store.Commit(ctx, prop); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}

	// 2. ListVariants reports the "gesture" swap group with default & heart
	listed, err := ListVariants(ctx, projDir, "")
	if err != nil {
		t.Fatalf("ListVariants failed: %v", err)
	}
	if len(listed.Catalog.Groups) != 1 || listed.Catalog.Groups[0].Group != "gesture" ||
		listed.Catalog.Groups[0].Default != "default" || len(listed.Catalog.Groups[0].Options) != 2 {
		t.Fatalf("unexpected variant list: %+v", listed)
	}

	// 3. Export PNG with and without -variant gesture=heart
	defPNG := filepath.Join(dir, "default.png")
	heartPNG := filepath.Join(dir, "heart.png")
	if _, err := ExportFile(ctx, projDir, ExportOptions{Format: "png", Out: defPNG}); err != nil {
		t.Fatalf("default export failed: %v", err)
	}
	if _, err := ExportFile(ctx, projDir, ExportOptions{Format: "png", Variants: "gesture=heart", Out: heartPNG}); err != nil {
		t.Fatalf("variant export failed: %v", err)
	}
	loadPx := func(p string) (r, g, b, a uint32) {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return img.At(65, 65).RGBA()
	}
	r1, g1, b1, _ := loadPx(defPNG)
	r2, g2, b2, _ := loadPx(heartPNG)
	if r1 == r2 && g1 == g2 && b1 == b2 {
		t.Fatalf("expected variant heart PNG to differ at (65,65), got identical pixel (%d,%d,%d)", r1, g1, b1)
	}

	// 4. RenderVariantSheet writes a valid 2-cell sheet
	sheetPath := filepath.Join(dir, "sheet.png")
	sheetRep, err := RenderVariantSheet(ctx, projDir, VariantSheetOptions{Out: sheetPath})
	if err != nil {
		t.Fatalf("RenderVariantSheet failed: %v", err)
	}
	if len(sheetRep.Cells) != 2 {
		t.Fatalf("expected 2 sheet cells, got %+v", sheetRep.Cells)
	}

	// 5. RunVariantAudit flags the mismatched dummy red box vs original default layer & writes audit board!
	auditDir := filepath.Join(dir, "audit")
	auditRep, err := RunVariantAudit(ctx, projDir, VariantAuditOptions{OutDir: auditDir})
	if err != nil {
		t.Fatalf("RunVariantAudit failed: %v", err)
	}
	if len(auditRep.Pairs) != 1 || auditRep.Pairs[0].Status == "pass" {
		t.Fatalf("expected RunVariantAudit to catch mismatched dummy variant, got %+v", auditRep.Pairs)
	}
	if _, err := os.Stat(auditRep.BoardPath); err != nil {
		t.Fatalf("expected audit board PNG at %s: %v", auditRep.BoardPath, err)
	}
}
