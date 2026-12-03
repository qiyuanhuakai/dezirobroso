"""Export editable pixel cels or a timed sprite sheet from saved poses."""

import argparse
from dataclasses import dataclass
import hashlib
import json
from pathlib import Path
import struct
import tempfile
import zlib

from PIL import Image, ImageChops

from pixel_art import read_pixel_layers, validate_size


FORMAT = "dezirobroso-pixel-animation-v1"


@dataclass(frozen=True)
class Frame:
    cels: tuple
    duration_ms: int


@dataclass(frozen=True)
class Tag:
    name: str
    start: int
    end: int
    loop: bool


@dataclass(frozen=True)
class Animation:
    size: tuple
    layers: tuple
    frames: tuple
    tags: tuple


def valid_name(value):
    return isinstance(value, str) and bool(value.strip()) and len(value.encode("utf-8")) <= 255


def read_cel(folder, relative, size):
    if not isinstance(relative, str) or Path(relative).is_absolute():
        raise ValueError("Each cel needs a PNG path relative to the timeline")
    path = (folder / relative).resolve()
    if not path.is_relative_to(folder):
        raise ValueError("Cel paths must stay in the timeline folder")
    with Image.open(path) as source:
        if source.format != "PNG" or source.size != size or getattr(source, "n_frames", 1) != 1:
            raise ValueError(f"{relative} must be one PNG matching the pixel canvas")
        cel = source.convert("RGBA")
    if any(cel.getchannel("A").histogram()[1:255]):
        raise ValueError(f"{relative} contains partially transparent cells")
    return cel


def timeline_frames(poses, actions):
    if not isinstance(poses, dict) or not 1 <= len(poses) <= 256:
        raise ValueError("Supply between one and 256 named poses")
    if not isinstance(actions, list) or not actions:
        raise ValueError("Supply at least one named action")
    frames, tags = [], []
    used_tags = set()
    for action in actions:
        if not isinstance(action, dict):
            raise ValueError("Each action needs a name and frames")
        name, steps, loop = action.get("name"), action.get("frames"), action.get("loop", True)
        if not valid_name(name) or name in used_tags or type(loop) is not bool or not isinstance(steps, list) or not steps:
            raise ValueError("Each action needs a unique name, a loop flag and at least one frame")
        if len(frames) + len(steps) > 512:
            raise ValueError("Export up to 512 frames per animation")
        start = len(frames)
        for step in steps:
            if not isinstance(step, dict):
                raise ValueError("Each frame needs a pose and duration_ms")
            pose, duration = step.get("pose"), step.get("duration_ms")
            if not isinstance(pose, str) or pose not in poses or type(duration) is not int or not 1 <= duration <= 65535:
                raise ValueError("Use an existing pose and a duration from 1 to 65535 milliseconds")
            frames.append((pose, duration))
        tags.append(Tag(name, start, len(frames) - 1, loop))
        used_tags.add(name)
    return frames, tags


def read_animation(path):
    data = json.loads(path.read_text(encoding="utf-8-sig"))
    if not isinstance(data, dict) or data.get("format") != FORMAT:
        raise ValueError(f"Expected a {FORMAT} timeline")
    size, layers, poses, actions = (data.get(key) for key in ("size", "layers", "poses", "actions"))
    if not isinstance(size, list) or len(size) != 2 or any(type(v) is not int for v in size):
        raise ValueError("Set the pixel canvas width and height")
    validate_size(*size, 1)
    if (not isinstance(layers, list) or not 1 <= len(layers) <= 16
            or not all(map(valid_name, layers)) or len(set(layers)) != len(layers)):
        raise ValueError("Supply one to sixteen distinct layer names in back-to-front order")
    frames, tags = timeline_frames(poses, actions)
    folder, dimensions = path.resolve().parent, tuple(size)
    cache = {}

    def pose_cels(name):
        if name not in cache:
            sources = poses[name]
            if not isinstance(sources, dict) or sources.keys() - set(layers):
                raise ValueError(f"Pose {name} must reference named layers")
            cache[name] = tuple(read_cel(folder, sources[layer], dimensions) if layer in sources else None
                                for layer in layers)
            check_contacts(data.get("contacts", []), layers, cache[name], name)
        return cache[name]

    return Animation(dimensions, tuple(layers), tuple(Frame(pose_cels(name), ms) for name, ms in frames), tuple(tags))


def check_contacts(rules, layers, cels, pose):
    if not isinstance(rules, list):
        raise ValueError("contacts must be a list")
    for rule in rules:
        if not isinstance(rule, dict):
            raise ValueError("Invalid contact rule")
        part, joint, minimum = (rule.get(k) for k in ("part", "joint", "min_visible"))
        if (part not in layers or joint not in layers or part == joint
                or type(minimum) is not int or minimum < 1):
            raise ValueError("Contact needs two distinct layers and a positive min_visible")
        index = layers.index(part)
        a, b = cels[index], cels[layers.index(joint)]
        if a is None or b is None or not ImageChops.multiply(a.getchannel("A"), b.getchannel("A")).getbbox():
            raise ValueError(f"{pose}: {part} disconnected from {joint}")
        visible = a.getchannel("A")
        for above in cels[index + 1:]:
            if above is not None:
                visible = ImageChops.subtract(visible, above.getchannel("A"))
        if visible.histogram()[255] < minimum:
            raise ValueError(f"{pose}: {part} needs at least {minimum} visible pixels")


def pixel_layer_image(layer, size):
    cel = Image.new("RGBA", size)
    cel.putdata([(*bytes.fromhex(color[1:]), 255) if color else (0, 0, 0, 0)
                 for row in layer.cells for color in row])
    return cel


def animation_from_plan(plan):
    _, layers = read_pixel_layers(plan)
    size = len(layers[0].cells[0]), len(layers[0].cells)
    cels = tuple(pixel_layer_image(layer, size) for layer in layers)
    return Animation(size, tuple(layer.name for layer in layers), (Frame(cels, 100),), ())


def assemble_project_timeline(directory, poses, actions, read_pose):
    """Save independent cels and exact source revision receipts for the action list."""
    frames, tags = timeline_frames(poses, actions)
    if not all(map(valid_name, poses)):
        raise ValueError("Each pose needs a valid name")
    canonical = None
    cels, receipts, pose_files = {}, {}, {}
    with tempfile.TemporaryDirectory(dir=directory) as temporary:
        staged = Path(temporary) / "animation"
        (staged / "cels").mkdir(parents=True)
        for name, source in poses.items():
            plan, identity = read_pose(source)
            animation = animation_from_plan(plan)
            structure = (animation.size, animation.layers)
            if canonical is None:
                if not all(map(valid_name, animation.layers)):
                    raise ValueError("Pixel-animation layer names must be nonblank and at most 255 UTF-8 bytes")
                canonical = structure
            if structure != canonical:
                raise ValueError(f"Pose {name!r} needs the same native grid and drawing layers in the same order")
            receipts[name] = identity
            paths = {}
            for layer, cel in zip(animation.layers, animation.frames[0].cels):
                if cel.getbbox() is None:
                    continue
                digest = hashlib.sha256(cel.tobytes()).hexdigest()
                if digest not in cels:
                    path = f"cels/{digest}.png"
                    cel.save(staged / path)
                    cels[digest] = path
                paths[layer] = cels[digest]
            pose_files[name] = paths
        size, layers = canonical
        timeline = {"format": FORMAT, "size": size, "layers": layers, "poses": pose_files, "actions": actions}
        for name, data in (("timeline.json", timeline), ("source-revisions.json", receipts)):
            (staged / name).write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
        published = directory / staged.name
        staged.rename(published)
    return {"timeline": str(published / "timeline.json"), "source_revisions": str(published / "source-revisions.json"),
            "size": size, "layers": layers, "poses": len(pose_files), "frames": len(frames), "unique_cels": len(cels),
            "actions": [{"name": tag.name, "from": tag.start, "to": tag.end, "loop": tag.loop} for tag in tags]}


def ase_string(value):
    string = value.encode("utf-8")
    return struct.pack("<H", len(string)) + string


def chunk(kind, payload):
    return struct.pack("<IH", len(payload) + 6, kind) + payload


def cel_chunk(index, cel):
    box = cel.getbbox()
    if box is None:
        return b""
    cropped = cel.crop(box)
    header = struct.pack("<HhhBH7xHH", index, *box[:2], 255, 2, *cropped.size)
    return chunk(0x2005, header + zlib.compress(cropped.tobytes()))


def aseprite_bytes(animation):
    layers = [chunk(0x2004, struct.pack("<6HB3x", 3, 0, 0, 0, 0, 0, 255) + ase_string(name))
              for name in animation.layers]
    if animation.tags:
        tags = [struct.pack("<HHBH10x", tag.start, tag.end, 0, 0 if tag.loop else 1) + ase_string(tag.name)
                for tag in animation.tags]
        layers.append(chunk(0x2018, struct.pack("<H8x", len(tags)) + b"".join(tags)))
    frames = []
    for i, frame in enumerate(animation.frames):
        chunks = list(layers) if i == 0 else []
        chunks.extend(cel_chunk(j, cel) for j, cel in enumerate(frame.cels) if cel is not None)
        chunks = [item for item in chunks if item]
        body = b"".join(chunks)
        frames.append(struct.pack("<IHHH2xI", len(body) + 16, 0xF1FA, len(chunks), frame.duration_ms, 0) + body)
    body = b"".join(frames)
    # RGBA8, layer opacity enabled, one-to-one pixel aspect ratio.
    header = struct.pack("<I5HIH14xBB92x", len(body) + 128, 0xA5E0, len(frames),
                         *animation.size, 32, 1, animation.frames[0].duration_ms, 1, 1)
    return header + body


def compose_frame(frame, size):
    image = Image.new("RGBA", size)
    for cel in frame.cels:
        if cel is not None:
            image.alpha_composite(cel)
    return image


def sprite_sheet(animation, directory):
    width, height = animation.size
    columns = min(8, len(animation.frames))
    rows = (len(animation.frames) + columns - 1) // columns
    image = Image.new("RGBA", (width * columns, height * rows))
    sprite_size = {"w": width, "h": height}
    frames = []
    for i, frame in enumerate(animation.frames):
        x, y = i % columns * width, i // columns * height
        image.paste(compose_frame(frame, animation.size), (x, y))
        frames.append({"filename": f"frame-{i:03d}", "frame": {"x": x, "y": y, **sprite_size},
                       "rotated": False, "trimmed": False, "spriteSourceSize": {"x": 0, "y": 0, **sprite_size},
                       "sourceSize": sprite_size, "duration": frame.duration_ms})
    png, data = directory / "sprite.png", directory / "sprite.json"
    image.save(png)
    tags = [{"name": tag.name, "from": tag.start, "to": tag.end, "direction": "forward", "loop": tag.loop}
            for tag in animation.tags]
    doc = {"frames": frames, "meta": {"app": "dezirobroso", "image": png.name, "format": "RGBA8888",
                                     "size": {"w": image.width, "h": image.height}, "scale": "1", "frameTags": tags}}
    data.write_text(json.dumps(doc, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    return {"image": str(png), "metadata": str(data)}


def export_animation(animation, directory, format):
    directory.mkdir(parents=True, exist_ok=True)
    if format == "aseprite":
        file = directory / "sprite.aseprite"
        file.write_bytes(aseprite_bytes(animation))
        paths = {"file": str(file)}
    elif format == "spritesheet":
        paths = sprite_sheet(animation, directory)
    else:
        raise ValueError("Choose aseprite or spritesheet")
    return {**paths, "size": animation.size, "frames": len(animation.frames), "layers": animation.layers,
            "actions": [{"name": tag.name, "from": tag.start, "to": tag.end, "loop": tag.loop}
                        for tag in animation.tags]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path, help="Pixel timeline JSON or a saved pixel plan JSON")
    parser.add_argument("--format", choices=("aseprite", "spritesheet"), default="aseprite")
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    document = json.loads(args.source.read_text(encoding="utf-8-sig"))
    animation = (read_animation(args.source) if isinstance(document, dict) and document.get("format") == FORMAT
                 else animation_from_plan(document))
    print(json.dumps(export_animation(animation, args.out, args.format), ensure_ascii=False))


if __name__ == "__main__":
    main()
