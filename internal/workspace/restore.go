package workspace

import (
	"context"
	"errors"
	"fmt"
	"io"
)

type RestoreRequest struct {
	ProtocolVersion string      `json:"protocol_version"`
	RequestID       string      `json:"request_id"`
	ProjectID       string      `json:"project_id"`
	Base            RevisionRef `json:"base"`
	Source          RevisionRef `json:"source"`
}

type RestoreReceipt struct {
	Request  RestoreRequest `json:"request"`
	Revision int            `json:"revision"`
}

func ReadRestoreRequest(r io.Reader) (RestoreRequest, error) {
	var request RestoreRequest
	data, err := readLimit(r, 1<<20)
	if err != nil {
		return request, err
	}
	if err := decode(data, &request); err != nil {
		return request, protocolError(err)
	}
	return request, request.validate()
}

func (r RestoreRequest) validate() error {
	if r.ProtocolVersion != protocolVersion || !validID(r.RequestID, 128) || !validID(r.ProjectID, 128) ||
		!validRef(r.Base) || !validRef(r.Source) || r.Source.Number >= r.Base.Number {
		return errors.New("E_SCHEMA: restore requires a request ID, project ID, and two exact revision references with source before base")
	}
	return nil
}

// Restore appends a revision reusing the source's immutable drawing assets.
func (s Store) Restore(ctx context.Context, request RestoreRequest) (RestoreReceipt, bool, error) {
	if err := request.validate(); err != nil {
		return RestoreReceipt{}, false, err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return RestoreReceipt{}, false, err
	}
	defer release()

	head, err := s.head()
	if err != nil {
		return RestoreReceipt{}, false, err
	}
	if head.ProjectID != request.ProjectID {
		return RestoreReceipt{}, false, errors.New("E_PROJECT_ID: request belongs to a different project")
	}
	old, err := s.findRequest(ctx, head, request.RequestID)
	if err != nil {
		return RestoreReceipt{}, false, err
	}
	if old != nil {
		if old.Restore == nil || old.Restore.Request != request {
			return RestoreReceipt{}, false, errors.New("E_IDEMPOTENCY_CONFLICT: request_id already has different content")
		}
		return *old.Restore, true, nil
	}
	if head.Current != request.Base {
		return RestoreReceipt{}, false, errors.New("E_REVISION_CONFLICT: restore base differs from current snapshot")
	}

	ref := head.Current
	var source revisionRecord
	for {
		if err := ctx.Err(); err != nil {
			return RestoreReceipt{}, false, err
		}
		source, err = s.record(head.ProjectID, ref)
		if err != nil {
			return RestoreReceipt{}, false, err
		}
		if ref.Number == request.Source.Number {
			break
		}
		ref = *source.Parent
	}
	if ref != request.Source {
		return RestoreReceipt{}, false, errors.New("E_REVISION_CONFLICT: restore source differs from recorded history")
	}
	if _, err := s.restore(source); err != nil {
		return RestoreReceipt{}, false, fmt.Errorf("E_RESTORE_SOURCE: invalid snapshot %s: %w", revisionID(ref.Number), err)
	}

	receipt := RestoreReceipt{Request: request, Revision: head.Current.Number + 1}
	source.Number, source.Parent = receipt.Revision, &head.Current
	source.Receipt, source.Edit, source.Restore = nil, nil, &receipt
	hash, err := s.putBlob(ctx, "revisions", ".json", source)
	if err != nil {
		return RestoreReceipt{}, false, err
	}
	newRef := RevisionRef{Number: receipt.Revision, Blob: hash}
	if err := s.publishRevision(ctx, head, newRef); err != nil {
		return RestoreReceipt{}, false, err
	}
	s.recordRestoreHistory(head, newRef, receipt)
	return receipt, false, nil
}
