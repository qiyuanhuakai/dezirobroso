// nijilive lives on one graphics thread in a dedicated child process.
// Used on-demand ONLY for models requiring nijilive-ext features.
// Input: byte count + INP, then repeated DZI6 requests with parameter UUIDs,
// optional live per-part vertex deformation overrides, node transform/zSort overrides,
// and optional zero-conflict post-FX.
// Output: DZI6 protocol handshake and raw premultiplied RGBA8, top row first.
module app;
version (Windows) import core.sys.windows.windows;
import std.exception : enforce;
import std.math : abs, ceil, exp, isFinite, sqrt;
import std.algorithm.comparison : clamp, max, min;
import std.stdio : stderr, stdout;
import bindbc.opengl : loadOpenGL, glGetString, GL_VERSION, glGetError;
import nijilive;

version (Windows) {
    pragma(lib,"opengl32");
    pragma(lib,"user32");
    pragma(lib,"gdi32");
}

private double now;
private double clockSeconds(){return now;}

version (Windows) {
    bool receive(void[] dst, bool allowEnd=false){
        while(dst.length) {
            DWORD n;
            if(!ReadFile(GetStdHandle(STD_INPUT_HANDLE),dst.ptr,cast(uint)dst.length,&n,null) || !n) {
                if(allowEnd) return false;
                throw new Exception("incomplete nijilive request");
            }
            allowEnd=false;
            dst=dst[n..$];
        }
        return true;
    }

    void send(const(void)[] src){
        while(src.length) {
            DWORD n;
            enforce(WriteFile(GetStdHandle(STD_OUTPUT_HANDLE),src.ptr,cast(uint)src.length,&n,null) && n,"closed output");
            src=src[n..$];
        }
    }
}
version (linux) {
    import core.sys.posix.unistd : read, write;
    import core.stdc.errno : errno, EINTR;
    extern(C) {
        void* XOpenDisplay(const char*);
        int XDefaultScreen(void*);
        int XFree(void*);
        int XCloseDisplay(void*);
        void** glXChooseFBConfig(void*, int, const int*, int*);
        ulong glXCreatePbuffer(void*, void*, const int*);
        void glXDestroyPbuffer(void*, ulong);
        void* glXCreateNewContext(void*, void*, int, void*, int);
        int glXMakeContextCurrent(void*, ulong, ulong, void*);
        void glXDestroyContext(void*, void*);
    }
    bool receive(void[] dst, bool allowEnd=false) {
        while(dst.length) {
            auto n=read(0,dst.ptr,dst.length);
            if(n<0 && errno==EINTR) continue;
            if(n==0 && allowEnd) return false;
            enforce(n>0,"incomplete nijilive request");
            allowEnd=false;
            dst=dst[n..$];
        }
        return true;
    }
    void send(const(void)[] src) {
        while(src.length) {
            auto n=write(1,src.ptr,src.length);
            if(n<0 && errno==EINTR) continue;
            enforce(n>0,"closed output");
            src=src[n..$];
        }
    }
}

struct Frame {
    uint w,h;
    float x,y,scale,dt;
    uint flags,count;
}
struct Value { uint id; float x,y; }
struct DeformOverride { uint partUUID; float[] deltas; }
struct NodeOverride {
    uint uuid;
    uint mask;
    float[9] vals; // [tx, ty, tz, rx, ry, rz, sx, sy, zSort]
}
struct PostFXConfig {
    float lightDirX, lightDirY;
    float rimR, rimG, rimB, rimStrength, rimWidthPx;
    float bloomThreshold, bloomStrength, bloomRadiusPx;
    float fxaaStrength, reserved;
}
struct NodeSnapshot {
    Node node;
    Transform localTransform;
    float relZSort;
}
enum uint FLAG_DEFORM_OVERRIDES = 16;
enum uint FLAG_NODE_OVERRIDES = 32;
enum uint FLAG_POST_FX = 64;
enum uint FLAG_SKIP_READBACK = 128;
enum uint NODE_MASK_TRANS = 1;
enum uint NODE_MASK_ROT = 2;
enum uint NODE_MASK_SCALE = 4;
enum uint NODE_MASK_ZSORT = 8;

private float clamp01(float v) {
    if (v < 0.0f) return 0.0f;
    if (v > 1.0f) return 1.0f;
    return v;
}

private ubyte toByte(float v) {
    int iv = cast(int)(clamp01(v) * 255.0f + 0.5f);
    if (iv < 0) return 0;
    if (iv > 255) return 255;
    return cast(ubyte)iv;
}

private struct PostFXScratch {
    float[] rgba;
    float[] tmp;
    float[] blurA;
    float[] blurB;
    float[] kernel;

    void ensure(size_t pixelCount) {
        size_t need = pixelCount * 4;
        if (rgba.length != need) rgba.length = need;
        if (tmp.length != need) tmp.length = need;
        if (blurA.length != need) blurA.length = need;
        if (blurB.length != need) blurB.length = need;
    }
}

private void sampleBilinearRGBA(const(float)[] buf, int w, int h, float fx, float fy, out float r, out float g, out float b, out float a) {
    float cx = clamp(fx, 0.0f, cast(float)(w - 1));
    float cy = clamp(fy, 0.0f, cast(float)(h - 1));
    int x0 = cast(int)cx;
    int y0 = cast(int)cy;
    int x1 = min(x0 + 1, w - 1);
    int y1 = min(y0 + 1, h - 1);
    float tx = cx - x0;
    float ty = cy - y0;
    size_t i00 = (cast(size_t)y0 * w + x0) * 4;
    size_t i10 = (cast(size_t)y0 * w + x1) * 4;
    size_t i01 = (cast(size_t)y1 * w + x0) * 4;
    size_t i11 = (cast(size_t)y1 * w + x1) * 4;
    float w00 = (1.0f - tx) * (1.0f - ty);
    float w10 = tx * (1.0f - ty);
    float w01 = (1.0f - tx) * ty;
    float w11 = tx * ty;
    r = buf[i00] * w00 + buf[i10] * w10 + buf[i01] * w01 + buf[i11] * w11;
    g = buf[i00 + 1] * w00 + buf[i10 + 1] * w10 + buf[i01 + 1] * w01 + buf[i11 + 1] * w11;
    b = buf[i00 + 2] * w00 + buf[i10 + 2] * w10 + buf[i01 + 2] * w01 + buf[i11 + 2] * w11;
    a = buf[i00 + 3] * w00 + buf[i10 + 3] * w10 + buf[i01 + 3] * w01 + buf[i11 + 3] * w11;
}

private float premulLuma(float r, float g, float b) {
    return 0.299f * r + 0.587f * g + 0.114f * b;
}

private void applyPostFX(ubyte[] pixels, int w, int h, ref const(PostFXConfig) cfg, ref PostFXScratch scratch) {
    if (w <= 0 || h <= 0) return;
    bool doRim = cfg.rimStrength > 1e-5f && cfg.rimWidthPx > 1e-5f &&
        (cfg.lightDirX * cfg.lightDirX + cfg.lightDirY * cfg.lightDirY) > 1e-10f &&
        (cfg.rimR > 0.0f || cfg.rimG > 0.0f || cfg.rimB > 0.0f);
    bool doBloom = cfg.bloomStrength > 1e-5f && cfg.bloomRadiusPx > 1e-5f;
    bool doFXAA = cfg.fxaaStrength > 1e-5f;
    if (!doRim && !doBloom && !doFXAA) return;

    size_t count = cast(size_t)w * cast(size_t)h;
    scratch.ensure(count);
    auto rgba = scratch.rgba;
    auto tmp = scratch.tmp;
    enum float inv255 = 1.0f / 255.0f;

    foreach (i; 0..count) {
        size_t p = i * 4;
        rgba[p]     = pixels[p]     * inv255;
        rgba[p + 1] = pixels[p + 1] * inv255;
        rgba[p + 2] = pixels[p + 2] * inv255;
        rgba[p + 3] = pixels[p + 3] * inv255;
    }

    // 1. Outer-silhouette Rim Light ONLY (strictly non-darkening screen/additive lift).
    if (doRim) {
        float lLen = sqrt(cfg.lightDirX * cfg.lightDirX + cfg.lightDirY * cfg.lightDirY);
        float ldx = cfg.lightDirX / lLen;
        float ldy = cfg.lightDirY / lLen;
        float rimR = max(0.0f, cfg.rimR);
        float rimG = max(0.0f, cfg.rimG);
        float rimB = max(0.0f, cfg.rimB);
        float rimStrength = clamp(cfg.rimStrength, 0.0f, 4.0f);
        float widthPx = clamp(cfg.rimWidthPx, 0.5f, 8.0f);
        int rad = cast(int)ceil(widthPx);
        float maxDist = widthPx + 0.5f;

        tmp[] = rgba[];
        foreach (y; 0..h) {
            foreach (x; 0..w) {
                size_t idx = (cast(size_t)y * w + x) * 4;
                float a = rgba[idx + 3];
                if (a <= 0.02f) continue;

                float nx = 0.0f, ny = 0.0f, edgeMask = 0.0f;
                for (int dy = -rad; dy <= rad; dy++) {
                    int nyPos = y + dy;
                    for (int dx = -rad; dx <= rad; dx++) {
                        if (dx == 0 && dy == 0) continue;
                        float dist = sqrt(cast(float)(dx * dx + dy * dy));
                        if (dist > maxDist) continue;
                        float na = 0.0f;
                        int nxPos = x + dx;
                        if (nxPos >= 0 && nxPos < w && nyPos >= 0 && nyPos < h) {
                            na = rgba[(cast(size_t)nyPos * w + nxPos) * 4 + 3];
                        }
                        float transp = 1.0f - na;
                        if (transp <= 0.01f) continue;
                        float falloff = clamp01(1.0f - (dist - 0.5f) / widthPx);
                        float wt = falloff * transp;
                        if (wt > edgeMask) edgeMask = wt;
                        nx += (dx / dist) * wt;
                        ny += (dy / dist) * wt;
                    }
                }
                if (edgeMask <= 1e-4f) continue;
                float nLen = sqrt(nx * nx + ny * ny);
                if (nLen <= 1e-5f) continue;
                float ndotl = (nx * ldx + ny * ldy) / nLen;
                if (ndotl <= 0.0f) continue;

                float rim = edgeMask * ndotl * rimStrength * a;
                float r = rgba[idx], g = rgba[idx + 1], b = rgba[idx + 2];
                float invA = 1.0f / a;
                float liftR = rim * rimR * (1.0f - 0.5f * clamp01(r * invA));
                float liftG = rim * rimG * (1.0f - 0.5f * clamp01(g * invA));
                float liftB = rim * rimB * (1.0f - 0.5f * clamp01(b * invA));
                float nr = min(a, r + liftR);
                float ng = min(a, g + liftG);
                float nb = min(a, b + liftB);
                tmp[idx]     = nr;
                tmp[idx + 1] = ng;
                tmp[idx + 2] = nb;
                if (nr != r || ng != g || nb != b) {
                    pixels[idx]     = toByte(nr);
                    pixels[idx + 1] = toByte(ng);
                    pixels[idx + 2] = toByte(nb);
                }
            }
        }
        rgba[] = tmp[];
    }

    // 2. High-Threshold Bloom (extract luminance > bloomThreshold, separable Gaussian blur, additive).
    if (doBloom) {
        float thresh = clamp(cfg.bloomThreshold, 0.0f, 1.0f);
        float invRange = 1.0f / max(1.0f - thresh, 1e-4f);
        float strength = clamp(cfg.bloomStrength, 0.0f, 4.0f);
        float radF = clamp(cfg.bloomRadiusPx, 1.0f, 16.0f);
        int rad = cast(int)ceil(radF);
        float sigma = max(radF * 0.5f, 0.75f);
        float inv2Sig2 = 0.5f / (sigma * sigma);

        scratch.kernel.length = rad + 1;
        float kSum = 1.0f;
        scratch.kernel[0] = 1.0f;
        foreach (k; 1..rad + 1) {
            float kv = exp(-(cast(float)(k * k)) * inv2Sig2);
            scratch.kernel[k] = kv;
            kSum += 2.0f * kv;
        }
        float invKSum = 1.0f / kSum;
        foreach (ref kv; scratch.kernel) kv *= invKSum;

        auto blurA = scratch.blurA;
        auto blurB = scratch.blurB;
        bool anyBright = false;
        foreach (i; 0..count) {
            size_t p = i * 4;
            float a = rgba[p + 3];
            if (a <= 0.02f) {
                blurA[p] = 0; blurA[p + 1] = 0; blurA[p + 2] = 0; blurA[p + 3] = 0;
                continue;
            }
            float invA = 1.0f / a;
            float sr = clamp01(rgba[p] * invA);
            float sg = clamp01(rgba[p + 1] * invA);
            float sb = clamp01(rgba[p + 2] * invA);
            float lum = 0.2126f * sr + 0.7152f * sg + 0.0722f * sb;
            if (lum <= thresh) {
                blurA[p] = 0; blurA[p + 1] = 0; blurA[p + 2] = 0; blurA[p + 3] = 0;
                continue;
            }
            anyBright = true;
            float excess = (lum - thresh) * invRange;
            blurA[p]     = rgba[p]     * excess;
            blurA[p + 1] = rgba[p + 1] * excess;
            blurA[p + 2] = rgba[p + 2] * excess;
            blurA[p + 3] = a * excess;
        }

        if (anyBright) {
            auto ker = scratch.kernel;
            // Horizontal pass.
            foreach (y; 0..h) {
                size_t row = cast(size_t)y * w;
                foreach (x; 0..w) {
                    size_t dst = (row + x) * 4;
                    float wt = ker[0];
                    float br = blurA[dst] * wt;
                    float bg = blurA[dst + 1] * wt;
                    float bb = blurA[dst + 2] * wt;
                    float ba = blurA[dst + 3] * wt;
                    foreach (k; 1..rad + 1) {
                        float wk = ker[k];
                        int xl = x - k; if (xl < 0) xl = 0;
                        int xr = x + k; if (xr >= w) xr = w - 1;
                        size_t il = (row + xl) * 4;
                        size_t ir = (row + xr) * 4;
                        br += (blurA[il]     + blurA[ir])     * wk;
                        bg += (blurA[il + 1] + blurA[ir + 1]) * wk;
                        bb += (blurA[il + 2] + blurA[ir + 2]) * wk;
                        ba += (blurA[il + 3] + blurA[ir + 3]) * wk;
                    }
                    blurB[dst] = br; blurB[dst + 1] = bg; blurB[dst + 2] = bb; blurB[dst + 3] = ba;
                }
            }
            // Vertical pass + additive composite.
            foreach (y; 0..h) {
                foreach (x; 0..w) {
                    size_t dst = (cast(size_t)y * w + x) * 4;
                    float wt = ker[0];
                    float br = blurB[dst] * wt;
                    float bg = blurB[dst + 1] * wt;
                    float bb = blurB[dst + 2] * wt;
                    float ba = blurB[dst + 3] * wt;
                    foreach (k; 1..rad + 1) {
                        float wk = ker[k];
                        int yt = y - k; if (yt < 0) yt = 0;
                        int yb = y + k; if (yb >= h) yb = h - 1;
                        size_t it = (cast(size_t)yt * w + x) * 4;
                        size_t ib = (cast(size_t)yb * w + x) * 4;
                        br += (blurB[it]     + blurB[ib])     * wk;
                        bg += (blurB[it + 1] + blurB[ib + 1]) * wk;
                        bb += (blurB[it + 2] + blurB[ib + 2]) * wk;
                        ba += (blurB[it + 3] + blurB[ib + 3]) * wk;
                    }
                    float ar = br * strength;
                    float ag = bg * strength;
                    float ab = bb * strength;
                    if (ar <= 1e-5f && ag <= 1e-5f && ab <= 1e-5f) continue;
                    float nr = clamp01(rgba[dst]     + ar);
                    float ng = clamp01(rgba[dst + 1] + ag);
                    float nb = clamp01(rgba[dst + 2] + ab);
                    float na = clamp01(max(rgba[dst + 3], max(nr, max(ng, nb))));
                    rgba[dst] = nr; rgba[dst + 1] = ng; rgba[dst + 2] = nb; rgba[dst + 3] = na;
                    pixels[dst]     = toByte(nr);
                    pixels[dst + 1] = toByte(ng);
                    pixels[dst + 2] = toByte(nb);
                    pixels[dst + 3] = toByte(na);
                }
            }
        }
    }

    // 3. Premultiplied-Alpha FXAA (when fxaaStrength > 0; exact no-op when 0).
    if (doFXAA && w >= 3 && h >= 3) {
        float fxaaAmt = clamp01(cfg.fxaaStrength);
        foreach (y; 1..h - 1) {
            foreach (x; 1..w - 1) {
                size_t iC  = (cast(size_t)y * w + x) * 4;
                size_t iN  = (cast(size_t)(y - 1) * w + x) * 4;
                size_t iS  = (cast(size_t)(y + 1) * w + x) * 4;
                size_t iW  = iC - 4;
                size_t iE  = iC + 4;
                size_t iNW = iN - 4;
                size_t iNE = iN + 4;
                size_t iSW = iS - 4;
                size_t iSE = iS + 4;

                float lC  = premulLuma(rgba[iC],  rgba[iC + 1],  rgba[iC + 2]);
                float lN  = premulLuma(rgba[iN],  rgba[iN + 1],  rgba[iN + 2]);
                float lS  = premulLuma(rgba[iS],  rgba[iS + 1],  rgba[iS + 2]);
                float lW  = premulLuma(rgba[iW],  rgba[iW + 1],  rgba[iW + 2]);
                float lE  = premulLuma(rgba[iE],  rgba[iE + 1],  rgba[iE + 2]);
                float lNW = premulLuma(rgba[iNW], rgba[iNW + 1], rgba[iNW + 2]);
                float lNE = premulLuma(rgba[iNE], rgba[iNE + 1], rgba[iNE + 2]);
                float lSW = premulLuma(rgba[iSW], rgba[iSW + 1], rgba[iSW + 2]);
                float lSE = premulLuma(rgba[iSE], rgba[iSE + 1], rgba[iSE + 2]);

                float aC  = rgba[iC + 3];
                float aN  = rgba[iN + 3];
                float aS  = rgba[iS + 3];
                float aW  = rgba[iW + 3];
                float aE  = rgba[iE + 3];
                float aNW = rgba[iNW + 3];
                float aNE = rgba[iNE + 3];
                float aSW = rgba[iSW + 3];
                float aSE = rgba[iSE + 3];

                float lMin = min(lC, min(min(lN, lS), min(lW, lE)));
                float lMax = max(lC, max(max(lN, lS), max(lW, lE)));
                float lRange = lMax - lMin;
                float aMin = min(aC, min(min(aN, aS), min(aW, aE)));
                float aMax = max(aC, max(max(aN, aS), max(aW, aE)));
                float aRange = aMax - aMin;
                if (lRange < max(0.0312f, lMax * 0.125f) && aRange < 0.0625f) continue;

                float dx, dy, dirReduce;
                if (lRange >= aRange) {
                    dx = -((lNW + lNE) - (lSW + lSE));
                    dy =  ((lNW + lSW) - (lNE + lSE));
                    dirReduce = max((lNW + lNE + lSW + lSE) * 0.03125f, 1.0f / 128.0f);
                } else {
                    dx = -((aNW + aNE) - (aSW + aSE));
                    dy =  ((aNW + aSW) - (aNE + aSE));
                    dirReduce = max((aNW + aNE + aSW + aSE) * 0.03125f, 1.0f / 128.0f);
                }
                float rcpDirMin = 1.0f / (min(abs(dx), abs(dy)) + dirReduce);
                dx = clamp(dx * rcpDirMin, -4.0f, 4.0f);
                dy = clamp(dy * rcpDirMin, -4.0f, 4.0f);

                float r1, g1, b1, a1, r2, g2, b2, a2;
                float fx = cast(float)x, fy = cast(float)y;
                sampleBilinearRGBA(rgba, w, h, fx + dx * (-1.0f / 6.0f), fy + dy * (-1.0f / 6.0f), r1, g1, b1, a1);
                sampleBilinearRGBA(rgba, w, h, fx + dx * ( 1.0f / 6.0f), fy + dy * ( 1.0f / 6.0f), r2, g2, b2, a2);
                float rA = 0.5f * (r1 + r2);
                float gA = 0.5f * (g1 + g2);
                float bA = 0.5f * (b1 + b2);
                float aA = 0.5f * (a1 + a2);

                float r3, g3, b3, a3, r4, g4, b4, a4;
                sampleBilinearRGBA(rgba, w, h, fx + dx * (-0.5f), fy + dy * (-0.5f), r3, g3, b3, a3);
                sampleBilinearRGBA(rgba, w, h, fx + dx * ( 0.5f), fy + dy * ( 0.5f), r4, g4, b4, a4);
                float rB = 0.5f * rA + 0.25f * (r3 + r4);
                float gB = 0.5f * gA + 0.25f * (g3 + g4);
                float bB = 0.5f * bA + 0.25f * (b3 + b4);
                float aB = 0.5f * aA + 0.25f * (a3 + a4);

                float lB = premulLuma(rB, gB, bB);
                float chosenR, chosenG, chosenB, chosenA;
                if (lB < lMin || lB > lMax || aB < aMin || aB > aMax) {
                    chosenR = rA; chosenG = gA; chosenB = bA; chosenA = aA;
                } else {
                    chosenR = rB; chosenG = gB; chosenB = bB; chosenA = aB;
                }

                float outA = clamp01(aC + (chosenA - aC) * fxaaAmt);
                float outR = clamp(rgba[iC]     + (chosenR - rgba[iC])     * fxaaAmt, 0.0f, outA);
                float outG = clamp(rgba[iC + 1] + (chosenG - rgba[iC + 1]) * fxaaAmt, 0.0f, outA);
                float outB = clamp(rgba[iC + 2] + (chosenB - rgba[iC + 2]) * fxaaAmt, 0.0f, outA);
                pixels[iC]     = toByte(outR);
                pixels[iC + 1] = toByte(outG);
                pixels[iC + 2] = toByte(outB);
                pixels[iC + 3] = toByte(outA);
            }
        }
    }
}

void run(){
    uint[1] size;
    receive(size[]);
    enforce(size[0]>12 && size[0]<=512*1024*1024,"invalid INP size");
    auto data=new ubyte[size[0]];
    receive(data);
    version (Windows) {
        auto win=CreateWindowExW(0,"STATIC"w.ptr,null,WS_POPUP,0,0,8,8,null,null,GetModuleHandleW(null),null);
        enforce(win !is null,"WGL window failed");
        scope(exit) DestroyWindow(win);
        auto dc=GetDC(win);
        scope(exit) ReleaseDC(win,dc);
        PIXELFORMATDESCRIPTOR fmt;
        fmt.nSize=fmt.sizeof;
        fmt.nVersion=1;
        fmt.dwFlags=PFD_DRAW_TO_WINDOW | PFD_SUPPORT_OPENGL | PFD_DOUBLEBUFFER;
        fmt.iPixelType=PFD_TYPE_RGBA;
        fmt.cColorBits=32;
        fmt.cStencilBits=8;
        auto format=ChoosePixelFormat(dc,&fmt);
        enforce(format && SetPixelFormat(dc,format,&fmt),"WGL pixel format unavailable");
        auto gl=wglCreateContext(dc);
        enforce(gl !is null && wglMakeCurrent(dc,gl),"OpenGL context unavailable");
        scope(exit){wglMakeCurrent(null,null);wglDeleteContext(gl);}
    }
    version (linux) {
        auto display=XOpenDisplay(null);
        enforce(display !is null,"X11 display unavailable");
        scope(exit) XCloseDisplay(display);
        enum GLX_DRAWABLE_TYPE=0x8010, GLX_PBUFFER_BIT=4, GLX_RENDER_TYPE=0x8011,
            GLX_RGBA_BIT=1, GLX_STENCIL_SIZE=13, GLX_RGBA_TYPE=0x8014,
            GLX_PBUFFER_WIDTH=0x8041, GLX_PBUFFER_HEIGHT=0x8040;
        int[] attrs=[GLX_DRAWABLE_TYPE,GLX_PBUFFER_BIT,GLX_RENDER_TYPE,GLX_RGBA_BIT,GLX_STENCIL_SIZE,8,0];
        int count;
        auto configs=glXChooseFBConfig(display,XDefaultScreen(display),attrs.ptr,&count);
        enforce(configs !is null && count>0,"missing GLX RGBA pbuffer configuration");
        scope(exit) XFree(configs);
        int[] sizeAttrs=[GLX_PBUFFER_WIDTH,8,GLX_PBUFFER_HEIGHT,8,0];
        auto buffer=glXCreatePbuffer(display,configs[0],sizeAttrs.ptr);
        enforce(buffer!=0,"GLX pbuffer unavailable");
        scope(exit) glXDestroyPbuffer(display,buffer);
        auto gl=glXCreateNewContext(display,configs[0],GLX_RGBA_TYPE,null,1);
        enforce(gl !is null && glXMakeContextCurrent(display,buffer,buffer,gl),"GLX context unavailable");
        scope(exit) {
            glXMakeContextCurrent(display,0,0,null);
            glXDestroyContext(display,gl);
        }
    }
    auto support=loadOpenGL();
    stderr.writeln("nijilive / ",support);
    inInit(&clockSeconds);
    inSetClearColor(0,0,0,0);
    auto puppet=inLoadINPPuppet(data);
    enforce(puppet !is null,"unable to open model");
    Parameter[uint] params;
    foreach(p; puppet.parameters)params[p.uuid]=p;
    inSetUpdateBounds(true);
    puppet.update();
    auto b=puppet.root.getCombinedBounds!(true)();
    inSetUpdateBounds(false);
    float[4] bounds=[b.x,b.y,b.z,b.w];
    send("DZI7");
    auto parts=puppet.getAllParts();
    Part[uint] partsById;
    foreach(part; parts) partsById[part.uuid]=part;
    Node[uint] nodesById;
    foreach(node; puppet.findNodesType!Node(puppet.root)) nodesById[node.uuid]=node;
    float[] coords;
    send(bounds[]);
    ubyte[] pixels;
    int width,height;
    Value[] values;
    DeformOverride[] overrides;
    NodeOverride[] nodeOverrides;
    NodeSnapshot[] nodeSnapshots;
    PostFXConfig postFX;
    PostFXScratch fxScratch;
    Frame[1] packet;
    while(receive(packet[],true)){
        auto f=packet[0];
        enforce(f.w>0 && f.h>0 && f.w<=4096 && f.h<=4096 && f.count<=65536,"invalid frame");
        // Read back the actual evaluated SDK mesh following a render.
        // No time update, driver reset or extra draw is allowed here.
        if(f.flags==8) {
            enforce(width>0 && f.w==width && f.h==height && !f.count,"no frame for geometry probe");
            uint[1] partCount=[cast(uint)parts.length];
            send(partCount[]);
            foreach(part; parts) {
                uint[2] meta=[part.uuid,cast(uint)part.vertices.length];
                send(meta[]);
                coords.length=part.vertices.length*2;
                foreach(i; 0..part.vertices.length){
                    auto v=part.vertices[i];
                    auto d=part.deformation[i];
                    coords[2*i]=v.x+d.x;
                    coords[2*i+1]=v.y+d.y;
                }
                send(coords);
            }
            continue;
        }
        // Probe the last displayed pose without advancing parameters, time
        // or physics. Root parts are already in back-to-front draw order.
        if(f.flags==4) {
            import bindbc.opengl : glGetIntegerv, glBindFramebuffer, glReadPixels,
                GL_DRAW_FRAMEBUFFER_BINDING, GL_READ_FRAMEBUFFER, GL_RGBA, GL_UNSIGNED_BYTE,
                glEnable, glDisable, glScissor, GL_SCISSOR_TEST;
            enforce(width==f.w && height==f.h && !f.count && f.x>=0 && f.x<width && f.y>=0 && f.y<height,"invalid pick");
            int x=cast(int)f.x, y=height-1-cast(int)f.y;
            uint[1] hit;
            glEnable(GL_SCISSOR_TEST);
            glScissor(x,y,1,1);
            foreach_reverse(part; puppet.getRootParts()) {
                if(!part.renderEnabled) continue;
                inBeginScene();
                part.drawOne();
                int fb;
                glGetIntegerv(GL_DRAW_FRAMEBUFFER_BINDING,&fb);
                glBindFramebuffer(GL_READ_FRAMEBUFFER,fb);
                ubyte[4] pixel;
                glReadPixels(x,y,1,1,GL_RGBA,GL_UNSIGNED_BYTE,pixel.ptr);
                inEndScene();
                if(pixel[3]>=16) { hit[0]=part.uuid; break; }
            }
            glDisable(GL_SCISSOR_TEST);
            send(hit[]);
            continue;
        }
        if(width!=f.w || height!=f.h){
            width=f.w; height=f.h;
            inSetViewport(width,height);
            pixels=new ubyte[inViewportDataLength()];
        }
        values.length=f.count;
        receive(values);
        overrides.length=0;
        if(f.flags & FLAG_DEFORM_OVERRIDES) {
            uint[1] ovCount;
            receive(ovCount[]);
            enforce(ovCount[0]<=65536,"too many deform overrides");
            overrides.length=ovCount[0];
            foreach(k; 0..ovCount[0]) {
                uint[2] ovMeta;
                receive(ovMeta[]);
                auto partPtr=ovMeta[0] in partsById;
                enforce(partPtr !is null,"unknown override part");
                auto vertCount=ovMeta[1];
                enforce(vertCount==(*partPtr).vertices.length,"override vertex count mismatch");
                overrides[k].partUUID=ovMeta[0];
                overrides[k].deltas.length=vertCount*2;
                if(vertCount>0) {
                    receive(overrides[k].deltas);
                }
            }
        }
        nodeOverrides.length=0;
        if(f.flags & FLAG_NODE_OVERRIDES) {
            uint[1] novCount;
            receive(novCount[]);
            enforce(novCount[0]<=65536,"too many node overrides");
            nodeOverrides.length=novCount[0];
            foreach(k; 0..novCount[0]) {
                uint[2] nMeta;
                receive(nMeta[]);
                auto nodePtr=nMeta[0] in nodesById;
                enforce(nodePtr !is null,"unknown override node");
                nodeOverrides[k].uuid=nMeta[0];
                nodeOverrides[k].mask=nMeta[1];
                receive(nodeOverrides[k].vals[]);
                foreach(fv; nodeOverrides[k].vals) {
                    enforce(isFinite(fv),"non-finite node override value");
                }
            }
        }
        bool hasPostFX=(f.flags & FLAG_POST_FX)!=0;
        if(hasPostFX) {
            float[12] fxVals;
            receive(fxVals[]);
            foreach(fv; fxVals) {
                enforce(isFinite(fv),"non-finite post-FX value");
            }
            postFX.lightDirX=fxVals[0];
            postFX.lightDirY=fxVals[1];
            postFX.rimR=fxVals[2];
            postFX.rimG=fxVals[3];
            postFX.rimB=fxVals[4];
            postFX.rimStrength=fxVals[5];
            postFX.rimWidthPx=fxVals[6];
            postFX.bloomThreshold=fxVals[7];
            postFX.bloomStrength=fxVals[8];
            postFX.bloomRadiusPx=fxVals[9];
            postFX.fxaaStrength=fxVals[10];
            postFX.reserved=fxVals[11];
        }
        auto camera=inGetCamera();
        camera.scale=vec2(f.scale);
        camera.position=vec2(-f.x,-f.y);
        puppet.enableDrivers=(f.flags & 1)!=0;
        foreach(p; puppet.parameters) p.value=p.defaults;
        foreach(v;values) {
            auto p=v.id in params;
            enforce(p !is null,"unknown parameter");
            (*p).value=vec2(v.x,v.y);
        }
        if(f.flags & 2) puppet.resetDrivers();
        nodeSnapshots.length=0;
        if(nodeOverrides.length>0) {
            nodeSnapshots.length=nodeOverrides.length;
            foreach(i, ref nov; nodeOverrides) {
                auto n=nodesById[nov.uuid];
                nodeSnapshots[i]=NodeSnapshot(n,n.localTransform,n.relZSort());
                if(nov.mask & NODE_MASK_TRANS) {
                    n.localTransform.translation=vec3(nov.vals[0],nov.vals[1],nov.vals[2]);
                }
                if(nov.mask & NODE_MASK_ROT) {
                    n.localTransform.rotation=vec3(nov.vals[3],nov.vals[4],nov.vals[5]);
                }
                if(nov.mask & NODE_MASK_SCALE) {
                    n.localTransform.scale=vec2(nov.vals[6],nov.vals[7]);
                }
                if(nov.mask & NODE_MASK_ZSORT) {
                    n.zSort=nov.vals[8];
                }
                if(nov.mask & (NODE_MASK_TRANS | NODE_MASK_ROT | NODE_MASK_SCALE)) {
                    n.localTransform.update();
                    n.transformChanged();
                }
            }
        }
        scope(exit) {
            foreach_reverse(ref snap; nodeSnapshots) {
                snap.node.localTransform=snap.localTransform;
                snap.node.localTransform.update();
                snap.node.zSort=snap.relZSort;
                snap.node.transformChanged();
            }
        }
        now+=f.dt;
        inUpdate();
        puppet.update();
        if(f.flags & FLAG_DEFORM_OVERRIDES) {
            foreach(ref ov; overrides) {
                auto part=partsById[ov.partUUID];
                foreach(i; 0..part.vertices.length) {
                    part.deformation[i].x+=ov.deltas[2*i];
                    part.deformation[i].y+=ov.deltas[2*i+1];
                }
                part.refreshDeform();
            }
        }
        if(f.flags & FLAG_SKIP_READBACK) {
            uint[1] ack = [0x4B434153]; // "SACK"
            send(ack[]);
            continue;
        }
        inBeginScene();
        puppet.draw();
        inEndScene();
        inDumpViewport(pixels);
        if(hasPostFX) {
            applyPostFX(pixels,width,height,postFX,fxScratch);
        }
        send(pixels);
    }
}

int main(){
    stdout=stderr;
    try { run();return 0; }
    catch(Throwable ex){stderr.writeln(ex);return 1;}
}
