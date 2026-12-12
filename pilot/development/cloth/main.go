// Command cloth renders a fixed-step curtain experiment, with optional PNG artwork for UV testing.
package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"

	"dezirobroso/internal/cloth"
)

const (
	frameCount = 300
	fps        = 60
	columns    = 8
	rows       = 14
)

func main() {
	out := flag.String("out", "", "new directory for PNG frames and the verification report")
	texturePath := flag.String("texture", "", "optional RGBA PNG cloth artwork")
	flag.Parse()
	if *out == "" {
		log.Fatal("provide -out")
	}
	if err := run(*out, *texturePath); err != nil {
		log.Fatal(err)
	}
}

func run(out, texturePath string) error {
	texture := image.Image(sampleTexture())
	if texturePath != "" {
		file, err := os.Open(texturePath)
		if err != nil {
			return err
		}
		decoded, err := png.Decode(file)
		file.Close()
		if err != nil {
			return err
		}
		texture = decoded
	}
	mesh, err := cloth.NewStrip(columns, rows, cloth.Point{X: 78, Y: 50}, cloth.Point{X: 66, Y: 144})
	if err != nil {
		return err
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	for range 90 {
		mesh.Step(controls(0))
	}
	var worst cloth.Measurements
	var contacts, contactSteps int
	digest := sha256.New()
	var data [8]byte
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	tipMin, tipMax := math.Inf(1), math.Inf(-1)
	for frame := range frameCount {
		var input cloth.Controls
		for substep := range 2 {
			input = controls(float64(2*frame+substep) * cloth.TimeStep)
			projections := mesh.Step(input)
			if projections > 0 {
				contacts += projections
				contactSteps++
			}
			statistics := mesh.Measure(input)
			worst.PinError = max(worst.PinError, statistics.PinError)
			worst.BodyPenetration = max(worst.BodyPenetration, statistics.BodyPenetration)
			worst.EdgePenetration = max(worst.EdgePenetration, statistics.EdgePenetration)
			worst.StretchError = max(worst.StretchError, statistics.StretchError)
			worst.FlippedFaces = max(worst.FlippedFaces, statistics.FlippedFaces)
		}
		tip := mesh.Points[(rows-1)*columns+columns/2].X - input.AnchorOffset.X
		tipMin, tipMax = min(tipMin, tip), max(tipMax, tip)
		for _, point := range mesh.Points {
			for _, coordinate := range []float64{point.X, point.Y} {
				binary.LittleEndian.PutUint64(data[:], math.Float64bits(coordinate))
				digest.Write(data[:])
			}
		}
		framePath := filepath.Join(out, fmt.Sprintf("frame-%04d.png", frame))
		file, err := os.Create(framePath)
		if err != nil {
			return err
		}
		err = encoder.Encode(file, render(mesh, texture, input))
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	report, err := json.MarshalIndent(map[string]any{
		"method": "2D XPBD distance constraints", "fps": fps, "frames": frameCount,
		"fixed_steps_per_second": 120, "vertices": len(mesh.Points), "triangles": len(mesh.Triangles),
		"pin_error_px": worst.PinError, "vertex_penetration_px": worst.BodyPenetration,
		"sampled_edge_penetration_px": worst.EdgePenetration, "collision_projections": contacts, "timesteps_with_contact": contactSteps,
		"max_link_relative_error": worst.StretchError, "max_simultaneous_inverted_triangles": worst.FlippedFaces,
		"tip_travel_relative_to_anchor_px": tipMax - tipMin, "position_sequence_sha256": hex.EncodeToString(digest.Sum(nil)),
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "measurements.json"), append(report, '\n'), 0644)
}

func controls(t float64) cloth.Controls {
	right := 52 * min(max(t-0.45, 0), 0.65)
	left := 56 * min(max(t-2.25, 0), 0.75)
	x := right - left
	wind := -255.0
	if t >= 1.6 && t < 3.25 {
		wind = 252
	}
	return cloth.Controls{
		AnchorOffset: cloth.Point{X: x}, Acceleration: cloth.Point{X: wind + 28*math.Sin(t*3), Y: 310},
		Body: cloth.Capsule{X: 170 + x, Top: 100, Bottom: 150, Radius: 25},
	}
}

var dark = color.NRGBA{R: 92, G: 57, B: 84, A: 255}

func sampleTexture() *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 24, 48))
	pink := color.NRGBA{R: 231, G: 143, B: 178, A: 255}
	light := color.NRGBA{R: 255, G: 205, B: 223, A: 255}
	gold := color.NRGBA{R: 255, G: 218, B: 133, A: 255}
	paint := func(box image.Rectangle, clr color.NRGBA) {
		draw.Draw(img, box, image.NewUniform(clr), image.Point{}, draw.Src)
	}
	paint(img.Bounds(), dark)
	paint(image.Rect(1, 1, 23, 47), pink)
	paint(image.Rect(3, 2, 6, 46), light)
	paint(image.Rect(2, 42, 22, 45), light)
	for i, cell := range []image.Point{{13, 9}, {17, 22}, {12, 35}} {
		x, y := cell.X, cell.Y
		paint(image.Rect(x-1, y-3, x+2, y+4), light)
		paint(image.Rect(x-3, y-1, x+4, y+2), light)
		paint(image.Rect(x-1, y-1, x+2, y+2), gold)
		img.SetNRGBA(x+4-(i%2)*7, y+5, light)
	}
	return img
}

func render(mesh *cloth.Mesh, texture image.Image, input cloth.Controls) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 256, 224))
	background := color.NRGBA{R: 33, G: 31, B: 45, A: 255}
	body := color.NRGBA{R: 74, G: 79, B: 109, A: 255}
	outline := color.NRGBA{R: 96, G: 104, B: 140, A: 255}
	draw.Draw(img, img.Bounds(), image.NewUniform(background), image.Point{}, draw.Src)
	proxy := input.Body
	for y := int(proxy.Top - proxy.Radius); y <= int(proxy.Bottom+proxy.Radius); y++ {
		for x := int(proxy.X - proxy.Radius); x <= int(proxy.X+proxy.Radius); x++ {
			dx := float64(x) + .5 - proxy.X
			py := float64(y) + .5
			distance := math.Hypot(dx, py-max(proxy.Top, min(proxy.Bottom, py)))
			if distance < proxy.Radius-1.5 {
				img.SetNRGBA(x, y, body)
			} else if distance < proxy.Radius {
				img.SetNRGBA(x, y, outline)
			}
		}
	}
	layer := image.NewNRGBA(img.Bounds())
	for _, t := range mesh.Triangles {
		paintTriangle(layer, texture, mesh.Points[t[0]], mesh.Points[t[1]], mesh.Points[t[2]],
			mesh.UV[t[0]], mesh.UV[t[1]], mesh.UV[t[2]])
	}
	draw.Draw(img, img.Bounds(), layer, image.Point{}, draw.Over)
	hook := color.NRGBA{R: 248, G: 206, B: 140, A: 255}
	for _, p := range mesh.Points[:columns] {
		x, y := int(math.Round(p.X)), int(math.Round(p.Y))
		draw.Draw(img, image.Rect(x-1, y-3, x+2, y+1), image.NewUniform(hook), image.Point{}, draw.Src)
	}
	return img
}

func paintTriangle(dst *image.NRGBA, texture image.Image, a, b, c, ua, ub, uc cloth.Point) {
	box := image.Rect(int(math.Floor(min(a.X, b.X, c.X))), int(math.Floor(min(a.Y, b.Y, c.Y))),
		int(math.Ceil(max(a.X, b.X, c.X))), int(math.Ceil(max(a.Y, b.Y, c.Y)))).Intersect(dst.Bounds())
	ab, ac := b.Sub(a), c.Sub(a)
	area := ab.X*ac.Y - ab.Y*ac.X
	if math.Abs(area) < 1e-8 {
		return
	}
	du, dv := ub.Sub(ua), uc.Sub(ua)
	bounds := texture.Bounds()
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			p := (cloth.Point{X: float64(x) + 0.5, Y: float64(y) + 0.5}).Sub(a)
			u := (p.X*ac.Y - p.Y*ac.X) / area
			v := (ab.X*p.Y - ab.Y*p.X) / area
			if u < -1e-9 || v < -1e-9 || u+v > 1+1e-9 {
				continue
			}
			uv := ua.Add(du.Mul(u)).Add(dv.Mul(v))
			tx := bounds.Min.X + min(bounds.Dx()-1, max(0, int(uv.X*float64(bounds.Dx()))))
			ty := bounds.Min.Y + min(bounds.Dy()-1, max(0, int(uv.Y*float64(bounds.Dy()))))
			dst.Set(x, y, texture.At(tx, ty))
		}
	}
}
