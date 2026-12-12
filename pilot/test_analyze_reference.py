import argparse
import hashlib
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from PIL import Image, ImageChops, ImageDraw, ImageFilter, ImageStat

from analyze_reference import analyze, diagnose_line_region, diagnose_style_region
from reference_line_detail import compare_guided_paths, probe_path, probe_segments
from reference_project import review_guided_line_visibility, review_line_visibility


class ReferenceDiagnosticsTest(unittest.TestCase):
    def test_guided_path_keeps_joins_and_requires_two_reference_readings(self):
        box = (100, 30, 196, 75)
        primary, supporting, ink, paint = (Image.new("L", (96, 45), 215) for _ in range(4))
        ImageDraw.Draw(primary).line((4, 20, 93, 20), fill=30, width=2)
        support_draw = ImageDraw.Draw(supporting)
        support_draw.line((4, 20, 62, 20), fill=30, width=2)
        support_draw.line((73, 20, 93, 20), fill=30, width=2)
        ImageDraw.Draw(ink).line((4, 21, 49, 21), fill=30, width=2)
        paint_draw = ImageDraw.Draw(paint)
        paint_draw.line((4, 21, 25, 21), fill=30, width=2)
        paint_draw.line((78, 21, 94, 21), fill=30, width=2)
        mask = Image.new("L", primary.size)
        mask.paste(255, (14, 0, 96, 45))
        samples = {}
        report, overlay = compare_guided_paths(primary, ink, paint, box, 1,
            {"seam": [(108, 51), (133, 51), (139, 51), (167, 51), (190, 51)]},
            supporting_reference=supporting, focus_mask=mask, lineart_only_samples=samples)
        self.assertEqual(overlay.size, primary.size)
        self.assertEqual(report["reference_count"], 2)
        runs = report["paths"]["seam"]["runs"]
        self.assertEqual(runs[0]["state"], "outside_focus")
        self.assertTrue({"both", "lineart_only", "missing", "painting_only", "unconfirmed_reference"}
                        <= set(report["paths"]["seam"]["sample_counts"]))
        line_only = next(r for r in runs if r["state"] == "lineart_only")
        self.assertGreaterEqual(len(line_only["canvas_xy"]), 4)
        self.assertEqual(len(samples["seam"]), 16)
        self.assertTrue(all(126 <= x <= 151 and 50 <= y <= 52 for x, y in samples["seam"]))
        for a, b in zip(runs, runs[1:]):
            self.assertEqual(a["canvas_xy"][-1], b["canvas_xy"][0])

    def test_guided_visibility_preserves_guide_and_unassigned_ridge_pixels(self):
        def hit(mark, stage, alpha, covered=False):
            return {"object": {"id": mark, "layer_id": stage + "-layer", "stage": stage},
                    "alpha_q16": alpha, "covered_by_opaque": covered}

        a, b, c = (54, 100), (56, 100), (58, 100)
        line = hit("ink-seam", "lineart", 55300)
        ink = {a: {"hits": [line]}, b: {"hits": [line]}, c: {"hits": []}}
        paint = {
            a: {"hits": [hit("wood-wash", "shade", 34000), line]},
            b: {"hits": [hit("wood-base", "base", 65535), {**line, "covered_by_opaque": True}]},
        }
        result = review_guided_line_visibility({"board": [a, b, c], "empty": []}, ink, paint, 2)
        self.assertEqual(result["empty"]["sample_count"], 0)
        self.assertEqual(result["board"]["unassigned_sample_xy"], [c])
        visibility = result["board"]["marks"]["ink-seam"]
        self.assertEqual((visibility["translucent_cover"], visibility["opaque_cover"]), (1, 1))
        self.assertEqual(visibility["samples"][0]["canvas_xy"], [27.25, 50.25])
        self.assertEqual(visibility["samples"][0]["blocking_marks_front_to_back"][0]["mark"], "wood-wash")

    def test_style_region_crops_both_revisions_at_the_reference_scale(self):
        canvas_box = (14, 12, 54, 48)
        reference = Image.new("L", (80, 72), 120)
        ImageDraw.Draw(reference).line((24, 0, 24, 71), fill=60, width=4)
        draft = Image.new("L", (128, 112), 10)
        draft.paste(reference, (28, 24))
        baseline = Image.new("L", draft.size, 142)
        regions = {"wood": (18, 16, 46, 43)}
        result = diagnose_style_region(reference, draft, canvas_box, regions, baseline=baseline, sample_scale=2)
        wood = result["regions"]["wood"]
        self.assertEqual(result["settings"]["sample_px_per_canvas_px"], 2)
        self.assertEqual(wood["box_xyxy"], regions["wood"])
        self.assertEqual(wood["draft"], wood["reference"])
        self.assertGreater(wood["draft"]["mid_contrast_mean"], wood["baseline"]["mid_contrast_mean"])
        medium = ImageChops.difference(reference.filter(ImageFilter.GaussianBlur(2)),
                                      reference.filter(ImageFilter.GaussianBlur(8)))
        self.assertEqual(wood["draft"]["mid_contrast_mean"],
                         round(ImageStat.Stat(medium.crop((8, 8, 64, 62))).mean[0], 3))
        self.assertEqual(wood["coarse_value_differences"]["draft"]["mean_absolute_delta"], 0)
        with self.assertRaisesRegex(ValueError, "aligned reference size"):
            diagnose_style_region(reference, draft, canvas_box, regions)

    def test_review_line_visibility_follows_the_selected_mark_below_other_hits(self):
        def hit(name, stage, alpha, *, covered=False):
            return {"object": {"id": name, "layer_id": stage + "-layer", "stage": stage},
                    "alpha_q16": alpha, "covered_by_opaque": covered}

        def pixel(*hits, truncated=False):
            return {"hits": list(hits), "truncated": truncated}

        points = [(i, 2) for i in range(6)]
        stroke = hit("joint", "lineart", 40000)
        shade = hit("wash", "shade", 16000)
        foreground = hit("rope", "lineart", 8000)
        bed = hit("bed", "base", 65535)
        lineart = dict(zip(points, [pixel(stroke), pixel(foreground, stroke),
                                   pixel(stroke), pixel(), pixel(truncated=True), pixel(stroke)]))
        painting = dict(zip(points, [pixel(stroke), pixel(foreground, shade, stroke),
                                    pixel(bed, hit("joint", "lineart", 40000, covered=True)),
                                    pixel(bed), pixel(truncated=True), pixel(bed, truncated=True)]))
        result = review_line_visibility({"joint": points}, lineart, painting, 2)["joint"]
        self.assertEqual([result[key] for key in ("clear", "translucent_cover", "opaque_cover",
                                                "no_lineart_sample", "unresolved")], [1, 1, 1, 1, 2])
        self.assertEqual(result["samples"][1]["canvas_xy"], [.75, 1.25])
        self.assertEqual([b["mark"] for b in result["samples"][1]["blocking_marks_front_to_back"]], ["rope", "wash"])
        self.assertEqual(result["samples"][2]["blocking_marks_front_to_back"],
                         [{"mark": "bed", "layer": "base-layer", "stage": "base", "alpha_q16": 65535}])

    def test_probe_segments_uses_canvas_coordinates_on_dense_reference(self):
        reference = Image.new("L", (120, 80), 230)
        ImageDraw.Draw(reference).line((10, 40, 108, 40), fill=60, width=2)
        result = probe_segments(reference, (40, 50, 100, 90), 2, {
            "timber": ((48, 73), (92, 73)),
            "empty": ((48, 62), (92, 62)),
        }, search_radius=4, flank_distance=1.8)
        timber = result["segments"]["timber"]
        self.assertEqual(timber["guide_support"]["supported_samples"], 0)
        self.assertEqual(timber["suggested_support"]["supported_samples"], result["samples_per_segment"])
        for y in (point[1] for point in timber["suggested_canvas_xy"]):
            self.assertLess(abs(y - 70.25), 0.75)
        empty = result["segments"]["empty"]
        self.assertEqual(empty["normal_endpoint_offsets_px"], (0., 0.))
        self.assertEqual(empty["suggested_support"]["supported_samples"], 0)

    def test_connected_guide_fits_a_bend_and_reports_an_ink_gap(self):
        reference = Image.new("L", (176, 128), 224)
        drawing = ImageDraw.Draw(reference)
        drawing.line([(16, 68), (56, 68), (96, 52)], fill=65, width=3)
        drawing.line([(121, 43), (121, 76)], fill=65, width=3)
        guide = [(18, 56), (38, 56), (58, 48), (77, 48), (91, 48)]
        result = probe_path(reference, (10, 20, 98, 84), 2, guide, 4, 1.8)
        self.assertEqual(len(result["suggested_canvas_xy"]), len(guide))
        self.assertEqual([s["has_ink_support"] for s in result["spans"]], [True, True, False, False])
        self.assertEqual([(s["from_point"], s["to_point"]) for s in result["spans"]],
                         [(0, 1), (1, 2), (2, 3), (3, 4)])
        for i, y in enumerate((54, 54, 46)):
            self.assertLessEqual(abs(result["suggested_canvas_xy"][i][1] - y), 1)
        self.assertEqual(result["suggested_canvas_xy"][-1], [91, 48])

    def test_guide_reports_a_short_gap_and_reference_disagreement_within_one_span(self):
        primary = Image.new("L", (140, 60), 230)
        secondary = primary.copy()
        for image in (primary, secondary):
            draw = ImageDraw.Draw(image)
            draw.line((16, 29, 50, 29), fill=30, width=2)
            draw.line((70, 29, 130, 29), fill=30, width=2)
        ImageDraw.Draw(primary).line((56, 29, 64, 29), fill=30, width=2)
        result = probe_path(primary, (10, 20, 80, 50), 2, [(20, 35), (60, 35), (73, 35)],
                            0, 1.8, supporting_reference=secondary)
        span = result["spans"][0]

        def sample_at(x):
            return next(run["ink_support"] for run in span["evidence_runs"]
                        if run["canvas_xy"][0][0] <= x < run["canvas_xy"][1][0])

        self.assertTrue(span["has_ink_support"])
        self.assertEqual(sum(run["samples"] for run in span["evidence_runs"]), 40)
        self.assertEqual(sample_at(30), (True, True))
        self.assertEqual(sample_at(36.5), (False, False))
        self.assertEqual(sample_at(40), (True, False))

    def test_shared_ink_fit_prefers_the_line_present_in_both_sources(self):
        primary = Image.new("L", (140, 70), 230)
        support = primary.copy()
        ImageDraw.Draw(primary).line((10, 28, 130, 28), fill=30, width=2)
        for image in (primary, support):
            ImageDraw.Draw(image).line((10, 36, 130, 36), fill=125, width=2)
        guide = [(12, 16), (34, 16), (59, 16)]
        box = (0, 0, 70, 35)
        first = probe_path(primary, box, 2, guide, 4, 1.8, supporting_reference=support)
        both = probe_path(primary, box, 2, guide, 4, 1.8, supporting_reference=support, fit_shared_ink=True)
        self.assertTrue(all(y < 16 for _, y in first["suggested_canvas_xy"]))
        self.assertTrue(all(y > 17 for _, y in both["suggested_canvas_xy"]))
        self.assertTrue(all(span["has_ink_support"] for span in both["spans"]))
        with self.assertRaisesRegex(ValueError, "supporting reference"):
            probe_path(primary, box, 2, guide, 4, 1.8, fit_shared_ink=True)

    def setUp(self):
        sandbox = tempfile.TemporaryDirectory()
        self.addCleanup(sandbox.cleanup)
        root = Path(sandbox.name)
        self.args = argparse.Namespace(
            reference=root / "reference.png",
            draft=root / "draft.png",
            out=root / "output",
            regions=None,
            focus=None,
            focus_mask=None,
            background="#ffffff",
            alpha_mode="composite",
            edge_threshold=24,
            edge_radius=3,
            color_threshold=24,
            cell_size=32,
            max_hotspots=12,
            previews=0,
        )

    def report(self):
        analyze(self.args)
        return json.loads((self.args.out / "diagnostics.json").read_text(encoding="utf-8"))

    def test_line_region_keeps_named_samples_and_hotspots_on_the_canvas(self):
        reference = Image.new("RGB", (96, 96), "#b0b0b0")
        ImageDraw.Draw(reference).line((12, 32, 82, 32), fill="#666666")
        draft = Image.new("RGB", (145, 140), "#b0b0b0")
        drawing = ImageDraw.Draw(draft)
        drawing.line((39, 52, 63, 52), fill="#666666")
        drawing.line((87, 45, 87, 90), fill="#666666")
        drawing.line((8, 24, 8, 120), fill="#333333")
        area = (27, 19, 123, 115)
        named = {"aligned": (47, 45, 60, 59), "crossed": (78, 44, 100, 61)}
        detail, crop, overlay = diagnose_line_region(reference, draft, area, named)
        self.assertEqual(crop.size, reference.size)
        self.assertEqual(overlay.size, reference.size)
        self.assertEqual(detail["overview"]["box_xyxy"], list(area))
        self.assertEqual(detail["regions"]["aligned"]["reference_unmatched_pixels"], 0)
        crossed = detail["regions"]["crossed"]
        self.assertEqual(crossed["box_xyxy"], list(named["crossed"]))
        self.assertGreater(crossed["reference_unmatched_pixels"], 0)
        self.assertGreater(crossed["draft_unmatched_pixels"], 0)
        self.assertTrue(detail["hotspots"])
        self.assertTrue(all(27 <= x1 < x2 <= 123 and 19 <= y1 < y2 <= 115
                            for x1, y1, x2, y2 in (record["box_xyxy"] for record in detail["hotspots"])))
        with self.assertRaisesRegex(ValueError, "size must match"):
            diagnose_line_region(reference, draft, (28, 19, 123, 115), named)

    def test_line_region_reports_missing_only_with_support_from_both_references(self):
        size = (116, 114)
        canvas = (0, 0, *size)

        def drawing(heights):
            image = Image.new("L", size, 225)
            for y in heights:
                ImageDraw.Draw(image).line((12, y, 105, y), fill=68, width=2)
            return image

        primary = drawing([24, 44])
        supporting = drawing([25, 66])
        draft = drawing([66, 91])
        regions = {"confirmed": (10, 17, 107, 32), "primary": (10, 36, 107, 51),
                   "supporting": (10, 58, 107, 74), "extra": (10, 83, 107, 101)}
        detail, _, _ = diagnose_line_region(primary, draft, canvas, regions, supporting_reference=supporting)
        results = detail["regions"]
        self.assertGreater(results["confirmed"]["reference_unmatched_pixels"], 0)
        self.assertEqual(results["primary"]["reference_unmatched_pixels"], 0)
        self.assertGreater(results["primary"]["reference_agreement"]["primary_only_pixels"], 0)
        self.assertEqual(results["supporting"]["draft_unmatched_pixels"], 0)
        self.assertGreater(results["supporting"]["reference_agreement"]["supporting_only_pixels"], 0)
        self.assertGreater(results["extra"]["draft_unmatched_pixels"], 0)
        self.assertIn("reference_agreement", detail["overview"])
        self.assertTrue(detail["confirmed_missing_hotspots"])
        self.assertTrue(all(tile["box_xyxy"][1] == 0 for tile in detail["confirmed_missing_hotspots"]))
        with self.assertRaisesRegex(ValueError, "supporting reference must cover"):
            diagnose_line_region(primary, draft, canvas, regions, supporting_reference=drawing([25]).crop((0, 0, 110, 110)))

    def test_line_region_uses_dense_samples_and_reports_canvas_coordinates(self):
        reference = Image.new("RGB", (96, 80), "#b0b0b0")
        lines = ImageDraw.Draw(reference)
        lines.line((12, 24, 83, 24), fill="#444444")
        lines.line((12, 31, 83, 31), fill="#444444")
        draft = Image.new("RGB", (144, 116), "#b0b0b0")
        draft_lines = ImageDraw.Draw(draft)
        draft_lines.line((32, 42, 103, 42), fill="#444444")
        draft_lines.line((32, 84, 103, 84), fill="#444444")
        area = (10, 9, 58, 49)
        regions = {"stroke": (18, 19, 50, 23), "missing": (18, 23, 50, 28), "extra": (18, 40, 50, 44)}
        hit = {"object": {"id": "extra-stroke", "layer_id": "ink", "stage": "lineart"}, "layer_name": "Ink"}

        def pick(points):
            self.assertTrue(points)
            for x, y in points:
                self.assertTrue(36 <= x < 100 and 80 <= y < 88, (x, y))
            return dict.fromkeys(points, hit)

        detail, crop, overlay = diagnose_line_region(
            reference, draft, area, regions, sample_scale=2, extra_line_picker=pick,
        )
        self.assertEqual(crop.size, reference.size)
        self.assertEqual(overlay.size, reference.size)
        self.assertEqual(detail["settings"]["match_radius_canvas_px"], 1)
        self.assertEqual(detail["regions"]["stroke"]["reference_unmatched_pixels"], 0)
        self.assertGreater(detail["regions"]["missing"]["reference_unmatched_pixels"], 0)
        self.assertEqual(detail["regions"]["missing"]["box_xyxy"], list(regions["missing"]))
        extra = detail["extra_line_sources"]["extra"]
        self.assertEqual(extra["unassigned"], 0)
        mark, = extra["marks"]
        self.assertEqual((mark["mark_id"], mark["hits"]), ("extra-stroke", extra["sample_count"]))
        self.assertEqual(mark["example_canvas_xy"], [(v + .5) / 2 for v in mark["example_sample_xy"]])
        with self.assertRaisesRegex(ValueError, "size must match"):
            diagnose_line_region(reference, draft, area, regions)

    def test_paint_stage_comparison_tracks_the_same_reference_pixels(self):
        def drawing(rows):
            image = Image.new("RGB", (104, 104), "white")
            pen = ImageDraw.Draw(image)
            for y in rows:
                pen.line((16, y, 88, y), fill="#201917", width=3)
            return image

        reference = drawing([24, 42, 60, 78])
        lineart = drawing([24, 42])
        painting = drawing([24, 60])
        regions = {name: (18, y - 5, 86, y + 5) for name, y in zip(
            ("matched_in_both", "matched_only_in_lineart", "matched_only_in_painting", "unmatched_in_both"),
            (24, 42, 60, 78),
        )}
        report, _, difference = diagnose_line_region(reference, painting, (0, 0, 104, 104), regions,
                                                     centerline=True, lineart=lineart)
        for name, record in report["regions"].items():
            stages = record["paint_stages"]
            self.assertGreater(stages[name + "_pixels"], 0)
            self.assertEqual(sum(stages.values()), stages[name + "_pixels"])
            self.assertEqual(sum(stages.values()), record["reference_pixels"])
        self.assertIn((255, 184, 87), [difference.getpixel((45, y)) for y in range(38, 47)])
        self.assertTrue(report["paint_stage_hotspots"])

        focus = Image.new("L", reference.size, 0)
        ImageDraw.Draw(focus).rectangle((0, 34, 103, 52), fill=255)
        scoped, _, _ = diagnose_line_region(reference, painting, (0, 0, 104, 104), regions, centerline=True,
                                           lineart=lineart, focus_mask=focus, supporting_reference=drawing([42]))
        for name, record in scoped["regions"].items():
            self.assertEqual(record["reference_pixels"] > 0, name == "matched_only_in_lineart")
            self.assertEqual(sum(record["paint_stages"].values()), record["reference_pixels"])

    def test_centerline_matches_same_position_at_different_widths(self):
        def stroke(width, shift):
            image = Image.new("L", (100, 100), 230)
            ImageDraw.Draw(image).rectangle((15, 45 - width // 2 + shift, 84, 45 + width // 2 + shift), fill=65)
            return image

        reference, wide, displaced = stroke(1, 0), stroke(9, 0), stroke(9, 5)
        canvas = (0, 0, 100, 100)
        regions = {"middle": (18, 30, 82, 70)}
        footprint, _, _ = diagnose_line_region(reference, wide, canvas, regions)
        aligned, _, _ = diagnose_line_region(reference, wide, canvas, regions, centerline=True)
        shifted, _, _ = diagnose_line_region(reference, displaced, canvas, regions, centerline=True)
        self.assertEqual(aligned["settings"]["measurement"], "centerline")
        self.assertGreater(footprint["regions"]["middle"]["reference_unmatched_pixels"], 0)
        self.assertEqual(aligned["regions"]["middle"]["reference_unmatched_pixels"], 0)
        self.assertEqual(aligned["regions"]["middle"]["draft_unmatched_pixels"], 0)
        self.assertGreater(shifted["regions"]["middle"]["reference_unmatched_pixels"], 0)
        self.assertGreater(shifted["regions"]["middle"]["draft_unmatched_pixels"], 0)

    def test_nearby_line_report_separates_offset_and_missing_lines(self):
        def drawing(positions):
            image = Image.new("L", (144, 120), 235)
            brush = ImageDraw.Draw(image)
            for y in positions:
                brush.line((15, y, 124, y), fill=45, width=2)
            return image

        reference, draft = drawing((25, 50, 83)), drawing((29, 100))
        canvas = (0, 0, 144, 120)
        regions = {"near": (25, 20, 115, 35), "gap": (25, 46, 115, 55),
                   "primary-only": (25, 78, 115, 88)}
        support = drawing((25, 50))
        strict, _, _ = diagnose_line_region(reference, draft, canvas, regions,
                                            centerline=True, supporting_reference=support)
        detail, _, _ = diagnose_line_region(reference, draft, canvas, regions, centerline=True,
                                            supporting_reference=support, nearby_radius_canvas_px=4)
        for name, region in detail["regions"].items():
            placement = region["line_placement"]
            self.assertEqual({k: v for k, v in region.items() if k != "line_placement"}, strict["regions"][name])
            for image in ("reference", "draft"):
                self.assertEqual(placement[f"{image}_matched_nearby_pixels"] + placement[f"{image}_unmatched_nearby_pixels"],
                                 region[f"{image}_unmatched_pixels"])
        near = detail["regions"]["near"]["line_placement"]
        self.assertGreater(near["reference_matched_nearby_pixels"], 0)
        self.assertEqual(near["reference_unmatched_nearby_pixels"], 0)
        self.assertGreater(detail["regions"]["gap"]["line_placement"]["reference_unmatched_nearby_pixels"], 0)
        self.assertEqual(detail["regions"]["primary-only"]["line_placement"]["reference_unmatched_nearby_pixels"], 0)
        focus = Image.new("L", reference.size)
        focus.paste(255, (20, 19, 118, 27))
        focused, _, _ = diagnose_line_region(reference, draft, canvas, regions, centerline=True,
                                             focus_mask=focus, nearby_radius_canvas_px=4)
        self.assertEqual(focused["overview"]["line_placement"]["reference_matched_nearby_pixels"], 0)
        self.assertGreater(focused["overview"]["line_placement"]["reference_unmatched_nearby_pixels"], 0)

    def test_nearby_search_reaches_every_pixel_up_to_the_image_boundary(self):
        from reference_line_detail import square_neighborhood

        corner = Image.new("L", (23, 31))
        corner.putpixel((0, 0), 255)
        expanded = square_neighborhood(corner, 8)
        self.assertEqual(expanded.getbbox(), (0, 0, 9, 9))
        self.assertEqual(expanded.histogram()[255], 81)

    def test_revision_delta_uses_the_same_supported_reference_pixels(self):
        def drawing(rows):
            image = Image.new("RGB", (132, 128), "#dddddd")
            pen = ImageDraw.Draw(image)
            for y in rows:
                pen.line((12, y, 119, y), fill="#222222", width=2)
            return image

        reference = drawing([26, 49, 73, 100])
        support = drawing([26, 49, 73])
        old = drawing([26])
        new = drawing([49])
        scope = (0, 0, 132, 128)
        regions = {"lost": (25, 20, 104, 34), "recovered": (25, 40, 104, 57),
                   "persistent": (25, 66, 104, 83), "unsupported": (25, 92, 104, 109)}
        old_report, _, _ = diagnose_line_region(reference, old, scope, regions,
                                                centerline=True, supporting_reference=support)
        report, _, overlay = diagnose_line_region(reference, new, scope, regions, centerline=True,
                                                   supporting_reference=support, baseline=old, lineart=old)
        for name, region in report["regions"].items():
            delta = region["revision_delta"]
            self.assertEqual(region["reference_unmatched_pixels"],
                             delta["lost_match_pixels"] + delta["unmatched_in_both_pixels"])
            self.assertEqual(old_report["regions"][name]["reference_unmatched_pixels"],
                             delta["recovered_match_pixels"] + delta["unmatched_in_both_pixels"])
            self.assertIn("paint_stages", region)
        for region, key in (("lost","lost_match"), ("recovered","recovered_match"),
                            ("persistent","unmatched_in_both")):
            self.assertGreater(report["regions"][region]["revision_delta"][key+"_pixels"], 0)
        self.assertEqual(sum(report["regions"]["unsupported"]["revision_delta"].values()), 0)
        self.assertTrue(report["revision_hotspots"]["recovered_match"])
        self.assertIn((153,223,109), set(overlay.get_flattened_data()))
        with self.assertRaisesRegex(ValueError,"baseline and draft"):
            diagnose_line_region(reference, new, scope, regions, baseline=old.crop((0,0,80,80)))

    def test_line_occlusion_reviews_same_scaled_samples_and_exact_marks(self):
        reference = Image.new("RGB", (96, 80), "#bbbbbb")
        draft = Image.new("RGB", (144, 116), "#bbbbbb")
        ImageDraw.Draw(draft).line((32, 84, 112, 84), fill="#333333")
        rectangle = (10, 9, 58, 49)
        regions = {"joint": (17, 39, 56, 45)}
        ink = {"id": "seam", "layer_id": "ink", "stage": "lineart"}
        fill = {"id": "board-fill", "layer_id": "board", "stage": "base"}
        neighbor = {"id": "other-seam", "layer_id": "other", "stage": "lineart"}
        sampled = []

        def hit(obj, alpha=65535, covered=False):
            return {"object": obj, "layer_name": obj["layer_id"], "alpha_q16": alpha,
                    "covered_by_opaque": covered}

        def pick(points):
            sampled.extend(points)
            return dict.fromkeys(points, hit(ink))

        def pick_paint(points):
            self.assertEqual(points, sampled)
            stacks = {}
            for point in points:
                x, y = point
                self.assertTrue(34 <= x < 112 and 78 <= y < 90, point)
                if x < 60:
                    hits = [hit(fill), hit(ink, covered=True)]
                elif x < 86:
                    hits = [hit(fill, alpha=32768), hit(ink)]
                else:
                    hits = [hit(fill), hit(neighbor, covered=True)]
                stacks[point] = {"hits": hits, "truncated": x >= 86}
            return stacks

        detail, _, _ = diagnose_line_region(
            reference, draft, rectangle, regions, sample_scale=2, extra_line_picker=pick,
            paint_stack_picker=pick_paint,
        )
        report = detail["paint_occlusion"]["joint"]
        self.assertEqual(report["sample_count"], len(sampled))
        self.assertEqual(report["covered_by_opaque_paint"], sum(x < 60 for x, _ in sampled))
        self.assertEqual(report["visible_stack"], sum(60 <= x < 86 for x, _ in sampled))
        self.assertEqual(report["unresolved"], sum(x >= 86 for x, _ in sampled))
        self.assertTrue(all(report[key] for key in ("covered_by_opaque_paint", "visible_stack", "unresolved")))
        pair, = report["blockers"]
        self.assertEqual((pair["line_mark_id"], pair["paint_mark_id"]), ("seam", "board-fill"))
        self.assertEqual(pair["example_canvas_xy"], [(v + .5) / 2 for v in pair["example_sample_xy"]])
        mark, = report["visible_marks"]
        self.assertEqual((mark["mark_id"], mark["hits"]), ("seam", report["visible_stack"]))
        self.assertEqual(detail["extra_line_sources"]["joint"]["sample_count"], len(sampled))

    def test_empty_mask_ignores_rgb_under_transparent_pixels(self):
        Image.new("RGBA", (32, 32), (255, 0, 0, 0)).save(self.args.reference)
        Image.new("RGBA", (32, 32), (0, 255, 0, 0)).save(self.args.draft)
        report = self.report()
        self.assertNotEqual(report["reference"]["sha256"], report["draft"]["sha256"])
        self.assertEqual(report["whole_image"]["mean_rgb_absolute_error"], 0)
        self.assertEqual(report["contour_hotspots"], [])
        self.assertEqual(report["appearance_hotspots"], [])
        self.assertIsNone(report["whole_image"]["contours"]["reference_edge_recall"])
        self.args.alpha_mode = "stored-rgb"
        raw_report = self.report()
        self.assertEqual(raw_report["whole_image"]["mean_rgb_absolute_error"], 170.0)
        self.assertEqual(raw_report["appearance_hotspots"][0]["appearance"]["interior_color_error_pixels"], 1024)

    def test_focused_line_region_excludes_nearby_strokes_from_matching(self):
        reference = Image.new("RGB", (81, 74), "#bbbbbb")
        ImageDraw.Draw(reference).line((11, 30, 68, 30), fill="#333333")
        draft = Image.new("RGB", (104, 98), "#bbbbbb")
        ImageDraw.Draw(draft).line((21, 44, 78, 44), fill="#333333")
        area = (10, 12, 91, 86)
        regions = {"excluded": (15, 50, 55, 63)}
        selection = Image.new("L", reference.size)
        selection.paste(255, (8, 8, 72, 31))
        full, _, _ = diagnose_line_region(reference, draft, area, regions)
        focused, _, preview = diagnose_line_region(reference, draft, area, regions, focus_mask=selection)

        self.assertEqual(full["overview"]["reference_unmatched_pixels"], 0)
        sample = focused["overview"]
        self.assertEqual(sample["selected_pixels"], 64 * 23)
        self.assertGreater(sample["reference_pixels"], 0)
        self.assertEqual(sample["reference_pixels"], sample["reference_unmatched_pixels"])
        self.assertEqual(sample["draft_pixels"], 0)
        self.assertEqual(focused["regions"]["excluded"]["selected_pixels"], 0)
        self.assertEqual(preview.getpixel((40, 30)), (49, 219, 202))
        self.assertNotEqual(preview.getpixel((40, 32)), (255, 83, 123))
        selection.paste(0, (0, 0, *reference.size))
        selection.paste(255, (0, 0, 81, 4))
        with self.assertRaisesRegex(ValueError, "selects no pixels"):
            diagnose_line_region(reference, draft, area, regions, focus_mask=selection)

    def test_line_detail_separates_shifted_continuous_lines_wrong_direction_and_grain(self):
        reference = Image.new("L", (96, 96), 176)
        ImageDraw.Draw(reference).line((12, 32, 82, 32), fill=110)
        grain = Image.new("L", reference.size, 176)
        for y in (18, 48, 81):
            for x in (15, 25, 33, 40, 68, 72, 80):
                grain.putpixel((x, y), 105)
        draft = grain.copy()
        drawing = ImageDraw.Draw(draft)
        drawing.line((12, 33, 40, 33), fill=110)
        drawing.line((58, 16, 58, 73), fill=110)
        reference.save(self.args.reference)
        draft.save(self.args.draft)
        self.args.baseline = self.args.reference.with_name("grain.png")
        grain.save(self.args.baseline)
        self.args.regions = self.args.reference.with_name("regions.json")
        self.args.regions.write_text(json.dumps({"matched": [20, 25, 37, 41], "crossed": [45, 25, 75, 41]}),
                                     encoding="utf-8")
        self.args.focus = "crossed"
        self.args.line_detail = True
        self.args.previews = 1
        report = self.report()
        detail = report["line_detail"]
        matched = detail["regions"]["matched"]
        self.assertGreater(matched["reference_pixels"], 0)
        self.assertEqual(matched["reference_unmatched_pixels"], 0)
        self.assertEqual(matched["draft_unmatched_pixels"], 0)
        crossed = detail["focus"]
        self.assertEqual(crossed["reference_unmatched_pixels"], crossed["reference_pixels"])
        self.assertGreater(crossed["draft_unmatched_pixels"], 0)
        self.assertEqual(detail["baseline"]["focus"]["draft_pixels"], 0)
        self.assertEqual(crossed["directions"][0]["draft_pixels"], 0)
        self.assertGreater(crossed["directions"][4]["draft_pixels"], 0)
        self.assertEqual(len(report["line_detail_hotspots"]), 1)
        preview = report["line_detail_hotspots"][0]["preview"]
        self.assertTrue((self.args.out / preview["file"]).is_file())
        with Image.open(self.args.out / detail["overlay"]) as overlay:
            self.assertEqual(overlay.getpixel((29, 32))[0], overlay.getpixel((29, 32))[1])
            self.assertNotEqual(overlay.getpixel((70, 32))[0], overlay.getpixel((70, 32))[1])

    def test_known_shift_and_tint_are_localized(self):
        reference = Image.new("RGB", (96, 96), "white")
        draft = reference.copy()
        ImageDraw.Draw(reference).rectangle((8, 16, 22, 71), fill="black")
        ImageDraw.Draw(draft).rectangle((28, 16, 42, 71), fill="black")
        ImageDraw.Draw(reference).rectangle((54, 16, 84, 48), fill=(140, 140, 140))
        ImageDraw.Draw(draft).rectangle((54, 16, 84, 48), fill=(180, 140, 140))
        reference.save(self.args.reference)
        draft.save(self.args.draft)
        self.args.regions = self.args.draft.with_name("regions.json")
        self.args.regions.write_text(json.dumps({"moved": [0, 0, 45, 96], "tint": [48, 8, 93, 56]}), encoding="utf-8")
        self.args.focus = "tint"
        self.args.previews = 1
        report = self.report()
        moved = report["regions"]["moved"]["contours"]
        self.assertEqual(moved["reference_unmatched_bounds_xyxy"], [7, 15, 24, 73])
        self.assertEqual(moved["draft_unmatched_bounds_xyxy"], [27, 15, 44, 73])
        self.assertEqual(report["contour_hotspots"], [])
        self.assertEqual(report["regions"]["tint"]["appearance"]["draft_minus_reference_rgb_on_color_errors"], [40.0, 0.0, 0.0])
        self.assertEqual(report["appearance_hotspots"][0]["box_xyxy"], [48, 8, 80, 40])
        tile = report["appearance_hotspots"][0]["preview"]
        self.assertEqual(tile, {"file": "appearance-01.png", "crop_box_xyxy": [36, 0, 92, 52]})
        self.assertFalse((self.args.out / "contour-01.png").exists())
        self.assertNotIn("preview", report["appearance_hotspots"][1])
        with Image.open(self.args.out / tile["file"]) as detail:
            self.assertEqual(detail.size, (208, 72))
            self.assertEqual(detail.getpixel((24, 52)), (140, 140, 140))
            self.assertEqual(detail.getpixel((96, 52)), (180, 140, 140))
            self.assertEqual(detail.getpixel((168, 52)), (255, 193, 79))
        with Image.open(self.args.out / "contours.png") as preview:
            self.assertEqual(preview.getpixel((8, 32)), (49, 219, 202))
            self.assertEqual(preview.getpixel((42, 32)), (255, 83, 123))
        with Image.open(self.args.out / "appearance.png") as preview:
            self.assertEqual(preview.getpixel((60, 32)), (255, 193, 79))

    def test_incompatible_canvas_does_not_write_outputs(self):
        Image.new("RGB", (16, 16)).save(self.args.reference)
        Image.new("RGB", (32, 32)).save(self.args.draft)
        with self.assertRaisesRegex(ValueError, "same pixel size"):
            analyze(self.args)
        self.assertFalse(self.args.out.exists())

    def test_color_probe_finds_small_shifted_detail_at_contours(self):
        reference = Image.new("RGB", (32, 32), "black")
        baseline, draft = reference.copy(), reference.copy()
        reference.putpixel((6, 6), (240, 200, 100))
        reference.putpixel((7, 6), (242, 200, 100))
        baseline.putpixel((6, 6), (243, 200, 100))
        baseline.putpixel((7, 6), (243, 200, 100))
        draft.putpixel((7, 6), (241, 200, 100))
        draft.putpixel((8, 6), (240, 200, 100))
        draft.putpixel((18, 6), (240, 200, 100))
        reference.save(self.args.reference)
        draft.save(self.args.draft)
        self.args.baseline = self.args.draft.with_name("baseline.png")
        baseline.save(self.args.baseline)
        self.args.color_probes = self.args.draft.with_name("probes.json")
        self.args.color_probes.write_text(json.dumps({
            "pollen": {"box_xyxy": [4, 5, 14, 10], "swatch_rgb": [240, 200, 100], "max_channel_delta": 2},
            "absent": {"box_xyxy": [4, 5, 14, 10], "swatch_rgb": [0, 255, 0], "max_channel_delta": 0},
        }), encoding="utf-8")
        self.args.previews = 1
        report = self.report()
        pollen = report["color_probes"]["probes"]["pollen"]
        after = pollen["draft"]
        self.assertEqual((after["reference_match_pixels"], after["candidate_match_pixels"], after["shared_match_pixels"]), (2, 2, 1))
        self.assertEqual((after["reference_match_pixels_near_contours"], after["candidate_match_pixels_near_contours"]), (2, 2))
        self.assertEqual(after["missing_bounds_xyxy"], [6, 6, 7, 7])
        self.assertEqual(after["extra_bounds_xyxy"], [8, 6, 9, 7])
        self.assertEqual(after["candidate_minus_reference_rgb_at_reference_matches"], [-120.5, -100, -50])
        self.assertEqual(pollen["draft_minus_baseline"]["match_iou"], 0.3333)
        self.assertGreater(pollen["draft_minus_baseline"]["mean_rgb_absolute_error_at_reference_matches"], 89)
        with Image.open(self.args.out / pollen["preview"]["file"]) as detail:
            colors = {color for _, color in detail.getcolors(detail.width * detail.height)}
            self.assertIn((49, 219, 202), colors)
            self.assertIn((255, 83, 123), colors)
        absent = report["color_probes"]["probes"]["absent"]
        self.assertIsNone(absent["draft"]["match_iou"])
        self.assertIsNone(absent["draft_minus_baseline"]["mean_rgb_absolute_error_at_reference_matches"])

    def test_malformed_color_probe_does_not_write_outputs(self):
        Image.new("RGB", (16, 16)).save(self.args.reference)
        Image.new("RGB", (16, 16)).save(self.args.draft)
        self.args.color_probes = self.args.draft.with_name("probes.json")
        self.args.color_probes.write_text(json.dumps({
            "pollen": {"box_xyxy": [1, 1, 8, 8], "swatch_rgb": [240, 200, 100], "max_channel_delta": True},
        }), encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "max_channel_delta between 0 and 255"):
            analyze(self.args)
        self.assertFalse(self.args.out.exists())

    def test_edge_match_can_cross_tile_boundary(self):
        reference = Image.new("RGB", (64, 32), "white")
        draft = reference.copy()
        ImageDraw.Draw(reference).line((30, 5, 30, 26), fill="black")
        ImageDraw.Draw(draft).line((33, 5, 33, 26), fill="black")
        reference.save(self.args.reference)
        draft.save(self.args.draft)
        report = self.report()
        self.assertEqual(report["whole_image"]["contours"]["reference_edge_recall"], 1.0)
        self.assertEqual(report["whole_image"]["contours"]["draft_edge_precision"], 1.0)
        self.assertEqual(report["contour_hotspots"], [])

        mask = Image.new("L", reference.size)
        ImageDraw.Draw(mask).rectangle((29, 5, 30, 26), fill=255)
        self.args.focus_mask = self.args.draft.with_name("selection.png")
        mask.save(self.args.focus_mask)
        focused = self.report()
        self.assertEqual(focused["focus"]["measurement"]["contours"]["reference_edge_recall"], 1.0)
        self.assertEqual(focused["focus"]["measurement"]["contours"]["draft_pixels"], 0)
        self.assertEqual(focused["whole_image"], report["whole_image"])

    def test_alpha_focus_limits_rankings_and_marks(self):
        reference = Image.new("RGB", (64, 32), (80, 80, 80))
        Image.new("RGB", reference.size, (120, 120, 120)).save(self.args.draft)
        reference.save(self.args.reference)
        self.args.focus_mask = self.args.draft.with_name("rgba.png")
        mask = Image.new("RGBA", reference.size, (255, 255, 255, 127))
        mask.putpixel((50, 12), (0, 0, 0, 128))
        mask.save(self.args.focus_mask)
        self.args.previews = 1
        report = self.report()
        self.assertEqual(report["focus"]["sample_pixels"], 1)
        self.assertEqual(report["focus"]["mask"]["channel"], "alpha")
        self.assertEqual(report["focus"]["measurement"]["appearance"]["interior_color_error_pixels"], 1)
        self.assertEqual(len(report["appearance_hotspots"]), 1)
        self.assertEqual(report["appearance_hotspots"][0]["box_xyxy"], [32, 0, 64, 32])
        self.assertEqual(report["whole_image"]["appearance"]["interior_color_error_pixels"], 2048)
        with Image.open(self.args.out / "focus-appearance.png") as image:
            self.assertEqual(image.getpixel((50, 12)), (255, 193, 79))
            self.assertNotEqual(image.getpixel((49, 12)), (255, 193, 79))

    def test_focus_mask_requires_aligned_nonempty_selection(self):
        Image.new("RGB", (32, 32)).save(self.args.reference)
        Image.new("RGB", (32, 32)).save(self.args.draft)
        self.args.focus_mask = self.args.draft.with_name("mask.png")
        Image.new("L", (31, 32), 255).save(self.args.focus_mask)
        with self.assertRaisesRegex(ValueError, "same pixel size"):
            analyze(self.args)
        Image.new("L", (32, 32)).save(self.args.focus_mask)
        with self.assertRaisesRegex(ValueError, "selects no pixels"):
            analyze(self.args)
        self.assertFalse(self.args.out.exists())

    def test_paired_diagnostics_locate_resolved_and_introduced_color_errors(self):
        reference = Image.new("RGB", (96, 32), (100, 100, 100))
        baseline, draft = reference.copy(), reference.copy()
        # This tint differs in RGB while rounding to the same luminance.
        tint = (130, 85, 100)
        ImageDraw.Draw(baseline).rectangle((8, 8, 15, 15), fill=tint)
        ImageDraw.Draw(draft).rectangle((50, 8, 57, 15), fill=tint)
        reference.save(self.args.reference)
        draft.save(self.args.draft)
        self.args.baseline = self.args.draft.with_name("baseline.png")
        baseline.save(self.args.baseline)
        self.args.regions = self.args.draft.with_name("regions.json")
        self.args.regions.write_text(json.dumps({"left": [0, 0, 32, 32], "right": [32, 0, 64, 32]}), encoding="utf-8")
        self.args.focus_mask = self.args.draft.with_name("selection.png")
        selection = Image.new("L", reference.size)
        selection.putpixel((10, 10), 255)
        selection.putpixel((52, 10), 255)
        selection.save(self.args.focus_mask)

        report = self.report()
        paired = report["comparison"]
        self.assertEqual(paired["whole_image"]["mean_rgb_absolute_error"]["delta"], 0)
        self.assertEqual(paired["whole_image"]["error_pixels"]["interior_color_error"], {"resolved": 64, "introduced": 64})
        self.assertEqual(paired["regions"]["left"]["error_pixels"]["interior_color_error"], {"resolved": 64, "introduced": 0})
        self.assertEqual(paired["regions"]["right"]["error_pixels"]["interior_color_error"], {"resolved": 0, "introduced": 64})
        self.assertEqual(paired["focus"]["common_interior_pixels"], 2)
        self.assertEqual(paired["focus"]["error_pixels"]["interior_color_error"], {"resolved": 1, "introduced": 1})
        self.assertEqual(paired["hotspots"]["interior_appearance"]["introduced"], [{"box_xyxy": [32, 0, 64, 32], "pixels": 1}])
        with Image.open(self.args.out / "appearance-changes.png") as preview:
            self.assertEqual(preview.getpixel((10, 10)), (49, 219, 202))
            self.assertEqual(preview.getpixel((52, 10)), (255, 83, 123))
            self.assertNotEqual(preview.getpixel((51, 10)), (255, 83, 123))

    def test_edit_scope_measures_changed_pixels_inside_and_outside_focus(self):
        reference = Image.new("RGBA", (32, 32), (100, 100, 100, 255))
        baseline = reference.copy()
        baseline.putpixel((5, 6), (160, 100, 100, 255))
        draft = baseline.copy()
        draft.putpixel((5, 6), (130, 100, 100, 255))
        draft.putpixel((7, 6), (100, 100, 100, 130))
        draft.putpixel((10, 6), (160, 100, 100, 255))
        draft.putpixel((16, 6), (160, 100, 100, 255))
        reference.save(self.args.reference)
        draft.save(self.args.draft)
        self.args.baseline = self.args.draft.with_name("baseline.png")
        baseline.save(self.args.baseline)
        self.args.alpha_mode = "stored-rgb"
        self.args.regions = self.args.draft.with_name("regions.json")
        self.args.regions.write_text(json.dumps({"left": [0, 0, 16, 32]}), encoding="utf-8")
        self.args.focus = "left"

        rectangular = self.report()["comparison"]["edit_scope"]
        self.assertEqual(rectangular["inside_focus"]["changed_rgba_pixels"], 3)
        self.assertEqual(rectangular["outside_focus"]["bounds_xyxy"], [16, 6, 17, 7])

        selection = Image.new("L", reference.size)
        for x in (5, 7, 16):
            selection.putpixel((x, 6), 255)
        self.args.focus_mask = self.args.draft.with_name("selection.png")
        selection.save(self.args.focus_mask)
        self.args.previews = 1
        comparison = self.report()["comparison"]
        self.assertEqual(comparison["edit_scope"], {
            "inside_focus": {
                "changed_rgba_pixels": 2, "bounds_xyxy": [5, 6, 8, 7],
                "mean_rgb_absolute_error": {"baseline": 10.0, "draft": 5.0, "delta": -5.0},
                "lower_error": 1, "higher_error": 0, "equal_error": 1,
            },
            "outside_focus": {
                "changed_rgba_pixels": 2, "bounds_xyxy": [10, 6, 17, 7],
                "mean_rgb_absolute_error": {"baseline": 0.0, "draft": 20.0, "delta": 20.0},
                "lower_error": 0, "higher_error": 2, "equal_error": 0,
            },
        })
        error_map = comparison["edit_error_map"]
        with Image.open(self.args.out / error_map["file"]) as image:
            self.assertEqual(image.size, reference.size)
            self.assertEqual(image.getpixel((5, 6)), (49, 219, 202))
            self.assertEqual(image.getpixel((10, 6)), (255, 83, 123))
            self.assertEqual(image.getpixel((16, 6)), (255, 83, 123))
            self.assertNotIn(image.getpixel((7, 6)), ((49, 219, 202), (255, 83, 123)))
        inside = error_map["previews"]["inside_focus"]
        self.assertEqual((inside["higher_error"], inside["lower_error"]), (0, 1))
        outside = error_map["previews"]["outside_focus"]
        self.assertEqual((outside["higher_error"], outside["lower_error"]), (2, 0))
        self.assertEqual(outside["box_xyxy"], [10, 6, 17, 7])
        self.assertEqual(outside["crop_box_xyxy"], [0, 0, 29, 19])
        self.assertEqual(outside["scale"], 3)
        with Image.open(self.args.out / outside["file"]) as image:
            self.assertEqual(image.size, (372, 77))
            self.assertEqual(image.getpixel((125, 38)), (100, 100, 100))
            self.assertEqual(image.getpixel((220, 38)), (160, 100, 100))
            self.assertEqual(image.getpixel((315, 38)), (255, 83, 123))
            self.assertNotEqual(image.getpixel((300, 38)), (49, 219, 202))

        baseline.save(self.args.draft)
        comparison = self.report()["comparison"]
        self.assertEqual(comparison["edit_error_map"]["previews"], {})
        for measurement in comparison["edit_scope"].values():
            self.assertEqual(measurement["changed_rgba_pixels"], 0)
            self.assertIsNone(measurement["bounds_xyxy"])
            self.assertIsNone(measurement["mean_rgb_absolute_error"]["delta"])

    def test_paired_color_transitions_require_common_interior(self):
        reference = Image.new("RGB", (32, 32), (100, 100, 100))
        baseline = Image.new("RGB", reference.size, (130, 85, 100))
        draft = baseline.copy()
        ImageDraw.Draw(draft).line((16, 0, 16, 31), fill="black")
        reference.save(self.args.reference)
        draft.save(self.args.draft)
        self.args.baseline = self.args.draft.with_name("baseline.png")
        Image.new("RGB", (31, 32)).save(self.args.baseline)
        with self.assertRaisesRegex(ValueError, "baseline must have the same pixel size"):
            analyze(self.args)
        self.assertFalse(self.args.out.exists())

        baseline.save(self.args.baseline)
        paired = self.report()["comparison"]
        self.assertGreater(paired["whole_image"]["error_pixels"]["draft_unmatched"]["introduced"], 0)
        self.assertLess(paired["whole_image"]["common_interior_pixels"], 32 * 32)
        self.assertEqual(paired["whole_image"]["error_pixels"]["interior_color_error"], {"resolved": 0, "introduced": 0})
        self.assertEqual(paired["whole_image"]["reference_edge_recall"], {"baseline": None, "draft": None, "delta": None})

    def test_linked_hotspots_pick_both_verified_revisions_at_the_same_coordinates(self):
        reference = Image.new("RGBA", (64, 32), (100, 100, 100, 255))
        baseline, draft = reference.copy(), reference.copy()
        ImageDraw.Draw(baseline).rectangle((8, 8, 15, 15), fill=(130, 85, 100, 255))
        ImageDraw.Draw(draft).rectangle((42, 8, 49, 15), fill=(130, 85, 100, 255))
        reference.save(self.args.reference)
        draft.save(self.args.draft)
        self.args.baseline = self.args.draft.with_name("baseline.png")
        baseline.save(self.args.baseline)
        self.args.baseline_project = self.args.draft.with_name("baseline-project")
        self.args.draft_project = self.args.draft.with_name("draft-project")
        self.args.baseline_project.mkdir()
        self.args.draft_project.mkdir()
        self.args.draft_rev = "r004"
        self.args.baseline_rev = None
        self.args.color_probes = self.args.draft.with_name("probes.json")
        self.args.color_probes.write_text(json.dumps({
            "local_tint": {"box_xyxy": [38, 4, 54, 20], "swatch_rgb": [100, 100, 100], "max_channel_delta": 0},
        }), encoding="utf-8")
        self.args.focus_mask = self.args.draft.with_name("selection.png")
        mask = Image.new("L", reference.size)
        included = {(x, 11) for x in (9, 11, 14, 43, 45, 48)}
        for point in included:
            mask.putpixel(point, 255)
        mask.save(self.args.focus_mask)
        queries = []
        batches = []
        legacy = False
        switched = False

        def engine(_, command, *flags, timeout=35):
            if command == "capabilities":
                return {} if legacy else {"pixel_pick_max_points": 128}
            is_draft = Path(flags[-1]) == self.args.draft_project
            role, revision = ("draft", "r004") if is_draft else ("baseline", "r002")
            identity = {"project_id": role, "revision_id": revision, "render_profile": "fixture",
                        "revision": {"number": int(revision[1:]), "blob_sha256": "a" * 64}}
            if command == "export":
                image = draft if is_draft else baseline
                image.save(flags[flags.index("-out") + 1])
                return identity
            self.assertEqual(command, "pick")
            self.assertEqual(flags[flags.index("-rev") + 1], revision)
            if switched:
                identity["revision"]["blob_sha256"] = "b" * 64

            def hit(point):
                queries.append((role, tuple(point)))
                return {"xy": point, "hits": [{"object": {"id": f"{role}-fill"}}]}

            if legacy:
                point = list(map(int, flags[flags.index("-at") + 1].split(",")))
                return {**identity, **hit(point)}
            batch = json.loads(Path(flags[flags.index("-points") + 1]).read_text(encoding="utf-8"))
            batches.append(role)
            return {**identity, "points": [hit(point) for point in batch]}

        with patch("reference_project.run_engine", side_effect=engine):
            report = self.report()
            self.assertTrue(report["project_linking"]["sources"]["draft"]["verified_matching_rgba_pixels"])
            self.assertEqual(report["project_linking"]["sources"]["baseline"]["revision_id"], "r002")
            appearance = report["comparison"]["hotspots"]["interior_appearance"]
            for direction, x_min in (("resolved", 8), ("introduced", 42)):
                samples = appearance[direction][0]["project_samples"]["interior_appearance"]
                self.assertEqual(len(samples), 3)
                for sample in samples:
                    self.assertIn(sample["xy"][0], range(x_min, x_min + 8))
                    self.assertIn(tuple(sample["xy"]), included)
                    self.assertEqual(sample["baseline"]["object"]["id"], "baseline-fill")
                    self.assertEqual(sample["draft"]["object"]["id"], "draft-fill")
            probe_samples = report["color_probes"]["probes"]["local_tint"]["project_samples"]["reference_only"]
            self.assertEqual(len(probe_samples), 3)
            for sample in probe_samples:
                self.assertIn(sample["xy"][0], range(42, 50))
                self.assertIn(sample["xy"][1], range(8, 16))
                self.assertEqual(sample["baseline"]["object"]["id"], "baseline-fill")
                self.assertEqual(sample["draft"]["object"]["id"], "draft-fill")
            self.assertEqual(len(queries), len(set(queries)), "same revision and coordinate were looked up twice")
            self.assertCountEqual(batches, ("baseline", "draft"), "lookup was not grouped into one batch per revision")

            legacy = True
            queries.clear()
            self.args.out = self.args.out.with_name("legacy")
            self.assertEqual(self.report(), report, "engine without batch support changed diagnostic samples")
            legacy = False

            switched = True
            self.args.out = self.args.out.with_name("wrong-identity")
            with self.assertRaisesRegex(ValueError, "snapshot changed"):
                analyze(self.args)
            self.assertFalse(self.args.out.exists())

    def test_project_links_require_exact_input_rgba(self):
        transparent = Image.new("RGBA", (32, 32), (240, 30, 30, 0))
        transparent.save(self.args.reference)
        transparent.save(self.args.draft)
        self.args.draft_project = self.args.draft.with_name("project")
        self.args.draft_project.mkdir()

        def engine(_, command, *flags, timeout):
            self.assertEqual(command, "export")
            Image.new("RGBA", transparent.size).save(flags[flags.index("-out") + 1])
            return {"project_id": "test", "revision_id": "r001", "revision": {"number": 1}, "render_profile": "fixture"}

        with patch("reference_project.run_engine", side_effect=engine):
            with self.assertRaisesRegex(ValueError, "does not reproduce the input image's RGBA"):
                analyze(self.args)
        self.assertFalse(self.args.out.exists())

    def test_preview_reports_exact_edit_footprint_and_rejects_mismatches(self):
        reference = Image.new("RGBA", (32, 32), (100, 100, 100, 255))
        baseline, draft = reference.copy(), reference.copy()
        baseline.putpixel((5, 4), (130, 100, 100, 255))
        draft.putpixel((8, 6), (100, 124, 100, 255))
        for image, value in ((baseline, 20), (draft, 30)):
            image.putpixel((6, 5), (value, 100, 100, 0))
        self.args.baseline = self.args.draft.with_name("baseline.png")
        for image, path in ((reference, self.args.reference), (baseline, self.args.baseline), (draft, self.args.draft)):
            image.save(path)
        profile = "p0b-vector-v1+srgb-src-over-v1"
        header = f'dezirobroso-render-v1\n"{profile}"\n32 32\nstraight-alpha RGBA8\n'.encode("ascii")
        meta = {
            "render_profile": profile,
            "base": {"number": 2, "blob_sha256": "a" * 64},
            "candidate_digest": "b" * 64,
            "baseline_render_digest": hashlib.sha256(header + baseline.tobytes()).hexdigest(),
            "candidate_render_digest": hashlib.sha256(header + draft.tobytes()).hexdigest(),
            "changed_pixels": 3,
            "bounds_xywh": [5, 4, 4, 3],
        }
        self.args.preview_observation = self.args.draft.with_name("observation.json")
        self.args.preview_observation.write_text(json.dumps(meta), encoding="utf-8")

        preview = self.report()["comparison"]["preview"]
        self.assertEqual(preview["base"], meta["base"])
        self.assertEqual(preview["changed_rgba_pixels"], 3)
        self.assertEqual(preview["bounds_xyxy"], [5, 4, 9, 7])
        self.assertEqual(preview["edit_footprint"], {
            "mean_rgb_absolute_error": {"baseline": 55, "draft": 54.333, "delta": -0.667},
            "lower_error": 1, "higher_error": 1, "equal_error": 1,
        })

        self.args.out = self.args.out.with_name("mismatch")
        self.args.preview_observation.write_text(json.dumps({**meta, "changed_pixels": 4}), encoding="utf-8")
        with self.assertRaisesRegex(ValueError, "pixel change count or bounds"):
            analyze(self.args)
        self.args.preview_observation.write_text(json.dumps(meta), encoding="utf-8")
        draft.putpixel((6, 5), (50, 100, 100, 0))
        draft.save(self.args.draft)
        with self.assertRaisesRegex(ValueError, "candidate RGBA pixels"):
            analyze(self.args)
        self.assertFalse(self.args.out.exists())

    def test_linked_proposal_is_verified_even_without_hotspots(self):
        pixels = Image.new("RGBA", (32, 32), (100, 100, 100, 255))
        for path in (self.args.reference, self.args.draft):
            pixels.save(path)
        self.args.baseline = self.args.draft
        self.args.baseline_project = self.args.draft.with_name("project")
        self.args.baseline_project.mkdir()
        self.args.draft_proposal = self.args.draft.with_name("proposal.json")
        self.args.draft_proposal.touch()
        self.args.preview_observation = self.args.draft.with_name("observation.json")
        profile = "p0b-vector-v1+srgb-src-over-v1"
        header = f'dezirobroso-render-v1\n"{profile}"\n32 32\nstraight-alpha RGBA8\n'.encode("ascii")
        digest = hashlib.sha256(header + pixels.tobytes()).hexdigest()
        base = {"number": 1, "blob_sha256": "a" * 64}
        self.args.preview_observation.write_text(json.dumps({
            "base": base, "render_profile": profile, "candidate_digest": "b" * 64,
            "baseline_render_digest": digest, "candidate_render_digest": digest,
            "changed_pixels": 0, "bounds_xywh": [0, 0, 0, 0],
        }), encoding="utf-8")

        snapshot = {"project_id": "test", "render_profile": profile}

        def engine(_, command, *flags, timeout=35):
            if command == "export":
                pixels.save(flags[flags.index("-out") + 1])
                return {**snapshot, "revision_id": "r001", "revision": base}
            self.assertEqual(command, "pick")
            self.assertIn("-proposal", flags)
            self.assertIn("0,0", flags)
            return {**snapshot, "revision_id": "r002", "base": base, "candidate_digest": "b" * 64,
                    "candidate_render_digest": digest, "xy": [0, 0], "hits": []}

        with patch("reference_project.run_engine", side_effect=engine) as process:
            report = self.report()
        self.assertEqual(process.call_count, 2)
        self.assertTrue(report["project_linking"]["sources"]["draft"]["verified_matching_rgba_pixels"])
        self.assertEqual(report["comparison"]["preview"]["changed_rgba_pixels"], 0)


if __name__ == "__main__":
    unittest.main()
