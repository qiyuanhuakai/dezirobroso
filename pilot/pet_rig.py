"""Editable desktop rig operations. Rebind only after checking the proposal."""
from copy import deepcopy
from uuid import NAMESPACE_URL, uuid5


def mesh_topology(mesh):
    if "topology" in mesh:
        return deepcopy(mesh["topology"])
    w, h = mesh["columns"], mesh["rows"]
    xy, triangles = [], []
    for y in range(h):
        for x in range(w):
            xy.extend((x / (w - 1), y / (h - 1)))
            if x + 1 < w and y + 1 < h:
                i = y * w + x
                triangles.extend((i, i+w, i+1, i+1, i+w, i+w+1))
    return {"xy": xy, "uv": list(xy), "indices": triangles}


def edit_mesh(source, part_id, triangles=(), mirror=False, free_vertices=(), travel=5.0):
    """Split triangle centroids, carrying all XY offsets by barycentric interpolation."""
    rig = deepcopy(source)
    if (triangles or mirror) and any(a["source_part"] == part_id for a in rig.get("attachments", [])):
        raise ValueError("Rebind source anchors before refining or mirroring the mesh")
    meshes = rig.setdefault("meshes", {})
    mesh = mesh_topology(meshes.get(part_id, {"columns": 2, "rows": 2}))
    ids = mesh["indices"]
    keys = [key for p in rig["parameters"] for d in p.get("deformations", [])
            if d["part_id"] == part_id for key in d["offsets_xy_px"]]
    existing = [p for p in rig["parameters"] if p.get("pet_role") == "ClothVertex"
                and p["deformations"][0]["part_id"] == part_id]
    if existing and (triangles or mirror or free_vertices):
        raise ValueError("Remove the existing cloth controls before rebuilding their basis")
    if len(set(triangles)) != len(triangles) or any(i < 0 or i >= len(ids)//3 for i in triangles):
        raise ValueError("Choose unique source triangle indices")
    for i in triangles:
        a, b, c = ids[i*3:i*3+3]
        n = len(mesh["xy"]) // 2
        for field in ("xy", "uv"):
            values = mesh[field]
            values.extend(sum(values[2*j+k] for j in (a, b, c))/3 for k in (0, 1))
        for key in keys:
            key.append([sum(key[j][k] for j in (a, b, c))/3 for k in (0, 1)])
        ids[i*3:i*3+3] = [a, b, n]
        ids.extend([b, c, n, c, a, n])
    if mirror:
        for field in ("xy", "uv"):
            mesh[field][::2] = [1-x for x in mesh[field][::2]]
        ids[::3], ids[1::3] = ids[1::3], ids[::3]
        for key in keys:
            for delta in key:
                delta[0] = -delta[0]
    n = len(mesh["xy"]) // 2
    if n > 4096 or len(free_vertices) >= n or len(set(free_vertices)) != len(free_vertices):
        raise ValueError("Use unique moving vertices and keep at least one pinned vertex")
    if not 0 < travel <= 100 or n * len(free_vertices) > 10000:
        raise ValueError("Cloth basis exceeds travel or size budget")
    meshes[part_id] = {"topology": mesh}
    for i in free_vertices:
        if not 0 <= i < n:
            raise ValueError("Invalid moving vertex")
        uid = str(uuid5(NAMESPACE_URL, f"dezirobroso/cloth/{part_id}/{i}"))
        offsets = [[[travel*x, travel*y] if j == i else [0, 0] for j in range(n)]
                   for x in (-1, 0, 1) for y in (-1, 0, 1)]
        rig["parameters"].append({"id": uid, "name": "Cloth-" + uid[:12], "pet_role": "ClothVertex",
                                  "keys": [-1, 0, 1], "keys_y": [-1, 0, 1],
                                  "deformations": [{"part_id": part_id, "offsets_xy_px": offsets}]})
    rig.pop("rest_v1", None)
    return rig


def _cross(a, b, c):
    return (b[0]-a[0])*(c[1]-a[1]) - (b[1]-a[1])*(c[0]-a[0])


def _weights(points, indices, point):
    a, b, c = (points[j] for j in indices)
    area = _cross(a, b, c)
    if abs(area) < 1e-12:
        raise ValueError("Degenerate triangle")
    return [_cross(b, c, point)/area, _cross(c, a, point)/area, _cross(a, b, point)/area]


def _locate(mesh, point):
    points = list(zip(mesh["xy"][::2], mesh["xy"][1::2]))
    for i in range(0, len(mesh["indices"]), 3):
        tri = mesh["indices"][i:i+3]
        weights = _weights(points, tri, point)
        if min(weights) >= -1e-8:
            return list(zip(tri, weights))
    raise ValueError(f"Point {point} falls outside the source mesh")


def contour_mesh(source, part_id, contour):
    """Triangulate a simple normalized outline. Carry UVs and authored keys at its vertices."""
    if not 3 <= len(contour) <= 256 or any(len(p) != 2 or not all(0 <= v <= 1 for v in p) for p in contour):
        raise ValueError("Expected 3 to 256 distinct normalized outline points")
    if len({tuple(p) for p in contour}) != len(contour):
        raise ValueError("Duplicate outline point")
    if any(a["source_part"] == part_id for a in source.get("attachments", [])):
        raise ValueError("Rebind source anchors before replacing the outline")
    n = len(contour)
    ring = list(range(n))
    for i in ring:
        a, b = contour[i-1], contour[i]
        if abs(_cross(a, b, contour[(i+1) % n])) < 1e-10:
            raise ValueError("Remove collinear outline points")
        for j in range(i+1, n):
            if j == i+1 or (i == 0 and j == n-1):
                continue
            c, d = contour[j-1], contour[j]
            if (_cross(a, b, c)*_cross(a, b, d) <= 0 and _cross(c, d, a)*_cross(c, d, b) <= 0
                    and all(max(min(a[k], b[k]), min(c[k], d[k])) <= min(max(a[k], b[k]), max(c[k], d[k])) for k in (0, 1))):
                raise ValueError("Outline intersects itself")
    if sum(_cross((0, 0), contour[i-1], contour[i]) for i in ring) > 0:
        ring.reverse()
    indices = []
    while len(ring) >= 3:
        for k, vertex in enumerate(ring):
            tri = [ring[k-1], vertex, ring[(k+1) % len(ring)]]
            if _cross(*(contour[j] for j in tri)) >= -1e-10:
                continue
            if any(min(_weights(contour, tri, contour[j])) >= -1e-9 for j in ring if j not in tri):
                continue
            indices.extend(tri)
            ring.pop(k)
            break
        else:
            raise ValueError("Outline cannot be triangulated")
    rig = deepcopy(source)
    meshes = rig.setdefault("meshes", {})
    old = mesh_topology(meshes.get(part_id, {"columns": 2, "rows": 2}))
    samples = [_locate(old, p) for p in contour]

    def resample(key):
        return [[sum(key[j][k]*w for j, w in sample) for k in (0, 1)] for sample in samples]

    for p in rig["parameters"]:
        for d in p.get("deformations", []):
            if d["part_id"] == part_id:
                if p.get("pet_role") == "ClothVertex":
                    raise ValueError("Remove cloth drivers before replacing the outline")
                d["offsets_xy_px"] = [resample(key) for key in d["offsets_xy_px"]]
    uv = resample(list(zip(old["uv"][::2], old["uv"][1::2])))
    meshes[part_id] = {"topology": {"xy": [v for p in contour for v in p],
                                     "uv": [v for p in uv for v in p], "indices": indices}}
    rig.pop("rest_v1", None)
    return rig


def transfer_shape(source, parameter, source_part, target_part, *, mirror=False,
                   anchor=None, vertices=None, center=None, radius=1.0, strength=1.0):
    """Copy a displacement field, or bake one weighted point to a seam in the same local frame."""
    from math import hypot, isfinite
    rig = deepcopy(source)
    param = next((p for p in rig["parameters"] if p.get("id") == parameter), None)
    if not param or param.get("pet_role") == "ClothVertex":
        raise ValueError("Choose a non-physical source parameter ID")
    fields = param.get("deformations", [])
    origin = next((d for d in fields if d["part_id"] == source_part), None)
    if not origin or not 0 < strength <= 1 or not isfinite(radius) or radius <= 0:
        raise ValueError("Expected source shapes, positive radius and strength in (0,1]")
    src, dst = (mesh_topology(rig.get("meshes", {}).get(i, {"columns": 2, "rows": 2}))
                for i in (source_part, target_part))
    count = len(dst["xy"])//2
    if vertices is None:
        vertices = list(range(count))
    if not vertices or len(set(vertices)) != len(vertices) or any(not 0 <= i < count for i in vertices):
        raise ValueError("Invalid target vertices")
    if center is not None and (len(center) != 2 or not all(0 <= v <= 1 for v in center)):
        raise ValueError("Expected normalized center")
    if anchor is not None:
        ids = set(anchor)
        if (not 1 <= len(ids) <= 3 or not all(0 <= w <= 1 for w in anchor.values())
                or abs(sum(anchor.values())-1) > 1e-7
                or not any(ids.issubset(src["indices"][i:i+3]) for i in range(0, len(src["indices"]), 3))):
            raise ValueError("Anchor must use one triangle and weights summing to one")
    keys = deepcopy(origin["offsets_xy_px"])
    target = next((d for d in fields if d["part_id"] == target_part), None)
    if target is None:
        target = {"part_id": target_part, "offsets_xy_px": [[[0, 0] for _ in range(count)] for _ in keys]}
        fields.append(target)
    for i in vertices:
        x, y = dst["xy"][2*i:2*i+2]
        w = strength
        if center is not None:
            t = max(0, 1-hypot(x-center[0], y-center[1])/radius)
            w *= t*t*(3-2*t)
        if not w:
            continue
        sample = list(anchor.items()) if anchor is not None else _locate(src, (1-x if mirror else x, y))
        for key, out in zip(keys, target["offsets_xy_px"], strict=True):
            for k in (0, 1):
                value = sum(key[j][k]*weight for j, weight in sample)
                if mirror and k == 0:
                    value = -value
                out[i][k] += w*(value-out[i][k])
    return rig


def attach_part(source, source_part, target_part, point, travel=32.0):
    """Bind the destination pivot to a normalized point on the animated source mesh."""
    if source_part == target_part or not 0 < travel <= 1000:
        raise ValueError("Choose different parts and a positive travel limit up to 1000 px")
    if len(point) != 2 or not all(0 <= v <= 1 for v in point):
        raise ValueError("Use normalized XY in the source crop")
    rig = deepcopy(source)
    mesh = mesh_topology(rig.get("meshes", {}).get(source_part, {"columns": 2, "rows": 2}))
    sample = [(i, w) for i, w in _locate(mesh, point) if w > 1e-8]
    total = sum(w for _, w in sample)
    uid = str(uuid5(NAMESPACE_URL, "dezirobroso/anchor/" + target_part))
    params = rig["parameters"]
    channels = [{"part_id": target_part, "property": prop,
                 "values": [travel*(x, y)[k] for x in (-1, 0, 1) for y in (-1, 0, 1)]}
                for k, prop in enumerate(("translate_x", "translate_y"))]
    pins = rig.setdefault("attachments", [])
    pin = {"parameter_id": uid, "source_part": source_part, "vertices": [i for i, _ in sample],
           "weights": [w/total for _, w in sample]}
    old = next((p for p in pins if p["parameter_id"] == uid), None)
    param = next((p for p in params if p.get("id") == uid), None)
    if old is None:
        if param is not None:
            raise ValueError("Attachment ID already in use")
        params.append({"id": uid, "name": "Anchor-" + uid[:12], "keys": [-1, 0, 1],
                       "keys_y": [-1, 0, 1], "channels": channels})
        pins.append(pin)
    else:
        old.update(pin)
        param["channels"] = channels
    return rig
