package normalmap

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
)

func makeDiskNRGBA(w, h, cx, cy, r int, fill color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r2 := r * r
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx := x - cx
			dy := y - cy
			if dx*dx+dy*dy <= r2 {
				img.SetNRGBA(x, y, fill)
			}
		}
	}
	return img
}

func makeRectNRGBA(w, h, x0, y0, x1, y1 int, fill color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if x >= 0 && x < w && y >= 0 && y < h {
				img.SetNRGBA(x, y, fill)
			}
		}
	}
	return img
}

func decodeNormal(c color.NRGBA) (nx, ny, nz float64) {
	nx = (float64(c.R)/255.0)*2.0 - 1.0
	ny = (float64(c.G)/255.0)*2.0 - 1.0
	nz = (float64(c.B)/255.0)*2.0 - 1.0
	return nx, ny, nz
}

func bruteForceSDF(alpha []uint8, w, h int, threshold uint8) []float32 {
	out := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			in := alpha[y*w+x] >= threshold
			bestSq := math.MaxFloat64
			for yy := 0; yy < h; yy++ {
				dy := y - yy
				dy2 := dy * dy
				for xx := 0; xx < w; xx++ {
					if (alpha[yy*w+xx] >= threshold) != in {
						dx := x - xx
						d2 := float64(dx*dx + dy2)
						if d2 < bestSq {
							bestSq = d2
						}
					}
				}
			}
			d := math.Sqrt(bestSq) - 0.5
			if in {
				out[y*w+x] = float32(d)
			} else {
				out[y*w+x] = -float32(d)
			}
		}
	}
	return out
}

func TestComputeSignedDistanceExactDiskAndRect(t *testing.T) {
	const w, h = 48, 48

	// 1. Disk SDF vs brute-force exact Euclidean SDF
	diskAlpha := make([]uint8, w*h)
	cx, cy, r := 24, 24, 14
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy <= r*r {
				diskAlpha[y*w+x] = 255
			}
		}
	}
	gotDisk := ComputeSignedDistance(diskAlpha, w, h, 16)
	wantDisk := bruteForceSDF(diskAlpha, w, h, 16)
	if len(gotDisk) != w*h {
		t.Fatalf("unexpected sdf length %d", len(gotDisk))
	}
	for i := range gotDisk {
		if diff := math.Abs(float64(gotDisk[i] - wantDisk[i])); diff > 1e-4 {
			t.Fatalf("disk SDF mismatch at %d: got %f want %f (diff %g)", i, gotDisk[i], wantDisk[i], diff)
		}
	}
	// Center of disk (dx^2+dy^2 <= r^2) has nearest outside pixel at (r, 1),
	// distance sqrt(r^2+1) - 0.5.
	wantCenter := math.Sqrt(float64(r*r+1)) - 0.5
	if center := gotDisk[cy*w+cx]; math.Abs(float64(center)-wantCenter) > 1e-4 {
		t.Fatalf("disk center SDF = %f, want %f", center, wantCenter)
	}
	// Sign check: inside > 0, outside < 0
	if gotDisk[cy*w+(cx+r)] <= 0 {
		t.Fatalf("disk rim interior pixel should be positive, got %f", gotDisk[cy*w+(cx+r)])
	}
	if gotDisk[cy*w+(cx+r+1)] >= 0 {
		t.Fatalf("disk exterior pixel should be negative, got %f", gotDisk[cy*w+(cx+r+1)])
	}

	// 2. Rectangle SDF vs brute-force exact Euclidean SDF
	rectAlpha := make([]uint8, w*h)
	for y := 10; y < 34; y++ {
		for x := 8; x < 40; x++ {
			rectAlpha[y*w+x] = 200
		}
	}
	gotRect := ComputeSignedDistance(rectAlpha, w, h, 128)
	wantRect := bruteForceSDF(rectAlpha, w, h, 128)
	for i := range gotRect {
		if diff := math.Abs(float64(gotRect[i] - wantRect[i])); diff > 1e-4 {
			t.Fatalf("rect SDF mismatch at %d: got %f want %f", i, gotRect[i], wantRect[i])
		}
	}
	// Edge interior pixel (8, 22) has nearest outside at (7, 22) -> +0.5
	if edgeIn := gotRect[22*w+8]; math.Abs(float64(edgeIn)-0.5) > 1e-4 {
		t.Fatalf("rect interior edge SDF = %f, want 0.5", edgeIn)
	}
	// Edge exterior pixel (7, 22) has nearest inside at (8, 22) -> -0.5
	if edgeOut := gotRect[22*w+7]; math.Abs(float64(edgeOut)+0.5) > 1e-4 {
		t.Fatalf("rect exterior edge SDF = %f, want -0.5", edgeOut)
	}
	// Corner exterior pixel (7, 9) has nearest inside at (8, 10) -> -(sqrt(2)-0.5)
	wantCorner := -(math.Sqrt(2) - 0.5)
	if corner := gotRect[9*w+7]; math.Abs(float64(corner)-wantCorner) > 1e-4 {
		t.Fatalf("rect exterior corner SDF = %f, want %f", corner, wantCorner)
	}

	// 3. Edge cases: invalid dims, all-transparent, all-opaque
	if ComputeSignedDistance(nil, 0, 10, 16) != nil {
		t.Fatal("expected nil for zero width")
	}
	allZero := ComputeSignedDistance(make([]uint8, 16), 4, 4, 16)
	for i, v := range allZero {
		if v >= 0 || math.IsInf(float64(v), 0) || math.IsNaN(float64(v)) {
			t.Fatalf("all-transparent pixel %d = %f, want finite negative", i, v)
		}
	}
	solid := bytes.Repeat([]byte{255}, 16)
	allSolid := ComputeSignedDistance(solid, 4, 4, 16)
	for i, v := range allSolid {
		if v <= 0 || math.IsInf(float64(v), 0) || math.IsNaN(float64(v)) {
			t.Fatalf("all-opaque pixel %d = %f, want finite positive", i, v)
		}
	}
}

func TestGenerateDomeUnitNormalsAndSigns(t *testing.T) {
	const w, h = 64, 64
	cx, cy, r := 32, 32, 22
	src := makeDiskNRGBA(w, h, cx, cy, r, color.NRGBA{240, 180, 150, 255})

	res, err := Generate(src, Options{
		Profile:  ProfileDome,
		Strength: 1.0,
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	wantMaxR := math.Sqrt(float64(r*r+1)) - 0.5
	if math.Abs(float64(res.MaxRadiusPx)-wantMaxR) > 1e-3 {
		t.Fatalf("MaxRadiusPx = %f, want ~%f", res.MaxRadiusPx, wantMaxR)
	}

	// Verify every interior pixel has unit length within 8-bit quantization tolerance,
	// and every exterior pixel is neutral (128, 128, 255) with preserved alpha.
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sc := src.NRGBAAt(x, y)
			nc := res.Normal.NRGBAAt(x, y)
			if nc.A != sc.A {
				t.Fatalf("alpha mismatch at (%d,%d): got %d want %d", x, y, nc.A, sc.A)
			}
			if sc.A < 16 {
				if nc.R != 128 || nc.G != 128 || nc.B != 255 {
					t.Fatalf("outside pixel (%d,%d) not neutral: %+v", x, y, nc)
				}
				if res.Height[y*w+x] != 0 {
					t.Fatalf("outside height (%d,%d) = %f, want 0", x, y, res.Height[y*w+x])
				}
				continue
			}
			nx, ny, nz := decodeNormal(nc)
			length := math.Sqrt(nx*nx + ny*ny + nz*nz)
			if math.Abs(length-1.0) > 0.025 {
				t.Fatalf("non-unit normal at (%d,%d): (%f,%f,%f) len=%f", x, y, nx, ny, nz, length)
			}
			if nz <= 0 {
				t.Fatalf("interior nz must be > 0 at (%d,%d), got %f", x, y, nz)
			}
		}
	}

	// Check dome normal signs:
	// Left edge: nx < 0
	lx, ly, _ := decodeNormal(res.Normal.NRGBAAt(cx-r+3, cy))
	if lx >= -0.3 || math.Abs(ly) > 0.1 {
		t.Fatalf("left edge normal unexpected: nx=%f ny=%f", lx, ly)
	}
	// Right edge: nx > 0
	rx, ry, _ := decodeNormal(res.Normal.NRGBAAt(cx+r-3, cy))
	if rx <= 0.3 || math.Abs(ry) > 0.1 {
		t.Fatalf("right edge normal unexpected: nx=%f ny=%f", rx, ry)
	}
	// Center: nz ~= 1, nx ~= 0, ny ~= 0
	cnx, cny, cnz := decodeNormal(res.Normal.NRGBAAt(cx, cy))
	if math.Abs(cnx) > 0.05 || math.Abs(cny) > 0.05 || cnz < 0.99 {
		t.Fatalf("center normal unexpected: (%f,%f,%f)", cnx, cny, cnz)
	}
	// OpenGL +Y up: top edge ny > 0, bottom edge ny < 0
	_, topY, _ := decodeNormal(res.Normal.NRGBAAt(cx, cy-r+3))
	_, botY, _ := decodeNormal(res.Normal.NRGBAAt(cx, cy+r-3))
	if topY <= 0.3 || botY >= -0.3 {
		t.Fatalf("OpenGL Y signs unexpected: topY=%f botY=%f", topY, botY)
	}

	// DirectX InvertY: top edge ny < 0, bottom edge ny > 0
	resDX, err := Generate(src, Options{
		Profile:  ProfileDome,
		Strength: 1.0,
		InvertY:  true,
	})
	if err != nil {
		t.Fatalf("Generate InvertY failed: %v", err)
	}
	_, dxTopY, _ := decodeNormal(resDX.Normal.NRGBAAt(cx, cy-r+3))
	_, dxBotY, _ := decodeNormal(resDX.Normal.NRGBAAt(cx, cy+r-3))
	if dxTopY >= -0.3 || dxBotY <= 0.3 {
		t.Fatalf("DirectX InvertY signs unexpected: topY=%f botY=%f", dxTopY, dxBotY)
	}
}

func TestAllFourProfiles(t *testing.T) {
	const w, h = 64, 64
	disk := makeDiskNRGBA(w, h, 32, 32, 22, color.NRGBA{200, 200, 200, 255})

	dome, err := Generate(disk, Options{Profile: ProfileDome, RadiusPx: 22})
	if err != nil {
		t.Fatalf("dome: %v", err)
	}
	pillow, err := Generate(disk, Options{Profile: ProfilePillow, RadiusPx: 22})
	if err != nil {
		t.Fatalf("pillow: %v", err)
	}
	bevel, err := Generate(disk, Options{Profile: ProfileBevel, RadiusPx: 22})
	if err != nil {
		t.Fatalf("bevel: %v", err)
	}

	// At ~25% inward from rim (x = 32 - 17 = 15, sdf ~ 5.5, t ~ 0.25):
	// dome is concave so h_dome > 0.5, while pillow is S-curved so h_pillow < 0.25.
	hDome := dome.Height[32*w+15]
	hPillow := pillow.Height[32*w+15]
	if !(hDome > 0.5 && hPillow < 0.25) {
		t.Fatalf("expected dome height (%f) > 0.5 and pillow height (%f) < 0.25 near rim", hDome, hPillow)
	}

	// Bevel should have a genuinely flat top plateau at inner radius (e.g., 6px from center).
	bnx, bny, bnz := decodeNormal(bevel.Normal.NRGBAAt(32-6, 32))
	if math.Abs(bnx) > 0.05 || math.Abs(bny) > 0.05 || bnz < 0.99 {
		t.Fatalf("bevel flat top expected neutral normal, got (%f,%f,%f)", bnx, bny, bnz)
	}
	// Bevel should have strong chamfer slope near the rim (x = 32 - 19 = 13).
	cnX, _, _ := decodeNormal(bevel.Normal.NRGBAAt(32-19, 32))
	if cnX >= -0.4 {
		t.Fatalf("bevel chamfer expected negative nx on left edge, got %f", cnX)
	}

	// Cylinder profile on a horizontal bar (axis angle = 0): curves along Y, flat along X.
	hBar := makeRectNRGBA(w, h, 8, 20, 56, 44, color.NRGBA{180, 210, 240, 255})
	cylH, err := Generate(hBar, Options{
		Profile:        ProfileCylinder,
		StrokeAngleRad: 0,
	})
	if err != nil {
		t.Fatalf("cylinder horizontal: %v", err)
	}
	// Near top edge of shaft (x=20, y=22): nx ~= 0, ny > 0.4
	cx1, cy1, _ := decodeNormal(cylH.Normal.NRGBAAt(20, 22))
	if math.Abs(cx1) > 0.05 || cy1 < 0.4 {
		t.Fatalf("horizontal cylinder top shaft normal = (%f,%f), want nx~0, ny>0.4", cx1, cy1)
	}
	// Near bottom edge of shaft (x=20, y=41): nx ~= 0, ny < -0.4
	cx2, cy2, _ := decodeNormal(cylH.Normal.NRGBAAt(20, 41))
	if math.Abs(cx2) > 0.05 || cy2 > -0.4 {
		t.Fatalf("horizontal cylinder bottom shaft normal = (%f,%f), want nx~0, ny<-0.4", cx2, cy2)
	}

	// Cylinder profile on a vertical bar (axis angle = pi/2): curves along X, flat along Y.
	vBar := makeRectNRGBA(w, h, 20, 8, 44, 56, color.NRGBA{180, 210, 240, 255})
	cylV, err := Generate(vBar, Options{
		Profile:        ProfileCylinder,
		StrokeAngleRad: math.Pi / 2,
	})
	if err != nil {
		t.Fatalf("cylinder vertical: %v", err)
	}
	vx1, vy1, _ := decodeNormal(cylV.Normal.NRGBAAt(22, 32))
	if vx1 > -0.4 || math.Abs(vy1) > 0.05 {
		t.Fatalf("vertical cylinder left shaft normal = (%f,%f), want nx<-0.4, ny~0", vx1, vy1)
	}

	// Cylinder at 45 degrees should also succeed with unit normals.
	cylDiag, err := Generate(disk, Options{
		Profile:        ProfileCylinder,
		StrokeAngleRad: math.Pi / 4,
	})
	if err != nil {
		t.Fatalf("cylinder diagonal: %v", err)
	}
	dx, dy, dz := decodeNormal(cylDiag.Normal.NRGBAAt(32, 32))
	if math.Abs(math.Sqrt(dx*dx+dy*dy+dz*dz)-1.0) > 0.03 {
		t.Fatalf("diagonal cylinder center non-unit normal (%f,%f,%f)", dx, dy, dz)
	}

	// Unknown profile returns error.
	if _, err := Generate(disk, Options{Profile: Profile("invalid")}); err == nil {
		t.Fatal("expected error for unknown profile")
	}
}

func TestAnisotropicStrokeBiasAndDepthBiasAndBlur(t *testing.T) {
	const w, h = 64, 64
	disk := makeDiskNRGBA(w, h, 32, 32, 22, color.NRGBA{255, 255, 255, 255})

	measureMeanAbsXY := func(img *image.NRGBA) (meanX, meanY float64) {
		count := 0
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				if disk.NRGBAAt(x, y).A < 16 {
					continue
				}
				nx, ny, _ := decodeNormal(img.NRGBAAt(x, y))
				meanX += math.Abs(nx)
				meanY += math.Abs(ny)
				count++
			}
		}
		return meanX / float64(count), meanY / float64(count)
	}

	iso, err := Generate(disk, Options{Profile: ProfileDome, Anisotropy: 0})
	if err != nil {
		t.Fatalf("isotropic: %v", err)
	}
	isoX, isoY := measureMeanAbsXY(iso.Normal)
	if math.Abs(isoX-isoY) > 0.03 {
		t.Fatalf("isotropic disk should have balanced X/Y slopes: meanX=%f meanY=%f", isoX, isoY)
	}

	// Horizontal stroke (angle = 0): attenuates slope along X, keeps strong slope along Y.
	anisoX, err := Generate(disk, Options{
		Profile:        ProfileDome,
		StrokeAngleRad: 0,
		Anisotropy:     0.85,
	})
	if err != nil {
		t.Fatalf("aniso horizontal: %v", err)
	}
	ax, ay := measureMeanAbsXY(anisoX.Normal)
	if !(ay > ax*3.0) {
		t.Fatalf("horizontal stroke anisotropy should make mean|ny| (%f) >> mean|nx| (%f)", ay, ax)
	}

	// Vertical stroke (angle = pi/2): attenuates slope along Y, keeps strong slope along X.
	anisoY, err := Generate(disk, Options{
		Profile:        ProfileDome,
		StrokeAngleRad: math.Pi / 2,
		Anisotropy:     0.85,
	})
	if err != nil {
		t.Fatalf("aniso vertical: %v", err)
	}
	bx, by := measureMeanAbsXY(anisoY.Normal)
	if !(bx > by*3.0) {
		t.Fatalf("vertical stroke anisotropy should make mean|nx| (%f) >> mean|ny| (%f)", bx, by)
	}

	// DepthBias increases average interior thickness.
	thick, err := Generate(disk, Options{Profile: ProfilePillow, DepthBias: 0.25})
	if err != nil {
		t.Fatalf("depth bias: %v", err)
	}
	base, err := Generate(disk, Options{Profile: ProfilePillow, DepthBias: 0})
	if err != nil {
		t.Fatalf("base pillow: %v", err)
	}
	var sumThick, sumBase float64
	for i := range base.Height {
		sumThick += float64(thick.Height[i])
		sumBase += float64(base.Height[i])
	}
	if sumThick <= sumBase {
		t.Fatalf("positive DepthBias should increase total height: thick=%f base=%f", sumThick, sumBase)
	}

	// BlurPasses produces smooth valid unit normals and valid PNG output.
	blurred, err := Generate(disk, Options{Profile: ProfileDome, BlurPasses: 3})
	if err != nil {
		t.Fatalf("blurred: %v", err)
	}
	pngBytes, err := EncodePNG(blurred.Normal)
	if err != nil {
		t.Fatalf("EncodePNG: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	if decoded.Bounds() != blurred.Normal.Bounds() {
		t.Fatalf("PNG bounds mismatch: got %v want %v", decoded.Bounds(), blurred.Normal.Bounds())
	}
}

func TestRelightSmoothCelAndRim(t *testing.T) {
	const w, h = 64, 64
	cx, cy, r := 32, 32, 22
	albedo := makeDiskNRGBA(w, h, cx, cy, r, color.NRGBA{200, 140, 160, 255})
	// Add one semi-transparent interior pixel check on a separate test or corner.
	normRes, err := Generate(albedo, Options{Profile: ProfileDome, BlurPasses: 1})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	luma := func(c color.NRGBA) float64 {
		return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	}

	// 1. Smooth Lambert relighting: light from left (-X, 0, +Z) brightens left side vs right side.
	smoothCfg := LightConfig{
		Dir:          [3]float64{-1.0, 0.0, 0.6},
		LightColor:   [3]float64{0.85, 0.85, 0.85},
		AmbientColor: [3]float64{0.20, 0.20, 0.25},
		RimStrength:  0,
		CelSteps:     0,
	}
	smoothImg, err := Relight(albedo, normRes.Normal, smoothCfg)
	if err != nil {
		t.Fatalf("Relight smooth: %v", err)
	}
	leftSmooth := luma(smoothImg.NRGBAAt(cx-r+5, cy))
	rightSmooth := luma(smoothImg.NRGBAAt(cx+r-5, cy))
	if leftSmooth <= rightSmooth+30 {
		t.Fatalf("smooth relight should brighten left (%f) significantly over right (%f)", leftSmooth, rightSmooth)
	}
	// Transparent outside pixel stays fully transparent.
	if outside := smoothImg.NRGBAAt(2, 2); outside != (color.NRGBA{0, 0, 0, 0}) {
		t.Fatalf("outside pixel expected transparent zero, got %+v", outside)
	}

	// 2. Cel-shaded relighting (3 steps): also brightens left over right and quantizes bands.
	celCfg := smoothCfg
	celCfg.CelSteps = 3
	celCfg.CelSmoothness = 0.04
	celImg, err := Relight(albedo, normRes.Normal, celCfg)
	if err != nil {
		t.Fatalf("Relight cel: %v", err)
	}
	leftCel := luma(celImg.NRGBAAt(cx-r+5, cy))
	rightCel := luma(celImg.NRGBAAt(cx+r-5, cy))
	if leftCel <= rightCel+30 {
		t.Fatalf("cel relight should brighten left (%f) significantly over right (%f)", leftCel, rightCel)
	}
	// Across the center row, cel shading should produce fewer unique R levels than smooth Lambert.
	smoothUniq := map[uint8]struct{}{}
	celUniq := map[uint8]struct{}{}
	for x := cx - r + 2; x <= cx+r-2; x++ {
		smoothUniq[smoothImg.NRGBAAt(x, cy).R] = struct{}{}
		celUniq[celImg.NRGBAAt(x, cy).R] = struct{}{}
	}
	if len(celUniq) >= len(smoothUniq) {
		t.Fatalf("cel shading should quantize into fewer distinct levels than smooth: cel=%d smooth=%d",
			len(celUniq), len(smoothUniq))
	}

	// 3. Rim lighting adds strong brightness on silhouette edges while leaving center nearly unchanged.
	rimCfg := smoothCfg
	rimCfg.RimColor = [3]float64{1.0, 1.0, 1.0}
	rimCfg.RimPower = 2.0
	rimCfg.RimStrength = 0.8
	rimImg, err := Relight(albedo, normRes.Normal, rimCfg)
	if err != nil {
		t.Fatalf("Relight rim: %v", err)
	}
	centerDelta := luma(rimImg.NRGBAAt(cx, cy)) - luma(smoothImg.NRGBAAt(cx, cy))
	edgeDelta := luma(rimImg.NRGBAAt(cx+r-1, cy)) - luma(smoothImg.NRGBAAt(cx+r-1, cy))
	if centerDelta > 2.0 {
		t.Fatalf("rim light should barely affect dome center, got delta %f", centerDelta)
	}
	if edgeDelta < 40.0 {
		t.Fatalf("rim light should strongly brighten silhouette edge, got delta %f", edgeDelta)
	}

	// 4. Error handling on mismatched sizes and nil inputs.
	small := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	if _, err := Relight(albedo, small, DefaultLightConfig()); err == nil {
		t.Fatal("expected error for mismatched dimensions")
	}
	if _, err := Relight(nil, normRes.Normal, DefaultLightConfig()); err == nil {
		t.Fatal("expected error for nil albedo")
	}
}

func TestEmptyTransparentHandlingAndDeterminism(t *testing.T) {
	// Nil and empty bounds return errors.
	if _, err := Generate(nil, Options{}); err == nil {
		t.Fatal("expected error for nil image")
	}
	if _, err := Generate(image.NewNRGBA(image.Rect(0, 0, 0, 0)), Options{}); err == nil {
		t.Fatal("expected error for empty bounds")
	}
	if _, err := EncodePNG(nil); err == nil {
		t.Fatal("expected error for EncodePNG(nil)")
	}

	// Fully transparent image succeeds with neutral normals, zero height, MaxRadiusPx == 0.
	blank := image.NewNRGBA(image.Rect(0, 0, 24, 24))
	blankRes, err := Generate(blank, Options{Profile: ProfileDome})
	if err != nil {
		t.Fatalf("Generate on transparent image failed: %v", err)
	}
	if blankRes.MaxRadiusPx != 0 {
		t.Fatalf("expected MaxRadiusPx == 0, got %f", blankRes.MaxRadiusPx)
	}
	for i, hv := range blankRes.Height {
		if hv != 0 {
			t.Fatalf("expected zero height at %d, got %f", i, hv)
		}
	}
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			c := blankRes.Normal.NRGBAAt(x, y)
			if c != (color.NRGBA{128, 128, 255, 0}) {
				t.Fatalf("transparent pixel (%d,%d) normal = %+v, want neutral {128 128 255 0}", x, y, c)
			}
		}
	}

	// Determinism: identical inputs produce byte-identical normal maps, heights, PNGs, and relighting.
	src := makeDiskNRGBA(48, 48, 24, 24, 16, color.NRGBA{230, 170, 190, 255})
	opts := Options{
		Profile:        ProfileDome,
		Strength:       1.2,
		StrokeAngleRad: 0.5,
		Anisotropy:     0.3,
		DepthBias:      0.1,
		BlurPasses:     2,
	}
	r1, err := Generate(src, opts)
	if err != nil {
		t.Fatalf("run 1: %v", err)
	}
	r2, err := Generate(src, opts)
	if err != nil {
		t.Fatalf("run 2: %v", err)
	}
	if !bytes.Equal(r1.Normal.Pix, r2.Normal.Pix) {
		t.Fatal("normal map output is not deterministic")
	}
	for i := range r1.Height {
		if r1.Height[i] != r2.Height[i] {
			t.Fatalf("height output not deterministic at %d", i)
		}
	}
	p1, err := EncodePNG(r1.Normal)
	if err != nil {
		t.Fatalf("EncodePNG 1: %v", err)
	}
	p2, err := EncodePNG(r2.Normal)
	if err != nil {
		t.Fatalf("EncodePNG 2: %v", err)
	}
	if !bytes.Equal(p1, p2) {
		t.Fatal("EncodePNG output is not deterministic")
	}

	cfg := DefaultLightConfig()
	cfg.CelSteps = 3
	l1, err := Relight(src, r1.Normal, cfg)
	if err != nil {
		t.Fatalf("Relight 1: %v", err)
	}
	l2, err := Relight(src, r2.Normal, cfg)
	if err != nil {
		t.Fatalf("Relight 2: %v", err)
	}
	if !bytes.Equal(l1.Pix, l2.Pix) {
		t.Fatal("Relight output is not deterministic")
	}
}
