package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/skeleton"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type skeletonEditor struct {
	skel         *skeleton.Skeleton
	bindPose     *skeleton.Pose
	pose         *skeleton.Pose
	boneNames    []string
	selectedBone string
	activeVert   int
	weightVal    float64
	ikTargets    map[string][2]float64
	draggingIK   bool
	dragBone     string
	viewport     ui.Rect
	dirty        bool
	lastReport   string
}

func newSkeletonEditor(m *inochi.Model, path string) *skeletonEditor {
	var skel *skeleton.Skeleton
	if path != "" && strings.EqualFold(filepath.Ext(path), ".dzpet") {
		if _, _, ctrl, err := petpack.OpenWithControls(path); err == nil && ctrl.Skeleton != nil && len(ctrl.Skeleton.Bones) > 0 {
			cp := *ctrl.Skeleton
			skel = &cp
		}
	}
	if skel == nil {
		skel = synthesizeSkeletonFromModel(m)
	}
	ed := &skeletonEditor{
		skel:      skel,
		ikTargets: make(map[string][2]float64),
	}
	if len(skel.Bones) > 0 {
		for _, b := range skel.Bones {
			ed.boneNames = append(ed.boneNames, b.Name)
		}
		ed.selectedBone = ed.boneNames[0]
	}
	ed.resetPose()
	return ed
}

func synthesizeSkeletonFromModel(m *inochi.Model) *skeleton.Skeleton {
	s := &skeleton.Skeleton{
		Name: "WorkbenchRig",
		Skin: make(map[string]skeleton.PartSkin),
	}
	if m == nil {
		return s
	}
	tree, err := m.Tree()
	if err != nil {
		return s
	}
	seen := make(map[string]bool)
	var addNode func(n *inochi.Node, parentName string)
	addNode = func(n *inochi.Node, parentName string) {
		if n == nil {
			return
		}
		if n.Type == "Node" || n.Type == "Part" || n.Type == "Composite" {
			name := strings.TrimSpace(n.Name)
			if name == "" {
				name = fmt.Sprintf("node_%d", n.ID)
			}
			base := name
			for k := 2; seen[name]; k++ {
				name = fmt.Sprintf("%s_%d", base, k)
			}
			seen[name] = true
			length := 0.0
			if n.Type == "Part" && len(n.Mesh.Verts) >= 6 {
				var minX, maxX, minY, maxY float64 = n.Mesh.Verts[0], n.Mesh.Verts[0], n.Mesh.Verts[1], n.Mesh.Verts[1]
				for i := 1; i < len(n.Mesh.Verts)/2; i++ {
					x, y := n.Mesh.Verts[2*i], n.Mesh.Verts[2*i+1]
					minX, maxX = min(minX, x), max(maxX, x)
					minY, maxY = min(minY, y), max(maxY, y)
				}
				length = math.Max(12, math.Hypot(maxX-minX, maxY-minY)*0.45)
			}
			s.Bones = append(s.Bones, skeleton.Bone{
				Name:   name,
				Parent: parentName,
				X:      n.Transform.Trans[0],
				Y:      n.Transform.Trans[1],
				Length: length,
			})
			parentName = name
		}
		for _, ch := range n.Children {
			addNode(ch, parentName)
		}
	}
	addNode(tree, "")
	return s
}

func (ed *skeletonEditor) resetPose() {
	if ed == nil || ed.skel == nil || len(ed.skel.Bones) == 0 {
		return
	}
	bp, err := skeleton.EvalBindPose(ed.skel)
	if err != nil {
		return
	}
	ed.bindPose = bp
	cp, err := skeleton.EvalBindPose(ed.skel)
	if err == nil {
		ed.pose = cp
	}
	clear(ed.ikTargets)
}

func nodeRestVerts2D(n *inochi.Node) [][2]float64 {
	if n == nil || len(n.Mesh.Verts) < 2 {
		return nil
	}
	nv := len(n.Mesh.Verts) / 2
	out := make([][2]float64, nv)
	for i := 0; i < nv; i++ {
		out[i] = [2]float64{n.Mesh.Verts[2*i], n.Mesh.Verts[2*i+1]}
	}
	return out
}

func (ed *skeletonEditor) vertexWeight(partName string, vertIdx int, boneName string) float64 {
	if ed == nil || ed.skel == nil {
		return 0
	}
	ps, ok := ed.skel.Skin[partName]
	if !ok || vertIdx < 0 || vertIdx >= len(ps.Vertices) {
		return 0
	}
	for _, bw := range ps.Vertices[vertIdx].Weights {
		if bw.Bone == boneName {
			return bw.Weight
		}
	}
	return 0
}

func (ed *skeletonEditor) setVertexWeight(partName string, vertIdx int, boneName string, weight float64) {
	if ed == nil || ed.skel == nil || vertIdx < 0 || boneName == "" {
		return
	}
	weight = max(0, min(1, weight))
	if ed.skel.Skin == nil {
		ed.skel.Skin = make(map[string]skeleton.PartSkin)
	}
	ps := ed.skel.Skin[partName]
	for len(ps.Vertices) <= vertIdx {
		ps.Vertices = append(ps.Vertices, skeleton.VertexInfluence{})
	}
	inf := ps.Vertices[vertIdx]
	found := false
	var othersSum float64
	for i := range inf.Weights {
		if inf.Weights[i].Bone == boneName {
			inf.Weights[i].Weight = weight
			found = true
		} else {
			othersSum += inf.Weights[i].Weight
		}
	}
	if !found && weight > 0 {
		inf.Weights = append(inf.Weights, skeleton.BoneWeight{Bone: boneName, Weight: weight})
	}
	// Scale sibling weights to preserve sum == 1.0 when possible.
	rem := 1.0 - weight
	if othersSum > 1e-6 && rem >= 0 {
		scale := rem / othersSum
		for i := range inf.Weights {
			if inf.Weights[i].Bone != boneName {
				inf.Weights[i].Weight *= scale
			}
		}
	}
	ps.Vertices[vertIdx] = inf
	ps.NormalizeWeights()
	ed.skel.Skin[partName] = ps
	ed.weightVal = weight
	ed.dirty = true
}

func (ed *skeletonEditor) runAutoWeights(partName string, n *inochi.Node) (skeleton.AutoWeightReport, error) {
	if ed == nil || ed.skel == nil || n == nil {
		return skeleton.AutoWeightReport{}, fmt.Errorf("缺少骨骼或网格")
	}
	verts := nodeRestVerts2D(n)
	if len(verts) == 0 {
		return skeleton.AutoWeightReport{}, fmt.Errorf("部件没有网格顶点")
	}
	skin, rep, err := skeleton.ComputeAutoWeights(ed.skel, verts, n.Mesh.Triangles, skeleton.AutoWeightOptions{
		MaxInfluences:        4,
		HeatSmoothIterations: 3,
	})
	if err != nil {
		return rep, err
	}
	if ed.skel.Skin == nil {
		ed.skel.Skin = make(map[string]skeleton.PartSkin)
	}
	ed.skel.Skin[partName] = skin
	ed.weightVal = ed.vertexWeight(partName, ed.activeVert, ed.selectedBone)
	ed.dirty = true
	ed.lastReport = fmt.Sprintf("已生成柔性权重：%d/%d 多骨顶点（均 %.2f 骨/顶点）", rep.MultiBoneVertices, rep.VertexCount, rep.AvgInfluencesPerVert)
	return rep, nil
}

func (ed *skeletonEditor) viewTransform(n *inochi.Node) (cx, cy, scale float64) {
	var minX, maxX, minY, maxY float64
	has := false
	include := func(x, y float64) {
		if !has {
			minX, maxX, minY, maxY = x, x, y, y
			has = true
			return
		}
		minX, maxX = min(minX, x), max(maxX, x)
		minY, maxY = min(minY, y), max(maxY, y)
	}
	if n != nil {
		for i := 0; i < len(n.Mesh.Verts)/2; i++ {
			include(n.Mesh.Verts[2*i], n.Mesh.Verts[2*i+1])
		}
	}
	if ed.pose != nil {
		for _, bw := range ed.pose.Bones {
			include(bw.Origin[0], bw.Origin[1])
			include(bw.Tip[0], bw.Tip[1])
		}
	}
	if !has {
		return 0, 0, 1
	}
	cx = 0.5 * (minX + maxX)
	cy = 0.5 * (minY + maxY)
	vw := max(40.0, float64(ed.viewport.W)-28.0)
	vh := max(40.0, float64(ed.viewport.H)-28.0)
	scale = max(0.0001, min(vw/max(1.0, maxX-minX), vh/max(1.0, maxY-minY)))
	return cx, cy, scale
}

func (ed *skeletonEditor) toScreen(wx, wy, cx, cy, scale float64) ui.Point {
	return ui.Point{
		X: ed.viewport.W/2 + float32((wx-cx)*scale),
		Y: ed.viewport.H/2 + float32((wy-cy)*scale),
	}
}

func (ed *skeletonEditor) toWorld(sx, sy float32, cx, cy, scale float64) (float64, float64) {
	return cx + float64(sx-ed.viewport.W/2)/scale, cy + float64(sy-ed.viewport.H/2)/scale
}

func weightHexColor(w float64) style.Color {
	switch {
	case w >= 0.75:
		return style.Hex("#e05252")
	case w >= 0.45:
		return style.Hex("#f0a830")
	case w >= 0.15:
		return style.Hex("#38b6a0")
	default:
		return style.Hex("#6a7486")
	}
}

func (ed *skeletonEditor) drawOverlay(p *ui.Painter, r ui.Rect, n *inochi.Node) {
	ed.viewport = r
	if ed == nil || n == nil {
		return
	}
	cx, cy, scale := ed.viewTransform(n)

	// 1. Draw mesh wireframe.
	verts := nodeRestVerts2D(n)
	pts := make([]ui.Point, len(verts))
	for i, v := range verts {
		pts[i] = ed.toScreen(v[0], v[1], cx, cy, scale)
	}
	ids := n.Mesh.Triangles
	for i := 0; i+2 < len(ids); i += 3 {
		for j := 0; j < 3; j++ {
			a, b := ids[i+j], ids[i+(j+1)%3]
			if min(a, b) < 0 || max(a, b) >= len(pts) {
				continue
			}
			p.Line(r.X+pts[a].X, r.Y+pts[a].Y, r.X+pts[b].X, r.Y+pts[b].Y, 0.7, p.Theme().TextMuted)
		}
	}

	// 2. Draw vertex weight diamonds for selectedBone.
	for i, sp := range pts {
		w := ed.vertexWeight(n.Name, i, ed.selectedBone)
		col := weightHexColor(w)
		rad := float32(2.5)
		if i == ed.activeVert {
			rad = 4.5
		}
		x, y := r.X+sp.X, r.Y+sp.Y
		p.Line(x-rad, y, x+rad, y, 2.0, col)
		p.Line(x, y-rad, x, y+rad, 2.0, col)
	}

	// 3. Draw skeleton bones and joint handles.
	if ed.pose != nil {
		for _, bn := range ed.boneNames {
			bw, ok := ed.pose.Bones[bn]
			if !ok {
				continue
			}
			o := ed.toScreen(bw.Origin[0], bw.Origin[1], cx, cy, scale)
			t := ed.toScreen(bw.Tip[0], bw.Tip[1], cx, cy, scale)
			boneCol := style.Hex("#58b9ff")
			width := float32(2.0)
			if bn == ed.selectedBone {
				boneCol = p.Theme().Accent
				width = 3.0
			}
			p.Line(r.X+o.X, r.Y+o.Y, r.X+t.X, r.Y+t.Y, width, boneCol)
			// Origin joint cross
			p.Line(r.X+o.X-4, r.Y+o.Y, r.X+o.X+4, r.Y+o.Y, 2.0, boneCol)
			p.Line(r.X+o.X, r.Y+o.Y-4, r.X+o.X, r.Y+o.Y+4, 2.0, boneCol)
			// Tip handle diamond (IK drag target)
			tipCol := style.Hex("#ffffff")
			p.Line(r.X+t.X-3, r.Y+t.Y, r.X+t.X, r.Y+t.Y-3, 1.5, tipCol)
			p.Line(r.X+t.X, r.Y+t.Y-3, r.X+t.X+3, r.Y+t.Y, 1.5, tipCol)
			p.Line(r.X+t.X+3, r.Y+t.Y, r.X+t.X, r.Y+t.Y+3, 1.5, tipCol)
			p.Line(r.X+t.X, r.Y+t.Y+3, r.X+t.X-3, r.Y+t.Y, 1.5, tipCol)
		}
	}
}

func (ed *skeletonEditor) solveAutoIKTo(boneName string, target [2]float64) {
	if ed == nil || ed.skel == nil || ed.pose == nil || boneName == "" {
		return
	}
	b, ok := ed.skel.BoneByName(boneName)
	if !ok {
		return
	}
	// Prefer an existing IK constraint ending at boneName.
	for _, ik := range ed.skel.IK {
		if len(ik.Bones) > 0 && ik.Bones[len(ik.Bones)-1] == boneName {
			ed.ikTargets[ik.Name] = target
			_ = skeleton.SolveIK(ed.skel, ed.pose, ed.ikTargets)
			return
		}
	}
	// Otherwise run a transient Auto-IK chain (up to 2 bones) with Softness.
	chain := []string{boneName}
	if b.Parent != "" {
		chain = []string{b.Parent, boneName}
	}
	solver := skeleton.IKSolverOneBone
	if len(chain) == 2 {
		solver = skeleton.IKSolverTwoBone
	}
	tmpSkel := *ed.skel
	tmpSkel.IK = []skeleton.IKConstraint{{
		Name:     "__drag_auto_ik__",
		Bones:    chain,
		Solver:   solver,
		Mix:      1.0,
		Softness: 12.0,
	}}
	_ = skeleton.SolveIK(&tmpSkel, ed.pose, map[string][2]float64{"__drag_auto_ik__": target})
}

func (ed *skeletonEditor) handlePointer(ev ui.PointerEvent, n *inochi.Node) bool {
	if ed == nil || n == nil || ev.Button != 0 {
		return false
	}
	cx, cy, scale := ed.viewTransform(n)
	if ev.Kind == ui.PointerPress {
		// Check bone tip handles first for live IK dragging.
		if ed.pose != nil {
			bestDist := 14.0
			hitBone := ""
			for _, bn := range ed.boneNames {
				bw, ok := ed.pose.Bones[bn]
				if !ok {
					continue
				}
				tp := ed.toScreen(bw.Tip[0], bw.Tip[1], cx, cy, scale)
				d := math.Hypot(float64(ev.X-tp.X), float64(ev.Y-tp.Y))
				if d < bestDist {
					bestDist = d
					hitBone = bn
				}
			}
			if hitBone != "" {
				ed.selectedBone = hitBone
				ed.dragBone = hitBone
				ed.draggingIK = true
				ed.weightVal = ed.vertexWeight(n.Name, ed.activeVert, ed.selectedBone)
				return true
			}
		}
		// Otherwise check mesh vertices for weight editing selection.
		verts := nodeRestVerts2D(n)
		bestDist := 14.0
		hitVert := -1
		for i, v := range verts {
			sp := ed.toScreen(v[0], v[1], cx, cy, scale)
			d := math.Hypot(float64(ev.X-sp.X), float64(ev.Y-sp.Y))
			if d < bestDist {
				bestDist = d
				hitVert = i
			}
		}
		if hitVert >= 0 {
			ed.activeVert = hitVert
			ed.weightVal = ed.vertexWeight(n.Name, hitVert, ed.selectedBone)
			return true
		}
		return false
	}
	if ed.draggingIK && (ev.Kind == ui.PointerMove || ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel) {
		wx, wy := ed.toWorld(ev.X, ev.Y, cx, cy, scale)
		ed.solveAutoIKTo(ed.dragBone, [2]float64{wx, wy})
		ed.dirty = true
		if ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel {
			ed.draggingIK = false
		}
		return true
	}
	return false
}

func (ed *skeletonEditor) applyPoseToRigChanges(n *inochi.Node, key *inochi.Key) []inochi.Change {
	if ed == nil || ed.skel == nil || ed.bindPose == nil || ed.pose == nil || n == nil {
		return nil
	}
	ps, ok := ed.skel.Skin[n.Name]
	if !ok || len(ps.Vertices) == 0 {
		return nil
	}
	rest := nodeRestVerts2D(n)
	if len(rest) == 0 {
		return nil
	}
	deformed := skeleton.SkinMesh(rest, nil, ps, ed.bindPose, ed.pose, skeleton.SkinDQS)
	changes := make([]inochi.Change, 0, len(rest))
	for i := range rest {
		dx := deformed[i][0] - rest[i][0]
		dy := deformed[i][1] - rest[i][1]
		if math.Hypot(dx, dy) < 1e-3 {
			continue
		}
		c := inochi.Change{
			Node:   n.ID,
			Vertex: i,
		}
		if key != nil {
			c.Field = "deform"
			c.Parameter = key.Parameter
			c.Key = key.Index
			c.Point = [2]float64{dx, dy}
		} else {
			c.Field = "vertex"
			c.Point = deformed[i]
		}
		changes = append(changes, c)
	}
	return changes
}

func (ed *skeletonEditor) saveSkeletonJSON(path string) error {
	if ed == nil || ed.skel == nil {
		return fmt.Errorf("无骨骼数据")
	}
	raw, err := json.MarshalIndent(ed.skel, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}

func (s *studio) saveSkeletonFile(ed *skeletonEditor) {
	if s.window == nil || ed == nil {
		return
	}
	window := s.window
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      window,
			Title:       "导出骨骼与权重 JSON",
			DefaultPath: "skeleton.json",
			Filters:     []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
		})
		if err == nil && path != "" {
			err = ed.saveSkeletonJSON(path)
		}
		window.Update(func() {
			defer s.refresh()
			if err != nil {
				s.message = err.Error()
			} else if path != "" {
				s.message = "已导出骨骼 JSON：" + filepath.Base(path)
			}
		})
	}()
}
