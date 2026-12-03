"""Evaluate already aligned paintings by silhouette, line structure, and color."""

import argparse
import hashlib
import json
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw
from scipy import ndimage
from skimage import color, feature


def read_frame(path):
    with Image.open(path) as image:
        if max(image.size) > 4096 or image.width * image.height > 8_000_000:
            raise ValueError("Likeness review supports up to 8 MP and a 4096 px side")
        return np.asarray(image.convert("RGBA"))


def subimage(array, box):
    x0, y0, x1, y1 = box
    return array[y0:y1, x0:x1]


def geometry(alpha, threshold):
    body = alpha >= threshold
    return body, ndimage.binary_erosion(body, iterations=2, border_value=0)


def line_map(lab, interior, sigma):
    light = lab[..., 0] / 100
    blur = ndimage.gaussian_filter(light, sigma)
    dy = ndimage.sobel(blur, axis=0)
    dx = ndimage.sobel(blur, axis=1)
    edges = feature.canny(light, sigma=sigma, low_threshold=.07, high_threshold=.14, mask=interior)
    return edges, np.arctan2(dy, dx)


def match_lines(edges, direction, others, other_direction, tolerance):
    if not np.any(others):
        return np.zeros_like(edges)
    distance, indices = ndimage.distance_transform_edt(~others, return_indices=True)
    turn = direction - other_direction[tuple(indices)]
    return edges & (distance <= tolerance) & (np.cos(turn) >= np.cos(np.pi / 4))


def ratio(num, den):
    return round(float(num / den), 4) if den else None


def percentile(values, q):
    return round(float(np.percentile(values, q)), 3) if values.size else None


def describe_box(box, frame):
    size = frame.shape
    if (
        len(box) != 4 or any(type(v) is not int for v in box)
        or not 0 <= box[0] < box[2] <= size[1] or not 0 <= box[1] < box[3] <= size[0]
    ):
        raise ValueError(f"Review region is outside the canvas: {box}")
    return list(box)


def compare(reference, draft, regions, *, alpha_threshold=128, tolerance=2, detail_scale=1.25):
    if reference.shape != draft.shape:
        raise ValueError("Align the paintings to the same pixel dimensions before review")
    left, left_inner = geometry(reference[..., 3], alpha_threshold)
    right, right_inner = geometry(draft[..., 3], alpha_threshold)
    overlap = left & right
    interior = left_inner & right_inner
    ref_lab = color.rgb2lab(reference[..., :3].astype(np.float32) / 255)
    draft_lab = color.rgb2lab(draft[..., :3].astype(np.float32) / 255)
    delta_e = color.deltaE_ciede2000(ref_lab, draft_lab)
    delta_l = draft_lab[..., 0] - ref_lab[..., 0]
    ref_edges, ref_orientation = line_map(ref_lab, interior, detail_scale)
    draft_edges, draft_orientation = line_map(draft_lab, interior, detail_scale)
    ref_matching = match_lines(ref_edges, ref_orientation, draft_edges, draft_orientation, tolerance)
    draft_matching = match_lines(draft_edges, draft_orientation, ref_edges, ref_orientation, tolerance)
    missing_lines, extra_lines = ref_edges & ~ref_matching, draft_edges & ~draft_matching
    missing_shape, extra_shape = left & ~right, right & ~left
    edge_distance = []
    for mask, target in ((left, right), (right, left)):
        boundary = mask & ~ndimage.binary_erosion(mask, border_value=0)
        other_boundary = target & ~ndimage.binary_erosion(target, border_value=0)
        distance = ndimage.distance_transform_edt(~other_boundary) if np.any(other_boundary) else None
        edge_distance.append((boundary, distance))
    diagnostics = {
        "missing_shape": missing_shape, "extra_shape": extra_shape,
        "missing_lines": missing_lines, "extra_lines": extra_lines,
        "interior": interior, "delta_e": delta_e,
    }

    def evaluate(box):
        ref_count = subimage(left, box).sum()
        draft_count = subimage(right, box).sum()
        shared = subimage(overlap, box).sum()
        common = subimage(interior, box)
        reference_lines = subimage(ref_edges, box).sum()
        draft_lines = subimage(draft_edges, box).sum()
        distances = [subimage(distance, box)[subimage(boundary, box)]
                     for boundary, distance in edge_distance if distance is not None]
        distances = np.concatenate(distances) if distances else np.array([])
        return {
            "box_xyxy": box,
            "silhouette": {
                "iou": ratio(shared, ref_count + draft_count - shared),
                "missing_px": int(ref_count - shared), "extra_px": int(draft_count - shared),
                "boundary_distance_p95_px": percentile(distances, 95),
            },
            "structure": {
                "reference_edges": int(reference_lines), "draft_edges": int(draft_lines),
                "recall": ratio(subimage(ref_matching, box).sum(), reference_lines),
                "precision": ratio(subimage(draft_matching, box).sum(), draft_lines),
            },
            "color": {
                "sample_px": int(common.sum()),
                "delta_e00_p50": percentile(subimage(delta_e, box)[common], 50),
                "delta_e00_p95": percentile(subimage(delta_e, box)[common], 95),
                "lightness_bias_p50": percentile(subimage(delta_l, box)[common], 50),
            },
        }
    height, width = reference.shape[:2]
    return (
        {"whole": evaluate([0, 0, width, height]),
         "regions": {name: evaluate(describe_box(box, reference)) for name, box in regions.items()}},
        diagnostics,
    )


def composite(frame):
    rgba = Image.fromarray(frame)
    result = Image.new("RGBA", rgba.size, "#63545f")
    result.alpha_composite(rgba)
    return result.convert("RGB")


def overlay(frame, diagnostics):
    rgba = np.array(composite(frame))
    delta = np.minimum(diagnostics["delta_e"] / 12, 1) * diagnostics["interior"]
    rgba = np.rint(rgba * (1 - delta[..., None] * .65) + np.array([246, 187, 56]) * delta[..., None] * .65)
    rgba[diagnostics["missing_lines"]] = (94, 213, 246)
    rgba[diagnostics["extra_lines"]] = (240, 101, 149)
    rgba[diagnostics["missing_shape"]] = (38, 144, 197)
    rgba[diagnostics["extra_shape"]] = (179, 57, 109)
    return Image.fromarray(rgba.astype(np.uint8))


def evidence(reference, draft, diagnostics, regions, dest, previous=None):
    views = [("Reference", composite(reference))]
    if previous is not None:
        views.append(("Previous", composite(previous)))
    views += [("Current", composite(draft)), ("Difference", overlay(draft, diagnostics))]
    selected = list(regions.items())[:12] or [("Canvas", [0, 0, reference.shape[1], reference.shape[0]])]
    tile = 224
    board = Image.new("RGB", (len(views) * (tile + 8) + 22, 25 + len(selected) * (tile + 34)), "#2d2630")
    labels = ImageDraw.Draw(board)
    for col, (name, _) in enumerate(views):
        labels.text((12 + col * (tile + 8), 8), name, fill="#eee3ec")
    for row, (name, box) in enumerate(selected):
        y = 25 + row * (tile + 34)
        # The numbered evidence rows map back to region names in the JSON.
        labels.text((12, y + 4), str(row + 1), fill="#eee3ec")
        for col, (_, image) in enumerate(views):
            crop = image.crop(box)
            crop.thumbnail((tile, tile), Image.Resampling.LANCZOS)
            x = 12 + col * (tile + 8) + (tile - crop.width) // 2
            board.paste(crop, (x, y + 21 + (tile - crop.height) // 2))
    board.save(dest, optimize=True)
    return dict(enumerate((name for name, _ in selected), 1))


def file_record(path):
    with path.open("rb") as handle:
        digest = hashlib.file_digest(handle, "sha256").hexdigest()
    return {"path": str(path), "sha256": digest}


def assess(reference, draft, out, regions, *, previous=None, line_tolerance_px=2, detail_scale=1.25):
    if not 0 < line_tolerance_px <= 12 or not .5 <= detail_scale <= 4:
        raise ValueError("Use a line tolerance in (0, 12] and a detail scale in [0.5, 4]")
    ref_image, draft_image = read_frame(reference), read_frame(draft)
    summary, diagnostics = compare(ref_image, draft_image, regions, tolerance=line_tolerance_px, detail_scale=detail_scale)
    old_image = read_frame(previous) if previous else None
    old_summary = compare(ref_image, old_image, regions, tolerance=line_tolerance_px,
                          detail_scale=detail_scale)[0] if previous else None
    out.mkdir(parents=True, exist_ok=True)
    board = out / "review.png"
    report_path = out / "likeness.json"
    rows = evidence(ref_image, draft_image, diagnostics, regions, board, previous=old_image)
    overlay(draft_image, diagnostics).save(out / "difference.png", optimize=True)
    result = {
        "format": "dezirobroso-likeness-v1", "reference": file_record(reference), "current": file_record(draft),
        "settings": {"alpha_threshold": 128, "line_tolerance_px": line_tolerance_px, "detail_scale": detail_scale,
                     "orientation_tolerance_degrees": 45},
        "evidence_rows": rows, "evidence": str(board), "difference": str(out / "difference.png"),
        "legend": {"blue": "missing silhouette or line", "magenta": "extra silhouette or line",
                   "amber": "color difference inside both silhouettes"},
        **summary,
    }
    if previous:
        result["previous"] = {**file_record(previous), **old_summary}
    report_path.write_text(json.dumps(result, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    return {"report": str(report_path), **result}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for argument in ("reference", "draft", "out"):
        parser.add_argument(argument, type=Path)
    parser.add_argument("--previous", type=Path)
    parser.add_argument("--regions", type=Path, help="JSON object mapping names to pixel boxes")
    parser.add_argument("--line-tolerance", type=float, default=2)
    parser.add_argument("--detail-scale", type=float, default=1.25)
    args = parser.parse_args()
    regions = json.loads(args.regions.read_text(encoding="utf-8-sig")) if args.regions else {}
    result = assess(args.reference, args.draft, args.out, regions, previous=args.previous,
                    line_tolerance_px=args.line_tolerance, detail_scale=args.detail_scale)
    print(json.dumps({"report": result["report"], "whole": result["whole"]}, ensure_ascii=True))


if __name__ == "__main__":
    main()
