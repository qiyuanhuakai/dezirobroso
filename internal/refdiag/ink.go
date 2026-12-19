package refdiag

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
)

// InkRegion defines a named polygon region in an ink extraction guide.
type InkRegion struct {
	Name      string       `json:"name"`
	PolygonXY [][2]float64 `json:"polygon_xy"`
}

// InkGuide is the input JSON schema for ExtractReferenceInk / CompileReferenceInk.
type InkGuide struct {
	Title               string      `json:"title"`
	Regions             []InkRegion `json:"regions"`
	DetailContrastBoost *float64    `json:"detail_contrast_boost,omitempty"`
}

// InkMark is a single editable path mark in the generated Dezirobroso plan.
type InkMark struct {
	ID    string `json:"id"`
	Stage string `json:"stage"`
	Color string `json:"color"`
	Path  string `json:"path"`
}

// InkLayer is a layer of marks in the generated plan.
type InkLayer struct {
	ID    string    `json:"id"`
	Name  string    `json:"name"`
	Marks []InkMark `json:"marks"`
}

// InkBrief holds the plan metadata header.
type InkBrief struct {
	Title   string         `json:"title"`
	Prompt  string         `json:"prompt"`
	Anchors map[string]any `json:"anchors"`
}

// InkPlan is the editable dezirobroso-plan-p0b-v1 JSON output.
type InkPlan struct {
	Format string         `json:"format"`
	Canvas [2]int         `json:"canvas"`
	Layers []InkLayer     `json:"layers"`
	Brief  InkBrief       `json:"brief"`
	Shapes map[string]any `json:"shapes"`
}

type namedBoolMask struct {
	name string
	mask []bool
}

// ReadInkReference validates and decodes raw image bytes for ink extraction:
// at most 1,000,000 pixels and 4096 px per side, EXIF-transposed, fully opaque.
func ReadInkReference(data []byte) (*RGB, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width*cfg.Height > 1_000_000 || max(cfg.Width, cfg.Height) > 4096 {
		return nil, errors.New("Reference ink extraction supports up to one million pixels and a 4096-pixel side")
	}
	rgba, err := ReadRGBABytes(data)
	if err != nil {
		return nil, err
	}
	for i := 3; i < len(rgba.Pix); i += 4 {
		if rgba.Pix[i] != 255 {
			return nil, errors.New("Flatten the image on the intended paper color before extracting ink")
		}
	}
	return rgba.RGB(), nil
}

// ReadInkRegions validates the guide and partitions canvas pixels into disjoint masks.
func ReadInkRegions(w, h int, guides InkGuide) (string, []namedBoolMask, error) {
	if strings.TrimSpace(guides.Title) == "" || len(guides.Regions) > 12 {
		return "", nil, errors.New("The ink guide needs a title and up to twelve named regions")
	}
	n := w * h
	left := make([]bool, n)
	for i := range left {
		left[i] = true
	}
	seen := make(map[string]bool, len(guides.Regions))
	selected := make([]namedBoolMask, 0, len(guides.Regions)+1)
	for _, r := range guides.Regions {
		if strings.TrimSpace(r.Name) == "" || seen[r.Name] || r.Name == "余区" {
			return "", nil, errors.New("Ink-guidance regions need unique names")
		}
		if len(r.PolygonXY) < 3 || len(r.PolygonXY) > 256 {
			return "", nil, fmt.Errorf("Invalid polygon for the ink-guidance region %q", r.Name)
		}
		for _, pt := range r.PolygonXY {
			if !isFinite(pt[0]) || !isFinite(pt[1]) ||
				!(0 <= pt[0] && pt[0] <= float64(w) && 0 <= pt[1] && pt[1] <= float64(h)) {
				return "", nil, fmt.Errorf("Invalid polygon for the ink-guidance region %q", r.Name)
			}
		}
		polyMask := RasterizePolygon(w, h, r.PolygonXY)
		regMask := make([]bool, n)
		anyPix := false
		for i := 0; i < n; i++ {
			if polyMask[i] && left[i] {
				regMask[i] = true
				left[i] = false
				anyPix = true
			}
		}
		if !anyPix {
			return "", nil, fmt.Errorf("The ink-guidance region %q selects no new pixels", r.Name)
		}
		seen[r.Name] = true
		selected = append(selected, namedBoolMask{name: r.Name, mask: regMask})
	}
	anyLeft := false
	for _, v := range left {
		if v {
			anyLeft = true
			break
		}
	}
	if anyLeft {
		selected = append(selected, namedBoolMask{name: "余区", mask: left})
	}
	return guides.Title, selected, nil
}

func formatInkCoord(v float64) string {
	if v == math.Trunc(v) {
		return strconv.Itoa(int(v))
	}
	return fmt.Sprintf("%.1f", v)
}

// OutlineMask extracts simplified closed SVG path subpaths from a binary mask,
// matching reference_ink.outline_mask.
func OutlineMask(mask []bool, w, h int, tolerance, minimumArea float64) string {
	contours := FindContours(mask, w, h)
	var parts []string
	for _, line := range contours {
		if len(line) < 2 {
			continue
		}
		var area2 float64
		for i := 0; i+1 < len(line); i++ {
			x0, y0 := line[i][1], line[i][0]
			x1, y1 := line[i+1][1], line[i+1][0]
			area2 += x0*y1 - x1*y0
		}
		if math.Abs(area2)*0.5 < minimumArea {
			continue
		}
		approx := ApproximatePolygon(line, tolerance)
		if len(approx) <= 1 {
			continue
		}
		pts := approx[:len(approx)-1]
		if len(pts) < 3 {
			continue
		}
		var sb strings.Builder
		sb.WriteString("M ")
		for i, p := range pts {
			if i > 0 {
				sb.WriteString(" L ")
			}
			sb.WriteString(formatInkCoord(p[1] - 0.5))
			sb.WriteByte(' ')
			sb.WriteString(formatInkCoord(p[0] - 0.5))
		}
		sb.WriteString(" Z")
		parts = append(parts, sb.String())
	}
	return strings.Join(parts, " ")
}

func digitize(v float64, edges []float64) int {
	// Matching np.digitize(x, bins, right=False): index of first bin strictly greater than v.
	lo, hi := 0, len(edges)
	for lo < hi {
		mid := (lo + hi) / 2
		if edges[mid] <= v {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// CompileReferenceInk extracts tonal wash and regional ink/highlight contour layers
// into an editable dezirobroso-plan-p0b-v1 structure.
func CompileReferenceInk(img *RGB, guides InkGuide) (InkPlan, error) {
	title, regions, err := ReadInkRegions(img.W, img.H, guides)
	if err != nil {
		return InkPlan{}, err
	}
	detailBoost := 0.18
	if guides.DetailContrastBoost != nil {
		detailBoost = *guides.DetailContrastBoost
	}
	if !isFinite(detailBoost) || detailBoost < 0 || detailBoost > 0.5 {
		return InkPlan{}, errors.New("Fine-detail contrast boost must be between 0 and 0.5")
	}

	w, h := img.W, img.H
	n := w * h
	lum := img.L()
	lumF := make([]float64, n)
	for i, v := range lum.Pix {
		lumF[i] = float64(v)
	}
	pLo, _ := PercentileF64(lumF, 0.5)
	pHi, _ := PercentileF64(lumF, 99.5)
	var quantiles [21]float64
	for i := 0; i < 21; i++ {
		quantiles[i] = pLo + (pHi-pLo)*float64(i)/20.0
	}
	edges := make([]float64, 20)
	for i := 0; i < 20; i++ {
		edges[i] = 0.5 * (quantiles[i] + quantiles[i+1])
	}

	blur1 := lum.GaussianBlur(1)
	blur4 := lum.GaussianBlur(4)
	fine := make([]int, n)
	coarse := make([]int, n)
	var coarseCounts [21]int
	for i := 0; i < n; i++ {
		fc := float64(lum.Pix[i]) - float64(blur1.Pix[i])
		fine[i] = digitize(float64(lum.Pix[i])+detailBoost*fc, edges)
		c := digitize(float64(blur4.Pix[i]), edges)
		c = min(20, ((c+2)/4)*4)
		coarse[i] = c
		coarseCounts[c]++
	}

	// Build 21-color pigment palette from pixels near each quantile luminance.
	var palette [21]string
	parallelEach(21, func(q int) {
		target := quantiles[q]
		minDist := math.Inf(1)
		for i := 0; i < n; i++ {
			d := math.Abs(lumF[i] - target)
			if d < minDist {
				minDist = d
			}
		}
		thresh := max(2.0, minDist)
		var rs, gs, bs []int
		for i := 0; i < n; i++ {
			if math.Abs(lumF[i]-target) <= thresh {
				rs = append(rs, int(img.Pix[i*3]))
				gs = append(gs, int(img.Pix[i*3+1]))
				bs = append(bs, int(img.Pix[i*3+2]))
			}
		}
		med := func(vs []int) uint8 {
			sort.Ints(vs)
			m := len(vs)
			if m == 0 {
				return 0
			}
			if m%2 == 1 {
				return uint8(vs[m/2])
			}
			return uint8(math.RoundToEven(float64(vs[m/2-1]+vs[m/2]) * 0.5))
		}
		palette[q] = HexColor([3]uint8{med(rs), med(gs), med(bs)})
	})

	makeMark := func(layer string, index int, path string) InkMark {
		return InkMark{
			ID:    fmt.Sprintf("%s-%02d", layer, index),
			Stage: "base",
			Color: palette[index],
			Path:  path,
		}
	}

	const paperID = "value-wash"
	baseIdx := 0
	for i := 1; i < 21; i++ {
		if coarseCounts[i] > coarseCounts[baseIdx] {
			baseIdx = i
		}
	}
	wash := []InkMark{
		makeMark(paperID, baseIdx, fmt.Sprintf("M 0 0 L %d 0 L %d %d L 0 %d Z", w, w, h, h)),
	}
	washIndices := []int{0, 4, 8, 12, 16, 20}
	washPaths := make([]string, len(washIndices))
	parallelEach(len(washIndices), func(k int) {
		idx := washIndices[k]
		if idx == baseIdx {
			return
		}
		m := make([]bool, n)
		for i := 0; i < n; i++ {
			m[i] = coarse[i] == idx
		}
		washPaths[k] = OutlineMask(m, w, h, 0.75, 7)
	})
	for k, idx := range washIndices {
		if idx != baseIdx && washPaths[k] != "" {
			wash = append(wash, makeMark(paperID, idx, washPaths[k]))
		}
	}

	layers := []InkLayer{{ID: paperID, Name: "墨色底子", Marks: wash}}

	// Extract regional ink (indices 19..0) and highlight (indices 1..20) contours in parallel.
	type job struct {
		regIdx   int
		polarity string
		orderIdx int
		level    int
	}
	var jobs []job
	for ri := range regions {
		for oi, lv := 0, 19; lv >= 0; oi, lv = oi+1, lv-1 {
			jobs = append(jobs, job{regIdx: ri, polarity: "ink", orderIdx: oi, level: lv})
		}
		for oi, lv := 0, 1; lv <= 20; oi, lv = oi+1, lv+1 {
			jobs = append(jobs, job{regIdx: ri, polarity: "highlights", orderIdx: oi, level: lv})
		}
	}
	jobPaths := make([]string, len(jobs))
	parallelEach(len(jobs), func(j int) {
		jb := jobs[j]
		rmask := regions[jb.regIdx].mask
		active := make([]bool, n)
		anyOn := false
		if jb.polarity == "ink" {
			for i := 0; i < n; i++ {
				if rmask[i] && fine[i] <= jb.level && coarse[i] > jb.level {
					active[i] = true
					anyOn = true
				}
			}
		} else {
			for i := 0; i < n; i++ {
				if rmask[i] && fine[i] >= jb.level && coarse[i] < jb.level {
					active[i] = true
					anyOn = true
				}
			}
		}
		if anyOn {
			jobPaths[j] = OutlineMask(active, w, h, 0.24, 0.45)
		}
	})

	pos := 0
	for ri, reg := range regions {
		layerBase := fmt.Sprintf("reference-ink-%d", ri+1)
		for _, pol := range []struct {
			kind  string
			label string
			count int
		}{
			{"ink", "深色线纹", 20},
			{"highlights", "浅色纹理", 20},
		} {
			var marks []InkMark
			for k := 0; k < pol.count; k++ {
				jb := jobs[pos+k]
				if jobPaths[pos+k] != "" {
					marks = append(marks, makeMark(layerBase+"-"+pol.kind, jb.level, jobPaths[pos+k]))
				}
			}
			pos += pol.count
			if len(marks) > 0 {
				layers = append(layers, InkLayer{
					ID:    layerBase + "-" + pol.kind,
					Name:  reg.name + " · " + pol.label,
					Marks: marks,
				})
			}
		}
	}

	return InkPlan{
		Format: "dezirobroso-plan-p0b-v1",
		Canvas: [2]int{w, h},
		Layers: layers,
		Brief: InkBrief{
			Title:   title,
			Prompt:  "从参考局部提取墨色底子、深色线纹和浅色纹理，保留分区编辑。",
			Anchors: map[string]any{},
		},
		Shapes: map[string]any{},
	}, nil
}

// parseInkGuideStrict validates the raw JSON guide object identically to reference_ink.py.
func parseInkGuideStrict(data []byte) (InkGuide, error) {
	var raw any
	if err := json.Unmarshal(stripUTF8BOM(data), &raw); err != nil {
		return InkGuide{}, errors.New("Expected a JSON object for the ink guide")
	}
	obj, ok := raw.(map[string]any)
	if !ok || obj == nil {
		return InkGuide{}, errors.New("Expected a JSON object for the ink guide")
	}
	title, okT := obj["title"].(string)
	rawRegions, okR := obj["regions"].([]any)
	if !okT || strings.TrimSpace(title) == "" || !okR || len(rawRegions) > 12 {
		return InkGuide{}, errors.New("The ink guide needs a title and up to twelve named regions")
	}
	regions := make([]InkRegion, 0, len(rawRegions))
	for _, item := range rawRegions {
		rm, ok := item.(map[string]any)
		if !ok || rm == nil {
			return InkGuide{}, errors.New("Each ink-guidance region needs a name and polygon_xy")
		}
		name, okName := rm["name"].(string)
		if !okName || strings.TrimSpace(name) == "" || name == "余区" {
			return InkGuide{}, errors.New("Ink-guidance regions need unique names")
		}
		rawPoly, okPoly := rm["polygon_xy"].([]any)
		if !okPoly || len(rawPoly) < 3 || len(rawPoly) > 256 {
			return InkGuide{}, fmt.Errorf("Invalid polygon for the ink-guidance region %q", name)
		}
		poly := make([][2]float64, len(rawPoly))
		for i, ptRaw := range rawPoly {
			pair, okPair := ptRaw.([]any)
			if !okPair || len(pair) != 2 {
				return InkGuide{}, fmt.Errorf("Invalid polygon for the ink-guidance region %q", name)
			}
			x, okX := pair[0].(float64)
			y, okY := pair[1].(float64)
			if !okX || !okY || !isFinite(x) || !isFinite(y) {
				return InkGuide{}, fmt.Errorf("Invalid polygon for the ink-guidance region %q", name)
			}
			poly[i] = [2]float64{x, y}
		}
		regions = append(regions, InkRegion{Name: name, PolygonXY: poly})
	}
	var boostPtr *float64
	if rawBoost, present := obj["detail_contrast_boost"]; present {
		b, okB := rawBoost.(float64)
		if !okB || !isFinite(b) || b < 0 || b > 0.5 {
			return InkGuide{}, errors.New("Fine-detail contrast boost must be between 0 and 0.5")
		}
		boostPtr = &b
	}
	return InkGuide{Title: title, Regions: regions, DetailContrastBoost: boostPtr}, nil
}

// ExtractReferenceInk reads reference image and guide JSON, compiles an editable plan,
// and writes it exclusively to planOutPath (failing if it already exists).
func ExtractReferenceInk(refPath, guidesPath, planOutPath string) (InkPlan, error) {
	refBytes, err := os.ReadFile(refPath)
	if err != nil {
		return InkPlan{}, err
	}
	img, err := ReadInkReference(refBytes)
	if err != nil {
		return InkPlan{}, err
	}
	guideBytes, err := os.ReadFile(guidesPath)
	if err != nil {
		return InkPlan{}, err
	}
	guides, err := parseInkGuideStrict(guideBytes)
	if err != nil {
		return InkPlan{}, err
	}
	plan, err := CompileReferenceInk(img, guides)
	if err != nil {
		return InkPlan{}, err
	}
	if planOutPath != "" {
		if err := WriteJSONExclusive(planOutPath, plan); err != nil {
			return InkPlan{}, err
		}
	}
	return plan, nil
}
