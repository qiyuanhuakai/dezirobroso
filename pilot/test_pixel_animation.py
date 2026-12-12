import json
from pathlib import Path
import struct
import tempfile
import unittest

from PIL import Image

from pixel_animation import FORMAT, assemble_project_timeline, export_animation, read_animation
from pixel_art import palette_document, pixel_plan


class PixelAnimationTest(unittest.TestCase):
    def test_assemble_saved_poses_shares_unchanged_cels_and_preserves_blank_layer(self):
        def make_plan(accent, cell_size, name="Accent"):
            grid = palette_document("Pose", [("Base", [["#006030", None]]), (name, [[None, accent]])])
            return pixel_plan(grid, cell_size)

        plans = {"a": make_plan("#fde100", 3), "b": make_plan(None, 1)}
        poses = {"ready": "a", "hidden": "b"}
        actions = [{"name": "blink", "loop": False, "frames": [
            {"pose": "ready", "duration_ms": 330}, {"pose": "hidden", "duration_ms": 120},
        ]}]

        def read_pose(key):
            return plans[key], {"revision_id": key}

        with tempfile.TemporaryDirectory() as temp:
            directory = Path(temp)
            result = assemble_project_timeline(directory, poses, actions, read_pose)
            saved = Path(result["timeline"])
            timeline = json.loads(saved.read_text(encoding="utf-8"))
            self.assertEqual(timeline["size"], [2, 1])
            self.assertEqual(timeline["poses"]["ready"]["Base"], timeline["poses"]["hidden"]["Base"])
            self.assertNotIn("Accent", timeline["poses"]["hidden"])
            self.assertEqual(result["unique_cels"], 2)
            self.assertEqual(result["actions"], [{"name": "blink", "from": 0, "to": 1, "loop": False}])
            self.assertIsNone(read_animation(saved).frames[1].cels[1])
            receipts = json.loads(Path(result["source_revisions"]).read_text(encoding="utf-8"))
            self.assertEqual(receipts, {"ready": {"revision_id": "a"}, "hidden": {"revision_id": "b"}})

            invalid = directory / "invalid"
            invalid.mkdir()
            plans["b"] = make_plan(None, 1, "Different")
            with self.assertRaisesRegex(ValueError, "same native grid and drawing layers"):
                assemble_project_timeline(invalid, poses, actions, read_pose)
            self.assertEqual(list(invalid.iterdir()), [])

    def test_exports_layered_timeline_and_sheet_with_native_pixels(self):
        with tempfile.TemporaryDirectory() as temp:
            folder = Path(temp)
            Image.new("RGBA", (2, 2), "#006030").save(folder / "body.png")
            accent = Image.new("RGBA", (2, 2))
            accent.putpixel((0, 0), (255, 240, 31, 255))
            accent.save(folder / "accent.png")
            timeline = folder / "timeline.json"
            timeline.write_text(json.dumps({
                "format": FORMAT, "size": [2, 2], "layers": ["Base", "Accent"],
                "poses": {"closed": {"Base": "body.png"}, "open": {"Base": "body.png", "Accent": "accent.png"}},
                "actions": [{"name": "blink", "frames": [{"pose": "open", "duration_ms": 330},
                                                         {"pose": "closed", "duration_ms": 120}]}],
            }), encoding="utf-8")
            animation = read_animation(timeline)
            sheet = export_animation(animation, folder, "spritesheet")
            with Image.open(sheet["image"]) as image:
                self.assertEqual(image.size, (4, 2))
                self.assertEqual(image.getpixel((0, 0)), (255, 240, 31, 255))
                self.assertEqual(image.getpixel((2, 0)), (0, 96, 48, 255))
            metadata = json.loads(Path(sheet["metadata"]).read_text(encoding="utf-8"))
            self.assertEqual([frame["duration"] for frame in metadata["frames"]], [330, 120])
            self.assertEqual(metadata["meta"]["frameTags"][0]["to"], 1)
            native = Path(export_animation(animation, folder, "aseprite")["file"]).read_bytes()
            self.assertEqual(struct.unpack_from("<I5H", native), (len(native), 0xA5E0, 2, 2, 2, 32))
            size, magic, chunks, duration = struct.unpack_from("<IHHH", native, 128)
            self.assertEqual((magic, chunks, duration), (0xF1FA, 5, 330))
            self.assertEqual(struct.unpack_from("<IHHH", native, 128 + size)[1:], (0xF1FA, 1, 120))
