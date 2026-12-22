package pilot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"image"
	"io"
	"strconv"
	"strings"
)

const (
	SVGStrictVector = "strict-vector"
	SVGHybrid       = "hybrid"
	MaxSVGBytes     = 32 << 20
)

type SVGRasterizedPart struct {
	LayerID   string `json:"layer_id"`
	MarkID    string `json:"mark_id"`
	Bounds    [4]int `json:"document_xywh"`
	Embedded  bool   `json:"embedded"`
	PNGDigest string `json:"png_sha256,omitempty"`
}

type SVGReport struct {
	VectorCount     int                 `json:"vector_operation_count"`
	RasterizedParts []SVGRasterizedPart `json:"rasterized_parts"`
}

// WriteSVG writes a derivative of the frozen drawing, preserving operation
// order. The hybrid profile bakes each raster operation in place after masking.
func WriteSVG(ctx context.Context, w io.Writer, rev Revision, layerID, profile string) (SVGReport, error) {
	report := SVGReport{RasterizedParts: []SVGRasterizedPart{}}
	if profile != SVGStrictVector && profile != SVGHybrid {
		return report, fmt.Errorf("E_SCHEMA: SVG profile must be %s or %s", SVGStrictVector, SVGHybrid)
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if err := rev.CheckExportLayer(layerID); err != nil {
		return report, err
	}
	if err := rev.CheckRender("full", layerID); err != nil {
		return report, err
	}

	// Stage clip, mask, gradient, and blur filter definitions before drawing and
	// reject unsupported paint before writing any SVG bytes.
	clipIDs := make(map[string]string)
	var clipPaths []string
	registerClip := func(path string) {
		if path != "" && clipIDs[path] == "" {
			clipPaths = append(clipPaths, path)
			clipIDs[path] = "clip-" + strconv.Itoa(len(clipPaths))
		}
	}
	maskIDs := make(map[string]string)
	var masks [][]string
	gradIDs := make(map[string]string)
	var grads []*Gradient
	registerGrad := func(g *Gradient) {
		if g == nil {
			return
		}
		key := gradientCacheKey(g)
		if gradIDs[key] == "" {
			grads = append(grads, g)
			gradIDs[key] = "grad-" + strconv.Itoa(len(grads))
		}
	}
	blurIDs := make(map[float32]string)
	var blurs []float32
	registerBlur := func(radius float32) {
		if radius > 0 && blurIDs[radius] == "" {
			blurs = append(blurs, radius)
			blurIDs[radius] = "blur-" + strconv.Itoa(len(blurs))
		}
	}
	groupsByID := indexLayerGroups(rev.Groups)
	index := 0
	for _, layer := range rev.Layers {
		ops := rev.Frozen[index : index+len(layer.Marks)]
		index += len(layer.Marks)
		if !selectsLayer(layer, layerID) {
			continue
		}
		if needsRaster, reason := svgLayerNeedsRaster(rev, layer, groupsByID); needsRaster {
			if profile == SVGStrictVector {
				return report, fmt.Errorf("E_SVG_RASTER_REQUIRED: layer %q uses %s and requires the hybrid profile", layer.ID, reason)
			}
			continue
		}
		registerBlur(layer.BlurRadius)
		for _, op := range ops {
			if needsRaster, isEmpty := svgOpNeedsRaster(op); needsRaster {
				if profile == SVGStrictVector && !isEmpty {
					return report, fmt.Errorf("E_SVG_RASTER_REQUIRED: drawing %q in layer %q requires the hybrid profile", op.ID, layer.ID)
				}
				continue
			}
			if op.Symbol != nil {
				if op.isCompositeVector() {
				registerClip(op.ClipPath)
				for _, cp := range op.ClipPaths {
					registerClip(cp)
				}
				if len(op.OcclusionPaths) != 0 {
					key := occlusionKey("", op.OcclusionPaths)
					if maskIDs[key] == "" {
						masks = append(masks, op.OcclusionPaths)
						maskIDs[key] = "occlusion-" + strconv.Itoa(len(masks))
					}
				}
				registerBlur(op.BlurRadius)
				for _, subOp := range op.compositeVectorSubOps() {
					registerClip(subOp.ClipPath)
					for _, cp := range subOp.ClipPaths {
						registerClip(cp)
					}
					if len(subOp.OcclusionPaths) != 0 {
						key := occlusionKey("", subOp.OcclusionPaths)
						if maskIDs[key] == "" {
							masks = append(masks, subOp.OcclusionPaths)
							maskIDs[key] = "occlusion-" + strconv.Itoa(len(masks))
						}
					}
					registerGrad(subOp.Gradient)
					registerBlur(subOp.BlurRadius)
				}
				continue
			}
			registerClip(op.ClipPath)
				for _, cp := range op.ClipPaths {
					registerClip(cp)
				}
				if len(op.OcclusionPaths) != 0 {
					key := occlusionKey("", op.OcclusionPaths)
					if maskIDs[key] == "" {
						masks = append(masks, op.OcclusionPaths)
						maskIDs[key] = "occlusion-" + strconv.Itoa(len(masks))
					}
				}
				registerBlur(op.BlurRadius)
				for _, inst := range op.Symbol.Instances {
					for _, subOp := range op.SymbolOps {
						tOp, err := transformOperationForInstance(subOp, inst)
						if err != nil {
							return report, err
						}
						registerClip(tOp.ClipPath)
						for _, cp := range tOp.ClipPaths {
							registerClip(cp)
						}
						if len(tOp.OcclusionPaths) != 0 {
							key := occlusionKey("", tOp.OcclusionPaths)
							if maskIDs[key] == "" {
								masks = append(masks, tOp.OcclusionPaths)
								maskIDs[key] = "occlusion-" + strconv.Itoa(len(masks))
							}
						}
						registerGrad(tOp.Gradient)
						registerBlur(tOp.BlurRadius)
					}
				}
				continue
			}
			if op.isCompositeVector() {
				registerClip(op.ClipPath)
				for _, cp := range op.ClipPaths {
					registerClip(cp)
				}
				if len(op.OcclusionPaths) != 0 {
					key := occlusionKey("", op.OcclusionPaths)
					if maskIDs[key] == "" {
						masks = append(masks, op.OcclusionPaths)
						maskIDs[key] = "occlusion-" + strconv.Itoa(len(masks))
					}
				}
				registerBlur(op.BlurRadius)
				for _, subOp := range op.compositeVectorSubOps() {
					registerClip(subOp.ClipPath)
					for _, cp := range subOp.ClipPaths {
						registerClip(cp)
					}
					if len(subOp.OcclusionPaths) != 0 {
						key := occlusionKey("", subOp.OcclusionPaths)
						if maskIDs[key] == "" {
							masks = append(masks, subOp.OcclusionPaths)
							maskIDs[key] = "occlusion-" + strconv.Itoa(len(masks))
						}
					}
					registerGrad(subOp.Gradient)
					registerBlur(subOp.BlurRadius)
				}
				continue
			}
			registerClip(op.ClipPath)
			for _, cp := range op.ClipPaths {
				registerClip(cp)
			}
			if len(op.OcclusionPaths) != 0 {
				key := occlusionKey("", op.OcclusionPaths)
				if maskIDs[key] == "" {
					masks = append(masks, op.OcclusionPaths)
					maskIDs[key] = "occlusion-" + strconv.Itoa(len(masks))
				}
			}
			registerGrad(op.Gradient)
			registerBlur(op.BlurRadius)
		}
	}

	width, height := strconv.Itoa(rev.Width), strconv.Itoa(rev.Height)
	enc := xml.NewEncoder(&svgLimitWriter{writer: w, remaining: MaxSVGBytes})
	enc.Indent("", "  ")
	doc := svgXML{Encoder: enc}
	doc.start("svg", "xmlns", "http://www.w3.org/2000/svg", "xmlns:xlink", "http://www.w3.org/1999/xlink",
		"width", width, "height", height, "viewBox", "0 0 "+width+" "+height,
		"version", "1.1", "color-interpolation", "sRGB")
	hasDefs := len(clipPaths)+len(masks)+len(grads)+len(blurs) != 0
	if hasDefs {
		doc.start("defs")
	}
	for _, path := range clipPaths {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		d, _, err := svgPathData(path, 0)
		if err != nil {
			return report, err
		}
		doc.start("clipPath", "id", clipIDs[path], "clipPathUnits", "userSpaceOnUse")
		doc.element("path", "d", d, "clip-rule", "nonzero")
		doc.end("clipPath")
		if doc.err != nil {
			return report, doc.err
		}
	}
	for _, paths := range masks {
		doc.start("mask", "id", maskIDs[occlusionKey("", paths)], "maskUnits", "userSpaceOnUse",
			"maskContentUnits", "userSpaceOnUse", "x", "0", "y", "0", "width", width, "height", height)
		doc.element("rect", "width", width, "height", height, "fill", "#ffffff")
		for _, path := range paths {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			d, _, err := svgPathData(path, 0)
			if err != nil {
				return report, err
			}
			doc.element("path", "d", d, "fill", "#000000", "fill-rule", "nonzero")
		}
		doc.end("mask")
		if doc.err != nil {
			return report, doc.err
		}
	}
	for _, g := range grads {
		gid := gradIDs[gradientCacheKey(g)]
		if g.Kind == GradientLinear {
			doc.start("linearGradient", "id", gid, "gradientUnits", "userSpaceOnUse",
				"x1", strconv.FormatFloat(g.Start[0], 'g', -1, 64),
				"y1", strconv.FormatFloat(g.Start[1], 'g', -1, 64),
				"x2", strconv.FormatFloat(g.End[0], 'g', -1, 64),
				"y2", strconv.FormatFloat(g.End[1], 'g', -1, 64))
		} else {
			doc.start("radialGradient", "id", gid, "gradientUnits", "userSpaceOnUse",
				"cx", strconv.FormatFloat(g.Start[0], 'g', -1, 64),
				"cy", strconv.FormatFloat(g.Start[1], 'g', -1, 64),
				"r", strconv.FormatFloat(g.Radius, 'g', -1, 64))
		}
		for _, stop := range g.Stops {
			stopAttrs := []string{
				"offset", strconv.FormatFloat(stop.Offset, 'g', -1, 64),
				"stop-color", stop.Color,
			}
			if opQ16 := stop.opacity(); opQ16 != 65535 {
				stopAttrs = append(stopAttrs, "stop-opacity", strconv.FormatFloat(float64(opQ16)/65535, 'f', -1, 64))
			}
			doc.element("stop", stopAttrs...)
		}
		if g.Kind == GradientLinear {
			doc.end("linearGradient")
		} else {
			doc.end("radialGradient")
		}
		if doc.err != nil {
			return report, doc.err
		}
	}
	for _, radius := range blurs {
		doc.start("filter", "id", blurIDs[radius])
		doc.element("feGaussianBlur", "stdDeviation", strconv.FormatFloat(float64(radius), 'g', -1, 32))
		doc.end("filter")
		if doc.err != nil {
			return report, doc.err
		}
	}
	if hasDefs {
		doc.end("defs")
	}

	index = 0
	var pass rasterPass
	for _, layer := range rev.Layers {
		ops := rev.Frozen[index : index+len(layer.Marks)]
		index += len(layer.Marks)
		if !selectsLayer(layer, layerID) {
			continue
		}
		rasterizeLayer, _ := svgLayerNeedsRaster(rev, layer, groupsByID)
		attrs := []string{"data-layer-id", layer.ID, "aria-label", layer.Name}
		if layer.VariantGroup != "" {
			attrs = append(attrs, "data-variant-group", layer.VariantGroup, "data-variant-name", layer.VariantName)
		}
		if layer.ClipToBelow {
			attrs = append(attrs, "data-clip-to-below", "true")
		}
		if layer.BlendMode == BlendErase {
			attrs = append(attrs, "data-blend-mode", BlendErase)
		}
		if opQ16 := layer.opacity(); opQ16 != 65535 {
			attrs = append(attrs, "opacity", strconv.FormatFloat(float64(opQ16)/65535, 'f', -1, 64))
		}
		if layer.BlurRadius > 0 && !rasterizeLayer {
			attrs = append(attrs, "filter", "url(#"+blurIDs[layer.BlurRadius]+")")
		}
		var styles []string
		if (layer.Alternate || layer.Hidden || isGroupHiddenInMap(layer.Group, groupsByID)) && layerID == "" {
			styles = append(styles, "display:none")
		}
		if cssBlend := svgMixBlendMode(layer.BlendMode); cssBlend != "" {
			styles = append(styles, "mix-blend-mode:"+cssBlend)
		}
		if len(styles) > 0 {
			attrs = append(attrs, "style", strings.Join(styles, ";"))
		}
		doc.start("g", attrs...)
		if rasterizeLayer {
			part, err := svgRasterizedLayer(ctx, doc.Encoder, rev, layer)
			if err != nil {
				return report, err
			}
			if part.Embedded {
				report.RasterizedParts = append(report.RasterizedParts, part)
			}
			doc.end("g")
			if doc.err != nil {
				return report, doc.err
			}
			continue
		}
		emitVectorOp := func(op Operation) error {
			d, isNativeStroke, err := svgPathData(op.Path, op.Stroke)
			if err != nil {
				return err
			}
			paint := op.Color
			if op.Gradient != nil {
				paint = "url(#" + gradIDs[gradientCacheKey(op.Gradient)] + ")"
			}
			var pathAttrs []string
			if isNativeStroke {
				capAttr := op.StrokeCap
				if capAttr == "" {
					capAttr = StrokeCapRound
				}
				joinAttr := op.StrokeJoin
				if joinAttr == "" {
					joinAttr = StrokeJoinRound
				}
				pathAttrs = []string{
					"data-mark-id", op.ID, "d", d, "fill", "none",
					"stroke", paint,
					"stroke-width", strconv.FormatFloat(float64(op.Stroke), 'g', -1, 32),
					"stroke-linecap", capAttr, "stroke-linejoin", joinAttr,
				}
				if len(op.StrokeDash) > 0 {
					parts := make([]string, len(op.StrokeDash))
					for i, v := range op.StrokeDash {
						parts[i] = strconv.FormatFloat(float64(v), 'g', -1, 32)
					}
					pathAttrs = append(pathAttrs, "stroke-dasharray", strings.Join(parts, " "))
				}
				if opacity := op.opacity(); opacity != 65535 {
					pathAttrs = append(pathAttrs, "stroke-opacity", strconv.FormatFloat(float64(opacity)/65535, 'f', -1, 64))
				}
			} else {
				fillRule := op.FillRule
				if fillRule == "" {
					fillRule = FillRuleNonZero
				}
				pathAttrs = []string{"data-mark-id", op.ID, "d", d, "fill", paint, "fill-rule", fillRule}
				if opacity := op.opacity(); opacity != 65535 {
					pathAttrs = append(pathAttrs, "fill-opacity", strconv.FormatFloat(float64(opacity)/65535, 'f', -1, 64))
				}
			}
			if cssBlend := svgMixBlendMode(op.BlendMode); cssBlend != "" {
				pathAttrs = append(pathAttrs, "style", "mix-blend-mode:"+cssBlend)
			}
			if op.BlurRadius > 0 {
				pathAttrs = append(pathAttrs, "filter", "url(#"+blurIDs[op.BlurRadius]+")")
			}

			var allClips []string
			if op.ClipPath != "" {
				allClips = append(allClips, clipIDs[op.ClipPath])
			}
			for _, cp := range op.ClipPaths {
				allClips = append(allClips, clipIDs[cp])
			}

			// Preserve exact flat <path> output when there is at most one clip and no blur.
			if len(allClips) <= 1 && op.BlurRadius == 0 {
				if len(allClips) == 1 {
					pathAttrs = append(pathAttrs, "clip-path", "url(#"+allClips[0]+")")
				}
				if len(op.OcclusionPaths) != 0 {
					pathAttrs = append(pathAttrs, "mask", "url(#"+maskIDs[occlusionKey("", op.OcclusionPaths)]+")")
				}
				doc.element("path", pathAttrs...)
			} else {
				// Nest clip/occlusion groups outside the blurred/multi-clipped path so blur stays crisply inside clips.
				wrappers := 0
				if len(op.OcclusionPaths) != 0 {
					doc.start("g", "mask", "url(#"+maskIDs[occlusionKey("", op.OcclusionPaths)]+")")
					wrappers++
				}
				for _, cid := range allClips {
					doc.start("g", "clip-path", "url(#"+cid+")")
					wrappers++
				}
				doc.element("path", pathAttrs...)
				for range wrappers {
					doc.end("g")
				}
			}
			report.VectorCount++
			return nil
		}
		for _, op := range ops {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			if needsRaster, isEmpty := svgOpNeedsRaster(op); needsRaster {
				if !isEmpty {
					part, err := svgStamp(ctx, doc.Encoder, &pass, op, layer.ID, rev.Width, rev.Height)
					if err != nil {
						return report, err
					}
					if part.Embedded {
						report.RasterizedParts = append(report.RasterizedParts, part)
					}
				}
			} else if op.Symbol != nil {
				symAttrs := []string{"data-mark-id", op.ID, "data-symbol-id", op.Symbol.SymbolID}
				if opacity := op.opacity(); opacity != 65535 {
					symAttrs = append(symAttrs, "opacity", strconv.FormatFloat(float64(opacity)/65535, 'f', -1, 64))
				}
				if cssBlend := svgMixBlendMode(op.BlendMode); cssBlend != "" {
					symAttrs = append(symAttrs, "style", "mix-blend-mode:"+cssBlend)
				}
				if op.BlurRadius > 0 {
					symAttrs = append(symAttrs, "filter", "url(#"+blurIDs[op.BlurRadius]+")")
				}
				doc.start("g", symAttrs...)
				for _, inst := range op.Symbol.Instances {
					if instOp := inst.opacity(); instOp == 0 {
						continue
					}
					hasInstOp := inst.opacity() < 65535
					if hasInstOp {
						doc.start("g", "opacity", strconv.FormatFloat(float64(inst.opacity())/65535, 'f', -1, 64))
					}
					for _, subOp := range op.SymbolOps {
						tOp, err := transformOperationForInstance(subOp, inst)
						if err != nil {
							return report, err
						}
						if err := emitVectorOp(tOp); err != nil {
							return report, err
						}
					}
					if hasInstOp {
						doc.end("g")
					}
				}
				doc.end("g")
			} else if op.isCompositeVector() {
				var allClips []string
				if op.ClipPath != "" {
					allClips = append(allClips, clipIDs[op.ClipPath])
				}
				for _, cp := range op.ClipPaths {
					allClips = append(allClips, clipIDs[cp])
				}
				wrappers := 0
				if len(op.OcclusionPaths) != 0 {
					doc.start("g", "mask", "url(#"+maskIDs[occlusionKey("", op.OcclusionPaths)]+")")
					wrappers++
				}
				for _, cid := range allClips {
					doc.start("g", "clip-path", "url(#"+cid+")")
					wrappers++
				}
				grpAttrs := []string{"data-mark-id", op.ID}
				if opacity := op.opacity(); opacity != 65535 {
					grpAttrs = append(grpAttrs, "opacity", strconv.FormatFloat(float64(opacity)/65535, 'f', -1, 64))
				}
				if cssBlend := svgMixBlendMode(op.BlendMode); cssBlend != "" {
					grpAttrs = append(grpAttrs, "style", "mix-blend-mode:"+cssBlend)
				}
				if op.BlurRadius > 0 {
					grpAttrs = append(grpAttrs, "filter", "url(#"+blurIDs[op.BlurRadius]+")")
				}
				doc.start("g", grpAttrs...)
				for _, subOp := range op.compositeVectorSubOps() {
					if err := emitVectorOp(subOp); err != nil {
						return report, err
					}
				}
				doc.end("g")
				for range wrappers {
					doc.end("g")
				}
			} else {
				if err := emitVectorOp(op); err != nil {
					return report, err
				}
			}
			if doc.err != nil {
				return report, doc.err
			}
		}
		doc.end("g")
	}
	doc.end("svg")
	if doc.err != nil {
		return report, doc.err
	}
	return report, enc.Flush()
}

func svgLayerNeedsRaster(rev Revision, layer Layer, groupsByID map[string]LayerGroup) (bool, string) {
	if layer.BlendMode == BlendErase || layer.hasEraseMark() {
		return true, "erase blend mode"
	}
	if layer.hasSmudgeMark() {
		return true, "smudge brush"
	}
	if !layer.ColorAdjust.IsZero() {
		return true, "color_adjust"
	}
	if !layer.LineartTint.IsZero() {
		return true, "lineart_tint"
	}
	if layer.Symmetry != nil {
		return true, "symmetry"
	}
	if layer.Warp != nil {
		return true, "warp"
	}
	if len(layer.Effects) > 0 {
		return true, "effects"
	}
	if layer.Mask != nil {
		return true, "alpha mask"
	}
	if effCS := effectiveColorSpaceForLayer(layer, groupsByID, rev.Brief.ColorSpace); effCS != "" && effCS != ColorSpaceSRGB {
		return true, "non-srgb color_space"
	}
	for _, gid := range groupChain(layer.Group, groupsByID) {
		g := groupsByID[gid]
		if g.BlendMode == BlendErase || g.hasPostProcess() {
			return true, "group post-processing"
		}
	}
	return false, ""
}

func svgOpNeedsRaster(op Operation) (needsRaster bool, isEmpty bool) {
	if op.BrushTexture != nil {
		return true, false
	}
	if op.isDryStamp() || len(op.PressureSpans) > 0 {
		return true, len(op.DryGrains) == 0 && len(op.PressureSpans) == 0
	}
	if op.Smudge != nil || op.Pattern != nil || len(op.StampOps) > 0 || op.StampImage != nil {
		return true, false
	}
	if op.Image != nil {
		return true, false
	}
	if op.Mask != nil || !op.ColorAdjust.IsZero() || len(op.Effects) > 0 || op.Symmetry != nil || op.Warp != nil {
		return true, false
	}
	if op.Gradient != nil {
		if op.Gradient.Kind == GradientConic || op.Gradient.Kind == GradientMesh || op.Gradient.AlongStroke ||
			(op.Gradient.ColorSpace != "" && op.Gradient.ColorSpace != GradientSpaceSRGB) {
			return true, false
		}
	}
	if op.ArtBrush != nil {
		if len(op.ArtBrushOps) == 0 {
			return true, true
		}
		for _, subOp := range op.ArtBrushOps {
			if nr, _ := svgOpNeedsRaster(subOp); nr {
				return true, false
			}
		}
	}
	if op.PathBlend != nil {
		if len(op.BlendSteps) == 0 {
			return true, true
		}
	}
	if op.Symbol != nil {
		if len(op.SymbolOps) == 0 {
			return true, true
		}
		for _, inst := range op.Symbol.Instances {
			if inst.Tint != "" {
				return true, false
			}
		}
		for _, subOp := range op.SymbolOps {
			if nr, _ := svgOpNeedsRaster(subOp); nr {
				return true, false
			}
		}
	}
	return false, false
}

// CheckExportLayer excludes drawing aids from deliverables even when selected.
func (rev Revision) CheckExportLayer(id string) error {
	if id == "" {
		return nil
	}
	object, err := rev.ScopeObject(Scope{Kind: "layer", ID: id})
	if err != nil {
		return err
	}
	if object.ReferenceOnly {
		return fmt.Errorf("E_EXPORT_SCOPE: layer %q is reference-only", id)
	}
	return nil
}

func svgRasterizedLayer(ctx context.Context, enc *xml.Encoder, rev Revision, layer Layer) (SVGRasterizedPart, error) {
	markID := layer.ID
	for _, m := range layer.Marks {
		if m.BlendMode == BlendErase {
			markID = m.ID
			break
		}
	}
	part := SVGRasterizedPart{LayerID: layer.ID, MarkID: markID}
	isolated, err := renderLayerIsolatedAtScale(ctx, rev, layer.ID, 1)
	if err != nil {
		return part, err
	}
	bounds := alphaBounds(isolated)
	if bounds.Empty() {
		return part, nil
	}
	part.Bounds = [4]int{bounds.Min.X, bounds.Min.Y, bounds.Dx(), bounds.Dy()}
	var pngBuf bytes.Buffer
	if err := EncodePNG(&pngBuf, isolated.SubImage(bounds)); err != nil {
		return part, err
	}
	doc := svgXML{Encoder: enc}
	doc.element("image", "data-layer-raster", layer.ID, "x", strconv.Itoa(bounds.Min.X), "y", strconv.Itoa(bounds.Min.Y),
		"width", strconv.Itoa(bounds.Dx()), "height", strconv.Itoa(bounds.Dy()), "preserveAspectRatio", "none",
		"xlink:href", "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pngBuf.Bytes()))
	if doc.err != nil {
		return part, doc.err
	}
	part.PNGDigest = fmt.Sprintf("%x", sha256.Sum256(pngBuf.Bytes()))
	part.Embedded = true
	return part, nil
}

func svgStamp(ctx context.Context, enc *xml.Encoder, pass *rasterPass, op Operation, layerID string, width, height int) (SVGRasterizedPart, error) {
	part := SVGRasterizedPart{LayerID: layerID, MarkID: op.ID}
	canvas := image.NewRGBA64(image.Rect(0, 0, width, height))
	if err := pass.drawOperation(ctx, canvas, op); err != nil {
		return part, err
	}
	isolated, err := toStraightAlpha(ctx, canvas)
	if err != nil {
		return part, err
	}
	bounds := alphaBounds(isolated)
	if bounds.Empty() {
		return part, nil
	}
	part.Bounds = [4]int{bounds.Min.X, bounds.Min.Y, bounds.Dx(), bounds.Dy()}
	var png bytes.Buffer
	if err := EncodePNG(&png, isolated.SubImage(bounds)); err != nil {
		return part, err
	}
	doc := svgXML{Encoder: enc}
	doc.element("image", "data-mark-id", op.ID, "x", strconv.Itoa(bounds.Min.X), "y", strconv.Itoa(bounds.Min.Y),
		"width", strconv.Itoa(bounds.Dx()), "height", strconv.Itoa(bounds.Dy()), "preserveAspectRatio", "none",
		"xlink:href", "data:image/png;base64,"+base64.StdEncoding.EncodeToString(png.Bytes()))
	if doc.err != nil {
		return part, doc.err
	}
	part.PNGDigest = fmt.Sprintf("%x", sha256.Sum256(png.Bytes()))
	part.Embedded = true
	return part, nil
}

type svgXML struct {
	*xml.Encoder
	err error
}

func (s *svgXML) start(name string, attributes ...string) {
	if s.err != nil {
		return
	}
	start := xml.StartElement{Name: xml.Name{Local: name}}
	for i := 0; i < len(attributes); i += 2 {
		start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: attributes[i]}, Value: attributes[i+1]})
	}
	s.err = s.EncodeToken(start)
}

func (s *svgXML) end(name string) {
	if s.err == nil {
		s.err = s.EncodeToken(xml.EndElement{Name: xml.Name{Local: name}})
	}
}

func (s *svgXML) element(name string, attributes ...string) {
	s.start(name, attributes...)
	s.end(name)
}

type svgLimitWriter struct {
	writer    io.Writer
	remaining int
}

func (w *svgLimitWriter) Write(data []byte) (int, error) {
	if len(data) > w.remaining {
		return 0, fmt.Errorf("E_RESOURCE_LIMIT: SVG exceeds %d bytes", MaxSVGBytes)
	}
	n, err := w.writer.Write(data)
	w.remaining -= n
	return n, err
}

type svgPath struct {
	data strings.Builder
	err  error
}

func (p *svgPath) append(text string) {
	if p.err != nil {
		return
	}
	if p.data.Len()+len(text) > MaxSVGBytes {
		p.err = fmt.Errorf("E_RESOURCE_LIMIT: SVG path exceeds %d bytes", MaxSVGBytes)
		return
	}
	p.data.WriteString(text)
}

func (p *svgPath) point(x, y float32) {
	var data [128]byte
	numbers := strconv.AppendFloat(data[:0], float64(x), 'g', -1, 32)
	numbers = append(numbers, ' ')
	numbers = strconv.AppendFloat(numbers, float64(y), 'g', -1, 32)
	p.append(" ")
	p.append(string(numbers))
}

func (p *svgPath) MoveTo(x, y float32) {
	p.append(" M")
	p.point(x, y)
}

func (p *svgPath) LineTo(x, y float32) {
	p.append(" L")
	p.point(x, y)
}

func (p *svgPath) ClosePath() { p.append(" Z") }

func hasZeroLengthSubpath(segments []segment) bool {
	var start, pen point
	inSubpath := false
	moved := false
	for _, seg := range segments {
		switch seg.kind {
		case "M":
			if inSubpath && !moved {
				return true
			}
			start, pen = seg.points[0], seg.points[0]
			inSubpath = true
			moved = false
		case "L":
			if seg.points[0] != pen {
				moved = true
			}
			pen = seg.points[0]
		case "Q":
			if seg.points[0] != pen || seg.points[1] != pen {
				moved = true
			}
			pen = seg.points[1]
		case "C":
			if seg.points[0] != pen || seg.points[1] != pen || seg.points[2] != pen {
				moved = true
			}
			pen = seg.points[2]
		case "Z":
			if pen != start {
				moved = true
			}
			if !moved {
				return true
			}
			inSubpath = false
		}
	}
	return inSubpath && !moved
}

func svgPathData(path string, stroke float32) (string, bool, error) {
	segments, err := parseContours(path, stroke > 0)
	if err != nil {
		return "", false, err
	}
	var p svgPath
	if stroke > 0 && hasZeroLengthSubpath(segments) {
		strokeContours(&p, segments, stroke/2)
		return strings.TrimSpace(p.data.String()), false, p.err
	}
	for _, seg := range segments {
		p.append(" " + seg.kind)
		switch seg.kind {
		case "C":
			p.point(seg.points[0].x, seg.points[0].y)
			p.point(seg.points[1].x, seg.points[1].y)
			p.point(seg.points[2].x, seg.points[2].y)
		case "Q":
			p.point(seg.points[0].x, seg.points[0].y)
			p.point(seg.points[1].x, seg.points[1].y)
		case "M", "L":
			p.point(seg.points[0].x, seg.points[0].y)
		}
	}
	return strings.TrimSpace(p.data.String()), stroke > 0, p.err
}
