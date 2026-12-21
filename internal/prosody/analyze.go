// Package prosody implements pure-Go acoustic prosody extraction and
// prosody-to-performance choreography for Inochi2D avatars without external
// dependencies or ML weights.
package prosody

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/cmplx"
	"os"
	"sort"
)

const (
	defaultHopMS    = 20.0
	defaultWindowMS = 40.0
	defaultMinF0Hz  = 75.0
	defaultMaxF0Hz  = 500.0
	defaultMinBPM   = 60.0
	defaultMaxBPM   = 180.0

	yinAbsoluteThreshold = 0.15
)

// AnalyzeOptions configures acoustic prosody feature extraction.
type AnalyzeOptions struct {
	HopMS    float64 // Frame hop in milliseconds (default 20ms -> 50 Hz)
	WindowMS float64 // Analysis window in milliseconds (default 40ms)
	MinF0Hz  float64 // Minimum detectable F0 in Hz (default 75 Hz)
	MaxF0Hz  float64 // Maximum detectable F0 in Hz (default 500 Hz)
	MinBPM   float64 // Minimum tempo in BPM (default 60 BPM)
	MaxBPM   float64 // Maximum tempo in BPM (default 180 BPM)
}

func (o AnalyzeOptions) normalized() AnalyzeOptions {
	if o.HopMS <= 0 {
		o.HopMS = defaultHopMS
	}
	if o.WindowMS <= 0 {
		o.WindowMS = defaultWindowMS
	}
	if o.MinF0Hz <= 0 {
		o.MinF0Hz = defaultMinF0Hz
	}
	if o.MaxF0Hz <= 0 {
		o.MaxF0Hz = defaultMaxF0Hz
	}
	if o.MaxF0Hz <= o.MinF0Hz {
		o.MaxF0Hz = o.MinF0Hz * 4
	}
	if o.MinBPM <= 0 {
		o.MinBPM = defaultMinBPM
	}
	if o.MaxBPM <= 0 {
		o.MaxBPM = defaultMaxBPM
	}
	if o.MaxBPM <= o.MinBPM {
		o.MaxBPM = o.MinBPM * 2
	}
	return o
}

// ProsodyFrame holds acoustic features extracted at a single analysis frame.
type ProsodyFrame struct {
	TimeSec            float64 `json:"time_sec"`
	RMS                float64 `json:"rms"`
	F0Hz               float64 `json:"f0_hz"`
	VoicedConf         float64 `json:"voiced_conf"`
	PitchSemitoneRel   float64 `json:"pitch_semitone_rel"`
	SpectralCentroidHz float64 `json:"spectral_centroid_hz"`
	OnsetStrength      float64 `json:"onset_strength"`
	IsStressPeak       bool    `json:"is_stress_peak"`
	IsSpeaking         bool    `json:"is_speaking"`
	IsBreathPause      bool    `json:"is_breath_pause"`
	BeatPhase          float64 `json:"beat_phase"`
	IsBeat             bool    `json:"is_beat"`
}

// ProsodyTrack is the complete prosodic analysis of an audio clip.
type ProsodyTrack struct {
	SampleRate      int            `json:"sample_rate"`
	DurationSec     float64        `json:"duration_sec"`
	HopSec          float64        `json:"hop_sec"`
	MedianF0Hz      float64        `json:"median_f0_hz"`
	PeakRMS         float64        `json:"peak_rms"`
	NoiseFloorRMS   float64        `json:"noise_floor_rms"`
	EstimatedBPM    float64        `json:"estimated_bpm"`
	MusicConfidence float64        `json:"music_confidence"`
	BeatPhaseOffset float64        `json:"beat_phase_offset"`
	Frames          []ProsodyFrame `json:"frames"`
}

// ReadWAVFile reads a RIFF/WAVE file from disk and downmixes to mono float32 in [-1, 1].
func ReadWAVFile(path string) ([]float32, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, fmt.Errorf("prosody: open wav %q: %w", path, err)
	}
	defer f.Close()
	return ReadWAV(f)
}

// ReadWAV parses a standard RIFF/WAVE stream supporting PCM 16-bit (audioFormat=1)
// and IEEE float 32-bit (audioFormat=3), downmixing multi-channel audio to mono [-1, 1].
func ReadWAV(r io.Reader) ([]float32, int, error) {
	if r == nil {
		return nil, 0, errors.New("prosody: nil reader")
	}

	var riffHdr [12]byte
	if _, err := io.ReadFull(r, riffHdr[:]); err != nil {
		return nil, 0, fmt.Errorf("prosody: read RIFF header: %w", err)
	}
	if string(riffHdr[0:4]) != "RIFF" || string(riffHdr[8:12]) != "WAVE" {
		return nil, 0, errors.New("prosody: not a RIFF/WAVE stream")
	}

	var (
		hasFmt        bool
		hasData       bool
		audioFormat   uint16
		numChannels   uint16
		sampleRate    uint32
		bitsPerSample uint16
		rawData       []byte
	)

	var chunkHdr [8]byte
	for {
		_, err := io.ReadFull(r, chunkHdr[:])
		if err == io.EOF {
			break
		}
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) && hasFmt && hasData {
				break
			}
			return nil, 0, fmt.Errorf("prosody: read chunk header: %w", err)
		}

		chunkID := string(chunkHdr[0:4])
		chunkSize := binary.LittleEndian.Uint32(chunkHdr[4:8])

		switch chunkID {
		case "fmt ":
			if chunkSize < 16 {
				return nil, 0, fmt.Errorf("prosody: invalid fmt chunk size %d", chunkSize)
			}
			fmtBuf := make([]byte, chunkSize)
			if _, err := io.ReadFull(r, fmtBuf); err != nil {
				return nil, 0, fmt.Errorf("prosody: read fmt chunk: %w", err)
			}
			audioFormat = binary.LittleEndian.Uint16(fmtBuf[0:2])
			numChannels = binary.LittleEndian.Uint16(fmtBuf[2:4])
			sampleRate = binary.LittleEndian.Uint32(fmtBuf[4:8])
			bitsPerSample = binary.LittleEndian.Uint16(fmtBuf[14:16])

			// Support WAVE_FORMAT_EXTENSIBLE (0xFFFE) by inspecting SubFormat GUID tag.
			if audioFormat == 0xFFFE && len(fmtBuf) >= 40 {
				audioFormat = binary.LittleEndian.Uint16(fmtBuf[24:26])
			}
			hasFmt = true

		case "data":
			rawData = make([]byte, chunkSize)
			if _, err := io.ReadFull(r, rawData); err != nil {
				return nil, 0, fmt.Errorf("prosody: read data chunk: %w", err)
			}
			hasData = true

		default:
			if chunkSize > 0 {
				if _, err := io.CopyN(io.Discard, r, int64(chunkSize)); err != nil {
					return nil, 0, fmt.Errorf("prosody: skip chunk %q: %w", chunkID, err)
				}
			}
		}

		// RIFF chunks are word-aligned (padded by 1 byte if chunkSize is odd).
		if chunkSize%2 == 1 {
			var pad [1]byte
			if _, err := io.ReadFull(r, pad[:]); err != nil && err != io.EOF {
				return nil, 0, fmt.Errorf("prosody: read chunk pad: %w", err)
			}
		}

		if hasFmt && hasData {
			break
		}
	}

	if !hasFmt {
		return nil, 0, errors.New("prosody: missing fmt chunk")
	}
	if !hasData {
		return nil, 0, errors.New("prosody: missing data chunk")
	}
	if numChannels == 0 || sampleRate == 0 {
		return nil, 0, fmt.Errorf("prosody: invalid channels=%d sampleRate=%d", numChannels, sampleRate)
	}

	bytesPerSample := int(bitsPerSample / 8)
	frameStride := bytesPerSample * int(numChannels)
	if bytesPerSample == 0 || frameStride == 0 {
		return nil, 0, fmt.Errorf("prosody: invalid bitsPerSample=%d", bitsPerSample)
	}

	numFrames := len(rawData) / frameStride
	samples := make([]float32, numFrames)
	invCh := 1.0 / float64(numChannels)

	switch {
	case audioFormat == 1 && bitsPerSample == 16:
		for i := 0; i < numFrames; i++ {
			base := i * frameStride
			var sum float64
			for c := 0; c < int(numChannels); c++ {
				v := int16(binary.LittleEndian.Uint16(rawData[base+c*2 : base+c*2+2]))
				sum += float64(v) / 32768.0
			}
			samples[i] = float32(clamp(sum*invCh, -1.0, 1.0))
		}
	case audioFormat == 3 && bitsPerSample == 32:
		for i := 0; i < numFrames; i++ {
			base := i * frameStride
			var sum float64
			for c := 0; c < int(numChannels); c++ {
				u := binary.LittleEndian.Uint32(rawData[base+c*4 : base+c*4+4])
				f := float64(math.Float32frombits(u))
				if math.IsNaN(f) || math.IsInf(f, 0) {
					f = 0
				}
				sum += f
			}
			samples[i] = float32(clamp(sum*invCh, -1.0, 1.0))
		}
	case audioFormat == 1 && bitsPerSample == 8:
		for i := 0; i < numFrames; i++ {
			base := i * frameStride
			var sum float64
			for c := 0; c < int(numChannels); c++ {
				sum += (float64(rawData[base+c]) - 128.0) / 128.0
			}
			samples[i] = float32(clamp(sum*invCh, -1.0, 1.0))
		}
	case audioFormat == 1 && bitsPerSample == 24:
		for i := 0; i < numFrames; i++ {
			base := i * frameStride
			var sum float64
			for c := 0; c < int(numChannels); c++ {
				o := base + c*3
				v := int32(rawData[o]) | int32(rawData[o+1])<<8 | int32(rawData[o+2])<<16
				if v&0x800000 != 0 {
					v |= ^0xFFFFFF
				}
				sum += float64(v) / 8388608.0
			}
			samples[i] = float32(clamp(sum*invCh, -1.0, 1.0))
		}
	case audioFormat == 1 && bitsPerSample == 32:
		for i := 0; i < numFrames; i++ {
			base := i * frameStride
			var sum float64
			for c := 0; c < int(numChannels); c++ {
				v := int32(binary.LittleEndian.Uint32(rawData[base+c*4 : base+c*4+4]))
				sum += float64(v) / 2147483648.0
			}
			samples[i] = float32(clamp(sum*invCh, -1.0, 1.0))
		}
	default:
		return nil, 0, fmt.Errorf("prosody: unsupported WAV format=%d bits=%d", audioFormat, bitsPerSample)
	}

	return samples, int(sampleRate), nil
}

// WriteWAV16 writes mono PCM 16-bit RIFF/WAVE audio to w.
func WriteWAV16(w io.Writer, samples []float32, sampleRate int) error {
	if w == nil {
		return errors.New("prosody: nil writer")
	}
	if sampleRate <= 0 {
		return fmt.Errorf("prosody: invalid sample rate %d", sampleRate)
	}
	dataBytes64 := uint64(len(samples)) * 2
	if dataBytes64 > math.MaxUint32-36 {
		return errors.New("prosody: WAV payload exceeds RIFF size limit")
	}
	dataSize := uint32(dataBytes64)
	riffSize := 36 + dataSize

	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], riffSize)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)                    // PCM fmt chunk size
	binary.LittleEndian.PutUint16(hdr[20:22], 1)                     // audioFormat = PCM
	binary.LittleEndian.PutUint16(hdr[22:24], 1)                     // mono
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sampleRate))    // sampleRate
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sampleRate)*2)  // byteRate
	binary.LittleEndian.PutUint16(hdr[32:34], 2)                     // blockAlign
	binary.LittleEndian.PutUint16(hdr[34:36], 16)                    // bitsPerSample
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataSize)

	if _, err := w.Write(hdr[:]); err != nil {
		return fmt.Errorf("prosody: write WAV header: %w", err)
	}

	buf := make([]byte, len(samples)*2)
	for i, s := range samples {
		f := float64(s)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			f = 0
		}
		scaled := math.Round(clamp(f, -1.0, 1.0) * 32768.0)
		if scaled > 32767 {
			scaled = 32767
		} else if scaled < -32768 {
			scaled = -32768
		}
		binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(int16(scaled)))
	}
	if _, err := w.Write(buf); err != nil {
		return fmt.Errorf("prosody: write WAV data: %w", err)
	}
	return nil
}

// EstimatePitchYIN estimates fundamental frequency (F0) and voicing confidence
// using the YIN algorithm (difference function, cumulative mean normalized
// difference, absolute threshold 0.15, and parabolic interpolation).
func EstimatePitchYIN(frame []float32, sampleRate int, minHz, maxHz float64) (f0Hz float64, confidence float64) {
	if len(frame) < 8 || sampleRate <= 0 {
		return 0, 0
	}
	if minHz <= 0 {
		minHz = defaultMinF0Hz
	}
	if maxHz <= 0 {
		maxHz = defaultMaxF0Hz
	}
	if maxHz <= minHz {
		return 0, 0
	}

	// Gate near-silent frames to prevent numerical noise from producing spurious F0.
	if computeRMS(frame) < 1e-4 {
		return 0, 0
	}

	halfLen := len(frame) / 2
	tauMin := int(math.Floor(float64(sampleRate) / maxHz))
	if tauMin < 2 {
		tauMin = 2
	}
	tauMax := int(math.Ceil(float64(sampleRate) / minHz))
	if tauMax >= halfLen {
		tauMax = halfLen - 1
	}
	if tauMin >= tauMax {
		return 0, 0
	}

	// Steps 1-3: Difference function and Cumulative Mean Normalized Difference (CMND).
	cmnd := make([]float64, tauMax+1)
	cmnd[0] = 1.0
	var runningSum float64

	for tau := 1; tau <= tauMax; tau++ {
		var diffSum float64
		for j := 0; j < halfLen; j++ {
			a := float64(frame[j])
			b := float64(frame[j+tau])
			if math.IsNaN(a) || math.IsInf(a, 0) {
				a = 0
			}
			if math.IsNaN(b) || math.IsInf(b, 0) {
				b = 0
			}
			d := a - b
			diffSum += d * d
		}
		runningSum += diffSum
		if runningSum > 0 {
			cmnd[tau] = diffSum * float64(tau) / runningSum
		} else {
			cmnd[tau] = 1.0
		}
	}

	// Step 4: Absolute threshold (0.15) selecting the first local minimum below threshold.
	tauEstimate := -1
	for tau := tauMin; tau <= tauMax; tau++ {
		if cmnd[tau] < yinAbsoluteThreshold {
			for tau+1 <= tauMax && cmnd[tau+1] < cmnd[tau] {
				tau++
			}
			tauEstimate = tau
			break
		}
	}

	// Fallback: if no dip crossed 0.15, check global minimum for weak periodicity.
	if tauEstimate < 0 {
		bestTau := tauMin
		bestVal := cmnd[tauMin]
		for tau := tauMin + 1; tau <= tauMax; tau++ {
			if cmnd[tau] < bestVal {
				bestVal = cmnd[tau]
				bestTau = tau
			}
		}
		if bestVal >= 0.45 {
			return 0, 0
		}
		tauEstimate = bestTau
	}

	// Step 5: Parabolic interpolation around tauEstimate.
	betterTau := float64(tauEstimate)
	bestCMND := cmnd[tauEstimate]
	if tauEstimate > 1 && tauEstimate < tauMax {
		s0 := cmnd[tauEstimate-1]
		s1 := cmnd[tauEstimate]
		s2 := cmnd[tauEstimate+1]
		denom := s0 - 2*s1 + s2
		if denom > 1e-12 {
			shift := clamp((s0-s2)/(2*denom), -0.5, 0.5)
			betterTau += shift
			interpVal := s1 - 0.25*(s2-s0)*shift
			if interpVal >= 0 && interpVal < bestCMND {
				bestCMND = interpVal
			}
		}
	}

	if betterTau <= 0 {
		return 0, 0
	}
	f0 := float64(sampleRate) / betterTau
	if f0 < minHz*0.95 || f0 > maxHz*1.05 {
		return 0, 0
	}
	conf := clamp(1.0-bestCMND, 0.0, 1.0)
	return f0, conf
}

// AnalyzePCM extracts frame-by-frame acoustic prosody features and estimates
// tempo (BPM) and beat alignment from mono float32 PCM samples.
func AnalyzePCM(samples []float32, sampleRate int, opts AnalyzeOptions) (*ProsodyTrack, error) {
	if sampleRate <= 0 {
		return nil, fmt.Errorf("prosody: invalid sample rate %d", sampleRate)
	}
	opts = opts.normalized()
	hopSec := opts.HopMS / 1000.0
	hopSamples := int(math.Round(float64(sampleRate) * hopSec))
	if hopSamples < 1 {
		hopSamples = 1
	}
	hopSec = float64(hopSamples) / float64(sampleRate)

	winSamples := int(math.Round(float64(sampleRate) * (opts.WindowMS / 1000.0)))
	minYinWin := int(math.Ceil(2.2 * float64(sampleRate) / opts.MinF0Hz))
	if winSamples < minYinWin {
		winSamples = minYinWin
	}
	if winSamples < 16 {
		winSamples = 16
	}

	track := &ProsodyTrack{
		SampleRate:  sampleRate,
		DurationSec: float64(len(samples)) / float64(sampleRate),
		HopSec:      hopSec,
	}
	if len(samples) == 0 {
		return track, nil
	}

	numFrames := 1
	if len(samples) > hopSamples {
		numFrames = (len(samples)-1)/hopSamples + 1
	}
	frames := make([]ProsodyFrame, numFrames)

	fftSize := nextPow2(winSamples)
	hann := makeHannWindow(winSamples)
	fftBuf := make([]complex128, fftSize)
	prevMag := make([]float64, fftSize/2+1)
	frameBuf := make([]float32, winSamples)

	var (
		peakRMS float64
		prevRMS float64
	)

	for i := 0; i < numFrames; i++ {
		center := i*hopSamples + hopSamples/2
		start := center - winSamples/2
		for j := 0; j < winSamples; j++ {
			idx := start + j
			if idx >= 0 && idx < len(samples) {
				v := samples[idx]
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					v = 0
				}
				frameBuf[j] = v
			} else {
				frameBuf[j] = 0
			}
		}

		rms := computeRMS(frameBuf)
		if rms > peakRMS {
			peakRMS = rms
		}

		f0, conf := EstimatePitchYIN(frameBuf, sampleRate, opts.MinF0Hz, opts.MaxF0Hz)
		centroid, flux := computeSpectralFeatures(frameBuf, sampleRate, hann, fftBuf, prevMag)

		// Combine log-spectral flux and positive RMS attack for crisp onset envelope.
		rmsAttack := math.Max(0, rms-prevRMS)
		onset := flux + rmsAttack*18.0
		prevRMS = rms

		frames[i] = ProsodyFrame{
			TimeSec:            float64(i) * hopSec,
			RMS:                rms,
			F0Hz:               f0,
			VoicedConf:         conf,
			SpectralCentroidHz: centroid,
			OnsetStrength:      onset,
		}
	}

	// Estimate adaptive noise floor (10th percentile of RMS) and speech threshold.
	rmsCopy := make([]float64, numFrames)
	for i := range frames {
		rmsCopy[i] = frames[i].RMS
	}
	sort.Float64s(rmsCopy)
	noiseFloor := rmsCopy[numFrames/10]
	speechThresh := math.Max(math.Max(noiseFloor*2.5, peakRMS*0.08), 0.004)

	// Mark speaking frames with brief 1-frame gap bridging so glottal dips don't split words.
	for i := range frames {
		frames[i].IsSpeaking = frames[i].RMS >= speechThresh
	}
	for i := 1; i < numFrames-1; i++ {
		if !frames[i].IsSpeaking && frames[i-1].IsSpeaking && frames[i+1].IsSpeaking {
			frames[i].IsSpeaking = true
		}
	}

	// Collect voiced F0 values and compute median speaker F0.
	voicedF0 := make([]float64, 0, numFrames)
	for i := range frames {
		if frames[i].IsSpeaking && frames[i].F0Hz > 0 && frames[i].VoicedConf >= 0.65 {
			voicedF0 = append(voicedF0, frames[i].F0Hz)
		} else if !frames[i].IsSpeaking {
			frames[i].F0Hz = 0
			frames[i].VoicedConf = 0
		}
	}
	medianF0 := 0.0
	if len(voicedF0) > 0 {
		sort.Float64s(voicedF0)
		mid := len(voicedF0) / 2
		if len(voicedF0)%2 == 0 {
			medianF0 = 0.5 * (voicedF0[mid-1] + voicedF0[mid])
		} else {
			medianF0 = voicedF0[mid]
		}
	}
	if medianF0 > 0 {
		for i := range frames {
			if frames[i].F0Hz > 0 && frames[i].VoicedConf >= 0.55 {
				frames[i].PitchSemitoneRel = 12.0 * math.Log2(frames[i].F0Hz/medianF0)
			}
		}
	}

	// Detect breath pauses: contiguous non-speaking gaps >= 180ms occurring after speech starts.
	minPauseFrames := int(math.Ceil(0.18 / hopSec))
	if minPauseFrames < 2 {
		minPauseFrames = 2
	}
	seenSpeech := false
	for i := 0; i < numFrames; {
		if frames[i].IsSpeaking {
			seenSpeech = true
			i++
			continue
		}
		j := i
		for j < numFrames && !frames[j].IsSpeaking {
			j++
		}
		gapLen := j - i
		if seenSpeech && gapLen >= minPauseFrames {
			for k := i; k < j; k++ {
				frames[k].IsBreathPause = true
			}
		}
		i = j
	}

	// Detect stress peaks via combined onset + normalized energy prominence with refractory period.
	detectStressPeaks(frames, peakRMS, hopSec)

	// Estimate musical BPM via onset-envelope autocorrelation over [MinBPM, MaxBPM].
	bpm, musicConf, phaseOffset := estimateBPMAndBeats(frames, hopSec, opts.MinBPM, opts.MaxBPM)

	track.MedianF0Hz = medianF0
	track.PeakRMS = peakRMS
	track.NoiseFloorRMS = noiseFloor
	track.EstimatedBPM = bpm
	track.MusicConfidence = musicConf
	track.BeatPhaseOffset = phaseOffset
	track.Frames = frames
	return track, nil
}

func detectStressPeaks(frames []ProsodyFrame, peakRMS, hopSec float64) {
	n := len(frames)
	if n == 0 || peakRMS <= 1e-6 {
		return
	}
	prominence := make([]float64, n)
	var sum, sumSq float64
	var count int
	var maxOnset float64
	for i := range frames {
		if frames[i].OnsetStrength > maxOnset {
			maxOnset = frames[i].OnsetStrength
		}
	}
	if maxOnset <= 1e-9 {
		maxOnset = 1.0
	}

	for i := range frames {
		if !frames[i].IsSpeaking {
			continue
		}
		onsetNorm := frames[i].OnsetStrength / maxOnset
		rmsNorm := frames[i].RMS / peakRMS
		pitchBoost := 0.0
		if frames[i].PitchSemitoneRel > 1.0 {
			pitchBoost = clamp((frames[i].PitchSemitoneRel-1.0)/8.0, 0, 0.35)
		}
		p := 0.60*onsetNorm + 0.30*rmsNorm + pitchBoost
		prominence[i] = p
		sum += p
		sumSq += p * p
		count++
	}
	if count == 0 {
		return
	}
	mean := sum / float64(count)
	variance := math.Max(0, sumSq/float64(count)-mean*mean)
	std := math.Sqrt(variance)
	thresh := math.Max(mean+0.75*std, 0.35)

	refractory := int(math.Round(0.18 / hopSec))
	if refractory < 2 {
		refractory = 2
	}
	lastPeak := -refractory

	for i := 0; i < n; i++ {
		if !frames[i].IsSpeaking || prominence[i] < thresh {
			continue
		}
		leftOK := i == 0 || prominence[i] >= prominence[i-1]
		rightOK := i == n-1 || prominence[i] >= prominence[i+1]
		if !leftOK || !rightOK {
			continue
		}
		if i-lastPeak < refractory {
			// Replace previous peak if this one within the refractory window is stronger.
			if lastPeak >= 0 && prominence[i] > prominence[lastPeak] {
				frames[lastPeak].IsStressPeak = false
				frames[i].IsStressPeak = true
				lastPeak = i
			}
			continue
		}
		frames[i].IsStressPeak = true
		lastPeak = i
	}
}

func estimateBPMAndBeats(frames []ProsodyFrame, hopSec, minBPM, maxBPM float64) (bpm, confidence, phaseOffset float64) {
	n := len(frames)
	if n < 8 || hopSec <= 0 {
		return 0, 0, 0
	}

	envRate := 1.0 / hopSec
	lagMin := int(math.Floor(envRate * 60.0 / maxBPM))
	lagMax := int(math.Ceil(envRate * 60.0 / minBPM))
	if lagMin < 2 {
		lagMin = 2
	}
	if lagMax >= n-2 {
		lagMax = n - 3
	}
	if lagMin >= lagMax {
		return 0, 0, 0
	}

	// Build zero-mean onset envelope.
	env := make([]float64, n)
	var mean float64
	for i := range frames {
		env[i] = frames[i].OnsetStrength
		mean += env[i]
	}
	mean /= float64(n)

	centered := make([]float64, n)
	var energy float64
	for i := range env {
		c := env[i] - mean
		centered[i] = c
		energy += c * c
	}
	if energy <= 1e-12 {
		return 0, 0, 0
	}
	r0 := energy / float64(n)

	// Unbiased normalized autocorrelation over [lagMin-1, lagMax+1].
	ac := make([]float64, lagMax+2)
	for lag := lagMin - 1; lag <= lagMax+1; lag++ {
		if lag < 1 || lag >= n {
			continue
		}
		var sum float64
		count := n - lag
		for i := 0; i < count; i++ {
			sum += centered[i] * centered[i+lag]
		}
		ac[lag] = (sum / float64(count)) / r0
	}

	// Score lags with a mild perceptual tempo prior centered at 120 BPM to resolve
	// octave (half/double tempo) ties while preserving genuine slow/fast tempos.
	bestLag := lagMin
	bestScore := -math.MaxFloat64
	for lag := lagMin; lag <= lagMax; lag++ {
		candBPM := envRate * 60.0 / float64(lag)
		octDist := math.Log2(candBPM / 120.0)
		prior := math.Exp(-0.5 * (octDist / 1.1) * (octDist / 1.1))
		score := ac[lag] * prior
		if score > bestScore {
			bestScore = score
			bestLag = lag
		}
	}

	// Parabolic interpolation on raw autocorrelation around bestLag for sub-frame BPM accuracy.
	exactLag := float64(bestLag)
	rawPeak := ac[bestLag]
	if bestLag > lagMin && bestLag < lagMax {
		y0 := ac[bestLag-1]
		y1 := ac[bestLag]
		y2 := ac[bestLag+1]
		denom := y0 - 2*y1 + y2
		if denom < -1e-12 {
			shift := clamp((y0-y2)/(2*denom), -0.5, 0.5)
			exactLag += shift
			interp := y1 - 0.25*(y2-y0)*shift
			if interp > rawPeak {
				rawPeak = interp
			}
		}
	}

	bpm = envRate * 60.0 / exactLag
	if bpm < minBPM || bpm > maxBPM {
		bpm = clamp(bpm, minBPM, maxBPM)
	}

	// Require at least ~3 beats in the clip to report strong music confidence.
	durationSec := float64(n) * hopSec
	periodSec := 60.0 / bpm
	numBeats := durationSec / periodSec
	beatLenFactor := clamp((numBeats-1.5)/2.5, 0, 1)
	confidence = clamp(rawPeak, 0, 1) * beatLenFactor

	// Align BeatPhase=0 to acoustic beat attacks using onset-weighted circular mean.
	var sinSum, cosSum float64
	twoPiOverT := 2.0 * math.Pi / periodSec
	for i := range frames {
		w := frames[i].OnsetStrength
		if w <= 0 {
			continue
		}
		angle := frames[i].TimeSec * twoPiOverT
		sinSum += w * math.Sin(angle)
		cosSum += w * math.Cos(angle)
	}
	if sinSum != 0 || cosSum != 0 {
		phi := math.Atan2(sinSum, cosSum)
		if phi < 0 {
			phi += 2.0 * math.Pi
		}
		phaseOffset = phi / twoPiOverT
	}

	// Populate per-frame BeatPhase in [0, 1) and IsBeat flags.
	prevPhase := -1.0
	for i := range frames {
		p := math.Mod((frames[i].TimeSec-phaseOffset)/periodSec, 1.0)
		if p < 0 {
			p += 1.0
		}
		frames[i].BeatPhase = p
		if confidence >= 0.30 {
			if i == 0 && (p < hopSec/periodSec*0.6 || p > 1.0-hopSec/periodSec*0.6) {
				frames[i].IsBeat = true
			} else if prevPhase >= 0 && p < prevPhase {
				frames[i].IsBeat = true
			}
		}
		prevPhase = p
	}

	return bpm, confidence, phaseOffset
}

func computeRMS(samples []float32) float64 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, s := range samples {
		f := float64(s)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		sum += f * f
	}
	return math.Sqrt(sum / float64(len(samples)))
}

func computeSpectralFeatures(frame []float32, sampleRate int, hann []float64, fftBuf []complex128, prevMag []float64) (centroidHz, flux float64) {
	n := len(fftBuf)
	for i := 0; i < n; i++ {
		if i < len(frame) {
			f := float64(frame[i])
			if math.IsNaN(f) || math.IsInf(f, 0) {
				f = 0
			}
			fftBuf[i] = complex(f*hann[i], 0)
		} else {
			fftBuf[i] = 0
		}
	}

	fftInPlace(fftBuf)

	half := n / 2
	binHz := float64(sampleRate) / float64(n)
	var weightedFreq, magSum float64
	for k := 1; k <= half; k++ {
		mag := cmplx.Abs(fftBuf[k])
		weightedFreq += float64(k) * binHz * mag
		magSum += mag

		logMag := math.Log1p(10.0 * mag)
		prevLog := prevMag[k]
		if logMag > prevLog {
			flux += logMag - prevLog
		}
		prevMag[k] = logMag
	}

	if magSum > 1e-9 {
		centroidHz = weightedFreq / magSum
	}
	flux /= float64(half)
	return centroidHz, flux
}

func makeHannWindow(n int) []float64 {
	w := make([]float64, n)
	if n <= 1 {
		if n == 1 {
			w[0] = 1
		}
		return w
	}
	denom := float64(n - 1)
	for i := 0; i < n; i++ {
		w[i] = 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)/denom))
	}
	return w
}

func nextPow2(n int) int {
	p := 1
	for p < n {
		p <<= 1
	}
	return p
}

// fftInPlace computes an in-place radix-2 Cooley-Tukey FFT. len(a) must be a power of 2.
func fftInPlace(a []complex128) {
	n := len(a)
	if n <= 1 {
		return
	}
	// Bit-reversal permutation.
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}
	// Iterative butterfly stages.
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		angle := -2.0 * math.Pi / float64(size)
		wStep := complex(math.Cos(angle), math.Sin(angle))
		for start := 0; start < n; start += size {
			w := complex(1, 0)
			for k := 0; k < half; k++ {
				u := a[start+k]
				t := w * a[start+k+half]
				a[start+k] = u + t
				a[start+k+half] = u - t
				w *= wStep
			}
		}
	}
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
