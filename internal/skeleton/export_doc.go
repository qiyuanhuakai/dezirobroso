package skeleton

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ExportPart describes a single textured mesh part for Spine / Godot export.
type ExportPart struct {
	Name      string       `json:"name"`
	Slot      string       `json:"slot,omitempty"`
	Bone      string       `json:"bone,omitempty"`
	ZOrder    int          `json:"z_order"`
	Vertices  [][2]float64 `json:"vertices"`
	UVs       [][2]float64 `json:"uvs"`
	Triangles [][3]int     `json:"triangles"`
	Image     image.Image  `json:"-"`
	TexWidth  int          `json:"tex_width,omitempty"`
	TexHeight int          `json:"tex_height,omitempty"`
	Color     [4]float64   `json:"color,omitempty"` // RGBA in [0,1]; all-zero defaults to opaque white
}

// EffectiveSlot returns Slot if non-empty, otherwise Name.
func (p ExportPart) EffectiveSlot() string {
	if p.Slot != "" {
		return p.Slot
	}
	return p.Name
}

// EffectiveTexSize returns the resolved texture dimensions in pixels.
func (p ExportPart) EffectiveTexSize() (int, int) {
	if p.Image != nil {
		b := p.Image.Bounds()
		if b.Dx() > 0 && b.Dy() > 0 {
			return b.Dx(), b.Dy()
		}
	}
	w, h := p.TexWidth, p.TexHeight
	if w <= 0 {
		w = 4
	}
	if h <= 0 {
		h = 4
	}
	return w, h
}

// ExportDeformFrame stores sampled per-vertex rest-space deltas at Time for
// Spine deform animation tracks.
type ExportDeformFrame struct {
	Time   float64      `json:"time"`
	Deltas [][2]float64 `json:"deltas"`
}

// ExportDoc bundles a Skeleton, textured mesh Parts, and optional sampled
// parametric deform tracks for export to Spine 4.x and Godot 4.x.
type ExportDoc struct {
	Name          string                                    `json:"name"`
	Width         int                                       `json:"width,omitempty"`
	Height        int                                       `json:"height,omitempty"`
	FPS           float64                                   `json:"fps,omitempty"`
	YDown         bool                                      `json:"y_down,omitempty"`
	Skeleton      *Skeleton                                 `json:"skeleton"`
	Parts         []ExportPart                              `json:"parts"`
	DeformTracks  map[string]map[string][]ExportDeformFrame `json:"deform_tracks,omitempty"`
	SkinMode      SkinMode                                  `json:"skin_mode,omitempty"`
	GodotUseIKMod bool                                      `json:"godot_use_ik_mod,omitempty"`
}

func validateExportDoc(doc ExportDoc) error {
	if doc.Skeleton == nil {
		return errors.New("export doc skeleton is nil")
	}
	if err := doc.Skeleton.Validate(); err != nil {
		return fmt.Errorf("invalid skeleton: %w", err)
	}
	if len(doc.Skeleton.Bones) == 0 {
		return errors.New("export doc skeleton requires at least 1 bone")
	}
	seenParts := make(map[string]struct{}, len(doc.Parts))
	for i, p := range doc.Parts {
		if p.Name == "" {
			return fmt.Errorf("part at index %d has empty name", i)
		}
		if _, dup := seenParts[p.Name]; dup {
			return fmt.Errorf("duplicate part name %q", p.Name)
		}
		seenParts[p.Name] = struct{}{}
		if len(p.UVs) > 0 && len(p.UVs) != len(p.Vertices) {
			return fmt.Errorf("part %q uvs length %d != vertices length %d", p.Name, len(p.UVs), len(p.Vertices))
		}
		for ti, tri := range p.Triangles {
			for _, vi := range tri {
				if vi < 0 || vi >= len(p.Vertices) {
					return fmt.Errorf("part %q triangle %d references out-of-range vertex %d", p.Name, ti, vi)
				}
			}
		}
	}
	return nil
}

func sortedParts(parts []ExportPart) []ExportPart {
	out := append([]ExportPart(nil), parts...)
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].ZOrder < out[j].ZOrder
	})
	return out
}

func resolvePartImage(p ExportPart) *image.RGBA {
	w, h := p.EffectiveTexSize()
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	if p.Image != nil {
		draw.Draw(rgba, rgba.Bounds(), p.Image, p.Image.Bounds().Min, draw.Src)
		return rgba
	}
	// Transparent placeholder with subtle non-zero corner alpha only if needed;
	// keep clean transparent RGBA so placeholder textures are valid PNGs.
	draw.Draw(rgba, rgba.Bounds(), image.NewUniform(color.RGBA{0, 0, 0, 0}), image.Point{}, draw.Src)
	return rgba
}

func writePNGFile(path string, img image.Image) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func sanitizeIdentifier(s, fallback string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else if r == ' ' || r == '.' || r == '/' || r == '\\' {
			b.WriteByte('_')
		}
	}
	res := strings.Trim(b.String(), "_")
	if res == "" {
		return fallback
	}
	return res
}

func docBaseName(doc ExportDoc) string {
	if doc.Name != "" {
		return sanitizeIdentifier(doc.Name, "skeleton")
	}
	if doc.Skeleton != nil && doc.Skeleton.Name != "" {
		return sanitizeIdentifier(doc.Skeleton.Name, "skeleton")
	}
	return "skeleton"
}
