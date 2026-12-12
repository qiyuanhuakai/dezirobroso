import unittest

from PIL import Image, ImageDraw

from reference_style import compare_samples


class ReferenceStyleTests(unittest.TestCase):
    def test_coarse_value_separates_global_bias_from_spatial_difference(self):
        reference = Image.new("RGB", (160, 96), (120, 120, 120))
        biased = Image.new("RGB", reference.size, (132, 132, 132))
        patterned = Image.new("RGB", reference.size, (100, 100, 100))
        ImageDraw.Draw(patterned).rectangle((80, 0, 159, 95), fill=(140, 140, 140))
        sample = compare_samples({"area": [0, 0, 160, 96]}, reference, patterned, biased)["regions"]["area"]
        values = sample["coarse_value_differences"]
        self.assertEqual(values["baseline"], {
            "mean_signed_delta": 12, "mean_absolute_delta": 12, "centered_rms_delta": 0,
        })
        self.assertAlmostEqual(values["draft"]["mean_signed_delta"], 0, delta=.1)
        self.assertGreater(values["draft"]["centered_rms_delta"], 12)

    def test_equal_value_can_have_different_fine_lines(self):
        reference = Image.new("RGB", (64, 64), (135, 135, 135))
        drawing = ImageDraw.Draw(reference)
        for y in range(3, 64, 6):
            drawing.line((0, y, 63, y), fill=(105, 105, 105))
        draft = Image.new("RGB", reference.size, (130, 130, 130))
        regions = {"fabric": [5, 5, 59, 59]}
        sample = compare_samples(regions, reference, draft, baseline=reference)["regions"]["fabric"]
        self.assertAlmostEqual(sample["reference"]["value_p10_p50_p90"][1], 130, delta=2)
        self.assertEqual(sample["draft"]["value_p10_p50_p90"], [130, 130, 130])
        self.assertGreater(sample["reference"]["fine_contrast_mean"], 0)
        self.assertGreater(sample["reference"]["dark_detail_coverage"], 0)
        self.assertEqual(sample["draft"]["fine_contrast_mean"], 0)
        self.assertEqual(sample["baseline"], sample["reference"])
