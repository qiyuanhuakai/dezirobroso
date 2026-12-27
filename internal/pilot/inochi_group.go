package pilot

import (
	"fmt"
	"strings"
)

// InochiGroup assigns enabled parts to a shared Node, Composite, or MeshGroup
// container. The pivot is expressed in source canvas pixels.
type InochiGroup struct {
	Parent             string             `json:"parent_id,omitempty"`
	ID                 string             `json:"id"`
	Name               string             `json:"name"`
	Kind               string             `json:"kind,omitempty"`
	Pivot              []float32          `json:"pivot_xy_px"`
	Parts              []string           `json:"part_ids"`
	ZSort              *float64           `json:"z_sort,omitempty"`
	BlendMode          string             `json:"blend_mode,omitempty"`
	Opacity            *float64           `json:"opacity,omitempty"`
	Tint               *[3]float64        `json:"tint,omitempty"`
	ScreenTint         *[3]float64        `json:"screen_tint,omitempty"`
	Masks              []InochiMaskSource `json:"masks,omitempty"`
	Grid               *InochiGrid        `json:"grid,omitempty"`
	Topology           *InochiTopology    `json:"topology,omitempty"`
	DynamicDeformation bool               `json:"dynamic_deformation,omitempty"`
}

type inochiTarget struct {
	ID           uint32
	Group        bool
	Kind         string
	MeshVertices int
	meshGrid     *InochiGrid
	node         *inochiNode
	pivot        [2]float64
}

type inochiGroup struct {
	Node *inochiNode
	Info InochiGroupInfo
}

func newInochiNode(id uint32, name, kind string, offset [2]float64) *inochiNode {
	return &inochiNode{inochiNodeBase: inochiNodeBase{
		ID: id, Name: name, Type: kind, Enabled: true, Transform: inochiTransform{
			Translation: [3]float64{offset[0], offset[1], 0}, Scale: [2]float64{1, 1},
		},
	}}
}

func inochiPivotInCanvas(pivot []float32, center [2]float64) bool {
	return len(pivot) == 2 && pivot[0] >= 0 && float64(pivot[0]) <= 2*center[0] &&
		pivot[1] >= 0 && float64(pivot[1]) <= 2*center[1]
}

func normalizeInochiGroupKind(kind string) string {
	if kind == "" {
		return "Node"
	}
	return kind
}

func buildInochiGroups(groups []InochiGroup, targets map[string]inochiTarget, used map[uint32]string,
	center [2]float64, scale float64, root *inochiNode) (map[string]inochiGroup, []InochiGroupInfo, map[string]string, error) {
	parents := make(map[string]inochiGroup)
	var report []InochiGroupInfo
	parentIDs := map[string]string{}
	groupNames := map[string]string{}
	for _, group := range groups {
		if !validMotionID(group.ID) || targets[group.ID].ID != 0 ||
			strings.TrimSpace(group.Name) == "" || strings.ContainsRune(group.Name, 0) {
			return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q needs a unique UUID and nonempty name", group.Name)
		}
		if !inochiPivotInCanvas(group.Pivot, center) {
			return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q needs enabled parts and an in-canvas pivot", group.Name)
		}
		kind := normalizeInochiGroupKind(group.Kind)
		switch kind {
		case "Node", "Composite", "MeshGroup":
		default:
			return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q has unknown kind %q", group.Name, group.Kind)
		}
		if kind != "Composite" && (group.BlendMode != "" || group.Opacity != nil || group.Tint != nil || group.ScreenTint != nil || len(group.Masks) > 0) {
			return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q appearance/mask fields require kind \"Composite\"", group.Name)
		}
		if kind != "MeshGroup" && (group.Grid != nil || group.Topology != nil || group.DynamicDeformation) {
			return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q mesh fields require kind \"MeshGroup\"", group.Name)
		}
		id := psdFileID("inochi-group", group.ID)
		if other := used[id]; other != "" {
			return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q node ID collides with %q", group.Name, other)
		}
		x, y := float64(group.Pivot[0]), float64(group.Pivot[1])
		pivot := [2]float64{x * scale, y * scale}
		node := newInochiNode(id, group.Name, kind, [2]float64{(x - center[0]) * scale, (y - center[1]) * scale})
		if group.ZSort != nil {
			if !finiteInochi64(*group.ZSort) || *group.ZSort < -10000 || *group.ZSort > 10000 {
				return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q z_sort must be in [-10000, 10000]", group.Name)
			}
			node.ZSort = *group.ZSort
		}

		var meshVerts int
		var meshGrid *InochiGrid
		switch kind {
		case "Composite":
			comp := &inochiComposite{
				BlendMode:          "Normal",
				MaskThreshold:      0.5,
				Opacity:            1,
				PropagateMeshGroup: true,
			}
			if group.BlendMode != "" {
				if !ValidInochiBlendMode(group.BlendMode) {
					return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: composite %q has unknown blend_mode %q", group.Name, group.BlendMode)
				}
				comp.BlendMode = group.BlendMode
			}
			if group.Opacity != nil {
				if !finiteInochi64(*group.Opacity) || *group.Opacity < 0 || *group.Opacity > 1 {
					return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: composite %q opacity must be in [0, 1]", group.Name)
				}
				comp.Opacity = float32(*group.Opacity)
			}
			if group.Tint != nil {
				if !validInochiRGB(*group.Tint) {
					return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: composite %q tint channels must be in [0, 1]", group.Name)
				}
				t := *group.Tint
				comp.Tint = &t
			}
			if group.ScreenTint != nil {
				if !validInochiRGB(*group.ScreenTint) {
					return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: composite %q screen_tint channels must be in [0, 1]", group.Name)
				}
				st := *group.ScreenTint
				comp.ScreenTint = &st
			}
			if len(group.Masks) > 0 {
				if len(group.Masks) > 32 {
					return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: composite %q supports at most 32 masks", group.Name)
				}
				seenMask := make(map[string]bool, len(group.Masks))
				dodge := false
				for _, src := range group.Masks {
					mt := targets[src.Part]
					if mt.ID == 0 || mt.Group || seenMask[src.Part] {
						return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: composite %q mask requires unique enabled part %q", group.Name, src.Part)
					}
					seenMask[src.Part] = true
					switch src.Mode {
					case "Mask":
						if dodge {
							return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: composite %q Mask must precede DodgeMask", group.Name)
						}
					case "DodgeMask":
						dodge = true
					default:
						return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: composite %q unknown mask mode %q", group.Name, src.Mode)
					}
					comp.Masks = append(comp.Masks, inochiMask{Source: mt.ID, Mode: src.Mode})
				}
			}
			node.composite = comp
		case "MeshGroup":
			if group.Grid != nil && group.Topology != nil {
				return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: mesh group %q cannot set both grid and topology", group.Name)
			}
			var grid InochiGrid
			switch {
			case group.Topology != nil:
				if err := group.Topology.validate(); err != nil {
					return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: mesh group %q: %w", group.Name, err)
				}
				grid = InochiGrid{Topology: group.Topology}
				meshVerts = group.Topology.vertexCount()
			case group.Grid != nil:
				if group.Grid.Topology != nil {
					if group.Grid.Columns != 0 || group.Grid.Rows != 0 {
						return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: mesh group %q has conflicting grid and topology", group.Name)
					}
					if err := group.Grid.Topology.validate(); err != nil {
						return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: mesh group %q: %w", group.Name, err)
					}
					grid = *group.Grid
					meshVerts = group.Grid.Topology.vertexCount()
				} else {
					if group.Grid.Columns < 2 || group.Grid.Columns > 32 || group.Grid.Rows < 2 || group.Grid.Rows > 32 {
						return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: mesh group %q grid needs 2 to 32 rows and columns", group.Name)
					}
					grid = *group.Grid
					meshVerts = grid.Columns * grid.Rows
				}
			default:
				grid = InochiGrid{Columns: 2, Rows: 2}
				meshVerts = 4
			}
			meshGrid = &grid
			node.meshGroup = &inochiMeshGroup{
				DynamicDeformation: group.DynamicDeformation,
				TranslateChildren:  true,
			}
		}

		infoKind := ""
		if kind != "Node" {
			infoKind = kind
		}
		info := InochiGroupInfo{Parent: group.Parent, ID: group.ID, Name: group.Name, Kind: infoKind, NodeID: id, Pivot: pivot, Parts: group.Parts}
		for _, part := range group.Parts {
			target := targets[part]
			if target.ID == 0 || target.Group || parents[part].Node != nil {
				return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q contains unknown, disabled or repeated part %q", group.Name, part)
			}
			parents[part] = inochiGroup{Node: node, Info: info}
		}
		targets[group.ID] = inochiTarget{
			ID:           id,
			Group:        true,
			Kind:         kind,
			MeshVertices: meshVerts,
			meshGrid:     meshGrid,
			node:         node,
			pivot:        pivot,
		}
		used[id] = group.ID
		parentIDs[group.ID] = group.Parent
		if _, dup := groupNames[group.Name]; dup {
			groupNames[group.Name] = ""
		} else {
			groupNames[group.Name] = group.ID
		}
		report = append(report, info)
	}
	for _, group := range groups {
		target := targets[group.ID]
		parent := root
		if group.Parent != "" && group.Parent != "root" {
			parentKey := group.Parent
			if targets[parentKey].node == nil && !targets[parentKey].Group && targets[parentKey].ID != 0 {
				// Group is parented under an enabled Part node (e.g. PropRig under a prop Part).
				// Reparent it onto partNodes[parentKey] in writeInochiFromBaked once Part nodes exist.
				parent.Children = append(parent.Children, target.node)
				continue
			}
			if targets[parentKey].node == nil {
				if resolved := groupNames[parentKey]; resolved != "" {
					parentKey = resolved
				}
			}
			for id, depth := parentKey, 1; id != "" && id != "root"; id, depth = parentIDs[id], depth+1 {
				if targets[id].node == nil && !targets[id].Group && targets[id].ID != 0 {
					// Reached an enabled Part ancestor (valid non-group root of this subchain).
					break
				}
				if targets[id].node == nil {
					if resolved := groupNames[id]; resolved != "" {
						id = resolved
					}
				}
				if targets[id].node == nil || depth > 32 || id == group.ID {
					return nil, nil, nil, fmt.Errorf("E_INOCHI_RIG: invalid, cyclic or deep parent chain for %q", group.ID)
				}
			}
			t := targets[parentKey]
			parent = t.node
			for i := range t.pivot {
				target.node.Transform.Translation[i] = target.pivot[i] - t.pivot[i]
			}
		}
		parent.Children = append(parent.Children, target.node)
	}
	return parents, report, groupNames, nil
}
