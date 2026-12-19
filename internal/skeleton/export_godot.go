package skeleton

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// BuildGodotTSCN compiles doc into a Godot 4.x text scene (.tscn, format=3)
// containing a Skeleton2D with nested Bone2D nodes, Polygon2D mesh nodes with
// skeleton weights, optional SkeletonModificationStack2D IK resources, and an
// AnimationPlayer with AnimationLibrary tracks.
func BuildGodotTSCN(doc ExportDoc) (string, error) {
	if err := validateExportDoc(doc); err != nil {
		return "", err
	}
	s := doc.Skeleton
	order, err := s.TopologicalOrder()
	if err != nil {
		return "", err
	}

	// Godot 2D is Y-down (clockwise positive rotation).
	ySign := 1.0
	if !doc.YDown {
		ySign = -1.0
	}

	boneByName := make(map[string]Bone, len(s.Bones))
	for _, b := range s.Bones {
		boneByName[b.Name] = b
	}

	// Compute sanitized Godot node names and Skeleton2D-relative paths for bones.
	boneNodeName := make(map[string]string, len(order))
	boneRelPath := make(map[string]string, len(order))
	boneIdxMap := make(map[string]int, len(order))
	usedSibling := make(map[string]map[string]bool)
	for idx, name := range order {
		b := boneByName[name]
		parentKey := b.Parent
		if usedSibling[parentKey] == nil {
			usedSibling[parentKey] = make(map[string]bool)
		}
		nodeName := sanitizeIdentifier(name, fmt.Sprintf("Bone_%d", idx))
		if usedSibling[parentKey][nodeName] {
			for k := 2; ; k++ {
				cand := fmt.Sprintf("%s_%d", nodeName, k)
				if !usedSibling[parentKey][cand] {
					nodeName = cand
					break
				}
			}
		}
		usedSibling[parentKey][nodeName] = true
		boneNodeName[name] = nodeName
		if b.Parent == "" {
			boneRelPath[name] = nodeName
		} else {
			boneRelPath[name] = boneRelPath[b.Parent] + "/" + nodeName
		}
		boneIdxMap[name] = idx
	}

	parts := sortedParts(doc.Parts)
	emitIKMod := doc.GodotUseIKMod && len(s.IK) > 0
	hasIKTracks := false
	for _, c := range s.Clips {
		if len(c.IKTracks) > 0 {
			hasIKTracks = true
			break
		}
	}
	emitIKTargets := emitIKMod || hasIKTracks

	// Count load_steps = 1 + ext_resources + sub_resources.
	extCount := len(parts)
	subCount := 0
	if emitIKMod {
		subCount += len(s.IK) + 1 // each IK mod + SkeletonModificationStack2D
	}
	if len(s.Clips) > 0 {
		subCount += len(s.Clips) + 1 // each Animation + AnimationLibrary
	}
	loadSteps := 1 + extCount + subCount

	var out strings.Builder
	fmt.Fprintf(&out, "[gd_scene load_steps=%d format=3]\n\n", loadSteps)

	// External resources (textures).
	partTexID := make(map[string]string, len(parts))
	for i, part := range parts {
		id := fmt.Sprintf("tex_%d", i+1)
		partTexID[part.Name] = id
		fileName := sanitizeIdentifier(part.Name, fmt.Sprintf("part_%d", i+1)) + ".png"
		fmt.Fprintf(&out, "[ext_resource type=\"Texture2D\" path=\"res://textures/%s\" id=\"%s\"]\n", fileName, id)
	}
	if len(parts) > 0 {
		out.WriteByte('\n')
	}

	// Sub-resources: optional IK Modification Stack.
	ikTargetNodeName := make(map[string]string, len(s.IK))
	for i, ik := range s.IK {
		ikTargetNodeName[ik.Name] = sanitizeIdentifier(ik.Name, fmt.Sprintf("IKTarget_%d", i+1))
	}
	if emitIKMod {
		for i, ik := range s.IK {
			modID := fmt.Sprintf("ik_mod_%d", i+1)
			solver := ik.EffectiveSolver()
			targetPath := "../IKTargets/" + ikTargetNodeName[ik.Name]
			if solver == IKSolverTwoBone && len(ik.Bones) == 2 {
				fmt.Fprintf(&out, "[sub_resource type=\"SkeletonModification2DTwoBoneIK\" id=\"%s\"]\n", modID)
				fmt.Fprintf(&out, "resource_name = %s\n", godotQuote(ik.Name))
				fmt.Fprintf(&out, "target_nodepath = NodePath(%s)\n", godotQuote(targetPath))
				flipBend := !ik.BendPositive
				if !doc.YDown {
					flipBend = ik.BendPositive
				}
				fmt.Fprintf(&out, "flip_bend_direction = %t\n", flipBend)
				fmt.Fprintf(&out, "joint_one_bone_idx = %d\n", boneIdxMap[ik.Bones[0]])
				fmt.Fprintf(&out, "joint_one_bone2d_node = NodePath(%s)\n", godotQuote(boneRelPath[ik.Bones[0]]))
				fmt.Fprintf(&out, "joint_two_bone_idx = %d\n", boneIdxMap[ik.Bones[1]])
				fmt.Fprintf(&out, "joint_two_bone2d_node = NodePath(%s)\n\n", godotQuote(boneRelPath[ik.Bones[1]]))
			} else {
				fmt.Fprintf(&out, "[sub_resource type=\"SkeletonModification2DFABRIK\" id=\"%s\"]\n", modID)
				fmt.Fprintf(&out, "resource_name = %s\n", godotQuote(ik.Name))
				fmt.Fprintf(&out, "target_nodepath = NodePath(%s)\n", godotQuote(targetPath))
				fmt.Fprintf(&out, "fabrik_data_chain_length = %d\n", len(ik.Bones))
				for bi, bn := range ik.Bones {
					fmt.Fprintf(&out, "joint_data/%d/bone_index = %d\n", bi, boneIdxMap[bn])
					fmt.Fprintf(&out, "joint_data/%d/bone2d_node = NodePath(%s)\n", bi, godotQuote(boneRelPath[bn]))
				}
				out.WriteByte('\n')
			}
		}

		out.WriteString("[sub_resource type=\"SkeletonModificationStack2D\" id=\"mod_stack\"]\n")
		out.WriteString("enabled = true\n")
		fmt.Fprintf(&out, "modification_count = %d\n", len(s.IK))
		for i := range s.IK {
			fmt.Fprintf(&out, "modifications/%d = SubResource(\"ik_mod_%d\")\n", i, i+1)
		}
		out.WriteByte('\n')
	}

	// Sub-resources: Animation clips + AnimationLibrary.
	if len(s.Clips) > 0 {
		for ci, clip := range s.Clips {
			animID := fmt.Sprintf("anim_%d", ci+1)
			fmt.Fprintf(&out, "[sub_resource type=\"Animation\" id=\"%s\"]\n", animID)
			fmt.Fprintf(&out, "resource_name = %s\n", godotQuote(clip.Name))
			fmt.Fprintf(&out, "length = %s\n", fmtFloat(clip.Duration))
			if clip.Loop {
				out.WriteString("loop_mode = 1\n")
			}

			trackIdx := 0
			// Deterministic bone order.
			boneNames := make([]string, 0, len(clip.BoneTracks))
			for bn := range clip.BoneTracks {
				boneNames = append(boneNames, bn)
			}
			sort.Strings(boneNames)

			for _, bn := range boneNames {
				keys := clip.BoneTracks[bn]
				if len(keys) == 0 {
					continue
				}
				sorted := append([]BoneKeyframe(nil), keys...)
				sort.Slice(sorted, func(i, j int) bool { return sorted[i].Time < sorted[j].Time })
				rest := boneByName[bn]
				nodePath := "Skeleton2D/" + boneRelPath[bn]

				hasRot, hasPos, hasScale := false, false, false
				for _, k := range sorted {
					if math.Abs(k.Transform.RotationDeg) > 1e-9 {
						hasRot = true
					}
					if math.Abs(k.Transform.X) > 1e-9 || math.Abs(k.Transform.Y) > 1e-9 {
						hasPos = true
					}
					if math.Abs(k.Transform.EffectiveScaleX()-1) > 1e-9 || math.Abs(k.Transform.EffectiveScaleY()-1) > 1e-9 {
						hasScale = true
					}
				}
				interpCode := godotInterpCode(sorted[0].Interp)

				if hasRot {
					times := make([]string, len(sorted))
					trans := make([]string, len(sorted))
					vals := make([]string, len(sorted))
					for i, k := range sorted {
						times[i] = fmtFloat(k.Time)
						trans[i] = "1"
						rotDeg := (rest.RotationDeg + k.Transform.RotationDeg) * ySign
						vals[i] = fmtFloat(rotDeg * degToRad)
					}
					writeGodotValueTrack(&out, trackIdx, nodePath+":rotation", interpCode, times, trans, vals)
					trackIdx++
				}
				if hasPos {
					times := make([]string, len(sorted))
					trans := make([]string, len(sorted))
					vals := make([]string, len(sorted))
					for i, k := range sorted {
						times[i] = fmtFloat(k.Time)
						trans[i] = "1"
						px := rest.X + k.Transform.X
						py := (rest.Y + k.Transform.Y) * ySign
						vals[i] = fmt.Sprintf("Vector2(%s, %s)", fmtFloat(px), fmtFloat(py))
					}
					writeGodotValueTrack(&out, trackIdx, nodePath+":position", interpCode, times, trans, vals)
					trackIdx++
				}
				if hasScale {
					times := make([]string, len(sorted))
					trans := make([]string, len(sorted))
					vals := make([]string, len(sorted))
					for i, k := range sorted {
						times[i] = fmtFloat(k.Time)
						trans[i] = "1"
						sx := rest.EffectiveScaleX() * k.Transform.EffectiveScaleX()
						sy := rest.EffectiveScaleY() * k.Transform.EffectiveScaleY()
						vals[i] = fmt.Sprintf("Vector2(%s, %s)", fmtFloat(sx), fmtFloat(sy))
					}
					writeGodotValueTrack(&out, trackIdx, nodePath+":scale", interpCode, times, trans, vals)
					trackIdx++
				}
			}

			// IK target position tracks.
			ikNames := make([]string, 0, len(clip.IKTracks))
			for ikn := range clip.IKTracks {
				ikNames = append(ikNames, ikn)
			}
			sort.Strings(ikNames)
			for _, ikn := range ikNames {
				keys := clip.IKTracks[ikn]
				if len(keys) == 0 {
					continue
				}
				sorted := append([]IKKeyframe(nil), keys...)
				sort.Slice(sorted, func(i, j int) bool { return sorted[i].Time < sorted[j].Time })
				targetNode, ok := ikTargetNodeName[ikn]
				if !ok {
					targetNode = sanitizeIdentifier(ikn, "IKTarget")
				}
				times := make([]string, len(sorted))
				trans := make([]string, len(sorted))
				vals := make([]string, len(sorted))
				for i, k := range sorted {
					times[i] = fmtFloat(k.Time)
					trans[i] = "1"
					vals[i] = fmt.Sprintf("Vector2(%s, %s)", fmtFloat(k.TargetX), fmtFloat(k.TargetY*ySign))
				}
				writeGodotValueTrack(&out, trackIdx, "IKTargets/"+targetNode+":position", godotInterpCode(sorted[0].Interp), times, trans, vals)
				trackIdx++
			}
			out.WriteByte('\n')
		}

		out.WriteString("[sub_resource type=\"AnimationLibrary\" id=\"anim_lib\"]\n")
		out.WriteString("data = {\n")
		for ci, clip := range s.Clips {
			comma := ","
			if ci == len(s.Clips)-1 {
				comma = ""
			}
			fmt.Fprintf(&out, "&%s: SubResource(\"anim_%d\")%s\n", godotQuote(clip.Name), ci+1, comma)
		}
		out.WriteString("}\n\n")
	}

	// Scene tree: root Node2D.
	rootName := docBaseName(doc)
	fmt.Fprintf(&out, "[node name=%s type=\"Node2D\"]\n\n", godotQuote(rootName))

	// Skeleton2D node.
	out.WriteString("[node name=\"Skeleton2D\" type=\"Skeleton2D\" parent=\".\"]\n")
	if emitIKMod {
		out.WriteString("modification_stack = SubResource(\"mod_stack\")\n")
	}
	out.WriteByte('\n')

	// Nested Bone2D nodes in topological order.
	for _, name := range order {
		b := boneByName[name]
		parentAttr := "Skeleton2D"
		if b.Parent != "" {
			parentAttr = "Skeleton2D/" + boneRelPath[b.Parent]
		}
		x := b.X
		y := b.Y * ySign
		rotRad := b.RotationDeg * ySign * degToRad
		sx := b.EffectiveScaleX()
		sy := b.EffectiveScaleY()
		restMat := Mat2DFromTRS(x, y, rotRad, sx, sy)

		fmt.Fprintf(&out, "[node name=%s type=\"Bone2D\" parent=%s]\n", godotQuote(boneNodeName[name]), godotQuote(parentAttr))
		fmt.Fprintf(&out, "position = Vector2(%s, %s)\n", fmtFloat(x), fmtFloat(y))
		if math.Abs(rotRad) > 1e-9 {
			fmt.Fprintf(&out, "rotation = %s\n", fmtFloat(rotRad))
		}
		if math.Abs(sx-1) > 1e-9 || math.Abs(sy-1) > 1e-9 {
			fmt.Fprintf(&out, "scale = Vector2(%s, %s)\n", fmtFloat(sx), fmtFloat(sy))
		}
		// Godot Transform2D(xx, xy, yx, yy, ox, oy) -> (A, C, B, D, TX, TY).
		fmt.Fprintf(&out, "rest = Transform2D(%s, %s, %s, %s, %s, %s)\n",
			fmtFloat(restMat.A), fmtFloat(restMat.C),
			fmtFloat(restMat.B), fmtFloat(restMat.D),
			fmtFloat(restMat.TX), fmtFloat(restMat.TY))
		out.WriteString("auto_calculate_length_and_angle = false\n")
		fmt.Fprintf(&out, "length = %s\n", fmtFloat(b.Length))
		out.WriteString("bone_angle = 0.0\n\n")
	}

	// Optional IKTargets container.
	if emitIKTargets && len(s.IK) > 0 {
		out.WriteString("[node name=\"IKTargets\" type=\"Node2D\" parent=\".\"]\n\n")
		for _, ik := range s.IK {
			fmt.Fprintf(&out, "[node name=%s type=\"Node2D\" parent=\"IKTargets\"]\n", godotQuote(ikTargetNodeName[ik.Name]))
			fmt.Fprintf(&out, "position = Vector2(%s, %s)\n\n", fmtFloat(ik.TargetX), fmtFloat(ik.TargetY*ySign))
		}
	}

	// Polygon2D nodes (direct children of root so skeleton = NodePath("../Skeleton2D")).
	for pi, part := range parts {
		partNode := sanitizeIdentifier(part.Name, fmt.Sprintf("Part_%d", pi+1))
		texW, texH := part.EffectiveTexSize()
		fmt.Fprintf(&out, "[node name=%s type=\"Polygon2D\" parent=\".\"]\n", godotQuote(partNode))
		if part.ZOrder != 0 {
			fmt.Fprintf(&out, "z_index = %d\n", part.ZOrder)
		}
		if part.Color != ([4]float64{}) {
			fmt.Fprintf(&out, "color = Color(%s, %s, %s, %s)\n",
				fmtFloat(part.Color[0]), fmtFloat(part.Color[1]),
				fmtFloat(part.Color[2]), fmtFloat(part.Color[3]))
		}
		fmt.Fprintf(&out, "texture = ExtResource(%s)\n", godotQuote(partTexID[part.Name]))
		out.WriteString("skeleton = NodePath(\"../Skeleton2D\")\n")

		// polygon = PackedVector2Array(...)
		polyVals := make([]string, 0, len(part.Vertices)*2)
		for _, v := range part.Vertices {
			polyVals = append(polyVals, fmtFloat(v[0]), fmtFloat(v[1]*ySign))
		}
		fmt.Fprintf(&out, "polygon = PackedVector2Array(%s)\n", strings.Join(polyVals, ", "))

		// uv = PackedVector2Array(...) in pixel coordinates.
		uvVals := make([]string, 0, len(part.Vertices)*2)
		for i := range part.Vertices {
			var u, v float64
			if i < len(part.UVs) {
				u = part.UVs[i][0] * float64(texW)
				v = part.UVs[i][1] * float64(texH)
			}
			uvVals = append(uvVals, fmtFloat(u), fmtFloat(v))
		}
		fmt.Fprintf(&out, "uv = PackedVector2Array(%s)\n", strings.Join(uvVals, ", "))

		// polygons = [PackedInt32Array(...), ...]
		triStrs := make([]string, 0, len(part.Triangles))
		for _, t := range part.Triangles {
			if !doc.YDown {
				triStrs = append(triStrs, fmt.Sprintf("PackedInt32Array(%d, %d, %d)", t[0], t[2], t[1]))
			} else {
				triStrs = append(triStrs, fmt.Sprintf("PackedInt32Array(%d, %d, %d)", t[0], t[1], t[2]))
			}
		}
		fmt.Fprintf(&out, "polygons = [%s]\n", strings.Join(triStrs, ", "))

		// bones = ["bonePath", PackedFloat32Array(...), ...]
		ps := s.Skin[part.Name]
		nVerts := len(part.Vertices)
		boneWeights := make(map[string][]float64, len(order))
		for _, bn := range order {
			boneWeights[bn] = make([]float64, nVerts)
		}
		attachBone := part.Bone
		if attachBone == "" {
			attachBone = order[0]
		}
		if _, ok := boneWeights[attachBone]; !ok {
			attachBone = order[0]
		}

		for vi := 0; vi < nVerts; vi++ {
			var ws []BoneWeight
			if vi < len(ps.Vertices) {
				ws = ps.Vertices[vi].Weights
			}
			var wSum float64
			for _, bw := range ws {
				if bw.Weight > 0 {
					if _, ok := boneWeights[bw.Bone]; ok {
						wSum += bw.Weight
					}
				}
			}
			if wSum <= 1e-12 {
				boneWeights[attachBone][vi] = 1.0
				continue
			}
			for _, bw := range ws {
				if bw.Weight > 0 {
					if arr, ok := boneWeights[bw.Bone]; ok {
						arr[vi] += bw.Weight / wSum
					}
				}
			}
		}

		boneEntries := make([]string, 0, len(order)*2)
		for _, bn := range order {
			arr := boneWeights[bn]
			fStrs := make([]string, len(arr))
			for vi, w := range arr {
				fStrs[vi] = fmtFloat(w)
			}
			boneEntries = append(boneEntries,
				godotQuote(boneRelPath[bn]),
				fmt.Sprintf("PackedFloat32Array(%s)", strings.Join(fStrs, ", ")),
			)
		}
		fmt.Fprintf(&out, "bones = [%s]\n\n", strings.Join(boneEntries, ", "))
	}

	// AnimationPlayer node.
	if len(s.Clips) > 0 {
		out.WriteString("[node name=\"AnimationPlayer\" type=\"AnimationPlayer\" parent=\".\"]\n")
		out.WriteString("libraries = {\n")
		out.WriteString("&\"\": SubResource(\"anim_lib\")\n")
		out.WriteString("}\n")
	}

	return out.String(), nil
}

// ExportGodot writes a Godot 4 scene bundle into outDir:
//   - <name>.tscn
//   - textures/<part>.png for every part in doc.Parts
func ExportGodot(doc ExportDoc, outDir string) error {
	tscn, err := BuildGodotTSCN(doc)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	base := docBaseName(doc)
	if err := os.WriteFile(filepath.Join(outDir, base+".tscn"), []byte(tscn), 0o644); err != nil {
		return err
	}
	texDir := filepath.Join(outDir, "textures")
	for i, p := range sortedParts(doc.Parts) {
		img := resolvePartImage(p)
		fileName := sanitizeIdentifier(p.Name, fmt.Sprintf("part_%d", i+1)) + ".png"
		if err := writePNGFile(filepath.Join(texDir, fileName), img); err != nil {
			return err
		}
	}
	return nil
}

func writeGodotValueTrack(out *strings.Builder, idx int, path string, interp int, times, trans, vals []string) {
	fmt.Fprintf(out, "tracks/%d/type = \"value\"\n", idx)
	fmt.Fprintf(out, "tracks/%d/imported = false\n", idx)
	fmt.Fprintf(out, "tracks/%d/enabled = true\n", idx)
	fmt.Fprintf(out, "tracks/%d/path = NodePath(%s)\n", idx, godotQuote(path))
	fmt.Fprintf(out, "tracks/%d/interp = %d\n", idx, interp)
	fmt.Fprintf(out, "tracks/%d/loop_wrap = true\n", idx)
	fmt.Fprintf(out, "tracks/%d/keys = {\n", idx)
	fmt.Fprintf(out, "\"times\": PackedFloat32Array(%s),\n", strings.Join(times, ", "))
	fmt.Fprintf(out, "\"transitions\": PackedFloat32Array(%s),\n", strings.Join(trans, ", "))
	out.WriteString("\"update\": 0,\n")
	fmt.Fprintf(out, "\"values\": [%s]\n", strings.Join(vals, ", "))
	out.WriteString("}\n")
}

func godotInterpCode(mode InterpMode) int {
	switch mode {
	case InterpStepped:
		return 0
	case InterpCubic:
		return 2
	default:
		return 1
	}
}

func godotQuote(s string) string {
	return strconv.Quote(s)
}

func fmtFloat(v float64) string {
	v = round6(v)
	if v == 0 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}
