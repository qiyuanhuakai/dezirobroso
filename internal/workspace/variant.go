package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"

	"dezirobroso/internal/pilot"
)

type VariantListReport struct {
	Status     string               `json:"status"`
	ProjectID  string               `json:"project_id,omitempty"`
	RevisionID string               `json:"revision_id"`
	Catalog    pilot.VariantCatalog `json:"catalog"`
}

type VariantSheetOptions struct {
	Revision string
	Group    string
	Scale    int
	Out      string
}

type VariantSheetCell struct {
	Group   string `json:"group"`
	Variant string `json:"variant"`
	Default bool   `json:"default"`
	Rect    [4]int `json:"rect"`
}

type VariantSheetReport struct {
	Status     string             `json:"status"`
	ProjectID  string             `json:"project_id,omitempty"`
	RevisionID string             `json:"revision_id"`
	Path       string             `json:"path"`
	Width      int                `json:"width"`
	Height     int                `json:"height"`
	Cells      []VariantSheetCell `json:"cells"`
}

func loadRevisionForVariant(ctx context.Context, projectPath, revID string) (string, pilot.Revision, error) {
	info, err := os.Stat(projectPath)
	if err != nil {
		return "", pilot.Revision{}, err
	}
	if info.IsDir() {
		head, snapshots, err := (Store{Dir: projectPath}).ReadSnapshots(ctx, revID)
		if err != nil {
			return "", pilot.Revision{}, err
		}
		return head.ProjectID, snapshots[0].Revision, nil
	}
	proj, err := pilot.Load(projectPath)
	if err != nil {
		return "", pilot.Revision{}, err
	}
	rev, err := proj.Find(revID)
	if err != nil {
		return "", pilot.Revision{}, fmt.Errorf("E_REVISION: %w", err)
	}
	return "", rev, nil
}

// ListVariants returns all declared swap groups and standalone alternate layers in a project.
func ListVariants(ctx context.Context, projectPath, revID string) (VariantListReport, error) {
	pid, rev, err := loadRevisionForVariant(ctx, projectPath, revID)
	if err != nil {
		return VariantListReport{}, err
	}
	return VariantListReport{
		Status:     "ok",
		ProjectID:  pid,
		RevisionID: rev.ID,
		Catalog:    rev.VariantCatalog(),
	}, nil
}

// RenderVariantSheet renders a side-by-side contact sheet covering every variant option in each swap group.
func RenderVariantSheet(ctx context.Context, projectPath string, opts VariantSheetOptions) (VariantSheetReport, error) {
	if opts.Out == "" {
		return VariantSheetReport{}, errors.New("E_SCHEMA: variant sheet requires -out")
	}
	scale := opts.Scale
	if scale == 0 {
		scale = 1
	}
	if scale < 1 || scale > pilot.MaxRasterExportScale {
		return VariantSheetReport{}, fmt.Errorf("E_SCHEMA: raster scale must be 1 to %d", pilot.MaxRasterExportScale)
	}
	pid, rev, err := loadRevisionForVariant(ctx, projectPath, opts.Revision)
	if err != nil {
		return VariantSheetReport{}, err
	}
	cat := rev.VariantCatalog()
	var groups []pilot.VariantGroupInfo
	for _, g := range cat.Groups {
		if opts.Group == "" || g.Group == opts.Group {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		if opts.Group != "" {
			return VariantSheetReport{}, fmt.Errorf("E_VARIANT: variant group %q not found", opts.Group)
		}
		return VariantSheetReport{}, errors.New("E_VARIANT: project defines no variant groups")
	}

	cellW, cellH := rev.Width*scale, rev.Height*scale
	pad := 16
	maxCols := 0
	for _, g := range groups {
		if len(g.Options) > maxCols {
			maxCols = len(g.Options)
		}
	}
	sheetW := maxCols*cellW + (maxCols+1)*pad
	sheetH := len(groups)*cellH + (len(groups)+1)*pad
	canvas := image.NewNRGBA(image.Rect(0, 0, sheetW, sheetH))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.NRGBA{22, 20, 30, 255}), image.Point{}, draw.Src)

	cells := make([]VariantSheetCell, 0)
	for row, grp := range groups {
		for col, opt := range grp.Options {
			swapped, err := rev.ApplyVariants(pilot.VariantSelection{grp.Group: opt.Name})
			if err != nil {
				return VariantSheetReport{}, err
			}
			img, err := pilot.RenderDrawingAtScale(ctx, swapped, "", scale)
			if err != nil {
				return VariantSheetReport{}, err
			}
			x0 := pad + col*(cellW+pad)
			y0 := pad + row*(cellH+pad)
			dstRect := image.Rect(x0, y0, x0+cellW, y0+cellH)
			draw.Draw(canvas, dstRect, img, img.Bounds().Min, draw.Over)
			cells = append(cells, VariantSheetCell{
				Group:   grp.Group,
				Variant: opt.Name,
				Default: opt.Default,
				Rect:    [4]int{x0, y0, x0 + cellW, y0 + cellH},
			})
		}
	}

	var buf bytes.Buffer
	if err := pilot.EncodePNG(&buf, canvas); err != nil {
		return VariantSheetReport{}, err
	}
	if err := os.MkdirAll(filepath.Dir(opts.Out), 0o755); err != nil {
		return VariantSheetReport{}, err
	}
	if err := os.WriteFile(opts.Out, buf.Bytes(), 0o644); err != nil {
		return VariantSheetReport{}, err
	}
	return VariantSheetReport{
		Status:     "ok",
		ProjectID:  pid,
		RevisionID: rev.ID,
		Path:       opts.Out,
		Width:      sheetW,
		Height:     sheetH,
		Cells:      cells,
	}, nil
}
