package pilotcheck

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

// LayerRenderer renders a single layer from projectPath to outPath as PNG.
type LayerRenderer func(layerID, projectPath, outPath string) error

// DefaultEngineLayerRenderer returns a LayerRenderer backed by the given dezirobroso executable.
func DefaultEngineLayerRenderer(exePath string) LayerRenderer {
	return func(layerID, projectPath, outPath string) error {
		cmd := exec.Command(exePath, "render", "-layer", layerID, projectPath, outPath)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("render layer %s failed: %w: %s", layerID, err, bytes.TrimSpace(out))
		}
		return nil
	}
}

var pngSig = []byte{137, 80, 78, 71, 13, 10, 26, 10}

func pngHasSRGBIntentZero(data []byte) bool {
	if len(data) < len(pngSig) || !bytes.Equal(data[:len(pngSig)], pngSig) {
		return false
	}
	pos := len(pngSig)
	for pos+12 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		chunkType := string(data[pos+4 : pos+8])
		pos += 8
		if pos+length+4 > len(data) {
			return false
		}
		if chunkType == "sRGB" {
			return length == 1 && data[pos] == 0
		}
		if chunkType == "IDAT" || chunkType == "IEND" {
			return false
		}
		pos += length + 4
	}
	return false
}

func readZipEntry(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

func readORAPNG(files map[string]*zip.File, name string) (*image.NRGBA, []byte, error) {
	f, ok := files[name]
	if !ok {
		return nil, nil, fmt.Errorf("missing archive entry: %s", name)
	}
	raw, err := readZipEntry(f)
	if err != nil {
		return nil, nil, err
	}
	if !pngHasSRGBIntentZero(raw) {
		return nil, nil, fmt.Errorf("invalid PNG profile: %s", name)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	return toNRGBA(img), raw, nil
}

type oraStackXML struct {
	XMLName xml.Name    `xml:"image"`
	W       string      `xml:"w,attr"`
	H       string      `xml:"h,attr"`
	Stacks  []oraStack  `xml:"stack"`
}

type oraStack struct {
	Attrs  []xml.Attr `xml:",any,attr"`
	Layers []oraLayer `xml:"layer"`
}

type oraLayer struct {
	Name        string `xml:"name,attr"`
	Src         string `xml:"src,attr"`
	CompositeOp string `xml:"composite-op,attr"`
	Opacity     string `xml:"opacity,attr"`
	Visibility  string `xml:"visibility,attr"`
	X           string `xml:"x,attr"`
	Y           string `xml:"y,attr"`
}

// CheckORA validates 04-final.ora in bundleDir against 04-project.json and 04-final.png.
// If renderLayer is nil, it uses bundleDir/dezirobroso.exe.
func CheckORA(bundleDir string, renderLayer LayerRenderer) (map[string]any, error) {
	if renderLayer == nil {
		renderLayer = DefaultEngineLayerRenderer(filepath.Join(bundleDir, "dezirobroso.exe"))
	}
	source := filepath.Join(bundleDir, "04-project.json")
	projectBytes, err := os.ReadFile(source)
	if err != nil {
		return nil, err
	}
	var project map[string]any
	if err := json.Unmarshal(projectBytes, &project); err != nil {
		return nil, err
	}
	currentID, _ := asString(project["current"])
	revs, ok := asSliceOfMaps(project["revisions"])
	if !ok {
		return nil, errors.New("project missing revisions")
	}
	var rev map[string]any
	for _, r := range revs {
		if id, _ := asString(r["id"]); id == currentID {
			rev = r
			break
		}
	}
	if rev == nil {
		return nil, fmt.Errorf("current revision %q not found", currentID)
	}
	rawLayers, ok := asSliceOfMaps(rev["layers"])
	if !ok {
		return nil, errors.New("revision missing layers")
	}
	layers := make([]map[string]any, 0, len(rawLayers))
	for i := len(rawLayers) - 1; i >= 0; i-- {
		if refOnly, _ := asBool(rawLayers[i]["reference_only"]); !refOnly {
			layers = append(layers, rawLayers[i])
		}
	}
	w, okW := asStrictInt(rev["width"])
	h, okH := asStrictInt(rev["height"])
	if !okW || !okH {
		return nil, errors.New("revision missing integer canvas size")
	}

	oraPath := filepath.Join(bundleDir, "04-final.ora")
	oraBytes, err := os.ReadFile(oraPath)
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(oraBytes), int64(len(oraBytes)))
	if err != nil {
		return nil, err
	}
	if len(zr.File) == 0 {
		return nil, errors.New("mimetype must be first and stored")
	}
	first := zr.File[0]
	if first.Name != "mimetype" || first.Method != zip.Store {
		return nil, errors.New("mimetype must be first and stored")
	}
	mimePayload, err := readZipEntry(first)
	if err != nil {
		return nil, err
	}
	if string(mimePayload) != "image/openraster" {
		return nil, errors.New("invalid mimetype payload")
	}
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[f.Name] = f
	}
	stackEntry, ok := files["stack.xml"]
	if !ok {
		return nil, errors.New("missing stack.xml")
	}
	stackBytes, err := readZipEntry(stackEntry)
	if err != nil {
		return nil, err
	}
	var root oraStackXML
	if err := xml.Unmarshal(stackBytes, &root); err != nil {
		return nil, err
	}
	rw, errW := strconv.Atoi(root.W)
	rh, errH := strconv.Atoi(root.H)
	if root.XMLName.Local != "image" || errW != nil || errH != nil || rw != w || rh != h {
		return nil, errors.New("canvas size drift")
	}
	if len(root.Stacks) != 1 || len(root.Stacks[0].Attrs) != 0 {
		return nil, errors.New("root stack must omit group attributes")
	}
	stackLayers := root.Stacks[0].Layers
	if len(stackLayers) != len(layers) {
		return nil, errors.New("layer names or order drift")
	}
	for i := range stackLayers {
		wantName, _ := asString(layers[i]["name"])
		if stackLayers[i].Name != wantName {
			return nil, errors.New("layer names or order drift")
		}
	}

	tempDir, err := os.MkdirTemp("", "check-ora-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tempDir)

	rebuilt := image.NewNRGBA(image.Rect(0, 0, w, h))
	reportLayers := make([]map[string]any, 0, len(layers))
	for i := len(stackLayers) - 1; i >= 0; i-- {
		item := stackLayers[i]
		layer := layers[i]
		if item.CompositeOp != "svg:src-over" {
			return nil, fmt.Errorf("unexpected composite operation: %s", item.Src)
		}
		opacity, err := strconv.ParseFloat(item.Opacity, 64)
		if err != nil || opacity != 1 || item.Visibility != "visible" {
			return nil, fmt.Errorf("layer metadata drift: %s", item.Src)
		}
		raw, _, err := readORAPNG(files, item.Src)
		if err != nil {
			return nil, err
		}
		lx, ly := 0, 0
		if item.X != "" {
			lx, err = strconv.Atoi(item.X)
			if err != nil {
				return nil, fmt.Errorf("invalid x offset on %s", item.Src)
			}
		}
		if item.Y != "" {
			ly, err = strconv.Atoi(item.Y)
			if err != nil {
				return nil, fmt.Errorf("invalid y offset on %s", item.Src)
			}
		}
		full := image.NewNRGBA(image.Rect(0, 0, w, h))
		draw.Draw(full, image.Rect(lx, ly, lx+raw.Bounds().Dx(), ly+raw.Bounds().Dy()), raw, image.Point{}, draw.Src)
		layerID, _ := asString(layer["id"])
		expectedFile := filepath.Join(tempDir, fmt.Sprintf("reference-%d.png", len(reportLayers)))
		if err := renderLayer(layerID, source, expectedFile); err != nil {
			return nil, err
		}
		expectedBytes, err := os.ReadFile(expectedFile)
		if err != nil {
			return nil, err
		}
		expectedImg, err := png.Decode(bytes.NewReader(expectedBytes))
		if err != nil {
			return nil, err
		}
		expectedNRGBA := toNRGBA(expectedImg)
		if expectedNRGBA.Bounds().Size() != full.Bounds().Size() || !bytes.Equal(full.Pix, expectedNRGBA.Pix) {
			return nil, fmt.Errorf("layer pixel or offset drift: %s", item.Src)
		}
		rebuilt = alphaCompositeNRGBA(rebuilt, full)
		layerName, _ := asString(layer["name"])
		reportLayers = append(reportLayers, map[string]any{
			"id":   layerID,
			"name": layerName,
			"xywh": []int{lx, ly, raw.Bounds().Dx(), raw.Bounds().Dy()},
		})
	}

	merged, mergedRaw, err := readORAPNG(files, "mergedimage.png")
	if err != nil {
		return nil, err
	}
	finalPNGBytes, err := os.ReadFile(filepath.Join(bundleDir, "04-final.png"))
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(mergedRaw, finalPNGBytes) {
		return nil, errors.New("merged PNG drift")
	}
	thumb, _, err := readORAPNG(files, "Thumbnails/thumbnail.png")
	if err != nil {
		return nil, err
	}
	tw, th := thumb.Bounds().Dx(), thumb.Bounds().Dy()
	if max(tw, th) != min(256, max(w, h)) {
		return nil, errors.New("invalid thumbnail dimensions")
	}

	visibleDelta := make(map[string]any, 3)
	for _, spec := range []struct {
		label string
		color color.NRGBA
	}{
		{"black", color.NRGBA{0, 0, 0, 255}},
		{"white", color.NRGBA{255, 255, 255, 255}},
		{"magenta", color.NRGBA{255, 0, 255, 255}},
	} {
		restored := comparisonRGB(rebuilt, spec.color, "composite")
		target := comparisonRGB(merged, spec.color, "composite")
		changed := 0
		var maxDelta uint8
		for i := 0; i < len(restored.Pix); i += 4 {
			dr := absDiffU8(restored.Pix[i], target.Pix[i])
			dg := absDiffU8(restored.Pix[i+1], target.Pix[i+1])
			db := absDiffU8(restored.Pix[i+2], target.Pix[i+2])
			if dr != 0 || dg != 0 || db != 0 {
				changed++
			}
			if dr > maxDelta {
				maxDelta = dr
			}
			if dg > maxDelta {
				maxDelta = dg
			}
			if db > maxDelta {
				maxDelta = db
			}
		}
		visibleDelta[spec.label] = map[string]any{
			"changed_pixels":         changed,
			"max_channel_delta_8bit": int(maxDelta),
		}
	}

	topToBottom := make([]map[string]any, len(reportLayers))
	for i := range reportLayers {
		topToBottom[i] = reportLayers[len(reportLayers)-1-i]
	}

	return map[string]any{
		"sha256":                             sha256Hex(oraBytes),
		"canvas":                             []int{w, h},
		"thumbnail":                          []int{tw, th},
		"layers_top_to_bottom":               topToBottom,
		"layer_png_pixels_and_offsets_match": true,
		"merged_png_bytes_match":             true,
		"recomposited_layers_delta":          visibleDelta,
	}, nil
}

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}
