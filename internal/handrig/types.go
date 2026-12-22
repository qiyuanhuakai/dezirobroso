// Package handrig provides a pure-Go articulated 5-finger FK hand skeleton,
// universal HandSocket prop-sandwich compiler, dual-face palm/back flip,
// finger curl bindings, and macro gesture parameter specs for Inochi2D rigs.
package handrig

import "dezirobroso/internal/skeleton"

// Side identifies which hand (left or right) is being rigged.
type Side string

const (
	SideLeft  Side = "left"
	SideRight Side = "right"
)

func (s Side) suffix() string {
	if s == SideLeft {
		return "_L"
	}
	return "_R"
}

func (s Side) trackingPrefix() string {
	if s == SideLeft {
		return "hand_left_"
	}
	return "hand_right_"
}

// FingerID identifies one of the five human fingers.
type FingerID string

const (
	FingerThumb  FingerID = "thumb"
	FingerIndex  FingerID = "index"
	FingerMiddle FingerID = "middle"
	FingerRing   FingerID = "ring"
	FingerPinky  FingerID = "pinky"
)

// AllFingers lists the five fingers in anatomical radial-to-ulnar order.
var AllFingers = []FingerID{
	FingerThumb,
	FingerIndex,
	FingerMiddle,
	FingerRing,
	FingerPinky,
}

// Tier constants describing the generated hand rig complexity.
const (
	TierASocket  = "tier_a_socket"
	TierB5Finger = "tier_b_5finger"
)

// Interpolation mode constants. "Stepped" is intentionally never emitted.
const (
	interpLinear  = "Linear"
	interpNearest = "Nearest"
)

// PartInput describes a single hand, finger, or prop art part supplied to the
// hand rig planner.
type PartInput struct {
	PartID string
	Name   string
	Bounds [4]float64 // minX, minY, maxX, maxY
	Pivot  [2]float64
	Side   Side
}

// Options configures z-sorting, curl range, and capsule-overlap checks for
// BuildHandRigPlan.
type Options struct {
	Side                   Side
	IncludeFlip            bool
	SocketZSort            float64 // default -72.5
	PalmBackZSort          float64 // default -71.0
	FrontGripZSort         float64 // default -73.5
	ThumbFrontZSort        float64 // default -74.0
	MaxCurlDeg             float64 // default 78.0
	RingPinkyStaggerDeg    float64 // default 10.0
	MinCapsuleOverlapRatio float64 // default 0.55
}

// DefaultOptions returns standard Inochi2D hand rigging defaults.
// Remember: in Inochi2D more negative zSort renders closer (in front).
func DefaultOptions() Options {
	return Options{
		Side:                   SideRight,
		IncludeFlip:            true,
		SocketZSort:            -72.5,
		PalmBackZSort:          -71.0,
		FrontGripZSort:         -73.5,
		ThumbFrontZSort:        -74.0,
		MaxCurlDeg:             78.0,
		RingPinkyStaggerDeg:    10.0,
		MinCapsuleOverlapRatio: 0.55,
	}
}

// ChannelSpec describes a single part-property animation curve inside a
// parameter binding.
type ChannelSpec struct {
	PartID          string
	Property        string
	Values          []float32
	InterpolateMode string
}

// ParamBindingSpec describes an Inochi2D parameter and its bound channels.
type ParamBindingSpec struct {
	Name            string
	Keys            []float32
	Default         float32
	InterpolateMode string
	Channels        []ChannelSpec
	TrackingSource  string
}

// SocketSpec describes the universal HandSocket prop-sandwich layer.
type SocketSpec struct {
	Name          string
	ParentBone    string
	Anchor        [2]float64
	ZSort         float64
	BackPartIDs   []string
	FrontPartIDs  []string
	PropPartIDs   []string
	SandwichValid bool
}

// HandRigPlan is the complete pure-Go hand rig specification emitted by
// BuildHandRigPlan.
type HandRigPlan struct {
	Side               Side
	Tier               string
	DetectedParts      map[string]string
	Bones              []skeleton.Bone
	Socket             SocketSpec
	Parameters         []ParamBindingSpec
	CapsuleWarnings    []string
	MissingRecommended []string
}
