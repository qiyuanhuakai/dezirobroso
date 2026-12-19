package pilotcheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// DrawingRevision represents a pinned, exportable workbench revision.
type DrawingRevision struct {
	Identity   map[string]any
	Project    string
	Canvas     [2]int
	LayerOrder []string
	Layers     map[string]string
	run        EngineJSONFunc
}

// NewDrawingRevision inspects and pins a project revision.
func NewDrawingRevision(run EngineJSONFunc, project, revision string) (*DrawingRevision, error) {
	args := []string{"inspect", "-scope", "workflow"}
	if revision != "" {
		args = append(args, "-rev", revision)
	}
	args = append(args, project)
	info, err := run(args...)
	if err != nil {
		return nil, err
	}
	identity, err := snapshotIdentity(info)
	if err != nil {
		return nil, err
	}
	rawCanvas, ok := info["canvas"].([]any)
	if !ok || len(rawCanvas) != 2 {
		return nil, errors.New("workflow inspect missing canvas dimensions")
	}
	cw, okW := asStrictInt(rawCanvas[0])
	ch, okH := asStrictInt(rawCanvas[1])
	if !okW || !okH {
		return nil, errors.New("workflow inspect canvas dimensions must be integers")
	}
	revID, _ := asString(identity["revision_id"])
	inspected, err := run("inspect", "-rev", revID, project)
	if err != nil {
		return nil, err
	}
	inspID, _ := asString(inspected["id"])
	inspProject, _ := asMap(inspected["project"])
	inspProjID, _ := asString(inspProject["project_id"])
	projID, _ := asString(identity["project_id"])
	if inspID != revID || inspProjID != projID {
		return nil, errors.New("Drawing layer metadata came from a different project")
	}
	rawLayers, ok := asSliceOfMaps(inspected["layers"])
	if !ok {
		return nil, errors.New("inspected revision missing layers")
	}
	order := make([]string, 0, len(rawLayers))
	layers := make(map[string]string, len(rawLayers))
	for _, item := range rawLayers {
		if refOnly, _ := asBool(item["reference_only"]); refOnly {
			continue
		}
		id, _ := asString(item["id"])
		name, _ := asString(item["name"])
		order = append(order, id)
		layers[id] = name
	}
	return &DrawingRevision{
		Identity:   identity,
		Project:    project,
		Canvas:     [2]int{cw, ch},
		LayerOrder: order,
		Layers:     layers,
		run:        run,
	}, nil
}

// Render exports the revision (or a single layer) to path as PNG and validates its digest and size.
func (d *DrawingRevision) Render(path string, scale int, layer string) (*image.NRGBA, FileRecord, error) {
	revID, _ := asString(d.Identity["revision_id"])
	args := []string{"export", "-format", "png", "-scale", strconv.Itoa(scale), "-timeout", "3m", "-rev", revID}
	if layer != "" {
		args = append(args, "-layer", layer)
	}
	args = append(args, "-out", path, d.Project)
	result, err := d.run(args...)
	if err != nil {
		return nil, FileRecord{}, err
	}
	gotIdentity, err := snapshotIdentity(result)
	if err != nil || !jsonEqual(gotIdentity, d.Identity) {
		return nil, FileRecord{}, errors.New("Drawing image came from a different project revision")
	}
	img, file, err := readRGBA(path)
	if err != nil {
		return nil, FileRecord{}, err
	}
	blobSHA, _ := asString(result["blob_sha256"])
	if file.SHA256 != blobSHA || img.Bounds().Dx() != d.Canvas[0]*scale || img.Bounds().Dy() != d.Canvas[1]*scale {
		return nil, FileRecord{}, errors.New("Drawing image does not match the export receipt")
	}
	return img, file, nil
}

func renderScratch(d *DrawingRevision, path string, scale int, layer string) (*image.NRGBA, FileRecord, error) {
	img, file, err := d.Render(path, scale, layer)
	if err != nil {
		return nil, FileRecord{}, err
	}
	_ = os.Remove(path)
	return img, file, nil
}

// LayerCheck verifies that protected identity layers and garment layers are valid, disjoint, and exportable.
func LayerCheck(d *DrawingRevision, identity, garments []string) error {
	garmentSet := make(map[string]struct{}, len(garments))
	for _, g := range garments {
		garmentSet[g] = struct{}{}
	}
	if len(garments) == 0 || len(garments) != len(garmentSet) {
		return errors.New("Select at least one garment layer with distinct IDs for each drawing")
	}
	for _, id := range identity {
		if _, dup := garmentSet[id]; dup {
			return errors.New("Protected identity layers and garment layers must be disjoint")
		}
	}
	missing := make(map[string]struct{})
	for _, id := range identity {
		if _, ok := d.Layers[id]; !ok {
			missing[id] = struct{}{}
		}
	}
	for _, g := range garments {
		if _, ok := d.Layers[g]; !ok {
			missing[g] = struct{}{}
		}
	}
	if len(missing) > 0 {
		names := make([]string, 0, len(missing))
		for m := range missing {
			names = append(names, m)
		}
		sort.Strings(names)
		return fmt.Errorf("The drawing has no exportable layers matching: %s", strings.Join(names, ", "))
	}
	return nil
}

func renderGarments(d *DrawingRevision, garments []string, scratchPath string, scale int) (*image.NRGBA, error) {
	gSet := make(map[string]struct{}, len(garments))
	for _, g := range garments {
		gSet[g] = struct{}{}
	}
	combined := image.NewNRGBA(image.Rect(0, 0, d.Canvas[0]*scale, d.Canvas[1]*scale))
	for _, layerID := range d.LayerOrder {
		if _, ok := gSet[layerID]; ok {
			img, _, err := renderScratch(d, scratchPath, scale, layerID)
			if err != nil {
				return nil, err
			}
			combined = alphaCompositeNRGBA(combined, img)
		}
	}
	return combined, nil
}

// PixelChange summarizes non-zero pixels and bounding box [left, top, right, bottom] (or nil).
func PixelChange(mask *image.Gray) map[string]any {
	var bounds any
	if r, ok := maskBounds(mask); ok {
		bounds = []int{r.Min.X, r.Min.Y, r.Max.X, r.Max.Y}
	}
	return map[string]any{
		"changed_pixels": pixelCount(mask),
		"bounds_xyxy":    bounds,
	}
}

func pickHits(run EngineJSONFunc, project string, identity map[string]any, points [][2]int, batchLimit int, tempDir string) (map[[2]int]any, error) {
	revID, _ := asString(identity["revision_id"])
	common := []string{"pick", "-rev", revID, "-limit", "1"}
	fetch := func(extra ...string) (map[string]any, error) {
		args := append(append([]string{}, common...), extra...)
		args = append(args, project)
		res, err := run(args...)
		if err != nil {
			return nil, err
		}
		gotID, err := snapshotIdentity(res)
		if err != nil || !jsonEqual(gotID, identity) {
			return nil, errors.New("the project snapshot changed between rendering and hotspot lookup")
		}
		return res, nil
	}
	checked := func(pt [2]int, rec map[string]any) (any, error) {
		xy, ok := rec["xy"].([]any)
		if !ok || len(xy) != 2 {
			return nil, errors.New("the project engine did not return the requested pixel lookup")
		}
		x, okX := asStrictInt(xy[0])
		y, okY := asStrictInt(xy[1])
		hits, okH := rec["hits"].([]any)
		if !okX || !okY || x != pt[0] || y != pt[1] || !okH {
			return nil, errors.New("the project engine did not return the requested pixel lookup")
		}
		if len(hits) == 0 {
			return nil, nil
		}
		return hits[0], nil
	}

	found := make(map[[2]int]any, len(points))
	if batchLimit <= 0 {
		for _, pt := range points {
			res, err := fetch("-at", fmt.Sprintf("%d,%d", pt[0], pt[1]))
			if err != nil {
				return nil, err
			}
			hit, err := checked(pt, res)
			if err != nil {
				return nil, err
			}
			found[pt] = hit
		}
		return found, nil
	}
	pointsPath := filepath.Join(tempDir, "points.json")
	for start := 0; start < len(points); start += batchLimit {
		end := min(start+batchLimit, len(points))
		batch := points[start:end]
		data, err := json.Marshal(batch)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(pointsPath, data, 0o644); err != nil {
			return nil, err
		}
		res, err := fetch("-points", pointsPath)
		if err != nil {
			return nil, err
		}
		records, ok := asSliceOfMaps(res["points"])
		if !ok || len(records) != len(batch) {
			return nil, errors.New("the project engine returned the wrong number of pixel lookups")
		}
		for i, pt := range batch {
			hit, err := checked(pt, records[i])
			if err != nil {
				return nil, err
			}
			found[pt] = hit
		}
	}
	return found, nil
}

// CompareWardrobe compares an outfit change between two pinned, aligned workbench revisions.
func CompareWardrobe(
	run EngineJSONFunc,
	project, candidate string,
	revisions [2]string,
	identity []string,
	garments [2][]string,
	regions map[string][4]int,
	outDir string,
	scale int,
) (map[string]any, error) {
	base, err := NewDrawingRevision(run, project, revisions[0])
	if err != nil {
		return nil, err
	}
	draft, err := NewDrawingRevision(run, candidate, revisions[1])
	if err != nil {
		return nil, err
	}
	if base.Canvas != draft.Canvas {
		return nil, errors.New("Both drawings must use the same aligned canvas")
	}
	idSet := make(map[string]struct{}, len(identity))
	for _, id := range identity {
		idSet[id] = struct{}{}
	}
	if len(identity) == 0 || len(identity) != len(idSet) {
		return nil, errors.New("Select at least one protected identity layer with distinct IDs")
	}
	if err := LayerCheck(base, identity, garments[0]); err != nil {
		return nil, err
	}
	if err := LayerCheck(draft, identity, garments[1]); err != nil {
		return nil, err
	}
	for name, box := range regions {
		if err := validateBox([]int{box[0], box[1], box[2], box[3]}, fmt.Sprintf("region %q", name), base.Canvas[0], base.Canvas[1]); err != nil {
			return nil, err
		}
		if strings.TrimSpace(name) == "" {
			return nil, errors.New("Region names must not be blank")
		}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	first, firstFile, err := base.Render(filepath.Join(outDir, "base.png"), scale, "")
	if err != nil {
		return nil, err
	}
	second, secondFile, err := draft.Render(filepath.Join(outDir, "candidate.png"), scale, "")
	if err != nil {
		return nil, err
	}
	allChanges := changedPixelMask(first, second)
	protected := make(map[string]any, len(identity))
	tempDir, err := os.MkdirTemp(outDir, "wardrobe-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tempDir)
	scratch := filepath.Join(tempDir, "layer.png")
	for _, layer := range identity {
		a, aFile, err := renderScratch(base, scratch, scale, layer)
		if err != nil {
			return nil, err
		}
		b, bFile, err := renderScratch(draft, scratch, scale, layer)
		if err != nil {
			return nil, err
		}
		pc := PixelChange(changedPixelMask(a, b))
		pc["base_name"] = base.Layers[layer]
		pc["candidate_name"] = draft.Layers[layer]
		pc["base_sha256"] = aFile.SHA256
		pc["candidate_sha256"] = bFile.SHA256
		protected[layer] = pc
	}
	baseClothes, err := renderGarments(base, garments[0], scratch, scale)
	if err != nil {
		return nil, err
	}
	draftClothes, err := renderGarments(draft, garments[1], scratch, scale)
	if err != nil {
		return nil, err
	}
	nativeChange := allChanges
	if len(regions) > 0 && scale != 1 {
		nb, _, err := renderScratch(base, scratch, 1, "")
		if err != nil {
			return nil, err
		}
		na, _, err := renderScratch(draft, scratch, 1, "")
		if err != nil {
			return nil, err
		}
		nativeChange = changedPixelMask(nb, na)
	}

	baseMask := thresholdMask(alphaChannel(baseClothes), 128)
	draftMask := thresholdMask(alphaChannel(draftClothes), 128)
	shared := pixelCount(darkerMask(baseMask, draftMask))
	oldCount, newCount := pixelCount(baseMask), pixelCount(draftMask)
	union := oldCount + newCount - shared
	var iou any
	if union > 0 {
		iou = float64(shared) / float64(union)
	}

	bg := color.NRGBA{46, 41, 49, 255}
	views := []*image.NRGBA{
		comparisonRGB(first, bg, "composite"),
		comparisonRGB(second, bg, "composite"),
	}
	overviewPath := filepath.Join(outDir, "overview.png")
	if err := savePNG(overviewPath, makeBoard(views, image.Rect(0, 0, first.Bounds().Dx(), first.Bounds().Dy()), []string{"Base", "Candidate"})); err != nil {
		return nil, err
	}
	highlights := overlay(views[1], []OverlayHighlight{{Color: "#ff6083", Mask: allChanges}})

	regionNames := make([]string, 0, len(regions))
	for name := range regions {
		regionNames = append(regionNames, name)
	}
	sort.Strings(regionNames)

	locations := make(map[string][][2]int, len(regions))
	pointSet := make(map[[2]int]struct{})
	for _, name := range regionNames {
		pts := sampleErrorPixels(nativeChange, regions[name], [2]int{0, 0}, 3)
		locations[name] = pts
		for _, pt := range pts {
			pointSet[pt] = struct{}{}
		}
	}
	points := make([][2]int, 0, len(pointSet))
	for pt := range pointSet {
		points = append(points, pt)
	}
	sort.Slice(points, func(i, j int) bool {
		if points[i][0] != points[j][0] {
			return points[i][0] < points[j][0]
		}
		return points[i][1] < points[j][1]
	})
	var hits [2]map[[2]int]any
	if len(points) > 0 {
		caps, err := run("capabilities")
		if err != nil {
			return nil, err
		}
		batchLimit, _ := asStrictInt(caps["pixel_pick_max_points"])
		for i, drawing := range []*DrawingRevision{base, draft} {
			h, err := pickHits(run, drawing.Project, drawing.Identity, points, batchLimit, tempDir)
			if err != nil {
				return nil, err
			}
			hits[i] = h
		}
	}

	details := make(map[string]any, len(regions))
	for idx, name := range regionNames {
		box := regions[name]
		rasterBox := [4]int{box[0] * scale, box[1] * scale, box[2] * scale, box[3] * scale}
		detailPath := filepath.Join(outDir, fmt.Sprintf("detail-%02d.png", idx+1))
		board := makeBoard([]*image.NRGBA{views[0], views[1], highlights},
			image.Rect(rasterBox[0], rasterBox[1], rasterBox[2], rasterBox[3]),
			[]string{"Base", "Candidate", "Changed pixels"})
		if err := savePNG(detailPath, board); err != nil {
			return nil, err
		}
		changes := PixelChange(cropGray(allChanges, image.Rect(rasterBox[0], rasterBox[1], rasterBox[2], rasterBox[3])))
		if rel, ok := changes["bounds_xyxy"].([]int); ok {
			changes["bounds_xyxy"] = []int{
				rel[0] + rasterBox[0], rel[1] + rasterBox[1],
				rel[2] + rasterBox[0], rel[3] + rasterBox[1],
			}
		}
		samples := make([]map[string]any, 0, len(locations[name]))
		for _, pt := range locations[name] {
			samples = append(samples, map[string]any{
				"xy":        []int{pt[0], pt[1]},
				"base":      hits[0][pt],
				"candidate": hits[1][pt],
			})
		}
		changes["box_xyxy"] = []int{box[0], box[1], box[2], box[3]}
		changes["raster_xyxy"] = []int{rasterBox[0], rasterBox[1], rasterBox[2], rasterBox[3]}
		changes["preview"] = detailPath
		changes["topmost_samples"] = samples
		details[name] = changes
	}

	sharedGarments := make([]string, 0)
	baseGSet := make(map[string]struct{}, len(garments[0]))
	for _, g := range garments[0] {
		baseGSet[g] = struct{}{}
	}
	for _, g := range garments[1] {
		if _, ok := baseGSet[g]; ok {
			sharedGarments = append(sharedGarments, g)
		}
	}
	sort.Strings(sharedGarments)

	clothes := PixelChange(changedPixelMask(baseClothes, draftClothes))
	clothes["base_layers"] = garments[0]
	clothes["candidate_layers"] = garments[1]
	clothes["shared_layer_ids"] = sharedGarments
	clothes["silhouette"] = map[string]any{
		"threshold":             128,
		"base_only_pixels":      oldCount - shared,
		"candidate_only_pixels": newCount - shared,
		"overlap_pixels":        shared,
		"union_pixels":          union,
		"iou":                   iou,
	}

	baseMeta := deepCloneMap(base.Identity)
	baseMeta["project"] = base.Project
	baseMeta["image"] = map[string]any{"path": firstFile.Path, "sha256": firstFile.SHA256}
	draftMeta := deepCloneMap(draft.Identity)
	draftMeta["project"] = draft.Project
	draftMeta["image"] = map[string]any{"path": secondFile.Path, "sha256": secondFile.SHA256}

	return map[string]any{
		"base":             baseMeta,
		"candidate":        draftMeta,
		"canvas_px":        []int{base.Canvas[0], base.Canvas[1]},
		"raster_scale":     scale,
		"raster_px":        []int{first.Bounds().Dx(), first.Bounds().Dy()},
		"overview":         overviewPath,
		"composite":        PixelChange(allChanges),
		"protected_layers": protected,
		"garments":         clothes,
		"regions":          details,
		"human_review":     "pending",
	}, nil
}
