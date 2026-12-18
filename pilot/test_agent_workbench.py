import json
from pathlib import Path
import subprocess
import sys
import tempfile
import typing
import unittest
from unittest import mock

from PIL import Image

from test_painting_replay import REPO_ROOT, load_agent_workbench, server_tools


EXPECTED_TOOLS = {
    # 1. Core Workspace & Drawing Editing (11)
    "workbench_capabilities",
    "workbench_init",
    "workbench_init_reference_ink",
    "workbench_fork_drawing",
    "workbench_inspect",
    "workbench_pick",
    "workbench_plan_edit",
    "workbench_preview_edit",
    "workbench_commit",
    "workbench_restore_revision",
    "workbench_export_drawing",
    # 2. Reference Alignment, Diagnostics & Audits (6)
    "workbench_ref_audit",
    "workbench_variant",
    "workbench_align_reference",
    "workbench_review_likeness",
    "workbench_diagnose_reference",
    "workbench_diagnose_region",
    # 3. OpenRaster Tools (2)
    "workbench_inspect_ora",
    "workbench_split_ora_layer",
    # 4. Pixel Art & Frame Animation (7)
    "workbench_import_pixel",
    "workbench_edit_pixel",
    "workbench_replace_pixel_frame",
    "workbench_pixel_animation",
    "workbench_export_pixel",
    "workbench_compare_pixel_frames",
    "workbench_pixel_review",
    # 5. Painting Replay & Soundtrack (4)
    "workbench_replay_timeline",
    "workbench_replay_frame",
    "workbench_replay_export",
    "workbench_soundtrack",
    # 6. Inochi2D & Desktop Pet (14)
    "workbench_inspect_inochi",
    "workbench_render_inochi",
    "workbench_export_inochi",
    "workbench_import_pet",
    "workbench_edit_inochi",
    "workbench_sync_inochi_texture",
    "workbench_edit_pet_rig",
    "workbench_prepare_live_cloth",
    "workbench_audit_inochi_rig",
    "workbench_transition_audit",
    "workbench_check_inochi_capture",
    "workbench_verify_inochi",
    "workbench_review_motion",
    "workbench_sweep_inochi",
}

REMOVED_LEGACY_TOOLS = {
    "workbench_init_paint_study",
    "workbench_motion_coverage",
    "workbench_replay_history",
    "workbench_inochi_nodes",
    "workbench_inochi_strip",
    "workbench_export_pet",
    "workbench_preview_inochi",
    "workbench_verify_inochi_source",
    "workbench_compare_preview",
    "workbench_diagnose_line_region",
    "workbench_diagnose_style_region",
    "workbench_init_pixel_art",
    "workbench_import_pixel_png",
    "workbench_import_pixel_ora",
    "workbench_import_pixel_frame",
    "workbench_sample_pixel_reference",
    "workbench_preview_pixel_cells",
    "workbench_preview_pixel_layer_split",
    "workbench_build_pixel_animation",
    "workbench_join_pixel_animation",
    "workbench_export_pixel_sprite",
    "workbench_export_pixel_grid",
    "workbench_preview_pet_mesh",
    "workbench_preview_pet_attachment",
    "workbench_preview_pet_shape",
    "workbench_preview_pet_accessory",
    "workbench_preview_pet_repair",
    "workbench_prepare_live_cloth_set",
}


class AgentWorkbenchMCPTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.aw = load_agent_workbench()
        cls.bin_dir = tempfile.TemporaryDirectory(prefix="dezirobroso-aw-bin-")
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
        temp = tempfile.TemporaryDirectory(prefix="dezirobroso-aw-ws-")
        self.addCleanup(temp.cleanup)
        root = Path(temp.name).resolve()
        ws = self.aw.Workspace(root=root, artifacts=root / "artifacts", engine=self.engine)
        tools = server_tools(self.aw.make_server(ws))
        return root, ws, tools

    def write_plan(self, root: Path, filename: str, plan: dict) -> Path:
        path = root / filename
        path.write_text(json.dumps(plan, indent=2), encoding="utf-8")
        return path

    def make_variant_project(self, root: Path, tools: dict) -> Path:
        plan = {
            "format": "dezirobroso-plan-p0b-v1",
            "canvas": [128, 128],
            "brief": {"title": "Variant Portrait", "prompt": "Variant test", "anchors": {}},
            "shapes": {},
            "layers": [
                {
                    "id": "face-base",
                    "name": "Face Base",
                    "marks": [{
                        "id": "face-fill",
                        "stage": "base",
                        "color": "#f6dcc6",
                        "path": "M 24 24 L 104 24 L 104 104 L 24 104 Z",
                    }],
                },
                {
                    "id": "mouth-neutral",
                    "name": "Mouth Neutral",
                    "variant_group": "expr",
                    "variant_name": "neutral",
                    "marks": [{
                        "id": "mouth-neutral-line",
                        "stage": "lineart",
                        "color": "#2a1b16",
                        "stroke": 3,
                        "path": "M 48 80 L 80 80",
                    }],
                },
                {
                    "id": "mouth-smile",
                    "name": "Mouth Smile",
                    "alternate": True,
                    "variant_group": "expr",
                    "variant_name": "smile",
                    "marks": [{
                        "id": "mouth-smile-line",
                        "stage": "lineart",
                        "color": "#b43c3c",
                        "stroke": 3,
                        "path": "M 46 76 Q 64 94 82 76",
                    }],
                },
            ],
        }
        plan_path = self.write_plan(root, "variant-plan.json", plan)
        res = tools["workbench_init"](str(plan_path))
        return Path(res["project"])

    def make_builtin_project(self, root: Path, ws) -> Path:
        project = root / "builtin-portrait"
        ws.run("init", project)
        return project

    def test_tool_count_registration_and_annotations(self):
        _, _, tools = self.make_workspace()
        self.assertEqual(len(tools), 44)
        self.assertEqual(set(tools.keys()), EXPECTED_TOOLS)
        self.assertTrue(REMOVED_LEGACY_TOOLS.isdisjoint(tools.keys()))
        for name, fn in tools.items():
            self.assertTrue((fn.__doc__ or "").strip(), f"{name} is missing a docstring")
            hints = typing.get_type_hints(fn)
            self.assertIn("return", hints, f"{name} is missing a return type annotation")

    def test_workbench_init_standard_preview_and_paint_study(self):
        root, _, tools = self.make_workspace()
        basic_plan = {
            "format": "dezirobroso-plan-p0b-v1",
            "canvas": [128, 128],
            "brief": {"title": "Basic Square", "prompt": "Simple square", "anchors": {}},
            "shapes": {},
            "layers": [{
                "id": "body",
                "name": "Body",
                "marks": [{
                    "id": "body-fill",
                    "stage": "base",
                    "color": "#7aa2c4",
                    "path": "M 20 20 L 108 20 L 108 108 L 20 108 Z",
                }],
            }],
        }
        basic_path = self.write_plan(root, "basic.json", basic_plan)

        plain = tools["workbench_init"](str(basic_path))
        self.assertTrue(Path(plain["project"]).is_dir())
        self.assertEqual(plain["current_revision"]["number"], 1)
        self.assertNotIn("preview_path", plain)

        with_preview = tools["workbench_init"](str(basic_path), preview=True)
        self.assertIn("preview_path", with_preview)
        self.assertTrue(Path(with_preview["preview_path"]).is_file())
        self.assertEqual(Path(with_preview["preview_path"]).name, "preview.png")

        study_plan = {
            "format": "dezirobroso-plan-p0b-v1",
            "canvas": [128, 128],
            "brief": {
                "title": "Cup Study",
                "prompt": "Staged study",
                "anchors": {},
                "paint_study": {
                    "objects": [{"id": "cup", "name": "Cup", "region": "cup-region"}],
                },
            },
            "shapes": {
                "cup-region": {"path": "M 24 24 L 104 24 L 104 104 L 24 104 Z"},
            },
            "layers": [{
                "id": "cup-line",
                "name": "Cup Line",
                "marks": [{
                    "id": "cup-outline",
                    "stage": "lineart",
                    "source": "cup-region",
                    "color": "#231917",
                    "stroke": 2,
                }],
            }],
        }
        study_path = self.write_plan(root, "study.json", study_plan)
        study = tools["workbench_init"](str(study_path))
        self.assertEqual(study["stage"], "lineart")
        self.assertTrue(Path(study["preview_path"]).is_file())
        self.assertEqual(Path(study["preview_path"]).name, "lineart.png")

    def test_workbench_inspect_and_motion_coverage(self):
        root, ws, tools = self.make_workspace()
        project = self.make_builtin_project(root, ws)

        info = tools["workbench_inspect"](str(project))
        self.assertEqual(info["revision_id"], "r001")
        self.assertIn("motion_parts", info)
        self.assertNotIn("motion_coverage", info)

        covered = tools["workbench_inspect"](str(project), include_motion_coverage=True)
        self.assertIn("motion_coverage", covered)
        self.assertTrue(Path(covered["motion_coverage"]["report"]).is_file())
        self.assertIn(covered["motion_coverage"]["status"], ("coverage_complete", "review_needed"))

        with self.assertRaisesRegex(ValueError, "Unknown expected omission layers"):
            tools["workbench_inspect"](str(project), expected_omission_layers=["no-such-layer"])

    def test_workbench_pick_revision_proposal_and_errors(self):
        root, ws, tools = self.make_workspace()
        project = self.make_builtin_project(root, ws)
        info = tools["workbench_inspect"](str(project))

        picked = tools["workbench_pick"](
            str(project), points=[(400, 400)], mode="full", scale=1, limit=4, include_occluded=True,
        )
        self.assertEqual(picked["status"], "ok")
        self.assertTrue(picked["include_occluded"])
        self.assertEqual(len(picked["points"]), 1)

        preview = tools["workbench_preview_edit"](str(project), {
            "protocol_version": "0.1",
            "request_id": "pick-proposal-1",
            "project_id": info["project_id"],
            "base_revision": info["revision"]["number"],
            "allowed_write_ids": ["left-eye-iris"],
            "ops": [{"op": "set_material_rgb", "part_id": "left-eye-iris", "slot": "base", "rgb": [30, 120, 180]}],
        })
        picked_prop = tools["workbench_pick"](
            str(project), points=[(400, 400)], proposal=preview["proposal_path"],
        )
        self.assertEqual(picked_prop["status"], "ok")
        self.assertEqual(picked_prop["candidate_digest"], preview["candidate_digest"])

        with self.assertRaisesRegex(ValueError, "either a saved revision or a proposal"):
            tools["workbench_pick"](
                str(project), points=[(10, 10)], revision="r001", proposal=preview["proposal_path"],
            )

        # Eyedropper color sampling (exact pixel + neighborhood mean)
        self.assertNotIn("color", picked["points"][0])
        sampled = tools["workbench_pick"](
            str(project), points=[(400, 400)], sample_color=True, sample_radius=1,
        )
        self.assertEqual(sampled["status"], "ok")
        self.assertEqual(len(sampled["points"]), 1)
        color = sampled["points"][0]["color"]
        self.assertRegex(color["hex"], r"^#[0-9a-fA-F]{6}$")
        self.assertRegex(color["mean_hex"], r"^#[0-9a-fA-F]{6}$")
        self.assertEqual(len(color["rgba"]), 4)
        self.assertEqual(len(color["mean_rgba"]), 4)
        self.assertTrue(all(isinstance(ch, int) and 0 <= ch <= 255 for ch in color["rgba"]))

        # Eyedropper validation errors
        with self.assertRaisesRegex(ValueError, "sample_radius"):
            tools["workbench_pick"](str(project), points=[(10, 10)], sample_color=True, sample_radius=-1)
        with self.assertRaisesRegex(ValueError, "sample_radius"):
            tools["workbench_pick"](str(project), points=[(10, 10)], sample_color=True, sample_radius=17)
        with self.assertRaisesRegex(ValueError, "sample_radius"):
            tools["workbench_pick"](str(project), points=[(10, 10)], sample_color=True, sample_radius=True)
        with self.assertRaisesRegex(ValueError, "sample_color must be True"):
            tools["workbench_pick"](str(project), points=[(10, 10)], sample_color=False, sample_radius=1)

    def test_workbench_capabilities_basic_painting_features(self):
        _, _, tools = self.make_workspace()
        caps = tools["workbench_capabilities"]()
        engine = caps["engine"]
        self.assertIn("erase", engine["blend_modes"])
        self.assertEqual(engine["primitive_shapes"], ["rect", "circle", "ellipse", "polygon", "star"])
        self.assertTrue(engine["path_arc_command"])
        self.assertTrue(engine["pressure_opacity"])
        self.assertTrue(engine["pick_color_sampling"])
        self.assertEqual(engine["pick_sample_radius_max_px"], 16)
        ops = set(engine["operations"])
        for op in (
            "flip_path",
            "offset_path",
            "duplicate_mark",
            "duplicate_layer",
            "rename_layer",
            "set_layer_hidden",
        ):
            self.assertIn(op, ops)

    def test_workbench_export_drawing_modes_formats_variants_and_errors(self):
        root, _, tools = self.make_workspace()
        project = self.make_variant_project(root, tools)

        png = tools["workbench_export_drawing"](str(project), format="png")
        self.assertTrue(Path(png["path"]).is_file())

        lineart = tools["workbench_export_drawing"](str(project), format="png", mode="lineart")
        self.assertEqual(lineart["mode"], "lineart")
        self.assertTrue(Path(lineart["path"]).is_file())

        base = tools["workbench_export_drawing"](str(project), format="png", mode="base")
        self.assertEqual(base["mode"], "base")
        self.assertTrue(Path(base["path"]).is_file())

        svg = tools["workbench_export_drawing"](str(project), format="svg", svg_profile="hybrid")
        self.assertTrue(Path(svg["path"]).is_file())
        self.assertEqual(svg["profile"], "hybrid")

        ora = tools["workbench_export_drawing"](str(project), format="ora")
        self.assertTrue(Path(ora["path"]).is_file())
        ora_info = tools["workbench_inspect_ora"](ora["path"])
        self.assertGreaterEqual(len(ora_info["layers"]), 1)

        var_png = tools["workbench_export_drawing"](str(project), format="png", variant={"expr": "smile"})
        self.assertTrue(Path(var_png["path"]).is_file())
        self.assertEqual(var_png.get("variants"), {"expr": "smile"})

        with self.assertRaisesRegex(ValueError, "layer or variant"):
            tools["workbench_export_drawing"](str(project), layer="face-base", variant={"expr": "smile"})
        with self.assertRaisesRegex(ValueError, "at least one GROUP=NAME"):
            tools["workbench_export_drawing"](str(project), variant={})
        with self.assertRaisesRegex(ValueError, "PNG or SVG"):
            tools["workbench_export_drawing"](str(project), format="ora", layer="face-base")
        with self.assertRaisesRegex(ValueError, "svg_profile applies only to SVG"):
            tools["workbench_export_drawing"](str(project), format="png", svg_profile="hybrid")
        with self.assertRaisesRegex(ValueError, "svg_profile applies only to SVG"):
            tools["workbench_export_drawing"](str(project), format="png", mode="lineart", svg_profile="hybrid")
        with self.assertRaisesRegex(ValueError, "Non-full render mode"):
            tools["workbench_export_drawing"](str(project), format="svg", mode="lineart")

    def test_workbench_ref_audit_and_variant(self):
        root, _, tools = self.make_workspace()
        project = self.make_variant_project(root, tools)

        # Create a reference PNG by slightly shifting the exported image color
        rendered = tools["workbench_export_drawing"](str(project), format="png")
        ref_path = root / "ref.png"
        with Image.open(rendered["path"]) as img:
            rgba = img.convert("RGBA")
            px = rgba.load()
            for y in range(24, 104):
                for x in range(24, 104):
                    r, g, b, a = px[x, y]
                    if a > 0:
                        px[x, y] = (max(0, r - 12), g, min(255, b + 8), a)
            rgba.save(ref_path)

        audit = tools["workbench_ref_audit"](
            str(project), str(ref_path), layers=["face-base"], propose_calibration=True, max_delta=15.0,
        )
        self.assertEqual(audit["status"], "ok")
        self.assertGreater(audit["silhouette_iou"], 0.9)
        self.assertTrue(Path(audit["board_path"]).is_file())
        self.assertTrue(Path(audit["report_path"]).is_file())

        with self.assertRaisesRegex(ValueError, "Invalid layer ID"):
            tools["workbench_ref_audit"](str(project), str(ref_path), layers=["face,base"])

        # Variant list, sheet, audit + error handling
        listed = tools["workbench_variant"](str(project), action="list")
        self.assertEqual(listed["status"], "ok")
        groups = [g["group"] for g in listed["catalog"]["groups"]]
        self.assertEqual(groups, ["expr"])

        sheet = tools["workbench_variant"](str(project), action="sheet", group="expr", scale=1)
        self.assertEqual(sheet["status"], "ok")
        self.assertTrue(Path(sheet["path"]).is_file())
        self.assertEqual(len(sheet["cells"]), 2)

        vaudit = tools["workbench_variant"](str(project), action="audit", group="expr")
        self.assertEqual(vaudit["status"], "ok")

        with self.assertRaisesRegex(ValueError, "group filter applies only to sheet and audit"):
            tools["workbench_variant"](str(project), action="list", group="expr")
        with self.assertRaisesRegex(ValueError, "Unsupported variant action"):
            tools["workbench_variant"](str(project), action="bogus")

    def test_pixel_import_edit_export_animation_and_review(self):
        root, _, tools = self.make_workspace()

        # 1. Import from palette grid JSON (auto-detected)
        grid_doc = {
            "format": "dezirobroso-pixel-grid-v1",
            "title": "Tiny Sprite",
            "palette": {"A": "#223344", "B": "#cc5533"},
            "layers": [{"name": "body", "rows": ["....", ".AA.", ".BB.", "...."]}],
        }
        grid_file = root / "sprite.json"
        grid_file.write_text(json.dumps(grid_doc), encoding="utf-8")
        imported_grid = tools["workbench_import_pixel"](str(grid_file), cell_size=4)
        self.assertEqual(imported_grid["canvas_px"], [16, 16])
        proj1 = imported_grid["project"]

        # 2. Import from PNG (auto-detected) & reference sampling
        png_file = root / "pixel.png"
        img = Image.new("RGBA", (4, 4), (0, 0, 0, 0))
        img.putpixel((1, 1), (34, 51, 68, 255))
        img.putpixel((2, 1), (204, 85, 51, 255))
        img.save(png_file)
        imported_png = tools["workbench_import_pixel"](str(png_file), cell_size=2)
        self.assertEqual(imported_png["canvas_px"], [8, 8])

        imported_ref = tools["workbench_import_pixel"](
            str(png_file), x_edges=[0, 1, 2, 3, 4], y_edges=[0, 1, 2, 3, 4], colors=4,
        )
        self.assertEqual(imported_ref["canvas_px"], [4, 4])

        # Import validation errors
        with self.assertRaisesRegex(ValueError, "x_edges and y_edges"):
            tools["workbench_import_pixel"](str(png_file), kind="reference")
        with self.assertRaisesRegex(ValueError, "one-based frame number"):
            tools["workbench_import_pixel"](str(png_file), kind="frame")
        with self.assertRaisesRegex(ValueError, "Unsupported pixel import kind"):
            tools["workbench_import_pixel"](str(png_file), kind="unknown")

        # 3. Edit pixel: paint + commit, then split_layer
        paint_preview = tools["workbench_edit_pixel"](
            proj1,
            layer_id="pixel-layer-1",
            action="paint",
            cells=[{"x": 0, "y": 0, "color": "#223344"}],
        )
        self.assertEqual(paint_preview["changed_cells"], [(0, 0)])
        self.assertTrue(Path(paint_preview["grid_path"]).is_file())
        tools["workbench_commit"](proj1, paint_preview["proposal_path"])

        split_preview = tools["workbench_edit_pixel"](
            proj1,
            layer_id="pixel-layer-1",
            action="split_layer",
            new_layer_name="highlight",
            cells=[{"x": 1, "y": 2, "under_color": None}],
        )
        self.assertEqual(split_preview["extracted_cells"], 1)
        self.assertEqual(split_preview["source_layer_id"], "pixel-layer-1")

        with self.assertRaisesRegex(ValueError, "new_layer_name"):
            tools["workbench_edit_pixel"](
                proj1, layer_id="pixel-layer-1", action="split_layer", cells=[{"x": 1, "y": 2, "under_color": None}],
            )
        with self.assertRaisesRegex(ValueError, "Unsupported pixel edit action"):
            tools["workbench_edit_pixel"](proj1, layer_id="pixel-layer-1", action="erase_all", cells=[])

        # 4. Export pixel: grid, aseprite, spritesheet + validation errors
        exported_grid = tools["workbench_export_pixel"](proj1, format="grid")
        self.assertTrue(Path(exported_grid["path"]).is_file())
        self.assertEqual(exported_grid["grid_size"], [4, 4])

        exported_ase = tools["workbench_export_pixel"](proj1, format="aseprite")
        self.assertTrue(Path(exported_ase["file"]).is_file())
        self.assertEqual(exported_ase["frames"], 1)

        exported_sheet = tools["workbench_export_pixel"](proj1, format="spritesheet")
        self.assertTrue(Path(exported_sheet["image"]).is_file())
        self.assertTrue(Path(exported_sheet["metadata"]).is_file())

        with self.assertRaisesRegex(ValueError, "apply to MP4 export"):
            tools["workbench_export_pixel"](proj1, format="grid", all_frames=True)
        with self.assertRaisesRegex(ValueError, "Open an Aseprite animation"):
            tools["workbench_export_pixel"](proj1, format="mp4")
        with self.assertRaisesRegex(ValueError, "Unsupported pixel export format"):
            tools["workbench_export_pixel"](proj1, format="gif")

        # 5. Build 2-frame animation (r001 vs r002) and run workbench_pixel_review
        timeline = tools["workbench_pixel_animation"](
            action="build",
            poses={
                "p1": {"project": proj1, "revision": "r001"},
                "p2": {"project": proj1, "revision": "r002"},
            },
            actions=[{
                "name": "idle",
                "frames": [
                    {"pose": "p1", "duration_ms": 120},
                    {"pose": "p2", "duration_ms": 120},
                ],
            }],
        )
        anim_ase = tools["workbench_export_pixel"](timeline["timeline"], format="aseprite")
        self.assertEqual(anim_ase["frames"], 2)

        # Passing pixel review (row 2 has identical #cc5533 cells in both 4x4 frames)
        ok_review = tools["workbench_pixel_review"](
            anim_ase["file"],
            rule={"mode": "area", "reference": 1, "rect": [0, 2, 4, 3], "sample": [1, 2], "tolerance": 0},
        )
        self.assertTrue(ok_review["ok"])
        self.assertEqual(ok_review["issues"], [])

        # Failing pixel review with findings (top half #223344 area grows from 2 to 3 cells in frame 2)
        finding_review = tools["workbench_pixel_review"](
            anim_ase["file"],
            rule={"mode": "area", "reference": 1, "rect": [0, 0, 4, 2], "sample": [1, 1], "tolerance": 0},
        )
        self.assertFalse(finding_review["ok"])
        self.assertGreater(len(finding_review["issues"]), 0)

        # Genuine schema error in pixel review MUST raise EngineError, not return ok=False
        with self.assertRaises(self.aw.EngineError):
            tools["workbench_pixel_review"](anim_ase["file"], rule={"mode": "invalid-mode"})

    def test_workbench_soundtrack_and_error_handling(self):
        root, ws, tools = self.make_workspace()
        project = self.make_builtin_project(root, ws)
        tl = tools["workbench_replay_timeline"](str(project), mode="composed", duration="2s")

        synth = tools["workbench_soundtrack"](action="synth", timeline=tl["path"], style="ambient")
        self.assertEqual(synth["status"], "ok")
        self.assertTrue(Path(synth["file"]).is_file())

        with self.assertRaisesRegex(ValueError, "timeline"):
            tools["workbench_soundtrack"](action="synth")
        with self.assertRaisesRegex(ValueError, "video and audio"):
            tools["workbench_soundtrack"](action="mux", video=tl["path"])

    def test_inochi_export_inspect_render_and_pet_rig(self):
        root, ws, tools = self.make_workspace()
        motion_plan = {
            "format": "dezirobroso-plan-p0b-v1",
            "canvas": [128, 128],
            "brief": {"title": "Motion Head", "prompt": "Simple motion part", "anchors": {}},
            "shapes": {},
            "layers": [{
                "id": "head-layer",
                "name": "Head",
                "marks": [{
                    "id": "head-fill",
                    "stage": "base",
                    "color": "#f6dcc6",
                    "path": "M 24 24 L 104 24 L 104 104 L 24 104 Z",
                }],
            }],
            "motion_parts": [{
                "id": "11111111-1111-4111-8111-111111111111",
                "name": "Head",
                "export_enabled": True,
                "mark_ids": ["head-fill"],
            }],
        }
        plan_path = self.write_plan(root, "motion-plan.json", motion_plan)
        project = Path(tools["workbench_init"](str(plan_path))["project"])

        # Export INP & bundle from motion-enabled project
        inp_res = tools["workbench_export_inochi"](str(project), target="inp")
        inp_path = Path(inp_res["path"])
        self.assertTrue(inp_path.is_file())
        self.assertEqual(inp_path.suffix, ".inp")

        bundle_res = tools["workbench_export_inochi"](str(project), target="bundle")
        self.assertTrue(Path(bundle_res["path"]).is_file())

        # Inspect INP metadata, node tree (include_nodes=True), and single node detail
        info = tools["workbench_inspect_inochi"](str(inp_path))
        self.assertEqual(info["model_sha256"], inp_res["blob_sha256"])
        self.assertNotIn("nodes", info)

        with_nodes = tools["workbench_inspect_inochi"](str(inp_path), include_nodes=True)
        self.assertEqual(with_nodes["model_sha256"], info["model_sha256"])
        parts = [n for n in with_nodes["nodes"] if n.get("type") == "Part"]
        self.assertGreater(len(parts), 0)

        single = tools["workbench_inspect_inochi"](str(inp_path), node=parts[0]["uuid"])
        self.assertEqual(len(single["nodes"]), 1)
        self.assertEqual(single["nodes"][0]["uuid"], parts[0]["uuid"])

        # Export validation errors
        with self.assertRaisesRegex(ValueError, "Unsupported Inochi export target"):
            tools["workbench_export_inochi"](str(project), target="cubism")
        with self.assertRaisesRegex(ValueError, "either a saved revision or a frozen proposal"):
            tools["workbench_export_inochi"](str(project), revision="r001", proposal="x.json")
        with self.assertRaisesRegex(ValueError, "render applies only"):
            tools["workbench_export_inochi"](str(project), target="bundle", render=True)

        # workbench_render_inochi validation + flag forwarding
        timeline_file = root / "inochi-tl.json"
        timeline_file.write_text('{"fps":30,"frames":[{"pose":{}}]}', encoding="utf-8")

        with self.assertRaisesRegex(ValueError, "1..4096"):
            tools["workbench_render_inochi"](str(inp_path), width=0)
        with self.assertRaisesRegex(ValueError, "positive frame number and a timeline"):
            tools["workbench_render_inochi"](str(inp_path), strip_frame=1)
        with self.assertRaisesRegex(ValueError, "cannot be combined"):
            tools["workbench_render_inochi"](
                str(inp_path), strip_frame=1, timeline=str(timeline_file), compare=str(inp_path),
            )
        with self.assertRaisesRegex(ValueError, "crop applies only"):
            tools["workbench_render_inochi"](str(inp_path), crop=[0, 0, 100, 100])
        with self.assertRaisesRegex(ValueError, "Choose pose or timeline"):
            tools["workbench_render_inochi"](str(inp_path), pose={"Head::Yaw": [0, 0]}, timeline=str(timeline_file))
        with self.assertRaisesRegex(ValueError, "single .dzpet"):
            tools["workbench_render_inochi"](str(inp_path), pet_demo=True, pose={"Head::Yaw": [0, 0]})

        recorded_calls = []

        def fake_run(*args, expect_json=True):
            recorded_calls.append(args)
            if args[0] == "inochi-render":
                if "-strip" in args:
                    return {"sheet": str(args[args.index("-out") + 1]), "focus": 2, "frames": [1, 2, 3]}
                return {"model_sha256": info["model_sha256"], "width": 256, "height": 384}
            return ws.run(*args, expect_json=expect_json)

        with mock.patch.object(self.aw.Workspace, "run", side_effect=fake_run):
            strip = tools["workbench_render_inochi"](
                str(inp_path), timeline=str(timeline_file), strip_frame=2, width=240, height=300,
                crop=[10, 20, 100, 120],
            )
            self.assertEqual(strip["focus"], 2)
            self.assertIn("-strip", recorded_calls[-1])
            self.assertIn("-crop", recorded_calls[-1])

            demo = tools["workbench_render_inochi"](str(inp_path), pet_demo=True, width=256, height=384)
            self.assertIn("timeline", demo)
            self.assertIn("-pet-demo", recorded_calls[-1])

        # workbench_edit_pet_rig validation & error handling
        with self.assertRaisesRegex(ValueError, "Unsupported pet rig action"):
            tools["workbench_edit_pet_rig"](str(project), action="unknown")
        with self.assertRaisesRegex(ValueError, "Save a project rig first"):
            tools["workbench_edit_pet_rig"](str(project), action="mesh", part_id="head")

        # Validate per-action error checks when a project has a saved rig
        fake_state = {
            "project_id": "proj-1",
            "revision_id": "r001",
            "revision": {"number": 1, "blob_sha256": "abc"},
            "motion_parts": [
                {"id": "head", "export_enabled": True},
                {"id": "ribbon", "export_enabled": True},
            ],
            "inochi_rig": {"parameters": [], "parts": {}},
        }
        with mock.patch.object(self.aw.Workspace, "run") as mock_run:
            mock_run.side_effect = lambda *args, **kw: (
                {**fake_state, "layout": {}, "canvas": [100, 100], "status": "ok",
                 "render_profile": "p", "export_ready": True, "stages": {}}
                if args[:3] == ("inspect", "-scope", "workflow")
                else {"revision": fake_state["revision"], "motion_parts": fake_state["motion_parts"],
                      "inochi_rig": fake_state["inochi_rig"]}
            )
            with self.assertRaisesRegex(ValueError, "Select an enabled motion part"):
                tools["workbench_edit_pet_rig"](str(project), action="mesh", part_id="disabled-part")
            with self.assertRaisesRegex(ValueError, "two enabled parts and an attachment point"):
                tools["workbench_edit_pet_rig"](str(project), action="attachment", source_part="head", target_part="ribbon")
            with self.assertRaisesRegex(ValueError, "anchor for shape transfer must map"):
                tools["workbench_edit_pet_rig"](
                    str(project), action="shape", parameter="p1", source_part="head", target_part="ribbon",
                    anchor=[0.5, 0.5],
                )
            with self.assertRaisesRegex(ValueError, "normalized anchor"):
                tools["workbench_edit_pet_rig"](
                    str(project), action="accessory", parts={"support": "head", "ornament": "ribbon"}, anchor="bad",
                )

    def test_workspace_sandboxing_and_transition_audit_errors(self):
        root, ws, tools = self.make_workspace()
        with self.assertRaisesRegex(ValueError, "outside the configured workspace"):
            ws.path("../escape.txt")

        with self.assertRaisesRegex(ValueError, "either frames_dir, or artifact with timeline"):
            tools["workbench_transition_audit"]()
        with self.assertRaisesRegex(ValueError, "not both"):
            tools["workbench_transition_audit"](artifact="model.inp", timeline="t.json", frames_dir=str(root))


if __name__ == "__main__":
    unittest.main()
