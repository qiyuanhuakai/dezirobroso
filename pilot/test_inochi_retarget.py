import copy
import unittest

from inochi_retarget import retarget_rig


class RetargetRigTests(unittest.TestCase):
    def setUp(self):
        self.rig = {
            "parameters": [
                {"name": "Tilt", "keys": [-1, 0, 1],
                 "channels": [{"part_id": "head", "property": "rotate_z", "values": [-0.2, 0, 0.2]},
                              {"part_id": "old-comb", "property": "opacity", "values": [1, 1, 1]}],
                 "tracking": {"source": "Head", "kind": "bone_roll", "input_range": [-25, 25]}},
                {"name": "Swing", "translations": [
                    {"part_id": "old-comb", "at_negative_xy_px": [-2, 0], "at_positive_xy_px": [3, 0]}]},
                {"name": "Fabric", "keys": [0, 1], "deformations": [
                    {"part_id": "old-comb", "offsets_xy_px": [
                        [[0, 0]] * 4, [[0, 0], [0, 0], [1, 0], [1, 0]]]}]},
            ],
            "meshes": {"old-comb": {"rows": 2, "columns": 2}},
            "pivots_xy_px": {"old-comb": [430, 150]},
            "groups": [{"id": "head", "name": "Head", "part_ids": ["face", "old-comb"], "pivot_xy_px": [512, 250]}],
        }

    def test_retarget_preserves_curves_and_tracking_in_all_reference_fields(self):
        original = copy.deepcopy(self.rig)
        retarget_rig(self.rig, {"old-comb": "new-comb"})
        expected = copy.deepcopy(original)
        expected["parameters"][0]["channels"][1]["part_id"] = "new-comb"
        expected["parameters"][1]["translations"][0]["part_id"] = "new-comb"
        expected["parameters"][2]["deformations"][0]["part_id"] = "new-comb"
        expected["meshes"] = {"new-comb": {"rows": 2, "columns": 2}}
        expected["pivots_xy_px"] = {"new-comb": [430, 150]}
        expected["groups"][0]["part_ids"][1] = "new-comb"
        self.assertEqual(self.rig, expected)

    def test_retarget_rejects_collisions_before_rewriting_the_rig(self):
        original = copy.deepcopy(self.rig)
        for destination in ("face", "head", "root"):
            with self.subTest(destination=destination), self.assertRaises(ValueError):
                retarget_rig(self.rig, {"old-comb": destination})
            self.assertEqual(self.rig, original)
