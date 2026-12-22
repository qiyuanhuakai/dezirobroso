package rigmirror

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// Direction indicates which side acts as the source of the mirror operation.
type Direction string

const (
	// DirLeftToRight mirrors left-side rig data onto the right side.
	DirLeftToRight Direction = "left_to_right"
	// DirRightToLeft mirrors right-side rig data onto the left side.
	DirRightToLeft Direction = "right_to_left"
)

const (
	defaultDetuneRatio = 0.12
	maxDetuneRatio     = 0.25
	minPendulumFreq    = 0.051
)

// Options configures symmetric rig mirroring.
type Options struct {
	Direction     Direction
	CanvasWidth   float64
	DetuneRatio   float64
	ExplicitPairs map[string]string
}

// PartMeta describes a rig part considered during symmetric pairing.
type PartMeta struct {
	ID      string
	Name    string
	CenterX float64
}

// MirrorPair records a matched source/target pair and how it was paired.
type MirrorPair struct {
	SourceID   string
	TargetID   string
	SourceName string
	TargetName string
	Method     string // "explicit", "name_match", "centroid_mirror"
}

// MirrorReport summarizes a completed rig mirror pass.
type MirrorReport struct {
	Direction          Direction
	Pairs              []MirrorPair
	TopologiesMirrored int
	DeformsMirrored    int
	ChannelsMirrored   int
	PendulumsMirrored  int
	Skipped            []string
}

// DefaultOptions returns sensible defaults for left-to-right mirroring.
func DefaultOptions() Options {
	return Options{
		Direction:   DirLeftToRight,
		DetuneRatio: defaultDetuneRatio,
	}
}

func normalizeDirection(dir Direction) Direction {
	if dir == DirRightToLeft {
		return DirRightToLeft
	}
	return DirLeftToRight
}

func clampDetune(ratio float64) float64 {
	if math.IsNaN(ratio) || ratio < 0 {
		return 0
	}
	if ratio > maxDetuneRatio {
		return maxDetuneRatio
	}
	return ratio
}

var (
	reWordLeftRight  = regexp.MustCompile(`(?i)(^|[^a-z])(left|right)([^a-z]|$)`)
	reCamelLeftRight = regexp.MustCompile(`(Left|Right)([A-Z0-9]|$)`)
	reShortLR        = regexp.MustCompile(`(?i)(^|[\s._-])(l|r)([\s._-]|$)`)
)

const sideTokenPlaceholder = "\x00SIDE\x00"

// extractSide splits a part name into its normalized canonical key and side ("left" or "right").
// Returns ("", "") if the name does not unambiguously denote a left/right side.
func extractSide(name string) (canon, side string) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", ""
	}

	// 1. CJK tokens: 左 / 右.
	hasLeftCJK := strings.Contains(trimmed, "左")
	hasRightCJK := strings.Contains(trimmed, "右")
	if hasLeftCJK != hasRightCJK {
		if hasLeftCJK {
			return strings.ToLower(strings.ReplaceAll(trimmed, "左", sideTokenPlaceholder)), "left"
		}
		return strings.ToLower(strings.ReplaceAll(trimmed, "右", sideTokenPlaceholder)), "right"
	}

	// 2. Delimited EN word tokens: left / right.
	if matches := reWordLeftRight.FindAllStringSubmatchIndex(trimmed, -1); len(matches) == 1 {
		m := matches[0]
		tok := strings.ToLower(trimmed[m[4]:m[5]])
		c := strings.ToLower(trimmed[:m[4]] + sideTokenPlaceholder + trimmed[m[5]:])
		return c, tok
	}

	// 3. CamelCase EN tokens: LeftEye / RightEye / eyeLeft / eyeRight.
	if matches := reCamelLeftRight.FindAllStringSubmatchIndex(trimmed, -1); len(matches) == 1 {
		m := matches[0]
		tok := strings.ToLower(trimmed[m[2]:m[3]])
		c := strings.ToLower(trimmed[:m[2]] + sideTokenPlaceholder + trimmed[m[3]:])
		return c, tok
	}

	// 4. Delimited single-letter tokens: _l/_r, -l/-r, .l/.r, " l"/" r", l_/r_, etc.
	// Require at least one separator in the match so bare single-letter names "L"/"R"
	// only match if they are exact single-character names? Actually bare "L"/"R" with no
	// other text is unambiguous, so allow exact single char or delimited token.
	if matches := reShortLR.FindAllStringSubmatchIndex(trimmed, -1); len(matches) == 1 {
		m := matches[0]
		hasSep := (m[3] > m[2]) || (m[7] > m[6])
		if hasSep || len(trimmed) == 1 {
			short := strings.ToLower(trimmed[m[4]:m[5]])
			side = "left"
			if short == "r" {
				side = "right"
			}
			c := strings.ToLower(trimmed[:m[4]] + sideTokenPlaceholder + trimmed[m[5]:])
			return c, side
		}
	}

	return "", ""
}

// MatchSymmetricPairs matches left/right symmetric parts in three passes:
// explicit pairs, EN/CJK name matching, and centroid mirroring around CanvasWidth/2.
func MatchSymmetricPairs(parts []PartMeta, opts Options) []MirrorPair {
	dir := normalizeDirection(opts.Direction)

	byID := make(map[string]PartMeta, len(parts))
	for _, p := range parts {
		byID[p.ID] = p
	}
	used := make(map[string]bool, len(parts))
	var pairs []MirrorPair

	// Pass 1: Explicit pairs.
	if len(opts.ExplicitPairs) > 0 {
		keys := make([]string, 0, len(opts.ExplicitPairs))
		for k := range opts.ExplicitPairs {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, srcID := range keys {
			dstID := opts.ExplicitPairs[srcID]
			if srcID == dstID || used[srcID] || used[dstID] {
				continue
			}
			src, okS := byID[srcID]
			dst, okD := byID[dstID]
			if !okS || !okD {
				continue
			}
			used[srcID] = true
			used[dstID] = true
			pairs = append(pairs, MirrorPair{
				SourceID:   src.ID,
				TargetID:   dst.ID,
				SourceName: src.Name,
				TargetName: dst.Name,
				Method:     "explicit",
			})
		}
	}

	// Pass 2: Normalized EN + CJK left/right name swaps.
	type sideGroup struct {
		left  []PartMeta
		right []PartMeta
	}
	groups := make(map[string]*sideGroup)
	var groupKeys []string
	for _, p := range parts {
		if used[p.ID] {
			continue
		}
		canon, side := extractSide(p.Name)
		if canon == "" || side == "" {
			continue
		}
		g, ok := groups[canon]
		if !ok {
			g = &sideGroup{}
			groups[canon] = g
			groupKeys = append(groupKeys, canon)
		}
		if side == "left" {
			g.left = append(g.left, p)
		} else {
			g.right = append(g.right, p)
		}
	}
	sort.Strings(groupKeys)
	for _, key := range groupKeys {
		g := groups[key]
		sort.Slice(g.left, func(i, j int) bool { return g.left[i].ID < g.left[j].ID })
		sort.Slice(g.right, func(i, j int) bool { return g.right[i].ID < g.right[j].ID })
		n := len(g.left)
		if len(g.right) < n {
			n = len(g.right)
		}
		for i := 0; i < n; i++ {
			leftP := g.left[i]
			rightP := g.right[i]
			if used[leftP.ID] || used[rightP.ID] {
				continue
			}
			src, dst := leftP, rightP
			if dir == DirRightToLeft {
				src, dst = rightP, leftP
			}
			used[src.ID] = true
			used[dst.ID] = true
			pairs = append(pairs, MirrorPair{
				SourceID:   src.ID,
				TargetID:   dst.ID,
				SourceName: src.Name,
				TargetName: dst.Name,
				Method:     "name_match",
			})
		}
	}

	// Pass 3: Symmetric CenterX mirror around CanvasWidth/2.
	if opts.CanvasWidth > 0 {
		mid := opts.CanvasWidth / 2.0
		tol := math.Max(1.0, opts.CanvasWidth*0.05)
		midEps := math.Max(1e-3, opts.CanvasWidth*1e-4)

		var srcCandidates, dstCandidates []PartMeta
		for _, p := range parts {
			if used[p.ID] {
				continue
			}
			if math.Abs(p.CenterX-mid) <= midEps {
				continue
			}
			if dir == DirLeftToRight {
				if p.CenterX < mid {
					srcCandidates = append(srcCandidates, p)
				} else {
					dstCandidates = append(dstCandidates, p)
				}
			} else {
				if p.CenterX > mid {
					srcCandidates = append(srcCandidates, p)
				} else {
					dstCandidates = append(dstCandidates, p)
				}
			}
		}

		type candPair struct {
			src PartMeta
			dst PartMeta
			err float64
		}
		var cands []candPair
		for _, s := range srcCandidates {
			for _, d := range dstCandidates {
				mirrorErr := math.Abs((s.CenterX + d.CenterX) - opts.CanvasWidth)
				if mirrorErr <= tol {
					cands = append(cands, candPair{src: s, dst: d, err: mirrorErr})
				}
			}
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].err != cands[j].err {
				return cands[i].err < cands[j].err
			}
			if cands[i].src.ID != cands[j].src.ID {
				return cands[i].src.ID < cands[j].src.ID
			}
			return cands[i].dst.ID < cands[j].dst.ID
		})
		for _, c := range cands {
			if used[c.src.ID] || used[c.dst.ID] {
				continue
			}
			used[c.src.ID] = true
			used[c.dst.ID] = true
			pairs = append(pairs, MirrorPair{
				SourceID:   c.src.ID,
				TargetID:   c.dst.ID,
				SourceName: c.src.Name,
				TargetName: c.dst.Name,
				Method:     "centroid_mirror",
			})
		}
	}

	return pairs
}

// MirrorTopology mirrors X on both xy and uv (x' = 1 - x) and swaps triangle
// winding (tri[1] <-> tri[2]) so signed area polarity is strictly preserved.
func MirrorTopology(xy, uv []float64, indices []int) (mXY, mUV []float64, mIdx []int, err error) {
	if len(xy)%2 != 0 {
		return nil, nil, nil, errors.New("rigmirror: xy length must be even")
	}
	if len(uv)%2 != 0 {
		return nil, nil, nil, errors.New("rigmirror: uv length must be even")
	}
	if len(xy) != len(uv) {
		return nil, nil, nil, fmt.Errorf("rigmirror: xy length (%d) must equal uv length (%d)", len(xy), len(uv))
	}
	if len(indices)%3 != 0 {
		return nil, nil, nil, errors.New("rigmirror: indices length must be a multiple of 3")
	}
	vertCount := len(xy) / 2
	for i, idx := range indices {
		if idx < 0 || idx >= vertCount {
			return nil, nil, nil, fmt.Errorf("rigmirror: index %d out of bounds [0, %d) at position %d", idx, vertCount, i)
		}
	}

	mXY = make([]float64, len(xy))
	for i := 0; i < len(xy); i += 2 {
		mXY[i] = 1.0 - xy[i]
		mXY[i+1] = xy[i+1]
	}

	mUV = make([]float64, len(uv))
	for i := 0; i < len(uv); i += 2 {
		mUV[i] = 1.0 - uv[i]
		mUV[i+1] = uv[i+1]
	}

	mIdx = make([]int, len(indices))
	for t := 0; t < len(indices); t += 3 {
		mIdx[t] = indices[t]
		mIdx[t+1] = indices[t+2]
		mIdx[t+2] = indices[t+1]
	}

	return mXY, mUV, mIdx, nil
}

func xCenter(verts [][2]float64) float64 {
	if len(verts) == 0 {
		return 0
	}
	minX, maxX := verts[0][0], verts[0][0]
	for _, v := range verts[1:] {
		if v[0] < minX {
			minX = v[0]
		}
		if v[0] > maxX {
			maxX = v[0]
		}
	}
	return (minX + maxX) / 2.0
}

// MirrorDeformations transfers per-frame deformation offsets from source to destination vertices.
// When vertex counts match, offsets are mapped 1:1 (negating dx when flipX is true).
// When vertex counts differ, nearest-neighbor transfer is performed after mirroring srcVerts
// around their X center (aligned to dstVerts' X center so asymmetric or offset meshes map cleanly).
// Returned slices are always freshly allocated with no aliasing.
func MirrorDeformations(srcVerts, dstVerts [][2]float64, srcOffsets [][][2]float32, flipX bool) [][][2]float32 {
	if srcOffsets == nil {
		return nil
	}
	out := make([][][2]float32, len(srcOffsets))
	if len(srcOffsets) == 0 {
		return out
	}

	sx := float32(1.0)
	if flipX {
		sx = -1.0
	}

	// Same vertex count: direct 1:1 transfer.
	if len(srcVerts) == len(dstVerts) {
		for f, frame := range srcOffsets {
			n := len(dstVerts)
			if len(srcVerts) == 0 && len(dstVerts) == 0 {
				n = len(frame)
			}
			row := make([][2]float32, n)
			for i := 0; i < n && i < len(frame); i++ {
				dx := frame[i][0] * sx
				if dx == 0 {
					dx = 0
				}
				row[i] = [2]float32{dx, frame[i][1]}
			}
			out[f] = row
		}
		return out
	}

	// Mismatched vertex counts: nearest-neighbor lookup.
	if len(srcVerts) == 0 || len(dstVerts) == 0 {
		for f := range srcOffsets {
			out[f] = make([][2]float32, len(dstVerts))
		}
		return out
	}

	srcCX := xCenter(srcVerts)
	dstCX := xCenter(dstVerts)
	mappedSrc := make([][2]float64, len(srcVerts))
	for i, v := range srcVerts {
		var mx float64
		if flipX {
			mx = dstCX + (srcCX - v[0])
		} else {
			mx = dstCX + (v[0] - srcCX)
		}
		mappedSrc[i] = [2]float64{mx, v[1]}
	}

	nn := make([]int, len(dstVerts))
	for i, dv := range dstVerts {
		bestIdx := 0
		bestDist := math.Inf(1)
		for j, sv := range mappedSrc {
			dx := sv[0] - dv[0]
			dy := sv[1] - dv[1]
			d2 := dx*dx + dy*dy
			if d2 < bestDist {
				bestDist = d2
				bestIdx = j
			}
		}
		nn[i] = bestIdx
	}

	for f, frame := range srcOffsets {
		row := make([][2]float32, len(dstVerts))
		for i, srcIdx := range nn {
			if srcIdx < len(frame) {
				dx := frame[srcIdx][0] * sx
				if dx == 0 {
					dx = 0
				}
				row[i] = [2]float32{dx, frame[srcIdx][1]}
			}
		}
		out[f] = row
	}
	return out
}

// MirrorChannelValues returns a fresh slice with X-translation and Z-rotation values negated,
// while preserving Y-translation, scale, opacity, and z_sort channels.
func MirrorChannelValues(property string, values []float32) []float32 {
	if values == nil {
		return nil
	}
	out := make([]float32, len(values))
	copy(out, values)

	switch strings.ToLower(strings.TrimSpace(property)) {
	case "translate_x", "rotate_z", "transform.t.x", "transform.r.z":
		for i := range out {
			if out[i] != 0 {
				out[i] = -out[i]
			}
		}
	}
	return out
}

// MirrorPivot reflects a pivot's X coordinate across canvasWidth/2.
func MirrorPivot(pivot [2]float32, canvasWidth float64) [2]float32 {
	return [2]float32{float32(canvasWidth) - pivot[0], pivot[1]}
}

// MirrorPendulumFrequency shifts a pendulum frequency deterministically by detuneRatio
// (clamped to [0, 0.25]) to avoid mechanical left/right synchronization.
// The returned frequency is always > 0.05.
func MirrorPendulumFrequency(freq, detuneRatio float64, dir Direction) float64 {
	r := clampDetune(detuneRatio)
	var out float64
	if normalizeDirection(dir) == DirRightToLeft {
		out = freq * (1.0 - r)
	} else {
		out = freq * (1.0 + r)
	}
	if out <= 0.05 {
		return minPendulumFreq
	}
	return out
}
