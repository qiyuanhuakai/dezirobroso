package main

import (
	"math"

	"dezirobroso/internal/cloth"
)

const windSignal = "dezirobrosoRibbonWind"

type ribbon struct {
	mesh     *cloth.Mesh
	rest     []cloth.Point
	collider cloth.Capsule
	anchor   float64
	config   recipe
}

func newRibbon(config recipe) (*ribbon, error) {
	if err := config.validate(); err != nil {
		return nil, err
	}
	width, height := config.TextureSize[0], config.TextureSize[1]
	pinY := height * float64(config.PinnedRows-1) / float64(config.Rows-1)
	shear := cloth.DefaultShearCompliance
	if config.Shear != nil {
		shear = *config.Shear
	}
	stretch := cloth.DefaultStretchCompliance
	if config.Stretch != nil {
		stretch = *config.Stretch
	}
	extraPins := []int(nil)
	if config.MovableRegions != nil {
		shift := config.firstFree() - config.Columns
		free := make([]bool, config.vertexCount())
		for _, i := range config.movableVertices() {
			free[i] = true
		}
		for i := config.firstFree(); i < config.vertexCount(); i++ {
			if !free[i] {
				extraPins = append(extraPins, i-shift)
			}
		}
	}
	mesh, err := cloth.NewStripWithPins(config.Columns, config.Rows-config.PinnedRows+1,
		cloth.Point{Y: pinY}, cloth.Point{X: width, Y: height - pinY}, stretch, shear, extraPins)
	if err != nil {
		return nil, err
	}
	r := &ribbon{mesh: mesh, config: config}
	if config.Collider != nil {
		r.collider = *config.Collider
	}
	for range 240 {
		mesh.Step(cloth.Controls{Acceleration: cloth.Point{Y: config.Gravity}, Body: r.collider})
	}
	r.rest = append([]cloth.Point(nil), mesh.Points...)
	return r, nil
}

func (r *ribbon) step(roll, wind float64) (contacts int) {
	target := min(25, max(-25, roll)) * r.config.HeadTug
	for range 2 {
		r.anchor += .26 * (target - r.anchor)
		body := r.collider
		body.X += r.anchor
		contacts += r.mesh.Step(cloth.Controls{
			AnchorOffset:     cloth.Point{X: r.anchor},
			Acceleration:     cloth.Point{X: min(1, max(-1, wind)) * r.config.Wind, Y: r.config.Gravity},
			Body:             body,
			DampingPerSecond: r.config.Damping,
		})
	}
	return contacts
}

func (r *ribbon) offset(index int) cloth.Point {
	local := index - r.config.firstFree() + r.config.Columns
	return r.mesh.Points[local].Sub(r.rest[local]).Sub(cloth.Point{X: r.anchor})
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
