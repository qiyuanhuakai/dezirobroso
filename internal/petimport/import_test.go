package petimport

import (
	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pet"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(doc string) []byte {
	b := binary.BigEndian.AppendUint32([]byte("TRNSRTS\x00"), uint32(len(doc)))
	b = append(b, doc...)
	return append(b, []byte("TEX_SECT\x00\x00\x00\x00")...)
}
func TestMappingGuards(t *testing.T) {
	base := `{"nodes":{"uuid":4,"type":"Node","children":[{"uuid":5,"type":"Part","mesh":{"verts":[0,0,0,1,1,0],"uvs":[0,0,0,1,1,0],"indices":[0,1,2]}}]},"param":[{"uuid":1,"name":"look","is_vec2":true,"min":[-1,-1],"max":[1,1]},{"uuid":2,"name":"look","min":[0,0],"max":[1,1],"defaults":[1,0]}]}`
	m, err := inochi.Decode(fixture(base))
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.ImportProfile(nil)
	if err != nil || p.Parameters[0].Key != "#1" || p.Parameters[1].Key != "#2" {
		t.Fatal(p, err)
	}
	mix, err := pet.NewMixer(m, map[string]string{"#1": "HeadXY", "#2": "EyeOpenLeft"})
	if err != nil {
		t.Fatal(err)
	}
	pose := mix.Step(.35, .09, .35, 1, -1, false)
	if pose["#1"][0] <= 0 || pose["#1"][1] >= 0 || pose["#2"][0] != 0 || len(pose) != 2 {
		t.Fatal(pose)
	}
	if err := m.Validate(pose); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	input, out := filepath.Join(dir, "x.inx"), filepath.Join(dir, "x.dzpet")
	if err = os.WriteFile(input, fixture(base), 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []struct {
		roles        map[string]string
		hash, reason string
	}{
		{nil, "stale", "E_STALE"},
		{map[string]string{"look": "GazeX"}, "", "ambiguous"},
		{map[string]string{"#2": "HeadXY"}, "", "two-axis"},
		{map[string]string{"#2": "typo"}, "", "unsupported"},
	} {
		if _, err = ImportMapped(t.Context(), input, out, bad.roles, bad.hash); err == nil || !strings.Contains(err.Error(), bad.reason) {
			t.Fatal(bad, err)
		}
		if _, err = os.Stat(out); !os.IsNotExist(err) {
			t.Fatal("wrote rejected output")
		}
	}
	for _, bad := range []string{
		strings.Replace(base, "[0,1,2]", "[0,1,3]", 1),
		strings.Replace(base, `"mesh":`, `"textures":[2],"mesh":`, 1),
		strings.Replace(base, `"mesh":`, `"masks":[{"source":44,"mode":"Mask"}],"mesh":`, 1),
		strings.Replace(base, `"uuid":5`, `"uuid":4`, 1),
	} {
		model, e := inochi.Decode(fixture(bad))
		if e != nil {
			t.Fatal(e)
		}
		if _, e = model.ImportProfile(nil); e == nil {
			t.Fatal("invalid reference accepted", bad)
		}
	}
}
func TestAllExtensionsChecked(t *testing.T) {
	b := append(fixture(`{"nodes":{"uuid":1}}`), "EXT_SECT"...)
	b = binary.BigEndian.AppendUint32(b, 2)
	for _, v := range []string{"com.inochi2d.inochi-session.bindings", "[]", "vendor.custom", "{}"} {
		b = binary.BigEndian.AppendUint32(b, uint32(len(v)))
		b = append(b, v...)
	}
	if _, err := inochi.Decode(b[:len(b)-1]); err == nil {
		t.Fatal("ignored truncated extension after Session bindings")
	}
	m, err := inochi.Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	profile, e := m.ImportProfile(nil)
	if e != nil || len(profile.Extensions) != 2 {
		t.Fatal(profile, e)
	}
}
