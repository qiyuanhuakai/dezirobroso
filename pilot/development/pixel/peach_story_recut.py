"""Draw and time the second cut of 拾春 using the existing layered actor cels."""
import argparse
from hashlib import sha256
import json
import math
from pathlib import Path
import random
import struct

from PIL import Image, ImageColor, ImageDraw, ImageFont

from peach_story import ease, flower, lerp, read_actor, tree
from peach_story_sound import soundtrack


SIZE = (320, 180)
STEP = 80
SHOTS = (
    ("携种 · 远处的桃林", 80), ("失手 · 风卷过溪岸", 60),
    ("打转 · 溪里的种子", 70), ("越溪 · 抢在水流之前", 90),
    ("寻路 · 林间石阶", 100), ("归土 · 枯枝下", 90),
    ("挡风 · 护住新芽", 110), ("回春 · 山谷花开", 150),
)
BEHIND = ["天光与山峦", "溪岸与桃林", "溪水与枝条", "脚下阴影"]
IN_FRONT = ["种荚与微光", "风与花瓣", "近处的草木", "片名"]


def blank(size=SIZE):
    return Image.new("RGBA", size)


def transit(t, start, end, a, b):
    p = min(1, max(0, (t-start)/(end-start)))
    # Hold steady speed through most of a crossing; ease the two ends.
    edge = .15
    if p < edge:
        weight = p*p/(2*edge*(1-edge))
    elif p > 1-edge:
        weight = 1-(1-p)**2/(2*edge*(1-edge))
    else:
        weight = (p-edge/2)/(1-edge)
    return lerp(a, b, weight)


def ground_set(shot, draw_creek=True):
    rng = random.Random(220 + shot)
    sky, world, front = blank(), blank(), blank()
    ds, dw, df = map(ImageDraw.Draw, (sky, world, front))
    palettes = [
        ("#b7b1cf","#f4d4cc","#ffe6c1","#a087a6","#786d92"),
        ("#a4a7c7","#ecd3cf","#fddcaf","#9b8aa9","#797894"),
        ("#bdb3cb","#e9c9c3","#ffe0b8","#9a8cab","#7e7a96"),
        ("#a2a4c3","#efcbd1","#ffdfb5","#9585a5","#756e8b"),
        ("#bbaac4","#f4c8bd","#ffe3b9","#9c7b9e","#7d6e89"),
        ("#a59fbd","#dfbac4","#f3caad","#947992","#756382"),
        ("#626a89","#ad929f","#dfb3a7","#76667f","#53556c"),
        ("#bba7c6","#ffd8c6","#fff1bb","#a680a4","#7c6f8b"),
    ]
    top, low, sun, ridge, foot = palettes[shot]
    rgb_top, rgb_low = map(ImageColor.getrgb, (top, low))
    horizon = [92,91,75,92,86,90,90,96][shot]
    for y in range(180):
        p = ease((y//3*3)/horizon)
        ds.line((0,y,319,y), fill=tuple(round(lerp(c,rgb_low[i],p)) for i,c in enumerate(rgb_top)))
    sx, sy = [(244,29),(214,28),(191,30),(266,34),(89,48),(54,50),(54,50),(89,39)][shot]
    r = 13 if shot != 7 else 19
    ds.ellipse((sx-r,sy-r,sx+r,sy+r), fill=sun)
    for i in range(9):
        x = rng.randrange(-20, 310)
        y = rng.randrange(15,70)
        w = rng.randrange(14,64)
        ds.polygon([(x,y),(x+w//4,y),(x+w//3,y-2),(x+w//2,y-2),
                    (x+w*2//3,y),(x+w,y),(x+w,y+2),(x,y+2)], fill=low)
    for layer, color in enumerate((ridge, foot)):
        points = [(x, round(horizon-28+layer*13 + 10*math.sin(x*.045+shot+layer) +
                            6*math.sin(x*.084+layer))) for x in range(-8,331,7)]
        ds.polygon(points+[(330,180),(-8,180)], fill=color)
    if shot == 2:
        # A low view of the current. The circling seed and the stone are the focus.
        dw.polygon([(0,66),(66,73),(126,86),(212,83),(319,64),(319,180),(0,180)], fill="#7d959f")
        dw.polygon([(0,104),(72,97),(168,116),(228,96),(319,94),(319,180),(0,180)], fill="#9cb2ad")
        dw.polygon([(0,162),(45,152),(116,165),(181,150),(260,153),(319,141),(319,180),(0,180)], fill="#7c969e")
        dw.polygon([(178,121),(187,112),(201,113),(212,120),(210,127),(196,132),(179,128)], fill="#6e657e")
        dw.line((182,119,189,115,199,116,207,120), fill="#baadb7", width=2)
        dw.line((0,105,25,101,38,102,49,102,69,98,82,100,100,107),fill="#b7c9bd")
        dw.line((210,106,230,100,259,100,275,97,309,96),fill="#bacdc1")
        dw.line((2,159,45,153,65,156,92,161,119,164,142,162),fill="#a9c1b8")
        dw.line((260,150,280,152,300,145,319,143),fill="#b7c7b8")
        for x,y in ((0,141),(18,151),(29,125),(291,158),(299,140),(318,133)):
            for i in range(5):
                dy = rng.randrange(8,24)
                df.line((x+i,y+dy,x+rng.randrange(-8,9),y-3), fill=rng.choice(("#5e6378","#747583","#6b817c")))
        return sky, world, front

    for x in range(-16,350,24 if shot in (0,7) else 33):
        tree(sky,x+rng.randrange(13),horizon+rng.randrange(13,24),rng.randrange(39,67),rng.randrange(999),
             ("#827487","#a18599","#9f7e9c","#bd91ad","#d4a0be"))
    dw.polygon([(0,horizon+21),(75,horizon+24),(142,horizon+11),(219,horizon+20),(320,horizon+14),
                (320,180),(0,180)], fill="#777b76")
    heights = [(0,142),(70,143),(137,144),(205,142),(263,139),(319,138)]
    if shot in (4,5,6):
        heights = [(0,153),(69,149),(127,146),(191,142),(245,141),(319,132)]
    dw.polygon([(x,y-8) for x,y in heights]+[(x,y+12) for x,y in reversed(heights)], fill="#c3a69b")
    dw.line([(x,y-8) for x,y in heights], fill="#d9b9a6")
    for _ in range(770):
        x,y = rng.randrange(320),rng.randrange(horizon+16,180)
        px = world.getpixel((x,y))
        if not px[3]:
            continue
        shift = rng.choice((-19,-11,9,15))
        color = tuple(max(0,min(255,c+shift)) for c in px[:3])
        w = rng.randrange(1,5)
        dw.line((x,y,min(319,x+w),y),fill=color)
    if draw_creek and shot in (1,3):
        dw.polygon([(142,103),(159,104),(180,131),(201,156),(246,179),(136,179),(152,150),(154,127)],
                   fill="#647b8d")
        dw.polygon([(146,105),(158,107),(176,134),(195,155),(233,179),(141,179),(155,148),(157,126)],
                   fill="#8fa8af")
        dw.line((151,109,163,123,170,144,185,156,219,177), fill="#bdd0c2")
        for x,y,w in ((151,144,10),(172,144,10),(193,151,10),(214,161,8)):
            dw.polygon([(x-w,y),(x-w+2,y-3),(x+3,y-4),(x+w,y-1),(x+w-2,y+2),(x-4,y+3)], fill="#746b7c")
            dw.line((x-w+3,y-2,x+3,y-3), fill="#c1a8a8")
    if shot == 4:
        for x,y in ((109,146),(132,144),(155,141),(178,138),(201,136),(226,134)):
            dw.polygon([(x-13,y+1),(x-6,y-3),(x+9,y-4),(x+15,y),(x+9,y+3),(x-10,y+4)],
                       fill="#a39697")
            dw.line((x-12,y+2,x+9,y+2,x+14,y),fill="#796e80")
            dw.line((x-9,y-1,x+8,y-3),fill="#d1b6a8")
            dw.line((x-10,y+4,x+4,y+3),fill="#918680")
        for x,y in ((36,125),(77,127),(100,122),(211,118),(236,117),(250,111)):
            dw.polygon([(x-11,y),(x-7,y-6),(x+7,y-7),(x+12,y-2),(x+11,y+2),(x+1,y+5)],fill="#817586")
            dw.line((x-8,y-1,x-5,y-5,x+5,y-6),fill="#b1a497")
            dw.line((x+3,y-4,x+8,y-4),fill="#8d9181")
    near = [
        [(16,136,111),(296,132,93)],[(6,138,98),(294,124,76)],[],
        [(31,133,77),(285,132,85)],[(4,135,118),(261,125,91)],
        [(5,130,109),(291,130,94)],[(6,130,110),(291,130,94)],
        [(19,139,106),(290,131,102),(244,125,72)],
    ]
    for i,(x,y,h) in enumerate(near[shot]):
        tree(world,x,y,h,40+shot+i,("#625064","#9c7581","#a2708d","#cd91af","#f0b0c4"))
    for x in range(320):
        h = 4 + int(4*math.sin(x/10)) + int(4*math.cos(x/18))
        if x < 50 or x > 265:
            h += 4
        y = 180-max(2,h)
        df.line((x,y,x,179), fill="#565268")
        if x % 3 == 0:
            df.line((x,y,x+1,y-2-rng.randrange(7)), fill=rng.choice(("#66677b","#7b7381","#687775")))
        if x % 11 == 0:
            flower(df,x+1,y-1)
    return sky, world, front


def branch(image, shot, t):
    d = ImageDraw.Draw(image)
    x, y = (191,145) if shot in (5,6) else (179,142)
    height = 63 if shot in (5,6) else 58
    s = height/63
    coords = [(0,0),(2,-14),(3,-30),(7,-48),(5,-63)]
    d.line([(x+i,y+round(j*s)) for i,j in coords], fill="#82616d", width=3)
    twigs = [(-18,-39),(-14,-49),(-7,-42),(22,-51),(24,-36),(17,-13),(5,-63),(9,-54),(-5,-27)]
    for i,(dx,dy) in enumerate(twigs):
        k = max(7, round(y+dy*s))
        yy = min(y-5,k+16)
        d.line((x+3,yy,x+dx//2,k+8,x+dx,k), fill="#ad7d84")
        reveal = (-5 if shot == 7 else t-6.05) - i*.13
        if shot == 7:
            reveal = t+0.7-i*.24
        if shot >= 6 and reveal > 0:
            radius = 2+round(10*ease(reveal/1.6))
            d.ellipse((x+dx-radius,k-radius//2,x+dx+radius,k+radius//2), fill="#d990ad")
            rng = random.Random(330+i)
            for _ in range(32):
                a,b = rng.randrange(-radius,radius+1),rng.randrange(-radius//2,radius//2+1)
                if a*a+4*b*b <= radius*radius:
                    d.point((x+dx+a,k+b), fill=rng.choice(("#ffe0cf","#fac0c5","#ffd3d0","#bc7e9e")))
            flower(d,x+dx,k)
    d.line((x-5,y+2,x+6,y),fill="#776975")


def water(shot, ticks, t):
    image = blank()
    d = ImageDraw.Draw(image)
    rng = random.Random(1811)
    if shot in (1,2,3):
        for i in range(45 if shot == 2 else 18):
            a, b = rng.randrange(13,308), rng.randrange(37,179)
            y = (b+ticks//(4+i%4)) % 75+103
            x = (a+ticks//(3+i%3)) % 320 if shot == 2 else 154+int(max(0,y-124)*.8)+a%19
            glint = ("#afc8bc","#c6d5c4","#859fab")[i%3]
            d.line((x,y,x+rng.randrange(2,8),y), fill=glint)
        if shot == 3:
            for cue,xy in ((2.24,(149,145)),(3.84,(192,147))):
                dt = t-cue
                if 0 <= dt < .65:
                    x,y = xy
                    step = round(dt*17)
                    d.arc((x-4-step,y-2-step//3,x+4+step,y+2+step//3),0,160,fill="#e0ebd0")
                    for i in range(6):
                        d.point((x+round((i-3)*dt*11), y+round(-15*dt+30*dt*dt)-(i%3)),fill="#d9e9da")
    if shot >= 5:
        branch(image,shot,t)
    return image


def air(shot, ticks, t):
    image = blank()
    d = ImageDraw.Draw(image)
    rng = random.Random(50+shot)
    gust = gust_level(shot,t)
    for i in range(25 if shot < 6 else 43):
        x = (rng.randrange(330)+ticks*(1+i%2)//2 + round(i%7*gust*1.7))%336-8
        y = 7+(rng.randrange(78)+ticks//(3+i%4)+round(6*math.sin(t*.9+i)))%78
        c = ("#f3a7be","#fac6c5","#f2d3be","#dc99b1")[i%4]
        d.line((x,y,x+1+(ticks//3+i)%3,y-(i%2)), fill=c)
        if i%3 == 0:
            d.point((x+1,y+1),fill=c)
    if gust > .35:
        for i in range(10):
            x = (ticks*12+i*67)%350-25
            y = (i*41+ticks//2)%67+14
            color = ("#e8d5d4","#dac8d2","#f0ddd4")[i%3]
            d.line((x,y,x+4+round(gust*10),y-1),fill=color)
    return image


def gust_level(shot, t):
    peaks = {0:[5.42],1:[1.38,3.35],3:[2.42],5:[6.43],6:[1.03,2.58,4.3],7:[1.1]}
    return max((math.exp(-((t-p)/.49)**2) for p in peaks.get(shot,[])),default=0)


def amber(image, x, y, t, bright=True):
    if x is None:
        return
    x,y = round(x),round(y)
    d = ImageDraw.Draw(image)
    d.polygon([(x-4,y-1),(x-1,y-3),(x+4,y-2),(x+2,y+2),(x-1,y+3),(x-3,y+1)], fill="#9d5b5d")
    d.polygon([(x-3,y-1),(x-1,y-2),(x+3,y-2),(x+1,y+1),(x-1,y+2)], fill="#efac65")
    d.line((x-2,y,x+1,y-1),fill="#ffe1a0")
    if bright:
        z = int(t*14)%5
        d.point((x-5-z,y+1+z%3),fill="#ffe7ac")
        d.point((x+2+z,y-3-z%2),fill="#ffdcaf")


def take(shot, t):
    """Actor (clip, phase, x, feet, scale) and the recurring seed position."""
    if shot == 0:
        x = transit(t,.25,4.35,48,192)
        move = .25 <= t < 4.35
        px = x+12 if t < 5.04 else transit(t,5.04,6.4,204,306)
        py = 126 if t < 5.04 else 125-23*math.sin((t-5.04)*1.2)
        return ("walk" if move else "reach" if t>4.8 else "rest",t-.25,x,145,.57),(px,py)
    if shot == 1:
        x = transit(t,1.15,3.72,65,140)
        px = transit(t,0,4.1,85,194)
        py = 84+51*ease((t-1.4)/2.55)+7*math.sin(t*5)*(1-ease((t-2.7)/1.2))
        mode = "reach" if t<1.15 else "walk" if t<3.72 else "brace"
        return (mode,t-1.15,x,144,.83),(px,py)
    if shot == 2:
        f = 18+9*ease(t/3)
        return None,(166+f*math.sin(t*2)+2*t,118+11*math.cos(t*2))
    if shot == 3:
        x = transit(t,.15,1.95,64,137) + transit(t,2.72,3.70,0,58) + transit(t,4.32,6.85,0,93)
        if 2.51 <= t < 3.91:
            pose = ("jump",(t-2.51)/1.4)
        elif 1.95 <= t < 2.51:
            pose = ("brace",0)
        elif 3.91 <= t < 4.32:
            pose = ("reach",0)
        else:
            pose = ("walk",t-.15 if t<2 else t-4.32)
        if t < 3.87:
            seed = (193+round(8*math.sin(t*3)),136+round(3*math.sin(t*5)))
        else:
            seed = (x+16,129)
        return (*pose,x,146,.67),seed
    if shot == 4:
        x=transit(t,.3,5.65,30,250)
        y=151-round((x-30)/23)
        mode = "walk" if .3<t<5.65 else "look"
        return (mode,t-.3,x,y,.53),(x+12,y-15)
    if shot == 5:
        x=transit(t,.1,3.24,67,158)
        mode="walk" if t<3.24 else "reach" if t<4.52 else "brace"
        seed=(transit(t,3.2,5.35,x+16,189),transit(t,4.1,5.5,126,143))
        return (mode,t-.1,x,146,.78),seed
    if shot == 6:
        x=171+transit(t,5.88,7.45,0,-41)
        mode="brace" if t<3.75 else "reach" if t<6.0 else "walk" if t<7.55 else "rest"
        px=188+12*math.sin(t*6)*gust_level(shot,t)
        py=143-13*gust_level(shot,t)
        seed=(px,py) if t<6.15 else (None,None)
        return (mode,t-5.88,x,145,.85),seed
    x=transit(t,4.1,9.7,156,304)
    mode="look" if t<1.28 else "reach" if t<3.4 else "walk" if 4.1<t<9.7 else "rest"
    if t>=9.7:
        return None,(None,None)
    return (mode,t-4.1,x,141,.47),(None,None)


class Project:
    def __init__(self, output):
        self.root=output
        (output/"cels").mkdir(parents=True,exist_ok=True)

    def cel(self,image, at=(0,0)):
        box=image.getbbox()
        if not box:
            return None
        cell=image.crop(box)
        digest=sha256(struct.pack("<HH",*cell.size)+cell.tobytes()).hexdigest()[:24]
        path=f"cels/{digest}.png"
        target=self.root/path
        if not target.exists():
            cell.save(target)
        return {"png":path,"at":[round(at[0])+box[0],round(at[1])+box[1]]}


def actor_cels(sprite, x, y, scale, anchor, native, project):
    image_refs = {}
    target = tuple(round(axis*scale) for axis in native)
    # All layers sample the same scaled grid so sleeves, hands and line art
    # meet at the same pixels even when the character is small in a wide shot.
    position = (round(x)-round(anchor[0]*target[0]/native[0]),
                round(y)-round(anchor[1]*target[1]/native[1]))
    for layer,(cell,(dx,dy)) in sprite.items():
        if layer=="花瓣" or not cell.getbbox():
            continue
        aligned = blank(native)
        aligned.alpha_composite(cell,(dx,dy))
        ref = project.cel(aligned.resize(target,Image.Resampling.NEAREST),position)
        if ref:
            image_refs[layer] = ref
    return image_refs


def build(inputs, output):
    project=Project(output)
    clips={}
    anchors={}
    dimensions={}
    for name,folder in (("walk","peach-fairy-walk"),("jump","peach-fairy-jump"),("cheer","live-cheer-v4")):
        size,poses=read_actor(next((inputs/folder).glob("*.aseprite")))
        clips[name]=poses
        dimensions[name]=size
        soles=max(y+cell.getbbox()[3] for layer,(cell,(_,y)) in poses[0].items()
                  if ("鞋" in layer or "腿" in layer) and cell.getbbox())
        anchors[name]=(size[0]//2,soles)
    parts=list(dict.fromkeys(name for poses in clips.values() for frame in poses
                            for name in frame if name!="花瓣"))
    title=blank()
    d=ImageDraw.Draw(title)
    font=ImageFont.truetype("C:/Windows/Fonts/msyh.ttc",21)
    d.text((236,102),"拾春",font=font,fill="#fff0d6",stroke_width=1,stroke_fill="#765b78")
    d.line((238,132,282,132),fill="#e6afb6")
    title.putalpha(title.getchannel("A").point(lambda value:255 if value>=128 else 0))
    title_ref=project.cel(title)
    manifest={"format":"dezirobroso-pixel-scene-v1","size":SIZE,"layers":BEHIND+parts+IN_FRONT,
              "poses":{},"actions":[],"soundtrack":"拾春-声音.wav"}
    footfalls=[]
    time_ms=0
    for shot,(name,count) in enumerate(SHOTS):
        sky,world,front=(project.cel(im) for im in ground_set(shot))
        action={"name":name,"loop":False,"frames":[]}
        last_step=None
        for i in range(count):
            t=i*STEP/1000
            actor,seed=take(shot,t)
            refs={BEHIND[0]:sky,BEHIND[1]:world,IN_FRONT[2]:front}
            if actor:
                mode,phase,x,y,scale=actor
                if mode=="walk":
                    k=max(0,int(phase*13))%8
                    pose=clips["walk"][1+k]
                    clip="walk"
                    if k in (0,4) and last_step!=k:
                        footfalls.append((time_ms/1000,2*x/320-1,shot))
                    last_step=k
                else:
                    last_step=None
                    clip,index={
                        "jump":("jump",min(len(clips["jump"])-1,int(max(0,phase)*len(clips["jump"])))),
                        "brace":("jump",2 if gust_level(shot,t)>.36 else 1),
                        "reach":("cheer",11+round(13*ease((t%1.2)/.75))),
                        "look":("cheer",5 if (i%41) in (16,17) else 1),
                        "rest":("walk",0),
                    }[mode]
                    pose=clips[clip][min(index,len(clips[clip])-1)]
                shadow=blank((max(8,round(30*scale)),5))
                ImageDraw.Draw(shadow).ellipse((0,1,shadow.width-1,4),fill="#927980")
                refs[BEHIND[3]]=project.cel(shadow,(x-shadow.width//2,y-2))
                refs.update(actor_cels(pose,x,y,scale,anchors[clip],dimensions[clip],project))
            effect=blank()
            amber(effect,*seed,t)
            if shot==6 and 5.8<t<7.2:
                cx,cy=191,137
                for j in range(14):
                    phase=(j/3+t*.9)
                    r=10+(t-5.8)*16+j%4
                    ImageDraw.Draw(effect).point((cx+round(math.cos(phase)*r),cy-round(1.1*r)+round(5*math.sin(phase))),fill="#ffe2ab")
            refs[IN_FRONT[0]]=project.cel(effect)
            refs[BEHIND[2]]=project.cel(water(shot,i,t))
            refs[IN_FRONT[1]]=project.cel(air(shot,i,t))
            if shot==0 and 8<=i<43:
                refs[IN_FRONT[3]]=title_ref
            key=f"shot-{shot+1:02}-{i:03}"
            manifest["poses"][key]={layer:ref for layer,ref in refs.items() if ref}
            action["frames"].append({"pose":key,"duration_ms":STEP})
            time_ms+=STEP
        manifest["actions"].append(action)
    soundtrack(output/manifest["soundtrack"],[n*STEP/1000 for _,n in SHOTS],footfalls)
    path=output/"拾春-修订版.scene.json"
    path.write_text(json.dumps(manifest,ensure_ascii=False,separators=(",",":")),encoding="utf8")
    print(f"{path} · {len(manifest['poses'])} frames · {time_ms/1000:.1f} s · {len(footfalls)} footfalls")


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("inputs", type=Path)
    parser.add_argument("output", type=Path)
    options=parser.parse_args()
    build(options.inputs,options.output)
