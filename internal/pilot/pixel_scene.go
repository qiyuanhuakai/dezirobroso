package pilot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"path/filepath"
)

func readSceneSoundtrack(root *os.Root, path string) ([]byte, error) {
	if !filepath.IsLocal(path) {
		return nil, errors.New("声音文件须位于分镜时间表目录内。")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, fmt.Errorf("读取分镜声音：%w", err)
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return nil, err
	}
	const limit = 64 << 20
	if !stat.Mode().IsRegular() || stat.Size() > limit {
		return nil, errors.New("分镜声音需要不超过 64 MiB 的普通 WAV 文件。")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) < 12 || len(data) > limit || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, errors.New("分镜声音需要不超过 64 MiB 的 WAV 文件。")
	}
	return data, nil
}

// Each scene cel can reuse a cropped PNG at a new integer grid position.
// Placed images share the same immutable pixel buffer with their source.
type sceneCelKey struct {
	path string
	at   image.Point
}

type sceneCelCache struct {
	sources map[string]*image.NRGBA
	placed  map[sceneCelKey]*image.NRGBA
	bytes   int64
}

func (c *sceneCelCache) load(root *os.Root, raw json.RawMessage, size image.Point) (*image.NRGBA, error) {
	var spec struct {
		PNG string `json:"png"`
		At  []int  `json:"at"`
	}
	if json.Unmarshal(raw, &spec) != nil || spec.PNG == "" || len(spec.At) != 2 {
		return nil, errors.New("场景图层需要 png 路径与 at 像素坐标。")
	}
	at := image.Pt(spec.At[0], spec.At[1])
	if at.X < -1024 || at.Y < -1024 || at.X > size.X || at.Y > size.Y {
		return nil, errors.New("场景图层坐标超出允许范围。")
	}
	path := filepath.Clean(spec.PNG)
	key := sceneCelKey{path, at}
	if cel, ok := c.placed[key]; ok {
		return cel, nil
	}
	source, ok := c.sources[path]
	if !ok {
		data, err := readPixelAsset(root, path)
		if err != nil {
			return nil, err
		}
		config, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || config.Width < 1 || config.Height < 1 || max(config.Width, config.Height) > 1024 || isAnimatedPixelPNG(data) {
			return nil, fmt.Errorf("%q 须为不大于 1024 × 1024 格的单帧 PNG。", path)
		}
		decodedBytes := 4 * int64(config.Width) * int64(config.Height)
		if c.bytes+decodedBytes > 256<<20 {
			return nil, errors.New("场景像素材的解码总量超过 256 MiB。")
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		source = image.NewNRGBA(img.Bounds())
		draw.Draw(source, source.Bounds(), img, img.Bounds().Min, draw.Src)
		for i := 3; i < len(source.Pix); i += 4 {
			if source.Pix[i] != 0 && source.Pix[i] != 255 {
				return nil, fmt.Errorf("%q 包含半透明像素格。", path)
			}
		}
		source = source.SubImage(alphaBounds(source)).(*image.NRGBA)
		c.sources[path] = source
		c.bytes += decodedBytes
	}
	var cel *image.NRGBA
	if !source.Bounds().Empty() {
		positioned := *source
		positioned.Rect = source.Rect.Add(at)
		visible := positioned.Rect.Intersect(image.Rectangle{Max: size})
		if !visible.Empty() {
			cel = positioned.SubImage(visible).(*image.NRGBA)
		}
	}
	c.placed[key] = cel
	return cel, nil
}
