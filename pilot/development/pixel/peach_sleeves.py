"""Articulate the peach sprite's original shoulder ruffles, puff sleeves and hands."""
from dataclasses import dataclass
import math

from PIL import Image, ImageChops, ImageDraw

from peach_chibi_animation import ORIGIN, SIZE, place
from peach_fairy_walk import fill_hair


# Angles from hanging straight down, positive toward the outside of the body.
REST = math.degrees(math.atan2(3, 5))
ANGLES = {
    "rest": (REST, REST), "down": (32, 23), "gather": (37, -5),
    "chest": (54, -35), "low": (55, 36), "wide": (70, 84),
    "lift": (83, 130), "high": (100, 159), "in": (106, 177),
}
CAP_ROWS = (
    ((14,16),(12,17),(12,18),(12,18),(12,18)),
    ((32,34),(31,35),(30,35),(30,35),(30,35)),
)


def at_joint(cel, origin, target, angle):
    # Inverse pixel sampling in one pass preserves the original palette and
    # does not accumulate rounding errors when the direction changes.
    if angle == 0 and origin == target:
        return cel
    rad = math.radians(angle)
    c, s = math.cos(rad), math.sin(rad)
    ox, oy = origin
    tx, ty = target
    return cel.transform(SIZE, Image.Transform.AFFINE,
                         (c, s, ox+.5-c*(tx+.5)-s*(ty+.5),
                          -s, c, oy+.5+s*(tx+.5)-c*(ty+.5)),
                         Image.Resampling.NEAREST)


@dataclass
class Arm:
    side: int
    cap: Image.Image
    puff: Image.Image
    palm: Image.Image
    neutral: tuple
    shoulder_skin: Image.Image

    @property
    def shoulder(self):
        return ((17 if self.side == 0 else 30)+ORIGIN[0], 37+ORIGIN[1])

    def joints(self, angles):
        sign = -1 if self.side == 0 else 1
        x, y = self.shoulder
        points = [(x,y)]
        for angle in angles:
            a = math.radians(angle)
            x += sign * math.hypot(3,5)*math.sin(a)
            y += math.hypot(3,5)*math.cos(a)
            points.append((x,y))
        return points

    def pose(self, angles):
        if angles == ANGLES["rest"]:
            return self.neutral
        turn = 1 if self.side == 0 else -1
        shoulder, elbow, wrist = self.joints(angles)
        _, elbow0, wrist0 = self.joints(ANGLES["rest"])
        sleeve = at_joint(self.cap, shoulder, shoulder, turn*(angles[0]-REST)).copy()
        # Stitch the inside lip of the turning ruffle to the outside edge
        # of the shoulder. Underpaint only the seam between existing texels.
        rim = ImageDraw.Draw(sleeve)
        outward = 1 if self.side else -1
        for dy, color in ((-1,"#e6cbe7"),(0,"#deb2cd"),(1,"#c0719c")):
            y = shoulder[1]+dy
            row = self.shoulder_skin.crop((0,y,SIZE[0],y+1)).getbbox()
            edge = row[2] if self.side else row[0]-1
            for distance in range(4):
                x = edge+outward*distance
                if sleeve.getpixel((x,y))[3]:
                    if distance:
                        rim.line((edge,y,x-outward,y),fill=color)
                    break
        # The shoulder belongs to the chest. The raised shoulder ruffle passes
        # behind its original bare edge; the bent forearm can pass in front.
        sleeve.paste((0,0,0,0), (0,0), self.shoulder_skin)
        forearm = at_joint(self.puff, elbow0, elbow, turn*(angles[1]-REST))
        sleeve.alpha_composite(forearm)
        hand = at_joint(self.palm, wrist0, wrist, turn*(angles[1]-REST))
        return hand, sleeve

    def check_silhouette(self, angles, hand, sleeve):
        mask = sleeve.getchannel("A")
        area = mask.histogram()[255]
        neutral_area = self.neutral[1].getchannel("A").histogram()[255]
        if not 0.75 * neutral_area <= area <= 1.25 * neutral_area:
            raise ValueError("袖子轮廓面积偏离站姿，检查折肘和袖口")
        shoulder, elbow, _ = self.joints(angles)
        hinge = tuple(round(v) for v in elbow)
        if mask.getpixel(hinge) == 0:
            raise ValueError("肘部露空")
        # Follow the material from the elbow through the rendered pixels.
        # A nearby shoulder or cuff on a detached island must not pass.
        ImageDraw.floodfill(mask,hinge,128)
        joined = mask.point(lambda v: 255 if v == 128 else 0)
        # Count shared edges with the actual exposed shoulder. A diagonal
        # touch or a detached patch of sleeve cannot carry the arm.
        contact = sum(ImageChops.multiply(self.shoulder_skin,ImageChops.offset(joined,dx,dy))
                      .histogram()[255] for dx,dy in ((1,0),(-1,0),(0,1),(0,-1)))
        if contact < 3:
            raise ValueError("袖山与裸肩连接过窄")
        if not ImageChops.multiply(joined,hand.getchannel("A")).getbbox():
            raise ValueError("袖口脱离前臂或手掌")

    def check_shoulder_join(self, frame, body_y):
        # Measure the final composite in body coordinates, including the
        # shoulder edge and the armpit that become exposed as the sleeve lifts.
        x0 = (27 if self.side else 12) + ORIGIN[0]
        box = (x0, 33+ORIGIN[1], x0+9, 42+ORIGIN[1])
        original = self.shoulder_skin.crop(box)
        actual = frame.crop((box[0],box[1]+body_y,box[2],box[3]+body_y))
        mask = skin_mask(actual)
        if mask.tobytes() != original.tobytes():
            raise ValueError("裸肩轮廓偏离站姿，检查肩厚、锁骨连接和前景遮挡")


def skin_mask(image):
    mask = Image.new("L",image.size)
    mask.putdata([255 if a == 255 and r >= 238 and r > g > b and g >= 195 else 0
                  for r,g,b,a in image.convert("RGBA").getdata()])
    return mask


def split_arm(original, body, lower, side):
    cap = Image.new("RGBA", original.size)
    for y,(left,right) in enumerate(CAP_ROWS[side],37):
        cap.paste(original.crop((left,y,right+1,y+1)),(left,y))
    fill_hair(body, cap, side)
    def x(n):
        return 47-n if side else n
    # Carry the strands behind the armpit along the same diagonal as the
    # exposed hair, through both parts of the original sleeve footprint.
    hair = Image.new("RGBA",original.size)
    painter = ImageDraw.Draw(hair)
    painter.polygon([(x(a),b) for a,b in ((10,45),(14,39),(15,36),(18,36),
                                          (17,41),(13,46))],fill="#7f616a")
    painter.line([(x(a),b) for a,b in ((11,45),(15,40),(16,37))],fill="#8a6c74")
    old_sleeve = ImageChops.lighter(cap.getchannel("A"), lower.getchannel("A"))
    body.paste(hair,(0,0),ImageChops.multiply(hair.getchannel("A"),old_sleeve))
    # Extract each shoulder independently to preserve the sprite's asymmetry.
    x0 = 27 if side else 12
    box = (x0,33,x0+9,42)
    skin = Image.new("L", original.size)
    skin.paste(skin_mask(original.crop(box)), (x0,33))
    body.paste(original,(0,0),skin)
    shoulder_skin = Image.new("L",SIZE)
    shoulder_skin.paste(skin,ORIGIN)
    full = cap.copy()
    full.alpha_composite(lower)
    full = place(full,(0,0))
    palm = Image.new("RGBA", SIZE)
    # Split along the cuff seam, retaining a hidden row at the joint.
    rows = (((9,10),(8,13),(8,13),(9,12),(10,11)) if side == 0 else
            ((37,38),(34,39),(34,39),(35,38),(36,37)))
    for y,(a,b) in enumerate(rows,47):
        for col in range(a,b+1):
            pt = col+ORIGIN[0], y+ORIGIN[1]
            palm.putpixel(pt,full.getpixel(pt))
            if y > 47:
                full.putpixel(pt,(0,0,0,0))
    # Underpaint two small overlapping caps at the hinge. Rounded edges let
    # the lower sleeve pass in front of the upper arm in a folded pose.
    upper = place(cap,(0,0))
    elbow = ((14 if side == 0 else 33)+ORIGIN[0],42+ORIGIN[1])
    ex,ey = elbow
    upper_joint = Image.new("RGBA",SIZE)
    ImageDraw.Draw(upper_joint).ellipse((ex-2,ey-3,ex+2,ey+2), "#efd9ee", "#513446")
    upper_joint.alpha_composite(upper)
    puff = Image.new("RGBA",SIZE)
    ImageDraw.Draw(puff).ellipse((ex-3,ey-2,ex+3,ey+3), "#efd9ee", "#513446")
    row = 42+ORIGIN[1]
    # Past the cuff the rest-pose cut includes a few dark hair/skirt pixels
    # beside the palm. Those pixels must not rotate on the forearm.
    puff.alpha_composite(full.crop((0,row,SIZE[0],48+ORIGIN[1])),(0,row))
    draw = ImageDraw.Draw(puff)
    for px, py in ((19,42),(9,46),(8,47),(9,47),(10,47),(16,47)):
        draw.point((x(px)+ORIGIN[0],py+ORIGIN[1]),(0,0,0,0))
    # Gathered binding and a short dark hem across the top of the hand.
    draw.line((x(10)+ORIGIN[0],46+ORIGIN[1],x(13)+ORIGIN[0],48+ORIGIN[1]),"#b25b87",2)
    # The hand and forearm share the same rigid transform. Their masks thus
    # share texels at the wrist even across steep diagonal poses.
    moving_palm = palm.copy()
    wx, wy = x(11)+ORIGIN[0],47+ORIGIN[1]
    ImageDraw.Draw(moving_palm).rectangle((wx-1,wy-1,wx+1,wy), "#fde7db")
    return Arm(side,upper_joint,puff,moving_palm,(palm,full),shoulder_skin)
