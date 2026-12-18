package pilot

import (
	"fmt"
	"slices"
	"strings"
)

// VariantSelection maps a variant_group ID to the chosen variant_name.
type VariantSelection map[string]string

// VariantOption describes one selectable option inside a VariantGroup.
type VariantOption struct {
	Name     string   `json:"name"`
	Default  bool     `json:"default"`
	LayerIDs []string `json:"layer_ids"`
}

// VariantGroupInfo summarizes a mutually exclusive swap group in a revision.
type VariantGroupInfo struct {
	Group   string          `json:"group"`
	Default string          `json:"default,omitempty"`
	Options []VariantOption `json:"options"`
}

// VariantCatalog lists all declared swap groups and standalone alternate layers.
type VariantCatalog struct {
	Groups               []VariantGroupInfo `json:"groups"`
	StandaloneAlternates []string           `json:"standalone_alternates,omitempty"`
}

// ParseVariantSelection parses a comma-separated "group=name,group2=name2" specification.
func ParseVariantSelection(spec string) (VariantSelection, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	sel := make(VariantSelection)
	for _, item := range strings.Split(spec, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		eq := strings.IndexByte(item, '=')
		if eq <= 0 || eq == len(item)-1 {
			return nil, fmt.Errorf("E_SCHEMA: invalid variant selector %q (expected group=name)", item)
		}
		group := strings.TrimSpace(item[:eq])
		name := strings.TrimSpace(item[eq+1:])
		if group == "" || name == "" {
			return nil, fmt.Errorf("E_SCHEMA: invalid variant selector %q (expected group=name)", item)
		}
		if _, dup := sel[group]; dup {
			return nil, fmt.Errorf("E_SCHEMA: duplicate variant group %q in selection", group)
		}
		sel[group] = name
	}
	if len(sel) == 0 {
		return nil, nil
	}
	return sel, nil
}

// ValidateVariants verifies layer variant_group / variant_name integrity.
func (rev Revision) ValidateVariants() error {
	defaultsByGroup := make(map[string]string)
	altStateByOption := make(map[[2]string]bool)
	for _, layer := range rev.Layers {
		if (layer.VariantGroup == "") != (layer.VariantName == "") {
			return fmt.Errorf("E_SCHEMA: layer %q must set both variant_group and variant_name", layer.ID)
		}
		if layer.VariantGroup == "" {
			continue
		}
		if layer.ReferenceOnly {
			return fmt.Errorf("E_SCHEMA: reference layer %q cannot belong to variant group %q", layer.ID, layer.VariantGroup)
		}
		key := [2]string{layer.VariantGroup, layer.VariantName}
		if prevAlt, seen := altStateByOption[key]; seen && prevAlt != layer.Alternate {
			return fmt.Errorf("E_SCHEMA: variant %q=%q mixes default and alternate layers", layer.VariantGroup, layer.VariantName)
		}
		altStateByOption[key] = layer.Alternate
		if !layer.Alternate {
			if prev, exists := defaultsByGroup[layer.VariantGroup]; exists && prev != layer.VariantName {
				return fmt.Errorf("E_SCHEMA: variant group %q has multiple default variants (%q and %q)", layer.VariantGroup, prev, layer.VariantName)
			}
			defaultsByGroup[layer.VariantGroup] = layer.VariantName
		}
	}
	return nil
}

// VariantCatalog returns all declared swap groups and ungrouped alternate layers in stable order.
func (rev Revision) VariantCatalog() VariantCatalog {
	cat := VariantCatalog{Groups: make([]VariantGroupInfo, 0)}
	groupIndex := make(map[string]int)
	for _, layer := range rev.Layers {
		if layer.ReferenceOnly {
			continue
		}
		if layer.VariantGroup == "" {
			if layer.Alternate {
				cat.StandaloneAlternates = append(cat.StandaloneAlternates, layer.ID)
			}
			continue
		}
		gi, ok := groupIndex[layer.VariantGroup]
		if !ok {
			gi = len(cat.Groups)
			groupIndex[layer.VariantGroup] = gi
			cat.Groups = append(cat.Groups, VariantGroupInfo{Group: layer.VariantGroup})
		}
		grp := &cat.Groups[gi]
		if !layer.Alternate {
			grp.Default = layer.VariantName
		}
		oi := slices.IndexFunc(grp.Options, func(o VariantOption) bool { return o.Name == layer.VariantName })
		if oi < 0 {
			grp.Options = append(grp.Options, VariantOption{
				Name:     layer.VariantName,
				Default:  !layer.Alternate,
				LayerIDs: []string{layer.ID},
			})
		} else {
			grp.Options[oi].LayerIDs = append(grp.Options[oi].LayerIDs, layer.ID)
		}
	}
	return cat
}

// ApplyVariants returns a shallow-cloned revision with Alternate visibility switched
// according to sel so every renderer and exporter composites the chosen swap variants.
func (rev Revision) ApplyVariants(sel VariantSelection) (Revision, error) {
	if len(sel) == 0 {
		return rev, nil
	}
	if err := rev.ValidateVariants(); err != nil {
		return Revision{}, err
	}
	cat := rev.VariantCatalog()
	byGroup := make(map[string]VariantGroupInfo, len(cat.Groups))
	for _, g := range cat.Groups {
		byGroup[g.Group] = g
	}
	for group, choice := range sel {
		info, ok := byGroup[group]
		if !ok {
			return Revision{}, fmt.Errorf("E_VARIANT: variant group %q not found", group)
		}
		if choice == "none" {
			continue
		}
		if !slices.ContainsFunc(info.Options, func(o VariantOption) bool { return o.Name == choice }) {
			return Revision{}, fmt.Errorf("E_VARIANT: variant %q not found in group %q", choice, group)
		}
	}
	out := rev
	out.Layers = slices.Clone(rev.Layers)
	for i := range out.Layers {
		g := out.Layers[i].VariantGroup
		if g == "" {
			continue
		}
		choice, active := sel[g]
		if !active {
			continue
		}
		out.Layers[i].Alternate = (out.Layers[i].VariantName != choice)
	}
	return out, nil
}
