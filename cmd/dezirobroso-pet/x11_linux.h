// Xlib is called only on the host's locked OS thread. The image is owned by
// Xlib, and no Go memory is retained after a frame has been presented.
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/Xatom.h>
#include <X11/extensions/shape.h>
#include <X11/extensions/Xrender.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <poll.h>

typedef struct {
    Display *d;
    Window root, w;
    XVisualInfo vi;
    Colormap cmap;
    XImage *img;
    GC gc;
    Atom close;
    unsigned char *mask;
    int height,width,composited;
    int x,y,held,moved,dx,dy;
    int pointerX,pointerY;
} PetWindow;

static void pet_close(PetWindow *p) {
    if (!p) return;
    if (p->img) XDestroyImage(p->img);
    free(p->mask);
    if (p->gc) XFreeGC(p->d,p->gc);
    if (p->w) XDestroyWindow(p->d,p->w);
    if (p->cmap) XFreeColormap(p->d,p->cmap);
    if (p->d) XCloseDisplay(p->d);
    free(p);
}
static int pet_size(PetWindow *p,int h) {
    int w=h*9/10;
    XImage *img=XCreateImage(p->d,p->vi.visual,32,ZPixmap,0,NULL,w,h,32,0);
    if (!img) return 0;
    img->data=calloc(h,img->bytes_per_line);
    unsigned char *mask=calloc(h,(w+7)/8);
    if (!img->data || !mask || img->bits_per_pixel!=32 || img->byte_order!=LSBFirst) {
        XDestroyImage(img); free(mask);return 0;
    }
    if (p->img) XDestroyImage(p->img);
    free(p->mask);
    p->mask=mask;p->img=img;
    p->x+=(p->width-w)/2;p->y+=p->height-h;
    p->width=w;p->height=h;
    XMoveResizeWindow(p->d,p->w,p->x,p->y,w,h);
    return 1;
}
static PetWindow *pet_open(int h){
    PetWindow *p=calloc(1,sizeof(*p));
    if(!p)return NULL;
    Display *d=p->d=XOpenDisplay(NULL);
    if(!d){pet_close(p);return NULL;}
    int s=DefaultScreen(d),ev,err,major,minor;
    p->root=RootWindow(d,s);
    if(!XShapeQueryExtension(d,&ev,&err)||!XShapeQueryVersion(d,&major,&minor)||
       (major==1&&minor<1)||!XMatchVisualInfo(d,s,32,TrueColor,&p->vi)){
        pet_close(p);return NULL;
    }
    XRenderPictFormat *fmt=XRenderFindVisualFormat(d,p->vi.visual);
    if(!fmt||fmt->type!=PictTypeDirect||!fmt->direct.alphaMask||fmt->direct.alpha!=24||
       fmt->direct.red!=16||fmt->direct.green!=8||fmt->direct.blue!=0){
        pet_close(p);return NULL;
    }
    char atom[64];
    snprintf(atom,sizeof(atom),"_NET_WM_CM_S%d",s);
    p->composited=XGetSelectionOwner(d,XInternAtom(d,atom,False))!=None;
    p->cmap=XCreateColormap(d,p->root,p->vi.visual,AllocNone);
    XSetWindowAttributes a={0};
    a.colormap=p->cmap;
    a.event_mask=ButtonPressMask|ButtonReleaseMask|PointerMotionMask|StructureNotifyMask|ExposureMask;
    p->w=XCreateWindow(d,p->root,0,0,1,1,0,32,InputOutput,p->vi.visual,
                      CWBackPixel|CWBorderPixel|CWColormap|CWEventMask,&a);
    XStoreName(d,p->w,"Dezirobroso Pet");
    p->close=XInternAtom(d,"WM_DELETE_WINDOW",False);
    XSetWMProtocols(d,p->w,&p->close,1);
    Atom above=XInternAtom(d,"_NET_WM_STATE_ABOVE",False);
    XChangeProperty(d,p->w,XInternAtom(d,"_NET_WM_STATE",False),XA_ATOM,32,PropModeReplace,(unsigned char*)&above,1);
    unsigned long hints[]={2,0,0,0,0};
    Atom motif=XInternAtom(d,"_MOTIF_WM_HINTS",False);
    XChangeProperty(d,p->w,motif,motif,32,PropModeReplace,(unsigned char*)hints,5);
    p->gc=XCreateGC(d,p->w,0,NULL);
    p->x=DisplayWidth(d,s)-h*9/20-32;p->y=DisplayHeight(d,s)-52;
    if(!pet_size(p,h)){pet_close(p);return NULL;}
    return p;
}
static void pet_blit(PetWindow *p, const unsigned char *rgba,int first){
    int stride=(p->width+7)/8;
    memset(p->mask,0,stride*p->height);
    for(int y=0;y<p->height;y++){
        uint32_t *dst=(uint32_t*)(p->img->data+y*p->img->bytes_per_line);
        for(int x=0;x<p->width;x++,rgba+=4){
            unsigned alpha=rgba[3];
            dst[x]=(alpha<<24)|(rgba[0]<<16)|(rgba[1]<<8)|rgba[2];
            if(alpha) p->mask[y*stride+x/8]|=(1u<<(x%8));
        }
    }
    Display *d=p->d;
    Pixmap b=XCreateBitmapFromData(d,p->w,(const char*)p->mask,p->width,p->height);
    XShapeCombineMask(d,p->w,ShapeInput,0,0,b,ShapeSet);
    if(!p->composited) XShapeCombineMask(d,p->w,ShapeBounding,0,0,b,ShapeSet);
    XFreePixmap(d,b);
    if(first) XMapRaised(d,p->w);
    XPutImage(d,p->w,p->gc,p->img,0,0,0,0,p->width,p->height);
    XFlush(d);
}
enum { PET_QUIT=1,PET_TAP=2,PET_REST=4,PET_GROW=8,PET_SHRINK=16 };
static int pet_events(PetWindow *p,int timeout){
    Display *d=p->d;
    if (!XPending(d)&&timeout>0){
        struct pollfd f={ConnectionNumber(d),POLLIN,0};poll(&f,1,timeout);
    }
    int flags=0;
    for(int limit=256;limit>0&&XPending(d);limit--){
        XEvent e;XNextEvent(d,&e);
        if(e.type==ClientMessage && (Atom)e.xclient.data.l[0]==p->close) flags|=PET_QUIT;
        if(e.type==ButtonPress){
            switch(e.xbutton.button){
            case Button1:p->held=1;p->moved=0;p->dx=e.xbutton.x;p->dy=e.xbutton.y;break;
            case Button2:flags|=PET_QUIT;break;
            case Button3:flags|=PET_REST;break;
            case Button4:flags|=PET_GROW;break;
            case Button5:flags|=PET_SHRINK;break;
            }
        }
        if(e.type==MotionNotify && p->held){
            int x=e.xmotion.x_root-p->dx,y=e.xmotion.y_root-p->dy;
            if(p->moved || abs(x-p->x)>4 || abs(y-p->y)>4){
                p->moved=1;p->x=x;p->y=y;XMoveWindow(d,p->w,x,y);
            }
        }
        if(e.type==ButtonRelease&&e.xbutton.button==Button1&&p->held){
            p->held=0;if(!p->moved)flags|=PET_TAP;
        }
    }
    Window root,child;int rx,ry;unsigned mask;
    if(XQueryPointer(d,p->w,&root,&child,&rx,&ry,&p->pointerX,&p->pointerY,&mask)){
        p->x=rx-p->pointerX;p->y=ry-p->pointerY;
    }
    return flags;
}