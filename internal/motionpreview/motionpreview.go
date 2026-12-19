// Package motionpreview builds the Inochi2D motion preview that a painting
// replay appends after its painting and exploded-layer frames. It is shared by
// the CLI, the MCP server and the desktop workbench so all three splice the
// preview into the same encoder with the same framing.
package motionpreview

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"strconv"
	"strings"
	"time"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/timeline"
)

// Options configures the Inochi2D motion preview.
type Options struct {
	// Model is a .inp or .dzpet file. Required.
	Model string
	// Take is an inochi timeline JSON (poses per frame). Empty renders the
	// neutral pose, which only makes sense together with Duration.
	Take string
	// Duration caps the preview length. Zero plays the take Loop times.
	Duration time.Duration
	// Loop repeats the take when Duration is zero.
	Loop int
	// Physics enables Inochi2D drivers. Off by default: a preview has to be
	// reproducible from the take alone, and drivers carry state across frames.
	Physics bool
	// Canvas, when non-zero, is the model-space rect (width x height, origin
	// at 0,0) that must fill the viewport. Empty uses the model's own bounds.
	// Either way the preview is clipped to that rect: it splices onto a
	// painting that shows the canvas and nothing else, so parts that swing or
	// scale past it must not bleed into the letterbox bars.
	CanvasW, CanvasH int
	// Blend is how many leading frames ease the pose in from the model's
	// default pose and crossfade from the last painting frame. Zero splices
	// straight into the take.
	Blend int
	// FPS must match the export's frame rate so the take plays at its own speed.
	FPS int
	// MatteRGB is the opaque background the preview is flattened over. Use
	// timeline.ParseMatteRGB to stay consistent with the painting frames.
	MatteRGB [3]uint8
}

// Build loads the model and take and returns the post segment that streams the
// preview into the same encoder as the painting replay.
func Build(ctx context.Context, o Options) (*timeline.PostSegment, error) {
	if o.Model == "" {
		return nil, errors.New("E_SCHEMA: motion preview needs a model (.inp or .dzpet)")
	}
	if o.FPS < 1 || o.FPS > 120 {
		return nil, fmt.Errorf("E_SCHEMA: motion preview fps must be in [1, 120], got %d", o.FPS)
	}
	if o.Duration < 0 {
		return nil, errors.New("E_SCHEMA: motion preview duration must be non-negative")
	}
	if o.Loop < 1 {
		o.Loop = 1
	}
	if o.CanvasW < 0 || o.CanvasH < 0 || (o.CanvasW == 0) != (o.CanvasH == 0) {
		return nil, errors.New("E_SCHEMA: motion preview canvas must be WxH with both dimensions positive")
	}
	if o.Blend < 0 {
		return nil, errors.New("E_SCHEMA: motion preview blend must be non-negative")
	}
	model, err := petpack.Load(o.Model)
	if err != nil {
		return nil, err
	}
	var poses []inochi.Pose
	if o.Take == "" {
		if o.Duration <= 0 {
			return nil, errors.New("E_SCHEMA: motion preview needs a take, or a duration for a neutral-pose preview")
		}
		poses = []inochi.Pose{{}}
	} else {
		take, err := inochi.ReadTimeline(o.Take)
		if err != nil {
			return nil, err
		}
		if poses, err = model.Poses(take); err != nil {
			return nil, err
		}
	}
	frames := len(poses) * o.Loop
	if o.Duration > 0 {
		frames = int(math.Round(o.Duration.Seconds() * float64(o.FPS)))
	}
	if frames < 1 {
		return nil, errors.New("E_SCHEMA: motion preview resolved to zero frames")
	}
	if o.Blend > frames {
		o.Blend = frames
	}
	neutral := make(inochi.Pose, len(model.Parameters))
	for _, p := range model.Parameters {
		neutral[model.Key(p)] = p.Defaults
	}

	var renderer *inochi.Renderer
	var frame inochi.Frame
	var dstW, dstH, offX, offY int
	return &timeline.PostSegment{
		Frames:     frames,
		Transition: o.Blend,
		Prepare: func(ctx context.Context, width, height int) error {
			r, err := inochi.Start(ctx, model)
			if err != nil {
				return err
			}
			renderer = r
			b := r.Bounds
			bw, bh := b[2]-b[0], b[3]-b[1]
			if bw <= 0 || bh <= 0 {
				return errors.New("E_SCHEMA: motion model has no visible bounds")
			}
			// Map the canvas rect, not the model bounds, onto the viewport: the
			// painting replay fits the canvas, so a model whose bounds are
			// tighter than its canvas would otherwise be scaled up and jump at
			// the splice point.
			cx0, cy0, cw, ch := b[0], b[1], bw, bh
			if o.CanvasW > 0 {
				cx0, cy0, cw, ch = 0, 0, float32(o.CanvasW), float32(o.CanvasH)
			}
			// Render only the canvas rect. Compositing a full-viewport render
			// would let any part that swings or scales past the canvas (a sea
			// layer breathing past x=0, say) bleed into the letterbox bars the
			// painting leaves empty; a standalone motion video hides the same
			// overflow behind its own frame edge.
			scale := min(float32(width)/cw, float32(height)/ch)
			rw := min(width, int(math.Round(float64(cw*scale))))
			rh := min(height, int(math.Round(float64(ch*scale))))
			if rw < 1 || rh < 1 {
				return errors.New("E_SCHEMA: motion canvas does not fit the viewport")
			}
			// Re-derive the scale from the rounded rect so the canvas lands
			// pixel-exact on its limiting axis instead of a fraction short.
			scale = min(float32(rw)/cw, float32(rh)/ch)
			frame = inochi.Frame{
				Width: rw, Height: rh, Zoom: 1, Fit: true,
				NoPhysics: !o.Physics, Delta: 1 / float32(o.FPS),
			}
			frame.Zoom = min(64, scale/min(float32(rw)/bw, float32(rh)/bh))
			frame.PanX = cx0 + cw/2 - (b[0]+b[2])/2
			frame.PanY = cy0 + ch/2 - (b[1]+b[3])/2
			dstW, dstH, offX, offY = width, height, (width-rw)/2, (height-rh)/2
			return nil
		},
		Render: func(ctx context.Context, i int, dst []byte) error {
			if renderer == nil {
				return errors.New("E_IO: motion preview renderer was not prepared")
			}
			f := frame
			f.Pose = poses[i%len(poses)]
			if i < o.Blend {
				f.Pose = lerpPose(neutral, f.Pose, float32(i+1)/float32(o.Blend+1))
			}
			f.Reset = i%len(poses) == 0
			img, err := renderer.Render(f)
			if err != nil {
				return err
			}
			compositePremulOverMatte(dst, dstW, dstH, img, offX, offY, o.MatteRGB)
			return nil
		},
		Close: func() {
			if renderer != nil {
				renderer.Close()
				renderer = nil
			}
		},
	}, nil
}

// ParseCanvasSpec parses a "WxH" model-space canvas size.
func ParseCanvasSpec(spec string) (int, int, error) {
	wStr, hStr, ok := strings.Cut(strings.ToLower(strings.TrimSpace(spec)), "x")
	if !ok {
		return 0, 0, fmt.Errorf("E_SCHEMA: motion canvas %q must be WxH", spec)
	}
	w, errW := strconv.Atoi(strings.TrimSpace(wStr))
	h, errH := strconv.Atoi(strings.TrimSpace(hStr))
	if errW != nil || errH != nil || w < 1 || h < 1 {
		return 0, 0, fmt.Errorf("E_SCHEMA: motion canvas %q must be WxH with positive dimensions", spec)
	}
	return w, h, nil
}

// BlendFrames converts a blend duration into a frame count at the given fps.
func BlendFrames(d time.Duration, fps int) int {
	if d <= 0 || fps < 1 {
		return 0
	}
	return int(math.Round(d.Seconds() * float64(fps)))
}

// lerpPose blends from towards to by t in [0, 1]. Keys missing from `to`
// keep their `from` value, so the result stays a complete pose.
func lerpPose(from, to inochi.Pose, t float32) inochi.Pose {
	out := make(inochi.Pose, len(from)+len(to))
	for k, v := range from {
		out[k] = v
	}
	for k, v := range to {
		a, ok := from[k]
		if !ok {
			out[k] = v
			continue
		}
		out[k] = inochi.Pair{a[0] + (v[0]-a[0])*t, a[1] + (v[1]-a[1])*t}
	}
	return out
}

// compositePremulOverMatte flattens a premultiplied RGBA frame (what the
// Inochi2D runtime dumps) over an opaque matte inside the canvas rect at
// (offX, offY) of a dstW x dstH buffer, in place. Everything outside the rect
// is painted matte, because the painting replay never shows anything there.
func compositePremulOverMatte(dst []byte, dstW, dstH int, src *image.RGBA, offX, offY int, matte [3]uint8) {
	if dstW < 1 || dstH < 1 || len(dst) < dstW*dstH*4 {
		return
	}
	for k := 0; k+3 < dstW*dstH*4; k += 4 {
		dst[k], dst[k+1], dst[k+2], dst[k+3] = matte[0], matte[1], matte[2], 255
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	x0, y0 := max(offX, 0), max(offY, 0)
	x1, y1 := min(offX+w, dstW), min(offY+h, dstH)
	for y := y0; y < y1; y++ {
		row := src.Pix[(y-offY)*src.Stride : (y-offY)*src.Stride+w*4]
		out := dst[(y*dstW+x0)*4 : (y*dstW+x1)*4]
		for x := x0; x < x1; x++ {
			s := (x - offX) * 4
			o := (x - x0) * 4
			inv := 255 - uint32(row[s+3])
			out[o] = uint8(uint32(row[s]) + (uint32(matte[0])*inv+127)/255)
			out[o+1] = uint8(uint32(row[s+1]) + (uint32(matte[1])*inv+127)/255)
			out[o+2] = uint8(uint32(row[s+2]) + (uint32(matte[2])*inv+127)/255)
			out[o+3] = 255
		}
	}
}
