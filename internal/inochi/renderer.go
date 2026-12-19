package inochi

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type Frame struct {
	Width, Height          int
	Zoom, PanX, PanY       float32
	Half, NoPhysics, Reset bool
	// Fit drops the default 3.5% safety margin so a model whose bounds equal the
	// canvas lands pixel-exact in the viewport. The margin exists because
	// physics-driven parts can swing outside the rest-pose bounds; Fit is for
	// deterministic pose playback and for overlaying a render on a painting of
	// the same canvas, where any margin shows up as a scale mismatch.
	Fit   bool
	Delta float32
	Pose  Pose
}

type Renderer struct {
	geometry bool
	Model    *Model
	Bounds   [4]float32
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	in       io.WriteCloser
	out      io.ReadCloser
	log      bytes.Buffer
	closed   bool
	pick     bool
	size     image.Point
}

func RuntimePath() (string, error) {
	if path := os.Getenv("DEZIROBROSO_INOCHI_RUNTIME"); path != "" && filepath.IsAbs(path) {
		return path, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	name := "dezirobroso-inochi"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), name), nil
}

// Start owns a single native SDK instance. Render and Close are serialized by
// the caller. Cancel the context to interrupt a blocked driver or pipe read.
func Start(ctx context.Context, m *Model) (*Renderer, error) {
	path, err := RuntimePath()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &Renderer{Model: m, cancel: cancel, cmd: exec.CommandContext(ctx, path)}
	hide(r.cmd)
	r.cmd.Dir = filepath.Dir(path)
	r.cmd.Stderr = &r.log
	if r.in, err = r.cmd.StdinPipe(); err != nil {
		cancel()
		return nil, err
	}
	if r.out, err = r.cmd.StdoutPipe(); err != nil {
		r.in.Close()
		cancel()
		return nil, err
	}
	if err = r.cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("Inochi2D runtime: %w", err)
	}
	timer := time.AfterFunc(45*time.Second, cancel)
	defer timer.Stop()
	if err = binary.Write(r.in, binary.LittleEndian, uint32(len(m.data))); err == nil {
		_, err = r.in.Write(m.data)
	}
	var magic [4]byte
	if err == nil {
		_, err = io.ReadFull(r.out, magic[:])
	}
	r.geometry = string(magic[:]) == "DZI4"
	r.pick = r.geometry || string(magic[:]) == "DZI3"
	if err == nil && !r.pick && string(magic[:]) != "DZI2" {
		err = errors.New("Inochi2D runtime version mismatch")
	}
	if err == nil {
		err = binary.Read(r.out, binary.LittleEndian, &r.Bounds)
	}
	if err != nil {
		return nil, r.fail(err)
	}
	b := r.Bounds
	if !(b[2] > b[0] && b[3] > b[1]) {
		return nil, r.fail(errors.New("model has no visible bounds"))
	}
	return r, nil
}
func (r *Renderer) fail(err error) error {
	r.cancel()
	r.Close()
	return fmt.Errorf("Inochi2D: %w · %.1000s", err, strings.TrimSpace(r.log.String()))
}

// ProcessID allows resource accounting for the dedicated SDK process.
func (r *Renderer) ProcessID() int { return r.cmd.Process.Pid }
func (r *Renderer) Close() {
	if r.closed {
		return
	}
	r.closed = true
	r.in.Close()
	timer := time.AfterFunc(2*time.Second, r.cancel)
	_ = r.cmd.Wait()
	timer.Stop()
	r.cancel()
}

type camera struct{ X, Y, Scale float32 }

func (r *Renderer) camera(f Frame) camera {
	b := r.Bounds
	w, h := b[2]-b[0], b[3]-b[1]
	zoom := f.Zoom
	if zoom == 0 {
		zoom = 1
	}
	if f.Half {
		h *= .43
		w *= .55
	}
	margin := float32(.965)
	if f.Fit {
		margin = 1
	}
	return camera{(b[0]+b[2])/2 + f.PanX, b[1] + h/2 + f.PanY, margin * zoom * min(float32(f.Width)/w, float32(f.Height)/h)}
}
func (r *Renderer) Render(f Frame) (*image.RGBA, error) {
	if r.closed {
		return nil, errors.New("renderer closed")
	}
	if f.Width < 1 || f.Width > 4096 || f.Height < 1 || f.Height > 4096 || f.Delta < 0 || f.Delta > .25 || f.Zoom < 0 || f.Zoom > 64 {
		return nil, errors.New("invalid viewport, zoom or time step")
	}
	if err := r.Model.Validate(f.Pose); err != nil {
		return nil, err
	}
	if r.Model.Actions.HasCorrections() || r.Model.Anchors != nil {
		f.Pose = r.Model.resolvedPose(f.Pose)
	}
	cam := r.camera(f)
	for _, n := range []float32{cam.X, cam.Y, cam.Scale, f.Delta} {
		if math.IsInf(float64(n), 0) || math.IsNaN(float64(n)) {
			return nil, errors.New("non-finite view")
		}
	}
	var flags uint32
	if !f.NoPhysics {
		flags |= 1
	}
	if f.Reset {
		flags |= 2
	}
	var buf bytes.Buffer
	header := struct {
		W, H         uint32
		Camera       camera
		Delta        float32
		Flags, Count uint32
	}{uint32(f.Width), uint32(f.Height), cam, f.Delta, flags, uint32(len(f.Pose))}
	binary.Write(&buf, binary.LittleEndian, header)
	for key, v := range f.Pose {
		p, _ := r.Model.Lookup(key)
		binary.Write(&buf, binary.LittleEndian, p.ID)
		binary.Write(&buf, binary.LittleEndian, v)
	}
	timer := time.AfterFunc(20*time.Second, r.cancel)
	defer timer.Stop()
	if _, err := r.in.Write(buf.Bytes()); err != nil {
		return nil, r.fail(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	if _, err := io.ReadFull(r.out, img.Pix); err != nil {
		return nil, r.fail(err)
	}
	r.size = img.Bounds().Size()
	return img, nil
}

// Pick returns the frontmost drawn root part at a pixel of the last frame.
// A legacy renderer falls back to the generic tap.
func (r *Renderer) Pick(x, y int) (uint32, error) {
	if r.closed {
		return 0, errors.New("renderer closed")
	}
	if !r.pick || x < 0 || y < 0 || x >= r.size.X || y >= r.size.Y {
		return 0, nil
	}
	header := [8]uint32{uint32(r.size.X), uint32(r.size.Y), math.Float32bits(float32(x)), math.Float32bits(float32(y)), 0, 0, 4, 0}
	timer := time.AfterFunc(5*time.Second, r.cancel)
	defer timer.Stop()
	if err := binary.Write(r.in, binary.LittleEndian, header); err != nil {
		return 0, r.fail(err)
	}
	var id uint32
	if err := binary.Read(r.out, binary.LittleEndian, &id); err != nil {
		return 0, r.fail(err)
	}
	return id, nil
}
