"""Compare frozen drawing previews in one fixed document region."""

import argparse
import json
from pathlib import Path

from PIL import Image, ImageChops, ImageColor, ImageStat

if __package__:
    from . import analyze_reference
else:
    import analyze_reference


def rank_previews(args):
    reference, reference_info = analyze_reference.read_rgba(args.reference)
    baseline, baseline_info = analyze_reference.read_rgba(args.baseline)
    if reference.size != baseline.size:
        raise ValueError("the reference and baseline must have the same oriented pixel dimensions")
    regions = analyze_reference.read_regions(args.regions, *reference.size)
    if args.focus not in regions:
        raise ValueError(f"focus region {args.focus!r} was not defined by --regions")
    box = tuple(regions[args.focus])
    selection = Image.new("L", reference.size)
    mask_info = None
    if args.focus_mask is not None:
        mask, mask_info = analyze_reference.read_focus_mask(args.focus_mask, reference.size)
        selection.paste(mask.crop(box), box)
    else:
        selection.paste(255, box)
    selected_pixels = analyze_reference.pixel_count(selection)
    if not selected_pixels:
        raise ValueError("the focus selects no pixels")

    background = ImageColor.getcolor(args.background, "RGB")
    target = analyze_reference.comparison_rgb(reference, background, args.alpha_mode)
    original = analyze_reference.comparison_rgb(baseline, background, args.alpha_mode)
    score_mask, target_crop = selection.crop(box), target.crop(box)

    def total_error(draw):
        delta = ImageChops.difference(target_crop, draw.crop(box))
        return int(sum(ImageStat.Stat(delta, score_mask).sum))

    base_error = total_error(original)
    divisor = 3 * selected_pixels
    identity, candidates = None, []
    for folder in args.previews:
        candidate, source_info = analyze_reference.read_rgba(folder / "preview.png")
        if candidate.size != baseline.size:
            raise ValueError(f"candidate {folder} must have the same oriented pixel dimensions as the baseline")
        evidence, footprint = analyze_reference.verify_preview(folder / "observation.json", baseline, candidate)
        candidate_base = {key: evidence[key] for key in ("base", "render_profile", "baseline_render_digest")}
        if identity is None:
            identity = candidate_base
        elif candidate_base != identity:
            raise ValueError(f"candidate {folder} does not share the same baseline project snapshot")
        outside = ImageChops.subtract(footprint, selection)
        outside_pixels = analyze_reference.pixel_count(outside)
        outside_bounds = outside.getbbox()
        candidate_rgb = analyze_reference.comparison_rgb(candidate, background, args.alpha_mode)
        error = total_error(candidate_rgb)
        delta = error - base_error
        status = "outside_focus" if outside_pixels else "improved" if delta < 0 else "no_measured_improvement"
        changed_inside = ImageChops.darker(footprint, selection)
        candidates.append({
            "status": status,
            "preview_dir": str(folder),
            "image": source_info,
            "candidate_digest": evidence["candidate_digest"],
            "candidate_render_digest": evidence["candidate_render_digest"],
            "changed_rgba_pixels": evidence["changed_rgba_pixels"],
            "changed_outside_focus": {"pixels": outside_pixels, "bounds_xyxy": list(outside_bounds) if outside_bounds else None},
            "mean_rgb_absolute_error": analyze_reference.metric_change(base_error / divisor, error / divisor, 3),
            "total_channel_error_delta": delta,
            "changed_inside_focus": analyze_reference.measure_preview_footprint(changed_inside, target, original, candidate_rgb),
        })

    ranked = sorted((item for item in candidates if item["status"] == "improved"),
                    key=lambda item: (item["total_channel_error_delta"], item["changed_rgba_pixels"]))
    return {
        "format": "dezirobroso-reference-preview-ranking-v1",
        "status": "improved" if ranked else "keep_baseline",
        "reference": reference_info,
        "baseline": {**baseline_info, **identity},
        "focus": {"name": args.focus, "box_xyxy": list(box), "sample_pixels": selected_pixels, "mask": mask_info},
        "settings": {"alpha_mode": args.alpha_mode, "background_rgb": background if args.alpha_mode == "composite" else None},
        "ranked_previews": [item["preview_dir"] for item in ranked],
        "selected_preview": ranked[0]["preview_dir"] if ranked else None,
        "candidates": candidates,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", type=Path)
    parser.add_argument("baseline", type=Path, help="aligned PNG of the base drawing")
    parser.add_argument("previews", type=Path, nargs="+", help="directories containing preview.png and observation.json")
    parser.add_argument("--regions", type=Path, required=True, help="JSON file with named [left, top, right, bottom] rectangles")
    parser.add_argument("--focus", required=True, help="named rectangle to score and constrain")
    parser.add_argument("--focus-mask", type=Path, help="intersect the rectangle with an aligned grayscale or alpha mask")
    parser.add_argument("--alpha-mode", choices=("composite", "stored-rgb"), default="composite")
    parser.add_argument("--background", default="#a18b92", help="shared RGB background in composite mode")
    parser.add_argument("--out", type=Path, required=True, help="new JSON report file")
    args = parser.parse_args()
    try:
        report = rank_previews(args)
        args.out.parent.mkdir(parents=True, exist_ok=True)
        with args.out.open("x", encoding="utf-8") as output:
            output.write(json.dumps(report, ensure_ascii=False, indent=2) + "\n")
        print(json.dumps({"status": report["status"], "selected_preview": report["selected_preview"], "report": str(args.out)},
                         ensure_ascii=False))
    except (OSError, ValueError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
