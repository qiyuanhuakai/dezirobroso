package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petpack"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/workspace"
)

const usage = `dezirobroso
  init [-plan FILE] DIRECTORY
  migrate PILOT_JSON DIRECTORY
  capabilities
  inochi-info MODEL.inp|PET.dzpet
  pet-import [-roles FILE] -out NEW.dzpet MODEL.inp|MODEL.inx
  inochi-sync -node ID -source SVG_OR_PNG [-group ID -canvas-width N -crop JSON] -out NEW.inp MODEL.inp
  inochi-edit [-node ID | -recipe REQUEST -out NEW.inp] MODEL.inp
  inochi-render [-zoom N] [-half] [-width N] [-height N] [-no-physics] [-pose JSON | -timeline FILE | -pet-demo NEW.json | -pet-idle NEW.json] [-compare FILE] -out NEW_DIR MODEL.inp|PET.dzpet
  inochi-render -strip FRAME [-crop "[x,y,width,height]"] -timeline FILE -out NEW.png MODEL.inp|PET.dzpet
  rig-audit [-sdk] [-timeline FILE] MODEL.inp|MODEL.inx|PET.dzpet
  transition-audit (-timeline FILE MODEL.inp | -frames DIR) [-crop x,y,w,h] [-out DIR]
  capture-check MODEL.inp|PET.dzpet RECEIPT.json [TIMELINE.json]
  observe [-rev ID] [-from ID] -scope layer:ID|shape:ID|mark:ID [-context PX] -out DIRECTORY PROJECT
  ref-audit -ref REFERENCE.png [-rev ID] [-layers ID,...] [-out DIRECTORY] [-propose REQUEST.json] [-max-delta F] PROJECT
  variant (list|sheet|audit) [-rev ID] [-group GROUP] [-scale N] [-out PATH] PROJECT
  pick (-at X,Y | -points FILE) [-rev ID | -proposal FILE] [-mode full|lineart|base] [-scale N] [-limit N] [-include-occluded] DIRECTORY
  export -format png|ora|svg|psd|inp|dzpet|zip|aseprite [-profile PROFILE] [-rev ID | -proposal FILE] [-inochi-rig FILE] [-allow-controller-loss] [-inochi-stage-zoom N] [-layer ID | -variant GROUP=NAME,... | -motion-part ID] [-scale N] [-timeout DURATION] -out FILE PROJECT
  plan -request FILE [-timeout DURATION] DIRECTORY
  preview -request FILE [-timeout DURATION] -out CANDIDATE_DIR DIRECTORY
  commit -proposal FILE [-timeout DURATION] DIRECTORY
  restore -request FILE DIRECTORY
  new [-plan FILE] PROJECT
  plan [-rev ID] PROJECT
  fringe -length PX PROJECT NEW_PROJECT
  iris -eye left|right -color '#RRGGBB' PROJECT NEW_PROJECT
  pin PROJECT NEW_PROJECT
  retouch -operation ID -path-file PATH PROJECT NEW_PROJECT
  render [-rev ID] [-mode full|layout|lineart|base] [-layer ID] [-scale N] PROJECT PNG
  ora [-rev ID] PROJECT ORA
  ora-layers FILE.ora
  ora-split -layer ID (-rect L,T,R,B | -mask FILE.png | -polygon POINTS.json) [-name NAME] -out NEW.ora FILE.ora
  pixel-animation -format aseprite|spritesheet|mp4 [-action NAME | -all-frames | -frames FIRST:LAST] [-timings JSON] -out FILE INPUT
  pixel-sequence -recipe JSON -out FILE INPUT
  pixel-frame-diff -reference FRAME -current FRAME -out FILE INPUT
  pixel-review -rule RULE.json INPUT
  pixel-frame-project -frame FRAME [-cell-size N] -out DIRECTORY INPUT
  pixel-frame-copy -frame FRAME -project DIRECTORY [-rev ID] -out FILE INPUT
  painting-timeline generate [-mode composed|revision|history] [-rev ID | -from ID -to ID] [-duration DURATION] [-hold-final DURATION] [-overlap F] [-guides] [-include-variants] [-layer ID,...] [-cursor] [-cursor-style brush|pen|ring] [-cursor-scale F] [-cursor-trail] [-explode DURATION] [-explode-style isometric|horizontal|cascade|sweep|shelf] [-explode-reassemble] [-explode-frames] [-explode-max-layers N] [-out FILE] [-cues-out FILE] [-overwrite] PROJECT
  painting-timeline history [-raw] [-from ID] [-to ID] [-duration DURATION] [-guides] [-include-variants] [-layer ID,...] [-cursor] [-cursor-style brush|pen|ring] [-cursor-scale F] [-cursor-trail] [-explode DURATION] [-explode-style isometric|horizontal|cascade|sweep|shelf] [-explode-max-layers N] [-out FILE] [-overwrite] PROJECT
  painting-replay [-mode composed|revision|history | -timeline FILE] [-rev ID | -from ID -to ID] [-layer ID,...] [-guides] [-include-variants] [-cursor] [-cursor-style brush|pen|ring] [-cursor-scale F] [-cursor-trail] [-duration DURATION] [-explode DURATION] [-explode-style isometric|horizontal|cascade|sweep|shelf] [-explode-reassemble] [-explode-frames] [-explode-max-layers N] [-fps N] [-resolution SPEC] [-scale N] [-matte '#RRGGBB'] [-crf N] [-music FILE] [-music-gain F] [-at DURATION | -progress T] [-overwrite] -out FILE PROJECT
  painting-soundtrack synth -timeline FILE -out FILE.wav [-style ambient|sketch] [-key NOTE] [-minor] [-seed N] [-gain F] [-brush] [-brush-gain F] [-tempo F] [-sample-rate N] [-overwrite]
  painting-soundtrack mux -video FILE -audio FILE -out FILE.mp4 [-gain F] [-fade-in DURATION] [-fade-out DURATION] [-overwrite]
  diff -from ID [-to ID] PROJECT PNG
  inspect [-rev ID] [-scope workflow|motion|motion-coverage] [-from ID] PROJECT
  fork [-rev ID] SOURCE DESTINATION`

type readOptions struct {
	revision, from, mode, layer, out, scope string
	scale                                   int
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, errPixelReviewFindings) {
			os.Exit(1) // The full, machine-readable findings are already on stdout.
		}
		if workspaceCommand(os.Args[1:]) {
			printWorkspaceError(err)
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(usage)
		return nil
	}
	switch args[0] {
	case "pet-import":
		return runPetImport(args[1:])
	case "inochi-edit":
		return runRigEdit(args[1:])
	case "inochi-sync":
		return runInochiSync(args[1:])
	case "inochi-render":
		return runInochi(args[1:])
	case "inochi-info":
		if len(args) != 2 {
			return errors.New("usage: inochi-info MODEL.inp")
		}
		model, err := petpack.Load(args[1])
		if err != nil {
			return err
		}
		return printJSON(model)
	case "rig-audit":
		flags := flag.NewFlagSet("rig-audit", flag.ContinueOnError)
		sdk := flags.Bool("sdk", false, "sample actual SDK mesh deformation with physics, requires -timeline")
		take := flags.String("timeline", "", "check combined mesh offsets at each recorded frame")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 || *sdk && *take == "" {
			return errors.New("usage: rig-audit [-sdk -timeline FILE] MODEL.inp|MODEL.inx|PET.dzpet")
		}
		if *take != "" {
			m, err := petpack.Load(flags.Arg(0))
			if err != nil {
				return err
			}
			t, err := inochi.ReadTimeline(*take)
			if err != nil {
				return err
			}
			if *sdk {
				report, err := m.AuditSDK(context.Background(), t)
				if err != nil {
					return err
				}
				return printJSON(report)
			}
			combined, err := m.AuditPoses(t)
			if err != nil {
				return err
			}
			return printJSON(combined)
		}
		report, err := petpack.Audit(flags.Arg(0))
		if err != nil {
			return err
		}
		return printJSON(report)
	case "ref-audit":
		flags := flag.NewFlagSet("ref-audit", flag.ContinueOnError)
		refPath := flags.String("ref", "", "reference PNG path")
		rev := flags.String("rev", "", "revision (default current)")
		layersCSV := flags.String("layers", "", "comma-separated layer IDs (default all)")
		outDir := flags.String("out", "", "optional output directory for ref-audit.json and ref-audit-board.png")
		propose := flags.String("propose", "", "optional output path for occlusion-safe plan request JSON")
		maxDelta := flags.Float64("max-delta", 18.0, "max per-channel RGB shift for proposed color calibrations")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() != 1 {
			return errors.New("usage: ref-audit -ref REFERENCE.png [-rev ID] [-layers ID,...] [-out DIRECTORY] [-propose REQUEST.json] [-max-delta F] PROJECT")
		}
		var layers []string
		if strings.TrimSpace(*layersCSV) != "" {
			for _, id := range strings.Split(*layersCSV, ",") {
				if id = strings.TrimSpace(id); id != "" {
					layers = append(layers, id)
				}
			}
		}
		report, err := workspace.RunRefAudit(context.Background(), flags.Arg(0), workspace.RefAuditOptions{
			ReferencePath: *refPath,
			Revision:      *rev,
			Layers:        layers,
			OutDir:        *outDir,
			ProposePath:   *propose,
			MaxDelta:      *maxDelta,
		})
		if err != nil {
			return err
		}
		return printJSON(report)
	case "transition-audit":
		return runTransitionAudit(args[1:])
	case "variant":
		return runVariant(args[1:])
	case "capture-check":
		if len(args) != 3 && len(args) != 4 {
			return errors.New("usage: capture-check MODEL.inp RECEIPT.json [TIMELINE.json]")
		}
		timeline := ""
		if len(args) == 4 {
			timeline = args[3]
		}
		report, err := petpack.CheckCapture(args[1], args[2], timeline)
		if err != nil {
			return err
		}
		return printJSON(report)
	}
	if workspaceCommand(args) {
		return runWorkspace(args)
	}
	command := flag.NewFlagSet(args[0], flag.ContinueOnError)
	command.Usage = func() { fmt.Fprintln(command.Output(), usage) }
	var options readOptions
	var side, value, operationID, pathFile, planFile string
	var length int
	argc := 2
	switch args[0] {
	case "new":
		argc = 1
		command.StringVar(&planFile, "plan", "", "source plan (default built-in portrait)")
	case "fringe":
		command.IntVar(&length, "length", 0, "fringe length in pixels")
	case "iris":
		command.StringVar(&side, "eye", "", "left or right as seen in the image")
		command.StringVar(&value, "color", "", "#RRGGBB")
	case "retouch":
		command.StringVar(&operationID, "operation", "", "masked shade operation ID")
		command.StringVar(&pathFile, "path-file", "", "file containing an override path")
	case "pin":
	case "render":
		command.StringVar(&options.revision, "rev", "", "revision (default current)")
		command.StringVar(&options.mode, "mode", "full", "full, layout, lineart or base")
		command.StringVar(&options.layer, "layer", "", "drawing layer (default all)")
		command.IntVar(&options.scale, "scale", 1, "rerasterize at an integer multiple of the canvas")
	case "ora":
		command.StringVar(&options.revision, "rev", "", "revision (default current)")
	case "diff":
		command.StringVar(&options.from, "from", "", "baseline revision")
		command.StringVar(&options.revision, "to", "", "comparison revision (default current)")
	case "inspect", "plan":
		argc = 1
		command.StringVar(&options.revision, "rev", "", "revision (default current)")
		if args[0] == "inspect" {
			command.StringVar(&options.scope, "scope", "", "inspect workflow, motion mapping or coverage")
			command.StringVar(&options.from, "from", "", "baseline revision for workflow impact")
		}
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
	if err := command.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if command.NArg() != argc {
		return errors.New(usage)
	}
	in, out := command.Arg(0), command.Arg(1)
	options.out = out
	if options.scope != "" && options.scope != "workflow" && options.scope != "motion" && options.scope != "motion-coverage" {
		return fmt.Errorf("unsupported inspection scope %q", options.scope)
	}
	if command.Name() == "diff" && options.from == "" {
		return errors.New("diff requires -from ID")
	}
	if command.Name() == "inspect" && options.from != "" && options.scope != "workflow" {
		return errors.New("inspect -from requires -scope workflow")
	}
	if command.Name() == "new" {
		p, err := initialProject(planFile)
		if err != nil {
			return err
		}
		return p.Save(in)
	}
	info, err := os.Stat(in)
	if err != nil {
		return err
	}
	if info.IsDir() {
		switch command.Name() {
		case "fringe", "iris", "pin", "retouch":
			return errors.New("these pilot commands use JSON projects; directory edits use plan, preview and commit")
		}
		return runDirectoryRead(command.Name(), workspace.Store{Dir: in}, options)
	}
	p, err := pilot.Load(in)
	if err != nil {
		return err
	}
	switch command.Name() {
	case "fringe":
		err = p.SetFringe(length)
	case "iris":
		err = p.SetIris(side, value)
	case "pin":
		err = p.AddPin()
	case "retouch":
		path, err := os.ReadFile(pathFile)
		if err != nil {
			return err
		}
		if err := p.RetouchShade(operationID, strings.TrimSpace(string(path))); err != nil {
			return err
		}
	default:
		return runLegacyRead(command.Name(), p, options)
	}
	if err != nil {
		return err
	}
	return p.Save(out)
}

func runDirectoryRead(name string, store workspace.Store, options readOptions) error {
	ids := []string{options.revision}
	if options.from != "" {
		ids = append(ids, options.from)
	}
	head, snapshots, err := store.ReadSnapshots(context.Background(), ids...)
	if err != nil {
		return err
	}
	selected := snapshots[0]
	if name == "diff" {
		return writeDiff(snapshots[1].Revision, selected.Revision, options.out)
	}
	if options.from != "" {
		baseline := snapshots[1]
		return compareWorkflow(baseline.Revision, selected.Revision, &head, &selected, &baseline.Ref)
	}
	return runReadCommand(name, selected.Revision, options, &head, &selected)
}

func runLegacyRead(name string, p pilot.Project, options readOptions) error {
	rev, err := p.Find(options.revision)
	if err != nil {
		return err
	}
	if name == "diff" {
		before, err := p.Find(options.from)
		if err != nil {
			return err
		}
		return writeDiff(before, rev, options.out)
	}
	if options.from != "" {
		before, err := p.Find(options.from)
		if err != nil {
			return err
		}
		return compareWorkflow(before, rev, nil, nil, nil)
	}
	return runReadCommand(name, rev, options, nil, nil)
}

func runReadCommand(name string, rev pilot.Revision, options readOptions, head *workspace.Head, snapshot *workspace.Snapshot) error {
	switch name {
	case "plan":
		return printJSON(rev.Plan())
	case "ora":
		var data bytes.Buffer
		if err := pilot.WriteORA(&data, rev); err != nil {
			return err
		}
		return saveOutput(options.out, data.Bytes())
	case "render":
		img, err := pilot.RenderAtScale(context.Background(), rev, options.mode, options.layer, options.scale)
		if err != nil {
			return err
		}
		return savePNG(options.out, img)
	case "inspect":
		if options.scope == "workflow" {
			return printWorkflow(rev, head, snapshot, nil, nil)
		}
		if options.scope == "motion" {
			return printMotionMapping(rev, head, snapshot)
		}
		if options.scope == "motion-coverage" {
			return printMotionCoverage(rev, head, snapshot)
		}
		type layerInfo struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Count         int    `json:"operation_count"`
			ReferenceOnly bool   `json:"reference_only,omitempty"`
		}
		type pressureInfo struct {
			ID          string  `json:"id"`
			LayerID     string  `json:"layer_id"`
			Brush       string  `json:"brush"`
			Sampling    string  `json:"sampling"`
			MaxWidth    float64 `json:"max_width_px"`
			SampleCount int     `json:"sample_count"`
			Editable    bool    `json:"editable"`
		}
		type hatchInfo struct {
			ID           string           `json:"id"`
			LayerID      string           `json:"layer_id"`
			Clip         string           `json:"clip"`
			Generator    string           `json:"generator"`
			Subdivisions int              `json:"subdivisions"`
			FrozenLines  int              `json:"frozen_line_count"`
			Editable     bool             `json:"editable"`
			Band         *pilot.HatchBand `json:"band,omitempty"`
		}
		type dryInfo struct {
			ID         string   `json:"id"`
			LayerID    string   `json:"layer_id"`
			Clip       string   `json:"clip,omitempty"`
			Generator  string   `json:"generator"`
			Seed       uint32   `json:"seed"`
			Epoch      uint32   `json:"random_epoch"`
			Grains     int      `json:"frozen_grain_count"`
			Editable   bool     `json:"editable"`
			FiberAngle *float64 `json:"fiber_angle_degrees,omitempty"`
		}
		status, reason := rev.Status()
		info := struct {
			ID              string              `json:"id"`
			Parent          string              `json:"parent,omitempty"`
			Project         *workspace.Head     `json:"project,omitempty"`
			Status          string              `json:"status"`
			StatusReason    string              `json:"status_reason,omitempty"`
			Brief           pilot.Brief         `json:"brief"`
			Canvas          [2]int              `json:"canvas"`
			FringeLength    int                 `json:"fringe_length,omitempty"`
			FringeWriteIDs  []string            `json:"fringe_write_ids,omitempty"`
			ShapeWriteIDs   map[string][]string `json:"shape_write_ids,omitempty"`
			PressureStrokes []pressureInfo      `json:"pressure_strokes,omitempty"`
			Hatches         []hatchInfo         `json:"hatches,omitempty"`
			DryBrushes      []dryInfo           `json:"dry_brushes,omitempty"`
			Layers          []layerInfo         `json:"layers"`
			Edit            *pilot.Edit         `json:"edit,omitempty"`
		}{
			ID: rev.ID, Parent: rev.Parent, Project: head, Status: status, StatusReason: reason, Brief: rev.Brief,
			Canvas: [2]int{rev.Width, rev.Height}, FringeLength: rev.Shapes[pilot.FringeShape].Length, Edit: rev.Edit,
		}
		frozenIndex := 0
		for _, item := range rev.Layers {
			info.Layers = append(info.Layers, layerInfo{item.ID, item.Name, len(item.Marks), item.ReferenceOnly})
			for _, mark := range item.Marks {
				if s := mark.Pressure; s != nil {
					info.PressureStrokes = append(info.PressureStrokes,
						pressureInfo{mark.ID, item.ID, s.Brush, s.Sampling, s.MaxWidth, len(s.Samples), s.Available() && mark.OverridePath == ""})
				}
				if h := mark.Hatch; h != nil {
					count := 0
					if frozenIndex < len(rev.Frozen) {
						count = len(rev.Frozen[frozenIndex].HatchSlots)
					}
					info.Hatches = append(info.Hatches, hatchInfo{mark.ID, item.ID, mark.Clip,
						h.Generator, h.Subdivisions, count, h.Available() && mark.OverridePath == "", h.Band})
				}
				if d := mark.Dry; d != nil {
					count := 0
					if frozenIndex < len(rev.Frozen) {
						count = len(rev.Frozen[frozenIndex].DryGrains)
					}
					info.DryBrushes = append(info.DryBrushes, dryInfo{mark.ID, item.ID, mark.Clip, d.Generator,
						d.Seed, d.Epoch, count, d.Available() && mark.OverridePath == "", d.FiberAngle})
				}
				frozenIndex++
			}
		}
		if rev.HasFringeBinding() {
			info.FringeWriteIDs = rev.FringeWriteIDs()
		}
		info.ShapeWriteIDs = rev.ShapeWriteIDs()
		return printJSON(info)
	}
	panic("unreachable command")
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func savePNG(path string, img image.Image) error {
	var encoded bytes.Buffer
	if err := pilot.EncodePNG(&encoded, img); err != nil {
		return err
	}
	return saveOutput(path, encoded.Bytes())
}

func saveOutput(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	return errors.Join(writeErr, f.Close())
}

func writeDiff(before, after pilot.Revision, path string) error {
	first, err := pilot.Render(before, "full", "")
	if err != nil {
		return err
	}
	second, err := pilot.Render(after, "full", "")
	if err != nil {
		return err
	}
	diff, pixels := pilot.CompareImages(first, second)
	if err := savePNG(path, diff); err != nil {
		return err
	}
	return printJSON(struct {
		From string `json:"from"`
		To   string `json:"to"`
		pilot.PixelDiff
	}{before.ID, after.ID, pixels})
}
