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

	// Stage clip definitions before drawing and reject unsupported paint before
	// writing any SVG bytes. Clip identifiers follow first-use order.
	clipIDs := make(map[string]string)
	var clipPaths []string
	maskIDs := make(map[string]string)
	var masks [][]string
	index := 0
	for _, layer := range rev.Layers {
		ops := rev.Frozen[index : index+len(layer.Marks)]
		index += len(layer.Marks)
		if !selectsLayer(layer, layerID) {
			continue
		}
		for _, op := range ops {
			if op.isDryStamp() {
				if profile == SVGStrictVector && len(op.DryGrains) != 0 {
					return report, fmt.Errorf("E_SVG_RASTER_REQUIRED: drawing %q in layer %q requires the hybrid profile", op.ID, layer.ID)
				}
				continue
			}
			if op.ClipPath != "" && clipIDs[op.ClipPath] == "" {
				clipPaths = append(clipPaths, op.ClipPath)
				clipIDs[op.ClipPath] = "clip-" + strconv.Itoa(len(clipPaths))
			}
			if len(op.OcclusionPaths) != 0 {
				key := occlusionKey("", op.OcclusionPaths)
				if maskIDs[key] == "" {
					masks = append(masks, op.OcclusionPaths)
					maskIDs[key] = "occlusion-" + strconv.Itoa(len(masks))
				}
			}
		}
	}

	width, height := strconv.Itoa(rev.Width), strconv.Itoa(rev.Height)
	enc := xml.NewEncoder(&svgLimitWriter{writer: w, remaining: MaxSVGBytes})
	enc.Indent("", "  ")
	doc := svgXML{Encoder: enc}
	doc.start("svg", "xmlns", "http://www.w3.org/2000/svg", "xmlns:xlink", "http://www.w3.org/1999/xlink",
		"width", width, "height", height, "viewBox", "0 0 "+width+" "+height,
		"version", "1.1", "color-interpolation", "sRGB")
	if len(clipPaths)+len(masks) != 0 {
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
	if len(clipPaths)+len(masks) != 0 {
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
		attrs := []string{"data-layer-id", layer.ID, "aria-label", layer.Name}
		if layer.VariantGroup != "" {
			attrs = append(attrs, "data-variant-group", layer.VariantGroup, "data-variant-name", layer.VariantName)
		}
		if layer.Alternate && layerID == "" {
			attrs = append(attrs, "style", "display:none")
		}
		doc.start("g", attrs...)
		for _, op := range ops {
			if err := ctx.Err(); err != nil {
				return report, err
			}
			if op.isDryStamp() {
				if len(op.DryGrains) != 0 {
					part, err := svgStamp(ctx, doc.Encoder, &pass, op, layer.ID, rev.Width, rev.Height)
					if err != nil {
						return report, err
					}
					report.RasterizedParts = append(report.RasterizedParts, part)
				}
			} else {
				d, isNativeStroke, err := svgPathData(op.Path, op.Stroke)
				if err != nil {
					return report, err
				}
				var attrs []string
				if isNativeStroke {
					attrs = []string{
						"data-mark-id", op.ID, "d", d, "fill", "none",
						"stroke", op.Color,
						"stroke-width", strconv.FormatFloat(float64(op.Stroke), 'g', -1, 32),
						"stroke-linecap", "round", "stroke-linejoin", "round",
					}
					if opacity := op.opacity(); opacity != 65535 {
						attrs = append(attrs, "stroke-opacity", strconv.FormatFloat(float64(opacity)/65535, 'f', -1, 64))
					}
				} else {
					attrs = []string{"data-mark-id", op.ID, "d", d, "fill", op.Color, "fill-rule", "nonzero"}
					if opacity := op.opacity(); opacity != 65535 {
						attrs = append(attrs, "fill-opacity", strconv.FormatFloat(float64(opacity)/65535, 'f', -1, 64))
					}
				}
				if id := clipIDs[op.ClipPath]; id != "" {
					attrs = append(attrs, "clip-path", "url(#"+id+")")
				}
				if len(op.OcclusionPaths) != 0 {
					attrs = append(attrs, "mask", "url(#"+maskIDs[occlusionKey("", op.OcclusionPaths)]+")")
				}
				doc.element("path", attrs...)
				report.VectorCount++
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
