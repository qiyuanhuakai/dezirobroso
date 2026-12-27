package pilot

func (grid InochiGrid) mesh(x0, y0, x1, y1 float64) inochiMesh {
	return grid.meshScaled(x0, y0, x1, y1, 1)
}

func (grid InochiGrid) meshScaled(x0, y0, x1, y1, scale float64) inochiMesh {
	if t := grid.Topology; t != nil {
		if len(t.VertsPx) > 0 {
			m := inochiMesh{Vertices: make([]float64, len(t.VertsPx)), UV: t.UV, Indices: t.Indices}
			for i := range t.VertsPx {
				m.Vertices[i] = t.VertsPx[i] * scale
			}
			return m
		}
		m := inochiMesh{Vertices: make([]float64, len(t.XY)), UV: t.UV, Indices: t.Indices}
		for i := 0; i < len(t.XY); i += 2 {
			m.Vertices[i] = x0 + t.XY[i]*(x1-x0)
			m.Vertices[i+1] = y0 + t.XY[i+1]*(y1-y0)
		}
		return m
	}
	vertexCount := grid.Rows * grid.Columns
	mesh := inochiMesh{
		Vertices: make([]float64, 0, vertexCount*2),
		UV:       make([]float64, 0, vertexCount*2),
		Indices:  make([]int, 0, (grid.Rows-1)*(grid.Columns-1)*6),
	}
	for row := range grid.Rows {
		v := float64(row) / float64(grid.Rows-1)
		for col := range grid.Columns {
			u := float64(col) / float64(grid.Columns-1)
			mesh.Vertices = append(mesh.Vertices, x0+u*(x1-x0), y0+v*(y1-y0))
			mesh.UV = append(mesh.UV, u, v)
			if row+1 < grid.Rows && col+1 < grid.Columns {
				i := row*grid.Columns + col
				mesh.Indices = append(mesh.Indices, i, i+grid.Columns, i+1, i+1, i+grid.Columns, i+grid.Columns+1)
			}
		}
	}
	return mesh
}
