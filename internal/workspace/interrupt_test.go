package workspace

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
)

func guardedBrowMove(t *testing.T) (Store, Head, Proposal) {
	t.Helper()
	project := pilot.New()
	store, head := setup(t, project)
	rev := project.Revisions[0]
	req := geometryRequest(head, []string{"brow-right"}, EditOperation{
		Op: "translate_path", PartID: "brow-right",
		Translation: &PathTranslation{Target: "paint", DX: 2.5, DY: -1},
	})
	req.PixelGuard = &PixelGuard{BaseRevisionSHA256: head.Current.Blob, RenderProfile: rev.Profile,
		AllowedRect: &[4]int{0, 0, rev.Width, rev.Height}}
	p := preview(t, store, req)
	if p.PixelGuard.Changed.Changed < 1 || p.PixelGuard.Outside.Changed != 0 {
		t.Fatal("fixture has no protected local pixel change")
	}
	return store, head, p
}

func TestCancellationBeforeFrozenBlobReplacement(t *testing.T) {
	store, initial, proposal := guardedBrowMove(t)
	assets := filepath.Join(store.Dir, "assets")
	before, err := os.ReadDir(assets)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store.checkpoint = func(stage string) {
		if stage == "before_blob_replace:assets" {
			cancel()
		}
	}
	if _, _, err := store.Commit(ctx, proposal); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled blob write returned %v", err)
	}
	store.checkpoint = nil
	if after, err := os.ReadDir(assets); err != nil || !slices.EqualFunc(after, before, func(a, b os.DirEntry) bool {
		return a.Name() == b.Name()
	}) {
		t.Fatalf("cancellation left a new frozen asset or temporary file: %v, %v", after, err)
	}
	if current, err := store.head(); err != nil || current != initial {
		t.Fatalf("cancelled staged write changed the visible project: %+v, %v", current, err)
	}
	if receipt, replayed, err := store.Commit(t.Context(), proposal); err != nil || replayed || receipt.Revision != 2 {
		t.Fatalf("retry could not publish the same proposal: %+v, %t, %v", receipt, replayed, err)
	}
	t.Log("cancelled before the frozen asset replacement; assets and r001 remained intact; original proposal retried as r002")
}

func TestForcedWriterTerminationPreservesGuardedEdit(t *testing.T) {
	for _, stage := range []string{
		"before_blob_replace:sources", "before_blob_replace:assets", "before_blob_replace:revisions",
		"before_replace", "after_publish",
	} {
		t.Run(strings.ReplaceAll(stage, ":", "_"), func(t *testing.T) {
			store, initial, proposal := guardedBrowMove(t)
			killWriterAt(t, store, proposal, stage)
			published := stage == "after_publish"
			wantRevision, wantDigest := 1, proposal.PixelGuard.BaselineDigest
			if published {
				wantRevision, wantDigest = 2, proposal.PixelGuard.CandidateDigest
			}
			beforeRetry, reopened, err := store.Read()
			if err != nil || beforeRetry.Current.Number != wantRevision || len(reopened.Revisions) != wantRevision ||
				(!published && beforeRetry != initial) {
				t.Fatalf("interrupted write left incomplete history: %+v, %v", beforeRetry, err)
			}
			assertRevisionPixels(t, reopened.Revisions[wantRevision-1], wantDigest)
			first, replayed, err := store.Commit(t.Context(), proposal)
			if err != nil || replayed != published || first.Revision != 2 ||
				!reflect.DeepEqual(first.PixelGuard, proposal.PixelGuard) {
				t.Fatalf("wrong retry after termination: %+v, %t, %v", first, replayed, err)
			}
			second, replayed, err := store.Commit(t.Context(), proposal)
			if err != nil || !replayed || !reflect.DeepEqual(first, second) {
				t.Fatalf("retry did not return the original receipt: %+v, %t, %v", second, replayed, err)
			}
			head, afterRetry, err := store.Read()
			if err != nil || head.Current.Number != 2 || len(afterRetry.Revisions) != 2 {
				t.Fatalf("retry lost or duplicated drawing history: %+v, %v", head, err)
			}
			assertRevisionPixels(t, afterRetry.Revisions[0], proposal.PixelGuard.BaselineDigest)
			assertRevisionPixels(t, afterRetry.Revisions[1], proposal.PixelGuard.CandidateDigest)
			t.Logf("forced kill at %s; reopened r%03d; first retry replayed=%t; final r002 matches preview", stage, wantRevision, published)
		})
	}
}

func killWriterAt(t *testing.T, store Store, proposal Proposal, stage string) {
	t.Helper()
	cmd := writer(t, store, proposal, stage)
	cmd.Env = append(cmd.Env, "DEZIROBROSO_TEST_PAUSE=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var waited bool
	defer func() {
		if !waited {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	// writer's command context bounds this read even if the checkpoint is not reached.
	line, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != stage {
		t.Fatalf("writer did not pause at %q (reported %q): %v", stage, line, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	waited = true
	var killed *exec.ExitError
	if !errors.As(err, &killed) || killed.ExitCode() == 87 {
		t.Fatalf("writer terminated without the external kill: %v, %s", err, &stderr)
	}
}

func assertRevisionPixels(t *testing.T, revision pilot.Revision, digest string) {
	t.Helper()
	img, err := pilot.Render(revision, "full", "")
	if err != nil || pilot.RenderDigest(revision.Profile, img) != digest {
		t.Fatalf("reopened %s does not reproduce its complete pixels: %v", revision.ID, err)
	}
}
