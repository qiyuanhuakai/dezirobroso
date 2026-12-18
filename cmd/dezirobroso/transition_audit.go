package main

import (
	"context"
	"errors"
	"flag"
	"image"
	"strconv"
	"strings"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petpack"
)

func parseCropRect(spec string) (image.Rectangle, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return image.Rectangle{}, nil
	}
	parts := strings.Split(spec, ",")
	if len(parts) != 4 {
		return image.Rectangle{}, errors.New("crop must be x,y,w,h")
	}
	vals := make([]int, 4)
	for i, p := range parts {
		v, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return image.Rectangle{}, err
		}
		vals[i] = v
	}
	return image.Rect(vals[0], vals[1], vals[0]+vals[2], vals[1]+vals[3]), nil
}

func runTransitionAudit(args []string) error {
	fs := flag.NewFlagSet("transition-audit", flag.ContinueOnError)
	tlPath := fs.String("timeline", "", "timeline JSON for SDK transition audit")
	framesDir := fs.String("frames", "", "optional directory of already-rendered PNG frames")
	cropSpec := fs.String("crop", "", "ROI crop as x,y,w,h")
	outDir := fs.String("out", "", "optional output directory for transition-audit.json and transition-strip.png")
	width := fs.Int("width", 1024, "render width (when using -timeline)")
	height := fs.Int("height", 1536, "render height (when using -timeline)")
	zoom := fs.Float64("zoom", 1.0, "camera zoom (when using -timeline)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	crop, err := parseCropRect(*cropSpec)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*framesDir) != "" {
		rep, err := inochi.AuditTransitionDir(strings.TrimSpace(*framesDir), crop, strings.TrimSpace(*outDir))
		if err != nil {
			return err
		}
		return printJSON(rep)
	}
	if strings.TrimSpace(*tlPath) == "" || fs.NArg() != 1 {
		return errors.New("usage: transition-audit (-timeline FILE MODEL.inp | -frames DIR) [-crop x,y,w,h] [-out DIR]")
	}
	m, err := petpack.Load(fs.Arg(0))
	if err != nil {
		return err
	}
	tl, err := inochi.ReadTimeline(strings.TrimSpace(*tlPath))
	if err != nil {
		return err
	}
	rep, err := m.AuditTransitionSDK(context.Background(), &tl, *width, *height, float32(*zoom), crop, strings.TrimSpace(*outDir))
	if err != nil {
		return err
	}
	return printJSON(rep)
}
