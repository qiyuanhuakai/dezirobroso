package pilot

import (
	"image"
	"image/color"
	"strings"
	"testing"
)

func TestContactUsesFinalVisiblePixelsAndRequiresAttachment(t *testing.T) {
	fill := func(left, right int) *image.NRGBA {
		cel := image.NewNRGBA(image.Rect(left, 2, right, 3))
		for x := left; x < right; x++ {
			cel.Set(x, 2, color.White)
		}
		return cel
	}
	names := map[string]int{"手": 0, "袖": 1, "身体": 2}
	rules := []pixelContact{{Part: "手", Joint: "袖", MinVisible: 3}}
	for _, tc := range []struct {
		name, problem string
		sleeve, above *image.NRGBA
	}{
		{"腕口相接", "", fill(5, 8), nil},
		{"手腕分离", "脱节", fill(7, 9), nil},
		{"第三层挡住手掌", "仅露出", fill(5, 8), fill(2, 4)},
		{"袖子吞手", "仅露出", fill(2, 8), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkPixelContacts(rules, names, []*image.NRGBA{fill(2, 6), tc.sleeve, tc.above})
			if tc.problem == "" && err != nil || tc.problem != "" && (err == nil || !strings.Contains(err.Error(), tc.problem)) {
				t.Fatalf("wanted %q, got %v", tc.problem, err)
			}
		})
	}
}
