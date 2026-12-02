package main

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func TestRenderCacheResolvesHeadAndHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	var cache renderCache
	latest := viewRequest{path: path, mode: "full"}
	load := func(request viewRequest) frame {
		t.Helper()
		result, err := cache.loadFrame(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	original := load(latest)
	if hit := load(latest); hit.image != original.image {
		t.Fatal("repeated view did not reuse its immutable pixels")
	}
	proposal, err := store.Preview(t.Context(), workspace.Request{
		ProtocolVersion: "0.1", RequestID: "cache-refresh", ProjectID: head.ProjectID, BaseRevision: 1,
		AllowedWriteIDs: []string{"left-eye-iris"},
		Ops:             []workspace.EditOperation{{Op: "set_material_rgb", PartID: "left-eye-iris", Slot: "base", RGB: []int{146, 91, 72}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}
	current := load(latest)
	if current.snapshot.Ref.Number != 2 || current.image == original.image || current.digest == original.digest {
		t.Fatal("refresh failed to display the newly committed head")
	}
	historical := latest
	historical.revision = "r001"
	if hit := load(historical); hit.image != original.image || hit.head.Current != current.snapshot.Ref {
		t.Fatal("historical view failed to reuse pixels with fresh head metadata")
	}
	layout := latest
	layout.mode = "layout"
	if result := load(layout); result.image == current.image || result.digest == current.digest {
		t.Fatal("layout incorrectly reused the composite")
	}
	comparison := latest
	comparison.mode = "diff"
	entryCount := len(cache.entries)
	if result := load(comparison); result.diff == nil || result.diff.Changed == 0 || len(cache.entries) != entryCount {
		t.Fatal("comparison did not reuse both source images")
	}
	if err := os.WriteFile(filepath.Join(path, "project.json"), []byte("invalid head"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.loadFrame(t.Context(), latest); err == nil {
		t.Fatal("a cache hit bypassed the on-disk head check")
	}
}

func TestRenderCacheHonorsByteBudgetAndRecency(t *testing.T) {
	const bytesPerView = maxCachedViewBytes / 2
	pixels := renderedView{image: &image.NRGBA{Pix: make([]byte, 0, bytesPerView)}}
	var cache renderCache
	first, second, third := renderKey{mode: "full"}, renderKey{mode: "base"}, renderKey{mode: "layout"}
	cache.remember(first, pixels)
	cache.remember(second, pixels)
	cache.get(first)
	cache.remember(third, pixels)
	if _, found := cache.get(second); found {
		t.Fatal("least recently used image survived eviction")
	}
	if _, found := cache.get(first); !found || cache.bytes != maxCachedViewBytes {
		t.Fatal("cache did not preserve the recently viewed frame within budget")
	}
}
