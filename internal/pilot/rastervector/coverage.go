package vector

import "math"

// Coverage16 accumulates the pending contours into row-major coverage. Each
// word holds an unsigned 16-bit sample, identical to Draw with an opaque Src.
// Call once between resets. The returned buffer is read-only and is reused by
// the rasterizer.
func (z *Rasterizer) Coverage16() []uint32 {
	z.accumulateMask()
	mask := z.bufU32[:z.size.X*z.size.Y]
	if !z.useFloatingPointMath {
		for i, sample := range mask {
			// Pathological fixed-point winding sums can exceed 16 bits.
			// Match opaque Src's uint32 arithmetic in that case.
			if sample > 0xffff {
				mask[i] = uint32(uint16(0xffff * sample / 0xffff))
			}
		}
	}
	return mask
}

// Coverage16EvenOdd accumulates pending contours into row-major 16-bit coverage
// using the even-odd (parity) winding rule. Call once between resets. The
// returned buffer is read-only and reused by the rasterizer.
func (z *Rasterizer) Coverage16EvenOdd() []uint32 {
	n := z.size.X * z.size.Y
	if z.useFloatingPointMath {
		if n > cap(z.bufU32) {
			z.bufU32 = make([]uint32, n)
		} else {
			z.bufU32 = z.bufU32[:n]
		}
		acc := float32(0)
		for i, v := range z.bufF32[:n] {
			acc += v
			a := math.Abs(float64(acc))
			a = math.Mod(a, 2.0)
			if a > 1.0 {
				a = 2.0 - a
			}
			z.bufU32[i] = uint32(almost65536 * float32(a))
		}
		return z.bufU32[:n]
	}

	const (
		one = int2ϕ(1) << (2 * ϕ)
		two = one << 1
	)
	buf := z.bufU32[:n]
	acc := int2ϕ(0)
	for i, v := range buf {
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
		buf[i] = uint32(a)
	}
	return buf
}
