package pilot

import (
	"bufio"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"
	"runtime"
	"sync"
	"unicode/utf16"
)

const (
	PSDDrawingProfile = "drawing-rgba8-v0"
	PSDCubismProfile  = "cubism-rgba8-v0"
	MaxPSDBytes       = 192 << 20
)

// The fixed sRGB fixture is identical to the one in the layer format experiment.
//
//go:embed psd-srgb.icc
var psdSRGB []byte

type PSDLayerInfo struct {
	Hidden      bool             `json:"hidden,omitempty"`
	LayerID     string           `json:"layer_id,omitempty"`
	PartID      string           `json:"part_id,omitempty"`
	Name        string           `json:"name"`
	FileID      uint32           `json:"lyid"`
	Bounds      [4]int           `json:"document_xywh"`
	Transparent bool             `json:"fully_transparent,omitempty"`
	BlendMode   string           `json:"blend_mode,omitempty"`
	Opacity     *uint8           `json:"opacity,omitempty"`
	ClipToBelow bool             `json:"clip_to_below,omitempty"`
	MarkIDs     []string         `json:"mark_ids,omitempty"`
	DynamicClip *PSDMotionClip   `json:"dynamic_clip,omitempty"`
	Alpha       *PSDAlphaSupport `json:"alpha_support,omitempty"`
}

type PSDReport struct {
	LayerOrder  string                `json:"layer_order"`
	LayerIDs    string                `json:"layer_id_scheme"`
	ICCProfile  string                `json:"icc_sha256"`
	MergedImage string                `json:"merged_rgba_encoding"`
	Layers      []PSDLayerInfo        `json:"layers"`
	Groups      []PSDDrawingGroupInfo `json:"groups,omitempty"`
	Motion      *PSDMotionReport      `json:"motion,omitempty"`
}

type PSDDrawingGroupInfo struct {
	ObjectID string   `json:"object_id"`
	Name     string   `json:"name"`
	FileID   uint32   `json:"lyid"`
	LayerIDs []string `json:"layer_ids"`
}

type psdSectionKind uint32

const (
	psdPaintLayer psdSectionKind = 0
	psdFolder     psdSectionKind = 2 // Closed folder.
	psdBoundary   psdSectionKind = 3
)

type psdLayer struct {
	pixels *image.NRGBA
	record []byte
	rle    [4][]byte
}

type psdDocument struct {
	report        PSDReport
	layers        []psdLayer
	layerInfoSize int
	baseSize      int
	resources     []byte
	ids           map[uint32]string
	compress      bool
	mergedRLE     []byte
}

// WritePSD exports PSD v1 RGB8 layers and the drawing's declared object groups.
// Each paint layer is rendered in isolation, with a separate canonical preview.
func WritePSD(ctx context.Context, w io.Writer, rev Revision) (PSDReport, error) {
	return WritePSDAtScale(ctx, w, rev, 1)
}

// WritePSDAtScale replays the merged image and every drawing layer at the same resolution.
func WritePSDAtScale(ctx context.Context, w io.Writer, rev Revision, scale int) (PSDReport, error) {
	if err := ctx.Err(); err != nil {
		return PSDReport{}, err
	}
	merged, err := RenderDrawingAtScale(ctx, rev, "", scale)
	if err != nil {
		return PSDReport{}, err
	}
	doc := newPSDDocument(merged.Bounds().Size(), "drawing-layer-sha256-31-v1")
	doc.compress = true
	doc.mergedRLE, err = packPSDPlanes(ctx, merged, merged.Bounds(), 0, 4, true)
	if err != nil {
		return PSDReport{}, err
	}
	if doc.mergedRLE != nil {
		doc.baseSize += len(doc.mergedRLE) - 4*merged.Rect.Dx()*merged.Rect.Dy()
	}
	groups := rev.paintExportGroups()
	layerGroupsByID := indexLayerGroups(rev.Groups)
	useLayerGroups := len(rev.Groups) > 0
	var active PaintStudyObject
	var firstLayer int
	type psdOpenGroup struct {
		group      LayerGroup
		key        string
		firstLayer int
	}
	var openGroups []psdOpenGroup
	groupOcc := make(map[string]int)
	closePSDGroupsTo := func(targetLen int) error {
		for len(openGroups) > targetLen {
			og := openGroups[len(openGroups)-1]
			openGroups = openGroups[:len(openGroups)-1]
			g := og.group
			gName := g.Name
			if gName == "" {
				gName = g.ID
			}
			fileID := psdFileID("drawing-group", og.key)
			op8 := uint8((uint32(g.opacity())*255 + 32767) / 65535)
			if err := doc.addSectionStyled(og.key, gName, fileID, psdFolder, g.Hidden, g.BlendMode, op8); err != nil {
				return err
			}
			info := PSDDrawingGroupInfo{ObjectID: g.ID, Name: gName, FileID: fileID}
			for _, l := range doc.report.Layers[og.firstLayer:] {
				info.LayerIDs = append(info.LayerIDs, l.LayerID)
			}
			doc.report.Groups = append(doc.report.Groups, info)
		}
		return nil
	}
	// PSD records are stored from bottom to top, as drawn by the project.
	var exportLayers []Layer
	for _, layer := range rev.Layers {
		if !layer.ReferenceOnly {
			exportLayers = append(exportLayers, layer)
		}
	}
	type preparedPSDLayer struct {
		info         PSDLayerInfo
		rec          psdLayer
		channelBytes int
		err          error
	}
	prepared := make([]preparedPSDLayer, len(exportLayers))
	if len(exportLayers) > 0 {
		workers := min(runtime.GOMAXPROCS(0), len(exportLayers), 8)
		pctx, cancel := context.WithCancel(ctx)
		defer cancel()
		jobs := make(chan int, len(exportLayers))
		for k := range exportLayers {
			jobs <- k
		}
		close(jobs)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for k := range jobs {
					if pctx.Err() != nil {
						prepared[k].err = pctx.Err()
						continue
					}
					layer := exportLayers[k]
					full, rerr := renderLayerIsolatedAtScale(pctx, rev, layer.ID, scale)
					if rerr != nil {
						prepared[k].err = rerr
						cancel()
						continue
					}
					name := layer.Name
					if name == "" {
						name = layer.ID
					}
					info := PSDLayerInfo{
						Hidden:      layer.Alternate || layer.Hidden,
						LayerID:     layer.ID,
						Name:        name,
						FileID:      psdFileID("drawing-layer", layer.ID),
						ClipToBelow: layer.ClipToBelow,
					}
					if !isNormalBlend(layer.BlendMode) {
						info.BlendMode = layer.BlendMode
					}
					if opQ16 := layer.opacity(); opQ16 != 65535 {
						op8 := uint8((uint32(opQ16)*255 + 32767) / 65535)
						info.Opacity = &op8
					}
					rec, chBytes, updatedInfo, perr := preparePSDLayer(pctx, info, full, alphaBounds(full), doc.compress)
					if perr != nil {
						prepared[k].err = perr
						cancel()
						continue
					}
					prepared[k] = preparedPSDLayer{info: updatedInfo, rec: rec, channelBytes: chBytes}
				}
			}()
		}
		wg.Wait()
	}
	for k, layer := range exportLayers {
		if prepared[k].err != nil {
			return PSDReport{}, prepared[k].err
		}
		if err := ctx.Err(); err != nil {
			return PSDReport{}, err
		}
		if useLayerGroups {
			chain := groupChain(layer.Group, layerGroupsByID)
			lcp := 0
			for lcp < len(openGroups) && lcp < len(chain) && openGroups[lcp].group.ID == chain[lcp] {
				lcp++
			}
			if err := closePSDGroupsTo(lcp); err != nil {
				return PSDReport{}, err
			}
			for _, gid := range chain[lcp:] {
				g := layerGroupsByID[gid]
				occ := groupOcc[gid]
				groupOcc[gid] = occ + 1
				key := gid
				if occ > 0 {
					key = fmt.Sprintf("%s#%d", gid, occ)
				}
				divID := psdFileID("drawing-group-divider", key)
				if err := doc.addSection(key+"-divider", "</Layer group>", divID, psdBoundary); err != nil {
					return PSDReport{}, err
				}
				openGroups = append(openGroups, psdOpenGroup{group: g, key: key, firstLayer: len(doc.report.Layers)})
			}
		} else if group := groups[layer.ID]; group != active {
			if active.ID != "" {
				if err := doc.closeDrawingGroup(active, firstLayer); err != nil {
					return PSDReport{}, err
				}
			}
			if group.ID != "" {
				id := psdFileID("drawing-group-divider", group.ID)
				if err := doc.addSection(group.ID, "</Layer group>", id, psdBoundary); err != nil {
					return PSDReport{}, err
				}
			}
			active, firstLayer = group, len(doc.report.Layers)
		}
		if err := doc.addRecord(layer.ID, prepared[k].info.FileID, prepared[k].rec, prepared[k].channelBytes); err != nil {
			return PSDReport{}, err
		}
		doc.report.Layers = append(doc.report.Layers, prepared[k].info)
	}
	if useLayerGroups {
		if err := closePSDGroupsTo(0); err != nil {
			return PSDReport{}, err
		}
	} else if active.ID != "" {
		if err := doc.closeDrawingGroup(active, firstLayer); err != nil {
			return PSDReport{}, err
		}
	}
	return doc.report, doc.write(ctx, w, merged)
}

func newPSDDocument(size image.Point, scheme string) *psdDocument {
	// Header, empty color-mode data, resources, layer/mask length, layer-info
	// length, no global mask, and raw composite. Also reserve alignment padding.
	const fixedSize = 26 + 4 + 4 + 4 + 4 + 4 + 2 + 1
	resources := psdResources()
	return &psdDocument{
		report: PSDReport{LayerOrder: "bottom-to-top", LayerIDs: scheme,
			ICCProfile: fmt.Sprintf("%x", sha256.Sum256(psdSRGB)), MergedImage: "white-matted RGB and separate alpha"},
		layerInfoSize: 2, baseSize: fixedSize + len(resources) + 4*size.X*size.Y,
		resources: resources, ids: make(map[uint32]string),
	}
}

func preparePSDLayer(ctx context.Context, info PSDLayerInfo, full *image.NRGBA, bounds image.Rectangle, compress bool) (psdLayer, int, PSDLayerInfo, error) {
	info.Transparent = bounds.Empty()
	if info.Transparent {
		bounds = image.Rect(0, 0, 1, 1)
	}
	layer := psdLayer{}
	var channelSizes [4]int
	totalChannelSize := 0
	needsRaw := false
	for channel := range channelSizes {
		dataSize := bounds.Dx() * bounds.Dy()
		if compress {
			packed, err := packPSDPlanes(ctx, full, bounds, channel, 1, false)
			if err != nil {
				return psdLayer{}, 0, info, err
			}
			if packed != nil {
				layer.rle[channel], dataSize = packed, len(packed)
			}
		}
		needsRaw = needsRaw || layer.rle[channel] == nil
		channelSizes[channel] = 2 + dataSize
		totalChannelSize += channelSizes[channel]
	}
	opacity := byte(255)
	if info.Opacity != nil {
		opacity = *info.Opacity
	}
	layer.record = psdLayerRecord(bounds, info.Name, info.FileID, channelSizes, psdPaintLayer, info.Hidden, info.BlendMode, opacity, info.ClipToBelow)
	if needsRaw {
		layer.pixels = image.NewNRGBA(bounds)
		draw.Draw(layer.pixels, bounds, full, bounds.Min, draw.Src)
	}
	info.Bounds = [4]int{bounds.Min.X, bounds.Min.Y, bounds.Dx(), bounds.Dy()}
	return layer, totalChannelSize, info, nil
}

func (doc *psdDocument) add(ctx context.Context, id string, info PSDLayerInfo, full *image.NRGBA, bounds image.Rectangle) error {
	layer, totalChannelSize, updatedInfo, err := preparePSDLayer(ctx, info, full, bounds, doc.compress)
	if err != nil {
		return err
	}
	if err := doc.addRecord(id, updatedInfo.FileID, layer, totalChannelSize); err != nil {
		return err
	}
	doc.report.Layers = append(doc.report.Layers, updatedInfo)
	return nil
}

func (doc *psdDocument) addRecord(id string, fileID uint32, layer psdLayer, channelBytes int) error {
	if len(doc.layers) == 32767 {
		return errors.New("E_RESOURCE_LIMIT: PSD record count exceeds 32767")
	}
	if earlier, collision := doc.ids[fileID]; collision {
		return fmt.Errorf("E_PSD_ID_COLLISION: records %q and %q map to %d", earlier, id, fileID)
	}
	size := len(layer.record) + channelBytes
	if doc.baseSize+doc.layerInfoSize+size > MaxPSDBytes {
		return fmt.Errorf("E_RESOURCE_LIMIT: PSD exceeds %d bytes", MaxPSDBytes)
	}
	doc.layers = append(doc.layers, layer)
	doc.layerInfoSize += size
	doc.ids[fileID] = id
	return nil
}

func (doc *psdDocument) addSection(objectID, name string, fileID uint32, kind psdSectionKind) error {
	return doc.addSectionStyled(objectID, name, fileID, kind, false, "", 255)
}

func (doc *psdDocument) addSectionStyled(objectID, name string, fileID uint32, kind psdSectionKind, hidden bool, blendMode string, opacity byte) error {
	// Empty channels consist of their two-byte compression selector only.
	const channelBytes = 2
	empty := image.Rectangle{}
	record := psdLayerRecord(empty, name, fileID, [4]int{channelBytes, channelBytes, channelBytes, channelBytes}, kind, hidden, blendMode, opacity, false)
	return doc.addRecord(objectID, fileID, psdLayer{pixels: image.NewNRGBA(empty), record: record}, 4*channelBytes)
}

func (doc *psdDocument) closeDrawingGroup(group PaintStudyObject, firstLayer int) error {
	fileID := psdFileID("drawing-group", group.ID)
	if err := doc.addSection(group.ID, group.Name, fileID, psdFolder); err != nil {
		return err
	}
	info := PSDDrawingGroupInfo{ObjectID: group.ID, Name: group.Name, FileID: fileID}
	for _, layer := range doc.report.Layers[firstLayer:] {
		info.LayerIDs = append(info.LayerIDs, layer.LayerID)
	}
	doc.report.Groups = append(doc.report.Groups, info)
	return nil
}

func (doc *psdDocument) write(ctx context.Context, w io.Writer, merged *image.NRGBA) error {
	if len(doc.layers) == 0 {
		return errors.New("E_EXPORT_SCOPE: no layers to export as PSD")
	}
	paddedLayerInfoSize := doc.layerInfoSize + doc.layerInfoSize%2
	stream := psdStream{w: bufio.NewWriter(w)}
	stream.write([]byte("8BPS"))
	stream.u16(1) // PSD version
	stream.write([]byte{0, 0, 0, 0, 0, 0})
	stream.u16(4)
	stream.u32(merged.Rect.Dy())
	stream.u32(merged.Rect.Dx())
	stream.u16(8)
	stream.u16(3) // RGB
	stream.u32(0) // color mode data
	stream.u32(len(doc.resources))
	stream.write(doc.resources)
	stream.u32(4 + paddedLayerInfoSize + 4)
	stream.u32(paddedLayerInfoSize)
	// The negative count identifies the fourth merged channel as transparency.
	stream.u16(uint16(-int16(len(doc.layers))))
	for _, layer := range doc.layers {
		stream.write(layer.record)
	}
	for _, layer := range doc.layers {
		if err := ctx.Err(); err != nil {
			return err
		}
		for channel := range 4 {
			if packed := layer.rle[channel]; packed != nil {
				stream.u16(1)
				stream.write(packed)
			} else {
				stream.u16(0)
				stream.plane(layer.pixels, channel, false)
			}
		}
	}
	if paddedLayerInfoSize != doc.layerInfoSize {
		stream.write([]byte{0})
	}
	stream.u32(0) // global layer mask
	if doc.mergedRLE != nil {
		stream.u16(1)
		stream.write(doc.mergedRLE)
	} else {
		stream.u16(0)
		for channel := range 4 {
			stream.plane(merged, channel, channel < 3)
		}
	}
	if stream.err != nil {
		return stream.err
	}
	return stream.w.Flush()
}

func psdFileID(kind, id string) uint32 {
	sum := sha256.Sum256([]byte("dezirobroso-psd-" + kind + "-v1\x00" + id))
	return binary.BigEndian.Uint32(sum[:4])%2147483647 + 1
}

func psdResources() []byte {
	resource := binary.BigEndian.AppendUint16([]byte("8BIM"), 1039)
	resource = append(resource, 0, 0) // empty Pascal name, padded to even length
	resource = binary.BigEndian.AppendUint32(resource, uint32(len(psdSRGB)))
	return append(resource, psdSRGB...) // embedded profile has even length
}

func psdLayerRecord(r image.Rectangle, name string, fileID uint32, channelSizes [4]int, section psdSectionKind, hidden bool, blendMode string, opacity byte, clipToBelow bool) []byte {
	be := binary.BigEndian
	var record []byte
	for _, edge := range []int{r.Min.Y, r.Min.X, r.Max.Y, r.Max.X} {
		record = be.AppendUint32(record, uint32(edge))
	}
	record = be.AppendUint16(record, 4)
	for index, channel := range []uint16{0, 1, 2, 0xffff} {
		record = be.AppendUint16(record, channel)
		record = be.AppendUint32(record, uint32(channelSizes[index]))
	}
	blendKey := "norm"
	if section == psdPaintLayer || section == psdFolder {
		blendKey = psdBlendKey(blendMode)
	}
	record = append(record, "8BIM"...)
	record = append(record, blendKey...)
	flags := byte(0)
	if hidden {
		flags |= 2
	}
	if section != psdPaintLayer {
		flags |= 0x18 // Flag validity and pixel data irrelevant for a section record.
	}
	clipping := byte(0)
	if section == psdPaintLayer && clipToBelow {
		clipping = 1
	}
	record = append(record, opacity, clipping, flags, 0) // opacity, clipping, flags, filler

	extra := make([]byte, 8) // no layer mask or blend ranges
	legacy := fmt.Sprintf("Layer %08x", fileID)
	extra = append(extra, byte(len(legacy)))
	extra = append(extra, legacy...)
	for len(extra)%4 != 0 {
		extra = append(extra, 0)
	}
	units := utf16.Encode([]rune(name))
	extra = append(extra, "8BIMluni"...)
	extra = be.AppendUint32(extra, uint32(4+2*len(units)))
	extra = be.AppendUint32(extra, uint32(len(units)))
	for _, unit := range units {
		extra = be.AppendUint16(extra, unit)
	}
	extra = append(extra, "8BIMlyid"...)
	extra = be.AppendUint32(extra, 4)
	extra = be.AppendUint32(extra, fileID)
	if section == psdBoundary {
		extra = append(extra, "8BIMlsct"...)
		extra = be.AppendUint32(extra, 4)
		extra = be.AppendUint32(extra, uint32(section))
	} else if section == psdFolder {
		extra = append(extra, "8BIMlsct"...)
		extra = be.AppendUint32(extra, 12)
		extra = be.AppendUint32(extra, uint32(section))
		extra = append(extra, "8BIM"...)
		extra = append(extra, blendKey...)
	}
	record = be.AppendUint32(record, uint32(len(extra)))
	return append(record, extra...)
}

type psdStream struct {
	w   *bufio.Writer
	err error
}

func (stream *psdStream) write(data []byte) {
	if stream.err == nil {
		_, stream.err = stream.w.Write(data)
	}
}

func (stream *psdStream) u16(value uint16) {
	var encoded [2]byte
	binary.BigEndian.PutUint16(encoded[:], value)
	stream.write(encoded[:])
}

func (stream *psdStream) u32(value int) {
	var encoded [4]byte
	binary.BigEndian.PutUint32(encoded[:], uint32(value))
	stream.write(encoded[:])
}

func (stream *psdStream) plane(img *image.NRGBA, channel int, matte bool) {
	row := make([]byte, img.Rect.Dx())
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y && stream.err == nil; y++ {
		fillPSDRow(row, img.Pix[img.PixOffset(img.Rect.Min.X, y):], channel, matte)
		stream.write(row)
	}
}
