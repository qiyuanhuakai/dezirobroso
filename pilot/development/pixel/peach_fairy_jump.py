"""Author a front-facing jump from the original layered Peach Fairy cells."""

import argparse
from dataclasses import dataclass
import json
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

from peach_fairy_walk import cells, composite, flexible_cel, palette_document, planted_leg, separated
from peach_chibi_animation import take


SIZE = (73, 105)
ORIGIN = (13, 25)
GROUND = ORIGIN[1] + 70
LAYERS = ("左腿", "右腿", "左鞋", "右鞋", "左侧发梢", "右侧发梢", "头发、脸与衣裙",
          "左袖与手", "右袖与手", "左裙尾", "右裙尾", "双眼")


@dataclass(frozen=True)
class JumpPose:
    name: str
    duration_ms: int
    body_y: int
    # Shoe displacement is measured from the standing sole, independently of the pelvis.
    left: tuple[int, int] = (0, 0)
    right: tuple[int, int] = (0, 0)
    sleeves: tuple[int, int] = (0, 0)  # outward displacement, shortening
    skirt: tuple[int, int] = (0, 0)
    hair: tuple[int, int] = (0, 0)


JUMP = (
    JumpPose("站稳", 170, 0),
    JumpPose("屈膝", 75, 2, sleeves=(1, 0), skirt=(1, 0), hair=(1, 0)),
    JumpPose("蓄力", 95, 3, sleeves=(-1, 1), skirt=(2, 1), hair=(1, 1)),
    JumpPose("蹬地", 50, 1, sleeves=(-1, 0), skirt=(1, 0), hair=(0, 0)),
    JumpPose("双脚离地", 52, -4, (-1, 4), (1, 4), (1, 1), (0, 0), (-1, 0)),
    JumpPose("上升", 56, -9, (-1, 10), (1, 11), (3, 2), (-1, 0), (-1, 0)),
    JumpPose("收腿", 60, -14, (-1, 16), (2, 17), (4, 3), (1, 1), (0, 1)),
    JumpPose("腾空最高点", 78, -17, (-2, 19), (2, 20), (5, 4), (2, 2), (2, 1)),
    JumpPose("展开", 61, -15, (-2, 16), (2, 17), (5, 3), (3, 2), (2, 2)),
    JumpPose("下降", 55, -11, (-1, 12), (1, 12), (4, 2), (3, 2), (3, 2)),
    JumpPose("伸腿准备落地", 49, -6, (0, 5), (0, 6), (3, 1), (2, 1), (3, 1)),
    JumpPose("双脚触地", 54, 0, sleeves=(2, 0), skirt=(1, 0), hair=(2, 1)),
    JumpPose("缓冲", 82, 3, sleeves=(2, 0), skirt=(2, 1), hair=(1, 0)),
    JumpPose("起身", 78, 1, sleeves=(0, 0), skirt=(1, 0), hair=(0, 0)),
    JumpPose("回到站姿", 190, 0),
)


def jump_parts(reference):
    legs, shoes, trunk, arms, hems, eyes = separated(reference)
    original = composite((*legs, *shoes, trunk, *arms, *hems, eyes), trunk.size)
    # The inner toe outline has cells outside the leg selection. Move them to
    # the shoe so they follow it instead of lingering below a lifted foot.
    for y in range(63, trunk.height):
        for x in range(trunk.width):
            pixel = trunk.getpixel((x, y))
            if pixel[3]:
                side = 0 if x < 24 else 1
                shoes[side].putpixel((x, y), pixel)
                trunk.putpixel((x, y), (0,0,0,0))
    hair = (
        take(trunk, ((0,43),(8,43),(10,45),(10,50),(11,54),(8,56),(0,56))),
        take(trunk, ((46,43),(38,43),(36,45),(36,49),(35,54),(39,56),(46,56))),
    )
    rest = (*legs, *shoes, *hair, trunk, *arms, *hems, eyes)
    assert composite(rest,trunk.size).tobytes() == original.tobytes(), "Standing art must be identical after separation"
    return rest


def at(cel, body_y=0):
    result = Image.new("RGBA", SIZE)
    result.alpha_composite(cel,(ORIGIN[0],ORIGIN[1]+body_y))
    return result


def swing_pair(pair, row, movement):
    width, pull_up = movement
    return tuple(flexible_cel(cel,row,sign*width,pull_up) for sign,cel in zip((-1,1),pair,strict=True))


def jump_poses(reference):
    rest = jump_parts(reference)
    for phase in JUMP:
        if phase.body_y == 0 and phase.left == (0,0) and phase.right == (0,0) and all(
            pair == (0,0) for pair in (phase.sleeves,phase.skirt,phase.hair)
        ):
            yield phase, tuple(at(cel) for cel in rest)
            continue
        limbs = [planted_leg(calf,shoe,*position,phase.body_y)
                 for calf,shoe,position in zip(rest[:2],rest[2:4],(phase.left,phase.right),strict=True)]
        cels = [at(limb[kind]) for kind in range(2) for limb in limbs]
        hair = swing_pair(rest[4:6],43,phase.hair)
        arms = swing_pair(rest[7:9],42,phase.sleeves)
        hems = swing_pair(rest[9:11],57,phase.skirt)
        cels.extend(at(cel,phase.body_y) for cel in (*hair,rest[6],*arms,*hems,rest[11]))
        yield phase,tuple(cels)


def save_poses(reference, out):
    out.mkdir(parents=True, exist_ok=True)
    poses=[]
    frames = list(jump_poses(reference))
    columns, zoom, label_height = 5, 3, 24
    tile_width, tile_height = SIZE[0]*zoom, SIZE[1]*zoom+label_height
    preview = Image.new("RGB",(columns*tile_width,3*tile_height),"#eee3e4")
    draw = ImageDraw.Draw(preview)
    font = ImageFont.truetype("C:/Windows/Fonts/msyh.ttc",15)
    for i,(phase,layers) in enumerate(frames):
        grid = palette_document(phase.name,[(name,cells(image)) for name,image in zip(LAYERS,layers,strict=True)])
        file = f"pose-{i:02}.json"
        (out/file).write_text(json.dumps(grid,ensure_ascii=False,indent=2)+"\n",encoding="utf-8")
        poses.append({"name":phase.name,"grid":file,"duration_ms":phase.duration_ms,"body_y":phase.body_y,
                      "left_shoe":phase.left,"right_shoe":phase.right})
        x,y = i%columns*tile_width,i//columns*tile_height
        ground = y+label_height+GROUND*zoom
        draw.line((x+15,ground,x+tile_width-15,ground),fill="#bcaeb0")
        draw.text((x+8,y+5),phase.name,fill="#53364a",font=font)
        picture = composite(layers,SIZE).resize((SIZE[0]*zoom,SIZE[1]*zoom),Image.Resampling.NEAREST)
        preview.paste(picture,(x,y+label_height),picture)
    preview.save(out/"起跳逐帧.png")
    (out/"poses.json").write_text(json.dumps(poses,ensure_ascii=False,indent=2)+"\n",encoding="utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--idle",type=Path,required=True)
    parser.add_argument("--out",type=Path,required=True)
    args=parser.parse_args()
    save_poses(args.idle,args.out)
