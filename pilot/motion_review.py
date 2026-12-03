"""Find interior seams and detached details in transparent motion captures."""

import argparse
import json
from pathlib import Path

import numpy as np
from PIL import Image
from scipy import ndimage
from skimage.feature import match_template
from skimage.registration import optical_flow_tvl1

from likeness_review import composite, describe_box, file_record, read_frame, subimage


def grayscale(frame):
    return np.asarray(composite(frame).convert("L"), dtype=np.float32)


def prepare_attachment(neutral, box, radius):
    h, w = neutral.shape
    x0, y0, x1, y1 = box
    patch = subimage(neutral, box)
    if min(patch.shape) < 8 or patch.std() < 4:
        raise ValueError(f"Motion landmarks need an 8 px or larger distinctive patch: {box}")
    search = [max(0, x0-radius), max(0, y0-radius), min(w, x1+radius), min(h, y1+radius)]
    return patch, search, (x0, y0)


def locate(gray, prepared):
    patch, window, origin = prepared
    scores = match_template(subimage(gray, window), patch)
    row, col = [int(v) for v in np.unravel_index(scores.argmax(), scores.shape)]
    confidence = float(scores[row,col])
    at_edge = row in (0, scores.shape[0]-1) or col in (0, scores.shape[1]-1)
    dx,dy = window[0]+col-origin[0], window[1]+row-origin[1]
    return {"offset_xy_px":[dx,dy], "correlation":round(confidence,4),
            "reliable":bool(confidence>=.80 and not at_edge)}


def prepare_links(reference, settings):
    if not settings:
        return {}
    gray=grayscale(reference)
    result={}
    for name,link in settings.items():
        radius=link.get("search_px",24)
        if type(radius) is not int or not 3 <= radius <= 192:
            raise ValueError("Attachment search must be between 3 and 192 px")
        driver=describe_box(link["driver"],reference)
        follower=describe_box(link["follower"],reference)
        result[name]=(prepare_attachment(gray,driver,radius),prepare_attachment(gray,follower,radius))
    return result


def measure_links(frame, links):
    if not links:
        return {}
    gray=grayscale(frame)
    found={}
    for name,(driver,follower) in links.items():
        a,b=locate(gray,driver),locate(gray,follower)
        a_distance=float(np.linalg.norm(a["offset_xy_px"]))
        b_distance=float(np.linalg.norm(b["offset_xy_px"]))
        if not a["reliable"] or not b["reliable"]:
            status="uncertain"
        elif a_distance>=4 and b_distance<=1:
            status="follower_stationary"
        elif a_distance<4:
            status="driver_motion_too_small"
        else:
            status="both_moved"
        found[name]={"driver":a,"follower":b,"status":status}
    return found


def component_area(mask):
    components,count=ndimage.label(mask)
    if not count:
        return 0
    return int(np.bincount(components.ravel())[1:].max())


def close_cuts(opaque, radius):
    padded = np.pad(opaque, radius)
    return ndimage.minimum_filter(
        ndimage.maximum_filter(padded, size=2*radius+1, mode="constant"),
        size=2*radius+1, mode="constant",
    )[radius:-radius,radius:-radius]


def opaque_core(alpha, margin):
    closed = close_cuts(alpha >= 250, radius=14)
    return ndimage.distance_transform_edt(closed) > margin


def new_dark_strokes(neutral, frame, core):
    if np.array_equal(neutral,frame):
        return np.zeros(core.shape,dtype=bool)
    reference = grayscale(neutral)
    moving = grayscale(frame)
    height,width = reference.shape
    scale = min(1.0, 512/max(height,width))
    size = max(1,round(width*scale)),max(1,round(height*scale))
    def resize(array, target):
        return np.asarray(Image.fromarray(array).resize(target,Image.Resampling.BILINEAR))
    dy,dx = optical_flow_tvl1(resize(reference,size)/255,resize(moving,size)/255,num_warp=4)
    rows,cols = np.ogrid[:height,:width]
    sample_y = rows+resize(dy,(width,height))*(height/size[1])
    sample_x = cols+resize(dx,(width,height))*(width/size[0])
    aligned = ndimage.map_coordinates(moving,(sample_y,sample_x),order=1,mode="nearest")
    aligned_alpha = ndimage.map_coordinates(frame[...,3],(sample_y,sample_x),order=1,mode="nearest")
    local_dark = ndimage.gaussian_filter(aligned,3)-aligned
    original_lines = ndimage.maximum_filter(ndimage.gaussian_filter(reference,3)-reference,size=7)
    return core & (aligned_alpha>=245) & (reference-aligned>23) & (local_dark>13) & (original_lines<10)


def seam_stats(core, alpha, floor, dark):
    line=core & (alpha<floor)
    hard=core & (alpha<min(192,floor))
    return {"protected_px":int(core.sum()),"thinned_px":int(line.sum()),"gap_px":int(hard.sum()),
            "largest_thinned_component_px":component_area(line),
            "new_dark_stroke_px":int(dark.sum()),"largest_dark_stroke_component_px":component_area(dark)}


def assess(neutral, poses, regions, attachments=None, *, margin_px=16, alpha_floor=240):
    if type(margin_px) is not int or not 1 <= margin_px <= 256 or type(alpha_floor) is not int or not 1 <= alpha_floor <= 250:
        raise ValueError("Use an interior margin of 1–256 px and an alpha floor of 1–250")
    alpha=neutral[...,3]
    if alpha.min()>=250 or alpha.max()<250:
        raise ValueError("Use a transparent neutral capture containing an opaque subject")
    protected=opaque_core(alpha,margin_px)
    opaque_reference=protected & (alpha>=250)
    if not protected.any():
        raise ValueError("The neutral capture has no opaque interior at the chosen margin")
    boxes={key:describe_box(box,neutral) for key,box in regions.items()}
    links=prepare_links(neutral,attachments)
    frames={}
    alpha_hits=np.zeros(protected.shape,dtype=np.uint32)
    dark_hits=np.zeros(protected.shape,dtype=np.uint32)
    previous=None
    transition_count=0
    alpha_transitions=0
    dark_transitions=0
    worst=(None,-1,None,None,None)
    for key,frame in poses:
        if frame.shape!=neutral.shape:
            raise ValueError(f"Pose {key!r} does not match the neutral capture dimensions")
        sample=frame[...,3]
        if sample.min()>=250 or sample.max()<250:
            raise ValueError(f"Pose {key!r} needs the same transparent capture feed")
        # Keep thin cuts between opaque pixels and exclude wider negative
        # space, such as openings between an arm and the silhouette.
        narrow_cuts=close_cuts(sample>=250,radius=2)
        core=opaque_reference & opaque_core(sample,margin_px) & narrow_cuts
        mask=core & (sample<alpha_floor)
        dark=new_dark_strokes(neutral,frame,protected)
        alpha_hits+=mask
        dark_hits+=dark
        if previous is not None:
            alpha_transitions+=int(np.count_nonzero(mask ^ previous[0]))
            dark_transitions+=int(np.count_nonzero(dark ^ previous[1]))
            transition_count+=1
        previous=mask,dark
        whole=seam_stats(core,sample,alpha_floor,dark)
        frames[key]={
            "whole":whole,
            "regions":{name:seam_stats(subimage(core,box),subimage(sample,box),alpha_floor,subimage(dark,box))
                       for name,box in boxes.items()},
            "attachments":measure_links(frame,links),
        }
        total=whole["thinned_px"]+whole["new_dark_stroke_px"]
        if total>worst[1]:
            worst=(key,total,frame,mask,dark)
    if not frames:
        raise ValueError("Supply at least one motion capture")
    def changed(hits):
        return int(np.count_nonzero((hits>0)&(hits<len(frames))))
    return {
        "settings":{"margin_px":margin_px,"alpha_floor":alpha_floor},
        "regions":boxes,"frames":frames,"worst_pose":worst[0],
        "variable_thinning_px":changed(alpha_hits),"variable_dark_stroke_px":changed(dark_hits),
        "sample_transitions":transition_count,"changed_thinning_px_across_samples":alpha_transitions,
        "changed_dark_stroke_px_across_samples":dark_transitions,
    },worst[2],(worst[3],worst[4])


def review(neutral, poses, out, *, regions=None, attachments=None, margin_px=16, alpha_floor=240):
    neutral_frame=read_frame(neutral)
    frames=((key,read_frame(file)) for key,file in poses.items())
    result,bad_frame,(mask,dark)=assess(
        neutral_frame,frames,regions or {},attachments,margin_px=margin_px,alpha_floor=alpha_floor,
    )
    out.mkdir(exist_ok=True,parents=True)
    marked=np.array(composite(bad_frame))
    marked[mask]=[242,81,147]
    # The dark-stroke coordinates belong to the aligned neutral, so draw
    # them on a separate neutral-coordinate evidence layer.
    lines=np.array(composite(neutral_frame))
    lines[dark]=[250,172,58]
    evidence=out/"seams.png"
    stroke_evidence=out/"dark-strokes.png"
    Image.fromarray(marked).save(evidence,optimize=True)
    Image.fromarray(lines).save(stroke_evidence,optimize=True)
    report=out/"motion-review.json"
    payload={"format":"dezirobroso-motion-review-v1","neutral":file_record(neutral),
             "captures":{name:file_record(path) for name,path in poses.items()},
             "evidence":str(evidence),"dark_stroke_evidence":str(stroke_evidence),"report":str(report),**result}
    report.write_text(json.dumps(payload,ensure_ascii=False,indent=2)+"\n",encoding="utf-8")
    return payload


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    for key in ("neutral","captures","out"):
        parser.add_argument(key,type=Path)
    args=parser.parse_args()
    options=json.loads(args.captures.read_text(encoding="utf-8-sig"))
    poses={name:Path(path) for name,path in options.pop("poses").items()}
    result=review(args.neutral,poses,args.out,**options)
    print(json.dumps({"report":result["report"],"worst_pose":result["worst_pose"]}))


if __name__=="__main__":
    main()
