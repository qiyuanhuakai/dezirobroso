package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"dezirobroso/internal/cloth"
)

type clothPiece struct {
	recipe
	prefix string
}

func singlePiece(config recipe) []clothPiece {
	return []clothPiece{{recipe: config, prefix: "drRibbon"}}
}

func (p clothPiece) channel(index, axis int) string {
	return fmt.Sprintf("%s%03d%c", p.prefix, index, "xy"[axis])
}

type vertexChannels struct {
	Index int    `json:"index"`
	X     string `json:"x"`
	Y     string `json:"y"`
}

type pieceDescription struct {
	PartID      string           `json:"part_id"`
	TextureSize []float64        `json:"texture_size_px"`
	Columns     int              `json:"columns"`
	Rows        int              `json:"rows"`
	MaxOffset   float64          `json:"max_offset_px"`
	Damping     float64          `json:"damping_per_second,omitempty"`
	AnchorBone  string           `json:"anchor_bone,omitempty"`
	Vertices    []vertexChannels `json:"vertices"`
}

func describePieces(pieces []clothPiece) []pieceDescription {
	descriptions := make([]pieceDescription, 0, len(pieces))
	for _, piece := range pieces {
		description := pieceDescription{PartID: piece.PartID, TextureSize: piece.TextureSize,
			Columns: piece.Columns, Rows: piece.Rows, MaxOffset: piece.MaxOffset, Damping: piece.Damping,
			AnchorBone: piece.AnchorBone}
		for _, vertex := range piece.movableVertices() {
			description.Vertices = append(description.Vertices, vertexChannels{vertex, piece.channel(vertex, 0), piece.channel(vertex, 1)})
		}
		descriptions = append(descriptions, description)
	}
	return descriptions
}

type recipe struct {
	Version        int            `json:"version"`
	PartID         string         `json:"part_id"`
	TextureSize    []float64      `json:"texture_size_px"`
	Columns        int            `json:"columns"`
	Rows           int            `json:"rows"`
	PinnedRows     int            `json:"pinned_rows"`
	MovableRegions [][]int        `json:"movable_regions,omitempty"`
	MaxOffset      float64        `json:"max_offset_px"`
	HeadTug        float64        `json:"head_tug_px_per_degree"`
	AnchorBone     string         `json:"anchor_bone,omitempty"`
	Gravity        float64        `json:"gravity_px_s2"`
	Wind           float64        `json:"wind_px_s2"`
	Damping        float64        `json:"damping_per_second,omitempty"`
	Shear          *float64       `json:"shear_compliance,omitempty"`
	Stretch        *float64       `json:"stretch_compliance,omitempty"`
	Collider       *cloth.Capsule `json:"collider,omitempty"`
}

func defaultRecipe(width, height float64) recipe {
	return recipe{
		Version: 1, TextureSize: []float64{width, height}, Columns: 8, Rows: 14, PinnedRows: 5,
		MaxOffset: 32, HeadTug: 2.55, Gravity: 430, Wind: 390,
		Collider: &cloth.Capsule{X: width + 23, Top: height * .52, Bottom: height * .84, Radius: 22},
	}
}

func loadPieces(path string) ([]clothPiece, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("cloth configuration exceeds 64 KiB")
	}
	return decodePieces(data)
}

func decodePieces(data []byte) ([]clothPiece, error) {
	var header struct{ Version int }
	if err := json.Unmarshal(data, &header); err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if header.Version == 1 {
		var config recipe
		if err := decoder.Decode(&config); err != nil {
			return nil, err
		}
		if config.PartID == "" {
			return nil, fmt.Errorf("cloth configuration requires a motion part ID")
		}
		return singlePiece(config), config.validate()
	}
	var scene struct {
		Version int      `json:"version"`
		Pieces  []recipe `json:"pieces"`
	}
	if err := decoder.Decode(&scene); err != nil {
		return nil, err
	}
	if scene.Version != 2 || len(scene.Pieces) < 2 {
		return nil, fmt.Errorf("a multi-part cloth configuration needs version 2 and at least two pieces")
	}
	pieces := make([]clothPiece, 0, len(scene.Pieces))
	usedParts, usedPrefixes := make(map[string]bool), make(map[string]bool)
	freeVertices := 0
	for _, config := range scene.Pieces {
		if config.PartID == "" || usedParts[config.PartID] {
			return nil, fmt.Errorf("each cloth piece needs a distinct motion part ID")
		}
		if err := config.validate(); err != nil {
			return nil, fmt.Errorf("cloth part %q: %w", config.PartID, err)
		}
		id := sha256.Sum256([]byte(config.PartID))
		prefix := fmt.Sprintf("drCloth%xV", id[:6])
		if usedPrefixes[prefix] {
			return nil, fmt.Errorf("cloth channel collision for part %q", config.PartID)
		}
		usedParts[config.PartID], usedPrefixes[prefix] = true, true
		freeVertices += config.freeVertices()
		pieces = append(pieces, clothPiece{recipe: config, prefix: prefix})
	}
	if freeVertices > 144 {
		return nil, fmt.Errorf("a live cloth configuration supports up to 144 free vertices")
	}
	return pieces, nil
}

func (c recipe) validate() error {
	if len(c.TextureSize) != 2 {
		return fmt.Errorf("cloth texture size requires a width and a height")
	}
	w, h := c.TextureSize[0], c.TextureSize[1]
	if c.Version != 1 || !(w >= 4 && w <= 4096 && h >= 8 && h <= 4096) {
		return fmt.Errorf("cloth configuration needs version 1 and valid texture dimensions")
	}
	if c.Columns < 2 || c.Columns > 16 || c.Rows < 2 || c.Rows > 20 ||
		c.PinnedRows < 1 || c.PinnedRows >= c.Rows || c.Columns*c.Rows > 160 {
		return fmt.Errorf("cloth mesh needs 2–16 columns, 2–20 rows, up to 160 vertices and at least one pinned row")
	}
	if c.MovableRegions != nil && (len(c.MovableRegions) == 0 || len(c.MovableRegions) > 16) {
		return fmt.Errorf("supply one to sixteen movable regions")
	}
	for _, box := range c.MovableRegions {
		if len(box) != 4 || box[0] < 0 || box[0] >= box[2] || box[2] > c.Columns ||
			box[1] < c.PinnedRows || box[1] >= box[3] || box[3] > c.Rows {
			return fmt.Errorf("each movable region needs a nonempty [left, top, right, bottom] box outside the pinned rows")
		}
	}
	if c.freeVertices() > 72 {
		return fmt.Errorf("a live cloth piece supports up to 72 free vertices")
	}
	if !(c.MaxOffset >= 4 && c.MaxOffset <= 32 && c.HeadTug >= 0 && c.HeadTug <= 4 &&
		c.Gravity >= 0 && c.Gravity <= 1000 && c.Wind >= 0 && c.Wind <= 800) {
		return fmt.Errorf("cloth offset or force is outside the supported range")
	}
	if c.Shear != nil && !(*c.Shear >= 0 && *c.Shear <= .01) {
		return fmt.Errorf("cloth shear compliance needs a value from 0 to 0.01")
	}
	if c.Stretch != nil && !(*c.Stretch >= 0 && *c.Stretch <= .001) {
		return fmt.Errorf("cloth stretch compliance needs a value from 0 to 0.001")
	}
	if !(c.Damping >= 0 && c.Damping <= 20) {
		return fmt.Errorf("cloth damping needs a value from 0 to 20 per second")
	}
	switch c.anchorBone() {
	case headAnchorBone, "Chest", "UpperChest":
	default:
		return fmt.Errorf("cloth anchor_bone must be Head, Chest or UpperChest")
	}
	if b := c.Collider; b != nil {
		outside := b.X+b.Radius <= 0 || b.X-b.Radius >= w
		if !(b.Radius > 0 && b.Radius <= 256 && b.Top >= 0 && b.Top <= b.Bottom &&
			b.Bottom <= h && b.X >= -4096 && b.X <= 8192 && outside) {
			return fmt.Errorf("the cloth collider needs a valid vertical capsule outside the neutral fabric")
		}
	}
	return nil
}

const headAnchorBone = "Head"

func (c recipe) anchorBone() string {
	if c.AnchorBone == "" {
		return headAnchorBone
	}
	return c.AnchorBone
}

func (c recipe) firstFree() int   { return c.PinnedRows * c.Columns }
func (c recipe) vertexCount() int { return c.Rows * c.Columns }

func (c recipe) movableVertices() []int {
	vertices := make([]int, 0, c.vertexCount()-c.firstFree())
	for i := c.firstFree(); i < c.vertexCount(); i++ {
		x, y := i%c.Columns, i/c.Columns
		if len(c.MovableRegions) == 0 {
			vertices = append(vertices, i)
			continue
		}
		for _, box := range c.MovableRegions {
			if x >= box[0] && x < box[2] && y >= box[1] && y < box[3] {
				vertices = append(vertices, i)
				break
			}
		}
	}
	return vertices
}

func (c recipe) freeVertices() int { return len(c.movableVertices()) }
