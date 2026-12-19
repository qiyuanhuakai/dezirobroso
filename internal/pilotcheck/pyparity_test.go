package pilotcheck

import (
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestPyParityDrawingHelpers(t *testing.T) {
	path := filepath.Join("..", "pyparity", "testdata", "drawing_helpers.json")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		t.Skip("pyparity fixture not present")
	}
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]any
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	inp := fixture["input"].(map[string]any)
	exp := fixture["expected"].(map[string]any)

	t.Run("ink_weights", func(t *testing.T) {
		iw := inp["ink_weights"].(map[string]any)
		rawRules := iw["rules"].([]any)
		rules := make([]InkWeightRule, len(rawRules))
		rb, _ := json.Marshal(rawRules)
		if err := json.Unmarshal(rb, &rules); err != nil {
			t.Fatal(err)
		}
		got, err := MakeInkWeightEdit(iw["plan"].(map[string]any), iw["identity"].(map[string]any), rules)
		if err != nil {
			t.Fatal(err)
		}
		want := exp["ink_weights"].(map[string]any)
		if !jsonEqual(got["allowed_write_ids"], want["allowed_write_ids"]) {
			t.Fatalf("allowed_write_ids = %v, want %v", got["allowed_write_ids"], want["allowed_write_ids"])
		}
		if !jsonEqual(got["base_revision"], want["base_revision"]) {
			t.Fatalf("base_revision = %v, want %v", got["base_revision"], want["base_revision"])
		}
		if !jsonEqual(got["ops"], want["ops"]) {
			t.Fatalf("ops mismatch:\ngot:  %v\nwant: %v", got["ops"], want["ops"])
		}
	})

	t.Run("layer_transfer", func(t *testing.T) {
		lt := inp["layer_transfer"].(map[string]any)
		layers, _ := asStringSlice(lt["layers"])
		remove, _ := asStringSlice(lt["remove"])
		after, _ := asString(lt["after_layer"])
		gotReq, gotInfo, err := BuildLayerTransfer(
			lt["target"].(map[string]any),
			lt["donor"].(map[string]any),
			lt["base"].(map[string]any),
			layers, remove, after, nil,
		)
		if err != nil {
			t.Fatal(err)
		}
		want := exp["layer_transfer"].(map[string]any)
		wantReq := want["request"].(map[string]any)
		if !jsonEqual(gotReq["allowed_write_ids"], wantReq["allowed_write_ids"]) {
			t.Fatalf("allowed_write_ids = %v, want %v", gotReq["allowed_write_ids"], wantReq["allowed_write_ids"])
		}
		if !jsonEqual(gotReq["ops"], wantReq["ops"]) {
			t.Fatalf("ops mismatch:\ngot:  %v\nwant: %v", gotReq["ops"], wantReq["ops"])
		}
		if !jsonEqual(gotInfo, want["summary"]) {
			t.Fatalf("summary = %+v, want %v", gotInfo, want["summary"])
		}
	})

	t.Run("study_reentry", func(t *testing.T) {
		sr := inp["study_reentry"].(map[string]any)
		plan := sr["plan"].(map[string]any)
		lineart, passes, deferred, err := SplitStudyPlan(plan)
		if err != nil {
			t.Fatal(err)
		}
		want := exp["study_reentry"].(map[string]any)
		if !jsonEqual(lineart, want["lineart"]) {
			t.Fatalf("lineart mismatch")
		}
		if !jsonEqual(passes, want["passes"]) {
			t.Fatalf("passes mismatch:\ngot:  %v\nwant: %v", passes, want["passes"])
		}
		if !jsonEqual(deferred, want["deferred"]) {
			t.Fatalf("deferred mismatch:\ngot:  %v\nwant: %v", deferred, want["deferred"])
		}
		shadePass := passes["shade"]["petal"]
		if shadePass == nil {
			t.Fatalf("missing passes[shade][petal]")
		}
		matched, err := ReviewPaintReplay(shadePass, plan["shapes"].(map[string]any))
		if err != nil || !jsonEqual(matched, want["replay_matched"]) {
			t.Fatalf("replay_matched = %v err=%v want=%v", matched, err, want["replay_matched"])
		}
		rebound, err := ReviewPaintReplay(shadePass, sr["changed_shapes"].(map[string]any))
		if err != nil || !jsonEqual(rebound, want["replay_rebound"]) {
			t.Fatalf("replay_rebound = %v err=%v want=%v", rebound, err, want["replay_rebound"])
		}
	})

	t.Run("cubism_gaze", func(t *testing.T) {
		cg := inp["cubism_gaze"].(map[string]any)
		eyes := make(map[string][3]string)
		for side, rawEye := range cg["eyes"].(map[string]any) {
			es, _ := asStringSlice(rawEye)
			eyes[side] = [3]string{es[0], es[1], es[2]}
		}
		opts := DefaultGazeOptions()
		opts.RequireClosedOpacity, _ = asBool(cg["require_closed_opacity"])
		got, err := CheckGaze(cg["data"].(map[string]any), eyes, cg["sway_parameter"].(string), cg["sway_mesh"].(string), opts)
		if err != nil {
			t.Fatal(err)
		}
		want := exp["cubism_gaze"].(map[string]any)
		if !jsonEqual(got, want) {
			gb, _ := pyJSONDumps(got, false)
			wb, _ := pyJSONDumps(want, false)
			t.Fatalf("cubism_gaze mismatch:\ngot:  %s\nwant: %s", gb, wb)
		}
	})

	t.Run("tracking", func(t *testing.T) {
		tr := inp["tracking"].(map[string]any)
		want := exp["tracking"].(map[string]any)
		if got := OBSSHA64(tr["sha64_input"].(string)); got != want["sha64"].(string) {
			t.Fatalf("sha64 = %s, want %s", got, want["sha64"])
		}
		bsVal, _ := asFloat64(tr["blendshape_value"])
		if got := hex.EncodeToString(VMCBlendshape(tr["blendshape_name"].(string), float32(bsVal))); got != want["vmc_blendshape_hex"].(string) {
			t.Fatalf("vmc_blendshape_hex = %s, want %s", got, want["vmc_blendshape_hex"])
		}
		rpy := tr["head_rpy"].([]any)
		r, _ := asFloat64(rpy[0])
		p, _ := asFloat64(rpy[1])
		y, _ := asFloat64(rpy[2])
		if got := hex.EncodeToString(VMCHead(r, p, y)); got != want["vmc_head_hex"].(string) {
			t.Fatalf("vmc_head_hex = %s, want %s", got, want["vmc_head_hex"])
		}
		base := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		moved := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		moved.SetNRGBA(2, 3, color.NRGBA{10, 0, 0, 255})
		moved.SetNRGBA(5, 4, color.NRGBA{0, 0, 10, 255})
		gotDiff, err := SummarizeDifference(base, moved)
		if err != nil {
			t.Fatal(err)
		}
		if !jsonEqual(gotDiff, want["summarize_difference"]) {
			t.Fatalf("summarize_difference = %+v, want %v", gotDiff, want["summarize_difference"])
		}
	})

	t.Run("fast_motion", func(t *testing.T) {
		results := exp["fast_motion"].([]any)
		for _, item := range results {
			m := item.(map[string]any)
			tv, _ := asFloat64(m["t"])
			daily, _ := asBool(m["daily"])
			gotAngles, gotSignals := FastMotionSample(tv, daily)
			res := m["result"].([]any)
			wantAngles := res[0].([]any)
			wantSignals := res[1].(map[string]any)
			for i := 0; i < 3; i++ {
				wa, _ := asFloat64(wantAngles[i])
				if math.Abs(gotAngles[i]-wa) > 1e-12 {
					t.Fatalf("t=%v daily=%v angle[%d] = %.17g, want %.17g", tv, daily, i, gotAngles[i], wa)
				}
			}
			for k, wv := range wantSignals {
				wf, _ := asFloat64(wv)
				if math.Abs(gotSignals[k]-wf) > 1e-12 {
					t.Fatalf("t=%v daily=%v signal[%s] = %.17g, want %.17g", tv, daily, k, gotSignals[k], wf)
				}
			}
		}
	})

	t.Run("stream_packets_hex", func(t *testing.T) {
		data, err := hex.DecodeString(inp["stream_packets_hex"].(string))
		if err != nil {
			t.Fatal(err)
		}
		pkts, err := ParsePackets(data)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := asStringSlice(exp["stream_packets_hex"])
		if len(pkts) != len(want) {
			t.Fatalf("len(pkts) = %d, want %d", len(pkts), len(want))
		}
		for i := range pkts {
			if got := hex.EncodeToString(pkts[i]); got != want[i] {
				t.Fatalf("pkt[%d] = %s, want %s", i, got, want[i])
			}
		}
	})
}
