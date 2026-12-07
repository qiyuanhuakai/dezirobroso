package petpack

import (
	"path/filepath"
	"strings"

	"dezirobroso/internal/rigreview"
)

func Audit(path string) (rigreview.Report, error) {
	if !strings.EqualFold(filepath.Ext(path), ".dzpet") {
		return rigreview.Audit(path)
	}
	m, err := Load(path)
	if err != nil {
		return rigreview.Report{}, err
	}
	return m.Audit()
}

func CheckCapture(path, receipt, timeline string) (rigreview.Check, error) {
	if !strings.EqualFold(filepath.Ext(path), ".dzpet") {
		return rigreview.CheckCapture(path, receipt, timeline)
	}
	m, err := Load(path)
	if err != nil {
		return rigreview.Check{}, err
	}
	return rigreview.CheckCaptureDigest(m.Hash, m.ControlsHash, receipt, timeline)
}
