// Command dezirobroso-mcp serves the Dezirobroso workbench MCP server over stdio.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"dezirobroso/internal/mcpserver"
)

func defaultEnginePath() string {
	exeName := "dezirobroso"
	if runtime.GOOS == "windows" {
		exeName += ".exe"
	}
	exe, err := os.Executable()
	if err != nil {
		return exeName
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := filepath.Dir(exe)
	parentCandidate := filepath.Join(filepath.Dir(dir), exeName)
	if fi, err := os.Stat(parentCandidate); err == nil && !fi.IsDir() {
		return parentCandidate
	}
	return filepath.Join(dir, exeName)
}

func main() {
	var workspaceDir string
	var enginePath string
	var artifactsPath string
	var profile string

	flag.StringVar(&workspaceDir, "workspace", "", "root for tool-visible project files (required)")
	flag.StringVar(&enginePath, "engine", defaultEnginePath(), "compiled dezirobroso CLI")
	flag.StringVar(&artifactsPath, "artifacts", filepath.Join("out", "agent-workbench"), "location for generated artifacts, relative to the workspace unless absolute")
	flag.StringVar(&profile, "profile", "all", "exposed MCP tool profile: all (40), live2d (37), or pixel (10)")
	flag.Parse()

	if workspaceDir == "" {
		fmt.Fprintln(os.Stderr, "error: --workspace is required")
		os.Exit(2)
	}
	ws, err := mcpserver.NewWorkspace(workspaceDir, artifactsPath, enginePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}
	server := mcpserver.NewServer(ws)
	if err := server.SetProfile(profile); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(2)
	}
	if err := server.Serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}
