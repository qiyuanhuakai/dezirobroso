package skeleton

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type spineRoot struct {
	Skeleton   spineSkeletonHeader          `json:"skeleton"`
	Bones      []spineBone                  `json:"bones"`
	Slots      []spineSlot                  `json:"slots"`
	IK         []spineIK                    `json:"ik,omitempty"`
	Skins      []spineSkin                  `json:"skins"`
	Animations map[string]spineAnimation    `json:"animations,omitempty"`
}

type spineSkeletonHeader struct {
	Hash   string  `json:"hash"`
	Spine  string  `json:"spine"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
	FPS    float64 `json:"fps,omitempty"`
	Images string  `json:"images"`
	Audio  string  `json:"audio"`
}

type spineBone struct {
	Name      string  `json:"name"`
	Parent    string  `json:"parent,omitempty"`
	Length    float64 `json:"length,omitempty"`
	Transform string  `json:"transform,omitempty"`
	X         float64 `json:"x,omitempty"`
	Y         float64 `json:"y,omitempty"`
	Rotation  float64 `json:"rotation,omitempty"`
	ScaleX    float64 `json:"scaleX,omitempty"`
	ScaleY    float64 `json:"scaleY,omitempty"`
}

type spineSlot struct {
	Name       string `json:"name"`
	Bone       string `json:"bone"`
	Color      string `json:"color,omitempty"`
	Attachment string `json:"attachment,omitempty"`
}

type spineIK struct {
	Name         string   `json:"name"`
	Order        int      `json:"order"`
	Bones        []string `json:"bones"`
	Target       string   `json:"target"`
	BendPositive *bool    `json:"bendPositive,omitempty"`
	Mix          float64  `json:"mix"`
}

type spineSkin struct {
	Name        string                                      `json:"name"`
	Attachments map[string]map[string]spineMeshAttachment   `json:"attachments"`
}

type spineMeshAttachment struct {
	Type      string    `json:"type"`
	UVs       []float64 `json:"uvs"`
	Triangles []int     `json:"triangles"`
	Vertices  []float64 `json:"vertices"`
	Hull      int       `json:"hull"`
	Width     int       `json:"width,omitempty"`
	Height    int       `json:"height,omitempty"`
}

type spineAnimation struct {
	Bones  map[string]spineBoneTimeline                      `json:"bones,omitempty"`
	IK     map[string][]spineIKKeyframe                      `json:"ik,omitempty"`
	Deform map[string]map[string]map[string][]spineDeformKey `json:"deform,omitempty"`
}

type spineBoneTimeline struct {
	Rotate    []spineRotateKey    `json:"rotate,omitempty"`
	Translate []spineTranslateKey `json:"translate,omitempty"`
	Scale     []spineScaleKey     `json:"scale,omitempty"`
}

type spineRotateKey struct {
	Time  float64 `json:"time,omitempty"`
	Value float64 `json:"value,omitempty"`
	Curve any     `json:"curve,omitempty"`
}

type spineTranslateKey struct {
	Time  float64 `json:"time,omitempty"`
	X     float64 `json:"x,omitempty"`
	Y     float64 `json:"y,omitempty"`
	Curve any     `json:"curve,omitempty"`
}

type spineScaleKey struct {
	Time  float64 `json:"time,omitempty"`
	X     float64 `json:"x,omitempty"`
	Y     float64 `json:"y,omitempty"`
	Curve any     `json:"curve,omitempty"`
}

type spineIKKeyframe struct {
	Time         float64 `json:"time,omitempty"`
	Mix          float64 `json:"mix"`
	BendPositive *bool   `json:"bendPositive,omitempty"`
	Curve        any     `json:"curve,omitempty"`
}

type spineDeformKey struct {
	Time     float64   `json:"time,omitempty"`
	Offset   int       `json:"offset,omitempty"`
	Vertices []float64 `json:"vertices"`
}

// BuildSpineJSON compiles doc into valid Spine 4.1 JSON bytes (compatible with
// Spine 4.x and MIT Bone-2D). When doc.YDown is true, coordinates and rotations
// are converted cleanly into Spine's Y-up coordinate space.
func BuildSpineJSON(doc ExportDoc) ([]byte, error) {
	if err := validateExportDoc(doc); err != nil {
		return nil, err
	}
	s := doc.Skeleton
	order, err := s.TopologicalOrder()
	if err != nil {
		return nil, err
	}
	rootBoneName := order[0]

	ySign := 1.0
	if doc.YDown {
		ySign = -1.0
	}

	// Build a Spine-space mirror skeleton so bind-pose inverses for weighted
	// mesh vertices are computed directly in Spine's Y-up coordinate system.
	spineSkel := &Skeleton{
		Name:  s.Name,
		Bones: make([]Bone, 0, len(order)+len(s.IK)),
	}
	boneMap := make(map[string]Bone, len(s.Bones))
	for _, b := range s.Bones {
		boneMap[b.Name] = b
	}

	outBones := make([]spineBone, 0, len(order)+len(s.IK))
	boneIndex := make(map[string]int, len(order)+len(s.IK))

	for _, name := range order {
		b := boneMap[name]
		sb := Bone{
			Name:            b.Name,
			Parent:          b.Parent,
			X:               b.X,
			Y:               b.Y * ySign,
			RotationDeg:     b.RotationDeg * ySign,
			ScaleX:          b.EffectiveScaleX(),
			ScaleY:          b.EffectiveScaleY(),
			Length:          b.Length,
			InheritRotation: b.InheritRotation,
			InheritScale:    b.InheritScale,
		}
		spineSkel.Bones = append(spineSkel.Bones, sb)
		boneIndex[name] = len(outBones)

		jsb := spineBone{
			Name:     sb.Name,
			Parent:   sb.Parent,
			Length:   round6(sb.Length),
			X:        round6(sb.X),
			Y:        round6(sb.Y),
			Rotation: round6(sb.RotationDeg),
		}
		if math.Abs(sb.ScaleX-1) > 1e-6 {
			jsb.ScaleX = round6(sb.ScaleX)
		}
		if math.Abs(sb.ScaleY-1) > 1e-6 {
			jsb.ScaleY = round6(sb.ScaleY)
		}
		inhRot, inhScale := b.InheritsRotation(), b.InheritsScale()
		switch {
		case !inhRot && !inhScale:
			jsb.Transform = "onlyTranslation"
		case !inhRot && inhScale:
			jsb.Transform = "noRotationOrReflection"
		case inhRot && !inhScale:
			jsb.Transform = "noScale"
		}
		outBones = append(outBones, jsb)
	}

	// Synthesize IK target bones for constraints that use inline TargetX/TargetY.
	synthTargetBone := make(map[string]string)
	synthTargetRest := make(map[string][2]float64)
	outIK := make([]spineIK, 0, len(s.IK))
	for idx, ik := range s.IK {
		targetName := ik.Target
		if targetName == "" {
			targetName = uniqueBoneName("ik_target_"+sanitizeIdentifier(ik.Name, "ik"), boneIndex)
			synthTargetBone[ik.Name] = targetName
			tx, ty := ik.TargetX, ik.TargetY*ySign
			// Express inline world target relative to rootBoneName's bind pose.
			rootB := boneMap[rootBoneName]
			localX := tx - rootB.X
			localY := ty - rootB.Y*ySign
			synthTargetRest[ik.Name] = [2]float64{tx, ty}
			sb := Bone{
				Name:   targetName,
				Parent: rootBoneName,
				X:      localX,
				Y:      localY,
				ScaleX: 1,
				ScaleY: 1,
			}
			spineSkel.Bones = append(spineSkel.Bones, sb)
			boneIndex[targetName] = len(outBones)
			outBones = append(outBones, spineBone{
				Name:   targetName,
				Parent: rootBoneName,
				X:      round6(localX),
				Y:      round6(localY),
			})
		}
		bend := ik.BendPositive
		if doc.YDown {
			bend = !bend
		}
		outIK = append(outIK, spineIK{
			Name:         ik.Name,
			Order:        idx,
			Bones:        append([]string(nil), ik.Bones...),
			Target:       targetName,
			BendPositive: Bool(bend),
			Mix:          round6(clamp(ik.Mix, 0, 1)),
		})
	}

	spineBindPose, err := EvalBindPose(spineSkel)
	if err != nil {
		return nil, fmt.Errorf("spine bind pose: %w", err)
	}

	// Build slots & default skin mesh attachments.
	parts := sortedParts(doc.Parts)
	outSlots := make([]spineSlot, 0, len(parts))
	attachments := make(map[string]map[string]spineMeshAttachment, len(parts))
	partWeighted := make(map[string]bool, len(parts))
	partAttachBone := make(map[string]string, len(parts))
	partSlot := make(map[string]string, len(parts))

	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)

	for _, part := range parts {
		slotName := part.EffectiveSlot()
		attachBone := part.Bone
		if attachBone == "" {
			attachBone = rootBoneName
		}
		if _, ok := boneIndex[attachBone]; !ok {
			attachBone = rootBoneName
		}
		partAttachBone[part.Name] = attachBone
		partSlot[part.Name] = slotName

		sl := spineSlot{
			Name:       slotName,
			Bone:       attachBone,
			Attachment: part.Name,
		}
		if part.Color != ([4]float64{}) {
			sl.Color = rgbaHex(part.Color)
		}
		outSlots = append(outSlots, sl)

		nVerts := len(part.Vertices)
		uvs := make([]float64, 0, nVerts*2)
		for i := 0; i < nVerts; i++ {
			if i < len(part.UVs) {
				uvs = append(uvs, round6(part.UVs[i][0]), round6(part.UVs[i][1]))
			} else {
				uvs = append(uvs, 0, 0)
			}
			vx := part.Vertices[i][0]
			vy := part.Vertices[i][1] * ySign
			if vx < minX {
				minX = vx
			}
			if vy < minY {
				minY = vy
			}
			if vx > maxX {
				maxX = vx
			}
			if vy > maxY {
				maxY = vy
			}
		}

		tris := make([]int, 0, len(part.Triangles)*3)
		for _, t := range part.Triangles {
			if doc.YDown {
				// Flipping Y mirrors triangle winding; swap i1/i2 to keep CCW.
				tris = append(tris, t[0], t[2], t[1])
			} else {
				tris = append(tris, t[0], t[1], t[2])
			}
		}

		ps, hasSkin := s.Skin[part.Name]
		weighted := false
		if hasSkin {
			for _, inf := range ps.Vertices {
				if len(inf.Weights) > 0 {
					weighted = true
					break
				}
			}
		}
		partWeighted[part.Name] = weighted

		var verts []float64
		if weighted {
			verts = make([]float64, 0, nVerts*5)
			attachIdx := boneIndex[attachBone]
			attachInv := spineBindPose.BindInv[attachBone]
			for vi := 0; vi < nVerts; vi++ {
				sp := [2]float64{part.Vertices[vi][0], part.Vertices[vi][1] * ySign}
				var ws []BoneWeight
				if vi < len(ps.Vertices) {
					ws = ps.Vertices[vi].Weights
				}
				// Filter valid positive weights and normalize.
				var valid []BoneWeight
				var wSum float64
				for _, bw := range ws {
					if bw.Weight > 0 {
						if _, ok := boneIndex[bw.Bone]; ok {
							valid = append(valid, bw)
							wSum += bw.Weight
						}
					}
				}
				if len(valid) == 0 || wSum <= 1e-12 {
					lp := attachInv.TransformPoint(sp)
					verts = append(verts, 1, float64(attachIdx), round6(lp[0]), round6(lp[1]), 1)
					continue
				}
				verts = append(verts, float64(len(valid)))
				for _, bw := range valid {
					bIdx := boneIndex[bw.Bone]
					lp := spineBindPose.BindInv[bw.Bone].TransformPoint(sp)
					verts = append(verts, float64(bIdx), round6(lp[0]), round6(lp[1]), round6(bw.Weight/wSum))
				}
			}
		} else {
			verts = make([]float64, 0, nVerts*2)
			attachInv := spineBindPose.BindInv[attachBone]
			for vi := 0; vi < nVerts; vi++ {
				sp := [2]float64{part.Vertices[vi][0], part.Vertices[vi][1] * ySign}
				lp := attachInv.TransformPoint(sp)
				verts = append(verts, round6(lp[0]), round6(lp[1]))
			}
		}

		texW, texH := part.EffectiveTexSize()
		if attachments[slotName] == nil {
			attachments[slotName] = make(map[string]spineMeshAttachment)
		}
		attachments[slotName][part.Name] = spineMeshAttachment{
			Type:      "mesh",
			UVs:       uvs,
			Triangles: tris,
			Vertices:  verts,
			Hull:      nVerts,
			Width:     texW,
			Height:    texH,
		}
	}

	// Build animations.
	var outAnims map[string]spineAnimation
	if len(s.Clips) > 0 || len(doc.DeformTracks) > 0 {
		outAnims = make(map[string]spineAnimation)
		for _, clip := range s.Clips {
			anim := spineAnimation{}
			if len(clip.BoneTracks) > 0 {
				anim.Bones = make(map[string]spineBoneTimeline)
				for bn, keys := range clip.BoneTracks {
					sorted := append([]BoneKeyframe(nil), keys...)
					sort.Slice(sorted, func(i, j int) bool { return sorted[i].Time < sorted[j].Time })
					var tl spineBoneTimeline
					hasRot, hasTrans, hasScale := false, false, false
					for _, k := range sorted {
						if math.Abs(k.Transform.RotationDeg) > 1e-9 {
							hasRot = true
						}
						if math.Abs(k.Transform.X) > 1e-9 || math.Abs(k.Transform.Y) > 1e-9 {
							hasTrans = true
						}
						sx := k.Transform.EffectiveScaleX()
						sy := k.Transform.EffectiveScaleY()
						if math.Abs(sx-1) > 1e-9 || math.Abs(sy-1) > 1e-9 {
							hasScale = true
						}
					}
					for _, k := range sorted {
						curve := spineCurveValue(k.Interp, k.Curve)
						if hasRot {
							tl.Rotate = append(tl.Rotate, spineRotateKey{
								Time:  round6(k.Time),
								Value: round6(k.Transform.RotationDeg * ySign),
								Curve: curve,
							})
						}
						if hasTrans {
							tl.Translate = append(tl.Translate, spineTranslateKey{
								Time:  round6(k.Time),
								X:     round6(k.Transform.X),
								Y:     round6(k.Transform.Y * ySign),
								Curve: curve,
							})
						}
						if hasScale {
							tl.Scale = append(tl.Scale, spineScaleKey{
								Time:  round6(k.Time),
								X:     round6(k.Transform.EffectiveScaleX()),
								Y:     round6(k.Transform.EffectiveScaleY()),
								Curve: curve,
							})
						}
					}
					if len(tl.Rotate) > 0 || len(tl.Translate) > 0 || len(tl.Scale) > 0 {
						anim.Bones[bn] = tl
					}
				}
			}

			if len(clip.IKTracks) > 0 {
				anim.IK = make(map[string][]spineIKKeyframe)
				for ikName, keys := range clip.IKTracks {
					sorted := append([]IKKeyframe(nil), keys...)
					sort.Slice(sorted, func(i, j int) bool { return sorted[i].Time < sorted[j].Time })

					// If this IK constraint uses a synthesized target bone, emit
					// translate keys for that target bone.
					targetBone, isSynth := synthTargetBone[ikName]
					restPos := synthTargetRest[ikName]
					var targetTrans []spineTranslateKey
					var ikKeys []spineIKKeyframe

					for _, k := range sorted {
						curve := spineCurveValue(k.Interp, k.Curve)
						if isSynth {
							targetTrans = append(targetTrans, spineTranslateKey{
								Time:  round6(k.Time),
								X:     round6(k.TargetX - restPos[0]),
								Y:     round6(k.TargetY*ySign - restPos[1]),
								Curve: curve,
							})
						}
						if k.Mix != nil || k.BendPositive != nil {
							mix := 1.0
							if k.Mix != nil {
								mix = clamp(*k.Mix, 0, 1)
							}
							var bendPtr *bool
							if k.BendPositive != nil {
								b := *k.BendPositive
								if doc.YDown {
									b = !b
								}
								bendPtr = Bool(b)
							}
							ikKeys = append(ikKeys, spineIKKeyframe{
								Time:         round6(k.Time),
								Mix:          round6(mix),
								BendPositive: bendPtr,
								Curve:        curve,
							})
						}
					}
					if isSynth && len(targetTrans) > 0 {
						if anim.Bones == nil {
							anim.Bones = make(map[string]spineBoneTimeline)
						}
						anim.Bones[targetBone] = spineBoneTimeline{Translate: targetTrans}
					}
					if len(ikKeys) > 0 {
						anim.IK[ikName] = ikKeys
					}
				}
				if len(anim.IK) == 0 {
					anim.IK = nil
				}
			}

			outAnims[clip.Name] = anim
		}

		// Attach optional sampled parametric deform tracks.
		for clipName, partMap := range doc.DeformTracks {
			anim := outAnims[clipName]
			if anim.Deform == nil {
				anim.Deform = map[string]map[string]map[string][]spineDeformKey{
					"default": {},
				}
			}
			for partName, frames := range partMap {
				slotName, ok := partSlot[partName]
				if !ok {
					continue
				}
				attachBone := partAttachBone[partName]
				weighted := partWeighted[partName]
				ps := s.Skin[partName]

				sortedFrames := append([]ExportDeformFrame(nil), frames...)
				sort.Slice(sortedFrames, func(i, j int) bool { return sortedFrames[i].Time < sortedFrames[j].Time })

				dKeys := make([]spineDeformKey, 0, len(sortedFrames))
				for _, fr := range sortedFrames {
					var dv []float64
					if weighted {
						for vi, d := range fr.Deltas {
							sd := [2]float64{d[0], d[1] * ySign}
							var ws []BoneWeight
							if vi < len(ps.Vertices) {
								ws = ps.Vertices[vi].Weights
							}
							wrote := false
							for _, bw := range ws {
								if bw.Weight > 0 {
									if _, ok := boneIndex[bw.Bone]; ok {
										ld := spineBindPose.BindInv[bw.Bone].TransformVector(sd)
										dv = append(dv, round6(ld[0]), round6(ld[1]))
										wrote = true
									}
								}
							}
							if !wrote {
								ld := spineBindPose.BindInv[attachBone].TransformVector(sd)
								dv = append(dv, round6(ld[0]), round6(ld[1]))
							}
						}
					} else {
						attachInv := spineBindPose.BindInv[attachBone]
						dv = make([]float64, 0, len(fr.Deltas)*2)
						for _, d := range fr.Deltas {
							sd := [2]float64{d[0], d[1] * ySign}
							ld := attachInv.TransformVector(sd)
							dv = append(dv, round6(ld[0]), round6(ld[1]))
						}
					}
					dKeys = append(dKeys, spineDeformKey{
						Time:     round6(fr.Time),
						Offset:   0,
						Vertices: dv,
					})
				}
				if anim.Deform["default"][slotName] == nil {
					anim.Deform["default"][slotName] = make(map[string][]spineDeformKey)
				}
				anim.Deform["default"][slotName][partName] = dKeys
			}
			outAnims[clipName] = anim
		}
	}

	// Bounding box calculation.
	var skelX, skelY, skelW, skelH float64
	if !math.IsInf(minX, 1) {
		skelX, skelY = round6(minX), round6(minY)
		skelW, skelH = round6(maxX-minX), round6(maxY-minY)
	} else {
		skelW, skelH = float64(doc.Width), float64(doc.Height)
	}
	fps := doc.FPS
	if fps <= 0 {
		fps = 30
	}

	root := spineRoot{
		Skeleton: spineSkeletonHeader{
			Hash:   "",
			Spine:  "4.1.0",
			X:      skelX,
			Y:      skelY,
			Width:  skelW,
			Height: skelH,
			FPS:    fps,
			Images: "./images/",
			Audio:  "",
		},
		Bones: outBones,
		Slots: outSlots,
		IK:    outIK,
		Skins: []spineSkin{{
			Name:        "default",
			Attachments: attachments,
		}},
		Animations: outAnims,
	}

	// Compute deterministic content hash.
	rawNoHash, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(rawNoHash)
	root.Skeleton.Hash = hex.EncodeToString(sum[:8])

	return json.MarshalIndent(root, "", "  ")
}

// ExportSpine writes a complete Spine 4.x export bundle into outDir:
//   - <name>.json (Spine 4.1 JSON)
//   - <name>.atlas (Spine 4.x texture atlas descriptor)
//   - <name>.png (shelf-packed RGBA texture atlas)
//   - images/<part>.png (individual part PNGs for Spine Editor)
func ExportSpine(doc ExportDoc, outDir string) error {
	jsonBytes, err := BuildSpineJSON(doc)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	base := docBaseName(doc)
	if err := os.WriteFile(filepath.Join(outDir, base+".json"), jsonBytes, 0o644); err != nil {
		return err
	}

	parts := sortedParts(doc.Parts)
	type packedRegion struct {
		name       string
		x, y, w, h int
		img        *image.RGBA
	}
	regions := make([]packedRegion, 0, len(parts))
	const pad = 2
	maxRowW := 1024
	for _, p := range parts {
		img := resolvePartImage(p)
		b := img.Bounds()
		if b.Dx()+2*pad > maxRowW {
			maxRowW = b.Dx() + 2*pad
		}
		regions = append(regions, packedRegion{
			name: p.Name,
			w:    b.Dx(),
			h:    b.Dy(),
			img:  img,
		})
	}

	// Simple deterministic shelf packer.
	curX, curY, rowH := pad, pad, 0
	atlasW, atlasH := 4, 4
	for i := range regions {
		r := &regions[i]
		if curX+r.w+pad > maxRowW && curX > pad {
			curX = pad
			curY += rowH + pad
			rowH = 0
		}
		r.x = curX
		r.y = curY
		curX += r.w + pad
		if r.h > rowH {
			rowH = r.h
		}
		if curX > atlasW {
			atlasW = curX
		}
		if curY+rowH+pad > atlasH {
			atlasH = curY + rowH + pad
		}
	}

	atlasImg := image.NewRGBA(image.Rect(0, 0, atlasW, atlasH))
	imagesDir := filepath.Join(outDir, "images")
	for _, r := range regions {
		dst := image.Rect(r.x, r.y, r.x+r.w, r.y+r.h)
		draw.Draw(atlasImg, dst, r.img, image.Point{}, draw.Src)
		partPNG := filepath.Join(imagesDir, sanitizeIdentifier(r.name, "part")+".png")
		if err := writePNGFile(partPNG, r.img); err != nil {
			return err
		}
	}

	atlasPNGName := base + ".png"
	if err := writePNGFile(filepath.Join(outDir, atlasPNGName), atlasImg); err != nil {
		return err
	}

	var atlasText strings.Builder
	fmt.Fprintf(&atlasText, "%s\n", atlasPNGName)
	fmt.Fprintf(&atlasText, "size: %d,%d\n", atlasW, atlasH)
	atlasText.WriteString("format: RGBA8888\n")
	atlasText.WriteString("filter: Linear,Linear\n")
	atlasText.WriteString("repeat: none\n")
	for _, r := range regions {
		fmt.Fprintf(&atlasText, "%s\n", r.name)
		fmt.Fprintf(&atlasText, "  bounds: %d,%d,%d,%d\n", r.x, r.y, r.w, r.h)
	}
	return os.WriteFile(filepath.Join(outDir, base+".atlas"), []byte(atlasText.String()), 0o644)
}

func spineCurveValue(interp InterpMode, curve *CubicCurve) any {
	switch interp {
	case InterpStepped:
		return "stepped"
	case InterpCubic:
		if curve != nil {
			return []float64{round6(curve.CX1), round6(curve.CY1), round6(curve.CX2), round6(curve.CY2)}
		}
		return []float64{0.25, 0.1, 0.25, 1.0}
	default:
		return nil
	}
}

func uniqueBoneName(base string, existing map[string]int) string {
	if _, ok := existing[base]; !ok {
		return base
	}
	for i := 2; ; i++ {
		cand := fmt.Sprintf("%s_%d", base, i)
		if _, ok := existing[cand]; !ok {
			return cand
		}
	}
}

func rgbaHex(c [4]float64) string {
	toByte := func(v float64) uint8 {
		return uint8(math.Round(clamp(v, 0, 1) * 255))
	}
	return fmt.Sprintf("%02x%02x%02x%02x", toByte(c[0]), toByte(c[1]), toByte(c[2]), toByte(c[3]))
}

func round6(v float64) float64 {
	if math.Abs(v) < 1e-9 {
		return 0
	}
	return math.Round(v*1e6) / 1e6
}
