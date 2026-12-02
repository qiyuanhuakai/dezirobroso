package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"dezirobroso/internal/pilot"
)

func TestDirectoryHistoryRoundTrip(t *testing.T) {
	p := pilot.New()
	if err := p.SetFringe(28); err != nil {
		t.Fatal(err)
	}
	if err := p.RetouchShade("fringe-tip-shadow", "M 270 189 Q 300 205 352 231 L 335 244 L 270 222 Z"); err != nil {
		t.Fatal(err)
	}
	store, expectedHead := setup(t, p)
	head, actual, err := store.Read()
	if err != nil || !reflect.DeepEqual(actual, p) || head != expectedHead {
		t.Fatalf("history round trip failed, head=%+v, error=%v", head, err)
	}
	want, err := pilot.Render(p.Revisions[0], "full", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := pilot.Render(actual.Revisions[0], "full", "")
	if err != nil || !bytes.Equal(want.Pix, got.Pix) {
		t.Fatalf("historical replay changed after migration: %v", err)
	}
	record, err := store.record(head.ProjectID, head.Current)
	if err != nil || record.Overrides == "" {
		t.Fatalf("missing override blob: %v", err)
	}
	if err := os.WriteFile(filepath.Join(store.Dir, "assets", record.Frozen), []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Read(); err == nil || !strings.Contains(err.Error(), "digest mismatch") {
		t.Fatalf("corrupt frozen asset returned %v", err)
	}
}

func TestCommitIsIdempotentAndRevalidatesScope(t *testing.T) {
	store, head := setup(t, pilot.New())
	p := preview(t, store, request(head, "same", 70))
	if got, err := store.head(); err != nil || got != head {
		t.Fatalf("preview changed the head: %v", err)
	}
	forged := preview(t, store, request(head, "same", 70))
	forged.Candidate.Brief.Prompt = "unapproved source change"
	_, forged.CandidateDigest, _ = proposalDigests(forged.Request, forged.Candidate)
	_, _, err := store.Commit(t.Context(), forged)
	expectCode(t, err, "E_WRITE_SCOPE")

	other := preview(t, store, request(head, "same", 72))
	first, replayed, err := store.Commit(t.Context(), p)
	if err != nil || replayed || first.Revision != 2 || !slices.Equal(first.ChangedIDs, []string{"left-eye-iris"}) {
		t.Fatalf("unexpected first commit: %+v %t %v", first, replayed, err)
	}
	second, replayed, err := store.Commit(t.Context(), p)
	if err != nil || !replayed || !reflect.DeepEqual(first, second) {
		t.Fatalf("unexpected receipt after reopening: %+v %t %v", second, replayed, err)
	}
	_, _, err = store.Commit(t.Context(), other)
	expectCode(t, err, "E_IDEMPOTENCY_CONFLICT")
}

func TestCommitCancellationAndRetry(t *testing.T) {
	store, head := setup(t, pilot.New())
	p := preview(t, store, request(head, "cancel", 68))
	ctx, cancel := context.WithCancel(t.Context())
	store.checkpoint = func(stage string) {
		if stage == "before_publish" {
			cancel()
		}
	}
	if _, _, err := store.Commit(ctx, p); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled commit returned %v", err)
	}
	store.checkpoint = nil
	if got, _, err := store.Read(); err != nil || head != got {
		t.Fatalf("cancelled commit changed the head: %v", err)
	}
	if _, replayed, err := store.Commit(t.Context(), p); err != nil || replayed {
		t.Fatalf("retry of cancelled commit was not a fresh commit: %t %v", replayed, err)
	}
}

func TestWriterProcessTermination(t *testing.T) {
	for _, stage := range []string{"before_publish", "before_replace", "after_publish"} {
		t.Run(stage, func(t *testing.T) {
			store, head := setup(t, pilot.New())
			p := preview(t, store, request(head, stage, 69))
			child := writer(t, store, p, stage)
			var exit *exec.ExitError
			if output, err := child.CombinedOutput(); !errors.As(err, &exit) || exit.ExitCode() != 87 {
				t.Fatalf("child returned %v: %s", err, output)
			}
			recoverHead, recoverProject, err := store.Read()
			isPublished := stage == "after_publish"
			wantCount := 1
			if isPublished {
				wantCount = 2
			}
			if err != nil || recoverHead.Current.Number != wantCount || len(recoverProject.Revisions) != wantCount {
				t.Fatalf("incomplete recovery: %+v %v", recoverHead, err)
			}
			receipt, replayed, err := store.Commit(t.Context(), p)
			if err != nil || replayed != isPublished || receipt.Revision != 2 {
				t.Fatalf("recovery retry: %+v %t %v", receipt, replayed, err)
			}
		})
	}
}

func TestRequestNormalizationAndValidation(t *testing.T) {
	input := `{"protocol_version":"0.1","request_id":"a","project_id":"project","base_revision":1,
		"allowed_write_ids":["left-eye-iris"],
		"ops":[{"op":"set_material_rgb","part_id":"left-eye-iris","slot":"base","rgb":[70,-0,101]}]}`
	first, err := ReadRequest(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	reordered := `{"ops":[{"rgb":[70,0,101],"slot":"base","part_id":"left-eye-iris","op":"set_material_rgb"}],
		"allowed_write_ids":["left-eye-iris"],"base_revision":1,"project_id":"project","request_id":"a","protocol_version":"0.1"}`
	second, err := ReadRequest(strings.NewReader(reordered))
	if err != nil {
		t.Fatal(err)
	}
	a, err := canonicalJSON(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := canonicalJSON(second)
	if err != nil || !bytes.Equal(a, b) {
		t.Fatalf("request normalization differs: %s, %s, %v", a, b, err)
	}
	for _, invalid := range []string{
		strings.Replace(input, `"request_id":"a"`, `"request_id":"a","request_id":"b"`, 1),
		strings.Replace(input, `"request_id"`, `"REQUEST_ID"`, 1),
		strings.Replace(input, `[70,-0,101]`, `[70,null,101]`, 1),
	} {
		_, err := ReadRequest(strings.NewReader(invalid))
		expectCode(t, err, "E_SCHEMA")
	}
}

func TestConcurrentWriterProcesses(t *testing.T) {
	store, head := setup(t, pilot.New())
	left := writer(t, store, preview(t, store, request(head, "first", 66)), "")
	right := writer(t, store, preview(t, store, request(head, "second", 67)), "")
	var leftLog, rightLog bytes.Buffer
	left.Stdout, left.Stderr = &leftLog, &leftLog
	right.Stdout, right.Stderr = &rightLog, &rightLog
	if err := left.Start(); err != nil {
		t.Fatal(err)
	}
	if err := right.Start(); err != nil {
		left.Process.Kill()
		left.Wait()
		t.Fatal(err)
	}
	codes := []int{exitCode(t, left.Wait()), exitCode(t, right.Wait())}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{0, 89}) {
		t.Fatalf("concurrent result %v: %s %s", codes, &leftLog, &rightLog)
	}
	if head, p, err := store.Read(); err != nil || head.Current.Number != 2 || len(p.Revisions) != 2 {
		t.Fatalf("concurrent writers produced invalid head %+v: %v", head, err)
	}
}

func TestWriterChild(t *testing.T) {
	if os.Getenv("DEZIROBROSO_TEST_WRITER") == "" {
		return
	}
	store := Store{Dir: os.Getenv("DEZIROBROSO_TEST_STORE")}
	file, err := os.Open(os.Getenv("DEZIROBROSO_TEST_PROPOSAL"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := ReadProposal(file)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	store.checkpoint = func(stage string) {
		if stage == os.Getenv("DEZIROBROSO_TEST_CHECKPOINT") {
			if os.Getenv("DEZIROBROSO_TEST_PAUSE") == "1" {
				if _, err := fmt.Fprintln(os.Stdout, stage); err != nil {
					t.Fatal(err)
				}
				var input [1]byte
				_, err := os.Stdin.Read(input[:])
				t.Fatalf("paused writer resumed without process termination: %v", err)
			}
			os.Exit(87)
		}
	}
	if _, _, err := store.Commit(t.Context(), p); err != nil {
		if strings.HasPrefix(err.Error(), "E_REVISION_CONFLICT:") {
			os.Exit(89)
		}
		t.Fatal(err)
	}
}

func setup(t *testing.T, p pilot.Project) (Store, Head) {
	t.Helper()
	store := Store{Dir: filepath.Join(t.TempDir(), "paint")}
	head, err := store.Init(p)
	if err != nil {
		t.Fatal(err)
	}
	return store, head
}

func request(head Head, id string, red int) Request {
	return Request{ProtocolVersion: "0.1", RequestID: id, ProjectID: head.ProjectID,
		BaseRevision: head.Current.Number, AllowedWriteIDs: []string{"left-eye-iris"},
		Ops: []EditOperation{{Op: "set_material_rgb", PartID: "left-eye-iris", Slot: "base", RGB: []int{red, 72, 101}}}}
}

func preview(t *testing.T, store Store, request Request) Proposal {
	t.Helper()
	p, err := store.Preview(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func writer(t *testing.T, store Store, p Proposal, stage string) *exec.Cmd {
	t.Helper()
	file := filepath.Join(t.TempDir(), "proposal.json")
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestWriterChild$")
	cmd.Env = append(os.Environ(), "DEZIROBROSO_TEST_WRITER=1",
		"DEZIROBROSO_TEST_STORE="+store.Dir, "DEZIROBROSO_TEST_PROPOSAL="+file, "DEZIROBROSO_TEST_CHECKPOINT="+stage)
	return cmd
}

func exitCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	t.Fatal(err)
	return -1
}

func expectCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || !strings.HasPrefix(err.Error(), code+":") {
		t.Fatalf("expected %s, got %v", code, err)
	}
}
