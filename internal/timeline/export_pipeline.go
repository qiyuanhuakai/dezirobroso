package timeline

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
)

// exportPipelineDepth is how many rendered frames may queue ahead of the FFmpeg
// stdin writer. 0 selects the legacy synchronous render->write loop (kept for
// benchmarks and as a reference implementation in tests).
var exportPipelineDepth = 3

// frameJob produces the raw RGBA frames of one export, in order.
type frameJob struct {
	total     int
	frameSize int
	// reuse reports whether frame i repeats the previously rendered frame (the
	// hold-frame optimization). It is called exactly once per frame, in order,
	// and only after at least one frame has been rendered.
	reuse func(i int) bool
	// render fills dst (len frameSize) with frame i. dst may hold stale bytes.
	render func(ctx context.Context, i int, dst []byte) error
}

// frameWriteError marks a failure writing to the encoder (as opposed to a
// rendering failure), so "auto" hardware encoding can fall back to libx264.
type frameWriteError struct {
	frame int
	err   error
}

func (e *frameWriteError) Error() string {
	return fmt.Sprintf("E_IO: write frame %d to ffmpeg: %v", e.frame, e.err)
}

func (e *frameWriteError) Unwrap() error { return e.err }

// pooledFrame is a reusable frame buffer shared by reference between the
// renderer (which may re-send it for hold frames) and the writer.
type pooledFrame struct {
	data []byte
	refs atomic.Int32
}

// framePool hands out at most max buffers; the renderer blocks once all of them
// are in flight, which bounds memory to max frames (e.g. 5 x 33 MB at 4K).
type framePool struct {
	size      int
	max       int
	allocated int // touched only by the renderer goroutine
	free      chan *pooledFrame
}

func newFramePool(size, maxFrames int) *framePool {
	return &framePool{size: size, max: maxFrames, free: make(chan *pooledFrame, maxFrames)}
}

func (p *framePool) get(ctx context.Context) (*pooledFrame, error) {
	var f *pooledFrame
	select {
	case f = <-p.free:
	default:
		if p.allocated < p.max {
			p.allocated++
			f = &pooledFrame{data: make([]byte, p.size)}
		} else {
			select {
			case f = <-p.free:
			case <-ctx.Done():
				return nil, context.Cause(ctx)
			}
		}
	}
	f.refs.Store(1)
	return f, nil
}

// release drops one reference; the last one returns the buffer to the pool.
// free has capacity max, so this never blocks.
func (p *framePool) release(f *pooledFrame) {
	if f.refs.Add(-1) == 0 {
		p.free <- f
	}
}

type queuedFrame struct {
	index int
	frame *pooledFrame
}

// pipeFrames renders job's frames and streams them to w. With depth > 0,
// rendering runs on the calling goroutine while a dedicated writer goroutine
// drains a bounded queue into w, so FFmpeg's stdin back-pressure no longer
// stalls the renderer and vice versa. Frame bytes and order are identical to
// the synchronous loop. A write error cancels rendering; ctx cancellation stops
// both sides; the writer goroutine has always exited when pipeFrames returns.
// onProgress (if set) is called from the writer goroutine after each frame
// has been handed to w.
func pipeFrames(ctx context.Context, job frameJob, w io.Writer, depth int, onProgress func(frame, total int)) error {
	if depth <= 0 {
		return pipeFramesSync(ctx, job, w, onProgress)
	}
	pctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	pool := newFramePool(job.frameSize, depth+2) // queue + one being written + one being rendered
	queue := make(chan queuedFrame, depth)
	var writeErr error
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for q := range queue {
			if writeErr == nil && pctx.Err() == nil {
				if _, err := w.Write(q.frame.data); err != nil {
					writeErr = &frameWriteError{frame: q.index, err: err}
					cancel(writeErr)
				} else if onProgress != nil {
					onProgress(q.index+1, job.total)
				}
			}
			pool.release(q.frame)
		}
	}()

	var cur *pooledFrame // last rendered frame; the renderer holds one reference
	var renderErr error
	for i := range job.total {
		if err := pctx.Err(); err != nil {
			renderErr = context.Cause(pctx)
			break
		}
		if cur == nil || !job.reuse(i) {
			f, err := pool.get(pctx)
			if err != nil {
				renderErr = err
				break
			}
			if err := job.render(pctx, i, f.data); err != nil {
				pool.release(f)
				renderErr = err
				break
			}
			if cur != nil {
				pool.release(cur)
			}
			cur = f
		}
		cur.refs.Add(1) // the writer's reference
		select {
		case queue <- queuedFrame{index: i, frame: cur}:
		case <-pctx.Done():
			cur.refs.Add(-1)
			renderErr = context.Cause(pctx)
		}
		if renderErr != nil {
			break
		}
	}
	close(queue)
	<-writerDone
	if cur != nil {
		pool.release(cur)
	}
	if writeErr == nil && renderErr == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err // caller cancellation wins over the broken pipe it caused
	}
	if writeErr != nil {
		return writeErr
	}
	return renderErr
}

// pipeFramesSync is the original v0.4.1 loop: render, then block on the write.
func pipeFramesSync(ctx context.Context, job frameJob, w io.Writer, onProgress func(frame, total int)) error {
	buf := make([]byte, job.frameSize)
	hasBuf := false
	for i := range job.total {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !hasBuf || !job.reuse(i) {
			if err := job.render(ctx, i, buf); err != nil {
				return err
			}
			hasBuf = true
		}
		if _, err := w.Write(buf); err != nil {
			return &frameWriteError{frame: i, err: err}
		}
		if onProgress != nil {
			onProgress(i+1, job.total)
		}
	}
	return nil
}

// isEncoderFailure reports whether a stream error came from the encoder side.
func isEncoderFailure(err error) bool {
	var we *frameWriteError
	return errors.As(err, &we)
}

// compositeParallelMinPixels is the frame size above which matte compositing is
// split across row bands (below it goroutine overhead dominates).
const compositeParallelMinPixels = 512 * 512

// compositeOverMatteParallel is compositeOverMatte split into row bands; output
// is byte-identical because every pixel is computed independently.
func compositeOverMatteParallel(dst []byte, src *image.NRGBA, matte [3]uint8) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	workers := min(runtime.GOMAXPROCS(0), h/64, 16)
	if w*h < compositeParallelMinPixels || workers < 2 {
		compositeOverMatte(dst, src, matte)
		return
	}
	var wg sync.WaitGroup
	rowsPer := (h + workers - 1) / workers
	for y0 := 0; y0 < h; y0 += rowsPer {
		y1 := min(y0+rowsPer, h)
		band := src.SubImage(image.Rect(b.Min.X, b.Min.Y+y0, b.Max.X, b.Min.Y+y1)).(*image.NRGBA)
		wg.Add(1)
		go func() {
			defer wg.Done()
			compositeOverMatte(dst[y0*w*4:y1*w*4], band, matte)
		}()
	}
	wg.Wait()
}
