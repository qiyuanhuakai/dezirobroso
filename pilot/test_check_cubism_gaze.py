import itertools
import unittest

from check_cubism_gaze import GAZE_X, GAZE_Y, LEFT_OPEN, RIGHT_OPEN, check_gaze


EYES = {"left": ("left-iris", "left-highlight", "left-mask"),
        "right": ("right-iris", "right-highlight", "right-mask")}
AXES = (GAZE_X, GAZE_Y, LEFT_OPEN, RIGHT_OPEN, "Sway")


def mesh(mesh_id, x=0, y=0, height=3, mask=None, opacity=1):
    return {"id": mesh_id, "vertices_xy": [x, y, x + 2, y, x, y + height],
            "triangle_indices": [0, 1, 2], "mask_ids": [mask] if mask else [], "opacity": opacity}


def pose_grid():
    position = [-1, -0.5, 0, 0.5, 1]
    openness = [0, 0.5, 1]
    values = (position, position, openness, openness, [-1, 0, 1])
    axes = [dict(id=name, minimum=samples[0], maximum=samples[-1], default=default, samples=samples)
            for name, samples, default in zip(AXES, values, (0, 0, 1, 1, 0))]
    poses = []
    for x, y, left_open, right_open, sway in itertools.product(*values):
        meshes = [mesh("curl", x=5 * sway)]
        for side, open_value, base in (("left", left_open, 0), ("right", right_open, 20)):
            iris, highlight, mask = EYES[side]
            meshes.append(mesh(mask, x=base, height=0.5 + open_value * 4))
            opacity = int(open_value > 0)
            meshes.append(mesh(iris, x=base + x * 4, y=-y * 3, mask=mask, opacity=opacity))
            meshes.append(mesh(highlight, x=base + x * 4 + 1, y=-y * 3 - 1, height=1, mask=mask,
                               opacity=opacity))
        poses.append({"parameters": dict(zip(AXES, (x, y, left_open, right_open, sway))), "meshes": meshes})
    return {"model_sha256": "fixture", "axes": axes, "poses": poses}


class CheckGazeTest(unittest.TestCase):
    def test_passes_for_synchronized_gaze_and_blinks(self):
        report = check_gaze(pose_grid(), EYES, "Sway", "curl", require_closed_opacity=True)
        self.assertEqual(report["status"], "pass")
        self.assertEqual(report["pose_count"], 675)
        self.assertEqual(report["sway"]["endpoint_max_displacements_px"], [5, 5])

    def test_catches_issues_that_only_occur_at_a_mixed_pose(self):
        data = pose_grid()
        key = dict(zip(AXES, (-0.5, 1, 0, 0.5, 1)))
        meshes = next(pose["meshes"] for pose in data["poses"] if pose["parameters"] == key)
        for i, part in enumerate(meshes):
            if part["id"] == "left-iris":
                meshes[i] = mesh("left-iris", x=-6, y=-3, mask="left-mask")
            if part["id"] == "right-highlight":
                part["mask_ids"] = ["left-mask"]
            if part["id"] == "curl":
                part["vertices_xy"][5] = -3
        report = check_gaze(data, EYES, "Sway", "curl")
        self.assertEqual(report["status"], "fail")
        for issue in ("left_highlight_tracking", "right_wrong_mask", "mesh_winding_or_topology"):
            self.assertEqual(report["issues"][issue]["examples"][0]["parameters"], key)
        self.assertIn("left_ParamEyeBallX_reversal", report["issues"])

    def test_detects_closed_iris_still_opaque_with_valid_mask_binding(self):
        data = pose_grid()
        first = data["poses"][0]
        next(part for part in first["meshes"] if part["id"] == "left-iris")["opacity"] = 1
        self.assertEqual(check_gaze(data, EYES, "Sway", "curl")["status"], "pass")
        issues = check_gaze(data, EYES, "Sway", "curl", require_closed_opacity=True)["issues"]
        self.assertEqual(issues, {"left_nonzero_closed_opacity": {"count": 1, "examples": [
            {"artmesh": "left-iris", "parameters": first["parameters"]},
        ]}})

    def test_partial_grid_cannot_pass(self):
        data = pose_grid()
        data["poses"].pop()
        with self.assertRaisesRegex(ValueError, "missing 1 combinations"):
            check_gaze(data, EYES, "Sway", "curl")


if __name__ == "__main__":
    unittest.main()
