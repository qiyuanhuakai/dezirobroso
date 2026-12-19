package skeleton

import (
	"errors"
	"fmt"
	"math"
)

// BakeJoint1D evaluates skeletal skinning across anglesDeg for boneName and
// returns per-keyframe rest-relative vertex displacements ([key][vert][dx,dy])
// ready to emit into a stock Inochi2D 1D DeformationParameterBinding.
func BakeJoint1D(
	restVerts [][2]float64,
	skin PartSkin,
	s *Skeleton,
	boneName string,
	anglesDeg []float64,
	mode SkinMode,
) ([][][2]float64, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	if _, ok := s.BoneByName(boneName); !ok {
		return nil, fmt.Errorf("unknown bone %q", boneName)
	}
	bindPose, err := EvalBindPose(s)
	if err != nil {
		return nil, err
	}

	keys := make([][][2]float64, len(anglesDeg))
	for k, deg := range anglesDeg {
		curPose, err := EvalFK(s, map[string]BoneTransform{
			boneName: {RotationDeg: deg},
		})
		if err != nil {
			return nil, err
		}
		deformed := SkinMesh(restVerts, nil, skin, bindPose, curPose, mode)
		deltas := make([][2]float64, len(restVerts))
		for i := range restVerts {
			deltas[i] = [2]float64{
				deformed[i][0] - restVerts[i][0],
				deformed[i][1] - restVerts[i][1],
			}
		}
		keys[k] = deltas
	}
	return keys, nil
}

// BakeJoint2D evaluates skeletal skinning across the 2D grid (anglesX x anglesY)
// for (boneX, boneY) and returns rest-relative vertex displacements indexed as
// [ix][iy][vert][dx,dy], ready to emit into a stock Inochi2D 2D
// DeformationParameterBinding.
func BakeJoint2D(
	restVerts [][2]float64,
	skin PartSkin,
	s *Skeleton,
	boneX string,
	anglesX []float64,
	boneY string,
	anglesY []float64,
	mode SkinMode,
) ([][][][2]float64, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	if _, ok := s.BoneByName(boneX); !ok {
		return nil, fmt.Errorf("unknown boneX %q", boneX)
	}
	if _, ok := s.BoneByName(boneY); !ok {
		return nil, fmt.Errorf("unknown boneY %q", boneY)
	}
	bindPose, err := EvalBindPose(s)
	if err != nil {
		return nil, err
	}

	grid := make([][][][2]float64, len(anglesX))
	for ix, ax := range anglesX {
		grid[ix] = make([][][2]float64, len(anglesY))
		for iy, ay := range anglesY {
			overrides := make(map[string]BoneTransform, 2)
			if boneX == boneY {
				overrides[boneX] = BoneTransform{RotationDeg: ax + ay}
			} else {
				overrides[boneX] = BoneTransform{RotationDeg: ax}
				overrides[boneY] = BoneTransform{RotationDeg: ay}
			}
			curPose, err := EvalFK(s, overrides)
			if err != nil {
				return nil, err
			}
			deformed := SkinMesh(restVerts, nil, skin, bindPose, curPose, mode)
			deltas := make([][2]float64, len(restVerts))
			for i := range restVerts {
				deltas[i] = [2]float64{
					deformed[i][0] - restVerts[i][0],
					deformed[i][1] - restVerts[i][1],
				}
			}
			grid[ix][iy] = deltas
		}
	}
	return grid, nil
}

// BakedBoneSample stores one sampled frame of an FK-baked bone track.
type BakedBoneSample struct {
	Frame            int     `json:"frame"`
	Time             float64 `json:"time"`
	X                float64 `json:"x"`
	Y                float64 `json:"y"`
	RotationDeg      float64 `json:"rotation_deg"`
	ScaleX           float64 `json:"scale_x"`
	ScaleY           float64 `json:"scale_y"`
	DeltaX           float64 `json:"delta_x"`
	DeltaY           float64 `json:"delta_y"`
	DeltaRotationDeg float64 `json:"delta_rotation_deg"`
}

// BakedFKClip holds the per-frame FK bone TRS tracks obtained by evaluating
// a clip and solving all IK constraints at each frame, ready to emit into
// stock Inochi2D `.inp` animations.
type BakedFKClip struct {
	Name        string                       `json:"name"`
	FPS         float64                      `json:"fps"`
	Duration    float64                      `json:"duration"`
	FrameCount  int                          `json:"frame_count"`
	BoneTracks  map[string][]BakedBoneSample `json:"bone_tracks"`
	ParamTracks map[string][]ParamKeyframe   `json:"param_tracks,omitempty"`
}

// BakeClipToFKAngles samples clip at fps, solves FK + all IK constraints at
// every frame, unwraps consecutive rotation angles to prevent 360-degree
// interpolation jumps, and returns the resulting pure-FK bone tracks.
func BakeClipToFKAngles(s *Skeleton, clip Clip, fps float64) (*BakedFKClip, error) {
	if s == nil {
		return nil, errors.New("skeleton is nil")
	}
	if !isFinite(fps) || fps <= 0 {
		return nil, fmt.Errorf("fps must be positive, got %g", fps)
	}
	if !isFinite(clip.Duration) || clip.Duration < 0 {
		return nil, fmt.Errorf("clip duration must be >= 0, got %g", clip.Duration)
	}
	order, err := s.TopologicalOrder()
	if err != nil {
		return nil, err
	}

	// Build a shallow working skeleton that is guaranteed to contain clip.
	workSkel := *s
	workSkel.Clips = []Clip{clip}

	boneByName := make(map[string]Bone, len(s.Bones))
	for _, b := range s.Bones {
		boneByName[b.Name] = b
	}

	frameCount := int(math.Round(clip.Duration*fps)) + 1
	if frameCount < 1 {
		frameCount = 1
	}

	baked := &BakedFKClip{
		Name:       clip.Name,
		FPS:        fps,
		Duration:   clip.Duration,
		FrameCount: frameCount,
		BoneTracks: make(map[string][]BakedBoneSample, len(order)),
	}
	for _, bn := range order {
		baked.BoneTracks[bn] = make([]BakedBoneSample, frameCount)
	}
	if len(clip.ParamTracks) > 0 {
		baked.ParamTracks = make(map[string][]ParamKeyframe, len(clip.ParamTracks))
		for pn := range clip.ParamTracks {
			baked.ParamTracks[pn] = make([]ParamKeyframe, frameCount)
		}
	}

	prevRot := make(map[string]float64, len(order))
	hasPrev := make(map[string]bool, len(order))

	for frame := 0; frame < frameCount; frame++ {
		t := float64(frame) / fps
		if t > clip.Duration {
			t = clip.Duration
		}
		eval := EvaluateClipsFull(&workSkel, []TrackState{{
			ClipName: clip.Name,
			Time:     t,
			Weight:   1.0,
			Loop:     Bool(false),
			Blend:    BlendOverride,
		}})

		pose, err := EvalFK(s, eval.BoneOverrides)
		if err != nil {
			return nil, fmt.Errorf("frame %d FK failed: %w", frame, err)
		}

		// Apply animated IK mix/bend overrides on a shallow copy of IK constraints.
		if len(s.IK) > 0 {
			ikSkel := *s
			ikCopy := make([]IKConstraint, len(s.IK))
			copy(ikCopy, s.IK)
			for i := range ikCopy {
				if m, ok := eval.IKMix[ikCopy[i].Name]; ok {
					ikCopy[i].Mix = m
				}
				if b, ok := eval.IKBend[ikCopy[i].Name]; ok {
					ikCopy[i].BendPositive = b
				}
			}
			ikSkel.IK = ikCopy
			if err := SolveIK(&ikSkel, pose, eval.IKTargets); err != nil {
				return nil, fmt.Errorf("frame %d IK failed: %w", frame, err)
			}
		}

		for _, bn := range order {
			bw := pose.Bones[bn]
			rest := boneByName[bn]
			rot := bw.Local.RotationDeg
			if hasPrev[bn] {
				rot = unwrapAngleDeg(prevRot[bn], rot)
			}
			prevRot[bn] = rot
			hasPrev[bn] = true

			baked.BoneTracks[bn][frame] = BakedBoneSample{
				Frame:            frame,
				Time:             t,
				X:                bw.Local.X,
				Y:                bw.Local.Y,
				RotationDeg:      rot,
				ScaleX:           bw.Local.EffectiveScaleX(),
				ScaleY:           bw.Local.EffectiveScaleY(),
				DeltaX:           bw.Local.X - rest.X,
				DeltaY:           bw.Local.Y - rest.Y,
				DeltaRotationDeg: rot - rest.RotationDeg,
			}
		}

		for pn := range clip.ParamTracks {
			baked.ParamTracks[pn][frame] = ParamKeyframe{
				Time:   t,
				Value:  eval.Params[pn],
				Interp: InterpLinear,
			}
		}
	}

	return baked, nil
}

func unwrapAngleDeg(prev, cur float64) float64 {
	diff := math.Mod(cur-prev+180.0, 360.0)
	if diff < 0 {
		diff += 360.0
	}
	diff -= 180.0
	return prev + diff
}
