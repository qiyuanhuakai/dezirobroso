// Package psdimport provides a pure-Go reader for 8-bit RGB/RGBA and Grayscale
// Photoshop PSD v1 layered image documents.
package psdimport

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"strings"
	"unicode/utf16"
)

const (
	// ColorModeGrayscale is PSD color mode 1 (8-bit grayscale).
	ColorModeGrayscale uint16 = 1
	// ColorModeRGB is PSD color mode 3 (8-bit RGB/RGBA).
	ColorModeRGB uint16 = 3

	// CompressionRaw is uncompressed planar channel data (0).
	CompressionRaw uint16 = 0
	// CompressionRLE is PackBits RLE compressed channel data (1).
	CompressionRLE uint16 = 1

	// MaxCanvasDimension guards against malformed huge headers.
	MaxCanvasDimension = 30000
	// MaxLayers guards against malformed layer counts.
	MaxLayers = 8192
	// MaxPSDBytes limits total bytes read from an io.Reader.
	MaxPSDBytes = 512 << 20
)

// SectionKind identifies the PSD lsct/lsdk section divider type.
type SectionKind uint32

const (
	SectionNormal    SectionKind = 0 // Regular paint/art layer.
	SectionOpenDir   SectionKind = 1 // Open layer group header.
	SectionClosedDir SectionKind = 2 // Closed layer group header.
	SectionDivider   SectionKind = 3 // Bounding section divider (group bottom marker).
)

// Document holds the decoded PSD header, layers (in PSD bottom-to-top order),
// and reconstructed layer groups.
type Document struct {
	CanvasWidth  int
	CanvasHeight int
	Channels     uint16
	Depth        uint16
	ColorMode    uint16
	MergedAlpha  bool
	Layers       []Layer
	Groups       []Group
}

// PaintLayers returns only the non-section paint layers in bottom-to-top order.
func (d *Document) PaintLayers() []Layer {
	if d == nil {
		return nil
	}
	out := make([]Layer, 0, len(d.Layers))
	for _, l := range d.Layers {
		if l.Section == SectionNormal {
			out = append(out, l)
		}
	}
	return out
}

// Layer represents one decoded PSD layer record and its tightly cropped RGBA image.
type Layer struct {
	Name         string
	PascalName   string
	LayerID      uint32
	GroupPath    []string
	Section      SectionKind
	BlendMode    string
	Opacity      uint8
	Clipping     bool
	Visible      bool
	Flags        uint8
	Left         int
	Top          int
	Width        int
	Height       int
	RecordBounds image.Rectangle
	Image        *image.NRGBA
	Transparent  bool
}

// Group describes a reconstructed PSD folder/group from lsct/lsdk markers.
type Group struct {
	Name      string
	LayerID   uint32
	Open      bool
	BlendMode string
	Opacity   uint8
	Visible   bool
	Parent    string
	LayerIdx  []int
}

type channelInfo struct {
	id   int16
	size uint32
}

type rawLayerRecord struct {
	top, left, bottom, right int32
	channels                 []channelInfo
	blendMode                string
	opacity                  uint8
	clipping                 bool
	flags                    uint8
	pascalName               string
	unicodeName              string
	hasUnicode               bool
	layerID                  uint32
	section                  SectionKind
	sectionBlend             string
}

// ReadPSDFile opens and decodes an 8-bit RGB/Grayscale PSD v1 file from disk.
func ReadPSDFile(path string) (*Document, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return ReadPSD(f)
}

// ReadPSD decodes a Photoshop PSD v1 stream (8-bit RGB or Grayscale, raw or PackBits RLE).
func ReadPSD(r io.Reader) (*Document, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxPSDBytes+1))
	if err != nil {
		return nil, fmt.Errorf("psdimport: read stream: %w", err)
	}
	if len(data) > MaxPSDBytes {
		return nil, fmt.Errorf("psdimport: file exceeds maximum supported size (%d bytes)", MaxPSDBytes)
	}
	rd := &psdReader{buf: data}

	// 1. File Header (26 bytes)
	sig, err := rd.readBytes(4)
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated header: %w", err)
	}
	if string(sig) != "8BPS" {
		return nil, fmt.Errorf("psdimport: invalid signature %q (expected 8BPS)", string(sig))
	}
	version, err := rd.readU16()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated version: %w", err)
	}
	if version == 2 {
		return nil, errors.New("psdimport: PSB (version 2) is not supported; only PSD version 1 is supported")
	}
	if version != 1 {
		return nil, fmt.Errorf("psdimport: unsupported PSD version %d (expected 1)", version)
	}
	// Reserved 6 bytes
	if err := rd.skip(6); err != nil {
		return nil, fmt.Errorf("psdimport: truncated header reserved bytes: %w", err)
	}
	channels, err := rd.readU16()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated header channels: %w", err)
	}
	heightU32, err := rd.readU32()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated header height: %w", err)
	}
	widthU32, err := rd.readU32()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated header width: %w", err)
	}
	depth, err := rd.readU16()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated header depth: %w", err)
	}
	colorMode, err := rd.readU16()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated header color mode: %w", err)
	}

	if channels == 0 || channels > 56 {
		return nil, fmt.Errorf("psdimport: invalid channel count %d", channels)
	}
	if widthU32 == 0 || heightU32 == 0 || widthU32 > MaxCanvasDimension || heightU32 > MaxCanvasDimension {
		return nil, fmt.Errorf("psdimport: unsupported canvas dimensions %dx%d", widthU32, heightU32)
	}
	if depth != 8 {
		return nil, fmt.Errorf("psdimport: unsupported bit depth %d (only 8-bit is supported)", depth)
	}
	if colorMode != ColorModeRGB && colorMode != ColorModeGrayscale {
		return nil, fmt.Errorf("psdimport: unsupported color mode %d (only Grayscale=1 and RGB=3 are supported)", colorMode)
	}

	doc := &Document{
		CanvasWidth:  int(widthU32),
		CanvasHeight: int(heightU32),
		Channels:     channels,
		Depth:        depth,
		ColorMode:    colorMode,
	}

	// 2. Color Mode Data Section (skip)
	colorModeLen, err := rd.readU32()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated color mode section: %w", err)
	}
	if err := rd.skip(int(colorModeLen)); err != nil {
		return nil, fmt.Errorf("psdimport: truncated color mode data: %w", err)
	}

	// 3. Image Resources Section (skip)
	resourcesLen, err := rd.readU32()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated image resources section: %w", err)
	}
	if err := rd.skip(int(resourcesLen)); err != nil {
		return nil, fmt.Errorf("psdimport: truncated image resources data: %w", err)
	}

	// 4. Layer and Mask Information Section
	layerMaskLen, err := rd.readU32()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated layer/mask section length: %w", err)
	}
	if layerMaskLen == 0 {
		return doc, nil
	}
	layerMaskEnd := rd.pos + int(layerMaskLen)
	if layerMaskEnd > len(rd.buf) || layerMaskEnd < rd.pos {
		return nil, fmt.Errorf("psdimport: layer/mask section length %d exceeds file size", layerMaskLen)
	}

	layerInfoLen, err := rd.readU32()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated layer info length: %w", err)
	}
	if layerInfoLen == 0 {
		return doc, nil
	}
	layerInfoEnd := rd.pos + int(layerInfoLen)
	if layerInfoEnd > layerMaskEnd || layerInfoEnd < rd.pos {
		return nil, fmt.Errorf("psdimport: layer info length %d exceeds layer/mask section", layerInfoLen)
	}

	rawCount, err := rd.readI16()
	if err != nil {
		return nil, fmt.Errorf("psdimport: truncated layer count: %w", err)
	}
	layerCount := int(rawCount)
	if rawCount < 0 {
		doc.MergedAlpha = true
		layerCount = -layerCount
	}
	if layerCount > MaxLayers {
		return nil, fmt.Errorf("psdimport: layer count %d exceeds limit %d", layerCount, MaxLayers)
	}

	records := make([]rawLayerRecord, layerCount)
	for i := 0; i < layerCount; i++ {
		rec, err := parseLayerRecord(rd, layerInfoEnd)
		if err != nil {
			return nil, fmt.Errorf("psdimport: layer record %d: %w", i, err)
		}
		records[i] = rec
	}

	// Decode channel image data for every layer in order.
	doc.Layers = make([]Layer, layerCount)
	for i, rec := range records {
		layer, err := decodeLayerChannels(rd, rec, doc.ColorMode, layerInfoEnd)
		if err != nil {
			return nil, fmt.Errorf("psdimport: layer %d (%q): %w", i, layerDisplayName(rec), err)
		}
		doc.Layers[i] = layer
	}

	reconstructGroups(doc)
	return doc, nil
}

func layerDisplayName(rec rawLayerRecord) string {
	if rec.hasUnicode && rec.unicodeName != "" {
		return rec.unicodeName
	}
	return rec.pascalName
}

func parseLayerRecord(rd *psdReader, limit int) (rawLayerRecord, error) {
	var rec rawLayerRecord
	var err error
	if rec.top, err = rd.readI32(); err != nil {
		return rec, err
	}
	if rec.left, err = rd.readI32(); err != nil {
		return rec, err
	}
	if rec.bottom, err = rd.readI32(); err != nil {
		return rec, err
	}
	if rec.right, err = rd.readI32(); err != nil {
		return rec, err
	}
	numCh, err := rd.readU16()
	if err != nil {
		return rec, err
	}
	if numCh > 64 {
		return rec, fmt.Errorf("too many channels (%d)", numCh)
	}
	rec.channels = make([]channelInfo, numCh)
	for c := 0; c < int(numCh); c++ {
		id, err := rd.readI16()
		if err != nil {
			return rec, err
		}
		sz, err := rd.readU32()
		if err != nil {
			return rec, err
		}
		rec.channels[c] = channelInfo{id: id, size: sz}
	}

	blendSig, err := rd.readBytes(4)
	if err != nil {
		return rec, err
	}
	if string(blendSig) != "8BIM" {
		return rec, fmt.Errorf("invalid blend mode signature %q", string(blendSig))
	}
	blendKey, err := rd.readBytes(4)
	if err != nil {
		return rec, err
	}
	rec.blendMode = string(blendKey)

	meta, err := rd.readBytes(4)
	if err != nil {
		return rec, err
	}
	rec.opacity = meta[0]
	rec.clipping = meta[1] != 0
	rec.flags = meta[2]
	// meta[3] is filler.

	extraLen, err := rd.readU32()
	if err != nil {
		return rec, err
	}
	extraEnd := rd.pos + int(extraLen)
	if extraEnd > limit || extraEnd < rd.pos {
		return rec, fmt.Errorf("extra data length %d exceeds layer info section", extraLen)
	}

	// Layer mask data (skip)
	maskLen, err := rd.readU32()
	if err != nil {
		return rec, err
	}
	if rd.pos+int(maskLen) > extraEnd {
		return rec, errors.New("layer mask data exceeds extra section")
	}
	rd.pos += int(maskLen)

	// Layer blending ranges (skip)
	rangesLen, err := rd.readU32()
	if err != nil {
		return rec, err
	}
	if rd.pos+int(rangesLen) > extraEnd {
		return rec, errors.New("layer blending ranges exceed extra section")
	}
	rd.pos += int(rangesLen)

	// Layer name: Pascal string padded to a multiple of 4 bytes.
	if rd.pos >= extraEnd {
		return rec, errors.New("missing Pascal layer name")
	}
	nameLen := int(rd.buf[rd.pos])
	rd.pos++
	if rd.pos+nameLen > extraEnd {
		return rec, errors.New("Pascal layer name exceeds extra section")
	}
	rec.pascalName = string(rd.buf[rd.pos : rd.pos+nameLen])
	rd.pos += nameLen
	// Pad total (1 + nameLen) to multiple of 4 bytes.
	if pad := (4 - ((1 + nameLen) % 4)) % 4; pad > 0 {
		if rd.pos+pad > extraEnd {
			return rec, errors.New("Pascal layer name padding exceeds extra section")
		}
		rd.pos += pad
	}

	// Additional Layer Information tagged blocks (luni, lsct, lsdk, lyid, etc.)
	for rd.pos+12 <= extraEnd {
		// Handle optional 2-byte zero alignment padding between blocks written by some encoders.
		if rd.pos+4 <= extraEnd && rd.buf[rd.pos] == 0 && rd.buf[rd.pos+1] == 0 {
			if rd.pos+6 <= extraEnd && (string(rd.buf[rd.pos+2:rd.pos+6]) == "8BIM" || string(rd.buf[rd.pos+2:rd.pos+6]) == "8B64") {
				rd.pos += 2
				if rd.pos+12 > extraEnd {
					break
				}
			}
		}
		sig := string(rd.buf[rd.pos : rd.pos+4])
		if sig != "8BIM" && sig != "8B64" {
			// Stop cleanly if trailing padding remains.
			break
		}
		key := string(rd.buf[rd.pos+4 : rd.pos+8])
		blockLen := int(binary.BigEndian.Uint32(rd.buf[rd.pos+8 : rd.pos+12]))
		rd.pos += 12
		if blockLen < 0 || rd.pos+blockLen > extraEnd {
			return rec, fmt.Errorf("tagged block %q length %d exceeds extra section", key, blockLen)
		}
		payload := rd.buf[rd.pos : rd.pos+blockLen]
		switch key {
		case "luni":
			if len(payload) >= 4 {
				unitCount := int(binary.BigEndian.Uint32(payload[:4]))
				if 4+2*unitCount <= len(payload) {
					units := make([]uint16, unitCount)
					for u := 0; u < unitCount; u++ {
						units[u] = binary.BigEndian.Uint16(payload[4+2*u : 6+2*u])
					}
					decoded := string(utf16.Decode(units))
					rec.unicodeName = strings.TrimRight(decoded, "\x00")
					rec.hasUnicode = true
				}
			}
		case "lyid":
			if len(payload) >= 4 {
				rec.layerID = binary.BigEndian.Uint32(payload[:4])
			}
		case "lsct", "lsdk":
			if len(payload) >= 4 {
				rec.section = SectionKind(binary.BigEndian.Uint32(payload[:4]))
			}
			if len(payload) >= 12 && string(payload[4:8]) == "8BIM" {
				rec.sectionBlend = string(payload[8:12])
			}
		}
		// Advance past payload (padded to even byte boundary per PSD v1).
		advance := blockLen + (blockLen & 1)
		if rd.pos+advance > extraEnd {
			advance = blockLen
		}
		rd.pos += advance
	}

	rd.pos = extraEnd
	return rec, nil
}

func decodeLayerChannels(rd *psdReader, rec rawLayerRecord, colorMode uint16, limit int) (Layer, error) {
	recW := int(rec.right - rec.left)
	recH := int(rec.bottom - rec.top)
	if recW < 0 || recH < 0 {
		return Layer{}, fmt.Errorf("invalid layer bounds (%d,%d)-(%d,%d)", rec.left, rec.top, rec.right, rec.bottom)
	}
	if recW > MaxCanvasDimension || recH > MaxCanvasDimension {
		return Layer{}, fmt.Errorf("layer dimensions %dx%d exceed maximum %d", recW, recH, MaxCanvasDimension)
	}

	layer := Layer{
		Name:         layerDisplayName(rec),
		PascalName:   rec.pascalName,
		LayerID:      rec.layerID,
		Section:      rec.section,
		BlendMode:    rec.blendMode,
		Opacity:      rec.opacity,
		Clipping:     rec.clipping,
		Visible:      (rec.flags & 0x02) == 0,
		Flags:        rec.flags,
		Left:         int(rec.left),
		Top:          int(rec.top),
		RecordBounds: image.Rect(int(rec.left), int(rec.top), int(rec.right), int(rec.bottom)),
	}
	if rec.sectionBlend != "" && rec.section != SectionNormal {
		layer.BlendMode = rec.sectionBlend
	}

	// Read every channel's raw slice and decode known image channels.
	var planes [4][]byte // 0=R, 1=G, 2=B, 3=A
	hasAlpha := false

	for _, ch := range rec.channels {
		chSize := int(ch.size)
		if chSize < 2 || rd.pos+chSize > limit {
			return Layer{}, fmt.Errorf("channel %d data (len %d) out of bounds", ch.id, chSize)
		}
		chBytes := rd.buf[rd.pos : rd.pos+chSize]
		rd.pos += chSize

		// Skip pixel decoding for empty/section layers or mask channels (-2, -3, etc.).
		if recW == 0 || recH == 0 || rec.section != SectionNormal {
			continue
		}
		targetIdx := -1
		switch ch.id {
		case -1:
			targetIdx = 3
			hasAlpha = true
		case 0:
			targetIdx = 0
		case 1:
			if colorMode == ColorModeRGB {
				targetIdx = 1
			}
		case 2:
			if colorMode == ColorModeRGB {
				targetIdx = 2
			}
		}
		if targetIdx < 0 {
			continue
		}

		comp := binary.BigEndian.Uint16(chBytes[:2])
		payload := chBytes[2:]
		var decoded []byte
		var err error
		switch comp {
		case CompressionRaw:
			expected := recW * recH
			if len(payload) < expected {
				return Layer{}, fmt.Errorf("raw channel %d truncated (%d < %d)", ch.id, len(payload), expected)
			}
			decoded = payload[:expected]
		case CompressionRLE:
			decoded, err = decodeRLEChannel(payload, recW, recH)
			if err != nil {
				return Layer{}, fmt.Errorf("RLE channel %d: %w", ch.id, err)
			}
		default:
			return Layer{}, fmt.Errorf("unsupported channel compression %d (only raw=0 and RLE=1 are supported)", comp)
		}
		planes[targetIdx] = decoded
	}

	if recW == 0 || recH == 0 || rec.section != SectionNormal {
		layer.Transparent = true
		return layer, nil
	}

	// For Grayscale mode, replicate channel 0 into G and B.
	if colorMode == ColorModeGrayscale {
		planes[1] = planes[0]
		planes[2] = planes[0]
	}

	// Determine tight non-transparent bounding box.
	minX, minY := recW, recH
	maxX, maxY := -1, -1
	if !hasAlpha || planes[3] == nil {
		// Fully opaque layer.
		minX, minY, maxX, maxY = 0, 0, recW-1, recH-1
	} else {
		alpha := planes[3]
		for y := 0; y < recH; y++ {
			row := alpha[y*recW : (y+1)*recW]
			for x, a := range row {
				if a != 0 {
					if x < minX {
						minX = x
					}
					if x > maxX {
						maxX = x
					}
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}
	}

	if maxX < minX || maxY < minY {
		layer.Transparent = true
		return layer, nil
	}

	cropW := maxX - minX + 1
	cropH := maxY - minY + 1
	img := image.NewNRGBA(image.Rect(0, 0, cropW, cropH))
	rPlane, gPlane, bPlane, aPlane := planes[0], planes[1], planes[2], planes[3]

	for cy := 0; cy < cropH; cy++ {
		sy := minY + cy
		srcRowOff := sy * recW
		dstRowOff := cy * img.Stride
		for cx := 0; cx < cropW; cx++ {
			si := srcRowOff + minX + cx
			di := dstRowOff + 4*cx
			if rPlane != nil {
				img.Pix[di] = rPlane[si]
			}
			if gPlane != nil {
				img.Pix[di+1] = gPlane[si]
			}
			if bPlane != nil {
				img.Pix[di+2] = bPlane[si]
			}
			if aPlane != nil {
				img.Pix[di+3] = aPlane[si]
			} else {
				img.Pix[di+3] = 255
			}
		}
	}

	layer.Left = int(rec.left) + minX
	layer.Top = int(rec.top) + minY
	layer.Width = cropW
	layer.Height = cropH
	layer.Image = img
	return layer, nil
}

// reconstructGroups walks PSD layers top-to-bottom (reverse of PSD storage order)
// to match folder headers (SectionOpenDir/SectionClosedDir) with their matching
// bottom bounding dividers (SectionDivider), populating Layer.GroupPath and Document.Groups.
func reconstructGroups(doc *Document) {
	type activeGroup struct {
		groupIdx int
		name     string
	}
	var stack []activeGroup
	for i := len(doc.Layers) - 1; i >= 0; i-- {
		l := &doc.Layers[i]
		switch l.Section {
		case SectionOpenDir, SectionClosedDir:
			parent := ""
			if len(stack) > 0 {
				parent = stack[len(stack)-1].name
			}
			g := Group{
				Name:      l.Name,
				LayerID:   l.LayerID,
				Open:      l.Section == SectionOpenDir,
				BlendMode: l.BlendMode,
				Opacity:   l.Opacity,
				Visible:   l.Visible,
				Parent:    parent,
			}
			doc.Groups = append(doc.Groups, g)
			stack = append(stack, activeGroup{groupIdx: len(doc.Groups) - 1, name: l.Name})
		case SectionDivider:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default:
			if len(stack) > 0 {
				path := make([]string, len(stack))
				for k, ag := range stack {
					path[k] = ag.name
				}
				l.GroupPath = path
				top := stack[len(stack)-1]
				doc.Groups[top.groupIdx].LayerIdx = append(doc.Groups[top.groupIdx].LayerIdx, i)
			}
		}
	}
}

type psdReader struct {
	buf []byte
	pos int
}

func (r *psdReader) readBytes(n int) ([]byte, error) {
	if n < 0 || r.pos+n > len(r.buf) {
		return nil, io.ErrUnexpectedEOF
	}
	out := r.buf[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *psdReader) skip(n int) error {
	if n < 0 || r.pos+n > len(r.buf) {
		return io.ErrUnexpectedEOF
	}
	r.pos += n
	return nil
}

func (r *psdReader) readU16() (uint16, error) {
	b, err := r.readBytes(2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(b), nil
}

func (r *psdReader) readI16() (int16, error) {
	u, err := r.readU16()
	return int16(u), err
}

func (r *psdReader) readU32() (uint32, error) {
	b, err := r.readBytes(4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b), nil
}

func (r *psdReader) readI32() (int32, error) {
	u, err := r.readU32()
	return int32(u), err
}

// Unused import guard for bytes (used by writer/helpers if needed).
var _ = bytes.NewReader
