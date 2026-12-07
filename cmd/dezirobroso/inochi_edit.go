package main

import (
	"dezirobroso/internal/inochi"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

func runRigEdit(args []string) error {
	c := flag.NewFlagSet("inochi-edit", flag.ContinueOnError)
	recipe := c.String("recipe", "", "edit request JSON")
	out := c.String("out", "", "new .inp file")
	node := c.Uint("node", 0, "inspect one node with mesh")
	if err := c.Parse(args); err != nil {
		return err
	}
	if c.NArg() != 1 {
		return errors.New("expected one model")
	}
	m, e := inochi.Open(c.Arg(0))
	if e != nil {
		return e
	}
	if *recipe == "" && *out == "" {
		tree, e := m.Tree()
		if e != nil {
			return e
		}
		var list []inochi.Node
		for _, n := range tree.Flatten() {
			if *node != 0 && uint(n.ID) != *node {
				continue
			}
			copy := *n
			copy.Children = nil
			if *node == 0 {
				copy.Mesh = inochi.Mesh{}
			}
			list = append(list, copy)
		}
		if len(list) == 0 {
			return fmt.Errorf("node %d not found", *node)
		}
		var keys []inochi.Key
		if *node != 0 {
			keys, e = m.Keys(uint32(*node))
			if e != nil {
				return e
			}
		}
		return printJSON(map[string]any{"model_sha256": m.Hash, "nodes": list, "keys": keys})
	}
	if *recipe == "" || *out == "" || *node != 0 {
		return errors.New("use -recipe REQUEST -out NEW.inp or -node ID")
	}
	f, e := os.Open(*recipe)
	if e != nil {
		return e
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 8<<20))
	dec.DisallowUnknownFields()
	var r inochi.Recipe
	if e = dec.Decode(&r); e != nil {
		return e
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("unexpected data after recipe")
	}
	next, e := m.CheckedApply(r)
	if e != nil {
		return e
	}
	if e = next.Save(*out); e != nil {
		return e
	}
	return printJSON(map[string]any{"model_sha256": next.Hash, "source_sha256": m.Hash, "file": *out, "edits": len(r.Changes)})
}
