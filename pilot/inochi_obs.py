"""Make an OBS scene collection for a workbench Inochi2D export."""

import math
from uuid import NAMESPACE_URL, uuid5


OBS_33_0_1 = (33 << 24) | 1


def stage_sampling(details):
    scale, zoom = details.get("raster_scale", 1), details.get("stage_zoom", 1)
    if type(scale) is not int or not 1 <= scale <= 4 or type(zoom) is not int or zoom not in (1, 2):
        raise ValueError("The model has invalid raster scale or stage zoom")
    return scale, zoom


def capture_sizes(manifest, session_size, obs_size):
    """Resolve explicit, saved, or export-derived capture dimensions in that order."""
    details = manifest["model_details"]
    scale, zoom = stage_sampling(details)
    high_resolution = scale > 1 or zoom > 1
    defaults = manifest.get("obs_scene", {})
    if session_size is None:
        session_size = defaults.get("session_size")
        if session_size is None:
            session_size = (1000, 940)
            if high_resolution:
                # Session 0.8 starts at 50% camera zoom. Keep the centered canvas and
                # 64 pixels on each side in view so rig movements have room.
                session_size = tuple(max(minimum, math.ceil(pixels * zoom / 2) + 128)
                                     for minimum, pixels in zip(session_size, details["canvas_px"]))
    if obs_size is None:
        obs_size = defaults.get("obs_size", (2560, 1440) if high_resolution else (1280, 720))
    return session_size, obs_size


def model_bounds(puppet, details):
    """Check the exported part rectangles against the meshes in the model."""
    width, height = details["canvas_px"]
    parts = {part["node_id"]: part["texture_bounds_xywh"] for part in details["parts"]}
    if not (width > 0 and height > 0 and parts):
        raise ValueError("The model has no framing bounds")
    _, zoom = stage_sampling(details)
    root = puppet.root
    if zoom != 1:
        children = root.get("children", [])
        if (root["type"] != "Node" or root.get("enabled") is not True or len(children) != 1
                or root["transform"] != {"trans": [0, 0, 0], "rot": [0, 0, 0], "scale": [zoom, zoom]}):
            raise ValueError("The embedded model does not match the stage zoom in the manifest")
        root = children[0]
    pending = [(root, width / 2, height / 2)]
    bounds = []
    while pending:
        node, x, y = pending.pop()
        transform = node["transform"]
        if transform["rot"] != [0, 0, 0] or transform["scale"] != [1, 1]:
            raise ValueError("OBS framing expects the workbench's neutral mesh layout")
        dx, dy, _ = transform["trans"]
        x, y = x + dx, y + dy
        pending.extend((child, x, y) for child in node.get("children", []))
        if node["type"] != "Part":
            continue
        vertices = node["mesh"]["verts"]
        xs, ys = vertices[::2], vertices[1::2]
        rectangle = (x + min(xs), y + min(ys), max(xs) - min(xs), max(ys) - min(ys))
        expected = parts.pop(node["uuid"], None)
        if not expected or not all(math.isclose(a, b, abs_tol=1e-5) for a, b in zip(rectangle, expected)):
            raise ValueError("The manifest part bounds do not match the embedded model")
        bounds.append(rectangle)
    if parts or not bounds:
        raise ValueError("The manifest and model contain different parts")
    left = min(x for x, _, _, _ in bounds)
    top = min(y for _, y, _, _ in bounds)
    right = max(x + w for x, _, w, _ in bounds)
    bottom = max(y + h for _, y, _, h in bounds)
    return left, top, right, bottom


def restore_creator_stage(original, edited, details):
    """Restore the neutralized workbench stage on a Creator export with the same framing."""
    model_bounds(original, details)
    _, zoom = stage_sampling(details)
    if zoom == 1:
        model_bounds(edited, details)
        return False

    root = edited.root
    original_root = original.root
    if (
        not root or root.get("uuid") != original_root["uuid"]
        or [child.get("uuid") for child in root.get("children", [])]
        != [child["uuid"] for child in original_root["children"]]
    ):
        raise ValueError("The Creator export does not have the source bundle's stage")

    source_transform = original_root["transform"]
    current = root.get("transform")
    reset_transform = {"trans": [0, 0, 0], "rot": [0, 0, 0], "scale": [1, 1]}
    if current not in (source_transform, reset_transform):
        raise ValueError("The Creator stage has a different transform")

    root["transform"] = dict(source_transform)
    try:
        model_bounds(edited, details)
    except (KeyError, TypeError, ValueError):
        root["transform"] = current
        raise
    return current != source_transform


def frame_placement(bounds, crop, output, full_body=False):
    left, top, right, bottom = bounds
    width, height = output
    margin = min(width, height) * (32 / 720)
    if full_body:
        scale = min((width - 2 * margin) / (right - left), (height - 2 * margin) / (bottom - top))
        headroom = (height - (bottom - top) * scale) / 2
    else:
        headroom = height * (29 / 720)
        scale = (height - headroom) / (crop - top)
    return {"x": width / 2 - (left + right) * scale / 2, "y": headroom - top * scale, "scale": scale}


def build_collection(manifest, bounds, waist_y, session_size, output, name=None, sender="Inochi Session"):
    if len(session_size) != 2 or len(output) != 2 or any(
        type(value) is not int or not 240 <= value <= 8192 for value in (*session_size, *output)
    ):
        raise ValueError("Session and OBS dimensions must be between 240 and 8192 pixels")
    if not isinstance(sender, str) or not sender.strip():
        raise ValueError("A Spout sender name is required")
    if name is not None and (not isinstance(name, str) or not name.strip()):
        raise ValueError("The OBS scene collection name cannot be blank")
    details = manifest["model_details"]
    artwork_width, artwork_height = details["canvas_px"]
    scale, zoom = stage_sampling(details)
    sw, sh = session_size
    ow, oh = output
    left, top, right, bottom = bounds
    if type(waist_y) is not int or not top + scale < waist_y * scale < bottom - scale:
        raise ValueError("The waist cut must be inside the artwork's visible bounds")
    # Inochi Session 0.8 opens a model centered at a camera zoom of 0.5.
    sampling = .5 * zoom
    source_x, source_y = (sw - artwork_width * sampling) / 2, (sh - artwork_height * sampling) / 2
    projected = (source_x + left * sampling, source_y + top * sampling,
                 source_x + right * sampling, source_y + bottom * sampling)
    if projected[0] < 0 or projected[1] < 0 or projected[2] > sw or projected[3] > sh:
        raise ValueError("The full model would be clipped in the configured Session viewport")
    crop = source_y + waist_y * scale * sampling
    placements = {
        "半身聊天": frame_placement(projected, crop, output),
        "全身展示": frame_placement(projected, crop, output, full_body=True),
    }
    name = name or manifest["title"] + " · 直播"
    source_name = "Inochi Session · Spout2"

    def source(label, kind, settings):
        identity = uuid5(NAMESPACE_URL, f"dezirobroso/obs/{manifest['model_sha256']}/{name}/{label}")
        return {"name": label, "id": kind, "versioned_id": kind, "uuid": str(identity),
                "prev_ver": OBS_33_0_1, "enabled": True, "settings": settings}

    avatar = source(source_name, "spout_capture", {"spoutsenders": sender, "compositemode": 4})
    scenes = []
    for label, placement in placements.items():
        x, y, scale = (placement[key] for key in ("x", "y", "scale"))
        item = {
            "id": 1, "name": source_name, "source_uuid": avatar["uuid"], "visible": True, "align": 5,
            "pos": {"x": x, "y": y}, "pos_rel": {"x": (2*x - ow) / oh, "y": (2*y - oh) / oh},
            "scale": {"x": scale, "y": scale}, "scale_rel": {"x": scale, "y": scale},
            "scale_ref": {"x": ow, "y": oh}, "bounds_align": 0, "bounds_type": 0,
            "bounds": {"x": 0, "y": 0}, "bounds_rel": {"x": 0, "y": 0},
        }
        if details.get("raster_scale", 1) > 1 or zoom > 1:
            item["scale_filter"] = "bicubic"
        scenes.append(source(label, "scene", {
            "id_counter": 1, "custom_size": False, "items": [item],
        }))
    collection = {
        "name": name, "version": 2, "sources": [avatar, *scenes], "groups": [], "canvases": [],
        "current_scene": scenes[0]["name"], "current_program_scene": scenes[0]["name"],
        "scene_order": [{"name": item["name"]} for item in scenes], "transition_duration": 300,
    }
    return collection, placements
