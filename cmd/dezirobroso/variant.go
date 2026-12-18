package main

import (
	"context"
	"errors"
	"flag"
	"strings"

	"dezirobroso/internal/workspace"
)

func runVariant(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: variant (list|sheet|audit) [OPTIONS] PROJECT")
	}
	sub := args[0]
	switch sub {
	case "list":
		fs := flag.NewFlagSet("variant list", flag.ContinueOnError)
		rev := fs.String("rev", "", "revision (default current)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: variant list [-rev ID] PROJECT")
		}
		rep, err := workspace.ListVariants(context.Background(), fs.Arg(0), strings.TrimSpace(*rev))
		if err != nil {
			return err
		}
		return printJSON(rep)
	case "sheet":
		fs := flag.NewFlagSet("variant sheet", flag.ContinueOnError)
		rev := fs.String("rev", "", "revision (default current)")
		group := fs.String("group", "", "optional single variant group to render")
		scale := fs.Int("scale", 1, "raster scale (1..4)")
		out := fs.String("out", "", "output contact sheet PNG path")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: variant sheet [-rev ID] [-group GROUP] [-scale N] -out SHEET.png PROJECT")
		}
		rep, err := workspace.RenderVariantSheet(context.Background(), fs.Arg(0), workspace.VariantSheetOptions{
			Revision: strings.TrimSpace(*rev),
			Group:    strings.TrimSpace(*group),
			Scale:    *scale,
			Out:      strings.TrimSpace(*out),
		})
		if err != nil {
			return err
		}
		return printJSON(rep)
	case "audit":
		fs := flag.NewFlagSet("variant audit", flag.ContinueOnError)
		rev := fs.String("rev", "", "revision (default current)")
		group := fs.String("group", "", "optional single variant group to audit")
		outDir := fs.String("out", "", "optional output directory for variant-audit.json and variant-audit-board.png")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: variant audit [-rev ID] [-group GROUP] [-out DIR] PROJECT")
		}
		rep, err := workspace.RunVariantAudit(context.Background(), fs.Arg(0), workspace.VariantAuditOptions{
			Revision: strings.TrimSpace(*rev),
			Group:    strings.TrimSpace(*group),
			OutDir:   strings.TrimSpace(*outDir),
		})
		if err != nil {
			return err
		}
		return printJSON(rep)
	default:
		return errors.New("usage: variant (list|sheet|audit) [OPTIONS] PROJECT")
	}
}
