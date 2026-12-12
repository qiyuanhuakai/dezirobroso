import argparse
import hashlib
import io
import json
import subprocess
import tempfile
import xml.etree.ElementTree as ET
from pathlib import Path
from zipfile import ZIP_STORED, ZipFile

from PIL import Image, ImageChops


def require(condition, message):
    if not condition:
        raise ValueError(message)


def read_png(archive, name):
    with Image.open(io.BytesIO(archive.read(name))) as image:
        require(image.format == "PNG" and image.info.get("srgb") == 0, f"invalid PNG profile: {name}")
        return image.convert("RGBA")


def check(bundle):
    source = bundle / "04-project.json"
    project = json.loads(source.read_text(encoding="utf-8"))
    rev = next(rev for rev in project["revisions"] if rev["id"] == project["current"])
    layers = [layer for layer in reversed(rev["layers"]) if not layer.get("reference_only")]
    size = (rev["width"], rev["height"])
    ora = bundle / "04-final.ora"
    with ZipFile(ora) as archive, tempfile.TemporaryDirectory() as temp:
        first = archive.infolist()[0]
        require(first.filename == "mimetype" and first.compress_type == ZIP_STORED, "mimetype must be first and stored")
        require(archive.read(first) == b"image/openraster", "invalid mimetype payload")
        root = ET.fromstring(archive.read("stack.xml"))
        stack = root.find("stack")
        require(root.tag == "image" and (int(root.get("w")), int(root.get("h"))) == size, "canvas size drift")
        require(stack is not None and not stack.attrib, "root stack must omit group attributes")
        require([item.get("name") for item in stack] == [layer["name"] for layer in layers], "layer names or order drift")
        rebuilt = Image.new("RGBA", size)
        report_layers = []
        for item, layer in reversed(list(zip(stack, layers))):
            name = item.get("src")
            require(item.get("composite-op") == "svg:src-over", f"unexpected composite operation: {name}")
            require(float(item.get("opacity")) == 1 and item.get("visibility") == "visible", f"layer metadata drift: {name}")
            raw = read_png(archive, name)
            x, y = int(item.get("x", "0")), int(item.get("y", "0"))
            full = Image.new("RGBA", size)
            full.paste(raw, (x, y))
            expected_file = Path(temp) / f"reference-{len(report_layers)}.png"
            subprocess.run([bundle / "dezirobroso.exe", "render", "-layer", layer["id"], source, expected_file], check=True)
            with Image.open(expected_file) as expected:
                require(full.tobytes() == expected.convert("RGBA").tobytes(), f"layer pixel or offset drift: {name}")
            rebuilt = Image.alpha_composite(rebuilt, full)
            report_layers.append({"id": layer["id"], "name": layer["name"], "xywh": [x, y, *raw.size]})

        merged = read_png(archive, "mergedimage.png")
        require(archive.read("mergedimage.png") == (bundle / "04-final.png").read_bytes(), "merged PNG drift")
        thumb = read_png(archive, "Thumbnails/thumbnail.png")
        require(max(thumb.size) == min(256, max(size)), "invalid thumbnail dimensions")
        visible_delta = {}
        for label, color in (("black", "black"), ("white", "white"), ("magenta", "magenta")):
            background = Image.new("RGBA", size, color)
            restored = Image.alpha_composite(background, rebuilt).convert("RGB")
            target = Image.alpha_composite(background, merged).convert("RGB")
            diff = ImageChops.difference(restored, target)
            data = diff.tobytes()
            visible_delta[label] = {
                "changed_pixels": sum(any(data[i:i + 3]) for i in range(0, len(data), 3)),
                "max_channel_delta_8bit": max(high for _, high in diff.getextrema()),
            }
        return {
            "sha256": hashlib.sha256(ora.read_bytes()).hexdigest(),
            "canvas": list(size),
            "thumbnail": list(thumb.size),
            "layers_top_to_bottom": list(reversed(report_layers)),
            "layer_png_pixels_and_offsets_match": True,
            "merged_png_bytes_match": True,
            "recomposited_layers_delta": visible_delta,
        }


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("bundle", type=Path)
    args = parser.parse_args()
    bundle_path = args.bundle.resolve()
    report = check(bundle_path)
    (bundle_path / "04-ora-readback.json").write_text(
        json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
    )
