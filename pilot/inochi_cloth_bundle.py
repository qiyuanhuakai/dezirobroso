"""Package and verify the runtime contract between cloth, INP and Session."""

import hashlib
import json
import math
from pathlib import Path
import subprocess
import tempfile


CLOTH_CONFIG = "cloth.json"
CLOTH_DRIVER = "dezirobroso-cloth.exe"
CLOTH_LAUNCHER = "Start Cloth.ps1"
FILE_LIMITS = {CLOTH_CONFIG: 64 << 10, CLOTH_DRIVER: 32 << 20, CLOTH_LAUNCHER: 4 << 10}
SESSION_BINDINGS = "com.inochi2d.inochi-session.bindings"


def cloth_ports(input_port, session_port):
    ports = (39550 if input_port is None else input_port, 39549 if session_port is None else session_port)
    if any(type(port) is not int or not 1024 <= port <= 65535 for port in ports) or ports[0] == ports[1]:
        raise ValueError("Choose distinct cloth input and Session ports from 1024 to 65535")
    return ports


def cloth_launcher(input_port, session_port):
    return f"""$ErrorActionPreference = 'Stop'
$driver = Join-Path $PSScriptRoot '{CLOTH_DRIVER}'
$config = Join-Path $PSScriptRoot '{CLOTH_CONFIG}'
& $driver run -config $config -input-port {input_port} -session-port {session_port}
if ($LASTEXITCODE -ne 0) {{
    throw "The cloth driver exited with code $LASTEXITCODE."
}}
""".encode("ascii")


def read_limited(path, label, limit):
    with path.open("rb") as stream:
        contents = stream.read(limit + 1)
    if not contents or len(contents) > limit:
        raise ValueError(f"Invalid size for {label}")
    return contents


def inspect_cloth(driver, config):
    if not driver.is_file():
        raise ValueError("Install an up-to-date cloth driver alongside the workbench engine")
    # Run the installed driver to validate the exact bytes, never an executable from a bundle.
    with tempfile.TemporaryDirectory() as folder:
        path = Path(folder) / CLOTH_CONFIG
        path.write_bytes(config)
        result = subprocess.run([str(driver), "inspect", "-config", str(path)], stdin=subprocess.DEVNULL,
                                capture_output=True, timeout=25, encoding="utf-8", errors="replace")
    if result.returncode:
        raise ValueError(f"The installed driver rejected the cloth configuration: {result.stderr.strip()}")
    return json.loads(result.stdout)


def prepare_cloth_package(driver, config_path, input_port, session_port, model_sha256):
    if not driver.is_file():
        raise ValueError("Install an up-to-date cloth driver alongside the workbench engine")
    config = read_limited(config_path, CLOTH_CONFIG, FILE_LIMITS[CLOTH_CONFIG])
    driver_bytes = read_limited(driver, CLOTH_DRIVER, FILE_LIMITS[CLOTH_DRIVER])
    pieces = inspect_cloth(driver, config)
    if read_limited(driver, CLOTH_DRIVER, FILE_LIMITS[CLOTH_DRIVER]) != driver_bytes:
        raise ValueError("The installed cloth driver changed during packaging")
    files = {CLOTH_CONFIG: config, CLOTH_DRIVER: driver_bytes,
             CLOTH_LAUNCHER: cloth_launcher(input_port, session_port)}
    record = {"version": 1, "input_port": input_port, "session_port": session_port, "pieces": pieces,
              "model_sha256": model_sha256,
              "sha256": {name: hashlib.sha256(data).hexdigest() for name, data in files.items()}}
    return record, files


def read_cloth_archive(archive, manifest):
    entries = archive.namelist()
    if "cloth_runtime" not in manifest:
        if any(name in entries for name in FILE_LIMITS) and "cloth-runtime.json" not in entries:
            raise ValueError("The cloth runtime files need a manifest record")
        return None
    record = manifest["cloth_runtime"]
    portable = manifest.get("portable_setup", {})
    if (not isinstance(record, dict) or record.get("version") != 1 or portable.get("tracker") != "vmc"
            or record.get("session_port") != portable.get("port")
            or record.get("model_sha256") != manifest.get("model_sha256")):
        raise ValueError("The cloth runtime needs this model and a matching VMC Session setup")
    ports = cloth_ports(record.get("input_port"), record.get("session_port"))
    hashes = record.get("sha256")
    if (list(ports) != [record.get("input_port"), record.get("session_port")]
            or not isinstance(hashes, dict) or hashes.keys() != FILE_LIMITS.keys()):
        raise ValueError("The cloth runtime manifest needs distinct ports and a hash for every runtime file")
    contents = {}
    for name, limit in FILE_LIMITS.items():
        if entries.count(name) != 1 or not 0 < archive.getinfo(name).file_size <= limit:
            raise ValueError(f"Missing, repeated or oversized cloth runtime file: {name}")
        contents[name] = archive.read(name)
        if hashlib.sha256(contents[name]).hexdigest() != hashes[name]:
            raise ValueError(f"The cloth runtime file {name} does not match the manifest hash")
    if contents[CLOTH_LAUNCHER] != cloth_launcher(*ports):
        raise ValueError("The cloth launcher does not match the recorded ports")
    return contents


def verify_cloth_model(document, manifest, pieces):
    details = manifest["model_details"]
    scale = details.get("raster_scale", 1)
    parts = {part["part_id"]: part for part in details["parts"]}
    prefix = ("drRibbon", "drCloth")
    parameters = [parameter for parameter in document.payload["param"] if parameter["name"].startswith(prefix)]
    by_name = {parameter["name"]: parameter for parameter in parameters}
    mappings = [binding for section, contents in document.ext_sections if section == SESSION_BINDINGS
                for binding in json.loads(contents) if binding["sourceName"].startswith(prefix)]
    by_source = {binding["sourceName"]: binding for binding in mappings}
    names = set()
    if not pieces or len(by_source) != len(mappings) or len(by_name) != len(parameters):
        raise ValueError("The cloth runtime needs unique model parameters and Session mappings")

    for piece in pieces:
        part_id, columns, rows = (piece[key] for key in ("part_id", "columns", "rows"))
        part = parts.get(part_id, {})
        if (part.get("grid") != {"columns": columns, "rows": rows}
                or [p / scale for p in part["texture_bounds_xywh"][2:]] != piece["texture_size_px"]):
            raise ValueError(f"Cloth grid or texture dimensions do not match model part {part_id}")
        distance = scale * piece["max_offset_px"]
        for vertex in piece["vertices"]:
            index = vertex["index"]
            for axis, direction in enumerate("xy"):
                name = vertex[direction]
                parameter = by_name.get(name)
                mapping = by_source.get(name)
                if (parameter is None or mapping is None or name in names or mapping["param"] != parameter["uuid"]
                        or mapping["sourceType"] != "Blendshape" or mapping["bindingType"] != "RatioBinding"
                        or mapping["inRange"] != [0, 1] or mapping["outRange"] != [-1, 1] or mapping["inverse"]):
                    raise ValueError(f"Cloth channel {name} does not match the model's VMC mapping")
                verify_cloth_deformation(parameter, part["node_id"], columns * rows, index, axis, distance)
                names.add(name)
    if names != by_source.keys() or names != by_name.keys():
        raise ValueError("The model and driver have different cloth channels")
    return len(names)


def verify_cloth_deformation(parameter, node, vertices, index, axis, distance):
    bindings = parameter["bindings"]
    if (parameter["min"] != [-1, 0] or parameter["max"] != [1, 1] or parameter["defaults"] != [0, 0]
            or parameter["is_vec2"] or parameter["axis_points"] != [[0, .5, 1], [0]] or len(bindings) != 1):
        raise ValueError(f"Cloth parameter {parameter['name']} needs a neutral key and two opposite endpoint keys")
    binding = bindings[0]
    if (binding["node"] != node or binding["param_name"] != "deform" or binding["isSet"] != [[True]] * 3
            or len(binding["values"]) != 3):
        raise ValueError(f"Cloth parameter {parameter['name']} targets the wrong mesh")
    for amount, frame in zip((-distance, 0, distance), binding["values"]):
        if len(frame) != 1 or len(frame[0]) != vertices or not 0 <= index < vertices:
            raise ValueError(f"Cloth parameter {parameter['name']} has invalid vertex data")
        expected = [[0, 0] for _ in range(vertices)]
        expected[index][axis] = frame[0][index][axis]
        if frame[0] != expected or not math.isclose(expected[index][axis], amount, rel_tol=1e-6, abs_tol=1e-6):
            raise ValueError(f"Cloth parameter {parameter['name']} displaces the wrong vertex or distance")
