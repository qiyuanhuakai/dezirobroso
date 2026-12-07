// Test-only client for the private display created by check-pet-x11.sh.
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/extensions/XTest.h>
#include <X11/extensions/shape.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#define CHECK(c) do { if (!(c)) { fprintf(stderr,"failed line %d: %s\n",__LINE__,#c); exit(1); } } while(0)
static Display *d;
static Window root, pet;
static Window find(Window parent,int level) {
    if (level>4) return None;
    Window rootWin,parentWin,*children=NULL,found=None;unsigned n=0;
    if(!XQueryTree(d,parent,&rootWin,&parentWin,&children,&n)) return None;
    for(unsigned i=0;i<n&&!found;i++){
        char *title=NULL;
        if(XFetchName(d,children[i],&title)&&title&&!strcmp(title,"Dezirobroso Pet")) found=children[i];
        if(title)XFree(title);
        if(!found)found=find(children[i],level+1);
    }
    if(children)XFree(children);
    return found;
}
static XWindowAttributes geometry(void){
    XWindowAttributes a;
    CHECK(XGetWindowAttributes(d,pet,&a));
    Window child;
    CHECK(XTranslateCoordinates(d,pet,root,0,0,&a.x,&a.y,&child));
    return a;
}
static void pause_ms(int ms){ XSync(d,False); usleep(ms*1000); }
static void move(int x,int y){ CHECK(XTestFakeMotionEvent(d,DefaultScreen(d),x,y,CurrentTime));pause_ms(80); }
static void press(int button,int down){ CHECK(XTestFakeButtonEvent(d,button,down,CurrentTime));pause_ms(80); }
static void click(int button){press(button,1);press(button,0);}
static unsigned long fingerprint(XWindowAttributes a){
    XImage *im=XGetImage(d,pet,0,0,a.width,a.height,AllPlanes,ZPixmap);
    CHECK(im);
    unsigned long hash=1;
    for(int y=0;y<a.height;y+=3)for(int x=0;x<a.width;x+=3)hash=hash*33+XGetPixel(im,x,y);
    XDestroyImage(im);
    return hash;
}
int main(void){
    CHECK(getenv("DZ_TEST_DISPLAY") && getenv("DISPLAY") && !strcmp(getenv("DZ_TEST_DISPLAY"),getenv("DISPLAY")));
    d=XOpenDisplay(NULL);CHECK(d);root=DefaultRootWindow(d);
    for(int i=0;i<300;i++){
        pet=find(root,0);
        if(pet&&geometry().map_state==IsViewable)break;
        pause_ms(50);
    }
    CHECK(pet);pause_ms(450);
    XWindowAttributes a=geometry();
    CHECK(a.map_state==IsViewable&&a.width==324&&a.height==360&&a.depth==32);
    int n,order;
    XRectangle *rects=XShapeGetRectangles(d,pet,ShapeInput,&n,&order);
    CHECK(rects&&n>5);
    long area=0;int mid=0,corner=0;
    for(int i=0;i<n;i++){
        XRectangle r=rects[i];area+=r.width*r.height;
        if(r.x<=0&&r.y<=0)corner=1;
        if(r.x<=a.width/2 && r.x+r.width>a.width/2 && r.y<=a.height/3 && r.y+r.height>a.height/3)mid=1;
    }
    XFree(rects);
    CHECK(mid&&!corner&&area>5000&&area<a.width*a.height);
    // A separate lower window must actually receive the transparent-corner click.
    XSetWindowAttributes attrs={0};attrs.override_redirect=True;attrs.event_mask=ButtonPressMask;
    Window under=XCreateWindow(d,root,a.x,a.y,a.width,a.height,0,CopyFromParent,InputOutput,CopyFromParent,
                               CWOverrideRedirect|CWEventMask,&attrs);
    XMapWindow(d,under);XLowerWindow(d,under);pause_ms(120);
    move(a.x+1,a.y+1);click(1);
    XEvent event;
    CHECK(XCheckWindowEvent(d,under,ButtonPressMask,&event));
    move(a.x+a.width/2,a.y+a.height/3);
    unsigned long idle=fingerprint(a);
    click(3);pause_ms(750);
    CHECK(fingerprint(a)!=idle);
    click(1);pause_ms(350);
    CHECK(!XCheckWindowEvent(d,under,ButtonPressMask,&event));
    press(1,1);move(a.x+a.width/2-64,a.y+a.height/3-47);press(1,0);pause_ms(180);
    XWindowAttributes b=geometry();
    CHECK(abs(b.x-a.x+64)<=2&&abs(b.y-a.y+47)<=2);
    click(4);pause_ms(180);CHECK(geometry().height==396);
    click(5);pause_ms(180);CHECK(geometry().height==360);
    click(2);
    for(int i=0;i<60&&find(root,0);i++)pause_ms(50);
    CHECK(!find(root,0));
    printf("PASS ARGB32 input_pixels=%ld transparent_click=underlying solid_click=pet rest wake drag=(-64,-47) resize=360/396/360 exit\n",area);
    XDestroyWindow(d,under);XCloseDisplay(d);
}