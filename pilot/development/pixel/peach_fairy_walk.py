"""Draw a front-view walk on the original Peach Fairy pixel grid."""
import argparse
import json
from pathlib import Path
import sys

from PIL import Image, ImageDraw

from peach_chibi_animation import SIZE, opened_layers, place, split_legs, take

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from pixel_art import palette_document

LAYERS = ("左腿", "右腿", "左鞋", "右鞋", "头发、脸与衣裙", "左袖与手", "右袖与手", "左裙尾", "右裙尾", "双眼")
LEFT_SLEEVE = ((11,19),(10,18),(9,18),(9,18),(9,17),(8,16),(8,14),(8,14),(9,13),(10,11))
RIGHT_SLEEVE = ((29,36),(29,37),(29,38),(30,38),(30,37),(31,38),(32,39),(33,39),(34,38),(36,37))
ANKLE_Y = 63

# Body height and the outward displacement/lift of the left and right shoes.
# The planted foot stays at an unchanged canvas position throughout its stance.
STEPS = (
    ("左脚着地", 0, (-1,0), (1,0), (0,-1), (0,0), 105),
    ("左脚承重", 1, (-1,0), (2,1), (0,-1), (0,0), 135),
    ("右脚经过", 0, (-1,0), (2,3), (1,-1), (-1,0), 120),
    ("右脚前伸",-1, (-1,0), (1,2), (1,0), (-1,1), 125),
    ("右脚着地", 0, (-1,0), (1,0), (-1,0), (0,0), 105),
    ("右脚承重", 1, (-2,1), (1,0), (-1,0), (0,0), 135),
    ("左脚经过", 0, (-2,3), (1,0), (-1,1), (0,1), 120),
    ("左脚前伸",-1, (-1,2), (1,0), (0,1), (-1,1), 125),
)


def sleeve_cut(body, spans):
    mask = Image.new("L", body.size)
    draw = ImageDraw.Draw(mask)
    for y,(left,right) in enumerate(spans,42):
        draw.line((left,y,right,y),fill=255)
    sleeve = Image.composite(body,Image.new("RGBA",body.size),mask)
    return sleeve


def fill_hair(body, sleeve, side):
    patch = Image.new("RGBA",body.size,"#583c4c")
    draw = ImageDraw.Draw(patch)
    def points(sequence):
        return [(x if side==0 else 46-x,y) for x,y in sequence]
    draw.polygon(points(((10,40),(14,41),(13,44),(10,47),(9,51),(13,52),(17,47),(18,42))),"#8a6c74")
    draw.polygon(points(((12,42),(15,42),(15,45),(12,49),(10,51),(11,47))),"#a7898a")
    draw.polygon(points(((17,42),(20,43),(20,48),(14,52),(15,49),(16,47))),"#65435c")
    body.paste(patch,(0,0),sleeve.getchannel("A"))


def separated(reference):
    old_body, eyes = opened_layers(reference)
    base = old_body.copy()
    legs = split_legs(base)
    sleeves = tuple(sleeve_cut(base,span) for span in (LEFT_SLEEVE,RIGHT_SLEEVE))
    for side,sleeve in enumerate(sleeves):
        fill_hair(base,sleeve,side)
    tails = (
        take(base, ((8,57),(17,57),(17,64),(15,66),(11,66),(8,61))),
        take(base, ((30,57),(39,57),(40,62),(37,66),(33,66),(30,63))),
    )
    shoes = tuple(take(leg,((0,ANKLE_Y),(46,ANKLE_Y),(46,70),(0,70))) for leg in legs)
    check = composite((*legs,*shoes,base,*sleeves,*tails,eyes),old_body.size)
    old_body.alpha_composite(eyes)
    assert check.tobytes()==old_body.tobytes(), "The editable resting pose must match the source sprite"
    return legs,shoes,base,sleeves,tails,eyes


def row(cel, y):
    area = cel.getbbox()
    return cel.crop((area[0],y,area[2],y+1)),area[0]


def flexible_cel(cel, first_row, horizontal, shortening=0):
    if not horizontal and not shortening:
        return cel
    result = Image.new("RGBA",cel.size)
    bottom = cel.getbbox()[3]-1
    output_bottom = bottom-shortening
    for y in range(first_row,output_bottom+1):
        weight = (y-first_row)/(output_bottom-first_row)
        strip,x = row(cel,round(first_row+weight*(bottom-first_row)))
        result.alpha_composite(strip,(x+round(weight*horizontal),y))
    return result


def planted_leg(calf, shoe, dx, lift, root_y):
    leg = Image.new("RGBA",calf.size)
    start, end = 58+root_y, ANKLE_Y-lift
    # The last calf row sits behind the upper edge of the shoe.
    for y in range(start,end+1):
        weight = (y-start)/(end-start)
        stripe,x = row(calf,round(58+weight*(ANKLE_Y-1-58)))
        leg.alpha_composite(stripe,(x+round(weight*dx),y))
    boot = Image.new("RGBA",shoe.size)
    boot.alpha_composite(shoe,(dx,-lift))
    return leg,boot


def composite(cels, size=SIZE):
    sprite=Image.new("RGBA",size)
    for cel in cels:
        sprite.alpha_composite(cel)
    return sprite


def walk_poses(reference):
    legs,shoes,base,sleeves,tails,eyes = separated(reference)
    rest = tuple(place(cel,(0,0)) for cel in (*legs,*shoes,base,*sleeves,*tails,eyes))
    yield "站立",rest,170,{"support":"双脚","body_y":0,"left_lift":0,"right_lift":0}
    for name,root_y,left,right,wings,trails,duration in STEPS:
        limbs = [planted_leg(calf,shoe,*motion,root_y) for calf,shoe,motion in zip(legs,shoes,(left,right),strict=True)]
        arms = tuple(flexible_cel(cel,42,move if side==0 else -move,1 if move<0 else 0)
                     for side,(cel,move) in enumerate(zip(sleeves,wings,strict=True)))
        hems = tuple(flexible_cel(cel,57,move) for cel,move in zip(tails,trails,strict=True))
        placed = [place(cel,(0,0)) for part in range(2) for cel in (limbs[0][part],limbs[1][part])]
        placed.extend(place(cel,(0,root_y)) for cel in (base,*arms,*hems,eyes))
        yield name,tuple(placed),duration,{"support":"双脚" if left[1]==right[1]==0 else ("左脚" if left[1]==0 else "右脚"),
                                          "body_y":root_y,"left_lift":left[1],"right_lift":right[1],
                                          "left_x":left[0],"right_x":right[0]}


def cells(image):
    colors=[f"#{r:02x}{g:02x}{b:02x}" if a else None for r,g,b,a in image.get_flattened_data()]
    return [colors[i:i+image.width] for i in range(0,len(colors),image.width)]


def save(source, out):
    out.mkdir(parents=True,exist_ok=True)
    poses = list(walk_poses(source))
    frames=[]
    states={}
    for ordinal,(name,cels,hold,state) in enumerate(poses):
        grid=palette_document(name,[(layer,cells(image)) for layer,image in zip(LAYERS,cels,strict=True)])
        filename=f"pose-{ordinal:02}.json"
        (out/filename).write_text(json.dumps(grid,ensure_ascii=False,indent=2)+"\n",encoding="utf-8")
        states[name]={"grid":filename,"duration_ms":hold,**state}
        frames.append(composite(cels))
    sheet=Image.new("RGBA",(SIZE[0]*4,SIZE[1]*2))
    for i,frame in enumerate(frames[1:]):
        sheet.alpha_composite(frame,((i%4)*SIZE[0],(i//4)*SIZE[1]))
    sheet.resize((sheet.width*2,sheet.height*2),Image.Resampling.NEAREST).save(out/"步态八帧.png")
    (out/"poses.json").write_text(json.dumps(states,ensure_ascii=False,indent=2)+"\n",encoding="utf-8")


if __name__=="__main__":
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--idle",required=True,type=Path)
    parser.add_argument("--out",required=True,type=Path)
    args=parser.parse_args()
    save(args.idle,args.out)
