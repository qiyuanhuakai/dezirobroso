package soundtrack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// MuxOptions configures muxing an audio track into an exported replay video.
type MuxOptions struct {
	Video     string
	Audio     string
	Out       string
	Gain      float64 // 0 keeps the source level
	FadeIn    time.Duration
	FadeOut   time.Duration
	Overwrite bool
}

// Validate checks mux inputs and ranges.
func (o MuxOptions) Validate() error {
	if strings.TrimSpace(o.Video) == "" || strings.TrimSpace(o.Audio) == "" || strings.TrimSpace(o.Out) == "" {
		return errors.New("E_SCHEMA: mux requires -video, -audio and -out")
	}
	if !strings.EqualFold(filepath.Ext(o.Out), ".mp4") {
		return errors.New("E_SCHEMA: mux output must have .mp4 extension")
	}
	if filepath.Clean(o.Out) == filepath.Clean(o.Video) {
		return errors.New("E_SCHEMA: mux output must differ from the input video")
	}
	for _, p := range []string{o.Video, o.Audio} {
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("E_IO: %s: %w", p, err)
		}
	}
	if o.Gain < 0 || o.Gain > 4 {
		return errors.New("E_SCHEMA: -gain must be in [0, 4]")
	}
	if o.FadeIn < 0 || o.FadeOut < 0 {
		return errors.New("E_SCHEMA: fade durations must be non-negative")
	}
	return nil
}

// Mux copies the video stream and encodes the audio track as AAC, trimmed or padded to the video length.
func Mux(ctx context.Context, opts MuxOptions) error {
	if err := opts.Validate(); err != nil {
		return err
	}
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return errors.New("E_DEPENDENCY: ffmpeg not found in PATH; install FFmpeg to mux soundtracks")
	}
	if !opts.Overwrite {
		if _, err := os.Lstat(opts.Out); err == nil {
			return fmt.Errorf("E_IO: %s already exists (pass -overwrite)", opts.Out)
		}
	}
	videoDur, probeErr := probeDuration(ctx, opts.Video)

	var filters []string
	if probeErr == nil && videoDur > 0 {
		filters = append(filters, fmt.Sprintf("atrim=0:%.3f", videoDur), fmt.Sprintf("apad=whole_dur=%.3f", videoDur))
	}
	if opts.Gain > 0 && opts.Gain != 1 {
		filters = append(filters, fmt.Sprintf("volume=%.3f", opts.Gain))
	}
	if opts.FadeIn > 0 {
		filters = append(filters, fmt.Sprintf("afade=t=in:st=0:d=%.3f", opts.FadeIn.Seconds()))
	}
	if opts.FadeOut > 0 && probeErr == nil && videoDur > 0 {
		st := videoDur - opts.FadeOut.Seconds()
		if st < 0 {
			st = 0
		}
		filters = append(filters, fmt.Sprintf("afade=t=out:st=%.3f:d=%.3f", st, opts.FadeOut.Seconds()))
	}

	args := []string{"-hide_banner", "-loglevel", "error"}
	if opts.Overwrite {
		args = append(args, "-y")
	} else {
		args = append(args, "-n")
	}
	args = append(args, "-i", opts.Video, "-i", opts.Audio, "-map", "0:v:0", "-map", "1:a:0", "-c:v", "copy", "-c:a", "aac", "-b:a", "192k")
	if len(filters) > 0 {
		args = append(args, "-af", strings.Join(filters, ","))
	}
	if probeErr != nil || videoDur <= 0 {
		args = append(args, "-shortest")
	}
	args = append(args, opts.Out)

	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("E_IO: ffmpeg mux failed: %w %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func probeDuration(ctx context.Context, path string) (float64, error) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, err
	}
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-show_entries", "format=duration", "-of", "default=nw=1:nk=1", path)
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
}