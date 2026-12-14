package main

import (
	"context"
	"dezirobroso/internal/petpack"
	"flag"
	"log"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type studio struct {
	studioUI
	stage          *stageView
	appearance     appearanceChoice
	appearancePath string
	settingsOpen   bool
	updater        *studioUpdate
	window         *mygo.Window
	jobs           chan renderJob
	cancel         context.CancelFunc
	generation     uint64
	shut           bool

	frame                    *frame
	raster                   *studioRaster
	animation                *studioAnimation
	replay                   *studioReplay
	initialReplay            bool
	comparisonImpactExpanded bool
	bitmap                   *ui.Bitmap
	request                  viewRequest
	selection                pilot.Scope
	motionTree               bool
	expanded                 map[string]bool
	isolated                 bool
	pickArmed                bool
	pickPending              bool
	busy                     bool
	opening                  bool
	message                  string
	outputBusy               bool
	outputCancel             context.CancelFunc
	zoom                     float32
	pan                      ui.Point
	edit                     *studioEdit
	export                   *studioExport
	restore                  *studioRestore
	reference                *studioReference
	referenceLoading         bool
	initialReference         string
	diagnostics              *studioDiagnostics
	diagnosticsLoading       bool
	initialDiagnostics       string
	initialProposal          string
	canvasViewport           ui.Rect
}

func newStudio() *studio {
	return &studio{appearance: defaultAppearance(), jobs: make(chan renderJob, 1), expanded: make(map[string]bool), zoom: 1}
}

func (s *studio) open(path, revision string) {
	s.stopAnimation()
	s.closeReplay()
	s.export = nil
	s.selection = pilot.Scope{}
	s.expanded = make(map[string]bool)
	s.isolated = false
	s.motionTree = false
	s.comparisonImpactExpanded = false
	s.fit()
	s.load(viewRequest{path: path, revision: revision, mode: "full"})
}

func (s *studio) load(request viewRequest) {
	if s.shut || s.edit != nil || s.restore != nil || request.path == "" {
		return
	}
	s.pickArmed, s.pickPending = false, false
	s.busy, s.message, s.request = true, "", request
	s.enqueue(renderJob{request: request})
}

func (s *studio) enqueue(job renderJob) {
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.generation++
	job.context, job.generation = ctx, s.generation
	select {
	case <-s.jobs:
	default:
	}
	s.jobs <- job
}

func (s *studio) worker(window *mygo.Window) {
	var cache renderCache
	for job := range s.jobs {
		if job.hotspot != nil {
			result, err := job.hotspot.run(job.context)
			if job.context.Err() == nil {
				window.Update(func() { defer s.refresh(); s.publishHotspotPick(job.generation, job.hotspot, result, err) })
			}
			continue
		}
		if job.pick != nil {
			result, err := job.pick.run(job.context)
			if job.context.Err() == nil {
				window.Update(func() { defer s.refresh(); s.publishPick(job.generation, result, err) })
			}
			continue
		}
		if job.restore != nil {
			result, err := job.restore.run(job.context)
			if job.context.Err() == nil {
				window.Update(func() { defer s.refresh(); s.publishRestore(job.generation, result, err) })
			}
			continue
		}
		if job.edit != nil {
			result, err := job.edit.run(job.context)
			if job.context.Err() == nil {
				window.Update(func() { defer s.refresh(); s.publishEdit(job.generation, result, err) })
			}
			continue
		}
		frame, err := cache.loadFrame(job.context, job.request)
		if job.context.Err() == nil {
			window.Update(func() { defer s.refresh(); s.publish(job.generation, frame, err) })
		}
	}
}

// Called on the main thread. The worker hands immutable images to the view and
// never reuses their pixels, even after MyGo returns from Bitmap.Update.
func (s *studio) publish(generation uint64, result frame, err error) {
	if s.shut || generation != s.generation {
		return
	}
	s.busy = false
	if err != nil {
		s.message = err.Error()
		return
	}
	s.raster, s.animation = nil, nil
	if s.bitmap == nil {
		s.bitmap = ui.NewBitmap(result.image)
	} else if s.frame == nil || s.frame.digest != result.digest {
		s.bitmap.Update(result.image)
	}
	s.frame = &result
	if s.reference != nil && s.reference.target != result.referenceTarget() {
		s.reference = nil
	}
	if s.diagnostics != nil && s.diagnostics.target.referenceTarget != result.referenceTarget() {
		s.diagnostics = nil
	}
	if s.initialReference != "" && s.window != nil {
		path := s.initialReference
		s.initialReference = ""
		s.loadReference(path)
	}
	if s.initialDiagnostics != "" && s.window != nil {
		path := s.initialDiagnostics
		s.initialDiagnostics = ""
		s.loadDiagnostics(path)
	}
	s.startInitialProposal()
	if s.initialReplay {
		s.initialReplay = false
		s.openReplay()
	}
}

func (s *studio) chooseProject() {
	window := s.window
	if window == nil || s.opening || s.outputBusy || s.edit != nil || s.restore != nil {
		return
	}
	s.opening, s.pickArmed = true, false
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: window, Title: "打开绘画工程", Directory: true})
		window.Update(func() {
			defer s.refresh()
			if s.shut {
				return
			}
			s.opening = false
			if err != nil {
				s.message = err.Error()
			} else if len(paths) != 0 {
				s.open(paths[0], "")
			}
		})
	}()
}

func main() {
	start := flag.String("project", "", "project directory, Inochi2D, OpenRaster or Aseprite file to open")
	animation := flag.String("animation", "", "Aseprite or pixel animation timeline to open")
	revision := flag.String("rev", "", "initial revision; defaults to the latest")
	reference := flag.String("reference", "", "same-sized PNG reference for the first project")
	diagnostics := flag.String("diagnostics", "", "linked reference diagnostics for the first revision")
	proposal := flag.String("proposal", "", "saved candidate to review after opening the project")
	replay := flag.Bool("replay", false, "open painting replay panel after opening the project")
	flag.Parse()
	if *start == "" && *animation == "" && flag.NArg() == 1 && pilot.IsAsepriteFile(flag.Arg(0)) {
		*animation = flag.Arg(0)
	}
	if *start == "" && *animation == "" && flag.NArg() == 1 && petpack.IsModel(flag.Arg(0)) {
		*start = flag.Arg(0)
	}
	if *start != "" && *animation != "" {
		log.Fatal("choose either -project or -animation")
	}
	if *proposal != "" && *start == "" {
		log.Fatal("-proposal requires -project")
	}
	if *replay && *start == "" {
		log.Fatal("-replay requires -project")
	}
	s := newStudio()
	if dir, err := os.UserConfigDir(); err == nil {
		settings := filepath.Join(dir, "Dezirobroso")
		s.appearancePath = filepath.Join(settings, "appearance.json")
		s.appearance = readAppearance(s.appearancePath)
		s.updater = loadUpdate(settings)
	}
	s.initialReference = *reference
	s.initialDiagnostics = *diagnostics
	s.initialProposal = *proposal
	s.initialReplay = *replay
	mygo.App.WhenReady(func() {
		mygo.Theme.SetSource(s.appearance.normalized().platformMode())
		window := mygo.NewWindow(mygo.WindowOptions{
			Vibrancy: s.appearance.normalized().startupMaterial(), Title: "dezirobroso", Width: 1180, Height: 776, MinWidth: 960, MinHeight: 560, Content: ui.View(s.view),
		})
		s.window = window
		window.OnFileDrop(func(event *mygo.FileDropEvent) {
			if len(event.Paths) == 1 && petpack.IsModel(event.Paths[0]) {
				path := event.Paths[0]
				window.Update(func() { defer s.refresh(); s.closeReplay(); s.openStage(path, false) })
				return
			}
			if len(event.Paths) == 1 && pilot.IsAsepriteFile(event.Paths[0]) {
				path := event.Paths[0]
				window.Update(func() {
					defer s.refresh()
					if s.canOpenAnimation() {
						s.closeStage()
						s.closeReplay()
						s.openAnimation(path)
					}
				})
			}
		})
		window.OnClosed(func() {
			if u := s.updater; u != nil {
				if u.cancel != nil {
					u.cancel()
				}
				if u.automatic && u.installer != "" && s.safeToUpdate() {
					if err := u.startInstaller(false); err != nil {
						log.Print(err)
					}
				}
			}
			s.shut = true
			s.closeStage()
			s.closeReplay()
			s.stopAnimation()
			if s.cancel != nil {
				s.cancel()
			}
			if s.outputCancel != nil {
				s.outputCancel()
			}
			close(s.jobs)
		})
		go s.worker(window)
		s.checkUpdate()
		if *animation != "" {
			s.openAnimation(*animation)
			s.refresh()
		} else if *start != "" {
			if petpack.IsModel(*start) {
				s.openStage(*start, false)
			} else if pilot.IsAsepriteFile(*start) {
				s.openAnimation(*start)
			} else if strings.EqualFold(filepath.Ext(*start), ".ora") {
				s.openRaster(*start)
			} else {
				s.open(*start, *revision)
			}
			s.refresh()
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
