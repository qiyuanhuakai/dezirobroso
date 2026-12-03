package pilot

import (
	"fmt"
	"image"
)

// The two cels share at least one pixel at their joint. Visibility is measured
// after every higher cel is composited in the timeline's back-to-front order.
type pixelContact struct {
	Part       string `json:"part"`
	Joint      string `json:"joint"`
	MinVisible int    `json:"min_visible"`
}

func checkPixelContacts(rules []pixelContact, indices map[string]int, cels []*image.NRGBA) error {
	for _, rule := range rules {
		part, hasPart := indices[rule.Part]
		joint, hasJoint := indices[rule.Joint]
		if !hasPart || !hasJoint || part == joint || rule.MinVisible < 1 {
			return fmt.Errorf("连接检查需要两个不同的已知图层和正数 min_visible")
		}
		a, b := cels[part], cels[joint]
		if a == nil || b == nil {
			return fmt.Errorf("%s 或 %s 缺少像素", rule.Part, rule.Joint)
		}
		connected, visible := false, 0
		for y := a.Rect.Min.Y; y < a.Rect.Max.Y; y++ {
			for x := a.Rect.Min.X; x < a.Rect.Max.X; x++ {
				if a.NRGBAAt(x, y).A == 0 {
					continue
				}
				connected = connected || b.NRGBAAt(x, y).A != 0
				contribution := int(a.NRGBAAt(x, y).A)
				for _, above := range cels[part+1:] {
					if above != nil {
						contribution = (contribution*(255-int(above.NRGBAAt(x, y).A)) + 127) / 255
						if contribution == 0 {
							break
						}
					}
				}
				if contribution > 0 {
					visible++
				}
			}
		}
		if !connected {
			return fmt.Errorf("%s 与 %s 脱节", rule.Part, rule.Joint)
		}
		if visible < rule.MinVisible {
			return fmt.Errorf("%s 仅露出 %d 格，至少需要 %d 格", rule.Part, visible, rule.MinVisible)
		}
	}
	return nil
}
