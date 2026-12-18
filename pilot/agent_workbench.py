"""Expose the drawing workbench and Inochi2D export to local MCP clients."""

import argparse
import hashlib
import importlib.util
import json
from dataclasses import dataclass
from pathlib import Path
import subprocess
import sys
import tempfile
from typing import Any, Literal
from uuid import uuid4
from zipfile import ZIP_DEFLATED, ZIP_STORED, ZipFile, ZipInfo

from typing_extensions import TypedDict

try:
    from mcp.server.fastmcp import FastMCP
except ModuleNotFoundError as error:
    if error.name != "mcp":
        raise
    raise SystemExit("Install the MCP Python SDK with python -m pip install mcp") from error

import analyze_reference
from development.peach.openseeface_calibration import measure_neutral, recenter_rig
from ink_weights import InkWeightRule, make_ink_weight_edit
from inochi_cloth_bundle import (
    CLOTH_CONFIG, CLOTH_DRIVER, cloth_ports, inspect_cloth, prepare_cloth_package, read_cloth_archive,
    verify_cloth_model,
)
from inochi_obs import build_collection, capture_sizes, model_bounds, restore_creator_stage
from inochi_portable import DEFAULT_OBS_FPS, OBS_PROFILE, portable_setup_files, verify_portable_setup
from inochi_retarget import retarget_rig
from inochi_source import check_creator_texture_resolution, check_model_source, compact_creator_atlases
from layer_transfer import build_layer_transfer, read_plan_snapshot
from pixel_art import (
    make_pixel_edit, make_pixel_layer_split, palette_document, pixel_ora_grid, pixel_plan, pixel_png_grid,
    read_pixel_layers, sample_pixel_reference,
)
from pixel_animation import animation_from_plan, assemble_project_timeline, export_animation
from reference_project import (
    EngineError, pick_hits, pick_stacks, review_guided_line_visibility, review_line_visibility, run_engine,
    snapshot_identity,
)
from reference_registration import register_reference
from study_reentry import review_paint_replay, saved_paint_layer, split_study_plan
import suggest_paint_color
from pet_authoring import accessory_template, repair_folds
from pet_rig import attach_part, contour_mesh, edit_mesh, transfer_shape
from wardrobe_review import compare_wardrobe


SESSION_BINDINGS = "com.inochi2d.inochi-session.bindings"
OBS_SCENE_FILENAME = "obs-scene.json"
REFERENCE_INK_WORKER = "--reference-ink-worker"
LIKENESS_REVIEW_WORKER = "--likeness-review-worker"
MOTION_REVIEW_WORKER = "--motion-review-worker"


class PixelFrameTiming(TypedDict):
    frame: int
    duration_ms: int


def read_json(path):
    return json.loads(path.read_text(encoding="utf-8-sig"))


def json_text(data):
    return json.dumps(data, ensure_ascii=False, allow_nan=False, indent=2) + "\n"


def write_json(path, data):
    path.write_text(json_text(data), encoding="utf-8")


def with_revision(revision):
    return ("-rev", revision) if revision else ()


def bool_flag(name, value):
    return f"-{name}={'true' if value else 'false'}"


def explode_flags(explode="", explode_style="", explode_reassemble=None, explode_frames=None, explode_max_layers=0):
    if explode_max_layers < 0:
        raise ValueError("explode_max_layers must be >= 0")
    flags = []
    if explode:
        flags.extend(("-explode", explode))
    if explode_style:
        flags.extend(("-explode-style", explode_style))
    if explode_reassemble is not None:
        flags.append(bool_flag("explode-reassemble", explode_reassemble))
    if explode_frames is not None:
        flags.append(bool_flag("explode-frames", explode_frames))
    if explode_max_layers > 0:
        flags.extend(("-explode-max-layers", explode_max_layers))
    return tuple(flags)


def cursor_variant_flags(cursor=None, cursor_style="", cursor_scale=None, cursor_trail=None, include_variants=None):
    flags = []
    if cursor is not None:
        flags.append(bool_flag("cursor", cursor))
    if cursor_style:
        flags.extend(("-cursor-style", cursor_style))
    if cursor_scale is not None:
        flags.extend(("-cursor-scale", str(cursor_scale)))
    if cursor_trail is not None:
        flags.append(bool_flag("cursor-trail", cursor_trail))
    if include_variants is not None:
        flags.append(bool_flag("include-variants", include_variants))
    return tuple(flags)


def layer_filter_flag(layers):
    if layers is None:
        return ()
    cleaned = []
    for item in layers:
        if not isinstance(item, str) or not item.strip() or "," in item:
            raise ValueError(f"Invalid layer ID in layer filter: {item!r}")
        cleaned.append(item.strip())
    return ("-layer", ",".join(cleaned)) if cleaned else ()


def fields(data, *keys):
    return {key: data[key] for key in keys if key in data}


def run_image_worker(script, switch, args, description):
    if getattr(sys, "frozen", False):
        worker = [sys.executable, switch]
    else:
        worker = [sys.executable, "-E", "-X", "utf8", str(Path(__file__).with_name(script))]
    try:
        result = subprocess.run([*worker, *(str(arg) for arg in args)], stdin=subprocess.DEVNULL,
                                capture_output=True, encoding="utf-8", errors="replace", timeout=160,
                                creationflags=subprocess.CREATE_NO_WINDOW if sys.platform == "win32" else 0)
    except subprocess.TimeoutExpired as error:
        raise RuntimeError(f"{description} timed out") from error
    if result.returncode:
        lines = result.stderr.strip().splitlines()
        raise ValueError(lines[-1] if lines else f"{description} failed")


@dataclass(frozen=True)
class Workspace:
    root: Path
    artifacts: Path
    engine: Path

    def path(self, value):
        resolved = (self.root / value).resolve()
        if not resolved.is_relative_to(self.root):
            raise ValueError(f"Path is outside the configured workspace: {value}")
        return resolved

    def output(self, action):
        root = self.path(self.artifacts)
        root.mkdir(parents=True, exist_ok=True)
        return Path(tempfile.mkdtemp(prefix=action + "-", dir=root))

    def run(self, *args, expect_json=True):
        return run_engine(self.engine, *args, timeout=190, expect_json=expect_json)

    def review_args(self, parser, *args):
        try:
            return parser.parse_args([*(str(arg) for arg in args), "--engine", str(self.engine)])
        except SystemExit as error:
            raise ValueError("Invalid review arguments") from error

    def reference_options(self, out, regions, color_probes, focus, focus_mask=None):
        options = []
        for name, content in (("regions", regions), ("color-probes", color_probes)):
            if content is not None:
                destination = out / (name + ".json")
                write_json(destination, content)
                options.extend(("--" + name, destination))
        if focus is not None:
            options.append("--focus=" + focus)
        if focus_mask is not None:
            options.extend(("--focus-mask", self.path(focus_mask)))
        return options


def verify_bundle_tracking(document, manifest):
    section = [payload for name, payload in document.ext_sections if name == SESSION_BINDINGS]
    if len(section) > 1:
        raise ValueError("The model contains repeated Session mappings")
    embedded = []
    names = {item["uuid"]: item["name"] for item in document.payload["param"]}
    kinds = {"Blendshape": "blendshape", "BoneRotRoll": "bone_roll",
             "BoneRotPitch": "bone_pitch", "BoneRotYaw": "bone_yaw"}
    for binding in json.loads(section[0]) if section else []:
        entry = {"parameter": names[binding["param"]], "source": binding["sourceName"],
                 "kind": kinds[binding["sourceType"]], "input_range": binding["inRange"]}
        if binding["inverse"]:
            entry["inverse"] = True
        embedded.append(entry)
    if embedded != manifest.get("tracking"):
        raise ValueError("The bundle manifest does not match the Session mappings")
    return len(embedded)


def read_stream_bundle(workspace, path):
    with ZipFile(path) as archive:
        entries = archive.namelist()
        if any(entries.count(name) != 1 for name in ("manifest.json", "model.inp")):
            raise ValueError("The bundle needs one model and one manifest")
        manifest_item, model_item = (archive.getinfo(name) for name in ("manifest.json", "model.inp"))
        maximum = workspace.run("capabilities")["inp_output_limit_bytes"]
        if manifest_item.file_size > 1 << 20 or model_item.file_size > maximum:
            raise ValueError("The archive exceeds workbench export limits")
        manifest = json.loads(archive.read(manifest_item))
        if not isinstance(manifest, dict):
            raise ValueError("The stream bundle manifest must be a JSON object")
        model = archive.read(model_item)
        scene = None
        if "obs_scene" in manifest or OBS_SCENE_FILENAME in entries:
            if entries.count(OBS_SCENE_FILENAME) != 1 or not isinstance(manifest.get("obs_scene"), dict):
                raise ValueError("The bundle needs one OBS scene and its manifest entry")
            info = archive.getinfo(OBS_SCENE_FILENAME)
            if info.file_size > 1 << 20:
                raise ValueError("The OBS scene exceeds workbench export limits")
            scene = archive.read(info)
        verify_portable_setup(archive, manifest)
        read_cloth_archive(archive, manifest)
    if (manifest.get("schema") != "inochi2d-0.8-stream-v1" or manifest.get("model") != "model.inp"
            or manifest.get("model_sha256") != hashlib.sha256(model).hexdigest()):
        raise ValueError("The bundle manifest does not match its model")
    if scene is not None:
        entry = manifest["obs_scene"]
        if entry.get("file") != OBS_SCENE_FILENAME or entry.get("sha256") != hashlib.sha256(scene).hexdigest():
            raise ValueError("The OBS scene does not match its manifest hash")
    return manifest, model, scene


def verify_bundle_obs(document, manifest, scene):
    options = manifest["obs_scene"]
    bounds = model_bounds(document, manifest["model_details"])
    expected, _ = build_collection(manifest, bounds, options["waist_y"], options["session_size"],
                                   options["obs_size"], options["name"], options["sender"])
    if json.loads(scene) != expected:
        raise ValueError("The OBS scene settings do not match this model and framing")


def write_live_bundle(path, manifest, model, scene, *, waist_y, session_size, obs_size, name, sender, setup=None,
                      cloth=None, obs_fps=DEFAULT_OBS_FPS):
    entry = {"file": OBS_SCENE_FILENAME, "sha256": hashlib.sha256(scene).hexdigest(),
             "waist_y": waist_y, "session_size": session_size, "obs_size": obs_size,
             "name": name, "sender": sender}
    guide = f"""# Inochi2D 直播包

1. 解压后，在 Inochi Session 0.8 中打开 model.inp。按 manifest.json 的 tracking 配置面捕。
2. 让 Session 使用 {session_size[0]}×{session_size[1]} 的预览和默认居中缩放。
3. 在 Windows OBS 安装 Spout2 插件，将基础画布和输出分辨率都设为 {obs_size[0]}×{obs_size[1]}，导入 obs-scene.json。
4. 核对 Spout 发送端为「{sender}」，预览「半身聊天」或「全身展示」，再添加直播背景。

manifest.json 记录源工程版本、模型哈希和 OBS 场景哈希。
"""
    manifest = {key: value for key, value in manifest.items() if key not in {"portable_setup", "cloth_runtime"}}
    manifest["obs_scene"] = entry
    extras = {}
    if setup is not None:
        portable, extras = portable_setup_files(session_size, obs_size, *setup, fps=obs_fps)
        manifest["portable_setup"] = portable
        tracker, port = portable["tracker"], portable["port"]
        tracking = (f"让面捕应用将 {tracker} 数据发送到本机 127.0.0.1:{port}。"
                    if tracker else "在 Session 中添加与模型清单对应的面捕来源。")
        if cloth is not None:
            runtime, files = cloth
            manifest["cloth_runtime"] = runtime
            extras.update(files)
            tracking = ("右键点击 Start Cloth.ps1，选择「使用 PowerShell 运行」，并保持窗口打开。"
                        f"让面捕应用将 VMC 数据发送到本机 127.0.0.1:{runtime['input_port']}。"
                        f"布料驱动会将追踪和布料动作一并发送给本机的 Session，端口为 {port}。")
        guide = f"""# Inochi2D Windows 直播包

1. 解压到可写文件夹。关闭其它正在运行的 Inochi Session，右键点击 Start Session.ps1，选择「使用 PowerShell 运行」。首次启动时可选择已安装的 inochi-session.exe。脚本打开本包 model.inp，在 Session State 文件夹内保存配置，预览尺寸为 {session_size[0]}×{session_size[1]}。
2. {tracking}
3. 在已安装 Spout2 插件的 OBS 中，用「配置文件 → 导入」选中 {OBS_PROFILE} 文件夹，再切换到导入的配置文件。基础画布、输出分辨率均为 {obs_size[0]}×{obs_size[1]}，帧率为 {obs_fps} FPS。
4. 用「场景集合 → 导入」选中 obs-scene.json。核对发送端为「{sender}」，可切换「半身聊天」和「全身展示」并添加背景。

重新解压到同一目录时，启动脚本会同步预览尺寸和 Live 分组中本包预设的面捕地址与端口，保留其它设置。

按自己的直播平台配置推流，在 OBS 中先用预览或本地录制检查效果。

manifest.json 保存源工程版本以及模型、场景与设置文件的哈希。
"""
    contents = {"model.inp": model, "manifest.json": json_text(manifest).encode("utf-8"),
                OBS_SCENE_FILENAME: scene, "README.md": guide.encode("utf-8"), **extras}
    with ZipFile(path, "x") as archive:
        for filename, content in contents.items():
            info = ZipInfo(filename)
            info.compress_type = ZIP_STORED if filename == "model.inp" else ZIP_DEFLATED
            archive.writestr(info, content)


def make_server(workspace):
    mcp = FastMCP("dezirobroso-workbench")

    @mcp.tool()
    def workbench_capabilities() -> dict[str, Any]:
        """Discover drawing commands, export formats and available Inochi2D validation."""
        engine = workspace.run("capabilities")
        engine["psd_profiles"] = [profile for profile in engine["psd_profiles"] if profile != "cubism-rgba8-v0"]
        engine.pop("motion_psd_cubism_mesh_coverage", None)
        return {
            "workspace": str(workspace.root),
            "artifacts": str(workspace.artifacts),
            "animation_backend": "inochi2d",
            "inochi_renderer_available": workspace.engine.with_name("dezirobroso-inochi.exe").is_file(),
            "engine": engine,
            "inochi_toolkit_available": importlib.util.find_spec("inochi2d_toolkit") is not None,
            "live_cloth_driver_available": workspace.engine.with_name(
                "dezirobroso-cloth.exe" if sys.platform == "win32" else "dezirobroso-cloth").is_file(),
        }

    @mcp.tool()
    def workbench_init(source_plan: str) -> dict[str, Any]:
        """Create an editable project. For staged reference studies, supply brief.paint_study and a lineart-only plan."""
        plan = workspace.path(source_plan)
        project = workspace.output("drawing") / "project"
        result = workspace.run("init", "-plan", plan, project)
        return {"project": str(project), **result}

    @mcp.tool()
    def workbench_init_paint_study(source_plan: str) -> dict[str, Any]:
        """Begin an authored reference study with only lineart. Declare the ordered objects and closed paint regions in brief.paint_study."""
        plan = read_json(workspace.path(source_plan))
        if not plan.get("brief", {}).get("paint_study"):
            raise ValueError("Declare the paint-study objects in brief.paint_study")
        out = workspace.output("paint-study")
        source = out / "source-plan.json"
        write_json(source, plan)
        project = out / "project"
        created = workspace.run("init", "-plan", source, project)
        lineart = workspace.run("export", "-format", "png", "-rev", "r001", "-out", out / "lineart.png", project)
        return {**created, "project": str(project), "stage": "lineart", "preview_path": lineart["path"]}

    @mcp.tool()
    def workbench_extract_study_stages(project: str, revision: str | None = None) -> dict[str, Any]:
        """Export a pinned study as an editable lineart plan and the original paint passes.

        Edit the lineart plan and initialize a new study. The base and shade files
        contain per-object inputs and the original shape dependencies accepted by
        workbench_preview_study_paint.
        """
        plan, identity = read_plan_snapshot(workspace.run, workspace.path(project), revision)
        lineart, passes, deferred = split_study_plan(plan)
        out = workspace.output("study-stages")
        lineart_path = out / "lineart-plan.json"
        write_json(lineart_path, lineart)
        result = {"source": identity, "lineart_plan": str(lineart_path)}
        for stage, layers in passes.items():
            file = out / (stage + "-pass.json")
            write_json(file, layers)
            result[stage + "_pass"] = str(file)
        if deferred:
            file = out / "motion-parts.json"
            write_json(file, deferred)
            result["deferred_motion_parts"] = str(file)
        write_json(out / "source.json", result)
        return result

    def init_pixel_grid(grid: dict[str, Any], cell_size: int) -> dict[str, Any]:
        plan = pixel_plan(grid, cell_size)
        out = workspace.output("pixel-art")
        path = out / "plan.json"
        write_json(path, plan)
        project = out / "project"
        result = workspace.run("init", "-plan", path, project)
        return {"project": str(project), "plan": str(path), "canvas_px": plan["canvas"], **result}

    @mcp.tool()
    def workbench_init_pixel_art(source_grid: str, cell_size: int = 1) -> dict[str, Any]:
        """Create an editable pixel-art project from a layered palette grid. A dot leaves a cell transparent."""
        source = workspace.path(source_grid)
        with source.open("rb") as stream:
            raw = stream.read((1 << 20) + 1)
        if len(raw) > 1 << 20:
            raise ValueError("The palette grid exceeds 1 MiB")
        return init_pixel_grid(json.loads(raw.decode("utf-8-sig")), cell_size)

    @mcp.tool()
    def workbench_import_pixel_png(
        source_png: str, source_cell_size: int = 1, cell_size: int = 1,
    ) -> dict[str, Any]:
        """Open a native or exactly upscaled PNG as an editable single pixel layer, keeping its colors and transparency."""
        source = workspace.path(source_png)
        return init_pixel_grid(pixel_png_grid(source, source_cell_size, source.stem), cell_size)

    @mcp.tool()
    def workbench_import_pixel_ora(
        source_ora: str, source_cell_size: int = 1, cell_size: int = 1,
    ) -> dict[str, Any]:
        """Open a flat, layered pixel ORA as a cell-editable project.

        Each visible layer needs normal blending and opaque or transparent cells.
        For a nearest-neighbor enlarged ORA, supply the source pixels per cell.
        Layer order and the position of painted cells are preserved.
        """
        source = workspace.path(source_ora)
        return init_pixel_grid(pixel_ora_grid(source, source_cell_size), cell_size)

    @mcp.tool()
    def workbench_import_pixel_frame(
        source_animation: str, frame: int, cell_size: int = 1,
    ) -> dict[str, Any]:
        """Copy a one-based Aseprite or workbench animation frame into a new pixel drawing.

        Visible layers keep their native cells and frame stacking order. The drawing
        accepts flat normal-blend layers with opaque or fully transparent pixels.
        Linked cels are resolved at the selected frame and tile layers become paint.
        """
        source = workspace.path(source_animation)
        project = workspace.output("pixel-frame-project") / "project"
        result = workspace.run("pixel-frame-project", "-frame", frame, "-cell-size", cell_size, "-out", project, source)
        return {"project": str(project), "source": str(source), **result}

    @mcp.tool()
    def workbench_replace_pixel_frame(
        source_animation: str, frame: int, project: str, revision: str | None = None,
    ) -> dict[str, Any]:
        """Write a saved pixel project to one Aseprite frame in a new animation copy.

        Keep the source frame's native dimensions and visible layer names and order.
        Frame numbers start at one. Other frames keep their pixels even if they had
        linked cels pointing to the edited frame. Indexed colors must exist in the
        target frame's palette. Unedited tile layers are preserved.
        """
        source = workspace.path(source_animation)
        drawing = workspace.path(project)
        out = workspace.output("pixel-frame-copy") / "animation.aseprite"
        return workspace.run("pixel-frame-copy", "-frame", frame, "-project", drawing, *with_revision(revision),
                             "-timeout", "3m", "-out", out, source)

    @mcp.tool()
    def workbench_sample_pixel_reference(
        reference: str, x_edges: list[int], y_edges: list[int], colors: int = 56, alpha_threshold: int = 150,
    ) -> dict[str, Any]:
        """Create a one-layer sprite from an aligned PNG with antialiasing or uneven cell spacing.

        Supply the horizontal and vertical cell boundaries in source pixels.
        Cells with less than 48 percent covered by qualifying alpha become transparent.
        """
        source = workspace.path(reference)
        sampled = sample_pixel_reference(source, x_edges, y_edges, source.stem,
                                         colors=colors, alpha_threshold=alpha_threshold)
        return init_pixel_grid(sampled, 1)

    @mcp.tool()
    def workbench_inspect_ora(source: str) -> dict[str, Any]:
        """List layer IDs, groups, offsets and visibility from a standalone ORA."""
        return workspace.run("ora-layers", workspace.path(source))

    @mcp.tool()
    def workbench_split_ora_layer(
        source: str, layer: int, name: str = "选区",
        rect: tuple[int, int, int, int] | None = None, mask: str | None = None,
        polygon: list[tuple[int, int]] | None = None,
    ) -> dict[str, Any]:
        """Move selected pixels into a new layer directly above a normal ORA layer.

        Supply one selection. A rectangle uses [left, top, right, bottom). A
        polygon uses integer canvas vertices and includes enclosed pixel centers.
        A canvas-sized PNG mask uses alpha if transparent and brightness if opaque.
        Mask values of at least 128 select the corresponding pixel.
        """
        if sum(selection is not None for selection in (rect, mask, polygon)) != 1:
            raise ValueError("Supply exactly one selection rectangle, PNG mask or polygon")
        out = workspace.output("ora-split") / "drawing.ora"
        if rect is not None:
            flags = ("-rect", ",".join(map(str, rect)))
        elif mask is not None:
            flags = ("-mask", workspace.path(mask))
        else:
            vertices = out.with_name("polygon.json")
            write_json(vertices, polygon)
            flags = ("-polygon", vertices)
        return workspace.run("ora-split", "-layer", layer, "-name", name, *flags,
                             "-out", out, workspace.path(source))

    @mcp.tool()
    def workbench_build_pixel_animation(
        poses: dict[str, dict[str, str]], actions: list[dict[str, Any]],
    ) -> dict[str, Any]:
        """Arrange saved pixel drawings into timed, layered actions.

        Each pose names a project and optionally its revision. All poses need
        the same native grid and ordered layer names. Each action has a unique
        name, an optional loop flag and frames with pose and duration_ms.
        Open the returned timeline in the desktop workbench or export it.
        """
        def read_pose(source):
            if set(source) - {"project", "revision"} or not source.get("project"):
                raise ValueError("Each pose needs a pixel project and optionally a saved revision")
            project = workspace.path(source["project"])
            plan, identity = read_plan_snapshot(workspace.run, project, source.get("revision"))
            return plan, {"project": str(project), **identity}

        return assemble_project_timeline(workspace.output("pixel-timeline"), poses, actions, read_pose)

    @mcp.tool()
    def workbench_join_pixel_animation(source: str, name: str, segments: list[dict[str, Any]]) -> dict[str, Any]:
        """Join actions and inclusive one-based frame ranges into a new editable Aseprite animation.

        Source is an existing timeline JSON, .ase or .aseprite. Each segment
        selects action by name or frame_range as [first, last], and may set
        repeat. Tagged actions use their authored playback direction and count.
        The result includes the one-based source frame for each output frame.
        Open the new file to edit it or export its sequence directly to MP4.
        """
        folder = workspace.output("pixel-sequence")
        recipe = folder / "sequence.json"
        write_json(recipe, {"name": name, "segments": segments})
        return workspace.run("pixel-sequence", "-timeout", "3m", "-recipe", recipe,
                             "-out", folder / "sequence.aseprite", workspace.path(source))

    @mcp.tool()
    def workbench_export_pixel_sprite(
        source: str, format: Literal["aseprite", "spritesheet", "mp4"] = "aseprite", revision: str | None = None,
        action: str | None = None, frame_timings: list[PixelFrameTiming] | None = None,
        all_frames: bool = False, frame_range: tuple[int, int] | None = None,
    ) -> dict[str, Any]:
        """Export a pixel drawing or animation to Aseprite, a PNG atlas or MP4.

        An animation source can be a workbench timeline JSON, .aseprite or
        .ase. Select an action by name for MP4, or omit it for the first action.
        Set all_frames to export every source frame once in timeline order.
        Set frame_range to [first, last] for an inclusive one-based source
        frame range. Each frame in the range plays once in source order.
        Optional frame_timings applies to the export using one-based source
        frame indices and integer durations in milliseconds.
        """
        path = workspace.path(source)
        selection_count = sum((action is not None, all_frames, frame_range is not None))
        if selection_count and format != "mp4":
            raise ValueError("The action, all_frames and frame_range options apply to MP4 export")
        if selection_count > 1:
            raise ValueError("Choose one of action, all_frames or frame_range")
        if not path.is_dir():
            if revision is not None:
                raise ValueError("A revision requires a saved pixel project")
            filename = {"aseprite": "sprite.aseprite", "spritesheet": "sprite.png", "mp4": "animation.mp4"}[format]
            out = workspace.output("pixel-sprite") / filename
            flags = ("-all-frames",) if all_frames else ()
            if action is not None:
                flags = ("-action", action)
            if frame_range is not None:
                flags = ("-frames", f"{frame_range[0]}:{frame_range[1]}")
            if frame_timings is not None:
                timing_file = out.with_name("frame-timings.json")
                write_json(timing_file, frame_timings)
                flags += ("-timings", timing_file)
            return workspace.run("pixel-animation", "-format", format, "-timeout", "3m", *flags, "-out", out, path)

        if frame_timings is not None:
            raise ValueError("Frame timing requires an animation source")
        if format == "mp4":
            raise ValueError("Open an Aseprite animation or a pixel timeline to export video")
        plan, identity = read_plan_snapshot(workspace.run, path, revision)
        if format == "aseprite":
            out = workspace.output("pixel-sprite") / "sprite.aseprite"
            report = workspace.run("export", "-format", format, "-rev", identity["revision_id"], "-out", out, path)
            if snapshot_identity(report) != identity:
                out.unlink()
                raise ValueError("The drawing snapshot changed while exporting the sprite")
            layers = [layer["name"] for layer in plan["layers"] if not layer.get("reference_only")]
            return {**identity, "file": report["path"], "size": report["output_px"],
                    "frames": 1, "layers": layers, "actions": []}
        return {**identity, **export_animation(animation_from_plan(plan), workspace.output("pixel-sprite"), format)}

    @mcp.tool()
    def workbench_compare_pixel_frames(source: str, reference_frame: int, current_frame: int) -> dict[str, Any]:
        """Compare two one-based source frames in an Aseprite file or pixel timeline.

        Return an overlay PNG and counts for added, removed and changed native pixels.
        The right and bottom edges of changed_bounds_xyxy are exclusive.
        """
        path = workspace.path(source)
        out = workspace.output("pixel-frame-diff") / "difference.png"
        return workspace.run("pixel-frame-diff", "-reference", reference_frame, "-current", current_frame,
                             "-out", out, path)

    @mcp.tool()
    def workbench_export_pixel_grid(
        project: str, revision: str | None = None, cell_size: int | None = None,
    ) -> dict[str, Any]:
        """Export a saved version as logical pixel cells. Specify cell_size only for a legacy empty project."""
        plan, identity = read_plan_snapshot(workspace.run, workspace.path(project), revision)
        size, layers = read_pixel_layers(plan, cell_size)
        grid = palette_document(plan["brief"]["title"], [(layer.name, layer.cells) for layer in layers])
        out = workspace.output("pixel-grid") / "grid.json"
        write_json(out, grid)
        return {**identity, "path": str(out), "cell_size": size, "grid_size": [len(layers[0].cells[0]), len(layers[0].cells)],
                "layers": [{"id": layer.id, "name": layer.name, "locked": layer.locked} for layer in layers]}

    @mcp.tool()
    def workbench_init_reference_ink(reference: str, guides: dict[str, Any]) -> dict[str, Any]:
        """Extract reference tone contours for material analysis. To draw a study, use workbench_init_paint_study."""
        source = workspace.path(reference)
        with source.open("rb") as stream:
            data = stream.read((16 << 20) + 1)
        if len(data) > 16 << 20:
            raise ValueError("The reference image exceeds 16 MiB")
        out = workspace.output("reference-ink")
        plan_path = out / "plan.json"
        # Run the optional scientific libraries in a separate interpreter to
        # isolate native initialization from the MCP server's worker threads.
        with tempfile.TemporaryDirectory(dir=out) as temp:
            sample, guide = Path(temp) / "reference", Path(temp) / "guide.json"
            sample.write_bytes(data)
            write_json(guide, guides)
            run_image_worker("reference_ink.py", REFERENCE_INK_WORKER, (sample, guide, plan_path),
                             "Reference ink extraction")
        plan = read_json(plan_path)
        project = out / "project"
        result = workspace.run("init", "-plan", plan_path, project)
        provenance = {
            "reference": str(source), "reference_sha256": hashlib.sha256(data).hexdigest(),
            "guides": guides, "project": str(project), "revision": result["current_revision"],
        }
        report = out / "reference-ink.json"
        write_json(report, provenance)
        return {**result, "project": str(project), "plan": str(plan_path), "provenance": str(report),
                "canvas_px": plan["canvas"], "layer_count": len(plan["layers"]), "method": "reference_extraction"}

    @mcp.tool()
    def workbench_fork_drawing(project: str, revision: str | None = None) -> dict[str, Any]:
        """Start an independent editable drawing from one saved revision with the same frozen operations."""
        source = workspace.path(project)
        out = workspace.output("drawing-fork")
        target = out / "project"
        result = workspace.run("fork", *with_revision(revision), source, target)
        report = out / "origin.json"
        record = {"project": str(target), "source_project": str(source), **result}
        write_json(report, record)
        return {"report": str(report), **record}

    @mcp.tool()
    def workbench_inspect(project: str, revision: str | None = None) -> dict[str, Any]:
        """Inspect a saved revision, its drawing readiness and its ordered motion parts."""
        path = workspace.path(project)
        drawing = workspace.run("inspect", "-scope", "workflow", *with_revision(revision), path)
        motion = workspace.run("inspect", "-scope", "motion", "-rev", drawing["revision_id"], path)
        if motion.get("revision") != drawing.get("revision"):
            raise ValueError("Workflow and motion map came from different snapshots")
        return {
            **fields(drawing, "project_id", "revision_id", "revision", "layout", "canvas", "status",
                     "render_profile", "export_ready", "stages", "paint_study", "paint_study_stage"),
            **fields(motion, "motion_parts", "inochi_rig"),
        }

    @mcp.tool()
    def workbench_motion_coverage(
        project: str, revision: str | None = None, expected_omission_layers: list[str] | None = None,
    ) -> dict[str, Any]:
        """Check which layers and marks will enter the motion model. List layers such as the stage backdrop that may be omitted."""
        pinned = workspace.run("inspect", "-scope", "motion-coverage", *with_revision(revision), workspace.path(project))
        expected = set(expected_omission_layers or ())
        unknown = expected - {layer["id"] for layer in pinned["layers"]}
        if unknown:
            raise ValueError(f"Unknown expected omission layers: {', '.join(sorted(unknown))}")
        affected = [layer for layer in pinned["layers"] if layer["id"] not in expected
                    and (layer.get("unassigned_mark_ids") or layer.get("disabled_marks"))]
        missing_count = sum(len(layer.get("unassigned_mark_ids", ())) for layer in affected)
        disabled_count = sum(len(layer.get("disabled_marks", ())) for layer in affected)
        report = {
            **pinned, "status": "coverage_complete" if pinned["enabled_part_count"] and not affected else "review_needed",
            "affected_layer_ids": [layer["id"] for layer in affected],
            "unexpected_unassigned_mark_count": missing_count, "unexpected_disabled_mark_count": disabled_count,
            "expected_omission_layers": sorted(expected),
        }
        file = workspace.output("motion-coverage") / "coverage.json"
        write_json(file, report)
        return {"report": str(file), **report}

    @mcp.tool()
    def workbench_pick(project: str, points: list[tuple[int, int]], revision: str | None = None,
                       proposal: str | None = None, limit: int = 5) -> dict[str, Any]:
        """Find the drawing objects visible at canvas pixels in a saved revision or frozen proposal."""
        if revision and proposal:
            raise ValueError("Choose either a saved revision or a proposal")
        source = ("-proposal", workspace.path(proposal)) if proposal else with_revision(revision)
        query = workspace.output("pick") / "points.json"
        write_json(query, points)
        return workspace.run("pick", *source, "-points", query, "-limit", limit, workspace.path(project))

    @mcp.tool()
    def workbench_review_mark_visibility(
        project: str, mark_samples: dict[str, list[tuple[int, int]]],
        revision: str | None = None, sample_scale: int = 1,
    ) -> dict[str, Any]:
        """Check selected line marks at the same pixels in lineart and full color.

        Give each mark ID and its zero-based samples on the output raster grid.
        Reports identify the covering paint or drawing marks. Samples away from
        the selected stroke and truncated stacks are accounted for separately.
        This checks visibility at the supplied points.
        """
        analyze_reference.validate_sample_scale(sample_scale)
        if not mark_samples or any(not points for points in mark_samples.values()):
            raise ValueError("Supply at least one sampled pixel for each selected line mark")
        project_path = workspace.path(project)
        plan, identity = read_plan_snapshot(workspace.run, project_path, revision)
        marks = {m["id"] for layer in plan["layers"] if not layer.get("reference_only")
                 for m in layer["marks"] if m["stage"] == "lineart"}
        unknown = sorted(mark_samples.keys() - marks)
        if unknown:
            raise ValueError("Unknown drawable line marks: " + ", ".join(unknown))
        by_mark = {mark: list(dict.fromkeys(points)) for mark, points in mark_samples.items()}
        points = sorted({point for group in by_mark.values() for point in group})
        batch_limit = workspace.run("capabilities").get("pixel_pick_max_points")
        if type(batch_limit) is not int or batch_limit < 1:
            raise ValueError("The engine does not support batch pixel lookup")
        lineart, painting = (
            pick_stacks(workspace.engine, project_path, identity, points, batch_limit,
                        mode=mode, scale=sample_scale, limit=64, include_occluded=True)
            for mode in ("lineart", "full")
        )
        result = {**identity, "sample_scale": sample_scale,
                  "marks": review_line_visibility(by_mark, lineart, painting, sample_scale)}
        report = workspace.output("mark-visibility") / "visibility.json"
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_reference_details(
        reference: str, regions: dict[str, tuple[int, int, int, int]],
    ) -> dict[str, Any]:
        """Save named reference views at native pixel size. Rectangles are [left, top, right, bottom] in the oriented source."""
        if not 1 <= len(regions) <= 24:
            raise ValueError("Give between 1 and 24 reference rectangles")
        image, source = analyze_reference.read_rgba(workspace.path(reference))
        for name, box in regions.items():
            if not name.strip():
                raise ValueError("Reference detail names cannot be blank")
            analyze_reference.validate_box(list(box), name, *image.size)
        out = workspace.output("reference-details")
        details = {}
        for index, (name, box) in enumerate(regions.items(), 1):
            path = out / f"detail-{index:02}.png"
            part = image.crop(box)
            part.save(path)
            details[name] = {"path": str(path), "box_xyxy": box, "size_px": part.size}
        result = {"reference": source, "reference_px": image.size, "details": details}
        report = out / "reference-details.json"
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_align_reference(
        reference: str, aligned_to: str, landmarks: dict[str, dict[str, tuple[float, float]]],
        sample_scale: int = 1, source_artwork_box: list[int] | None = None,
        canvas_box: list[int] | None = None,
    ) -> dict[str, Any]:
        """Align a replacement reference to the existing canvas using named landmark pairs.

        Each pair contains canvas_xy and source_xy. The native crop preserves source pixels.
        Use the aligned image for workbench reference diagnostics. sample_scale
        resamples directly from the source at that many pixels per canvas pixel.
        landmark_footprint locates the fitted landmarks' convex hull on the canvas.
        For publication pages, source_artwork_box is [left, top, right, bottom]
        in source pixels. Alignment must fit inside this panel, excluding captions
        and neighbouring illustrations.
        To align only part of the canvas, pass canvas_box as [left, top, right,
        bottom]. Keep canvas_xy landmarks in full-canvas coordinates. The report
        gives the aligned crop's canvas box for workbench_diagnose_line_region.
        """
        return register_reference(workspace.path(reference), workspace.path(aligned_to),
                                  landmarks, workspace.output("reference-registration"), sample_scale=sample_scale,
                                  source_artwork_box=source_artwork_box, canvas_box=canvas_box)

    @mcp.tool()
    def workbench_review_likeness(
        reference: str, draft: str, regions: dict[str, tuple[int, int, int, int]],
        previous: str | None = None, line_tolerance_px: float = 2,
    ) -> dict[str, Any]:
        """Review already aligned artwork. Compare silhouette, missed or extra strokes, and interior color per region.

        Supply named [left, top, right, bottom] rectangles on the shared canvas. Use previous to place an
        earlier draft beside the current one. The report includes a color-coded image and a crop board.
        """
        ref_path, draft_path = workspace.path(reference), workspace.path(draft)
        old_path = workspace.path(previous) if previous else None
        out = workspace.output("likeness-review")
        region_path = out / "regions.json"
        write_json(region_path, regions)
        args = [ref_path, draft_path, out, "--regions", region_path, "--line-tolerance", line_tolerance_px]
        if old_path:
            args.extend(("--previous", old_path))
        run_image_worker("likeness_review.py", LIKENESS_REVIEW_WORKER, args, "Likeness review")
        report = out / "likeness.json"
        return {"report": str(report), **read_json(report)}

    @mcp.tool()
    def workbench_review_motion(
        neutral: str, poses: dict[str, str], regions: dict[str, tuple[int, int, int, int]],
        attachments: dict[str, dict[str, Any]] | None = None, margin_px: int = 16, alpha_floor: int = 240,
    ) -> dict[str, Any]:
        """Review transparent runtime captures for silhouette-interior seams and detached moving details.

        Pose captures must share canvas coordinates with the neutral. Provide consecutive captures in
        playback order to measure intermittent thinning. Each optional attachment has driver and follower
        rectangles and an optional search_px. Choose neighboring textured patches expected to move together.
        """
        baseline = workspace.path(neutral)
        files = {name: str(workspace.path(path)) for name, path in poses.items()}
        out = workspace.output("motion-review")
        config = out / "captures.json"
        write_json(config, {"poses": files, "regions": regions, "attachments": attachments,
                            "margin_px": margin_px, "alpha_floor": alpha_floor})
        run_image_worker("motion_review.py", MOTION_REVIEW_WORKER, (baseline, config, out), "Motion review")
        return read_json(out / "motion-review.json")

    @mcp.tool()
    def workbench_diagnose_reference(
        project: str,
        reference: str,
        revision: str | None = None,
        regions: dict[str, tuple[int, int, int, int]] | None = None,
        color_probes: dict[str, dict[str, Any]] | None = None,
        alpha_mode: Literal["composite", "stored-rgb"] = "composite",
        focus: str | None = None,
        style_regions: dict[str, tuple[int, int, int, int]] | None = None,
        line_detail: bool = False,
    ) -> dict[str, Any]:
        """Compare an aligned reference image to a verified revision. Color probes use box_xyxy, swatch_rgb and max_channel_delta."""
        path, image = workspace.path(project), workspace.path(reference)
        out = workspace.output("reference")
        draft = out / "draft.png"
        rendered = workspace.run("export", "-format", "png", "-timeout", "3m",
                                 *with_revision(revision), "-out", draft, path)
        flags = workspace.reference_options(out, regions, color_probes, focus)
        if style_regions:
            style_path = out / "style-regions.json"
            write_json(style_path, style_regions)
            flags.extend(("--style-regions", style_path))
        if line_detail:
            flags.append("--line-detail")
        options = workspace.review_args(analyze_reference.argument_parser(), image, draft, "--draft-project", path,
                                        "--draft-rev", rendered["revision_id"], "--alpha-mode", alpha_mode,
                                        "--previews", 1, "--out", out, *flags)
        analyze_reference.analyze(options)
        report_path = out / "diagnostics.json"
        report = read_json(report_path)
        source = report["project_linking"]["sources"]["draft"]
        if source["revision"] != rendered["revision"] or source["project_id"] != rendered["project_id"]:
            raise ValueError("The diagnostics describe a different project revision")
        probes = report.get("color_probes", {}).get("probes", {})
        result = {
            "report": str(report_path), "draft": str(draft), "revision": rendered["revision"],
            "appearance": str(out / "appearance.png"), "contours": str(out / "contours.png"),
            "contour_hotspots": report["contour_hotspots"][:3],
            "appearance_hotspots": report["appearance_hotspots"][:3],
            "color_probes": {name: fields(probe, "box_xyxy", "draft") for name, probe in probes.items()},
        }
        if style_regions:
            result["style_samples"] = report["style_samples"]
        if line_detail:
            result["line_detail"] = {**report["line_detail"], "overlay": str(out / report["line_detail"]["overlay"]),
                                     "hotspots": report["line_detail_hotspots"][:3]}
        return result

    @mcp.tool()
    def workbench_diagnose_line_region(
        project: str, reference: str, canvas_box: tuple[int, int, int, int],
        revision: str | None = None, regions: dict[str, tuple[int, int, int, int]] | None = None,
        background: str = "#ffffff",
        render_mode: Literal["full", "lineart"] = "full",
        focus_mask: str | None = None,
        sample_scale: int = 1,
        link_extra_lines: bool = False,
        centerline: bool = False,
        audit_paint_occlusion: bool = False,
        supporting_reference: str | None = None,
        compare_paint_stages: bool = False,
        guided_paths: dict[str, list[tuple[float, float]]] | None = None,
        link_guided_lines: bool = False,
        nearby_radius_canvas_px: int | None = None,
        baseline_project: str | None = None,
        baseline_revision: str | None = None,
    ) -> dict[str, Any]:
        """Compare dark line position and direction against a cropped, already aligned reference.

        Supply the crop placement as canvas_box. Named regions and reported hotspots use full
        canvas coordinates. Background is used to view transparent line art.
        Choose lineart to measure authored lines after coloring has started.
        A focus_mask is a grayscale or alpha image the exact size of the reference crop.
        Only selected pixels can contribute detections or supply matches.
        For a reference aligned at sample_scale, supply the same integer here.
        The engine rerenders at that scale. Pixel counts refer to sampled pixels.
        A supporting_reference must be an independently aligned crop covering
        the same box at the same scale. Report missing lines confirmed by both
        references and draft lines present in neither. Keep one-source evidence
        in the region's reference_agreement counts.
        Set link_extra_lines to identify the frontmost drawing marks at up to 64
        extra-line samples per named region (or per hotspot without named regions).
        Set centerline to compare the strongest dark ridge across each line instead
        of counting the width of its dark band. Compare counts within one measurement.
        Set nearby_radius_canvas_px (1–6) to distinguish strict mismatches that
        have a nearby, direction-compatible line from ones with no such match.
        This uses a square search neighborhood and keeps the source agreement and
        strict counts unchanged. A nearby match can also be a different stroke.
        In lineart mode, audit_paint_occlusion also links the samples to the full
        paint stack. It identifies the exact line marks covered by an opaque base or
        shade stroke. Visibility in the stack does not measure final contrast.
        In full mode, compare_paint_stages compares reference line matches on
        both the lineart and finished render of the same revision. Its overlay
        locates persistent gaps and lines detected in just one stage.
        Supply guided_paths to compare those stages along named paths of 3–25
        canvas points. Each path is fitted on the reference, then held fixed
        when drawing stages are sampled. The report joins consecutive spans
        and distinguishes reference disagreements from missing drawing ink.
        Set link_guided_lines to find the frontmost authored stroke at up to
        16 sampled ridge pixels per guide that lose contrast after coloring.
        The report follows that stroke through the full stack and gives the
        IDs and opacity of marks above it. Visible strokes can still lose contrast.
        Supply baseline_revision to compare against an earlier saved version, or
        baseline_project to compare another project on the same canvas. Both drafts
        use the same render mode, reference samples, focus mask and scale. In this
        comparison the overlay shows lost, recovered and still-unmatched reference
        pixels; the report also retains any requested paint-stage measurements.
        """
        if link_guided_lines and guided_paths is None:
            raise ValueError("Supply guided_paths to look up their line marks")
        compare_paint_stages = compare_paint_stages or guided_paths is not None
        if audit_paint_occlusion and render_mode != "lineart":
            raise ValueError("Set render_mode to lineart for a paint occlusion review")
        if compare_paint_stages and render_mode != "full":
            raise ValueError("Set render_mode to full to compare lineart and painting")
        analyze_reference.validate_sample_scale(sample_scale)
        analyze_reference.nearby_line_radius(nearby_radius_canvas_px, sample_scale)
        source, source_info = analyze_reference.read_rgba(workspace.path(reference))
        supporting, supporting_info = (analyze_reference.read_rgba(workspace.path(supporting_reference))
                                       if supporting_reference is not None else (None, None))
        if supporting is not None and supporting.size != source.size:
            raise ValueError("The supporting reference must cover the same canvas box and sample scale")
        selection, mask_info = (analyze_reference.read_focus_mask(workspace.path(focus_mask), source.size)
                                if focus_mask is not None else (None, None))
        bg = analyze_reference.ImageColor.getcolor(background, "RGB")
        out = workspace.output("line-region")
        path, draft_path = workspace.path(project), out / "draft.png"
        scale_args = ("-scale", str(sample_scale)) if sample_scale != 1 else ()

        def render_region(source_path, version, destination):
            if render_mode == "lineart":
                identity = workspace.run("inspect", "-scope", "workflow", *with_revision(version), source_path)
                workspace.run("render", "-mode", "lineart", *scale_args, "-rev", identity["revision_id"],
                              source_path, destination, expect_json=False)
                return identity
            return workspace.run("export", "-format", "png", "-timeout", "3m", *scale_args,
                                 *with_revision(version), "-out", destination, source_path)

        rendered = render_region(path, revision, draft_path)
        draft, _ = analyze_reference.read_rgba(draft_path)
        reference_rgb = analyze_reference.comparison_rgb(source, bg, "composite")
        supporting_rgb = (analyze_reference.comparison_rgb(supporting, bg, "composite")
                          if supporting is not None else None)
        draft_rgb = analyze_reference.comparison_rgb(draft, bg, "composite")
        baseline_path = baseline_rgb = baseline_rendered = None
        if baseline_project is not None or baseline_revision is not None:
            baseline_path = out / "baseline.png"
            original = workspace.path(baseline_project) if baseline_project is not None else path
            baseline_rendered = render_region(original, baseline_revision, baseline_path)
            baseline_image, _ = analyze_reference.read_rgba(baseline_path)
            baseline_rgb = analyze_reference.comparison_rgb(baseline_image, bg, "composite")
        lineart_path = lineart_rgb = None
        if compare_paint_stages:
            lineart_path = out / "lineart.png"
            selected_rev = rendered["revision_id"]
            workspace.run("render", "-mode", "lineart", *scale_args, "-rev", selected_rev, path, lineart_path,
                          expect_json=False)
            observed = workspace.run("inspect", "-scope", "workflow", "-rev", selected_rev, path)
            if snapshot_identity(observed) != snapshot_identity(rendered):
                raise ValueError("The saved revision changed between painting and lineart renders")
            lineart, _ = analyze_reference.read_rgba(lineart_path)
            lineart_rgb = analyze_reference.comparison_rgb(lineart, bg, "composite")

        link_lines = link_extra_lines or audit_paint_occlusion
        if link_lines or link_guided_lines:
            batch_limit = workspace.run("capabilities").get("pixel_pick_max_points")
            if type(batch_limit) is not int or batch_limit < 1:
                raise ValueError("the engine does not support batch pixel lookup")

        def pick_extra(points):
            return pick_hits(workspace.engine, path, snapshot_identity(rendered), points, batch_limit,
                             mode=render_mode, scale=sample_scale)

        def pick_full_stack(points):
            return pick_stacks(workspace.engine, path, snapshot_identity(rendered), points, batch_limit,
                               scale=sample_scale, include_occluded=True)

        detail, crop, difference = analyze_reference.diagnose_line_region(
            reference_rgb, draft_rgb, canvas_box, regions or {}, focus_mask=selection, sample_scale=sample_scale,
            extra_line_picker=pick_extra if link_lines else None,
            paint_stack_picker=pick_full_stack if audit_paint_occlusion else None,
            centerline=centerline, supporting_reference=supporting_rgb, lineart=lineart_rgb,
            nearby_radius_canvas_px=nearby_radius_canvas_px, baseline=baseline_rgb,
        )
        overlay = out / "line-detail.png"
        difference.save(overlay)
        comparison = out / "comparison.png"
        reference_panels = [("Reference", reference_rgb)]
        if supporting_rgb is not None:
            reference_panels.append(("Supporting reference", supporting_rgb))
        if lineart_rgb is not None:
            sampled_box = tuple(value * sample_scale for value in canvas_box)
            reference_panels.append(("Lineart", lineart_rgb.crop(sampled_box)))
        if baseline_rgb is not None:
            sampled_box = tuple(value * sample_scale for value in canvas_box)
            reference_panels.append(("Baseline", baseline_rgb.crop(sampled_box)))
        analyze_reference.write_hotspot_preview(comparison, (0, 0, *crop.size),
                                                (*reference_panels, ("Draft", crop), ("Diff", difference)))
        result = {
            **fields(rendered, "project_id", "revision", "revision_id"),
            "reference": {**source_info, "size_px": source.size}, "canvas_box_xyxy": canvas_box,
            "background_rgb": bg, "render_mode": render_mode, "line_detail": detail,
            "draft": str(draft_path),
            "overlay": str(overlay), "comparison": str(comparison),
        }
        if mask_info is not None:
            result["focus_mask"] = mask_info
        if supporting_info is not None:
            result["supporting_reference"] = {**supporting_info, "size_px": supporting.size}
        if lineart_path is not None:
            result["lineart"] = str(lineart_path)
        if baseline_rendered is not None:
            result["baseline"] = {**fields(baseline_rendered, "project_id", "revision", "revision_id"),
                                  "draft": str(baseline_path)}
        if guided_paths is not None:
            guide_samples = {} if link_guided_lines else None
            paths, path_image = analyze_reference.reference_line_detail.compare_guided_paths(
                reference_rgb, lineart_rgb.crop(sampled_box), crop, canvas_box, sample_scale, guided_paths,
                supporting_reference=supporting_rgb, focus_mask=selection, lineart_only_samples=guide_samples,
            )
            if guide_samples is not None:
                points = sorted({point for samples in guide_samples.values() for point in samples})
                ink = pick_stacks(workspace.engine, path, snapshot_identity(rendered), points, batch_limit,
                                  mode="lineart", scale=sample_scale, limit=1) if points else {}
                paint = pick_full_stack(points) if points else {}
                visibility = review_guided_line_visibility(guide_samples, ink, paint, sample_scale)
                for name, review in visibility.items():
                    paths["paths"][name]["lineart_only_visibility"] = review
            path_overlay = out / "guided-paths.png"
            path_image.save(path_overlay)
            result["guided_paths"] = {**paths, "overlay": str(path_overlay)}
        report = out / "diagnostics.json"
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_diagnose_style_region(
        project: str, reference: str, canvas_box: tuple[int, int, int, int],
        regions: dict[str, tuple[int, int, int, int]] | None = None,
        revision: str | None = None, baseline_revision: str | None = None,
        sample_scale: int = 1, background: str = "#ffffff",
    ) -> dict[str, Any]:
        """Compare value, local contrast and dark detail in the same material areas.

        The reference is a registered crop. Supply its placement and named
        subregions in canvas coordinates. Use baseline_revision for before and
        after measurements at the same places and the same spatial scales.
        Fine contrast includes grain and scan texture. Use the mid-scale and
        coarse-value measurements alongside visual material comparisons.
        """
        analyze_reference.validate_sample_scale(sample_scale)
        source, info = analyze_reference.read_rgba(workspace.path(reference))
        names = regions or {"reference area": canvas_box}
        if len(names) > 24:
            raise ValueError("Give at most 24 named material samples")
        bg = analyze_reference.ImageColor.getcolor(background, "RGB")
        reference_rgb = analyze_reference.comparison_rgb(source, bg, "composite")
        out = workspace.output("style-region")
        target = workspace.path(project)

        def render(name, saved_revision):
            path = out / (name + ".png")
            result = workspace.run("export", "-format", "png", "-timeout", "3m", "-scale", sample_scale,
                                   *with_revision(saved_revision), "-out", path, target)
            rgba, _ = analyze_reference.read_rgba(path)
            return analyze_reference.comparison_rgb(rgba, bg, "composite"), snapshot_identity(result)

        draft, identity = render("draft", revision)
        baseline = baseline_identity = None
        if baseline_revision is not None:
            baseline, baseline_identity = render("baseline", baseline_revision)
        style = analyze_reference.diagnose_style_region(
            reference_rgb, draft, canvas_box, names, baseline=baseline, sample_scale=sample_scale,
        )
        result = {**identity, "reference": {**info, "size_px": source.size}, "canvas_box_xyxy": canvas_box,
                  "baseline": baseline_identity, "background_rgb": bg, "style_samples": style}
        report = out / "diagnostics.json"
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_probe_reference_segments(
        reference: str, canvas_box: tuple[int, int, int, int],
        segments: dict[str, tuple[tuple[float, float], tuple[float, float]]],
        sample_scale: int = 1, search_radius: float = 3.0, flank_distance: float = 1.8,
    ) -> dict[str, Any]:
        """Measure dark-line support near straight guides in an aligned reference.

        Supply the approximate endpoints in project canvas coordinates. Both endpoints
        can move across the guide within search_radius. The report shows contrast and
        the count of samples with dark ink between lighter neighbors. Low support
        indicates that the reference does not establish a reliable placement.
        """
        analyze_reference.validate_sample_scale(sample_scale)
        source, info = analyze_reference.read_rgba(workspace.path(reference))
        image = analyze_reference.comparison_rgb(source, (255, 255, 255), "composite")
        result = analyze_reference.reference_line_detail.probe_segments(
            image, canvas_box, sample_scale, segments, search_radius, flank_distance,
        )
        out = workspace.output("reference-segments")
        path = out / "segments.json"
        report = {"reference": {**info, "size_px": source.size}, "canvas_box_xyxy": canvas_box, **result}
        write_json(path, report)
        return {"report": str(path), **report}

    @mcp.tool()
    def workbench_probe_reference_path(
        reference: str, canvas_box: tuple[int, int, int, int], points: list[tuple[float, float]],
        sample_scale: int = 1, search_radius: float = 3.0, flank_distance: float = 1.8,
        supporting_reference: str | None = None, fit_shared_ink: bool = False,
    ) -> dict[str, Any]:
        """Check a hand-placed bent line using one shared set of join points.

        Provide 3–25 points on an aligned reference. Neighboring spans share each
        suggested joint. Evidence runs locate shorter gaps within each span at
        roughly one canvas pixel per sample. A second aligned reference with
        the same crop and scale supplies an independent reading of each run.
        Use fit_shared_ink to fit only where both references support dark ink.
        """
        analyze_reference.validate_sample_scale(sample_scale)
        source, info = analyze_reference.read_rgba(workspace.path(reference))
        image = analyze_reference.comparison_rgb(source, (255, 255, 255), "composite")
        report = {"reference": {**info, "size_px": source.size}, "canvas_box_xyxy": canvas_box}
        supporting_rgb = None
        if supporting_reference is not None:
            support, info = analyze_reference.read_rgba(workspace.path(supporting_reference))
            supporting_rgb = analyze_reference.comparison_rgb(support, (255, 255, 255), "composite")
            report["supporting_reference"] = {**info, "size_px": support.size}
        result = analyze_reference.reference_line_detail.probe_path(
            image, canvas_box, sample_scale, points, search_radius, flank_distance,
            supporting_reference=supporting_rgb, fit_shared_ink=fit_shared_ink,
        )
        out = workspace.output("reference-path")
        path = out / "path.json"
        report.update(result)
        write_json(path, report)
        return {"report": str(path), **report}

    @mcp.tool()
    def workbench_suggest_swatch(project: str, reference: str, diagnostics: str, probe: str) -> dict[str, Any]:
        """Fit a color correction from a named diagnostic swatch and generate a guarded candidate."""
        out = workspace.output("swatch") / "suggestion"
        options = workspace.review_args(suggest_paint_color.argument_parser(), workspace.path(reference),
                                        workspace.path(project), "--diagnostics", workspace.path(diagnostics),
                                        "--probe=" + probe, "--out", out)
        report = out / "paint-color.json"
        result = suggest_paint_color.suggest(options)
        write_json(report, result)
        return {
            "report": str(report), **fields(result, "status", "mark", "fitted_color", "swatch", "footprint"),
            **{name: str(out / filename) for name, filename in (
                ("proposal", "candidate/proposal.json"), ("preview", "candidate/preview.png"),
                ("comparison", "swatch-comparison.png"),
            ) if (out / filename).is_file()},
        }

    @mcp.tool()
    def workbench_plan_edit(project: str, request: dict[str, Any]) -> dict[str, Any]:
        """Check a proposed edit of the current revision without issuing a preview or committing it.

        Include the directly edited IDs in allowed_write_ids. If extra writes are
        required, the report gives the complete required set, the missing IDs,
        and the impact on each drawing stage. Review those before sending the
        request to workbench_preview_edit.
        """
        path = workspace.path(project)
        out = workspace.output("edit-plan")
        document = out / "request.json"
        write_json(document, request)
        try:
            result = workspace.run("plan", "-timeout", "3m", "-request", document, path)
        except EngineError as error:
            result = error.diagnostic
            if result.get("code") != "E_WRITE_SCOPE" or "write_scope" not in result:
                raise
        report = out / "plan-report.json"
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_preview_edit(project: str, request: dict[str, Any]) -> dict[str, Any]:
        """Preview an explicit workbench edit request. The engine validates its revision and write scope."""
        out = workspace.output("edit")
        document = out / "request.json"
        write_json(document, request)
        result = workspace.run("preview", "-timeout", "3m", "-request", document,
                               "-out", out / "candidate", workspace.path(project))
        write_json(out / "preview-report.json", result)
        return {"report": str(out / "preview-report.json"),
                **fields(result, "status", "base", "candidate_digest", "actual_write_ids", "edit",
                         "proposal_path", "preview_path", "pixel_guard")}

    @mcp.tool()
    def workbench_preview_ink_weights(project: str, rules: list[InkWeightRule]) -> dict[str, Any]:
        """Preview changes to line weight on selected drawing layers.

        Use layer IDs from the drawing plan. A rule selects all stroke kinds or
        just shape_stroke, path_stroke, pressure_stroke, or hatch. Width and
        opacity scales are relative to the current revision and default to 1.
        The preview preserves centerlines, paint geometry, and layer order.
        """
        plan, identity = read_plan_snapshot(workspace.run, workspace.path(project))
        request = make_ink_weight_edit(plan, identity, rules)
        return workbench_preview_edit(project, request)

    @mcp.tool()
    def workbench_preview_pixel_cells(
        project: str, layer_id: str, cells: list[dict[str, Any]], cell_size: int | None = None,
    ) -> dict[str, Any]:
        """Preview edits to one pixel layer using zero-based x, y and a #RRGGBB color or null to erase."""
        plan, identity = read_plan_snapshot(workspace.run, workspace.path(project))
        request, grid, changed = make_pixel_edit(plan, identity, layer_id, cells, cell_size)
        preview = workbench_preview_edit(project, request)
        path = Path(preview["report"]).with_name("grid.json")
        write_json(path, grid)
        return {**preview, "grid_path": str(path), "changed_cells": changed, "layer_id": layer_id}

    @mcp.tool()
    def workbench_preview_pixel_layer_split(
        project: str, layer_id: str, new_layer_name: str, cells: list[dict[str, Any]], cell_size: int | None = None,
    ) -> dict[str, Any]:
        """Extract painted cells into a new layer immediately above the source.

        For each selected cell provide zero-based x, y and under_color. A hex
        color fills the space the new layer will cover. Null leaves it empty.
        The preview guarantees that the visible sprite is unchanged.
        """
        plan, identity = read_plan_snapshot(workspace.run, workspace.path(project))
        request, grid, extracted_id = make_pixel_layer_split(plan, identity, layer_id, new_layer_name,
                                                            cells, cell_size)
        preview = workbench_preview_edit(project, request)
        if preview["pixel_guard"]["changed"]["changed_pixels"] != 0:
            raise ValueError("The extracted layer changed the visible sprite")
        path = Path(preview["report"]).with_name("grid.json")
        write_json(path, grid)
        return {**preview, "grid_path": str(path), "source_layer_id": layer_id,
                "layer_id": extracted_id, "extracted_cells": len(cells)}

    @mcp.tool()
    def workbench_preview_study_paint(
        project: str, stage: Literal["base", "shade"], objects: dict[str, Any],
    ) -> dict[str, Any]:
        """Preview a painting pass using colors, authored shade marks, or saved layers per object.

        After base is saved, shade can be applied in separate batches to objects without a shade layer.
        Saved layers report changed shape dependencies and retained document-space mark geometry.
        """
        if stage not in ("base", "shade"):
            raise ValueError("Choose base or shade")
        path = workspace.path(project)
        drawing = workspace.run("inspect", "-scope", "workflow", path)
        study = drawing.get("paint_study")
        allowed = ("lineart",) if stage == "base" else ("base", "shade")
        if not study or drawing["paint_study_stage"] not in allowed:
            raise ValueError(f"The {stage} pass needs a saved {allowed[0]} paint-study revision")
        registered = {object_["id"] for object_ in study["objects"] if object_.get("region")}
        if not objects or objects.keys() - registered or (stage == "base" and objects.keys() != registered):
            raise ValueError("Supply base paint for each declared object or shade for selected declared objects")
        if stage == "shade":
            saved_shade = next(item for item in drawing["stages"] if item["id"] == "shade")
            shaded = {mark["layer_id"] for mark in saved_shade.get("marks", [])}
            repeats = sorted(id_ for id_ in objects if id_ + "-shade" in shaded)
            if repeats:
                raise ValueError("These objects already have shade layers: " + ", ".join(repeats))
        shapes = {}
        if any(isinstance(value, dict) for value in objects.values()):
            plan, identity = read_plan_snapshot(workspace.run, path, drawing["revision_id"])
            if identity != snapshot_identity(drawing):
                raise ValueError("The paint replay no longer refers to the inspected project revision")
            shapes = plan["shapes"]
        operations, writes, after, replay = [], [], "", {}
        for object_ in study["objects"]:
            id_, region = object_["id"], object_.get("region")
            if id_ in objects:
                layer = id_ + "-" + stage
                value = objects[id_]
                locked = False
                if stage == "shade":
                    after = id_ + "-base"
                if isinstance(value, dict):
                    name, marks, locked = saved_paint_layer(value, id_, region, stage)
                    replay[id_] = review_paint_replay(value, shapes)
                elif stage == "base":
                    color = value
                    if not isinstance(color, str):
                        raise ValueError(f"Base for {id_} needs a hex color")
                    marks = [{"id": id_ + "-fill", "stage": stage, "source": region, "color": color}]
                    name = object_["name"] + " · 底色"
                else:
                    patches = value
                    if not isinstance(patches, list) or not patches or any(
                        not isinstance(mark, dict) or not isinstance(mark.get("id"), str)
                        or ("clip" in mark and mark["clip"] != region)
                        or ("stage" in mark and mark["stage"] != stage) for mark in patches
                    ):
                        raise ValueError(f"Shade for {id_} needs paint marks clipped to {region}")
                    marks = [{**mark, "clip": region, "stage": stage} for mark in patches]
                    name = object_["name"] + " · 明暗"
                addition = {"name": name, "after_layer_id": after, "marks": marks}
                if locked:
                    addition["locked"] = True
                operations.append({"op": "add_layer", "part_id": layer, "layer": addition})
                writes.extend([layer, *(mark["id"] for mark in marks)])
            after = id_ + "-line"
        preview = workbench_preview_edit(project, {
            "protocol_version": "0.1", "request_id": "study-" + uuid4().hex,
            "project_id": drawing["project_id"], "base_revision": drawing["revision"]["number"],
            "allowed_write_ids": sorted(set(writes)), "ops": operations,
        })
        result = {**preview, "stage": stage, "objects": list(objects)}
        if replay:
            result["paint_replay"] = replay
            write_json(Path(preview["report"]).with_name("paint-replay.json"), replay)
        return result

    @mcp.tool()
    def workbench_preview_layer_transfer(
        project: str, donor: str, layers: list[str], after_layer: str = "", remove_layers: list[str] | None = None,
        donor_revision: str | None = None, motion_parts: list[dict[str, Any]] | None = None, scale: int = 1,
    ) -> dict[str, Any]:
        """Copy specified drawing layers from an aligned saved version into a frozen target proposal."""
        target_path, donor_path = workspace.path(project), workspace.path(donor)
        selected, donor_id = read_plan_snapshot(workspace.run, donor_path, donor_revision)
        target, base = read_plan_snapshot(workspace.run, target_path)
        request, summary = build_layer_transfer(target, selected, base, layers, remove_layers or [], after_layer, motion_parts)
        preview = workbench_preview_edit(project, request)
        if preview["base"] != base["revision"]:
            raise ValueError("The layer transfer preview came from a different target revision")
        out = workspace.output("layer-transfer")
        verified = []
        with tempfile.TemporaryDirectory(dir=out) as scratch:
            for index, layer in enumerate(summary["copied_layers"]):
                first = workspace.run("export", "-format", "png", "-scale", scale, "-timeout", "3m", "-layer", layer,
                                      "-rev", donor_id["revision_id"], "-out", Path(scratch) / f"donor-{index}.png", donor_path)
                second = workspace.run("export", "-format", "png", "-scale", scale, "-timeout", "3m", "-layer", layer,
                                       "-proposal", workspace.path(preview["proposal_path"]),
                                       "-out", Path(scratch) / f"candidate-{index}.png", target_path)
                if any(first.get(key) != value for key, value in donor_id.items()):
                    raise ValueError("A rendered donor layer belongs to a different snapshot")
                if (second["project_id"] != base["project_id"] or second["base"] != base["revision"]
                        or second["candidate_digest"] != preview["candidate_digest"]):
                    raise ValueError("The rendered target layer belongs to a different candidate")
                if first["blob_sha256"] != second["blob_sha256"]:
                    raise ValueError(f"Transferred layer {layer} differs when rendered in isolation")
                verified.append({"id": layer, "png_sha256": first["blob_sha256"]})
        report = out / "transfer.json"
        result = {**summary, "target": base, "donor": donor_id, "raster_scale": scale,
                  "verified_layers": verified, "preview": preview}
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_compare_preview(
        project: str,
        reference: str,
        proposal: str,
        regions: dict[str, tuple[int, int, int, int]] | None = None,
        color_probes: dict[str, dict[str, Any]] | None = None,
        alpha_mode: Literal["composite", "stored-rgb"] = "composite",
        focus: str | None = None,
        focus_mask: str | None = None,
    ) -> dict[str, Any]:
        """Measure a frozen edit against its base and an aligned reference before commit. Keep preview.png and observation.json alongside the proposal."""
        project_path, image = workspace.path(project), workspace.path(reference)
        frozen = workspace.path(proposal)
        candidate = workspace.path(frozen.with_name("preview.png"))
        observation = workspace.path(frozen.with_name("observation.json"))
        observed = read_json(observation)
        base = observed.get("base") if isinstance(observed, dict) else None
        number = base.get("number") if isinstance(base, dict) else None
        if type(number) is not int or number < 1:
            raise ValueError("The preview observation is missing its base revision")
        out = workspace.output("preview-review")
        baseline = out / "baseline.png"
        rendered = workspace.run("export", "-format", "png", "-timeout", "3m", "-rev", f"r{number:03d}",
                                 "-out", baseline, project_path)
        if rendered["revision"] != base:
            raise ValueError("The preview observation belongs to a different base revision")
        flags = workspace.reference_options(out, regions, color_probes, focus, focus_mask)
        options = workspace.review_args(
            analyze_reference.argument_parser(), image, candidate, "--baseline", baseline,
            "--baseline-project", project_path, "--baseline-rev", rendered["revision_id"], "--draft-proposal", frozen,
            "--preview-observation", observation, "--alpha-mode", alpha_mode, "--previews", 1, "--out", out, *flags,
        )
        analyze_reference.analyze(options)
        report_path = out / "diagnostics.json"
        report = read_json(report_path)
        comparison = report["comparison"]
        sources = report["project_linking"]["sources"]
        probes = report.get("color_probes", {}).get("probes", {})
        error_map = comparison.get("edit_error_map")
        return {
            "report": str(report_path), "proposal": str(frozen), "preview_image": str(candidate),
            "base_image": str(baseline), "project_id": sources["draft"]["project_id"],
            "actual_write_ids": sources["draft"]["actual_write_ids"],
            **fields(comparison, "preview", "whole_image", "focus", "edit_scope"),
            "change_images": {kind: str(out / overlay["file"]) for kind, overlay in comparison["overlays"].items()},
            "color_probes": {name: fields(probe, "box_xyxy", "baseline", "draft", "draft_minus_baseline")
                             for name, probe in probes.items()},
            **({"edit_error_image": str(out / error_map["file"]),
                "edit_error_previews": {name: str(out / crop["file"]) for name, crop in error_map["previews"].items()}}
               if error_map is not None else {}),
        }

    @mcp.tool()
    def workbench_review_wardrobe(
        project: str, candidate: str, identity_layers: list[str], base_garments: list[str],
        candidate_garments: list[str], regions: dict[str, tuple[int, int, int, int]] | None = None,
        base_revision: str | None = None, candidate_revision: str | None = None, scale: int = 1,
    ) -> dict[str, Any]:
        """Compare isolated identity layers, garment coverage and composite regions between two saved drawings."""
        base_path, candidate_path = workspace.path(project), workspace.path(candidate)
        out = workspace.output("wardrobe-review")
        result = compare_wardrobe(workspace.run, workspace.engine, base_path, candidate_path,
                                  (base_revision, candidate_revision), identity_layers, (base_garments, candidate_garments),
                                  regions or {}, out, scale)
        report = out / "comparison.json"
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_commit(project: str, proposal: str) -> dict[str, Any]:
        """Commit an explicitly selected preview using the workbench transaction."""
        return workspace.run("commit", "-timeout", "3m", "-proposal", workspace.path(proposal),
                             workspace.path(project))

    @mcp.tool()
    def workbench_export_drawing(
        project: str, format: Literal["png", "ora", "psd", "svg"], revision: str | None = None, scale: int = 1,
        layer: str | None = None,
    ) -> dict[str, Any]:
        """Render PNG, layered ORA or PSD at 1–4×, or strict vector SVG at 1×.

        ORA and PSD keep saved painting object groups. A layer can be selected for PNG.
        """
        path = workspace.path(project)
        if layer is not None and format != "png":
            raise ValueError("Choose PNG to export an individual layer")
        out = workspace.output("drawing-export")
        flags = ("-layer", layer) if layer is not None else ()
        result = workspace.run("export", "-format", format, "-scale", scale, "-timeout", "3m",
                               *with_revision(revision), *flags, "-out", out / ("drawing." + format), path)
        report = out / "export.json"
        write_json(report, result)
        return {"report": str(report), **fields(result, "path", "revision", "revision_id", "blob_sha256",
                                               "raster_scale", "output_px", "layer_id")}

    @mcp.tool()
    def workbench_replay_timeline(
        project: str,
        mode: Literal["composed", "revision", "history"] = "composed",
        revision: str | None = None,
        from_revision: str | None = None,
        to_revision: str | None = None,
        duration: str | None = None,
        hold_final: str | None = None,
        overlap: float | None = None,
        guides: bool = True,
        layers: list[str] | None = None,
        include_cues: bool = False,
        explode: str = "",
        explode_style: str = "",
        explode_reassemble: bool | None = None,
        explode_frames: bool | None = None,
        explode_max_layers: int = 0,
        cursor: bool | None = None,
        cursor_style: str = "",
        cursor_scale: float | None = None,
        cursor_trail: bool | None = None,
        include_variants: bool | None = None,
    ) -> dict[str, Any]:
        """Generate a painting replay timeline JSON (and optional stage cue sheet) for a project.

        Modes: composed (choreographed guides -> lineart -> base -> shade reveal of one revision),
        revision (diff across saved revisions), or history (real recorded workspace operations).
        Set cursor=True (cursor_style: 'brush', 'pen', or 'ring'; cursor_scale in [0.4, 3.0];
        cursor_trail) to render a live brush cursor tracking active strokes. Set include_variants=True
        to add a dedicated variants stage and extra variant cel cards in 2.5D explode.
        Set explode (e.g. '8s') to append a post-painting 2.5D exploded-layer breakdown outro
        (explode_style: 'isometric', 'horizontal', 'cascade', 'sweep', or 'shelf'; optional
        explode_max_layers > 0 coalesces contiguous layers into <= N sheets).
        Pass the returned path to workbench_replay_frame or workbench_replay_export, or edit it first.
        """
        project_path = workspace.path(project)
        out = workspace.output("painting-timeline")
        timeline_path = out / "painting-timeline.json"
        flags: list[Any] = ["-mode", mode, *with_revision(revision)]
        if from_revision:
            flags.extend(("-from", from_revision))
        if to_revision:
            flags.extend(("-to", to_revision))
        if duration is not None:
            flags.extend(("-duration", duration))
        if hold_final is not None:
            flags.extend(("-hold-final", hold_final))
        if overlap is not None:
            flags.extend(("-overlap", str(overlap)))
        flags.append(bool_flag("guides", guides))
        flags.extend(layer_filter_flag(layers))
        flags.extend(explode_flags(explode, explode_style, explode_reassemble, explode_frames, explode_max_layers))
        flags.extend(cursor_variant_flags(cursor, cursor_style, cursor_scale, cursor_trail, include_variants))
        if include_cues:
            flags.extend(("-cues-out", out / "painting-cues.json"))
        flags.extend(("-out", timeline_path))
        result = workspace.run("painting-timeline", "generate", *flags, project_path)
        saved = read_json(timeline_path)
        return {**result, "stages": saved.get("stages", [])}

    @mcp.tool()
    def workbench_replay_history(
        project: str,
        raw: bool = False,
        from_revision: str | None = None,
        to_revision: str | None = None,
        duration: str | None = None,
        guides: bool = True,
        layers: list[str] | None = None,
        explode: str = "",
        explode_style: str = "",
        explode_reassemble: bool | None = None,
        explode_frames: bool | None = None,
        explode_max_layers: int = 0,
        cursor: bool | None = None,
        cursor_style: str = "",
        cursor_scale: float | None = None,
        cursor_trail: bool | None = None,
        include_variants: bool | None = None,
    ) -> dict[str, Any]:
        """Inspect raw workspace painting history or compile it into a replay timeline.

        Set raw=True to return the recorded history journal and revision summary.
        Set raw=False (default) to compile a history-mode painting-timeline.json.
        Optional cursor, include_variants, and explode (e.g. '8s') apply when raw=False.
        """
        project_path = workspace.path(project)
        out = workspace.output("painting-history")
        if raw:
            out_file = out / "history.json"
            result = workspace.run("painting-timeline", "history", "-raw", "-out", out_file, project_path)
            saved = read_json(out_file)
            return {**result, **fields(saved, "project_id", "has_journal", "revisions", "history_records")}
        out_file = out / "history-timeline.json"
        flags: list[Any] = []
        if from_revision:
            flags.extend(("-from", from_revision))
        if to_revision:
            flags.extend(("-to", to_revision))
        if duration is not None:
            flags.extend(("-duration", duration))
        flags.append(bool_flag("guides", guides))
        flags.extend(layer_filter_flag(layers))
        flags.extend(explode_flags(explode, explode_style, explode_reassemble, explode_frames, explode_max_layers))
        flags.extend(cursor_variant_flags(cursor, cursor_style, cursor_scale, cursor_trail, include_variants))
        flags.extend(("-out", out_file))
        result = workspace.run("painting-timeline", "history", *flags, project_path)
        saved = read_json(out_file)
        return {**result, "stages": saved.get("stages", [])}

    @mcp.tool()
    def workbench_replay_frame(
        project: str,
        progress: float | None = None,
        at: str | None = None,
        mode: Literal["composed", "revision", "history"] = "composed",
        timeline: str | None = None,
        revision: str | None = None,
        from_revision: str | None = None,
        to_revision: str | None = None,
        layers: list[str] | None = None,
        guides: bool | None = None,
        resolution: str = "",
        scale: int = 1,
        matte: str | None = None,
        explode: str = "",
        explode_style: str = "",
        explode_reassemble: bool | None = None,
        explode_frames: bool | None = None,
        explode_max_layers: int = 0,
        cursor: bool | None = None,
        cursor_style: str = "",
        cursor_scale: float | None = None,
        cursor_trail: bool | None = None,
        include_variants: bool | None = None,
    ) -> dict[str, Any]:
        """Render a single painting replay scrub PNG frame at normalized progress [0, 1] or timestamp (e.g. '3s').

        Supply either progress or at, not both. Omit matte for a transparent PNG or pass '#RRGGBB'.
        Pass resolution (e.g. '720p', '1080p', 'WxH') to inspect full-viewport 2.5D exploded frames
        or hi-DPI live brush cursor overlays.
        """
        if (progress is None) == (at is None):
            raise ValueError("Specify either progress (0..1) or at (e.g. '3s', '1500ms'), not both")
        project_path = workspace.path(project)
        out_file = workspace.output("replay-frame") / "frame.png"
        flags: list[Any] = []
        if timeline is not None:
            flags.extend(("-timeline", workspace.path(timeline)))
        else:
            flags.extend(("-mode", mode))
        flags.extend(with_revision(revision))
        if from_revision:
            flags.extend(("-from", from_revision))
        if to_revision:
            flags.extend(("-to", to_revision))
        flags.extend(layer_filter_flag(layers))
        if guides is not None:
            flags.append(bool_flag("guides", guides))
        flags.extend(explode_flags(explode, explode_style, explode_reassemble, explode_frames, explode_max_layers))
        flags.extend(cursor_variant_flags(cursor, cursor_style, cursor_scale, cursor_trail, include_variants))
        if resolution:
            flags.extend(("-resolution", resolution))
        flags.extend(("-scale", scale))
        if matte is not None:
            flags.extend(("-matte", matte))
        if progress is not None:
            flags.extend(("-progress", progress))
        else:
            flags.extend(("-at", at))
        flags.extend(("-out", out_file))
        return workspace.run("painting-replay", *flags, project_path)

    @mcp.tool()
    def workbench_replay_export(
        project: str,
        mode: Literal["composed", "revision", "history"] = "composed",
        timeline: str | None = None,
        revision: str | None = None,
        from_revision: str | None = None,
        to_revision: str | None = None,
        layers: list[str] | None = None,
        guides: bool | None = None,
        duration: str | None = None,
        fps: int = 30,
        resolution: str = "native",
        scale: int = 0,
        matte: str | None = None,
        crf: int = 15,
        explode: str = "",
        explode_style: str = "",
        explode_reassemble: bool | None = None,
        explode_frames: bool | None = None,
        explode_max_layers: int = 0,
        cursor: bool | None = None,
        cursor_style: str = "",
        cursor_scale: float | None = None,
        cursor_trail: bool | None = None,
        include_variants: bool | None = None,
    ) -> dict[str, Any]:
        """Export a painting replay MP4 video (requires FFmpeg on PATH).

        Use mode ('composed', 'revision', 'history') for automatic generation, or pass a saved/edited
        timeline JSON. Resolution accepts 'native', '720p', '1080p', '4k', or 'WxH'.
        Optional cursor / cursor_style ('brush', 'pen', 'ring') renders a live brush indicator;
        include_variants=True adds alternate variant poses to painting and 2.5D explode.
        Optional explode (e.g. '8s') appends a post-painting 2.5D exploded-layer breakdown outro
        (explode_style: 'isometric', 'horizontal', 'cascade', 'sweep', or 'shelf'; optional
        explode_max_layers > 0 coalesces contiguous layers into <= N sheets).
        """
        project_path = workspace.path(project)
        out_file = workspace.output("painting-replay") / "replay.mp4"
        flags: list[Any] = []
        if timeline is not None:
            flags.extend(("-timeline", workspace.path(timeline)))
        else:
            flags.extend(("-mode", mode))
        flags.extend(with_revision(revision))
        if from_revision:
            flags.extend(("-from", from_revision))
        if to_revision:
            flags.extend(("-to", to_revision))
        flags.extend(layer_filter_flag(layers))
        if guides is not None:
            flags.append(bool_flag("guides", guides))
        flags.extend(explode_flags(explode, explode_style, explode_reassemble, explode_frames, explode_max_layers))
        flags.extend(cursor_variant_flags(cursor, cursor_style, cursor_scale, cursor_trail, include_variants))
        if duration is not None:
            flags.extend(("-duration", duration))
        flags.extend(("-fps", fps, "-resolution", resolution))
        if scale != 0:
            flags.extend(("-scale", scale))
        if matte is not None:
            flags.extend(("-matte", matte))
        flags.extend(("-crf", crf, "-timeout", "3m", "-out", out_file))
        return workspace.run("painting-replay", *flags, project_path)

    @mcp.tool()
    def workbench_preview_inochi(project: str, proposal: str, rig: str | None = None,
                               scale: int = 1, stage_zoom: int = 1, pose: dict[str, list[float]] | None = None,
                               timeline: str | None = None, width: int = 640, height: int = 800,
                               render: bool = True) -> dict[str, Any]:
        """Preview a frozen proposal as INP and transparent PNGs. Use pose or timeline, or render=False for INP only."""
        project_path, frozen = workspace.path(project), workspace.path(proposal)
        flags = ("-inochi-rig", workspace.path(rig)) if rig else ()
        out = workspace.output("inochi-preview")
        result = workspace.run("export", "-format", "inp", "-allow-controller-loss", "-timeout", "3m", "-proposal", frozen,
                               "-scale", scale, "-inochi-stage-zoom", stage_zoom,
                               *flags, "-out", out / "preview.inp", project_path)
        report = out / "export.json"
        write_json(report, result)
        preview = workbench_render_inochi(str(out / "preview.inp"), pose=pose, timeline=timeline,
                                          width=width, height=height) if render else None
        return {
            "report": str(report), "render": preview,
            **fields(result, "path", "project_id", "base", "candidate_digest", "blob_sha256"),
            **fields(result["inochi"], "canvas_px", "raster_scale", "stage_zoom", "parameter_count", "tracking_binding_count"),
        }

    @mcp.tool()
    def workbench_preview_pet_accessory(
        project: str, parts: dict[str, str], anchor: list[float], strength: float = .08,
        mirror: bool = False,
    ) -> dict[str, Any]:
        """Bind a hanging ornament with editable tap motion. Map support and ornament to enabled part IDs.
        Anchor is normalized XY on the support. Mirror reflects the anchor and the swing direction.
        This template replaces an existing generated attachment on the same ornament.
        """
        state = workbench_inspect(project)
        enabled = {part["id"] for part in state["motion_parts"] if part["export_enabled"]}
        if set(parts.values()) - enabled or not state.get("inochi_rig"):
            raise ValueError("Choose enabled parts of a saved rig")
        rig, assignment = accessory_template(state["inochi_rig"], parts, anchor, strength=strength, mirror=mirror)
        proposal = preview_pet_rig(project, state, rig, {assignment["parameter"]: [1, 0]})
        package = proposal["preview"]["path"]
        motion = workbench_render_inochi(package, pet_demo=True, width=360, height=400)
        return {**proposal, "assignment": assignment, "motion": motion}

    @mcp.tool()
    def workbench_preview_pet_repair(project: str, minimum_ratio: float = .08) -> dict[str, Any]:
        """Audit the saved rig and preview a reversible reduction of folded deformation fields.
        The comparison is original on the left, candidate on the right. No edits are committed.
        Each pass processes the first 32 independent local findings. Review remaining risks and skipped bindings.
        """
        state = workbench_inspect(project)
        if not state.get("inochi_rig"):
            raise ValueError("Save a rig before checking its deformation keys")
        out = workspace.output("pet-repair")
        path = workspace.path(project)
        rev = state["revision_id"]
        base = workspace.run("export", "-format", "inp", "-allow-controller-loss", "-rev", rev,
                             "-out", out / "before.inp", path)
        before = workspace.run("rig-audit", out / "before.inp")
        write_json(out / "before.json", before)
        if before["model_sha256"] != base["blob_sha256"] or base["revision"] != state["revision"]:
            raise ValueError("The audit does not match the requested revision")
        ids = {p["node_id"]: p["part_id"] for p in base["inochi"]["parts"]}
        rig, changes, skipped, frames = repair_folds(state["inochi_rig"], before, ids, floor=minimum_ratio)
        result = {"before": str(out / "before.json"), "risks_before": before["at_risk_intervals"],
                  "unsupported": before["unsupported_bindings"], "changes": changes, "skipped": skipped,
                  "scope": before["scope"], "base": state["revision"]}
        if not changes:
            return {**result, "status": "no_candidate"}
        proposal = preview_pet_rig(project, state, rig, frames[0]["pose"])
        workspace.run("export", "-format", "inp", "-allow-controller-loss",
                      "-proposal", workspace.path(proposal["proposal_path"]), "-out", out / "after.inp", path)
        after = workspace.run("rig-audit", out / "after.inp")
        write_json(out / "after.json", after)
        if (after["at_risk_intervals"] >= before["at_risk_intervals"]
                or after["unsupported_bindings"] != before["unsupported_bindings"]
                or after["checked_bindings"] != before["checked_bindings"]):
            raise ValueError("Recheck failed to confirm improvement with equal coverage")
        original = workbench_export_pet(project, revision=rev)
        write_json(out / "findings.json", {"fps": 30, "frames": frames})
        pair = workbench_render_inochi(original["path"], timeline=str(out / "findings.json"),
                                      compare=proposal["preview"]["path"], width=480, height=540, physics=False)
        return {**proposal, **result, "after": str(out / "after.json"),
                "risks_after": after["at_risk_intervals"], "comparison": pair,
                "timeline": str(out / "findings.json")}

    @mcp.tool()
    def workbench_restore_revision(project: str, project_id: str, base: dict[str, Any],
                                   source: dict[str, Any], request_id: str) -> dict[str, Any]:
        """Append a restored revision after explicit selection. Base and source are exact inspect revision
        objects (number and blob_sha256). Reuse request_id to retry the identical restore.
        """
        document = workspace.output("restore") / "request.json"
        write_json(document, {"protocol_version": "0.1", "project_id": project_id, "request_id": request_id,
                              "base": base, "source": source})
        return workspace.run("restore", "-request", document, workspace.path(project))

    @mcp.tool()
    def workbench_preview_pet_attachment(
        project: str, source_part: str, target_part: str, point: list[float],
        travel: float = 32.0, pose: dict[str, list[float]] | None = None,
    ) -> dict[str, Any]:
        """Attach an accessory pivot to a point on another animated part, preserving the rest offset.
        Point uses normalized coordinates in the source crop. Travel is the per-axis limit in art pixels.
        """
        state = workbench_inspect(project)
        enabled = {p["id"] for p in state["motion_parts"] if p["export_enabled"]}
        if {source_part, target_part} - enabled:
            raise ValueError("Select two enabled parts")
        rig = attach_part(state["inochi_rig"], source_part, target_part, point, travel)
        return preview_pet_rig(project, state, rig, pose)

    @mcp.tool()
    def workbench_preview_pet_shape(
        project: str, parameter: str, source_part: str, target_part: str,
        mirror: bool = False, anchor: dict[str, float] | None = None,
        vertices: list[int] | None = None, center: list[float] | None = None,
        radius: float = 1.0, strength: float = 1.0,
        pose: dict[str, list[float]] | None = None,
    ) -> dict[str, Any]:
        """Transfer all keys of a parameter by stable ID. Optionally pin a seam to weighted vertex IDs
        on one triangle. This bakes local offsets only. Check that both parts share the same frame.
        """
        state = workbench_inspect(project)
        enabled = {p["id"] for p in state["motion_parts"] if p["export_enabled"]}
        if {source_part, target_part} - enabled:
            raise ValueError("Select enabled motion parts")
        weights = None if anchor is None else {int(k): w for k, w in anchor.items()}
        rig = transfer_shape(state["inochi_rig"], parameter, source_part, target_part,
                             mirror=mirror, anchor=weights, vertices=vertices, center=center,
                             radius=radius, strength=strength)
        if pose is None:
            param = next(p for p in rig["parameters"] if p["id"] == parameter)
            pose = {param["name"]: [param.get("keys", [-1, 0, 1])[-1], param.get("keys_y", [0])[-1]]}
        return preview_pet_rig(project, state, rig, pose)

    @mcp.tool()
    def workbench_preview_pet_mesh(
        project: str, part_id: str, triangles: list[int] | None = None,
        mirror: bool = False, free_vertices: list[int] | None = None, travel: float = 5.0,
        contour: list[list[float]] | None = None,
        pose: dict[str, list[float]] | None = None,
    ) -> dict[str, Any]:
        """Refine selected triangles, mirror the deformation field and optionally pin all but free_vertices.
        Re-register the mesh and preview an editable rig proposal. Cloth responds in the desktop host.
        """
        state = workbench_inspect(project)
        if part_id not in {p["id"] for p in state["motion_parts"] if p["export_enabled"]}:
            raise ValueError("Select an enabled motion part")
        if not state.get("inochi_rig"):
            raise ValueError("Save a project rig first")
        source = state["inochi_rig"]
        if contour is not None:
            source = contour_mesh(source, part_id, contour)
        rig = edit_mesh(source, part_id, triangles or [], mirror, free_vertices or [], travel)
        return preview_pet_rig(project, state, rig, pose)

    def preview_pet_rig(project, state, rig, pose):
        proposal = workbench_preview_edit(project, {
            "protocol_version": "0.1", "project_id": state["project_id"], "request_id": uuid4().hex,
            "base_revision": state["revision"]["number"], "allowed_write_ids": ["inochi-rig"],
            "ops": [{"op": "set_inochi_rig", "part_id": "inochi-rig", "inochi_rig": rig}],
        })
        out = workspace.output("pet-proposal")
        package = workspace.run("export", "-format", "dzpet", "-proposal", workspace.path(proposal["proposal_path"]),
                                "-timeout", "3m", "-out", out / "preview.dzpet", workspace.path(project))
        write_json(out / "export.json", package)
        render = workbench_render_inochi(package["path"], pose=pose, width=640, height=800)
        return {**proposal, "preview": {"path": package["path"], "render": render, "report": str(out / "export.json")}}

    @mcp.tool()
    def workbench_import_pet(artifact: str, roles: dict[str, str] | None = None) -> dict[str, Any]:
        """Check a trusted INP or Creator INX at seven poses and wrap it unchanged in a desktop package.
        Optional roles use unique parameter names or #UUID. HeadXY controls yaw and pitch, EyeOpenLeft/Right close toward the minimum. No source art is reconstructed.
        """
        out = workspace.output("pet-import")
        flags = []
        if roles is not None:
            write_json(out / "roles.json", roles)
            flags = ["-roles", out / "roles.json"]
        result = workspace.run("pet-import", *flags, "-out", out / "model.dzpet", workspace.path(artifact))
        write_json(out / "report.json", result)
        return {**result, "report": str(out / "report.json")}

    @mcp.tool()
    def workbench_export_pet(project: str, revision: str | None = None, scale: int = 1) -> dict[str, Any]:
        """Compile the saved revision and desktop control assignments into a standalone .dzpet."""
        out = workspace.output("desktop-pet")
        result = workspace.run("export", "-format", "dzpet", "-scale", scale, "-timeout", "3m",
                               *with_revision(revision), "-out", out / "character.dzpet", workspace.path(project))
        write_json(out / "export.json", result)
        return {"report": str(out / "export.json"), **fields(result, "path", "profile", "revision_id", "blob_sha256")}

    @mcp.tool()
    def workbench_export_inochi(
        project: str, rig: str | None = None, revision: str | None = None, bundle: bool = True,
        scale: int = 1, stage_zoom: int = 1, allow_controller_loss: bool = False,
    ) -> dict[str, Any]:
        """Export a revision as INP or stream bundle. allow_controller_loss keeps keys without desktop actions, corrective drivers or cloth simulation."""
        path = workspace.path(project)
        flags = ("-inochi-rig", workspace.path(rig)) if rig else ()
        out = workspace.output("inochi")
        if allow_controller_loss:
            flags += ("-allow-controller-loss",)
        kind = "zip" if bundle else "inp"
        destination = out / ("model." + kind)
        result = workspace.run("export", "-format", kind, "-timeout", "3m", *with_revision(revision),
                               "-scale", scale, "-inochi-stage-zoom", stage_zoom,
                               *flags, "-out", destination, path)
        write_json(out / "export.json", result)
        return {
            "report": str(out / "export.json"),
            **fields(result, "path", "profile", "revision", "revision_id", "blob_sha256"),
            **fields(result["inochi"], "canvas_px", "raster_scale", "stage_zoom", "parameter_count", "tracking_binding_count"),
        }

    def prepare_live_cloths(project: str, source_bundle: str, rig: str, pieces: list[dict[str, Any]]) -> dict[str, Any]:
        driver = workspace.engine.with_name("dezirobroso-cloth.exe" if sys.platform == "win32" else "dezirobroso-cloth")
        if not driver.is_file():
            raise ValueError("Install the cloth driver next to the workbench engine")
        base, _, _ = read_stream_bundle(workspace, workspace.path(source_bundle))
        details = base["model_details"]
        source_parts = {item["part_id"]: item for item in details["parts"]}
        defaults = {"columns": 8, "rows": 14, "pinned_rows": 5, "max_offset_px": 32,
                    "head_tug_px_per_degree": 2.55, "gravity_px_s2": 430, "wind_px_s2": 390}
        optional_fields = ("collider", "shear_compliance", "stretch_compliance", "damping_per_second",
                           "movable_regions", "anchor_bone")
        fields = defaults.keys() | {"part_id", *optional_fields}
        scale, stage_zoom = details.get("raster_scale", 1), details.get("stage_zoom", 1)
        recipes = {}
        for settings in pieces:
            if not isinstance(settings, dict) or settings.keys() - fields:
                raise ValueError("Each cloth piece needs part_id and optional mesh, force and collider settings")
            part_id = settings.get("part_id")
            if not isinstance(part_id, str) or part_id not in source_parts or part_id in recipes:
                raise ValueError("Choose distinct enabled motion parts in the source bundle")
            bounds = source_parts[part_id]["texture_bounds_xywh"]
            recipes[part_id] = {"version": 1, **defaults, **settings,
                                "texture_size_px": [value / scale for value in bounds[2:]]}
            for optional in optional_fields:
                if recipes[part_id].get(optional) is None:
                    recipes[part_id].pop(optional, None)
        project_path = workspace.path(project)
        saved = workspace.run("inspect", "-scope", "motion", "-rev", base["revision_id"], project_path)
        if saved["project_id"] != base["project_id"] or saved["revision"] != base["revision"]:
            raise ValueError("The source bundle does not match this saved project")
        config = next(iter(recipes.values())) if len(recipes) == 1 else {"version": 2, "pieces": list(recipes.values())}
        out = workspace.output("live-cloth")
        config_path, rig_path = out / "cloth.json", out / "rig.json"
        write_json(config_path, config)
        compiled = subprocess.run([str(driver), "rig", "-rig", str(workspace.path(rig)), "-config", str(config_path),
                                   "-out", str(rig_path)], stdin=subprocess.DEVNULL,
                                  capture_output=True, timeout=25, encoding="utf-8", errors="replace")
        if compiled.returncode:
            raise ValueError(compiled.stderr.strip() or "The cloth driver could not compile this configuration")
        export = workbench_export_inochi(str(project_path), str(rig_path), base["revision_id"], scale=scale, stage_zoom=stage_zoom)
        trial = read_json(Path(export["report"]))
        if trial["project_id"] != base["project_id"] or trial["revision"] != base["revision"]:
            raise ValueError("The cloth export moved away from its source revision")
        tested_parts = {item["part_id"]: item for item in trial["inochi"]["parts"]}
        attached = []
        for part_id, recipe in recipes.items():
            tested = tested_parts.get(part_id)
            if (not tested or tested["texture_bounds_xywh"] != source_parts[part_id]["texture_bounds_xywh"] or
                    tested.get("grid") != {"columns": recipe["columns"], "rows": recipe["rows"]}):
                raise ValueError(f"The live cloth grid or bounds did not match the source part {part_id}")
            attached.append(tested)
        attachment = {"attached_part": attached[0]} if len(attached) == 1 else {"attached_parts": attached}
        result = {"config": str(config_path), "rig": str(rig_path), "bundle": export["path"],
                  "driver": str(driver), "source_model_sha256": base["model_sha256"],
                  **attachment, "export": export}
        report = out / "cloth-export.json"
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_prepare_live_cloth(
        project: str, source_bundle: str, rig: str, part_id: str,
        columns: int = 8, rows: int = 14, pinned_rows: int = 5, max_offset_px: float = 32,
        head_tug_px_per_degree: float = 2.55, gravity_px_s2: float = 430, wind_px_s2: float = 390,
        collider: dict[str, float] | None = None, shear_compliance: float | None = None,
        stretch_compliance: float | None = None,
        movable_regions: list[tuple[int, int, int, int]] | None = None,
        damping_per_second: float | None = None,
        anchor_bone: Literal["Head", "Chest", "UpperChest"] | None = None,
    ) -> dict[str, Any]:
        """Prepare a live cloth rig. Optional movable regions are zero-based [left, top, right, bottom)
        vertex boxes below the pinned rows. All vertices outside them stay fixed.
        Capsule coordinates are relative to the cropped texture.
        Optional damping_per_second reduces overshoot and trailing swing.
        The selected VMC anchor_bone drives this piece; the default is Head.
        """
        return prepare_live_cloths(project, source_bundle, rig, [{
            "part_id": part_id, "columns": columns, "rows": rows, "pinned_rows": pinned_rows,
            "max_offset_px": max_offset_px, "head_tug_px_per_degree": head_tug_px_per_degree,
            "gravity_px_s2": gravity_px_s2, "wind_px_s2": wind_px_s2, "collider": collider,
            "shear_compliance": shear_compliance, "stretch_compliance": stretch_compliance,
            "movable_regions": movable_regions, "damping_per_second": damping_per_second, "anchor_bone": anchor_bone,
        }])

    @mcp.tool()
    def workbench_prepare_live_cloth_set(
        project: str, source_bundle: str, rig: str, pieces: list[dict[str, Any]],
    ) -> dict[str, Any]:
        """Prepare one live Inochi rig for several parts. Each piece takes part_id and the single-cloth mesh and force settings."""
        if len(pieces) < 2:
            raise ValueError("Specify at least two pieces")
        return prepare_live_cloths(project, source_bundle, rig, pieces)

    @mcp.tool()
    def workbench_retarget_inochi_rig(
        project: str, rig: str, part_map: dict[str, str], proposal: str | None = None,
        revision: str | None = None, scale: int = 1, stage_zoom: int = 1,
    ) -> dict[str, Any]:
        """Replace named part IDs throughout an Inochi rig and validate a trial export against a saved revision or frozen proposal."""
        if proposal is not None and revision is not None:
            raise ValueError("Choose either a saved revision or a frozen proposal")
        source = workspace.path(rig)
        with source.open("rb") as stream:
            data = stream.read((1 << 20) + 1)
        if len(data) > 1 << 20:
            raise ValueError("Inochi rig exceeds 1 MiB")
        try:
            updated = retarget_rig(json.loads(data), part_map)
        except (KeyError, AttributeError, TypeError) as error:
            raise ValueError("The source is not an Inochi rig JSON object") from error
        out = workspace.output("inochi-rig")
        path = out / "rig.json"
        write_json(path, updated)
        if proposal is not None:
            trial = workbench_preview_inochi(project, proposal, str(path), scale=scale, stage_zoom=stage_zoom, render=False)
        else:
            trial = workbench_export_inochi(project, str(path), revision, bundle=False, scale=scale, stage_zoom=stage_zoom)
        report = out / "retarget.json"
        result = {"rig": str(path), "source_rig": str(source), "source_rig_sha256": hashlib.sha256(data).hexdigest(),
                  "part_map": part_map, "trial": trial}
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_calibrate_inochi(
        project: str, rig: str, recording_csv: str, revision: str | None = None,
        from_frame: int | None = None, samples: int = 30,
        scale: int = 1, stage_zoom: int = 1,
    ) -> dict[str, Any]:
        """Recenter an OpenSeeFace rig from a selectable neutral clip, then export the requested project revision."""
        project_path = workspace.path(project)
        recording = workspace.path(recording_csv)
        calibration = measure_neutral(recording, samples, from_frame)
        original_rig = workspace.path(rig)
        updated, changes = recenter_rig(read_json(original_rig), calibration["neutral_degrees_roll_pitch_yaw"])
        out = workspace.output("tracking-calibration")
        rig_path = out / "rig.json"
        write_json(rig_path, updated)
        export = workbench_export_inochi(str(project_path), str(rig_path), revision, scale=scale, stage_zoom=stage_zoom)
        report_path = out / "calibration.json"
        report = {**calibration, "recording": str(recording), "original_rig": str(original_rig),
                  "rig": str(rig_path), "head_bindings": changes, "export": export}
        write_json(report_path, report)
        return {"report": str(report_path), **report}

    @mcp.tool()
    def workbench_inochi_nodes(artifact: str, node: int | None = None) -> dict[str, Any]:
        """List INP nodes, or inspect one node by UUID with its vertices, UV coordinates and triangles."""
        flags = ["-node", node] if node is not None else []
        return workspace.run("inochi-edit", *flags, workspace.path(artifact))

    @mcp.tool()
    def workbench_edit_inochi(artifact: str, model_sha256: str, changes: list[dict[str, Any]]) -> dict[str, Any]:
        """Create a separate INP candidate and run a mesh audit. Changes use node UUID and field:
        opacity/zsort/frequency/angle_damping/length_damping/gravity/length use value,
        anchor or vertex use point [x,y], vertex needs a zero-based vertex index.
        For deform also supply parameter UUID and key [xIndex,yIndex]; point is the absolute offset.
        masks takes masks [{source,mode}], grid takes grid [nx,ny] for an unrigged quad.
        """
        source = workspace.path(artifact)
        out = workspace.output("inochi-edit")
        request = out / "changes.json"
        write_json(request, {"model_sha256": model_sha256, "changes": changes})
        candidate = out / "model.inp"
        result = workspace.run("inochi-edit", "-recipe", request, "-out", candidate, source)
        audit = workspace.run("rig-audit", candidate)
        write_json(out / "audit.json", audit)
        return {**result, "recipe": str(request), "audit": str(out / "audit.json"),
                "at_risk_intervals": audit["at_risk_intervals"],
                "unsupported_bindings": audit["unsupported_bindings"]}

    @mcp.tool()
    def workbench_sync_inochi_texture(
        artifact: str, model_sha256: str, node: int, source: str,
        group: str = "", canvas_width: int = 0, crop: tuple[int, int, int, int] | None = None,
    ) -> dict[str, Any]:
        """Replace one dedicated INP Part texture from a same-sized PNG or registered SVG group.
        SVG uses resvg and [left,top,right,bottom] raster coordinates on the original page.
        Only use trusted, self-contained SVGs. Returns a new model; shared slots are rejected.
        """
        flags = ["-base", model_sha256, "-node", node, "-source", workspace.path(source)]
        if group:
            flags.extend(["-group", group])
        if canvas_width:
            flags.extend(["-canvas-width", canvas_width])
        if crop:
            flags.extend(["-crop", json.dumps(crop)])
        out = workspace.output("inochi-sync") / "model.inp"
        return workspace.run("inochi-sync", *flags, "-out", out, workspace.path(artifact))

    @mcp.tool()
    def workbench_sweep_inochi(
        artifact: str, parameters: list[str], regions: dict[str, tuple[int, int, int, int]],
        attachments: dict[str, dict[str, Any]] | None = None,
        width: int = 720, height: int = 780, half: bool = True,
        combinations: list[dict[str, list[float]]] | None = None,
    ) -> dict[str, Any]:
        """Render each selected parameter from neutral to both extremes, review seams and attachment motion.
        Select 1..6 exact names. Scan both axes and each 2D cell center, plus explicit combinations.
        Finite samples only, physics disabled.
        """
        if not 1 <= len(parameters) <= 6 or len(set(parameters)) != len(parameters):
            raise ValueError("Choose 1..6 unique parameter names")
        info = workbench_inspect_inochi(artifact)
        frames = [{"pose": {}}]
        labels = []
        for name in parameters:
            matches = [p for p in info["param"] if p["name"] == name]
            if len(matches) != 1:
                raise ValueError(f"Missing or ambiguous parameter {name}")
            p = matches[0]
            for axis in range(2 if p["is_vec2"] else 1):
                for side in ("min", "max"):
                    target = p[side][axis]
                    if target == p["defaults"][axis]:
                        continue
                    for step in (0.5, 1.0, 0.5, 0.0):
                        point = list(p["defaults"])
                        point[axis] += step * (target - point[axis])
                        frames.append({"pose": {name: point}})
                        labels.append({"parameter": name, "axis": axis, "value": point[axis]})
            if p["is_vec2"]:
                axes = p.get("axis_points")
                if not axes or len(axes) != 2 or min(map(len, axes)) < 2:
                    raise ValueError(f"Missing 2D key grid for {name}")
                if (len(axes[0])-1)*(len(axes[1])-1) > 128:
                    raise ValueError("More than 128 cells, use an explicit timeline")
                for i, (x, xx) in enumerate(zip(axes[0], axes[0][1:])):
                    for j, (y, yy) in enumerate(zip(axes[1], axes[1][1:])):
                        point = [p["min"][k] + v*(p["max"][k]-p["min"][k])
                                 for k, v in enumerate(((x+xx)/2, (y+yy)/2))]
                        frames.append({"pose": {name: point}})
                        labels.append({"parameter": name, "cell": [i, j], "center": point})
        if len(combinations or []) > 64:
            raise ValueError("Choose at most 64 combinations")
        for pose in combinations or []:
            if not pose or any(len(value) != 2 for value in pose.values()):
                raise ValueError("Expected nonempty poses with [x,y] pairs")
            frames.append({"pose": pose})
            labels.append({"combination": pose})
        if not labels:
            raise ValueError("Selected parameters have no travel")
        if width * height * len(frames) > 64_000_000:
            raise ValueError("Reduce resolution or scan fewer parameters (64 MP total)")
        root = workspace.output("inochi-sweep")
        timeline = root / "timeline.json"
        write_json(timeline, {"fps": 30, "frames": frames})
        render = workbench_render_inochi(artifact, timeline=str(timeline), width=width, height=height,
                                         half=half, physics=False)
        if render["model_sha256"] != info["model_sha256"]:
            raise ValueError("The model changed during the scan")
        directory = Path(render["directory"])
        poses = {f"pose-{i:03}": str(directory / f"{i:06}.png") for i in range(2, len(frames)+1)}
        track = dict(zip(poses, labels))
        write_json(root / "poses.json", track)
        review = workbench_review_motion(render["first_frame"], poses, regions, attachments)
        write_json(root / "review.json", review)
        return {"render": render, "poses": str(root / "poses.json"), "review": str(root / "review.json"),
                "evidence": review.get("evidence"), "timeline": str(timeline), "samples": len(frames),
                "coverage": {"cell_centers": sum("cell" in x for x in labels),
                             "combinations": len(combinations or []), "exhaustive": False}}

    @mcp.tool()
    def workbench_inspect_inochi(artifact: str) -> dict[str, Any]:
        """Read the INP hash, parameter names, limits, IDs and embedded Session bindings."""
        return workspace.run("inochi-info", workspace.path(artifact))

    @mcp.tool()
    def workbench_render_inochi(
        artifact: str, pose: dict[str, list[float]] | None = None,
        timeline: str | None = None, compare: str | None = None,
        width: int = 1280, height: int = 1440, half: bool = False, physics: bool = True,
        pet_demo: bool = False,
    ) -> dict[str, Any]:
        """Render transparent PNGs with the local Inochi2D SDK. Use [x,y] pairs by parameter name or #UUID,
        or a timeline JSON with fps and frames (pose, or angles and weights). Optional right-hand comparison.
        Set pet_demo for a .dzpet desktop animation with a replayable timeline.
        Offline results do not verify realtime Session tracking or performance.
        """
        if pose is not None and timeline is not None:
            raise ValueError("Choose pose or timeline")
        if not (1 <= width <= 4096 and 1 <= height <= 4096):
            raise ValueError("Expected 1..4096 pixels per side")
        if pose is not None and any(len(pair) != 2 for pair in pose.values()):
            raise ValueError("Expected [x, y] per parameter")
        flags = ["-width", width, "-height", height]
        if half:
            flags.append("-half")
        if not physics:
            flags.append("-no-physics")
        if timeline is not None:
            flags.extend(["-timeline", workspace.path(timeline)])
        elif pose is not None:
            flags.extend(["-pose", json.dumps(pose, allow_nan=False, separators=(",", ":"))])
        if compare is not None:
            flags.extend(["-compare", workspace.path(compare)])
        out = workspace.output("inochi-render") / "frames"
        if pet_demo:
            if any(item is not None for item in (timeline, pose, compare)):
                raise ValueError("The desktop demo requires a single .dzpet without other inputs")
            flags.extend(["-pet-demo", out.parent / "demo.json", "-zoom", 0.94])
        result = workspace.run("inochi-render", *flags, "-out", out, workspace.path(artifact))
        if pet_demo:
            result["timeline"] = str(out.parent / "demo.json")
        return {**result, "first_frame": str(out / "000001.png"), "receipt": str(out / "capture.json")}

    @mcp.tool()
    def workbench_inochi_strip(
        artifact: str, timeline: str, frame: int, crop: list[int] | None = None,
        width: int = 720, height: int = 780, zoom: float = 1.0,
        half: bool = False, physics: bool = True,
    ) -> dict[str, Any]:
        """Review up to nine consecutive frames around a one-based frame of an INP or DZPET replay.
        Crop is [left, top, width, height] in rendered pixels. Match the original viewport and zoom.
        The PNG highlights the selected frame. Use the full capture separately for delivery checks.
        """
        if frame < 1 or not (1 <= width <= 4096 and 1 <= height <= 4096 and 0 < zoom <= 64):
            raise ValueError("Expected a positive frame, 1..4096 dimensions and zoom in (0,64]")
        flags = ["-strip", frame, "-width", width, "-height", height, "-zoom", zoom,
                 "-timeline", workspace.path(timeline)]
        if crop is not None:
            flags.extend(["-crop", json.dumps(crop, separators=(",", ":"))])
        if half:
            flags.append("-half")
        if not physics:
            flags.append("-no-physics")
        out = workspace.output("inochi-strip") / "strip.png"
        return workspace.run("inochi-render", *flags, "-out", out, workspace.path(artifact))

    @mcp.tool()
    def workbench_audit_inochi_rig(artifact: str, timeline: str | None = None, sdk: bool = False) -> dict[str, Any]:
        """Check 1D local intervals and 5x5 samples per 2D cell for folds, collapse and part travel. With a timeline, check simultaneous deformations at its recorded frames instead. Set sdk=True with a timeline to evaluate actual SDK mesh vertices with physics."""
        flags = ["-timeline", workspace.path(timeline)] if timeline else []
        if sdk:
            if not timeline:
                raise ValueError("Provide a timeline for the SDK audit")
            flags.append("-sdk")
        return workspace.run("rig-audit", *flags, workspace.path(artifact))

    @mcp.tool()
    def workbench_check_inochi_capture(artifact: str, receipt: str, timeline: str | None = None) -> dict[str, Any]:
        """Check model and optional timeline hashes, feed.samples and capture skip counters. Does not evaluate video appearance."""
        args = [workspace.path(timeline)] if timeline else []
        return workspace.run("capture-check", workspace.path(artifact), workspace.path(receipt), *args)

    @mcp.tool()
    def workbench_verify_inochi(artifact: str) -> dict[str, Any]:
        """Check a model with the independent Inochi2D toolkit. Stream bundle manifests are checked before readback."""
        path = workspace.path(artifact)
        try:
            from inochi2d_toolkit import inp
            from inochi2d_toolkit.mcp_server import inochi_verify
        except ModuleNotFoundError as error:
            if error.name != "inochi2d_toolkit":
                raise
            raise RuntimeError("The optional inochi2d-toolkit package is not installed") from error
        if path.suffix.lower() != ".zip":
            return inochi_verify(str(path))
        manifest, model, scene = read_stream_bundle(workspace, path)
        document = inp.loads(model)
        tracking_count = verify_bundle_tracking(document, manifest)
        if scene is not None:
            verify_bundle_obs(document, manifest, scene)
        cloth_verification = {}
        if "cloth_runtime" in manifest:
            with ZipFile(path) as archive:
                config = read_cloth_archive(archive, manifest)[CLOTH_CONFIG]
            installed_driver = workspace.engine.with_name(CLOTH_DRIVER if sys.platform == "win32" else "dezirobroso-cloth")
            pieces = inspect_cloth(installed_driver, config)
            if pieces != manifest["cloth_runtime"].get("pieces"):
                raise ValueError("The runtime configuration does not match the recorded cloth pieces")
            cloth_verification = {"cloth_runtime_verified": True,
                                  "verified_cloth_channels": verify_cloth_model(document, manifest, pieces)}
        with tempfile.TemporaryDirectory() as temporary:
            extracted = Path(temporary) / "model.inp"
            extracted.write_bytes(model)
            result = inochi_verify(str(extracted))
        return {**result, "path": str(path), "model_sha256": manifest["model_sha256"], "manifest_verified": True,
                "verified_tracking_bindings": tracking_count, **({"obs_scene_verified": True} if scene is not None else {}),
                **({"portable_setup_verified": True} if "portable_setup" in manifest else {}), **cloth_verification}

    @mcp.tool()
    def workbench_verify_inochi_source(project: str, bundle: str) -> dict[str, Any]:
        """Compare the stream bundle's textures and dynamic masks with the exact saved project revision."""
        project_path = workspace.path(project)
        try:
            from inochi2d_toolkit import inp
        except ModuleNotFoundError as error:
            if error.name != "inochi2d_toolkit":
                raise
            raise RuntimeError("The optional inochi2d-toolkit package is not installed") from error
        manifest, model, scene = read_stream_bundle(workspace, workspace.path(bundle))
        document = inp.loads(model)
        verify_bundle_tracking(document, manifest)
        if scene is not None:
            verify_bundle_obs(document, manifest, scene)
        out = workspace.output("inochi-source-check")
        result = check_model_source(workspace.run, project_path, manifest, document, out)
        report = out / "source-check.json"
        write_json(report, result)
        return {"report": str(report), **result}

    @mcp.tool()
    def workbench_export_obs_scene(
        bundle: str,
        waist_y: int,
        session_size: tuple[int, int] | None = None,
        obs_size: tuple[int, int] | None = None,
        name: str | None = None,
        sender: str = "Inochi Session",
        include_model: bool = False,
        include_setup: bool = False,
        session_tracker: Literal["vmc", "openseeface"] | None = None,
        tracking_port: int | None = None,
        creator_model: str | None = None,
        cloth_config: str | None = None,
        cloth_input_port: int | None = None,
        obs_fps: Literal[30, 60] | None = None,
    ) -> dict[str, Any]:
        """Create OBS scenes and optionally a Windows setup and cloth runtime.

        Pass the bundle and cloth_config from the cloth preparation tool, with
        include_model and include_setup enabled. tracking_port then receives
        the driver's output in Session, and cloth_input_port receives VMC.
        Omitted dimensions use the bundle settings or its export scale.
        With a Windows setup, obs_fps selects the OBS profile's frame rate.
        An omitted rate uses the input bundle's setting or 60 FPS.
        """
        if include_setup and not include_model:
            raise ValueError("Set include_model to package the Windows setup")
        if not include_setup and (session_tracker is not None or tracking_port is not None):
            raise ValueError("Set include_setup to include a Session tracking preset")
        if obs_fps is not None and not include_setup:
            raise ValueError("Set include_setup to include an OBS frame rate preset")
        if creator_model is not None and not include_model:
            raise ValueError("Set include_model to package the Creator export")
        if cloth_config is not None:
            if not include_setup or session_tracker not in (None, "vmc") or sys.platform != "win32":
                raise ValueError("Package cloth with the Windows VMC setup and the model")
            cloth_input_port, tracking_port = cloth_ports(cloth_input_port, tracking_port)
            session_tracker = "vmc"
        elif cloth_input_port is not None:
            raise ValueError("Choose a cloth configuration before setting the cloth input port")
        try:
            from inochi2d_toolkit import inp
        except ModuleNotFoundError as error:
            if error.name != "inochi2d_toolkit":
                raise
            raise RuntimeError("The optional inochi2d-toolkit package is not installed") from error
        manifest, model, _ = read_stream_bundle(workspace, workspace.path(bundle))
        if include_model and "cloth_runtime" in manifest and cloth_config is None:
            raise ValueError("Use cloth_config from the prepared model to carry its runtime into the new bundle")
        document = inp.loads(model)
        handoff = None
        if creator_model is not None:
            source = workspace.path(creator_model)
            if source.suffix.lower() != ".inp":
                raise ValueError("Choose a Creator export in INP format")
            maximum = workspace.run("capabilities")["inp_output_limit_bytes"]
            with source.open("rb") as stream:
                creator_bytes = stream.read(maximum + 1)
            if len(creator_bytes) > maximum:
                raise ValueError("The Creator INP exceeds workbench export limits")
            edited = inp.loads(creator_bytes)
            tracking_count = verify_bundle_tracking(edited, manifest)
            original_tracking = [chunk for name, chunk in document.ext_sections if name == SESSION_BINDINGS]
            edited_tracking = [chunk for name, chunk in edited.ext_sections if name == SESSION_BINDINGS]
            if edited_tracking != original_tracking:
                raise ValueError("The Creator export changed the source Session bindings")
            restored = restore_creator_stage(document, edited, manifest["model_details"])
            check_creator_texture_resolution(edited, manifest["model_details"])
            atlases = compact_creator_atlases(edited)
            model = inp.dumps(edited) if restored or atlases else creator_bytes
            if len(model) > maximum:
                raise ValueError("The restored INP exceeds workbench export limits")
            handoff = {
                "base_model_sha256": manifest["model_sha256"],
                "creator_model_sha256": hashlib.sha256(creator_bytes).hexdigest(),
                "restored_stage_zoom": restored,
                "compacted_atlases": atlases,
            }
            details = {**manifest["model_details"], "parameter_count": len(edited.parameter_list),
                       "tracking_binding_count": tracking_count}
            manifest = {**manifest, "model_details": details, "model_sha256": hashlib.sha256(model).hexdigest(),
                        "creator_handoff": handoff}
            document = edited
        bounds = model_bounds(document, manifest["model_details"])
        session_size, obs_size = capture_sizes(manifest, session_size, obs_size)
        collection, placement = build_collection(manifest, bounds, waist_y, session_size, obs_size, name, sender)
        cloth = None
        if include_model:
            verify_bundle_tracking(document, manifest)
        if cloth_config is not None:
            cloth = prepare_cloth_package(workspace.engine.with_name(CLOTH_DRIVER), workspace.path(cloth_config),
                                          cloth_input_port, tracking_port, manifest["model_sha256"])
            channel_count = verify_cloth_model(document, manifest, cloth[0]["pieces"])
        path = workspace.output("obs") / "scene-collection.json"
        write_json(path, collection)
        result = {"path": str(path), "name": collection["name"], "model_sha256": manifest["model_sha256"],
                  "session_size": session_size, "obs_size": obs_size, "waist_y": waist_y, "scenes": placement}
        if handoff is not None:
            result["creator_handoff"] = handoff
        if cloth is not None:
            result["cloth_runtime"] = {"input_port": cloth_input_port, "session_port": tracking_port,
                                       "parts": len(cloth[0]["pieces"]), "channels": channel_count}
        if include_model:
            destination = path.with_name("stream-bundle.zip")
            setup = (session_tracker, tracking_port) if include_setup else None
            rate = obs_fps if obs_fps is not None else manifest.get("portable_setup", {}).get("fps", DEFAULT_OBS_FPS)
            write_live_bundle(destination, manifest, model, path.read_bytes(), waist_y=waist_y, session_size=session_size,
                              obs_size=obs_size, name=collection["name"], sender=sender, setup=setup, cloth=cloth,
                              obs_fps=rate)
            result["bundle_path"] = str(destination)
            if include_setup:
                result["obs_fps"] = rate
        return result

    return mcp


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--workspace", type=Path, required=True, help="root for tool-visible project files")
    frozen = getattr(sys, "frozen", False)
    default_engine = Path(sys.executable).resolve().parents[1] / "dezirobroso.exe" if frozen else None
    parser.add_argument("--engine", type=Path, required=not frozen, default=default_engine,
                        help="compiled dezirobroso CLI (the installed CLI by default)")
    parser.add_argument("--artifacts", type=Path, default=Path("out/agent-workbench"),
                        help="location for generated artifacts, relative to the workspace unless absolute")
    args = parser.parse_args()
    root = args.workspace.resolve(strict=True)
    engine = args.engine.resolve(strict=True)
    if not root.is_dir() or not engine.is_file():
        parser.error("workspace must be a directory and engine must be a file")
    workspace = Workspace(root=root, artifacts=(root / args.artifacts).resolve(), engine=engine)
    try:
        workspace.path(workspace.artifacts)
    except ValueError as error:
        parser.error(str(error))
    make_server(workspace).run(transport="stdio")


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == REFERENCE_INK_WORKER:
        from reference_ink import main as extract_reference_ink

        del sys.argv[1]
        extract_reference_ink()
    elif len(sys.argv) > 1 and sys.argv[1] == LIKENESS_REVIEW_WORKER:
        from likeness_review import main as review_likeness

        del sys.argv[1]
        review_likeness()
    elif len(sys.argv) > 1 and sys.argv[1] == MOTION_REVIEW_WORKER:
        from motion_review import main as review_motion

        del sys.argv[1]
        review_motion()
    else:
        main()
