package pixeltool

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
)

const (
	// AnimationFormat identifies a dezirobroso-pixel-animation-v1 timeline JSON document.
	AnimationFormat = "dezirobroso-pixel-animation-v1"

	maxPoses        = 256
	maxFrames       = 512
	maxDurationMS   = 65535
	maxNameUTF8     = 255
	sheetMaxColumns = 8
)

// Frame holds per-layer cels (nil denotes an empty/blank layer) and frame duration in ms.
type Frame struct {
	Cels       []*image.NRGBA
	DurationMS int
}

// Tag marks a contiguous inclusive range of frames [Start, End] as a named action.
type Tag struct {
	Name  string `json:"name"`
	Start int    `json:"from"`
	End   int    `json:"to"`
	Loop  bool   `json:"loop"`
}

// Animation holds a validated layered pixel animation.
type Animation struct {
	Size   image.Point
	Layers []string
	Frames []Frame
	Tags   []Tag
}

// ActionFrame references a named pose and duration in milliseconds.
type ActionFrame struct {
	Pose       string `json:"pose"`
	DurationMS int    `json:"duration_ms"`
}

// Action defines a named sequence of ActionFrames. Loop defaults to true when nil.
type Action struct {
	Name   string        `json:"name"`
	Loop   *bool         `json:"loop,omitempty"`
	Frames []ActionFrame `json:"frames"`
}

// ContactRule requires part to touch joint and remain visible by at least MinVisible pixels.
type ContactRule struct {
	Part       string `json:"part"`
	Joint      string `json:"joint"`
	MinVisible int    `json:"min_visible"`
}

// TimelineDocument represents a timeline.json file in AnimationFormat.
type TimelineDocument struct {
	Format   string                       `json:"format"`
	Size     []int                        `json:"size"`
	Layers   []string                     `json:"layers"`
	Poses    map[string]map[string]string `json:"poses"`
	Actions  []Action                     `json:"actions"`
	Contacts []ContactRule                `json:"contacts,omitempty"`
}

// TimelineSummary is returned by AssembleProjectTimeline.
type TimelineSummary struct {
	Timeline        string   `json:"timeline"`
	SourceRevisions string   `json:"source_revisions"`
	Size            [2]int   `json:"size"`
	Layers          []string `json:"layers"`
	Poses           int      `json:"poses"`
	Frames          int      `json:"frames"`
	UniqueCels      int      `json:"unique_cels"`
	Actions         []Tag    `json:"actions"`
}

// ExportSummary is returned by ExportAnimation.
type ExportSummary struct {
	File     string   `json:"file,omitempty"`
	Image    string   `json:"image,omitempty"`
	Metadata string   `json:"metadata,omitempty"`
	Size     [2]int   `json:"size"`
	Frames   int      `json:"frames"`
	Layers   []string `json:"layers"`
	Actions  []Tag    `json:"actions"`
}

type spriteRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

type spriteSize struct {
	W int `json:"w"`
	H int `json:"h"`
}

type spriteFrameEntry struct {
	Filename         string     `json:"filename"`
	Frame            spriteRect `json:"frame"`
	Rotated          bool       `json:"rotated"`
	Trimmed          bool       `json:"trimmed"`
	SpriteSourceSize spriteRect `json:"spriteSourceSize"`
	SourceSize       spriteSize `json:"sourceSize"`
	Duration         int        `json:"duration"`
}

type spriteFrameTag struct {
	Name      string `json:"name"`
	From      int    `json:"from"`
	To        int    `json:"to"`
	Direction string `json:"direction"`
	Loop      bool   `json:"loop"`
}

type spriteMeta struct {
	App       string           `json:"app"`
	Image     string           `json:"image"`
	Format    string           `json:"format"`
	Size      spriteSize       `json:"size"`
	Scale     string           `json:"scale"`
	FrameTags []spriteFrameTag `json:"frameTags"`
}

type spriteSheetDoc struct {
	Frames []spriteFrameEntry `json:"frames"`
	Meta   spriteMeta         `json:"meta"`
}

func validName(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= maxNameUTF8
}

func timelineFrames(poseNames map[string]struct{}, actions []Action) ([]ActionFrame, []Tag, error) {
	if len(poseNames) < 1 || len(poseNames) > maxPoses {
		return nil, nil, errors.New("Supply between one and 256 named poses")
	}
	if len(actions) == 0 {
		return nil, nil, errors.New("Supply at least one named action")
	}
	var frames []ActionFrame
	tags := make([]Tag, 0, len(actions))
	usedTags := make(map[string]struct{}, len(actions))
	for _, action := range actions {
		loop := true
		if action.Loop != nil {
			loop = *action.Loop
		}
		if _, dup := usedTags[action.Name]; !validName(action.Name) || dup || len(action.Frames) == 0 {
			return nil, nil, errors.New("Each action needs a unique name, a loop flag and at least one frame")
		}
		if len(frames)+len(action.Frames) > maxFrames {
			return nil, nil, errors.New("Export up to 512 frames per animation")
		}
		start := len(frames)
		for _, step := range action.Frames {
			if _, ok := poseNames[step.Pose]; !ok || step.DurationMS < 1 || step.DurationMS > maxDurationMS {
				return nil, nil, errors.New("Use an existing pose and a duration from 1 to 65535 milliseconds")
			}
			frames = append(frames, step)
		}
		tags = append(tags, Tag{Name: action.Name, Start: start, End: len(frames) - 1, Loop: loop})
		usedTags[action.Name] = struct{}{}
	}
	return frames, tags, nil
}

func readCel(folder, relative string, size image.Point) (*image.NRGBA, error) {
	if relative == "" || filepath.IsAbs(relative) {
		return nil, errors.New("Each cel needs a PNG path relative to the timeline")
	}
	absFolder, err := filepath.Abs(folder)
	if err != nil {
		return nil, err
	}
	resolvedFolder := absFolder
	if rf, err := filepath.EvalSymlinks(absFolder); err == nil {
		resolvedFolder = rf
	}
	target := filepath.Clean(filepath.Join(absFolder, filepath.FromSlash(relative)))
	resolvedTarget := target
	if rt, err := filepath.EvalSymlinks(target); err == nil {
		resolvedTarget = rt
	}
	relCheck, err := filepath.Rel(resolvedFolder, resolvedTarget)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return nil, errors.New("Cel paths must stay in the timeline folder")
	}
	data, err := os.ReadFile(resolvedTarget)
	if err != nil {
		return nil, err
	}
	if !isSinglePNG(data) {
		return nil, fmt.Errorf("%s must be one PNG matching the pixel canvas", relative)
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil || src.Bounds().Size() != size {
		return nil, fmt.Errorf("%s must be one PNG matching the pixel canvas", relative)
	}
	cel := image.NewNRGBA(image.Rect(0, 0, size.X, size.Y))
	draw.Draw(cel, cel.Bounds(), src, src.Bounds().Min, draw.Src)
	for i := 3; i < len(cel.Pix); i += 4 {
		if a := cel.Pix[i]; a != 0 && a != 255 {
			return nil, fmt.Errorf("%s contains partially transparent cells", relative)
		}
	}
	return cel, nil
}

func checkContacts(rules []ContactRule, layers []string, cels []*image.NRGBA, pose string) error {
	if len(rules) == 0 {
		return nil
	}
	indices := make(map[string]int, len(layers))
	for i, name := range layers {
		indices[name] = i
	}
	for _, rule := range rules {
		partIdx, okPart := indices[rule.Part]
		jointIdx, okJoint := indices[rule.Joint]
		if !okPart || !okJoint || rule.Part == rule.Joint || rule.MinVisible < 1 {
			return errors.New("Contact needs two distinct layers and a positive min_visible")
		}
		a, b := cels[partIdx], cels[jointIdx]
		if a == nil || b == nil {
			return fmt.Errorf("%s: %s disconnected from %s", pose, rule.Part, rule.Joint)
		}
		connected := false
		for i := 3; i < len(a.Pix); i += 4 {
			if a.Pix[i] != 0 && b.Pix[i] != 0 {
				connected = true
				break
			}
		}
		if !connected {
			return fmt.Errorf("%s: %s disconnected from %s", pose, rule.Part, rule.Joint)
		}
		visible := 0
		for i := 3; i < len(a.Pix); i += 4 {
			if a.Pix[i] != 255 {
				continue
			}
			occluded := false
			for _, above := range cels[partIdx+1:] {
				if above != nil && above.Pix[i] > 0 {
					occluded = true
					break
				}
			}
			if !occluded {
				visible++
			}
		}
		if visible < rule.MinVisible {
			return fmt.Errorf("%s: %s needs at least %d visible pixels", pose, rule.Part, rule.MinVisible)
		}
	}
	return nil
}

// ReadAnimation loads and validates a dezirobroso-pixel-animation-v1 timeline JSON file.
func ReadAnimation(path string) (*Animation, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	// Strip UTF-8 BOM matching Python's encoding="utf-8-sig".
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	var doc TimelineDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Format != AnimationFormat {
		return nil, fmt.Errorf("Expected a %s timeline", AnimationFormat)
	}
	if len(doc.Size) != 2 {
		return nil, errors.New("Set the pixel canvas width and height")
	}
	if err := ValidateSize(doc.Size[0], doc.Size[1], 1); err != nil {
		return nil, err
	}
	if len(doc.Layers) < 1 || len(doc.Layers) > maxLayers {
		return nil, errors.New("Supply one to sixteen distinct layer names in back-to-front order")
	}
	layerSet := make(map[string]struct{}, len(doc.Layers))
	for _, name := range doc.Layers {
		if !validName(name) {
			return nil, errors.New("Supply one to sixteen distinct layer names in back-to-front order")
		}
		if _, dup := layerSet[name]; dup {
			return nil, errors.New("Supply one to sixteen distinct layer names in back-to-front order")
		}
		layerSet[name] = struct{}{}
	}
	poseSet := make(map[string]struct{}, len(doc.Poses))
	for name := range doc.Poses {
		poseSet[name] = struct{}{}
	}
	steps, tags, err := timelineFrames(poseSet, doc.Actions)
	if err != nil {
		return nil, err
	}
	folder, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	dimensions := image.Pt(doc.Size[0], doc.Size[1])
	cache := make(map[string][]*image.NRGBA, len(doc.Poses))
	getPose := func(name string) ([]*image.NRGBA, error) {
		if cels, ok := cache[name]; ok {
			return cels, nil
		}
		sources := doc.Poses[name]
		if sources == nil {
			return nil, fmt.Errorf("Pose %s must reference named layers", name)
		}
		for layerName := range sources {
			if _, ok := layerSet[layerName]; !ok {
				return nil, fmt.Errorf("Pose %s must reference named layers", name)
			}
		}
		cels := make([]*image.NRGBA, len(doc.Layers))
		for i, layerName := range doc.Layers {
			rel, ok := sources[layerName]
			if !ok {
				continue
			}
			cel, err := readCel(folder, rel, dimensions)
			if err != nil {
				return nil, err
			}
			cels[i] = cel
		}
		if err := checkContacts(doc.Contacts, doc.Layers, cels, name); err != nil {
			return nil, err
		}
		cache[name] = cels
		return cels, nil
	}
	frames := make([]Frame, 0, len(steps))
	for _, step := range steps {
		cels, err := getPose(step.Pose)
		if err != nil {
			return nil, err
		}
		frames = append(frames, Frame{Cels: cels, DurationMS: step.DurationMS})
	}
	return &Animation{
		Size:   dimensions,
		Layers: doc.Layers,
		Frames: frames,
		Tags:   tags,
	}, nil
}

func pixelLayerImage(layer PixelLayer, size image.Point) (*image.NRGBA, error) {
	cel := image.NewNRGBA(image.Rect(0, 0, size.X, size.Y))
	for y, row := range layer.Cells {
		off := y * cel.Stride
		for x, hexColor := range row {
			if hexColor == "" {
				continue
			}
			c, err := ParseHexRGB(hexColor)
			if err != nil {
				return nil, err
			}
			i := off + x*4
			cel.Pix[i] = c.R
			cel.Pix[i+1] = c.G
			cel.Pix[i+2] = c.B
			cel.Pix[i+3] = 255
		}
	}
	return cel, nil
}

// AnimationFromPlan converts a saved pixel plan into a single-frame Animation.
func AnimationFromPlan(plan PlanDocument) (*Animation, error) {
	_, layers, err := ReadPixelLayers(plan, nil)
	if err != nil {
		return nil, err
	}
	size := image.Pt(len(layers[0].Cells[0]), len(layers[0].Cells))
	cels := make([]*image.NRGBA, len(layers))
	names := make([]string, len(layers))
	for i, layer := range layers {
		cel, err := pixelLayerImage(layer, size)
		if err != nil {
			return nil, err
		}
		cels[i] = cel
		names[i] = layer.Name
	}
	return &Animation{
		Size:   size,
		Layers: names,
		Frames: []Frame{{Cels: cels, DurationMS: 100}},
		Tags:   nil,
	}, nil
}

func nrgbaBBox(img *image.NRGBA) (image.Rectangle, bool) {
	if img == nil {
		return image.Rectangle{}, false
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		off := y * img.Stride
		for x := 0; x < w; x++ {
			if img.Pix[off+x*4+3] != 0 {
				if x < minX {
					minX = x
				}
				if x+1 > maxX {
					maxX = x + 1
				}
				if y < minY {
					minY = y
				}
				if y+1 > maxY {
					maxY = y + 1
				}
			}
		}
	}
	if maxX <= minX || maxY <= minY {
		return image.Rectangle{}, false
	}
	return image.Rect(minX, minY, maxX, maxY), true
}

func nrgbaTightBytes(img *image.NRGBA) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if img.Stride == w*4 {
		return img.Pix[:w*h*4]
	}
	out := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		copy(out[y*w*4:(y+1)*w*4], img.Pix[y*img.Stride:y*img.Stride+w*4])
	}
	return out
}

func writePNGFile(path string, img image.Image) error {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// AssembleProjectTimeline deduplicates per-layer cels by SHA-256 of raw RGBA8 bytes,
// writes timeline.json and source-revisions.json into directory/animation atomically.
func AssembleProjectTimeline(
	directory string,
	poses map[string]string,
	actions []Action,
	readPose func(source string) (PlanDocument, any, error),
) (TimelineSummary, error) {
	poseSet := make(map[string]struct{}, len(poses))
	for name := range poses {
		if !validName(name) {
			return TimelineSummary{}, errors.New("Each pose needs a valid name")
		}
		poseSet[name] = struct{}{}
	}
	frames, tags, err := timelineFrames(poseSet, actions)
	if err != nil {
		return TimelineSummary{}, err
	}
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return TimelineSummary{}, err
	}
	tempDir, err := os.MkdirTemp(directory, "pixel-anim-*")
	if err != nil {
		return TimelineSummary{}, err
	}
	defer os.RemoveAll(tempDir)

	staged := filepath.Join(tempDir, "animation")
	if err := os.MkdirAll(filepath.Join(staged, "cels"), 0o755); err != nil {
		return TimelineSummary{}, err
	}

	var canonSize image.Point
	var canonLayers []string
	hasCanon := false
	cels := make(map[string]string)
	receipts := make(map[string]any, len(poses))
	poseFiles := make(map[string]map[string]string, len(poses))

	for name, source := range poses {
		plan, identity, err := readPose(source)
		if err != nil {
			return TimelineSummary{}, err
		}
		anim, err := AnimationFromPlan(plan)
		if err != nil {
			return TimelineSummary{}, err
		}
		if !hasCanon {
			for _, layerName := range anim.Layers {
				if !validName(layerName) {
					return TimelineSummary{}, errors.New("Pixel-animation layer names must be nonblank and at most 255 UTF-8 bytes")
				}
			}
			canonSize = anim.Size
			canonLayers = anim.Layers
			hasCanon = true
		} else if anim.Size != canonSize || !sameStrings(anim.Layers, canonLayers) {
			return TimelineSummary{}, fmt.Errorf("Pose '%s' needs the same native grid and drawing layers in the same order", name)
		}
		receipts[name] = identity
		paths := make(map[string]string)
		for i, layerName := range anim.Layers {
			cel := anim.Frames[0].Cels[i]
			if _, ok := nrgbaBBox(cel); !ok {
				continue
			}
			sum := sha256.Sum256(nrgbaTightBytes(cel))
			digest := hex.EncodeToString(sum[:])
			rel, exists := cels[digest]
			if !exists {
				rel = fmt.Sprintf("cels/%s.png", digest)
				if err := writePNGFile(filepath.Join(staged, filepath.FromSlash(rel)), cel); err != nil {
					return TimelineSummary{}, err
				}
				cels[digest] = rel
			}
			paths[layerName] = rel
		}
		poseFiles[name] = paths
	}

	timeline := TimelineDocument{
		Format:  AnimationFormat,
		Size:    []int{canonSize.X, canonSize.Y},
		Layers:  canonLayers,
		Poses:   poseFiles,
		Actions: actions,
	}
	for filename, payload := range map[string]any{
		"timeline.json":         timeline,
		"source-revisions.json": receipts,
	} {
		data, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return TimelineSummary{}, err
		}
		data = append(data, '\n')
		if err := os.WriteFile(filepath.Join(staged, filename), data, 0o644); err != nil {
			return TimelineSummary{}, err
		}
	}
	published := filepath.Join(directory, "animation")
	if err := os.Rename(staged, published); err != nil {
		return TimelineSummary{}, err
	}
	return TimelineSummary{
		Timeline:        filepath.Join(published, "timeline.json"),
		SourceRevisions: filepath.Join(published, "source-revisions.json"),
		Size:            [2]int{canonSize.X, canonSize.Y},
		Layers:          canonLayers,
		Poses:           len(poseFiles),
		Frames:          len(frames),
		UniqueCels:      len(cels),
		Actions:         tags,
	}, nil
}

func aseString(value string) []byte {
	out := make([]byte, 2+len(value))
	binary.LittleEndian.PutUint16(out[0:2], uint16(len(value)))
	copy(out[2:], value)
	return out
}

func aseChunk(kind uint16, payload []byte) []byte {
	out := make([]byte, 6+len(payload))
	binary.LittleEndian.PutUint32(out[0:4], uint32(len(payload)+6))
	binary.LittleEndian.PutUint16(out[4:6], kind)
	copy(out[6:], payload)
	return out
}

func aseCelChunk(layerIndex int, cel *image.NRGBA) ([]byte, error) {
	box, ok := nrgbaBBox(cel)
	if !ok {
		return nil, nil
	}
	cw, ch := box.Dx(), box.Dy()
	raw := make([]byte, cw*ch*4)
	for y := 0; y < ch; y++ {
		srcOff := (box.Min.Y+y)*cel.Stride + box.Min.X*4
		copy(raw[y*cw*4:(y+1)*cw*4], cel.Pix[srcOff:srcOff+cw*4])
	}
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	// struct.pack("<HhhBH7xHH", index, x, y, 255, 2, w, h) -> 20 bytes
	header := make([]byte, 20)
	binary.LittleEndian.PutUint16(header[0:2], uint16(layerIndex))
	binary.LittleEndian.PutUint16(header[2:4], uint16(int16(box.Min.X)))
	binary.LittleEndian.PutUint16(header[4:6], uint16(int16(box.Min.Y)))
	header[6] = 255
	binary.LittleEndian.PutUint16(header[7:9], 2)
	binary.LittleEndian.PutUint16(header[16:18], uint16(cw))
	binary.LittleEndian.PutUint16(header[18:20], uint16(ch))
	payload := append(header, compressed.Bytes()...)
	return aseChunk(0x2005, payload), nil
}

// AsepriteBytes encodes an Animation into native Aseprite (.aseprite) binary bytes.
func AsepriteBytes(anim *Animation) ([]byte, error) {
	var initChunks [][]byte
	for _, name := range anim.Layers {
		// struct.pack("<6HB3x", 3, 0, 0, 0, 0, 0, 255) -> 16 bytes
		var h [16]byte
		binary.LittleEndian.PutUint16(h[0:2], 3)
		h[12] = 255
		payload := append(h[:], aseString(name)...)
		initChunks = append(initChunks, aseChunk(0x2004, payload))
	}
	if len(anim.Tags) > 0 {
		// struct.pack("<H8x", len(tags)) -> 10 bytes
		payload := make([]byte, 10)
		binary.LittleEndian.PutUint16(payload[0:2], uint16(len(anim.Tags)))
		for _, tag := range anim.Tags {
			// struct.pack("<HHBH10x", start, end, 0, repeat) -> 17 bytes
			var th [17]byte
			binary.LittleEndian.PutUint16(th[0:2], uint16(tag.Start))
			binary.LittleEndian.PutUint16(th[2:4], uint16(tag.End))
			th[4] = 0
			if !tag.Loop {
				binary.LittleEndian.PutUint16(th[5:7], 1)
			}
			payload = append(payload, th[:]...)
			payload = append(payload, aseString(tag.Name)...)
		}
		initChunks = append(initChunks, aseChunk(0x2018, payload))
	}

	var body bytes.Buffer
	for i, frame := range anim.Frames {
		var chunks [][]byte
		if i == 0 {
			chunks = append(chunks, initChunks...)
		}
		for j, cel := range frame.Cels {
			if cel == nil {
				continue
			}
			c, err := aseCelChunk(j, cel)
			if err != nil {
				return nil, err
			}
			if len(c) > 0 {
				chunks = append(chunks, c)
			}
		}
		bodyLen := 0
		for _, c := range chunks {
			bodyLen += len(c)
		}
		// struct.pack("<IHHH2xI", bodyLen+16, 0xF1FA, len(chunks), duration_ms, 0) -> 16 bytes
		var fh [16]byte
		binary.LittleEndian.PutUint32(fh[0:4], uint32(bodyLen+16))
		binary.LittleEndian.PutUint16(fh[4:6], 0xF1FA)
		binary.LittleEndian.PutUint16(fh[6:8], uint16(len(chunks)))
		binary.LittleEndian.PutUint16(fh[8:10], uint16(frame.DurationMS))
		body.Write(fh[:])
		for _, c := range chunks {
			body.Write(c)
		}
	}

	// struct.pack("<I5HIH14xBB92x", ...) -> 128 bytes
	var hdr [128]byte
	binary.LittleEndian.PutUint32(hdr[0:4], uint32(body.Len()+128))
	binary.LittleEndian.PutUint16(hdr[4:6], 0xA5E0)
	binary.LittleEndian.PutUint16(hdr[6:8], uint16(len(anim.Frames)))
	binary.LittleEndian.PutUint16(hdr[8:10], uint16(anim.Size.X))
	binary.LittleEndian.PutUint16(hdr[10:12], uint16(anim.Size.Y))
	binary.LittleEndian.PutUint16(hdr[12:14], 32)
	binary.LittleEndian.PutUint32(hdr[14:18], 1)
	if len(anim.Frames) > 0 {
		binary.LittleEndian.PutUint16(hdr[18:20], uint16(anim.Frames[0].DurationMS))
	}
	hdr[34] = 1
	hdr[35] = 1

	out := make([]byte, 0, 128+body.Len())
	out = append(out, hdr[:]...)
	out = append(out, body.Bytes()...)
	return out, nil
}

func composeFrame(frame Frame, size image.Point) *image.NRGBA {
	canvas := image.NewNRGBA(image.Rect(0, 0, size.X, size.Y))
	for _, cel := range frame.Cels {
		if cel == nil {
			continue
		}
		for y := 0; y < size.Y; y++ {
			so := y * cel.Stride
			do := y * canvas.Stride
			for x := 0; x < size.X; x++ {
				si := so + x*4
				di := do + x*4
				sa := uint32(cel.Pix[si+3])
				if sa == 0 {
					continue
				}
				if sa == 255 {
					copy(canvas.Pix[di:di+4], cel.Pix[si:si+4])
					continue
				}
				da := uint32(canvas.Pix[di+3])
				outA := sa + (da*(255-sa)+127)/255
				if outA == 0 {
					continue
				}
				inv := 255 - sa
				for c := 0; c < 3; c++ {
					num := uint32(cel.Pix[si+c])*sa + (uint32(canvas.Pix[di+c])*da*inv+127)/255
					canvas.Pix[di+c] = byte((num + outA/2) / outA)
				}
				canvas.Pix[di+3] = byte(outA)
			}
		}
	}
	return canvas
}

// ExportAnimation writes an Animation as either "aseprite" (sprite.aseprite) or
// "spritesheet" (sprite.png + sprite.json) inside directory.
func ExportAnimation(anim *Animation, directory, format string) (ExportSummary, error) {
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return ExportSummary{}, err
	}
	summary := ExportSummary{
		Size:    [2]int{anim.Size.X, anim.Size.Y},
		Frames:  len(anim.Frames),
		Layers:  anim.Layers,
		Actions: anim.Tags,
	}
	switch format {
	case "aseprite":
		data, err := AsepriteBytes(anim)
		if err != nil {
			return ExportSummary{}, err
		}
		file := filepath.Join(directory, "sprite.aseprite")
		if err := os.WriteFile(file, data, 0o644); err != nil {
			return ExportSummary{}, err
		}
		summary.File = file
	case "spritesheet":
		imgPath, metaPath, err := writeSpriteSheet(anim, directory)
		if err != nil {
			return ExportSummary{}, err
		}
		summary.Image = imgPath
		summary.Metadata = metaPath
	default:
		return ExportSummary{}, errors.New("Choose aseprite or spritesheet")
	}
	return summary, nil
}

func writeSpriteSheet(anim *Animation, directory string) (string, string, error) {
	w, h := anim.Size.X, anim.Size.Y
	cols := len(anim.Frames)
	if cols > sheetMaxColumns {
		cols = sheetMaxColumns
	}
	rows := (len(anim.Frames) + cols - 1) / cols
	sheet := image.NewNRGBA(image.Rect(0, 0, w*cols, h*rows))
	sz := spriteSize{W: w, H: h}
	frames := make([]spriteFrameEntry, len(anim.Frames))
	for i, frame := range anim.Frames {
		x, y := (i%cols)*w, (i/cols)*h
		comp := composeFrame(frame, anim.Size)
		draw.Draw(sheet, image.Rect(x, y, x+w, y+h), comp, image.Point{}, draw.Src)
		frames[i] = spriteFrameEntry{
			Filename:         fmt.Sprintf("frame-%03d", i),
			Frame:            spriteRect{X: x, Y: y, W: w, H: h},
			Rotated:          false,
			Trimmed:          false,
			SpriteSourceSize: spriteRect{X: 0, Y: 0, W: w, H: h},
			SourceSize:       sz,
			Duration:         frame.DurationMS,
		}
	}
	pngPath := filepath.Join(directory, "sprite.png")
	metaPath := filepath.Join(directory, "sprite.json")
	if err := writePNGFile(pngPath, sheet); err != nil {
		return "", "", err
	}
	tags := make([]spriteFrameTag, len(anim.Tags))
	for i, tag := range anim.Tags {
		tags[i] = spriteFrameTag{
			Name:      tag.Name,
			From:      tag.Start,
			To:        tag.End,
			Direction: "forward",
			Loop:      tag.Loop,
		}
	}
	doc := spriteSheetDoc{
		Frames: frames,
		Meta: spriteMeta{
			App:       "dezirobroso",
			Image:     filepath.Base(pngPath),
			Format:    "RGBA8888",
			Size:      spriteSize{W: sheet.Bounds().Dx(), H: sheet.Bounds().Dy()},
			Scale:     "1",
			FrameTags: tags,
		},
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", "", err
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(metaPath, raw, 0o644); err != nil {
		return "", "", err
	}
	return pngPath, metaPath, nil
}
