package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"dezirobroso/internal/pilot"
)

// HistoryAction records one lightweight, ordered operation within a HistoryRecord
// without duplicating geometry or frozen raster assets.
type HistoryAction struct {
	Op       string   `json:"op"`
	TargetID string   `json:"target_id,omitempty"`
	LayerID  string   `json:"layer_id,omitempty"`
	MarkIDs  []string `json:"mark_ids,omitempty"`
	ShapeIDs []string `json:"shape_ids,omitempty"`
	Stage    string   `json:"stage,omitempty"`
}

// HistoryRecord is one append-only line in <workspace>/timeline/history.jsonl.
type HistoryRecord struct {
	Seq            uint64          `json:"seq"`
	Timestamp      string          `json:"timestamp"` // RFC3339Nano UTC
	Kind           string          `json:"kind"`      // "init" | "commit" | "restore" | "manual"
	Revision       int             `json:"revision"`
	RevisionBlob   string          `json:"revision_blob,omitempty"`
	ParentRevision int             `json:"parent_revision,omitempty"`
	RequestID      string          `json:"request_id,omitempty"`
	RestoreSource  int             `json:"restore_source,omitempty"`
	Actions        []HistoryAction `json:"actions,omitempty"`
}

func (s Store) historyPath() string {
	return filepath.Join(s.Dir, "timeline", "history.jsonl")
}

// ReadHistory reads the append-only painting history journal from
// <Dir>/timeline/history.jsonl. It returns (nil, nil) if the journal does not
// exist yet, ignores a truncated or corrupt trailing line, and deduplicates
// committed records by (Revision, RequestID).
func (s Store) ReadHistory(ctx context.Context) ([]HistoryRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	release, err := acquire(ctx, s.lockPath(), false)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	} else {
		defer release()
	}
	return s.readHistoryUnlocked(ctx)
}

func (s Store) readHistoryUnlocked(ctx context.Context) ([]HistoryRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(s.historyPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return parseHistoryJSONL(data)
}

type historyDedupKey struct {
	revision  int
	requestID string
}

func parseHistoryJSONL(data []byte) ([]HistoryRecord, error) {
	records, _, err := parseHistoryJSONLWithStatus(data)
	return records, err
}

func parseHistoryJSONLWithStatus(data []byte) ([]HistoryRecord, bool, error) {
	rawLines := bytes.Split(data, []byte{'\n'})
	lastNonEmpty := -1
	for i := len(rawLines) - 1; i >= 0; i-- {
		if len(bytes.TrimSpace(rawLines[i])) > 0 {
			lastNonEmpty = i
			break
		}
	}
	if lastNonEmpty < 0 {
		return nil, len(data) > 0, nil
	}

	needsRepair := len(data) > 0 && data[len(data)-1] != '\n'
	records := make([]HistoryRecord, 0, lastNonEmpty+1)
	seen := make(map[historyDedupKey]bool)
	for i := 0; i <= lastNonEmpty; i++ {
		line := bytes.TrimSpace(rawLines[i])
		if len(line) == 0 {
			continue
		}
		var rec HistoryRecord
		if err := json.Unmarshal(line, &rec); err != nil || rec.Kind == "" {
			if i == lastNonEmpty {
				// Ignore a truncated or corrupt trailing line (e.g. crash mid-append).
				needsRepair = true
				break
			}
			if err == nil {
				err = errors.New("missing history record kind")
			}
			return nil, false, fmt.Errorf("timeline/history.jsonl line %d: %w", i+1, err)
		}
		if shouldDeduplicateHistory(rec) {
			key := historyDedupKey{revision: rec.Revision, requestID: rec.RequestID}
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		records = append(records, rec)
	}
	return records, needsRepair, nil
}

func shouldDeduplicateHistory(rec HistoryRecord) bool {
	if rec.Kind == "manual" {
		return rec.RequestID != ""
	}
	return rec.Revision > 0 || rec.RequestID != ""
}

// AppendHistory safely appends one HistoryRecord line to
// <Dir>/timeline/history.jsonl under the store's exclusive writer lock,
// creating <Dir>/timeline/ if needed and syncing the file to disk.
func (s Store) AppendHistory(ctx context.Context, rec HistoryRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if rec.Kind == "" {
		return errors.New("E_SCHEMA: history record requires kind")
	}
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	return s.appendHistoryLocked(rec)
}

func (s Store) appendHistoryLocked(rec HistoryRecord) error {
	path := s.historyPath()
	var existing []HistoryRecord
	var needsRepair bool
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		existing, needsRepair, err = parseHistoryJSONLWithStatus(data)
		if err != nil {
			return err
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	if shouldDeduplicateHistory(rec) {
		for _, prev := range existing {
			if shouldDeduplicateHistory(prev) && prev.Revision == rec.Revision && prev.RequestID == rec.RequestID {
				return nil
			}
		}
	}
	if rec.Seq == 0 {
		var maxSeq uint64
		for _, prev := range existing {
			if prev.Seq > maxSeq {
				maxSeq = prev.Seq
			}
		}
		rec.Seq = maxSeq + 1
	}
	if rec.Timestamp == "" {
		rec.Timestamp = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if needsRepair {
		var repaired bytes.Buffer
		for _, prev := range existing {
			encoded, err := json.Marshal(prev)
			if err != nil {
				return err
			}
			repaired.Write(encoded)
			repaired.WriteByte('\n')
		}
		repaired.Write(line)
		return sealBeforeReplace(path, repaired.Bytes(), func() error { return nil })
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0644)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(line)
	syncErr := file.Sync()
	return errors.Join(writeErr, syncErr, file.Close())
}

// ReadAllSnapshots reads all committed revisions from r001 through head in
// ascending order, verifying revision chain and content digests.
func (s Store) ReadAllSnapshots(ctx context.Context) (Head, []Snapshot, error) {
	head, err := s.readHead(ctx)
	if err != nil {
		return Head{}, nil, err
	}
	snapshots := make([]Snapshot, 0, head.Current.Number)
	for ref := &head.Current; ref != nil; {
		if err := ctx.Err(); err != nil {
			return Head{}, nil, err
		}
		record, err := s.record(head.ProjectID, *ref)
		if err != nil {
			return Head{}, nil, err
		}
		rev, err := s.restoreSnapshot(record)
		if err != nil {
			return Head{}, nil, fmt.Errorf("revision %s: %w", revisionID(ref.Number), err)
		}
		snapshots = append(snapshots, Snapshot{
			Ref:        *ref,
			Parent:     record.Parent,
			SourceBlob: record.Source,
			FrozenBlob: record.Frozen,
			Receipt:    record.Receipt,
			Restore:    record.Restore,
			Revision:   rev,
		})
		ref = record.Parent
	}
	slices.Reverse(snapshots)
	if len(snapshots) != head.Current.Number || len(snapshots) == 0 || snapshots[0].Ref.Number != 1 {
		return Head{}, nil, errors.New("E_REVISION: revision history is incomplete")
	}
	return head, snapshots, nil
}

func (s Store) recordInitHistory(refs []RevisionRef, revisions []pilot.Revision) {
	for i, ref := range refs {
		if i >= len(revisions) {
			break
		}
		rev := revisions[i]
		actions := make([]HistoryAction, 0, len(rev.Layers)+1)
		if len(rev.Shapes) > 0 {
			actions = append(actions, HistoryAction{
				Op:       "init_shapes",
				ShapeIDs: slices.Sorted(maps.Keys(rev.Shapes)),
			})
		}
		for _, layer := range rev.Layers {
			markIDs := make([]string, 0, len(layer.Marks))
			for _, mark := range layer.Marks {
				markIDs = append(markIDs, mark.ID)
			}
			actions = append(actions, HistoryAction{
				Op:       "init",
				TargetID: layer.ID,
				LayerID:  layer.ID,
				MarkIDs:  markIDs,
			})
		}
		rec := HistoryRecord{
			Kind:           "init",
			Revision:       ref.Number,
			RevisionBlob:   ref.Blob,
			ParentRevision: i,
			Actions:        actions,
		}
		_ = s.appendHistoryLocked(rec)
	}
}

func (s Store) recordCommitHistory(head Head, newRef RevisionRef, p Proposal, receipt Receipt, writes []string) {
	actions := extractCommitActions(p, writes)
	rec := HistoryRecord{
		Kind:           "commit",
		Revision:       newRef.Number,
		RevisionBlob:   newRef.Blob,
		ParentRevision: head.Current.Number,
		RequestID:      receipt.RequestID,
		Actions:        actions,
	}
	_ = s.appendHistoryLocked(rec)
}

func (s Store) recordRestoreHistory(head Head, newRef RevisionRef, receipt RestoreReceipt) {
	rec := HistoryRecord{
		Kind:           "restore",
		Revision:       newRef.Number,
		RevisionBlob:   newRef.Blob,
		ParentRevision: head.Current.Number,
		RequestID:      receipt.Request.RequestID,
		RestoreSource:  receipt.Request.Source.Number,
		Actions: []HistoryAction{{
			Op:       "restore",
			TargetID: revisionID(receipt.Request.Source.Number),
		}},
	}
	_ = s.appendHistoryLocked(rec)
}

func extractCommitActions(p Proposal, writes []string) []HistoryAction {
	candidate := p.Candidate
	markLayer := make(map[string]string, len(candidate.Frozen))
	markStage := make(map[string]string, len(candidate.Frozen))
	for _, layer := range candidate.Layers {
		for _, mark := range layer.Marks {
			markLayer[mark.ID] = layer.ID
			markStage[mark.ID] = string(mark.Stage)
		}
	}

	removedLayerOps := 0
	for _, op := range p.Request.Ops {
		if op.Op == "remove_layer" {
			removedLayerOps++
		}
	}

	actions := make([]HistoryAction, 0, len(p.Request.Ops))
	for _, op := range p.Request.Ops {
		action := HistoryAction{
			Op:       op.Op,
			TargetID: op.PartID,
		}
		switch op.Op {
		case "add_layer":
			action.LayerID = op.PartID
			if op.Layer != nil {
				action.MarkIDs = markIDs(op.Layer.Marks)
				action.Stage = commonMarkStage(op.Layer.Marks)
			}
		case "add_marks":
			action.LayerID = op.PartID
			action.MarkIDs = markIDs(op.Marks)
			action.Stage = commonMarkStage(op.Marks)
		case "remove_mark":
			action.MarkIDs = []string{op.PartID}
		case "remove_layer":
			action.LayerID = op.PartID
			if removedLayerOps == 1 {
				for _, id := range writes {
					if id == op.PartID {
						continue
					}
					if _, exists := markLayer[id]; !exists {
						if _, isShape := candidate.Shapes[id]; !isShape && id != RigMappingID && id != MotionMappingID {
							action.MarkIDs = append(action.MarkIDs, id)
						}
					}
				}
			}
		case "add_shape", "remove_shape":
			action.ShapeIDs = []string{op.PartID}
		case "set_material_rgb":
			action.LayerID = markLayer[op.PartID]
			action.MarkIDs = []string{op.PartID}
			action.Stage = op.Slot
		case "set_stroke_width", "set_opacity", "set_occlusion",
			"set_pressure_stroke", "set_hatch", "set_dry_brush", "reseed":
			action.LayerID = markLayer[op.PartID]
			action.MarkIDs = []string{op.PartID}
			action.Stage = markStage[op.PartID]
		case "set_path":
			if op.Path != nil && op.Path.Target == "shape" {
				action.ShapeIDs = []string{op.PartID}
				action.MarkIDs = shapeDependentMarks(candidate, op.PartID)
			} else {
				action.LayerID = markLayer[op.PartID]
				action.MarkIDs = []string{op.PartID}
				action.Stage = markStage[op.PartID]
			}
		case "translate_path":
			if op.Translation != nil && op.Translation.Target == "shape" {
				action.ShapeIDs = []string{op.PartID}
				action.MarkIDs = shapeDependentMarks(candidate, op.PartID)
			} else {
				action.LayerID = markLayer[op.PartID]
				action.MarkIDs = []string{op.PartID}
				action.Stage = markStage[op.PartID]
			}
		case "scale_path":
			if op.Scaling != nil && op.Scaling.Target == "shape" {
				action.ShapeIDs = []string{op.PartID}
				action.MarkIDs = shapeDependentMarks(candidate, op.PartID)
			} else {
				action.LayerID = markLayer[op.PartID]
				action.MarkIDs = []string{op.PartID}
				action.Stage = markStage[op.PartID]
			}
		case "edit_path_length":
			action.ShapeIDs = []string{pilot.FringeShape, pilot.FringeShadeShape}
			action.MarkIDs = fringeDependentMarks(candidate)
		case "set_layer_lock":
			action.LayerID = op.PartID
		}
		actions = append(actions, action)
	}
	return actions
}

func markIDs(marks []pilot.Mark) []string {
	if len(marks) == 0 {
		return nil
	}
	ids := make([]string, len(marks))
	for i, mark := range marks {
		ids[i] = mark.ID
	}
	return ids
}

func commonMarkStage(marks []pilot.Mark) string {
	if len(marks) == 0 {
		return ""
	}
	stage := marks[0].Stage
	for _, mark := range marks[1:] {
		if mark.Stage != stage {
			return ""
		}
	}
	return string(stage)
}

func shapeDependentMarks(rev pilot.Revision, shapeID string) []string {
	var ids []string
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			if mark.UsesShape(shapeID) {
				ids = append(ids, mark.ID)
			}
		}
	}
	return ids
}

func fringeDependentMarks(rev pilot.Revision) []string {
	var ids []string
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			if mark.DependsOnFringe() {
				ids = append(ids, mark.ID)
			}
		}
	}
	return ids
}
