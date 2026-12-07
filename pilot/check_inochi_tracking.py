"""Drive a local Inochi Session VMC receiver and read actual Spout frames from OBS."""

import argparse
import base64
import hashlib
import io
import json
import math
from pathlib import Path
import socket
import struct
import threading

from PIL import Image, ImageChops
from websockets.sync.client import connect


SIGNALS = ("eyeBlinkRight", "eyeBlinkLeft", "jawOpen", "eyeLookInLeft",
           "eyeLookOutLeft", "eyeLookUpLeft", "eyeLookDownLeft")
POSES = {
    "neutral": {},
    "wink": {"eyeBlinkRight": 1},
    "half-blink": {"eyeBlinkLeft": 0.55, "eyeBlinkRight": 0.55},
    "blink": {"eyeBlinkLeft": 1, "eyeBlinkRight": 1},
    "speak": {"jawOpen": 0.8},
    "gaze": {"eyeLookOutLeft": 0.75, "eyeLookUpLeft": 0.75},
    "blink-gaze": {"eyeBlinkLeft": 1, "eyeBlinkRight": 1, "eyeLookOutLeft": 0.75, "eyeLookUpLeft": 0.75},
    "reset": {},
}
HEAD_POSES = {
    "tilt-left": ((-25, 0, 0), {}),
    "tilt-right": ((25, 0, 0), {}),
    "nod-up": ((0, 24, 0), {}),
    "nod-down": ((0, -24, 0), {}),
    "turn-left": ((0, 0, -28), {}),
    "turn-right": ((0, 0, 28), {}),
    "head-blink": ((18, 13, 21), POSES["blink"]),
    "head-blink-gaze": ((18, 13, 21), POSES["blink-gaze"]),
}


def sha64(value):
    return base64.b64encode(hashlib.sha256(value.encode()).digest()).decode()


class OBS:
    def __init__(self, ws, config):
        self.ws = ws
        self.index = 0
        hello = json.loads(ws.recv(timeout=8))
        if hello.get("op") != 0:
            raise RuntimeError("OBS did not send a hello")
        payload = {"rpcVersion": 1, "eventSubscriptions": 0}
        if auth := hello["d"].get("authentication"):
            secret = sha64(config["server_password"] + auth["salt"])
            payload["authentication"] = sha64(secret + auth["challenge"])
        ws.send(json.dumps({"op": 1, "d": payload}))
        if json.loads(ws.recv(timeout=8)).get("op") != 2:
            raise RuntimeError("OBS rejected WebSocket identification")

    def request(self, name, **args):
        self.index += 1
        self.ws.send(json.dumps({"op": 6, "d": {
            "requestId": str(self.index), "requestType": name, "requestData": args,
        }}))
        reply = json.loads(self.ws.recv(timeout=15))
        if reply.get("op") != 7 or reply["d"]["requestId"] != str(self.index):
            raise RuntimeError("Unexpected OBS response")
        d = reply["d"]
        if not d["requestStatus"]["result"]:
            raise RuntimeError(f"{name}: {d['requestStatus']}")
        return d.get("responseData", {})


def osc_string(value):
    data = value.encode() + b"\0"
    return data + b"\0" * (-len(data) % 4)


def vmc_blendshape(name, value):
    return osc_string("/VMC/Ext/Blend/Val") + osc_string(",sf") + osc_string(name) + struct.pack(">f", value)


def vmc_head(roll, pitch, yaw):
    half_angles = [math.radians(angle) / 2 for angle in (roll, pitch, yaw)]
    cr, cp, cy = map(math.cos, half_angles)
    sr, sp, sy = map(math.sin, half_angles)
    w = cr * cp * cy + sr * sp * sy
    x = sr * cp * cy - cr * sp * sy
    y = cr * sp * cy + sr * cp * sy
    z = cr * cp * sy - sr * sp * cy
    # facetrack-d maps VMC quaternion components to (w, -z, x, -y).
    return (osc_string("/VMC/Ext/Bone/Pos") + osc_string(",sfffffff") + osc_string("Head")
            + struct.pack(">7f", 0, 0, 0, y, -z, -x, w))


def capture_pose(obs, source, port, values, angles=None, *, settle_samples=22):
    packets = [vmc_blendshape(key, values.get(key, 0)) for key in dict.fromkeys((*SIGNALS, *values))]
    if angles is not None:
        packets.append(vmc_head(*angles))
    stopping = threading.Event()
    started = threading.Event()

    def feed():
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sender:
            for i in range(360):
                for packet in packets:
                    sender.sendto(packet, ("127.0.0.1", port))
                if i == settle_samples:
                    started.set()
                if stopping.wait(1 / 40):
                    break

    thread = threading.Thread(target=feed, daemon=True)
    thread.start()
    try:
        if not started.wait(max(3, settle_samples / 25 + 2)):
            raise RuntimeError("Local VMC sender did not settle")
        reply = obs.request("GetSourceScreenshot", sourceName=source, imageFormat="png")
        return base64.b64decode(reply["imageData"].split(",", 1)[1])
    finally:
        stopping.set()
        thread.join(timeout=2)


def summarize_difference(base, frame):
    if frame.size != base.size:
        raise RuntimeError("OBS screenshot dimensions changed during tracking")
    # Part and pose checks count one pixel regardless of how many channels changed.
    difference = ImageChops.difference(base, frame)
    channels = difference.split()
    mask = ImageChops.lighter(ImageChops.lighter(channels[0], channels[1]),
                              ImageChops.lighter(channels[2], channels[3]))
    return {"changed_pixels": sum(mask.histogram()[1:]), "bounds": mask.getbbox()}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--obs-config", type=Path, required=True, help="config.json for the test instance of OBS WebSocket")
    parser.add_argument("--vmc-port", type=int, required=True)
    parser.add_argument("--sender", default="Inochi Session")
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--head", action="store_true", help="exercise the model's Head bone bindings")
    parser.add_argument("--settle-samples",type=int,default=22,help="40 Hz VMC samples to wait for pendulums before sampling")
    args = parser.parse_args()
    if not 1<=args.settle_samples<=320:
        parser.error("--settle-samples must be 1..320")
    args.out.mkdir(parents=True, exist_ok=False)
    config = json.loads(args.obs_config.read_bytes())
    scene = "Dezirobroso tracking check"
    source = "Peach Fairy · Spout"
    frames = {}
    with connect(f"ws://127.0.0.1:{config['server_port']}", open_timeout=6, max_size=24 << 20) as ws:
        obs = OBS(ws, config)
        version = obs.request("GetVersion")["obsVersion"]
        scene_list = obs.request("GetSceneList")
        if all(item["sceneName"] != scene for item in scene_list["scenes"]):
            obs.request("CreateScene", sceneName=scene)
        if all(item["inputName"] != source for item in obs.request("GetInputList")["inputs"]):
            obs.request("CreateInput", sceneName=scene, inputName=source, inputKind="spout_capture",
                        inputSettings={"spoutsenders": args.sender, "compositemode": 4})
        else:
            obs.request("SetInputSettings", inputName=source,
                        inputSettings={"spoutsenders": args.sender, "compositemode": 4}, overlay=True)
        obs.request("SetCurrentProgramScene", sceneName=scene)
        senders = obs.request("GetInputPropertiesListPropertyItems", inputName=source,
                              propertyName="spoutsenders")["propertyItems"]
        if not any(item.get("itemValue") == args.sender for item in senders):
            raise RuntimeError(f"OBS did not find {args.sender!r} among its Spout senders")
        zero = (0, 0, 0) if args.head else None
        plan = {name: (zero, values) for name, values in POSES.items() if name != "reset"}
        if args.head:
            plan.update(HEAD_POSES)
        plan["reset"] = (zero, {})
        for name, (angles, values) in plan.items():
            data = capture_pose(obs, source, args.vmc_port, values, angles, settle_samples=args.settle_samples)
            (args.out / f"{name}.png").write_bytes(data)
            frames[name] = Image.open(io.BytesIO(data)).convert("RGBA")

    base = frames["neutral"]
    alpha = base.getchannel("A")
    comparisons = {name: summarize_difference(base, frame) for name, frame in frames.items() if name != "neutral"}
    blink_gaze = summarize_difference(frames["blink"], frames["blink-gaze"])
    result = {
        "obs": version, "spout_sender": args.sender, "vmc_port": args.vmc_port, "settle_samples":args.settle_samples,
        "frame_size": base.size, "visible_bounds": alpha.getbbox(), "alpha_range": alpha.getextrema(),
        "poses": comparisons, "gaze_while_closed": blink_gaze,
    }
    passed = (alpha.getextrema() == (0, 255) and comparisons["reset"]["changed_pixels"] == 0
              and all(item["changed_pixels"] > 0 for name, item in comparisons.items() if name != "reset")
              and blink_gaze["changed_pixels"] == 0)
    if args.head:
        closed = summarize_difference(frames["head-blink"], frames["head-blink-gaze"])
        distinct = {motion: summarize_difference(frames[f"{motion}-{a}"], frames[f"{motion}-{b}"])
                    for motion, a, b in (("tilt", "left", "right"), ("nod", "up", "down"), ("turn", "left", "right"))}
        result["head_gaze_while_closed"] = closed
        result["opposite_head_poses"] = distinct
        passed = passed and closed["changed_pixels"] == 0 and all(p["changed_pixels"] > 0 for p in distinct.values())
    result["status"] = "passed" if passed else "pose_checks_failed"
    (args.out / "validation.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(result))
    return 0 if passed else 1


if __name__ == "__main__":
    raise SystemExit(main())
