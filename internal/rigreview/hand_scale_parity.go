package rigreview

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"sort"
	"strings"
)

// textureAlphaBounds stores true non-transparent pixel bounds decoded from an INP TEX_SECT entry.
type textureAlphaBounds struct {
	Width        int
	Height       int
	HasOpaque    bool
	MinX, MinY   int
	MaxX, MaxY   int
	OpaquePixels int
	Decoded      bool
	Format       byte
	Img          image.Image
}

// parseINPTextureAlphas reads embedded TEX_SECT PNG textures from an .inp byte slice
// and returns per-texture alpha bounding boxes for pixels with alpha > threshold.
// If no TEX_SECT is present or a texture is non-PNG, it degrades gracefully without failing.
func parseINPTextureAlphas(data []byte, threshold uint8) []textureAlphaBounds {
	if len(data) < 12 || string(data[:8]) != "TRNSRTS\x00" {
		return nil
	}
	jsonLen := uint64(binary.BigEndian.Uint32(data[8:12]))
	pos := 12 + jsonLen
	if pos+12 > uint64(len(data)) {
		return nil
	}
	if string(data[pos:pos+8]) != "TEX_SECT" {
		return nil
	}
	pos += 8
	count := uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
	pos += 4
	if count == 0 || count > 4096 {
		return nil
	}

	out := make([]textureAlphaBounds, 0, count)
	for i := uint64(0); i < count; i++ {
		if pos+5 > uint64(len(data)) {
			break
		}
		tLen := uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
		pos += 4
		tFmt := data[pos]
		pos++
		if pos+tLen > uint64(len(data)) {
			break
		}
		blob := data[pos : pos+tLen]
		pos += tLen

		entry := textureAlphaBounds{Format: tFmt}
		if tFmt == 0 {
			if img, err := png.Decode(bytes.NewReader(blob)); err == nil {
				b := img.Bounds()
				entry.Width = b.Dx()
				entry.Height = b.Dy()
				entry.Decoded = true
				entry.Img = img
				minX, minY := b.Max.X, b.Max.Y
				maxX, maxY := b.Min.X-1, b.Min.Y-1
				opaq := 0
				switch src := img.(type) {
				case *image.NRGBA:
					for y := b.Min.Y; y < b.Max.Y; y++ {
						row := (y - b.Min.Y) * src.Stride
						for x := b.Min.X; x < b.Max.X; x++ {
							a := src.Pix[row+(x-b.Min.X)*4+3]
							if a > threshold {
								opaq++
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
						}
					}
				case *image.RGBA:
					for y := b.Min.Y; y < b.Max.Y; y++ {
						row := (y - b.Min.Y) * src.Stride
						for x := b.Min.X; x < b.Max.X; x++ {
							a := src.Pix[row+(x-b.Min.X)*4+3]
							if a > threshold {
								opaq++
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
						}
					}
				default:
					for y := b.Min.Y; y < b.Max.Y; y++ {
						for x := b.Min.X; x < b.Max.X; x++ {
							_, _, _, a16 := src.At(x, y).RGBA()
							if uint8(a16>>8) > threshold {
								opaq++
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
						}
					}
				}
				entry.OpaquePixels = opaq
				if opaq > 0 {
					entry.HasOpaque = true
					entry.MinX = minX - b.Min.X
					entry.MinY = minY - b.Min.Y
					entry.MaxX = maxX - b.Min.X
					entry.MaxY = maxY - b.Min.Y
				}
			}
		}
		out = append(out, entry)
	}
	return out
}

// HandScaleOptions configures true alpha-pixel hand scale parity auditing.
type HandScaleOptions struct {
	AlphaThreshold uint8   `json:"alpha_threshold,omitempty"`
	MinWidthRatio  float64 `json:"min_width_ratio,omitempty"`
	MinDiagRatio   float64 `json:"min_diag_ratio,omitempty"`
	MinAreaRatio   float64 `json:"min_area_ratio,omitempty"`
	MaxDiagRatio   float64 `json:"max_diag_ratio,omitempty"`
	MaxAreaRatio   float64 `json:"max_area_ratio,omitempty"`
}

// DefaultHandScaleOptions returns calibrated hand scale parity thresholds.
func DefaultHandScaleOptions() HandScaleOptions {
	return HandScaleOptions{
		AlphaThreshold: 16,
		MinWidthRatio:  0.65,
		MinDiagRatio:   0.72,
		MinAreaRatio:   0.45,
		MaxDiagRatio:   1.30,
		MaxAreaRatio:   1.65,
	}
}

func (o HandScaleOptions) withDefaults() HandScaleOptions {
	d := DefaultHandScaleOptions()
	if o.AlphaThreshold == 0 {
		o.AlphaThreshold = d.AlphaThreshold
	}
	if o.MinWidthRatio <= 0 {
		o.MinWidthRatio = d.MinWidthRatio
	}
	if o.MinDiagRatio <= 0 {
		o.MinDiagRatio = d.MinDiagRatio
	}
	if o.MinAreaRatio <= 0 {
		o.MinAreaRatio = d.MinAreaRatio
	}
	if o.MaxDiagRatio <= 0 {
		o.MaxDiagRatio = d.MaxDiagRatio
	}
	if o.MaxAreaRatio <= 0 {
		o.MaxAreaRatio = d.MaxAreaRatio
	}
	return o
}

// HandPartMeasure captures mesh-space and true opaque alpha-pixel world dimensions of a hand part.
type HandPartMeasure struct {
	Part             string  `json:"part"`
	Side             string  `json:"side"`
	Group            string  `json:"group"` // rest_palm|rest_finger|grip_generic|grip_gamepad|prop_rig|other_hand
	MeshWidthPx      float64 `json:"mesh_width_px"`
	MeshHeightPx     float64 `json:"mesh_height_px"`
	OpaqueWidthPx    float64 `json:"opaque_width_px"`
	OpaqueHeightPx   float64 `json:"opaque_height_px"`
	OpaqueDiagPx     float64 `json:"opaque_diag_px"`
	OpaqueAreaPx     float64 `json:"opaque_area_px"`
	PaddingRatio     float64 `json:"padding_ratio"`
	IsEmptyAlpha     bool    `json:"is_empty_alpha"`
	UsedTextureAlpha bool    `json:"used_texture_alpha"`
	// Internal opaque world bbox for kit union composition.
	opaqueMinX, opaqueMinY float64
	opaqueMaxX, opaqueMaxY float64
	isPrimarySwapPalm      bool
}

// HandScaleFinding reports a shrunk, oversized, transparent-padded, or empty-alpha hand swap asset.
type HandScaleFinding struct {
	Rule                   string  `json:"rule"` // hand_swap_shrunk|hand_swap_oversized|hand_transparent_padding_trap|hand_empty_alpha_part
	Severity               string  `json:"severity"`
	Side                   string  `json:"side"`
	Group                  string  `json:"group"`
	Part                   string  `json:"part"`
	BaselinePart           string  `json:"baseline_part,omitempty"`
	MeshDiagRatio          float64 `json:"mesh_diag_ratio,omitempty"`
	OpaqueWidthRatio       float64 `json:"opaque_width_ratio,omitempty"`
	OpaqueDiagRatio        float64 `json:"opaque_diag_ratio,omitempty"`
	OpaqueAreaRatio        float64 `json:"opaque_area_ratio,omitempty"`
	RecommendedScaleFactor float64 `json:"recommended_scale_factor,omitempty"`
	Detail                 string  `json:"detail"`
}

// HandScaleParityReport summarizes true pixel-area scale parity between natural rest hands and swap/grip hands.
type HandScaleParityReport struct {
	UsedTextureAlpha bool               `json:"used_texture_alpha"`
	BaselineL        *HandPartMeasure   `json:"baseline_l,omitempty"`
	BaselineR        *HandPartMeasure   `json:"baseline_r,omitempty"`
	GroupsEvaluated  int                `json:"groups_evaluated"`
	Measures         []HandPartMeasure  `json:"measures,omitempty"`
	Findings         []HandScaleFinding `json:"findings,omitempty"`
	Passed           bool               `json:"passed"`
	Summary          string             `json:"summary"`
}

func isIgnoredHandAccent(name string) bool {
	nl := strings.ToLower(name)
	for _, kw := range []string{"nail", "crease", "socket", "bridge", "thenar", "attach"} {
		if strings.Contains(nl, kw) {
			return true
		}
	}
	return false
}

func isRestPalmName(name string) bool {
	nl := strings.ToLower(name)
	if strings.Contains(nl, "grip_") || strings.Contains(nl, "prop_") {
		return false
	}
	return strings.Contains(nl, "hand_palm_back") ||
		strings.HasPrefix(nl, "palm_back_") ||
		strings.HasPrefix(nl, "hand_palm_") ||
		strings.Contains(nl, "common_l_hand_palm") ||
		strings.Contains(nl, "common_r_hand_palm")
}

func classifyHandScaleGroup(name string) (group string, isHand bool, isPrimaryPalm bool) {
	nl := strings.ToLower(name)
	if isIgnoredHandAccent(nl) {
		return "", false, false
	}
	switch {
	case strings.HasPrefix(nl, "grip_gp_"):
		return "grip_gamepad", true, strings.Contains(nl, "palm") || strings.Contains(nl, "fingers")
	case strings.HasPrefix(nl, "grip_"):
		return "grip_generic", true, strings.Contains(nl, "palm") || strings.Contains(nl, "fingers")
	case strings.HasPrefix(nl, "prop_hand_") || strings.HasPrefix(nl, "prop_ulnar_") ||
		strings.HasPrefix(nl, "prop_index_") || strings.HasPrefix(nl, "prop_thumb_"):
		return "prop_rig", true, strings.Contains(nl, "prop_hand_back") || strings.Contains(nl, "prop_ulnar")
	case isRestPalmName(nl):
		return "rest_palm", true, false
	case strings.HasPrefix(nl, "finger_") || strings.Contains(name, "指"):
		return "rest_finger", true, false
	case strings.Contains(nl, "hand_grip_front") || strings.Contains(nl, "hand_palm") || strings.Contains(name, "手掌") || strings.Contains(name, "握持"):
		return "other_hand", true, false
	default:
		return "", false, false
	}
}

func measurePartWorldAlpha(p *Part, parents map[uint32]*Part, alphas []textureAlphaBounds) HandPartMeasure {
	w := worldAffineForNode(p, parents, nil)
	pts := transformedVerts(p, w, nil, 0)
	minX, minY, maxX, maxY := vertsBounds(pts)
	mw := maxX - minX
	mh := maxY - minY

	m := HandPartMeasure{
		Part:         p.Name,
		MeshWidthPx:  round2(mw),
		MeshHeightPx: round2(mh),
		opaqueMinX:   minX,
		opaqueMinY:   minY,
		opaqueMaxX:   maxX,
		opaqueMaxY:   maxY,
	}

	if len(p.Textures) > 0 {
		tid := p.Textures[0]
		if tid >= 0 && tid < len(alphas) && alphas[tid].Decoded {
			ta := alphas[tid]
			m.UsedTextureAlpha = true
			if !ta.HasOpaque {
				m.IsEmptyAlpha = true
				m.PaddingRatio = 1.0
				return m
			}
			if ta.Width > 0 && ta.Height > 0 && mw > 0 && mh > 0 {
				pxw := mw / float64(ta.Width)
				pxh := mh / float64(ta.Height)
				ow := float64(ta.MaxX-ta.MinX+1) * pxw
				oh := float64(ta.MaxY-ta.MinY+1) * pxh
				oa := float64(ta.OpaquePixels) * pxw * pxh
				m.OpaqueWidthPx = round2(ow)
				m.OpaqueHeightPx = round2(oh)
				m.OpaqueDiagPx = round2(math.Hypot(ow, oh))
				m.OpaqueAreaPx = round2(oa)
				m.opaqueMinX = minX + float64(ta.MinX)*pxw
				m.opaqueMaxX = minX + float64(ta.MaxX+1)*pxw
				m.opaqueMinY = minY + float64(ta.MinY)*pxh
				m.opaqueMaxY = minY + float64(ta.MaxY+1)*pxh
				meshArea := mw * mh
				if meshArea > 0 {
					m.PaddingRatio = round2(math.Max(0, 1.0-(ow*oh)/meshArea))
				}
				return m
			}
		}
	}

	// Fallback when no TEX_SECT PNG is available: use mesh bounding box.
	m.OpaqueWidthPx = round2(mw)
	m.OpaqueHeightPx = round2(mh)
	m.OpaqueDiagPx = round2(math.Hypot(mw, mh))
	m.OpaqueAreaPx = round2(mw * mh)
	return m
}

// HandSilhouetteMetrics captures morphology indicators used to reject un-foreshortened
// parallel "sausage / comb" stick fingers drawn as flat 2D bars.
type HandSilhouetteMetrics struct {
	OpaquePixels         int     `json:"opaque_pixels"`
	BBoxWidth            int     `json:"bbox_width"`
	BBoxHeight           int     `json:"bbox_height"`
	BBoxSolidity         float64 `json:"bbox_solidity"`
	MaxStripAspectRatio  float64 `json:"max_strip_aspect_ratio"`
	HorizontalGapBands   int     `json:"horizontal_gap_bands"`
	IsSausageFingers     bool    `json:"is_sausage_fingers"`
	Reason               string  `json:"reason,omitempty"`
}

// AuditHandSilhouettePNG evaluates a hand/finger alpha silhouette for low solidity
// or separated elongated horizontal stick-finger strips (hand_sausage_fingers).
func AuditHandSilhouettePNG(img image.Image, alphaThreshold uint8) HandSilhouetteMetrics {
	if img == nil {
		return HandSilhouetteMetrics{}
	}
	if alphaThreshold == 0 {
		alphaThreshold = 16
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return HandSilhouetteMetrics{}
	}
	minX, minY, maxX, maxY := w, h, -1, -1
	opaq := 0
	rowFill := make([]int, h)
	rowMin := make([]int, h)
	rowMax := make([]int, h)
	for y := 0; y < h; y++ {
		rowMin[y] = w
		rowMax[y] = -1
		for x := 0; x < w; x++ {
			_, _, _, a16 := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if uint8(a16>>8) > alphaThreshold {
				opaq++
				rowFill[y]++
				if x < rowMin[y] {
					rowMin[y] = x
				}
				if x > rowMax[y] {
					rowMax[y] = x
				}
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
		}
	}
	if opaq == 0 || maxX < minX || maxY < minY {
		return HandSilhouetteMetrics{}
	}
	bw := maxX - minX + 1
	bh := maxY - minY + 1
	sol := float64(opaq) / float64(bw*bh)

	// Measure horizontal contiguous opaque row bands (fingers separated by empty horizontal gaps).
	gapBands := 0
	maxAspect := 0.0
	inBand := false
	bandStart := 0
	bandMaxSpan := 0
	inGap := false
	for y := minY; y <= maxY; y++ {
		filled := rowFill[y] > 0
		if filled {
			if inGap {
				gapBands++
				inGap = false
			}
			if !inBand {
				inBand = true
				bandStart = y
				bandMaxSpan = 0
			}
			span := rowMax[y] - rowMin[y] + 1
			if span > bandMaxSpan {
				bandMaxSpan = span
			}
		} else if inBand {
			bhBand := y - bandStart
			if bhBand >= 2 && bandMaxSpan > 0 {
				ar := float64(bandMaxSpan) / float64(bhBand)
				if ar > maxAspect {
					maxAspect = ar
				}
			}
			inBand = false
			inGap = true
		}
	}
	if inBand {
		bhBand := (maxY + 1) - bandStart
		if bhBand >= 2 && bandMaxSpan > 0 {
			ar := float64(bandMaxSpan) / float64(bhBand)
			if ar > maxAspect {
				maxAspect = ar
			}
		}
	}

	m := HandSilhouetteMetrics{
		OpaquePixels:        opaq,
		BBoxWidth:           bw,
		BBoxHeight:          bh,
		BBoxSolidity:        round2(sol),
		MaxStripAspectRatio: round2(maxAspect),
		HorizontalGapBands:  gapBands,
	}
	if gapBands >= 2 && maxAspect > 3.2 {
		m.IsSausageFingers = true
		m.Reason = fmt.Sprintf("%d separated horizontal finger gaps with max strip aspect ratio %.2f (>3.2)", gapBands, maxAspect)
	} else if sol < 0.48 && bw >= 24 && bh >= 24 {
		m.IsSausageFingers = true
		m.Reason = fmt.Sprintf("low grip silhouette solidity %.2f (<0.48)", sol)
	}
	return m
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// AuditHandScaleParity inspects an .inp file on disk using embedded TEX_SECT PNG alpha channels
// to catch shrunk, oversized, transparent-padded, or empty-alpha swap/grip hand layers.
func AuditHandScaleParity(inpPath string, opts HandScaleOptions) (*HandScaleParityReport, error) {
	data, err := os.ReadFile(inpPath)
	if err != nil {
		return nil, err
	}
	return AuditHandScaleParityBytes(data, opts)
}

// AuditHandScaleParityBytes runs true alpha-pixel hand scale parity auditing on an .inp byte slice.
func detectHandSide(n *Part, parents map[uint32]*Part) string {
	for cur := n; cur != nil; cur = parents[cur.ID] {
		if s := detectSide(cur.Name); s != "" {
			return s
		}
		nl := strings.ToLower(cur.Name)
		isL := strings.Contains(nl, "_l_") || strings.Contains(nl, "-l-")
		isR := strings.Contains(nl, "_r_") || strings.Contains(nl, "-r-")
		if isL && !isR {
			return "L"
		}
		if isR && !isL {
			return "R"
		}
	}
	return ""
}

func AuditHandScaleParityBytes(data []byte, opts HandScaleOptions) (*HandScaleParityReport, error) {
	opts = opts.withDefaults()
	m, _, err := readModel(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	alphas := parseINPTextureAlphas(data, opts.AlphaThreshold)
	ctx := newStructuralContext(&m)

	rep := &HandScaleParityReport{
		UsedTextureAlpha: len(alphas) > 0,
	}

	var parts []*Part
	for _, n := range ctx.nodes {
		if n != nil && n.Type == "Part" && len(n.Mesh.Verts) >= 6 && len(n.Mesh.Indices) >= 3 {
			parts = append(parts, n)
		}
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].Name < parts[j].Name })

	kitGroups := map[string][]HandPartMeasure{} // key: side + ":" + group
	for _, p := range parts {
		group, isHand, isPrimary := classifyHandScaleGroup(p.Name)
		if !isHand {
			continue
		}
		side := detectHandSide(p, ctx.parents)
		if side == "" {
			continue
		}
		meas := measurePartWorldAlpha(p, ctx.parents, alphas)
		meas.Side = side
		meas.Group = group
		meas.isPrimarySwapPalm = isPrimary
		rep.Measures = append(rep.Measures, meas)

		if meas.IsEmptyAlpha {
			rep.Findings = append(rep.Findings, HandScaleFinding{
				Rule:     "hand_empty_alpha_part",
				Severity: "warn",
				Side:     side,
				Group:    group,
				Part:     p.Name,
				Detail:   fmt.Sprintf("hand/grip part %q has valid mesh (%.0fx%.0f) but 0 opaque texture pixels", p.Name, meas.MeshWidthPx, meas.MeshHeightPx),
			})
			continue
		}

		// Morphology check: reject un-foreshortened parallel "sausage" stick fingers on grip front layers.
		nl := strings.ToLower(p.Name)
		if (strings.Contains(nl, "fingers_front") || strings.Contains(nl, "grip_front")) && len(p.Textures) > 0 {
			tid := p.Textures[0]
			if tid >= 0 && tid < len(alphas) && alphas[tid].Img != nil {
				sil := AuditHandSilhouettePNG(alphas[tid].Img, opts.AlphaThreshold)
				if sil.IsSausageFingers {
					rep.Findings = append(rep.Findings, HandScaleFinding{
						Rule:     "hand_sausage_fingers",
						Severity: "warn",
						Side:     side,
						Group:    group,
						Part:     p.Name,
						Detail:   fmt.Sprintf("grip layer %q shows flat stick/sausage finger silhouette: %s", p.Name, sil.Reason),
					})
				}
			}
		}

		if group == "rest_palm" {
			mc := meas
			if side == "L" && (rep.BaselineL == nil || strings.Contains(strings.ToLower(p.Name), "common_l_hand_palm_back")) {
				rep.BaselineL = &mc
			} else if side == "R" && (rep.BaselineR == nil || strings.Contains(strings.ToLower(p.Name), "common_r_hand_palm_back")) {
				rep.BaselineR = &mc
			}
		} else if group == "grip_generic" || group == "grip_gamepad" || group == "prop_rig" {
			key := side + ":" + group
			kitGroups[key] = append(kitGroups[key], meas)
		}
	}

	// Deterministic evaluation order.
	var keys []string
	for k := range kitGroups {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	evalAgainstBaseline := func(side, group string, candidate HandPartMeasure, base *HandPartMeasure) {
		if base == nil || base.OpaqueDiagPx <= 0 || base.OpaqueWidthPx <= 0 || base.OpaqueAreaPx <= 0 {
			return
		}
		baseMeshDiag := math.Hypot(base.MeshWidthPx, base.MeshHeightPx)
		candMeshDiag := math.Hypot(candidate.MeshWidthPx, candidate.MeshHeightPx)
		meshDiagRatio := 0.0
		if baseMeshDiag > 0 {
			meshDiagRatio = candMeshDiag / baseMeshDiag
		}
		wRatio := candidate.OpaqueWidthPx / base.OpaqueWidthPx
		dRatio := candidate.OpaqueDiagPx / base.OpaqueDiagPx
		aRatio := candidate.OpaqueAreaPx / base.OpaqueAreaPx
		recScale := 1.0
		if candidate.OpaqueDiagPx > 0 {
			recScale = base.OpaqueDiagPx / candidate.OpaqueDiagPx
		}

		if dRatio < opts.MinDiagRatio || wRatio < opts.MinWidthRatio || aRatio < opts.MinAreaRatio {
			rep.Findings = append(rep.Findings, HandScaleFinding{
				Rule:                   "hand_swap_shrunk",
				Severity:               "error",
				Side:                   side,
				Group:                  group,
				Part:                   candidate.Part,
				BaselinePart:           base.Part,
				MeshDiagRatio:          round2(meshDiagRatio),
				OpaqueWidthRatio:       round2(wRatio),
				OpaqueDiagRatio:        round2(dRatio),
				OpaqueAreaRatio:        round2(aRatio),
				RecommendedScaleFactor: round2(recScale),
				Detail: fmt.Sprintf("%s (%s) true opaque size %.0fx%.0f (area %.0f) is shrunk vs %s %.0fx%.0f (area %.0f): width=%.1f%% diag=%.1f%% area=%.1f%%; recommended scale=%.2fx",
					candidate.Part, group, candidate.OpaqueWidthPx, candidate.OpaqueHeightPx, candidate.OpaqueAreaPx,
					base.Part, base.OpaqueWidthPx, base.OpaqueHeightPx, base.OpaqueAreaPx,
					wRatio*100, dRatio*100, aRatio*100, recScale),
			})
			if candidate.UsedTextureAlpha && meshDiagRatio >= 0.75 && dRatio < opts.MinDiagRatio {
				rep.Findings = append(rep.Findings, HandScaleFinding{
					Rule:                   "hand_transparent_padding_trap",
					Severity:               "warn",
					Side:                   side,
					Group:                  group,
					Part:                   candidate.Part,
					BaselinePart:           base.Part,
					MeshDiagRatio:          round2(meshDiagRatio),
					OpaqueWidthRatio:       round2(wRatio),
					OpaqueDiagRatio:        round2(dRatio),
					OpaqueAreaRatio:        round2(aRatio),
					RecommendedScaleFactor: round2(recScale),
					Detail: fmt.Sprintf("%s canvas/mesh looks %.1f%% of rest hand, but transparent padding hides true opaque diag ratio of %.1f%% (padding=%.0f%%)",
						candidate.Part, meshDiagRatio*100, dRatio*100, candidate.PaddingRatio*100),
				})
			}
		} else if dRatio > opts.MaxDiagRatio || aRatio > opts.MaxAreaRatio {
			rep.Findings = append(rep.Findings, HandScaleFinding{
				Rule:                   "hand_swap_oversized",
				Severity:               "error",
				Side:                   side,
				Group:                  group,
				Part:                   candidate.Part,
				BaselinePart:           base.Part,
				MeshDiagRatio:          round2(meshDiagRatio),
				OpaqueWidthRatio:       round2(wRatio),
				OpaqueDiagRatio:        round2(dRatio),
				OpaqueAreaRatio:        round2(aRatio),
				RecommendedScaleFactor: round2(recScale),
				Detail: fmt.Sprintf("%s (%s) true opaque size %.0fx%.0f (area %.0f) is oversized vs %s %.0fx%.0f (area %.0f): diag=%.1f%% area=%.1f%%; recommended scale=%.2fx",
					candidate.Part, group, candidate.OpaqueWidthPx, candidate.OpaqueHeightPx, candidate.OpaqueAreaPx,
					base.Part, base.OpaqueWidthPx, base.OpaqueHeightPx, base.OpaqueAreaPx,
					dRatio*100, aRatio*100, recScale),
			})
		}
	}

	for _, key := range keys {
		items := kitGroups[key]
		if len(items) == 0 {
			continue
		}
		partsKey := strings.SplitN(key, ":", 2)
		side, group := partsKey[0], partsKey[1]
		base := rep.BaselineL
		if side == "R" {
			base = rep.BaselineR
		}
		if base == nil {
			continue
		}
		rep.GroupsEvaluated++

		// Also check each primary palm/fingers swap part directly so individual undersized layers are surfaced.
		var composite HandPartMeasure
		initComp := false
		sumArea := 0.0
		for _, it := range items {
			if it.isPrimarySwapPalm {
				evalAgainstBaseline(side, group, it, base)
			}
			if !initComp {
				composite = it
				composite.Part = fmt.Sprintf("%s_composite(%s)", group, side)
				initComp = true
			} else {
				if it.opaqueMinX < composite.opaqueMinX {
					composite.opaqueMinX = it.opaqueMinX
				}
				if it.opaqueMinY < composite.opaqueMinY {
					composite.opaqueMinY = it.opaqueMinY
				}
				if it.opaqueMaxX > composite.opaqueMaxX {
					composite.opaqueMaxX = it.opaqueMaxX
				}
				if it.opaqueMaxY > composite.opaqueMaxY {
					composite.opaqueMaxY = it.opaqueMaxY
				}
				if it.MeshWidthPx > composite.MeshWidthPx {
					composite.MeshWidthPx = it.MeshWidthPx
				}
				if it.MeshHeightPx > composite.MeshHeightPx {
					composite.MeshHeightPx = it.MeshHeightPx
				}
			}
			sumArea += it.OpaqueAreaPx
		}
		if initComp {
			cw := composite.opaqueMaxX - composite.opaqueMinX
			ch := composite.opaqueMaxY - composite.opaqueMinY
			composite.OpaqueWidthPx = round2(cw)
			composite.OpaqueHeightPx = round2(ch)
			composite.OpaqueDiagPx = round2(math.Hypot(cw, ch))
			unionBoxArea := cw * ch
			if sumArea > unionBoxArea {
				composite.OpaqueAreaPx = round2(unionBoxArea)
			} else {
				composite.OpaqueAreaPx = round2(sumArea)
			}
			evalAgainstBaseline(side, group, composite, base)
		}
	}

	errCount, warnCount := 0, 0
	for _, f := range rep.Findings {
		if f.Severity == "error" {
			errCount++
		} else {
			warnCount++
		}
	}
	rep.Passed = errCount == 0
	rep.Summary = fmt.Sprintf("hand-scale parity (tex_alpha=%v): %d swap groups evaluated, %d errors, %d warnings, passed=%v",
		rep.UsedTextureAlpha, rep.GroupsEvaluated, errCount, warnCount, rep.Passed)
	return rep, nil
}
