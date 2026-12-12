import argparse
import hashlib
import json
import tempfile
import unittest
from pathlib import Path

from PIL import Image

from rank_reference_previews import rank_previews


class RankReferencePreviewsTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.path = Path(temporary.name)
        self.reference = Image.new("RGBA", (24, 24), (100, 100, 100, 255))
        self.baseline = self.reference.copy()
        self.baseline.putpixel((4, 6), (160, 100, 100, 255))
        self.baseline.putpixel((6, 6), (130, 100, 100, 255))
        self.args = argparse.Namespace(reference=self.path / "reference.png", baseline=self.path / "baseline.png",
                                       regions=self.path / "regions.json", focus="brow", previews=[], focus_mask=None,
                                       background="#ffffff", alpha_mode="composite")
        self.reference.save(self.args.reference)
        self.baseline.save(self.args.baseline)
        self.args.regions.write_text(json.dumps({"brow": [2, 2, 12, 12]}), encoding="utf-8")

    def preview(self, name, edits, base_hash="a" * 64):
        profile = "fixture"
        header = f'dezirobroso-render-v1\n"{profile}"\n24 24\nstraight-alpha RGBA8\n'.encode("ascii")
        draft = self.baseline.copy()
        for xy, rgba in edits.items():
            draft.putpixel(xy, rgba)
        xs, ys = zip(*edits)
        metadata = {
            "render_profile": profile,
            "base": {"number": 2, "blob_sha256": base_hash},
            "candidate_digest": hashlib.sha256(name.encode()).hexdigest(),
            "baseline_render_digest": hashlib.sha256(header + self.baseline.tobytes()).hexdigest(),
            "candidate_render_digest": hashlib.sha256(header + draft.tobytes()).hexdigest(),
            "changed_pixels": len(edits),
            "bounds_xywh": [min(xs), min(ys), max(xs) - min(xs) + 1, max(ys) - min(ys) + 1],
        }
        folder = self.path / name
        folder.mkdir()
        draft.save(folder / "preview.png")
        (folder / "observation.json").write_text(json.dumps(metadata), encoding="utf-8")
        return folder

    def test_ranking_uses_fixed_focus_and_excludes_pixel_spill(self):
        correct = (100, 100, 100, 255)
        a, b, excluded = (4, 6), (6, 6), (5, 7)
        weak = self.preview("weak", {a: (130, 100, 100, 255)})
        best = self.preview("best", {a: correct, b: correct})
        spill = self.preview("spill", {a: correct, b: correct, excluded: (99, 100, 100, 255)})
        worse = self.preview("worse", {a: (190, 100, 100, 255)})
        mask = Image.new("L", self.reference.size)
        for xy in (a, b):
            mask.putpixel(xy, 255)
        self.args.focus_mask = self.path / "mask.png"
        mask.save(self.args.focus_mask)
        self.args.previews = [spill, weak, worse, best]

        report = rank_previews(self.args)
        self.assertEqual(report["focus"]["sample_pixels"], 2)
        self.assertEqual(report["selected_preview"], str(best))
        self.assertEqual(report["ranked_previews"], [str(best), str(weak)])
        self.assertEqual(report["candidates"][0]["changed_outside_focus"], {"pixels": 1, "bounds_xyxy": [5, 7, 6, 8]})
        self.assertEqual([item["total_channel_error_delta"] for item in report["candidates"]], [-90, -30, 30, -90])
        self.assertEqual(report["candidates"][3]["changed_inside_focus"]["lower_error"], 2)

        self.args.previews = [worse, spill]
        result = rank_previews(self.args)
        self.assertEqual(result["status"], "keep_baseline")
        self.assertIsNone(result["selected_preview"])

    def test_same_pixels_with_different_base_snapshot_are_rejected(self):
        self.args.previews = [self.preview("first", {(4, 6): (100, 100, 100, 255)}),
                              self.preview("other", {(4, 6): (100, 100, 100, 255)}, base_hash="b" * 64)]
        with self.assertRaisesRegex(ValueError, "does not share the same baseline project snapshot"):
            rank_previews(self.args)


if __name__ == "__main__":
    unittest.main()
