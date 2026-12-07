package rigreview

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, body string) string {
	t.Helper()
	data := make([]byte, 12)
	copy(data, "TRNSRTS\x00")
	binary.BigEndian.PutUint32(data[8:], uint32(len(body)))
	path := filepath.Join(t.TempDir(), "模型.inp")
	if err := os.WriteFile(path, append(data, body...), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

const rig = `{"nodes":{"type":"Part","name":"neck","uuid":17,"mesh":{"verts":[0,0,1,0,0,1],"indices":[0,1,2]}},"param":[{"name":"yaw","axis_points":[[0,1],[0]],"bindings":[{"node":17,"param_name":"deform","values":[[[[0,0],[0,0],[0,0]]],[[[0,0],[-4,0],[0,-2]]]]}]}]}`

func TestInteriorFold(t *testing.T) {
	// Both endpoints have positive areas, but (1-4t)(1-2t) is negative between 1/4 and 1/2.
	r, e := Audit(fixture(t, rig))
	if e != nil || r.Risks != 1 || r.Checked != 1 || len(r.Findings) != 1 {
		t.Fatal(r, e)
	}
	f := r.Findings[0]
	if f.At != .375 || f.Ratio != -.125 || f.ID != 17 || !strings.Contains(r.Summary(), "neck") {
		t.Fatal(f)
	}
}
func TestShearAndCoverage(t *testing.T) {
	shear := strings.Replace(rig, "[0,0],[-4,0],[0,-2]", "[2,0],[2,0],[0,0]", 1)
	r, e := Audit(fixture(t, shear))
	if e != nil || r.Risks != 0 || len(r.Motion) != 1 {
		t.Fatal(r, e)
	}
	m := r.Motion[0]
	if m.Base != 0 || m.Travel != 2 || m.RowChange != 0 || m.Rows != 1 || m.Width != 200 {
		t.Fatal(m)
	}
	for _, body := range []string{strings.Replace(rig, "[0,1],[0]", "[0,1],[0,1]", 1), strings.Replace(rig, "\"values\"", "\"isSet\":[[true],[false]],\"values\"", 1)} {
		r, e = Audit(fixture(t, body))
		if e != nil || r.Checked != 0 || r.Skipped != 1 {
			t.Fatal(r, e)
		}
	}
}
func TestRejectBadGeometry(t *testing.T) {
	for _, s := range []string{"{}", strings.Replace(rig, "[0,1,2]", "[0,1,9]", 1), strings.Replace(rig, "[0,1,2]", "[0,1,1]", 1), strings.Replace(rig, "[-4,0]", "[]", 1)} {
		if _, e := Audit(fixture(t, s)); e == nil {
			t.Fatal(s)
		}
	}
}
func TestCapture(t *testing.T) {
	p := fixture(t, rig)
	h, _ := digest(p)
	path := filepath.Join(t.TempDir(), "receipt.json")
	write := func(s string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(s), 0600); e != nil {
			t.Fatal(e)
		}
	}
	good := fmt.Sprintf(`{"model_sha256":"%s","timeline_sha256":"%s","feed":{"samples":1},"dropped":{"renderSkippedFrames":0,"outputSkippedFrames":0}}`, h, h)
	write(good)
	r, e := CheckCapture(p, path, p)
	if e != nil || !r.Consistent || !r.TimelineChecked {
		t.Fatal(r, e)
	}
	r, e = CheckCapture(p, path, "")
	if e != nil || !r.Consistent || r.TimelineChecked {
		t.Fatal(r, e)
	}
	write(strings.Replace(good, "Frames\":0", "Frames\":2", 1))
	r, e = CheckCapture(p, path, p)
	if e != nil || r.Consistent || len(r.Issues) != 1 {
		t.Fatal(r, e)
	}
	write("{}")
	r, e = CheckCapture(p, path, p)
	if e != nil || r.Consistent || len(r.Issues) != 5 {
		t.Fatal(r, e)
	}
}

func TestCaptureControllerIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "receipt.json")
	if err := os.WriteFile(path, []byte(`{"model_sha256":"abc","desktop_controls_sha256":"def","feed":{"samples":1},"dropped":{"renderSkippedFrames":0,"outputSkippedFrames":0}}`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := CheckCaptureDigest("abc", "def", path, "")
	if err != nil || !c.ControlsChecked || !c.Consistent {
		t.Fatal(c, err)
	}
	c, err = CheckCaptureDigest("abc", "changed", path, "")
	if err != nil || c.Consistent || len(c.Issues) != 1 {
		t.Fatal(c, err)
	}
}
