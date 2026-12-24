"""Author the right-facing side view of 拾贝手记 as a dezirobroso plan.

The front model's parts are projected by `side-guide`; each side layer is
drawn inside the projected bounds so `turnaround-compile` can pair them up.
Palette and line weights follow the front art.
"""
import json
import io
import re
import uuid

OUTLINE = "#30171a"
SKIN = "#ffe8da"
SKIN_SHADE = "#edaaa9"
HAIR = "#f5a085"
HAIR_SHADE = "#d17a75"
HAIR_LIGHT = "#ffb39b"
COAT = "#f9eee3"
COAT_SHADE = "#d9b8a7"
COAT_LINING = "#eea5ae"
SKIRT = "#d1af94"
SKIRT_SHADE = "#a87665"
BERET = "#f8ede1"
BERET_SHADE = "#dbb9aa"
BOW = "#ee91a1"
SHOE = "#f9eee3"
SHELL = "#efa46f"

NS = uuid.UUID("6ba7b810-9dad-11d1-80b4-00c04fd430c8")


def outline(path, grow=2.4):
    """A dark rim: the same contour scaled up around its bounding box centre."""
    nums=[float(v) for v in re.findall(r"-?\d+(?:\.\d+)?", path)]
    xs, ys = nums[0::2], nums[1::2]
    cx, cy = (min(xs)+max(xs))/2, (min(ys)+max(ys))/2
    w, h = max(xs)-min(xs), max(ys)-min(ys)
    kx = 1 + 2*grow/max(w, 1)
    ky = 1 + 2*grow/max(h, 1)
    out=[]; i=0
    toks=re.findall(r"[MLCQZ]|-?\d+(?:\.\d+)?", path)
    while i < len(toks):
        t=toks[i]
        if t in "MLCQZ":
            out.append(t); i+=1
            continue
        x=float(toks[i]); y=float(toks[i+1]); i+=2
        out.append(f"{cx+(x-cx)*kx:.1f} {cy+(y-cy)*ky:.1f}")
    return " ".join(out)


def blob(cx, cy, rx, ry):
    """A closed ellipse as cubic beziers."""
    kx, ky = 0.5523 * rx, 0.5523 * ry
    return (f"M {cx-rx:.1f} {cy:.1f} C {cx-rx:.1f} {cy-ky:.1f} {cx-kx:.1f} {cy-ry:.1f} {cx:.1f} {cy-ry:.1f} "
            f"C {cx+kx:.1f} {cy-ry:.1f} {cx+rx:.1f} {cy-ky:.1f} {cx+rx:.1f} {cy:.1f} "
            f"C {cx+rx:.1f} {cy+ky:.1f} {cx+kx:.1f} {cy+ry:.1f} {cx:.1f} {cy+ry:.1f} "
            f"C {cx-kx:.1f} {cy+ry:.1f} {cx-rx:.1f} {cy+ky:.1f} {cx-rx:.1f} {cy:.1f} Z")


# Each entry: layer id -> list of (path, colour, stroke?) in back-to-front order.
LAYERS = {
    # The legs and shoes come first: the coat and the skirt are drawn over
    # them, so a leg that swings up stays hidden behind the clothes.
    # The far leg and shoe are drawn first so the near ones overlap them, and
    # the skirt comes after both so it covers the tops of the legs.
    # far leg
    "side_826ad67d_ed97_597e_beb3_158ac75b4576": [
        ("M 262 800 C 280 806 302 806 316 800 C 320 840 318 880 312 912 "
         "C 300 922 282 922 270 912 C 264 880 260 840 262 800 Z", SKIN_SHADE, None),
        ("M 265 854 C 280 859 302 859 315 854 C 316 878 314 898 310 910 "
         "C 300 919 282 919 272 910 C 266 898 265 876 265 854 Z", "#e9dccf", None),
        ("M 268 865 C 280 870 302 870 312 865", "#d98a9b", 4.3),
    ],
    # far shoe
    "side_1115ca83_be91_56e8_ad2f_2d6f599e668b": [
        ("M 262 914 C 278 904 306 904 322 914 C 342 926 356 944 358 960 "
         "C 360 972 350 980 334 980 C 302 982 276 982 262 976 "
         "C 252 962 254 932 262 914 Z", "#e9dccf", None),
        ("M 292 918 L 304 929 M 285 927 L 297 938 M 278 936 L 290 947", OUTLINE, 3.4),
        ("M 292 918 L 304 929 M 285 927 L 297 938 M 278 936 L 290 947", "#d98a9b", 1.6),
        ("M 334 938 C 345 942 352 950 354 960", "#d98a9b", 5),
    ],
    # near leg
    "side_5bf6cca1_0254_51ea_bd83_efa3e426b820": [
        ("M 296 800 C 316 806 340 806 356 800 C 360 840 358 880 352 916 "
         "C 338 926 318 926 306 916 C 298 880 294 840 296 800 Z", SKIN, None),
        ("M 299 856 C 316 861 340 861 355 856 C 356 880 354 900 350 914 "
         "C 338 923 318 923 308 914 C 302 900 299 878 299 856 Z", "#fbefeb", None),
        ("M 302 867 C 316 872 340 872 352 867", "#e58a9b", 4.3),
    ],
    # near shoe
    "side_72cbaaef_31c1_5825_a1cd_0deefcfe7fce": [
        ("M 296 918 C 314 908 346 908 364 918 C 386 930 402 950 404 966 "
         "C 406 980 394 988 376 988 C 340 990 310 990 296 984 "
         "C 284 968 286 936 296 918 Z", SHOE, None),
        ("M 292 978 C 310 984 366 984 400 976 C 402 982 398 988 388 990 "
         "C 350 992 314 992 298 988 C 292 986 290 982 292 978 Z", "#d9b8a7", None),
        ("M 330 922 L 344 934 M 322 932 L 336 944 M 314 942 L 328 954", OUTLINE, 3.4),
        ("M 330 922 L 344 934 M 322 932 L 336 944 M 314 942 L 328 954", "#e88a9b", 1.6),
        ("M 378 944 C 390 948 398 956 400 966", "#e58a9b", 5),
    ],
    # back hair: the long mass trailing behind the head
    "side_e615c48b_f52f_508e_a790_c4e9af0fc3c1": [
        ("M 250 200 C 190 196 120 230 96 300 C 74 366 78 430 104 470 "
         "C 130 500 190 500 240 486 C 300 470 360 430 400 380 "
         "C 430 340 430 260 400 220 C 360 190 300 196 250 200 Z", HAIR, None),
        ("M 120 330 C 110 380 120 430 150 460 C 175 480 215 484 250 474 "
         "C 215 470 180 450 165 410 C 150 370 150 340 120 330 Z", HAIR_SHADE, None),
    ],
    # far side lock, mostly hidden
    "side_23b8e414_9faa_5208_b2d5_98935bec331f": [
        ("M 430 220 C 446 250 452 300 446 346 C 442 372 434 392 424 404 "
         "C 430 376 432 340 428 306 C 424 272 422 244 430 220 Z", HAIR_SHADE, None),
    ],
    # face: skull, brow, nose bump, lips, chin, jaw
    "side_a7b43070_86a1_58e2_9e4b_4eefff53317b": [
        ("M 292 300 C 292 216 336 168 384 168 C 428 168 458 202 462 250 "
         "C 464 280 462 300 466 322 C 470 336 482 348 480 360 "
         "C 478 370 468 374 466 384 C 465 394 468 400 464 408 "
         "C 460 416 462 424 456 432 C 448 444 420 448 396 444 "
         "C 340 434 292 384 292 300 Z", SKIN, None),
        ("M 292 300 C 292 384 340 434 396 444 C 420 448 448 444 456 432 "
         "C 428 438 392 430 364 414 C 324 390 300 348 292 300 Z", SKIN_SHADE, None),
        {"path": blob(428, 372, 18, 10), "color": "#ee8f8f", "rim": False},
    ],
    # cheek blush
    "side_910fa5d2_3994_51a5_b916_ca52a4c40a23": [
        (blob(420, 378, 20, 11), "#f0b8b4", None),
    ],
    # front hair: the fringe falling over the forehead
    "side_a4aee944_d3bf_58a0_8d84_8cc9c820edaf": [
        ("M 330 180 C 370 168 420 176 448 208 C 468 232 472 268 462 300 "
         "C 452 276 436 258 414 250 C 396 244 380 248 366 258 "
         "C 350 240 340 214 330 180 Z", HAIR, None),
        ("M 380 186 C 410 184 436 196 452 220 C 440 210 420 204 400 206 "
         "C 388 208 378 200 380 186 Z", HAIR_LIGHT, None),
    ],
    # side lock on the near cheek
    "side_fe298a57_cd64_5262_921b_45d75dc63630": [
        ("M 330 220 C 346 250 352 300 344 350 C 338 384 324 410 306 428 "
         "C 312 396 316 356 312 320 C 308 280 314 244 330 220 Z", HAIR, None),
    ],
    # far arm holding the shell, hidden behind the body
    "side_004ed88b_26ef_50f2_8704_c633ff6e64b1": [
        ("M 330 470 C 352 466 376 470 392 482 C 398 520 396 570 388 612 "
         "C 380 640 366 656 350 660 C 336 656 326 640 322 612 "
         "C 318 570 320 520 330 470 Z", "#e9dccf", None),
    ],
    "side_121a0d63_30bd_52e8_8e99_30da0260dda8": [
        ("M 336 486 C 356 482 378 486 392 498 C 396 530 392 566 384 596 "
         "C 374 612 356 614 342 606 C 332 580 330 530 336 486 Z", "#d9b8a7", None),
    ],
    "side_9583f07c_bc62_5065_8040_19f7ac854662": [
        ("M 340 500 C 358 496 378 500 390 512 C 394 540 390 570 382 596 "
         "C 372 608 356 610 344 602 C 336 578 334 536 340 500 Z", "#c69886", None),
    ],
    "side_9705313a_bb3b_532e_b153_a4967bd975a3": [
        (blob(372, 560, 22, 26), SHELL, None),
    ],
    # near hand at the end of the hanging arm
    "side_c365200e_7391_5ab0_b6a5_896845238d9c": [
        ("M 282 700 C 296 694 316 696 328 706 C 334 722 330 742 318 752 "
         "C 304 758 288 752 280 738 C 276 724 276 710 282 700 Z", SKIN, None),
    ],
    # the hand that points in the front view
    "side_47762ee2_4449_5b6e_b672_f683feb7527a": [
        (blob(300, 730, 16, 16), SKIN_SHADE, None),
    ],
    # upper arm of the pointing side
    "side_7aeb3992_0571_5d2d_9505_b840d176f72b": [
        ("M 268 470 C 290 466 316 470 330 482 C 336 510 334 540 326 566 "
         "C 312 574 292 572 280 562 C 270 536 266 500 268 470 Z", COAT_SHADE, None),
    ],
    # sleeves on the far arm
    "side_18747f0b_2729_5604_a1fe_2927f00": [
        ("M 398 480 C 414 478 432 484 442 496 C 446 520 442 546 434 566 "
         "C 422 574 408 572 398 562 C 394 536 394 506 398 480 Z", COAT, None),
    ],
    "side_73cfed33_85f9_5380_8d70_abdd4192a62e": [
        ("M 404 492 C 418 490 434 496 442 508 C 446 530 442 552 434 570 "
         "C 424 578 410 576 402 566 C 398 542 398 514 404 492 Z", COAT_SHADE, None),
    ],
    "side_db0bb249_cf1e_5663_888c_dd76f034ac11": [
        ("M 404 436 C 418 434 434 440 442 452 C 446 474 442 500 434 520 "
         "C 424 528 410 526 402 516 C 398 492 398 462 404 436 Z", COAT, None),
    ],
    "side_fe8a451c_4310_52de_b583_84d8e957b0d3": [
        ("M 398 402 C 414 400 432 406 440 418 C 444 442 440 470 432 492 "
         "C 422 500 408 498 400 488 C 394 462 394 430 398 402 Z", COAT_SHADE, None),
    ],
    # scarf
    "side_67fcc881_c7a9_511b_ae1f_2d279b6f0aa0": [
        ("M 300 452 C 330 444 372 446 398 458 C 402 474 398 490 390 500 "
         "C 356 492 324 490 298 496 C 294 482 294 466 300 452 Z", "#e98297", None),
    ],
    # recorder hanging at the hip
    "side_de3b61d6_e5f6_5a5e_ad7d-3bba07550d2d": [
        ("M 408 582 C 424 578 444 582 456 594 C 462 630 460 672 452 706 "
         "C 440 716 420 714 408 704 C 402 668 402 620 408 582 Z", "#3d3a44", None),
        ("M 416 604 C 426 602 438 604 444 612 C 446 632 444 654 438 670 "
         "C 430 676 420 674 414 666 C 410 646 412 622 416 604 Z", "#ee91a1", None),
    ],
    # earrings
    "side_cc856795_97ee_5034_9647_245f1bc93b17": [
        (blob(406, 404, 9, 20), "#ffd27a", None),
    ],
    "side_5832eb5a_f5d3_5a2c_8f75_3a9516f92b43": [
        (blob(422, 404, 8, 18), "#e0b060", None),
    ],
    # far eye parts, hidden behind the face
    "side_1607ff9c_e6d7_531f_bd3a_dc1e7a651ccf": [
        (blob(424, 330, 10, 16), "#7a4242", None),
    ],
    "side_5ef02f8c_b41a_5751_aeaf_bf82a2c7f8e9": [
        (blob(420, 322, 16, 22), "#f4ece6", None),
    ],
    "side_48790d6e_f29d_5020_a3b6_c662ac0e8f01": [
        ("M 396 296 C 408 282 430 276 446 286 C 432 282 412 288 400 300 "
         "C 396 304 392 300 396 296 Z", OUTLINE, None),
    ],
    # eyelid crease and cheek strokes
    "side_96b26c83_d4b6_5106_a493_5cff3dc76e71": [
        ("M 404 286 C 416 278 432 276 444 282 C 432 282 418 286 408 292 "
         "C 404 294 402 290 404 286 Z", "#d17a75", None),
    ],
    # beret
    "side_b2c157bc_f4f5_5d70_b9ec_b1c106395ce8": [
        ("M 232 150 C 232 96 290 56 360 56 C 430 56 486 96 486 148 "
         "C 486 176 470 196 446 204 C 420 212 392 208 366 202 "
         "C 330 194 292 198 262 208 C 244 202 232 180 232 150 Z", BERET, None),
        ("M 250 190 C 280 182 320 180 360 186 C 400 192 436 196 462 190 "
         "C 452 204 436 210 416 210 C 380 210 340 200 300 200 "
         "C 280 200 262 198 250 190 Z", BERET_SHADE, None),
    ],
    # bow on the beret
    "side_086de937_b6e6_5b17_a826_588556eeda9e": [
        ("M 236 140 C 224 116 244 96 266 106 C 282 114 286 136 276 152 "
         "C 266 166 246 160 236 140 Z", BOW, None),
        ("M 286 136 C 300 116 326 116 334 136 C 340 154 322 168 304 160 "
         "C 292 154 286 146 286 136 Z", BOW, None),
    ],
    # neck
    "side_1a99f304_ac64_5ab1_afd6_bd8d12ee21b9": [
        ("M 346 424 C 362 422 386 424 398 430 C 400 448 398 466 394 480 "
         "C 378 486 358 484 346 476 C 342 458 342 440 346 424 Z", SKIN_SHADE, None),
    ],
    # torso and coat
    "side_5212c17a_7278_5ec0_8c80_36d73697f964": [
        ("M 240 460 C 280 440 360 440 400 462 C 424 500 432 560 430 620 "
         "C 428 700 420 780 410 822 C 360 836 300 836 250 822 "
         "C 240 780 232 700 230 620 C 228 560 230 500 240 460 Z", COAT, None),
        ("M 250 822 C 300 836 360 836 410 822 C 414 800 416 780 418 760 "
         "C 360 776 300 776 244 760 C 246 780 248 800 250 822 Z", COAT_SHADE, None),
        # the back of the coat falls into shade, as it does in the front view
        {"path": "M 240 460 C 252 455 264 452 274 451 C 266 520 262 620 266 720 "
                 "C 268 760 272 790 276 816 C 266 819 257 821 250 822 "
                 "C 240 780 232 700 230 620 C 228 560 230 500 240 460 Z",
         "color": COAT_SHADE, "rim": False},
    ],
    # collar
    "side_1dd07a76_01fb_5803_b8b5_3a7c3da62810": [
        ("M 300 452 C 330 444 372 446 396 458 C 398 470 394 482 386 488 "
         "C 356 480 324 478 300 484 C 296 474 296 462 300 452 Z", "#fffaf4", None),
    ],
    # lapel
    "side_169d82b9_f6d5_55d4_9f0c_0270f2f3830d": [
        ("M 356 470 C 376 468 394 474 402 486 C 400 520 392 560 380 596 "
         "C 368 560 360 520 356 470 Z", COAT_SHADE, None),
    ],
    # bag at the near hip: strap end, clapperboard and the tote
    "side_c2a78fee_85d0_5a23_8958_4ef9567d4b1d": [
        ("M 366 594 L 380 594 L 382 640 L 364 640 Z", "#bc967f", None),
        ("M 344 632 C 356 628 378 628 390 632 L 392 660 C 378 656 356 656 342 660 Z", "#3b353a", None),
        {"path": "M 350 638 L 358 636 L 357 646 L 349 648 Z", "color": "#fffbf6", "rim": False},
        {"path": "M 366 636 L 374 634 L 373 644 L 365 646 Z", "color": "#fffbf6", "rim": False},
        ("M 332 664 C 352 658 384 658 404 664 C 410 700 408 736 402 764 "
         "C 380 772 352 772 330 764 C 326 736 326 700 332 664 Z", SHOE, None),
        ("M 330 748 C 352 756 384 756 404 748 C 403 756 402 762 400 766 "
         "C 380 772 352 772 332 766 C 330 762 330 756 330 748 Z", "#dfbaa9", None),
    ],
    # near arm, hanging down in front of the coat
    "side_68eebcf3_5cd7_57aa_9ce8_182d7c57d523": [
        ("M 268 470 C 296 466 326 470 344 482 C 356 520 358 580 354 640 "
         "C 350 680 344 700 332 712 C 312 716 290 712 278 700 "
         "C 268 660 262 580 264 520 C 264 496 264 480 268 470 Z", COAT, None),
        ("M 278 700 C 290 712 312 716 332 712 C 340 700 346 684 350 668 "
         "C 324 680 296 680 274 668 C 274 680 276 692 278 700 Z", COAT_SHADE, None),
    ],
    # coat lining peeking out at the front
    "side_e825da18_7dcc_53bb_bcef_cebe498869e6": [
        ("M 396 470 C 420 520 428 600 426 700 C 424 740 420 770 414 790 "
         "C 404 780 398 740 396 700 C 394 620 392 540 396 470 Z", COAT_LINING, None),
    ],
    # skirt: the hem stops at the knee, as it does in the front view
    "side_f6b34cae_487c_5a54_aca4_0bdc3738bf5d": [
        ("M 244 780 C 300 796 360 796 414 780 C 420 798 424 818 426 838 "
         "C 380 851 300 851 240 838 C 238 818 240 798 244 780 Z", SKIRT, None),
        ("M 240 838 C 300 851 380 851 426 838 C 425 828 424 818 422 808 "
         "C 380 821 300 821 243 808 C 241 818 240 828 240 838 Z", SKIRT_SHADE, None),
        {"path": "M 244 800 C 300 812 360 812 416 800 L 417 806 C 360 818 300 818 243 806 Z",
         "color": SKIRT_SHADE, "rim": False},
        {"path": "M 300 792 L 306 792 L 305 836 L 299 836 Z", "color": SKIRT_SHADE, "rim": False},
        {"path": "M 348 792 L 354 792 L 354 838 L 348 838 Z", "color": SKIRT_SHADE, "rim": False},
        {"path": "M 392 788 L 398 788 L 400 836 L 394 836 Z", "color": SKIRT_SHADE, "rim": False},
    ],
    # near eye: the profile eye is a narrow ellipse
    "side_81e03d6a_a745_5f35_a2d9_a0191f428543": [
        ("M 400 306 C 410 288 432 284 444 296 C 454 308 454 336 444 350 "
         "C 432 362 410 356 402 340 C 396 328 396 316 400 306 Z", "#fffcf9", None),
    ],
    # iris
    "side_8666221d_4de6_56a6_9112_a0413bdc4654": [
        ("M 414 306 C 426 298 440 302 444 316 C 448 332 442 348 432 352 "
         "C 420 354 410 342 410 328 C 410 318 412 310 414 306 Z", "#8a4b4b", None),
        {"path": blob(431, 341, 9, 8), "color": "#c97b77", "rim": False},
        {"path": blob(433, 327, 6, 10), "color": "#572f3a", "rim": False},
        {"path": blob(424, 313, 4, 5), "color": "#fffdf9", "rim": False},
        {"path": blob(419, 325, 2, 2.5), "color": "#fffdf9", "rim": False},
    ],
    # lashes
    "side_0a1a77e8_ebd9_5c30_afa8_bdb96da6347e": [
        ("M 394 304 C 406 284 432 276 450 290 C 436 284 412 290 400 306 "
         "C 396 310 392 308 394 304 Z", OUTLINE, None),
    ],
    # brow
    "side_171e1d1c_6690_5806_99bf_272ef25297b5": [
        ("M 398 262 C 416 250 444 248 462 258 C 444 258 418 262 400 272 "
         "C 394 272 392 266 398 262 Z", OUTLINE, None),
    ],
    # mouth: a small profile mouth
    "side_6bb8e700_5650_5dbb_ad65_c9703ec2f4c4": [
        ("M 440 404 C 448 402 458 404 461 409 C 457 415 448 417 441 413 "
         "C 438 409 438 406 440 404 Z", "#c96a6a", None),
    ],
}


# The turnaround compiler drops parts that are hidden in the resting pose, so
# the alternate layers need a side version too. Their art is reused and moved
# to where that feature sits in profile.
ALTERNATES = {
    "closed-l": (420, 325), "closed-r": (424, 320), "mouth": (452, 408),
    "mouth-closed": (452, 408),
    "wave-ring": (305, 725), "wave-middle": (305, 725), "wave-index": (305, 725),
    "wave-thumb": (305, 725), "wave-palm": (305, 725),
    "point-hand": (305, 725), "relaxed-hand": (305, 725),
    "bliss": None, "twinkle": None, "happy-l": None, "happy-r": None, "sweat": None,
}

# Alternates whose front shape does not read in profile get side art of their
# own: the wide resting smile becomes a short line at the lips.
ALT_ART = {
    "mouth-closed": [("M 449 407 C 454 411 460 411 465 408", "#7f3c44", 2.6)],
}


def translate(path, dx, dy):
    out = []
    toks = re.findall(r"[MLCQZ]|-?\d+(?:\.\d+)?", path)
    i = 0
    while i < len(toks):
        t = toks[i]
        if t in "MLCQZ":
            out.append(t)
            i += 1
            continue
        out.append(f"{float(toks[i])+dx:.1f} {float(toks[i+1])+dy:.1f}")
        i += 2
    return " ".join(out)


def bbox_center(paths):
    xs, ys = [], []
    for d in paths:
        nums = [float(v) for v in re.findall(r"-?\d+(?:\.\d+)?", d)]
        xs += nums[0::2]
        ys += nums[1::2]
    return (min(xs)+max(xs))/2, (min(ys)+max(ys))/2


def alternate_layers():
    """Side versions of the front layers that are hidden at rest."""
    front = json.load(open("../../examples/shell-notes/plan.json", encoding="utf-8"))
    by_mark = {}
    for layer in front["layers"]:
        for m in layer["marks"]:
            if isinstance(m, dict) and m.get("id"):
                by_mark[m["id"]] = m
    for mid, shape in front.get("shapes", {}).items():
        if isinstance(shape, dict) and shape.get("path") and mid not in by_mark:
            by_mark[mid] = {"id": mid, "path": shape["path"], "color": "#000000", "stage": "base"}
    part_layer = {}
    for mp in front["motion_parts"]:
        marks = mp.get("mark_ids", [])
        if marks:
            part_layer[mp["id"]] = marks
    name_by_part = {}
    for mp in front["motion_parts"]:
        marks = mp.get("mark_ids", [])
        if marks:
            name_by_part[marks[0].rsplit("-", 1)[0]] = mp["id"]
    out = {}
    for layer_name, target in ALTERNATES.items():
        pid = name_by_part.get(layer_name)
        if not pid:
            continue
        marks = [by_mark[m] for m in part_layer.get(pid, [])
                 if m in by_mark and isinstance(by_mark[m], dict) and by_mark[m].get("path")]
        if not marks:
            continue
        paths = [m["path"] for m in marks]
        cx, cy = bbox_center(paths)
        if target is None:
            dx, dy = 318.5 - 393.5, 0.0
        else:
            dx, dy = target[0] - cx, target[1] - cy
        entries = []
        for i, m in enumerate(marks):
            entry = {"id": f"side-{pid[:8]}-{i+1:02d}", "path": translate(m["path"], dx, dy),
                     "color": m.get("color", "#000000"), "stage": m.get("stage", "base")}
            if m.get("stroke"):
                entry["stroke"] = m["stroke"]
            entries.append(entry)
        out[layer_name] = (pid, entries)
        out[f"side_{pid.replace('-', '_')}"] = (pid, entries)
    return out


def main():
    alternates = alternate_layers()
    alt_pid_by_lid = {}
    for layer_name, (pid, entries) in list(alternates.items()):
        lid = f"side_{pid.replace('-', '_')}"
        if lid in LAYERS:
            continue
        art = ALT_ART.get(layer_name)
        LAYERS[lid] = art if art is not None else [(e["path"], e["color"], e.get("stroke")) for e in entries]
        alt_pid_by_lid[lid] = pid
        alternates[lid] = (layer_name, entries)

    layers, shapes, parts = [], {}, []
    for lid, marks in LAYERS.items():
        entries = []
        n = 0
        for mark in marks:
            # A mark may be a (path, colour, stroke) tuple or a dict, which can
            # turn the dark rim off for soft details such as blush and glints.
            if isinstance(mark, dict):
                path, color, stroke = mark["path"], mark["color"], mark.get("stroke")
                rim = mark.get("rim", True)
            else:
                path, color, stroke = mark
                rim = True
            if rim and color != OUTLINE and stroke is None:
                n += 1
                mid = f"{lid}-{n:02d}-rim"
                entries.append({"id": mid, "path": outline(path), "color": OUTLINE, "stage": "base"})
                shapes[mid] = {"path": outline(path)}
            n += 1
            mid = f"{lid}-{n:02d}"
            entry = {"id": mid, "path": path, "color": color, "stage": "base"}
            if stroke:
                entry["stroke"] = stroke
            entries.append(entry)
            # stroke-only marks stay out of the shapes index, which wants closed contours
            if stroke is None:
                shapes[mid] = {"path": path}
        display = alternates.get(lid, (None, None))[0] if lid in alternates else None
        layers.append({"id": lid, "name": display or lid, "marks": entries})
        parts.append({"id": str(uuid.uuid5(NS, f"dezirobroso/side/{lid}")),
                      "name": lid, "export_enabled": True,
                      "mark_ids": [e["id"] for e in entries]})
    # the guide owns the exact layer ids; match ours to its full ids by prefix
    try:
        guide = json.load(open("side-guide.json", encoding="utf-8"))
        exact = {q["suggested_id"] for q in guide["projected_parts"]}
    except Exception:
        exact = set()
    if exact:
        by_prefix = {}
        for q in guide["projected_parts"]:
            by_prefix.setdefault(q["source_id"][:8], []).append(q["suggested_id"])
        rename = {}
        for lid in list(LAYERS):
            if lid in exact:
                continue
            head = lid.split("_")[1] if lid.startswith("side_") else ""
            hits = by_prefix.get(head, [])
            if len(hits) == 1:
                rename[lid] = hits[0]
        if rename:
            layers = [{"id": rename.get(l["id"], l["id"]), "name": rename.get(l["id"], l["id"]),
                       "marks": l["marks"]} for l in layers]
            for old_id, new_id in rename.items():
                for mp in parts:
                    if mp["name"] == old_id:
                        mp["name"] = new_id
    # The turnaround pairs parts by the role their name classifies to, so a side
    # part has to carry the same name as the front part it stands in for.
    front = json.load(open("../../examples/shell-notes/plan.json", encoding="utf-8"))
    front_name = {mp["id"]: mp.get("name", "") for mp in front["motion_parts"]}
    source_by_side = {}
    try:
        source_by_side = {q["suggested_id"]: q["source_id"] for q in guide["projected_parts"]}
    except Exception:
        pass
    for i, mp in enumerate(parts):
        src = source_by_side.get(mp["name"]) or alt_pid_by_lid.get(mp["name"])
        if not src and mp["name"].startswith("side_"):
            src = mp["name"][len("side_"):].replace("_", "-")
        if src and front_name.get(src):
            mp["name"] = front_name[src]
            layers[i]["name"] = front_name[src]
    plan = {
        "format": "dezirobroso-plan-p0b-v1",
        "canvas": [768, 1024],
        "brief": {"title": "拾贝手记 · 右侧", "prompt": "拾贝手记的右侧视图。"},
        "shapes": shapes,
        "layers": layers,
        "motion_parts": parts,
    }
    io.open("side/plan.json", "w", encoding="utf-8", newline="\n").write(
        json.dumps(plan, ensure_ascii=False, indent=1))
    print("side plan:", len(layers), "layers,", len(shapes), "marks")


if __name__ == "__main__":
    main()
