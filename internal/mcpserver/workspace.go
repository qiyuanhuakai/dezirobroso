// Package mcpserver implements the pure-Go Dezirobroso workbench MCP server
// over stdio (JSON-RPC 2.0), exposing all 44 workbench tools directly on top
// of internal/refdiag, internal/pixeltool, internal/pettool, internal/inoverify,
// and the local dezirobroso CLI engine.
package mcpserver

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"dezirobroso/internal/refdiag"
)

// EngineError mirrors pilot/reference_project.EngineError, carrying the parsed
// diagnostic JSON object returned by the dezirobroso CLI on non-zero exit.
type EngineError struct {
	Diagnostic map[string]any
	Message    string
}

func (e *EngineError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if code, _ := e.Diagnostic["code"].(string); code != "" {
		if msg, _ := e.Diagnostic["message"].(string); msg != "" {
			return code + ": " + msg
		}
		return code
	}
	return "dezirobroso engine error"
}

// EngineFunc executes a dezirobroso CLI subcommand. When expectJSON is true,
// stdout is parsed as a JSON object; otherwise nil, nil is returned on exit 0.
type EngineFunc func(expectJSON bool, args ...string) (map[string]any, error)

// Workspace defines the sandboxed project root, artifact output directory,
// and compiled dezirobroso engine CLI path.
type Workspace struct {
	Root      string
	Artifacts string
	Engine    string
	// Runner overrides subprocess execution of Engine when non-nil (for tests).
	Runner EngineFunc
}

// NewWorkspace resolves and validates the workspace root, artifacts directory
// (sandboxed inside root), and engine binary path.
func NewWorkspace(root, artifacts, engine string) (*Workspace, error) {
	absRoot, err := resolveExisting(root)
	if err != nil {
		return nil, fmt.Errorf("workspace: %w", err)
	}
	fi, err := os.Stat(absRoot)
	if err != nil || !fi.IsDir() {
		return nil, fmt.Errorf("workspace must be a directory: %s", root)
	}
	absEngine, err := resolveExisting(engine)
	if err != nil {
		return nil, fmt.Errorf("engine: %w", err)
	}
	efi, err := os.Stat(absEngine)
	if err != nil || efi.IsDir() {
		return nil, fmt.Errorf("engine must be a file: %s", engine)
	}
	if artifacts == "" {
		artifacts = filepath.Join("out", "agent-workbench")
	}
	ws := &Workspace{Root: absRoot, Engine: absEngine}
	resolvedArt, err := ws.Path(artifacts)
	if err != nil {
		return nil, err
	}
	ws.Artifacts = resolvedArt
	return ws, nil
}

func resolveExisting(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(eval), nil
	}
	return filepath.Clean(abs), nil
}

// resolvePossiblyMissing resolves symlinks along the deepest existing ancestor
// of path so sandboxing cannot be bypassed via symlinks or ".." traversal.
func resolvePossiblyMissing(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if eval, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(eval), nil
	}
	var tail []string
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if eval, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, eval)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...)), nil
		}
	}
}

func isWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	// On Windows, filepath.Rel fails across drives (handled above), and clean
	// relative paths never start with a volume or separator.
	if filepath.IsAbs(rel) {
		return false
	}
	return true
}

// Path resolves value relative to Workspace.Root (or as an absolute path) and
// verifies it stays strictly inside Workspace.Root.
func (w *Workspace) Path(value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", errors.New("Path must not be empty")
	}
	root, err := resolvePossiblyMissing(w.Root)
	if err != nil {
		return "", err
	}
	candidate := value
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	resolved, err := resolvePossiblyMissing(candidate)
	if err != nil {
		return "", err
	}
	if !isWithinRoot(root, resolved) {
		return "", fmt.Errorf("Path is outside the configured workspace: %s", value)
	}
	return resolved, nil
}

// Output creates a fresh unique artifact subdirectory under Workspace.Artifacts.
func (w *Workspace) Output(action string) (string, error) {
	artRoot, err := w.Path(w.Artifacts)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(artRoot, 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(artRoot, action+"-")
}

// Run executes the dezirobroso CLI and parses its JSON object output.
func (w *Workspace) Run(args ...string) (map[string]any, error) {
	return w.runWithMode(true, args...)
}

// RunRaw executes the dezirobroso CLI without expecting JSON stdout.
func (w *Workspace) RunRaw(args ...string) error {
	_, err := w.runWithMode(false, args...)
	return err
}

func (w *Workspace) runWithMode(expectJSON bool, args ...string) (map[string]any, error) {
	if w.Runner != nil {
		return w.Runner(expectJSON, args...)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 190*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, w.Engine, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, errors.New("dezirobroso engine timed out")
	}
	outBytes := bytes.TrimSpace(stdout.Bytes())
	if err != nil {
		diag := map[string]any{}
		if len(outBytes) > 0 {
			_ = json.Unmarshal(outBytes, &diag)
		}
		if len(diag) == 0 {
			if errBytes := bytes.TrimSpace(stderr.Bytes()); len(errBytes) > 0 {
				_ = json.Unmarshal(errBytes, &diag)
			}
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			if m, _ := diag["message"].(string); m != "" {
				msg = m
			} else if len(outBytes) > 0 {
				msg = string(outBytes)
			} else {
				msg = err.Error()
			}
		}
		return nil, &EngineError{Diagnostic: diag, Message: msg}
	}
	if !expectJSON {
		return nil, nil
	}
	if len(outBytes) == 0 {
		return nil, errors.New("dezirobroso engine produced empty JSON output")
	}
	var obj map[string]any
	if err := json.Unmarshal(outBytes, &obj); err != nil {
		return nil, fmt.Errorf("parse dezirobroso JSON output: %w", err)
	}
	if obj == nil {
		return nil, errors.New("dezirobroso engine did not return a JSON object")
	}
	return obj, nil
}

func (w *Workspace) siblingBinary(base string) string {
	name := base
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(w.Engine), name)
}

func fileExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func readJSONFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func writeJSONFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func randomHex16() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func fieldsMap(data map[string]any, keys ...string) map[string]any {
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		if v, ok := data[k]; ok {
			out[k] = v
		}
	}
	return out
}

func mergeMaps(dst map[string]any, srcs ...map[string]any) map[string]any {
	if dst == nil {
		dst = map[string]any{}
	}
	for _, s := range srcs {
		for k, v := range s {
			dst[k] = v
		}
	}
	return dst
}

func withRevision(rev string) []string {
	if rev != "" {
		return []string{"-rev", rev}
	}
	return nil
}

// BoolFlag formats a Go boolean flag identically to pilot/agent_workbench.bool_flag.
func BoolFlag(name string, value bool) string {
	if value {
		return "-" + name + "=true"
	}
	return "-" + name + "=false"
}

// LayerFilterFlag validates and formats -layer flags identically to pilot/agent_workbench.layer_filter_flag.
func LayerFilterFlag(layers []string) ([]string, error) {
	if layers == nil {
		return nil, nil
	}
	cleaned := make([]string, 0, len(layers))
	for _, item := range layers {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" || strings.Contains(item, ",") {
			return nil, fmt.Errorf("Invalid layer ID in layer filter: %q", item)
		}
		cleaned = append(cleaned, trimmed)
	}
	if len(cleaned) == 0 {
		return nil, nil
	}
	return []string{"-layer", strings.Join(cleaned, ",")}, nil
}

// ExplodeFlags validates and formats explode flags identically to pilot/agent_workbench.explode_flags.
func ExplodeFlags(explode, style string, reassemble, frames *bool, maxLayers int) ([]string, error) {
	if maxLayers < 0 {
		return nil, errors.New("explode_max_layers must be >= 0")
	}
	var flags []string
	if explode != "" {
		flags = append(flags, "-explode", explode)
	}
	if style != "" {
		flags = append(flags, "-explode-style", style)
	}
	if reassemble != nil {
		flags = append(flags, BoolFlag("explode-reassemble", *reassemble))
	}
	if frames != nil {
		flags = append(flags, BoolFlag("explode-frames", *frames))
	}
	if maxLayers > 0 {
		flags = append(flags, "-explode-max-layers", strconv.Itoa(maxLayers))
	}
	return flags, nil
}

// CursorVariantFlags formats cursor and variant replay flags identically to pilot/agent_workbench.cursor_variant_flags.
func CursorVariantFlags(cursor *bool, style string, scale *float64, trail, includeVariants *bool) []string {
	var flags []string
	if cursor != nil {
		flags = append(flags, BoolFlag("cursor", *cursor))
	}
	if style != "" {
		flags = append(flags, "-cursor-style", style)
	}
	if scale != nil {
		flags = append(flags, "-cursor-scale", strconv.FormatFloat(*scale, 'f', -1, 64))
	}
	if trail != nil {
		flags = append(flags, BoolFlag("cursor-trail", *trail))
	}
	if includeVariants != nil {
		flags = append(flags, BoolFlag("include-variants", *includeVariants))
	}
	return flags
}

func snapshotIdentity(data map[string]any) map[string]any {
	out := map[string]any{}
	if v, ok := data["project_id"]; ok {
		out["project_id"] = v
	}
	if v, ok := data["revision_id"]; ok {
		out["revision_id"] = v
	}
	if v, ok := data["revision"]; ok {
		out["revision"] = v
	}
	if v, ok := data["render_profile"]; ok {
		out["render_profile"] = v
	}
	return out
}

func jsonEqual(a, b any) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(ab, bb)
}

func asInt(v any) (int, bool) {
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) || t != math.Trunc(t) {
			return 0, false
		}
		return int(t), true
	case json.Number:
		i, err := t.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	}
	return 0, false
}

func asFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return 0, false
		}
		return t, true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case json.Number:
		f, err := t.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

func asStr(v any) string {
	s, _ := v.(string)
	return s
}

func (w *Workspace) pickStacks(project string, identity map[string]any, points [][2]int, batchLimit int, mode string, scale, limit int, includeOccluded bool) (map[[2]int]refdiag.PickStackRecord, error) {
	out := make(map[[2]int]refdiag.PickStackRecord, len(points))
	if len(points) == 0 {
		return out, nil
	}
	if batchLimit < 1 {
		batchLimit = 256
	}
	revID := asStr(identity["revision_id"])
	tmpDir, err := os.MkdirTemp("", "dezirobroso-pick-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	useGridFlags := mode != "full" || scale != 1
	for start := 0; start < len(points); start += batchLimit {
		end := start + batchLimit
		if end > len(points) {
			end = len(points)
		}
		batch := points[start:end]
		ptFile := filepath.Join(tmpDir, fmt.Sprintf("points-%d.json", start))
		if err := writeJSONFile(ptFile, batch); err != nil {
			return nil, err
		}
		flags := []string{"pick"}
		if revID != "" {
			flags = append(flags, "-rev", revID)
		}
		if useGridFlags {
			flags = append(flags, "-mode", mode, "-scale", strconv.Itoa(scale))
		}
		flags = append(flags, "-limit", strconv.Itoa(limit))
		if includeOccluded {
			flags = append(flags, "-include-occluded")
		}
		flags = append(flags, "-points", ptFile, project)
		res, err := w.Run(flags...)
		if err != nil {
			return nil, err
		}
		if !jsonEqual(snapshotIdentity(res), identity) {
			return nil, errors.New("the project snapshot changed between rendering and hotspot lookup")
		}
		if useGridFlags || includeOccluded {
			gotScale, okScale := asInt(res["sample_scale"])
			if asStr(res["mode"]) != mode || !okScale || gotScale != scale {
				return nil, errors.New("the engine did not pick from the requested render mode and sample grid")
			}
		}
		if includeOccluded && res["include_occluded"] != true {
			return nil, errors.New("the engine did not include covered marks in the lookup")
		}
		rawPoints, okPts := res["points"].([]any)
		if !okPts || len(rawPoints) != len(batch) {
			return nil, errors.New("the project engine returned the wrong number of pixel lookups")
		}
		for i, item := range rawPoints {
			b, err := json.Marshal(item)
			if err != nil {
				return nil, errors.New("the project engine did not return the requested pixel lookup")
			}
			var rec refdiag.PickStackRecord
			if err := json.Unmarshal(b, &rec); err != nil || rec.XY != batch[i] || rec.Hits == nil {
				return nil, errors.New("the project engine did not return the requested pixel lookup")
			}
			out[rec.XY] = rec
		}
	}
	return out, nil
}

func (w *Workspace) pickHits(project string, identity map[string]any, points [][2]int, batchLimit int, mode string, scale int) (map[[2]int]*refdiag.PickHit, error) {
	stacks, err := w.pickStacks(project, identity, points, batchLimit, mode, scale, 1, false)
	if err != nil {
		return nil, err
	}
	hits := make(map[[2]int]*refdiag.PickHit, len(stacks))
	for pt, rec := range stacks {
		if len(rec.Hits) > 0 {
			h := rec.Hits[0]
			hits[pt] = &h
		} else {
			hits[pt] = nil
		}
	}
	return hits, nil
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
