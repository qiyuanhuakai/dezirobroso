"""Build a preview request for line weight changes in an existing drawing."""

from math import isfinite
from typing import Literal
from uuid import uuid4

from typing_extensions import NotRequired, TypedDict


InkKind = Literal["shape_stroke", "path_stroke", "pressure_stroke", "hatch"]


class InkWeightRule(TypedDict):
    layers: list[str]
    kinds: NotRequired[list[InkKind]]
    width_scale: NotRequired[float]
    opacity_scale: NotRequired[float]


def ink_kind(mark):
    if mark["stage"] != "lineart":
        return None
    if mark.get("pressure_stroke"):
        return "pressure_stroke"
    if mark.get("hatch"):
        return "hatch"
    if mark.get("stroke"):
        return "shape_stroke" if mark.get("source") else "path_stroke"
    return None


def width_edit(mark, kind, factor):
    part_id = mark["id"]
    if kind in ("shape_stroke", "path_stroke"):
        return {"op": "set_stroke_width", "part_id": part_id, "stroke_width_px": mark["stroke"] * factor}
    field = "max_width_px" if kind == "pressure_stroke" else "line_width_px"
    recipe = mark[kind]
    return {"op": "set_" + kind, "part_id": part_id, kind: {**recipe, field: recipe[field] * factor}}


def make_ink_weight_edit(plan, identity, rules):
    layers = {layer["id"]: layer for layer in plan["layers"]}
    kinds = {"shape_stroke", "path_stroke", "pressure_stroke", "hatch"}
    selected = set()
    operations = []
    for rule in rules:
        width_scale = rule.get("width_scale", 1)
        opacity_scale = rule.get("opacity_scale", 1)
        if not isfinite(width_scale) or width_scale <= 0 or not isfinite(opacity_scale) or opacity_scale < 0:
            raise ValueError("Width scale must be positive and opacity scale nonnegative, both finite")
        allowed = set(rule.get("kinds", kinds))
        if not allowed or not allowed <= kinds or not rule["layers"]:
            raise ValueError("Choose existing drawing layers and supported stroke kinds")
        for layer_id in rule["layers"]:
            if layer_id not in layers:
                raise ValueError(f"Unknown drawing layer: {layer_id}")
            layer = layers[layer_id]
            if layer.get("locked") or layer.get("reference_only"):
                raise ValueError(f"Drawing layer cannot be edited: {layer_id}")
            matches = [(mark, kind) for mark in layer["marks"] if (kind := ink_kind(mark)) in allowed]
            if not matches:
                raise ValueError(f"No matching line strokes in layer: {layer_id}")
            for mark, kind in matches:
                part_id = mark["id"]
                if part_id in selected:
                    raise ValueError(f"Line stroke selected by more than one rule: {part_id}")
                selected.add(part_id)
                if width_scale != 1:
                    operations.append(width_edit(mark, kind, width_scale))
                prior = mark.get("opacity_q16", 65535)
                opacity = round(min(65535, prior * opacity_scale))
                if opacity != prior:
                    operations.append({"op": "set_opacity", "part_id": part_id, "opacity_q16": opacity})
    if not operations:
        raise ValueError("The rules leave all selected strokes unchanged")
    if len(operations) > 256:
        raise ValueError("This edit exceeds 256 operations. Preview fewer layers or stroke kinds at a time")
    return {"protocol_version": "0.1", "request_id": "ink-weight-" + uuid4().hex,
            "project_id": identity["project_id"], "base_revision": identity["revision"]["number"],
            "allowed_write_ids": sorted({op["part_id"] for op in operations}), "ops": operations}
