package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"dezirobroso/internal/pilot"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

var oraFilter = mygo.FileFilter{Name: "OpenRaster", Extensions: []string{"ora"}}

type studioRaster struct {
	path     string
	document *pilot.RasterDocument
	layers   []pilot.RasterLayer
	bitmap   *ui.Bitmap
	selected int
	view     int
	name     string
	region   regionSelection
	polygon  rasterPolygonSelection
	zoom     float32
	pan      ui.Point
}

func (s *studio) chooseRaster() {
	window := s.window
	if window == nil || s.busy || s.opening || s.outputBusy {
		return
	}
	s.opening = true
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: "打开分层 ORA", Filters: []mygo.FileFilter{oraFilter},
		})
		window.Update(func() {
			if s.shut {
				return
			}
			s.opening = false
			if err != nil {
				s.message = err.Error()
			} else if len(paths) > 0 {
				s.openRaster(paths[0])
			}
		})
	}()
}

func (s *studio) openRaster(path string) {
	window := s.window
	if window == nil || s.shut || s.busy || s.outputBusy {
		return
	}
	s.stopAnimation()
	ctx := s.startRasterOperation()
	go func() {
		doc, err := pilot.OpenORA(path)
		var img image.Image
		if err == nil {
			img, err = doc.RenderORA(ctx, 0)
		}
		window.Update(func() {
			if !s.finishRasterOperation(err) {
				return
			}
			s.frame, s.bitmap, s.export, s.reference, s.diagnostics = nil, nil, nil, nil, nil
			s.animation = nil
			s.request = viewRequest{}
			s.raster = &studioRaster{path: path, document: doc, layers: doc.Layers(), bitmap: ui.NewBitmap(rasterPreviewPixels(img)), zoom: 1}
		})
	}()
}

func (s *studio) startRasterOperation() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	s.outputBusy, s.outputCancel, s.message = true, cancel, ""
	return ctx
}

func (s *studio) finishRasterOperation(err error) bool {
	if s.shut {
		return false
	}
	s.outputCancel()
	s.outputBusy, s.outputCancel = false, nil
	if err != nil {
		s.message = err.Error()
	}
	return err == nil
}

func (s *studio) showRaster(id int, visibility *bool) {
	view, window := s.raster, s.window
	ctx := s.startRasterOperation()
	go func() {
		var img image.Image
		var err error
		resultID := id
		if visibility != nil {
			img, err = view.document.SetVisible(ctx, id, *visibility)
			resultID = 0
		} else {
			img, err = view.document.RenderORA(ctx, id)
		}
		window.Update(func() {
			if !s.finishRasterOperation(err) {
				return
			}
			view.layers, view.view = view.document.Layers(), resultID
			view.bitmap.Update(rasterPreviewPixels(img))
		})
	}()
}

func (s *studio) splitRasterSelection() {
	view, window := s.raster, s.window
	layer := view.layers[view.selected-1]
	name := strings.TrimSpace(layer.Name)
	if name == "" {
		name = "选区"
	} else {
		name += " · 选区"
	}
	selection := pilot.RasterSelection{Area: view.region.area}
	if view.polygon.complete() {
		selection = pilot.RasterSelection{Polygon: slices.Clone(view.polygon.vertices)}
	}
	ctx := s.startRasterOperation()
	go func() {
		img, err := view.document.RenderORA(ctx, 0)
		var id int
		if err == nil {
			id, err = view.document.SplitLayer(ctx, layer.ID, name, selection)
		}
		window.Update(func() {
			if !s.finishRasterOperation(err) {
				return
			}
			view.layers, view.selected, view.name = view.document.Layers(), id, name
			view.region, view.view = regionSelection{}, 0
			view.polygon = rasterPolygonSelection{}
			view.bitmap.Update(rasterPreviewPixels(img))
			s.message = "已拆出 " + name
		})
	}()
}

func rasterPreviewPixels(img image.Image) image.Image {
	bounds := img.Bounds()
	// Small pixel sprites stay sharp in the ordinary fitted canvas.
	if max(bounds.Dx(), bounds.Dy()) > 128 {
		return img
	}
	scale := 768 / max(bounds.Dx(), bounds.Dy())
	out := image.NewNRGBA(image.Rect(0, 0, bounds.Dx()*scale, bounds.Dy()*scale))
	draw.NearestNeighbor.Scale(out, out.Bounds(), img, bounds, draw.Src, nil)
	return out
}

func (s *studio) saveRaster(layer int) {
	view, window := s.raster, s.window
	name := strings.TrimSuffix(view.path, filepath.Ext(view.path)) + "-edited.ora"
	filter := oraFilter
	if layer > 0 {
		name = strings.TrimSuffix(view.path, filepath.Ext(view.path)) + fmt.Sprintf("-layer-%02d.png", layer)
		filter = mygo.FileFilter{Name: "PNG", Extensions: []string{"png"}}
	}
	ctx := s.startRasterOperation()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: window, Title: "保存分层文件", DefaultPath: name, Filters: []mygo.FileFilter{filter},
		})
		if err == nil && path != "" {
			if filepath.Ext(path) == "" {
				path += "." + filter.Extensions[0]
			}
			err = writeRasterFile(ctx, view, path, layer)
		}
		window.Update(func() {
			if s.finishRasterOperation(err) && path != "" {
				s.message = "已保存 " + filepath.Base(path)
			}
		})
	}()
}

func writeRasterFile(ctx context.Context, view *studioRaster, path string, layer int) error {
	ext := ".ora"
	if layer > 0 {
		ext = ".png"
	}
	if !strings.EqualFold(filepath.Ext(path), ext) {
		return fmt.Errorf("请使用 %s 扩展名", ext)
	}
	destination, _ := os.Stat(path)
	source, _ := os.Stat(view.path)
	if source != nil && destination != nil && os.SameFile(source, destination) {
		return errors.New("请选择另一个文件名，以保留打开的 ORA。")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".ora-output-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if layer > 0 {
		err = view.document.WriteLayerPNG(ctx, file, layer)
	} else {
		err = view.document.WriteORA(ctx, file)
	}
	if err := errors.Join(err, file.Close(), ctx.Err()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (s *studio) rasterView(c *ui.Context) {
	view := s.raster
	disabled := s.busy || s.opening || s.outputBusy
	bounds := view.document.Bounds()
	canSplit := false
	if view.selected > 0 {
		layer := view.layers[view.selected-1]
		canSplit = !layer.Group && (layer.Blend == "" || layer.Blend == "svg:src-over")
	}
	ui.Row(c).Grow(1).MinHeight(0).WidthPercent(100).AlignItems(ui.Stretch).Children(func() {
		ui.Column(c).Width(252).MinHeight(0).AlignItems(ui.Stretch).Padding(12, 10).Gap(8).Background(c.Theme().Surface).Children(func() {
			ui.Text(c, filepath.Base(view.path)).Bold().Wrap()
			caption(c, fmt.Sprintf("%d × %d px", bounds.Dx(), bounds.Dy()))
			ui.Scroll(c.Key("ora-layers")).Grow(1).MinHeight(0).WidthPercent(100).Children(func() {
				for _, layer := range view.layers {
					key := fmt.Sprint(layer.ID)
					ui.Row(c.Key("ora-row-"+key)).Gap(5).Padding(0, float32(min(layer.Depth, 7)*8), 0, 0).Children(func() {
						name := layer.Name
						if name == "" {
							name = "未命名"
						}
						if layer.Group {
							name = "组 · " + name
						}
						if button(c, "ora-select-"+key, name, view.selected == layer.ID).Grow(1).Disabled(disabled).Clicked() {
							if view.selected != layer.ID {
								view.region = regionSelection{}
								view.polygon = rasterPolygonSelection{}
							}
							view.selected, view.name = layer.ID, layer.Name
						}
						label := "显示"
						if layer.Visible {
							label = "隐藏"
						}
						if button(c, "ora-visibility-"+key, label, false).Disabled(disabled).Clicked() {
							visible := !layer.Visible
							s.showRaster(layer.ID, &visible)
						}
					})
				}
			})
			if view.selected > 0 {
				layer := view.layers[view.selected-1]
				if !layer.Group {
					caption(c, fmt.Sprintf("偏移 %d, %d px · 不透明度 %.0f%%", layer.Offset.X, layer.Offset.Y, layer.Opacity*100))
				}
				viewKit(c).TextField(c.Key("ora-name"), &view.name, "图层名").Height(32).WidthPercent(100).Disabled(disabled)
				if button(c, "ora-rename", "应用名称", false).Disabled(disabled || layer.Name == view.name).Clicked() {
					_ = view.document.SetName(view.selected, view.name)
					view.layers = view.document.Layers()
				}
				if button(c, "ora-layer", "导出所选层 PNG", false).Disabled(disabled).Clicked() {
					s.saveRaster(view.selected)
				}
			}
			if button(c, "ora-save", "另存分层 ORA", false).Disabled(disabled).Clicked() {
				s.saveRaster(0)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
			ui.Row(c).Height(46).Padding(0, 10).Gap(8).AlignItems(ui.Center).Children(func() {
				if button(c, "ora-composite", "合成画面", view.view == 0).Disabled(disabled || view.view == 0).Clicked() {
					s.showRaster(0, nil)
				}
				if button(c, "ora-isolate", "单独查看所选层", view.view != 0).Disabled(disabled || view.selected == 0).Clicked() {
					s.showRaster(view.selected, nil)
				}
				label := "框选拆层范围"
				if view.region.choosing {
					label = "退出框选"
				}
				if button(c, "ora-pick-region", label, view.region.choosing).Disabled(disabled || !canSplit).Clicked() {
					view.region.choosing = !view.region.choosing
					view.region.drag = nil
					view.polygon = rasterPolygonSelection{}
				}
				if view.region.choosing && c.Shortcut(0, ui.KeyEscape) {
					view.region.choosing, view.region.drag = false, nil
				}
				polygonLabel := "沿轮廓选取"
				if view.polygon.choosing {
					polygonLabel = "取消描边"
				}
				if button(c, "ora-pick-polygon", polygonLabel, view.polygon.choosing).Disabled(disabled || !canSplit).Clicked() {
					view.polygon = rasterPolygonSelection{choosing: !view.polygon.choosing}
					view.region = regionSelection{}
				}
				if view.polygon.choosing && c.Shortcut(0, ui.KeyEscape) {
					view.polygon = rasterPolygonSelection{}
				}
				canExtract := !view.region.choosing && !view.polygon.choosing &&
					(!view.region.area.Empty() || view.polygon.complete())
				if button(c, "ora-split-region", "将选区拆为新层", true).
					Disabled(disabled || !canSplit || !canExtract).Clicked() {
					s.splitRasterSelection()
				}
			})
			ui.Row(c).Height(34).Padding(0, 10).Gap(8).AlignItems(ui.Center).Children(func() {
				if button(c, "ora-zoom-out", "−", false).Label("缩小").Disabled(disabled || view.region.drag != nil || view.zoom <= 1).Clicked() {
					view.zoom = max(1, view.zoom/1.5)
					if view.zoom == 1 {
						view.pan = ui.Point{}
					}
				}
				if button(c, "ora-fit", "适应画布", false).Disabled(disabled || view.region.drag != nil).Clicked() {
					view.zoom, view.pan = 1, ui.Point{}
				}
				if button(c, "ora-zoom-in", "+", false).Label("放大").Disabled(disabled || view.region.drag != nil || view.zoom >= 8).Clicked() {
					view.zoom = min(8, view.zoom*1.5)
				}
				if view.polygon.choosing {
					view.polygon.tools(c, disabled)
				} else {
					caption(c, s.message).Wrap()
				}
			})
			box := ui.Box(c.Key("ora-canvas")).Label("ORA 画布").Grow(1).MinHeight(0).WidthPercent(100)
			if view.region.choosing && !disabled {
				canvas := box.Bounds()
				box.Cursor(ui.CursorCrosshair).HandleInput(func(ev ui.InputEvent) bool {
					return view.region.handleInput(canvas, bounds, view.zoom, view.pan, ev)
				})
			} else if view.polygon.choosing && !disabled {
				canvas := box.Bounds()
				box.Cursor(ui.CursorCrosshair).HandleInput(func(ev ui.InputEvent) bool {
					return view.polygon.handleInput(canvas, bounds, view.zoom, view.pan, ev)
				})
			} else if !disabled && view.zoom > 1 {
				if dx, dy, dragging := box.Dragged(); dragging {
					view.pan.X += dx
					view.pan.Y += dy
				}
			}
			box.Draw(func(p *ui.Painter, r ui.Rect) {
				doc, scale := documentRect(r, bounds, view.zoom, view.pan)
				if scale > 0 {
					p.Clip(r, 0, func() {
						checker(p, doc, scale)
						p.Image(view.bitmap, doc, ui.FillBox)
						view.region.draw(p, doc, scale)
						view.polygon.draw(p, doc, scale)
					})
				}
			})
		})
	})
}
