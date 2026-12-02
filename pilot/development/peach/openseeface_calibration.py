"""Estimate rest angles in the coordinate system used by Inochi Session."""

from copy import deepcopy
import csv
import hashlib
import io
import math


AXES = ("roll", "pitch", "yaw")
QUATERNION_COLUMNS = tuple(f"RotationQuat.{axis}" for axis in "XYZW")


def measure_neutral(path, samples=30, from_frame=None):
    if samples < 12:
        raise ValueError("The calibration needs at least twelve requested samples")
    raw = path.read_bytes()
    rows = csv.DictReader(io.StringIO(raw.decode("utf-8-sig"), newline=""))
    columns = set(rows.fieldnames or ())
    required = {"FaceID", "Success3D", *QUATERNION_COLUMNS}
    if not required.issubset(columns):
        raise ValueError("The CSV is missing OpenSeeFace frame or quaternion columns")
    if from_frame is not None and "Frame" not in columns:
        raise ValueError("Selecting a starting frame requires the OpenSeeFace Frame column")
    angles, frame_numbers = [], []
    face_id = None
    root_half = math.sqrt(0.5)
    for index, row in enumerate(rows):
        if row["Success3D"].lower() != "true":
            continue
        frame = int(row["Frame"]) if "Frame" in columns else index
        if from_frame is not None and frame < from_frame:
            continue
        if face_id is None:
            face_id = row["FaceID"]
        elif face_id != row["FaceID"]:
            raise ValueError("The calibration must contain a single tracked face")
        qx, qy, qz, qw = (float(row[column]) for column in QUATERNION_COLUMNS)
        norm = math.hypot(qx, qy, qz, qw)
        if not math.isfinite(norm) or norm == 0:
            continue
        qx, qy, qz, qw = (v / norm for v in (qx, qy, qz, -qw))
        # facetrack-d 0.8 rotates the OpenCV quaternion and permutes the components.
        w, x = -root_half * (qx + qy), root_half * (qy - qx)
        y, z = root_half * (qw + qz), root_half * (qw - qz)
        angles.append((
            math.atan2(2 * (w*x + y*z), 1 - 2*(x*x + y*y)),
            math.asin(max(-1, min(1, 2*(w*y - z*x)))),
            math.atan2(2 * (w*z + x*y), 1 - 2*(y*y + z*z)),
        ))
        frame_numbers.append(frame)
        if len(angles) >= samples:
            break
    if len(angles) < 12:
        raise ValueError("The calibration needs at least twelve frames with a tracked face")
    center = tuple(math.degrees(math.atan2(sum(map(math.sin, values)), sum(map(math.cos, values))))
                   for values in zip(*angles))
    max_drift = {
        name: round(max(abs(math.remainder(math.degrees(value) - middle, 360)) for value in values), 3)
        for name, values, middle in zip(AXES, zip(*angles), center)
    }
    return {"source_sha256": hashlib.sha256(raw).hexdigest(),
            "first_frame": frame_numbers[0], "last_frame": frame_numbers[-1], "samples": len(angles),
            "neutral_degrees_roll_pitch_yaw": center, "max_deviation_degrees": max_drift}


def recenter_rig(rig, neutral):
    result = deepcopy(rig)
    head = {"bone_" + axis: value for axis, value in zip(AXES, neutral)}
    changes = []
    for parameter in result["parameters"]:
        tracking = parameter.get("tracking")
        if not tracking or tracking.get("source") != "Head" or tracking.get("kind") not in head:
            continue
        before = tracking["input_range"]
        width = before[1] - before[0]
        keys = parameter.get("keys") or (-1, 0, 1)
        default = parameter.get("default", 0)
        if default is None:
            default = 0
        if len(keys) < 2 or not keys[0] <= default <= keys[-1] or not keys[-1] > keys[0]:
            raise ValueError("A head parameter has an invalid default or key range")
        if not math.isfinite(width) or width <= 0:
            raise ValueError("A head parameter has an invalid tracking range")
        ratio = (default - keys[0]) / (keys[-1] - keys[0])
        if tracking.get("inverse"):
            ratio = 1 - ratio
        lower = head[tracking["kind"]] - width * ratio
        after = [lower, lower + width]
        tracking["input_range"] = after
        changes.append({"parameter": parameter["name"], "kind": tracking["kind"],
                        "previous_input_range": before, "input_range": after})
    if not changes:
        raise ValueError("The rig has no Head angle bindings to calibrate")
    return result, changes
