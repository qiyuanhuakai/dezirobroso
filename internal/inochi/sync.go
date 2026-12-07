package inochi

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// TextureSource describes the original registration. CanvasWidth and Crop
// are in raster pixels, before any rig or stage scaling.
type TextureSource struct {
	Group       string `json:"group"`
	CanvasWidth int    `json:"canvas_width"`
	Crop        [4]int `json:"crop"`
}

func rasterSVG(ctx context.Context, src []byte, s TextureSource) (*image.NRGBA, error) {
	if s.CanvasWidth <= 0 || s.CanvasWidth > 8192 {
		return nil, errors.New("SVG canvas width must be 1..8192")
	}
	d := xml.NewDecoder(bytes.NewReader(src))
	for {
		tok, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		switch a := tok.(type) {
		case xml.StartElement:
			for _, attr := range a.Attr {
				if attr.Name.Local == "href" && !strings.HasPrefix(attr.Value, "#") && !strings.HasPrefix(attr.Value, "data:image/") {
					return nil, errors.New("embed linked images in SVG before syncing")
				}
			}
		case xml.Directive:
			return nil, errors.New("unsupported SVG declaration")
		}
	}
	args := []string{"--width", strconv.Itoa(s.CanvasWidth)}
	if s.Group != "" {
		args = append(args, "--export-id", s.Group, "--export-area-page")
	}
	cmd := exec.CommandContext(ctx, "resvg", append(args, "-", "-c")...)
	hide(cmd)
	cmd.Stdin = bytes.NewReader(src)
	var log bytes.Buffer
	cmd.Stderr = &log
	data, e := cmd.Output()
	if e != nil {
		return nil, fmt.Errorf("resvg: %w %.400s", e, log.String())
	}
	cfg, e := png.DecodeConfig(bytes.NewReader(data))
	if e != nil || cfg.Width != s.CanvasWidth || cfg.Height > 16384 || cfg.Height*cfg.Width > 64<<20 {
		return nil, errors.New("invalid SVG page dimensions")
	}
	img, e := png.Decode(bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	r := img.Bounds()
	if s.Crop != [4]int{} {
		r = image.Rect(s.Crop[0], s.Crop[1], s.Crop[2], s.Crop[3])
		if r.Empty() || !r.In(img.Bounds()) {
			return nil, errors.New("crop outside SVG page")
		}
	}
	out := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(out, out.Bounds(), img, r.Min, draw.Src)
	return out, nil
}

// Sync replaces exactly one dedicated part texture. Atlas/shared slots
// cannot be edited as though they belonged to a single part.
func (m *Model) Sync(ctx context.Context, node uint32, path string, s TextureSource) (*Model, error) {
	tree, e := m.Tree()
	if e != nil {
		return nil, e
	}
	uses := map[uint32]int{}
	slot := uint32(0xffffffff)
	for _, n := range tree.Flatten() {
		for _, x := range n.Textures {
			uses[x]++
		}
		if n.ID == node && n.Type == "Part" && len(n.Textures) > 0 {
			slot = n.Textures[0]
		}
	}
	if slot == 0xffffffff || uses[slot] != 1 {
		return nil, errors.New("expected a Part with a dedicated texture slot")
	}
	end, e := sections(m.data)
	if e != nil {
		return nil, e
	}
	if slot >= binary.BigEndian.Uint32(m.data[end+8:]) {
		return nil, errors.New("slot outside texture table")
	}
	pos := end + 12
	for i := uint32(0); i < slot; i++ {
		pos += 5 + int(binary.BigEndian.Uint32(m.data[pos:]))
	}
	tail := pos + 5 + int(binary.BigEndian.Uint32(m.data[pos:]))
	old, e := png.DecodeConfig(bytes.NewReader(m.data[pos+5 : tail]))
	if e != nil {
		return nil, errors.New("expected embedded PNG texture")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, 128<<20+1))
	if e != nil || len(data) > 128<<20 {
		return nil, errors.New("unreadable or oversized source")
	}
	if strings.HasSuffix(strings.ToLower(path), ".svg") {
		if s.CanvasWidth == 0 {
			s.CanvasWidth = old.Width
		}
		img, e := rasterSVG(ctx, data, s)
		if e != nil {
			return nil, e
		}
		var buf bytes.Buffer
		if e = png.Encode(&buf, img); e != nil {
			return nil, e
		}
		data = buf.Bytes()
	} else if s != (TextureSource{}) {
		return nil, errors.New("registration options apply only to SVG")
	}
	cfg, e := png.DecodeConfig(bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	if cfg.Width != old.Width || cfg.Height != old.Height || cfg.Width*cfg.Height > 64<<20 {
		return nil, fmt.Errorf("need %dx%d texture, received %dx%d", old.Width, old.Height, cfg.Width, cfg.Height)
	}
	if _, e = png.Decode(bytes.NewReader(data)); e != nil {
		return nil, e
	}
	out := make([]byte, 0, len(m.data)+len(data)-(tail-pos-5))
	out = append(out, m.data[:pos]...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(data)))
	out = append(out, 0)
	out = append(out, data...)
	out = append(out, m.data[tail:]...)
	return Decode(out)
}
