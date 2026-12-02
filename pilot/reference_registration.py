"""Register a replacement reference from named corresponding drawing landmarks."""

import argparse
import json
from math import ceil, floor, fsum, hypot, isfinite, sqrt
from pathlib import Path

from PIL import Image

if __package__:
    from .analyze_reference import read_rgba, validate_box, validate_sample_scale
else:
    from analyze_reference import read_rgba, validate_box, validate_sample_scale


def read_point(point, size, label):
    if (
        not isinstance(point, (list, tuple))
        or len(point) != 2
        or any(type(number) not in (int, float) for number in point)
        or not all(0 <= number < bound for number, bound in zip(point, size))
    ):
        raise ValueError(f"{label} must be a pixel coordinate inside {size[0]} × {size[1]}")
    return tuple(point)


def landmark_footprint(points, canvas_size):
    def half_hull(ordered_points):
        hull = []
        for point in ordered_points:
            while len(hull) >= 2:
                ax, ay = hull[-2]
                bx, by = hull[-1]
                x, y = point
                if (bx - ax) * (y - ay) > (by - ay) * (x - ax):
                    break
                hull.pop()
            hull.append(point)
        return hull

    ordered = sorted(set(points))
    hull = half_hull(ordered)[:-1] + half_hull(reversed(ordered))[:-1]
    origin_x, origin_y = hull[0]
    area = fsum((x1 - origin_x) * (y2 - origin_y) - (x2 - origin_x) * (y1 - origin_y)
                for (x1, y1), (x2, y2) in zip(hull[1:], hull[2:])) / 2
    return {"hull_canvas_xy": hull, "area_canvas_px2": area,
            "canvas_area_fraction": area / (canvas_size[0] * canvas_size[1])}


def fit_registration(anchors, canvas_size, source_size, *, source_artwork_box=None, canvas_box=None):
    if canvas_box is None:
        canvas_box = [0, 0, *canvas_size]
    validate_box(canvas_box, "canvas_box", *canvas_size)
    if not isinstance(anchors, dict) or len(anchors) < 2:
        raise ValueError("Give at least two named landmarks")
    pairs = {}
    for name, anchor in anchors.items():
        if (
            not isinstance(name, str) or not name.strip()
            or not isinstance(anchor, dict) or anchor.keys() != {"canvas_xy", "source_xy"}
        ):
            raise ValueError(f"Landmark {name!r} needs a name, canvas_xy and source_xy")
        pairs[name] = (
            read_point(anchor["canvas_xy"], canvas_size, f"{name} canvas_xy"),
            read_point(anchor["source_xy"], source_size, f"{name} source_xy"),
        )
    canvas_points, source_points = zip(*pairs.values())
    cx, cy = (fsum(axis) / len(pairs) for axis in zip(*canvas_points))
    sx, sy = (fsum(axis) / len(pairs) for axis in zip(*source_points))
    offsets = [(x - cx, y - cy, u - sx, v - sy) for (x, y), (u, v) in pairs.values()]
    variance = fsum(x*x + y*y for x, y, _, _ in offsets)
    if variance == 0:
        raise ValueError("Canvas landmarks must occupy different positions")
    a = fsum(x*u + y*v for x, y, u, v in offsets) / variance
    b = fsum(x*v - y*u for x, y, u, v in offsets) / variance
    scale = hypot(a, b)
    if not isfinite(scale) or scale == 0:
        raise ValueError("The landmarks do not determine a usable source scale")
    tx, ty = sx - a*cx + b*cy, sy - b*cx - a*cy

    # Landmarks use pixel centers. Pillow samples the transform in edge coordinates.
    edge_x = tx + (1 - a + b) / 2
    edge_y = ty + (1 - a - b) / 2
    left, top, right, bottom = canvas_box
    edge_x += a*left - b*top
    edge_y += b*left + a*top
    width, height = right - left, bottom - top
    corners = ((0, 0), (width, 0), (width, height), (0, height))
    xs, ys = zip(*((a*x - b*y + edge_x, b*x + a*y + edge_y) for x, y in corners))
    tolerance = 1e-8
    box = (floor(min(xs) + tolerance), floor(min(ys) + tolerance),
           ceil(max(xs) - tolerance), ceil(max(ys) - tolerance))
    if not (0 <= box[0] < box[2] <= source_size[0] and 0 <= box[1] < box[3] <= source_size[1]):
        raise ValueError(f"The fitted canvas extends outside the source image: {box}")
    artwork = {}
    if source_artwork_box is not None:
        validate_box(source_artwork_box, "source_artwork_box", *source_size)
        panel = tuple(source_artwork_box)
        left, top, right, bottom = panel
        for name, (_, (x, y)) in pairs.items():
            if not (left <= x < right and top <= y < bottom):
                raise ValueError(f"Landmark {name!r} is outside the source artwork panel: {panel}")
        if not (left <= box[0] and top <= box[1] and box[2] <= right and box[3] <= bottom):
            raise ValueError(f"The fitted canvas extends outside the source artwork panel: {box} vs {panel}")
        artwork["source_artwork_box_xyxy"] = panel

    details = {}
    for name, ((x, y), (u, v)) in pairs.items():
        predicted = (a*x - b*y + tx, b*x + a*y + ty)
        details[name] = {
            "canvas_xy": (x, y), "source_xy": (u, v), "predicted_source_xy": predicted,
            "error_canvas_px": hypot(predicted[0] - u, predicted[1] - v) / scale,
        }
    rms = sqrt(fsum(point["error_canvas_px"]**2 for point in details.values()) / len(details))
    return (a, -b, edge_x, b, a, edge_y), {
        "canvas_center_to_source_center": ((a, -b, tx), (b, a, ty)),
        "canvas_box_xyxy": tuple(canvas_box),
        "native_box_xyxy": box,
        **artwork,
        "source_pixels_per_canvas_pixel": scale,
        "fitted_landmark_rms_canvas_px": rms,
        "landmark_footprint": landmark_footprint(canvas_points, canvas_size),
        "landmarks": details,
    }


def register_reference(source_path, canvas_path, anchors, out, *, sample_scale=1, source_artwork_box=None,
                       canvas_box=None):
    validate_sample_scale(sample_scale)
    source, source_info = read_rgba(source_path)
    canvas, canvas_info = read_rgba(canvas_path)
    transform, fit = fit_registration(anchors, canvas.size, source.size,
                                      source_artwork_box=source_artwork_box, canvas_box=canvas_box)
    native, aligned, report = (out / name for name in ("native.png", "aligned.png", "registration.json"))
    outputs = (native, aligned, report)
    if any(path.exists() or path.is_symlink() for path in outputs):
        raise FileExistsError("The registration output directory already contains registration files")
    out.mkdir(parents=True, exist_ok=True)
    native_image = source.crop(fit["native_box_xyxy"])
    left, top, _, _ = fit["native_box_xyxy"]
    translation = (1, 0, left, 0, 1, top)
    if sample_scale == 1 and all(abs(actual - expected) < 1e-8 for actual, expected in zip(transform, translation)):
        aligned_image = native_image
    else:
        a, b, tx, c, d, ty = transform
        sampling_source = source
        if panel := fit.get("source_artwork_box_xyxy"):
            # Bicubic resampling near the panel edge must read only artwork pixels.
            sampling_source = source.crop(panel)
            tx -= panel[0]
            ty -= panel[1]
        sample_transform = (a / sample_scale, b / sample_scale, tx, c / sample_scale, d / sample_scale, ty)
        x0, y0, x1, y1 = fit["canvas_box_xyxy"]
        sample_size = ((x1 - x0) * sample_scale, (y1 - y0) * sample_scale)
        aligned_image = sampling_source.transform(sample_size, Image.Transform.AFFINE, sample_transform,
                                                  Image.Resampling.BICUBIC)
    native_image.save(native)
    aligned_image.save(aligned)
    result = {
        "source": {**source_info, "size_px": source.size},
        "aligned_to": {**canvas_info, "size_px": canvas.size},
        "native": str(native), "aligned": str(aligned), "aligned_sample_scale": sample_scale, **fit,
    }
    report.write_text(json.dumps(result, ensure_ascii=False, allow_nan=False, indent=2) + "\n", encoding="utf-8")
    return {"report": str(report), **result}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("aligned_to", type=Path)
    parser.add_argument("--anchors", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--sample-scale", type=int, default=1)
    parser.add_argument("--source-artwork-box", type=int, nargs=4, metavar=("LEFT", "TOP", "RIGHT", "BOTTOM"))
    parser.add_argument("--canvas-box", type=int, nargs=4, metavar=("LEFT", "TOP", "RIGHT", "BOTTOM"))
    args = parser.parse_args()
    anchors = json.loads(args.anchors.read_text(encoding="utf-8-sig"))
    try:
        result = register_reference(args.source, args.aligned_to, anchors, args.out, sample_scale=args.sample_scale,
                                    source_artwork_box=args.source_artwork_box, canvas_box=args.canvas_box)
    except (ValueError, FileExistsError) as error:
        parser.error(str(error))
    print(result["report"])


if __name__ == "__main__":
    main()
