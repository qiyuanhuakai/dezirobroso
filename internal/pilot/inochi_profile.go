package pilot

import "slices"

const (
	ProfileStockInochi08 = InochiProfile
	ProfileNijiliveExt   = "nijilive-ext"
)

// ValidInochiProfile reports whether profile is a recognized INP export profile.
func ValidInochiProfile(profile string) bool {
	return profile == "" || profile == InochiProfile || profile == "stock-inochi-0.8" || profile == ProfileNijiliveExt
}

func isNijiliveProfile(profile string) bool {
	return profile == ProfileNijiliveExt
}

// These are compiler decisions, not a certification of every external player.
type InochiFeature struct {
	Object  string       `json:"object"`
	Feature string       `json:"feature"`
	Outcome string       `json:"outcome"`
	Detail  string       `json:"detail,omitempty"`
	Bake    *TextureBake `json:"bake,omitempty"`
}

// Error is measured against the rasterizer's straight RGBA8 samples, not a
// bound on curve flattening, a moving mesh or an external player's output.
type TextureBake struct {
	Crop     [4]int  `json:"crop_xywh_px"`
	Scale    int     `json:"samples_per_canvas_unit_per_axis"`
	Samples  int     `json:"texels"`
	MaxError float64 `json:"max_premultiply_error_rgb8"`
}

func feature(id, name, outcome string) InochiFeature {
	return InochiFeature{Object: id, Feature: name, Outcome: outcome}
}

func (report InochiReport) CompatibilityFor(rig InochiRig, native bool) []InochiFeature {
	rows := rig.Compatibility(native)
	for _, part := range report.Parts {
		row := feature(part.PartID, "vector paint to premultiplied PNG", "baked")
		row.Bake = &part.Bake
		rows = append(rows, row)
		for _, src := range part.Masks {
			rows = append(rows, feature(part.PartID, src.Mode+": "+src.Part, "direct"))
		}
		if part.DynamicClip != nil {
			rows = append(rows, feature(part.PartID, "Mask: "+part.DynamicClip.TargetPartID, "direct"))
		}
	}
	return rows
}

func (rig InochiRig) HasControllers() bool {
	return len(rig.Attachments) > 0 || rig.HasCloth() || len(rig.Actions) > 0 || len(rig.Correctives) > 0
}

func (rig InochiRig) HasCloth() bool {
	return slices.ContainsFunc(rig.Parameters, func(p InochiParameter) bool { return p.PetRole == "ClothVertex" })
}

func (rig InochiRig) Compatibility(native bool) []InochiFeature {
	features := []InochiFeature{feature("model", "INP v0.8.6 embedded textures (SDK 0.8.7)", "direct")}
	for _, a := range rig.Attachments {
		outcome := "unsupported"
		if native {
			outcome = "direct"
		}
		features = append(features, feature(a.Parameter, "dynamic attachment: "+a.Source, outcome))
	}
	for _, c := range rig.Correctives {
		row := feature(c.Target, "corrective driver: "+c.X+" + "+c.Y, "direct")
		if !native {
			row.Outcome = "lossy"
			row.Detail = "2D keys remain editable. Match both driver values manually on the target axes. Changing either source alone no longer updates the correction."
		}
		features = append(features, row)
	}
	for _, a := range rig.Actions {
		outcome := "unsupported"
		if native {
			outcome = "direct"
		}
		features = append(features, feature(a.ID, "desktop action: "+a.Trigger, outcome))
		for _, part := range a.HitParts {
			features = append(features, feature(part, "tap action: "+a.ID, outcome))
		}
	}
	for _, g := range rig.Groups {
		kind := "transform group"
		switch g.Kind {
		case "Composite":
			kind = "composite group"
		case "MeshGroup":
			kind = "mesh deformation group"
		}
		features = append(features, feature(g.ID, kind, "direct"))
	}
	for _, s := range rig.PartStyles {
		if s.BlendMode != "" && s.BlendMode != "Normal" {
			features = append(features, feature(s.PartID, "blend mode: "+s.BlendMode, "direct"))
		}
		if s.EmissivePNG != "" {
			features = append(features, feature(s.PartID, "emissive texture", "direct"))
		}
		if s.BumpPNG != "" {
			features = append(features, feature(s.PartID, "bump texture", "direct"))
		}
	}
	for _, id := range sortedMeshIDs(rig.Meshes) {
		mesh := rig.Meshes[id]
		kind := "grid triangles"
		if mesh.Topology != nil {
			kind = "authored triangles"
		}
		features = append(features, feature(id, kind, "direct"))
	}
	for _, p := range rig.Parameters {
		id := p.ID
		if id == "" {
			id = p.Name
		}
		kind := "scalar keys"
		if len(p.KeysY) > 0 {
			kind = "2D linear keys"
		}
		features = append(features, feature(id, kind, "direct"))
		if p.MergeMode != "" && p.MergeMode != "Additive" {
			features = append(features, feature(id, "merge mode: "+p.MergeMode, "direct"))
		}
		if p.InterpolateMode != "" && p.InterpolateMode != "Linear" {
			features = append(features, feature(id, "interpolation: "+p.InterpolateMode, "direct"))
		}
		if p.Tracking != nil {
			features = append(features, feature(id, "Session tracking: "+p.Tracking.Source, "direct"))
		}
		if p.PetRole != "" {
			result := "unsupported"
			if native {
				result = "direct"
			}
			features = append(features, feature(id, "desktop input: "+p.PetRole, result))
		}
	}
	for _, p := range rig.Pendulums {
		features = append(features, feature(p.ID, "SimplePhysics", "direct"))
	}
	for _, a := range rig.Animations {
		features = append(features, feature(a.Name, "native animation", "direct"))
	}
	if s := rig.Skeleton; s != nil {
		skelID := s.Name
		if skelID == "" {
			skelID = "skeleton"
		}
		if len(s.Bones) > 0 {
			features = append(features, feature(skelID, "skeleton FK bones", "direct"))
		}
		if len(s.Skin) > 0 {
			outcome := "baked"
			if native {
				outcome = "direct"
			}
			features = append(features, feature(skelID, "skeleton DQS skinning", outcome))
		}
		for _, ik := range s.IK {
			outcome := "baked"
			if native {
				outcome = "direct"
			}
			features = append(features, feature(ik.Name, "skeleton IK constraint", outcome))
		}
		for _, path := range s.Paths {
			features = append(features, feature(path.Name, "skeleton path deformer", "baked"))
		}
		for _, w := range s.Welds {
			id := w.Name
			if id == "" {
				id = w.PartA + ":" + w.PartB
			}
			features = append(features, feature(id, "skeleton seam weld", "baked"))
		}
		for _, rbf := range s.RBFBridges {
			features = append(features, feature(rbf.Name, "skeleton RBF bridge", "baked"))
		}
		for _, clip := range s.Clips {
			features = append(features, feature(clip.Name, "skeleton clip to INP animation", "baked"))
		}
	}
	return features
}

func sortedMeshIDs(meshes map[string]InochiGrid) []string {
	ids := make([]string, 0, len(meshes))
	for id := range meshes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
