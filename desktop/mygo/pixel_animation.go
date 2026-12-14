package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type studioAnimation struct {
	canvas        ui.Element
	sound         *audio.Player
	soundMuted    bool
	soundError    bool
	path          string
	animation     *pilot.PixelAnimation
	bitmap        *ui.Bitmap
	action        int
	frame         int
	slot          int
	order         []int
	cycle         int
	playing       bool
	timer         *time.Timer
	ticket        uint64
	start         time.Time
	duration      time.Duration
	endAt         time.Duration
	endSlot       int
	frameTime     time.Duration
	finished      bool
	durationDraft string
	timeDraft     string
	selectingClip bool
	clipFrom      string
	clipTo        string
	clip          *pilot.PixelAction
	compareStep   int
	compareBitmap *ui.Bitmap
	comparison    pilot.PixelFrameDifference
	review        *animationReview
	joining       bool
	sequence      []pilot.PixelSequenceSegment
}

func (v *studioAnimation) current() pilot.PixelAction {
	if v.clip != nil {
		return *v.clip
	}
	return v.animation.Actions[v.action]
}

func (v *studioAnimation) show(frame int) {
	if v.bitmap != nil && v.frame == frame {
		return
	}
	v.frame = frame
	v.durationDraft = strconv.Itoa(v.animation.Frames[frame].DurationMS)
	img := rasterPreviewPixels(v.animation.FrameImage(frame))
	if v.bitmap == nil {
		v.bitmap = ui.NewBitmap(img)
	} else {
		v.bitmap.Update(img)
	}
}

func (v *studioAnimation) applyTiming() error {
	duration, err := strconv.Atoi(strings.TrimSpace(v.durationDraft))
	if err != nil {
		return errors.New("请输入整数毫秒。")
	}
	if err := v.animation.SetFrameTimings([]pilot.PixelFrameTiming{{Frame: v.frame + 1, DurationMS: duration}}); err != nil {
		return err
	}
	v.selectSlot(v.slot)
	v.durationDraft = strconv.Itoa(duration)
	return nil
}

func (v *studioAnimation) pause() {
	if v.timer != nil {
		v.timer.Stop()
		v.timer = nil
	}
	v.ticket++
	v.playing = false
	if v.sound != nil {
		v.sound.Pause()
	}
}

func (v *studioAnimation) playSound(frame int, within time.Duration) {
	action := v.current()
	if len(v.animation.Soundtrack) == 0 || v.soundMuted || v.soundError ||
		(action.Direction != "" && action.Direction != "forward") {
		return
	}
	if v.sound == nil {
		var err error
		v.sound, err = audio.OpenStream(bytes.NewReader(v.animation.Soundtrack))
		if err != nil {
			v.soundError = true
			return
		}
	}
	within += time.Duration(v.animation.FrameStartMS(frame)) * time.Millisecond
	if duration := v.sound.Duration(); duration > 0 && within >= duration {
		v.sound.Pause()
		return
	}
	v.sound.Seek(within)
	v.sound.Play()
}

func (v *studioAnimation) selectAction(action int) {
	v.action, v.selectingClip, v.clip = action, false, nil
	v.resetPlayback()
}

func (v *studioAnimation) selectStory() {
	v.selectingClip = false
	v.clip = &pilot.PixelAction{Name: "整部短片", To: len(v.animation.Frames) - 1}
	v.resetPlayback()
}

func (v *studioAnimation) beginClip() {
	v.pause()
	action := v.current()
	v.selectingClip = true
	v.clipFrom = strconv.Itoa(action.From + 1)
	v.clipTo = strconv.Itoa(action.To + 1)
}

func (v *studioAnimation) applyClip() error {
	first, firstErr := strconv.Atoi(strings.TrimSpace(v.clipFrom))
	last, lastErr := strconv.Atoi(strings.TrimSpace(v.clipTo))
	if firstErr != nil || lastErr != nil {
		return errors.New("起始帧和结束帧都须填写整数。")
	}
	action, err := v.animation.FrameRange(first, last)
	if err != nil {
		return err
	}
	v.clip = &action
	v.clipFrom, v.clipTo = strconv.Itoa(first), strconv.Itoa(last)
	v.resetPlayback()
	return nil
}

func (v *studioAnimation) clipReady() bool {
	return v.clip != nil && strings.TrimSpace(v.clipFrom) == strconv.Itoa(v.clip.From+1) &&
		strings.TrimSpace(v.clipTo) == strconv.Itoa(v.clip.To+1)
}

func (v *studioAnimation) resetPlayback() {
	v.pause()
	v.finished, v.frameTime = false, 0
	v.cycle = 0
	v.order = v.current().PlaybackFrames()
	v.showSlot(0)
}

func (v *studioAnimation) selectSlot(slot int) {
	v.pause()
	v.finished, v.frameTime = false, 0
	v.cycle = 0
	v.showSlot(min(max(slot, 0), len(v.order)-1))
}

func (v *studioAnimation) gotoSourceFrame(frame int) {
	if !slices.Contains(v.order, frame) {
		for i, action := range v.animation.Actions {
			if action.From <= frame && frame <= action.To {
				v.selectAction(i)
				break
			}
		}
	}
	if slot := slices.Index(v.order, frame); slot >= 0 {
		v.selectSlot(slot)
	}
}

func (v *studioAnimation) seekSourceTime() error {
	value := strings.TrimSpace(v.timeDraft)
	minutes, seconds := 0, value
	if prefix, tail, ok := strings.Cut(value, ":"); ok {
		m, err := strconv.Atoi(prefix)
		if err != nil || m < 0 {
			return errors.New("请输入秒数或 分:秒，例如 46.72 或 00:46.72。")
		}
		minutes, seconds = m, tail
	}
	s, err := strconv.ParseFloat(seconds, 64)
	if err != nil || s < 0 || math.IsNaN(s) || math.IsInf(s, 0) || strings.Contains(value, ":") && s >= 60 {
		return errors.New("请输入秒数或 分:秒，例如 46.72 或 00:46.72。")
	}
	target := math.Round((float64(minutes)*60 + s) * 1000)
	if target >= float64(v.animation.FrameStartMS(len(v.animation.Frames))) {
		return errors.New("定位时间须在原稿时长内。")
	}
	var end int64
	for frame, item := range v.animation.Frames {
		end += int64(item.DurationMS)
		if target < float64(end) {
			v.gotoSourceFrame(frame)
			return nil
		}
	}
	return errors.New("定位时间须在原稿时长内。")
}

func (v *studioAnimation) showSlot(slot int) {
	v.slot = slot
	v.show(v.order[slot])
}

func (v *studioAnimation) comparisonFrame(step int) (int, bool) {
	if step == 0 || len(v.order) < 2 {
		return 0, false
	}
	slot := v.slot + step
	if v.current().Loop {
		slot = (slot + len(v.order)) % len(v.order)
	}
	if slot < 0 || slot >= len(v.order) {
		return 0, false
	}
	return v.order[slot], true
}

func (v *studioAnimation) frameComparison() (*ui.Bitmap, pilot.PixelFrameDifference) {
	frame, ok := v.comparisonFrame(v.compareStep)
	if r := v.review; r != nil && r.before > 0 && r.after == v.frame+1 && !r.hideDifference {
		frame, ok = r.before-1, true
	}
	if !ok || v.playing {
		return nil, pilot.PixelFrameDifference{}
	}
	if v.compareBitmap != nil && v.comparison.Reference == frame+1 && v.comparison.Current == v.frame+1 {
		return v.compareBitmap, v.comparison
	}
	overlay, stats, err := v.animation.CompareFrames(frame+1, v.frame+1)
	if err != nil {
		return nil, pilot.PixelFrameDifference{}
	}
	img := rasterPreviewPixels(overlay)
	if v.compareBitmap == nil {
		v.compareBitmap = ui.NewBitmap(img)
	} else {
		v.compareBitmap.Update(img)
	}
	v.comparison = stats
	return v.compareBitmap, stats
}

func (v *studioAnimation) play(now time.Time) {
	if v.finished {
		v.showSlot(0)
		v.frameTime = 0
		v.cycle = 0
	}
	startOffset := time.Duration(0)
	v.duration = 0
	for i, frame := range v.order {
		hold := time.Duration(v.animation.Frames[frame].DurationMS) * time.Millisecond
		if i < v.slot {
			startOffset += hold
		}
		v.duration += hold
	}
	passes, finalSlots := v.current().PlaybackPasses()
	v.endAt, v.endSlot = v.duration*time.Duration(passes), len(v.order)-1
	if finalSlots > 0 {
		v.endSlot = finalSlots - 1
		for _, frame := range v.order[:finalSlots] {
			v.endAt += time.Duration(v.animation.Frames[frame].DurationMS) * time.Millisecond
		}
	}
	v.start = now.Add(-startOffset - v.frameTime - time.Duration(v.cycle)*v.duration)
	v.playing, v.finished = true, false
	v.playSound(v.frame, v.frameTime)
}

// tick derives the display frame from elapsed time, so a late window refresh
// does not slow the action or shift its next loop boundary.
func (v *studioAnimation) tick(now time.Time) time.Duration {
	elapsed := max(0, now.Sub(v.start))
	if !v.current().Loop && elapsed >= v.endAt {
		v.showSlot(v.endSlot)
		v.pause()
		v.finished = true
		return 0
	}
	previousCycle := v.cycle
	v.cycle = int(elapsed / v.duration)
	elapsed %= v.duration
	for i, frame := range v.order {
		hold := time.Duration(v.animation.Frames[frame].DurationMS) * time.Millisecond
		if elapsed < hold {
			v.showSlot(i)
			v.frameTime = elapsed
			if previousCycle != v.cycle {
				v.playSound(frame, elapsed)
			}
			return hold - elapsed
		}
		elapsed -= hold
	}
	return 0
}

func (s *studio) stopAnimation() {
	if s.animation != nil {
		s.animation.pause()
		if s.animation.sound != nil {
			s.animation.sound.Close()
			s.animation.sound = nil
		}
	}
}

func (s *studio) scheduleAnimationTick(view *studioAnimation, delay time.Duration) {
	window := s.window
	if window == nil || !view.playing {
		return
	}
	ticket := view.ticket
	view.timer = time.AfterFunc(max(12*time.Millisecond, delay), func() {
		window.Update(func() {
			if !s.shut && s.animation == view && view.playing && ticket == view.ticket {
				s.scheduleAnimationTick(view, view.tick(time.Now()))
				if view.playing {
					view.canvas.Repaint()
					s.refreshFrame()
				} else {
					s.refresh()
				}
			}
		})
	})
}

func (s *studio) canOpenAnimation() bool {
	return !s.shut && !s.busy && !s.opening && !s.outputBusy && s.edit == nil && s.restore == nil
}

func (s *studio) chooseAnimation() {
	window := s.window
	if window == nil || !s.canOpenAnimation() {
		return
	}
	s.stopAnimation()
	s.opening = true
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: "打开像素动画",
			Filters: []mygo.FileFilter{{Name: "Aseprite 与工作台动画", Extensions: []string{"aseprite", "ase", "json"}}},
		})
		window.Update(func() {
			defer s.refresh()
			if s.shut {
				return
			}
			s.opening = false
			if err != nil {
				s.message = err.Error()
			} else if len(paths) > 0 {
				s.openAnimation(paths[0])
			}
		})
	}()
}

func (s *studio) openAnimation(path string) {
	window := s.window
	if window == nil || !s.canOpenAnimation() {
		return
	}
	s.stopAnimation()
	s.closeReplay()
	ctx := s.startRasterOperation()
	go func() {
		model, err := pilot.OpenPixelAnimation(ctx, path)
		window.Update(func() {
			defer s.refresh()
			if !s.finishRasterOperation(err) {
				return
			}
			s.showAnimation(path, model)
		})
	}()
}

func (s *studio) showAnimation(path string, model *pilot.PixelAnimation) {
	s.frame, s.bitmap, s.export, s.reference, s.diagnostics, s.raster = nil, nil, nil, nil, nil, nil
	s.request = viewRequest{}
	s.animation = &studioAnimation{path: path, animation: model}
	if model.Scene {
		s.animation.selectStory()
	} else {
		s.animation.selectAction(0)
	}
}

func animationVideoSuffix(action string) string {
	action = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, action)
	// Keep the suggestion short even when the action tag is long.
	for i := range action {
		if i >= 48 {
			action = action[:i]
			break
		}
	}
	action = strings.Trim(strings.TrimSpace(action), ".- ")
	if action == "" {
		return "-animation"
	}
	return "-" + action
}

func (s *studio) saveAnimationFrameProject() {
	v, window := s.animation, s.window
	if v == nil || window == nil || s.outputBusy || s.opening {
		return
	}
	v.pause()
	frame := v.frame + 1
	stem := strings.TrimSuffix(v.path, filepath.Ext(v.path))
	title := fmt.Sprintf("%s · 第 %d 帧", filepath.Base(stem), frame)
	ctx := s.startRasterOperation()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: window, Title: "另存当前帧为像素工程", DefaultPath: fmt.Sprintf("%s-frame-%d.dezirobroso", stem, frame),
			Filters: []mygo.FileFilter{{Name: "像素工程目录", Extensions: []string{"dezirobroso"}}},
		})
		if err == nil && path != "" {
			_, err = workspace.ImportPixelFrameProject(ctx, v.animation, frame, 1, title, path)
			if errors.Is(err, os.ErrExist) {
				err = errors.New("目标已存在。请选择一个新的工程名。")
			}
		}
		window.Update(func() {
			defer s.refresh()
			if s.finishRasterOperation(err) && path != "" {
				s.open(path, "")
			}
		})
	}()
}

func (s *studio) replaceAnimationFrame() {
	v, window := s.animation, s.window
	if v == nil || window == nil || s.outputBusy || s.opening || !pilot.IsAsepriteFile(v.path) {
		return
	}
	v.pause()
	frame := v.frame + 1
	ctx := s.startRasterOperation()
	go func() {
		var path string
		drawings, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: "选择已修好的像素工程目录", Directory: true,
		})
		if err == nil && len(drawings) != 0 {
			stem := strings.TrimSuffix(v.path, filepath.Ext(v.path))
			path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent: window, Title: "保存修帧后的动画副本", DefaultPath: fmt.Sprintf("%s-frame-%d-edited.aseprite", stem, frame),
				Filters: []mygo.FileFilter{{Name: "Aseprite 动画副本", Extensions: []string{"aseprite"}}},
			})
			if err == nil && path != "" {
				if filepath.Ext(path) == "" {
					path += ".aseprite"
				}
				_, err = workspace.ExportPixelFrameCopy(ctx, v.animation, frame, workspace.Store{Dir: drawings[0]}, "", path)
				if errors.Is(err, os.ErrExist) {
					err = errors.New("目标已存在。请选择一个新文件名。")
				}
			}
		}
		window.Update(func() {
			defer s.refresh()
			if s.finishRasterOperation(err) && path != "" {
				s.message = "已保存 " + filepath.Base(path)
			}
		})
	}()
}

func (s *studio) exportAnimation(format string, allFrames bool) {
	v, window := s.animation, s.window
	if v == nil || window == nil || s.outputBusy || s.opening {
		return
	}
	v.pause()
	action := v.current()
	exportClip := format == "mp4" && !allFrames && v.selectingClip
	if exportClip && !v.clipReady() {
		return
	}
	ctx := s.startRasterOperation()
	go func() {
		name, ext, suffix := "Aseprite 动画", "aseprite", "-animation"
		switch format {
		case "spritesheet":
			name, ext = "动作图集 PNG", "png"
		case "mp4":
			name, ext, suffix = "当前动作 MP4", "mp4", animationVideoSuffix(action.Name)
			if allFrames {
				name, suffix = "全部帧 MP4", "-all-frames"
			} else if exportClip {
				name, suffix = "片段 MP4", fmt.Sprintf("-frames-%d-%d", action.From+1, action.To+1)
			}
		}
		suggested := strings.TrimSuffix(v.path, filepath.Ext(v.path)) + suffix + "." + ext
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: window, Title: "导出" + name, DefaultPath: suggested,
			Filters: []mygo.FileFilter{{Name: name, Extensions: []string{ext}}},
		})
		if err == nil && path != "" {
			if filepath.Ext(path) == "" {
				path += "." + ext
			}
			switch {
			case allFrames:
				_, err = workspace.ExportPixelTimelineVideo(ctx, v.animation, path)
			case exportClip:
				_, err = workspace.ExportPixelFrameRangeVideo(ctx, v.animation, action.From+1, action.To+1, path)
			case format == "mp4":
				_, err = workspace.ExportPixelVideo(ctx, v.animation, action.Name, path)
			default:
				_, err = workspace.ExportPixelAnimation(ctx, v.animation, format, path)
			}
			if errors.Is(err, os.ErrExist) {
				err = errors.New("目标文件已存在。请选择一个新文件名。")
			}
		}
		window.Update(func() {
			defer s.refresh()
			if s.finishRasterOperation(err) && path != "" {
				s.message = "已导出 " + filepath.Base(path)
				if format == "spritesheet" {
					s.message += " 和同名帧时序 JSON"
				}
			}
		})
	}()
}

func (v *studioAnimation) addSequenceSegment() {
	action := v.current()
	segment := pilot.PixelSequenceSegment{Action: action.Name}
	if v.selectingClip {
		segment = pilot.PixelSequenceSegment{FrameRange: []int{action.From + 1, action.To + 1}}
	}
	v.sequence = append(v.sequence, segment)
}

func (s *studio) saveAnimationSequence() {
	v, window := s.animation, s.window
	if v == nil || window == nil || s.outputBusy || s.opening || len(v.sequence) == 0 {
		return
	}
	v.pause()
	segments := slices.Clone(v.sequence)
	ctx := s.startRasterOperation()
	go func() {
		assembled, _, err := v.animation.JoinSequence(ctx, "拼接动作", segments)
		var path string
		if err == nil {
			stem := strings.TrimSuffix(v.path, filepath.Ext(v.path))
			path, err = mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent: window, Title: "保存拼接动画", DefaultPath: stem + "-sequence.aseprite",
				Filters: []mygo.FileFilter{{Name: "Aseprite 动画", Extensions: []string{"aseprite"}}},
			})
		}
		if err == nil && path != "" {
			if filepath.Ext(path) == "" {
				path += ".aseprite"
			}
			_, err = workspace.ExportPixelAnimation(ctx, assembled, "aseprite", path)
			if errors.Is(err, os.ErrExist) {
				err = errors.New("目标文件已存在。请选择一个新文件名。")
			}
		}
		window.Update(func() {
			defer s.refresh()
			if s.finishRasterOperation(err) && path != "" {
				s.openAnimation(path)
			}
		})
	}()
}

func (s *studio) animationSequence(v *studioAnimation, disabled bool) {
	ui.Row().Style(style.Gap(6)).Children(func() {
		s.button("animation-add-segment", "加入当前段", false).
			Disabled(func() bool {
				s.fields.Get()
				return disabled || len(v.sequence) >= 512 || v.selectingClip && !v.clipReady()
			}).OnClick(func() {
			defer s.refresh()
			v.addSequenceSegment()
		})
		s.button("animation-close-sequence", "返回帧列表", false).Disabled(disabled).OnClick(func() {
			defer s.refresh()
			v.joining = false
		})
	})
	s.scroll("animation-sequence-list").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
		ui.Column().Style(style.Align(style.Stretch), style.Gap(6)).Children(func() {
			if len(v.sequence) == 0 {
				caption("选动作或截取片段，再加入。").Style(style.Wrap(true))
			}
			for i, segment := range v.sequence {
				name := segment.Action
				if len(segment.FrameRange) == 2 {
					name = fmt.Sprintf("第 %d–%d 帧", segment.FrameRange[0], segment.FrameRange[1])
				}
				caption(fmt.Sprintf("%d. %s", i+1, name)).Style(style.Wrap(true))
				changed := false
				ui.Row().Style(style.Gap(5)).Children(func() {
					s.button(fmt.Sprintf("sequence-up-%d", i), "上移", false).Disabled(disabled || i == 0).OnClick(func() {
						defer s.refresh()
						v.sequence[i-1], v.sequence[i] = v.sequence[i], v.sequence[i-1]
						changed = true
					})
					s.button(fmt.Sprintf("sequence-down-%d", i), "下移", false).
						Disabled(disabled || i+1 == len(v.sequence)).OnClick(func() {
						defer s.refresh()
						v.sequence[i+1], v.sequence[i] = v.sequence[i], v.sequence[i+1]
						changed = true
					})
					s.button(fmt.Sprintf("sequence-remove-%d", i), "移除", false).Disabled(disabled).OnClick(func() {
						defer s.refresh()
						v.sequence = slices.Delete(v.sequence, i, i+1)
						changed = true
					})
				})
				if changed {
					break
				}
			}
		})
	})
	s.button("animation-save-sequence", "保存并打开拼接动画", true).
		Disabled(disabled || len(v.sequence) == 0).OnClick(func() {
		defer s.refresh()
		s.saveAnimationSequence()
	})
}

func (s *studio) animationSelection(v *studioAnimation, disabled bool) {
	if v.selectingClip {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			caption("从")
			s.textField("animation-clip-from", &v.clipFrom, "起始帧").Style(style.Grow(1), style.MinWidth(0), style.Height(32)).Disabled(disabled)
			caption("到")
			s.textField("animation-clip-to", &v.clipTo, "结束帧").Style(style.Grow(1), style.MinWidth(0), style.Height(32)).Disabled(disabled)
		})
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			s.button("apply-animation-clip", "预览片段", true).Disabled(disabled).OnClick(func() {
				defer s.refresh()
				s.message = ""
				if err := v.applyClip(); err != nil {
					s.message = err.Error()
				}
			})
			s.button("cancel-animation-clip", "返回动作", false).Disabled(disabled).OnClick(func() {
				defer s.refresh()
				v.selectAction(v.action)
				s.message = ""
			})
		})
		return
	}
	names := make([]string, 0, len(v.animation.Actions)+1)
	if v.animation.Scene {
		names = append(names, "整部短片")
	}
	for _, action := range v.animation.Actions {
		names = append(names, action.Name)
	}
	selected := v.current().Name
	s.selectControl(&selected, names, "动作", disabled, func() {
		if selected != v.current().Name {
			if v.animation.Scene && selected == "整部短片" {
				v.selectStory()
			} else {
				for i, action := range v.animation.Actions {
					if selected == action.Name {
						v.selectAction(i)
						break
					}
				}
			}
		}
	}).Style(style.Width(style.Percent(100)))

	s.button("select-animation-clip", "截取片段", false).Disabled(disabled).OnClick(func() {
		defer s.refresh()
		v.beginClip()
		s.message = ""
	})
}

func (s *studio) animationView() {
	v := s.animation
	model := v.animation
	disabled := s.busy || s.opening || s.outputBusy
	ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100)), style.Align(style.Stretch)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Stretch)).Children(func() {
			canvas := ui.Box().Key("animation-canvas").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100)))
			if r := v.review; r != nil && r.picking && !disabled && !v.playing {
				s.pointer(canvas.Style(style.Cursor(style.CursorCrosshair)), func(ev ui.PointerEvent) bool { return r.pick(ev, v.frame) })
			}
			v.canvas = canvas
			canvas.Draw(func(p *ui.Painter, viewport ui.Rect) {
				doc, scale := documentRect(viewport, image.Rectangle{Max: model.Size}, 1, ui.Point{})
				if scale > 0 {
					if pixelScale := float32(math.Floor(float64(scale))); pixelScale >= 1 {
						scale = pixelScale
						doc.W, doc.H = float32(model.Size.X)*scale, float32(model.Size.Y)*scale
						doc.X = float32(math.Round(float64(viewport.X + (viewport.W-doc.W)/2)))
						doc.Y = float32(math.Round(float64(viewport.Y + (viewport.H-doc.H)/2)))
					}
					checker(p, doc, scale)
					bitmap := v.bitmap
					if comparison, _ := v.frameComparison(); comparison != nil {
						bitmap = comparison
					}
					p.Image(bitmap, doc, ui.FillBox)
					if r := v.review; r != nil {
						r.draw(p, doc, scale, v.frame)
					}
				}
			})
			ui.Row().Style(style.Height(48), style.Padding(0, 12), style.Gap(8), style.Align(style.Center), s.chrome()).Children(func() {
				s.button("animation-back", "上一帧", false).Disabled(func() bool { s.frameUI.Get(); return disabled || v.slot == 0 }).OnClick(func() {
					defer s.refresh()
					v.selectSlot(v.slot - 1)
				})
				label := "播放"
				if v.playing {
					label = "暂停"
				}
				s.button("animation-play", label, true).Disabled(disabled).OnClick(func() {
					defer s.refresh()
					if v.playing {
						v.tick(time.Now())
						v.pause()
					} else {
						now := time.Now()
						v.play(now)
						s.scheduleAnimationTick(v, v.tick(now))
					}
				})
				s.button("animation-next", "下一帧", false).Disabled(func() bool { s.frameUI.Get(); return disabled || v.slot == len(v.order)-1 }).OnClick(func() {
					defer s.refresh()
					v.selectSlot(v.slot + 1)
				})
				s.liveCaption(func() string {
					return fmt.Sprintf("%d / %d 帧 · %d ms", v.slot+1, len(v.order), model.Frames[v.frame].DurationMS)
				})
				for _, choice := range []struct {
					step  int
					label string
				}{{-1, "对照前帧"}, {1, "对照后帧"}} {
					selected := v.compareStep == choice.step
					_, hasFrame := v.comparisonFrame(choice.step)
					s.button(fmt.Sprintf("animation-compare-%d", choice.step), choice.label, selected).
						Disabled(disabled || v.playing || v.review != nil || !hasFrame && !selected).OnClick(func() {
						defer s.refresh()
						v.compareStep = choice.step
						if selected {
							v.compareStep = 0
						}
					})
				}
			})
			if model.Scene || len(model.Frames) > 60 {
				ui.Row().Style(style.Height(40), style.Padding(0, 12, 0, 12), style.Gap(8), style.Align(style.Center), s.chrome()).Children(func() {
					s.liveCaption(func() string { return pixelTimecode(model.FrameStartMS(v.frame)) })
					s.textField("animation-source-time", &v.timeDraft, "秒或 分:秒").Style(style.Width(127)).Style(style.Height(30)).Disabled(disabled)
					s.button("animation-seek-time", "定位", false).Disabled(disabled).OnClick(func() {
						defer s.refresh()
						s.message = ""
						if err := v.seekSourceTime(); err != nil {
							s.message = err.Error()
						}
					})
				})
			}
			if overlay, stats := v.frameComparison(); overlay != nil {
				s.animationComparisonLegend(stats)
			}
		})
		ui.Box().Style(style.Width(1), style.Background(style.Palette.Border))
		ui.Column().Style(style.Width(278), style.MinHeight(0), style.Align(style.Stretch), style.Gap(8), style.Padding(12, 10), s.chrome()).Children(func() {
			ui.Text(filepath.Base(v.path)).Style(style.FontWeight(style.Bold))
			caption(fmt.Sprintf("%d × %d px · %d 层 · %d 帧", model.Size.X, model.Size.Y, len(model.Layers), len(model.Frames)))
			if v.review != nil {
				s.animationReviewPanel(v, disabled)
				return
			}
			s.button("animation-review", "动作体检", false).Disabled(disabled).OnClick(func() {
				defer s.refresh()
				v.pause()
				v.compareStep = 0
				s.message = ""
				v.review = newAnimationReview(model.Layers)
			})
			s.animationSelection(v, disabled)
			if v.joining {
				s.animationSequence(v, disabled)
				if s.message != "" {
					caption(s.message).Style(style.Wrap(true))
				}
				return
			}
			action := v.current()
			mode := "单次播放"
			if v.selectingClip {
				mode = "使用原稿帧号"
				if v.clip != nil {
					mode = "片段 · " + action.Name
				}
			} else if action.Loop {
				mode = "循环播放"
			} else if action.Repeat > 1 {
				mode = fmt.Sprintf("重复 %d 次", action.Repeat)
			}
			caption(mode)
			if len(model.Soundtrack) != 0 {
				ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
					if v.soundError {
						caption("无法预览声音")
						return
					}
					muted := v.soundMuted
					s.toggle("scene-audio-mute", &muted, "静音预览", func() {
						if muted != v.soundMuted {
							v.soundMuted = muted
							if muted && v.sound != nil {
								v.sound.Pause()
							}
							if !muted && v.playing {
								v.playSound(v.frame, v.frameTime)
							}
						}
					}).Style(style.Width(130))

				})
			}
			s.liveCaption(func() string {
				return fmt.Sprintf("原稿第 %d 帧 · %s", v.frame+1, pixelTimecode(model.FrameStartMS(v.frame)))
			})
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				editingDisabled := disabled || v.playing
				ui.DynamicOn(func() string { s.frameUI.Get(); return v.durationDraft }, func(_ string) {
					s.textField("animation-duration", &v.durationDraft, "帧时长（毫秒）").Style(style.Grow(1), style.MinWidth(0), style.Height(32)).Disabled(editingDisabled)
				})
				current := strconv.Itoa(model.Frames[v.frame].DurationMS)
				s.button("apply-animation-duration", "应用时长", false).
					Disabled(func() bool { s.fields.Get(); return editingDisabled || strings.TrimSpace(v.durationDraft) == current }).OnClick(func() {
					defer s.refresh()
					s.message = ""
					if err := v.applyTiming(); err != nil {
						s.message = err.Error()
					}
				})
			})
			s.scroll("animation-frames").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
				ui.Column().Style(style.Align(style.Stretch), style.Width(style.Percent(100)), style.Gap(4)).Children(func() {
					for i, frame := range v.order {
						label := fmt.Sprintf("%02d  %s · %d ms", i+1, model.Frames[frame].Pose, model.Frames[frame].DurationMS)
						ui.DynamicOn(func() bool { s.frameUI.Get(); return i == v.slot }, func(active bool) {
							s.button(fmt.Sprintf("animation-frame-%d", i), label, active).Disabled(disabled).OnClick(func() {
								defer s.refresh()
								v.selectSlot(i)
							})
						})
					}
				})
			})
			videoLabel := "导出当前动作 MP4"
			if v.selectingClip {
				videoLabel = "导出片段 MP4"
			}
			s.button("animation-video", videoLabel, true).
				Disabled(func() bool { s.fields.Get(); return disabled || v.selectingClip && !v.clipReady() }).OnClick(func() {
				defer s.refresh()
				s.exportAnimation("mp4", false)
			})
			s.button("animation-video-all", "导出全部帧 MP4", false).Disabled(disabled).OnClick(func() {
				defer s.refresh()
				s.exportAnimation("mp4", true)
			})
			s.button("animation-join", "拼接动作", false).Disabled(disabled).OnClick(func() {
				defer s.refresh()
				v.pause()
				v.joining = true
			})
			asepriteLabel := "导出分层 Aseprite"
			if pilot.IsAsepriteFile(v.path) {
				asepriteLabel = "另存 Aseprite"
			}
			s.button("animation-aseprite", asepriteLabel, false).Disabled(disabled).OnClick(func() {
				defer s.refresh()
				s.exportAnimation("aseprite", false)
			})
			s.button("animation-frame-project", "另存当前帧为像素工程", false).
				Disabled(disabled || v.playing).OnClick(func() {
				defer s.refresh()
				s.saveAnimationFrameProject()
			})
			if pilot.IsAsepriteFile(v.path) {
				s.button("animation-frame-replace", "替换当前帧并另存动画", false).
					Disabled(disabled || v.playing).OnClick(func() {
					defer s.refresh()
					s.replaceAnimationFrame()
				})
			}
			s.button("animation-sheet", "导出 PNG 图集 + 时序 JSON", false).Disabled(disabled).OnClick(func() {
				defer s.refresh()
				s.exportAnimation("spritesheet", false)
			})
			if s.message != "" {
				caption(s.message).Style(style.Wrap(true))
			}
		})
	})
}

func pixelTimecode(ms int64) string {
	return fmt.Sprintf("%02d:%02d.%03d", ms/60000, ms/1000%60, ms%1000)
}

func (s *studio) animationComparisonLegend(stats pilot.PixelFrameDifference) {
	ui.Row().Style(style.Height(30), style.Padding(0, 12), style.Gap(12), style.Align(style.Center), s.chrome()).Children(func() {
		caption(fmt.Sprintf("对照原稿第 %d 帧", stats.Reference))
		if stats.Total() == 0 {
			caption("两帧画面相同")
			return
		}
		for _, entry := range []struct {
			count int
			name  string
			color style.Color
		}{{stats.Added, "新增", style.Hex("#6be7bb")}, {stats.Removed, "消失", style.Hex("#f9819d")},
			{stats.Changed, "颜色或透明度变化", style.Hex("#ffd071")}} {
			if entry.count > 0 {
				ui.Textf("%s %d 格", entry.name, entry.count).Style(style.FontSize(12), style.TextColor(entry.color))
			}
		}
	})
}
