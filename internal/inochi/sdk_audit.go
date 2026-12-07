package inochi

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

// SDKAudit reads all Part meshes after the native SDK evaluates each frame,
// including nodes inside composites. Coordinates remain in the part's local
// space. A zero-area source triangle has no meaningful signed area ratio.
type SDKAudit struct {
	Model      string        `json:"model_sha256"`
	Controls   string        `json:"desktop_controls_sha256,omitempty"`
	Timeline   string        `json:"timeline_sha256,omitempty"`
	Frames     int           `json:"frames"`
	Parts      int           `json:"drawable_parts"`
	Triangles  int64         `json:"triangle_samples"`
	Degenerate int           `json:"degenerate_rest_triangles"`
	Risks      int           `json:"at_risk_samples"`
	Affected   []SDKPartRisk `json:"affected_parts,omitempty"`
	Worst      *PoseFinding  `json:"minimum,omitempty"`
	Examples   []PoseFinding `json:"examples,omitempty"`
	Scope      string        `json:"scope"`
}

// Each repeated fold is counted once per affected triangle and once per
// sampled frame in addition to the raw frame/triangle count.
type SDKPartRisk struct {
	Node      uint32      `json:"node_id"`
	Part      string      `json:"part"`
	First     int         `json:"first_frame"`
	Last      int         `json:"last_frame"`
	Frames    int         `json:"affected_frames"`
	Triangles int         `json:"unique_triangles"`
	Samples   int         `json:"at_risk_samples"`
	Worst     PoseFinding `json:"minimum"`
}

type sampledPart struct {
	node    *Node
	risk    SDKPartRisk
	flagged map[int]bool
	areas   []float64
	coords  []float32
	seen    int
}

func twiceArea[T float64 | float32](xy []T, ids []int) float64 {
	i, j, k := 2*ids[0], 2*ids[1], 2*ids[2]
	ax, ay := float64(xy[i]), float64(xy[i+1])
	return (float64(xy[j])-ax)*(float64(xy[k+1])-ay) - (float64(xy[k])-ax)*(float64(xy[j+1])-ay)
}

func (m *Model) AuditSDK(ctx context.Context, t Timeline) (SDKAudit, error) {
	report := SDKAudit{Model: m.Hash, Controls: m.ControlsHash, Timeline: t.Hash, Scope: "SDK 0.8.7 evaluated Part vertices plus deformation after each fixed step, including hidden parts. Local signed areas only. Excludes world transforms, occlusion, unsampled times and zero-area source triangles."}
	if len(t.Frames) == 0 || !(t.FPS >= 4 && t.FPS <= 240) {
		return report, errors.New("expected a nonempty 4-240 fps timeline")
	}
	root, err := m.Tree()
	if err != nil {
		return report, err
	}
	parts := map[uint32]*sampledPart{}
	budget := int64(50000000)
	for _, n := range root.Flatten() {
		if n.Type != "Part" {
			continue
		}
		mesh := n.Mesh
		if parts[n.ID] != nil || len(mesh.Verts)%2 != 0 || len(mesh.Triangles)%3 != 0 {
			return report, fmt.Errorf("invalid geometry on #%d", n.ID)
		}
		budget -= int64(len(t.Frames)) * int64(1+len(mesh.Verts)/2+len(mesh.Triangles)/3)
		if budget < 0 {
			return report, errors.New("SDK geometry budget exceeded, split the timeline")
		}
		p := &sampledPart{node: n, coords: make([]float32, len(mesh.Verts))}
		for j := 0; j < len(mesh.Triangles); j += 3 {
			ids := mesh.Triangles[j : j+3]
			for _, k := range ids {
				if k < 0 || k >= len(mesh.Verts)/2 {
					return report, fmt.Errorf("invalid index on #%d", n.ID)
				}
			}
			area := twiceArea(mesh.Verts, ids)
			if area == 0 {
				report.Degenerate++
			}
			p.areas = append(p.areas, area)
		}
		parts[n.ID] = p
	}
	report.Parts = len(parts)
	if len(parts) == 0 {
		return report, errors.New("no drawable parts")
	}
	poses, err := m.Poses(t)
	if err != nil {
		return report, err
	}
	r, err := Start(ctx, m)
	if err != nil {
		return report, err
	}
	defer r.Close()
	if !r.geometry {
		return report, errors.New("SDK mesh readback requires the DZI4 runtime")
	}
	for i, pose := range poses {
		if err = ctx.Err(); err != nil {
			return report, err
		}
		if _, err = r.Render(Frame{Width: 288, Height: 320, Zoom: .94, Pose: pose, Delta: 1 / t.FPS, Reset: i == 0}); err != nil {
			return report, err
		}
		if err = r.sampleGeometry(parts, &report, i+1); err != nil {
			return report, err
		}
		report.Frames++
	}
	if report.Triangles == 0 {
		return report, errors.New("no nondegenerate triangles sampled")
	}
	for _, p := range parts {
		if p.risk.Samples > 0 {
			report.Affected = append(report.Affected, p.risk)
		}
	}
	sort.Slice(report.Affected, func(i, j int) bool {
		a, b := report.Affected[i], report.Affected[j]
		if a.Worst.Ratio == b.Worst.Ratio {
			return a.Node < b.Node
		}
		return a.Worst.Ratio < b.Worst.Ratio
	})
	return report, nil
}

func (r *Renderer) sampleGeometry(parts map[uint32]*sampledPart, report *SDKAudit, frame int) error {
	timer := time.AfterFunc(20*time.Second, r.cancel)
	defer timer.Stop()
	head := [8]uint32{uint32(r.size.X), uint32(r.size.Y), 0, 0, 0, 0, 8, 0}
	if err := binary.Write(r.in, binary.LittleEndian, head); err != nil {
		return r.fail(err)
	}
	read := func(v any) error { return binary.Read(r.out, binary.LittleEndian, v) }
	var count uint32
	if err := read(&count); err != nil {
		return r.fail(err)
	}
	if int(count) != len(parts) {
		return fmt.Errorf("SDK returned %d parts, expected %d", count, len(parts))
	}
	for range count {
		var meta [2]uint32
		if err := read(&meta); err != nil {
			return r.fail(err)
		}
		p := parts[meta[0]]
		if p == nil || p.seen == frame || int(meta[1]) != len(p.coords)/2 {
			return fmt.Errorf("SDK mesh mismatch on part #%d", meta[0])
		}
		p.seen = frame
		if err := read(p.coords); err != nil {
			return r.fail(err)
		}
		for j, base := range p.areas {
			if base == 0 {
				continue
			}
			ratio := twiceArea(p.coords, p.node.Mesh.Triangles[j*3:j*3+3]) / base
			if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
				return fmt.Errorf("non-finite SDK area on #%d", meta[0])
			}
			report.Triangles++
			if report.Worst == nil || ratio < report.Worst.Ratio {
				report.Worst = &PoseFinding{frame, meta[0], p.node.Name, j, ratio}
			}
			if ratio <= 1e-6 {
				report.Risks++
				risk := &p.risk
				if risk.Samples == 0 {
					risk.Node, risk.Part, risk.First = meta[0], p.node.Name, frame
					p.flagged = make(map[int]bool)
				}
				if risk.Samples == 0 || ratio < risk.Worst.Ratio {
					risk.Worst = PoseFinding{frame, meta[0], p.node.Name, j, ratio}
				}
				if risk.Last != frame {
					risk.Frames++
					risk.Last = frame
				}
				if !p.flagged[j] {
					risk.Triangles++
					p.flagged[j] = true
				}
				risk.Samples++
				if len(report.Examples) < 32 {
					report.Examples = append(report.Examples, PoseFinding{frame, meta[0], p.node.Name, j, ratio})
				}
			}
		}
	}
	return nil
}
