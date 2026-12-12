import io
import unittest
from zipfile import ZipFile

from inochi_portable import LAUNCHER, OBS_PROFILE, portable_setup_files, verify_portable_setup


class PortableSetupTests(unittest.TestCase):
    scene = {"session_size": [1800, 3200], "obs_size": [2560, 1440]}

    def verify(self, record, files):
        buffer = io.BytesIO()
        with ZipFile(buffer, "w") as archive:
            for name, content in files.items():
                archive.writestr(name, content)
        with ZipFile(buffer) as archive:
            return verify_portable_setup(archive, {"portable_setup": record, "obs_scene": self.scene})

    def test_legacy_and_current_setup_require_versioned_launchers(self):
        sizes = (self.scene["session_size"], self.scene["obs_size"])
        legacy, legacy_files = portable_setup_files(*sizes, "vmc", 39549, version=1)
        current, current_files = portable_setup_files(*sizes, "vmc", 39549)
        self.assertEqual(current["version"], 2)
        self.assertTrue(self.verify(legacy, legacy_files))
        self.assertTrue(self.verify(current, current_files))
        with self.assertRaisesRegex(ValueError, "Start Session"):
            self.verify(current, {**current_files, LAUNCHER: legacy_files[LAUNCHER]})
        with self.assertRaisesRegex(ValueError, "unsupported version"):
            self.verify({**current, "version": True}, current_files)

    def test_lower_frame_rate_is_saved_verified_and_versioned(self):
        sizes = (self.scene["session_size"], self.scene["obs_size"])
        record, files = portable_setup_files(*sizes, "vmc", 39549, fps=30)
        self.assertEqual((record["version"], record["fps"]), (3, 30))
        profile = OBS_PROFILE + "/basic.ini"
        self.assertIn(b"FPSNum=30\n", files[profile])
        self.assertTrue(self.verify(record, files))
        with self.assertRaisesRegex(ValueError, "OBS Profile"):
            self.verify(record, {**files, profile: files[profile].replace(b"FPSNum=30", b"FPSNum=60")})
        with self.assertRaisesRegex(ValueError, "requires 60 FPS"):
            portable_setup_files(*sizes, "vmc", 39549, version=2, fps=30)
