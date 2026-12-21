// Package turnaround compiles multi-view turnaround rigs (front, side right,
// mirrored side left) with staggered stepped handoff schedules, ghosting
// audits, MVC+RBF+ARAP silhouette alignment at the handoff angle, and a
// phase-continuous shared parameter bus.
package turnaround

import (
	"math"
	"sort"
	"strings"
)

// ViewKind identifies a character turnaround view angle.
type ViewKind string

const (
	ViewFront     ViewKind = "front"
	ViewSideRight ViewKind = "side_right"
	ViewSideLeft  ViewKind = "side_left"
	ViewBack      ViewKind = "back"
)

const (
	// DefaultHandoffYawDeg is the default center yaw angle (degrees) where
	// front artwork hands off to the side profile view.
	DefaultHandoffYawDeg = 45.0
	// DefaultStaggerSpreadDeg is the default spread (degrees) controlling
	// staggered per-role cutover offsets around DefaultHandoffYawDeg.
	DefaultStaggerSpreadDeg = 6.0

	// GhostingBandLow and GhostingBandHigh bound the forbidden simultaneous
	// opacity range (0.15, 0.85) that produces crossfade double-image ghosting.
	GhostingBandLow  = 0.15
	GhostingBandHigh = 0.85

	opacitySumTol = 1e-6

	// InterpStepped holds the previous keyframe value until the next keyframe.
	InterpStepped = "Stepped"
	// InterpLinear linearly interpolates between adjacent keyframes.
	InterpLinear = "Linear"
)

// VisibilityKey represents one opacity keyframe along the yaw axis.
type VisibilityKey struct {
	YawDeg  float64 `json:"yaw_deg"`
	Opacity float64 `json:"opacity"`
	Interp  string  `json:"interp"`
}

// HandoffEntry defines the staggered stepped opacity handoff for one part role.
type HandoffEntry struct {
	Role                string          `json:"role"`
	PartID              string          `json:"part_id"`
	CutoverYawDeg       float64         `json:"cutover_yaw_deg"`
	Side                string          `json:"side"` // "L", "R", or ""
	FrontVisibilityKeys []VisibilityKey `json:"front_visibility_keys"`
	SideVisibilityKeys  []VisibilityKey `json:"side_visibility_keys"`
}

// GhostingViolation records a single opacity overlap or sum mismatch sample.
type GhostingViolation struct {
	Role         string  `json:"role"`
	PartID       string  `json:"part_id"`
	YawDeg       float64 `json:"yaw_deg"`
	FrontOpacity float64 `json:"front_opacity"`
	SideOpacity  float64 `json:"side_opacity"`
	SumOpacity   float64 `json:"sum_opacity"`
	Reason       string  `json:"reason"`
}

// GhostingAuditReport summarizes the results of AuditHandoffGhosting.
type GhostingAuditReport struct {
	CheckedPairs   int                 `json:"checked_pairs"`
	CheckedSamples int                 `json:"checked_samples"`
	MaxSumError    float64             `json:"max_sum_error"`
	Violations     []GhostingViolation `json:"violations,omitempty"`
	Passed         bool                `json:"passed"`
}

// StaggeredHandoffSchedule builds crisp Stepped opacity transition tables with
// zero wide crossfade overlap for each entry in partRoles (map[partID]role).
//
// With defaults handoffYawDeg=45 and spreadDeg=6, cutover order is:
// far eyes (38°) < nose (42°) < face (45°) < mouth (48°) < hair/torso/arms (50°).
func StaggeredHandoffSchedule(partRoles map[string]string, handoffYawDeg float64, spreadDeg float64) []HandoffEntry {
	if handoffYawDeg <= 0 {
		handoffYawDeg = DefaultHandoffYawDeg
	}
	if spreadDeg <= 0 {
		spreadDeg = DefaultStaggerSpreadDeg
	}

	entries := make([]HandoffEntry, 0, len(partRoles))
	for partID, role := range partRoles {
		category, side := classifyRole(partID, role)
		cutover := staggeredCutoverYaw(category, handoffYawDeg, spreadDeg)
		entries = append(entries, HandoffEntry{
			Role:          role,
			PartID:        partID,
			CutoverYawDeg: cutover,
			Side:          side,
			FrontVisibilityKeys: []VisibilityKey{
				{YawDeg: 0, Opacity: 1, Interp: InterpStepped},
				{YawDeg: cutover, Opacity: 0, Interp: InterpStepped},
				{YawDeg: 90, Opacity: 0, Interp: InterpStepped},
			},
			SideVisibilityKeys: []VisibilityKey{
				{YawDeg: 0, Opacity: 0, Interp: InterpStepped},
				{YawDeg: cutover, Opacity: 1, Interp: InterpStepped},
				{YawDeg: 90, Opacity: 1, Interp: InterpStepped},
			},
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].CutoverYawDeg != entries[j].CutoverYawDeg {
			return entries[i].CutoverYawDeg < entries[j].CutoverYawDeg
		}
		if entries[i].Role != entries[j].Role {
			return entries[i].Role < entries[j].Role
		}
		return entries[i].PartID < entries[j].PartID
	})
	return entries
}

// AuditHandoffGhosting checks every paired front/side HandoffEntry at each
// sample in yawSamplesDeg (defaulting to -90..90 in 1° steps if empty).
//
// It verifies that:
//  1. frontOpacity(y) + sideOpacity(y) == 1.0 (within 1e-6), and
//  2. NO sample has both frontOpacity(y) and sideOpacity(y) strictly inside (0.15, 0.85).
func AuditHandoffGhosting(entries []HandoffEntry, yawSamplesDeg []float64) GhostingAuditReport {
	samples := yawSamplesDeg
	if len(samples) == 0 {
		samples = make([]float64, 0, 181)
		for y := -90; y <= 90; y++ {
			samples = append(samples, float64(y))
		}
	}

	report := GhostingAuditReport{
		CheckedPairs: len(entries),
		Passed:       true,
	}

	for _, e := range entries {
		for _, y := range samples {
			report.CheckedSamples++
			fOp := EvalVisibilityKeys(e.FrontVisibilityKeys, y)
			sOp := EvalVisibilityKeys(e.SideVisibilityKeys, y)
			sum := fOp + sOp
			sumErr := math.Abs(sum - 1.0)
			if sumErr > report.MaxSumError {
				report.MaxSumError = sumErr
			}

			inGhostBand := fOp > GhostingBandLow && fOp < GhostingBandHigh &&
				sOp > GhostingBandLow && sOp < GhostingBandHigh
			if inGhostBand {
				report.Violations = append(report.Violations, GhostingViolation{
					Role:         e.Role,
					PartID:       e.PartID,
					YawDeg:       y,
					FrontOpacity: fOp,
					SideOpacity:  sOp,
					SumOpacity:   sum,
					Reason:       "ghosting_band",
				})
				report.Passed = false
			}
			if sumErr > opacitySumTol {
				report.Violations = append(report.Violations, GhostingViolation{
					Role:         e.Role,
					PartID:       e.PartID,
					YawDeg:       y,
					FrontOpacity: fOp,
					SideOpacity:  sOp,
					SumOpacity:   sum,
					Reason:       "opacity_sum_mismatch",
				})
				report.Passed = false
			}
		}
	}

	return report
}

// EvalVisibilityKeys evaluates an ordered slice of VisibilityKey at yawDeg.
// If the keys only span non-negative yaws [0, max], negative yawDeg values
// are mirrored symmetrically via |yawDeg|.
// Stepped keys hold their value until the next keyframe (right-continuous).
func EvalVisibilityKeys(keys []VisibilityKey, yawDeg float64) float64 {
	if len(keys) == 0 {
		return 0
	}
	if len(keys) == 1 {
		return keys[0].Opacity
	}

	y := yawDeg
	if keys[0].YawDeg >= 0 && y < 0 {
		y = -y
	}

	if y < keys[0].YawDeg {
		return keys[0].Opacity
	}
	last := keys[len(keys)-1]
	if y >= last.YawDeg {
		return last.Opacity
	}

	for i := 0; i < len(keys)-1; i++ {
		k0 := keys[i]
		k1 := keys[i+1]
		if y >= k0.YawDeg && y < k1.YawDeg {
			if isSteppedInterp(k0.Interp) {
				return k0.Opacity
			}
			span := k1.YawDeg - k0.YawDeg
			if span <= 1e-12 {
				return k1.Opacity
			}
			t := (y - k0.YawDeg) / span
			return k0.Opacity + t*(k1.Opacity-k0.Opacity)
		}
	}
	return last.Opacity
}

func isSteppedInterp(interp string) bool {
	return strings.EqualFold(strings.TrimSpace(interp), InterpStepped)
}

func staggeredCutoverYaw(category string, centerYaw, spread float64) float64 {
	// Default spread=6 around centerYaw=45 yields:
	//   far eye: 38°, far brow: 39°, far ear: 39°, nose: 42°,
	//   face: 45°, near eye/brow: 46°, mouth: 48°,
	//   hair/torso/arm/leg: 50°.
	var frac float64
	switch category {
	case "eye_far":
		frac = -7.0 / 6.0
	case "brow_far", "ear_far":
		frac = -6.0 / 6.0
	case "nose":
		frac = -3.0 / 6.0
	case "face":
		frac = 0.0
	case "eye_near", "brow_near":
		frac = 1.0 / 6.0
	case "mouth":
		frac = 3.0 / 6.0
	case "hair", "torso", "arm", "leg", "ear_near":
		frac = 5.0 / 6.0
	default:
		frac = 0.0
	}
	cut := centerYaw + frac*spread
	if cut < 1.0 {
		cut = 1.0
	} else if cut > 89.0 {
		cut = 89.0
	}
	return cut
}

func tokenizeRole(s string) []string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return nil
	}
	return strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || r == '/' || r == ':' || r == ' '
	})
}

func hasToken(tokens []string, want ...string) bool {
	for _, t := range tokens {
		for _, w := range want {
			if t == w {
				return true
			}
		}
	}
	return false
}

func containsAnySubstr(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func detectSide(tokens []string) string {
	if hasToken(tokens, "l", "left", "far") {
		return "L"
	}
	if hasToken(tokens, "r", "right", "near") {
		return "R"
	}
	return ""
}

// classifyRole maps a partID/role pair to a canonical staggered cutover
// category and normalized side ("L", "R", or "").
func classifyRole(partID, role string) (category string, side string) {
	roleNorm := strings.ToLower(strings.TrimSpace(role))
	idNorm := strings.ToLower(strings.TrimSpace(partID))
	roleTokens := tokenizeRole(role)
	idTokens := tokenizeRole(partID)

	side = detectSide(roleTokens)
	if side == "" {
		side = detectSide(idTokens)
	}

	classifyText := func(norm string, toks []string) string {
		if norm == "" {
			return ""
		}
		if containsAnySubstr(norm, "eyebrow", "brow") {
			if side == "R" || hasToken(toks, "near") {
				return "brow_near"
			}
			return "brow_far"
		}
		if containsAnySubstr(norm, "eye", "iris", "pupil", "lash", "sclera", "eyelid") {
			if side == "R" || hasToken(toks, "near") {
				return "eye_near"
			}
			return "eye_far"
		}
		if containsAnySubstr(norm, "nose", "nostril") {
			return "nose"
		}
		if containsAnySubstr(norm, "mouth", "lip", "teeth", "tongue", "jaw") {
			return "mouth"
		}
		if hasToken(toks, "ear", "ears") || strings.HasPrefix(norm, "ear") {
			if side == "R" || hasToken(toks, "near") {
				return "ear_near"
			}
			if side == "L" || hasToken(toks, "far") {
				return "ear_far"
			}
			return "face"
		}
		if containsAnySubstr(norm, "hair", "bang", "ponytail", "ahoge", "braid") {
			return "hair"
		}
		if containsAnySubstr(norm, "torso", "body", "chest", "waist", "hip", "pelvis", "shirt", "dress", "jacket", "skirt", "cloth", "cape", "coat") {
			return "torso"
		}
		if hasToken(toks, "arm", "arms", "hand", "hands", "sleeve", "shoulder", "forearm", "elbow", "wrist", "finger") ||
			containsAnySubstr(norm, "forearm", "shoulder", "sleeve", "elbow", "wrist") {
			return "arm"
		}
		if hasToken(toks, "leg", "legs", "foot", "feet", "shoe", "thigh", "calf", "knee") ||
			containsAnySubstr(norm, "thigh", "calf", "ankle") {
			return "leg"
		}
		if containsAnySubstr(norm, "face", "head", "cheek", "chin", "forehead", "neck", "skin") {
			return "face"
		}
		return ""
	}

	category = classifyText(roleNorm, roleTokens)
	if category == "" {
		category = classifyText(idNorm, idTokens)
	}
	if category == "" {
		category = "face"
	}
	return category, side
}
