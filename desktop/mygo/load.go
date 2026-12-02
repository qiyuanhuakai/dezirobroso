package main

import (
	"context"
	"fmt"
	"image"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

type viewRequest struct {
	path, revision, mode string
	baseline             string
	scope                pilot.Scope
}

type frame struct {
	request     viewRequest
	head        workspace.Head
	snapshot    workspace.Snapshot
	image       *image.NRGBA
	digest      string
	diff        *pilot.PixelDiff
	impact      *pilot.WorkflowImpact
	baseline    string
	baselineRef workspace.RevisionRef
}

func loadFrame(ctx context.Context, request viewRequest) (frame, error) {
	var cache renderCache
	return cache.loadFrame(ctx, request)
}

func (c *renderCache) loadFrame(ctx context.Context, request viewRequest) (frame, error) {
	store := workspace.Store{Dir: request.path}
	revisions := []string{request.revision}
	if request.mode == "diff" && request.baseline != "" {
		revisions = append(revisions, request.baseline)
	}
	head, snapshots, err := store.ReadSnapshots(ctx, revisions...)
	if err != nil {
		return frame{}, err
	}
	current := snapshots[0]
	rev := current.Revision
	var img *image.NRGBA
	var digest string
	var diff *pilot.PixelDiff
	var impact *pilot.WorkflowImpact
	var baseline string
	var baselineRef workspace.RevisionRef
	switch request.mode {
	case "diff":
		if request.baseline == "" {
			if current.Parent == nil {
				return frame{}, fmt.Errorf("版本 %s 没有上一版", rev.ID)
			}
			// Resolve the default relative to the captured version, even if a writer advances the latest version.
			_, snapshots, err = store.ReadSnapshots(ctx, rev.ID, rev.Parent)
			if err != nil {
				return frame{}, err
			}
			if snapshots[0].Ref != current.Ref || snapshots[1].Ref != *current.Parent {
				return frame{}, fmt.Errorf("版本历史已更改。请刷新后重试")
			}
		}
		if snapshots[1].Ref.Number >= current.Ref.Number {
			return frame{}, fmt.Errorf("基线版本 %s 必须早于 %s", snapshots[1].Revision.ID, rev.ID)
		}
		base := snapshots[1].Revision
		if base.Width != rev.Width || base.Height != rev.Height {
			return frame{}, fmt.Errorf("版本 %s 与 %s 的画布尺寸不同，无法比较像素", base.ID, rev.ID)
		}
		baseline = base.ID
		baselineRef = snapshots[1].Ref
		before, err := c.render(ctx, renderKey{
			path: request.path, projectID: head.ProjectID, revision: baselineRef, mode: "full",
		}, base)
		if err != nil {
			return frame{}, err
		}
		if err := ctx.Err(); err != nil {
			return frame{}, err
		}
		after, err := c.render(ctx, renderKey{
			path: request.path, projectID: head.ProjectID, revision: current.Ref, mode: "full",
		}, rev)
		if err != nil {
			return frame{}, err
		}
		var changes pilot.PixelDiff
		img, changes, err = pilot.CompareImagesContext(ctx, before.image, after.image)
		if err != nil {
			return frame{}, err
		}
		digest = pilot.RenderDigest(rev.Profile, img)
		diff = &changes
		report, err := pilot.InspectWorkflowImpact(base, rev)
		if err != nil {
			return frame{}, err
		}
		impact = &report
	default:
		result, err := c.render(ctx, renderKey{
			path: request.path, projectID: head.ProjectID, revision: current.Ref, mode: request.mode, scope: request.scope,
		}, rev)
		if err != nil {
			return frame{}, err
		}
		img, digest = result.image, result.digest
	}
	if err := ctx.Err(); err != nil {
		return frame{}, err
	}
	return frame{request: request, head: head, snapshot: current, image: img,
		digest: digest, diff: diff, impact: impact, baseline: baseline, baselineRef: baselineRef}, nil
}

type renderJob struct {
	generation uint64
	context    context.Context
	request    viewRequest
	pick       *pixelPickJob
	hotspot    *hotspotPickJob
	edit       *editJob
	restore    *restoreJob
}
