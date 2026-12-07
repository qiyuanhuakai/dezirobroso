from copy import deepcopy
from pathlib import Path
import json
import unittest

from pet_authoring import accessory_template, repair_folds, _safe_factor
from pet_rig import mesh_topology

TRI = {"xy": [0, 0, 0, 1, 1, 0], "uv": [0, 0, 0, 1, 1, 0], "indices": [0, 1, 2]}
ZERO = [[0, 0], [0, 0], [0, 0]]
FOLD = [[0, 0], [0, -2], [-4, 0]]


class Authoring(unittest.TestCase):
    def test_interior_fold(self):
        # Both endpoints have positive signed area. The interval folds at t=.375.
        for ny, keys in ((1, [ZERO, FOLD]), (2, [ZERO, ZERO, FOLD, FOLD])):
            limit = _safe_factor(TRI, (1, 1), keys, ny, .08)
            self.assertTrue(.20 < limit < .25)
            self.assertAlmostEqual((1-4*limit)*(1-2*limit), .08, places=7)
        self.assertEqual(_safe_factor(TRI, (1, 1), [ZERO, [[5, 3]]*3], 1, .08), 1)

    def test_repair_scope_and_pose(self):
        param = {"name": "Swing", "id": "a", "keys": [-2, 4], "keys_y": [-3, 1],
                 "deformations": [{"part_id": "p", "offsets_xy_px": [ZERO, ZERO, FOLD, FOLD]}]}
        source = {"parameters": [param, {"id": "b", "name": "cloth", "pet_role": "ClothVertex"}],
                  "meshes": {"p": {"topology": TRI}}, "rest_v1": {"p": {"crop_xyxy_px": [8, 16, 9, 17]}}}
        baseline = deepcopy(source)
        finding = {"parameter": "Swing", "node_id": 4, "triangle": 0, "axis_position": .375,
                   "axis_position_y": .75, "signed_area_ratio": -.125}
        report = {"examples": [finding, finding, dict(finding, parameter="cloth")]}
        rig, changes, skipped, poses = repair_folds(source, report, {4: "p"})
        self.assertEqual(source, baseline)
        self.assertEqual(len(changes), 1)
        self.assertEqual(poses, [{"pose": {"Swing": [.25, 0]}}])
        self.assertEqual(skipped[0]["parameter_id"], "b")
        self.assertEqual(rig["rest_v1"], source["rest_v1"])
        self.assertEqual(rig["parameters"][1], source["parameters"][1])
        with self.assertRaises(ValueError):
            repair_folds(source, report, {4: "p"}, floor=float("nan"))

    def test_accessory_does_not_move_root(self):
        for name, support, ornament in (("shell-notes", "a7b430", "cc8567"), ("tide-light", "d326da", "1f9669")):
            source = json.loads((Path(__file__).resolve().parents[1] / "examples" / name / "plan.json").read_bytes())["inochi_rig"]
            def find(prefix):
                return next(k for k in source["rest_v1"] if k.startswith(prefix))
            parts = {"support": find(support), "ornament": find(ornament)}
            copy = deepcopy(source)
            rig, info = accessory_template(source, parts, [.2, .4])
            mirror, other = accessory_template(source, parts, [.2, .4], mirror=True)
            self.assertEqual(info["parameter_id"], other["parameter_id"])
            self.assertEqual(other["anchor"], [.8, .4])
            self.assertEqual(copy, source)
            left = rig["parameters"][-1]["deformations"][0]["offsets_xy_px"]
            right = mirror["parameters"][-1]["deformations"][0]["offsets_xy_px"]
            xy = mesh_topology(rig["meshes"][parts["ornament"]])["xy"]
            for i, y in enumerate(xy[1::2]):
                self.assertEqual(left[2][i][0], -right[2][i][0])
                self.assertEqual(left[1][i], [0, 0])
                if y == 0:
                    self.assertEqual(left[2][i], [0, 0])
            self.assertTrue(any(delta[0] > 0 for delta in left[2]))
