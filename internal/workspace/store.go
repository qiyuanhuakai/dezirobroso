package workspace

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"dezirobroso/internal/pilot"
)

const formatID = "ai-painting-workbench"
const formatVersion = 1

type RevisionRef struct {
	Number int    `json:"number"`
	Blob   string `json:"blob_sha256"`
}

type Head struct {
	FormatID      string      `json:"format_id"`
	FormatVersion int         `json:"format_version"`
	ProjectID     string      `json:"project_id"`
	Current       RevisionRef `json:"current_revision"`
}

type Snapshot struct {
	Ref        RevisionRef
	Parent     *RevisionRef
	SourceBlob string
	FrozenBlob string
	Receipt    *Receipt
	Restore    *RestoreReceipt
	Revision   pilot.Revision
}

type revisionRecord struct {
	ProjectID  string          `json:"project_id"`
	Number     int             `json:"number"`
	Parent     *RevisionRef    `json:"parent,omitempty"`
	Profile    string          `json:"render_profile"`
	Source     string          `json:"source_blob_sha256"`
	Frozen     string          `json:"frozen_blob_sha256"`
	Overrides  string          `json:"override_blob_sha256,omitempty"`
	Generators string          `json:"generator_blob_sha256,omitempty"`
	Brushes    string          `json:"brushes_blob_sha256,omitempty"`
	Hatches    string          `json:"hatches_blob_sha256,omitempty"`
	DryBrushes string          `json:"dry_brushes_blob_sha256,omitempty"`
	Edit       *pilot.Edit     `json:"edit,omitempty"`
	Receipt    *Receipt        `json:"receipt,omitempty"`
	Restore    *RestoreReceipt `json:"restore,omitempty"`
}

type Store struct {
	Dir        string
	checkpoint func(string) // tests may terminate a separate writer at a publication boundary
}

func (s Store) Init(p pilot.Project) (Head, error) {
	if p.Format != pilot.Format || len(p.Revisions) == 0 {
		return Head{}, errors.New("invalid pilot project")
	}
	var previous string
	for i, rev := range p.Revisions {
		if rev.ID != revisionID(i+1) || rev.Parent != previous {
			return Head{}, fmt.Errorf("invalid pilot history at %q", rev.ID)
		}
		if err := rev.Validate(); err != nil {
			return Head{}, fmt.Errorf("revision %s: %w", rev.ID, err)
		}
		previous = rev.ID
	}
	if p.Current != previous {
		return Head{}, errors.New("pilot current revision must be the last snapshot")
	}
	if err := os.MkdirAll(filepath.Dir(s.Dir), 0755); err != nil {
		return Head{}, err
	}
	if err := os.Mkdir(s.Dir, 0755); err != nil {
		return Head{}, err
	}
	for _, dir := range []string{"revisions", "sources", "assets", "edits", "generators"} {
		if err := os.Mkdir(filepath.Join(s.Dir, dir), 0755); err != nil {
			return Head{}, err
		}
	}
	file, err := os.OpenFile(s.lockPath(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return Head{}, err
	}
	if err := errors.Join(file.Sync(), file.Close()); err != nil {
		return Head{}, err
	}
	if err := syncDirectory(s.Dir); err != nil {
		return Head{}, err
	}
	if err := syncDirectory(filepath.Dir(s.Dir)); err != nil {
		return Head{}, err
	}
	head := Head{FormatID: formatID, FormatVersion: formatVersion, ProjectID: rand.Text()}
	refs := make([]RevisionRef, 0, len(p.Revisions))
	for _, rev := range p.Revisions {
		ref, err := s.stage(context.Background(), head, rev, nil)
		if err != nil {
			return Head{}, err
		}
		head.Current = ref
		refs = append(refs, ref)
	}
	if err := s.publish(context.Background(), head); err != nil {
		return head, err
	}
	if release, err := s.lock(context.Background()); err == nil {
		s.recordInitHistory(refs, p.Revisions)
		release()
	}
	return head, nil
}

func (s Store) head() (Head, error) {
	var head Head
	data, err := os.ReadFile(filepath.Join(s.Dir, "project.json"))
	if err != nil {
		return head, err
	}
	if err := decode(data, &head); err != nil {
		return head, fmt.Errorf("project.json: %w", err)
	}
	if head.FormatID != formatID || head.FormatVersion != formatVersion || head.ProjectID == "" || !validRef(head.Current) {
		return head, errors.New("invalid or unsupported project head")
	}
	return head, nil
}

func (s Store) Read() (Head, pilot.Project, error) {
	head, err := s.readHead(context.Background())
	if err != nil {
		return Head{}, pilot.Project{}, err
	}
	p := pilot.Project{Format: pilot.Format, Current: revisionID(head.Current.Number)}
	for ref := &head.Current; ref != nil; {
		record, err := s.record(head.ProjectID, *ref)
		if err != nil {
			return Head{}, pilot.Project{}, err
		}
		rev, err := s.restore(record)
		if err != nil {
			return Head{}, pilot.Project{}, fmt.Errorf("revision %s: %w", revisionID(record.Number), err)
		}
		p.Revisions = append(p.Revisions, rev)
		ref = record.Parent
	}
	slices.Reverse(p.Revisions)
	return head, p, nil
}

// ReadSnapshots resolves all requested revisions from the same captured head.
// An empty ID selects the head. Unselected revisions need only their records.
// Selected snapshots are integrity-checked. Consumers validate the semantics
// of their own output scope so inspection can still diagnose stale bindings.
func (s Store) ReadSnapshots(ctx context.Context, ids ...string) (Head, []Snapshot, error) {
	head, err := s.readHead(ctx)
	if err != nil {
		return Head{}, nil, err
	}
	numbers := make([]int, len(ids))
	pending := make(map[int]bool, len(ids))
	for i, id := range ids {
		number := head.Current.Number
		if id != "" {
			number, err = strconv.Atoi(strings.TrimPrefix(id, "r"))
			if err != nil || number < 1 || number > head.Current.Number || id != revisionID(number) {
				return Head{}, nil, fmt.Errorf("E_REVISION: revision %q not found", id)
			}
		}
		numbers[i], pending[number] = number, true
	}
	selected := make(map[int]Snapshot, len(pending))
	for ref := &head.Current; ref != nil && len(pending) > 0; {
		if err := ctx.Err(); err != nil {
			return Head{}, nil, err
		}
		record, err := s.record(head.ProjectID, *ref)
		if err != nil {
			return Head{}, nil, err
		}
		if pending[ref.Number] {
			rev, err := s.restoreSnapshot(record)
			if err != nil {
				return Head{}, nil, fmt.Errorf("revision %s: %w", revisionID(ref.Number), err)
			}
			selected[ref.Number] = Snapshot{
				Ref: *ref, Parent: record.Parent, SourceBlob: record.Source, FrozenBlob: record.Frozen,
				Receipt: record.Receipt, Restore: record.Restore, Revision: rev,
			}
			delete(pending, ref.Number)
		}
		ref = record.Parent
	}
	if len(pending) != 0 {
		return Head{}, nil, errors.New("E_REVISION: revision history is incomplete")
	}
	snapshots := make([]Snapshot, len(ids))
	for i, number := range numbers {
		snapshots[i] = selected[number]
	}
	return head, snapshots, nil
}

// ProposalBase opens the exact immutable source of a preview, even if a
// different writer has advanced the project since the proposal was prepared.
func (s Store) ProposalBase(p Proposal) (pilot.Revision, error) {
	r, err := s.record(p.Request.ProjectID, p.Base)
	if err != nil {
		return pilot.Revision{}, err
	}
	return s.restore(r)
}

func (s Store) readHead(ctx context.Context) (Head, error) {
	// On Windows an ordinary open of project.json can prevent replacement.
	// Hold the shared coordination lock only while opening the entry point.
	release, err := acquire(ctx, s.lockPath(), false)
	if err != nil {
		return Head{}, err
	}
	defer release()
	return s.head()
}

func (s Store) record(projectID string, ref RevisionRef) (revisionRecord, error) {
	var r revisionRecord
	if !validRef(ref) {
		return r, errors.New("invalid revision reference")
	}
	if err := s.readBlob("revisions", ref.Blob, ".json", &r); err != nil {
		return r, err
	}
	if r.ProjectID != projectID || r.Number != ref.Number ||
		(r.Number == 1 && r.Parent != nil) ||
		(r.Number > 1 && (r.Parent == nil || !validRef(*r.Parent) || r.Parent.Number != r.Number-1)) {
		return r, errors.New("revision identity or parent mismatch")
	}
	return r, nil
}

func (s Store) restore(r revisionRecord) (pilot.Revision, error) {
	rev, err := s.restoreSnapshot(r)
	if err != nil {
		return rev, err
	}
	return rev, rev.Validate()
}

func (s Store) restoreSnapshot(r revisionRecord) (pilot.Revision, error) {
	var plan pilot.Plan
	if err := s.readBlob("sources", r.Source, "", &plan); err != nil {
		return pilot.Revision{}, err
	}
	if plan.Format != pilot.PlanFormat {
		return pilot.Revision{}, errors.New("unsupported source plan format")
	}
	rev := pilot.Revision{ID: revisionID(r.Number), Profile: r.Profile,
		Width: plan.Canvas[0], Height: plan.Canvas[1], Brief: plan.Brief, Perspective: plan.Perspective.Clone(), Shapes: plan.Shapes,
		Groups: plan.Groups, Symbols: plan.Symbols, Layers: plan.Layers,
		Rig: plan.Rig, RigPresets: pilot.CloneInochiRigPresets(plan.RigPresets), MotionParts: plan.MotionParts, Edit: r.Edit}
	if r.Parent != nil {
		rev.Parent = revisionID(r.Parent.Number)
	}
	if err := s.readBlob("assets", r.Frozen, "", &rev.Frozen); err != nil {
		return rev, err
	}
	if r.Overrides != "" {
		var overrides map[string]string
		if err := s.readBlob("edits", r.Overrides, "", &overrides); err != nil {
			return rev, err
		}
		for i := range rev.Layers {
			for j := range rev.Layers[i].Marks {
				mark := &rev.Layers[i].Marks[j]
				if path, ok := overrides[mark.ID]; ok {
					mark.OverridePath = path
					delete(overrides, mark.ID)
				}
			}
		}
		if len(overrides) != 0 {
			return rev, errors.New("manual override has no target")
		}
	}
	if r.Generators != "" {
		var lock map[string]string
		if err := s.readBlob("generators", r.Generators, ".json", &lock); err != nil {
			return rev, err
		}
		if !equalRules(rev, lock) {
			return rev, errors.New("generator lock mismatches source shapes")
		}
	} else if !equalRules(rev, nil) {
		return rev, errors.New("missing generator lock")
	}
	brushes := pressureLocks(rev)
	if r.Brushes != "" {
		var lock map[string]brushLock
		if err := s.readBlob("generators", r.Brushes, ".json", &lock); err != nil {
			return rev, err
		}
		if !maps.Equal(brushes, lock) {
			return rev, errors.New("brush lock mismatches source strokes")
		}
	} else if len(brushes) != 0 {
		return rev, errors.New("missing brush lock")
	}
	hatches := hatchLocks(rev)
	if r.Hatches != "" {
		var lock map[string]string
		if err := s.readBlob("generators", r.Hatches, ".json", &lock); err != nil {
			return rev, err
		}
		if !maps.Equal(hatches, lock) {
			return rev, errors.New("hatch lock mismatches source recipes")
		}
	} else if len(hatches) != 0 {
		return rev, errors.New("missing hatch lock")
	}
	dry := dryLocks(rev)
	if r.DryBrushes != "" {
		var lock map[string]dryLock
		if err := s.readBlob("generators", r.DryBrushes, ".json", &lock); err != nil {
			return rev, err
		}
		if !maps.Equal(dry, lock) {
			return rev, errors.New("dry brush lock mismatches source recipes")
		}
	} else if len(dry) != 0 {
		return rev, errors.New("missing dry brush lock")
	}
	return rev, nil
}

type dryLock struct {
	Generator string `json:"generator"`
	Random    string `json:"random_algorithm"`
}

func dryLocks(rev pilot.Revision) map[string]dryLock {
	rules := make(map[string]dryLock)
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			if d := mark.Dry; d != nil {
				rules[mark.ID] = dryLock{d.Generator, d.Random}
			}
		}
	}
	return rules
}

func hatchLocks(rev pilot.Revision) map[string]string {
	rules := make(map[string]string)
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			if h := mark.Hatch; h != nil {
				rules[mark.ID] = h.Generator
			}
		}
	}
	return rules
}

type brushLock struct {
	Brush    string `json:"brush"`
	Sampling string `json:"sampling"`
}

func pressureLocks(rev pilot.Revision) map[string]brushLock {
	rules := make(map[string]brushLock)
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			if s := mark.Pressure; s != nil {
				rules[mark.ID] = brushLock{s.Brush, s.Sampling}
			}
		}
	}
	return rules
}

func equalRules(rev pilot.Revision, lock map[string]string) bool {
	count := 0
	for id, shape := range rev.Shapes {
		if shape.Rule == "" {
			continue
		}
		count++
		if lock[id] != shape.Rule {
			return false
		}
	}
	return count == len(lock)
}

// stage writes only immutable files. Publication of project.json is a separate step.
func (s Store) stage(ctx context.Context, head Head, rev pilot.Revision, receipt *Receipt) (RevisionRef, error) {
	if err := ctx.Err(); err != nil {
		return RevisionRef{}, err
	}
	number := head.Current.Number + 1
	r := revisionRecord{ProjectID: head.ProjectID, Number: number, Profile: rev.Profile, Edit: rev.Edit, Receipt: receipt}
	if head.Current.Number != 0 {
		r.Parent = &head.Current
	}
	plan := rev.Plan()
	plan.Layers = slices.Clone(plan.Layers)
	overrides := make(map[string]string)
	for i, layer := range plan.Layers {
		plan.Layers[i].Marks = slices.Clone(layer.Marks)
		for j := range plan.Layers[i].Marks {
			mark := &plan.Layers[i].Marks[j]
			if mark.OverridePath != "" {
				overrides[mark.ID] = mark.OverridePath
				mark.OverridePath = ""
			}
		}
	}
	rules := make(map[string]string)
	for id, shape := range rev.Shapes {
		if shape.Rule != "" {
			rules[id] = shape.Rule
		}
	}
	var err error
	if r.Source, err = s.putBlob(ctx, "sources", "", plan); err != nil {
		return RevisionRef{}, err
	}
	if r.Frozen, err = s.putBlob(ctx, "assets", "", rev.Frozen); err != nil {
		return RevisionRef{}, err
	}
	if len(overrides) != 0 {
		if r.Overrides, err = s.putBlob(ctx, "edits", "", overrides); err != nil {
			return RevisionRef{}, err
		}
	}
	if len(rules) != 0 {
		if r.Generators, err = s.putBlob(ctx, "generators", ".json", rules); err != nil {
			return RevisionRef{}, err
		}
	}
	if brushes := pressureLocks(rev); len(brushes) != 0 {
		if r.Brushes, err = s.putBlob(ctx, "generators", ".json", brushes); err != nil {
			return RevisionRef{}, err
		}
	}
	if hatches := hatchLocks(rev); len(hatches) != 0 {
		if r.Hatches, err = s.putBlob(ctx, "generators", ".json", hatches); err != nil {
			return RevisionRef{}, err
		}
	}
	if dry := dryLocks(rev); len(dry) != 0 {
		if r.DryBrushes, err = s.putBlob(ctx, "generators", ".json", dry); err != nil {
			return RevisionRef{}, err
		}
	}
	hash, err := s.putBlob(ctx, "revisions", ".json", r)
	return RevisionRef{Number: number, Blob: hash}, err
}

func (s Store) publish(ctx context.Context, head Head) error {
	data, err := canonicalJSON(head)
	if err != nil {
		return err
	}
	return sealBeforeReplace(filepath.Join(s.Dir, "project.json"), data, func() error {
		if s.checkpoint != nil {
			s.checkpoint("before_replace")
		}
		return ctx.Err()
	})
}

func (s Store) putBlob(ctx context.Context, dir, ext string, value any) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	data, err := canonicalJSON(value)
	if err != nil {
		return "", err
	}
	hash := digest(data)
	path := filepath.Join(s.Dir, dir, hash+ext)
	existing, err := os.ReadFile(path)
	switch {
	case err == nil:
		if !bytes.Equal(existing, data) {
			return "", fmt.Errorf("content mismatch at %s", path)
		}
	case errors.Is(err, os.ErrNotExist):
		if err := sealBeforeReplace(path, data, func() error {
			if s.checkpoint != nil {
				s.checkpoint("before_blob_replace:" + dir)
			}
			return ctx.Err()
		}); err != nil {
			return "", err
		}
	default:
		return "", err
	}
	return hash, nil
}

func (s Store) readBlob(dir, hash, ext string, out any) error {
	if !isDigest(hash) {
		return fmt.Errorf("invalid %s digest", dir)
	}
	path := filepath.Join(s.Dir, dir, hash+ext)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if digest(data) != hash {
		return fmt.Errorf("content digest mismatch at %s", path)
	}
	if err := decode(data, out); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func (s Store) lock(ctx context.Context) (func(), error) {
	return acquire(ctx, s.lockPath(), true)
}

func (s Store) lockPath() string { return filepath.Join(s.Dir, ".writer.lock") }

func revisionID(number int) string { return fmt.Sprintf("r%03d", number) }

func validRef(ref RevisionRef) bool { return ref.Number > 0 && isDigest(ref.Blob) }
