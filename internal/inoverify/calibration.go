package inoverify

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
)

// CalibrationAxes lists the Euler angle order produced by MeasureNeutral.
var CalibrationAxes = [3]string{"roll", "pitch", "yaw"}

// QuaternionColumns lists the OpenSeeFace CSV quaternion column names.
var QuaternionColumns = [4]string{"RotationQuat.X", "RotationQuat.Y", "RotationQuat.Z", "RotationQuat.W"}

// MeasureNeutral reads an OpenSeeFace CSV and estimates rest angles (roll, pitch, yaw)
// in degrees in Inochi Session's coordinate system.
func MeasureNeutral(path string, samples int, fromFrame *int) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return MeasureNeutralBytes(raw, samples, fromFrame)
}

// MeasureNeutralBytes parses raw OpenSeeFace CSV bytes (UTF-8 with optional BOM).
func MeasureNeutralBytes(raw []byte, samples int, fromFrame *int) (map[string]any, error) {
	if samples == 0 {
		samples = 30
	}
	if samples < 12 {
		return nil, errors.New("The calibration needs at least twelve requested samples")
	}
	// Strip UTF-8 BOM (utf-8-sig).
	text := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	r := csv.NewReader(bytes.NewReader(text))
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil && err != io.EOF {
		return nil, err
	}
	colIdx := make(map[string]int, len(header))
	for i, name := range header {
		colIdx[name] = i
	}
	required := []string{"FaceID", "Success3D", QuaternionColumns[0], QuaternionColumns[1], QuaternionColumns[2], QuaternionColumns[3]}
	for _, col := range required {
		if _, ok := colIdx[col]; !ok {
			return nil, errors.New("The CSV is missing OpenSeeFace frame or quaternion columns")
		}
	}
	frameCol, hasFrame := colIdx["Frame"]
	if fromFrame != nil && !hasFrame {
		return nil, errors.New("Selecting a starting frame requires the OpenSeeFace Frame column")
	}

	field := func(row []string, name string) string {
		i, ok := colIdx[name]
		if !ok || i >= len(row) {
			return ""
		}
		return row[i]
	}

	rootHalf := math.Sqrt(0.5)
	var angles [][3]float64
	var frameNumbers []int
	faceID := ""
	hasFaceID := false
	for index := 0; ; index++ {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if strings.ToLower(field(row, "Success3D")) != "true" {
			continue
		}
		frame := index
		if hasFrame {
			val := ""
			if frameCol < len(row) {
				val = row[frameCol]
			}
			f, err := strconv.Atoi(strings.TrimSpace(val))
			if err != nil {
				return nil, err
			}
			frame = f
		}
		if fromFrame != nil && frame < *fromFrame {
			continue
		}
		curFace := field(row, "FaceID")
		if !hasFaceID {
			faceID = curFace
			hasFaceID = true
		} else if faceID != curFace {
			return nil, errors.New("The calibration must contain a single tracked face")
		}
		var q [4]float64
		for i, col := range QuaternionColumns {
			v, err := strconv.ParseFloat(strings.TrimSpace(field(row, col)), 64)
			if err != nil {
				return nil, err
			}
			q[i] = v
		}
		norm := math.Sqrt(q[0]*q[0] + q[1]*q[1] + q[2]*q[2] + q[3]*q[3])
		if !isFinite(norm) || norm == 0 {
			continue
		}
		qx, qy, qz, qw := q[0]/norm, q[1]/norm, q[2]/norm, -q[3]/norm
		// facetrack-d 0.8 rotates the OpenCV quaternion and permutes the components.
		w, x := -rootHalf*(qx+qy), rootHalf*(qy-qx)
		y, z := rootHalf*(qw+qz), rootHalf*(qw-qz)
		roll := math.Atan2(2*(w*x+y*z), 1-2*(x*x+y*y))
		pitch := math.Asin(max(-1, min(1, 2*(w*y-z*x))))
		yaw := math.Atan2(2*(w*z+x*y), 1-2*(y*y+z*z))
		angles = append(angles, [3]float64{roll, pitch, yaw})
		frameNumbers = append(frameNumbers, frame)
		if len(angles) >= samples {
			break
		}
	}
	if len(angles) < 12 {
		return nil, errors.New("The calibration needs at least twelve frames with a tracked face")
	}

	var center [3]float64
	maxDrift := make(map[string]float64, 3)
	for axis, name := range CalibrationAxes {
		var sinSum, cosSum float64
		for _, a := range angles {
			sinSum += math.Sin(a[axis])
			cosSum += math.Cos(a[axis])
		}
		mid := math.Atan2(sinSum, cosSum) * (180 / math.Pi)
		center[axis] = mid
		drift := 0.0
		for _, a := range angles {
			deg := a[axis] * (180 / math.Pi)
			diff := math.Abs(math.Remainder(deg-mid, 360))
			if diff > drift {
				drift = diff
			}
		}
		maxDrift[name] = math.Round(drift*1000) / 1000
	}

	sum := sha256.Sum256(raw)
	return map[string]any{
		"source_sha256":                  hex.EncodeToString(sum[:]),
		"first_frame":                    frameNumbers[0],
		"last_frame":                     frameNumbers[len(frameNumbers)-1],
		"samples":                        len(angles),
		"neutral_degrees_roll_pitch_yaw": center,
		"max_deviation_degrees":          maxDrift,
	}, nil
}

// RecenterRig returns a deep-copied rig with Head bone rotation input ranges
// recentered around the measured neutral (roll, pitch, yaw) angles.
func RecenterRig(rig map[string]any, neutral [3]float64) (map[string]any, []map[string]any, error) {
	result := cloneAny(rig).(map[string]any)
	head := map[string]float64{
		"bone_roll":  neutral[0],
		"bone_pitch": neutral[1],
		"bone_yaw":   neutral[2],
	}
	params, ok := result["parameters"].([]any)
	if !ok {
		return nil, nil, errors.New("The rig has no Head angle bindings to calibrate")
	}
	var changes []map[string]any
	for _, pRaw := range params {
		param, ok := pRaw.(map[string]any)
		if !ok {
			continue
		}
		tracking, ok := param["tracking"].(map[string]any)
		if !ok || tracking["source"] != "Head" {
			continue
		}
		kind, _ := tracking["kind"].(string)
		target, exists := head[kind]
		if !exists {
			continue
		}
		beforePair, ok := asFloatPair(tracking["input_range"])
		if !ok {
			return nil, nil, errors.New("A head parameter has an invalid tracking range")
		}
		width := beforePair[1] - beforePair[0]
		keys := []float64{-1, 0, 1}
		if kRaw, ok := param["keys"]; ok && kRaw != nil {
			parsed, ok := asFloat64Slice(kRaw)
			if !ok {
				return nil, nil, errors.New("A head parameter has an invalid default or key range")
			}
			if len(parsed) > 0 {
				keys = parsed
			}
		}
		def := 0.0
		if dRaw, exists := param["default"]; exists && dRaw != nil {
			d, ok := asFloat64(dRaw)
			if !ok {
				return nil, nil, errors.New("A head parameter has an invalid default or key range")
			}
			def = d
		}
		if len(keys) < 2 || !(keys[0] <= def && def <= keys[len(keys)-1]) || !(keys[len(keys)-1] > keys[0]) {
			return nil, nil, errors.New("A head parameter has an invalid default or key range")
		}
		if !isFinite(width) || width <= 0 {
			return nil, nil, errors.New("A head parameter has an invalid tracking range")
		}
		ratio := (def - keys[0]) / (keys[len(keys)-1] - keys[0])
		if inv, _ := tracking["inverse"].(bool); inv {
			ratio = 1 - ratio
		}
		lower := target - width*ratio
		after := []any{lower, lower + width}
		prev := []any{beforePair[0], beforePair[1]}
		tracking["input_range"] = after
		changes = append(changes, map[string]any{
			"parameter":            param["name"],
			"kind":                 kind,
			"previous_input_range": prev,
			"input_range":          after,
		})
	}
	if len(changes) == 0 {
		return nil, nil, errors.New("The rig has no Head angle bindings to calibrate")
	}
	return result, changes, nil
}
