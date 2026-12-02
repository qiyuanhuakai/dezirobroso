"""Locate contour and appearance discrepancies in an aligned reference and drawing."""

import argparse
import hashlib
import io
import json
import re
from pathlib import Path

from PIL import Image, ImageChops, ImageColor, ImageDraw, ImageFilter, ImageOps, ImageStat

if __package__:
    from . import reference_line_detail, reference_project, reference_style
else:
    import reference_line_detail
    import reference_project
    import reference_style


CHANGE_OVERLAYS = {
    "contours": "contour-changes.png",
    "interior_appearance": "appearance-changes.png",
}
CHANGE_COLORS = {"resolved": "#31dbca", "introduced": "#ff537b"}
EDIT_ERROR_OVERLAY = "edit-error-changes.png"
LINE_DETAIL_OVERLAY = "line-detail.png"
EDIT_ERROR_COLORS = {"lower_error": CHANGE_COLORS["resolved"], "higher_error": CHANGE_COLORS["introduced"]}
EDIT_SCOPE_PREVIEWS = {"inside_focus": "edit-inside-focus.png", "outside_focus": "edit-outside-focus.png"}
LOWER_ERROR, HIGHER_ERROR = 1, 2


def read_rgba(path):
    data = path.read_bytes()
    with Image.open(io.BytesIO(data)) as source:
        rgba = ImageOps.exif_transpose(source).convert("RGBA")
    return rgba, {"path": str(path), "sha256": hashlib.sha256(data).hexdigest()}


def comparison_rgb(rgba, background, alpha_mode):
    if alpha_mode == "stored-rgb":
        return rgba.convert("RGB")
    canvas = Image.new("RGBA", rgba.size, (*background, 255))
    canvas.alpha_composite(rgba)
    return canvas.convert("RGB")


def read_regions(path, width, height):
    if path is None:
        return {}
    regions = json.loads(path.read_text(encoding="utf-8"))
    if not isinstance(regions, dict):
        raise ValueError("regions must be a JSON object mapping names to [left, top, right, bottom]")
    for name, box in regions.items():
        validate_box(box, f"region {name!r}", width, height)
        if not name.strip():
            raise ValueError("region name cannot be blank")
    return regions


def validate_box(box, label, width, height):
    if not isinstance(box, list) or len(box) != 4 or any(type(x) is not int for x in box):
        raise ValueError(f"invalid rectangle for {label}")
    left, top, right, bottom = box
    if not (0 <= left < right <= width and 0 <= top < bottom <= height):
        raise ValueError(f"{label} must fit inside {width} × {height}")


def read_color_probes(path, width, height):
    data = path.read_bytes()
    probes = json.loads(data)
    if not isinstance(probes, dict) or not probes:
        raise ValueError("color probes must be a nonempty JSON object mapping names to probe settings")
    for name, probe in probes.items():
        if not name.strip() or not isinstance(probe, dict) or probe.keys() != {"box_xyxy", "swatch_rgb", "max_channel_delta"}:
            raise ValueError(f"color probe {name!r} needs a name, box_xyxy, swatch_rgb and max_channel_delta")
        validate_swatch(name, probe, width, height)
    return probes, {"path": str(path), "sha256": hashlib.sha256(data).hexdigest()}


def validate_swatch(name, probe, width, height):
    validate_box(probe["box_xyxy"], f"color probe {name!r}", width, height)
    swatch, delta = probe["swatch_rgb"], probe["max_channel_delta"]
    if not isinstance(swatch, list) or len(swatch) != 3 or any(type(v) is not int or not 0 <= v <= 255 for v in swatch):
        raise ValueError(f"color probe {name!r} needs three RGB values between 0 and 255")
    if type(delta) is not int or not 0 <= delta <= 255:
        raise ValueError(f"color probe {name!r} needs a max_channel_delta between 0 and 255")


def threshold_mask(image, threshold):
    return image.point([255 if value >= threshold else 0 for value in range(256)])


def edge_mask(image, threshold):
    luminance = image.convert("L")
    contrast = ImageChops.subtract(luminance.filter(ImageFilter.MaxFilter(3)), luminance.filter(ImageFilter.MinFilter(3)))
    return threshold_mask(contrast, threshold)


def pixel_count(mask):
    return mask.histogram()[255]


def read_focus_mask(path, size):
    data = path.read_bytes()
    with Image.open(io.BytesIO(data)) as source:
        image = ImageOps.exif_transpose(source)
        if image.size != size:
            raise ValueError(f"focus mask must have the same pixel size as the images: {image.size} vs {size}")
        if "A" in image.getbands() or "transparency" in image.info:
            channel = image.convert("RGBA").getchannel("A")
            channel_name = "alpha"
        elif image.mode in ("1", "L"):
            channel = image.convert("L")
            channel_name = "grayscale"
        else:
            raise ValueError("focus mask needs a grayscale or alpha channel")
    return threshold_mask(channel, 128), {
        "path": str(path), "sha256": hashlib.sha256(data).hexdigest(),
        "channel": channel_name, "included_from": 128,
    }


def difference_maps(reference, draft, edge_threshold, radius, color_threshold):
    ref_edges = edge_mask(reference, edge_threshold)
    draft_edges = edge_mask(draft, edge_threshold)
    kernel = ImageFilter.MaxFilter(radius * 2 + 1)
    near_ref = ref_edges.filter(kernel)
    near_draft = draft_edges.filter(kernel)
    missing = ImageChops.subtract(ref_edges, near_draft)
    extra = ImageChops.subtract(draft_edges, near_ref)
    interior = ImageChops.invert(ImageChops.lighter(near_ref, near_draft))
    delta = ImageChops.difference(reference, draft)
    red, green, blue = delta.split()
    max_delta = ImageChops.lighter(ImageChops.lighter(red, green), blue)
    color_error = ImageChops.darker(threshold_mask(max_delta, color_threshold), interior)

    def measure(box, selection=None):
        selected = selection.crop(box) if selection is not None else None

        def crop_mask(mask):
            crop = mask.crop(box)
            return ImageChops.darker(crop, selected) if selected is not None else crop

        def bounds(mask):
            bbox = mask.getbbox()
            return [value + box[index % 2] for index, value in enumerate(bbox)] if bbox else None

        ref_count = pixel_count(crop_mask(ref_edges))
        draft_count = pixel_count(crop_mask(draft_edges))
        missing_box, extra_box = crop_mask(missing), crop_mask(extra)
        missing_count, extra_count = pixel_count(missing_box), pixel_count(extra_box)
        interior_box, color_box = crop_mask(interior), crop_mask(color_error)
        interior_count, color_count = pixel_count(interior_box), pixel_count(color_box)
        ref_mean = ImageStat.Stat(reference.crop(box), color_box).mean if color_count else None
        draft_mean = ImageStat.Stat(draft.crop(box), color_box).mean if color_count else None
        delta_box = delta.crop(box)
        sample_pixels = pixel_count(selected) if selected is not None else delta_box.width * delta_box.height
        return {
            "box_xyxy": list(box),
            "mean_rgb_absolute_error": (
                round(sum(ImageStat.Stat(delta_box, selected).mean) / 3, 3) if sample_pixels else None
            ),
            "contours": {
                "reference_pixels": ref_count,
                "draft_pixels": draft_count,
                "reference_unmatched_pixels": missing_count,
                "draft_unmatched_pixels": extra_count,
                "reference_unmatched_bounds_xyxy": bounds(missing_box),
                "draft_unmatched_bounds_xyxy": bounds(extra_box),
                "reference_edge_recall": round(1 - missing_count / ref_count, 4) if ref_count else None,
                "draft_edge_precision": round(1 - extra_count / draft_count, 4) if draft_count else None,
            },
            "appearance": {
                "interior_pixels": interior_count,
                "interior_mean_rgb_absolute_error": (
                    round(sum(ImageStat.Stat(delta_box, interior_box).mean) / 3, 3) if interior_count else None
                ),
                "interior_color_error_pixels": color_count,
                "interior_color_error_bounds_xyxy": bounds(color_box),
                "draft_minus_reference_rgb_on_color_errors": (
                    [round(draft - ref, 2) for draft, ref in zip(draft_mean, ref_mean)] if color_count else None
                ),
            },
        }

    return measure, {
        "reference_unmatched": missing,
        "draft_unmatched": extra,
        "interior_color_error": color_error,
        "interior": interior,
    }


def tile_boxes(box, cell_size):
    left, top, right, bottom = box
    for y in range(top, bottom, cell_size):
        for x in range(left, right, cell_size):
            yield x, y, min(x + cell_size, right), min(y + cell_size, bottom)


def contour_errors(record):
    contours = record["contours"]
    return contours["reference_unmatched_pixels"] + contours["draft_unmatched_pixels"]


def appearance_errors(record):
    return record["appearance"]["interior_color_error_pixels"]


def line_detail_errors(record):
    return record["reference_unmatched_pixels"] + record["draft_unmatched_pixels"]


def rank_hotspots(records, error_count, limit):
    ranked = sorted(records, key=error_count, reverse=True)
    return [record for record in ranked[:limit] if error_count(record)]


def overlay(draft, highlights):
    grayscale = draft.convert("L").convert("RGB")
    preview = Image.blend(Image.new("RGB", draft.size, "#202028"), grayscale, 0.55)
    for color, mask in highlights:
        preview.paste(color, (0, 0, *draft.size), mask)
    return preview


def validate_sample_scale(sample_scale):
    if type(sample_scale) is not int or not 1 <= sample_scale <= 4:
        raise ValueError("sample_scale must be an integer from 1 to 4")


def nearby_line_radius(value, sample_scale):
    if value is None:
        return None
    if type(value) is not int or not 1 <= value <= 6:
        raise ValueError("nearby_radius_canvas_px must be an integer from 1 to 6")
    radius = value * sample_scale
    if radius <= reference_line_detail.MATCH_RADIUS:
        raise ValueError("The nearby line radius must exceed the standard match radius at this sample scale")
    return radius


def diagnose_style_region(reference, draft, canvas_box, regions, *, baseline=None, sample_scale=1):
    """Compare the same material areas at the aligned reference's sampling scale."""
    validate_sample_scale(sample_scale)
    if any(extent % sample_scale for extent in draft.size):
        raise ValueError("The draft size must be divisible by sample_scale")
    validate_box(list(canvas_box), "reference canvas box", *(n // sample_scale for n in draft.size))
    left, top, right, bottom = canvas_box
    if reference.size != ((right - left) * sample_scale, (bottom - top) * sample_scale):
        raise ValueError("The aligned reference size must match its canvas box times sample_scale")
    if baseline is not None and baseline.size != draft.size:
        raise ValueError("The baseline needs the same canvas and sampling scale as the draft")
    frame = tuple(value * sample_scale for value in canvas_box)
    local = {}
    for name, box in regions.items():
        at = tuple((value - canvas_box[i % 2]) * sample_scale for i, value in enumerate(box))
        validate_box(list(at), name, *reference.size)
        local[name] = at
    result = reference_style.compare_samples(
        local, reference, draft.crop(frame), baseline.crop(frame) if baseline is not None else None,
        sample_scale=sample_scale,
    )
    result["settings"]["sample_px_per_canvas_px"] = sample_scale
    for name, measurement in result["regions"].items():
        measurement["box_xyxy"] = regions[name]
    return result


def diagnose_line_region(reference, draft, canvas_box, regions, *, focus_mask=None, sample_scale=1,
                         extra_line_picker=None, paint_stack_picker=None, centerline=False,
                         supporting_reference=None, lineart=None, nearby_radius_canvas_px=None, baseline=None):
    """Compare a registered crop while measuring and reporting in canvas coordinates."""
    if paint_stack_picker is not None and extra_line_picker is None:
        raise ValueError("Paint occlusion review needs a line-art pixel lookup")
    validate_sample_scale(sample_scale)
    nearby_radius = nearby_line_radius(nearby_radius_canvas_px, sample_scale)
    if any(extent % sample_scale for extent in draft.size):
        raise ValueError("The draft size must be divisible by sample_scale")
    if lineart is not None and lineart.size != draft.size:
        raise ValueError("Lineart and painting must share the same canvas and sampling scale")
    if baseline is not None and baseline.size != draft.size:
        raise ValueError("The baseline and draft must share the same canvas and sampling scale")
    validate_box(list(canvas_box), "reference canvas box", *(n // sample_scale for n in draft.size))
    left, top, right, bottom = canvas_box
    crop_size = ((right - left) * sample_scale, (bottom - top) * sample_scale)
    if reference.size != crop_size:
        raise ValueError("The aligned reference size must match its canvas box times sample_scale")
    if supporting_reference is not None and supporting_reference.size != crop_size:
        raise ValueError("The supporting reference must cover the same canvas box and sample scale")
    lines = reference_line_detail
    margin = lines.CENTERLINE_MARGIN if centerline else lines.MARGIN
    if centerline and min(crop_size) <= 2 * margin:
        raise ValueError(f"Centerline measurement needs more than {2 * margin} sampled pixels on each side")
    frame = tuple(value * sample_scale for value in canvas_box)
    local_draft = draft.crop(frame)
    local_regions = {}
    for name, (x1, y1, x2, y2) in regions.items():
        local = tuple(value * sample_scale for value in (x1 - left, y1 - top, x2 - left, y2 - top))
        validate_box(list(local), name, *reference.size)
        local_regions[name] = local

    radius = lines.MATCH_RADIUS
    selection = None
    if focus_mask is not None:
        if focus_mask.size != reference.size:
            raise ValueError("The focus mask size must match the aligned reference")
        selection = ImageChops.darker(focus_mask, lines.supported_area(reference.size, margin))
        if not selection.getbbox():
            raise ValueError("The focus mask selects no pixels inside the line detector's border")
    # Detect strokes with the original image context. Scope both participants before
    # matching so an excluded stroke cannot satisfy a line inside the selection.
    other_lines = (list(lines.directional_lines(supporting_reference, centerline=centerline))
                   if supporting_reference is not None else None)
    reference_lines = list(lines.directional_lines(reference, centerline=centerline))
    measure, masks = lines.compare(
        reference_lines,
        list(lines.directional_lines(local_draft, centerline=centerline)), radius, match_selection=selection,
        supporting_reference=other_lines, nearby_radius=nearby_radius,
    )
    stage_masks = None
    if lineart is not None:
        _, lineart_masks = lines.compare(
            reference_lines, list(lines.directional_lines(lineart.crop(frame), centerline=centerline)), radius,
            match_selection=selection, supporting_reference=other_lines,
        )
        stage_masks = lines.compare_paint_stages(lineart_masks, masks)
    revision_masks = None
    if baseline is not None:
        _, baseline_masks = lines.compare(
            reference_lines, list(lines.directional_lines(baseline.crop(frame), centerline=centerline)), radius,
            match_selection=selection, supporting_reference=other_lines,
        )
        changes = lines.compare_paint_stages(baseline_masks, masks)
        revision_masks = {"lost_match": changes["matched_only_in_lineart"],
                          "recovered_match": changes["matched_only_in_painting"],
                          "unmatched_in_both": changes["unmatched_in_both"]}

    def in_canvas(box):
        record = measure(box)
        x1, y1, x2, y2 = box
        record["box_xyxy"] = [x1 // sample_scale + left, y1 // sample_scale + top,
                             x2 // sample_scale + left, y2 // sample_scale + top]
        if selection is not None:
            record["selected_pixels"] = pixel_count(selection.crop(box))
        if stage_masks is not None:
            stages = {key + "_pixels": pixel_count(mask.crop(box)) for key, mask in stage_masks.items()}
            stages["matched_in_both_pixels"] = record["reference_pixels"] - sum(stages.values())
            record["paint_stages"] = stages
        if nearby_radius is not None:
            record["line_placement"] = {name + "_pixels": pixel_count(mask.crop(box))
                                        for name, mask in masks["placement"].items()}
        if revision_masks is not None:
            record["revision_delta"] = {name + "_pixels": pixel_count(mask.crop(box))
                                        for name, mask in revision_masks.items()}
        return record

    area = (0, 0, *reference.size)
    tiles = [in_canvas(tile) for tile in tile_boxes(area, 32 * sample_scale)]
    hotspots = rank_hotspots(tiles, line_detail_errors, 12)
    detail = {
        "settings": {**lines.settings(radius, centerline=centerline), "sample_px_per_canvas_px": sample_scale,
                     "match_radius_canvas_px": radius / sample_scale},
        "overview": in_canvas(area),
        "regions": {name: in_canvas(box) for name, box in local_regions.items()},
        "hotspots": hotspots,
    }
    if supporting_reference is not None:
        detail["settings"]["reference_policy"] = "missing_if_confirmed_by_both_extra_if_matched_by_neither"
        detail["confirmed_missing_hotspots"] = rank_hotspots(tiles, lambda record: record["reference_unmatched_pixels"], 12)
    if nearby_radius is not None:
        detail["settings"]["nearby_radius_canvas_px"] = nearby_radius_canvas_px
        detail["nearby_line_hotspots"] = {
            kind: rank_hotspots(tiles, lambda record: record["line_placement"][kind + "_pixels"], 12)
            for kind in ("reference_matched_nearby", "reference_unmatched_nearby", "draft_unmatched_nearby")
        }
    if stage_masks is not None:
        legend = {"unmatched_in_both": "#31dbca", "matched_only_in_lineart": "#ffb857",
                  "matched_only_in_painting": "#99df6d"}
        detail["settings"]["overlay_legend"] = legend
        detail["paint_stage_hotspots"] = rank_hotspots(
            tiles, lambda record: record["paint_stages"]["matched_only_in_lineart_pixels"], 12,
        )
    if revision_masks is not None:
        revision_legend = {"lost_match": "#ff537b", "recovered_match": "#99df6d", "unmatched_in_both": "#31dbca"}
        detail["settings"]["overlay_legend"] = revision_legend
        detail["revision_hotspots"] = {
            kind: rank_hotspots(tiles, lambda record: record["revision_delta"][kind + "_pixels"], 12)
            for kind in ("lost_match", "recovered_match")
        }
    if extra_line_picker is not None:
        targets = detail["regions"] or {f"hotspot_{i}": hotspot for i, hotspot in enumerate(hotspots, 1)}
        samples = sample_extra_lines(targets, masks["draft_unmatched"], (left, top), sample_scale)
        points = sorted({point for region_points in samples.values() for point in region_points})
        hits = extra_line_picker(points) if points else {}
        detail["extra_line_sources"] = link_extra_line_sources(samples, hits, sample_scale)
        if paint_stack_picker is not None:
            stacks = paint_stack_picker(points) if points else {}
            detail["paint_occlusion"] = report_paint_occlusion(samples, hits, stacks, sample_scale)
    if revision_masks is not None:
        highlights = ((color, revision_masks[name]) for name, color in revision_legend.items())
    elif stage_masks is not None:
        highlights = ((color, stage_masks[name]) for name, color in legend.items())
    elif nearby_radius is not None:
        legend = {"reference_unmatched_nearby": "#31dbca", "draft_unmatched_nearby": "#ff537b",
                  "reference_matched_nearby": "#ffb857", "draft_matched_nearby": "#bda8ff"}
        detail["settings"]["overlay_legend"] = legend
        highlights = ((color, masks["placement"][name]) for name, color in legend.items())
    else:
        highlights = (("#31dbca", masks["reference_unmatched"]), ("#ff537b", masks["draft_unmatched"]))
    difference = overlay(local_draft, highlights)
    return detail, local_draft, difference


def sample_extra_lines(targets, mask, origin, scale):
    grid_origin = tuple(value * scale for value in origin)
    return {
        name: reference_project.sample_error_pixels(
            mask, tuple(value * scale for value in region["box_xyxy"]), grid_origin, limit=64,
        )
        for name, region in targets.items()
    }


def link_extra_line_sources(samples, hits, scale):
    """Rank frontmost marks covering sampled disagreement pixels."""
    results = {}
    for name, region_points in samples.items():
        marks = {}
        unassigned = 0
        for point in region_points:
            hit = hits[point]
            if hit is None:
                unassigned += 1
                continue
            obj = hit["object"]
            count_line_sample(marks, obj, hit["layer_name"], point, scale)
        results[name] = {
            "sample_count": len(region_points), "unassigned": unassigned,
            "marks": sorted(marks.values(), key=lambda mark: (-mark["hits"], mark["mark_id"])),
        }
    return results


def count_line_sample(marks, obj, layer_name, point, scale):
    mark = marks.setdefault(obj["id"], {
        "mark_id": obj["id"], "layer_id": obj["layer_id"], "layer_name": layer_name,
        "stage": obj.get("stage"), "hits": 0, "example_sample_xy": list(point),
        "example_canvas_xy": [(coordinate + 0.5) / scale for coordinate in point],
    })
    mark["hits"] += 1


def report_paint_occlusion(samples, line_hits, paint_stacks, scale):
    """Identify extra line samples whose exact marks sit under opaque paint."""
    results = {}
    for name, points in samples.items():
        counts = {"visible_stack": 0, "covered_by_opaque_paint": 0, "unresolved": 0}
        pairs = {}
        visible = {}
        for point in points:
            line = line_hits[point]
            if line is None:
                counts["unresolved"] += 1
                continue
            source = line["object"]
            blocker = None
            for hit in paint_stacks[point]["hits"]:
                paint = hit["object"]
                if paint["id"] == source["id"]:
                    if not hit["covered_by_opaque"]:
                        counts["visible_stack"] += 1
                        count_line_sample(visible, source, line["layer_name"], point, scale)
                    elif blocker is not None and blocker.get("stage") in ("base", "shade"):
                        counts["covered_by_opaque_paint"] += 1
                        key = (source["id"], blocker["id"])
                        pair = pairs.setdefault(key, {
                            "line_mark_id": source["id"], "line_layer_id": source["layer_id"],
                            "paint_mark_id": blocker["id"], "paint_layer_id": blocker["layer_id"],
                            "paint_stage": blocker["stage"], "hits": 0,
                            "example_sample_xy": list(point),
                            "example_canvas_xy": [(coordinate + 0.5) / scale for coordinate in point],
                        })
                        pair["hits"] += 1
                    else:
                        counts["unresolved"] += 1
                    break
                if blocker is None and hit["alpha_q16"] == 65535:
                    blocker = paint
            else:
                # The full stack can end before a deeply covered line is returned.
                counts["unresolved"] += 1
        results[name] = {
            "sample_count": len(points), **counts,
            "blockers": sorted(pairs.values(), key=lambda pair: (-pair["hits"], pair["line_mark_id"], pair["paint_mark_id"])),
            "visible_marks": sorted(visible.values(), key=lambda mark: (-mark["hits"], mark["mark_id"])),
        }
    return results


def write_hotspot_preview(path, box, panels, *, zoom=1, last_panel_marks=()):
    reference = panels[0][1]
    x1, y1, x2, y2 = box
    margin = 12
    left = max(0, x1 - margin)
    top = max(0, y1 - margin)
    right = min(reference.width, x2 + margin)
    bottom = min(reference.height, y2 + margin)
    crop_box = (left, top, right, bottom)
    width, height = right - left, bottom - top
    scale = max(1, min(zoom, 256 // max(width, height)))
    width, height = width * scale, height * scale
    panel_width = max(width, 64)
    gutter, header = 8, 20
    result = Image.new("RGB", (len(panels) * (panel_width + gutter) - gutter, height + header), "#202028")
    draw = ImageDraw.Draw(result)
    for index, (label, source) in enumerate(panels):
        offset = index * (panel_width + gutter)
        crop = source.crop(crop_box)
        if index == len(panels) - 1:
            for color, (mark_left, mark_top, mark_right, mark_bottom), mask in last_panel_marks:
                crop.paste(color, (mark_left - left, mark_top - top, mark_right - left, mark_bottom - top), mask)
        if scale > 1:
            crop = crop.resize((width, height), Image.Resampling.NEAREST)
        result.paste(crop, (offset, header))
        draw.text((offset + 2, 3), label, fill="white")
    offset = (len(panels) - 1) * (panel_width + gutter)
    gap = int(zoom > 1)
    draw.rectangle((offset + (x1 - left) * scale - gap, header + (y1 - top) * scale - gap,
                    offset + (x2 - left) * scale - 1 + gap, header + (y2 - top) * scale - 1 + gap), outline="#f6f6fa")
    result.save(path)
    info = {"file": path.name, "crop_box_xyxy": list(crop_box)}
    if zoom > 1:
        info["scale"] = scale
    return info


def swatch_mask(image, swatch, delta):
    channels = [channel.point([255 if abs(value - target) <= delta else 0 for value in range(256)])
                for channel, target in zip(image.split(), swatch)]
    return ImageChops.darker(ImageChops.darker(channels[0], channels[1]), channels[2])


def summarize_swatch_masks(reference_mask, candidate_mask, box):
    missing = ImageChops.subtract(reference_mask, candidate_mask)
    extra = ImageChops.subtract(candidate_mask, reference_mask)
    shared = pixel_count(ImageChops.darker(reference_mask, candidate_mask))
    ref_pixels, draft_pixels = pixel_count(reference_mask), pixel_count(candidate_mask)
    union = ref_pixels + draft_pixels - shared

    def bounds(mask):
        local = mask.getbbox()
        return [v + box[i % 2] for i, v in enumerate(local)] if local else None

    return {
        "reference_match_pixels": ref_pixels,
        "candidate_match_pixels": draft_pixels,
        "shared_match_pixels": shared,
        "match_iou": round(shared / union, 4) if union else None,
        "missing_match_pixels": ref_pixels - shared,
        "extra_match_pixels": draft_pixels - shared,
        "missing_bounds_xyxy": bounds(missing),
        "extra_bounds_xyxy": bounds(extra),
    }, missing, extra


def measure_color_probe(reference, candidate, reference_mask, candidate_mask, interior, box):
    summary, missing, extra = summarize_swatch_masks(reference_mask, candidate_mask, box)
    ref_pixels = summary["reference_match_pixels"]
    ref_mean = ImageStat.Stat(reference, reference_mask).mean if ref_pixels else None
    candidate_at_reference = ImageStat.Stat(candidate, reference_mask).mean if ref_pixels else None
    summary.update({
        "reference_match_pixels_near_contours": pixel_count(ImageChops.subtract(reference_mask, interior)),
        "candidate_match_pixels_near_contours": pixel_count(ImageChops.subtract(candidate_mask, interior)),
        "reference_mean_rgb": [round(v, 2) for v in ref_mean] if ref_pixels else None,
        "candidate_mean_rgb_at_reference_matches": [round(v, 2) for v in candidate_at_reference] if ref_pixels else None,
        "candidate_minus_reference_rgb_at_reference_matches": (
            [round(a - b, 2) for a, b in zip(candidate_at_reference, ref_mean)] if ref_pixels else None
        ),
        "mean_rgb_absolute_error_at_reference_matches": (
            round(sum(ImageStat.Stat(ImageChops.difference(reference, candidate), reference_mask).mean) / 3, 3)
            if ref_pixels else None
        ),
    })
    return summary, missing, extra


def compare_color_probes(probes, reference, draft, draft_interior, baseline, baseline_interior):
    measurements, differences = {}, {}
    for name, probe in probes.items():
        box, swatch, delta = probe["box_xyxy"], probe["swatch_rgb"], probe["max_channel_delta"]
        ref, current = reference.crop(box), draft.crop(box)
        reference_mask = swatch_mask(ref, swatch, delta)
        result, missing, extra = measure_color_probe(
            ref, current, reference_mask, swatch_mask(current, swatch, delta), draft_interior.crop(box), box
        )
        item = {**probe, "draft": result}
        if baseline is not None:
            earlier = baseline.crop(box)
            before, _, _ = measure_color_probe(
                ref, earlier, reference_mask, swatch_mask(earlier, swatch, delta), baseline_interior.crop(box), box
            )
            item["baseline"] = before
            item["draft_minus_baseline"] = {
                metric: metric_change(before[metric], result[metric], precision)["delta"]
                for metric, precision in (("missing_match_pixels", 0), ("extra_match_pixels", 0),
                                          ("match_iou", 4), ("mean_rgb_absolute_error_at_reference_matches", 3))
            }
        measurements[name] = item
        differences[name] = (missing, extra)
    return measurements, differences


def link_color_probes(probes, differences, pickers, links):
    for index, (kind, metric) in enumerate((("reference_only", "missing_match_pixels"),
                                            ("draft_only", "extra_match_pixels"))):
        ranked = sorted(probes, key=lambda name: probes[name]["draft"][metric], reverse=True)
        for name in ranked[:reference_project.HOTSPOT_LINK_LIMIT]:
            item = probes[name]
            if not item["draft"][metric]:
                break
            links.add([item], kind, differences[name][index], pickers, origin=item["box_xyxy"][:2])


def write_color_probe_previews(previews, probes, differences, reference, baseline, draft):
    panels = [("Reference", reference)]
    if baseline is not None:
        panels.append(("Baseline", baseline))
    panels.extend((("Draft", draft), ("Swatch diff", draft)))
    for name, path in previews.items():
        item = probes[name]
        box = item["box_xyxy"]
        missing, extra = differences[name]
        item["preview"] = write_hotspot_preview(
            path, box, panels, zoom=4,
            last_panel_marks=((CHANGE_COLORS["resolved"], box, missing), (CHANGE_COLORS["introduced"], box, extra)),
        )


def metric_change(baseline, draft, precision):
    return {
        "baseline": round(baseline, precision) if baseline is not None else None,
        "draft": round(draft, precision) if draft is not None else None,
        "delta": round(draft - baseline, precision) if baseline is not None and draft is not None else None,
    }


def compare_drafts(args, report, baseline_source, baseline_analysis, draft_analysis, selection, pickers, links):
    baseline_measure, baseline_maps = baseline_analysis
    draft_measure, draft_maps = draft_analysis
    common_interior = ImageChops.darker(baseline_maps["interior"], draft_maps["interior"])
    changes = {}
    for kind in ("reference_unmatched", "draft_unmatched", "interior_color_error"):
        before, after = baseline_maps[kind], draft_maps[kind]
        resolved, introduced = ImageChops.subtract(before, after), ImageChops.subtract(after, before)
        if kind == "interior_color_error":
            # A pixel near a contour in either draft cannot establish a color transition.
            resolved = ImageChops.darker(resolved, common_interior)
            introduced = ImageChops.darker(introduced, common_interior)
        changes[kind] = {"resolved": resolved, "introduced": introduced}

    def count(mask, box, selected):
        sample = mask.crop(box)
        return pixel_count(ImageChops.darker(sample, selected) if selected is not None else sample)

    def measure_changes(box, draft, selected=None):
        baseline = baseline_measure(box, selected)
        sample = selected.crop(box) if selected is not None else None
        return {
            "box_xyxy": list(box),
            "mean_rgb_absolute_error": metric_change(
                baseline["mean_rgb_absolute_error"], draft["mean_rgb_absolute_error"], 3
            ),
            "reference_edge_recall": metric_change(
                baseline["contours"]["reference_edge_recall"], draft["contours"]["reference_edge_recall"], 4
            ),
            "draft_edge_precision": metric_change(
                baseline["contours"]["draft_edge_precision"], draft["contours"]["draft_edge_precision"], 4
            ),
            "common_interior_pixels": count(common_interior, box, sample),
            "error_pixels": {
                kind: {direction: count(mask, box, sample) for direction, mask in directions.items()}
                for kind, directions in changes.items()
            },
        }

    width, height = report["canvas_size"]
    whole = (0, 0, width, height)
    focus = tuple(report["focus"]["box_xyxy"])

    display = {
        "contours": {
            direction: ImageChops.lighter(changes["reference_unmatched"][direction], changes["draft_unmatched"][direction])
            for direction in CHANGE_COLORS
        },
        "interior_appearance": changes["interior_color_error"],
    }
    hotspots, highlights = {}, {}
    for kind, directions in display.items():
        hotspots[kind], highlights[kind] = {}, []
        for direction, mask in directions.items():
            focused = ImageChops.darker(mask, selection) if selection is not None else mask
            tiles = [
                {"box_xyxy": list(box), "pixels": pixel_count(focused.crop(box))}
                for box in tile_boxes(focus, args.cell_size)
            ]
            hotspots[kind][direction] = rank_hotspots(tiles, lambda record: record["pixels"], args.max_hotspots)
            if pickers:
                links.add(hotspots[kind][direction], kind, focused, pickers)
            highlights[kind].append((CHANGE_COLORS[direction], focused))

    return {
        "baseline": baseline_source,
        "whole_image": measure_changes(whole, report["whole_image"]),
        "regions": {
            name: measure_changes(draft["box_xyxy"], draft) for name, draft in report["regions"].items()
        },
        "focus": measure_changes(focus, draft_measure(focus, selection), selection),
        "hotspots": hotspots,
        "overlays": {kind: {"file": filename, **CHANGE_COLORS} for kind, filename in CHANGE_OVERLAYS.items()},
    }, highlights


def changed_pixel_mask(baseline, candidate):
    r, g, b, a = ImageChops.difference(baseline, candidate).split()
    return threshold_mask(ImageChops.lighter(ImageChops.lighter(r, g), ImageChops.lighter(b, a)), 1)


def verify_preview(path, baseline, candidate):
    data = path.read_bytes()
    preview = json.loads(data)
    if not isinstance(preview, dict):
        raise ValueError("preview observation must be a JSON object from dezirobroso preview")
    profile, base = preview.get("render_profile"), preview.get("base")
    if not isinstance(profile, str) or not re.fullmatch(r"[a-zA-Z0-9_.+-]+", profile):
        raise ValueError("preview observation has an invalid render profile")

    def valid_digest(value):
        return isinstance(value, str) and re.fullmatch(r"[a-f0-9]{64}", value)

    if (not isinstance(base, dict) or type(base.get("number")) is not int or base["number"] < 1
            or not valid_digest(base.get("blob_sha256")) or not valid_digest(preview.get("candidate_digest"))):
        raise ValueError("preview observation is missing its base or candidate identity")
    for role, pixels in (("baseline", baseline), ("candidate", candidate)):
        header = f'dezirobroso-render-v1\n"{profile}"\n{pixels.width} {pixels.height}\nstraight-alpha RGBA8\n'
        digest = hashlib.sha256(header.encode("ascii"))
        digest.update(pixels.tobytes())
        if digest.hexdigest() != preview.get(f"{role}_render_digest"):
            raise ValueError(f"{role} RGBA pixels do not match the preview observation")

    footprint = changed_pixel_mask(baseline, candidate)
    bounds = footprint.getbbox()
    xywh = [bounds[0], bounds[1], bounds[2] - bounds[0], bounds[3] - bounds[1]] if bounds else [0, 0, 0, 0]
    changed = pixel_count(footprint)
    if preview.get("changed_pixels") != changed or preview.get("bounds_xywh") != xywh:
        raise ValueError("pixel change count or bounds do not match the preview observation")
    return {
        "observation": {"path": str(path), "sha256": hashlib.sha256(data).hexdigest()},
        "render_profile": profile,
        "base": base,
        "candidate_digest": preview["candidate_digest"],
        "baseline_render_digest": preview["baseline_render_digest"],
        "candidate_render_digest": preview["candidate_render_digest"],
        "changed_rgba_pixels": changed,
        "bounds_xyxy": list(bounds) if bounds else None,
    }, footprint


def measure_preview_footprint(footprint, reference, baseline, candidate):
    measurement, _, _ = measure_footprint(footprint, reference, baseline, candidate)
    return measurement


def measure_footprint(footprint, reference, baseline, candidate, *, locate_errors=False):
    box = footprint.getbbox()
    if box is None:
        return {"mean_rgb_absolute_error": metric_change(None, None, 3),
                "lower_error": 0, "higher_error": 0, "equal_error": 0}, None, None
    mask = footprint.crop(box).tobytes()
    labels = bytearray(len(mask)) if locate_errors else None
    before, after = (ImageChops.difference(reference.crop(box), image.crop(box)).tobytes()
                     for image in (baseline, candidate))
    before_sum = after_sum = lower = higher = equal = 0
    for i, selected in enumerate(mask):
        if not selected:
            continue
        offset = i * 3
        old = sum(before[offset:offset + 3])
        new = sum(after[offset:offset + 3])
        before_sum += old
        after_sum += new
        lower += new < old
        higher += new > old
        equal += new == old
        if labels is not None:
            labels[i] = LOWER_ERROR if new < old else HIGHER_ERROR if new > old else 0
    total = (lower + higher + equal) * 3
    return {"mean_rgb_absolute_error": metric_change(before_sum / total, after_sum / total, 3),
            "lower_error": lower, "higher_error": higher, "equal_error": equal}, box, labels


def measure_edit_scope(footprint, selection, reference, baseline, candidate):
    inside = ImageChops.darker(footprint, selection)
    outside = ImageChops.subtract(footprint, selection)
    result, error_masks = {}, {}
    for name, mask in (("inside_focus", inside), ("outside_focus", outside)):
        measured, bounds, labels = measure_footprint(mask, reference, baseline, candidate, locate_errors=True)
        result[name] = {
            "changed_rgba_pixels": sum(measured[key] for key in ("lower_error", "higher_error", "equal_error")),
            "bounds_xyxy": list(bounds) if bounds else None,
            **measured,
        }
        if measured["lower_error"] or measured["higher_error"]:
            left, top, right, bottom = bounds
            error_masks[name] = (bounds, Image.frombytes("L", (right - left, bottom - top), bytes(labels)))
    return result, error_masks


def edit_error_hotspots(error_masks, cell_size, pickers, links):
    hotspots = {}
    for name, (bounds, labels) in error_masks.items():
        def score(box):
            counts = labels.crop(box).histogram()
            return counts[HIGHER_ERROR], counts[LOWER_ERROR]

        best = max(tile_boxes((0, 0, *labels.size), cell_size), key=score)
        higher, lower = score(best)
        canvas_box = [value + bounds[i % 2] for i, value in enumerate(best)]
        hotspot = {"box_xyxy": canvas_box, "higher_error": higher, "lower_error": lower}
        if pickers:
            for key, value in (("lower_error", LOWER_ERROR), ("higher_error", HIGHER_ERROR)):
                mask = labels.point([255 if n == value else 0 for n in range(256)])
                links.add([hotspot], key, mask, pickers, origin=bounds[:2])
        hotspots[name] = hotspot
    return hotspots


def write_edit_error_map(args, reference, baseline, candidate, error_masks, hotspots):
    difference = overlay(candidate, ())
    preview_background = difference.copy() if args.previews and error_masks else None
    panels = (("Reference", reference), ("Before", baseline), ("Candidate", candidate), ("Diff", preview_background))
    previews = {}
    for name, (bounds, labels) in error_masks.items():
        marks = []
        for key, value in (("lower_error", LOWER_ERROR), ("higher_error", HIGHER_ERROR)):
            mask = labels.point([255 if n == value else 0 for n in range(256)])
            color = EDIT_ERROR_COLORS[key]
            difference.paste(color, bounds, mask)
            marks.append((color, bounds, mask))
        if preview_background is not None:
            spot = hotspots[name]
            previews[name] = {
                **{key: spot[key] for key in ("box_xyxy", "higher_error", "lower_error")},
                **write_hotspot_preview(args.out / EDIT_SCOPE_PREVIEWS[name], spot["box_xyxy"], panels,
                                        zoom=3, last_panel_marks=marks),
            }
    difference.save(args.out / EDIT_ERROR_OVERLAY)
    return {"file": EDIT_ERROR_OVERLAY, "colors": EDIT_ERROR_COLORS, "hotspots": hotspots, "previews": previews}


def analyze(args):
    overlays = {
        "contours": {"file": "contours.png", "reference_unmatched": "#31dbca", "draft_unmatched": "#ff537b"},
        "interior_appearance": {"file": "appearance.png", "interior_color_error": "#ffc14f"},
    }
    contour_path = args.out / overlays["contours"]["file"]
    appearance_path = args.out / overlays["interior_appearance"]["file"]
    report_path = args.out / "diagnostics.json"
    mask_path = args.focus_mask
    color_probe_path = getattr(args, "color_probes", None)
    style_region_path = getattr(args, "style_regions", None)
    baseline_path = getattr(args, "baseline", None)
    preview_path = getattr(args, "preview_observation", None)
    draft_proposal = getattr(args, "draft_proposal", None)
    draft_project = getattr(args, "draft_project", None)
    baseline_project = getattr(args, "baseline_project", None)
    draft_rev = getattr(args, "draft_rev", None)
    baseline_rev = getattr(args, "baseline_rev", None)
    if (draft_rev is not None and draft_project is None) or (baseline_rev is not None and baseline_project is None):
        raise ValueError("project revision flags require the corresponding project directory")
    if baseline_project is not None and baseline_path is None:
        raise ValueError("--baseline-project requires --baseline")
    if preview_path is not None and baseline_path is None:
        raise ValueError("--preview-observation requires --baseline")
    if draft_proposal is not None and (draft_project is not None or baseline_project is None or preview_path is None):
        raise ValueError("--draft-proposal requires --baseline-project and --preview-observation and excludes --draft-project")
    inputs = (args.reference, args.draft, args.regions, mask_path, baseline_path, preview_path, draft_proposal,
              color_probe_path, style_region_path)
    sources = {path.resolve() for path in inputs if path is not None}
    line_detail = getattr(args, "line_detail", False)
    preview_kinds = [("contour_hotspots", "contour"), ("appearance_hotspots", "appearance")]
    if line_detail:
        preview_kinds.append(("line_detail_hotspots", "line-detail"))
    preview_paths = {
        key: [args.out / f"{prefix}-{rank:02d}.png" for rank in range(1, args.previews + 1)]
        for key, prefix in preview_kinds
    }
    output_paths = [contour_path, appearance_path, report_path, *(path for paths in preview_paths.values() for path in paths)]
    if line_detail:
        output_paths.append(args.out / LINE_DETAIL_OVERLAY)
    focused_contour_path = args.out / "focus-contours.png"
    focused_appearance_path = args.out / "focus-appearance.png"
    if mask_path is not None:
        output_paths.extend((focused_contour_path, focused_appearance_path))
    if baseline_path is not None:
        output_paths.extend(args.out / filename for filename in CHANGE_OVERLAYS.values())
        if args.focus is not None or mask_path is not None:
            output_paths.append(args.out / EDIT_ERROR_OVERLAY)
            if args.previews:
                output_paths.extend(args.out / filename for filename in EDIT_SCOPE_PREVIEWS.values())
    reference_rgba, reference_source = read_rgba(args.reference)
    draft_rgba, draft_source = read_rgba(args.draft)
    if reference_rgba.size != draft_rgba.size:
        raise ValueError(f"images must have the same pixel size after orientation: {reference_rgba.size} vs {draft_rgba.size}")
    width, height = reference_rgba.size
    style_regions = read_regions(style_region_path, width, height)
    style_previews = {}
    if args.previews and style_regions:
        style_previews = {name: args.out / f"style-sample-{i:02d}.png" for i, name in enumerate(style_regions, 1)}
        output_paths.extend(style_previews.values())
    color_probe_previews = {}
    if color_probe_path is not None:
        color_probes, color_probe_source = read_color_probes(color_probe_path, width, height)
        if args.previews:
            color_probe_previews = {name: args.out / f"color-probe-{i:02d}.png" for i, name in enumerate(color_probes, 1)}
            output_paths.extend(color_probe_previews.values())
    destinations = {path.resolve() for path in output_paths}
    if len(destinations) != len(output_paths) or sources & destinations:
        raise ValueError("output files must be distinct from each other and the inputs")
    if baseline_path is not None:
        baseline_rgba, baseline_source = read_rgba(baseline_path)
        if baseline_rgba.size != (width, height):
            raise ValueError(f"baseline must have the same pixel size after orientation: {baseline_rgba.size} vs {(width, height)}")
    full_box = (0, 0, width, height)
    regions = read_regions(args.regions, width, height)
    if args.focus is not None and args.focus not in regions:
        raise ValueError(f"focus region {args.focus!r} was not defined by --regions")
    focus = regions[args.focus] if args.focus is not None else full_box
    focus_details = {"region": args.focus, "box_xyxy": list(focus)}
    selection = None
    if mask_path is not None:
        mask, mask_details = read_focus_mask(mask_path, (width, height))
        selection = Image.new("L", (width, height))
        selection.paste(mask.crop(tuple(focus)), tuple(focus[:2]))
        sample_pixels = pixel_count(selection)
        if not sample_pixels:
            raise ValueError("focus mask selects no pixels inside the focus rectangle")
        focus_details.update({"mask": mask_details, "sample_pixels": sample_pixels})
    elif args.focus is not None:
        selection = Image.new("L", (width, height))
        selection.paste(255, tuple(focus))
    if preview_path is not None:
        preview, footprint = verify_preview(preview_path, baseline_rgba, draft_rgba)
    elif baseline_path is not None and selection is not None:
        footprint = changed_pixel_mask(baseline_rgba, draft_rgba)
    background = ImageColor.getcolor(args.background, "RGB")
    reference = comparison_rgb(reference_rgba, background, args.alpha_mode)
    draft = comparison_rgb(draft_rgba, background, args.alpha_mode)
    settings = (args.edge_threshold, args.edge_radius, args.color_threshold)
    draft_analysis = difference_maps(reference, draft, *settings)
    measure, maps = draft_analysis
    missing, extra, color_error = (maps[kind] for kind in ("reference_unmatched", "draft_unmatched", "interior_color_error"))

    if mask_path is not None:
        focus_details["measurement"] = measure(focus, selection)
    records = [measure(box, selection) for box in tile_boxes(focus, args.cell_size)]
    report = {
        "format": "dezirobroso-reference-diagnostics-v1",
        "reference": reference_source,
        "draft": draft_source,
        "canvas_size": [width, height],
        "settings": {
            "edge_threshold_luminance": args.edge_threshold,
            "edge_match_radius_pixels": args.edge_radius,
            "interior_color_max_channel_threshold": args.color_threshold,
            "alpha_mode": args.alpha_mode,
            "background_rgb": list(background) if args.alpha_mode == "composite" else None,
            "cell_size_pixels": args.cell_size,
            "hotspot_limit_per_kind": args.max_hotspots,
        },
        "whole_image": measure(full_box),
        "regions": {name: measure(box) for name, box in regions.items()},
        "focus": focus_details,
        "contour_hotspots": rank_hotspots(records, contour_errors, args.max_hotspots),
        "appearance_hotspots": rank_hotspots(records, appearance_errors, args.max_hotspots),
        "overlays": overlays,
    }
    engine = getattr(args, "engine", "dezirobroso")
    pickers = {}
    if draft_project is not None:
        pickers["draft"] = reference_project.ProjectPicker(engine, draft_project, draft_rev, draft_rgba, "draft")
    if baseline_project is not None:
        if preview_path is not None and baseline_rev is None:
            baseline_rev = f"r{preview['base']['number']:03d}"
        pickers["baseline"] = reference_project.ProjectPicker(engine, baseline_project, baseline_rev, baseline_rgba, "baseline")
        if preview_path is not None:
            identity = pickers["baseline"].identity
            if identity["revision"] != preview["base"] or identity["render_profile"] != preview["render_profile"]:
                raise ValueError("baseline project revision does not match the preview base")
    if draft_proposal is not None:
        pickers["draft"] = reference_project.ProposalPicker(pickers["baseline"], draft_proposal, preview)
    links = reference_project.HotspotLinks()
    if "draft" in pickers:
        draft_picker = {"draft": pickers["draft"]}
        for kind in ("reference_unmatched", "draft_unmatched"):
            links.add(report["contour_hotspots"], kind, maps[kind], draft_picker, selection)
        links.add(report["appearance_hotspots"], "interior_color_error", color_error, draft_picker, selection)
    if pickers:
        report["project_linking"] = {
            "sources": {name: picker.source for name, picker in pickers.items()},
            "linked_hotspots_per_list": reference_project.HOTSPOT_LINK_LIMIT,
            "samples_per_error_kind": reference_project.SAMPLES_PER_HOTSPOT,
        }
    baseline, baseline_interior = None, None
    if baseline_path is not None:
        baseline = comparison_rgb(baseline_rgba, background, args.alpha_mode)
        baseline_analysis = difference_maps(reference, baseline, *settings)
        baseline_interior = baseline_analysis[1]["interior"]
        report["comparison"], highlights = compare_drafts(
            args, report, baseline_source, baseline_analysis, draft_analysis, selection, pickers, links
        )
        if selection is not None:
            scope, error_masks = measure_edit_scope(footprint, selection, reference, baseline, draft)
            report["comparison"]["edit_scope"] = scope
            error_hotspots = edit_error_hotspots(error_masks, args.cell_size, pickers, links)
        if preview_path is not None:
            preview["edit_footprint"] = measure_preview_footprint(footprint, reference, baseline, draft)
            report["comparison"]["preview"] = preview
    if color_probe_path is not None:
        probe_results, probe_differences = compare_color_probes(color_probes, reference, draft, maps["interior"],
                                                               baseline, baseline_interior)
        if pickers:
            link_color_probes(probe_results, probe_differences, pickers, links)
        report["color_probes"] = {
            "source": color_probe_source,
            "match_rule": "every RGB channel within max_channel_delta of the chosen swatch, inclusive",
            "preview_colors": {"reference_only": CHANGE_COLORS["resolved"], "draft_only": CHANGE_COLORS["introduced"]},
            "probes": probe_results,
        }
    if style_regions:
        report["style_samples"] = reference_style.compare_samples(style_regions, reference, draft, baseline)
    if line_detail:
        lines = reference_line_detail
        radius = lines.MATCH_RADIUS
        reference_lines = list(lines.directional_lines(reference))
        draft_lines = list(lines.directional_lines(draft))
        measure_lines, line_maps = lines.compare(reference_lines, draft_lines, radius)
        report["line_detail"] = {
            "settings": lines.settings(radius), "overlay": LINE_DETAIL_OVERLAY,
            "focus": measure_lines(focus, selection),
            "regions": {name: measure_lines(box) for name, box in regions.items()},
        }
        tiles = [measure_lines(box, selection) for box in tile_boxes(focus, args.cell_size)]
        report["line_detail_hotspots"] = rank_hotspots(tiles, line_detail_errors, args.max_hotspots)
        if baseline is not None:
            baseline_lines = list(lines.directional_lines(baseline))
            measure_baseline, _ = lines.compare(reference_lines, baseline_lines, radius)
            report["line_detail"]["baseline"] = {
                "focus": measure_baseline(focus, selection),
                "regions": {name: measure_baseline(box) for name, box in regions.items()},
            }
        if "draft" in pickers:
            for kind, mask in line_maps.items():
                links.add(report["line_detail_hotspots"], kind, mask, {"draft": pickers["draft"]}, selection)
    links.resolve(engine)
    if draft_proposal is not None and not pickers["draft"].source["verified_matching_rgba_pixels"]:
        # A clean comparison may have no hotspot pixels to query.
        pickers["draft"].hits([(0, 0)], 0)
    args.out.mkdir(parents=True, exist_ok=True)
    contour_colors = overlays["contours"]
    contour_image = overlay(draft, ((contour_colors["reference_unmatched"], missing), (contour_colors["draft_unmatched"], extra)))
    appearance_image = overlay(draft, ((overlays["interior_appearance"]["interior_color_error"], color_error),))
    contour_image.save(contour_path)
    appearance_image.save(appearance_path)
    if baseline_path is not None:
        for kind, filename in CHANGE_OVERLAYS.items():
            overlay(draft, highlights[kind]).save(args.out / filename)
        if selection is not None:
            report["comparison"]["edit_error_map"] = write_edit_error_map(
                args, reference, baseline, draft, error_masks, error_hotspots
            )
    if mask_path is not None:
        contour_image = overlay(draft, (
            (contour_colors["reference_unmatched"], ImageChops.darker(missing, selection)),
            (contour_colors["draft_unmatched"], ImageChops.darker(extra, selection)),
        ))
        appearance_image = overlay(draft, (
            (overlays["interior_appearance"]["interior_color_error"], ImageChops.darker(color_error, selection)),
        ))
        contour_image.save(focused_contour_path)
        appearance_image.save(focused_appearance_path)
        focus_details["overlays"] = {"contours": focused_contour_path.name, "appearance": focused_appearance_path.name}
    detail_images = [contour_image, appearance_image]
    if line_detail:
        highlights = [(contour_colors[kind], ImageChops.darker(mask, selection) if selection is not None else mask)
                      for kind, mask in line_maps.items()]
        lines_image = overlay(draft, highlights)
        lines_image.save(args.out / LINE_DETAIL_OVERLAY)
        detail_images.append(lines_image)
    for (key, _), differences in zip(preview_kinds, detail_images):
        for index, (record, path) in enumerate(zip(report[key], preview_paths[key])):
            panels = (("Reference", reference), ("Draft", draft), ("Diff", differences))
            preview = write_hotspot_preview(path, record["box_xyxy"], panels)
            # One tile can be ranked in both lists, with a different overlay in each.
            report[key][index] = {**record, "preview": preview}
    if color_probe_previews:
        write_color_probe_previews(color_probe_previews, probe_results, probe_differences, reference, baseline, draft)
    for name, path in style_previews.items():
        panels = [("Reference", reference), ("Draft", draft)]
        if baseline is not None:
            panels.insert(1, ("Baseline", baseline))
        report["style_samples"]["regions"][name]["preview"] = write_hotspot_preview(path, style_regions[name], panels, zoom=2)
    report_path.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def argument_parser():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", type=Path)
    parser.add_argument("draft", type=Path)
    parser.add_argument("--baseline", type=Path, help="previous aligned draft for a paired comparison")
    parser.add_argument("--preview-observation", type=Path,
                        help="observation.json from preview; verify pixels and measure the edit footprint")
    parser.add_argument("--draft-project", type=Path, help="directory project that renders the draft image")
    parser.add_argument("--draft-proposal", type=Path, help="frozen preview proposal in the baseline directory project")
    parser.add_argument("--draft-rev", help="draft project revision; defaults to the current revision")
    parser.add_argument("--baseline-project", type=Path, help="directory project that renders the baseline image")
    parser.add_argument("--baseline-rev", help="baseline project revision; defaults to the current revision")
    parser.add_argument("--engine", default="dezirobroso", help="dezirobroso executable for optional project lookup")
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--regions", type=Path, help="JSON file with named [left, top, right, bottom] rectangles")
    parser.add_argument("--color-probes", type=Path, help="JSON file with named rectangles, RGB swatches and tolerances")
    parser.add_argument("--style-regions", type=Path, help="JSON file with named rectangles for regional value and contrast samples")
    parser.add_argument("--line-detail", action="store_true", help="compare continuous dark lines by location and direction")
    parser.add_argument("--focus", help="emit hotspots within this named region")
    parser.add_argument("--focus-mask", type=Path,
                        help="limit focus diagnostics to aligned grayscale or alpha pixels with values of at least 128")
    parser.add_argument("--background", default="#a18b92", help="shared RGB background in composite mode")
    parser.add_argument("--alpha-mode", choices=("composite", "stored-rgb"), default="composite",
                        help="compare composited appearances or compare the stored RGB channels directly")
    parser.add_argument("--edge-threshold", type=int, default=24)
    parser.add_argument("--edge-radius", type=int, default=3)
    parser.add_argument("--color-threshold", type=int, default=24)
    parser.add_argument("--cell-size", type=int, default=64)
    parser.add_argument("--max-hotspots", type=int, default=12)
    parser.add_argument("--previews", type=int, default=0,
                        help="save this many crops per hotspot kind and one crop per color probe when positive")
    return parser


def main():
    parser = argument_parser()
    args = parser.parse_args()
    if not 1 <= args.edge_threshold <= 255 or not 1 <= args.color_threshold <= 255:
        parser.error("edge and color thresholds must be between 1 and 255")
    if not 0 <= args.edge_radius <= 16:
        parser.error("edge radius must be between 0 and 16 pixels")
    if args.cell_size < 16 or args.max_hotspots < 1:
        parser.error("cell size must be at least 16 pixels and the hotspot limit must be positive")
    if not 0 <= args.previews <= args.max_hotspots:
        parser.error("preview count must be between zero and the hotspot limit")
    try:
        analyze(args)
    except (OSError, ValueError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
