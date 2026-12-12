package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type referenceMode uint8

const (
	referenceDraft referenceMode = iota
	referenceImage
	referenceSplit
)

type referenceTarget struct {
	projectID, projectPath string
	size                   image.Point
}

func (f *frame) referenceTarget() referenceTarget {
	r := f.snapshot.Revision
	return referenceTarget{f.head.ProjectID, f.request.path, image.Pt(r.Width, r.Height)}
}

type referencePixels struct {
	name, sha      string
	normal, opaque *image.NRGBA
}

type studioReference struct {
	target         referenceTarget
	name, sha      string
	pixels         *image.NRGBA
	normal, opaque *ui.Bitmap
	mode           referenceMode
	divider        float64
	ignoreAlpha    bool
	swatch         *referenceSwatchView
}

func readReference(path string, size image.Point) (referencePixels, error) {
	// A full-size PNG can hold eight bytes per pixel, plus encoded overhead.
	limit := max(int64(48<<20), int64(size.X)*int64(size.Y)*8+(16<<20))
	file, err := os.Open(path)
	if err != nil {
		return referencePixels{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return referencePixels{}, err
	}
	if int64(len(data)) > limit {
		return referencePixels{}, fmt.Errorf("参考图文件超过 %d MiB。", limit>>20)
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return referencePixels{}, fmt.Errorf("无法读取 PNG 参考图（%w）", err)
	}
	if config.Width != size.X || config.Height != size.Y {
		return referencePixels{}, fmt.Errorf("参考图为 %d × %d px，画布为 %d × %d px。请选择已对齐的同尺寸 PNG。",
			config.Width, config.Height, size.X, size.Y)
	}
	source, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return referencePixels{}, fmt.Errorf("无法解码 PNG 参考图（%w）", err)
	}
	bounds := source.Bounds()
	normal, straight := source.(*image.NRGBA)
	if !straight {
		normal = image.NewNRGBA(bounds)
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				if raw, ok := source.(*image.NRGBA64); ok {
					p := raw.NRGBA64At(x, y)
					normal.SetNRGBA(x, y, color.NRGBA{R: byte(p.R >> 8), G: byte(p.G >> 8), B: byte(p.B >> 8), A: byte(p.A >> 8)})
				} else {
					normal.SetNRGBA(x, y, color.NRGBAModel.Convert(source.At(x, y)).(color.NRGBA))
				}
			}
		}
	}
	return referencePixels{name: filepath.Base(path), sha: fmt.Sprintf("%x", sha256.Sum256(data)), normal: normal, opaque: opaquePixels(normal)}, nil
}

func opaquePixels(source *image.NRGBA) *image.NRGBA {
	if source.Opaque() {
		return source
	}
	opaque := image.NewNRGBA(source.Bounds())
	for y := source.Rect.Min.Y; y < source.Rect.Max.Y; y++ {
		for x := source.Rect.Min.X; x < source.Rect.Max.X; x++ {
			pixel := source.NRGBAAt(x, y)
			pixel.A = 255
			opaque.SetNRGBA(x, y, pixel)
		}
	}
	return opaque
}

func (s *studio) canChooseReference() bool {
	return s.window != nil && s.frame != nil && s.frame.request == s.request && !s.busy && !s.opening &&
		!s.referenceLoading && s.edit == nil && s.restore == nil && s.export == nil && !s.outputBusy
}

func (s *studio) chooseReference() {
	if !s.canChooseReference() {
		return
	}
	window := s.window
	s.opening, s.pickArmed = true, false
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: "打开 PNG 参考图",
			Filters: []mygo.FileFilter{{Name: "PNG 参考图", Extensions: []string{"png"}}},
		})
		window.Update(func() {
			defer s.refresh()
			if s.shut {
				return
			}
			s.opening = false
			if err != nil {
				s.message = err.Error()
			} else if len(paths) != 0 && s.canChooseReference() {
				s.loadReference(paths[0])
			}
		})
	}()
}

func (s *studio) loadReference(path string) {
	window, target := s.window, s.frame.referenceTarget()
	s.referenceLoading, s.pickArmed, s.message = true, false, ""
	go func() {
		pixels, err := readReference(path, target.size)
		window.Update(func() {
			defer s.refresh()
			s.publishReference(target, pixels, err)
			s.startInitialProposal()
		})
	}()
}

func (s *studio) publishReference(target referenceTarget, pixels referencePixels, err error) {
	s.referenceLoading = false
	if s.shut || s.frame == nil || s.frame.referenceTarget() != target || s.request.path != target.projectPath {
		return
	}
	if err != nil {
		s.message = err.Error()
		return
	}
	s.pickArmed = false
	s.reference = &studioReference{target: target, name: pixels.name, sha: pixels.sha,
		pixels: pixels.normal,
		normal: ui.NewBitmap(pixels.normal), opaque: ui.NewBitmap(pixels.opaque), mode: referenceSplit, divider: .5}
}

func (s *studio) activeReference() *studioReference {
	if s.reference == nil || s.frame == nil || s.frame.referenceTarget() != s.reference.target {
		return nil
	}
	if s.edit != nil && s.edit.candidate != nil {
		return s.reference
	}
	if s.frame.request.mode == "full" && s.frame.request.scope.ID == "" {
		return s.reference
	}
	return nil
}

func (s *studio) referenceBar() {
	reference := s.activeReference()
	if reference == nil {
		return
	}
	ui.Row().Style(style.Height(42), style.Width(style.Percent(100)), style.Padding(0, 12), style.Gap(5), style.Align(style.Center), s.chrome()).Children(func() {
		diff := s.edit != nil && s.edit.showDiff
		local := s.edit != nil && s.edit.showLocal
		swatch := s.activeSwatch() != nil
		for _, choice := range []struct {
			mode       referenceMode
			key, label string
		}{
			{referenceDraft, "drawing", "画稿"}, {referenceImage, "reference", "原图"}, {referenceSplit, "split", "分屏"},
		} {
			s.button("compare-"+choice.key, choice.label, !diff && !local && !swatch && reference.mode == choice.mode).
				Disabled(s.pickArmed || s.pickPending || s.restore != nil).OnClick(func() {
				defer s.refresh()
				reference.mode = choice.mode
				reference.swatch = nil
				if s.edit != nil {
					s.edit.showDiff, s.edit.showLocal = false, false
				}
			})
		}
		s.slider("reference-divider", &reference.divider, 0, 1, "分屏位置").Style(style.Width(110)).
			Disabled(diff || local || swatch || reference.mode != referenceSplit || s.restore != nil)
		s.checkbox("reference-rgb", &reference.ignoreAlpha, "忽略原图透明度").Style(style.Width(135)).
			Disabled(diff || (reference.mode == referenceDraft && !local && !swatch) || s.restore != nil)
		ui.Spacer()
		s.button("close-reference", "关闭对照", false).Disabled(s.referenceLoading || s.restore != nil).OnClick(func() {
			defer s.refresh()
			if s.edit != nil {
				s.edit.showLocal = false
			}
			s.reference = nil
		})
	})
}

func (r *studioReference) draw(p *ui.Painter, doc ui.Rect, draft *ui.Bitmap) {
	bitmap := r.normal
	if r.ignoreAlpha {
		bitmap = r.opaque
	}
	if r.mode == referenceImage || r.divider >= 1 {
		p.Image(bitmap, doc, ui.FillBox)
		return
	}
	if r.divider <= 0 {
		p.Image(draft, doc, ui.FillBox)
		return
	}
	width := doc.W * float32(r.divider)
	p.Clip(ui.Rect{X: doc.X, Y: doc.Y, W: width, H: doc.H}, 0, func() { p.Image(bitmap, doc, ui.FillBox) })
	edge := doc.X + width
	p.Clip(ui.Rect{X: edge, Y: doc.Y, W: doc.W - width, H: doc.H}, 0, func() { p.Image(draft, doc, ui.FillBox) })
	p.Line(edge, doc.Y, edge, doc.Y+doc.H, 1, p.Theme().Accent)
}
