import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import types
import unittest

from PIL import Image

REPO_ROOT = Path(__file__).resolve().parent.parent


def load_agent_workbench():
    """Import pilot/agent_workbench.py, stubbing FastMCP only if the mcp SDK is absent."""
    if "agent_workbench" in sys.modules:
        return sys.modules["agent_workbench"]
    try:
        import mcp.server.fastmcp  # noqa: F401
    except ModuleNotFoundError:
        class StubFastMCP:
            def __init__(self, name):
                self.name = name
                self.tools = {}

            def tool(self):
                def decorator(fn):
                    self.tools[fn.__name__] = fn
                    return fn

                return decorator

        mcp_mod = types.ModuleType("mcp")
        server_mod = types.ModuleType("mcp.server")
        fastmcp_mod = types.ModuleType("mcp.server.fastmcp")
        fastmcp_mod.FastMCP = StubFastMCP
        sys.modules["mcp"] = mcp_mod
        sys.modules["mcp.server"] = server_mod
        sys.modules["mcp.server.fastmcp"] = fastmcp_mod
    import agent_workbench

    return agent_workbench


def server_tools(server):
    if hasattr(server, "tools"):
        return server.tools
    if hasattr(server, "_tool_manager") and hasattr(server._tool_manager, "_tools"):
        return {name: tool.fn for name, tool in server._tool_manager._tools.items()}
    raise RuntimeError("Unsupported FastMCP server instance")


class PaintingReplayMCPTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.aw = load_agent_workbench()
        cls.bin_dir = tempfile.TemporaryDirectory(prefix="dezirobroso-mcp-bin-")
        exe_name = "dezirobroso.exe" if sys.platform == "win32" else "dezirobroso"
        cls.engine = Path(cls.bin_dir.name) / exe_name
        result = subprocess.run(
            ["go", "build", "-o", str(cls.engine), "./cmd/dezirobroso"],
            cwd=REPO_ROOT,
            capture_output=True,
            text=True,
            timeout=180,
        )
        if result.returncode != 0:
            raise RuntimeError(f"Failed to build dezirobroso CLI:\n{result.stderr}")

    @classmethod
    def tearDownClass(cls):
        cls.bin_dir.cleanup()

    def make_workspace(self):
        temp = tempfile.TemporaryDirectory(prefix="dezirobroso-mcp-ws-")
        self.addCleanup(temp.cleanup)
        root = Path(temp.name).resolve()
        ws = self.aw.Workspace(root=root, artifacts=root / "artifacts", engine=self.engine)
        tools = server_tools(self.aw.make_server(ws))
        return root, ws, tools

    def create_two_revision_project(self, root, ws, tools):
        project = root / "sample-project"
        ws.run("init", project)
        info = tools["workbench_inspect"](str(project))
        request = {
            "protocol_version": "0.1",
            "request_id": "mcp-replay-edit-1",
            "project_id": info["project_id"],
            "base_revision": info["revision"]["number"],
            "allowed_write_ids": ["left-eye-iris"],
            "ops": [{
                "op": "set_material_rgb",
                "part_id": "left-eye-iris",
                "slot": "base",
                "rgb": [42, 128, 164],
            }],
        }
        preview = tools["workbench_preview_edit"](str(project), request)
        tools["workbench_commit"](str(project), preview["proposal_path"])
        return project

    def test_helpers_and_argument_validation(self):
        self.assertEqual(self.aw.bool_flag("guides", True), "-guides=true")
        self.assertEqual(self.aw.bool_flag("guides", False), "-guides=false")
        self.assertEqual(self.aw.layer_filter_flag(None), ())
        self.assertEqual(self.aw.layer_filter_flag([]), ())
        self.assertEqual(self.aw.layer_filter_flag(["face", " eyes "]), ("-layer", "face,eyes"))
        with self.assertRaises(ValueError):
            self.aw.layer_filter_flag(["face,eyes"])
        with self.assertRaises(ValueError):
            self.aw.layer_filter_flag(["   "])
        with self.assertRaises(ValueError):
            self.aw.explode_flags(explode_max_layers=-1)
        self.assertEqual(
            self.aw.explode_flags(explode="8s", explode_style="sweep", explode_max_layers=16),
            ("-explode", "8s", "-explode-style", "sweep", "-explode-max-layers", 16),
        )
        self.assertEqual(
            self.aw.cursor_variant_flags(
                cursor=True, cursor_style="pen", cursor_scale=1.2, cursor_trail=False, include_variants=True,
            ),
            ("-cursor=true", "-cursor-style", "pen", "-cursor-scale", "1.2", "-cursor-trail=false", "-include-variants=true"),
        )

        root, _, tools = self.make_workspace()
        with self.assertRaisesRegex(ValueError, "either progress .* or at"):
            tools["workbench_replay_frame"](str(root))
        with self.assertRaisesRegex(ValueError, "not both"):
            tools["workbench_replay_frame"](str(root), progress=0.5, at="1s")
        with self.assertRaisesRegex(ValueError, "timeline"):
            tools["workbench_soundtrack"](action="synth")
        with self.assertRaisesRegex(ValueError, "video and audio"):
            tools["workbench_soundtrack"](action="mux", video="missing.mp4")
        with self.assertRaisesRegex(ValueError, "Unsupported soundtrack action"):
            tools["workbench_soundtrack"](action="invalid")

    def test_capabilities_reports_painting_timeline(self):
        _, _, tools = self.make_workspace()
        caps = tools["workbench_capabilities"]()
        engine = caps["engine"]
        self.assertTrue(engine["painting_timeline"])
        self.assertEqual(engine["painting_timeline_format"], "dezirobroso-painting-timeline-v1")
        self.assertEqual(engine["painting_timeline_modes"], ["composed", "revision", "history"])
        self.assertTrue(engine["painting_timeline_explode"])
        self.assertEqual(
            engine["painting_timeline_explode_styles"],
            ["isometric", "horizontal", "cascade", "sweep", "shelf"],
        )
        self.assertTrue(engine["painting_timeline_cursor"])
        self.assertEqual(engine["painting_timeline_cursor_styles"], ["brush", "pen", "ring"])
        self.assertTrue(engine["painting_timeline_variants"])

    def test_timeline_history_frame_and_export_end_to_end(self):
        root, ws, tools = self.make_workspace()
        project = self.create_two_revision_project(root, ws, tools)

        # 1. Generate composed timeline + cue sheet
        composed = tools["workbench_replay_timeline"](
            str(project),
            mode="composed",
            duration="4s",
            hold_final="500ms",
            overlap=0.2,
            guides=True,
            include_cues=True,
        )
        self.assertEqual(composed["status"], "ok")
        self.assertEqual(composed["format"], "dezirobroso-painting-timeline-v1")
        self.assertEqual(composed["mode"], "composed")
        self.assertEqual(composed["source_revision"], "r002")
        self.assertGreater(composed["event_count"], 0)
        self.assertGreater(len(composed["stages"]), 0)
        timeline_path = Path(composed["path"])
        cues_path = Path(composed["cues_path"])
        self.assertTrue(timeline_path.is_file())
        self.assertTrue(cues_path.is_file())
        cues = json.loads(cues_path.read_text(encoding="utf-8"))
        self.assertGreater(len(cues["cues"]), 0)

        # 2. Generate guides=False + layer-filtered revision timeline
        composed_doc = json.loads(timeline_path.read_text(encoding="utf-8"))
        target_layer = next(
            ev["layer_id"] for ev in composed_doc["events"]
            if ev.get("mark_id") == "left-eye-iris"
        )
        filtered = tools["workbench_replay_timeline"](
            str(project),
            mode="revision",
            from_revision="r001",
            to_revision="r002",
            guides=False,
            layers=[target_layer],
        )
        self.assertEqual(filtered["mode"], "revision")
        filtered_doc = json.loads(Path(filtered["path"]).read_text(encoding="utf-8"))
        self.assertFalse(filtered_doc["include_guides"])

        # 3. Inspect raw workspace history & compile history timeline via workbench_replay_timeline
        raw_hist = tools["workbench_replay_timeline"](str(project), raw_history=True)
        self.assertEqual(raw_hist["status"], "ok")
        self.assertTrue(raw_hist["has_journal"])
        self.assertEqual(raw_hist["revision_count"], 2)
        self.assertGreaterEqual(raw_hist["record_count"], 2)
        self.assertEqual(len(raw_hist["revisions"]), 2)
        self.assertTrue(Path(raw_hist["path"]).is_file())

        compiled_hist = tools["workbench_replay_timeline"](
            str(project),
            mode="history",
            from_revision="r001",
            to_revision="r002",
            duration="3s",
            guides=False,
        )
        self.assertEqual(compiled_hist["status"], "ok")
        self.assertEqual(compiled_hist["mode"], "history")
        self.assertGreater(compiled_hist["event_count"], 0)
        self.assertGreater(len(compiled_hist["stages"]), 0)

        # 4. Single-frame scrubbing via -progress and -at, plus pixel identity at progress=1.0
        mid_frame = tools["workbench_replay_frame"](
            str(project),
            progress=0.5,
            timeline=str(timeline_path),
            matte="#fffcf3",
        )
        self.assertEqual(mid_frame["status"], "ok")
        self.assertTrue(Path(mid_frame["file"]).is_file())
        self.assertEqual(mid_frame["mode"], "composed")

        at_frame = tools["workbench_replay_frame"](
            str(project),
            at="1s",
            timeline=str(timeline_path),
        )
        self.assertEqual(at_frame["status"], "ok")
        self.assertTrue(Path(at_frame["file"]).is_file())

        final_frame = tools["workbench_replay_frame"](
            str(project),
            progress=1.0,
            mode="composed",
        )
        exported_png = tools["workbench_export_drawing"](str(project), format="png")
        with Image.open(final_frame["file"]) as replay_img, Image.open(exported_png["path"]) as ref_img:
            self.assertEqual(replay_img.size, ref_img.size)
            self.assertEqual(replay_img.convert("RGBA").tobytes(), ref_img.convert("RGBA").tobytes())

        # 5. Export MP4 video (requires FFmpeg on PATH)
        if shutil.which("ffmpeg") is None:
            self.skipTest("ffmpeg not available on PATH")
        video = tools["workbench_replay_export"](
            str(project),
            timeline=str(timeline_path),
            duration="1500ms",
            fps=12,
            resolution="native",
            matte="#fffcf3",
            crf=23,
        )
        self.assertEqual(video["status"], "ok")
        self.assertEqual(video["fps"], 12)
        self.assertGreater(video["frames"], 0)
        self.assertEqual(video["matte_color"], "#fffcf3")
        mp4 = Path(video["file"])
        self.assertTrue(mp4.is_file())
        self.assertGreater(mp4.stat().st_size, 1024)

    def test_explode_outro_timeline_cues_frame_and_video(self):
        root, ws, tools = self.make_workspace()
        project = self.create_two_revision_project(root, ws, tools)

        # 1. Generate timeline + cue sheet with post-painting 2.5D layer explode
        exploded = tools["workbench_replay_timeline"](
            str(project),
            mode="composed",
            duration="3s",
            hold_final="500ms",
            include_cues=True,
            explode="3s",
            explode_style="isometric",
            explode_reassemble=True,
            explode_frames=True,
        )
        self.assertEqual(exploded["status"], "ok")
        self.assertEqual(exploded["stages"][-1]["id"], "layer_explode")
        self.assertEqual(exploded["stages"][-1]["label"], "拆层爆炸")
        cues = json.loads(Path(exploded["cues_path"]).read_text(encoding="utf-8"))
        cue_ids = {cue["id"] for cue in cues["cues"]}
        for expected in ("layer_explode", "explode_start", "explode_peak", "explode_reassemble"):
            self.assertIn(expected, cue_ids)

        # 2. History timeline with explode enabled via workbench_replay_timeline
        hist_exploded = tools["workbench_replay_timeline"](
            str(project),
            mode="history",
            duration="2s",
            explode="2s",
            explode_style="horizontal",
            explode_reassemble=False,
            explode_frames=False,
        )
        self.assertEqual(hist_exploded["stages"][-1]["id"], "layer_explode")

        # 3. Render mid-explode frame at widescreen 720p via workbench_replay_frame
        peak_cue = next(cue for cue in cues["cues"] if cue["id"] == "explode_peak")
        peak_frame = tools["workbench_replay_frame"](
            str(project),
            at=f"{peak_cue['time_ms']}ms",
            timeline=exploded["path"],
            resolution="720p",
            matte="#fffcf3",
        )
        self.assertEqual(peak_frame["status"], "ok")
        self.assertEqual(peak_frame["frame"]["stage_id"], "layer_explode")
        self.assertEqual(peak_frame["size"], [1280, 720])
        self.assertTrue(Path(peak_frame["file"]).is_file())

        # 4. Verify sweep + shelf + explode_max_layers timeline and widescreen frame rendering
        sweep_tl = tools["workbench_replay_timeline"](
            str(project),
            mode="composed",
            duration="2s",
            explode="3s",
            explode_style="sweep",
            explode_max_layers=2,
        )
        sweep_doc = json.loads(Path(sweep_tl["path"]).read_text(encoding="utf-8"))
        self.assertEqual(sweep_doc["explode"]["style"], "sweep")
        self.assertEqual(sweep_doc["explode"]["max_layers"], 2)

        shelf_frame = tools["workbench_replay_frame"](
            str(project),
            progress=0.75,
            mode="composed",
            explode="3s",
            explode_style="shelf",
            explode_max_layers=2,
            resolution="720p",
            matte="#fffcf3",
        )
        self.assertEqual(shelf_frame["status"], "ok")
        self.assertEqual(shelf_frame["size"], [1280, 720])
        self.assertTrue(Path(shelf_frame["file"]).is_file())

        # 4b. Verify live brush cursor + include_variants timeline and frame rendering
        cursor_tl = tools["workbench_replay_timeline"](
            str(project),
            mode="composed",
            duration="2s",
            cursor=True,
            cursor_style="pen",
            cursor_scale=1.2,
            cursor_trail=False,
            include_variants=True,
        )
        cursor_doc = json.loads(Path(cursor_tl["path"]).read_text(encoding="utf-8"))
        self.assertTrue(cursor_doc["cursor"]["enabled"])
        self.assertEqual(cursor_doc["cursor"]["style"], "pen")
        self.assertFalse(cursor_doc["cursor"]["show_trail"])
        self.assertTrue(cursor_doc["include_variants"])

        cursor_frame = tools["workbench_replay_frame"](
            str(project),
            progress=0.35,
            timeline=cursor_tl["path"],
            resolution="720p",
            matte="#fffcf3",
        )
        self.assertEqual(cursor_frame["status"], "ok")
        self.assertEqual(cursor_frame["size"], [1280, 720])
        self.assertTrue(Path(cursor_frame["file"]).is_file())

        # 5. Export explode MP4 video
        if shutil.which("ffmpeg") is None:
            self.skipTest("ffmpeg not available on PATH")
        video = tools["workbench_replay_export"](
            str(project),
            timeline=exploded["path"],
            duration="2s",
            fps=12,
            resolution="720p",
            matte="#fffcf3",
            crf=24,
        )
        self.assertEqual(video["status"], "ok")
        self.assertEqual(video["size"], [1280, 720])
        self.assertGreater(video["frames"], 0)
        mp4 = Path(video["file"])
        self.assertTrue(mp4.is_file())
        self.assertGreater(mp4.stat().st_size, 1024)

    def test_phase_timing_auto_compress_soundtrack_and_music_export(self):
        root, ws, tools = self.make_workspace()
        project = self.create_two_revision_project(root, ws, tools)

        # 1. Phase durations + auto_compress on composed timeline
        timed = tools["workbench_replay_timeline"](
            str(project),
            mode="composed",
            duration="5s",
            hold_final="500ms",
            phase_durations={"lineart": "1500ms"},
            auto_compress=True,
        )
        self.assertEqual(timed["status"], "ok")
        self.assertEqual(timed["mode"], "composed")
        stages_by_id = {st["id"]: st for st in timed["stages"]}
        self.assertIn("lineart", stages_by_id)
        lineart_dur = stages_by_id["lineart"]["end_ms"] - stages_by_id["lineart"]["start_ms"]
        self.assertAlmostEqual(lineart_dur, 1500, delta=50)

        # 2. Synthesize deterministic soundtrack WAVs (ambient + sketch/minor)
        ambient = tools["workbench_soundtrack"](
            action="synth",
            timeline=timed["path"],
            style="ambient",
            key="D",
            minor=False,
            seed=7,
            gain=0.8,
            brush=True,
            brush_gain=0.5,
            tempo=96,
        )
        self.assertEqual(ambient["status"], "ok")
        wav_path = Path(ambient["file"])
        self.assertTrue(wav_path.is_file())
        self.assertGreater(wav_path.stat().st_size, 1024)
        self.assertEqual(ambient["soundtrack"]["style"], "ambient")

        sketch = tools["workbench_soundtrack"](
            action="synth",
            timeline=timed["path"],
            style="sketch",
            key="A",
            minor=True,
            seed=11,
            brush=False,
        )
        self.assertEqual(sketch["status"], "ok")
        self.assertTrue(Path(sketch["file"]).is_file())
        self.assertEqual(sketch["soundtrack"]["style"], "sketch")

        # 3. Export replay video directly with music + mux standalone audio via workbench_soundtrack
        if shutil.which("ffmpeg") is None:
            self.skipTest("ffmpeg not available on PATH")
        video_with_music = tools["workbench_replay_export"](
            str(project),
            timeline=timed["path"],
            duration="1500ms",
            fps=12,
            resolution="native",
            matte="#fffcf3",
            crf=24,
            music=str(wav_path),
            music_gain=0.9,
        )
        self.assertEqual(video_with_music["status"], "ok")
        self.assertEqual(video_with_music["music"], str(wav_path))
        self.assertTrue(Path(video_with_music["file"]).is_file())
        self.assertGreater(Path(video_with_music["file"]).stat().st_size, 1024)

        muxed = tools["workbench_soundtrack"](
            action="mux",
            video=video_with_music["file"],
            audio=sketch["file"],
            gain=0.75,
            fade_in="200ms",
            fade_out="250ms",
        )
        self.assertEqual(muxed["status"], "ok")
        muxed_mp4 = Path(muxed["file"])
        self.assertTrue(muxed_mp4.is_file())
        self.assertGreater(muxed_mp4.stat().st_size, 1024)


if __name__ == "__main__":
    unittest.main()
