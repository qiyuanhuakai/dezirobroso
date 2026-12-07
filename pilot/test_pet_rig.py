import unittest
from pet_rig import attach_part, contour_mesh, transfer_shape, edit_mesh


class MeshEditing(unittest.TestCase):
    def test_split_mirror_and_pin(self):
        key = [[0, 0], [3, 3], [6, 0], [9, 0]]
        source = {"parameters": [{"deformations": [{"part_id": "p", "offsets_xy_px": [key]}]}]}
        rig = edit_mesh(source, "p", [0], True, [4], 3)
        self.assertEqual(key[1], [3, 3])
        self.assertEqual(rig["parameters"][0]["deformations"][0]["offsets_xy_px"][0][4], [-3, 1])
        self.assertEqual(len(rig["meshes"]["p"]["topology"]["indices"]), 12)
        self.assertEqual(rig["parameters"][1]["deformations"][0]["offsets_xy_px"][8][4], [3, 3])
        with self.assertRaises(ValueError):
            edit_mesh(rig, "p", [0])



class ShapeEditing(unittest.TestCase):
    def setUp(self):
        keys = [[[0, 0], [2, 0], [0, 4], [2, 4]], [[0, 0]]*4]
        self.rig = {"parameters": [{"id": "m", "deformations": [{"part_id": "a", "offsets_xy_px": keys}]}]}

    def test_concave(self):
        outline = [[0, 0], [1, 0], [1, 1], [.5, .5], [0, 1]]
        rig = contour_mesh(self.rig, "a", outline)
        self.assertEqual(len(rig["meshes"]["a"]["topology"]["indices"]), 9)
        self.assertEqual(rig["parameters"][0]["deformations"][0]["offsets_xy_px"][0][3], [1, 2])
        with self.assertRaises(ValueError):
            contour_mesh(self.rig, "a", [[0, 0], [1, 1], [0, 1], [1, 0]])

    def test_seam(self):
        for anchor, expected in [({1: 1}, [2, 0]), ({0: .5, 2: .5}, [0, 2]), ({0: .25, 1: .25, 2: .5}, [.5, 2])]:
            rig = transfer_shape(self.rig, "m", "a", "b", anchor=anchor, vertices=[1, 3])
            self.assertEqual(rig["parameters"][0]["deformations"][1]["offsets_xy_px"][0],
                             [[0, 0], expected, [0, 0], expected])
        rig = transfer_shape(self.rig, "m", "a", "b", mirror=True, center=[0, 0], radius=.5)
        self.assertEqual(rig["parameters"][0]["deformations"][1]["offsets_xy_px"][0], [[-2, 0], [0, 0], [0, 0], [0, 0]])
        self.assertEqual(len(self.rig["parameters"][0]["deformations"]), 1)
        with self.assertRaises(ValueError):
            transfer_shape(self.rig, "m", "a", "b", anchor={0: .5, 3: .5})


    def test_attachment(self):
        for xy, count in [([0, 0], 1), ([.5, 0], 2), ([.4, .2], 3)]:
            rig = attach_part(self.rig, "a", "b", xy)
            pin = rig["attachments"][0]
            self.assertEqual(len(pin["vertices"]), count)
            self.assertAlmostEqual(sum(pin["weights"]), 1)
            revised = attach_part(rig, "a", "b", [.8, .8])
            self.assertEqual(len(revised["attachments"]), 1)
            self.assertEqual(len(revised["parameters"]), 2)
            with self.assertRaises(ValueError):
                edit_mesh(rig, "a", [0])
