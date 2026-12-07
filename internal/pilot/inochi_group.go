package pilot

import (
	"fmt"
	"strings"
)

// InochiGroup assigns enabled parts to a shared transform without changing
// their draw order. The pivot is expressed in source canvas pixels.
type InochiGroup struct {
	Parent string    `json:"parent_id,omitempty"`
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Pivot  []float32 `json:"pivot_xy_px"`
	Parts  []string  `json:"part_ids"`
}

type inochiTarget struct {
	ID           uint32
	Group        bool
	MeshVertices int
	node         *inochiNode
	pivot        [2]float64
}

type inochiGroup struct {
	Node *inochiNode
	Info InochiGroupInfo
}

func newInochiNode(id uint32, name, kind string, offset [2]float64) *inochiNode {
	return &inochiNode{ID: id, Name: name, Type: kind, Enabled: true, Transform: inochiTransform{
		Translation: [3]float64{offset[0], offset[1], 0}, Scale: [2]float64{1, 1},
	}}
}

func inochiPivotInCanvas(pivot []float32, center [2]float64) bool {
	return len(pivot) == 2 && pivot[0] >= 0 && float64(pivot[0]) <= 2*center[0] &&
		pivot[1] >= 0 && float64(pivot[1]) <= 2*center[1]
}

func buildInochiGroups(groups []InochiGroup, targets map[string]inochiTarget, used map[uint32]string,
	center [2]float64, scale float64, root *inochiNode) (map[string]inochiGroup, []InochiGroupInfo, error) {
	parents := make(map[string]inochiGroup)
	var report []InochiGroupInfo
	parentIDs := map[string]string{}
	for _, group := range groups {
		if !validMotionID(group.ID) || targets[group.ID].ID != 0 ||
			strings.TrimSpace(group.Name) == "" || strings.ContainsRune(group.Name, 0) {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q needs a unique UUID and nonempty name", group.Name)
		}
		if !inochiPivotInCanvas(group.Pivot, center) {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q needs enabled parts and an in-canvas pivot", group.Name)
		}
		id := psdFileID("inochi-group", group.ID)
		if other := used[id]; other != "" {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q node ID collides with %q", group.Name, other)
		}
		x, y := float64(group.Pivot[0]), float64(group.Pivot[1])
		pivot := [2]float64{x * scale, y * scale}
		node := newInochiNode(id, group.Name, "Node", [2]float64{(x - center[0]) * scale, (y - center[1]) * scale})
		info := InochiGroupInfo{Parent: group.Parent, ID: group.ID, Name: group.Name, NodeID: id, Pivot: pivot, Parts: group.Parts}
		for _, part := range group.Parts {
			target := targets[part]
			if target.ID == 0 || target.Group || parents[part].Node != nil {
				return nil, nil, fmt.Errorf("E_INOCHI_RIG: group %q contains unknown, disabled or repeated part %q", group.Name, part)
			}
			parents[part] = inochiGroup{Node: node, Info: info}
		}
		targets[group.ID], used[id] = inochiTarget{ID: id, Group: true, node: node, pivot: pivot}, group.ID
		parentIDs[group.ID] = group.Parent
		report = append(report, info)
	}
	for _, group := range groups {
		target := targets[group.ID]
		parent := root
		if group.Parent != "" && group.Parent != "root" {
			for id, depth := group.Parent, 1; id != "" && id != "root"; id, depth = parentIDs[id], depth+1 {
				if targets[id].node == nil || depth > 32 || id == group.ID {
					return nil, nil, fmt.Errorf("E_INOCHI_RIG: invalid, cyclic or deep parent chain for %q", group.ID)
				}
			}
			t := targets[group.Parent]
			parent = t.node
			for i := range t.pivot {
				target.node.Transform.Translation[i] = target.pivot[i] - t.pivot[i]
			}
		}
		parent.Children = append(parent.Children, target.node)
	}
	for _, group := range groups {
		if len(group.Parts) == 0 && len(targets[group.ID].node.Children) == 0 {
			return nil, nil, fmt.Errorf("E_INOCHI_RIG: empty group %q", group.ID)
		}
	}
	return parents, report, nil
}
