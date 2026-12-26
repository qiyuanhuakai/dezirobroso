package inochi

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"sort"
)

// ExtractOptions controls how ExtractParts decodes an .inp scene at rest pose.
type ExtractOptions struct {
	// StageZoom divides accumulated world coordinates to remove the outer
	// "Session Stage" capture scale. Zero auto-detects from a root node named
	// "Session Stage" (defaulting to 1.0).
	StageZoom float64
	// IncludeEmpty retains Parts whose decoded PNG has zero non-transparent pixels.
	IncludeEmpty bool
}

// ExtractedPart describes one decoded Part node at rest pose in pre-stage
// raster coordinates, with a straight-alpha tight-cropped PNG image.
type ExtractedPart struct {
	UUID        uint32       `json:"uuid"`
	Name        string       `json:"name"`
	ParentName  string       `json:"parent_name,omitempty"`
	GroupPath   []string     `json:"group_path,omitempty"`
	Enabled     bool         `json:"enabled"`
	BlendMode   string       `json:"blend_mode,omitempty"`
	NodeOpacity float64      `json:"node_opacity"`
	RestOpacity float64      `json:"rest_opacity"`
	NodeZSort   float64      `json:"node_zsort"`
	RestZSort   float64      `json:"rest_zsort"`
	TextureSlot uint32       `json:"texture_slot"`
	Image       *image.NRGBA `json:"-"`
	RawTexSize  [2]int       `json:"raw_tex_size"`
	WorldRect   [4]float64   `json:"world_rect"` // [minX, minY, maxX, maxY] pre-stage
	PivotWorld  [2]float64   `json:"pivot_world"`
	AngleDeg    float64      `json:"angle_deg,omitempty"`
	IsEmpty     bool         `json:"is_empty,omitempty"`
	Warnings    []string     `json:"warnings,omitempty"`
}

// ExtractedScene contains all extracted Parts sorted by descending RestZSort
// (bottom-to-top painter's order matching pilot.Revision.Layers).
type ExtractedScene struct {
	ModelSHA256  string          `json:"model_sha256"`
	Name         string          `json:"name"`
	StageZoom    float64         `json:"stage_zoom"`
	Parts        []ExtractedPart `json:"parts"`
	TotalParts   int             `json:"total_parts"`
	SkippedEmpty int             `json:"skipped_empty"`
}

type extractTransform struct {
	Trans [3]float64 `json:"trans"`
	Rot   [3]float64 `json:"rot"`
	Scale [2]float64 `json:"scale"`
}

type extractMesh struct {
	Verts []float64 `json:"verts"`
	UVs   []float64 `json:"uvs"`
}

type extractNode struct {
	UUID      uint32           `json:"uuid"`
	Name      string           `json:"name"`
	Type      string           `json:"type"`
	Enabled   *bool            `json:"enabled"`
	ZSort     float64          `json:"zsort"`
	Opacity   *float64         `json:"opacity"`
	BlendMode string           `json:"blend_mode"`
	Textures  []uint32         `json:"textures"`
	Transform extractTransform `json:"transform"`
	Mesh      extractMesh      `json:"mesh"`
	Children  []*extractNode   `json:"children"`
}

type extractBinding struct {
	Node      uint32          `json:"node"`
	ParamName string          `json:"param_name"`
	Values    json.RawMessage `json:"values"`
	IsSet     [][]bool        `json:"isSet"`
}

type extractParam struct {
	UUID      uint32           `json:"uuid"`
	Name      string           `json:"name"`
	IsVec2    bool             `json:"is_vec2"`
	Min       [2]float64       `json:"min"`
	Max       [2]float64       `json:"max"`
	Defaults  [2]float64       `json:"defaults"`
	Axes      [2][]float64     `json:"axis_points"`
	MergeMode string           `json:"merge_mode"`
	Bindings  []extractBinding `json:"bindings"`
}

type extractDoc struct {
	Meta struct {
		Name string `json:"name"`
	} `json:"meta"`
	Nodes  *extractNode   `json:"nodes"`
	Params []extractParam `json:"param"`
}

type texEntry struct {
	format byte
	data   []byte
}

func readTextures(data []byte, texSectOffset int) ([]texEntry, error) {
	if texSectOffset+12 > len(data) || string(data[texSectOffset:texSectOffset+8]) != "TEX_SECT" {
		return nil, errors.New("invalid TEX_SECT header")
	}
	n := int(binary.BigEndian.Uint32(data[texSectOffset+8 : texSectOffset+12]))
	if n < 0 || n > 65536 {
		return nil, fmt.Errorf("invalid texture count %d", n)
	}
	entries := make([]texEntry, 0, n)
	pos := texSectOffset + 12
	for i := 0; i < n; i++ {
		if pos+5 > len(data) {
			return nil, fmt.Errorf("truncated texture slot %d", i)
		}
		sz := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		fmtByte := data[pos+4]
		pos += 5
		if sz < 0 || pos+sz > len(data) {
			return nil, fmt.Errorf("truncated texture payload %d", i)
		}
		entries = append(entries, texEntry{format: fmtByte, data: data[pos : pos+sz]})
		pos += sz
	}
	return entries, nil
}

// normalizedAxisPos maps a parameter value onto [0,1] using min/max.
func normalizedAxisPos(val, minV, maxV float64) float64 {
	span := maxV - minV
	if math.Abs(span) <= 1e-12 || math.IsNaN(span) || math.IsInf(span, 0) {
		return 0
	}
	t := (val - minV) / span
	if t < 0 {
		return 0
	}
	if t > 1 {
		return 1
	}
	return t
}

func axisBracket(axis []float64, t float64, count int) (int, int, float64) {
	if count <= 1 {
		return 0, 0, 0
	}
	// If axis points are missing or mismatched, assume uniform grid.
	pts := axis
	if len(pts) != count {
		pts = make([]float64, count)
		for i := range pts {
			pts[i] = float64(i) / float64(count-1)
		}
	}
	if t <= pts[0] {
		return 0, 0, 0
	}
	last := count - 1
	if t >= pts[last] {
		return last, last, 0
	}
	for i := 0; i < last; i++ {
		if t <= pts[i+1] {
			span := pts[i+1] - pts[i]
			if span <= 1e-12 {
				return i, i, 0
			}
			return i, i + 1, (t - pts[i]) / span
		}
	}
	return last, last, 0
}

func evalBindingAtDefault(p extractParam, b extractBinding) (float64, bool) {
	if len(b.Values) == 0 {
		return 0, false
	}
	var vals [][]float64
	if err := json.Unmarshal(b.Values, &vals); err != nil {
		return 0, false
	}
	nx := len(vals)
	if nx == 0 {
		return 0, false
	}
	ny := len(vals[0])
	if ny == 0 {
		return 0, false
	}
	tx := normalizedAxisPos(p.Defaults[0], p.Min[0], p.Max[0])
	ty := 0.0
	if p.IsVec2 {
		ty = normalizedAxisPos(p.Defaults[1], p.Min[1], p.Max[1])
	}
	x0, x1, fx := axisBracket(p.Axes[0], tx, nx)
	y0, y1, fy := axisBracket(p.Axes[1], ty, ny)

	sample := func(xi, yi int) (float64, bool) {
		if xi < 0 || xi >= len(vals) || yi < 0 || yi >= len(vals[xi]) {
			return 0, false
		}
		if xi < len(b.IsSet) && yi < len(b.IsSet[xi]) && !b.IsSet[xi][yi] {
			return 0, false
		}
		v := vals[xi][yi]
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return v, true
	}

	v00, ok00 := sample(x0, y0)
	if x0 == x1 && y0 == y1 {
		return v00, ok00
	}
	v10, ok10 := sample(x1, y0)
	v01, ok01 := sample(x0, y1)
	v11, ok11 := sample(x1, y1)

	if !ok00 && !ok10 && !ok01 && !ok11 {
		return 0, false
	}
	// Fallback to weighted average of set corners if sparse.
	type corner struct {
		val float64
		w   float64
		ok  bool
	}
	corners := []corner{
		{v00, (1 - fx) * (1 - fy), ok00},
		{v10, fx * (1 - fy), ok10},
		{v01, (1 - fx) * fy, ok01},
		{v11, fx * fy, ok11},
	}
	sumW := 0.0
	sumV := 0.0
	for _, c := range corners {
		if c.ok && c.w > 0 {
			sumW += c.w
			sumV += c.val * c.w
		}
	}
	if sumW <= 1e-12 {
		for _, c := range corners {
			if c.ok {
				return c.val, true
			}
		}
		return 0, false
	}
	return sumV / sumW, true
}

// restParamState tracks evaluated opacity and zSort overrides per node UUID.
type restParamState struct {
	opacityAdd    float64
	opacityMul    float64
	hasOpacityMul bool
	opacityForce  float64
	hasOpacityFrc bool

	zSortAdd    float64
	zSortForce  float64
	hasZSortFrc bool
}

func computeRestOverrides(params []extractParam) map[uint32]*restParamState {
	states := make(map[uint32]*restParamState)
	get := func(id uint32) *restParamState {
		st, ok := states[id]
		if !ok {
			st = &restParamState{opacityMul: 1.0}
			states[id] = st
		}
		return st
	}
	for _, p := range params {
		mode := p.MergeMode
		for _, b := range p.Bindings {
			if b.ParamName != "opacity" && b.ParamName != "zSort" {
				continue
			}
			val, ok := evalBindingAtDefault(p, b)
			if !ok {
				continue
			}
			st := get(b.Node)
			switch b.ParamName {
			case "opacity":
				switch mode {
				case "Multiplicative":
					st.opacityMul *= val
					st.hasOpacityMul = true
				case "Forced":
					st.opacityForce = val
					st.hasOpacityFrc = true
				case "Weighted":
					// Treat as multiplicative blend toward val when weight is unspecified.
					st.opacityMul *= val
					st.hasOpacityMul = true
				default:
					// Additive (Inochi2D default for opacity when merge_mode omitted).
					// Note: Inochi2D stores opacity binding offsets relative to node opacity
					// only if Additive; for Dezirobroso rigs, Multiplicative is explicit.
					st.opacityAdd += val
				}
			case "zSort":
				switch mode {
				case "Forced":
					st.zSortForce = val
					st.hasZSortFrc = true
				default:
					st.zSortAdd += val
				}
			}
		}
	}
	return states
}

func applyRestOverrides(nodeOpacity, nodeZSort float64, st *restParamState) (float64, float64) {
	op := nodeOpacity
	zs := nodeZSort
	if st != nil {
		if st.hasOpacityFrc {
			op = st.opacityForce
		} else {
			if st.hasOpacityMul {
				op *= st.opacityMul
			}
			op += st.opacityAdd
		}
		if st.hasZSortFrc {
			zs = st.zSortForce
		} else {
			zs += st.zSortAdd
		}
	}
	if op < 0 {
		op = 0
	}
	if op > 1 {
		op = 1
	}
	return op, zs
}

func unpremultiplyToNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	// Inochi2D stores premultiplied RGBA directly inside standard PNG chunks.
	// Go's png.Decode treats PNG RGBA bytes as straight NRGBA, so we MUST NOT
	// convert via draw.Draw into image.RGBA (which would premultiply a second time).
	var raw *image.NRGBA
	if n, ok := src.(*image.NRGBA); ok {
		raw = n
	} else {
		raw = image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(raw, raw.Bounds(), src, b.Min, draw.Src)
	}
	for y := 0; y < h; y++ {
		sOff := (y + raw.Rect.Min.Y - raw.Rect.Min.Y) * raw.Stride
		dOff := y * dst.Stride
		for x := 0; x < w; x++ {
			pr := raw.Pix[sOff+x*4]
			pg := raw.Pix[sOff+x*4+1]
			pb := raw.Pix[sOff+x*4+2]
			a := raw.Pix[sOff+x*4+3]
			if a == 0 {
				continue
			}
			if a == 255 {
				dst.Pix[dOff+x*4] = pr
				dst.Pix[dOff+x*4+1] = pg
				dst.Pix[dOff+x*4+2] = pb
				dst.Pix[dOff+x*4+3] = 255
				continue
			}
			ia := int(a)
			half := ia / 2
			ur := (int(pr)*255 + half) / ia
			ug := (int(pg)*255 + half) / ia
			ub := (int(pb)*255 + half) / ia
			if ur > 255 {
				ur = 255
			}
			if ug > 255 {
				ug = 255
			}
			if ub > 255 {
				ub = 255
			}
			dst.Pix[dOff+x*4] = uint8(ur)
			dst.Pix[dOff+x*4+1] = uint8(ug)
			dst.Pix[dOff+x*4+2] = uint8(ub)
			dst.Pix[dOff+x*4+3] = a
		}
	}
	return dst
}

func alphaBoundsNRGBA(img *image.NRGBA) image.Rectangle {
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X-1, b.Min.Y-1
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := (y - b.Min.Y) * img.Stride
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.Pix[row+(x-b.Min.X)*4+3] > 0 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if maxX < minX || maxY < minY {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}

func cropAndFlipNRGBA(src *image.NRGBA, crop image.Rectangle, flipX, flipY bool) *image.NRGBA {
	w, h := crop.Dx(), crop.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := crop.Min.Y + y
		dy := y
		if flipY {
			dy = h - 1 - y
		}
		for x := 0; x < w; x++ {
			sx := crop.Min.X + x
			dx := x
			if flipX {
				dx = w - 1 - x
			}
			si := (sy-src.Rect.Min.Y)*src.Stride + (sx-src.Rect.Min.X)*4
			di := dy*dst.Stride + dx*4
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

type affine2D struct {
	// x' = a*x + c*y + tx
	// y' = b*x + d*y + ty
	a, b, c, d, tx, ty float64
}

func identityAffine() affine2D {
	return affine2D{a: 1, d: 1}
}

func localAffine(t extractTransform) affine2D {
	sx, sy := t.Scale[0], t.Scale[1]
	if sx == 0 && sy == 0 {
		sx, sy = 1, 1
	}
	sin, cos := math.Sincos(t.Rot[2])
	return affine2D{
		a:  cos * sx,
		b:  sin * sx,
		c:  -sin * sy,
		d:  cos * sy,
		tx: t.Trans[0],
		ty: t.Trans[1],
	}
}

func mulAffine(parent, child affine2D) affine2D {
	return affine2D{
		a:  parent.a*child.a + parent.c*child.b,
		b:  parent.b*child.a + parent.d*child.b,
		c:  parent.a*child.c + parent.c*child.d,
		d:  parent.b*child.c + parent.d*child.d,
		tx: parent.a*child.tx + parent.c*child.ty + parent.tx,
		ty: parent.b*child.tx + parent.d*child.ty + parent.ty,
	}
}

func (xf affine2D) apply(x, y float64) (float64, float64) {
	return xf.a*x + xf.c*y + xf.tx, xf.b*x + xf.d*y + xf.ty
}

// ExtractParts parses the .inp JSON tree, evaluates rest-pose opacity/zSort
// parameter bindings at defaults, unpremultiplies each Part's PNG texture, and
// returns pre-stage world bounds sorted bottom-to-top (descending RestZSort).
func (m *Model) ExtractParts(opts ExtractOptions) (*ExtractedScene, error) {
	if m == nil {
		return nil, errors.New("nil Inochi2D model")
	}
	end, err := sections(m.data)
	if err != nil {
		return nil, err
	}
	var doc extractDoc
	if err := json.Unmarshal(m.data[12:end], &doc); err != nil {
		return nil, fmt.Errorf("parse INP scene JSON: %w", err)
	}
	if doc.Nodes == nil {
		return nil, errors.New("INP scene missing root node")
	}
	textures, err := readTextures(m.data, end)
	if err != nil {
		return nil, err
	}
	restStates := computeRestOverrides(doc.Params)

	stageZoom := opts.StageZoom
	if stageZoom <= 0 {
		stageZoom = 1.0
		if doc.Nodes.Name == "Session Stage" {
			sx := doc.Nodes.Transform.Scale[0]
			if sx > 0 && !math.IsNaN(sx) && !math.IsInf(sx, 0) {
				stageZoom = sx
			}
		}
	}

	scene := &ExtractedScene{
		ModelSHA256: m.Hash,
		Name:        doc.Meta.Name,
		StageZoom:   stageZoom,
	}

	type rawExtracted struct {
		part  ExtractedPart
		order int
	}
	var collected []rawExtracted
	order := 0

	var walk func(n *extractNode, parentName string, groupPath []string, parentXf affine2D, parentEnabled bool, parentZ float64, isRootStage bool)
	walk = func(n *extractNode, parentName string, groupPath []string, parentXf affine2D, parentEnabled bool, parentZ float64, isRootStage bool) {
		if n == nil {
			return
		}
		nodeEnabled := true
		if n.Enabled != nil {
			nodeEnabled = *n.Enabled
		}
		effEnabled := parentEnabled && nodeEnabled

		nodeOp := 1.0
		if n.Opacity != nil {
			nodeOp = *n.Opacity
		}
		restOp, nodeRestZ := applyRestOverrides(nodeOp, n.ZSort, restStates[n.UUID])
		effZ := parentZ + nodeRestZ

		localXf := localAffine(n.Transform)
		if isRootStage {
			// Remove Session Stage uniform capture zoom so downstream coordinates
			// live in pre-stage raster space.
			localXf = affine2D{
				a:  localXf.a / stageZoom,
				b:  localXf.b / stageZoom,
				c:  localXf.c / stageZoom,
				d:  localXf.d / stageZoom,
				tx: localXf.tx / stageZoom,
				ty: localXf.ty / stageZoom,
			}
		}
		worldXf := mulAffine(parentXf, localXf)

		nextGroupPath := groupPath
		if !isRootStage && n.Type != "Part" && n.Name != "" && n.Name != "Root" {
			nextGroupPath = append(append([]string(nil), groupPath...), n.Name)
		}

		if n.Type == "Part" {
			scene.TotalParts++
			part := ExtractedPart{
				UUID:        n.UUID,
				Name:        n.Name,
				ParentName:  parentName,
				GroupPath:   append([]string(nil), groupPath...),
				Enabled:     effEnabled,
				BlendMode:   n.BlendMode,
				NodeOpacity: nodeOp,
				RestOpacity: restOp,
				NodeZSort:   n.ZSort,
				RestZSort:   effZ,
				TextureSlot: ^uint32(0),
			}
			if len(n.Textures) == 0 || n.Textures[0] == ^uint32(0) || int(n.Textures[0]) >= len(textures) {
				part.IsEmpty = true
				part.Warnings = append(part.Warnings, "missing or unset albedo texture slot")
				scene.SkippedEmpty++
				if opts.IncludeEmpty {
					collected = append(collected, rawExtracted{part: part, order: order})
					order++
				}
			} else {
				slot := n.Textures[0]
				part.TextureSlot = slot
				entry := textures[slot]
				img, decErr := png.Decode(bytes.NewReader(entry.data))
				if decErr != nil {
					part.IsEmpty = true
					part.Warnings = append(part.Warnings, fmt.Sprintf("texture decode error: %v", decErr))
					scene.SkippedEmpty++
					if opts.IncludeEmpty {
						collected = append(collected, rawExtracted{part: part, order: order})
						order++
					}
				} else {
					straight := unpremultiplyToNRGBA(img)
					rawW, rawH := straight.Rect.Dx(), straight.Rect.Dy()
					part.RawTexSize = [2]int{rawW, rawH}
					ab := alphaBoundsNRGBA(straight)
					if ab.Empty() {
						part.IsEmpty = true
						scene.SkippedEmpty++
						if opts.IncludeEmpty {
							part.Image = straight
							px, py := worldXf.apply(0, 0)
							part.PivotWorld = [2]float64{px, py}
							collected = append(collected, rawExtracted{part: part, order: order})
							order++
						}
					} else {
						// Determine mesh local bounds and UV range.
						vs := n.Mesh.Verts
						uvs := n.Mesh.UVs
						minLX, minLY := -float64(rawW)/2, -float64(rawH)/2
						maxLX, maxLY := float64(rawW)/2, float64(rawH)/2
						if len(vs) >= 4 {
							minLX, maxLX = vs[0], vs[0]
							minLY, maxLY = vs[1], vs[1]
							for i := 2; i+1 < len(vs); i += 2 {
								if vs[i] < minLX {
									minLX = vs[i]
								}
								if vs[i] > maxLX {
									maxLX = vs[i]
								}
								if vs[i+1] < minLY {
									minLY = vs[i+1]
								}
								if vs[i+1] > maxLY {
									maxLY = vs[i+1]
								}
							}
						}
						// Adjust local bounds proportionally for tight alpha crop when UVs span [0..1].
						if rawW > 0 && rawH > 0 {
							uMin, uMax, vMin, vMax := 0.0, 1.0, 0.0, 1.0
							if len(uvs) >= 4 {
								uMin, uMax = uvs[0], uvs[0]
								vMin, vMax = uvs[1], uvs[1]
								for i := 2; i+1 < len(uvs); i += 2 {
									if uvs[i] < uMin {
										uMin = uvs[i]
									}
									if uvs[i] > uMax {
										uMax = uvs[i]
									}
									if uvs[i+1] < vMin {
										vMin = uvs[i+1]
									}
									if uvs[i+1] > vMax {
										vMax = uvs[i+1]
									}
								}
							}
							du := uMax - uMin
							dv := vMax - vMin
							if du > 1e-6 && dv > 1e-6 && uMin >= -0.01 && uMax <= 1.01 && vMin >= -0.01 && vMax <= 1.01 {
								lw := maxLX - minLX
								lh := maxLY - minLY
								cMinU := float64(ab.Min.X) / float64(rawW)
								cMaxU := float64(ab.Max.X) / float64(rawW)
								cMinV := float64(ab.Min.Y) / float64(rawH)
								cMaxV := float64(ab.Max.Y) / float64(rawH)
								newMinX := minLX + ((cMinU-uMin)/du)*lw
								newMaxX := minLX + ((cMaxU-uMin)/du)*lw
								newMinY := minLY + ((cMinV-vMin)/dv)*lh
								newMaxY := minLY + ((cMaxV-vMin)/dv)*lh
								minLX, maxLX, minLY, maxLY = newMinX, newMaxX, newMinY, newMaxY
							}
						}

						corners := [4][2]float64{
							{minLX, minLY},
							{maxLX, minLY},
							{minLX, maxLY},
							{maxLX, maxLY},
						}
						wMinX, wMinY := math.Inf(1), math.Inf(1)
						wMaxX, wMaxY := math.Inf(-1), math.Inf(-1)
						for _, c := range corners {
							wx, wy := worldXf.apply(c[0], c[1])
							if wx < wMinX {
								wMinX = wx
							}
							if wx > wMaxX {
								wMaxX = wx
							}
							if wy < wMinY {
								wMinY = wy
							}
							if wy > wMaxY {
								wMaxY = wy
							}
						}
						// Detect flipped axes and accumulated rotation angle.
						// Measure transformed basis vectors (1,0) and (0,1).
						scaleXNorm := math.Hypot(worldXf.a, worldXf.b)
						scaleYNorm := math.Hypot(worldXf.c, worldXf.d)
						det := worldXf.a*worldXf.d - worldXf.b*worldXf.c
						angleRad := math.Atan2(worldXf.b, worldXf.a)
						flipX, flipY := false, false
						if det < 0 {
							// Standard mirrored X node (scale_x < 0): flip horizontally and remove π shift.
							flipX = true
							angleRad = math.Atan2(-worldXf.b, -worldXf.a)
						} else if scaleXNorm > 1e-9 && scaleYNorm > 1e-9 && worldXf.a < 0 && worldXf.d < 0 && math.Abs(worldXf.b) < 1e-6 && math.Abs(worldXf.c) < 1e-6 {
							flipX, flipY = true, true
							angleRad = 0
						}
						// When an axis is rotated significantly, keep the uncropped local bounds
						// around center to avoid bounding-box shear mismatches when placing as a
						// rotated RasterImageSpec.
						angleDeg := angleRad * 180.0 / math.Pi
						if math.Abs(angleDeg) < 0.05 {
							angleDeg = 0
						}
						if angleDeg != 0 {
							cx, cy := worldXf.apply((minLX+maxLX)/2, (minLY+maxLY)/2)
							hw := math.Abs(maxLX-minLX) * scaleXNorm / 2
							hh := math.Abs(maxLY-minLY) * scaleYNorm / 2
							wMinX, wMaxX = cx-hw, cx+hw
							wMinY, wMaxY = cy-hh, cy+hh
						}

						part.Image = cropAndFlipNRGBA(straight, ab, flipX, flipY)
						part.WorldRect = [4]float64{wMinX, wMinY, wMaxX, wMaxY}
						px, py := worldXf.apply(0, 0)
						part.PivotWorld = [2]float64{px, py}
						part.AngleDeg = angleDeg
						collected = append(collected, rawExtracted{part: part, order: order})
						order++
					}
				}
			}
		}

		for _, child := range n.Children {
			walk(child, n.Name, nextGroupPath, worldXf, effEnabled, effZ, false)
		}
	}

	isStageRoot := doc.Nodes.Name == "Session Stage" && opts.StageZoom <= 0
	walk(doc.Nodes, "", nil, identityAffine(), true, 0.0, isStageRoot)

	// Sort bottom-to-top: higher zSort draws further back in Inochi2D.
	sort.SliceStable(collected, func(i, j int) bool {
		if collected[i].part.RestZSort != collected[j].part.RestZSort {
			return collected[i].part.RestZSort > collected[j].part.RestZSort
		}
		return collected[i].order < collected[j].order
	})

	scene.Parts = make([]ExtractedPart, len(collected))
	for i, c := range collected {
		scene.Parts[i] = c.part
	}
	return scene, nil
}

// AutoDetectRasterScale infers the export raster scale (1..4) by comparing
// pre-stage world extents against canvasW x canvasH.
func AutoDetectRasterScale(scene *ExtractedScene, canvasW, canvasH int) int {
	if scene == nil || canvasW <= 0 || canvasH <= 0 || len(scene.Parts) == 0 {
		return 1
	}
	measure := func(onlyVisible bool) (float64, float64, bool) {
		found := false
		maxAbsX, maxAbsY := 0.0, 0.0
		for _, p := range scene.Parts {
			if p.IsEmpty {
				continue
			}
			if onlyVisible && (!p.Enabled || p.RestOpacity <= 0.01) {
				continue
			}
			found = true
			for _, x := range []float64{p.WorldRect[0], p.WorldRect[2]} {
				if ax := math.Abs(x); ax > maxAbsX {
					maxAbsX = ax
				}
			}
			for _, y := range []float64{p.WorldRect[1], p.WorldRect[3]} {
				if ay := math.Abs(y); ay > maxAbsY {
					maxAbsY = ay
				}
			}
		}
		return maxAbsX, maxAbsY, found
	}

	maxAbsX, maxAbsY, ok := measure(true)
	if !ok {
		maxAbsX, maxAbsY, ok = measure(false)
	}
	if !ok {
		return 1
	}
	rx := maxAbsX / (float64(canvasW) / 2.0)
	ry := maxAbsY / (float64(canvasH) / 2.0)
	ratio := rx
	if ry > ratio {
		ratio = ry
	}
	if ratio <= 1.15 {
		return 1
	}
	sc := int(math.Round(ratio))
	if sc < 1 {
		sc = 1
	}
	if sc > 4 {
		sc = 4
	}
	return sc
}
