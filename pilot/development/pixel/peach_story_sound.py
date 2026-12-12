"""Original sound effects for the 拾春 recut, timed to the storyboard."""
from pathlib import Path
import wave

import numpy as np


RATE = 44100


def envelope(t, attack, decay):
    return np.minimum(1, t/attack) * np.exp(-t/decay)


def soundtrack(path: Path, durations, footsteps, *, seed_splash=3.94, wind_release=5.25, soil_set=5.55):
    rng = np.random.default_rng(304)
    cuts = np.concatenate(([0],np.cumsum(durations)))
    length = round(cuts[-1]*RATE)
    audio = np.zeros((length,2),dtype=np.float32)

    def time(duration):
        return np.arange(round(duration*RATE),dtype=np.float32)/RATE

    def air(t, rate):
        coordinate = t*rate
        left = coordinate.astype(np.int32)
        blend = coordinate-left
        blend = blend*blend*(3-2*blend)
        knots = rng.uniform(-1,1,size=left[-1]+2)
        return knots[left]*(1-blend)+knots[left+1]*blend

    def mix(at, signal, gain, pan=0):
        start = round(at*RATE)
        end = min(length,start+len(signal))
        if start >= end:
            return
        balance = np.sqrt([(1-pan)/2,(1+pan)/2])
        audio[start:end,:] += signal[:end-start,None]*(gain*balance)

    clock = time(cuts[-1])
    forest = .46*air(clock,155)+.18*air(clock,620)+.07*air(clock,1250)
    forest *= .52+.13*np.sin(clock*1.6)+.06*np.sin(clock*2.8+.7)
    fade = np.clip(clock/.4,0,1)*np.clip((cuts[-1]-clock)/1.2,0,1)
    mix(0,forest*fade,.155,pan=-.19)
    mix(0,(.54*air(clock,275)+.10*air(clock,1100))*fade,.035,pan=.53)

    # A nearby creek takes over the stereo field through the two crossing shots.
    t = time(cuts[4]-cuts[1]+.6)
    stream = .67*air(t,320)+.18*air(t,950)+.055*air(t,2050)
    rush = np.clip(t/1.12,0,1)*np.clip((t[-1]-t)/1.35,0,1)
    mix(cuts[1]-.2,stream*rush*(.64+.13*np.sin(t*2.7)+.08*np.cos(t*4.4)),.135,.37)
    mix(cuts[1]-.2,air(t,510)*rush*(.43+.16*np.sin(t*2.1)),.047,-.46)

    for at,pan,shot in footsteps:
        t = time(.145)
        body = np.sin(2*np.pi*(103*t-260*t*t))
        grit = .65*air(t,1150)+.22*air(t,2200)
        strike = (.65*body+.47*grit)*envelope(t,.008,.034)
        gain = (.12 if shot in (1,3,5,6) else .073) * rng.uniform(.8,1.17)
        mix(at,strike,gain,pan*.62)

    gusts = {0:[5.42],1:[1.38,3.35],3:[2.42],5:[6.43],6:[1.03,2.58,4.3],7:[1.1]}
    for shot,times in gusts.items():
        for cue in times:
            t = time(1.31)
            noise=.60*air(t,310)+.25*air(t,730)+.075*air(t,1350)
            signal=noise*np.exp(-((t-.58)/.25)**2)
            mix(cuts[shot]+cue-.53,signal,.195 if shot==6 else .15,.34)

    def splash(at, pan, volume):
        for i in range(4):
            t = time(.32+i*.06)
            freq = 420 + 120*i
            note = np.sin(2*np.pi*(freq*t-290*t*t))
            signal = (.54*air(t,2100)+.25*air(t,3550)+.14*note)*envelope(t,.010,.064)
            mix(at+i*.043,signal,volume/(1+i*.19),pan)

    splash(cuts[1]+seed_splash,.47,.18)
    splash(cuts[3]+2.24,-.06,.25)
    splash(cuts[3]+3.84,.38,.29)

    def bell(at, pitch, gain, pan):
        t=time(1.7)
        body=np.sin(2*np.pi*pitch*t)+.17*np.sin(2*np.pi*pitch*2.006*t)*np.exp(-t*4)
        body+=.038*np.sin(2*np.pi*pitch*3.17*t)*np.exp(-t*6)
        signal=body*envelope(t,.052,.42)
        mix(at,signal,gain*.83,pan)
        mix(at+.105,signal,gain*.14,-pan*.6)

    for at,pitch,gain,pan in ((cuts[0]+wind_release,659,.054,.12),(cuts[3]+3.88,784,.082,.36),
                              (cuts[5]+soil_set,587,.035,.28),(cuts[6]+6.02,523,.092,.01),
                              (cuts[6]+6.29,659,.074,.30),(cuts[6]+6.77,880,.065,-.17),
                              (cuts[7]+.84,784,.067,.14),(cuts[7]+1.26,988,.054,.42),
                              (cuts[7]+2.06,1047,.041,-.17),(cuts[7]+10.37,659,.04,.16)):
        bell(at,pitch,gain,pan)

    audio *= min(1.95,.65/max(.03,float(np.max(np.abs(audio)))))
    data=np.rint(np.clip(audio,-1,1)*32767).astype("<i2")
    with wave.open(str(path),"wb") as out:
        out.setnchannels(2)
        out.setsampwidth(2)
        out.setframerate(RATE)
        out.writeframes(data.tobytes())
