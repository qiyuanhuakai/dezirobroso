import json
from pathlib import Path
import tempfile
import unittest

from PIL import Image

from suggest_paint_color import MAX_SAMPLE_POINTS, diagnostic_probe, identify_missing_mark, sampling_grid, swatch_improves


class SamplingGridTests(unittest.TestCase):
    def test_even_stride_still_has_two_interleaved_groups(self):
        for rect in ((403, 711, 9, 10), (10, 12, 22, 22), (0, 0, 4096, 1), (20, 16, 3000, 3500)):
            with self.subTest(rect=rect):
                x, y, w, h = rect
                grid = sampling_grid(rect)
                self.assertLessEqual(len(grid), MAX_SAMPLE_POINTS)
                self.assertEqual(len({pt for pt, _ in grid}), len(grid))
                self.assertEqual({fold for _, fold in grid}, {0, 1})
                self.assertTrue(all(x <= a < x+w and y <= b < y+h for (a, b), _ in grid))


class ProbeTests(unittest.TestCase):
    def test_single_mark_is_selected_from_missing_pixels_only(self):
        grid = [((0, 0), 0), ((1, 0), 1), ((2, 0), 0)]

        def hit(mark):
            return {"alpha_q16": 65535, "object": {"id": mark, "kind": "mark",
                    "edit_operations": ["set_material_rgb"], "required_write_ids": [mark]}}

        hits = {(0, 0): hit("center"), (1, 0): hit("center"), (2, 0): hit("petal")}
        mask = Image.new("L", (3, 1), 255)
        mask.putpixel((2, 0), 0)
        status, choices = identify_missing_mark(grid, hits, mask, (0, 0))
        self.assertIsNone(status)
        self.assertEqual(choices, [{"id": "center", "missing_sample_hits": 2, "can_recolor": True}])
        mask.putpixel((2, 0), 255)
        self.assertEqual(identify_missing_mark(grid, hits, mask, (0, 0))[0], "ambiguous_mark")

    def test_diagnostic_probe_refuses_stale_revision_or_wrong_reference(self):
        identity = {"project_id": "peach", "revision_id": "r001", "revision": {"number": 1}, "render_profile": "cpu"}
        reference = {"sha256": "source"}
        data = {"format": "dezirobroso-reference-diagnostics-v1", "canvas_size": [20, 20], "reference": reference,
                "settings": {"alpha_mode": "stored-rgb", "background_rgb": None},
                "project_linking": {"sources": {"draft": {**identity, "verified_matching_rgba_pixels": True}}},
                "color_probes": {"probes": {"gold": {"box_xyxy": [1, 1, 4, 4], "swatch_rgb": [255, 200, 100],
                                                    "max_channel_delta": 14, "draft": {}}}}}
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "diagnostics.json"
            path.write_text(json.dumps(data), encoding="utf-8")
            self.assertEqual(diagnostic_probe(path, "gold", identity, reference, (20, 20))[1], "stored-rgb")
            with self.assertRaisesRegex(ValueError, "current project revision"):
                diagnostic_probe(path, "gold", {**identity, "revision_id": "r002"}, reference, (20, 20))
            with self.assertRaisesRegex(ValueError, "different reference"):
                diagnostic_probe(path, "gold", identity, {"sha256": "other"}, (20, 20))

    def test_extra_pixels_can_outweigh_added_shared_pixels(self):
        before = {"reference_match_pixels": 20, "shared_match_pixels": 10, "extra_match_pixels": 0}
        self.assertFalse(swatch_improves(before, {**before, "shared_match_pixels": 12, "extra_match_pixels": 5}))
        self.assertTrue(swatch_improves(before, {**before, "shared_match_pixels": 12, "extra_match_pixels": 3}))


if __name__ == "__main__":
    unittest.main()
