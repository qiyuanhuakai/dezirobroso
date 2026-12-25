package main

import (
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/gripkit"
	"dezirobroso/internal/hand3d"
)

func loadOptionalPNG(path string) (image.Image, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, nil
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode PNG %q: %w", p, err)
	}
	return img, nil
}

func saveHandSynthPNG(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func runHandSynth(args []string) error {
	fs := flag.NewFlagSet("hand-synth", flag.ContinueOnError)
	var presetStr, sideStr, propPNGPath, palettePNGPath, outDir, outCompPath, beforePNGPath, outBoardPath, boardTitle string
	var width, height int
	var propCX, propCY, propScale, propOffX, propOffY float64

	fs.StringVar(&presetStr, "preset", string(hand3d.PoseMicHold), "3D pose preset: gamepad_play, mic_hold, sword_hold")
	fs.StringVar(&sideStr, "side", "", "hand side override: left, right or both")
	fs.IntVar(&width, "width", 0, "output image width (default per preset)")
	fs.IntVar(&height, "height", 0, "output image height (default per preset)")
	fs.StringVar(&propPNGPath, "prop-png", "", "optional real prop PNG to composite between back and front layers")
	fs.StringVar(&palettePNGPath, "palette-png", "", "optional rest hand PNG to extract character skin palette")
	fs.Float64Var(&propCX, "prop-cx", 0, "optional normalized prop grip X [0..1]")
	fs.Float64Var(&propCY, "prop-cy", 0, "optional normalized prop grip Y [0..1]")
	fs.Float64Var(&propScale, "prop-scale", 0, "optional multiplier on default prop fit scale")
	fs.Float64Var(&propOffX, "prop-ox", 0, "optional prop pixel X offset")
	fs.Float64Var(&propOffY, "prop-oy", 0, "optional prop pixel Y offset")
	fs.StringVar(&outDir, "out-dir", "", "optional output directory for all sandwich PNG layers")
	fs.StringVar(&outCompPath, "out-composite", "", "optional output path for composite preview PNG")
	fs.StringVar(&beforePNGPath, "before-png", "", "optional old screenshot PNG for 4-panel comparison board")
	fs.StringVar(&outBoardPath, "out-board", "", "optional output path for 4-panel comparison board PNG")
	fs.StringVar(&boardTitle, "title", "", "optional title for comparison board")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	preset := hand3d.PosePreset(strings.ToLower(strings.TrimSpace(presetStr)))
	if preset != hand3d.PoseGamepadPlay && preset != hand3d.PoseMicHold && preset != hand3d.PoseSwordHold {
		return fmt.Errorf("E_SCHEMA: invalid -preset %q (expected gamepad_play|mic_hold|sword_hold)", presetStr)
	}
	propImg, err := loadOptionalPNG(propPNGPath)
	if err != nil {
		return err
	}
	pal := hand3d.DefaultPalette()
	if strings.TrimSpace(palettePNGPath) != "" {
		palImg, err := loadOptionalPNG(palettePNGPath)
		if err != nil {
			return err
		}
		pal = hand3d.ExtractPaletteFromPNG(palImg)
	}
	res, err := hand3d.Render(hand3d.RenderOptions{
		Preset:      preset,
		Side:        gripkit.Side(strings.ToLower(strings.TrimSpace(sideStr))),
		Width:       width,
		Height:      height,
		Palette:     pal,
		PropImage:   propImg,
		PropCenterX: propCX,
		PropCenterY: propCY,
		PropScale:   propScale,
		PropOffsetX: propOffX,
		PropOffsetY: propOffY,
	})
	if err != nil {
		return err
	}
	files := map[string]string{}
	if strings.TrimSpace(outDir) != "" {
		pairs := []struct {
			key, name string
			img       image.Image
		}{
			{"back", "hand_back.png", res.BackLayer},
			{"front_ulnar", "hand_front_ulnar.png", res.FrontUlnar},
			{"front_index", "hand_front_index.png", res.FrontIndex},
			{"front_thumb", "hand_front_thumb.png", res.FrontThumb},
			{"front", "hand_front.png", res.FrontCombined},
			{"composite", "composite.png", res.Composite},
		}
		for _, p := range pairs {
			fp := filepath.Join(outDir, p.name)
			if err := saveHandSynthPNG(fp, p.img); err != nil {
				return err
			}
			files[p.key] = fp
		}
	}
	if strings.TrimSpace(outCompPath) != "" {
		if err := saveHandSynthPNG(outCompPath, res.Composite); err != nil {
			return err
		}
		files["out_composite"] = outCompPath
	}
	if strings.TrimSpace(outBoardPath) != "" {
		beforeImg, err := loadOptionalPNG(beforePNGPath)
		if err != nil {
			return err
		}
		title := boardTitle
		if title == "" {
			title = "HAND3D " + string(preset)
		}
		board := hand3d.ComposeComparisonBoard(title, beforeImg, res.Composite, res.BackLayer, res.FrontCombined)
		if err := saveHandSynthPNG(outBoardPath, board); err != nil {
			return err
		}
		files["out_board"] = outBoardPath
	}
	return printJSON(map[string]any{
		"status":  "ok",
		"preset":  preset,
		"metrics": res.Metrics,
		"files":   files,
	})
}
