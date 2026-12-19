package pixel

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"

	"dezirobroso/internal/pixeltool"
)

// Shared grid constants across the peach fairy sprite generators.
var (
	LanternRabbitSize = Pt{46, 54}
	ChibiSize         = Pt{63, 85}
	ChibiOrigin       = Pt{8, 8}
	ChibiLayers       = []string{"左脚", "右脚", "头发与衣裙", "举手侧手臂", "左眼", "右眼"}
	WalkLayers        = []string{"左腿", "右腿", "左鞋", "右鞋", "头发、脸与衣裙", "左袖与手", "右袖与手", "左裙尾", "右裙尾", "双眼"}
	AnkleY            = 63
	JumpSize          = Pt{73, 105}
	JumpOrigin        = Pt{13, 25}
	JumpGround        = JumpOrigin.Y + 70
	JumpLayers        = []string{"左腿", "右腿", "左鞋", "右鞋", "左侧发梢", "右侧发梢", "头发、脸与衣裙", "左袖与手", "右袖与手", "左裙尾", "右裙尾", "双眼"}
	CheerLayers       = []string{"发裙与身体", "眼睛", "口型", "左手", "右手", "左袖", "右袖", "花瓣"}
	CheerStack        = []string{"双腿与鞋", "发裙与身体", "裙摆", "眼睛", "口型", "左手", "右手", "左袖", "右袖", "花瓣"}
)

// LeftSleeve and RightSleeve spans matching peach_fairy_walk.py.
var (
	LeftSleeve  = [][2]int{{11, 19}, {10, 18}, {9, 18}, {9, 18}, {9, 17}, {8, 16}, {8, 14}, {8, 14}, {9, 13}, {10, 11}}
	RightSleeve = [][2]int{{29, 36}, {29, 37}, {29, 38}, {30, 38}, {30, 37}, {31, 38}, {32, 39}, {33, 39}, {34, 38}, {36, 37}}
)

// CapRows matching peach_sleeves.py.
var CapRows = [2][5][2]int{
	{{14, 16}, {12, 17}, {12, 18}, {12, 18}, {12, 18}},
	{{32, 34}, {31, 35}, {30, 35}, {30, 35}, {30, 35}},
}

// RestAngle is the neutral hanging arm angle in degrees.
var RestAngle = math.Atan2(3, 5) * 180.0 / math.Pi

// ArmAngles maps cheer pose names to (upper, forearm) angles in degrees.
var ArmAngles = map[string][2]float64{
	"rest":   {RestAngle, RestAngle},
	"down":   {32, 23},
	"gather": {37, -5},
	"chest":  {54, -35},
	"low":    {55, 36},
	"wide":   {70, 84},
	"lift":   {83, 130},
	"high":   {100, 159},
	"in":     {106, 177},
}

// WalkStep describes one keyframe of the front-view walk cycle.
type WalkStep struct {
	Name     string
	RootY    int
	Left     Pt
	Right    Pt
	Wings    Pt
	Trails   Pt
	Duration int
}

// WalkSteps matches STEPS in peach_fairy_walk.py.
var WalkSteps = []WalkStep{
	{"左脚着地", 0, Pt{-1, 0}, Pt{1, 0}, Pt{0, -1}, Pt{0, 0}, 105},
	{"左脚承重", 1, Pt{-1, 0}, Pt{2, 1}, Pt{0, -1}, Pt{0, 0}, 135},
	{"右脚经过", 0, Pt{-1, 0}, Pt{2, 3}, Pt{1, -1}, Pt{-1, 0}, 120},
	{"右脚前伸", -1, Pt{-1, 0}, Pt{1, 2}, Pt{1, 0}, Pt{-1, 1}, 125},
	{"右脚着地", 0, Pt{-1, 0}, Pt{1, 0}, Pt{-1, 0}, Pt{0, 0}, 105},
	{"右脚承重", 1, Pt{-2, 1}, Pt{1, 0}, Pt{-1, 0}, Pt{0, 0}, 135},
	{"左脚经过", 0, Pt{-2, 3}, Pt{1, 0}, Pt{-1, 1}, Pt{0, 1}, 120},
	{"左脚前伸", -1, Pt{-1, 2}, Pt{1, 0}, Pt{0, 1}, Pt{-1, 1}, 125},
}

// JumpPose describes one keyframe of the front-facing jump.
type JumpPose struct {
	Name       string
	DurationMS int
	BodyY      int
	Left       Pt
	Right      Pt
	Sleeves    Pt
	Skirt      Pt
	Hair       Pt
}

// JumpSchedule matches JUMP in peach_fairy_jump.py.
var JumpSchedule = []JumpPose{
	{"站稳", 170, 0, Pt{}, Pt{}, Pt{}, Pt{}, Pt{}},
	{"屈膝", 75, 2, Pt{}, Pt{}, Pt{1, 0}, Pt{1, 0}, Pt{1, 0}},
	{"蓄力", 95, 3, Pt{}, Pt{}, Pt{-1, 1}, Pt{2, 1}, Pt{1, 1}},
	{"蹬地", 50, 1, Pt{}, Pt{}, Pt{-1, 0}, Pt{1, 0}, Pt{}},
	{"双脚离地", 52, -4, Pt{-1, 4}, Pt{1, 4}, Pt{1, 1}, Pt{}, Pt{-1, 0}},
	{"上升", 56, -9, Pt{-1, 10}, Pt{1, 11}, Pt{3, 2}, Pt{-1, 0}, Pt{-1, 0}},
	{"收腿", 60, -14, Pt{-1, 16}, Pt{2, 17}, Pt{4, 3}, Pt{1, 1}, Pt{0, 1}},
	{"腾空最高点", 78, -17, Pt{-2, 19}, Pt{2, 20}, Pt{5, 4}, Pt{2, 2}, Pt{2, 1}},
	{"展开", 61, -15, Pt{-2, 16}, Pt{2, 17}, Pt{5, 3}, Pt{3, 2}, Pt{2, 2}},
	{"下降", 55, -11, Pt{-1, 12}, Pt{1, 12}, Pt{4, 2}, Pt{3, 2}, Pt{3, 2}},
	{"伸腿准备落地", 49, -6, Pt{0, 5}, Pt{0, 6}, Pt{3, 1}, Pt{2, 1}, Pt{3, 1}},
	{"双脚触地", 54, 0, Pt{}, Pt{}, Pt{2, 0}, Pt{1, 0}, Pt{2, 1}},
	{"缓冲", 82, 3, Pt{}, Pt{}, Pt{2, 0}, Pt{2, 1}, Pt{1, 0}},
	{"起身", 78, 1, Pt{}, Pt{}, Pt{}, Pt{1, 0}, Pt{}},
	{"回到站姿", 190, 0, Pt{}, Pt{}, Pt{}, Pt{}, Pt{}},
}

// CheerBeat represents one timing beat in peach_live_cheer.py.
type CheerBeat struct {
	Left, Right string
	Y           int
	Ticks       int
}

// CheerBeats matches BEATS in peach_live_cheer.py.
var CheerBeats = []CheerBeat{
	{"rest", "rest", 0, 18}, {"gather", "down", 1, 5}, {"chest", "gather", 2, 7},
	{"low", "chest", 1, 4}, {"wide", "low", 0, 4}, {"lift", "wide", -1, 4},
	{"high", "lift", -2, 4}, {"in", "high", -2, 8}, {"high", "in", -1, 6},
	{"lift", "high", 0, 5}, {"high", "lift", -1, 5}, {"in", "high", -2, 8},
	{"high", "in", -1, 5}, {"lift", "lift", 0, 4}, {"wide", "wide", 1, 4},
	{"low", "low", 2, 4}, {"chest", "chest", 3, 7}, {"wide", "wide", -1, 3},
	{"lift", "lift", -4, 3}, {"high", "high", -6, 6}, {"in", "in", -5, 4},
	{"high", "high", -3, 4}, {"lift", "lift", 0, 3}, {"wide", "wide", 2, 4},
	{"low", "low", 1, 4}, {"down", "down", 0, 5}, {"rest", "rest", 0, 22},
}

// LanternKeeper renders the 46×54 lantern rabbit keeper layer.
func LanternKeeper() *image.NRGBA {
	img := NewRGBA(LanternRabbitSize.X, LanternRabbitSize.Y)
	ink := MustHex("#262d37")
	deepTeal := MustHex("#345157")
	teal := MustHex("#4c7771")
	mint := MustHex("#78a18a")
	mintLight := MustHex("#9cbb95")
	fur := MustHex("#f2d8a6")
	furLight := MustHex("#fbe8be")
	furShade := MustHex("#ca9c79")
	ear := MustHex("#c77c7c")
	earLight := MustHex("#e8a490")
	pink := MustHex("#d89082")
	brown := MustHex("#573c40")
	shoe := MustHex("#41424a")
	brass := MustHex("#b67a57")

	// Tail and feet.
	FillPolygon(img, []Pt{{12, 37}, {9, 37}, {7, 39}, {7, 42}, {10, 44}, {14, 43}, {16, 40}}, ink)
	FillPolygon(img, []Pt{{11, 38}, {9, 39}, {8, 41}, {10, 43}, {13, 42}, {14, 40}}, furShade)
	DrawLine(img, []Pt{{9, 40}, {10, 39}, {12, 39}}, fur, 1)
	FillPolygon(img, []Pt{{16, 43}, {22, 44}, {21, 48}, {23, 49}, {23, 51}, {13, 51}, {12, 49}, {14, 47}}, ink)
	FillPolygon(img, []Pt{{16, 46}, {20, 46}, {19, 49}, {21, 50}, {14, 50}, {14, 49}}, shoe)
	DrawLine(img, []Pt{{15, 48}, {17, 48}}, furShade, 1)
	FillPolygon(img, []Pt{{24, 43}, {30, 42}, {32, 46}, {36, 47}, {37, 49}, {35, 50}, {28, 50}, {26, 48}}, ink)
	FillPolygon(img, []Pt{{26, 44}, {29, 44}, {31, 47}, {35, 48}, {35, 49}, {29, 49}, {27, 47}}, shoe)
	DrawLine(img, []Pt{{30, 47}, {32, 48}, {34, 48}}, furShade, 1)

	// Coat.
	FillPolygon(img, []Pt{{16, 28}, {26, 27}, {31, 30}, {34, 33}, {34, 37}, {32, 38}, {31, 43}, {28, 46}, {22, 45}, {17, 46}, {12, 44}, {13, 39}, {12, 35}, {13, 31}}, ink)
	FillPolygon(img, []Pt{{16, 29}, {26, 28}, {30, 31}, {32, 33}, {33, 36}, {31, 37}, {30, 43}, {27, 45}, {22, 44}, {17, 45}, {13, 43}, {14, 39}, {13, 35}, {14, 32}}, teal)
	FillPolygon(img, []Pt{{13, 36}, {15, 34}, {16, 38}, {15, 42}, {18, 44}, {14, 43}}, deepTeal)
	FillPolygon(img, []Pt{{27, 33}, {30, 34}, {31, 38}, {29, 42}, {27, 44}, {22, 43}, {20, 44}, {21, 40}}, deepTeal)
	FillPolygon(img, []Pt{{17, 31}, {26, 30}, {25, 33}, {21, 36}, {17, 35}, {15, 33}}, mint)
	DrawLine(img, []Pt{{15, 35}, {16, 36}, {17, 37}, {16, 39}}, mint, 1)
	DrawLine(img, []Pt{{23, 35}, {23, 37}, {22, 40}, {21, 43}}, mint, 1)
	DrawLine(img, []Pt{{15, 42}, {17, 43}, {19, 43}}, mint, 1)
	DrawLine(img, []Pt{{26, 42}, {29, 41}}, teal, 1)
	DrawLine(img, []Pt{{17, 31}, {20, 32}, {23, 31}}, mintLight, 1)
	SetPoint(img, 24, 36, brass)
	SetPoint(img, 23, 39, brass)
	DrawLine(img, []Pt{{25, 43}, {26, 41}, {27, 39}}, mintLight, 1)
	DrawLine(img, []Pt{{26, 41}, {28, 40}, {29, 38}}, mint, 1)
	DrawLine(img, []Pt{{26, 40}, {25, 39}}, mintLight, 1)

	// Ears.
	FillPolygon(img, []Pt{{13, 19}, {10, 15}, {8, 10}, {7, 5}, {8, 2}, {11, 2}, {14, 4}, {17, 8}, {19, 14}, {20, 18}}, ink)
	FillPolygon(img, []Pt{{14, 18}, {11, 14}, {9, 9}, {8, 5}, {9, 3}, {11, 3}, {14, 6}, {17, 10}, {18, 14}, {19, 17}}, fur)
	FillPolygon(img, []Pt{{14, 16}, {12, 13}, {10, 8}, {10, 5}, {12, 6}, {15, 9}, {17, 14}, {17, 17}}, ear)
	DrawLine(img, []Pt{{10, 5}, {11, 6}, {12, 8}, {13, 10}}, earLight, 1)
	FillPolygon(img, []Pt{{23, 17}, {23, 11}, {24, 7}, {27, 3}, {30, 2}, {32, 4}, {32, 8}, {31, 12}, {29, 17}, {27, 19}}, ink)
	FillPolygon(img, []Pt{{24, 16}, {24, 11}, {26, 7}, {28, 4}, {30, 3}, {31, 4}, {31, 8}, {30, 12}, {28, 16}, {27, 18}}, furLight)
	FillPolygon(img, []Pt{{25, 15}, {26, 10}, {28, 6}, {29, 5}, {29, 9}, {27, 14}, {27, 16}}, ear)
	DrawLine(img, []Pt{{29, 5}, {29, 8}, {28, 10}}, earLight, 1)

	// Head & face.
	FillPolygon(img, []Pt{{12, 18}, {16, 15}, {22, 14}, {27, 15}, {31, 18}, {33, 22}, {33, 26}, {30, 30}, {25, 33}, {19, 33}, {13, 30}, {10, 27}, {10, 22}}, ink)
	FillPolygon(img, []Pt{{13, 19}, {17, 16}, {22, 15}, {27, 16}, {30, 18}, {32, 22}, {32, 26}, {29, 29}, {25, 32}, {19, 32}, {14, 29}, {11, 26}, {11, 22}}, furShade)
	FillPolygon(img, []Pt{{13, 19}, {17, 16}, {22, 15}, {27, 16}, {30, 18}, {32, 22}, {31, 26}, {28, 29}, {24, 31}, {19, 31}, {14, 28}, {12, 25}, {12, 22}}, fur)
	FillPolygon(img, []Pt{{14, 19}, {18, 17}, {23, 16}, {27, 17}, {29, 19}, {25, 19}, {23, 20}, {17, 20}}, furLight)
	FillPolygon(img, []Pt{{24, 26}, {28, 25}, {31, 26}, {29, 29}, {25, 30}, {23, 29}}, furLight)
	DrawLine(img, []Pt{{15, 26}, {17, 27}, {19, 27}}, pink, 1)
	DrawLine(img, []Pt{{29, 25}, {31, 25}}, pink, 1)
	FillPolygon(img, []Pt{{16, 22}, {17, 21}, {19, 21}, {20, 22}, {20, 24}, {19, 25}, {17, 25}, {16, 24}}, brown)
	FillPolygon(img, []Pt{{25, 21}, {26, 20}, {27, 20}, {28, 21}, {28, 23}, {27, 24}, {25, 24}}, brown)
	SetPoint(img, 18, 22, furLight)
	SetPoint(img, 26, 21, furLight)
	DrawLine(img, []Pt{{17, 24}, {18, 24}}, earLight, 1)
	SetPoint(img, 26, 23, earLight)
	DrawLine(img, []Pt{{24, 25}, {25, 25}}, brown, 1)
	DrawLine(img, []Pt{{24, 26}, {24, 27}, {22, 28}}, brown, 1)
	SetPoint(img, 25, 28, brown)

	// Scarf & mitten.
	FillPolygon(img, []Pt{{17, 30}, {20, 31}, {24, 31}, {28, 29}, {28, 32}, {25, 34}, {21, 34}, {18, 33}}, brown)
	DrawLine(img, []Pt{{18, 31}, {21, 32}, {25, 32}, {27, 30}}, ear, 1)
	FillPolygon(img, []Pt{{24, 33}, {27, 33}, {26, 36}, {24, 36}, {23, 35}}, brown)
	DrawLine(img, []Pt{{25, 34}, {25, 35}}, earLight, 1)
	FillPolygon(img, []Pt{{29, 32}, {31, 32}, {34, 29}, {36, 29}, {37, 31}, {36, 33}, {33, 34}, {32, 36}, {30, 36}}, ink)
	FillPolygon(img, []Pt{{30, 32}, {32, 32}, {34, 30}, {36, 30}, {36, 32}, {33, 33}, {32, 35}, {30, 35}}, mint)
	DrawLine(img, []Pt{{34, 31}, {35, 30}, {36, 31}, {35, 32}}, fur, 1)
	return img
}

// LanternProp renders the 46×54 lantern prop layer.
func LanternProp() *image.NRGBA {
	img := NewRGBA(LanternRabbitSize.X, LanternRabbitSize.Y)
	ink := MustHex("#262d37")
	metal := MustHex("#704b4b")
	brass := MustHex("#b67a57")
	lamp := MustHex("#eeab61")
	flame := MustHex("#ffdc7c")
	lampLight := MustHex("#fff2b8")

	DrawLine(img, []Pt{{36, 32}, {37, 31}, {39, 31}, {40, 33}, {40, 35}}, ink, 1)
	DrawLine(img, []Pt{{37, 33}, {37, 35}}, ink, 1)
	FillPolygon(img, []Pt{{35, 35}, {37, 34}, {40, 34}, {42, 36}, {41, 38}, {42, 44}, {40, 47}, {35, 47}, {33, 45}, {34, 38}, {33, 37}}, ink)
	FillPolygon(img, []Pt{{35, 36}, {37, 35}, {40, 35}, {41, 36}, {40, 37}, {41, 44}, {40, 46}, {35, 46}, {34, 45}, {35, 38}, {34, 37}}, metal)
	FillPolygon(img, []Pt{{36, 38}, {39, 38}, {40, 44}, {39, 45}, {35, 45}}, lamp)
	FillPolygon(img, []Pt{{37, 39}, {38, 39}, {39, 42}, {38, 44}, {36, 44}, {36, 42}}, flame)
	SetPoint(img, 37, 41, lampLight)
	DrawLine(img, []Pt{{35, 36}, {38, 35}, {40, 36}}, brass, 1)
	DrawLine(img, []Pt{{36, 32}, {37, 32}, {38, 31}, {39, 32}, {39, 34}}, brass, 1)
	SetPoint(img, 37, 32, lamp)
	DrawLine(img, []Pt{{34, 45}, {36, 46}, {38, 46}}, brass, 1)
	DrawLine(img, []Pt{{39, 38}, {39, 40}, {40, 43}}, brass, 1)
	return img
}

// GenerateLanternRabbit writes the lantern rabbit palette-grid JSON into outDir.
func GenerateLanternRabbit(outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	gridPt := image.Pt(LanternRabbitSize.X, LanternRabbitSize.Y)
	keeperRows, err := pixeltool.PixelRows(LanternKeeper(), gridPt)
	if err != nil {
		return err
	}
	lanternRows, err := pixeltool.PixelRows(LanternProp(), gridPt)
	if err != nil {
		return err
	}
	doc, err := pixeltool.PaletteDocument("提灯旅兔", []pixeltool.NamedCells{
		{Name: "旅兔", Cells: keeperRows},
		{Name: "提灯", Cells: lanternRows},
	})
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "lantern-rabbit.json"), append(raw, '\n'), 0o644)
}

// OpenedLayers reads a 2-layer OpenRaster sprite using pixeltool.PixelORAGrid.
func OpenedLayers(oraPath string) (*image.NRGBA, *image.NRGBA, error) {
	grid, err := pixeltool.PixelORAGrid(oraPath, 1)
	if err != nil {
		return nil, nil, err
	}
	if len(grid.Layers) < 2 {
		return nil, nil, fmt.Errorf("expected at least 2 layers in %s, got %d", oraPath, len(grid.Layers))
	}
	body := ImageFromPaletteRows(grid.Palette, grid.Layers[0].Rows)
	eyes := ImageFromPaletteRows(grid.Palette, grid.Layers[1].Rows)
	return body, eyes, nil
}

// Take cuts pixels inside polygon out of body and returns them as a separate cel.
func Take(body *image.NRGBA, polygon []Pt) *image.NRGBA {
	w, h := body.Rect.Dx(), body.Rect.Dy()
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	FillPolygonAlpha(mask, polygon, 255)
	cel := NewRGBA(w, h)
	PasteMask(cel, body, mask, 0, 0)
	ClearMask(body, mask)
	return cel
}

// SplitEyes separates left and right eye cels at x <= 23.
func SplitEyes(eyes *image.NRGBA) (*image.NRGBA, *image.NRGBA) {
	h := eyes.Rect.Dy()
	right := CloneNRGBA(eyes)
	left := Take(right, []Pt{{0, 0}, {23, 0}, {23, h - 1}, {0, h - 1}})
	return left, right
}

// RestoreHair fills in hair behind the resting arm silhouette.
func RestoreHair(body, arm *image.NRGBA) {
	w, h := body.Rect.Dx(), body.Rect.Dy()
	hair := NewRGBA(w, h)
	FillRect(hair, 0, 0, w-1, h-1, MustHex("#5e444d"))
	FillPolygon(hair, []Pt{{11, 36}, {14, 37}, {13, 41}, {10, 46}, {9, 49}, {12, 51}, {14, 49}, {15, 44}, {17, 40}, {18, 37}, {19, 40}, {17, 46}, {17, 51}, {13, 54}, {7, 52}, {7, 46}}, MustHex("#816268"))
	FillPolygon(hair, []Pt{{11, 41}, {13, 38}, {15, 38}, {13, 44}, {11, 47}, {12, 50}, {10, 50}, {9, 48}, {9, 46}}, MustHex("#967577"))
	FillPolygon(hair, []Pt{{18, 39}, {20, 40}, {20, 45}, {16, 49}, {15, 49}, {16, 45}, {17, 41}}, MustHex("#713f61"))
	PasteMask(body, hair, AlphaChannel(arm), 0, 0)
}

// SplitLegs cuts left and right legs out of body.
func SplitLegs(body *image.NRGBA) (*image.NRGBA, *image.NRGBA) {
	left := Take(body, []Pt{{19, 58}, {22, 58}, {23, 60}, {23, 68}, {22, 69}, {17, 69}, {16, 67}, {16, 64}, {17, 63}, {17, 60}})
	right := Take(body, []Pt{{25, 58}, {29, 58}, {31, 60}, {31, 65}, {32, 66}, {31, 69}, {26, 69}, {25, 68}, {24, 64}, {24, 60}})
	return left, right
}

func direction(a, b PtF) PtF {
	dx, dy := b.X-a.X, b.Y-a.Y
	d := math.Hypot(dx, dy)
	if d == 0 {
		return PtF{1, 0}
	}
	return PtF{dx / d, dy / d}
}

// RaisedArm rasterizes an articulated sleeve and palm pose.
func RaisedArm(size Pt, elbow, wrist, palmTip PtF) *image.NRGBA {
	img := NewRGBA(size.X, size.Y)
	shoulder := PtF{15, 39}
	axis := direction(wrist, palmTip)
	cuffAxis := direction(elbow, wrist)
	bicepAxis := direction(shoulder, elbow)
	at := func(center, vec PtF, length, lateral float64) Pt {
		return Pt{
			X: int(math.Round(center.X + vec.X*length - vec.Y*lateral)),
			Y: int(math.Round(center.Y + vec.Y*length + vec.X*lateral)),
		}
	}
	palmPts := []Pt{
		at(wrist, axis, -1, -1), at(wrist, axis, 0, -2), at(wrist, axis, 2, -2),
		at(wrist, axis, 2, -1), at(wrist, axis, 4, -1), at(wrist, axis, 4, 1),
		at(wrist, axis, 3, 2), at(wrist, axis, 0, 2), at(wrist, axis, -1, 1),
	}
	FillPolygon(img, palmPts, MustHex("#ffe6d7"))
	StrokePolygon(img, palmPts, MustHex("#795061"))
	DrawLine(img, []Pt{at(wrist, axis, 1, 1), at(wrist, axis, 2, 1)}, MustHex("#e9b9ba"), 1)

	sleevePts := []Pt{
		at(shoulder, bicepAxis, -2, -2), at(shoulder, bicepAxis, -1, -4),
		at(elbow, cuffAxis, 0, -4), at(wrist, cuffAxis, 0, -2),
		at(wrist, cuffAxis, 0, 2), at(elbow, cuffAxis, 0, 3),
		at(shoulder, bicepAxis, -1, 4), at(shoulder, bicepAxis, -2, 2),
	}
	FillPolygon(img, sleevePts, MustHex("#f9e9f7"))
	StrokePolygon(img, sleevePts, MustHex("#4b2f43"))
	DrawLine(img, []Pt{at(shoulder, bicepAxis, 0, 2), at(elbow, cuffAxis, 0, 2), at(wrist, cuffAxis, -1, 1)}, MustHex("#d2a9d3"), 2)
	DrawLine(img, []Pt{at(wrist, cuffAxis, 0, -2), at(wrist, cuffAxis, 0, 2)}, MustHex("#c573ab"), 2)
	p := at(shoulder, bicepAxis, 0, -2)
	SetPoint(img, p.X, p.Y, MustHex("#a974a4"))
	return img
}

// PoseLeg shears and lifts a leg cel by (dx, lift).
func PoseLeg(cel *image.NRGBA, dx, lift int) *image.NRGBA {
	if dx == 0 && lift == 0 {
		return cel
	}
	box, ok := GetBBox(cel)
	if !ok {
		return NewRGBA(cel.Rect.Dx(), cel.Rect.Dy())
	}
	out := NewRGBA(cel.Rect.Dx(), cel.Rect.Dy())
	denom := float64(box.Max.Y - 1 - box.Min.Y)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		t := 0.0
		if denom > 0 {
			t = float64(y-box.Min.Y) / denom
		}
		strip := Crop(cel, image.Rect(box.Min.X, y, box.Max.X, y+1))
		Composite(out, strip, box.Min.X+int(math.Round(t*float64(dx))), y-int(math.Round(t*float64(lift))))
	}
	return out
}

// Place composites cel onto a ChibiSize canvas at ChibiOrigin + offset.
func Place(cel *image.NRGBA, offset Pt) *image.NRGBA {
	out := NewRGBA(ChibiSize.X, ChibiSize.Y)
	Composite(out, cel, ChibiOrigin.X+offset.X, ChibiOrigin.Y+offset.Y)
	return out
}

// SleeveCut extracts a sleeve from body using per-row [left, right] spans starting at y=42.
func SleeveCut(body *image.NRGBA, spans [][2]int) *image.NRGBA {
	w, h := body.Rect.Dx(), body.Rect.Dy()
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	for i, sp := range spans {
		y := 42 + i
		if y < 0 || y >= h {
			continue
		}
		l, r := sp[0], sp[1]
		if l > r {
			l, r = r, l
		}
		for x := l; x <= r; x++ {
			if x >= 0 && x < w {
				mask.Pix[y*mask.Stride+x] = 255
			}
		}
	}
	out := NewRGBA(w, h)
	PasteMask(out, body, mask, 0, 0)
	return out
}

// FillHair fills hair behind the cut sleeve on side (0=left, 1=right).
func FillHair(body, sleeve *image.NRGBA, side int) {
	w, h := body.Rect.Dx(), body.Rect.Dy()
	patch := NewRGBA(w, h)
	FillRect(patch, 0, 0, w-1, h-1, MustHex("#583c4c"))
	pts := func(seq []Pt) []Pt {
		out := make([]Pt, len(seq))
		for i, p := range seq {
			if side == 0 {
				out[i] = p
			} else {
				out[i] = Pt{46 - p.X, p.Y}
			}
		}
		return out
	}
	FillPolygon(patch, pts([]Pt{{10, 40}, {14, 41}, {13, 44}, {10, 47}, {9, 51}, {13, 52}, {17, 47}, {18, 42}}), MustHex("#8a6c74"))
	FillPolygon(patch, pts([]Pt{{12, 42}, {15, 42}, {15, 45}, {12, 49}, {10, 51}, {11, 47}}), MustHex("#a7898a"))
	FillPolygon(patch, pts([]Pt{{17, 42}, {20, 43}, {20, 48}, {14, 52}, {15, 49}, {16, 47}}), MustHex("#65435c"))
	PasteMask(body, patch, AlphaChannel(sleeve), 0, 0)
}

func separatedFromImages(oldBody, eyes *image.NRGBA) ([2]*image.NRGBA, [2]*image.NRGBA, *image.NRGBA, [2]*image.NRGBA, [2]*image.NRGBA, *image.NRGBA) {
	base := CloneNRGBA(oldBody)
	ll, rl := SplitLegs(base)
	sleeves := [2]*image.NRGBA{SleeveCut(base, LeftSleeve), SleeveCut(base, RightSleeve)}
	for side, sl := range sleeves {
		FillHair(base, sl, side)
	}
	tails := [2]*image.NRGBA{
		Take(base, []Pt{{8, 57}, {17, 57}, {17, 64}, {15, 66}, {11, 66}, {8, 61}}),
		Take(base, []Pt{{30, 57}, {39, 57}, {40, 62}, {37, 66}, {33, 66}, {30, 63}}),
	}
	legs := [2]*image.NRGBA{ll, rl}
	shoes := [2]*image.NRGBA{
		Take(legs[0], []Pt{{0, AnkleY}, {46, AnkleY}, {46, 70}, {0, 70}}),
		Take(legs[1], []Pt{{0, AnkleY}, {46, AnkleY}, {46, 70}, {0, 70}}),
	}
	return legs, shoes, base, sleeves, tails, eyes
}

// Separated loads an ORA sprite and separates it into legs, shoes, trunk, sleeves, tails, and eyes.
func Separated(oraPath string) ([2]*image.NRGBA, [2]*image.NRGBA, *image.NRGBA, [2]*image.NRGBA, [2]*image.NRGBA, *image.NRGBA, error) {
	body, eyes, err := OpenedLayers(oraPath)
	if err != nil {
		return [2]*image.NRGBA{}, [2]*image.NRGBA{}, nil, [2]*image.NRGBA{}, [2]*image.NRGBA{}, nil, err
	}
	legs, shoes, base, sleeves, tails, ey := separatedFromImages(body, eyes)
	return legs, shoes, base, sleeves, tails, ey, nil
}

// FlexibleCel bends and shortens a cel below firstRow.
func FlexibleCel(cel *image.NRGBA, firstRow, horizontal, shortening int) *image.NRGBA {
	if horizontal == 0 && shortening == 0 {
		return cel
	}
	box, ok := GetBBox(cel)
	if !ok {
		return NewRGBA(cel.Rect.Dx(), cel.Rect.Dy())
	}
	out := NewRGBA(cel.Rect.Dx(), cel.Rect.Dy())
	bottom := box.Max.Y - 1
	outBottom := bottom - shortening
	if outBottom <= firstRow {
		return out
	}
	for y := firstRow; y <= outBottom; y++ {
		w := float64(y-firstRow) / float64(outBottom-firstRow)
		sy := int(math.Round(float64(firstRow) + w*float64(bottom-firstRow)))
		strip := Crop(cel, image.Rect(box.Min.X, sy, box.Max.X, sy+1))
		Composite(out, strip, box.Min.X+int(math.Round(w*float64(horizontal))), y)
	}
	return out
}

// PlantedLeg stretches calf between body rootY and ankle position while shifting shoe rigidly.
func PlantedLeg(calf, shoe *image.NRGBA, dx, lift, rootY int) (*image.NRGBA, *image.NRGBA) {
	leg := NewRGBA(calf.Rect.Dx(), calf.Rect.Dy())
	box, ok := GetBBox(calf)
	start, end := 58+rootY, AnkleY-lift
	if ok && end > start {
		for y := start; y <= end; y++ {
			w := float64(y-start) / float64(end-start)
			sy := int(math.Round(58 + w*float64(AnkleY-1-58)))
			strip := Crop(calf, image.Rect(box.Min.X, sy, box.Max.X, sy+1))
			Composite(leg, strip, box.Min.X+int(math.Round(w*float64(dx))), y)
		}
	}
	boot := NewRGBA(shoe.Rect.Dx(), shoe.Rect.Dy())
	Composite(boot, shoe, dx, -lift)
	return leg, boot
}

// SwingPair applies FlexibleCel symmetrically to a left/right cel pair.
func SwingPair(pair [2]*image.NRGBA, row int, move Pt) [2]*image.NRGBA {
	return [2]*image.NRGBA{
		FlexibleCel(pair[0], row, -move.X, move.Y),
		FlexibleCel(pair[1], row, move.X, move.Y),
	}
}

// AtJoint rotates and translates cel using nearest-neighbor inverse affine sampling.
func AtJoint(cel *image.NRGBA, origin, target PtF, angleDeg float64) *image.NRGBA {
	if angleDeg == 0 && origin == target {
		return cel
	}
	rad := angleDeg * math.Pi / 180.0
	c, s := math.Cos(rad), math.Sin(rad)
	ox, oy := origin.X, origin.Y
	tx, ty := target.X, target.Y
	a, b, txOff := c, s, ox+0.5-c*(tx+0.5)-s*(ty+0.5)
	d, e, tyOff := -s, c, oy+0.5+s*(tx+0.5)-c*(ty+0.5)
	out := NewRGBA(ChibiSize.X, ChibiSize.Y)
	sw, sh := cel.Rect.Dx(), cel.Rect.Dy()
	for y := 0; y < ChibiSize.Y; y++ {
		yf := float64(y) + 0.5
		for x := 0; x < ChibiSize.X; x++ {
			xf := float64(x) + 0.5
			sx := int(math.Floor(a*xf + b*yf + txOff))
			sy := int(math.Floor(d*xf + e*yf + tyOff))
			if sx >= 0 && sy >= 0 && sx < sw && sy < sh {
				SetPoint(out, x, y, GetPoint(cel, sx, sy))
			}
		}
	}
	return out
}

// SkinMask returns a binary mask for peach skin pixels.
func SkinMask(img *image.NRGBA) *image.Alpha {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	m := image.NewAlpha(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := GetPoint(img, x, y)
			if p.A == 255 && p.R >= 238 && p.R > p.G && p.G > p.B && p.G >= 195 {
				m.Pix[y*m.Stride+x] = 255
			}
		}
	}
	return m
}

// Arm holds the split shoulder ruffle, puff forearm, and hand for one side.
type Arm struct {
	Side         int
	Cap          *image.NRGBA
	Puff         *image.NRGBA
	Palm         *image.NRGBA
	NeutralPalm  *image.NRGBA
	NeutralFull  *image.NRGBA
	ShoulderSkin *image.Alpha
}

// Shoulder returns the shoulder joint pivot on the ChibiSize canvas.
func (a *Arm) Shoulder() PtF {
	sx := 17.0
	if a.Side != 0 {
		sx = 30.0
	}
	return PtF{sx + float64(ChibiOrigin.X), 37.0 + float64(ChibiOrigin.Y)}
}

// Joints computes (shoulder, elbow, wrist) positions for upper/forearm angles.
func (a *Arm) Joints(angles [2]float64) [3]PtF {
	sign := -1.0
	if a.Side != 0 {
		sign = 1.0
	}
	seg := math.Hypot(3, 5)
	sh := a.Shoulder()
	x, y := sh.X, sh.Y
	pts := [3]PtF{sh}
	for i, deg := range angles {
		rad := deg * math.Pi / 180.0
		x += sign * seg * math.Sin(rad)
		y += seg * math.Cos(rad)
		pts[i+1] = PtF{x, y}
	}
	return pts
}

// Pose renders (hand, sleeve) for the given joint angles.
func (a *Arm) Pose(angles [2]float64) (*image.NRGBA, *image.NRGBA) {
	if angles == ArmAngles["rest"] {
		return a.NeutralPalm, a.NeutralFull
	}
	turn := 1.0
	if a.Side != 0 {
		turn = -1.0
	}
	j := a.Joints(angles)
	j0 := a.Joints(ArmAngles["rest"])
	sleeve := CloneNRGBA(AtJoint(a.Cap, j[0], j[0], turn*(angles[0]-RestAngle)))
	outward := -1
	if a.Side != 0 {
		outward = 1
	}
	for _, st := range []struct {
		dy int
		c  string
	}{{-1, "#e6cbe7"}, {0, "#deb2cd"}, {1, "#c0719c"}} {
		y := int(j[0].Y) + st.dy
		minX, maxX := ChibiSize.X, -1
		if y >= 0 && y < ChibiSize.Y {
			for x := 0; x < ChibiSize.X; x++ {
				if a.ShoulderSkin.Pix[y*a.ShoulderSkin.Stride+x] != 0 {
					if x < minX {
						minX = x
					}
					if x > maxX {
						maxX = x
					}
				}
			}
		}
		if maxX < 0 {
			continue
		}
		edge := minX - 1
		if a.Side != 0 {
			edge = maxX + 1
		}
		for dist := 0; dist < 4; dist++ {
			x := edge + outward*dist
			if GetPoint(sleeve, x, y).A != 0 {
				if dist > 0 {
					DrawSegment(sleeve, edge, y, x-outward, y, MustHex(st.c), 1)
				}
				break
			}
		}
	}
	ClearMask(sleeve, a.ShoulderSkin)
	Composite(sleeve, AtJoint(a.Puff, j0[1], j[1], turn*(angles[1]-RestAngle)), 0, 0)
	hand := AtJoint(a.Palm, j0[2], j[2], turn*(angles[1]-RestAngle))
	return hand, sleeve
}

// SplitArm separates a resting sleeve into upper cap, puff forearm, and moving palm.
func SplitArm(original, body, lower *image.NRGBA, side int) *Arm {
	w, h := original.Rect.Dx(), original.Rect.Dy()
	capImg := NewRGBA(w, h)
	for i, sp := range CapRows[side] {
		y := 37 + i
		strip := Crop(original, image.Rect(sp[0], y, sp[1]+1, y+1))
		Composite(capImg, strip, sp[0], y)
	}
	FillHair(body, capImg, side)
	xFn := func(n int) int {
		if side != 0 {
			return 47 - n
		}
		return n
	}
	hair := NewRGBA(w, h)
	FillPolygon(hair, []Pt{{xFn(10), 45}, {xFn(14), 39}, {xFn(15), 36}, {xFn(18), 36}, {xFn(17), 41}, {xFn(13), 46}}, MustHex("#7f616a"))
	DrawLine(hair, []Pt{{xFn(11), 45}, {xFn(15), 40}, {xFn(16), 37}}, MustHex("#8a6c74"), 1)
	capA := AlphaChannel(capImg)
	lowA := AlphaChannel(lower)
	hairA := AlphaChannel(hair)
	combo := image.NewAlpha(image.Rect(0, 0, w, h))
	for i := range combo.Pix {
		m := capA.Pix[i]
		if lowA.Pix[i] > m {
			m = lowA.Pix[i]
		}
		combo.Pix[i] = uint8(int(hairA.Pix[i]) * int(m) / 255)
	}
	PasteMask(body, hair, combo, 0, 0)

	x0 := 12
	if side != 0 {
		x0 = 27
	}
	skin := image.NewAlpha(image.Rect(0, 0, w, h))
	sub := SkinMask(Crop(original, image.Rect(x0, 33, x0+9, 42)))
	for y := 0; y < 9; y++ {
		for x := 0; x < 9; x++ {
			skin.Pix[(33+y)*skin.Stride+(x0+x)] = sub.Pix[y*sub.Stride+x]
		}
	}
	PasteMask(body, original, skin, 0, 0)
	shoulderSkin := image.NewAlpha(image.Rect(0, 0, ChibiSize.X, ChibiSize.Y))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := x+ChibiOrigin.X, y+ChibiOrigin.Y
			if dx >= 0 && dy >= 0 && dx < ChibiSize.X && dy < ChibiSize.Y {
				shoulderSkin.Pix[dy*shoulderSkin.Stride+dx] = skin.Pix[y*skin.Stride+x]
			}
		}
	}

	fullLocal := CloneNRGBA(capImg)
	Composite(fullLocal, lower, 0, 0)
	full := Place(fullLocal, Pt{})
	palm := NewRGBA(ChibiSize.X, ChibiSize.Y)
	rows := [5][2]int{{9, 10}, {8, 13}, {8, 13}, {9, 12}, {10, 11}}
	if side != 0 {
		rows = [5][2]int{{37, 38}, {34, 39}, {34, 39}, {35, 38}, {36, 37}}
	}
	for i, sp := range rows {
		y := 47 + i
		for col := sp[0]; col <= sp[1]; col++ {
			px, py := col+ChibiOrigin.X, y+ChibiOrigin.Y
			SetPoint(palm, px, py, GetPoint(full, px, py))
			if y > 47 {
				SetPoint(full, px, py, color.NRGBA{})
			}
		}
	}
	upper := Place(capImg, Pt{})
	ex := 14 + ChibiOrigin.X
	if side != 0 {
		ex = 33 + ChibiOrigin.X
	}
	ey := 42 + ChibiOrigin.Y
	outline := MustHex("#513446")
	upperJoint := NewRGBA(ChibiSize.X, ChibiSize.Y)
	FillEllipse(upperJoint, ex-2, ey-3, ex+2, ey+2, MustHex("#efd9ee"), &outline)
	Composite(upperJoint, upper, 0, 0)
	puff := NewRGBA(ChibiSize.X, ChibiSize.Y)
	FillEllipse(puff, ex-3, ey-2, ex+3, ey+3, MustHex("#efd9ee"), &outline)
	row := 42 + ChibiOrigin.Y
	Composite(puff, Crop(full, image.Rect(0, row, ChibiSize.X, 48+ChibiOrigin.Y)), 0, row)
	for _, pt := range []Pt{{19, 42}, {9, 46}, {8, 47}, {9, 47}, {10, 47}, {16, 47}} {
		SetPoint(puff, xFn(pt.X)+ChibiOrigin.X, pt.Y+ChibiOrigin.Y, color.NRGBA{})
	}
	DrawSegment(puff, xFn(10)+ChibiOrigin.X, 46+ChibiOrigin.Y, xFn(13)+ChibiOrigin.X, 48+ChibiOrigin.Y, MustHex("#b25b87"), 2)
	movingPalm := CloneNRGBA(palm)
	wx, wy := xFn(11)+ChibiOrigin.X, 47+ChibiOrigin.Y
	FillRect(movingPalm, wx-1, wy-1, wx+1, wy, MustHex("#fde7db"))
	return &Arm{
		Side:         side,
		Cap:          upperJoint,
		Puff:         puff,
		Palm:         movingPalm,
		NeutralPalm:  palm,
		NeutralFull:  full,
		ShoulderSkin: shoulderSkin,
	}
}

// MotionFrame is one interpolated cheer frame.
type MotionFrame struct {
	Beat       int
	Sample     int
	Angles     [4]float64
	Y          int
	DurationMS int
}

// MotionFrames expands CheerBeats into joint-arc subdivided motion frames.
func MotionFrames() []MotionFrame {
	var out []MotionFrame
	for i, beat := range CheerBeats {
		duration := beat.Ticks * 20
		la, ra := ArmAngles[beat.Left], ArmAngles[beat.Right]
		a := [4]float64{la[0], la[1], ra[0], ra[1]}
		ni := i + 1
		if ni >= len(CheerBeats) {
			ni = len(CheerBeats) - 1
		}
		nb := CheerBeats[ni]
		nl, nr := ArmAngles[nb.Left], ArmAngles[nb.Right]
		b := [4]float64{nl[0], nl[1], nr[0], nr[1]}
		maxDiff := 0.0
		for k := 0; k < 4; k++ {
			if d := math.Abs(b[k] - a[k]); d > maxDiff {
				maxDiff = d
			}
		}
		count := int(math.Ceil(maxDiff / 25.0))
		if count < 1 {
			count = 1
		}
		transit := count * 32
		if duration < transit {
			transit = duration
		}
		for j := 0; j < count; j++ {
			t := float64(j) / float64(count)
			var ang [4]float64
			for k := 0; k < 4; k++ {
				ang[k] = a[k] + (b[k]-a[k])*t
			}
			ms := (j+1)*transit/count - j*transit/count
			if j == 0 {
				ms += duration - transit
			}
			out = append(out, MotionFrame{
				Beat:       i,
				Sample:     j,
				Angles:     ang,
				Y:          int(math.Round(float64(beat.Y) + float64(nb.Y-beat.Y)*t)),
				DurationMS: ms,
			})
		}
	}
	return out
}

// syntheticPeachSprite builds a minimal valid 47×70 layered chibi sprite for self-contained runs.
func syntheticPeachSprite() (*image.NRGBA, *image.NRGBA) {
	body := NewRGBA(47, 70)
	eyes := NewRGBA(47, 70)
	hair := MustHex("#7f616a")
	dress := MustHex("#f9e9f7")
	cuff := MustHex("#c573ab")
	skin := MustHex("#ffe0d0")
	shoe := MustHex("#583c4c")
	eyeCol := MustHex("#4b2f43")

	FillPolygon(body, []Pt{{10, 10}, {36, 10}, {39, 55}, {7, 55}}, hair)
	FillEllipse(body, 14, 14, 32, 34, skin, nil)
	// Shoulders (match SkinMask thresholds r>=238, r>g>b, g>=195).
	FillRect(body, 12, 33, 20, 41, skin)
	FillRect(body, 27, 33, 35, 41, skin)
	FillPolygon(body, []Pt{{13, 35}, {33, 35}, {38, 61}, {9, 61}}, dress)
	// Sleeves.
	FillRect(body, 10, 37, 19, 50, dress)
	FillRect(body, 29, 37, 38, 50, dress)
	FillRect(body, 10, 47, 13, 50, skin)
	FillRect(body, 35, 47, 38, 50, skin)
	FillSegment := func(y, x0, x1 int, c color.NRGBA) { DrawSegment(body, x0, y, x1, y, c, 1) }
	FillSegment(47, 10, 14, cuff)
	FillSegment(47, 34, 38, cuff)
	// Legs & shoes.
	FillRect(body, 17, 58, 22, 62, skin)
	FillRect(body, 25, 58, 30, 62, skin)
	FillRect(body, 17, 63, 22, 68, shoe)
	FillRect(body, 25, 63, 31, 68, shoe)
	// Eyes.
	FillRect(eyes, 17, 23, 20, 26, eyeCol)
	FillRect(eyes, 27, 23, 30, 26, eyeCol)
	return body, eyes
}

func timelineAction(name string, loop bool, steps []struct {
	pose string
	ms   int
}) map[string]any {
	frames := make([]map[string]any, len(steps))
	for i, s := range steps {
		frames[i] = map[string]any{"pose": s.pose, "duration_ms": s.ms}
	}
	return map[string]any{"name": name, "loop": loop, "frames": frames}
}

// GeneratePeachChibiAnimation generates chibi action cels and timeline.json into outDir.
func GeneratePeachChibiAnimation(outDir string) error {
	return GeneratePeachChibiAnimationFrom("", "", outDir)
}

// GeneratePeachChibiAnimationFrom builds chibi animations from ORA files (or synthetic if empty).
func GeneratePeachChibiAnimationFrom(idlePath, blinkPath, outDir string) error {
	var body, eyes, closed *image.NRGBA
	var err error
	if idlePath != "" && blinkPath != "" {
		body, eyes, err = OpenedLayers(idlePath)
		if err != nil {
			return err
		}
		_, closed, err = OpenedLayers(blinkPath)
		if err != nil {
			return err
		}
	} else {
		body, eyes = syntheticPeachSprite()
		closed = NewRGBA(47, 70)
		DrawSegment(closed, 17, 25, 20, 25, MustHex("#4b2f43"), 1)
		DrawSegment(closed, 27, 25, 30, 25, MustHex("#4b2f43"), 1)
	}
	ll, rl := SplitLegs(body)
	arm := Take(body, []Pt{{12, 37}, {15, 37}, {17, 38}, {18, 40}, {19, 42}, {18, 47}, {16, 48}, {14, 50}, {14, 51}, {10, 51}, {8, 50}, {8, 47}, {10, 45}, {10, 42}, {11, 40}})
	RestoreHair(body, arm)
	le, re := SplitEyes(eyes)
	lc, rc := SplitEyes(closed)
	armPoses := map[string]*image.NRGBA{
		"lower": RaisedArm(Pt{body.Rect.Dx(), body.Rect.Dy()}, PtF{11, 41}, PtF{8, 45}, PtF{6, 47}),
		"out":   RaisedArm(Pt{body.Rect.Dx(), body.Rect.Dy()}, PtF{10, 41}, PtF{5, 39}, PtF{2, 38}),
		"up":    RaisedArm(Pt{body.Rect.Dx(), body.Rect.Dy()}, PtF{10, 42}, PtF{5, 35}, PtF{3, 32}),
		"tilt":  RaisedArm(Pt{body.Rect.Dx(), body.Rect.Dy()}, PtF{10, 42}, PtF{6, 35}, PtF{7, 31}),
	}
	if err := os.MkdirAll(filepath.Join(outDir, "cels"), 0o755); err != nil {
		return err
	}
	files := make(map[string]string)
	poses := make(map[string]map[string]string)
	addPose := func(name, gesture string, eyelids [2]*image.NRGBA, offset Pt, feet [2]Pt) error {
		cels := [6]*image.NRGBA{
			PoseLeg(ll, feet[0].X, feet[0].Y),
			PoseLeg(rl, feet[1].X, feet[1].Y),
			body, arm, eyelids[0], eyelids[1],
		}
		if gesture != "" {
			cels[3] = armPoses[gesture]
		}
		names := make(map[string]string, 6)
		for i, layer := range ChibiLayers {
			placed := Place(cels[i], offset)
			hash := ImageSHA256(placed, false, 32)
			rel, ok := files[hash]
			if !ok {
				rel = fmt.Sprintf("cels/cel-%03d.png", len(files))
				if err := SavePNG(filepath.Join(outDir, rel), placed); err != nil {
					return err
				}
				files[hash] = rel
			}
			names[layer] = rel
		}
		poses[name] = names
		return nil
	}
	open := [2]*image.NRGBA{le, re}
	shut := [2]*image.NRGBA{lc, rc}
	_ = addPose("rest", "", open, Pt{}, [2]Pt{})
	_ = addPose("eyes-closed", "", shut, Pt{}, [2]Pt{})
	_ = addPose("idle-breath", "", open, Pt{0, -1}, [2]Pt{{0, -1}, {0, -1}})
	for _, g := range []string{"lower", "out", "up", "tilt"} {
		_ = addPose("arm-"+g, g, open, Pt{}, [2]Pt{})
	}
	for _, st := range []struct {
		name string
		off  Pt
		feet [2]Pt
	}{
		{"left-contact", Pt{-1, 0}, [2]Pt{{-1, 0}, {1, 1}}},
		{"left-down", Pt{-1, 1}, [2]Pt{{-1, 1}, {1, 3}}},
		{"right-pass", Pt{0, 0}, [2]Pt{{0, 0}, {1, 4}}},
		{"right-up", Pt{0, -1}, [2]Pt{{0, -1}, {1, 2}}},
		{"right-contact", Pt{1, 0}, [2]Pt{{-1, 1}, {1, 0}}},
		{"right-down", Pt{1, 1}, [2]Pt{{-1, 3}, {1, 1}}},
		{"left-pass", Pt{0, 0}, [2]Pt{{-1, 4}, {0, 0}}},
		{"left-up", Pt{0, -1}, [2]Pt{{-1, 2}, {0, -1}}},
	} {
		_ = addPose(st.name, "", open, st.off, st.feet)
	}
	_ = addPose("crouch", "", open, Pt{0, 2}, [2]Pt{{-1, 2}, {1, 2}})
	_ = addPose("takeoff", "lower", open, Pt{0, -3}, [2]Pt{{-1, 0}, {1, 1}})
	_ = addPose("air-top", "out", open, Pt{0, -7}, [2]Pt{{-1, 2}, {1, 2}})
	_ = addPose("air-fall", "lower", open, Pt{0, -4}, [2]Pt{{-1, 1}, {1, 0}})
	_ = addPose("land", "", open, Pt{0, 1}, [2]Pt{{-1, 1}, {1, 1}})

	actions := []map[string]any{
		timelineAction("idle", true, []struct {
			pose string
			ms   int
		}{{"rest", 700}, {"idle-breath", 400}, {"rest", 300}, {"eyes-closed", 100}, {"rest", 650}}),
		timelineAction("wave", false, []struct {
			pose string
			ms   int
		}{{"rest", 450}, {"arm-lower", 150}, {"arm-out", 150}, {"arm-up", 200}, {"arm-tilt", 180}, {"arm-up", 180}, {"arm-tilt", 180}, {"arm-up", 180}, {"arm-out", 150}, {"arm-lower", 150}, {"rest", 450}}),
		timelineAction("step", true, []struct {
			pose string
			ms   int
		}{{"left-contact", 130}, {"left-down", 100}, {"right-pass", 150}, {"right-up", 120}, {"right-contact", 130}, {"right-down", 100}, {"left-pass", 150}, {"left-up", 120}}),
		timelineAction("hop", false, []struct {
			pose string
			ms   int
		}{{"rest", 350}, {"crouch", 160}, {"takeoff", 90}, {"air-top", 130}, {"air-fall", 90}, {"land", 90}, {"crouch", 100}, {"rest", 450}}),
	}
	doc := map[string]any{
		"format":  pixeltool.AnimationFormat,
		"size":    [2]int{ChibiSize.X, ChibiSize.Y},
		"layers":  ChibiLayers,
		"poses":   poses,
		"actions": actions,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "timeline.json"), append(raw, '\n'), 0o644)
}

// GeneratePeachFairyWalk generates the 8-frame front-view walk poses into outDir.
func GeneratePeachFairyWalk(outDir string) error {
	return GeneratePeachFairyWalkFrom("", outDir)
}

// GeneratePeachFairyWalkFrom builds walk poses from an ORA sprite (or synthetic if empty).
func GeneratePeachFairyWalkFrom(idlePath, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	var body, eyes *image.NRGBA
	var err error
	if idlePath != "" {
		body, eyes, err = OpenedLayers(idlePath)
		if err != nil {
			return err
		}
	} else {
		body, eyes = syntheticPeachSprite()
	}
	legs, shoes, base, sleeves, tails, ey := separatedFromImages(body, eyes)
	type walkFrame struct {
		name  string
		cels  []*image.NRGBA
		hold  int
		state map[string]any
	}
	frames := make([]walkFrame, 0, len(WalkSteps)+1)
	rest := make([]*image.NRGBA, 0, 10)
	for _, c := range []*image.NRGBA{legs[0], legs[1], shoes[0], shoes[1], base, sleeves[0], sleeves[1], tails[0], tails[1], ey} {
		rest = append(rest, Place(c, Pt{}))
	}
	frames = append(frames, walkFrame{"站立", rest, 170, map[string]any{"support": "双脚", "body_y": 0, "left_lift": 0, "right_lift": 0}})
	for _, st := range WalkSteps {
		ll, ls := PlantedLeg(legs[0], shoes[0], st.Left.X, st.Left.Y, st.RootY)
		rl, rs := PlantedLeg(legs[1], shoes[1], st.Right.X, st.Right.Y, st.RootY)
		shortL := 0
		if st.Wings.X < 0 {
			shortL = 1
		}
		shortR := 0
		if st.Wings.Y < 0 {
			shortR = 1
		}
		aL := FlexibleCel(sleeves[0], 42, st.Wings.X, shortL)
		aR := FlexibleCel(sleeves[1], 42, -st.Wings.Y, shortR)
		hL := FlexibleCel(tails[0], 57, st.Trails.X, 0)
		hR := FlexibleCel(tails[1], 57, st.Trails.Y, 0)
		cels := []*image.NRGBA{
			Place(ll, Pt{}), Place(rl, Pt{}), Place(ls, Pt{}), Place(rs, Pt{}),
			Place(base, Pt{0, st.RootY}), Place(aL, Pt{0, st.RootY}), Place(aR, Pt{0, st.RootY}),
			Place(hL, Pt{0, st.RootY}), Place(hR, Pt{0, st.RootY}), Place(ey, Pt{0, st.RootY}),
		}
		support := "右脚"
		if st.Left.Y == 0 && st.Right.Y == 0 {
			support = "双脚"
		} else if st.Left.Y == 0 {
			support = "左脚"
		}
		frames = append(frames, walkFrame{st.Name, cels, st.Duration, map[string]any{
			"support": support, "body_y": st.RootY,
			"left_lift": st.Left.Y, "right_lift": st.Right.Y,
			"left_x": st.Left.X, "right_x": st.Right.X,
		}})
	}

	states := make(map[string]map[string]any, len(frames))
	sheet := NewRGBA(ChibiSize.X*4, ChibiSize.Y*2)
	for i, fr := range frames {
		named := make([]pixeltool.NamedCells, len(WalkLayers))
		for li, lname := range WalkLayers {
			named[li] = pixeltool.NamedCells{Name: lname, Cells: Cells(fr.cels[li])}
		}
		grid, err := pixeltool.PaletteDocument(fr.name, named)
		if err != nil {
			return err
		}
		file := fmt.Sprintf("pose-%02d.json", i)
		raw, err := json.MarshalIndent(grid, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(outDir, file), append(raw, '\n'), 0o644); err != nil {
			return err
		}
		st := map[string]any{"grid": file, "duration_ms": fr.hold}
		for k, v := range fr.state {
			st[k] = v
		}
		states[fr.name] = st
		if i > 0 {
			idx := i - 1
			Composite(sheet, CompositeLayers(fr.cels, ChibiSize), (idx%4)*ChibiSize.X, (idx/4)*ChibiSize.Y)
		}
	}
	if err := SavePNG(filepath.Join(outDir, "步态八帧.png"), ResizeNearest(sheet, sheet.Rect.Dx()*2, sheet.Rect.Dy()*2)); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(states, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "poses.json"), append(raw, '\n'), 0o644)
}

// GeneratePeachFairyJump generates the 15-frame front-facing jump poses into outDir.
func GeneratePeachFairyJump(outDir string) error {
	return GeneratePeachFairyJumpFrom("", outDir)
}

// GeneratePeachFairyJumpFrom builds jump poses from an ORA sprite (or synthetic if empty).
func GeneratePeachFairyJumpFrom(idlePath, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	var body, eyes *image.NRGBA
	var err error
	if idlePath != "" {
		body, eyes, err = OpenedLayers(idlePath)
		if err != nil {
			return err
		}
	} else {
		body, eyes = syntheticPeachSprite()
	}
	legs, shoes, trunk, arms, hems, ey := separatedFromImages(body, eyes)
	for y := 63; y < trunk.Rect.Dy(); y++ {
		for x := 0; x < trunk.Rect.Dx(); x++ {
			p := GetPoint(trunk, x, y)
			if p.A != 0 {
				side := 0
				if x >= 24 {
					side = 1
				}
				SetPoint(shoes[side], x, y, p)
				SetPoint(trunk, x, y, color.NRGBA{})
			}
		}
	}
	hair := [2]*image.NRGBA{
		Take(trunk, []Pt{{0, 43}, {8, 43}, {10, 45}, {10, 50}, {11, 54}, {8, 56}, {0, 56}}),
		Take(trunk, []Pt{{46, 43}, {38, 43}, {36, 45}, {36, 49}, {35, 54}, {39, 56}, {46, 56}}),
	}
	at := func(cel *image.NRGBA, bodyY int) *image.NRGBA {
		out := NewRGBA(JumpSize.X, JumpSize.Y)
		Composite(out, cel, JumpOrigin.X, JumpOrigin.Y+bodyY)
		return out
	}

	const cols, zoom, labelH = 5, 3, 24
	tileW, tileH := JumpSize.X*zoom, JumpSize.Y*zoom+labelH
	preview := NewRGBA(cols*tileW, 3*tileH)
	FillRect(preview, 0, 0, preview.Rect.Dx()-1, preview.Rect.Dy()-1, MustHex("#eee3e4"))

	poses := make([]map[string]any, 0, len(JumpSchedule))
	for i, ph := range JumpSchedule {
		ll, ls := PlantedLeg(legs[0], shoes[0], ph.Left.X, ph.Left.Y, ph.BodyY)
		rl, rs := PlantedLeg(legs[1], shoes[1], ph.Right.X, ph.Right.Y, ph.BodyY)
		hp := SwingPair(hair, 43, ph.Hair)
		ap := SwingPair(arms, 42, ph.Sleeves)
		sp := SwingPair(hems, 57, ph.Skirt)
		cels := []*image.NRGBA{
			at(ll, 0), at(rl, 0), at(ls, 0), at(rs, 0),
			at(hp[0], ph.BodyY), at(hp[1], ph.BodyY),
			at(trunk, ph.BodyY),
			at(ap[0], ph.BodyY), at(ap[1], ph.BodyY),
			at(sp[0], ph.BodyY), at(sp[1], ph.BodyY),
			at(ey, ph.BodyY),
		}
		named := make([]pixeltool.NamedCells, len(JumpLayers))
		for li, lname := range JumpLayers {
			named[li] = pixeltool.NamedCells{Name: lname, Cells: Cells(cels[li])}
		}
		grid, err := pixeltool.PaletteDocument(ph.Name, named)
		if err != nil {
			return err
		}
		file := fmt.Sprintf("pose-%02d.json", i)
		raw, err := json.MarshalIndent(grid, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(outDir, file), append(raw, '\n'), 0o644); err != nil {
			return err
		}
		poses = append(poses, map[string]any{
			"name": ph.Name, "grid": file, "duration_ms": ph.DurationMS,
			"body_y": ph.BodyY, "left_shoe": [2]int{ph.Left.X, ph.Left.Y}, "right_shoe": [2]int{ph.Right.X, ph.Right.Y},
		})
		x, y := (i%cols)*tileW, (i/cols)*tileH
		ground := y + labelH + JumpGround*zoom
		DrawSegment(preview, x+15, ground, x+tileW-15, ground, MustHex("#bcaeb0"), 1)
		pic := ResizeNearest(CompositeLayers(cels, JumpSize), JumpSize.X*zoom, JumpSize.Y*zoom)
		Composite(preview, pic, x, y+labelH)
	}
	if err := SavePNG(filepath.Join(outDir, "起跳逐帧.png"), preview); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(poses, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "poses.json"), append(raw, '\n'), 0o644)
}

// GeneratePeachSleeves writes sample posed sleeve PNGs into outDir.
func GeneratePeachSleeves(outDir string) error {
	body, eyes := syntheticPeachSprite()
	_, _, trunk, sleeves, _, _ := separatedFromImages(body, eyes)
	left := SplitArm(body, trunk, sleeves[0], 0)
	right := SplitArm(body, trunk, sleeves[1], 1)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	for _, name := range []string{"rest", "low", "wide", "high"} {
		ang := ArmAngles[name]
		lh, ls := left.Pose(ang)
		rh, rs := right.Pose(ang)
		comp := CompositeLayers([]*image.NRGBA{Place(trunk, Pt{}), ls, rs, lh, rh}, ChibiSize)
		if err := SavePNG(filepath.Join(outDir, "sleeves-"+name+".png"), comp); err != nil {
			return err
		}
	}
	return nil
}

// GeneratePeachLiveCheer generates the two-handed cheer animation cels and timeline.json into outDir.
func GeneratePeachLiveCheer(outDir string) error {
	return GeneratePeachLiveCheerFrom("", "", outDir)
}

// GeneratePeachLiveCheerFrom builds the cheer animation from ORA files (or synthetic if empty).
func GeneratePeachLiveCheerFrom(idlePath, blinkPath, outDir string) error {
	var original, eyes, closed *image.NRGBA
	var err error
	if idlePath != "" && blinkPath != "" {
		original, eyes, err = OpenedLayers(idlePath)
		if err != nil {
			return err
		}
		_, closed, err = OpenedLayers(blinkPath)
		if err != nil {
			return err
		}
	} else {
		original, eyes = syntheticPeachSprite()
		closed = NewRGBA(47, 70)
		DrawSegment(closed, 17, 25, 20, 25, MustHex("#4b2f43"), 1)
		DrawSegment(closed, 27, 25, 30, 25, MustHex("#4b2f43"), 1)
	}
	legs, shoes, body, sleeves, tails, _ := separatedFromImages(original, eyes)
	rigs := [2]*Arm{
		SplitArm(original, body, sleeves[0], 0),
		SplitArm(original, body, sleeves[1], 1),
	}
	if err := os.MkdirAll(filepath.Join(outDir, "cels"), 0o755); err != nil {
		return err
	}
	flares := map[int]int{17: -1, 18: -1, 19: 1, 20: 2, 21: 3, 22: 3, 23: 2, 24: 1}
	poses := make(map[string]map[string]string)
	var steps []map[string]any
	pink := MustHex("#c0719c")

	for _, mf := range MotionFrames() {
		i := mf.Beat
		leftName, rightName := CheerBeats[i].Left, CheerBeats[i].Right
		feet := NewRGBA(ChibiSize.X, ChibiSize.Y)
		hems := NewRGBA(ChibiSize.X, ChibiSize.Y)
		airborne := i >= 17 && i <= 21
		flare := flares[i]
		for side := 0; side < 2; side++ {
			sign := -1
			if side == 1 {
				sign = 1
			}
			if airborne || mf.Y == 0 {
				Composite(feet, Place(legs[side], Pt{0, mf.Y}), 0, 0)
				Composite(feet, Place(shoes[side], Pt{0, mf.Y}), 0, 0)
			} else {
				pl, ps := PlantedLeg(legs[side], shoes[side], 0, 0, mf.Y)
				Composite(feet, Place(pl, Pt{}), 0, 0)
				Composite(feet, Place(ps, Pt{}), 0, 0)
			}
			Composite(hems, Place(FlexibleCel(tails[side], 57, sign*flare, 0), Pt{0, mf.Y}), 0, 0)
		}
		lh, ls := rigs[0].Pose([2]float64{mf.Angles[0], mf.Angles[1]})
		rh, rs := rigs[1].Pose([2]float64{mf.Angles[2], mf.Angles[3]})
		mouth := NewRGBA(ChibiSize.X, ChibiSize.Y)
		if (i >= 5 && i <= 14) || (i >= 17 && i <= 22) {
			FillRect(mouth, 22+ChibiOrigin.X, 29+ChibiOrigin.Y, 24+ChibiOrigin.X, 30+ChibiOrigin.Y, MustHex("#a65986"))
			DrawSegment(mouth, 23+ChibiOrigin.X, 30+ChibiOrigin.Y, 24+ChibiOrigin.X, 30+ChibiOrigin.Y, MustHex("#fbcdd4"), 1)
		}
		petals := NewRGBA(ChibiSize.X, ChibiSize.Y)
		if i >= 17 && i <= 25 {
			t := float64(i-17) / 9.0
			for k, p := range [][4]float64{{10, 41, -8, -17}, {50, 43, 9, -15}, {12, 39, -3, -22}, {48, 39, 6, -23}} {
				px := int(math.Round(p[0] + p[2]*t))
				py := int(math.Round(p[1] + p[3]*math.Sin(t*math.Pi*0.8) + 3*t))
				SetPoint(petals, px, py, pink)
				if i-17 > 0 && i-17 < 8 {
					dx := -1
					if k%2 == 1 {
						dx = 1
					}
					DrawSegment(petals, px, py-1, px+dx, py-1, MustHex("#fbcdd4"), 1)
				}
			}
		}
		ey := eyes
		if i == 2 || i == 16 || i == 23 {
			ey = closed
		}
		shift := func(cel *image.NRGBA) *image.NRGBA {
			out := NewRGBA(ChibiSize.X, ChibiSize.Y)
			Composite(out, cel, 0, mf.Y)
			return out
		}
		cels := []*image.NRGBA{
			feet, Place(body, Pt{0, mf.Y}), hems, Place(ey, Pt{0, mf.Y}), shift(mouth),
			shift(lh), shift(rh), shift(ls), shift(rs), petals,
		}
		name := fmt.Sprintf("%02d-%d-%s-%s", i+1, mf.Sample, leftName, rightName)
		layerMap := make(map[string]string, len(CheerStack))
		for li, lname := range CheerStack {
			rel := "cels/" + ImageSHA256(cels[li], false, 16) + ".png"
			full := filepath.Join(outDir, rel)
			if _, err := os.Stat(full); err != nil {
				if err := SavePNG(full, cels[li]); err != nil {
					return err
				}
			}
			layerMap[lname] = rel
		}
		poses[name] = layerMap
		steps = append(steps, map[string]any{"pose": name, "duration_ms": mf.DurationMS})
	}
	contacts := []map[string]any{
		{"part": CheerLayers[3], "joint": CheerLayers[5], "min_visible": 10},
		{"part": CheerLayers[4], "joint": CheerLayers[6], "min_visible": 10},
	}
	timeline := map[string]any{
		"format":   pixeltool.AnimationFormat,
		"size":     [2]int{ChibiSize.X, ChibiSize.Y},
		"layers":   CheerStack,
		"poses":    poses,
		"contacts": contacts,
		"actions":  []map[string]any{{"name": "欢呼挥手", "loop": true, "frames": steps}},
	}
	raw, err := json.MarshalIndent(timeline, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "timeline.json"), append(raw, '\n'), 0o644)
}
