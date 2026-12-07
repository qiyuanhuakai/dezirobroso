package inochi

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

type Binding struct {
	Name    string `json:"name"`
	Source  string `json:"sourceName"`
	Kind    string `json:"sourceType"`
	Type    string `json:"bindingType"`
	ID      uint32 `json:"param"`
	In      Pair   `json:"inRange"`
	Out     Pair   `json:"outRange"`
	Inverse bool   `json:"inverse"`
	Dampen  int    `json:"dampenLevel"`
}

func readExtensions(data []byte, end int, names *[]string) ([]Binding, error) {
	n := int(binary.BigEndian.Uint32(data[end+8:]))
	pos := end + 12
	for i := 0; i < n; i++ {
		pos += 5 + int(binary.BigEndian.Uint32(data[pos:]))
	}
	if len(data) == pos {
		return nil, nil
	}
	if len(data)-pos < 12 || string(data[pos:pos+8]) != "EXT_SECT" {
		return nil, errors.New("invalid extension section")
	}
	count := binary.BigEndian.Uint32(data[pos+8:])
	if count > 65536 {
		return nil, errors.New("too many INP extensions")
	}
	var bindings []Binding
	seen := map[string]bool{}
	pos += 12
	read := func() ([]byte, error) {
		if len(data)-pos < 4 {
			return nil, io.ErrUnexpectedEOF
		}
		n := int(binary.BigEndian.Uint32(data[pos:]))
		pos += 4
		if len(data)-pos < n {
			return nil, io.ErrUnexpectedEOF
		}
		pos += n
		return data[pos-n : pos], nil
	}
	for i := uint32(0); i < count; i++ {
		k, e := read()
		if e != nil {
			return nil, e
		}
		v, e := read()
		if e != nil {
			return nil, e
		}
		if seen[string(k)] {
			return nil, fmt.Errorf("duplicate INP extension %q", k)
		}
		seen[string(k)] = true
		if names != nil {
			*names = append(*names, string(k))
		}
		if string(k) == "com.inochi2d.inochi-session.bindings" {
			if err := json.Unmarshal(v, &bindings); err != nil {
				return nil, err
			}
		}
	}
	if pos != len(data) {
		return nil, errors.New("unexpected data after INP extensions")
	}
	return bindings, nil
}

type Sample struct {
	Angles  []float32          `json:"angles,omitempty"`
	Weights map[string]float32 `json:"weights,omitempty"`
	Pose    Pose               `json:"pose,omitempty"`
}
type Timeline struct {
	FPS    float32  `json:"fps"`
	Frames []Sample `json:"frames"`
	Hash   string   `json:"-"`
}

func ReadTimeline(path string) (Timeline, error) {
	var t Timeline
	f, err := os.Open(path)
	if err != nil {
		return t, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 64<<20+1))
	if err != nil {
		return t, err
	}
	if len(data) > 64<<20 {
		return t, errors.New("timeline exceeds 64 MiB")
	}
	if err = json.Unmarshal(data, &t); err != nil {
		return t, err
	}
	t.Hash = fmt.Sprintf("%x", sha256.Sum256(data))
	if t.FPS < 4 || t.FPS > 240 || len(t.Frames) < 1 || len(t.Frames) > 216000 {
		return t, errors.New("invalid timeline: expected 4–240 fps and 1–216000 frames")
	}
	return t, nil
}
func (b Binding) source(s Sample) (float32, bool) {
	if b.Kind == "Blendshape" {
		v, ok := s.Weights[b.Source]
		return v, ok
	}
	if b.Source == "Head" && len(s.Angles) == 3 {
		switch b.Kind {
		case "BoneRotRoll":
			return s.Angles[0], true
		case "BoneRotPitch":
			return s.Angles[1], true
		case "BoneRotYaw":
			return s.Angles[2], true
		}
	}
	if b.Kind == "BoneRotRoll" {
		switch b.Source {
		case "Chest":
			v, ok := s.Weights["chestLean"]
			return v * 14, ok
		case "LeftShoulder":
			v, ok := s.Weights["shoulderLeft"]
			return v * 18, ok
		case "RightShoulder":
			v, ok := s.Weights["shoulderRight"]
			return v * 18, ok
		}
	}
	return 0, false
}
func (m *Model) Poses(t Timeline) ([]Pose, error) {
	poses := make([]Pose, len(t.Frames))
	names := map[uint32]string{}
	for _, p := range m.Parameters {
		names[p.ID] = m.Key(p)
	}
	for i, s := range t.Frames {
		if len(s.Angles) != 0 && len(s.Angles) != 3 {
			return nil, fmt.Errorf("invalid angles at frame %d", i+1)
		}
		pose := Pose{}
		for _, b := range m.Bindings {
			name, ok := names[b.ID]
			if !ok || b.Type != "RatioBinding" || b.In[0] == b.In[1] {
				continue
			}
			v, ok := b.source(s)
			if !ok {
				continue
			}
			ratio := max(float32(0), min(float32(1), (v-b.In[0])/(b.In[1]-b.In[0])))
			if b.Inverse {
				ratio = 1 - ratio
			}
			p, _ := m.Lookup(name)
			x := b.Out[0] + ratio*(b.Out[1]-b.Out[0])
			if i > 0 && b.Dampen > 0 {
				if prev, ok := poses[i-1][name]; ok {
					alpha := float32(1 - math.Exp(-60/(float64(t.FPS)*float64(b.Dampen))))
					x = prev[0] + alpha*(x-prev[0])
				}
			}
			pose[name] = Pair{max(p.Min[0], min(p.Max[0], x)), p.Defaults[1]}
		}
		if len(pose) == 0 && s.Pose == nil {
			return nil, fmt.Errorf("frame %d has no matching Session inputs or explicit pose", i+1)
		}
		for k, v := range s.Pose {
			pose[k] = v
		}
		if err := m.Validate(pose); err != nil {
			return nil, fmt.Errorf("frame %d: %w", i+1, err)
		}
		poses[i] = pose
	}
	return poses, nil
}
