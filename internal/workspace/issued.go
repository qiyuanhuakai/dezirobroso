package workspace

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
)

const previewDir = "cache/previews"

type previewRecord struct {
	Version         int         `json:"version"`
	Base            RevisionRef `json:"base"`
	RequestDigest   string      `json:"request_digest"`
	CandidateDigest string      `json:"candidate_digest"`
	Writes          []string    `json:"actual_write_ids"`
}

func (p Proposal) previewRecord() previewRecord {
	return previewRecord{p.Version, p.Base, p.RequestDigest, p.CandidateDigest, p.ChangedIDs}
}

func (s Store) issue(ctx context.Context, p Proposal) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	previewPath := filepath.Join(s.Dir, previewDir)
	if err := os.MkdirAll(previewPath, 0755); err != nil {
		return err
	}
	if _, err := s.putBlob(ctx, previewDir, ".json", p.previewRecord()); err != nil {
		return err
	}
	// The leaf directory is synced by blob publication. Persist the parent
	// entries as well, including the first Preview that created them.
	if err := syncDirectory(filepath.Dir(previewPath)); err != nil {
		return err
	}
	return syncDirectory(s.Dir)
}

func (s Store) verifyIssued(p Proposal) error {
	data, err := canonicalJSON(p.previewRecord())
	if err != nil {
		return err
	}
	path := filepath.Join(s.Dir, previewDir, digest(data)+".json")
	issued, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("E_PREVIEW_REQUIRED: create a preview of this proposal on the current base")
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(data, issued) {
		return errors.New("E_PROPOSAL_INVALID: preview record digest mismatch")
	}
	return nil
}
