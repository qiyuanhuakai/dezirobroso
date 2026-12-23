package gripkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// PalmFacing describes which way a character's palm faces in front-view screen space.
type PalmFacing string

const (
	PalmTowardSelf   PalmFacing = "toward_self"
	PalmTowardCamera PalmFacing = "toward_camera"
	PalmInwardMedial PalmFacing = "inward_medial"
	PalmDownward     PalmFacing = "downward"
)

// PropFacing describes the orientation of a two-sided prop relative to the camera.
type PropFacing string

const (
	PropFacingDefault    PropFacing = "default"
	PropScreenFacingUser PropFacing = "screen_facing_user"
	PropDisplayToCamera  PropFacing = "display_to_camera"
)

// DepthSlot places a hand channel relative to the prop plane (Inochi2D: more negative zsort = closer).
type DepthSlot string

const (
	DepthBehindProp    DepthSlot = "behind_prop"
	DepthRimEdge       DepthSlot = "rim_edge"
	DepthInFrontOfProp DepthSlot = "in_front_of_prop"
)

// WrapDirection encodes the anatomical wrapping vector from proximal base to fingertip.
type WrapDirection string

const (
	WrapLeftToRight WrapDirection = "left_to_right"
	WrapRightToLeft WrapDirection = "right_to_left"
	WrapBottomToTop WrapDirection = "bottom_to_top"
	WrapTopToBottom WrapDirection = "top_to_bottom"
)

// ThumbSide encodes whether the thumb sits medially (toward body center) or laterally.
type ThumbSide string

const (
	ThumbMedial  ThumbSide = "medial"
	ThumbLateral ThumbSide = "lateral"
)

// ChannelPlacement specifies depth, zsort, wrap vector, allowed zone, and mask mode
// for one independent hand channel (palm, thumb, index, or ulnar_fingers).
type ChannelPlacement struct {
	Channel     string        `json:"channel"` // palm|thumb|index|ulnar_fingers
	Depth       DepthSlot     `json:"depth"`
	ZSort       float64       `json:"zsort"`
	WrapDir     WrapDirection `json:"wrap_dir"`
	AllowedZone string        `json:"allowed_zone"` // core_front|rim_outer|rim_top|behind_occluded
	UsePropMask bool          `json:"use_prop_mask"`
	MaskMode    string        `json:"mask_mode,omitempty"` // ""|"Mask"|"DodgeMask"
}

// GripTopology is the deterministic chirality-and-facing truth table output for one hand.
type GripTopology struct {
	Side                      Side               `json:"side"`
	ScreenSide                string             `json:"screen_side"` // screen_left (SideRight) or screen_right (SideLeft)
	Grasp                     GraspKind          `json:"grasp"`
	PalmFacing                PalmFacing         `json:"palm_facing"`
	PropFacing                PropFacing         `json:"prop_facing"`
	FourFingerWrap            WrapDirection      `json:"four_finger_wrap"`
	ThumbSide                 ThumbSide          `json:"thumb_side"`
	PropZSort                 float64            `json:"prop_zsort"`
	Channels                  []ChannelPlacement `json:"channels"`
	RecommendDedicatedPropRig bool               `json:"recommend_dedicated_prop_rig"`
	Rationale                 string             `json:"rationale"`
}

// BilateralGripTopology pairs left and right hand topologies and verifies mirror symmetry.
type BilateralGripTopology struct {
	Grasp                     GraspKind    `json:"grasp"`
	PalmFacing                PalmFacing   `json:"palm_facing"`
	PropFacing                PropFacing   `json:"prop_facing"`
	Left                      GripTopology `json:"left"`
	Right                     GripTopology `json:"right"`
	MirrorVerified            bool         `json:"mirror_verified"`
	RecommendDedicatedPropRig bool         `json:"recommend_dedicated_prop_rig"`
	Summary                   string       `json:"summary"`
}

// PropRigOptions configures a Prop-Owned Hand Kit (PropRig) blueprint and .inp injection.
type PropRigOptions struct {
	PropID           string     `json:"prop_id"`
	PropNode         string     `json:"prop_node,omitempty"`
	Grasp            GraspKind  `json:"grasp,omitempty"`
	PalmFacing       PalmFacing `json:"palm_facing,omitempty"`
	PropFacing       PropFacing `json:"prop_facing,omitempty"`
	ParentNode       string     `json:"parent_node,omitempty"`
	BindParam        string     `json:"bind_param,omitempty"`
	EnableDodgeMask  bool       `json:"enable_dodge_mask"`
	MicroAnimThumbPx float64    `json:"micro_anim_thumb_px,omitempty"`
	MicroAnimIndexPx float64    `json:"micro_anim_index_px,omitempty"`
}

// PropRigNodeSpec describes one scaffolding node inside a PropRig_<PropID> subtree.
type PropRigNodeSpec struct {
	Name       string  `json:"name"`
	NodeType   string  `json:"node_type"` // Node or Part
	Channel    string  `json:"channel"`
	Side       string  `json:"side,omitempty"` // left|right|""
	ZSort      float64 `json:"zsort"`
	MaskSource string  `json:"mask_source,omitempty"`
	MaskMode   string  `json:"mask_mode,omitempty"`
	Role       string  `json:"role"`
}

// PropRigBlueprint specifies the full industrial Prop-Owned Hand Kit layout.
type PropRigBlueprint struct {
	PropID               string                `json:"prop_id"`
	RootName             string                `json:"root_name"`
	BindParam            string                `json:"bind_param"`
	Topology             BilateralGripTopology `json:"topology"`
	Nodes                []PropRigNodeSpec     `json:"nodes"`
	HideRegularHandNodes []string              `json:"hide_regular_hand_nodes"`
	TargetHandScaleRule  string                `json:"target_hand_scale_rule"`
	MicroAnimBindings    []string              `json:"micro_anim_bindings"`
	WorkflowSteps        []string              `json:"workflow_steps"`
}

// PropRigReport summarizes injecting a PropRig scaffold into an .inp payload.
type PropRigReport struct {
	Blueprint      PropRigBlueprint `json:"blueprint"`
	InjectedNodes  int              `json:"injected_nodes"`
	AddedBindings  int              `json:"added_bindings"`
	LinkedPropUUID uint32           `json:"linked_prop_uuid,omitempty"`
	Summary        string           `json:"summary"`
}

const canonicalPropZSort = -72.5

// DefaultFacingsForGrasp picks canonical palm and prop facing defaults for a grasp and prop name.
func DefaultFacingsForGrasp(grasp GraspKind, propName string) (PalmFacing, PropFacing) {
	lower := strings.ToLower(strings.TrimSpace(propName))
	switch grasp {
	case GraspTwoHandRim:
		if strings.Contains(lower, "gamepad") || strings.Contains(lower, "controller") ||
			strings.Contains(lower, "book") || strings.Contains(propName, "手柄") || strings.Contains(propName, "书") {
			return PalmInwardMedial, PropScreenFacingUser
		}
		return PalmInwardMedial, PropScreenFacingUser
	case GraspPowerCylinder:
		return PalmTowardSelf, PropFacingDefault
	case GraspCradlePalm:
		return PalmTowardCamera, PropFacingDefault
	case GraspHookCarry:
		return PalmDownward, PropFacingDefault
	case GraspPinchPrecision:
		return PalmInwardMedial, PropFacingDefault
	case GraspOpenPresent:
		return PalmTowardCamera, PropFacingDefault
	default:
		return PalmTowardCamera, PropFacingDefault
	}
}

// NormalizePalmFacing validates and normalizes a palm facing string.
func NormalizePalmFacing(raw string) (PalmFacing, bool) {
	switch PalmFacing(strings.ToLower(strings.TrimSpace(raw))) {
	case "":
		return "", true
	case PalmTowardSelf:
		return PalmTowardSelf, true
	case PalmTowardCamera:
		return PalmTowardCamera, true
	case PalmInwardMedial:
		return PalmInwardMedial, true
	case PalmDownward:
		return PalmDownward, true
	default:
		return "", false
	}
}

// NormalizePropFacing validates and normalizes a prop facing string.
func NormalizePropFacing(raw string) (PropFacing, bool) {
	switch PropFacing(strings.ToLower(strings.TrimSpace(raw))) {
	case "":
		return "", true
	case PropFacingDefault:
		return PropFacingDefault, true
	case PropScreenFacingUser:
		return PropScreenFacingUser, true
	case PropDisplayToCamera:
		return PropDisplayToCamera, true
	default:
		return "", false
	}
}

// Channel returns the ChannelPlacement matching channel name if present.
func (t GripTopology) Channel(name string) (ChannelPlacement, bool) {
	for _, ch := range t.Channels {
		if ch.Channel == name {
			return ch, true
		}
	}
	return ChannelPlacement{}, false
}

// ResolveGripTopology deterministically computes the 3-channel (plus palm) depth order,
// wrap direction, thumb side, and mask recommendation for a front-facing character.
//
// Screen coordinate convention:
//   - Character Right hand (SideRight) sits on screen-left (-X); medial wrap is left_to_right.
//   - Character Left hand  (SideLeft)  sits on screen-right (+X); medial wrap is right_to_left.
func ResolveGripTopology(side Side, grasp GraspKind, palm PalmFacing, propFacing PropFacing) (GripTopology, error) {
	if side != SideLeft && side != SideRight {
		return GripTopology{}, fmt.Errorf("gripkit: ResolveGripTopology requires side left or right, got %q", side)
	}
	if _, ok := GetGraspSpec(grasp); !ok {
		return GripTopology{}, fmt.Errorf("gripkit: unknown grasp kind %q", grasp)
	}
	defPalm, defProp := DefaultFacingsForGrasp(grasp, "")
	if palm == "" {
		palm = defPalm
	}
	if _, ok := NormalizePalmFacing(string(palm)); !ok {
		return GripTopology{}, fmt.Errorf("gripkit: unknown palm facing %q", palm)
	}
	if propFacing == "" {
		propFacing = defProp
	}
	if _, ok := NormalizePropFacing(string(propFacing)); !ok {
		return GripTopology{}, fmt.Errorf("gripkit: unknown prop facing %q", propFacing)
	}

	screenSide := "screen_right"
	medialWrap := WrapRightToLeft
	lateralWrap := WrapLeftToRight
	if side == SideRight {
		screenSide = "screen_left"
		medialWrap = WrapLeftToRight
		lateralWrap = WrapRightToLeft
	}

	topo := GripTopology{
		Side:       side,
		ScreenSide: screenSide,
		Grasp:      grasp,
		PalmFacing: palm,
		PropFacing: propFacing,
		ThumbSide:  ThumbMedial,
		PropZSort:  canonicalPropZSort,
	}

	switch grasp {
	case GraspTwoHandRim:
		topo.RecommendDedicatedPropRig = true
		if propFacing == PropFacingDefault {
			propFacing = PropScreenFacingUser
			topo.PropFacing = propFacing
		}
		topo.FourFingerWrap = medialWrap
		if propFacing == PropDisplayToCamera {
			topo.Channels = []ChannelPlacement{
				{Channel: "palm", Depth: DepthBehindProp, ZSort: -71.0, WrapDir: medialWrap, AllowedZone: "behind_occluded"},
				{Channel: "ulnar_fingers", Depth: DepthBehindProp, ZSort: -71.3, WrapDir: medialWrap, AllowedZone: "behind_occluded", UsePropMask: true, MaskMode: "DodgeMask"},
				{Channel: "index", Depth: DepthRimEdge, ZSort: -73.2, WrapDir: medialWrap, AllowedZone: "rim_top"},
				{Channel: "thumb", Depth: DepthInFrontOfProp, ZSort: -74.0, WrapDir: medialWrap, AllowedZone: "core_front"},
			}
			topo.Rationale = fmt.Sprintf("display_to_camera two_hand_rim (%s / %s): palm & ulnar_fingers occluded behind prop via DodgeMask; index grips top rim; thumb reaches medially (%s) onto front face/buttons.", side, screenSide, medialWrap)
		} else {
			topo.Channels = []ChannelPlacement{
				{Channel: "palm", Depth: DepthBehindProp, ZSort: -71.0, WrapDir: medialWrap, AllowedZone: "behind_occluded"},
				{Channel: "thumb", Depth: DepthBehindProp, ZSort: -71.5, WrapDir: medialWrap, AllowedZone: "behind_occluded", UsePropMask: true, MaskMode: "DodgeMask"},
				{Channel: "ulnar_fingers", Depth: DepthRimEdge, ZSort: -73.5, WrapDir: medialWrap, AllowedZone: "rim_outer"},
				{Channel: "index", Depth: DepthRimEdge, ZSort: -73.8, WrapDir: medialWrap, AllowedZone: "rim_top"},
			}
			topo.Rationale = fmt.Sprintf("screen_facing_user two_hand_rim (%s / %s): palm & thumb occluded behind prop via DodgeMask; ulnar_fingers wrap outer grip rim (%s) and index hooks top shoulder button.", side, screenSide, medialWrap)
		}

	case GraspPowerCylinder:
		if palm == PalmTowardCamera {
			topo.FourFingerWrap = lateralWrap
			topo.ThumbSide = ThumbLateral
			topo.Channels = []ChannelPlacement{
				{Channel: "palm", Depth: DepthBehindProp, ZSort: -71.0, WrapDir: lateralWrap, AllowedZone: "behind_occluded"},
				{Channel: "ulnar_fingers", Depth: DepthBehindProp, ZSort: -71.4, WrapDir: lateralWrap, AllowedZone: "behind_occluded", UsePropMask: true, MaskMode: "DodgeMask"},
				{Channel: "index", Depth: DepthRimEdge, ZSort: -73.2, WrapDir: lateralWrap, AllowedZone: "rim_outer"},
				{Channel: "thumb", Depth: DepthInFrontOfProp, ZSort: -74.0, WrapDir: medialWrap, AllowedZone: "core_front"},
			}
			topo.Rationale = fmt.Sprintf("toward_camera power_cylinder (%s / %s): palm & ulnar_fingers sit behind shaft with DodgeMask; thumb locks across front.", side, screenSide)
		} else {
			topo.FourFingerWrap = medialWrap
			topo.Channels = []ChannelPlacement{
				{Channel: "palm", Depth: DepthBehindProp, ZSort: -71.0, WrapDir: medialWrap, AllowedZone: "behind_occluded"},
				{Channel: "ulnar_fingers", Depth: DepthInFrontOfProp, ZSort: -73.5, WrapDir: medialWrap, AllowedZone: "core_front"},
				{Channel: "index", Depth: DepthInFrontOfProp, ZSort: -73.6, WrapDir: medialWrap, AllowedZone: "core_front"},
				{Channel: "thumb", Depth: DepthInFrontOfProp, ZSort: -74.0, WrapDir: lateralWrap, AllowedZone: "core_front"},
			}
			topo.Rationale = fmt.Sprintf("toward_self power_cylinder (%s / %s): four fingers wrap %s across front of shaft; thumb locks medially at front.", side, screenSide, medialWrap)
		}

	case GraspPinchPrecision:
		topo.FourFingerWrap = medialWrap
		topo.Channels = []ChannelPlacement{
			{Channel: "palm", Depth: DepthBehindProp, ZSort: -71.0, WrapDir: medialWrap, AllowedZone: "behind_occluded"},
			{Channel: "ulnar_fingers", Depth: DepthBehindProp, ZSort: -71.3, WrapDir: medialWrap, AllowedZone: "behind_occluded"},
			{Channel: "index", Depth: DepthRimEdge, ZSort: -73.5, WrapDir: medialWrap, AllowedZone: "rim_outer"},
			{Channel: "thumb", Depth: DepthInFrontOfProp, ZSort: -74.0, WrapDir: lateralWrap, AllowedZone: "core_front"},
		}
		topo.Rationale = fmt.Sprintf("pinch_precision (%s / %s): palm & ulnar fingers relax behind tool; index pinches edge (%s) opposed by thumb in front.", side, screenSide, medialWrap)

	case GraspCradlePalm:
		topo.FourFingerWrap = WrapBottomToTop
		topo.Channels = []ChannelPlacement{
			{Channel: "palm", Depth: DepthBehindProp, ZSort: -71.0, WrapDir: WrapBottomToTop, AllowedZone: "behind_occluded"},
			{Channel: "ulnar_fingers", Depth: DepthRimEdge, ZSort: -73.2, WrapDir: WrapBottomToTop, AllowedZone: "rim_outer"},
			{Channel: "index", Depth: DepthRimEdge, ZSort: -73.3, WrapDir: WrapBottomToTop, AllowedZone: "rim_outer"},
			{Channel: "thumb", Depth: DepthInFrontOfProp, ZSort: -73.8, WrapDir: medialWrap, AllowedZone: "core_front"},
		}
		topo.Rationale = fmt.Sprintf("cradle_palm (%s / %s): palm cups underneath prop; fingers lift bottom_to_top along rim; thumb steadies near edge.", side, screenSide)

	case GraspHookCarry:
		topo.FourFingerWrap = WrapTopToBottom
		topo.Channels = []ChannelPlacement{
			{Channel: "palm", Depth: DepthBehindProp, ZSort: -71.0, WrapDir: WrapTopToBottom, AllowedZone: "behind_occluded"},
			{Channel: "index", Depth: DepthInFrontOfProp, ZSort: -73.5, WrapDir: WrapTopToBottom, AllowedZone: "rim_top"},
			{Channel: "ulnar_fingers", Depth: DepthInFrontOfProp, ZSort: -73.5, WrapDir: WrapTopToBottom, AllowedZone: "rim_top"},
			{Channel: "thumb", Depth: DepthRimEdge, ZSort: -73.0, WrapDir: medialWrap, AllowedZone: "rim_outer"},
		}
		topo.Rationale = fmt.Sprintf("hook_carry (%s / %s): palm behind handle/strap; fingers hook top_to_bottom in front; thumb rests laterally at rim.", side, screenSide)

	default: // GraspOpenPresent
		topo.FourFingerWrap = WrapBottomToTop
		topo.Channels = []ChannelPlacement{
			{Channel: "palm", Depth: DepthBehindProp, ZSort: -71.0, WrapDir: WrapBottomToTop, AllowedZone: "behind_occluded"},
			{Channel: "ulnar_fingers", Depth: DepthBehindProp, ZSort: -71.2, WrapDir: WrapBottomToTop, AllowedZone: "behind_occluded"},
			{Channel: "index", Depth: DepthBehindProp, ZSort: -71.3, WrapDir: WrapBottomToTop, AllowedZone: "behind_occluded"},
			{Channel: "thumb", Depth: DepthBehindProp, ZSort: -71.5, WrapDir: medialWrap, AllowedZone: "behind_occluded"},
		}
		topo.Rationale = fmt.Sprintf("open_present (%s / %s): all hand channels remain behind/under displayed accent prop.", side, screenSide)
	}

	return topo, nil
}

// ResolveBilateralGripTopology computes left and right topologies and verifies mirror symmetry.
func ResolveBilateralGripTopology(grasp GraspKind, palm PalmFacing, propFacing PropFacing) (BilateralGripTopology, error) {
	defPalm, defProp := DefaultFacingsForGrasp(grasp, "")
	if palm == "" {
		palm = defPalm
	}
	if propFacing == "" {
		propFacing = defProp
	}
	if grasp == GraspTwoHandRim && propFacing == PropFacingDefault {
		propFacing = PropScreenFacingUser
	}
	left, err := ResolveGripTopology(SideLeft, grasp, palm, propFacing)
	if err != nil {
		return BilateralGripTopology{}, err
	}
	right, err := ResolveGripTopology(SideRight, grasp, palm, propFacing)
	if err != nil {
		return BilateralGripTopology{}, err
	}

	mirrorOK := false
	switch {
	case (left.FourFingerWrap == WrapRightToLeft && right.FourFingerWrap == WrapLeftToRight) ||
		(left.FourFingerWrap == WrapLeftToRight && right.FourFingerWrap == WrapRightToLeft):
		mirrorOK = true
	case (left.FourFingerWrap == WrapBottomToTop && right.FourFingerWrap == WrapBottomToTop) ||
		(left.FourFingerWrap == WrapTopToBottom && right.FourFingerWrap == WrapTopToBottom):
		mirrorOK = true
	}

	return BilateralGripTopology{
		Grasp:                     grasp,
		PalmFacing:                palm,
		PropFacing:                propFacing,
		Left:                      left,
		Right:                     right,
		MirrorVerified:            mirrorOK,
		RecommendDedicatedPropRig: left.RecommendDedicatedPropRig || right.RecommendDedicatedPropRig,
		Summary: fmt.Sprintf("%s (%s/%s): L(screen_right) wraps %s, R(screen_left) wraps %s, mirror_verified=%v, dedicated_prop_rig=%v",
			grasp, palm, propFacing, left.FourFingerWrap, right.FourFingerWrap, mirrorOK, left.RecommendDedicatedPropRig || right.RecommendDedicatedPropRig),
	}, nil
}

func sanitizePropID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "Gamepad"
	}
	s = strings.TrimPrefix(s, "PropRig_")
	s = strings.TrimPrefix(s, "prop_")
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "Gamepad"
	}
	return out
}

// BuildPropRigBlueprint generates the industrial Prop-Owned Hand Kit (PropRig) blueprint
// for difficult props (such as gamepads or two-handed weapons).
func BuildPropRigBlueprint(opts PropRigOptions) (*PropRigBlueprint, error) {
	propID := sanitizePropID(opts.PropID)
	if opts.PropID == "" && opts.PropNode != "" {
		propID = sanitizePropID(opts.PropNode)
	}
	grasp := opts.Grasp
	if grasp == "" {
		if opts.PropNode != "" {
			grasp = ResolvePropAffordance(opts.PropNode).Kind
		} else {
			grasp = ResolvePropAffordance(propID).Kind
		}
	}
	defPalm, defProp := DefaultFacingsForGrasp(grasp, opts.PropNode+" "+propID)
	palm := opts.PalmFacing
	if palm == "" {
		palm = defPalm
	}
	propFacing := opts.PropFacing
	if propFacing == "" {
		propFacing = defProp
	}
	topo, err := ResolveBilateralGripTopology(grasp, palm, propFacing)
	if err != nil {
		return nil, err
	}

	bindParam := strings.TrimSpace(opts.BindParam)
	if bindParam == "" {
		bindParam = "Prop::" + propID
	}
	thumbPx := opts.MicroAnimThumbPx
	if thumbPx <= 0 {
		thumbPx = 6.0
	}
	indexPx := opts.MicroAnimIndexPx
	if indexPx <= 0 {
		indexPx = 4.0
	}

	rootName := "PropRig_" + propID
	bodyName := "prop_body"
	if strings.TrimSpace(opts.PropNode) != "" {
		bodyName = strings.TrimSpace(opts.PropNode)
	}
	maskSrc := bodyName

	buildSideNodes := func(sideLabel, suf string, gt GripTopology) []PropRigNodeSpec {
		palmCh, _ := gt.Channel("palm")
		ulnarCh, _ := gt.Channel("ulnar_fingers")
		indexCh, _ := gt.Channel("index")
		thumbCh, _ := gt.Channel("thumb")

		makeSpec := func(name, role string, ch ChannelPlacement) PropRigNodeSpec {
			ns := PropRigNodeSpec{
				Name:     name,
				NodeType: "Part",
				Channel:  ch.Channel,
				Side:     sideLabel,
				ZSort:    ch.ZSort,
				Role:     role,
			}
			if opts.EnableDodgeMask && ch.UsePropMask {
				ns.MaskSource = maskSrc
				ns.MaskMode = ch.MaskMode
				if ns.MaskMode == "" {
					ns.MaskMode = "DodgeMask"
				}
			}
			return ns
		}

		return []PropRigNodeSpec{
			makeSpec("prop_hand_back_"+suf, fmt.Sprintf("dedicated %s palm behind prop (%s)", sideLabel, palmCh.AllowedZone), palmCh),
			makeSpec("prop_ulnar_"+suf, fmt.Sprintf("dedicated %s middle/ring/pinky grip (%s, wrap %s)", sideLabel, ulnarCh.AllowedZone, ulnarCh.WrapDir), ulnarCh),
			makeSpec("prop_index_"+suf, fmt.Sprintf("dedicated %s index/shoulder trigger (%s)", sideLabel, indexCh.AllowedZone), indexCh),
			makeSpec("prop_thumb_"+suf, fmt.Sprintf("dedicated %s thumb/stick control (%s)", sideLabel, thumbCh.AllowedZone), thumbCh),
			{
				Name:     "wrist_attach_" + suf,
				NodeType: "Node",
				Channel:  "wrist_attach",
				Side:     sideLabel,
				ZSort:    palmCh.ZSort,
				Role:     fmt.Sprintf("prop-ik target anchor where character Forearm_%s / Wrist_%s snaps seamlessly", suf, suf),
			},
		}
	}

	nodes := []PropRigNodeSpec{
		{
			Name:     "prop_body",
			NodeType: "Part",
			Channel:  "prop_body",
			ZSort:    canonicalPropZSort,
			Role:     fmt.Sprintf("rigid prop core (%s) and DodgeMask source for occluded finger roots", bodyName),
		},
	}
	nodes = append(nodes, buildSideNodes("left", "L", topo.Left)...)
	nodes = append(nodes, buildSideNodes("right", "R", topo.Right)...)

	bp := &PropRigBlueprint{
		PropID:    propID,
		RootName:  rootName,
		BindParam: bindParam,
		Topology:  topo,
		Nodes:     nodes,
		HideRegularHandNodes: []string{
			"palm_back_L", "grip_front_L", "thumb_front_L",
			"palm_back_R", "grip_front_R", "thumb_front_R",
		},
		TargetHandScaleRule: "1:1 anatomical wrist-to-knuckle true alpha-pixel parity vs common_L/R_hand_palm_back (opaque width ratio 0.65-1.25, diag 0.72-1.30, area 0.45-1.65; verified via rig-audit -hand-scale).",
		MicroAnimBindings: []string{
			fmt.Sprintf("prop_thumb_L/R: stick/button micro-translation ±%.1fpx (no full-hand re-rig)", thumbPx),
			fmt.Sprintf("prop_index_L/R: shoulder/trigger micro-press ±%.1fpx", indexPx),
		},
		WorkflowSteps: []string{
			fmt.Sprintf("1. Author dedicated %s hand art layers strictly matching %s perspective (do not bend generic open hands).", propID, topo.PropFacing),
			fmt.Sprintf("2. Place prop_hand_back_L/R, prop_body, prop_ulnar_L/R, prop_index_L/R, prop_thumb_L/R under %s.", rootName),
			"3. Toggle " + bindParam + " to show " + rootName + " and hide regular hand sandwich layers (opacity via Nearest/Linear, never Stepped).",
			"4. Enable DodgeMask on occluded finger channels referencing prop_body to guarantee 0 pixel penetration.",
			"5. Drive character Forearm_L/R & Wrist_L/R toward wrist_attach_L/R using prop-ik.",
			"6. Run rig-audit -prop-penetration -penetration-map to verify 0 wrong_z_occlusion, 0 core penetration, and mirrored wraps.",
		},
	}
	return bp, nil
}

func maxUUIDInTree(n *nodeInfo) uint32 {
	var m uint32
	if n == nil {
		return 0
	}
	if n.hasUUID && n.uuid > m {
		m = n.uuid
	}
	for _, c := range n.children {
		if cm := maxUUIDInTree(c); cm > m {
			m = cm
		}
	}
	return m
}

func findNodeByNameCI(all []*nodeInfo, name string) *nodeInfo {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return nil
	}
	for _, n := range all {
		if strings.ToLower(strings.TrimSpace(n.name)) == want {
			return n
		}
	}
	return nil
}

func makeRawScaffoldNode(uuid uint32, name, nodeType string, zsort float64, opacity float64, maskSource uint32, maskMode string) map[string]any {
	raw := map[string]any{
		"uuid":    uuid,
		"name":    name,
		"type":    nodeType,
		"enabled": true,
		"zsort":   zsort,
		"transform": map[string]any{
			"trans": []float64{0, 0, 0},
			"rot":   []float64{0, 0, 0},
			"scale": []float64{1, 1},
		},
		"children": []any{},
	}
	if nodeType == "Part" {
		raw["opacity"] = opacity
		raw["mesh"] = map[string]any{
			"verts":   []float64{},
			"uvs":     []float64{},
			"indices": []int{},
		}
		if maskSource != 0 && maskMode != "" {
			raw["masks"] = []any{
				map[string]any{
					"source": maskSource,
					"mode":   maskMode,
				},
			}
		}
	}
	return raw
}

func ensureOpacityToggleBinding(paramObj map[string]any, nodeUUID uint32, onVal float64, offVal float64) bool {
	bindings := asSlice(paramObj["bindings"])
	for _, bRaw := range bindings {
		bm := asObj(bRaw)
		if bm == nil {
			continue
		}
		if id, ok := parseUint32(bm["node"]); ok && id == nodeUUID && asString(bm["param_name"]) == "opacity" {
			return false
		}
	}
	// Never emit "Stepped" interpolate_mode (stock Inochi2D v0.8.7 crashes on it).
	bindings = append(bindings, map[string]any{
		"node":             nodeUUID,
		"param_name":       "opacity",
		"values":           [][]float64{{offVal, onVal}},
		"isSet":            [][]bool{{true, true}},
		"interpolate_mode": interpNearest,
	})
	paramObj["bindings"] = bindings
	return true
}

// InjectPropRigIntoINPBytes injects a PropRig_<PropID> scaffolding subtree, topology zsort,
// optional DodgeMask entries, and Nearest opacity toggle bindings into an .inp payload.
// Trailing TEX_SECT/EXT_SECT bytes are preserved verbatim and uint32 UUIDs are decoded via UseNumber.
func InjectPropRigIntoINPBytes(inp []byte, opts PropRigOptions) ([]byte, *PropRigReport, error) {
	bp, err := BuildPropRigBlueprint(opts)
	if err != nil {
		return nil, nil, err
	}

	jsonBytes, trailing, err := parseINP(inp)
	if err != nil {
		return nil, nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(jsonBytes))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, nil, fmt.Errorf("gripkit: decode inp json: %w", err)
	}

	rootKey := "nodes"
	rootRaw := asObj(doc[rootKey])
	if rootRaw == nil {
		rootKey = "puppet"
		rootRaw = asObj(doc[rootKey])
	}
	if rootRaw == nil {
		return nil, nil, errors.New("gripkit: missing root nodes/puppet object in inp")
	}

	byID := map[uint32]*nodeInfo{}
	var allNodes []*nodeInfo
	root := buildTree(rootRaw, nil, byID, &allNodes)

	parent := root
	if strings.TrimSpace(opts.ParentNode) != "" {
		if found := findNodeByNameCI(allNodes, opts.ParentNode); found != nil {
			parent = found
		}
	}

	// Idempotent: if PropRig_<PropID> already exists, reuse it rather than duplicating.
	existingRig := findNodeByNameCI(allNodes, bp.RootName)
	nextUUID := maxUUIDInTree(root) + 1
	allocUUID := func() uint32 {
		id := nextUUID
		nextUUID++
		return id
	}

	var linkedPropUUID uint32
	if strings.TrimSpace(opts.PropNode) != "" {
		if p := findNodeByNameCI(allNodes, opts.PropNode); p != nil && p.hasUUID {
			linkedPropUUID = p.uuid
		}
	}

	report := &PropRigReport{Blueprint: *bp, LinkedPropUUID: linkedPropUUID}
	var rigRaw map[string]any
	var rigUUID uint32
	if existingRig != nil {
		rigRaw = existingRig.raw
		rigUUID = existingRig.uuid
	} else {
		rigUUID = allocUUID()
		rigRaw = makeRawScaffoldNode(rigUUID, bp.RootName, "Node", canonicalPropZSort, 1.0, 0, "")
		children := asSlice(parent.raw["children"])
		children = append(children, rigRaw)
		parent.raw["children"] = children
		report.InjectedNodes++
	}

	rigChildren := asSlice(rigRaw["children"])
	existingByName := map[string]*nodeInfo{}
	for _, c := range asSlice(rigRaw["children"]) {
		cm := asObj(c)
		if cm == nil {
			continue
		}
		name := asString(cm["name"])
		id, ok := parseUint32(cm["uuid"])
		existingByName[strings.ToLower(name)] = &nodeInfo{raw: cm, uuid: id, hasUUID: ok, name: name}
	}

	// Ensure prop_body node first so its UUID can act as fallback mask source if opts.PropNode is absent.
	var propBodyUUID uint32
	for _, spec := range bp.Nodes {
		if spec.Channel != "prop_body" {
			continue
		}
		if ex := existingByName[strings.ToLower(spec.Name)]; ex != nil {
			propBodyUUID = ex.uuid
			if linkedPropUUID == 0 {
				linkedPropUUID = ex.uuid
			}
			continue
		}
		propBodyUUID = allocUUID()
		if linkedPropUUID == 0 {
			linkedPropUUID = propBodyUUID
		}
		child := makeRawScaffoldNode(propBodyUUID, spec.Name, spec.NodeType, spec.ZSort, 0.0, 0, "")
		rigChildren = append(rigChildren, child)
		existingByName[strings.ToLower(spec.Name)] = &nodeInfo{raw: child, uuid: propBodyUUID, hasUUID: true, name: spec.Name}
		report.InjectedNodes++
	}
	report.LinkedPropUUID = linkedPropUUID

	maskTargetUUID := linkedPropUUID
	if maskTargetUUID == 0 {
		maskTargetUUID = propBodyUUID
	}

	for _, spec := range bp.Nodes {
		if spec.Channel == "prop_body" {
			continue
		}
		if _, exists := existingByName[strings.ToLower(spec.Name)]; exists {
			continue
		}
		id := allocUUID()
		var ms uint32
		mm := ""
		if spec.MaskMode != "" && maskTargetUUID != 0 {
			ms = maskTargetUUID
			mm = spec.MaskMode
		}
		child := makeRawScaffoldNode(id, spec.Name, spec.NodeType, spec.ZSort, 0.0, ms, mm)
		rigChildren = append(rigChildren, child)
		existingByName[strings.ToLower(spec.Name)] = &nodeInfo{raw: child, uuid: id, hasUUID: true, name: spec.Name}
		report.InjectedNodes++
	}
	rigRaw["children"] = rigChildren

	// Ensure BindParam exists with Nearest opacity toggle (0 -> 1 for PropRig Parts).
	params := asSlice(doc["param"])
	var bindParamObj map[string]any
	for _, pRaw := range params {
		pm := asObj(pRaw)
		if pm != nil && asString(pm["name"]) == bp.BindParam {
			bindParamObj = pm
			break
		}
	}
	if bindParamObj == nil {
		bindParamObj = map[string]any{
			"uuid":        allocUUID(),
			"name":        bp.BindParam,
			"is_vec2":     false,
			"min":         []float64{0, 0},
			"max":         []float64{1, 1},
			"defaults":    []float64{0, 0},
			"axis_points": [][]float64{{0, 1}, {0}},
			"merge_mode":  "Additive",
			"bindings":    []any{},
		}
		params = append(params, bindParamObj)
	}
	for _, spec := range bp.Nodes {
		if spec.NodeType != "Part" {
			continue
		}
		if n := existingByName[strings.ToLower(spec.Name)]; n != nil && n.hasUUID {
			if ensureOpacityToggleBinding(bindParamObj, n.uuid, 1.0, 0.0) {
				report.AddedBindings++
			}
		}
	}
	doc["param"] = params
	doc[rootKey] = rootRaw

	outBytes, err := encodeINP(doc, trailing)
	if err != nil {
		return nil, nil, err
	}
	report.Summary = fmt.Sprintf("injected %s (%d nodes, %d opacity bindings, mask_source=%d, rig_uuid=%d)",
		bp.RootName, report.InjectedNodes, report.AddedBindings, maskTargetUUID, rigUUID)
	return outBytes, report, nil
}
