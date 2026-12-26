package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

type rasterSplitOptions struct {
	layer                                  int
	rect, mask, polygon, name, out         string
	project, group                         string
	commit                                 bool
}

func listRasterLayers(input string) error {
	document, err := pilot.OpenORA(input)
	if err != nil {
		return err
	}
	size := document.Bounds().Size()
	return printJSON(map[string]any{"name": document.Name(), "size_px": [2]int{size.X, size.Y}, "layers": document.Layers()})
}

func splitRasterFile(ctx context.Context, input string, options rasterSplitOptions) error {
	selections := 0
	for _, flag := range []string{options.rect, options.mask, options.polygon} {
		if flag != "" {
			selections++
		}
	}
	if options.layer < 1 || !strings.EqualFold(filepath.Ext(options.out), ".ora") || selections != 1 {
		return errors.New("E_SCHEMA: ora-split needs -layer, a new .ora output, and one of -rect, -mask or -polygon")
	}
	document, err := pilot.OpenORA(input)
	if err != nil {
		return err
	}
	var selection pilot.RasterSelection
	switch {
	case options.rect != "":
		area, err := rasterRectangle(options.rect)
		if err != nil {
			return err
		}
		selection.Area = area
	case options.polygon != "":
		selection.Polygon, err = readRasterPolygon(options.polygon)
		if err != nil {
			return err
		}
	default:
		file, err := os.Open(options.mask)
		if err != nil {
			return err
		}
		mask, err := pilot.ReadRasterSelectionMask(file, document.Bounds())
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
		selection.Mask = mask
	}
	id, err := document.SplitLayer(ctx, options.layer, options.name, selection)
	if err != nil {
		return err
	}
	output, err := os.OpenFile(options.out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	err = document.WriteORA(ctx, output)
	if err := errors.Join(err, output.Close(), ctx.Err()); err != nil {
		os.Remove(options.out)
		return err
	}
	resp := map[string]any{"path": options.out, "new_layer_id": id, "layers": document.Layers()}
	if options.commit && strings.TrimSpace(options.project) != "" {
		remImg, remRect, remName, err := document.LayerImage(options.layer)
		if err != nil {
			return err
		}
		newImg, newRect, newName, err := document.LayerImage(id)
		if err != nil {
			return err
		}
		commitRep, err := workspace.CommitSplitLayers(ctx, options.project, []workspace.SplitLayerSpec{
			{ID: remName, Name: remName, Image: remImg, CanvasRect: remRect, Group: options.group},
			{ID: newName, Name: newName, Image: newImg, CanvasRect: newRect, Group: options.group},
		}, workspace.CommitSplitOptions{
			Summary:           fmt.Sprintf("ora-split layer %d -> %s", options.layer, newName),
			GroupID:           options.group,
			CreateGroup:       options.group != "",
			OverwriteExisting: true,
			UpdateMotionParts: true,
		})
		if err != nil {
			return err
		}
		resp["project_commit"] = commitRep
	}
	return printJSON(resp)
}

func readRasterPolygon(path string) ([]image.Point, error) {
	const maxBytes = 64 << 10
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, errors.New("E_RESOURCE_LIMIT: polygon file exceeds 64 KiB")
	}
	var vertices [][]*int
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &vertices); err != nil ||
		len(vertices) < 3 || len(vertices) > pilot.MaxRasterPolygonVertices {
		return nil, fmt.Errorf("E_SCHEMA: -polygon needs an array of 3 to %d [x,y] vertices", pilot.MaxRasterPolygonVertices)
	}
	points := make([]image.Point, len(vertices))
	for i, pair := range vertices {
		if len(pair) != 2 || pair[0] == nil || pair[1] == nil {
			return nil, fmt.Errorf("E_SCHEMA: polygon vertex %d needs two integer coordinates", i+1)
		}
		points[i] = image.Pt(*pair[0], *pair[1])
	}
	return points, nil
}

func rasterRectangle(raw string) (image.Rectangle, error) {
	items := strings.Split(raw, ",")
	if len(items) != 4 {
		return image.Rectangle{}, errors.New("E_SCHEMA: -rect needs left,top,right,bottom")
	}
	var v [4]int
	for i, item := range items {
		n, err := strconv.Atoi(strings.TrimSpace(item))
		if err != nil {
			return image.Rectangle{}, fmt.Errorf("E_SCHEMA: invalid rectangle coordinate %q", item)
		}
		v[i] = n
	}
	if v[2] <= v[0] || v[3] <= v[1] {
		return image.Rectangle{}, errors.New("E_SCHEMA: -rect must select a nonempty area")
	}
	return image.Rect(v[0], v[1], v[2], v[3]), nil
}
