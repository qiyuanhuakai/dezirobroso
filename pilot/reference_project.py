"""Link diagnostic pixels to drawing objects in a verified project revision."""

import json
import subprocess
import tempfile
from pathlib import Path

from PIL import Image, ImageChops


HOTSPOT_LINK_LIMIT = 3
SAMPLES_PER_HOTSPOT = 3


class EngineError(ValueError):
    def __init__(self, command, output):
        super().__init__(f"project engine {command} failed: {output}")
        try:
            data = json.loads(output)
        except json.JSONDecodeError:
            data = None
        self.diagnostic = data if isinstance(data, dict) else {}


def run_engine(engine, *arguments, timeout=35, expect_json=True):
    try:
        result = subprocess.run(
            [str(engine), *(str(arg) for arg in arguments)], check=True,
            # Keep engine calls independent of the MCP server's input pipe on Windows.
            stdin=subprocess.DEVNULL, capture_output=True, encoding="utf-8", timeout=timeout,
        )
    except subprocess.TimeoutExpired as err:
        raise ValueError(f"project engine timed out during {arguments[0]}") from err
    except subprocess.CalledProcessError as err:
        output = (err.stderr or err.stdout or "").strip()
        raise EngineError(arguments[0], output or str(err.returncode)) from err
    if not expect_json:
        return None
    data = json.loads(result.stdout)
    if not isinstance(data, dict):
        raise ValueError(f"project engine {arguments[0]} did not return a JSON object")
    return data


def snapshot_identity(report):
    identity = {key: report.get(key) for key in ("project_id", "revision_id", "revision", "render_profile")}
    if not all(identity.values()):
        raise ValueError("the engine must return an identified directory project revision")
    return identity


class ProjectPicker:
    def __init__(self, engine, project, revision, diagnostic_image, label):
        if not project.is_dir():
            raise ValueError(f"{label} project must be a directory: {project}")
        with tempfile.TemporaryDirectory() as temporary:
            path = Path(temporary) / "project-render.png"
            flags = ["-rev", revision] if revision is not None else []
            export = run_engine(engine, "export", "-format", "png", "-timeout", "2m",
                                *flags, "-out", path, project, timeout=130)
            identity = snapshot_identity(export)
            with Image.open(path) as exported:
                rgba = exported.convert("RGBA")
            if rgba.size != diagnostic_image.size or rgba.tobytes() != diagnostic_image.tobytes():
                raise ValueError(f"{label} project revision {identity['revision_id']} does not reproduce the input image's RGBA pixels")
        self.source = {
            "path": str(project),
            **identity,
            "verified_matching_rgba_pixels": True,
        }
        self.identity = identity
        self.engine = engine

    def hits(self, points, batch_limit):
        return pick_hits(self.engine, self.source["path"], self.identity, points, batch_limit)


class ProposalPicker:
    def __init__(self, base_picker, path, preview):
        if not path.is_file():
            raise ValueError(f"draft proposal must be a file: {path}")
        self.engine = base_picker.engine
        self.project = base_picker.source["path"]
        self.path = path
        self.identity = {key: preview[key] for key in ("base", "render_profile", "candidate_digest", "candidate_render_digest")}
        self.identity["project_id"] = base_picker.identity["project_id"]
        self.source = {"path": str(path), **self.identity, "verified_matching_rgba_pixels": False}

    def hits(self, points, batch_limit):
        def verify(result):
            if any(result.get(key) != value for key, value in self.identity.items()):
                raise ValueError("the frozen proposal or its rendered pixels do not match the preview observation")
            self.source.update({"verified_matching_rgba_pixels": True, "revision_id": result["revision_id"],
                                "actual_write_ids": result.get("actual_write_ids", [])})

        return query_pick_hits(self.engine, self.project, ("-proposal", self.path), points, batch_limit, verify)


def pick_hits(engine, project, identity, points, batch_limit, *, mode="full", scale=1):
    stacks = pick_stacks(engine, project, identity, points, batch_limit, mode=mode, scale=scale, limit=1)
    return {point: next(iter(record["hits"]), None) for point, record in stacks.items()}


def pick_stacks(engine, project, identity, points, batch_limit, *, mode="full", scale=1,
                limit=32, include_occluded=False):
    grid_flags = () if (mode, scale) == ("full", 1) else ("-mode", mode, "-scale", str(scale))

    def verify(result):
        if snapshot_identity(result) != identity:
            raise ValueError("the project snapshot changed between rendering and hotspot lookup")
        if (grid_flags or include_occluded) and (result.get("mode"), result.get("sample_scale")) != (mode, scale):
            raise ValueError("the engine did not pick from the requested render mode and sample grid")
        if include_occluded and result.get("include_occluded") is not True:
            raise ValueError("the engine did not include covered marks in the lookup")

    return query_pick_records(engine, project, ("-rev", identity["revision_id"], *grid_flags),
                              points, batch_limit, verify, limit=limit, include_occluded=include_occluded)


def query_pick_hits(engine, project, source_flags, points, batch_limit, verify):
    records = query_pick_records(engine, project, source_flags, points, batch_limit, verify)
    return {point: next(iter(record["hits"]), None) for point, record in records.items()}


def query_pick_records(engine, project, source_flags, points, batch_limit, verify, *,
                       limit=1, include_occluded=False):
    hidden_flag = ("-include-occluded",) if include_occluded else ()
    common = ("pick", *source_flags, "-limit", str(limit), *hidden_flag)

    def fetch(*flags):
        result = run_engine(engine, *common, *flags, project)
        verify(result)
        return result

    def checked_record(point, record):
        if not isinstance(record, dict) or record.get("xy") != list(point) or not isinstance(record.get("hits"), list):
            raise ValueError("the project engine did not return the requested pixel lookup")
        return record

    found = {}
    if not batch_limit:
        for x, y in points:
            found[x, y] = checked_record((x, y), fetch("-at", f"{x},{y}"))
        return found
    with tempfile.TemporaryDirectory() as temporary:
        path = Path(temporary) / "points.json"
        for start in range(0, len(points), batch_limit):
            batch = points[start:start + batch_limit]
            path.write_text(json.dumps(batch), encoding="utf-8")
            records = fetch("-points", path).get("points")
            if not isinstance(records, list) or len(records) != len(batch):
                raise ValueError("the project engine returned the wrong number of pixel lookups")
            found.update((point, checked_record(point, record)) for point, record in zip(batch, records))
    return found


def review_line_visibility(mark_samples, lineart, painting, sample_scale):
    """Follow selected line marks through the full paint stack at the supplied pixels."""
    results = {}
    for mark_id, points in mark_samples.items():
        counts = {"clear": 0, "translucent_cover": 0, "opaque_cover": 0,
                  "no_lineart_sample": 0, "unresolved": 0}
        samples = []
        for point in points:
            sample = {"sample_xy": point, "canvas_xy": [(v + .5) / sample_scale for v in point]}
            ink = lineart[point]
            paint = painting[point]
            hit = next((h for h in ink["hits"] if h["object"]["id"] == mark_id), None)
            if hit is None:
                status = "unresolved" if ink["truncated"] else "no_lineart_sample"
            else:
                sample["lineart_alpha_q16"] = hit["alpha_q16"]
                above = []
                for h in paint["hits"]:
                    if h["object"]["id"] == mark_id:
                        break
                    above.append(h)
                else:
                    h = None
                if h is None:
                    status = "unresolved"
                else:
                    blockers = [{"mark": a["object"]["id"], "layer": a["object"]["layer_id"],
                                 "stage": a["object"].get("stage"), "alpha_q16": a["alpha_q16"]}
                                for a in above]
                    if h["covered_by_opaque"]:
                        status = "opaque_cover"
                    elif blockers:
                        status = "translucent_cover"
                    else:
                        status = "clear"
                    sample["blocking_marks_front_to_back"] = blockers
                    sample["full_alpha_q16"] = h["alpha_q16"]
            sample["status"] = status
            counts[status] += 1
            samples.append(sample)
        results[mark_id] = {"sample_count": len(points), **counts, "samples": samples}
    return results


def review_guided_line_visibility(guide_samples, lineart, painting, sample_scale):
    """Identify the frontmost drawn line at each sampled dark ridge pixel."""
    result = {}
    for name, points in guide_samples.items():
        by_mark = {}
        unassigned = []
        for point in points:
            hits = lineart[point]["hits"]
            if not hits or hits[0]["object"].get("stage") != "lineart":
                unassigned.append(point)
                continue
            mark = hits[0]["object"]["id"]
            by_mark.setdefault(mark, []).append(point)
        result[name] = {"sample_count": len(points), "unassigned_sample_xy": unassigned,
                        "marks": review_line_visibility(by_mark, lineart, painting, sample_scale)}
    return result


def sample_error_pixels(mask, box, origin=(0, 0), *, limit=SAMPLES_PER_HOTSPOT):
    left, top, _, _ = box
    crop = mask.crop(tuple(value - origin[i % 2] for i, value in enumerate(box)))
    total = crop.histogram()[255]
    count = min(total, limit)
    if count == 0:
        return []
    # Take the midpoint from each equal interval of occupied pixels in row order.
    indices = {((2 * i + 1) * total) // (2 * count) for i in range(count)}
    points = []
    seen = 0
    for offset, value in enumerate(crop.tobytes()):
        if value != 255:
            continue
        if seen in indices:
            y, x = divmod(offset, crop.width)
            points.append((left + x, top + y))
        seen += 1
    return points


class HotspotLinks:
    def __init__(self):
        self.pending = []
        self.points = {}

    def add(self, hotspots, error_kind, mask, pickers, selection=None, *, origin=(0, 0)):
        if selection is not None:
            mask = ImageChops.darker(mask, selection)
        for hotspot in hotspots[:HOTSPOT_LINK_LIMIT]:
            points = sample_error_pixels(mask, hotspot["box_xyxy"], origin)
            for picker in pickers.values():
                if points:
                    self.points.setdefault(picker, set()).update(points)
            self.pending.append((hotspot, error_kind, points, pickers))

    def resolve(self, engine):
        found = {}
        if self.points:
            limit = run_engine(engine, "capabilities").get("pixel_pick_max_points", 0)
            if type(limit) is not int or limit < 0:
                raise ValueError("project engine returned an invalid pick batch limit")
            found = {picker: picker.hits(sorted(points), limit) for picker, points in self.points.items()}
        for hotspot, kind, points, pickers in self.pending:
            hotspot.setdefault("project_samples", {})[kind] = [
                {"xy": list(point), **{name: found[picker][point] for name, picker in pickers.items()}}
                for point in points
            ]
