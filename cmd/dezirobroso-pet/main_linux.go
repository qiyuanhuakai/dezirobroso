//go:build linux && cgo

package main

/*
#cgo LDFLAGS: -lX11 -lXext -lXrender
#include "x11_linux.h"
*/
import "C"
import (
	"context"
	"flag"
	"fmt"
	"os"
	"runtime"
	"time"
	"unsafe"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pet"
	"dezirobroso/internal/petpack"
)

func play() error {
	events := flag.Bool("events", false, "log interaction events to standard error")
	size := flag.Int("size", 360, "window height in pixels (180..900)")
	input := flag.String("input", "", "optional looping pose or tracking JSON")
	osf := flag.Int("osf", 0, "optional loopback OpenSeeFace UDP port (face ID 0)")
	port := flag.Int("osc", 0, "optional loopback UDP port for VMC and OSC")
	demo := flag.String("demo", "", "write a deterministic take without opening a window")
	flag.Parse()
	if flag.NArg() != 1 || !petpack.IsModel(flag.Arg(0)) || *size < 180 || *size > 900 {
		return fmt.Errorf("usage: dezirobroso-pet [-size 360] [-input take.json] [-osc PORT] [-osf PORT] MODEL.dzpet|MODEL.inp|MODEL.inx")
	}
	model, err := petpack.Load(flag.Arg(0))
	if err != nil {
		return err
	}
	mix, err := pet.NewMixer(model, model.DesktopRoles)
	if err != nil {
		return err
	}
	if *input != "" {
		t, e := inochi.ReadTimeline(*input)
		if e != nil {
			return e
		}
		if e = mix.Track(t); e != nil {
			return e
		}
	}
	if *demo != "" {
		if *port != 0 || *osf != 0 {
			return fmt.Errorf("live input is disabled for a deterministic demo")
		}
		return mix.Demo(*demo)
	}
	if *port != 0 || *osf != 0 {
		err = mix.Connect(*port, *osf)
		if err != nil {
			return err
		}
		defer mix.Disconnect()
	}
	win := C.pet_open(C.int(*size))
	if win == nil {
		return fmt.Errorf("need X11, a 32-bit ARGB visual, XRender and SHAPE 1.1")
	}
	defer C.pet_close(win)
	renderer, err := inochi.Start(context.Background(), model)
	if err != nil {
		return err
	}
	defer renderer.Close()
	fmt.Fprintf(os.Stderr, "X11 ARGB32 composited=%v, left click to greet, drag to move, wheel to resize, right click to rest, middle click to exit\n", win.composited != 0)
	start := time.Now()
	last, next := start, start
	var tap time.Time
	first := C.int(1)
	asleep := false
	carried, wasHeld := false, false
	lastX, lastY := 0, 0
	for {
		flags := C.pet_events(win, C.int(max(0, (time.Until(next)+time.Millisecond-1).Milliseconds())))
		if flags&C.PET_QUIT != 0 {
			return nil
		}
		now := time.Now()
		if flags&C.PET_TAP != 0 {
			if err := mix.Tap(renderer, int(win.dx), int(win.dy)); err != nil {
				return err
			}
			tap = now
			asleep = false
			if *events {
				fmt.Fprintln(os.Stderr, "event=tap asleep=false")
			}
		}
		if flags&C.PET_REST != 0 {
			asleep = !asleep
			if *events {
				fmt.Fprintf(os.Stderr, "event=rest asleep=%t\n", asleep)
			}
		}
		h := int(win.height)
		if flags&C.PET_GROW != 0 {
			h = min(900, h+36)
		}
		if flags&C.PET_SHRINK != 0 {
			h = max(180, h-36)
		}
		if h != int(win.height) && C.pet_size(win, C.int(h)) == 0 {
			return fmt.Errorf("could not resize ARGB surface")
		}
		if flags == 0 && now.Before(next) {
			continue
		}
		dt := max(.001, now.Sub(last).Seconds())
		last = now
		next = now.Add(time.Second / 30)
		if asleep && dt < .12 {
			next = now.Add(time.Second / 15)
		}
		// Carrying starts once the pointer really drags and ends on release.
		held := win.held != 0
		if held && win.moved != 0 && !carried {
			carried, asleep = true, false
			mix.Grab()
		}
		if !held && wasHeld && carried {
			carried = false
			// Without gravity the Linux pet lands where it was let go.
			mix.Land()
		}
		wasHeld = held
		vx, vy := 0., 0.
		if carried && dt < .25 {
			vx = float64(int(win.x)-lastX) / dt / float64(win.width)
			vy = float64(int(win.y)-lastY) / dt / float64(win.height)
		}
		lastX, lastY = int(win.x), int(win.y)
		x, y := 0., 0.
		if !held {
			x = pet.Clamp((float64(win.pointerX)/float64(win.width) - .5) * .95)
			y = pet.Clamp((float64(win.pointerY)/float64(win.height) - .31) * .85)
			if started, err := mix.Rub(renderer, int(win.pointerX), int(win.pointerY), int(win.width), dt); err != nil {
				return err
			} else if started {
				asleep = false
			}
		}
		pose := mix.Drive(now.Sub(start).Seconds(), dt, pet.Drive{Tap: now.Sub(tap).Seconds(), X: x, Y: y, Sleep: asleep, VX: vx, VY: vy})
		img, e := renderer.Render(inochi.Frame{Width: int(win.width), Height: h, Pose: pose, Delta: float32(min(.08, dt)), Zoom: .94, Reset: first != 0 || dt > .25})
		if e != nil {
			return e
		}
		C.pet_blit(win, (*C.uchar)(unsafe.Pointer(&img.Pix[0])), first)
		first = 0
	}
}
func main() {
	runtime.LockOSThread()
	if err := play(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
