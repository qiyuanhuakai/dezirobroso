"""Build an aligned diagnostic mask from a layer in a flat drawing ORA."""

import argparse
import hashlib
import io
import json
from pathlib import Path
from xml.etree import ElementTree
from zipfile import BadZipFile, ZipFile

from PIL import Image, ImageChops, ImageFilter


def layer_support(archive, layer, size):
    source = layer.get("src")
    if not source:
        raise ValueError("ORA layer has no image source")
    with Image.open(io.BytesIO(archive.read(source))) as image:
        alpha = image.convert("RGBA").getchannel("A")
    full = Image.new("L", size)
    full.paste(alpha, (int(layer.get("x", "0")), int(layer.get("y", "0"))))
    return full.point([0] + [255] * 255)


def visible(layer):
    opacity = float(layer.get("opacity", "1"))
    if not 0 <= opacity <= 1:
        raise ValueError("ORA layer opacity must be between zero and one")
    return layer.get("visibility", "visible") == "visible" and opacity > 0


def build_mask(source, layer_name, search_margin, occlusion_margin):
    data = source.read_bytes()
    with ZipFile(io.BytesIO(data)) as archive:
        root = ElementTree.fromstring(archive.read("stack.xml"))
        stack = root.find("stack")
        if root.tag != "image" or stack is None or any(item.tag != "layer" for item in stack):
            raise ValueError("focus masks require a flat ORA layer stack")
        size = (int(root.get("w", "0")), int(root.get("h", "0")))
        if min(size) <= 0:
            raise ValueError("ORA canvas dimensions must be positive")
        matches = [index for index, layer in enumerate(stack) if layer.get("name") == layer_name]
        if len(matches) != 1:
            raise ValueError(f"expected one layer named {layer_name!r}, found {len(matches)}")
        index = matches[0]
        selected = stack[index]
        if not visible(selected):
            raise ValueError(f"layer {layer_name!r} is hidden or has zero opacity")
        above = [layer for layer in list(stack)[:index] if visible(layer)]
        if any(layer.get("composite-op", "svg:src-over") != "svg:src-over" for layer in [selected, *above]):
            raise ValueError("focus masks require normal compositing in the selected and overlying layers")
        support = layer_support(archive, selected, size)
        if not support.getbbox():
            raise ValueError(f"layer {layer_name!r} has no visible canvas support")
        occlusion = Image.new("L", size)
        for layer in above:
            occlusion = ImageChops.lighter(occlusion, layer_support(archive, layer, size))
    mask = ImageChops.subtract(
        support.filter(ImageFilter.MaxFilter(2 * search_margin + 1)),
        occlusion.filter(ImageFilter.MaxFilter(2 * occlusion_margin + 1)),
    )
    if not mask.getbbox():
        raise ValueError(f"layer {layer_name!r} has no selected pixels after subtracting occlusion")
    return mask, {
        "format": "dezirobroso-ora-focus-mask-v1",
        "source_ora": {"path": str(source), "sha256": hashlib.sha256(data).hexdigest()},
        "canvas_size": size,
        "layer": {"name": layer_name, "source": selected.get("src")},
        "excluded_higher_layers": [layer.get("name") for layer in above],
        "search_margin_pixels": search_margin,
        "occlusion_margin_pixels": occlusion_margin,
        "selected_pixels": mask.histogram()[255],
        "selected_bounds_xyxy": mask.getbbox(),
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("ora", type=Path)
    parser.add_argument("--layer", required=True, help="exact drawing layer name")
    parser.add_argument("--out", required=True, type=Path, help="output grayscale PNG")
    parser.add_argument("--search-margin", type=int, default=0)
    parser.add_argument("--occlusion-margin", type=int, default=0)
    args = parser.parse_args()
    if not all(0 <= margin <= 64 for margin in (args.search_margin, args.occlusion_margin)):
        parser.error("margins must be between 0 and 64 pixels")
    receipt = args.out.with_suffix(".json")
    if args.out.suffix.lower() != ".png" or args.ora.resolve() in (args.out.resolve(), receipt.resolve()):
        parser.error("output must be a PNG and both output paths must be distinct from the input")
    if args.out.resolve() == receipt.resolve():
        parser.error("mask and receipt must use distinct output paths")
    try:
        mask, report = build_mask(args.ora, args.layer, args.search_margin, args.occlusion_margin)
        args.out.parent.mkdir(parents=True, exist_ok=True)
        mask.save(args.out, format="PNG")
        report["mask"] = {"path": str(args.out), "sha256": hashlib.sha256(args.out.read_bytes()).hexdigest()}
        receipt.write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    except (OSError, ValueError, KeyError, BadZipFile, ElementTree.ParseError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
