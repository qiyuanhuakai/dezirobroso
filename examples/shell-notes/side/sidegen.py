"""Cut the 拾贝手记 side view out of a reference illustration.

    python sidegen.py REFERENCE.png

The reference is a three-quarter view, so the side art is cut out of it
directly: every part gets a box and a few seed pixels, and a pixel goes to
the part whose colours match it best among the parts whose box contains it.
Overlapping boxes (the face under the bangs, the eye inside the face) are
separated by colour instead of by hand-traced outlines, and every part
becomes one raster mark. The legs are the exception: they swing, so they are
flood-filled from seeds on the thigh, the sock and the shoe, and keep only
the leg's own pixels plus a strip of thigh painted up under the skirt.
Parts the reference does not show (the closed eye, the open mouth, the
stickers) keep vector art moved over from the front plan.

The figure is fitted inside the front view's bounds, because the renderer
frames the whole model and a side view that pokes outside would shift the
front view with it.
"""
import base64
import io
import json
import os
import re
import sys
import uuid

import cv2
import numpy as np
from PIL import Image

ROOT = os.path.dirname(os.path.abspath(__file__))
FRONT = os.path.join(ROOT, "..", "plan.json")
CANVAS = (768, 1024)
BINS = 24
# The front view's bounds on the canvas; the side view is fitted inside them.
FRONT_BOX = (111, 36, 707, 996)

# The two legs and their shoes, and the mesh each one is skinned on.
LEG_GROUPS = {
    "near": ("side_826ad67d_ed97_597e_beb3_158ac75b4576", "side_1115ca83_be91_56e8_ad2f_2d6f599e668b"),
    "far": ("side_5bf6cca1_0254_51ea_bd83_efa3e426b820", "side_72cbaaef_31c1_5825_a1cd_0deefcfe7fce"),
}
LEG_GRID = {"columns": 7, "rows": 16}
MERGED_AWAY = {"side_1115ca83_be91_56e8_ad2f_2d6f599e668b", "side_72cbaaef_31c1_5825_a1cd_0deefcfe7fce"}
# The legs swing, so their art has to be the leg alone: the skirt hem and the
# coat inside their boxes would swing with them and leave a hole where the
# skirt should be. Seeds sit on the thigh, the sock and the shoe of each leg,
# and a flood fill stopped by the outlines takes the rest of the leg.
LEG_SEEDS = {
    "near": [(390, 839), (392, 860), (388, 897), (419, 921), (434, 957), (470, 965)],
    "far": [(347, 850), (331, 882), (310, 928), (331, 957), (292, 936)],
}
# Hip and knee of each leg, in the reference's own coordinates. The hip sits
# above the hem, under the skirt, so a swing never opens a gap at the top.
LEG_JOINTS = {
    "near": {"hip": (390, 778), "knee": (391, 854)},
    "far": {"hip": (333, 780), "knee": (331, 840)},
}
# Detail the outlines wall off completely, so no seed can reach it: the lace
# bow sits on the near shoe. Boxes are in the reference's own coordinates.
LEG_DETAILS = {
    "near": [(407, 908, 450, 960)],
}
# How far the knee blends between the two bones, as a share of the leg's height.
KNEE_BAND = 0.12
# How far the thigh is painted up under the skirt, in canvas pixels.
LEG_EXTEND = 34
# How far a leg's art is carried behind whatever covers it, in canvas pixels.
LEG_MARGIN = 16


def box(x0, y0, x1, y1):
    return (x0, y0, x1, y1)


# part id -> (box, seed pixels). Order here is the layer order, back to front.
PARTS = [
    ("side_5bf6cca1_0254_51ea_bd83_efa3e426b820", box(322, 792, 408, 902), [(360, 830), (350, 870)]),      # 画面右 · 腿与白袜
    ("side_72cbaaef_31c1_5825_a1cd_0deefcfe7fce", box(270, 848, 402, 968), [(320, 900), (350, 930)]),      # 画面右 · 运动鞋
    ("side_826ad67d_ed97_597e_beb3_158ac75b4576", box(380, 792, 472, 908), [(425, 840), (420, 880)]),      # 画面左 · 腿与白袜
    ("side_1115ca83_be91_56e8_ad2f_2d6f599e668b", box(338, 872, 492, 1008), [(420, 950), (450, 930)]),    # 画面左 · 运动鞋
    ("side_e615c48b_f52f_508e_a790_c4e9af0fc3c1", box(146, 118, 548, 472), [(200, 300), (180, 380), (230, 220)]),  # 后发
    ("side_23b8e414_9faa_5208_b2d5_98935bec331f", box(496, 188, 554, 348), [(528, 250), (520, 300)]),      # 画面右 · 侧发束
    ("side_a7b43070_86a1_58e2_9e4b_4eefff53317b", box(296, 212, 554, 434), [(470, 410), (530, 350), (400, 380)]),  # 脸部
    ("side_910fa5d2_3994_51a5_b916_ca52a4c40a23", box(296, 286, 360, 380), [(325, 320), (335, 345)]),      # 双耳与耳廓
    ("side_a4aee944_d3bf_58a0_8d84_8cc9c820edaf", box(338, 118, 550, 338), [(450, 200), (400, 160), (500, 220)]),  # 前发主形、刘海与高光
    ("side_fe298a57_cd64_5262_921b_45d75dc63630", box(272, 242, 368, 458), [(300, 420), (310, 330)]),      # 画面左 · 侧发束
    ("side_004ed88b_26ef_50f2_8704_c633ff6e64b1", box(536, 390, 690, 520), [(610, 450), (580, 420)]),      # 手持海螺
    ("side_121a0d63_30bd_52e8_8e99_10da0260dda8", box(490, 462, 605, 578), [(520, 500), (540, 530)]),      # 画面右 · 肩部与上臂 · 外轮廓
    ("side_9583f07c_bc62_5065_8040_19f7ac854662", box(490, 462, 605, 578), [(520, 500), (540, 530)]),      # 画面右 · 肩部与上臂
    ("side_73cfed33_85f9_5380_8d70_abdd4192a62e", box(548, 468, 625, 578), [(575, 515)]),                   # 画面右 · 托贝前臂与袖口 · 外轮廓
    ("side_18747f0b_2729_5604_a1fe_2927f0057c31", box(548, 468, 625, 578), [(575, 515)]),                   # 画面右 · 托贝前臂与袖口
    ("side_9705313a_bb3b_532e_b153_a4967bd975a3", box(572, 484, 664, 570), [(620, 520), (640, 530)]),      # 画面右 · 托住海螺的手掌
    ("side_1a99f304_ac64_5ab1_afd6_bd8d12ee21b9", box(322, 408, 478, 620), [(400, 470), (430, 600)]),      # 衬衣、脖颈与腰带
    ("side_5212c17a_7278_5ec0_8c80_36d73697f964", box(292, 438, 530, 860), [(500, 520), (385, 505), (505, 700)]),  # 风衣 · 前襟与翻领
    ("side_e825da18_7dcc_53bb_bcef_cebe498869e6", box(170, 492, 328, 860), [(250, 800), (230, 700), (300, 760)]),  # 风衣 · 后摆与粉色内衬
    ("side_f6b34cae_487c_5a54_aca4_0bdc3738bf5d", box(340, 596, 530, 830), [(420, 700), (460, 760)]),      # 裙身
    ("side_de3b61d6_e5f6_5a5e_ad7d_3bba07550d2d", box(450, 580, 550, 732), [(500, 650), (480, 700)]),      # 便携录音机与贝壳挂坠
    ("side_1dd07a76_01fb_5803_b8b5_3a7c3da62810", box(412, 462, 482, 600), [(450, 550), (440, 480)]),      # 粉色挂绳与胸牌
    ("side_169d82b9_f6d5_55d4_9f0c_0270f2f3830d", box(230, 442, 364, 608), [(290, 520), (330, 470)]),      # 斜挎包 · 后肩带
    ("side_c2a78fee_85d0_5a23_8958_4ef9567d4b1d", box(170, 550, 370, 792), [(220, 700), (240, 630), (310, 720)]),  # 斜挎包 · 肩带、场记板与笔袋
    ("side_67fcc881_c7a9_511b_ae1f_2d279b6f0aa0", box(158, 512, 264, 628), [(190, 560), (175, 590)]),      # 左侧飘带
    ("side_68eebcf3_5cd7_57aa_9ce8_182d7c57d523", box(230, 462, 340, 742), [(280, 520), (270, 600)]),      # 画面左 · 肩部与上臂 · 外轮廓
    ("side_7aeb3992_0571_5d2d_9505_b840d176f72b", box(230, 462, 340, 742), [(280, 520), (270, 600)]),      # 画面左 · 肩部与上臂
    ("side_db0bb249_cf1e_5663_888c_dd76f034ac11", box(230, 598, 340, 742), [(280, 640)]),                   # 画面左 · 前臂与袖口 · 外轮廓
    ("side_fe8a451c_4310_52de_b583_84d8e957b0d3", box(230, 598, 340, 742), [(280, 640)]),                   # 画面左 · 前臂与袖口
    ("side_c365200e_7391_5ab0_b6a5_896845238d9c", box(242, 652, 330, 742), [(280, 700)]),                   # 画面左 · 垂手手背
    ("side_bdbf76e6_8a80_5e6d_94ec_7ed7cb4bd4de", box(242, 652, 330, 742), [(280, 700)]),                   # 画面左 · 无名指
    ("side_671007df_19db_5209_b9b1_3e1262c3c088", box(242, 652, 330, 742), [(280, 700)]),                   # 画面左 · 中指
    ("side_1467fac9_d7b5_5556_ba9b_89fae0a1d8da", box(242, 652, 330, 742), [(280, 700)]),                   # 画面左 · 食指
    ("side_834440ed_1d6e_52c3_bc29_d8158a719e22", box(242, 652, 330, 742), [(280, 700)]),                   # 画面左 · 拇指
    ("side_47762ee2_4449_5b6e_b672_f683feb7527a", box(242, 652, 330, 742), [(280, 700)]),                   # 画面左 · 指路食指
    ("side_a1bad2a1_418b_5d78_b889_b24cf1ce4068", box(242, 652, 330, 742), [(280, 700)]),                   # 画面左 · 掌心
    ("side_b2c157bc_f4f5_5d70_b9ec_b1c106395ce8", box(141, 13, 527, 257), [(300, 60), (450, 60), (420, 105)]),  # 奶油色贝雷帽与莓粉帽箍
    ("side_086de937_b6e6_5b17_a826_588556eeda9e", box(226, 98, 370, 250), [(300, 160), (330, 190)]),        # 画面左 · 贝雷帽蝴蝶结
    ("side_96b26c83_d4b6_5106_a493_5cff3dc76e71", box(412, 250, 488, 388), [(455, 365), (450, 268)]),      # 上眼褶与脸颊笔触
    ("side_81e03d6a_a745_5f35_a2d9_a0191f428543", box(390, 283, 480, 360), [(410, 322), (465, 330)]),      # 画面左 · 眼白与眼形
    ("side_8666221d_4de6_56a6_9112_a0413bdc4654", box(412, 288, 472, 354), [(445, 322), (440, 340)]),      # 画面左 · 虹膜与眼神光
    ("side_0a1a77e8_ebd9_5c30_afa8_bdb96da6347e", box(390, 278, 484, 322), [(430, 292), (460, 300)]),      # 画面左 · 睫毛与上眼线
    ("side_171e1d1c_6690_5806_99bf_272ef25297b5", box(398, 243, 482, 287), [(450, 255)]),                   # 眉形 · 刘海下
    ("side_45a18ddd_e278_5b4e_b48a_ddffc93394df", box(476, 366, 530, 400), [(505, 382)]),                   # 休息口型 · 替换件
    ("side_cc856795_97ee_5034_9647_245f1bca9a40", box(310, 366, 360, 440), [(335, 400), (340, 380)]),      # 画面左 · 海螺耳坠
]

# Where the alternates the reference does not show land in the new layout.
ALTERNATE_TARGETS = {
    "闭眼替换件 · 画面左": (435, 318),
    "微笑 · 唇线、齿与舌": (505, 384),
    "笑眼 · l": (435, 318),
    "汗滴": (300, 240),
    "贴纸 · 桃心": (520, 205),
    "贴纸 · 星芒": (240, 265),
}

# Vector parts the reference does not show keep the art the previous plan
# already moved over from the front plan.
KEEP_VECTOR = [
    "side_6bb8e700_5650_5dbb_ad65_c9703ec2f4c4",   # 微笑 · 唇线、齿与舌
    "side_82c91646_e732_5d03_837c_be254d570ce4",   # 闭眼替换件 · 画面左
    "side_af31be9d_e051_56ff_882a_6437933e0d3b",   # 笑眼 · l
    "side_9836d19b_d1fb_5982_9ed5_a3ce7de0c512",   # 汗滴
    "side_d52e5b83_a09b_55c2_9c15_21004e9e491a",   # 贴纸 · 桃心
    "side_fbbe7691_0d43_5346_8f08_ea0581704e9a",   # 贴纸 · 星芒
]
# Parts that never move in the side view; everything else animates, so the
# static parts keep their art underneath them.
STATIC = {
    "side_b2c157bc_f4f5_5d70_b9ec_b1c106395ce8",   # 奶油色贝雷帽与莓粉帽箍
    "side_086de937_b6e6_5b17_a826_588556eeda9e",   # 画面左 · 贝雷帽蝴蝶结
    "side_a7b43070_86a1_58e2_9e4b_4eefff53317b",   # 脸部轮廓、腮红与面部阴影
    "side_910fa5d2_3994_51a5_b916_ca52a4c40a23",   # 双耳与耳廓
    "side_1a99f304_ac64_5ab1_afd6_bd8d12ee21b9",   # 衬衣、脖颈与腰带
    "side_5212c17a_7278_5ec0_8c80_36d73697f964",   # 风衣 · 前襟与翻领
    "side_e825da18_7dcc_53bb_bcef_cebe498869e6",   # 风衣 · 后摆与粉色内衬
    "side_f6b34cae_487c_5a54_aca4_0bdc3738bf5d",   # 裙身
    "side_de3b61d6_e5f6_5a5e_ad7d_3bba07550d2d",   # 便携录音机与贝壳挂坠
    "side_1dd07a76_01fb_5803_b8b5_3a7c3da62810",   # 粉色挂绳与胸牌
    "side_169d82b9_f6d5_55d4_9f0c_0270f2f3830d",   # 斜挎包 · 后肩带
    "side_c2a78fee_85d0_5a23_8958_4ef9567d4b1d",   # 斜挎包 · 肩带、场记板与笔袋
}

# Parts that reuse another part's art so a cross-fade between them is seamless.
DUPLICATE = {
    "side_a1bad2a1_418b_5d78_b889_b24cf1ce4068": ["side_c365200e_7391_5ab0_b6a5_896845238d9c"],  # 掌心 -> 垂手手背
}

# Parts the three-quarter view hides.
DROP = [
    "side_1607ff9c_e6d7_531f_bd3a_dc1e7a651ccf",   # 画面右 · 虹膜与眼神光
    "side_5ef02f8c_b41a_5751_aeaf_bf82a2ce6e7b",   # 画面右 · 眼白与眼形
    "side_48790d6e_f29d_5020_a3b6_c662ac0312f0",   # 画面右 · 睫毛与上眼线
    "side_3e147c77_782e_52c2_a201_f5f897cbfb32",   # 闭眼替换件 · 画面右
    "side_6475853a_70bc_5044_b8c9_a693b337d9e6",   # 笑眼 · r
    "side_5832eb5a_f5d3_5a2c_8f75_3a9516f92b43",   # 画面右 · 海螺耳坠
]


# The regions, seeds and alternate targets below were authored against the
# reference mapped at this scale with its top-left here.
OLD_SCALE, OLD_X, OLD_Y = 0.484, 147, 18


def cut_reference(path):
    """Remove the background and fit the figure onto the plan canvas."""
    from collections import deque

    im = Image.open(path).convert("RGB")
    a = np.asarray(im).astype(np.int16)
    h, w, _ = a.shape
    white = a.min(axis=2) > 236
    bg = np.zeros((h, w), bool)
    queue = deque()
    for x in range(w):
        for y in (0, h - 1):
            if white[y, x] and not bg[y, x]:
                bg[y, x] = True
                queue.append((y, x))
    for y in range(h):
        for x in (0, w - 1):
            if white[y, x] and not bg[y, x]:
                bg[y, x] = True
                queue.append((y, x))
    while queue:
        y, x = queue.popleft()
        for dy, dx in ((1, 0), (-1, 0), (0, 1), (0, -1)):
            ny, nx = y + dy, x + dx
            if 0 <= ny < h and 0 <= nx < w and not bg[ny, nx] and white[ny, nx]:
                bg[ny, nx] = True
                queue.append((ny, nx))
    alpha = np.where(bg, 0, 255).astype(np.uint8)
    rgba = np.dstack([a.astype(np.uint8), alpha])
    figure = Image.fromarray(rgba, "RGBA")
    ys, xs = np.where(alpha > 0)
    return figure.crop((xs.min(), ys.min(), xs.max() + 1, ys.max() + 1))


def extend_up(art, mine, height, slack=14):
    """Carry the top of a limb upward, so a swing never opens a gap.

    Only the columns that reach the hem are carried: the ones that start at
    the shoe would otherwise grow a curtain above it.
    """
    h, w = mine.shape
    tops = np.where(mine.any(axis=0), mine.argmax(axis=0), h)
    hem = int(tops[tops < h].min()) if (tops < h).any() else h
    fill = np.zeros((h, w, 3), np.uint8)
    mask = np.zeros((h, w), bool)
    for x in range(w):
        top = int(tops[x])
        if top >= h or top > hem + slack:
            continue
        fill[max(0, top - height):top, x] = art[min(h - 1, top + 3), x, :3]
        mask[max(0, top - height):top, x] = True
    return fill, mask


def fill_holes(mask):
    """Add the pixels the mask surrounds but the fill could not reach."""
    free = (~mask).astype(np.uint8)
    count, labels = cv2.connectedComponents(free, connectivity=4)
    border = np.unique(np.concatenate([labels[0, :], labels[-1, :], labels[:, 0], labels[:, -1]]))
    outside = np.isin(labels, border)
    return mask | (~mask & ~outside)


def nearest_fill(rgb, own, hidden):
    """Colour every hidden pixel with the nearest pixel the part owns."""
    h, w = own.shape
    col = np.where(own[:, :, None], rgb, 0).astype(np.uint8)
    have = own.copy()
    for _ in range(800):
        if not (hidden & ~have).any():
            break
        for dy, dx in ((1, 0), (-1, 0), (0, 1), (0, -1)):
            src = (slice(max(0, dy), h + min(0, dy)), slice(max(0, dx), w + min(0, dx)))
            dst = (slice(max(0, -dy), h - max(0, dy)), slice(max(0, -dx), w - max(0, dx)))
            shifted = np.zeros_like(have)
            shifted[dst] = have[src]
            take = shifted & ~have
            if not take.any():
                continue
            moved = np.zeros_like(col)
            moved[dst] = col[src]
            col[take] = moved[take]
            have |= take
    return col


def dilate(mask, steps):
    out = mask.copy()
    for _ in range(steps):
        padded = out.copy()
        padded[1:, :] |= out[:-1, :]
        padded[:-1, :] |= out[1:, :]
        padded[:, 1:] |= out[:, :-1]
        padded[:, :-1] |= out[:, 1:]
        out = padded
    return out


def flood_region(barrier, seeds):
    """Every pixel reachable from a seed without crossing the barrier."""
    from collections import deque

    h, w = barrier.shape
    out = np.zeros((h, w), bool)
    for sx, sy in seeds:
        sx, sy = int(round(sx)), int(round(sy))
        # A seed that lands on an outline is nudged to the nearest free pixel:
        # the boxes were authored on a picture, not on the fitted canvas.
        if not (0 <= sx < w and 0 <= sy < h):
            continue
        if barrier[sy, sx]:
            best = None
            for r in range(1, 7):
                for dy in range(-r, r + 1):
                    for dx in range(-r, r + 1):
                        ny, nx = sy + dy, sx + dx
                        if 0 <= ny < h and 0 <= nx < w and not barrier[ny, nx]:
                            if best is None or dy * dy + dx * dx < best[0]:
                                best = (dy * dy + dx * dx, ny, nx)
                if best:
                    break
            if best is None:
                continue
            sy, sx = best[1], best[2]
        if out[sy, sx]:
            continue
        queue = deque([(sy, sx)])
        out[sy, sx] = True
        while queue:
            y, x = queue.popleft()
            for dy, dx in ((1, 0), (-1, 0), (0, 1), (0, -1)):
                ny, nx = y + dy, x + dx
                if 0 <= ny < h and 0 <= nx < w and not out[ny, nx] and not barrier[ny, nx]:
                    out[ny, nx] = True
                    queue.append((ny, nx))
    return out


def main():
    # The plan on disk carries the part UUIDs and the names.
    src = json.load(open(os.path.join(ROOT, "plan.json"), encoding="utf-8"))
    figure = cut_reference(sys.argv[1])
    canvas = Image.new("RGBA", CANVAS, (0, 0, 0, 0))
    small = figure.resize((int(round(figure.width * OLD_SCALE)),
                           int(round(figure.height * OLD_SCALE))), Image.LANCZOS)
    canvas.paste(small, (OLD_X, OLD_Y), small)
    # The renderer frames the whole model, so the side view has to stay inside
    # the front view's bounds or the front view shifts with it.
    ys, xs = np.where(np.asarray(canvas)[:, :, 3] > 8)
    fx0, fx1, fy0, fy1 = xs.min(), xs.max(), ys.min(), ys.max()
    bx0, by0, bx1, by1 = FRONT_BOX
    scale = min((bx1 - bx0) / (fx1 - fx0 + 1), (by1 - by0) / (fy1 - fy0 + 1))
    w = int(round((fx1 - fx0 + 1) * scale))
    h = int(round((fy1 - fy0 + 1) * scale))
    crop = canvas.crop((fx0, fy0, fx1 + 1, fy1 + 1)).resize((w, h), Image.LANCZOS)
    canvas = Image.new("RGBA", CANVAS, (0, 0, 0, 0))
    paste_x, paste_y = (bx0 + bx1 - w) // 2, (by0 + by1 - h) // 2
    canvas.paste(crop, (paste_x, paste_y), crop)
    # The regions and seeds were authored against the reference picture at its
    # own size, so they move with the fit.
    shift_x = paste_x - fx0 * scale
    shift_y = paste_y - fy0 * scale

    def remap(points):
        return [(x * scale + shift_x, y * scale + shift_y) for x, y in points]

    for name, (tx, ty) in list(ALTERNATE_TARGETS.items()):
        ALTERNATE_TARGETS[name] = (tx * scale + shift_x, ty * scale + shift_y)

    parts = []
    for pid, bx, seeds in PARTS:
        x0, y0 = bx[0] * scale + shift_x, bx[1] * scale + shift_y
        x1, y1 = bx[2] * scale + shift_x, bx[3] * scale + shift_y
        parts.append((pid, (int(x0), int(y0), int(x1), int(y1)), remap(seeds)))
    PARTS[:] = parts
    art = np.asarray(canvas).copy()
    alpha = art[:, :, 3] > 8
    rgb = art[:, :, :3].astype(np.int32)

    inside = np.zeros((len(PARTS),) + CANVAS[::-1], bool)
    for z, (pid, bx, _) in enumerate(PARTS):
        x0, y0, x1, y1 = bx
        inside[z, y0:y1, x0:x1] = True

    # Seed colours: a small window around every seed pixel.
    dist = np.full((len(PARTS),) + CANVAS[::-1], 1e9, dtype=np.float32)
    area = np.ones(len(PARTS), dtype=np.float32)
    for z, (pid, bx, seeds) in enumerate(PARTS):
        x0, y0, x1, y1 = bx
        area[z] = float((x1 - x0) * (y1 - y0))
        cols = []
        for sx, sy in seeds:
            sx, sy = int(round(sx)), int(round(sy))
            cols.append(rgb[max(0, sy - 3):sy + 4, max(0, sx - 3):sx + 4].reshape(-1, 3))
        cols = np.concatenate(cols)
        for c in cols[:: max(1, len(cols) // 12)]:
            d = np.sqrt(((rgb - c) ** 2).sum(axis=2)).astype(np.float32)
            dist[z] = np.minimum(dist[z], d)
        dist[z][~inside[z]] = 1e9

    # A pixel goes to the part whose seed colours are closest; when several
    # parts are about as close, the smaller box wins because it is the more
    # specific one. Colours nothing matches (outlines) follow the topmost part.
    TOL, OUTLINE = 35.0, 90.0
    best = dist.min(axis=0)
    close = (dist <= (best + TOL)[None, :, :]) & inside
    size = np.where(close, area[:, None, None], 1e12).astype(np.float32)
    pick = np.zeros(CANVAS[::-1], dtype=np.int32)
    best_size = np.full(CANVAS[::-1], 1e12, dtype=np.float32)
    for z in range(len(PARTS)):
        take = close[z] & (size[z] <= best_size + 1e-3)
        pick = np.where(take, z, pick)
        best_size = np.where(take, size[z], best_size)
    outline = (best > OUTLINE) & inside.any(axis=0)
    top = inside.shape[0] - 1 - np.argmax(inside[::-1], axis=0)
    pick = np.where(outline, top, pick)
    owner = np.where(alpha & inside.any(axis=0), pick, -1)

    # The legs own the leg alone: an outline-bounded flood fill from their
    # seeds replaces the colour guess inside their boxes, and whatever the
    # fill did not reach goes back to the part whose colours match it.
    leg_z, leg_all = {}, set()
    for group, (leg_id, shoe_id) in LEG_GROUPS.items():
        for pid in (leg_id, shoe_id):
            z = next(z for z, (p, _, _) in enumerate(PARTS) if p == pid)
            leg_all.add(z)
            if pid == leg_id:
                leg_z[group] = z
    luma = art[:, :, :3].astype(np.float32) @ np.array([0.299, 0.587, 0.114], np.float32)
    barrier = ~alpha | (luma < 135)
    for _ in range(2):
        padded = barrier.copy()
        padded[1:, :] |= barrier[:-1, :]
        padded[:-1, :] |= barrier[1:, :]
        padded[:, 1:] |= barrier[:, :-1]
        padded[:, :-1] |= barrier[:, 1:]
        barrier = padded
    was_leg = np.isin(owner, sorted(leg_all)) & alpha
    keep = np.zeros(CANVAS[::-1], bool)
    flood_debug = {}
    loose_barrier = ~alpha | (luma < 100)
    for group, seeds in LEG_SEEDS.items():
        if os.environ.get("SIDEGEN_DEBUG"):
            for sx, sy in remap(seeds):
                ix, iy = int(round(sx)), int(round(sy))
                print(f"  {group} seed ({ix},{iy}) barrier={bool(barrier[iy, ix])} "
                      f"rgb={tuple(int(v) for v in art[iy, ix, :3])}")
        strict = flood_region(barrier, remap(seeds)) & alpha
        # The barrier is the outline grown by two pixels, so a thin line inside
        # the limb leaves a strip no seed can reach. A second fill that only
        # stops at the outline itself takes that strip back, as long as it is
        # close to the limb.
        loose = flood_region(loose_barrier, remap(seeds)) & alpha
        filled = strict | (loose & dilate(strict, 6))
        filled = fill_holes(filled) & alpha
        for bx in LEG_DETAILS.get(group, []):
            x0, y0, x1, y1 = (int(round(v)) for v in
                              (bx[0] * scale + shift_x, bx[1] * scale + shift_y,
                               bx[2] * scale + shift_x, bx[3] * scale + shift_y))
            filled[y0:y1, x0:x1] |= alpha[y0:y1, x0:x1]
        # The flood stops short of the outlines, and an outline left behind
        # stays on screen as a ghost when the leg swings. Take the leg's own
        # outline with it, but not the hem above it: that belongs to the skirt.
        tops = np.where(filled.any(axis=0), filled.argmax(axis=0), CANVAS[1])
        edge = dilate(filled, 5) & alpha & ~filled & (luma < 170)
        edge &= np.arange(CANVAS[1])[:, None] > tops[None, :]
        filled = filled | edge
        if os.environ.get("SIDEGEN_DEBUG"):
            print(f"  {group} flood {int(filled.sum())} px")
        flood_debug[group] = filled
        if group == "far":
            filled &= ~keep
        owner[filled] = leg_z[group]
        keep |= filled
    lost = was_leg & ~keep
    if lost.any():
        rest = dist.copy()
        for z in leg_all:
            rest[z] = 1e9
        rest_best = rest.min(axis=0)
        rest_close = (rest <= (rest_best + TOL)[None, :, :]) & inside
        rest_size = np.where(rest_close, area[:, None, None], 1e12).astype(np.float32)
        repick = np.full(CANVAS[::-1], -1, dtype=np.int32)
        repick_size = np.full(CANVAS[::-1], 1e12, dtype=np.float32)
        for z in range(len(PARTS)):
            take = rest_close[z] & (rest_size[z] <= repick_size + 1e-3)
            repick = np.where(take, z, repick)
            repick_size = np.where(take, rest_size[z], repick_size)
        owner = np.where(lost, repick, owner)
    # A leg that owns pixels outside its box still needs the box to cover them,
    # or the parts behind it never get filled in where it sat.
    for z in leg_all:
        inside[z] |= owner == z

    # Pixels no box covers go to the nearest part.
    if (alpha & (owner < 0)).any():
        grown = inside.copy()
        for _ in range(400):
            missing = alpha & (owner < 0)
            if not missing.any():
                break
            for z in range(len(PARTS) - 1, -1, -1):
                if z in leg_all:
                    continue
                g = grown[z]
                padded = np.zeros_like(g)
                padded[1:, :] |= g[:-1, :]
                padded[:-1, :] |= g[1:, :]
                padded[:, 1:] |= g[:, :-1]
                padded[:, :-1] |= g[:, 1:]
                claim = padded & missing & (owner < 0)
                owner[claim] = z
                grown[z] = padded

    # A part that moves must not leave a hole where it sat, so every static
    # part underneath keeps its own colours behind it.
    behind = {}
    for z, (pid, _, _) in enumerate(PARTS):
        hidden = inside[z] & alpha & (owner > z)
        if z in leg_all:
            # A leg only needs art where the other leg covers it; the skirt
            # above it is drawn on top, and a filled-in block there would
            # show as a slab as soon as the leg swings.
            hidden &= np.isin(owner, sorted(leg_all))
        own = (owner == z) & alpha
        if not hidden.any() or not own.any():
            continue
        if z in leg_all:
            # A leg is a limb, not a backdrop: the colours behind it should be
            # the limb's own, so the nearest pixel it owns wins, and only a
            # margin around the limb is filled in at all. Filling the whole
            # area the other leg covers would give it a slab for a body.
            hidden &= dilate(own, LEG_MARGIN)
            # Outlines are the leg's own art but a poor colour to spread: the
            # fill would smear brown over the limb.
            source = own & (luma >= 150)
            behind[z] = (nearest_fill(art[:, :, :3], source, hidden), hidden)
            continue
        # Fill with the local average of the part's own colours: an inpaint
        # drags outlines into the gap, a nearest fill picks whatever edge is
        # closest, and both read as a smudge once the covering part moves.
        weight = own.astype(np.float32)
        rgb_f = art[:, :, :3].astype(np.float32)
        filled = np.zeros(CANVAS[::-1] + (3,), np.float32)
        covered = np.zeros(CANVAS[::-1], bool)
        for k in (61, 121, 241, 481):
            acc = cv2.blur(rgb_f * weight[:, :, None], (k, k))
            norm = cv2.blur(weight, (k, k))
            reach = hidden & (norm > 1e-3) & ~covered
            filled[reach] = (acc / np.maximum(norm, 1e-3)[:, :, None])[reach]
            covered |= reach
            if covered.all():
                break
        behind[z] = (np.clip(filled, 0, 255).astype(np.uint8), hidden & covered)

    name_by_id = {l["id"]: l["name"] for l in src["layers"]}
    part_by_layer = {}
    for l in src["layers"]:
        marks = {m["id"] for m in l.get("marks", [])}
        for mp in src["motion_parts"]:
            if marks & set(mp.get("mark_ids", [])):
                part_by_layer[l["id"]] = mp
                break

    layers, parts = [], []
    part_bounds, part_masks, part_ids = {}, {}, {}
    for z, (pid, bx, _) in enumerate(PARTS):
        mine = (owner == z) & alpha
        extra = None
        if z in behind:
            filled, extra = behind[z]
            mine = mine | extra
        thigh_fill = thigh_mask = None
        if z in leg_all:
            thigh_fill, thigh_mask = extend_up(art, mine, LEG_EXTEND)
            thigh_mask &= ~mine
            mine = mine | thigh_mask
        collar = None
        if pid in STATIC:
            grown = mine.copy()
            for _ in range(2):
                padded = grown.copy()
                padded[1:, :] |= grown[:-1, :]
                padded[:-1, :] |= grown[1:, :]
                padded[:, 1:] |= grown[:, :-1]
                padded[:, :-1] |= grown[:, 1:]
                grown = padded
            collar = grown & ~mine & alpha
        if not mine.any():
            print("empty:", pid, name_by_id.get(pid, ""))
            continue
        ys, xs = np.where(mine)
        x0, x1, y0, y1 = xs.min(), xs.max() + 1, ys.min(), ys.max() + 1
        crop = np.zeros((y1 - y0, x1 - x0, 4), dtype=np.uint8)
        own = (owner == z) & alpha
        if collar is not None:
            own = own | collar
        sub, subown = art[y0:y1, x0:x1], own[y0:y1, x0:x1]
        crop[subown] = sub[subown]
        if extra is not None:
            subfill, subextra = filled[y0:y1, x0:x1], extra[y0:y1, x0:x1]
            crop[subextra, :3] = subfill[subextra]
            crop[subextra, 3] = 255
        if thigh_mask is not None:
            subthigh = thigh_mask[y0:y1, x0:x1]
            crop[subthigh, :3] = thigh_fill[y0:y1, x0:x1][subthigh]
            crop[subthigh, 3] = 255
        buf = io.BytesIO()
        Image.fromarray(crop, "RGBA").save(buf, "PNG")
        mark_id = f"{pid}-01"
        part_bounds[pid] = (x0, y0, x1, y1)
        part_masks[pid] = mine
        if pid in MERGED_AWAY:
            continue
        mp = part_by_layer.get(pid)
        part_ids[pid] = mp["id"] if mp else str(uuid.uuid5(uuid.NAMESPACE_URL, "dezirobroso/side/" + pid))
        layers.append({
            "id": pid, "name": name_by_id.get(pid, pid),
            "marks": [{"id": mark_id, "stage": "base", "color": "#000000",
                       "image": {"data_base64": base64.b64encode(buf.getvalue()).decode(),
                                 "x": float(x0), "y": float(y0),
                                 "width": float(x1 - x0), "height": float(y1 - y0)}}],
        })
        mp = part_by_layer.get(pid)
        part_id = mp["id"] if mp else str(uuid.uuid5(uuid.NAMESPACE_URL, "dezirobroso/side/" + pid))
        parts.append({"id": part_id, "name": name_by_id.get(pid, pid),
                      "export_enabled": True, "mark_ids": [mark_id]})

    # Alternates the reference does not show are moved over from the front
    # plan, translated so they land on the new face.
    front = json.load(open(FRONT, encoding="utf-8"))
    front_layer = {l["name"]: l for l in front["layers"]}
    name_by_id = {l["id"]: l["name"] for l in src["layers"]}
    for pid in KEEP_VECTOR:
        name = name_by_id.get(pid, pid)
        target = ALTERNATE_TARGETS.get(name)
        layer = front_layer.get(name)
        if not layer or not target:
            print("alternate missing:", pid, name)
            continue
        nums = []
        for m in layer["marks"]:
            nums += [float(v) for v in re.findall(r"-?\d+(?:\.\d+)?", m.get("path", ""))]
        if not nums:
            continue
        xs, ys = nums[0::2], nums[1::2]
        cx, cy = (min(xs) + max(xs)) / 2, (min(ys) + max(ys)) / 2
        dx, dy = target[0] - cx, target[1] - cy
        marks = []
        for i, m in enumerate(layer["marks"]):
            path = m.get("path", "")
            if not path:
                continue
            toks = re.findall(r"[MLCQZ]|-?\d+(?:\.\d+)?", path)
            out_toks, k = [], 0
            while k < len(toks):
                t = toks[k]
                if t in "MLCQZ":
                    out_toks.append(t)
                    k += 1
                    continue
                out_toks.append(f"{float(toks[k]) + dx:.1f} {float(toks[k + 1]) + dy:.1f}")
                k += 2
            entry = {"id": f"{pid}-{i + 1:02d}", "stage": m.get("stage", "base"),
                     "path": " ".join(out_toks), "color": m.get("color", "#000000")}
            if m.get("stroke"):
                entry["stroke"] = m["stroke"]
            marks.append(entry)
        if not marks:
            continue
        layers.append({"id": pid, "name": name, "marks": marks})
        mp = part_by_layer.get(pid)
        part_id = mp["id"] if mp else str(uuid.uuid5(uuid.NAMESPACE_URL, "dezirobroso/side/" + pid))
        parts.append({"id": part_id, "name": name,
                      "export_enabled": True, "mark_ids": [m["id"] for m in marks]})

    # The front view cross-fades two hand drawings with Relax. The side view
    # has one hand, so both variants carry the same art and the swap is
    # invisible instead of making the hand disappear.
    for winner, twins in DUPLICATE.items():
        source = next((l for l in layers if l["id"] == winner), None)
        if not source:
            continue
        for twin in twins:
            mark = dict(source["marks"][0])
            mark["id"] = f"{twin}-01"
            layers.append({"id": twin, "name": name_by_id.get(twin, twin), "marks": [mark]})
            mp = part_by_layer.get(twin)
            part_id = mp["id"] if mp else str(uuid.uuid5(uuid.NAMESPACE_URL, "dezirobroso/side/" + twin))
            parts.append({"id": part_id, "name": name_by_id.get(twin, twin),
                          "export_enabled": True, "mark_ids": [mark["id"]]})

    # Each shoe joins its leg: they move together, and a seam between two
    # moving parts shows the art behind it as soon as they rotate.
    for group, (leg_layer, shoe_layer) in LEG_GROUPS.items():
        if leg_layer not in part_masks or shoe_layer not in part_masks:
            continue
        z_leg = next(i for i, (pid, _, _) in enumerate(PARTS) if pid == leg_layer)
        z_shoe = next(i for i, (pid, _, _) in enumerate(PARTS) if pid == shoe_layer)
        merged = part_masks[leg_layer] | part_masks[shoe_layer]
        part_masks[leg_layer] = merged
        owner[(owner == z_shoe) & merged] = z_leg
        part_masks.pop(shoe_layer, None)

    # The side legs get their own skeleton, with the joints where this art has
    # them, so the knee bends the leg instead of cutting across it.
    bones = [{"name": "side_root", "x": 0.0, "y": 0.0}]
    meshes, skin = {}, {}
    for group, (leg_layer, _shoe_layer) in LEG_GROUPS.items():
        if leg_layer not in part_bounds:
            continue
        part_id = part_ids[leg_layer]
        bx0, by0, bx1, by1 = part_bounds[leg_layer]
        height = by1 - by0
        hip, knee = remap([LEG_JOINTS[group]["hip"]])[0], remap([LEG_JOINTS[group]["knee"]])[0]
        thigh, shin = f"side_thigh_{group}", f"side_shin_{group}"
        bones.append({"name": thigh, "parent": "side_root", "x": hip[0], "y": hip[1]})
        bones.append({"name": shin, "parent": thigh, "x": knee[0] - hip[0], "y": knee[1] - hip[1]})
        meshes[part_id] = LEG_GRID
        verts = []
        band = max(6.0, height * KNEE_BAND)
        for row in range(LEG_GRID["rows"]):
            for col in range(LEG_GRID["columns"]):
                y = by0 + (by1 - by0) * row / (LEG_GRID["rows"] - 1)
                t = min(1.0, max(0.0, (y - (knee[1] - band)) / (2 * band)))
                w = t * t * (3 - 2 * t)
                verts.append({"weights": [{"bone": thigh, "weight": round(1 - w, 4)},
                                          {"bone": shin, "weight": round(w, 4)}]})
        skin[part_id] = {"vertices": verts}

    debug = os.environ.get("SIDEGEN_DEBUG")
    if debug:
        os.makedirs(debug, exist_ok=True)
        tint = np.zeros(CANVAS[::-1] + (3,), np.uint8)
        for group, (leg_layer, _) in LEG_GROUPS.items():
            m = part_masks.get(leg_layer)
            if m is None:
                continue
            tint[m] = (255, 60, 60) if group == "near" else (60, 120, 255)
        view = art[:, :, :3].astype(np.float32)
        view = np.where(tint.any(axis=2, keepdims=True), view * 0.55 + tint * 0.45, view * 0.35)
        Image.fromarray(view.astype(np.uint8), "RGB").crop((250, 740, 500, 1010)).resize(
            (1000, 1080), Image.NEAREST).save(os.path.join(debug, "legs-owner.png"))
        Image.fromarray(art[:, :, :3], "RGB").save(os.path.join(debug, "art.png"))
        raw = art[:, :, :3].astype(np.float32).copy()
        for group, m in flood_debug.items():
            raw[m] = raw[m] * 0.4 + np.array((255, 60, 60) if group == "near" else (60, 120, 255)) * 0.6
        Image.fromarray(raw.astype(np.uint8), "RGB").crop((250, 740, 500, 1010)).resize(
            (1000, 1080), Image.NEAREST).save(os.path.join(debug, "legs-flood.png"))
        for group, (leg_layer, _) in LEG_GROUPS.items():
            Image.fromarray(flood_debug[group].astype(np.uint8) * 255, "L").save(
                os.path.join(debug, f"flood-{group}.png"))
            dropped = flood_debug[group] & ~part_masks.get(leg_layer, flood_debug[group])
            print(f"  {group} flood pixels dropped later: {int(dropped.sum())}")
            view = art[:, :, :3].astype(np.uint8).copy()
            view[dropped] = (255, 0, 255)
            Image.fromarray(view, "RGB").crop((250, 740, 500, 1010)).resize(
                (1000, 1080), Image.NEAREST).save(os.path.join(debug, f"dropped-{group}.png"))

    plan = {
        "format": "dezirobroso-plan-p0b-v1",
        "canvas": list(CANVAS),
        "brief": {"title": "拾贝手记 · 右侧", "prompt": "拾贝手记的四分之三侧面视图。"},
        "shapes": {},
        "layers": layers,
        "motion_parts": parts,
        "inochi_rig": {
            "meshes": meshes,
            "skeleton": {"name": "side-legs", "bones": bones, "skin": skin},
            "parameters": [],
        },
    }
    out = os.path.join(ROOT, "plan.json")
    with open(out, "w", encoding="utf-8", newline="\n") as fh:
        json.dump(plan, fh, ensure_ascii=False, indent=1)
    print("layers", len(layers), "parts", len(parts),
          "unassigned", int((alpha & (owner < 0)).sum()),
          "plan", os.path.getsize(out) // 1024, "KiB")


if __name__ == "__main__":
    main()
