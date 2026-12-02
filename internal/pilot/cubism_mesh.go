package pilot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"math"
)

type meshPoint struct{ x, y float64 }
type meshTriangle [3]meshPoint

type cubismMeshPart struct {
	ids       []string
	triangles []meshTriangle
}

// CubismMeshBaseline describes the neutral ArtMeshes registered to a motion PSD baseline.
type CubismMeshBaseline struct {
	canvas [2]int
	sha256 string
	parts  map[string]cubismMeshPart
}

type CubismMeshCoverage struct {
	MeshDumpSHA256 string               `json:"mesh_dump_sha256"`
	Canvas         [2]int               `json:"canvas_px"`
	Parts          []CubismPartCoverage `json:"parts"`
}

type CubismPartCoverage struct {
	PartID          string    `json:"part_id"`
	Name            string    `json:"name"`
	MeshIDs         []string  `json:"artmesh_ids"`
	BaselineOutside PixelDiff `json:"baseline_outside_mesh"`
	ExportOutside   PixelDiff `json:"export_outside_mesh"`
	AddedOutside    PixelDiff `json:"added_outside_mesh"`
}

// ReadCubismMeshBaseline accepts DumpCubismMeshes output and an explicit map
// from stable motion-part IDs to arrays of the corresponding ArtMesh IDs.
func ReadCubismMeshBaseline(dump, mapping io.Reader) (*CubismMeshBaseline, error) {
	data, err := readMeshInput(dump)
	if err != nil {
		return nil, err
	}
	var model struct {
		Canvas  []float64 `json:"canvas_size"`
		Neutral *bool     `json:"neutral_pose"`
		Meshes  []struct {
			ID        string    `json:"id"`
			Vertices  []float64 `json:"vertices_xy"`
			Triangles []int     `json:"triangle_indices"`
		} `json:"meshes"`
	}
	if err := decodeMeshInput(data, &model); err != nil {
		return nil, err
	}
	if len(model.Canvas) != 2 || (model.Neutral != nil && !*model.Neutral) {
		return nil, fmt.Errorf("E_MESH_BASELINE: expected a neutral Cubism canvas")
	}
	var canvas [2]int
	for i, size := range model.Canvas {
		if size < 1 || size > MaxCanvasDimension || size != math.Trunc(size) {
			return nil, fmt.Errorf("E_MESH_BASELINE: canvas size must be in whole document pixels")
		}
		canvas[i] = int(size)
	}
	mapData, err := readMeshInput(mapping)
	if err != nil {
		return nil, err
	}
	var bindings map[string][]string
	if err := decodeMeshInput(mapData, &bindings); err != nil {
		return nil, err
	}
	if len(bindings) == 0 {
		return nil, fmt.Errorf("E_MESH_BASELINE: map at least one motion part to its ArtMesh IDs")
	}
	result := &CubismMeshBaseline{canvas: canvas, sha256: fmt.Sprintf("%x", sha256.Sum256(data)), parts: make(map[string]cubismMeshPart)}
	owners := make(map[string]string)
	for partID, ids := range bindings {
		if partID == "" || len(ids) == 0 {
			return nil, fmt.Errorf("E_MESH_BASELINE: each motion part needs a stable ID and at least one ArtMesh")
		}
		for _, meshID := range ids {
			if _, assigned := owners[meshID]; meshID == "" || assigned {
				return nil, fmt.Errorf("E_MESH_BASELINE: missing or repeated ArtMesh ID %q", meshID)
			}
			owners[meshID] = partID
		}
		result.parts[partID] = cubismMeshPart{ids: ids}
	}
	seen := make(map[string]bool)
	for _, mesh := range model.Meshes {
		partID, wanted := owners[mesh.ID]
		if !wanted {
			continue
		}
		if seen[mesh.ID] {
			return nil, fmt.Errorf("E_MESH_BASELINE: ArtMesh %q appears more than once in the dump", mesh.ID)
		}
		triangles, err := unpackMeshTriangles(mesh.Vertices, mesh.Triangles)
		if err != nil {
			return nil, fmt.Errorf("E_MESH_BASELINE: ArtMesh %q: %w", mesh.ID, err)
		}
		part := result.parts[partID]
		part.triangles = append(part.triangles, triangles...)
		result.parts[partID], seen[mesh.ID] = part, true
	}
	for meshID := range owners {
		if !seen[meshID] {
			return nil, fmt.Errorf("E_MESH_BASELINE: ArtMesh %q was not found in the dump", meshID)
		}
	}
	return result, nil
}

func unpackMeshTriangles(vertices []float64, indices []int) ([]meshTriangle, error) {
	if len(vertices)%2 != 0 || len(indices)%3 != 0 {
		return nil, fmt.Errorf("invalid vertex pairs or triangle triplets")
	}
	for _, coordinate := range vertices {
		if math.Abs(coordinate) > PathCoordinateLimit || math.IsNaN(coordinate) {
			return nil, fmt.Errorf("vertex outside representable document coordinates")
		}
	}
	triangles := make([]meshTriangle, 0, len(indices)/3)
	for offset := 0; offset < len(indices); offset += 3 {
		var triangle meshTriangle
		for j, index := range indices[offset : offset+3] {
			if index < 0 || index >= len(vertices)/2 {
				return nil, fmt.Errorf("triangle references a missing vertex")
			}
			triangle[j] = meshPoint{vertices[2*index], vertices[2*index+1]}
		}
		if math.Abs(meshCross(triangle[0], triangle[1], triangle[2])) > meshEpsilon {
			triangles = append(triangles, triangle)
		}
	}
	if len(triangles) == 0 {
		return nil, fmt.Errorf("no nondegenerate triangles")
	}
	return triangles, nil
}

func readMeshInput(r io.Reader) ([]byte, error) {
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("E_RESOURCE_LIMIT: Cubism mesh input exceeds 32 MiB")
	}
	return data, nil
}

func decodeMeshInput(data []byte, out any) error {
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), out); err != nil {
		return fmt.Errorf("E_MESH_BASELINE: %w", err)
	}
	return nil
}

func (model *CubismMeshBaseline) compare(ctx context.Context, before, current Revision, old, next *psdDocument) (*CubismMeshCoverage, error) {
	if model.canvas != [2]int{before.Width, before.Height} || model.canvas != [2]int{current.Width, current.Height} {
		return nil, fmt.Errorf("E_MESH_BASELINE: PSD revisions and Cubism dump must share the canvas dimensions")
	}
	baseline := make(map[string]*image.NRGBA, len(old.layers))
	for i, info := range old.report.Layers {
		baseline[info.PartID] = old.layers[i].pixels
	}
	result := &CubismMeshCoverage{MeshDumpSHA256: model.sha256, Canvas: model.canvas}
	for i, info := range next.report.Layers {
		mesh, ok := model.parts[info.PartID]
		if !ok {
			continue
		}
		previous := baseline[info.PartID]
		if previous == nil {
			return nil, fmt.Errorf("E_MESH_BASELINE: motion part %q was not enabled in the baseline", info.PartID)
		}
		entry := CubismPartCoverage{PartID: info.PartID, Name: info.Name, MeshIDs: mesh.ids}
		if err := entry.measure(ctx, previous, next.layers[i].pixels, mesh.triangles); err != nil {
			return nil, err
		}
		result.Parts = append(result.Parts, entry)
	}
	if len(result.Parts) != len(model.parts) {
		return nil, fmt.Errorf("E_MESH_BASELINE: a mapped motion part is missing or disabled in the export revision")
	}
	return result, nil
}

const meshEpsilon = 1e-6

func meshCross(a, b, p meshPoint) float64 {
	return (b.x-a.x)*(p.y-a.y) - (b.y-a.y)*(p.x-a.x)
}

func (r *CubismPartCoverage) measure(ctx context.Context, before, after *image.NRGBA, triangles []meshTriangle) error {
	area := before.Bounds().Union(after.Bounds())
	width := area.Dx()
	covered := make([]bool, width*area.Dy())
	for _, triangle := range triangles {
		a, b, c := triangle[0], triangle[1], triangle[2]
		left := max(area.Min.X, int(math.Floor(min(a.x, b.x, c.x))))
		right := min(area.Max.X, int(math.Ceil(max(a.x, b.x, c.x))))
		top := max(area.Min.Y, int(math.Floor(min(a.y, b.y, c.y))))
		bottom := min(area.Max.Y, int(math.Ceil(max(a.y, b.y, c.y))))
		for y := top; y < bottom && left < right; y++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			row := covered[(y-area.Min.Y)*width:][:width]
			for x := left; x < right; x++ {
				if row[x-area.Min.X] {
					continue
				}
				p := meshPoint{float64(x) + .5, float64(y) + .5}
				ab, bc, ca := meshCross(a, b, p), meshCross(b, c, p), meshCross(c, a, p)
				row[x-area.Min.X] = min(ab, bc, ca) >= -meshEpsilon || max(ab, bc, ca) <= meshEpsilon
			}
		}
	}
	var old, next, added regionChanges
	for y := area.Min.Y; y < area.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		row := covered[(y-area.Min.Y)*width:][:width]
		for x := area.Min.X; x < area.Max.X; x++ {
			if row[x-area.Min.X] {
				continue
			}
			wasVisible := before.NRGBAAt(x, y).A != 0
			if wasVisible {
				old.include(x, y)
			}
			if after.NRGBAAt(x, y).A != 0 {
				next.include(x, y)
				if !wasVisible {
					added.include(x, y)
				}
			}
		}
	}
	r.BaselineOutside, r.ExportOutside, r.AddedOutside = old.diff(), next.diff(), added.diff()
	return ctx.Err()
}
