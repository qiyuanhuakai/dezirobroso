package rigreview

import (
	"strings"
	"testing"
)

func TestBilinearInteriorFold(t *testing.T) {
	// The four corners preserve winding, but the center collapses.
	body := strings.Replace(rig, "[0,1],[0]", "[0,1],[0,1]", 1)
	body = strings.Replace(body, "[[[[0,0],[0,0],[0,0]]],[[[0,0],[-4,0],[0,-2]]]]",
		"[[[[0,0],[0,0],[0,0]],[[0,0],[-2,0],[0,-2]]],[[[0,0],[-2,0],[0,-2]],[[0,0],[0,0],[0,0]]]]", 1)
	report, err := Audit(fixture(t, body))
	if err != nil || report.Risks != 1 || report.Cells != 1 || report.Samples != 25 || report.Findings[0].AtY == nil {
		t.Fatal(report, err)
	}
}
