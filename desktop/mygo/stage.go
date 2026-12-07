package main

import (
	"bytes"
	"context"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pet"
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/pilot"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"image"
	"path/filepath"
	"time"
)

type stageModel struct {
	history  stageHistory
	shown    *image.RGBA
	model    *inochi.Model
	path     string
	renderer *inochi.Renderer
	bitmap   *ui.Bitmap
	poses    []inochi.Pose
}
type stageView struct {
	risk                                           int
	seeking                                        bool
	geometry                                       *inochi.SDKAudit
	mapping                                        bool
	assignments                                    []string
	editor                                         *rigPanel
	editing                                        bool
	actors                                         []*stageModel
	ctx                                            context.Context
	cancel                                         context.CancelFunc
	timer                                          *time.Timer
	inflight, playing, half, physics, mouse, reset bool
	values                                         [][2]float64
	timeline                                       inochi.Timeline
	frame                                          int
	start, last                                    time.Time
	zoom                                           float64
	canvas                                         ui.Rect
	message                                        string
}

func (v *stageView) resetValues() {
	v.values = make([][2]float64, len(v.actors[0].model.Parameters))
	for i, p := range v.actors[0].model.Parameters {
		v.values[i] = [2]float64{float64(p.Defaults[0]), float64(p.Defaults[1])}
	}
	v.reset = true
}
func (s *studio) closeStage() {
	if v := s.stage; v != nil {
		if v.timer != nil {
			v.timer.Stop()
		}
		v.cancel()
		s.stage = nil
		if !v.inflight {
			go closeActors(v.actors)
		}
	}
}
func closeActors(actors []*stageModel) {
	for _, a := range actors {
		a.renderer.Close()
	}
}

func (s *studio) stageDialog(kind string) {
	if s.window == nil || !s.canOpenAnimation() {
		return
	}
	s.opening = true
	window := s.window
	ext, title := "inp", "打开 Inochi2D 模型"
	if kind == "compare" {
		title = "选择右侧对照模型"
	}
	if kind == "timeline" {
		title, ext = "打开面捕或参数时间线", "json"
	}
	go func() {
		extensions := []string{ext}
		if ext == "inp" {
			extensions = append(extensions, "dzpet", "inx")
		}
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: title, Filters: []mygo.FileFilter{{Name: title, Extensions: extensions}}})
		window.Update(func() {
			s.opening = false
			if s.shut {
				return
			}
			if err != nil {
				s.message = err.Error()
				return
			}
			if len(paths) == 0 {
				return
			}
			if kind == "timeline" {
				s.loadStageTimeline(paths[0])
			} else {
				s.openStage(paths[0], kind == "compare")
			}
		})
	}()
}

func (s *studio) openStage(path string, compare bool) {
	s.loadStage(path, compare, func(context.Context) (*inochi.Model, error) { return petpack.Load(path) })
}

// Compile the exact displayed snapshot, even if the workspace head moves.
func (s *studio) previewProjectRig() {
	e := s.export
	rev, scale := e.source.snapshot.Revision, e.rasterScale()
	if rev.Rig == nil {
		return
	}
	path := filepath.Join(filepath.Dir(e.source.request.path), rev.ID+"-preview.inp")
	s.loadStage(path, false, func(ctx context.Context) (*inochi.Model, error) {
		var data bytes.Buffer
		if _, err := pilot.WriteInochiAtScale(ctx, &data, rev, *rev.Rig, scale, 1); err != nil {
			return nil, err
		}
		m, err := inochi.Decode(data.Bytes())
		if err != nil {
			return nil, err
		}
		roles, controls := petpack.FromRig(*rev.Rig)
		return m, petpack.Configure(m, roles, controls)
	})
}

func (s *studio) loadStage(path string, compare bool, load func(context.Context) (*inochi.Model, error)) {
	if !s.canOpenAnimation() || s.window == nil {
		return
	}
	s.stopAnimation()
	parent, window := s.stage, s.window
	if compare && (parent == nil || len(parent.actors) > 1) {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	if compare {
		cancel()
		ctx = parent.ctx
		cancel = func() {}
		parent.playing = false
	}
	s.outputBusy, s.outputCancel, s.message = true, cancel, ""
	var track inochi.Timeline
	if compare {
		track = parent.timeline
	}
	go func() {
		a := &stageModel{path: path}
		var err error
		a.model, err = load(ctx)
		if err == nil && len(track.Frames) > 0 {
			a.poses, err = a.model.Poses(track)
		}
		if err == nil {
			a.renderer, err = inochi.Start(ctx, a.model)
		}
		window.Update(func() {
			s.outputBusy, s.outputCancel = false, nil
			if s.shut || s.stage != parent || err != nil {
				cancel()
				if a.renderer != nil {
					go a.renderer.Close()
				}
				if err != nil {
					s.message = err.Error()
				}
				return
			}
			if compare {
				parent.actors = append(parent.actors, a)
				parent.reset = true
				return
			}
			s.closeStage()
			v := &stageView{actors: []*stageModel{a}, ctx: ctx, cancel: cancel, zoom: 1, half: s.export == nil, physics: true}
			s.stage = v
			v.resetValues()
			s.renderStage(v)
		})
	}()
}

func (s *studio) loadStageTimeline(path string) { s.loadMotion(path, false) }
func (s *studio) loadMotion(path string, idle bool) {
	v := s.stage
	if v == nil || len(v.actors) == 0 {
		return
	}
	roles := s.stage.actors[0].model.DesktopRoles
	if path == "" && s.stage.mapping {
		roles = s.stage.mappedRoles()
	}
	v.playing = false
	s.startRasterOperation()
	actors := append([]*stageModel(nil), v.actors...)
	go func() {
		var t inochi.Timeline
		var err error
		if path == "" {
			model := actors[0].model
			var mix pet.Mixer
			mix, err = pet.NewMixer(model, roles)
			if err == nil {
				if idle {
					t, err = mix.IdleTimeline()
				} else {
					t, err = mix.DemoTimeline()
				}
			}
		} else {
			t, err = inochi.ReadTimeline(path)
		}
		tracks := make([][]inochi.Pose, len(actors))
		if err == nil {
			for i, a := range actors {
				tracks[i], err = a.model.Poses(t)
				if err != nil {
					break
				}
			}
		}
		s.window.Update(func() {
			if !s.finishRasterOperation(err) || s.stage != v {
				return
			}
			for i, a := range actors {
				a.poses = tracks[i]
			}
			v.editing = false
			v.geometry = nil
			v.timeline = t
			v.frame = 0
			v.reset = true
			v.mouse = false
			v.start = time.Now()
			v.playing = true
		})
	}()
}

func (v *stageView) pose(a *stageModel) inochi.Pose {
	if len(a.poses) > 0 {
		return a.poses[v.frame]
	}
	out := inochi.Pose{}
	for i, p := range v.actors[0].model.Parameters {
		key := v.actors[0].model.Key(p)
		target, ok := a.model.Lookup(key)
		if !ok {
			continue
		}
		pair := target.Defaults
		for j, value := range v.values[i] {
			if j == 1 && (!target.Dual || !p.Dual) {
				continue
			}
			if p.Max[j] > p.Min[j] {
				ratio := (float32(value) - p.Min[j]) / (p.Max[j] - p.Min[j])
				pair[j] = max(target.Min[j], min(target.Max[j], target.Min[j]+ratio*(target.Max[j]-target.Min[j])))
			}
		}
		out[a.model.Key(target)] = pair
	}
	return out
}

func (s *studio) renderStage(v *stageView) {
	if s.stage != v || s.shut || v.inflight {
		return
	}
	now := time.Now()
	if v.playing {
		next := int(now.Sub(v.start).Seconds() * float64(v.timeline.FPS))
		if next >= len(v.timeline.Frames) && v.frame+4 >= len(v.timeline.Frames)-1 {
			next = len(v.timeline.Frames) - 1
			v.playing = false
		}
		v.frame = max(0, min(v.frame+4, next))
	}
	dt := min(.05, max(.001, now.Sub(v.last).Seconds()))
	if v.reset {
		dt = 1.0 / 60
	}
	v.last = now
	actors := append([]*stageModel(nil), v.actors...)
	jobs := make([]stageJob, len(actors))
	for i, a := range actors {
		jobs[i] = stageJob{poses: a.poses, fps: v.timeline.FPS, index: v.frame, view: inochi.Frame{Width: 720, Height: 780, Half: v.half, Delta: float32(dt), Zoom: float32(v.zoom), Pose: v.pose(a), NoPhysics: !v.physics, Reset: v.reset}}
	}
	v.reset = false
	v.inflight = true
	window := s.window
	go func() {
		var err error
		images := make([]*image.RGBA, len(actors))
		for i, a := range actors {
			images[i], err = a.evaluate(v.ctx, jobs[i])
			if err != nil {
				break
			}
		}
		window.Update(func() {
			v.inflight = false
			if s.shut || v != s.stage {
				go closeActors(actors)
				return
			}
			if err != nil {
				v.message = err.Error()
				v.playing = false
				return
			}
			ready := len(actors) == len(v.actors)
			for i, a := range actors {
				j := jobs[i]
				current := stageJob{view: inochi.Frame{Width: 720, Height: 780, Half: v.half, Zoom: float32(v.zoom), NoPhysics: !v.physics}, poses: a.poses, fps: v.timeline.FPS}
				ready = ready && images[i] != nil && j.key() == current.key() && j.index == v.frame
			}
			v.seeking = !ready && len(v.timeline.Frames) > 0
			if ready {
				for i, a := range actors {
					if a.shown == images[i] {
						continue
					}
					a.shown = images[i]
					if a.bitmap == nil {
						a.bitmap = ui.NewBitmap(images[i])
					} else {
						a.bitmap.Update(images[i])
					}
				}
			}
			delay := max(time.Millisecond, time.Second/60-time.Since(now))
			if !ready {
				delay = time.Millisecond
			} else if !v.playing && len(v.timeline.Frames) > 0 {
				delay = time.Second / 24
			}
			v.timer = time.AfterFunc(delay, func() { window.Update(func() { s.renderStage(v) }) })
		})
	}()
}

func (v *stageView) point(ev ui.InputEvent) bool {
	if !v.mouse || ev.Kind != ui.InputPointerMove || v.canvas.W <= 0 || v.canvas.H <= 0 {
		return false
	}
	dx := max(-1.0, min(1.0, float64(2*ev.X/v.canvas.W-1)))
	dy := max(-1.0, min(1.0, float64(2*ev.Y/v.canvas.H-1)))
	for i, p := range v.actors[0].model.Parameters {
		var x float64
		switch p.Name {
		case "GazeXY", "BowFollow":
			if p.Dual {
				v.values[i] = [2]float64{dx, dy}
			}
			continue
		case "GazeX":
			x = dx
		case "GazeY":
			x = dy
		case "头部左右", "Head Yaw", "HeadYaw", "ParamAngleX":
			x = dx
		case "头部俯仰", "Head Pitch", "HeadPitch", "ParamAngleY":
			x = -dy
		default:
			continue
		}
		v.values[i][0] = float64(p.Min[0]) + (x+1)*.5*float64(p.Max[0]-p.Min[0])
	}
	return true
}
func (s *studio) stageStrip(v *stageView) {
	v.playing = false
	window, t, m, focus := s.window, v.timeline, v.actors[0].model, v.frame+1
	f := inochi.Frame{Width: 720, Height: 780, Half: v.half, Zoom: float32(v.zoom), NoPhysics: !v.physics}
	ctx := s.startRasterOperation()
	go func() {
		dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: "选择连帧对照图保存位置", Directory: true})
		path := ""
		if err == nil && len(dirs) > 0 {
			path = filepath.Join(dirs[0], fmt.Sprintf("Inochi-%06d-%s.png", focus, time.Now().Format("20060102-150405.000")))
			_, err = inochi.RenderStrip(ctx, m, t, f, focus, image.Rect(0, 0, f.Width, f.Height), path)
		}
		window.Update(func() {
			if s.finishRasterOperation(err) && path != "" {
				s.message = "已保存连帧对照图 " + path
			}
		})
	}()
}

func (s *studio) stageExport(v *stageView) {
	v.playing = false
	t := v.timeline
	if len(t.Frames) == 0 {
		t = inochi.Timeline{FPS: 60, Frames: []inochi.Sample{{Pose: v.pose(v.actors[0])}}}
	}
	var other *inochi.Model
	if len(v.actors) > 1 {
		other = v.actors[1].model
	}
	f := inochi.Frame{Width: 1320, Height: 1440, Half: v.half, Zoom: float32(v.zoom), NoPhysics: !v.physics}
	window := s.window
	ctx := s.startRasterOperation()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: "选择透明 PNG 序列的保存位置", Directory: true})
		path := ""
		if err == nil && len(paths) > 0 {
			path = filepath.Join(paths[0], "Inochi-"+time.Now().Format("20060102-150405"))
			_, err = inochi.Capture(ctx, v.actors[0].model, other, t, f, path)
		}
		window.Update(func() {
			if s.finishRasterOperation(err) && path != "" {
				s.message = "已保存到 " + path
			}
		})
	}()
}

func (s *studio) stagePanel(c *ui.Context, v *stageView) {
	disabled := s.opening || s.outputBusy
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Height(56).WidthPercent(100).Background(c.Theme().Surface).Gap(8).PaddingX(14).AlignItems(ui.Center).Children(func() {
			if button(c, "stage-close", "返回", false).Disabled(disabled).Clicked() {
				s.closeStage()
				return
			}
			ui.Text(c, "Inochi2D").Bold().FontSize(17)
			ui.Spacer(c)
			if button(c, "stage-model", "打开 INP", false).Disabled(disabled).Clicked() {
				s.stageDialog("model")
			}
			if button(c, "stage-compare", "并排对照", len(v.actors) > 1).Disabled(disabled || len(v.actors) > 1).Clicked() {
				s.stageDialog("compare")
			}
			if len(v.actors) == 1 && v.actors[0].model.Actions != nil && button(c, "stage-demo", "桌宠动作", false).Disabled(disabled).Clicked() {
				s.loadStageTimeline("")
			}
			if len(v.actors) == 1 && v.actors[0].model.Actions != nil && button(c, "stage-idle", "待机", false).Disabled(disabled).Clicked() {
				s.loadMotion("", true)
			}
			if button(c, "stage-track", "载入回放", false).Disabled(disabled).Clicked() {
				s.stageDialog("timeline")
			}
			if button(c, "stage-export", "导出透明帧", true).Disabled(disabled).Clicked() {
				s.stageExport(v)
			}
			if s.outputBusy && button(c, "stage-cancel", "取消", false).Clicked() {
				s.outputCancel()
			}
			s.settingsButton(c)
		})
		ui.Row(c).Grow(1).MinHeight(0).WidthPercent(100).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).Grow(1).MinHeight(0).WidthPercent(100).AlignItems(ui.Stretch).Children(func() {
					for i, a := range v.actors {
						ui.Column(c.Key(fmt.Sprint("stage-actor", i))).Grow(1).Width(0).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
							name := a.model.Meta.Name
							if name == "" {
								name = filepath.Base(a.path)
							}
							caption(c, name+"  ·  "+a.model.Hash[:8]).Height(28).PaddingX(12)
							box := ui.Box(c.Key(fmt.Sprint("stage-canvas", i))).Grow(1).MinHeight(0).WidthPercent(100)
							if v.mouse {
								box.HandleInput(v.point)
							}
							box.Draw(func(p *ui.Painter, rect ui.Rect) {
								v.canvas = rect
								if a.bitmap == nil {
									return
								}
								doc, scale := documentRect(rect, image.Rect(0, 0, 720, 780), 1, ui.Point{})
								if scale > 0 {
									checker(p, doc, scale)
									p.Image(a.bitmap, doc, ui.FillBox)
								}
							})
						})
					}
				})
				ui.Row(c).Height(46).PaddingX(10).Gap(8).AlignItems(ui.Center).Children(func() {
					if button(c, "stage-full", "全身", !v.half).Clicked() {
						v.half = false
					}
					if button(c, "stage-half", "半身", v.half).Clicked() {
						v.half = true
					}
					viewKit(c).Slider(c.Key("stage-zoom"), &v.zoom, .5, 3, "取景缩放").Width(115)
					viewKit(c).Checkbox(c.Key("stage-physics"), &v.physics, "物理").Width(78)
					viewKit(c).Checkbox(c.Key("stage-mouse"), &v.mouse, "鼠标驱动").Width(112).Disabled(len(v.timeline.Frames) > 0)
				})
				if n := len(v.timeline.Frames); n > 0 {
					ui.Row(c).Height(44).Gap(8).PaddingX(10).AlignItems(ui.Center).Children(func() {
						title := "播放"
						if v.playing {
							title = "暂停"
						}
						if button(c, "stage-play", title, true).Clicked() {
							if !v.playing {
								if v.frame == n-1 {
									v.frame = 0
									v.reset = true
								}
								v.start = time.Now().Add(-time.Duration(float64(v.frame) * 1e9 / float64(v.timeline.FPS)))
							}
							v.playing = !v.playing
						}
						if button(c, "stage-prev", "前帧", false).Disabled(v.frame == 0).Clicked() {
							v.playing = false
							v.frame--
							v.reset = true
						}
						if button(c, "stage-next", "后帧", false).Disabled(v.frame >= n-1).Clicked() {
							v.playing = false
							v.frame++
						}
						caption(c, fmt.Sprintf("%d / %d · %.1f fps", v.frame+1, n, v.timeline.FPS))
						if button(c, "stage-unload", "手动调参", false).Disabled(disabled).Clicked() {
							v.playing = false
							v.geometry = nil
							v.timeline = inochi.Timeline{}
							for _, a := range v.actors {
								a.poses = nil
							}
							v.resetValues()
						}
					})
				}
			})
			ui.Column(c).Width(286).Background(c.Theme().Surface).Padding(12).Gap(8).AlignItems(ui.Stretch).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					if button(c, "toggle-parameters", "参数", !v.editing && !v.mapping).Clicked() {
						v.mapping = false
						v.editing = false
					}
					if button(c, "toggle-rig", "绑定编辑", v.editing).Disabled(disabled || len(v.timeline.Frames) > 0).Clicked() {
						v.mapping = false
						if v.editor == nil {
							var err error
							v.editor, err = newRigPanel(v.actors[0].model)
							if err != nil {
								s.message = err.Error()
							}
						}
						v.editing = v.editor != nil
						v.mouse = false
					}
					ui.Spacer(c)
					if button(c, "stage-reset", "复位", false).Clicked() {
						v.resetValues()
						v.zoom = 1
						v.frame = 0
						v.playing = false
					}
				})
				if len(v.actors) == 1 && v.actors[0].model.Actions == nil && !v.editing {
					if button(c, "map-inputs", "桌宠输入映射", v.mapping).Disabled(disabled).Clicked() {
						v.mapping = !v.mapping
					}
					if v.mapping {
						s.petMappings(c, v, disabled)
						return
					}
				}
				if v.editing {
					s.rigControls(c, v, v.editor, disabled)
					return
				}
				if len(v.timeline.Frames) > 0 && len(v.actors) == 1 {
					if button(c, "stage-strip", "导出当前帧前后九格图…", false).Disabled(disabled).Clicked() && s.window != nil {
						s.stageStrip(v)
					}
					s.geometryControls(c, v, disabled)
				}
				ui.Scroll(c.Key("stage-controls")).Grow(1).MinHeight(0).WidthPercent(100).Children(func() {
					ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
						for i, param := range v.actors[0].model.Parameters {
							for k := 0; k < 2; k++ {
								if (k == 1 && !param.Dual) || param.Max[k] <= param.Min[k] {
									continue
								}
								name := v.actors[0].model.Key(param)
								if param.Dual {
									name += []string{" X", " Y"}[k]
								}
								value := &v.values[i][k]
								if len(v.timeline.Frames) > 0 {
									tmp := float64(param.Defaults[k])
									if p, ok := v.actors[0].poses[v.frame][v.actors[0].model.Key(param)]; ok {
										tmp = float64(p[k])
									}
									value = &tmp
								}
								caption(c, fmt.Sprintf("%s    %+.2f", name, *value))
								viewKit(c).Slider(c.Key(fmt.Sprintf("stage-%d-%d", param.ID, k)), value, float64(param.Min[k]), float64(param.Max[k]), name).WidthPercent(100).Disabled(len(v.timeline.Frames) > 0)
							}
						}
					})
				})
			})
		})
		msg := "Inochi2D SDK 0.8.7  ·  本地预览"
		if s.message != "" {
			msg = s.message
		}
		if v.seeking {
			msg = fmt.Sprintf("正在按时间线重算到第 %d 帧…", v.frame+1)
		}
		if v.message != "" {
			msg = v.message
		}
		if s.outputBusy {
			msg = "正在处理…"
		}
		caption(c, msg).WidthPercent(100).PaddingX(12).Height(28)
	})
}
