package pilot

import (
	"context"
	"dezirobroso/internal/skeleton"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"sort"
	"strings"
)

// BuildSkeletonExportDoc converts a Revision's enabled MotionParts, meshes,
// rasterized PNG images, optional Skeleton, and parametric deformations into
// a skeleton.ExportDoc suitable for Spine 4.x and Godot 4.x export.
func BuildSkeletonExportDoc(ctx context.Context, rev *Revision, rig *InochiRig, scale int) (skeleton.ExportDoc, error) {
	if rev == nil {
		return skeleton.ExportDoc{}, errors.New("E_SCHEMA: nil revision")
	}
	if scale <= 0 {
		scale = 1
	}
	if err := checkRasterScale(*rev, scale); err != nil {
		return skeleton.ExportDoc{}, err
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return skeleton.ExportDoc{}, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return skeleton.ExportDoc{}, err
	}
	if len(layout.drawings) == 0 {
		return skeleton.ExportDoc{}, motionError("", "skeleton export needs enabled motion parts")
	}

	var effRig InochiRig
	if rig != nil {
		effRig = *rig
	} else if rev.Rig != nil {
		effRig = *rev.Rig
	}

	width := rev.Width * scale
	height := rev.Height * scale
	factor := float64(scale)
	pass := rasterPass{scale: scale}

	// Assign unique part export names (using MotionPart.Name, disambiguating duplicates).
	usedNames := make(map[string]int, len(layout.drawings))
	exportNameByID := make(map[string]string, len(layout.drawings))
	rawNameCount := make(map[string]int, len(layout.drawings))
	for _, d := range layout.drawings {
		rawNameCount[d.part.Name]++
	}
	for i, d := range layout.drawings {
		base := strings.TrimSpace(d.part.Name)
		if base == "" {
			base = fmt.Sprintf("part_%d", i)
		}
		name := base
		if cnt := usedNames[name]; cnt > 0 {
			name = fmt.Sprintf("%s_%d", base, cnt+1)
		}
		usedNames[base]++
		exportNameByID[d.part.ID] = name
	}

	// Build or clone skeleton.
	skel, err := resolveExportSkeleton(effRig, layout, exportNameByID, rawNameCount, width, height, factor)
	if err != nil {
		return skeleton.ExportDoc{}, err
	}

	// Determine default bone attachment per part from groups or skeleton skin.
	partBone := make(map[string]string, len(layout.drawings))
	groupNameByID := make(map[string]string, len(effRig.Groups))
	for _, g := range effRig.Groups {
		groupNameByID[g.ID] = g.Name
	}
	for _, g := range effRig.Groups {
		if _, ok := skel.BoneByName(g.Name); ok {
			for _, pid := range g.Parts {
				partBone[pid] = g.Name
			}
		}
	}
	rootBone := skel.Bones[0].Name
	for _, b := range skel.Bones {
		if b.Parent == "" {
			rootBone = b.Name
			break
		}
	}

	parts := make([]skeleton.ExportPart, 0, len(layout.drawings))
	partVertCounts := make(map[string]int, len(layout.drawings))
	for idx, d := range layout.drawings {
		part := d.part
		rgba, err := renderMotionTexture(ctx, *rev, d, &pass, nil)
		if err != nil {
			return skeleton.ExportDoc{}, err
		}
		bounds := alphaBounds(rgba)
		if bounds.Empty() {
			return skeleton.ExportDoc{}, motionError(part.ID, "skeleton export needs a nonempty texture")
		}
		if effRig.Rest != nil {
			if rest, ok := effRig.Rest[part.ID]; ok {
				crop := rest.rect(scale)
				if !crop.Empty() && bounds.In(crop) {
					bounds = crop
				}
			}
		}
		cropped := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
		draw.Draw(cropped, cropped.Bounds(), rgba, bounds.Min, draw.Src)

		x0, y0 := float64(bounds.Min.X), float64(bounds.Min.Y)
		x1, y1 := float64(bounds.Max.X), float64(bounds.Max.Y)
		grid, hasGrid := effRig.Meshes[part.ID]
		if !hasGrid {
			grid = InochiGrid{Columns: 2, Rows: 2}
		}
		mesh := grid.mesh(x0, y0, x1, y1)
		nVerts := len(mesh.Vertices) / 2
		verts := make([][2]float64, nVerts)
		uvs := make([][2]float64, nVerts)
		for i := range nVerts {
			verts[i] = [2]float64{mesh.Vertices[2*i], mesh.Vertices[2*i+1]}
			uvs[i] = [2]float64{mesh.UV[2*i], mesh.UV[2*i+1]}
		}
		tris := make([][3]int, len(mesh.Indices)/3)
		for i := range tris {
			tris[i] = [3]int{mesh.Indices[3*i], mesh.Indices[3*i+1], mesh.Indices[3*i+2]}
		}

		expName := exportNameByID[part.ID]
		boneName := partBone[part.ID]
		if boneName == "" {
			if ps, ok := skel.Skin[expName]; ok && len(ps.Vertices) > 0 && len(ps.Vertices[0].Weights) > 0 {
				boneName = ps.Vertices[0].Weights[0].Bone
			}
		}
		if boneName == "" {
			boneName = rootBone
		}
		partVertCounts[part.ID] = nVerts
		parts = append(parts, skeleton.ExportPart{
			Name:      expName,
			Slot:      expName,
			Bone:      boneName,
			ZOrder:    idx,
			Vertices:  verts,
			UVs:       uvs,
			Triangles: tris,
			Image:     cropped,
			TexWidth:  bounds.Dx(),
			TexHeight: bounds.Dy(),
		})
	}

	// Sample 1D parametric deformations into Spine deform tracks (when present).
	deformTracks := buildExportDeformTracks(effRig, exportNameByID, partVertCounts, factor)

	title := rev.Brief.Title
	if title == "" {
		title = "Dezirobroso"
	}
	return skeleton.ExportDoc{
		Name:          title,
		Width:         width,
		Height:        height,
		FPS:           30,
		YDown:         true,
		Skeleton:      skel,
		Parts:         parts,
		DeformTracks:  deformTracks,
		SkinMode:      skeleton.SkinDQS,
		GodotUseIKMod: len(skel.IK) > 0,
	}, nil
}

// ExportSpine exports a Revision + InochiRig into a Spine 4.x directory
// containing <name>.json, <name>.atlas, packed PNG atlas, and images/*.png.
func ExportSpine(rev *Revision, rig *InochiRig, outDir string) error {
	if strings.TrimSpace(outDir) == "" {
		return errors.New("E_SCHEMA: Spine export requires an output directory")
	}
	doc, err := BuildSkeletonExportDoc(context.Background(), rev, rig, 1)
	if err != nil {
		return err
	}
	return skeleton.ExportSpine(doc, outDir)
}

// ExportGodot exports a Revision + InochiRig into a Godot 4.x directory
// containing <name>.tscn and textures/*.png.
func ExportGodot(rev *Revision, rig *InochiRig, outDir string) error {
	if strings.TrimSpace(outDir) == "" {
		return errors.New("E_SCHEMA: Godot export requires an output directory")
	}
	doc, err := BuildSkeletonExportDoc(context.Background(), rev, rig, 1)
	if err != nil {
		return err
	}
	return skeleton.ExportGodot(doc, outDir)
}

func resolveExportSkeleton(
	rig InochiRig,
	layout motionLayout,
	exportNameByID map[string]string,
	rawNameCount map[string]int,
	width, height int,
	scale float64,
) (*skeleton.Skeleton, error) {
	if rig.Skeleton != nil && len(rig.Skeleton.Bones) > 0 {
		if err := rig.Skeleton.Validate(); err != nil {
			return nil, fmt.Errorf("E_INOCHI_RIG: skeleton: %w", err)
		}
		cloned := *rig.Skeleton
		cloned.Bones = make([]skeleton.Bone, len(rig.Skeleton.Bones))
		for i, b := range rig.Skeleton.Bones {
			b.X *= scale
			b.Y *= scale
			b.Length *= scale
			cloned.Bones[i] = b
		}
		if len(rig.Skeleton.Skin) > 0 {
			cloned.Skin = make(map[string]skeleton.PartSkin, len(rig.Skeleton.Skin))
			// Map part IDs / unique MotionPart names -> ExportPart.Name.
			partNameToExport := make(map[string]string, len(layout.drawings))
			for _, d := range layout.drawings {
				exp := exportNameByID[d.part.ID]
				partNameToExport[d.part.ID] = exp
				if rawNameCount[d.part.Name] == 1 {
					partNameToExport[d.part.Name] = exp
				}
			}
			for key, ps := range rig.Skeleton.Skin {
				target := key
				if mapped, ok := partNameToExport[key]; ok {
					target = mapped
				}
				cloned.Skin[target] = ps
			}
		}
		return &cloned, nil
	}

	// Synthesize a clean root + group bone hierarchy when rig has no explicit Skeleton.
	rootX, rootY := float64(width)/2, float64(height)/2
	s := &skeleton.Skeleton{
		Name: "Root",
		Bones: []skeleton.Bone{{
			Name: "root",
			X:    rootX,
			Y:    rootY,
		}},
	}
	if len(rig.Groups) == 0 {
		return s, nil
	}
	groupByID := make(map[string]InochiGroup, len(rig.Groups))
	for _, g := range rig.Groups {
		groupByID[g.ID] = g
	}
	boneNameByGroup := make(map[string]string, len(rig.Groups))
	usedBoneNames := map[string]bool{"root": true}
	for _, g := range rig.Groups {
		bn := strings.TrimSpace(g.Name)
		if bn == "" {
			bn = "group"
		}
		if usedBoneNames[bn] {
			for n := 2; ; n++ {
				cand := fmt.Sprintf("%s_%d", bn, n)
				if !usedBoneNames[cand] {
					bn = cand
					break
				}
			}
		}
		usedBoneNames[bn] = true
		boneNameByGroup[g.ID] = bn
	}
	// Topological emit of group bones.
	emitted := map[string]bool{}
	var emitGroup func(id string, depth int)
	emitGroup = func(id string, depth int) {
		if emitted[id] || depth > 32 {
			return
		}
		g, ok := groupByID[id]
		if !ok {
			return
		}
		parentName := "root"
		px, py := rootX, rootY
		if g.Parent != "" && g.Parent != "root" {
			if pg, ok := groupByID[g.Parent]; ok {
				emitGroup(g.Parent, depth+1)
				parentName = boneNameByGroup[g.Parent]
				if len(pg.Pivot) == 2 {
					px, py = float64(pg.Pivot[0])*scale, float64(pg.Pivot[1])*scale
				}
			}
		}
		gx, gy := rootX, rootY
		if len(g.Pivot) == 2 {
			gx, gy = float64(g.Pivot[0])*scale, float64(g.Pivot[1])*scale
		}
		s.Bones = append(s.Bones, skeleton.Bone{
			Name:   boneNameByGroup[id],
			Parent: parentName,
			X:      gx - px,
			Y:      gy - py,
		})
		emitted[id] = true
	}
	ids := make([]string, 0, len(rig.Groups))
	for _, g := range rig.Groups {
		ids = append(ids, g.ID)
	}
	sort.Strings(ids)
	for _, id := range ids {
		emitGroup(id, 0)
	}
	return s, nil
}

func buildExportDeformTracks(rig InochiRig, exportNameByID map[string]string, partVertCounts map[string]int, scale float64) map[string]map[string][]skeleton.ExportDeformFrame {
	var tracks map[string]map[string][]skeleton.ExportDeformFrame
	for _, p := range rig.Parameters {
		if len(p.Deformations) == 0 || len(p.KeysY) > 0 {
			continue
		}
		keys := p.Keys
		if len(keys) == 0 {
			keys = []float32{-1, 0, 1}
		}
		if len(keys) < 2 {
			continue
		}
		lo, hi := float64(keys[0]), float64(keys[len(keys)-1])
		if hi <= lo {
			continue
		}
		for _, df := range p.Deformations {
			expName, ok := exportNameByID[df.PartID]
			if !ok || len(df.Offsets) != len(keys) {
				continue
			}
			expectedVerts := partVertCounts[df.PartID]
			frames := make([]skeleton.ExportDeformFrame, 0, len(df.Offsets))
			valid := true
			for ki, frame := range df.Offsets {
				if len(frame) != expectedVerts {
					valid = false
					break
				}
				deltas := make([][2]float64, expectedVerts)
				for vi, off := range frame {
					if len(off) != 2 {
						valid = false
						break
					}
					deltas[vi] = [2]float64{float64(off[0]) * scale, float64(off[1]) * scale}
				}
				if !valid {
					break
				}
				t := (float64(keys[ki]) - lo) / (hi - lo)
				frames = append(frames, skeleton.ExportDeformFrame{Time: t, Deltas: deltas})
			}
			if !valid || len(frames) == 0 {
				continue
			}
			if tracks == nil {
				tracks = make(map[string]map[string][]skeleton.ExportDeformFrame)
			}
			clipName := "param_" + p.Name
			if tracks[clipName] == nil {
				tracks[clipName] = make(map[string][]skeleton.ExportDeformFrame)
			}
			tracks[clipName][expName] = frames
		}
	}
	return tracks
}
