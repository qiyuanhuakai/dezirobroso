package motionfx

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

// Keyframe represents a single scalar animation sample at Time (in seconds).
type Keyframe struct {
	Time  float64 `json:"time"`
	Value float64 `json:"value"`
}

// ChainNode defines a node in a hierarchical follow-through/overlap chain
// (for example: torso -> neck -> head -> bangs -> ponytail).
type ChainNode struct {
	ID            string          `json:"id"`
	ParentID      string          `json:"parent_id,omitempty"` // Empty string marks a root node.
	DelayWeight   float64         `json:"delay_weight"`        // Multiplier on DelaySecPerDepth (<=0 defaults to 1.0).
	AmplitudeGain float64         `json:"amplitude_gain"`      // Multiplier on GainPerDepth (<=0 defaults to 1.0).
	Dynamics      *DynamicsParams `json:"dynamics,omitempty"`  // Optional per-node override; nil uses DefaultDynamics.
}

// OverlapOptions configures hierarchical follow-through compilation.
type OverlapOptions struct {
	DelaySecPerDepth float64        `json:"delay_sec_per_depth"` // Phase delay per hierarchy step (default 0.06s).
	GainPerDepth     float64        `json:"gain_per_depth"`      // Amplitude multiplier per hierarchy step (default 1.12).
	DefaultDynamics  DynamicsParams `json:"default_dynamics"`    // Spring dynamics for child nodes (default PresetHairSoft).
	FPS              float64        `json:"fps"`                 // Evaluation sample rate in Hz (default 60).
}

// DefaultOverlapOptions returns OverlapOptions populated with recommended defaults.
func DefaultOverlapOptions() OverlapOptions {
	return OverlapOptions{
		DelaySecPerDepth: 0.06,
		GainPerDepth:     1.12,
		DefaultDynamics:  PresetHairSoft,
		FPS:              60.0,
	}
}

func sanitizeOverlapOptions(opts OverlapOptions) OverlapOptions {
	if math.IsNaN(opts.DelaySecPerDepth) || math.IsInf(opts.DelaySecPerDepth, 0) || opts.DelaySecPerDepth <= 0 {
		opts.DelaySecPerDepth = 0.06
	}
	if math.IsNaN(opts.GainPerDepth) || math.IsInf(opts.GainPerDepth, 0) || opts.GainPerDepth <= 0 {
		opts.GainPerDepth = 1.12
	}
	if opts.DefaultDynamics.F <= 0 || math.IsNaN(opts.DefaultDynamics.F) || math.IsInf(opts.DefaultDynamics.F, 0) {
		opts.DefaultDynamics = PresetHairSoft
	} else {
		opts.DefaultDynamics = sanitizeDynamicsParams(opts.DefaultDynamics)
	}
	if math.IsNaN(opts.FPS) || math.IsInf(opts.FPS, 0) || opts.FPS <= 0 {
		opts.FPS = 60.0
	}
	return opts
}

// ApplyHierarchicalOverlap topologically sorts the chain tree and propagates
// depth-based phase delay, amplitude gain, and second-order spring filtering
// down every branch starting from rootTrack.
//
// Each returned track is uniformly sampled at opts.FPS across the root track's
// time span extended by the maximum cumulative delay along the tree so delayed
// child peaks are preserved without truncation.
func ApplyHierarchicalOverlap(nodes []ChainNode, rootTrack []Keyframe, opts OverlapOptions) (map[string][]Keyframe, error) {
	if len(nodes) == 0 {
		return nil, errors.New("motionfx: nodes must not be empty")
	}
	if len(rootTrack) == 0 {
		return nil, errors.New("motionfx: rootTrack must not be empty")
	}

	opts = sanitizeOverlapOptions(opts)

	// Index nodes and validate IDs.
	byID := make(map[string]ChainNode, len(nodes))
	children := make(map[string][]string, len(nodes))
	for _, n := range nodes {
		if n.ID == "" {
			return nil, errors.New("motionfx: chain node ID must not be empty")
		}
		if _, exists := byID[n.ID]; exists {
			return nil, fmt.Errorf("motionfx: duplicate chain node ID %q", n.ID)
		}
		byID[n.ID] = n
	}

	inDegree := make(map[string]int, len(nodes))
	queue := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if n.ParentID == "" {
			inDegree[n.ID] = 0
			queue = append(queue, n.ID)
			continue
		}
		if n.ParentID == n.ID {
			return nil, fmt.Errorf("motionfx: chain node %q cannot be its own parent", n.ID)
		}
		if _, ok := byID[n.ParentID]; !ok {
			return nil, fmt.Errorf("motionfx: chain node %q references unknown parent %q", n.ID, n.ParentID)
		}
		inDegree[n.ID] = 1
		children[n.ParentID] = append(children[n.ParentID], n.ID)
	}

	// Kahn's topological sort; computes cumulative delay for grid sizing.
	topo := make([]string, 0, len(nodes))
	cumDelay := make(map[string]float64, len(nodes))
	maxCumDelay := 0.0

	for head := 0; head < len(queue); head++ {
		id := queue[head]
		topo = append(topo, id)
		node := byID[id]

		if node.ParentID != "" {
			dw := node.DelayWeight
			if dw <= 0 || math.IsNaN(dw) || math.IsInf(dw, 0) {
				dw = 1.0
			}
			d := cumDelay[node.ParentID] + opts.DelaySecPerDepth*dw
			cumDelay[id] = d
			if d > maxCumDelay {
				maxCumDelay = d
			}
		} else {
			cumDelay[id] = 0
		}

		for _, childID := range children[id] {
			inDegree[childID]--
			if inDegree[childID] == 0 {
				queue = append(queue, childID)
			}
		}
	}

	if len(topo) != len(nodes) {
		return nil, errors.New("motionfx: cycle detected in chain node hierarchy")
	}

	// Sort and clean rootTrack by ascending Time.
	sortedRoot := make([]Keyframe, len(rootTrack))
	copy(sortedRoot, rootTrack)
	for i, kf := range sortedRoot {
		if math.IsNaN(kf.Time) || math.IsInf(kf.Time, 0) || math.IsNaN(kf.Value) || math.IsInf(kf.Value, 0) {
			return nil, fmt.Errorf("motionfx: non-finite keyframe at index %d", i)
		}
	}
	sort.SliceStable(sortedRoot, func(i, j int) bool {
		return sortedRoot[i].Time < sortedRoot[j].Time
	})

	// Deduplicate identical timestamps (keep last value at each timestamp).
	dedupRoot := sortedRoot[:0]
	for _, kf := range sortedRoot {
		if len(dedupRoot) > 0 && dedupRoot[len(dedupRoot)-1].Time == kf.Time {
			dedupRoot[len(dedupRoot)-1].Value = kf.Value
		} else {
			dedupRoot = append(dedupRoot, kf)
		}
	}

	tStart := dedupRoot[0].Time
	tEnd := dedupRoot[len(dedupRoot)-1].Time

	// Single-keyframe degenerate track: propagate constant value to all nodes.
	if len(dedupRoot) == 1 || tEnd <= tStart {
		out := make(map[string][]Keyframe, len(nodes))
		for _, id := range topo {
			out[id] = []Keyframe{{Time: tStart, Value: dedupRoot[0].Value}}
		}
		return out, nil
	}

	// Build uniform time grid extended by maxCumDelay so late child peaks fit.
	dt := 1.0 / opts.FPS
	totalSpan := (tEnd - tStart) + maxCumDelay
	numSteps := int(math.Ceil(totalSpan / dt))
	if numSteps < 1 {
		numSteps = 1
	}
	times := make([]float64, numSteps+1)
	for i := range times {
		times[i] = tStart + float64(i)*dt
	}

	// Resample rootTrack onto the uniform time grid via linear interpolation.
	rootSampled := sampleKeyframesLinear(dedupRoot, times)

	// Propagate down the topological order.
	valuesByID := make(map[string][]float64, len(nodes))
	result := make(map[string][]Keyframe, len(nodes))

	for _, id := range topo {
		node := byID[id]
		var vals []float64

		if node.ParentID == "" {
			vals = make([]float64, len(rootSampled))
			copy(vals, rootSampled)

			// Apply optional root gain around initial rest value if explicitly requested.
			if node.AmplitudeGain > 0 && !math.IsNaN(node.AmplitudeGain) && !math.IsInf(node.AmplitudeGain, 0) && node.AmplitudeGain != 1.0 {
				base := vals[0]
				for i := range vals {
					vals[i] = base + (vals[i]-base)*node.AmplitudeGain
				}
			}

			// Filter root only if an explicit per-node Dynamics override is provided.
			if node.Dynamics != nil {
				vals = FilterTrack(times, vals, *node.Dynamics)
			}
		} else {
			parentVals := valuesByID[node.ParentID]

			dw := node.DelayWeight
			if dw <= 0 || math.IsNaN(dw) || math.IsInf(dw, 0) {
				dw = 1.0
			}
			ag := node.AmplitudeGain
			if ag <= 0 || math.IsNaN(ag) || math.IsInf(ag, 0) {
				ag = 1.0
			}

			stepDelay := opts.DelaySecPerDepth * dw
			stepGain := opts.GainPerDepth * ag
			base := parentVals[0]

			shifted := make([]float64, len(times))
			for i, t := range times {
				v := evalUniformLinear(parentVals, tStart, dt, t-stepDelay)
				shifted[i] = base + (v-base)*stepGain
			}

			dyn := opts.DefaultDynamics
			if node.Dynamics != nil {
				dyn = *node.Dynamics
			}
			vals = FilterTrack(times, shifted, dyn)
		}

		valuesByID[id] = vals
		track := make([]Keyframe, len(times))
		for i, t := range times {
			track[i] = Keyframe{Time: t, Value: vals[i]}
		}
		result[id] = track
	}

	return result, nil
}

// sampleKeyframesLinear linearly interpolates a sorted, deduplicated slice of
// Keyframes onto the ascending times grid, clamping out-of-range times to the
// first/last keyframe values.
func sampleKeyframesLinear(kfs []Keyframe, times []float64) []float64 {
	out := make([]float64, len(times))
	lastIdx := len(kfs) - 1
	seg := 0

	for i, t := range times {
		if t <= kfs[0].Time {
			out[i] = kfs[0].Value
			continue
		}
		if t >= kfs[lastIdx].Time {
			out[i] = kfs[lastIdx].Value
			continue
		}
		for seg < lastIdx-1 && kfs[seg+1].Time < t {
			seg++
		}
		t0, t1 := kfs[seg].Time, kfs[seg+1].Time
		v0, v1 := kfs[seg].Value, kfs[seg+1].Value
		alpha := (t - t0) / (t1 - t0)
		out[i] = v0 + alpha*(v1-v0)
	}
	return out
}

// evalUniformLinear evaluates a uniformly sampled signal vals (starting at
// tStart with step dt) at arbitrary query time t using linear interpolation,
// holding boundary values outside the grid range.
func evalUniformLinear(vals []float64, tStart, dt, t float64) float64 {
	n := len(vals)
	if n == 0 {
		return 0
	}
	if n == 1 || t <= tStart {
		return vals[0]
	}
	pos := (t - tStart) / dt
	if pos >= float64(n-1) {
		return vals[n-1]
	}
	idx := int(math.Floor(pos))
	if idx < 0 {
		return vals[0]
	}
	if idx >= n-1 {
		return vals[n-1]
	}
	frac := pos - float64(idx)
	return vals[idx] + frac*(vals[idx+1]-vals[idx])
}
