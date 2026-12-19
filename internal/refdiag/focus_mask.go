package refdiag

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// FocusMaskLayerInfo identifies the selected ORA layer.
type FocusMaskLayerInfo struct {
	Name   string `json:"name"`
	Source string `json:"source"`
}

// FocusMaskReport is the JSON receipt emitted by BuildFocusMask / WriteFocusMask.
type FocusMaskReport struct {
	Format                string             `json:"format"`
	SourceORA             FileRecord         `json:"source_ora"`
	CanvasSize            [2]int             `json:"canvas_size"`
	Layer                 FocusMaskLayerInfo `json:"layer"`
	ExcludedHigherLayers  []string           `json:"excluded_higher_layers"`
	SearchMarginPixels    int                `json:"search_margin_pixels"`
	OcclusionMarginPixels int                `json:"occlusion_margin_pixels"`
	SelectedPixels        int                `json:"selected_pixels"`
	SelectedBoundsXYXY    Box                `json:"selected_bounds_xyxy"`
	Mask                  *FileRecord        `json:"mask,omitempty"`
}

type oraImageXML struct {
	XMLName xml.Name     `xml:"image"`
	W       int          `xml:"w,attr"`
	H       int          `xml:"h,attr"`
	Stack   *oraStackXML `xml:"stack"`
}

type oraStackXML struct {
	Items []oraNodeXML `xml:",any"`
}

type oraNodeXML struct {
	XMLName     xml.Name
	Name        string `xml:"name,attr"`
	Src         string `xml:"src,attr"`
	X           string `xml:"x,attr"`
	Y           string `xml:"y,attr"`
	Opacity     string `xml:"opacity,attr"`
	Visibility  string `xml:"visibility,attr"`
	CompositeOp string `xml:"composite-op,attr"`
}

func oraLayerVisible(layer oraNodeXML) (bool, error) {
	opStr := layer.Opacity
	if opStr == "" {
		opStr = "1"
	}
	op, err := strconv.ParseFloat(opStr, 64)
	if err != nil || !isFinite(op) || op < 0 || op > 1 {
		return false, errors.New("ORA layer opacity must be between zero and one")
	}
	vis := layer.Visibility
	if vis == "" {
		vis = "visible"
	}
	return vis == "visible" && op > 0, nil
}

func readZipEntry(zr *zip.Reader, name string) ([]byte, error) {
	for _, f := range zr.File {
		if f.Name == name {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(rc)
		}
	}
	return nil, fmt.Errorf("ORA archive missing entry %q", name)
}

func oraLayerSupport(zr *zip.Reader, layer oraNodeXML, w, h int) (*Gray, error) {
	if layer.Src == "" {
		return nil, errors.New("ORA layer has no image source")
	}
	raw, err := readZipEntry(zr, layer.Src)
	if err != nil {
		return nil, err
	}
	rgba, err := ReadRGBABytes(raw)
	if err != nil {
		return nil, err
	}
	x, y := 0, 0
	if layer.X != "" {
		x, err = strconv.Atoi(layer.X)
		if err != nil {
			return nil, err
		}
	}
	if layer.Y != "" {
		y, err = strconv.Atoi(layer.Y)
		if err != nil {
			return nil, err
		}
	}
	full := NewGray(w, h)
	full.Paste(rgba.Channel(3), x, y)
	return full.Threshold(1), nil
}

// BuildFocusMask builds an aligned diagnostic focus mask from one layer of a flat ORA file,
// dilating its support by searchMargin and subtracting higher layers dilated by occlusionMargin.
func BuildFocusMask(oraPath, layerName string, searchMargin, occlusionMargin int) (*Gray, FocusMaskReport, error) {
	if searchMargin < 0 || searchMargin > 64 || occlusionMargin < 0 || occlusionMargin > 64 {
		return nil, FocusMaskReport{}, errors.New("margins must be between 0 and 64 pixels")
	}
	data, err := os.ReadFile(oraPath)
	if err != nil {
		return nil, FocusMaskReport{}, err
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, FocusMaskReport{}, err
	}
	stackBytes, err := readZipEntry(zr, "stack.xml")
	if err != nil {
		return nil, FocusMaskReport{}, err
	}
	var root oraImageXML
	if err := xml.Unmarshal(stackBytes, &root); err != nil {
		return nil, FocusMaskReport{}, err
	}
	if root.XMLName.Local != "image" || root.Stack == nil {
		return nil, FocusMaskReport{}, errors.New("focus masks require a flat ORA layer stack")
	}
	for _, item := range root.Stack.Items {
		if item.XMLName.Local != "layer" {
			return nil, FocusMaskReport{}, errors.New("focus masks require a flat ORA layer stack")
		}
	}
	if root.W <= 0 || root.H <= 0 {
		return nil, FocusMaskReport{}, errors.New("ORA canvas dimensions must be positive")
	}
	var matches []int
	for i, l := range root.Stack.Items {
		if l.Name == layerName {
			matches = append(matches, i)
		}
	}
	if len(matches) != 1 {
		return nil, FocusMaskReport{}, fmt.Errorf("expected one layer named %q, found %d", layerName, len(matches))
	}
	idx := matches[0]
	selected := root.Stack.Items[idx]
	vis, err := oraLayerVisible(selected)
	if err != nil {
		return nil, FocusMaskReport{}, err
	}
	if !vis {
		return nil, FocusMaskReport{}, fmt.Errorf("layer %q is hidden or has zero opacity", layerName)
	}
	var above []oraNodeXML
	for _, l := range root.Stack.Items[:idx] {
		v, err := oraLayerVisible(l)
		if err != nil {
			return nil, FocusMaskReport{}, err
		}
		if v {
			above = append(above, l)
		}
	}
	checkComp := func(l oraNodeXML) bool {
		return l.CompositeOp == "" || l.CompositeOp == "svg:src-over"
	}
	if !checkComp(selected) {
		return nil, FocusMaskReport{}, errors.New("focus masks require normal compositing in the selected and overlying layers")
	}
	for _, l := range above {
		if !checkComp(l) {
			return nil, FocusMaskReport{}, errors.New("focus masks require normal compositing in the selected and overlying layers")
		}
	}

	support, err := oraLayerSupport(zr, selected, root.W, root.H)
	if err != nil {
		return nil, FocusMaskReport{}, err
	}
	if !support.Any() {
		return nil, FocusMaskReport{}, fmt.Errorf("layer %q has no visible canvas support", layerName)
	}
	occlusion := NewGray(root.W, root.H)
	for _, l := range above {
		sup, err := oraLayerSupport(zr, l, root.W, root.H)
		if err != nil {
			return nil, FocusMaskReport{}, err
		}
		occlusion = Lighter(occlusion, sup)
	}

	mask := Subtract(support.MaxFilter(2*searchMargin+1), occlusion.MaxFilter(2*occlusionMargin+1))
	bbox, ok := mask.Bbox()
	if !ok {
		return nil, FocusMaskReport{}, fmt.Errorf("layer %q has no selected pixels after subtracting occlusion", layerName)
	}
	excluded := make([]string, len(above))
	for i, l := range above {
		excluded[i] = l.Name
	}
	return mask, FocusMaskReport{
		Format:                "dezirobroso-ora-focus-mask-v1",
		SourceORA:             FileRecord{Path: oraPath, SHA256: SHA256Hex(data)},
		CanvasSize:            [2]int{root.W, root.H},
		Layer:                 FocusMaskLayerInfo{Name: layerName, Source: selected.Src},
		ExcludedHigherLayers:  excluded,
		SearchMarginPixels:    searchMargin,
		OcclusionMarginPixels: occlusionMargin,
		SelectedPixels:        mask.Count(),
		SelectedBoundsXYXY:    bbox,
	}, nil
}

// WriteFocusMask builds and writes the PNG mask and sibling .json receipt.
func WriteFocusMask(oraPath, layerName, outPNGPath string, searchMargin, occlusionMargin int) (FocusMaskReport, error) {
	if strings.ToLower(filepath.Ext(outPNGPath)) != ".png" {
		return FocusMaskReport{}, errors.New("output must be a PNG and both output paths must be distinct from the input")
	}
	receiptPath := strings.TrimSuffix(outPNGPath, filepath.Ext(outPNGPath)) + ".json"
	absORA, _ := filepath.Abs(oraPath)
	absOut, _ := filepath.Abs(outPNGPath)
	absRec, _ := filepath.Abs(receiptPath)
	if absORA == absOut || absORA == absRec || absOut == absRec {
		return FocusMaskReport{}, errors.New("output must be a PNG and both output paths must be distinct from the input")
	}
	mask, report, err := BuildFocusMask(oraPath, layerName, searchMargin, occlusionMargin)
	if err != nil {
		return FocusMaskReport{}, err
	}
	if err := WritePNG(outPNGPath, mask.ToImage()); err != nil {
		return FocusMaskReport{}, err
	}
	maskRec, err := ReadFileRecord(outPNGPath)
	if err != nil {
		return FocusMaskReport{}, err
	}
	report.Mask = &maskRec
	if err := WriteJSON(receiptPath, report); err != nil {
		return FocusMaskReport{}, err
	}
	return report, nil
}
