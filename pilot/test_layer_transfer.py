import copy
import unittest

from layer_transfer import build_layer_transfer


BASE = {"project_id": "trial", "revision": {"number": 4}}
OLD_PATH = "M 0 0 L 5 0 L 0 5 Z"
NEW_PATH = "M 0 0 L 8 0 L 0 8 Z"


class LayerTransferTests(unittest.TestCase):
    def test_conflicting_shape_keeps_target_geometry_and_moves_source_and_mask(self):
        target = {"canvas": [32, 32], "shapes": {"curve": {"path": OLD_PATH}}, "layers": [
            {"id": "face", "name": "Face", "locked": True, "marks": [
                {"id": "portrait-outline", "source": "curve"}]},
        ]}
        donor = {"canvas": [32, 32], "shapes": {"curve": {"path": NEW_PATH}}, "layers": [
            {"id": "mantle", "name": "Mantle", "marks": [
                {"id": "seam", "source": "curve", "clip": "curve", "override_path": OLD_PATH}]},
        ]}
        original_target, original_donor = copy.deepcopy((target, donor))
        request, info = build_layer_transfer(target, donor, BASE, ["mantle"], [], "face")
        shape, layer = request["ops"]
        alias = info["shape_aliases"]["curve"]
        self.assertEqual(shape, {"op": "add_shape", "part_id": alias, "path": {"target": "shape", "value": NEW_PATH}})
        self.assertEqual(layer["layer"]["marks"], [
            {"id": "seam", "source": alias, "clip": alias, "override_path": OLD_PATH}])
        self.assertEqual(set(request["allowed_write_ids"]), {"mantle", "seam", alias})
        self.assertEqual((target, donor), (original_target, original_donor))

    def test_transfer_rejects_an_unmapped_removed_animated_layer(self):
        target = {"canvas": [32, 32], "shapes": {}, "layers": [
            {"id": "old", "name": "Flower", "marks": [{"id": "petal"}]},
        ], "motion_parts": [{"id": "motion-flower", "name": "Flower movement", "mark_ids": ["petal"]}]}
        donor = {"canvas": [32, 32], "shapes": {}, "layers": [
            {"id": "new", "name": "Comb", "marks": [{"id": "comb"}]},
        ]}
        with self.assertRaisesRegex(ValueError, "Flower movement"):
            build_layer_transfer(target, donor, BASE, ["new"], ["old"], "")
        updated = [{"id": "motion-comb", "name": "Comb movement", "mark_ids": ["comb"]}]
        request, _ = build_layer_transfer(target, donor, BASE, ["new"], ["old"], "", updated)
        self.assertEqual(request["ops"][-1]["motion_parts"], updated)
        self.assertTrue({"motion-parts", "motion-part:motion-flower", "motion-part:motion-comb"} <=
                        set(request["allowed_write_ids"]))
