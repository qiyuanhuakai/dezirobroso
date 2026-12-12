package main

import (
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"os"
	"path/filepath"
	"time"
)

// Opt-in native test. The ordinary test suite uses the in-memory UI tester.
func measureStage(root string) error {
	s := newStudio()
	done := make(chan error, 1)
	mygo.App.WhenReady(func() {
		last := time.Time{}
		phase, count := 0, 0
		var start time.Time
		finish := func(e error) {
			select {
			case done <- e:
			default:
			}
			mygo.App.Quit()
		}
		w := mygo.NewWindow(mygo.WindowOptions{Title: "Inochi2D · 回放验证", Width: 1180, Height: 776, Content: ui.View(func() {
			s.view()
			ui.Watch(func() [2]int { return [2]int{s.frameUI.Get(), s.revisionUI.Get()} }, func(_, _ [2]int) {
				v := s.stage
				if s.message != "" {
					finish(fmt.Errorf("%s", s.message))
					return
				}
				if v == nil || s.outputBusy || v.actors[0].bitmap == nil || v.last == last {
					return
				}
				if v.message != "" {
					finish(fmt.Errorf("%s", v.message))
					return
				}
				last = v.last
				switch phase {
				case 0:
					phase++
					s.loadStageTimeline(filepath.Join(root, "..", "live-compare", "timeline.json"))
				case 1:
					if len(v.timeline.Frames) == 0 || !v.playing {
						return
					}
					start = time.Now()
					phase++
				case 2, 4:
					count++
					if time.Since(start) < 3*time.Second {
						return
					}
					fmt.Printf("actors=%d native updates/sec=%.1f replayFrame=%d\n", len(v.actors), float64(count)/time.Since(start).Seconds(), v.frame)
					if count < 5 || v.frame < 20 {
						finish(fmt.Errorf("stalled replay"))
						return
					}
					count = 0
					if phase == 2 {
						phase++
						s.openStage(filepath.Join(root, "petal", "model.inp"), true)
					} else {
						phase++
						v.playing = false
						v.timeline.Frames = nil
						for _, a := range v.actors {
							a.poses = nil
						}
						var e error
						v.editor, e = newRigPanel(v.actors[0].model)
						if e != nil {
							finish(e)
							return
						}
						v.editing = true
						s.refresh()
					}
				case 3:
					if len(v.actors) < 2 || v.actors[1].bitmap == nil {
						return
					}
					start = time.Now()
					v.start = start
					v.playing = true
					phase++
				case 5:
					if v.editor.active >= 0 && v.editor.viewport.W > 0 {
						phase++
						finish(nil)
					}
				}
			})
		})})
		s.window = w
		w.OnClosed(func() { s.shut = true; s.closeStage() })
		s.openStage(filepath.Join(root, "spring", "model.inp"), false)
		go func() {
			time.Sleep(65 * time.Second)
			w.Update(func() { finish(fmt.Errorf("native preview timeout")) })
		}()
	})
	if err := mygo.App.Run(); err != nil {
		return err
	}
	select {
	case err := <-done:
		return err
	default:
		return fmt.Errorf("stage closed early: %s", os.Getenv("INP_TEST_ROOT"))
	}
}
