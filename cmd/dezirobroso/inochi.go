package main

import (
	"context"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pet"
	"dezirobroso/internal/petpack"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"path/filepath"
	"strings"
)

func runInochi(args []string) error {
	c := flag.NewFlagSet("inochi-render", flag.ContinueOnError)
	var f inochi.Frame
	c.IntVar(&f.Width, "width", 1280, "width per model (1..4096)")
	c.IntVar(&f.Height, "height", 1440, "height (1..4096)")
	zoom := c.Float64("zoom", 1, "camera zoom (0..64)")
	c.BoolVar(&f.Half, "half", false, "upper body")
	c.BoolVar(&f.Fit, "fit", false, "fit the model bounds to the viewport exactly (drops the default 3.5% margin)")
	c.BoolVar(&f.NoPhysics, "no-physics", false, "disable physics drivers")
	idle := c.String("pet-idle", "", "save and render a stationary pointer cycle")
	demo := c.String("pet-demo", "", "save the desktop action timeline and render it")
	timeline := c.String("timeline", "", "recorded movement JSON")
	compare := c.String("compare", "", "second INP")
	pose := c.String("pose", "{}", "parameter pairs by name or #UUID")
	focus := c.Int("strip", 0, "export up to nine frames around this 1-based frame as one PNG")
	crop := c.String("crop", "", "strip or video region as JSON [x,y,width,height]")
	out := c.String("out", "", "new frame directory or strip PNG")
	videoOut := c.String("video", "", "stream directly to FFmpeg video file (.mp4/.webm) without intermediate PNGs")
	bgSpec := c.String("bg", "", "video background (white|black|transparent|#RRGGBB|#RRGGBBAA; default white, or transparent for .webm)")
	codec := c.String("codec", "auto", "video codec (auto|nvenc|libx264|vp9)")
	crf := c.Int("crf", 18, "video quality factor (1..51)")
	var region image.Rectangle
	if err := c.Parse(args); err != nil {
		return err
	}
	if !(*zoom > 0 && *zoom <= 64) {
		return fmt.Errorf("expected zoom in (0,64]")
	}
	f.Zoom = float32(*zoom)
	if c.NArg() != 1 || (*out == "" && *videoOut == "") || (*out != "" && *videoOut != "") {
		return fmt.Errorf("inochi-render requires either -out NEW_DIR or -video OUT_FILE, plus a model.inp")
	}
	if *focus < 0 || (*focus != 0 && *videoOut != "") || (*focus == 0 && *videoOut == "" && *crop != "") || (*focus != 0 && *compare != "") {
		return fmt.Errorf("use -crop with -strip N or -video; -strip cannot be combined with -compare or -video")
	}
	region = image.Rect(0, 0, f.Width, f.Height)
	if *crop != "" {
		var a []int
		if json.Unmarshal([]byte(*crop), &a) != nil || len(a) != 4 || a[0] < 0 || a[1] < 0 || a[2] < 1 || a[3] < 1 || a[2] > 8192 || a[3] > 4096 || a[0] > 8192 || a[1] > 4096 {
			return fmt.Errorf("expected -crop '[x,y,width,height]' in pixels")
		}
		region = image.Rect(a[0], a[1], a[0]+a[2], a[1]+a[3])
	}
	m, err := petpack.Load(c.Arg(0))
	if err != nil {
		return err
	}
	var other *inochi.Model
	if *compare != "" {
		other, err = petpack.Load(*compare)
		if err != nil {
			return err
		}
	}
	var t inochi.Timeline
	if *demo != "" || *idle != "" {
		if *pose != "{}" || *timeline != "" || *compare != "" || m.Actions == nil || (*idle != "" && *demo != "") {
			return fmt.Errorf("choose -pet-demo or -pet-idle with a single .dzpet without another input")
		}
		mixer, e := pet.NewMixer(m, m.DesktopRoles)
		if e != nil {
			return e
		}
		path, generate := *demo, mixer.Demo
		if *idle != "" {
			path, generate = *idle, mixer.Idle
		}
		if e = generate(path); e != nil {
			return e
		}
		t, err = inochi.ReadTimeline(path)
		if err != nil {
			return err
		}
	} else if *timeline == "" {
		var p inochi.Pose
		if err = json.Unmarshal([]byte(*pose), &p); err != nil {
			return err
		}
		t = inochi.Timeline{FPS: 60, Frames: []inochi.Sample{{Pose: p}}}
	} else {
		if *pose != "{}" {
			return fmt.Errorf("choose -timeline or -pose")
		}
		t, err = inochi.ReadTimeline(*timeline)
		if err != nil {
			return err
		}
	}
	if *videoOut != "" {
		effectiveBG := *bgSpec
		if strings.TrimSpace(effectiveBG) == "" && strings.EqualFold(filepath.Ext(*videoOut), ".webm") {
			effectiveBG = "transparent"
		}
		bgCol, hasBG, e := inochi.ParseBackground(effectiveBG)
		if e != nil {
			return e
		}
		var videoCrop image.Rectangle
		if *crop != "" {
			videoCrop = region
		}
		rec, e := inochi.CaptureVideo(context.Background(), m, other, t, f, inochi.VideoOptions{
			OutputPath:    *videoOut,
			Background:    bgCol,
			HasBackground: hasBG,
			Crop:          videoCrop,
			Codec:         *codec,
			CRF:           *crf,
		})
		if e != nil {
			return e
		}
		return printJSON(rec)
	}
	if *focus != 0 {
		info, e := inochi.RenderStrip(context.Background(), m, t, f, *focus, region, *out)
		if e != nil {
			return e
		}
		return printJSON(info)
	}
	result, err := inochi.Capture(context.Background(), m, other, t, f, *out)
	if err != nil {
		return err
	}
	return printJSON(result)
}
