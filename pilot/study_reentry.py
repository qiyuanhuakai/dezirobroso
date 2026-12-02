"""Recover editable painting passes from a pinned, layered study."""

import hashlib
import json


def paint_shape_inputs(mark):
    return {shape for shape in (mark.get("source"), mark.get("clip"), *(mark.get("occluded_by") or ())) if shape}


def shape_fingerprint(shape):
    encoded = json.dumps(shape, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode("utf-8")
    return hashlib.sha256(encoded).hexdigest()


def split_study_plan(plan):
    study = plan["brief"].get("paint_study")
    if study is None:
        raise ValueError("Select a staged painting study")
    painted = {obj["id"] + "-" + stage: (stage, obj["id"])
               for obj in study["objects"] if obj.get("region") for stage in ("base", "shade")}
    passes = {"base": {}, "shade": {}}
    line_layers = []
    for layer in plan["layers"]:
        target = painted.get(layer["id"])
        if target is None or layer.get("reference_only"):
            line_layers.append(layer)
            continue
        stage, obj = target
        inputs = {shape for mark in layer["marks"] for shape in paint_shape_inputs(mark)}
        passes[stage][obj] = {
            **layer,
            "shape_fingerprints": {shape: shape_fingerprint(plan["shapes"][shape]) for shape in sorted(inputs)},
        }
    lineart = {**plan, "layers": line_layers}
    marks = {mark["id"] for layer in line_layers for mark in layer["marks"]}
    mapping = plan.get("motion_parts", [])
    deferred = []
    # Preserve the mapping as a whole if any paint it references is postponed.
    if any(set(part["mark_ids"]) - marks for part in mapping):
        deferred = lineart.pop("motion_parts")
    return lineart, passes, deferred


def saved_paint_layer(layer, object_id, region, stage):
    expected_id = object_id + "-" + stage
    if (layer.keys() - {"id", "name", "marks", "locked", "shape_fingerprints"} or layer.get("id") != expected_id
            or not isinstance(layer.get("name"), str) or not layer["name"].strip()
            or type(layer.get("locked", False)) is not bool):
        raise ValueError(f"Invalid saved paint layer for {object_id}")
    marks = layer.get("marks")
    if (not isinstance(marks, list) or not marks or any(
            not isinstance(mark, dict) or not isinstance(mark.get("id"), str)
            or mark.get("stage") != stage for mark in marks)):
        raise ValueError(f"Saved {stage} for {object_id} needs valid paint marks")
    if stage == "base":
        matches = len(marks) == 1 and marks[0].get("source") == region
    else:
        matches = all(mark.get("clip") == region for mark in marks)
    if not matches:
        raise ValueError(f"Saved {stage} for {object_id} no longer uses region {region}")
    return layer["name"], marks, layer.get("locked", False)


def review_paint_replay(layer, shapes):
    inputs = {mark["id"]: paint_shape_inputs(mark) for mark in layer["marks"]}
    required = set().union(*inputs.values())
    if missing := sorted(required - shapes.keys()):
        raise ValueError(f"Saved layer {layer['id']} refers to missing shapes: {', '.join(missing)}")
    if "shape_fingerprints" not in layer:
        return {"status": "unrecorded"}
    saved = layer["shape_fingerprints"]
    if not isinstance(saved, dict) or saved.keys() != required or not all(isinstance(v, str) for v in saved.values()):
        raise ValueError(f"Saved layer {layer['id']} has inconsistent shape dependencies")
    changed = {shape for shape in required if saved[shape] != shape_fingerprint(shapes[shape])}
    if not changed:
        return {"status": "matched"}
    affected = [mark for mark in layer["marks"] if inputs[mark["id"]] & changed]
    if layer.get("locked"):
        raise ValueError(f"Saved layer {layer['id']} is locked and protects paint on changed shapes: "
                         + ", ".join(sorted(changed)))
    if overrides := [mark["id"] for mark in affected if mark.get("override_path")]:
        raise ValueError(f"Saved layer {layer['id']} has manual paths on changed shapes: " + ", ".join(overrides))
    return {
        "status": "rebound",
        "changed_shape_ids": sorted(changed),
        "affected_mark_ids": [mark["id"] for mark in affected],
        "document_geometry_mark_ids": [
            mark["id"] for mark in affected
            if (mark.get("path") or mark.get("pressure_stroke") or mark.get("dry_brush")
                or (mark.get("hatch") or {}).get("guide"))
        ],
    }
