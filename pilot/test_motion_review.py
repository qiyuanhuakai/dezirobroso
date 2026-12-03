import unittest

import numpy as np

from motion_review import assess


class MotionReviewTest(unittest.TestCase):
    def setUp(self):
        self.neutral = np.zeros((96, 96, 4), dtype=np.uint8)
        self.neutral[6:90, 6:90] = [221, 191, 185, 255]

    def test_crack_is_separate_from_motion_of_the_outer_edge(self):
        frame = np.roll(self.neutral, 4, axis=1)
        frame[28:51, 39:41, 3] = 80
        report, _, (mask, _) = assess(self.neutral, [("turn", frame), ("reset", self.neutral)],
                                      {"shoulder": [25, 25, 57, 58]}, margin_px=7)
        self.assertEqual(report["frames"]["turn"]["regions"]["shoulder"]["gap_px"], 46)
        self.assertEqual(report["frames"]["reset"]["whole"]["gap_px"], 0)
        self.assertEqual(report["variable_thinning_px"], 46)
        self.assertEqual(int(mask.sum()), 46)

    def test_detects_a_detail_that_stays_still_while_its_driver_moves(self):
        rng = np.random.default_rng(15)
        pattern = rng.integers(45, 210, size=(10, 10, 3), dtype=np.uint8)
        self.neutral[28:38, 26:36, :3] = pattern
        self.neutral[60:70, 27:37, :3] = pattern[::-1]
        frame = self.neutral.copy()
        frame[28:38, 26:36, :3] = [221, 191, 185]
        frame[28:38, 33:43, :3] = pattern
        links = {"lock": {"driver": [26, 28, 36, 38], "follower": [27, 60, 37, 70], "search_px": 12}}
        report, _, _ = assess(self.neutral, [("turn", frame)], {}, links, margin_px=7)
        self.assertEqual(report["frames"]["turn"]["attachments"]["lock"]["status"], "follower_stationary")

    def test_existing_opening_can_move_without_reporting_thinning(self):
        self.neutral[27:69, 31:43, 3] = 0
        frame = np.roll(self.neutral, 4, axis=1)
        report, _, _ = assess(self.neutral, [("hold", self.neutral), ("turn", frame)], {}, margin_px=7)
        self.assertEqual(report["frames"]["hold"]["whole"]["thinned_px"], 0)
        self.assertEqual(report["frames"]["turn"]["whole"]["thinned_px"], 0)

    def test_opaque_clothing_seam_detected_without_alpha_loss(self):
        frame = self.neutral.copy()
        frame[30:65, 45:48, :3] = [63, 46, 51]
        report, _, (_, dark) = assess(self.neutral, [("turn", frame)],
                                      {"shoulder": [32, 21, 65, 70]}, margin_px=7)
        stats = report["frames"]["turn"]["regions"]["shoulder"]
        self.assertEqual(stats["gap_px"], 0)
        self.assertGreater(stats["new_dark_stroke_px"], 75)
        self.assertTrue(dark.any())
