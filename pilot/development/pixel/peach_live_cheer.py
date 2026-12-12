"""Author a two-handed audience cheer on the peach fairy's original pixel grid."""
import argparse
import hashlib
import json
import math
from pathlib import Path

from PIL import Image, ImageDraw

from peach_chibi_animation import FORMAT, ORIGIN, SIZE, opened_layers, place
from peach_fairy_walk import flexible_cel, planted_leg, separated
from peach_sleeves import ANGLES, split_arm


LAYERS = ("发裙与身体", "眼睛", "口型", "左手", "右手", "左袖", "右袖", "花瓣")
STACK = ("双腿与鞋", *LAYERS[:1], "裙摆", *LAYERS[1:])
PINK = "#c0719c"

# Anticipation, left-leading lift, double wave, hop accent and a soft landing.
# Timing is in 20 ms ticks so the final recording can reproduce each hold exactly.
BEATS = [
    ("rest","rest",0,18), ("gather","down",1,5), ("chest","gather",2,7),
    ("low","chest",1,4), ("wide","low",0,4), ("lift","wide",-1,4),
    ("high","lift",-2,4), ("in","high",-2,8), ("high","in",-1,6),
    ("lift","high",0,5), ("high","lift",-1,5), ("in","high",-2,8),
    ("high","in",-1,5), ("lift","lift",0,4), ("wide","wide",1,4),
    ("low","low",2,4), ("chest","chest",3,7), ("wide","wide",-1,3),
    ("lift","lift",-4,3), ("high","high",-6,6), ("in","in",-5,4),
    ("high","high",-3,4), ("lift","lift",0,3), ("wide","wide",2,4),
    ("low","low",1,4), ("down","down",0,5), ("rest","rest",0,22),
]


def blank():
    return Image.new("RGBA", SIZE)


def motion_frames():
    for i, (left, right, y, ticks) in enumerate(BEATS):
        duration = ticks * 20
        a = (*ANGLES[left], *ANGLES[right])
        nl, nr, ny, _ = BEATS[min(i+1,len(BEATS)-1)]
        b = (*ANGLES[nl], *ANGLES[nr])
        # Subdivide fast turns on the joint arcs before rasterizing the cels.
        # Keep a readable hold at the start of each of the long key poses.
        count = max(1, math.ceil(max(abs(v-u) for u,v in zip(a,b))/25))
        transit = min(duration, count * 32)
        for j in range(count):
            t = j/count
            angles = tuple(u+(v-u)*t for u,v in zip(a,b))
            ms = (j+1)*transit//count - j*transit//count
            if j == 0:
                ms += duration-transit
            yield i, j, angles, round(y+(ny-y)*t), ms


def authored(source, blink, out):
    original, eyes = opened_layers(source)
    _, closed = opened_layers(blink)
    legs, shoes, body, sleeves, tails, _ = separated(source)
    rigs = [split_arm(original,body,cel,side) for side,cel in enumerate(sleeves)]
    def raised(cel, y):
        result = blank()
        result.alpha_composite(cel,(0,y))
        return result
    out.mkdir(parents=True, exist_ok=True)
    (out/"cels").mkdir(exist_ok=True)
    poses, steps = {}, []
    for i, sample, angles, y, duration in motion_frames():
        left,right = BEATS[i][:2]
        # The grounded poses bend gently below the hem. In the hop all layers lift.
        feet, hems = blank(), blank()
        # Keep each shoe's pixel design rigid through the jump and landing.
        airborne = 17 <= i <= 21
        flare = {17:-1,18:-1,19:1,20:2,21:3,22:3,23:2,24:1}.get(i,0)
        for side,(leg, shoe, tail) in enumerate(zip(legs,shoes,tails)):
            sign = -1 if side == 0 else 1
            if airborne or y == 0:
                for part in (leg,shoe):
                    feet.alpha_composite(place(part,(0,y)))
            else:
                for part in planted_leg(leg,shoe,0,0,y):
                    feet.alpha_composite(place(part,(0,0)))
            hems.alpha_composite(place(flexible_cel(tail,57,sign*flare),(0,y)))
        arms = [rigs[0].pose(angles[:2]), rigs[1].pose(angles[2:])]
        for side, (rig, arm) in enumerate(zip(rigs, arms)):
            try:
                rig.check_silhouette(angles[2*side:2*side+2], *arm)
            except ValueError as exc:
                raise ValueError(f"动作 {i+1} 过渡 {sample} {'左右'[side]}臂：{exc}") from exc
        mouth = blank()
        if 5 <= i <= 14 or 17 <= i <= 22:
            d = ImageDraw.Draw(mouth)
            d.rectangle((22+ORIGIN[0],29+ORIGIN[1],24+ORIGIN[0],30+ORIGIN[1]), "#a65986")
            d.line((23+ORIGIN[0],30+ORIGIN[1],24+ORIGIN[0],30+ORIGIN[1]), "#fbcdd4")
        petals = blank()
        if 17 <= i <= 25:
            t = (i-17)/9
            for k,(sx,sy,dx,dy) in enumerate(((10,41,-8,-17),(50,43,9,-15),(12,39,-3,-22),(48,39,6,-23))):
                px = round(sx+dx*t)
                py = round(sy+dy*math.sin(t*math.pi*.8)+3*t)
                d = ImageDraw.Draw(petals)
                d.point((px,py), PINK)
                if 0 < i-17 < 8:
                    d.line((px,py-1,px+(1 if k%2 else -1),py-1), "#fbcdd4")
        cels = [feet,place(body,(0,y)),hems,place(closed if i in (2,16,23) else eyes,(0,y)),raised(mouth,y),
                *[raised(a[0],y) for a in arms], *[raised(a[1],y) for a in arms], petals]
        composite = blank()
        for cel in cels:
            composite.alpha_composite(cel)
        for side,rig in enumerate(rigs):
            try:
                rig.check_shoulder_join(composite,y)
            except ValueError as exc:
                raise ValueError(f"动作 {i+1} 过渡 {sample} {'左右'[side]}肩：{exc}") from exc
        if i == sample == 0:
            neutral = original.copy()
            neutral.alpha_composite(eyes)
            assert composite.tobytes() == place(neutral,(0,0)).tobytes()
        for a in arms:
            # Keep both eye regions free throughout the staged sweep.
            assert not any(eyes.getpixel((x,yy))[3] and cel.getpixel((x+ORIGIN[0],yy+ORIGIN[1]))[3]
                           for cel in a for x in range(eyes.width) for yy in range(eyes.height))
        name = f"{i+1:02d}-{sample}-{left}-{right}"
        poses[name] = {}
        for layer,cel in zip(STACK,cels):
            filename = f"cels/{hashlib.sha256(cel.tobytes()).hexdigest()[:16]}.png"
            if not (out/filename).exists():
                cel.save(out/filename)
            poses[name][layer] = filename
        steps.append({"pose":name,"duration_ms":duration})
    timeline = {"format":FORMAT,"size":SIZE,"layers":STACK,"poses":poses,
                "contacts":[{"part":hand,"joint":sleeve,"min_visible":10}
                            for hand,sleeve in zip(LAYERS[3:5],LAYERS[5:7])],
                "actions":[{"name":"欢呼挥手","loop":True,"frames":steps}]}
    (out/"timeline.json").write_text(json.dumps(timeline,ensure_ascii=False,indent=2),encoding="utf-8")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("idle","blink","out"):
        parser.add_argument("--"+name, required=True, type=Path)
    args = parser.parse_args()
    authored(args.idle,args.blink,args.out)
