"""Verify an isolated Inochi Session and OBS pipeline over loopback RTMP."""

import argparse
import base64
import hashlib
import io
import json
from pathlib import Path
import socket
import struct
import subprocess
import time

from PIL import Image, ImageChops
from websockets.sync.client import connect

from check_inochi_tracking import OBS


def file_record(path):
    return {"path": str(path), "sha256": hashlib.sha256(path.read_bytes()).hexdigest()}


def read_packets(path):
    data = memoryview(path.read_bytes())
    offset = 0
    packets = []
    while offset < len(data):
        if len(data) - offset < 4:
            raise ValueError("Incomplete packet size")
        length = struct.unpack_from(">I", data, offset)[0]
        offset += 4
        if length == 0 or length > 65507 or offset + length > len(data):
            raise ValueError("Invalid UDP packet data")
        packets.append(data[offset : offset + length])
        offset += length
    if not packets:
        raise ValueError("Empty tracker packet file")
    return packets


def inspect_capture(raw, preview):
    subprocess.run([
        "ffmpeg", "-v", "error", "-xerror", "-nostdin", "-n", "-i", str(raw),
        "-map", "0:v:0", "-c:v", "copy", "-movflags", "+faststart", str(preview),
    ], check=True)
    probe = subprocess.run([
        "ffprobe", "-v", "error", "-count_frames", "-show_entries",
        "stream=codec_type,codec_name,width,height,r_frame_rate,nb_read_frames:format=duration",
        "-of", "json", str(raw),
    ], check=True, capture_output=True)
    return json.loads(probe.stdout)


def motion_difference(path, width):
    # Compare only the face in the test close-up. Ignore low H.264 variation.
    w, h = 160, 160
    x, y = width // 2 - w // 2, 245
    samples = subprocess.run([
        "ffmpeg", "-v", "error", "-xerror", "-nostdin", "-i", str(path),
        "-vf", f"fps=5,crop={w}:{h}:{x}:{y}", "-f", "rawvideo", "-pix_fmt", "gray", "-",
    ], check=True, capture_output=True).stdout
    size = w * h
    if len(samples) < 3 * size or len(samples) % size:
        raise RuntimeError("Too few decoded frames to verify motion")
    neutral = Image.frombytes("L", (w, h), samples[:size])
    changes = []
    for offset in range(size, len(samples), size):
        image = Image.frombytes("L", (w, h), samples[offset : offset + size])
        changes.append(sum(ImageChops.difference(neutral, image).histogram()[25:]))
    return max(changes)


def trace_stream(obs, source, args, packets, capture, log, scene, *, reframe=True):
    past_service = obs.request("GetStreamServiceSettings")
    if not past_service["streamServiceSettings"]:
        past_service = {"streamServiceType": "rtmp_custom", "streamServiceSettings": {"server": "", "key": ""}}
    server = f"rtmp://127.0.0.1:{args.rtmp_port}/live"
    settings = {"server": server, "key": "dezirobroso-local-test"}
    if reframe:
        item = next(i for i in obs.request("GetSceneItemList", sceneName=scene)["sceneItems"]
                    if i["sourceName"] == source)
        keep_transform = {k: item["sceneItemTransform"][k] for k in ("positionX", "positionY", "scaleX", "scaleY")}
        obs.request("SetSceneItemTransform", sceneName=scene, sceneItemId=item["sceneItemId"],
                    sceneItemTransform={"positionX": -725, "positionY": -115, "scaleX": 2.45, "scaleY": 2.45})
    try:
        obs.request("SetStreamServiceSettings", streamServiceType="rtmp_custom", streamServiceSettings=settings)
        actual = obs.request("GetStreamServiceSettings")
        if actual["streamServiceType"] != "rtmp_custom" or any(
            actual["streamServiceSettings"].get(key) != value for key, value in settings.items()
        ):
            raise RuntimeError("OBS destination does not match the loopback test")
        with log.open("wb") as stream_log, subprocess.Popen([
            "ffmpeg", "-hide_banner", "-loglevel", "info", "-nostdin",
            "-listen", "1", "-timeout", "15", "-i", f"{server}/{settings['key']}",
            "-map", "0", "-c", "copy", "-f", "flv", "-n", str(capture),
        ], stdout=stream_log, stderr=subprocess.STDOUT, creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0)) as receiver:
            try:
                time.sleep(0.4)
                if receiver.poll() is not None:
                    raise RuntimeError("The loopback receiver exited before sending")
                obs.request("StartStream")
                deadline = time.monotonic() + 8
                while not obs.request("GetStreamStatus")["outputActive"]:
                    if receiver.poll() is not None or time.monotonic() >= deadline:
                        raise RuntimeError("OBS failed to start a loopback stream")
                    time.sleep(0.2)
                with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sender:
                    start = time.monotonic()
                    for index, data in enumerate(packets):
                        if receiver.poll() is not None:
                            raise RuntimeError("The receiver exited during the stream")
                        sender.sendto(data, ("127.0.0.1", args.tracker_port))
                        time.sleep(max(0, start + (index + 1) / args.fps - time.monotonic()))
                stats = obs.request("GetStreamStatus")
                if not stats["outputActive"] or stats["outputBytes"] == 0:
                    raise RuntimeError("OBS did not publish payload bytes")
            finally:
                if obs.request("GetStreamStatus")["outputActive"]:
                    obs.request("StopStream")
                try:
                    receiver.wait(timeout=12)
                except subprocess.TimeoutExpired:
                    receiver.terminate()
                    receiver.wait(timeout=5)
            return stats, receiver.returncode
    finally:
        obs.request("SetStreamServiceSettings", **past_service)
        if reframe:
            obs.request("SetSceneItemTransform", sceneName=scene, sceneItemId=item["sceneItemId"],
                        sceneItemTransform=keep_transform)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--obs-config", type=Path, required=True)
    parser.add_argument("--packets", type=Path, required=True, help="length-prefixed tracker datagrams")
    parser.add_argument("--tracker-port", type=int, required=True)
    parser.add_argument("--fps", type=int, default=20)
    parser.add_argument("--rtmp-port", type=int, default=43457)
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    if args.fps < 1 or not all(1 <= port <= 65535 for port in (args.tracker_port, args.rtmp_port)):
        parser.error("fps and ports must be valid positive values")
    args.out.mkdir(parents=True, exist_ok=False)
    config = json.loads(args.obs_config.read_bytes())
    packets = read_packets(args.packets)
    capture = args.out / "receiver.flv"
    preview = args.out / "stream-preview.mp4"
    scene = "Dezirobroso tracking check"
    with connect(f"ws://127.0.0.1:{config['server_port']}", open_timeout=5, max_size=24 << 20) as conn:
        obs = OBS(conn, config)
        version = obs.request("GetVersion")["obsVersion"]
        if (obs.request("GetStreamStatus")["outputActive"] or obs.request("GetRecordStatus")["outputActive"]
                or any(obs.request("GetSpecialInputs").values())):
            raise RuntimeError("Use an isolated OBS session with capture outputs and audio inputs idle")
        if obs.request("GetCurrentProgramScene")["currentProgramSceneName"] != scene:
            raise RuntimeError("Select the local test scene before sending")
        inputs = obs.request("GetInputList")["inputs"]
        if any(i["inputKind"] not in {"spout_capture", "color_source_v3"} for i in inputs):
            raise RuntimeError("Unexpected source in the isolated scene")
        source = next(i["inputName"] for i in inputs if i["inputKind"] == "spout_capture")
        shot = obs.request("GetSourceScreenshot", sourceName=source, imageFormat="png")
        raw = base64.b64decode(shot["imageData"].split(",", 1)[1])
        alpha = Image.open(io.BytesIO(raw)).convert("RGBA").getchannel("A").getextrema()
        if alpha != (0, 255):
            raise RuntimeError("OBS did not receive a transparent character source")
        stats, receiver_exit = trace_stream(obs, source, args, packets, capture, args.out / "receiver.log", scene)

    probe = inspect_capture(capture, preview)
    video = next(stream for stream in probe["streams"] if stream["codec_type"] == "video")
    decoded_motion = motion_difference(preview, video["width"])
    passed = (video["codec_name"] == "h264" and int(video["nb_read_frames"]) >= 200
              and float(probe["format"]["duration"]) >= 7 and decoded_motion >= 500)
    result = {
        "status": "verified" if passed else "capture_failed",
        "obs": version, "transport": "RTMP loopback", "spout_source_alpha_range": alpha,
        "output_bytes": stats["outputBytes"], "obs_skipped_frames": stats["outputSkippedFrames"],
        "receiver_exit": receiver_exit, "tracker_packets": len(packets), "decoded_face_changes_at_peak": decoded_motion,
        "packets": file_record(args.packets), "received_stream": file_record(capture),
        "preview": file_record(preview), "readback": probe,
    }
    (args.out / "validation.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(result))
    return 0 if passed else 1


if __name__ == "__main__":
    raise SystemExit(main())
