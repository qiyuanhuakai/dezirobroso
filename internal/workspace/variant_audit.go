package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"slices"

	"dezirobroso/internal/pilot"
)

type VariantAuditOptions struct {
	Revision string
	Group    string
	OutDir   string
}

type VariantAuditFinding struct {
	Severity string `json:"severity"` // "warn" or "fail"
	Code     string `json:"code"`
	Message  string `json:"message"`
}

type VariantPairMetrics struct {
	Group                string                `json:"group"`
	Default              string                `json:"default"`
	Variant              string                `json:"variant"`
	Status               string                `json:"status"` // "pass", "warn", "fail"
	ConsistencyScore     float64               `json:"consistency_score"`
	SocketIoU            float64               `json:"socket_iou"`
	SocketEdgeShiftPx    float64               `json:"socket_edge_shift_px"`
	ActiveWidthRatio     float64               `json:"active_width_ratio"`
	ActiveHeightRatio    float64               `json:"active_height_ratio"`
	ActiveAreaRatio      float64               `json:"active_area_ratio"`
	MedialThicknessRatio float64               `json:"medial_thickness_ratio,omitempty"`
	CentroidShiftPx      float64               `json:"centroid_shift_px"`
	BaseColorDeltaRGB    float64               `json:"base_color_delta_rgb"`
	LuminanceP50Diff     float64               `json:"luminance_p50_diff"`
	ShadeAreaRatioDef    float64               `json:"shade_area_ratio_default"`
	ShadeAreaRatioVar    float64               `json:"shade_area_ratio_variant"`
	LineartDensityDef    float64               `json:"lineart_density_default"`
	LineartDensityVar    float64               `json:"lineart_density_variant"`
	MeanStrokePxDef      float64               `json:"mean_stroke_px_default"`
	MeanStrokePxVar      float64               `json:"mean_stroke_px_variant"`
	SolidityDefault      float64               `json:"solidity_default"`
	SolidityVariant      float64               `json:"solidity_variant"`
	InteriorDetailDef    float64               `json:"interior_detail_default"`
	InteriorDetailVar    float64               `json:"interior_detail_variant"`
	ContourDistP90Px     float64               `json:"contour_dist_p90_px"`
	ActiveBBox           [4]int                `json:"active_bbox"`
	Findings             []VariantAuditFinding `json:"findings,omitempty"`
}

type VariantAuditReport struct {
	Status     string               `json:"status"`
	ProjectID  string               `json:"project_id,omitempty"`
	RevisionID string               `json:"revision_id"`
	Pairs      []VariantPairMetrics `json:"pairs"`
	BoardPath  string               `json:"board_path,omitempty"`
	ReportPath string               `json:"report_path,omitempty"`
}

func renderLayerSubset(ctx context.Context, rev pilot.Revision, layerIDs []string, mode string) (*image.NRGBA, error) {
	keep := make(map[string]bool, len(layerIDs))
	for _, id := range layerIDs {
		keep[id] = true
	}
	sub := rev
	sub.Layers = slices.Clone(rev.Layers)
	for i := range sub.Layers {
		sub.Layers[i].Alternate = !keep[sub.Layers[i].ID]
	}
	return pilot.RenderAtScale(ctx, sub, mode, "", 1)
}

func baseFillRGB(baseImg, lineImg *image.NRGBA, rect image.Rectangle) [3]float64 {
	b := rect.Intersect(baseImg.Bounds())
	var sr, sg, sb float64
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		ob := (y - baseImg.Bounds().Min.Y) * baseImg.Stride
		ol := (y - lineImg.Bounds().Min.Y) * lineImg.Stride
		for x := b.Min.X; x < b.Max.X; x++ {
			i := (x - baseImg.Bounds().Min.X) * 4
			// Sample opaque interior base fill strictly excluding lineart stroke pixels!
			if baseImg.Pix[ob+i+3] >= 240 && lineImg.Pix[ol+i+3] < 24 {
				sr += float64(baseImg.Pix[ob+i])
				sg += float64(baseImg.Pix[ob+i+1])
				sb += float64(baseImg.Pix[ob+i+2])
				n++
			}
		}
	}
	if n == 0 {
		_, _, _, _, _, _, _, _, fallback, _, _ := regionStats(baseImg, rect)
		return fallback
	}
	return [3]float64{sr / float64(n), sg / float64(n), sb / float64(n)}
}

type pt2 struct{ x, y int }

func convexHullArea(pts []pt2) float64 {
	if len(pts) < 3 {
		return 0
	}
	slices.SortFunc(pts, func(a, b pt2) int {
		if a.x != b.x {
			return a.x - b.x
		}
		return a.y - b.y
	})
	cross := func(o, a, b pt2) int {
		return (a.x-o.x)*(b.y-o.y) - (a.y-o.y)*(b.x-o.x)
	}
	lower := make([]pt2, 0, len(pts))
	for _, p := range pts {
		for len(lower) >= 2 && cross(lower[len(lower)-2], lower[len(lower)-1], p) <= 0 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, p)
	}
	upper := make([]pt2, 0, len(pts))
	for i := len(pts) - 1; i >= 0; i-- {
		p := pts[i]
		for len(upper) >= 2 && cross(upper[len(upper)-2], upper[len(upper)-1], p) <= 0 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, p)
	}
	hull := append(lower[:len(lower)-1], upper[:len(upper)-1]...)
	area2 := 0
	for i := range hull {
		j := (i + 1) % len(hull)
		area2 += hull[i].x*hull[j].y - hull[j].x*hull[i].y
	}
	if area2 < 0 {
		area2 = -area2
	}
	return 0.5 * float64(area2)
}

// anatomyShapeStats computes silhouette solidity (area / convex_hull_area — catches featureless blobby fists!),
// interior detail ratio (interior crease/lineart strictly >=3px inside silhouette), and boundary points.
func anatomyShapeStats(fullImg, lineImg *image.NRGBA, rect image.Rectangle) (solidity, interiorDetail float64, boundary []pt2) {
	b := rect.Intersect(fullImg.Bounds())
	w, h := b.Dx(), b.Dy()
	if w <= 2 || h <= 2 {
		return 1.0, 0.0, nil
	}
	mask := make([]bool, w*h)
	area := 0
	for y := 0; y < h; y++ {
		off := (b.Min.Y + y - fullImg.Bounds().Min.Y) * fullImg.Stride
		for x := 0; x < w; x++ {
			if fullImg.Pix[off+(b.Min.X+x-fullImg.Bounds().Min.X)*4+3] > 20 {
				mask[y*w+x] = true
				area++
			}
		}
	}
	if area < 10 {
		return 1.0, 0.0, nil
	}
	// Extract boundary points for convex hull & contour distance, and eroded interior (>=3px inside) for crease detail.
	interiorN, interiorLine := 0, 0
	for y := 0; y < h; y++ {
		offL := (b.Min.Y + y - lineImg.Bounds().Min.Y) * lineImg.Stride
		for x := 0; x < w; x++ {
			if !mask[y*w+x] {
				continue
			}
			isEdge := x == 0 || y == 0 || x == w-1 || y == h-1 ||
				!mask[y*w+(x-1)] || !mask[y*w+(x+1)] || !mask[(y-1)*w+x] || !mask[(y+1)*w+x]
			if isEdge {
				boundary = append(boundary, pt2{b.Min.X + x, b.Min.Y + y})
				continue
			}
			// Check 3px erosion for interior crease detail (excludes outer contour stroke!)
			if x >= 3 && y >= 3 && x < w-3 && y < h-3 &&
				mask[y*w+(x-3)] && mask[y*w+(x+3)] && mask[(y-3)*w+x] && mask[(y+3)*w+x] &&
				mask[(y-2)*w+(x-2)] && mask[(y+2)*w+(x+2)] && mask[(y-2)*w+(x+2)] && mask[(y+2)*w+(x-2)] {
				interiorN++
				if lineImg.Pix[offL+(b.Min.X+x-lineImg.Bounds().Min.X)*4+3] > 32 {
					interiorLine++
				}
			}
		}
	}
	hullArea := convexHullArea(boundary)
	if hullArea > 1 {
		solidity = float64(area) / hullArea
		if solidity > 1.0 {
			solidity = 1.0
		}
	}
	if interiorN > 0 {
		interiorDetail = float64(interiorLine) / float64(interiorN)
	}
	return
}

// contourDistP90 measures the 90th-percentile nearest-neighbor distance (in px) from variant boundary to default boundary.
// High values warn that a naive crossfade without correspondence morphing will produce double-contour ghosting!
func contourDistP90(a, b []pt2) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	dists := make([]float64, 0, len(a))
	step := max(1, len(a)/300)
	stepB := max(1, len(b)/300)
	for i := 0; i < len(a); i += step {
		pa := a[i]
		best2 := 1e18
		for j := 0; j < len(b); j += stepB {
			dx := float64(pa.x - b[j].x)
			dy := float64(pa.y - b[j].y)
			d2 := dx*dx + dy*dy
			if d2 < best2 {
				best2 = d2
			}
		}
		dists = append(dists, math.Sqrt(best2))
	}
	slices.Sort(dists)
	return dists[(len(dists)*9)/10]
}

func alphaBBox(img *image.NRGBA) (image.Rectangle, int) {
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		off := (y - b.Min.Y) * img.Stride
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.Pix[off+(x-b.Min.X)*4+3] > 12 {
				count++
				if x < minX {
					minX = x
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y < minY {
					minY = y
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}
	if count == 0 {
		return image.Rectangle{}, 0
	}
	return image.Rect(minX, minY, maxX, maxY), count
}

func diffBBox(a, b *image.NRGBA) image.Rectangle {
	bounds := a.Bounds()
	minX, minY := bounds.Max.X, bounds.Max.Y
	maxX, maxY := bounds.Min.X, bounds.Min.Y
	found := false
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		oa := (y - bounds.Min.Y) * a.Stride
		ob := (y - bounds.Min.Y) * b.Stride
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			i := (x - bounds.Min.X) * 4
			dr := absInt(int(a.Pix[oa+i]) - int(b.Pix[ob+i]))
			dg := absInt(int(a.Pix[oa+i+1]) - int(b.Pix[ob+i+1]))
			db := absInt(int(a.Pix[oa+i+2]) - int(b.Pix[ob+i+2]))
			da := absInt(int(a.Pix[oa+i+3]) - int(b.Pix[ob+i+3]))
			if dr > 10 || dg > 10 || db > 10 || da > 16 {
				found = true
				if x < minX {
					minX = x
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y < minY {
					minY = y
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}
	if !found {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX, maxY)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// variantMedialDiameter computes rotation-invariant limb/part shaft thickness via Chamfer 3-4 distance transform.
func variantMedialDiameter(img *image.NRGBA, rect image.Rectangle) float64 {
	b := rect.Intersect(img.Bounds())
	w, h := b.Dx(), b.Dy()
	if w < 6 || h < 6 {
		return 0
	}
	const inf = 1 << 20
	dist := make([]int, w*h)
	for y := 0; y < h; y++ {
		off := (b.Min.Y + y - img.Bounds().Min.Y) * img.Stride
		for x := 0; x < w; x++ {
			if img.Pix[off+(b.Min.X+x-img.Bounds().Min.X)*4+3] > 24 {
				dist[y*w+x] = inf
			}
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			v := dist[i]
			if v == 0 {
				continue
			}
			if x > 0 && dist[i-1]+3 < v {
				v = dist[i-1] + 3
			}
			if y > 0 && dist[i-w]+3 < v {
				v = dist[i-w] + 3
			}
			if x > 0 && y > 0 && dist[i-w-1]+4 < v {
				v = dist[i-w-1] + 4
			}
			if x+1 < w && y > 0 && dist[i-w+1]+4 < v {
				v = dist[i-w+1] + 4
			}
			dist[i] = v
		}
	}
	for y := h - 1; y >= 0; y-- {
		for x := w - 1; x >= 0; x-- {
			i := y*w + x
			v := dist[i]
			if v == 0 {
				continue
			}
			if x+1 < w && dist[i+1]+3 < v {
				v = dist[i+1] + 3
			}
			if y+1 < h && dist[i+w]+3 < v {
				v = dist[i+w] + 3
			}
			if x+1 < w && y+1 < h && dist[i+w+1]+4 < v {
				v = dist[i+w+1] + 4
			}
			if x > 0 && y+1 < h && dist[i+w-1]+4 < v {
				v = dist[i+w-1] + 4
			}
			dist[i] = v
		}
	}
	var radii []float64
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			v := dist[i]
			if v < 6 {
				continue
			}
			if v >= dist[i-1] && v >= dist[i+1] && v >= dist[i-w] && v >= dist[i+w] {
				radii = append(radii, float64(v)/3.0)
			}
		}
	}
	if len(radii) < 4 {
		return 0
	}
	slices.Sort(radii)
	return 2.0 * radii[len(radii)/2]
}

func regionStats(img *image.NRGBA, rect image.Rectangle) (area int, maxRowW float64, minX, maxX, minY, maxY int, cx, cy float64, meanRGB [3]float64, lumP50 float64, shadeRatio float64) {
	b := rect.Intersect(img.Bounds())
	minX, minY = b.Max.X, b.Max.Y
	maxX, maxY = b.Min.X, b.Min.Y
	var lums []float64
	var sumR, sumG, sumB float64
	rowWidths := make([]float64, 0, b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		off := (y - img.Bounds().Min.Y) * img.Stride
		rMin, rMax := b.Max.X, b.Min.X
		for x := b.Min.X; x < b.Max.X; x++ {
			p := off + (x-img.Bounds().Min.X)*4
			a := img.Pix[p+3]
			if a > 20 {
				r, g, bl := float64(img.Pix[p]), float64(img.Pix[p+1]), float64(img.Pix[p+2])
				area++
				cx += float64(x)
				cy += float64(y)
				sumR += r
				sumG += g
				sumB += bl
				lums = append(lums, 0.299*r+0.587*g+0.114*bl)
				if x < rMin {
					rMin = x
				}
				if x+1 > rMax {
					rMax = x + 1
				}
				if x < minX {
					minX = x
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y < minY {
					minY = y
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
		if rMax > rMin {
			rowWidths = append(rowWidths, float64(rMax-rMin))
		}
	}
	if area == 0 {
		return
	}
	cx /= float64(area)
	cy /= float64(area)
	meanRGB = [3]float64{sumR / float64(area), sumG / float64(area), sumB / float64(area)}
	slices.Sort(lums)
	lumP50 = lums[len(lums)/2]
	// Pixels noticeably darker than p75 highlight/base luminance represent shading + crease depth.
	lumP75 := lums[(len(lums)*3)/4]
	shaded := 0
	for _, l := range lums {
		if l < lumP75-10.0 {
			shaded++
		}
	}
	shadeRatio = float64(shaded) / float64(area)
	if len(rowWidths) > 0 {
		slices.Sort(rowWidths)
		// 90th-percentile horizontal cross-section width robustly captures palm/part thickness without single-pixel tip noise.
		maxRowW = rowWidths[(len(rowWidths)*9)/10]
	}
	return
}

func layerStrokeStats(rev pilot.Revision, layerIDs []string) (meanStroke float64, shadeMarkCount int) {
	keep := make(map[string]bool, len(layerIDs))
	for _, id := range layerIDs {
		keep[id] = true
	}
	var strokeSum float64
	strokeN := 0
	for _, lay := range rev.Layers {
		if !keep[lay.ID] {
			continue
		}
		for _, m := range lay.Marks {
			if m.Stage == pilot.Shade {
				shadeMarkCount++
			}
			if m.Stage == pilot.Lineart && m.Stroke > 0 && m.Stroke <= 2.5 {
				strokeSum += float64(m.Stroke)
				strokeN++
			}
		}
	}
	if strokeN > 0 {
		meanStroke = strokeSum / float64(strokeN)
	}
	return
}

func socketMetrics(defImg, varImg *image.NRGBA, fullRect, diffRect image.Rectangle) (iou float64, edgeShift float64) {
	// Socket zone: the shared attachment band immediately adjacent to the differing region (e.g. wrist above hand).
	// If diff starts below fullRect.Min.Y+8, inspect the 24px band directly above diffRect.Min.Y;
	// otherwise inspect the top 18% of the union bbox!
	var band image.Rectangle
	if diffRect.Min.Y > fullRect.Min.Y+10 {
		y0 := max(fullRect.Min.Y, diffRect.Min.Y-26)
		y1 := min(fullRect.Max.Y, diffRect.Min.Y+6)
		band = image.Rect(fullRect.Min.X, y0, fullRect.Max.X, y1)
	} else {
		h := max(12, fullRect.Dy()/5)
		band = image.Rect(fullRect.Min.X, fullRect.Min.Y, fullRect.Max.X, min(fullRect.Max.Y, fullRect.Min.Y+h))
	}
	band = band.Intersect(defImg.Bounds())
	inter, union := 0, 0
	shiftSum, shiftRows := 0.0, 0
	for y := band.Min.Y; y < band.Max.Y; y++ {
		od := (y - defImg.Bounds().Min.Y) * defImg.Stride
		ov := (y - varImg.Bounds().Min.Y) * varImg.Stride
		dMin, dMax := band.Max.X, band.Min.X
		vMin, vMax := band.Max.X, band.Min.X
		for x := band.Min.X; x < band.Max.X; x++ {
			da := defImg.Pix[od+(x-defImg.Bounds().Min.X)*4+3] > 20
			va := varImg.Pix[ov+(x-varImg.Bounds().Min.X)*4+3] > 20
			if da && va {
				inter++
			}
			if da || va {
				union++
			}
			if da {
				if x < dMin {
					dMin = x
				}
				if x+1 > dMax {
					dMax = x + 1
				}
			}
			if va {
				if x < vMin {
					vMin = x
				}
				if x+1 > vMax {
					vMax = x + 1
				}
			}
		}
		if dMax > dMin && vMax > vMin {
			shiftSum += 0.5 * (math.Abs(float64(dMin-vMin)) + math.Abs(float64(dMax-vMax)))
			shiftRows++
		}
	}
	if union > 0 {
		iou = float64(inter) / float64(union)
	}
	if shiftRows > 0 {
		edgeShift = shiftSum / float64(shiftRows)
	}
	return
}

func scaleCrop(src *image.NRGBA, crop image.Rectangle, dstW, dstH int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	b := src.Bounds()
	for dy := 0; dy < dstH; dy++ {
		sy := crop.Min.Y + int(float64(dy)*float64(crop.Dy())/float64(dstH))
		if sy < b.Min.Y {
			sy = b.Min.Y
		} else if sy >= b.Max.Y {
			sy = b.Max.Y - 1
		}
		for dx := 0; dx < dstW; dx++ {
			sx := crop.Min.X + int(float64(dx)*float64(crop.Dx())/float64(dstW))
			if sx < b.Min.X {
				sx = b.Min.X
			} else if sx >= b.Max.X {
				sx = b.Max.X - 1
			}
			dst.SetNRGBA(dx, dy, src.NRGBAAt(sx, sy))
		}
	}
	return dst
}

func renderOverlayDiff(defImg, varImg *image.NRGBA, crop image.Rectangle, dstW, dstH int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.NRGBA{18, 16, 26, 255}), image.Point{}, draw.Src)
	b := defImg.Bounds()
	for dy := 0; dy < dstH; dy++ {
		sy := crop.Min.Y + int(float64(dy)*float64(crop.Dy())/float64(dstH))
		if sy < b.Min.Y || sy >= b.Max.Y {
			continue
		}
		for dx := 0; dx < dstW; dx++ {
			sx := crop.Min.X + int(float64(dx)*float64(crop.Dx())/float64(dstW))
			if sx < b.Min.X || sx >= b.Max.X {
				continue
			}
			da := defImg.NRGBAAt(sx, sy).A > 20
			va := varImg.NRGBAAt(sx, sy).A > 20
			switch {
			case da && va:
				// Shared silhouette overlap = soft mint-green
				dst.SetNRGBA(dx, dy, color.NRGBA{96, 210, 155, 255})
			case da && !va:
				// Default-only silhouette = cyan
				dst.SetNRGBA(dx, dy, color.NRGBA{72, 178, 248, 255})
			case !da && va:
				// Variant-only silhouette = magenta (instantly exposes bloat/drift!)
				dst.SetNRGBA(dx, dy, color.NRGBA{248, 92, 168, 255})
			}
		}
	}
	return dst
}

// RunVariantAudit quantitatively audits every pose/sprite-swap variant against its group's default
// across socket alignment, silhouette proportions, skin/color palette, shading depth, and lineart density.
func RunVariantAudit(ctx context.Context, projectPath string, opts VariantAuditOptions) (VariantAuditReport, error) {
	pid, rev, err := loadRevisionForVariant(ctx, projectPath, opts.Revision)
	if err != nil {
		return VariantAuditReport{}, err
	}
	cat := rev.VariantCatalog()
	var groups []pilot.VariantGroupInfo
	for _, g := range cat.Groups {
		if opts.Group == "" || g.Group == opts.Group {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		if opts.Group != "" {
			return VariantAuditReport{}, fmt.Errorf("E_VARIANT: variant group %q not found", opts.Group)
		}
		return VariantAuditReport{}, errors.New("E_VARIANT: project defines no variant groups")
	}

	// Render default full composite once for board generation if OutDir is requested.
	var defComp *image.NRGBA
	if opts.OutDir != "" {
		defComp, err = pilot.RenderDrawingAtScale(ctx, rev, "", 1)
		if err != nil {
			return VariantAuditReport{}, err
		}
	}

	type boardRow struct {
		defComp, varComp, defIso, varIso *image.NRGBA
		crop                             image.Rectangle
	}
	var boardRows []boardRow
	report := VariantAuditReport{
		Status:     "ok",
		ProjectID:  pid,
		RevisionID: rev.ID,
		Pairs:      make([]VariantPairMetrics, 0),
	}

	for _, grp := range groups {
		defIdx := slices.IndexFunc(grp.Options, func(o pilot.VariantOption) bool { return o.Default })
		if defIdx < 0 {
			for _, opt := range grp.Options {
				report.Pairs = append(report.Pairs, VariantPairMetrics{
					Group:            grp.Group,
					Default:          "(none)",
					Variant:          opt.Name,
					Status:           "fail",
					ConsistencyScore: 0,
					Findings: []VariantAuditFinding{{
						Severity: "fail",
						Code:     "FAIL_NO_DEFAULT_VARIANT",
						Message:  fmt.Sprintf("variant group %q (%s) has no default layer bound to it — activating it overlays additively instead of replacing the base limb/part, bypassing consistency checks", grp.Group, opt.Name),
					}},
				})
			}
			continue
		}
		defOpt := grp.Options[defIdx]
		defIso, err := renderLayerSubset(ctx, rev, defOpt.LayerIDs, "full")
		if err != nil {
			return VariantAuditReport{}, err
		}
		defBase, err := renderLayerSubset(ctx, rev, defOpt.LayerIDs, "base")
		if err != nil {
			return VariantAuditReport{}, err
		}
		defLine, err := renderLayerSubset(ctx, rev, defOpt.LayerIDs, "lineart")
		if err != nil {
			return VariantAuditReport{}, err
		}
		defFullBox, _ := alphaBBox(defIso)
		defStroke, _ := layerStrokeStats(rev, defOpt.LayerIDs)

		for _, opt := range grp.Options {
			if opt.Default {
				continue
			}
			varIso, err := renderLayerSubset(ctx, rev, opt.LayerIDs, "full")
			if err != nil {
				return VariantAuditReport{}, err
			}
			varBase, err := renderLayerSubset(ctx, rev, opt.LayerIDs, "base")
			if err != nil {
				return VariantAuditReport{}, err
			}
			varLine, err := renderLayerSubset(ctx, rev, opt.LayerIDs, "lineart")
			if err != nil {
				return VariantAuditReport{}, err
			}
			varFullBox, _ := alphaBBox(varIso)
			unionFull := defFullBox.Union(varFullBox)
			dBox := diffBBox(defIso, varIso)
			if dBox.Empty() {
				dBox = unionFull
			}
			// Expand active region slightly above diff top to include the full palm/part silhouette.
			activeRect := image.Rect(
				max(0, dBox.Min.X-8),
				max(unionFull.Min.Y, dBox.Min.Y-14),
				min(rev.Width, dBox.Max.X+8),
				min(rev.Height, dBox.Max.Y+8),
			)

			sockIoU, sockShift := socketMetrics(defIso, varIso, unionFull, dBox)
			dArea, dRowW, _, _, dMinY, dMaxY, dCX, dCY, _, dLum50, dShade := regionStats(defIso, activeRect)
			vArea, vRowW, _, _, vMinY, vMaxY, vCX, vCY, _, vLum50, vShade := regionStats(varIso, activeRect)
			dBaseRGB := baseFillRGB(defBase, defLine, activeRect)
			vBaseRGB := baseFillRGB(varBase, varLine, activeRect)
			dLineArea, _, _, _, _, _, _, _, _, _, _ := regionStats(defLine, activeRect)
			vLineArea, _, _, _, _, _, _, _, _, _, _ := regionStats(varLine, activeRect)
			varStroke, _ := layerStrokeStats(rev, opt.LayerIDs)
			dSolid, dIntDet, dBnd := anatomyShapeStats(defIso, defLine, activeRect)
			vSolid, vIntDet, vBnd := anatomyShapeStats(varIso, varLine, activeRect)
			cDistP90 := contourDistP90(vBnd, dBnd)
			dMed := variantMedialDiameter(defIso, activeRect)
			vMed := variantMedialDiameter(varIso, activeRect)
			medRatio := 1.0
			if dMed >= 6.0 && vMed >= 4.0 {
				medRatio = vMed / dMed
			}

			wRatio := 1.0
			if dRowW > 1 {
				wRatio = vRowW / dRowW
			}
			hRatio := 1.0
			if dMaxY > dMinY {
				hRatio = float64(vMaxY-vMinY) / float64(dMaxY-dMinY)
			}
			aRatio := 1.0
			if dArea > 1 {
				aRatio = float64(vArea) / float64(dArea)
			}
			cShift := math.Hypot(vCX-dCX, vCY-dCY)
			baseDelta := math.Sqrt(
				(dBaseRGB[0]-vBaseRGB[0])*(dBaseRGB[0]-vBaseRGB[0])+
					(dBaseRGB[1]-vBaseRGB[1])*(dBaseRGB[1]-vBaseRGB[1])+
					(dBaseRGB[2]-vBaseRGB[2])*(dBaseRGB[2]-vBaseRGB[2]),
			) / math.Sqrt(3.0)
			lumDiff := math.Abs(vLum50 - dLum50)
			dLineDens := 0.0
			if dArea > 0 {
				dLineDens = float64(dLineArea) / float64(dArea)
			}
			vLineDens := 0.0
			if vArea > 0 {
				vLineDens = float64(vLineArea) / float64(vArea)
			}

			var findings []VariantAuditFinding
			score := 100.0
			addFinding := func(sev, code, msg string, pen float64) {
				findings = append(findings, VariantAuditFinding{Severity: sev, Code: code, Message: msg})
				score -= pen
			}
			if sockIoU < 0.85 {
				addFinding("fail", "FAIL_SOCKET_IOU", fmt.Sprintf("attachment socket IoU %.3f < 0.85 (visible seam jump on swap)", sockIoU), 28)
			} else if sockIoU < 0.92 {
				addFinding("warn", "WARN_SOCKET_IOU", fmt.Sprintf("attachment socket IoU %.3f < 0.92", sockIoU), 10)
			}
			if sockShift > 2.5 {
				addFinding("fail", "FAIL_SOCKET_SHIFT", fmt.Sprintf("socket edge shifts %.1fpx (>2.5px)", sockShift), 22)
			} else if sockShift > 1.2 {
				addFinding("warn", "WARN_SOCKET_SHIFT", fmt.Sprintf("socket edge shifts %.1fpx (>1.2px)", sockShift), 8)
			}
			if wRatio > 1.22 || wRatio < 0.62 {
				addFinding("fail", "FAIL_WIDTH_PROPORTION", fmt.Sprintf("active cross-section width ratio %.2fx outside [0.62, 1.22] (looks inflated/shrunken vs default)", wRatio), 24)
			} else if wRatio > 1.12 || wRatio < 0.72 {
				addFinding("warn", "WARN_WIDTH_PROPORTION", fmt.Sprintf("active cross-section width ratio %.2fx outside ideal [0.72, 1.12]", wRatio), 10)
			}
			if medRatio < 0.72 || medRatio > 1.40 {
				addFinding("fail", "FAIL_MEDIAL_THICKNESS", fmt.Sprintf("rotation-invariant medial thickness ratio %.2fx outside [0.72, 1.40] (default %.1fpx vs variant %.1fpx)", medRatio, dMed, vMed), 24)
			} else if medRatio < 0.80 || medRatio > 1.26 {
				addFinding("warn", "WARN_MEDIAL_THICKNESS", fmt.Sprintf("rotation-invariant medial thickness ratio %.2fx outside ideal [0.80, 1.26] (default %.1fpx vs variant %.1fpx)", medRatio, dMed, vMed), 10)
			}
			if aRatio > 1.28 || aRatio < 0.52 {
				addFinding("warn", "WARN_AREA_RATIO", fmt.Sprintf("active area ratio %.2fx outside [0.52, 1.28]", aRatio), 12)
			}
			if baseDelta > 8.0 {
				addFinding("fail", "FAIL_BASE_PALETTE", fmt.Sprintf("base palette RGB delta %.1f > 8.0 (tone mismatch)", baseDelta), 20)
			} else if baseDelta > 3.5 {
				addFinding("warn", "WARN_BASE_PALETTE", fmt.Sprintf("base palette RGB delta %.1f > 3.5", baseDelta), 6)
			}
			shadeDiff := math.Abs(vShade - dShade)
			if shadeDiff > 0.14 {
				addFinding("warn", "WARN_SHADE_TEXTURE", fmt.Sprintf("shading coverage %.1f%% vs default %.1f%% (texture/depth mismatch)", vShade*100, dShade*100), 14)
			} else if shadeDiff > 0.08 {
				addFinding("warn", "WARN_SHADE_TEXTURE", fmt.Sprintf("shading coverage %.1f%% vs default %.1f%%", vShade*100, dShade*100), 7)
			}
			if dLineDens > 0.01 {
				lr := vLineDens / dLineDens
				if lr > 1.45 || lr < 0.65 {
					addFinding("warn", "WARN_LINEART_DENSITY", fmt.Sprintf("lineart pixel density %.1f%% vs default %.1f%% (ratio %.2fx)", vLineDens*100, dLineDens*100, lr), 10)
				}
			}
			if defStroke > 0 && varStroke > 0 && math.Abs(varStroke-defStroke) > 0.18 {
				addFinding("warn", "WARN_STROKE_WEIGHT", fmt.Sprintf("mean lineart stroke %.2fpx vs default %.2fpx", varStroke, defStroke), 8)
			}
			if vSolid > 0.945 {
				addFinding("warn", "WARN_SILHOUETTE_BLOB", fmt.Sprintf("active silhouette solidity %.3f > 0.945 (too convex/blobby — lacks realistic knuckle/finger articulation)", vSolid), 12)
			}
			if dIntDet > 0.04 && vIntDet < dIntDet*0.55 {
				addFinding("warn", "WARN_LOW_INTERIOR_DETAIL", fmt.Sprintf("interior crease/lineart density %.1f%% < 55%% of default %.1f%% (looks flat/featureless)", vIntDet*100, dIntDet*100), 10)
			}
			if cDistP90 > 12.0 {
				addFinding("warn", "WARN_HIGH_MORPH_TRAVEL", fmt.Sprintf("90th-pct contour distance %.1fpx (>12px; requires correspondence morph-bridge to avoid double-contour swap)", cDistP90), 8)
			}
			if score < 0 {
				score = 0
			}
			status := "pass"
			for _, f := range findings {
				if f.Severity == "fail" {
					status = "fail"
					break
				}
				if f.Severity == "warn" {
					status = "warn"
				}
			}

			report.Pairs = append(report.Pairs, VariantPairMetrics{
				Group:             grp.Group,
				Default:           defOpt.Name,
				Variant:           opt.Name,
				Status:            status,
				ConsistencyScore:  math.Round(score*10) / 10,
				SocketIoU:         math.Round(sockIoU*1000) / 1000,
				SocketEdgeShiftPx: math.Round(sockShift*100) / 100,
				ActiveWidthRatio:     math.Round(wRatio*1000) / 1000,
				ActiveHeightRatio:    math.Round(hRatio*1000) / 1000,
				ActiveAreaRatio:      math.Round(aRatio*1000) / 1000,
				MedialThicknessRatio: math.Round(medRatio*1000) / 1000,
				CentroidShiftPx:      math.Round(cShift*100) / 100,
				BaseColorDeltaRGB: math.Round(baseDelta*100) / 100,
				LuminanceP50Diff:  math.Round(lumDiff*100) / 100,
				ShadeAreaRatioDef: math.Round(dShade*1000) / 1000,
				ShadeAreaRatioVar: math.Round(vShade*1000) / 1000,
				LineartDensityDef: math.Round(dLineDens*1000) / 1000,
				LineartDensityVar: math.Round(vLineDens*1000) / 1000,
				MeanStrokePxDef:   math.Round(defStroke*100) / 100,
				MeanStrokePxVar:   math.Round(varStroke*100) / 100,
				SolidityDefault:   math.Round(dSolid*1000) / 1000,
				SolidityVariant:   math.Round(vSolid*1000) / 1000,
				InteriorDetailDef: math.Round(dIntDet*1000) / 1000,
				InteriorDetailVar: math.Round(vIntDet*1000) / 1000,
				ContourDistP90Px:  math.Round(cDistP90*100) / 100,
				ActiveBBox:        [4]int{activeRect.Min.X, activeRect.Min.Y, activeRect.Max.X, activeRect.Max.Y},
				Findings:          findings,
			})

			if opts.OutDir != "" {
				swapped, err := rev.ApplyVariants(pilot.VariantSelection{grp.Group: opt.Name})
				if err != nil {
					return VariantAuditReport{}, err
				}
				varComp, err := pilot.RenderDrawingAtScale(ctx, swapped, "", 1)
				if err != nil {
					return VariantAuditReport{}, err
				}
				pad := 36
				crop := image.Rect(
					max(0, activeRect.Min.X-pad),
					max(0, activeRect.Min.Y-pad),
					min(rev.Width, activeRect.Max.X+pad),
					min(rev.Height, activeRect.Max.Y+pad),
				)
				// Make crop square-ish for clean 4-column visual comparison
				side := max(crop.Dx(), crop.Dy())
				cxB, cyB := (crop.Min.X+crop.Max.X)/2, (crop.Min.Y+crop.Max.Y)/2
				sq := image.Rect(
					max(0, cxB-side/2), max(0, cyB-side/2),
					min(rev.Width, cxB+side/2), min(rev.Height, cyB+side/2),
				)
				boardRows = append(boardRows, boardRow{
					defComp: defComp, varComp: varComp,
					defIso: defIso, varIso: varIso,
					crop: sq,
				})
			}
		}
	}

	for _, p := range report.Pairs {
		if p.Status == "fail" {
			report.Status = "fail"
			break
		}
		if p.Status == "warn" && report.Status == "ok" {
			report.Status = "warn"
		}
	}

	if opts.OutDir != "" {
		if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
			return VariantAuditReport{}, err
		}
		if len(boardRows) > 0 {
			cell := 320
			gap := 10
			bw := 4*cell + 5*gap
			bh := len(boardRows)*cell + (len(boardRows)+1)*gap
			board := image.NewNRGBA(image.Rect(0, 0, bw, bh))
			draw.Draw(board, board.Bounds(), image.NewUniform(color.NRGBA{18, 16, 26, 255}), image.Point{}, draw.Src)
			for r, br := range boardRows {
				y0 := gap + r*(cell+gap)
				c1 := scaleCrop(br.defComp, br.crop, cell, cell)
				c2 := scaleCrop(br.varComp, br.crop, cell, cell)
				c3 := renderOverlayDiff(br.defIso, br.varIso, br.crop, cell, cell)
				c4 := scaleCrop(br.varIso, br.crop, cell, cell)
				for col, im := range []*image.NRGBA{c1, c2, c3, c4} {
					x0 := gap + col*(cell+gap)
					if col == 3 {
						draw.Draw(board, image.Rect(x0, y0, x0+cell, y0+cell), image.NewUniform(color.NRGBA{32, 28, 42, 255}), image.Point{}, draw.Src)
					}
					draw.Draw(board, image.Rect(x0, y0, x0+cell, y0+cell), im, image.Point{}, draw.Over)
				}
			}
			var buf bytes.Buffer
			if err := pilot.EncodePNG(&buf, board); err != nil {
				return VariantAuditReport{}, err
			}
			boardPath := filepath.Join(opts.OutDir, "variant-audit-board.png")
			if err := os.WriteFile(boardPath, buf.Bytes(), 0o644); err != nil {
				return VariantAuditReport{}, err
			}
			report.BoardPath = boardPath
		}
		repPath := filepath.Join(opts.OutDir, "variant-audit.json")
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return VariantAuditReport{}, err
		}
		if err := os.WriteFile(repPath, append(raw, '\n'), 0o644); err != nil {
			return VariantAuditReport{}, err
		}
		report.ReportPath = repPath
	}
	return report, nil
}
