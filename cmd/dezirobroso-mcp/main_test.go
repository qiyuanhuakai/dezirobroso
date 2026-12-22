package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMCPBinaryStdioSmoke(t *testing.T) {
	tmp := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	engineBin := filepath.Join(tmp, "dezirobroso"+ext)
	mcpBin := filepath.Join(tmp, "dezirobroso-mcp"+ext)

	for _, target := range [][2]string{
		{"./cmd/dezirobroso", engineBin},
		{"./cmd/dezirobroso-mcp", mcpBin},
	} {
		cmd := exec.Command("go", "build", "-o", target[1], target[0])
		cmd.Dir = repoRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build %s: %v\n%s", target[0], err, string(out))
		}
	}

	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Test default engine discovery (engine sits next to dezirobroso-mcp)
	cmd := exec.Command(mcpBin, "--workspace", wsDir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	msgs := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"workbench_capabilities","arguments":{}}}`,
	}
	if _, err := stdin.Write([]byte(strings.Join(msgs, "\n") + "\n")); err != nil {
		t.Fatal(err)
	}
	_ = stdin.Close()

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var lines []string
	for scanner.Scan() {
		if l := strings.TrimSpace(scanner.Text()); l != "" {
			lines = append(lines, l)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("dezirobroso-mcp exited with error: %v", err)
	}
	if len(lines) != 3 {
		t.Fatalf("got %d responses, want 3:\n%v", len(lines), lines)
	}

	var listResp map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil {
		t.Fatal(err)
	}
	tools := listResp["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 73 {
		t.Fatalf("binary tools/list count = %d, want 73", len(tools))
	}

	var capResp map[string]any
	if err := json.Unmarshal([]byte(lines[2]), &capResp); err != nil {
		t.Fatal(err)
	}
	sc := capResp["result"].(map[string]any)["structuredContent"].(map[string]any)
	if sc["inochi_toolkit_available"] != true {
		t.Fatalf("inochi_toolkit_available = %v, want true", sc["inochi_toolkit_available"])
	}
}
