package pilot

import (
	"fmt"
	"os"
	"path/filepath"

	"dezirobroso/internal/gripkit"
	"dezirobroso/internal/legik"
	"dezirobroso/internal/propik"
)

func writeINPAtomicIfRequested(outPath string, data []byte) error {
	if outPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(outPath, data, 0o644)
}

// AuditAndFixGripKitINP reads an Inochi2D .inp file, audits/auto-fixes the
// prop-holding hand sandwich via gripkit, and writes outPath when non-empty.
func AuditAndFixGripKitINP(inPath, outPath string, opts gripkit.Options) (*gripkit.Report, error) {
	data, err := os.ReadFile(inPath)
	if err != nil {
		return nil, fmt.Errorf("read INP %q: %w", inPath, err)
	}
	outBytes, report, err := gripkit.AuditAndFixINPBytes(data, opts)
	if err != nil {
		return nil, err
	}
	if err := writeINPAtomicIfRequested(outPath, outBytes); err != nil {
		return nil, fmt.Errorf("write INP %q: %w", outPath, err)
	}
	return report, nil
}

// BakePropIKINP reads an Inochi2D .inp file, solves single-hand or dual-arm
// prop IK via propik, and writes outPath when non-empty.
func BakePropIKINP(inPath, outPath string, req propik.SolveRequest) (*propik.SolveReport, error) {
	data, err := os.ReadFile(inPath)
	if err != nil {
		return nil, fmt.Errorf("read INP %q: %w", inPath, err)
	}
	outBytes, report, err := propik.BakePropIKIntoINPBytes(data, req)
	if err != nil {
		return nil, err
	}
	if err := writeINPAtomicIfRequested(outPath, outBytes); err != nil {
		return nil, fmt.Errorf("write INP %q: %w", outPath, err)
	}
	return report, nil
}

// BakeLegIKINP reads an Inochi2D .inp file, solves foot-pinned crouch and/or
// jump arc IK via legik, and writes outPath when non-empty.
func BakeLegIKINP(inPath, outPath string, mode string, crouchOpts legik.CrouchOptions, jumpOpts legik.JumpOptions) (*legik.LegReport, error) {
	data, err := os.ReadFile(inPath)
	if err != nil {
		return nil, fmt.Errorf("read INP %q: %w", inPath, err)
	}
	outBytes, report, err := legik.BakeLegIKIntoINPBytes(data, mode, crouchOpts, jumpOpts)
	if err != nil {
		return nil, err
	}
	if err := writeINPAtomicIfRequested(outPath, outBytes); err != nil {
		return nil, fmt.Errorf("write INP %q: %w", outPath, err)
	}
	return report, nil
}
