package pilot

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"runtime"
	"sync"
)

const (
	InochiProfile  = "inochi2d-0.8"
	MaxInochiBytes = 192 << 20
	inochiUnsetID  = ^uint32(0)
)

type InochiReport struct {
	Compatibility []InochiFeature   `json:"compatibility,omitempty"`
	Physics       int               `json:"physics_count,omitempty"`
	Canvas        [2]int            `json:"canvas_px"`
	RasterScale   int               `json:"raster_scale,omitempty"`
	StageZoom     int               `json:"stage_zoom,omitempty"`
	Parts         []InochiPartInfo  `json:"parts"`
	Groups        []InochiGroupInfo `json:"groups,omitempty"`
	DisabledParts []string          `json:"disabled_part_ids,omitempty"`
	Unassigned    []string          `json:"unassigned_mark_ids,omitempty"`
	Parameters    int               `json:"parameter_count"`
	Tracking      int               `json:"tracking_binding_count"`
}

type InochiPartInfo struct {
	Masks []InochiMaskSource `json:"masks,omitempty"`
	Bake  TextureBake        `json:"-"`
	MotionTextureInfo
	NodeID     uint32      `json:"node_id"`
	MaskNodeID uint32      `json:"mask_node_id,omitempty"`
	Pivot      *[2]float64 `json:"pivot_xy_px,omitempty"`
	GroupID    string      `json:"group_id,omitempty"`
	Grid       *InochiGrid `json:"grid,omitempty"`
}

type InochiGroupInfo struct {
	Parent string     `json:"parent_id,omitempty"`
	ID     string     `json:"group_id"`
	Name   string     `json:"name"`
	NodeID uint32     `json:"node_id"`
	Pivot  [2]float64 `json:"pivot_xy_px"`
	Parts  []string   `json:"part_ids"`
}

type inochiNode struct {
	ID        uint32          `json:"uuid"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Enabled   bool            `json:"enabled"`
	ZSort     int             `json:"zsort"`
	Transform inochiTransform `json:"transform"`
	Children  []*inochiNode   `json:"children,omitempty"`
	*inochiDrawable
	*inochiPhysics
}

type inochiTransform struct {
	Translation [3]float64 `json:"trans"`
	Rotation    [3]float64 `json:"rot"`
	Scale       [2]float64 `json:"scale"`
}

type inochiMesh struct {
	Vertices []float64 `json:"verts"`
	UV       []float64 `json:"uvs"`
	Indices  []int     `json:"indices"`
	Origin   [2]int    `json:"origin"`
}

type inochiMask struct {
	Source uint32 `json:"source"`
	Mode   string `json:"mode"`
}

type inochiDrawable struct {
	Mesh          inochiMesh   `json:"mesh"`
	Textures      [3]uint32    `json:"textures"`
	BlendMode     string       `json:"blend_mode"`
	MaskThreshold float32      `json:"mask_threshold"`
	Opacity       float32      `json:"opacity"`
	Masks         []inochiMask `json:"masks,omitempty"`
}

// WriteInochi exports the saved motion stack as an Inochi2D 0.8 puppet with
// one rectangular mesh per part, runtime masks and explicit pose controls.
func WriteInochi(ctx context.Context, w io.Writer, rev Revision, rig InochiRig) (InochiReport, error) {
	return WriteInochiAtScale(ctx, w, rev, rig, 1, 1)
}

// WriteInochiAtScale rasterizes textures at scale and applies stageZoom above the rig.
func WriteInochiAtScale(ctx context.Context, w io.Writer, rev Revision, rig InochiRig, scale, stageZoom int) (InochiReport, error) {
	if err := checkRasterScale(rev, scale); err != nil {
		return InochiReport{}, err
	}
	if stageZoom != 1 && stageZoom != 2 {
		return InochiReport{}, fmt.Errorf("E_SCHEMA: Inochi stage zoom must be 1 or 2")
	}
	if err := rev.checkDrawingIndex(); err != nil {
		return InochiReport{}, fmt.Errorf("E_STALE: %w", err)
	}
	layout, err := rev.resolveMotion()
	if err != nil {
		return InochiReport{}, err
	}
	if len(layout.drawings) == 0 {
		return InochiReport{}, motionError("", "INP export needs enabled motion parts")
	}
	report := InochiReport{
		Canvas: [2]int{rev.Width * scale, rev.Height * scale}, DisabledParts: layout.disabled, Unassigned: layout.unassigned,
	}
	if scale != 1 {
		report.RasterScale = scale
	}
	if stageZoom != 1 {
		report.StageZoom = stageZoom
	}
	if rig.Rest != nil {
		if err := rev.checkRest(layout, rig); err != nil {
			return InochiReport{}, err
		}
	}
	scene, err := rev.compileScene(layout, rig, scale)
	if err != nil {
		return InochiReport{}, err
	}
	root, targets, parents, outputCenter := scene.root, scene.targets, scene.parents, scene.center
	parameters, tracking := scene.parameters, scene.tracking
	report.Groups, report.Parameters, report.Tracking = scene.groups, len(parameters), len(tracking)
	report.Physics = len(rig.Pendulums)
	factor := float64(scale)
	var textures bytes.Buffer
	type bakedInochiPart struct {
		bounds     image.Rectangle
		maxResidue int
		png        []byte
		err        error
	}
	baked := make([]bakedInochiPart, len(layout.drawings))
	if len(layout.drawings) > 0 {
		workers := min(runtime.GOMAXPROCS(0), len(layout.drawings), 8)
		pctx, cancel := context.WithCancel(ctx)
		defer cancel()
		jobs := make(chan int, len(layout.drawings))
		for idx := range layout.drawings {
			jobs <- idx
		}
		close(jobs)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				pass := rasterPass{scale: scale}
				for idx := range jobs {
					if pctx.Err() != nil {
						baked[idx].err = pctx.Err()
						continue
					}
					drawing := layout.drawings[idx]
					part := drawing.part
					rgba, rerr := renderMotionTexture(pctx, rev, drawing, &pass, nil)
					if rerr != nil {
						baked[idx].err = rerr
						cancel()
						continue
					}
					bounds := alphaBounds(rgba)
					if bounds.Empty() {
						baked[idx].err = motionError(part.ID, "Inochi mesh needs a nonempty texture")
						cancel()
						continue
					}
					if rig.Rest != nil {
						rest := rig.Rest[part.ID]
						crop := rest.rect(scale)
						if !bounds.In(crop) {
							baked[idx].err = fmt.Errorf("E_REBIND: %s extends beyond the registered crop", part.ID)
							cancel()
							continue
						}
						bounds = crop
					}
					maxResidue := 0
					// INP 0.8 loads texture channels directly into the premultiplied
					// renderer. Use PNG to keep the resulting bytes lossless.
					for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
						if pctx.Err() != nil {
							baked[idx].err = pctx.Err()
							break
						}
						start := rgba.PixOffset(bounds.Min.X, y)
						row := rgba.Pix[start : start+4*bounds.Dx()]
						for x := 0; x < len(row); x += 4 {
							alpha := uint16(row[x+3])
							for channel := 0; channel < 3; channel++ {
								product := int(row[x+channel]) * int(alpha)
								rounded := (product + 127) / 255
								maxResidue = max(maxResidue, product-rounded*255, rounded*255-product)
								row[x+channel] = uint8(rounded)
							}
						}
					}
					if baked[idx].err != nil {
						continue
					}
					var pngBuf bytes.Buffer
					if eerr := EncodePNG(&pngBuf, rgba.SubImage(bounds)); eerr != nil {
						baked[idx].err = eerr
						cancel()
						continue
					}
					baked[idx] = bakedInochiPart{bounds: bounds, maxResidue: maxResidue, png: pngBuf.Bytes()}
				}
			}()
		}
		wg.Wait()
	}
	for index, drawing := range layout.drawings {
		if baked[index].err != nil {
			return InochiReport{}, baked[index].err
		}
		part := drawing.part
		bounds := baked[index].bounds
		maxResidue := baked[index].maxResidue
		pivotX := float64(bounds.Min.X) + float64(bounds.Dx())/2
		pivotY := float64(bounds.Min.Y) + float64(bounds.Dy())/2
		var explicitPivot *[2]float64
		if pivot := rig.Pivots[part.ID]; pivot != nil {
			pivotX, pivotY = float64(pivot[0])*factor, float64(pivot[1])*factor
			explicitPivot = &[2]float64{pivotX, pivotY}
		}
		x0, y0 := float64(bounds.Min.X)-pivotX, float64(bounds.Min.Y)-pivotY
		x1, y1 := float64(bounds.Max.X)-pivotX, float64(bounds.Max.Y)-pivotY
		parent, parentPivot := root, outputCenter
		groupID := ""
		if group, assigned := parents[part.ID]; assigned {
			parent, parentPivot, groupID = group.Node, group.Info.Pivot, group.Info.ID
		}
		node := newInochiNode(targets[part.ID].ID, part.Name, "Part", [2]float64{pivotX - parentPivot[0], pivotY - parentPivot[1]})
		node.ZSort = -index
		node.inochiDrawable = &inochiDrawable{
			Mesh: inochiMesh{
				Vertices: []float64{x0, y0, x0, y1, x1, y0, x1, y1},
				UV:       []float64{0, 0, 0, 1, 1, 0, 1, 1},
				Indices:  []int{0, 1, 2, 2, 1, 3},
			},
			Textures:  [3]uint32{uint32(index), inochiUnsetID, inochiUnsetID},
			BlendMode: "Normal", MaskThreshold: 0.5, Opacity: 1,
		}
		info := InochiPartInfo{
			MotionTextureInfo: MotionTextureInfo{PartID: part.ID, Name: part.Name, Canvas: report.Canvas,
				Bounds: [4]int{bounds.Min.X, bounds.Min.Y, bounds.Dx(), bounds.Dy()}, DynamicClip: part.Clip},
			NodeID: node.ID, Pivot: explicitPivot, GroupID: groupID,
		}
		if grid, enabled := rig.Meshes[part.ID]; enabled {
			node.Mesh = grid.mesh(x0, y0, x1, y1)
			info.Grid = &grid
		}
		if part.Clip != nil {
			info.MaskNodeID = targets[part.Clip.TargetPartID].ID
			node.Masks = []inochiMask{{Source: info.MaskNodeID, Mode: "Mask"}}
		}
		info.Masks = rig.Masks[part.ID]
		for _, src := range info.Masks {
			node.Masks = append(node.Masks, inochiMask{Source: targets[src.Part].ID, Mode: src.Mode})
		}
		parent.Children = append(parent.Children, node)
		info.Bake = TextureBake{Crop: info.Bounds, Scale: scale, Samples: bounds.Dx() * bounds.Dy(), MaxError: float64(maxResidue) / 255}
		report.Parts = append(report.Parts, info)
		pngBytes := baked[index].png
		if textures.Len()+5+len(pngBytes) > MaxInochiBytes {
			return InochiReport{}, fmt.Errorf("E_RESOURCE_LIMIT: INP exceeds %d bytes", MaxInochiBytes)
		}
		textures.Write(binary.BigEndian.AppendUint32(nil, uint32(len(pngBytes))))
		textures.WriteByte(0)
		textures.Write(pngBytes)
	}

	name := rev.Brief.Title
	if name == "" {
		name = "Dezirobroso"
	}
	// Session uses a fixed 0.5 camera zoom. A parent node can increase
	// the capture footprint while keeping motion channels under their own root.
	if stageZoom != 1 {
		stage := newInochiNode(inochiUnsetID-2, "Session Stage", "Node", [2]float64{})
		stage.Transform.Scale = [2]float64{float64(stageZoom), float64(stageZoom)}
		stage.Children = []*inochiNode{root}
		root = stage
	}
	payload, err := json.Marshal(map[string]any{
		"meta":    map[string]any{"name": name, "version": "v0.8.6", "thumbnailId": inochiUnsetID},
		"physics": map[string]float64{"pixelsPerMeter": 1000, "gravity": 9.8},
		"nodes":   root, "param": parameters,
	})
	if err != nil {
		return InochiReport{}, err
	}
	var header bytes.Buffer
	header.WriteString("TRNSRTS\x00")
	header.Write(binary.BigEndian.AppendUint32(nil, uint32(len(payload))))
	header.Write(payload)
	header.WriteString("TEX_SECT")
	header.Write(binary.BigEndian.AppendUint32(nil, uint32(len(layout.drawings))))
	if len(tracking) > 0 {
		const bindingKey = "com.inochi2d.inochi-session.bindings"
		data, err := json.Marshal(tracking)
		if err != nil {
			return InochiReport{}, err
		}
		textures.WriteString("EXT_SECT")
		textures.Write(binary.BigEndian.AppendUint32(nil, 1))
		textures.Write(binary.BigEndian.AppendUint32(nil, uint32(len(bindingKey))))
		textures.WriteString(bindingKey)
		textures.Write(binary.BigEndian.AppendUint32(nil, uint32(len(data))))
		textures.Write(data)
	}
	if header.Len()+textures.Len() > MaxInochiBytes {
		return InochiReport{}, fmt.Errorf("E_RESOURCE_LIMIT: INP exceeds %d bytes", MaxInochiBytes)
	}
	if err := ctx.Err(); err != nil {
		return InochiReport{}, err
	}
	if _, err := header.WriteTo(w); err != nil {
		return InochiReport{}, err
	}
	_, err = textures.WriteTo(w)
	return report, err
}

type inochiScene struct {
	root       *inochiNode
	targets    map[string]inochiTarget
	parents    map[string]inochiGroup
	center     [2]float64
	groups     []InochiGroupInfo
	parameters []inochiParameter
	tracking   []inochiSessionBinding
}

func (rev Revision) compileScene(layout motionLayout, rig InochiRig, scale int) (*inochiScene, error) {
	if err := rig.checkMasks(layout); err != nil {
		return nil, err
	}
	factor := float64(scale)
	const rootID = inochiUnsetID - 1
	center := [2]float64{float64(rev.Width) / 2, float64(rev.Height) / 2}
	outputCenter := [2]float64{center[0] * factor, center[1] * factor}
	root := newInochiNode(rootID, "Root", "Node", [2]float64{})
	targets := make(map[string]inochiTarget, len(layout.drawings)+len(rig.Groups))
	targets["root"] = inochiTarget{ID: rootID, Group: true, node: root, pivot: outputCenter}
	idOwners := make(map[uint32]string, len(targets))
	selected := make(map[string]bool)
	for _, drawing := range layout.drawings {
		id := drawing.part.ID
		nodeID := PartNodeID(id)
		if other, used := idOwners[nodeID]; used {
			return nil, motionError(id, "Inochi node ID collides with part %q", other)
		}
		targets[id], idOwners[nodeID] = inochiTarget{ID: nodeID}, id
		for _, index := range drawing.indices {
			selected[rev.Frozen[index].ID] = true
		}
	}
	for id, grid := range rig.Meshes {
		target := targets[id]
		if grid.Topology != nil {
			if target.ID == 0 || grid.Columns != 0 || grid.Rows != 0 {
				return nil, fmt.Errorf("E_INOCHI_RIG: invalid custom mesh target %q or conflicting grid", id)
			}
			if err := grid.Topology.validate(); err != nil {
				return nil, fmt.Errorf("E_INOCHI_RIG: mesh %q: %w", id, err)
			}
			target.MeshVertices = len(grid.Topology.XY) / 2
			targets[id] = target
			continue
		}
		if target.ID == 0 || target.Group || grid.Columns < 2 || grid.Columns > 32 || grid.Rows < 2 || grid.Rows > 32 {
			return nil, fmt.Errorf("E_INOCHI_RIG: mesh grid for %q needs an enabled part and 2 to 32 rows and columns", id)
		}
		target.MeshVertices = grid.Columns * grid.Rows
		targets[id] = target
	}
	if err := rev.checkDrawing(func(_ Layer, mark Mark) bool { return selected[mark.ID] }); err != nil {
		return nil, fmt.Errorf("E_STALE: %w", err)
	}
	parents, groups, err := buildInochiGroups(rig.Groups, targets, idOwners, center, factor, root)
	if err != nil {
		return nil, err
	}

	parameters, tracking, err := rig.compile(targets)
	if err != nil {
		return nil, err
	}
	if scale != 1 {
		for _, parameter := range parameters {
			for _, binding := range parameter.Bindings {
				if binding.Name == "transform.t.x" || binding.Name == "transform.t.y" {
					for i := range binding.Values {
						for j := range binding.Values[i] {
							binding.Values[i][j] *= float32(scale)
						}
					}
				}
				for _, frame := range binding.DeformValues {
					for _, cell := range frame {
						for j, offset := range cell {
							cell[j] = [2]float32{offset[0] * float32(scale), offset[1] * float32(scale)}
						}
					}
				}
			}
		}
	}

	for id, pivot := range rig.Pivots {
		if targets[id].ID == 0 || targets[id].Group || !inochiPivotInCanvas(pivot, center) {
			return nil, fmt.Errorf("E_INOCHI_RIG: pivot for %q needs an enabled part and two in-canvas coordinates", id)
		}
	}

	scene := &inochiScene{root, targets, parents, outputCenter, groups, parameters, tracking}
	if err := scene.addPendulums(rig, idOwners, factor); err != nil {
		return nil, err
	}
	return scene, nil
}
