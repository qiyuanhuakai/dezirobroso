package inochi

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// Key identifies one populated morph key. Offsets use mesh-local units.
type Key struct {
	Parameter uint32 `json:"parameter"`
	Name      string `json:"name"`
	Index     [2]int `json:"key"`
	Axes      Pair   `json:"axes"`
	Offsets   []Pair `json:"offsets"`
}

func (m *Model) Keys(node uint32) ([]Key, error) {
	end, err := sections(m.data)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Param []struct {
			Parameter

			Bindings []struct {
				Node   uint32
				Kind   string   `json:"param_name"`
				Set    [][]bool `json:"isSet"`
				Values json.RawMessage
			}
		}
	}
	if err = json.Unmarshal(m.data[12:end], &doc); err != nil {
		return nil, err
	}
	result := []Key{}
	for _, p := range doc.Param {
		for _, b := range p.Bindings {
			if b.Node != node || b.Kind != "deform" {
				continue
			}
			var grid [][][]Pair
			if err = json.Unmarshal(b.Values, &grid); err != nil {
				return nil, err
			}
			for x, col := range grid {
				for y, v := range col {
					if len(b.Set) != 0 && (x >= len(b.Set) || y >= len(b.Set[x]) || !b.Set[x][y]) {
						continue
					}
					if len(p.Axes) != 2 || x >= len(p.Axes[0]) || y >= len(p.Axes[1]) {
						return nil, errors.New("key outside parameter axes")
					}
					result = append(result, Key{p.ID, p.Name, [2]int{x, y}, Pair{p.Min[0] + p.Axes[0][x]*(p.Max[0]-p.Min[0]), p.Min[1] + p.Axes[1][y]*(p.Max[1]-p.Min[1])}, v})
				}
			}
		}
	}
	return result, nil
}

func checkTopology(mesh object, before []any) error {
	after := array(mesh["verts"])
	indices := array(mesh["indices"])
	if len(before) != len(after) || len(indices) == 0 || len(indices)%3 != 0 {
		return errors.New("invalid mesh")
	}
	area := func(v []any, i, j, k int) float64 {
		return (number(v[j])-number(v[i]))*(number(v[k+1])-number(v[i+1])) - (number(v[k])-number(v[i]))*(number(v[j+1])-number(v[i+1]))
	}
	for n := 0; n < len(indices); n += 3 {
		i, j, k := 2*int(id(indices[n])), 2*int(id(indices[n+1])), 2*int(id(indices[n+2]))
		if min(i, j, k) < 0 || max(i, j, k)+1 >= len(after) {
			return errors.New("invalid triangle")
		}
		a, b := area(before, i, j, k), area(after, i, j, k)
		if a*b <= 0 || math.Abs(b) < 1e-8 {
			return fmt.Errorf("triangle %d would flip or collapse", n/3)
		}
	}
	return nil
}
