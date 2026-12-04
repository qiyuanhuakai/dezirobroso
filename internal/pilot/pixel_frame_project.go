package pilot

import (
	"context"
	"fmt"
	"image"
	"image/color"
)

// FrameProject copies one original frame into ordinary editable pixel marks.
// The source animation and all its timing and layer metadata remain intact.
func (p *PixelAnimation) FrameProject(ctx context.Context, frame, cellSize int, title string) (Project, error) {
	if _, err := p.FrameRange(frame, frame); err != nil {
		return Project{}, err
	}
	if cellSize < 1 || cellSize > 64 || p.Size.X > maxPixelSceneSide || p.Size.Y > maxPixelSceneSide ||
		!supportedCanvas(p.Size.X*cellSize, p.Size.Y*cellSize) {
		return Project{}, fmt.Errorf("像素工程最多 %d × %d 格，格长须为 1–64，画布不得超过 4096 × 4096。", maxPixelSceneSide, maxPixelSceneSide)
	}
	if len(p.Layers) == 0 || len(p.Layers) > maxPixelSceneLayers {
		return Project{}, fmt.Errorf("像素工程须有 1–%d 个可见图层。", maxPixelSceneLayers)
	}
	order, cels, err := p.editableFrameCels(frame - 1)
	if err != nil {
		return Project{}, err
	}

	layers := make([]Layer, 0, len(order))
	names := make(map[string]bool, len(order))
	for i, index := range order {
		if err := ctx.Err(); err != nil {
			return Project{}, err
		}
		name := p.Layers[index]
		if !validTimelineName(name) || names[name] {
			return Project{}, fmt.Errorf("像素工程需要有效且互不重复的图层名。")
		}
		names[name] = true
		number := i + 1
		layer := Layer{ID: fmt.Sprintf("pixel-layer-%d", number), Name: name}
		if p.flatLayerLocks != nil {
			layer.Locked = p.flatLayerLocks[index]
		}
		if cel := cels[index]; cel != nil {
			marks, err := pixelFrameMarks(ctx, cel, name, number, cellSize)
			if err != nil {
				return Project{}, err
			}
			layer.Marks = marks
		}
		layers = append(layers, layer)
	}
	return projectFromPlan(Plan{
		Format: PlanFormat, Canvas: [2]int{p.Size.X * cellSize, p.Size.Y * cellSize},
		Brief:  Brief{Title: title, Prompt: pixelGridPrompt, PixelCellSize: cellSize, Anchors: map[string][2]int{}},
		Shapes: map[string]Shape{}, Layers: layers,
	})
}

func (p *PixelAnimation) editableFrameCels(frame int) ([]int, []*image.NRGBA, error) {
	cur := p.Frames[frame]
	order := make([]int, len(p.Layers))
	for i := range order {
		order[i] = i
	}
	if p.asepriteSource == nil {
		return order, cur.cels, nil
	}
	if p.flatLayerLocks == nil {
		return nil, nil, fmt.Errorf("请使用普通混合、完全不透明且不含可见组的图层。")
	}
	cels := make([]*image.NRGBA, len(p.Layers))
	for i, index := range cur.layerOrder {
		cels[index] = cur.cels[i]
	}
	// Occupied slots follow the selected frame's stacking order. Empty layers
	// remain available in their original slots.
	active := 0
	for i, cel := range cels {
		if cel != nil {
			order[i] = cur.layerOrder[active]
			active++
		}
	}
	return order, cels, nil
}

func pixelFrameMarks(ctx context.Context, cel *image.NRGBA, layer string, number, cellSize int) ([]Mark, error) {
	var marks []Mark
	for y := cel.Rect.Min.Y; y < cel.Rect.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for x := cel.Rect.Min.X; x < cel.Rect.Max.X; {
			rgba := cel.NRGBAAt(x, y)
			switch rgba.A {
			case 0:
				x++
				continue
			case 255:
			default:
				return nil, fmt.Errorf("图层 %q 的格子 (%d, %d) 有半透明像素，像素工程要求实色或全透明。", layer, x, y)
			}
			end := x + 1
			for end < cel.Rect.Max.X && cel.NRGBAAt(end, y) == rgba {
				end++
			}
			marks = append(marks, pixelFrameRun(number, x, y, end, cellSize, rgba))
			x = end
		}
	}
	return marks, nil
}

func pixelFrameRun(layer, x, y, end, cellSize int, rgba color.NRGBA) Mark {
	left, top, right, bottom := x*cellSize, y*cellSize, end*cellSize, (y+1)*cellSize
	return Mark{
		ID: fmt.Sprintf("pixel-%d-%d-%d", layer, x, y), Stage: Base, Color: fmt.Sprintf("#%02x%02x%02x", rgba.R, rgba.G, rgba.B),
		Path: fmt.Sprintf("M %d %d L %d %d L %d %d L %d %d Z", left, top, right, top, right, bottom, left, bottom),
	}
}
