import unittest

from study_reentry import review_paint_replay, saved_paint_layer, shape_fingerprint, split_study_plan


class StudyReentryTest(unittest.TestCase):
    def test_split_keeps_original_paint_and_defers_dependent_motion_mapping(self):
        base = {"id": "panel-base", "name": "Pigment", "locked": True,
                "marks": [{"id": "preferred-fill", "stage": "base", "source": "outline",
                           "color": "#aa8877", "opacity_q16": 43000}]}
        shade = {"id": "panel-shade", "name": "Shadow",
                 "marks": [{"id": "soft-edge", "stage": "shade", "clip": "outline",
                            "color": "#884433", "opacity_q16": 23000, "path": "M 1 1 L 8 2 Z"}]}
        line = {"id": "panel-line", "name": "Pencil", "marks": [{"id": "outline-stroke"}]}
        guide = {"id": "guide", "name": "Guide", "reference_only": True, "marks": []}
        motion = [{"id": "panel", "mark_ids": ["preferred-fill", "outline-stroke"]}]
        plan = {"brief": {"paint_study": {"objects": [{"id": "panel", "region": "outline"}]}},
                "layers": [base, shade, guide, line], "shapes": {"outline": {"path": "M 0 0 L 4 2 Z"}},
                "motion_parts": motion}
        lineart, passes, deferred = split_study_plan(plan)
        self.assertEqual(lineart["layers"], [guide, line])
        self.assertEqual(lineart["shapes"], plan["shapes"])
        self.assertNotIn("motion_parts", lineart)
        self.assertEqual(deferred, plan["motion_parts"])
        self.assertEqual(saved_paint_layer(passes["base"]["panel"], "panel", "outline", "base"),
                         ("Pigment", base["marks"], True))
        self.assertEqual(saved_paint_layer(passes["shade"]["panel"], "panel", "outline", "shade"),
                         ("Shadow", shade["marks"], False))
        self.assertEqual(review_paint_replay(passes["shade"]["panel"], plan["shapes"]), {"status": "matched"})
        with self.assertRaisesRegex(ValueError, "no longer uses region"):
            saved_paint_layer(shade, "panel", "different-outline", "shade")

        plan["motion_parts"] = [{"id": "line-only", "mark_ids": ["outline-stroke"]}]
        lineart, _, deferred = split_study_plan(plan)
        self.assertEqual(lineart["motion_parts"], plan["motion_parts"])
        self.assertFalse(deferred)

    def test_replay_rebinds_only_marks_with_changed_inputs(self):
        outline = {"path": "M 0 0 H 20 V 10 H 0 Z"}
        old_post = {"path": "M 4 0 H 7 V 10 H 4 Z"}
        shapes = {"outline": outline, "post": {"path": "M 3 0 H 7 V 10 H 3 Z"}}
        layer = {"id": "panel-shade", "marks": [
            {"id": "surface", "clip": "outline", "path": "M 0 0 H 10 V 4 H 0 Z"},
            {"id": "shadow", "clip": "outline", "occluded_by": ["post"], "path": "M 0 0 H 8 V 4 H 0 Z"},
        ]}
        self.assertEqual(review_paint_replay(layer, shapes), {"status": "unrecorded"})
        layer["shape_fingerprints"] = {"outline": shape_fingerprint(outline), "post": shape_fingerprint(old_post)}
        self.assertEqual(review_paint_replay(layer, shapes), {
            "status": "rebound", "changed_shape_ids": ["post"],
            "affected_mark_ids": ["shadow"], "document_geometry_mark_ids": ["shadow"],
        })
        layer["locked"] = True
        with self.assertRaisesRegex(ValueError, "locked.*post"):
            review_paint_replay(layer, shapes)
        layer["locked"] = False
        layer["marks"][1]["override_path"] = "M 2 0 H 7 V 4 H 2 Z"
        with self.assertRaisesRegex(ValueError, "manual paths.*shadow"):
            review_paint_replay(layer, shapes)
        with self.assertRaisesRegex(ValueError, "missing shapes: post"):
            review_paint_replay(layer, {"outline": outline})
