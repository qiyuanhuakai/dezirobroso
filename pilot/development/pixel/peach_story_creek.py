"""Shared banks, riverbed, stepping stones and current for the creek cuts."""

import math
import random

import numpy as np
from PIL import Image, ImageColor, ImageDraw


SIZE = (640, 360)
STONES = (
    (274.5, 117.5, 5.5, 2.6),
    (280.5, 146.7, 10.3, 3.4),
    (299.0, 150.0, 7.7, 3.2),
    (318.4, 151.0, 10.4, 4.0),
    (340.7, 150.5, 9.2, 3.6),
    (347.2, 174.4, 6.4, 3.4),
)


def center(y):
    return 235+(y-92)*1.53+7.0*np.sin((y-88)/13.0)


def width(y):
    return 11.5+np.maximum(0,y-94)*.29+1.6*np.sin(y*.27)


def inside_water(x, y):
    if y<92 or abs(x-center(y))>width(y)-1:
        return False
    return not any(((x-sx)/rx)**2+((y-sy)/ry)**2<=1.05 for sx,sy,rx,ry in STONES)


def projector(camera):
    left,top,zoom=camera
    return lambda x,y:(round((x-left)*2*zoom),round((y-top)*2*zoom))


def rgba(color):
    return np.array(ImageColor.getrgb(color)+(255,),dtype=np.uint8)


def stroke(d, points, to_screen, color, thickness=1):
    d.line([to_screen(x,y) for x,y in points],fill=color,width=thickness)


def slab(d, to_screen, shape, detail, tint, index):
    x,y,rx,ry=shape
    profiles=(
        ((-1,.14),(-.81,-.56),(-.34,-.86),(.20,-.96),(.70,-.67),(1,-.12),
         (.83,.46),(.45,.85),(-.37,.92),(-.85,.58)),
        ((-1,.19),(-.90,-.27),(-.48,-.89),(.11,-1),(.47,-.81),(.89,-.55),
         (1,.14),(.60,.68),(-.17,.88),(-.83,.63)),
        ((-1,-.07),(-.75,-.72),(-.43,-.92),(.32,-.78),(.78,-.61),(1,.03),
         (.72,.75),(.17,1),(-.35,.85),(-.77,.53)),
    )
    edge=profiles[index%3]
    shadow=[to_screen(x+u*rx*1.09+1,y+v*ry+1.35) for u,v in edge]
    d.polygon(shadow,fill="#58878c")
    for dy,color in ((.8,"#547c83"),(0,"#7c7080")):
        d.polygon([to_screen(x+u*rx,y+v*ry+dy) for u,v in edge],fill=color)
    d.polygon([to_screen(x+u*rx*.94,y+(v*.74-.27)*ry) for u,v in edge],fill=tint)
    d.polygon([to_screen(x+u*rx,y+v*ry) for u,v in ((-.72,-.22),(-.25,-.67),(.33,-.66),
               (.51,-.23),(.21,-.05),(-.12,.18),(-.49,.05))],fill="#d1c2bb" if index%3!=2 else "#bcb3b4")
    d.polygon([to_screen(x+u*rx,y+v*ry) for u,v in ((-.55,.19),(-.18,-.08),(.04,.21),
               (.53,.13),(.73,.35),(.28,.55),(-.34,.52))],fill="#a99aa0")
    stroke(d,[(x-rx*.77,y-ry*.30),(x-rx*.45,y-ry*.66),(x+rx*.24,y-ry*.72),
              (x+rx*.62,y-ry*.50)],to_screen,"#ded4bf",detail)
    stroke(d,[(x-rx*.7,y+ry*.40),(x-rx*.34,y+ry*.50),(x+rx*.1,y+ry*.37)],to_screen,"#a995a1",detail)
    stroke(d,[(x+rx*.28,y-ry*.02),(x+rx*.49,y+ry*.01),(x+rx*.72,y-ry*.11)],
           to_screen,"#c2babc",detail)
    stroke(d,[(x-rx*.22,y+ry*.72),(x+rx*.21,y+ry*.82),(x+rx*.57,y+ry*.54)],
           to_screen,"#655e72",detail)
    if index%2==0:
        stroke(d,[(x-rx*.52,y+ry*.27),(x-rx*.33,y+ry*.26),(x-rx*.22,y+ry*.15)],to_screen,"#88997e",detail)
    stroke(d,[(x-rx*.88,y+ry*.62),(x-rx*.78,y+ry*.86),(x-rx*.44,y+ry*1.09)],
           to_screen,"#aacfc5",detail)
    stroke(d,[(x+rx*.10,y+ry*1.27),(x+rx*.63,y+ry*1.07),(x+rx*.94,y+ry*.63)],
           to_screen,"#c0dbca",detail)


def shoreline_plate(camera, close=False):
    """Paint the same stretch of river from each camera."""
    left,top,zoom=camera
    yy,xx=np.indices((SIZE[1],SIZE[0]),dtype=float)
    x=xx/(2*zoom)+left
    y=yy/(2*zoom)+top
    normal=(x-center(y))/width(y)
    latitude=np.abs(normal)
    rng=(np.floor(x*11).astype(int)*73241+np.floor(y*9).astype(int)*17299)
    grain=np.mod(rng ^ (rng>>5),97)
    plate=np.zeros((SIZE[1],SIZE[0],4),dtype=np.uint8)
    if close:
        plate[:]=rgba("#a6b98d")
        soil=(latitude<1.5+.13*np.sin(y*.45)+.10*np.sin(y*.71))
        plate[soil]=rgba("#b4b892")
        lawn=np.zeros_like(y)
        patches=random.Random(209)
        for _ in range(26):
            cx,cy=patches.uniform(245,367),patches.uniform(93,160)
            rx,ry=patches.uniform(1.5,10),patches.uniform(1,5)
            tilted=x-cx+(y-cy)*patches.uniform(-1.4,.8)
            distance=(tilted/rx)**2+((y-cy)/ry)**2
            lawn+=np.maximum(0,1-distance)*patches.choice((-1,-.55,.73,1))
        plate[~soil&(lawn>.30)]=rgba("#afc094")
        plate[~soil&(lawn<-.32)]=rgba("#9fb58a")
        plate[(latitude>=1.32)&(grain==7)&(lawn>.44)]=rgba("#c9c69b")
    margins=(y>92)&(latitude<1.27)
    plate[margins]=rgba("#a2a37f")
    plate[margins&(latitude<1.12)]=rgba("#bea98b")
    plate[margins&(latitude<1.045)]=rgba("#7f9486")
    plate[margins&(latitude>=1)&(grain<13)]=rgba("#d8c5a2")
    water=(y>92)&(latitude<1.0)
    plate[water]=rgba("#8cb8b9")
    ribbons=np.sin(y*.35+normal*6+np.sin(y*.2))+np.sin(y*.73+normal*9)*.44
    plate[water&(ribbons> .57)]=rgba("#92bec0")
    plate[water&(ribbons<-.48)]=rgba("#79acb4")
    plate[water&(ribbons<-.85)&(latitude<.64)]=rgba("#6a99ae")
    plate[water&(latitude>.69)]=rgba("#a8c4b4")
    plate[water&(latitude>.88)&(grain<46)]=rgba("#b9d2bc")
    plate[water&(latitude<.84)&(grain<2)]=rgba("#a1bec0")
    plate[water&(latitude>.4)&(grain==4)]=rgba("#c3cab6")
    image=Image.fromarray(plate)
    d=ImageDraw.Draw(image)
    project=projector(camera)
    sharp=max(1,zoom//2)
    rnd=random.Random(72)
    # Light runs along the bank in broken strokes, with gravel tucked into the clay.
    for i in range(80):
        sy=rnd.uniform(94,186)
        ratio=rnd.choice((-1,1))*rnd.uniform(.98,1.22)
        sx=float(center(sy)+ratio*width(sy))
        dw=rnd.uniform(.18,1.45)
        dh=rnd.uniform(.2,.6)
        d.polygon([project(sx-dw,sy),project(sx-dw*.45,sy-dh),project(sx+dw*.65,sy-dh),
                   project(sx+dw,sy+dh),project(sx,sy+dh*1.55)],
                  fill=rnd.choice(("#9c8f7f","#d3c2a1","#bab194","#808e7d","#c0b39a")))
    for i,stone in enumerate(STONES):
        slab(d,project,stone,sharp,("#b6abac","#c2b5b2","#a99fa9")[i%3],i)
    # Small plant groups follow the edge and remain in the same positions across cuts.
    for i,y0 in enumerate((101,106,114,125,132,143,156,169,175,183)):
        for side in (-1,1):
            if side<0 and i in (4,5):
                continue
            x0=float(center(y0)+side*(1.15*width(y0)+2))
            for j in range(4):
                dx=(j-1.4)*.9
                h=2+(j*3+i)%7
                sx,sy=x0+dx,y0+j*.35
                stroke(d,[(sx,sy),(sx+dx*.55,sy-h*.61),(sx+dx,sy-h)],project,
                       ("#678475","#759883","#91aa79","#b0b477")[(j+i)%4],sharp)
                if j==2:
                    d.point(project(sx+dx,sy-h),fill="#e3cf9a")
    for i,y0 in enumerate((105,116,127,136,149,159,170)):
        for side in (-1,1):
            x0=float(center(y0)+side*(1.45*width(y0)+2))
            d.polygon([project(x0-2.4,y0),project(x0-1.8,y0-1.1),project(x0+.3,y0-1.9),
                       project(x0+2.9,y0-1.6),project(x0+3.3,y0-.3),project(x0+1.8,y0+.6)],
                      fill="#94a77b")
            for stem in range(3):
                sx=x0+(stem-1)*1.35
                tip=(sx+(stem-1)*.45,y0-2.2-(stem+i)%3*.75)
                stroke(d,[(sx,y0),tip],project,("#718f77","#8b9f72","#a8aa74")[stem],sharp)
                if (i+stem)%3==0:
                    dx=.25 if zoom>1 else .45
                    l,t=project(tip[0]-dx,tip[1]-dx)
                    rr,b=project(tip[0]+dx,tip[1]+dx)
                    d.ellipse((l,t,rr,b),fill="#eed7a4")
    return image


def surface(camera, tick):
    """Short recurring highlights advect with the current along the creek."""
    image=Image.new("RGBA",SIZE)
    d=ImageDraw.Draw(image)
    project=projector(camera)
    _,_,zoom=camera
    rnd=random.Random(218)
    for i in range(52):
        y=94+(rnd.random()*92+tick*.33)%92
        offset=rnd.uniform(-.86,.86)
        length=rnd.uniform(.9,4.2)
        x=float(center(y)+offset*width(y))
        if y<96 or not inside_water(x,y):
            continue
        dx=length*.87
        color=("#d1e5cb","#b2d5cb","#c3dfd5","#9ccdd4","#e9eed5")[i%5]
        if inside_water(x+dx,y+length*.42):
            stroke(d,[(x,y),(x+dx*.57,y+length*.15),(x+dx,y+length*.42)],project,color,max(1,zoom//2))
    return image


def ripple(camera, location, t_after_splash, detail):
    image=Image.new("RGBA",SIZE)
    d=ImageDraw.Draw(image)
    # The seed goes with the flow. Its wake and the fading entry rings keep
    # the water contact readable at both camera sizes.
    project=projector(camera)
    x,y=location
    size=1.2 if detail else 1.65
    for ds,color in ((0,"#d6ead0"),(.78,"#baded6")):
        stroke(d,[(x-2.2*size-ds,y-.30),(x-.81,y+.69+ds*.27),(x+.90,y+.50+ds*.32)],
               project,color,1 if not detail else 2)
    if t_after_splash<.57:
        r=.7+6.0*t_after_splash
        l,t=project(x-r,y-r*.29)
        rr,b=project(x+r,y+r*.29)
        if rr>l and b>t:
            d.arc((l,t,rr,b),11,173,fill="#e4eacf")
        if t_after_splash<.27:
            for i,dx in enumerate((-2,-1,1,2)):
                d.point(project(x+dx*(1+2*t_after_splash),y-.5-i*.31-2*t_after_splash),fill="#f5efce")
    return image
