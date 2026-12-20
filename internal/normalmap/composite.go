package normalmap

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
)

// CompositeMode controls how multi-layer character normals are synthesized.
type CompositeMode string

const (
	// CompositeModeUnified ("composite") fuses the unified outer character
	// silhouette SDF with seam-attenuated local depth relief so internal seams
	// between connected parts never pinch into dark balloon sausages.
	CompositeModeUnified CompositeMode = "composite"
	// CompositeModePerLayer ("per_layer") generates each layer's normal map in
	// isolation (legacy behavior).
	CompositeModePerLayer CompositeMode = "per_layer"
)

// FaceMode selects how facial layers (face, eyes, irises, blush, mouth, brows)
// are shaded to avoid spherical egg-head normal distortion on anime faces.
type FaceMode string

const (
	// FaceModeFlat ("flat") uses a Genshin/NPR frontal interior (0, 0, 1) with
	// only a subtle outer cheek/jaw rim bevel and strong feature protection.
	FaceModeFlat FaceMode = "flat"
	// FaceModeSDFShadow ("sdf_shadow") uses a soft symmetric horizontal face
	// plane (zero vertical forehead/chin curvature) with warm anime shadow and
	// full protection on eyes/irises/blush/mouth.
	FaceModeSDFShadow FaceMode = "sdf_shadow"
	// FaceModeRimOnly ("rim_only") leaves painted face & eye albedo untouched
	// and applies only directional rim light along the light-facing outer cheek/jaw.
	FaceModeRimOnly FaceMode = "rim_only"
	// FaceModeDome ("dome") explicitly opts into legacy spherical dome normals
	// on face layers.
	FaceModeDome FaceMode = "dome"
)

// LayerInput describes one back-to-front visible character layer for composite
// normal fusion and relighting.
type LayerInput struct {
	Name       string       // unique layer or part identifier
	Role       string       // canonical semantic role (e.g. "face", "eye_L", "iris_L", "mouth", "blush", "hair_front", "arm_L", "torso", or "")
	Image      *image.NRGBA // rasterized RGBA layer on the shared canvas
	NormalOpts *Options     // optional per-layer override for normal generation
}

// CompositeOptions configures unified silhouette normal fusion and face NPR
// protection in GenerateComposite and RelightComposite.
type CompositeOptions struct {
	Mode                CompositeMode // "" defaults to CompositeModeUnified ("composite")
	SilhouetteWeight    float64       // <= 0 defaults to 0.72; blend weight of unified outer silhouette normal
	LocalReliefStrength float64       // 0 defaults to 0.35 (< 0 disables local relief); seam-attenuated local relief
	FaceMode            FaceMode      // "" defaults to FaceModeFlat ("flat")
	BaseOptions         Options       // base normal options (default in composite mode: pillow, strength 0.55, blur 2)
}

// DefaultCompositeOptions returns the recommended anime-safe composite normal
// fusion settings (unified silhouette + gentle seam-attenuated pillow relief +
// flat NPR face protection).
func DefaultCompositeOptions() CompositeOptions {
	return CompositeOptions{
		Mode:                CompositeModeUnified,
		SilhouetteWeight:    0.72,
		LocalReliefStrength: 0.35,
		FaceMode:            FaceModeFlat,
		BaseOptions: Options{
			Profile:    ProfilePillow,
			Strength:   0.55,
			BlurPasses: 2,
		},
	}
}

// CompositeResult holds the unified character normal map, alpha-composited
// albedo, per-pixel face/feature protection mask, and seam-aware per-layer
// normal maps suitable for Inochi2D .inp BumpPNG export.
type CompositeResult struct {
	Normal          *image.NRGBA
	Albedo          *image.NRGBA
	Protection      []float32
	PerLayerNormals map[string]*image.NRGBA
}

const (
	defaultSilhouetteWeight    = 0.72
	defaultLocalReliefStrength = 0.35
	defaultCompositeStrength   = 0.55
	defaultCompositeBlurPasses = 2
	defaultFaceRimStrength     = 0.85
)

type semanticRoleClass int

const (
	roleClassBody semanticRoleClass = iota
	roleClassFaceBase
	roleClassFaceFeature
)

// GenerateComposite fuses multiple back-to-front character layers into a
// unified seam-free tangent-space normal map, alpha-composited albedo,
// face/eye/blush/mouth protection mask, and seam-aware per-layer normal maps.
func GenerateComposite(layers []LayerInput, opts CompositeOptions) (*CompositeResult, error) {
	if len(layers) == 0 {
		return nil, errors.New("normalmap: composite requires at least one layer")
	}

	mode := opts.Mode
	if mode == "" {
		mode = CompositeModeUnified
	}
	switch mode {
	case CompositeModeUnified, CompositeModePerLayer:
	default:
		return nil, fmt.Errorf("normalmap: unknown composite mode %q", mode)
	}

	faceMode := opts.FaceMode
	if faceMode == "" {
		faceMode = FaceModeFlat
	}
	switch faceMode {
	case FaceModeFlat, FaceModeSDFShadow, FaceModeRimOnly, FaceModeDome:
	default:
		return nil, fmt.Errorf("normalmap: unknown face mode %q", faceMode)
	}

	silWeight := opts.SilhouetteWeight
	if silWeight <= 0 {
		silWeight = defaultSilhouetteWeight
	}
	silWeight = clampFloat64(silWeight, 0, 1)

	localRelief := opts.LocalReliefStrength
	if localRelief == 0 {
		localRelief = defaultLocalReliefStrength
	} else if localRelief < 0 {
		localRelief = 0
	}
	localRelief = clampFloat64(localRelief, 0, 1)

	// Validate canvas dimensions across all non-empty layers.
	w, h := 0, 0
	for i, l := range layers {
		if l.Image == nil || l.Image.Bounds().Empty() {
			continue
		}
		b := l.Image.Bounds()
		if w == 0 && h == 0 {
			w, h = b.Dx(), b.Dy()
		} else if b.Dx() != w || b.Dy() != h {
			return nil, fmt.Errorf("normalmap: layer %d (%q) dimensions (%dx%d) mismatch canvas (%dx%d)",
				i, l.Name, b.Dx(), b.Dy(), w, h)
		}
	}
	if w == 0 || h == 0 {
		return nil, errors.New("normalmap: all composite layers are nil or empty")
	}

	baseOpts := opts.BaseOptions
	if mode == CompositeModeUnified {
		if baseOpts.Profile == "" {
			baseOpts.Profile = ProfilePillow
		}
		if baseOpts.Strength <= 0 {
			baseOpts.Strength = defaultCompositeStrength
		}
		if baseOpts.BlurPasses == 0 {
			baseOpts.BlurPasses = defaultCompositeBlurPasses
		} else if baseOpts.BlurPasses < 0 {
			baseOpts.BlurPasses = 0
		}
	}
	threshold := baseOpts.AlphaThreshold
	if threshold == 0 {
		threshold = defaultAlphaThresh
	}
	rimWidth := baseOpts.RimWidthPx
	if rimWidth <= 0 {
		rimWidth = defaultRimWidthPx
	}

	n := w * h
	albedo := image.NewNRGBA(image.Rect(0, 0, w, h))
	for _, l := range layers {
		if l.Image == nil || l.Image.Bounds().Empty() {
			continue
		}
		compositeSrcOverNRGBA(albedo, l.Image)
	}

	// Extract unified character silhouette alpha and SDF.
	unionAlpha := make([]uint8, n)
	hasUnionOpaque := false
	for y := 0; y < h; y++ {
		rowOff := albedo.PixOffset(0, y)
		for x := 0; x < w; x++ {
			a := albedo.Pix[rowOff+x*4+3]
			unionAlpha[y*w+x] = a
			if a >= threshold {
				hasUnionOpaque = true
			}
		}
	}

	var unionSDF []float32
	var unionNormal *image.NRGBA
	if mode == CompositeModeUnified && hasUnionOpaque {
		unionSDF = ComputeSignedDistance(unionAlpha, w, h, threshold)
		uRes, err := Generate(albedo, baseOpts)
		if err != nil {
			return nil, fmt.Errorf("normalmap: unified silhouette normal: %w", err)
		}
		unionNormal = uRes.Normal
	}

	// Accumulators for unified normal compositing (straight alpha src-over on normal vectors).
	accNX := make([]float64, n)
	accNY := make([]float64, n)
	accNZ := make([]float64, n)
	accA := make([]float64, n)
	for i := 0; i < n; i++ {
		accNZ[i] = 1.0
	}

	protection := make([]float32, n)
	perLayerNormals := make(map[string]*image.NRGBA, len(layers))

	for i, l := range layers {
		key := l.Name
		if key == "" {
			key = fmt.Sprintf("layer_%d", i)
		}
		if l.Image == nil || l.Image.Bounds().Empty() {
			perLayerNormals[key] = newNeutralNormalImage(w, h)
			continue
		}

		layerOpts := baseOpts
		if l.NormalOpts != nil {
			layerOpts = *l.NormalOpts
		}

		var layerNorm *image.NRGBA
		var layerProt []float32

		if mode == CompositeModePerLayer {
			res, err := Generate(l.Image, layerOpts)
			if err != nil {
				return nil, fmt.Errorf("normalmap: layer %q: %w", key, err)
			}
			layerNorm = res.Normal
		} else {
			roleClass := classifySemanticRole(l.Role)
			var err error
			layerNorm, layerProt, err = generateUnifiedLayerNormal(
				l, roleClass, faceMode, baseOpts, layerOpts,
				unionSDF, unionNormal, threshold, rimWidth, silWeight, localRelief, w, h,
			)
			if err != nil {
				return nil, fmt.Errorf("normalmap: layer %q: %w", key, err)
			}
		}

		perLayerNormals[key] = layerNorm

		// Composite layer normal and protection mask back-to-front.
		lb := l.Image.Bounds()
		for y := 0; y < h; y++ {
			lRow := l.Image.PixOffset(lb.Min.X, lb.Min.Y+y)
			nRow := layerNorm.PixOffset(0, y)
			pRow := y * w
			for x := 0; x < w; x++ {
				sa := float64(l.Image.Pix[lRow+x*4+3]) / 255.0
				if sa <= 0 {
					continue
				}
				idx := pRow + x
				nOff := nRow + x*4
				nx, ny, nz := decodeNormalBytes(
					layerNorm.Pix[nOff+0],
					layerNorm.Pix[nOff+1],
					layerNorm.Pix[nOff+2],
				)

				da := accA[idx]
				outA := sa + da*(1.0-sa)
				if outA > 1e-9 {
					wSrc := sa
					wDst := da * (1.0 - sa)
					bx := (nx*wSrc + accNX[idx]*wDst) / outA
					by := (ny*wSrc + accNY[idx]*wDst) / outA
					bz := (nz*wSrc + accNZ[idx]*wDst) / outA
					bLen := math.Sqrt(bx*bx + by*by + bz*bz)
					if bLen > 1e-12 {
						accNX[idx] = bx / bLen
						accNY[idx] = by / bLen
						accNZ[idx] = bz / bLen
					} else {
						accNX[idx], accNY[idx], accNZ[idx] = 0, 0, 1
					}
					accA[idx] = outA
				}

				if mode == CompositeModeUnified {
					lp := 0.0
					if len(layerProt) > 0 {
						lp = float64(layerProt[idx])
					}
					protection[idx] = float32(float64(protection[idx])*(1.0-sa) + lp*sa)
				}
			}
		}
	}

	unifiedNormal := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		pRow := y * w
		for x := 0; x < w; x++ {
			idx := pRow + x
			a := unionAlpha[idx]
			if a < threshold {
				unifiedNormal.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: a})
				continue
			}
			unifiedNormal.SetNRGBA(x, y, color.NRGBA{
				R: encodeNormalByte(accNX[idx]),
				G: encodeNormalByte(accNY[idx]),
				B: encodeNormalByte(accNZ[idx]),
				A: a,
			})
		}
	}

	return &CompositeResult{
		Normal:          unifiedNormal,
		Albedo:          albedo,
		Protection:      protection,
		PerLayerNormals: perLayerNormals,
	}, nil
}

// RelightComposite generates unified composite normals (with face/feature
// protection) and relights the composited character albedo deterministically
// using lightCfg.
func RelightComposite(layers []LayerInput, compOpts CompositeOptions, lightCfg LightConfig) (*image.NRGBA, *CompositeResult, error) {
	comp, err := GenerateComposite(layers, compOpts)
	if err != nil {
		return nil, nil, err
	}
	lit, err := RelightWithProtection(comp.Albedo, comp.Normal, comp.Protection, lightCfg)
	if err != nil {
		return nil, comp, err
	}
	return lit, comp, nil
}

func generateUnifiedLayerNormal(
	l LayerInput,
	roleClass semanticRoleClass,
	faceMode FaceMode,
	baseOpts Options,
	layerOpts Options,
	unionSDF []float32,
	unionNormal *image.NRGBA,
	threshold uint8,
	rimWidth float64,
	silWeight, localRelief float64,
	w, h int,
) (*image.NRGBA, []float32, error) {
	n := w * h
	layerAlpha := extractAlphaPlane(l.Image, w, h)

	// 1. Face feature layers (eyes, irises, blush, mouth, brows, nose):
	//    keep pure frontal (0, 0, 1) and full protection unless FaceModeDome or explicit override.
	if roleClass == roleClassFaceFeature {
		if l.NormalOpts != nil {
			res, err := Generate(l.Image, *l.NormalOpts)
			if err != nil {
				return nil, nil, err
			}
			prot := makeMaskFromAlpha(layerAlpha, threshold, 1.0)
			return res.Normal, prot, nil
		}
		if faceMode == FaceModeDome {
			domeOpts := baseOpts
			domeOpts.Profile = ProfileDome
			res, err := Generate(l.Image, domeOpts)
			if err != nil {
				return nil, nil, err
			}
			return res.Normal, nil, nil
		}
		flatNorm := newFrontalNormalWithAlpha(layerAlpha, w, h)
		prot := makeMaskFromAlpha(layerAlpha, threshold, 1.0)
		return flatNorm, prot, nil
	}

	// 2. Face base layer (face / head): apply FaceMode-selected NPR profile and protection.
	if roleClass == roleClassFaceBase {
		if l.NormalOpts != nil {
			res, err := Generate(l.Image, *l.NormalOpts)
			if err != nil {
				return nil, nil, err
			}
			return res.Normal, buildFaceProtection(layerAlpha, w, h, threshold, rimWidth, faceMode), nil
		}

		fOpts := baseOpts
		fOpts.RimWidthPx = rimWidth
		switch faceMode {
		case FaceModeFlat, FaceModeRimOnly:
			fOpts.Profile = ProfileFlat
			fOpts.Strength = defaultFaceRimStrength
			fOpts.BlurPasses = 1
		case FaceModeSDFShadow:
			fOpts.Profile = ProfileFaceSDF
			fOpts.Strength = defaultFaceRimStrength
			fOpts.BlurPasses = 1
		case FaceModeDome:
			fOpts.Profile = ProfileDome
		}
		res, err := Generate(l.Image, fOpts)
		if err != nil {
			return nil, nil, err
		}
		return res.Normal, buildFaceProtection(layerAlpha, w, h, threshold, rimWidth, faceMode), nil
	}

	// 3. Body / clothing / limb / hair layers:
	//    fuse unified outer character silhouette normal with seam-attenuated local depth relief.
	localRes, err := Generate(l.Image, layerOpts)
	if err != nil {
		return nil, nil, err
	}
	if unionNormal == nil || len(unionSDF) < n {
		return localRes.Normal, nil, nil
	}

	layerSDF := ComputeSignedDistance(layerAlpha, w, h, threshold)
	fused := image.NewNRGBA(image.Rect(0, 0, w, h))

	for y := 0; y < h; y++ {
		uRow := unionNormal.PixOffset(0, y)
		lRow := localRes.Normal.PixOffset(0, y)
		pRow := y * w
		for x := 0; x < w; x++ {
			idx := pRow + x
			a := layerAlpha[idx]
			if a < threshold {
				fused.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: a})
				continue
			}

			uOff := uRow + x*4
			sx, sy, sz := decodeNormalBytes(
				unionNormal.Pix[uOff+0],
				unionNormal.Pix[uOff+1],
				unionNormal.Pix[uOff+2],
			)
			lOff := lRow + x*4
			lx, ly, lz := decodeNormalBytes(
				localRes.Normal.Pix[lOff+0],
				localRes.Normal.Pix[lOff+1],
				localRes.Normal.Pix[lOff+2],
			)

			// Compare unified silhouette SDF against this layer's own SDF:
			// wherever unionSDF exceeds layerSDF, this edge is an internal seam
			// bordered/overlapped by adjacent body parts rather than the outer silhouette.
			excess := float64(unionSDF[idx] - layerSDF[idx])
			isInternal := smoothstep(1.0, 12.0, excess)
			localGain := localRelief * (1.0 - 0.88*isInternal)

			wSil := silWeight
			wLoc := (1.0 - silWeight) * localGain
			bx := wSil*sx + wLoc*lx
			by := wSil*sy + wLoc*ly
			bz := wSil*sz + (1.0-silWeight)*(localGain*lz+(1.0-localGain)*1.0)

			invLen := 1.0 / math.Sqrt(bx*bx+by*by+bz*bz)
			fused.SetNRGBA(x, y, color.NRGBA{
				R: encodeNormalByte(bx * invLen),
				G: encodeNormalByte(by * invLen),
				B: encodeNormalByte(bz * invLen),
				A: a,
			})
		}
	}

	return fused, nil, nil
}

func buildFaceProtection(alpha []uint8, w, h int, threshold uint8, rimWidth float64, faceMode FaceMode) []float32 {
	n := w * h
	prot := make([]float32, n)
	switch faceMode {
	case FaceModeDome:
		return nil
	case FaceModeRimOnly:
		return makeMaskFromAlpha(alpha, threshold, 1.0)
	case FaceModeSDFShadow:
		// Genshin-style face shadow protection: keep the center nose/brow/cheek
		// plane bright (0.85) while tapering smoothly to 0.25 toward the outer
		// cheeks so directional horizontal face shadow stays soft and clean.
		minX, maxX := w, -1
		for y := 0; y < h; y++ {
			row := y * w
			for x := 0; x < w; x++ {
				if alpha[row+x] >= threshold {
					if x < minX {
						minX = x
					}
					if x > maxX {
						maxX = x
					}
				}
			}
		}
		if maxX < minX {
			return prot
		}
		cx := 0.5 * float64(minX+maxX)
		halfW := 0.5 * float64(maxX-minX)
		if halfW < 1.0 {
			halfW = 1.0
		}
		for y := 0; y < h; y++ {
			row := y * w
			for x := 0; x < w; x++ {
				idx := row + x
				if alpha[idx] < threshold {
					continue
				}
				absU := clampFloat64(math.Abs(float64(x)-cx)/halfW, 0, 1)
				prot[idx] = float32(0.85 - 0.60*smoothstep(0.15, 0.85, absU))
			}
		}
		return prot
	case FaceModeFlat:
		sdf := ComputeSignedDistance(alpha, w, h, threshold)
		for i := 0; i < n; i++ {
			if alpha[i] < threshold {
				continue
			}
			t := smoothstep(0.5, rimWidth, float64(sdf[i]))
			// High protection across the entire face interior (0.92), softening
			// slightly to 0.80 right on the outer rim bevel (rim light itself is
			// unaffected by protection and always lands cleanly on light-facing edges).
			prot[i] = float32(0.80 + 0.12*t)
		}
		return prot
	default:
		return prot
	}
}

func classifySemanticRole(rawRole string) semanticRoleClass {
	r := strings.ToLower(strings.TrimSpace(rawRole))
	if r == "" {
		return roleClassBody
	}
	// Normalize common separators so roles like "eye_L", "iris-R", "eye.highlight"
	// are matched cleanly without importing pilot or autorig.
	r = strings.ReplaceAll(r, "-", "_")
	r = strings.ReplaceAll(r, ".", "_")
	tokens := strings.Split(r, "_")

	hasToken := func(candidates ...string) bool {
		for _, tok := range tokens {
			for _, c := range candidates {
				if tok == c {
					return true
				}
			}
		}
		return false
	}

	if hasToken(
		"eye", "eyes", "iris", "irises", "pupil", "pupils", "sclera",
		"eyelash", "eyelashes", "lash", "lashes", "eyelid", "eyelids",
		"brow", "brows", "eyebrow", "eyebrows",
		"mouth", "lip", "lips", "tongue", "teeth",
		"blush", "nose", "highlight", "highlights",
	) {
		return roleClassFaceFeature
	}

	if hasToken("face", "head") && !hasToken("hair", "hat", "hood", "headband", "headphones", "headset", "headpiece", "helmet") {
		return roleClassFaceBase
	}

	return roleClassBody
}

func extractAlphaPlane(img *image.NRGBA, w, h int) []uint8 {
	b := img.Bounds()
	alpha := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		rowOff := img.PixOffset(b.Min.X, b.Min.Y+y)
		dstRow := y * w
		for x := 0; x < w; x++ {
			alpha[dstRow+x] = img.Pix[rowOff+x*4+3]
		}
	}
	return alpha
}

func makeMaskFromAlpha(alpha []uint8, threshold uint8, val float32) []float32 {
	out := make([]float32, len(alpha))
	for i, a := range alpha {
		if a >= threshold {
			out[i] = val
		}
	}
	return out
}

func newNeutralNormalImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := img.PixOffset(0, y)
		for x := 0; x < w; x++ {
			off := row + x*4
			img.Pix[off+0] = 128
			img.Pix[off+1] = 128
			img.Pix[off+2] = 255
			img.Pix[off+3] = 0
		}
	}
	return img
}

func newFrontalNormalWithAlpha(alpha []uint8, w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		row := img.PixOffset(0, y)
		aRow := y * w
		for x := 0; x < w; x++ {
			off := row + x*4
			img.Pix[off+0] = 128
			img.Pix[off+1] = 128
			img.Pix[off+2] = 255
			img.Pix[off+3] = alpha[aRow+x]
		}
	}
	return img
}

func decodeNormalBytes(r, g, b uint8) (nx, ny, nz float64) {
	nx = (float64(r)/255.0)*2.0 - 1.0
	ny = (float64(g)/255.0)*2.0 - 1.0
	nz = (float64(b)/255.0)*2.0 - 1.0
	nLen := math.Sqrt(nx*nx + ny*ny + nz*nz)
	if nLen > 1e-12 {
		return nx / nLen, ny / nLen, nz / nLen
	}
	return 0, 0, 1
}

func compositeSrcOverNRGBA(dst, src *image.NRGBA) {
	sb := src.Bounds()
	w, h := dst.Bounds().Dx(), dst.Bounds().Dy()
	for y := 0; y < h; y++ {
		dRow := dst.PixOffset(0, y)
		sRow := src.PixOffset(sb.Min.X, sb.Min.Y+y)
		for x := 0; x < w; x++ {
			so := sRow + x*4
			sa := float64(src.Pix[so+3]) / 255.0
			if sa <= 0 {
				continue
			}
			do := dRow + x*4
			if sa >= 1.0 {
				copy(dst.Pix[do:do+4], src.Pix[so:so+4])
				continue
			}
			da := float64(dst.Pix[do+3]) / 255.0
			outA := sa + da*(1.0-sa)
			if outA <= 1e-9 {
				continue
			}
			for c := 0; c < 3; c++ {
				sc := float64(src.Pix[so+c]) / 255.0
				dc := float64(dst.Pix[do+c]) / 255.0
				oc := (sc*sa + dc*da*(1.0-sa)) / outA
				dst.Pix[do+c] = unitToByte(oc)
			}
			dst.Pix[do+3] = unitToByte(outA)
		}
	}
}
