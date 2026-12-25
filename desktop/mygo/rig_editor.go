package main

import (
	"dezirobroso/internal/inochi"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"math"
	"path/filepath"
	"slices"
	"strings"
)

type rigPanel struct {
	nodes                                      []*inochi.Node
	labels                                     []string
	selected, field, keyLabel, maskLabel, mode string
	keys                                       []inochi.Key
	keyLabels                                  []string
	active                                     int
	point, original                            [2]float64
	vertex                                     int
	value                                      float64
	changes                                    []inochi.Change
	viewport                                   ui.Rect
	drag                                       bool
	skelEd                                     *skeletonEditor
}

func newRigPanel(m *inochi.Model) (*rigPanel, error) {
	tree, err := m.Tree()
	if err != nil {
		return nil, err
	}
	e := &rigPanel{mode: "Mask", active: -1}
	for _, n := range tree.Flatten() {
		if n.Type != "Part" && n.Type != "SimplePhysics" {
			continue
		}
		e.nodes = append(e.nodes, n)
		e.labels = append(e.labels, fmt.Sprintf("%s · %d", n.Name, n.ID))
	}
	if len(e.nodes) == 0 {
		return nil, fmt.Errorf("没有可编辑的部件")
	}
	e.selected = e.labels[0]
	return e, nil
}

func (e *rigPanel) selectPart(m *inochi.Model, index int) error {
	n := e.nodes[index]
	keys, err := m.Keys(n.ID)
	if err != nil {
		return err
	}
	e.keys = keys
	e.keyLabels = []string{"基础网格"}
	for _, k := range keys {
		e.keyLabels = append(e.keyLabels, fmt.Sprintf("%s · %d,%d", k.Name, k.Index[0], k.Index[1]))
	}
	e.active = index
	e.keyLabel = e.keyLabels[0]
	e.maskLabel = ""
	e.vertex = 0
	e.drag = false
	e.field = "网格顶点"
	if n.Type == "SimplePhysics" {
		e.field = "角度阻尼"
	}
	e.selectField()
	return nil
}

func (e *rigPanel) selectField() {
	n := e.nodes[e.active]
	switch e.field {
	case "不透明度":
		e.value = n.Opacity
	case "绘制顺序":
		e.value = n.Z
	case "频率":
		e.value = n.Frequency
	case "角度阻尼":
		e.value = n.Damping
	case "重力":
		e.value = n.Gravity
	case "摆长":
		e.value = n.Length
	case "网格细分":
		e.value = 4
	case "挂点位置":
		e.point = [2]float64{n.Transform.Trans[0], n.Transform.Trans[1]}
		e.original = e.point
	case "网格顶点":
		e.selectVertex(e.vertex)
	}
}

func (e *rigPanel) key() *inochi.Key {
	k := slices.Index(e.keyLabels, e.keyLabel) - 1
	if k < 0 || k >= len(e.keys) {
		return nil
	}
	return &e.keys[k]
}

func (e *rigPanel) selectVertex(i int) {
	verts := e.nodes[e.active].Mesh.Verts
	if i < 0 || i >= len(verts)/2 {
		return
	}
	e.vertex = i
	e.point = [2]float64{verts[2*i], verts[2*i+1]}
	if k := e.key(); k != nil && i < len(k.Offsets) {
		e.point = [2]float64{float64(k.Offsets[i][0]), float64(k.Offsets[i][1])}
	}
	e.original = e.point
}

func (e *rigPanel) meshPoints() (points []ui.Point, scale float64) {
	verts := e.nodes[e.active].Mesh.Verts
	if len(verts) < 6 {
		return nil, 1
	}
	key := e.key()
	x0, y0, x1, y1 := verts[0], verts[1], verts[0], verts[1]
	for i := 0; i < len(verts)/2; i++ {
		x0 = min(x0, verts[2*i])
		x1 = max(x1, verts[2*i])
		y0 = min(y0, verts[2*i+1])
		y1 = max(y1, verts[2*i+1])
	}
	scale = max(.0001, min(float64(e.viewport.W-24)/max(1, x1-x0), float64(e.viewport.H-24)/max(1, y1-y0)))
	for i := 0; i < len(verts)/2; i++ {
		x, y := verts[2*i], verts[2*i+1]
		if key != nil && i < len(key.Offsets) {
			x += float64(key.Offsets[i][0])
			y += float64(key.Offsets[i][1])
		}
		if i == e.vertex {
			x += e.point[0] - e.original[0]
			y += e.point[1] - e.original[1]
		}
		points = append(points, ui.Point{X: e.viewport.W/2 + float32((x-(x0+x1)/2)*scale), Y: e.viewport.H/2 + float32((y-(y0+y1)/2)*scale)})
	}
	return
}

func (e *rigPanel) draw(p *ui.Painter, r ui.Rect) {
	e.viewport = r
	pts, _ := e.meshPoints()
	ids := e.nodes[e.active].Mesh.Triangles
	for i := 0; i+2 < len(ids); i += 3 {
		for j := 0; j < 3; j++ {
			a, b := ids[i+j], ids[i+(j+1)%3]
			if min(a, b) < 0 || max(a, b) >= len(pts) {
				continue
			}
			p.Line(r.X+pts[a].X, r.Y+pts[a].Y, r.X+pts[b].X, r.Y+pts[b].Y, .7, p.Theme().TextMuted)
		}
	}
	if e.vertex < len(pts) {
		a := pts[e.vertex]
		x, y := r.X+a.X, r.Y+a.Y
		p.Line(x-5, y, x+5, y, 3, p.Theme().Accent)
		p.Line(x, y-5, x, y+5, 3, p.Theme().Accent)
	}
}

func (e *rigPanel) input(ev ui.PointerEvent) bool {
	if ev.Button != 0 {
		return false
	}
	if ev.Kind == ui.PointerPress {
		pts, _ := e.meshPoints()
		best := float64(16)
		for i, a := range pts {
			dist := math.Hypot(float64(ev.X-a.X), float64(ev.Y-a.Y))
			if dist < best {
				e.selectVertex(i)
				e.drag = true
				best = dist
			}
		}
		return e.drag
	}
	if e.drag && (ev.Kind == ui.PointerMove || (ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel)) {
		pts, scale := e.meshPoints()
		if len(pts) <= e.vertex {
			return false
		}
		a := pts[e.vertex]
		e.point[0] += float64(ev.X-a.X) / scale
		e.point[1] += float64(ev.Y-a.Y) / scale
		if ev.Kind == ui.PointerRelease || ev.Kind == ui.PointerCancel {
			e.drag = false
			if ev.Kind == ui.PointerCancel {
				e.point = e.original
			}
		}
		return true
	}
	return false
}

func (e *rigPanel) change() (inochi.Change, error) {
	n := e.nodes[e.active]
	c := inochi.Change{Node: n.ID, Value: e.value}
	switch e.field {
	case "网格顶点":
		c.Field = "vertex"
		c.Vertex = e.vertex
		c.Point = e.point
		if k := e.key(); k != nil {
			c.Field = "deform"
			c.Parameter = k.Parameter
			c.Key = k.Index
		}
	case "不透明度":
		c.Field = "opacity"
	case "绘制顺序":
		c.Field = "zsort"
	case "挂点位置":
		c.Field = "anchor"
		c.Point = e.point
	case "重力":
		c.Field = "gravity"
	case "角度阻尼":
		c.Field = "angle_damping"
	case "频率":
		c.Field = "frequency"
	case "摆长":
		c.Field = "length"
	case "网格细分":
		c.Field = "grid"
		c.Grid = [2]int{int(math.Round(e.value)), int(math.Round(e.value))}
	case "替换遮罩":
		c.Field = "masks"
		c.Masks = []inochi.Mask{}
		if e.maskLabel != "清除遮罩" {
			i := slices.Index(e.labels, e.maskLabel)
			if i < 0 {
				return c, fmt.Errorf("请先选择遮罩来源")
			}
			c.Masks = append(c.Masks, inochi.Mask{Source: e.nodes[i].ID, Mode: e.mode})
		}
	default:
		return c, fmt.Errorf("未知操作")
	}
	return c, nil
}

func (s *studio) saveRig(v *stageView, e *rigPanel) {
	window := s.window
	actor := v.actors[0]
	recipe := inochi.Recipe{Base: actor.model.Hash, Changes: slices.Clone(e.changes)}
	ctx := s.startRasterOperation()
	go func() {
		next, err := actor.model.CheckedApply(recipe)
		path := ""
		if err == nil {
			path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: window, Title: "另存并打开修订版", DefaultPath: strings.TrimSuffix(actor.path, filepath.Ext(actor.path)) + "-edited.inp", Filters: []mygo.FileFilter{{Name: "Inochi2D", Extensions: []string{"inp"}}}})
		}
		if err == nil && path != "" && ctx.Err() == nil {
			err = next.Save(path)
		}
		window.Update(func() {
			defer s.refresh()
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			if !s.finishRasterOperation(err) || path == "" || s.stage != v {
				return
			}
			e.changes = nil
			s.openStage(path, len(v.actors) == 1)
		})
	}()
}

func (s *studio) rigControls(v *stageView, e *rigPanel, disabled bool) {
	s.selectControl(&e.selected, e.labels, "部件或物理节点", disabled).Style(style.Width(style.Percent(100)))
	idx := slices.Index(e.labels, e.selected)
	if idx < 0 {
		return
	}
	if idx != e.active {
		if err := e.selectPart(v.actors[0].model, idx); err != nil {
			caption(err.Error())
			return
		}
	}
	n := e.nodes[idx]
	fields := []string{"网格顶点", "骨骼与权重", "不透明度", "绘制顺序", "挂点位置", "替换遮罩"}
	if n.Type == "SimplePhysics" {
		fields = []string{"角度阻尼", "频率", "重力", "摆长", "挂点位置"}
	} else if len(n.Mesh.Verts) == 8 && len(e.keys) == 0 {
		fields = append(fields, "网格细分")
	}
	prev := e.field
	s.selectControl(&e.field, fields, "修改项目", disabled, func() {
		if prev != e.field {
			e.selectField()
		}
	}).Style(style.Width(style.Percent(100)))

	s.scroll("rig-options").Style(style.Width(style.Percent(100)), style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
			switch e.field {
			case "网格顶点":
				old := e.keyLabel
				s.selectControl(&e.keyLabel, e.keyLabels, "关键形态", disabled, func() {
					if old != e.keyLabel {
						e.selectVertex(e.vertex)
						v.resetValues()
						if k := e.key(); k != nil {
							for i, p := range v.actors[0].model.Parameters {
								if p.ID == k.Parameter {
									v.values[i] = [2]float64{float64(k.Axes[0]), float64(k.Axes[1])}
								}
							}
						}
					}
				}).Style(style.Width(style.Percent(100)))

				mesh := ui.Box().Key("mesh").Style(style.Width(style.Percent(100)), style.Height(178), style.Background(style.Palette.Background)).Draw(e.draw)
				s.pointer(mesh, e.input)
				caption(fmt.Sprintf("拖动顶点 %d   ·   %.1f, %.1f", e.vertex, e.point[0], e.point[1]))
			case "骨骼与权重":
				if e.skelEd == nil {
					srcPath := ""
					if len(v.actors) > 0 {
						srcPath = v.actors[0].path
					}
					e.skelEd = newSkeletonEditor(v.actors[0].model, srcPath)
				}
				se := e.skelEd
				if len(se.boneNames) == 0 {
					caption("当前模型没有可用骨骼节点。").Style(style.Wrap(true))
				} else {
					oldBone := se.selectedBone
					s.selectControl(&se.selectedBone, se.boneNames, "骨骼", disabled, func() {
						if oldBone != se.selectedBone {
							se.weightVal = se.vertexWeight(n.Name, se.activeVert, se.selectedBone)
						}
					}).Style(style.Width(style.Percent(100)))
					box := ui.Box().Key("skel-overlay").Style(style.Width(style.Percent(100)), style.Height(196), style.Background(style.Palette.Background)).Draw(func(p *ui.Painter, r ui.Rect) {
						se.drawOverlay(p, r, n)
					})
					s.pointer(box, func(ev ui.PointerEvent) bool {
						return se.handlePointer(ev, n)
					})
					s.liveCaption(func() string {
						return fmt.Sprintf("顶点 %d · %s 权重 %.2f", se.activeVert, se.selectedBone, se.weightVal)
					})
					prevW := se.weightVal
					s.slider("skel-weight", &se.weightVal, 0, 1, "顶点权重").Style(style.Width(style.Percent(100)))
					if math.Abs(se.weightVal-prevW) > 1e-4 {
						se.setVertexWeight(n.Name, se.activeVert, se.selectedBone, se.weightVal)
					}
					ui.Row().Style(style.Gap(4)).Children(func() {
						s.button("skel-auto-w", "自动生成柔性权重", false).Disabled(disabled).OnClick(func() {
							defer s.refresh()
							if _, err := se.runAutoWeights(n.Name, n); err != nil {
								s.message = err.Error()
							} else {
								s.message = se.lastReport
							}
						})
						s.button("skel-reset", "重置骨骼姿态", false).Disabled(disabled).OnClick(func() {
							defer s.refresh()
							se.resetPose()
							s.message = "已重置骨骼姿态"
						})
					})
					ui.Row().Style(style.Gap(4)).Children(func() {
						s.button("skel-apply", "写入骨骼形变", false).Disabled(disabled).OnClick(func() {
							defer s.refresh()
							cs := se.applyPoseToRigChanges(n, e.key())
							if len(cs) == 0 {
								s.message = "无显著形变可写入（请先拖动骨骼末端并生成权重）"
							} else {
								e.changes = append(e.changes, cs...)
								s.message = fmt.Sprintf("已加入 %d 条骨骼形变修改", len(cs))
							}
						})
						s.button("skel-export", "导出骨骼 JSON…", false).Disabled(disabled).OnClick(func() {
							defer s.refresh()
							s.saveSkeletonFile(se)
						})
					})
				}
			case "挂点位置":
				for i, name := range []string{"横向", "纵向"} {
					s.liveCaption(func() string { return fmt.Sprintf("%s %.2f", name, e.point[i]) })
					s.slider(name, &e.point[i], e.original[i]-100, e.original[i]+100, name).Style(style.Width(style.Percent(100)))
				}
			case "替换遮罩":
				labels := []string{"清除遮罩"}
				for i, part := range e.nodes {
					if part.Type == "Part" && i != idx {
						labels = append(labels, e.labels[i])
					}
				}
				caption(fmt.Sprintf("当前 %d 个遮罩，应用时整组替换", len(n.Masks)))
				s.selectControl(&e.maskLabel, labels, "遮罩来源", disabled).Style(style.Width(style.Percent(100)))
				s.selectControl(&e.mode, []string{"Mask", "DodgeMask"}, "遮罩模式", disabled).Style(style.Width(style.Percent(100)))
			default:
				lo, hi := 0., 1.
				switch e.field {
				case "绘制顺序":
					lo, hi = n.Z-25, n.Z+25
				case "频率":
					lo, hi = .01, max(10, n.Frequency*2)
				case "重力":
					hi = max(2, n.Gravity*2)
				case "摆长":
					lo, hi = .01, max(100, n.Length*2)
				case "网格细分":
					lo, hi = 1, 32
				}
				s.liveCaption(func() string { return fmt.Sprintf("%s  %.3f", e.field, e.value) })
				s.slider("rig-value", &e.value, lo, hi, e.field).Style(style.Width(style.Percent(100)))
			}
			caption("调整后加入修改列表，另存时写入新模型。").Style(style.Wrap(true))
		})
	})
	ui.Row().Style(style.Gap(6)).Children(func() {
		s.button("add-change", "加入修改", false).Disabled(disabled).OnClick(func() {
			defer s.refresh()
			change, err := e.change()
			if err != nil {
				s.message = err.Error()
			} else {
				e.changes = append(e.changes, change)
				s.message = fmt.Sprintf("已加入 %s · %s", n.Name, e.field)
			}
		})
		s.button("undo-change", "撤销上项", false).Disabled(disabled || len(e.changes) == 0).OnClick(func() {
			defer s.refresh()
			e.changes = e.changes[:len(e.changes)-1]
			s.message = "已撤销上一项"
		})
	})
	s.button("save-inp", fmt.Sprintf("另存并预览 · %d 项", len(e.changes)), true).Disabled(disabled || len(e.changes) == 0).OnClick(func() {
		defer s.refresh()
		s.saveRig(v, e)
	})
}
