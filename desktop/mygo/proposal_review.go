package main

import (
	"errors"
	"os"
	"path/filepath"

	"dezirobroso/internal/workspace"
	"github.com/egoist/mygo"
)

func (s *studio) canReviewProposal() bool {
	return !s.shut && !s.busy && !s.opening && !s.outputBusy && !s.referenceLoading && s.edit == nil &&
		s.restore == nil && s.export == nil && s.frame != nil && s.frame.request == s.request &&
		s.frame.snapshot.Ref == s.frame.head.Current
}

func (s *studio) startInitialProposal() {
	if s.initialProposal == "" || s.window == nil || s.referenceLoading || s.shut {
		return
	}
	path, message := s.initialProposal, s.message
	s.initialProposal = ""
	s.beginProposalReview(path)
	if s.edit != nil {
		s.message = message
	}
}

func (s *studio) chooseProposal() {
	window, base := s.window, s.frame
	if window == nil || !s.canReviewProposal() {
		return
	}
	s.opening, s.pickArmed = true, false
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: "打开候选",
			Filters: []mygo.FileFilter{{Name: "候选 JSON", Extensions: []string{"json"}}},
		})
		window.Update(func() {
			defer s.refresh()
			if s.shut {
				return
			}
			s.opening = false
			if err != nil {
				s.message = err.Error()
			} else if len(paths) != 0 {
				if s.frame != base || !s.canReviewProposal() {
					s.message = "工程视图已更改。请在当前版本重新打开候选。"
					return
				}
				s.beginProposalReview(paths[0])
			}
		})
	}()
}

func (s *studio) beginProposalReview(path string) {
	if !s.canReviewProposal() {
		s.message = "请在当前工程的最新版本打开候选。"
		return
	}
	s.pickArmed, s.message = false, ""
	s.edit = &studioEdit{base: s.frame, externalName: filepath.Base(path), pending: true}
	s.startEditPreview(editJob{base: s.frame, proposalPath: path})
}

func readReviewProposal(path string) (workspace.Proposal, error) {
	f, err := os.Open(path)
	if err != nil {
		return workspace.Proposal{}, err
	}
	proposal, err := workspace.ReadProposal(f)
	return proposal, errors.Join(err, f.Close())
}
