import unittest

import numpy as np

from likeness_review import compare


class LikenessReviewTest(unittest.TestCase):
    def setUp(self):
        self.reference = np.zeros((72, 72, 4), dtype=np.uint8)
        self.reference[8:64, 8:64] = [224, 200, 199, 255]
        self.reference[13:59, 31:34, :3] = [63, 43, 51]
        self.regions = {"stroke": [20, 15, 46, 56]}

    def test_identical_has_zero_color_error_and_full_overlap(self):
        same, _ = compare(self.reference, self.reference, self.regions)
        self.assertEqual(same["whole"]["silhouette"]["iou"], 1)
        self.assertEqual(same["whole"]["color"]["delta_e00_p95"], 0)
        self.assertEqual(same["regions"]["stroke"]["structure"]["recall"], 1)

    def test_color_shift_preserves_line_and_silhouette_diagnostics(self):
        recolored = self.reference.copy()
        recolored[8:64, 8:64, 2] -= 28
        result, _ = compare(self.reference, recolored, self.regions)
        self.assertEqual(result["whole"]["silhouette"]["iou"], 1)
        self.assertEqual(result["regions"]["stroke"]["structure"]["recall"], 1)
        self.assertGreater(result["whole"]["color"]["delta_e00_p50"], 8)

    def test_moved_stroke_is_visible_as_missing_and_extra(self):
        moved = self.reference.copy()
        moved[13:59, 31:34, :3] = [224, 200, 199]
        moved[13:59, 37:40, :3] = [63, 43, 51]
        result, masks = compare(self.reference, moved, self.regions)
        self.assertEqual(result["whole"]["silhouette"]["iou"], 1)
        self.assertLess(result["regions"]["stroke"]["structure"]["recall"], .2)
        self.assertTrue(masks["missing_lines"].any())
        self.assertTrue(masks["extra_lines"].any())


if __name__ == "__main__":
    unittest.main()
