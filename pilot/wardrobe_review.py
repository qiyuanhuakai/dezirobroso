"""Compare an outfit change using two pinned, aligned workbench revisions."""

from pathlib import Path
from tempfile import TemporaryDirectory

from PIL import Image, ImageChops

from analyze_reference import changed_pixel_mask, comparison_rgb, overlay, pixel_count, read_rgba, threshold_mask, validate_box
from build_reference_review import make_board
from reference_project import pick_hits, sample_error_pixels, snapshot_identity


class DrawingRevision:
    def __init__(self, run, project, revision):
        selected = ("-rev", revision) if revision is not None else ()
        info = run("inspect", "-scope", "workflow", *selected, project)
        self.identity = snapshot_identity(info)
        self.project = project
        self.canvas = tuple(info["canvas"])
        self.run = run
        inspected = run("inspect", "-rev", self.identity["revision_id"], project)
        if inspected["id"] != self.identity["revision_id"] or inspected["project"]["project_id"] != self.identity["project_id"]:
            raise ValueError("Drawing layer metadata came from a different project")
        self.layers = {item["id"]: item["name"] for item in inspected["layers"] if not item.get("reference_only")}

    def render(self, path, scale, layer=None):
        args = ("-layer", layer) if layer is not None else ()
        result = self.run("export", "-format", "png", "-scale", scale, "-timeout", "3m",
                          "-rev", self.identity["revision_id"], *args, "-out", path, self.project)
        if snapshot_identity(result) != self.identity:
            raise ValueError("Drawing image came from a different project revision")
        image, file = read_rgba(path)
        if file["sha256"] != result["blob_sha256"] or image.size != tuple(side * scale for side in self.canvas):
            raise ValueError("Drawing image does not match the export receipt")
        return image, file


def layer_check(drawing, identity, garments):
    if not garments or len(garments) != len(set(garments)):
        raise ValueError("Select at least one garment layer with distinct IDs for each drawing")
    if set(identity) & set(garments):
        raise ValueError("Protected identity layers and garment layers must be disjoint")
    if missing := (set(identity) | set(garments)) - drawing.layers.keys():
        raise ValueError(f"The drawing has no exportable layers matching: {', '.join(sorted(missing))}")


def render_scratch(drawing, path, scale, layer=None):
    result = drawing.render(path, scale, layer)
    path.unlink()
    return result


def render_garments(drawing, garments, path, scale):
    combined = Image.new("RGBA", tuple(size * scale for size in drawing.canvas))
    # Paint only the selected garments in original layer order.
    for layer in drawing.layers:
        if layer in garments:
            image, _ = render_scratch(drawing, path, scale, layer)
            combined.alpha_composite(image)
    return combined


def pixel_change(mask):
    return {"changed_pixels": pixel_count(mask), "bounds_xyxy": mask.getbbox()}


def compare_wardrobe(run, engine, project, candidate, revisions, identity, garments, regions, out, scale):
    base, draft = (DrawingRevision(run, path, revision) for path, revision in zip((project, candidate), revisions))
    if base.canvas != draft.canvas:
        raise ValueError("Both drawings must use the same aligned canvas")
    if not identity or len(identity) != len(set(identity)):
        raise ValueError("Select at least one protected identity layer with distinct IDs")
    for drawing, chosen in zip((base, draft), garments):
        layer_check(drawing, identity, chosen)
    for name, box in regions.items():
        validate_box(list(box), f"region {name!r}", *base.canvas)
        if not name.strip():
            raise ValueError("Region names must not be blank")

    first, first_file = base.render(out / "base.png", scale)
    second, second_file = draft.render(out / "candidate.png", scale)
    all_changes = changed_pixel_mask(first, second)
    protected = {}
    with TemporaryDirectory(dir=out) as temporary:
        scratch = Path(temporary) / "layer.png"
        for layer in identity:
            a, a_file = render_scratch(base, scratch, scale, layer)
            b, b_file = render_scratch(draft, scratch, scale, layer)
            protected[layer] = {**pixel_change(changed_pixel_mask(a, b)), "base_name": base.layers[layer],
                                "candidate_name": draft.layers[layer], "base_sha256": a_file["sha256"],
                                "candidate_sha256": b_file["sha256"]}
        base_clothes = render_garments(base, garments[0], scratch, scale)
        draft_clothes = render_garments(draft, garments[1], scratch, scale)
        native_change = all_changes
        if regions and scale != 1:
            native_before, _ = render_scratch(base, scratch, 1)
            native_after, _ = render_scratch(draft, scratch, 1)
            native_change = changed_pixel_mask(native_before, native_after)

    base_mask, draft_mask = (threshold_mask(canvas.getchannel("A"), 128) for canvas in (base_clothes, draft_clothes))
    shared = pixel_count(ImageChops.darker(base_mask, draft_mask))
    old, new = pixel_count(base_mask), pixel_count(draft_mask)
    union = old + new - shared
    views = [comparison_rgb(image, (46, 41, 49), "composite") for image in (first, second)]
    make_board(views, (0, 0, *first.size), ("Base", "Candidate")).save(out / "overview.png")
    highlights = overlay(views[1], [("#ff6083", all_changes)])
    locations = {name: sample_error_pixels(native_change, box) for name, box in regions.items()}
    points = sorted({point for samples in locations.values() for point in samples})
    hits = []
    if points:
        batch_limit = run("capabilities")["pixel_pick_max_points"]
        hits = [pick_hits(engine, drawing.project, drawing.identity, points, batch_limit) for drawing in (base, draft)]
    details = {}
    for index, (name, box) in enumerate(regions.items(), 1):
        raster_box = tuple(value * scale for value in box)
        detail = out / f"detail-{index:02d}.png"
        make_board([*views, highlights], raster_box, ("Base", "Candidate", "Changed pixels")).save(detail)
        changes = pixel_change(all_changes.crop(raster_box))
        relative = changes["bounds_xyxy"]
        if relative is not None:
            changes["bounds_xyxy"] = [value + raster_box[i % 2] for i, value in enumerate(relative)]
        details[name] = {"box_xyxy": box, "raster_xyxy": raster_box, **changes, "preview": str(detail),
                         "topmost_samples": [{"xy": point, "base": hits[0][point], "candidate": hits[1][point]}
                                             for point in locations[name]]}

    clothes = {"base_layers": garments[0], "candidate_layers": garments[1],
               "shared_layer_ids": sorted(set(garments[0]) & set(garments[1])),
               **pixel_change(changed_pixel_mask(base_clothes, draft_clothes)),
               "silhouette": {"threshold": 128, "base_only_pixels": old - shared, "candidate_only_pixels": new - shared,
                              "overlap_pixels": shared, "union_pixels": union, "iou": shared / union if union else None}}
    return {"base": {**base.identity, "project": str(base.project), "image": first_file},
            "candidate": {**draft.identity, "project": str(draft.project), "image": second_file},
            "canvas_px": base.canvas, "raster_scale": scale, "raster_px": first.size,
            "overview": str(out / "overview.png"), "composite": pixel_change(all_changes),
            "protected_layers": protected, "garments": clothes, "regions": details,
            "human_review": "pending"}
