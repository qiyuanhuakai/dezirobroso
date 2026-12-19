package pilotcheck

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
)

// ParsePackets decodes length-prefixed big-endian UDP datagrams (1..65507 bytes each).
func ParsePackets(data []byte) ([][]byte, error) {
	offset := 0
	var packets [][]byte
	for offset < len(data) {
		if len(data)-offset < 4 {
			return nil, errors.New("Incomplete packet size")
		}
		length := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		offset += 4
		if length == 0 || length > 65507 || offset+length > len(data) {
			return nil, errors.New("Invalid UDP packet data")
		}
		pkt := make([]byte, length)
		copy(pkt, data[offset:offset+length])
		packets = append(packets, pkt)
		offset += length
	}
	if len(packets) == 0 {
		return nil, errors.New("Empty tracker packet file")
	}
	return packets, nil
}

// ReadPackets reads and parses length-prefixed tracker datagrams from path.
func ReadPackets(path string) ([][]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParsePackets(data)
}

// MotionDifferenceFromSamples computes the peak count of pixels whose grayscale intensity differs
// from the neutral first frame by >= 25.
func MotionDifferenceFromSamples(samples []byte, w, h int) (int, error) {
	size := w * h
	if size <= 0 || len(samples) < 3*size || len(samples)%size != 0 {
		return 0, errors.New("Too few decoded frames to verify motion")
	}
	neutral := samples[:size]
	peak := 0
	for offset := size; offset < len(samples); offset += size {
		changed := 0
		frame := samples[offset : offset+size]
		for i := 0; i < size; i++ {
			if absDiffU8(neutral[i], frame[i]) >= 25 {
				changed++
			}
		}
		if changed > peak {
			peak = changed
		}
	}
	return peak, nil
}

// MotionDifference decodes 5 fps grayscale face crops with ffmpeg and returns MotionDifferenceFromSamples.
func MotionDifference(ffmpegPath, videoPath string, width int) (int, error) {
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	w, h := 160, 160
	x, y := width/2-w/2, 245
	cmd := exec.Command(ffmpegPath, "-v", "error", "-xerror", "-nostdin", "-i", videoPath,
		"-vf", fmt.Sprintf("fps=5,crop=%d:%d:%d:%d", w, h, x, y),
		"-f", "rawvideo", "-pix_fmt", "gray", "-")
	samples, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	return MotionDifferenceFromSamples(samples, w, h)
}

// InspectCapture remuxes raw capture to faststart MP4 and returns ffprobe JSON output.
func InspectCapture(ffmpegPath, ffprobePath, rawPath, previewPath string) (map[string]any, error) {
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	if ffprobePath == "" {
		ffprobePath = "ffprobe"
	}
	remux := exec.Command(ffmpegPath, "-v", "error", "-xerror", "-nostdin", "-n", "-i", rawPath,
		"-map", "0:v:0", "-c:v", "copy", "-movflags", "+faststart", previewPath)
	if out, err := remux.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg remux failed: %w: %s", err, out)
	}
	probeCmd := exec.Command(ffprobePath, "-v", "error", "-count_frames", "-show_entries",
		"stream=codec_type,codec_name,width,height,r_frame_rate,nb_read_frames:format=duration",
		"-of", "json", rawPath)
	out, err := probeCmd.Output()
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(out, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// EvaluateStream builds the loopback RTMP validation report and pass flag.
func EvaluateStream(
	version string,
	alphaRange [2]uint8,
	stats map[string]any,
	receiverExit int,
	packetCount, decodedMotion int,
	packetsPath, capturePath, previewPath string,
	probe map[string]any,
) (map[string]any, bool, error) {
	streams, ok := asSliceOfMaps(probe["streams"])
	if !ok {
		return nil, false, errors.New("ffprobe output missing streams")
	}
	var video map[string]any
	for _, s := range streams {
		if ct, _ := asString(s["codec_type"]); ct == "video" {
			video = s
			break
		}
	}
	if video == nil {
		return nil, false, errors.New("ffprobe output missing video stream")
	}
	codec, _ := asString(video["codec_name"])
	nbFrames := 0
	switch v := video["nb_read_frames"].(type) {
	case string:
		_, _ = fmt.Sscanf(v, "%d", &nbFrames)
	default:
		n, _ := asStrictInt(v)
		nbFrames = n
	}
	format, _ := asMap(probe["format"])
	duration := 0.0
	switch v := format["duration"].(type) {
	case string:
		_, _ = fmt.Sscanf(v, "%f", &duration)
	default:
		d, _ := asFloat64(v)
		duration = d
	}
	passed := codec == "h264" && nbFrames >= 200 && duration >= 7 && decodedMotion >= 500
	pktRec, err := fileRecord(packetsPath)
	if err != nil {
		return nil, false, err
	}
	capRec, err := fileRecord(capturePath)
	if err != nil {
		return nil, false, err
	}
	prevRec, err := fileRecord(previewPath)
	if err != nil {
		return nil, false, err
	}
	status := "capture_failed"
	if passed {
		status = "verified"
	}
	return map[string]any{
		"status":                       status,
		"obs":                          version,
		"transport":                    "RTMP loopback",
		"spout_source_alpha_range":     []int{int(alphaRange[0]), int(alphaRange[1])},
		"output_bytes":                 stats["outputBytes"],
		"obs_skipped_frames":           stats["outputSkippedFrames"],
		"receiver_exit":                receiverExit,
		"tracker_packets":              packetCount,
		"decoded_face_changes_at_peak": decodedMotion,
		"packets":                      pktRec,
		"received_stream":              capRec,
		"preview":                      prevRec,
		"readback":                     probe,
	}, passed, nil
}
