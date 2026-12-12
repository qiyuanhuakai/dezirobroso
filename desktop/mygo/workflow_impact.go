package main

import (
	"fmt"
	"strings"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *studio) workflowImpactPanel(id string, impact *pilot.WorkflowImpact, layers []pilot.Layer, expanded *bool) {
	if impact == nil {
		return
	}
	var summary []string
	if impact.LayoutChanged {
		summary = append(summary, "构图更新")
	}
	if impact.LayerStackChanged {
		summary = append(summary, "图层结构更新")
	}
	if len(impact.LayerLocks) != 0 {
		summary = append(summary, fmt.Sprintf("图层锁定状态 %d", len(impact.LayerLocks)))
	}
	if len(impact.Shapes) != 0 {
		summary = append(summary, fmt.Sprintf("形状 %d", len(impact.Shapes)))
	}
	unchanged := 0
	for _, stage := range impact.Stages {
		unchanged += stage.UnchangedMarks
		if len(stage.Marks) != 0 {
			summary = append(summary, fmt.Sprintf("%s %d", drawingStageLabel(stage.ID), len(stage.Marks)))
		}
	}
	if len(summary) == 0 {
		return
	}
	ui.Column().Key(id+"-impact").Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
		ui.Text("修改影响").Style(style.FontSize(13), style.FontWeight(style.Bold))
		caption(strings.Join(summary, " · ")).Style(style.Wrap(true))
		caption(fmt.Sprintf("沿用 %d 项绘制 · %d 个图层", unchanged, len(impact.UnchangedLayers))).Style(style.Wrap(true))
		label := "查看影响明细"
		if *expanded {
			label = "收起影响明细"
		}
		s.button(id+"-impact-toggle", label, *expanded).Style(style.Width(style.Percent(100))).OnClick(func() {
			defer s.refresh()
			*expanded = !*expanded
		})
		if *expanded {
			s.scroll(id+"-impact-details").Style(style.Height(160), style.Width(style.Percent(100))).Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					workflowImpactDetails(impact, layers)
				})
			})
		}
	})
}

func workflowImpactDetails(impact *pilot.WorkflowImpact, layers []pilot.Layer) {
	for _, shape := range impact.Shapes {
		property("形状"+impactChangeLabel(shape.Change), shape.ID)
	}
	for _, stage := range impact.Stages {
		if len(stage.Marks) == 0 {
			continue
		}
		ui.Text(drawingStageLabel(stage.ID)).Style(style.FontSize(12), style.FontWeight(style.Bold))
		for _, mark := range stage.Marks {
			ui.Text(mark.ID).Style(style.FontSize(12))
			caption(markImpactDetail(mark)).Style(style.Wrap(true))
		}
	}
	names := make(map[string]string, len(layers))
	for _, layer := range layers {
		names[layer.ID] = layer.Name
	}
	for _, state := range impact.LayerLocks {
		name := names[state.ID]
		if name == "" {
			name = state.ID
		}
		property(layerLockStatus(state.Locked), name)
	}
	unchanged := make([]string, 0, len(impact.UnchangedLayers))
	for _, id := range impact.UnchangedLayers {
		if name := names[id]; name != "" {
			unchanged = append(unchanged, name)
		} else {
			unchanged = append(unchanged, id)
		}
	}
	property("沿用图层", strings.Join(unchanged, "、"))
}

func drawingStageLabel(stage pilot.Stage) string {
	switch stage {
	case pilot.Lineart:
		return "线稿"
	case pilot.Base:
		return "底色"
	default:
		return "明暗"
	}
}

func impactChangeLabel(change string) string {
	switch change {
	case "added":
		return "新增"
	case "removed":
		return "移除"
	default:
		return "更新"
	}
}

func markImpactDetail(mark pilot.WorkflowMarkImpact) string {
	detail := []string{impactChangeLabel(mark.Change)}
	for _, reason := range mark.Reasons {
		switch reason {
		case "source_shape":
			detail = append(detail, strings.TrimSpace("轮廓输入 "+mark.SourceShape))
		case "clip_shape":
			detail = append(detail, strings.TrimSpace("遮罩输入 "+mark.ClipShape))
		case "geometry":
			detail = append(detail, "路径")
		case "clip":
			detail = append(detail, "裁切")
		case "color":
			detail = append(detail, "颜色")
		case "stroke":
			detail = append(detail, "线宽")
		case "brush":
			detail = append(detail, "笔刷")
		case "layer":
			detail = append(detail, "图层")
		case "stage":
			detail = append(detail, "阶段")
		}
	}
	if mark.Change == "updated" && !mark.FrozenChanged {
		detail = append(detail, "沿用已生成笔画")
	}
	return strings.Join(detail, " · ")
}
