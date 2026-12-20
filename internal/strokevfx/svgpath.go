package strokevfx

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	defaultSVGMaxSegLen = 4.0
	maxSubdivPerSegment = 10000
)

// SampleSVGPathD parses an SVG path "d" attribute and deterministically samples
// all subpaths into polylines whose segment lengths do not exceed maxSegLen.
// Supported commands: M/m, L/l, H/h, V/v, Q/q, T/t, C/c, S/s, Z/z.
// Returns the sampled subpaths, a parallel closed-contour slice, and any parse error.
func SampleSVGPathD(d string, maxSegLen float64) ([][][2]float64, []bool, error) {
	if maxSegLen <= 0 {
		maxSegLen = defaultSVGMaxSegLen
	}
	p := &svgPathParser{src: d}
	p.skipSep()
	if p.eof() {
		return nil, nil, nil
	}

	var subpaths [][][2]float64
	var closedFlags []bool

	var curSub [][2]float64
	var curClosed bool
	var hasSub bool

	var cur [2]float64
	var subStart [2]float64
	var lastQuadCtrl [2]float64
	var lastCubicCtrl [2]float64
	var prevCmd byte

	flushSub := func() {
		if hasSub && len(curSub) > 0 {
			subpaths = append(subpaths, curSub)
			closedFlags = append(closedFlags, curClosed)
		}
		curSub = nil
		curClosed = false
		hasSub = false
	}

	var cmd byte
	for {
		p.skipSep()
		if p.eof() {
			break
		}

		if isSVGCommand(p.peek()) {
			cmd = p.src[p.pos]
			p.pos++
		} else if cmd == 0 {
			return nil, nil, fmt.Errorf("strokevfx: SVG path missing initial command at offset %d", p.pos)
		} else {
			// Implicit command repetition per SVG spec.
			switch cmd {
			case 'M':
				cmd = 'L'
			case 'm':
				cmd = 'l'
			case 'Z', 'z':
				return nil, nil, fmt.Errorf("strokevfx: unexpected coordinate after %c at offset %d", cmd, p.pos)
			}
		}

		switch cmd {
		case 'M', 'm':
			x, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			if cmd == 'm' && (hasSub || prevCmd != 0) {
				x += cur[0]
				y += cur[1]
			}
			flushSub()
			cur = [2]float64{x, y}
			subStart = cur
			curSub = [][2]float64{cur}
			curClosed = false
			hasSub = true
			prevCmd = cmd

		case 'L', 'l':
			if !hasSub {
				return nil, nil, fmt.Errorf("strokevfx: command %c before MoveTo", cmd)
			}
			x, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			if cmd == 'l' {
				x += cur[0]
				y += cur[1]
			}
			target := [2]float64{x, y}
			curSub = appendSampledLine(curSub, cur, target, maxSegLen)
			cur = target
			prevCmd = cmd

		case 'H', 'h':
			if !hasSub {
				return nil, nil, fmt.Errorf("strokevfx: command %c before MoveTo", cmd)
			}
			x, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			if cmd == 'h' {
				x += cur[0]
			}
			target := [2]float64{x, cur[1]}
			curSub = appendSampledLine(curSub, cur, target, maxSegLen)
			cur = target
			prevCmd = cmd

		case 'V', 'v':
			if !hasSub {
				return nil, nil, fmt.Errorf("strokevfx: command %c before MoveTo", cmd)
			}
			y, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			if cmd == 'v' {
				y += cur[1]
			}
			target := [2]float64{cur[0], y}
			curSub = appendSampledLine(curSub, cur, target, maxSegLen)
			cur = target
			prevCmd = cmd

		case 'Q', 'q':
			if !hasSub {
				return nil, nil, fmt.Errorf("strokevfx: command %c before MoveTo", cmd)
			}
			x1, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y1, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			x2, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y2, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			if cmd == 'q' {
				x1 += cur[0]
				y1 += cur[1]
				x2 += cur[0]
				y2 += cur[1]
			}
			p1 := [2]float64{x1, y1}
			p2 := [2]float64{x2, y2}
			curSub = appendSampledQuad(curSub, cur, p1, p2, maxSegLen)
			lastQuadCtrl = p1
			cur = p2
			prevCmd = cmd

		case 'T', 't':
			if !hasSub {
				return nil, nil, fmt.Errorf("strokevfx: command %c before MoveTo", cmd)
			}
			x2, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y2, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			if cmd == 't' {
				x2 += cur[0]
				y2 += cur[1]
			}
			p1 := cur
			if prevCmd == 'Q' || prevCmd == 'q' || prevCmd == 'T' || prevCmd == 't' {
				p1 = [2]float64{2*cur[0] - lastQuadCtrl[0], 2*cur[1] - lastQuadCtrl[1]}
			}
			p2 := [2]float64{x2, y2}
			curSub = appendSampledQuad(curSub, cur, p1, p2, maxSegLen)
			lastQuadCtrl = p1
			cur = p2
			prevCmd = cmd

		case 'C', 'c':
			if !hasSub {
				return nil, nil, fmt.Errorf("strokevfx: command %c before MoveTo", cmd)
			}
			x1, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y1, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			x2, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y2, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			x3, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y3, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			if cmd == 'c' {
				x1 += cur[0]
				y1 += cur[1]
				x2 += cur[0]
				y2 += cur[1]
				x3 += cur[0]
				y3 += cur[1]
			}
			p1 := [2]float64{x1, y1}
			p2 := [2]float64{x2, y2}
			p3 := [2]float64{x3, y3}
			curSub = appendSampledCubic(curSub, cur, p1, p2, p3, maxSegLen)
			lastCubicCtrl = p2
			cur = p3
			prevCmd = cmd

		case 'S', 's':
			if !hasSub {
				return nil, nil, fmt.Errorf("strokevfx: command %c before MoveTo", cmd)
			}
			x2, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y2, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			x3, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			y3, err := p.readNumber()
			if err != nil {
				return nil, nil, err
			}
			if cmd == 's' {
				x2 += cur[0]
				y2 += cur[1]
				x3 += cur[0]
				y3 += cur[1]
			}
			p1 := cur
			if prevCmd == 'C' || prevCmd == 'c' || prevCmd == 'S' || prevCmd == 's' {
				p1 = [2]float64{2*cur[0] - lastCubicCtrl[0], 2*cur[1] - lastCubicCtrl[1]}
			}
			p2 := [2]float64{x2, y2}
			p3 := [2]float64{x3, y3}
			curSub = appendSampledCubic(curSub, cur, p1, p2, p3, maxSegLen)
			lastCubicCtrl = p2
			cur = p3
			prevCmd = cmd

		case 'Z', 'z':
			if hasSub {
				if dist2D(cur, subStart) > 1e-9 {
					curSub = appendSampledLine(curSub, cur, subStart, maxSegLen)
				}
				cur = subStart
				curClosed = true
				flushSub()
			}
			prevCmd = cmd

		default:
			return nil, nil, fmt.Errorf("strokevfx: unsupported SVG path command %q at offset %d", cmd, p.pos)
		}
	}

	flushSub()
	return subpaths, closedFlags, nil
}

func appendSampledLine(dst [][2]float64, p0, p1 [2]float64, maxSegLen float64) [][2]float64 {
	segLen := dist2D(p0, p1)
	if segLen <= 1e-12 {
		return dst
	}
	steps := int(math.Ceil(segLen / maxSegLen))
	if steps < 1 {
		steps = 1
	}
	if steps > maxSubdivPerSegment {
		steps = maxSubdivPerSegment
	}
	for k := 1; k <= steps; k++ {
		t := float64(k) / float64(steps)
		dst = append(dst, [2]float64{
			p0[0] + (p1[0]-p0[0])*t,
			p0[1] + (p1[1]-p0[1])*t,
		})
	}
	return dst
}

func appendSampledQuad(dst [][2]float64, p0, p1, p2 [2]float64, maxSegLen float64) [][2]float64 {
	d01 := dist2D(p0, p1)
	d12 := dist2D(p1, p2)
	maxDeriv := 2.0 * math.Max(d01, d12)
	if maxDeriv <= 1e-12 {
		return dst
	}
	steps := int(math.Ceil(maxDeriv / maxSegLen))
	if steps < 2 {
		steps = 2
	}
	if steps > maxSubdivPerSegment {
		steps = maxSubdivPerSegment
	}
	for k := 1; k <= steps; k++ {
		t := float64(k) / float64(steps)
		mt := 1.0 - t
		x := mt*mt*p0[0] + 2*mt*t*p1[0] + t*t*p2[0]
		y := mt*mt*p0[1] + 2*mt*t*p1[1] + t*t*p2[1]
		dst = append(dst, [2]float64{x, y})
	}
	return dst
}

func appendSampledCubic(dst [][2]float64, p0, p1, p2, p3 [2]float64, maxSegLen float64) [][2]float64 {
	d01 := dist2D(p0, p1)
	d12 := dist2D(p1, p2)
	d23 := dist2D(p2, p3)
	maxDeriv := 3.0 * math.Max(d01, math.Max(d12, d23))
	if maxDeriv <= 1e-12 {
		return dst
	}
	steps := int(math.Ceil(maxDeriv / maxSegLen))
	if steps < 2 {
		steps = 2
	}
	if steps > maxSubdivPerSegment {
		steps = maxSubdivPerSegment
	}
	for k := 1; k <= steps; k++ {
		t := float64(k) / float64(steps)
		mt := 1.0 - t
		mt2 := mt * mt
		t2 := t * t
		x := mt2*mt*p0[0] + 3*mt2*t*p1[0] + 3*mt*t2*p2[0] + t2*t*p3[0]
		y := mt2*mt*p0[1] + 3*mt2*t*p1[1] + 3*mt*t2*p2[1] + t2*t*p3[1]
		dst = append(dst, [2]float64{x, y})
	}
	return dst
}

// SerializePolylinesToSVGPathD serializes sampled subpaths (and optional per-subpath
// closed flags) back into a compact, deterministic SVG path "d" string.
func SerializePolylinesToSVGPathD(subpaths [][][2]float64, closed []bool) string {
	if len(subpaths) == 0 {
		return ""
	}
	var b strings.Builder
	wroteAny := false

	for idx, pts := range subpaths {
		if len(pts) == 0 {
			continue
		}
		isClosed := idx < len(closed) && closed[idx]
		if wroteAny {
			b.WriteByte(' ')
		}
		wroteAny = true

		b.WriteString("M ")
		b.WriteString(formatSVGNum(pts[0][0]))
		b.WriteByte(' ')
		b.WriteString(formatSVGNum(pts[0][1]))

		limit := len(pts)
		// Omit a redundant final vertex that duplicates pts[0] before Z.
		if isClosed && limit > 1 && dist2D(pts[0], pts[limit-1]) <= 1e-9 {
			limit--
		}
		for i := 1; i < limit; i++ {
			b.WriteString(" L ")
			b.WriteString(formatSVGNum(pts[i][0]))
			b.WriteByte(' ')
			b.WriteString(formatSVGNum(pts[i][1]))
		}
		if isClosed {
			b.WriteString(" Z")
		}
	}
	return b.String()
}

func formatSVGNum(v float64) string {
	// Round to 6 decimal places for deterministic, clean output.
	r := math.Round(v*1e6) / 1e6
	if r == 0 {
		r = 0 // normalize -0 to 0
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}

type svgPathParser struct {
	src string
	pos int
}

func (p *svgPathParser) eof() bool {
	return p.pos >= len(p.src)
}

func (p *svgPathParser) peek() byte {
	return p.src[p.pos]
}

func (p *svgPathParser) skipSep() {
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',' {
			p.pos++
		} else {
			break
		}
	}
}

func isSVGCommand(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

func (p *svgPathParser) readNumber() (float64, error) {
	p.skipSep()
	if p.eof() {
		return 0, fmt.Errorf("strokevfx: unexpected end of SVG path while reading number")
	}
	start := p.pos

	// Optional sign
	if p.src[p.pos] == '+' || p.src[p.pos] == '-' {
		p.pos++
	}

	digits := 0
	for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
		p.pos++
		digits++
	}

	// Optional fractional part
	if p.pos < len(p.src) && p.src[p.pos] == '.' {
		p.pos++
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
			digits++
		}
	}

	if digits == 0 {
		return 0, fmt.Errorf("strokevfx: invalid number in SVG path at offset %d", start)
	}

	// Optional exponent
	if p.pos < len(p.src) && (p.src[p.pos] == 'e' || p.src[p.pos] == 'E') {
		expPos := p.pos
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '+' || p.src[p.pos] == '-') {
			p.pos++
		}
		expDigits := 0
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
			expDigits++
		}
		if expDigits == 0 {
			// Rewind if 'e'/'E' was not actually a valid exponent.
			p.pos = expPos
		}
	}

	v, err := strconv.ParseFloat(p.src[start:p.pos], 64)
	if err != nil {
		return 0, fmt.Errorf("strokevfx: parse number %q at offset %d: %w", p.src[start:p.pos], start, err)
	}
	return v, nil
}
