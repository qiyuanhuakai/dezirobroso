// Command rig bakes a fixed XPBD ribbon motion into a native Inochi parameter.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"os"

	"dezirobroso/internal/cloth"
	"dezirobroso/internal/pilot"
)

const signal = "dezirobrosoRibbonPhase"

func main() {
	source := flag.String("rig", "", "existing rig JSON")
	part := flag.String("part", "", "enabled ribbon motion part ID")
	out := flag.String("out", "", "new rig JSON")
	width := flag.Float64("width", 0, "cropped texture width in source pixels")
	height := flag.Float64("height", 0, "cropped texture height in source pixels")
	pins := flag.Int("pinned-rows", 5, "number of stationary rows at the attachment end")
	flag.Parse()
	if *source == "" || *part == "" || *out == "" {
		log.Fatal("provide -rig, -part and -out")
	}
	if err := bake(*source, *part, *out, *width, *height, *pins); err != nil {
		log.Fatal(err)
	}
}

func bake(source, part, destination string, width, height float64, pins int) error {
	const columns, rows, steps, interval = 8, 14, 360, 12
	if pins < 1 || pins >= rows || !(width > 0 && width <= pilot.MaxCanvasDimension) ||
		!(height > 0 && height <= pilot.MaxCanvasDimension) {
		return fmt.Errorf("set valid texture dimensions and between 1 and %d pinned rows", rows-1)
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	rig, err := pilot.ReadInochiRig(input)
	input.Close()
	if err != nil {
		return err
	}
	if rig.Meshes == nil {
		rig.Meshes = make(map[string]pilot.InochiGrid)
	}
	if _, exists := rig.Meshes[part]; exists {
		return fmt.Errorf("%s already has an authored mesh", part)
	}

	pinY := height * float64(pins-1) / (rows - 1)
	mesh, err := cloth.NewStrip(columns, rows-pins+1, cloth.Point{Y: pinY}, cloth.Point{X: width, Y: height - pinY})
	if err != nil {
		return err
	}
	const gravity = 430
	for range 240 {
		mesh.Step(cloth.Controls{Acceleration: cloth.Point{Y: gravity}})
	}
	rest := append([]cloth.Point(nil), mesh.Points...)
	keys := make([]float32, 0, steps/interval+1)
	frames := make([][][]float32, 0, cap(keys))
	anchor := 0.0
	for tick := 0; tick <= steps; tick++ {
		t := float64(tick) * cloth.TimeStep
		if tick != 0 {
			anchor = 108*min(max(t-.18, 0), .42) - 87*min(max(t-1.06, 0), .52)
			wind := 193 * math.Sin(4*t) * math.Sin(math.Pi*t/3)
			mesh.Step(cloth.Controls{AnchorOffset: cloth.Point{X: anchor},
				Acceleration: cloth.Point{X: wind, Y: gravity}})
		}
		if tick%interval != 0 {
			continue
		}
		keys = append(keys, float32(tick)/steps)
		offsets := make([][]float32, columns*rows)
		for index := range offsets {
			x, y := float32(0), float32(0)
			if index >= pins*columns {
				local := index - (pins-1)*columns
				delta := mesh.Points[local].Sub(rest[local]).Sub(cloth.Point{X: anchor})
				x, y = float32(delta.X), float32(delta.Y)
			}
			offsets[index] = []float32{x, y}
		}
		frames = append(frames, offsets)
	}
	rig.Meshes[part] = pilot.InochiGrid{Columns: columns, Rows: rows}
	rig.Parameters = append(rig.Parameters, pilot.InochiParameter{
		Name: "丝带布料 · 摆动", Keys: keys,
		Deformations: []pilot.InochiDeformation{{PartID: part, Offsets: frames}},
		Tracking:     &pilot.InochiTracking{Source: signal, InputRange: []float32{0, 1}},
	})
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(file)
	encoder.SetIndent("", "  ")
	err = encoder.Encode(rig)
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}
