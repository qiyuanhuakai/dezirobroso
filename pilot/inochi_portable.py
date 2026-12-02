"""Build and validate reversible Windows settings shipped beside an Inochi puppet."""

import hashlib
import json
from pathlib import Path


LAUNCHER = "Start Session.ps1"
SESSION_SETTINGS = "session-settings.json"
OBS_PROFILE = "Dezirobroso OBS Profile"
SETUP_FILES = (LAUNCHER, SESSION_SETTINGS, OBS_PROFILE + "/basic.ini")
SETUP_VERSION = 2
OBS_FPS_SETUP_VERSION = 3
DEFAULT_OBS_FPS = 60
OBS_FRAME_RATES = (30, 60)
LAUNCHER_SOURCES = {1: "start_inochi_session.ps1", 2: "start_inochi_session_v2.ps1", 3: "start_inochi_session_v2.ps1"}
TRACKING_OPTIONS = {
    "vmc": ("VMC Receiver", "port", "address", 39540),
    "openseeface": ("OpenSeeFace", "osf_bind_port", "osf_bind_ip", 11573),
}


def portable_setup_files(session_size, obs_size, tracker, port, *, version=None, fps=DEFAULT_OBS_FPS):
    if type(fps) is not int or fps not in OBS_FRAME_RATES:
        raise ValueError("Choose 30 or 60 FPS for the OBS profile")
    if version is None:
        version = SETUP_VERSION if fps == DEFAULT_OBS_FPS else OBS_FPS_SETUP_VERSION
    if type(version) is not int or version not in LAUNCHER_SOURCES:
        raise ValueError("The portable setup has an unsupported version")
    if version < OBS_FPS_SETUP_VERSION and fps != DEFAULT_OBS_FPS:
        raise ValueError("This portable setup version requires 60 FPS")
    width, height = session_size
    ow, oh = obs_size
    if any(type(value) is not int or not 240 <= value <= 8192 for value in (width, height, ow, oh)):
        raise ValueError("The portable setup has unsupported video dimensions")
    sources = []
    if tracker is not None:
        if tracker not in TRACKING_OPTIONS:
            raise ValueError("Choose VMC or OpenSeeFace for the Session preset")
        name, port_key, address_key, default_port = TRACKING_OPTIONS[tracker]
        port = default_port if port is None else port
        if type(port) is not int or not 1024 <= port <= 65535:
            raise ValueError("The Session tracking port must be from 1024 to 65535")
        sources.append({"type": name, "options": {port_key: str(port), address_key: "127.0.0.1"}})
    elif port is not None:
        raise ValueError("Choose a tracker before setting its port")
    settings = {
        "window": {"width": width, "height": height},
        "space": {"zones": [{"name": "Live", "sources": sources}]},
        "bgColor": [0, 0, 0, 0],
        "shouldPostProcess": False,
    }
    obs = f"""[General]
Name=Dezirobroso {ow}x{oh} {fps}fps

[Video]
BaseCX={ow}
BaseCY={oh}
OutputCX={ow}
OutputCY={oh}
FPSType=2
FPSNum={fps}
FPSDen=1
ColorFormat=NV12
ColorSpace=709
ColorRange=Partial

[Output]
Mode=Simple

[SimpleOutput]
RecQuality=HQ
RecEncoder=x264_lowcpu
RecFormat2=mkv
"""
    files = {
        LAUNCHER: Path(__file__).with_name(LAUNCHER_SOURCES[version]).read_text(encoding="utf-8").encode(),
        SESSION_SETTINGS: (json.dumps(settings, indent=2) + "\n").encode(),
        OBS_PROFILE + "/basic.ini": obs.encode(),
    }
    entry = {"version": version, "tracker": tracker, "port": port,
             "sha256": {name: hashlib.sha256(bytes_).hexdigest() for name, bytes_ in files.items()}}
    if version >= OBS_FPS_SETUP_VERSION:
        entry["fps"] = fps
    return entry, files


def verify_portable_setup(archive, manifest):
    record = manifest.get("portable_setup")
    entries = archive.namelist()
    if "portable_setup" not in manifest and not any(name in entries for name in SETUP_FILES):
        return False
    if not isinstance(record, dict) or not isinstance(manifest.get("obs_scene"), dict):
        raise ValueError("The Windows setup files need a portable setup manifest and an OBS scene")
    scene = manifest["obs_scene"]
    expected, files = portable_setup_files(scene["session_size"], scene["obs_size"], record.get("tracker"),
                                           record.get("port"), version=record.get("version"),
                                           fps=record.get("fps", DEFAULT_OBS_FPS))
    if record != expected:
        raise ValueError("The Windows setup does not match the recorded Session and OBS settings")
    for name, content in files.items():
        if entries.count(name) != 1 or archive.getinfo(name).file_size != len(content) or archive.read(name) != content:
            raise ValueError(f"The Windows setup file {name} does not match the portable setup manifest")
    return True
