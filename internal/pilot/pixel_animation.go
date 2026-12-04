package pilot

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const pixelTimelineFormat = "dezirobroso-pixel-animation-v1"
const pixelSceneFormat = "dezirobroso-pixel-scene-v1"
const maxPixelFrameDurationMS = 65535
const maxPixelSceneFrames = 2400
const maxPixelSceneSide = 1024
const maxPixelSceneLayers = 32

type PixelAction struct {
	Name      string `json:"name"`
	From      int    `json:"from"`
	To        int    `json:"to"`
	Loop      bool   `json:"loop"`
	Direction string `json:"direction,omitempty"`
	Repeat    int    `json:"repeat,omitempty"`
}

// PlaybackFrames returns one traversal of an action, including the return leg
// of a ping-pong action. End frames are not duplicated at the turns.
func (a PixelAction) PlaybackFrames() []int {
	count := a.To - a.From + 1
	frames := make([]int, 0, 2*count)
	for i := range count {
		frame := a.From + i
		if a.Direction == "reverse" || a.Direction == "pingpong_reverse" {
			frame = a.To - i
		}
		frames = append(frames, frame)
	}
	if (a.Direction == "pingpong" || a.Direction == "pingpong_reverse") && a.Repeat != 1 {
		for i := count - 2; i > 0; i-- {
			frames = append(frames, frames[i])
		}
	}
	return frames
}

// PlaybackPasses describes how many times to play PlaybackFrames and how
// many slots to play from its start after the last full pass. Infinite loops
// use one pass when exported as a finite clip.
func (a PixelAction) PlaybackPasses() (passes, finalSlots int) {
	if a.Loop || a.Repeat <= 1 {
		return 1, 0
	}
	if a.From == a.To || (a.Direction != "pingpong" && a.Direction != "pingpong_reverse") {
		return a.Repeat, 0
	}
	if a.Repeat%2 == 0 {
		return a.Repeat / 2, 1
	}
	return a.Repeat / 2, a.To - a.From + 1
}

type PixelFrame struct {
	Pose       string
	DurationMS int
	cels       []*image.NRGBA
	blends     []aseBlendMode
	layerOrder []int // Visible Aseprite layer index for each retained flat cel.
}

type PixelAnimation struct {
	Soundtrack     []byte
	Size           image.Point
	Scene          bool
	Layers         []string
	Frames         []PixelFrame
	Actions        []PixelAction
	asepriteSource []byte
	flatLayerLocks []bool // nil when an Aseprite file needs groups or layer blending.
}

type PixelFrameTiming struct {
	Frame      int `json:"frame"` // One-based index in the source animation.
	DurationMS int `json:"duration_ms"`
}

// FrameRange builds a single forward pass from inclusive, one-based source frames.
func (p *PixelAnimation) FrameRange(first, last int) (PixelAction, error) {
	if first < 1 || last < first || last > len(p.Frames) {
		return PixelAction{}, fmt.Errorf("请选择 1–%d 内的起止帧，起始帧须小于或等于结束帧。", len(p.Frames))
	}
	return PixelAction{Name: fmt.Sprintf("第 %d–%d 帧", first, last), From: first - 1, To: last - 1}, nil
}

// SetFrameTimings validates the whole batch before updating any frames.
func (p *PixelAnimation) SetFrameTimings(changes []PixelFrameTiming) error {
	seen := make(map[int]bool, len(changes))
	for _, change := range changes {
		if change.Frame < 1 || change.Frame > len(p.Frames) {
			return fmt.Errorf("动画中不存在第 %d 帧。", change.Frame)
		}
		if seen[change.Frame] {
			return fmt.Errorf("重复指定了第 %d 帧的时长。", change.Frame)
		}
		if change.DurationMS < 1 || change.DurationMS > maxPixelFrameDurationMS {
			return fmt.Errorf("第 %d 帧的时长须为 1–%d 毫秒。", change.Frame, maxPixelFrameDurationMS)
		}
		seen[change.Frame] = true
	}
	for _, change := range changes {
		p.Frames[change.Frame-1].DurationMS = change.DurationMS
	}
	return nil
}

type pixelTimeline struct {
	Soundtrack string                                `json:"soundtrack,omitempty"`
	Contacts   []pixelContact                        `json:"contacts,omitempty"`
	Format     string                                `json:"format"`
	Size       []int                                 `json:"size"`
	Layers     []string                              `json:"layers"`
	Poses      map[string]map[string]json.RawMessage `json:"poses"`
	Actions    []struct {
		Name   string          `json:"name"`
		Loop   json.RawMessage `json:"loop"`
		Frames []struct {
			Pose       string `json:"pose"`
			DurationMS int    `json:"duration_ms"`
		} `json:"frames"`
	} `json:"actions"`
}

func OpenPixelAnimation(ctx context.Context, path string) (*PixelAnimation, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if IsAsepriteFile(path) || IsAsepriteFile(resolved) {
		return openAseprite(ctx, resolved)
	}
	root, err := os.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := readPixelAsset(root, filepath.Base(resolved))
	if err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	var timeline pixelTimeline
	if !utf8.Valid(data) || json.Unmarshal(data, &timeline) != nil ||
		(timeline.Format != pixelTimelineFormat && timeline.Format != pixelSceneFormat) {
		return nil, errors.New("请选择工作台生成的像素动画时间表 JSON。")
	}
	scene := timeline.Format == pixelSceneFormat
	canvasLimit, layerLimit, poseLimit, frameLimit := 128, 16, 256, 512
	if scene {
		canvasLimit, layerLimit, poseLimit, frameLimit = maxPixelSceneSide, maxPixelSceneLayers, maxPixelSceneFrames, maxPixelSceneFrames
	}
	if len(timeline.Size) != 2 || min(timeline.Size[0], timeline.Size[1]) < 1 || max(timeline.Size[0], timeline.Size[1]) > canvasLimit ||
		len(timeline.Layers) < 1 || len(timeline.Layers) > layerLimit || len(timeline.Poses) < 1 || len(timeline.Poses) > poseLimit ||
		len(timeline.Actions) == 0 {
		return nil, errors.New("像素动画需要原生画布尺寸、图层、姿势和动作。")
	}

	result := &PixelAnimation{Size: image.Pt(timeline.Size[0], timeline.Size[1]), Scene: scene, Layers: timeline.Layers}
	if scene && timeline.Soundtrack != "" {
		result.Soundtrack, err = readSceneSoundtrack(root, timeline.Soundtrack)
		if err != nil {
			return nil, err
		}
	}
	layerIndices := make(map[string]int)
	for i, name := range timeline.Layers {
		_, duplicate := layerIndices[name]
		if duplicate || !validTimelineName(name) {
			return nil, errors.New("像素动画的图层名须有效且互不重复。")
		}
		layerIndices[name] = i
	}
	poses := make(map[string][]*image.NRGBA)
	cels := make(map[string]*image.NRGBA)
	sceneCels := sceneCelCache{
		sources: make(map[string]*image.NRGBA),
		placed:  make(map[sceneCelKey]*image.NRGBA),
	}
	actions := make(map[string]bool)
	for _, action := range timeline.Actions {
		loop := true
		if len(action.Loop) != 0 && (bytes.Equal(action.Loop, []byte("null")) || json.Unmarshal(action.Loop, &loop) != nil) {
			return nil, fmt.Errorf("动作 %q 的循环值须为 true 或 false。", action.Name)
		}
		if !validTimelineName(action.Name) || actions[action.Name] || len(action.Frames) == 0 {
			return nil, errors.New("每个动作须有不同的名称和至少一帧。")
		}
		if len(result.Frames)+len(action.Frames) > frameLimit {
			return nil, fmt.Errorf("这份像素动画最多包含 %d 帧。", frameLimit)
		}
		actions[action.Name] = true
		from := len(result.Frames)
		for _, frame := range action.Frames {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			paths, known := timeline.Poses[frame.Pose]
			if !known || paths == nil || frame.DurationMS < 1 || frame.DurationMS > maxPixelFrameDurationMS {
				return nil, fmt.Errorf("动作 %q 的每一帧须引用已有姿势和 1–65535 毫秒的时长。", action.Name)
			}
			pose, loaded := poses[frame.Pose]
			if !loaded {
				pose = make([]*image.NRGBA, len(timeline.Layers))
				for layer, spec := range paths {
					index, ok := layerIndices[layer]
					if !ok {
						return nil, fmt.Errorf("姿势 %q 引用了未知图层 %q。", frame.Pose, layer)
					}
					if scene {
						cel, err := sceneCels.load(root, spec, result.Size)
						if err != nil {
							return nil, fmt.Errorf("姿势 %q 的图层 %q：%w", frame.Pose, layer, err)
						}
						pose[index] = cel
						continue
					}
					var path string
					if json.Unmarshal(spec, &path) != nil || path == "" {
						return nil, fmt.Errorf("姿势 %q 的图层 %q 须引用 PNG 路径。", frame.Pose, layer)
					}
					path = filepath.Clean(path)
					cel, cached := cels[path]
					if !cached {
						cel, err = openPixelCel(root, path, result.Size)
						if err != nil {
							return nil, fmt.Errorf("读取 %q 的像素帧：%w", frame.Pose, err)
						}
						cels[path] = cel
					}
					pose[index] = cel
				}
				if err := checkPixelContacts(timeline.Contacts, layerIndices, pose); err != nil {
					return nil, fmt.Errorf("动作 %q 第 %d 帧（%s）：%w", action.Name, len(result.Frames)-from+1, frame.Pose, err)
				}
				poses[frame.Pose] = pose
			}
			result.Frames = append(result.Frames, PixelFrame{Pose: frame.Pose, DurationMS: frame.DurationMS, cels: pose})
		}
		result.Actions = append(result.Actions, PixelAction{Name: action.Name, From: from, To: len(result.Frames) - 1, Loop: loop})
	}
	return result, nil
}

func validTimelineName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 255
}

func readPixelAsset(root *os.Root, path string) ([]byte, error) {
	if !filepath.IsLocal(path) {
		return nil, errors.New("像素帧路径须位于时间表目录内。")
	}
	file, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !stat.Mode().IsRegular() {
		return nil, fmt.Errorf("%q 须是普通文件。", path)
	}
	const maxAssetBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(file, maxAssetBytes+1))
	if len(data) > maxAssetBytes {
		return nil, fmt.Errorf("%q 超过像素动画单个素材的 4 MiB 上限。", path)
	}
	return data, err
}

func openPixelCel(root *os.Root, path string, size image.Point) (*image.NRGBA, error) {
	data, err := readPixelAsset(root, path)
	if err != nil {
		return nil, err
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || image.Pt(config.Width, config.Height) != size || isAnimatedPixelPNG(data) {
		return nil, fmt.Errorf("%q 须是与原生画布同尺寸的单帧 PNG。", path)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	bounds := image.Rectangle{Max: size}
	nrgba := image.NewNRGBA(bounds)
	draw.Draw(nrgba, bounds, img, img.Bounds().Min, draw.Src)
	for i := 3; i < len(nrgba.Pix); i += 4 {
		if nrgba.Pix[i] != 0 && nrgba.Pix[i] != 255 {
			return nil, fmt.Errorf("%q 包含半透明像素格。", path)
		}
	}
	coverage := alphaBounds(nrgba)
	if coverage.Empty() {
		return nil, nil
	}
	return nrgba.SubImage(coverage).(*image.NRGBA), nil
}

func isAnimatedPixelPNG(data []byte) bool {
	// PNG decoding verifies the chunks. An APNG declares its frame count before IDAT.
	for chunks := data[8:]; len(chunks) >= 12; {
		length := int(binary.BigEndian.Uint32(chunks))
		if length < 0 || length > len(chunks)-12 {
			return false
		}
		switch string(chunks[4:8]) {
		case "acTL":
			return length >= 8 && binary.BigEndian.Uint32(chunks[8:12]) > 1
		case "IDAT":
			return false
		}
		chunks = chunks[length+12:]
	}
	return false
}

// FrameImage returns an isolated composite in the logical pixel grid.
func (p *PixelAnimation) FrameImage(frame int) *image.NRGBA {
	img := image.NewNRGBA(image.Rectangle{Max: p.Size})
	p.Frames[frame].drawInto(img, image.Point{})
	return img
}

func (f PixelFrame) drawInto(dst *image.NRGBA, offset image.Point) {
	for i, cel := range f.cels {
		if cel != nil {
			mode := aseNormal
			if f.blends != nil {
				mode = f.blends[i]
			}
			drawPixelCel(dst, cel, offset, mode)
		}
	}
}
