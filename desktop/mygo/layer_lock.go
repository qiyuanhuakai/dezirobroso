package main

import (
	"crypto/rand"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

func layerLockStatus(locked bool) string {
	if locked {
		return "已锁定"
	}
	return "可编辑"
}

func (s *studio) beginLayerLock(object pilot.ScopedObject) {
	if !s.canEdit(object, "set_layer_lock") {
		return
	}
	base := s.frame
	locked := !object.Locked
	request := workspace.Request{
		ProtocolVersion: "0.1", RequestID: "studio-" + rand.Text(), ProjectID: base.head.ProjectID,
		BaseRevision: base.snapshot.Ref.Number, AllowedWriteIDs: object.WriteIDs,
		Ops: []workspace.EditOperation{{Op: "set_layer_lock", PartID: object.ID, Locked: &locked}},
	}
	s.edit = &studioEdit{base: base, object: object, layerLock: true, pending: true}
	s.message = ""
	s.startEditPreview(editJob{base: base, request: request})
}
