package main

import (
	"image"
	"path/filepath"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func printMotionMapping(rev pilot.Revision, head *workspace.Head, selected *workspace.Snapshot) error {
	result := struct {
		RevisionID string                 `json:"revision_id"`
		Revision   *workspace.RevisionRef `json:"revision,omitempty"`
		ProjectID  string                 `json:"project_id,omitempty"`
		WriteID    string                 `json:"mapping_write_id"`
		Rig        *pilot.InochiRig       `json:"inochi_rig,omitempty"`
		Parts      []pilot.MotionPart     `json:"motion_parts"`
	}{RevisionID: rev.ID, WriteID: workspace.MotionMappingID, Rig: rev.Rig, Parts: rev.MotionParts}
	if selected != nil {
		result.Revision, result.ProjectID = &selected.Ref, head.ProjectID
	}
	if result.Parts == nil {
		result.Parts = []pilot.MotionPart{}
	}
	return printJSON(result)
}

func printMotionCoverage(rev pilot.Revision, head *workspace.Head, selected *workspace.Snapshot) error {
	coverage, err := rev.InspectMotionCoverage()
	if err != nil {
		return err
	}
	result := struct {
		RevisionID string                 `json:"revision_id"`
		Revision   *workspace.RevisionRef `json:"revision,omitempty"`
		ProjectID  string                 `json:"project_id,omitempty"`
		pilot.MotionCoverage
	}{RevisionID: rev.ID, MotionCoverage: coverage}
	if selected != nil {
		result.Revision, result.ProjectID = &selected.Ref, head.ProjectID
	}
	return printJSON(result)
}

type motionEditObservation struct {
	BeforePath   string               `json:"before_path"`
	AfterPath    string               `json:"after_path"`
	DiffPath     string               `json:"diff_path"`
	BeforeDigest string               `json:"before_render_digest"`
	AfterDigest  string               `json:"after_render_digest"`
	Comparison   *pilot.PSDMotionDiff `json:"comparison"`
	pilot.PixelDiff
}

func writeMotionPreview(out, profile string, preview pilot.MotionPreview) (*motionEditObservation, error) {
	diff, pixels := pilot.CompareImages(preview.Before, preview.After)
	observation := &motionEditObservation{
		BeforePath:   filepath.Join(out, "motion-before.png"),
		AfterPath:    filepath.Join(out, "motion-after.png"),
		DiffPath:     filepath.Join(out, "motion-diff.png"),
		BeforeDigest: pilot.RenderDigest(profile, preview.Before),
		AfterDigest:  pilot.RenderDigest(profile, preview.After),
		Comparison:   preview.Comparison, PixelDiff: pixels,
	}
	for _, output := range []struct {
		path  string
		image *image.NRGBA
	}{
		{observation.BeforePath, preview.Before}, {observation.AfterPath, preview.After}, {observation.DiffPath, diff},
	} {
		if err := savePNG(output.path, output.image); err != nil {
			return nil, err
		}
	}
	return observation, nil
}
