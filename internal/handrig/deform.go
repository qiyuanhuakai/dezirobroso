package handrig

import (
	"math"
	"strings"

	"dezirobroso/internal/skeleton"
)

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 || math.IsInf(v, 0) {
		return 1
	}
	return v
}

func smoothstep01(t float64) float64 {
	t = clamp01(t)
	return t * t * (3.0 - 2.0*t)
}

func finite32(v float64) float32 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return float32(v)
}

func sortedBounds(b [4]float64) (minX, minY, maxX, maxY float64) {
	minX, maxX = b[0], b[2]
	if maxX < minX {
		minX, maxX = maxX, minX
	}
	minY, maxY = b[1], b[3]
	if maxY < minY {
		minY, maxY = maxY, minY
	}
	return minX, minY, maxX, maxY
}

// computeBoneWorldPositions resolves 2D world-space origins for each bone by
// walking parent links and applying local position, rotation, and scale.
func computeBoneWorldPositions(bones []skeleton.Bone) map[string][2]float64 {
	byName := make(map[string]skeleton.Bone, len(bones))
	for _, b := range bones {
		byName[b.Name] = b
	}
	cache := make(map[string][2]float64, len(bones))
	rotCache := make(map[string]float64, len(bones))
	visiting := make(map[string]bool, len(bones))

	var resolve func(name string) ([2]float64, float64)
	resolve = func(name string) ([2]float64, float64) {
		if pos, ok := cache[name]; ok {
			return pos, rotCache[name]
		}
		b, ok := byName[name]
		if !ok || visiting[name] {
			return [2]float64{}, 0
		}
		visiting[name] = true
		defer delete(visiting, name)

		px, py, prot := 0.0, 0.0, 0.0
		if b.Parent != "" {
			if ppos, pr := resolve(b.Parent); true {
				px, py, prot = ppos[0], ppos[1], pr
			}
		}
		rad := prot * math.Pi / 180.0
		cosR, sinR := math.Cos(rad), math.Sin(rad)
		wx := px + b.X*cosR - b.Y*sinR
		wy := py + b.X*sinR + b.Y*cosR
		wrot := prot + b.RotationDeg

		pos := [2]float64{wx, wy}
		cache[name] = pos
		rotCache[name] = wrot
		return pos, wrot
	}

	for _, b := range bones {
		resolve(b.Name)
	}
	return cache
}

func matchFingerFromRole(role string) (FingerID, string) {
	lower := strings.ToLower(strings.TrimSpace(role))
	seg := detectSegment(lower)
	for _, ft := range fingerTokens {
		if containsAny(lower, ft.tokens) {
			return ft.id, seg
		}
	}
	return "", ""
}

func findBoneByName(bones []skeleton.Bone, target string) (skeleton.Bone, bool) {
	for _, b := range bones {
		if b.Name == target {
			return b, true
		}
	}
	return skeleton.Bone{}, false
}

// BuildFingerSkinWeights matches the proximal/distal bone chain for role (or
// falls back to Wrist / palm bone) and computes smooth normalized LBS/DQS skin
// weights summing to 1.0 along the bone arc length with a pinned root vertex.
func BuildFingerSkinWeights(restVerts [][2]float64, bones []skeleton.Bone, role string) *skeleton.PartSkin {
	skin := &skeleton.PartSkin{
		Vertices: make([]skeleton.VertexInfluence, len(restVerts)),
	}
	if len(restVerts) == 0 || len(bones) == 0 {
		return skin
	}

	worldPos := computeBoneWorldPositions(bones)

	fallbackName := bones[0].Name
	if wrist, ok := findBoneByName(bones, "Wrist"); ok {
		fallbackName = wrist.Name
	}

	finger, seg := matchFingerFromRole(role)
	if finger == "" {
		for i := range restVerts {
			skin.Vertices[i] = skeleton.VertexInfluence{
				Weights: []skeleton.BoneWeight{{Bone: fallbackName, Weight: 1.0}},
			}
		}
		return skin
	}

	prefix := fingerBonePrefix(finger)
	proxBone, hasProx := findBoneByName(bones, prefix+"Root")
	distBone, hasDist := findBoneByName(bones, prefix+"Mid")
	wristBone, hasWrist := findBoneByName(bones, "Wrist")

	if !hasProx && !hasDist {
		for i := range restVerts {
			skin.Vertices[i] = skeleton.VertexInfluence{
				Weights: []skeleton.BoneWeight{{Bone: fallbackName, Weight: 1.0}},
			}
		}
		return skin
	}

	// Determine chain anchor (start -> end) in world space for arc-length parameterization.
	var pStart, pEnd [2]float64
	if hasProx {
		pStart = worldPos[proxBone.Name]
	} else {
		pStart = worldPos[distBone.Name]
	}
	if hasDist {
		pMid := worldPos[distBone.Name]
		dx, dy := pMid[0]-pStart[0], pMid[1]-pStart[1]
		segLen := math.Hypot(dx, dy)
		if segLen > 1e-6 {
			tipLen := distBone.Length
			if tipLen <= 0 {
				tipLen = segLen
			}
			pEnd = [2]float64{
				pMid[0] + (dx/segLen)*tipLen,
				pMid[1] + (dy/segLen)*tipLen,
			}
		} else {
			tipLen := distBone.Length
			if tipLen <= 0 {
				tipLen = 16.0
			}
			pEnd = [2]float64{pStart[0], pStart[1] - tipLen}
		}
	} else {
		bLen := proxBone.Length
		if bLen <= 0 {
			bLen = 20.0
		}
		pEnd = [2]float64{pStart[0], pStart[1] - bLen}
	}

	axisX, axisY := pEnd[0]-pStart[0], pEnd[1]-pStart[1]
	axisLenSq := axisX*axisX + axisY*axisY
	if axisLenSq < 1e-6 {
		axisX, axisY = 0, -1
		axisLenSq = 1
	}

	// Determine vertex arc-length range so the part's own root row is pinned even
	// when the mesh bounds do not align exactly with the bone origin.
	minT, maxT := math.Inf(1), math.Inf(-1)
	ts := make([]float64, len(restVerts))
	for i, v := range restVerts {
		t := ((v[0]-pStart[0])*axisX + (v[1]-pStart[1])*axisY) / axisLenSq
		if math.IsNaN(t) || math.IsInf(t, 0) {
			t = 0
		}
		ts[i] = t
		if t < minT {
			minT = t
		}
		if t > maxT {
			maxT = t
		}
	}
	spanT := maxT - minT

	const rootPinThreshold = 0.08
	for i, t := range ts {
		u := 0.0
		if spanT > 1e-6 {
			u = clamp01((t - minT) / spanT)
		}

		var weights []skeleton.BoneWeight
		switch {
		case seg == "dist" && hasProx && hasDist:
			if u <= rootPinThreshold {
				weights = []skeleton.BoneWeight{{Bone: proxBone.Name, Weight: 1.0}}
			} else {
				wDist := smoothstep01((u - rootPinThreshold) / 0.55)
				wProx := 1.0 - wDist
				if wProx > 1e-6 {
					weights = append(weights, skeleton.BoneWeight{Bone: proxBone.Name, Weight: wProx})
				}
				if wDist > 1e-6 {
					weights = append(weights, skeleton.BoneWeight{Bone: distBone.Name, Weight: wDist})
				}
			}

		case hasProx && hasDist && hasWrist:
			switch {
			case u <= rootPinThreshold:
				// Pin proximal root row strictly to the parent Wrist bone.
				weights = []skeleton.BoneWeight{{Bone: wristBone.Name, Weight: 1.0}}
			case u < 0.45:
				wProx := smoothstep01((u - rootPinThreshold) / (0.45 - rootPinThreshold))
				wWrist := 1.0 - wProx
				if wWrist > 1e-6 {
					weights = append(weights, skeleton.BoneWeight{Bone: wristBone.Name, Weight: wWrist})
				}
				if wProx > 1e-6 {
					weights = append(weights, skeleton.BoneWeight{Bone: proxBone.Name, Weight: wProx})
				}
			case u < 0.82:
				wDist := smoothstep01((u - 0.45) / (0.82 - 0.45))
				wProx := 1.0 - wDist
				if wProx > 1e-6 {
					weights = append(weights, skeleton.BoneWeight{Bone: proxBone.Name, Weight: wProx})
				}
				if wDist > 1e-6 {
					weights = append(weights, skeleton.BoneWeight{Bone: distBone.Name, Weight: wDist})
				}
			default:
				weights = []skeleton.BoneWeight{{Bone: distBone.Name, Weight: 1.0}}
			}

		case hasProx && hasDist:
			if u <= rootPinThreshold {
				weights = []skeleton.BoneWeight{{Bone: proxBone.Name, Weight: 1.0}}
			} else {
				wDist := smoothstep01((u - rootPinThreshold) / 0.72)
				wProx := 1.0 - wDist
				if wProx > 1e-6 {
					weights = append(weights, skeleton.BoneWeight{Bone: proxBone.Name, Weight: wProx})
				}
				if wDist > 1e-6 {
					weights = append(weights, skeleton.BoneWeight{Bone: distBone.Name, Weight: wDist})
				}
			}

		case hasProx:
			weights = []skeleton.BoneWeight{{Bone: proxBone.Name, Weight: 1.0}}

		default:
			weights = []skeleton.BoneWeight{{Bone: distBone.Name, Weight: 1.0}}
		}

		if len(weights) == 0 {
			weights = []skeleton.BoneWeight{{Bone: fallbackName, Weight: 1.0}}
		}
		skin.Vertices[i] = skeleton.VertexInfluence{Weights: weights}
	}

	skin.NormalizeWeights()
	return skin
}

// SynthesizeFingerCurlDeforms generates per-keyframe quadratic arc vertex
// deformations for a finger mesh. The proximal root row stays strictly pinned
// at [0, 0] while distal vertices bend smoothly inward and downward as the
// key progresses from 0 (extended) toward 1 (curled by maxCurlDeg).
func SynthesizeFingerCurlDeforms(restVerts [][2]float64, bounds [4]float64, maxCurlDeg float64, keys []float32) [][][2]float32 {
	out := make([][][2]float32, len(keys))
	if len(keys) == 0 {
		return out
	}
	if len(restVerts) == 0 {
		for ki := range keys {
			out[ki] = make([][2]float32, 0)
		}
		return out
	}

	minX, minY, maxX, maxY := sortedBounds(bounds)
	w := maxX - minX
	h := maxY - minY
	if w <= 1e-9 && h <= 1e-9 {
		for ki := range keys {
			out[ki] = make([][2]float32, len(restVerts))
		}
		return out
	}

	if math.IsNaN(maxCurlDeg) || math.IsInf(maxCurlDeg, 0) {
		maxCurlDeg = DefaultOptions().MaxCurlDeg
	}
	maxRad := maxCurlDeg * math.Pi / 180.0
	vertical := h >= w

	for ki, key := range keys {
		k := float64(key)
		if math.IsNaN(k) || math.IsInf(k, 0) {
			k = 0
		}
		deforms := make([][2]float32, len(restVerts))
		for vi, v := range restVerts {
			var t, arc float64
			if vertical {
				// Hand rig fingers extend upward from maxY (wrist root) to minY (tip).
				t = clamp01((maxY - v[1]) / h)
				arc = h * t
			} else {
				// Horizontal fallback: root at minX, tip at maxX.
				t = clamp01((v[0] - minX) / w)
				arc = w * t
			}

			// Pin proximal root row strictly at zero offset.
			if t <= 1e-4 || math.Abs(k) <= 1e-9 {
				deforms[vi] = [2]float32{0, 0}
				continue
			}

			theta := maxRad * k * t
			if vertical {
				dx := math.Sin(theta) * arc * 0.45 * t
				dy := (1.0 - math.Cos(theta)) * arc * 0.55 * t
				deforms[vi] = [2]float32{finite32(dx), finite32(dy)}
			} else {
				dx := -(1.0 - math.Cos(theta)) * arc * 0.55 * t
				dy := math.Sin(theta) * arc * 0.45 * t
				deforms[vi] = [2]float32{finite32(dx), finite32(dy)}
			}
		}
		out[ki] = deforms
	}

	return out
}
