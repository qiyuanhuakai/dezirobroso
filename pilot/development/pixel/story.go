package pixel

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
)

// Story constants matching peach_story.py.
var (
	StorySize         = Pt{256, 144}
	StoryStep         = 80
	StorySetLayers    = []string{"远景", "树木与地面", "水纹与花枝", "足底阴影"}
	StoryEffectLayers = []string{"主花瓣", "漂落的花瓣", "近景", "片名"}
)

// ShotSpec describes a storyboard shot name and frame count.
type ShotSpec struct {
	Name   string
	Frames int
}

// StoryChapters matches CHAPTERS in peach_story.py.
var StoryChapters = []ShotSpec{
	{"风起 · 桃林入口", 200},
	{"追花 · 渡过溪流", 250},
	{"归枝 · 林间空地", 300},
}

// Recut constants matching peach_story_recut.py.
var (
	RecutSize    = Pt{320, 180}
	RecutStep    = 80
	RecutBehind  = []string{"天光与山峦", "溪岸与桃林", "溪水与枝条", "脚下阴影"}
	RecutInFront = []string{"种荚与微光", "风与花瓣", "近处的草木", "片名"}
)

// Shots matches SHOTS in peach_story_recut.py.
var Shots = []ShotSpec{
	{"携种 · 远处的桃林", 80},
	{"失手 · 风卷过溪岸", 60},
	{"打转 · 溪里的种子", 70},
	{"越溪 · 抢在水流之前", 90},
	{"寻路 · 林间石阶", 100},
	{"归土 · 枯枝下", 90},
	{"挡风 · 护住新芽", 110},
	{"回春 · 山谷花开", 150},
}

// Polish constants matching peach_story_polish.py.
const (
	PolishStep       = 80
	ReleaseMS        = 5760
	SplashMS         = 8560
	CatchMS          = 20640
	PlantMS          = 3680
	PlantPose        = 10
	PlantScale       = 1.65
	PlantReachStart  = 3.2
	PlantingShotMS   = 32000
	SproutShotMS     = 39200
	ClosingShotMS    = 48000
)

var (
	PolishSceneSize = Pt{640, 360}
	PolishGridSize  = Pt{320, 180}
	PolishCameras   = []Camera{{0, 0, 1}, {121, 0, 1}, {254, 94, 3}, {137, 0, 1}}
	PlantSite       = PtF{192, 127}
	PolishBehind    = []string{"天光与山峦", "溪岸与桃林", "水面与新芽", "落脚阴影"}
	PolishFront     = []string{"种子", "近处草木"}
)

// Ease applies smoothstep clamped to [0, 1].
func Ease(v float64) float64 {
	v = clampF(v, 0, 1)
	return v * v * (3 - 2*v)
}

// Lerp linearly interpolates between a and b by weight w.
func Lerp(a, b, w float64) float64 {
	return a + (b-a)*w
}

// Transit eases the start and end 15% of [start, end] while holding steady mid-speed.
func Transit(t, start, end, a, b float64) float64 {
	p := clampF((t-start)/(end-start), 0, 1)
	const edge = 0.15
	var w float64
	if p < edge {
		w = p * p / (2 * edge * (1 - edge))
	} else if p > 1-edge {
		w = 1 - (1-p)*(1-p)/(2*edge*(1-edge))
	} else {
		w = (p - edge/2) / (1 - edge)
	}
	return Lerp(a, b, w)
}

// Hermite evaluates a cubic Hermite spline on u in [0, 1] over interval span.
func Hermite(a, b, va, vb, u, span float64) float64 {
	u2 := u * u
	u3 := u2 * u
	return (2*u3-3*u2+1)*a + (u3-2*u2+u)*va*span + (-2*u3+3*u2)*b + (u3-u2)*vb*span
}

// CelPlacement holds a layer cel image and its top-left offset.
type CelPlacement struct {
	Img *image.NRGBA
	At  Pt
}

// ActorFrame maps layer name to its cel image and offset.
type ActorFrame map[string]CelPlacement

// ReadActor parses a 32-bit Aseprite file into named cel layers per frame.
func ReadActor(path string) (Pt, []ActorFrame, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Pt{}, nil, err
	}
	if len(data) < 128 {
		return Pt{}, nil, errors.New("aseprite file too short")
	}
	marker := binary.LittleEndian.Uint16(data[4:6])
	count := int(binary.LittleEndian.Uint16(data[6:8]))
	width := int(binary.LittleEndian.Uint16(data[8:10]))
	height := int(binary.LittleEndian.Uint16(data[10:12]))
	depth := binary.LittleEndian.Uint16(data[12:14])
	if marker != 0xA5E0 || depth != 32 {
		return Pt{}, nil, errors.New("Expected a 32-bit Aseprite actor")
	}
	var names []string
	frames := make([]ActorFrame, 0, count)
	offset := 128
	for f := 0; f < count; f++ {
		if offset+16 > len(data) {
			return Pt{}, nil, fmt.Errorf("truncated aseprite frame %d", f)
		}
		frameLen := int(binary.LittleEndian.Uint32(data[offset : offset+4]))
		chunkCount := int(binary.LittleEndian.Uint16(data[offset+6 : offset+8]))
		pos := offset + 16
		cels := make(ActorFrame)
		for c := 0; c < chunkCount; c++ {
			if pos+6 > len(data) {
				return Pt{}, nil, fmt.Errorf("truncated chunk in frame %d", f)
			}
			sz := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
			kind := binary.LittleEndian.Uint16(data[pos+4 : pos+6])
			if sz < 6 || pos+sz > len(data) {
				return Pt{}, nil, fmt.Errorf("invalid chunk size in frame %d", f)
			}
			block := data[pos+6 : pos+sz]
			pos += sz
			switch kind {
			case 0x2004:
				if len(block) < 18 {
					return Pt{}, nil, errors.New("invalid layer chunk")
				}
				l := int(binary.LittleEndian.Uint16(block[16:18]))
				if 18+l > len(block) {
					return Pt{}, nil, errors.New("invalid layer name length")
				}
				names = append(names, string(block[18:18+l]))
			case 0x2005:
				if len(block) < 18 {
					return Pt{}, nil, errors.New("invalid cel chunk")
				}
				layerIdx := int(binary.LittleEndian.Uint16(block[0:2]))
				x := int(int16(binary.LittleEndian.Uint16(block[2:4])))
				y := int(int16(binary.LittleEndian.Uint16(block[4:6])))
				opacity := block[6]
				celType := binary.LittleEndian.Uint16(block[7:9])
				if opacity != 255 {
					return Pt{}, nil, errors.New("Actor cels must be fully opaque or transparent")
				}
				if layerIdx >= len(names) {
					return Pt{}, nil, fmt.Errorf("cel references unknown layer %d", layerIdx)
				}
				var cel *image.NRGBA
				if celType == 1 {
					orig := int(binary.LittleEndian.Uint16(block[16:18]))
					if orig >= len(frames) {
						return Pt{}, nil, fmt.Errorf("linked cel references future frame %d", orig)
					}
					cel = frames[orig][names[layerIdx]].Img
				} else {
					if len(block) < 20 {
						return Pt{}, nil, errors.New("invalid raw/compressed cel chunk")
					}
					w := int(binary.LittleEndian.Uint16(block[16:18]))
					h := int(binary.LittleEndian.Uint16(block[18:20]))
					payload := block[20:]
					if celType == 2 {
						zr, err := zlib.NewReader(bytes.NewReader(payload))
						if err != nil {
							return Pt{}, nil, err
						}
						payload, err = io.ReadAll(zr)
						zr.Close()
						if err != nil {
							return Pt{}, nil, err
						}
					}
					if len(payload) < w*h*4 {
						return Pt{}, nil, errors.New("cel payload shorter than dimensions")
					}
					cel = NewRGBA(w, h)
					copy(cel.Pix, payload[:w*h*4])
				}
				cels[names[layerIdx]] = CelPlacement{Img: cel, At: Pt{x, y}}
			}
		}
		frames = append(frames, cels)
		offset += frameLen
	}
	return Pt{width, height}, frames, nil
}

func writeAsepriteActor(path string, size Pt, layerNames []string, frames []ActorFrame) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var out bytes.Buffer
	header := make([]byte, 128)
	binary.LittleEndian.PutUint16(header[4:6], 0xA5E0)
	binary.LittleEndian.PutUint16(header[6:8], uint16(len(frames)))
	binary.LittleEndian.PutUint16(header[8:10], uint16(size.X))
	binary.LittleEndian.PutUint16(header[10:12], uint16(size.Y))
	binary.LittleEndian.PutUint16(header[12:14], 32)
	out.Write(header)

	for fi, frame := range frames {
		var chunks bytes.Buffer
		chunkCount := 0
		if fi == 0 {
			for _, name := range layerNames {
				var body bytes.Buffer
				body.Write(make([]byte, 16))
				var nl [2]byte
				binary.LittleEndian.PutUint16(nl[:], uint16(len(name)))
				body.Write(nl[:])
				body.WriteString(name)
				var ch [6]byte
				binary.LittleEndian.PutUint32(ch[0:4], uint32(6+body.Len()))
				binary.LittleEndian.PutUint16(ch[4:6], 0x2004)
				chunks.Write(ch[:])
				chunks.Write(body.Bytes())
				chunkCount++
			}
		}
		for li, name := range layerNames {
			cp, ok := frame[name]
			if !ok || cp.Img == nil {
				continue
			}
			var body bytes.Buffer
			var hdr [20]byte
			binary.LittleEndian.PutUint16(hdr[0:2], uint16(li))
			binary.LittleEndian.PutUint16(hdr[2:4], uint16(int16(cp.At.X)))
			binary.LittleEndian.PutUint16(hdr[4:6], uint16(int16(cp.At.Y)))
			hdr[6] = 255
			binary.LittleEndian.PutUint16(hdr[7:9], 2) // zlib compressed
			binary.LittleEndian.PutUint16(hdr[16:18], uint16(cp.Img.Rect.Dx()))
			binary.LittleEndian.PutUint16(hdr[18:20], uint16(cp.Img.Rect.Dy()))
			body.Write(hdr[:])
			var zbuf bytes.Buffer
			zw := zlib.NewWriter(&zbuf)
			w := cp.Img.Rect.Dx()
			for y := 0; y < cp.Img.Rect.Dy(); y++ {
				zw.Write(cp.Img.Pix[y*cp.Img.Stride : y*cp.Img.Stride+w*4])
			}
			zw.Close()
			body.Write(zbuf.Bytes())
			var ch [6]byte
			binary.LittleEndian.PutUint32(ch[0:4], uint32(6+body.Len()))
			binary.LittleEndian.PutUint16(ch[4:6], 0x2005)
			chunks.Write(ch[:])
			chunks.Write(body.Bytes())
			chunkCount++
		}
		var fhdr [16]byte
		binary.LittleEndian.PutUint32(fhdr[0:4], uint32(16+chunks.Len()))
		binary.LittleEndian.PutUint16(fhdr[4:6], 0xF1FA)
		binary.LittleEndian.PutUint16(fhdr[6:8], uint16(chunkCount))
		binary.LittleEndian.PutUint16(fhdr[8:10], 80)
		out.Write(fhdr[:])
		out.Write(chunks.Bytes())
	}
	b := out.Bytes()
	binary.LittleEndian.PutUint32(b[0:4], uint32(len(b)))
	return os.WriteFile(path, b, 0o644)
}

// Flower stamps a 5-pixel blossom at (x, y) with optional center light color.
func Flower(img *image.NRGBA, x, y int, light string) {
	if light == "" {
		light = "#ffe8bc"
	}
	SetPoint(img, x, y-1, MustHex("#ffe1df"))
	SetPoint(img, x-1, y, MustHex("#f4b0bf"))
	SetPoint(img, x+1, y, MustHex("#ffd3d6"))
	SetPoint(img, x, y+1, MustHex("#e99cbe"))
	SetPoint(img, x, y, MustHex(light))
}

// Tree draws a stylized peach tree onto img. palette is [bark, ridge, dark, pink, sun].
func Tree(img *image.NRGBA, x, foot, height int, seed uint64, palette [5]string) {
	rng := rand.New(rand.NewPCG(seed, 0))
	bark := MustHex(palette[0])
	ridge := MustHex(palette[1])
	dark := MustHex(palette[2])
	pink := MustHex(palette[3])
	sun := MustHex(palette[4])
	scale := float64(height) / 78.0

	pts := func(coords []Pt) []Pt {
		out := make([]Pt, len(coords))
		for i, c := range coords {
			out[i] = Pt{
				X: x + int(math.Round(float64(c.X)*scale)),
				Y: foot + int(math.Round(float64(c.Y)*scale)),
			}
		}
		return out
	}

	FillPolygon(img, pts([]Pt{
		{-11, 0}, {-4, -8}, {-3, -29}, {-10, -45}, {-28, -53}, {-31, -61},
		{-13, -56}, {-4, -49}, {1, -62}, {-4, -75}, {-1, -78}, {6, -65},
		{6, -50}, {20, -58}, {29, -69}, {32, -67}, {25, -53}, {9, -43},
		{4, -22}, {5, -8}, {13, 0}, {4, -2}, {-3, 1},
	}), bark)
	DrawLine(img, pts([]Pt{{-4, -3}, {0, -10}, {0, -24}, {1, -40}, {7, -48}, {22, -56}}), ridge, 1)
	DrawLine(img, pts([]Pt{{-2, -31}, {-7, -44}, {-20, -51}}), ridge, 1)
	DrawLine(img, pts([]Pt{{3, -54}, {4, -63}, {0, -72}}), ridge, 1)

	sizes := [4]int{1, 1, 2, 3}
	for _, clump := range [][3]int{{-26, -62, 13}, {-11, -67, 15}, {0, -78, 14}, {17, -61, 16}, {29, -70, 13}, {3, -56, 11}} {
		c := pts([]Pt{{clump[0], clump[1]}})[0]
		r := int(math.Round(float64(clump[2]) * scale))
		if r < 4 {
			r = 4
		}
		FillPolygon(img, []Pt{
			{c.X - r, c.Y}, {c.X - r + 2, c.Y - r/2}, {c.X - r/2, c.Y - r}, {c.X + 2, c.Y - r - 2},
			{c.X + r/2, c.Y - r}, {c.X + r, c.Y - r/3}, {c.X + r - 1, c.Y + r/3},
			{c.X + r/2, c.Y + r/2}, {c.X - r/2, c.Y + r/2},
		}, dark)
		count := r * 5
		if count < 15 {
			count = 15
		}
		for i := 0; i < count; i++ {
			px := rng.IntN(2*r+1) - r
			py := rng.IntN(r+r/2+1) - r
			if px*px+(py+2)*(py+2) > (r-1)*(r-1) {
				continue
			}
			col := pink
			if py < -r/3 && i%5 == 0 {
				col = sun
			}
			s := sizes[rng.IntN(4)]
			dy := 0
			if i%3 == 0 {
				dy = 1
			}
			FillRect(img, c.X+px, c.Y+py, c.X+px+s, c.Y+py+dy, col)
		}
	}
}

// PaintSets paints the (sky, ground, foreground) layers for the 3-shot story.
func PaintSets() [3][3]*image.NRGBA {
	var sets [3][3]*image.NRGBA
	seeds := [3]uint64{17, 93, 61}
	skies := [3][3]string{
		{"#d3c6e1", "#fae0dc", "#fff0d2"},
		{"#b9c5e2", "#e5d4e0", "#fff0d2"},
		{"#b69fc8", "#f8c7c8", "#ffe2b9"},
	}
	suns := [3]Pt{{191, 24}, {179, 27}, {98, 46}}
	spacings := [3]int{19, 28, 23}
	groundColors := [3]string{"#878575", "#81847f", "#8e7c75"}
	nearTrees := [3][2][3]int{
		{{15, 102, 85}, {226, 100, 66}},
		{{9, 102, 75}, {242, 101, 78}},
		{{20, 100, 73}, {227, 105, 85}},
	}
	bgPal := [5]string{"#8d7b96", "#a88ca4", "#9d819e", "#b791ad", "#d5a4bf"}
	fgPal := [5]string{"#635665", "#98757c", "#9d708a", "#cf90ad", "#f1b6c6"}
	specks := [3]string{"#e4a1b4", "#a38d99", "#f2c0ba"}
	deltas := [4]int{-15, -9, 8, 13}

	for shot := 0; shot < 3; shot++ {
		rng := rand.New(rand.NewPCG(seeds[shot], 0))
		sky := NewRGBA(StorySize.X, StorySize.Y)
		ground := NewRGBA(StorySize.X, StorySize.Y)
		fg := NewRGBA(StorySize.X, StorySize.Y)
		zenith := MustHex(skies[shot][0])
		haze := MustHex(skies[shot][1])
		sunCol := MustHex(skies[shot][2])
		for row := 0; row < 144; row++ {
			ratio := Ease(float64(row/3*3) / 69.0)
			c := color.NRGBA{
				R: uint8(math.Round(Lerp(float64(zenith.R), float64(haze.R), ratio))),
				G: uint8(math.Round(Lerp(float64(zenith.G), float64(haze.G), ratio))),
				B: uint8(math.Round(Lerp(float64(zenith.B), float64(haze.B), ratio))),
				A: 255,
			}
			DrawSegment(sky, 0, row, 255, row, c, 1)
		}
		sx, sy := suns[shot].X, suns[shot].Y
		FillEllipse(sky, sx-13, sy-13, sx+13, sy+13, sunCol, nil)
		for _, cl := range [][3]int{{9, 22, 50}, {53, 38, 42}, {126, 25, 39}, {182, 44, 61}, {4, 53, 33}} {
			x, y, w := cl[0], cl[1], cl[2]
			FillPolygon(sky, []Pt{
				{x, y + 3}, {x + w/4, y + 3}, {x + w/3, y}, {x + w/2, y},
				{x + w*3/5, y + 2}, {x + w, y + 2}, {x + w, y + 5}, {x, y + 5},
			}, sunCol)
		}
		FillPolygon(sky, []Pt{
			{0, 84}, {31, 51}, {51, 41}, {74, 59}, {91, 66}, {109, 53}, {132, 45},
			{161, 71}, {185, 61}, {211, 49}, {255, 71}, {255, 144}, {0, 144},
		}, MustHex("#ae9ab9"))
		FillPolygon(sky, []Pt{
			{0, 72}, {35, 64}, {50, 77}, {68, 65}, {89, 73}, {128, 59}, {153, 77},
			{183, 71}, {195, 78}, {218, 58}, {255, 76}, {255, 144}, {0, 144},
		}, MustHex("#978da8"))
		for x := -5; x < 280; x += spacings[shot] {
			Tree(sky, x+rng.IntN(9), 93+rng.IntN(17), 32+rng.IntN(21), uint64(rng.IntN(999)), bgPal)
		}
		FillPolygon(ground, []Pt{{0, 96}, {39, 102}, {88, 96}, {143, 102}, {196, 94}, {255, 97}, {255, 144}, {0, 144}}, MustHex(groundColors[shot]))
		FillPolygon(ground, []Pt{{0, 114}, {47, 116}, {95, 109}, {153, 111}, {206, 104}, {255, 114}, {255, 139}, {203, 125}, {151, 129}, {96, 127}, {50, 139}, {0, 140}}, MustHex("#bb9f93"))
		DrawLine(ground, []Pt{{0, 115}, {47, 117}, {95, 110}, {153, 112}, {206, 105}, {255, 115}}, MustHex("#d4b5a3"), 1)
		for i := 0; i < 580; i++ {
			x, y := rng.IntN(256), 100+rng.IntN(44)
			p := GetPoint(ground, x, y)
			if p.A == 0 {
				continue
			}
			d := deltas[rng.IntN(4)]
			c := color.NRGBA{
				R: uint8(clampF(float64(int(p.R)+d), 0, 255)),
				G: uint8(clampF(float64(int(p.G)+d), 0, 255)),
				B: uint8(clampF(float64(int(p.B)+d), 0, 255)),
				A: 255,
			}
			x2 := x + 1 + rng.IntN(4)
			if x2 > 255 {
				x2 = 255
			}
			DrawSegment(ground, x, y, x2, y, c, 1)
		}
		if shot == 1 {
			FillPolygon(ground, []Pt{{112, 95}, {139, 91}, {147, 102}, {151, 114}, {182, 144}, {104, 144}, {116, 129}, {125, 111}, {128, 103}}, MustHex("#6d748a"))
			FillPolygon(ground, []Pt{{115, 95}, {139, 93}, {145, 105}, {149, 116}, {177, 144}, {109, 144}, {120, 129}, {128, 112}, {131, 101}}, MustHex("#90a8b0"))
			DrawLine(ground, []Pt{{118, 98}, {135, 97}, {140, 108}, {142, 119}, {155, 137}}, MustHex("#bad0c5"), 1)
			FillPolygon(ground, []Pt{{117, 120}, {121, 117}, {131, 117}, {134, 120}, {130, 123}, {118, 123}}, MustHex("#77768a"))
			for _, st := range []Pt{{105, 110}, {115, 132}, {150, 115}, {158, 124}, {170, 138}, {145, 109}} {
				FillPolygon(ground, []Pt{{st.X - 4, st.Y}, {st.X - 2, st.Y - 3}, {st.X + 2, st.Y - 4}, {st.X + 5, st.Y - 1}, {st.X + 5, st.Y + 1}, {st.X, st.Y + 2}}, MustHex("#807989"))
				DrawSegment(ground, st.X-2, st.Y-2, st.X+2, st.Y-3, MustHex("#c7b0b3"), 1)
			}
		}
		for i, tr := range nearTrees[shot] {
			Tree(ground, tr[0], tr[1], tr[2], seeds[shot]+uint64(i*11), fgPal)
		}
		for x := 0; x < 256; x++ {
			edge := 5 + int(4*math.Sin(float64(x)/9)) + int(4*math.Cos(float64(x)/15))
			if edge < 1 {
				edge = 1
			}
			y := 144 - edge
			DrawSegment(fg, x, y, x, 144, MustHex("#625969"), 1)
			if x%3 == 0 {
				DrawSegment(fg, x, y, x+2, y-2-rng.IntN(5), MustHex("#746473"), 1)
			}
			if x%8 == 0 {
				SetPoint(fg, x+1, y-1, MustHex(specks[rng.IntN(3)]))
			}
		}
		for _, fl := range []Pt{{10, 128}, {25, 136}, {39, 135}, {78, 139}, {194, 134}, {210, 136}, {242, 135}} {
			DrawSegment(fg, fl.X, fl.Y, fl.X-2, fl.Y-5, MustHex("#716979"), 1)
			DrawSegment(fg, fl.X+1, fl.Y, fl.X+2, fl.Y-6, MustHex("#8f8790"), 1)
			Flower(fg, fl.X-2, fl.Y-5, "")
			SetPoint(fg, fl.X+2, fl.Y-7, MustHex("#ffc8c7"))
		}
		sets[shot] = [3]*image.NRGBA{sky, ground, fg}
	}
	return sets
}

// Sapling draws the growing peach sapling at time t in the 3-shot story.
func Sapling(t float64) *image.NRGBA {
	img := NewRGBA(StorySize.X, StorySize.Y)
	DrawLine(img, []Pt{{161, 118}, {164, 104}, {164, 91}, {166, 79}, {165, 70}}, MustHex("#7e5863"), 2)
	DrawLine(img, []Pt{{164, 98}, {155, 89}, {151, 79}, {148, 77}}, MustHex("#976b74"), 1)
	DrawLine(img, []Pt{{164, 93}, {175, 86}, {181, 77}}, MustHex("#976b74"), 1)
	DrawLine(img, []Pt{{164, 107}, {175, 102}, {179, 95}}, MustHex("#926f76"), 1)
	DrawLine(img, []Pt{{163, 110}, {159, 104}, {155, 102}}, MustHex("#a57978"), 1)
	nodes := []Pt{{165, 70}, {166, 79}, {148, 77}, {151, 79}, {156, 85}, {175, 85}, {181, 77}, {179, 95}, {174, 101}, {155, 102}}
	bloomColors := [4]string{"#f4b3c3", "#dd98b5", "#ffd6ce", "#ffe2d4"}
	for i, n := range nodes {
		SetPoint(img, n.X, n.Y, MustHex("#d793a7"))
		if t >= 13.4+float64(i)*0.17 {
			width := 5 + int(math.Round(6*Ease((t-13.4-float64(i)*0.17)/2)))
			height := width * 2 / 3
			if height < 3 {
				height = 3
			}
			FillPolygon(img, []Pt{
				{n.X - width, n.Y}, {n.X - width + 2, n.Y - height/2}, {n.X - width/2, n.Y - height},
				{n.X + 2, n.Y - height - 1}, {n.X + width - 2, n.Y - height/2}, {n.X + width, n.Y + 1},
				{n.X + width/2, n.Y + height/2}, {n.X - width/2, n.Y + height/2},
			}, MustHex("#be7f9d"))
			rng := rand.New(rand.NewPCG(uint64(11+i), 0))
			for j := 0; j < 70; j++ {
				dx := rng.IntN(23) - 11
				dy := rng.IntN(11) - 7
				col := MustHex(bloomColors[rng.IntN(4)])
				if float64(dx*dx)/float64(width*width)+float64(dy*dy)/float64(height*height) < 1 {
					SetPoint(img, n.X+dx, n.Y+dy, col)
				}
			}
			Flower(img, n.X, n.Y, "")
		}
	}
	return img
}

// Wind draws drifting petals for the 3-shot story.
func Wind(shot, tick int) *image.NRGBA {
	img := NewRGBA(StorySize.X, StorySize.Y)
	rng := rand.New(rand.NewPCG(uint64(809+shot), 0))
	count := 20
	if shot == 2 {
		count = 26
	}
	colors := [4]string{"#f7c1c7", "#e9a4bc", "#ffd8c8", "#c792aa"}
	for i := 0; i < count; i++ {
		sx, sy := rng.IntN(256), rng.IntN(155)
		x := (sx+tick*(1+i%3)/2)%272 - 8
		y := (sy + tick/(2+i%3) + int(math.Round(5*math.Sin(float64(tick)*0.045+float64(i))))) % 152
		DrawSegment(img, x, y, x+1+(tick/4+i)%2, y, MustHex(colors[i%4]), 1)
		if (tick/3+i)%4 == 0 {
			SetPoint(img, x+1, y-1, MustHex("#ffe2d1"))
		}
	}
	return img
}

// GroundSet paints the (sky, world, front) backdrop layers for a recut shot.
func GroundSet(shot int, drawCreek bool) [3]*image.NRGBA {
	rng := rand.New(rand.NewPCG(uint64(220+shot), 0))
	sky := NewRGBA(RecutSize.X, RecutSize.Y)
	world := NewRGBA(RecutSize.X, RecutSize.Y)
	front := NewRGBA(RecutSize.X, RecutSize.Y)
	palettes := [8][5]string{
		{"#b7b1cf", "#f4d4cc", "#ffe6c1", "#a087a6", "#786d92"},
		{"#a4a7c7", "#ecd3cf", "#fddcaf", "#9b8aa9", "#797894"},
		{"#bdb3cb", "#e9c9c3", "#ffe0b8", "#9a8cab", "#7e7a96"},
		{"#a2a4c3", "#efcbd1", "#ffdfb5", "#9585a5", "#756e8b"},
		{"#bbaac4", "#f4c8bd", "#ffe3b9", "#9c7b9e", "#7d6e89"},
		{"#a59fbd", "#dfbac4", "#f3caad", "#947992", "#756382"},
		{"#626a89", "#ad929f", "#dfb3a7", "#76667f", "#53556c"},
		{"#bba7c6", "#ffd8c6", "#fff1bb", "#a680a4", "#7c6f8b"},
	}
	pal := palettes[shot%8]
	top := MustHex(pal[0])
	low := MustHex(pal[1])
	sunCol := MustHex(pal[2])
	ridge := MustHex(pal[3])
	foot := MustHex(pal[4])
	horizons := [8]int{92, 91, 75, 92, 86, 90, 90, 96}
	horizon := horizons[shot%8]
	for y := 0; y < 180; y++ {
		p := Ease(float64(y/3*3) / float64(horizon))
		c := color.NRGBA{
			R: uint8(math.Round(Lerp(float64(top.R), float64(low.R), p))),
			G: uint8(math.Round(Lerp(float64(top.G), float64(low.G), p))),
			B: uint8(math.Round(Lerp(float64(top.B), float64(low.B), p))),
			A: 255,
		}
		DrawSegment(sky, 0, y, 319, y, c, 1)
	}
	suns := [8]Pt{{244, 29}, {214, 28}, {191, 30}, {266, 34}, {89, 48}, {54, 50}, {54, 50}, {89, 39}}
	sunPt := suns[shot%8]
	r := 13
	if shot == 7 {
		r = 19
	}
	FillEllipse(sky, sunPt.X-r, sunPt.Y-r, sunPt.X+r, sunPt.Y+r, sunCol, nil)
	for i := 0; i < 9; i++ {
		x := rng.IntN(330) - 20
		y := 15 + rng.IntN(55)
		w := 14 + rng.IntN(50)
		FillPolygon(sky, []Pt{
			{x, y}, {x + w/4, y}, {x + w/3, y - 2}, {x + w/2, y - 2},
			{x + w*2/3, y}, {x + w, y}, {x + w, y + 2}, {x, y + 2},
		}, low)
	}
	for layer, col := range []color.NRGBA{ridge, foot} {
		var pts []Pt
		for x := -8; x < 331; x += 7 {
			y := int(math.Round(float64(horizon-28+layer*13) + 10*math.Sin(float64(x)*0.045+float64(shot+layer)) + 6*math.Sin(float64(x)*0.084+float64(layer))))
			pts = append(pts, Pt{x, y})
		}
		pts = append(pts, Pt{330, 180}, Pt{-8, 180})
		FillPolygon(sky, pts, col)
	}
	if shot == 2 {
		FillPolygon(world, []Pt{{0, 66}, {66, 73}, {126, 86}, {212, 83}, {319, 64}, {319, 180}, {0, 180}}, MustHex("#7d959f"))
		FillPolygon(world, []Pt{{0, 104}, {72, 97}, {168, 116}, {228, 96}, {319, 94}, {319, 180}, {0, 180}}, MustHex("#9cb2ad"))
		FillPolygon(world, []Pt{{0, 162}, {45, 152}, {116, 165}, {181, 150}, {260, 153}, {319, 141}, {319, 180}, {0, 180}}, MustHex("#7c969e"))
		FillPolygon(world, []Pt{{178, 121}, {187, 112}, {201, 113}, {212, 120}, {210, 127}, {196, 132}, {179, 128}}, MustHex("#6e657e"))
		DrawLine(world, []Pt{{182, 119}, {189, 115}, {199, 116}, {207, 120}}, MustHex("#baadb7"), 2)
		DrawLine(world, []Pt{{0, 105}, {25, 101}, {38, 102}, {49, 102}, {69, 98}, {82, 100}, {100, 107}}, MustHex("#b7c9bd"), 1)
		DrawLine(world, []Pt{{210, 106}, {230, 100}, {259, 100}, {275, 97}, {309, 96}}, MustHex("#bacdc1"), 1)
		DrawLine(world, []Pt{{2, 159}, {45, 153}, {65, 156}, {92, 161}, {119, 164}, {142, 162}}, MustHex("#a9c1b8"), 1)
		DrawLine(world, []Pt{{260, 150}, {280, 152}, {300, 145}, {319, 143}}, MustHex("#b7c7b8"), 1)
		reedCols := [3]string{"#5e6378", "#747583", "#6b817c"}
		for _, rpt := range []Pt{{0, 141}, {18, 151}, {29, 125}, {291, 158}, {299, 140}, {318, 133}} {
			for i := 0; i < 5; i++ {
				dy := 8 + rng.IntN(16)
				DrawSegment(front, rpt.X+i, rpt.Y+dy, rpt.X+rng.IntN(17)-8, rpt.Y-3, MustHex(reedCols[rng.IntN(3)]), 1)
			}
		}
		return [3]*image.NRGBA{sky, world, front}
	}

	step := 33
	if shot == 0 || shot == 7 {
		step = 24
	}
	bgPal := [5]string{"#827487", "#a18599", "#9f7e9c", "#bd91ad", "#d4a0be"}
	for x := -16; x < 350; x += step {
		Tree(sky, x+rng.IntN(13), horizon+13+rng.IntN(11), 39+rng.IntN(28), uint64(rng.IntN(999)), bgPal)
	}
	FillPolygon(world, []Pt{{0, horizon + 21}, {75, horizon + 24}, {142, horizon + 11}, {219, horizon + 20}, {320, horizon + 14}, {320, 180}, {0, 180}}, MustHex("#777b76"))
	heights := []Pt{{0, 142}, {70, 143}, {137, 144}, {205, 142}, {263, 139}, {319, 138}}
	if shot == 4 || shot == 5 || shot == 6 {
		heights = []Pt{{0, 153}, {69, 149}, {127, 146}, {191, 142}, {245, 141}, {319, 132}}
	}
	pathPoly := make([]Pt, 0, len(heights)*2)
	for _, p := range heights {
		pathPoly = append(pathPoly, Pt{p.X, p.Y - 8})
	}
	for i := len(heights) - 1; i >= 0; i-- {
		pathPoly = append(pathPoly, Pt{heights[i].X, heights[i].Y + 12})
	}
	FillPolygon(world, pathPoly, MustHex("#c3a69b"))
	pathEdge := make([]Pt, len(heights))
	for i, p := range heights {
		pathEdge[i] = Pt{p.X, p.Y - 8}
	}
	DrawLine(world, pathEdge, MustHex("#d9b9a6"), 1)
	shifts := [4]int{-19, -11, 9, 15}
	for i := 0; i < 770; i++ {
		x := rng.IntN(320)
		y := horizon + 16 + rng.IntN(180-(horizon+16))
		px := GetPoint(world, x, y)
		if px.A == 0 {
			continue
		}
		sh := shifts[rng.IntN(4)]
		col := color.NRGBA{
			R: uint8(clampF(float64(int(px.R)+sh), 0, 255)),
			G: uint8(clampF(float64(int(px.G)+sh), 0, 255)),
			B: uint8(clampF(float64(int(px.B)+sh), 0, 255)),
			A: 255,
		}
		x2 := x + 1 + rng.IntN(4)
		if x2 > 319 {
			x2 = 319
		}
		DrawSegment(world, x, y, x2, y, col, 1)
	}
	if drawCreek && (shot == 1 || shot == 3) {
		FillPolygon(world, []Pt{{142, 103}, {159, 104}, {180, 131}, {201, 156}, {246, 179}, {136, 179}, {152, 150}, {154, 127}}, MustHex("#647b8d"))
		FillPolygon(world, []Pt{{146, 105}, {158, 107}, {176, 134}, {195, 155}, {233, 179}, {141, 179}, {155, 148}, {157, 126}}, MustHex("#8fa8af"))
		DrawLine(world, []Pt{{151, 109}, {163, 123}, {170, 144}, {185, 156}, {219, 177}}, MustHex("#bdd0c2"), 1)
		for _, s := range [][3]int{{151, 144, 10}, {172, 144, 10}, {193, 151, 10}, {214, 161, 8}} {
			x, y, w := s[0], s[1], s[2]
			FillPolygon(world, []Pt{{x - w, y}, {x - w + 2, y - 3}, {x + 3, y - 4}, {x + w, y - 1}, {x + w - 2, y + 2}, {x - 4, y + 3}}, MustHex("#746b7c"))
			DrawSegment(world, x-w+3, y-2, x+3, y-3, MustHex("#c1a8a8"), 1)
		}
	}
	if shot == 4 {
		for _, s := range []Pt{{109, 146}, {132, 144}, {155, 141}, {178, 138}, {201, 136}, {226, 134}} {
			FillPolygon(world, []Pt{{s.X - 13, s.Y + 1}, {s.X - 6, s.Y - 3}, {s.X + 9, s.Y - 4}, {s.X + 15, s.Y}, {s.X + 9, s.Y + 3}, {s.X - 10, s.Y + 4}}, MustHex("#a39697"))
			DrawLine(world, []Pt{{s.X - 12, s.Y + 2}, {s.X + 9, s.Y + 2}, {s.X + 14, s.Y}}, MustHex("#796e80"), 1)
			DrawSegment(world, s.X-9, s.Y-1, s.X+8, s.Y-3, MustHex("#d1b6a8"), 1)
			DrawSegment(world, s.X-10, s.Y+4, s.X+4, s.Y+3, MustHex("#918680"), 1)
		}
		for _, s := range []Pt{{36, 125}, {77, 127}, {100, 122}, {211, 118}, {236, 117}, {250, 111}} {
			FillPolygon(world, []Pt{{s.X - 11, s.Y}, {s.X - 7, s.Y - 6}, {s.X + 7, s.Y - 7}, {s.X + 12, s.Y - 2}, {s.X + 11, s.Y + 2}, {s.X + 1, s.Y + 5}}, MustHex("#817586"))
			DrawLine(world, []Pt{{s.X - 8, s.Y - 1}, {s.X - 5, s.Y - 5}, {s.X + 5, s.Y - 6}}, MustHex("#b1a497"), 1)
			DrawSegment(world, s.X+3, s.Y-4, s.X+8, s.Y-4, MustHex("#8d9181"), 1)
		}
	}
	near := [8][][3]int{
		{{16, 136, 111}, {296, 132, 93}},
		{{6, 138, 98}, {294, 124, 76}},
		nil,
		{{31, 133, 77}, {285, 132, 85}},
		{{4, 135, 118}, {261, 125, 91}},
		{{5, 130, 109}, {291, 130, 94}},
		{{6, 130, 110}, {291, 130, 94}},
		{{19, 139, 106}, {290, 131, 102}, {244, 125, 72}},
	}
	fgPal := [5]string{"#625064", "#9c7581", "#a2708d", "#cd91af", "#f0b0c4"}
	for i, tr := range near[shot%8] {
		Tree(world, tr[0], tr[1], tr[2], uint64(40+shot+i), fgPal)
	}
	grassCols := [3]string{"#66677b", "#7b7381", "#687775"}
	for x := 0; x < 320; x++ {
		h := 4 + int(4*math.Sin(float64(x)/10)) + int(4*math.Cos(float64(x)/18))
		if x < 50 || x > 265 {
			h += 4
		}
		if h < 2 {
			h = 2
		}
		y := 180 - h
		DrawSegment(front, x, y, x, 179, MustHex("#565268"), 1)
		if x%3 == 0 {
			DrawSegment(front, x, y, x+1, y-2-rng.IntN(7), MustHex(grassCols[rng.IntN(3)]), 1)
		}
		if x%11 == 0 {
			Flower(front, x+1, y-1, "")
		}
	}
	return [3]*image.NRGBA{sky, world, front}
}

// GustLevel returns the normalized wind gust intensity for shot at time t.
func GustLevel(shot int, t float64) float64 {
	peaks := map[int][]float64{
		0: {5.42},
		1: {1.38, 3.35},
		3: {2.42},
		5: {6.43},
		6: {1.03, 2.58, 4.3},
		7: {1.1},
	}
	var best float64
	for _, p := range peaks[shot] {
		u := (t - p) / 0.49
		v := math.Exp(-u * u)
		if v > best {
			best = v
		}
	}
	return best
}

// RecutBranch draws the peach branch / blossom in shots 5..7.
func RecutBranch(img *image.NRGBA, shot int, t float64) {
	x, y, h := 179, 142, 58.0
	if shot == 5 || shot == 6 {
		x, y, h = 191, 145, 63.0
	}
	s := h / 63.0
	coords := []Pt{{0, 0}, {2, -14}, {3, -30}, {7, -48}, {5, -63}}
	stem := make([]Pt, len(coords))
	for i, c := range coords {
		stem[i] = Pt{x + c.X, y + int(math.Round(float64(c.Y)*s))}
	}
	DrawLine(img, stem, MustHex("#82616d"), 3)
	twigs := []Pt{{-18, -39}, {-14, -49}, {-7, -42}, {22, -51}, {24, -36}, {17, -13}, {5, -63}, {9, -54}, {-5, -27}}
	blossoms := [4]string{"#ffe0cf", "#fac0c5", "#ffd3d0", "#bc7e9e"}
	for i, tw := range twigs {
		k := int(math.Round(float64(y) + float64(tw.Y)*s))
		if k < 7 {
			k = 7
		}
		yy := k + 16
		if yy > y-5 {
			yy = y - 5
		}
		DrawLine(img, []Pt{{x + 3, yy}, {x + tw.X/2, k + 8}, {x + tw.X, k}}, MustHex("#ad7d84"), 1)
		reveal := (t - 6.05) - float64(i)*0.13
		if shot == 7 {
			reveal = t + 0.7 - float64(i)*0.24
		}
		if shot >= 6 && reveal > 0 {
			rad := 2 + int(math.Round(10*Ease(reveal/1.6)))
			FillEllipse(img, x+tw.X-rad, k-rad/2, x+tw.X+rad, k+rad/2, MustHex("#d990ad"), nil)
			rng := rand.New(rand.NewPCG(uint64(330+i), 0))
			for j := 0; j < 32; j++ {
				a := rng.IntN(2*rad+1) - rad
				b := rng.IntN(rad+1) - rad/2
				if a*a+4*b*b <= rad*rad {
					SetPoint(img, x+tw.X+a, k+b, MustHex(blossoms[rng.IntN(4)]))
				}
			}
			Flower(img, x+tw.X, k, "")
		}
	}
	DrawSegment(img, x-5, y+2, x+6, y, MustHex("#776975"), 1)
}

// RecutWater draws creek glints, splash arcs, or the branch overlay.
func RecutWater(shot, ticks int, t float64) *image.NRGBA {
	img := NewRGBA(RecutSize.X, RecutSize.Y)
	rng := rand.New(rand.NewPCG(1811, 0))
	if shot == 1 || shot == 2 || shot == 3 {
		count := 18
		if shot == 2 {
			count = 45
		}
		glints := [3]string{"#afc8bc", "#c6d5c4", "#859fab"}
		for i := 0; i < count; i++ {
			a := 13 + rng.IntN(295)
			b := 37 + rng.IntN(142)
			y := (b+ticks/(4+i%4))%75 + 103
			x := 154 + int(math.Max(0, float64(y-124))*0.8) + a%19
			if shot == 2 {
				x = (a + ticks/(3+i%3)) % 320
			}
			DrawSegment(img, x, y, x+2+rng.IntN(6), y, MustHex(glints[i%3]), 1)
		}
		if shot == 3 {
			for _, sp := range []struct {
				cue float64
				p   Pt
			}{{2.24, Pt{149, 145}}, {3.84, Pt{192, 147}}} {
				dt := t - sp.cue
				if dt >= 0 && dt < 0.65 {
					step := int(math.Round(dt * 17))
					DrawArc(img, sp.p.X-4-step, sp.p.Y-2-step/3, sp.p.X+4+step, sp.p.Y+2+step/3, 0, 160, MustHex("#e0ebd0"))
					for i := 0; i < 6; i++ {
						px := sp.p.X + int(math.Round(float64(i-3)*dt*11))
						py := sp.p.Y + int(math.Round(-15*dt+30*dt*dt)) - (i % 3)
						SetPoint(img, px, py, MustHex("#d9e9da"))
					}
				}
			}
		}
	}
	if shot >= 5 {
		RecutBranch(img, shot, t)
	}
	return img
}

// RecutAir draws drifting petals and wind streaks for the recut.
func RecutAir(shot, ticks int, t float64) *image.NRGBA {
	img := NewRGBA(RecutSize.X, RecutSize.Y)
	rng := rand.New(rand.NewPCG(uint64(50+shot), 0))
	gust := GustLevel(shot, t)
	count := 25
	if shot >= 6 {
		count = 43
	}
	cols := [4]string{"#f3a7be", "#fac6c5", "#f2d3be", "#dc99b1"}
	for i := 0; i < count; i++ {
		x := (rng.IntN(330)+ticks*(1+i%2)/2+int(math.Round(float64(i%7)*gust*1.7)))%336 - 8
		y := 7 + (rng.IntN(78)+ticks/(3+i%4)+int(math.Round(6*math.Sin(t*0.9+float64(i)))))%78
		col := MustHex(cols[i%4])
		DrawSegment(img, x, y, x+1+(ticks/3+i)%3, y-(i%2), col, 1)
		if i%3 == 0 {
			SetPoint(img, x+1, y+1, col)
		}
	}
	if gust > 0.35 {
		gCols := [3]string{"#e8d5d4", "#dac8d2", "#f0ddd4"}
		for i := 0; i < 10; i++ {
			x := (ticks*12+i*67)%350 - 25
			y := (i*41+ticks/2)%67 + 14
			DrawSegment(img, x, y, x+4+int(math.Round(gust*10)), y-1, MustHex(gCols[i%3]), 1)
		}
	}
	return img
}

// Amber draws the glowing amber peach seed at (x, y).
func Amber(img *image.NRGBA, x, y float64, t float64, bright bool) {
	ix, iy := int(math.Round(x)), int(math.Round(y))
	FillPolygon(img, []Pt{{ix - 4, iy - 1}, {ix - 1, iy - 3}, {ix + 4, iy - 2}, {ix + 2, iy + 2}, {ix - 1, iy + 3}, {ix - 3, iy + 1}}, MustHex("#9d5b5d"))
	FillPolygon(img, []Pt{{ix - 3, iy - 1}, {ix - 1, iy - 2}, {ix + 3, iy - 2}, {ix + 1, iy + 1}, {ix - 1, iy + 2}}, MustHex("#efac65"))
	DrawSegment(img, ix-2, iy, ix+1, iy-1, MustHex("#ffe1a0"), 1)
	if bright {
		z := int(t*14) % 5
		SetPoint(img, ix-5-z, iy+1+z%3, MustHex("#ffe7ac"))
		SetPoint(img, ix+2+z, iy-3-z%2, MustHex("#ffdcaf"))
	}
}

// CelRef represents a saved deduplicated cel JSON reference.
type CelRef struct {
	PNG string `json:"png"`
	At  [2]int `json:"at"`
}

// Project saves deduplicated cropped PNG cels under root/cels/.
type Project struct {
	Root string
	seen map[string]bool
}

// NewProject creates a Project rooted at outputDir.
func NewProject(outputDir string) (*Project, error) {
	if err := os.MkdirAll(filepath.Join(outputDir, "cels"), 0o755); err != nil {
		return nil, err
	}
	return &Project{Root: outputDir, seen: make(map[string]bool)}, nil
}

// Cel crops img to its non-transparent bbox, saves it under cels/<sha256>.png, and returns its ref.
func (p *Project) Cel(img *image.NRGBA, at Pt) *CelRef {
	box, ok := GetBBox(img)
	if !ok {
		return nil
	}
	cell := Crop(img, box)
	digest := ImageSHA256(cell, true, 24)
	rel := "cels/" + digest + ".png"
	if !p.seen[rel] {
		full := filepath.Join(p.Root, rel)
		if _, err := os.Stat(full); err != nil {
			_ = SavePNG(full, cell)
		}
		p.seen[rel] = true
	}
	return &CelRef{PNG: rel, At: [2]int{at.X + box.Min.X, at.Y + box.Min.Y}}
}

// ActorCels scales and saves each layer cel of a sprite frame.
func ActorCels(sprite ActorFrame, x, y, scale float64, anchor, native Pt, proj *Project) map[string]*CelRef {
	refs := make(map[string]*CelRef)
	tw := int(math.Round(float64(native.X) * scale))
	th := int(math.Round(float64(native.Y) * scale))
	pos := Pt{
		X: int(math.Round(x)) - int(math.Round(float64(anchor.X)*float64(tw)/float64(native.X))),
		Y: int(math.Round(y)) - int(math.Round(float64(anchor.Y)*float64(th)/float64(native.Y))),
	}
	for layer, cp := range sprite {
		if layer == "花瓣" || cp.Img == nil {
			continue
		}
		if _, ok := GetBBox(cp.Img); !ok {
			continue
		}
		aligned := NewRGBA(native.X, native.Y)
		Composite(aligned, cp.Img, cp.At.X, cp.At.Y)
		scaled := ResizeNearest(aligned, tw, th)
		if ref := proj.Cel(scaled, pos); ref != nil {
			refs[layer] = ref
		}
	}
	return refs
}

// StoryStage computes actor pose and floating petal position for the 3-shot story.
func StoryStage(shot int, t float64, walk, jump, cheer []ActorFrame) (ActorFrame, float64, float64, float64, float64) {
	rest := walk[0]
	if shot == 0 {
		x := Lerp(56, 106, Ease((t-1)/4.5)) + 64*Ease((t-10)/6)
		moving := (t > 1 && t < 5.5) || (t > 10 && t < 16)
		pose := rest
		if moving && len(walk) > 1 {
			pose = walk[1+int(t*9)%(len(walk)-1)]
		}
		px := Lerp(83, 238, Ease((t-5)/11))
		py := 40 + 15*math.Sin(t*0.52) + 4*math.Sin(t*2)
		return pose, x, 124, px, py
	}
	if shot == 1 {
		x := Lerp(43, 105, Ease(t/6.5)) + 57*Ease((t-7.8)/1.65) + 55*Ease((t-12)/6)
		pose := rest
		if t > 7.65 && t < 9.7 && len(jump) > 0 {
			idx := int((t - 7.65) * float64(len(jump)) / 2.05)
			if idx >= len(jump) {
				idx = len(jump) - 1
			}
			pose = jump[idx]
		} else if (t < 6.5 || (t > 12 && t < 18)) && len(walk) > 1 {
			pose = walk[1+int(t*9)%(len(walk)-1)]
		}
		px := Lerp(74, 241, Ease(t/18))
		py := 49 + 9*math.Sin(t*0.65) + 3*math.Sin(t*2.7)
		return pose, x, 124, px, py
	}
	x := Lerp(56, 128, Ease(t/7.5))
	pose := rest
	if t < 7.5 && len(walk) > 1 {
		pose = walk[1+int(t*8)%(len(walk)-1)]
	}
	if t > 11.4 && t < 14.4 && len(cheer) > 0 {
		idx := int((t - 11.4) * float64(len(cheer)) / 3.0)
		if idx >= len(cheer) {
			idx = len(cheer) - 1
		}
		pose = cheer[idx]
	}
	px := Lerp(84, 165, Ease((t-1)/12.6))
	py := Lerp(55, 70, Ease((t-7)/6.6)) + 6*math.Sin(t*1.1)*(1-Ease((t-10)/3))
	return pose, x, 124, px, py
}

// SceneJSON is the serialized scene timeline manifest.
type SceneJSON struct {
	Format     string                        `json:"format"`
	Size       [2]int                        `json:"size"`
	Layers     []string                      `json:"layers"`
	Poses      map[string]map[string]*CelRef `json:"poses"`
	Actions    []SceneAction                 `json:"actions"`
	Soundtrack string                        `json:"soundtrack,omitempty"`
}

// SceneAction is a named shot action sequence.
type SceneAction struct {
	Name   string           `json:"name"`
	Loop   bool             `json:"loop"`
	Frames []SceneActionRef `json:"frames"`
}

// SceneActionRef points to a pose frame and its duration in ms.
type SceneActionRef struct {
	Pose       string `json:"pose"`
	DurationMS int    `json:"duration_ms"`
}

func syntheticActorClips() (map[string]Pt, map[string][]ActorFrame) {
	body, eyes := syntheticPeachSprite()
	legs, shoes, trunk, sleeves, tails, _ := separatedFromImages(body, eyes)
	walkFrames := make([]ActorFrame, 0, 9)
	walkFrames = append(walkFrames, ActorFrame{
		"左腿": {Img: Place(legs[0], Pt{}), At: Pt{}},
		"右腿": {Img: Place(legs[1], Pt{}), At: Pt{}},
		"左鞋": {Img: Place(shoes[0], Pt{}), At: Pt{}},
		"右鞋": {Img: Place(shoes[1], Pt{}), At: Pt{}},
		"头发、脸与衣裙": {Img: Place(trunk, Pt{}), At: Pt{}},
		"左袖与手": {Img: Place(sleeves[0], Pt{}), At: Pt{}},
		"右袖与手": {Img: Place(sleeves[1], Pt{}), At: Pt{}},
		"双眼": {Img: Place(eyes, Pt{}), At: Pt{}},
	})
	for _, st := range WalkSteps {
		lLeg, lShoe := PlantedLeg(legs[0], shoes[0], st.Left.X, st.Left.Y, st.RootY)
		rLeg, rShoe := PlantedLeg(legs[1], shoes[1], st.Right.X, st.Right.Y, st.RootY)
		_ = tails
		walkFrames = append(walkFrames, ActorFrame{
			"左腿": {Img: Place(lLeg, Pt{}), At: Pt{}},
			"右腿": {Img: Place(rLeg, Pt{}), At: Pt{}},
			"左鞋": {Img: Place(lShoe, Pt{}), At: Pt{}},
			"右鞋": {Img: Place(rShoe, Pt{}), At: Pt{}},
			"头发、脸与衣裙": {Img: Place(trunk, Pt{0, st.RootY}), At: Pt{}},
			"左袖与手": {Img: Place(sleeves[0], Pt{0, st.RootY}), At: Pt{}},
			"右袖与手": {Img: Place(sleeves[1], Pt{0, st.RootY}), At: Pt{}},
			"双眼": {Img: Place(eyes, Pt{0, st.RootY}), At: Pt{}},
		})
	}
	jumpFrames := make([]ActorFrame, len(JumpSchedule))
	for i, jp := range JumpSchedule {
		lLeg, lShoe := PlantedLeg(legs[0], shoes[0], jp.Left.X, jp.Left.Y, jp.BodyY)
		rLeg, rShoe := PlantedLeg(legs[1], shoes[1], jp.Right.X, jp.Right.Y, jp.BodyY)
		jumpFrames[i] = ActorFrame{
			"左腿": {Img: Place(lLeg, Pt{}), At: Pt{}},
			"右腿": {Img: Place(rLeg, Pt{}), At: Pt{}},
			"左鞋": {Img: Place(lShoe, Pt{}), At: Pt{}},
			"右鞋": {Img: Place(rShoe, Pt{}), At: Pt{}},
			"头发、脸与衣裙": {Img: Place(trunk, Pt{0, jp.BodyY}), At: Pt{}},
			"左袖与手": {Img: Place(sleeves[0], Pt{0, jp.BodyY}), At: Pt{}},
			"右袖与手": {Img: Place(sleeves[1], Pt{0, jp.BodyY}), At: Pt{}},
			"双眼": {Img: Place(eyes, Pt{0, jp.BodyY}), At: Pt{}},
		}
	}
	cheerFrames := make([]ActorFrame, 12)
	for i := range cheerFrames {
		dy := 0
		if i == 8 || i == 9 {
			dy = -2
		}
		// Ensure a bright palm pixel exists on 右手 for polish palm tracking.
		palm := NewRGBA(ChibiSize.X, ChibiSize.Y)
		Composite(palm, Place(sleeves[1], Pt{0, dy}), 0, 0)
		FillRect(palm, 37+ChibiOrigin.X, 46+ChibiOrigin.Y+dy, 39+ChibiOrigin.X, 48+ChibiOrigin.Y+dy, MustHex("#ffe0d0"))
		cheerFrames[i] = ActorFrame{
			"左腿": {Img: Place(legs[0], Pt{0, dy}), At: Pt{}},
			"右腿": {Img: Place(legs[1], Pt{0, dy}), At: Pt{}},
			"左鞋": {Img: Place(shoes[0], Pt{0, dy}), At: Pt{}},
			"右鞋": {Img: Place(shoes[1], Pt{0, dy}), At: Pt{}},
			"头发、脸与衣裙": {Img: Place(trunk, Pt{0, dy}), At: Pt{}},
			"右手": {Img: palm, At: Pt{}},
			"双眼": {Img: Place(eyes, Pt{0, dy}), At: Pt{}},
		}
	}
	sizes := map[string]Pt{"walk": ChibiSize, "jump": ChibiSize, "cheer": ChibiSize}
	clips := map[string][]ActorFrame{"walk": walkFrames, "jump": jumpFrames, "cheer": cheerFrames}
	return sizes, clips
}

func loadActorClips(inputDir string) (map[string]Pt, map[string][]ActorFrame, error) {
	if inputDir == "" {
		s, c := syntheticActorClips()
		return s, c, nil
	}
	folders := map[string]string{
		"walk":  "peach-fairy-walk",
		"jump":  "peach-fairy-jump",
		"cheer": "live-cheer-v4",
	}
	sizes := make(map[string]Pt, 3)
	clips := make(map[string][]ActorFrame, 3)
	for key, folder := range folders {
		matches, err := filepath.Glob(filepath.Join(inputDir, folder, "*.aseprite"))
		if err != nil || len(matches) == 0 {
			return nil, nil, fmt.Errorf("no .aseprite found in %s/%s", inputDir, folder)
		}
		sz, frames, err := ReadActor(matches[0])
		if err != nil {
			return nil, nil, err
		}
		sizes[key] = sz
		clips[key] = frames
	}
	return sizes, clips, nil
}

func clipAnchor(size Pt, frames []ActorFrame) Pt {
	soles := 0
	for name, cp := range frames[0] {
		if strings.Contains(name, "鞋") || strings.Contains(name, "腿") {
			if box, ok := GetBBox(cp.Img); ok {
				b := cp.At.Y + box.Max.Y
				if b > soles {
					soles = b
				}
			}
		}
	}
	if soles == 0 {
		soles = size.Y
	}
	return Pt{size.X / 2, soles}
}

// GeneratePeachStoryFrom builds the 3-shot pixel short into outDir from Aseprite clips in inputDir (or synthetic if empty).
func GeneratePeachStoryFrom(inputDir, outDir string) error {
	proj, err := NewProject(outDir)
	if err != nil {
		return err
	}
	sizes, clips, err := loadActorClips(inputDir)
	if err != nil {
		return err
	}
	anchors := make(map[string]Pt, 3)
	for k := range clips {
		anchors[k] = clipAnchor(sizes[k], clips[k])
	}
	seenParts := make(map[string]bool)
	var actorNames []string
	for _, k := range []string{"walk", "jump", "cheer"} {
		for _, frame := range clips[k] {
			for name := range frame {
				if name != "花瓣" && !seenParts[name] {
					seenParts[name] = true
					actorNames = append(actorNames, name)
				}
			}
		}
	}
	layers := make([]string, 0, len(StorySetLayers)+len(actorNames)+len(StoryEffectLayers))
	layers = append(layers, StorySetLayers...)
	layers = append(layers, actorNames...)
	layers = append(layers, StoryEffectLayers...)

	title := NewRGBA(StorySize.X, StorySize.Y)
	stroke := MustHex("#775e78")
	DrawBitmapTitle(title, 176, 98, "拾春", MustHex("#fff1d8"), &stroke, 1)
	DrawSegment(title, 177, 121, 212, 121, MustHex("#f1bec1"), 1)
	intro := proj.Cel(title, Pt{})

	rawSets := PaintSets()
	var sets [3][3]*CelRef
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			sets[i][j] = proj.Cel(rawSets[i][j], Pt{})
		}
	}

	poses := make(map[string]map[string]*CelRef)
	chapters := make([]SceneAction, 0, len(StoryChapters))
	for shot, ch := range StoryChapters {
		action := SceneAction{Name: ch.Name, Loop: false, Frames: make([]SceneActionRef, 0, ch.Frames)}
		for tick := 0; tick < ch.Frames; tick++ {
			t := float64(tick*StoryStep) / 1000.0
			pose, x, y, px, py := StoryStage(shot, t, clips["walk"], clips["jump"], clips["cheer"])
			refs := map[string]*CelRef{
				"远景":    sets[shot][0],
				"树木与地面": sets[shot][1],
				"近景":    sets[shot][2],
			}
			extra := NewRGBA(StorySize.X, StorySize.Y)
			if shot == 1 {
				rc := [3]string{"#b8c9bb", "#bed8d0", "#8399a8"}
				for i := 0; i < 7; i++ {
					ry := 106 + (tick+4*i)%35
					rx := 129 + int(math.Round(float64(ry-106)*0.53)) + (i%3)*3
					DrawSegment(extra, rx, ry, rx+2+i%4, ry, MustHex(rc[i%3]), 1)
				}
			}
			if shot == 2 {
				Composite(extra, Sapling(t), 0, 0)
			}
			if ref := proj.Cel(extra, Pt{}); ref != nil {
				refs["水纹与花枝"] = ref
			}
			shadow := NewRGBA(30, 5)
			FillEllipse(shadow, 0, 0, 29, 4, MustHex("#8a717b"), nil)
			refs["足底阴影"] = proj.Cel(shadow, Pt{int(math.Round(x)) - 15, int(math.Round(y)) - 3})
			anc := anchors["walk"]
			for layer, cp := range pose {
				if layer != "花瓣" {
					if ref := proj.Cel(cp.Img, Pt{int(math.Round(x)) - anc.X + cp.At.X, int(math.Round(y)) - anc.Y + cp.At.Y}); ref != nil {
						refs[layer] = ref
					}
				}
			}
			effect := NewRGBA(StorySize.X, StorySize.Y)
			if (shot != 0 || t > 4.4) && (shot != 2 || t < 16) {
				fx, fy := int(math.Round(px)), int(math.Round(py))
				Flower(effect, fx, fy, "")
				DrawSegment(effect, fx-2, fy, fx-1, fy-1, MustHex("#ffe0cb"), 1)
				SetPoint(effect, fx+1, fy+1, MustHex("#e49abb"))
				phase := tick % 9
				SetPoint(effect, fx-2-phase%4, fy+1+phase%3, MustHex("#fff0cd"))
				if phase < 6 {
					SetPoint(effect, fx+3, fy-3, MustHex("#fff0cd"))
				}
				if shot == 2 && t >= 13.4 {
					for r := 0; r < 4; r++ {
						ang := (float64(tick)/8.0 + float64(r)) * 1.2
						dist := (t-13)*5 + float64(r)
						SetPoint(effect, fx+int(math.Round(math.Cos(ang)*dist)), fy+int(math.Round(math.Sin(ang)*dist)), MustHex("#fff0cd"))
					}
				}
			}
			if ref := proj.Cel(effect, Pt{}); ref != nil {
				refs["主花瓣"] = ref
			}
			refs["漂落的花瓣"] = proj.Cel(Wind(shot, tick), Pt{})
			if shot == 0 && tick < 48 {
				refs["片名"] = intro
			}
			frameName := fmt.Sprintf("s%d-%03d", shot+1, tick)
			poses[frameName] = refs
			action.Frames = append(action.Frames, SceneActionRef{Pose: frameName, DurationMS: StoryStep})
		}
		chapters = append(chapters, action)
	}
	doc := SceneJSON{
		Format:  "dezirobroso-pixel-scene-v1",
		Size:    [2]int{StorySize.X, StorySize.Y},
		Layers:  layers,
		Poses:   poses,
		Actions: chapters,
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "拾春.scene.json"), raw, 0o644)
}

// GeneratePeachStory builds the 3-shot pixel short into outDir using built-in actor clips.
func GeneratePeachStory(outDir string) error {
	return GeneratePeachStoryFrom("", outDir)
}

// RecutTake returns (hasActor, mode, phase, x, y, scale, hasSeed, seedX, seedY) for a recut shot.
func RecutTake(shot int, t float64) (bool, string, float64, float64, float64, float64, bool, float64, float64) {
	switch shot {
	case 0:
		x := Transit(t, 0.25, 4.35, 48, 192)
		move := t >= 0.25 && t < 4.35
		px := x + 12
		py := 126.0
		if t >= 5.04 {
			px = Transit(t, 5.04, 6.4, 204, 306)
			py = 125 - 23*math.Sin((t-5.04)*1.2)
		}
		mode := "rest"
		if move {
			mode = "walk"
		} else if t > 4.8 {
			mode = "reach"
		}
		return true, mode, t - 0.25, x, 145, 0.57, true, px, py
	case 1:
		x := Transit(t, 1.15, 3.72, 65, 140)
		px := Transit(t, 0, 4.1, 85, 194)
		py := 84 + 51*Ease((t-1.4)/2.55) + 7*math.Sin(t*5)*(1-Ease((t-2.7)/1.2))
		mode := "brace"
		if t < 1.15 {
			mode = "reach"
		} else if t < 3.72 {
			mode = "walk"
		}
		return true, mode, t - 1.15, x, 144, 0.83, true, px, py
	case 2:
		f := 18 + 9*Ease(t/3)
		return false, "", 0, 0, 0, 0, true, 166 + f*math.Sin(t*2) + 2*t, 118 + 11*math.Cos(t*2)
	case 3:
		x := Transit(t, 0.15, 1.95, 64, 137) + Transit(t, 2.72, 3.70, 0, 58) + Transit(t, 4.32, 6.85, 0, 93)
		mode, phase := "walk", t-0.15
		if t >= 2.51 && t < 3.91 {
			mode, phase = "jump", (t-2.51)/1.4
		} else if t >= 1.95 && t < 2.51 {
			mode, phase = "brace", 0
		} else if t >= 3.91 && t < 4.32 {
			mode, phase = "reach", 0
		} else if t >= 2 {
			phase = t - 4.32
		}
		sx, sy := x+16, 129.0
		if t < 3.87 {
			sx = 193 + math.Round(8*math.Sin(t*3))
			sy = 136 + math.Round(3*math.Sin(t*5))
		}
		return true, mode, phase, x, 146, 0.67, true, sx, sy
	case 4:
		x := Transit(t, 0.3, 5.65, 30, 250)
		y := 151 - math.Round((x-30)/23)
		mode := "look"
		if t > 0.3 && t < 5.65 {
			mode = "walk"
		}
		return true, mode, t - 0.3, x, y, 0.53, true, x + 12, y - 15
	case 5:
		x := Transit(t, 0.1, 3.24, 67, 158)
		mode := "brace"
		if t < 3.24 {
			mode = "walk"
		} else if t < 4.52 {
			mode = "reach"
		}
		sx := Transit(t, 3.2, 5.35, x+16, 189)
		sy := Transit(t, 4.1, 5.5, 126, 143)
		return true, mode, t - 0.1, x, 146, 0.78, true, sx, sy
	case 6:
		x := 171 + Transit(t, 5.88, 7.45, 0, -41)
		mode := "rest"
		if t < 3.75 {
			mode = "brace"
		} else if t < 6.0 {
			mode = "reach"
		} else if t < 7.55 {
			mode = "walk"
		}
		hasSeed := t < 6.15
		px := 188 + 12*math.Sin(t*6)*GustLevel(shot, t)
		py := 143 - 13*GustLevel(shot, t)
		return true, mode, t - 5.88, x, 145, 0.85, hasSeed, px, py
	default:
		if t >= 9.7 {
			return false, "", 0, 0, 0, 0, false, 0, 0
		}
		x := Transit(t, 4.1, 9.7, 156, 304)
		mode := "rest"
		if t < 1.28 {
			mode = "look"
		} else if t < 3.4 {
			mode = "reach"
		} else if t > 4.1 && t < 9.7 {
			mode = "walk"
		}
		return true, mode, t - 4.1, x, 141, 0.47, false, 0, 0
	}
}

// GeneratePeachStoryRecutFrom builds the 8-shot recut and WAV soundtrack into outDir.
func GeneratePeachStoryRecutFrom(inputDir, outDir string) error {
	proj, err := NewProject(outDir)
	if err != nil {
		return err
	}
	sizes, clips, err := loadActorClips(inputDir)
	if err != nil {
		return err
	}
	anchors := make(map[string]Pt, 3)
	for k := range clips {
		anchors[k] = clipAnchor(sizes[k], clips[k])
	}
	seen := make(map[string]bool)
	var parts []string
	for _, k := range []string{"walk", "jump", "cheer"} {
		for _, frame := range clips[k] {
			for name := range frame {
				if name != "花瓣" && !seen[name] {
					seen[name] = true
					parts = append(parts, name)
				}
			}
		}
	}
	layers := make([]string, 0, len(RecutBehind)+len(parts)+len(RecutInFront))
	layers = append(layers, RecutBehind...)
	layers = append(layers, parts...)
	layers = append(layers, RecutInFront...)

	title := NewRGBA(RecutSize.X, RecutSize.Y)
	stroke := MustHex("#765b78")
	DrawBitmapTitle(title, 236, 102, "拾春", MustHex("#fff0d6"), &stroke, 1)
	DrawSegment(title, 238, 132, 282, 132, MustHex("#e6afb6"), 1)
	titleRef := proj.Cel(title, Pt{})

	manifest := SceneJSON{
		Format:     "dezirobroso-pixel-scene-v1",
		Size:       [2]int{RecutSize.X, RecutSize.Y},
		Layers:     layers,
		Poses:      make(map[string]map[string]*CelRef),
		Actions:    make([]SceneAction, 0, len(Shots)),
		Soundtrack: "拾春-声音.wav",
	}

	var footfalls []Footstep
	timeMS := 0
	for shot, sh := range Shots {
		raw := GroundSet(shot, true)
		sky := proj.Cel(raw[0], Pt{})
		world := proj.Cel(raw[1], Pt{})
		front := proj.Cel(raw[2], Pt{})
		action := SceneAction{Name: sh.Name, Loop: false, Frames: make([]SceneActionRef, 0, sh.Frames)}
		lastStep := -1
		for i := 0; i < sh.Frames; i++ {
			t := float64(i*RecutStep) / 1000.0
			hasActor, mode, phase, x, y, scale, hasSeed, sx, sy := RecutTake(shot, t)
			refs := map[string]*CelRef{
				RecutBehind[0]:  sky,
				RecutBehind[1]:  world,
				RecutInFront[2]: front,
			}
			if hasActor {
				var clip string
				var idx int
				if mode == "walk" {
					k := int(math.Max(0, phase*13)) % 8
					clip = "walk"
					idx = 1 + k
					if (k == 0 || k == 4) && lastStep != k {
						footfalls = append(footfalls, Footstep{At: float64(timeMS) / 1000.0, Pan: 2*x/320 - 1, Shot: shot})
					}
					lastStep = k
				} else {
					lastStep = -1
					switch mode {
					case "jump":
						clip = "jump"
						idx = int(math.Max(0, phase) * float64(len(clips["jump"])))
					case "brace":
						clip = "jump"
						if GustLevel(shot, t) > 0.36 {
							idx = 2
						} else {
							idx = 1
						}
					case "reach":
						clip = "cheer"
						idx = 11 + int(math.Round(13*Ease(math.Mod(t, 1.2)/0.75)))
					case "look":
						clip = "cheer"
						if i%41 == 16 || i%41 == 17 {
							idx = 5
						} else {
							idx = 1
						}
					default:
						clip, idx = "walk", 0
					}
				}
				if idx >= len(clips[clip]) {
					idx = len(clips[clip]) - 1
				}
				pose := clips[clip][idx]
				sw := int(math.Round(30 * scale))
				if sw < 8 {
					sw = 8
				}
				shadow := NewRGBA(sw, 5)
				FillEllipse(shadow, 0, 1, sw-1, 4, MustHex("#927980"), nil)
				refs[RecutBehind[3]] = proj.Cel(shadow, Pt{int(math.Round(x)) - sw/2, int(math.Round(y)) - 2})
				for layer, ref := range ActorCels(pose, x, y, scale, anchors[clip], sizes[clip], proj) {
					refs[layer] = ref
				}
			}
			effect := NewRGBA(RecutSize.X, RecutSize.Y)
			if hasSeed {
				Amber(effect, sx, sy, t, true)
			}
			if shot == 6 && t > 5.8 && t < 7.2 {
				cx, cy := 191.0, 137.0
				for j := 0; j < 14; j++ {
					ph := float64(j)/3.0 + t*0.9
					r := 10 + (t-5.8)*16 + float64(j%4)
					SetPoint(effect, int(math.Round(cx+math.Cos(ph)*r)), int(math.Round(cy-1.1*r+5*math.Sin(ph))), MustHex("#ffe2ab"))
				}
			}
			if ref := proj.Cel(effect, Pt{}); ref != nil {
				refs[RecutInFront[0]] = ref
			}
			if ref := proj.Cel(RecutWater(shot, i, t), Pt{}); ref != nil {
				refs[RecutBehind[2]] = ref
			}
			if ref := proj.Cel(RecutAir(shot, i, t), Pt{}); ref != nil {
				refs[RecutInFront[1]] = ref
			}
			if shot == 0 && i >= 8 && i < 43 && titleRef != nil {
				refs[RecutInFront[3]] = titleRef
			}
			filtered := make(map[string]*CelRef, len(refs))
			for k, v := range refs {
				if v != nil {
					filtered[k] = v
				}
			}
			key := fmt.Sprintf("shot-%02d-%03d", shot+1, i)
			manifest.Poses[key] = filtered
			action.Frames = append(action.Frames, SceneActionRef{Pose: key, DurationMS: RecutStep})
			timeMS += RecutStep
		}
		manifest.Actions = append(manifest.Actions, action)
	}

	durations := make([]float64, len(Shots))
	for i, sh := range Shots {
		durations[i] = float64(sh.Frames*RecutStep) / 1000.0
	}
	if err := Soundtrack(filepath.Join(outDir, manifest.Soundtrack), durations, footfalls, DefaultSoundOptions()); err != nil {
		return err
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "拾春-修订版.scene.json"), raw, 0o644)
}

// GeneratePeachStoryRecut builds the 8-shot recut into outDir using built-in actor clips.
func GeneratePeachStoryRecut(outDir string) error {
	return GeneratePeachStoryRecutFrom("", outDir)
}

// SunlitSet applies the warm sunlit grade from peach_story_polish.py to GroundSet(shot, false).
func SunlitSet(shot int) [3]*image.NRGBA {
	source := GroundSet(shot, false)
	var out [3]*image.NRGBA
	for plane, img := range source {
		dst := CloneNRGBA(img)
		lift := [3]int{23, 30, 32}
		if plane == 2 {
			lift = [3]int{12, 13, 14}
		} else if shot == 6 {
			lift = [3]int{18, 21, 22}
		}
		w, h := dst.Rect.Dx(), dst.Rect.Dy()
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				p := GetPoint(dst, x, y)
				if p.A == 0 {
					continue
				}
				r, g, b := int(p.R), int(p.G), int(p.B)
				gr := r + int(math.Round((1-float64(r)/255)*float64(lift[0])))
				gg := g + int(math.Round((1-float64(g)/255)*float64(lift[1])))
				gb := b + int(math.Round((1-float64(b)/255)*float64(lift[2])))
				if plane == 1 {
					if g-r == 4 && b-r == -1 {
						gr, gg, gb = r+34, g+49, b+29
					}
					if g-r > 12 && b >= r && (shot == 1 || shot == 2 || shot == 3) {
						gr, gg, gb = r+12, g+25, b+27
					}
					if r-g == 26 && g-b == 11 {
						gr, gg, gb = r+24, g+25, b+13
					}
				}
				SetPoint(dst, x, y, color.NRGBA{
					R: uint8(clampF(float64(gr), 0, 255)),
					G: uint8(clampF(float64(gg), 0, 255)),
					B: uint8(clampF(float64(gb), 0, 255)),
					A: p.A,
				})
			}
		}
		out[plane] = dst
	}
	return out
}

// CameraPosition converts world coordinates to screen coordinates for shot.
func CameraPosition(shot int, world PtF) PtF {
	cam := PolishCameras[shot]
	return PtF{(world.X - cam.Left) * cam.Zoom, (world.Y - cam.Top) * cam.Zoom}
}

// GroundPosition converts screen coordinates to world coordinates for shot.
func GroundPosition(shot int, screen PtF) PtF {
	cam := PolishCameras[shot]
	return PtF{screen.X/cam.Zoom + cam.Left, screen.Y/cam.Zoom + cam.Top}
}

// SeedPos computes the world seed position during release..catch.
func SeedPos(ms int, releaseWorld, catchWorld PtF) PtF {
	land := PtF{291.5, 134.0}
	if ms < SplashMS {
		span := float64(SplashMS-ReleaseMS) / 1000.0
		u := float64(ms-ReleaseMS) / float64(SplashMS-ReleaseMS)
		return PtF{
			Hermite(releaseWorld.X, land.X, 17, 3.1, u, span),
			Hermite(releaseWorld.Y, land.Y, -9, 0.84, u, span),
		}
	}
	u := float64(ms-SplashMS) / float64(CatchMS-SplashMS)
	return PtF{
		Lerp(land.X, catchWorld.X, u) + 0.32*math.Sin(u*2*math.Pi*2),
		Lerp(land.Y, catchWorld.Y, u) + 0.26*math.Sin(u*2*math.Pi*3),
	}
}

// SeedImage returns a tiny pixel sprite of the peach seed ("detail", "hand", or "far").
func SeedImage(view string) *image.NRGBA {
	switch view {
	case "detail":
		im := NewRGBA(13, 9)
		FillPolygon(im, []Pt{{0, 5}, {3, 1}, {9, 0}, {12, 2}, {11, 5}, {6, 8}, {2, 8}}, MustHex("#8a544b"))
		FillPolygon(im, []Pt{{2, 5}, {4, 2}, {9, 1}, {11, 2}, {9, 5}, {5, 7}, {3, 7}}, MustHex("#eda961"))
		DrawLine(im, []Pt{{3, 4}, {5, 2}, {9, 2}}, MustHex("#fff0af"), 1)
		SetPoint(im, 7, 4, MustHex("#fdd18a"))
		return im
	case "far":
		im := NewRGBA(5, 4)
		FillPolygon(im, []Pt{{0, 2}, {1, 0}, {4, 0}, {4, 2}, {2, 3}, {0, 3}}, MustHex("#89504c"))
		DrawSegment(im, 1, 2, 3, 1, MustHex("#efb168"), 1)
		SetPoint(im, 2, 1, MustHex("#fff1b4"))
		return im
	default:
		im := NewRGBA(7, 5)
		FillPolygon(im, []Pt{{0, 2}, {2, 0}, {6, 0}, {6, 2}, {4, 4}, {1, 4}}, MustHex("#89504c"))
		FillPolygon(im, []Pt{{1, 2}, {2, 1}, {5, 1}, {4, 3}, {2, 3}}, MustHex("#efb168"))
		DrawSegment(im, 2, 1, 3, 1, MustHex("#fff1b4"), 1)
		return im
	}
}

// PlantingSite draws the soil pocket where the seed is planted.
func PlantingSite(pos PtF, scale float64) *image.NRGBA {
	img := NewRGBA(PolishGridSize.X, PolishGridSize.Y)
	pts := func(coords []Pt) []Pt {
		out := make([]Pt, len(coords))
		for i, c := range coords {
			out[i] = Pt{int(math.Round(pos.X + float64(c.X)*scale)), int(math.Round(pos.Y + float64(c.Y)*scale))}
		}
		return out
	}
	FillPolygon(img, pts([]Pt{{-40, -7}, {-32, -11}, {-18, -8}, {-7, -9}, {4, -12}, {21, -10}, {37, -16}, {51, -14}, {57, -8}, {43, -4}, {33, 1}, {21, 3}, {14, 8}, {0, 8}, {-11, 6}, {-25, 8}, {-38, 4}}), MustHex("#9cae8b"))
	FillPolygon(img, pts([]Pt{{-26, 3}, {-20, 0}, {-7, -4}, {2, -5}, {8, -4}, {18, -7}, {28, -5}, {32, -2}, {26, 2}, {15, 3}, {9, 6}, {0, 6}, {-7, 4}, {-17, 6}}), MustHex("#b99a80"))
	FillPolygon(img, pts([]Pt{{-13, 1}, {-8, -2}, {-4, -3}, {3, -3}, {7, -2}, {10, 1}, {7, 3}, {1, 4}, {-4, 3}, {-9, 4}}), MustHex("#8d6e60"))
	DrawLine(img, pts([]Pt{{-7, 3}, {-2, 4}, {5, 4}, {9, 2}}), MustHex("#d0aa8a"), 1)
	root := pts([]Pt{{51, -16}, {40, -15}, {31, -10}, {26, -9}, {19, -5}, {11, -4}, {9, -2}, {18, -3}, {29, -5}, {36, -10}, {47, -11}, {54, -13}})
	FillPolygon(img, root, MustHex("#9b7580"))
	StrokePolygon(img, root, MustHex("#846774"))
	DrawLine(img, pts([]Pt{{47, -15}, {37, -12}, {27, -8}, {19, -6}, {13, -5}}), MustHex("#c5a391"), 1)
	DrawLine(img, pts([]Pt{{36, -11}, {33, -16}, {30, -17}, {28, -20}}), MustHex("#906e76"), 1)
	FillPolygon(img, pts([]Pt{{41, -12}, {45, -16}, {48, -17}, {48, -22}, {51, -18}, {53, -23}, {54, -17}, {58, -19}, {59, -15}, {61, -14}, {57, -11}, {51, -10}}), MustHex("#9cae8b"))
	DrawLine(img, pts([]Pt{{49, -13}, {48, -18}, {51, -15}, {53, -20}, {54, -14}, {57, -17}}), MustHex("#7e997a"), 1)
	for _, g := range []Pt{{-29, 0}, {-22, -5}, {-13, 5}, {15, 5}, {26, -3}, {34, -7}, {46, -9}} {
		DrawLine(img, pts([]Pt{{g.X - 2, g.Y}, {g.X - 1, g.Y - 4}, {g.X, g.Y - 1}, {g.X + 2, g.Y - 5}, {g.X + 1, g.Y}}), MustHex("#7e997a"), 1)
	}
	for _, d := range []Pt{{-17, 1}, {-12, 2}, {12, 2}, {22, -1}, {-9, -2}, {14, -3}} {
		p := pts([]Pt{d})[0]
		SetPoint(img, p.X, p.Y, MustHex("#dbc1a0"))
	}
	return img
}

// DisturbedSoil draws small tossed soil crumbs after planting.
func DisturbedSoil(elapsed float64) *image.NRGBA {
	img := NewRGBA(PolishGridSize.X, PolishGridSize.Y)
	if elapsed < 0 || elapsed > 0.64 {
		return img
	}
	cols := [2]string{"#b18d76", "#d4b193"}
	for i, d := range []Pt{{-2, 1}, {4, 0}, {7, 1}, {5, 3}} {
		start := float64(i) * 0.065
		q := Ease((elapsed - start) / 0.25)
		if elapsed >= start {
			move := int(math.Round((float64(i) - 1.5) * 2 * q))
			lift := int(math.Round(4 * q * (1 - q)))
			SetPoint(img, int(PlantSite.X)+d.X+move, int(PlantSite.Y)+d.Y-lift, MustHex(cols[i%2]))
		}
	}
	return img
}

// PlantGrowth draws the sprouting tree in shots 6 and 7.
func PlantGrowth(shot int, t float64, pos PtF) *image.NRGBA {
	img := NewRGBA(PolishGridSize.X, PolishGridSize.Y)
	x, y := int(math.Round(pos.X)), int(math.Round(pos.Y))
	phase := -1.0
	if shot == 6 {
		phase = t - 5.8
	} else if shot == 7 {
		phase = t + 3
	}
	if phase <= 0 {
		return img
	}
	stemX := func(h int) int {
		return x + int(math.Round(5*math.Pow(float64(h)/53.0, 1.45)))
	}
	extent := int(math.Round(53 * Ease(phase/2.6)))
	stem := make([]Pt, 0, extent+1)
	for h := 0; h <= extent; h++ {
		stem = append(stem, Pt{stemX(h), y - h})
	}
	DrawLine(img, stem, MustHex("#7d9b6e"), 2)
	branches := []struct {
		dx, h int
		start float64
	}{{-10, 10, .69}, {13, 15, .82}, {-17, 27, 1.14}, {18, 31, 1.26}, {-7, 42, 1.64}, {5, 53, 2.13}}
	pCols := [4]string{"#ed9cba", "#ffc4c9", "#f6aec6", "#ffd5d1"}
	edge := []Pt{{-3, -1}, {-2, -3}, {0, -2}, {2, -3}, {3, -1}, {2, 2}, {0, 3}, {-2, 2}}
	for _, br := range branches {
		reach := Ease((phase - br.start) / 0.54)
		if reach == 0 {
			continue
		}
		rx, ry := stemX(br.h-5), y-br.h+5
		tx, ty := x+br.dx, y-br.h
		DrawSegment(img, rx, ry, int(math.Round(Lerp(float64(rx), float64(tx), reach))), int(math.Round(Lerp(float64(ry), float64(ty), reach))), MustHex("#789a6f"), 1)
		leaf := Ease((phase - br.start - 0.52) / 0.64)
		r := int(math.Round(9 * leaf))
		if r != 0 {
			poly := []Pt{{tx - r, ty + 1}, {tx - r/2, ty - int(math.Round(3*leaf))}, {tx + 1, ty - int(math.Round(2*leaf))}, {tx + r, ty + 1}, {tx + 1, ty + int(math.Round(4*leaf))}}
			FillPolygon(img, poly, MustHex("#a5bd81"))
			StrokePolygon(img, poly, MustHex("#90a677"))
		}
		for k, o := range []Pt{{-4, 1}, {0, -4}, {4, -1}, {3, 3}} {
			bud := Ease((phase - br.start - 0.83 - float64(k)*0.17) / 0.73)
			if bud == 0 {
				continue
			}
			ax, ay := tx+o.X, ty+o.Y
			pc := MustHex(pCols[k])
			rad := int(math.Round(3 * bud))
			if rad >= 2 {
				poly := make([]Pt, len(edge))
				for i, e := range edge {
					poly[i] = Pt{ax + int(math.Round(float64(e.X)*bud)), ay + int(math.Round(float64(e.Y)*bud))}
				}
				FillPolygon(img, poly, pc)
				StrokePolygon(img, poly, MustHex("#ca8caa"))
			}
			if rad == 3 {
				Flower(img, ax, ay, "")
			} else if rad < 2 {
				SetPoint(img, ax, ay, pc)
			}
		}
	}
	return img
}

// MovingPetals returns 3 drifting small petal cluster cels and their scene coordinates.
func MovingPetals(shot, tick int) [3]CelPlacement {
	var out [3]CelPlacement
	cols := [4]string{"#ffe8d2", "#f8b3c5", "#ffcbd0", "#e6a1b8"}
	for cluster := 0; cluster < 3; cluster++ {
		rng := rand.New(rand.NewPCG(uint64(40*shot+3*cluster), 0))
		im := NewRGBA(38, 26)
		for j := 0; j < 8; j++ {
			x := 3 + rng.IntN(30)
			y := 3 + rng.IntN(19)
			DrawSegment(im, x, y, x+1+j%2, y-j%2, MustHex(cols[j%4]), 1)
		}
		x := (cluster*111+tick/(2+cluster)+17*shot)%358 - 38
		y := 15 + cluster*26 + int(math.Round(5*math.Sin(float64(tick)*0.036+float64(cluster))))
		out[cluster] = CelPlacement{Img: im, At: Pt{x * 2, y * 2}}
	}
	return out
}

// AuditEntry records seed continuity state for one frame of peach_story_polish.
type AuditEntry struct {
	MS     int          `json:"ms"`
	Shot   int          `json:"shot"`
	Stage  string       `json:"stage"`
	Seed   *[2]float64  `json:"seed"`
	World  *[2]float64  `json:"world"`
	Palm   *[2]float64  `json:"palm"`
	Stance *[3]float64  `json:"stance"`
}

// CheckSeedRoute validates seed trajectory continuity and water/hand/soil constraints.
func CheckSeedRoute(entries []AuditEntry, catch PtF) error {
	var moving []AuditEntry
	for _, e := range entries {
		if e.World != nil {
			moving = append(moving, e)
		}
	}
	for i := 1; i < len(moving); i++ {
		a, b := moving[i-1], moving[i]
		dist := math.Hypot(b.World[0]-a.World[0], b.World[1]-a.World[1])
		if b.World[0] < a.World[0] || dist > 4.5 {
			return fmt.Errorf("Discontinuous seed at %d ms", b.MS)
		}
	}
	for _, e := range entries {
		if e.Stage == "in-hand" || e.Stage == "planting-hand" {
			if e.Palm == nil || e.Seed == nil || *e.Seed != *e.Palm {
				return fmt.Errorf("Seed lost hand contact at %d ms", e.MS)
			}
		}
		if e.Stage == "water" && e.World != nil {
			if !InsideWater(e.World[0], e.World[1]) {
				return fmt.Errorf("Seed crossed the bank or a rock at %d ms", e.MS)
			}
		}
	}
	if len(moving) > 0 {
		last := moving[len(moving)-1].World
		if math.Hypot(last[0]-catch.X, last[1]-catch.Y) > 0.5 {
			return errors.New("Seed jumped into the hand at the catch")
		}
	}
	var landed []AuditEntry
	for _, e := range entries {
		if e.Stage == "soil" || e.Stage == "root" {
			landed = append(landed, e)
		}
	}
	if len(landed) == 0 || landed[0].Palm == nil || *landed[0].Palm != [2]float64{PlantSite.X, PlantSite.Y} {
		return errors.New("The seed must stay at the same root pocket after hand contact")
	}
	for _, e := range landed {
		if e.Seed == nil || *e.Seed != [2]float64{PlantSite.X, PlantSite.Y} {
			return errors.New("The seed must stay at the same root pocket after hand contact")
		}
	}
	return nil
}

// GeneratePeachStoryPolishFrom builds the continuity-polished 640×360 film into outDir.
func GeneratePeachStoryPolishFrom(inputDir, outDir string) error {
	proj, err := NewProject(outDir)
	if err != nil {
		return err
	}
	sizes, clips, err := loadActorClips(inputDir)
	if err != nil {
		return err
	}
	anchors := make(map[string]Pt, 3)
	var parts []string
	seenPart := make(map[string]bool)
	for _, k := range []string{"walk", "jump", "cheer"} {
		anchors[k] = clipAnchor(sizes[k], clips[k])
		for layer := range clips[k][0] {
			if layer != "花瓣" && !seenPart[layer] {
				seenPart[layer] = true
				parts = append(parts, layer)
			}
		}
	}

	petals := []string{"风里的花瓣一", "风里的花瓣二", "风里的花瓣三"}
	layers := make([]string, 0, len(PolishBehind)+1+len(parts)+len(PolishFront)+len(petals))
	layers = append(layers, PolishBehind...)
	layers = append(layers, "种子水纹")
	layers = append(layers, parts...)
	layers = append(layers, PolishFront...)
	layers = append(layers, petals...)

	names := make([]string, len(Shots))
	for i, s := range Shots {
		names[i] = s.Name
	}
	names[5] = "落土 · 把种子放进泥里"

	film := SceneJSON{
		Format:     "dezirobroso-pixel-scene-v1",
		Size:       [2]int{PolishSceneSize.X, PolishSceneSize.Y},
		Layers:     layers,
		Poses:      make(map[string]map[string]*CelRef),
		Actions:    make([]SceneAction, 0, len(Shots)),
		Soundtrack: "拾春-声音.wav",
	}

	siteViews := map[int]struct {
		pos   PtF
		scale float64
	}{
		4: {PtF{274, 127}, 0.73},
		5: {PlantSite, 1},
		6: {PlantSite, 1},
		7: {PlantSite, 1},
	}

	projectPoint := func(clip string, pt Pt, scale float64) Pt {
		nat := sizes[clip]
		tw := int(math.Round(float64(nat.X) * scale))
		th := int(math.Round(float64(nat.Y) * scale))
		return Pt{
			int(math.Round(float64(pt.X) * float64(tw) / float64(nat.X))),
			int(math.Round(float64(pt.Y) * float64(th) / float64(nat.Y))),
		}
	}

	findPalm := func(clip string, idx int) (Pt, bool) {
		if idx >= len(clips[clip]) {
			idx = len(clips[clip]) - 1
		}
		src := clips[clip][idx]
		handKey := "右袖与手"
		if _, ok := src["右手"]; ok {
			handKey = "右手"
		}
		hand, ok := src[handKey]
		if !ok {
			return Pt{}, false
		}
		var sumX, sumY float64
		var pts []Pt
		b := hand.Img.Bounds()
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				p := GetPoint(hand.Img, x, y)
				if p.A != 0 && p.R >= 245 && p.G >= 211 && p.G <= 240 && p.B >= 197 && p.B <= 228 {
					pt := Pt{hand.At.X + x, hand.At.Y + y}
					pts = append(pts, pt)
					sumX += float64(pt.X)
					sumY += float64(pt.Y)
				}
			}
		}
		if len(pts) == 0 {
			return Pt{}, false
		}
		cx, cy := sumX/float64(len(pts)), sumY/float64(len(pts))
		best := pts[0]
		bestD := math.MaxFloat64
		for _, p := range pts {
			d := (float64(p.X)-cx)*(float64(p.X)-cx) + (float64(p.Y)-cy)*(float64(p.Y)-cy)
			if d < bestD {
				bestD = d
				best = p
			}
		}
		return best, true
	}

	plantingStance := func() PtF {
		palm, ok := findPalm("cheer", PlantPose)
		if !ok {
			return PlantSite
		}
		a := projectPoint("cheer", anchors["cheer"], PlantScale)
		p := projectPoint("cheer", palm, PlantScale)
		return PtF{PlantSite.X - float64(p.X-a.X+1)/2, PlantSite.Y - float64(p.Y-a.Y)/2}
	}

	actorPlacement := func(shot, frame int) (bool, string, int, int, int, float64) {
		t := float64(frame*PolishStep) / 1000.0
		var walkPtr *float64
		var x, y, scale float64
		clip, idx := "cheer", 0
		switch shot {
		case 0:
			x, y, scale = Transit(t, 0.24, 4.38, 48, 185), 145, 1
			if t >= 0.24 && t < 4.38 {
				w := t - 0.24
				walkPtr = &w
			}
			clip, idx = "walk", 0
		case 1:
			x, y, scale = Transit(t, 0.18, 3.50, 64, 132), 145, 2
			if t >= 0.18 && t < 3.50 {
				w := t - 0.18
				walkPtr = &w
			}
			clip = "cheer"
			if t < 0.7 || t > 3.5 {
				idx = 8
			}
		case 3:
			x = Transit(t, 0.12, 1.86, 75, 139) + Transit(t, 2.38, 3.63, 0, 42) + Transit(t, 4.44, 6.98, 0, 111)
			y = Transit(t, 3.16, 3.83, 146, 152)
			y = Transit(t, 4.46, 5.33, y, 145)
			scale = 1
			clip, idx = "cheer", 3
			if t > 0.12 && t < 1.86 {
				w := t - 0.12
				walkPtr = &w
			} else if t >= 2.35 && t < 3.6 {
				clip = "jump"
				idx = int(math.Round((t - 2.35) * 12 / 1.25))
				if idx > 12 {
					idx = 12
				}
			} else if t > 4.44 && t < 6.98 {
				w := t - 4.44
				walkPtr = &w
			} else if t >= 6.98 {
				clip, idx = "walk", 0
			} else if t < 2.35 {
				clip = "jump"
				if t > 1.85 {
					idx = 2
				}
			}
		case 4:
			x = Transit(t, 0.08, 5.49, 39, 255)
			y = 151 - math.Round((x-39)/23)
			scale = 1
			if t >= 0.08 && t < 5.49 {
				w := t - 0.08
				walkPtr = &w
			}
			clip = "cheer"
			if frame == 81 || frame == 82 {
				idx = 5
			}
		case 5:
			st := plantingStance()
			x = Transit(t, 0.12, 1.46, 84, 133) + Transit(t, 1.46, PlantReachStart, 0, st.X-135) + Transit(t, PlantReachStart, 3.6, 0, 2) + Transit(t, 4.38, 5.63, 0, -14)
			y = Transit(t, 1.46, PlantReachStart, 161, st.Y)
			scale = Transit(t, 1.46, PlantReachStart, 2, PlantScale)
			if t >= 0.12 && t < PlantReachStart {
				w := t - 0.12
				walkPtr = &w
			} else if t >= 4.38 && t < 5.63 {
				w := t - 4.38
				walkPtr = &w
			}
			clip = "cheer"
			if t < 3.84 {
				idx = PlantPose
			} else if t < 4.28 {
				idx = 5
			}
			if t >= PlantReachStart && t < 3.52 {
				d := int((t - PlantReachStart) / 0.09)
				if d > 2 {
					d = 2
				}
				idx = 7 + d
			}
		case 6, 7:
			closing := t
			if shot == 7 {
				closing = t + float64(ClosingShotMS-SproutShotMS)/1000.0
			}
			if closing >= 19.75 {
				return false, "", 0, 0, 0, 0
			}
			st := plantingStance()
			x = Transit(closing, 12.1, 19.72, st.X-14, 340)
			y = Transit(closing, 12.2, 14.2, st.Y, 152)
			y = Transit(closing, 14.4, 19.5, y, 137)
			scale = Transit(closing, 14.4, 19.65, PlantScale, 1)
			clip, idx = "cheer", 0
			if closing >= 12.1 {
				w := closing - 12.1
				walkPtr = &w
			}
		default:
			return false, "", 0, 0, 0, 0
		}
		if walkPtr != nil {
			clip = "walk"
			idx = 1 + int(*walkPtr*13)%8
		}
		if idx >= len(clips[clip]) {
			idx = len(clips[clip]) - 1
		}
		return true, clip, idx, int(math.Round(x * 2)), int(math.Round(y * 2)), scale
	}

	drawActor := func(clip string, idx, x, y int, scale float64) (map[string]*CelRef, *PtF) {
		a := projectPoint(clip, anchors[clip], scale)
		origin := Pt{x - a.X, y - a.Y}
		refs := ActorCels(clips[clip][idx], float64(x), float64(y), scale, anchors[clip], sizes[clip], proj)
		p, ok := findPalm(clip, idx)
		if !ok {
			return refs, nil
		}
		pp := projectPoint(clip, p, scale)
		palm := PtF{float64(origin.X+pp.X+1) / 2, float64(origin.Y+pp.Y) / 2}
		return refs, &palm
	}

	var release, catch PtF
	if ok, clip, idx, x, y, sc := actorPlacement(0, ReleaseMS/PolishStep); ok {
		if _, p := drawActor(clip, idx, x, y, sc); p != nil {
			release = GroundPosition(0, *p)
		}
	}
	if ok, clip, idx, x, y, sc := actorPlacement(3, (CatchMS-16800)/PolishStep); ok {
		if _, p := drawActor(clip, idx, x, y, sc); p != nil {
			catch = GroundPosition(3, *p)
		}
	}

	smallSeed := SeedImage("hand")
	largeSeed := SeedImage("detail")
	farSeed := SeedImage("far")
	var footfalls []Footstep
	var audit []AuditEntry
	ms := 0
	for shot, sh := range Shots {
		var sky, land, front *CelRef
		if shot == 2 {
			sky = proj.Cel(ShorelinePlate(PolishCameras[shot], true), Pt{})
		} else {
			gShot := shot
			if shot >= 6 {
				gShot = 5
			}
			sun := SunlitSet(gShot)
			skyImg := ResizeNearest(sun[0], PolishSceneSize.X, PolishSceneSize.Y)
			landImg := ResizeNearest(sun[1], PolishSceneSize.X, PolishSceneSize.Y)
			frontImg := ResizeNearest(sun[2], PolishSceneSize.X, PolishSceneSize.Y)
			if shot == 1 || shot == 3 {
				Composite(landImg, ShorelinePlate(PolishCameras[shot], false), 0, 0)
			}
			if sv, ok := siteViews[shot]; ok {
				Composite(landImg, ResizeNearest(PlantingSite(sv.pos, sv.scale), PolishSceneSize.X, PolishSceneSize.Y), 0, 0)
			}
			sky = proj.Cel(skyImg, Pt{})
			land = proj.Cel(landImg, Pt{})
			front = proj.Cel(frontImg, Pt{})
		}
		var flow []*CelRef
		if shot == 1 || shot == 2 || shot == 3 {
			for i := 0; i < sh.Frames; i += 2 {
				flow = append(flow, proj.Cel(Surface(PolishCameras[shot], i), Pt{}))
			}
		}
		action := SceneAction{Name: names[shot], Loop: false, Frames: make([]SceneActionRef, 0, sh.Frames)}
		lastStep := -1
		for i := 0; i < sh.Frames; i++ {
			refs := map[string]*CelRef{
				PolishBehind[0]: sky,
				PolishBehind[1]: land,
				"近处草木":          front,
			}
			if len(flow) > 0 && i/2 < len(flow) {
				refs[PolishBehind[2]] = flow[i/2]
			}
			t := float64(i*PolishStep) / 1000.0
			var palm *PtF
			var stance *[3]float64
			hasActor, clip, idx, ax, ay, sc := actorPlacement(shot, i)
			if hasActor {
				sw := int(math.Round(36 * sc))
				shh := int(math.Round(6 * sc))
				if sw > 0 && shh > 0 {
					shadow := NewRGBA(sw, shh)
					FillEllipse(shadow, 0, 0, sw-1, shh-1, MustHex("#ad9386"), nil)
					refs[PolishBehind[3]] = proj.Cel(shadow, Pt{ax - sw/2, ay - 2})
				}
				var aRefs map[string]*CelRef
				aRefs, palm = drawActor(clip, idx, ax, ay, sc)
				for k, v := range aRefs {
					refs[k] = v
				}
				if clip == "walk" && (idx == 1 || idx == 5) && lastStep != idx {
					footfalls = append(footfalls, Footstep{At: float64(ms) / 1000.0, Pan: 2*float64(ax)/float64(PolishSceneSize.X) - 1, Shot: shot})
				}
				if clip == "walk" {
					lastStep = idx
				} else {
					lastStep = -1
				}
				st := [3]float64{float64(ax) / 2, float64(ay) / 2, sc}
				stance = &st
			}
			var seed, world *PtF
			state := "offscreen"
			if ms < ReleaseMS || (ms >= CatchMS && ms < 32000) {
				if palm != nil {
					s := *palm
					seed = &s
				}
				state = "in-hand"
			} else if ms >= ReleaseMS && ms < CatchMS {
				w := SeedPos(ms, release, catch)
				world = &w
				s := CameraPosition(shot, w)
				seed = &s
				if ms < SplashMS {
					state = "air"
				} else {
					state = "water"
				}
			} else if shot == 5 {
				if i*PolishStep < PlantMS && palm != nil {
					s := *palm
					seed = &s
					state = "planting-hand"
				} else {
					s := PlantSite
					seed = &s
					state = "soil"
				}
			} else if shot == 6 && t < 6 {
				s := PlantSite
				seed = &s
				state = "root"
			}
			if seed != nil {
				mark := smallSeed
				if shot == 2 {
					mark = largeSeed
				} else if shot == 1 {
					mark = farSeed
				}
				sx, sy := int(math.Round(seed.X*2)), int(math.Round(seed.Y*2))
				refs["种子"] = proj.Cel(mark, Pt{sx - mark.Rect.Dx()/2, sy - mark.Rect.Dy()/2})
				if state == "water" && world != nil {
					refs["种子水纹"] = proj.Cel(Ripple(PolishCameras[shot], *world, float64(ms-SplashMS)/1000.0, shot == 2), Pt{})
				}
			}
			if shot >= 6 {
				sv := siteViews[shot]
				refs[PolishBehind[2]] = proj.Cel(ResizeNearest(PlantGrowth(shot, t, sv.pos), PolishSceneSize.X, PolishSceneSize.Y), Pt{})
			} else if shot == 5 {
				refs[PolishBehind[2]] = proj.Cel(ResizeNearest(DisturbedSoil(t-float64(PlantMS)/1000.0), PolishSceneSize.X, PolishSceneSize.Y), Pt{})
			}
			airShot, airFrame := shot, i
			if shot >= 5 {
				airShot, airFrame = 5, (ms-PlantingShotMS)/PolishStep
			}
			for pi, pc := range MovingPetals(airShot, airFrame) {
				scaled := ResizeNearest(pc.Img, pc.Img.Rect.Dx()*2, pc.Img.Rect.Dy()*2)
				refs[petals[pi]] = proj.Cel(scaled, pc.At)
			}
			filtered := make(map[string]*CelRef, len(refs))
			for k, v := range refs {
				if v != nil && v.At[0] < PolishSceneSize.X && v.At[1] < PolishSceneSize.Y {
					filtered[k] = v
				}
			}
			key := fmt.Sprintf("shot-%02d-%03d", shot+1, i)
			film.Poses[key] = filtered
			entry := AuditEntry{MS: ms, Shot: shot + 1, Stage: state, Stance: stance}
			if seed != nil {
				entry.Seed = &[2]float64{seed.X, seed.Y}
			}
			if world != nil {
				entry.World = &[2]float64{world.X, world.Y}
			}
			if palm != nil {
				entry.Palm = &[2]float64{palm.X, palm.Y}
			}
			audit = append(audit, entry)
			action.Frames = append(action.Frames, SceneActionRef{Pose: key, DurationMS: PolishStep})
			ms += PolishStep
		}
		film.Actions = append(film.Actions, action)
	}

	durations := make([]float64, len(Shots))
	for i, sh := range Shots {
		durations[i] = float64(sh.Frames*PolishStep) / 1000.0
	}
	if err := Soundtrack(filepath.Join(outDir, film.Soundtrack), durations, footfalls, SoundOptions{
		SeedSplash:  float64(SplashMS-6400) / 1000.0,
		WindRelease: float64(ReleaseMS) / 1000.0,
		SoilSet:     float64(PlantMS) / 1000.0,
	}); err != nil {
		return err
	}
	filmBytes, err := json.Marshal(film)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "拾春-定稿.scene.json"), filmBytes, 0o644); err != nil {
		return err
	}
	auditBytes, err := json.Marshal(audit)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "motion-audit.json"), auditBytes, 0o644)
}

// GeneratePeachStoryPolish builds the continuity-polished film into outDir using built-in actor clips.
func GeneratePeachStoryPolish(outDir string) error {
	return GeneratePeachStoryPolishFrom("", outDir)
}
