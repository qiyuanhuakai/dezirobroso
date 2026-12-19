package refdiag

import (
	"bytes"
	"errors"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Landmark pairs a canvas pixel coordinate with its corresponding source image coordinate.
type Landmark struct {
	CanvasXY [2]float64 `json:"canvas_xy"`
	SourceXY [2]float64 `json:"source_xy"`
}

// LandmarkDetail reports fitted predictions and residuals for one named landmark.
type LandmarkDetail struct {
	CanvasXY          [2]float64 `json:"canvas_xy"`
	SourceXY          [2]float64 `json:"source_xy"`
	PredictedSourceXY [2]float64 `json:"predicted_source_xy"`
	ErrorCanvasPx     float64    `json:"error_canvas_px"`
}

// LandmarkFootprintResult summarizes the convex hull of canvas landmarks.
type LandmarkFootprintResult struct {
	HullCanvasXY       [][2]float64 `json:"hull_canvas_xy"`
	AreaCanvasPx2      float64      `json:"area_canvas_px2"`
	CanvasAreaFraction float64      `json:"canvas_area_fraction"`
}

// RegistrationFit holds the similarity fit geometry and diagnostics.
type RegistrationFit struct {
	CanvasCenterToSourceCenter [2][3]float64             `json:"canvas_center_to_source_center"`
	CanvasBoxXYXY              Box                       `json:"canvas_box_xyxy"`
	NativeBoxXYXY              Box                       `json:"native_box_xyxy"`
	SourceArtworkBoxXYXY       *Box                      `json:"source_artwork_box_xyxy,omitempty"`
	SourcePixelsPerCanvasPixel float64                   `json:"source_pixels_per_canvas_pixel"`
	FittedLandmarkRMSCanvasPx  float64                   `json:"fitted_landmark_rms_canvas_px"`
	LandmarkFootprint          LandmarkFootprintResult   `json:"landmark_footprint"`
	Landmarks                  map[string]LandmarkDetail `json:"landmarks"`
}

// RegistrationOptions configures RegisterReference.
type RegistrationOptions struct {
	SampleScale      int
	SourceArtworkBox *Box
	CanvasBox        *Box
}

// ImageFileRecord extends FileRecord with pixel dimensions.
type ImageFileRecord struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	SizePx [2]int `json:"size_px"`
}

// RegistrationResult is written to registration.json and returned by RegisterReference.
type RegistrationResult struct {
	Report             string          `json:"report,omitempty"`
	Source             ImageFileRecord `json:"source"`
	AlignedTo          ImageFileRecord `json:"aligned_to"`
	Native             string          `json:"native"`
	Aligned            string          `json:"aligned"`
	AlignedSampleScale int             `json:"aligned_sample_scale"`
	RegistrationFit
}

func validateLandmarkPoint(pt [2]float64, w, h int, label string) error {
	if !isFinite(pt[0]) || !isFinite(pt[1]) ||
		!(0 <= pt[0] && pt[0] < float64(w) && 0 <= pt[1] && pt[1] < float64(h)) {
		return fmt.Errorf("%s must be a pixel coordinate inside %d × %d", label, w, h)
	}
	return nil
}

func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// LandmarkFootprint computes the convex hull, area, and canvas fraction of canvas landmarks.
func LandmarkFootprint(points [][2]float64, canvasW, canvasH int) LandmarkFootprintResult {
	seen := make(map[[2]float64]struct{}, len(points))
	ordered := make([][2]float64, 0, len(points))
	for _, p := range points {
		if _, ok := seen[p]; !ok {
			seen[p] = struct{}{}
			ordered = append(ordered, p)
		}
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i][0] != ordered[j][0] {
			return ordered[i][0] < ordered[j][0]
		}
		return ordered[i][1] < ordered[j][1]
	})
	halfHull := func(pts [][2]float64) [][2]float64 {
		var hull [][2]float64
		for _, p := range pts {
			for len(hull) >= 2 {
				a, b := hull[len(hull)-2], hull[len(hull)-1]
				if (b[0]-a[0])*(p[1]-a[1]) > (b[1]-a[1])*(p[0]-a[0]) {
					break
				}
				hull = hull[:len(hull)-1]
			}
			hull = append(hull, p)
		}
		return hull
	}
	rev := make([][2]float64, len(ordered))
	for i := range ordered {
		rev[i] = ordered[len(ordered)-1-i]
	}
	lower := halfHull(ordered)
	upper := halfHull(rev)
	hull := make([][2]float64, 0, len(lower)+len(upper))
	if len(lower) > 1 {
		hull = append(hull, lower[:len(lower)-1]...)
	} else {
		hull = append(hull, lower...)
	}
	if len(upper) > 1 {
		hull = append(hull, upper[:len(upper)-1]...)
	}
	var area float64
	if len(hull) >= 3 {
		ox, oy := hull[0][0], hull[0][1]
		for i := 1; i+1 < len(hull); i++ {
			x1, y1 := hull[i][0], hull[i][1]
			x2, y2 := hull[i+1][0], hull[i+1][1]
			area += (x1-ox)*(y2-oy) - (x2-ox)*(y1-oy)
		}
		area /= 2
	}
	return LandmarkFootprintResult{
		HullCanvasXY:       hull,
		AreaCanvasPx2:      area,
		CanvasAreaFraction: area / float64(canvasW*canvasH),
	}
}

// FitRegistration computes a 2D similarity (Procrustes) transform from canvas to source
// using named landmark correspondences.
func FitRegistration(
	anchors map[string]Landmark,
	canvasW, canvasH, sourceW, sourceH int,
	sourceArtworkBox *Box,
	canvasBox *Box,
) ([6]float64, RegistrationFit, error) {
	cbox := Box{0, 0, canvasW, canvasH}
	if canvasBox != nil {
		cbox = *canvasBox
	}
	if err := ValidateBox(cbox, "canvas_box", canvasW, canvasH); err != nil {
		return [6]float64{}, RegistrationFit{}, err
	}
	if len(anchors) < 2 {
		return [6]float64{}, RegistrationFit{}, errors.New("Give at least two named landmarks")
	}

	names := make([]string, 0, len(anchors))
	for name := range anchors {
		names = append(names, name)
	}
	sort.Strings(names)

	canvasPts := make([][2]float64, 0, len(names))
	sourcePts := make([][2]float64, 0, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			return [6]float64{}, RegistrationFit{}, fmt.Errorf("Landmark %q needs a name, canvas_xy and source_xy", name)
		}
		a := anchors[name]
		if err := validateLandmarkPoint(a.CanvasXY, canvasW, canvasH, name+" canvas_xy"); err != nil {
			return [6]float64{}, RegistrationFit{}, err
		}
		if err := validateLandmarkPoint(a.SourceXY, sourceW, sourceH, name+" source_xy"); err != nil {
			return [6]float64{}, RegistrationFit{}, err
		}
		canvasPts = append(canvasPts, a.CanvasXY)
		sourcePts = append(sourcePts, a.SourceXY)
	}

	n := float64(len(names))
	var cx, cy, sx, sy float64
	for i := range canvasPts {
		cx += canvasPts[i][0]
		cy += canvasPts[i][1]
		sx += sourcePts[i][0]
		sy += sourcePts[i][1]
	}
	cx /= n
	cy /= n
	sx /= n
	sy /= n

	var variance, numA, numB float64
	for i := range canvasPts {
		x := canvasPts[i][0] - cx
		y := canvasPts[i][1] - cy
		u := sourcePts[i][0] - sx
		v := sourcePts[i][1] - sy
		variance += x*x + y*y
		numA += x*u + y*v
		numB += x*v - y*u
	}
	if variance == 0 {
		return [6]float64{}, RegistrationFit{}, errors.New("Canvas landmarks must occupy different positions")
	}
	a := numA / variance
	b := numB / variance
	scale := math.Hypot(a, b)
	if !isFinite(scale) || scale == 0 {
		return [6]float64{}, RegistrationFit{}, errors.New("The landmarks do not determine a usable source scale")
	}
	tx := sx - a*cx + b*cy
	ty := sy - b*cx - a*cy

	// Landmarks use pixel centers; Pillow affine transform uses edge coordinates.
	edgeX := tx + (1-a+b)/2
	edgeY := ty + (1-a-b)/2
	left, top, right, bottom := cbox[0], cbox[1], cbox[2], cbox[3]
	edgeX += a*float64(left) - b*float64(top)
	edgeY += b*float64(left) + a*float64(top)
	width, height := float64(right-left), float64(bottom-top)
	corners := [4][2]float64{{0, 0}, {width, 0}, {width, height}, {0, height}}
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, c := range corners {
		px := a*c[0] - b*c[1] + edgeX
		py := b*c[0] + a*c[1] + edgeY
		minX, maxX = min(minX, px), max(maxX, px)
		minY, maxY = min(minY, py), max(maxY, py)
	}
	const tol = 1e-8
	nativeBox := Box{
		int(math.Floor(minX + tol)),
		int(math.Floor(minY + tol)),
		int(math.Ceil(maxX - tol)),
		int(math.Ceil(maxY - tol)),
	}
	if !(0 <= nativeBox[0] && nativeBox[0] < nativeBox[2] && nativeBox[2] <= sourceW &&
		0 <= nativeBox[1] && nativeBox[1] < nativeBox[3] && nativeBox[3] <= sourceH) {
		return [6]float64{}, RegistrationFit{}, fmt.Errorf("The fitted canvas extends outside the source image: %v", nativeBox)
	}

	var artworkCopy *Box
	if sourceArtworkBox != nil {
		if err := ValidateBox(*sourceArtworkBox, "source_artwork_box", sourceW, sourceH); err != nil {
			return [6]float64{}, RegistrationFit{}, err
		}
		panel := *sourceArtworkBox
		for _, name := range names {
			pt := anchors[name].SourceXY
			if !(float64(panel[0]) <= pt[0] && pt[0] < float64(panel[2]) &&
				float64(panel[1]) <= pt[1] && pt[1] < float64(panel[3])) {
				return [6]float64{}, RegistrationFit{}, fmt.Errorf("Landmark %q is outside the source artwork panel: %v", name, panel)
			}
		}
		if !(panel[0] <= nativeBox[0] && panel[1] <= nativeBox[1] && nativeBox[2] <= panel[2] && nativeBox[3] <= panel[3]) {
			return [6]float64{}, RegistrationFit{}, fmt.Errorf("The fitted canvas extends outside the source artwork panel: %v vs %v", nativeBox, panel)
		}
		artworkCopy = &panel
	}

	details := make(map[string]LandmarkDetail, len(names))
	var sqErrSum float64
	for _, name := range names {
		anc := anchors[name]
		x, y := anc.CanvasXY[0], anc.CanvasXY[1]
		u, v := anc.SourceXY[0], anc.SourceXY[1]
		pred := [2]float64{a*x - b*y + tx, b*x + a*y + ty}
		errPx := math.Hypot(pred[0]-u, pred[1]-v) / scale
		sqErrSum += errPx * errPx
		details[name] = LandmarkDetail{
			CanvasXY:          anc.CanvasXY,
			SourceXY:          anc.SourceXY,
			PredictedSourceXY: pred,
			ErrorCanvasPx:     errPx,
		}
	}
	rms := math.Sqrt(sqErrSum / n)
	transform := [6]float64{a, -b, edgeX, b, a, edgeY}
	fit := RegistrationFit{
		CanvasCenterToSourceCenter: [2][3]float64{{a, -b, tx}, {b, a, ty}},
		CanvasBoxXYXY:              cbox,
		NativeBoxXYXY:              nativeBox,
		SourceArtworkBoxXYXY:       artworkCopy,
		SourcePixelsPerCanvasPixel: scale,
		FittedLandmarkRMSCanvasPx:  rms,
		LandmarkFootprint:          LandmarkFootprint(canvasPts, canvasW, canvasH),
		Landmarks:                  details,
	}
	return transform, fit, nil
}

// RegisterReference fits and resamples sourcePath onto canvasPath's coordinate space,
// writing native.png, aligned.png, and registration.json into outDir.
func RegisterReference(
	sourcePath, canvasPath string,
	anchors map[string]Landmark,
	outDir string,
	opts RegistrationOptions,
) (RegistrationResult, error) {
	sampleScale := opts.SampleScale
	if sampleScale == 0 {
		sampleScale = 1
	}
	if err := ValidateSampleScale(sampleScale); err != nil {
		return RegistrationResult{}, err
	}
	source, srcInfo, err := ReadRGBA(sourcePath)
	if err != nil {
		return RegistrationResult{}, err
	}
	canvas, canInfo, err := ReadRGBA(canvasPath)
	if err != nil {
		return RegistrationResult{}, err
	}
	transform, fit, err := FitRegistration(
		anchors, canvas.W, canvas.H, source.W, source.H,
		opts.SourceArtworkBox, opts.CanvasBox,
	)
	if err != nil {
		return RegistrationResult{}, err
	}

	nativePath := filepath.Join(outDir, "native.png")
	alignedPath := filepath.Join(outDir, "aligned.png")
	reportPath := filepath.Join(outDir, "registration.json")
	for _, p := range []string{nativePath, alignedPath, reportPath} {
		if _, err := os.Lstat(p); err == nil {
			return RegistrationResult{}, fmt.Errorf("%w: The registration output directory already contains registration files", os.ErrExist)
		}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return RegistrationResult{}, err
	}

	nativeImg := source.Crop(fit.NativeBoxXYXY)
	translation := [6]float64{1, 0, float64(fit.NativeBoxXYXY[0]), 0, 1, float64(fit.NativeBoxXYXY[1])}
	isPureShift := sampleScale == 1
	if isPureShift {
		for i := 0; i < 6; i++ {
			if math.Abs(transform[i]-translation[i]) >= 1e-8 {
				isPureShift = false
				break
			}
		}
	}
	var alignedImg *RGBA
	if isPureShift {
		alignedImg = nativeImg
	} else {
		a, b, tx, c, d, ty := transform[0], transform[1], transform[2], transform[3], transform[4], transform[5]
		samplingSource := source
		if fit.SourceArtworkBoxXYXY != nil {
			panel := *fit.SourceArtworkBoxXYXY
			samplingSource = source.Crop(panel)
			tx -= float64(panel[0])
			ty -= float64(panel[1])
		}
		sc := float64(sampleScale)
		sampleTransform := [6]float64{a / sc, b / sc, tx, c / sc, d / sc, ty}
		cbox := fit.CanvasBoxXYXY
		sw := cbox.W() * sampleScale
		sh := cbox.H() * sampleScale
		alignedImg = AffineTransformRGBA(samplingSource, sw, sh, sampleTransform, true)
	}

	if isPureShift {
		// Encode once and write both identical PNG files concurrently.
		buf := pngBufPool.Get().(*bytes.Buffer)
		buf.Reset()
		defer pngBufPool.Put(buf)
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := enc.Encode(buf, nativeImg.ToImage()); err != nil {
			return RegistrationResult{}, err
		}
		raw := append([]byte(nil), buf.Bytes()...)
		var wErr1, wErr2 error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); wErr1 = os.WriteFile(nativePath, raw, 0o644) }()
		go func() { defer wg.Done(); wErr2 = os.WriteFile(alignedPath, raw, 0o644) }()
		wg.Wait()
		if wErr1 != nil {
			return RegistrationResult{}, wErr1
		}
		if wErr2 != nil {
			return RegistrationResult{}, wErr2
		}
	} else {
		if err := writePNGsParallel([]pngWriteJob{
			{path: nativePath, img: nativeImg.ToImage()},
			{path: alignedPath, img: alignedImg.ToImage()},
		}); err != nil {
			return RegistrationResult{}, err
		}
	}

	filePayload := RegistrationResult{
		Source:             ImageFileRecord{Path: srcInfo.Path, SHA256: srcInfo.SHA256, SizePx: [2]int{source.W, source.H}},
		AlignedTo:          ImageFileRecord{Path: canInfo.Path, SHA256: canInfo.SHA256, SizePx: [2]int{canvas.W, canvas.H}},
		Native:             nativePath,
		Aligned:            alignedPath,
		AlignedSampleScale: sampleScale,
		RegistrationFit:    fit,
	}
	if err := WriteJSON(reportPath, filePayload); err != nil {
		return RegistrationResult{}, err
	}
	filePayload.Report = reportPath
	return filePayload, nil
}
