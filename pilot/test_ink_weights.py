import unittest

from ink_weights import make_ink_weight_edit


class InkWeightTests(unittest.TestCase):
    def setUp(self):
        self.samples = [[1, 2, 0.3], [5, 2, 0.8]]
        self.guide = [[0, 0], [5, 5]]
        self.plan = {"layers": [{"id": "ink", "marks": [
            {"id": "edge", "stage": "lineart", "source": "shape", "stroke": 2},
            {"id": "detail", "stage": "lineart", "path": "M 1 2 L 5 2", "stroke": 1, "opacity_q16": 32000},
            {"id": "fold", "stage": "lineart", "pressure_stroke": {"max_width_px": 2, "samples": self.samples}},
            {"id": "grain", "stage": "lineart", "hatch": {"line_width_px": 0.8, "guide": self.guide}},
            {"id": "fill", "stage": "lineart", "source": "shape"},
            {"id": "wash", "stage": "shade", "stroke": 1},
        ]}]}
        self.identity = {"project_id": "drawing", "revision": {"number": 5}}

    def test_rescales_width_without_rewriting_authored_centerlines(self):
        request = make_ink_weight_edit(self.plan, self.identity, [{"layers": ["ink"], "width_scale": 0.5}])
        self.assertEqual(request["allowed_write_ids"], ["detail", "edge", "fold", "grain"])
        self.assertEqual(request["base_revision"], 5)
        ops = {op["part_id"]: op for op in request["ops"]}
        self.assertEqual(ops["edge"]["stroke_width_px"], 1)
        self.assertEqual(ops["detail"]["stroke_width_px"], 0.5)
        self.assertEqual(ops["fold"]["pressure_stroke"], {"max_width_px": 1, "samples": self.samples})
        self.assertEqual(ops["grain"]["hatch"], {"line_width_px": 0.4, "guide": self.guide})
        self.assertEqual(self.plan["layers"][0]["marks"][2]["pressure_stroke"]["max_width_px"], 2)

    def test_opacity_can_target_only_open_path_strokes(self):
        request = make_ink_weight_edit(self.plan, self.identity, [
            {"layers": ["ink"], "kinds": ["path_stroke"], "opacity_scale": 0.75},
        ])
        self.assertEqual(request["allowed_write_ids"], ["detail"])
        self.assertEqual(request["ops"], [{"op": "set_opacity", "part_id": "detail", "opacity_q16": 24000}])

    def test_rejects_overlapping_rules(self):
        with self.assertRaisesRegex(ValueError, "more than one rule: detail"):
            make_ink_weight_edit(self.plan, self.identity, [
                {"layers": ["ink"], "kinds": ["path_stroke"], "width_scale": 0.5},
                {"layers": ["ink"], "opacity_scale": 0.5},
            ])
