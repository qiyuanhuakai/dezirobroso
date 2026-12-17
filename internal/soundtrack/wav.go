package soundtrack

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// WriteWAV writes the track as a 16-bit PCM stereo WAV file.
func WriteWAV(path string, t *Track, overwrite bool) error {
	if t == nil || len(t.Left) == 0 || t.SampleRate <= 0 {
		return errors.New("E_SCHEMA: soundtrack is empty")
	}
	if len(t.Left) != len(t.Right) {
		return errors.New("E_SCHEMA: soundtrack channels have different lengths")
	}
	if !strings.EqualFold(filepath.Ext(path), ".wav") {
		return errors.New("E_SCHEMA: soundtrack output must have .wav extension")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE
	if overwrite {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	dataBytes := len(t.Left) * 4
	header := make([]byte, 44)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], uint32(36+dataBytes))
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16)
	binary.LittleEndian.PutUint16(header[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(header[22:24], 2) // channels
	binary.LittleEndian.PutUint32(header[24:28], uint32(t.SampleRate))
	binary.LittleEndian.PutUint32(header[28:32], uint32(t.SampleRate*4)) // byte rate
	binary.LittleEndian.PutUint16(header[32:34], 4)                      // block align
	binary.LittleEndian.PutUint16(header[34:36], 16)                     // bits per sample
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], uint32(dataBytes))
	_, writeErr := f.Write(header)
	buf := make([]byte, 0, 64*1024)
	for i := range t.Left {
		l := int16(clamp(float64(t.Left[i]), -1, 1) * 32767)
		r := int16(clamp(float64(t.Right[i]), -1, 1) * 32767)
		buf = binary.LittleEndian.AppendUint16(buf, uint16(l))
		buf = binary.LittleEndian.AppendUint16(buf, uint16(r))
		if len(buf) >= 64*1024 {
			if _, err := f.Write(buf); err != nil {
				writeErr = errors.Join(writeErr, err)
				break
			}
			buf = buf[:0]
		}
	}
	if len(buf) > 0 && writeErr == nil {
		if _, err := f.Write(buf); err != nil {
			writeErr = err
		}
	}
	if err := errors.Join(writeErr, f.Close()); err != nil {
		if !overwrite {
			_ = os.Remove(path)
		}
		return fmt.Errorf("E_IO: write soundtrack: %w", err)
	}
	return nil
}