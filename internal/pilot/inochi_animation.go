package pilot

import (
	"fmt"
	"strings"
)

// InochiAnimation describes a native Inochi2D v0.8.7 animation stored under
// the top-level "animations" map in an .inp file.
type InochiAnimation struct {
	Name            string                `json:"name"`
	Timestep        float32               `json:"timestep,omitempty"`
	Additive        bool                  `json:"additive,omitempty"`
	AnimationWeight float32               `json:"animation_weight,omitempty"`
	Length          int                   `json:"length"`
	LeadIn          int                   `json:"lead_in,omitempty"`
	LeadOut         int                   `json:"lead_out,omitempty"`
	Lanes           []InochiAnimationLane `json:"lanes"`
}

// InochiAnimationLane targets one parameter axis over keyframed animation frames.
type InochiAnimationLane struct {
	Param         string                 `json:"param"`
	Axis          int                    `json:"axis,omitempty"`
	Interpolation string                 `json:"interpolation,omitempty"`
	MergeMode     string                 `json:"merge_mode,omitempty"`
	Frames        []InochiAnimationFrame `json:"frames"`
}

// InochiAnimationFrame is a single keyframe inside an InochiAnimationLane.
type InochiAnimationFrame struct {
	Frame   int     `json:"frame"`
	Value   float32 `json:"value"`
	Tension float32 `json:"tension,omitempty"`
}

type inochiAnimation struct {
	Timestep        float32               `json:"timestep"`
	Additive        bool                  `json:"additive"`
	AnimationWeight float32               `json:"animationWeight"`
	Length          int                   `json:"length"`
	LeadIn          int                   `json:"leadIn"`
	LeadOut         int                   `json:"leadOut"`
	Lanes           []inochiAnimationLane `json:"lanes"`
}

type inochiAnimationLane struct {
	Interpolation string               `json:"interpolation"`
	ParamUUID     uint32               `json:"uuid"`
	TargetAxis    int                  `json:"target"`
	Keyframes     []inochiAnimKeyframe `json:"keyframes"`
	MergeMode     string               `json:"merge_mode"`
}

type inochiAnimKeyframe struct {
	Frame   int     `json:"frame"`
	Value   float32 `json:"value"`
	Tension float32 `json:"tension"`
}

const (
	defaultInochiAnimTimestep = float32(0.0166)
	maxInochiAnimLength       = 216000
)

func compileInochiAnimations(anims []InochiAnimation, rigParams []InochiParameter, compiled []inochiParameter) (map[string]inochiAnimation, error) {
	if len(anims) == 0 {
		return nil, nil
	}
	byID := make(map[string]inochiParameter, len(compiled))
	byName := make(map[string]inochiParameter, len(compiled))
	for i, src := range rigParams {
		p := compiled[i]
		if src.ID != "" {
			byID[src.ID] = p
		}
		byName[src.Name] = p
	}
	out := make(map[string]inochiAnimation, len(anims))
	for _, anim := range anims {
		name := strings.TrimSpace(anim.Name)
		if name == "" || name != anim.Name || strings.ContainsRune(name, 0) {
			return nil, fmt.Errorf("E_INOCHI_RIG: animation %q needs a valid nonempty name", anim.Name)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("E_INOCHI_RIG: duplicate animation %q", name)
		}
		timestep := anim.Timestep
		if timestep == 0 {
			timestep = defaultInochiAnimTimestep
		}
		if !finiteInochi(timestep) || timestep <= 0 || timestep > 10 {
			return nil, fmt.Errorf("E_INOCHI_RIG: animation %q invalid timestep %g", name, anim.Timestep)
		}
		weight := anim.AnimationWeight
		if !finiteInochi(weight) || weight < 0 || weight > 10 {
			return nil, fmt.Errorf("E_INOCHI_RIG: animation %q invalid animation_weight %g", name, anim.AnimationWeight)
		}
		if weight == 0 && anim.Additive {
			weight = 1
		}
		if anim.Length < 1 || anim.Length > maxInochiAnimLength {
			return nil, fmt.Errorf("E_INOCHI_RIG: animation %q length must be in [1, %d]", name, maxInochiAnimLength)
		}
		leadIn := anim.LeadIn
		if leadIn == 0 {
			leadIn = -1
		}
		if leadIn != -1 && (leadIn < 0 || leadIn >= anim.Length) {
			return nil, fmt.Errorf("E_INOCHI_RIG: animation %q invalid lead_in %d", name, anim.LeadIn)
		}
		leadOut := anim.LeadOut
		if leadOut == 0 {
			leadOut = -1
		}
		if leadOut != -1 && (leadOut < 0 || leadOut >= anim.Length) {
			return nil, fmt.Errorf("E_INOCHI_RIG: animation %q invalid lead_out %d", name, anim.LeadOut)
		}
		if leadIn > 0 && leadOut > 0 && leadIn >= leadOut {
			return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lead_in (%d) must precede lead_out (%d)", name, leadIn, leadOut)
		}
		if len(anim.Lanes) == 0 {
			return nil, fmt.Errorf("E_INOCHI_RIG: animation %q needs at least one lane", name)
		}
		type laneKey struct {
			uuid uint32
			axis int
		}
		seenLanes := make(map[laneKey]bool, len(anim.Lanes))
		lanes := make([]inochiAnimationLane, 0, len(anim.Lanes))
		for li, lane := range anim.Lanes {
			param, ok := byID[lane.Param]
			if !ok {
				param, ok = byName[lane.Param]
			}
			if !ok {
				return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lane %d references unknown parameter %q", name, li, lane.Param)
			}
			if lane.Axis < 0 || lane.Axis > 1 || (lane.Axis == 1 && !param.Vector) {
				return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lane %d invalid axis %d for parameter %q", name, li, lane.Axis, lane.Param)
			}
			key := laneKey{uuid: param.ID, axis: lane.Axis}
			if seenLanes[key] {
				return nil, fmt.Errorf("E_INOCHI_RIG: animation %q duplicates parameter %q axis %d", name, lane.Param, lane.Axis)
			}
			seenLanes[key] = true

			interp := lane.Interpolation
			if interp == "" {
				interp = "Linear"
			}
			if !validInochiInterpolateMode(interp, true) {
				return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lane %d invalid interpolation %q", name, li, lane.Interpolation)
			}
			mergeMode := lane.MergeMode
			if mergeMode == "" {
				mergeMode = "Forced"
			}
			if !validInochiMergeMode(mergeMode, true) {
				return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lane %d invalid merge_mode %q", name, li, lane.MergeMode)
			}
			if len(lane.Frames) == 0 {
				return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lane %d needs at least one frame", name, li)
			}
			keyframes := make([]inochiAnimKeyframe, 0, len(lane.Frames))
			for fi, frame := range lane.Frames {
				if frame.Frame < 0 || frame.Frame > anim.Length {
					return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lane %d frame %d out of [0, %d]", name, li, frame.Frame, anim.Length)
				}
				if fi > 0 && frame.Frame <= lane.Frames[fi-1].Frame {
					return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lane %d frames must strictly increase", name, li)
				}
				if !finiteInochi(frame.Value) {
					return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lane %d frame %d has non-finite value", name, li, frame.Frame)
				}
				tension := frame.Tension
				if !finiteInochi(tension) || tension < 0 || tension > 1 {
					return nil, fmt.Errorf("E_INOCHI_RIG: animation %q lane %d frame %d invalid tension %g", name, li, frame.Frame, frame.Tension)
				}
				if tension == 0 {
					tension = 0.5
				}
				keyframes = append(keyframes, inochiAnimKeyframe{
					Frame:   frame.Frame,
					Value:   frame.Value,
					Tension: tension,
				})
			}
			lanes = append(lanes, inochiAnimationLane{
				Interpolation: interp,
				ParamUUID:     param.ID,
				TargetAxis:    lane.Axis,
				Keyframes:     keyframes,
				MergeMode:     mergeMode,
			})
		}
		out[name] = inochiAnimation{
			Timestep:        timestep,
			Additive:        anim.Additive,
			AnimationWeight: weight,
			Length:          anim.Length,
			LeadIn:          leadIn,
			LeadOut:         leadOut,
			Lanes:           lanes,
		}
	}
	return out, nil
}
