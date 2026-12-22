package ribbonmesh

import (
	"fmt"
	"image"
	"math"

	"dezirobroso/internal/skeleton"
)

const (
	minNormTriArea    = 1e-10
	maxInochiVertices = 4096
	maxInochiTris     = 8192
)

// RibbonMeshResult holds the flow-aligned quad-strip mesh, normalized
// InochiTopology-ready buffers, monotonic root-to-tip flow weights, and
// optional bone chain + smooth linear-blend skin weights.
type RibbonMeshResult struct {
	Axis        MedialAxis
	RestVerts   [][2]float64
	Tris        [][3]int
	XY          []float64
	UV          []float64
	Indices     []int
	Rows        int
	Cols        int
	RootWeights []float64
	Bones       []skeleton.Bone
	Skin        *skeleton.PartSkin
}

// GenerateRibbonMesh extracts the medial axis of img and builds a flow-aligned
// quad-strip triangle mesh with guaranteed valid winding in both Tris
// (positive-area CCW in math coords) and Indices (negative-area screen-down
// winding compatible with InochiTopology).
func GenerateRibbonMesh(img *image.NRGBA, opts Options) (*RibbonMeshResult, error) {
	opts = normalizeOptions(opts)
	axis, err := ExtractMedialAxis(img, opts)
	if err != nil {
		return nil, err
	}

	bounds := img.Bounds()
	w, h := float64(bounds.Dx()), float64(bounds.Dy())

	rows := len(axis.Points)
	cols := opts.CrossCols
	vertCount := rows * cols
	triCount := 2 * (rows - 1) * (cols - 1)
	if vertCount < 3 || vertCount > maxInochiVertices || triCount < 1 || triCount > maxInochiTris {
		return nil, fmt.Errorf("ribbonmesh: grid %dx%d exceeds topology limits (%d verts, %d tris)", rows, cols, vertCount, triCount)
	}

	// 1. Compute safe asymmetric half-widths along each spine point to prevent
	// inner-bend quad inversion and stay within the [0, w] x [0, h] crop box.
	hwNeg := make([]float64, rows) // offset along -Normal (col 0 side)
	hwPos := make([]float64, rows) // offset along +Normal (col cols-1 side)
	for r, sp := range axis.Points {
		hw := sp.HalfWidth + opts.MarginPx
		maxNeg := rayBoxMaxDist(sp.Pos, [2]float64{-sp.Normal[0], -sp.Normal[1]}, w, h)
		maxPos := rayBoxMaxDist(sp.Pos, sp.Normal, w, h)
		hwNeg[r] = math.Min(hw, maxNeg)
		hwPos[r] = math.Min(hw, maxPos)
	}

	// Curvature-aware miter limit: guarantee adjacent rows never cross on the
	// inner side of a bend.
	limitFoldHalfWidths(axis.Points, hwNeg, hwPos)

	// 2. Build vertices row-by-row with a final safety shrink loop if any quad
	// remains flipped or degenerate in normalized [0,1] space.
	restVerts := make([][2]float64, vertCount)
	xy := make([]float64, 2*vertCount)
	uv := make([]float64, 2*vertCount)

	fillVerts := func() {
		for r, sp := range axis.Points {
			pNeg := [2]float64{
				clampFloat(sp.Pos[0]-hwNeg[r]*sp.Normal[0], 0, w),
				clampFloat(sp.Pos[1]-hwNeg[r]*sp.Normal[1], 0, h),
			}
			pPos := [2]float64{
				clampFloat(sp.Pos[0]+hwPos[r]*sp.Normal[0], 0, w),
				clampFloat(sp.Pos[1]+hwPos[r]*sp.Normal[1], 0, h),
			}
			for c := 0; c < cols; c++ {
				frac := float64(c) / float64(cols-1)
				vx := pNeg[0] + frac*(pPos[0]-pNeg[0])
				vy := pNeg[1] + frac*(pPos[1]-pNeg[1])
				idx := r*cols + c
				restVerts[idx] = [2]float64{vx, vy}
				nx := clampFloat(vx/w, 0, 1)
				ny := clampFloat(vy/h, 0, 1)
				xy[2*idx] = nx
				xy[2*idx+1] = ny
				uv[2*idx] = nx
				uv[2*idx+1] = ny
			}
		}
	}

	// Build consistent quad-strip triangulation.
	// With Normal = (-Tangent.y, Tangent.x), det([Normal, Tangent]) = -1 < 0, so:
	//   Indices (InochiTopology screen-down): (v00, v01, v10) and (v01, v11, v10) -> area < 0
	//   Tris    (math-coord CCW):             (v00, v10, v01) and (v01, v10, v11) -> area > 0
	tris := make([][3]int, 0, triCount)
	indices := make([]int, 0, 3*triCount)
	for r := 0; r < rows-1; r++ {
		for c := 0; c < cols-1; c++ {
			v00 := r*cols + c
			v01 := r*cols + c + 1
			v10 := (r+1)*cols + c
			v11 := (r+1)*cols + c + 1
			indices = append(indices, v00, v01, v10, v01, v11, v10)
			tris = append(tris, [3]int{v00, v10, v01}, [3]int{v01, v10, v11})
		}
	}

	fillVerts()

	// If any triangle has invalid area in normalized space (e.g. extreme bend),
	// iteratively shrink half-widths on the offending rows until valid.
	for attempt := 0; attempt < 24; attempt++ {
		badRow := -1
		for i := 0; i < len(indices); i += 3 {
			a := 2 * indices[i]
			b := 2 * indices[i+1]
			c := 2 * indices[i+2]
			area := flatTriArea(xy, a, b, c)
			if area >= -minNormTriArea {
				badRow = indices[i] / cols
				break
			}
		}
		if badRow < 0 {
			break
		}
		for _, r := range []int{badRow, badRow + 1} {
			if r >= 0 && r < rows {
				hwNeg[r] = math.Max(0.25, hwNeg[r]*0.72)
				hwPos[r] = math.Max(0.25, hwPos[r]*0.72)
			}
		}
		fillVerts()
	}

	// Final invariant check on both winding orders.
	if err := validateStripTopology(xy, uv, indices, restVerts, tris); err != nil {
		return nil, err
	}

	// 3. Monotonic root-to-tip flow weights per vertex (0.0 at row 0, 1.0 at last row).
	rootWeights := make([]float64, vertCount)
	for r, sp := range axis.Points {
		wgt := EvaluateFlowWeight(sp.ArcT, opts.WeightPower)
		for c := 0; c < cols; c++ {
			rootWeights[r*cols+c] = wgt
		}
	}

	// 4. Optional bone chain and smooth linear-blend skin weights.
	var bones []skeleton.Bone
	var skin *skeleton.PartSkin
	if opts.BoneCount > 0 {
		bones, skin = buildRibbonBonesAndSkin(*axis, rows, cols, opts.BoneCount, opts.BonePrefix)
	}

	return &RibbonMeshResult{
		Axis:        *axis,
		RestVerts:   restVerts,
		Tris:        tris,
		XY:          xy,
		UV:          uv,
		Indices:     indices,
		Rows:        rows,
		Cols:        cols,
		RootWeights: rootWeights,
		Bones:       bones,
		Skin:        skin,
	}, nil
}

func rayBoxMaxDist(origin, dir [2]float64, w, h float64) float64 {
	tMax := math.Inf(1)
	if dir[0] > 1e-12 {
		tMax = math.Min(tMax, (w-origin[0])/dir[0])
	} else if dir[0] < -1e-12 {
		tMax = math.Min(tMax, (0-origin[0])/dir[0])
	}
	if dir[1] > 1e-12 {
		tMax = math.Min(tMax, (h-origin[1])/dir[1])
	} else if dir[1] < -1e-12 {
		tMax = math.Min(tMax, (0-origin[1])/dir[1])
	}
	if !isFinite(tMax) || tMax < 0 {
		return 0
	}
	return tMax
}

func limitFoldHalfWidths(points []SpinePoint, hwNeg, hwPos []float64) {
	n := len(points)
	for r := 0; r < n-1; r++ {
		p0, p1 := points[r], points[r+1]
		dpX := p1.Pos[0] - p0.Pos[0]
		dpY := p1.Pos[1] - p0.Pos[1]
		tMid := normalizeVec2(p0.Tangent[0]+p1.Tangent[0], p0.Tangent[1]+p1.Tangent[1], p0.Tangent)
		stepProj := dpX*tMid[0] + dpY*tMid[1]
		if stepProj <= 1e-6 {
			continue
		}
		dnX := p1.Normal[0] - p0.Normal[0]
		dnY := p1.Normal[1] - p0.Normal[1]
		dnProj := dnX*tMid[0] + dnY*tMid[1]
		if math.Abs(dnProj) < 1e-9 {
			continue
		}
		// (dp + s*dn) . tMid must stay > 0.25 * stepProj.
		maxSafe := 0.75 * stepProj / math.Abs(dnProj)
		if dnProj < 0 {
			// +Normal side compresses.
			if hwPos[r] > maxSafe {
				hwPos[r] = maxSafe
			}
			if hwPos[r+1] > maxSafe {
				hwPos[r+1] = maxSafe
			}
		} else {
			// -Normal side compresses.
			if hwNeg[r] > maxSafe {
				hwNeg[r] = maxSafe
			}
			if hwNeg[r+1] > maxSafe {
				hwNeg[r+1] = maxSafe
			}
		}
	}
}

func flatTriArea(p []float64, a, b, c int) float64 {
	return (p[b]-p[a])*(p[c+1]-p[a+1]) - (p[b+1]-p[a+1])*(p[c]-p[a])
}

func vertTriArea(verts [][2]float64, tri [3]int) float64 {
	a, b, c := verts[tri[0]], verts[tri[1]], verts[tri[2]]
	return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])
}

func validateStripTopology(xy, uv []float64, indices []int, restVerts [][2]float64, tris [][3]int) error {
	for i := 0; i < len(indices); i += 3 {
		a, b, c := 2*indices[i], 2*indices[i+1], 2*indices[i+2]
		areaXY := flatTriArea(xy, a, b, c)
		areaUV := flatTriArea(uv, a, b, c)
		if areaXY >= -minNormTriArea || math.Abs(areaUV) < minNormTriArea {
			return fmt.Errorf("ribbonmesh: triangle %d invalid normalized area (xy=%g, uv=%g)", i/3, areaXY, areaUV)
		}
	}
	for i, tri := range tris {
		if a := vertTriArea(restVerts, tri); a <= 0 {
			return fmt.Errorf("ribbonmesh: triangle %d has non-positive math-coord area %g", i, a)
		}
	}
	return nil
}

func buildRibbonBonesAndSkin(axis MedialAxis, rows, cols, boneCount int, prefix string) ([]skeleton.Bone, *skeleton.PartSkin) {
	if boneCount <= 0 || len(axis.Points) < 2 {
		return nil, nil
	}

	// Build cumulative arc table from axis.Points for uniform bone placement.
	pts := make([][2]float64, len(axis.Points))
	hws := make([]float64, len(axis.Points))
	cum := make([]float64, len(axis.Points))
	for i, sp := range axis.Points {
		pts[i] = sp.Pos
		hws[i] = sp.HalfWidth
		if i > 0 {
			cum[i] = cum[i-1] + math.Hypot(pts[i][0]-pts[i-1][0], pts[i][1]-pts[i-1][1])
		}
	}
	totalLen := cum[len(cum)-1]

	joints := make([][2]float64, boneCount+1)
	for i := 0; i <= boneCount; i++ {
		t := float64(i) / float64(boneCount)
		pos, _ := samplePolyline(pts, hws, cum, t*totalLen)
		joints[i] = pos
	}

	bones := make([]skeleton.Bone, boneCount)
	var prevAngleDeg float64
	var prevLen float64
	for i := 0; i < boneCount; i++ {
		dx := joints[i+1][0] - joints[i][0]
		dy := joints[i+1][1] - joints[i][1]
		length := math.Hypot(dx, dy)
		angleDeg := math.Atan2(dy, dx) * 180.0 / math.Pi
		name := fmt.Sprintf("%s_%d", prefix, i)

		if i == 0 {
			bones[i] = skeleton.Bone{
				Name:        name,
				X:           joints[0][0],
				Y:           joints[0][1],
				RotationDeg: angleDeg,
				ScaleX:      1,
				ScaleY:      1,
				Length:      length,
			}
		} else {
			bones[i] = skeleton.Bone{
				Name:        name,
				Parent:      bones[i-1].Name,
				X:           prevLen,
				Y:           0,
				RotationDeg: wrapAngleDeg(angleDeg - prevAngleDeg),
				ScaleX:      1,
				ScaleY:      1,
				Length:      length,
			}
		}
		prevAngleDeg = angleDeg
		prevLen = length
	}

	// Build smooth linear-blend skin weights along the spine with pinned root.
	skin := &skeleton.PartSkin{
		Vertices: make([]skeleton.VertexInfluence, rows*cols),
	}
	for r := 0; r < rows; r++ {
		arcT := axis.Points[r].ArcT
		ws := evaluateBoneWeights(bones, arcT)
		for c := 0; c < cols; c++ {
			cp := make([]skeleton.BoneWeight, len(ws))
			copy(cp, ws)
			skin.Vertices[r*cols+c] = skeleton.VertexInfluence{Weights: cp}
		}
	}
	skin.NormalizeWeights()
	return bones, skin
}

func evaluateBoneWeights(bones []skeleton.Bone, arcT float64) []skeleton.BoneWeight {
	bc := len(bones)
	if bc == 1 {
		return []skeleton.BoneWeight{{Bone: bones[0].Name, Weight: 1.0}}
	}
	arcT = clampFloat(arcT, 0, 1)

	// Centers of each bone segment in [0, 1] arc space.
	// Root (arcT <= c0) is strictly pinned to bone 0.
	pos := arcT*float64(bc) - 0.5
	if pos <= 0 {
		return []skeleton.BoneWeight{{Bone: bones[0].Name, Weight: 1.0}}
	}
	if pos >= float64(bc-1) {
		return []skeleton.BoneWeight{{Bone: bones[bc-1].Name, Weight: 1.0}}
	}
	i0 := int(math.Floor(pos))
	if i0 >= bc-1 {
		i0 = bc - 2
	}
	u := pos - float64(i0)
	// Smoothstep blend between adjacent bones (C1 continuous, sums to 1.0).
	w1 := u * u * (3.0 - 2.0*u)
	w0 := 1.0 - w1
	if w0 <= 1e-9 {
		return []skeleton.BoneWeight{{Bone: bones[i0+1].Name, Weight: 1.0}}
	}
	if w1 <= 1e-9 {
		return []skeleton.BoneWeight{{Bone: bones[i0].Name, Weight: 1.0}}
	}
	return []skeleton.BoneWeight{
		{Bone: bones[i0].Name, Weight: w0},
		{Bone: bones[i0+1].Name, Weight: w1},
	}
}

func wrapAngleDeg(a float64) float64 {
	for a > 180 {
		a -= 360
	}
	for a <= -180 {
		a += 360
	}
	return a
}
