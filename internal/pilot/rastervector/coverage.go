package vector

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
