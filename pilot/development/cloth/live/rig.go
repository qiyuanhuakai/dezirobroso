package main

import (
	"encoding/json"
	"fmt"
	"os"

	"dezirobroso/internal/pilot"
)

func writeRig(source, destination string, pieces []clothPiece) error {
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
	usedChannels := make(map[string]bool)
	for _, parameter := range rig.Parameters {
		usedChannels[parameter.Name] = true
		if parameter.Tracking != nil {
			usedChannels[parameter.Tracking.Source] = true
		}
	}
	for _, piece := range pieces {
		if err := addPieceToRig(&rig, piece, usedChannels); err != nil {
			return err
		}
	}
	data, err := json.Marshal(rig)
	if err != nil {
		return err
	}
	if len(data)+1 > pilot.MaxInochiRigBytes {
		return fmt.Errorf("combined cloth rig exceeds 1 MiB; reduce the cloth mesh sizes")
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = file.Write(append(data, '\n'))
	closeErr := file.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func addPieceToRig(rig *pilot.InochiRig, piece clothPiece, usedChannels map[string]bool) error {
	config := piece.recipe
	if err := config.validate(); err != nil {
		return err
	}
	part := config.PartID
	if _, exists := rig.Meshes[part]; exists {
		return fmt.Errorf("%q already has an authored mesh", part)
	}
	rig.Meshes[part] = pilot.InochiGrid{Columns: config.Columns, Rows: config.Rows}
	for _, vertex := range config.movableVertices() {
		for axis := range 2 {
			name := piece.channel(vertex, axis)
			if usedChannels[name] {
				return fmt.Errorf("cloth channel %q is already used by the rig", name)
			}
			usedChannels[name] = true
			offsets := make([][][]float32, 3)
			for frame := range offsets {
				offsets[frame] = make([][]float32, config.vertexCount())
				for v := range offsets[frame] {
					offsets[frame][v] = []float32{0, 0}
				}
				offsets[frame][vertex][axis] = float32(float64(frame-1) * config.MaxOffset)
			}
			rig.Parameters = append(rig.Parameters, pilot.InochiParameter{
				Name:         name,
				Keys:         []float32{-1, 0, 1},
				Deformations: []pilot.InochiDeformation{{PartID: part, Offsets: offsets}},
				Tracking:     &pilot.InochiTracking{Source: name, InputRange: []float32{0, 1}},
			})
		}
	}
	return nil
}
