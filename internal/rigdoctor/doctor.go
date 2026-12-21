// Package rigdoctor provides a pure-Go unified multi-angle rig sweep and
// auto-repair orchestrator combining 2D ARAP mesh healing, occlusion bleed
// synthesis, pendulum collision clamping, and turnaround handoff ghosting
// repair.
package rigdoctor

import (
	"fmt"
	"image"
	"math"
	"sort"
	"strings"

	"dezirobroso/internal/collision2d"
	"dezirobroso/internal/meshopt"
	"dezirobroso/internal/turnaround"
)

const (
	CodeFoldedMesh        = "FOLDED_MESH"
	CodeOverstretchedMesh = "OVERSTRETCHED_MESH"
	CodePendulumClipping  = "PENDULUM_CLIPPING"
	CodeHandoffGhosting   = "HANDOFF_GHOSTING"
	CodeOcclusionBleed    = "OCCLUSION_BLEED_APPLIED"

	SeverityError = "error"
	SeverityWarn  = "warn"
	SeverityFixed = "fixed"

	defaultBleedMarginPx   = 8
	defaultMaxStretchRatio = 2.2
	defaultMinAreaRatio    = 0.05
)

// PartInput describes a single mesh part to audit and optionally repair.
type PartInput struct {
	ID           string
	Name         string
	Role         string
	RestVerts    [][2]float64
	Tris         [][3]int
	ParamDeforms map[string][][][2]float64
	Image        *image.NRGBA
	Bounds       [4]float64
}

// PendulumInput describes a pendulum/secondary-motion chain to audit against
// the body collision field.
type PendulumInput struct {
	ID                   string
	Name                 string
	ParameterID          string
	Pivot                [2]float64
	SamplePoints         [][2]float64
	RequestedMaxAngleDeg float64
	ParticleRadius       float64
}

// DoctorInput bundles all rig geometry, pendulums, turnaround handoffs, and
// optional body collision metadata for RunDoctor.
type DoctorInput struct {
	Parts              []PartInput
	Pendulums          []PendulumInput
	TurnaroundHandoffs []turnaround.HandoffEntry
	Bounds             map[string][4]float64
	Roles              map[string]string
	ColliderField      *collision2d.Field
}

// DoctorOptions configures audit thresholds and automated repair passes.
type DoctorOptions struct {
	Fix             bool
	HealARAP        bool
	SynthesizeBleed bool
	BleedMarginPx   int
	ClampCollisions bool
	FixGhosting     bool
	MaxStretchRatio float64
	MinAreaRatio    float64
}

// DefaultDoctorOptions returns the recommended default configuration for RunDoctor.
func DefaultDoctorOptions() DoctorOptions {
	return DoctorOptions{
		Fix:             true,
		HealARAP:        true,
		SynthesizeBleed: false,
		BleedMarginPx:   defaultBleedMarginPx,
		ClampCollisions: true,
		FixGhosting:     true,
		MaxStretchRatio: defaultMaxStretchRatio,
		MinAreaRatio:    defaultMinAreaRatio,
	}
}

// Issue records a single detected or repaired rig defect.
type Issue struct {
	Code      string  `json:"code"`
	PartID    string  `json:"part_id"`
	Param     string  `json:"param,omitempty"`
	Severity  string  `json:"severity"` // "error"|"warn"|"fixed"
	Message   string  `json:"message"`
	BeforeVal float64 `json:"before_val"`
	AfterVal  float64 `json:"after_val"`
}

// RepairedData contains deep-copied repaired rig artifacts produced by RunDoctor.
type RepairedData struct {
	RepairedDeforms  map[string]map[string][][][2]float64 `json:"repaired_deforms,omitempty"`
	ClampedPendulums map[string]float64                   `json:"clamped_pendulums,omitempty"`
	BleedImages      map[string]*meshopt.BleedResult      `json:"-"`
	FixedHandoffs    []turnaround.HandoffEntry            `json:"fixed_handoffs,omitempty"`
}

// DoctorReport summarizes audit findings and auto-repair results.
type DoctorReport struct {
	IssuesFound     int      `json:"issues_found"`
	IssuesFixed     int      `json:"issues_fixed"`
	RemainingIssues int      `json:"remaining_issues"`
	Clean           bool     `json:"clean"`
	Issues          []Issue  `json:"issues,omitempty"`
	Actions         []string `json:"actions,omitempty"`
}

// RunDoctor sweeps mesh deformations (including extreme combined poses),
// pendulums, turnaround handoffs, and optional occlusion bleed candidates,
// automatically repairing enabled defect classes when opts.Fix is true.
//
// Invariants:
//   - report.IssuesFound == report.IssuesFixed + report.RemainingIssues
//   - report.Clean == (report.RemainingIssues == 0)
func RunDoctor(input DoctorInput, opts DoctorOptions) (*DoctorReport, *RepairedData, error) {
	bleedMargin := opts.BleedMarginPx
	if bleedMargin <= 0 {
		bleedMargin = defaultBleedMarginPx
	}
	maxStretch := opts.MaxStretchRatio
	if maxStretch <= 1.0 {
		maxStretch = defaultMaxStretchRatio
	}
	minAreaRatio := opts.MinAreaRatio
	if minAreaRatio <= 0 {
		minAreaRatio = defaultMinAreaRatio
	}

	report := &DoctorReport{}
	repaired := &RepairedData{
		RepairedDeforms:  make(map[string]map[string][][][2]float64),
		ClampedPendulums: make(map[string]float64),
		BleedImages:      make(map[string]*meshopt.BleedResult),
	}

	addIssue := func(iss Issue) {
		report.Issues = append(report.Issues, iss)
		report.IssuesFound++
		if iss.Severity == SeverityFixed {
			report.IssuesFixed++
		} else {
			report.RemainingIssues++
		}
	}

	// 1. Mesh deform sweep (single keyforms + extreme combined poses) & ARAP healing.
	for _, part := range input.Parts {
		if len(part.ParamDeforms) == 0 || len(part.RestVerts) == 0 || len(part.Tris) == 0 {
			continue
		}
		paramNames := sortedKeys(part.ParamDeforms)
		partDeforms := clonePartDeforms(part.ParamDeforms)
		repaired.RepairedDeforms[part.ID] = partDeforms

		for _, paramName := range paramNames {
			keyforms := partDeforms[paramName]
			for ki, deltas := range keyforms {
				if len(deltas) != len(part.RestVerts) {
					return nil, nil, fmt.Errorf("rigdoctor: part %q param %q keyform %d has %d deltas, want %d", part.ID, paramName, ki, len(deltas), len(part.RestVerts))
				}
				deformed := applyDeltas(part.RestVerts, deltas)
				metrics, err := meshopt.ComputeMeshMetrics(part.RestVerts, deformed, part.Tris, minAreaRatio)
				if err != nil {
					return nil, nil, fmt.Errorf("rigdoctor: part %q param %q keyform %d metrics: %w", part.ID, paramName, ki, err)
				}
				hasFold := metrics.FoldedTriangles > 0
				hasStretch := metrics.MaxStretch > maxStretch
				if !hasFold && !hasStretch {
					continue
				}

				paramLabel := fmt.Sprintf("%s[%d]", paramName, ki)
				afterFolds := metrics.FoldedTriangles
				afterStretch := metrics.MaxStretch
				healed := false

				if opts.Fix && opts.HealARAP {
					healRes, err := meshopt.HealMeshDeform(part.RestVerts, deltas, part.Tris, meshopt.HealOptions{
						MaxStretchRatio: maxStretch,
						MinAreaRatio:    minAreaRatio,
					})
					if err != nil {
						return nil, nil, fmt.Errorf("rigdoctor: heal part %q param %q keyform %d: %w", part.ID, paramName, ki, err)
					}
					partDeforms[paramName][ki] = cloneVec2Slice(healRes.Deltas)
					afterFolds = healRes.AfterFolds
					afterStretch = healRes.AfterMaxStretch
					healed = true
					report.Actions = append(report.Actions,
						fmt.Sprintf("ARAP healed %s %s (folds %d->%d, maxStretch %.2f->%.2f)",
							part.ID, paramLabel, healRes.BeforeFolds, healRes.AfterFolds, healRes.BeforeMaxStretch, healRes.AfterMaxStretch))
				}

				if hasFold {
					sev := SeverityError
					msg := fmt.Sprintf("part %q %s has %d folded triangle(s)", part.ID, paramLabel, metrics.FoldedTriangles)
					if healed && afterFolds == 0 {
						sev = SeverityFixed
						msg = fmt.Sprintf("healed %d folded triangle(s) on part %q %s via 2D ARAP", metrics.FoldedTriangles, part.ID, paramLabel)
					}
					addIssue(Issue{
						Code:      CodeFoldedMesh,
						PartID:    part.ID,
						Param:     paramLabel,
						Severity:  sev,
						Message:   msg,
						BeforeVal: float64(metrics.FoldedTriangles),
						AfterVal:  float64(afterFolds),
					})
				}

				if hasStretch {
					sev := SeverityWarn
					msg := fmt.Sprintf("part %q %s max stretch %.2f exceeds %.2f", part.ID, paramLabel, metrics.MaxStretch, maxStretch)
					if healed && afterStretch <= maxStretch {
						sev = SeverityFixed
						msg = fmt.Sprintf("relaxed overstretch on part %q %s from %.2f to %.2f via 2D ARAP", part.ID, paramLabel, metrics.MaxStretch, afterStretch)
					}
					addIssue(Issue{
						Code:      CodeOverstretchedMesh,
						PartID:    part.ID,
						Param:     paramLabel,
						Severity:  sev,
						Message:   msg,
						BeforeVal: metrics.MaxStretch,
						AfterVal:  afterStretch,
					})
				}
			}
		}

		// Pairwise extreme combined pose sweep on the (potentially healed) keyforms.
		if len(paramNames) >= 2 {
			if err := auditCombinedPoses(part, paramNames, partDeforms, opts, maxStretch, minAreaRatio, addIssue, report); err != nil {
				return nil, nil, err
			}
		}
	}

	// 2. Pendulum anti-clipping sweep & clamp.
	field := input.ColliderField
	if field == nil && len(input.Pendulums) > 0 {
		bounds, roles := mergeBoundsAndRoles(input)
		field = collision2d.AutoBodyColliders(bounds, roles)
	}

	for _, p := range input.Pendulums {
		spec := collision2d.SwingSpec{
			PartID:               p.ID,
			Pivot:                p.Pivot,
			SamplePoints:         p.SamplePoints,
			RequestedMaxAngleDeg: p.RequestedMaxAngleDeg,
			ParticleRadius:       p.ParticleRadius,
		}
		res := collision2d.AuditAndClampSwing(spec, field)
		if opts.Fix && opts.ClampCollisions {
			repaired.ClampedPendulums[p.ID] = res.SafeMaxAngleDeg
		}
		if !res.Clipped {
			continue
		}

		sev := SeverityError
		afterPen := res.MaxPenetrationPx
		msg := fmt.Sprintf("pendulum %q clips [%s] by %.2fpx across ±%.1f°",
			p.ID, strings.Join(res.CollidingIDs, ","), res.MaxPenetrationPx, res.RequestedMaxAngleDeg)

		if opts.Fix && opts.ClampCollisions {
			verifySpec := spec
			verifySpec.RequestedMaxAngleDeg = res.SafeMaxAngleDeg
			verifyRes := collision2d.AuditAndClampSwing(verifySpec, field)
			afterPen = verifyRes.MaxPenetrationPx
			if !verifyRes.Clipped {
				sev = SeverityFixed
				msg = fmt.Sprintf("clamped pendulum %q from ±%.1f° to ±%.2f° (penetration %.2fpx->0px)",
					p.ID, res.RequestedMaxAngleDeg, res.SafeMaxAngleDeg, res.MaxPenetrationPx)
			} else {
				msg = fmt.Sprintf("pendulum %q still clips [%s] at 0° rest pose (%.2fpx)",
					p.ID, strings.Join(verifyRes.CollidingIDs, ","), verifyRes.MaxPenetrationPx)
			}
			report.Actions = append(report.Actions,
				fmt.Sprintf("Clamped pendulum %s max angle %.1f°->%.2f° (pen %.2fpx->%.2fpx)",
					p.ID, res.RequestedMaxAngleDeg, res.SafeMaxAngleDeg, res.MaxPenetrationPx, afterPen))
		}

		addIssue(Issue{
			Code:      CodePendulumClipping,
			PartID:    p.ID,
			Param:     p.ParameterID,
			Severity:  sev,
			Message:   msg,
			BeforeVal: res.MaxPenetrationPx,
			AfterVal:  afterPen,
		})
	}

	// 3. Turnaround handoff ghosting audit & stepped cutover repair.
	if len(input.TurnaroundHandoffs) > 0 {
		audit := turnaround.AuditHandoffGhosting(input.TurnaroundHandoffs, nil)
		beforeCounts := countViolationsByEntry(audit.Violations)
		fixedHandoffs := cloneHandoffEntries(input.TurnaroundHandoffs)

		repairedAny := false
		if opts.Fix && opts.FixGhosting && !audit.Passed {
			for i := range fixedHandoffs {
				e := &fixedHandoffs[i]
				key := handoffEntryKey(e.PartID, e.Role)
				if beforeCounts[key] == 0 {
					continue
				}
				cutover := e.CutoverYawDeg
				if cutover <= 0 || cutover >= 90 || math.IsNaN(cutover) || math.IsInf(cutover, 0) {
					sched := turnaround.StaggeredHandoffSchedule(
						map[string]string{e.PartID: e.Role},
						turnaround.DefaultHandoffYawDeg,
						turnaround.DefaultStaggerSpreadDeg,
					)
					if len(sched) > 0 {
						cutover = sched[0].CutoverYawDeg
					} else {
						cutover = turnaround.DefaultHandoffYawDeg
					}
				}
				e.CutoverYawDeg = cutover
				e.FrontVisibilityKeys = []turnaround.VisibilityKey{
					{YawDeg: 0, Opacity: 1, Interp: turnaround.InterpStepped},
					{YawDeg: cutover, Opacity: 0, Interp: turnaround.InterpStepped},
					{YawDeg: 90, Opacity: 0, Interp: turnaround.InterpStepped},
				}
				e.SideVisibilityKeys = []turnaround.VisibilityKey{
					{YawDeg: 0, Opacity: 0, Interp: turnaround.InterpStepped},
					{YawDeg: cutover, Opacity: 1, Interp: turnaround.InterpStepped},
					{YawDeg: 90, Opacity: 1, Interp: turnaround.InterpStepped},
				}
				repairedAny = true
				report.Actions = append(report.Actions,
					fmt.Sprintf("Converted turnaround handoff %s (%s) to Stepped cutover at %.1f°", e.PartID, e.Role, cutover))
			}
		}

		repaired.FixedHandoffs = fixedHandoffs

		var afterCounts map[string]int
		if repairedAny {
			reAudit := turnaround.AuditHandoffGhosting(fixedHandoffs, nil)
			afterCounts = countViolationsByEntry(reAudit.Violations)
		}

		// Emit one issue per offending handoff entry in deterministic input order.
		seenKeys := make(map[string]struct{}, len(beforeCounts))
		for _, e := range input.TurnaroundHandoffs {
			key := handoffEntryKey(e.PartID, e.Role)
			beforeN := beforeCounts[key]
			if beforeN == 0 {
				continue
			}
			if _, done := seenKeys[key]; done {
				continue
			}
			seenKeys[key] = struct{}{}

			sev := SeverityError
			afterN := beforeN
			msg := fmt.Sprintf("turnaround handoff %q (%s) has %d ghosting/opacity violations", e.PartID, e.Role, beforeN)
			if repairedAny {
				afterN = afterCounts[key]
				if afterN == 0 {
					sev = SeverityFixed
					msg = fmt.Sprintf("converted turnaround handoff %q (%s) to tight Stepped cutover (%d->0 violations)", e.PartID, e.Role, beforeN)
				}
			}
			addIssue(Issue{
				Code:      CodeHandoffGhosting,
				PartID:    e.PartID,
				Param:     "Head::Yaw",
				Severity:  sev,
				Message:   msg,
				BeforeVal: float64(beforeN),
				AfterVal:  float64(afterN),
			})
		}
	}

	// 4. Occlusion bleed synthesis on flagged joint/neck/arm parts.
	if opts.Fix && opts.SynthesizeBleed {
		for _, part := range input.Parts {
			if part.Image == nil || part.Image.Bounds().Empty() {
				continue
			}
			if !isBleedCandidateRole(part.Role, part.ID, part.Name) {
				continue
			}
			bleedRes, err := meshopt.SynthesizeBleed(part.Image, meshopt.BleedOptions{
				MarginPx:     bleedMargin,
				ExpandCanvas: true,
			})
			if err != nil {
				return nil, nil, fmt.Errorf("rigdoctor: synthesize bleed for part %q: %w", part.ID, err)
			}
			repaired.BleedImages[part.ID] = bleedRes
			if bleedRes.AddedPixels > 0 {
				addIssue(Issue{
					Code:      CodeOcclusionBleed,
					PartID:    part.ID,
					Severity:  SeverityFixed,
					Message:   fmt.Sprintf("synthesized %dpx occlusion bleed on part %q (%d pixels added)", bleedMargin, part.ID, bleedRes.AddedPixels),
					BeforeVal: 0,
					AfterVal:  float64(bleedRes.AddedPixels),
				})
				report.Actions = append(report.Actions,
					fmt.Sprintf("Synthesized %dpx occlusion bleed on %s (+%d px)", bleedMargin, part.ID, bleedRes.AddedPixels))
			}
		}
	}

	report.Clean = report.RemainingIssues == 0
	return report, repaired, nil
}

func auditCombinedPoses(
	part PartInput,
	paramNames []string,
	partDeforms map[string][][][2]float64,
	opts DoctorOptions,
	maxStretch, minAreaRatio float64,
	addIssue func(Issue),
	report *DoctorReport,
) error {
	// Pick the highest-energy keyform index per param as its extreme pose.
	type extremeKey struct {
		param  string
		idx    int
		energy float64
	}
	extremes := make([]extremeKey, 0, len(paramNames))
	for _, p := range paramNames {
		kfs := partDeforms[p]
		bestIdx := -1
		bestEnergy := 0.0
		for ki, deltas := range kfs {
			e := deltaEnergy(deltas)
			if e > bestEnergy {
				bestEnergy = e
				bestIdx = ki
			}
		}
		if bestIdx >= 0 && bestEnergy > 1e-9 {
			extremes = append(extremes, extremeKey{param: p, idx: bestIdx, energy: bestEnergy})
		}
	}

	n := len(part.RestVerts)
	for i := 0; i < len(extremes); i++ {
		for j := i + 1; j < len(extremes); j++ {
			a, b := extremes[i], extremes[j]
			da := partDeforms[a.param][a.idx]
			db := partDeforms[b.param][b.idx]
			combined := make([][2]float64, n)
			for v := 0; v < n; v++ {
				combined[v] = [2]float64{da[v][0] + db[v][0], da[v][1] + db[v][1]}
			}
			metrics, err := meshopt.ComputeMeshMetrics(part.RestVerts, applyDeltas(part.RestVerts, combined), part.Tris, minAreaRatio)
			if err != nil {
				return fmt.Errorf("rigdoctor: combined pose %s+%s on %q: %w", a.param, b.param, part.ID, err)
			}
			hasFold := metrics.FoldedTriangles > 0
			hasStretch := metrics.MaxStretch > maxStretch
			if !hasFold && !hasStretch {
				continue
			}

			paramLabel := fmt.Sprintf("%s[%d]+%s[%d]", a.param, a.idx, b.param, b.idx)
			afterFolds := metrics.FoldedTriangles
			afterStretch := metrics.MaxStretch
			healed := false

			if opts.Fix && opts.HealARAP {
				healRes, err := meshopt.HealMeshDeform(part.RestVerts, combined, part.Tris, meshopt.HealOptions{
					MaxStretchRatio: maxStretch,
					MinAreaRatio:    minAreaRatio,
				})
				if err != nil {
					return fmt.Errorf("rigdoctor: heal combined pose %s on %q: %w", paramLabel, part.ID, err)
				}
				// Split the residual correction evenly across the two contributing extreme keyforms
				// so their sum matches the healed fold-free pose.
				for v := 0; v < n; v++ {
					cx := 0.5 * (healRes.Deltas[v][0] - combined[v][0])
					cy := 0.5 * (healRes.Deltas[v][1] - combined[v][1])
					partDeforms[a.param][a.idx][v][0] += cx
					partDeforms[a.param][a.idx][v][1] += cy
					partDeforms[b.param][b.idx][v][0] += cx
					partDeforms[b.param][b.idx][v][1] += cy
				}
				afterFolds = healRes.AfterFolds
				afterStretch = healRes.AfterMaxStretch
				healed = true
				report.Actions = append(report.Actions,
					fmt.Sprintf("ARAP healed combined pose %s %s (folds %d->%d, maxStretch %.2f->%.2f)",
						part.ID, paramLabel, healRes.BeforeFolds, healRes.AfterFolds, healRes.BeforeMaxStretch, healRes.AfterMaxStretch))
			}

			if hasFold {
				sev := SeverityError
				msg := fmt.Sprintf("part %q combined pose %s has %d folded triangle(s)", part.ID, paramLabel, metrics.FoldedTriangles)
				if healed && afterFolds == 0 {
					sev = SeverityFixed
					msg = fmt.Sprintf("healed combined pose %s on part %q (%d->0 folds)", paramLabel, part.ID, metrics.FoldedTriangles)
				}
				addIssue(Issue{
					Code:      CodeFoldedMesh,
					PartID:    part.ID,
					Param:     paramLabel,
					Severity:  sev,
					Message:   msg,
					BeforeVal: float64(metrics.FoldedTriangles),
					AfterVal:  float64(afterFolds),
				})
			}
			if hasStretch {
				sev := SeverityWarn
				msg := fmt.Sprintf("part %q combined pose %s max stretch %.2f exceeds %.2f", part.ID, paramLabel, metrics.MaxStretch, maxStretch)
				if healed && afterStretch <= maxStretch {
					sev = SeverityFixed
					msg = fmt.Sprintf("relaxed combined pose %s on part %q from %.2f to %.2f", paramLabel, part.ID, metrics.MaxStretch, afterStretch)
				}
				addIssue(Issue{
					Code:      CodeOverstretchedMesh,
					PartID:    part.ID,
					Param:     paramLabel,
					Severity:  sev,
					Message:   msg,
					BeforeVal: metrics.MaxStretch,
					AfterVal:  afterStretch,
				})
			}
		}
	}
	return nil
}

func mergeBoundsAndRoles(input DoctorInput) (map[string][4]float64, map[string]string) {
	bounds := make(map[string][4]float64, len(input.Bounds)+len(input.Parts))
	roles := make(map[string]string, len(input.Roles)+len(input.Parts))
	for _, p := range input.Parts {
		if p.ID == "" {
			continue
		}
		if hasValidBounds(p.Bounds) {
			bounds[p.ID] = p.Bounds
		}
		if p.Role != "" {
			roles[p.ID] = p.Role
		}
	}
	for id, b := range input.Bounds {
		if hasValidBounds(b) {
			bounds[id] = b
		}
	}
	for id, r := range input.Roles {
		if r != "" {
			roles[id] = r
		}
	}
	return bounds, roles
}

func hasValidBounds(b [4]float64) bool {
	return math.Abs(b[2]-b[0]) > 0 && math.Abs(b[3]-b[1]) > 0
}

func isBleedCandidateRole(role, id, name string) bool {
	combined := strings.ToLower(role + " " + id + " " + name)
	tokens := []string{
		"neck", "arm", "shoulder", "elbow", "wrist", "forearm", "upperarm",
		"hand", "sleeve", "joint", "torso", "chest", "waist", "leg", "thigh",
		"knee", "calf", "ankle", "ear", "jaw", "chin", "collar", "head",
	}
	for _, tok := range tokens {
		if strings.Contains(combined, tok) {
			return true
		}
	}
	return false
}

func handoffEntryKey(partID, role string) string {
	return partID + "\x00" + role
}

func countViolationsByEntry(violations []turnaround.GhostingViolation) map[string]int {
	counts := make(map[string]int)
	for _, v := range violations {
		counts[handoffEntryKey(v.PartID, v.Role)]++
	}
	return counts
}

func cloneHandoffEntries(in []turnaround.HandoffEntry) []turnaround.HandoffEntry {
	out := make([]turnaround.HandoffEntry, len(in))
	for i, e := range in {
		cp := e
		if len(e.FrontVisibilityKeys) > 0 {
			cp.FrontVisibilityKeys = make([]turnaround.VisibilityKey, len(e.FrontVisibilityKeys))
			copy(cp.FrontVisibilityKeys, e.FrontVisibilityKeys)
		}
		if len(e.SideVisibilityKeys) > 0 {
			cp.SideVisibilityKeys = make([]turnaround.VisibilityKey, len(e.SideVisibilityKeys))
			copy(cp.SideVisibilityKeys, e.SideVisibilityKeys)
		}
		out[i] = cp
	}
	return out
}

func clonePartDeforms(in map[string][][][2]float64) map[string][][][2]float64 {
	out := make(map[string][][][2]float64, len(in))
	for k, kfs := range in {
		cpKFs := make([][][2]float64, len(kfs))
		for i, deltas := range kfs {
			cpKFs[i] = cloneVec2Slice(deltas)
		}
		out[k] = cpKFs
	}
	return out
}

func cloneVec2Slice(in [][2]float64) [][2]float64 {
	if in == nil {
		return nil
	}
	out := make([][2]float64, len(in))
	copy(out, in)
	return out
}

func applyDeltas(rest, deltas [][2]float64) [][2]float64 {
	out := make([][2]float64, len(rest))
	for i, p := range rest {
		out[i] = [2]float64{p[0] + deltas[i][0], p[1] + deltas[i][1]}
	}
	return out
}

func deltaEnergy(deltas [][2]float64) float64 {
	var sum float64
	for _, d := range deltas {
		sum += d[0]*d[0] + d[1]*d[1]
	}
	return sum
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
