//go:build windows && amd64

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type measurement struct {
	Mode       string  `json:"mode"`
	Seconds    float64 `json:"seconds"`
	Frames     int     `json:"frames"`
	FPS        float64 `json:"fps"`
	CPU        float64 `json:"cpu_one_core_percent"`
	Private    uint64  `json:"private_bytes_end"`
	WorkingSet uint64  `json:"working_set_bytes_end"`
}
type counters struct {
	Size, Faults                                                                          uint32
	PeakWS, WS, PeakPaged, Paged, PeakNonPaged, NonPaged, PageFile, PeakPageFile, Private uintptr
}

func snapshot(handles []windows.Handle) (float64, uint64, uint64, error) {
	var secs float64
	var priv, ws uint64
	for _, handle := range handles {
		var start, end, k, u windows.Filetime
		if err := windows.GetProcessTimes(handle, &start, &end, &k, &u); err != nil {
			return 0, 0, 0, err
		}
		secs += (float64(uint64(k.HighDateTime)<<32|uint64(k.LowDateTime)) + float64(uint64(u.HighDateTime)<<32|uint64(u.LowDateTime))) * 1e-7
		var stats counters
		stats.Size = uint32(unsafe.Sizeof(stats))
		if ok, _, err := kernel.NewProc("K32GetProcessMemoryInfo").Call(uintptr(handle), uintptr(unsafe.Pointer(&stats)), uintptr(stats.Size)); ok == 0 {
			return 0, 0, 0, err
		}
		priv += uint64(stats.Private)
		ws += uint64(stats.WS)
	}
	return secs, priv, ws, nil
}

func profileWindow(h *host) ([]measurement, error) {
	child, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, uint32(h.renderer.ProcessID()))
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(child)
	handles := []windows.Handle{windows.CurrentProcess(), child}
	var results []measurement
	h.follow = false
	h.pin()
	user.NewProc("ShowWindow").Call(h.hwnd, 4)
	h.schedule()
	peek := user.NewProc("PeekMessageW")
	wait := user.NewProc("MsgWaitForMultipleObjectsEx")
	for _, mode := range []string{"warmup", "idle", "interaction", "hidden", "resume"} {
		if mode == "hidden" || mode == "resume" {
			h.toggleVisible()
		}
		visible, _, _ := user.NewProc("IsWindowVisible").Call(h.hwnd)
		if (visible == 0) != (mode == "hidden") {
			return nil, fmt.Errorf("visibility mismatch: %s", mode)
		}
		cpu, _, _, err := snapshot(handles)
		if err != nil {
			return nil, err
		}
		duration := 4 * time.Second
		if mode == "warmup" || mode == "resume" {
			duration = time.Second
		}
		start, count, next := time.Now(), h.frames, time.Now()
		for time.Since(start) < duration {
			if mode == "interaction" && time.Now().After(next) {
				h.command(1)
				next = next.Add(850 * time.Millisecond)
			}
			wait.Call(0, 0, 100, 0x04ff, 4)
			for range 32 {
				var ev msg
				ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&ev)), 0, 0, 0, 1)
				if ok == 0 {
					break
				}
				if ev.Message == 0x12 {
					return nil, fmt.Errorf("unexpected quit: %v", h.err)
				}
				dispatch.Call(uintptr(unsafe.Pointer(&ev)))
			}
		}
		elapsed := time.Since(start).Seconds()
		after, priv, ws, err := snapshot(handles)
		if err != nil {
			return nil, err
		}
		frames := h.frames - count
		if (frames == 0) != (mode == "hidden") {
			return nil, fmt.Errorf("frame scheduling mismatch: %s=%d", mode, frames)
		}
		if mode != "warmup" {
			results = append(results, measurement{mode, elapsed, frames, float64(frames) / elapsed, (after - cpu) * 100 / elapsed, priv, ws})
		}
	}
	return results, nil
}

// Opt in explicitly, use a separate Win32 desktop without changing the user's
// input desktop. The renderer process and host are both included in CPU/memory.
func TestPetResources(t *testing.T) {
	path := os.Getenv("DEZIROBROSO_PET_PROFILE_MODEL")
	if path == "" {
		t.Skip("provide DEZIROBROSO_PET_PROFILE_MODEL to profile the native window")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	tid := windows.GetCurrentThreadId()
	old, _, _ := user.NewProc("GetThreadDesktop").Call(uintptr(tid))
	name := utf(fmt.Sprintf("DezirobrosoPetTest_%d_%d", os.Getpid(), tid))
	desktop, _, e := user.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x1ff, 0)
	runtime.KeepAlive(name)
	if desktop == 0 {
		t.Fatal(e)
	}
	defer user.NewProc("CloseDesktop").Call(desktop)
	setter := user.NewProc("SetThreadDesktop")
	if ok, _, err := setter.Call(desktop); ok == 0 {
		t.Fatal(err)
	}
	defer setter.Call(old)
	var rows []measurement
	profile := func(h *host) error {
		var err error
		rows, err = profileWindow(h)
		return err
	}
	if err := run(path, 360, profile, "", "", 0, 0, false, "", false); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(map[string]any{"model": path, "viewport": []int{324, 360}, "scope": "Go test host + SDK child, private Win32 desktop, visible layered window, no shell or real mouse input", "measurements": rows}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	t.Log(string(data))
	if out := os.Getenv("DEZIROBROSO_PET_PROFILE_TRACE"); out != "" {
		f, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write(data); e != nil {
			f.Close()
			t.Fatal(e)
		}
		if e = f.Close(); e != nil {
			t.Fatal(e)
		}
	}
}
