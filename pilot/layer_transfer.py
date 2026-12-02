"""Prepare a scoped layer import from two saved drawing plans."""

import hashlib
import json
from uuid import uuid4

from reference_project import snapshot_identity


def read_plan_snapshot(run, project, revision=None):
    flags = ("-rev", revision) if revision else ()
    before = snapshot_identity(run("inspect", "-scope", "workflow", *flags, project))
    pinned = ("-rev", before["revision_id"], project)
    plan = run("plan", *pinned)
    if snapshot_identity(run("inspect", "-scope", "workflow", *pinned)) != before:
        raise ValueError("The drawing snapshot changed while reading its plan")
    return plan, before


def build_layer_transfer(target, donor, base, layers, remove, after_layer, motion_parts=None):
    if target["canvas"] != donor["canvas"]:
        raise ValueError("Layer transfer requires drawings on the same aligned canvas")
    picked = set(layers)
    removed = set(remove)
    target_layers = {layer["id"]: layer for layer in target["layers"]}
    selected = [layer for layer in donor["layers"] if layer["id"] in picked]
    if not picked or len(picked) != len(layers) or len(picked) != len(selected):
        raise ValueError("Select existing and distinct donor layer IDs")
    if len(removed) != len(remove) or removed - target_layers.keys():
        raise ValueError("Layers selected for removal must exist and be distinct")
    if after_layer and (after_layer not in target_layers or after_layer in removed):
        raise ValueError("Choose an insertion layer that stays in the target")
    if any(layer.get("reference_only") for layer in selected):
        raise ValueError("A donor reference layer cannot be imported as drawing paint")
    for key in remove:
        if target_layers[key].get("locked") or target_layers[key].get("reference_only"):
            raise ValueError(f"Target layer {key} is locked or reference-only")

    def ids(items):
        return {identifier for layer in items for identifier in (layer["id"], *(mark["id"] for mark in layer["marks"]))}

    occupied = set(target["shapes"]) | ids(layer for layer in target["layers"] if layer["id"] not in removed)
    incoming = ids(selected)
    if clashes := sorted(occupied & incoming):
        raise ValueError(f"Layer or paint IDs already in the target: {', '.join(clashes)}")
    operations = [{"op": "remove_layer", "part_id": key} for key in remove]
    scope = incoming | ids(target_layers[key] for key in remove)
    references = {mark[field] for layer in selected for mark in layer["marks"] for field in ("source", "clip") if mark.get(field)}
    references.update(shape for layer in selected for mark in layer["marks"] for shape in mark.get("occluded_by", ()))
    aliases = {}
    new_shapes = []
    for key in sorted(references):
        shape = donor["shapes"][key]
        if target["shapes"].get(key) == shape:
            continue
        name = key
        if key in occupied or key in incoming:
            encoded = json.dumps([key, shape], sort_keys=True, ensure_ascii=False).encode()
            name = "transfer-shape-" + hashlib.sha256(encoded).hexdigest()[:24]
            aliases[key] = name
            if target["shapes"].get(name) == shape:
                continue
            if name in occupied or name in incoming:
                raise ValueError(f"Shape {key} conflicts with its transfer alias")
        if shape.keys() != {"path"}:
            raise ValueError(f"Shape {key} needs its generator available as a matching shape in the target")
        operations.append({"op": "add_shape", "part_id": name, "path": {"target": "shape", "value": shape["path"]}})
        new_shapes.append(name)
        occupied.add(name)
        scope.add(name)

    for layer in selected:
        marks = []
        for source in layer["marks"]:
            mark = dict(source)
            for field in ("source", "clip"):
                if mark.get(field) in aliases:
                    mark[field] = aliases[mark[field]]
            if "occluded_by" in mark:
                mark["occluded_by"] = [aliases.get(shape, shape) for shape in mark["occluded_by"]]
            marks.append(mark)
        operations.append({"op": "add_layer", "part_id": layer["id"],
                           "layer": {"name": layer["name"], "after_layer_id": after_layer, "marks": marks}})
        after_layer = layer["id"]

    old_mapping = target.get("motion_parts", [])
    if motion_parts is None:
        remaining_layers = [layer for layer in target["layers"] if layer["id"] not in removed]
        remaining = {mark["id"] for layer in (*remaining_layers, *selected) for mark in layer["marks"]}
        dangling = [part["name"] for part in old_mapping if set(part["mark_ids"]) - remaining]
        if dangling:
            raise ValueError(f"Supply an updated motion mapping for: {', '.join(dangling)}")
    elif motion_parts != old_mapping:
        first, last = ({part["id"]: part for part in items} for items in (old_mapping, motion_parts))
        scope.update("motion-part:" + id for id in first.keys() | last.keys() if first.get(id) != last.get(id))
        scope.add("motion-parts")
        operations.append({"op": "set_motion_parts", "part_id": "motion-parts", "motion_parts": motion_parts})

    request = {"protocol_version": "0.1", "request_id": "layer-transfer-" + uuid4().hex,
               "project_id": base["project_id"], "base_revision": base["revision"]["number"],
               "allowed_write_ids": sorted(scope), "ops": operations}
    return request, {"copied_layers": [item["id"] for item in selected], "removed_layers": remove,
                     "shape_aliases": aliases, "added_shapes": new_shapes}
