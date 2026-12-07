package pet

import (
	"dezirobroso/internal/inochi"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"
)

// Connect before stepping. Explicit OSC inputs override camera channels independently.
func (m *Mixer) Connect(osc, camera int) error {
	if m.Live != nil || m.Camera != nil {
		return errors.New("tracking is already connected")
	}
	if osc != 0 && osc == camera {
		return errors.New("use separate UDP ports for -osc and -osf")
	}
	var err error
	if camera != 0 {
		m.Camera, err = listen(m.model, camera, true)
		if err != nil {
			return fmt.Errorf("OpenSeeFace: %w", err)
		}
	}
	if osc != 0 {
		m.Live, err = Listen(m.model, osc)
		if err != nil {
			m.Disconnect()
			return fmt.Errorf("OSC: %w", err)
		}
	}
	return nil
}
func (m *Mixer) Disconnect() {
	if m.Live != nil {
		m.Live.Close()
		m.Live = nil
	}
	if m.Camera != nil {
		m.Camera.Close()
		m.Camera = nil
	}
}

// OpenSeeFace facetracker.py packs unaligned little-endian records. Only
// consume face 0. Another person entering the frame must not take control.
const faceSize = 73 + 68*3*4 + 70*3*4 + 14*4

func (r *Receiver) ingestFace(b []byte, now time.Time) {
	if len(b)%faceSize != 0 {
		return
	}
	for ; len(b) > 0; b = b[faceSize:] {
		if binary.LittleEndian.Uint32(b[8:]) != 0 || b[28] != 1 {
			continue
		}
		f := func(i int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(b[i:]))) }
		right, left, mouth := f(20), f(24), f(faceSize-8)
		if !(right >= 0 && right <= 1 && left >= 0 && left <= 1 && math.Abs(mouth) <= 10) {
			return
		}
		// Same OpenCV -> Session basis as pilot/development/peach/openseeface_calibration.py.
		a, c, d, e := f(33), f(37), f(41), -f(45)
		k := math.Sqrt(.5)
		angles := headAngles(k*(c-a), k*(e+d), k*(e-d), -k*(a+c))
		if angles == nil {
			return
		}
		m := float32(max(0, min(1, mouth)))
		weights := map[string]float32{
			"eyeBlinkRight": float32(1 - right), "eyeBlinkLeft": float32(1 - left), "jawOpen": m,
			"ftEyeBlinkRight": float32(1 - right), "ftEyeBlinkLeft": float32(1 - left), "ftMouthOpen": m,
		}
		r.applySample(inochi.Sample{Angles: angles, Weights: weights}, now)
		return
	}
}
