//go:build windows && amd64

package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"dezirobroso/internal/pet"
)

type placement struct {
	Pos    pt
	Height int32
	DPI    int32 `json:",omitempty"`
	Still  bool  `json:",omitempty"` // autonomous walking switched off
	Float  bool  `json:",omitempty"` // falling after a release switched off
}

func stateFile(path string) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "dezirobroso", "pets", fmt.Sprintf("%x.json", sha256.Sum256([]byte(abs))))
}

func (h *host) loadPlacement(path string, explicitSize bool) {
	data, err := os.ReadFile(path)
	var saved placement
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Height < 180 || saved.Height > 900 {
		return
	}
	h.walk, h.fall = !saved.Still, !saved.Float
	size := h.size
	if !explicitSize {
		size = pt{saved.Height * 9 / 10, saved.Height}
	}
	center := pt{saved.Pos.X + size.X/2, saved.Pos.Y + size.Y/2}
	if area, ok := workArea(center); ok {
		h.pos, h.size = fitWorkArea(saved.Pos, size, area), size
		if !explicitSize && validDPI(saved.DPI) {
			h.baseHeight, h.baseDPI = size.Y, saved.DPI
		}
	}
}

func (h *host) savePlacement(path string) {
	if path == "" || os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	data, _ := json.Marshal(placement{Pos: h.pos, Height: h.size.Y, DPI: h.dpi, Still: !h.walk, Float: !h.fall})
	_ = os.WriteFile(path, data, 0600)
}

// Keep the foot position when changing scale. Allocate first so that a
// failed allocation leaves the previous surface intact.
func (h *host) resize(height int32) error {
	height = max(180, min(900, height))
	if err := h.resizeSurface(height); err != nil {
		return err
	}
	h.baseHeight, h.baseDPI = h.size.Y, h.dpi
	h.recoverPosition = true
	return h.tick()
}

func (h *host) resizeSurface(height int32) error {
	if height == h.size.Y {
		return nil
	}
	next := host{size: pt{height * 9 / 10, height}, pad: h.pad}
	if err := next.surface(); err != nil {
		next.release()
		return err
	}
	h.release()
	if h.size.X > 0 && h.size.Y > 0 {
		// Keep the grabbed point on the same part of the pet.
		h.grab = pt{h.grab.X * next.size.X / h.size.X, h.grab.Y * next.size.Y / h.size.Y}
	}
	h.pos, h.at = scalePosition(h.pos, h.at, h.down, h.size, next.size, h.held)
	h.size, h.dc, h.dib, h.old, h.pix, h.frame = next.size, next.dc, next.dib, next.old, next.pix, nil
	return nil
}

func validDPI(d int32) bool { return d >= 48 && d <= 960 }

func windowDPI(win uintptr) int32 {
	get := user.NewProc("GetDpiForWindow")
	if get.Find() == nil {
		d, _, _ := get.Call(win)
		if validDPI(int32(d)) {
			return int32(d)
		}
	}
	return 96
}

func workArea(center pt) (rect, bool) {
	monitor, _, _ := user.NewProc("MonitorFromPoint").Call(uintptr(uint32(center.X))|uintptr(uint32(center.Y))<<32, 2)
	var info struct {
		Size          uint32
		Monitor, Work rect
		Flags         uint32
	}
	info.Size = uint32(unsafe.Sizeof(info))
	ok, _, _ := user.NewProc("GetMonitorInfoW").Call(monitor, uintptr(unsafe.Pointer(&info)))
	a := info.Work
	return a, ok != 0 && a.R > a.L && a.B > a.T
}

func fitWorkArea(pos, size pt, area rect) pt {
	return pt{max(area.L, min(area.R-size.X, pos.X)), max(area.T, min(area.B-size.Y, pos.Y))}
}

// The pet can stand on the top edges of ordinary visible windows. The list is
// rebuilt a few times a second, so a window that opens, moves or closes
// changes where the pet lands. The callback is created once because Windows
// hands out a limited number of them.
// petWindow is a window the pet may stand on or hide behind.
type petWindow struct {
	win uintptr
	r   rect
}

var (
	platformList []pet.Platform
	platformWins []petWindow
	platformSelf uintptr
	platformArea rect
	platformCB   = syscall.NewCallback(platformProc)

	enumWindows = user.NewProc("EnumWindows")
	visibleWin  = user.NewProc("IsWindowVisible")
	iconicWin   = user.NewProc("IsIconic")
	windowRect  = user.NewProc("GetWindowRect")
	dwmAttr     = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
)

const (
	dwmExtendedFrameBounds = 9
	dwmCloaked             = 14
	wsExToolWindow         = 0x80
)

func platformProc(win, _ uintptr) uintptr {
	if win == platformSelf {
		return 1
	}
	if v, _, _ := visibleWin.Call(win); v == 0 {
		return 1
	}
	if v, _, _ := iconicWin.Call(win); v != 0 {
		return 1
	}
	if style, _, _ := user.NewProc("GetWindowLongPtrW").Call(win, ^uintptr(19)); style&wsExToolWindow != 0 {
		return 1
	}
	var cloaked uint32
	if r, _, _ := dwmAttr.Call(win, dwmCloaked, uintptr(unsafe.Pointer(&cloaked)), 4); r == 0 && cloaked != 0 {
		return 1
	}
	var r rect
	// The extended frame bounds skip the invisible shadow border, so the pet
	// stands on the visible edge and not a few pixels above it.
	if res, _, _ := dwmAttr.Call(win, dwmExtendedFrameBounds, uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); res != 0 {
		if ok, _, _ := windowRect.Call(win, uintptr(unsafe.Pointer(&r))); ok == 0 {
			return 1
		}
	}
	// A window that covers the whole work area would put the pet on the top
	// edge of the screen, which reads as a glitch rather than a window.
	if r.T <= platformArea.T+2 || r.B-r.T < 40 || r.R-r.L < 120 {
		return 1
	}
	platformList = append(platformList, pet.Platform{Left: float64(r.L), Right: float64(r.R), Top: float64(r.T)})
	platformWins = append(platformWins, petWindow{win: win, r: r})
	return 1
}

// Walking the window list twice a second costs more than the pet needs, so
// the host listens for windows appearing, disappearing and moving and only
// rebuilds the list when one of those happened. A slow sweep every two
// seconds covers anything the hook missed.
var (
	platformDirty = true
	platformHook  uintptr
	platformEvent = syscall.NewCallback(func(hook, event, win, idObject, idChild, thread, at uintptr) uintptr {
		if idObject == objIDWindow && idChild == 0 {
			platformDirty = true
		}
		return 0
	})
	setWinEventHook   = user.NewProc("SetWinEventHook")
	unhookWinEvent    = user.NewProc("UnhookWinEvent")
)

const (
	eventObjectCreate         = 0x8000
	eventObjectLocationChange = 0x800B
	objIDWindow               = 0
	winEventOutOfContext      = 0x0000
	winEventSkipOwnProcess    = 0x0002
)

// watchWindows starts the notification. It reports whether the hook exists,
// so the host can lean on the sweep alone when it does not.
func (h *host) watchWindows() bool {
	platformHook, _, _ = setWinEventHook.Call(eventObjectCreate, eventObjectLocationChange, 0,
		platformEvent, 0, 0, winEventOutOfContext|winEventSkipOwnProcess)
	return platformHook != 0
}

func (h *host) unwatchWindows() {
	if platformHook != 0 {
		unhookWinEvent.Call(platformHook)
		platformHook = 0
	}
}

// platforms lists the window tops the pet may stand on.
func (h *host) platforms(area rect) []pet.Platform {
	platformSelf, platformArea = h.hwnd, area
	platformList = platformList[:0]
	platformWins = platformWins[:0]
	enumWindows.Call(platformCB, 0)
	return platformList
}

func scalePosition(pos, at, down, old, next pt, held bool) (pt, pt) {
	if !held {
		return pt{pos.X + old.X/2 - next.X/2, pos.Y + old.Y - next.Y}, at
	}
	// Keep the grabbed texture location below the cursor, including on
	// monitors with negative coordinates. Rebase later drag deltas too.
	x, y := down.X-at.X, down.Y-at.Y
	dx, dy := x-(x*next.X+old.X/2)/old.X, y-(y*next.Y+old.Y/2)/old.Y
	return pt{pos.X + dx, pos.Y + dy}, pt{at.X + dx, at.Y + dy}
}

func scaledHeight(base, from, to int32) int32 {
	if !validDPI(from) || !validDPI(to) {
		return base
	}
	return max(180, min(900, (base*to+from/2)/from))
}

// Recreate the DIB on the next visible frame. A DPI notification may
// arrive synchronously from SetWindowPos or UpdateLayeredWindow.
func (h *host) applyLayout() error {
	if validDPI(h.pendingDPI) {
		d := h.pendingDPI
		h.pendingDPI = 0
		if err := h.resizeSurface(scaledHeight(h.baseHeight, h.baseDPI, d)); err != nil {
			return err
		}
		h.dpi = d
		h.recoverPosition = true
	}
	if h.recoverPosition && !h.held {
		s := h.surfaceSize()
		center := pt{h.pos.X + s.X/2, h.pos.Y + s.Y/2}
		if area, ok := workArea(center); ok {
			h.pos = fitWorkArea(h.pos, s, area)
		}
		h.recoverPosition = false
	}
	return nil
}

const trayEvent = 0x8001

// NOTIFYICONDATAW v2 through the tooltip. cbSize uses the v1-compatible
// prefix ending at the first 64 UTF-16 characters of szTip.
type trayIcon struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [64]uint16
}

func (h *host) tray(op uintptr) bool {
	icon, _, _ := user.NewProc("LoadIconW").Call(0, 32512)
	n := trayIcon{Window: h.hwnd, ID: 1, Flags: 7, Callback: trayEvent, Icon: icon}
	n.Size = uint32(unsafe.Sizeof(n))
	copy(n.Tip[:], syscall.StringToUTF16("Dezirobroso · 桌宠"))
	ok, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("Shell_NotifyIconW").Call(op, uintptr(unsafe.Pointer(&n)))
	return ok != 0
}

// A single outstanding frame avoids both WM_TIMER rounding (33 ms can
// become 47 ms) and accumulating a queue when rendering is slow.
// Only the window thread accesses the host. Ignore already posted callbacks
// after a visibility, session, or cadence change.
const frameEvent = 0x8000 + 71

func (h *host) stopFrame() {
	h.generation++
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
}

func (h *host) schedule() {
	h.stopFrame()
	if h.hidden || h.suspended || h.locked {
		return
	}
	period := time.Second / 30
	if h.asleep {
		period = time.Second / 10
	}
	win, generation := h.hwnd, h.generation
	h.timer = time.AfterFunc(period, func() {
		postMessage.Call(win, frameEvent, generation, 0)
	})
}

func (h *host) toggleVisible() {
	h.hidden = !h.hidden
	if h.hidden {
		user.NewProc("ShowWindow").Call(h.hwnd, 0)
	} else {
		h.last = time.Time{}
		h.pin()
		user.NewProc("ShowWindow").Call(h.hwnd, 4)
	}
	h.schedule()
}
