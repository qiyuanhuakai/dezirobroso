package rigreview

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"sort"
	"strings"
)

// ComboStressOptions configures multi-axis extreme corner combination stress testing.
type ComboStressOptions struct {
	MaxCombos         int     `json:"max_combos,omitempty"`
	MinAreaRatio      float64 `json:"min_area_ratio,omitempty"`
	MaxCombinedDispPx float64 `json:"max_combined_disp_px,omitempty"`
}

// ComboPose represents a single extreme multi-parameter pose usable as an Inochi timeline entry.
type ComboPose struct {
	Name   string                `json:"name"`
	Params map[string][2]float64 `json:"params"`
}

// ComboStressFinding records the worst triangle collapse/inversion or excessive combined displacement.
type ComboStressFinding struct {
	ComboName       string                `json:"combo_name"`
	Part            string                `json:"part"`
	NodeID          uint32                `json:"node_id"`
	Triangle        int                   `json:"triangle"`
	SignedAreaRatio float64               `json:"signed_area_ratio"`
	PeakDispPx      float64               `json:"peak_disp_px"`
	Params          map[string][2]float64 `json:"params"`
}

// ComboStressReport summarizes deterministic multi-axis extreme combination evaluation.
type ComboStressReport struct {
	ModelHash       string               `json:"model_hash"`
	CombosEvaluated int                  `json:"combos_evaluated"`
	RiskCombos      int                  `json:"risk_combos"`
	WorstFindings   []ComboStressFinding `json:"worst_findings,omitempty"`
	Poses           []ComboPose          `json:"poses,omitempty"`
	Passed          bool                 `json:"passed"`
	Summary         string               `json:"summary"`
}

func (o ComboStressOptions) withDefaults() ComboStressOptions {
	if o.MaxCombos <= 0 {
		o.MaxCombos = 32
	}
	if o.MinAreaRatio <= 0 {
		o.MinAreaRatio = 0.02
	}
	if o.MaxCombinedDispPx <= 0 {
		o.MaxCombinedDispPx = 180
	}
	return o
}

// AuditComboStress evaluates extreme multi-axis parameter combinations for an INP file.
func AuditComboStress(path string, opts ComboStressOptions) (ComboStressReport, error) {
	f, err := os.Open(path)
	if err != nil {
		return ComboStressReport{}, err
	}
	defer f.Close()
	return AuditComboStressReader(f, opts)
}

type decodedDeform struct {
	part     *Part
	param    string
	frames   [][][][]float64
	axisMinX float64
	axisMaxX float64
	nVerts   int
}

func classifyParamBucket(name string) string {
	nl := strings.ToLower(name)
	switch {
	case strings.Contains(nl, "head") || strings.Contains(nl, "yaw") || strings.Contains(nl, "pitch") ||
		strings.Contains(nl, "roll") || strings.Contains(name, "头") || strings.Contains(name, "脸"):
		return "head"
	case strings.Contains(nl, "mouth") || strings.Contains(nl, "lip") || strings.Contains(nl, "jaw") ||
		strings.Contains(name, "口") || strings.Contains(name, "嘴"):
		return "mouth"
	case strings.Contains(nl, "eye") || strings.Contains(nl, "blink") || strings.Contains(nl, "brow") ||
		strings.Contains(nl, "gaze") || strings.Contains(name, "眼") || strings.Contains(name, "眉"):
		return "eye"
	case strings.Contains(nl, "arm") || strings.Contains(nl, "elbow") || strings.Contains(nl, "hand") ||
		strings.Contains(nl, "shoulder") || strings.Contains(name, "臂") || strings.Contains(name, "手") || strings.Contains(name, "肘"):
		return "arm"
	case strings.Contains(nl, "wind") || strings.Contains(nl, "hair") || strings.Contains(nl, "cloth") ||
		strings.Contains(name, "风") || strings.Contains(name, "发"):
		return "wind"
	default:
		return "body"
	}
}

func paramAxisRange(p parameter) (float64, float64) {
	if len(p.Min) > 0 && len(p.Max) > 0 && p.Max[0] >= p.Min[0] {
		return p.Min[0], p.Max[0]
	}
	if len(p.Axis) > 0 && len(p.Axis[0]) > 0 {
		return p.Axis[0][0], p.Axis[0][len(p.Axis[0])-1]
	}
	return 0, 1
}

// AuditComboStressReader evaluates extreme multi-axis parameter combinations from an INP stream.
func AuditComboStressReader(r io.Reader, opts ComboStressOptions) (ComboStressReport, error) {
	opts = opts.withDefaults()
	m, hash, err := readModel(r)
	if err != nil {
		return ComboStressReport{}, err
	}
	report := ComboStressReport{ModelHash: hash, Passed: true}
	if m.Nodes == nil {
		report.Summary = "no nodes to evaluate"
		return report, nil
	}

	parts := map[uint32]*Part{}
	var walk func(*Part)
	walk = func(n *Part) {
		if n == nil {
			return
		}
		if (n.Type == "Part" || n.Type == "MeshGroup") && len(n.Mesh.Verts) >= 6 && len(n.Mesh.Indices) >= 3 {
			parts[n.ID] = n
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(m.Nodes)

	// Collect deform bindings grouped by parameter name.
	deformsByParam := map[string][]decodedDeform{}
	paramInfo := map[string]parameter{}
	bucketOrder := []string{"head", "mouth", "eye", "arm", "wind", "body"}
	buckets := map[string][]string{}

	for _, p := range m.Param {
		hasDeform := false
		pMin, pMax := paramAxisRange(p)
		for _, b := range p.Bindings {
			if b.Kind != "deform" {
				continue
			}
			part := parts[b.Node]
			if part == nil {
				continue
			}
			var frames [][][][]float64
			if err := json.Unmarshal(b.Values, &frames); err != nil || len(frames) == 0 || len(frames[0]) == 0 {
				continue
			}
			nVerts := len(part.Mesh.Verts) / 2
			if len(frames[0][0]) != nVerts {
				continue
			}
			deformsByParam[p.Name] = append(deformsByParam[p.Name], decodedDeform{
				part:     part,
				param:    p.Name,
				frames:   frames,
				axisMinX: pMin,
				axisMaxX: pMax,
				nVerts:   nVerts,
			})
			hasDeform = true
		}
		if hasDeform {
			paramInfo[p.Name] = p
			b := classifyParamBucket(p.Name)
			buckets[b] = append(buckets[b], p.Name)
		}
	}

	// Deterministic representative parameter per bucket, plus all active params.
	var reps []string
	var allActive []string
	for _, b := range bucketOrder {
		names := buckets[b]
		sort.Strings(names)
		if len(names) > 0 {
			reps = append(reps, names[0])
		}
		allActive = append(allActive, names...)
	}

	// Build deterministic 2-to-5-axis extreme corner combinations up to opts.MaxCombos.
	var combos []ComboPose
	seenCombo := map[string]bool{}
	addCombo := func(params []string, highMask int) {
		if len(combos) >= opts.MaxCombos || len(params) < 2 {
			return
		}
		vals := map[string][2]float64{}
		var partsName []string
		for i, name := range params {
			lo, hi := paramAxisRange(paramInfo[name])
			v := lo
			tag := "min"
			if (highMask>>i)&1 == 1 {
				v = hi
				tag = "max"
			}
			vals[name] = [2]float64{v, 0}
			partsName = append(partsName, fmt.Sprintf("%s=%s", name, tag))
		}
		key := strings.Join(partsName, "+")
		if seenCombo[key] {
			return
		}
		seenCombo[key] = true
		combos = append(combos, ComboPose{Name: key, Params: vals})
	}

	// Prefer 2-axis pairs first across active params, then 3..5-axis corners across bucket reps.
	for i := 0; i < len(allActive) && len(combos) < opts.MaxCombos; i++ {
		for j := i + 1; j < len(allActive) && len(combos) < opts.MaxCombos; j++ {
			pair := []string{allActive[i], allActive[j]}
			addCombo(pair, 0b11) // max+max
			addCombo(pair, 0b00) // min+min
			addCombo(pair, 0b10) // min+max
			addCombo(pair, 0b01) // max+min
		}
	}
	for size := 3; size <= 5 && size <= len(reps) && len(combos) < opts.MaxCombos; size++ {
		subset := reps[:size]
		addCombo(subset, (1<<size)-1) // all max
		addCombo(subset, 0)           // all min
		alt := 0
		for k := 0; k < size; k++ {
			if k%2 == 0 {
				alt |= 1 << k
			}
		}
		addCombo(subset, alt)
	}

	report.Poses = combos
	report.CombosEvaluated = len(combos)

	// Evaluate each combo statically by summing deform offsets at active min/max endpoints.
	var findings []ComboStressFinding
	for _, combo := range combos {
		// Accumulate vertex offsets per part ID.
		offsetsByPart := map[uint32][][2]float64{}
		partOrder := map[uint32]*Part{}
		for pName, pv := range combo.Params {
			lo, hi := paramAxisRange(paramInfo[pName])
			useMax := math.Abs(pv[0]-hi) <= math.Abs(pv[0]-lo)
			for _, d := range deformsByParam[pName] {
				keyIdx := 0
				if useMax {
					keyIdx = len(d.frames) - 1
				}
				row := d.frames[keyIdx][0]
				if len(row) != d.nVerts {
					continue
				}
				acc, ok := offsetsByPart[d.part.ID]
				if !ok {
					acc = make([][2]float64, d.nVerts)
					offsetsByPart[d.part.ID] = acc
					partOrder[d.part.ID] = d.part
				}
				for vi := 0; vi < d.nVerts; vi++ {
					if len(row[vi]) >= 2 {
						acc[vi][0] += row[vi][0]
						acc[vi][1] += row[vi][1]
					}
				}
			}
		}

		comboRisk := false
		for pid, acc := range offsetsByPart {
			part := partOrder[pid]
			verts := part.Mesh.Verts
			peakDisp := 0.0
			for _, d := range acc {
				if mag := math.Hypot(d[0], d[1]); mag > peakDisp {
					peakDisp = mag
				}
			}
			worstRatio := math.Inf(1)
			worstTri := -1
			for j := 0; j+2 < len(part.Mesh.Indices); j += 3 {
				a, b, c := part.Mesh.Indices[j], part.Mesh.Indices[j+1], part.Mesh.Indices[j+2]
				ra := point{verts[2*a], verts[2*a+1]}
				rb := point{verts[2*b], verts[2*b+1]}
				rc := point{verts[2*c], verts[2*c+1]}
				baseArea := cross(sub(rb, ra), sub(rc, ra))
				if baseArea == 0 || math.IsNaN(baseArea) || math.IsInf(baseArea, 0) {
					continue
				}
				da := point{ra[0] + acc[a][0], ra[1] + acc[a][1]}
				db := point{rb[0] + acc[b][0], rb[1] + acc[b][1]}
				dc := point{rc[0] + acc[c][0], rc[1] + acc[c][1]}
				ratio := cross(sub(db, da), sub(dc, da)) / baseArea
				if ratio < worstRatio {
					worstRatio = ratio
					worstTri = j / 3
				}
			}
			if (worstTri >= 0 && worstRatio < opts.MinAreaRatio) || peakDisp > opts.MaxCombinedDispPx {
				comboRisk = true
				findings = append(findings, ComboStressFinding{
					ComboName:       combo.Name,
					Part:            part.Name,
					NodeID:          part.ID,
					Triangle:        worstTri,
					SignedAreaRatio: worstRatio,
					PeakDispPx:      peakDisp,
					Params:          combo.Params,
				})
			}
		}
		if comboRisk {
			report.RiskCombos++
		}
	}

	sort.Slice(findings, func(i, j int) bool {
		if findings[i].SignedAreaRatio != findings[j].SignedAreaRatio {
			return findings[i].SignedAreaRatio < findings[j].SignedAreaRatio
		}
		return findings[i].PeakDispPx > findings[j].PeakDispPx
	})
	const maxWorst = 20
	if len(findings) > maxWorst {
		findings = findings[:maxWorst]
	}
	report.WorstFindings = findings
	report.Passed = report.RiskCombos == 0
	if report.Passed {
		report.Summary = fmt.Sprintf("combo stress passed (%d combos evaluated, 0 risk combos)", report.CombosEvaluated)
	} else {
		report.Summary = fmt.Sprintf("combo stress found %d risk combos across %d evaluated (worst area ratio %.3f on %s)",
			report.RiskCombos, report.CombosEvaluated, findings[0].SignedAreaRatio, findings[0].Part)
	}
	return report, nil
}
