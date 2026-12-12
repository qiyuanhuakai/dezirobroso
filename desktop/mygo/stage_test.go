package main

import (
	"context"
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petmotion"
	"github.com/egoist/mygo/ui"
	"testing"
)

func TestInochiPanel(t *testing.T) {
	for _, w := range []int{960, 1180} {
		s := newStudio()
		ctx, cancel := context.WithCancel(context.Background())
		m := &inochi.Model{Parameters: []inochi.Parameter{{Name: "头部左右", ID: 9, Min: inochi.Pair{-1, 0}, Max: inochi.Pair{1, 1}}}}
		v := &stageView{ctx: ctx, cancel: cancel, actors: []*stageModel{{model: m, path: "sample.inp"}}, physics: true, zoom: 1}
		m.Hash = "0123456789"
		m.Actions = &petmotion.Player{}
		v.resetValues()
		s.stage = v
		tester := ui.NewTester(s.view, float32(w), 620)
		if err := tester.Click("设置"); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
		if err := tester.Click("关闭设置"); err != nil {
			t.Fatal(err)
		}
		// Continue with an unmapped INP to exercise the mapping editor.
		m.Actions = nil
		s.refresh()
		tester.Frame()
		for _, label := range []string{"并排对照", "载入回放", "导出透明帧", "复位", "鼠标驱动"} {
			if !tester.HasText(label) {
				t.Fatal(label)
			}
		}
		for _, label := range []string{"半身", "鼠标驱动", "物理"} {
			if e := tester.Click(label); e != nil {
				t.Fatal(e)
			}
		}
		if !v.half || !v.mouse || v.physics {
			t.Fatal("stage controls")
		}
		v.canvas = ui.Rect{W: 500, H: 500}

		if !v.point(ui.PointerEvent{Kind: ui.PointerMove, X: 500, Y: 250}) || v.values[0][0] != 1 {
			t.Fatal("pointer input")
		}
		if e := tester.Click("复位"); e != nil || v.values[0][0] != 0 {
			t.Fatal("parameter reset", e)
		}
		if e := tester.Click("桌宠输入映射"); e != nil || !tester.HasText("另存桌宠包…") || !tester.HasText("预览动作") {
			t.Fatal("mapping controls", e)
		}
		if len(v.assignments) != 1 || len(v.mappedRoles()) != 0 {
			t.Fatal("unexpected initial mapping")
		}
		v.assignments[0] = "头部左右"
		if v.mappedRoles()["头部左右"] != "HeadYaw" {
			t.Fatal("wrong mapping")
		}
		if e := tester.Click("参数"); e != nil || v.mapping {
			t.Fatal("cannot leave mapping panel", e)
		}
		v.timeline = inochi.Timeline{FPS: 30, Frames: []inochi.Sample{{Pose: inochi.Pose{}}}}
		v.actors[0].poses = []inochi.Pose{{}}
		v.geometry = &inochi.SDKAudit{Frames: 1, Parts: 1, Triangles: 2}
		tester = ui.NewTester(s.view, float32(w), 620)
		if !tester.HasText("导出当前帧前后九格图…") || !tester.HasText("审核回放网格") || !tester.HasText("采样帧未发现局部翻折。") {
			t.Fatal("missing playback mesh review")
		}
		if e := tester.Click("手动调参"); e != nil || tester.HasText("导出当前帧前后九格图…") || tester.HasText("审核回放网格") {
			t.Fatal("stale geometry review after timeline unload", e)
		}
		cancel()
	}
}
