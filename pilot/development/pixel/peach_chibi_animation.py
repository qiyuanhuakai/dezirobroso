"""Draw action poses on the Q-version Peach Fairy's native sprite grid."""

import argparse
import json
import math
from pathlib import Path
import sys

from PIL import Image, ImageDraw

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from pixel_animation import FORMAT
from pixel_art import pixel_ora_grid


SIZE = (63, 85)
ORIGIN = (8, 8)
LAYERS = ("左脚", "右脚", "头发与衣裙", "举手侧手臂", "左眼", "右眼")
INK = "#4b2f43"
SLEEVE = "#f9e9f7"
FOLD = "#d2a9d3"
DEEP_FOLD = "#a974a4"
CUFF = "#c573ab"
SKIN_INK = "#795061"
SKIN = "#ffe6d7"
SKIN_SHADE = "#e9b9ba"


def opened_layers(path):
    grid = pixel_ora_grid(path, 1)
    colors = grid["palette"]
    result = []
    for layer in grid["layers"]:
        rows = layer["rows"]
        image = Image.new("RGBA", (len(rows[0]), len(rows)))
        image.putdata([(*bytes.fromhex(colors[c][1:]), 255) if c != "." else (0, 0, 0, 0)
                       for row in rows for c in row])
        result.append(image)
    body, eyes = result
    return body, eyes


def take(body, polygon):
    mask = Image.new("L", body.size)
    ImageDraw.Draw(mask).polygon(polygon, fill=255)
    empty = Image.new("RGBA", body.size)
    cel = Image.composite(body, empty, mask)
    body.paste(empty, (0, 0), mask)
    return cel


def split_eyes(eyes):
    left = take(eyes, ((0, 0), (23, 0), (23, eyes.height - 1), (0, eyes.height - 1)))
    return left, eyes


def restore_hair(body, arm):
    # The sleeve in the rest pose covers this patch of hair.
    hair = Image.new("RGBA", body.size, "#5e444d")
    d = ImageDraw.Draw(hair)
    d.polygon([(11, 36), (14, 37), (13, 41), (10, 46), (9, 49), (12, 51),
               (14, 49), (15, 44), (17, 40), (18, 37), (19, 40), (17, 46),
               (17, 51), (13, 54), (7, 52), (7, 46)], "#816268")
    d.polygon([(11, 41), (13, 38), (15, 38), (13, 44), (11, 47), (12, 50), (10, 50),
               (9, 48), (9, 46)], "#967577")
    d.polygon([(18, 39), (20, 40), (20, 45), (16, 49), (15, 49),
               (16, 45), (17, 41)], "#713f61")
    body.paste(hair, (0, 0), arm.getchannel("A"))


def split_legs(body):
    left_leg = take(body, [(19, 58), (22, 58), (23, 60), (23, 68), (22, 69), (17, 69),
                           (16, 67), (16, 64), (17, 63), (17, 60)])
    right_leg = take(body, [(25, 58), (29, 58), (31, 60), (31, 65), (32, 66), (31, 69),
                            (26, 69), (25, 68), (24, 64), (24, 60)])
    return left_leg, right_leg


def character(path, blinking):
    body, eyes = opened_layers(path)
    _, closed = opened_layers(blinking)
    expected = body.copy()
    expected.alpha_composite(eyes)
    legs = split_legs(body)
    arm = take(body, [(12, 37), (15, 37), (17, 38), (18, 40), (19, 42), (18, 47),
                      (16, 48), (14, 50), (14, 51), (10, 51), (8, 50), (8, 47), (10, 45),
                      (10, 42), (11, 40)])
    restore_hair(body, arm)
    opened = split_eyes(eyes)
    shut = split_eyes(closed)
    check = Image.new("RGBA", body.size)
    for cel in (*legs, body, arm, *opened):
        check.alpha_composite(cel)
    assert check.tobytes() == expected.tobytes()
    return legs, body, arm, opened, shut


def direction(a, b):
    dx, dy = b[0] - a[0], b[1] - a[1]
    distance = math.hypot(dx, dy)
    return dx / distance, dy / distance


def raised_arm(size, elbow, wrist, palm_tip):
    image = Image.new("RGBA", size)
    d = ImageDraw.Draw(image)
    shoulder = (15, 39)
    axis = direction(wrist, palm_tip)
    cuff_axis = direction(elbow, wrist)
    bicep_axis = direction(shoulder, elbow)

    def at(center, vector, length, lateral):
        x, y = vector
        return round(center[0] + x * length - y * lateral), round(center[1] + y * length + x * lateral)

    # Keep fingers compact and let the sleeve describe the main gesture.
    palm = [(-1, -1), (0, -2), (2, -2), (2, -1), (4, -1), (4, 1), (3, 2), (0, 2), (-1, 1)]
    d.polygon([at(wrist, axis, a, b) for a, b in palm], fill=SKIN, outline=SKIN_INK)
    d.line([at(wrist, axis, 1, 1), at(wrist, axis, 2, 1)], fill=SKIN_SHADE)
    sleeve = [at(shoulder, bicep_axis, -2, -2), at(shoulder, bicep_axis, -1, -4),
              at(elbow, cuff_axis, 0, -4), at(wrist, cuff_axis, 0, -2),
              at(wrist, cuff_axis, 0, 2), at(elbow, cuff_axis, 0, 3),
              at(shoulder, bicep_axis, -1, 4), at(shoulder, bicep_axis, -2, 2)]
    d.polygon(sleeve, SLEEVE, outline=INK)
    d.line([at(shoulder, bicep_axis, 0, 2), at(elbow, cuff_axis, 0, 2),
            at(wrist, cuff_axis, -1, 1)], fill=FOLD, width=2)
    d.line([at(wrist, cuff_axis, 0, -2), at(wrist, cuff_axis, 0, 2)], fill=CUFF, width=2)
    d.point(at(shoulder, bicep_axis, 0, -2), DEEP_FOLD)
    return image


def pose_leg(cel, dx, lift):
    if not dx and not lift:
        return cel
    x0, y0, x1, y1 = cel.getbbox()
    result = Image.new("RGBA", cel.size)
    for y in range(y0, y1):
        t = (y - y0) / (y1 - 1 - y0)
        strip = cel.crop((x0, y, x1, y + 1))
        result.alpha_composite(strip, (x0 + round(t * dx), y - round(t * lift)))
    return result


def place(cel, offset):
    image = Image.new("RGBA", SIZE)
    image.alpha_composite(cel, (ORIGIN[0] + offset[0], ORIGIN[1] + offset[1]))
    return image


def animation(source, blinking, out):
    legs, body, arm, eyes, closed = character(source, blinking)
    arm_poses = {
        "lower": raised_arm(body.size, (11, 41), (8, 45), (6, 47)),
        "out": raised_arm(body.size, (10, 41), (5, 39), (2, 38)),
        "up": raised_arm(body.size, (10, 42), (5, 35), (3, 32)),
        "tilt": raised_arm(body.size, (10, 42), (6, 35), (7, 31)),
    }
    files = {}
    (out / "cels").mkdir(parents=True, exist_ok=True)
    poses = {}

    def pose(name, *, gesture=None, eyelids=eyes, offset=(0, 0), feet=((0, 0), (0, 0))):
        left, right = [pose_leg(cel, *motion) for cel, motion in zip(legs, feet)]
        cels = (left, right, body, arm if gesture is None else arm_poses[gesture], *eyelids)
        names = {}
        for i, (layer_name, cel) in enumerate(zip(LAYERS, cels)):
            placed = place(cel, offset)
            key = placed.tobytes()
            if key not in files:
                stem = f"cels/cel-{len(files):03d}.png"
                placed.save(out / stem)
                files[key] = stem
            names[layer_name] = files[key]
        poses[name] = names

    pose("rest")
    pose("eyes-closed", eyelids=closed)
    pose("idle-breath", offset=(0, -1), feet=((0, -1), (0, -1)))
    for gesture in arm_poses:
        pose("arm-" + gesture, gesture=gesture)

    for name, offset, feet in (
        ("left-contact", (-1, 0), ((-1, 0), (1, 1))),
        ("left-down", (-1, 1), ((-1, 1), (1, 3))),
        ("right-pass", (0, 0), ((0, 0), (1, 4))),
        ("right-up", (0, -1), ((0, -1), (1, 2))),
        ("right-contact", (1, 0), ((-1, 1), (1, 0))),
        ("right-down", (1, 1), ((-1, 3), (1, 1))),
        ("left-pass", (0, 0), ((-1, 4), (0, 0))),
        ("left-up", (0, -1), ((-1, 2), (0, -1))),
    ):
        pose(name, offset=offset, feet=feet)

    pose("crouch", offset=(0, 2), feet=((-1, 2), (1, 2)))
    pose("takeoff", offset=(0, -3), feet=((-1, 0), (1, 1)), gesture="lower")
    pose("air-top", offset=(0, -7), feet=((-1, 2), (1, 2)), gesture="out")
    pose("air-fall", offset=(0, -4), feet=((-1, 1), (1, 0)), gesture="lower")
    pose("land", offset=(0, 1), feet=((-1, 1), (1, 1)))

    def action(name, steps, loop=True):
        return {"name": name, "loop": loop, "frames": [{"pose": item, "duration_ms": ms} for item, ms in steps]}

    actions = [
        action("idle", [("rest", 700), ("idle-breath", 400), ("rest", 300), ("eyes-closed", 100), ("rest", 650)]),
        action("wave", [("rest", 450), ("arm-lower", 150), ("arm-out", 150), ("arm-up", 200),
                        ("arm-tilt", 180), ("arm-up", 180), ("arm-tilt", 180), ("arm-up", 180),
                        ("arm-out", 150), ("arm-lower", 150), ("rest", 450)], False),
        action("step", [(item, ms) for item, ms in zip(
            ("left-contact", "left-down", "right-pass", "right-up",
             "right-contact", "right-down", "left-pass", "left-up"),
            (130, 100, 150, 120, 130, 100, 150, 120))]),
        action("hop", [("rest", 350), ("crouch", 160), ("takeoff", 90), ("air-top", 130),
                       ("air-fall", 90), ("land", 90), ("crouch", 100), ("rest", 450)], False),
    ]
    doc = {"format": FORMAT, "size": SIZE, "layers": LAYERS, "poses": poses, "actions": actions}
    (out / "timeline.json").write_text(json.dumps(doc, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--idle", required=True, type=Path)
    parser.add_argument("--blink", required=True, type=Path)
    parser.add_argument("--out", required=True, type=Path)
    args = parser.parse_args()
    animation(args.idle, args.blink, args.out)


if __name__ == "__main__":
    main()
