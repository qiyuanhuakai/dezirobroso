//go:build windows && amd64

// Windows desktop host for user-selected Inochi2D models. Optional loopback tracking.
package main

import (
	"bytes"
	"context"
	"dezirobroso/internal/pet"
	"dezirobroso/internal/petpack"
	"errors"
	"flag"
	"fmt"
	"image"

	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"dezirobroso/internal/inochi"
)

var (
	user        = syscall.NewLazyDLL("user32.dll")
	gdi         = syscall.NewLazyDLL("gdi32.dll")
	kernel      = syscall.NewLazyDLL("kernel32.dll")
	getCursor   = user.NewProc("GetCursorPos")
	update      = user.NewProc("UpdateLayeredWindow")
	dispatch    = user.NewProc("DispatchMessageW")
	def         = user.NewProc("DefWindowProcW")
	getMsg      = user.NewProc("GetMessageW")
	postMessage = user.NewProc("PostMessageW")
	destroy     = user.NewProc("DestroyWindow")
)

func utf(s string) *uint16 { p, _ := syscall.UTF16PtrFromString(s); return p }

type pt struct{ X, Y int32 }
type rect struct{ L, T, R, B int32 }
type class struct {
	Size, Style                   uint32
	Proc                          uintptr
	Extra, WindowExtra            int32
	Instance, Icon, Cursor, Brush uintptr
	Menu, Name                    *uint16
	SmallIcon                     uintptr
}
type msg struct {
	Window  uintptr
	Message uint32
	W, L    uintptr
	Time    uint32
	Point   pt
	Private uint32
}
type header struct {
	Size               uint32
	Width, Height      int32
	Planes, Bits       uint16
	Compression, Bytes uint32
	X, Y               int32
	Used, Important    uint32
}

type filePicker struct {
	Size                           uint32
	Owner, Instance                uintptr
	Filter, Custom                 *uint16
	MaxCustom, Index               uint32
	File                           *uint16
	MaxFile                        uint32
	Title                          *uint16
	MaxTitle                       uint32
	Initial, Caption               *uint16
	Flags                          uint32
	Offset, Extension              uint16
	Suffix                         *uint16
	Data, Hook, Template, Reserved uintptr
	Reserved2, FlagsEx             uint32
}

func pick() string {
	buf := make([]uint16, 32768)
	filter, _ := syscall.UTF16FromString("Dezirobroso (*.dzpet, *.inp, *.inx)")
	filter = append(filter, '*', '.', 'd', 'z', 'p', 'e', 't', ';', '*', '.', 'i', 'n', 'p', ';', '*', '.', 'i', 'n', 'x', 0, 0)
	f := filePicker{Filter: &filter[0], Index: 1, File: &buf[0], MaxFile: uint32(len(buf)), Caption: utf("选择桌宠模型 · Inochi2D"), Flags: 0x80000 | 0x1000 | 0x800 | 8}
	f.Size = uint32(unsafe.Sizeof(f))
	ok, _, _ := syscall.NewLazyDLL("comdlg32.dll").NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&f)))
	runtime.KeepAlive(f)
	if ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

type host struct {
	dpi, pendingDPI, baseHeight, baseDPI int32
	recoverPosition                      bool
	hidden, suspended, locked, hasTray   bool
	taskbarCreated                       uintptr
	hwnd, dc, dib, old                   uintptr
	pos, size, down, at                  pt
	pix                                  []byte
	start, last, tap                     time.Time
	mixer                                pet.Mixer
	held, drag, asleep, pinned, follow   bool

	renderer   *inochi.Renderer
	err        error
	frames     int
	timer      *time.Timer
	generation uintptr
}

func (h *host) surface() error {
	h.dc, _, _ = gdi.NewProc("CreateCompatibleDC").Call(0)
	if h.dc == 0 {
		return errors.New("CreateCompatibleDC failed")
	}
	b := header{Size: 40, Width: h.size.X, Height: -h.size.Y, Planes: 1, Bits: 32}
	var data *byte
	h.dib, _, _ = gdi.NewProc("CreateDIBSection").Call(h.dc, uintptr(unsafe.Pointer(&b)), 0, uintptr(unsafe.Pointer(&data)), 0, 0)
	if data == nil || h.dib == 0 {
		return errors.New("CreateDIBSection failed")
	}
	h.old, _, _ = gdi.NewProc("SelectObject").Call(h.dc, h.dib)
	h.pix = unsafe.Slice(data, int(h.size.X*h.size.Y)*4)
	return nil
}
func (h *host) release() {
	if h.dib != 0 {
		gdi.NewProc("SelectObject").Call(h.dc, h.old)
		gdi.NewProc("DeleteObject").Call(h.dib)
	}
	if h.dc != 0 {
		gdi.NewProc("DeleteDC").Call(h.dc)
	}
}
func (h *host) present(img *image.RGBA) error {
	// UpdateLayeredWindow expects a top-down premultiplied BGRA DIB.
	for i := 0; i < len(h.pix); i += 4 {
		if img.Pix[i+3] < 10 {
			clear(h.pix[i : i+4])
			continue
		}
		h.pix[i], h.pix[i+1], h.pix[i+2], h.pix[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], img.Pix[i+3]
	}
	origin := pt{}
	blend := [4]byte{0, 0, 255, 1}
	ok, _, e := update.Call(h.hwnd, 0, uintptr(unsafe.Pointer(&h.pos)), uintptr(unsafe.Pointer(&h.size)), h.dc, uintptr(unsafe.Pointer(&origin)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	if ok == 0 {
		return fmt.Errorf("UpdateLayeredWindow: %w", e)
	}
	return nil
}
func (h *host) tick() error {
	if err := h.applyLayout(); err != nil {
		return err
	}
	now := time.Now()
	t := now.Sub(h.start).Seconds()
	dt := max(.001, now.Sub(h.last).Seconds())
	h.last = now
	var cur pt
	getCursor.Call(uintptr(unsafe.Pointer(&cur)))
	x, y := 0., 0.
	if h.follow && !h.held {
		x = pet.Clamp((float64(cur.X-h.pos.X)/float64(h.size.X) - .5) * .95)
		y = pet.Clamp((float64(cur.Y-h.pos.Y)/float64(h.size.Y) - .31) * .85)
	}
	elapsed := now.Sub(h.tap).Seconds()
	pose := h.mixer.Step(t, dt, elapsed, x, y, h.asleep)
	f := inochi.Frame{Width: int(h.size.X), Height: int(h.size.Y), Zoom: .94, Delta: float32(min(.08, dt)), Pose: pose, Reset: dt > .25}
	img, err := h.renderer.Render(f)
	if err != nil {
		return err
	}
	h.frames++
	return h.present(img)
}
func (h *host) menu() {
	m, _, _ := user.NewProc("CreatePopupMenu").Call()
	defer user.NewProc("DestroyMenu").Call(m)
	items := []struct {
		label   string
		checked bool
	}{{"打招呼", false}, {"休息", h.asleep}, {"视线跟随", h.follow}, {"保持置顶", h.pinned}, {"退出桌宠", false}, {"放大", false}, {"缩小", false}}
	if h.hasTray {
		items = append(items, struct {
			label   string
			checked bool
		}{"隐藏到托盘", h.hidden})
	}
	for i, item := range items {
		var flags uintptr
		if item.checked {
			flags = 8
		}
		s := utf(item.label)
		user.NewProc("AppendMenuW").Call(m, flags, uintptr(i+1), uintptr(unsafe.Pointer(s)))
		runtime.KeepAlive(s)
	}
	var cur pt
	getCursor.Call(uintptr(unsafe.Pointer(&cur)))
	id, _, _ := user.NewProc("TrackPopupMenu").Call(m, 0x102, uintptr(cur.X), uintptr(cur.Y), 0, h.hwnd, 0, 0)
	h.command(id)
}
func (h *host) command(id uintptr) {
	switch id {
	case 1:
		h.asleep = false
		h.tap = time.Now()
		h.mixer.Tap(nil, 0, 0)
	case 2:
		h.asleep = !h.asleep
	case 3:
		h.follow = !h.follow
	case 4:
		h.pinned = !h.pinned
		h.pin()
	case 6, 7:
		step := int32(36)
		if id == 7 {
			step = -step
		}
		if h.err = h.resize(h.size.Y + step); h.err != nil {
			destroy.Call(h.hwnd)
			return
		}
	case 8:
		h.toggleVisible()
		return
	case 5:
		destroy.Call(h.hwnd)
		return
	}
	h.schedule()
}
func (h *host) pin() {
	z := ^uintptr(0)
	if !h.pinned {
		z--
	}
	user.NewProc("SetWindowPos").Call(h.hwnd, z, 0, 0, 0, 0, 0x13)
}

func (h *host) move(cur pt) {
	dx, dy := cur.X-h.down.X, cur.Y-h.down.Y
	if !h.drag && dx*dx+dy*dy <= 16 {
		return
	}
	h.drag = true
	h.pos = pt{h.at.X + dx, h.at.Y + dy}
	user.NewProc("SetWindowPos").Call(h.hwnd, 0, uintptr(h.pos.X), uintptr(h.pos.Y), 0, 0, 0x15)
}
func (h *host) proc(win, m, w, l uintptr) uintptr {
	if m != 0 && m == h.taskbarCreated {
		h.hasTray = h.tray(0)
		if !h.hasTray && h.hidden {
			h.toggleVisible()
		}
		return 0
	}
	switch m {
	case 0x02e0: // WM_DPICHANGED
		if d := int32(w & 0xffff); validDPI(d) {
			h.pendingDPI = d
		}
	case 0x007e, 0x001a: // WM_DISPLAYCHANGE, WM_SETTINGCHANGE
		h.recoverPosition = true
	case trayEvent:
		switch l {
		case 0x202:
			h.toggleVisible()
		case 0x205:
			user.NewProc("SetForegroundWindow").Call(win)
			h.menu()
			user.NewProc("PostMessageW").Call(win, 0, 0, 0)
		}
	case 0x2b1: // WM_WTSSESSION_CHANGE
		if w == 7 || w == 8 {
			h.locked = w == 7
			h.last = time.Time{}
			h.schedule()
		}
	case 0x218: // WM_POWERBROADCAST
		if w == 4 || w == 7 || w == 18 {
			h.suspended = w == 4
			h.last = time.Time{}
			h.schedule()
		}
		return 1
	case 0x20a:
		if !h.held {
			if int16(w>>16) > 0 {
				h.command(6)
			} else {
				h.command(7)
			}
		}
	case 0x21:
		return 3 // MA_NOACTIVATE
	case 0x84:
		x, y := int32(int16(l))-h.pos.X, int32(int16(l>>16))-h.pos.Y
		if x < 0 || x >= h.size.X || y < 0 || y >= h.size.Y || len(h.pix) == 0 || h.pix[(y*h.size.X+x)*4+3] == 0 {
			return ^uintptr(0)
		}
		return 1
	case 0x201:
		h.held = true
		h.drag = false
		h.at = h.pos
		getCursor.Call(uintptr(unsafe.Pointer(&h.down)))
		user.NewProc("SetCapture").Call(win)
	case 0x200:
		if h.held {
			var c pt
			getCursor.Call(uintptr(unsafe.Pointer(&c)))
			h.move(c)
		}
	case 0x202:
		if h.held {
			h.held = false
			if h.drag {
				h.recoverPosition = true
			}
			user.NewProc("ReleaseCapture").Call()
			if !h.drag {
				h.command(1)
				if err := h.mixer.Tap(h.renderer, int(h.down.X-h.at.X), int(h.down.Y-h.at.Y)); err != nil {
					h.err = err
					destroy.Call(win)
				}
			}
		}
	case 0x215:
		h.held = false
	case 0x205:
		h.menu()
	case frameEvent:
		if w != h.generation || h.hidden || h.suspended || h.locked {
			return 0
		}
		h.schedule()
		if h.err = h.tick(); h.err != nil {
			destroy.Call(win)
		}
	case 0x10:
		destroy.Call(win)
	case 2:
		h.stopFrame()
		if h.hasTray {
			h.tray(2)
		}
		user.NewProc("PostQuitMessage").Call(0)
	default:
		r, _, _ := def.Call(win, m, w, l)
		return r
	}
	return 0
}

func (h *host) check() error {
	solid, empty := -1, -1
	for i := 3; i < len(h.pix); i += 4 {
		if h.pix[i] > 127 {
			solid = i / 4
		}
		if h.pix[i] == 0 {
			empty = i / 4
		}
	}
	if solid < 0 || empty < 0 {
		return errors.New("need transparent and visible pixels")
	}
	for i, want := range map[int]uintptr{solid: 1, empty: ^uintptr(0)} {
		x, y := h.pos.X+int32(i)%h.size.X, h.pos.Y+int32(i)/h.size.X
		hit, _, _ := user.NewProc("SendMessageW").Call(h.hwnd, 0x84, 0, uintptr(uint16(x))|uintptr(uint16(y))<<16)
		if hit != want {
			return fmt.Errorf("hit test %d got %x want %x", i, hit, want)
		}
	}
	h.at = h.pos
	h.move(pt{1, 2})
	if h.drag {
		return errors.New("click slop")
	}
	h.move(pt{-18, -12})
	if !h.drag || h.pos.X != h.at.X-18 || h.pos.Y != h.at.Y-12 {
		return errors.New("drag failed")
	}
	h.command(3)
	h.command(2)
	if h.follow || !h.asleep {
		return errors.New("rest failed")
	}
	if err := h.tick(); err != nil {
		return err
	}
	before := append([]byte(nil), h.pix...)
	h.command(1)
	h.tap = time.Now().Add(-500 * time.Millisecond)
	if err := h.tick(); err != nil {
		return err
	}
	if h.asleep || bytes.Equal(before, h.pix) {
		return errors.New("wake animation failed")
	}
	fmt.Printf("PASS layered-window alpha-hit drag rest wake frames=%d size=%dx%d\n", h.frames, h.size.X, h.size.Y)
	return nil
}
func selfTest(h *host) error {
	win := h.hwnd
	var err error
	if err = h.check(); err != nil {
		return err
	}
	original := h.size.Y
	if err = h.resize(original + 36); err != nil {
		return err
	}
	if err = h.resize(original); err != nil {
		return err
	}
	h.proc(win, 0x2b1, 7, 0)
	frames := h.frames
	h.proc(win, frameEvent, h.generation, 0)
	if h.frames != frames {
		return errors.New("locked window rendered a frame")
	}
	h.proc(win, 0x2b1, 8, 0)
	fmt.Println("PASS resize lock resume")
	// Exercise the message path and DIB replacement without changing the
	// user's monitor configuration. Defer relayout while suspended.
	actual := h.dpi
	h.proc(win, 0x218, 4, 0)
	h.proc(win, 0x02e0, 144|144<<16, 0)
	h.proc(win, frameEvent, h.generation, 0)
	if h.frames != frames || h.size.Y != original {
		return errors.New("suspended layout rendered a frame")
	}
	h.proc(win, 0x218, 18, 0)
	h.proc(win, frameEvent, h.generation, 0)
	if h.err != nil {
		return h.err
	}
	if h.size.Y != scaledHeight(original, actual, 144) || len(h.pix) != int(h.size.X*h.size.Y*4) {
		return errors.New("DPI surface mismatch")
	}
	h.pos = pt{-100000, -100000}
	h.proc(win, 0x007e, 0, 0)
	h.proc(win, 0x02e0, uintptr(actual), 0)
	h.proc(win, frameEvent, h.generation, 0)
	if h.err != nil {
		return h.err
	}
	area, ok := workArea(h.pos)
	if !ok || h.size.Y != original || h.pos != fitWorkArea(h.pos, h.size, area) {
		return errors.New("off-screen recovery failed")
	}
	fmt.Println("PASS simulated DPI display-change suspend resume")
	return nil
}
func run(path string, height int, verify func(*host) error, demo, input string, port, cameraPort int) error {
	test := verify != nil
	if path == "" {
		if test || demo != "" {
			return errors.New("selftest needs a .dzpet, .inp or .inx file")
		}
		path = pick()
		if path == "" {
			return nil
		}
	}
	var model *inochi.Model
	var roles map[string]string
	var err error
	switch strings.ToLower(filepath.Ext(path)) {
	case ".inp", ".inx":
		model, err = inochi.Open(path)
	case ".dzpet":
		model, roles, err = petpack.Open(path)
	default:
		return errors.New("请选择 .dzpet、.inp 或 .inx 模型")
	}
	if err != nil {
		return err
	}
	mix, err := pet.NewMixer(model, roles)
	if err != nil {
		return err
	}
	if input != "" {
		take, err := inochi.ReadTimeline(input)
		if err != nil {
			return err
		}
		if err = mix.Track(take); err != nil {
			return err
		}
	}
	if port != 0 || cameraPort != 0 {
		if demo != "" || test {
			return errors.New("live input is disabled for deterministic demo and selftest")
		}
		err = mix.Connect(port, cameraPort)
		if err != nil {
			return err
		}
		defer mix.Disconnect()
	}
	if demo != "" {
		return mix.Demo(demo)
	}
	r, err := inochi.Start(context.Background(), model)
	if err != nil {
		return err
	}
	defer r.Close()
	var area rect
	ok, _, e := user.NewProc("SystemParametersInfoW").Call(0x30, 0, uintptr(unsafe.Pointer(&area)), 0)
	if ok == 0 {
		return fmt.Errorf("SystemParametersInfoW: %w", e)
	}
	height = min(max(180, height), 900, int(area.B-area.T))
	h := &host{mixer: mix, renderer: r, size: pt{int32(height * 9 / 10), int32(height)}, pinned: true, follow: true}
	h.pos = pt{area.R - h.size.X - 16, area.B - h.size.Y - 8}
	if !test {
		state := stateFile(path)
		explicit := false
		flag.Visit(func(f *flag.Flag) {
			if f.Name == "size" {
				explicit = true
			}
		})
		h.loadPlacement(state, explicit)
		defer h.savePlacement(state)
	}
	defer h.release()
	if err = h.surface(); err != nil {
		return err
	}
	inst, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	cursor, _, _ := user.NewProc("LoadCursorW").Call(0, 32512)
	c := class{Instance: inst, Proc: syscall.NewCallback(h.proc), Name: utf("DezirobrosoPet"), Cursor: cursor}
	c.Size = uint32(unsafe.Sizeof(c))
	atom, _, e := user.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&c)))
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW: %w", e)
	}
	defer user.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(c.Name)), inst)
	title := utf("Dezirobroso · " + filepath.Base(path))
	win, _, e := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(c.Name)), uintptr(unsafe.Pointer(title)), 0x80000000, uintptr(h.pos.X), uintptr(h.pos.Y), uintptr(h.size.X), uintptr(h.size.Y), 0, 0, inst, 0)
	runtime.KeepAlive(title)
	runtime.KeepAlive(c)
	if win == 0 {
		return fmt.Errorf("CreateWindowExW class=%x inst=%x pos=%v size=%v: %w", atom, inst, h.pos, h.size, e)
	}
	h.hwnd = win
	h.dpi = windowDPI(win)
	if h.baseDPI == 0 {
		h.baseHeight, h.baseDPI = h.size.Y, h.dpi
	}
	h.pendingDPI = h.dpi
	// Set the layered, tool and no-activate styles after native window creation.
	const exStyle = 0x80000 | 0x80 | 0x8000000
	user.NewProc("SetWindowLongPtrW").Call(win, ^uintptr(19), exStyle)
	styles, _, _ := user.NewProc("GetWindowLongPtrW").Call(win, ^uintptr(19))
	if styles&exStyle != exStyle {
		destroy.Call(win)
		return errors.New("cannot enable desktop window styles")
	}
	h.start = time.Now()
	h.last = h.start
	if err = h.tick(); err != nil {
		destroy.Call(win)
		return err
	}
	if test {
		defer destroy.Call(win)
		return verify(h)
	}
	wts := syscall.NewLazyDLL("wtsapi32.dll")
	if ok, _, _ := wts.NewProc("WTSRegisterSessionNotification").Call(win, 0); ok != 0 {
		defer wts.NewProc("WTSUnRegisterSessionNotification").Call(win)
	}
	h.hasTray = h.tray(0)
	h.taskbarCreated, _, _ = user.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(utf("TaskbarCreated"))))
	h.pin()
	user.NewProc("ShowWindow").Call(win, 4)
	h.schedule()
	var ev msg
	for {
		code, _, e := getMsg.Call(uintptr(unsafe.Pointer(&ev)), 0, 0, 0)
		if int32(code) == -1 {
			return e
		}
		if code == 0 {
			break
		}
		dispatch.Call(uintptr(unsafe.Pointer(&ev)))
	}
	return h.err
}
func main() {
	runtime.LockOSThread()
	if set := user.NewProc("SetProcessDpiAwarenessContext"); set.Find() == nil {
		set.Call(^uintptr(3))
	} else {
		user.NewProc("SetProcessDPIAware").Call()
	}
	size := flag.Int("size", 360, "window height in pixels")
	test := flag.Bool("selftest", false, "run hidden window checks")
	input := flag.String("input", "", "optional looping pose or tracking JSON")
	demo := flag.String("demo", "", "save deterministic desktop poses as a timeline JSON")
	osf := flag.Int("osf", 0, "optional loopback OpenSeeFace UDP port (face ID 0)")
	port := flag.Int("osc", 0, "optional loopback UDP port for VMC head, blendshapes and OSC lip input")
	flag.Parse()
	var verify func(*host) error
	if *test {
		verify = selfTest
	}
	if err := run(flag.Arg(0), *size, verify, *demo, *input, *port, *osf); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if !*test && *demo == "" {
			body, title := utf(err.Error()), utf("Dezirobroso 桌宠")
			user.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(body)), uintptr(unsafe.Pointer(title)), 16)
			runtime.KeepAlive(body)
			runtime.KeepAlive(title)
		}
		os.Exit(1)
	}
}
