package pilot

import (
	"bytes"
	"context"
	"dezirobroso/internal/autorig"
	"dezirobroso/internal/psdimport"
	"dezirobroso/internal/skeleton"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// MeasurePSD reads an 8-bit RGB/Grayscale PSD v1 file via internal/psdimport
// and runs autorig.MeasureLayers on its paint layers.
func MeasurePSD(psdPath string, opts autorig.MeasureOptions) (*autorig.MeasureReport, error) {
	doc, err := psdimport.ReadPSDFile(psdPath)
	if err != nil {
		return nil, err
	}
	return measurePSDDocument(doc, opts)
}

func measurePSDDocument(doc *psdimport.Document, opts autorig.MeasureOptions) (*autorig.MeasureReport, error) {
	if doc == nil {
		return nil, errors.New("E_SCHEMA: nil PSD document")
	}
	paint := doc.PaintLayers()
	if len(paint) == 0 {
		return nil, errors.New("E_SCHEMA: PSD contains no paint layers")
	}
	inputs := make([]autorig.LayerInput, 0, len(paint))
	for i, l := range paint {
		id := skeletonDeterministicUUID(fmt.Sprintf("dezirobroso/psd-part/%d/%s/%d", i, l.Name, l.LayerID))
		inputs = append(inputs, autorig.LayerInput{
			ID:        id,
			Name:      l.Name,
			GroupPath: l.GroupPath,
			Image:     l.Image,
			OffsetX:   l.Left,
			OffsetY:   l.Top,
			Hidden:    !l.Visible,
			Opacity:   float64(l.Opacity) / 255.0,
			BlendMode: l.BlendMode,
			ZOrder:    i,
		})
	}
	if opts.CanvasWidth <= 0 {
		opts.CanvasWidth = doc.CanvasWidth
	}
	if opts.CanvasHeight <= 0 {
		opts.CanvasHeight = doc.CanvasHeight
	}
	return autorig.MeasureLayers(inputs, opts)
}

// AutoRigPSDToINP reads a layered 8-bit PSD, runs autorig measurement + rig
// synthesis (CDT meshes, masks, groups, parameters, SimplePhysics, Session
// tracking, and optional 2D skeleton), and writes a texture-embedded stock
// Inochi2D v0.8.7 .inp file directly to outINPPath.
func AutoRigPSDToINP(psdPath, outINPPath string, opts autorig.RigOptions) (*autorig.RigPlan, *autorig.MeasureReport, error) {
	if strings.TrimSpace(outINPPath) == "" {
		return nil, nil, errors.New("E_SCHEMA: outINPPath is required")
	}
	doc, err := psdimport.ReadPSDFile(psdPath)
	if err != nil {
		return nil, nil, err
	}
	report, err := measurePSDDocument(doc, autorig.MeasureOptions{
		CanvasWidth:   doc.CanvasWidth,
		CanvasHeight:  doc.CanvasHeight,
		RoleOverrides: opts.RoleOverrides,
	})
	if err != nil {
		return nil, nil, err
	}
	plan, err := autorig.BuildRigPlan(report, opts)
	if err != nil {
		return nil, report, err
	}

	metricsByID := make(map[string]autorig.LayerMetrics, len(report.Layers))
	for _, m := range report.Layers {
		if !m.Empty {
			metricsByID[m.ID] = m
		}
	}

	rig := rigFromAutoRigPlan(plan, metricsByID, nil, opts)
	layout := motionLayout{
		drawings: make([]motionDrawing, 0, len(plan.Parts)),
	}
	baked := make([]bakedInochiPart, 0, len(plan.Parts))
	ctx := context.Background()
	for _, part := range plan.Parts {
		m, ok := metricsByID[part.ID]
		if !ok || m.CroppedImage == nil || m.TightBBox.Empty() {
			continue
		}
		bp, err := premultiplyAndEncodePart(ctx, m.CroppedImage, m.CroppedImage.Bounds())
		if err != nil {
			return nil, report, err
		}
		bp.bounds = m.TightBBox
		layout.drawings = append(layout.drawings, motionDrawing{
			part: MotionPart{
				ID:            part.ID,
				Name:          part.Name,
				ExportEnabled: true,
			},
		})
		baked = append(baked, bp)
	}
	if len(layout.drawings) == 0 {
		return nil, report, errors.New("E_INOCHI_RIG: PSD produced no drawable parts")
	}

	title := strings.TrimSuffix(filepath.Base(psdPath), filepath.Ext(psdPath))
	if title == "" {
		title = "AutoRig"
	}
	anCtx := inochiAutoNormalContext{
		hiddenParts: make(map[string]bool),
		partRoles:   make(map[string]string, len(plan.Parts)),
	}
	for _, part := range plan.Parts {
		if m, ok := metricsByID[part.ID]; ok {
			if m.Hidden {
				anCtx.hiddenParts[part.ID] = true
			}
			if m.Role != "" && m.Role != autorig.RoleUnknown {
				anCtx.partRoles[part.ID] = string(m.Role)
			}
		}
	}
	var out bytes.Buffer
	if _, err := writeInochiFromBaked(ctx, &out, title, report.CanvasWidth, report.CanvasHeight, layout, baked, rig, InochiWriteOptions{
		Scale:     1,
		StageZoom: 1,
		Profile:   ProfileStockInochi08,
	}, anCtx); err != nil {
		return nil, report, err
	}
	if err := os.MkdirAll(filepath.Dir(outINPPath), 0o755); err != nil {
		return nil, report, err
	}
	if err := os.WriteFile(outINPPath, out.Bytes(), 0o644); err != nil {
		return nil, report, err
	}
	return plan, report, nil
}

// AutoRigRevision rasterizes the enabled MotionParts of rev, runs autorig
// measurement + BuildRigPlan, and returns a validated, bound InochiRig ready
// for transactional set_inochi_rig or WriteInochi export.
func AutoRigRevision(rev *Revision, opts autorig.RigOptions) (*InochiRig, *autorig.MeasureReport, error) {
	if rev == nil {
		return nil, nil, errors.New("E_SCHEMA: nil revision")
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return nil, nil, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return nil, nil, err
	}
	if len(layout.drawings) == 0 {
		return nil, nil, motionError("", "auto-rig needs enabled motion parts")
	}

	ctx := context.Background()
	pass := rasterPass{scale: 1}
	inputs := make([]autorig.LayerInput, 0, len(layout.drawings))
	existingClips := make(map[string]string)
	for i, d := range layout.drawings {
		rgba, err := renderMotionTexture(ctx, *rev, d, &pass, nil)
		if err != nil {
			return nil, nil, err
		}
		if d.part.Clip != nil {
			existingClips[d.part.ID] = d.part.Clip.TargetPartID
		}
		inputs = append(inputs, autorig.LayerInput{
			ID:      d.part.ID,
			Name:    d.part.Name,
			Image:   rgba,
			OffsetX: 0,
			OffsetY: 0,
			Opacity: 1.0,
			ZOrder:  i,
		})
	}

	report, err := autorig.MeasureLayers(inputs, autorig.MeasureOptions{
		CanvasWidth:   rev.Width,
		CanvasHeight:  rev.Height,
		RoleOverrides: opts.RoleOverrides,
	})
	if err != nil {
		return nil, nil, err
	}
	plan, err := autorig.BuildRigPlan(report, opts)
	if err != nil {
		return nil, report, err
	}
	metricsByID := make(map[string]autorig.LayerMetrics, len(report.Layers))
	for _, m := range report.Layers {
		if !m.Empty {
			metricsByID[m.ID] = m
		}
	}
	rig := rigFromAutoRigPlan(plan, metricsByID, existingClips, opts)
	bound, err := rev.BindInochiRig(ctx, rig)
	if err != nil {
		return nil, report, err
	}
	return bound, report, nil
}

func rigFromAutoRigPlan(plan *autorig.RigPlan, metricsByID map[string]autorig.LayerMetrics, existingClips map[string]string, opts autorig.RigOptions) InochiRig {
	rig := InochiRig{
		Pivots: make(map[string][]float32, len(plan.Parts)),
		Meshes: make(map[string]InochiGrid, len(plan.Parts)),
	}

	// Copy masks, skipping any source already covered by a MotionPart.Clip or clipped source.
	if len(plan.Masks) > 0 {
		masks := make(map[string][]InochiMaskSource, len(plan.Masks))
		for dst, list := range plan.Masks {
			var filtered []InochiMaskSource
			for _, src := range list {
				if existingClips[dst] == src.Part {
					continue
				}
				if existingClips[src.Part] != "" {
					continue
				}
				filtered = append(filtered, InochiMaskSource{Part: src.Part, Mode: src.Mode})
			}
			if len(filtered) > 0 {
				masks[dst] = filtered
			}
		}
		if len(masks) > 0 {
			rig.Masks = masks
		}
	}

	for _, part := range plan.Parts {
		rig.Pivots[part.ID] = []float32{part.Pivot[0], part.Pivot[1]}
		if part.Mesh != nil {
			rig.Meshes[part.ID] = InochiGrid{
				Topology: &InochiTopology{
					XY:      append([]float64(nil), part.Mesh.XY...),
					UV:      append([]float64(nil), part.Mesh.UV...),
					Indices: append([]int(nil), part.Mesh.Indices...),
				},
			}
		}
		if m, ok := metricsByID[part.ID]; ok {
			blend := psdBlendToInochi(m.BlendMode)
			needOpacity := m.Opacity > 0 && m.Opacity < 0.999
			if blend != "Normal" || needOpacity {
				style := InochiPartStyle{PartID: part.ID}
				if blend != "Normal" {
					style.BlendMode = blend
				}
				if needOpacity {
					op := m.Opacity
					style.Opacity = &op
				}
				rig.PartStyles = append(rig.PartStyles, style)
			}
		}
	}

	for _, g := range plan.Groups {
		rig.Groups = append(rig.Groups, InochiGroup{
			Parent: g.Parent,
			ID:     g.ID,
			Name:   g.Name,
			Pivot:  append([]float32(nil), g.Pivot...),
			Parts:  append([]string(nil), g.Parts...),
		})
	}

	for _, p := range plan.Parameters {
		ip := InochiParameter{
			ID:   p.ID,
			Name: p.Name,
			Keys: append([]float32(nil), p.Keys...),
		}
		if p.Default != nil {
			d := *p.Default
			ip.Default = &d
		}
		for _, ch := range p.Channels {
			ip.Channels = append(ip.Channels, InochiChannel{
				PartID:   ch.PartID,
				Property: ch.Property,
				Values:   append([]float32(nil), ch.Values...),
			})
		}
		for _, df := range p.Deformations {
			ip.Deformations = append(ip.Deformations, InochiDeformation{
				PartID:  df.PartID,
				Offsets: df.Offsets,
			})
		}
		if p.Tracking != nil {
			ip.Tracking = &InochiTracking{
				Source:     p.Tracking.Source,
				Kind:       p.Tracking.Kind,
				InputRange: append([]float32(nil), p.Tracking.InputRange...),
				Inverse:    p.Tracking.Inverse,
			}
		}
		rig.Parameters = append(rig.Parameters, ip)
	}

	for _, pend := range plan.Pendulums {
		ip := InochiPendulum{
			ID:        pend.ID,
			Name:      pend.Name,
			Parent:    pend.Parent,
			Parameter: pend.Parameter,
			Anchor:    append([]float32(nil), pend.Anchor...),
			Length:    pend.Length,
			Damping:   pend.Damping,
			Gain:      pend.Gain,
			Model:     pend.ModelType,
			Frequency: float64(pend.Frequency),
		}
		rig.Pendulums = append(rig.Pendulums, ip)
	}

	if opts.EnableSkeleton && len(plan.Skeleton) > 0 {
		rig.Skeleton = skeletonFromAutoRig(plan)
	}
	return rig
}

func skeletonFromAutoRig(plan *autorig.RigPlan) *skeleton.Skeleton {
	byID := make(map[string]autorig.SkeletonBone, len(plan.Skeleton))
	childrenByID := make(map[string][]string, len(plan.Skeleton))
	for _, b := range plan.Skeleton {
		byID[b.ID] = b
		if b.ParentID != "" {
			childrenByID[b.ParentID] = append(childrenByID[b.ParentID], b.ID)
		}
	}
	partByID := make(map[string]autorig.PartPlan, len(plan.Parts))
	for _, p := range plan.Parts {
		partByID[p.ID] = p
	}
	s := &skeleton.Skeleton{
		Name: "AutoRig",
		Skin: make(map[string]skeleton.PartSkin),
	}
	for _, b := range plan.Skeleton {
		var parentName string
		lx, ly := float64(b.HeadXY[0]), float64(b.HeadXY[1])
		if b.ParentID != "" {
			if pb, ok := byID[b.ParentID]; ok {
				parentName = pb.Name
				lx -= float64(pb.HeadXY[0])
				ly -= float64(pb.HeadXY[1])
			}
		}
		s.Bones = append(s.Bones, skeleton.Bone{
			Name:   b.Name,
			Parent: parentName,
			X:      lx,
			Y:      ly,
			Length: math.Max(0, float64(b.Length)),
		})
	}
	// Second pass: assign multi-bone soft skinning weights (capsule + heat diffusion)
	// restricted to each part's local bone neighborhood (primary + parent + direct children).
	for _, b := range plan.Skeleton {
		allowed := []string{b.Name}
		if b.ParentID != "" {
			if pb, ok := byID[b.ParentID]; ok {
				allowed = append(allowed, pb.Name)
			}
		}
		for _, cid := range childrenByID[b.ID] {
			if cb, ok := byID[cid]; ok {
				allowed = append(allowed, cb.Name)
			}
		}
		for _, pid := range b.BoundPartIDs {
			if _, already := s.Skin[pid]; already {
				continue
			}
			part, hasPart := partByID[pid]
			var restVerts [][2]float64
			var tris []int
			if hasPart && part.Mesh != nil && part.Mesh.VertexCount > 0 && len(part.Mesh.XY) >= part.Mesh.VertexCount*2 {
				bb := part.TightBBox
				bw := float64(max(1, bb.Dx()))
				bh := float64(max(1, bb.Dy()))
				restVerts = make([][2]float64, part.Mesh.VertexCount)
				for vi := 0; vi < part.Mesh.VertexCount; vi++ {
					restVerts[vi] = [2]float64{
						float64(bb.Min.X) + part.Mesh.XY[2*vi]*bw,
						float64(bb.Min.Y) + part.Mesh.XY[2*vi+1]*bh,
					}
				}
				tris = part.Mesh.Indices
			} else if hasPart && !part.TightBBox.Empty() {
				bb := part.TightBBox
				restVerts = [][2]float64{
					{float64(bb.Min.X), float64(bb.Min.Y)},
					{float64(bb.Max.X), float64(bb.Min.Y)},
					{float64(bb.Max.X), float64(bb.Max.Y)},
					{float64(bb.Min.X), float64(bb.Max.Y)},
				}
				tris = []int{0, 1, 2, 0, 2, 3}
			}
			if len(restVerts) == 0 {
				continue
			}
			if len(allowed) > 1 {
				skin, _, err := skeleton.ComputeAutoWeights(s, restVerts, tris, skeleton.AutoWeightOptions{
					MaxInfluences:        4,
					FalloffPower:         2.5,
					HeatSmoothIterations: 3,
					AllowedBones:         allowed,
				})
				if err == nil && len(skin.Vertices) == len(restVerts) {
					s.Skin[pid] = skin
					continue
				}
			}
			verts := make([]skeleton.VertexInfluence, len(restVerts))
			for vi := range restVerts {
				verts[vi] = skeleton.VertexInfluence{
					Weights: []skeleton.BoneWeight{{Bone: b.Name, Weight: 1.0}},
				}
			}
			s.Skin[pid] = skeleton.PartSkin{Vertices: verts}
		}
	}
	return s
}

func psdBlendToInochi(key string) string {
	switch key {
	case "", "norm", "pass":
		return "Normal"
	case "mul ":
		return "Multiply"
	case "scrn":
		return "Screen"
	case "over":
		return "Overlay"
	case "dark":
		return "Darken"
	case "lite":
		return "Lighten"
	case "div ":
		return "ColorDodge"
	case "lddg":
		return "LinearDodge"
	case "idiv":
		return "ColorBurn"
	case "hLit":
		return "HardLight"
	case "sLit":
		return "SoftLight"
	case "diff":
		return "Difference"
	case "smud":
		return "Exclusion"
	case "fsub":
		return "Subtract"
	default:
		return "Normal"
	}
}
