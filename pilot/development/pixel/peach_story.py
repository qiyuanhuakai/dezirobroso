"""Draw the peach fairy's three-shot pixel short and its layered scene timeline."""

import argparse
from hashlib import sha256
import json
import math
from pathlib import Path
import random
import struct
import zlib

from PIL import Image, ImageColor, ImageDraw, ImageFont


SIZE = (256, 144)
STEP = 80
SET_LAYERS = ["远景", "树木与地面", "水纹与花枝", "足底阴影"]
EFFECT_LAYERS = ["主花瓣", "漂落的花瓣", "近景", "片名"]
CHAPTERS = [("风起 · 桃林入口", 200), ("追花 · 渡过溪流", 250), ("归枝 · 林间空地", 300)]


def blank(size=SIZE):
    return Image.new("RGBA", size)


def ease(value):
    value = min(1, max(0, value))
    return value * value * (3 - 2 * value)


def lerp(first, second, weight):
    return first + (second - first) * weight


def chunks(buffer, offset):
    count = struct.unpack_from("<H", buffer, offset + 6)[0]
    pos = offset + 16
    for _ in range(count):
        size, kind = struct.unpack_from("<IH", buffer, pos)
        yield kind, buffer[pos + 6:pos + size]
        pos += size


def read_actor(path):
    """Read our RGBA animation poses as independent named cels."""
    data = path.read_bytes()
    marker, count, width, height, depth = struct.unpack_from("<HHHHH", data, 4)
    if marker != 0xA5E0 or depth != 32:
        raise ValueError("Expected a 32-bit Aseprite actor")
    frames, names = [], []
    offset = 128
    for _ in range(count):
        cels = {}
        for kind, block in chunks(data, offset):
            if kind == 0x2004:
                length = struct.unpack_from("<H", block, 16)[0]
                names.append(block[18:18+length].decode("utf8"))
            elif kind == 0x2005:
                layer, x, y, opacity, cel_type = struct.unpack_from("<HhhBH", block)
                if cel_type == 1:
                    original = struct.unpack_from("<H", block, 16)[0]
                    cel = frames[original][names[layer]][0]
                else:
                    w, h = struct.unpack_from("<HH", block, 16)
                    payload = zlib.decompress(block[20:]) if cel_type == 2 else block[20:]
                    cel = Image.frombytes("RGBA", (w, h), payload)
                if opacity != 255:
                    raise ValueError("Actor cels must be fully opaque or transparent")
                cels[names[layer]] = (cel, (x, y))
        frames.append(cels)
        offset += struct.unpack_from("<I", data, offset)[0]
    return (width, height), frames


def tree(image, x, foot, height, seed, palette):
    rng = random.Random(seed)
    d = ImageDraw.Draw(image)
    bark, ridge, dark, pink, sun = palette
    scale = height / 78

    def points(coords):
        return [(x + round(a * scale), foot + round(b * scale)) for a, b in coords]

    d.polygon(points([(-11,0),(-4,-8),(-3,-29),(-10,-45),(-28,-53),(-31,-61),
                      (-13,-56),(-4,-49),(1,-62),(-4,-75),(-1,-78),(6,-65),
                      (6,-50),(20,-58),(29,-69),(32,-67),(25,-53),(9,-43),
                      (4,-22),(5,-8),(13,0),(4,-2),(-3,1)]), fill=bark)
    d.line(points([(-4,-3),(0,-10),(0,-24),(1,-40),(7,-48),(22,-56)]), fill=ridge)
    d.line(points([(-2,-31),(-7,-44),(-20,-51)]), fill=ridge)
    d.line(points([(3,-54),(4,-63),(0,-72)]), fill=ridge)
    for a, b, radius in [(-26,-62,13),(-11,-67,15),(0,-78,14),(17,-61,16),(29,-70,13),(3,-56,11)]:
        cx, cy = points([(a, b)])[0]
        r = max(4, round(radius*scale))
        d.polygon([(cx-r,cy),(cx-r+2,cy-r//2),(cx-r//2,cy-r),(cx+2,cy-r-2),
                   (cx+r//2,cy-r),(cx+r,cy-r//3),(cx+r-1,cy+r//3),
                   (cx+r//2,cy+r//2),(cx-r//2,cy+r//2)], fill=dark)
        for i in range(max(15, r*5)):
            px, py = rng.randint(-r, r), rng.randint(-r, r//2)
            if px*px + (py+2)*(py+2) > (r-1)*(r-1):
                continue
            color = sun if py < -r//3 and i % 5 == 0 else pink
            s = rng.choice((1, 1, 2, 3))
            d.rectangle((cx+px,cy+py,cx+px+s,cy+py+(i%3==0)), fill=color)


def paint_sets():
    sets = []
    for shot, seed in enumerate((17, 93, 61)):
        rng = random.Random(seed)
        sky, ground, foreground = blank(), blank(), blank()
        ds, dg, df = map(ImageDraw.Draw, (sky, ground, foreground))
        skies = [("#d3c6e1","#fae0dc","#fff0d2"), ("#b9c5e2","#e5d4e0","#fff0d2"),
                 ("#b69fc8","#f8c7c8","#ffe2b9")]
        horizon = skies[shot]
        zenith, haze = map(ImageColor.getrgb, horizon[:2])
        for row in range(144):
            ratio = ease((row//3*3)/69)
            ds.line((0,row,255,row), fill=tuple(round(lerp(v,haze[i],ratio)) for i,v in enumerate(zenith)))
        sun_x, sun_y = [(191,24), (179,27), (98,46)][shot]
        ds.ellipse((sun_x-13,sun_y-13,sun_x+13,sun_y+13), fill=horizon[2])
        for x, y, w in [(9,22,50),(53,38,42),(126,25,39),(182,44,61),(4,53,33)]:
            ds.polygon([(x,y+3),(x+w//4,y+3),(x+w//3,y),(x+w//2,y),
                        (x+w*3//5,y+2),(x+w,y+2),(x+w,y+5),(x,y+5)], fill=horizon[2])
        ds.polygon([(0,84),(31,51),(51,41),(74,59),(91,66),(109,53),(132,45),
                    (161,71),(185,61),(211,49),(255,71),(255,144),(0,144)], fill="#ae9ab9")
        ds.polygon([(0,72),(35,64),(50,77),(68,65),(89,73),(128,59),(153,77),
                    (183,71),(195,78),(218,58),(255,76),(255,144),(0,144)], fill="#978da8")
        for x in range(-5, 280, [19,28,23][shot]):
            tree(sky, x+rng.randrange(9), rng.randrange(93,110), rng.randrange(32,53), rng.randrange(999),
                 ("#8d7b96","#a88ca4","#9d819e","#b791ad","#d5a4bf"))
        dg.polygon([(0,96),(39,102),(88,96),(143,102),(196,94),(255,97),(255,144),(0,144)],
                   fill=("#878575","#81847f","#8e7c75")[shot])
        dg.polygon([(0,114),(47,116),(95,109),(153,111),(206,104),(255,114),(255,139),
                    (203,125),(151,129),(96,127),(50,139),(0,140)], fill="#bb9f93")
        dg.line([(0,115),(47,117),(95,110),(153,112),(206,105),(255,115)], fill="#d4b5a3")
        for _ in range(580):
            x, y = rng.randrange(256), rng.randrange(100,144)
            rgb = ground.getpixel((x,y))
            if rgb[3] == 0:
                continue
            delta = rng.choice((-15,-9,8,13))
            c = tuple(max(0, min(255,k+delta)) for k in rgb[:3])
            dg.line((x,y,min(255,x+rng.randrange(1,5)),y), fill=c)
        if shot == 1:
            dg.polygon([(112,95),(139,91),(147,102),(151,114),(182,144),(104,144),
                        (116,129),(125,111),(128,103)], fill="#6d748a")
            dg.polygon([(115,95),(139,93),(145,105),(149,116),(177,144),(109,144),
                        (120,129),(128,112),(131,101)], fill="#90a8b0")
            dg.line([(118,98),(135,97),(140,108),(142,119),(155,137)], fill="#bad0c5")
            dg.polygon([(117,120),(121,117),(131,117),(134,120),(130,123),(118,123)], fill="#77768a")
            for x,y in ((105,110),(115,132),(150,115),(158,124),(170,138),(145,109)):
                dg.polygon([(x-4,y),(x-2,y-3),(x+2,y-4),(x+5,y-1),(x+5,y+1),(x,y+2)], fill="#807989")
                dg.line((x-2,y-2,x+2,y-3), fill="#c7b0b3")
        trees = [[(15,102,85),(226,100,66)], [(9,102,75),(242,101,78)],
                 [(20,100,73),(227,105,85)]][shot]
        for i, (x, y, h) in enumerate(trees):
            tree(ground, x, y, h, seed+i*11, ("#635665","#98757c","#9d708a","#cf90ad","#f1b6c6"))
        for x in range(0, 256):
            edge = 5 + int(4*math.sin(x/9)) + int(4*math.cos(x/15))
            y = 144 - max(1, edge)
            df.line((x,y,x,144), fill="#625969")
            if x % 3 == 0:
                df.line((x,y,x+2,y-2-rng.randrange(5)), fill="#746473")
            if x % 8 == 0:
                df.point((x+1,y-1), fill=rng.choice(("#e4a1b4","#a38d99","#f2c0ba")))
        for x,y in ((10,128),(25,136),(39,135),(78,139),(194,134),(210,136),(242,135)):
            df.line((x,y,x-2,y-5), fill="#716979")
            df.line((x+1,y,x+2,y-6), fill="#8f8790")
            flower(df,x-2,y-5)
            df.point((x+2,y-7), fill="#ffc8c7")
        sets.append((sky, ground, foreground))
    return sets


def flower(draw, x, y, light="#ffe8bc"):
    draw.point((x, y-1), fill="#ffe1df")
    draw.point((x-1, y), fill="#f4b0bf")
    draw.point((x+1, y), fill="#ffd3d6")
    draw.point((x, y+1), fill="#e99cbe")
    draw.point((x, y), fill=light)


def sapling(t):
    image = blank()
    d = ImageDraw.Draw(image)
    d.line([(161,118),(164,104),(164,91),(166,79),(165,70)], fill="#7e5863", width=2)
    d.line([(164,98),(155,89),(151,79),(148,77)], fill="#976b74")
    d.line([(164,93),(175,86),(181,77)], fill="#976b74")
    d.line([(164,107),(175,102),(179,95)], fill="#926f76")
    d.line([(163,110),(159,104),(155,102)], fill="#a57978")
    nodes = [(165,70),(166,79),(148,77),(151,79),(156,85),(175,85),
             (181,77),(179,95),(174,101),(155,102)]
    for i, (x,y) in enumerate(nodes):
        d.point((x,y), fill="#d793a7")
        if t >= 13.4 + i*.17:
            width = 5 + round(6*ease((t-13.4-i*.17)/2))
            height = max(3,width*2//3)
            d.polygon([(x-width,y),(x-width+2,y-height//2),(x-width//2,y-height),
                       (x+2,y-height-1),(x+width-2,y-height//2),(x+width,y+1),
                       (x+width//2,y+height//2),(x-width//2,y+height//2)], fill="#be7f9d")
            rng = random.Random(11 + i)
            for _ in range(70):
                dx, dy = rng.randrange(-11,12), rng.randrange(-7,4)
                color = rng.choice(("#f4b3c3","#dd98b5","#ffd6ce","#ffe2d4"))
                if dx*dx/width**2 + dy*dy/height**2 < 1:
                    d.point((x+dx,y+dy), fill=color)
            flower(d, x, y)
    return image


def wind(shot, tick):
    image = blank()
    d = ImageDraw.Draw(image)
    rng = random.Random(809 + shot)
    for i in range(20 if shot != 2 else 26):
        start_x, start_y = rng.randrange(256), rng.randrange(155)
        x = (start_x + tick*(1+i%3)//2) % 272 - 8
        y = (start_y + tick//(2+i%3) + round(5*math.sin(tick*.045+i))) % 152
        color = ("#f7c1c7","#e9a4bc","#ffd8c8","#c792aa")[i%4]
        d.line((x,y,x+1+(tick//4+i)%2,y), fill=color)
        if (tick//3+i)%4 == 0:
            d.point((x+1,y-1), fill="#ffe2d1")
    return image


def stage(shot, time, rest, walk, jump, cheer):
    if shot == 0:
        x = lerp(56, 106, ease((time-1)/4.5))
        x += 64 * ease((time-10)/6)
        moving = 1 < time < 5.5 or 10 < time < 16
        pose = walk[1+int(time*9)%max(1,len(walk)-1)] if moving else rest
        px = lerp(83, 238, ease((time-5)/11))
        py = 40 + 15*math.sin(time*.52) + 4*math.sin(time*2)
        return pose, x, 124, px, py
    if shot == 1:
        x = lerp(43, 105, ease(time/6.5))
        x += 57*ease((time-7.8)/1.65)
        x += 55*ease((time-12)/6)
        if 7.65 < time < 9.7:
            pose = jump[min(len(jump)-1, int((time-7.65)*len(jump)/2.05))]
        elif time < 6.5 or 12 < time < 18:
            pose = walk[1+int(time*9)%max(1,len(walk)-1)]
        else:
            pose = rest
        px = lerp(74, 241, ease(time/18))
        py = 49 + 9*math.sin(time*.65) + 3*math.sin(time*2.7)
        return pose, x, 124, px, py
    x = lerp(56, 128, ease(time/7.5))
    pose = walk[1+int(time*8)%max(1,len(walk)-1)] if time < 7.5 else rest
    if 11.4 < time < 14.4:
        pose = cheer[min(len(cheer)-1, int((time-11.4)*len(cheer)/3))]
    px = lerp(84, 165, ease((time-1)/12.6))
    py = lerp(55, 70, ease((time-7)/6.6)) + 6*math.sin(time*1.1)*(1-ease((time-10)/3))
    return pose, x, 124, px, py


def build(input_dir, output):
    output.mkdir(parents=True, exist_ok=True)
    (output / "cels").mkdir(exist_ok=True)
    actor = lambda folder: read_actor(next((input_dir/folder).glob("*.aseprite")))
    walk_size, walk = actor("peach-fairy-walk")
    jump_size, jump = actor("peach-fairy-jump")
    cheer_size, cheer = actor("live-cheer-v4")
    actor_names = list(dict.fromkeys(name for frames in (walk, jump, cheer) for frame in frames for name in frame if name != "花瓣"))
    layers = SET_LAYERS + actor_names + EFFECT_LAYERS
    anchors = {}
    for size, frames in ((walk_size, walk),(jump_size,jump),(cheer_size,cheer)):
        soles = max(y+cell.getbbox()[3] for name,(cell,(_,y)) in frames[0].items()
                    if ("鞋" in name or "腿" in name) and cell.getbbox())
        for frame in frames:
            anchors[id(frame)] = (size[0]//2, soles)

    def save(image, at=(0,0)):
        box = image.getbbox()
        if not box:
            return None
        cell = image.crop(box)
        dimensions = struct.pack("<HH", *cell.size)
        digest = sha256(dimensions + cell.tobytes()).hexdigest()[:24]
        path = f"cels/{digest}.png"
        if not (output / path).exists():
            cell.save(output/path)
        return {"png":path,"at":[at[0]+box[0],at[1]+box[1]]}

    title = blank()
    draw = ImageDraw.Draw(title)
    font = ImageFont.truetype("C:/Windows/Fonts/msyh.ttc", 17)
    draw.text((176,98), "拾春", font=font, fill="#fff1d8", stroke_width=1, stroke_fill="#775e78")
    draw.line((177,121,212,121), fill="#f1bec1")
    # Align any antialiased title edge to the one-bit cel coverage grid.
    title.putalpha(title.getchannel("A").point(lambda value: 255 if value >= 128 else 0))
    intro = save(title)
    sets = [[save(image) for image in images] for images in paint_sets()]
    poses, chapters = {}, []
    for shot, (name, count) in enumerate(CHAPTERS):
        chapter = {"name":name, "loop":False, "frames":[]}
        for tick in range(count):
            t = tick * STEP / 1000
            pose, x, y, px, py = stage(shot, t, walk[0], walk, jump, cheer)
            sky, ground, fg = sets[shot]
            refs = {"远景":sky,"树木与地面":ground,"近景":fg}
            extra = blank()
            d = ImageDraw.Draw(extra)
            if shot == 1:
                for i in range(7):
                    ry = 106+(tick+4*i)%35
                    rx = 129+round((ry-106)*.53) + (i%3)*3
                    d.line((rx,ry,rx+2+i%4,ry), fill=("#b8c9bb","#bed8d0","#8399a8")[i%3])
            if shot == 2:
                extra.alpha_composite(sapling(t))
            extra_ref = save(extra)
            if extra_ref:
                refs["水纹与花枝"] = extra_ref
            shadow = blank((30,5))
            ImageDraw.Draw(shadow).ellipse((0,0,29,4), fill="#8a717b")
            refs["足底阴影"] = save(shadow, (round(x)-15,y-3))
            anchor_x, anchor_y = anchors[id(pose)]
            for layer, (cell, (dx,dy)) in pose.items():
                if layer != "花瓣":
                    ref = save(cell,(round(x)-anchor_x+dx,y-anchor_y+dy))
                    if ref:
                        refs[layer] = ref
            effect = blank()
            d = ImageDraw.Draw(effect)
            if (shot != 0 or t > 4.4) and (shot != 2 or t < 16):
                fx, fy = round(px), round(py)
                flower(d, fx, fy)
                d.line((fx-2,fy,fx-1,fy-1), fill="#ffe0cb")
                d.point((fx+1,fy+1), fill="#e49abb")
                phase = tick % 9
                d.point((fx-2-phase%4, fy+1+phase%3), fill="#fff0cd")
                if phase < 6:
                    d.point((fx+3, fy-3), fill="#fff0cd")
                if shot == 2 and t >= 13.4:
                    for r in range(4):
                        angle = (tick/8 + r)*1.2
                        dist = (t-13)*5 + r
                        d.point((fx+round(math.cos(angle)*dist),fy+round(math.sin(angle)*dist)), fill="#fff0cd")
            sp = save(effect)
            if sp:
                refs["主花瓣"] = sp
            refs["漂落的花瓣"] = save(wind(shot, tick))
            if shot == 0 and tick < 48:
                refs["片名"] = intro
            frame_name = f"s{shot+1}-{tick:03d}"
            poses[frame_name] = refs
            chapter["frames"].append({"pose":frame_name, "duration_ms":STEP})
        chapters.append(chapter)
    path = output / "拾春.scene.json"
    path.write_text(json.dumps({"format":"dezirobroso-pixel-scene-v1", "size":SIZE, "layers":layers,
                               "poses":poses, "actions":chapters},ensure_ascii=False,separators=(",",":")),encoding="utf8")
    print(path, len(poses), len(list((output/"cels").glob("*.png"))))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("inputs", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    build(args.inputs, args.output)
