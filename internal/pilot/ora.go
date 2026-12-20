package pilot

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"runtime"
	"strconv"
	"sync"
)

type oraImage struct {
	XMLName xml.Name   `xml:"image"`
	Version string     `xml:"version,attr"`
	Name    string     `xml:"name,attr"`
	Width   int        `xml:"w,attr"`
	Height  int        `xml:"h,attr"`
	XRes    string     `xml:"xres,attr,omitempty"`
	YRes    string     `xml:"yres,attr,omitempty"`
	Stacks  []oraStack `xml:"stack"`
}

type oraStack struct {
	Items []*oraItem `xml:",any"`
}

type oraItem struct {
	XMLName     xml.Name
	Name        string     `xml:"name,attr,omitempty"`
	Source      string     `xml:"src,attr,omitempty"`
	X           int        `xml:"x,attr,omitempty"`
	Y           int        `xml:"y,attr,omitempty"`
	Opacity     string     `xml:"opacity,attr,omitempty"`
	Visibility  string     `xml:"visibility,attr,omitempty"`
	CompositeOp string     `xml:"composite-op,attr,omitempty"`
	ClipToBelow string     `xml:"clip-to-below,attr,omitempty"`
	Isolation   string     `xml:"isolation,attr,omitempty"`
	Items       []*oraItem `xml:",any"`
}

const openRasterMIME = "image/openraster"

func writeORAMime(z *zip.Writer) error {
	// Put the CRC and lengths in the local header for MIME sniffers.
	mime, err := z.CreateRaw(&zip.FileHeader{
		Name: "mimetype", Method: zip.Store, CRC32: crc32.ChecksumIEEE([]byte(openRasterMIME)),
		CompressedSize64: uint64(len(openRasterMIME)), UncompressedSize64: uint64(len(openRasterMIME)),
	})
	if err != nil {
		return err
	}
	_, err = io.WriteString(mime, openRasterMIME)
	return err
}

func WriteORA(w io.Writer, rev Revision) error {
	return WriteORAContext(context.Background(), w, rev)
}

// WriteORAContext renders the ORA composite and layers with cancellation.
func WriteORAContext(ctx context.Context, w io.Writer, rev Revision) error {
	return WriteORAAtScale(ctx, w, rev, 1)
}

// WriteORAAtScale renders the canvas and each editable layer on the same output grid.
func WriteORAAtScale(ctx context.Context, w io.Writer, rev Revision, scale int) (err error) {
	merged, err := RenderDrawingAtScale(ctx, rev, "", scale)
	if err != nil {
		return err
	}
	z := zip.NewWriter(w)
	defer func() { err = errors.Join(err, z.Close()) }()
	if err := writeORAMime(z); err != nil {
		return err
	}
	size := merged.Bounds().Size()
	doc := oraImage{Version: "0.0.6", Name: rev.Brief.Title, Width: size.X, Height: size.Y}
	var root oraStack
	groups := rev.paintExportGroups()
	layerGroupsByID := indexLayerGroups(rev.Groups)
	useLayerGroups := len(rev.Groups) > 0
	type openORAStack struct {
		groupID string
		node    *oraItem
	}
	var openStacks []openORAStack
	var lastGroup PaintStudyObject
	var groupNode *oraItem
	// ORA lists the frontmost layer first. The source project paints it last.
	var exportIndices []int
	for i := len(rev.Layers) - 1; i >= 0; i-- {
		if !rev.Layers[i].ReferenceOnly {
			exportIndices = append(exportIndices, i)
		}
	}
	type renderedORALayer struct {
		bounds image.Rectangle
		png    []byte
		err    error
	}
	results := make([]renderedORALayer, len(exportIndices))
	if len(exportIndices) > 0 {
		workers := min(runtime.GOMAXPROCS(0), len(exportIndices), 8)
		pctx, cancel := context.WithCancel(ctx)
		defer cancel()
		jobs := make(chan int, len(exportIndices))
		for k := range exportIndices {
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
						results[k].err = pctx.Err()
						continue
					}
					layer := rev.Layers[exportIndices[k]]
					img, rerr := renderLayerIsolatedAtScale(pctx, rev, layer.ID, scale)
					if rerr != nil {
						results[k].err = rerr
						cancel()
						continue
					}
					bounds := alphaBounds(img)
					if bounds.Empty() {
						// Keep the named layer in a portable ORA when it is transparent.
						bounds = image.Rect(0, 0, 1, 1)
					}
					var buf bytes.Buffer
					if eerr := EncodePNG(&buf, img.SubImage(bounds)); eerr != nil {
						results[k].err = eerr
						cancel()
						continue
					}
					results[k] = renderedORALayer{bounds: bounds, png: buf.Bytes()}
				}
			}()
		}
		wg.Wait()
	}
	for k, i := range exportIndices {
		if results[k].err != nil {
			return results[k].err
		}
		layer := rev.Layers[i]
		bounds := results[k].bounds
		source := fmt.Sprintf("data/layer%03d.png", i+1)
		entry, err := z.Create(source)
		if err != nil {
			return err
		}
		if _, err := entry.Write(results[k].png); err != nil {
			return err
		}
		opacityStr := "1.0"
		if opQ16 := layer.opacity(); opQ16 != 65535 {
			opacityStr = strconv.FormatFloat(float64(opQ16)/65535.0, 'f', -1, 64)
		}
		entryLayer := &oraItem{
			XMLName: xml.Name{Local: "layer"}, Name: layer.Name, Source: source, X: bounds.Min.X, Y: bounds.Min.Y,
			Opacity: opacityStr, Visibility: "visible", CompositeOp: oraCompositeOp(layer.BlendMode),
		}
		if layer.ClipToBelow {
			entryLayer.ClipToBelow = "true"
		}
		if layer.Alternate || layer.Hidden {
			entryLayer.Visibility = "hidden"
		}
		if useLayerGroups {
			chain := groupChain(layer.Group, layerGroupsByID)
			lcp := 0
			for lcp < len(openStacks) && lcp < len(chain) && openStacks[lcp].groupID == chain[lcp] {
				lcp++
			}
			openStacks = openStacks[:lcp]
			for _, gid := range chain[lcp:] {
				g := layerGroupsByID[gid]
				gOpacity := "1.0"
				if opQ16 := g.opacity(); opQ16 != 65535 {
					gOpacity = strconv.FormatFloat(float64(opQ16)/65535.0, 'f', -1, 64)
				}
				vis := "visible"
				if g.Hidden {
					vis = "hidden"
				}
				gName := g.Name
				if gName == "" {
					gName = g.ID
				}
				node := &oraItem{
					XMLName:     xml.Name{Local: "stack"},
					Name:        gName,
					Opacity:     gOpacity,
					Visibility:  vis,
					CompositeOp: oraCompositeOp(g.BlendMode),
					Isolation:   "isolate",
				}
				if len(openStacks) == 0 {
					root.Items = append(root.Items, node)
				} else {
					parent := openStacks[len(openStacks)-1].node
					parent.Items = append(parent.Items, node)
				}
				openStacks = append(openStacks, openORAStack{groupID: gid, node: node})
			}
			if len(openStacks) == 0 {
				root.Items = append(root.Items, entryLayer)
			} else {
				parent := openStacks[len(openStacks)-1].node
				parent.Items = append(parent.Items, entryLayer)
			}
		} else {
			group := groups[layer.ID]
			if group.ID == "" {
				root.Items = append(root.Items, entryLayer)
			} else {
				// Group contiguous layers only. Moving one past another layer
				// would change how the image looks when independently composited.
				if group != lastGroup {
					groupNode = &oraItem{XMLName: xml.Name{Local: "stack"}, Name: group.Name, Isolation: "isolate"}
					root.Items = append(root.Items, groupNode)
				}
				groupNode.Items = append(groupNode.Items, entryLayer)
			}
			lastGroup = group
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	doc.Stacks = []oraStack{root}
	return writeORAPreview(z, doc, merged)
}

func writeORAPreview(z *zip.Writer, doc oraImage, merged image.Image) error {
	stack, err := z.Create("stack.xml")
	if err != nil {
		return err
	}
	if _, err := io.WriteString(stack, xml.Header); err != nil {
		return err
	}
	encoder := xml.NewEncoder(stack)
	encoder.Indent("", "  ")
	if err := encoder.Encode(doc); err != nil {
		return err
	}
	preview, err := z.Create("mergedimage.png")
	if err != nil {
		return err
	}
	if err := EncodePNG(preview, merged); err != nil {
		return err
	}
	thumb, err := z.Create("Thumbnails/thumbnail.png")
	if err != nil {
		return err
	}
	return EncodePNG(thumb, Thumbnail(merged))
}

func EncodePNG(w io.Writer, img image.Image) error {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		return err
	}
	// PNG starts with an 8-byte signature and the 25-byte IHDR chunk.
	const afterHeader = 33
	var srgb [13]byte
	binary.BigEndian.PutUint32(srgb[:4], 1)
	copy(srgb[4:8], "sRGB")
	binary.BigEndian.PutUint32(srgb[9:], crc32.ChecksumIEEE(srgb[4:9]))
	for _, chunk := range [][]byte{encoded.Bytes()[:afterHeader], srgb[:], encoded.Bytes()[afterHeader:]} {
		if _, err := w.Write(chunk); err != nil {
			return err
		}
	}
	return nil
}
