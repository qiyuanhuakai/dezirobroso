package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/ui"
)

func TestStudioContinuityFindsAndOpensTransition(t *testing.T) {
	dir := t.TempDir()
	for i, name := range []string{"first.png", "second.png"} {
		img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		for y := 0; y < 8; y++ {
			for x := 0; x < 8; x++ {
				img.SetNRGBA(x, y, color.NRGBA{R: byte(100 + i*85), A: 255})
			}
		}
		var data bytes.Buffer
		if err := png.Encode(&data, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	timeline := `{
		"format":"dezirobroso-pixel-scene-v1","size":[8,8],"layers":["背景"],
		"poses":{
			"first":{"背景":{"png":"first.png","at":[0,0]}},
			"second":{"背景":{"png":"second.png","at":[0,0]}}
		},
		"actions":[
			{"name":"原镜头","loop":false,"frames":[{"pose":"first","duration_ms":100},{"pose":"first","duration_ms":80}]},
			{"name":"下一镜头","loop":false,"frames":[{"pose":"second","duration_ms":100}]}
		]
	}`
	path := filepath.Join(dir, "scene.json")
	if err := os.WriteFile(path, []byte(timeline), 0600); err != nil {
		t.Fatal(err)
	}
	model, err := pilot.OpenPixelAnimation(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	s.showAnimation(path, model)
	tester := ui.NewTester(s.view, 960, 560)
	for _, label := range []string{"动作体检", "检查方式", "分镜连续性", "检查分镜交界", "检查连续性", "00:00.180 · 第 3 帧"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	v := s.animation
	if overlay, diff := v.frameComparison(); overlay == nil || diff.Reference != 2 || diff.Current != 3 {
		t.Fatalf("expected the two original frames around the edit: %+v", diff)
	}
	for _, label := range []string{"查看原画", "返回动画", "秒或 分:秒"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	tester.Type("0.1")
	if err := tester.Click("定位"); err != nil {
		t.Fatal(err)
	}
	if v.frame != 1 {
		t.Fatalf("wanted second source frame at 100 ms; got %d", v.frame+1)
	}
}

func TestStudioPixelAnimationUsesActionClockAndFrameControls(t *testing.T) {
	dir := t.TempDir()
	for i, name := range []string{"stand.png", "reach.png"} {
		path := filepath.Join(dir, name)
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewNRGBA(image.Rect(0, 0, 8, 10))
		img.SetNRGBA(2+i, 4, color.NRGBA{R: 215, G: 100, B: 180, A: 255})
		err = png.Encode(file, img)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatalf("write pixel fixture: %v, %v", err, closeErr)
		}
	}
	const timeline = `{
		"format":"dezirobroso-pixel-animation-v1","size":[8,10],"layers":["角色"],
		"poses":{"stand":{"角色":"stand.png"},"reach":{"角色":"reach.png"}},
		"actions":[
			{"name":"踏步","frames":[{"pose":"stand","duration_ms":100},{"pose":"reach","duration_ms":300}]},
			{"name":"挥手","loop":false,"frames":[{"pose":"reach","duration_ms":200},{"pose":"stand","duration_ms":90}]}
		]
	}`
	path := filepath.Join(dir, "timeline.json")
	if err := os.WriteFile(path, []byte(timeline), 0644); err != nil {
		t.Fatal(err)
	}
	model, err := pilot.OpenPixelAnimation(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	studio := newStudio()
	studio.showAnimation(path, model)
	view := studio.animation
	start := time.Unix(123, 0)
	view.play(start)
	if shift := view.tick(start.Add(450 * time.Millisecond)); view.frame != 0 || shift != 50*time.Millisecond {
		t.Fatalf("late tick lost the action's clock: frame=%d, next=%v", view.frame, shift)
	}
	view.pause()
	resume := start.Add(time.Second)
	view.play(resume)
	if shift := view.tick(resume.Add(51 * time.Millisecond)); view.frame != 1 || shift != 299*time.Millisecond {
		t.Fatalf("pause lost the position inside the frame: frame=%d, next=%v", view.frame, shift)
	}
	view.pause()
	tester := ui.NewTester(studio.view, 1160, 760)
	for _, label := range []string{"动作", "挥手", "下一帧"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if view.frame != 3 || !tester.HasText("2 / 2 帧 · 90 ms") {
		t.Fatalf("frame navigation did not follow the selected action: %d", view.frame)
	}
	view.selectSlot(0)
	view.play(start)
	view.tick(start.Add(time.Second))
	if view.playing || !view.finished || view.frame != 3 {
		t.Fatal("the single-play action must finish on its final frame")
	}
	view.play(resume)
	if view.frame != 2 {
		t.Fatal("replaying a finished action must return to its first frame")
	}
	view.pause()
	var ase bytes.Buffer
	if err := model.WriteAseprite(t.Context(), &ase); err != nil {
		t.Fatal(err)
	}
	asePath := filepath.Join(dir, "桃花.aseprite")
	if err := os.WriteFile(asePath, ase.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	imported, err := pilot.OpenPixelAnimation(t.Context(), asePath)
	if err != nil {
		t.Fatal(err)
	}
	studio.showAnimation(asePath, imported)
	tester = ui.NewTester(studio.view, 1160, 760)
	if !tester.HasText("桃花.aseprite") || !tester.HasText("打开像素动画") || !tester.HasText("导出当前动作 MP4") ||
		!tester.HasText("导出全部帧 MP4") || !tester.HasText("另存 Aseprite") || !tester.HasText("另存当前帧为像素工程") ||
		!tester.HasText("替换当前帧并另存动画") {
		t.Fatal("the Aseprite file must open in the animation view with the video export control")
	}
	for _, duration := range []string{"0", "175"} {
		if err := tester.Click("帧时长（毫秒）"); err != nil {
			t.Fatal(err)
		}
		tester.Key(ui.Cmd, ui.KeyA)
		tester.Type(duration)
		if err := tester.Click("应用时长"); err != nil {
			t.Fatal(err)
		}
		if duration == "0" && imported.Frames[0].DurationMS != 100 {
			t.Fatal("applying an invalid duration changed the frame")
		}
	}
	if imported.Frames[0].DurationMS != 175 || !tester.HasText("1 / 2 帧 · 175 ms") {
		t.Fatal("the new duration must be visible in the selected frame")
	}
	studio.animation.play(start)
	if next := studio.animation.tick(start.Add(150 * time.Millisecond)); studio.animation.frame != 0 || next != 25*time.Millisecond {
		t.Fatalf("playback ignored the retimed frame: frame=%d, next=%v", studio.animation.frame, next)
	}
	studio.stopAnimation()

	if err := tester.Click("截取片段"); err != nil {
		t.Fatal(err)
	}
	typeFrame := func(label, value string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Key(ui.Cmd, ui.KeyA)
		tester.Type(value)
	}
	typeFrame("起始帧", "4")
	if err := tester.Click("预览片段"); err != nil {
		t.Fatal(err)
	}
	if studio.animation.clip != nil || !tester.HasText("请选择 1–4 内的起止帧，起始帧须小于或等于结束帧。") {
		t.Fatalf("an inverted range must leave the preview unchanged: draft=%q:%q clip=%+v message=%q",
			studio.animation.clipFrom, studio.animation.clipTo, studio.animation.clip, studio.message)
	}
	typeFrame("起始帧", "2")
	typeFrame("结束帧", "4")
	if err := tester.Click("预览片段"); err != nil {
		t.Fatal(err)
	}
	selected := studio.animation
	if !tester.HasText("导出片段 MP4") || !selected.clipReady() || selected.frame != 1 || len(selected.order) != 3 {
		t.Fatal("the clip must start at frame 2 and include the two frames in the next action")
	}
	selected.play(start)
	if next := selected.tick(start.Add(301 * time.Millisecond)); selected.frame != 2 || next != 199*time.Millisecond {
		t.Fatalf("the clip must play across the source action boundary: frame=%d next=%v", selected.frame, next)
	}
	selected.tick(start.Add(590 * time.Millisecond))
	if !selected.finished || selected.frame != 3 {
		t.Fatal("the clip must stop after the last frame's original hold")
	}
	if err := tester.Click("返回动作"); err != nil {
		t.Fatal(err)
	}
	if selected.clip != nil || selected.frame != 0 || selected.current().Name != "踏步" ||
		len(imported.Actions) != 2 || !tester.HasText("导出当前动作 MP4") {
		t.Fatal("closing the temporary clip must restore the source action")
	}
	if err := tester.Click("对照前帧"); err != nil {
		t.Fatal(err)
	}
	if bitmap, diff := selected.frameComparison(); bitmap == nil || diff.Reference != 2 || diff.Current != 1 ||
		diff.Added != 1 || diff.Removed != 1 || !tester.HasText("对照原稿第 2 帧") {
		t.Fatalf("the looping action must compare its first frame to its last: %+v", diff)
	}
	selected.play(start)
	if bitmap, _ := selected.frameComparison(); bitmap != nil {
		t.Fatal("playback should display clean frames")
	}
	selected.pause()
	for _, label := range []string{"动作", "挥手", "对照后帧"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if bitmap, diff := selected.frameComparison(); bitmap == nil || diff.Reference != 4 || diff.Current != 3 {
		t.Fatalf("comparison should follow the selected action's order: %+v", diff)
	}
	selected.selectSlot(1)
	if bitmap, _ := selected.frameComparison(); bitmap != nil {
		t.Fatal("a single-play action should end without a wraparound reference")
	}
	for _, label := range []string{"拼接动作", "加入当前段", "动作", "踏步", "加入当前段"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if !tester.HasText("1. 挥手") || !tester.HasText("2. 踏步") || !tester.HasText("保存并打开拼接动画") {
		t.Fatal("the sequence list should keep both chosen segments in order")
	}
	sequence, indices, err := selected.animation.JoinSequence(t.Context(), "预览", selected.sequence)
	if err != nil || len(indices) != 4 || indices[0] != 3 || indices[2] != 1 ||
		sequence.Frames[2].DurationMS != 175 {
		t.Fatalf("sequence did not retain the selected order or edited timing: %v, %v", indices, err)
	}
}
