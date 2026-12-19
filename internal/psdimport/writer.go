package psdimport

import (
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"unicode/utf16"
)

// WriteLayerSpec describes one layer (or group section record) for WriteMinimalPSD.
type WriteLayerSpec struct {
	Name       string
	PascalName string // optional override; defaults to ASCII-sanitized Name
	LayerID    uint32
	Left       int
	Top        int
	Image      *image.NRGBA
	BlendMode  string // 4-char key, default "norm"
	Opacity    uint8  // 0..255; if OpacitySet is false and Opacity == 0, defaults to 255
	OpacitySet bool
	Clipping   bool
	Hidden     bool
	Section    SectionKind
}

// WriteOptions configures WriteMinimalPSD.
type WriteOptions struct {
	CanvasWidth  int
	CanvasHeight int
	ColorMode    uint16 // ColorModeRGB (default 3) or ColorModeGrayscale (1)
	CompressRLE  bool   // true = PackBits RLE (compression 1), false = raw (compression 0)
	MergedAlpha  bool   // true = write negative layer count (Photoshop / pilot.WritePSD convention)
	Resources    []byte // optional raw Image Resources bytes
}

// WriteMinimalPSD writes a valid PSD v1 file with the given layers (bottom-to-top).
// It supports both raw and PackBits RLE compression, RGB8 and Grayscale8, Unicode
// luni names, lyid, lsct group markers, and negative layer count (merged alpha).
func WriteMinimalPSD(w io.Writer, opts WriteOptions, layers []WriteLayerSpec) error {
	if opts.CanvasWidth <= 0 || opts.CanvasHeight <= 0 {
		return fmt.Errorf("psdimport: invalid canvas size %dx%d", opts.CanvasWidth, opts.CanvasHeight)
	}
	colorMode := opts.ColorMode
	if colorMode == 0 {
		colorMode = ColorModeRGB
	}
	if colorMode != ColorModeRGB && colorMode != ColorModeGrayscale {
		return fmt.Errorf("psdimport: unsupported color mode %d", colorMode)
	}
	numCanvasChannels := uint16(4)
	if colorMode == ColorModeGrayscale {
		numCanvasChannels = 2
	}

	be := binary.BigEndian
	var out []byte

	// 1. Header (26 bytes)
	out = append(out, "8BPS"...)
	out = be.AppendUint16(out, 1) // PSD v1
	out = append(out, 0, 0, 0, 0, 0, 0)
	out = be.AppendUint16(out, numCanvasChannels)
	out = be.AppendUint32(out, uint32(opts.CanvasHeight))
	out = be.AppendUint32(out, uint32(opts.CanvasWidth))
	out = be.AppendUint16(out, 8) // 8-bit depth
	out = be.AppendUint16(out, colorMode)

	// 2. Color Mode Data (empty)
	out = be.AppendUint32(out, 0)

	// 3. Image Resources
	out = be.AppendUint32(out, uint32(len(opts.Resources)))
	out = append(out, opts.Resources...)

	// 4. Layer and Mask Information
	type encodedLayer struct {
		record   []byte
		channels [][]byte // each includes 2-byte compression header
	}
	encoded := make([]encodedLayer, len(layers))
	for i, spec := range layers {
		el, err := encodeLayerSpec(spec, colorMode, opts.CompressRLE)
		if err != nil {
			return fmt.Errorf("psdimport: encode layer %d (%q): %w", i, spec.Name, err)
		}
		encoded[i] = el
	}

	var layerInfo []byte
	count16 := int16(len(layers))
	if opts.MergedAlpha {
		count16 = -count16
	}
	layerInfo = be.AppendUint16(layerInfo, uint16(count16))
	for _, el := range encoded {
		layerInfo = append(layerInfo, el.record...)
	}
	for _, el := range encoded {
		for _, ch := range el.channels {
			layerInfo = append(layerInfo, ch...)
		}
	}
	if len(layerInfo)%2 != 0 {
		layerInfo = append(layerInfo, 0)
	}

	// Layer and Mask Info = 4 (layerInfoLen) + len(layerInfo) + 4 (empty global mask)
	out = be.AppendUint32(out, uint32(4+len(layerInfo)+4))
	out = be.AppendUint32(out, uint32(len(layerInfo)))
	out = append(out, layerInfo...)
	out = be.AppendUint32(out, 0) // Global layer mask info

	// 5. Image Data Section (minimal raw merged composite: zeros)
	out = be.AppendUint16(out, CompressionRaw)
	mergedBytes := int(numCanvasChannels) * opts.CanvasWidth * opts.CanvasHeight
	out = append(out, make([]byte, mergedBytes)...)

	_, err := w.Write(out)
	return err
}

func encodeLayerSpec(spec WriteLayerSpec, colorMode uint16, compressRLE bool) (struct {
	record   []byte
	channels [][]byte
}, error) {
	be := binary.BigEndian
	var res struct {
		record   []byte
		channels [][]byte
	}

	var chIDs []int16
	if colorMode == ColorModeGrayscale {
		chIDs = []int16{0, -1}
	} else {
		chIDs = []int16{0, 1, 2, -1}
	}

	var top, left, bottom, right int32
	w, h := 0, 0
	if spec.Section == SectionNormal && spec.Image != nil && !spec.Image.Bounds().Empty() {
		b := spec.Image.Bounds()
		w, h = b.Dx(), b.Dy()
		left = int32(spec.Left)
		top = int32(spec.Top)
		right = left + int32(w)
		bottom = top + int32(h)
	}

	res.channels = make([][]byte, len(chIDs))
	for ci, chID := range chIDs {
		if w == 0 || h == 0 {
			res.channels[ci] = []byte{0, 0} // raw, 0 bytes
			continue
		}
		plane := make([]byte, w*h)
		img := spec.Image
		b := img.Bounds()
		pixOff := 0
		switch chID {
		case 0:
			pixOff = 0
		case 1:
			pixOff = 1
		case 2:
			pixOff = 2
		case -1:
			pixOff = 3
		}
		for y := 0; y < h; y++ {
			rowBase := img.PixOffset(b.Min.X, b.Min.Y+y)
			for x := 0; x < w; x++ {
				plane[y*w+x] = img.Pix[rowBase+4*x+pixOff]
			}
		}
		if compressRLE {
			packed, err := encodeRLEChannel(plane, w, h)
			if err != nil {
				return res, err
			}
			buf := make([]byte, 2+len(packed))
			be.PutUint16(buf[:2], CompressionRLE)
			copy(buf[2:], packed)
			res.channels[ci] = buf
		} else {
			buf := make([]byte, 2+len(plane))
			be.PutUint16(buf[:2], CompressionRaw)
			copy(buf[2:], plane)
			res.channels[ci] = buf
		}
	}

	var rec []byte
	rec = be.AppendUint32(rec, uint32(top))
	rec = be.AppendUint32(rec, uint32(left))
	rec = be.AppendUint32(rec, uint32(bottom))
	rec = be.AppendUint32(rec, uint32(right))
	rec = be.AppendUint16(rec, uint16(len(chIDs)))
	for ci, chID := range chIDs {
		rec = be.AppendUint16(rec, uint16(chID))
		rec = be.AppendUint32(rec, uint32(len(res.channels[ci])))
	}

	blend := spec.BlendMode
	if len(blend) != 4 {
		blend = "norm"
	}
	rec = append(rec, "8BIM"...)
	rec = append(rec, blend...)

	opacity := spec.Opacity
	if !spec.OpacitySet && opacity == 0 {
		opacity = 255
	}
	clipping := byte(0)
	if spec.Clipping && spec.Section == SectionNormal {
		clipping = 1
	}
	flags := byte(0)
	if spec.Hidden {
		flags |= 0x02
	}
	if spec.Section != SectionNormal {
		flags |= 0x18
	}
	rec = append(rec, opacity, clipping, flags, 0)

	// Extra data
	extra := make([]byte, 8) // empty mask + empty blend ranges
	pascal := spec.PascalName
	if pascal == "" {
		pascal = asciiPascal(spec.Name)
	}
	if len(pascal) > 255 {
		pascal = pascal[:255]
	}
	extra = append(extra, byte(len(pascal)))
	extra = append(extra, pascal...)
	for len(extra)%4 != 0 {
		extra = append(extra, 0)
	}

	// Unicode name 'luni'
	units := utf16.Encode([]rune(spec.Name))
	extra = append(extra, "8BIMluni"...)
	extra = be.AppendUint32(extra, uint32(4+2*len(units)))
	extra = be.AppendUint32(extra, uint32(len(units)))
	for _, u := range units {
		extra = be.AppendUint16(extra, u)
	}

	// Layer ID 'lyid'
	if spec.LayerID != 0 {
		extra = append(extra, "8BIMlyid"...)
		extra = be.AppendUint32(extra, 4)
		extra = be.AppendUint32(extra, spec.LayerID)
	}

	// Section divider 'lsct'
	if spec.Section != SectionNormal {
		extra = append(extra, "8BIMlsct"...)
		if spec.Section == SectionDivider {
			extra = be.AppendUint32(extra, 4)
			extra = be.AppendUint32(extra, uint32(spec.Section))
		} else {
			extra = be.AppendUint32(extra, 12)
			extra = be.AppendUint32(extra, uint32(spec.Section))
			extra = append(extra, "8BIM"...)
			extra = append(extra, blend...)
		}
	}

	rec = be.AppendUint32(rec, uint32(len(extra)))
	rec = append(rec, extra...)
	res.record = rec
	return res, nil
}

func asciiPascal(s string) string {
	var b []byte
	for i := 0; i < len(s) && len(b) < 255; i++ {
		if s[i] >= 0x20 && s[i] < 0x7f {
			b = append(b, s[i])
		} else {
			b = append(b, '_')
		}
	}
	return string(b)
}
