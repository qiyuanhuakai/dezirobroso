package main

import (
	"fmt"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func compareWorkflow(before, after pilot.Revision, head *workspace.Head, saved *workspace.Snapshot, baseline *workspace.RevisionRef) error {
	impact, err := pilot.InspectWorkflowImpact(before, after)
	if err != nil {
		return fmt.Errorf("E_STALE: %w", err)
	}
	return printWorkflow(after, head, saved, baseline, &impact)
}

func printWorkflow(rev pilot.Revision, head *workspace.Head, saved *workspace.Snapshot, baseline *workspace.RevisionRef, impact *pilot.WorkflowImpact) error {
	info := struct {
		RevisionID    string                    `json:"revision_id"`
		ParentID      string                    `json:"parent_id,omitempty"`
		ProjectID     string                    `json:"project_id,omitempty"`
		Revision      *workspace.RevisionRef    `json:"revision,omitempty"`
		Parent        *workspace.RevisionRef    `json:"parent,omitempty"`
		SourceBlob    string                    `json:"source_blob_sha256,omitempty"`
		FrozenBlob    string                    `json:"frozen_blob_sha256,omitempty"`
		Receipt       *workspace.Receipt        `json:"receipt,omitempty"`
		Restore       *workspace.RestoreReceipt `json:"restore,omitempty"`
		Edit          *pilot.Edit               `json:"edit,omitempty"`
		Canvas        [2]int                    `json:"canvas"`
		RenderProfile string                    `json:"render_profile"`
		ImpactBase    *workspace.RevisionRef    `json:"impact_base,omitempty"`
		StageImpact   *pilot.WorkflowImpact     `json:"stage_impact,omitempty"`
		pilot.Workflow
	}{
		RevisionID: rev.ID, ParentID: rev.Parent, Edit: rev.Edit, Canvas: [2]int{rev.Width, rev.Height},
		RenderProfile: rev.Profile, Workflow: rev.Workflow(), ImpactBase: baseline, StageImpact: impact,
	}
	if saved != nil {
		info.ProjectID = head.ProjectID
		info.Revision, info.Parent = &saved.Ref, saved.Parent
		info.SourceBlob, info.FrozenBlob, info.Receipt = saved.SourceBlob, saved.FrozenBlob, saved.Receipt
		info.Restore = saved.Restore
	}
	return printJSON(info)
}
