package soundtrack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultMixBGMGain     = 0.78
	DefaultMixOverlayGain = 1.0
	DefaultMixTargetLUFS  = -14.0
)

// MixOptions layers an external instrumental BGM track with a timeline-synced
// procedural audio overlay (e.g. a `foley`, `ambient`, or `sketch` WAV).
type MixOptions struct {
	BGM         string        // primary instrumental music file (mp3/wav/flac/m4a/ogg)
	Overlay     string        // procedural foley/soundtrack audio file aligned to the timeline
	Out         string        // output audio file (.wav, .m4a, .aac, .mp3, .flac)
	BGMGain     float64       // BGM gain in [0, 4]; 0 uses DefaultMixBGMGain (0.78)
	OverlayGain float64       // overlay gain in [0, 4]; 0 uses DefaultMixOverlayGain (1.0)
	BGMOffset   time.Duration // start offset into BGM (align BGM drop/climax with cues.json)
	BGMLoop     bool          // loop BGM when shorter than target duration
	Duck        float64       // sidechain ducking strength in [0, 1] (0 disables ducking)
	Duration    time.Duration // target duration; 0 matches overlay duration
	FadeIn      time.Duration // master fade-in duration
	FadeOut     time.Duration // master fade-out duration
	Normalize   bool          // apply EBU R128 loudness normalization (loudnorm)
	TargetLUFS  float64       // target integrated loudness in [-36, -6], default -14
	SampleRate  int           // output sample rate, default 44100
	Overwrite   bool
}

// MixReport summarizes a hybrid BGM + procedural overlay mix.
type MixReport struct {
	File        string  `json:"file"`
	BGM         string  `json:"bgm"`
	Overlay     string  `json:"overlay"`
	DurationSec float64 `json:"duration_sec"`
	BGMGain     float64 `json:"bgm_gain"`
	OverlayGain float64 `json:"overlay_gain"`
	BGMOffsetMS int64   `json:"bgm_offset_ms"`
	BGMLoop     bool    `json:"bgm_loop"`
	Duck        float64 `json:"duck"`
	Normalized  bool    `json:"normalized"`
	TargetLUFS  float64 `json:"target_lufs,omitempty"`
}

// Validate checks hybrid mix inputs and ranges.
func (o MixOptions) Validate() error {
	if strings.TrimSpace(o.BGM) == "" || strings.TrimSpace(o.Overlay) == "" || strings.TrimSpace(o.Out) == "" {
		return errors.New("E_SCHEMA: mix requires -bgm, -overlay and -out")
	}
	ext := strings.ToLower(filepath.Ext(o.Out))
	switch ext {
	case ".wav", ".m4a", ".aac", ".mp3", ".flac":
	default:
		return fmt.Errorf("E_SCHEMA: unsupported mix output extension %q (use .wav, .m4a, .aac, .mp3, or .flac)", ext)
	}
	cleanOut := filepath.Clean(o.Out)
	if cleanOut == filepath.Clean(o.BGM) || cleanOut == filepath.Clean(o.Overlay) {
		return errors.New("E_SCHEMA: mix output must differ from both -bgm and -overlay")
	}
	for _, p := range []string{o.BGM, o.Overlay} {
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("E_IO: %s: %w", p, err)
		}
	}
	if o.BGMGain < 0 || o.BGMGain > 4 {
		return errors.New("E_SCHEMA: -bgm-gain must be in [0, 4]")
	}
	if o.OverlayGain < 0 || o.OverlayGain > 4 {
		return errors.New("E_SCHEMA: -overlay-gain must be in [0, 4]")
	}
	if o.BGMOffset < 0 {
		return errors.New("E_SCHEMA: -bgm-offset must be non-negative")
	}
	if o.Duck < 0 || o.Duck > 1 {
		return errors.New("E_SCHEMA: -duck must be in [0, 1]")
	}
	if o.Duration < 0 {
		return errors.New("E_SCHEMA: -duration must be non-negative")
	}
	if o.FadeIn < 0 || o.FadeOut < 0 {
		return errors.New("E_SCHEMA: fade durations must be non-negative")
	}
	if o.Normalize && o.TargetLUFS != 0 && (o.TargetLUFS < -36 || o.TargetLUFS > -6) {
		return errors.New("E_SCHEMA: -target-lufs must be in [-36, -6]")
	}
	if o.SampleRate != 0 && (o.SampleRate < 22050 || o.SampleRate > 96000) {
		return errors.New("E_SCHEMA: -sample-rate must be in [22050, 96000]")
	}
	return nil
}

// Mix renders a layered stereo audio master combining an external instrumental BGM
// with a timeline-aligned procedural overlay track, with optional sidechain ducking
// and loudness normalization.
func Mix(ctx context.Context, opts MixOptions) (MixReport, error) {
	if err := opts.Validate(); err != nil {
		return MixReport{}, err
	}
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return MixReport{}, errors.New("E_DEPENDENCY: ffmpeg not found in PATH; install FFmpeg to mix soundtracks")
	}
	if !opts.Overwrite {
		if _, err := os.Lstat(opts.Out); err == nil {
			return MixReport{}, fmt.Errorf("E_IO: %s already exists (pass -overwrite)", opts.Out)
		}
	}
	if err := os.MkdirAll(filepath.Dir(opts.Out), 0o755); err != nil {
		return MixReport{}, fmt.Errorf("E_IO: create output dir: %w", err)
	}

	bgmGain := opts.BGMGain
	if bgmGain == 0 {
		bgmGain = DefaultMixBGMGain
	}
	overlayGain := opts.OverlayGain
	if overlayGain == 0 {
		overlayGain = DefaultMixOverlayGain
	}
	sr := opts.SampleRate
	if sr == 0 {
		sr = DefaultSampleRate
	}
	targetLUFS := opts.TargetLUFS
	if opts.Normalize && targetLUFS == 0 {
		targetLUFS = DefaultMixTargetLUFS
	}

	targetDur := opts.Duration.Seconds()
	if targetDur <= 0 {
		if d, err := probeDuration(ctx, opts.Overlay); err == nil && d > 0 {
			targetDur = d
		} else if d, err := probeDuration(ctx, opts.BGM); err == nil && d > 0 {
			targetDur = d
		}
	}

	var args []string
	args = append(args, "-hide_banner", "-loglevel", "error")
	if opts.Overwrite {
		args = append(args, "-y")
	} else {
		args = append(args, "-n")
	}

	// Input 0: BGM (optionally looped and offset)
	if opts.BGMLoop {
		args = append(args, "-stream_loop", "-1")
	}
	if opts.BGMOffset > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", opts.BGMOffset.Seconds()))
	}
	args = append(args, "-i", opts.BGM)

	// Input 1: Procedural overlay
	args = append(args, "-i", opts.Overlay)

	filterComplex := buildMixFilterGraph(targetDur, bgmGain, overlayGain, opts.Duck, opts.FadeIn, opts.FadeOut, opts.Normalize, targetLUFS, sr)
	args = append(args, "-filter_complex", filterComplex, "-map", "[out]")

	switch strings.ToLower(filepath.Ext(opts.Out)) {
	case ".wav":
		args = append(args, "-c:a", "pcm_s16le")
	case ".m4a", ".aac":
		args = append(args, "-c:a", "aac", "-b:a", "192k")
	case ".mp3":
		args = append(args, "-c:a", "libmp3lame", "-b:a", "192k")
	case ".flac":
		args = append(args, "-c:a", "flac")
	}
	args = append(args, "-ar", fmt.Sprintf("%d", sr), "-ac", "2", opts.Out)

	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return MixReport{}, fmt.Errorf("E_IO: ffmpeg mix failed: %w %s", err, strings.TrimSpace(stderr.String()))
	}
	outDur := targetDur
	if d, err := probeDuration(ctx, opts.Out); err == nil && d > 0 {
		outDur = d
	}
	rep := MixReport{
		File:        opts.Out,
		BGM:         opts.BGM,
		Overlay:     opts.Overlay,
		DurationSec: outDur,
		BGMGain:     bgmGain,
		OverlayGain: overlayGain,
		BGMOffsetMS: opts.BGMOffset.Milliseconds(),
		BGMLoop:     opts.BGMLoop,
		Duck:        opts.Duck,
		Normalized:  opts.Normalize,
	}
	if opts.Normalize {
		rep.TargetLUFS = targetLUFS
	}
	return rep, nil
}

func buildMixFilterGraph(targetDur, bgmGain, overlayGain, duck float64, fadeIn, fadeOut time.Duration, normalize bool, targetLUFS float64, sr int) string {
	var parts []string

	// Normalize both streams to a common stereo format and length.
	bgmChain := []string{fmt.Sprintf("aformat=sample_rates=%d:channel_layouts=stereo", sr)}
	ovChain := []string{fmt.Sprintf("aformat=sample_rates=%d:channel_layouts=stereo", sr)}
	if targetDur > 0 {
		bgmChain = append(bgmChain, fmt.Sprintf("atrim=0:%.3f", targetDur), fmt.Sprintf("apad=whole_dur=%.3f", targetDur), "asetpts=PTS-STARTPTS")
		ovChain = append(ovChain, fmt.Sprintf("atrim=0:%.3f", targetDur), fmt.Sprintf("apad=whole_dur=%.3f", targetDur), "asetpts=PTS-STARTPTS")
	}
	if bgmGain != 1 {
		bgmChain = append(bgmChain, fmt.Sprintf("volume=%.3f", bgmGain))
	}
	if overlayGain != 1 {
		ovChain = append(ovChain, fmt.Sprintf("volume=%.3f", overlayGain))
	}

	parts = append(parts,
		fmt.Sprintf("[0:a]%s[bgm]", strings.Join(bgmChain, ",")),
		fmt.Sprintf("[1:a]%s[ov]", strings.Join(ovChain, ",")),
	)

	bgmLabel := "[bgm]"
	ovLabel := "[ov]"
	if duck > 0 {
		// Split overlay into sidechain trigger and dry mix branch.
		// Musical ducking: smooth 15ms attack, 260ms release, ratio scales gently with duck [0..1].
		ratio := 1.0 + duck*5.0
		threshold := 0.04 + (1.0-duck)*0.08 // ~ -28dB to -18dB
		parts = append(parts,
			"[ov]asplit=2[ov_sc][ov_mix]",
			fmt.Sprintf("[bgm][ov_sc]sidechaincompress=threshold=%.4f:ratio=%.2f:attack=15:release=260:makeup=1[bgm_ducked]", threshold, ratio),
		)
		bgmLabel = "[bgm_ducked]"
		ovLabel = "[ov_mix]"
	}

	// Sum without amix auto-halving (normalize=0), then apply master fades and peak/loudness control.
	masterChain := []string{"amix=inputs=2:duration=longest:dropout_transition=0:normalize=0"}
	if fadeIn > 0 {
		masterChain = append(masterChain, fmt.Sprintf("afade=t=in:st=0:d=%.3f", fadeIn.Seconds()))
	}
	if fadeOut > 0 && targetDur > 0 {
		st := targetDur - fadeOut.Seconds()
		if st < 0 {
			st = 0
		}
		masterChain = append(masterChain, fmt.Sprintf("afade=t=out:st=%.3f:d=%.3f", st, fadeOut.Seconds()))
	}
	if normalize {
		masterChain = append(masterChain, fmt.Sprintf("loudnorm=I=%.1f:TP=-1.5:LRA=11", targetLUFS))
	} else {
		masterChain = append(masterChain, "alimiter=limit=0.95:attack=5:release=50")
	}
	parts = append(parts, fmt.Sprintf("%s%s%s[out]", bgmLabel, ovLabel, strings.Join(masterChain, ",")))
	return strings.Join(parts, ";")
}
