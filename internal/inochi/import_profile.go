package inochi

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// ImportProfile inventories what survives intact in the embedded binary.
// Playback is sampled separately. The local mesh audit is intentionally
// narrower than the SDK renderer, particularly for sparse and cubic keys.
type ImportReport struct {
	RuntimeProfile  RuntimeProfile    `json:"runtime_profile"`
	RequiredBackend Backend           `json:"required_backend"`
	NijiliveReasons []string          `json:"nijilive_features,omitempty"`
	Textures        int               `json:"texture_slots"`
	Nodes           map[string]int    `json:"node_types"`
	Masks           map[string]int    `json:"masks"`
	Bindings        map[string]int    `json:"bindings"`
	Interpolation   map[string]int    `json:"interpolation"`
	Vertices        int               `json:"vertices"`
	Triangles       int               `json:"triangles"`
	Parameters      []ImportParameter `json:"parameters"`
	Extensions      []string          `json:"preserved_extensions,omitempty"`
	Warnings        []string          `json:"warnings,omitempty"`
	Scope           string            `json:"scope"`
}
type ImportParameter struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	Key  string `json:"control_key"`
	Dual bool   `json:"is_vec2"`
	Role string `json:"assigned_role,omitempty"`
}

func (m *Model) ImportProfile(roles map[string]string) (ImportReport, error) {
	r := ImportReport{Nodes: map[string]int{}, Masks: map[string]int{}, Bindings: map[string]int{}, Interpolation: map[string]int{}, Scope: "Container and reference checks. Original binary retained. SDK samples do not prove full parameter, animation, plugin or editor compatibility."}
	end, err := sections(m.data)
	if err != nil {
		return r, err
	}
	if m.Backend != "" && m.RuntimeProfile != "" {
		r.RequiredBackend = m.Backend
		r.RuntimeProfile = m.RuntimeProfile
		if len(m.NijiliveReasons) > 0 {
			r.NijiliveReasons = append([]string(nil), m.NijiliveReasons...)
		}
	} else {
		capReport, capErr := ClassifyJSON(m.data[12:end])
		if capErr != nil {
			return r, capErr
		}
		r.RequiredBackend = capReport.Backend
		r.RuntimeProfile = capReport.RuntimeProfile
		r.NijiliveReasons = capReport.NijiliveReasons
	}
	r.Textures = int(binary.BigEndian.Uint32(m.data[end+8:]))
	var doc struct {
		Nodes *Node
		Param []struct {
			Bindings []struct {
				Node          uint32
				Kind          string   `json:"param_name"`
				Interpolation string   `json:"interpolate_mode"`
				Set           [][]bool `json:"isSet"`
			}
		}
	}
	if err = json.Unmarshal(m.data[12:end], &doc); err != nil {
		return r, err
	}
	if doc.Nodes == nil {
		return r, fmt.Errorf("missing root node")
	}
	nodes := map[uint32]*Node{}
	all := doc.Nodes.Flatten()
	for _, n := range all {
		if nodes[n.ID] != nil {
			return r, fmt.Errorf("duplicate node #%d", n.ID)
		}
		nodes[n.ID] = n
		r.Nodes[n.Type]++
		for _, child := range n.Children {
			if child == nil {
				return r, fmt.Errorf("empty child on #%d", n.ID)
			}
		}
		if n.Type != "Part" {
			continue
		}
		v := len(n.Mesh.Verts)
		if v%2 != 0 || v != len(n.Mesh.UV) || len(n.Mesh.Triangles)%3 != 0 {
			return r, fmt.Errorf("inconsistent mesh on part #%d (%s)", n.ID, n.Name)
		}
		for _, index := range n.Mesh.Triangles {
			if index < 0 || index >= v/2 {
				return r, fmt.Errorf("vertex %d out of range on part #%d", index, n.ID)
			}
		}
		for _, tex := range n.Textures {
			if tex != ^uint32(0) && int(tex) >= r.Textures {
				return r, fmt.Errorf("missing texture %d on part #%d", tex, n.ID)
			}
		}
		r.Vertices += v / 2
		r.Triangles += len(n.Mesh.Triangles) / 3
	}
	for _, n := range all {
		for _, mask := range n.Masks {
			if mask.Source == n.ID || nodes[mask.Source] == nil {
				return r, fmt.Errorf("invalid mask reference #%d on #%d", mask.Source, n.ID)
			}
			if mask.Mode != "Mask" && mask.Mode != "DodgeMask" {
				return r, fmt.Errorf("unknown mask %q on #%d", mask.Mode, n.ID)
			}
			r.Masks[mask.Mode]++
		}
	}
	sparse := false
	for i, p := range m.Parameters {
		key := m.Key(p)
		r.Parameters = append(r.Parameters, ImportParameter{p.ID, p.Name, key, p.Dual, roles[key]})
		for _, b := range doc.Param[i].Bindings {
			if nodes[b.Node] == nil {
				return r, fmt.Errorf("parameter %s binds missing node #%d", key, b.Node)
			}
			r.Bindings[b.Kind]++
			mode := b.Interpolation
			if mode == "" {
				mode = "default"
			}
			r.Interpolation[mode]++
			for _, row := range b.Set {
				for _, set := range row {
					if !set {
						sparse = true
					}
				}
			}
		}
	}
	if sparse {
		r.Warnings = append(r.Warnings, "Sparse keys retained. The local mesh audit excludes sparse deformation fields.")
	}
	if r.Nodes["MeshGroup"] > 0 {
		r.Warnings = append(r.Warnings, "MeshGroup uses SDK evaluation. Group deformation is outside the local pose audit.")
	}
	if r.Interpolation["Cubic"] > 0 {
		r.Warnings = append(r.Warnings, "Cubic interpolation retained. The local pose audit covers linear deformation only.")
	}
	if r.Nodes["Composite"] > 0 {
		r.Warnings = append(r.Warnings, "Part picking resolves the outer composite, not its individual children.")
	}
	if r.RuntimeProfile == RuntimeProfileNijiliveExt {
		r.Warnings = append(r.Warnings, fmt.Sprintf("Model requires nijilive-ext runtime (%s); incompatible with stock Inochi2D 0.8.7 / Inochi Session 0.8.", strings.Join(r.NijiliveReasons, ", ")))
	}
	for _, name := range m.extensionNames {
		r.Extensions = append(r.Extensions, name)
	}
	sort.Strings(r.Extensions)
	return r, nil
}
