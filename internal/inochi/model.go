// Package inochi drives the official Inochi2D renderer over private pipes.
package inochi

import (
	"crypto/sha256"
	"dezirobroso/internal/petmotion"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
)

type Pair [2]float32
type Parameter struct {
	ID       uint32      `json:"uuid"`
	Name     string      `json:"name"`
	Min      Pair        `json:"min"`
	Max      Pair        `json:"max"`
	Defaults Pair        `json:"defaults"`
	Axes     [][]float32 `json:"axis_points,omitempty"`
	Dual     bool        `json:"is_vec2"`
}
type Model struct {
	extensionNames  []string
	HitParts        map[uint32]string `json:"-"`
	ControlsHash    string            `json:"-"`
	Anchors         *Constraints      `json:"-"`
	DesktopRoles    map[string]string `json:"-"`
	Actions         *petmotion.Player `json:"-"`
	Backend         Backend           `json:"-"`
	RuntimeProfile  RuntimeProfile    `json:"-"`
	NijiliveReasons []string          `json:"-"`
	Meta            struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"meta"`
	Parameters []Parameter `json:"param"`
	Hash       string      `json:"model_sha256"`
	Bindings   []Binding   `json:"bindings,omitempty"`
	data       []byte
	index      map[string]int
}

func Open(path string) (*Model, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 20 || info.Size() > 512<<20 {
		return nil, errors.New("invalid INP file size (max 512 MiB)")
	}
	data := make([]byte, int(info.Size()))
	if _, err = io.ReadFull(f, data); err != nil {
		return nil, err
	}
	return Decode(data)
}

func sections(data []byte) (int, error) {
	if len(data) < 20 || len(data) > 512<<20 || string(data[:8]) != "TRNSRTS\x00" {
		return 0, errors.New("invalid Inochi2D signature")
	}
	end := 12 + int(binary.BigEndian.Uint32(data[8:]))
	if end > len(data)-12 || end > 12+64<<20 || string(data[end:end+8]) != "TEX_SECT" {
		return 0, errors.New("invalid INP metadata or texture section")
	}
	n := int(binary.BigEndian.Uint32(data[end+8:]))
	if n > 65536 {
		return 0, errors.New("too many textures")
	}
	pos := end + 12
	for i := 0; i < n; i++ {
		if pos > len(data)-5 {
			return 0, io.ErrUnexpectedEOF
		}
		size := int(binary.BigEndian.Uint32(data[pos:]))
		pos += 5 + size
		if pos > len(data) {
			return 0, io.ErrUnexpectedEOF
		}
	}
	return end, nil
}

// Decode retains the supplied immutable bytes so the preview and reported hash always agree.
func Decode(data []byte) (*Model, error) {
	end, err := sections(data)
	if err != nil {
		return nil, err
	}
	m := &Model{data: data, index: map[string]int{}}
	if err = json.Unmarshal(data[12:end], m); err != nil {
		return nil, err
	}
	capReport, err := ClassifyJSON(data[12:end])
	if err != nil {
		return nil, err
	}
	m.Backend = capReport.Backend
	m.RuntimeProfile = capReport.RuntimeProfile
	m.NijiliveReasons = capReport.NijiliveReasons
	m.Bindings, err = readExtensions(data, end, &m.extensionNames)
	if err != nil {
		return nil, err
	}
	m.Hash = fmt.Sprintf("%x", sha256.Sum256(data))
	ids := map[uint32]bool{}
	for i, p := range m.Parameters {
		if ids[p.ID] {
			return nil, fmt.Errorf("duplicate parameter ID %d", p.ID)
		}
		ids[p.ID] = true
		for k := 0; k < 2; k++ {
			if p.Max[k] < p.Min[k] {
				return nil, fmt.Errorf("inverted parameter range %s", p.Name)
			}
		}
		if _, ok := m.index[p.Name]; ok {
			m.index[p.Name] = -1
		} else {
			m.index[p.Name] = i
		}
	}
	for i, p := range m.Parameters {
		m.index["#"+strconv.FormatUint(uint64(p.ID), 10)] = i
	}
	return m, nil
}
func (m *Model) Lookup(name string) (Parameter, bool) {
	i, ok := m.index[name]
	if !ok || i < 0 {
		return Parameter{}, false
	}
	return m.Parameters[i], true
}

// EffectiveBackend returns the backend required by this model, defaulting to
// stock Inochi2D v0.8.7 when unspecified.
func (m *Model) EffectiveBackend() Backend {
	if m != nil && m.Backend != "" {
		return m.Backend
	}
	return BackendInochi08
}

// Key keeps readable names when unambiguous, falling back to the stable
// identifier when an external model contains repeated labels.
func (m *Model) Key(p Parameter) string {
	if m.index == nil {
		return p.Name
	}
	if q, ok := m.Lookup(p.Name); ok && q.ID == p.ID && p.Name != "" {
		return p.Name
	}
	return "#" + strconv.FormatUint(uint64(p.ID), 10)
}

type Pose map[string]Pair

func (m *Model) Validate(pose Pose) error {
	seen := map[uint32]bool{}
	for key, v := range pose {
		p, ok := m.Lookup(key)
		if !ok || seen[p.ID] {
			return fmt.Errorf("unknown or ambiguous parameter %q, use #UUID", key)
		}
		seen[p.ID] = true
		for k, n := range v {
			if math.IsNaN(float64(n)) || n < p.Min[k] || n > p.Max[k] {
				return fmt.Errorf("%s axis %d outside [%g, %g]", p.Name, k, p.Min[k], p.Max[k])
			}
		}
	}
	return nil
}
