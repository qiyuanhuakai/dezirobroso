package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/pilot"
)

type PixelFrameProjectImport struct {
	Head
	Frame      int    `json:"frame"`
	NativeSize [2]int `json:"native_size_px"`
	Canvas     [2]int `json:"canvas_px"`
	LayerCount int    `json:"layer_count"`
}

// ImportPixelFrameProject saves a new drawing directory from the current in-memory frame.
func ImportPixelFrameProject(ctx context.Context, animation *pilot.PixelAnimation,
	frame, cellSize int, title, directory string) (PixelFrameProjectImport, error) {
	project, err := animation.FrameProject(ctx, frame, cellSize, title)
	if err != nil {
		return PixelFrameProjectImport{}, err
	}
	if err := ctx.Err(); err != nil {
		return PixelFrameProjectImport{}, err
	}
	head, err := (Store{Dir: directory}).Init(project)
	if err != nil {
		return PixelFrameProjectImport{}, err
	}
	rev := project.Revisions[0]
	return PixelFrameProjectImport{Head: head, Frame: frame, NativeSize: [2]int{animation.Size.X, animation.Size.Y},
		Canvas: [2]int{rev.Width, rev.Height}, LayerCount: len(rev.Layers)}, nil
}

type PixelAnimationExport struct {
	File     string              `json:"file,omitempty"`
	Image    string              `json:"image,omitempty"`
	Metadata string              `json:"metadata,omitempty"`
	Size     [2]int              `json:"size"`
	Frames   int                 `json:"frames"`
	Layers   []string            `json:"layers"`
	Actions  []pilot.PixelAction `json:"actions"`
}

type PixelFrameComparisonExport struct {
	Image string `json:"image"`
	pilot.PixelFrameDifference
}

type PixelFrameCopyExport struct {
	File      string      `json:"file"`
	ProjectID string      `json:"project_id"`
	Revision  RevisionRef `json:"revision"`
	pilot.PixelFrameReplacement
}

func ExportPixelFrameCopy(ctx context.Context, animation *pilot.PixelAnimation, frame int,
	drawing Store, revision, path string) (PixelFrameCopyExport, error) {
	var empty PixelFrameCopyExport
	if !strings.EqualFold(filepath.Ext(path), ".aseprite") {
		return empty, errors.New("请选择 .aseprite 文件名。")
	}
	head, snapshots, err := drawing.ReadSnapshots(ctx, revision)
	if err != nil {
		return empty, err
	}
	var data bytes.Buffer
	selected := snapshots[0]
	edit, err := animation.WriteAsepriteFrameCopy(ctx, &data, frame, selected.Revision)
	if err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if err := saveExportOutput(path, data.Bytes()); err != nil {
		return empty, err
	}
	return PixelFrameCopyExport{File: path, ProjectID: head.ProjectID, Revision: selected.Ref, PixelFrameReplacement: edit}, nil
}

func ExportPixelFrameComparison(ctx context.Context, animation *pilot.PixelAnimation, reference, current int, path string) (PixelFrameComparisonExport, error) {
	var empty PixelFrameComparisonExport
	if !strings.EqualFold(filepath.Ext(path), ".png") {
		return empty, errors.New("请选择 .png 文件名。")
	}
	overlay, report, err := animation.CompareFrames(reference, current)
	if err != nil {
		return empty, err
	}
	var data bytes.Buffer
	if err := png.Encode(&data, overlay); err != nil {
		return empty, err
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if err := saveExportOutput(path, data.Bytes()); err != nil {
		return empty, err
	}
	return PixelFrameComparisonExport{Image: path, PixelFrameDifference: report}, nil
}

func ExportPixelAnimation(ctx context.Context, animation *pilot.PixelAnimation, format, path string) (PixelAnimationExport, error) {
	var empty PixelAnimationExport
	result := PixelAnimationExport{
		Size: [2]int{animation.Size.X, animation.Size.Y}, Frames: len(animation.Frames),
		Layers: animation.Layers, Actions: animation.Actions,
	}
	var data, metadata bytes.Buffer
	switch format {
	case "aseprite":
		if !strings.EqualFold(filepath.Ext(path), ".aseprite") {
			return empty, errors.New("请选择 .aseprite 文件名。")
		}
		if err := animation.WriteAseprite(ctx, &data); err != nil {
			return empty, err
		}
		result.File = path
	case "spritesheet":
		if !strings.EqualFold(filepath.Ext(path), ".png") {
			return empty, errors.New("请选择 .png 文件名。")
		}
		result.Image = path
		result.Metadata = strings.TrimSuffix(path, filepath.Ext(path)) + ".json"
		if _, err := os.Lstat(result.Metadata); err == nil {
			return empty, &os.PathError{Op: "create", Path: result.Metadata, Err: os.ErrExist}
		} else if !errors.Is(err, os.ErrNotExist) {
			return empty, err
		}
		if err := animation.WriteSpriteSheet(ctx, &data, &metadata, filepath.Base(path)); err != nil {
			return empty, err
		}
	default:
		return empty, fmt.Errorf("E_SCHEMA: unsupported pixel animation format %q", format)
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if err := saveExportOutput(path, data.Bytes()); err != nil {
		return empty, err
	}
	if result.Metadata != "" {
		if err := saveExportOutput(result.Metadata, metadata.Bytes()); err != nil {
			return empty, errors.Join(err, os.Remove(path))
		}
	}
	return result, nil
}
