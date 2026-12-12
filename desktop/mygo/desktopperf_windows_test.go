//go:build desktopperf

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"runtime/metrics"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The native event loop needs the process's main goroutine.
func TestMain(m *testing.M) {
	if root := os.Getenv("DEZIROBROSO_STAGE_TEST"); root != "" {
		if err := measureStage(root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	project := os.Getenv("DEZIROBROSO_DESKTOP_PERF_PROJECT")
	if project == "" {
		os.Exit(m.Run())
	}
	if err := measureDesktop(project, os.Getenv("DEZIROBROSO_DESKTOP_PERF_TRACE")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

type desktopSample struct {
	Phase               string  `json:"phase"`
	Revision            string  `json:"revision"`
	Milliseconds        float64 `json:"milliseconds"`
	Digest              string  `json:"digest"`
	ReusedPixels        bool    `json:"reused_pixels"`
	SupersededAgeMillis float64 `json:"superseded_age_ms,omitempty"`
}

func measureDesktop(project, output string) error {
	if output == "" {
		return errors.New("DEZIROBROSO_DESKTOP_PERF_TRACE is required")
	}
	s := newStudio()
	observed := make(chan desktopSample, 1)
	runError := make(chan error, 1)
	finished := make(chan []desktopSample, 1)
	const ordinarySamples = 8
	sampleCount := ordinarySamples
	if os.Getenv("DEZIROBROSO_DESKTOP_PERF_SUPERSEDE") == "1" {
		sampleCount += 6
	}
	fail := func(err error) {
		select {
		case runError <- err:
		default:
		}
	}
	priorViews := make(map[string]*image.NRGBA)
	var wanted, phase string
	var started time.Time
	var size image.Point
	var superseding bool
	var supersededAge time.Duration
	appStart := time.Now()
	mygo.App.WhenReady(func() {
		mygo.Theme.SetSource(mygo.ThemeDark)
		window := mygo.NewWindow(mygo.WindowOptions{
			Title: "dezirobroso performance", Width: 1180, Height: 776, MinWidth: 960, MinHeight: 560,
			Content: ui.View(func() {
				s.view()
				ui.Watch(s.revisionUI.Get, func(_, _ int) {
					if superseding && s.frame.request.mode != "full" {
						fail(errors.New("a superseded view replaced the visible canvas"))
					}
					if wanted == "" || s.busy {
						return
					}
					if s.message != "" {
						fail(errors.New(s.message))
						wanted = ""
						return
					}
					f := s.frame
					if f == nil || f.snapshot.Revision.ID != wanted {
						return
					}
					result := desktopSample{
						Phase: phase, Revision: wanted, Milliseconds: float64(time.Since(started)) / float64(time.Millisecond),
						Digest: f.digest, ReusedPixels: f.image == priorViews[wanted],
						SupersededAgeMillis: float64(supersededAge) / float64(time.Millisecond),
					}
					size = f.image.Bounds().Size()
					priorViews[wanted] = f.image
					wanted = ""
					observed <- result
				})
			}),
		})
		s.window = window
		window.OnClosed(func() {
			s.shut = true
			s.cancel()
			close(s.jobs)
		})
		go s.worker(window)
		wanted, phase, started = "r001", "cold_open", appStart
		s.open(project, "r001")

		s.refresh()
		go func() {
			samples := make([]desktopSample, 0, sampleCount)
			defer func() {
				finished <- samples
				mygo.App.Quit()
			}()
			timer := time.NewTimer(35 * time.Second)
			defer timer.Stop()
			for i := range sampleCount {
				select {
				case result := <-observed:
					samples = append(samples, result)
				case err := <-runError:
					runError <- err
					return
				case <-timer.C:
					runError <- errors.New("timed out waiting for the native canvas")
					return
				}
				next := i + 1
				if next == sampleCount {
					break
				}
				time.Sleep(180 * time.Millisecond)
				if next >= ordinarySamples {
					queued := make(chan time.Time, 1)
					oldRevision := fmt.Sprintf("r%03d", (next+1)%2+1)
					newRevision := fmt.Sprintf("r%03d", next%2+1)
					window.Update(func() {
						superseding = true
						s.load(viewRequest{path: project, revision: oldRevision, mode: "base"})
						queued <- time.Now()
					})
					var queuedAt time.Time
					select {
					case queuedAt = <-queued:
					case <-timer.C:
						fail(errors.New("timed out starting superseded view"))
						return
					}
					time.Sleep(160 * time.Millisecond)
					window.Update(func() {
						if !s.busy || len(s.jobs) != 0 || s.frame.snapshot.Revision.ID != oldRevision {
							fail(errors.New("expected a pending view already claimed by the render worker"))
							return
						}
						wanted, phase, started = newRevision, "superseded_switch", time.Now()
						supersededAge = started.Sub(queuedAt)
						s.load(viewRequest{path: project, revision: newRevision, mode: "full"})
					})
					continue
				}
				window.Update(func() {
					rev := fmt.Sprintf("r%03d", next%2+1)
					phase = "warm_switch"
					if next == 1 {
						phase = "cold_switch"
					}
					wanted, started = rev, time.Now()
					s.load(viewRequest{path: project, revision: rev, mode: "full"})
				})
			}
			time.Sleep(900 * time.Millisecond)
		}()
	})

	heapStop, heapPeak := make(chan struct{}), make(chan uint64, 1)
	go func() {
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		values := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		var peak uint64
		for {
			metrics.Read(values)
			peak = max(peak, values[0].Value.Uint64())
			select {
			case <-ticker.C:
			case <-heapStop:
				heapPeak <- peak
				return
			}
		}
	}()
	appErr := mygo.App.Run()
	close(heapStop)
	peak := <-heapPeak
	if appErr != nil {
		return appErr
	}
	select {
	case err := <-runError:
		return err
	default:
	}
	var samples []desktopSample
	select {
	case samples = <-finished:
	default:
		return errors.New("native window closed before measurements finished")
	}
	if len(samples) != sampleCount || samples[0].Digest == samples[1].Digest {
		return errors.New("expected all views of two distinct revisions")
	}
	for i, sample := range samples {
		expected := samples[i%2]
		if i >= ordinarySamples {
			if sample.Phase != "superseded_switch" || sample.SupersededAgeMillis <= 0 {
				return fmt.Errorf("missing in-flight cancellation observation: %+v", sample)
			}
		}
		if sample.ReusedPixels != (i >= 2) || sample.Revision != expected.Revision || sample.Digest != expected.Digest {
			return fmt.Errorf("unexpected revision or cache result: %+v", sample)
		}
	}
	data, err := json.MarshalIndent(map[string]any{
		"canvas_px": []int{size.X, size.Y}, "samples": samples, "sampled_peak_go_heap_objects_bytes": peak,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(output, append(data, '\n'), 0600)
}
