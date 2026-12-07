package pet

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"sync"
	"time"

	"dezirobroso/internal/inochi"
)

// Receiver only accepts local UDP traffic. Each input expires independently,
// so a live lip tracker cannot keep the last disconnected head pose alive.
type Receiver struct {
	conn   *net.UDPConn
	mu     sync.Mutex
	model  *inochi.Model
	latest map[string]liveValue
}
type liveValue struct {
	v       inochi.Pair
	updated time.Time
}

func Listen(model *inochi.Model, port int) (*Receiver, error) {
	return listen(model, port, false)
}

func listen(model *inochi.Model, port int, camera bool) (*Receiver, error) {
	if port < 0 || port > 65535 || len(model.Bindings) == 0 {
		return nil, fmt.Errorf("expected a local UDP port and a model with Session bindings")
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		return nil, err
	}
	r := &Receiver{conn: c, model: model, latest: map[string]liveValue{}}
	go func() {
		buf := make([]byte, 65536)
		for {
			n, _, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if camera {
				r.ingestFace(buf[:n], time.Now())
			} else {
				r.ingest(buf[:n], time.Now())
			}
		}
	}()
	return r, nil
}
func (r *Receiver) Close() error { return r.conn.Close() }

func oscString(b []byte) (string, []byte) {
	i := bytes.IndexByte(b, 0)
	if i < 0 || i > 256 || (i+4)&^3 > len(b) {
		return "", nil
	}
	return string(b[:i]), b[(i+4)&^3:]
}

func parseOSC(b []byte, depth int, s *inochi.Sample) {
	if depth > 8 || len(b)%4 != 0 {
		return
	}
	addr, b := oscString(b)
	if addr == "#bundle" {
		if len(b) < 8 {
			return
		}
		for b = b[8:]; len(b) >= 4; {
			size := int(binary.BigEndian.Uint32(b))
			b = b[4:]
			if size <= 0 || size > len(b) {
				return
			}
			parseOSC(b[:size], depth+1, s)
			b = b[size:]
		}
		return
	}
	tags, b := oscString(b)
	value := func(i int) float64 { return float64(math.Float32frombits(binary.BigEndian.Uint32(b[4*i:]))) }
	switch {
	case addr == "/VMC/Ext/Blend/Val" && tags == ",sf":
		var name string
		name, b = oscString(b)
		if name != "" && len(b) == 4 && math.Abs(value(0)) <= 1e4 {
			s.Weights[name] = float32(value(0))
		}
	case addr == "/VMC/Ext/Bone/Pos" && tags == ",sfffffff":
		var bone string
		bone, b = oscString(b)
		if bone != "Head" || len(b) != 28 {
			return
		}
		x, y, z, w := -value(5), value(3), -value(4), value(6)
		s.Angles = headAngles(x, y, z, w)
	case addr == "/dezirobroso/lip" && tags == ",f" && len(b) == 4:
		if v := value(0); v >= 0 && v <= 1 {
			s.Weights["jawOpen"] = float32(v)
		}
	}
}
func (r *Receiver) ingest(packet []byte, now time.Time) {
	s := inochi.Sample{Weights: map[string]float32{}}
	parseOSC(packet, 0, &s)
	r.applySample(s, now)
}
func (r *Receiver) applySample(s inochi.Sample, now time.Time) {
	if len(s.Weights)+len(s.Angles) == 0 {
		return
	}
	frames, err := r.model.Poses(inochi.Timeline{FPS: 60, Frames: []inochi.Sample{s}})
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	reserveGaze(r.model, s, frames[0])
	for name, v := range frames[0] {
		r.latest[name] = liveValue{v, now}
	}
}

func (r *Receiver) mix(pose inochi.Pose, roles map[string]string, now time.Time, rest float64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for name, item := range r.latest {
		age := now.Sub(item.updated).Seconds()
		if age >= .55 {
			delete(r.latest, name)
			continue
		}
		if roles[name] == "ClothVertex" {
			continue
		}
		w := float32((1 - smooth((age-.25)/.3)) * (1 - rest))
		v, ok := pose[name]
		if !ok {
			p, _ := r.model.Lookup(name)
			v = p.Defaults
		}
		for i := range v {
			v[i] = v[i]*(1-w) + item.v[i]*w
		}
		pose[name] = v
	}
}

func headAngles(x, y, z, w float64) []float32 {
	norm := x*x + y*y + z*z + w*w
	if !(norm > 1e-10 && norm < 1e10) {
		return nil
	}
	deg := func(a float64) float32 { return float32(a * 180 / math.Pi) }
	return []float32{deg(math.Atan2(2*(w*x+y*z), norm-2*(x*x+y*y))), deg(math.Asin(max(-1, min(1, 2*(w*y-z*x)/norm)))), deg(math.Atan2(2*(w*z+x*y), norm-2*(y*y+z*z)))}
}
