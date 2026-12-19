package pilotcheck

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// TrackingSignals lists the ordered VMC blendshape signals used by tracking checks.
var TrackingSignals = []string{
	"eyeBlinkRight", "eyeBlinkLeft", "jawOpen", "eyeLookInLeft",
	"eyeLookOutLeft", "eyeLookUpLeft", "eyeLookDownLeft",
}

// TrackingPoses defines the named facial expression poses exercised by tracking checks.
var TrackingPoses = map[string]map[string]float64{
	"neutral":    {},
	"wink":       {"eyeBlinkRight": 1},
	"half-blink": {"eyeBlinkLeft": 0.55, "eyeBlinkRight": 0.55},
	"blink":      {"eyeBlinkLeft": 1, "eyeBlinkRight": 1},
	"speak":      {"jawOpen": 0.8},
	"gaze":       {"eyeLookOutLeft": 0.75, "eyeLookUpLeft": 0.75},
	"blink-gaze": {"eyeBlinkLeft": 1, "eyeBlinkRight": 1, "eyeLookOutLeft": 0.75, "eyeLookUpLeft": 0.75},
	"reset":      {},
}

// HeadPose pairs Euler angles (roll, pitch, yaw in degrees) with blendshape values.
type HeadPose struct {
	Angles [3]float64
	Values map[string]float64
}

// TrackingHeadPoses defines the named Head bone poses exercised when --head is enabled.
var TrackingHeadPoses = map[string]HeadPose{
	"tilt-left":       {Angles: [3]float64{-25, 0, 0}, Values: map[string]float64{}},
	"tilt-right":      {Angles: [3]float64{25, 0, 0}, Values: map[string]float64{}},
	"nod-up":          {Angles: [3]float64{0, 24, 0}, Values: map[string]float64{}},
	"nod-down":        {Angles: [3]float64{0, -24, 0}, Values: map[string]float64{}},
	"turn-left":       {Angles: [3]float64{0, 0, -28}, Values: map[string]float64{}},
	"turn-right":      {Angles: [3]float64{0, 0, 28}, Values: map[string]float64{}},
	"head-blink":      {Angles: [3]float64{18, 13, 21}, Values: TrackingPoses["blink"]},
	"head-blink-gaze": {Angles: [3]float64{18, 13, 21}, Values: TrackingPoses["blink-gaze"]},
}

// DiffSummary reports the number of changed pixels and their bounding rectangle.
type DiffSummary struct {
	ChangedPixels int    `json:"changed_pixels"`
	Bounds        *[4]int `json:"bounds"`
}

// OBSClient is the minimal interface used to drive OBS WebSocket during checks.
type OBSClient interface {
	Request(name string, args map[string]any) (map[string]any, error)
}

// OBSSHA64 returns standard Base64 of the SHA-256 digest of value.
func OBSSHA64(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// OSCString encodes value as a NUL-terminated, 4-byte padded OSC string.
func OSCString(value string) []byte {
	data := append([]byte(value), 0)
	pad := (4 - len(data)%4) % 4
	if pad > 0 {
		data = append(data, make([]byte, pad)...)
	}
	return data
}

// VMCBlendshape encodes a /VMC/Ext/Blend/Val OSC packet.
func VMCBlendshape(name string, value float32) []byte {
	var buf bytes.Buffer
	buf.Write(OSCString("/VMC/Ext/Blend/Val"))
	buf.Write(OSCString(",sf"))
	buf.Write(OSCString(name))
	_ = binary.Write(&buf, binary.BigEndian, value)
	return buf.Bytes()
}

// VMCHead encodes a /VMC/Ext/Bone/Pos Head bone OSC packet from roll, pitch, yaw in degrees.
func VMCHead(roll, pitch, yaw float64) []byte {
	hr := roll * math.Pi / 180 / 2
	hp := pitch * math.Pi / 180 / 2
	hy := yaw * math.Pi / 180 / 2
	cr, cp, cy := math.Cos(hr), math.Cos(hp), math.Cos(hy)
	sr, sp, sy := math.Sin(hr), math.Sin(hp), math.Sin(hy)
	w := cr*cp*cy + sr*sp*sy
	x := sr*cp*cy - cr*sp*sy
	y := cr*sp*cy + sr*cp*sy
	z := cr*cp*sy - sr*sp*cy
	// facetrack-d maps VMC quaternion components to (w, -z, x, -y).
	var buf bytes.Buffer
	buf.Write(OSCString("/VMC/Ext/Bone/Pos"))
	buf.Write(OSCString(",sfffffff"))
	buf.Write(OSCString("Head"))
	vals := [7]float32{0, 0, 0, float32(y), float32(-z), float32(-x), float32(w)}
	for _, v := range vals {
		_ = binary.Write(&buf, binary.BigEndian, v)
	}
	return buf.Bytes()
}

// SummarizeDifference counts pixels differing in any RGBA channel and computes their bounds.
func SummarizeDifference(base, frame *image.NRGBA) (DiffSummary, error) {
	if base.Bounds().Size() != frame.Bounds().Size() {
		return DiffSummary{}, errors.New("OBS screenshot dimensions changed during tracking")
	}
	mask := changedPixelMask(base, frame)
	count := pixelCount(mask)
	var bounds *[4]int
	if r, ok := maskBounds(mask); ok {
		b := [4]int{r.Min.X, r.Min.Y, r.Max.X, r.Max.Y}
		bounds = &b
	}
	return DiffSummary{ChangedPixels: count, Bounds: bounds}, nil
}

func alphaExtrema(img *image.NRGBA) [2]uint8 {
	b := img.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 {
		return [2]uint8{0, 0}
	}
	minA, maxA := uint8(255), uint8(0)
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			a := img.Pix[y*img.Stride+x*4+3]
			if a < minA {
				minA = a
			}
			if a > maxA {
				maxA = a
			}
		}
	}
	return [2]uint8{minA, maxA}
}

// BuildTrackingReport compares captured pose frames against neutral and returns the report and pass flag.
func BuildTrackingReport(version, sender string, vmcPort, settleSamples int, frames map[string]*image.NRGBA, includeHead bool) (map[string]any, bool, error) {
	base, ok := frames["neutral"]
	if !ok {
		return nil, false, errors.New("missing neutral frame")
	}
	alpha := alphaChannel(base)
	var visibleBounds any
	if r, ok := maskBounds(alpha); ok {
		visibleBounds = []int{r.Min.X, r.Min.Y, r.Max.X, r.Max.Y}
	}
	ext := alphaExtrema(base)
	comparisons := make(map[string]DiffSummary, len(frames)-1)
	for name, frame := range frames {
		if name == "neutral" {
			continue
		}
		diff, err := SummarizeDifference(base, frame)
		if err != nil {
			return nil, false, err
		}
		comparisons[name] = diff
	}
	blink, okB := frames["blink"]
	blinkGazeFrame, okBG := frames["blink-gaze"]
	if !okB || !okBG {
		return nil, false, errors.New("missing blink or blink-gaze frame")
	}
	blinkGaze, err := SummarizeDifference(blink, blinkGazeFrame)
	if err != nil {
		return nil, false, err
	}
	result := map[string]any{
		"obs":               version,
		"spout_sender":      sender,
		"vmc_port":          vmcPort,
		"settle_samples":    settleSamples,
		"frame_size":        []int{base.Bounds().Dx(), base.Bounds().Dy()},
		"visible_bounds":    visibleBounds,
		"alpha_range":       []int{int(ext[0]), int(ext[1])},
		"poses":             comparisons,
		"gaze_while_closed": blinkGaze,
	}
	passed := ext[0] == 0 && ext[1] == 255 && comparisons["reset"].ChangedPixels == 0 && blinkGaze.ChangedPixels == 0
	for name, item := range comparisons {
		if name != "reset" && item.ChangedPixels <= 0 {
			passed = false
		}
	}
	if includeHead {
		hb, okHB := frames["head-blink"]
		hbg, okHBG := frames["head-blink-gaze"]
		if !okHB || !okHBG {
			return nil, false, errors.New("missing head-blink or head-blink-gaze frame")
		}
		closed, err := SummarizeDifference(hb, hbg)
		if err != nil {
			return nil, false, err
		}
		distinct := make(map[string]DiffSummary, 3)
		pairs := [][3]string{{"tilt", "left", "right"}, {"nod", "up", "down"}, {"turn", "left", "right"}}
		for _, p := range pairs {
			fa, okA := frames[p[0]+"-"+p[1]]
			fb, okB := frames[p[0]+"-"+p[2]]
			if !okA || !okB {
				return nil, false, fmt.Errorf("missing %s-%s or %s-%s frame", p[0], p[1], p[0], p[2])
			}
			d, err := SummarizeDifference(fa, fb)
			if err != nil {
				return nil, false, err
			}
			distinct[p[0]] = d
			if d.ChangedPixels <= 0 {
				passed = false
			}
		}
		result["head_gaze_while_closed"] = closed
		result["opposite_head_poses"] = distinct
		passed = passed && closed.ChangedPixels == 0
	}
	result["status"] = "pose_checks_failed"
	if passed {
		result["status"] = "passed"
	}
	return result, passed, nil
}

// CapturePose feeds VMC packets to port over loopback UDP, waits for settleSamples, and requests a PNG screenshot.
func CapturePose(obs OBSClient, source string, port int, values map[string]float64, angles *[3]float64, settleSamples int) ([]byte, error) {
	seen := make(map[string]struct{}, len(TrackingSignals)+len(values))
	keys := make([]string, 0, len(TrackingSignals)+len(values))
	for _, k := range TrackingSignals {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	for k := range values {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
	}
	packets := make([][]byte, 0, len(keys)+1)
	for _, k := range keys {
		packets = append(packets, VMCBlendshape(k, float32(values[k])))
	}
	if angles != nil {
		packets = append(packets, VMCHead(angles[0], angles[1], angles[2]))
	}
	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	stop := make(chan struct{})
	started := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; i < 360; i++ {
			for _, pkt := range packets {
				_, _ = conn.Write(pkt)
			}
			if i == settleSamples {
				select {
				case started <- struct{}{}:
				default:
				}
			}
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	}()
	defer func() {
		close(stop)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}()

	waitDur := time.Duration(math.Max(3, float64(settleSamples)/25+2) * float64(time.Second))
	select {
	case <-started:
	case <-time.After(waitDur):
		return nil, errors.New("Local VMC sender did not settle")
	}
	reply, err := obs.Request("GetSourceScreenshot", map[string]any{"sourceName": source, "imageFormat": "png"})
	if err != nil {
		return nil, err
	}
	imgData, _ := asString(reply["imageData"])
	parts := strings.SplitN(imgData, ",", 2)
	if len(parts) != 2 {
		return nil, errors.New("OBS screenshot response missing base64 data")
	}
	return base64.StdEncoding.DecodeString(parts[1])
}

// OBSWSClient implements OBSClient over a minimal stdlib RFC 6455 WebSocket connection.
type OBSWSClient struct {
	conn   net.Conn
	br     *bufio.Reader
	index  int
	maxLen int
}

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// DialOBSWebSocket connects to ws://host:port and performs OBS WebSocket v5 hello/identify handshake.
func DialOBSWebSocket(host string, port int, password string, timeout time.Duration, maxSize int) (*OBSWSClient, error) {
	if maxSize <= 0 {
		maxSize = 24 << 20
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return nil, err
	}
	var keyBytes [16]byte
	if _, err := rand.Read(keyBytes[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	wsKey := base64.StdEncoding.EncodeToString(keyBytes[:])
	req := fmt.Sprintf("GET / HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		addr, wsKey)
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write([]byte(req)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = conn.Close()
		return nil, fmt.Errorf("WebSocket upgrade failed: %s", resp.Status)
	}
	sum := sha1.Sum([]byte(wsKey + wsGUID))
	wantAccept := base64.StdEncoding.EncodeToString(sum[:])
	if resp.Header.Get("Sec-WebSocket-Accept") != wantAccept {
		_ = conn.Close()
		return nil, errors.New("invalid Sec-WebSocket-Accept header")
	}

	c := &OBSWSClient{conn: conn, br: br, maxLen: maxSize}
	helloRaw, err := c.recvText(8 * time.Second)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	var hello map[string]any
	if err := json.Unmarshal(helloRaw, &hello); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if op, _ := asStrictInt(hello["op"]); op != 0 {
		_ = conn.Close()
		return nil, errors.New("OBS did not send a hello")
	}
	payload := map[string]any{"rpcVersion": 1, "eventSubscriptions": 0}
	if d, ok := asMap(hello["d"]); ok {
		if auth, ok := asMap(d["authentication"]); ok {
			salt, _ := asString(auth["salt"])
			challenge, _ := asString(auth["challenge"])
			secret := OBSSHA64(password + salt)
			payload["authentication"] = OBSSHA64(secret + challenge)
		}
	}
	if err := c.sendJSON(map[string]any{"op": 1, "d": payload}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	identRaw, err := c.recvText(8 * time.Second)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	var ident map[string]any
	if err := json.Unmarshal(identRaw, &ident); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if op, _ := asStrictInt(ident["op"]); op != 2 {
		_ = conn.Close()
		return nil, errors.New("OBS rejected WebSocket identification")
	}
	return c, nil
}

// Close sends a close frame and closes the underlying connection.
func (c *OBSWSClient) Close() error {
	_ = c.writeFrame(0x8, nil)
	return c.conn.Close()
}

// Request sends an OBS WebSocket v5 request and returns its responseData map.
func (c *OBSWSClient) Request(name string, args map[string]any) (map[string]any, error) {
	c.index++
	reqID := strconv.Itoa(c.index)
	if args == nil {
		args = map[string]any{}
	}
	err := c.sendJSON(map[string]any{
		"op": 6,
		"d": map[string]any{
			"requestId":   reqID,
			"requestType": name,
			"requestData": args,
		},
	})
	if err != nil {
		return nil, err
	}
	raw, err := c.recvText(15 * time.Second)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	op, _ := asStrictInt(reply["op"])
	d, _ := asMap(reply["d"])
	gotID, _ := asString(d["requestId"])
	if op != 7 || gotID != reqID {
		return nil, errors.New("Unexpected OBS response")
	}
	status, _ := asMap(d["requestStatus"])
	if ok, _ := asBool(status["result"]); !ok {
		return nil, fmt.Errorf("%s: %v", name, status)
	}
	if respData, ok := asMap(d["responseData"]); ok {
		return respData, nil
	}
	return map[string]any{}, nil
}

func (c *OBSWSClient) sendJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.writeFrame(0x1, data)
}

func (c *OBSWSClient) writeFrame(opcode byte, payload []byte) error {
	var header []byte
	header = append(header, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		header = append(header, 0x80|byte(n))
	case n <= 65535:
		header = append(header, 0x80|126, byte(n>>8), byte(n))
	default:
		header = append(header, 0x80|127)
		var lenBuf [8]byte
		binary.BigEndian.PutUint64(lenBuf[:], uint64(n))
		header = append(header, lenBuf[:]...)
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	header = append(header, mask[:]...)
	masked := make([]byte, n)
	for i := range payload {
		masked[i] = payload[i] ^ mask[i%4]
	}
	buf := append(header, masked...)
	_, err := c.conn.Write(buf)
	return err
}

func (c *OBSWSClient) recvText(timeout time.Duration) ([]byte, error) {
	_ = c.conn.SetDeadline(time.Now().Add(timeout))
	var msg []byte
	for {
		var hdr [2]byte
		if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
			return nil, err
		}
		fin := hdr[0]&0x80 != 0
		opcode := hdr[0] & 0x0f
		masked := hdr[1]&0x80 != 0
		length := int64(hdr[1] & 0x7f)
		switch length {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return nil, err
			}
			length = int64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return nil, err
			}
			length = int64(binary.BigEndian.Uint64(ext[:]))
		}
		if length < 0 || int64(len(msg))+length > int64(c.maxLen) {
			return nil, errors.New("WebSocket message exceeds size limit")
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(c.br, mask[:]); err != nil {
				return nil, err
			}
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(c.br, payload); err != nil {
			return nil, err
		}
		if masked {
			for i := range payload {
				payload[i] ^= mask[i%4]
			}
		}
		switch opcode {
		case 0x9: // ping
			_ = c.writeFrame(0xA, payload)
			continue
		case 0xA: // pong
			continue
		case 0x8: // close
			return nil, io.EOF
		case 0x0, 0x1:
			msg = append(msg, payload...)
			if fin {
				return msg, nil
			}
		default:
			return nil, fmt.Errorf("unexpected WebSocket opcode %d", opcode)
		}
	}
}
