"""Editable role-based accessories and conservative fold repair for project rigs."""
from copy import deepcopy
from itertools import combinations_with_replacement
from math import isfinite
from uuid import NAMESPACE_URL, uuid5

from pet_rig import attach_part, mesh_topology


def _mesh(rig, part):
    return mesh_topology(rig.get("meshes", {}).get(part, {"columns": 2, "rows": 2}))


def _crop(rig, part):
    x, y, right, bottom = rig["rest_v1"][part]["crop_xyxy_px"]
    if right <= x or bottom <= y:
        raise ValueError("Invalid registered crop")
    return right-x, bottom-y


def accessory_template(source, parts, anchor, *, strength=0.08, mirror=False):
    """A hanging ornament: pinned root, growing lateral deflection and a delayed return."""
    if set(parts) != {"support", "ornament"} or not 0 < strength <= .35:
        raise ValueError("Map support and ornament, with strength in (0, 0.35]")
    base, tip = parts["support"], parts["ornament"]
    width, height = _crop(source, tip)
    if len(anchor) != 2:
        raise ValueError("Expected anchor XY in the support crop")
    point = [1-anchor[0], anchor[1]] if mirror else list(anchor)
    rig = attach_part(source, base, tip, point, min(1000, max(12, max(_crop(source, base))*.2)))
    mesh = _mesh(rig, tip)
    xy = list(zip(mesh["xy"][::2], mesh["xy"][1::2]))
    low, high = min(y for _, y in xy), max(y for _, y in xy)
    if high <= low:
        raise ValueError("Ornament needs vertical extent")
    uid = str(uuid5(NAMESPACE_URL, "dezirobroso/hanging-ornament/" + tip))
    action_id = "swing-" + uid
    if (any(p.get("id") == uid for p in rig["parameters"])
            or any(a["id"] == action_id for a in rig.get("actions", []))):
        raise ValueError("This accessory already has a swing. Edit its existing keys.")
    if tip not in rig.setdefault("meshes", {}):
        rig["meshes"][tip] = {"columns": 2, "rows": 2}
        # The four corners are identical but the registered grid is now explicit.
        rig.pop("rest_v1", None)
    amplitude = min(width, height)*strength*(-1 if mirror else 1)
    offsets = [[[side * amplitude * ((y-low)/(high-low))**2, 0] for _, y in xy]
               for side in (-1, 0, 1)]
    name = "Swing-" + uid[:12]
    rig["parameters"].append({"id": uid, "name": name, "keys": [-1, 0, 1],
                              "deformations": [{"part_id": tip, "offsets_xy_px": offsets}]})
    keys = [[0, 0], [.18, -.32], [.42, 1], [.72, -.6], [.99, .32], [1.23, -.12], [1.5, 0]]
    rig.setdefault("actions", []).append({"id": action_id, "trigger": "tap", "duration": 1.5,
                                         "priority": 15, "fade": .08, "tracks": [
                                             {"parameter": uid, "mode": "replace", "keys": keys}]})
    return rig, {"parameter_id": uid, "parameter": name, "action": action_id,
                 "support": base, "ornament": tip, "anchor": point, "amplitude_px": amplitude}


def _sub(a, b):
    return a[0]-b[0], a[1]-b[1]


def _cross(a, b):
    return a[0]*b[1]-a[1]*b[0]


def _safe_factor(mesh, size, keys, ny, floor):
    """Keep all pair coefficients of the interpolated area above floor.

    Within a key interval or bilinear cell the two triangle edges share
    nonnegative interpolation weights w. Area is a sum of w[i]*w[j] times
    pairwise cross products. Combine the i,j and j,i terms before bounding.
    This sufficient bound may reduce travel more than a sampled check.
    """
    xy = mesh["xy"]
    vertices = [(x*size[0], y*size[1]) for x, y in zip(xy[::2], xy[1::2])]
    ids = mesh["indices"]
    nx = len(keys)//ny
    if nx < 2 or len(keys) != nx*ny or len(ids)//3 * len(keys) > 500_000:
        raise ValueError("Invalid or oversized repair grid")
    limit = 1.
    for pos in range(0, len(ids), 3):
        a, b, c = ids[pos:pos+3]
        u, v = _sub(vertices[b], vertices[a]), _sub(vertices[c], vertices[a])
        area = _cross(u, v)
        if not area:
            raise ValueError("Degenerate rest triangle cannot be repaired with offsets")
        edges = [(_sub(row[b], row[a]), _sub(row[c], row[a])) for row in keys]
        for x in range(nx-1):
            for y in range(max(1, ny-1)):
                start = x*ny+y
                cell = [start, start+ny]
                if ny > 1:
                    cell.extend((start+1, start+ny+1))
                for i, j in combinations_with_replacement(cell, 2):
                    e, f = edges[i]
                    g, h = edges[j]
                    linear = (_cross(e, v)+_cross(u, f)+_cross(g, v)+_cross(u, h))/(2*area)
                    quad = (_cross(e, h)+_cross(g, f))/(2*area)
                    if not isfinite(linear) or not isfinite(quad):
                        raise ValueError("Non-finite mesh coefficients")
                    # First crossing along the ray from rest, including interior minima.
                    end = min(limit, -linear/(2*quad)) if quad > 0 and linear < 0 else limit
                    if 1+end*(linear+end*quad) >= floor:
                        continue
                    lo, hi = 0., end
                    for _ in range(30):
                        mid = (lo+hi)/2
                        if 1+mid*(linear+mid*quad) >= floor:
                            lo = mid
                        else:
                            hi = mid
                    limit = lo
    return limit


def _local_candidate(mesh, size, keys, ny, floor, findings):
    """Try replacing only isolated outliers by their one-ring median.

    Rank by displacement relative to the adjacent vertices at the same key.
    Only touch a reported triangle and accept after checking every cell.
    """
    from math import hypot
    from statistics import median
    ids = mesh["indices"]
    neighbours = [set() for _ in keys[0]]
    for i in range(0, len(ids), 3):
        tri = ids[i:i+3]
        for j in tri:
            neighbours[j].update(k for k in tri if k != j)
    fixes = {}
    for f in findings:
        start = f["triangle"]*3
        corners = ids[start:start+3]
        best = None
        for key_no, key in enumerate(keys):
            for j in corners:
                reference = [median(key[k][axis] for k in neighbours[j]) for axis in range(2)]
                error = hypot(*_sub(key[j], reference))
                if best is None or error > best[0]:
                    best = error, key_no, j, reference
        if best and best[0] > 0:
            fixes[best[1], best[2]] = best[3]
    candidate = deepcopy(keys)
    for (k, j), ref in fixes.items():
        candidate[k][j] = ref
    if fixes and _safe_factor(mesh, size, candidate, ny, floor) == 1:
        return candidate, [{"key": k, "vertex": j, "offset_xy_px": ref}
                           for (k, j), ref in sorted(fixes.items())]
    return None, []


def repair_folds(source, audit, part_ids, *, floor=.08):
    """Use only confirmed findings, never modify cloth bases, UVs, or the saved rig."""
    if not .01 <= floor <= .5:
        raise ValueError("Use a minimum signed area ratio from 0.01 to 0.5")
    rig = deepcopy(source)
    params = {p["name"]: p for p in rig["parameters"]}
    changed, skipped, poses = [], [], []
    seen = set()
    for finding in audit.get("examples") or []:
        part = part_ids[finding["node_id"]]
        p = params[finding["parameter"]]
        identity = (part, p["id"])
        if identity in seen:
            continue
        seen.add(identity)
        if p.get("pet_role") == "ClothVertex":
            skipped.append({"parameter_id": p["id"], "reason": "physics basis"})
            continue
        field = next(d for d in p["deformations"] if d["part_id"] == part)
        keys = field["offsets_xy_px"]
        ys = p.get("keys_y") or [0]
        xs = p.get("keys") or [-1, 0, 1]
        factor = _safe_factor(_mesh(rig, part), _crop(rig, part), keys, len(ys), floor)
        if not 0 < factor < 1:
            skipped.append({"parameter_id": p["id"], "reason": "unresolved rest or key mismatch"})
            continue
        matching = [item for item in audit["examples"] if item["node_id"] == finding["node_id"]
                    and item["parameter"] == p["name"]]
        candidate, vertices = _local_candidate(_mesh(rig, part), _crop(rig, part), keys, len(ys),
                                                floor, matching)
        if candidate is not None:
            field["offsets_xy_px"] = candidate
            factor = 1.
        else:
            field["offsets_xy_px"] = [[[x*factor, y*factor] for x, y in key] for key in keys]
        # Axis positions from rig-audit are normalized even on asymmetric grids.
        x = xs[0] + finding["axis_position"]*(xs[-1]-xs[0])
        y = ys[0] + finding.get("axis_position_y", 0)*(ys[-1]-ys[0])
        rule = next((c for c in rig.get("correctives", []) if c["target"] == p["id"]), None)
        if rule:
            names = {q["id"]: q["name"] for q in params.values()}
            pose = {names[rule["x"]]: [x, 0], names[rule["y"]]: [y, 0]}
        else:
            pose = {p["name"]: [x, y]}
        poses.append({"pose": pose})
        changed.append({"part_id": part, "parameter_id": p["id"], "factor": factor,
                        "method": "local_median" if vertices else "reduce_field", "vertices": vertices,
                        "triangle": finding["triangle"], "original_ratio": finding["signed_area_ratio"],
                        "minimum_local_ratio": floor, "sample": len(poses)})
    return rig, changed, skipped, poses
