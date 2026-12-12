import unittest

from inochi_obs import capture_sizes


class CaptureSizesTests(unittest.TestCase):
    def test_existing_bundle_uses_its_capture_sizes(self):
        manifest = {"model_details": {"canvas_px": [2048, 3072], "raster_scale": 2, "stage_zoom": 2},
                    "obs_scene": {"session_size": [1800, 3200], "obs_size": [2560, 1440]}}
        self.assertEqual(capture_sizes(manifest, None, None), ([1800, 3200], [2560, 1440]))
        self.assertEqual(capture_sizes(manifest, (2000, 3200), None), ((2000, 3200), [2560, 1440]))
        self.assertEqual(capture_sizes(manifest, None, (1920, 1080)), ([1800, 3200], (1920, 1080)))

    def test_new_hd_bundle_gets_a_viewport_and_1440p_output(self):
        manifest = {"model_details": {"canvas_px": [2048, 3072], "raster_scale": 2, "stage_zoom": 2}}
        self.assertEqual(capture_sizes(manifest, None, None), ((2176, 3200), (2560, 1440)))

    def test_legacy_bundle_retains_720p_defaults(self):
        manifest = {"model_details": {"canvas_px": [1024, 1536]}}
        self.assertEqual(capture_sizes(manifest, None, None), ((1000, 940), (1280, 720)))
