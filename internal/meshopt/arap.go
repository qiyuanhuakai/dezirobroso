package meshopt

import (
	"errors"
	"fmt"
	"math"
	"sort"
)

const (
	defaultARAPMaxIter   = 100
	defaultARAPTol       = 1e-6
	defaultCGTol         = 1e-6
	defaultMinWeight     = 1e-4
	maxCotWeight         = 1e4
	defaultMaxStretch    = 1.8
	defaultMinAreaRatio  = 1e-6
	defaultRepairPasses  = 5
	defaultSoftWeight    = 1.0
	degenerateAreaEps    = 1e-12
)

// ARAPOptions configures the 2D Sorkine-Alexa local-global ARAP solver.
type ARAPOptions struct {
	// MaxIterations is the maximum number of local-global iterations (default 100).
	MaxIterations int
	// Tolerance is the convergence threshold on max vertex displacement (default 1e-6).
	Tolerance float64
	// CGTolerance is the relative residual tolerance for Jacobi-preconditioned CG (default 1e-6).
	CGTolerance float64
	// CGMaxIterations is the maximum CG iterations per global solve (default max(500, 4*numVerts)).
	CGMaxIterations int
	// HandleWeight controls handle enforcement:
	//   <= 0: exact hard elimination (handles fixed strictly at target positions; default).
	//   >  0: soft penalty weight added to handle diagonals in the global SPD system.
	HandleWeight float64
	// MinWeight is the lower clamp for symmetric cotangent weights to guarantee SPD stability (default 1e-4).
	MinWeight float64
}

// ARAPResult holds the output of SolveARAP.
type ARAPResult struct {
	Vertices   [][2]float64 // Optimized 2D vertex positions.
	Rotations  []float64    // Per-vertex proper SO(2) rotation angles in radians.
	Iterations int          // Number of local-global iterations performed.
	Energy     float64      // Final ARAP deformation energy.
	Converged  bool         // Whether the solver converged within Tolerance.
}

// HealOptions configures automatic mesh deformation repair via ARAP.
type HealOptions struct {
	// MaxStretchRatio is the maximum allowed principal stretch ratio sigma1 before healing triggers (default 1.8).
	MaxStretchRatio float64
	// MinAreaRatio is the signed-area ratio threshold at or below which a triangle is treated as folded (default 1e-6).
	MinAreaRatio float64
	// MaxRepairPasses is the maximum number of adaptive handle-relaxation passes (default 5).
	MaxRepairPasses int
	// SoftHandleWeight is the initial soft handle penalty used if hard handles cannot eliminate folds/stretch (default 1.0).
	SoftHandleWeight float64
	// ARAP configures the underlying ARAP solver.
	ARAP ARAPOptions
}

// HealResult holds the healed mesh deformation and diagnostic metrics.
type HealResult struct {
	Vertices         [][2]float64 // Healed vertex positions (restVerts[i] + Deltas[i]).
	Deltas           [][2]float64 // Healed per-vertex displacements relative to restVerts.
	BeforeFolds      int          // Folded/inverted triangle count before healing.
	AfterFolds       int          // Folded/inverted triangle count after healing.
	BeforeMaxStretch float64      // Maximum principal stretch ratio before healing.
	AfterMaxStretch  float64      // Maximum principal stretch ratio after healing.
	Iterations       int          // Total ARAP iterations performed across repair passes.
	Energy           float64      // Final ARAP deformation energy.
	PinnedHandles    []int        // Sorted vertex indices used as handles in the final pass.
}

// MeshMetrics summarizes fold and stretch health of a deformed 2D triangle mesh.
type MeshMetrics struct {
	FoldedTriangles int
	MaxStretch      float64
	MinCompression  float64
	TotalRestArea   float64
	TotalDefArea    float64
}

type edgeWeight struct {
	to int
	w  float64
}

type meshGraph struct {
	n   int
	adj [][]edgeWeight // sorted by neighbor index
	deg []float64      // diagonal sum of weights L_ii
}

type edgeKey struct {
	u, v int
}

func makeEdgeKey(a, b int) edgeKey {
	if a < b {
		return edgeKey{a, b}
	}
	return edgeKey{b, a}
}

func validatePoint(p [2]float64) bool {
	return !math.IsNaN(p[0]) && !math.IsInf(p[0], 0) && !math.IsNaN(p[1]) && !math.IsInf(p[1], 0)
}

func validateMeshInputs(restVerts [][2]float64, tris [][3]int) error {
	if len(restVerts) == 0 {
		return errors.New("meshopt: restVerts is empty")
	}
	for i, p := range restVerts {
		if !validatePoint(p) {
			return fmt.Errorf("meshopt: restVerts[%d] has non-finite coordinates", i)
		}
	}
	n := len(restVerts)
	for ti, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= n || b < 0 || b >= n || c < 0 || c >= n {
			return fmt.Errorf("meshopt: triangle %d index out of range [0,%d): %v", ti, n, tri)
		}
		if a == b || b == c || c == a {
			return fmt.Errorf("meshopt: triangle %d has duplicate vertex indices: %v", ti, tri)
		}
	}
	return nil
}

// cotangent computes cot(angle at k) for edge (i, j) opposite vertex k.
func cotangent(pi, pj, pk [2]float64) float64 {
	ux, uy := pi[0]-pk[0], pi[1]-pk[1]
	vx, vy := pj[0]-pk[0], pj[1]-pk[1]
	dot := ux*vx + uy*vy
	cross := math.Abs(ux*vy - uy*vx)
	if cross < 1e-12 {
		return 0
	}
	return dot / cross
}

// buildCotangentGraph constructs the 1-ring adjacency and symmetric cotangent weights
// clamped to [minWeight, maxCotWeight] to guarantee positive-definite stability even on obtuse triangles.
func buildCotangentGraph(restVerts [][2]float64, tris [][3]int, minWeight float64) *meshGraph {
	n := len(restVerts)
	weights := make(map[edgeKey]float64, len(tris)*2)

	addHalfCot := func(i, j, opp int) {
		k := makeEdgeKey(i, j)
		weights[k] += 0.5 * cotangent(restVerts[i], restVerts[j], restVerts[opp])
	}

	for _, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		addHalfCot(a, b, c)
		addHalfCot(b, c, a)
		addHalfCot(c, a, b)
	}

	adj := make([][]edgeWeight, n)
	deg := make([]float64, n)
	for k, w := range weights {
		if w < minWeight {
			w = minWeight
		} else if w > maxCotWeight {
			w = maxCotWeight
		}
		adj[k.u] = append(adj[k.u], edgeWeight{to: k.v, w: w})
		adj[k.v] = append(adj[k.v], edgeWeight{to: k.u, w: w})
		deg[k.u] += w
		deg[k.v] += w
	}

	for i := range adj {
		sort.Slice(adj[i], func(a, b int) bool {
			return adj[i][a].to < adj[i][b].to
		})
	}

	return &meshGraph{n: n, adj: adj, deg: deg}
}

// fitRigid2D computes the optimal 2D proper rigid motion (R in SO(2), translation t)
// mapping restVerts[idx] -> targetPos[idx] for the supplied handle set.
func fitRigid2D(restVerts [][2]float64, handles map[int][2]float64) (cosT, sinT, tx, ty float64) {
	if len(handles) == 0 {
		return 1, 0, 0, 0
	}
	// Deterministic ordering over handles.
	ids := make([]int, 0, len(handles))
	for id := range handles {
		ids = append(ids, id)
	}
	sort.Ints(ids)

	var cxR, cyR, cxT, cyT float64
	invN := 1.0 / float64(len(ids))
	for _, id := range ids {
		p := restVerts[id]
		q := handles[id]
		cxR += p[0]
		cyR += p[1]
		cxT += q[0]
		cyT += q[1]
	}
	cxR *= invN
	cyR *= invN
	cxT *= invN
	cyT *= invN

	if len(ids) == 1 {
		return 1, 0, cxT - cxR, cyT - cyR
	}

	// Covariance S = sum (p_i - cR)(q_i - cT)^T; maximize tr(R S) over SO(2).
	var s00, s01, s10, s11 float64
	for _, id := range ids {
		px := restVerts[id][0] - cxR
		py := restVerts[id][1] - cyR
		qx := handles[id][0] - cxT
		qy := handles[id][1] - cyT
		s00 += px * qx
		s01 += px * qy
		s10 += py * qx
		s11 += py * qy
	}

	a := s00 + s11
	b := s01 - s10
	norm := math.Hypot(a, b)
	if norm < 1e-15 {
		cosT, sinT = 1, 0
	} else {
		cosT = a / norm
		sinT = b / norm
	}

	// t = cT - R * cR
	tx = cxT - (cosT*cxR - sinT*cyR)
	ty = cyT - (sinT*cxR + cosT*cyR)
	return cosT, sinT, tx, ty
}

// findUnpinnedComponentAnchors finds one anchor vertex per connected component
// that contains >= 2 vertices and zero user handles, so the global linear system is strictly SPD.
func findUnpinnedComponentAnchors(g *meshGraph, handles map[int][2]float64) []int {
	visited := make([]bool, g.n)
	queue := make([]int, 0, g.n)
	var extraAnchors []int

	for start := 0; start < g.n; start++ {
		if visited[start] || len(g.adj[start]) == 0 {
			visited[start] = true
			continue
		}
		queue = queue[:0]
		queue = append(queue, start)
		visited[start] = true
		hasHandle := false
		minIdx := start

		for head := 0; head < len(queue); head++ {
			u := queue[head]
			if _, ok := handles[u]; ok {
				hasHandle = true
			}
			if u < minIdx {
				minIdx = u
			}
			for _, e := range g.adj[u] {
				if !visited[e.to] {
					visited[e.to] = true
					queue = append(queue, e.to)
				}
			}
		}

		if !hasHandle {
			extraAnchors = append(extraAnchors, minIdx)
		}
	}
	return extraAnchors
}

// solveJacobiCG solves the sparse symmetric positive-definite system A*x = b
// on the subset of active (non-eliminated) vertices using Jacobi-preconditioned Conjugate Gradient.
//
// Matrix entries on active vertex i:
//   A_ii = g.deg[i] + extraDiag[i]
//   A_ij = -w_ij  (for neighbor j that is also active)
func solveJacobiCG(
	g *meshGraph,
	fixed []bool,
	extraDiag []float64,
	b []float64,
	x []float64,
	tol float64,
	maxIter int,
) {
	n := g.n
	r := make([]float64, n)
	z := make([]float64, n)
	p := make([]float64, n)
	ap := make([]float64, n)
	invDiag := make([]float64, n)

	var bNormSq float64
	activeCount := 0
	for i := 0; i < n; i++ {
		if fixed[i] {
			continue
		}
		diag := g.deg[i]
		if extraDiag != nil {
			diag += extraDiag[i]
		}
		if diag <= 0 {
			continue
		}
		activeCount++
		invDiag[i] = 1.0 / diag
		bNormSq += b[i] * b[i]
	}
	if activeCount == 0 {
		return
	}

	// r = b - A*x
	var rNormSq, rzOld float64
	for i := 0; i < n; i++ {
		if fixed[i] || invDiag[i] == 0 {
			continue
		}
		diag := g.deg[i]
		if extraDiag != nil {
			diag += extraDiag[i]
		}
		ax := diag * x[i]
		for _, e := range g.adj[i] {
			if !fixed[e.to] {
				ax -= e.w * x[e.to]
			}
		}
		ri := b[i] - ax
		r[i] = ri
		zi := invDiag[i] * ri
		z[i] = zi
		p[i] = zi
		rNormSq += ri * ri
		rzOld += ri * zi
	}

	bNorm := math.Sqrt(bNormSq)
	if bNorm < 1.0 {
		bNorm = 1.0
	}
	tolSq := (tol * bNorm) * (tol * bNorm)
	if rNormSq <= tolSq {
		return
	}

	for iter := 0; iter < maxIter; iter++ {
		var pAp float64
		for i := 0; i < n; i++ {
			if fixed[i] || invDiag[i] == 0 {
				continue
			}
			diag := g.deg[i]
			if extraDiag != nil {
				diag += extraDiag[i]
			}
			v := diag * p[i]
			for _, e := range g.adj[i] {
				if !fixed[e.to] {
					v -= e.w * p[e.to]
				}
			}
			ap[i] = v
			pAp += p[i] * v
		}
		if pAp <= 1e-30 {
			break
		}

		alpha := rzOld / pAp
		rNormSq = 0
		var rzNew float64
		for i := 0; i < n; i++ {
			if fixed[i] || invDiag[i] == 0 {
				continue
			}
			x[i] += alpha * p[i]
			ri := r[i] - alpha * ap[i]
			r[i] = ri
			zi := invDiag[i] * ri
			z[i] = zi
			rNormSq += ri * ri
			rzNew += ri * zi
		}
		if rNormSq <= tolSq {
			break
		}
		if math.Abs(rzOld) <= 1e-30 {
			break
		}
		beta := rzNew / rzOld
		for i := 0; i < n; i++ {
			if fixed[i] || invDiag[i] == 0 {
				continue
			}
			p[i] = z[i] + beta*p[i]
		}
		rzOld = rzNew
	}
}

// computeLocalRotations solves the exact 2x2 proper SO(2) rotation R_i for each vertex i:
//   S_i = sum_{j in N(i)} w_ij (p_i - p_j)(p'_i - p'_j)^T
//   theta_i = atan2(S_01 - S_10, S_00 + S_11)
// maximizing tr(R_i S_i) with det(R_i) = +1 (zero reflection).
func computeLocalRotations(g *meshGraph, restVerts, curVerts [][2]float64, cosR, sinR, angles []float64) {
	for i := 0; i < g.n; i++ {
		if len(g.adj[i]) == 0 {
			cosR[i] = 1
			sinR[i] = 0
			angles[i] = 0
			continue
		}
		var s00, s01, s10, s11 float64
		pi := restVerts[i]
		qi := curVerts[i]
		for _, e := range g.adj[i] {
			j := e.to
			ex := pi[0] - restVerts[j][0]
			ey := pi[1] - restVerts[j][1]
			epx := qi[0] - curVerts[j][0]
			epy := qi[1] - curVerts[j][1]
			s00 += e.w * ex * epx
			s01 += e.w * ex * epy
			s10 += e.w * ey * epx
			s11 += e.w * ey * epy
		}
		a := s00 + s11
		b := s01 - s10
		norm := math.Hypot(a, b)
		if norm < 1e-15 {
			cosR[i] = 1
			sinR[i] = 0
			angles[i] = 0
		} else {
			cosR[i] = a / norm
			sinR[i] = b / norm
			angles[i] = math.Atan2(b, a)
		}
	}
}

// computeARAPEnergy computes E = 0.5 * sum_i sum_{j in N(i)} w_ij || (p'_i - p'_j) - R_i (p_i - p_j) ||^2.
func computeARAPEnergy(g *meshGraph, restVerts, curVerts [][2]float64, cosR, sinR []float64) float64 {
	var total float64
	for i := 0; i < g.n; i++ {
		pi := restVerts[i]
		qi := curVerts[i]
		ci, si := cosR[i], sinR[i]
		for _, e := range g.adj[i] {
			j := e.to
			ex := pi[0] - restVerts[j][0]
			ey := pi[1] - restVerts[j][1]
			rex := ci*ex - si*ey
			rey := si*ex + ci*ey
			dx := (qi[0] - curVerts[j][0]) - rex
			dy := (qi[1] - curVerts[j][1]) - rey
			total += e.w * (dx*dx + dy*dy)
		}
	}
	return 0.5 * total
}

// SolveARAP runs classic Sorkine-Alexa 2D local-global As-Rigid-As-Possible mesh optimization.
//
// If initVerts is nil, vertices are initialized via an optimal 2D rigid Procrustes fit to the handles
// (or restVerts if no handles are given). Handle constraints are enforced via exact hard elimination
// when opts.HandleWeight <= 0, or via soft SPD diagonal penalty when opts.HandleWeight > 0.
func SolveARAP(
	restVerts, initVerts [][2]float64,
	tris [][3]int,
	handles map[int][2]float64,
	opts ARAPOptions,
) (*ARAPResult, error) {
	if err := validateMeshInputs(restVerts, tris); err != nil {
		return nil, err
	}
	n := len(restVerts)
	if initVerts != nil && len(initVerts) != n {
		return nil, fmt.Errorf("meshopt: initVerts length %d != restVerts length %d", len(initVerts), n)
	}
	for i, p := range initVerts {
		if !validatePoint(p) {
			return nil, fmt.Errorf("meshopt: initVerts[%d] has non-finite coordinates", i)
		}
	}
	for id, p := range handles {
		if id < 0 || id >= n {
			return nil, fmt.Errorf("meshopt: handle index %d out of range [0,%d)", id, n)
		}
		if !validatePoint(p) {
			return nil, fmt.Errorf("meshopt: handle[%d] has non-finite coordinates", id)
		}
	}

	maxIter := opts.MaxIterations
	if maxIter <= 0 {
		maxIter = defaultARAPMaxIter
	}
	tol := opts.Tolerance
	if tol <= 0 {
		tol = defaultARAPTol
	}
	cgTol := opts.CGTolerance
	if cgTol <= 0 {
		cgTol = defaultCGTol
	}
	cgMaxIter := opts.CGMaxIterations
	if cgMaxIter <= 0 {
		cgMaxIter = 4 * n
		if cgMaxIter < 500 {
			cgMaxIter = 500
		}
	}
	minW := opts.MinWeight
	if minW <= 0 {
		minW = defaultMinWeight
	}
	softHandles := opts.HandleWeight > 0 && !math.IsInf(opts.HandleWeight, 0)
	if math.IsNaN(opts.HandleWeight) {
		return nil, errors.New("meshopt: HandleWeight is NaN")
	}

	g := buildCotangentGraph(restVerts, tris, minW)

	// Initialize working positions.
	cur := make([][2]float64, n)
	if initVerts != nil {
		copy(cur, initVerts)
	} else if len(handles) > 0 {
		c, s, tx, ty := fitRigid2D(restVerts, handles)
		for i, p := range restVerts {
			cur[i] = [2]float64{
				c*p[0] - s*p[1] + tx,
				s*p[0] + c*p[1] + ty,
			}
		}
	} else {
		copy(cur, restVerts)
	}

	// Build hard/soft constraint masks.
	fixed := make([]bool, n)
	var extraDiag []float64
	if softHandles {
		extraDiag = make([]float64, n)
		for id := range handles {
			extraDiag[id] = opts.HandleWeight
		}
	} else {
		for id, pos := range handles {
			fixed[id] = true
			cur[id] = pos
		}
	}

	// Pin isolated vertices and one anchor per unpinned connected component so A is strictly SPD.
	for i := 0; i < n; i++ {
		if len(g.adj[i]) == 0 {
			fixed[i] = true
			if pos, ok := handles[i]; ok {
				cur[i] = pos
			}
		}
	}
	extraAnchors := findUnpinnedComponentAnchors(g, handles)
	for _, id := range extraAnchors {
		fixed[id] = true
	}

	cosR := make([]float64, n)
	sinR := make([]float64, n)
	angles := make([]float64, n)
	bx := make([]float64, n)
	by := make([]float64, n)
	xx := make([]float64, n)
	xy := make([]float64, n)
	for i := 0; i < n; i++ {
		xx[i] = cur[i][0]
		xy[i] = cur[i][1]
	}

	converged := false
	iters := 0
	for iter := 0; iter < maxIter; iter++ {
		iters = iter + 1

		// 1. Local step: exact 2x2 SO(2) rotations.
		computeLocalRotations(g, restVerts, cur, cosR, sinR, angles)

		// 2. Global step: assemble RHS b_i = sum_{j in N(i)} (w_ij / 2) * (R_i + R_j) * (p_i - p_j).
		for i := 0; i < n; i++ {
			if fixed[i] {
				bx[i] = 0
				by[i] = 0
				continue
			}
			var rx, ry float64
			pi := restVerts[i]
			ci, si := cosR[i], sinR[i]
			for _, e := range g.adj[i] {
				j := e.to
				ex := pi[0] - restVerts[j][0]
				ey := pi[1] - restVerts[j][1]
				halfC := 0.5 * (ci + cosR[j])
				halfS := 0.5 * (si + sinR[j])
				rx += e.w * (halfC*ex - halfS*ey)
				ry += e.w * (halfS*ex + halfC*ey)
				if fixed[j] {
					rx += e.w * cur[j][0]
					ry += e.w * cur[j][1]
				}
			}
			if softHandles {
				if hPos, ok := handles[i]; ok {
					rx += opts.HandleWeight * hPos[0]
					ry += opts.HandleWeight * hPos[1]
				}
			}
			bx[i] = rx
			by[i] = ry
		}

		// Solve sparse SPD linear system for X and Y independently via Jacobi-preconditioned CG.
		solveJacobiCG(g, fixed, extraDiag, bx, xx, cgTol, cgMaxIter)
		solveJacobiCG(g, fixed, extraDiag, by, xy, cgTol, cgMaxIter)

		var maxMove float64
		for i := 0; i < n; i++ {
			if fixed[i] {
				continue
			}
			dx := xx[i] - cur[i][0]
			dy := xy[i] - cur[i][1]
			d := math.Hypot(dx, dy)
			if d > maxMove {
				maxMove = d
			}
			cur[i][0] = xx[i]
			cur[i][1] = xy[i]
		}

		if maxMove <= tol {
			converged = true
			break
		}
	}

	// Recompute final rotations and ARAP energy at the converged positions.
	computeLocalRotations(g, restVerts, cur, cosR, sinR, angles)
	energy := computeARAPEnergy(g, restVerts, cur, cosR, sinR)

	return &ARAPResult{
		Vertices:   cur,
		Rotations:  angles,
		Iterations: iters,
		Energy:     energy,
		Converged:  converged,
	}, nil
}

// triangleStretch computes signed area ratio and exact principal stretches (sigma1 >= sigma2 >= 0)
// of the 2x2 affine deformation gradient F = Ds * Dm^-1 for a single triangle.
func triangleStretch(
	ra, rb, rc [2]float64,
	da, db, dc [2]float64,
) (areaRatio, sigma1, sigma2, restArea, defArea float64, ok bool) {
	m00 := rb[0] - ra[0]
	m10 := rb[1] - ra[1]
	m01 := rc[0] - ra[0]
	m11 := rc[1] - ra[1]
	detM := m00*m11 - m01*m10
	if math.Abs(detM) < degenerateAreaEps {
		return 1, 1, 1, 0, 0, false
	}

	s00 := db[0] - da[0]
	s10 := db[1] - da[1]
	s01 := dc[0] - da[0]
	s11 := dc[1] - da[1]
	detS := s00*s11 - s01*s10

	areaRatio = detS / detM
	restArea = 0.5 * math.Abs(detM)
	defArea = 0.5 * math.Abs(detS)

	invDet := 1.0 / detM
	// Dm^-1 = invDet * [[m11, -m01], [-m10, m00]]
	// F = Ds * Dm^-1
	f00 := (s00*m11 - s01*m10) * invDet
	f01 := (-s00*m01 + s01*m00) * invDet
	f10 := (s10*m11 - s11*m10) * invDet
	f11 := (-s10*m01 + s11*m00) * invDet

	// Exact closed-form singular values of 2x2 matrix F.
	e := 0.5 * (f00 + f11)
	f := 0.5 * (f00 - f11)
	g := 0.5 * (f01 + f10)
	h := 0.5 * (f10 - f01)
	q := math.Hypot(e, h)
	r := math.Hypot(f, g)
	sigma1 = q + r
	sigma2 = math.Abs(q - r)
	return areaRatio, sigma1, sigma2, restArea, defArea, true
}

// ComputeMeshMetrics evaluates fold count, maximum principal stretch, minimum compression,
// and total unsigned rest/deformed areas across all triangles.
func ComputeMeshMetrics(
	restVerts, deformedVerts [][2]float64,
	tris [][3]int,
	minAreaRatio float64,
) (MeshMetrics, error) {
	if err := validateMeshInputs(restVerts, tris); err != nil {
		return MeshMetrics{}, err
	}
	if len(deformedVerts) != len(restVerts) {
		return MeshMetrics{}, fmt.Errorf("meshopt: deformedVerts length %d != restVerts length %d", len(deformedVerts), len(restVerts))
	}
	if minAreaRatio <= 0 {
		minAreaRatio = defaultMinAreaRatio
	}

	m := MeshMetrics{
		MaxStretch:     1.0,
		MinCompression: math.Inf(1),
	}
	hasValid := false
	for _, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		ar, s1, s2, rArea, dArea, ok := triangleStretch(
			restVerts[a], restVerts[b], restVerts[c],
			deformedVerts[a], deformedVerts[b], deformedVerts[c],
		)
		if !ok {
			continue
		}
		hasValid = true
		m.TotalRestArea += rArea
		m.TotalDefArea += dArea
		if ar <= minAreaRatio {
			m.FoldedTriangles++
		}
		if s1 > m.MaxStretch {
			m.MaxStretch = s1
		}
		if s2 < m.MinCompression {
			m.MinCompression = s2
		}
	}
	if !hasValid {
		m.MinCompression = 1.0
	}
	return m, nil
}

// findBoundaryVertices returns a boolean mask marking vertices on mesh boundary edges (edges shared by exactly 1 triangle).
func findBoundaryVertices(n int, tris [][3]int) []bool {
	counts := make(map[edgeKey]int, len(tris)*2)
	for _, tri := range tris {
		counts[makeEdgeKey(tri[0], tri[1])]++
		counts[makeEdgeKey(tri[1], tri[2])]++
		counts[makeEdgeKey(tri[2], tri[0])]++
	}
	isBnd := make([]bool, n)
	for k, c := range counts {
		if c == 1 {
			isBnd[k.u] = true
			isBnd[k.v] = true
		}
	}
	return isBnd
}

// harmonicInitFromHandles initializes free vertices by fitting a global 2D rigid motion to the handles
// and harmonically interpolating residual handle displacements across free vertices.
// This untangles folded regions cleanly before ARAP refinement.
func harmonicInitFromHandles(
	g *meshGraph,
	restVerts [][2]float64,
	handles map[int][2]float64,
	cgTol float64,
	cgMaxIter int,
) [][2]float64 {
	n := len(restVerts)
	c, s, tx, ty := fitRigid2D(restVerts, handles)

	base := make([][2]float64, n)
	for i, p := range restVerts {
		base[i] = [2]float64{
			c*p[0] - s*p[1] + tx,
			s*p[0] + c*p[1] + ty,
		}
	}

	fixed := make([]bool, n)
	resX := make([]float64, n)
	resY := make([]float64, n)
	for id, pos := range handles {
		fixed[id] = true
		resX[id] = pos[0] - base[id][0]
		resY[id] = pos[1] - base[id][1]
	}
	for i := 0; i < n; i++ {
		if len(g.adj[i]) == 0 {
			fixed[i] = true
		}
	}
	for _, id := range findUnpinnedComponentAnchors(g, handles) {
		fixed[id] = true
	}

	bx := make([]float64, n)
	by := make([]float64, n)
	for i := 0; i < n; i++ {
		if fixed[i] {
			continue
		}
		var rx, ry float64
		for _, e := range g.adj[i] {
			if fixed[e.to] {
				rx += e.w * resX[e.to]
				ry += e.w * resY[e.to]
			}
		}
		bx[i] = rx
		by[i] = ry
	}

	solveJacobiCG(g, fixed, nil, bx, resX, cgTol, cgMaxIter)
	solveJacobiCG(g, fixed, nil, by, resY, cgTol, cgMaxIter)

	out := make([][2]float64, n)
	for i := 0; i < n; i++ {
		out[i] = [2]float64{base[i][0] + resX[i], base[i][1] + resY[i]}
	}
	return out
}

// HealMeshDeform detects folded/inverted triangles or excessive stretch in a deformed 2D mesh,
// automatically selects well-behaved boundary/anchor vertices as handles, and runs 2D ARAP
// to smoothly heal tears, folds, and kinks while preserving intentional silhouette motion.
func HealMeshDeform(
	restVerts, deltas [][2]float64,
	tris [][3]int,
	opts HealOptions,
) (*HealResult, error) {
	if err := validateMeshInputs(restVerts, tris); err != nil {
		return nil, err
	}
	n := len(restVerts)
	if len(deltas) != n {
		return nil, fmt.Errorf("meshopt: deltas length %d != restVerts length %d", len(deltas), n)
	}
	deformed := make([][2]float64, n)
	for i := 0; i < n; i++ {
		if !validatePoint(deltas[i]) {
			return nil, fmt.Errorf("meshopt: deltas[%d] has non-finite coordinates", i)
		}
		deformed[i] = [2]float64{restVerts[i][0] + deltas[i][0], restVerts[i][1] + deltas[i][1]}
	}

	maxStretch := opts.MaxStretchRatio
	if maxStretch <= 1.0 {
		maxStretch = defaultMaxStretch
	}
	minAreaRatio := opts.MinAreaRatio
	if minAreaRatio <= 0 {
		minAreaRatio = defaultMinAreaRatio
	}
	maxPasses := opts.MaxRepairPasses
	if maxPasses <= 0 {
		maxPasses = defaultRepairPasses
	}
	softWeight := opts.SoftHandleWeight
	if softWeight <= 0 {
		softWeight = defaultSoftWeight
	}
	arapOpts := opts.ARAP
	minW := arapOpts.MinWeight
	if minW <= 0 {
		minW = defaultMinWeight
	}
	cgTol := arapOpts.CGTolerance
	if cgTol <= 0 {
		cgTol = defaultCGTol
	}
	cgMaxIter := arapOpts.CGMaxIterations
	if cgMaxIter <= 0 {
		cgMaxIter = 4 * n
		if cgMaxIter < 500 {
			cgMaxIter = 500
		}
	}

	beforeMetrics, err := ComputeMeshMetrics(restVerts, deformed, tris, minAreaRatio)
	if err != nil {
		return nil, err
	}

	// If mesh is already healthy, return untouched.
	if beforeMetrics.FoldedTriangles == 0 && beforeMetrics.MaxStretch <= maxStretch {
		outVerts := make([][2]float64, n)
		outDeltas := make([][2]float64, n)
		copy(outVerts, deformed)
		copy(outDeltas, deltas)
		return &HealResult{
			Vertices:         outVerts,
			Deltas:           outDeltas,
			BeforeFolds:      0,
			AfterFolds:       0,
			BeforeMaxStretch: beforeMetrics.MaxStretch,
			AfterMaxStretch:  beforeMetrics.MaxStretch,
			Iterations:       0,
			Energy:           0,
		}, nil
	}

	g := buildCotangentGraph(restVerts, tris, minW)
	isBnd := findBoundaryVertices(n, tris)

	// Per-vertex damage analysis on the original deformed mesh.
	damaged := make([]bool, n)
	vertDistortion := make([]float64, n)
	vertFoldHits := make([]int, n)
	minCompLimit := 1.0 / maxStretch

	for _, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		ar, s1, s2, _, _, ok := triangleStretch(
			restVerts[a], restVerts[b], restVerts[c],
			deformed[a], deformed[b], deformed[c],
		)
		if !ok {
			continue
		}
		folded := ar <= minAreaRatio
		stretched := s1 > maxStretch || s2 < minCompLimit
		dist := s1
		if s2 > 1e-6 && 1.0/s2 > dist {
			dist = 1.0 / s2
		}
		if folded {
			dist += 100.0
		}
		for _, v := range tri {
			if dist > vertDistortion[v] {
				vertDistortion[v] = dist
			}
			if folded {
				vertFoldHits[v]++
			}
			if folded || stretched {
				damaged[v] = true
			}
		}
	}

	// selectAnchors picks clean handles (or lowest-distortion boundary/interior anchors if too few clean vertices exist).
	selectAnchors := func(dmg []bool) map[int][2]float64 {
		handles := make(map[int][2]float64)
		for i := 0; i < n; i++ {
			if !dmg[i] && len(g.adj[i]) > 0 {
				handles[i] = deformed[i]
			}
		}
		if len(handles) >= 2 {
			return handles
		}
		// Fallback when almost the entire mesh is distorted: choose healthiest anchor vertices,
		// preferring boundary vertices with zero fold hits and smallest stretch distortion.
		type cand struct {
			id    int
			folds int
			bnd   bool
			dist  float64
		}
		cands := make([]cand, 0, n)
		for i := 0; i < n; i++ {
			if len(g.adj[i]) == 0 {
				continue
			}
			cands = append(cands, cand{
				id:    i,
				folds: vertFoldHits[i],
				bnd:   isBnd[i],
				dist:  vertDistortion[i],
			})
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].folds != cands[j].folds {
				return cands[i].folds < cands[j].folds
			}
			if cands[i].bnd != cands[j].bnd {
				return cands[i].bnd
			}
			if cands[i].dist != cands[j].dist {
				return cands[i].dist < cands[j].dist
			}
			return cands[i].id < cands[j].id
		})
		anchorCount := len(cands) / 4
		if anchorCount < 2 {
			anchorCount = 2
		}
		if anchorCount > len(cands) {
			anchorCount = len(cands)
		}
		handles = make(map[int][2]float64, anchorCount)
		for i := 0; i < anchorCount; i++ {
			id := cands[i].id
			handles[id] = deformed[id]
		}
		return handles
	}

	// Track the best candidate solution across passes.
	bestVerts := deformed
	bestMetrics := beforeMetrics
	bestEnergy := math.Inf(1)
	var bestHandles []int
	totalIters := 0

	curDamaged := make([]bool, n)
	copy(curDamaged, damaged)

	isBetter := func(cand, cur MeshMetrics) bool {
		if cand.FoldedTriangles != cur.FoldedTriangles {
			return cand.FoldedTriangles < cur.FoldedTriangles
		}
		return cand.MaxStretch < cur.MaxStretch
	}

	sortedKeys := func(m map[int][2]float64) []int {
		keys := make([]int, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		return keys
	}

	for pass := 0; pass < maxPasses; pass++ {
		handles := selectAnchors(curDamaged)
		passOpts := arapOpts

		// Pass 0..1 try hard handles (expanding damaged ring if needed);
		// subsequent passes escalate to soft handles with decreasing penalty weight
		// so even globally overstretched boundaries relax to rigid, fold-free shapes.
		useSoft := false
		if pass >= 2 {
			useSoft = true
			scale := math.Pow(0.25, float64(pass-2))
			passOpts.HandleWeight = softWeight * scale
		} else if len(handles) <= n/3 && beforeMetrics.MaxStretch > maxStretch*1.25 {
			// If almost the entire mesh is globally overstretched from the start, use soft handles earlier.
			useSoft = true
			passOpts.HandleWeight = softWeight
		} else {
			passOpts.HandleWeight = 0
		}

		// Untangled initialization: global 2D rigid Procrustes + harmonic residual interpolation
		// (or pure rigid Procrustes when using soft handles on globally overstretched meshes).
		var initPos [][2]float64
		if useSoft {
			c, s, tx, ty := fitRigid2D(restVerts, handles)
			initPos = make([][2]float64, n)
			for i, p := range restVerts {
				initPos[i] = [2]float64{c*p[0] - s*p[1] + tx, s*p[0] + c*p[1] + ty}
			}
		} else {
			initPos = harmonicInitFromHandles(g, restVerts, handles, cgTol, cgMaxIter)
		}

		res, err := SolveARAP(restVerts, initPos, tris, handles, passOpts)
		if err != nil {
			return nil, err
		}
		totalIters += res.Iterations

		metrics, err := ComputeMeshMetrics(restVerts, res.Vertices, tris, minAreaRatio)
		if err != nil {
			return nil, err
		}

		if isBetter(metrics, bestMetrics) || (metrics.FoldedTriangles == bestMetrics.FoldedTriangles && math.Abs(metrics.MaxStretch-bestMetrics.MaxStretch) < 1e-9 && res.Energy < bestEnergy) {
			bestVerts = res.Vertices
			bestMetrics = metrics
			bestEnergy = res.Energy
			bestHandles = sortedKeys(handles)
		}

		if metrics.FoldedTriangles == 0 && metrics.MaxStretch <= maxStretch {
			break
		}

		// Expand damaged region around any remaining bad triangles for the next pass.
		nextDamaged := make([]bool, n)
		copy(nextDamaged, curDamaged)
		expanded := false
		for _, tri := range tris {
			a, b, c := tri[0], tri[1], tri[2]
			ar, s1, s2, _, _, ok := triangleStretch(
				restVerts[a], restVerts[b], restVerts[c],
				res.Vertices[a], res.Vertices[b], res.Vertices[c],
			)
			if !ok {
				continue
			}
			if ar <= minAreaRatio || s1 > maxStretch || s2 < minCompLimit {
				for _, v := range tri {
					if !nextDamaged[v] {
						nextDamaged[v] = true
						expanded = true
					}
					for _, e := range g.adj[v] {
						if !nextDamaged[e.to] {
							nextDamaged[e.to] = true
							expanded = true
						}
					}
				}
			}
		}
		if expanded {
			curDamaged = nextDamaged
		}
	}

	outDeltas := make([][2]float64, n)
	for i := 0; i < n; i++ {
		outDeltas[i] = [2]float64{
			bestVerts[i][0] - restVerts[i][0],
			bestVerts[i][1] - restVerts[i][1],
		}
	}
	if math.IsInf(bestEnergy, 1) {
		bestEnergy = 0
	}

	return &HealResult{
		Vertices:         bestVerts,
		Deltas:           outDeltas,
		BeforeFolds:      beforeMetrics.FoldedTriangles,
		AfterFolds:       bestMetrics.FoldedTriangles,
		BeforeMaxStretch: beforeMetrics.MaxStretch,
		AfterMaxStretch:  bestMetrics.MaxStretch,
		Iterations:       totalIters,
		Energy:           bestEnergy,
		PinnedHandles:    bestHandles,
	}, nil
}
