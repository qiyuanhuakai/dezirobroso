package main

import (
	"context"

	"dezirobroso/internal/workspace"
)

func exportFile(ctx context.Context, projectPath string, options workspace.ExportOptions) error {
	report, err := workspace.ExportFile(ctx, projectPath, options)
	if err != nil {
		return err
	}
	return printJSON(report)
}
