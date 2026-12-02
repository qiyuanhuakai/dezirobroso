package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

type observationResult struct {
	Status         string                 `json:"status"`
	ProjectID      string                 `json:"project_id"`
	RevisionID     string                 `json:"revision_id"`
	Revision       workspace.RevisionRef  `json:"revision"`
	RenderProfile  string                 `json:"render_profile"`
	RenderDigest   string                 `json:"render_digest"`
	Object         pilot.ScopedObject     `json:"object"`
	IsolatedBounds *[4]int                `json:"isolated_bounds_xywh,omitempty"`
	Occlusion      *pilot.Occlusion       `json:"occlusion,omitempty"`
	Overview       observationOverview    `json:"overview"`
	Context        *observationContext    `json:"context,omitempty"`
	Comparison     *observationComparison `json:"comparison,omitempty"`
}

type observationOverview struct {
	Path string `json:"path"`
	XYWH [4]int `json:"document_xywh"`
	Size [2]int `json:"image_size_px"`
}

type observationContext struct {
	XYWH      [4]int `json:"document_xywh"`
	Composite string `json:"composite_path"`
	Isolated  string `json:"isolated_path"`
}

type observationComparison struct {
	Revision      workspace.RevisionRef `json:"revision"`
	RevisionID    string                `json:"revision_id"`
	RenderDigest  string                `json:"render_digest"`
	CompositePath string                `json:"composite_path,omitempty"`
	DiffPath      string                `json:"diff_path,omitempty"`
	ContextDiff   *pilot.PixelDiff      `json:"context_diff,omitempty"`
}

func observe(ctx context.Context, store workspace.Store, revID, from, rawScope string, margin int, out string) error {
	scope, err := pilot.ParseScope(rawScope)
	if err != nil {
		return err
	}
	if out == "" || margin < 0 || margin > pilot.MaxObservationContext {
		return fmt.Errorf("E_SCHEMA: observe needs -out and a context margin in [0, %d]", pilot.MaxObservationContext)
	}
	ids := []string{revID}
	if from != "" {
		ids = append(ids, from)
	}
	head, snapshots, err := store.ReadSnapshots(ctx, ids...)
	if err != nil {
		return err
	}
	selected := snapshots[0]
	current, err := pilot.Observe(ctx, selected.Revision, scope)
	if errors.Is(err, pilot.ErrScopeNotFound) {
		return err
	}
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("E_RENDER: %w", err)
	}
	bounds, profile := current.Full.Bounds(), selected.Revision.Profile
	overview := pilot.Thumbnail(current.Full)
	result := observationResult{
		Status: "ok", ProjectID: head.ProjectID, RevisionID: selected.Revision.ID, Revision: selected.Ref,
		RenderProfile: profile, RenderDigest: pilot.RenderDigest(profile, current.Full),
		Object: current.Object, Occlusion: current.Occlusion,
		Overview: observationOverview{filepath.Join(out, "overview.png"), rectangleXYWH(bounds), [2]int{overview.Bounds().Dx(), overview.Bounds().Dy()}},
	}
	focus := current.Bounds
	if !focus.Empty() {
		xywh := rectangleXYWH(focus)
		result.IsolatedBounds = &xywh
	}
	var previous *image.NRGBA
	if len(snapshots) == 2 {
		baseline := snapshots[1]
		before := current
		if baseline.Ref != selected.Ref {
			before, err = pilot.Observe(ctx, baseline.Revision, scope)
			if errors.Is(err, pilot.ErrScopeNotFound) {
				// A newly added object still has a comparable composite baseline.
				before.Full, err = pilot.RenderContext(ctx, baseline.Revision, "full", "")
			}
			if err != nil && ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				return fmt.Errorf("E_RENDER: %w", err)
			}
		}
		previous = before.Full
		focus = focus.Union(before.Bounds)
		result.Comparison = &observationComparison{
			Revision: baseline.Ref, RevisionID: baseline.Revision.ID,
			RenderDigest: pilot.RenderDigest(baseline.Revision.Profile, previous),
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return err
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	if err := savePNG(result.Overview.Path, overview); err != nil {
		return err
	}
	if !focus.Empty() {
		area := focus.Inset(-margin).Intersect(bounds)
		result.Context = &observationContext{
			XYWH: rectangleXYWH(area), Composite: filepath.Join(out, "context.png"), Isolated: filepath.Join(out, "isolated.png"),
		}
		if err := savePNG(result.Context.Composite, current.Full.SubImage(area)); err != nil {
			return err
		}
		if err := savePNG(result.Context.Isolated, current.Isolated.SubImage(area)); err != nil {
			return err
		}
		if previous != nil {
			before, after := previous.SubImage(area).(*image.NRGBA), current.Full.SubImage(area).(*image.NRGBA)
			diff, stats := pilot.CompareImages(before, after)
			result.Comparison.CompositePath = filepath.Join(out, "before.png")
			result.Comparison.DiffPath = filepath.Join(out, "diff.png")
			result.Comparison.ContextDiff = &stats
			if err := savePNG(result.Comparison.CompositePath, before); err != nil {
				return err
			}
			if err := savePNG(result.Comparison.DiffPath, diff); err != nil {
				return err
			}
		}
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := saveOutput(filepath.Join(out, "observation.json"), append(data, '\n')); err != nil {
		return err
	}
	return printJSON(result)
}

func rectangleXYWH(r image.Rectangle) [4]int {
	return [4]int{r.Min.X, r.Min.Y, r.Dx(), r.Dy()}
}
