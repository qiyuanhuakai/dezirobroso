import unittest

from development.peach.openseeface_calibration import recenter_rig


class CalibrationTests(unittest.TestCase):
    def test_tracks_parameter_default_with_inverted_asymmetric_range(self):
        pose = {"name": "Yaw", "keys": [0, .3, 2], "default": .3,
                "tracking": {"source": "Head", "kind": "bone_yaw", "input_range": [-5, 15], "inverse": True}}
        blink = {"name": "Blink", "tracking": {"source": "ftEyeBlinkLeft", "input_range": [0, 1]}}

        updated, changes = recenter_rig({"parameters": [pose, blink]}, (0, 0, 13))
        self.assertEqual(updated["parameters"][0]["tracking"]["input_range"], [-4, 16])
        self.assertEqual(updated["parameters"][1], blink)
        self.assertEqual(pose["tracking"]["input_range"], [-5, 15])
        self.assertEqual(changes[0]["previous_input_range"], [-5, 15])


if __name__ == "__main__":
    unittest.main()
