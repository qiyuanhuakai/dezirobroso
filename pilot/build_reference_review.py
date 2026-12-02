"""Prepare anonymous, aligned comparison boards for a two-draft review."""

import argparse
import hashlib
import json
from pathlib import Path
from random import SystemRandom

from PIL import Image, ImageColor, ImageDraw

from analyze_reference import comparison_rgb, read_regions, read_rgba


def make_board(images, box, labels=("Reference", "A", "B")):
    crops = [image.crop(box) for image in images]
    size = crops[0].size
    scale = min(1.5, 460 / size[0], 720 / size[1])
    width, height = (max(1, round(length * scale)) for length in size)
    column = max(width, 64)
    gutter, header = 12, 24
    board = Image.new("RGB", (len(crops) * (column + gutter) - gutter, height + header), "#202028")
    draw = ImageDraw.Draw(board)
    for index, (label, crop) in enumerate(zip(labels, crops, strict=True)):
        x = index * (column + gutter)
        draw.text((x + 6, 5), label, fill="white")
        board.paste(crop.resize((width, height), Image.Resampling.LANCZOS), (x, header))
    return board


def build_review(args):
    reference, source = read_rgba(args.reference)
    drafts = [read_rgba(path) for path in args.draft]
    if any(image.size != reference.size for image, _ in drafts):
        raise ValueError("reference and both drafts must share the same aligned canvas")
    if len({source["sha256"], *(candidate["sha256"] for _, candidate in drafts)}) != 3:
        raise ValueError("the reference and drafts must be distinct files by content")
    regions = read_regions(args.regions, *reference.size)
    SystemRandom().shuffle(drafts)
    background = ImageColor.getcolor(args.background, "RGB")
    images = [comparison_rgb(image, background, args.alpha_mode) for image in (reference, *(pair[0] for pair in drafts))]
    args.out.mkdir(parents=True, exist_ok=False)
    board_list = [("overview", "overview.png", (0, 0, *reference.size))]
    board_list.extend((name, f"detail-{index:02d}.png", tuple(box)) for index, (name, box) in enumerate(regions.items(), 1))
    boards = []
    for name, file, box in board_list:
        path = args.out / file
        make_board(images, box).save(path)
        boards.append({"region": name, "file": file, "box_xyxy": box, "sha256": hashlib.sha256(path.read_bytes()).hexdigest()})

    key = {
        "format": "dezirobroso-reference-review-v1",
        "reference": source,
        "drafts": {label: entry for label, (_, entry) in zip(("A", "B"), drafts)},
        "canvas_size": reference.size,
        "alpha_mode": args.alpha_mode,
        "background_rgb": background if args.alpha_mode == "composite" else None,
        "boards": boards,
        "human_review": {"status": "pending", "received_responses": []},
    }
    (args.out / "review-key.json").write_text(json.dumps(key, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("reference", type=Path)
    parser.add_argument("draft", type=Path, nargs=2)
    parser.add_argument("--out", type=Path, required=True, help="new review directory to keep the assignment fixed")
    parser.add_argument("--regions", type=Path, help="named rectangles for detail boards")
    parser.add_argument("--alpha-mode", choices=("composite", "stored-rgb"), default="composite")
    parser.add_argument("--background", default="#a18b92")
    args = parser.parse_args()
    try:
        build_review(args)
    except (OSError, ValueError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()
