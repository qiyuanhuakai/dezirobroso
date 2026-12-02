"""Round-trip opaque palette cells through ordinary editable drawing plans."""

from dataclasses import dataclass
from io import BytesIO
from itertools import groupby
import re
from statistics import median
import string
from uuid import uuid4
from xml.etree import ElementTree
from zipfile import BadZipFile, ZipFile

from PIL import Image


FORMAT = "dezirobroso-pixel-grid-v1"
PROMPT = "Editable palette-grid pixel art"
RGB = re.compile(r"#[0-9a-fA-F]{6}")
RECTANGLE = re.compile(r"M (\d+) (\d+) L (\d+) \2 L \3 (\d+) L \1 \4 Z")
SYMBOLS = string.ascii_uppercase + string.ascii_lowercase + string.digits + string.punctuation.replace(".", "")


def validate_size(width, height, cell_size):
    if type(cell_size) is not int or not 1 <= cell_size <= 64:
        raise ValueError("Cell size must be an integer between 1 and 64")
    if not (1 <= width <= 128 and 1 <= height <= 128 and max(width, height) * cell_size <= 4096):
        raise ValueError("The grid exceeds the canvas limits")


def paint_runs(number, y, row, cell_size):
    x = 0
    for color, run in groupby(row):
        end = x + sum(1 for _ in run)
        if color is not None:
            x1, x2 = x * cell_size, end * cell_size
            y1, y2 = y * cell_size, (y + 1) * cell_size
            yield {"id": f"pixel-{number}-{x}-{y}", "stage": "base", "color": color,
                   "path": f"M {x1} {y1} L {x2} {y1} L {x2} {y2} L {x1} {y2} Z"}
        x = end


def pixel_plan(source, cell_size):
    if not isinstance(source, dict) or source.get("format") != FORMAT:
        raise ValueError("Expected a dezirobroso-pixel-grid-v1 document")
    if type(cell_size) is not int or not 1 <= cell_size <= 64:
        raise ValueError("Cell size must be an integer between 1 and 64")
    title = source.get("title")
    palette, layers = source.get("palette"), source.get("layers")
    if not isinstance(title, str) or not title.strip():
        raise ValueError("The grid needs a title")
    if not isinstance(palette, dict) or any(
        not re.fullmatch(r"[!-~]", symbol) or symbol == "." or not isinstance(rgb, str)
        or not RGB.fullmatch(rgb) for symbol, rgb in palette.items()
    ):
        raise ValueError("Palette keys must be single printable ASCII characters other than '.' with #RRGGBB colors")
    if not isinstance(layers, list) or not 1 <= len(layers) <= 16:
        raise ValueError("Supply one to sixteen grid layers")
    planned = []
    names = set()
    size = None
    for layer_number, layer in enumerate(layers, 1):
        if not isinstance(layer, dict) or not isinstance(layer.get("name"), str) or not layer["name"].strip():
            raise ValueError("Each grid layer needs a name")
        name, rows = layer["name"], layer.get("rows")
        if name in names:
            raise ValueError("Grid layer names must be unique")
        names.add(name)
        if not isinstance(rows, list) or not rows or any(not isinstance(row, str) for row in rows):
            raise ValueError(f"Supply rows of palette symbols for {name}")
        width, height = len(rows[0]), len(rows)
        validate_size(width, height, cell_size)
        if any(len(row) != width for row in rows) or size not in (None, (width, height)):
            raise ValueError("All grid layers must have equal rectangular dimensions")
        size = width, height
        marks = []
        for y, row in enumerate(rows):
            try:
                colors = [None if symbol == "." else palette[symbol].lower() for symbol in row]
            except KeyError as error:
                raise ValueError(f"Unknown palette symbol {error.args[0]!r} in {name}, row {y+1}") from error
            marks.extend(paint_runs(layer_number, y, colors, cell_size))
        planned.append({"id": f"pixel-layer-{layer_number}", "name": name, "marks": marks})
    return {"format": "dezirobroso-plan-p0b-v1", "canvas": [size[0] * cell_size, size[1] * cell_size],
            "brief": {"title": title, "prompt": PROMPT, "anchors": {}, "pixel_cell_size": cell_size},
            "shapes": {}, "layers": planned}


@dataclass
class PixelLayer:
    id: str
    number: int
    name: str
    locked: bool
    cells: list
    marks: list


def mark_rectangle(mark):
    path = RECTANGLE.fullmatch(mark.get("path", ""))
    fields = {"id", "stage", "path", "color", "opacity_q16"}
    if (not path or mark.keys() - fields or mark.get("stage") != "base" or
            not RGB.fullmatch(mark.get("color", "")) or mark.get("opacity_q16", 65535) != 65535):
        raise ValueError(f"Paint {mark['id']} is not an opaque pixel run")
    return tuple(map(int, path.groups()))


def read_pixel_layers(plan, cell_size=None):
    brief = plan["brief"]
    stored = brief.get("pixel_cell_size")
    if not stored and brief.get("prompt") != PROMPT:
        raise ValueError("Open a pixel drawing created from a palette grid, PNG or ORA")
    if cell_size is not None and stored is not None and cell_size != stored:
        raise ValueError("Cell size differs from the saved pixel grid")
    layers = [layer for layer in plan["layers"] if not layer.get("reference_only")]
    if not 1 <= len(layers) <= 16 or len({layer["name"] for layer in layers}) != len(layers):
        raise ValueError("The pixel grid needs one to sixteen distinctly named drawing layers")
    size = stored if cell_size is None else cell_size
    if size is None:
        first = next((mark for layer in layers for mark in (layer["marks"] or ())), None)
        if first is None:
            raise ValueError("Specify cell_size for a legacy grid with no paint")
        _, y1, _, y2 = mark_rectangle(first)
        size = y2 - y1
    canvas_w, canvas_h = plan["canvas"]
    if type(size) is not int or size < 1 or canvas_w % size or canvas_h % size:
        raise ValueError("The saved canvas does not contain whole cells of the given size")
    width, height = canvas_w // size, canvas_h // size
    validate_size(width, height, size)
    result = []
    for layer in layers:
        key = re.fullmatch(r"pixel-layer-(\d+)", layer["id"])
        if key is None:
            raise ValueError(f"Layer {layer['id']} does not represent a palette grid")
        number = int(key[1])
        cells = [[None] * width for _ in range(height)]
        marks = layer["marks"] or []
        for mark in marks:
            x1, y1, x2, y2 = mark_rectangle(mark)
            x, y, end = x1 // size, y1 // size, x2 // size
            if (not (x < end <= width and y < height) or x1 % size or x2 % size or y1 % size or
                    y2-y1 != size or mark["id"] != f"pixel-{number}-{x}-{y}" or any(cells[y][x:end])):
                raise ValueError(f"Paint {mark['id']} is misaligned or overlaps another pixel run")
            cells[y][x:end] = [mark["color"].lower()] * (end-x)
        result.append(PixelLayer(layer["id"], number, layer["name"], layer.get("locked", False), cells, marks))
    return size, result


def palette_document(title, layers):
    colors = sorted({pixel for _, cells in layers for row in cells for pixel in row if pixel is not None})
    if len(colors) > len(SYMBOLS):
        raise ValueError(f"The palette grid supports up to {len(SYMBOLS)} colors")
    symbols = {rgb: symbol for rgb, symbol in zip(colors, SYMBOLS)}
    return {"format": FORMAT, "title": title, "palette": {key: color for color, key in symbols.items()},
            "layers": [{"name": name, "rows": ["".join(symbols.get(pixel, ".") for pixel in row) for row in cells]}
                       for name, cells in layers]}


def source_grid_size(size, source_cell_size):
    if type(source_cell_size) is not int or not 1 <= source_cell_size <= 64:
        raise ValueError("Source cell size must be an integer between 1 and 64")
    width, height = size
    if width % source_cell_size or height % source_cell_size:
        raise ValueError("The canvas size is not divisible by the source cell size")
    size = width // source_cell_size, height // source_cell_size
    validate_size(*size, source_cell_size)
    return size


def pixel_rows(image, grid_size):
    rgba = Image.alpha_composite(Image.new("RGBA", image.size), image.convert("RGBA"))
    cells = rgba.resize(grid_size, Image.Resampling.NEAREST)
    if cells.resize(rgba.size, Image.Resampling.NEAREST).tobytes() != rgba.tobytes():
        raise ValueError("The PNG has mixed colors within a source cell")
    rows = []
    pixels = cells.load()
    for y in range(cells.height):
        row = []
        for x in range(cells.width):
            r, g, b, a = pixels[x, y]
            if a not in (0, 255):
                raise ValueError("The PNG contains partially transparent pixels")
            row.append(f"#{r:02x}{g:02x}{b:02x}" if a else None)
        rows.append(row)
    return rows


def pixel_png_grid(path, source_cell_size, title):
    with Image.open(path) as image:
        if image.format != "PNG" or getattr(image, "n_frames", 1) != 1:
            raise ValueError("Choose a single PNG image")
        rows = pixel_rows(image, source_grid_size(image.size, source_cell_size))
    return palette_document(title, [("像素图", rows)])


def read_ora_entry(archive, name, limit):
    try:
        entry = archive.getinfo(name)
    except KeyError as error:
        raise ValueError(f"ORA is missing {name!r}") from error
    if entry.file_size > limit:
        raise ValueError(f"ORA entry {name!r} exceeds the size limit")
    return archive.read(entry)


def pixel_ora_grid(path, source_cell_size):
    """Read exactly aligned, visible OpenRaster layers as editable palette cells."""
    try:
        with ZipFile(path) as archive:
            names = archive.namelist()
            if len(names) != len(set(names)):
                raise ValueError("ORA contains duplicate archive entries")
            if read_ora_entry(archive, "mimetype", 64) != b"image/openraster":
                raise ValueError("Choose an OpenRaster (.ora) file")
            root = ElementTree.fromstring(read_ora_entry(archive, "stack.xml", 1 << 20))
            if root.tag != "image" or len(root) != 1 or root[0].tag != "stack":
                raise ValueError("ORA needs one root layer stack")
            stack = root[0]
            if not 1 <= len(stack) <= 16 or any(layer.tag != "layer" or len(layer) for layer in stack):
                raise ValueError("Pixel import requires one to sixteen PNG layers without nested groups")
            canvas = int(root.get("w", "0")), int(root.get("h", "0"))
            grid_size = source_grid_size(canvas, source_cell_size)
            layers = []
            for index, layer in enumerate(reversed(stack), 1):
                name = layer.get("name") or f"图层 {index}"
                if (layer.get("visibility", "visible") != "visible" or float(layer.get("opacity", "1")) != 1
                        or layer.get("composite-op", "svg:src-over") != "svg:src-over"):
                    raise ValueError(f"Layer {name!r} must be visible with full opacity and normal blending")
                try:
                    rows = ora_pixel_rows(archive, layer, canvas, grid_size)
                except (ValueError, OSError) as error:
                    raise ValueError(f"Layer {name!r}: {error}") from error
                layers.append((name, rows))
            return palette_document(root.get("name") or path.stem, layers)
    except (BadZipFile, ElementTree.ParseError) as error:
        raise ValueError(f"Invalid ORA file: {error}") from error


def ora_pixel_rows(archive, layer, canvas, grid_size):
    data = read_ora_entry(archive, layer.get("src", ""), 65 << 20)
    with Image.open(BytesIO(data)) as image:
        if (image.format != "PNG" or getattr(image, "n_frames", 1) != 1 or max(image.size) > 4096
                or data[24] > 8):
            raise ValueError("Expected one PNG layer with at most 8 bits per channel and 4096 pixels per side")
        rgba = image.convert("RGBA")
    x, y = int(layer.get("x", "0")), int(layer.get("y", "0"))
    bounds = rgba.getchannel("A").getbbox()
    full = Image.new("RGBA", canvas)
    if bounds is not None:
        left, top, right, bottom = bounds
        if not (0 <= x + left < x + right <= canvas[0] and 0 <= y + top < y + bottom <= canvas[1]):
            raise ValueError("Some painted pixels lie outside the canvas")
        full.paste(rgba.crop(bounds), (x + left, y + top))
    return pixel_rows(full, grid_size)


def sample_pixel_reference(path, x_edges, y_edges, title, *, colors=56, alpha_threshold=150):
    """Sample a softened source using explicitly registered cell boundaries."""
    width, height = len(x_edges) - 1, len(y_edges) - 1
    validate_size(width, height, 1)
    if type(colors) is not int or not 1 <= colors <= len(SYMBOLS):
        raise ValueError(f"Choose between 1 and {len(SYMBOLS)} palette colors")
    if type(alpha_threshold) is not int or not 1 <= alpha_threshold <= 255:
        raise ValueError("Alpha threshold must be an integer from 1 to 255")
    with Image.open(path) as source:
        if source.format != "PNG" or getattr(source, "n_frames", 1) != 1:
            raise ValueError("Choose a single PNG reference")
        for edges, bound in ((x_edges, source.width), (y_edges, source.height)):
            if (any(type(edge) is not int for edge in edges) or not 0 <= edges[0] <= edges[-1] <= bound
                    or any(end <= start for start, end in zip(edges, edges[1:]))):
                raise ValueError("Cell boundaries must strictly increase inside the reference image")
        image = source.convert("RGBA")
    rows = [[None] * width for _ in range(height)]
    locations, swatches = [], bytearray()
    alpha = image.getchannel("A")
    for y, (top, bottom) in enumerate(zip(y_edges, y_edges[1:])):
        for x, (left, right) in enumerate(zip(x_edges, x_edges[1:])):
            box = (left, top, right, bottom)
            if sum(alpha.crop(box).histogram()[alpha_threshold:]) < .48 * (right-left) * (bottom-top):
                continue
            dx, dy = round((right-left)*.17), round((bottom-top)*.17)
            middle = image.crop((left+dx, top+dy, right-dx, bottom-dy))
            samples = [p[:3] for p in middle.get_flattened_data() if p[3] >= alpha_threshold]
            if not samples:
                samples = [p[:3] for p in image.crop(box).get_flattened_data() if p[3] >= alpha_threshold]
            swatches.extend(round(median(channel)) for channel in zip(*samples))
            locations.append((x, y))
    if not locations:
        raise ValueError("No selected cells contain enough opaque reference pixels")
    strip = Image.frombytes("RGB", (len(locations), 1), bytes(swatches))
    quantized = strip.quantize(colors=colors, dither=Image.Dither.NONE).convert("RGB")
    for (x, y), rgb in zip(locations, quantized.get_flattened_data()):
        rows[y][x] = "#" + bytes(rgb).hex()
    return palette_document(title, [("角色", rows)])


def make_pixel_edit(plan, identity, layer_id, changes, cell_size=None):
    size, layers = read_pixel_layers(plan, cell_size)
    layer = next((item for item in layers if item.id == layer_id), None)
    if layer is None or layer.locked:
        raise ValueError("Choose an unlocked pixel layer")
    width, height = len(layer.cells[0]), len(layer.cells)
    seen = set()
    changed = []
    for edit in changes:
        if not isinstance(edit, dict) or set(edit) != {"x", "y", "color"}:
            raise ValueError("Each cell edit needs x, y and color, with null to erase")
        x, y, color = edit["x"], edit["y"], edit["color"]
        if type(x) is not int or type(y) is not int or not (0 <= x < width and 0 <= y < height):
            raise ValueError("Cell coordinates must be integers inside the grid")
        if (x, y) in seen or (color is not None and (not isinstance(color, str) or not RGB.fullmatch(color))):
            raise ValueError("Supply each cell once and use #RRGGBB or null")
        seen.add((x, y))
        value = color.lower() if color is not None else None
        if layer.cells[y][x] != value:
            layer.cells[y][x] = value
            changed.append((x, y))
    if not changed:
        raise ValueError("No grid cells change")
    grid = palette_document(plan["brief"]["title"], [(item.name, item.cells) for item in layers])
    ops = pixel_run_edits(layer, size, {y for _, y in changed})
    request = pixel_edit_request(identity, layer.id, size, changed, ops)
    return request, grid, changed


def make_pixel_layer_split(plan, identity, layer_id, new_layer_name, cells, cell_size=None):
    size, layers = read_pixel_layers(plan, cell_size)
    layer = next((item for item in layers if item.id == layer_id), None)
    if layer is None or layer.locked:
        raise ValueError("Choose an unlocked pixel layer")
    name = new_layer_name.strip()
    if not name or any(item.name == name for item in layers):
        raise ValueError("Choose a distinct name for the extracted pixel layer")
    if len(layers) == 16:
        raise ValueError("The pixel drawing already has sixteen layers")
    width, height = len(layer.cells[0]), len(layer.cells)
    extracted = [[None] * width for _ in range(height)]
    selected = set()
    for cell in cells:
        if not isinstance(cell, dict) or set(cell) != {"x", "y", "under_color"}:
            raise ValueError("Each selected cell needs x, y and under_color, with null leaving it transparent")
        x, y, color = cell["x"], cell["y"], cell["under_color"]
        if type(x) is not int or type(y) is not int or not (0 <= x < width and 0 <= y < height):
            raise ValueError("Cell coordinates must be integers inside the grid")
        if (x, y) in selected or (color is not None and (not isinstance(color, str) or not RGB.fullmatch(color))):
            raise ValueError("Supply each selected cell once and use #RRGGBB or null for its underpaint")
        original = layer.cells[y][x]
        if original is None:
            raise ValueError(f"Selected cell ({x}, {y}) is transparent in the source layer")
        extracted[y][x] = original
        layer.cells[y][x] = color.lower() if color is not None else None
        selected.add((x, y))
    if not selected:
        raise ValueError("Choose at least one painted cell to extract")
    number = max(item.number for item in layers) + 1
    reserved = {item["id"] for item in plan["layers"]}
    while f"pixel-layer-{number}" in reserved:
        number += 1
    extracted_id = f"pixel-layer-{number}"
    rows = {y for _, y in selected}
    ops = pixel_run_edits(layer, size, rows)
    marks = [mark for y in sorted(rows) for mark in paint_runs(number, y, extracted[y], size)]
    ops.append({"op": "add_layer", "part_id": extracted_id,
                "layer": {"name": name, "after_layer_id": layer.id, "marks": marks}})
    logical_layers = [(item.name, item.cells) for item in layers]
    logical_layers.insert(layers.index(layer) + 1, (name, extracted))
    grid = palette_document(plan["brief"]["title"], logical_layers)
    ordered = sorted(selected, key=lambda xy: (xy[1], xy[0]))
    request = pixel_edit_request(identity, layer.id, size, ordered, ops)
    return request, grid, extracted_id


def pixel_run_edits(layer, size, rows):
    old = {mark["id"]: mark for mark in layer.marks if int(mark["id"].rsplit("-", 1)[-1]) in rows}
    new = {mark["id"]: mark for y in sorted(rows) for mark in paint_runs(layer.number, y, layer.cells[y], size)}
    ops = [{"op": "remove_mark", "part_id": key} for key in old if key not in new]
    added = [value for key, value in new.items() if key not in old]
    for key, mark in new.items():
        if key not in old:
            continue
        if old[key]["path"] != mark["path"]:
            ops.append({"op": "set_path", "part_id": key, "path": {"target": "paint", "value": mark["path"]}})
        if old[key]["color"].lower() != mark["color"]:
            ops.append({"op": "set_material_rgb", "part_id": key, "slot": "base",
                        "rgb": list(bytes.fromhex(mark["color"][1:]))})
    if added:
        ops.append({"op": "add_marks", "part_id": layer.id, "marks": added})
    return ops


def pixel_edit_request(identity, layer_id, size, changed, ops):
    writes = {layer_id, *(op["part_id"] for op in ops)}
    for op in ops:
        writes.update(mark["id"] for mark in op.get("marks", ()))
        writes.update(mark["id"] for mark in op.get("layer", {}).get("marks", ()))
    if len(writes) > 256 or len(ops) > 256:
        raise ValueError("This edit touches too many pixel runs for one preview")
    xs, ys = zip(*changed)
    return {"protocol_version": "0.1", "request_id": "pixel-edit-" + uuid4().hex,
            "project_id": identity["project_id"], "base_revision": identity["revision"]["number"],
            "allowed_write_ids": sorted(writes), "ops": ops,
            "pixel_guard": {"base_revision_sha256": identity["revision"]["blob_sha256"],
                            "render_profile": identity["render_profile"],
                            "allowed_rect_xywh": [min(xs)*size, min(ys)*size,
                                                  (max(xs)-min(xs)+1)*size, (max(ys)-min(ys)+1)*size]}}
