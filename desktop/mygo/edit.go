package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"slices"
	"strconv"
	"strings"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type studioEdit struct {
	base           *frame
	externalName   string
	layerLock      bool
	object         pilot.ScopedObject
	color          string
	strokeWidth    *string
	translation    *translationDraft
	scaling        *scalingDraft
	path           *pathDraft
	region         regionSelection
	pending        bool
	conflicted     bool
	message        string
	candidate      *editCandidate
	bitmap         *ui.Bitmap
	diffBitmap     *ui.Bitmap
	beforeLocal    *ui.Bitmap
	afterLocal     *ui.Bitmap
	localReview    *localReferenceReview
	showLocal      bool
	showDiff       bool
	referenceFocus bool
	impactExpanded bool
}

type editCandidate struct {
	proposal              workspace.Proposal
	after, overlay        *image.NRGBA
	beforeCrop, afterCrop *image.NRGBA
	diff                  pilot.PixelDiff
	impact                pilot.WorkflowImpact
	reference             *editReferenceImpact
}

type editJob struct {
	base         *frame
	request      workspace.Request
	proposalPath string
	commit       *workspace.Proposal
	reference    *image.NRGBA
}

type editResult struct {
	candidate *editCandidate
	receipt   *workspace.Receipt
	accepted  frame
}

func (job editJob) run(ctx context.Context) (editResult, error) {
	store := workspace.Store{Dir: job.base.request.path}
	if job.commit != nil {
		receipt, _, err := store.Commit(ctx, *job.commit)
		if err != nil {
			return editResult{}, err
		}
		view, err := loadFrame(ctx, viewRequest{path: job.base.request.path, mode: "full"})
		return editResult{receipt: &receipt, accepted: view}, err
	}

	var proposal workspace.Proposal
	var err error
	if job.proposalPath != "" {
		proposal, err = readReviewProposal(job.proposalPath)
	} else {
		proposal, err = store.Preview(ctx, job.request)
	}
	if err != nil {
		return editResult{}, err
	}
	if job.proposalPath != "" && proposal.Request.ProjectID != job.base.head.ProjectID {
		return editResult{}, errors.New("E_PROJECT_ID: proposal belongs to a different project")
	}
	if proposal.Base != job.base.snapshot.Ref {
		return editResult{}, fmt.Errorf("E_REVISION_CONFLICT: preview base differs from displayed snapshot")
	}
	if job.proposalPath != "" {
		if err := store.CheckProposal(ctx, proposal); err != nil {
			return editResult{}, err
		}
	}
	impact, err := pilot.InspectWorkflowImpact(job.base.snapshot.Revision, proposal.Candidate)
	if err != nil {
		return editResult{}, err
	}
	before := job.base.image
	if job.base.request.mode != "full" || job.base.request.scope.ID != "" {
		before, err = pilot.RenderContext(ctx, job.base.snapshot.Revision, "full", "")
		if err != nil {
			return editResult{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return editResult{}, err
	}
	after, err := pilot.RenderContext(ctx, proposal.Candidate, "full", "")
	if err != nil {
		return editResult{}, err
	}
	overlay, changes, err := pilot.CompareImagesContext(ctx, before, after)
	if err != nil {
		return editResult{}, err
	}
	candidate := &editCandidate{proposal: proposal, after: after, overlay: overlay, diff: changes, impact: impact}
	if changes.Changed != 0 {
		x, y, w, h := changes.Bounds[0], changes.Bounds[1], changes.Bounds[2], changes.Bounds[3]
		area := image.Rect(x, y, x+w, y+h)
		crop := area.Inset(-12).Intersect(before.Bounds())
		candidate.beforeCrop, candidate.afterCrop = cropImage(before, crop), cropImage(after, crop)
		if job.reference != nil {
			review, err := pilot.BuildReferenceEditReview(ctx, job.reference, before, after, area, crop)
			if err != nil {
				return editResult{}, err
			}
			images := [3]*image.NRGBA{cropImage(job.reference, crop), candidate.beforeCrop, candidate.afterCrop}
			candidate.reference = &editReferenceImpact{source: job.reference, crop: crop, review: review, images: images}
			for i, img := range images {
				candidate.reference.storedImages[i] = opaquePixels(img)
			}
		}
	}
	return editResult{candidate: candidate}, nil
}

func cropImage(src *image.NRGBA, rect image.Rectangle) *image.NRGBA {
	crop := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(crop, crop.Bounds(), src, rect.Min, draw.Src)
	return crop
}

func (s *studio) canEdit(object pilot.ScopedObject, operation string) bool {
	return s.edit == nil && s.restore == nil && !s.pickArmed && !s.shut && !s.busy && !s.outputBusy && !s.opening && !s.referenceLoading &&
		s.frame != nil && s.frame.request == s.request && s.frame.snapshot.Ref == s.frame.head.Current &&
		!object.ReferenceOnly && slices.Contains(object.EditOps, operation)
}

func (s *studio) previewEdit() {
	edit := s.edit
	if edit == nil || edit.pending || edit.candidate != nil || edit.conflicted || edit.region.choosing || edit.choosingScaleOrigin() {
		return
	}
	op := workspace.EditOperation{PartID: edit.object.ID}
	if edit.path != nil {
		if edit.path.drag != nil {
			return
		}
		path := edit.path.commands.String()
		if path == edit.path.initial {
			edit.message = "请先拖动轮廓节点或控制点。"
			return
		}
		op.Op = "set_path"
		op.Path = &workspace.PathEdit{Target: "shape", Value: path}
	} else if edit.strokeWidth != nil {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(*edit.strokeWidth), 32)
		width := float32(parsed)
		if err != nil || !(width > 0 && width <= pilot.MaxStrokeWidth) {
			edit.message = fmt.Sprintf("请输入大于 0 且不超过 %d 的像素线宽。", pilot.MaxStrokeWidth)
			return
		}
		if width == edit.object.StrokeWidth {
			edit.message = "请输入不同的线宽。"
			return
		}
		op.Op, op.StrokeWidth = "set_stroke_width", &width
	} else if edit.translation != nil {
		move, err := edit.translation.offset(edit.object.Kind)
		if err != nil {
			edit.message = err.Error()
			return
		}
		op.Op, op.Translation = "translate_path", &move
	} else if edit.scaling != nil {
		scale, err := edit.scaling.parameters(edit.object.Kind)
		if err != nil {
			edit.message = err.Error()
			return
		}
		op.Op, op.Scaling = "scale_path", &scale
	} else {
		entered := strings.TrimSpace(edit.color)
		rgb, err := hex.DecodeString(strings.TrimPrefix(entered, "#"))
		if err != nil || len(rgb) != 3 {
			edit.message = "请输入六位 RGB 色值，例如 #527A91。"
			return
		}
		if strings.EqualFold("#"+hex.EncodeToString(rgb), edit.object.Color) {
			edit.message = "请输入不同的颜色。"
			return
		}
		op.Op, op.Slot = "set_material_rgb", string(edit.object.Stage)
		op.RGB = []int{int(rgb[0]), int(rgb[1]), int(rgb[2])}
	}
	base := edit.base
	request := workspace.Request{
		ProtocolVersion: "0.1", RequestID: "studio-" + rand.Text(), ProjectID: base.head.ProjectID,
		BaseRevision: base.snapshot.Ref.Number, AllowedWriteIDs: edit.object.WriteIDs,
		Ops: []workspace.EditOperation{op},
	}
	if area := edit.region.area; !area.Empty() {
		request.PixelGuard = &workspace.PixelGuard{
			BaseRevisionSHA256: base.snapshot.Ref.Blob, RenderProfile: base.snapshot.Revision.Profile,
			AllowedRect: &[4]int{area.Min.X, area.Min.Y, area.Dx(), area.Dy()},
		}
	}
	edit.pending, edit.message, edit.region.outside = true, "", pilot.PixelDiff{}
	s.startEditPreview(editJob{base: base, request: request})
}

func (s *studio) startEditPreview(job editJob) {
	if ref := s.reference; ref != nil && ref.target == job.base.referenceTarget() {
		job.reference = ref.pixels
	}
	s.enqueue(renderJob{edit: &job})
}

func (s *studio) commitEdit() {
	edit := s.edit
	if edit == nil || edit.pending || edit.candidate == nil || edit.conflicted {
		return
	}
	edit.pending, edit.message = true, ""
	s.enqueue(renderJob{edit: &editJob{base: edit.base, commit: &edit.candidate.proposal}})
}

func (s *studio) publishEdit(generation uint64, result editResult, err error) {
	edit := s.edit
	if s.shut || generation != s.generation || edit == nil {
		return
	}
	edit.pending = false
	if result.receipt != nil {
		s.edit, s.isolated = nil, false
		if err != nil {
			s.load(viewRequest{path: edit.base.request.path, mode: "full"})
		} else {
			s.request = result.accepted.request
			s.publish(generation, result.accepted, nil)
		}
		s.message = fmt.Sprintf("已提交 r%03d", result.receipt.Revision)
		return
	}
	if err != nil {
		edit.message = err.Error()
		var violation *workspace.PixelGuardViolation
		if errors.As(err, &violation) {
			edit.region.outside = violation.Report.Outside
			edit.message = fmt.Sprintf("有 %d 个像素超出允许区。调整修改或重新框选后再预览。", edit.region.outside.Changed)
		}
		if strings.HasPrefix(edit.message, "E_REVISION_CONFLICT") || strings.HasPrefix(edit.message, "E_PROJECT_ID") {
			edit.conflicted = true
			switch {
			case edit.externalName != "" && strings.HasPrefix(edit.message, "E_PROJECT_ID"):
				edit.message = "候选属于另一个工程。请先打开对应工程。"
			case edit.externalName != "":
				edit.message = "候选基线与当前版本不同。请刷新并重新生成候选。"
			default:
				edit.message = "工程版本已更新。请关闭编辑并刷新后重试。"
			}
		}
		if strings.HasPrefix(edit.message, "E_LAYER_LOCKED") {
			edit.message = "候选触及已锁定图层。" + strings.TrimPrefix(edit.message, "E_LAYER_LOCKED:")
		}
		return
	}
	candidate := result.candidate
	edit.candidate = candidate
	if edit.externalName != "" && candidate.proposal.PixelGuard != nil {
		if r := candidate.proposal.PixelGuard.Constraint.AllowedRect; r != nil {
			edit.region.area = image.Rect(r[0], r[1], r[0]+r[2], r[1]+r[3])
		}
	}
	if ref := s.activeReference(); ref != nil && (ref.mode == referenceImage || ref.mode == referenceSplit && ref.divider >= 1) {
		ref.mode, ref.divider = referenceSplit, .5
	}
	edit.bitmap, edit.diffBitmap = ui.NewBitmap(candidate.after), ui.NewBitmap(candidate.overlay)
	if candidate.beforeCrop != nil {
		edit.beforeLocal, edit.afterLocal = ui.NewBitmap(candidate.beforeCrop), ui.NewBitmap(candidate.afterCrop)
	}
	if ref := candidate.reference; ref != nil {
		edit.localReview = newLocalReferenceReview(ref, edit.beforeLocal, edit.afterLocal)
	}
}

func (s *studio) editInspector() {
	edit := s.edit
	colorLabel := paintColorLabel(edit.object.Stage)
	title, subject, adjust := "修改"+colorLabel, "绘制操作", "调整色值"
	if edit.externalName != "" {
		title, subject = "审阅候选", "候选文件"
	} else if edit.layerLock {
		title, subject = "更改图层锁定状态", "绘画图层"
	} else if edit.path != nil {
		title, subject, adjust = "修改轮廓", "共享形状", "继续改形"
	} else if edit.strokeWidth != nil {
		title, adjust = "修改线宽", "调整线宽"
	} else if edit.translation != nil {
		title, adjust = translationTitle(edit.object), "调整偏移"
	} else if edit.scaling != nil {
		title, adjust = scalingTitle(edit.object), "调整缩放"
	}
	if edit.object.Kind == "shape" {
		subject = "共享形状"
	}
	ui.Text(title).Style(style.FontSize(17), style.FontWeight(style.Bold))
	s.scroll("edit-inspector").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Align(style.Stretch), style.Gap(10)).Children(func() {
			name := edit.object.ID
			if edit.externalName != "" {
				name = edit.externalName
			} else if edit.layerLock {
				name = edit.object.Name
				if name == "" {
					name = edit.object.ID
				}
			}
			property(subject, name)
			if edit.strokeWidth != nil {
				property("原线宽", fmt.Sprint(edit.object.StrokeWidth)+" px")
			} else if edit.translation == nil && edit.scaling == nil {
				property("原色", edit.object.Color)
			}
			if (edit.externalName != "" || edit.layerLock) && edit.candidate == nil {
				if edit.pending {
					caption("正在核对候选…").Style(style.Wrap(true))
				}
			} else if candidate := edit.candidate; candidate == nil {
				switch {
				case edit.path != nil:
					caption("拖动方形节点调整轮廓，拖动圆点调整曲线弧度。").Style(style.Wrap(true))
					property("关联绘制", fmt.Sprint(len(edit.object.Uses)))
				case edit.strokeWidth != nil:
					caption("新线宽（px）")
					s.textField("new-stroke-width", edit.strokeWidth, "新线宽输入框").Style(style.Width(style.Percent(100))).Style(style.Height(32)).Disabled(edit.pending || edit.conflicted || edit.region.choosing).OnChange(func() { edit.region.outside, edit.message = pilot.PixelDiff{}, "" })
				case edit.translation != nil:
					s.translationInputs(edit)
				case edit.scaling != nil:
					s.scalingInputs(edit)
				default:
					caption("新" + colorLabel)
					s.textField("new-color", &edit.color, "新"+colorLabel+"输入框").Placeholder("#527A91").Style(style.Width(style.Percent(100))).Style(style.Height(32)).Disabled(edit.pending || edit.conflicted || edit.region.choosing).OnChange(func() { edit.region.outside, edit.message = pilot.PixelDiff{}, "" })
				}
				s.button("preview-edit", "预览修改", true).
					Disabled(edit.pending || edit.conflicted || edit.region.choosing || edit.choosingScaleOrigin()).OnClick(func() {
					defer s.refresh()
					s.previewEdit()
				})
			} else {
				if edit.strokeWidth != nil {
					property("新线宽", fmt.Sprint(*candidate.proposal.Request.Ops[0].StrokeWidth)+" px")
				} else if edit.translation != nil {
					offset := candidate.proposal.Request.Ops[0].Translation
					property("偏移", fmt.Sprintf("水平 %g px · 垂直 %g px", offset.DX, offset.DY))
				} else if edit.scaling != nil {
					scale := candidate.proposal.Request.Ops[0].Scaling
					property("固定点", fmt.Sprintf("(%g, %g) px", scale.OriginX, scale.OriginY))
					property("缩放倍率", fmt.Sprintf("横向 %g · 纵向 %g", scale.ScaleX, scale.ScaleY))
				} else if edit.path == nil && edit.externalName == "" && !edit.layerLock {
					property("新"+colorLabel, strings.TrimSpace(edit.color))
				}
				property("候选版本", edit.base.snapshot.Revision.ID+" → "+candidate.proposal.Candidate.ID)
				property("候选摘要", candidate.proposal.CandidateDigest[:12])
				if edit.layerLock {
					property("提交后的状态", layerLockStatus(*candidate.proposal.Request.Ops[0].Locked))
				}
				s.referenceImpactPanel(edit)
				s.workflowImpactPanel("edit", &candidate.impact, candidate.proposal.Candidate.Layers, &edit.impactExpanded)
				if edit.externalName != "" {
					ops := candidate.proposal.Request.Ops
					if len(ops) == 1 && ops[0].Op == "set_material_rgb" {
						rgb := ops[0].RGB
						property("新颜色", fmt.Sprintf("#%02X%02X%02X", rgb[0], rgb[1], rgb[2]))
					}
					if change := candidate.proposal.Candidate.Edit; change != nil {
						property("运动部件变更", strings.Join(change.MotionPartIDs, "、"))
						if change.MotionOrderChanged {
							caption("运动部件顺序已调整。").Style(style.Wrap(true))
						}
					}
				}
				if candidate.proposal.PixelGuard != nil {
					property("像素检查", "允许区外无变化")
					if edit.externalName != "" {
						property("允许遮罩", candidate.proposal.PixelGuard.Constraint.AllowedMaskShapeID)
					}
				} else if edit.externalName != "" {
					property("像素保护", "候选未指定保护区")
				}
				if edit.beforeLocal != nil {
					ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
						localPreview("修改前", edit.beforeLocal)
						localPreview("修改后", edit.afterLocal)
					})
				} else {
					caption("当前合成图没有可见像素变化。").Style(style.Wrap(true))
				}
			}
			if area := edit.region.area; !area.Empty() {
				property("允许区域", fmt.Sprintf("(%d, %d) · %d × %d px", area.Min.X, area.Min.Y, area.Dx(), area.Dy()))
			}
			if edit.region.choosing {
				caption("在画布上拖出允许变化的矩形。").Style(style.Wrap(true))
			}
			if edit.message != "" {
				ui.Text(edit.message).Style(style.FontSize(12), style.TextColor(s.feedbackInk("#a72e27", "#ffb3a7")))
			}
		})
	})
	if edit.candidate != nil {
		s.button("commit-edit", "提交修改", true).Disabled(edit.pending || edit.conflicted).OnClick(func() {
			defer s.refresh()
			s.commitEdit()
		})
		if edit.externalName == "" && !edit.layerLock {
			s.button("adjust-edit", adjust, false).Disabled(edit.pending || edit.conflicted).OnClick(func() {
				defer s.refresh()
				edit.candidate, edit.bitmap, edit.diffBitmap = nil, nil, nil
				edit.beforeLocal, edit.afterLocal, edit.showDiff, edit.message = nil, nil, false, ""
				edit.impactExpanded, edit.referenceFocus = false, false
				edit.localReview, edit.showLocal = nil, false
			})
		}
	}
	closeLabel := "关闭编辑"
	if edit.externalName != "" {
		closeLabel = "关闭审阅"
	}
	s.button("close-edit", closeLabel, false).Disabled(edit.pending).OnClick(func() {
		defer s.refresh()
		s.edit = nil
	})
}

func paintColorLabel(stage pilot.Stage) string {
	switch stage {
	case pilot.Lineart:
		return "线稿颜色"
	case pilot.Shade:
		return "明暗颜色"
	default:
		return "底色"
	}
}

func localPreview(label string, bitmap *ui.Bitmap) {
	ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
		caption(label)
		ui.Image(bitmap).Fit(ui.Contain).Style(style.Width(style.Percent(100)), style.Height(55), style.Background(style.Palette.Background), style.Radius(4))
	})
}
