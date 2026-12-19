package refdiag

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
)

var likenessBackdrop = MustColor("#63545f")

// LikenessOptions configures CompareLikeness and ReviewLikeness.
type LikenessOptions struct {
	PreviousPath    string
	AlphaThreshold  int     // default 128
	LineTolerancePx float64 // default 2, in (0, 12]
	DetailScale     float64 // default 1.25, in [0.5, 4]
	RegionOrder     []string
}

// LikenessSilhouette summarizes silhouette overlap and boundary distance.
type LikenessSilhouette struct {
	IoU                   *float64 `json:"iou"`
	MissingPx             int      `json:"missing_px"`
	ExtraPx               int      `json:"extra_px"`
	BoundaryDistanceP95Px *float64 `json:"boundary_distance_p95_px"`
}

// LikenessStructure summarizes matched/unmatched Canny edge structure.
type LikenessStructure struct {
	ReferenceEdges int      `json:"reference_edges"`
	DraftEdges     int      `json:"draft_edges"`
	Recall         *float64 `json:"recall"`
	Precision      *float64 `json:"precision"`
}

// LikenessColor summarizes CIEDE2000 color and lightness errors inside both silhouettes.
type LikenessColor struct {
	SamplePx         int      `json:"sample_px"`
	DeltaE00P50      *float64 `json:"delta_e00_p50"`
	DeltaE00P95      *float64 `json:"delta_e00_p95"`
	LightnessBiasP50 *float64 `json:"lightness_bias_p50"`
}

// LikenessRegionMetrics holds metrics for the whole canvas or a named box.
type LikenessRegionMetrics struct {
	BoxXYXY    Box                `json:"box_xyxy"`
	Silhouette LikenessSilhouette `json:"silhouette"`
	Structure  LikenessStructure  `json:"structure"`
	Color      LikenessColor      `json:"color"`
}

// LikenessSummary holds whole-image and per-region likeness metrics.
type LikenessSummary struct {
	Whole   LikenessRegionMetrics            `json:"whole"`
	Regions map[string]LikenessRegionMetrics `json:"regions"`
}

// LikenessPrevious embeds previous file identity and summary metrics.
type LikenessPrevious struct {
	Path    string                           `json:"path"`
	SHA256  string                           `json:"sha256"`
	Whole   LikenessRegionMetrics            `json:"whole"`
	Regions map[string]LikenessRegionMetrics `json:"regions"`
}

// LikenessSettings records the parameters used for likeness review.
type LikenessSettings struct {
	AlphaThreshold              int     `json:"alpha_threshold"`
	LineTolerancePx             float64 `json:"line_tolerance_px"`
	DetailScale                 float64 `json:"detail_scale"`
	OrientationToleranceDegrees int     `json:"orientation_tolerance_degrees"`
}

// LikenessDiagnostics holds per-pixel masks produced by CompareLikeness.
type LikenessDiagnostics struct {
	W, H         int
	MissingShape []bool
	ExtraShape   []bool
	MissingLines []bool
	ExtraLines   []bool
	Interior     []bool
	DeltaE       []float64
}

// LikenessResult is written to likeness.json and returned by ReviewLikeness.
type LikenessResult struct {
	Report       string                           `json:"report,omitempty"`
	Format       string                           `json:"format"`
	Reference    FileRecord                       `json:"reference"`
	Current      FileRecord                       `json:"current"`
	Settings     LikenessSettings                 `json:"settings"`
	EvidenceRows map[int]string                   `json:"evidence_rows"`
	Evidence     string                           `json:"evidence"`
	Difference   string                           `json:"difference"`
	Legend       map[string]string                `json:"legend"`
	Whole        LikenessRegionMetrics            `json:"whole"`
	Regions      map[string]LikenessRegionMetrics `json:"regions"`
	Previous     *LikenessPrevious                `json:"previous,omitempty"`
}

func ratioPtr(num, den int) *float64 {
	if den == 0 {
		return nil
	}
	v := RoundN(float64(num)/float64(den), 4)
	return &v
}

func percentilePtr(vals []float64, q float64) *float64 {
	v, ok := PercentileF64(vals, q)
	if !ok {
		return nil
	}
	r := RoundN(v, 3)
	return &r
}

func describeFrameBox(box Box, w, h int) (Box, error) {
	if !(0 <= box[0] && box[0] < box[2] && box[2] <= w && 0 <= box[1] && box[1] < box[3] && box[3] <= h) {
		return Box{}, fmt.Errorf("Review region is outside the canvas: %v", box)
	}
	return box, nil
}

func silhouetteGeometry(alpha []uint8, w, h, threshold int) ([]bool, []bool) {
	body := make([]bool, w*h)
	for i, a := range alpha {
		body[i] = int(a) >= threshold
	}
	return body, BinaryErosion(body, w, h, 2, false)
}

func matchLikenessLines(edges []bool, dir []float64, others []bool, otherDir []float64, w, h int, tolerance float64) []bool {
	out := make([]bool, w*h)
	anyOther := false
	for _, ok := range others {
		if ok {
			anyOther = true
			break
		}
	}
	if !anyOther {
		return out
	}
	inv := make([]bool, w*h)
	for i, ok := range others {
		inv[i] = !ok
	}
	dist, nearest := DistanceTransformEDT(inv, w, h)
	cosTol := math.Cos(math.Pi / 4)
	for i, on := range edges {
		if on && dist[i] <= tolerance && nearest[i] >= 0 {
			if math.Cos(dir[i]-otherDir[nearest[i]]) >= cosTol {
				out[i] = true
			}
		}
	}
	return out
}

// CompareLikeness evaluates silhouette, Canny ridge structure, and CIEDE2000 color
// differences between two aligned RGBA frames.
func CompareLikeness(
	reference, draft *RGBA,
	regions map[string]Box,
	opts LikenessOptions,
) (LikenessSummary, *LikenessDiagnostics, error) {
	if reference.W != draft.W || reference.H != draft.H {
		return LikenessSummary{}, nil, errors.New("Align the paintings to the same pixel dimensions before review")
	}
	alphaThreshold := opts.AlphaThreshold
	if alphaThreshold == 0 {
		alphaThreshold = 128
	}
	tolerance := opts.LineTolerancePx
	if tolerance == 0 {
		tolerance = 2
	}
	detailScale := opts.DetailScale
	if detailScale == 0 {
		detailScale = 1.25
	}
	w, h := reference.W, reference.H
	n := w * h

	refAlpha := reference.Channel(3).Pix
	draftAlpha := draft.Channel(3).Pix
	left, leftInner := silhouetteGeometry(refAlpha, w, h, alphaThreshold)
	right, rightInner := silhouetteGeometry(draftAlpha, w, h, alphaThreshold)

	overlap := make([]bool, n)
	interior := make([]bool, n)
	missingShape := make([]bool, n)
	extraShape := make([]bool, n)
	for i := 0; i < n; i++ {
		overlap[i] = left[i] && right[i]
		interior[i] = leftInner[i] && rightInner[i]
		missingShape[i] = left[i] && !right[i]
		extraShape[i] = right[i] && !left[i]
	}

	refLab := RGBToLab(reference.RGB())
	draftLab := RGBToLab(draft.RGB())
	deltaE := CIEDE2000(refLab, draftLab, w, h)
	deltaL := make([]float64, n)
	refLight := make([]float64, n)
	draftLight := make([]float64, n)
	for i := 0; i < n; i++ {
		refLight[i] = refLab[i*3] / 100.0
		draftLight[i] = draftLab[i*3] / 100.0
		deltaL[i] = draftLab[i*3] - refLab[i*3]
	}

	refEdges, refOrient := CannyEdges(refLight, w, h, detailScale, 0.07, 0.14, interior)
	draftEdges, draftOrient := CannyEdges(draftLight, w, h, detailScale, 0.07, 0.14, interior)
	refMatch := matchLikenessLines(refEdges, refOrient, draftEdges, draftOrient, w, h, tolerance)
	draftMatch := matchLikenessLines(draftEdges, draftOrient, refEdges, refOrient, w, h, tolerance)

	missingLines := make([]bool, n)
	extraLines := make([]bool, n)
	for i := 0; i < n; i++ {
		missingLines[i] = refEdges[i] && !refMatch[i]
		extraLines[i] = draftEdges[i] && !draftMatch[i]
	}

	// Symmetric boundary distances.
	type edgeDistPair struct {
		boundary []bool
		dist     []float64
	}
	var edgeDists [2]edgeDistPair
	masksPair := [2][2][]bool{{left, right}, {right, left}}
	for p := 0; p < 2; p++ {
		mA, mB := masksPair[p][0], masksPair[p][1]
		eA := BinaryErosion(mA, w, h, 1, false)
		eB := BinaryErosion(mB, w, h, 1, false)
		bA := make([]bool, n)
		invB := make([]bool, n)
		anyB := false
		for i := 0; i < n; i++ {
			bA[i] = mA[i] && !eA[i]
			ob := mB[i] && !eB[i]
			invB[i] = !ob
			if ob {
				anyB = true
			}
		}
		var d []float64
		if anyB {
			d, _ = DistanceTransformEDT(invB, w, h)
		}
		edgeDists[p] = edgeDistPair{boundary: bA, dist: d}
	}

	distsBuf := make([]float64, 0, n)
	deBuf := make([]float64, 0, n)
	dlBuf := make([]float64, 0, n)
	evaluate := func(box Box) LikenessRegionMetrics {
		var refCnt, draftCnt, sharedCnt, refLineCnt, draftLineCnt, refMatchCnt, draftMatchCnt, commonCnt int
		dists := distsBuf[:0]
		deVals := deBuf[:0]
		dlVals := dlBuf[:0]
		for y := box[1]; y < box[3]; y++ {
			row := y * w
			for x := box[0]; x < box[2]; x++ {
				i := row + x
				if left[i] {
					refCnt++
				}
				if right[i] {
					draftCnt++
				}
				if overlap[i] {
					sharedCnt++
				}
				if refEdges[i] {
					refLineCnt++
				}
				if draftEdges[i] {
					draftLineCnt++
				}
				if refMatch[i] {
					refMatchCnt++
				}
				if draftMatch[i] {
					draftMatchCnt++
				}
				if interior[i] {
					commonCnt++
					deVals = append(deVals, deltaE[i])
					dlVals = append(dlVals, deltaL[i])
				}
				for p := 0; p < 2; p++ {
					if edgeDists[p].dist != nil && edgeDists[p].boundary[i] {
						dists = append(dists, edgeDists[p].dist[i])
					}
				}
			}
		}
		return LikenessRegionMetrics{
			BoxXYXY: box,
			Silhouette: LikenessSilhouette{
				IoU:                   ratioPtr(sharedCnt, refCnt+draftCnt-sharedCnt),
				MissingPx:             refCnt - sharedCnt,
				ExtraPx:               draftCnt - sharedCnt,
				BoundaryDistanceP95Px: percentilePtr(dists, 95),
			},
			Structure: LikenessStructure{
				ReferenceEdges: refLineCnt,
				DraftEdges:     draftLineCnt,
				Recall:         ratioPtr(refMatchCnt, refLineCnt),
				Precision:      ratioPtr(draftMatchCnt, draftLineCnt),
			},
			Color: LikenessColor{
				SamplePx:         commonCnt,
				DeltaE00P50:      percentilePtr(deVals, 50),
				DeltaE00P95:      percentilePtr(deVals, 95),
				LightnessBiasP50: percentilePtr(dlVals, 50),
			},
		}
	}

	regionMetrics := make(map[string]LikenessRegionMetrics, len(regions))
	for name, box := range regions {
		valid, err := describeFrameBox(box, w, h)
		if err != nil {
			return LikenessSummary{}, nil, err
		}
		regionMetrics[name] = evaluate(valid)
	}
	diag := &LikenessDiagnostics{
		W: w, H: h,
		MissingShape: missingShape,
		ExtraShape:   extraShape,
		MissingLines: missingLines,
		ExtraLines:   extraLines,
		Interior:     interior,
		DeltaE:       deltaE,
	}
	return LikenessSummary{
		Whole:   evaluate(Box{0, 0, w, h}),
		Regions: regionMetrics,
	}, diag, nil
}

// LikenessOverlay builds the color-coded difference overlay image.
func LikenessOverlay(frame *RGBA, diag *LikenessDiagnostics) *RGB {
	out := frame.CompositeOver(likenessBackdrop)
	amber := [3]float64{246, 187, 56}
	n := frame.W * frame.H
	for i := 0; i < n; i++ {
		if diag.Interior[i] {
			delta := min(diag.DeltaE[i]/12.0, 1.0) * 0.65
			inv := 1.0 - delta
			for c := 0; c < 3; c++ {
				v := float64(out.Pix[i*3+c])*inv + amber[c]*delta
				out.Pix[i*3+c] = uint8(math.RoundToEven(v))
			}
		}
	}
	out.SetMask(diag.MissingLines, [3]uint8{94, 213, 246})
	out.SetMask(diag.ExtraLines, [3]uint8{240, 101, 149})
	out.SetMask(diag.MissingShape, [3]uint8{38, 144, 197})
	out.SetMask(diag.ExtraShape, [3]uint8{179, 57, 109})
	return out
}

// LikenessEvidenceBoard constructs the side-by-side cropped evidence board PNG.
func LikenessEvidenceBoard(
	reference, draft *RGBA,
	diag *LikenessDiagnostics,
	regions map[string]Box,
	regionOrder []string,
	previous *RGBA,
) (*RGB, map[int]string) {
	type view struct {
		name string
		img  *RGB
	}
	views := []view{{name: "Reference", img: reference.CompositeOver(likenessBackdrop)}}
	if previous != nil {
		views = append(views, view{name: "Previous", img: previous.CompositeOver(likenessBackdrop)})
	}
	views = append(views,
		view{name: "Current", img: draft.CompositeOver(likenessBackdrop)},
		view{name: "Difference", img: LikenessOverlay(draft, diag)},
	)

	type sel struct {
		name string
		box  Box
	}
	var selected []sel
	if len(regions) > 0 {
		names := regionOrder
		if len(names) == 0 {
			names = make([]string, 0, len(regions))
			for k := range regions {
				names = append(names, k)
			}
			sort.Strings(names)
		}
		for _, name := range names {
			if box, ok := regions[name]; ok {
				selected = append(selected, sel{name: name, box: box})
				if len(selected) == 12 {
					break
				}
			}
		}
	}
	if len(selected) == 0 {
		selected = []sel{{name: "Canvas", box: Box{0, 0, reference.W, reference.H}}}
	}

	const tile = 224
	bw := len(views)*(tile+8) + 22
	bh := 25 + len(selected)*(tile+34)
	board := NewRGB(bw, bh, MustColor("#2d2630"))
	fg := MustColor("#eee3ec")
	for col, v := range views {
		DrawText(board, 12+col*(tile+8), 8, v.name, fg)
	}
	rows := make(map[int]string, len(selected))
	for row, item := range selected {
		rows[row+1] = item.name
		y := 25 + row*(tile+34)
		DrawText(board, 12, y+4, strconv.Itoa(row+1), fg)
		for col, v := range views {
			crop := ThumbnailRGB(v.img.Crop(item.box), tile, tile)
			x := 12 + col*(tile+8) + (tile-crop.W)/2
			board.Paste(crop, x, y+21+(tile-crop.H)/2)
		}
	}
	return board, rows
}

// ReviewLikeness runs a full likeness evaluation, writing review.png, difference.png,
// and likeness.json into outDir.
func ReviewLikeness(
	referencePath, draftPath, outDir string,
	regions map[string]Box,
	opts LikenessOptions,
) (LikenessResult, error) {
	if opts.LineTolerancePx == 0 {
		opts.LineTolerancePx = 2
	}
	if opts.DetailScale == 0 {
		opts.DetailScale = 1.25
	}
	if opts.AlphaThreshold == 0 {
		opts.AlphaThreshold = 128
	}
	if !(opts.LineTolerancePx > 0 && opts.LineTolerancePx <= 12) || !(opts.DetailScale >= 0.5 && opts.DetailScale <= 4) {
		return LikenessResult{}, errors.New("Use a line tolerance in (0, 12] and a detail scale in [0.5, 4]")
	}
	refImg, refRec, err := ReadFrame(referencePath)
	if err != nil {
		return LikenessResult{}, err
	}
	draftImg, draftRec, err := ReadFrame(draftPath)
	if err != nil {
		return LikenessResult{}, err
	}
	summary, diag, err := CompareLikeness(refImg, draftImg, regions, opts)
	if err != nil {
		return LikenessResult{}, err
	}

	var prevImg *RGBA
	var prevRes *LikenessPrevious
	if opts.PreviousPath != "" {
		var prevRec FileRecord
		prevImg, prevRec, err = ReadFrame(opts.PreviousPath)
		if err != nil {
			return LikenessResult{}, err
		}
		oldSum, _, err := CompareLikeness(refImg, prevImg, regions, opts)
		if err != nil {
			return LikenessResult{}, err
		}
		prevRes = &LikenessPrevious{
			Path:    prevRec.Path,
			SHA256:  prevRec.SHA256,
			Whole:   oldSum.Whole,
			Regions: oldSum.Regions,
		}
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return LikenessResult{}, err
	}
	boardPath := filepath.Join(outDir, "review.png")
	diffPath := filepath.Join(outDir, "difference.png")
	reportPath := filepath.Join(outDir, "likeness.json")

	board, rows := LikenessEvidenceBoard(refImg, draftImg, diag, regions, opts.RegionOrder, prevImg)
	diffImg := LikenessOverlay(draftImg, diag)
	if err := writePNGsParallel([]pngWriteJob{
		{path: boardPath, img: board.ToImage()},
		{path: diffPath, img: diffImg.ToImage()},
	}); err != nil {
		return LikenessResult{}, err
	}

	res := LikenessResult{
		Format:    "dezirobroso-likeness-v1",
		Reference: refRec,
		Current:   draftRec,
		Settings: LikenessSettings{
			AlphaThreshold:              opts.AlphaThreshold,
			LineTolerancePx:             opts.LineTolerancePx,
			DetailScale:                 opts.DetailScale,
			OrientationToleranceDegrees: 45,
		},
		EvidenceRows: rows,
		Evidence:     boardPath,
		Difference:   diffPath,
		Legend: map[string]string{
			"blue":    "missing silhouette or line",
			"magenta": "extra silhouette or line",
			"amber":   "color difference inside both silhouettes",
		},
		Whole:    summary.Whole,
		Regions:  summary.Regions,
		Previous: prevRes,
	}
	if err := WriteJSON(reportPath, res); err != nil {
		return LikenessResult{}, err
	}
	res.Report = reportPath
	return res, nil
}
