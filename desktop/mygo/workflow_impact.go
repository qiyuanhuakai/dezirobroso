package main

import (
	"fmt"
	"strings"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo/ui"
)

func workflowImpactPanel(c *ui.Context, id string, impact *pilot.WorkflowImpact, layers []pilot.Layer, expanded *bool) {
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
	ui.Column(c.Key(id + "-impact")).WidthPercent(100).Gap(5).Children(func() {
		ui.Text(c, "修改影响").FontSize(13).Bold()
		caption(c, strings.Join(summary, " · ")).Wrap()
		caption(c, fmt.Sprintf("沿用 %d 项绘制 · %d 个图层", unchanged, len(impact.UnchangedLayers))).Wrap()
		label := "查看影响明细"
		if *expanded {
			label = "收起影响明细"
		}
		if button(c, id+"-impact-toggle", label, *expanded).WidthPercent(100).Clicked() {
			*expanded = !*expanded
		}
		if *expanded {
			ui.Scroll(c.Key(id + "-impact-details")).Height(160).WidthPercent(100).Children(func() {
				ui.Column(c).WidthPercent(100).Gap(6).Children(func() {
					workflowImpactDetails(c, impact, layers)
				})
			})
		}
	})
}

func workflowImpactDetails(c *ui.Context, impact *pilot.WorkflowImpact, layers []pilot.Layer) {
	for _, shape := range impact.Shapes {
		property(c, "形状"+impactChangeLabel(shape.Change), shape.ID)
	}
	for _, stage := range impact.Stages {
		if len(stage.Marks) == 0 {
			continue
		}
		ui.Text(c, drawingStageLabel(stage.ID)).FontSize(12).Bold()
		for _, mark := range stage.Marks {
			ui.Text(c, mark.ID).FontSize(12).Wrap()
			caption(c, markImpactDetail(mark)).Wrap()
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
		property(c, layerLockStatus(state.Locked), name)
	}
	unchanged := make([]string, 0, len(impact.UnchangedLayers))
	for _, id := range impact.UnchangedLayers {
		if name := names[id]; name != "" {
			unchanged = append(unchanged, name)
		} else {
			unchanged = append(unchanged, id)
		}
	}
	property(c, "沿用图层", strings.Join(unchanged, "、"))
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
