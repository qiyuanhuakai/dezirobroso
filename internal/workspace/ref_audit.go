package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"dezirobroso/internal/pilot"
)

type RefAuditOptions struct {
	ReferencePath string
	Revision      string
	Layers        []string
	OutDir        string
	ProposePath   string
	MaxDelta      float64
}

type RefAuditFinding struct {
	Kind     string  `json:"kind"`
	Severity string  `json:"severity"`
	LayerID  string  `json:"layer_id"`
	PartID   string  `json:"part_id"`
	Metric   float64 `json:"metric"`
	Message  string  `json:"message"`
}

type RefLayerReport struct {
	LayerID      string  `json:"layer_id"`
	Marks        int     `json:"marks"`
	VisiblePx    int     `json:"visible_px"`
	OccludedPx   int     `json:"occluded_px"`
	OcclusionPct float64 `json:"occlusion_pct"`
	DeltaEP50    float64 `json:"delta_e_p50"`
	DeltaEP95    float64 `json:"delta_e_p95"`
	MeanRGBDiff  float64 `json:"mean_rgb_diff"`
	ImpactScore  float64 `json:"impact_score"`
	RefMedianRGB [3]int  `json:"ref_median_rgb"`
	CurMedianRGB [3]int  `json:"cur_median_rgb"`
}

type RefAuditReport struct {
	Status        string            `json:"status"`
	ProjectID     string            `json:"project_id,omitempty"`
	RevisionID    string            `json:"revision_id"`
	Canvas        [2]int            `json:"canvas_px"`
	ReferencePath string            `json:"reference_path"`
	SilhouetteIoU float64           `json:"silhouette_iou"`
	MeanRGBDiff   float64           `json:"mean_rgb_diff"`
	DeltaEP50     float64           `json:"delta_e_p50"`
	DeltaEP95     float64           `json:"delta_e_p95"`
	Layers        []RefLayerReport  `json:"layers"`
	Findings      []RefAuditFinding `json:"findings"`
	ProposedOps   int               `json:"proposed_ops,omitempty"`
	ProposePath   string            `json:"propose_path,omitempty"`
	BoardPath     string            `json:"board_path,omitempty"`
	ReportPath    string            `json:"report_path,omitempty"`
}

// RunRefAudit performs an occlusion-aware comparison between a Dezirobroso project
// and a reference PNG, detects common layer hygiene defects (occluded color leaks,
// banded flat gradients, jagged pixel-traced contours, interior cutout holes), and
// optionally generates a diagnostic board and an occlusion-safe plan request.
func RunRefAudit(ctx context.Context, projectPath string, opts RefAuditOptions) (RefAuditReport, error) {
	if opts.ReferencePath == "" {
		return RefAuditReport{}, errors.New("E_SCHEMA: ref-audit requires -ref REFERENCE.png")
	}
	if opts.MaxDelta <= 0 {
		opts.MaxDelta = 18.0
	}

	info, err := os.Stat(projectPath)
	if err != nil {
		return RefAuditReport{}, err
	}
	var (
		projectID string
		revNumber int
		revID     string
		rev       pilot.Revision
	)
	if info.IsDir() {
		head, snapshots, err := (Store{Dir: projectPath}).ReadSnapshots(ctx, opts.Revision)
		if err != nil {
			return RefAuditReport{}, err
		}
		projectID = head.ProjectID
		revNumber = snapshots[0].Ref.Number
		rev = snapshots[0].Revision
		revID = rev.ID
	} else {
		p, err := pilot.Load(projectPath)
		if err != nil {
			return RefAuditReport{}, err
		}
		rev, err = p.Find(opts.Revision)
		if err != nil {
			return RefAuditReport{}, err
		}
		revID = rev.ID
	}

	refImg, err := loadAndResizeReference(opts.ReferencePath, rev.Width, rev.Height)
	if err != nil {
		return RefAuditReport{}, fmt.Errorf("E_IO: load reference %q: %w", opts.ReferencePath, err)
	}
	compImg, err := pilot.RenderContext(ctx, rev, "full", "")
	if err != nil {
		return RefAuditReport{}, err
	}

	w, h := rev.Width, rev.Height
	nPx := w * h
	layerFilter := make(map[string]bool, len(opts.Layers))
	for _, id := range opts.Layers {
		if id = strings.TrimSpace(id); id != "" {
			layerFilter[id] = true
		}
	}

	// Render isolated layers concurrently to compute exact front-to-back visibility masks.
	layerImgs := make([]*image.NRGBA, len(rev.Layers))
	sem := make(chan struct{}, max(1, min(runtime.GOMAXPROCS(0), 8)))
	var (
		wg       sync.WaitGroup
		renderMu sync.Mutex
		firstErr error
	)
	for i := range rev.Layers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			img, rerr := pilot.RenderContext(ctx, rev, "full", rev.Layers[idx].ID)
			if rerr != nil {
				renderMu.Lock()
				if firstErr == nil {
					firstErr = rerr
				}
				renderMu.Unlock()
				return
			}
			layerImgs[idx] = img
		}(i)
	}
	wg.Wait()
	if firstErr != nil {
		return RefAuditReport{}, firstErr
	}

	// Front-to-back visibility attribution: owner[p] = index of top unoccluded layer (-1 if none).
	owner := make([]int16, nPx)
	for i := range owner {
		owner[i] = -1
	}
	trans := make([]float32, nPx)
	for i := range trans {
		trans[i] = 1.0
	}
	visibleCounts := make([]int, len(rev.Layers))
	occludedCounts := make([]int, len(rev.Layers))

	for li := len(rev.Layers) - 1; li >= 0; li-- {
		if rev.Layers[li].Alternate {
			continue
		}
		pix := layerImgs[li].Pix
		for p := range nPx {
			a := float32(pix[p*4+3]) / 255.0
			if a < 0.02 {
				continue
			}
			if a >= 0.45 {
				if trans[p] >= 0.72 {
					if owner[p] < 0 {
						owner[p] = int16(li)
					}
					visibleCounts[li]++
				} else if trans[p] < 0.35 {
					occludedCounts[li]++
				}
			}
			trans[p] *= (1.0 - a)
		}
	}

	// Global metrics + per-layer error collection on unoccluded visible pixels only.
	var (
		inter, union int
		sumRGBDiff   float64
		fgCount      int
		globalDE     []float64
	)
	layerDEs := make([][]float64, len(rev.Layers))
	layerRGBSum := make([]float64, len(rev.Layers))
	layerRefR := make([][]uint8, len(rev.Layers))
	layerRefG := make([][]uint8, len(rev.Layers))
	layerRefB := make([][]uint8, len(rev.Layers))
	layerCurR := make([][]uint8, len(rev.Layers))
	layerCurG := make([][]uint8, len(rev.Layers))
	layerCurB := make([][]uint8, len(rev.Layers))
	layerOverflow := make([]int, len(rev.Layers))
	// Row luminance profiles for horizontal seam-band detection (per layer, per row)
	layerRowCurSum := make([][]float64, len(rev.Layers))
	layerRowRefSum := make([][]float64, len(rev.Layers))
	layerRowCnt := make([][]int, len(rev.Layers))
	layerCurGradSum := make([]float64, len(rev.Layers))
	layerRefGradSum := make([]float64, len(rev.Layers))
	layerGradCnt := make([]int, len(rev.Layers))

	// Precompute grayscale luminance grids for fast Sobel edge clarity comparison
	refLum := make([]float32, nPx)
	curLum := make([]float32, nPx)
	for p := range nPx {
		rr, rg, rb := compositeWhite(refImg.Pix[p*4 : p*4+4])
		cr, cg, cb := compositeWhite(compImg.Pix[p*4 : p*4+4])
		refLum[p] = 0.299*float32(rr) + 0.587*float32(rg) + 0.114*float32(rb)
		curLum[p] = 0.299*float32(cr) + 0.587*float32(cg) + 0.114*float32(cb)
	}

	deMap := make([]float32, nPx)
	for p := range nPx {
		ra := refImg.Pix[p*4+3]
		ca := compImg.Pix[p*4+3]
		rFg := ra > 20 && !(refImg.Pix[p*4] > 248 && refImg.Pix[p*4+1] > 248 && refImg.Pix[p*4+2] > 248)
		cFg := ca > 20
		if rFg && cFg {
			inter++
		}
		if rFg || cFg {
			union++
		}
		rr, rg, rb := compositeWhite(refImg.Pix[p*4 : p*4+4])
		cr, cg, cb := compositeWhite(compImg.Pix[p*4 : p*4+4])
		dr, dg, db := float64(rr)-float64(cr), float64(rg)-float64(cg), float64(rb)-float64(cb)
		rgbDiff := math.Sqrt(dr*dr + dg*dg + db*db)
		de := deltaE76(rr, rg, rb, cr, cg, cb)
		deMap[p] = float32(de)

		if rFg || cFg {
			fgCount++
			sumRGBDiff += rgbDiff
			globalDE = append(globalDE, de)
		}
		if li := owner[p]; li >= 0 {
			layerDEs[li] = append(layerDEs[li], de)
			layerRGBSum[li] += rgbDiff
			layerRefR[li] = append(layerRefR[li], rr)
			layerRefG[li] = append(layerRefG[li], rg)
			layerRefB[li] = append(layerRefB[li], rb)
			layerCurR[li] = append(layerCurR[li], cr)
			layerCurG[li] = append(layerCurG[li], cg)
			layerCurB[li] = append(layerCurB[li], cb)
			if cFg && !rFg {
				layerOverflow[li]++
			}
			y := p / w
			x := p - y*w
			if layerRowCnt[li] == nil {
				layerRowCurSum[li] = make([]float64, h)
				layerRowRefSum[li] = make([]float64, h)
				layerRowCnt[li] = make([]int, h)
			}
			layerRowCurSum[li][y] += float64(curLum[p])
			layerRowRefSum[li][y] += float64(refLum[p])
			layerRowCnt[li][y]++
			if x > 0 && x < w-1 && y > 0 && y < h-1 {
				cgx := float64(curLum[p+1] - curLum[p-1])
				cgy := float64(curLum[p+w] - curLum[p-w])
				rgx := float64(refLum[p+1] - refLum[p-1])
				rgy := float64(refLum[p+w] - refLum[p-w])
				layerCurGradSum[li] += math.Hypot(cgx, cgy)
				layerRefGradSum[li] += math.Hypot(rgx, rgy)
				layerGradCnt[li]++
			}
		}
	}

	iou := 1.0
	if union > 0 {
		iou = float64(inter) / float64(union)
	}
	meanRGB := 0.0
	if fgCount > 0 {
		meanRGB = sumRGBDiff / float64(fgCount)
	}

	var (
		layerReports []RefLayerReport
		findings     []RefAuditFinding
	)
	layerMedianRef := make([][3]uint8, len(rev.Layers))

	for li, layer := range rev.Layers {
		if len(layerFilter) > 0 && !layerFilter[layer.ID] {
			continue
		}
		vis := visibleCounts[li]
		occ := occludedCounts[li]
		occPct := 0.0
		if vis+occ > 0 {
			occPct = 100.0 * float64(occ) / float64(vis+occ)
		}
		de50, de95 := percentile(layerDEs[li], 0.50), percentile(layerDEs[li], 0.95)
		mRGB := 0.0
		if len(layerDEs[li]) > 0 {
			mRGB = layerRGBSum[li] / float64(len(layerDEs[li]))
		}
		rm := [3]uint8{medianU8(layerRefR[li]), medianU8(layerRefG[li]), medianU8(layerRefB[li])}
		cm := [3]uint8{medianU8(layerCurR[li]), medianU8(layerCurG[li]), medianU8(layerCurB[li])}
		layerMedianRef[li] = rm
		impact := de50 * math.Sqrt(float64(max(1, vis))) / 100.0
		layerReports = append(layerReports, RefLayerReport{
			LayerID:      layer.ID,
			Marks:        len(layer.Marks),
			VisiblePx:    vis,
			OccludedPx:   occ,
			OcclusionPct: round2(occPct),
			DeltaEP50:    round2(de50),
			DeltaEP95:    round2(de95),
			MeanRGBDiff:  round2(mRGB),
			ImpactScore:  round2(impact),
			RefMedianRGB: [3]int{int(rm[0]), int(rm[1]), int(rm[2])},
			CurMedianRGB: [3]int{int(cm[0]), int(cm[1]), int(cm[2])},
		})

		// Automated hygiene checks on this layer:
		findings = append(findings, detectLayerFindings(rev, layer, rm, vis)...)
		// 5. Silhouette overflow detector (protruding excess geometry outside reference foreground!)
		if vis >= 400 {
			ovRatio := float64(layerOverflow[li]) / float64(vis)
			if ovRatio >= 0.30 {
				findings = append(findings, RefAuditFinding{
					Kind:     "silhouette_overflow",
					Severity: "high",
					LayerID:  layer.ID,
					PartID:   layer.ID,
					Metric:   round2(ovRatio * 100.0),
					Message:  fmt.Sprintf("layer %s has %.1f%% of its visible pixels (%d/%d) protruding outside reference silhouette", layer.ID, ovRatio*100.0, layerOverflow[li], vis),
				})
			}
		}
		// 6. Horizontal seam / shading cutoff band detector inside large layers
		if vis >= 2500 && layerRowCnt[li] != nil {
			maxJump, maxJumpRef, maxJumpY := 0.0, 0.0, -1
			for y := 4; y < h-4; y++ {
				if layerRowCnt[li][y-2] < 24 || layerRowCnt[li][y+2] < 24 {
					continue
				}
				cUp := layerRowCurSum[li][y-2] / float64(layerRowCnt[li][y-2])
				cDn := layerRowCurSum[li][y+2] / float64(layerRowCnt[li][y+2])
				rUp := layerRowRefSum[li][y-2] / float64(layerRowCnt[li][y-2])
				rDn := layerRowRefSum[li][y+2] / float64(layerRowCnt[li][y+2])
				cj := math.Abs(cDn - cUp)
				rj := math.Abs(rDn - rUp)
				if cj > maxJump && cj >= 12.0 && cj >= rj*2.1+4.0 {
					maxJump, maxJumpRef, maxJumpY = cj, rj, y
				}
			}
			if maxJumpY >= 0 {
				findings = append(findings, RefAuditFinding{
					Kind:     "horizontal_seam_band",
					Severity: "high",
					LayerID:  layer.ID,
					PartID:   layer.ID,
					Metric:   round2(maxJump),
					Message:  fmt.Sprintf("layer %s has an abrupt horizontal luminance seam at y=%d (step=%.1f vs ref %.1f)", layer.ID, maxJumpY, maxJump, maxJumpRef),
				})
			}
		}
		// 7. Edge clarity deficit detector (blurry / muddy hair tips or locks vs crisp reference!)
		if layerGradCnt[li] >= 1800 {
			curSharp := layerCurGradSum[li] / float64(layerGradCnt[li])
			refSharp := layerRefGradSum[li] / float64(layerGradCnt[li])
			if refSharp >= 10.0 && curSharp/refSharp < 0.65 {
				findings = append(findings, RefAuditFinding{
					Kind:     "edge_clarity_deficit",
					Severity: "medium",
					LayerID:  layer.ID,
					PartID:   layer.ID,
					Metric:   round2(curSharp / refSharp),
					Message:  fmt.Sprintf("layer %s edge clarity is %.0f%% of reference (grad %.1f vs ref %.1f — looks blurry/muddy)", layer.ID, 100.0*curSharp/refSharp, curSharp, refSharp),
				})
			}
		}
		// 8. Flat uncovered color-slab detector on hair layers (catches naked flat base lobes outside drawn locks!)
		if vis >= 2500 && strings.Contains(strings.ToLower(layer.ID), "rear") {
			const tile = 28
			flatTiles := 0
			worstStd := 999.0
			for ty := 0; ty < h; ty += tile {
				for tx := 0; tx < w; tx += tile {
					cnt := 0
					var cSum, cSq, rSum, rSq float64
					for y := ty; y < min(h, ty+tile); y++ {
						row := y * w
						for x := tx; x < min(w, tx+tile); x++ {
							p := row + x
							if int(owner[p]) != li {
								continue
							}
							cl := float64(curLum[p])
							rl := float64(refLum[p])
							cSum += cl
							cSq += cl * cl
							rSum += rl
							rSq += rl * rl
							cnt++
						}
					}
					if cnt < 320 {
						continue
					}
					fn := float64(cnt)
					cVar := cSq/fn - (cSum/fn)*(cSum/fn)
					rVar := rSq/fn - (rSum/fn)*(rSum/fn)
					if cVar < 0 {
						cVar = 0
					}
					if rVar < 0 {
						rVar = 0
					}
					cStd := math.Sqrt(cVar)
					rStd := math.Sqrt(rVar)
					if cStd < 2.6 && rStd >= 4.5 {
						flatTiles++
						if cStd < worstStd {
							worstStd = cStd
						}
					}
				}
			}
			if flatTiles >= 2 {
				findings = append(findings, RefAuditFinding{
					Kind:     "flat_color_slab",
					Severity: "high",
					LayerID:  layer.ID,
					PartID:   layer.ID,
					Metric:   float64(flatTiles),
					Message:  fmt.Sprintf("hair layer %s has %d flat uncovered color-slab tiles (min lum std=%.2f vs textured ref >=4.5) — outer silhouette lobes lack strand shading", layer.ID, flatTiles, worstStd),
				})
			}
		}
	}

	sort.Slice(layerReports, func(i, j int) bool {
		return layerReports[i].ImpactScore > layerReports[j].ImpactScore
	})
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].Severity != findings[j].Severity {
			return severityRank(findings[i].Severity) < severityRank(findings[j].Severity)
		}
		return findings[i].Metric > findings[j].Metric
	})

	report := RefAuditReport{
		Status:        "ok",
		ProjectID:     projectID,
		RevisionID:    revID,
		Canvas:        [2]int{w, h},
		ReferencePath: opts.ReferencePath,
		SilhouetteIoU: round4(iou),
		MeanRGBDiff:   round2(meanRGB),
		DeltaEP50:     round2(percentile(globalDE, 0.50)),
		DeltaEP95:     round2(percentile(globalDE, 0.95)),
		Layers:        layerReports,
		Findings:      findings,
	}

	// Optional occlusion-safe color calibration proposal (strictly visible pixels!).
	if opts.ProposePath != "" {
		ops := buildOcclusionSafeColorOps(rev, layerFilter, visibleCounts, layerRefR, layerRefG, layerRefB, layerCurR, layerCurG, layerCurB, opts.MaxDelta)
		req := map[string]any{
			"protocol_version": "0.1",
			"request_id":       fmt.Sprintf("ref-audit-calibrate-r%03d", revNumber),
			"project_id":       projectID,
			"base_revision":    revNumber,
			"allowed_write_ids": collectPartIDs(ops),
			"ops":              ops,
		}
		if err := os.MkdirAll(filepath.Dir(opts.ProposePath), 0o755); err != nil {
			return RefAuditReport{}, err
		}
		raw, err := json.MarshalIndent(req, "", "  ")
		if err != nil {
			return RefAuditReport{}, err
		}
		if err := os.WriteFile(opts.ProposePath, raw, 0o644); err != nil {
			return RefAuditReport{}, err
		}
		report.ProposedOps = len(ops)
		report.ProposePath = opts.ProposePath
	}

	// Optional report directory with JSON + 4-panel visual diagnostic board.
	if opts.OutDir != "" {
		if err := os.MkdirAll(opts.OutDir, 0o755); err != nil {
			return RefAuditReport{}, err
		}
		boardPath := filepath.Join(opts.OutDir, "ref-audit-board.png")
		if err := writeRefAuditBoard(boardPath, refImg, compImg, deMap, owner, layerDEs); err != nil {
			return RefAuditReport{}, err
		}
		report.BoardPath = boardPath
		reportPath := filepath.Join(opts.OutDir, "ref-audit.json")
		report.ReportPath = reportPath
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return RefAuditReport{}, err
		}
		if err := os.WriteFile(reportPath, raw, 0o644); err != nil {
			return RefAuditReport{}, err
		}
	}

	return report, nil
}

func detectLayerFindings(rev pilot.Revision, layer pilot.Layer, refMedian [3]uint8, visiblePx int) []RefAuditFinding {
	var out []RefAuditFinding
	if visiblePx < 50 {
		return out
	}

	// 1. Occluded color leak detector: semi-transparent large traced shade blobs whose color
	// diverges sharply from the layer's own visible palette (e.g. brown hair color on pink skirt).
	for _, m := range layer.Marks {
		if m.Stage != pilot.Shade || m.Color == "" || len(m.Path) < 1200 {
			continue
		}
		if m.Opacity == nil || *m.Opacity == 0 || *m.Opacity > 40000 {
			continue
		}
		r, g, b, ok := parseHexRGB(m.Color)
		if !ok {
			continue
		}
		// Skip near-white specular highlights.
		if r > 235 && g > 230 && b > 230 {
			continue
		}
		de := deltaE76(r, g, b, refMedian[0], refMedian[1], refMedian[2])
		if de > 32.0 {
			out = append(out, RefAuditFinding{
				Kind:     "occluded_color_leak",
				Severity: "high",
				LayerID:  layer.ID,
				PartID:   m.ID,
				Metric:   round2(de),
				Message:  fmt.Sprintf("traced shade %s (%s, op=%d, len=%d) diverges by dE=%.1f from layer visible palette rgb(%d,%d,%d)", m.ID, m.Color, *m.Opacity, len(m.Path), de, refMedian[0], refMedian[1], refMedian[2]),
			})
		}
	}

	// 2. Banded flat gradient detector: >= 5 consecutive opaque rectangular fills with abrupt luminance jumps.
	var bandRGBs [][3]uint8
	var bandIDs []string
	for _, m := range layer.Marks {
		isOpaque := m.Opacity == nil || *m.Opacity >= 60000
		if (m.Stage == pilot.Base || m.Stage == pilot.Shade) && isOpaque && len(m.Path) > 0 && len(m.Path) <= 100 && m.Color != "" {
			if r, g, b, ok := parseHexRGB(m.Color); ok {
				bandRGBs = append(bandRGBs, [3]uint8{r, g, b})
				bandIDs = append(bandIDs, m.ID)
			}
		}
	}
	if len(bandRGBs) >= 5 {
		maxJump := 0.0
		reversals := 0
		prevLum := 0.0
		prevDir := 0
		for i, rgb := range bandRGBs {
			lum := 0.299*float64(rgb[0]) + 0.587*float64(rgb[1]) + 0.114*float64(rgb[2])
			if i > 0 {
				jump := deltaE76(rgb[0], rgb[1], rgb[2], bandRGBs[i-1][0], bandRGBs[i-1][1], bandRGBs[i-1][2])
				if jump > maxJump {
					maxJump = jump
				}
				dir := 0
				if lum-prevLum > 4.0 {
					dir = 1
				} else if lum-prevLum < -4.0 {
					dir = -1
				}
				if dir != 0 && prevDir != 0 && dir != prevDir {
					reversals++
				}
				if dir != 0 {
					prevDir = dir
				}
			}
			prevLum = lum
		}
		if maxJump >= 7.5 || reversals >= 2 {
			out = append(out, RefAuditFinding{
				Kind:     "banded_gradient",
				Severity: "medium",
				LayerID:  layer.ID,
				PartID:   bandIDs[0],
				Metric:   round2(maxJump),
				Message:  fmt.Sprintf("%d opaque flat gradient bands in %s show max step dE=%.1f and %d luminance reversals (causes visible color blocks)", len(bandRGBs), layer.ID, maxJump, reversals),
			})
		}
	}

	// 3. Jagged contour detector on marks and clips used by this layer.
	seenShapes := make(map[string]bool)
	for _, m := range layer.Marks {
		if len(m.Path) >= 2500 {
			if score, sharp := pathJaggedness(m.Path); sharp >= 18 && score >= 0.18 {
				out = append(out, RefAuditFinding{
					Kind:     "jagged_contour",
					Severity: "medium",
					LayerID:  layer.ID,
					PartID:   m.ID,
					Metric:   round2(score * 100),
					Message:  fmt.Sprintf("mark %s has %d sharp short-chord reversals (jaggedness=%.1f%%)", m.ID, sharp, score*100),
				})
			}
		}
		if m.Clip != "" && !seenShapes[m.Clip] {
			seenShapes[m.Clip] = true
			if sh, ok := rev.Shapes[m.Clip]; ok {
				// 4. Interior cutout hole detector on multi-subpath clips.
				subs := splitSVGSubpaths(sh.Path)
				if len(subs) > 1 {
					mainArea := subpathBBoxArea(subs[0])
					for si := 1; si < len(subs); si++ {
						subArea := subpathBBoxArea(subs[si])
						if mainArea > 0 && subArea/mainArea < 0.025 {
							out = append(out, RefAuditFinding{
								Kind:     "interior_hole",
								Severity: "low",
								LayerID:  layer.ID,
								PartID:   m.Clip,
								Metric:   round2(100.0 * subArea / mainArea),
								Message:  fmt.Sprintf("clip %s subpath[%d] covers %.2f%% of main silhouette (potential unintended cutout hole)", m.Clip, si, 100.0*subArea/mainArea),
							})
						}
					}
				}
			}
		}
	}

	return out
}

func buildOcclusionSafeColorOps(
	rev pilot.Revision,
	layerFilter map[string]bool,
	visibleCounts []int,
	layerRefR, layerRefG, layerRefB, layerCurR, layerCurG, layerCurB [][]uint8,
	maxDelta float64,
) []map[string]any {
	var ops []map[string]any
	for li, layer := range rev.Layers {
		if len(layerFilter) > 0 && !layerFilter[layer.ID] {
			continue
		}
		if visibleCounts[li] < 250 {
			continue
		}
		rm := [3]int{int(medianU8(layerRefR[li])), int(medianU8(layerRefG[li])), int(medianU8(layerRefB[li]))}
		cm := [3]int{int(medianU8(layerCurR[li])), int(medianU8(layerCurG[li])), int(medianU8(layerCurB[li]))}
		dr := clampFloat(float64(rm[0]-cm[0]), -maxDelta, maxDelta)
		dg := clampFloat(float64(rm[1]-cm[1]), -maxDelta, maxDelta)
		db := clampFloat(float64(rm[2]-cm[2]), -maxDelta, maxDelta)
		if math.Abs(dr)+math.Abs(dg)+math.Abs(db) < 6.0 {
			continue
		}
		// Apply conservative 65% visible-palette shift to base/opaque fills only.
		for _, m := range layer.Marks {
			if (m.Stage != pilot.Base && m.Stage != pilot.Shade) || (m.Opacity != nil && *m.Opacity < 55000) || m.Color == "" {
				continue
			}
			r, g, b, ok := parseHexRGB(m.Color)
			if !ok {
				continue
			}
			nr := clampInt(int(math.Round(float64(r)+0.65*dr)), 0, 255)
			ng := clampInt(int(math.Round(float64(g)+0.65*dg)), 0, 255)
			nb := clampInt(int(math.Round(float64(b)+0.65*db)), 0, 255)
			if nr == int(r) && ng == int(g) && nb == int(b) {
				continue
			}
			ops = append(ops, map[string]any{
				"op":      "set_material_rgb",
				"part_id": m.ID,
				"slot":    string(m.Stage),
				"rgb":     []int{nr, ng, nb},
			})
		}
	}
	return ops
}

func collectPartIDs(ops []map[string]any) []string {
	seen := make(map[string]bool, len(ops))
	var ids []string
	for _, op := range ops {
		if id, ok := op["part_id"].(string); ok && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func writeRefAuditBoard(outPath string, refImg, compImg *image.NRGBA, deMap []float32, owner []int16, layerDEs [][]float64) error {
	w, h := refImg.Bounds().Dx(), refImg.Bounds().Dy()
	// Downscale 2x for compact 4-panel board when canvas >= 1024.
	step := 1
	if w >= 1024 {
		step = 2
	}
	pw, ph := w/step, h/step
	board := image.NewNRGBA(image.Rect(0, 0, pw*4, ph))

	// Precompute per-layer p50 dE to color the 4th visibility-layer panel.
	layerP50 := make([]float64, len(layerDEs))
	for i := range layerDEs {
		layerP50[i] = percentile(layerDEs[i], 0.50)
	}

	for y := range ph {
		sy := y * step
		for x := range pw {
			sx := x * step
			p := sy*w + sx
			rr, rg, rb := compositeWhite(refImg.Pix[p*4 : p*4+4])
			cr, cg, cb := compositeWhite(compImg.Pix[p*4 : p*4+4])
			board.SetNRGBA(x, y, color.NRGBA{rr, rg, rb, 255})
			board.SetNRGBA(pw+x, y, color.NRGBA{cr, cg, cb, 255})

			// Panel 3: pixel-level dE heatmap.
			v := clampFloat(float64(deMap[p])/35.0, 0, 1)
			hr, hg, hb := heatColor(v)
			board.SetNRGBA(pw*2+x, y, color.NRGBA{hr, hg, hb, 255})

			// Panel 4: visibility-attributed per-layer hotspot map (only unoccluded pixels!).
			if li := owner[p]; li >= 0 {
				lv := clampFloat(layerP50[li]/20.0, 0, 1)
				lr, lg, lb := heatColor(lv)
				board.SetNRGBA(pw*3+x, y, color.NRGBA{lr, lg, lb, 255})
			} else {
				board.SetNRGBA(pw*3+x, y, color.NRGBA{18, 16, 28, 255})
			}
		}
	}

	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, board)
}

func heatColor(v float64) (uint8, uint8, uint8) {
	r := clampInt(int(math.Round(clampFloat(v*2.0, 0, 1)*255)), 0, 255)
	g := clampInt(int(math.Round(clampFloat((v-0.35)*2.0, 0, 1)*215)), 0, 255)
	b := clampInt(int(math.Round(clampFloat((1.0-v)*0.55, 0, 1)*130)), 0, 255)
	return uint8(r), uint8(g), uint8(b)
}

func loadAndResizeReference(path string, targetW, targetH int) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	sb := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, targetW, targetH))
	if sb.Dx() == targetW && sb.Dy() == targetH {
		for y := range targetH {
			for x := range targetW {
				dst.Set(x, y, color.NRGBAModel.Convert(src.At(sb.Min.X+x, sb.Min.Y+y)))
			}
		}
		return dst, nil
	}
	sxScale := float64(sb.Dx()) / float64(targetW)
	syScale := float64(sb.Dy()) / float64(targetH)
	for y := range targetH {
		fy := (float64(y)+0.5)*syScale - 0.5
		y0 := clampInt(int(math.Floor(fy)), 0, sb.Dy()-1)
		y1 := clampInt(y0+1, 0, sb.Dy()-1)
		wy := clampFloat(fy-float64(y0), 0, 1)
		for x := range targetW {
			fx := (float64(x)+0.5)*sxScale - 0.5
			x0 := clampInt(int(math.Floor(fx)), 0, sb.Dx()-1)
			x1 := clampInt(x0+1, 0, sb.Dx()-1)
			wx := clampFloat(fx-float64(x0), 0, 1)
			c00 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y1)).(color.NRGBA)
			dst.SetNRGBA(x, y, color.NRGBA{
				R: bilerpU8(c00.R, c10.R, c01.R, c11.R, wx, wy),
				G: bilerpU8(c00.G, c10.G, c01.G, c11.G, wx, wy),
				B: bilerpU8(c00.B, c10.B, c01.B, c11.B, wx, wy),
				A: bilerpU8(c00.A, c10.A, c01.A, c11.A, wx, wy),
			})
		}
	}
	return dst, nil
}

func bilerpU8(v00, v10, v01, v11 uint8, wx, wy float64) uint8 {
	top := float64(v00)*(1-wx) + float64(v10)*wx
	bot := float64(v01)*(1-wx) + float64(v11)*wx
	return uint8(clampInt(int(math.Round(top*(1-wy)+bot*wy)), 0, 255))
}

func compositeWhite(rgba []uint8) (uint8, uint8, uint8) {
	a := int(rgba[3])
	if a == 255 {
		return rgba[0], rgba[1], rgba[2]
	}
	if a == 0 {
		return 255, 255, 255
	}
	inv := 255 - a
	r := (int(rgba[0])*a + 255*inv + 127) / 255
	g := (int(rgba[1])*a + 255*inv + 127) / 255
	b := (int(rgba[2])*a + 255*inv + 127) / 255
	return uint8(r), uint8(g), uint8(b)
}

func deltaE76(r1, g1, b1, r2, g2, b2 uint8) float64 {
	l1, a1, bb1 := srgbToLab(r1, g1, b1)
	l2, a2, bb2 := srgbToLab(r2, g2, b2)
	dl, da, db := l1-l2, a1-a2, bb1-bb2
	return math.Sqrt(dl*dl + da*da + db*db)
}

func srgbToLab(r8, g8, b8 uint8) (float64, float64, float64) {
	lin := func(u uint8) float64 {
		v := float64(u) / 255.0
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	r, g, b := lin(r8), lin(g8), lin(b8)
	x := (r*0.4124564 + g*0.3575761 + b*0.1804375) / 0.95047
	y := (r*0.2126729 + g*0.7151522 + b*0.0721750) / 1.00000
	z := (r*0.0193339 + g*0.1191920 + b*0.9503041) / 1.08883
	f := func(t float64) float64 {
		if t > 0.008856 {
			return math.Cbrt(t)
		}
		return 7.787*t + 16.0/116.0
	}
	fx, fy, fz := f(x), f(y), f(z)
	return 116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)
}

func parseHexRGB(hex string) (uint8, uint8, uint8, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(hex), "#")
	if len(s) != 6 {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return uint8(v >> 16), uint8((v >> 8) & 0xff), uint8(v & 0xff), true
}

func splitSVGSubpaths(d string) []string {
	var out []string
	start := -1
	for i := range len(d) {
		if d[i] == 'M' || d[i] == 'm' {
			if start >= 0 {
				if sub := strings.TrimSpace(d[start:i]); sub != "" {
					out = append(out, sub)
				}
			}
			start = i
		}
	}
	if start >= 0 {
		if sub := strings.TrimSpace(d[start:]); sub != "" {
			out = append(out, sub)
		}
	}
	return out
}

func subpathBBoxArea(sub string) float64 {
	fields := strings.Fields(sub)
	minX, minY := math.MaxFloat64, math.MaxFloat64
	maxX, maxY := -math.MaxFloat64, -math.MaxFloat64
	var nums []float64
	for _, tok := range fields {
		if v, err := strconv.ParseFloat(tok, 64); err == nil {
			nums = append(nums, v)
		}
	}
	for i := 0; i+1 < len(nums); i += 2 {
		x, y := nums[i], nums[i+1]
		if x < minX {
			minX = x
		}
		if x > maxX {
			maxX = x
		}
		if y < minY {
			minY = y
		}
		if y > maxY {
			maxY = y
		}
	}
	if maxX <= minX || maxY <= minY {
		return 0
	}
	return (maxX - minX) * (maxY - minY)
}

func pathJaggedness(d string) (float64, int) {
	tokens := strings.Fields(d)
	type pt struct{ x, y float64 }
	var pts []pt
	for i := 0; i < len(tokens); {
		cmd := tokens[i]
		i++
		switch cmd {
		case "M", "L":
			if i+1 < len(tokens) {
				x, _ := strconv.ParseFloat(tokens[i], 64)
				y, _ := strconv.ParseFloat(tokens[i+1], 64)
				pts = append(pts, pt{x, y})
				i += 2
			}
		case "Q":
			if i+3 < len(tokens) {
				x, _ := strconv.ParseFloat(tokens[i+2], 64)
				y, _ := strconv.ParseFloat(tokens[i+3], 64)
				pts = append(pts, pt{x, y})
				i += 4
			}
		case "C":
			if i+5 < len(tokens) {
				x, _ := strconv.ParseFloat(tokens[i+4], 64)
				y, _ := strconv.ParseFloat(tokens[i+5], 64)
				pts = append(pts, pt{x, y})
				i += 6
			}
		}
	}
	if len(pts) < 12 {
		return 0, 0
	}
	sharp := 0
	shortSegs := 0
	for i := 1; i+1 < len(pts); i++ {
		ax, ay := pts[i].x-pts[i-1].x, pts[i].y-pts[i-1].y
		bx, by := pts[i+1].x-pts[i].x, pts[i+1].y-pts[i].y
		la, lb := math.Hypot(ax, ay), math.Hypot(bx, by)
		if la < 0.25 || lb < 0.25 || la > 8.0 || lb > 8.0 {
			continue
		}
		shortSegs++
		cosA := clampFloat((ax*bx+ay*by)/(la*lb), -1, 1)
		if cosA < 0.80 { // > ~37 deg turn on short segment
			sharp++
		}
	}
	if shortSegs == 0 {
		return 0, 0
	}
	return float64(sharp) / float64(shortSegs), sharp
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := slices.Clone(vals)
	slices.Sort(cp)
	idx := clampInt(int(math.Round(p*float64(len(cp)-1))), 0, len(cp)-1)
	return cp[idx]
}

func medianU8(vals []uint8) uint8 {
	if len(vals) == 0 {
		return 0
	}
	var hist [256]int
	for _, v := range vals {
		hist[v]++
	}
	target := len(vals) / 2
	acc := 0
	for i := range 256 {
		acc += hist[i]
		if acc > target {
			return uint8(i)
		}
	}
	return 255
}

func severityRank(s string) int {
	switch s {
	case "high":
		return 0
	case "medium":
		return 1
	default:
		return 2
	}
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
