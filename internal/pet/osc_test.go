package pet

import (
	"bytes"
	"encoding/binary"
	"math"
	"net"
	"os"
	"testing"
	"time"

	"dezirobroso/internal/inochi"
	"dezirobroso/internal/pilot"
)

func osc(fields []string, nums ...float32) []byte {
	var msg []byte
	for _, s := range fields {
		msg = append(msg, s...)
		msg = append(msg, make([]byte, 4-len(s)%4)...)
	}
	for _, v := range nums {
		msg = binary.BigEndian.AppendUint32(msg, math.Float32bits(v))
	}
	return msg
}

func trackingModel(t *testing.T) *inochi.Model {
	t.Helper()
	f, e := os.Open("../../examples/shell-notes/plan.json")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	project, e := pilot.ReadPlan(f)
	if e != nil {
		t.Fatal(e)
	}
	var buf bytes.Buffer
	rev := project.Revisions[0]
	if _, e = pilot.WriteInochi(t.Context(), &buf, rev, *rev.Rig); e != nil {
		t.Fatal(e)
	}
	model, e := inochi.Decode(buf.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	return model
}
func TestLoopback(t *testing.T) {
	model := trackingModel(t)
	r, e := Listen(model, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	c, e := net.DialUDP("udp4", nil, r.conn.LocalAddr().(*net.UDPAddr))
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	bundle := osc([]string{"#bundle"}, 0, 0)
	for _, packet := range [][]byte{
		osc([]string{"/VMC/Ext/Bone/Pos", ",sfffffff", "Head"}, 0, 0, 0, 0, 0, -.1305262, .99144486),
		osc([]string{"/VMC/Ext/Blend/Val", ",sf", "eyeBlinkRight"}, .78),
		osc([]string{"/dezirobroso/lip", ",f"}, .67),
		osc([]string{"/VMC/Ext/Blend/Val", ",sf", "eyeLookOutLeft"}, .75),
	} {
		bundle = binary.BigEndian.AppendUint32(bundle, uint32(len(packet)))
		bundle = append(bundle, packet...)
	}
	if _, e = c.Write(bundle); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(3 * time.Second)
	pose := inochi.Pose{}
	for time.Now().Before(deadline) {
		r.mix(pose, nil, time.Now(), 0)
		if len(pose) > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if pose["BlinkLeft"][0] != .78 || pose["MouthOpen"][0] != .67 || math.Abs(float64(pose["HeadRoll"][0])-15./27) > .0001 {
		t.Fatal(pose)
	}
	if x, ok := pose["GazeX"]; !ok || x[0] != 0 || pose["TrackLookRight"][0] != 1 {
		t.Fatalf("missing gaze override %v", pose)
	}
	if _, ok := pose["GazeY"]; ok {
		t.Fatal("horizontal tracking took over the vertical axis")
	}
	for i := range bundle {
		r.ingest(bundle[:i], time.Now())
	}
	r.ingest(osc([]string{"/dezirobroso/lip", ",f"}, float32(math.NaN())), time.Now())
	pose = inochi.Pose{"MouthOpen": {.25, 0}}
	r.mix(pose, nil, time.Now(), 1)
	if pose["MouthOpen"][0] != .25 {
		t.Fatal("sleep lost")
	}
	pose = inochi.Pose{}
	r.mix(pose, nil, time.Now().Add(time.Second), 0)
	if len(pose) != 0 {
		t.Fatal("stale input", pose)
	}
}
func TestOpenSeeFace(t *testing.T) {
	model := trackingModel(t)
	camera, err := listen(model, 0, true)
	if err != nil {
		t.Fatal(err)
	}
	defer camera.Close()
	c, err := net.DialUDP("udp4", nil, camera.conn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	record := make([]byte, 1785)
	put := func(i int, v float32) { binary.LittleEndian.PutUint32(record[i:], math.Float32bits(v)) }
	record[28] = 1
	put(20, .25)
	put(24, 1)
	put(1777, .58)
	put(33, -.79335334)
	put(37, -.60876143)
	other := append([]byte{}, record...)
	other[8] = 1
	packet := append(other, record...)
	if _, err = c.Write(packet); err != nil {
		t.Fatal(err)
	}
	pose := inochi.Pose{}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		camera.mix(pose, nil, time.Now(), 0)
		if len(pose) > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if pose["BlinkLeft"][0] != .75 || pose["BlinkRight"][0] != 0 || pose["MouthOpen"][0] != .58 || math.Abs(float64(pose["HeadRoll"][0])-15./27) > .0001 {
		t.Fatal(pose)
	}
	later := time.Now().Add(time.Second)
	for i := range record {
		camera.ingestFace(record[:i], later)
	}
	camera.ingestFace(other, later)
	record[28] = 0
	camera.ingestFace(record, later)
	record[28] = 1
	put(33, 0)
	put(37, 0)
	camera.ingestFace(record, later)
	put(33, 1)
	put(1777, float32(math.NaN()))
	camera.ingestFace(record, later)
	pose = inochi.Pose{}
	camera.mix(pose, nil, later, 0)
	if len(pose) != 0 {
		t.Fatal("invalid packet kept face active", pose)
	}
	m, err := NewMixer(model, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Connect(11573, 11573) == nil {
		t.Fatal("shared ports")
	}
	m.Camera = camera
	m.Live = &Receiver{model: model, latest: map[string]liveValue{}}
	put(1777, .4)
	camera.ingestFace(record, time.Now())
	m.Live.ingest(osc([]string{"/dezirobroso/lip", ",f"}, .8), time.Now())
	p := m.Step(.3, 1./30, -1, 0, 0, false)
	if p["MouthOpen"][0] != .8 || p["BlinkLeft"][0] != .75 {
		t.Fatal("input priority", p)
	}
}

func TestIdleAttention(t *testing.T) {
	var a attention
	for i := 0; i < 480; i++ {
		x, y := a.target(0, 0, 1./30, false)
		if (i < 95 && (x != 0 || y != 0)) || (i == 110 && y < .3) || (i == 250 && x < .25) || (i == 410 && y > -.2) {
			t.Fatal(i, x, y)
		}
	}
	a.still = 3.6
	if x, y := a.target(1, -1, 1./30, false); x != 1 || y != -1 || a.still != 0 {
		t.Fatal("motion ignored")
	}
	a.still = 3.6
	if x, y := a.target(1, -1, 1./30, true); x != 1 || y != -1 || a.still != 0 {
		t.Fatal("busy")
	}
}
