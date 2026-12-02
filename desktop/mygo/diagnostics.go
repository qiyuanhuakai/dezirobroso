package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"

	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

type diagnosticsTarget struct {
	referenceTarget
	revision workspace.RevisionRef
	profile  string
}

func (f *frame) diagnosticsTarget() diagnosticsTarget {
	return diagnosticsTarget{f.referenceTarget(), f.snapshot.Ref, f.snapshot.Revision.Profile}
}

type diagnosticHotspot struct {
	area    image.Rectangle
	pixels  int
	samples []image.Point
}

type studioDiagnostics struct {
	target             diagnosticsTarget
	name, referenceSHA string
	contours, colors   []diagnosticHotspot
	selected           *diagnosticHotspot
	candidates         *pilot.PixelPickSummary
	panel, showColors  bool
}

type diagnosticSample struct {
	XY    []int           `json:"xy"`
	Draft json.RawMessage `json:"draft"`
}

type diagnosticTile struct {
	Box      []int                         `json:"box_xyxy"`
	Samples  map[string][]diagnosticSample `json:"project_samples"`
	Contours struct {
		Missing int `json:"reference_unmatched_pixels"`
		Extra   int `json:"draft_unmatched_pixels"`
	} `json:"contours"`
	Appearance struct {
		ErrorPixels int `json:"interior_color_error_pixels"`
	} `json:"appearance"`
}

func readDiagnostics(path string, target diagnosticsTarget) (*studioDiagnostics, error) {
	const limit = 8 << 20
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("诊断报告超过 8 MB。")
	}
	var report struct {
		Format    string `json:"format"`
		Size      []int  `json:"canvas_size"`
		Reference struct {
			SHA string `json:"sha256"`
		} `json:"reference"`
		Contours []diagnosticTile `json:"contour_hotspots"`
		Colors   []diagnosticTile `json:"appearance_hotspots"`
		Linking  struct {
			Sources struct {
				Draft struct {
					ProjectID string                `json:"project_id"`
					Revision  workspace.RevisionRef `json:"revision"`
					Profile   string                `json:"render_profile"`
					Verified  bool                  `json:"verified_matching_rgba_pixels"`
				} `json:"draft"`
			} `json:"sources"`
		} `json:"project_linking"`
	}
	if err := json.Unmarshal(data, &report); err != nil || report.Format != "dezirobroso-reference-diagnostics-v1" {
		return nil, errors.New("请选择临摹诊断生成的 diagnostics.json。")
	}
	draft := report.Linking.Sources.Draft
	if !draft.Verified {
		return nil, errors.New("此报告未关联画稿工程。请使用 --draft-project 重新生成。")
	}
	if draft.ProjectID != target.projectID || draft.Revision != target.revision || draft.Profile != target.profile {
		return nil, errors.New("此报告对应的画稿版本与当前显示版本不同。")
	}
	if len(report.Size) != 2 || image.Pt(report.Size[0], report.Size[1]) != target.size {
		return nil, errors.New("诊断报告与画布的像素尺寸不同。")
	}
	sha, err := hex.DecodeString(report.Reference.SHA)
	if err != nil || len(sha) != 32 {
		return nil, errors.New("诊断报告缺少有效的参考图摘要。")
	}
	diagnostic := &studioDiagnostics{target: target, name: filepath.Base(path), referenceSHA: hex.EncodeToString(sha), panel: true}
	if diagnostic.contours, err = collectHotspots(report.Contours, target.size, false); err != nil {
		return nil, err
	}
	if diagnostic.colors, err = collectHotspots(report.Colors, target.size, true); err != nil {
		return nil, err
	}
	return diagnostic, nil
}

func collectHotspots(tiles []diagnosticTile, size image.Point, colorOnly bool) ([]diagnosticHotspot, error) {
	if len(tiles) > 128 {
		return nil, errors.New("每类最多显示 128 处热点。请缩小诊断的热点数量。")
	}
	result := make([]diagnosticHotspot, 0, len(tiles))
	for _, tile := range tiles {
		b := tile.Box
		if len(b) != 4 || b[0] < 0 || b[1] < 0 || b[2] <= b[0] || b[3] <= b[1] || b[2] > size.X || b[3] > size.Y {
			return nil, errors.New("报告中的热点范围超出了画布。")
		}
		area := image.Rect(b[0], b[1], b[2], b[3])
		limit := area.Dx() * area.Dy()
		count := tile.Appearance.ErrorPixels
		keys := []string{"interior_color_error"}
		if !colorOnly {
			missing, extra := tile.Contours.Missing, tile.Contours.Extra
			if missing < 0 || missing > limit || extra < 0 || extra > limit {
				return nil, errors.New("报告中的轮廓差异像素数无效。")
			}
			count = missing + extra
			keys = []string{"draft_unmatched", "reference_unmatched"}
			limit *= 2
		}
		if count < 1 || count > limit {
			return nil, fmt.Errorf("报告中坐标 (%d, %d) 的差异像素数无效。", b[0], b[1])
		}
		hotspot := diagnosticHotspot{area: area, pixels: count}
		seen := make(map[image.Point]bool)
		for _, key := range keys {
			for _, sample := range tile.Samples[key] {
				if len(sample.XY) != 2 || len(sample.Draft) == 0 || string(sample.Draft) == "null" {
					continue
				}
				point := image.Pt(sample.XY[0], sample.XY[1])
				if point.In(area) && !seen[point] {
					if len(hotspot.samples) == pilot.MaxPixelPickPoints {
						return nil, errors.New("报告中单个热点的采样点过多。")
					}
					seen[point] = true
					hotspot.samples = append(hotspot.samples, point)
				}
			}
		}
		result = append(result, hotspot)
	}
	return result, nil
}
