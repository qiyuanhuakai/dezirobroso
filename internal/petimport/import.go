// Package petimport wraps a trusted INP or compatible Creator INX without
// rewriting its texture atlas, key shapes, metadata or extension data.
package petimport

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pet"
	"dezirobroso/internal/petpack"
)

type Report map[string]any

func Import(ctx context.Context, input, rolesPath, out string) (Report, error) {
	roles := map[string]string{}
	if rolesPath != "" {
		file, e := os.Open(rolesPath)
		if e != nil {
			return nil, e
		}
		defer file.Close()
		raw, e := io.ReadAll(io.LimitReader(file, 1<<20+1))
		if e != nil {
			return nil, e
		}
		if len(raw) > 1<<20 || json.Unmarshal(raw, &roles) != nil || roles == nil {
			return nil, errors.New("invalid role map")
		}
	}
	return ImportMapped(ctx, input, out, roles, "")
}

// ImportMapped checks the selected file against the frame shown in the studio.
func ImportMapped(ctx context.Context, input, out string, roles map[string]string, expectedHash string) (Report, error) {
	ext := strings.ToLower(filepath.Ext(input))
	if (ext != ".inp" && ext != ".inx") || !strings.EqualFold(filepath.Ext(out), ".dzpet") {
		return nil, errors.New("expected an .inp or .inx input and a new .dzpet output")
	}
	f, err := os.Open(input)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 192 << 20
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("expected a regular INP up to 192 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("model grew beyond the import limit")
	}
	m, err := inochi.Decode(data)
	if err != nil {
		return nil, err
	}
	if expectedHash != "" && expectedHash != m.Hash {
		return nil, errors.New("E_STALE: model changed since preview")
	}
	mapped := map[string]string{}
	for key, role := range roles {
		switch role {
		case "None", "EyeOpenLeft", "EyeOpenRight", "HeadYaw", "HeadPitch", "HeadRoll", "GazeX", "GazeY", "Blink", "BlinkLeft", "BlinkRight", "Smile", "MouthOpen", "Wave", "Sleep", "Breath", "BodyLean", "Wrist":
		case "HeadXY", "GazeXY", "BowFollow":
			if p, ok := m.Lookup(key); !ok || !p.Dual {
				return nil, fmt.Errorf("%s needs a two-axis parameter", role)
			}
		default:
			return nil, fmt.Errorf("unsupported input role %q", role)
		}
		p, ok := m.Lookup(key)
		if !ok {
			return nil, fmt.Errorf("unknown or ambiguous parameter %q, use #UUID", key)
		}
		name := m.Key(p)
		if _, exists := mapped[name]; exists {
			return nil, fmt.Errorf("duplicate mapping for %s", name)
		}
		mapped[name] = role
	}
	roles = mapped
	profile, err := m.ImportProfile(roles)
	if err != nil {
		return nil, fmt.Errorf("E_PET_PROFILE: %w", err)
	}
	archive, err := petpack.Build(data, roles)
	if err != nil {
		return nil, err
	}
	m.DesktopRoles = roles
	mixer, err := pet.NewMixer(m, roles)
	if err != nil {
		return nil, err
	}
	take, err := mixer.DemoTimeline()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	r, err := inochi.Start(ctx, m)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	samples := []int{0, 16, 30, 62, 84, 125, 179}
	hashes := []string{}
	for _, i := range samples {
		img, e := r.Render(inochi.Frame{Width: 288, Height: 320, Zoom: .94, Reset: true, Delta: 1. / 30, Pose: take.Frames[i].Pose})
		if e != nil {
			return nil, fmt.Errorf("pose %d: %w", i, e)
		}
		visible := false
		for j := 3; j < len(img.Pix); j += 4 {
			if img.Pix[j] > 8 {
				visible = true
				break
			}
		}
		if !visible {
			return nil, fmt.Errorf("pose %d is fully transparent", i)
		}
		hashes = append(hashes, fmt.Sprintf("%x", sha256.Sum256(img.Pix)))
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	dest, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return nil, err
	}
	_, err = dest.Write(archive)
	if err = errors.Join(err, dest.Close()); err != nil {
		os.Remove(out)
		return nil, err
	}
	return map[string]any{"path": out, "profile": petpack.Profile, "model_sha256": m.Hash, "model_version": m.Meta.Version, "runtime": "Inochi2D 0.8.7", "roles": roles, "embedded_inp": "byte-identical", "vector_reconstruction": "unsupported", "parameters": len(m.Parameters), "session_bindings": len(m.Bindings), "sample_indices": samples, "rgba_sha256": hashes, "physics_reset_per_sample": true, "exhaustive": false, "source_format": ext[1:], "compatibility": profile}, nil
}
