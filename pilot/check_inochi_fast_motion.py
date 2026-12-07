"""Record a rapid local VMC sequence through Inochi Session and OBS."""

import argparse
import io
import json
import math
from pathlib import Path
import socket
import subprocess
import time

from PIL import Image, ImageChops, ImageStat
from websockets.sync.client import connect

from check_inochi_tracking import OBS, SIGNALS, capture_pose, summarize_difference, vmc_blendshape, vmc_head


FPS = 60
ACTIVE_SECONDS = 6
SCENE = "Dezirobroso tracking check"
FULL_SCENE = "桃花精灵 · 全身展示"
SOURCE = "Peach Fairy · Spout"


def ramp(unit):
    t = min(max(unit, 0), 1)
    return t * t * (3 - 2 * t)


def pulse(t, center):
    return ramp(1 - abs(t - center) / .1)


def motion(t, daily=False):
    strength = ramp(t / .38) * ramp((ACTIVE_SECONDS - t) / .45)
    tempo = .74 if daily else 1
    roll = strength * 17 * math.sin(math.tau * 1.12 * tempo * t)
    pitch = strength * 12 * math.sin(math.tau * .86 * tempo * t)
    yaw = strength * 18 * math.sin(math.tau * .78 * tempo * t)
    blink_times = (1.32, 3.60, 5.11) if daily else (1.02, 2.16, 3.45, 4.62, 5.24)
    blinks = max(pulse(t, at) for at in blink_times)
    gaze = strength * .60 * math.sin(math.tau * 1.1 * tempo * t)
    breath = .5 - .5 * math.cos(math.tau * 3.7 * tempo * t)
    phrasing = 1 - .8 * ramp(1 - abs(t - 3.08) / .37) if daily else 1
    return (roll, pitch, yaw), {
        "eyeBlinkRight": blinks if daily else max(blinks, pulse(t, 3.00)),
        "eyeBlinkLeft": blinks,
        "jawOpen": strength * .72 * breath * phrasing,
        "eyeLookInLeft": max(0, -gaze), "eyeLookOutLeft": max(0, gaze),
        "eyeLookUpLeft": strength * .40 * max(0, math.sin(math.tau * .68 * t)),
    }


def send_sequence(port, daily=False):
    frame_count = (ACTIVE_SECONDS + 2) * FPS
    origin = time.perf_counter()
    ticks = []
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sender:
        for frame in range(frame_count):
            t = frame / FPS - 1
            angles, signals = motion(t, daily) if 0 <= t < ACTIVE_SECONDS else ((0, 0, 0), {})
            ticks.append(time.perf_counter())
            for packet in (*(vmc_blendshape(key, signals.get(key, 0)) for key in SIGNALS), vmc_head(*angles)):
                sender.sendto(packet, ("127.0.0.1", port))
            delay = origin + (frame + 1) / FPS - time.perf_counter()
            if delay > 0:
                time.sleep(delay)
    gaps = sorted(1e3 * (b - a) for a, b in zip(ticks, ticks[1:]))
    return {"samples": len(ticks), "target_hz": FPS, "gap_ms_p95": round(gaps[int(.95 * len(gaps))], 2)}


def check_video(path, bounds, canvas, head_fraction=.23):
    width, height = 512, 480
    x0, y0, x1, y1 = bounds
    x_scale, y_scale = width / canvas[0], height / canvas[1]
    head = (round(x0 * x_scale), round(y0 * y_scale), round(x1 * x_scale),
            round((y0 + (y1 - y0) * head_fraction) * y_scale))
    frames = 0
    changes = []
    previous = None
    command = ["ffmpeg", "-v", "error", "-i", str(path), "-an", "-vf", f"scale={width}:{height},format=gray",
               "-f", "rawvideo", "pipe:1"]
    with subprocess.Popen(command, stdout=subprocess.PIPE) as exec_process:
        while data := exec_process.stdout.read(width * height):
            frame = Image.frombytes("L", (width, height), data).crop(head)
            frames += 1
            if previous is not None:
                changes.append(ImageStat.Stat(ImageChops.difference(previous, frame)).mean[0])
            previous = frame
        if exec_process.wait():
            raise RuntimeError("FFmpeg did not decode the complete motion preview")
    # Ignore the quiet lead-in, tail and the encoder start boundary.
    activity = changes[2 * FPS:6 * FPS]
    significant = [value > .10 for value in activity]
    longest_hold, held = 0, 0
    for changed in significant:
        held = 0 if changed else held + 1
        longest_hold = max(held, longest_hold)
    ordered = sorted(activity)
    return {"decoded_frames": frames, "measured_frames": len(activity),
            "head_frame_difference_p90": round(ordered[int(.9 * (len(ordered) - 1))], 4) if ordered else None,
            "frames_with_head_motion": sum(significant), "longest_head_hold_frames": longest_hold}


def wait_for_recording(obs, path):
    last_size = -1
    steady = 0
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        size = path.stat().st_size if path.is_file() else 0
        if not obs.request("GetRecordStatus")["outputActive"] and size > 0 and size == last_size:
            steady += 1
            if steady == 4:
                return
        else:
            steady = 0
        last_size = size
        time.sleep(.25)
    raise RuntimeError("OBS did not finish writing the recording")


def frame_bust(obs, source, bounds, manifest=None, crop_y=620):
    width, height = 1280, 720
    left, top, right, bottom = bounds
    headroom, bleed = 29, 57
    if manifest is None:
        scale = (height + bleed - headroom) / (bottom - top)
    else:
        boxes = [part["texture_bounds_xywh"] for part in manifest["model_details"]["parts"]]
        model_top = min(box[1] for box in boxes)
        model_bottom = max(box[1] + box[3] for box in boxes)
        if not model_top < crop_y < model_bottom:
            raise ValueError("The broadcast crop must be inside the full model")
        crop_fraction = (crop_y - model_top) / (model_bottom - model_top)
        scale = (height - headroom) / ((bottom - top) * crop_fraction)
        bleed = round((bottom - top) * scale + headroom - height)
    x = width / 2 - (left + right) / 2 * scale
    y = headroom - top * scale
    obs.request("SetSceneItemTransform", sceneName=SCENE, sceneItemId=source,
                sceneItemTransform={"positionX": x, "positionY": y, "scaleX": scale, "scaleY": scale})
    visible = (round(left * scale + x), headroom, round(right * scale + x), height)
    return (width, height), visible, {"headroom_px": headroom, "bottom_bleed_px": bleed, "source_scale": scale,
                                     "source_position_xy": (x, y), "artwork_crop_y": crop_y if manifest else None}


def prepare_full_scene(obs, bounds, stage_name):
    scenes = obs.request("GetSceneList")["scenes"]
    if not any(scene["sceneName"] == FULL_SCENE for scene in scenes):
        obs.request("CreateScene", sceneName=FULL_SCENE)
    items = {item["sourceName"]: item["sceneItemId"] for item in
             obs.request("GetSceneItemList", sceneName=FULL_SCENE)["sceneItems"]}
    for name in (stage_name, SOURCE):
        if name not in items:
            items[name] = obs.request("CreateSceneItem", sceneName=FULL_SCENE, sourceName=name)["sceneItemId"]
    left, top, right, bottom = bounds
    scale = 656 / (bottom - top)
    obs.request("SetSceneItemTransform", sceneName=FULL_SCENE, sceneItemId=items[SOURCE],
                sceneItemTransform={"positionX": 640 - (left + right) * scale / 2,
                                    "positionY": 32 - top * scale, "scaleX": scale, "scaleY": scale})
    fit_backdrop(obs, FULL_SCENE, items[stage_name])


def fit_backdrop(obs, scene, item):
    obs.request("SetSceneItemTransform", sceneName=scene, sceneItemId=item,
                sceneItemTransform={"positionX": 0, "positionY": 0, "scaleX": 1, "scaleY": 1})
    obs.request("SetSceneItemIndex", sceneName=scene, sceneItemId=item, sceneItemIndex=0)


def check_scene_pair(obs, port, out):
    def frame(scene, name, angles=(0, 0, 0), expression=None):
        obs.request("SetCurrentProgramScene", sceneName=scene)
        data = capture_pose(obs, scene, port, expression or {}, angles)
        (out / f"{name}.png").write_bytes(data)
        return Image.open(io.BytesIO(data)).convert("RGBA")

    def character_bounds(image):
        rgb = image.convert("RGB")
        field = Image.new("RGB", image.size, rgb.getpixel((0, 0)))
        return ImageChops.difference(field, rgb).convert("L").point(lambda n: 255 if n > 8 else 0).getbbox()

    portrait = frame(SCENE, "waist-up")
    full = frame(FULL_SCENE, "full-body")
    action = (12, -6, 10), {"eyeBlinkLeft": 1, "eyeBlinkRight": 1, "jawOpen": .58}
    full_motion = frame(FULL_SCENE, "full-body-moving", *action)
    portrait_motion = frame(SCENE, "waist-up-moving", *action)
    returned = frame(SCENE, "waist-up-reset")
    half_bounds, full_bounds = character_bounds(portrait), character_bounds(full)
    half_delta = summarize_difference(portrait, portrait_motion)["changed_pixels"]
    full_delta = summarize_difference(full, full_motion)["changed_pixels"]
    reset_delta = summarize_difference(portrait, returned)["changed_pixels"]
    height = portrait.height
    assert half_bounds and full_bounds and portrait.size == full.size == (1280, 720)
    passed = (half_bounds[1] > 4 and half_bounds[3] == height and 4 < full_bounds[1] < full_bounds[3] < height - 8
              and half_delta > 100 and full_delta > 100 and reset_delta == 0)
    return {"status": "passed" if passed else "scene_check_failed",
            "waist_up_bounds": half_bounds, "full_body_bounds": full_bounds,
            "changed_pixels_waist_up": half_delta, "changed_pixels_full_body": full_delta,
            "reset_changed_pixels": reset_delta}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--obs-config", type=Path, required=True)
    parser.add_argument("--port", type=int, required=True, help="local VMC receiver port")
    parser.add_argument("--neutral", type=Path, required=True, help="transparent OBS frame from the pose check")
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--half-body", action="store_true", help="compose a 16:9 waist-up broadcast preview")
    parser.add_argument("--manifest", type=Path, help="use a full-body model and crop its output instead of its parts")
    parser.add_argument("--crop-y", type=int, default=620, help="visible lower edge in artwork coordinates")
    parser.add_argument("--daily", action="store_true", help="send a conversational rather than a stress-test cadence")
    parser.add_argument("--scene-check", action="store_true", help="capture both broadcast scenes and check motion after switching")
    args = parser.parse_args()
    if args.manifest and not args.half_body:
        parser.error("--manifest requires --half-body")
    if args.scene_check and not args.manifest:
        parser.error("--scene-check requires --manifest")
    manifest = json.loads(args.manifest.read_bytes()) if args.manifest else None
    args.out.mkdir(parents=True, exist_ok=False)
    config = json.loads(args.obs_config.read_bytes())
    with Image.open(args.neutral) as neutral:
        bounds = neutral.getchannel("A").getbbox()
        canvas = neutral.size
    if bounds is None:
        raise ValueError("The neutral OBS capture is blank")
    full_bounds = bounds
    with connect(f"ws://127.0.0.1:{config['server_port']}", open_timeout=6) as ws:
        obs = OBS(ws, config)
        if obs.request("GetStreamStatus")["outputActive"] or obs.request("GetRecordStatus")["outputActive"]:
            raise RuntimeError("The OBS test instance is already outputting")
        for name in set(obs.request("GetSpecialInputs").values()) - {None, ""}:
            obs.request("SetInputMute", inputName=name, inputMuted=True)
            obs.request("SetInputSettings", inputName=name, inputSettings={"device_id": "disabled"}, overlay=True)
        obs.request("SetCurrentProgramScene", sceneName=SCENE)
        inputs = obs.request("GetSceneItemList", sceneName=SCENE)["sceneItems"]
        backdrop = next((item for item in inputs if item["sourceName"] == "Motion check backdrop"), None)
        if any(item["inputKind"] != "spout_capture" and item != backdrop for item in inputs):
            raise RuntimeError("Run the motion test with a fresh pose-check scene")
        framing = None
        if args.half_body:
            canvas = (1280, 720)
        obs.request("SetVideoSettings", fpsNumerator=FPS, fpsDenominator=1, baseWidth=canvas[0], baseHeight=canvas[1],
                    outputWidth=canvas[0], outputHeight=canvas[1])
        if args.half_body:
            source = next(item["sceneItemId"] for item in inputs if item["inputKind"] == "spout_capture")
            canvas, bounds, framing = frame_bust(obs, source, bounds, manifest, args.crop_y)
        video = obs.request("GetVideoSettings")
        stage = backdrop["sceneItemId"] if backdrop else obs.request(
            "CreateInput", sceneName=SCENE, inputName="Motion check backdrop", inputKind="color_source_v3",
            inputSettings={"color": 0xff3c3135, "width": canvas[0], "height": canvas[1]},
        )["sceneItemId"]
        if backdrop:
            obs.request("SetInputSettings", inputName="Motion check backdrop",
                        inputSettings={"width": canvas[0], "height": canvas[1]}, overlay=True)
        fit_backdrop(obs, SCENE, stage)
        if manifest:
            prepare_full_scene(obs, full_bounds, "Motion check backdrop")
        scenes = check_scene_pair(obs, args.port, args.out) if args.scene_check else None
        obs.request("SetRecordDirectory", recordDirectory=str(args.out.resolve()))
        initial = obs.request("GetStats")
        obs.request("StartRecord")
        try:
            time.sleep(.35)
            if not obs.request("GetRecordStatus")["outputActive"]:
                raise RuntimeError("OBS did not start the local recording")
            sender = send_sequence(args.port, args.daily)
            final = obs.request("GetStats")
        finally:
            recording = Path(obs.request("StopRecord")["outputPath"])
            wait_for_recording(obs, recording)
    if recording.parent != args.out.resolve() or not recording.is_file():
        raise RuntimeError("OBS did not save the recording in the requested directory")
    preview = args.out / "motion-preview.mp4"
    subprocess.run(["ffmpeg", "-v", "error", "-i", str(recording), "-map", "0:v:0", "-c:v", "copy",
                    "-movflags", "+faststart", str(preview)], check=True)
    decoded = check_video(preview, bounds, canvas, head_fraction=.41 if args.half_body else .23)
    dropped = {key: final[key] - initial[key] for key in ("renderSkippedFrames", "outputSkippedFrames")}
    passed = (video["fpsNumerator"] == 60 * video["fpsDenominator"] and decoded["decoded_frames"] >= 7.5 * FPS
              and decoded["frames_with_head_motion"] >= 100 and decoded["longest_head_hold_frames"] <= 6
              and sum(dropped.values()) == 0 and (scenes is None or scenes["status"] == "passed"))
    report = {"status": "passed" if passed else "motion_checks_failed", "video": video, "sender": sender,
              "input_sequence": "daily" if args.daily else "stress",
              "decoded": decoded, "obs_skipped_frames": dropped, "preview": str(preview)}
    if framing:
        report["half_body_framing"] = framing
    if scenes:
        report["scene_check"] = scenes
    (args.out / "validation.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(report))
    return 0 if passed else 1


if __name__ == "__main__":
    raise SystemExit(main())
