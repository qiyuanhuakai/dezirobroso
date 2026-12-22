package rigreview

import (
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

// SplitParityOptions configures tolerance thresholds for manual layer-split parity audits.
type SplitParityOptions struct {
	ZSortTolerance     float64 `json:"zsort_tolerance,omitempty"`
	AxisRangeTolerance float64 `json:"axis_range_tolerance,omitempty"`
}

// ParityIssue reports a regression or risk introduced between a before and after INP model.
type ParityIssue struct {
	Rule      string `json:"rule"`
	Severity  string `json:"severity"` // "error" or "warn"
	Part      string `json:"part,omitempty"`
	Parameter string `json:"parameter,omitempty"`
	Detail    string `json:"detail"`
}

// ImageParityStats captures pixel-level and perceptual color parity statistics.
type ImageParityStats struct {
	DeltaE00P95  float64 `json:"delta_e00_p95"`
	MaxAlphaDiff int     `json:"max_alpha_diff"`
	SeamGapPx    int     `json:"seam_gap_px"`
	DiffPixels   int     `json:"diff_pixels"`
	Width        int     `json:"width"`
	Height       int     `json:"height"`
}

// SplitParityReport summarizes structural and optional image parity between two INP revisions.
type SplitParityReport struct {
	BeforeHash            string            `json:"before_hash"`
	AfterHash             string            `json:"after_hash"`
	BeforeParts           int               `json:"before_parts"`
	AfterParts            int               `json:"after_parts"`
	AddedParts            []string          `json:"added_parts,omitempty"`
	RemovedParts          []string          `json:"removed_parts,omitempty"`
	MissingParams         []string          `json:"missing_params,omitempty"`
	Issues                []ParityIssue     `json:"issues,omitempty"`
	NewStructuralIssues   []StructuralIssue `json:"new_structural_issues,omitempty"`
	FixedStructuralIssues []StructuralIssue `json:"fixed_structural_issues,omitempty"`
	ImageParity           *ImageParityStats `json:"image_parity,omitempty"`
	Passed                bool              `json:"passed"`
	Summary               string            `json:"summary"`
}

func (o SplitParityOptions) withDefaults() SplitParityOptions {
	if o.ZSortTolerance <= 0 {
		o.ZSortTolerance = 0.5
	}
	if o.AxisRangeTolerance <= 0 {
		o.AxisRangeTolerance = 1e-3
	}
	return o
}

// AuditSplitParity compares two INP files on disk to verify manual layer-split consistency.
func AuditSplitParity(beforePath, afterPath string, opts SplitParityOptions) (SplitParityReport, error) {
	bf, err := os.Open(beforePath)
	if err != nil {
		return SplitParityReport{}, err
	}
	defer bf.Close()
	af, err := os.Open(afterPath)
	if err != nil {
		return SplitParityReport{}, err
	}
	defer af.Close()
	return AuditSplitParityReaders(bf, af, opts)
}

// AuditSplitParityReaders compares two INP streams to verify manual layer-split consistency.
func AuditSplitParityReaders(beforeR, afterR io.Reader, opts SplitParityOptions) (SplitParityReport, error) {
	opts = opts.withDefaults()
	before, beforeHash, err := readModel(beforeR)
	if err != nil {
		return SplitParityReport{}, fmt.Errorf("before model: %w", err)
	}
	after, afterHash, err := readModel(afterR)
	if err != nil {
		return SplitParityReport{}, fmt.Errorf("after model: %w", err)
	}

	report := SplitParityReport{
		BeforeHash: beforeHash,
		AfterHash:  afterHash,
	}

	beforePartsByName := map[string]*Part{}
	afterPartsByName := map[string]*Part{}
	afterNodesByID := map[uint32]*Part{}
	afterParents := map[uint32]*Part{}

	var collect func(n, par *Part, partsByName map[string]*Part, nodesByID map[uint32]*Part, parents map[uint32]*Part)
	collect = func(n, par *Part, partsByName map[string]*Part, nodesByID map[uint32]*Part, parents map[uint32]*Part) {
		if n == nil {
			return
		}
		if nodesByID != nil {
			nodesByID[n.ID] = n
		}
		if parents != nil && par != nil {
			parents[n.ID] = par
		}
		if n.Type == "Part" {
			partsByName[n.Name] = n
		}
		for _, c := range n.Children {
			collect(c, n, partsByName, nodesByID, parents)
		}
	}
	collect(before.Nodes, nil, beforePartsByName, nil, nil)
	collect(after.Nodes, nil, afterPartsByName, afterNodesByID, afterParents)

	report.BeforeParts = len(beforePartsByName)
	report.AfterParts = len(afterPartsByName)

	for name := range afterPartsByName {
		if _, ok := beforePartsByName[name]; !ok {
			report.AddedParts = append(report.AddedParts, name)
		}
	}
	for name := range beforePartsByName {
		if _, ok := afterPartsByName[name]; !ok {
			report.RemovedParts = append(report.RemovedParts, name)
		}
	}
	sort.Strings(report.AddedParts)
	sort.Strings(report.RemovedParts)

	// Index bindings in the after model.
	afterBound := map[uint32]bool{}
	afterTransformBound := map[uint32]bool{}
	afterDeformPeak := map[uint32]float64{}
	afterParams := map[string]parameter{}
	for _, p := range after.Param {
		afterParams[p.Name] = p
		for _, b := range p.Bindings {
			afterBound[b.Node] = true
			if strings.HasPrefix(b.Kind, "transform.") {
				afterTransformBound[b.Node] = true
			}
			if b.Kind == "deform" {
				if n := afterNodesByID[b.Node]; n != nil && len(n.Mesh.Verts) >= 6 {
					nKeys := 1
					if len(p.Axis) > 0 && len(p.Axis[0]) > 0 {
						nKeys = len(p.Axis[0])
					}
					for ki := 0; ki < nKeys; ki++ {
						if d, ok := deformPeakDisp(b, n.Mesh.Verts, ki, math.Inf(1), 0); ok && d > afterDeformPeak[b.Node] {
							afterDeformPeak[b.Node] = d
						}
					}
				}
			}
		}
	}

	// Parameter parity: missing_parameter & axis_range_changed.
	for _, bp := range before.Param {
		ap, ok := afterParams[bp.Name]
		if !ok {
			report.MissingParams = append(report.MissingParams, bp.Name)
			report.Issues = append(report.Issues, ParityIssue{
				Rule:      "missing_parameter",
				Severity:  "error",
				Parameter: bp.Name,
				Detail:    fmt.Sprintf("parameter %q present in before model is missing in after model", bp.Name),
			})
			continue
		}
		axes := min(len(bp.Min), len(ap.Min))
		axesMax := min(len(bp.Max), len(ap.Max))
		for i := 0; i < min(axes, axesMax); i++ {
			if math.Abs(bp.Min[i]-ap.Min[i]) > opts.AxisRangeTolerance ||
				math.Abs(bp.Max[i]-ap.Max[i]) > opts.AxisRangeTolerance {
				report.Issues = append(report.Issues, ParityIssue{
					Rule:      "axis_range_changed",
					Severity:  "warn",
					Parameter: bp.Name,
					Detail: fmt.Sprintf("axis %d range changed from [%.4f, %.4f] to [%.4f, %.4f]",
						i, bp.Min[i], bp.Max[i], ap.Min[i], ap.Max[i]),
				})
				break
			}
		}
	}
	sort.Strings(report.MissingParams)

	// Shared part checks: mask_regression & zsort_regression.
	for name, bp := range beforePartsByName {
		ap, ok := afterPartsByName[name]
		if !ok {
			continue
		}
		if len(ap.Masks) < len(bp.Masks) {
			report.Issues = append(report.Issues, ParityIssue{
				Rule:     "mask_regression",
				Severity: "error",
				Part:     name,
				Detail:   fmt.Sprintf("part %q lost masks (%d -> %d)", name, len(bp.Masks), len(ap.Masks)),
			})
		}
		if math.Abs(ap.ZSort-bp.ZSort) > opts.ZSortTolerance {
			report.Issues = append(report.Issues, ParityIssue{
				Rule:     "zsort_regression",
				Severity: "warn",
				Part:     name,
				Detail:   fmt.Sprintf("part %q zsort changed from %.3f to %.3f (tol %.3f)", name, bp.ZSort, ap.ZSort, opts.ZSortTolerance),
			})
		}
	}

	// Newly added part checks: orphan_split_part & double_transform_risk.
	const doubleTransformDeformThreshold = 8.0
	for _, name := range report.AddedParts {
		ap := afterPartsByName[name]
		hasSelfBind := afterBound[ap.ID]
		hasBoundAncestor := false
		hasBoundParentTransform := false
		for cur := afterParents[ap.ID]; cur != nil; cur = afterParents[cur.ID] {
			if afterBound[cur.ID] {
				hasBoundAncestor = true
			}
			if afterTransformBound[cur.ID] {
				hasBoundParentTransform = true
			}
		}
		if !hasSelfBind && !hasBoundAncestor {
			report.Issues = append(report.Issues, ParityIssue{
				Rule:     "orphan_split_part",
				Severity: "error",
				Part:     name,
				Detail:   fmt.Sprintf("new split part %q has no bindings and no bound ancestor", name),
			})
		}
		if hasBoundParentTransform && afterDeformPeak[ap.ID] > doubleTransformDeformThreshold {
			report.Issues = append(report.Issues, ParityIssue{
				Rule:     "double_transform_risk",
				Severity: "error",
				Part:     name,
				Detail:   fmt.Sprintf("new split part %q has both bound ancestor transform and deform peak %.1f px (>%.1f px)", name, afterDeformPeak[ap.ID], doubleTransformDeformThreshold),
			})
		}
	}

	// Diff structural issues.
	beforeStruct := inspectStructural(&before)
	afterStruct := inspectStructural(&after)
	structKey := func(it StructuralIssue) string {
		return it.Rule + "|" + it.Parameter + "|" + it.Part
	}
	beforeSet := map[string]StructuralIssue{}
	afterSet := map[string]StructuralIssue{}
	for _, it := range beforeStruct {
		beforeSet[structKey(it)] = it
	}
	for _, it := range afterStruct {
		afterSet[structKey(it)] = it
		if _, existed := beforeSet[structKey(it)]; !existed {
			report.NewStructuralIssues = append(report.NewStructuralIssues, it)
			sev := it.Severity
			if sev == "" {
				sev = "error"
			}
			report.Issues = append(report.Issues, ParityIssue{
				Rule:      "new_structural_issue",
				Severity:  sev,
				Part:      it.Part,
				Parameter: it.Parameter,
				Detail:    fmt.Sprintf("[%s] %s", it.Rule, it.Detail),
			})
		}
	}
	for _, it := range beforeStruct {
		if _, still := afterSet[structKey(it)]; !still {
			report.FixedStructuralIssues = append(report.FixedStructuralIssues, it)
		}
	}

	passed := true
	errCount := 0
	for _, it := range report.Issues {
		if it.Severity == "error" {
			passed = false
			errCount++
		}
	}
	for _, it := range report.NewStructuralIssues {
		if it.Severity == "error" {
			passed = false
		}
	}
	report.Passed = passed
	if passed {
		report.Summary = fmt.Sprintf("split parity passed (%d -> %d parts, +%d/-%d, %d warnings, %d structural fixed)",
			report.BeforeParts, report.AfterParts, len(report.AddedParts), len(report.RemovedParts),
			len(report.Issues)-errCount, len(report.FixedStructuralIssues))
	} else {
		report.Summary = fmt.Sprintf("split parity failed (%d errors, %d total issues, %d new structural issues)",
			errCount, len(report.Issues), len(report.NewStructuralIssues))
	}
	return report, nil
}

// AuditImageParity computes perceptual CIEDE2000 P95 difference, alpha drift,
// and seam-gap pixel counts between two aligned images.
func AuditImageParity(beforeImg, afterImg image.Image) (ImageParityStats, error) {
	if beforeImg == nil || afterImg == nil {
		return ImageParityStats{}, fmt.Errorf("images must not be nil")
	}
	bb := beforeImg.Bounds()
	ab := afterImg.Bounds()
	if bb.Dx() != ab.Dx() || bb.Dy() != ab.Dy() {
		return ImageParityStats{}, fmt.Errorf("image dimensions mismatch: %dx%d vs %dx%d", bb.Dx(), bb.Dy(), ab.Dx(), ab.Dy())
	}
	w, h := bb.Dx(), bb.Dy()
	stats := ImageParityStats{Width: w, Height: h}
	if w == 0 || h == 0 {
		return stats, nil
	}

	type px struct{ r, g, b, a uint8 }
	beforePx := make([]px, w*h)
	afterPx := make([]px, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r1, g1, b1, a1 := beforeImg.At(bb.Min.X+x, bb.Min.Y+y).RGBA()
			r2, g2, b2, a2 := afterImg.At(ab.Min.X+x, ab.Min.Y+y).RGBA()
			idx := y*w + x
			beforePx[idx] = px{uint8(r1 >> 8), uint8(g1 >> 8), uint8(b1 >> 8), uint8(a1 >> 8)}
			afterPx[idx] = px{uint8(r2 >> 8), uint8(g2 >> 8), uint8(b2 >> 8), uint8(a2 >> 8)}
		}
	}

	var deltas []float64
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			idx := y*w + x
			p1, p2 := beforePx[idx], afterPx[idx]
			da := int(p1.a) - int(p2.a)
			if da < 0 {
				da = -da
			}
			if da > stats.MaxAlphaDiff {
				stats.MaxAlphaDiff = da
			}
			if p1 != p2 {
				stats.DiffPixels++
			}
			if p1.a >= 200 && p2.a <= 32 {
				// Count as a seam gap when bordered by an opaque pixel in the after image.
				bordered := false
				for _, d := range [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
					nx, ny := x+d[0], y+d[1]
					if nx >= 0 && nx < w && ny >= 0 && ny < h && afterPx[ny*w+nx].a >= 200 {
						bordered = true
						break
					}
				}
				if bordered {
					stats.SeamGapPx++
				}
			}
			if p1.a > 0 || p2.a > 0 {
				l1, a1, b1 := srgbToLab(p1.r, p1.g, p1.b)
				l2, a2, b2 := srgbToLab(p2.r, p2.g, p2.b)
				deltas = append(deltas, deltaE2000(l1, a1, b1, l2, a2, b2))
			}
		}
	}
	if len(deltas) > 0 {
		sort.Float64s(deltas)
		idx := int(math.Ceil(0.95*float64(len(deltas)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(deltas) {
			idx = len(deltas) - 1
		}
		stats.DeltaE00P95 = deltas[idx]
	}
	return stats, nil
}

func srgbToLinear(c uint8) float64 {
	v := float64(c) / 255.0
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func srgbToLab(r, g, b uint8) (float64, float64, float64) {
	rl, gl, bl := srgbToLinear(r), srgbToLinear(g), srgbToLinear(b)
	x := (0.4124564*rl + 0.3575761*gl + 0.1804375*bl) / 0.95047
	y := (0.2126729*rl + 0.7151522*gl + 0.0721750*bl) / 1.00000
	z := (0.0193339*rl + 0.1191920*gl + 0.9503041*bl) / 1.08883
	f := func(t float64) float64 {
		if t > 0.008856 {
			return math.Cbrt(t)
		}
		return 7.787*t + 16.0/116.0
	}
	fx, fy, fz := f(x), f(y), f(z)
	return 116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)
}

// deltaE2000 implements the standard CIEDE2000 perceptual color difference formula.
func deltaE2000(l1, a1, b1, l2, a2, b2 float64) float64 {
	deg2rad := math.Pi / 180.0
	rad2deg := 180.0 / math.Pi

	c1 := math.Hypot(a1, b1)
	c2 := math.Hypot(a2, b2)
	cBar := 0.5 * (c1 + c2)
	cBar7 := math.Pow(cBar, 7)
	g := 0.5 * (1.0 - math.Sqrt(cBar7/(cBar7+math.Pow(25, 7))))

	ap1 := (1 + g) * a1
	ap2 := (1 + g) * a2
	cp1 := math.Hypot(ap1, b1)
	cp2 := math.Hypot(ap2, b2)

	hp := func(ap, b float64) float64 {
		if ap == 0 && b == 0 {
			return 0
		}
		h := math.Atan2(b, ap) * rad2deg
		if h < 0 {
			h += 360
		}
		return h
	}
	hp1 := hp(ap1, b1)
	hp2 := hp(ap2, b2)

	dLp := l2 - l1
	dCp := cp2 - cp1
	var dhp float64
	if cp1*cp2 != 0 {
		diff := hp2 - hp1
		switch {
		case math.Abs(diff) <= 180:
			dhp = diff
		case diff > 180:
			dhp = diff - 360
		default:
			dhp = diff + 360
		}
	}
	dHp := 2 * math.Sqrt(cp1*cp2) * math.Sin(0.5*dhp*deg2rad)

	lpBar := 0.5 * (l1 + l2)
	cpBar := 0.5 * (cp1 + cp2)
	var hpBar float64
	if cp1*cp2 == 0 {
		hpBar = hp1 + hp2
	} else if math.Abs(hp1-hp2) <= 180 {
		hpBar = 0.5 * (hp1 + hp2)
	} else if hp1+hp2 < 360 {
		hpBar = 0.5 * (hp1 + hp2 + 360)
	} else {
		hpBar = 0.5 * (hp1 + hp2 - 360)
	}

	t := 1 -
		0.17*math.Cos((hpBar-30)*deg2rad) +
		0.24*math.Cos((2*hpBar)*deg2rad) +
		0.32*math.Cos((3*hpBar+6)*deg2rad) -
		0.20*math.Cos((4*hpBar-63)*deg2rad)

	dTheta := 30 * math.Exp(-math.Pow((hpBar-275)/25, 2))
	cpBar7 := math.Pow(cpBar, 7)
	rc := 2 * math.Sqrt(cpBar7/(cpBar7+math.Pow(25, 7)))
	sl := 1 + (0.015*math.Pow(lpBar-50, 2))/math.Sqrt(20+math.Pow(lpBar-50, 2))
	sc := 1 + 0.045*cpBar
	sh := 1 + 0.015*cpBar*t
	rt := -math.Sin(2*dTheta*deg2rad) * rc

	termL := dLp / sl
	termC := dCp / sc
	termH := dHp / sh
	return math.Sqrt(termL*termL + termC*termC + termH*termH + rt*termC*termH)
}
