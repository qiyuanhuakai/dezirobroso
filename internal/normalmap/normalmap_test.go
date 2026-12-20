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

	// 1. Smooth Lambert relighting (physical mode): light from left (-X, 0, +Z) brightens left side vs right side.
	smoothCfg := LightConfig{
		Mode:         LightModePhysical,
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

func testLuma(c color.NRGBA) float64 {
	return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
}

func TestFlatAndFaceSDFProfiles(t *testing.T) {
	const w, h = 80, 80
	cx, cy, r := 40, 40, 28
	faceDisk := makeDiskNRGBA(w, h, cx, cy, r, color.NRGBA{255, 216, 196, 255})

	// 1. ProfileFlat: exact (0,0,1) across interior beyond RimWidthPx, crisp bevel on outer rim.
	flatRes, err := Generate(faceDisk, Options{
		Profile:    ProfileFlat,
		RimWidthPx: 6,
		Strength:   1.0,
		BlurPasses: 1,
	})
	if err != nil {
		t.Fatalf("Generate ProfileFlat: %v", err)
	}
	for _, pt := range [][2]int{{cx, cy}, {cx - 10, cy - 8}, {cx + 10, cy + 8}, {cx, cy - 14}, {cx, cy + 14}} {
		nx, ny, nz := decodeNormal(flatRes.Normal.NRGBAAt(pt[0], pt[1]))
		if math.Abs(nx) > 0.02 || math.Abs(ny) > 0.02 || nz < 0.99 {
			t.Fatalf("ProfileFlat interior (%d,%d) expected frontal (0,0,1), got (%f,%f,%f)", pt[0], pt[1], nx, ny, nz)
		}
	}
	rimLX, _, rimLZ := decodeNormal(flatRes.Normal.NRGBAAt(cx-r+1, cy))
	rimRX, _, _ := decodeNormal(flatRes.Normal.NRGBAAt(cx+r-1, cy))
	if rimLX >= -0.35 || rimLZ >= 0.92 {
		t.Fatalf("ProfileFlat left outer rim expected outward bevel, got nx=%f nz=%f", rimLX, rimLZ)
	}
	if rimRX <= 0.35 {
		t.Fatalf("ProfileFlat right outer rim expected outward bevel, got nx=%f", rimRX)
	}

	// 2. ProfileFaceSDF: symmetric horizontal left-right plane + zero vertical egg curvature in interior.
	sdfRes, err := Generate(faceDisk, Options{
		Profile:    ProfileFaceSDF,
		RimWidthPx: 6,
		Strength:   1.0,
		BlurPasses: 1,
	})
	if err != nil {
		t.Fatalf("Generate ProfileFaceSDF: %v", err)
	}
	// Vertical centerline (forehead, center, chin): zero vertical Y normal curvature!
	for _, y := range []int{cy - 14, cy - 6, cy, cy + 6, cy + 14} {
		nx, ny, nz := decodeNormal(sdfRes.Normal.NRGBAAt(cx, y))
		if math.Abs(nx) > 0.03 || math.Abs(ny) > 0.02 || nz < 0.99 {
			t.Fatalf("ProfileFaceSDF centerline (cx,%d) should have zero vertical curvature, got (%f,%f,%f)", y, nx, ny, nz)
		}
	}
	// Symmetric left-right horizontal plane across cheeks with zero vertical slope.
	lx, ly, _ := decodeNormal(sdfRes.Normal.NRGBAAt(cx-12, cy))
	rx, ry, _ := decodeNormal(sdfRes.Normal.NRGBAAt(cx+12, cy))
	if lx >= -0.10 || rx <= 0.10 {
		t.Fatalf("ProfileFaceSDF cheeks expected opposite horizontal ramp: left=%f right=%f", lx, rx)
	}
	if math.Abs(lx+rx) > 0.03 {
		t.Fatalf("ProfileFaceSDF cheeks should be horizontally symmetric: left=%f right=%f", lx, rx)
	}
	if math.Abs(ly) > 0.02 || math.Abs(ry) > 0.02 {
		t.Fatalf("ProfileFaceSDF cheeks should have zero vertical slope: ly=%f ry=%f", ly, ry)
	}
}

func TestAnimeDefaultPreservesWarmPeachSkin(t *testing.T) {
	const w, h = 80, 80
	cx, cy, r := 40, 40, 28
	// Warm anime peach skin #FFD8C4 = (255, 216, 196).
	skin := color.NRGBA{R: 0xFF, G: 0xD8, B: 0xC4, A: 255}
	origLuma := testLuma(skin)
	src := makeDiskNRGBA(w, h, cx, cy, r, skin)

	normRes, err := Generate(src, Options{
		Profile:    ProfilePillow,
		Strength:   0.55,
		BlurPasses: 2,
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	defCfg := DefaultLightConfig()
	if defCfg.Mode != LightModeAnime {
		t.Fatalf("DefaultLightConfig().Mode = %q, want %q", defCfg.Mode, LightModeAnime)
	}
	lit, err := Relight(src, normRes.Normal, defCfg)
	if err != nil {
		t.Fatalf("Relight: %v", err)
	}

	var sumLuma float64
	count := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if src.NRGBAAt(x, y).A < 255 {
				continue
			}
			sumLuma += testLuma(lit.NRGBAAt(x, y))
			count++
		}
	}
	meanLuma := sumLuma / float64(count)
	ratio := meanLuma / origLuma
	if ratio < 0.80 {
		t.Fatalf("warm peach skin mean luminance ratio = %.3f (mean=%.1f orig=%.1f), want >= 0.80",
			ratio, meanLuma, origLuma)
	}

	// Shadow side (lower-right opposite upper-left light) must stay warm (R > B), not cold grey.
	shadowPx := lit.NRGBAAt(cx+18, cy+16)
	if shadowPx.R <= shadowPx.B+20 {
		t.Fatalf("shadow-side skin should stay warm (R > B+20), got RGBA=%+v", shadowPx)
	}
	if testLuma(shadowPx) < origLuma*0.65 {
		t.Fatalf("shadow-side skin crushed too dark: luma=%.1f orig=%.1f (RGBA=%+v)",
			testLuma(shadowPx), origLuma, shadowPx)
	}

	// Verify empty LightConfig{} defaults cleanly to anime mode and preserves brightness too.
	emptyLit, err := Relight(src, normRes.Normal, LightConfig{})
	if err != nil {
		t.Fatalf("Relight empty config: %v", err)
	}
	if centerRatio := testLuma(emptyLit.NRGBAAt(cx, cy)) / origLuma; centerRatio < 0.85 {
		t.Fatalf("empty LightConfig center luma ratio = %.3f, want >= 0.85", centerRatio)
	}

	t.Logf("WarmPeachSkin: origLuma=%.1f meanLuma=%.1f ratio=%.3f shadowRGBA=%+v",
		origLuma, meanLuma, ratio, shadowPx)
}

func TestDoubleShadowGuardPreventsMuddying(t *testing.T) {
	const w, h = 64, 64
	// Construct a single uniform shadow-facing normal (tilted away from upper-left light)
	// so every pixel receives the exact same ndotl = 0 shadow test.
	normImg := image.NewNRGBA(image.Rect(0, 0, w, h))
	// Normal pointing (+0.707, -0.707, 0.0) -> directly opposite light (-0.5, +0.5, +0.707).
	nxB := encodeNormalByte(0.65)
	nyB := encodeNormalByte(-0.65)
	nzB := encodeNormalByte(0.39)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			normImg.SetNRGBA(x, y, color.NRGBA{R: nxB, G: nyB, B: nzB, A: 255})
		}
	}

	// Left half: bright unshaded peach (lum ~ 0.88).
	// Right half: already-painted dark shadow tone (lum ~ 0.24).
	brightCol := color.NRGBA{R: 255, G: 216, B: 196, A: 255}
	darkCol := color.NRGBA{R: 82, G: 54, B: 62, A: 255}
	albedo := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < w/2 {
				albedo.SetNRGBA(x, y, brightCol)
			} else {
				albedo.SetNRGBA(x, y, darkCol)
			}
		}
	}

	guardedCfg := DefaultLightConfig()
	guardedCfg.RimStrength = 0
	guarded, err := Relight(albedo, normImg, guardedCfg)
	if err != nil {
		t.Fatalf("Relight guarded: %v", err)
	}

	unguardedCfg := guardedCfg
	unguardedCfg.DoubleShadowGuard = 0
	unguarded, err := Relight(albedo, normImg, unguardedCfg)
	if err != nil {
		t.Fatalf("Relight unguarded: %v", err)
	}

	brightOrig := testLuma(brightCol)
	darkOrig := testLuma(darkCol)

	brightDarkeningFrac := 1.0 - testLuma(guarded.NRGBAAt(16, 32))/brightOrig
	darkDarkeningFrac := 1.0 - testLuma(guarded.NRGBAAt(48, 32))/darkOrig
	darkUnguardedFrac := 1.0 - testLuma(unguarded.NRGBAAt(48, 32))/darkOrig

	if darkDarkeningFrac >= brightDarkeningFrac*0.5 {
		t.Fatalf("DoubleShadowGuard failed: painted shadow darkened by %.1f%% vs bright %.1f%% (want < half)",
			darkDarkeningFrac*100, brightDarkeningFrac*100)
	}
	if darkDarkeningFrac >= darkUnguardedFrac*0.5 {
		t.Fatalf("DoubleShadowGuard should sharply reduce shadow muddying: guarded=%.1f%% unguarded=%.1f%%",
			darkDarkeningFrac*100, darkUnguardedFrac*100)
	}

	t.Logf("DoubleShadowGuard: brightDarkening=%.1f%% darkGuarded=%.1f%% darkUnguarded=%.1f%%",
		brightDarkeningFrac*100, darkDarkeningFrac*100, darkUnguardedFrac*100)
}

func TestCompositeEliminatesBalloonSeams(t *testing.T) {
	const w, h = 140, 100
	// Two connected overlapping body/sleeve layers sharing the same fabric color
	// so any lighting discontinuity at the internal overlap seam (x = 64..76) is
	// purely caused by balloon normal pinching!
	fabric := color.NRGBA{R: 224, G: 204, B: 196, A: 255}
	torso := makeRectNRGBA(w, h, 16, 20, 76, 80, fabric)
	sleeve := makeRectNRGBA(w, h, 64, 20, 124, 80, fabric)

	layers := []LayerInput{
		{Name: "torso", Role: "torso", Image: torso},
		{Name: "sleeve", Role: "arm_R", Image: sleeve},
	}

	// Right-to-left side light stresses the left-facing internal edge of sleeve (x = 65)
	// and right-facing internal edge of torso (x = 63).
	lightCfg := DefaultLightConfig()
	lightCfg.Dir = [3]float64{0.75, 0.25, 0.61}

	compLit, compRes, err := RelightComposite(layers, DefaultCompositeOptions(), lightCfg)
	if err != nil {
		t.Fatalf("RelightComposite unified: %v", err)
	}

	// Legacy per-layer dome baseline (reproduces the v0.4.25 balloon-sausage defect).
	legacyOpts := CompositeOptions{
		Mode:     CompositeModePerLayer,
		FaceMode: FaceModeDome,
		BaseOptions: Options{
			Profile:    ProfileDome,
			Strength:   1.0,
			BlurPasses: 1,
		},
	}
	legacyLit, legacyRes, err := RelightComposite(layers, legacyOpts, lightCfg)
	if err != nil {
		t.Fatalf("RelightComposite legacy per_layer: %v", err)
	}

	// Measure internal seam drop around x in [62..68] vs interior reference at x = 46 and x = 94.
	measureSeamDrop := func(img *image.NRGBA) (drop float64, minSeamLuma, refLuma float64) {
		refLuma = 0.5 * (testLuma(img.NRGBAAt(46, 50)) + testLuma(img.NRGBAAt(94, 50)))
		minSeamLuma = math.MaxFloat64
		for x := 61; x <= 70; x++ {
			l := testLuma(img.NRGBAAt(x, 50))
			if l < minSeamLuma {
				minSeamLuma = l
			}
		}
		return refLuma - minSeamLuma, minSeamLuma, refLuma
	}

	compDrop, compMin, compRef := measureSeamDrop(compLit)
	legacyDrop, legacyMin, legacyRef := measureSeamDrop(legacyLit)

	if legacyDrop < 15.0 {
		t.Fatalf("expected legacy per_layer dome to exhibit measurable seam darkening, got drop=%.2f", legacyDrop)
	}
	if compDrop >= legacyDrop*0.30 {
		t.Fatalf("composite fusion did not eliminate balloon seam darkening: compDrop=%.2f vs legacyDrop=%.2f",
			compDrop, legacyDrop)
	}

	// Verify PerLayerNormals["sleeve"] (for .inp BumpPNG export) is also seam-attenuated at x=65.
	sleeveCompN := compRes.PerLayerNormals["sleeve"]
	sleeveLegacyN := legacyRes.PerLayerNormals["sleeve"]
	if sleeveCompN == nil || sleeveLegacyN == nil {
		t.Fatal("missing PerLayerNormals for sleeve")
	}
	compNX, _, _ := decodeNormal(sleeveCompN.NRGBAAt(65, 50))
	legNX, _, _ := decodeNormal(sleeveLegacyN.NRGBAAt(65, 50))
	if math.Abs(compNX) >= math.Abs(legNX)*0.30 {
		t.Fatalf("PerLayerNormals seam slope not attenuated: comp|nx|=%.3f vs legacy|nx|=%.3f",
			math.Abs(compNX), math.Abs(legNX))
	}

	t.Logf("BalloonSeam: legacyDrop=%.2f (min=%.1f ref=%.1f) -> compDrop=%.2f (min=%.1f ref=%.1f), sleeveSeam|nx| %.3f -> %.3f",
		legacyDrop, legacyMin, legacyRef, compDrop, compMin, compRef, math.Abs(legNX), math.Abs(compNX))
}

func TestFaceSafeNPRProtectsFaceAndEyes(t *testing.T) {
	const w, h = 100, 100
	cx, cy, r := 50, 50, 34

	skin := color.NRGBA{R: 255, G: 218, B: 198, A: 255}
	sclera := color.NRGBA{R: 248, G: 248, B: 252, A: 255}
	irisCol := color.NRGBA{R: 92, G: 132, B: 216, A: 255}
	eyeHighlight := color.NRGBA{R: 255, G: 255, B: 255, A: 255}

	faceImg := makeDiskNRGBA(w, h, cx, cy, r, skin)
	eyeImg := makeDiskNRGBA(w, h, cx-12, cy-2, 7, sclera)
	irisImg := makeDiskNRGBA(w, h, cx-12, cy-2, 4, irisCol)
	// Pure white specular highlight inside the iris.
	irisImg.SetNRGBA(cx-13, cy-3, eyeHighlight)

	layers := []LayerInput{
		{Name: "face", Role: "face", Image: faceImg},
		{Name: "eye_L", Role: "eye_L", Image: eyeImg},
		{Name: "iris_L", Role: "iris_L", Image: irisImg},
	}

	// Strong upper-left light so left outer cheek (cx-r+1, cy) faces the light
	// and right outer cheek (cx+r-1, cy) faces away from the light.
	lightCfg := DefaultLightConfig()
	lightCfg.Dir = [3]float64{-0.85, 0.25, 0.46}
	lightCfg.RimStrength = 0.45

	skinOrigLuma := testLuma(skin)
	irisOrigLuma := testLuma(irisCol)

	for _, fm := range []FaceMode{FaceModeFlat, FaceModeSDFShadow, FaceModeRimOnly} {
		t.Run(string(fm), func(t *testing.T) {
			compOpts := DefaultCompositeOptions()
			compOpts.FaceMode = fm

			lit, comp, err := RelightComposite(layers, compOpts, lightCfg)
			if err != nil {
				t.Fatalf("RelightComposite(%s): %v", fm, err)
			}

			// 1. Eye highlight stays pure white (255,255,255) and iris stays completely untouched.
			hl := lit.NRGBAAt(cx-13, cy-3)
			if hl.R < 254 || hl.G < 254 || hl.B < 254 {
				t.Fatalf("%s: eye highlight dulled to %+v", fm, hl)
			}
			irisLit := lit.NRGBAAt(cx-11, cy-1)
			if math.Abs(testLuma(irisLit)-irisOrigLuma) > 1.5 {
				t.Fatalf("%s: iris color shifted: got %+v (luma=%.1f) want luma=%.1f",
					fm, irisLit, testLuma(irisLit), irisOrigLuma)
			}

			// 2. Center face brightness stays clean (no egg-head darkening) and
			//    forehead vs chin along vertical centerline have zero egg-head gradient.
			centerLuma := testLuma(lit.NRGBAAt(cx, cy))
			foreheadLuma := testLuma(lit.NRGBAAt(cx, cy-18))
			chinLuma := testLuma(lit.NRGBAAt(cx, cy+18))
			if centerLuma < skinOrigLuma*0.92 {
				t.Fatalf("%s: center face darkened: %.1f vs orig %.1f", fm, centerLuma, skinOrigLuma)
			}
			if math.Abs(foreheadLuma-chinLuma) > 2.0 {
				t.Fatalf("%s: vertical egg-head gradient detected: forehead=%.1f chin=%.1f",
					fm, foreheadLuma, chinLuma)
			}

			// 3. Light-facing outer cheek silhouette receives clean directional rim light,
			//    strictly brighter than interior face and shadow-facing outer cheek.
			leftRimLuma := testLuma(lit.NRGBAAt(cx-r+1, cy))
			rightRimLuma := testLuma(lit.NRGBAAt(cx+r-1, cy))
			if leftRimLuma <= centerLuma+4.0 {
				t.Fatalf("%s: light-facing outer cheek rim (%.1f) should brighten over center (%.1f)",
					fm, leftRimLuma, centerLuma)
			}
			if leftRimLuma <= rightRimLuma+4.0 {
				t.Fatalf("%s: rim light should be directional (left=%.1f > right=%.1f)",
					fm, leftRimLuma, rightRimLuma)
			}

			// 4. Verify protection mask is set to 1.0 on eyes/irises.
			if p := comp.Protection[(cy-2)*w+(cx-12)]; p < 0.99 {
				t.Fatalf("%s: expected full protection (1.0) on iris pixel, got %f", fm, p)
			}

			// 5. FaceModeRimOnly must leave shadow-side cheek interior and shadow rim un-darkened.
			if fm == FaceModeRimOnly {
				if math.Abs(rightRimLuma-skinOrigLuma) > 1.5 {
					t.Fatalf("FaceModeRimOnly darkened shadow-side cheek rim: got %.1f want %.1f",
						rightRimLuma, skinOrigLuma)
				}
			}

			t.Logf("FaceMode=%s: center=%.1f forehead=%.1f chin=%.1f leftRim=%.1f rightRim=%.1f irisLuma=%.1f",
				fm, centerLuma, foreheadLuma, chinLuma, leftRimLuma, rightRimLuma, testLuma(irisLit))
		})
	}

	// Verify LightModeRimOnly directly on Relight as well.
	flatNorm, err := Generate(faceImg, Options{Profile: ProfileFlat, RimWidthPx: 6, Strength: 0.85, BlurPasses: 1})
	if err != nil {
		t.Fatalf("Generate ProfileFlat: %v", err)
	}
	rimOnlyImg, err := Relight(faceImg, flatNorm.Normal, LightConfig{
		Mode: LightModeRimOnly,
		Dir:  [3]float64{-0.85, 0.25, 0.46},
	})
	if err != nil {
		t.Fatalf("Relight LightModeRimOnly: %v", err)
	}
	if got := rimOnlyImg.NRGBAAt(cx, cy); got != skin {
		t.Fatalf("LightModeRimOnly modified interior pixel: got %+v want %+v", got, skin)
	}
	if testLuma(rimOnlyImg.NRGBAAt(cx-r+1, cy)) <= skinOrigLuma+4.0 {
		t.Fatalf("LightModeRimOnly did not brighten light-facing edge: got %.1f orig %.1f",
			testLuma(rimOnlyImg.NRGBAAt(cx-r+1, cy)), skinOrigLuma)
	}
}
