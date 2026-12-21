package inochi

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// SDKMotionFinding flags non-smooth physics/deform behavior such as SimplePhysics
// hitting its hard [-1, 1] clamp wall (freezing flat then snapping off) or sudden jerk spikes.
type SDKMotionFinding struct {
	Severity      string  `json:"severity"` // "warn" or "fail"
	Code          string  `json:"code"`
	Node          uint32  `json:"node_id"`
	Part          string  `json:"part"`
	Frame         int     `json:"frame,omitempty"`
	Metric        float64 `json:"metric"`
	PlateauFrames int     `json:"plateau_frames,omitempty"`
	Message       string  `json:"message"`
}

// SDKSwapFinding flags structural rig defects in opacity-driven sprite/limb swaps:
// e.g., an activated forearm/limb swap colliding with an unhidden hanging sleeve/arm on the same side,
// or a wide crossfade window across a large limb displacement that creates X-shaped dual-limb ghosting.
type SDKSwapFinding struct {
	Severity  string  `json:"severity"` // "warn" or "fail"
	Code      string  `json:"code"`
	Parameter string  `json:"parameter"`
	Part      string  `json:"part"`
	Conflict  string  `json:"conflict_part,omitempty"`
	Metric    float64 `json:"metric"`
	Message   string  `json:"message"`
}

// SDKAudit reads all Part meshes after the native SDK evaluates each frame,
// including nodes inside composites. Coordinates remain in the part's local
// space. A zero-area source triangle has no meaningful signed area ratio.
type SDKAudit struct {
	Model           string             `json:"model_sha256"`
	Backend         Backend            `json:"backend,omitempty"`
	ProtocolVersion int                `json:"protocol_version,omitempty"`
	Controls        string             `json:"desktop_controls_sha256,omitempty"`
	Timeline        string             `json:"timeline_sha256,omitempty"`
	Frames          int                `json:"frames"`
	Parts           int                `json:"drawable_parts"`
	Triangles       int64              `json:"triangle_samples"`
	Degenerate      int                `json:"degenerate_rest_triangles"`
	Risks           int                `json:"at_risk_samples"`
	MotionFailures  int                `json:"motion_failures,omitempty"`
	SwapFailures    int                `json:"swap_failures,omitempty"`
	Affected        []SDKPartRisk      `json:"affected_parts,omitempty"`
	MotionFindings  []SDKMotionFinding `json:"motion_findings,omitempty"`
	SwapFindings    []SDKSwapFinding   `json:"swap_findings,omitempty"`
	Worst           *PoseFinding       `json:"minimum,omitempty"`
	Examples        []PoseFinding      `json:"examples,omitempty"`
	Scope           string             `json:"scope"`
}

// Each repeated fold is counted once per affected triangle and once per
// sampled frame in addition to the raw frame/triangle count.
type SDKPartRisk struct {
	Node      uint32      `json:"node_id"`
	Part      string      `json:"part"`
	First     int         `json:"first_frame"`
	Last      int         `json:"last_frame"`
	Frames    int         `json:"affected_frames"`
	Triangles int         `json:"unique_triangles"`
	Samples   int         `json:"at_risk_samples"`
	Worst     PoseFinding `json:"minimum"`
}

type sampledPart struct {
	node      *Node
	risk      SDKPartRisk
	flagged   map[int]bool
	areas     []float64
	coords    []float32
	seen      int
	tipIdx    int // vertex index tracked for motion smoothness / clamp-plateau checks (farthest from rest top/root)
	tipRestX  float64
	tipRestY  float64
	tipDX     []float64
	tipDY     []float64
}

func twiceArea[T float64 | float32](xy []T, ids []int) float64 {
	i, j, k := 2*ids[0], 2*ids[1], 2*ids[2]
	ax, ay := float64(xy[i]), float64(xy[i+1])
	return (float64(xy[j])-ax)*(float64(xy[k+1])-ay) - (float64(xy[k])-ax)*(float64(xy[j+1])-ay)
}

func (m *Model) AuditSDK(ctx context.Context, t Timeline) (SDKAudit, error) {
	report := SDKAudit{Model: m.Hash, Controls: m.ControlsHash, Timeline: t.Hash, Scope: "SDK 0.8.7 evaluated Part vertices plus deformation after each fixed step, including hidden parts. Local signed areas only. Excludes world transforms, occlusion, unsampled times and zero-area source triangles."}
	if len(t.Frames) == 0 || !(t.FPS >= 4 && t.FPS <= 240) {
		return report, errors.New("expected a nonempty 4-240 fps timeline")
	}
	root, err := m.Tree()
	if err != nil {
		return report, err
	}
	parts := map[uint32]*sampledPart{}
	budget := int64(50000000)
	for _, n := range root.Flatten() {
		if n.Type != "Part" {
			continue
		}
		mesh := n.Mesh
		if parts[n.ID] != nil || len(mesh.Verts)%2 != 0 || len(mesh.Triangles)%3 != 0 {
			return report, fmt.Errorf("invalid geometry on #%d", n.ID)
		}
		budget -= int64(len(t.Frames)) * int64(1+len(mesh.Verts)/2+len(mesh.Triangles)/3)
		if budget < 0 {
			return report, errors.New("SDK geometry budget exceeded, split the timeline")
		}
		p := &sampledPart{
			node:   n,
			coords: make([]float32, len(mesh.Verts)),
			tipDX:  make([]float64, 0, len(t.Frames)),
			tipDY:  make([]float64, 0, len(t.Frames)),
		}
		// Pick the lowest/distal vertex (max Y, breaking ties by farthest X from center) to track tip swing smoothly.
		if len(mesh.Verts) >= 2 {
			bestIdx := 0
			bestY := float64(mesh.Verts[1])
			for vi := 1; vi < len(mesh.Verts)/2; vi++ {
				vy := float64(mesh.Verts[2*vi+1])
				if vy > bestY {
					bestY = vy
					bestIdx = vi
				}
			}
			p.tipIdx = bestIdx
			p.tipRestX = float64(mesh.Verts[2*bestIdx])
			p.tipRestY = float64(mesh.Verts[2*bestIdx+1])
		}
		for j := 0; j < len(mesh.Triangles); j += 3 {
			ids := mesh.Triangles[j : j+3]
			for _, k := range ids {
				if k < 0 || k >= len(mesh.Verts)/2 {
					return report, fmt.Errorf("invalid index on #%d", n.ID)
				}
			}
			area := twiceArea(mesh.Verts, ids)
			if area == 0 {
				report.Degenerate++
			}
			p.areas = append(p.areas, area)
		}
		parts[n.ID] = p
	}
	report.Parts = len(parts)
	if len(parts) == 0 {
		return report, errors.New("no drawable parts")
	}
	poses, err := m.Poses(t)
	if err != nil {
		return report, err
	}
	r, err := Start(ctx, m)
	if err != nil {
		return report, err
	}
	defer r.Close()
	report.Backend = r.Backend()
	report.ProtocolVersion = r.ProtocolVersion
	report.Scope = fmt.Sprintf(
		"Native backend %s (DZI%d) evaluated Part vertices plus deformation after each fixed step, including hidden parts. Local signed areas only. Excludes world transforms, occlusion, unsampled times and zero-area source triangles.",
		r.Backend(), r.ProtocolVersion,
	)
	if !r.geometry {
		return report, errors.New("SDK mesh readback requires the DZI4 or DZI5 runtime")
	}
	for i, pose := range poses {
		if err = ctx.Err(); err != nil {
			return report, err
		}
		if _, err = r.Render(Frame{Width: 288, Height: 320, Zoom: .94, Pose: pose, Delta: 1 / t.FPS, Reset: i == 0}); err != nil {
			return report, err
		}
		if err = r.sampleGeometry(parts, &report, i+1); err != nil {
			return report, err
		}
		report.Frames++
	}
	if report.Triangles == 0 {
		return report, errors.New("no nondegenerate triangles sampled")
	}
	for _, p := range parts {
		if p.risk.Samples > 0 {
			report.Affected = append(report.Affected, p.risk)
		}
	}
	sort.Slice(report.Affected, func(i, j int) bool {
		a, b := report.Affected[i], report.Affected[j]
		if a.Worst.Ratio == b.Worst.Ratio {
			return a.Node < b.Node
		}
		return a.Worst.Ratio < b.Worst.Ratio
	})
	report.MotionFindings = auditSDKMotionTrajectories(parts, poses)
	for _, mf := range report.MotionFindings {
		if mf.Severity == "fail" {
			report.MotionFailures++
		}
	}
	report.SwapFindings = m.auditRigSwaps()
	for _, sf := range report.SwapFindings {
		if sf.Severity == "fail" {
			report.SwapFailures++
		}
	}
	return report, nil
}

func (r *Renderer) sampleGeometry(parts map[uint32]*sampledPart, report *SDKAudit, frame int) error {
	timer := time.AfterFunc(20*time.Second, r.cancel)
	defer timer.Stop()
	head := [8]uint32{uint32(r.size.X), uint32(r.size.Y), 0, 0, 0, 0, 8, 0}
	if err := binary.Write(r.in, binary.LittleEndian, head); err != nil {
		return r.fail(err)
	}
	read := func(v any) error { return binary.Read(r.out, binary.LittleEndian, v) }
	var count uint32
	if err := read(&count); err != nil {
		return r.fail(err)
	}
	if int(count) != len(parts) {
		return fmt.Errorf("SDK returned %d parts, expected %d", count, len(parts))
	}
	for range count {
		var meta [2]uint32
		if err := read(&meta); err != nil {
			return r.fail(err)
		}
		p := parts[meta[0]]
		if p == nil || p.seen == frame || int(meta[1]) != len(p.coords)/2 {
			return fmt.Errorf("SDK mesh mismatch on part #%d", meta[0])
		}
		p.seen = frame
		if err := read(p.coords); err != nil {
			return r.fail(err)
		}
		if len(p.coords) >= 2*(p.tipIdx+1) {
			p.tipDX = append(p.tipDX, float64(p.coords[2*p.tipIdx])-p.tipRestX)
			p.tipDY = append(p.tipDY, float64(p.coords[2*p.tipIdx+1])-p.tipRestY)
		}
		for j, base := range p.areas {
			if base == 0 {
				continue
			}
			ratio := twiceArea(p.coords, p.node.Mesh.Triangles[j*3:j*3+3]) / base
			if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
				return fmt.Errorf("non-finite SDK area on #%d", meta[0])
			}
			report.Triangles++
			if report.Worst == nil || ratio < report.Worst.Ratio {
				report.Worst = &PoseFinding{frame, meta[0], p.node.Name, j, ratio}
			}
			if ratio <= 1e-6 {
				report.Risks++
				risk := &p.risk
				if risk.Samples == 0 {
					risk.Node, risk.Part, risk.First = meta[0], p.node.Name, frame
					p.flagged = make(map[int]bool)
				}
				if risk.Samples == 0 || ratio < risk.Worst.Ratio {
					risk.Worst = PoseFinding{frame, meta[0], p.node.Name, j, ratio}
				}
				if risk.Last != frame {
					risk.Frames++
					risk.Last = frame
				}
				if !p.flagged[j] {
					risk.Triangles++
					p.flagged[j] = true
				}
				risk.Samples++
				if len(report.Examples) < 32 {
					report.Examples = append(report.Examples, PoseFinding{frame, meta[0], p.node.Name, j, ratio})
				}
			}
		}
	}
	return nil
}

func auditSDKMotionTrajectories(parts map[uint32]*sampledPart, poses []Pose) []SDKMotionFinding {
	n := len(poses)
	if n < 12 {
		return nil
	}
	// Determine which frames have active smooth driver input (not static holds or teleport resets).
	poseMoving := make([]bool, n)
	poseJump := make([]bool, n)
	for i := 1; i < n; i++ {
		maxDelta := 0.0
		for k, v := range poses[i] {
			prev := poses[i-1][k]
			d0 := math.Abs(float64(v[0] - prev[0]))
			d1 := math.Abs(float64(v[1] - prev[1]))
			if d0 > maxDelta {
				maxDelta = d0
			}
			if d1 > maxDelta {
				maxDelta = d1
			}
		}
		for k, prev := range poses[i-1] {
			if _, ok := poses[i][k]; !ok {
				d := math.Max(math.Abs(float64(prev[0])), math.Abs(float64(prev[1])))
				if d > maxDelta {
					maxDelta = d
				}
			}
		}
		poseMoving[i] = maxDelta > 1e-4
		poseJump[i] = maxDelta > 0.30
	}

	var findings []SDKMotionFinding
	ids := make([]uint32, 0, len(parts))
	for id := range parts {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	for _, id := range ids {
		p := parts[id]
		if len(p.tipDX) != n {
			continue
		}
		// Find peak displacement vector to define principal excursion axis.
		peakDist := 0.0
		axisX, axisY := 1.0, 0.0
		for i := 0; i < n; i++ {
			d := math.Hypot(p.tipDX[i], p.tipDY[i])
			if d > peakDist {
				peakDist = d
				if d > 1e-6 {
					axisX, axisY = p.tipDX[i]/d, p.tipDY[i]/d
				}
			}
		}
		if peakDist < 12.0 {
			continue
		}
		// Project tip displacement onto principal axis and inspect clamp plateaus.
		proj := make([]float64, n)
		peakAbs := 0.0
		for i := 0; i < n; i++ {
			proj[i] = p.tipDX[i]*axisX + p.tipDY[i]*axisY
			if math.Abs(proj[i]) > peakAbs {
				peakAbs = math.Abs(proj[i])
			}
		}
		curRun, maxRun, maxRunFrame, totalClamped := 0, 0, 0, 0
		movingFrames := 0
		for i := 2; i < n; i++ {
			if poseMoving[i] {
				movingFrames++
			}
			// True hard-clamp wall freeze: stuck within 98.5% of peak excursion with near-zero velocity (<0.015px/f)
			// (distinct from smooth sinusoidal turnarounds, which maintain curvature and move >0.05px/f).
			if poseMoving[i] && math.Abs(proj[i]) >= 0.985*peakAbs && math.Abs(proj[i]-proj[i-1]) < 0.015 {
				curRun++
				totalClamped++
				if curRun > maxRun {
					maxRun = curRun
					maxRunFrame = i + 1
				}
			} else {
				curRun = 0
			}
		}
		clampRatio := 0.0
		if movingFrames > 0 {
			clampRatio = float64(totalClamped) / float64(movingFrames)
		}
		if maxRun >= 6 || (totalClamped >= 12 && clampRatio >= 0.08) {
			findings = append(findings, SDKMotionFinding{
				Severity:      "fail",
				Code:          "FAIL_PHYSICS_CLAMP_PLATEAU",
				Node:          p.node.ID,
				Part:          p.node.Name,
				Frame:         maxRunFrame,
				Metric:        math.Round(clampRatio*1000) / 1000,
				PlateauFrames: maxRun,
				Message:       fmt.Sprintf("part %s stalls at extreme displacement (%.1fpx) for %d consecutive frames (%.1f%% of moving frames) — likely SimplePhysics hitting ±1.0 clamp wall (causes stutter)", p.node.Name, peakAbs, maxRun, clampRatio*100),
			})
		}

		// Second-difference acceleration spike detector (excluding intentional timeline jumps).
		accels := make([]float64, 0, n)
		maxAcc, maxAccFrame := 0.0, 0
		for i := 3; i < n; i++ {
			if poseJump[i] || poseJump[i-1] || poseJump[i-2] {
				continue
			}
			ax := p.tipDX[i] - 2*p.tipDX[i-1] + p.tipDX[i-2]
			ay := p.tipDY[i] - 2*p.tipDY[i-1] + p.tipDY[i-2]
			a := math.Hypot(ax, ay)
			accels = append(accels, a)
			if a > maxAcc {
				maxAcc = a
				maxAccFrame = i + 1
			}
		}
		if len(accels) >= 10 {
			slices.Sort(accels)
			p90 := accels[(len(accels)*9)/10]
			if p90 > 0.05 && maxAcc >= 4.5 {
				ratio := maxAcc / p90
				if maxAcc >= 9.0 && ratio >= 15.0 {
					findings = append(findings, SDKMotionFinding{
						Severity: "fail",
						Code:     "FAIL_MOTION_JERK_SPIKE",
						Node:     p.node.ID,
						Part:     p.node.Name,
						Frame:    maxAccFrame,
						Metric:   math.Round(ratio*100) / 100,
						Message:  fmt.Sprintf("part %s has severe motion snap/jerk at frame %d: accel %.2fpx/f^2 is %.1fx p90 %.2f", p.node.Name, maxAccFrame, maxAcc, ratio, p90),
					})
				} else if ratio >= 9.5 {
					findings = append(findings, SDKMotionFinding{
						Severity: "warn",
						Code:     "WARN_MOTION_JERK_SPIKE",
						Node:     p.node.ID,
						Part:     p.node.Name,
						Frame:    maxAccFrame,
						Metric:   math.Round(ratio*100) / 100,
						Message:  fmt.Sprintf("part %s has noticeable motion jerk at frame %d: accel %.2fpx/f^2 is %.1fx p90 %.2f", p.node.Name, maxAccFrame, maxAcc, ratio, p90),
					})
				}
			}
		}
	}

	// Check B: Back-hair inter-layer sliding shear (`rear-outer-{side}` detaching from `rear-{side}` like cardboard sheets!)
	byName := map[string]*sampledPart{}
	for _, p := range parts {
		if p != nil && p.node != nil {
			byName[strings.ToLower(p.node.Name)] = p
		}
	}
	for _, side := range []string{"left", "right"} {
		outer := byName["rear-outer-"+side]
		main := byName["rear-"+side]
		if outer == nil || main == nil || len(outer.tipDX) != n || len(main.tipDX) != n {
			continue
		}
		maxShear, shearFrame := 0.0, 0
		for i := 0; i < n; i++ {
			sh := math.Hypot(outer.tipDX[i]-main.tipDX[i], outer.tipDY[i]-main.tipDY[i])
			if sh > maxShear {
				maxShear = sh
				shearFrame = i + 1
			}
		}
		// Model space is 2x art space (so 36 model units = 18px art shear!)
		if maxShear > 36.0 {
			findings = append(findings, SDKMotionFinding{
				Severity: "fail",
				Code:     "FAIL_HAIR_LAYER_SHEAR",
				Node:     outer.node.ID,
				Part:     outer.node.Name,
				Frame:    shearFrame,
				Metric:   math.Round(maxShear*0.5*10) / 10,
				Message:  fmt.Sprintf("hair layer %s shears %.1fpx away from %s at frame %d (>18px) — causes visible cardboard-sheet layering during motion", outer.node.Name, maxShear*0.5, main.node.Name, shearFrame),
			})
		}
	}
	return findings
}

func evalScalarBinding1D(axes []float32, vals []float64, u float64) float64 {
	if len(vals) == 0 {
		return 1.0
	}
	if len(vals) == 1 || len(axes) != len(vals) {
		return vals[0]
	}
	if u <= float64(axes[0]) {
		return vals[0]
	}
	if u >= float64(axes[len(axes)-1]) {
		return vals[len(vals)-1]
	}
	for i := 0; i < len(axes)-1; i++ {
		a0, a1 := float64(axes[i]), float64(axes[i+1])
		if u >= a0 && u <= a1 {
			if a1 <= a0 {
				return vals[i]
			}
			t := (u - a0) / (a1 - a0)
			return vals[i]*(1-t) + vals[i+1]*t
		}
	}
	return vals[len(vals)-1]
}

func partSide(name string) string {
	low := strings.ToLower(name)
	hasL := strings.Contains(low, "left") || strings.HasSuffix(low, "_l") || strings.Contains(low, "-l-")
	hasR := strings.Contains(low, "right") || strings.HasSuffix(low, "_r") || strings.Contains(low, "-r-")
	if hasL && !hasR {
		return "left"
	}
	if hasR && !hasL {
		return "right"
	}
	return ""
}

func isLimbSwapPart(name string) bool {
	low := strings.ToLower(name)
	if strings.Contains(low, "upper-arm") || strings.Contains(low, "upper_arm") || strings.Contains(low, "bridge") {
		return false
	}
	return strings.Contains(low, "forearm") || strings.Contains(low, "arm-") || strings.Contains(low, "sleeve-")
}

func isSiblingSleeveOrArm(name string) bool {
	low := strings.ToLower(name)
	if strings.Contains(low, "upper-arm") || strings.Contains(low, "upper_arm") || strings.Contains(low, "bridge") ||
		strings.Contains(low, "cape") || strings.Contains(low, "shoulder") || strings.Contains(low, "bodice") ||
		strings.Contains(low, "hair") || strings.Contains(low, "skirt") {
		return false
	}
	return strings.Contains(low, "sleeve") || strings.Contains(low, "cuff") || strings.Contains(low, "forearm") ||
		strings.HasSuffix(low, "-arm") || strings.HasSuffix(low, "_arm")
}

func (m *Model) auditRigSwaps() []SDKSwapFinding {
	end, err := sections(m.data)
	if err != nil {
		return nil
	}
	type rawNode struct {
		ID        uint32 `json:"uuid"`
		Name      string `json:"name"`
		Type      string `json:"type"`
		Transform struct {
			Trans [3]float64 `json:"trans"`
		} `json:"transform"`
		Mesh struct {
			Verts []float64 `json:"verts"`
		} `json:"mesh"`
		Children []*rawNode `json:"children"`
	}
	var doc struct {
		Nodes *rawNode     `json:"nodes"`
		Param []clothParam `json:"param"`
	}
	if err := json.Unmarshal(m.data[12:end], &doc); err != nil || doc.Nodes == nil {
		return nil
	}

	// Extra node metadata for structural rig checks (zsort, parent ID, node type)
	type nodeMeta struct {
		id       uint32
		parentID uint32
		name     string
		typ      string
		zsort    float64
	}
	// Re-decode lightweight tree with zsort so we can check front-hair z-occlusion & sleeve joint splitting!
	type zNode struct {
		ID       uint32   `json:"uuid"`
		Name     string   `json:"name"`
		Type     string   `json:"type"`
		ZSort    float64  `json:"zsort"`
		Param    uint32   `json:"param"`
		Children []*zNode `json:"children"`
	}
	var zDoc struct {
		Nodes *zNode `json:"nodes"`
	}
	_ = json.Unmarshal(m.data[12:end], &zDoc)
	metas := map[uint32]nodeMeta{}
	physicsParams := map[uint32]bool{}
	var walkZ func(n *zNode, pid uint32, parentZ float64)
	walkZ = func(n *zNode, pid uint32, parentZ float64) {
		if n == nil {
			return
		}
		if n.Type == "SimplePhysics" && n.Param != 0 {
			physicsParams[n.Param] = true
		}
		effZ := parentZ + n.ZSort
		metas[n.ID] = nodeMeta{id: n.ID, parentID: pid, name: n.Name, typ: n.Type, zsort: effZ}
		for _, ch := range n.Children {
			walkZ(ch, n.ID, effZ)
		}
	}
	walkZ(zDoc.Nodes, 0, 0)

	type partBox struct {
		id         uint32
		name       string
		minX, maxX float64
		minY, maxY float64
		cx, cy     float64
		valid      bool
	}
	boxes := map[uint32]partBox{}
	nodePos := map[uint32][2]float64{}
	bareSkinVerts := map[uint32][][2]float64{}
	upperArmVerts := map[uint32][][2]float64{}
	var walk func(n *rawNode, ox, oy float64)
	walk = func(n *rawNode, ox, oy float64) {
		wx := ox + n.Transform.Trans[0]
		wy := oy + n.Transform.Trans[1]
		nodePos[n.ID] = [2]float64{wx, wy}
		if n.Type == "Part" && len(n.Mesh.Verts) >= 6 {
			minX, minY := math.MaxFloat64, math.MaxFloat64
			maxX, maxY := -math.MaxFloat64, -math.MaxFloat64
			low := strings.ToLower(n.Name)
			isBareSkin := strings.Contains(low, "chest-skin") || strings.Contains(low, "shoulder-skin") || strings.Contains(low, "collarbone-skin")
			isUpperArm := strings.Contains(low, "upper-arm") || strings.Contains(low, "upper_arm")
			var verts [][2]float64
			if isBareSkin || isUpperArm {
				verts = make([][2]float64, 0, len(n.Mesh.Verts)/2)
			}
			for i := 0; i+1 < len(n.Mesh.Verts); i += 2 {
				x, y := wx+n.Mesh.Verts[i], wy+n.Mesh.Verts[i+1]
				if isBareSkin || isUpperArm {
					verts = append(verts, [2]float64{x, y})
				}
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
			if isBareSkin {
				bareSkinVerts[n.ID] = verts
			}
			if isUpperArm {
				upperArmVerts[n.ID] = verts
			}
			boxes[n.ID] = partBox{
				id: n.ID, name: n.Name,
				minX: minX, maxX: maxX, minY: minY, maxY: maxY,
				cx: 0.5 * (minX + maxX), cy: 0.5 * (minY + maxY),
				valid: true,
			}
		}
		for _, ch := range n.Children {
			if ch != nil {
				walk(ch, wx, wy)
			}
		}
	}
	walk(doc.Nodes, 0, 0)

	// Extract opacity curves and rest-state zSort offsets per parameter
	type opCurve struct {
		axes []float32
		vals []float64
		defU float64
		actU float64
	}
	// Track which parts are hidden at default across ANY parameter (i.e. alternate variant parts)
	defaultHidden := map[uint32]bool{}
	paramCurves := map[string]map[uint32]opCurve{}
	restZSortOffset := map[uint32]float64{}

	for _, p := range doc.Param {
		if len(p.Axes) == 0 || len(p.Axes[0]) < 2 {
			continue
		}
		axes0 := p.Axes[0]
		span := float64(p.Max[0] - p.Min[0])
		defU := 0.0
		if span > 1e-6 {
			defU = (float64(p.Defaults[0]) - float64(p.Min[0])) / span
		}
		actU := 1.0
		if defU > 0.5 {
			actU = 0.0
		}
		for _, b := range p.Bindings {
			if b.Kind != "opacity" && b.Kind != "zSort" {
				continue
			}
			var grid [][]float64
			if err := json.Unmarshal(b.Values, &grid); err != nil || len(grid) != len(axes0) {
				continue
			}
			vals := make([]float64, len(axes0))
			for i := range axes0 {
				if len(grid[i]) > 0 {
					vals[i] = grid[i][0]
				}
			}
			if b.Kind == "zSort" {
				restZSortOffset[b.Node] += evalScalarBinding1D(axes0, vals, defU)
				continue
			}
			if paramCurves[p.Name] == nil {
				paramCurves[p.Name] = map[uint32]opCurve{}
			}
			c := opCurve{axes: axes0, vals: vals, defU: defU, actU: actU}
			paramCurves[p.Name][b.Node] = c
			if evalScalarBinding1D(axes0, vals, defU) <= 0.05 {
				defaultHidden[b.Node] = true
			}
		}
	}
	effRestZ := func(id uint32) float64 {
		z := metas[id].zsort
		seen := 0
		for cur := id; cur != 0 && seen < 64; seen++ {
			z += restZSortOffset[cur]
			cur = metas[cur].parentID
		}
		return z
	}

	var findings []SDKSwapFinding
	pNames := make([]string, 0, len(paramCurves))
	for k := range paramCurves {
		pNames = append(pNames, k)
	}
	slices.Sort(pNames)

	for _, pname := range pNames {
		curves := paramCurves[pname]
		var incoming []uint32
		var outgoing []uint32
		for nid, c := range curves {
			opDef := evalScalarBinding1D(c.axes, c.vals, c.defU)
			opAct := evalScalarBinding1D(c.axes, c.vals, c.actU)
			if opDef <= 0.05 && opAct >= 0.85 {
				incoming = append(incoming, nid)
			} else if opDef >= 0.85 && opAct <= 0.05 {
				outgoing = append(outgoing, nid)
			}
		}
		slices.Sort(incoming)
		slices.Sort(outgoing)

		// Check 1: Does an activated limb/forearm swap collide with an unhidden default sleeve/arm on the same side?
		for _, inID := range incoming {
			inBox, ok := boxes[inID]
			if !ok || !isLimbSwapPart(inBox.name) {
				continue
			}
			side := partSide(inBox.name)
			if side == "" {
				continue
			}
			for bID, bBox := range boxes {
				if bID == inID || defaultHidden[bID] {
					continue
				}
				if partSide(bBox.name) != side || !isSiblingSleeveOrArm(bBox.name) {
					continue
				}
				opAtActive := 1.0
				if c, has := curves[bID]; has {
					opAtActive = evalScalarBinding1D(c.axes, c.vals, c.actU)
				}
				if opAtActive > 0.20 {
					// Check bbox proximity (overlap or sibling extending into lower arm zone)
					xOverlap := math.Min(inBox.maxX, bBox.maxX) - math.Max(inBox.minX, bBox.minX)
					yOverlap := math.Min(inBox.maxY, bBox.maxY) - math.Max(inBox.minY, bBox.minY)
					if xOverlap > -40 && yOverlap > -40 {
						findings = append(findings, SDKSwapFinding{
							Severity:  "fail",
							Code:      "FAIL_UNHIDDEN_SIBLING_LIMB",
							Parameter: pname,
							Part:      inBox.name,
							Conflict:  bBox.name,
							Metric:    math.Round(opAtActive*1000) / 1000,
							Message:   fmt.Sprintf("activating %s reveals %s while sibling %s remains opaque (opacity=%.2f) — causes double-limb/sleeve clipping", pname, inBox.name, bBox.name, opAtActive),
						})
					}
				}
			}
		}

		// Check 2: Wide dual-limb crossfade ghosting across large centroid displacement!
		for _, inID := range incoming {
			inBox, ok1 := boxes[inID]
			if !ok1 || !isLimbSwapPart(inBox.name) {
				continue
			}
			cIn := curves[inID]
			for _, outID := range outgoing {
				outBox, ok2 := boxes[outID]
				if !ok2 || partSide(outBox.name) != partSide(inBox.name) {
					continue
				}
				dist := math.Hypot(inBox.cx-outBox.cx, inBox.cy-outBox.cy)
				if dist < 45.0 {
					continue
				}
				cOut := curves[outID]
				bothVis := 0
				const steps = 100
				for s := 0; s <= steps; s++ {
					u := float64(s) / float64(steps)
					if evalScalarBinding1D(cIn.axes, cIn.vals, u) > 0.15 && evalScalarBinding1D(cOut.axes, cOut.vals, u) > 0.15 {
						bothVis++
					}
				}
				overlapFrac := float64(bothVis) / float64(steps)
				if overlapFrac > 0.22 {
					findings = append(findings, SDKSwapFinding{
						Severity:  "fail",
						Code:      "FAIL_WIDE_GHOST_CROSSFADE",
						Parameter: pname,
						Part:      inBox.name,
						Conflict:  outBox.name,
						Metric:    math.Round(overlapFrac*1000) / 1000,
						Message:   fmt.Sprintf("%s crossfades %s <-> %s (centroid shift %.0fpx) over %.0f%% of parameter range (>22%%) — produces translucent X-limb ghosting", pname, outBox.name, inBox.name, dist, overlapFrac*100),
					})
				}
			}
		}
	}

	// Check 3: Hairpin/pocketknife elbow rotation (`|transform.r.z| > 140 deg` = 2.443 rad on any Elbow/Knee joint!)
	for _, p := range doc.Param {
		for _, b := range p.Bindings {
			if b.Kind != "transform.r.z" {
				continue
			}
			nm, ok := metas[b.Node]
			if !ok {
				continue
			}
			low := strings.ToLower(nm.name)
			if !strings.Contains(low, "elbow") && !strings.Contains(low, "knee") {
				continue
			}
			var grid [][]float64
			if err := json.Unmarshal(b.Values, &grid); err != nil {
				continue
			}
			maxAbsDeg := 0.0
			for _, row := range grid {
				for _, v := range row {
					deg := math.Abs(v) * 180.0 / math.Pi
					if deg > maxAbsDeg {
						maxAbsDeg = deg
					}
				}
			}
			if maxAbsDeg > 140.0 {
				findings = append(findings, SDKSwapFinding{
					Severity:  "fail",
					Code:      "FAIL_HAIRPIN_ELBOW_OVERLAP",
					Parameter: p.Name,
					Part:      nm.name,
					Metric:    math.Round(maxAbsDeg*10) / 10,
					Message:   fmt.Sprintf("%s bends joint %s by %.1f deg (>140 deg) — causes unnatural pocketknife forearm-over-upper-arm overlap (lift shoulder + keep elbow <=135 deg)", p.Name, nm.name, maxAbsDeg),
				})
			}
		}
	}

	// Check 3b: Excessive shoulder-root translation on arm-local parameters (`ArmRoot*` `transform.t.x`/`t.y` > 24 model units = 12px art)
	// prevents dislocated square shoulder humps when raising arms (whole-body torso sway/squat naturally moves shoulders with torso).
	for _, p := range doc.Param {
		pl := strings.ToLower(p.Name)
		isArmLocal := strings.Contains(pl, "arm") || strings.Contains(pl, "shoulder") ||
			strings.Contains(p.Name, "臂") || strings.Contains(p.Name, "手") ||
			strings.Contains(p.Name, "肩") || strings.Contains(p.Name, "麦")
		if !isArmLocal {
			continue
		}
		for _, b := range p.Bindings {
			if b.Kind != "transform.t.x" && b.Kind != "transform.t.y" {
				continue
			}
			nm, ok := metas[b.Node]
			if !ok {
				continue
			}
			if !strings.Contains(strings.ToLower(nm.name), "armroot") {
				continue
			}
			var grid [][]float64
			if err := json.Unmarshal(b.Values, &grid); err != nil {
				continue
			}
			maxAbs := 0.0
			for _, row := range grid {
				for _, v := range row {
					if a := math.Abs(v); a > maxAbs {
						maxAbs = a
					}
				}
			}
			if maxAbs > 24.0 {
				findings = append(findings, SDKSwapFinding{
					Severity:  "fail",
					Code:      "FAIL_SHOULDER_DETACH_SHIFT",
					Parameter: p.Name,
					Part:      nm.name,
					Metric:    math.Round(maxAbs*0.5*10) / 10,
					Message:   fmt.Sprintf("%s shifts shoulder %s %s by %.1fpx (>12px) — causes dislocated square shoulder hump", p.Name, nm.name, b.Kind, maxAbs*0.5),
				})
			}
		}
	}

	// Check 4: Rigid joint split on continuous sleeves (`upper-sleeve` and `lower-sleeve` on different parent joints!)
	// AND cuff-reverse parent mismatch (`cuff-reverse` mounted on a different joint than its paired `sleeve`!).
	sleevesBySide := map[string][]nodeMeta{}
	cuffsBySide := map[string][]nodeMeta{}
	armsBySide := map[string][]nodeMeta{}
	handSwapsBySide := map[string][]nodeMeta{}
	var frontHair []nodeMeta
	var longLocks []nodeMeta
	var props []nodeMeta
	for _, nm := range metas {
		if nm.typ != "Part" {
			continue
		}
		low := strings.ToLower(nm.name)
		sd := partSide(nm.name)
		if strings.Contains(low, "sleeve") && sd != "" {
			sleevesBySide[sd] = append(sleevesBySide[sd], nm)
		}
		if strings.Contains(low, "cuff-reverse") && sd != "" {
			cuffsBySide[sd] = append(cuffsBySide[sd], nm)
		}
		if (strings.Contains(low, "arm-shaft") || strings.Contains(low, "arm-front") || strings.Contains(low, "forearm")) && sd != "" {
			armsBySide[sd] = append(armsBySide[sd], nm)
		}
		if (strings.Contains(low, "hand-mic") || strings.Contains(low, "hand-wave-up")) && sd != "" {
			handSwapsBySide[sd] = append(handSwapsBySide[sd], nm)
		}
		if strings.Contains(low, "long-lock") || strings.Contains(low, "temple") || strings.Contains(low, "fringe") {
			frontHair = append(frontHair, nm)
		}
		if strings.Contains(low, "long-lock") {
			longLocks = append(longLocks, nm)
		}
		if strings.Contains(low, "mic") || strings.Contains(low, "prop") {
			props = append(props, nm)
		}
	}
	for _, sd := range []string{"left", "right"} {
		slvs := sleevesBySide[sd]
		if len(slvs) >= 2 {
			p0 := slvs[0].parentID
			for _, s := range slvs[1:] {
				if s.parentID != p0 {
					findings = append(findings, SDKSwapFinding{
						Severity: "fail",
						Code:     "FAIL_SLEEVE_JOINT_SPLIT",
						Part:     s.name,
						Conflict: slvs[0].name,
						Message:  fmt.Sprintf("continuous %s sleeve is split across different rigid joints (%s on #%d vs %s on #%d) — creates artificial mechanical elbow joint in fabric", sd, slvs[0].name, p0, s.name, s.parentID),
					})
				}
			}
		}
		for _, cf := range cuffsBySide[sd] {
			for _, sl := range slvs {
				if cf.parentID != sl.parentID {
					findings = append(findings, SDKSwapFinding{
						Severity: "fail",
						Code:     "FAIL_CUFF_PARENT_MISMATCH",
						Part:     cf.name,
						Conflict: sl.name,
						Message:  fmt.Sprintf("cuff %s (parent #%d) does not share parent joint with sleeve %s (parent #%d) — risks sleeve/cuff split", cf.name, cf.parentID, sl.name, sl.parentID),
					})
				}
			}
		}
		// Check 4b: On sleeved models, swapped hand (`*-hand-mic` / `*-hand-wave-up`) must NOT render IN FRONT OF front sleeve bell cuff!
		// (Skip upper-shoulder depth-split segments like `*-sleeve-shoulder` that intentionally stay behind front hair at the shoulder.)
		for _, hs := range handSwapsBySide[sd] {
			for _, sl := range slvs {
				if strings.Contains(strings.ToLower(sl.name), "shoulder") {
					continue
				}
				if hs.zsort < sl.zsort {
					findings = append(findings, SDKSwapFinding{
						Severity: "fail",
						Code:     "FAIL_CUFF_BEHIND_HAND_SWAP",
						Part:     hs.name,
						Conflict: sl.name,
						Metric:   math.Round((sl.zsort-hs.zsort)*100) / 100,
						Message:  fmt.Sprintf("swapped hand %s (zsort=%.2f) renders ON TOP OF front sleeve cuff %s (zsort=%.2f) — wrist will paste over ruffled cuff instead of emerging inside it", hs.name, hs.zsort, sl.name, sl.zsort),
					})
				}
			}
		}
	}

	// Check 5: Held prop / microphone AND its carrying limb occluded by front hair locks (`zsort` more negative renders IN FRONT!)
	for _, pr := range props {
		prSide := partSide(pr.name)
		for _, fh := range frontHair {
			if fh.zsort < pr.zsort {
				if partSide(fh.name) == "" || prSide == "" || partSide(fh.name) == prSide {
					findings = append(findings, SDKSwapFinding{
						Severity: "fail",
						Code:     "FAIL_PROP_OCCLUDED_BY_HAIR",
						Part:     pr.name,
						Conflict: fh.name,
						Metric:   math.Round((pr.zsort-fh.zsort)*100) / 100,
						Message:  fmt.Sprintf("held prop %s (zsort=%.2f) renders BEHIND front hair %s (zsort=%.2f) — hair will clip across microphone/hand", pr.name, pr.zsort, fh.name, fh.zsort),
					})
					break
				}
			}
		}
		// Check paired carrying sleeve/forearm against same-side long-lock!
		// Passes if ANY foreground carrying limb on that side renders IN FRONT OF same-side long-lock (e.g. ball-right-sleeve or spring-right-arm-front).
		if prSide != "" {
			carrying := append([]nodeMeta{}, sleevesBySide[prSide]...)
			carrying = append(carrying, armsBySide[prSide]...)
			if len(carrying) > 0 {
				for _, ll := range longLocks {
					if partSide(ll.name) != prSide {
						continue
					}
					hasFront := false
					bestLimb := carrying[0]
					for _, limb := range carrying {
						if limb.zsort < ll.zsort {
							hasFront = true
							break
						}
						if limb.zsort < bestLimb.zsort {
							bestLimb = limb
						}
					}
					if !hasFront {
						findings = append(findings, SDKSwapFinding{
							Severity: "fail",
							Code:     "FAIL_LIMB_OCCLUDED_BY_HAIR",
							Part:     bestLimb.name,
							Conflict: ll.name,
							Metric:   math.Round((bestLimb.zsort-ll.zsort)*100) / 100,
							Message:  fmt.Sprintf("mic-carrying limb %s (zsort=%.2f) renders BEHIND front hair lock %s (zsort=%.2f) — hair lock slices across raised wrist/sleeve", bestLimb.name, bestLimb.zsort, ll.name, ll.zsort),
						})
						break
					}
				}
			}
		}
	}

	// Check 6: HeadYaw ear 3D foreshortening check (far ear must compress horizontally >= 18% of width on full turn, not stay rigid!)
	for _, p := range doc.Param {
		if !strings.Contains(p.Name, "头部左右") && !strings.Contains(strings.ToLower(p.Name), "headyaw") {
			continue
		}
		for _, b := range p.Bindings {
			if b.Kind != "deform" {
				continue
			}
			nm, ok := metas[b.Node]
			if !ok || !strings.HasPrefix(strings.ToLower(nm.name), "ear") {
				continue
			}
			box, ok := boxes[b.Node]
			if !ok || !box.valid || box.maxX-box.minX < 4.0 {
				continue
			}
			var grid [][][][2]float64
			if err := json.Unmarshal(b.Values, &grid); err != nil || len(grid) < 2 {
				continue
			}
			restW := box.maxX - box.minX
			maxComp := 0.0
			for _, kIdx := range []int{0, len(grid) - 1} {
				if len(grid[kIdx]) == 0 || len(grid[kIdx][0]) == 0 {
					continue
				}
				minDX, maxDX := math.MaxFloat64, -math.MaxFloat64
				for _, pt := range grid[kIdx][0] {
					if pt[0] < minDX {
						minDX = pt[0]
					}
					if pt[0] > maxDX {
						maxDX = pt[0]
					}
				}
				if span := maxDX - minDX; span > maxComp {
					maxComp = span
				}
			}
			if maxComp < restW*0.18 {
				findings = append(findings, SDKSwapFinding{
					Severity:  "fail",
					Code:      "FAIL_EAR_YAW_NO_FORESHORTEN",
					Parameter: p.Name,
					Part:      nm.name,
					Metric:    math.Round((maxComp/restW)*1000) / 1000,
					Message:   fmt.Sprintf("ear %s lacks 3D perspective foreshortening under %s (dx span %.1f%% of width < 18%%) — looks flat/rigid during head turns", nm.name, p.Name, (maxComp/restW)*100),
				})
			}
		}
	}

	// Check 7: Rest-state front sleeve must NOT occlude same-side front hair long-locks!
	// Respects Tier-1 animatable `zSort` bindings (`offsetSort` evaluated at parameter default):
	// a sleeve that dynamically jumps in front of hair only during singing (`ArmPoseR = 1`) passes cleanly.
	for _, sd := range []string{"left", "right"} {
		for _, sl := range sleevesBySide[sd] {
			if defaultHidden[sl.id] {
				continue
			}
			low := strings.ToLower(sl.name)
			if strings.Contains(low, "back") || strings.Contains(low, "rear") || strings.Contains(low, "reverse") || strings.Contains(low, "lining") || strings.Contains(low, "under") {
				continue
			}
			slRestZ := effRestZ(sl.id)
			for _, ll := range longLocks {
				if partSide(ll.name) != sd || defaultHidden[ll.id] {
					continue
				}
				llRestZ := effRestZ(ll.id)
				if slRestZ < llRestZ {
					findings = append(findings, SDKSwapFinding{
						Severity: "fail",
						Code:     "FAIL_REST_SLEEVE_OCCLUDES_HAIR",
						Part:     sl.name,
						Conflict: ll.name,
						Metric:   math.Round((llRestZ-slRestZ)*100) / 100,
						Message:  fmt.Sprintf("front sleeve %s (rest zsort=%.2f) renders ON TOP OF front hair lock %s (rest zsort=%.2f) at rest — use Tier-1 animatable zSort (Nearest) so hair stays in front at rest and sleeve jumps forward only when holding a prop", sl.name, slRestZ, ll.name, llRestZ),
					})
					break
				}
			}
		}
	}

	// Check 8: Solid head-clipped hairpins (`pin-*` excluding dangling ribbons/tassels) must NOT slide on physics
	// (`FAIL_HAIRPIN_PHYSICS_SLIDE`) and must stay locked to temple/crown under `HeadYaw` (`FAIL_HAIRPIN_YAW_LAG`).
	isSolidHairpin := func(name string) bool {
		low := strings.ToLower(name)
		if !(strings.HasPrefix(low, "pin-") || strings.Contains(low, "hairpin") || strings.Contains(low, "hair-clip") || strings.Contains(low, "barrette")) {
			return false
		}
		for _, dangle := range []string{"ribbon", "tassel", "string", "chain", "bead", "drop", "tail", "stream"} {
			if strings.Contains(low, dangle) {
				return false
			}
		}
		return true
	}
	for _, p := range doc.Param {
		if physicsParams[p.ID] {
			for _, b := range p.Bindings {
				if b.Kind != "deform" {
					continue
				}
				nm, ok := metas[b.Node]
				if !ok || !isSolidHairpin(nm.name) {
					continue
				}
				var grid [][][][2]float64
				if err := json.Unmarshal(b.Values, &grid); err != nil {
					continue
				}
				maxDisp := 0.0
				for _, row := range grid {
					for _, col := range row {
						for _, pt := range col {
							if d := math.Hypot(pt[0], pt[1]); d > maxDisp {
								maxDisp = d
							}
						}
					}
				}
				if maxDisp > 1.0 {
					findings = append(findings, SDKSwapFinding{
						Severity:  "fail",
						Code:      "FAIL_HAIRPIN_PHYSICS_SLIDE",
						Parameter: p.Name,
						Part:      nm.name,
						Metric:    math.Round(maxDisp*0.5*10) / 10,
						Message:   fmt.Sprintf("solid hairpin %s slides %.1fpx under physics parameter %s (>0.5px) — pin clip base rigidly to scalp and animate only dangling ribbons/tassels", nm.name, maxDisp*0.5, p.Name),
					})
				}
			}
		}
		if strings.Contains(p.Name, "头部左右") || strings.Contains(strings.ToLower(p.Name), "headyaw") {
			meanDX := map[uint32][2]float64{}
			for _, b := range p.Bindings {
				if b.Kind != "deform" {
					continue
				}
				var grid [][][][2]float64
				if err := json.Unmarshal(b.Values, &grid); err != nil || len(grid) < 2 {
					continue
				}
				var endMeans [2]float64
				valid := true
				for ei, kIdx := range []int{0, len(grid) - 1} {
					if len(grid[kIdx]) == 0 || len(grid[kIdx][0]) == 0 {
						valid = false
						break
					}
					sumX := 0.0
					for _, pt := range grid[kIdx][0] {
						sumX += pt[0]
					}
					endMeans[ei] = sumX / float64(len(grid[kIdx][0]))
				}
				if valid {
					meanDX[b.Node] = endMeans
				}
			}
			for pinID, pinEnds := range meanDX {
				pinMeta, ok := metas[pinID]
				if !ok || !isSolidHairpin(pinMeta.name) {
					continue
				}
				pinBox := boxes[pinID]
				// Find nearest temple anchor (or crown fallback)
				var refID uint32
				bestDist := math.MaxFloat64
				for candID := range meanDX {
					cm := metas[candID]
					low := strings.ToLower(cm.name)
					if !strings.Contains(low, "temple") {
						continue
					}
					if cb, has := boxes[candID]; has && pinBox.valid {
						if d := math.Hypot(cb.cx-pinBox.cx, cb.cy-pinBox.cy); d < bestDist {
							bestDist = d
							refID = candID
						}
					} else if refID == 0 {
						refID = candID
					}
				}
				if refID == 0 {
					for candID := range meanDX {
						if strings.Contains(strings.ToLower(metas[candID].name), "crown") {
							refID = candID
							break
						}
					}
				}
				if refID == 0 {
					continue
				}
				refEnds := meanDX[refID]
				maxLag := math.Max(math.Abs(pinEnds[0]-refEnds[0]), math.Abs(pinEnds[1]-refEnds[1]))
				if maxLag > 20.0 {
					findings = append(findings, SDKSwapFinding{
						Severity:  "fail",
						Code:      "FAIL_HAIRPIN_YAW_LAG",
						Parameter: p.Name,
						Part:      pinMeta.name,
						Conflict:  metas[refID].name,
						Metric:    math.Round(maxLag*0.5*10) / 10,
						Message:   fmt.Sprintf("hairpin %s drifts %.1fpx relative to hair anchor %s under %s (>10px) — anchor hairpin HeadYaw pivot directly to exact clip point on temple/crown", pinMeta.name, maxLag*0.5, metas[refID].name, p.Name),
					})
				}
			}
		}
	}

	// Check 9 & 10: Arm-local multiplicative scale shrink (`FAIL_LIMB_SCALE_SHRINK`) and bare-shoulder clavicle mismatch (`FAIL_SHOULDER_CLAVICLE_MISMATCH`),
	// extended in v0.4.27 to ALSO audit torso-global parameters (`Breath`/`BodyYaw`/`Chest`/`HipSway`/`BodyY`) for bare-shoulder drift!
	for _, p := range doc.Param {
		pl := strings.ToLower(p.Name)
		isArmLocal := strings.Contains(pl, "arm") || strings.Contains(pl, "shoulder") ||
			strings.Contains(p.Name, "臂") || strings.Contains(p.Name, "手") ||
			strings.Contains(p.Name, "肩") || strings.Contains(p.Name, "麦")
		isTorsoGlobal := strings.Contains(pl, "breath") || strings.Contains(pl, "bodyyaw") ||
			strings.Contains(pl, "chest") || strings.Contains(pl, "hipsway") || strings.Contains(pl, "bodyy") ||
			strings.Contains(p.Name, "呼吸") || strings.Contains(p.Name, "身体左右") ||
			strings.Contains(p.Name, "胸廓") || strings.Contains(p.Name, "重心") || strings.Contains(p.Name, "起伏")
		if !isArmLocal && !isTorsoGlobal {
			continue
		}
		// Check 9: Cumulative scale product along ArmRoot * Elbow * Wrist per side
		type scaleTrack struct {
			sx []float64
			sy []float64
		}
		sideJointScales := map[string]map[uint32]*scaleTrack{}
		nKeys := 0
		if len(p.Axes) > 0 {
			nKeys = len(p.Axes[0])
		}
		// Check 10 data: ArmRoot tx/ty curves + bare chest-skin deform grids
		type rootShift struct {
			tx []float64
			ty []float64
		}
		armShifts := map[uint32]*rootShift{}
		skinDeforms := map[uint32][][][][2]float64{}

		for _, b := range p.Bindings {
			nm, ok := metas[b.Node]
			if !ok {
				continue
			}
			low := strings.ToLower(nm.name)
			if b.Kind == "transform.s.x" || b.Kind == "transform.s.y" {
				if strings.Contains(low, "armroot") || strings.Contains(low, "elbow") || strings.Contains(low, "wrist") {
					sd := partSide(nm.name)
					if sd != "" {
						var grid [][]float64
						if err := json.Unmarshal(b.Values, &grid); err == nil && len(grid) > 0 {
							if len(grid) > nKeys {
								nKeys = len(grid)
							}
							if sideJointScales[sd] == nil {
								sideJointScales[sd] = map[uint32]*scaleTrack{}
							}
							st := sideJointScales[sd][b.Node]
							if st == nil {
								st = &scaleTrack{}
								sideJointScales[sd][b.Node] = st
							}
							vals := make([]float64, len(grid))
							for i := range grid {
								if len(grid[i]) > 0 {
									vals[i] = grid[i][0]
								} else {
									vals[i] = 1.0
								}
							}
							if b.Kind == "transform.s.x" {
								st.sx = vals
							} else {
								st.sy = vals
							}
						}
					}
				}
			} else if (b.Kind == "transform.t.x" || b.Kind == "transform.t.y") && strings.Contains(low, "armroot") {
				var grid [][]float64
				if err := json.Unmarshal(b.Values, &grid); err == nil && len(grid) > 0 {
					rs := armShifts[b.Node]
					if rs == nil {
						rs = &rootShift{}
						armShifts[b.Node] = rs
					}
					vals := make([]float64, len(grid))
					for i := range grid {
						if len(grid[i]) > 0 {
							vals[i] = grid[i][0]
						}
					}
					if b.Kind == "transform.t.x" {
						rs.tx = vals
					} else {
						rs.ty = vals
					}
				}
			} else if b.Kind == "deform" {
				if _, isBare := bareSkinVerts[b.Node]; isBare {
					var grid [][][][2]float64
					if err := json.Unmarshal(b.Values, &grid); err == nil && len(grid) > 0 {
						skinDeforms[b.Node] = grid
					}
				}
			}
		}

		if isArmLocal {
			for _, sd := range []string{"left", "right"} {
				jmap := sideJointScales[sd]
				if len(jmap) == 0 || nKeys == 0 {
					continue
				}
				minProd := 1.0
				for k := 0; k < nKeys; k++ {
					px, py := 1.0, 1.0
					for _, st := range jmap {
						if k < len(st.sx) {
							px *= st.sx[k]
						}
						if k < len(st.sy) {
							py *= st.sy[k]
						}
					}
					if px < minProd {
						minProd = px
					}
					if py < minProd {
						minProd = py
					}
				}
				if minProd < 0.78 {
					findings = append(findings, SDKSwapFinding{
						Severity:  "fail",
						Code:      "FAIL_LIMB_SCALE_SHRINK",
						Parameter: p.Name,
						Part:      "ArmChain_" + sd,
						Metric:    math.Round(minProd*1000) / 1000,
						Message:   fmt.Sprintf("%s compounds %s arm joint scale down to %.2fx (<0.78x) — shrinks forearm/hand/prop abnormally thin (keep node scale ~1.0x and use axial-only 3D foreshortening)", p.Name, sd, minProd),
					})
				}
			}
		}

		if len(bareSkinVerts) > 0 && len(armShifts) > 0 {
			minPeak := 6.0
			maxMismatch := 5.0
			if !isArmLocal && isTorsoGlobal {
				minPeak = 4.0
				maxMismatch = 6.0
			}
			for armID, rs := range armShifts {
				armMeta := metas[armID]
				armPos := nodePos[armID]
				nk := len(rs.tx)
				if len(rs.ty) > nk {
					nk = len(rs.ty)
				}
				peakK := -1
				peakMag := 0.0
				peakTX, peakTY := 0.0, 0.0
				for k := 0; k < nk; k++ {
					tx, ty := 0.0, 0.0
					if k < len(rs.tx) {
						tx = rs.tx[k]
					}
					if k < len(rs.ty) {
						ty = rs.ty[k]
					}
					if mag := math.Hypot(tx, ty); mag > peakMag {
						peakMag = mag
						peakK = k
						peakTX, peakTY = tx, ty
					}
				}
				if peakMag < minPeak || peakK < 0 {
					continue
				}
				for skinID, verts := range bareSkinVerts {
					skinMeta := metas[skinID]
					if len(verts) == 0 {
						continue
					}
					// Find skin vertex closest to ArmRoot world position
					bestIdx := 0
					bestDist := math.MaxFloat64
					for vi, v := range verts {
						if d := math.Hypot(v[0]-armPos[0], v[1]-armPos[1]); d < bestDist {
							bestDist = d
							bestIdx = vi
						}
					}
					grid, hasDeform := skinDeforms[skinID]
					skinDX, skinDY := 0.0, 0.0
					if hasDeform && peakK < len(grid) && len(grid[peakK]) > 0 && bestIdx < len(grid[peakK][0]) {
						skinDX = grid[peakK][0][bestIdx][0]
						skinDY = grid[peakK][0][bestIdx][1]
					}
					mismatch := math.Hypot(skinDX-peakTX, skinDY-peakTY)
					if mismatch > maxMismatch {
						findings = append(findings, SDKSwapFinding{
							Severity:  "fail",
							Code:      "FAIL_SHOULDER_CLAVICLE_MISMATCH",
							Parameter: p.Name,
							Part:      skinMeta.name,
							Conflict:  armMeta.name,
							Metric:    math.Round(mismatch*0.5*10) / 10,
							Message:   fmt.Sprintf("bare shoulder %s lags %.1fpx behind %s shift under %s (>%.1fpx) — causes visible step notch along top of bare shoulder (lock clavicle deform 1.00x to ArmRoot shift)", skinMeta.name, mismatch*0.5, armMeta.name, p.Name, maxMismatch*0.5),
						})
					}
				}
			}
		}
	}

	// Check 11: Floating eye subparts (`eye-pupil-*`, `eye-hi-*`, `pupil-*`) MUST fade to opacity <= 0.05 whenever
	// same-side `iris-*` fades to opacity <= 0.05 on a blink or happy-closed-eye parameter (`FAIL_EYE_SUBPART_BLINK_LEAK`).
	// Inochi2D stencil masks clip by source texture alpha regardless of source opacity, so unbound floating pupils
	// remain visible under closed lashes unless explicitly coupled to the eye-closing opacity curve!
	eyeSubpartsBySide := map[string][]nodeMeta{}
	irisBySide := map[string][]nodeMeta{}
	for _, nm := range metas {
		if nm.typ != "Part" {
			continue
		}
		low := strings.ToLower(nm.name)
		sd := partSide(nm.name)
		if sd == "" {
			continue
		}
		if strings.HasPrefix(low, "iris-") || low == "iris_"+sd {
			irisBySide[sd] = append(irisBySide[sd], nm)
		} else if strings.Contains(low, "eye-pupil") || strings.Contains(low, "eye-hi") || strings.HasPrefix(low, "pupil-") {
			eyeSubpartsBySide[sd] = append(eyeSubpartsBySide[sd], nm)
		}
	}
	for _, pname := range pNames {
		curves := paramCurves[pname]
		for _, sd := range []string{"left", "right"} {
			if len(irisBySide[sd]) == 0 || len(eyeSubpartsBySide[sd]) == 0 {
				continue
			}
			for _, ir := range irisBySide[sd] {
				cIr, ok := curves[ir.id]
				if !ok {
					continue
				}
				// Find keyframe index where iris closes (`opacity <= 0.05`)
				closedU := -1.0
				for i, v := range cIr.vals {
					if v <= 0.05 && i < len(cIr.axes) {
						closedU = float64(cIr.axes[i])
						break
					}
				}
				if closedU < 0 {
					continue
				}
				for _, sub := range eyeSubpartsBySide[sd] {
					opSub := 1.0
					if cSub, has := curves[sub.id]; has {
						opSub = evalScalarBinding1D(cSub.axes, cSub.vals, closedU)
					}
					if opSub > 0.05 {
						findings = append(findings, SDKSwapFinding{
							Severity:  "fail",
							Code:      "FAIL_EYE_SUBPART_BLINK_LEAK",
							Parameter: pname,
							Part:      sub.name,
							Conflict:  ir.name,
							Metric:    math.Round(opSub*1000) / 1000,
							Message:   fmt.Sprintf("floating eye subpart %s stays visible (opacity=%.2f) when %s closes %s to 0 — bind matching opacity->0 curve to avoid residual pupil/highlight under closed lashes", sub.name, opSub, pname, ir.name),
						})
					}
				}
			}
		}
	}
	// Check 12 (v0.4.27): Non-uniform scaling (`|sx - sy| > 0.015`) on rigid 2-bone bare-arm joints (`ArmRoot`/`Elbow`).
	// When an outfit splits a bare arm into separate upper-arm + forearm parts hinged at a circular elbow cap
	// (without a continuous silk sleeve covering the elbow), non-uniform scaling shears the circular cap into a
	// mismatched ellipse and produces visible elbow step/ledge seams during rotation!
	bareTwoPartSide := map[string]bool{}
	for _, sd := range []string{"left", "right"} {
		hasUpper, hasForearm, hasLongSleeve := false, false, false
		for _, nm := range metas {
			if nm.typ != "Part" || partSide(nm.name) != sd {
				continue
			}
			low := strings.ToLower(nm.name)
			if strings.Contains(low, "upper-arm") || strings.Contains(low, "upper_arm") {
				hasUpper = true
			}
			if strings.Contains(low, "forearm") {
				hasForearm = true
			}
			if strings.Contains(low, "sleeve") && !strings.Contains(low, "cape") && !strings.Contains(low, "shoulder") {
				hasLongSleeve = true
			}
		}
		if hasUpper && hasForearm && !hasLongSleeve {
			bareTwoPartSide[sd] = true
		}
	}
	if bareTwoPartSide["left"] || bareTwoPartSide["right"] {
		for _, p := range doc.Param {
			type nsTrack struct {
				sx []float64
				sy []float64
			}
			jointSc := map[uint32]*nsTrack{}
			for _, b := range p.Bindings {
				if b.Kind != "transform.s.x" && b.Kind != "transform.s.y" {
					continue
				}
				nm, ok := metas[b.Node]
				if !ok {
					continue
				}
				low := strings.ToLower(nm.name)
				if !(strings.Contains(low, "armroot") || strings.Contains(low, "elbow")) {
					continue
				}
				sd := partSide(nm.name)
				if !bareTwoPartSide[sd] {
					continue
				}
				var grid [][]float64
				if err := json.Unmarshal(b.Values, &grid); err != nil || len(grid) == 0 {
					continue
				}
				tr := jointSc[b.Node]
				if tr == nil {
					tr = &nsTrack{}
					jointSc[b.Node] = tr
				}
				vals := make([]float64, len(grid))
				for i := range grid {
					if len(grid[i]) > 0 {
						vals[i] = grid[i][0]
					} else {
						vals[i] = 1.0
					}
				}
				if b.Kind == "transform.s.x" {
					tr.sx = vals
				} else {
					tr.sy = vals
				}
			}
			for jid, tr := range jointSc {
				nk := len(tr.sx)
				if len(tr.sy) > nk {
					nk = len(tr.sy)
				}
				maxDiff := 0.0
				for k := 0; k < nk; k++ {
					sx, sy := 1.0, 1.0
					if k < len(tr.sx) {
						sx = tr.sx[k]
					}
					if k < len(tr.sy) {
						sy = tr.sy[k]
					}
					if d := math.Abs(sx - sy); d > maxDiff {
						maxDiff = d
					}
				}
				if maxDiff > 0.015 {
					findings = append(findings, SDKSwapFinding{
						Severity:  "fail",
						Code:      "FAIL_BARE_ELBOW_NONUNIFORM_SCALE",
						Parameter: p.Name,
						Part:      metas[jid].name,
						Metric:    math.Round(maxDiff*1000) / 1000,
						Message:   fmt.Sprintf("%s applies non-uniform scale (|sx-sy|=%.3f > 0.015) on rigid bare-arm joint %s — shears circular elbow cap into a mismatched ellipse (keep sx==sy==1.0 on 2-bone bare arms)", p.Name, maxDiff, metas[jid].name),
					})
				}
			}
		}
	}

	// Check 13 (v0.4.27): Bare upper-arm shoulder-cap mesh deform pinch (`FAIL_UPPER_ARM_SHOULDER_CAP_PINCH`).
	// When an outfit exposes bare shoulders (`chest-skin`), applying sleeve-bend mesh deform directly onto
	// `*-upper-arm` vertices within the visible shoulder cap (`dist <= 95 model px` from ArmRoot) dents/pinches
	// the bare shoulder silhouette whenever arms bend!
	if len(bareSkinVerts) > 0 && len(upperArmVerts) > 0 {
		for _, p := range doc.Param {
			for _, b := range p.Bindings {
				if b.Kind != "deform" {
					continue
				}
				uVerts, isUA := upperArmVerts[b.Node]
				if !isUA || len(uVerts) == 0 {
					continue
				}
				nm := metas[b.Node]
				parent, hasP := metas[nm.parentID]
				if !hasP || !strings.Contains(strings.ToLower(parent.name), "armroot") {
					continue
				}
				shPos := nodePos[nm.parentID]
				var grid [][][][2]float64
				if err := json.Unmarshal(b.Values, &grid); err != nil {
					continue
				}
				maxCapDisp := 0.0
				for _, row := range grid {
					for _, col := range row {
						lim := len(col)
						if len(uVerts) < lim {
							lim = len(uVerts)
						}
						for vi := 0; vi < lim; vi++ {
							if math.Hypot(uVerts[vi][0]-shPos[0], uVerts[vi][1]-shPos[1]) <= 95.0 {
								if d := math.Hypot(col[vi][0], col[vi][1]); d > maxCapDisp {
									maxCapDisp = d
								}
							}
						}
					}
				}
				if maxCapDisp > 6.0 {
					findings = append(findings, SDKSwapFinding{
						Severity:  "fail",
						Code:      "FAIL_UPPER_ARM_SHOULDER_CAP_PINCH",
						Parameter: p.Name,
						Part:      nm.name,
						Conflict:  parent.name,
						Metric:    math.Round(maxCapDisp*0.5*10) / 10,
						Message:   fmt.Sprintf("%s deforms bare upper-arm %s shoulder cap by %.1fpx (>3.0px within R=47.5px of %s) — dents bare shoulder contour during arm bends (mask sleeve deform to 0 over visible bare shoulder segment)", p.Name, nm.name, maxCapDisp*0.5, parent.name),
					})
				}
			}
		}
	}

	// Check 14 (v0.4.27): Bare upper-arm socket rendered IN FRONT of `chest-skin` (`FAIL_BARE_UPPER_ARM_IN_FRONT_OF_CHEST`).
	// In Inochi2D, more negative zSort renders closer to the camera. Keeping `*-upper-arm` strictly BEHIND
	// `chest-skin` (upperArmZ > chestZ) prevents rotating deltoid caps/lines from poking across the bare collarbone.
	if len(bareSkinVerts) > 0 && len(upperArmVerts) > 0 {
		for uaID := range upperArmVerts {
			uaMeta := metas[uaID]
			if defaultHidden[uaID] {
				continue
			}
			uaZ := effRestZ(uaID)
			for skinID := range bareSkinVerts {
				if defaultHidden[skinID] {
					continue
				}
				skinZ := effRestZ(skinID)
				if uaZ <= skinZ {
					findings = append(findings, SDKSwapFinding{
						Severity: "fail",
						Code:     "FAIL_BARE_UPPER_ARM_IN_FRONT_OF_CHEST",
						Part:     uaMeta.name,
						Conflict: metas[skinID].name,
						Metric:   math.Round((skinZ-uaZ)*100) / 100,
						Message:  fmt.Sprintf("bare upper-arm %s (rest zsort=%.2f) renders IN FRONT OF %s (rest zsort=%.2f) — causes shoulder tab/line pokethrough when raising arms (place upper-arm behind chest-skin, i.e. zsort > %.2f)", uaMeta.name, uaZ, metas[skinID].name, skinZ, skinZ),
					})
					break
				}
			}
		}
	}

	// Check 15 (v0.4.27): Inverted back-hair curtain Z-order (`FAIL_BACK_HAIR_ZORDER_INVERTED`).
	// `rear-interior` (deep dark interior fill) MUST render strictly BEHIND (`zsort >=`) sculpted back-hair
	// curtains (`rear-left`, `rear-right`, `rear-outer-left`, `rear-outer-right`), otherwise flat color blocks
	// cover sculpted strands!
	var rearInterior []nodeMeta
	var rearSculpted []nodeMeta
	for _, nm := range metas {
		if nm.typ != "Part" || defaultHidden[nm.id] {
			continue
		}
		low := strings.ToLower(nm.name)
		if strings.Contains(low, "rear-interior") || strings.Contains(low, "rear_interior") {
			rearInterior = append(rearInterior, nm)
		} else if low == "rear-left" || low == "rear-right" || strings.HasPrefix(low, "rear-outer-") {
			rearSculpted = append(rearSculpted, nm)
		}
	}
	for _, ri := range rearInterior {
		riZ := effRestZ(ri.id)
		for _, rs := range rearSculpted {
			rsZ := effRestZ(rs.id)
			if riZ < rsZ {
				findings = append(findings, SDKSwapFinding{
					Severity: "fail",
					Code:     "FAIL_BACK_HAIR_ZORDER_INVERTED",
					Part:     ri.name,
					Conflict: rs.name,
					Metric:   math.Round((rsZ-riZ)*100) / 100,
					Message:  fmt.Sprintf("back-hair interior %s (rest zsort=%.2f) renders IN FRONT OF sculpted curtain %s (rest zsort=%.2f) — causes flat color-block occlusion across back hair (keep rear-interior deepest)", ri.name, riZ, rs.name, rsZ),
				})
				break
			}
		}
	}
	return findings
}
