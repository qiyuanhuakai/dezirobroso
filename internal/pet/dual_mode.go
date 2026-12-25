package pet

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/pixelcompile"
)

// RenderMode selects between full DZI6 live rendering and ultra-low-overhead
// precompiled pixel sprite playback sharing the same pet state machine.
type RenderMode string

const (
	ModeHighResDZI6 RenderMode = "high_res"
	ModePixelSprite RenderMode = "pixel"
)

// AutoSwitchPolicy optionally flips to pixel mode when host load crosses a threshold.
type AutoSwitchPolicy struct {
	AutoSwitchToPixel bool    `json:"auto_switch_to_pixel,omitempty"`
	HighLoadThreshold float64 `json:"high_load_threshold,omitempty"` // [0..1], default 0.85
}

// DualModeController loads a pixelcompile scene directory and shares behavioral
// state transitions between high-res DZI6 and low-overhead pixel sprite modes.
type DualModeController struct {
	Mode   RenderMode
	Policy AutoSwitchPolicy

	sceneDir string
	doc      *pixelcompile.PixelSceneDocument
	cels     map[string]*image.NRGBA
	actions  map[string]pixelcompile.SceneAction
}

// NewDualModeController initializes a controller defaulting to high-res DZI6 mode.
func NewDualModeController() *DualModeController {
	return &DualModeController{
		Mode:    ModeHighResDZI6,
		cels:    make(map[string]*image.NRGBA),
		actions: make(map[string]pixelcompile.SceneAction),
	}
}

// HasPixelScene reports whether a pixel scene manifest is loaded.
func (c *DualModeController) HasPixelScene() bool {
	return c != nil && c.doc != nil && len(c.doc.Actions) > 0
}

// SetMode switches between ModeHighResDZI6 and ModePixelSprite (falling back to
// high-res if no pixel scene is loaded).
func (c *DualModeController) SetMode(mode RenderMode) RenderMode {
	if c == nil {
		return ModeHighResDZI6
	}
	if mode == ModePixelSprite && c.HasPixelScene() {
		c.Mode = ModePixelSprite
	} else {
		c.Mode = ModeHighResDZI6
	}
	return c.Mode
}

// ToggleMode flips between high-res DZI6 and pixel sprite mode when loaded.
func (c *DualModeController) ToggleMode() RenderMode {
	if c == nil || !c.HasPixelScene() {
		return ModeHighResDZI6
	}
	if c.Mode == ModePixelSprite {
		c.Mode = ModeHighResDZI6
	} else {
		c.Mode = ModePixelSprite
	}
	return c.Mode
}

// UpdateAutoLoad toggles between pixel and high-res mode based on host load [0..1].
// Returns true when the active mode changed.
func (c *DualModeController) UpdateAutoLoad(load float64) bool {
	if c == nil || !c.Policy.AutoSwitchToPixel || !c.HasPixelScene() {
		return false
	}
	thresh := c.Policy.HighLoadThreshold
	if thresh <= 0 {
		thresh = 0.85
	}
	prev := c.Mode
	if load >= thresh {
		c.Mode = ModePixelSprite
	} else if load <= thresh-0.12 {
		c.Mode = ModeHighResDZI6
	}
	return c.Mode != prev
}

// LoadPixelScene reads scene.json and all referenced PNG cels from dir.
func (c *DualModeController) LoadPixelScene(dir string) error {
	scenePath := filepath.Join(dir, "scene.json")
	raw, err := os.ReadFile(scenePath)
	if err != nil {
		return err
	}
	var doc pixelcompile.PixelSceneDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("parse %s: %w", scenePath, err)
	}
	if doc.Size[0] <= 0 || doc.Size[1] <= 0 {
		return fmt.Errorf("invalid pixel scene size %v", doc.Size)
	}
	cels := make(map[string]*image.NRGBA)
	for _, layers := range doc.Poses {
		for _, ref := range layers {
			if ref.PNG == "" {
				continue
			}
			if _, ok := cels[ref.PNG]; ok {
				continue
			}
			fp := filepath.Join(dir, filepath.FromSlash(ref.PNG))
			f, err := os.Open(fp)
			if err != nil {
				return fmt.Errorf("open cel %s: %w", ref.PNG, err)
			}
			im, err := png.Decode(f)
			_ = f.Close()
			if err != nil {
				return fmt.Errorf("decode cel %s: %w", ref.PNG, err)
			}
			n := image.NewNRGBA(im.Bounds())
			draw.Draw(n, n.Bounds(), im, im.Bounds().Min, draw.Src)
			cels[ref.PNG] = n
		}
	}
	actions := make(map[string]pixelcompile.SceneAction, len(doc.Actions))
	for _, a := range doc.Actions {
		actions[strings.ToLower(strings.TrimSpace(a.Name))] = a
	}
	c.sceneDir = dir
	c.doc = &doc
	c.cels = cels
	c.actions = actions
	return nil
}

func (c *DualModeController) pickAction(state string) pixelcompile.SceneAction {
	key := strings.ToLower(strings.TrimSpace(state))
	if a, ok := c.actions[key]; ok {
		return a
	}
	for name, a := range c.actions {
		if strings.Contains(name, key) {
			return a
		}
	}
	if a, ok := c.actions["idle"]; ok {
		return a
	}
	return c.doc.Actions[0]
}

// RenderPixelFrame composites the current behavioral state frame using crisp
// nearest-neighbor scaling into targetW x targetH RGBA output.
func (c *DualModeController) RenderPixelFrame(state string, clockSec float64, facingDir int, targetW, targetH int) *image.RGBA {
	if !c.HasPixelScene() || targetW <= 0 || targetH <= 0 {
		return nil
	}
	action := c.pickAction(state)
	if len(action.Frames) == 0 {
		return nil
	}
	totalMS := 0
	for _, fr := range action.Frames {
		if fr.DurationMS > 0 {
			totalMS += fr.DurationMS
		} else {
			totalMS += 100
		}
	}
	tMS := int(clockSec * 1000.0)
	if totalMS > 0 {
		tMS %= totalMS
		if tMS < 0 {
			tMS += totalMS
		}
	}
	poseName := action.Frames[0].Pose
	acc := 0
	for _, fr := range action.Frames {
		d := fr.DurationMS
		if d <= 0 {
			d = 100
		}
		acc += d
		if tMS < acc {
			poseName = fr.Pose
			break
		}
	}
	layers := c.doc.Poses[poseName]
	sw, sh := c.doc.Size[0], c.doc.Size[1]
	native := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	for _, lname := range c.doc.Layers {
		ref, ok := layers[lname]
		if !ok {
			continue
		}
		cel, ok := c.cels[ref.PNG]
		if !ok {
			continue
		}
		cb := cel.Bounds()
		for y := 0; y < cb.Dy(); y++ {
			dy := ref.At[1] + y
			if dy < 0 || dy >= sh {
				continue
			}
			for x := 0; x < cb.Dx(); x++ {
				dx := ref.At[0] + x
				if dx < 0 || dx >= sw {
					continue
				}
				src := cel.NRGBAAt(cb.Min.X+x, cb.Min.Y+y)
				if src.A == 0 {
					continue
				}
				dst := native.NRGBAAt(dx, dy)
				sa := float64(src.A) / 255.0
				da := float64(dst.A) / 255.0
				oa := sa + da*(1-sa)
				if oa <= 0 {
					continue
				}
				native.SetNRGBA(dx, dy, color.NRGBA{
					R: uint8((float64(src.R)*sa + float64(dst.R)*da*(1-sa)) / oa),
					G: uint8((float64(src.G)*sa + float64(dst.G)*da*(1-sa)) / oa),
					B: uint8((float64(src.B)*sa + float64(dst.B)*da*(1-sa)) / oa),
					A: uint8(oa * 255),
				})
			}
		}
	}
	// Fit native scene into targetW x targetH preserving aspect with nearest-neighbor sampling.
	out := image.NewRGBA(image.Rect(0, 0, targetW, targetH))
	scale := min(float64(targetW)/float64(sw), float64(targetH)/float64(sh))
	if scale >= 1 {
		scale = float64(int(scale))
	}
	dw := int(float64(sw) * scale)
	dh := int(float64(sh) * scale)
	ox := (targetW - dw) / 2
	oy := targetH - dh
	flip := facingDir < 0
	for y := 0; y < dh; y++ {
		sy := y * sh / max(1, dh)
		for x := 0; x < dw; x++ {
			sx := x * sw / max(1, dw)
			if flip {
				sx = sw - 1 - sx
			}
			cpx := native.NRGBAAt(sx, sy)
			if cpx.A == 0 {
				continue
			}
			// Premultiply for UpdateLayeredWindow RGBA buffer compatibility.
			pa := float64(cpx.A) / 255.0
			out.SetRGBA(ox+x, oy+y, color.RGBA{
				R: uint8(float64(cpx.R) * pa),
				G: uint8(float64(cpx.G) * pa),
				B: uint8(float64(cpx.B) * pa),
				A: cpx.A,
			})
		}
	}
	return out
}
