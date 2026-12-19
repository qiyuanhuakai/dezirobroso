package psdimport

import (
	"encoding/binary"
	"fmt"
)

// decodePackBits decodes a single PackBits RLE scanline into dst (exact width bytes).
// Per the Adobe PSD specification:
//   - header in [0..127]: copy the next (header + 1) literal bytes
//   - header in [-127..-1]: repeat the next single byte (1 - header) times
//   - header == -128: no-op
func decodePackBits(dst, src []byte) error {
	di := 0
	si := 0
	for di < len(dst) {
		if si >= len(src) {
			return fmt.Errorf("psdimport: PackBits scanline truncated at output byte %d/%d", di, len(dst))
		}
		hdr := int8(src[si])
		si++
		switch {
		case hdr >= 0:
			count := int(hdr) + 1
			if si+count > len(src) {
				return fmt.Errorf("psdimport: PackBits literal run (%d bytes) exceeds scanline data", count)
			}
			if di+count > len(dst) {
				return fmt.Errorf("psdimport: PackBits literal run overflows scanline width %d", len(dst))
			}
			copy(dst[di:di+count], src[si:si+count])
			si += count
			di += count
		case hdr >= -127:
			count := 1 - int(hdr)
			if si >= len(src) {
				return fmt.Errorf("psdimport: PackBits repeat run missing value byte")
			}
			if di+count > len(dst) {
				return fmt.Errorf("psdimport: PackBits repeat run overflows scanline width %d", len(dst))
			}
			val := src[si]
			si++
			for i := 0; i < count; i++ {
				dst[di+i] = val
			}
			di += count
		default:
			// hdr == -128 is a PackBits no-op.
		}
	}
	return nil
}

// decodeRLEChannel decodes a single PSD v1 PackBits-compressed channel plane.
// data must start immediately after the 2-byte compression header.
func decodeRLEChannel(data []byte, width, height int) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, nil
	}
	tableBytes := 2 * height
	if len(data) < tableBytes {
		return nil, fmt.Errorf("psdimport: RLE row length table truncated (%d < %d)", len(data), tableBytes)
	}
	out := make([]byte, width*height)
	pos := tableBytes
	for y := 0; y < height; y++ {
		rowLen := int(binary.BigEndian.Uint16(data[2*y : 2*y+2]))
		if pos+rowLen > len(data) {
			return nil, fmt.Errorf("psdimport: RLE scanline %d truncated (need %d bytes, have %d)", y, rowLen, len(data)-pos)
		}
		if err := decodePackBits(out[y*width:(y+1)*width], data[pos:pos+rowLen]); err != nil {
			return nil, fmt.Errorf("psdimport: scanline %d: %w", y, err)
		}
		pos += rowLen
	}
	return out, nil
}

// encodePackBitsRow encodes one scanline using standard PackBits RLE.
func encodePackBitsRow(dst, row []byte) []byte {
	const packetLimit = 128
	for len(row) != 0 {
		run := 1
		for run < len(row) && run < packetLimit && row[run] == row[0] {
			run++
		}
		if run >= 3 {
			dst = append(dst, byte(1-run), row[0])
			row = row[run:]
			continue
		}
		n := run
		for n < len(row) && n < packetLimit {
			if n+2 < len(row) && row[n] == row[n+1] && row[n] == row[n+2] {
				break
			}
			n++
		}
		dst = append(dst, byte(n-1))
		dst = append(dst, row[:n]...)
		row = row[n:]
	}
	return dst
}

// encodeRLEChannel encodes a width*height channel plane as PSD v1 PackBits RLE
// (2-byte big-endian row-length table followed by PackBits scanlines).
func encodeRLEChannel(plane []byte, width, height int) ([]byte, error) {
	if len(plane) != width*height {
		return nil, fmt.Errorf("psdimport: plane length %d does not match %dx%d", len(plane), width, height)
	}
	tableBytes := 2 * height
	out := make([]byte, tableBytes)
	for y := 0; y < height; y++ {
		start := len(out)
		out = encodePackBitsRow(out, plane[y*width:(y+1)*width])
		rowLen := len(out) - start
		if rowLen > 65535 {
			return nil, fmt.Errorf("psdimport: RLE scanline %d exceeds 65535 bytes", y)
		}
		binary.BigEndian.PutUint16(out[2*y:2*y+2], uint16(rowLen))
	}
	return out, nil
}
