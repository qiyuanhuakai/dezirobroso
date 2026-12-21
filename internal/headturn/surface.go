// Package headturn implements a pure-Go 2.5D pseudo-3D multi-angle head and
// body turn grid synthesizer for Inochi2D character rigs.
//
// It lifts 2D rest-pose mesh vertices onto role-aware 2.5D depth surfaces
// (ellipsoid, cylinder, or plane), applies exact 3D Euler rotations
// (Yaw, Pitch, Roll) with weak-perspective re-projection and optional smooth
// 2D RBF blending toward artist-drawn reference poses, and emits coupled 2D
// deformation grids, 1D zSort occlusion flip tracks, and foreshortening audits.
package headturn

import (
	"math"
	"strings"
)

// SurfaceKind selects the analytical 2.5D depth surface onto which a part's
// 2D rest vertices are lifted prior to 3D Euler rotation.
type SurfaceKind string

const (
	// SurfaceEllipsoid lifts vertices onto a smooth convex 3D dome peaking at
	// the head center (suitable for face, eyes, nose, mouth, front hair).
	SurfaceEllipsoid SurfaceKind = "ellipsoid"

	// SurfaceCylinder lifts vertices onto a vertical cylinder curving along X
	// only (suitable for neck, torso, ears, side hair, and back hair).
	SurfaceCylinder SurfaceKind = "cylinder"

	// SurfacePlane places all vertices on a flat plane at depth BaseZ.
	SurfacePlane SurfaceKind = "plane"
)

// DepthSpec parameterizes the 2.5D depth surface and yaw-driven zSort
// occlusion flipping behavior for a character part.
type DepthSpec struct {
	// Surface selects the depth lifting geometry (defaults to SurfaceEllipsoid).
	Surface SurfaceKind `json:"surface"`

	// BaseZ is the normalized rest depth at the head midline in head-radius
	// units (+Z points toward the camera, e.g. +0.45 nose tip to -0.35 back hair).
	BaseZ float64 `json:"base_z"`

	// Curvature is the depth drop (in head radii) from the midline/center to
	// the unit head radius. Positive values curve away from the camera toward
	// the silhouette; negative values wrap gently forward (e.g. back hair).
	Curvature float64 `json:"curvature"`

	// ParallaxScale multiplies the synthesized 2D displacement amplitude.
	// Values <= 0 default to 1.0.
	ParallaxScale float64 `json:"parallax_scale"`

	// ZSortFlipYawDeg is the yaw angle threshold in degrees at which a
	// lateral part (such as an ear or side hair lock) completes its zSort
	// occlusion flip. Zero disables zSort track emission.
	ZSortFlipYawDeg float64 `json:"zsort_flip_yaw_deg,omitempty"`

	// ZSortNearDelta is the additive Inochi2D zSort offset applied when the
	// part rotates toward the camera (negative renders closer / in front).
	ZSortNearDelta float64 `json:"zsort_near_delta,omitempty"`

	// ZSortFarDelta is the additive Inochi2D zSort offset applied when the
	// part rotates away from the camera (positive renders farther / behind).
	ZSortFarDelta float64 `json:"zsort_far_delta,omitempty"`
}

// normalized returns a copy of spec with zero-value defaults resolved.
func (s DepthSpec) normalized() DepthSpec {
	if s.Surface == "" {
		s.Surface = SurfaceEllipsoid
	}
	if s.ParallaxScale <= 0 {
		s.ParallaxScale = 1.0
	}
	return s
}

// DefaultDepthForRole returns the canonical 2.5D depth and occlusion preset
// for a semantic anatomy role string (case-insensitive).
//
// Supported roles include nose, mouth, eye_L/R, iris_L/R, brow_L/R, lash_L/R,
// blush, face, hair_front, hair_side_L/R, ear_L/R, hair_back, neck, torso,
// and accessory. Unrecognized roles receive a balanced face-like ellipsoid preset.
func DefaultDepthForRole(role string) DepthSpec {
	switch canonicalRole(role) {
	case "nose":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.45,
			Curvature:     0.15,
			ParallaxScale: 1.0,
		}
	case "mouth":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.32,
			Curvature:     0.22,
			ParallaxScale: 1.0,
		}
	case "eye_l", "eye_r", "eye":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.28,
			Curvature:     0.26,
			ParallaxScale: 1.0,
		}
	case "iris_l", "iris_r", "iris":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.29,
			Curvature:     0.26,
			ParallaxScale: 1.0,
		}
	case "lash_l", "lash_r", "lash":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.31,
			Curvature:     0.26,
			ParallaxScale: 1.0,
		}
	case "brow_l", "brow_r", "brow":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.32,
			Curvature:     0.26,
			ParallaxScale: 1.0,
		}
	case "blush":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.22,
			Curvature:     0.28,
			ParallaxScale: 1.0,
		}
	case "face":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.15,
			Curvature:     0.30,
			ParallaxScale: 1.0,
		}
	case "hair_front":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.38,
			Curvature:     0.32,
			ParallaxScale: 1.0,
		}
	case "hair_side_l", "hair_side_r", "hair_side":
		return DepthSpec{
			Surface:         SurfaceCylinder,
			BaseZ:           0.20,
			Curvature:       0.30,
			ParallaxScale:   1.0,
			ZSortFlipYawDeg: 15.0,
			ZSortNearDelta:  -4.0,
			ZSortFarDelta:   6.0,
		}
	case "ear_l", "ear_r", "ear":
		return DepthSpec{
			Surface:         SurfaceCylinder,
			BaseZ:           0.05,
			Curvature:       0.15,
			ParallaxScale:   1.0,
			ZSortFlipYawDeg: 12.0,
			ZSortNearDelta:  -5.0,
			ZSortFarDelta:   8.0,
		}
	case "hair_back":
		return DepthSpec{
			Surface:       SurfaceCylinder,
			BaseZ:         -0.35,
			Curvature:     -0.12,
			ParallaxScale: 1.0,
		}
	case "neck":
		return DepthSpec{
			Surface:       SurfaceCylinder,
			BaseZ:         -0.12,
			Curvature:     0.20,
			ParallaxScale: 0.45,
		}
	case "torso":
		return DepthSpec{
			Surface:       SurfaceCylinder,
			BaseZ:         -0.15,
			Curvature:     0.25,
			ParallaxScale: 0.20,
		}
	case "accessory":
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.40,
			Curvature:     0.25,
			ParallaxScale: 1.0,
		}
	default:
		return DepthSpec{
			Surface:       SurfaceEllipsoid,
			BaseZ:         0.15,
			Curvature:     0.25,
			ParallaxScale: 1.0,
		}
	}
}

// SurfaceZ evaluates the normalized 2.5D depth z (in head radii, +Z toward
// camera) for normalized coordinates (nx, ny) relative to HeadPivot.
//
// The surface profile is C1-smooth, strictly symmetric in nx (and ny for
// ellipsoids), and bounded for arbitrarily large |nx|, |ny| so outer parts
// such as ears and long hair never produce NaN or singular projections.
func SurfaceZ(spec DepthSpec, nx, ny float64) float64 {
	s := spec.normalized()
	switch s.Surface {
	case SurfacePlane:
		return s.BaseZ
	case SurfaceCylinder:
		return s.BaseZ - s.Curvature*smoothRadialDrop(math.Abs(nx))
	case SurfaceEllipsoid:
		return s.BaseZ - s.Curvature*smoothRadialDrop(math.Hypot(nx, ny))
	default:
		return s.BaseZ - s.Curvature*smoothRadialDrop(math.Hypot(nx, ny))
	}
}

// smoothRadialDrop maps a non-negative normalized radius r to a C1-smooth
// dimensionless depth drop:
//   - 0 at r = 0
//   - 1 at r = 1 (tracking a regularized ellipse profile inside the head rim)
//   - smoothly saturating toward 1.35 for r > 1 so outer anatomy (ears, long hair)
//     wraps backward realistically without infinite slopes or NaN.
func smoothRadialDrop(r float64) float64 {
	const (
		alpha   = 0.84 // sqrt(1 - alpha) = 0.4 -> finite rim slope 3.5
		rimSqrt = 0.40 // math.Sqrt(1 - alpha)
		denom   = 1.0 - rimSqrt
		slope1  = alpha / (denom * rimSqrt) // exact derivative at r = 1
		tailAmp = 0.35
	)
	if r <= 0 {
		return 0
	}
	if r <= 1.0 {
		return (1.0 - math.Sqrt(1.0-alpha*r*r)) / denom
	}
	return 1.0 + tailAmp*math.Tanh((slope1/tailAmp)*(r-1.0))
}

func canonicalRole(role string) string {
	r := strings.ToLower(strings.TrimSpace(role))
	r = strings.ReplaceAll(r, "-", "_")
	r = strings.ReplaceAll(r, " ", "_")
	return r
}

// roleSide returns -1 for left-labeled roles (*_L), +1 for right-labeled
// roles (*_R), and 0 when the role does not specify a side.
func roleSide(role string) int {
	r := canonicalRole(role)
	switch {
	case strings.HasSuffix(r, "_l") || strings.HasSuffix(r, "_left"):
		return -1
	case strings.HasSuffix(r, "_r") || strings.HasSuffix(r, "_right"):
		return 1
	default:
		return 0
	}
}
