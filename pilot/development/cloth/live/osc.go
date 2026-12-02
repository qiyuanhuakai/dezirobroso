package main

import (
	"bytes"
	"encoding/binary"
	"math"
)

// Session uses received VMC traffic to keep a source active and ignores Apply.
const vmcKeepalive = "/VMC/Ext/Blend/Apply\x00\x00\x00\x00,\x00\x00\x00"

func stringField(data []byte) (string, []byte) {
	end := bytes.IndexByte(data, 0)
	if end < 0 || (end+4)&^3 > len(data) {
		return "", nil
	}
	return string(data[:end]), data[(end+4)&^3:]
}

func visit(data []byte, depth int, handle func(string, string, []byte)) {
	if depth > 8 {
		return
	}
	address, rest := stringField(data)
	if address == "#bundle" {
		if len(rest) < 8 {
			return
		}
		for rest = rest[8:]; len(rest) >= 4; {
			size := int(binary.BigEndian.Uint32(rest[:4]))
			rest = rest[4:]
			if size <= 0 || size > len(rest) {
				return
			}
			visit(rest[:size], depth+1, handle)
			rest = rest[size:]
		}
		return
	}
	tags, rest := stringField(rest)
	handle(address, tags, rest)
}

func readFloat(data []byte) float64 {
	return float64(math.Float32frombits(binary.BigEndian.Uint32(data)))
}

func rollDegrees(data []byte) (float64, bool) {
	if len(data) != 28 {
		return 0, false
	}
	// VMC to the same quaternion axes used by Session's facetrack-d adaptor.
	x := -readFloat(data[20:24])
	y := readFloat(data[12:16])
	z := -readFloat(data[16:20])
	w := readFloat(data[24:28])
	norm := math.Sqrt(x*x + y*y + z*z + w*w)
	if !finite(norm) || norm < 1e-6 {
		return 0, false
	}
	return math.Atan2(2*(w*x+y*z), norm*norm-2*(x*x+y*y)) * 180 / math.Pi, true
}

func blendMessage(name string) []byte {
	var message []byte
	for _, field := range []string{"/VMC/Ext/Blend/Val", ",sf", name} {
		message = append(message, field...)
		message = append(message, make([]byte, 4-len(field)%4)...)
	}
	return append(message, 0, 0, 0, 0)
}

func appendBundle(out []byte, messages [][]byte) []byte {
	out = append(out, "#bundle\x00\x00\x00\x00\x00\x00\x00\x00\x01"...)
	for _, message := range messages {
		out = binary.BigEndian.AppendUint32(out, uint32(len(message)))
		out = append(out, message...)
	}
	return out
}
