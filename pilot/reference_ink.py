"""Extract an editable tonal underpainting and regional contour layers from an aligned reference."""

from pathlib import Path
import argparse
from io import BytesIO
import json
import math

from PIL import Image, ImageDraw, ImageFilter, ImageOps


def read_reference(data):
    with Image.open(BytesIO(data)) as raw:
        if raw.width * raw.height > 1_000_000 or max(raw.size) > 4096:
            raise ValueError("Reference ink extraction supports up to one million pixels and a 4096-pixel side")
        image = ImageOps.exif_transpose(raw).convert("RGBA")
    if image.getchannel("A").getextrema() != (255, 255):
        raise ValueError("Flatten the image on the intended paper color before extracting ink")
    return image.convert("RGB")


def read_regions(image, guides, np):
    title = guides.get("title")
    regions = guides.get("regions")
    if not isinstance(title, str) or not title.strip() or not isinstance(regions, list) or len(regions) > 12:
        raise ValueError("The ink guide needs a title and up to twelve named regions")
    left = np.ones((image.height, image.width), dtype=bool)
    selected = {}
    for region in regions:
        if not isinstance(region, dict):
            raise ValueError("Each ink-guidance region needs a name and polygon_xy")
        name, outline = region.get("name"), region.get("polygon_xy")
        if not isinstance(name, str) or not name.strip() or name in selected or name == "余区":
            raise ValueError("Ink-guidance regions need unique names")
        if not isinstance(outline, list) or not 3 <= len(outline) <= 256 or any(
            not isinstance(point, list) or len(point) != 2
            or any(type(value) not in (int, float) or not math.isfinite(value) for value in point)
            or not (0 <= point[0] <= image.width and 0 <= point[1] <= image.height)
            for point in outline
        ):
            raise ValueError(f"Invalid polygon for the ink-guidance region {name!r}")
        mask = Image.new("1", image.size)
        ImageDraw.Draw(mask).polygon([tuple(point) for point in outline], fill=1)
        selected[name] = np.asarray(mask, dtype=bool) & left
        if not selected[name].any():
            raise ValueError(f"The ink-guidance region {name!r} selects no new pixels")
        left &= ~selected[name]
    if left.any():
        selected["余区"] = left
    return title, selected


def outline_mask(mask, tolerance, minimum_area, np, measure):
    parts = []
    padded = np.pad(mask, 1)
    def coordinate(value):
        return str(int(value)) if value.is_integer() else f"{value:.1f}"

    for line in measure.find_contours(padded, 0.5):
        y, x = line[:, 0], line[:, 1]
        area = abs(np.sum(x[:-1] * y[1:] - x[1:] * y[:-1])) / 2
        if area < minimum_area:
            continue
        points = measure.approximate_polygon(line, tolerance=tolerance)[:-1] - .5
        if len(points) >= 3:
            parts.append("M " + " L ".join(f"{coordinate(x)} {coordinate(y)}" for y, x in points) + " Z")
    return " ".join(parts)


def compile_reference_ink(image, guides):
    try:
        import numpy as np
        from skimage import measure
    except ModuleNotFoundError as error:
        if error.name not in ("numpy", "skimage"):
            raise
        raise RuntimeError("Install numpy and scikit-image to extract reference ink") from error

    if not isinstance(guides, dict):
        raise ValueError("Expected a JSON object for the ink guide")
    title, regions = read_regions(image, guides, np)
    detail_boost = guides.get("detail_contrast_boost", .18)
    if type(detail_boost) not in (int, float) or not 0 <= detail_boost <= .5:
        raise ValueError("Fine-detail contrast boost must be between 0 and 0.5")
    luminance = image.convert("L")
    pigment = np.asarray(image)
    values = np.asarray(luminance)
    limits = np.percentile(values, [.5, 99.5])
    quantiles = np.linspace(*limits, 21)
    edges = (quantiles[1:] + quantiles[:-1]) / 2
    fine_contrast = values.astype(np.float32) - np.asarray(luminance.filter(ImageFilter.GaussianBlur(1)))
    # Offset some of the contrast lost when the vector renderer antialiases a one-pixel contour.
    fine = np.digitize(values + detail_boost * fine_contrast, edges)
    coarse = np.digitize(np.asarray(luminance.filter(ImageFilter.GaussianBlur(4))), edges)
    coarse = np.minimum(20, (coarse + 2) // 4 * 4)
    palette = []
    for value in quantiles:
        distances = np.abs(values.astype(float) - value)
        near = distances <= max(2, distances.min())
        rgb = np.rint(np.median(pigment[near], axis=0)).astype(int)
        palette.append("#" + "".join(f"{channel:02x}" for channel in rgb))

    def mark(layer, index, path):
        return {"id": f"{layer}-{index:02d}", "stage": "base", "color": palette[index], "path": path}

    # These polygons carry the broad tonal organization of the painting.
    paper_id = "value-wash"
    base = int(np.bincount(coarse.ravel()).argmax())
    wash = [mark(paper_id, base, f"M 0 0 L {image.width} 0 L {image.width} {image.height} L 0 {image.height} Z")]
    for index in (0, 4, 8, 12, 16, 20):
        if index == base:
            continue
        path = outline_mask(coarse == index, .75, 7, np, measure)
        if path:
            wash.append(mark(paper_id, index, path))
    layers = [{"id": paper_id, "name": "墨色底子", "marks": wash}]
    # Preserve coherent bands around the selected forms. Each mask remains editable in the workbench.
    for region_index, (name, mask) in enumerate(regions.items(), 1):
        layer = f"reference-ink-{region_index}"
        for polarity, order in (("ink", range(19, -1, -1)), ("highlights", range(1, 21))):
            marks = []
            for index in order:
                if polarity == "ink":
                    active = mask & (fine <= index) & (coarse > index)
                else:
                    active = mask & (fine >= index) & (coarse < index)
                path = outline_mask(active, .24, .45, np, measure)
                if path:
                    marks.append(mark(f"{layer}-{polarity}", index, path))
            if marks:
                label = "深色线纹" if polarity == "ink" else "浅色纹理"
                layers.append({"id": f"{layer}-{polarity}", "name": f"{name} · {label}", "marks": marks})
    return {
        "format": "dezirobroso-plan-p0b-v1", "canvas": list(image.size), "layers": layers,
        "brief": {"title": title, "prompt": "从参考局部提取墨色底子、深色线纹和浅色纹理，保留分区编辑。", "anchors": {}},
        "shapes": {},
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", type=Path)
    parser.add_argument("guides", type=Path)
    parser.add_argument("plan", type=Path)
    args = parser.parse_args()
    guides = json.loads(args.guides.read_text(encoding="utf-8-sig"))
    plan = compile_reference_ink(read_reference(args.reference.read_bytes()), guides)
    with args.plan.open("x", encoding="utf-8") as target:
        target.write(json.dumps(plan, ensure_ascii=False, indent=2) + "\n")


if __name__ == "__main__":
    main()
