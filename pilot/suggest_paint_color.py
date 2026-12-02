"""Fit and preview a guarded RGB adjustment for one saved drawing mark."""

import argparse
from collections import Counter
import hashlib
import json
import math
import statistics
import uuid
from pathlib import Path

from PIL import ImageChops, ImageColor

if __package__:
    from . import analyze_reference, reference_project
else:
    import analyze_reference
    import reference_project


MAX_SAMPLE_POINTS = 128
MIN_GROUP_SIZE = 8
MIN_COVERAGE = 64000
MIN_REFERENCE_ALPHA = 128


def rectangle(value):
    try:
        x, y, width, height = (int(item) for item in value.split(","))
        if x < 0 or y < 0 or width < 1 or height < 1:
            raise ValueError
    except ValueError as err:
        raise argparse.ArgumentTypeError("expected X,Y,WIDTH,HEIGHT in document pixels") from err
    return x, y, width, height


def sampling_grid(rect):
    x, y, width, height = rect
    step = max(1, math.ceil(math.sqrt(width * height / MAX_SAMPLE_POINTS)))
    while math.ceil(width / step) * math.ceil(height / step) > MAX_SAMPLE_POINTS:
        step += 1
    xs = range(x + min(step // 2, width - 1), x + width, step)
    ys = range(y + min(step // 2, height - 1), y + height, step)
    return [((px, py), (row + col) % 2) for row, py in enumerate(ys) for col, px in enumerate(xs)]


def contains(outer, inner):
    x, y, w, h = outer
    a, b, c, d = inner
    return x <= a and y <= b and a + c <= x + w and b + d <= y + h


def held_out_error(points, reference, baseline, candidate):
    before = after = 0
    for point in points:
        expected = reference.getpixel(point)
        actual, revised = baseline.getpixel(point), candidate.getpixel(point)
        before += sum(abs(a - b) for a, b in zip(actual, expected))
        after += sum(abs(a - b) for a, b in zip(revised, expected))
    return analyze_reference.metric_change(before / (3 * len(points)), after / (3 * len(points)), 3)


def write_json(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def diagnostic_probe(path, name, identity, reference, canvas_size):
    data = path.read_bytes()
    report = json.loads(data)
    try:
        source = report["project_linking"]["sources"]["draft"]
        settings = report["settings"]
        alpha_mode, background = settings["alpha_mode"], settings["background_rgb"]
        probes = report["color_probes"]["probes"]
        reference_sha = report["reference"]["sha256"]
        report_size = report["canvas_size"]
    except (KeyError, TypeError) as err:
        raise ValueError("expected a reference diagnostics report linked to a saved draft project") from err
    if (report.get("format") != "dezirobroso-reference-diagnostics-v1" or not isinstance(source, dict)
            or source.get("verified_matching_rgba_pixels") is not True or not isinstance(probes, dict)):
        raise ValueError("expected a reference diagnostics report linked to a saved draft project")
    if any(source.get(key) != value for key, value in identity.items()):
        raise ValueError("the diagnostics draft does not identify the current project revision")
    if reference_sha != reference["sha256"] or report_size != list(canvas_size):
        raise ValueError("the diagnostics report belongs to a different reference image or canvas")
    if alpha_mode not in ("composite", "stored-rgb") or (alpha_mode == "composite" and (
            not isinstance(background, list) or len(background) != 3 or
            any(type(value) is not int or not 0 <= value <= 255 for value in background))):
        raise ValueError("the diagnostics report has invalid RGB comparison settings")
    probe = probes.get(name)
    if not isinstance(probe, dict) or not {"box_xyxy", "swatch_rgb", "max_channel_delta", "draft"} <= probe.keys():
        raise ValueError(f"no complete color probe {name!r} in the diagnostics report")
    analyze_reference.validate_swatch(name, probe, *canvas_size)
    if not isinstance(probe["draft"], dict):
        raise ValueError(f"color probe {name!r} has invalid draft measurements")
    return probe, alpha_mode, background, {
        "path": str(path), "sha256": hashlib.sha256(data).hexdigest(), "color_probe": name,
    }


def measure_swatch(probe, reference_mask, image):
    box = probe["box_xyxy"]
    image_mask = analyze_reference.swatch_mask(image.crop(box), probe["swatch_rgb"], probe["max_channel_delta"])
    return analyze_reference.summarize_swatch_masks(reference_mask, image_mask, box)


def swatch_improves(before, after):
    def union(stats):
        return stats["reference_match_pixels"] + stats["extra_match_pixels"]

    previous, current = before["shared_match_pixels"], after["shared_match_pixels"]
    return current > previous and current * union(before) > previous * union(after)


def identify_missing_mark(grid, hits, missing, offset):
    objects, counts = {}, Counter()
    left, top = offset
    for point, _ in grid:
        hit = hits[point]
        if hit and hit["alpha_q16"] >= MIN_COVERAGE and missing.getpixel((point[0] - left, point[1] - top)):
            obj = hit["object"]
            objects[obj["id"]] = obj
            counts[obj["id"]] += 1
    candidates = [{"id": key, "missing_sample_hits": counts[key],
                   "can_recolor": objects[key].get("kind") == "mark"
                   and "set_material_rgb" in objects[key].get("edit_operations", [])
                   and objects[key].get("required_write_ids") == [key]}
                  for key in sorted(counts, key=lambda key: (-counts[key], key))]
    if not candidates:
        return "no_attributed_mark", candidates
    if len(candidates) > 1:
        return "ambiguous_mark", candidates
    if not candidates[0]["can_recolor"]:
        return "mark_cannot_be_recolored", candidates
    return None, candidates


def find_mark(workflow, mark_id):
    for stage in workflow["stages"]:
        for mark in stage.get("marks", []):
            if mark["id"] == mark_id:
                return stage["id"], mark
    raise ValueError(f"no drawing mark {mark_id!r} in this project revision")


def suggest(args):
    engine = args.engine
    workflow = reference_project.run_engine(engine, "inspect", "-scope", "workflow", args.project)
    identity = reference_project.snapshot_identity(workflow)
    width, height = workflow["canvas"]
    canvas = (0, 0, width, height)
    source, source_info = analyze_reference.read_rgba(args.reference)
    if source.size != (width, height):
        raise ValueError("the oriented reference must have the same pixel dimensions as the project")
    probe = None
    mark_id, sample_rect = args.mark, args.sample_rect
    if args.diagnostics:
        probe, alpha_mode, background, provenance = diagnostic_probe(
            args.diagnostics, args.probe, identity, source_info, source.size)
        left, top, right, bottom = probe["box_xyxy"]
        sample_rect = (left, top, right - left, bottom - top)
    else:
        alpha_mode = args.alpha_mode or "composite"
        background = ImageColor.getcolor(args.background or "#a18b92", "RGB")
        stage, paint = find_mark(workflow, mark_id)
    allowed = args.allow_rect or sample_rect
    if not contains(canvas, allowed) or not contains(allowed, sample_rect):
        raise ValueError("the sample rectangle must fit within the allowed rectangle on the project canvas")

    args.out.mkdir(parents=True)
    baseline_path = args.out / "baseline.png"
    exported = reference_project.run_engine(engine, "export", "-format", "png", "-rev", identity["revision_id"],
                                            "-timeout", "3m", "-out", baseline_path, args.project, timeout=190)
    if reference_project.snapshot_identity(exported) != identity:
        raise ValueError("the project snapshot changed before the baseline export")
    original, original_info = analyze_reference.read_rgba(baseline_path)
    target = analyze_reference.comparison_rgb(source, background, alpha_mode)
    original_rgb = analyze_reference.comparison_rgb(original, background, alpha_mode)
    report = {
        "format": "dezirobroso-paint-color-suggestion-v1", "status": "insufficient_samples",
        "reference": source_info, "baseline": {**original_info, **identity},
        "sample_rect_xywh": sample_rect, "allowed_rect_xywh": allowed,
    }
    if probe is not None:
        box = probe["box_xyxy"]
        ref_mask = analyze_reference.swatch_mask(target.crop(box), probe["swatch_rgb"], probe["max_channel_delta"])
        before, missing, _ = measure_swatch(probe, ref_mask, original_rgb)
        if any(probe["draft"].get(key) != value for key, value in before.items()):
            raise ValueError("the color probe measurements do not match the current reference and draft")
        report["diagnostics"] = provenance
        report["swatch"] = {"box_xyxy": box, "swatch_rgb": probe["swatch_rgb"],
                            "max_channel_delta": probe["max_channel_delta"], "baseline": before}
        if not before["missing_match_pixels"]:
            report["status"] = "no_missing_swatch" if before["reference_match_pixels"] else "no_reference_swatch"
            return report
        x1, y1, x2, y2 = ref_mask.getbbox()
        sample_rect = (left + x1, top + y1, x2 - x1, y2 - y1)
        report["sample_rect_xywh"] = sample_rect
        grid = [(pt, fold) for pt, fold in sampling_grid(sample_rect)
                if ref_mask.getpixel((pt[0] - left, pt[1] - top))
                and source.getpixel(pt)[3] >= MIN_REFERENCE_ALPHA]
    else:
        grid = sampling_grid(sample_rect)
    hits = reference_project.pick_hits(engine, args.project, identity, [pt for pt, _ in grid], MAX_SAMPLE_POINTS)
    if probe is not None:
        status, candidates = identify_missing_mark(grid, hits, missing, (left, top))
        report["mark_candidates"] = candidates
        if status:
            report["status"] = status
            return report
        mark_id = candidates[0]["id"]
        stage, paint = find_mark(workflow, mark_id)

    training, held_out = [], []
    for pt, fold in grid:
        hit = hits[pt]
        if (hit and hit["object"]["id"] == mark_id and hit["alpha_q16"] >= MIN_COVERAGE
                and source.getpixel(pt)[3] >= MIN_REFERENCE_ALPHA):
            (training if fold == 0 else held_out).append(pt)
    eligible_samples = {
        split: [{"xy": point, "reference_rgb": target.getpixel(point), "baseline_rgb": original_rgb.getpixel(point)}
                for point in points]
        for split, points in (("fit", training), ("held_out", held_out))
    }
    report.update({
        "mark": {"id": mark_id, "stage": stage, "color": paint["color"]},
        "settings": {"alpha_mode": alpha_mode, "background_rgb": background if alpha_mode == "composite" else None,
                     "sampling": "bounded checkerboard grid", "sample_count": len(grid),
                     "minimum_coverage_q16": MIN_COVERAGE, "minimum_reference_alpha": MIN_REFERENCE_ALPHA,
                     "minimum_samples_per_split": MIN_GROUP_SIZE},
        "samples": eligible_samples,
    })
    if min(len(training), len(held_out)) < MIN_GROUP_SIZE:
        return report

    rgb = [statistics.median_low(target.getpixel(pt)[channel] for pt in training) for channel in range(3)]
    color = "#" + "".join(f"{channel:02x}" for channel in rgb)
    report["fitted_color"] = color
    if color == paint["color"].lower():
        report["status"] = "color_already_matches"
        return report

    request = {
        "protocol_version": "0.1", "request_id": "paint-color-" + uuid.uuid4().hex,
        "project_id": identity["project_id"], "base_revision": identity["revision"]["number"],
        "allowed_write_ids": [mark_id],
        "ops": [{"op": "set_material_rgb", "part_id": mark_id, "slot": stage, "rgb": rgb}],
        "pixel_guard": {"base_revision_sha256": identity["revision"]["blob_sha256"],
                        "render_profile": identity["render_profile"], "allowed_rect_xywh": allowed},
    }
    request_path, preview_dir = args.out / "request.json", args.out / "candidate"
    write_json(request_path, request)
    report["request_path"] = str(request_path)
    try:
        result = reference_project.run_engine(engine, "preview", "-timeout", "3m", "-request", request_path,
                                              "-out", preview_dir, args.project, timeout=190)
    except reference_project.EngineError as err:
        if err.diagnostic.get("code") != "E_PIXEL_SCOPE":
            raise
        report.update(status="outside_allowed_area", diagnostic=err.diagnostic)
        return report
    guard = result["pixel_guard"]
    if result["base"] != identity["revision"] or result["actual_write_ids"] != [mark_id] or guard["outside"]["changed_pixels"]:
        raise ValueError("the preview does not match the constrained color request")
    candidate, _ = analyze_reference.read_rgba(preview_dir / "preview.png")
    evidence, footprint = analyze_reference.verify_preview(preview_dir / "observation.json", original, candidate)
    if evidence["base"] != identity["revision"] or evidence["candidate_digest"] != result["candidate_digest"]:
        raise ValueError("the preview observation does not identify the candidate")
    candidate_rgb = analyze_reference.comparison_rgb(candidate, background, alpha_mode)
    measured = analyze_reference.measure_preview_footprint(footprint, target, original_rgb, candidate_rgb)
    held = held_out_error(held_out, target, original_rgb, candidate_rgb)
    whole_delta = measured["mean_rgb_absolute_error"]["delta"]
    report.update(
        status="improved" if held["delta"] < 0 and whole_delta is not None and whole_delta < 0 else "no_measured_improvement",
        held_out_rgb_absolute_error=held, footprint=measured, preview=evidence, pixel_guard=guard,
    )
    if probe is not None:
        after, remaining, extra = measure_swatch(probe, ref_mask, candidate_rgb)
        report["swatch"]["candidate"] = after
        if report["status"] == "improved" and not swatch_improves(before, after):
            report["status"] = "no_swatch_improvement"
        analyze_reference.write_color_probe_previews(
            {args.probe: args.out / "swatch-comparison.png"}, {args.probe: report["swatch"]},
            {args.probe: (remaining, extra)}, target, original_rgb, candidate_rgb,
        )
    return report


def argument_parser():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", type=Path)
    parser.add_argument("project", type=Path)
    parser.add_argument("--mark", help="a stable drawing mark ID from observe or pick")
    parser.add_argument("--sample-rect", type=rectangle, help="X,Y,WIDTH,HEIGHT used for fitting")
    parser.add_argument("--diagnostics", type=Path, help="a reference diagnostics report linked to the current draft")
    parser.add_argument("--probe", help="color probe to attribute and fit from the diagnostics report")
    parser.add_argument("--allow-rect", type=rectangle, help="guard rectangle, defaults to the probe box or sample rectangle")
    parser.add_argument("--out", required=True, type=Path, help="new directory for the report and preview")
    parser.add_argument("--engine", default="dezirobroso")
    parser.add_argument("--alpha-mode", choices=("composite", "stored-rgb"), help="manual mode defaults to composite")
    parser.add_argument("--background", help="manual mode composite background, defaults to #a18b92")
    return parser


def main():
    parser = argument_parser()
    args = parser.parse_args()
    if args.diagnostics or args.probe:
        if not args.diagnostics or not args.probe or any((args.mark, args.sample_rect, args.alpha_mode, args.background)):
            parser.error("use --diagnostics with --probe and the report's comparison settings, or use --mark with --sample-rect")
    elif not args.mark or not args.sample_rect:
        parser.error("choose --diagnostics and --probe, or --mark and --sample-rect")
    try:
        report = suggest(args)
        destination = args.out / "paint-color.json"
        write_json(destination, report)
        print(json.dumps({"status": report["status"], "report": str(destination)}, ensure_ascii=False))
    except (OSError, ValueError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
