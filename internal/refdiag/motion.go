package refdiag

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
)

// AttachmentSpec defines a driver/follower patch pair for NCC motion tracking.
type AttachmentSpec struct {
	Driver   Box `json:"driver"`
	Follower Box `json:"follower"`
	SearchPx int `json:"search_px,omitempty"` // default 24, in [3, 192]
}

// MotionOptions configures AssessMotion and ReviewMotion.
type MotionOptions struct {
	Regions     map[string]Box
	Attachments map[string]AttachmentSpec
	MarginPx    int // default 16, in [1, 256]
	AlphaFloor  int // default 240, in [1, 250]
}

// NamedFrame pairs a pose name with an already-loaded RGBA capture.
type NamedFrame struct {
	Name  string
	Frame *RGBA
}

// NamedFramePath pairs a pose name with its PNG path in playback order.
type NamedFramePath struct {
	Name string
	Path string
}

// SeamStats summarizes interior thinning and new dark strokes for a frame or region.
type SeamStats struct {
	ProtectedPx                   int `json:"protected_px"`
	ThinnedPx                     int `json:"thinned_px"`
	GapPx                         int `json:"gap_px"`
	LargestThinnedComponentPx     int `json:"largest_thinned_component_px"`
	NewDarkStrokePx               int `json:"new_dark_stroke_px"`
	LargestDarkStrokeComponentPx  int `json:"largest_dark_stroke_component_px"`
}

// AttachmentLocateResult reports NCC displacement for one patch.
type AttachmentLocateResult struct {
	OffsetXYPx  [2]int  `json:"offset_xy_px"`
	Correlation float64 `json:"correlation"`
	Reliable    bool    `json:"reliable"`
}

// AttachmentLinkResult reports driver and follower tracking and their combined status.
type AttachmentLinkResult struct {
	Driver   AttachmentLocateResult `json:"driver"`
	Follower AttachmentLocateResult `json:"follower"`
	Status   string                 `json:"status"`
}

// MotionFrameResult holds diagnostics for one motion pose capture.
type MotionFrameResult struct {
	Whole       SeamStats                       `json:"whole"`
	Regions     map[string]SeamStats            `json:"regions"`
	Attachments map[string]AttachmentLinkResult `json:"attachments"`
}

// MotionSettings records margin and alpha floor thresholds.
type MotionSettings struct {
	MarginPx   int `json:"margin_px"`
	AlphaFloor int `json:"alpha_floor"`
}

// MotionAssessment is the pure computational output of AssessMotion.
type MotionAssessment struct {
	Settings                        MotionSettings               `json:"settings"`
	Regions                         map[string]Box               `json:"regions"`
	Frames                          map[string]MotionFrameResult `json:"frames"`
	WorstPose                       string                       `json:"worst_pose"`
	VariableThinningPx              int                          `json:"variable_thinning_px"`
	VariableDarkStrokePx            int                          `json:"variable_dark_stroke_px"`
	SampleTransitions               int                          `json:"sample_transitions"`
	ChangedThinningPxAcrossSamples  int                          `json:"changed_thinning_px_across_samples"`
	ChangedDarkStrokePxAcrossSamples int                         `json:"changed_dark_stroke_px_across_samples"`
}

// MotionResult is written to motion-review.json and returned by ReviewMotion.
type MotionResult struct {
	Format             string                `json:"format"`
	Neutral            FileRecord            `json:"neutral"`
	Captures           map[string]FileRecord `json:"captures"`
	Evidence           string                `json:"evidence"`
	DarkStrokeEvidence string                `json:"dark_stroke_evidence"`
	Report             string                `json:"report"`
	MotionAssessment
}

type preparedPatch struct {
	patch  []float64
	pw, ph int
	window Box
	origin [2]int
}

type preparedLink struct {
	driver   preparedPatch
	follower preparedPatch
}

func motionGrayscale(frame *RGBA) []float64 {
	g := frame.CompositeOver(likenessBackdrop).L()
	out := make([]float64, len(g.Pix))
	for i, v := range g.Pix {
		out[i] = float64(v)
	}
	return out
}

func extractSubF64(src []float64, w int, box Box) []float64 {
	bw, bh := box.W(), box.H()
	out := make([]float64, bw*bh)
	for y := 0; y < bh; y++ {
		copy(out[y*bw:(y+1)*bw], src[(box[1]+y)*w+box[0]:(box[1]+y)*w+box[2]])
	}
	return out
}

func prepareAttachment(neutral []float64, w, h int, box Box, radius int) (preparedPatch, error) {
	pw, ph := box.W(), box.H()
	patch := extractSubF64(neutral, w, box)
	var sum float64
	for _, v := range patch {
		sum += v
	}
	mean := sum / float64(len(patch))
	var vsum float64
	for _, v := range patch {
		d := v - mean
		vsum += d * d
	}
	std := math.Sqrt(vsum / float64(len(patch)))
	if min(pw, ph) < 8 || std < 4 {
		return preparedPatch{}, fmt.Errorf("Motion landmarks need an 8 px or larger distinctive patch: %v", box)
	}
	window := Box{
		max(0, box[0]-radius),
		max(0, box[1]-radius),
		min(w, box[2]+radius),
		min(h, box[3]+radius),
	}
	return preparedPatch{patch: patch, pw: pw, ph: ph, window: window, origin: [2]int{box[0], box[1]}}, nil
}

func locateAttachment(gray []float64, w int, prep preparedPatch) AttachmentLocateResult {
	win := extractSubF64(gray, w, prep.window)
	scores, ow, oh := MatchTemplateNCC(win, prep.window.W(), prep.window.H(), prep.patch, prep.pw, prep.ph)
	bestIdx := 0
	for i := 1; i < len(scores); i++ {
		if scores[i] > scores[bestIdx] {
			bestIdx = i
		}
	}
	row, col := bestIdx/ow, bestIdx%ow
	conf := scores[bestIdx]
	atEdge := row == 0 || row == oh-1 || col == 0 || col == ow-1
	dx := prep.window[0] + col - prep.origin[0]
	dy := prep.window[1] + row - prep.origin[1]
	return AttachmentLocateResult{
		OffsetXYPx:  [2]int{dx, dy},
		Correlation: RoundN(conf, 4),
		Reliable:    conf >= 0.80 && !atEdge,
	}
}

func prepareLinks(neutral *RGBA, settings map[string]AttachmentSpec) (map[string]preparedLink, error) {
	if len(settings) == 0 {
		return map[string]preparedLink{}, nil
	}
	gray := motionGrayscale(neutral)
	out := make(map[string]preparedLink, len(settings))
	for name, link := range settings {
		radius := link.SearchPx
		if radius == 0 {
			radius = 24
		}
		if radius < 3 || radius > 192 {
			return nil, errors.New("Attachment search must be between 3 and 192 px")
		}
		dBox, err := describeFrameBox(link.Driver, neutral.W, neutral.H)
		if err != nil {
			return nil, err
		}
		fBox, err := describeFrameBox(link.Follower, neutral.W, neutral.H)
		if err != nil {
			return nil, err
		}
		dp, err := prepareAttachment(gray, neutral.W, neutral.H, dBox, radius)
		if err != nil {
			return nil, err
		}
		fp, err := prepareAttachment(gray, neutral.W, neutral.H, fBox, radius)
		if err != nil {
			return nil, err
		}
		out[name] = preparedLink{driver: dp, follower: fp}
	}
	return out, nil
}

func measureLinks(frame *RGBA, links map[string]preparedLink) map[string]AttachmentLinkResult {
	if len(links) == 0 {
		return map[string]AttachmentLinkResult{}
	}
	gray := motionGrayscale(frame)
	found := make(map[string]AttachmentLinkResult, len(links))
	for name, lk := range links {
		a := locateAttachment(gray, frame.W, lk.driver)
		b := locateAttachment(gray, frame.W, lk.follower)
		aDist := math.Hypot(float64(a.OffsetXYPx[0]), float64(a.OffsetXYPx[1]))
		bDist := math.Hypot(float64(b.OffsetXYPx[0]), float64(b.OffsetXYPx[1]))
		var status string
		switch {
		case !a.Reliable || !b.Reliable:
			status = "uncertain"
		case aDist >= 4 && bDist <= 1:
			status = "follower_stationary"
		case aDist < 4:
			status = "driver_motion_too_small"
		default:
			status = "both_moved"
		}
		found[name] = AttachmentLinkResult{Driver: a, Follower: b, Status: status}
	}
	return found
}

func closeCuts(opaque []bool, w, h, radius int) []bool {
	pw, ph := w+2*radius, h+2*radius
	padded := make([]bool, pw*ph)
	for y := 0; y < h; y++ {
		copy(padded[(y+radius)*pw+radius:(y+radius)*pw+radius+w], opaque[y*w:(y+1)*w])
	}
	sz := 2*radius + 1
	dil := MaxFilterBool(padded, pw, ph, sz)
	ero := MinFilterBool(dil, pw, ph, sz)
	out := make([]bool, w*h)
	for y := 0; y < h; y++ {
		copy(out[y*w:(y+1)*w], ero[(y+radius)*pw+radius:(y+radius)*pw+radius+w])
	}
	return out
}

func opaqueCore(alpha []uint8, w, h, margin int) []bool {
	opaque := make([]bool, w*h)
	for i, a := range alpha {
		opaque[i] = a >= 250
	}
	closed := closeCuts(opaque, w, h, 14)
	dist, _ := DistanceTransformEDT(closed, w, h)
	core := make([]bool, w*h)
	mf := float64(margin)
	for i, d := range dist {
		core[i] = d > mf
	}
	return core
}

func rgbaEqual(a, b *RGBA) bool {
	if a.W != b.W || a.H != b.H || len(a.Pix) != len(b.Pix) {
		return false
	}
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			return false
		}
	}
	return true
}

func newDarkStrokes(neutral, frame *RGBA, core []bool) []bool {
	w, h := neutral.W, neutral.H
	n := w * h
	out := make([]bool, n)
	if rgbaEqual(neutral, frame) {
		return out
	}
	ref := motionGrayscale(neutral)
	mov := motionGrayscale(frame)
	scale := min(1.0, 512.0/float64(max(w, h)))
	sw := max(1, int(math.RoundToEven(float64(w)*scale)))
	sh := max(1, int(math.RoundToEven(float64(h)*scale)))
	refSmall := ResizeBilinearF64(ref, w, h, sw, sh)
	movSmall := ResizeBilinearF64(mov, w, h, sw, sh)
	for i := range refSmall {
		refSmall[i] /= 255.0
		movSmall[i] /= 255.0
	}
	dySmall, dxSmall := OpticalFlowTVL1(refSmall, movSmall, sw, sh, 4)
	dyFull := ResizeBilinearF64(dySmall, sw, sh, w, h)
	dxFull := ResizeBilinearF64(dxSmall, sw, sh, w, h)
	sy := make([]float64, n)
	sx := make([]float64, n)
	scaleY := float64(h) / float64(sh)
	scaleX := float64(w) / float64(sw)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			sy[i] = float64(y) + dyFull[i]*scaleY
			sx[i] = float64(x) + dxFull[i]*scaleX
		}
	}
	aligned := MapCoordinatesBilinear(mov, w, h, sy, sx)
	frameAlphaF := make([]float64, n)
	for i := 0; i < n; i++ {
		frameAlphaF[i] = float64(frame.Pix[i*4+3])
	}
	alignedAlpha := MapCoordinatesBilinear(frameAlphaF, w, h, sy, sx)
	blurAligned := GaussianFilterF64(aligned, w, h, 3)
	blurRef := GaussianFilterF64(ref, w, h, 3)
	refDiff := make([]float64, n)
	for i := 0; i < n; i++ {
		refDiff[i] = blurRef[i] - ref[i]
	}
	origLines := MaxFilterF64(refDiff, w, h, 7)
	for i := 0; i < n; i++ {
		localDark := blurAligned[i] - aligned[i]
		if core[i] && alignedAlpha[i] >= 245 && (ref[i]-aligned[i]) > 23 && localDark > 13 && origLines[i] < 10 {
			out[i] = true
		}
	}
	return out
}

func computeSeamStats(core []bool, alpha []uint8, w, h, floor int, dark []bool, box Box) SeamStats {
	bw, bh := box.W(), box.H()
	line := make([]bool, bw*bh)
	darkSub := make([]bool, bw*bh)
	hardFloor := min(192, floor)
	var protectedCnt, thinnedCnt, gapCnt, darkCnt int
	for y := 0; y < bh; y++ {
		sy := box[1] + y
		for x := 0; x < bw; x++ {
			si := sy*w + (box[0] + x)
			di := y*bw + x
			if core[si] {
				protectedCnt++
				if int(alpha[si]) < floor {
					line[di] = true
					thinnedCnt++
				}
				if int(alpha[si]) < hardFloor {
					gapCnt++
				}
			}
			if dark[si] {
				darkSub[di] = true
				darkCnt++
			}
		}
	}
	return SeamStats{
		ProtectedPx:                  protectedCnt,
		ThinnedPx:                    thinnedCnt,
		GapPx:                        gapCnt,
		LargestThinnedComponentPx:    LargestComponentArea(line, bw, bh),
		NewDarkStrokePx:              darkCnt,
		LargestDarkStrokeComponentPx: LargestComponentArea(darkSub, bw, bh),
	}
}

// AssessMotion detects interior seams, thinning, new dark strokes, intermittent changes
// across playback order, and attachment tracking across poses.
func AssessMotion(
	neutral *RGBA,
	poses []NamedFrame,
	opts MotionOptions,
) (MotionAssessment, *RGBA, []bool, []bool, error) {
	margin := opts.MarginPx
	if margin == 0 {
		margin = 16
	}
	alphaFloor := opts.AlphaFloor
	if alphaFloor == 0 {
		alphaFloor = 240
	}
	if margin < 1 || margin > 256 || alphaFloor < 1 || alphaFloor > 250 {
		return MotionAssessment{}, nil, nil, nil, errors.New("Use an interior margin of 1–256 px and an alpha floor of 1–250")
	}
	w, h := neutral.W, neutral.H
	n := w * h
	neutralAlpha := neutral.Channel(3).Pix
	minA, maxA := uint8(255), uint8(0)
	for _, a := range neutralAlpha {
		minA = min(minA, a)
		maxA = max(maxA, a)
	}
	if minA >= 250 || maxA < 250 {
		return MotionAssessment{}, nil, nil, nil, errors.New("Use a transparent neutral capture containing an opaque subject")
	}
	protected := opaqueCore(neutralAlpha, w, h, margin)
	opaqueRef := make([]bool, n)
	anyProt := false
	for i := 0; i < n; i++ {
		if protected[i] {
			anyProt = true
			if neutralAlpha[i] >= 250 {
				opaqueRef[i] = true
			}
		}
	}
	if !anyProt {
		return MotionAssessment{}, nil, nil, nil, errors.New("The neutral capture has no opaque interior at the chosen margin")
	}
	boxes := make(map[string]Box, len(opts.Regions))
	for k, b := range opts.Regions {
		valid, err := describeFrameBox(b, w, h)
		if err != nil {
			return MotionAssessment{}, nil, nil, nil, err
		}
		boxes[k] = valid
	}
	links, err := prepareLinks(neutral, opts.Attachments)
	if err != nil {
		return MotionAssessment{}, nil, nil, nil, err
	}
	if len(poses) == 0 {
		return MotionAssessment{}, nil, nil, nil, errors.New("Supply at least one motion capture")
	}

	// Validate poses first so errors are deterministic.
	for _, p := range poses {
		if p.Frame.W != w || p.Frame.H != h {
			return MotionAssessment{}, nil, nil, nil, fmt.Errorf("Pose %q does not match the neutral capture dimensions", p.Name)
		}
		sa := p.Frame.Channel(3).Pix
		lo, hi := uint8(255), uint8(0)
		for _, a := range sa {
			lo = min(lo, a)
			hi = max(hi, a)
		}
		if lo >= 250 || hi < 250 {
			return MotionAssessment{}, nil, nil, nil, fmt.Errorf("Pose %q needs the same transparent capture feed", p.Name)
		}
	}

	// Process frames in parallel, then aggregate in playback order.
	type frameOut struct {
		res  MotionFrameResult
		mask []bool
		dark []bool
	}
	outs := make([]frameOut, len(poses))
	fullBox := Box{0, 0, w, h}
	parallelEach(len(poses), func(idx int) {
		frame := poses[idx].Frame
		sample := frame.Channel(3).Pix
		sampleOpaque := make([]bool, n)
		for i, a := range sample {
			sampleOpaque[i] = a >= 250
		}
		narrowCuts := closeCuts(sampleOpaque, w, h, 2)
		sampleCore := opaqueCore(sample, w, h, margin)
		core := make([]bool, n)
		mask := make([]bool, n)
		for i := 0; i < n; i++ {
			if opaqueRef[i] && sampleCore[i] && narrowCuts[i] {
				core[i] = true
				if int(sample[i]) < alphaFloor {
					mask[i] = true
				}
			}
		}
		dark := newDarkStrokes(neutral, frame, protected)
		whole := computeSeamStats(core, sample, w, h, alphaFloor, dark, fullBox)
		regStats := make(map[string]SeamStats, len(boxes))
		for name, box := range boxes {
			regStats[name] = computeSeamStats(core, sample, w, h, alphaFloor, dark, box)
		}
		outs[idx] = frameOut{
			res: MotionFrameResult{
				Whole:       whole,
				Regions:     regStats,
				Attachments: measureLinks(frame, links),
			},
			mask: mask,
			dark: dark,
		}
	})

	frames := make(map[string]MotionFrameResult, len(poses))
	alphaHits := make([]uint32, n)
	darkHits := make([]uint32, n)
	var prevMask, prevDark []bool
	var transCount, alphaTrans, darkTrans int
	worstName := ""
	worstTotal := -1
	var worstFrame *RGBA
	var worstMask, worstDark []bool

	for idx, p := range poses {
		fo := outs[idx]
		frames[p.Name] = fo.res
		for i := 0; i < n; i++ {
			if fo.mask[i] {
				alphaHits[i]++
			}
			if fo.dark[i] {
				darkHits[i]++
			}
		}
		if prevMask != nil {
			for i := 0; i < n; i++ {
				if fo.mask[i] != prevMask[i] {
					alphaTrans++
				}
				if fo.dark[i] != prevDark[i] {
					darkTrans++
				}
			}
			transCount++
		}
		prevMask, prevDark = fo.mask, fo.dark
		total := fo.res.Whole.ThinnedPx + fo.res.Whole.NewDarkStrokePx
		if total > worstTotal {
			worstTotal = total
			worstName = p.Name
			worstFrame = p.Frame
			worstMask = fo.mask
			worstDark = fo.dark
		}
	}

	frameCount := uint32(len(poses))
	var varThin, varDark int
	for i := 0; i < n; i++ {
		if alphaHits[i] > 0 && alphaHits[i] < frameCount {
			varThin++
		}
		if darkHits[i] > 0 && darkHits[i] < frameCount {
			varDark++
		}
	}

	return MotionAssessment{
		Settings:                         MotionSettings{MarginPx: margin, AlphaFloor: alphaFloor},
		Regions:                          boxes,
		Frames:                           frames,
		WorstPose:                        worstName,
		VariableThinningPx:               varThin,
		VariableDarkStrokePx:             varDark,
		SampleTransitions:                transCount,
		ChangedThinningPxAcrossSamples:   alphaTrans,
		ChangedDarkStrokePxAcrossSamples: darkTrans,
	}, worstFrame, worstMask, worstDark, nil
}

// ReviewMotion runs full motion review on files, writing seams.png, dark-strokes.png,
// and motion-review.json into outDir.
func ReviewMotion(
	neutralPath string,
	poses []NamedFramePath,
	outDir string,
	opts MotionOptions,
) (MotionResult, error) {
	neutral, neutralRec, err := ReadFrame(neutralPath)
	if err != nil {
		return MotionResult{}, err
	}
	loaded := make([]NamedFrame, 0, len(poses))
	captures := make(map[string]FileRecord, len(poses))
	for _, p := range poses {
		img, rec, err := ReadFrame(p.Path)
		if err != nil {
			return MotionResult{}, err
		}
		loaded = append(loaded, NamedFrame{Name: p.Name, Frame: img})
		captures[p.Name] = rec
	}
	assess, worstFrame, worstMask, worstDark, err := AssessMotion(neutral, loaded, opts)
	if err != nil {
		return MotionResult{}, err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return MotionResult{}, err
	}
	marked := worstFrame.CompositeOver(likenessBackdrop)
	marked.SetMask(worstMask, [3]uint8{242, 81, 147})
	lines := neutral.CompositeOver(likenessBackdrop)
	lines.SetMask(worstDark, [3]uint8{250, 172, 58})

	evidencePath := filepath.Join(outDir, "seams.png")
	darkPath := filepath.Join(outDir, "dark-strokes.png")
	reportPath := filepath.Join(outDir, "motion-review.json")
	if err := writePNGsParallel([]pngWriteJob{
		{path: evidencePath, img: marked.ToImage()},
		{path: darkPath, img: lines.ToImage()},
	}); err != nil {
		return MotionResult{}, err
	}
	res := MotionResult{
		Format:             "dezirobroso-motion-review-v1",
		Neutral:            neutralRec,
		Captures:           captures,
		Evidence:           evidencePath,
		DarkStrokeEvidence: darkPath,
		Report:             reportPath,
		MotionAssessment:   assess,
	}
	if err := WriteJSON(reportPath, res); err != nil {
		return MotionResult{}, err
	}
	return res, nil
}
