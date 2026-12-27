package pilot

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

const (
	Width              = 512
	Height             = 560
	MaxCanvasDimension = 4096
	Format             = "dezirobroso-p0b-v1"
	RenderProfile      = "p0b-vector-v1+srgb-src-over-v1"
	FringeShape        = "fringe"
	FringeShadeShape   = "fringe-shade-guide"
	FringeGenerator    = "fringe.v1"
	FringeMinLength    = 16
	FringeMaxLength    = 72
)

func supportedCanvas(width, height int) bool {
	return width > 0 && height > 0 && width <= MaxCanvasDimension && height <= MaxCanvasDimension
}

type Stage string

const (
	Lineart Stage = "lineart"
	Base    Stage = "base"
	Shade   Stage = "shade"
)

type Brief struct {
	Title         string            `json:"title"`
	Prompt        string            `json:"prompt"`
	Anchors       map[string][2]int `json:"anchors"`
	Guides        []Guide           `json:"guides,omitempty"`
	PaintStudy    *PaintStudy       `json:"paint_study,omitempty"`
	PixelCellSize int               `json:"pixel_cell_size,omitempty"`
	Palette       map[string]string `json:"palette,omitempty"`
	ColorSpace    string            `json:"color_space,omitempty"`
}

type Guide struct {
	Path   string  `json:"path"`
	Stroke float32 `json:"stroke,omitempty"`
}

type Shape struct {
	Path      string          `json:"path"`
	Primitive *PrimitiveShape `json:"primitive,omitempty"`
	Rule      string          `json:"rule,omitempty"`
	Length    int             `json:"length,omitempty"`
}

func (s Shape) Equal(other Shape) bool {
	return s.Path == other.Path && s.Rule == other.Rule && s.Length == other.Length && s.Primitive.Equal(other.Primitive)
}

// Mark records the source used to freeze one independently identifiable operation.
type Mark struct {
	ID           string          `json:"id"`
	Stage        Stage           `json:"stage"`
	Source       string          `json:"source,omitempty"`
	Clip         string          `json:"clip,omitempty"`
	Clips        []string        `json:"clips,omitempty"`
	OccludedBy   []string        `json:"occluded_by,omitempty"`
	Path         string          `json:"path,omitempty"`
	OverridePath string          `json:"override_path,omitempty"`
	Color        string          `json:"color"`
	Gradient     *Gradient       `json:"gradient,omitempty"`
	Opacity      *uint16         `json:"opacity_q16,omitempty"`
	BlendMode    string          `json:"blend_mode,omitempty"`
	BlurRadius   float32         `json:"blur_radius_px,omitempty"`
	Texture      *TextureOverlay `json:"texture,omitempty"`
	Stroke       float32         `json:"stroke,omitempty"`
	StrokeCap    string          `json:"stroke_cap,omitempty"`
	StrokeJoin   string          `json:"stroke_join,omitempty"`
	StrokeDash   []float32       `json:"stroke_dash,omitempty"`
	FillRule     string          `json:"fill_rule,omitempty"`
	Pressure     *PressureStroke  `json:"pressure_stroke,omitempty"`
	Hatch        *Hatch           `json:"hatch,omitempty"`
	Dry          *DryBrush        `json:"dry_brush,omitempty"`
	Mask         *AlphaMask       `json:"mask,omitempty"`
	ColorAdjust  *ColorAdjust     `json:"color_adjust,omitempty"`
	Effects      []LayerEffect    `json:"effects,omitempty"`
	Symbol       *SymbolStamp     `json:"symbol,omitempty"`
	Text         *TextSpec        `json:"text,omitempty"`
	Image        *RasterImageSpec `json:"image,omitempty"`
	Smudge       *SmudgeBrush     `json:"smudge,omitempty"`
	Pattern      *PatternFill     `json:"pattern,omitempty"`
	Speedlines   *SpeedlinesSpec  `json:"speedlines,omitempty"`
	Symmetry     *SymmetrySpec    `json:"symmetry,omitempty"`
	Warp         *WarpSpec        `json:"warp,omitempty"`
	Ribbon       *RibbonBrush     `json:"ribbon,omitempty"`
	ArtBrush     *ArtBrushSpec    `json:"art_brush,omitempty"`
	PathBlend    *PathBlendSpec   `json:"path_blend,omitempty"`
	Bubble       *SpeechBubbleSpec `json:"speech_bubble,omitempty"`
}

func (m Mark) DependsOnFringe() bool {
	return m.UsesShape(FringeShape) || m.UsesShape(FringeShadeShape)
}

func (m Mark) UsesShape(id string) bool {
	maskUses := m.Mask != nil && m.Mask.Kind == MaskShape && m.Mask.Shape == id
	textUses := m.Text != nil && m.Text.FollowShape == id
	blendUses := m.PathBlend != nil && (m.PathBlend.ShapeA == id || m.PathBlend.ShapeB == id)
	return id != "" && (m.Source == id || m.Clip == id || slices.Contains(m.Clips, id) || slices.Contains(m.OccludedBy, id) || maskUses || textUses || blendUses)
}

func (m Mark) ShapeInputs() []string {
	inputs := make([]string, 0, 6+len(m.Clips)+len(m.OccludedBy))
	inputs = append(inputs, m.Source, m.Clip)
	inputs = append(inputs, m.Clips...)
	inputs = append(inputs, m.OccludedBy...)
	if m.Mask != nil && m.Mask.Kind == MaskShape && m.Mask.Shape != "" {
		inputs = append(inputs, m.Mask.Shape)
	}
	if m.Text != nil && m.Text.FollowShape != "" {
		inputs = append(inputs, m.Text.FollowShape)
	}
	if m.PathBlend != nil {
		if m.PathBlend.ShapeA != "" {
			inputs = append(inputs, m.PathBlend.ShapeA)
		}
		if m.PathBlend.ShapeB != "" {
			inputs = append(inputs, m.PathBlend.ShapeB)
		}
	}
	return inputs
}

func (m Mark) HasUniformStroke() bool {
	return m.Stroke > 0 && m.Pressure == nil && m.Hatch == nil && m.Dry == nil && m.Symbol == nil && m.Image == nil && m.Smudge == nil &&
		m.Ribbon == nil && m.ArtBrush == nil && m.PathBlend == nil && m.Bubble == nil
}

type Layer struct {
	// Alternate art is editable and riggable, but hidden in the default composite.
	Alternate     bool   `json:"alternate,omitempty"`
	Hidden        bool   `json:"hidden,omitempty"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	ReferenceOnly bool   `json:"reference_only,omitempty"`
	Locked        bool   `json:"locked,omitempty"`
	// VariantGroup and VariantName declare mutually exclusive pose/sprite-swap options
	// (e.g. variant_group="left-hand", variant_name="default" | "wave" | "heart").
	VariantGroup string          `json:"variant_group,omitempty"`
	VariantName  string          `json:"variant_name,omitempty"`
	BlendMode    string          `json:"blend_mode,omitempty"`
	Opacity      *uint16         `json:"opacity_q16,omitempty"`
	BlurRadius   float32         `json:"blur_radius_px,omitempty"`
	ClipToBelow  bool            `json:"clip_to_below,omitempty"`
	Texture      *TextureOverlay `json:"texture,omitempty"`
	Group        string          `json:"group,omitempty"`
	ColorSpace   string          `json:"color_space,omitempty"`
	ColorAdjust  *ColorAdjust     `json:"color_adjust,omitempty"`
	Effects      []LayerEffect    `json:"effects,omitempty"`
	Mask         *AlphaMask       `json:"mask,omitempty"`
	LineartTint  *LineartTintSpec `json:"lineart_tint,omitempty"`
	Symmetry     *SymmetrySpec    `json:"symmetry,omitempty"`
	Warp         *WarpSpec        `json:"warp,omitempty"`
	Marks        []Mark           `json:"marks"`
}

func (l Layer) opacity() uint16 {
	if l.Opacity == nil {
		return 65535
	}
	return *l.Opacity
}

func (l Layer) hasEraseMark() bool {
	for _, m := range l.Marks {
		if m.BlendMode == BlendErase {
			return true
		}
	}
	return false
}

func (l Layer) hasSmudgeMark() bool {
	for _, m := range l.Marks {
		if m.Smudge != nil {
			return true
		}
	}
	return false
}

func (l Layer) needsUnderneath() bool {
	if !l.LineartTint.IsZero() || effectsNeedUnderneath(l.Effects) {
		return true
	}
	for _, m := range l.Marks {
		if effectsNeedUnderneath(m.Effects) {
			return true
		}
	}
	return false
}

func (l Layer) needsOffscreen() bool {
	return !isNormalBlend(l.BlendMode) || l.opacity() < 65535 || l.BlurRadius > 0 || l.ClipToBelow ||
		(l.Texture != nil && l.Texture.Strength > 0) || l.hasEraseMark() ||
		!l.ColorAdjust.IsZero() || len(l.Effects) > 0 || l.Mask != nil ||
		!l.LineartTint.IsZero() || l.Symmetry != nil || l.Warp != nil
}

type Operation struct {
	ID              string          `json:"id"`
	Stage           Stage           `json:"stage"`
	Path            string          `json:"path"`
	ClipPath        string          `json:"clip_path,omitempty"`
	ClipPaths       []string        `json:"clip_paths,omitempty"`
	OcclusionPaths  []string        `json:"occlusion_paths,omitempty"`
	Color           string          `json:"color"`
	Gradient        *Gradient       `json:"gradient,omitempty"`
	Opacity         *uint16         `json:"opacity_q16,omitempty"`
	BlendMode       string          `json:"blend_mode,omitempty"`
	BlurRadius      float32         `json:"blur_radius_px,omitempty"`
	Texture         *TextureOverlay `json:"texture,omitempty"`
	Stroke          float32         `json:"stroke,omitempty"`
	StrokeCap       string          `json:"stroke_cap,omitempty"`
	StrokeJoin      string          `json:"stroke_join,omitempty"`
	StrokeDash      []float32       `json:"stroke_dash,omitempty"`
	FillRule        string          `json:"fill_rule,omitempty"`
	PressureBinding   string             `json:"pressure_binding,omitempty"`
	PressureSpans     []PressureSpan     `json:"pressure_spans,omitempty"`
	BrushTexture      *BrushTextureSpec  `json:"brush_texture,omitempty"`
	HatchBinding      string             `json:"hatch_binding,omitempty"`
	HatchSlots        []int              `json:"hatch_slots,omitempty"`
	DryBinding        string             `json:"dry_binding,omitempty"`
	DryGrains         []DryGrain         `json:"dry_grains,omitempty"`
	Mask              *AlphaMask         `json:"mask,omitempty"`
	ColorAdjust       *ColorAdjust       `json:"color_adjust,omitempty"`
	Effects           []LayerEffect      `json:"effects,omitempty"`
	Symbol            *SymbolStamp       `json:"symbol,omitempty"`
	SymbolOps         []Operation        `json:"symbol_ops,omitempty"`
	Text              *TextSpec          `json:"text,omitempty"`
	TextSpans         []CompiledTextSpan `json:"text_spans,omitempty"`
	Image             *RasterImageSpec   `json:"image,omitempty"`
	Smudge            *SmudgeBrush       `json:"smudge,omitempty"`
	Pattern           *PatternFill       `json:"pattern,omitempty"`
	PatternOps        []Operation        `json:"pattern_ops,omitempty"`
	StampOps          []Operation        `json:"stamp_ops,omitempty"`
	StampImage        *RasterImageSpec   `json:"stamp_image,omitempty"`
	Speedlines        *SpeedlinesSpec    `json:"speedlines,omitempty"`
	Symmetry          *SymmetrySpec      `json:"symmetry,omitempty"`
	Warp              *WarpSpec          `json:"warp,omitempty"`
	Ribbon            *RibbonBrush       `json:"ribbon,omitempty"`
	RibbonFillPath    string             `json:"ribbon_fill_path,omitempty"`
	RibbonOutlinePath string             `json:"ribbon_outline_path,omitempty"`
	ArtBrush          *ArtBrushSpec      `json:"art_brush,omitempty"`
	ArtBrushOps       []Operation        `json:"art_brush_ops,omitempty"`
	PathBlend         *PathBlendSpec     `json:"path_blend,omitempty"`
	BlendSteps        []Operation        `json:"blend_steps,omitempty"`
	Bubble            *SpeechBubbleSpec  `json:"speech_bubble,omitempty"`
	BubblePath        string             `json:"bubble_path,omitempty"`
}

func (op Operation) Equal(other Operation) bool {
	return op.ID == other.ID && op.Stage == other.Stage && op.Path == other.Path &&
		op.ClipPath == other.ClipPath && slices.Equal(op.ClipPaths, other.ClipPaths) &&
		slices.Equal(op.OcclusionPaths, other.OcclusionPaths) &&
		op.Color == other.Color && op.Gradient.Equal(other.Gradient) &&
		op.opacity() == other.opacity() && op.BlendMode == other.BlendMode &&
		op.BlurRadius == other.BlurRadius && op.Texture.Equal(other.Texture) &&
		op.Stroke == other.Stroke && op.StrokeCap == other.StrokeCap &&
		op.StrokeJoin == other.StrokeJoin && slices.Equal(op.StrokeDash, other.StrokeDash) &&
		op.FillRule == other.FillRule &&
		op.PressureBinding == other.PressureBinding && slices.Equal(op.PressureSpans, other.PressureSpans) &&
		op.BrushTexture.Equal(other.BrushTexture) &&
		op.HatchBinding == other.HatchBinding &&
		slices.Equal(op.HatchSlots, other.HatchSlots) && op.DryBinding == other.DryBinding &&
		slices.Equal(op.DryGrains, other.DryGrains) &&
		op.Mask.Equal(other.Mask) && op.ColorAdjust.Equal(other.ColorAdjust) &&
		LayerEffectsEqual(op.Effects, other.Effects) && op.Symbol.Equal(other.Symbol) &&
		slices.EqualFunc(op.SymbolOps, other.SymbolOps, func(a, b Operation) bool { return a.Equal(b) }) &&
		op.Text.Equal(other.Text) && slices.Equal(op.TextSpans, other.TextSpans) &&
		op.Image.Equal(other.Image) &&
		op.Smudge.Equal(other.Smudge) && op.Pattern.Equal(other.Pattern) &&
		slices.EqualFunc(op.PatternOps, other.PatternOps, func(a, b Operation) bool { return a.Equal(b) }) &&
		slices.EqualFunc(op.StampOps, other.StampOps, func(a, b Operation) bool { return a.Equal(b) }) &&
		op.StampImage.Equal(other.StampImage) && op.Speedlines.Equal(other.Speedlines) &&
		op.Symmetry.Equal(other.Symmetry) && op.Warp.Equal(other.Warp) &&
		op.Ribbon.Equal(other.Ribbon) && op.RibbonFillPath == other.RibbonFillPath &&
		op.RibbonOutlinePath == other.RibbonOutlinePath &&
		op.ArtBrush.Equal(other.ArtBrush) &&
		slices.EqualFunc(op.ArtBrushOps, other.ArtBrushOps, func(a, b Operation) bool { return a.Equal(b) }) &&
		op.PathBlend.Equal(other.PathBlend) &&
		slices.EqualFunc(op.BlendSteps, other.BlendSteps, func(a, b Operation) bool { return a.Equal(b) }) &&
		op.Bubble.Equal(other.Bubble) && op.BubblePath == other.BubblePath
}

func (op Operation) opacity() uint16 {
	if op.Opacity == nil {
		return 65535
	}
	return *op.Opacity
}

type Edit struct {
	Request            string   `json:"request"`
	Shape              string   `json:"shape,omitempty"`
	OldLength          int      `json:"old_length,omitempty"`
	NewLength          int      `json:"new_length,omitempty"`
	Recomputed         []string `json:"recomputed"`
	PathIDs            []string `json:"path_ids,omitempty"`
	AddedLayers        []string `json:"added_layers,omitempty"`
	RemovedLayers      []string `json:"removed_layers,omitempty"`
	StrokeIDs          []string `json:"stroke_ids,omitempty"`
	HatchIDs           []string `json:"hatch_ids,omitempty"`
	DryIDs             []string `json:"dry_ids,omitempty"`
	MotionPartIDs      []string `json:"motion_part_ids,omitempty"`
	RigChanged         bool     `json:"rig_changed,omitempty"`
	MotionOrderChanged bool     `json:"motion_order_changed,omitempty"`
}

type Revision struct {
	ID          string            `json:"id"`
	Parent      string            `json:"parent,omitempty"`
	Width       int               `json:"width"`
	Height      int               `json:"height"`
	Profile     string                     `json:"render_profile"`
	Brief       Brief                      `json:"brief"`
	Perspective *PerspectiveSpec           `json:"perspective,omitempty"`
	Shapes      map[string]Shape           `json:"shapes"`
	Groups      []LayerGroup      `json:"groups,omitempty"`
	Symbols     map[string]Symbol `json:"symbols,omitempty"`
	Layers      []Layer                    `json:"layers"`
	Rig         *InochiRig                 `json:"inochi_rig,omitempty"`
	RigPresets  map[string]InochiRigPreset `json:"rig_presets,omitempty"`
	MotionParts []MotionPart               `json:"motion_parts,omitempty"`
	Frozen      []Operation       `json:"frozen"`
	Edit        *Edit             `json:"edit,omitempty"`
}

type Project struct {
	Format    string     `json:"format"`
	Current   string     `json:"current"`
	Revisions []Revision `json:"revisions"`
}

func (rev Revision) Status() (string, string) {
	if err := rev.Validate(); err != nil {
		return "stale", err.Error()
	}
	return "accepted", ""
}

func New() Project {
	rev := portrait()
	if err := rev.freezeAll(); err != nil {
		panic(err) // Invalid built-in development geometry.
	}
	return Project{Format: Format, Current: rev.ID, Revisions: []Revision{rev}}
}

func (rev *Revision) freezeAll() error {
	return rev.freezeFrom(nil)
}

// FreezeAll compiles every mark in rev into its deterministic frozen Operation list.
func (rev *Revision) FreezeAll() error {
	return rev.freezeAll()
}

func (rev *Revision) freezeFrom(previous map[string]Operation) error {
	if len(rev.Groups) > 0 {
		resolvedGroups, err := resolveLayerGroups(rev.Groups, rev.Shapes, rev.Brief.Palette)
		if err != nil {
			return err
		}
		rev.Groups = resolvedGroups
	}
	if len(rev.Symbols) > 0 {
		if err := validateSymbols(rev.Symbols); err != nil {
			return err
		}
	}
	var layersCopy []Layer
	for i, layer := range rev.Layers {
		changed := false
		if layer.ColorAdjust != nil {
			resolvedAdj, err := layer.ColorAdjust.ResolvePalette(rev.Brief.Palette)
			if err != nil {
				return fmt.Errorf("layer %q: %w", layer.ID, err)
			}
			if !resolvedAdj.Equal(layer.ColorAdjust) {
				layer.ColorAdjust = resolvedAdj
				changed = true
			}
		}
		if len(layer.Effects) > 0 {
			resolved, err := ResolveLayerEffects(layer.Effects, rev.Brief.Palette)
			if err != nil {
				return fmt.Errorf("layer %q: %w", layer.ID, err)
			}
			if !LayerEffectsEqual(resolved, layer.Effects) {
				layer.Effects = resolved
				changed = true
			}
		}
		if layer.Mask != nil {
			resolvedMask, err := resolveAlphaMask(layer.Mask, rev.Shapes)
			if err != nil {
				return fmt.Errorf("layer %q: %w", layer.ID, err)
			}
			if !resolvedMask.Equal(layer.Mask) {
				layer.Mask = resolvedMask
				changed = true
			}
		}
		if changed {
			if layersCopy == nil {
				layersCopy = slices.Clone(rev.Layers)
			}
			layersCopy[i] = layer
		}
	}
	if layersCopy != nil {
		rev.Layers = layersCopy
	}
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			op, err := compileOperation(*rev, mark, previous[mark.ID])
			if err != nil {
				return err
			}
			rev.Frozen = append(rev.Frozen, op)
		}
	}
	return nil
}

func (p Project) Find(id string) (Revision, error) {
	if p.Format != Format {
		return Revision{}, fmt.Errorf("unsupported project format %q", p.Format)
	}
	if id == "" {
		id = p.Current
	}
	for _, rev := range p.Revisions {
		if rev.ID == id {
			return rev, nil
		}
	}
	return Revision{}, fmt.Errorf("revision %q not found", id)
}

func (p *Project) SetFringe(length int) error {
	if length < FringeMinLength || length > FringeMaxLength {
		return fmt.Errorf("fringe length must be in [%d, %d] pixels", FringeMinLength, FringeMaxLength)
	}
	old, err := p.Find("")
	if err != nil {
		return err
	}
	if err := old.checkFrozen(); err != nil {
		return err
	}
	shape, ok := old.Shapes[FringeShape]
	if !ok || shape.Rule != FringeGenerator {
		return errors.New("fringe.v1 construction unavailable")
	}
	if shape.Length == length {
		return nil
	}
	next := p.next(old, Edit{Request: "set fringe length", Shape: FringeShape, OldLength: shape.Length, NewLength: length})
	next.Shapes = maps.Clone(old.Shapes)
	next.Shapes[FringeShape] = makeFringe(length)
	next.Shapes[FringeShadeShape] = makeFringeShade(length)
	idx := 0
	for _, layer := range next.Layers {
		for _, mark := range layer.Marks {
			if mark.DependsOnFringe() {
				if mark.OverridePath != "" {
					return fmt.Errorf("E_OVERRIDE_CONFLICT: %s retains a manual path on revision %s", mark.ID, old.ID)
				}
				if err := next.updateOperation(idx, mark); err != nil {
					return err
				}
			}
			idx++
		}
	}
	p.accept(next)
	return nil
}

// HasFringeBinding checks that the versioned generator owns the saved cage and
// shade guide. Frozen data can still replay when the binding is unavailable.
func (rev Revision) HasFringeBinding() bool {
	shape := rev.Shapes[FringeShape]
	return shape.Length >= FringeMinLength && shape.Length <= FringeMaxLength &&
		shape.Equal(makeFringe(shape.Length)) && rev.Shapes[FringeShadeShape].Equal(makeFringeShade(shape.Length))
}

func (rev Revision) StretchFringeGeometry(length int) (Shape, Shape, error) {
	if !rev.HasFringeBinding() {
		return Shape{}, Shape{}, errors.New("E_UNSUPPORTED_GENERATOR: saved fringe cage and shade guide do not match fringe.v1")
	}
	if length < FringeMinLength || length > FringeMaxLength {
		return Shape{}, Shape{}, errors.New("E_PARAMETER_RANGE: fringe length is out of range")
	}
	return makeFringe(length), makeFringeShade(length), nil
}

func IsFreeformShape(shapes map[string]Shape, id string) bool {
	shape, ok := shapes[id]
	return ok && shape.Rule == "" && (id != FringeShadeShape || shapes[FringeShape].Rule == "")
}

func (rev Revision) ShapeWriteIDs() map[string][]string {
	targets := make(map[string][]string)
	for id := range rev.Shapes {
		if IsFreeformShape(rev.Shapes, id) {
			targets[id] = []string{id}
		}
	}
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			for _, id := range mark.ShapeInputs() {
				if writes, ok := targets[id]; ok && !slices.Contains(writes, mark.ID) {
					targets[id] = append(writes, mark.ID)
				}
			}
		}
	}
	return targets
}

func (rev Revision) FringeWriteIDs() []string {
	ids := []string{FringeShape, FringeShadeShape}
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			if mark.DependsOnFringe() && !slices.Contains(ids, mark.ID) {
				ids = append(ids, mark.ID)
			}
		}
	}
	return ids
}

func (p Project) next(old Revision, edit Edit) Revision {
	next := old
	next.ID = fmt.Sprintf("r%03d", len(p.Revisions)+1)
	next.Parent = old.ID
	next.Frozen = slices.Clone(old.Frozen)
	next.Edit = &edit
	return next
}

func (p *Project) accept(rev Revision) {
	p.Revisions = append(p.Revisions, rev)
	p.Current = rev.ID
}

func (rev *Revision) updateOperation(index int, mark Mark) error {
	op, err := compileOperation(*rev, mark, rev.Frozen[index])
	if err != nil {
		return err
	}
	rev.Frozen[index] = op
	rev.Edit.Recomputed = append(rev.Edit.Recomputed, op.ID)
	return nil
}

func resolve(rev Revision, mark Mark) (Operation, error) {
	return compileOperation(rev, mark, Operation{})
}

func compileSymbolMarks(rev Revision, symID string, priorOps []Operation) ([]Operation, error) {
	sym, ok := rev.Symbols[symID]
	if !ok {
		return nil, fmt.Errorf("references unknown symbol %q", symID)
	}
	priorByID := make(map[string]Operation, len(priorOps))
	for _, sop := range priorOps {
		priorByID[sop.ID] = sop
	}
	out := make([]Operation, 0, len(sym.Marks))
	for _, sm := range sym.Marks {
		if sm.Symbol != nil || sm.ArtBrush != nil || (sm.Dry != nil && sm.Dry.StampSymbol != "") || (sm.Pattern != nil && sm.Pattern.Kind == PatternSymbol) {
			return nil, fmt.Errorf("symbol %q mark %q: nested symbols are not supported", symID, sm.ID)
		}
		compiled, err := compileOperation(rev, sm, priorByID[sm.ID])
		if err != nil {
			return nil, fmt.Errorf("symbol %q mark %q: %w", symID, sm.ID, err)
		}
		out = append(out, compiled)
	}
	return out, nil
}

func bindSymbolMarks(rev Revision, symID string, frozenOps []Operation) ([]Operation, error) {
	sym, ok := rev.Symbols[symID]
	if !ok {
		return nil, fmt.Errorf("references unknown symbol %q", symID)
	}
	if len(frozenOps) != len(sym.Marks) {
		return nil, fmt.Errorf("symbol %q has %d frozen ops, want %d", symID, len(frozenOps), len(sym.Marks))
	}
	boundOps := make([]Operation, len(sym.Marks))
	for i, sm := range sym.Marks {
		if sm.Symbol != nil || sm.ArtBrush != nil || (sm.Dry != nil && sm.Dry.StampSymbol != "") || (sm.Pattern != nil && sm.Pattern.Kind == PatternSymbol) {
			return nil, fmt.Errorf("symbol %q mark %q: nested symbols are not supported", symID, sm.ID)
		}
		bop, err := bindOperation(rev, sm, frozenOps[i])
		if err != nil {
			return nil, fmt.Errorf("symbol %q mark %q: %w", symID, sm.ID, err)
		}
		boundOps[i] = bop
	}
	return boundOps, nil
}

func compileOperation(rev Revision, mark Mark, prior Operation) (Operation, error) {
	var patternOps []Operation
	if mark.Pattern != nil && mark.Pattern.Kind == PatternSymbol {
		var err error
		patternOps, err = compileSymbolMarks(rev, mark.Pattern.SymbolID, prior.PatternOps)
		if err != nil {
			return Operation{}, fmt.Errorf("pattern operation %q: %w", mark.ID, err)
		}
	}
	if mark.Symbol != nil && mark.OverridePath == "" {
		symbolOps, err := compileSymbolMarks(rev, mark.Symbol.SymbolID, prior.SymbolOps)
		if err != nil {
			return Operation{}, fmt.Errorf("symbol operation %q: %w", mark.ID, err)
		}
		return bindOperation(rev, mark, Operation{SymbolOps: symbolOps, PatternOps: patternOps})
	}
	if (mark.Pressure == nil && mark.Hatch == nil && mark.Dry == nil) || mark.OverridePath != "" {
		return bindOperation(rev, mark, Operation{PatternOps: patternOps})
	}
	var stampOps []Operation
	if mark.Dry != nil && mark.Dry.StampSymbol != "" {
		var err error
		stampOps, err = compileSymbolMarks(rev, mark.Dry.StampSymbol, prior.StampOps)
		if err != nil {
			return Operation{}, fmt.Errorf("dry stamp operation %q: %w", mark.ID, err)
		}
	}
	if prior.ID == mark.ID && ((mark.Pressure != nil && prior.PressureBinding != "") ||
		(mark.Hatch != nil && prior.HatchBinding != "") || (mark.Dry != nil && prior.DryBinding != "")) {
		cand := prior
		cand.PatternOps = patternOps
		if mark.Dry != nil && mark.Dry.StampSymbol != "" {
			cand.StampOps = stampOps
		}
		draft, err := bindOperation(rev, mark, cand)
		if err != nil {
			return Operation{}, err
		}
		if draft.PressureBinding == prior.PressureBinding && draft.HatchBinding == prior.HatchBinding && draft.DryBinding == prior.DryBinding {
			return draft, nil
		}
	}
	if mark.Hatch != nil {
		path, slots, err := mark.Hatch.outlineForClip(rev.Shapes[mark.Clip].Path)
		if err != nil {
			return Operation{}, fmt.Errorf("hatch operation %q: %w", mark.ID, err)
		}
		return bindOperation(rev, mark, Operation{Path: path, HatchSlots: slots, PatternOps: patternOps})
	}
	if mark.Dry != nil {
		grains, err := mark.Dry.freeze(mark.ID)
		if err != nil {
			return Operation{}, fmt.Errorf("dry operation %q: %w", mark.ID, err)
		}
		return bindOperation(rev, mark, Operation{DryGrains: grains, StampOps: stampOps, PatternOps: patternOps})
	}
	alongStroke := mark.Gradient != nil && mark.Gradient.AlongStroke
	path, spans, err := mark.Pressure.outlineWithOptions(alongStroke)
	if err != nil {
		return Operation{}, fmt.Errorf("pressure operation %q: %w", mark.ID, err)
	}
	return bindOperation(rev, mark, Operation{Path: path, PressureSpans: spans, PatternOps: patternOps})
}

// bindOperation checks explicit inputs without executing a generator.
func bindOperation(rev Revision, mark Mark, frozen Operation) (Operation, error) {
	resolvedColor, err := resolvePaletteColor(rev.Brief.Palette, mark.Color)
	if err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	resolvedGrad, err := mark.Gradient.ResolvePalette(rev.Brief.Palette)
	if err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	resolvedPat, err := mark.Pattern.ResolvePalette(rev.Brief.Palette)
	if err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	if err := resolvedPat.Validate(); err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	resolvedEffects, err := ResolveLayerEffects(mark.Effects, rev.Brief.Palette)
	if err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	resolvedMask, err := resolveAlphaMask(mark.Mask, rev.Shapes)
	if err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	resolvedAdj, err := mark.ColorAdjust.ResolvePalette(rev.Brief.Palette)
	if err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	if err := resolvedAdj.Validate(); err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	if err := mark.Symmetry.Validate(); err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	if err := mark.Warp.Validate(); err != nil {
		return Operation{}, fmt.Errorf("operation %q: %w", mark.ID, err)
	}
	op := Operation{
		ID:          mark.ID,
		Stage:       mark.Stage,
		Path:        mark.Path,
		Color:       resolvedColor,
		Gradient:    resolvedGrad,
		Pattern:     resolvedPat,
		Opacity:     mark.Opacity,
		BlendMode:   mark.BlendMode,
		BlurRadius:  mark.BlurRadius,
		Texture:     mark.Texture.Clone(),
		Stroke:      mark.Stroke,
		StrokeCap:   mark.StrokeCap,
		StrokeJoin:  mark.StrokeJoin,
		StrokeDash:  slices.Clone(mark.StrokeDash),
		FillRule:    mark.FillRule,
		Mask:        resolvedMask,
		ColorAdjust: resolvedAdj,
		Effects:     resolvedEffects,
		Symmetry:    mark.Symmetry.Clone(),
		Warp:        mark.Warp.Clone(),
	}
	if resolvedPat != nil && resolvedPat.Kind == PatternSymbol {
		boundPatOps, err := bindSymbolMarks(rev, resolvedPat.SymbolID, frozen.PatternOps)
		if err != nil {
			return Operation{}, fmt.Errorf("pattern operation %q: %w", mark.ID, err)
		}
		op.PatternOps = boundPatOps
	}
	if mark.Source != "" {
		op.Path = rev.Shapes[mark.Source].Path
		if op.Path == "" {
			return Operation{}, fmt.Errorf("operation %q has no source shape %q", mark.ID, mark.Source)
		}
	}
	if mark.Text != nil {
		if mark.Path != "" || mark.Source != "" || mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil || mark.Symbol != nil || mark.Image != nil || mark.Smudge != nil || mark.Speedlines != nil || mark.Ribbon != nil || mark.ArtBrush != nil || mark.PathBlend != nil {
			return Operation{}, fmt.Errorf("text operation %q cannot also declare another geometry source", mark.ID)
		}
		textSpec, err := mark.Text.ResolvePalette(rev.Brief.Palette)
		if err != nil {
			return Operation{}, fmt.Errorf("text operation %q: %w", mark.ID, err)
		}
		if textSpec.FollowShape != "" {
			if textSpec.FollowPath != "" {
				return Operation{}, fmt.Errorf("text operation %q cannot specify both follow_shape and follow_path", mark.ID)
			}
			shape, ok := rev.Shapes[textSpec.FollowShape]
			if !ok || shape.Path == "" {
				return Operation{}, fmt.Errorf("text operation %q references missing follow_shape %q", mark.ID, textSpec.FollowShape)
			}
			textSpec.FollowPath = shape.Path
		}
		if err := textSpec.Validate(); err != nil {
			return Operation{}, fmt.Errorf("text operation %q: %w", mark.ID, err)
		}
		op.Text = textSpec
		if mark.OverridePath == "" {
			compiled, err := textSpec.CompilePath()
			if err != nil {
				return Operation{}, fmt.Errorf("text operation %q: %w", mark.ID, err)
			}
			op.Path = compiled
			if len(textSpec.Spans) > 0 {
				spans, err := textSpec.CompileSpans()
				if err != nil {
					return Operation{}, fmt.Errorf("text operation %q: %w", mark.ID, err)
				}
				op.TextSpans = spans
			}
		}
	}
	if mark.Bubble != nil {
		if mark.Path != "" || mark.Source != "" || mark.Stroke != 0 || mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil || mark.Symbol != nil || mark.Image != nil || mark.Smudge != nil || mark.Speedlines != nil || mark.Ribbon != nil || mark.ArtBrush != nil || mark.PathBlend != nil {
			return Operation{}, fmt.Errorf("speech bubble operation %q cannot also declare another geometry source (except text)", mark.ID)
		}
		resolvedBubble, err := mark.Bubble.ResolvePalette(rev.Brief.Palette)
		if err != nil {
			return Operation{}, fmt.Errorf("speech bubble operation %q: %w", mark.ID, err)
		}
		if err := resolvedBubble.Validate(); err != nil {
			return Operation{}, fmt.Errorf("speech bubble operation %q: %w", mark.ID, err)
		}
		op.Bubble = resolvedBubble
		if mark.OverridePath == "" {
			var autoBounds *BoundsInfo
			if (resolvedBubble.Width == 0 || resolvedBubble.Height == 0) && mark.Text != nil && op.Path != "" {
				tb, err := PathBounds(op.Path)
				if err != nil {
					return Operation{}, fmt.Errorf("speech bubble operation %q text bounds: %w", mark.ID, err)
				}
				autoBounds = &tb
			}
			bubblePath, err := resolvedBubble.CompilePath(autoBounds)
			if err != nil {
				return Operation{}, fmt.Errorf("speech bubble operation %q: %w", mark.ID, err)
			}
			op.BubblePath = bubblePath
			if mark.Text == nil {
				op.Path = bubblePath
			}
		}
	}
	if mark.Ribbon != nil {
		if mark.Path != "" || mark.Source != "" || mark.Stroke != 0 || mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil || mark.Symbol != nil || mark.Text != nil || mark.Image != nil || mark.Smudge != nil || mark.Speedlines != nil || mark.ArtBrush != nil || mark.PathBlend != nil || mark.Bubble != nil {
			return Operation{}, fmt.Errorf("ribbon operation %q cannot also declare another geometry source", mark.ID)
		}
		resolvedRibbon, err := mark.Ribbon.ResolvePalette(rev.Brief.Palette)
		if err != nil {
			return Operation{}, fmt.Errorf("ribbon operation %q: %w", mark.ID, err)
		}
		if err := resolvedRibbon.Validate(); err != nil {
			return Operation{}, fmt.Errorf("ribbon operation %q: %w", mark.ID, err)
		}
		op.Ribbon = resolvedRibbon
		if mark.OverridePath == "" {
			fillPath, outlinePath, err := resolvedRibbon.CompilePaths()
			if err != nil {
				return Operation{}, fmt.Errorf("ribbon operation %q: %w", mark.ID, err)
			}
			op.RibbonFillPath = fillPath
			op.RibbonOutlinePath = outlinePath
			if fillPath != "" {
				op.Path = fillPath
			} else {
				op.Path = dryEmptyPath
			}
		}
	}
	if mark.ArtBrush != nil {
		if mark.Path != "" || mark.Source != "" || mark.Stroke != 0 || mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil || mark.Symbol != nil || mark.Text != nil || mark.Image != nil || mark.Smudge != nil || mark.Speedlines != nil || mark.Ribbon != nil || mark.PathBlend != nil || mark.Bubble != nil {
			return Operation{}, fmt.Errorf("art_brush operation %q cannot also declare another geometry source", mark.ID)
		}
		if err := mark.ArtBrush.Validate(); err != nil {
			return Operation{}, fmt.Errorf("art_brush operation %q: %w", mark.ID, err)
		}
		op.ArtBrush = mark.ArtBrush.Clone()
		if mark.OverridePath == "" {
			artOps, err := compileArtBrushOps(rev, op.ArtBrush)
			if err != nil {
				return Operation{}, fmt.Errorf("art_brush operation %q: %w", mark.ID, err)
			}
			op.ArtBrushOps = artOps
			op.Path = dryEmptyPath
		}
	}
	if mark.PathBlend != nil {
		if mark.Path != "" || mark.Source != "" || mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil || mark.Symbol != nil || mark.Text != nil || mark.Image != nil || mark.Smudge != nil || mark.Speedlines != nil || mark.Ribbon != nil || mark.ArtBrush != nil || mark.Bubble != nil {
			return Operation{}, fmt.Errorf("path_blend operation %q cannot also declare another geometry source", mark.ID)
		}
		resolvedBlend, err := mark.PathBlend.ResolvePalette(rev.Brief.Palette)
		if err != nil {
			return Operation{}, fmt.Errorf("path_blend operation %q: %w", mark.ID, err)
		}
		if resolvedBlend.ShapeA != "" {
			if resolvedBlend.PathA != "" {
				return Operation{}, fmt.Errorf("path_blend operation %q cannot specify both path_a and shape_a", mark.ID)
			}
			shapeA, ok := rev.Shapes[resolvedBlend.ShapeA]
			if !ok || shapeA.Path == "" {
				return Operation{}, fmt.Errorf("path_blend operation %q references missing shape_a %q", mark.ID, resolvedBlend.ShapeA)
			}
			resolvedBlend.PathA = shapeA.Path
		}
		if resolvedBlend.ShapeB != "" {
			if resolvedBlend.PathB != "" {
				return Operation{}, fmt.Errorf("path_blend operation %q cannot specify both path_b and shape_b", mark.ID)
			}
			shapeB, ok := rev.Shapes[resolvedBlend.ShapeB]
			if !ok || shapeB.Path == "" {
				return Operation{}, fmt.Errorf("path_blend operation %q references missing shape_b %q", mark.ID, resolvedBlend.ShapeB)
			}
			resolvedBlend.PathB = shapeB.Path
		}
		if err := resolvedBlend.Validate(); err != nil {
			return Operation{}, fmt.Errorf("path_blend operation %q: %w", mark.ID, err)
		}
		op.PathBlend = resolvedBlend
		if mark.OverridePath == "" {
			steps, err := resolvedBlend.CompileSteps()
			if err != nil {
				return Operation{}, fmt.Errorf("path_blend operation %q: %w", mark.ID, err)
			}
			blendOps := make([]Operation, len(steps))
			useMarkStroke := resolvedBlend.StrokeStart == 0 && resolvedBlend.StrokeEnd == 0 && mark.Stroke > 0
			for i, st := range steps {
				stepColor := st.Color
				if stepColor == "" {
					stepColor = resolvedColor
				}
				stepStroke := st.Stroke
				if useMarkStroke {
					stepStroke = mark.Stroke
				}
				blendOps[i] = Operation{
					ID:         fmt.Sprintf("%s#step-%d", mark.ID, i),
					Stage:      mark.Stage,
					Path:       st.Path,
					Color:      stepColor,
					Stroke:     stepStroke,
					StrokeCap:  mark.StrokeCap,
					StrokeJoin: mark.StrokeJoin,
					StrokeDash: slices.Clone(mark.StrokeDash),
					FillRule:   mark.FillRule,
				}
			}
			op.BlendSteps = blendOps
			op.Path = dryEmptyPath
		}
	}
	if mark.Speedlines != nil {
		if mark.Path != "" || mark.Source != "" || mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil || mark.Symbol != nil || mark.Text != nil || mark.Image != nil || mark.Smudge != nil {
			return Operation{}, fmt.Errorf("speedlines operation %q cannot also declare another geometry source", mark.ID)
		}
		if err := mark.Speedlines.Validate(); err != nil {
			return Operation{}, fmt.Errorf("speedlines operation %q: %w", mark.ID, err)
		}
		op.Speedlines = mark.Speedlines.Clone()
		if mark.OverridePath == "" {
			compiled, err := mark.Speedlines.CompilePath()
			if err != nil {
				return Operation{}, fmt.Errorf("speedlines operation %q: %w", mark.ID, err)
			}
			op.Path = compiled
		}
	}
	if mark.Smudge != nil {
		if mark.Path != "" || mark.Source != "" || mark.Stroke != 0 || mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil || mark.Symbol != nil || mark.Text != nil || mark.Image != nil || mark.Speedlines != nil {
			return Operation{}, fmt.Errorf("smudge operation %q cannot also declare another geometry source", mark.ID)
		}
		if err := mark.Smudge.Validate(); err != nil {
			return Operation{}, fmt.Errorf("smudge operation %q: %w", mark.ID, err)
		}
		op.Smudge = mark.Smudge.Clone()
		if mark.OverridePath == "" {
			op.Path = dryEmptyPath
		}
	}
	if mark.Image != nil {
		if mark.Path != "" || mark.Source != "" || mark.Stroke != 0 || mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil || mark.Symbol != nil || mark.Text != nil || mark.Smudge != nil || mark.Speedlines != nil {
			return Operation{}, fmt.Errorf("image operation %q cannot also declare another geometry source", mark.ID)
		}
		if err := mark.Image.Validate(); err != nil {
			return Operation{}, fmt.Errorf("image operation %q: %w", mark.ID, err)
		}
		op.Image = mark.Image.Clone()
		if mark.OverridePath == "" {
			op.Path = dryEmptyPath
		}
	}
	if mark.Symbol != nil {
		if mark.Path != "" || mark.Source != "" || mark.Stroke != 0 || mark.Pressure != nil || mark.Hatch != nil || mark.Dry != nil || mark.Text != nil || mark.Image != nil || mark.Smudge != nil || mark.Speedlines != nil {
			return Operation{}, fmt.Errorf("symbol operation %q cannot also declare another geometry source", mark.ID)
		}
		resolvedSym, err := mark.Symbol.ResolvePalette(rev.Brief.Palette)
		if err != nil {
			return Operation{}, fmt.Errorf("symbol operation %q: %w", mark.ID, err)
		}
		if err := resolvedSym.Validate(); err != nil {
			return Operation{}, fmt.Errorf("symbol operation %q: %w", mark.ID, err)
		}
		op.Symbol = resolvedSym
		if mark.OverridePath == "" {
			boundOps, err := bindSymbolMarks(rev, mark.Symbol.SymbolID, frozen.SymbolOps)
			if err != nil {
				return Operation{}, fmt.Errorf("symbol operation %q: %w", mark.ID, err)
			}
			op.Path = dryEmptyPath
			op.SymbolOps = boundOps
		}
	}
	if mark.Pressure != nil {
		if mark.Path != "" || mark.Source != "" || mark.Stroke != 0 || mark.Hatch != nil || mark.Dry != nil {
			return Operation{}, fmt.Errorf("pressure operation %q cannot also declare a path, shape source or constant stroke", mark.ID)
		}
		if err := mark.Pressure.validate(); err != nil {
			return Operation{}, fmt.Errorf("pressure operation %q: %w", mark.ID, err)
		}
		op.Path = frozen.Path
		if mark.Pressure.BrushTexture != nil {
			op.BrushTexture = mark.Pressure.BrushTexture.Clone()
		}
		if mark.OverridePath == "" && (mark.Pressure.OpacityPressure || mark.Pressure.BrushTexture != nil || (resolvedGrad != nil && resolvedGrad.AlongStroke)) {
			op.PressureSpans = slices.Clone(frozen.PressureSpans)
		}
	}
	if mark.Hatch != nil {
		if mark.Path != "" || mark.Source != "" || mark.Stroke != 0 || mark.Clip == "" || mark.Dry != nil {
			return Operation{}, fmt.Errorf("hatch operation %q needs a shape mask and its own geometry", mark.ID)
		}
		if err := mark.Hatch.validate(); err != nil {
			return Operation{}, fmt.Errorf("hatch operation %q: %w", mark.ID, err)
		}
		if mark.OverridePath == "" {
			if err := validateHatchSlots(frozen.Path, frozen.HatchSlots); err != nil {
				return Operation{}, err
			}
			op.Path, op.HatchSlots = frozen.Path, frozen.HatchSlots
		}
	}
	if mark.Dry != nil {
		if mark.Path != "" || mark.Source != "" || mark.Stroke != 0 {
			return Operation{}, fmt.Errorf("dry operation %q needs its own geometry", mark.ID)
		}
		if mark.Opacity != nil {
			return Operation{}, fmt.Errorf("dry operation %q uses opacity in its grain recipe", mark.ID)
		}
		if err := mark.Dry.validate(); err != nil {
			return Operation{}, fmt.Errorf("dry operation %q: %w", mark.ID, err)
		}
		if mark.OverridePath == "" {
			op.Path, op.DryGrains = dryEmptyPath, frozen.DryGrains
			if mark.Dry.StampSymbol != "" {
				boundStampOps, err := bindSymbolMarks(rev, mark.Dry.StampSymbol, frozen.StampOps)
				if err != nil {
					return Operation{}, fmt.Errorf("dry stamp operation %q: %w", mark.ID, err)
				}
				op.StampOps = boundStampOps
			}
			if mark.Dry.StampImage != nil {
				op.StampImage = mark.Dry.StampImage.Clone()
			}
		}
	}
	if mark.OverridePath != "" {
		op.Path = mark.OverridePath
	}
	if op.Path == "" {
		return Operation{}, fmt.Errorf("operation %q has no path", mark.ID)
	}
	if mark.Pressure != nil {
		var err error
		op.PressureBinding, err = mark.Pressure.bindingWithSpans(op.Path, op.PressureSpans)
		if err != nil {
			return Operation{}, err
		}
	}
	if mark.Dry != nil {
		var err error
		op.DryBinding, err = mark.Dry.binding(mark.ID, op.Path, op.DryGrains)
		if err != nil {
			return Operation{}, err
		}
	}
	if mark.Clip != "" {
		op.ClipPath = rev.Shapes[mark.Clip].Path
		if op.ClipPath == "" {
			return Operation{}, fmt.Errorf("operation %q has no clip %q", mark.ID, mark.Clip)
		}
	}
	if len(mark.Clips) > MaxClipShapes {
		return Operation{}, fmt.Errorf("operation %q has more than %d clip shapes", mark.ID, MaxClipShapes)
	}
	for i, id := range mark.Clips {
		shape := rev.Shapes[id]
		if id == "" || shape.Path == "" || id == mark.Clip || slices.Contains(mark.Clips[:i], id) {
			return Operation{}, fmt.Errorf("operation %q has an invalid or repeated clip shape %q", mark.ID, id)
		}
		op.ClipPaths = append(op.ClipPaths, shape.Path)
	}
	if mark.Hatch != nil {
		var err error
		op.HatchBinding, err = mark.Hatch.binding(op.Path, op.HatchSlots, op.ClipPath)
		if err != nil {
			return Operation{}, err
		}
	}
	if len(mark.OccludedBy) > MaxOccludingShapes {
		return Operation{}, fmt.Errorf("operation %q has more than %d occluding shapes", mark.ID, MaxOccludingShapes)
	}
	for i, id := range mark.OccludedBy {
		shape := rev.Shapes[id]
		if id == "" || shape.Path == "" || id == mark.Clip || slices.Contains(mark.Clips, id) || slices.Contains(mark.OccludedBy[:i], id) {
			return Operation{}, fmt.Errorf("operation %q has an invalid or repeated occluding shape %q", mark.ID, id)
		}
		op.OcclusionPaths = append(op.OcclusionPaths, shape.Path)
	}
	return op, nil
}

func compileArtBrushOps(rev Revision, spec *ArtBrushSpec) ([]Operation, error) {
	sym, ok := rev.Symbols[spec.SymbolID]
	if !ok {
		return nil, fmt.Errorf("references unknown symbol %q", spec.SymbolID)
	}
	if len(sym.Marks) == 0 {
		return nil, fmt.Errorf("symbol %q has no marks", spec.SymbolID)
	}
	var baseOps []Operation
	var symbolPaths []string
	var boundsList []BoundsInfo
	for _, sm := range sym.Marks {
		if sm.Symbol != nil || sm.ArtBrush != nil || (sm.Dry != nil && sm.Dry.StampSymbol != "") || (sm.Pattern != nil && sm.Pattern.Kind == PatternSymbol) {
			return nil, fmt.Errorf("symbol %q mark %q: nested symbols are not supported", spec.SymbolID, sm.ID)
		}
		if sm.Image != nil || sm.Smudge != nil || sm.Dry != nil {
			return nil, fmt.Errorf("symbol %q mark %q: art brush requires vector symbol marks", spec.SymbolID, sm.ID)
		}
		compiled, err := compileOperation(rev, sm, Operation{})
		if err != nil {
			return nil, fmt.Errorf("symbol %q mark %q: %w", spec.SymbolID, sm.ID, err)
		}
		expanded := []Operation{compiled}
		if compiled.isCompositeVector() {
			expanded = compiled.compositeVectorSubOps()
		}
		for _, sub := range expanded {
			if sub.Path == "" || sub.Path == dryEmptyPath {
				continue
			}
			b, err := PathBounds(sub.Path)
			if err != nil {
				return nil, fmt.Errorf("symbol %q mark %q bounds: %w", spec.SymbolID, sm.ID, err)
			}
			if !b.Empty {
				boundsList = append(boundsList, b)
			}
			sub.PressureBinding = ""
			sub.PressureSpans = nil
			sub.BrushTexture = nil
			sub.HatchBinding = ""
			sub.HatchSlots = nil
			baseOps = append(baseOps, sub)
			symbolPaths = append(symbolPaths, sub.Path)
		}
	}
	if len(symbolPaths) == 0 {
		return nil, fmt.Errorf("symbol %q has no vector paths", spec.SymbolID)
	}
	symBounds := UnionBounds(boundsList...)
	if symBounds.Empty {
		return nil, fmt.Errorf("symbol %q has empty vector bounds", spec.SymbolID)
	}
	deformedPaths, err := CompileArtBrushPaths(spec, symbolPaths, symBounds)
	if err != nil {
		return nil, err
	}
	for i := range baseOps {
		baseOps[i].Path = deformedPaths[i]
	}
	return baseOps, nil
}

func (rev Revision) checkFrozen() error {
	return rev.checkDrawing(nil)
}

// checkDrawing verifies index identity before checking the selected bindings.
// A nil selector checks the complete revision.
func (rev Revision) checkDrawing(selected func(Layer, Mark) bool) error {
	if err := rev.checkDrawingIndex(); err != nil {
		return err
	}
	i := 0
	for _, layer := range rev.Layers {
		for _, mark := range layer.Marks {
			if selected == nil || selected(layer, mark) {
				if err := rev.checkOperation(mark, rev.Frozen[i]); err != nil {
					return err
				}
			}
			i++
		}
	}
	return nil
}

func (rev Revision) checkDrawingIndex() error {
	if !supportedCanvas(rev.Width, rev.Height) || rev.Profile != RenderProfile {
		return errors.New("unsupported canvas or rendering profile")
	}
	if len(rev.Layers) == 0 {
		return errors.New("plan requires drawing layers")
	}
	if err := validateLayerGroups(rev.Groups, rev.Shapes, rev.Brief.Palette); err != nil {
		return err
	}
	if err := validateSymbols(rev.Symbols); err != nil {
		return err
	}
	groupsByID := indexLayerGroups(rev.Groups)
	ids := make(map[string]bool)
	layerIDs := make(map[string]bool)
	i := 0
	for _, layer := range rev.Layers {
		if layer.ID == "" || layerIDs[layer.ID] {
			return fmt.Errorf("missing or duplicate layer ID %q", layer.ID)
		}
		if layer.Group != "" {
			if _, ok := groupsByID[layer.Group]; !ok {
				return fmt.Errorf("layer %q references unknown group %q", layer.ID, layer.Group)
			}
		}
		if err := ValidateBlendMode(layer.BlendMode); err != nil {
			return fmt.Errorf("layer %q: %w", layer.ID, err)
		}
		if err := ValidateColorSpace(layer.ColorSpace); err != nil {
			return fmt.Errorf("layer %q: %w", layer.ID, err)
		}
		if err := ValidateBlurRadius(layer.BlurRadius); err != nil {
			return fmt.Errorf("layer %q: %w", layer.ID, err)
		}
		if err := layer.Texture.Validate(); err != nil {
			return fmt.Errorf("layer %q: %w", layer.ID, err)
		}
		if layer.ColorAdjust != nil {
			resolvedAdj, err := layer.ColorAdjust.ResolvePalette(rev.Brief.Palette)
			if err != nil {
				return fmt.Errorf("layer %q: %w", layer.ID, err)
			}
			if err := resolvedAdj.Validate(); err != nil {
				return fmt.Errorf("layer %q: %w", layer.ID, err)
			}
		}
		if err := layer.LineartTint.Validate(); err != nil {
			return fmt.Errorf("layer %q: %w", layer.ID, err)
		}
		if err := layer.Symmetry.Validate(); err != nil {
			return fmt.Errorf("layer %q: %w", layer.ID, err)
		}
		if err := layer.Warp.Validate(); err != nil {
			return fmt.Errorf("layer %q: %w", layer.ID, err)
		}
		if len(layer.Effects) > 0 {
			if _, err := ResolveLayerEffects(layer.Effects, rev.Brief.Palette); err != nil {
				return fmt.Errorf("layer %q: %w", layer.ID, err)
			}
		}
		if layer.Mask != nil {
			if _, err := resolveAlphaMask(layer.Mask, rev.Shapes); err != nil {
				return fmt.Errorf("layer %q: %w", layer.ID, err)
			}
		}
		layerIDs[layer.ID] = true
		for _, mark := range layer.Marks {
			if mark.ID == "" || ids[mark.ID] {
				return fmt.Errorf("missing or duplicate operation ID %q", mark.ID)
			}
			ids[mark.ID] = true
			switch mark.Stage {
			case Lineart, Base, Shade:
			default:
				return fmt.Errorf("unsupported stage %q", mark.Stage)
			}
			if i >= len(rev.Frozen) {
				return fmt.Errorf("missing frozen operation %q", mark.ID)
			}
			if rev.Frozen[i].ID != mark.ID {
				return fmt.Errorf("stale frozen operation order at %q", mark.ID)
			}
			i++
		}
	}
	if i != len(rev.Frozen) {
		return errors.New("unexpected frozen operations")
	}
	return nil
}

func (rev Revision) checkOperation(mark Mark, frozen Operation) error {
	want, err := bindOperation(rev, mark, frozen)
	if err != nil {
		return err
	}
	if mark.Dry != nil && mark.OverridePath == "" {
		if err := mark.Dry.checkFrozen(want.DryGrains); err != nil {
			return fmt.Errorf("operation %q: %w", mark.ID, err)
		}
	}
	if !want.Equal(frozen) {
		return fmt.Errorf("stale or missing frozen operation %q", mark.ID)
	}
	if mark.Source != "" && mark.OverridePath != "" {
		if _, err := parsePath(rev.Shapes[mark.Source].Path); err != nil {
			return fmt.Errorf("operation %q source shape %q: %w", mark.ID, mark.Source, err)
		}
	}
	return validatePaint(frozen)
}

func Load(path string) (Project, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Project{}, err
	}
	var p Project
	err = json.Unmarshal(data, &p)
	return p, err
}

// Save creates a fresh pilot artifact. Every edit keeps its parent in the new file.
func (p Project) Save(path string) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return errors.Join(err, file.Close())
	}
	return file.Close()
}
