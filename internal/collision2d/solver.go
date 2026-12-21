package collision2d

import (
	"fmt"
	"math"
)

const (
	defaultSubsteps   = 4
	defaultIterations = 6
)

// ChainConfig configures an XPBD hair/ribbon chain simulation with 2D collider projection
// and tangential Coulomb friction.
type ChainConfig struct {
	RestPoints     [][2]float64 `json:"rest_points"`
	ParticleRadius float64      `json:"particle_radius"`
	Gravity        [2]float64   `json:"gravity"`
	Wind           [2]float64   `json:"wind"`
	Damping        float64      `json:"damping"`    // linear velocity drag coefficient (>= 0, 1/s)
	Stiffness      float64      `json:"stiffness"`  // 0..1: maps to stretch and bend compliance
	Friction       float64      `json:"friction"`   // 0..1: tangential slide resistance on colliders
	Substeps       int          `json:"substeps"`   // default 4
	Iterations     int          `json:"iterations"` // default 6
}

// ChainSolver simulates a 1D chain of particles (hair strand, ribbon, sleeve edge) using
// Extended Position Based Dynamics (XPBD) with stretch/bend constraints and 2D capsule/circle
// collision projection with Coulomb friction.
type ChainSolver struct {
	cfg ChainConfig

	pos      [][2]float64
	prevPos  [][2]float64
	vel      [][2]float64
	invMass  []float64
	rest     [][2]float64
	restLen  []float64 // segment i -> i+1 rest length
	skipLen  []float64 // bend segment i -> i+2 rest length
	rootDir0 [2]float64

	stretchCompliance float64
	bendCompliance    float64

	// Scratch buffers reused across substeps to avoid per-step allocations.
	lambdaStretch []float64
	lambdaBend    []float64
	contactPen    []float64
	contactNormal [][2]float64
}

// NewChainSolver constructs and validates a ChainSolver from cfg.
func NewChainSolver(cfg ChainConfig) (*ChainSolver, error) {
	n := len(cfg.RestPoints)
	if n < 2 {
		return nil, fmt.Errorf("collision2d: ChainConfig requires at least 2 RestPoints, got %d", n)
	}
	for i, p := range cfg.RestPoints {
		if !isFinite2(p) {
			return nil, fmt.Errorf("collision2d: RestPoints[%d] contains non-finite coordinates", i)
		}
	}
	if !isFinite2(cfg.Gravity) || !isFinite2(cfg.Wind) {
		return nil, fmt.Errorf("collision2d: Gravity and Wind must be finite")
	}
	if math.IsNaN(cfg.ParticleRadius) || math.IsInf(cfg.ParticleRadius, 0) || cfg.ParticleRadius < 0 {
		return nil, fmt.Errorf("collision2d: ParticleRadius must be finite and >= 0")
	}
	if math.IsNaN(cfg.Damping) || math.IsInf(cfg.Damping, 0) || cfg.Damping < 0 {
		return nil, fmt.Errorf("collision2d: Damping must be finite and >= 0")
	}
	if math.IsNaN(cfg.Stiffness) || math.IsInf(cfg.Stiffness, 0) {
		return nil, fmt.Errorf("collision2d: Stiffness must be finite")
	}
	if math.IsNaN(cfg.Friction) || math.IsInf(cfg.Friction, 0) {
		return nil, fmt.Errorf("collision2d: Friction must be finite")
	}

	if cfg.Substeps <= 0 {
		cfg.Substeps = defaultSubsteps
	}
	if cfg.Iterations <= 0 {
		cfg.Iterations = defaultIterations
	}
	cfg.Stiffness = clamp01(cfg.Stiffness)
	cfg.Friction = clamp01(cfg.Friction)

	rest := make([][2]float64, n)
	copy(rest, cfg.RestPoints)
	cfg.RestPoints = rest

	restLen := make([]float64, n-1)
	for i := 0; i < n-1; i++ {
		l := math.Hypot(rest[i+1][0]-rest[i][0], rest[i+1][1]-rest[i][1])
		if l <= 1e-9 {
			return nil, fmt.Errorf("collision2d: RestPoints[%d] and RestPoints[%d] coincide (segment length %.3g)", i, i+1, l)
		}
		restLen[i] = l
	}

	skipLen := make([]float64, max(0, n-2))
	for i := 0; i < n-2; i++ {
		skipLen[i] = math.Hypot(rest[i+2][0]-rest[i][0], rest[i+2][1]-rest[i][1])
	}

	rootDir0 := [2]float64{
		(rest[1][0] - rest[0][0]) / restLen[0],
		(rest[1][1] - rest[0][1]) / restLen[0],
	}

	invMass := make([]float64, n)
	invMass[0] = 0 // root particle is pinned
	for i := 1; i < n; i++ {
		invMass[i] = 1
	}

	// Map stiffness [0..1] to XPBD compliances:
	// - Hair remains nearly inextensible across all stiffness values, becoming exact at stiffness=1.
	// - Bending transitions smoothly from silky-soft drape (stiffness=0) to stiff ribbon (stiffness=1).
	soft := 1.0 - cfg.Stiffness
	stretchCompliance := soft * soft * 1e-6
	bendCompliance := 1e-5 + soft*soft*5e-2

	s := &ChainSolver{
		cfg:               cfg,
		pos:               make([][2]float64, n),
		prevPos:           make([][2]float64, n),
		vel:               make([][2]float64, n),
		invMass:           invMass,
		rest:              rest,
		restLen:           restLen,
		skipLen:           skipLen,
		rootDir0:          rootDir0,
		stretchCompliance: stretchCompliance,
		bendCompliance:    bendCompliance,
		lambdaStretch:     make([]float64, n-1),
		lambdaBend:        make([]float64, max(0, n-2)),
		contactPen:        make([]float64, n),
		contactNormal:     make([][2]float64, n),
	}
	s.Reset()
	return s, nil
}

// Reset restores all particles to their rest configuration with zero velocity.
func (s *ChainSolver) Reset() {
	copy(s.pos, s.rest)
	copy(s.prevPos, s.rest)
	clear(s.vel)
}

// Points returns a copy of the current particle positions.
func (s *ChainSolver) Points() [][2]float64 {
	out := make([][2]float64, len(s.pos))
	copy(out, s.pos)
	return out
}

// Step advances the chain simulation by dt seconds with the root particle moving to rootPos
// and root orientation aligned to rootAngleRad, projecting against field with Coulomb friction.
// Returns a copy of the updated particle positions.
func (s *ChainSolver) Step(dt float64, rootPos [2]float64, rootAngleRad float64, field *Field) [][2]float64 {
	if dt <= 0 || math.IsNaN(dt) || math.IsInf(dt, 0) {
		return s.Points()
	}
	if !isFinite2(rootPos) {
		rootPos = s.pos[0]
	}
	if math.IsNaN(rootAngleRad) || math.IsInf(rootAngleRad, 0) {
		rootAngleRad = 0
	}

	n := len(s.pos)
	substeps := s.cfg.Substeps
	iters := s.cfg.Iterations
	h := dt / float64(substeps)
	invH := 1.0 / h
	invH2 := invH * invH

	startRoot := s.pos[0]
	accel := [2]float64{
		s.cfg.Gravity[0] + s.cfg.Wind[0],
		s.cfg.Gravity[1] + s.cfg.Wind[1],
	}
	dampFactor := 1.0
	if s.cfg.Damping > 0 {
		dampFactor = math.Exp(-s.cfg.Damping * h)
	}

	// Rotated initial root direction for soft root-angle alignment.
	cosA, sinA := math.Cos(rootAngleRad), math.Sin(rootAngleRad)
	rootDir := [2]float64{
		s.rootDir0[0]*cosA - s.rootDir0[1]*sinA,
		s.rootDir0[0]*sinA + s.rootDir0[1]*cosA,
	}

	alphaStretch := s.stretchCompliance * invH2
	alphaBend := s.bendCompliance * invH2
	hasColliders := field != nil && len(field.Colliders) > 0
	pr := s.cfg.ParticleRadius
	mu := s.cfg.Friction

	for sub := 0; sub < substeps; sub++ {
		frac := float64(sub+1) / float64(substeps)
		s.prevPos[0] = s.pos[0]
		s.pos[0] = [2]float64{
			startRoot[0] + (rootPos[0]-startRoot[0])*frac,
			startRoot[1] + (rootPos[1]-startRoot[1])*frac,
		}

		// 1. Predict unconstrained particle positions.
		for i := 1; i < n; i++ {
			s.prevPos[i] = s.pos[i]
			s.vel[i][0] = (s.vel[i][0] + accel[0]*h) * dampFactor
			s.vel[i][1] = (s.vel[i][1] + accel[1]*h) * dampFactor
			s.pos[i][0] += s.vel[i][0] * h
			s.pos[i][1] += s.vel[i][1] * h
		}

		// 2. Reset XPBD Lagrange multipliers and contact accumulators.
		clear(s.lambdaStretch)
		clear(s.lambdaBend)
		clear(s.contactPen)
		clear(s.contactNormal)
		lambdaRootBend := 0.0

		// Ghost anchor opposite rootDir so the bend constraint aligns segment 0->1 toward rootAngleRad.
		ghost := [2]float64{
			s.pos[0][0] - rootDir[0]*s.restLen[0],
			s.pos[0][1] - rootDir[1]*s.restLen[0],
		}
		ghostRest := 2.0 * s.restLen[0]

		// 3. Gauss-Seidel XPBD constraint + collision iterations.
		for iter := 0; iter < iters; iter++ {
			// Stretch constraints (i -> i+1).
			for i := 0; i < n-1; i++ {
				s.solveDistance(i, i+1, s.restLen[i], alphaStretch, &s.lambdaStretch[i])
			}

			// Root-angle bending constraint (ghost -> particle 1).
			if s.cfg.Stiffness > 0 {
				dx := s.pos[1][0] - ghost[0]
				dy := s.pos[1][1] - ghost[1]
				dist := math.Hypot(dx, dy)
				var dir [2]float64
				if dist >= 1e-12 {
					dir = [2]float64{dx / dist, dy / dist}
				} else {
					dir = rootDir
				}
				cVal := dist - ghostRest
				// Use slightly stiffer root compliance than free tail bending when Stiffness > 0.
				dLambda := (-cVal - alphaBend*lambdaRootBend) / (1.0 + alphaBend)
				lambdaRootBend += dLambda
				s.pos[1][0] += dir[0] * dLambda
				s.pos[1][1] += dir[1] * dLambda
			}

			// Skip-link bending constraints (i -> i+2).
			for i := 0; i < n-2; i++ {
				if s.skipLen[i] > 1e-9 {
					s.solveDistance(i, i+2, s.skipLen[i], alphaBend, &s.lambdaBend[i])
				}
			}

			// Iterative collision projection against all colliders in field.
			if hasColliders {
				for i := 1; i < n; i++ {
					for _, col := range field.Colliders {
						dist, normal, _ := col.SignedDistance(s.pos[i])
						pen := pr - dist
						if pen > 1e-12 {
							s.pos[i][0] += normal[0] * pen
							s.pos[i][1] += normal[1] * pen
							s.contactPen[i] += pen
							s.contactNormal[i][0] += normal[0] * pen
							s.contactNormal[i][1] += normal[1] * pen
						}
					}
				}
			}
		}

		// 4. Tangential Coulomb friction + final exact collision projection.
		if hasColliders {
			for i := 1; i < n; i++ {
				if s.contactPen[i] > 1e-12 && mu > 0 {
					nx, ny := s.contactNormal[i][0], s.contactNormal[i][1]
					nLen := math.Hypot(nx, ny)
					if nLen > 1e-12 {
						nx /= nLen
						ny /= nLen
						dx := s.pos[i][0] - s.prevPos[i][0]
						dy := s.pos[i][1] - s.prevPos[i][1]
						dn := dx*nx + dy*ny
						tx := dx - dn*nx
						ty := dy - dn*ny
						tLen := math.Hypot(tx, ty)
						if tLen > 1e-12 {
							// Coulomb static/dynamic threshold proportional to accumulated normal push.
							fric := mu * s.contactPen[i]
							if fric > tLen {
								fric = tLen
							}
							scale := fric / tLen
							s.pos[i][0] -= tx * scale
							s.pos[i][1] -= ty * scale
						}
					}
				}
				// Final projection guarantees strict non-penetration after tangential friction adjustment.
				resolved, _, _ := field.ResolvePoint(s.pos[i], pr)
				s.pos[i] = resolved
			}
		}

		// 5. Derive substep velocities from position changes and cancel inward contact velocity.
		s.vel[0] = [2]float64{
			(s.pos[0][0] - s.prevPos[0][0]) * invH,
			(s.pos[0][1] - s.prevPos[0][1]) * invH,
		}
		for i := 1; i < n; i++ {
			vx := (s.pos[i][0] - s.prevPos[i][0]) * invH
			vy := (s.pos[i][1] - s.prevPos[i][1]) * invH
			if hasColliders && s.contactPen[i] > 1e-12 {
				nx, ny := s.contactNormal[i][0], s.contactNormal[i][1]
				nLen := math.Hypot(nx, ny)
				if nLen > 1e-12 {
					nx /= nLen
					ny /= nLen
					vn := vx*nx + vy*ny
					if vn < 0 {
						vx -= vn * nx
						vy -= vn * ny
					}
				}
			}
			s.vel[i] = [2]float64{vx, vy}
		}
	}

	return s.Points()
}

func (s *ChainSolver) solveDistance(a, b int, restLen, alphaTilde float64, lambda *float64) {
	wa, wb := s.invMass[a], s.invMass[b]
	wSum := wa + wb
	if wSum == 0 {
		return
	}
	dx := s.pos[b][0] - s.pos[a][0]
	dy := s.pos[b][1] - s.pos[a][1]
	dist := math.Hypot(dx, dy)
	if dist < 1e-12 {
		// Degenerate overlap: push apart along rest direction.
		rdx := s.rest[b][0] - s.rest[a][0]
		rdy := s.rest[b][1] - s.rest[a][1]
		rl := math.Hypot(rdx, rdy)
		if rl < 1e-12 {
			rdx, rdy, rl = 0, 1, 1
		}
		dx, dy, dist = rdx/rl, rdy/rl, 1e-12
	}
	cVal := dist - restLen
	dLambda := (-cVal - alphaTilde*(*lambda)) / (wSum + alphaTilde)
	*lambda += dLambda
	corrX := (dx / dist) * dLambda
	corrY := (dy / dist) * dLambda
	if wa > 0 {
		s.pos[a][0] -= wa * corrX
		s.pos[a][1] -= wa * corrY
	}
	if wb > 0 {
		s.pos[b][0] += wb * corrX
		s.pos[b][1] += wb * corrY
	}
}

func isFinite2(v [2]float64) bool {
	return !math.IsNaN(v[0]) && !math.IsInf(v[0], 0) &&
		!math.IsNaN(v[1]) && !math.IsInf(v[1], 0)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
