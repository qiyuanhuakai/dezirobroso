package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"

	"dezirobroso/internal/pilot"
)

// PixelGuard limits changes to the full composite in document coordinates.
// A mask references a shape in the immutable baseline, never the candidate.
type PixelGuard struct {
	BaseRevisionSHA256 string  `json:"base_revision_sha256"`
	RenderProfile      string  `json:"render_profile"`
	AllowedRect        *[4]int `json:"allowed_rect_xywh,omitempty"`
	AllowedMaskShapeID string  `json:"allowed_mask_shape_id,omitempty"`
}

type PixelGuardReport struct {
	Constraint      PixelGuard      `json:"constraint"`
	BaselineDigest  string          `json:"baseline_render_digest"`
	CandidateDigest string          `json:"candidate_render_digest"`
	Changed         pilot.PixelDiff `json:"changed"`
	Outside         pilot.PixelDiff `json:"outside"`
}

type PixelGuardViolation struct{ Report PixelGuardReport }

func (e *PixelGuardViolation) Error() string {
	return fmt.Sprintf("E_PIXEL_SCOPE: %d changed composited pixels outside the allowed area at xywh %v",
		e.Report.Outside.Changed, e.Report.Outside.Bounds)
}

func (g *PixelGuard) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	keys := []string{"base_revision_sha256", "render_profile"}
	if raw, exists := fields["allowed_rect_xywh"]; exists {
		keys = append(keys, "allowed_rect_xywh")
		var values []*int
		if err := json.Unmarshal(raw, &values); err != nil {
			return err
		}
		if len(values) != 4 {
			return errors.New("allowed_rect_xywh must contain four integers")
		}
		for _, value := range values {
			if value == nil {
				return errors.New("allowed_rect_xywh must contain four integers")
			}
		}
	}
	if _, exists := fields["allowed_mask_shape_id"]; exists {
		keys = append(keys, "allowed_mask_shape_id")
	}
	if len(keys) != 3 {
		return errors.New("pixel_guard requires exactly one allowed rectangle or mask shape")
	}
	if err := requireObjectFields(fields, keys...); err != nil {
		return err
	}
	type wire PixelGuard
	var parsed wire
	if err := json.Unmarshal(data, &parsed); err != nil {
		return err
	}
	*g = PixelGuard(parsed)
	return g.validate()
}

func (g *PixelGuard) validate() error {
	if g == nil {
		return nil
	}
	if !isDigest(g.BaseRevisionSHA256) || !validID(g.RenderProfile, 128) ||
		(g.AllowedRect == nil) == (g.AllowedMaskShapeID == "") {
		return errors.New("E_SCHEMA: pixel guard requires a baseline SHA-256, render profile and exactly one allowed area")
	}
	if r := g.AllowedRect; r != nil {
		if r[0] < 0 || r[1] < 0 || r[2] <= 0 || r[3] <= 0 {
			return errors.New("E_SCHEMA: pixel guard rectangle requires non-negative x/y and positive width/height")
		}
	} else if !validID(g.AllowedMaskShapeID, 128) {
		return errors.New("E_SCHEMA: invalid pixel guard mask shape ID")
	}
	return nil
}

func auditPixelGuard(ctx context.Context, guard *PixelGuard, before, after pilot.Revision) (*PixelGuardReport, error) {
	if guard == nil {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if guard.RenderProfile != before.Profile || guard.RenderProfile != after.Profile {
		return nil, fmt.Errorf("E_PIXEL_PROFILE: requested %q, document uses %q", guard.RenderProfile, before.Profile)
	}
	var contains func(x, y int) bool
	if r := guard.AllowedRect; r != nil {
		x, y, w, h := r[0], r[1], r[2], r[3]
		if x >= before.Width || y >= before.Height || w > before.Width-x || h > before.Height-y {
			return nil, fmt.Errorf("E_SCHEMA: pixel guard rectangle %v is outside the %d×%d document", *r, before.Width, before.Height)
		}
		area := image.Rect(x, y, x+w, y+h)
		contains = func(x, y int) bool { return image.Pt(x, y).In(area) }
	} else {
		mask, err := before.RasterizeShapeMask(guard.AllowedMaskShapeID)
		if err != nil {
			return nil, err
		}
		contains = func(x, y int) bool { return mask.Alpha16At(x, y).A != 0 }
	}
	first, err := pilot.RenderContext(ctx, before, "full", "")
	if err != nil {
		return nil, fmt.Errorf("E_RENDER: pixel guard baseline: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	second, err := pilot.RenderContext(ctx, after, "full", "")
	if err != nil {
		return nil, fmt.Errorf("E_RENDER: pixel guard candidate: %w", err)
	}
	report := &PixelGuardReport{Constraint: *guard}
	var changed, outside image.Rectangle
	bounds := first.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if first.NRGBAAt(x, y) == second.NRGBAAt(x, y) {
				continue
			}
			pixel := image.Rect(x, y, x+1, y+1)
			report.Changed.Changed++
			changed = changed.Union(pixel)
			if !contains(x, y) {
				report.Outside.Changed++
				outside = outside.Union(pixel)
			}
		}
	}
	report.Changed.Bounds = [4]int{changed.Min.X, changed.Min.Y, changed.Dx(), changed.Dy()}
	report.Outside.Bounds = [4]int{outside.Min.X, outside.Min.Y, outside.Dx(), outside.Dy()}
	report.BaselineDigest = pilot.RenderDigest(guard.RenderProfile, first)
	report.CandidateDigest = pilot.RenderDigest(guard.RenderProfile, second)
	if report.Outside.Changed != 0 {
		return nil, &PixelGuardViolation{Report: *report}
	}
	return report, nil
}
