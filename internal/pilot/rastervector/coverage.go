package vector

import "math"

// markSegmentRows conservatively records the rows a line segment between
// heights ay and by can write. The scan converters iterate rows
// [floor(min), ceil(max)) after a float-to-fixed conversion, so one row of
// margin on each side covers every rounding mode. Non-finite coordinates
// disable the optimization for this pass.
func (z *Rasterizer) markSegmentRows(ay, by float32) {
	lo, hi := float64(min(ay, by)), float64(max(ay, by))
	if math.IsNaN(lo) || math.IsNaN(hi) || math.IsInf(lo, 0) || math.IsInf(hi, 0) {
		z.markAllRows()
		return
	}
	limit := float64(z.size.Y) + 2
	lo = math.Max(-2, math.Min(limit, math.Floor(lo)-1))
	hi = math.Max(-2, math.Min(limit, math.Ceil(hi)+1))
	z.markRows(int32(lo), int32(hi))
}

// Coverage16 accumulates the pending contours into row-major coverage. Each
// word holds an unsigned 16-bit sample, identical to Draw with an opaque Src.
// Call once between resets. The returned buffer is read-only and is reused by
// the rasterizer. Rows outside CoverageRows are zero.
func (z *Rasterizer) Coverage16() []uint32 {
	z.accumulateMask()
	mask := z.bufU32[:z.size.X*z.size.Y]
	if !z.useFloatingPointMath {
		for i, sample := range mask[z.covLo*z.size.X : z.covHi*z.size.X] {
			// Pathological fixed-point winding sums can exceed 16 bits.
			// Match opaque Src's uint32 arithmetic in that case.
			if sample > 0xffff {
				mask[z.covLo*z.size.X+i] = uint32(uint16(0xffff * sample / 0xffff))
			}
		}
	}
	return mask
}

// Coverage16EvenOdd accumulates pending contours into row-major 16-bit coverage
// using the even-odd (parity) winding rule. Call once between resets. The
// returned buffer is read-only and reused by the rasterizer. Rows outside
// CoverageRows are zero.
func (z *Rasterizer) Coverage16EvenOdd() []uint32 {
	n := z.size.X * z.size.Y
	// Rows before dirtyLo carry zero input: the running sum stays exactly
	// zero and both parity rules map it to a zero sample.
	lo, hi := z.dirtyLo*z.size.X, z.dirtyHi*z.size.X
	if z.useFloatingPointMath {
		if n > cap(z.bufU32) {
			z.bufU32 = make([]uint32, n)
		} else {
			z.bufU32 = z.bufU32[:n]
		}
		if hi > lo {
			acc := float32(0)
			out := z.bufU32[lo:hi]
			for i, v := range z.bufF32[lo:hi] {
				acc += v
				a := math.Abs(float64(acc))
				a = math.Mod(a, 2.0)
				if a > 1.0 {
					a = 2.0 - a
				}
				out[i] = uint32(almost65536 * float32(a))
			}
		}
		z.finishCoverageRows(lo, hi, n)
		return z.bufU32[:n]
	}

	const (
		one = int2ϕ(1) << (2 * ϕ)
		two = one << 1
	)
	buf := z.bufU32[:n]
	if hi > lo {
		acc := int2ϕ(0)
		seg := buf[lo:hi]
		for i, v := range seg {
			acc += int2ϕ(v)
			a := acc
			if a < 0 {
				a = -a
			}
			a &= two - 1
			if a > one {
				a = two - a
			}
			a >>= 2*ϕ - 16
			if a > 0xffff {
				a = 0xffff
			}
			seg[i] = uint32(a)
		}
	}
	z.finishCoverageRows(lo, hi, n)
	return buf
}
