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
	pad, grab, lastPos                   pt
	pix                                  []byte
	frame                                *image.RGBA
	swing                                pet.Swing
	wander                               pet.Wander
	start, last, tap                     time.Time
	mixer                                pet.Mixer
	held, drag, asleep, pinned, follow   bool
	walk, fall, dropped, dbl             bool
	usePlatforms                         bool
	dualMode                             *pet.DualModeController
	peekWin, peekPinned                 uintptr
	peekEdge                             int
	blank                                int
	zoomTo, home                         int32

	renderer   *inochi.Renderer
	err        error
	frames     int
	timer      *time.Timer
	generation uintptr
}

// surfaceSize is the layered window size: the pet frame plus the transparent
// border that lets a carried body swing without being clipped.
func (h *host) surfaceSize() pt { return pt{h.size.X + 2*h.pad.X, h.size.Y + 2*h.pad.Y} }

func (h *host) surface() error {
	h.dc, _, _ = gdi.NewProc("CreateCompatibleDC").Call(0)
	if h.dc == 0 {
		return errors.New("CreateCompatibleDC failed")
	}
	s := h.surfaceSize()
	b := header{Size: 40, Width: s.X, Height: -s.Y, Planes: 1, Bits: 32}
	var data *byte
	h.dib, _, _ = gdi.NewProc("CreateDIBSection").Call(h.dc, uintptr(unsafe.Pointer(&b)), 0, uintptr(unsafe.Pointer(&data)), 0, 0)
	if data == nil || h.dib == 0 {
		return errors.New("CreateDIBSection failed")
	}
	h.old, _, _ = gdi.NewProc("SelectObject").Call(h.dc, h.dib)
	h.pix = unsafe.Slice(data, int(s.X*s.Y)*4)
	h.frame = nil
	return nil
}

// reallocate rebuilds the surface for the current size and border.
func (h *host) reallocate() error {
	next := host{size: h.size, pad: h.pad}
	if err := next.surface(); err != nil {
		next.release()
		return err
	}
	h.release()
	h.dc, h.dib, h.old, h.pix, h.frame = next.dc, next.dib, next.old, next.pix, nil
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
	if len(img.Pix) != len(h.pix) {
		return errors.New("frame does not match the window surface")
	}
	for i := 0; i < len(h.pix); i += 4 {
		if img.Pix[i+3] < 10 {
			clear(h.pix[i : i+4])
			continue
		}
		h.pix[i], h.pix[i+1], h.pix[i+2], h.pix[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], img.Pix[i+3]
	}
	origin := pt{}
	blend := [4]byte{0, 0, 255, 1}
	s := h.surfaceSize()
	ok, _, e := update.Call(h.hwnd, 0, uintptr(unsafe.Pointer(&h.pos)), uintptr(unsafe.Pointer(&s)), h.dc, uintptr(unsafe.Pointer(&origin)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	if ok == 0 {
		return fmt.Errorf("UpdateLayeredWindow: %w", e)
	}
	return nil
}

// beginHold grows the surface around the pet so the body can swing, and
// keeps the grabbed point under the cursor. The pet keeps its own size.
func (h *host) beginHold() error {
	h.asleep = false
	h.mixer.Grab()
	// The pointer position inside the pet frame, measured before the border
	// changes. A second grab during the settle of the first one keeps the pet
	// where it is on screen.
	grab := pt{h.down.X - h.at.X - h.pad.X, h.down.Y - h.at.Y - h.pad.Y}
	next := pt{h.size.X / 2, h.size.Y / 2}
	h.pos = pt{h.pos.X + h.pad.X - next.X, h.pos.Y + h.pad.Y - next.Y}
	h.pad, h.grab = next, grab
	if err := h.reallocate(); err != nil {
		return err
	}
	h.at, h.lastPos, h.recoverPosition = h.pos, h.pos, false
	h.schedule()
	return nil
}

// endHold restores the plain window once the released body hangs still.
func (h *host) endHold() error {
	h.pos = pt{h.pos.X + h.pad.X, h.pos.Y + h.pad.Y}
	h.pad = pt{}
	if err := h.reallocate(); err != nil {
		return err
	}
	h.recoverPosition = true
	return nil
}

// roam reports whether the pet may move on its own at all.
func (h *host) roam() bool { return h.walk || h.fall }

// onFloor reports whether the pet already rests on the work area floor.
func (h *host) onFloor() bool {
	area, ok := workArea(pt{h.pos.X + h.size.X/2, h.pos.Y + h.size.Y/2})
	return ok && h.pos.Y+h.pad.Y+h.size.Y >= area.B-1
}

// placeWander hands the pet frame and the work area to the wander, which
// works in the coordinates of the pet frame inside the padded window.
func (h *host) placeWander() bool {
	area, ok := workArea(pt{h.pos.X + h.size.X/2, h.pos.Y + h.size.Y/2})
	if !ok {
		return false
	}
	w := &h.wander
	w.Width, w.Height, w.Float = float64(h.size.X), float64(h.size.Y), !h.fall
	w.SetBounds(float64(area.L), float64(area.R), float64(area.B))
	// The pet may climb either screen edge up to the top of the work area.
	w.Climb, w.Top = true, float64(area.T)
	w.Place(float64(h.pos.X+h.pad.X), float64(h.pos.Y+h.pad.Y))
	// The list only changes when a window does: the hook marks it dirty and a
	// slow sweep catches what the hook missed. While windows keep moving the
	// list is rebuilt at most ten times a second.
	if h.usePlatforms && h.frames%3 == 0 && (platformDirty || h.frames%60 == 0) {
		platformDirty = false
		w.SetPlatforms(h.platforms(area))
	}
	return true
}

// roamStep lets the pet fall, land and stroll.
func (h *host) roamStep(dt float64) error {
	if !h.placeWander() {
		return nil
	}
	w := &h.wander
	w.Period = h.mixer.WalkPeriod(w.Direction, w.Float)
	if w.Mode == pet.Climbing && h.mixer.CanClimb() {
		w.Period = h.mixer.ClimbPeriod(w.ClimbSide)
	}
	w.Stride, w.Travel = h.mixer.WalkMotion(w.Direction, w.Float)
	landed, blinked := w.Step(dt, false, h.walk && h.mixer.CanWalk())
	if blinked {
		h.mixer.Blink()
		// The pet is gone for two frames, then pops in where it landed.
		h.blank = 2
	}
	switch {
	case landed:
		h.mixer.Land()
	case w.Mode == pet.Falling:
		if !h.mixer.Hanging() {
			h.mixer.Fall()
		}
	case w.Mode == pet.Walking:
		h.mixer.WalkPhase(w.Direction, w.Phase, w.Float)
	case w.Mode == pet.Climbing:
		// The pet faces the edge it is on and reaches up it; models without a
		// climbing loop keep cycling their legs.
		h.mixer.ClimbPhase(w.ClimbSide, w.Phase)
	default:
		h.mixer.Halt()
	}
	next := pt{int32(w.X) - h.pad.X, int32(w.Y) - h.pad.Y}
	if next == h.pos {
		return nil
	}
	h.pos = next
	user.NewProc("SetWindowPos").Call(h.hwnd, 0, uintptr(h.pos.X), uintptr(h.pos.Y), 0, 0, 0x15)
	return nil
}

// zoom asks for a size and lets the frames ease towards it, so the wheel and
// the menu resize the pet smoothly instead of one notch at a time.
func (h *host) zoom(height int32) {
	h.zoomTo = max(180, min(900, height))
	h.schedule()
}

// zoomStep moves the surface a third of the way to the requested size. It
// keeps the feet where they are and leaves the last step to the next frame.
func (h *host) zoomStep() error {
	if h.zoomTo <= 0 || h.held {
		return nil
	}
	next := h.zoomTo
	if d := h.zoomTo - h.size.Y; d > 3 || d < -3 {
		next = h.size.Y + d/3
	} else {
		h.zoomTo = 0
	}
	if next == h.size.Y {
		return nil
	}
	if err := h.resizeSurface(next); err != nil {
		return err
	}
	h.baseHeight, h.baseDPI = h.size.Y, h.dpi
	h.recoverPosition = true
	return nil
}

// peekTarget reports the window the pet was dropped into and the edge it
// should peek from: the nearest of the bottom, left and right edges.
func (h *host) peekTarget() (uintptr, int) {
	cx := h.pos.X + h.pad.X + h.size.X/2
	cy := h.pos.Y + h.pad.Y + h.size.Y/2
	for _, w := range platformWins {
		if cx <= w.r.L || cx >= w.r.R || cy <= w.r.T || cy >= w.r.B {
			continue
		}
		edge, best := 1, w.r.B-cy
		if left := cx - w.r.L; left < best {
			edge, best = 2, left
		}
		if right := w.r.R - cx; right < best {
			edge, best = 3, right
		}
		return w.win, edge
	}
	return 0, 0
}

// enterPeek hides the pet in a window and moves it to the edge it peeks
// from. From the bottom the pet stays in front and only its head shows,
// sitting on the bottom edge as if it were inside the window. From a side it
// goes behind the window and leans out past the edge, so the window covers
// the half that stays in.
func (h *host) enterPeek(win uintptr, edge int) {
	var r rect
	for _, w := range platformWins {
		if w.win == win {
			r = w.r
		}
	}
	h.peekWin, h.peekEdge = win, edge
	if edge == 1 {
		h.pos.Y = r.B - h.size.Y*38/100
	} else {
		h.peekPinned = 0
		if h.pinned {
			h.peekPinned = 1
		}
		h.pinned = false
		h.pin()
		// The bottom of the z-order is the one placement that is certain to
		// be behind the window the pet hides in.
		user.NewProc("SetWindowPos").Call(h.hwnd, 1, 0, 0, 0, 0, 0x13)
		if edge == 2 {
			h.pos.X = r.L - h.size.X*65/100
		} else {
			h.pos.X = r.R - h.size.X*35/100
		}
	}
	// Never off screen, and no walking or blinking away from the spot.
	if area, ok := workArea(pt{h.pos.X + h.size.X/2, h.pos.Y + h.size.Y/2}); ok {
		h.pos = fitWorkArea(h.pos, h.size, area)
	}
	h.at = h.pos
	h.wander.Interrupt(4)
}

// leavePeek puts the pet back in front of everything.
func (h *host) leavePeek() {
	if h.peekWin == 0 {
		return
	}
	h.peekWin, h.peekEdge = 0, 0
	h.pinned = h.peekPinned != 0
	h.pin()
	h.recoverPosition = true
}

func (h *host) tick() error {
	if err := h.zoomStep(); err != nil {
		return err
	}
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
		x = pet.Clamp((float64(cur.X-h.pos.X-h.pad.X)/float64(h.size.X) - .5) * .95)
		y = pet.Clamp((float64(cur.Y-h.pos.Y-h.pad.Y)/float64(h.size.Y) - .31) * .85)
	}
	// Pointer velocity in window sizes per second drives the carried body.
	vx, vy := 0., 0.
	if h.held && h.drag && dt < .25 {
		vx = float64(h.pos.X-h.lastPos.X) / dt / float64(h.size.X)
		vy = float64(h.pos.Y-h.lastPos.Y) / dt / float64(h.size.Y)
	}
	h.lastPos = h.pos
	h.swing.Step(dt, vx, h.held && h.drag)
	if !h.held && h.pad != (pt{}) && h.swing.Settled() {
		if err := h.endHold(); err != nil {
			return err
		}
	}
	if h.dropped {
		// The pointer let go. A pet dropped inside a window hides behind it
		// and peeks out; a pet that will fall keeps hanging until it lands;
		// one that stays in the air just settles.
		h.dropped = false
		peeking := false
		if h.fall {
			if win, edge := h.peekTarget(); win != 0 {
				h.enterPeek(win, edge)
				h.mixer.Let()
				peeking = true
			}
		}
		if !peeking {
			falling := false
			if h.roam() && h.fall && h.placeWander() {
				h.wander.Release()
				falling = h.wander.Mode == pet.Falling
			}
			switch {
			case falling:
			case h.fall:
				// Released onto a window top or onto the floor: it has landed.
				h.mixer.Land()
			default:
				h.mixer.Let()
			}
		}
	}
	if !h.held && h.roam() && !h.asleep && h.peekWin == 0 {
		if err := h.roamStep(dt); err != nil {
			return err
		}
	} else if !h.held {
		// A resting pet, or one whose roaming is switched off, stops walking.
		h.mixer.Halt()
	}
	if !h.held {
		// Rubbing the pet without a button plays its stroke response.
		lx, ly := int(cur.X-h.pos.X-h.pad.X), int(cur.Y-h.pos.Y-h.pad.Y)
		if lx >= 0 && ly >= 0 && lx < int(h.size.X) && ly < int(h.size.Y) {
			started, err := h.mixer.Rub(h.renderer, lx, ly, int(h.size.X), dt)
			if err != nil {
				return err
			}
			if started && h.asleep {
				h.asleep = false
				h.schedule()
			}
		}
	}
	elapsed := now.Sub(h.tap).Seconds()
	peek := 0.
	if h.peekWin != 0 && h.peekEdge == 1 {
		peek = 1
	}
	pose := h.mixer.Drive(t, dt, pet.Drive{
		Tap: elapsed, X: x, Y: y, Sleep: h.asleep, VX: vx, VY: vy, Peek: peek,
		Env: &pet.EnvContext{
			CursorNorm:           [2]float64{x, y},
			WindowEdgeHeightNorm: peek,
			Climbing:             h.peekWin != 0 && h.peekEdge != 1,
		},
	})
	var img *image.RGBA
	var err error
	if h.dualMode != nil && h.dualMode.Mode == pet.ModePixelSprite && h.dualMode.HasPixelScene() {
		stateName := "idle"
		dir := 1
		switch {
		case h.held:
			stateName = "hold"
		case h.asleep:
			stateName = "sleep"
		case h.mixer.Walking():
			stateName = "walk"
		case elapsed >= 0 && elapsed < 1.2:
			stateName = "tap"
		}
		if x < -0.15 {
			dir = -1
		}
		img = h.dualMode.RenderPixelFrame(stateName, t, dir, int(h.size.X), int(h.size.Y))
	}
	if img == nil {
		f := inochi.Frame{Width: int(h.size.X), Height: int(h.size.Y), Zoom: .94, Delta: float32(min(.08, dt)), Pose: pose, Reset: dt > .25}
		img, err = h.renderer.Render(f)
		if err != nil {
			return err
		}
	}
	s := h.surfaceSize()
	if h.frame == nil || h.frame.Rect.Dx() != int(s.X) || h.frame.Rect.Dy() != int(s.Y) {
		h.frame = image.NewRGBA(image.Rect(0, 0, int(s.X), int(s.Y)))
	}
	h.swing.Origin = image.Point{X: int(h.pad.X), Y: int(h.pad.Y)}
	h.swing.Pivot = image.Point{X: int(h.grab.X + h.pad.X), Y: int(h.grab.Y + h.pad.Y)}
	if h.blank > 0 {
		h.blank--
		clear(h.frame.Pix)
	} else {
		h.swing.Draw(h.frame, img)
	}
	h.frames++
	return h.present(h.frame)
}
func (h *host) menu() {
	m, _, _ := user.NewProc("CreatePopupMenu").Call()
	defer user.NewProc("DestroyMenu").Call(m)
	// Every item carries its own command id, so inserting one can never
	// shift the meaning of the others.
	items := []struct {
		id      uintptr
		label   string
		checked bool
	}{
		{1, "打招呼", false}, {2, "休息", h.asleep}, {3, "视线跟随", h.follow}, {4, "保持置顶", h.pinned},
		{5, "退出桌宠", false}, {6, "放大", false}, {7, "缩小", false}, {8, "自主走动", h.walk}, {9, "松手下落", h.fall},
		{11, "重置大小", false},
	}
	if h.dualMode != nil && h.dualMode.HasPixelScene() {
		items = append(items, struct {
			id      uintptr
			label   string
			checked bool
		}{12, "切换像素省电模式", h.dualMode.Mode == pet.ModePixelSprite})
	}
	if h.hasTray {
		items = append(items, struct {
			id      uintptr
			label   string
			checked bool
		}{10, "隐藏到托盘", h.hidden})
	}
	for _, item := range items {
		var flags uintptr
		if item.checked {
			flags = 8
		}
		s := utf(item.label)
		user.NewProc("AppendMenuW").Call(m, flags, item.id, uintptr(unsafe.Pointer(s)))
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
		h.wander.Interrupt(4)
		h.mixer.Halt()
	case 2:
		h.asleep = !h.asleep
	case 3:
		h.follow = !h.follow
	case 4:
		h.pinned = !h.pinned
		h.pin()
	case 6, 7:
		step := max(12, h.size.Y/10)
		if id == 7 {
			step = -step
		}
		h.zoom(h.size.Y + step)
	case 11:
		h.zoom(h.home)
	case 12:
		if h.dualMode != nil {
			h.dualMode.ToggleMode()
		}
	case 8:
		h.walk = !h.walk
		if !h.walk {
			h.wander.Interrupt(2)
		}
	case 9:
		h.fall = !h.fall
		if h.fall && !h.held {
			h.dropped = true
		}
	case 10:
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

func (h *host) move(cur pt) error {
	dx, dy := cur.X-h.down.X, cur.Y-h.down.Y
	if !h.drag && dx*dx+dy*dy <= 16 {
		return nil
	}
	if !h.drag {
		h.drag = true
		if err := h.beginHold(); err != nil {
			return err
		}
	}
	h.pos = pt{h.at.X + dx, h.at.Y + dy}
	user.NewProc("SetWindowPos").Call(h.hwnd, 0, uintptr(h.pos.X), uintptr(h.pos.Y), 0, 0, 0x15)
	return nil
}
func (h *host) proc(win, m, w, l uintptr) uintptr {
	if m != 0 && m == h.taskbarCreated {
		h.hasTray = h.tray(0)
	if h.usePlatforms {
		h.watchWindows()
		defer h.unwatchWindows()
	}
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
	case 0x20a: // WM_MOUSEWHEEL
		if !h.held {
			if delta := int32(int16(w >> 16)); delta != 0 {
				base := h.zoomTo
				if base == 0 {
					base = h.size.Y
				}
				// A notch is a share of the current size, so the pet grows
				// evenly from small to large.
				step := int32(float64(base) * .08 * float64(delta) / 120)
				if step == 0 {
					step = 1
					if delta < 0 {
						step = -1
					}
				}
				h.zoom(base + step)
			}
		}
	case 0x21:
		return 3 // MA_NOACTIVATE
	case 0x84:
		s := h.surfaceSize()
		x, y := int32(int16(l))-h.pos.X, int32(int16(l>>16))-h.pos.Y
		if x < 0 || x >= s.X || y < 0 || y >= s.Y || len(h.pix) == 0 || h.pix[(y*s.X+x)*4+3] == 0 {
			return ^uintptr(0)
		}
		return 1
	case 0x201:
		h.leavePeek()
		h.held = true
		h.drag = false
		h.at = h.pos
		getCursor.Call(uintptr(unsafe.Pointer(&h.down)))
		user.NewProc("SetCapture").Call(win)
	case 0x200:
		if h.held {
			var c pt
			getCursor.Call(uintptr(unsafe.Pointer(&c)))
			if err := h.move(c); err != nil {
				h.err = err
				destroy.Call(win)
			}
		}
	case 0x203: // WM_LBUTTONDBLCLK
		h.leavePeek()
		// A double click puts the pet to sleep or wakes it; the click that
		// ends it must not also play a tap reaction.
		h.dbl = true
		h.asleep = !h.asleep
		h.schedule()
	case 0x208: // WM_MBUTTONUP
		h.command(1)
	case 0x202:
		if h.held {
			h.held = false
			if h.drag {
				h.dropped = true
				// A roaming pet keeps itself inside the work area.
				h.recoverPosition = !h.roam()
			}
			user.NewProc("ReleaseCapture").Call()
			if !h.drag {
				h.command(1)
				x, y := h.swing.Unproject(int(h.down.X-h.at.X), int(h.down.Y-h.at.Y))
				if err := h.mixer.Tap(h.renderer, x, y); err != nil {
					h.err = err
					destroy.Call(win)
				}
			}
		}
		// The second press of a double click never set held, so the flag is
		// cleared here whether or not this release ended a drag.
		h.dbl = false
	case 0x215:
		if h.held && h.drag {
			h.dropped = true
		}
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
	s := h.surfaceSize()
	for i, want := range map[int]uintptr{solid: 1, empty: ^uintptr(0)} {
		x, y := h.pos.X+int32(i)%s.X, h.pos.Y+int32(i)/s.X
		hit, _, _ := user.NewProc("SendMessageW").Call(h.hwnd, 0x84, 0, uintptr(uint16(x))|uintptr(uint16(y))<<16)
		if hit != want {
			return fmt.Errorf("hit test %d got %x want %x", i, hit, want)
		}
	}
	h.at = h.pos
	if err := h.move(pt{1, 2}); err != nil {
		return err
	}
	if h.drag {
		return errors.New("click slop")
	}
	origin := h.pos
	if err := h.move(pt{-18, -12}); err != nil {
		return err
	}
	if !h.drag || h.pos.X != h.at.X-18 || h.pos.Y != h.at.Y-12 {
		return errors.New("drag failed")
	}
	if h.pad == (pt{}) || h.surfaceSize() != (pt{h.size.X * 2, h.size.Y * 2}) {
		return errors.New("grab did not grow the surface")
	}
	if err := h.tick(); err != nil {
		return err
	}
	h.held = true
	h.proc(h.hwnd, 0x202, 0, 0)
	if h.held {
		return errors.New("release ignored")
	}
	for range 120 {
		h.swing.Step(1./30, 0, false)
	}
	if err := h.tick(); err != nil {
		return err
	}
	if h.pad != (pt{}) || h.surfaceSize() != h.size || h.pos != (pt{origin.X - 18, origin.Y - 12}) {
		return fmt.Errorf("released pet did not return to its window: pad=%v pos=%v", h.pad, h.pos)
	}
	// A released pet falls to the work area floor on its own.
	h.fall, h.walk = true, false
	if err := h.fallCheck(); err != nil {
		return err
	}
	h.fall = false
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
	// A window top is a surface: the pet falls onto it instead of the floor.
	area, ok := workArea(pt{h.pos.X + h.size.X/2, h.pos.Y + h.size.Y/2})
	if !ok {
		return errors.New("no work area for the window check")
	}
	// Start near the top of the work area so the window top below the pet is
	// always above the floor, whatever the screen height is.
	h.pos = pt{h.pos.X, area.T + 40}
	want := h.pos.Y + h.size.Y + 120
	h.wander.SetPlatforms([]pet.Platform{{
		Left:  float64(h.pos.X - 200),
		Right: float64(h.pos.X + h.size.X + 200),
		Top:   float64(want),
	}})
	h.fall, h.walk = true, false
	h.dropped = true
	for range 120 {
		h.last = time.Now().Add(-33 * time.Millisecond)
		if err := h.tick(); err != nil {
			return err
		}
		if h.pos.Y+h.size.Y == want {
			break
		}
	}
	if h.pos.Y+h.size.Y != want {
		return fmt.Errorf("the pet did not land on the window top: %d want %d", h.pos.Y+h.size.Y, want)
	}
	h.wander.SetPlatforms(nil)
	// The wheel and the menu ease the pet to a new size and settle there.
	start := h.size.Y
	h.zoom(start + 60)
	for range 60 {
		h.last = time.Now().Add(-33 * time.Millisecond)
		if err := h.tick(); err != nil {
			return err
		}
	}
	if h.size.Y != start+60 || h.zoomTo != 0 {
		return fmt.Errorf("zoom did not settle: size=%d want=%d zoomTo=%d", h.size.Y, start+60, h.zoomTo)
	}
	h.command(11)
	for range 60 {
		h.last = time.Now().Add(-33 * time.Millisecond)
		if err := h.tick(); err != nil {
			return err
		}
	}
	if h.size.Y != h.home {
		return fmt.Errorf("reset size failed: size=%d want=%d", h.size.Y, h.home)
	}
	fmt.Printf("PASS layered-window alpha-hit drag rest wake zoom frames=%d size=%dx%d\n", h.frames, h.size.X, h.size.Y)
	return nil
}

// fallCheck releases the pet above the floor and runs frames at a fixed step
// until it lands, then confirms that the window rests on the floor.
func (h *host) fallCheck() error {
	area, ok := workArea(pt{h.pos.X + h.size.X/2, h.pos.Y + h.size.Y/2})
	if !ok {
		return errors.New("no work area for the fall check")
	}
	h.pos = pt{h.pos.X, area.B - h.size.Y - 120}
	h.dropped = true
	for range 120 {
		h.last = time.Now().Add(-33 * time.Millisecond)
		if err := h.tick(); err != nil {
			return err
		}
		if h.pos.Y+h.size.Y == area.B {
			return nil
		}
	}
	return fmt.Errorf("pet did not come to rest on the floor: %d want %d", h.pos.Y+h.size.Y, area.B)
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
func run(path string, height int, verify func(*host) error, demo, input string, port, cameraPort int, windows bool, pixelScene string, pixelMode bool) error {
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
	mix.EnvIK = pet.NewEnvIKDriver(nil)
	dm := pet.NewDualModeController()
	if pixelScene != "" {
		if err := dm.LoadPixelScene(pixelScene); err != nil {
			return fmt.Errorf("load pixel scene: %w", err)
		}
		if pixelMode {
			dm.SetMode(pet.ModePixelSprite)
		}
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
	h := &host{mixer: mix, renderer: r, size: pt{int32(height * 9 / 10), int32(height)}, pinned: true, follow: true, walk: !test, fall: !test, usePlatforms: windows && !test, dualMode: dm, wander: pet.NewWander(time.Now().UnixNano())}
	h.pos = pt{area.R - h.size.X - 16, area.B - h.size.Y - 8}
	h.home = h.size.Y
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
		h.home = h.size.Y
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
	if h.usePlatforms {
		h.watchWindows()
		defer h.unwatchWindows()
	}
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
	windows := flag.Bool("windows", false, "let the pet stand on and hide behind other windows (off: it only uses the floor)")
	port := flag.Int("osc", 0, "optional loopback UDP port for VMC head, blendshapes and OSC lip input")
	pixelScene := flag.String("pixel-scene", "", "optional pixelcompile scene directory for dual-mode low-overhead sprite rendering")
	pixelMode := flag.Bool("pixel-mode", false, "start desktop pet in low-overhead pixel sprite mode (requires -pixel-scene)")
	flag.Parse()
	var verify func(*host) error
	if *test {
		verify = selfTest
	}
	if err := run(flag.Arg(0), *size, verify, *demo, *input, *port, *osf, *windows, *pixelScene, *pixelMode); err != nil {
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
