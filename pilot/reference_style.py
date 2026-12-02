"""Measure value and local contrast by spatial scale in aligned material samples."""

import math

from PIL import ImageChops, ImageFilter, ImageStat


def luminance_bands(image, sample_scale=1):
    luminance = image.convert("L")
    fine = luminance.filter(ImageFilter.GaussianBlur(sample_scale))
    broad = luminance.filter(ImageFilter.GaussianBlur(4 * sample_scale))
    return {
        "value": broad,
        "coarse_value": luminance.filter(ImageFilter.GaussianBlur(12 * sample_scale)),
        "fine_contrast": ImageChops.difference(luminance, fine),
        "mid_contrast": ImageChops.difference(fine, broad),
        "dark_detail": ImageChops.subtract(fine, luminance),
    }


def measure_sample(image, bands, box):
    values = bands["value"].crop(box).histogram()
    size = sum(values)

    def percentile(proportion):
        count = 0
        for value, pixels in enumerate(values):
            count += pixels
            if count >= proportion * size:
                return value
        raise ValueError("Material sample needs at least one pixel")

    dark = bands["dark_detail"].crop(box).histogram()
    return {
        "median_rgb": ImageStat.Stat(image.crop(box)).median,
        "value_p10_p50_p90": [percentile(q) for q in (.1, .5, .9)],
        "fine_contrast_mean": round(ImageStat.Stat(bands["fine_contrast"].crop(box)).mean[0], 3),
        "mid_contrast_mean": round(ImageStat.Stat(bands["mid_contrast"].crop(box)).mean[0], 3),
        "dark_detail_coverage": round(sum(dark[6:]) / size, 4),
    }


def compare_coarse_value(reference, candidate, box):
    ref, sample = reference.crop(box), candidate.crop(box)
    brighter = ImageStat.Stat(ImageChops.subtract(sample, ref))
    darker = ImageStat.Stat(ImageChops.subtract(ref, sample))
    bias = brighter.mean[0] - darker.mean[0]
    mean_square = brighter.rms[0] ** 2 + darker.rms[0] ** 2
    return {
        "mean_signed_delta": round(bias, 3),
        "mean_absolute_delta": round(brighter.mean[0] + darker.mean[0], 3),
        "centered_rms_delta": round(math.sqrt(max(0, mean_square - bias**2)), 3),
    }


def compare_samples(regions, reference, draft, baseline=None, *, sample_scale=1):
    """Compare aligned images in raster coordinates with radii in canvas pixels."""
    frames = {"reference": reference, "draft": draft}
    if baseline is not None:
        frames["baseline"] = baseline
    bands = {name: luminance_bands(image, sample_scale) for name, image in frames.items()}
    regions_report = {}
    for name, box in regions.items():
        measurements = {key: measure_sample(image, bands[key], box) for key, image in frames.items()}
        value_differences = {key: compare_coarse_value(bands["reference"]["coarse_value"], maps["coarse_value"], box)
                             for key, maps in bands.items() if key != "reference"}
        regions_report[name] = {"box_xyxy": box, **measurements, "coarse_value_differences": value_differences}
    return {
        "settings": {"fine_blur_px": 1, "broad_blur_px": 4, "coarse_blur_px": 12,
                     "dark_detail_threshold_luminance": 6},
        "regions": regions_report,
    }
