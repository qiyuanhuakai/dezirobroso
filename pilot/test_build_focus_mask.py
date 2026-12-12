import io
import tempfile
import unittest
from pathlib import Path
from xml.etree import ElementTree
from zipfile import ZipFile

from PIL import Image

from build_focus_mask import build_mask


class FocusMaskTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name) / "test.ora"

    def write_ora(self, layers):
        root = ElementTree.Element("image", w="12", h="9")
        stack = ElementTree.SubElement(root, "stack")
        with ZipFile(self.path, "w") as archive:
            for index, (name, xy, size, alpha, attributes) in enumerate(layers):
                src = f"data/{index}.png"
                ElementTree.SubElement(stack, "layer", name=name, src=src, x=str(xy[0]), y=str(xy[1]), **attributes)
                bitmap = io.BytesIO()
                Image.new("RGBA", size, (99, 130, 145, alpha)).save(bitmap, format="PNG")
                archive.writestr(src, bitmap.getvalue())
            archive.writestr("stack.xml", ElementTree.tostring(root))

    def test_visible_higher_alpha_is_excluded_with_canvas_offsets(self):
        self.write_ora([
            ("hidden", (0, 0), (12, 9), 255, {"visibility": "hidden"}),
            ("zero opacity", (0, 0), (12, 9), 255, {"opacity": "0"}),
            ("sleeve", (4, 3), (1, 1), 24, {"opacity": "0.4"}),
            ("hair", (3, 2), (4, 4), 255, {}),
            ("background", (0, 0), (12, 9), 255, {}),
        ])
        mask, report = build_mask(self.path, "hair", search_margin=1, occlusion_margin=1)
        self.assertEqual(mask.size, (12, 9))
        self.assertEqual(report["selected_pixels"], 27)
        self.assertEqual(report["selected_bounds_xyxy"], (2, 1, 8, 7))
        self.assertEqual(report["excluded_higher_layers"], ["sleeve"])
        self.assertEqual(mask.getpixel((3, 2)), 0)
        self.assertEqual(mask.getpixel((6, 2)), 255)
        self.assertEqual(mask.getpixel((2, 1)), 255)
        self.assertEqual(mask.getpixel((1, 1)), 0)

    def test_duplicate_names_fail_before_selecting_a_layer(self):
        self.write_ora([("hair", (0, 0), (2, 2), 255, {})] * 2)
        with self.assertRaisesRegex(ValueError, "found 2"):
            build_mask(self.path, "hair", search_margin=0, occlusion_margin=0)


if __name__ == "__main__":
    unittest.main()
