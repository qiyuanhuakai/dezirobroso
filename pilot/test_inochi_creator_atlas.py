from dataclasses import dataclass
from io import BytesIO
from types import SimpleNamespace
import unittest

from PIL import Image

from inochi_source import compact_creator_atlases, NO_TEXTURE


@dataclass
class Texture:
    data: bytes


class CreatorAtlasTests(unittest.TestCase):
    def setUp(self):
        self.atlas = Image.new("RGBA", (256, 256))
        self.atlas.paste((50, 40, 30, 255), (16, 16, 128, 112))
        self.parts = [
            {"type": "Part", "textures": [0, NO_TEXTURE, NO_TEXTURE],
             "mesh": {"uvs": [0.0625, 0.0625, 0.0625, 0.4375, edge, 0.0625, edge, 0.4375]}}
            for edge in (0.25, 0.5)
        ]

    def document(self, meta=None):
        data = BytesIO()
        self.atlas.save(data, format="PNG")
        return SimpleNamespace(meta=meta or {}, textures=[Texture(data.getvalue())],
                               walk=lambda: enumerate(self.parts))

    def test_trim_edges_keeps_pixels_and_texture_coordinates(self):
        document = self.document()
        original = [part["mesh"]["uvs"] for part in self.parts]
        self.assertEqual(compact_creator_atlases(document),
                         [{"index": 0, "before_px": [256, 256], "after_px": [192, 128]}])
        with Image.open(BytesIO(document.textures[0].data)) as trimmed:
            self.assertEqual(trimmed.tobytes(), self.atlas.crop((0, 0, 192, 128)).tobytes())
        for part, before in zip(self.parts, original):
            for i, value in enumerate(part["mesh"]["uvs"]):
                self.assertAlmostEqual(value * (128 if i % 2 else 192), before[i] * 256)

    def test_pixels_outside_the_mesh_coverage_prevent_trimming(self):
        self.atlas.putpixel((240, 16), (50, 20, 10, 0))
        document = self.document()
        original = document.textures[0]
        self.assertEqual(compact_creator_atlases(document), [])
        self.assertIs(document.textures[0], original)

    def test_atlas_with_a_thumbnail_reference_stays_intact(self):
        document = self.document({"thumbnailId": 0})
        self.assertEqual(compact_creator_atlases(document), [])

    def test_atlas_shared_with_a_material_map_stays_intact(self):
        self.parts.append({"type": "Part", "textures": [1, 0, NO_TEXTURE], "mesh": {}})
        document = self.document()
        self.assertEqual(compact_creator_atlases(document), [])
