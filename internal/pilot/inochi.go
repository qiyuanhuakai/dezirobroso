package pilot

import (
	"bytes"
	"context"
	"dezirobroso/internal/normalmap"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"runtime"
	"strings"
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
	Animations    int               `json:"animation_count,omitempty"`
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
	Kind   string     `json:"kind,omitempty"`
	NodeID uint32     `json:"node_id"`
	Pivot  [2]float64 `json:"pivot_xy_px"`
	Parts  []string   `json:"part_ids"`
}

type inochiNodeBase struct {
	ID        uint32          `json:"uuid"`
	Name      string          `json:"name"`
	Type      string          `json:"type"`
	Enabled   bool            `json:"enabled"`
	ZSort     float64         `json:"zsort"`
	Transform inochiTransform `json:"transform"`
	Children  []*inochiNode   `json:"children,omitempty"`
}

type inochiNode struct {
	inochiNodeBase
	*inochiDrawable
	*inochiPhysics
	composite    *inochiComposite
	meshGroup    *inochiMeshGroup
	pathDeformer *inochiNijilivePathDeformer
	gridDeformer *inochiNijiliveGridDeformer
}

func (n inochiNode) MarshalJSON() ([]byte, error) {
	switch {
	case n.inochiDrawable != nil:
		return json.Marshal(struct {
			inochiNodeBase
			*inochiDrawable
		}{n.inochiNodeBase, n.inochiDrawable})
	case n.composite != nil:
		return json.Marshal(struct {
			inochiNodeBase
			*inochiComposite
		}{n.inochiNodeBase, n.composite})
	case n.meshGroup != nil:
		return json.Marshal(struct {
			inochiNodeBase
			*inochiMeshGroup
		}{n.inochiNodeBase, n.meshGroup})
	case n.inochiPhysics != nil:
		return json.Marshal(struct {
			inochiNodeBase
			*inochiPhysics
		}{n.inochiNodeBase, n.inochiPhysics})
	case n.pathDeformer != nil:
		return json.Marshal(struct {
			inochiNodeBase
			*inochiNijilivePathDeformer
		}{n.inochiNodeBase, n.pathDeformer})
	case n.gridDeformer != nil:
		return json.Marshal(struct {
			inochiNodeBase
			*inochiNijiliveGridDeformer
		}{n.inochiNodeBase, n.gridDeformer})
	default:
		return json.Marshal(n.inochiNodeBase)
	}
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
	Mesh             inochiMesh          `json:"mesh"`
	Textures         [3]uint32           `json:"textures"`
	BlendMode        string              `json:"blend_mode"`
	Tint             *[3]float64         `json:"tint,omitempty"`
	ScreenTint       *[3]float64         `json:"screenTint,omitempty"`
	EmissionStrength *float64            `json:"emissionStrength,omitempty"`
	MaskThreshold    float32             `json:"mask_threshold"`
	Opacity          float32             `json:"opacity"`
	Masks            []inochiMask        `json:"masks,omitempty"`
	Welded           []inochiNijiliveWeld `json:"welded,omitempty"`
}

type inochiComposite struct {
	BlendMode          string       `json:"blend_mode"`
	Tint               *[3]float64  `json:"tint,omitempty"`
	ScreenTint         *[3]float64  `json:"screenTint,omitempty"`
	MaskThreshold      float32      `json:"mask_threshold"`
	Opacity            float32      `json:"opacity"`
	PropagateMeshGroup bool         `json:"propagate_meshgroup"`
	Masks              []inochiMask `json:"masks,omitempty"`
}

type inochiMeshGroup struct {
	Mesh               inochiMesh `json:"mesh"`
	DynamicDeformation bool       `json:"dynamic_deformation"`
	TranslateChildren  bool       `json:"translate_children"`
}

type bakedInochiPart struct {
	bounds     image.Rectangle
	maxResidue int
	png        []byte
	straight   *image.NRGBA
	err        error
}

// WriteInochi exports the saved motion stack as an Inochi2D 0.8 puppet with
// one rectangular mesh per part, runtime masks and explicit pose controls.
func WriteInochi(ctx context.Context, w io.Writer, rev Revision, rig InochiRig) (InochiReport, error) {
	return WriteInochiWithOptions(ctx, w, rev, rig, InochiWriteOptions{Scale: 1, StageZoom: 1, Profile: ProfileStockInochi08})
}

// WriteInochiAtScale rasterizes textures at scale and applies stageZoom above the rig.
func WriteInochiAtScale(ctx context.Context, w io.Writer, rev Revision, rig InochiRig, scale, stageZoom int) (InochiReport, error) {
	return WriteInochiWithOptions(ctx, w, rev, rig, InochiWriteOptions{Scale: scale, StageZoom: stageZoom, Profile: ProfileStockInochi08})
}

// WriteInochiWithOptions exports the saved motion stack as an Inochi2D .inp
// using the requested raster scale, stage zoom, and export profile
// (ProfileStockInochi08 default vs ProfileNijiliveExt).
func WriteInochiWithOptions(ctx context.Context, w io.Writer, rev Revision, rig InochiRig, opts InochiWriteOptions) (InochiReport, error) {
	scale := opts.Scale
	if scale == 0 {
		scale = 1
	}
	stageZoom := opts.StageZoom
	if stageZoom == 0 {
		stageZoom = 1
	}
	if !ValidInochiProfile(opts.Profile) {
		return InochiReport{}, fmt.Errorf("E_UNSUPPORTED_PROFILE: INP profile %q is unavailable", opts.Profile)
	}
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
	if rig.Rest != nil {
		if err := rev.checkRest(layout, rig); err != nil {
			return InochiReport{}, err
		}
	}
	selected := make(map[string]bool)
	for _, drawing := range layout.drawings {
		for _, idx := range drawing.indices {
			selected[rev.Frozen[idx].ID] = true
		}
	}
	if err := rev.checkDrawing(func(_ Layer, mark Mark) bool { return selected[mark.ID] }); err != nil {
		return InochiReport{}, fmt.Errorf("E_STALE: %w", err)
	}
	if rig.Skeleton == nil {
		// Validate rig eagerly before rasterizing when no skeleton lowering depends on pixel bounds.
		if _, err := rev.compileScene(layout, rig, scale); err != nil {
			return InochiReport{}, err
		}
	} else if err := rig.Skeleton.Validate(); err != nil {
		return InochiReport{}, fmt.Errorf("E_INOCHI_RIG: skeleton: %w", err)
	}

	partStyleByID := make(map[string]InochiPartStyle, len(rig.PartStyles))
	for _, st := range rig.PartStyles {
		partStyleByID[st.PartID] = st
	}
	partHasOpacityBind := make(map[string]bool)
	for _, param := range rig.Parameters {
		for _, ch := range param.Channels {
			if ch.Property == "opacity" {
				partHasOpacityBind[ch.PartID] = true
			}
		}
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
					texOpts := motionTextureOptions{}
					if st, ok := partStyleByID[part.ID]; ok {
						if st.Opacity != nil {
							texOpts.skipLayerOpacity = true
						}
						if st.BlendMode != "" && !strings.EqualFold(st.BlendMode, "Normal") {
							texOpts.skipLayerBlend = true
						}
					}
					if partHasOpacityBind[part.ID] {
						texOpts.skipLayerOpacity = true
					}
					if len(rig.Masks[part.ID]) > 0 {
						texOpts.skipLayerMask = true
					}
					rgba, rerr := renderMotionTextureWithOptions(pctx, rev, drawing, &pass, nil, texOpts)
					if rerr != nil {
						baked[idx].err = rerr
						cancel()
						continue
					}
					var bounds image.Rectangle
					if st, ok := partStyleByID[part.ID]; ok && st.CropPx != nil {
						c := *st.CropPx
						bounds = image.Rect(c[0]*scale, c[1]*scale, c[2]*scale, c[3]*scale).Intersect(rgba.Bounds())
						if bounds.Empty() {
							baked[idx].err = motionError(part.ID, "explicit crop_px %v is outside canvas", c)
							cancel()
							continue
						}
					} else {
						bounds = alphaBounds(rgba)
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
					}
					bakedPart, berr := premultiplyAndEncodePart(pctx, rgba, bounds)
					if berr != nil {
						baked[idx].err = berr
						cancel()
						continue
					}
					baked[idx] = bakedPart
				}
			}()
		}
		wg.Wait()
	}
	opts.Scale = scale
	opts.StageZoom = stageZoom
	vis := filterRestingMotionDrawings(&rev, layout, &rig)
	anCtx := inochiAutoNormalContext{
		hiddenParts: vis.hiddenSet,
		partRoles:   vis.partRoles,
	}
	return writeInochiFromBaked(ctx, w, rev.Brief.Title, rev.Width, rev.Height, layout, baked, rig, opts, anCtx)
}

type inochiAutoNormalContext struct {
	hiddenParts map[string]bool
	partRoles   map[string]string
}

func premultiplyAndEncodePart(ctx context.Context, rgba *image.NRGBA, bounds image.Rectangle) (bakedInochiPart, error) {
	maxResidue := 0
	// INP 0.8 loads texture channels directly into the premultiplied
	// renderer. Use PNG to keep the resulting bytes lossless.
	sub := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		if ctx != nil && ctx.Err() != nil {
			return bakedInochiPart{}, ctx.Err()
		}
		srcStart := rgba.PixOffset(bounds.Min.X, y)
		srcRow := rgba.Pix[srcStart : srcStart+4*bounds.Dx()]
		dstStart := sub.PixOffset(0, y-bounds.Min.Y)
		dstRow := sub.Pix[dstStart : dstStart+4*bounds.Dx()]
		for x := 0; x < len(srcRow); x += 4 {
			alpha := uint16(srcRow[x+3])
			for channel := 0; channel < 3; channel++ {
				product := int(srcRow[x+channel]) * int(alpha)
				rounded := (product + 127) / 255
				maxResidue = max(maxResidue, product-rounded*255, rounded*255-product)
				dstRow[x+channel] = uint8(rounded)
			}
			dstRow[x+3] = uint8(alpha)
		}
	}
	var pngBuf bytes.Buffer
	if err := EncodePNG(&pngBuf, sub); err != nil {
		return bakedInochiPart{}, err
	}
	straight := rgba.SubImage(bounds).(*image.NRGBA)
	return bakedInochiPart{bounds: bounds, maxResidue: maxResidue, png: pngBuf.Bytes(), straight: straight}, nil
}

func writeInochiFromBaked(ctx context.Context, w io.Writer, title string, width, height int, layout motionLayout, baked []bakedInochiPart, rig InochiRig, opts InochiWriteOptions, anCtx inochiAutoNormalContext) (InochiReport, error) {
	scale := opts.Scale
	if scale == 0 {
		scale = 1
	}
	stageZoom := opts.StageZoom
	if stageZoom == 0 {
		stageZoom = 1
	}
	if err := validateInochiAutoNormal("write_options", opts.AutoNormalMap); err != nil {
		return InochiReport{}, err
	}
	for index := range layout.drawings {
		if baked[index].err != nil {
			return InochiReport{}, baked[index].err
		}
	}

	compiledRig := rig
	var nijiliveExtras *nijiliveSkeletonExtras
	if rig.Skeleton != nil {
		partNames := make(map[string]string, len(layout.drawings))
		sourceBounds := make(map[string]image.Rectangle, len(layout.drawings))
		for index, drawing := range layout.drawings {
			partNames[drawing.part.ID] = drawing.part.Name
			b := baked[index].bounds
			sourceBounds[drawing.part.ID] = image.Rect(b.Min.X/scale, b.Min.Y/scale, b.Max.X/scale, b.Max.Y/scale)
		}
		var err error
		compiledRig, nijiliveExtras, err = compileSkeletonIntoRig(rig, partNames, sourceBounds, [2]int{width, height}, opts.Profile)
		if err != nil {
			return InochiReport{}, err
		}
	}

	scene, err := compileSceneForLayout(width, height, layout, compiledRig, scale)
	if err != nil {
		return InochiReport{}, err
	}
	report := InochiReport{
		Canvas: [2]int{width * scale, height * scale}, DisabledParts: layout.disabled, Unassigned: layout.unassigned,
	}
	if scale != 1 {
		report.RasterScale = scale
	}
	if stageZoom != 1 {
		report.StageZoom = stageZoom
	}
	root, targets, parents, outputCenter := scene.root, scene.targets, scene.parents, scene.center
	parameters, tracking := scene.parameters, scene.tracking
	report.Groups, report.Parameters, report.Tracking = scene.groups, len(parameters), len(tracking)
	report.Physics = len(compiledRig.Pendulums)
	report.Animations = len(scene.animations)
	factor := float64(scale)
	var textures bytes.Buffer
	texCount := uint32(0)
	appendTexture := func(pngBytes []byte) (uint32, error) {
		if textures.Len()+5+len(pngBytes) > MaxInochiBytes {
			return 0, fmt.Errorf("E_RESOURCE_LIMIT: INP exceeds %d bytes", MaxInochiBytes)
		}
		slot := texCount
		texCount++
		textures.Write(binary.BigEndian.AppendUint32(nil, uint32(len(pngBytes))))
		textures.WriteByte(0)
		textures.Write(pngBytes)
		return slot, nil
	}
	compositePartNormals, err := buildInochiCompositeAutoNormals(layout, baked, scene.styles, opts.AutoNormalMap, anCtx, report.Canvas[0], report.Canvas[1])
	if err != nil {
		return InochiReport{}, err
	}
	partBounds := make(map[string]image.Rectangle, len(layout.drawings))
	partOrder := make(map[string]int, len(layout.drawings))
	partNodes := make(map[string]*inochiNode, len(layout.drawings))
	explicitPartZ := make(map[string]bool)
	for index, drawing := range layout.drawings {
		part := drawing.part
		bounds := baked[index].bounds
		partBounds[part.ID] = bounds
		partOrder[part.ID] = index
		maxResidue := baked[index].maxResidue
		pivotX := float64(bounds.Min.X) + float64(bounds.Dx())/2
		pivotY := float64(bounds.Min.Y) + float64(bounds.Dy())/2
		var explicitPivot *[2]float64
		if pivot := compiledRig.Pivots[part.ID]; pivot != nil {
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
		albedoSlot, err := appendTexture(baked[index].png)
		if err != nil {
			return InochiReport{}, err
		}
		emissiveSlot, bumpSlot := inochiUnsetID, inochiUnsetID
		drawable := &inochiDrawable{
			Mesh: inochiMesh{
				Vertices: []float64{x0, y0, x0, y1, x1, y0, x1, y1},
				UV:       []float64{0, 0, 0, 1, 1, 0, 1, 1},
				Indices:  []int{0, 1, 2, 2, 1, 3},
			},
			Textures:      [3]uint32{albedoSlot, emissiveSlot, bumpSlot},
			BlendMode:     "Normal",
			MaskThreshold: 0.5,
			Opacity:       1,
		}
		var effectiveAutoNormal *InochiAutoNormal
		if opts.AutoNormalMap != nil && opts.AutoNormalMap.Enabled {
			effectiveAutoNormal = opts.AutoNormalMap
		}
		if style, styled := scene.styles[part.ID]; styled {
			if style.BlendMode != "" {
				drawable.BlendMode = style.BlendMode
			}
			if style.Opacity != nil {
				drawable.Opacity = float32(*style.Opacity)
			}
			if style.Tint != nil {
				t := *style.Tint
				drawable.Tint = &t
			}
			if style.ScreenTint != nil {
				st := *style.ScreenTint
				drawable.ScreenTint = &st
			}
			if style.EmissionStrength != nil {
				es := *style.EmissionStrength
				drawable.EmissionStrength = &es
			}
			if style.AlphaThreshold != nil {
				drawable.MaskThreshold = float32(*style.AlphaThreshold)
			}
			if style.EmissivePNG != "" {
				emBytes, err := readInochiExtraPNG(style.EmissivePNG)
				if err != nil {
					return InochiReport{}, fmt.Errorf("E_INOCHI_RIG: part_style %q emissive_png: %w", part.ID, err)
				}
				emissiveSlot, err = appendTexture(emBytes)
				if err != nil {
					return InochiReport{}, err
				}
			}
			if style.BumpPNG != "" {
				bumpBytes, err := readInochiExtraPNG(style.BumpPNG)
				if err != nil {
					return InochiReport{}, fmt.Errorf("E_INOCHI_RIG: part_style %q bump_png: %w", part.ID, err)
				}
				bumpSlot, err = appendTexture(bumpBytes)
				if err != nil {
					return InochiReport{}, err
				}
				effectiveAutoNormal = nil
			} else if style.AutoNormal != nil {
				if style.AutoNormal.Enabled {
					effectiveAutoNormal = style.AutoNormal
				} else {
					effectiveAutoNormal = nil
				}
			}
		}
		if bumpSlot == inochiUnsetID && effectiveAutoNormal != nil && effectiveAutoNormal.Enabled && baked[index].straight != nil {
			var normImg *image.NRGBA
			if compositeNorm, ok := compositePartNormals[part.ID]; ok && compositeNorm != nil &&
				normalmap.CompositeMode(effectiveAutoNormal.Mode) != normalmap.CompositeModePerLayer {
				normImg = compositeNorm
			} else {
				role := resolveInochiPartRole(part.ID, part.Name, anCtx)
				partCompOpts := effectiveAutoNormal.toCompositeOptions()
				partCompRes, err := normalmap.GenerateComposite([]normalmap.LayerInput{{
					Name:  part.ID,
					Role:  role,
					Image: baked[index].straight,
				}}, partCompOpts)
				if err != nil {
					return InochiReport{}, fmt.Errorf("E_INOCHI_RIG: part %q auto_normal: %w", part.ID, err)
				}
				normImg = partCompRes.PerLayerNormals[part.ID]
			}
			bumpBytes, err := normalmap.EncodePNG(normImg)
			if err != nil {
				return InochiReport{}, fmt.Errorf("E_INOCHI_RIG: part %q auto_normal encode: %w", part.ID, err)
			}
			bumpSlot, err = appendTexture(bumpBytes)
			if err != nil {
				return InochiReport{}, err
			}
		}
		drawable.Textures = [3]uint32{albedoSlot, emissiveSlot, bumpSlot}
		node := newInochiNode(targets[part.ID].ID, part.Name, "Part", [2]float64{pivotX - parentPivot[0], pivotY - parentPivot[1]})
		node.ZSort = float64(-index)
		if style, styled := scene.styles[part.ID]; styled && style.ZSort != nil {
			node.ZSort = *style.ZSort
			explicitPartZ[part.ID] = true
		}
		node.inochiDrawable = drawable
		info := InochiPartInfo{
			MotionTextureInfo: MotionTextureInfo{PartID: part.ID, Name: part.Name, Canvas: report.Canvas,
				Bounds: [4]int{bounds.Min.X, bounds.Min.Y, bounds.Dx(), bounds.Dy()}, DynamicClip: part.Clip},
			NodeID: node.ID, Pivot: explicitPivot, GroupID: groupID,
		}
		if grid, enabled := compiledRig.Meshes[part.ID]; enabled {
			drawable.Mesh = grid.meshScaled(x0, y0, x1, y1, factor)
			info.Grid = &grid
		}
		if part.Clip != nil {
			info.MaskNodeID = targets[part.Clip.TargetPartID].ID
			drawable.Masks = []inochiMask{{Source: info.MaskNodeID, Mode: "Mask"}}
		}
		info.Masks = compiledRig.Masks[part.ID]
		for _, src := range info.Masks {
			drawable.Masks = append(drawable.Masks, inochiMask{Source: targets[src.Part].ID, Mode: src.Mode})
		}
		parent.Children = append(parent.Children, node)
		partNodes[part.ID] = node
		info.Bake = TextureBake{Crop: info.Bounds, Scale: scale, Samples: bounds.Dx() * bounds.Dy(), MaxError: float64(maxResidue) / 255}
		report.Parts = append(report.Parts, info)
	}
	reparentGroupsUnderParts(compiledRig.Groups, scene, partNodes, partBounds, factor)
	finalizeInochiGroupNodes(compiledRig.Groups, scene, partBounds, partOrder, partNodes, explicitPartZ, report.Canvas, factor)
	if compiledRig.AutoCastShadows || len(compiledRig.CastShadows) > 0 {
		if err := CompileCastShadowsIntoINP(ctx, compiledRig, layout, baked, anCtx, scene, partNodes, partBounds, partOrder, appendTexture, factor); err != nil {
			return InochiReport{}, err
		}
		parameters = scene.parameters
		report.Parameters = len(parameters)
	}
	if nijiliveExtras != nil {
		attachNijiliveSkeletonExtras(root, nijiliveExtras, partNodes, scene.idOwners, factor)
	}

	name := title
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
	doc := map[string]any{
		"meta":    map[string]any{"name": name, "version": "v0.8.6", "thumbnailId": inochiUnsetID},
		"physics": map[string]float64{"pixelsPerMeter": 1000, "gravity": 9.8},
		"nodes":   root, "param": parameters,
	}
	if len(scene.animations) > 0 {
		doc["animations"] = scene.animations
	}
	payload, err := json.Marshal(doc)
	if err != nil {
		return InochiReport{}, err
	}
	var header bytes.Buffer
	header.WriteString("TRNSRTS\x00")
	header.Write(binary.BigEndian.AppendUint32(nil, uint32(len(payload))))
	header.Write(payload)
	header.WriteString("TEX_SECT")
	header.Write(binary.BigEndian.AppendUint32(nil, texCount))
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

func resolveInochiPartRole(partID, partName string, anCtx inochiAutoNormalContext) string {
	if role := anCtx.partRoles[partID]; role != "" {
		return role
	}
	return classifyRevisionPartRole(partName, "", nil)
}

func buildInochiCompositeAutoNormals(
	layout motionLayout,
	baked []bakedInochiPart,
	styles map[string]InochiPartStyle,
	globalCfg *InochiAutoNormal,
	anCtx inochiAutoNormalContext,
	canvasW, canvasH int,
) (map[string]*image.NRGBA, error) {
	if canvasW <= 0 || canvasH <= 0 || len(layout.drawings) == 0 {
		return nil, nil
	}
	if globalCfg != nil && normalmap.CompositeMode(globalCfg.Mode) == normalmap.CompositeModePerLayer {
		return nil, nil
	}

	// Only run the full-canvas composite pre-pass when at least one resting-visible
	// part needs auto-normal generation (respecting BumpPNG > PartStyle.AutoNormal > Global).
	needAny := false
	for index, drawing := range layout.drawings {
		part := drawing.part
		if anCtx.hiddenParts[part.ID] || baked[index].straight == nil {
			continue
		}
		eff := globalCfg
		if style, styled := styles[part.ID]; styled {
			if style.BumpPNG != "" {
				eff = nil
			} else if style.AutoNormal != nil {
				eff = style.AutoNormal
			}
		}
		if eff != nil && eff.Enabled && normalmap.CompositeMode(eff.Mode) != normalmap.CompositeModePerLayer {
			needAny = true
			break
		}
	}
	if !needAny {
		return nil, nil
	}

	compOpts := globalCfg.toCompositeOptions()
	if compOpts.Mode == normalmap.CompositeModePerLayer {
		return nil, nil
	}

	inputs := make([]normalmap.LayerInput, 0, len(layout.drawings))
	partBoundsByID := make(map[string]image.Rectangle, len(layout.drawings))
	for index, drawing := range layout.drawings {
		part := drawing.part
		if anCtx.hiddenParts[part.ID] || baked[index].straight == nil {
			continue
		}
		full := placeStraightPartOnCanvas(baked[index].straight, baked[index].bounds, canvasW, canvasH)
		in := normalmap.LayerInput{
			Name:  part.ID,
			Role:  resolveInochiPartRole(part.ID, part.Name, anCtx),
			Image: full,
		}
		if style, styled := styles[part.ID]; styled && style.BumpPNG == "" && style.AutoNormal != nil && style.AutoNormal.Enabled {
			po := style.AutoNormal.toNormalMapOptions()
			in.NormalOpts = &po
		}
		inputs = append(inputs, in)
		partBoundsByID[part.ID] = baked[index].bounds
	}
	if len(inputs) == 0 {
		return nil, nil
	}

	compRes, err := normalmap.GenerateComposite(inputs, compOpts)
	if err != nil {
		return nil, fmt.Errorf("E_INOCHI_RIG: composite auto_normal: %w", err)
	}

	cropped := make(map[string]*image.NRGBA, len(inputs))
	for partID, bounds := range partBoundsByID {
		fullNorm := compRes.PerLayerNormals[partID]
		if fullNorm == nil {
			continue
		}
		cropped[partID] = cropNRGBAToZeroOrigin(fullNorm, bounds)
	}
	return cropped, nil
}

func placeStraightPartOnCanvas(straight *image.NRGBA, bounds image.Rectangle, canvasW, canvasH int) *image.NRGBA {
	canvas := image.NewNRGBA(image.Rect(0, 0, canvasW, canvasH))
	if straight == nil || bounds.Empty() {
		return canvas
	}
	sb := straight.Bounds()
	copyW := min(bounds.Dx(), sb.Dx())
	copyH := min(bounds.Dy(), sb.Dy())
	for y := 0; y < copyH; y++ {
		dy := bounds.Min.Y + y
		if dy < 0 || dy >= canvasH {
			continue
		}
		srcRow := straight.PixOffset(sb.Min.X, sb.Min.Y+y)
		for x := 0; x < copyW; x++ {
			dx := bounds.Min.X + x
			if dx < 0 || dx >= canvasW {
				continue
			}
			so := srcRow + x*4
			do := canvas.PixOffset(dx, dy)
			copy(canvas.Pix[do:do+4], straight.Pix[so:so+4])
		}
	}
	return canvas
}

func cropNRGBAToZeroOrigin(src *image.NRGBA, bounds image.Rectangle) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	if src == nil || bounds.Empty() {
		return dst
	}
	sb := src.Bounds()
	for y := 0; y < bounds.Dy(); y++ {
		sy := bounds.Min.Y + y
		if sy < sb.Min.Y || sy >= sb.Max.Y {
			continue
		}
		for x := 0; x < bounds.Dx(); x++ {
			sx := bounds.Min.X + x
			if sx < sb.Min.X || sx >= sb.Max.X {
				continue
			}
			so := src.PixOffset(sx, sy)
			do := dst.PixOffset(x, y)
			copy(dst.Pix[do:do+4], src.Pix[so:so+4])
		}
	}
	return dst
}

func readInochiExtraPNG(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > MaxInochiBytes {
		return nil, fmt.Errorf("invalid PNG file size")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxCanvasDimension*4 || cfg.Height > MaxCanvasDimension*4 {
		return nil, fmt.Errorf("invalid PNG dimensions %dx%d", cfg.Width, cfg.Height)
	}
	return data, nil
}

func reparentGroupsUnderParts(groups []InochiGroup, scene *inochiScene, partNodes map[string]*inochiNode, partBounds map[string]image.Rectangle, scale float64) {
	if len(groups) == 0 {
		return
	}
	for _, g := range groups {
		if g.Parent == "" || g.Parent == "root" {
			continue
		}
		pt := scene.targets[g.Parent]
		if pt.ID == 0 || pt.Group {
			continue
		}
		pNode := partNodes[g.Parent]
		gTarget := scene.targets[g.ID]
		if pNode == nil || gTarget.node == nil {
			continue
		}
		// Remove gTarget.node from scene.root.Children.
		for i, ch := range scene.root.Children {
			if ch == gTarget.node {
				scene.root.Children = append(scene.root.Children[:i], scene.root.Children[i+1:]...)
				break
			}
		}
		// Compute absolute world pivot of parent Part (in output canvas px relative to center).
		var pAbsX, pAbsY float64
		if pr, ok := scene.parents[g.Parent]; ok {
			pAbsX = pr.Info.Pivot[0] + pNode.Transform.Translation[0]
			pAbsY = pr.Info.Pivot[1] + pNode.Transform.Translation[1]
		} else {
			pAbsX = scene.center[0] + pNode.Transform.Translation[0]
			pAbsY = scene.center[1] + pNode.Transform.Translation[1]
		}
		gTarget.node.Transform.Translation[0] = gTarget.pivot[0] - pAbsX
		gTarget.node.Transform.Translation[1] = gTarget.pivot[1] - pAbsY
		pNode.Children = append(pNode.Children, gTarget.node)
	}
	_ = partBounds
	_ = scale
}

func finalizeInochiGroupNodes(groups []InochiGroup, scene *inochiScene, partBounds map[string]image.Rectangle, partOrder map[string]int, partNodes map[string]*inochiNode, explicitPartZ map[string]bool, canvas [2]int, scale float64) {
	if len(groups) == 0 {
		return
	}
	byID := make(map[string]InochiGroup, len(groups))
	childGroups := make(map[string][]string, len(groups))
	for _, g := range groups {
		byID[g.ID] = g
		parentKey := g.Parent
		if parentKey != "" && parentKey != "root" {
			if scene.targets[parentKey].node == nil {
				if resolved := scene.groupNames[parentKey]; resolved != "" {
					parentKey = resolved
				}
			}
			childGroups[parentKey] = append(childGroups[parentKey], g.ID)
		}
	}
	var collectBounds func(id string) image.Rectangle
	collectBounds = func(id string) image.Rectangle {
		g := byID[id]
		var union image.Rectangle
		for _, pid := range g.Parts {
			union = union.Union(partBounds[pid])
		}
		for _, cid := range childGroups[id] {
			union = union.Union(collectBounds(cid))
		}
		return union
	}
	var collectMinOrder func(id string) (int, bool)
	collectMinOrder = func(id string) (int, bool) {
		g := byID[id]
		minIdx := 0
		found := false
		for _, pid := range g.Parts {
			if idx, ok := partOrder[pid]; ok && (!found || idx < minIdx) {
				minIdx, found = idx, true
			}
		}
		for _, cid := range childGroups[id] {
			if idx, ok := collectMinOrder(cid); ok && (!found || idx < minIdx) {
				minIdx, found = idx, true
			}
		}
		return minIdx, found
	}
	for _, g := range groups {
		target := scene.targets[g.ID]
		if target.Kind == "MeshGroup" && target.node != nil && target.node.meshGroup != nil && target.meshGrid != nil {
			union := collectBounds(g.ID)
			if union.Empty() {
				union = image.Rect(0, 0, canvas[0], canvas[1])
			}
			x0 := float64(union.Min.X) - target.pivot[0]
			y0 := float64(union.Min.Y) - target.pivot[1]
			x1 := float64(union.Max.X) - target.pivot[0]
			y1 := float64(union.Max.Y) - target.pivot[1]
			target.node.meshGroup.Mesh = target.meshGrid.meshScaled(x0, y0, x1, y1, scale)
		}
	}
	// Assign Composite ZSort so composites sort in bottom-to-top MotionParts order
	// while keeping every descendant part's absolute ZSort equal to -partOrder[id].
	// Never alter nodes that declared explicit z_sort values.
	var assignZ func(node *inochiNode, parentAbsZ float64, groupByNode map[uint32]string)
	groupByNode := make(map[uint32]string, len(groups))
	partIDByNode := make(map[uint32]string, len(partNodes))
	for pid, pn := range partNodes {
		partIDByNode[pn.ID] = pid
	}
	for _, g := range groups {
		groupByNode[scene.targets[g.ID].ID] = g.ID
	}
	explicitGroupZ := make(map[string]bool, len(groups))
	for _, g := range groups {
		if g.ZSort != nil {
			explicitGroupZ[g.ID] = true
		}
	}
	assignZ = func(node *inochiNode, parentAbsZ float64, groupByNode map[uint32]string) {
		absZ := parentAbsZ
		if gid, ok := groupByNode[node.ID]; ok {
			if explicitGroupZ[gid] {
				absZ = parentAbsZ + node.ZSort
			} else if scene.targets[gid].Kind == "Composite" {
				if minIdx, found := collectMinOrder(gid); found {
					desired := float64(-minIdx)
					node.ZSort = desired - parentAbsZ
					absZ = desired
				}
			}
		}
		for _, child := range node.Children {
			if child.Type == "Part" {
				if !explicitPartZ[partIDByNode[child.ID]] {
					child.ZSort -= absZ
				}
			} else {
				assignZ(child, absZ, groupByNode)
			}
		}
	}
	assignZ(scene.root, 0, groupByNode)
	_ = partNodes
}

type inochiScene struct {
	root       *inochiNode
	targets    map[string]inochiTarget
	groupNames map[string]string
	idOwners   map[uint32]string
	parents    map[string]inochiGroup
	center     [2]float64
	groups     []InochiGroupInfo
	parameters []inochiParameter
	tracking   []inochiSessionBinding
	styles     map[string]InochiPartStyle
	animations map[string]inochiAnimation
}

func (s *inochiScene) resolveTarget(id string) inochiTarget {
	return resolveInochiTarget(id, s.targets, s.groupNames)
}

func (rev Revision) compileScene(layout motionLayout, rig InochiRig, scale int) (*inochiScene, error) {
	selected := make(map[string]bool)
	for _, drawing := range layout.drawings {
		for _, index := range drawing.indices {
			selected[rev.Frozen[index].ID] = true
		}
	}
	if err := rev.checkDrawing(func(_ Layer, mark Mark) bool { return selected[mark.ID] }); err != nil {
		return nil, fmt.Errorf("E_STALE: %w", err)
	}
	if rig.Skeleton != nil {
		partNames := make(map[string]string, len(layout.drawings))
		bounds := make(map[string]image.Rectangle, len(layout.drawings))
		for _, d := range layout.drawings {
			partNames[d.part.ID] = d.part.Name
			if rig.Rest != nil {
				if r, ok := rig.Rest[d.part.ID]; ok {
					bounds[d.part.ID] = r.rect(1)
				}
			}
		}
		var err error
		rig, _, err = compileSkeletonIntoRig(rig, partNames, bounds, [2]int{rev.Width, rev.Height}, ProfileStockInochi08)
		if err != nil {
			return nil, err
		}
	}
	return compileSceneForLayout(rev.Width, rev.Height, layout, rig, scale)
}

func compileSceneForLayout(width, height int, layout motionLayout, rig InochiRig, scale int) (*inochiScene, error) {
	if err := rig.checkMasks(layout); err != nil {
		return nil, err
	}
	factor := float64(scale)
	const rootID = inochiUnsetID - 1
	center := [2]float64{float64(width) / 2, float64(height) / 2}
	outputCenter := [2]float64{center[0] * factor, center[1] * factor}
	root := newInochiNode(rootID, "Root", "Node", [2]float64{})
	targets := make(map[string]inochiTarget, len(layout.drawings)+len(rig.Groups))
	targets["root"] = inochiTarget{ID: rootID, Group: true, Kind: "Node", node: root, pivot: outputCenter}
	idOwners := make(map[uint32]string, len(targets))
	for _, drawing := range layout.drawings {
		id := drawing.part.ID
		nodeID := PartNodeID(id)
		if other, used := idOwners[nodeID]; used {
			return nil, motionError(id, "Inochi node ID collides with part %q", other)
		}
		targets[id], idOwners[nodeID] = inochiTarget{ID: nodeID, Kind: "Part"}, id
	}
	styles, err := rig.checkPartStyles(targets)
	if err != nil {
		return nil, err
	}
	if err := rig.checkCastShadows(targets); err != nil {
		return nil, err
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
			target.MeshVertices = grid.Topology.vertexCount()
			targets[id] = target
			continue
		}
		if target.ID == 0 || target.Group || grid.Columns < 2 || grid.Columns > 32 || grid.Rows < 2 || grid.Rows > 32 {
			return nil, fmt.Errorf("E_INOCHI_RIG: mesh grid for %q needs an enabled part and 2 to 32 rows and columns", id)
		}
		target.MeshVertices = grid.Columns * grid.Rows
		targets[id] = target
	}
	parents, groups, groupNames, err := buildInochiGroups(rig.Groups, targets, idOwners, center, factor, root)
	if err != nil {
		return nil, err
	}

	scene := &inochiScene{
		root:       root,
		targets:    targets,
		groupNames: groupNames,
		idOwners:   idOwners,
		parents:    parents,
		center:     outputCenter,
		groups:     groups,
		styles:     styles,
	}
	pendingPendulums, err := scene.attachPendulumNodes(rig, idOwners, factor)
	if err != nil {
		return nil, err
	}
	for _, group := range rig.Groups {
		kind := normalizeInochiGroupKind(group.Kind)
		if kind != "Node" && len(group.Parts) == 0 && len(targets[group.ID].node.Children) == 0 {
			return nil, fmt.Errorf("E_INOCHI_RIG: empty group %q", group.ID)
		}
	}

	parameters, tracking, animations, err := rig.compile(targets, groupNames)
	if err != nil {
		return nil, err
	}
	if scale != 1 {
		for _, parameter := range parameters {
			for _, binding := range parameter.Bindings {
				if binding.Name == "transform.t.x" || binding.Name == "transform.t.y" || binding.Name == "transform.t.z" {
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

	scene.parameters = parameters
	scene.tracking = tracking
	scene.animations = animations
	if err := scene.bindPendulumParams(rig, pendingPendulums); err != nil {
		return nil, err
	}
	return scene, nil
}
