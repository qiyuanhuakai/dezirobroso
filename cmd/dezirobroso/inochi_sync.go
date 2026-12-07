package main

import (
	"context"
	"dezirobroso/internal/inochi"
	"encoding/json"
	"flag"
	"fmt"
	"time"
)

func runInochiSync(args []string) error {
	c := flag.NewFlagSet("inochi-sync", flag.ContinueOnError)
	node := c.Uint64("node", 1<<32, "Part UUID")
	source := c.String("source", "", "replacement SVG or PNG")
	group := c.String("group", "", "SVG id")
	crop := c.String("crop", "[0,0,0,0]", "[left,top,right,bottom]")
	width := c.Int("canvas-width", 0, "registered SVG width")
	hash := c.String("base", "", "expected SHA256")
	out := c.String("out", "", "new INP path")
	if e := c.Parse(args); e != nil {
		return e
	}
	if c.NArg() != 1 || *node >= 1<<32 || *source == "" || *out == "" {
		return fmt.Errorf("expected -node UUID -source FILE -out NEW.inp MODEL.inp")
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
