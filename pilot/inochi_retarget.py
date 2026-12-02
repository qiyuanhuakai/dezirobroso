"""Retarget explicit motion-part references while preserving authored motion curves."""


def retarget_rig(rig, part_map):
    """Update a parsed rig in place. The native exporter validates the result."""
    groups = rig.get("groups", [])
    pivots = rig.get("pivots_xy_px", {})
    meshes = rig.get("meshes", {})
    bindings = [binding for parameter in rig["parameters"] for key in ("channels", "translations", "deformations")
                for binding in parameter.get(key, [])]
    reserved = {"root", *(group["id"] for group in groups)}
    targets = {binding["part_id"] for binding in bindings} | set(pivots) | set(meshes)
    for group in groups:
        targets.update(group["part_ids"])
    parts = targets - reserved
    if not part_map:
        raise ValueError("Specify at least one old motion part and its replacement")
    if unknown := set(part_map) - parts:
        raise ValueError(f"Parts are not referenced by this rig: {', '.join(sorted(unknown))}")
    if reserved.intersection(part_map.values()):
        raise ValueError("A motion part cannot be replaced by the root or a rig group")
    remapped = {part_map.get(part, part) for part in parts}
    if len(remapped) != len(parts):
        raise ValueError("The replacements would merge distinct motion parts")

    for binding in bindings:
        part = binding["part_id"]
        binding["part_id"] = part_map.get(part, part)
    for group in groups:
        group["part_ids"] = [part_map.get(part, part) for part in group["part_ids"]]
    if pivots:
        rig["pivots_xy_px"] = {part_map.get(part, part): point for part, point in pivots.items()}
    if meshes:
        rig["meshes"] = {part_map.get(part, part): grid for part, grid in meshes.items()}
    return rig
