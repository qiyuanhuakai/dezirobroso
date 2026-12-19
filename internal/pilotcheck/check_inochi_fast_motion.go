package pilotcheck

import (
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"net"
	"os/exec"
	"sort"
	"time"
)

// Constants matching pilot/check_inochi_fast_motion.py.
const (
	FastMotionFPS           = 60
	FastMotionActiveSeconds = 6
	TrackingSceneName       = "Dezirobroso tracking check"
	FullBodySceneName       = "桃花精灵 · 全身展示"
	SpoutSourceName         = "Peach Fairy · Spout"
)

// MotionAnalysis summarizes decoded head-region frame differences.
type MotionAnalysis struct {
	DecodedFrames          int      `json:"decoded_frames"`
	MeasuredFrames         int      `json:"measured_frames"`
	HeadFrameDifferenceP90 *float64 `json:"head_frame_difference_p90"`
	FramesWithHeadMotion   int      `json:"frames_with_head_motion"`
	LongestHeadHoldFrames  int      `json:"longest_head_hold_frames"`
}

// Ramp evaluates the cubic smoothstep clamped to [0, 1].
func Ramp(unit float64) float64 {
	t := math.Min(math.Max(unit, 0), 1)
	return t * t * (3 - 2*t)
}

// Pulse evaluates a smooth pulse centered at center with half-width 0.1s.
func Pulse(t, center float64) float64 {
	return Ramp(1 - math.Abs(t-center)/0.1)
}

// FastMotionSample returns Head Euler angles (roll, pitch, yaw) and blendshape weights at time t.
func FastMotionSample(t float64, daily bool) ([3]float64, map[string]float64) {
	strength := Ramp(t/0.38) * Ramp((float64(FastMotionActiveSeconds)-t)/0.45)
	tempo := 1.0
	if daily {
		tempo = 0.74
	}
	tau := 2 * math.Pi
	roll := strength * 17 * math.Sin(tau*1.12*tempo*t)
	pitch := strength * 12 * math.Sin(tau*0.86*tempo*t)
	yaw := strength * 18 * math.Sin(tau*0.78*tempo*t)
	var blinkTimes []float64
	if daily {
		blinkTimes = []float64{1.32, 3.60, 5.11}
	} else {
		blinkTimes = []float64{1.02, 2.16, 3.45, 4.62, 5.24}
	}
	blinks := 0.0
	for _, at := range blinkTimes {
		if p := Pulse(t, at); p > blinks {
			blinks = p
		}
	}
	gaze := strength * 0.60 * math.Sin(tau*1.1*tempo*t)
	breath := 0.5 - 0.5*math.Cos(tau*3.7*tempo*t)
	phrasing := 1.0
	if daily {
		phrasing = 1 - 0.8*Ramp(1-math.Abs(t-3.08)/0.37)
	}
	rightBlink := blinks
	if !daily {
		if p := Pulse(t, 3.00); p > rightBlink {
			rightBlink = p
		}
	}
	return [3]float64{roll, pitch, yaw}, map[string]float64{
		"eyeBlinkRight": rightBlink,
		"eyeBlinkLeft":  blinks,
		"jawOpen":       strength * 0.72 * breath * phrasing,
		"eyeLookInLeft": math.Max(0, -gaze),
		"eyeLookOutLeft": math.Max(0, gaze),
		"eyeLookUpLeft": strength * 0.40 * math.Max(0, math.Sin(tau*0.68*t)),
	}
}

// HeadFrameBox maps visible bounds on canvas to the 512x480 analysis frame head crop.
func HeadFrameBox(bounds [4]int, canvas [2]int, headFraction float64) ([2]int, [4]int) {
	width, height := 512, 480
	xs := float64(width) / float64(canvas[0])
	ys := float64(height) / float64(canvas[1])
	head := [4]int{
		int(math.RoundToEven(float64(bounds[0]) * xs)),
		int(math.RoundToEven(float64(bounds[1]) * ys)),
		int(math.RoundToEven(float64(bounds[2]) * xs)),
		int(math.RoundToEven((float64(bounds[1]) + float64(bounds[3]-bounds[1])*headFraction) * ys)),
	}
	return [2]int{width, height}, head
}

// AnalyzeMotionFrames summarizes frame-to-frame mean head differences over the active measurement window.
func AnalyzeMotionFrames(changes []float64, totalFrames int) MotionAnalysis {
	start := 2 * FastMotionFPS
	end := 6 * FastMotionFPS
	if start > len(changes) {
		start = len(changes)
	}
	if end > len(changes) {
		end = len(changes)
	}
	activity := changes[start:end]
	longestHold, held, motionFrames := 0, 0, 0
	for _, v := range activity {
		if v > 0.10 {
			motionFrames++
			held = 0
		} else {
			held++
			if held > longestHold {
				longestHold = held
			}
		}
	}
	var p90 *float64
	if len(activity) > 0 {
		ordered := make([]float64, len(activity))
		copy(ordered, activity)
		sort.Float64s(ordered)
		idx := int(0.9 * float64(len(ordered)-1))
		val := math.Round(ordered[idx]*1e4) / 1e4
		p90 = &val
	}
	return MotionAnalysis{
		DecodedFrames:          totalFrames,
		MeasuredFrames:         len(activity),
		HeadFrameDifferenceP90: p90,
		FramesWithHeadMotion:   motionFrames,
		LongestHeadHoldFrames:  longestHold,
	}
}

// FrameBust computes the 1280x720 waist-up transform and framing metadata without requiring OBS.
func FrameBust(bounds [4]int, manifest map[string]any, cropY int) ([2]int, [4]int, map[string]any, error) {
	width, height := 1280, 720
	left, top, right, bottom := bounds[0], bounds[1], bounds[2], bounds[3]
	headroom, bleed := 29, 57
	var scale float64
	var artworkCropY any
	if manifest == nil {
		scale = float64(height+bleed-headroom) / float64(bottom-top)
	} else {
		details, ok := asMap(manifest["model_details"])
		if !ok {
			return [2]int{}, [4]int{}, nil, errors.New("manifest missing model_details")
		}
		parts, ok := asSliceOfMaps(details["parts"])
		if !ok || len(parts) == 0 {
			return [2]int{}, [4]int{}, nil, errors.New("manifest missing parts")
		}
		modelTop := math.Inf(1)
		modelBottom := math.Inf(-1)
		for _, part := range parts {
			box, ok := part["texture_bounds_xywh"].([]any)
			if !ok || len(box) != 4 {
				return [2]int{}, [4]int{}, nil, errors.New("part missing texture_bounds_xywh")
			}
			by, _ := asFloat64(box[1])
			bh, _ := asFloat64(box[3])
			if by < modelTop {
				modelTop = by
			}
			if by+bh > modelBottom {
				modelBottom = by + bh
			}
		}
		if !(modelTop < float64(cropY) && float64(cropY) < modelBottom) {
			return [2]int{}, [4]int{}, nil, errors.New("The broadcast crop must be inside the full model")
		}
		cropFraction := (float64(cropY) - modelTop) / (modelBottom - modelTop)
		scale = float64(height-headroom) / (float64(bottom-top) * cropFraction)
		bleed = int(math.RoundToEven(float64(bottom-top)*scale + float64(headroom) - float64(height)))
		artworkCropY = cropY
	}
	x := float64(width)/2 - float64(left+right)/2*scale
	y := float64(headroom) - float64(top)*scale
	visible := [4]int{
		int(math.RoundToEven(float64(left)*scale + x)),
		headroom,
		int(math.RoundToEven(float64(right)*scale + x)),
		height,
	}
	framing := map[string]any{
		"headroom_px":        headroom,
		"bottom_bleed_px":    bleed,
		"source_scale":       scale,
		"source_position_xy": []float64{x, y},
		"artwork_crop_y":     artworkCropY,
	}
	return [2]int{width, height}, visible, framing, nil
}

// ApplyFrameBust computes and applies the waist-up scene item transform on OBS.
func ApplyFrameBust(obs OBSClient, sourceID int, bounds [4]int, manifest map[string]any, cropY int) ([2]int, [4]int, map[string]any, error) {
	canvas, visible, framing, err := FrameBust(bounds, manifest, cropY)
	if err != nil {
		return [2]int{}, [4]int{}, nil, err
	}
	pos := framing["source_position_xy"].([]float64)
	scale := framing["source_scale"].(float64)
	_, err = obs.Request("SetSceneItemTransform", map[string]any{
		"sceneName":   TrackingSceneName,
		"sceneItemId": sourceID,
		"sceneItemTransform": map[string]any{
			"positionX": pos[0], "positionY": pos[1], "scaleX": scale, "scaleY": scale,
		},
	})
	if err != nil {
		return [2]int{}, [4]int{}, nil, err
	}
	return canvas, visible, framing, nil
}

// FitBackdrop resets backdrop transform and moves it to index 0 in scene.
func FitBackdrop(obs OBSClient, scene string, itemID int) error {
	if _, err := obs.Request("SetSceneItemTransform", map[string]any{
		"sceneName":   scene,
		"sceneItemId": itemID,
		"sceneItemTransform": map[string]any{
			"positionX": 0, "positionY": 0, "scaleX": 1, "scaleY": 1,
		},
	}); err != nil {
		return err
	}
	_, err := obs.Request("SetSceneItemIndex", map[string]any{
		"sceneName":      scene,
		"sceneItemId":    itemID,
		"sceneItemIndex": 0,
	})
	return err
}

// PrepareFullScene creates/configures the full-body display scene in OBS.
func PrepareFullScene(obs OBSClient, bounds [4]int, stageName string) error {
	sl, err := obs.Request("GetSceneList", nil)
	if err != nil {
		return err
	}
	scenes, _ := asSliceOfMaps(sl["scenes"])
	found := false
	for _, s := range scenes {
		if n, _ := asString(s["sceneName"]); n == FullBodySceneName {
			found = true
			break
		}
	}
	if !found {
		if _, err := obs.Request("CreateScene", map[string]any{"sceneName": FullBodySceneName}); err != nil {
			return err
		}
	}
	il, err := obs.Request("GetSceneItemList", map[string]any{"sceneName": FullBodySceneName})
	if err != nil {
		return err
	}
	items := make(map[string]int)
	for _, item := range func() []map[string]any { s, _ := asSliceOfMaps(il["sceneItems"]); return s }() {
		sn, _ := asString(item["sourceName"])
		id, _ := asStrictInt(item["sceneItemId"])
		items[sn] = id
	}
	for _, name := range []string{stageName, SpoutSourceName} {
		if _, ok := items[name]; !ok {
			res, err := obs.Request("CreateSceneItem", map[string]any{"sceneName": FullBodySceneName, "sourceName": name})
			if err != nil {
				return err
			}
			id, _ := asStrictInt(res["sceneItemId"])
			items[name] = id
		}
	}
	scale := 656.0 / float64(bounds[3]-bounds[1])
	if _, err := obs.Request("SetSceneItemTransform", map[string]any{
		"sceneName":   FullBodySceneName,
		"sceneItemId": items[SpoutSourceName],
		"sceneItemTransform": map[string]any{
			"positionX": 640 - float64(bounds[0]+bounds[2])*scale/2,
			"positionY": 32 - float64(bounds[1])*scale,
			"scaleX":    scale,
			"scaleY":    scale,
		},
	}); err != nil {
		return err
	}
	return FitBackdrop(obs, FullBodySceneName, items[stageName])
}

// SendMotionSequence transmits an 8-second 60 Hz VMC sequence to loopback port.
func SendMotionSequence(port int, daily bool) (map[string]any, error) {
	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	frameCount := (FastMotionActiveSeconds + 2) * FastMotionFPS
	origin := time.Now()
	ticks := make([]time.Time, 0, frameCount)
	for frame := 0; frame < frameCount; frame++ {
		t := float64(frame)/float64(FastMotionFPS) - 1
		var angles [3]float64
		var signals map[string]float64
		if t >= 0 && t < float64(FastMotionActiveSeconds) {
			angles, signals = FastMotionSample(t, daily)
		}
		ticks = append(ticks, time.Now())
		for _, key := range TrackingSignals {
			_, _ = conn.Write(VMCBlendshape(key, float32(signals[key])))
		}
		_, _ = conn.Write(VMCHead(angles[0], angles[1], angles[2]))
		delay := origin.Add(time.Duration(float64(frame+1) * float64(time.Second) / float64(FastMotionFPS))).Sub(time.Now())
		if delay > 0 {
			time.Sleep(delay)
		}
	}
	gaps := make([]float64, len(ticks)-1)
	for i := 1; i < len(ticks); i++ {
		gaps[i-1] = ticks[i].Sub(ticks[i-1]).Seconds() * 1e3
	}
	sort.Float64s(gaps)
	p95 := math.Round(gaps[int(0.95*float64(len(gaps)))]*100) / 100
	return map[string]any{"samples": len(ticks), "target_hz": FastMotionFPS, "gap_ms_p95": p95}, nil
}

// CheckVideo decodes path via ffmpeg and analyzes head-region frame differences.
func CheckVideo(ffmpegPath, path string, bounds [4]int, canvas [2]int, headFraction float64) (MotionAnalysis, error) {
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	size, head := HeadFrameBox(bounds, canvas, headFraction)
	width, height := size[0], size[1]
	cmd := exec.Command(ffmpegPath, "-v", "error", "-i", path, "-an",
		"-vf", fmt.Sprintf("scale=%d:%d,format=gray", width, height),
		"-f", "rawvideo", "pipe:1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return MotionAnalysis{}, err
	}
	if err := cmd.Start(); err != nil {
		return MotionAnalysis{}, err
	}
	frameBuf := make([]byte, width*height)
	cropW := head[2] - head[0]
	cropH := head[3] - head[1]
	var prev []byte
	var changes []float64
	frames := 0
	for {
		n, err := io.ReadFull(stdout, frameBuf)
		if err == io.EOF {
			break
		}
		if err == io.ErrUnexpectedEOF && n == 0 {
			break
		}
		if err != nil && err != io.ErrUnexpectedEOF {
			_ = cmd.Wait()
			return MotionAnalysis{}, err
		}
		if n < len(frameBuf) {
			break
		}
		curr := make([]byte, cropW*cropH)
		for y := 0; y < cropH; y++ {
			off := (head[1]+y)*width + head[0]
			copy(curr[y*cropW:(y+1)*cropW], frameBuf[off:off+cropW])
		}
		frames++
		if prev != nil {
			var sum float64
			for i := range curr {
				sum += float64(absDiffU8(prev[i], curr[i]))
			}
			changes = append(changes, sum/float64(len(curr)))
		}
		prev = curr
	}
	if err := cmd.Wait(); err != nil {
		return MotionAnalysis{}, errors.New("FFmpeg did not decode the complete motion preview")
	}
	return AnalyzeMotionFrames(changes, frames), nil
}

// CharacterBounds finds the bounding box of pixels differing from the top-left corner by > 8 in any RGB channel.
func CharacterBounds(img *image.NRGBA) *[4]int {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return nil
	}
	bgR, bgG, bgB := img.Pix[0], img.Pix[1], img.Pix[2]
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := y*img.Stride + x*4
			dr := absDiffU8(img.Pix[off], bgR)
			dg := absDiffU8(img.Pix[off+1], bgG)
			db := absDiffU8(img.Pix[off+2], bgB)
			lum := rgbToGray(dr, dg, db)
			if lum > 8 {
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
	if maxX < 0 {
		return nil
	}
	res := [4]int{minX, minY, maxX + 1, maxY + 1}
	return &res
}

// EvaluateScenePair validates waist-up and full-body scene captures and motion responsiveness.
func EvaluateScenePair(portrait, full, portraitMotion, fullMotion, returned *image.NRGBA) (map[string]any, bool, error) {
	halfDiff, err := SummarizeDifference(portrait, portraitMotion)
	if err != nil {
		return nil, false, err
	}
	fullDiff, err := SummarizeDifference(full, fullMotion)
	if err != nil {
		return nil, false, err
	}
	resetDiff, err := SummarizeDifference(portrait, returned)
	if err != nil {
		return nil, false, err
	}
	halfBounds := CharacterBounds(portrait)
	fullBounds := CharacterBounds(full)
	if halfBounds == nil || fullBounds == nil || portrait.Bounds().Dx() != 1280 || portrait.Bounds().Dy() != 720 ||
		full.Bounds().Dx() != 1280 || full.Bounds().Dy() != 720 {
		return nil, false, errors.New("scene pair frames must be 1280x720 with visible character bounds")
	}
	height := portrait.Bounds().Dy()
	passed := halfBounds[1] > 4 && halfBounds[3] == height &&
		fullBounds[1] > 4 && fullBounds[1] < fullBounds[3] && fullBounds[3] < height-8 &&
		halfDiff.ChangedPixels > 100 && fullDiff.ChangedPixels > 100 && resetDiff.ChangedPixels == 0
	status := "scene_check_failed"
	if passed {
		status = "passed"
	}
	return map[string]any{
		"status":                    status,
		"waist_up_bounds":           []int{halfBounds[0], halfBounds[1], halfBounds[2], halfBounds[3]},
		"full_body_bounds":          []int{fullBounds[0], fullBounds[1], fullBounds[2], fullBounds[3]},
		"changed_pixels_waist_up":   halfDiff.ChangedPixels,
		"changed_pixels_full_body":  fullDiff.ChangedPixels,
		"reset_changed_pixels":      resetDiff.ChangedPixels,
	}, passed, nil
}

// EvaluateFastMotion builds the fast-motion validation report and pass flag.
func EvaluateFastMotion(
	video map[string]any,
	sender map[string]any,
	daily bool,
	decoded MotionAnalysis,
	obsSkipped map[string]int,
	preview string,
	framing map[string]any,
	scenes map[string]any,
) (map[string]any, bool) {
	num, _ := asStrictInt(video["fpsNumerator"])
	den, _ := asStrictInt(video["fpsDenominator"])
	skippedSum := obsSkipped["renderSkippedFrames"] + obsSkipped["outputSkippedFrames"]
	scenesOK := scenes == nil
	if scenes != nil {
		st, _ := asString(scenes["status"])
		scenesOK = st == "passed"
	}
	passed := den > 0 && num == 60*den &&
		float64(decoded.DecodedFrames) >= 7.5*float64(FastMotionFPS) &&
		decoded.FramesWithHeadMotion >= 100 &&
		decoded.LongestHeadHoldFrames <= 6 &&
		skippedSum == 0 && scenesOK
	status := "motion_checks_failed"
	if passed {
		status = "passed"
	}
	seq := "stress"
	if daily {
		seq = "daily"
	}
	report := map[string]any{
		"status":             status,
		"video":              video,
		"sender":             sender,
		"input_sequence":     seq,
		"decoded":            decoded,
		"obs_skipped_frames": obsSkipped,
		"preview":            preview,
	}
	if framing != nil {
		report["half_body_framing"] = framing
	}
	if scenes != nil {
		report["scene_check"] = scenes
	}
	return report, passed
}
