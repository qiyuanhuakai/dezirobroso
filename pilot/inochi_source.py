"""Compare an Inochi2D model's packaged textures to a frozen workbench revision."""

from dataclasses import replace
from io import BytesIO
import math
from pathlib import Path
from tempfile import TemporaryDirectory

from PIL import Image, ImageChops

from inochi_obs import model_bounds, stage_sampling


NO_TEXTURE = 0xFFFFFFFF


def check_creator_texture_resolution(document, details):
    """Check that Creator's atlas has enough pixels for each original part."""
    sizes = {}
    bounds = {part["node_id"]: part["texture_bounds_xywh"] for part in details["parts"]}
    for _, node in document.walk():
        if node["type"] != "Part":
            continue
        texture = node["textures"][0]
        if type(texture) is not int or not 0 <= texture < len(document.textures):
            raise ValueError("A Creator part has no valid color texture")
        if texture not in sizes:
            with Image.open(BytesIO(document.textures[texture].data)) as atlas:
                sizes[texture] = atlas.size
        uvs = node["mesh"]["uvs"]
        if len(uvs) != len(node["mesh"]["verts"]) or not all(math.isfinite(v) and 0 <= v <= 1 for v in uvs):
            raise ValueError("A Creator part has invalid texture coordinates")
        _, _, original_width, original_height = bounds[node["uuid"]]
        atlas_width, atlas_height = sizes[texture]
        u, v = uvs[::2], uvs[1::2]
        width = (max(u) - min(u)) * atlas_width
        height = (max(v) - min(v)) * atlas_height
        if width < original_width - 0.5 or height < original_height - 0.5:
            raise ValueError(f"Creator reduced texture resolution for {node['name']}. Export at 100% with a larger atlas.")


def compact_creator_atlases(document):
    """Trim unused atlas edges while keeping padding and the placement of its texels."""
    users = {}
    untouched = {document.meta.get("thumbnailId")}
    for _, node in document.walk():
        textures = node.get("textures", [])
        if not isinstance(textures, list):
            return []
        active = [index for index in textures if index != NO_TEXTURE]
        if node["type"] == "Part" and len(active) == 1 and textures[0] == active[0]:
            users.setdefault(active[0], []).append(node["mesh"])
        else:
            untouched.update(active)

    changes = []
    for index, meshes in users.items():
        if index in untouched or len(meshes) < 2:
            continue
        texture = document.textures[index]
        with Image.open(BytesIO(texture.data)) as image:
            if image.format not in ("PNG", "TGA"):
                continue
            width, height = image.size
            max_u = max(max(mesh["uvs"][::2]) for mesh in meshes)
            max_v = max(max(mesh["uvs"][1::2]) for mesh in meshes)
            # Keep the Creator gutter and align to blocks so nearby mip levels keep the same tile alignment.
            cropped_width = min(width, math.ceil((max_u * width + 16) / 64) * 64)
            cropped_height = min(height, math.ceil((max_v * height + 16) / 64) * 64)
            if (cropped_width, cropped_height) == image.size:
                continue
            # Retain painted pixels even outside the known mesh coverage.
            discarded = ((cropped_width, 0, width, height), (0, cropped_height, cropped_width, height))
            if any(channel.getbbox() for box in discarded for channel in image.crop(box).split()):
                continue
            cropped = image.crop((0, 0, cropped_width, cropped_height))
            output = BytesIO()
            options = {"compression": "tga_rle"} if image.format == "TGA" else {}
            cropped.save(output, format=image.format, **options)
        for mesh in meshes:
            uv = mesh["uvs"]
            # Remap the same texel coordinates onto the smaller canvas without resampling.
            mesh["uvs"] = [value * width / cropped_width if i % 2 == 0 else value * height / cropped_height
                           for i, value in enumerate(uv)]
        document.textures[index] = replace(texture, data=output.getvalue())
        changes.append({"index": index, "before_px": [width, height], "after_px": [cropped_width, cropped_height]})
    return changes


def compare_texture(source_path, encoded, bounds):
    x, y, width, height = bounds
    with Image.open(source_path) as source:
        cropped = source.convert("RGBA").crop((x, y, x + width, y + height))
    expected = Image.alpha_composite(Image.new("RGBA", cropped.size, (0, 0, 0, 255)), cropped)
    expected.putalpha(cropped.getchannel("A"))
    with Image.open(BytesIO(encoded)) as image:
        if image.format != "PNG" or image.size != expected.size:
            return {"status": "texture_size_or_format_mismatch", "expected_size": expected.size, "size": image.size}
        actual = image.convert("RGBA")
    channels = ImageChops.difference(expected, actual).split()
    diff = ImageChops.lighter(ImageChops.lighter(channels[0], channels[1]), ImageChops.lighter(channels[2], channels[3]))
    box = diff.getbbox()
    if box is None:
        return {"status": "matched", "differing_pixels": 0}
    return {"status": "pixel_mismatch", "differing_pixels": sum(diff.histogram()[1:]),
            "bounds_xyxy": [box[0] + x, box[1] + y, box[2] + x, box[3] + y]}


def check_model_source(run, project, manifest, document, scratch_root):
    revision = manifest["revision_id"]
    recorded_revision = manifest.get("revision")
    recorded_project = manifest.get("project_id")
    mapping = run("inspect", "-scope", "motion", "-rev", revision, project)
    if (not recorded_revision or not recorded_project or mapping.get("revision") != recorded_revision
            or mapping.get("project_id") != recorded_project):
        raise ValueError("The bundle was exported from a different project or revision")
    enabled = [part for part in mapping["motion_parts"] if part["export_enabled"]]
    details = manifest["model_details"]
    scale, _ = stage_sampling(details)
    parts = details["parts"]
    if [part["id"] for part in enabled] != [part["part_id"] for part in parts]:
        raise ValueError("The model's part order does not match the saved motion mapping")
    model_bounds(document, details)
    nodes = {node["uuid"]: node for _, node in document.walk() if node["type"] == "Part"}
    if len(nodes) != len(parts) or len(document.textures) != len(parts):
        raise ValueError("The model needs one texture and one part node for each enabled motion part")

    destinations = {part["part_id"]: part["node_id"] for part in parts}
    observations = []
    with TemporaryDirectory(dir=scratch_root) as temporary:
        for index, (source, part) in enumerate(zip(enabled, parts)):
            key = source["id"]
            node = nodes[destinations[key]]
            clip = source.get("dynamic_clip")
            masks = [{"source": destinations[clip["target_part_id"]], "mode": "Mask"}] if clip else []
            if node.get("masks", []) != masks or clip != part.get("dynamic_clip"):
                raise ValueError(f"The model's mask binding does not match motion part {key}")
            if (node["enabled"] is not True or node["name"] != source["name"] or node["zsort"] != -index
                    or node["textures"][0] != index):
                raise ValueError(f"The model's texture registration does not match motion part {key}")
            png = Path(temporary) / "source.png"
            output = run("export", "-format", "png", "-motion-part", key, "-scale", scale, "-rev", revision,
                         "-out", png, project)
            if output.get("project_id") != recorded_project or output.get("revision") != recorded_revision:
                raise ValueError("The project changed while checking the model textures")
            bounds = part["texture_bounds_xywh"]
            native = output["motion_part"]
            if (native["texture_bounds_xywh"] != bounds or native["canvas_px"] != details["canvas_px"]
                    or native.get("dynamic_clip") != clip):
                raise ValueError(f"The model's texture bounds do not match motion part {key}")
            result = compare_texture(png, document.textures[index].data, bounds)
            png.unlink()
            observations.append({"part_id": key, "name": source["name"], "mask": clip, **result})
    return {
        "status": "passed" if all(item["status"] == "matched" for item in observations) else "texture_mismatch",
        "project_id": recorded_project, "revision": recorded_revision, "model_sha256": manifest["model_sha256"],
        "verified_texture_count": sum(item["status"] == "matched" for item in observations),
        "verified_mask_count": sum(item["mask"] is not None for item in observations), "parts": observations,
    }
