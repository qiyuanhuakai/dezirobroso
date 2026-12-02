"""Compare the location and direction of continuous dark lines in aligned images."""

import math
from collections import Counter
from itertools import groupby

from PIL import Image, ImageChops, ImageDraw, ImageFilter


DIRECTIONS = tuple(index * 22.5 for index in range(8))
SMOOTHING = 0.65
FLANK_DISTANCE = 2.5
TANGENT_DISTANCE = 2.5
MIN_CONTRAST = 8
MATCH_RADIUS = 2
MARGIN = math.ceil(FLANK_DISTANCE + TANGENT_DISTANCE)
CENTERLINE_SCALES = ((SMOOTHING, FLANK_DISTANCE), (1.4, 4.5), (2.2, 7))
CENTERLINE_MARGIN = math.ceil(CENTERLINE_SCALES[-1][1] + TANGENT_DISTANCE + 1)
GUIDE_SAMPLES = 21
PATH_STAGE_COLORS = {"both": "#80dc91", "missing": "#22e2e7", "lineart_only": "#ffad55",
                     "painting_only": "#ff8fe2", "unconfirmed_reference": "#a3a3ae",
                     "missing_context": "#dad4ca"}


def offset(image, dx, dy):
    return image.transform(image.size, Image.Transform.AFFINE, (1, 0, dx, 0, 1, dy),
                           Image.Resampling.BILINEAR)


def reference_sampler(image, canvas_box, sample_scale):
    left, top, right, bottom = canvas_box
    if left < 0 or top < 0 or image.size != ((right - left) * sample_scale, (bottom - top) * sample_scale):
        raise ValueError("The reference must match its canvas box at the supplied sample scale")
    gray = image.convert("L").filter(ImageFilter.GaussianBlur(0.9))
    pixels = gray.load()

    def inside(x, y):
        return left <= x < right and top <= y < bottom

    def sample(x, y):
        u, v = (x - left) * sample_scale - .5, (y - top) * sample_scale - .5
        if not (0 <= u < gray.width - 1 and 0 <= v < gray.height - 1):
            return None
        i, j = int(u), int(v)
        dx, dy = u - i, v - j
        return ((pixels[i, j] * (1 - dx) + pixels[i + 1, j] * dx) * (1 - dy)
                + (pixels[i, j + 1] * (1 - dx) + pixels[i + 1, j + 1] * dx) * dy)

    return inside, sample


def guide_statistics(values):
    ordered = sorted(values)
    return sum(ordered[3:-3]) / (GUIDE_SAMPLES - 6), sum(value >= MIN_CONTRAST for value in values)


def guide_summary(values):
    return {"mean_flank_contrast": round(values[0], 3), "supported_samples": values[1]}


def probe_segments(image, canvas_box, sample_scale, segments, search_radius, flank_distance):
    """Measure dark-line support near authored straight guides in canvas coordinates."""
    inside, sample = reference_sampler(image, canvas_box, sample_scale)
    if not 1 <= len(segments) <= 24 or not 0 <= search_radius <= 4 or not 0.5 <= flank_distance <= 6:
        raise ValueError("Use 1–24 segments, a search radius from 0 to 4, and a flank distance from 0.5 to 6")
    radius = math.floor(search_radius * sample_scale)
    shifts = [offset / sample_scale for offset in range(-radius, radius + 1)]
    output = {}

    for name, (start, end) in segments.items():
        if any(not inside(x, y) for x, y in (start, end)):
            raise ValueError(f"Guide {name!r} must be inside the reference box")
        dx, dy = end[0] - start[0], end[1] - start[1]
        length = math.hypot(dx, dy)
        if length < 4:
            raise ValueError(f"Guide {name!r} must span at least four canvas pixels")
        nx, ny = -dy / length, dx / length

        def observe(offset_start, offset_end):
            values = []
            for step in range(GUIDE_SAMPLES):
                t = .12 + .76 * step / (GUIDE_SAMPLES - 1)
                shift = offset_start * (1 - t) + offset_end * t
                x, y = start[0] + dx * t + nx * shift, start[1] + dy * t + ny * shift
                center = sample(x, y)
                flank1 = sample(x + nx * flank_distance, y + ny * flank_distance)
                flank2 = sample(x - nx * flank_distance, y - ny * flank_distance)
                if None in (center, flank1, flank2):
                    return None
                values.append(min(flank1, flank2) - center)
            return guide_statistics(values)

        baseline = observe(0, 0)
        if baseline is None:
            raise ValueError(f"Guide {name!r} needs image context on both sides")
        best, shifts_xy = baseline, (0., 0.)
        best_rank = (*baseline, 0.)
        start_shifts = [s for s in shifts if inside(start[0] + nx * s, start[1] + ny * s)]
        end_shifts = [s for s in shifts if inside(end[0] + nx * s, end[1] + ny * s)]
        for shift_start in start_shifts:
            for shift_end in end_shifts:
                score = observe(shift_start, shift_end)
                if score is None:
                    continue
                rank = (*score, -abs(shift_start) - abs(shift_end))
                if rank > best_rank:
                    best, shifts_xy, best_rank = score, (shift_start, shift_end), rank

        output[name] = {
            "guide_canvas_xy": (start, end),
            "suggested_canvas_xy": [
                [round(x + nx * shift, 3), round(y + ny * shift, 3)]
                for (x, y), shift in zip((start, end), shifts_xy)
            ],
            "normal_endpoint_offsets_px": shifts_xy,
            "guide_support": guide_summary(baseline), "suggested_support": guide_summary(best),
        }
    return {"samples_per_segment": GUIDE_SAMPLES, "sample_px_per_canvas_px": sample_scale,
            "search_radius_canvas_px": search_radius, "flank_distance_canvas_px": flank_distance,
            "min_contrast_luminance": MIN_CONTRAST, "segments": output}


def flank_contrast(sample, x, y, nx, ny):
    center = sample(x, y)
    flank1 = sample(x + nx, y + ny)
    flank2 = sample(x - nx, y - ny)
    if None in (center, flank1, flank2):
        return None
    return min(flank1, flank2) - center


def observe_guide_span(sample, start, end, normal, flank_distance, supporting_sample=None):
    dx, dy = end[0] - start[0], end[1] - start[1]
    if dx * normal[1] - dy * normal[0] < 2:
        return None
    nx, ny = normal[0] * flank_distance, normal[1] * flank_distance
    values = []
    for step in range(GUIDE_SAMPLES):
        t = .12 + .76 * step / (GUIDE_SAMPLES - 1)
        x, y = start[0] + dx * t, start[1] + dy * t
        contrast = flank_contrast(sample, x, y, nx, ny)
        if contrast is None:
            return None
        if supporting_sample is not None:
            support = flank_contrast(supporting_sample, x, y, nx, ny)
            if support is None:
                return None
            contrast = min(contrast, support)
        values.append(contrast)
    return guide_statistics(values)


def guide_span_normal(start, end):
    dx, dy = end[0] - start[0], end[1] - start[1]
    length = math.hypot(dx, dy)
    if length < 4:
        raise ValueError("Each guide span must cover at least four canvas pixels")
    return -dy / length, dx / length


def guide_evidence_runs(sources, start, end, flank_distance):
    dx, dy = end[0] - start[0], end[1] - start[1]
    length = math.hypot(dx, dy)
    nx, ny = -dy * flank_distance / length, dx * flank_distance / length
    samples = math.ceil(length)

    def point(t):
        return start[0] + dx * t, start[1] + dy * t

    def evidence(i):
        x, y = point((i + .5) / samples)
        values = [flank_contrast(sample, x, y, nx, ny) for sample in sources]
        return tuple(None if value is None else value >= MIN_CONTRAST for value in values)

    runs = []
    first = 0
    for flags, members in groupby(range(samples), key=evidence):
        count = sum(1 for _ in members)
        last = first + count
        runs.append({"canvas_xy": [[round(v, 3) for v in point(i / samples)] for i in (first, last)],
                     "samples": count, "ink_support": flags})
        first = last
    return runs


def probe_path(image, canvas_box, sample_scale, guide, search_radius, flank_distance, *, supporting_reference=None,
               fit_shared_ink=False):
    """Fit one shared set of vertices to a hand-placed guide and report its weak spans."""
    inside, sample = reference_sampler(image, canvas_box, sample_scale)
    sources = [sample]
    if supporting_reference is not None:
        _, supporting_sample = reference_sampler(supporting_reference, canvas_box, sample_scale)
        sources.append(supporting_sample)
    if fit_shared_ink and supporting_reference is None:
        raise ValueError("Shared ink fitting requires a supporting reference")
    fit_sample = sources[1] if fit_shared_ink else None
    if not 3 <= len(guide) <= 25 or not 0 <= search_radius <= 4 or not 0.5 <= flank_distance <= 6:
        raise ValueError("Use 3–25 points, a search radius from 0 to 4, and a flank distance from 0.5 to 6")
    if any(not inside(*point) for point in guide):
        raise ValueError("Guide points must be inside the reference box")
    normals = [guide_span_normal(a, b) for a, b in zip(guide, guide[1:])]
    point_normals = [normals[0]]
    for (ax, ay), (bx, by) in zip(normals, normals[1:]):
        length = math.hypot(ax + bx, ay + by)
        if length < 0.5:
            raise ValueError("Guide turns back on itself. Use separate guides for its two sides")
        point_normals.append(((ax + bx) / length, (ay + by) / length))
    point_normals.append(normals[-1])
    radius = math.floor(search_radius * sample_scale)
    shifts = [i / sample_scale for i in range(-radius, radius + 1)]
    point_options = []
    for (x, y), (nx, ny) in zip(guide, point_normals):
        positions = {d: (x + nx * d, y + ny * d) for d in shifts}
        point_options.append({d: point for d, point in positions.items() if inside(*point)})
    minimum_supported = (GUIDE_SAMPLES + 1) // 2
    scores = {d: (-abs(d), (d,)) for d in point_options[0]}
    observations = []
    for i, normal in enumerate(normals):
        base = observe_guide_span(sample, guide[i], guide[i + 1], normal, flank_distance, fit_sample)
        if base is None:
            raise ValueError(f"Guide span {i + 1} needs image context on both sides")
        span = {}
        next_scores = {}
        for end_shift, end in point_options[i + 1].items():
            best = None
            for start_shift, (score, path) in scores.items():
                start = point_options[i][start_shift]
                observed = observe_guide_span(sample, start, end, normal, flank_distance, fit_sample)
                if observed is None:
                    continue
                span[start_shift, end_shift] = observed
                contrast, supported = observed
                ink = max(contrast, 0) if supported >= minimum_supported else 0
                ink = ink / (1 + ink / 35)
                # Prefer nearby continuous ink over a jump to an adjacent line.
                rank = score + ink - abs(end_shift) - 1.5 * abs(end_shift - start_shift)
                if best is None or rank > best[0]:
                    best = rank, (*path, end_shift)
            if best is not None:
                next_scores[end_shift] = best
        observations.append((base, span))
        scores = next_scores
    _, chosen = max(scores.values(), key=lambda entry: entry[0])
    points = [options[d] for options, d in zip(point_options, chosen)]
    spans = []
    for i, (base, observations_at_span) in enumerate(observations):
        suggested = observations_at_span[chosen[i], chosen[i + 1]]
        spans.append({"from_point": i, "to_point": i + 1, "guide_support": guide_summary(base),
                      "suggested_support": guide_summary(suggested),
                      "has_ink_support": suggested[1] >= minimum_supported,
                      "evidence_runs": guide_evidence_runs(sources, points[i], points[i + 1], flank_distance)})
    return {"guide_canvas_xy": guide,
            "suggested_canvas_xy": [[round(v, 3) for v in point] for point in points],
            "normal_offsets_canvas_px": chosen, "spans": spans,
            "evidence_sources": ["reference", "supporting_reference"][:len(sources)],
            "fit_evidence": "shared_ink" if fit_shared_ink else "reference",
            "samples_per_span": GUIDE_SAMPLES, "minimum_supported_samples": minimum_supported,
            "sample_px_per_canvas_px": sample_scale, "search_radius_canvas_px": search_radius,
            "flank_distance_canvas_px": flank_distance, "min_contrast_luminance": MIN_CONTRAST}


def drawing_ink_support(sample, point, normal, flank, sample_scale, selected):
    """Find the strongest supported ink position within one canvas pixel of the guide."""
    x, y = point
    nx, ny = normal
    best_contrast, best_position = None, None
    for i in range(-sample_scale, sample_scale + 1):
        distance = i / sample_scale
        sx, sy = x + nx * distance, y + ny * distance
        if not selected(sx, sy):
            continue
        contrast = flank_contrast(sample, sx, sy, nx * flank, ny * flank)
        if contrast is not None and (best_contrast is None or contrast > best_contrast):
            best_contrast, best_position = contrast, (sx, sy)
    if best_contrast is None:
        return None, None
    if best_contrast >= MIN_CONTRAST:
        return True, best_position
    return False, None


def path_stage_runs(points, references, lineart, painting, flank, sample_scale, selected, lineart_only=None):
    runs = []
    for start, end in zip(points, points[1:]):
        dx, dy = end[0] - start[0], end[1] - start[1]
        length = math.hypot(dx, dy)
        normal = (-dy / length, dx / length)
        count = math.ceil(length)

        def point(t):
            return start[0] + dx * t, start[1] + dy * t

        def classify(i):
            x, y = point((i + .5) / count)
            if not selected(x, y):
                return "outside_focus"
            evidence = [flank_contrast(sample, x, y, normal[0] * flank, normal[1] * flank) for sample in references]
            if None in evidence:
                return "missing_context"
            if any(contrast < MIN_CONTRAST for contrast in evidence):
                return "unconfirmed_reference"
            ink, ink_position = drawing_ink_support(lineart, (x, y), normal, flank, sample_scale, selected)
            paint, _ = drawing_ink_support(painting, (x, y), normal, flank, sample_scale, selected)
            if ink is None or paint is None:
                return "missing_context"
            if ink and not paint and lineart_only is not None:
                lineart_only.append(tuple(math.floor(value * sample_scale) for value in ink_position))
            return {(True, True): "both", (False, False): "missing",
                    (True, False): "lineart_only", (False, True): "painting_only"}[ink, paint]

        first = 0
        for state, members in groupby(range(count), key=classify):
            samples = sum(1 for _ in members)
            last = first + samples
            a, b = ([round(v, 3) for v in point(i / count)] for i in (first, last))
            if first == 0 and runs and runs[-1]["state"] == state:
                runs[-1]["canvas_xy"].append(b)
                runs[-1]["samples"] += samples
            else:
                runs.append({"state": state, "canvas_xy": [a, b], "samples": samples})
            first = last
    return runs


def compare_guided_paths(reference, lineart, painting, canvas_box, sample_scale, guides, *,
                         supporting_reference=None, focus_mask=None, lineart_only_samples=None):
    """Trace only the reference, then sample both drawing stages along that fixed path."""
    if not 1 <= len(guides) <= 24:
        raise ValueError("Supply 1–24 named guides for the drawing-stage comparison")
    left, top, right, bottom = canvas_box
    _, primary = reference_sampler(reference, canvas_box, sample_scale)
    references = [primary]
    if supporting_reference is not None:
        _, supporting = reference_sampler(supporting_reference, canvas_box, sample_scale)
        references.append(supporting)
    _, sample_ink = reference_sampler(lineart, canvas_box, sample_scale)
    _, sample_paint = reference_sampler(painting, canvas_box, sample_scale)
    if focus_mask is not None and focus_mask.size != reference.size:
        raise ValueError("The focus mask size must match the guide images")

    def selected(x, y):
        return left <= x < right and top <= y < bottom and (focus_mask is None or
            focus_mask.getpixel((int((x - left) * sample_scale), int((y - top) * sample_scale))) > 0)

    if any(not name.strip() for name in guides):
        raise ValueError("Each guide needs a name")
    output = {}
    overlay = Image.blend(painting.convert("RGB"), Image.new("RGB", painting.size, "#3a3430"), .54)
    draw = ImageDraw.Draw(overlay)
    for name, guide in guides.items():
        fit = probe_path(reference, canvas_box, sample_scale, guide, 3.0, 1.8)
        points = fit["suggested_canvas_xy"]
        samples = [] if lineart_only_samples is not None else None
        runs = path_stage_runs(points, references, sample_ink, sample_paint, 1.8, sample_scale, selected, samples)
        if samples is not None:
            unique = list(dict.fromkeys(samples))
            count = min(len(unique), 16)
            lineart_only_samples[name] = [unique[(2*i + 1)*len(unique) // (2*count)] for i in range(count)]
        counts = Counter()
        for run in runs:
            state = run["state"]
            counts[state] += run["samples"]
            if state in PATH_STAGE_COLORS:
                draw.line([((x - left) * sample_scale, (y - top) * sample_scale) for x, y in run["canvas_xy"]],
                          fill=PATH_STAGE_COLORS[state], width=max(2, sample_scale))
        output[name] = {"guide_canvas_xy": guide, "suggested_canvas_xy": points, "runs": runs,
                        "sample_counts": dict(counts)}
    report = {"reference_count": len(references), "drawing_match_radius_canvas_px": 1,
              "flank_distance_canvas_px": 1.8, "min_contrast_luminance": MIN_CONTRAST,
              "colors": PATH_STAGE_COLORS, "paths": output}
    return report, overlay


def supported_area(size, margin=MARGIN):
    width, height = size
    interior = Image.new("L", size)
    if width > margin * 2 and height > margin * 2:
        interior.paste(255, (margin, margin, width - margin, height - margin))
    return interior


def line_response(image, tx, ty, flank_distance):
    nx, ny = -ty * flank_distance, tx * flank_distance
    flanks = ImageChops.darker(offset(image, nx, ny), offset(image, -nx, -ny))
    contrast = ImageChops.subtract(flanks, image)
    # Require support on either side along the line so isolated dark grain drops out.
    dx, dy = tx * TANGENT_DISTANCE, ty * TANGENT_DISTANCE
    return ImageChops.darker(contrast, ImageChops.darker(offset(contrast, dx, dy), offset(contrast, -dx, -dy)))


def directional_lines(image, *, centerline=False):
    grayscale = image.convert("L")
    scales = CENTERLINE_SCALES if centerline else ((SMOOTHING, FLANK_DISTANCE),)
    smoothed = [(grayscale.filter(ImageFilter.GaussianBlur(smoothing)), flank) for smoothing, flank in scales]
    interior = supported_area(grayscale.size, CENTERLINE_MARGIN if centerline else MARGIN)
    for direction in DIRECTIONS:
        angle = math.radians(direction)
        tangent_x, tangent_y = math.cos(angle), math.sin(angle)
        coherent = line_response(smoothed[0][0], tangent_x, tangent_y, smoothed[0][1])
        for filtered, flank in smoothed[1:]:
            coherent = ImageChops.lighter(coherent, line_response(filtered, tangent_x, tangent_y, flank))
        detected = coherent.point(lambda value: 255 if value >= MIN_CONTRAST else 0)
        if centerline:
            # Choose a local maximum across the line. Break a tie toward one side.
            nx, ny = -tangent_y, tangent_x
            rises = ImageChops.subtract(coherent, offset(coherent, nx, ny)).point(lambda value: 255 if value else 0)
            falls = ImageChops.subtract(offset(coherent, -nx, -ny), coherent).point(lambda value: 0 if value else 255)
            detected = ImageChops.darker(detected, ImageChops.darker(rises, falls))
        yield ImageChops.darker(detected, interior)


def union(masks):
    result = Image.new("L", masks[0].size)
    for mask in masks:
        result = ImageChops.lighter(result, mask)
    return result


def square_neighborhood(mask, radius):
    if radius <= MATCH_RADIUS:
        return mask.filter(ImageFilter.MaxFilter(2 * radius + 1)) if radius else mask
    # Expand along one axis at a time. The shift must also touch the interval
    # when only one side of it remains at the image boundary.
    for axis in range(2):
        expanded = 0
        while expanded < radius:
            step = min(radius - expanded, expanded + 1)
            dx, dy = (step, 0) if axis == 0 else (0, step)
            mask = union((mask, offset(mask, dx, dy), offset(mask, -dx, -dy)))
            expanded += step
    return mask


def matched_masks(source, target, radius):
    near = [square_neighborhood(mask, radius) for mask in target] if radius else target
    count = len(DIRECTIONS)
    return [ImageChops.darker(mask, union([near[(index + delta) % count] for delta in (-1, 0, 1)]))
            for index, mask in enumerate(source)]


def settings(radius, *, centerline=False):
    result = {
        "directions_clockwise_deg": DIRECTIONS,
        "direction_tolerance_deg": 22.5,
        "match_radius_px": radius,
        "flank_distance_px": FLANK_DISTANCE,
        "continuity_span_px": TANGENT_DISTANCE * 2,
        "smoothing_radius_px": SMOOTHING,
        "min_contrast_luminance": MIN_CONTRAST,
        "excluded_border_px": MARGIN,
    }
    if centerline:
        del result["flank_distance_px"], result["smoothing_radius_px"]
        result.update(measurement="centerline", excluded_border_px=CENTERLINE_MARGIN,
                      smoothing_and_flank_px=CENTERLINE_SCALES)
    return result


def compare(reference, draft, radius, *, match_selection=None, supporting_reference=None, nearby_radius=None):
    """Return a region measurement and full-size masks for unmatched line pixels."""
    if match_selection is not None:
        reference = [ImageChops.darker(mask, match_selection) for mask in reference]
        draft = [ImageChops.darker(mask, match_selection) for mask in draft]
        if supporting_reference is not None:
            supporting_reference = [ImageChops.darker(mask, match_selection) for mask in supporting_reference]

    draft_reference = reference
    agreement = {}
    if supporting_reference is not None:
        shared = matched_masks(reference, supporting_reference, radius)
        shared_support = matched_masks(supporting_reference, reference, radius)
        agreement = {
            "confirmed_primary": union(shared),
            "primary_only": ImageChops.subtract(union(reference), union(shared)),
            "supporting_only": ImageChops.subtract(union(supporting_reference), union(shared_support)),
        }
        # Use either source as support for a line already drawn.
        draft_reference = [ImageChops.lighter(primary, supporting)
                           for primary, supporting in zip(reference, supporting_reference)]
        reference = shared
    ref_match = matched_masks(reference, draft, radius)
    draft_match = matched_masks(draft, draft_reference, radius)
    ref_lines, draft_lines = union(reference), union(draft)
    missing = ImageChops.subtract(ref_lines, union(ref_match))
    extra = ImageChops.subtract(draft_lines, union(draft_match))
    masks = {"reference_unmatched": missing, "draft_unmatched": extra}
    if nearby_radius is not None:
        placement_masks = {}
        for name, unmatched, source, target in (
            ("reference", missing, reference, draft), ("draft", extra, draft, draft_reference),
        ):
            nearby = ImageChops.darker(unmatched, union(matched_masks(source, target, nearby_radius)))
            placement_masks[f"{name}_matched_nearby"] = nearby
            placement_masks[f"{name}_unmatched_nearby"] = ImageChops.subtract(unmatched, nearby)
        masks["placement"] = placement_masks
    by_direction = [
        (ref, candidate, ImageChops.subtract(ref, matched_ref), ImageChops.subtract(candidate, matched_draft))
        for ref, candidate, matched_ref, matched_draft in zip(reference, draft, ref_match, draft_match)
    ]

    def measure(box, selection=None):
        selected = selection.crop(box) if selection is not None else None

        def pixels(mask):
            sample = mask.crop(box)
            if selected is not None:
                sample = ImageChops.darker(sample, selected)
            return sample.histogram()[255]

        def counts(ref, candidate, missed, added):
            return {
                "reference_pixels": pixels(ref), "draft_pixels": pixels(candidate),
                "reference_unmatched_pixels": pixels(missed), "draft_unmatched_pixels": pixels(added),
            }

        result = {
            "box_xyxy": list(box), **counts(ref_lines, draft_lines, missing, extra),
            "directions": [{"direction_deg": direction, **counts(*masks)}
                           for direction, masks in zip(DIRECTIONS, by_direction)],
        }
        if agreement:
            result["reference_agreement"] = {name + "_pixels": pixels(mask) for name, mask in agreement.items()}
        return result

    return measure, masks


def compare_paint_stages(lineart, painting):
    """Partition the reference pixels unmatched in at least one stage."""
    lineart_missing = lineart["reference_unmatched"]
    painting_missing = painting["reference_unmatched"]
    return {
        "unmatched_in_both": ImageChops.darker(lineart_missing, painting_missing),
        "matched_only_in_lineart": ImageChops.subtract(painting_missing, lineart_missing),
        "matched_only_in_painting": ImageChops.subtract(lineart_missing, painting_missing),
    }
