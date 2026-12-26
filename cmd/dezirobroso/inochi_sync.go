package main

import (
	"context"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/workspace"
	"encoding/json"
	"flag"
	"fmt"
	"time"
)

func runInochiSync(args []string) error {
	c := flag.NewFlagSet("inochi-sync", flag.ContinueOnError)
	node := c.Uint64("node", 1<<32, "Part UUID")
	source := c.String("source", "", "replacement SVG or PNG")
	group := c.String("group", "", "SVG id or target project layer group ID (with -to-project)")
	crop := c.String("crop", "[0,0,0,0]", "[left,top,right,bottom]")
	width := c.Int("canvas-width", 0, "registered SVG width")
	hash := c.String("base", "", "expected SHA256")
	out := c.String("out", "", "new INP path")
	toProject := c.String("to-project", "", "reverse sync: target drawing project directory")
	syncMode := c.String("mode", "merge", "reverse sync mode: merge, overwrite, or replace_all")
	dryRun := c.Bool("dry-run", false, "reverse sync dry run")
	if e := c.Parse(args); e != nil {
		return e
	}
	if *toProject != "" {
		if c.NArg() != 1 {
			return fmt.Errorf("expected -to-project DIR [-mode merge|overwrite|replace_all] [-group ID] [-dry-run] MODEL.inp")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		rep, err := workspace.SyncFromINP(ctx, *toProject, workspace.SyncFromINPOptions{
			INPPath: c.Arg(0),
			Mode:    *syncMode,
			GroupID: *group,
			DryRun:  *dryRun,
		})
		if err != nil {
			return err
		}
		return printJSON(rep)
	}
	if c.NArg() != 1 || *node >= 1<<32 || *source == "" || *out == "" {
		return fmt.Errorf("expected -node UUID -source FILE -out NEW.inp MODEL.inp (or -to-project DIR MODEL.inp)")
	}
	m, e := inochi.Open(c.Arg(0))
	if e != nil {
		return e
	}
	if *hash != "" && *hash != m.Hash {
		return fmt.Errorf("model changed since inspection")
	}
	opts := inochi.TextureSource{Group: *group, CanvasWidth: *width}
	if e = json.Unmarshal([]byte(*crop), &opts.Crop); e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	next, e := m.Sync(ctx, uint32(*node), *source, opts)
	if e != nil {
		return e
	}
	if e = next.Save(*out); e != nil {
		return e
	}
	return printJSON(map[string]any{"model_sha256": next.Hash, "source_sha256": m.Hash, "node": *node, "file": *out})
}
