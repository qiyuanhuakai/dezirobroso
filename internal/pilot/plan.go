package pilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
)

const PlanFormat = "dezirobroso-plan-p0b-v1"

type Plan struct {
	Format      string            `json:"format"`
	Canvas      [2]int                     `json:"canvas"`
	Brief       Brief                      `json:"brief"`
	Perspective *PerspectiveSpec           `json:"perspective,omitempty"`
	Shapes      map[string]Shape           `json:"shapes"`
	Groups      []LayerGroup      `json:"groups,omitempty"`
	Symbols     map[string]Symbol `json:"symbols,omitempty"`
	Layers      []Layer                    `json:"layers"`
	Rig         *InochiRig                 `json:"inochi_rig,omitempty"`
	RigPresets  map[string]InochiRigPreset `json:"rig_presets,omitempty"`
	MotionParts []MotionPart               `json:"motion_parts,omitempty"`
}

func (rev Revision) Plan() Plan {
	return Plan{Format: PlanFormat, Canvas: [2]int{rev.Width, rev.Height}, Brief: rev.Brief, Perspective: rev.Perspective.Clone(),
		Shapes: rev.Shapes, Groups: rev.Groups, Symbols: rev.Symbols, Layers: rev.Layers, Rig: rev.Rig, RigPresets: CloneInochiRigPresets(rev.RigPresets), MotionParts: rev.MotionParts}
}

// Compile validates and freezes a Plan into an accepted Project revision.
func (p Plan) Compile() (Project, error) {
	return projectFromPlan(p)
}

func ReadPlan(r io.Reader) (Project, error) {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	var plan Plan
	if err := decoder.Decode(&plan); err != nil {
		return Project{}, err
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return Project{}, errors.New("expected exactly one plan object")
	}
	return projectFromPlan(plan)
}

func projectFromPlan(plan Plan) (Project, error) {
	if plan.Format != PlanFormat || !supportedCanvas(plan.Canvas[0], plan.Canvas[1]) {
		return Project{}, errors.New("unsupported plan format or canvas")
	}
	shapes, err := normalizePrimitiveShapes(plan.Shapes)
	if err != nil {
		return Project{}, err
	}
	rev := Revision{ID: "r001", Width: plan.Canvas[0], Height: plan.Canvas[1], Profile: RenderProfile,
		Brief: plan.Brief, Perspective: plan.Perspective.Clone(), Shapes: shapes, Groups: plan.Groups, Symbols: plan.Symbols, Layers: plan.Layers, Rig: plan.Rig, RigPresets: CloneInochiRigPresets(plan.RigPresets), MotionParts: plan.MotionParts}
	if plan.Brief.PaintStudy != nil && rev.studyStage() != Lineart {
		return Project{}, errors.New("E_PAINT_STUDY: start with a lineart-only plan and add color to a saved revision")
	}
	if err := rev.freezeAll(); err != nil {
		return Project{}, err
	}
	if rev.Rig != nil {
		rig, err := rev.BindInochiRig(context.Background(), *rev.Rig)
		if err != nil {
			return Project{}, err
		}
		rev.Rig = rig
	}
	if err := rev.Validate(); err != nil {
		return Project{}, err
	}
	return Project{Format: Format, Current: rev.ID, Revisions: []Revision{rev}}, nil
}

func (rev Revision) Validate() error {
	if err := rev.checkFrozen(); err != nil {
		return err
	}
	if err := rev.validateBrief(); err != nil {
		return err
	}
	if err := rev.Perspective.Validate(); err != nil {
		return fmt.Errorf("perspective: %w", err)
	}
	for id, shape := range rev.Shapes {
		if id == "" {
			return errors.New("shape ID is required")
		}
		if shape.Primitive != nil {
			if err := shape.Primitive.Validate(); err != nil {
				return fmt.Errorf("shape %q: %w", id, err)
			}
		}
		if _, err := parsePath(shape.Path); err != nil {
			return fmt.Errorf("shape %q: %w", id, err)
		}
	}
	if err := rev.validatePaintStudy(); err != nil {
		return err
	}
	if err := rev.ValidateVariants(); err != nil {
		return err
	}
	if err := rev.ValidateRigPresets(); err != nil {
		return err
	}
	if rev.Rig != nil {
		return rev.validateRig()
	}
	if len(rev.MotionParts) != 0 {
		_, err := rev.resolveMotion()
		return err
	}
	return nil
}

func (rev Revision) validateBrief() error {
	if rev.Brief.Title == "" || rev.Brief.Prompt == "" {
		return errors.New("plan requires a title and brief")
	}
	if size := rev.Brief.PixelCellSize; size != 0 {
		if size < 1 || size > 64 || rev.Width%size != 0 || rev.Height%size != 0 ||
			rev.Width/size > maxPixelSceneSide || rev.Height/size > maxPixelSceneSide {
			return fmt.Errorf("E_PIXEL_GRID: canvas must contain at most %d by %d whole pixel cells", maxPixelSceneSide, maxPixelSceneSide)
		}
	}
	for _, guide := range rev.Brief.Guides {
		if _, err := parseContours(guide.Path, guide.Stroke > 0); err != nil {
			return fmt.Errorf("composition guide: %w", err)
		}
		if _, err := paintRGB(Operation{Stroke: guide.Stroke, Color: "#91a99e"}); err != nil {
			return fmt.Errorf("composition guide: %w", err)
		}
	}
	for id, anchor := range rev.Brief.Anchors {
		if id == "" || anchor[0] < 0 || anchor[0] >= rev.Width || anchor[1] < 0 || anchor[1] >= rev.Height {
			return fmt.Errorf("invalid composition anchor %q", id)
		}
	}
	if err := validatePalette(rev.Brief.Palette); err != nil {
		return err
	}
	if err := ValidateColorSpace(rev.Brief.ColorSpace); err != nil {
		return fmt.Errorf("brief color_space: %w", err)
	}
	return nil
}

func validatePaint(op Operation) error {
	if _, err := paintRGB(op); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Gradient.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := ValidateBlendMode(op.BlendMode); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := ValidateBlurRadius(op.BlurRadius); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Texture.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Mask.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.ColorAdjust.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := validateLayerEffects(op.Effects); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Text.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Image.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Symbol.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Smudge.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Pattern.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.StampImage.Validate(); err != nil {
		return fmt.Errorf("operation %q stamp_image: %w", op.ID, err)
	}
	if err := op.Speedlines.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Symmetry.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Warp.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.BrushTexture.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := op.Ribbon.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if op.RibbonFillPath != "" {
		if _, err := parsePath(op.RibbonFillPath); err != nil {
			return fmt.Errorf("operation %q ribbon_fill_path: %w", op.ID, err)
		}
	}
	if op.RibbonOutlinePath != "" {
		if _, err := parseContours(op.RibbonOutlinePath, true); err != nil {
			return fmt.Errorf("operation %q ribbon_outline_path: %w", op.ID, err)
		}
	}
	if err := op.ArtBrush.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	for _, subOp := range op.ArtBrushOps {
		if err := validatePaint(subOp); err != nil {
			return fmt.Errorf("operation %q art_brush op %q: %w", op.ID, subOp.ID, err)
		}
	}
	if err := op.PathBlend.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	for _, subOp := range op.BlendSteps {
		if err := validatePaint(subOp); err != nil {
			return fmt.Errorf("operation %q blend step %q: %w", op.ID, subOp.ID, err)
		}
	}
	if err := op.Bubble.Validate(); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if op.BubblePath != "" {
		if _, err := parsePath(op.BubblePath); err != nil {
			return fmt.Errorf("operation %q bubble_path: %w", op.ID, err)
		}
	}
	for i, sp := range op.TextSpans {
		if sp.Path != "" {
			if _, err := parsePath(sp.Path); err != nil {
				return fmt.Errorf("operation %q text_spans[%d]: %w", op.ID, i, err)
			}
		}
		if sp.Color != "" {
			if _, err := parseColor(sp.Color); err != nil {
				return fmt.Errorf("operation %q text_spans[%d] color: %w", op.ID, i, err)
			}
		}
	}
	for _, subOp := range op.SymbolOps {
		if err := validatePaint(subOp); err != nil {
			return fmt.Errorf("operation %q symbol op %q: %w", op.ID, subOp.ID, err)
		}
	}
	for _, subOp := range op.StampOps {
		if err := validatePaint(subOp); err != nil {
			return fmt.Errorf("operation %q stamp op %q: %w", op.ID, subOp.ID, err)
		}
	}
	for _, subOp := range op.PatternOps {
		if err := validatePaint(subOp); err != nil {
			return fmt.Errorf("operation %q pattern op %q: %w", op.ID, subOp.ID, err)
		}
	}
	if err := ValidateStrokeStyle(op.StrokeCap, op.StrokeJoin, op.StrokeDash); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if err := ValidateFillRule(op.FillRule); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	if _, err := parseContours(op.Path, op.Stroke > 0); err != nil {
		return fmt.Errorf("operation %q: %w", op.ID, err)
	}
	for i, span := range op.PressureSpans {
		if _, err := parsePath(span.Path); err != nil {
			return fmt.Errorf("operation %q pressure span %d: %w", op.ID, i, err)
		}
	}
	if op.ClipPath != "" {
		if _, err := parsePath(op.ClipPath); err != nil {
			return fmt.Errorf("operation %q clip: %w", op.ID, err)
		}
	}
	for _, path := range op.ClipPaths {
		if _, err := parsePath(path); err != nil {
			return fmt.Errorf("operation %q clip: %w", op.ID, err)
		}
	}
	for _, path := range op.OcclusionPaths {
		if _, err := parsePath(path); err != nil {
			return fmt.Errorf("operation %q occlusion: %w", op.ID, err)
		}
	}
	return nil
}

func normalizePrimitiveShapes(shapes map[string]Shape) (map[string]Shape, error) {
	if len(shapes) == 0 {
		return shapes, nil
	}
	var out map[string]Shape
	for id, shape := range shapes {
		if shape.Primitive == nil {
			continue
		}
		if err := shape.Primitive.Validate(); err != nil {
			return nil, fmt.Errorf("shape %q: %w", id, err)
		}
		if shape.Path == "" {
			compiled, err := shape.Primitive.CompilePath()
			if err != nil {
				return nil, fmt.Errorf("shape %q: %w", id, err)
			}
			if out == nil {
				out = maps.Clone(shapes)
			}
			shape.Path = compiled
			out[id] = shape
		}
	}
	if out != nil {
		return out, nil
	}
	return shapes, nil
}

// RebuildDrawing resolves the explicit source and mask references of a draft.
// It does not run a shape generator or modify the accepted revision.
func (rev Revision) RebuildDrawing(shapes map[string]Shape, layers []Layer) (Revision, error) {
	normalized, err := normalizePrimitiveShapes(shapes)
	if err != nil {
		return Revision{}, err
	}
	previous := make(map[string]Operation, len(rev.Frozen))
	for _, op := range rev.Frozen {
		previous[op.ID] = op
	}
	rev.Shapes, rev.Layers, rev.Frozen = normalized, layers, nil
	if err := rev.freezeFrom(previous); err != nil {
		return Revision{}, err
	}
	return rev, nil
}

func ValidatePath(path string) error {
	_, err := parsePath(path)
	return err
}

// ValidateStrokePath checks a path that may have open contours.
func ValidateStrokePath(path string) error {
	_, err := parseContours(path, true)
	return err
}
