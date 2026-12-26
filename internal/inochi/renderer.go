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

const (
	frameFlagDrivers         uint32 = 1
	frameFlagReset           uint32 = 2
	frameFlagPick            uint32 = 4
	frameFlagGeometry        uint32 = 8
	frameFlagDeformOverrides uint32 = 16
	frameFlagNodeOverrides   uint32 = 32
	frameFlagPostFX          uint32 = 64
	frameFlagSkipReadback    uint32 = 128
	skipReadbackAck          uint32 = 0x4B434153 // "SACK"
)

// ErrNijiliveNotInstalled is returned when a model requires the nijilive
// sidecar runtime but dezirobroso-nijilive is not installed.
var ErrNijiliveNotInstalled = errors.New("nijilive runtime sidecar not installed")

// VertexOverride specifies additive per-vertex deformation deltas (in local
// part space, evaluated BEFORE parent skeletal Node rotation/scale) applied
// between puppet.update() and puppet.draw() on DZI5+ native runtimes.
//
// IMPORTANT: Because deltas are applied in part-local space, never inject raw
// world-space torso/hip translation (such as whole-body vertical dip or sway)
// onto parts parented under a rotated ArmRoot/Elbow/Wrist joint — the joint's
// rotation will rotate the delta vector and detach/vibrate the limb. Apply
// whole-body vertical offsets at the camera/composite level and reserve local
// VertexOverrides for unrotated parts (planted legs, flowing hair/skirt) or
// inverse-rotated deltas.
type VertexOverride struct {
	PartUUID uint32
	Deltas   [][2]float32
}

// CheckOverridesForRotatedJoints inspects a slice of VertexOverrides against
// the model's node hierarchy and returns warnings for any non-zero override
// targeting a Part nested under an ArmRoot/Elbow/Wrist skeletal joint.
func (m *Model) CheckOverridesForRotatedJoints(overrides []VertexOverride) []string {
	if m == nil || len(overrides) == 0 {
		return nil
	}
	root, err := m.Tree()
	if err != nil || root == nil {
		return nil
	}
	underArmJoint := map[uint32]string{}
	partNames := map[uint32]string{}
	var walk func(n *Node, jointName string)
	walk = func(n *Node, jointName string) {
		if n == nil {
			return
		}
		cur := jointName
		low := strings.ToLower(n.Name)
		if n.Type != "Part" && (strings.Contains(low, "armroot") || strings.Contains(low, "elbow") || strings.Contains(low, "wrist")) {
			cur = n.Name
		}
		if n.Type == "Part" {
			partNames[n.ID] = n.Name
			if cur != "" {
				underArmJoint[n.ID] = cur
			}
		}
		for _, ch := range n.Children {
			walk(ch, cur)
		}
	}
	walk(root, "")
	var warns []string
	for _, ov := range overrides {
		jn, ok := underArmJoint[ov.PartUUID]
		if !ok {
			continue
		}
		maxMag := 0.0
		for _, d := range ov.Deltas {
			if mag := math.Hypot(float64(d[0]), float64(d[1])); mag > maxMag {
				maxMag = mag
			}
		}
		if maxMag > 1e-3 {
			warns = append(warns, fmt.Sprintf("part %s (#%d) under rotated joint %s has local VertexOverride delta %.2fpx — world-space deltas under rotated bones cause limb detachment/vibration", partNames[ov.PartUUID], ov.PartUUID, jn, maxMag))
		}
	}
	return warns
}

type Frame struct {
	Width, Height          int
	Zoom, PanX, PanY       float32
	Half, NoPhysics, Reset bool
	// Fit drops the default 3.5% safety margin so a model whose bounds equal the
	// canvas lands pixel-exact in the viewport. The margin exists because
	// physics-driven parts can swing outside the rest-pose bounds; Fit is for
	// deterministic pose playback and for overlaying a render on a painting of
	// the same canvas, where any margin shows up as a scale mismatch.
	Fit             bool
	Delta           float32
	Pose            Pose
	DeformOverrides []VertexOverride
	NodeOverrides   []NodeOverride
	PostFX          *PostFXConfig
}

type Renderer struct {
	geometry        bool
	backend         Backend
	ProtocolVersion int
	Model           *Model
	Bounds          [4]float32
	cmd             *exec.Cmd
	cancel          context.CancelFunc
	in              io.WriteCloser
	out             io.ReadCloser
	log             bytes.Buffer
	closed          bool
	pick            bool
	size            image.Point
	discard         *image.RGBA
}

// Backend reports which native runtime sidecar backs this Renderer instance.
func (r *Renderer) Backend() Backend {
	if r == nil || r.backend == "" {
		return BackendInochi08
	}
	return r.backend
}

// SupportsDeformOverrides reports whether the connected native runtime spoke
// DZI5 or newer and accepts live per-vertex deformation overrides.
func (r *Renderer) SupportsDeformOverrides() bool {
	return r != nil && r.ProtocolVersion >= 5
}

// SupportsSkipReadback reports whether the connected native runtime spoke
// DZI7 or newer and supports advancing simulation without OpenGL draw/readback.
func (r *Renderer) SupportsSkipReadback() bool {
	return r != nil && r.ProtocolVersion >= 7
}

func sidecarBinaryName(backend Backend) string {
	name := "dezirobroso-inochi"
	if backend == BackendNijilive {
		name = "dezirobroso-nijilive"
	}
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

func RuntimePath() (string, error) {
	return RuntimePathFor(BackendInochi08)
}

// RuntimePathFor resolves the native sidecar executable path for the requested
// backend. BackendInochi08 preserves the existing DEZIROBROSO_INOCHI_RUNTIME /
// sibling resolution. BackendNijilive checks DEZIROBROSO_NIJILIVE_RUNTIME or
// sibling dezirobroso-nijilive(.exe) and fails fast if the sidecar is missing.
func RuntimePathFor(backend Backend) (string, error) {
	switch backend {
	case "", BackendInochi08:
		if path := os.Getenv("DEZIROBROSO_INOCHI_RUNTIME"); path != "" && filepath.IsAbs(path) {
			return path, nil
		}
		exe, err := os.Executable()
		if err != nil {
			return "", err
		}
		return filepath.Join(filepath.Dir(exe), sidecarBinaryName(BackendInochi08)), nil
	case BackendNijilive:
		var candidate string
		if path := os.Getenv("DEZIROBROSO_NIJILIVE_RUNTIME"); path != "" && filepath.IsAbs(path) {
			candidate = path
		} else {
			exe, err := os.Executable()
			if err != nil {
				return "", err
			}
			candidate = filepath.Join(filepath.Dir(exe), sidecarBinaryName(BackendNijilive))
		}
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("%w: expected %s (build with packaging/build-nijilive.ps1 -Destination <dir> or set DEZIROBROSO_NIJILIVE_RUNTIME)", ErrNijiliveNotInstalled, candidate)
		}
		return candidate, nil
	default:
		return "", fmt.Errorf("unsupported inochi backend %q", backend)
	}
}

func formatNijiliveMissingError(m *Model, cause error) error {
	reasons := "nijilive-ext features"
	if m != nil && len(m.NijiliveReasons) > 0 {
		reasons = strings.Join(m.NijiliveReasons, ", ")
	}
	return fmt.Errorf(
		"model requires nijilive runtime (%s), which cannot run on stock Inochi2D 0.8.7: %w; build/install %s via packaging/build-nijilive.ps1 -Destination <dir> (or set DEZIROBROSO_NIJILIVE_RUNTIME)",
		reasons, cause, sidecarBinaryName(BackendNijilive),
	)
}

// Start owns a single native SDK instance. Render and Close are serialized by
// the caller. Cancel the context to interrupt a blocked driver or pipe read.
func Start(ctx context.Context, m *Model) (*Renderer, error) {
	if m == nil {
		return nil, errors.New("nil model")
	}
	backend := m.EffectiveBackend()
	path, err := RuntimePathFor(backend)
	if err != nil {
		if backend == BackendNijilive {
			return nil, formatNijiliveMissingError(m, err)
		}
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &Renderer{backend: backend, Model: m, cancel: cancel, cmd: exec.CommandContext(ctx, path)}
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
		if backend == BackendNijilive {
			return nil, formatNijiliveMissingError(m, err)
		}
		return nil, fmt.Errorf("Inochi2D runtime: %w", err)
	}
	if err = r.handshake(); err != nil {
		return nil, err
	}
	return r, nil
}

func startWithPipes(m *Model, backend Backend, in io.WriteCloser, out io.ReadCloser, cancel context.CancelFunc) (*Renderer, error) {
	if cancel == nil {
		cancel = func() {}
	}
	if backend == "" {
		backend = m.EffectiveBackend()
	}
	r := &Renderer{
		backend: backend,
		Model:   m,
		cancel:  cancel,
		in:      in,
		out:     out,
	}
	if err := r.handshake(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Renderer) handshake() error {
	timer := time.AfterFunc(45*time.Second, r.cancel)
	defer timer.Stop()
	err := binary.Write(r.in, binary.LittleEndian, uint32(len(r.Model.data)))
	if err == nil {
		_, err = r.in.Write(r.Model.data)
	}
	var magic [4]byte
	if err == nil {
		_, err = io.ReadFull(r.out, magic[:])
	}
	if err == nil {
		switch string(magic[:]) {
		case "DZI7":
			r.ProtocolVersion = 7
			r.geometry = true
			r.pick = true
		case "DZI6":
			r.ProtocolVersion = 6
			r.geometry = true
			r.pick = true
		case "DZI5":
			r.ProtocolVersion = 5
			r.geometry = true
			r.pick = true
		case "DZI4":
			r.ProtocolVersion = 4
			r.geometry = true
			r.pick = true
		case "DZI3":
			r.ProtocolVersion = 3
			r.pick = true
		case "DZI2":
			r.ProtocolVersion = 2
		default:
			err = fmt.Errorf("Inochi2D runtime version mismatch: %q", string(magic[:]))
		}
	}
	if err == nil {
		err = binary.Read(r.out, binary.LittleEndian, &r.Bounds)
	}
	if err != nil {
		return r.fail(err)
	}
	b := r.Bounds
	if !(b[2] > b[0] && b[3] > b[1]) {
		return r.fail(errors.New("model has no visible bounds"))
	}
	return nil
}
func (r *Renderer) fail(err error) error {
	if r.cancel != nil {
		r.cancel()
	}
	r.Close()
	return fmt.Errorf("Inochi2D(%s): %w · %.1000s", r.Backend(), err, strings.TrimSpace(r.log.String()))
}

// ProcessID allows resource accounting for the dedicated SDK process.
func (r *Renderer) ProcessID() int {
	if r.cmd == nil || r.cmd.Process == nil {
		return 0
	}
	return r.cmd.Process.Pid
}
func (r *Renderer) Close() {
	if r.closed {
		return
	}
	r.closed = true
	if r.in != nil {
		_ = r.in.Close()
	}
	if r.cmd != nil {
		timer := time.AfterFunc(2*time.Second, r.cancel)
		_ = r.cmd.Wait()
		timer.Stop()
	} else if r.out != nil {
		_ = r.out.Close()
	}
	if r.cancel != nil {
		r.cancel()
	}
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
	return r.renderFrame(context.Background(), f)
}

// RenderWithDeforms renders a frame while injecting optional additive
// per-vertex deformation overrides between puppet.update() and puppet.draw().
// If overrides is non-empty and the connected runtime only speaks DZI4 or
// older, RenderWithDeforms returns a clear error requesting a sidecar rebuild.
func (r *Renderer) RenderWithDeforms(ctx context.Context, f Frame, overrides []VertexOverride) (*image.RGBA, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(overrides) > 0 {
		f.DeformOverrides = overrides
	}
	return r.renderFrame(ctx, f)
}

func (r *Renderer) renderFrame(ctx context.Context, f Frame) (*image.RGBA, error) {
	return r.renderFrameInto(ctx, f, nil)
}

// Step advances parameters and physics by one frame without reading pixels back.
// On DZI7+ runtimes, OpenGL draw, glReadPixels, PostFX, and pipe transfer are
// skipped completely. Older DZI2..DZI6 runtimes fall back cleanly by rendering
// into a reusable discard buffer.
func (r *Renderer) Step(ctx context.Context, f Frame) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if r.SupportsSkipReadback() {
		_, err := r.sendFrame(ctx, f, true, nil)
		return err
	}
	if r.discard == nil || r.discard.Bounds().Dx() != f.Width || r.discard.Bounds().Dy() != f.Height {
		r.discard = image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	}
	_, err := r.renderFrameInto(ctx, f, r.discard)
	return err
}

func (r *Renderer) renderFrameInto(ctx context.Context, f Frame, dst *image.RGBA) (*image.RGBA, error) {
	return r.sendFrame(ctx, f, false, dst)
}

func (r *Renderer) sendFrame(ctx context.Context, f Frame, skipReadback bool, dst *image.RGBA) (*image.RGBA, error) {
	if r.closed {
		return nil, errors.New("renderer closed")
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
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
		flags |= frameFlagDrivers
	}
	if f.Reset {
		flags |= frameFlagReset
	}
	if len(f.DeformOverrides) > 0 {
		if r.ProtocolVersion < 5 {
			return nil, fmt.Errorf(
				"live vertex overrides require DZI5 runtime (connected %s runtime speaks DZI%d); rebuild %s",
				r.Backend(), r.ProtocolVersion, sidecarBinaryName(r.Backend()),
			)
		}
		if len(f.DeformOverrides) > 65536 {
			return nil, errors.New("too many vertex override entries")
		}
		for i, ov := range f.DeformOverrides {
			if len(ov.Deltas) > 1<<20 {
				return nil, fmt.Errorf("vertex override %d exceeds maximum vertex count", i)
			}
			for j, d := range ov.Deltas {
				if math.IsNaN(float64(d[0])) || math.IsInf(float64(d[0]), 0) || math.IsNaN(float64(d[1])) || math.IsInf(float64(d[1]), 0) {
					return nil, fmt.Errorf("non-finite vertex override delta on part #%d vertex %d", ov.PartUUID, j)
				}
			}
		}
		flags |= frameFlagDeformOverrides
	}
	if len(f.NodeOverrides) > 0 {
		if r.ProtocolVersion < 6 {
			return nil, fmt.Errorf(
				"live node overrides require DZI6 runtime (connected %s runtime speaks DZI%d); rebuild %s",
				r.Backend(), r.ProtocolVersion, sidecarBinaryName(r.Backend()),
			)
		}
		if len(f.NodeOverrides) > 65536 {
			return nil, errors.New("too many node override entries")
		}
		for i, ov := range f.NodeOverrides {
			for j, v := range ov.toWireVals() {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					return nil, fmt.Errorf("non-finite node override %d (node #%d) field[%d]", i, ov.UUID, j)
				}
			}
		}
		flags |= frameFlagNodeOverrides
	}
	if f.PostFX != nil && !skipReadback {
		if r.ProtocolVersion < 6 {
			return nil, fmt.Errorf(
				"DZI6 post-FX requires DZI6 runtime (connected %s runtime speaks DZI%d); rebuild %s",
				r.Backend(), r.ProtocolVersion, sidecarBinaryName(r.Backend()),
			)
		}
		if err := f.PostFX.validate(); err != nil {
			return nil, err
		}
		flags |= frameFlagPostFX
	}
	if skipReadback {
		flags |= frameFlagSkipReadback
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
	if flags&frameFlagDeformOverrides != 0 {
		binary.Write(&buf, binary.LittleEndian, uint32(len(f.DeformOverrides)))
		for _, ov := range f.DeformOverrides {
			binary.Write(&buf, binary.LittleEndian, ov.PartUUID)
			binary.Write(&buf, binary.LittleEndian, uint32(len(ov.Deltas)))
			if len(ov.Deltas) > 0 {
				binary.Write(&buf, binary.LittleEndian, ov.Deltas)
			}
		}
	}
	if flags&frameFlagNodeOverrides != 0 {
		binary.Write(&buf, binary.LittleEndian, uint32(len(f.NodeOverrides)))
		for _, ov := range f.NodeOverrides {
			binary.Write(&buf, binary.LittleEndian, ov.UUID)
			binary.Write(&buf, binary.LittleEndian, ov.Mask)
			vals := ov.toWireVals()
			binary.Write(&buf, binary.LittleEndian, vals)
		}
	}
	if flags&frameFlagPostFX != 0 {
		fxVals := f.PostFX.toWireArray()
		binary.Write(&buf, binary.LittleEndian, fxVals)
	}
	if ctx != nil && ctx.Done() != nil && r.cancel != nil {
		stopCtx := context.AfterFunc(ctx, r.cancel)
		defer stopCtx()
	}
	timer := time.AfterFunc(20*time.Second, r.cancel)
	defer timer.Stop()
	if _, err := r.in.Write(buf.Bytes()); err != nil {
		return nil, r.fail(err)
	}
	if skipReadback {
		var ack uint32
		if err := binary.Read(r.out, binary.LittleEndian, &ack); err != nil {
			return nil, r.fail(err)
		}
		if ack != skipReadbackAck {
			return nil, r.fail(fmt.Errorf("unexpected skip-readback ack: 0x%08x", ack))
		}
		return nil, nil
	}
	need := f.Width * f.Height * 4
	img := dst
	if img == nil || img.Bounds().Dx() != f.Width || img.Bounds().Dy() != f.Height || len(img.Pix) < need {
		img = image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	}
	if _, err := io.ReadFull(r.out, img.Pix[:need]); err != nil {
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
