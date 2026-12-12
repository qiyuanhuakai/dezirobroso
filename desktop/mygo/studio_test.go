package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/ui"
)

func runStudioJob(t *testing.T, s *studio) {
	defer s.refresh()
	t.Helper()
	select {
	case job := <-s.jobs:
		switch {
		case job.hotspot != nil:
			result, err := job.hotspot.run(job.context)
			s.publishHotspotPick(job.generation, job.hotspot, result, err)
		case job.pick != nil:
			result, err := job.pick.run(job.context)
			s.publishPick(job.generation, result, err)
		case job.restore != nil:
			result, err := job.restore.run(job.context)
			s.publishRestore(job.generation, result, err)
		case job.edit != nil:
			result, err := job.edit.run(job.context)
			s.publishEdit(job.generation, result, err)
		default:
			result, err := loadFrame(job.context, job.request)
			if err != nil {
				t.Fatal(err)
			}
			s.publish(job.generation, result, nil)
		}
	default:
		t.Fatal("expected a workbench job")
	}
}

func TestStudioExportPinsDisplayedRevisionAndSavesReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	s.open(path, "")
	t.Cleanup(func() { s.cancel() })
	runStudioJob(t, s)
	tester := ui.NewTester(s.view, 1160, 760)
	for _, label := range []string{"导出", "导出格式", "ORA 绘画分层"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	e := s.export
	if e == nil || e.preset().format != "ora" || filepath.Ext(e.path) != ".ora" {
		t.Fatalf("ORA selection did not update the export path: %+v", e)
	}
	next, err := store.Preview(t.Context(), workspace.Request{
		ProtocolVersion: "0.1", RequestID: "other-editor", ProjectID: head.ProjectID, BaseRevision: 1,
		AllowedWriteIDs: []string{"left-eye-iris"},
		Ops:             []workspace.EditOperation{{Op: "set_material_rgb", PartID: "left-eye-iris", Slot: "base", RGB: []int{25, 85, 100}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), next); err != nil {
		t.Fatal(err)
	}
	options, err := e.options()
	if err != nil {
		t.Fatal(err)
	}
	job := outputJob{project: e.source.request.path, options: options}
	report, err := job.run(t.Context())
	if err != nil || report.Revision == nil || *report.Revision != head.Current || report.RevisionID != "r001" {
		t.Fatalf("export switched away from the displayed revision: %+v, %v", report, err)
	}
	if _, err := job.run(t.Context()); !errors.Is(err, os.ErrExist) {
		t.Fatalf("export overwrote the existing file: %v", err)
	}
	reportPath := report.Path + ".json"
	if _, err := (outputJob{report: report, reportPath: reportPath}).run(t.Context()); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatal(err)
	}
	var persisted workspace.ExportReport
	if err := json.Unmarshal(raw, &persisted); err != nil || persisted.SHA256 != report.SHA256 || persisted.RevisionID != "r001" {
		t.Fatalf("saved report does not match the export: %+v, %v", persisted, err)
	}
}

func TestStudioDrawsAndEnforcesPixelGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	s.open(path, "")
	t.Cleanup(func() { s.cancel() })
	runStudioJob(t, s)
	s.selectObject(pilot.Scope{Kind: "mark", ID: "left-eye-iris"})
	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("修改底色")
	click("新底色输入框")
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("#527A91")
	click("放大")
	canvas, ok := tester.Find("绘画画布")
	if !ok {
		t.Fatal("missing canvas")
	}
	doc, scale := documentRect(canvas, s.frame.image.Bounds(), s.zoom, s.pan)
	drag := func(from, to image.Point, cancel bool) {
		x, y := doc.X+float32(from.X)*scale, doc.Y+float32(from.Y)*scale
		u, v := doc.X+float32(to.X)*scale, doc.Y+float32(to.Y)*scale
		tester.Press(ui.Point{X: x, Y: y}, 0)
		tester.MoveTo(ui.Point{X: u, Y: v})
		if cancel {
			tester.CancelPress()
		} else {
			tester.Release(ui.Point{X: u, Y: v})
		}
	}

	click("框选允许区")
	drag(image.Pt(80, 155), image.Pt(30, 100), false)
	wrong := image.Rect(30, 100, 80, 155)
	if s.edit.region.area != wrong || s.edit.region.choosing {
		t.Fatalf("reverse drag did not draw the expected pixel rectangle: %v", s.edit.region.area)
	}
	click("重画允许区")
	drag(image.Pt(175, 225), image.Pt(276, 308), true)
	click("退出框选")
	if s.edit.region.area != wrong || s.edit.region.drag != nil {
		t.Fatal("canceling a new drag replaced the previous rectangle")
	}
	click("预览修改")
	runStudioJob(t, s)
	tester.Frame()
	if s.edit.candidate != nil || s.edit.region.outside.Changed == 0 || tester.HasText("提交修改") {
		t.Fatal("out-of-bounds recolor became a committable preview")
	}
	current, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || current != head {
		t.Fatalf("rejected preview changed the accepted revision: %+v, %v", current, err)
	}
	click("清除范围")
	if !s.edit.region.area.Empty() || s.edit.region.outside.Changed != 0 {
		t.Fatal("clearing the guard did not clear its failure highlight")
	}
	click("框选允许区")
	drag(image.Pt(175, 225), image.Pt(276, 308), false)
	click("预览修改")
	runStudioJob(t, s)
	tester.Frame()
	if s.edit.candidate == nil {
		t.Fatal(s.edit.message)
	}
	report := s.edit.candidate.proposal.PixelGuard
	if report == nil || report.Outside.Changed != 0 || report.Constraint.BaseRevisionSHA256 != head.Current.Blob ||
		*report.Constraint.AllowedRect != [4]int{175, 225, 101, 83} || !tester.HasText("允许区外无变化") {
		t.Fatalf("preview did not preserve the canvas selection: %+v", report)
	}
	reviewed := s.edit.candidate.after
	click("提交修改")
	runStudioJob(t, s)
	tester.Frame()
	receipt := s.frame.snapshot.Receipt
	if receipt == nil || receipt.PixelGuard == nil || receipt.PixelGuard.CandidateDigest != report.CandidateDigest ||
		s.edit != nil || len(s.jobs) != 0 || !bytes.Equal(reviewed.Pix, s.frame.image.Pix) {
		t.Fatal("guarded commit did not display the exact accepted candidate")
	}
}

func TestStudioMovesSharedContourAndRebuildsClips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	s.open(path, "")
	t.Cleanup(func() { s.cancel() })
	runStudioJob(t, s)
	s.selectObject(pilot.Scope{Kind: "mark", ID: "left-eye-iris"})
	tester := ui.NewTester(s.view, 1160, 760)
	for _, label := range []string{"检查遮罩 left-eye", "修改轮廓", "放大"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if s.edit == nil || s.edit.path == nil || s.edit.object.ID != "left-eye" {
		t.Fatal("mask reference did not open the shared contour")
	}
	draft := s.edit.path
	canvas, ok := tester.Find("绘画画布")
	if !ok {
		t.Fatal("could not find the document canvas")
	}
	doc, scale := documentRect(canvas, s.frame.image.Bounds(), s.zoom, s.pan)
	handle := draft.handles[0]
	if handle.linked == nil {
		t.Fatal("the repeated closure anchor should move with the first anchor")
	}
	start := *draft.point(handle.index)
	p := positionOnCanvas(start, doc, scale)
	tester.Press(ui.Point{X: p.X, Y: p.Y}, 0)
	tester.MoveTo(ui.Point{X: p.X + 9*scale, Y: p.Y - 4*scale})
	tester.CancelPress()
	if draft.commands.String() != draft.initial || draft.drag != nil {
		t.Fatal("canceled gesture changed the draft")
	}
	tester.Press(ui.Point{X: p.X, Y: p.Y}, 0)
	tester.MoveTo(ui.Point{X: p.X + 9*scale, Y: p.Y - 4*scale})
	tester.Release(ui.Point{X: p.X + 9*scale, Y: p.Y - 4*scale})
	expected := pilot.PathPoint{X: start.X + 9, Y: start.Y - 4}
	if *draft.point(handle.index) != expected || *draft.point(*handle.linked) != expected || len(s.jobs) != 0 {
		t.Fatal("drag did not move the shared anchor in document coordinates")
	}
	if err := tester.Click("预览修改"); err != nil {
		t.Fatal(err)
	}
	runStudioJob(t, s)
	tester.Frame()
	if s.edit.candidate == nil {
		t.Fatal(s.edit.message)
	}
	proposal := s.edit.candidate.proposal
	if s.edit.candidate.diff.Changed == 0 || !slices.Equal(proposal.ChangedIDs, s.edit.object.WriteIDs) {
		t.Fatal("preview omitted the modified contour or its dependents")
	}
	previewImpact := s.edit.candidate.impact
	if len(previewImpact.Shapes) != 1 || previewImpact.Shapes[0].ID != "left-eye" || !tester.HasText("修改影响") {
		t.Fatalf("preview is missing the shared contour impact: %+v", previewImpact)
	}
	if err := tester.Click("查看影响明细"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !s.edit.impactExpanded || !tester.HasText("形状更新") || !tester.HasText("收起影响明细") {
		t.Fatal("preview does not disclose the affected shape")
	}
	before, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || before.Current != head.Current {
		t.Fatalf("draft advanced the accepted revision: %+v, %v", before, err)
	}
	if err := tester.Click("提交修改"); err != nil {
		t.Fatal(err)
	}
	runStudioJob(t, s)
	reopened := s.frame.snapshot
	updatedPath := draft.commands.String()
	if reopened.Revision.ID != "r002" || reopened.Revision.Shapes["left-eye"].Path != updatedPath ||
		reopened.Receipt == nil || reopened.Receipt.CandidateDigest != proposal.CandidateDigest {
		t.Fatal("reopened revision did not match the contour reviewed in preview")
	}
	irisUpdated := false
	for _, paint := range reopened.Revision.Frozen {
		if paint.ID == "left-eye-iris" {
			irisUpdated = paint.ClipPath == updatedPath
		}
	}
	if !irisUpdated {
		t.Fatal("iris did not receive its rebuilt clipping path")
	}
	tester.Frame()
	if err := tester.Click("版本差异"); err != nil {
		t.Fatal(err)
	}
	runStudioJob(t, s)
	tester.Frame()
	if !tester.HasText("修改影响") || !reflect.DeepEqual(s.frame.impact, &previewImpact) {
		t.Fatal("reopened comparison does not match the preview impact")
	}
	if err := tester.Click("查看影响明细"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !s.comparisonImpactExpanded || !tester.HasText("形状更新") {
		t.Fatal("saved comparison does not disclose the affected shape")
	}
}

func TestStudioRecolorPreviewCommitAndConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	t.Cleanup(func() { s.cancel() })
	dispatch := func() {
		runStudioJob(t, s)
	}
	s.open(path, "")
	dispatch()
	mark := pilot.Scope{Kind: "mark", ID: "left-eye-iris"}
	s.selectObject(mark)
	tester := ui.NewTester(s.view, 960, 560)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	enterColor := func(color string) {
		t.Helper()
		click("新底色输入框")
		tester.Key(ui.Cmd, ui.KeyA)
		tester.Type(color)
		if s.edit.color != color {
			t.Fatalf("color input contains %q, want %q", s.edit.color, color)
		}
	}
	click("修改底色")
	enterColor("invalid")
	click("预览修改")
	if s.edit.pending || len(s.jobs) != 0 || s.edit.message == "" {
		t.Fatal("invalid RGB reached the workspace")
	}
	enterColor("#527A91")
	click("预览修改")
	dispatch()
	tester.Frame()
	preview := s.edit.candidate
	if preview == nil || preview.diff.Changed == 0 || s.edit.afterLocal == nil ||
		!slices.Equal(preview.proposal.ChangedIDs, []string{mark.ID}) {
		t.Fatalf("unexpected recolor candidate: %+v", preview)
	}
	click("修改差异")
	if !s.edit.showDiff {
		t.Fatal("candidate difference view did not activate")
	}
	beforeCommit, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || beforeCommit.Current != head.Current {
		t.Fatalf("preview advanced the project head: %+v, %v", beforeCommit, err)
	}
	click("提交修改")
	dispatch()
	tester.Frame()
	if s.edit != nil || s.frame.snapshot.Revision.ID != "r002" || !bytes.Equal(s.frame.image.Pix, preview.after.Pix) || s.frame.snapshot.Receipt == nil ||
		s.frame.snapshot.Receipt.CandidateDigest != preview.proposal.CandidateDigest {
		t.Fatal("reopened accepted pixels or receipt differ from the reviewed candidate")
	}

	click("修改底色")
	enterColor("#71385A")
	click("预览修改")
	dispatch()
	tester.Frame()
	concurrent, err := store.Preview(t.Context(), workspace.Request{
		ProtocolVersion: "0.1", RequestID: "other-editor", ProjectID: head.ProjectID,
		BaseRevision: 2, AllowedWriteIDs: []string{mark.ID},
		Ops: []workspace.EditOperation{{Op: "set_material_rgb", PartID: mark.ID, Slot: "base", RGB: []int{15, 83, 96}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), concurrent); err != nil {
		t.Fatal(err)
	}
	click("提交修改")
	dispatch()
	tester.Frame()
	if !s.edit.conflicted || s.edit.pending || s.edit.candidate == nil || len(s.jobs) != 0 {
		t.Fatal("stale candidate was not kept for review after the conflict")
	}
	click("关闭编辑")
	click("刷新")
	dispatch()
	tester.Frame()
	visible, err := s.frame.snapshot.Revision.ScopeObject(mark)
	if err != nil || visible.Color != "#0f5360" || s.frame.snapshot.Revision.ID != "r003" {
		t.Fatalf("refresh failed to show the other editor's change: %+v, %v", visible, err)
	}
	s.open(path, "r001")
	dispatch()
	s.selectObject(mark)
	tester.Frame()
	if tester.HasText("修改底色") {
		t.Fatal("opened historical revisions offer editing")
	}
}

func TestStudioNavigationAndLatestFrame(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := store.Preview(t.Context(), workspace.Request{
		ProtocolVersion: "0.1", RequestID: "studio-recolor", ProjectID: head.ProjectID,
		BaseRevision: 1, AllowedWriteIDs: []string{"left-eye-iris"},
		Ops: []workspace.EditOperation{{Op: "set_material_rgb", PartID: "left-eye-iris", Slot: "base", RGB: []int{146, 91, 72}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}

	s := newStudio()
	defer func() { s.cancel() }()
	s.open(path, "r001")
	first := <-s.jobs
	historical, err := loadFrame(t.Context(), first.request)
	if err != nil {
		t.Fatal(err)
	}
	s.open(path, "")
	next := <-s.jobs
	if first.context.Err() != context.Canceled {
		t.Fatal("older request was not canceled")
	}
	latest, err := loadFrame(t.Context(), next.request)
	if err != nil {
		t.Fatal(err)
	}
	s.publish(next.generation, latest, nil)
	s.publish(first.generation, historical, nil)
	if s.frame.snapshot.Revision.ID != "r002" || s.frame.digest != latest.digest {
		t.Fatal("an older frame replaced the more recent selection")
	}
	tester := ui.NewTester(s.view, 1160, 760)
	if err := tester.Click("版本差异"); err != nil {
		t.Fatal(err)
	}
	diffJob := <-s.jobs
	view, err := loadFrame(t.Context(), diffJob.request)
	if err != nil {
		t.Fatal(err)
	}
	s.publish(diffJob.generation, view, nil)
	tester.Frame()
	if view.diff == nil || view.diff.Changed == 0 || !tester.HasText("属性") {
		t.Fatalf("version comparison did not display: %+v", view.diff)
	}
	if err := tester.Click("放大"); err != nil {
		t.Fatal(err)
	}
	if s.zoom <= 1 || len(s.jobs) != 0 || s.frame.digest != view.digest {
		t.Fatal("zoom re-rendered the document")
	}
	if err := tester.Click("适应画布"); err != nil {
		t.Fatal(err)
	}
	if s.zoom != 1 {
		t.Fatal("fit did not reset zoom")
	}

	pathPNG := filepath.Join(t.TempDir(), "artwork.png")
	if _, err := workspace.ExportFile(t.Context(), path, workspace.ExportOptions{
		Format: "png", Revision: latest.snapshot.Revision.ID, Out: pathPNG,
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(pathPNG)
	if err != nil {
		t.Fatal(err)
	}
	var expected bytes.Buffer
	if err := pilot.EncodePNG(&expected, latest.image); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, expected.Bytes()) {
		t.Fatal("export no longer matches the rendered document")
	}
}

func TestStudioSelectsAnEarlierComparisonBaseline(t *testing.T) {
	project := pilot.New()
	if err := project.SetIris("left", "#925b48"); err != nil {
		t.Fatal(err)
	}
	if err := project.SetIris("right", "#53482f"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(project)
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	t.Cleanup(func() { s.cancel() })
	s.open(path, "")
	runStudioJob(t, s)
	tester := ui.NewTester(s.view, 1160, 760)
	if err := tester.Click("版本差异"); err != nil {
		t.Fatal(err)
	}
	runStudioJob(t, s)
	tester.Frame()
	if s.frame.baseline != "r002" || s.frame.diff == nil || s.frame.diff.Changed == 0 {
		t.Fatalf("unexpected default comparison: %s, %+v", s.frame.baseline, s.frame.diff)
	}
	previousChanged := s.frame.diff.Changed

	if err := tester.Click("选择比较基线"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("r001"); err != nil {
		t.Fatal(err)
	}
	runStudioJob(t, s)
	tester.Frame()
	if s.frame.baseline != "r001" || s.frame.snapshot.Revision.ID != "r003" || s.frame.diff.Changed <= previousChanged {
		t.Fatalf("unexpected cumulative comparison: %s, %+v", s.frame.baseline, s.frame.diff)
	}
	first, err := pilot.Render(project.Revisions[0], "full", "")
	if err != nil {
		t.Fatal(err)
	}
	latest, err := pilot.Render(project.Revisions[2], "full", "")
	if err != nil {
		t.Fatal(err)
	}
	wantImage, wantDiff := pilot.CompareImages(first, latest)
	if *s.frame.diff != wantDiff || !bytes.Equal(wantImage.Pix, s.frame.image.Pix) {
		t.Fatal("skipped-version comparison differs from comparing the two rendered revisions")
	}
	if err := tester.Click("版本"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("r002"); err != nil {
		t.Fatal(err)
	}
	runStudioJob(t, s)
	if s.request.baseline != "" || s.frame.baseline != "r001" || s.frame.snapshot.Revision.ID != "r002" {
		t.Fatal("changing the viewed revision did not reset the baseline to its predecessor")
	}
	for _, baseline := range []string{"r002", "r003"} {
		_, err := loadFrame(t.Context(), viewRequest{path: path, revision: "r002", mode: "diff", baseline: baseline})
		if err == nil || !strings.Contains(err.Error(), "必须早于") {
			t.Fatalf("expected chronological validation for %s, got %v", baseline, err)
		}
	}
	current, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || current != head {
		t.Fatalf("viewing a comparison changed the project head: %+v, %v", current, err)
	}

	project.Revisions[0].Width += 32
	resized := workspace.Store{Dir: filepath.Join(t.TempDir(), "resized")}
	if _, err := resized.Init(project); err != nil {
		t.Fatal(err)
	}
	_, err = loadFrame(t.Context(), viewRequest{path: resized.Dir, mode: "diff", baseline: "r001"})
	if err == nil || !strings.Contains(err.Error(), "画布尺寸不同") {
		t.Fatalf("expected a canvas size mismatch, got %v", err)
	}
}

func TestStudioRestoresChosenBaselineAndDetectsExternalWriter(t *testing.T) {
	project := pilot.New()
	if err := project.SetIris("left", "#925b48"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(project)
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	t.Cleanup(func() { s.cancel() })
	s.open(path, "")
	runStudioJob(t, s)
	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("版本差异")
	runStudioJob(t, s)
	tester.Frame()
	click("恢复此基线")
	click("取消")
	if s.restore != nil || len(s.jobs) != 0 {
		t.Fatal("cancelling confirmation started a write")
	}
	click("恢复此基线")
	other, err := store.Preview(t.Context(), workspace.Request{
		ProtocolVersion: "0.1", RequestID: "external-recolor", ProjectID: head.ProjectID,
		BaseRevision: 2, AllowedWriteIDs: []string{"right-eye-iris"},
		Ops: []workspace.EditOperation{{Op: "set_material_rgb", PartID: "right-eye-iris", Slot: "base", RGB: []int{83, 72, 47}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Commit(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	click("确认恢复")
	runStudioJob(t, s)
	tester.Frame()
	if s.restore == nil || !s.restore.conflicted || !tester.HasText("关闭并刷新") {
		t.Fatal("a changed head did not block the restore")
	}
	click("关闭并刷新")
	runStudioJob(t, s)
	tester.Frame()
	if s.frame.snapshot.Revision.ID != "r003" || s.restore != nil {
		t.Fatal("refresh did not show the external edit")
	}
	click("版本差异")
	runStudioJob(t, s)
	tester.Frame()
	click("选择比较基线")
	click("r001")
	runStudioJob(t, s)
	tester.Frame()
	click("恢复此基线")
	click("确认恢复")
	runStudioJob(t, s)
	tester.Frame()
	record := s.frame.snapshot.Restore
	if s.frame.snapshot.Revision.ID != "r004" || s.restore != nil || s.frame.diff != nil ||
		record == nil || record.Request.Source.Number != 1 || record.Request.Base.Number != 3 {
		t.Fatalf("unexpected accepted restore: %+v", record)
	}
	if !tester.HasText("恢复自") {
		t.Fatal("properties omitted restore provenance")
	}
	first, err := pilot.Render(project.Revisions[0], "full", "")
	if err != nil || !bytes.Equal(first.Pix, s.frame.image.Pix) {
		t.Fatalf("restored canvas differs from the compared baseline: %v", err)
	}
	click("版本")
	click("r003")
	runStudioJob(t, s)
	tester.Frame()
	click("版本差异")
	runStudioJob(t, s)
	tester.Frame()
	if tester.HasText("恢复此基线") || s.canRestore() {
		t.Fatal("viewing a historical comparison offers recovery of the current head")
	}
}

func TestStudioPicksDocumentPixelsAfterZoomAndPan(t *testing.T) {
	project := pilot.New()
	rev, err := project.Revisions[0].RebuildDrawing(
		map[string]pilot.Shape{"sample-shape": {Path: "M 180 200 L 320 200 L 320 340 L 180 340 Z"}},
		[]pilot.Layer{{ID: "sample-layer", Name: "取样图层", Marks: []pilot.Mark{
			{ID: "sample-fill", Stage: pilot.Base, Source: "sample-shape", Color: "#925b48"},
		}}},
	)
	if err != nil {
		t.Fatal(err)
	}
	project.Revisions[0] = rev
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(project)
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	t.Cleanup(func() { s.cancel() })
	s.open(path, "")
	runStudioJob(t, s)
	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("放大")
	canvas, ok := tester.Find("绘画画布")
	if !ok {
		t.Fatal("missing canvas")
	}
	x, y := canvas.X+canvas.W/2, canvas.Y+canvas.H/2
	tester.Press(ui.Point{X: x, Y: y}, 0)
	tester.MoveTo(ui.Point{X: x + 34, Y: y - 19})
	tester.Release(ui.Point{X: x + 34, Y: y - 19})
	if s.pan == (ui.Point{}) || s.zoom <= 1 {
		t.Fatal("fixture did not zoom and pan")
	}
	pan := s.pan
	doc, scale := documentRect(canvas, s.frame.image.Bounds(), s.zoom, pan)
	clickPixel := func(at image.Point) {
		x, y := doc.X+(float32(at.X)+0.6)*scale, doc.Y+(float32(at.Y)+0.6)*scale
		tester.Press(ui.Point{X: x, Y: y}, 0)
		tester.Release(ui.Point{X: x, Y: y})
	}
	click("点选笔画")
	clickPixel(image.Pt(203, 220))
	runStudioJob(t, s)
	tester.Frame()
	if s.selection != (pilot.Scope{Kind: "mark", ID: "sample-fill"}) ||
		!s.expanded["sample-layer"] || s.pan != pan || !tester.HasText("已定位像素 203, 220") {
		t.Fatalf("pixel did not select its source operation: %+v, %s", s.selection, s.message)
	}
	click("检查源形状 sample-shape")
	if s.selection != (pilot.Scope{Kind: "shape", ID: "sample-shape"}) {
		t.Fatal("picked stroke did not expose the shared source shape")
	}
	click("点选笔画")
	pixel := image.Pt(360, 220)
	clickPixel(pixel)
	runStudioJob(t, s)
	if s.selection.ID != "" || s.message != "360, 220 · 此处没有笔画" {
		t.Fatalf("transparent canvas selected an object: %+v, %s", s.selection, s.message)
	}
	tester.Frame()
	click("点选笔画")
	clickPixel(image.Pt(203, 220))
	stale := <-s.jobs
	click("线稿")
	if stale.context.Err() != context.Canceled {
		t.Fatal("switching the view did not cancel the pending pixel pick")
	}
	runStudioJob(t, s)
	s.publishPick(stale.generation, pilot.PixelPick{Hits: []pilot.PixelHit{{Object: pilot.ScopedObject{
		Scope: pilot.Scope{Kind: "mark", ID: "sample-fill"},
	}}}}, nil)
	tester.Frame()
	if s.selection.ID != "" || s.pickArmed || s.pickPending || tester.HasText("点选笔画") {
		t.Fatal("stale pick was applied after switching to lineart")
	}
	current, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || current != head {
		t.Fatalf("canvas picking changed the project: %+v, %v", current, err)
	}
}

func TestStudioPreviewsAndCommitsUniformStrokeWidth(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	head, err := store.Init(pilot.New())
	if err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	t.Cleanup(func() { s.cancel() })
	s.open(path, "")
	runStudioJob(t, s)
	scope := pilot.Scope{Kind: "mark", ID: "left-eye-iris-line"}
	s.selectObject(scope)
	tester := ui.NewTester(s.view, 1160, 760)
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	setWidth := func(value string) {
		click("新线宽输入框")
		tester.Key(ui.Cmd, ui.KeyA)
		tester.Type(value)
	}
	click("修改线宽")
	setWidth("0")
	click("预览修改")
	if len(s.jobs) != 0 || !strings.Contains(s.edit.message, "大于 0") {
		t.Fatal("invalid width started an edit")
	}
	setWidth("2.5")
	click("预览修改")
	runStudioJob(t, s)
	if s.edit.candidate == nil || s.edit.candidate.diff.Changed == 0 ||
		!slices.Equal(s.edit.candidate.proposal.ChangedIDs, []string{scope.ID}) {
		t.Fatal("width preview is missing its localized pixel changes")
	}
	previewDigest := pilot.RenderDigest(s.frame.snapshot.Revision.Profile, s.edit.candidate.after)
	current, _, err := store.ReadSnapshots(t.Context(), "")
	if err != nil || current != head {
		t.Fatalf("preview changed the project: %+v, %v", current, err)
	}
	tester.Frame()
	click("提交修改")
	runStudioJob(t, s)
	object, err := s.frame.snapshot.Revision.ScopeObject(scope)
	if err != nil || object.StrokeWidth != 2.5 || s.frame.snapshot.Ref.Number != 2 ||
		s.frame.digest != previewDigest || s.edit != nil {
		t.Fatalf("accepted width differs from preview: %+v, %v", object, err)
	}
}

func TestStudioTranslatesPaintAndSharedShapes(t *testing.T) {
	cases := []struct {
		scope         pilot.Scope
		title, target string
	}{
		{pilot.Scope{Kind: "mark", ID: "brow-right"}, "平移笔画", "paint"},
		{pilot.Scope{Kind: "shape", ID: "left-eye"}, "平移形状", "shape"},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "project")
			store := workspace.Store{Dir: path}
			head, err := store.Init(pilot.New())
			if err != nil {
				t.Fatal(err)
			}
			s := newStudio()
			t.Cleanup(func() { s.cancel() })
			s.open(path, "")
			runStudioJob(t, s)
			s.selectObject(tc.scope)
			tester := ui.NewTester(s.view, 1160, 760)
			click := func(label string) {
				t.Helper()
				if err := tester.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			setOffset := func(label, value string) {
				click(label)
				tester.Key(ui.Cmd, ui.KeyA)
				tester.Type(value)
			}
			click(tc.title)
			click("预览修改")
			if len(s.jobs) != 0 || !strings.Contains(s.edit.message, "非零偏移") {
				t.Fatal("zero translation started an edit")
			}
			setOffset("水平偏移输入框", "2.5")
			setOffset("垂直偏移输入框", "-1.25")
			click("预览修改")
			runStudioJob(t, s)
			candidate := s.edit.candidate
			if candidate == nil || candidate.diff.Changed == 0 {
				t.Fatal("translated geometry produced no preview")
			}
			op := candidate.proposal.Request.Ops[0]
			want := workspace.PathTranslation{Target: tc.target, DX: 2.5, DY: -1.25}
			if op.Op != "translate_path" || op.PartID != tc.scope.ID || op.Translation == nil || *op.Translation != want {
				t.Fatalf("wrong translation request: %+v", op)
			}
			accepted, _, err := store.ReadSnapshots(t.Context(), "")
			if err != nil || accepted != head {
				t.Fatalf("translation preview published history: %+v %v", accepted, err)
			}
			digest := pilot.RenderDigest(s.frame.snapshot.Revision.Profile, candidate.after)
			tester.Frame()
			click("修改差异")
			if !s.edit.showDiff {
				t.Fatal("translation did not display its difference image")
			}
			click("提交修改")
			runStudioJob(t, s)
			if s.frame.snapshot.Ref.Number != 2 || s.frame.digest != digest || s.edit != nil {
				t.Fatal("published translation differs from the displayed preview")
			}
		})
	}
}

func TestStudioScalesPathsFromZoomedCanvas(t *testing.T) {
	cases := []struct {
		scope         pilot.Scope
		title, target string
	}{
		{pilot.Scope{Kind: "mark", ID: "brow-right"}, "缩放笔画", "paint"},
		{pilot.Scope{Kind: "shape", ID: "left-eye"}, "缩放形状", "shape"},
	}
	for _, tc := range cases {
		t.Run(tc.target, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "project")
			store := workspace.Store{Dir: path}
			head, err := store.Init(pilot.New())
			if err != nil {
				t.Fatal(err)
			}
			s := newStudio()
			t.Cleanup(func() { s.cancel() })
			s.open(path, "")
			runStudioJob(t, s)
			s.selectObject(tc.scope)
			tester := ui.NewTester(s.view, 1160, 760)
			click := func(label string) {
				t.Helper()
				if err := tester.Click(label); err != nil {
					t.Fatal(err)
				}
			}
			setNumber := func(label, text string) {
				click(label + "输入框")
				tester.Key(ui.Cmd, ui.KeyA)
				tester.Type(text)
			}
			click(tc.title)
			click("预览修改")
			if len(s.jobs) != 0 || !strings.Contains(s.edit.message, "固定点") {
				t.Fatal("missing scale origin queued an edit")
			}
			click("放大")
			canvas, ok := tester.Find("绘画画布")
			if !ok {
				t.Fatal("missing canvas")
			}
			x, y := canvas.X+canvas.W/2, canvas.Y+canvas.H/2
			tester.Press(ui.Point{X: x, Y: y}, 0)
			tester.MoveTo(ui.Point{X: x + 29, Y: y - 21})
			tester.Release(ui.Point{X: x + 29, Y: y - 21})
			pan := s.pan
			click("选固定点")
			click("退出选点")
			click("选固定点")
			doc, zoom := documentRect(canvas, s.frame.image.Bounds(), s.zoom, pan)
			origin := pilot.PathPoint{X: 248.5, Y: 226.2}
			point := positionOnCanvas(origin, doc, zoom)
			tester.Press(ui.Point{X: point.X, Y: point.Y}, 0)
			tester.Release(ui.Point{X: point.X, Y: point.Y})
			if got, valid := s.edit.scaling.origin(); !valid || got != origin || s.pan != pan || s.edit.choosingScaleOrigin() {
				t.Fatalf("fixed point was not mapped through zoom and pan: %+v", got)
			}
			setNumber("纵坐标", "227.5")
			setNumber("横向倍率", "0")
			click("预览修改")
			if len(s.jobs) != 0 || !strings.Contains(s.edit.message, "倍率须") {
				t.Fatal("invalid scale factor queued an edit")
			}
			setNumber("横向倍率", "1.125")
			setNumber("纵向倍率", "0.9")
			click("预览修改")
			runStudioJob(t, s)
			candidate := s.edit.candidate
			if candidate == nil || candidate.diff.Changed == 0 {
				t.Fatal("scaled geometry produced no preview")
			}
			op := candidate.proposal.Request.Ops[0]
			want := workspace.PathScaling{Target: tc.target, OriginX: 248.5, OriginY: 227.5, ScaleX: 1.125, ScaleY: 0.9}
			if op.Op != "scale_path" || op.PartID != tc.scope.ID || op.Scaling == nil || *op.Scaling != want {
				t.Fatalf("wrong scale request: %+v", op)
			}
			current, _, err := store.ReadSnapshots(t.Context(), "")
			if err != nil || current != head {
				t.Fatalf("scale preview published history: %+v %v", current, err)
			}
			digest := pilot.RenderDigest(s.frame.snapshot.Revision.Profile, candidate.after)
			tester.Frame()
			click("修改差异")
			if !s.edit.showDiff {
				t.Fatal("scale did not display its difference image")
			}
			click("提交修改")
			runStudioJob(t, s)
			if s.frame.snapshot.Ref.Number != 2 || s.frame.digest != digest || s.edit != nil {
				t.Fatal("saved scale differs from the preview")
			}
		})
	}
}

func TestStudioMatchesCLIProjectPNG(t *testing.T) {
	samplePath := os.Getenv("DEZIROBROSO_STUDIO_QA_CASE")
	if samplePath == "" {
		t.Skip("set DEZIROBROSO_STUDIO_QA_CASE to a fixture descriptor")
	}
	var sample struct {
		Project    string `json:"project"`
		Revision   string `json:"revision"`
		Canonical  string `json:"canonical_png"`
		DiffPixels int    `json:"diff_pixels"`
		Snapshot   string `json:"headless_snapshot_png"`
	}
	raw, err := os.ReadFile(samplePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &sample); err != nil {
		t.Fatal(err)
	}
	req := viewRequest{path: sample.Project, revision: sample.Revision, mode: "full"}
	document, err := loadFrame(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := os.ReadFile(sample.Canonical)
	if err != nil {
		t.Fatal(err)
	}
	exportPath := filepath.Join(t.TempDir(), "artwork.png")
	report, err := workspace.ExportFile(t.Context(), sample.Project, workspace.ExportOptions{
		Format: "png", Revision: sample.Revision, Out: exportPath, ExpectedRevision: &document.snapshot.Ref,
	})
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatal("workbench export did not reproduce the CLI PNG")
	}
	req.mode = "diff"
	difference, err := loadFrame(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if difference.diff == nil || difference.diff.Changed != sample.DiffPixels {
		t.Fatalf("unexpected comparison: %+v", difference.diff)
	}
	if sample.Snapshot != "" {
		s := newStudio()
		s.request = req
		s.publish(s.generation, difference, nil)
		tester := ui.NewTester(s.view, 1160, 760)
		file, err := os.Create(sample.Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		if err := pilot.EncodePNG(file, tester.Image()); err != nil {
			file.Close()
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		if dir := os.Getenv("DEZIRO_APPEARANCE_SNAPSHOTS"); dir != "" {
			for _, label := range []string{"设置", "液态玻璃", "亚克力", "云母"} {
				if err := tester.Click(label); err != nil {
					t.Fatal(err)
				}
				tester.Frame()
				var preview bytes.Buffer
				if err := pilot.EncodePNG(&preview, tester.Image()); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dir, "project-"+s.appearance.normalized().Theme+".png")
				if err := os.WriteFile(path, preview.Bytes(), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	t.Logf("%s diff: %d, PNG SHA-256: %s, render digest: %s",
		sample.Revision, difference.diff.Changed, report.SHA256, document.digest)
}

func TestSettingsInProject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project")
	store := workspace.Store{Dir: path}
	if _, err := store.Init(pilot.New()); err != nil {
		t.Fatal(err)
	}
	s := newStudio()
	s.open(path, "")
	t.Cleanup(func() { s.cancel() })
	runStudioJob(t, s)
	s.frame.snapshot.Revision.Brief.Title = strings.Repeat("长工程名", 30)
	for _, width := range []int{960, 1180, 1360, 1600} {
		view := ui.NewTester(s.view, float32(width), 560)
		for _, label := range []string{"设置", "导出", "差异热点"} {
			b, ok := view.Find(label)
			if !ok || b.X < 0 || b.X+b.W > float32(width) || b.W < 24 {
				t.Errorf("%s unreachable: %+v", label, b)
			}
		}
		if err := view.Click("设置"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if !s.settingsOpen || !view.HasText("软件更新") {
			t.Fatal("settings unavailable with an open project")
		}
		if err := view.Click("关闭设置"); err != nil {
			t.Fatal(err)
		}
	}
}
