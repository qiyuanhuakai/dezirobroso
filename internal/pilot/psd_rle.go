package pilot

import (
	"context"
	"encoding/binary"
	"image"
)

func fillPSDRow(row, interleaved []byte, channel int, matte bool) {
	if !matte {
		for x := range row {
			row[x] = interleaved[4*x+channel]
		}
		return
	}
	for x := range row {
		value := int(interleaved[4*x+channel])
		alpha := int(interleaved[4*x+3])
		row[x] = byte((value*alpha + 255*(255-alpha) + 127) / 255)
	}
}

// packPSDPlanes returns the row lengths followed by the PackBits rows. The
// merged image has one table for every plane. A layer channel has its own
// table. A nil result means uncompressed data takes no more space.
func packPSDPlanes(ctx context.Context, img *image.NRGBA, bounds image.Rectangle, first, count int, whiteMatte bool) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rawSize := bounds.Dx() * bounds.Dy() * count
	tableSize := 2 * bounds.Dy() * count
	if tableSize >= rawSize {
		return nil, nil
	}
	data := make([]byte, tableSize)
	row := make([]byte, bounds.Dx())
	entry := 0
	for channel := first; channel < first+count; channel++ {
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			fillPSDRow(row, img.Pix[img.PixOffset(bounds.Min.X, y):], channel, whiteMatte && channel < 3)
			start := len(data)
			data = packPSDRow(data, row)
			if len(data) >= rawSize || len(data)-start > 65535 {
				return nil, nil
			}
			binary.BigEndian.PutUint16(data[entry:], uint16(len(data)-start))
			entry += 2
		}
	}
	return data, nil
}

func packPSDRow(dst, row []byte) []byte {
	const packetLimit = 128
	for len(row) != 0 {
		run := 1
		for run < min(len(row), packetLimit) && row[run] == row[0] {
			run++
		}
		if run >= 3 {
			dst = append(dst, byte(1-run), row[0])
			row = row[run:]
			continue
		}
		// A one- or two-byte repeat fits in the surrounding literal packet.
		n := run
		for n < min(len(row), packetLimit) {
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
