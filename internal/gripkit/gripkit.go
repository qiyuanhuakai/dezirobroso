// Package gripkit provides a pure-Go universal prop-holding sandwich compiler,
// auditor, and auto-fixer for Inochi2D (.inp) puppet files.
//
// Inochi2D depth convention: more negative zsort renders closer (in front).
// Canonical hand prop-holding sandwich order under Wrist_L/R:
//
//	palm_back    (-71.0)
//	HandSocket   (-72.5)  <- reparented prop sits here
//	grip_front   (-73.5)
//	thumb_front  (-74.0)
package gripkit

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// Side selects which hand(s) to audit and fix.
type Side string

const (
	SideLeft  Side = "left"
	SideRight Side = "right"
	SideBoth  Side = "both"
)

// Diagnostic codes emitted by AuditAndFixINPBytes.
const (
	CodeZeroOpacityTrap      = "ZERO_OPACITY_TRAP"
	CodeZSortInversion       = "ZSORT_INVERSION"
	CodeForearmWeldedProp    = "FOREARM_WELDED_PROP"
	CodeSocketEmptyDetached  = "SOCKET_EMPTY_OR_DETACHED"
	CodeWristZSortBehindTorso = "WRIST_ZSORT_BEHIND_TORSO"
	CodeHandGrip2DSquash     = "HAND_GRIP_2D_SQUASH"
)

// Canonical interpolation mode constants. "Stepped" is intentionally never emitted.
const (
	interpLinear  = "Linear"
	interpNearest = "Nearest"
)

const inpSignature = "TRNSRTS\x00"

// SandwichSlots defines the canonical Inochi2D zsort values for a prop-holding
// hand sandwich. More negative values render closer (in front).
type SandwichSlots struct {
	PalmBackZSort     float64
	SocketZSort       float64
	FingersFrontZSort float64
	ThumbFrontZSort   float64
	RestHandZSort     float64
}

// Options configures auditing and auto-fixing behavior for AuditAndFixINPBytes.
type Options struct {
	Side                Side
	PropNode            string
	ParamName           string
	Slots               SandwichSlots
	AutoFixZeroOpacity  bool
	AutoLiftWristZSort  bool
	FlagForearmWeld     bool
	DisableFingerSquash bool
}

// Diagnostic describes a single finding discovered during audit.
type Diagnostic struct {
	Code      string `json:"code"`
	Severity  string `json:"severity"`
	Node      string `json:"node,omitempty"`
	Parameter string `json:"parameter,omitempty"`
	Detail    string `json:"detail"`
	AutoFixed bool   `json:"auto_fixed"`
}

// Report summarizes all diagnostics and fixes applied to an .inp payload.
type Report struct {
	Sides               []string     `json:"sides"`
	Diagnostics         []Diagnostic `json:"diagnostics"`
	FixedZeroOpacity    int          `json:"fixed_zero_opacity"`
	FixedZSortNodes     int          `json:"fixed_zsort_nodes"`
	ZSortChannelsAdded  int          `json:"zsort_channels_added"`
	RemovedFingerSquash int          `json:"removed_finger_squash"`
	SandwichValid       bool         `json:"sandwich_valid"`
	Summary             string       `json:"summary"`
}

// DefaultOptions returns standard prop-holding sandwich defaults.
func DefaultOptions() Options {
	return Options{
		Side: SideBoth,
		Slots: SandwichSlots{
			PalmBackZSort:     -71.0,
			SocketZSort:       -72.5,
			FingersFrontZSort: -73.5,
			ThumbFrontZSort:   -74.0,
			RestHandZSort:     -16.7,
		},
		AutoFixZeroOpacity:  true,
		AutoLiftWristZSort:  true,
		FlagForearmWeld:     true,
		DisableFingerSquash: true,
	}
}

func normalizeOptions(opts Options) Options {
	def := DefaultOptions()
	if opts.Side == "" {
		opts.Side = def.Side
	}
	if opts.Slots == (SandwichSlots{}) {
		opts.Slots = def.Slots
	}
	return opts
}

func activeSides(s Side) []Side {
	switch s {
	case SideLeft:
		return []Side{SideLeft}
	case SideRight:
		return []Side{SideRight}
	default:
		return []Side{SideLeft, SideRight}
	}
}

type nodeInfo struct {
	raw      map[string]any
	uuid     uint32
	hasUUID  bool
	name     string
	nodeType string
	parent   *nodeInfo
	children []*nodeInfo
}

func (n *nodeInfo) hasAncestorNamed(fn func(lower string) bool) bool {
	for p := n.parent; p != nil; p = p.parent {
		if fn(strings.ToLower(p.name)) {
			return true
		}
	}
	return false
}

func (n *nodeInfo) isDescendantOf(anc *nodeInfo) bool {
	for p := n.parent; p != nil; p = p.parent {
		if p == anc {
			return true
		}
	}
	return false
}

func (n *nodeInfo) flatten() []*nodeInfo {
	out := []*nodeInfo{n}
	for _, c := range n.children {
		out = append(out, c.flatten()...)
	}
	return out
}

func asObj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	a, _ := v.([]any)
	return a
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func parseUint32(v any) (uint32, bool) {
	switch x := v.(type) {
	case json.Number:
		u, err := strconv.ParseUint(x.String(), 10, 32)
		if err != nil {
			return 0, false
		}
		return uint32(u), true
	case float64:
		if x < 0 || x > math.MaxUint32 || math.Trunc(x) != x {
			return 0, false
		}
		return uint32(x), true
	case uint32:
		return x, true
	case int:
		if x < 0 {
			return 0, false
		}
		return uint32(x), true
	case string:
		u, err := strconv.ParseUint(x, 10, 32)
		if err != nil {
			return 0, false
		}
		return uint32(u), true
	default:
		return 0, false
	}
}

func parseFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func buildTree(raw map[string]any, parent *nodeInfo, byID map[uint32]*nodeInfo, all *[]*nodeInfo) *nodeInfo {
	n := &nodeInfo{
		raw:      raw,
		name:     asString(raw["name"]),
		nodeType: asString(raw["type"]),
		parent:   parent,
	}
	if id, ok := parseUint32(raw["uuid"]); ok {
		n.uuid = id
		n.hasUUID = true
		byID[id] = n
	}
	*all = append(*all, n)
	for _, c := range asSlice(raw["children"]) {
		if cm := asObj(c); cm != nil {
			n.children = append(n.children, buildTree(cm, n, byID, all))
		}
	}
	return n
}

func parseINP(data []byte) (jsonBytes []byte, trailing []byte, err error) {
	if len(data) < 12 {
		return nil, nil, errors.New("gripkit: inp payload too short")
	}
	if string(data[:8]) != inpSignature {
		return nil, nil, errors.New("gripkit: invalid Inochi2D TRNSRTS signature")
	}
	jsonLen := uint64(binary.BigEndian.Uint32(data[8:12]))
	end := 12 + jsonLen
	if end > uint64(len(data)) {
		return nil, nil, io.ErrUnexpectedEOF
	}
	return data[12:end], data[end:], nil
}

func encodeINP(doc map[string]any, trailing []byte) ([]byte, error) {
	encoded, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("gripkit: marshal json: %w", err)
	}
	if uint64(len(encoded)) > math.MaxUint32 {
		return nil, errors.New("gripkit: encoded json exceeds uint32 length")
	}
	out := make([]byte, 0, 12+len(encoded)+len(trailing))
	out = append(out, inpSignature...)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(encoded)))
	out = append(out, lenBuf[:]...)
	out = append(out, encoded...)
	out = append(out, trailing...)
	return out, nil
}

func detectSide(name string) Side {
	l := strings.ToLower(name)
	isLeft := strings.HasSuffix(l, "_l") || strings.HasSuffix(l, "-l") ||
		strings.Contains(l, "_l_") || strings.Contains(l, "-l-") ||
		strings.Contains(l, "_left") || strings.Contains(l, "left_") ||
		strings.Contains(l, "left") || strings.Contains(l, "左")
	isRight := strings.HasSuffix(l, "_r") || strings.HasSuffix(l, "-r") ||
		strings.Contains(l, "_r_") || strings.Contains(l, "-r-") ||
		strings.Contains(l, "_right") || strings.Contains(l, "right_") ||
		strings.Contains(l, "right") || strings.Contains(l, "右")
	if isLeft && !isRight {
		return SideLeft
	}
	if isRight && !isLeft {
		return SideRight
	}
	return ""
}

func matchesAnySide(n *nodeInfo, wanted map[Side]bool) bool {
	if s := detectSide(n.name); s != "" {
		return wanted[s]
	}
	for p := n.parent; p != nil; p = p.parent {
		if s := detectSide(p.name); s != "" {
			return wanted[s]
		}
	}
	// Side-neutral nodes are included when both sides or either side is active.
	return true
}

func isHandSocketName(lower string) bool {
	return strings.Contains(lower, "hand_socket") || strings.Contains(lower, "handsocket")
}

func isWristName(lower string) bool {
	return strings.Contains(lower, "wrist")
}

func isElbowName(lower string) bool {
	return strings.Contains(lower, "elbow")
}

func isPalmBackName(lower string) bool {
	return strings.Contains(lower, "palm_back") || strings.Contains(lower, "palmback")
}

func isGripFrontName(lower string) bool {
	return strings.Contains(lower, "grip_front") || strings.Contains(lower, "grip_fingers_front") || strings.Contains(lower, "fingers_front")
}

func isThumbFrontName(lower string) bool {
	return strings.Contains(lower, "thumb_front")
}

func isFingerName(lower string) bool {
	return strings.Contains(lower, "finger_") || (strings.Contains(lower, "finger") && !isGripFrontName(lower) && !isThumbFrontName(lower))
}

func isPropName(lower, propOverride string) bool {
	if propOverride != "" && strings.EqualFold(lower, propOverride) {
		return true
	}
	for _, tok := range []string{"prop_", "prop-", "mic", "microphone", "wand", "staff", "mug", "cup", "item"} {
		if strings.Contains(lower, tok) {
			return true
		}
	}
	return false
}

func isForearmWeldedPropName(lower, propOverride string) bool {
	if strings.Contains(lower, "forearm-mic") || strings.Contains(lower, "forearm_mic") {
		return true
	}
	if strings.Contains(lower, "prop_") && (strings.Contains(lower, "forearm") || strings.Contains(lower, "arm")) {
		return true
	}
	if propOverride != "" && strings.EqualFold(lower, propOverride) {
		return true
	}
	return false
}

func isZeroOpacityTarget(lower, propOverride string) bool {
	if isHandSocketName(lower) || isGripFrontName(lower) || isThumbFrontName(lower) ||
		isPalmBackName(lower) || isFingerName(lower) || isPropName(lower, propOverride) {
		return true
	}
	return strings.Contains(lower, "hand_") || strings.Contains(lower, "hand-") || strings.HasPrefix(lower, "hand")
}

func isSquashParamName(name string) bool {
	l := strings.ToLower(name)
	return strings.HasPrefix(l, "handgrip_") || strings.Contains(l, "curl_")
}

func isFingerOrMidNode(name string) bool {
	l := strings.ToLower(name)
	return strings.Contains(l, "finger_") || strings.Contains(l, "mid_")
}

func isPropParamName(name, override string) bool {
	if override != "" {
		return strings.EqualFold(name, override)
	}
	return strings.HasPrefix(name, "Prop::")
}

func buildZSortBinding(wristID uint32, param map[string]any, liftOffset float64) map[string]any {
	axes := asSlice(param["axis_points"])
	nx, ny := 2, 1
	if len(axes) >= 1 {
		if xPts := asSlice(axes[0]); len(xPts) >= 2 {
			nx = len(xPts)
		}
	}
	if len(axes) >= 2 {
		if yPts := asSlice(axes[1]); len(yPts) >= 1 {
			ny = len(yPts)
		}
	}

	values := make([]any, nx)
	isSet := make([]any, nx)
	for i := 0; i < nx; i++ {
		t := 0.0
		if nx > 1 {
			t = float64(i) / float64(nx-1)
		}
		v := liftOffset * t
		row := make([]any, ny)
		setRow := make([]any, ny)
		for j := 0; j < ny; j++ {
			row[j] = v
			setRow[j] = true
		}
		values[i] = row
		isSet[i] = setRow
	}

	mode := interpLinear
	if mode != interpLinear && mode != interpNearest {
		mode = interpLinear
	}

	return map[string]any{
		"node":             json.Number(strconv.FormatUint(uint64(wristID), 10)),
		"param_name":       "zSort",
		"values":           values,
		"isSet":            isSet,
		"interpolate_mode": mode,
	}
}

func getZSort(n *nodeInfo) float64 {
	if v, ok := parseFloat(n.raw["zsort"]); ok {
		return v
	}
	return 0
}

func setZSort(n *nodeInfo, val float64) bool {
	cur, has := parseFloat(n.raw["zsort"])
	if has && math.Abs(cur-val) < 1e-6 {
		return false
	}
	n.raw["zsort"] = val
	return true
}

// AuditAndFixINPBytes parses an Inochi2D .inp payload (preserving uint32 UUIDs
// via json.Decoder.UseNumber and preserving trailing TEX_SECT/EXT_SECT bytes
// verbatim), diagnoses prop-holding hand sandwich defects, optionally applies
// safe fixes, and returns the updated .inp bytes plus a structured Report.
func AuditAndFixINPBytes(data []byte, opts Options) ([]byte, *Report, error) {
	opts = normalizeOptions(opts)
	jsonBytes, trailing, err := parseINP(data)
	if err != nil {
		return nil, nil, err
	}

	dec := json.NewDecoder(bytes.NewReader(jsonBytes))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, fmt.Errorf("gripkit: decode inp json: %w", err)
	}
	rootRaw := asObj(doc["nodes"])
	if rootRaw == nil {
		return nil, nil, errors.New("gripkit: missing root nodes object")
	}

	sides := activeSides(opts.Side)
	wantedSides := make(map[Side]bool, len(sides))
	sideLabels := make([]string, 0, len(sides))
	for _, s := range sides {
		wantedSides[s] = true
		sideLabels = append(sideLabels, string(s))
	}

	byID := make(map[uint32]*nodeInfo)
	var allNodes []*nodeInfo
	buildTree(rootRaw, nil, byID, &allNodes)

	report := &Report{
		Sides:       sideLabels,
		Diagnostics: []Diagnostic{},
	}

	var wrists []*nodeInfo
	var sockets []*nodeInfo
	for _, n := range allNodes {
		if !matchesAnySide(n, wantedSides) {
			continue
		}
		l := strings.ToLower(n.name)
		if isWristName(l) {
			wrists = append(wrists, n)
		}
		if isHandSocketName(l) {
			sockets = append(sockets, n)
		}
	}

	// 1. ZERO_OPACITY_TRAP
	for _, n := range allNodes {
		if !matchesAnySide(n, wantedSides) {
			continue
		}
		if !isZeroOpacityTarget(strings.ToLower(n.name), opts.PropNode) {
			continue
		}
		opRaw, exists := n.raw["opacity"]
		if !exists {
			continue
		}
		op, ok := parseFloat(opRaw)
		if !ok || op > 0.001 {
			continue
		}
		diag := Diagnostic{
			Code:     CodeZeroOpacityTrap,
			Severity: "error",
			Node:     n.name,
			Detail:   fmt.Sprintf("node %q has base opacity %.4f (<= 0.001), making it invisible at rest", n.name, op),
		}
		if opts.AutoFixZeroOpacity {
			n.raw["opacity"] = 1.0
			diag.AutoFixed = true
			report.FixedZeroOpacity++
		}
		report.Diagnostics = append(report.Diagnostics, diag)
	}

	// 2. ZSORT_INVERSION inside each active Wrist subtree.
	for _, wrist := range wrists {
		sub := wrist.flatten()
		var socket *nodeInfo
		var palmBacks, gripFronts, thumbFronts, fingers []*nodeInfo
		for _, n := range sub {
			if n == wrist {
				continue
			}
			l := strings.ToLower(n.name)
			switch {
			case isHandSocketName(l):
				if socket == nil {
					socket = n
				}
			case isThumbFrontName(l):
				thumbFronts = append(thumbFronts, n)
			case isGripFrontName(l):
				gripFronts = append(gripFronts, n)
			case isPalmBackName(l):
				palmBacks = append(palmBacks, n)
			case isFingerName(l):
				fingers = append(fingers, n)
			}
		}

		inverted := false
		var reasons []string
		if socket != nil {
			sz := getZSort(socket)
			for _, pb := range palmBacks {
				if getZSort(pb)-sz > 5.0 {
					inverted = true
					reasons = append(reasons, fmt.Sprintf("%s (%.2f) is >5 behind %s (%.2f)", pb.name, getZSort(pb), socket.name, sz))
				}
			}
			for _, f := range fingers {
				if getZSort(f)-sz > 5.0 {
					inverted = true
					reasons = append(reasons, fmt.Sprintf("%s (%.2f) is >5 behind %s (%.2f)", f.name, getZSort(f), socket.name, sz))
				}
			}
			for _, gf := range gripFronts {
				if getZSort(gf) >= sz {
					inverted = true
					reasons = append(reasons, fmt.Sprintf("%s (%.2f) >= %s (%.2f)", gf.name, getZSort(gf), socket.name, sz))
				}
			}
		}
		for _, tf := range thumbFronts {
			for _, gf := range gripFronts {
				if getZSort(tf) > getZSort(gf) {
					inverted = true
					reasons = append(reasons, fmt.Sprintf("%s (%.2f) > %s (%.2f)", tf.name, getZSort(tf), gf.name, getZSort(gf)))
				}
			}
		}

		if inverted {
			fixed := 0
			for _, pb := range palmBacks {
				if setZSort(pb, opts.Slots.PalmBackZSort) {
					fixed++
				}
			}
			if socket != nil {
				if setZSort(socket, opts.Slots.SocketZSort) {
					fixed++
				}
			}
			for _, gf := range gripFronts {
				if setZSort(gf, opts.Slots.FingersFrontZSort) {
					fixed++
				}
			}
			for _, tf := range thumbFronts {
				if setZSort(tf, opts.Slots.ThumbFrontZSort) {
					fixed++
				}
			}
			for _, f := range fingers {
				if setZSort(f, opts.Slots.PalmBackZSort-0.1) {
					fixed++
				}
			}
			report.FixedZSortNodes += fixed
			report.Diagnostics = append(report.Diagnostics, Diagnostic{
				Code:      CodeZSortInversion,
				Severity:  "error",
				Node:      wrist.name,
				Detail:    fmt.Sprintf("sandwich zsort inversion (%s); patched to canonical slots (palm=%.1f, socket=%.1f, grip=%.1f, thumb=%.1f)", strings.Join(reasons, "; "), opts.Slots.PalmBackZSort, opts.Slots.SocketZSort, opts.Slots.FingersFrontZSort, opts.Slots.ThumbFrontZSort),
				AutoFixed: true,
			})
		}
	}

	// 3. FOREARM_WELDED_PROP
	if opts.FlagForearmWeld {
		for _, n := range allNodes {
			if !matchesAnySide(n, wantedSides) {
				continue
			}
			l := strings.ToLower(n.name)
			if !isForearmWeldedPropName(l, opts.PropNode) {
				continue
			}
			if n.parent != nil && isElbowName(strings.ToLower(n.parent.name)) && !n.hasAncestorNamed(isHandSocketName) {
				sideHint := "R"
				if detectSide(n.name) == SideLeft || detectSide(n.parent.name) == SideLeft {
					sideHint = "L"
				}
				report.Diagnostics = append(report.Diagnostics, Diagnostic{
					Code:     CodeForearmWeldedProp,
					Severity: "warn",
					Node:     n.name,
					Detail:   fmt.Sprintf("prop %q is welded directly under elbow %q; decouple by reparenting under HandSocket_%s and rebaking rest transform relative to Wrist_%s", n.name, n.parent.name, sideHint, sideHint),
				})
			}
		}
	}

	// 4. SOCKET_EMPTY_OR_DETACHED
	for _, sock := range sockets {
		hasPropChild := false
		for _, desc := range sock.flatten() {
			if desc == sock {
				continue
			}
			dl := strings.ToLower(desc.name)
			if isHandSocketName(dl) {
				continue
			}
			hasPropChild = true
			break
		}
		if !hasPropChild {
			report.Diagnostics = append(report.Diagnostics, Diagnostic{
				Code:     CodeSocketEmptyDetached,
				Severity: "warn",
				Node:     sock.name,
				Detail:   fmt.Sprintf("socket %q has no attached child prop parts (empty or placeholder only)", sock.name),
			})
		}
	}

	params := asSlice(doc["param"])
	inAnySocket := func(n *nodeInfo) bool {
		return n.hasAncestorNamed(isHandSocketName)
	}
	for _, pRaw := range params {
		p := asObj(pRaw)
		if p == nil {
			continue
		}
		pName := asString(p["name"])
		if !isPropParamName(pName, opts.ParamName) {
			continue
		}
		for _, bRaw := range asSlice(p["bindings"]) {
			b := asObj(bRaw)
			if b == nil {
				continue
			}
			id, ok := parseUint32(b["node"])
			if !ok {
				continue
			}
			target := byID[id]
			if target == nil {
				continue
			}
			tl := strings.ToLower(target.name)
			if isWristName(tl) || isHandSocketName(tl) {
				continue
			}
			if isPropName(tl, opts.PropNode) && !inAnySocket(target) {
				report.Diagnostics = append(report.Diagnostics, Diagnostic{
					Code:      CodeSocketEmptyDetached,
					Severity:  "warn",
					Node:      target.name,
					Parameter: pName,
					Detail:    fmt.Sprintf("parameter %q targets prop %q outside any HandSocket subtree", pName, target.name),
				})
			}
		}
	}

	// 5. HAND_GRIP_2D_SQUASH
	for _, pRaw := range params {
		p := asObj(pRaw)
		if p == nil {
			continue
		}
		pName := asString(p["name"])
		if !isSquashParamName(pName) {
			continue
		}
		bindings := asSlice(p["bindings"])
		kept := make([]any, 0, len(bindings))
		removedHere := 0
		for _, bRaw := range bindings {
			b := asObj(bRaw)
			if b == nil {
				kept = append(kept, bRaw)
				continue
			}
			paramField := asString(b["param_name"])
			id, ok := parseUint32(b["node"])
			var targetName string
			if ok && byID[id] != nil {
				targetName = byID[id].name
			}
			if paramField == "transform.s.y" && isFingerOrMidNode(targetName) {
				diag := Diagnostic{
					Code:      CodeHandGrip2DSquash,
					Severity:  "warn",
					Node:      targetName,
					Parameter: pName,
					Detail:    fmt.Sprintf("parameter %q applies 2D transform.s.y squash binding to %q", pName, targetName),
				}
				if opts.DisableFingerSquash {
					diag.AutoFixed = true
					removedHere++
					report.RemovedFingerSquash++
				} else {
					kept = append(kept, bRaw)
				}
				report.Diagnostics = append(report.Diagnostics, diag)
				continue
			}
			kept = append(kept, bRaw)
		}
		if removedHere > 0 {
			p["bindings"] = kept
		}
	}

	// 6. WRIST_ZSORT_BEHIND_TORSO
	var matchingPropParams []map[string]any
	for _, pRaw := range params {
		p := asObj(pRaw)
		if p == nil {
			continue
		}
		if isPropParamName(asString(p["name"]), opts.ParamName) {
			matchingPropParams = append(matchingPropParams, p)
		}
	}
	for _, wrist := range wrists {
		if !wrist.hasUUID {
			continue
		}
		hasZSort := false
		for _, p := range matchingPropParams {
			for _, bRaw := range asSlice(p["bindings"]) {
				b := asObj(bRaw)
				if b == nil {
					continue
				}
				if asString(b["param_name"]) != "zSort" {
					continue
				}
				if id, ok := parseUint32(b["node"]); ok && id == wrist.uuid {
					hasZSort = true
					break
				}
			}
			if hasZSort {
				break
			}
		}
		if hasZSort {
			continue
		}
		diag := Diagnostic{
			Code:     CodeWristZSortBehindTorso,
			Severity: "warn",
			Node:     wrist.name,
			Detail:   fmt.Sprintf("wrist %q has no zSort elevation channel on matching prop parameter", wrist.name),
		}
		if opts.AutoLiftWristZSort && len(matchingPropParams) > 0 {
			targetParam := matchingPropParams[0]
			bindings := asSlice(targetParam["bindings"])
			bindings = append(bindings, buildZSortBinding(wrist.uuid, targetParam, -55.0))
			targetParam["bindings"] = bindings
			diag.Parameter = asString(targetParam["name"])
			diag.AutoFixed = true
			report.ZSortChannelsAdded++
		}
		report.Diagnostics = append(report.Diagnostics, diag)
	}

	// Recompute SandwichValid: true if no remaining unfixed ZERO_OPACITY_TRAP or ZSORT_INVERSION.
	valid := true
	for _, d := range report.Diagnostics {
		if (d.Code == CodeZeroOpacityTrap || d.Code == CodeZSortInversion) && !d.AutoFixed {
			valid = false
			break
		}
	}
	report.SandwichValid = valid
	report.Summary = fmt.Sprintf(
		"gripkit: sides=%v valid=%v diagnostics=%d fixed_opacity=%d fixed_zsort=%d added_zsort=%d removed_squash=%d",
		report.Sides, report.SandwichValid, len(report.Diagnostics),
		report.FixedZeroOpacity, report.FixedZSortNodes, report.ZSortChannelsAdded, report.RemovedFingerSquash,
	)

	out, err := encodeINP(doc, trailing)
	if err != nil {
		return nil, nil, err
	}
	return out, report, nil
}
