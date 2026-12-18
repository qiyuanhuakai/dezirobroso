"""Expose the Dezirobroso drawing workbench, replay, pixel and Inochi2D tools to local MCP clients."""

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
from zipfile import ZipFile

from typing_extensions import TypedDict

try:
    from mcp.server.fastmcp import FastMCP
except ModuleNotFoundError as error:
    if error.name != "mcp":
        raise
    raise SystemExit("Install the MCP Python SDK with python -m pip install mcp") from error

import analyze_reference
from inochi_cloth_bundle import (
    CLOTH_CONFIG, CLOTH_DRIVER, inspect_cloth, read_cloth_archive, verify_cloth_model,
)
from inochi_obs import build_collection, model_bounds
from inochi_portable import verify_portable_setup
from inochi_source import check_model_source
from layer_transfer import read_plan_snapshot
from pixel_art import (
    make_pixel_edit, make_pixel_layer_split, palette_document, pixel_ora_grid, pixel_plan, pixel_png_grid,
    read_pixel_layers, sample_pixel_reference,
)
from pixel_animation import animation_from_plan, assemble_project_timeline, export_animation
from reference_project import (
    EngineError, pick_hits, pick_stacks, review_guided_line_visibility, run_engine, snapshot_identity,
)
from reference_registration import register_reference
from pet_authoring import accessory_template, repair_folds
from pet_rig import attach_part, contour_mesh, edit_mesh, transfer_shape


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


def make_server(workspace):
    mcp = FastMCP("dezirobroso-workbench")

    # =========================================================================
    # 1. Core Workspace & Drawing Editing (11 tools)
    # =========================================================================

    @mcp.tool()
    def workbench_capabilities() -> dict[str, Any]:
        """Discover drawing engine features, edit operations, export formats, and available Inochi2D validation."""
        engine = workspace.run("capabilities")
        engine["psd_profiles"] = [profile for profile in engine["psd_profiles"] if profile != "cubism-rgba8-v0"]
        engine.pop("motion_psd_cubism_mesh_coverage", None)
        return {
            "workspace": str(workspace.root),
            "artifacts": str(workspace.artifacts),
            "animation_backend": "inochi2d",
            "inochi_renderer_available": workspace.engine.with_name(
                "dezirobroso-inochi.exe" if sys.platform == "win32" else "dezirobroso-inochi").is_file(),
            "engine": engine,
            "inochi_toolkit_available": importlib.util.find_spec("inochi2d_toolkit") is not None,
            "live_cloth_driver_available": workspace.engine.with_name(
                "dezirobroso-cloth.exe" if sys.platform == "win32" else "dezirobroso-cloth").is_file(),
        }

    @mcp.tool()
    def workbench_init(source_plan: str, preview: bool = False) -> dict[str, Any]:
        """Create an editable drawing project from a plan JSON.

        For staged reference studies (brief.paint_study present) or when preview=True,
        also exports an initial r001 preview PNG.
        """
        plan_path = workspace.path(source_plan)
        plan_doc = read_json(plan_path)
        brief = plan_doc.get("brief") if isinstance(plan_doc, dict) else None
        is_study = bool(isinstance(brief, dict) and brief.get("paint_study"))
        out = workspace.output("paint-study" if is_study else "drawing")
        project = out / "project"
        result = workspace.run("init", "-plan", plan_path, project)
        response: dict[str, Any] = {"project": str(project), **result}
        if is_study or preview:
            name = "lineart.png" if is_study else "preview.png"
            rendered = workspace.run("export", "-format", "png", "-rev", "r001", "-out", out / name, project)
            response["preview_path"] = rendered["path"]
            if is_study:
                response["stage"] = "lineart"
        return response

    @mcp.tool()
    def workbench_init_reference_ink(reference: str, guides: dict[str, Any]) -> dict[str, Any]:
        """Extract reference tone contours into an editable project for material/ink analysis."""
        source = workspace.path(reference)
        with source.open("rb") as stream:
            data = stream.read((16 << 20) + 1)
        if len(data) > 16 << 20:
            raise ValueError("The reference image exceeds 16 MiB")
        out = workspace.output("reference-ink")
        plan_path = out / "plan.json"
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
    def workbench_inspect(
        project: str,
        revision: str | None = None,
        include_motion_coverage: bool = False,
        expected_omission_layers: list[str] | None = None,
    ) -> dict[str, Any]:
        """Inspect a saved revision, its drawing readiness, ordered motion parts, and optional motion coverage."""
        path = workspace.path(project)
        drawing = workspace.run("inspect", "-scope", "workflow", *with_revision(revision), path)
        motion = workspace.run("inspect", "-scope", "motion", "-rev", drawing["revision_id"], path)
        if motion.get("revision") != drawing.get("revision"):
            raise ValueError("Workflow and motion map came from different snapshots")
        result = {
            **fields(drawing, "project_id", "revision_id", "revision", "layout", "canvas", "status",
                     "render_profile", "export_ready", "stages", "paint_study", "paint_study_stage"),
            **fields(motion, "motion_parts", "inochi_rig"),
        }
        if include_motion_coverage or expected_omission_layers is not None:
            pinned = workspace.run("inspect", "-scope", "motion-coverage", "-rev", drawing["revision_id"], path)
            expected = set(expected_omission_layers or ())
            unknown = expected - {layer["id"] for layer in pinned["layers"]}
            if unknown:
                raise ValueError(f"Unknown expected omission layers: {', '.join(sorted(unknown))}")
            affected = [layer for layer in pinned["layers"] if layer["id"] not in expected
                        and (layer.get("unassigned_mark_ids") or layer.get("disabled_marks"))]
            missing_count = sum(len(layer.get("unassigned_mark_ids", ())) for layer in affected)
            disabled_count = sum(len(layer.get("disabled_marks", ())) for layer in affected)
            coverage = {
                **pinned,
                "status": "coverage_complete" if pinned["enabled_part_count"] and not affected else "review_needed",
                "affected_layer_ids": [layer["id"] for layer in affected],
                "unexpected_unassigned_mark_count": missing_count,
                "unexpected_disabled_mark_count": disabled_count,
                "expected_omission_layers": sorted(expected),
            }
            file = workspace.output("motion-coverage") / "coverage.json"
            write_json(file, coverage)
            result["motion_coverage"] = {"report": str(file), **coverage}
        return result

    @mcp.tool()
    def workbench_pick(
        project: str,
        points: list[tuple[int, int]],
        revision: str | None = None,
        proposal: str | None = None,
        mode: Literal["full", "lineart", "base"] = "full",
        scale: int = 1,
        limit: int = 8,
        include_occluded: bool = False,
        sample_color: bool = False,
        sample_radius: int = 0,
    ) -> dict[str, Any]:
        """Find drawing marks visible (or occluded) at output pixels, and optionally act as an eyedropper to sample exact/neighborhood RGBA and hex colors."""
        if revision and proposal:
            raise ValueError("Choose either a saved revision or a proposal")
        if isinstance(sample_radius, bool) or not isinstance(sample_radius, int) or not (0 <= sample_radius <= 16):
            raise ValueError("sample_radius must be an integer between 0 and 16")
        if sample_radius > 0 and not sample_color:
            raise ValueError("sample_color must be True when sample_radius > 0")
        source = ("-proposal", workspace.path(proposal)) if proposal else with_revision(revision)
        query = workspace.output("pick") / "points.json"
        write_json(query, points)
        flags: list[Any] = [*source, "-points", query, "-mode", mode, "-scale", scale, "-limit", limit]
        if include_occluded:
            flags.append("-include-occluded")
        if sample_color:
            flags.append("-sample-color")
            flags.extend(("-sample-radius", sample_radius))
        return workspace.run("pick", *flags, workspace.path(project))

    @mcp.tool()
    def workbench_plan_edit(project: str, request: dict[str, Any]) -> dict[str, Any]:
        """Dry-run an edit request against the current revision to verify write scope and stage impact."""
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
        """Preview an explicit workbench edit request, returning the frozen proposal and rendered preview PNG."""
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
    def workbench_commit(project: str, proposal: str) -> dict[str, Any]:
        """Commit an explicitly reviewed preview proposal using the workbench transaction."""
        return workspace.run("commit", "-timeout", "3m", "-proposal", workspace.path(proposal),
                             workspace.path(project))

    @mcp.tool()
    def workbench_restore_revision(
        project: str, project_id: str, base: dict[str, Any], source: dict[str, Any], request_id: str,
    ) -> dict[str, Any]:
        """Append a restored revision after explicit selection. Base and source are exact inspect revision objects."""
        document = workspace.output("restore") / "request.json"
        write_json(document, {"protocol_version": "0.1", "project_id": project_id, "request_id": request_id,
                              "base": base, "source": source})
        return workspace.run("restore", "-request", document, workspace.path(project))

    @mcp.tool()
    def workbench_export_drawing(
        project: str,
        format: Literal["png", "ora", "psd", "svg"] = "png",
        revision: str | None = None,
        scale: int = 1,
        layer: str | None = None,
        variant: dict[str, str] | None = None,
        mode: Literal["full", "lineart", "base", "layout"] = "full",
        svg_profile: Literal["strict-vector", "hybrid"] | None = None,
    ) -> dict[str, Any]:
        """Render PNG, layered ORA or PSD at 1–4x, or SVG (strict-vector or hybrid).

        Supports optional layer isolation, variant swap selection (GROUP -> NAME), and
        render mode (full/lineart/base/layout for PNG).
        """
        path = workspace.path(project)
        if layer is not None and variant is not None:
            raise ValueError("Choose either layer or variant, not both")
        if variant is not None and not variant:
            raise ValueError("variant must contain at least one GROUP=NAME entry")
        if layer is not None and format not in ("png", "svg"):
            raise ValueError("Choose PNG or SVG to export an individual layer")
        if svg_profile is not None and format != "svg":
            raise ValueError("svg_profile applies only to SVG export")
        if mode != "full":
            if format != "png" or variant is not None:
                raise ValueError("Non-full render mode applies only to PNG exports without variant selection")
            out = workspace.output("drawing-render")
            out_png = out / f"drawing-{mode}.png"
            flags: list[Any] = ["-mode", mode, "-scale", scale, *with_revision(revision)]
            if layer is not None:
                flags.extend(("-layer", layer))
            workspace.run("render", *flags, path, out_png, expect_json=False)
            return {"path": str(out_png), "mode": mode, "raster_scale": scale,
                    **({"layer_id": layer} if layer else {})}
        out = workspace.output("drawing-export")
        flags = ["-format", format, "-scale", scale, "-timeout", "3m", *with_revision(revision)]
        if layer is not None:
            flags.extend(("-layer", layer))
        if variant:
            spec = ",".join(f"{k}={v}" for k, v in variant.items())
            flags.extend(("-variant", spec))
        if svg_profile is not None:
            flags.extend(("-profile", svg_profile))
        result = workspace.run("export", *flags, "-out", out / ("drawing." + format), path)
        report = out / "export.json"
        write_json(report, result)
        return {"report": str(report), **fields(result, "path", "profile", "revision", "revision_id", "blob_sha256",
                                               "raster_scale", "output_px", "layer_id", "variants")}

    # =========================================================================
    # 2. Reference Alignment, Diagnostics & Audits (6 tools)
    # =========================================================================

    @mcp.tool()
    def workbench_ref_audit(
        project: str,
        reference: str,
        revision: str | None = None,
        layers: list[str] | None = None,
        propose_calibration: bool = False,
        max_delta: float = 18.0,
    ) -> dict[str, Any]:
        """Run fast native Go occlusion-aware reference audit against an aligned reference PNG.

        Ranks per-layer visible Delta-E p50/p95 and silhouette IoU, detects occluded color leaks,
        banded gradients, jagged contours, and interior holes, renders a 4-panel diagnostic board,
        and optionally emits an occlusion-safe color calibration request JSON.
        """
        project_path = workspace.path(project)
        ref_path = workspace.path(reference)
        out = workspace.output("ref-audit")
        flags: list[Any] = ["-ref", ref_path, *with_revision(revision), "-out", out, "-max-delta", max_delta]
        if layers is not None:
            cleaned = []
            for item in layers:
                if not isinstance(item, str) or not item.strip() or "," in item:
                    raise ValueError(f"Invalid layer ID in layer filter: {item!r}")
                cleaned.append(item.strip())
            if cleaned:
                flags.extend(("-layers", ",".join(cleaned)))
        proposal_req = out / "calibration-request.json"
        if propose_calibration:
            flags.extend(("-propose", proposal_req))
        result = workspace.run("ref-audit", *flags, project_path)
        if propose_calibration and proposal_req.is_file():
            result["proposal_request"] = str(proposal_req)
        return result

    @mcp.tool()
    def workbench_variant(
        project: str,
        action: Literal["list", "sheet", "audit"] = "audit",
        revision: str | None = None,
        group: str | None = None,
        scale: int = 1,
    ) -> dict[str, Any]:
        """List, render contact sheets for, or audit pose/expression swap layer variants."""
        if action not in ("list", "sheet", "audit"):
            raise ValueError(f"Unsupported variant action: {action!r}")
        project_path = workspace.path(project)
        flags: list[Any] = [*with_revision(revision)]
        if action == "list":
            if group:
                raise ValueError("group filter applies only to sheet and audit actions")
            return workspace.run("variant", "list", *flags, project_path)
        if group:
            flags.extend(("-group", group))
        out = workspace.output(f"variant-{action}")
        if action == "sheet":
            sheet = out / "variant-sheet.png"
            flags.extend(("-scale", scale, "-out", sheet))
            return workspace.run("variant", "sheet", *flags, project_path)
        flags.extend(("-out", out))
        return workspace.run("variant", "audit", *flags, project_path)

    @mcp.tool()
    def workbench_align_reference(
        reference: str, aligned_to: str, landmarks: dict[str, dict[str, tuple[float, float]]],
        sample_scale: int = 1, source_artwork_box: list[int] | None = None,
        canvas_box: list[int] | None = None,
    ) -> dict[str, Any]:
        """Align a reference image to the project canvas using named landmark pairs (canvas_xy & source_xy)."""
        return register_reference(workspace.path(reference), workspace.path(aligned_to),
                                  landmarks, workspace.output("reference-registration"), sample_scale=sample_scale,
                                  source_artwork_box=source_artwork_box, canvas_box=canvas_box)

    @mcp.tool()
    def workbench_review_likeness(
        reference: str, draft: str, regions: dict[str, tuple[int, int, int, int]],
        previous: str | None = None, line_tolerance_px: float = 2,
    ) -> dict[str, Any]:
        """Review aligned artwork per region for silhouette, missed/extra strokes, and interior color."""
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
    def workbench_diagnose_reference(
        project: str,
        reference: str,
        revision: str | None = None,
        proposal: str | None = None,
        regions: dict[str, tuple[int, int, int, int]] | None = None,
        color_probes: dict[str, dict[str, Any]] | None = None,
        alpha_mode: Literal["composite", "stored-rgb"] = "composite",
        focus: str | None = None,
        focus_mask: str | None = None,
        style_regions: dict[str, tuple[int, int, int, int]] | None = None,
        line_detail: bool = False,
    ) -> dict[str, Any]:
        """Compare an aligned reference image to a saved revision OR a frozen edit proposal before commit."""
        if target not in ("bundle", "inp", "dzpet"):
            raise ValueError(f"Unsupported Inochi export target: {target!r}")
        if revision and proposal:
            raise ValueError("Choose either a saved revision or a frozen proposal")
        if render and target == "bundle":
            raise ValueError("render applies only to target='inp' or target='dzpet'")
        if proposal is not None and (style_regions or line_detail):
            raise ValueError("style_regions and line_detail apply only to saved revisions, not proposals")
        project_path, image = workspace.path(project), workspace.path(reference)
        if proposal is not None:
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

        out = workspace.output("reference")
        draft = out / "draft.png"
        rendered = workspace.run("export", "-format", "png", "-timeout", "3m",
                                 *with_revision(revision), "-out", draft, project_path)
        flags = workspace.reference_options(out, regions, color_probes, focus, focus_mask)
        if style_regions:
            style_path = out / "style-regions.json"
            write_json(style_path, style_regions)
            flags.extend(("--style-regions", style_path))
        if line_detail:
            flags.append("--line-detail")
        options = workspace.review_args(analyze_reference.argument_parser(), image, draft, "--draft-project", project_path,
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
    def workbench_diagnose_region(
        project: str,
        reference: str,
        canvas_box: tuple[int, int, int, int],
        kind: Literal["line", "style"] = "line",
        revision: str | None = None,
        regions: dict[str, tuple[int, int, int, int]] | None = None,
        background: str = "#ffffff",
        sample_scale: int = 1,
        baseline_project: str | None = None,
        baseline_revision: str | None = None,
        render_mode: Literal["full", "lineart"] = "full",
        focus_mask: str | None = None,
        link_extra_lines: bool = False,
        centerline: bool = False,
        audit_paint_occlusion: bool = False,
        supporting_reference: str | None = None,
        compare_paint_stages: bool = False,
        guided_paths: dict[str, list[tuple[float, float]]] | None = None,
        link_guided_lines: bool = False,
        nearby_radius_canvas_px: int | None = None,
    ) -> dict[str, Any]:
        """Diagnose a cropped aligned reference region for dark line accuracy (kind='line') or value/contrast/material style (kind='style')."""
        if kind not in ("line", "style"):
            raise ValueError(f"Unsupported region diagnostic kind: {kind!r}")
        analyze_reference.validate_sample_scale(sample_scale)
        bg = analyze_reference.ImageColor.getcolor(background, "RGB")
        target = workspace.path(project)

        if kind == "style":
            source, info = analyze_reference.read_rgba(workspace.path(reference))
            names = regions or {"reference area": canvas_box}
            if len(names) > 24:
                raise ValueError("Give at most 24 named material samples")
            reference_rgb = analyze_reference.comparison_rgb(source, bg, "composite")
            out = workspace.output("style-region")

            def render_style(name, saved_revision, source_project=target):
                path = out / (name + ".png")
                res = workspace.run("export", "-format", "png", "-timeout", "3m", "-scale", sample_scale,
                                    *with_revision(saved_revision), "-out", path, source_project)
                rgba, _ = analyze_reference.read_rgba(path)
                return analyze_reference.comparison_rgb(rgba, bg, "composite"), snapshot_identity(res)

            draft, identity = render_style("draft", revision)
            baseline = baseline_identity = None
            if baseline_project is not None or baseline_revision is not None:
                original = workspace.path(baseline_project) if baseline_project is not None else target
                baseline, baseline_identity = render_style("baseline", baseline_revision, original)
            style = analyze_reference.diagnose_style_region(
                reference_rgb, draft, canvas_box, names, baseline=baseline, sample_scale=sample_scale,
            )
            result = {**identity, "reference": {**info, "size_px": source.size}, "canvas_box_xyxy": canvas_box,
                      "baseline": baseline_identity, "background_rgb": bg, "style_samples": style}
            report = out / "diagnostics.json"
            write_json(report, result)
            return {"report": str(report), **result}

        if link_guided_lines and guided_paths is None:
            raise ValueError("Supply guided_paths to look up their line marks")
        compare_paint_stages = compare_paint_stages or guided_paths is not None
        if audit_paint_occlusion and render_mode != "lineart":
            raise ValueError("Set render_mode to lineart for a paint occlusion review")
        if compare_paint_stages and render_mode != "full":
            raise ValueError("Set render_mode to full to compare lineart and painting")
        analyze_reference.nearby_line_radius(nearby_radius_canvas_px, sample_scale)
        source, source_info = analyze_reference.read_rgba(workspace.path(reference))
        supporting, supporting_info = (analyze_reference.read_rgba(workspace.path(supporting_reference))
                                       if supporting_reference is not None else (None, None))
        if supporting is not None and supporting.size != source.size:
            raise ValueError("The supporting reference must cover the same canvas box and sample scale")
        selection, mask_info = (analyze_reference.read_focus_mask(workspace.path(focus_mask), source.size)
                                if focus_mask is not None else (None, None))
        out = workspace.output("line-region")
        draft_path = out / "draft.png"
        scale_args = ("-scale", str(sample_scale)) if sample_scale != 1 else ()

        def render_region(source_path, version, destination):
            if render_mode == "lineart":
                identity = workspace.run("inspect", "-scope", "workflow", *with_revision(version), source_path)
                workspace.run("render", "-mode", "lineart", *scale_args, "-rev", identity["revision_id"],
                              source_path, destination, expect_json=False)
                return identity
            return workspace.run("export", "-format", "png", "-timeout", "3m", *scale_args,
                                 *with_revision(version), "-out", destination, source_path)

        rendered = render_region(target, revision, draft_path)
        draft, _ = analyze_reference.read_rgba(draft_path)
        reference_rgb = analyze_reference.comparison_rgb(source, bg, "composite")
        supporting_rgb = (analyze_reference.comparison_rgb(supporting, bg, "composite")
                          if supporting is not None else None)
        draft_rgb = analyze_reference.comparison_rgb(draft, bg, "composite")
        baseline_path = baseline_rgb = baseline_rendered = None
        if baseline_project is not None or baseline_revision is not None:
            baseline_path = out / "baseline.png"
            original = workspace.path(baseline_project) if baseline_project is not None else target
            baseline_rendered = render_region(original, baseline_revision, baseline_path)
            baseline_image, _ = analyze_reference.read_rgba(baseline_path)
            baseline_rgb = analyze_reference.comparison_rgb(baseline_image, bg, "composite")
        lineart_path = lineart_rgb = None
        if compare_paint_stages:
            lineart_path = out / "lineart.png"
            selected_rev = rendered["revision_id"]
            workspace.run("render", "-mode", "lineart", *scale_args, "-rev", selected_rev, target, lineart_path,
                          expect_json=False)
            observed = workspace.run("inspect", "-scope", "workflow", "-rev", selected_rev, target)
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
            return pick_hits(workspace.engine, target, snapshot_identity(rendered), points, batch_limit,
                             mode=render_mode, scale=sample_scale)

        def pick_full_stack(points):
            return pick_stacks(workspace.engine, target, snapshot_identity(rendered), points, batch_limit,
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
            "draft": str(draft_path), "overlay": str(overlay), "comparison": str(comparison),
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
            sampled_box = tuple(value * sample_scale for value in canvas_box)
            paths, path_image = analyze_reference.reference_line_detail.compare_guided_paths(
                reference_rgb, lineart_rgb.crop(sampled_box), crop, canvas_box, sample_scale, guided_paths,
                supporting_reference=supporting_rgb, focus_mask=selection, lineart_only_samples=guide_samples,
            )
            if guide_samples is not None:
                points = sorted({point for samples in guide_samples.values() for point in samples})
                ink = pick_stacks(workspace.engine, target, snapshot_identity(rendered), points, batch_limit,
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

    # =========================================================================
    # 3. OpenRaster Tools (2 tools)
    # =========================================================================

    @mcp.tool()
    def workbench_inspect_ora(source: str) -> dict[str, Any]:
        """List layer IDs, groups, offsets and visibility from a standalone ORA file."""
        return workspace.run("ora-layers", workspace.path(source))

    @mcp.tool()
    def workbench_split_ora_layer(
        source: str, layer: int, name: str = "选区",
        rect: tuple[int, int, int, int] | None = None, mask: str | None = None,
        polygon: list[tuple[int, int]] | None = None,
    ) -> dict[str, Any]:
        """Move selected pixels into a new layer directly above a normal ORA layer (supply rect, mask, or polygon)."""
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

    # =========================================================================
    # 4. Pixel Art & Frame Animation (7 tools)
    # =========================================================================

    def init_pixel_grid(grid: dict[str, Any], cell_size: int) -> dict[str, Any]:
        plan = pixel_plan(grid, cell_size)
        out = workspace.output("pixel-art")
        path = out / "plan.json"
        write_json(path, plan)
        project = out / "project"
        result = workspace.run("init", "-plan", path, project)
        return {"project": str(project), "plan": str(path), "canvas_px": plan["canvas"], **result}

    @mcp.tool()
    def workbench_import_pixel(
        source: str,
        kind: Literal["auto", "grid", "png", "ora", "frame", "reference"] = "auto",
        cell_size: int = 1,
        source_cell_size: int = 1,
        frame: int | None = None,
        x_edges: list[int] | None = None,
        y_edges: list[int] | None = None,
        colors: int = 56,
        alpha_threshold: int = 150,
    ) -> dict[str, Any]:
        """Import a layered pixel grid JSON, PNG, ORA, Aseprite/timeline frame, or reference PNG into a pixel project."""
        path = workspace.path(source)
        resolved = kind
        if resolved == "auto":
            if x_edges is not None or y_edges is not None:
                resolved = "reference"
            elif frame is not None or path.suffix.lower() in (".ase", ".aseprite"):
                resolved = "frame"
            elif path.suffix.lower() == ".ora":
                resolved = "ora"
            elif path.suffix.lower() == ".png":
                resolved = "png"
            else:
                resolved = "grid"
        if resolved == "grid":
            with path.open("rb") as stream:
                raw = stream.read((1 << 20) + 1)
            if len(raw) > 1 << 20:
                raise ValueError("The palette grid exceeds 1 MiB")
            return init_pixel_grid(json.loads(raw.decode("utf-8-sig")), cell_size)
        if resolved == "png":
            return init_pixel_grid(pixel_png_grid(path, source_cell_size, path.stem), cell_size)
        if resolved == "ora":
            return init_pixel_grid(pixel_ora_grid(path, source_cell_size), cell_size)
        if resolved == "reference":
            if not x_edges or not y_edges:
                raise ValueError("Supply x_edges and y_edges to sample a pixel reference")
            sampled = sample_pixel_reference(path, x_edges, y_edges, path.stem,
                                             colors=colors, alpha_threshold=alpha_threshold)
            return init_pixel_grid(sampled, 1)
        if resolved != "frame":
            raise ValueError(f"Unsupported pixel import kind: {resolved!r}")
        if frame is None:
            raise ValueError("Supply a one-based frame number to import an animation frame")
        project = workspace.output("pixel-frame-project") / "project"
        result = workspace.run("pixel-frame-project", "-frame", frame, "-cell-size", cell_size, "-out", project, path)
        return {"project": str(project), "source": str(path), **result}

    @mcp.tool()
    def workbench_edit_pixel(
        project: str,
        layer_id: str,
        cells: list[dict[str, Any]],
        action: Literal["paint", "split_layer"] = "paint",
        new_layer_name: str | None = None,
        cell_size: int | None = None,
    ) -> dict[str, Any]:
        """Preview pixel edits on one layer: paint/erase cells (action='paint') or extract cells to a new layer (action='split_layer')."""
        if action not in ("paint", "split_layer"):
            raise ValueError(f"Unsupported pixel edit action: {action!r}")
        plan, identity = read_plan_snapshot(workspace.run, workspace.path(project))
        if action == "split_layer":
            if not new_layer_name:
                raise ValueError("Supply new_layer_name for split_layer")
            request, grid, extracted_id = make_pixel_layer_split(plan, identity, layer_id, new_layer_name,
                                                                 cells, cell_size)
            preview = workbench_preview_edit(project, request)
            if preview["pixel_guard"]["changed"]["changed_pixels"] != 0:
                raise ValueError("The extracted layer changed the visible sprite")
            path = Path(preview["report"]).with_name("grid.json")
            write_json(path, grid)
            return {**preview, "grid_path": str(path), "source_layer_id": layer_id,
                    "layer_id": extracted_id, "extracted_cells": len(cells)}
        request, grid, changed = make_pixel_edit(plan, identity, layer_id, cells, cell_size)
        preview = workbench_preview_edit(project, request)
        path = Path(preview["report"]).with_name("grid.json")
        write_json(path, grid)
        return {**preview, "grid_path": str(path), "changed_cells": changed, "layer_id": layer_id}

    @mcp.tool()
    def workbench_replace_pixel_frame(
        source_animation: str, frame: int, project: str, revision: str | None = None,
    ) -> dict[str, Any]:
        """Write a saved pixel project to one one-based Aseprite frame in a new animation copy."""
        source = workspace.path(source_animation)
        drawing = workspace.path(project)
        out = workspace.output("pixel-frame-copy") / "animation.aseprite"
        return workspace.run("pixel-frame-copy", "-frame", frame, "-project", drawing, *with_revision(revision),
                             "-timeout", "3m", "-out", out, source)

    @mcp.tool()
    def workbench_pixel_animation(
        action: Literal["build", "join"] = "build",
        poses: dict[str, dict[str, str]] | None = None,
        actions: list[dict[str, Any]] | None = None,
        source: str | None = None,
        name: str | None = None,
        segments: list[dict[str, Any]] | None = None,
    ) -> dict[str, Any]:
        """Build a layered pixel timeline from saved pose projects (action='build') or join actions/ranges into Aseprite (action='join')."""
        if action not in ("build", "join"):
            raise ValueError(f"Unsupported pixel animation action: {action!r}")
        if action == "join":
            if not source or not name or not segments:
                raise ValueError("Join requires source, name, and segments")
            folder = workspace.output("pixel-sequence")
            recipe = folder / "sequence.json"
            write_json(recipe, {"name": name, "segments": segments})
            return workspace.run("pixel-sequence", "-timeout", "3m", "-recipe", recipe,
                                 "-out", folder / "sequence.aseprite", workspace.path(source))
        if not poses or not actions:
            raise ValueError("Build requires poses and actions")

        def read_pose(item):
            if set(item) - {"project", "revision"} or not item.get("project"):
                raise ValueError("Each pose needs a pixel project and optionally a saved revision")
            project = workspace.path(item["project"])
            plan, identity = read_plan_snapshot(workspace.run, project, item.get("revision"))
            return plan, {"project": str(project), **identity}

        return assemble_project_timeline(workspace.output("pixel-timeline"), poses, actions, read_pose)

    @mcp.tool()
    def workbench_export_pixel(
        source: str,
        format: Literal["aseprite", "spritesheet", "mp4", "grid"] = "aseprite",
        revision: str | None = None,
        cell_size: int | None = None,
        action: str | None = None,
        frame_timings: list[PixelFrameTiming] | None = None,
        all_frames: bool = False,
        frame_range: tuple[int, int] | None = None,
    ) -> dict[str, Any]:
        """Export a pixel project or animation to Aseprite, PNG spritesheet, MP4 video, or logical palette grid JSON."""
        if format not in ("aseprite", "spritesheet", "mp4", "grid"):
            raise ValueError(f"Unsupported pixel export format: {format!r}")
        path = workspace.path(source)
        selection_count = sum((action is not None, all_frames, frame_range is not None))
        if selection_count and format != "mp4":
            raise ValueError("The action, all_frames and frame_range options apply to MP4 export")
        if selection_count > 1:
            raise ValueError("Choose one of action, all_frames or frame_range")
        if format == "grid":
            if frame_timings is not None:
                raise ValueError("Frame timing requires an animation source")
            plan, identity = read_plan_snapshot(workspace.run, path, revision)
            size, layers = read_pixel_layers(plan, cell_size)
            grid = palette_document(plan["brief"]["title"], [(layer.name, layer.cells) for layer in layers])
            out = workspace.output("pixel-grid") / "grid.json"
            write_json(out, grid)
            return {**identity, "path": str(out), "cell_size": size,
                    "grid_size": [len(layers[0].cells[0]), len(layers[0].cells)],
                    "layers": [{"id": layer.id, "name": layer.name, "locked": layer.locked} for layer in layers]}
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
        """Compare two one-based source frames in an Aseprite file or pixel timeline."""
        path = workspace.path(source)
        out = workspace.output("pixel-frame-diff") / "difference.png"
        return workspace.run("pixel-frame-diff", "-reference", reference_frame, "-current", current_frame,
                             "-out", out, path)

    @mcp.tool()
    def workbench_pixel_review(source: str, rule: dict[str, Any]) -> dict[str, Any]:
        """Run native pixel motion health checks (contact, contour, area, or continuity) on an Aseprite or pixel timeline."""
        path = workspace.path(source)
        out = workspace.output("pixel-review")
        rule_file = out / "rule.json"
        write_json(rule_file, rule)
        try:
            result = workspace.run("pixel-review", "-rule", rule_file, "-timeout", "3m", path)
            return {"ok": True, **result}
        except EngineError as error:
            if isinstance(error.diagnostic, dict) and isinstance(error.diagnostic.get("issues"), list):
                return {"ok": False, **error.diagnostic}
            raise

    # =========================================================================
    # 5. Painting Replay & Soundtrack (4 tools)
    # =========================================================================

    @mcp.tool()
    def workbench_replay_timeline(
        project: str,
        mode: Literal["composed", "revision", "history"] = "composed",
        raw_history: bool = False,
        revision: str | None = None,
        from_revision: str | None = None,
        to_revision: str | None = None,
        duration: str | None = None,
        hold_final: str | None = None,
        overlap: float | None = None,
        guides: bool = True,
        layers: list[str] | None = None,
        include_cues: bool = False,
        phase_durations: dict[str, str] | None = None,
        phase_merges: list[str] | None = None,
        auto_compress: bool = False,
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
        """Generate a painting replay timeline JSON (composed/revision/history) or inspect raw history (raw_history=True).

        Supports live brush cursor, variant swap replay, 2.5D exploded-layer outro, manual phase
        durations/merges, auto-compress of subtle steps, and stage cue sheets.
        """
        project_path = workspace.path(project)
        if raw_history:
            out = workspace.output("painting-history")
            out_file = out / "history.json"
            result = workspace.run("painting-timeline", "history", "-raw", "-out", out_file, project_path)
            saved = read_json(out_file)
            return {**result, **fields(saved, "project_id", "has_journal", "revisions", "history_records")}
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
        for phase_id, spec in (phase_durations or {}).items():
            flags.extend(("-phase-duration", f"{phase_id}={spec}"))
        for merge in (phase_merges or ()):
            flags.extend(("-phase-merge", merge))
        if auto_compress:
            flags.append("-auto-compress")
        flags.extend(explode_flags(explode, explode_style, explode_reassemble, explode_frames, explode_max_layers))
        flags.extend(cursor_variant_flags(cursor, cursor_style, cursor_scale, cursor_trail, include_variants))
        if include_cues:
            flags.extend(("-cues-out", out / "painting-cues.json"))
        flags.extend(("-out", timeline_path))
        result = workspace.run("painting-timeline", "generate", *flags, project_path)
        saved = read_json(timeline_path)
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
        """Render a single painting replay scrub PNG frame at normalized progress [0, 1] or timestamp (e.g. '3s')."""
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
        music: str | None = None,
        music_gain: float | None = None,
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
        """Export a painting replay MP4 video (requires FFmpeg on PATH), with optional music track and 2.5D explode."""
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
        if music is not None:
            flags.extend(("-music", workspace.path(music)))
        if music_gain is not None:
            flags.extend(("-music-gain", str(music_gain)))
        flags.extend(("-crf", crf, "-timeout", "3m", "-out", out_file))
        return workspace.run("painting-replay", *flags, project_path)

    @mcp.tool()
    def workbench_soundtrack(
        action: Literal["synth", "mux"] = "synth",
        timeline: str | None = None,
        style: Literal["ambient", "sketch"] = "ambient",
        key: str = "D",
        minor: bool = False,
        seed: int = 7,
        gain: float | None = None,
        brush: bool = True,
        brush_gain: float | None = None,
        tempo: float | None = None,
        video: str | None = None,
        audio: str | None = None,
        fade_in: str | None = None,
        fade_out: str | None = None,
    ) -> dict[str, Any]:
        """Synthesize a deterministic painting soundtrack WAV aligned to a timeline (action='synth') or mux audio into MP4 (action='mux')."""
        if action not in ("synth", "mux"):
            raise ValueError(f"Unsupported soundtrack action: {action!r}")
        if action == "mux":
            if not video or not audio:
                raise ValueError("Mux requires video and audio paths")
            out = workspace.output("soundtrack-mux") / "video-music.mp4"
            flags: list[Any] = ["-video", workspace.path(video), "-audio", workspace.path(audio), "-out", out]
            if gain is not None:
                flags.extend(("-gain", str(gain)))
            if fade_in is not None:
                flags.extend(("-fade-in", fade_in))
            if fade_out is not None:
                flags.extend(("-fade-out", fade_out))
            return workspace.run("painting-soundtrack", "mux", *flags)
        if not timeline:
            raise ValueError("Synth requires a painting timeline JSON path")
        out = workspace.output("soundtrack-synth") / "soundtrack.wav"
        flags = ["-timeline", workspace.path(timeline), "-out", out, "-style", style, "-key", key,
                 "-seed", seed, bool_flag("brush", brush)]
        if minor:
            flags.append("-minor")
        if gain is not None:
            flags.extend(("-gain", str(gain)))
        if brush_gain is not None:
            flags.extend(("-brush-gain", str(brush_gain)))
        if tempo is not None:
            flags.extend(("-tempo", str(tempo)))
        return workspace.run("painting-soundtrack", "synth", *flags)

    # =========================================================================
    # 6. Inochi2D & Desktop Pet (14 tools)
    # =========================================================================

    @mcp.tool()
    def workbench_inspect_inochi(
        artifact: str, include_nodes: bool = False, node: int | None = None,
    ) -> dict[str, Any]:
        """Inspect an INP/DZPET model's hash, parameters, Session bindings, and optional node tree/mesh details."""
        path = workspace.path(artifact)
        if node is not None:
            return workspace.run("inochi-edit", "-node", node, path)
        info = workspace.run("inochi-info", path)
        if include_nodes:
            nodes_info = workspace.run("inochi-edit", path)
            if nodes_info.get("model_sha256") != info.get("model_sha256"):
                raise ValueError("The model changed between metadata and node tree inspection")
            info["nodes"] = nodes_info.get("nodes", [])
        return info

    @mcp.tool()
    def workbench_render_inochi(
        artifact: str,
        pose: dict[str, list[float]] | None = None,
        timeline: str | None = None,
        compare: str | None = None,
        width: int = 1280,
        height: int = 1440,
        zoom: float = 1.0,
        half: bool = False,
        physics: bool = True,
        pet_demo: bool = False,
        strip_frame: int | None = None,
        crop: list[int] | None = None,
    ) -> dict[str, Any]:
        """Render transparent PNGs or a 9-frame contact strip (strip_frame) with the local Inochi2D SDK."""
        if not (1 <= width <= 4096 and 1 <= height <= 4096 and 0 < zoom <= 64):
            raise ValueError("Expected 1..4096 dimensions and zoom in (0, 64]")
        if strip_frame is not None:
            if strip_frame < 1 or timeline is None:
                raise ValueError("strip_frame requires a positive frame number and a timeline")
            if any(item is not None for item in (pose, compare)) or pet_demo:
                raise ValueError("strip_frame cannot be combined with pose, compare, or pet_demo")
            flags: list[Any] = ["-strip", strip_frame, "-width", width, "-height", height, "-zoom", zoom,
                                "-timeline", workspace.path(timeline)]
            if crop is not None:
                flags.extend(["-crop", json.dumps(crop, separators=(",", ":"))])
            if half:
                flags.append("-half")
            if not physics:
                flags.append("-no-physics")
            out = workspace.output("inochi-strip") / "strip.png"
            return workspace.run("inochi-render", *flags, "-out", out, workspace.path(artifact))
        if crop is not None:
            raise ValueError("crop applies only when strip_frame is set")
        if pose is not None and timeline is not None:
            raise ValueError("Choose pose or timeline")
        if pose is not None and any(len(pair) != 2 for pair in pose.values()):
            raise ValueError("Expected [x, y] per parameter")
        flags = ["-width", width, "-height", height]
        if zoom != 1.0 and not pet_demo:
            flags.extend(["-zoom", zoom])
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
    def workbench_export_inochi(
        project: str,
        target: Literal["bundle", "inp", "dzpet"] = "bundle",
        revision: str | None = None,
        proposal: str | None = None,
        rig: str | None = None,
        scale: int = 1,
        stage_zoom: int = 1,
        allow_controller_loss: bool = False,
        render: bool = False,
        pose: dict[str, list[float]] | None = None,
        timeline: str | None = None,
        width: int = 640,
        height: int = 800,
    ) -> dict[str, Any]:
        """Export a saved revision or frozen proposal as an Inochi2D stream bundle (.zip), .inp, or desktop pet (.dzpet)."""
        if target not in ("bundle", "inp", "dzpet"):
            raise ValueError(f"Unsupported Inochi export target: {target!r}")
        if revision and proposal:
            raise ValueError("Choose either a saved revision or a frozen proposal")
        if render and target == "bundle":
            raise ValueError("render applies only to target='inp' or target='dzpet'")
        path = workspace.path(project)
        flags: list[Any] = []
        if proposal is not None:
            flags.extend(("-proposal", workspace.path(proposal)))
            if target == "inp":
                allow_controller_loss = True
        else:
            flags.extend(with_revision(revision))
        if rig:
            flags.extend(("-inochi-rig", workspace.path(rig)))
        if allow_controller_loss and target != "dzpet":
            flags.append("-allow-controller-loss")
        fmt = {"bundle": "zip", "inp": "inp", "dzpet": "dzpet"}[target]
        out = workspace.output("desktop-pet" if target == "dzpet" else "inochi")
        filename = {"bundle": "model.zip", "inp": "model.inp", "dzpet": "character.dzpet"}[target]
        extra = () if target == "dzpet" else ("-inochi-stage-zoom", stage_zoom)
        result = workspace.run("export", "-format", fmt, "-timeout", "3m", "-scale", scale,
                               *extra, *flags, "-out", out / filename, path)
        report = out / "export.json"
        write_json(report, result)
        preview = None
        if render and target != "bundle":
            preview = workbench_render_inochi(result["path"], pose=pose, timeline=timeline, width=width, height=height)
        response = {
            "report": str(report),
            **fields(result, "path", "profile", "project_id", "base", "candidate_digest",
                     "revision", "revision_id", "blob_sha256"),
        }
        if "inochi" in result:
            response.update(fields(result["inochi"], "canvas_px", "raster_scale", "stage_zoom",
                                   "parameter_count", "tracking_binding_count"))
        if preview is not None:
            response["render"] = preview
        return response

    @mcp.tool()
    def workbench_import_pet(artifact: str, roles: dict[str, str] | None = None) -> dict[str, Any]:
        """Check a trusted INP or Creator INX at seven poses and wrap it unchanged in a .dzpet desktop package."""
        out = workspace.output("pet-import")
        flags = []
        if roles is not None:
            write_json(out / "roles.json", roles)
            flags = ["-roles", out / "roles.json"]
        result = workspace.run("pet-import", *flags, "-out", out / "model.dzpet", workspace.path(artifact))
        write_json(out / "report.json", result)
        return {**result, "report": str(out / "report.json")}

    @mcp.tool()
    def workbench_edit_inochi(artifact: str, model_sha256: str, changes: list[dict[str, Any]]) -> dict[str, Any]:
        """Create a separate edited INP candidate (opacity/zsort/physics/anchor/vertex/deform/masks/grid) and run rig-audit."""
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
        """Replace one dedicated INP Part texture from a same-sized PNG or registered SVG group."""
        flags: list[Any] = ["-base", model_sha256, "-node", node, "-source", workspace.path(source)]
        if group:
            flags.extend(["-group", group])
        if canvas_width:
            flags.extend(["-canvas-width", canvas_width])
        if crop:
            flags.extend(["-crop", json.dumps(crop)])
        out = workspace.output("inochi-sync") / "model.inp"
        return workspace.run("inochi-sync", *flags, "-out", out, workspace.path(artifact))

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
    def workbench_edit_pet_rig(
        project: str,
        action: Literal["mesh", "attachment", "shape", "accessory", "repair"],
        part_id: str | None = None,
        source_part: str | None = None,
        target_part: str | None = None,
        parts: dict[str, str] | None = None,
        parameter: str | None = None,
        point: list[float] | None = None,
        anchor: Any = None,
        triangles: list[int] | None = None,
        free_vertices: list[int] | None = None,
        contour: list[list[float]] | None = None,
        vertices: list[int] | None = None,
        center: list[float] | None = None,
        radius: float = 1.0,
        strength: float = 1.0,
        travel: float = 5.0,
        mirror: bool = False,
        minimum_ratio: float = 0.08,
        pose: dict[str, list[float]] | None = None,
    ) -> dict[str, Any]:
        """Preview a reversible desktop-pet rig edit: mesh, attachment, shape transfer, accessory swing, or fold repair."""
        if action not in ("mesh", "attachment", "shape", "accessory", "repair"):
            raise ValueError(f"Unsupported pet rig action: {action!r}")
        state = workbench_inspect(project)
        enabled = {p["id"] for p in state["motion_parts"] if p["export_enabled"]}
        if not state.get("inochi_rig"):
            raise ValueError("Save a project rig first")
        if action == "mesh":
            if not part_id or part_id not in enabled:
                raise ValueError("Select an enabled motion part")
            source = contour_mesh(state["inochi_rig"], part_id, contour) if contour is not None else state["inochi_rig"]
            rig = edit_mesh(source, part_id, triangles or [], mirror, free_vertices or [], travel)
            return preview_pet_rig(project, state, rig, pose)
        if action == "attachment":
            if not source_part or not target_part or {source_part, target_part} - enabled or point is None:
                raise ValueError("Select two enabled parts and an attachment point")
            rig = attach_part(state["inochi_rig"], source_part, target_part, point, travel)
            return preview_pet_rig(project, state, rig, pose)
        if action == "shape":
            if not parameter or not source_part or not target_part or {source_part, target_part} - enabled:
                raise ValueError("Select parameter and two enabled motion parts")
            if anchor is not None and not isinstance(anchor, dict):
                raise ValueError("anchor for shape transfer must map vertex indices to weights")
            weights = None if anchor is None else {int(k): w for k, w in anchor.items()}
            rig = transfer_shape(state["inochi_rig"], parameter, source_part, target_part,
                                 mirror=mirror, anchor=weights, vertices=vertices, center=center,
                                 radius=radius, strength=strength)
            if pose is None:
                param = next(p for p in rig["parameters"] if p["id"] == parameter)
                pose = {param["name"]: [param.get("keys", [-1, 0, 1])[-1], param.get("keys_y", [0])[-1]]}
            return preview_pet_rig(project, state, rig, pose)
        if action == "accessory":
            if not parts or set(parts.values()) - enabled or not isinstance(anchor, list):
                raise ValueError("Provide enabled support/ornament parts and normalized anchor [x, y]")
            rig, assignment = accessory_template(state["inochi_rig"], parts, anchor, strength=strength, mirror=mirror)
            proposal = preview_pet_rig(project, state, rig, {assignment["parameter"]: [1, 0]})
            motion = workbench_render_inochi(proposal["preview"]["path"], pet_demo=True, width=360, height=400)
            return {**proposal, "assignment": assignment, "motion": motion}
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
        original = workbench_export_inochi(project, target="dzpet", revision=rev)
        write_json(out / "findings.json", {"fps": 30, "frames": frames})
        pair = workbench_render_inochi(original["path"], timeline=str(out / "findings.json"),
                                       compare=proposal["preview"]["path"], width=480, height=540, physics=False)
        return {**proposal, **result, "after": str(out / "after.json"),
                "risks_after": after["at_risk_intervals"], "comparison": pair,
                "timeline": str(out / "findings.json")}

    @mcp.tool()
    def workbench_prepare_live_cloth(
        project: str, source_bundle: str, rig: str, pieces: list[dict[str, Any]],
    ) -> dict[str, Any]:
        """Prepare a live cloth Inochi rig for one or more enabled motion parts."""
        if not pieces:
            raise ValueError("Specify at least one cloth piece")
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
        allowed = defaults.keys() | {"part_id", *optional_fields}
        scale, stage_zoom = details.get("raster_scale", 1), details.get("stage_zoom", 1)
        recipes = {}
        for settings in pieces:
            if not isinstance(settings, dict) or settings.keys() - allowed:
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
        export = workbench_export_inochi(str(project_path), target="bundle", rig=str(rig_path),
                                         revision=base["revision_id"], scale=scale, stage_zoom=stage_zoom)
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
    def workbench_audit_inochi_rig(artifact: str, timeline: str | None = None, sdk: bool = False) -> dict[str, Any]:
        """Audit an INP/INX/DZPET rig for mesh folds, collapse, and travel; set sdk=True with timeline for SDK physics audit."""
        flags = ["-timeline", workspace.path(timeline)] if timeline else []
        if sdk:
            if not timeline:
                raise ValueError("Provide a timeline for the SDK audit")
            flags.append("-sdk")
        return workspace.run("rig-audit", *flags, workspace.path(artifact))

    @mcp.tool()
    def workbench_transition_audit(
        artifact: str | None = None,
        timeline: str | None = None,
        frames_dir: str | None = None,
        width: int = 1024,
        height: int = 1536,
        zoom: float = 1.0,
        crop: tuple[int, int, int, int] | None = None,
    ) -> dict[str, Any]:
        """Audit gesture/variant transition smoothness (pop_ratio, peak_edge_inflation, min_alpha_ratio, and 8-frame strip)."""
        out = workspace.output("transition-audit")
        flags: list[Any] = ["-out", out]
        if crop is not None:
            flags.extend(("-crop", ",".join(map(str, crop))))
        if frames_dir is not None:
            if artifact is not None or timeline is not None:
                raise ValueError("Supply either frames_dir, or artifact with timeline, not both")
            flags.extend(("-frames", workspace.path(frames_dir)))
            return workspace.run("transition-audit", *flags)
        if not artifact or not timeline:
            raise ValueError("Supply either frames_dir, or artifact with timeline")
        flags.extend(("-timeline", workspace.path(timeline), "-width", width, "-height", height, "-zoom", zoom))
        return workspace.run("transition-audit", *flags, workspace.path(artifact))

    @mcp.tool()
    def workbench_check_inochi_capture(artifact: str, receipt: str, timeline: str | None = None) -> dict[str, Any]:
        """Check model/timeline hashes, feed samples, and dropped frame counters in a capture receipt JSON."""
        args = [workspace.path(timeline)] if timeline else []
        return workspace.run("capture-check", workspace.path(artifact), workspace.path(receipt), *args)

    @mcp.tool()
    def workbench_verify_inochi(artifact: str, source_project: str | None = None) -> dict[str, Any]:
        """Verify an INP or stream bundle with inochi2d-toolkit; pass source_project to also check textures against saved art."""
        path = workspace.path(artifact)
        try:
            from inochi2d_toolkit import inp
            from inochi2d_toolkit.mcp_server import inochi_verify
        except ModuleNotFoundError as error:
            if error.name != "inochi2d_toolkit":
                raise
            raise RuntimeError("The optional inochi2d-toolkit package is not installed") from error
        if path.suffix.lower() != ".zip":
            if source_project is not None:
                raise ValueError("source_project verification requires a stream bundle (.zip)")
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
        response = {
            **result, "path": str(path), "model_sha256": manifest["model_sha256"], "manifest_verified": True,
            "verified_tracking_bindings": tracking_count,
            **({"obs_scene_verified": True} if scene is not None else {}),
            **({"portable_setup_verified": True} if "portable_setup" in manifest else {}),
            **cloth_verification,
        }
        if source_project is not None:
            out = workspace.output("inochi-source-check")
            source_check = check_model_source(workspace.run, workspace.path(source_project), manifest, document, out)
            report = out / "source-check.json"
            write_json(report, source_check)
            response["source_check"] = {"report": str(report), **source_check}
        return response

    @mcp.tool()
    def workbench_review_motion(
        neutral: str, poses: dict[str, str], regions: dict[str, tuple[int, int, int, int]],
        attachments: dict[str, dict[str, Any]] | None = None, margin_px: int = 16, alpha_floor: int = 240,
    ) -> dict[str, Any]:
        """Review transparent runtime captures for silhouette-interior seams and detached moving details."""
        baseline = workspace.path(neutral)
        files = {name: str(workspace.path(path)) for name, path in poses.items()}
        out = workspace.output("motion-review")
        config = out / "captures.json"
        write_json(config, {"poses": files, "regions": regions, "attachments": attachments,
                            "margin_px": margin_px, "alpha_floor": alpha_floor})
        run_image_worker("motion_review.py", MOTION_REVIEW_WORKER, (baseline, config, out), "Motion review")
        return read_json(out / "motion-review.json")

    @mcp.tool()
    def workbench_sweep_inochi(
        artifact: str, parameters: list[str], regions: dict[str, tuple[int, int, int, int]],
        attachments: dict[str, dict[str, Any]] | None = None,
        width: int = 720, height: int = 780, half: bool = True,
        combinations: list[dict[str, list[float]]] | None = None,
    ) -> dict[str, Any]:
        """Sweep 1..6 parameters from neutral to extremes and 2D cell centers, then run seam/attachment motion review."""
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
                if (len(axes[0]) - 1) * (len(axes[1]) - 1) > 128:
                    raise ValueError("More than 128 cells, use an explicit timeline")
                for i, (x, xx) in enumerate(zip(axes[0], axes[0][1:])):
                    for j, (y, yy) in enumerate(zip(axes[1], axes[1][1:])):
                        point = [p["min"][k] + v * (p["max"][k] - p["min"][k])
                                 for k, v in enumerate(((x + xx) / 2, (y + yy) / 2))]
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
        poses = {f"pose-{i:03}": str(directory / f"{i:06}.png") for i in range(2, len(frames) + 1)}
        track = dict(zip(poses, labels))
        write_json(root / "poses.json", track)
        review = workbench_review_motion(render["first_frame"], poses, regions, attachments)
        write_json(root / "review.json", review)
        return {"render": render, "poses": str(root / "poses.json"), "review": str(root / "review.json"),
                "evidence": review.get("evidence"), "timeline": str(timeline), "samples": len(frames),
                "coverage": {"cell_centers": sum("cell" in x for x in labels),
                             "combinations": len(combinations or []), "exhaustive": False}}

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
