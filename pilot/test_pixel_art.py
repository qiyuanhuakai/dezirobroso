import tempfile
import unittest
from io import BytesIO
from pathlib import Path
from zipfile import ZipFile

from PIL import Image

from pixel_art import FORMAT, make_pixel_edit, make_pixel_layer_split, pixel_ora_grid, pixel_plan, pixel_png_grid, read_pixel_layers


class PixelArtTest(unittest.TestCase):
    def setUp(self):
        self.grid = {"format": FORMAT, "title": "Sprite", "palette": {"R": "#FF0000", "B": "#0000FF"},
                     "layers": [{"name": "Ink", "rows": ["RRR.", ".B.."]}]}
        self.identity = {"project_id": "sample-grid", "revision": {"number": 3, "blob_sha256": "1" * 64},
                         "render_profile": "p0b-vector-v1+srgb-src-over-v1"}

    def test_split_run_and_paint_at_legacy_cell_scale(self):
        plan = pixel_plan(self.grid, 4)
        del plan["brief"]["pixel_cell_size"]
        request, result, changed = make_pixel_edit(plan, self.identity, "pixel-layer-1",
                                                   [{"x": 1, "y": 0, "color": None},
                                                    {"x": 3, "y": 0, "color": "#ff0000"}])
        self.assertEqual(changed, [(1, 0), (3, 0)])
        self.assertEqual(request["pixel_guard"]["allowed_rect_xywh"], [4, 0, 12, 4])
        self.assertEqual(request["allowed_write_ids"], ["pixel-1-0-0", "pixel-1-2-0", "pixel-layer-1"])
        self.assertEqual([op["op"] for op in request["ops"]], ["set_path", "add_marks"])
        self.assertEqual(request["ops"][1]["marks"][0]["id"], "pixel-1-2-0")
        size, layers = read_pixel_layers(pixel_plan(result, 4))
        self.assertEqual(size, 4)
        self.assertEqual(layers[0].cells, [["#ff0000", None, "#ff0000", "#ff0000"],
                                          [None, "#0000ff", None, None]])

    def test_empty_grid_records_scale_and_rejects_non_grid_geometry(self):
        empty = {"format": FORMAT, "title": "Blank", "palette": {},
                 "layers": [{"name": "Ink", "rows": ["."]}]}
        self.assertEqual(read_pixel_layers(pixel_plan(empty, 8))[0], 8)
        plan = pixel_plan(self.grid, 4)
        plan["layers"][0]["marks"][0]["path"] = "M 0 0 L 12 0 L 12 5 L 0 5 Z"
        with self.assertRaisesRegex(ValueError, "misaligned"):
            read_pixel_layers(plan)

    def test_extract_cells_inserts_above_source_with_underpaint(self):
        self.grid["layers"].append({"name": "Accessory", "rows": [".B..", "...."]})
        plan = pixel_plan(self.grid, 4)
        request, grid, extracted = make_pixel_layer_split(
            plan, self.identity, "pixel-layer-1", "Eyes",
            [{"x": 0, "y": 0, "under_color": None}, {"x": 1, "y": 0, "under_color": "#8A7059"}],
        )
        self.assertEqual(extracted, "pixel-layer-3")
        operation = request["ops"][-1]
        self.assertEqual(operation["layer"]["after_layer_id"], "pixel-layer-1")
        self.assertEqual(request["pixel_guard"]["allowed_rect_xywh"], [0, 0, 8, 4])
        self.assertIn("pixel-3-0-0", request["allowed_write_ids"])
        _, layers = read_pixel_layers(pixel_plan(grid, 4))
        self.assertEqual([layer.name for layer in layers], ["Ink", "Eyes", "Accessory"])
        self.assertEqual([layer.cells[0] for layer in layers], [
            [None, "#8a7059", "#ff0000", None],
            ["#ff0000", "#ff0000", None, None],
            [None, "#0000ff", None, None],
        ])
        with self.assertRaisesRegex(ValueError, "transparent"):
            make_pixel_layer_split(plan, self.identity, "pixel-layer-1", "Eyes",
                                   [{"x": 3, "y": 0, "under_color": "#ffffff"}])

    def test_import_exact_scaled_png_rejects_mixed_cells(self):
        native = Image.new("RGBA", (2, 1))
        native.putdata([(255, 0, 0, 255), (33, 11, 25, 0)])
        scaled = native.resize((6, 3), Image.Resampling.NEAREST)
        with tempfile.TemporaryDirectory() as scratch:
            path = Path(scratch) / "sprite.png"
            scaled.save(path)
            _, result = read_pixel_layers(pixel_plan(pixel_png_grid(path, 3, "sprite"), 1))
            self.assertEqual(result[0].cells, [["#ff0000", None]])
            scaled.putpixel((0, 0), (255, 0, 0, 128))
            scaled.save(path)
            with self.assertRaisesRegex(ValueError, "mixed colors"):
                pixel_png_grid(path, 3, "sprite")

    def test_import_pixel_ora_preserves_layer_order_and_cropped_offsets(self):
        stack = '<layer name="眼睛" src="eyes.png" x="2"/>' \
                '<layer name="角色" src="body.png" x="1"/>' \
                '<layer name="留白" src="empty.png"/>'
        eyes = Image.new("RGBA", (2, 2), "#0000ff")
        body = Image.new("RGBA", (5, 4), (46, 15, 20, 0))
        body.paste("#ff0000", (1, 0, 3, 4))
        with tempfile.TemporaryDirectory() as scratch:
            path = Path(scratch) / "sprite.ora"
            self.make_ora(path, stack, {"eyes.png": eyes, "body.png": body, "empty.png": Image.new("RGBA", (1, 1))})
            size, layers = read_pixel_layers(pixel_plan(pixel_ora_grid(path, 2), 1))
        self.assertEqual(size, 1)
        self.assertEqual([layer.name for layer in layers], ["留白", "角色", "眼睛"])
        self.assertEqual(layers[0].cells, [[None, None, None], [None, None, None]])
        self.assertEqual(layers[1].cells, [[None, "#ff0000", None], [None, "#ff0000", None]])
        self.assertEqual(layers[2].cells, [[None, "#0000ff", None], [None, None, None]])

    def test_import_pixel_ora_rejects_raster_data_the_grid_cannot_keep(self):
        with tempfile.TemporaryDirectory() as scratch:
            path = Path(scratch) / "sprite.ora"
            opaque = Image.new("RGBA", (2, 2), "#ff0000")
            transparent = Image.new("RGBA", (2, 2), (255, 0, 0, 160))
            cases = [
                ('<layer name="Face" src="paint.png" visibility="hidden"/>', opaque, "must be visible"),
                ('<layer name="Face" src="paint.png" x="-1"/>', opaque, "outside the canvas"),
                ('<layer name="Face" src="paint.png" x="1"/>', opaque, "mixed colors"),
                ('<layer name="Face" src="paint.png"/>', transparent, "partially transparent"),
            ]
            for xml, image, reason in cases:
                with self.subTest(reason=reason):
                    self.make_ora(path, xml, {"paint.png": image})
                    with self.assertRaisesRegex(ValueError, reason):
                        pixel_ora_grid(path, 2)

    @staticmethod
    def make_ora(path, stack, layers):
        with ZipFile(path, "w") as archive:
            archive.writestr("mimetype", "image/openraster")
            archive.writestr("stack.xml", f'<image w="6" h="4" name="Sprite"><stack>{stack}</stack></image>')
            for name, image in layers.items():
                stream = BytesIO()
                image.save(stream, format="PNG")
                archive.writestr(name, stream.getvalue())
