package workspace

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"dezirobroso/internal/pilot"
)

const pixelVideoSide = 1440
const pixelVideoMatte = "F3ECF1"

type PixelVideoExport struct {
	File       string  `json:"file"`
	Action     string  `json:"action"`
	Size       [2]int  `json:"size"`
	Scale      int     `json:"pixel_scale"`
	Frames     int     `json:"source_frames"`
	DurationMS int64   `json:"duration_ms"`
	FrameRange *[2]int `json:"frame_range,omitempty"`
}

func ExportPixelVideo(ctx context.Context, animation *pilot.PixelAnimation, actionName, path string) (PixelVideoExport, error) {
	for _, action := range animation.Actions {
		if actionName == "" || action.Name == actionName {
			return exportPixelVideo(ctx, animation, action, path)
		}
	}
	return PixelVideoExport{}, errors.New("请选择要导出的视频动作。")
}

// ExportPixelTimelineVideo plays every source frame once in document order.
func ExportPixelTimelineVideo(ctx context.Context, animation *pilot.PixelAnimation, path string) (PixelVideoExport, error) {
	return exportPixelVideo(ctx, animation, pilot.PixelAction{Name: "全部帧", To: len(animation.Frames) - 1}, path)
}

func ExportPixelFrameRangeVideo(ctx context.Context, animation *pilot.PixelAnimation, first, last int, path string) (PixelVideoExport, error) {
	action, err := animation.FrameRange(first, last)
	if err != nil {
		return PixelVideoExport{}, err
	}
	report, err := exportPixelVideo(ctx, animation, action, path)
	if err != nil {
		return PixelVideoExport{}, err
	}
	report.FrameRange = &[2]int{first, last}
	return report, nil
}

func exportPixelVideo(ctx context.Context, animation *pilot.PixelAnimation, action pilot.PixelAction, path string) (PixelVideoExport, error) {
	var empty PixelVideoExport
	if !strings.EqualFold(filepath.Ext(path), ".mp4") {
		return empty, errors.New("请选择 .mp4 文件名。")
	}
	if _, err := os.Lstat(path); err == nil {
		return empty, &os.PathError{Op: "create", Path: path, Err: os.ErrExist}
	} else if !errors.Is(err, os.ErrNotExist) {
		return empty, err
	}
	if action.From < 0 || action.From > action.To || action.To >= len(animation.Frames) {
		return empty, errors.New("请选择要导出的视频动作。")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return empty, errors.New("导出 MP4 需要 FFmpeg。请将 FFmpeg 添加到 PATH 后重开工作台。")
	}
	dir, err := os.MkdirTemp("", "dezirobroso-pixel-video-")
	if err != nil {
		return empty, err
	}
	defer os.RemoveAll(dir)
	order := action.PlaybackFrames()
	passes, finalSlots := action.PlaybackPasses()
	frameCount := len(order)*passes + finalSlots
	duration, err := writeVideoFrames(ctx, dir, animation, order, frameCount)
	if err != nil {
		return empty, err
	}
	// An even scale keeps each logical pixel on the chroma sampling grid.
	zoom := 2 * max(1, (pixelVideoSide*9/10)/(2*max(animation.Size.X, animation.Size.Y)))
	width, height := pixelVideoSide, pixelVideoSide
	if animation.Scene {
		zoom = 2 * max(1, (2560+2*max(animation.Size.X, animation.Size.Y)-1)/(2*max(animation.Size.X, animation.Size.Y)))
		width, height = animation.Size.X*zoom, animation.Size.Y*zoom
	}
	filter := fmt.Sprintf("scale=%d:%d:flags=neighbor,pad=%d:%d:(ow-iw)/2:(oh-ih)/2:color=0x%s,setsar=1",
		animation.Size.X*zoom, animation.Size.Y*zoom, width, height, pixelVideoMatte)
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin",
		"-f", "concat", "-safe", "0", "-protocol_whitelist", "file", "-i", "frames.ffconcat"}
	audioArgs := []string{"-an"}
	if len(animation.Soundtrack) != 0 && passes == 1 && finalSlots == 0 && (action.Direction == "" || action.Direction == "forward") {
		if err := os.WriteFile(filepath.Join(dir, "soundtrack.wav"), animation.Soundtrack, 0600); err != nil {
			return empty, err
		}
		start := animation.FrameStartMS(action.From)
		args = append(args, "-ss", videoSeconds(start), "-f", "wav", "-protocol_whitelist", "file", "-i", "soundtrack.wav")
		audioArgs = []string{"-map", "0:v:0", "-map", "1:a:0", "-af", "apad", "-t", videoSeconds(duration), "-c:a", "aac", "-b:a", "160k"}
	}
	args = append(args, audioArgs...)
	args = append(args, "-vf", filter, "-c:v", "libx264", "-preset", "fast", "-crf", "13", "-pix_fmt", "yuv420p", "-bf", "0",
		"-fps_mode", "passthrough", "-enc_time_base", "1:1000", "-video_track_timescale", "1000",
		"-movflags", "+faststart", "animation.mp4")
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Dir = dir
	hideVideoEncoderWindow(cmd)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return empty, ctx.Err()
		}
		return empty, fmt.Errorf("FFmpeg 视频导出失败：%w %s", err, strings.TrimSpace(string(output)))
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	encoded, err := os.Open(filepath.Join(dir, "animation.mp4"))
	if err != nil {
		return empty, err
	}
	defer encoded.Close()
	if err := saveExportStream(path, encoded); err != nil {
		return empty, err
	}
	return PixelVideoExport{File: path, Action: action.Name, Size: [2]int{width, height},
		Scale: zoom, Frames: frameCount, DurationMS: duration}, nil
}

func videoSeconds(ms int64) string { return fmt.Sprintf("%d.%03d", ms/1000, ms%1000) }

func writeVideoFrames(ctx context.Context, dir string, animation *pilot.PixelAnimation, order []int, frameCount int) (int64, error) {
	file, err := os.Create(filepath.Join(dir, "frames.ffconcat"))
	if err != nil {
		return 0, err
	}
	defer file.Close()
	playlist := bufio.NewWriter(file)
	playlist.WriteString("ffconcat version 1.0\n")
	written := make(map[int]bool)
	canvas := image.NewNRGBA(image.Rectangle{Max: animation.Size})
	matte := image.NewUniform(color.NRGBA{R: 0xf3, G: 0xec, B: 0xf1, A: 255})
	var duration int64
	for i := range frameCount {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		index := order[i%len(order)]
		name := fmt.Sprintf("frame-%04d.png", index)
		if !written[index] {
			draw.Draw(canvas, canvas.Bounds(), matte, image.Point{}, draw.Src)
			draw.Draw(canvas, canvas.Bounds(), animation.FrameImage(index), image.Point{}, draw.Over)
			file, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				return 0, err
			}
			if err := errors.Join(png.Encode(file, canvas), file.Close()); err != nil {
				return 0, err
			}
			written[index] = true
		}
		hold := animation.Frames[index].DurationMS
		duration += int64(hold)
		if _, err := fmt.Fprintf(playlist, "file %s\noption framerate 1000\n", name); err != nil {
			return 0, err
		}
		if i < frameCount-1 {
			fmt.Fprintf(playlist, "duration %d.%03d\n", hold/1000, hold%1000)
		} else if hold > 1 {
			// The final packet lasts one millisecond. Repeat only the final image
			// at that timestamp so the muxer retains the whole final hold.
			hold--
			fmt.Fprintf(playlist, "duration %d.%03d\nfile %s\noption framerate 1000\n", hold/1000, hold%1000, name)
		}
	}
	return duration, playlist.Flush()
}

func saveExportStream(path string, payload io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, writeErr := io.Copy(file, payload)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
