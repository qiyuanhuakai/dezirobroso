"""Check gaze, highlight tracking and mesh winding across a Cubism Core pose grid."""

import argparse
import hashlib
from itertools import product
import json
import math
from pathlib import Path


GAZE_X = "ParamEyeBallX"
GAZE_Y = "ParamEyeBallY"
LEFT_OPEN = "ParamEyeLOpen"
RIGHT_OPEN = "ParamEyeROpen"


def read_grid(data, sway_parameter):
    ids = (GAZE_X, GAZE_Y, LEFT_OPEN, RIGHT_OPEN, sway_parameter)
    axes = {axis["id"]: axis for axis in data["axes"]}
    if len(axes) != len(data["axes"]) or set(axes) != set(ids):
        raise ValueError(f"pose grid requires these distinct axes: {', '.join(ids)}")
    samples = []
    for axis_id in ids:
        axis = axes[axis_id]
        values = sorted(set(axis["samples"]))
        low, default, high = axis["minimum"], axis["default"], axis["maximum"]
        if (len(values) != len(axis["samples"]) or len(values) < 3 or
                not all(math.isfinite(v) for v in values) or
                values[0] != low or values[-1] != high or default not in values):
            raise ValueError(f"{axis_id} requires distinct samples at both ends and the default, including an interior sample")
        if axis_id in (LEFT_OPEN, RIGHT_OPEN):
            if (low, default, high) != (0, 1, 1):
                raise ValueError(f"{axis_id} requires 0 closed and 1 open (default)")
        elif not low < default < high:
            raise ValueError(f"{axis_id} requires a neutral default inside its range")
        samples.append(values)
    expected = set(product(*samples))
    poses = {}
    for pose in data["poses"]:
        params = pose["parameters"]
        if set(params) != set(ids):
            raise ValueError("each pose must contain exactly the declared parameters")
        key = tuple(params[axis] for axis in ids)
        meshes = {mesh["id"]: mesh for mesh in pose["meshes"]}
        if key not in expected or key in poses or len(meshes) != len(pose["meshes"]):
            raise ValueError("unknown or duplicate pose, or duplicate ArtMesh ID")
        poses[key] = meshes
    if set(poses) != expected:
        raise ValueError(f"pose grid is missing {len(expected - poses.keys())} combinations")
    return ids, axes, poses


def vertices(mesh):
    coords = mesh["vertices_xy"]
    if not coords or len(coords) % 2 or not all(map(math.isfinite, coords)):
        raise ValueError(f"invalid vertices on {mesh['id']}")
    return list(zip(coords[::2], coords[1::2]))


def mesh_winding(mesh):
    points = vertices(mesh)
    indices = mesh["triangle_indices"]
    if len(indices) % 3 or any(type(i) is not int or i < 0 or i >= len(points) for i in indices):
        raise ValueError(f"invalid triangle indices on {mesh['id']}")
    winding = []
    for a, b, c in zip(indices[::3], indices[1::3], indices[2::3]):
        (ax, ay), (bx, by), (cx, cy) = points[a], points[b], points[c]
        cross = (bx - ax) * (cy - ay) - (by - ay) * (cx - ax)
        winding.append(0 if abs(cross) <= 1e-8 else (1 if cross > 0 else -1))
    return (len(points), indices, winding)


def mean_shift(before, after):
    prior, current = vertices(before), vertices(after)
    if len(prior) != len(current):
        raise ValueError(f"vertex count changes across the pose grid on {before['id']}")
    return tuple(sum(b - a for a, b in zip(axis_before, axis_after)) / len(prior)
                 for axis_before, axis_after in zip(zip(*prior), zip(*current)))


def mask_height(mesh):
    ys = [y for _, y in vertices(mesh)]
    return max(ys) - min(ys)


def check_gaze(data, eyes, sway_parameter, sway_mesh, tolerance=0.25, minimum_gaze=1.0,
               require_closed_opacity=False):
    if not all(math.isfinite(v) and v > 0 for v in (tolerance, minimum_gaze)):
        raise ValueError("pixel thresholds must be positive and finite")
    ids, axes, poses = read_grid(data, sway_parameter)
    neutral = tuple(axes[axis]["default"] for axis in ids)
    baseline = poses[neutral]
    required = [mesh_id for eye in eyes.values() for mesh_id in eye] + [sway_mesh]
    if len(set(required)) != len(required) or not set(required) <= baseline.keys():
        raise ValueError("both eyes and the sway mesh need distinct ArtMesh IDs present in the model")

    measurements = {}
    for side, (iris, highlight, mask) in eyes.items():
        open_index = 2 if side == "left" else 3
        open_values = sorted(axes[ids[open_index]]["samples"])
        heights = [mask_height(poses[(*neutral[:open_index], v, *neutral[open_index + 1:])][mask])
                   for v in open_values]
        measurements[side] = {"iris": iris, "highlight": highlight, "mask": mask,
                              "max_highlight_tracking_error_px": 0.0,
                              "max_iris_gaze_displacement_px": 0.0,
                              "max_highlight_gaze_displacement_px": 0.0,
                              "neutral_mask_height_px": dict(zip(open_values, heights))}
    issues = {}

    def record(code, key, mesh_id):
        issue = issues.setdefault(code, {"count": 0, "examples": []})
        issue["count"] += 1
        if len(issue["examples"]) < 4:
            issue["examples"].append({"artmesh": mesh_id, "parameters": dict(zip(ids, key))})

    topology = {mesh_id: mesh_winding(mesh) for mesh_id, mesh in baseline.items()}
    sway_extents = []
    for endpoint in ("minimum", "maximum"):
        key = (*neutral[:4], axes[sway_parameter][endpoint])
        compared = poses[key][sway_mesh]
        # A rotating mesh may move around its centroid without shifting that centroid.
        movement = max(math.dist(a, b) for a, b in zip(vertices(baseline[sway_mesh]), vertices(compared)))
        sway_extents.append(movement)
        if movement <= tolerance:
            record("sway_endpoint_unbound", key, sway_mesh)

    for key, meshes in sorted(poses.items()):
        if meshes.keys() != baseline.keys():
            raise ValueError("ArtMesh IDs change across the pose grid")
        centered = poses[(*neutral[:2], *key[2:])]
        for mesh_id, mesh in meshes.items():
            winding = mesh_winding(mesh)
            if winding != topology[mesh_id] or 0 in winding[2]:
                record("mesh_winding_or_topology", key, mesh_id)

        for side, (iris, highlight, mask) in eyes.items():
            open_index = 2 if side == "left" else 3
            gaze = mean_shift(centered[iris], meshes[iris])
            glint = mean_shift(centered[highlight], meshes[highlight])
            error = math.dist(gaze, glint)
            m = measurements[side]
            m["max_iris_gaze_displacement_px"] = max(m["max_iris_gaze_displacement_px"], math.hypot(*gaze))
            m["max_highlight_gaze_displacement_px"] = max(m["max_highlight_gaze_displacement_px"], math.hypot(*glint))
            if error > m["max_highlight_tracking_error_px"]:
                m["max_highlight_tracking_error_px"] = error
                m["worst_highlight_pose"] = dict(zip(ids, key))
            if error > tolerance:
                record(f"{side}_highlight_tracking", key, highlight)
            for mesh_id in (iris, highlight):
                if meshes[mesh_id]["mask_ids"] != [mask]:
                    record(f"{side}_wrong_mask", key, mesh_id)
                if require_closed_opacity and key[open_index] == 0 and meshes[mesh_id]["opacity"] != 0:
                    record(f"{side}_nonzero_closed_opacity", key, mesh_id)
            # Check both extremes in all contexts, including diagonal gaze and winking.
            for index, direction in enumerate((1, -1)):
                value, axis_id = key[index], ids[index]
                axis = axes[axis_id]
                origin_key = (*key[:index], axis["default"], *key[index + 1:])
                delta = mean_shift(poses[origin_key][iris], meshes[iris])[index]
                if value in (axis["minimum"], axis["maximum"]):
                    sign = -1 if value < axis["default"] else 1
                    if delta * direction * sign < minimum_gaze:
                        record(f"{side}_{axis_id}_endpoint", key, iris)
                else:
                    axis_samples = sorted(axis["samples"])
                    previous = axis_samples[axis_samples.index(value) - 1]
                    next_value = axis_samples[axis_samples.index(value) + 1]
                    neighbor_keys = [(*key[:index], v, *key[index + 1:]) for v in (previous, next_value)]
                    before, after = [mean_shift(meshes[iris], poses[k][iris])[index] * direction
                                     for k in neighbor_keys]
                    if before > tolerance or after < -tolerance:
                        record(f"{side}_{axis_id}_reversal", key, iris)

            open_samples = sorted(axes[ids[open_index]]["samples"])
            if key[open_index] == open_samples[0]:
                blink_keys = [(*key[:open_index], v, *key[open_index + 1:]) for v in open_samples]
                heights = [mask_height(poses[k][mask]) for k in blink_keys]
                if any(lower >= upper for lower, upper in zip(heights, heights[1:])):
                    record(f"{side}_mask_does_not_narrow", key, mask)

    for side, measurement in measurements.items():
        if measurement["max_iris_gaze_displacement_px"] < minimum_gaze:
            measurement["highlight_tracking_status"] = "unverified_iris_stationary"
        elif f"{side}_highlight_tracking" in issues:
            measurement["highlight_tracking_status"] = "drift_detected"
        else:
            measurement["highlight_tracking_status"] = "within_tolerance"

    return {"status": "pass" if not issues else "fail", "model_sha256": data["model_sha256"],
            "pose_count": len(poses), "axis_samples": {k: v["samples"] for k, v in axes.items()},
            "mesh_count": len(baseline), "tracking_tolerance_px": tolerance, "minimum_gaze_px": minimum_gaze,
            "require_closed_opacity": require_closed_opacity,
            "eyes": measurements, "sway": {"artmesh": sway_mesh, "endpoint_max_displacements_px": sway_extents},
            "issues": issues, "scope": "Cubism Core geometry and mask bindings"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("grid", type=Path, help="JSON from DumpCubismMeshes --grid")
    parser.add_argument("--model", type=Path, help="verify the grid came from this .moc3")
    parser.add_argument("--left", nargs=3, metavar=("IRIS", "HIGHLIGHT", "MASK"), required=True)
    parser.add_argument("--right", nargs=3, metavar=("IRIS", "HIGHLIGHT", "MASK"), required=True)
    parser.add_argument("--sway-parameter", default="ParamHairFront")
    parser.add_argument("--sway-mesh", required=True)
    parser.add_argument("--tracking-tolerance", type=float, default=0.25)
    parser.add_argument("--minimum-gaze", type=float, default=1.0)
    parser.add_argument("--require-closed-opacity", action="store_true",
                        help="require iris and highlight opacity of zero whenever their eye is fully closed")
    parser.add_argument("--out", type=Path, help="write report as UTF-8 JSON")
    args = parser.parse_args()
    try:
        data = json.loads(args.grid.read_bytes())
        if args.model and hashlib.sha256(args.model.read_bytes()).hexdigest() != data["model_sha256"]:
            raise ValueError("pose grid belongs to a different .moc3")
        report = check_gaze(data, {"left": args.left, "right": args.right}, args.sway_parameter,
                            args.sway_mesh, args.tracking_tolerance, args.minimum_gaze,
                            require_closed_opacity=args.require_closed_opacity)
        report_text = json.dumps(report, indent=2) + "\n"
        if args.out:
            args.out.write_text(report_text, encoding="utf-8")
        else:
            print(report_text, end="")
    except (OSError, ValueError, KeyError, TypeError) as error:
        parser.error(str(error))
    return int(report["status"] != "pass")


if __name__ == "__main__":
    raise SystemExit(main())
