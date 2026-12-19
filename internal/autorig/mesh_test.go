package autorig

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func drawFilledEllipse(w, h int, cx, cy, rx, ry float64, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx := (float64(x) + 0.5 - cx) / rx
			dy := (float64(y) + 0.5 - cy) / ry
			if dx*dx+dy*dy <= 1.0 {
				img.SetNRGBA(x, y, c)
			}
		}
	}
	return img
}

func drawConcaveCrescent(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	cx, cy := float64(w)*0.5, float64(h)*0.5
	rOuter := float64(min(w, h)) * 0.42
	rInner := float64(min(w, h)) * 0.30
	ix, iy := cx+rOuter*0.35, cy
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dOut := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			dIn := math.Hypot(float64(x)+0.5-ix, float64(y)+0.5-iy)
			if dOut <= rOuter && dIn >= rInner {
				img.SetNRGBA(x, y, color.NRGBA{R: 80, G: 120, B: 220, A: 255})
			}
		}
	}
	return img
}

func drawTwoIslands(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			d1 := math.Hypot(float64(x)-float64(w)*0.25, float64(y)-float64(h)*0.5)
			d2 := math.Hypot(float64(x)-float64(w)*0.75, float64(y)-float64(h)*0.5)
			if d1 <= 14 || d2 <= 14 {
				img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 130, B: 150, A: 220})
			}
		}
	}
	return img
}

func TestGenerateContourMesh_ShapesAndInvariants(t *testing.T) {
	cases := []struct {
		name string
		img  *image.NRGBA
		opts MeshOptions
	}{
		{
			name: "face_ellipse_dense",
			img:  drawFilledEllipse(120, 140, 60, 70, 48, 58, color.NRGBA{R: 255, G: 220, B: 195, A: 255}),
			opts: MeshOptions{Role: RoleFace, PaddingPx: 3},
		},
		{
			name: "concave_hair_crescent",
			img:  drawConcaveCrescent(100, 100),
			opts: MeshOptions{Role: RoleHairSideL, PaddingPx: 3},
		},
		{
			name: "two_islands_blush",
			img:  drawTwoIslands(120, 60),
			opts: MeshOptions{Role: RoleBlush, PaddingPx: 2},
		},
		{
			name: "rigid_nose_light",
			img:  drawFilledEllipse(24, 30, 12, 15, 6, 10, color.NRGBA{R: 240, G: 190, B: 165, A: 255}),
			opts: MeshOptions{Role: RoleNose, PaddingPx: 2},
		},
		{
			name: "tiny_2x2_fallback",
			img:  drawFilledEllipse(2, 2, 1, 1, 1, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 255}),
			opts: MeshOptions{Role: RoleAccessory},
		},
		{
			name: "empty_alpha_fallback",
			img:  image.NewNRGBA(image.Rect(0, 0, 32, 32)),
			opts: MeshOptions{Role: RoleUnknown},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mesh, err := GenerateContourMesh(tc.img, tc.opts)
			if err != nil {
				t.Fatalf("GenerateContourMesh failed: %v", err)
			}
			if err := ValidateMesh(mesh); err != nil {
				t.Fatalf("ValidateMesh failed: %v", err)
			}
			if mesh.VertexCount < 3 || mesh.VertexCount > MaxMeshVertices {
				t.Fatalf("vertex count %d out of range", mesh.VertexCount)
			}
			if mesh.TriangleCount < 1 || mesh.TriangleCount > MaxMeshTriangles {
				t.Fatalf("triangle count %d out of range", mesh.TriangleCount)
			}
			// Non-fallback shapes should have actual contour + Steiner vertices.
			if tc.name == "face_ellipse_dense" {
				if mesh.IsFallbackGrid {
					t.Fatalf("expected real CDT mesh for face_ellipse_dense, got fallback grid")
				}
				if mesh.ContourCount < 8 || mesh.SteinerCount < 10 {
					t.Fatalf("expected rich contour (%d) and interior Steiner (%d) vertices", mesh.ContourCount, mesh.SteinerCount)
				}
			}
			if tc.name == "concave_hair_crescent" && mesh.IsFallbackGrid {
				t.Fatalf("expected real CDT mesh for concave crescent, got fallback grid")
			}
		})
	}
}

func TestGenerateContourMesh_RoleDensityTuning(t *testing.T) {
	img := drawFilledEllipse(140, 140, 70, 70, 58, 58, color.NRGBA{R: 220, G: 190, B: 170, A: 255})
	faceMesh, err := GenerateContourMesh(img, MeshOptions{Role: RoleFace})
	if err != nil {
		t.Fatalf("face mesh: %v", err)
	}
	accMesh, err := GenerateContourMesh(img, MeshOptions{Role: RoleAccessory})
	if err != nil {
		t.Fatalf("accessory mesh: %v", err)
	}
	if faceMesh.VertexCount <= accMesh.VertexCount {
		t.Fatalf("expected face mesh (%d verts) denser than accessory mesh (%d verts)",
			faceMesh.VertexCount, accMesh.VertexCount)
	}
}

func TestGenerateContourMesh_OutwardPaddingCoversOpaquePixels(t *testing.T) {
	w, h := 80, 80
	img := drawFilledEllipse(w, h, 40, 40, 26, 26, color.NRGBA{R: 200, G: 150, B: 120, A: 255})
	mesh, err := GenerateContourMesh(img, MeshOptions{Role: RoleFace, PaddingPx: 3.0})
	if err != nil {
		t.Fatalf("GenerateContourMesh: %v", err)
	}
	if err := ValidateMesh(mesh); err != nil {
		t.Fatalf("ValidateMesh: %v", err)
	}

	// Verify every interior opaque pixel is covered by at least one triangle of the mesh.
	covered := 0
	total := 0
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x += 2 {
			if img.NRGBAAt(x, y).A <= 8 {
				continue
			}
			total++
			p := pt2{(float64(x) + 0.5) / float64(w), (float64(y) + 0.5) / float64(h)}
			if pointCoveredByMesh(mesh, p) {
				covered++
			}
		}
	}
	if total == 0 {
		t.Fatalf("expected non-empty ellipse")
	}
	if covered != total {
		t.Fatalf("outward padded mesh missed opaque pixels: covered %d/%d", covered, total)
	}
}

func pointCoveredByMesh(m *GeneratedMesh, p pt2) bool {
	for i := 0; i < len(m.Indices); i += 3 {
		a := pt2{m.XY[2*m.Indices[i]], m.XY[2*m.Indices[i]+1]}
		b := pt2{m.XY[2*m.Indices[i+1]], m.XY[2*m.Indices[i+1]+1]}
		c := pt2{m.XY[2*m.Indices[i+2]], m.XY[2*m.Indices[i+2]+1]}
		// Remember mesh triangles are oriented with cross2(a,b,c) < 0, so reverse to (a,c,b) for positive area.
		if pointInTriInclusive(p, a, c, b) {
			return true
		}
	}
	return false
}

func TestGenerateGridMesh_Validation(t *testing.T) {
	g, err := GenerateGridMesh(5, 4)
	if err != nil {
		t.Fatalf("GenerateGridMesh: %v", err)
	}
	if err := ValidateMesh(g); err != nil {
		t.Fatalf("ValidateMesh: %v", err)
	}
	if g.VertexCount != 20 || g.TriangleCount != 24 {
		t.Fatalf("got %d verts, %d tris; want 20, 24", g.VertexCount, g.TriangleCount)
	}
}
