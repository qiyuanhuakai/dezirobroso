// Package petpack stores a compiled puppet and desktop controls. No archive
// entry is ever extracted to disk by the player.
package petpack

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/petmotion"
	"dezirobroso/internal/pilot"
	"dezirobroso/internal/skeleton"
)

const Profile = "dezirobroso-pet-v1"
const modelLimit = 192 << 20
const manifestLimit = 8 << 20

type Controls struct {
	Anchors     []inochi.Anchor        `json:"anchors,omitempty"`
	Correctives []petmotion.Corrective `json:"correctives,omitempty"`
	Actions     petmotion.Program      `json:"actions,omitempty"`
	Names       map[string]string      `json:"parameters,omitempty"`
	Skeleton    *skeleton.Skeleton     `json:"skeleton,omitempty"`
}
type manifest struct {
	Controls
	Profile string            `json:"profile"`
	Hash    string            `json:"model_sha256"`
	Roles   map[string]string `json:"roles"`
}

func Build(data []byte, roles map[string]string) ([]byte, error) {
	return BuildWithControls(data, roles, Controls{})
}
func BuildWithControls(data []byte, roles map[string]string, c Controls) ([]byte, error) {
	m, err := inochi.Decode(data)
	if err != nil {
		return nil, err
	}
	if err = Configure(m, roles, c); err != nil {
		return nil, err
	}
	meta, err := json.Marshal(manifest{c, Profile, m.Hash, roles})
	if err != nil {
		return nil, err
	}
	if len(data) > modelLimit || len(meta) > manifestLimit {
		return nil, errors.New("desktop pet exceeds package limits")
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, entry := range []struct {
		name string
		data []byte
	}{{"manifest.json", meta}, {"model.inp", data}} {
		f, err := w.CreateHeader(&zip.FileHeader{Name: entry.name, Method: zip.Store})
		if err != nil {
			return nil, err
		}
		if _, err = f.Write(entry.data); err != nil {
			return nil, err
		}
	}
	if err = w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func read(z *zip.Reader, name string, limit int64) ([]byte, error) {
	f, err := z.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("oversized desktop pet entry")
	}
	return data, nil
}

func IsModel(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".inp" || ext == ".inx" || ext == ".dzpet"
}
func Load(path string) (*inochi.Model, error) {
	if strings.EqualFold(filepath.Ext(path), ".dzpet") {
		m, _, err := Open(path)
		return m, err
	}
	return inochi.Open(path)
}
func Open(path string) (*inochi.Model, map[string]string, error) {
	m, roles, _, err := OpenWithControls(path)
	return m, roles, err
}

// OpenWithControls loads a .dzpet package and returns its decoded model,
// desktop parameter roles, and manifest controls (including optional Skeleton).
func OpenWithControls(path string) (*inochi.Model, map[string]string, Controls, error) {
	z, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, Controls{}, err
	}
	defer z.Close()
	if len(z.File) != 2 {
		return nil, nil, Controls{}, errors.New("expected a .dzpet manifest and model")
	}
	meta, err := read(&z.Reader, "manifest.json", manifestLimit)
	if err != nil {
		return nil, nil, Controls{}, err
	}
	var info manifest
	if json.Unmarshal(meta, &info) != nil || info.Profile != Profile {
		return nil, nil, Controls{}, errors.New("invalid desktop pet manifest")
	}
	data, err := read(&z.Reader, "model.inp", modelLimit)
	if err != nil {
		return nil, nil, Controls{}, err
	}
	m, err := inochi.Decode(data)
	if err != nil {
		return nil, nil, Controls{}, err
	}
	if info.Hash != m.Hash {
		return nil, nil, Controls{}, errors.New("desktop pet model hash mismatch")
	}
	if err = Configure(m, info.Roles, info.Controls); err != nil {
		return nil, nil, Controls{}, err
	}
	m.ControlsHash = fmt.Sprintf("%x", sha256.Sum256(meta))
	return m, info.Roles, info.Controls, nil
}
func Configure(m *inochi.Model, roles map[string]string, c Controls) error {
	if c.Skeleton != nil {
		if err := c.Skeleton.Validate(); err != nil {
			return fmt.Errorf("invalid desktop pet skeleton: %w", err)
		}
	}
	for name, role := range roles {
		if _, ok := m.Lookup(name); !ok || role == "" {
			return errors.New("unknown parameter or empty role: " + name)
		}
	}
	params := map[string]petmotion.Range{}
	seen := map[string]bool{}
	for id, name := range c.Names {
		p, ok := m.Lookup(name)
		if !ok || p.Name != name || seen[name] || id == "" || roles[name] == "ClothVertex" {
			return errors.New("invalid desktop target: " + name)
		}
		seen[name] = true
		r := petmotion.Range{Name: name, Dual: p.Dual}
		for k := range 2 {
			r.Min[k] = float64(p.Min[k])
			r.Max[k] = float64(p.Max[k])
			r.Default[k] = float64(p.Defaults[k])
		}
		params[id] = r
		// Skeleton-baked joint parameters carry a generated id, and the
		// actions drive them by the name the bake prints.
		if name != id {
			params[name] = r
		}
	}
	// Joint parameters lowered from a skeleton are not in the plan's control
	// list, but the model carries them and actions may drive them by name.
	for _, p := range m.Parameters {
		if !strings.HasPrefix(p.Name, "Skel::") {
			continue
		}
		r := petmotion.Range{Name: p.Name, Dual: p.Dual}
		for k := range 2 {
			r.Min[k], r.Max[k], r.Default[k] = float64(p.Min[k]), float64(p.Max[k]), float64(p.Defaults[k])
		}
		params[p.Name] = r
	}
	player, err := petmotion.New(c.Actions, params)
	if err != nil {
		return err
	}
	if err = player.Bind(c.Correctives); err != nil {
		return err
	}
	if err = m.BindAnchors(c.Anchors, roles); err != nil {
		return err
	}
	hits := map[uint32]string{}
	for _, a := range c.Actions {
		for _, part := range a.HitParts {
			id := pilot.PartNodeID(part)
			if old, ok := hits[id]; ok && old != part {
				return errors.New("ambiguous hit part")
			}
			hits[id] = part
		}
	}
	if len(hits) > 0 {
		root, e := m.Tree()
		if e != nil {
			return e
		}
		found := map[uint32]bool{}
		for _, node := range root.Flatten() {
			if node.Type == "Part" {
				found[node.ID] = true
			}
		}
		for id, part := range hits {
			if !found[id] {
				return fmt.Errorf("missing hit part %s", part)
			}
		}
	}
	m.HitParts = hits
	m.Actions = player
	m.DesktopRoles = roles
	_, err = m.ClothPlayers(roles)
	return err
}

func FromRig(rig pilot.InochiRig) (map[string]string, Controls) {
	roles := map[string]string{}
	c := Controls{Correctives: rig.Correctives, Actions: rig.Actions, Names: map[string]string{}, Skeleton: rig.Skeleton}
	for _, p := range rig.Parameters {
		if p.PetRole != "" {
			roles[p.Name] = p.PetRole
		}
		if p.ID != "" && p.PetRole != "ClothVertex" {
			c.Names[p.ID] = p.Name
		}
	}
	for _, a := range rig.Attachments {
		c.Anchors = append(c.Anchors, inochi.Anchor{Driver: c.Names[a.Parameter], Source: pilot.PartNodeID(a.Source), Vertices: a.Vertices, Weights: a.Weights})
	}
	return roles, c
}
