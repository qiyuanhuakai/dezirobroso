package pilot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
)

// Rest v1 stores the lossless recipe for a regular mesh. Coordinates are
// canvas pixels, UVs span [0,1] and the grid uses InochiGrid.mesh ordering.
type InochiRest struct {
	Crop     [4]int `json:"crop_xyxy_px"`
	Geometry string `json:"geometry_sha256"`
}

func (r InochiRest) rect(scale int) image.Rectangle {
	c := r.Crop
	return image.Rectangle{Min: image.Pt(c[0]*scale, c[1]*scale), Max: image.Pt(c[2]*scale, c[3]*scale)}
}

func (rev Revision) registration(d motionDrawing, rig InochiRig, crop [4]int) InochiRest {
	h := sha256.New()
	enc := json.NewEncoder(h)
	part := d.part
	part.Name = ""
	enc.Encode([]any{rev.Width, rev.Height, part, rig.Meshes[part.ID], crop})
	for _, i := range d.indices {
		op := rev.Frozen[i]
		op.Color = ""
		enc.Encode(op)
	}
	return InochiRest{crop, fmt.Sprintf("%x", h.Sum(nil))}
}

func (rev Revision) checkRest(layout motionLayout, rig InochiRig) error {
	if len(rig.Rest) != len(layout.drawings) {
		return fmt.Errorf("E_REBIND: enabled parts changed, review and rebuild rest_v1")
	}
	for _, d := range layout.drawings {
		id := d.part.ID
		r := rig.Rest[id]
		rect := r.rect(1)
		if rect.Empty() || !rect.In(image.Rect(0, 0, rev.Width, rev.Height)) || r != rev.registration(d, rig, r.Crop) {
			return fmt.Errorf("E_REBIND: part %s (%s) geometry or topology changed, review offsets and rebuild rest_v1", id, d.part.Name)
		}
	}
	return nil
}

func (rev Revision) validateRig() error {
	layout, err := rev.resolveMotion()
	if err != nil {
		return err
	}
	if err = rev.checkRest(layout, *rev.Rig); err != nil {
		return err
	}
	_, err = rev.compileScene(layout, *rev.Rig, 1)
	return err
}

// BindInochiRig imports a legacy rig once. Keeping rest_v1 asks for strict
// reuse. Removing it explicitly requests a fresh registration.
func (rev Revision) BindInochiRig(ctx context.Context, input InochiRig) (*InochiRig, error) {
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	rig, err := ReadInochiRig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	for i, p := range rig.Parameters {
		if p.ID == "" {
			rig.Parameters[i].ID = p.Name
		}
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, err
	}
	if _, err = rev.compileScene(layout, rig, 1); err != nil {
		return nil, err
	}
	if rig.Rest != nil {
		return &rig, rev.checkRest(layout, rig)
	}
	rig.Rest = make(map[string]InochiRest, len(layout.drawings))
	styleByID := make(map[string]InochiPartStyle, len(rig.PartStyles))
	for _, st := range rig.PartStyles {
		styleByID[st.PartID] = st
	}
	pass := rasterPass{scale: 1}
	for _, d := range layout.drawings {
		if st, ok := styleByID[d.part.ID]; ok && st.CropPx != nil {
			c := *st.CropPx
			rect := image.Rect(c[0], c[1], c[2], c[3]).Intersect(image.Rect(0, 0, rev.Width, rev.Height))
			if rect.Empty() {
				return nil, motionError(d.part.ID, "explicit crop_px %v is outside canvas", c)
			}
			rig.Rest[d.part.ID] = rev.registration(d, rig, [4]int{rect.Min.X, rect.Min.Y, rect.Max.X, rect.Max.Y})
			continue
		}
		rgba, err := renderMotionTexture(ctx, rev, d, &pass, nil)
		if err != nil {
			return nil, err
		}
		b := alphaBounds(rgba)
		if b.Empty() {
			return nil, motionError(d.part.ID, "cannot register empty texture")
		}
		// Leave room for differences in edge coverage at higher raster scales.
		b = b.Inset(-1).Intersect(rgba.Bounds())
		rig.Rest[d.part.ID] = rev.registration(d, rig, [4]int{b.Min.X, b.Min.Y, b.Max.X, b.Max.Y})
	}
	return &rig, nil
}
