package pilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// InochiRigPreset defines a named outfit or look preset stored inside a single
// layered drawing project. Each preset pairs layer-group / layer / variant
// visibility rules with an optional MotionParts subset and either a standalone
// InochiRig or an overlay inherited from a base rig (such as "default" head/body).
type InochiRigPreset struct {
	Name          string           `json:"name,omitempty"`
	Description   string           `json:"description,omitempty"`
	Default       bool             `json:"default,omitempty"`
	ActiveGroups  []string         `json:"active_groups,omitempty"`
	HiddenGroups  []string         `json:"hidden_groups,omitempty"`
	VisibleLayers []string         `json:"visible_layers,omitempty"`
	HiddenLayers  []string         `json:"hidden_layers,omitempty"`
	Variants      VariantSelection `json:"variants,omitempty"`
	MotionParts   []MotionPart     `json:"motion_parts,omitempty"`
	InheritRig    string           `json:"inherit_rig,omitempty"`
	Rig           *InochiRig       `json:"inochi_rig,omitempty"`
}

// RigPresetSummary is a compact descriptor returned by inspect/list APIs.
type RigPresetSummary struct {
	ID            string           `json:"id"`
	Name          string           `json:"name,omitempty"`
	Description   string           `json:"description,omitempty"`
	Default       bool             `json:"default,omitempty"`
	ActiveGroups  []string         `json:"active_groups,omitempty"`
	HiddenGroups  []string         `json:"hidden_groups,omitempty"`
	VisibleLayers []string         `json:"visible_layers,omitempty"`
	HiddenLayers  []string         `json:"hidden_layers,omitempty"`
	Variants      VariantSelection `json:"variants,omitempty"`
	InheritRig    string           `json:"inherit_rig,omitempty"`
	HasRig        bool             `json:"has_rig"`
	MotionParts   int              `json:"motion_part_count,omitempty"`
}

func validRigPresetID(id string) bool {
	if id == "" || len(id) > 64 || id == "default" {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (i > 0 && (c == '-' || c == '_'))
		if !ok {
			return false
		}
	}
	return true
}

// ReadInochiRigPreset decodes and validates a single InochiRigPreset JSON object.
func ReadInochiRigPreset(r io.Reader) (InochiRigPreset, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxInochiRigBytes+1))
	if err != nil {
		return InochiRigPreset{}, err
	}
	if len(raw) > MaxInochiRigBytes {
		return InochiRigPreset{}, errors.New("E_INOCHI_RIG: rig preset JSON exceeds size limit")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var preset InochiRigPreset
	if err := dec.Decode(&preset); err != nil {
		return InochiRigPreset{}, fmt.Errorf("E_INOCHI_RIG: %w", err)
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); err != io.EOF {
		return InochiRigPreset{}, errors.New("E_INOCHI_RIG: expected a single rig preset object")
	}
	return preset, nil
}

// CloneInochiRigPresets deep-copies a preset map via JSON roundtrip so callers
// cannot alias nested slices or maps across revisions.
func CloneInochiRigPresets(src map[string]InochiRigPreset) map[string]InochiRigPreset {
	if len(src) == 0 {
		return nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return nil
	}
	var out map[string]InochiRigPreset
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// ListRigPresets returns a deterministically sorted summary of all saved rig presets.
func (rev Revision) ListRigPresets() []RigPresetSummary {
	if len(rev.RigPresets) == 0 {
		return nil
	}
	keys := slices.Sorted(maps.Keys(rev.RigPresets))
	out := make([]RigPresetSummary, 0, len(keys))
	for _, id := range keys {
		p := rev.RigPresets[id]
		out = append(out, RigPresetSummary{
			ID:            id,
			Name:          p.Name,
			Description:   p.Description,
			Default:       p.Default,
			ActiveGroups:  slices.Clone(p.ActiveGroups),
			HiddenGroups:  slices.Clone(p.HiddenGroups),
			VisibleLayers: slices.Clone(p.VisibleLayers),
			HiddenLayers:  slices.Clone(p.HiddenLayers),
			Variants:      maps.Clone(p.Variants),
			InheritRig:    p.InheritRig,
			HasRig:        p.Rig != nil || p.InheritRig != "",
			MotionParts:   len(p.MotionParts),
		})
	}
	return out
}

// ValidateRigPresets verifies preset IDs, referenced groups/layers/variants,
// single default flag, and acyclic inherit_rig chains.
func (rev Revision) ValidateRigPresets() error {
	if len(rev.RigPresets) == 0 {
		return nil
	}
	groupIDs := make(map[string]bool, len(rev.Groups))
	for _, g := range rev.Groups {
		groupIDs[g.ID] = true
	}
	layerIDs := make(map[string]bool, len(rev.Layers))
	for _, l := range rev.Layers {
		if !l.ReferenceOnly {
			layerIDs[l.ID] = true
		}
	}
	defaultID := ""
	for _, id := range slices.Sorted(maps.Keys(rev.RigPresets)) {
		if !validRigPresetID(id) {
			return fmt.Errorf("E_INOCHI_RIG: invalid rig preset id %q (use lowercase letters, digits, '-' or '_', not \"default\")", id)
		}
		p := rev.RigPresets[id]
		if p.Default {
			if defaultID != "" {
				return fmt.Errorf("E_INOCHI_RIG: multiple default rig presets (%q and %q)", defaultID, id)
			}
			defaultID = id
		}
		for _, gid := range p.ActiveGroups {
			if !groupIDs[gid] {
				return fmt.Errorf("E_INOCHI_RIG: rig preset %q references unknown active group %q", id, gid)
			}
		}
		for _, gid := range p.HiddenGroups {
			if !groupIDs[gid] {
				return fmt.Errorf("E_INOCHI_RIG: rig preset %q references unknown hidden group %q", id, gid)
			}
		}
		for _, lid := range p.VisibleLayers {
			if !layerIDs[lid] {
				return fmt.Errorf("E_INOCHI_RIG: rig preset %q references unknown visible layer %q", id, lid)
			}
		}
		for _, lid := range p.HiddenLayers {
			if !layerIDs[lid] {
				return fmt.Errorf("E_INOCHI_RIG: rig preset %q references unknown hidden layer %q", id, lid)
			}
		}
		if len(p.Variants) > 0 {
			if _, err := rev.ApplyVariants(p.Variants); err != nil {
				return fmt.Errorf("E_INOCHI_RIG: rig preset %q variants: %w", id, err)
			}
		}
		if p.InheritRig != "" && p.InheritRig != "default" {
			if _, ok := rev.RigPresets[p.InheritRig]; !ok {
				return fmt.Errorf("E_INOCHI_RIG: rig preset %q inherits unknown preset %q", id, p.InheritRig)
			}
		}
		// Cycle detection on inherit_rig chain.
		seen := map[string]bool{id: true}
		cur := p.InheritRig
		for cur != "" && cur != "default" {
			if seen[cur] {
				return fmt.Errorf("E_INOCHI_RIG: cyclic inherit_rig chain involving %q", cur)
			}
			seen[cur] = true
			cur = rev.RigPresets[cur].InheritRig
		}
	}
	return nil
}

// MergeInochiRigs merges overlay on top of base without mutating either input.
// Map entries in overlay override matching keys; groups/parameters/pendulums/
// part_styles/animations replace matching identifiers or append in stable order.
func MergeInochiRigs(base, overlay InochiRig) InochiRig {
	cloneRig := func(r InochiRig) InochiRig {
		raw, err := json.Marshal(r)
		if err != nil {
			return r
		}
		var out InochiRig
		_ = json.Unmarshal(raw, &out)
		return out
	}
	out := cloneRig(base)
	ov := cloneRig(overlay)

	if len(ov.Masks) > 0 {
		if out.Masks == nil {
			out.Masks = make(map[string][]InochiMaskSource, len(ov.Masks))
		}
		maps.Copy(out.Masks, ov.Masks)
	}
	if len(ov.Pivots) > 0 {
		if out.Pivots == nil {
			out.Pivots = make(map[string][]float32, len(ov.Pivots))
		}
		maps.Copy(out.Pivots, ov.Pivots)
	}
	if len(ov.Meshes) > 0 {
		if out.Meshes == nil {
			out.Meshes = make(map[string]InochiGrid, len(ov.Meshes))
		}
		maps.Copy(out.Meshes, ov.Meshes)
	}
	if len(ov.Rest) > 0 {
		if out.Rest == nil {
			out.Rest = make(map[string]InochiRest, len(ov.Rest))
		}
		maps.Copy(out.Rest, ov.Rest)
	}
	if len(ov.Groups) > 0 {
		byID := make(map[string]int, len(out.Groups))
		for i, g := range out.Groups {
			byID[g.ID] = i
		}
		for _, g := range ov.Groups {
			if idx, ok := byID[g.ID]; ok {
				out.Groups[idx] = g
			} else {
				byID[g.ID] = len(out.Groups)
				out.Groups = append(out.Groups, g)
			}
		}
	}
	if len(ov.Parameters) > 0 {
		byKey := make(map[string]int, len(out.Parameters))
		paramKey := func(p InochiParameter) string {
			if p.ID != "" {
				return "id:" + p.ID
			}
			return "name:" + p.Name
		}
		for i, p := range out.Parameters {
			byKey[paramKey(p)] = i
		}
		for _, p := range ov.Parameters {
			k := paramKey(p)
			if idx, ok := byKey[k]; ok {
				// Merge bindings inside matching parameter by appending overlay channels/translations/deformations.
				merged := out.Parameters[idx]
				merged.Channels = append(merged.Channels, p.Channels...)
				merged.Translations = append(merged.Translations, p.Translations...)
				merged.Deformations = append(merged.Deformations, p.Deformations...)
				if p.Tracking != nil {
					merged.Tracking = p.Tracking
				}
				if p.MergeMode != "" {
					merged.MergeMode = p.MergeMode
				}
				if p.InterpolateMode != "" {
					merged.InterpolateMode = p.InterpolateMode
				}
				out.Parameters[idx] = merged
			} else {
				byKey[k] = len(out.Parameters)
				out.Parameters = append(out.Parameters, p)
			}
		}
	}
	if len(ov.Pendulums) > 0 {
		byID := make(map[string]int, len(out.Pendulums))
		for i, p := range out.Pendulums {
			byID[p.ID] = i
		}
		for _, p := range ov.Pendulums {
			if p.ID != "" {
				if idx, ok := byID[p.ID]; ok {
					out.Pendulums[idx] = p
					continue
				}
				byID[p.ID] = len(out.Pendulums)
			}
			out.Pendulums = append(out.Pendulums, p)
		}
	}
	if len(ov.PartStyles) > 0 {
		byPart := make(map[string]int, len(out.PartStyles))
		for i, ps := range out.PartStyles {
			byPart[ps.PartID] = i
		}
		for _, ps := range ov.PartStyles {
			if idx, ok := byPart[ps.PartID]; ok {
				out.PartStyles[idx] = ps
			} else {
				byPart[ps.PartID] = len(out.PartStyles)
				out.PartStyles = append(out.PartStyles, ps)
			}
		}
	}
	if len(ov.Animations) > 0 {
		byName := make(map[string]int, len(out.Animations))
		for i, a := range out.Animations {
			byName[a.Name] = i
		}
		for _, a := range ov.Animations {
			if idx, ok := byName[a.Name]; ok {
				out.Animations[idx] = a
			} else {
				byName[a.Name] = len(out.Animations)
				out.Animations = append(out.Animations, a)
			}
		}
	}
	if len(ov.Attachments) > 0 {
		out.Attachments = append(out.Attachments, ov.Attachments...)
	}
	if len(ov.Correctives) > 0 {
		out.Correctives = append(out.Correctives, ov.Correctives...)
	}
	if len(ov.Actions) > 0 {
		out.Actions = append(out.Actions, ov.Actions...)
	}
	if ov.Skeleton != nil {
		out.Skeleton = ov.Skeleton
	}
	return out
}

func (rev Revision) resolvePresetRig(id string) (*InochiRig, error) {
	p, ok := rev.RigPresets[id]
	if !ok {
		return nil, fmt.Errorf("E_INOCHI_RIG: rig preset %q not found", id)
	}
	var base *InochiRig
	switch p.InheritRig {
	case "":
	case "default":
		if rev.Rig != nil {
			r := *rev.Rig
			base = &r
		}
	default:
		inherited, err := rev.resolvePresetRig(p.InheritRig)
		if err != nil {
			return nil, err
		}
		base = inherited
	}
	if base != nil && p.Rig != nil {
		merged := MergeInochiRigs(*base, *p.Rig)
		return &merged, nil
	}
	if p.Rig != nil {
		r := *p.Rig
		return &r, nil
	}
	if base != nil {
		return base, nil
	}
	if rev.Rig != nil {
		r := *rev.Rig
		return &r, nil
	}
	return nil, nil
}

// ResolveRigPreset applies the named outfit/look preset to a shallow-cloned
// Revision (group/layer visibility, variant selection, optional MotionParts)
// and resolves its effective merged InochiRig.
func (rev Revision) ResolveRigPreset(id string) (Revision, *InochiRig, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return rev, rev.Rig, nil
	}
	preset, ok := rev.RigPresets[id]
	if !ok {
		return Revision{}, nil, fmt.Errorf("E_INOCHI_RIG: rig preset %q not found", id)
	}
	out := rev
	out.Groups = slices.Clone(rev.Groups)
	out.Layers = slices.Clone(rev.Layers)

	if len(preset.HiddenGroups) > 0 || len(preset.ActiveGroups) > 0 {
		hiddenSet := make(map[string]bool, len(preset.HiddenGroups))
		for _, gid := range preset.HiddenGroups {
			hiddenSet[gid] = true
		}
		activeSet := make(map[string]bool, len(preset.ActiveGroups))
		for _, gid := range preset.ActiveGroups {
			activeSet[gid] = true
		}
		for i := range out.Groups {
			gid := out.Groups[i].ID
			if hiddenSet[gid] {
				out.Groups[i].Hidden = true
			}
			if activeSet[gid] {
				out.Groups[i].Hidden = false
			}
		}
	}

	if len(preset.HiddenLayers) > 0 || len(preset.VisibleLayers) > 0 {
		hiddenSet := make(map[string]bool, len(preset.HiddenLayers))
		for _, lid := range preset.HiddenLayers {
			hiddenSet[lid] = true
		}
		visibleSet := make(map[string]bool, len(preset.VisibleLayers))
		for _, lid := range preset.VisibleLayers {
			visibleSet[lid] = true
		}
		for i := range out.Layers {
			lid := out.Layers[i].ID
			if hiddenSet[lid] {
				out.Layers[i].Hidden = true
			}
			if visibleSet[lid] {
				out.Layers[i].Hidden = false
			}
		}
	}

	if len(preset.Variants) > 0 {
		var err error
		out, err = out.ApplyVariants(preset.Variants)
		if err != nil {
			return Revision{}, nil, err
		}
	}

	if len(preset.MotionParts) > 0 {
		out.MotionParts = slices.Clone(preset.MotionParts)
	}

	rig, err := rev.resolvePresetRig(id)
	if err != nil {
		return Revision{}, nil, err
	}
	out.Rig = rig
	return out, rig, nil
}

// BindRigPreset binds rest_v1 metadata for a preset's InochiRig when it has
// MotionParts and parameters/meshes referencing them.
func (rev Revision) BindRigPreset(ctx context.Context, id string, preset InochiRigPreset) (InochiRigPreset, error) {
	if preset.Rig == nil {
		return preset, nil
	}
	tmp := rev
	tmp.RigPresets = CloneInochiRigPresets(rev.RigPresets)
	if tmp.RigPresets == nil {
		tmp.RigPresets = make(map[string]InochiRigPreset)
	}
	tmp.RigPresets[id] = preset
	resolvedRev, resolvedRig, err := tmp.ResolveRigPreset(id)
	if err != nil {
		return InochiRigPreset{}, err
	}
	if len(resolvedRev.MotionParts) == 0 || resolvedRig == nil {
		return preset, nil
	}
	bound, err := resolvedRev.BindInochiRig(ctx, *resolvedRig)
	if err != nil {
		return InochiRigPreset{}, err
	}
	out := preset
	if preset.InheritRig == "" {
		out.Rig = bound
	} else {
		r := *preset.Rig
		r.Rest = bound.Rest
		out.Rig = &r
	}
	return out, nil
}
