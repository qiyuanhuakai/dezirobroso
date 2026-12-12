package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type restoreJob struct {
	path    string
	request workspace.RestoreRequest
}

type studioRestore struct {
	job        restoreJob
	pending    bool
	conflicted bool
	message    string
}

type restoreResult struct {
	receipt  *workspace.RestoreReceipt
	request  viewRequest
	accepted frame
}

func (job restoreJob) run(ctx context.Context) (restoreResult, error) {
	store := workspace.Store{Dir: job.path}
	receipt, _, err := store.Restore(ctx, job.request)
	if err != nil {
		return restoreResult{}, err
	}
	// Open the accepted revision even if another writer commits after the restore.
	request := viewRequest{path: job.path, revision: fmt.Sprintf("r%03d", receipt.Revision), mode: "full"}
	view, err := loadFrame(ctx, request)
	if err == nil && (view.snapshot.Restore == nil || *view.snapshot.Restore != receipt) {
		err = fmt.Errorf("工程历史已更新，无法读回恢复版本 %s", request.revision)
	}
	if err == nil && view.snapshot.Ref == view.head.Current {
		request.revision = ""
		view.request = request
	}
	return restoreResult{receipt: &receipt, request: request, accepted: view}, err
}

func (s *studio) canRestore() bool {
	return !s.shut && !s.busy && !s.opening && !s.outputBusy && s.edit == nil && s.export == nil && s.restore == nil &&
		s.frame != nil && s.frame.request == s.request && s.frame.diff != nil && s.frame.snapshot.Ref == s.frame.head.Current
}

func (s *studio) beginRestore() {
	if !s.canRestore() {
		return
	}
	current := s.frame
	s.pickArmed = false
	s.restore = &studioRestore{job: restoreJob{path: current.request.path, request: workspace.RestoreRequest{
		ProtocolVersion: "0.1", RequestID: "studio-restore-" + rand.Text(), ProjectID: current.head.ProjectID,
		Base: current.snapshot.Ref, Source: current.baselineRef,
	}}}
}

func (s *studio) confirmRestore() {
	restore := s.restore
	if restore == nil || restore.pending || restore.conflicted {
		return
	}
	restore.pending, restore.message = true, ""
	s.enqueue(renderJob{restore: &restore.job})
}

func (s *studio) publishRestore(generation uint64, result restoreResult, err error) {
	restore := s.restore
	if s.shut || generation != s.generation || restore == nil {
		return
	}
	restore.pending = false
	if result.receipt != nil {
		s.restore = nil
		s.selection, s.isolated, s.motionTree = pilot.Scope{}, false, false
		s.request = result.request
		s.message = fmt.Sprintf("已恢复为 r%03d", result.receipt.Revision)
		if err != nil {
			s.message += "。请刷新以重新读取画稿。"
			return
		}
		s.publish(generation, result.accepted, nil)
		return
	}
	if err != nil {
		restore.message = err.Error()
		restore.conflicted = strings.HasPrefix(restore.message, "E_REVISION_CONFLICT:") ||
			strings.HasPrefix(restore.message, "E_PROJECT_ID:")
		if restore.conflicted {
			restore.message = "工程版本已更新。请刷新并重新比较。"
		}
	}
}

func (s *studio) restoreInspector() {
	restore := s.restore
	req := restore.job.request
	ui.Text("恢复为新版本").Style(style.FontSize(16), style.FontWeight(style.Bold))
	caption(fmt.Sprintf("将 r%03d 的画稿恢复为新版本。r%03d 仍可在历史中查看。", req.Source.Number, req.Base.Number)).Style(style.Wrap(true))
	if restore.message != "" {
		caption(restore.message).Style(style.Wrap(true))
	}
	if restore.conflicted {
		s.button("restore-refresh", "关闭并刷新", true).OnClick(func() {
			defer s.refresh()
			s.restore = nil
			s.load(viewRequest{path: restore.job.path, mode: "full"})
		})
		return
	}
	label := "确认恢复"
	if restore.message != "" {
		label = "重试恢复"
	}
	s.button("restore-confirm", label, true).Disabled(restore.pending).OnClick(func() {
		defer s.refresh()
		s.confirmRestore()
	})
	s.button("restore-cancel", "取消", false).Disabled(restore.pending).OnClick(func() {
		defer s.refresh()
		s.restore = nil
	})
}
