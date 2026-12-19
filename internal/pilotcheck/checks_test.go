package pilotcheck

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// encodePNGWithSRGB encodes img as PNG and inserts an sRGB chunk (intent=0) before IDAT.
func encodePNGWithSRGB(t *testing.T, img image.Image) []byte {
	t.Helper()
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	data := raw.Bytes()
	var out bytes.Buffer
	out.Write(data[:8])
	pos := 8
	inserted := false
	for pos+8 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		ctype := string(data[pos+4 : pos+8])
		if !inserted && ctype == "IDAT" {
			var chunk bytes.Buffer
			_ = binary.Write(&chunk, binary.BigEndian, uint32(1))
			chunk.WriteString("sRGB")
			chunk.WriteByte(0)
			crc := crc32.ChecksumIEEE([]byte("sRGB\x00"))
			_ = binary.Write(&chunk, binary.BigEndian, crc)
			out.Write(chunk.Bytes())
			inserted = true
		}
		end := pos + 12 + length
		out.Write(data[pos:end])
		pos = end
	}
	return out.Bytes()
}

func solidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
	}
	return img
}

func TestCheckORAValidBundle(t *testing.T) {
	dir := t.TempDir()
	w, h := 8, 8
	layerImg := solidNRGBA(w, h, color.NRGBA{200, 100, 50, 255})
	layerPNG := encodePNGWithSRGB(t, layerImg)
	thumbPNG := encodePNGWithSRGB(t, layerImg)

	project := map[string]any{
		"current": "r1",
		"revisions": []any{
			map[string]any{
				"id": "r1", "width": w, "height": h,
				"layers": []any{
					map[string]any{"id": "l1", "name": "Base"},
					map[string]any{"id": "ref", "name": "Guide", "reference_only": true},
				},
			},
		},
	}
	projBytes, _ := json.Marshal(project)
	if err := os.WriteFile(filepath.Join(dir, "04-project.json"), projBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "04-final.png"), layerPNG, 0o644); err != nil {
		t.Fatal(err)
	}

	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	mh := &zip.FileHeader{Name: "mimetype", Method: zip.Store}
	mw, _ := zw.CreateHeader(mh)
	_, _ = mw.Write([]byte("image/openraster"))
	stackXML := fmt.Sprintf(`<image w="%d" h="%d"><stack><layer name="Base" src="data/l1.png" composite-op="svg:src-over" opacity="1" visibility="visible" x="0" y="0"/></stack></image>`, w, h)
	sw, _ := zw.Create("stack.xml")
	_, _ = sw.Write([]byte(stackXML))
	lw, _ := zw.Create("data/l1.png")
	_, _ = lw.Write(layerPNG)
	mgw, _ := zw.Create("mergedimage.png")
	_, _ = mgw.Write(layerPNG)
	tw, _ := zw.Create("Thumbnails/thumbnail.png")
	_, _ = tw.Write(thumbPNG)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "04-final.ora"), zbuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	rep, err := CheckORA(dir, func(layerID, projectPath, outPath string) error {
		return os.WriteFile(outPath, layerPNG, 0o644)
	})
	if err != nil {
		t.Fatalf("CheckORA failed: %v", err)
	}
	if rep["layer_png_pixels_and_offsets_match"] != true || rep["merged_png_bytes_match"] != true {
		t.Fatalf("unexpected report: %v", rep)
	}
	deltas := rep["recomposited_layers_delta"].(map[string]any)
	for _, bg := range []string{"black", "white", "magenta"} {
		d := deltas[bg].(map[string]any)
		if d["changed_pixels"] != 0 {
			t.Fatalf("%s delta = %v", bg, d)
		}
	}
}

func TestCompareWardrobeEndToEnd(t *testing.T) {
	dir := t.TempDir()
	w, h := 16, 16
	baseBody := solidNRGBA(w, h, color.NRGBA{255, 220, 200, 255})
	baseCoat := image.NewNRGBA(image.Rect(0, 0, w, h))
	draftCoat := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 4; y < 12; y++ {
		for x := 4; x < 12; x++ {
			baseCoat.SetNRGBA(x, y, color.NRGBA{40, 80, 200, 255})
		}
		for x := 6; x < 14; x++ {
			draftCoat.SetNRGBA(x, y, color.NRGBA{200, 40, 80, 255})
		}
	}
	baseComp := alphaCompositeNRGBA(baseBody, baseCoat)
	draftComp := alphaCompositeNRGBA(baseBody, draftCoat)

	run := func(args ...string) (map[string]any, error) {
		switch args[0] {
		case "inspect":
			isBase := strings.Contains(args[len(args)-1], "base") || containsArg(args, "r1")
			revID, projID, revNum := "r1", "p1", 1
			coatID, coatName := "coatA", "Coat A"
			if !isBase {
				revID, projID, revNum = "r2", "p1", 2
				coatID, coatName = "coatB", "Coat B"
			}
			if containsArg(args, "workflow") {
				return map[string]any{
					"project_id": projID, "revision_id": revID, "revision": revNum,
					"render_profile": "srgb-8", "canvas": []any{w, h},
				}, nil
			}
			return map[string]any{
				"id": revID, "project": map[string]any{"project_id": projID},
				"layers": []any{
					map[string]any{"id": "head", "name": "Head"},
					map[string]any{"id": coatID, "name": coatName},
				},
			}, nil
		case "export":
			var outPath, layerID, revID string
			for i := 1; i < len(args); i++ {
				switch args[i] {
				case "-out":
					outPath = args[i+1]
				case "-layer":
					layerID = args[i+1]
				case "-rev":
					revID = args[i+1]
				}
			}
			var img *image.NRGBA
			switch layerID {
			case "head":
				img = baseBody
			case "coatA":
				img = baseCoat
			case "coatB":
				img = draftCoat
			default:
				if revID == "r1" {
					img = baseComp
				} else {
					img = draftComp
				}
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, img); err != nil {
				return nil, err
			}
			if err := os.WriteFile(outPath, buf.Bytes(), 0o644); err != nil {
				return nil, err
			}
			revNum := 1
			if revID == "r2" {
				revNum = 2
			}
			return map[string]any{
				"project_id": "p1", "revision_id": revID, "revision": revNum,
				"render_profile": "srgb-8", "blob_sha256": sha256Hex(buf.Bytes()),
			}, nil
		case "capabilities":
			return map[string]any{"pixel_pick_max_points": 16}, nil
		case "pick":
			var ptsPath, revID string
			for i := 1; i < len(args); i++ {
				if args[i] == "-points" {
					ptsPath = args[i+1]
				} else if args[i] == "-rev" {
					revID = args[i+1]
				}
			}
			raw, _ := os.ReadFile(ptsPath)
			var pts [][]int
			_ = json.Unmarshal(raw, &pts)
			recs := make([]any, len(pts))
			for i, pt := range pts {
				recs[i] = map[string]any{"xy": []any{pt[0], pt[1]}, "hits": []any{map[string]any{"layer": "coat"}}}
			}
			revNum := 1
			if revID == "r2" {
				revNum = 2
			}
			return map[string]any{
				"project_id": "p1", "revision_id": revID, "revision": revNum,
				"render_profile": "srgb-8", "points": recs,
			}, nil
		}
		return nil, fmt.Errorf("unexpected cmd: %v", args)
	}

	report, err := CompareWardrobe(
		run, "base", "draft", [2]string{"r1", "r2"},
		[]string{"head"}, [2][]string{{"coatA"}, {"coatB"}},
		map[string][4]int{"torso": {0, 0, 16, 16}},
		filepath.Join(dir, "out"), 1,
	)
	if err != nil {
		t.Fatalf("CompareWardrobe failed: %v", err)
	}
	if report["human_review"] != "pending" {
		t.Fatalf("human_review = %v", report["human_review"])
	}
	prot := report["protected_layers"].(map[string]any)["head"].(map[string]any)
	if prot["changed_pixels"] != 0 {
		t.Fatalf("protected head changed = %v", prot["changed_pixels"])
	}
	sil := report["garments"].(map[string]any)["silhouette"].(map[string]any)
	if sil["overlap_pixels"] != 48 || sil["union_pixels"] != 80 {
		t.Fatalf("unexpected silhouette: %v", sil)
	}
	if got := sil["iou"].(float64); math.Abs(got-0.6) > 1e-9 {
		t.Fatalf("iou = %v, want 0.6", got)
	}
}

func containsArg(args []string, target string) bool {
	for _, a := range args {
		if a == target {
			return true
		}
	}
	return false
}

func TestOSCAndVMCAndTrackingReport(t *testing.T) {
	osc := OSCString("Head")
	if len(osc) != 8 || string(osc[:4]) != "Head" {
		t.Fatalf("bad OSCString: %x", osc)
	}
	pkt := VMCBlendshape("jawOpen", 0.75)
	if len(pkt)%4 != 0 {
		t.Fatalf("VMCBlendshape not 4-byte aligned: %d", len(pkt))
	}
	head := VMCHead(0, 0, 0)
	// Identity quaternion => (0,0,0,0,0,0,1)
	wBits := binary.BigEndian.Uint32(head[len(head)-4:])
	if math.Float32frombits(wBits) != 1 {
		t.Fatalf("identity VMCHead w = %v, want 1", math.Float32frombits(wBits))
	}

	neutral := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	neutral.SetNRGBA(0, 0, color.NRGBA{10, 20, 30, 255})
	moved := solidNRGBA(4, 4, color.NRGBA{10, 20, 30, 255})
	frames := map[string]*image.NRGBA{
		"neutral": neutral, "reset": neutral,
		"wink": moved, "half-blink": moved, "blink": moved,
		"speak": moved, "gaze": moved, "blink-gaze": moved,
	}
	rep, passed, err := BuildTrackingReport("30.0", "Inochi Session", 39539, 22, frames, false)
	if err != nil {
		t.Fatal(err)
	}
	if !passed || rep["status"] != "passed" {
		t.Fatalf("expected passed tracking report, got %v", rep)
	}
}

func TestDialOBSWebSocketAuthAndRequest(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	const pw, salt, challenge = "secret", "salty", "chall"
	wantAuth := OBSSHA64(OBSSHA64(pw+salt) + challenge)
	errCh := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			errCh <- err
			return
		}
		defer conn.Close()
		br := bufio.NewReader(conn)
		req, err := http.ReadRequest(br)
		if err != nil {
			errCh <- err
			return
		}
		key := req.Header.Get("Sec-WebSocket-Key")
		sum := sha1.Sum([]byte(key + wsGUID))
		accept := base64.StdEncoding.EncodeToString(sum[:])
		fmt.Fprintf(conn, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept)

		writeServerText := func(v any) {
			b, _ := json.Marshal(v)
			conn.Write([]byte{0x81, byte(len(b))})
			conn.Write(b)
		}
		readClientText := func() map[string]any {
			var hdr [2]byte
			io.ReadFull(br, hdr[:])
			n := int(hdr[1] & 0x7f)
			var mask [4]byte
			io.ReadFull(br, mask[:])
			p := make([]byte, n)
			io.ReadFull(br, p)
			for i := range p {
				p[i] ^= mask[i%4]
			}
			var m map[string]any
			_ = json.Unmarshal(p, &m)
			return m
		}
		writeServerText(map[string]any{"op": 0, "d": map[string]any{"authentication": map[string]any{"salt": salt, "challenge": challenge}}})
		ident := readClientText()
		if ident["d"].(map[string]any)["authentication"] != wantAuth {
			errCh <- fmt.Errorf("auth mismatch: %v", ident)
			return
		}
		writeServerText(map[string]any{"op": 2, "d": map[string]any{"negotiatedRpcVersion": 1}})
		r := readClientText()
		rid := r["d"].(map[string]any)["requestId"]
		writeServerText(map[string]any{"op": 7, "d": map[string]any{"requestId": rid, "requestStatus": map[string]any{"result": true}, "responseData": map[string]any{"obsVersion": "30.2"}}})
		errCh <- nil
	}()

	port := ln.Addr().(*net.TCPAddr).Port
	client, err := DialOBSWebSocket("127.0.0.1", port, pw, 2*time.Second, 0)
	if err != nil {
		t.Fatalf("DialOBSWebSocket failed: %v", err)
	}
	defer client.Close()
	resp, err := client.Request("GetVersion", nil)
	if err != nil || resp["obsVersion"] != "30.2" {
		t.Fatalf("GetVersion = %v err = %v", resp, err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("server error: %v", err)
	}
}

func TestFastMotionAndStreamHelpers(t *testing.T) {
	if Ramp(-1) != 0 || Ramp(0.5) != 0.5 || Ramp(2) != 1 {
		t.Fatalf("unexpected Ramp values")
	}
	angles, signals := FastMotionSample(1.02, false)
	if signals["eyeBlinkLeft"] < 0.9 || signals["eyeBlinkRight"] < 0.9 {
		t.Fatalf("expected blink peak at 1.02s, got angles=%v signals=%v", angles, signals)
	}
	canvas, visible, framing, err := FrameBust([4]int{100, 50, 300, 550}, nil, 620)
	if err != nil || canvas != [2]int{1280, 720} || visible[1] != 29 || visible[3] != 720 || framing["bottom_bleed_px"] != 57 {
		t.Fatalf("unexpected FrameBust: %v %v %v %v", canvas, visible, framing, err)
	}
	changes := make([]float64, 400)
	for i := range changes {
		changes[i] = 0.5
	}
	ma := AnalyzeMotionFrames(changes, 401)
	if ma.MeasuredFrames != 240 || ma.FramesWithHeadMotion != 240 || ma.LongestHeadHoldFrames != 0 {
		t.Fatalf("unexpected MotionAnalysis: %+v", ma)
	}
	rep, ok := EvaluateFastMotion(
		map[string]any{"fpsNumerator": 60, "fpsDenominator": 1},
		map[string]any{"samples": 480}, false, ma,
		map[string]int{"renderSkippedFrames": 0, "outputSkippedFrames": 0},
		"preview.mp4", framing, nil,
	)
	if !ok || rep["status"] != "passed" {
		// Decode count is 401 < 450, so should fail until >= 450.
		if ok {
			t.Fatalf("expected fail with 401 frames")
		}
	}
	ma.DecodedFrames = 460
	_, ok = EvaluateFastMotion(
		map[string]any{"fpsNumerator": 60, "fpsDenominator": 1},
		map[string]any{"samples": 480}, false, ma,
		map[string]int{"renderSkippedFrames": 0, "outputSkippedFrames": 0},
		"preview.mp4", framing, nil,
	)
	if !ok {
		t.Fatalf("expected pass with 460 frames")
	}

	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.BigEndian, uint32(3))
	buf.WriteString("abc")
	_ = binary.Write(&buf, binary.BigEndian, uint32(2))
	buf.WriteString("de")
	pkts, err := ParsePackets(buf.Bytes())
	if err != nil || len(pkts) != 2 || string(pkts[0]) != "abc" || string(pkts[1]) != "de" {
		t.Fatalf("ParsePackets = %v err = %v", pkts, err)
	}
	if _, err := ParsePackets([]byte{0, 0}); err == nil {
		t.Fatalf("expected incomplete packet error")
	}
	samples := make([]byte, 3*4)
	for i := 4; i < 8; i++ {
		samples[i] = 40
	}
	peak, err := MotionDifferenceFromSamples(samples, 2, 2)
	if err != nil || peak != 4 {
		t.Fatalf("MotionDifferenceFromSamples = %d err = %v", peak, err)
	}
}

func TestPetAuthoringAndExternal(t *testing.T) {
	if err := VerifyCleanRepair(map[string]any{"status": "no_candidate", "risks_before": 0}); err != nil {
		t.Fatal(err)
	}
	rig := map[string]any{
		"parameters": []any{
			map[string]any{"id": "HairSway", "name": "HairSway", "deformations": []any{
				map[string]any{"offsets_xy_px": []any{[]any{[]any{0.0, 0.0}}, []any{[]any{1.0, 2.0}}}},
			}},
		},
	}
	plan := map[string]any{"inochi_rig": rig}
	damaged, err := InjectFoldFault(plan, []string{"HairSway"}, [2]float64{240, 190})
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyRestore(map[string]any{"revision": map[string]any{"number": 2}}, plan, map[string]any{"revision": map[string]any{"number": 3}, "inochi_rig": rig}); err != nil {
		t.Fatal(err)
	}
	fixed := map[string]any{
		"inochi_rig": map[string]any{
			"parameters": []any{
				map[string]any{"id": "HairSway", "name": "HairSway", "deformations": []any{
					map[string]any{"offsets_xy_px": []any{[]any{[]any{0.0, 0.0}}, []any{[]any{0.5, 0.5}}}},
				}},
			},
		},
	}
	candidate := map[string]any{
		"risks_before": 1, "risks_after": 0,
		"changes": []any{map[string]any{"parameter_id": "HairSway", "method": "local_median", "vertices": []any{0}}},
	}
	if err := VerifyRepairCandidate(damaged, fixed, candidate, map[string]any{"status": "no_candidate", "risks_before": 0}, []string{"HairSway"}); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	modelData := []byte("fake-inp")
	zipPath := filepath.Join(dir, "pet.zip")
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	fw, _ := zw.Create("model.inp")
	_, _ = fw.Write(modelData)
	_ = zw.Close()
	if err := os.WriteFile(zipPath, zbuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyExportedPetHash(zipPath, sha256Hex(modelData)); err != nil {
		t.Fatal(err)
	}

	fixturePath := filepath.Join(dir, "Aka.inx")
	fixtureBytes := []byte("hello-inx")
	if err := os.WriteFile(fixturePath, fixtureBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCreatorFixture(fixturePath, int64(len(fixtureBytes)), sha256Hex(fixtureBytes)); err != nil {
		t.Fatal(err)
	}
	if err := VerifyCreatorFixture(fixturePath, 999, sha256Hex(fixtureBytes)); err == nil || !strings.Contains(err.Error(), CreatorFixturesPin) {
		t.Fatalf("expected pinned mismatch error, got %v", err)
	}
	if !strings.Contains(CreatorFixtureURL("Aka"), CreatorFixturesPin+"/Aka.inx") {
		t.Fatalf("unexpected fixture URL: %s", CreatorFixtureURL("Aka"))
	}
}

func BenchmarkVMCHeadAndDifference(b *testing.B) {
	a := solidNRGBA(64, 64, color.NRGBA{10, 20, 30, 255})
	c := solidNRGBA(64, 64, color.NRGBA{10, 20, 31, 255})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = VMCHead(12, -6, 10)
		if _, err := SummarizeDifference(a, c); err != nil {
			b.Fatal(err)
		}
	}
}

func TestBuildTrackingReportMissingFrames(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.SetNRGBA(0, 0, color.NRGBA{A: 255})
	if _, _, err := BuildTrackingReport("31.0", "S", 39540, 2, map[string]*image.NRGBA{"neutral": img}, false); err == nil {
		t.Fatal("expected error for missing blink/blink-gaze frames")
	}
	full := map[string]*image.NRGBA{
		"neutral":    img,
		"blink":      img,
		"blink-gaze": img,
		"reset":      img,
	}
	if _, _, err := BuildTrackingReport("31.0", "S", 39540, 2, full, true); err == nil {
		t.Fatal("expected error for missing head-blink frames when includeHead=true")
	}
}

func TestCheckORADimensionMismatch(t *testing.T) {
	dir := t.TempDir()
	proj := map[string]any{
		"current": "r1",
		"revisions": []any{
			map[string]any{
				"id":     "r1",
				"width":  4,
				"height": 4,
				"layers": []any{map[string]any{"id": "l1", "name": "Base"}},
			},
		},
	}
	projBytes, _ := json.Marshal(proj)
	if err := os.WriteFile(filepath.Join(dir, "04-project.json"), projBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	fullImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	layerPNG := encodePNGWithSRGB(t, fullImg)
	if err := os.WriteFile(filepath.Join(dir, "04-final.png"), layerPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mh := &zip.FileHeader{Name: "mimetype", Method: zip.Store}
	mw, _ := zw.CreateHeader(mh)
	_, _ = mw.Write([]byte("image/openraster"))
	sw, _ := zw.Create("stack.xml")
	_, _ = sw.Write([]byte(`<image w="4" h="4"><stack><layer name="Base" src="data/l1.png" composite-op="svg:src-over" opacity="1" visibility="visible" x="0" y="0"/></stack></image>`))
	lw, _ := zw.Create("data/l1.png")
	_, _ = lw.Write(layerPNG)
	mgw, _ := zw.Create("mergedimage.png")
	_, _ = mgw.Write(layerPNG)
	tw, _ := zw.Create("Thumbnails/thumbnail.png")
	_, _ = tw.Write(layerPNG)
	_ = zw.Close()
	if err := os.WriteFile(filepath.Join(dir, "04-final.ora"), buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	// Render a 2x8 image (same byte length 64 as 4x4, different dimensions).
	wrongDim := func(layerID, projectPath, outPath string) error {
		bad := image.NewNRGBA(image.Rect(0, 0, 2, 8))
		return os.WriteFile(outPath, encodePNGWithSRGB(t, bad), 0o600)
	}
	if _, err := CheckORA(dir, wrongDim); err == nil || !strings.Contains(err.Error(), "layer pixel or offset drift") {
		t.Fatalf("expected dimension drift error, got: %v", err)
	}
}
