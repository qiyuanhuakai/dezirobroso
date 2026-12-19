// nijilive lives on one graphics thread in a dedicated child process.
// Used on-demand ONLY for models requiring nijilive-ext features.
// Input: byte count + INP, then repeated DZI5 requests with parameter UUIDs
// and optional live per-part vertex deformation overrides.
// Output: DZI5 protocol handshake and raw premultiplied RGBA8, top row first.
module app;
version (Windows) import core.sys.windows.windows;
import std.exception : enforce;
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
enum uint FLAG_DEFORM_OVERRIDES = 16;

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
    send("DZI5");
    auto parts=puppet.getAllParts();
    Part[uint] partsById;
    foreach(part; parts) partsById[part.uuid]=part;
    float[] coords;
    send(bounds[]);
    ubyte[] pixels;
    int width,height;
    Value[] values;
    DeformOverride[] overrides;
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
        inBeginScene();
        puppet.draw();
        inEndScene();
        inDumpViewport(pixels);
        send(pixels);
    }
}

int main(){
    stdout=stderr;
    try { run();return 0; }
    catch(Throwable ex){stderr.writeln(ex);return 1;}
}
