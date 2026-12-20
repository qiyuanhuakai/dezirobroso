package pilot

import (
	"context"
	"fmt"
	"image"
	"runtime"
	"sync"
)

// maxInFlightLayerBytes bounds the memory held by concurrently rendered
// offscreen layer buffers (each one is a full-canvas RGBA64 image).
const maxInFlightLayerBytes = 1536 << 20

type offscreenResult struct {
	done   chan struct{}
	buf    *image.RGBA64
	active image.Rectangle
	err    error
}

// offscreenPipeline renders offscreen layers ahead of the compositor on a
// bounded worker pool. The compositor consumes results strictly in layer
// order via wait and frees a slot with release.
type offscreenPipeline struct {
	results map[int]*offscreenResult
	slots   chan struct{}
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func startOffscreenLayers(ctx context.Context, rev Revision, mode string, scale int, selectMark func(Layer, int) bool,
	opts layerRenderOptions, bounds image.Rectangle, layers []int, startOf func(int) int) *offscreenPipeline {
	ctx, cancel := context.WithCancel(ctx)
	p := &offscreenPipeline{results: make(map[int]*offscreenResult, len(layers)), cancel: cancel}
	for _, li := range layers {
		p.results[li] = &offscreenResult{done: make(chan struct{})}
	}
	if len(layers) == 0 {
		return p
	}
	bufBytes := max(1, bounds.Dx()*bounds.Dy()*8)
	window := min(runtime.GOMAXPROCS(0), len(layers), max(2, maxInFlightLayerBytes/bufBytes))
	window = max(1, window)
	p.slots = make(chan struct{}, window)
	passes := make(chan *rasterPass, window)
	for range window {
		passes <- &rasterPass{scale: scale}
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for i, li := range layers {
			select {
			case p.slots <- struct{}{}:
			case <-ctx.Done():
				for _, rest := range layers[i:] {
					r := p.results[rest]
					r.err = ctx.Err()
					close(r.done)
				}
				return
			}
			res := p.results[li]
			p.wg.Add(1)
			go func() {
				defer p.wg.Done()
				defer close(res.done)
				pass := <-passes
				defer func() { passes <- pass }()
				res.buf, res.active, res.err = renderOffscreenLayer(ctx, pass, rev, rev.Layers[li], startOf(li), mode, scale, selectMark, opts, bounds)
			}()
		}
	}()
	return p
}

// wait blocks until layer li is rendered. A nil buffer means the layer has
// no visible pixels.
func (p *offscreenPipeline) wait(li int) (*image.RGBA64, image.Rectangle, error) {
	res := p.results[li]
	<-res.done
	if res.err != nil {
		return nil, image.Rectangle{}, res.err
	}
	return res.buf, res.active, nil
}

// release frees the pipeline slot held by the most recently consumed layer.
func (p *offscreenPipeline) release() {
	<-p.slots
}

// stop cancels outstanding work and waits for every worker to exit.
func (p *offscreenPipeline) stop() {
	p.cancel()
	if p.slots != nil {
		// Unblock the dispatcher if the compositor stopped early.
		go func() {
			for range p.slots {
			}
		}()
	}
	p.wg.Wait()
	if p.slots != nil {
		close(p.slots)
	}
}

// renderOffscreenLayer draws one layer's selected marks into a pooled buffer
// and applies standardized post-processing when the layer does not depend on
// the live underneath buffer (layers with LineartTint or EffectLightWrap defer
// post-processing to the sequential compositor loop in render.go).
// It returns nil when nothing is visible, otherwise the buffer and tight bounds.
func renderOffscreenLayer(ctx context.Context, pass *rasterPass, rev Revision, layer Layer, start int, mode string, scale int,
	selectMark func(Layer, int) bool, opts layerRenderOptions, bounds image.Rectangle) (*image.RGBA64, image.Rectangle, error) {
	prevCS := pass.colorSpace
	if mode != "lineart" {
		pass.colorSpace = rev.effectiveColorSpace(layer)
	} else {
		pass.colorSpace = ""
	}
	defer func() { pass.colorSpace = prevCS }()

	var layerBuf *image.RGBA64
	index := start
	for _, mark := range layer.Marks {
		op := rev.Frozen[index]
		selected := selectMark(layer, index)
		index++
		if !selected || !rev.drawsInMode(mark, mode) {
			continue
		}
		if mode == "lineart" && mark.Stage != Lineart {
			op.Color = "#fffcf3"
			op.Gradient = nil
			op.Pattern = nil
			op.BlendMode = ""
			op.BlurRadius = 0
			op.Texture = nil
			op.Mask = nil
			op.ColorAdjust = nil
			op.Effects = nil
		}
		if layerBuf == nil {
			layerBuf = getRGBA64(bounds)
		}
		if err := pass.drawOperation(ctx, layerBuf, op); err != nil {
			putRGBA64(layerBuf, layerBuf.Rect)
			return nil, image.Rectangle{}, fmt.Errorf("operation %q: %w", op.ID, err)
		}
	}
	if layerBuf == nil {
		return nil, image.Rectangle{}, nil
	}
	active := rgba64AlphaBounds(layerBuf)
	if opts.applyLayerEffects && mode != "lineart" && !active.Empty() && !layer.needsUnderneath() {
		var err error
		var pooled bool
		layerBuf, active, pooled, err = applyBufferPostProcessingWithUnderneath(
			ctx, layerBuf, active, true,
			layer.BlurRadius, layer.Texture, layer.ColorAdjust,
			layer.LineartTint, layer.Symmetry, layer.Warp,
			layer.Mask, layer.Effects, nil, rev.Width, rev.Height, scale,
		)
		if err != nil {
			if pooled {
				putRGBA64(layerBuf, layerBuf.Rect)
			}
			return nil, image.Rectangle{}, err
		}
		if active.Empty() {
			if pooled {
				putRGBA64(layerBuf, layerBuf.Rect)
			}
			return nil, image.Rectangle{}, nil
		}
	}
	if active.Empty() {
		putRGBA64(layerBuf, image.Rectangle{})
		return nil, image.Rectangle{}, nil
	}
	return layerBuf, active, nil
}
