"""A continuity pass for 拾春, with a shared seed trajectory and native pixel cels."""

import argparse
import json
import math
from pathlib import Path
import random

import numpy as np
from PIL import Image, ImageDraw

from peach_story import ease, flower, lerp, read_actor
from peach_story_creek import inside_water, ripple, shoreline_plate, surface
from peach_story_recut import Project, SHOTS, ground_set, transit
from peach_story_sound import soundtrack


SCENE = (640, 360)
GRID = (320, 180)
STEP = 80
RELEASE_MS = 5760
SPLASH_MS = 8560
CATCH_MS = 20640
PLANT_MS = 3680
PLANT_POSE = 10
PLANT_SCALE = 1.65
PLANT_REACH_START = 3.2
PLANTING_SHOT_MS = 32000
SPROUT_SHOT_MS = 39200
CLOSING_SHOT_MS = 48000
CAMERAS = ((0, 0, 1), (121, 0, 1), (254, 94, 3), (137, 0, 1))
PLANT_SITE = (192, 127)
SITE_VIEWS = {4: ((274, 127), .73), 5: (PLANT_SITE, 1), 6: (PLANT_SITE, 1),
              7: (PLANT_SITE, 1)}
BEHIND = ["天光与山峦", "溪岸与桃林", "水面与新芽", "落脚阴影"]
FRONT = ["种子", "近处草木"]


def blank(size=GRID):
    return Image.new("RGBA", size)


def enlarge(image, size=SCENE):
    return image.resize(size, Image.Resampling.NEAREST)


def sunlit_set(shot):
    # Preserve the hue separation between backlit pink crowns, blue water
    # and green banks. Keep the front grass darker to retain a foreground.
    source=ground_set(shot,draw_creek=False)
    targets=[]
    for plane,image in enumerate(source):
        rgba=np.array(image)
        rgb=rgba[:,:,:3].astype(np.int16)
        if plane==2:
            lift=(12,13,14)
        elif shot==6:
            lift=(18,21,22)
        else:
            lift=(23,30,32)
        graded=rgb+np.rint((1-rgb/255)*np.array(lift)).astype(np.int16)
        if plane==1:
            r,g,b=rgb.transpose(2,0,1)
            field=(g-r==4)&(b-r==-1)
            graded[field]=rgb[field]+(34,49,29)
            water=(g-r>12)&(b>=r)&(shot in (1,2,3))
            graded[water]=rgb[water]+(12,25,27)
            walk=(r-g==26)&(g-b==11)
            graded[walk]=rgb[walk]+(24,25,13)
        gray=(rgba[:,:,3]!=0)
        rgba[:,:,:3][gray]=np.clip(graded[gray],0,255)
        targets.append(Image.fromarray(rgba))
    return targets


def camera_position(shot, world):
    left, top, zoom = CAMERAS[shot]
    return ((world[0] - left)*zoom, (world[1] - top)*zoom)


def ground_position(shot, screen):
    left, top, zoom = CAMERAS[shot]
    return (screen[0]/zoom + left, screen[1]/zoom + top)


def hermite(a, b, va, vb, u, span):
    return (2*u**3-3*u**2+1)*a + (u**3-2*u**2+u)*va*span + +        (-2*u**3+3*u**2)*b + (u**3-u**2)*vb*span


class Actor:
    def __init__(self, root, project):
        self.project = project
        self.clips = {}
        self.anchors = {}
        self.sizes = {}
        self.cache = {}
        self.parts = []
        for name, folder in (("walk", "peach-fairy-walk"), ("jump", "peach-fairy-jump"),
                             ("cheer", "live-cheer-v4")):
            size, frames = read_actor(next((root/folder).glob("*.aseprite")))
            soles = max(y + image.getbbox()[3] for layer, (image, (_, y)) in frames[0].items()
                        if ("鞋" in layer or "腿" in layer) and image.getbbox())
            self.clips[name] = frames
            self.sizes[name] = size
            self.anchors[name] = (size[0]//2, soles)
            self.parts.extend(layer for layer in frames[0] if layer not in self.parts and layer != "花瓣")

    def prepare(self, clip, index, scale):
        key = clip, index, scale
        if key in self.cache:
            return self.cache[key]
        source = self.clips[clip][index]
        pixels = blank(self.sizes[clip])
        for layer in self.parts:
            if layer in source:
                cel, at = source[layer]
                pixels.alpha_composite(cel, at)
        hand_layer = "右手" if "右手" in source else "右袖与手"
        hand, (hx, hy) = source[hand_layer]
        pts = []
        for y in range(hand.height):
            for x in range(hand.width):
                rgb = hand.getpixel((x,y))
                px, py = hx+x, hy+y
                if (rgb[3] and rgb[0] >= 245 and 211 <= rgb[1] <= 240 and
                        197 <= rgb[2] <= 228 and pixels.getpixel((px,py)) == rgb):
                    pts.append((px,py))
        palm = None
        if pts:
            cx = sum(x for x,_ in pts)/len(pts)
            cy = sum(y for _,y in pts)/len(pts)
            palm = min(pts,key=lambda p:(p[0]-cx)**2+(p[1]-cy)**2)
        images = {}
        native = self.sizes[clip]
        target = tuple(round(d*scale) for d in native)
        whole_grid = scale != int(scale)
        for layer in self.parts:
            if layer not in source:
                continue
            cel,(x,y) = source[layer]
            if cel.getbbox():
                if whole_grid:
                    aligned = blank(native)
                    aligned.alpha_composite(cel,(x,y))
                    images[layer] = (enlarge(aligned,target),(0,0))
                else:
                    factor=int(scale)
                    if factor != 1:
                        cel = enlarge(cel, (cel.width*factor, cel.height*factor))
                    images[layer] = (cel, (factor*x,factor*y))
        self.cache[key] = palm, images
        return palm, images

    def placement(self, shot, frame):
        t = frame*STEP/1000
        walk = None
        if shot == 0:
            x = transit(t,.24,4.38,48,185)
            y, scale = 145,1
            walk = t-.24 if .24 <= t < 4.38 else None
            clip,index = ("walk",0)
        elif shot == 1:
            x = transit(t,.18,3.50,64,132)
            y, scale = 145,2
            walk = t-.18 if .18 <= t < 3.50 else None
            clip,index = ("cheer",8 if t < .7 or t > 3.5 else 0)
        elif shot == 3:
            x = transit(t,.12,1.86,75,139) + transit(t,2.38,3.63,0,42)
            x += transit(t,4.44,6.98,0,111)
            y = transit(t,3.16,3.83,146,152)
            y = transit(t,4.46,5.33,y,145)
            scale = 1
            clip,index = ("cheer",3)
            if .12 < t < 1.86:
                walk = t-.12
            elif 2.35 <= t < 3.6:
                clip,index = "jump", min(12,round((t-2.35)*12/1.25))
            elif 4.44 < t < 6.98:
                walk = t-4.44
            elif t >= 6.98:
                clip,index = "walk",0
            elif t < 2.35:
                clip,index = "jump",2 if t>1.85 else 0
        elif shot == 4:
            x = transit(t,.08,5.49,39,255)
            y, scale = 151-round((x-39)/23),1
            walk = t-.08 if .08 <= t < 5.49 else None
            clip,index = ("cheer",5 if frame in (81,82) else 0)
        elif shot == 5:
            landing_x,landing_y = self.planting_stance()
            x = transit(t,.12,1.46,84,133) + transit(t,1.46,PLANT_REACH_START,0,landing_x-135)
            x += transit(t,PLANT_REACH_START,3.6,0,2)
            x += transit(t,4.38,5.63,0,-14)
            y = transit(t,1.46,PLANT_REACH_START,161,landing_y)
            scale = transit(t,1.46,PLANT_REACH_START,2,PLANT_SCALE)
            if .12<=t<PLANT_REACH_START:
                walk=t-.12
            elif 4.38<=t<5.63:
                walk=t-4.38
            clip,index = ("cheer",PLANT_POSE if t<3.84 else 5 if t<4.28 else 0)
            if PLANT_REACH_START <= t < 3.52:
                index = 7 + min(2,int((t-PLANT_REACH_START)/.09))
        elif shot in (6,7):
            closing = t if shot == 6 else t + (CLOSING_SHOT_MS-SPROUT_SHOT_MS)/1000
            if closing >= 19.75:
                return None
            landing_x,landing_y = self.planting_stance()
            x = transit(closing,12.1,19.72,landing_x-14,340)
            y = transit(closing,12.2,14.2,landing_y,152)
            y = transit(closing,14.4,19.5,y,137)
            scale = transit(closing,14.4,19.65,PLANT_SCALE,1)
            clip,index = "cheer",0
            walk = closing-12.1 if closing >= 12.1 else None
        else:
            return None
        if walk is not None:
            clip,index = "walk", 1+int(walk*13)%8
        return clip,index,round(x*2),round(y*2),scale

    def planting_stance(self):
        # Stage the actor against the already visible ground pocket. The
        # model's own palm determines the stance needed for actual contact.
        palm,_ = self.prepare("cheer",PLANT_POSE,PLANT_SCALE)
        ax,ay = self.project_point("cheer",self.anchors["cheer"],PLANT_SCALE)
        px,py = self.project_point("cheer",palm,PLANT_SCALE)
        return (PLANT_SITE[0]-(px-ax+1)/2, PLANT_SITE[1]-(py-ay)/2)

    def project_point(self, clip, point, scale):
        native=self.sizes[clip]
        target=tuple(round(d*scale) for d in native)
        return tuple(round(p*d/n) for p,d,n in zip(point,target,native))

    def draw(self, placement):
        clip,index,x,y,scale = placement
        palm,images = self.prepare(clip,index,scale)
        ax,ay = self.project_point(clip,self.anchors[clip],scale)
        origin=(x-ax,y-ay)
        refs = {layer:self.project.cel(image,(origin[0]+offset[0],origin[1]+offset[1]))
                for layer,(image,offset) in images.items()}
        if palm is None:
            return refs,None
        px,py = self.project_point(clip,palm,scale)
        palm = (origin[0]+px+1,origin[1]+py)
        return refs, (palm[0]/2,palm[1]/2)


def seed_pos(ms, release_world, catch_world):
    land=(291.5,134.0)
    if ms < SPLASH_MS:
        span=(SPLASH_MS-RELEASE_MS)/1000
        u=(ms-RELEASE_MS)/(SPLASH_MS-RELEASE_MS)
        return (hermite(release_world[0],land[0],17,3.1,u,span),
                hermite(release_world[1],land[1],-9,.84,u,span))
    u=(ms-SPLASH_MS)/(CATCH_MS-SPLASH_MS)
    return (lerp(land[0],catch_world[0],u)+.32*math.sin(u*math.tau*2),
            lerp(land[1],catch_world[1],u)+.26*math.sin(u*math.tau*3))


def seed_image(view="hand"):
    size={"detail":(13,9),"hand":(7,5),"far":(5,4)}[view]
    im=blank(size)
    d=ImageDraw.Draw(im)
    if view=="detail":
        d.polygon([(0,5),(3,1),(9,0),(12,2),(11,5),(6,8),(2,8)],fill="#8a544b")
        d.polygon([(2,5),(4,2),(9,1),(11,2),(9,5),(5,7),(3,7)],fill="#eda961")
        d.line((3,4,5,2,9,2),fill="#fff0af")
        d.point((7,4),fill="#fdd18a")
    elif view=="hand":
        d.polygon([(0,2),(2,0),(6,0),(6,2),(4,4),(1,4)],fill="#89504c")
        d.polygon([(1,2),(2,1),(5,1),(4,3),(2,3)],fill="#efb168")
        d.line((2,1,3,1),fill="#fff1b4")
    else:
        d.polygon([(0,2),(1,0),(4,0),(4,2),(2,3),(0,3)],fill="#89504c")
        d.line((1,2,3,1),fill="#efb168")
        d.point((2,1),fill="#fff1b4")
    return im


def planting_site(position, scale):
    """An eroded soil pocket where an exposed root reaches the grassy verge."""
    image=blank()
    d=ImageDraw.Draw(image)
    x,y=position
    def points(coords):
        return [(round(x+dx*scale),round(y+dy*scale)) for dx,dy in coords]
    d.polygon(points([(-40,-7),(-32,-11),(-18,-8),(-7,-9),(4,-12),(21,-10),(37,-16),
                      (51,-14),(57,-8),(43,-4),(33,1),(21,3),(14,8),(0,8),
                      (-11,6),(-25,8),(-38,4)]),fill="#9cae8b")
    d.polygon(points([(-26,3),(-20,0),(-7,-4),(2,-5),(8,-4),(18,-7),(28,-5),(32,-2),
                      (26,2),(15,3),(9,6),(0,6),(-7,4),(-17,6)]),fill="#b99a80")
    d.polygon(points([(-13,1),(-8,-2),(-4,-3),(3,-3),(7,-2),(10,1),(7,3),
                      (1,4),(-4,3),(-9,4)]),fill="#8d6e60")
    d.line(points([(-7,3),(-2,4),(5,4),(9,2)]),fill="#d0aa8a")
    d.polygon(points([(51,-16),(40,-15),(31,-10),(26,-9),(19,-5),(11,-4),(9,-2),
                      (18,-3),(29,-5),(36,-10),(47,-11),(54,-13)]),fill="#9b7580",outline="#846774")
    d.line(points([(47,-15),(37,-12),(27,-8),(19,-6),(13,-5)]),fill="#c5a391")
    d.line(points([(36,-11),(33,-16),(30,-17),(28,-20)]),fill="#906e76")
    d.polygon(points([(41,-12),(45,-16),(48,-17),(48,-22),(51,-18),(53,-23),
                      (54,-17),(58,-19),(59,-15),(61,-14),(57,-11),(51,-10)]),fill="#9cae8b")
    d.line(points([(49,-13),(48,-18),(51,-15),(53,-20),(54,-14),(57,-17)]),fill="#7e997a")
    for dx,dy in ((-29,0),(-22,-5),(-13,5),(15,5),(26,-3),(34,-7),(46,-9)):
        d.line(points([(dx-2,dy),(dx-1,dy-4),(dx,dy-1),(dx+2,dy-5),(dx+1,dy)]),
               fill="#7e997a")
    for dx,dy in ((-17,1),(-12,2),(12,2),(22,-1),(-9,-2),(14,-3)):
        d.point(points([(dx,dy)])[0],fill="#dbc1a0")
    return image


def disturbed_soil(elapsed):
    image=blank()
    if not 0 <= elapsed <= .64:
        return image
    x,y=PLANT_SITE
    d=ImageDraw.Draw(image)
    for i,(dx,dy) in enumerate(((-2,1),(4,0),(7,1),(5,3))):
        start=i*.065
        q=ease((elapsed-start)/.25)
        if elapsed >= start:
            move=round((i-1.5)*2*q)
            lift=round(4*q*(1-q))
            d.point((x+dx+move,y+dy-lift),fill=("#b18d76","#d4b193")[i%2])
    return image


def plant_growth(shot, t, position):
    image=blank()
    d=ImageDraw.Draw(image)
    x,y=map(round,position)
    phase=t-5.8 if shot==6 else t+3 if shot==7 else -1
    if phase <= 0:
        return image

    def stem_x(height):
        return x+round(5*(height/53)**1.45)

    # Draw more of the same stem and branches as they grow. Existing pixels
    # stay rooted instead of shifting every time the next tier opens.
    extent=round(53*ease(phase/2.6))
    d.line([(stem_x(h),y-h) for h in range(extent+1)],fill="#7d9b6e",width=2)
    branches=((-10,10,.69),(13,15,.82),(-17,27,1.14),(18,31,1.26),(-7,42,1.64),(5,53,2.13))
    for i,(dx,h,start) in enumerate(branches):
        reach=ease((phase-start)/.54)
        if not reach:
            continue
        root_x,root_y=stem_x(h-5),y-h+5
        tx,ty=x+dx,y-h
        d.line((root_x,root_y,round(lerp(root_x,tx,reach)),round(lerp(root_y,ty,reach))),
               fill="#789a6f")
        leaf=ease((phase-start-.52)/.64)
        r=round(9*leaf)
        if r:
            d.polygon([(tx-r,ty+1),(tx-r//2,ty-round(3*leaf)),(tx+1,ty-round(2*leaf)),
                       (tx+r,ty+1),(tx+1,ty+round(4*leaf))],fill="#a5bd81",outline="#90a677")
        for k,(ox,oy) in enumerate(((-4,1),(0,-4),(4,-1),(3,3))):
            bud=ease((phase-start-.83-k*.17)/.73)
            if not bud:
                continue
            ax,ay=tx+ox,ty+oy
            petal=("#ed9cba","#ffc4c9","#f6aec6","#ffd5d1")[k]
            edge=[(-3,-1),(-2,-3),(0,-2),(2,-3),(3,-1),(2,2),(0,3),(-2,2)]
            radius=round(3*bud)
            if radius>=2:
                d.polygon([(ax+round(u*bud),ay+round(v*bud)) for u,v in edge],
                          fill=petal,outline="#ca8caa")
            if radius==3:
                flower(d,ax,ay)
            elif radius<2:
                d.point((ax,ay),fill=petal)
    return image


def moving_petals(shot, tick):
    # Each sparse cluster stays in a small cel. Moving it only changes placement.
    images=[]
    for cluster in range(3):
        rng=random.Random(40*shot+3*cluster)
        im=blank((38,26))
        d=ImageDraw.Draw(im)
        for j in range(8):
            x,y=rng.randrange(3,33),rng.randrange(3,22)
            c=("#ffe8d2","#f8b3c5","#ffcbd0","#e6a1b8")[j%4]
            d.line((x,y,x+1+j%2,y-j%2),fill=c)
        x=(cluster*111+tick//(2+cluster)+17*shot)%358-38
        y=15+cluster*26+round(5*math.sin(tick*.036+cluster))
        images.append((im,(x*2,y*2)))
    return images


def check_seed_route(entries, catch):
    moving=[item for item in entries if item["world"] is not None]
    for before,after in zip(moving,moving[1:]):
        if after["world"][0]<before["world"][0] or math.dist(before["world"],after["world"])>4.5:
            raise ValueError(f"Discontinuous seed at {after['ms']} ms")
    for item in entries:
        if item["stage"] in ("in-hand","planting-hand") and (item["palm"] is None or item["seed"]!=item["palm"]):
            raise ValueError(f"Seed lost hand contact at {item['ms']} ms")
        if item["stage"]=="water":
            if not inside_water(*item["world"]):
                raise ValueError(f"Seed crossed the bank or a rock at {item['ms']} ms")
    if math.dist(moving[-1]["world"],catch)>.5:
        raise ValueError("Seed jumped into the hand at the catch")
    landed=[item for item in entries if item["stage"] in ("soil","root")]
    if not landed or landed[0]["palm"]!=PLANT_SITE or any(item["seed"]!=PLANT_SITE for item in landed):
        raise ValueError("The seed must stay at the same root pocket after hand contact")


def build(inputs, output):
    project=Project(output)
    actor=Actor(inputs,project)
    petals=["风里的花瓣一","风里的花瓣二","风里的花瓣三"]
    layers=BEHIND+["种子水纹"]+actor.parts+FRONT+petals
    names=[name for name,_ in SHOTS]
    names[5]="落土 · 把种子放进泥里"
    for i in (0,3,4):
        assert actor.placement(i,33)[-1] == 1
    film={"format":"dezirobroso-pixel-scene-v1", "size":SCENE, "layers":layers,
          "poses":{}, "actions":[], "soundtrack":"拾春-声音.wav"}
    _,release=actor.draw(actor.placement(0,RELEASE_MS//STEP))
    _,catch=actor.draw(actor.placement(3,(CATCH_MS-16800)//STEP))
    release=ground_position(0,release)
    catch=ground_position(3,catch)
    small_seed,large_seed,far_seed=seed_image(),seed_image("detail"),seed_image("far")
    footfalls=[]
    audit=[]
    ms=0
    for shot,(_,frames) in enumerate(SHOTS):
        if shot==2:
            plate=shoreline_plate(CAMERAS[shot],close=True)
            sky,land,front=project.cel(plate),None,None
        else:
            sky_image,land_image,front_image=map(enlarge,sunlit_set(5 if shot>=6 else shot))
            if shot in (1,3):
                land_image.alpha_composite(shoreline_plate(CAMERAS[shot]))
            if shot in SITE_VIEWS:
                land_image.alpha_composite(enlarge(planting_site(*SITE_VIEWS[shot])))
            sky,land,front=map(project.cel,(sky_image,land_image,front_image))
        creek=shot in (1,2,3)
        flow=[project.cel(surface(CAMERAS[shot],i)) for i in range(0,frames,2)] if creek else None
        action={"name":names[shot],"loop":False,"frames":[]}
        last_step=None
        for i in range(frames):
            refs={BEHIND[0]:sky,BEHIND[1]:land,"近处草木":front}
            if flow:
                refs[BEHIND[2]]=flow[i//2]
            t=i*STEP/1000
            palm=None
            placement=actor.placement(shot,i)
            if placement:
                clip,index,x,y,scale=placement
                shadow=blank((round(36*scale),round(6*scale)))
                ImageDraw.Draw(shadow).ellipse((0,0,shadow.width-1,shadow.height-1),fill="#ad9386")
                refs[BEHIND[3]]=project.cel(shadow,(x-shadow.width//2,y-2))
                cels,palm=actor.draw(placement)
                refs.update(cels)
                if clip=="walk" and index in (1,5) and last_step!=index:
                    footfalls.append((ms/1000,2*x/SCENE[0]-1,shot))
                last_step = index if clip=="walk" else None
            seed=None
            world=None
            state="offscreen"
            if ms < RELEASE_MS or CATCH_MS <= ms < 32000:
                if palm is None:
                    raise ValueError(f"Seed does not have a visible palm at {ms} ms: {placement}")
                seed=palm
                state="in-hand"
            elif RELEASE_MS <= ms < CATCH_MS:
                world=seed_pos(ms,release,catch)
                seed=camera_position(shot,world)
                state="air" if ms < SPLASH_MS else "water"
            elif shot==5:
                seed=palm if i*STEP<PLANT_MS else PLANT_SITE
                state="planting-hand" if i*STEP<PLANT_MS else "soil"
            elif shot==6 and t<6:
                seed=PLANT_SITE
                state="root"
            if seed is not None:
                mark=large_seed if shot==2 else far_seed if shot==1 else small_seed
                x,y = round(seed[0]*2),round(seed[1]*2)
                refs["种子"]=project.cel(mark,(x-mark.width//2,y-mark.height//2))
                if state=="water":
                    refs["种子水纹"]=project.cel(ripple(CAMERAS[shot],world,(ms-SPLASH_MS)/1000,shot==2))
            if shot>=6:
                refs[BEHIND[2]]=project.cel(enlarge(plant_growth(shot,t,SITE_VIEWS[shot][0])))
            elif shot==5:
                refs[BEHIND[2]]=project.cel(enlarge(disturbed_soil(t-PLANT_MS/1000)))
            air_shot,air_frame=(5,(ms-PLANTING_SHOT_MS)//STEP) if shot>=5 else (shot,i)
            for layer,(particle,at) in zip(petals,moving_petals(air_shot,air_frame)):
                refs[layer]=project.cel(enlarge(particle,(particle.width*2,particle.height*2)),at)
            key=f"shot-{shot+1:02}-{i:03}"
            film["poses"][key]={layer:ref for layer,ref in refs.items()
                                if ref and ref["at"][0]<SCENE[0] and ref["at"][1]<SCENE[1]}
            stance=(placement[2]/2,placement[3]/2,placement[4]) if placement else None
            audit.append({"ms":ms,"shot":shot+1,"stage":state,"seed":seed,
                          "world":world,"palm":palm,"stance":stance})
            action["frames"].append({"pose":key,"duration_ms":STEP})
            ms+=STEP
        film["actions"].append(action)
    check_seed_route(audit,catch)
    soundtrack(output/film["soundtrack"],[n*STEP/1000 for _,n in SHOTS],footfalls,
               seed_splash=(SPLASH_MS-6400)/1000, wind_release=(RELEASE_MS/1000), soil_set=PLANT_MS/1000)
    (output/"拾春-定稿.scene.json").write_text(json.dumps(film,ensure_ascii=False,separators=(",",":")),encoding="utf8")
    (output/"motion-audit.json").write_text(json.dumps(audit,ensure_ascii=False,separators=(",",":")),encoding="utf8")
    print(f"{len(audit)} frames, {len(layers)} layers, {len(footfalls)} footfalls; release {release}, catch {catch}")


if __name__=="__main__":
    parser=argparse.ArgumentParser()
    parser.add_argument("inputs",type=Path)
    parser.add_argument("output",type=Path)
    args=parser.parse_args()
    build(args.inputs,args.output)
