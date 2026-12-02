package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"strconv"
	"strings"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

type pickSnapshot struct {
	Status                string                 `json:"status"`
	ProjectID             string                 `json:"project_id"`
	RevisionID            string                 `json:"revision_id"`
	Revision              *workspace.RevisionRef `json:"revision,omitempty"`
	RenderProfile         string                 `json:"render_profile"`
	IncludeOccluded       bool                   `json:"include_occluded"`
	Mode                  string                 `json:"mode"`
	Scale                 int                    `json:"sample_scale"`
	Base                  *workspace.RevisionRef `json:"base,omitempty"`
	CandidateDigest       string                 `json:"candidate_digest,omitempty"`
	CandidateRenderDigest string                 `json:"candidate_render_digest,omitempty"`
	ActualWriteIDs        []string               `json:"actual_write_ids,omitempty"`
}

func pickPixels(ctx context.Context, store workspace.Store, revID, proposalFile, at, pointsFile string, options pilot.PixelPickOptions) error {
	var points []image.Point
	if pointsFile != "" {
		if at != "" {
			return errors.New("E_SCHEMA: choose either -at X,Y or -points FILE")
		}
		var err error
		points, err = readPickPoints(pointsFile)
		if err != nil {
			return err
		}
	} else {
		rawX, rawY, ok := strings.Cut(at, ",")
		x, xErr := strconv.Atoi(strings.TrimSpace(rawX))
		y, yErr := strconv.Atoi(strings.TrimSpace(rawY))
		if !ok || xErr != nil || yErr != nil {
			return errors.New("E_SCHEMA: pick requires -at X,Y with integer output pixel coordinates or -points FILE")
		}
		points = []image.Point{image.Pt(x, y)}
	}
	rev, identity, err := loadPickRevision(ctx, store, revID, proposalFile)
	if err != nil {
		return err
	}
	results, err := pilot.PickDrawingPixels(ctx, rev, points, options)
	if err != nil {
		return err
	}
	identity.IncludeOccluded, identity.Mode, identity.Scale = options.IncludeOccluded, options.Mode, options.Scale
	if pointsFile != "" {
		return printJSON(struct {
			pickSnapshot
			Points  []pilot.PixelPick      `json:"points"`
			Summary pilot.PixelPickSummary `json:"visible_summary"`
		}{identity, results, pilot.SummarizePixelPicks(results)})
	}
	return printJSON(struct {
		pickSnapshot
		pilot.PixelPick
	}{identity, results[0]})
}

func loadPickRevision(ctx context.Context, store workspace.Store, revID, proposalFile string) (pilot.Revision, pickSnapshot, error) {
	if proposalFile == "" {
		head, snapshots, err := store.ReadSnapshots(ctx, revID)
		if err != nil {
			return pilot.Revision{}, pickSnapshot{}, err
		}
		saved := snapshots[0]
		return saved.Revision, pickSnapshot{
			Status: "ok", ProjectID: head.ProjectID, RevisionID: saved.Revision.ID, Revision: &saved.Ref,
			RenderProfile: saved.Revision.Profile,
		}, nil
	}
	if revID != "" {
		return pilot.Revision{}, pickSnapshot{}, errors.New("E_SCHEMA: choose either -rev ID or -proposal FILE")
	}
	proposal, err := readProposal(proposalFile)
	if err != nil {
		return pilot.Revision{}, pickSnapshot{}, err
	}
	if err := store.CheckProposal(ctx, proposal); err != nil {
		return pilot.Revision{}, pickSnapshot{}, err
	}
	rev := proposal.Candidate
	img, err := pilot.RenderContext(ctx, rev, "full", "")
	if err != nil {
		return pilot.Revision{}, pickSnapshot{}, fmt.Errorf("E_RENDER: %w", err)
	}
	return rev, pickSnapshot{
		Status: "ok", ProjectID: proposal.Request.ProjectID, RevisionID: rev.ID, RenderProfile: rev.Profile,
		Base: &proposal.Base, CandidateDigest: proposal.CandidateDigest,
		CandidateRenderDigest: pilot.RenderDigest(rev.Profile, img), ActualWriteIDs: proposal.ChangedIDs,
	}, nil
}

func readPickPoints(path string) ([]image.Point, error) {
	const maxBytes = 64 << 10
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errors.New("E_RESOURCE_LIMIT: pick point file exceeds 64 KiB")
	}
	var coords [][]*int
	if err := json.Unmarshal(data, &coords); err != nil || len(coords) < 1 || len(coords) > pilot.MaxPixelPickPoints {
		return nil, fmt.Errorf("E_SCHEMA: -points must contain a JSON array of 1 to %d [x,y] pairs", pilot.MaxPixelPickPoints)
	}
	points := make([]image.Point, len(coords))
	for i, pair := range coords {
		if len(pair) != 2 || pair[0] == nil || pair[1] == nil {
			return nil, fmt.Errorf("E_SCHEMA: pick point %d must contain two integer coordinates", i+1)
		}
		points[i] = image.Pt(*pair[0], *pair[1])
	}
	return points, nil
}
