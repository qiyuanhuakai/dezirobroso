import tempfile
import unittest
from pathlib import Path

from PIL import Image

from reference_registration import fit_registration, register_reference


class ReferenceRegistrationTests(unittest.TestCase):
    def test_translation_preserves_native_pixels_and_position(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = Image.new("RGBA", (12, 9))
            source.putpixel((6, 5), (177, 25, 53, 170))
            source.save(root / "source.png")
            Image.new("RGB", (5, 4)).save(root / "canvas.png")
            landmarks = {
                "post": {"canvas_xy": [0, 0], "source_xy": [4, 3]},
                "rope": {"canvas_xy": [3, 2], "source_xy": [7, 5]},
                "rail": {"canvas_xy": [0, 3], "source_xy": [4, 6]},
            }
            paths = (root / "source.png", root / "canvas.png", landmarks, root / "review")
            result = register_reference(*paths)
            self.assertEqual(result["native_box_xyxy"], (4, 3, 9, 7))
            self.assertEqual(result["source_pixels_per_canvas_pixel"], 1)
            self.assertAlmostEqual(result["fitted_landmark_rms_canvas_px"], 0)
            self.assertEqual(result["landmark_footprint"], {
                "hull_canvas_xy": [(0, 0), (3, 2), (0, 3)],
                "area_canvas_px2": 4.5,
                "canvas_area_fraction": 0.225,
            })
            with Image.open(result["native"]) as native, Image.open(result["aligned"]) as aligned:
                self.assertEqual(native.tobytes(), source.crop((4, 3, 9, 7)).tobytes())
                self.assertEqual(aligned.getpixel((2, 2)), source.getpixel((6, 5)))
            with self.assertRaises(FileExistsError):
                register_reference(*paths)

    def test_rotated_and_scaled_pixel_centers(self):
        landmarks = {
            "post": {"canvas_xy": [0, 0], "source_xy": [12, 3]},
            "rope": {"canvas_xy": [3, 0], "source_xy": [12, 9]},
            "rail": {"canvas_xy": [0, 2], "source_xy": [8, 3]},
        }
        transform, result = fit_registration(landmarks, (4, 3), (16, 16))
        for got, expected in zip(transform, (0, -2, 13.5, 2, 0, 2.5)):
            self.assertAlmostEqual(got, expected)
        self.assertEqual(result["native_box_xyxy"], (7, 2, 14, 11))
        self.assertAlmostEqual(result["fitted_landmark_rms_canvas_px"], 0)

    def test_dense_registration_samples_the_native_source_directly(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = Image.new("RGBA", (24, 18), "#efdbb4")
            source.putpixel((9, 7), (30, 40, 50, 255))
            source.save(root / "source.png")
            Image.new("RGB", (5, 4)).save(root / "canvas.png")
            landmarks = {"post": {"canvas_xy": (0, 0), "source_xy": (4.5, 2.5)},
                         "rail": {"canvas_xy": (4, 3), "source_xy": (12.5, 8.5)}}
            report = register_reference(root / "source.png", root / "canvas.png", landmarks, root / "review",
                                        sample_scale=2)
            self.assertEqual(report["aligned_sample_scale"], 2)
            self.assertEqual(report["landmark_footprint"], {
                "hull_canvas_xy": [(0, 0), (4, 3)],
                "area_canvas_px2": 0,
                "canvas_area_fraction": 0,
            })
            with Image.open(report["aligned"]) as aligned:
                self.assertEqual(aligned.size, (10, 8))
                self.assertEqual(aligned.tobytes(), source.crop((4, 2, 14, 10)).tobytes())

    def test_out_of_frame_fit_is_rejected(self):
        landmarks = {
            "post": {"canvas_xy": [0, 0], "source_xy": [3, 3]},
            "rope": {"canvas_xy": [1, 1], "source_xy": [4, 4]},
        }
        with self.assertRaisesRegex(ValueError, "extends outside"):
            fit_registration(landmarks, (5, 5), (6, 6))

    def test_crop_aligns_partial_plate_in_full_canvas_coordinates(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = Image.new("RGBA", (20, 16), "#ded0b1")
            source.paste("#483931", (7, 4, 9, 10))
            source.save(root / "plate.png")
            Image.new("RGB", (100, 80)).save(root / "canvas.png")
            anchors = {
                "beam": {"canvas_xy": (45, 31), "source_xy": (4.5, 2.5)},
                "post": {"canvas_xy": (50, 34), "source_xy": (14.5, 8.5)},
                "rail": {"canvas_xy": (48, 36), "source_xy": (10.5, 12.5)},
            }
            box = [46, 32, 50, 35]
            result = register_reference(root / "plate.png", root / "canvas.png", anchors,
                                        root / "review", canvas_box=box, sample_scale=2)
            self.assertEqual(result["canvas_box_xyxy"], tuple(box))
            self.assertEqual(result["native_box_xyxy"], (6, 4, 14, 10))
            self.assertEqual(result["landmarks"]["beam"]["canvas_xy"], (45, 31))
            with Image.open(result["aligned"]) as aligned:
                self.assertEqual(aligned.tobytes(), source.crop((6, 4, 14, 10)).tobytes())
            with self.assertRaisesRegex(ValueError, "canvas_box"):
                fit_registration(anchors, (100, 80), source.size, canvas_box=[46, 32, 105, 35])

    def test_artwork_panel_excludes_printed_caption(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            source = Image.new("RGBA", (12, 9), "#ef78b5")
            panel = (4, 3, 9, 7)
            ink = (136, 108, 79, 255)
            source.paste(ink, panel)
            source_path, canvas_path = root / "source.png", root / "canvas.png"
            source.save(source_path)
            Image.new("RGB", (5, 4)).save(canvas_path)
            landmarks = {"post": {"canvas_xy": [0, 0], "source_xy": [4, 3]},
                         "rail": {"canvas_xy": [2, 2], "source_xy": [6, 5]}}
            with self.assertRaisesRegex(ValueError, "extends outside the source artwork panel"):
                register_reference(source_path, canvas_path, landmarks, root / "rejected",
                                   source_artwork_box=[4, 3, 8, 7])
            self.assertFalse((root / "rejected").exists())
            with self.assertRaisesRegex(ValueError, "Landmark 'post'.*outside"):
                fit_registration(landmarks, (5, 4), source.size, source_artwork_box=[5, 3, 10, 7])
            unbounded = register_reference(source_path, canvas_path, landmarks, root / "unbounded", sample_scale=2)
            report = register_reference(source_path, canvas_path, landmarks, root / "in-panel",
                                        sample_scale=2, source_artwork_box=list(panel))
            self.assertEqual(report["source_artwork_box_xyxy"], panel)
            self.assertEqual(report["source"]["size_px"], source.size)
            with Image.open(unbounded["aligned"]) as legacy, Image.open(report["aligned"]) as aligned:
                self.assertNotEqual(legacy.getpixel((0, 0)), ink)
                self.assertEqual(aligned.tobytes(), Image.new("RGBA", (10, 8), ink).tobytes())


if __name__ == "__main__":
    unittest.main()
