//go:build windows

package pilot

import (
	"errors"
	"fmt"
	"image"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Direct3D 11 compute-shader blur, zero CGO.
//
// All Direct3D/DXGI objects are COM interfaces called through their vtables
// with syscall.SyscallN. Only system DLLs (d3d11, dxgi, d3dcompiler_47) are
// used, loaded from System32. The HLSL is compiled once at runtime.
//
// Concurrency: the device context is not thread-safe, so every use of it is
// serialized by gpuMu. Initialization happens once (sync.Once). Any failure
// makes the backend report unavailable and every call returns false.

var (
	modD3D11       = windows.NewLazySystemDLL("d3d11.dll")
	modDXGI        = windows.NewLazySystemDLL("dxgi.dll")
	modD3DCompiler = windows.NewLazySystemDLL("d3dcompiler_47.dll")

	procD3D11CreateDevice  = modD3D11.NewProc("D3D11CreateDevice")
	procCreateDXGIFactory1 = modDXGI.NewProc("CreateDXGIFactory1")
	procD3DCompile         = modD3DCompiler.NewProc("D3DCompile")
)

// comObj is the in-memory layout of a COM interface pointer target: its first
// word is the vtable pointer. Instances live in Direct3D-owned memory.
type comObj struct {
	vtbl *[128]uintptr
}

//go:uintptrescapes
func comCall(fn uintptr, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(fn, args...)
	return r
}

// call invokes vtable method idx with the receiver prepended.
//
//go:uintptrescapes
func (o *comObj) call(idx int, args ...uintptr) uintptr {
	full := make([]uintptr, 0, len(args)+1)
	full = append(full, uintptr(unsafe.Pointer(o)))
	full = append(full, args...)
	return comCall(o.vtbl[idx], full...)
}

//go:uintptrescapes
func (o *comObj) hcall(idx int, args ...uintptr) error {
	return hresultErr(o.call(idx, args...))
}

func comRelease(o **comObj) {
	if *o != nil {
		(*o).call(vtRelease)
		*o = nil
	}
}

func hresultErr(r uintptr) error {
	hr := int32(uint32(r))
	if hr < 0 {
		return fmt.Errorf("HRESULT 0x%08X", uint32(hr))
	}
	return nil
}

// Vtable indices.
const (
	// IUnknown
	vtRelease = 2
	// IDXGIFactory1
	vtFactoryEnumAdapters1 = 12
	// IDXGIAdapter1
	vtAdapterGetDesc1 = 10
	// ID3D11Device
	vtDevCreateBuffer       = 3
	vtDevCreateSRV          = 7
	vtDevCreateUAV          = 8
	vtDevCreateComputeShade = 18
	vtDevGetRemovedReason   = 39
	// ID3D11DeviceContext
	vtCtxMap                   = 14
	vtCtxUnmap                 = 15
	vtCtxDispatch              = 41
	vtCtxCopySubresourceRegion = 46
	vtCtxUpdateSubresource     = 48
	vtCtxCSSetShaderResources  = 67
	vtCtxCSSetUAVs             = 68
	vtCtxCSSetShader           = 69
	vtCtxCSSetConstantBuffers  = 71
	vtCtxClearState            = 110
	vtCtxFlush                 = 111
	// ID3DBlob
	vtBlobGetBufferPointer = 3
	vtBlobGetBufferSize    = 4
)

const (
	d3dDriverTypeUnknown  = 0
	d3dDriverTypeHardware = 1
	d3dFeatureLevel11_0   = 0xb000
	d3d11SDKVersion       = 7

	d3d11UsageDefault = 0
	d3d11UsageStaging = 3

	d3d11BindConstantBuffer  = 0x4
	d3d11BindShaderResource  = 0x8
	d3d11BindUnorderedAccess = 0x80

	d3d11CPUAccessWrite = 0x10000
	d3d11CPUAccessRead  = 0x20000

	d3d11MiscBufferStructured = 0x40

	d3d11MapRead  = 1
	d3d11MapWrite = 2

	d3d11DimBuffer = 1

	d3dCompileOptimizationLevel3 = 1 << 15

	dxgiErrorNotFound       = 0x887A0002
	dxgiAdapterFlagSoftware = 2
	gpuGroupWidth           = 256
	gpuDispatchTapBudget    = 1 << 28 // tap-ops per dispatch, keeps each well under the TDR limit
	gpuMaxDispatchGroups    = 65535
	gpuBufferGranularity    = 1 << 20
	gpuMaxBufferBytes       = 1 << 31
)

var iidIDXGIFactory1 = windows.GUID{Data1: 0x770aae78, Data2: 0xf26f, Data3: 0x4dba, Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}

type d3d11BufferDesc struct {
	ByteWidth           uint32
	Usage               uint32
	BindFlags           uint32
	CPUAccessFlags      uint32
	MiscFlags           uint32
	StructureByteStride uint32
}

type d3d11MappedSubresource struct {
	PData      unsafe.Pointer
	RowPitch   uint32
	DepthPitch uint32
}

type d3d11Box struct {
	Left, Top, Front, Right, Bottom, Back uint32
}

type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorID              uint32
	DeviceID              uint32
	SubSysID              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	AdapterLuid           [2]uint32
	Flags                 uint32
	_                     uint32
}

// gpuParams mirrors the HLSL cbuffer (32 bytes).
type gpuParams struct {
	SrcW, SrcH, OutW, OutH int32
	OffX, OffY, Radius     int32
	RowBase                int32
}

const gpuHLSLCommon = `
cbuffer Params : register(b0) {
    int srcW; int srcH; int outW; int outH;
    int offX; int offY; int radius; int rowBase;
};
StructuredBuffer<float> Wts : register(t1);
groupshared float wsh[769];
`

// Horizontal pass: source rows (big-endian RGBA64 words) -> float4 scratch.
const gpuHLSLHorizontal = gpuHLSLCommon + `
StructuredBuffer<uint2> Src : register(t0);
RWStructuredBuffer<float4> Tmp : register(u0);
groupshared float4 tile[256 + 2 * 384];

float4 decodePix(uint2 v) {
    float r = (float)(((v.x & 0xFFu) << 8) | ((v.x >> 8) & 0xFFu));
    float g = (float)(((v.x >> 8) & 0xFF00u) | (v.x >> 24));
    float b = (float)(((v.y & 0xFFu) << 8) | ((v.y >> 8) & 0xFFu));
    float a = (float)(((v.y >> 8) & 0xFF00u) | (v.y >> 24));
    if (a == 0.0) return float4(0, 0, 0, 0);
    return float4(r, g, b, a);
}

[numthreads(256, 1, 1)]
void CSH(uint3 gid : SV_GroupID, uint3 tid : SV_GroupThreadID) {
    int t0 = (int)tid.x;
    int row = rowBase + (int)gid.y;
    int x0 = (int)gid.x * 256;
    int a0 = x0 - offX - radius;
    int n = 256 + 2 * radius;
    int taps = 2 * radius + 1;
    for (int t = t0; t < n; t += 256) {
        int a = a0 + t;
        float4 v = float4(0, 0, 0, 0);
        if (a >= 0 && a < srcW && row < srcH) {
            v = decodePix(Src[row * srcW + a]);
        }
        tile[t] = v;
    }
    for (int k = t0; k < taps; k += 256) {
        wsh[k] = Wts[k];
    }
    GroupMemoryBarrierWithGroupSync();
    int i = x0 + t0;
    if (i >= outW || row >= srcH) {
        return;
    }
    float4 acc = float4(0, 0, 0, 0);
    for (int j = 0; j < taps; j++) {
        acc += tile[t0 + j] * wsh[j];
    }
    Tmp[row * outW + i] = acc;
}
`

// Vertical pass: float4 scratch -> big-endian premultiplied RGBA64 words.
const gpuHLSLVertical = gpuHLSLCommon + `
StructuredBuffer<float4> Tmp : register(t0);
RWStructuredBuffer<uint2> Dst : register(u0);

uint clampU16(float v) {
    if (v <= 0.0) return 0u;
    if (v >= 65535.0) return 65535u;
    return (uint)floor(v + 0.5);
}

uint encode2(uint lo, uint hi) {
    return (lo >> 8) | ((lo & 0xFFu) << 8) | ((hi >> 8) << 16) | ((hi & 0xFFu) << 24);
}

[numthreads(256, 1, 1)]
void CSV(uint3 gid : SV_GroupID, uint3 tid : SV_GroupThreadID) {
    int t0 = (int)tid.x;
    int taps = 2 * radius + 1;
    for (int k = t0; k < taps; k += 256) {
        wsh[k] = Wts[k];
    }
    GroupMemoryBarrierWithGroupSync();
    int i = (int)gid.x * 256 + t0;
    int j = rowBase + (int)gid.y;
    if (i >= outW || j >= outH) {
        return;
    }
    int b = j - offY;
    int s0 = max(0, b - radius);
    int s1 = min(srcH - 1, b + radius);
    float4 acc = float4(0, 0, 0, 0);
    for (int s = s0; s <= s1; s++) {
        acc += Tmp[s * outW + i] * wsh[s - b + radius];
    }
    uint a = clampU16(acc.w);
    uint2 o = uint2(0u, 0u);
    if (a != 0u) {
        uint r = min(a, clampU16(acc.x));
        uint g = min(a, clampU16(acc.y));
        uint bl = min(a, clampU16(acc.z));
        o = uint2(encode2(r, g), encode2(bl, a));
    }
    Dst[j * outW + i] = o;
}
`

type gpuBuffer struct {
	buf, srv, uav *comObj
	capBytes      int
}

type gpuBufferKind struct {
	usage, bind, cpu, misc, stride uint32
}

var (
	gpuKindSrc      = gpuBufferKind{d3d11UsageDefault, d3d11BindShaderResource, 0, d3d11MiscBufferStructured, 8}
	gpuKindTmp      = gpuBufferKind{d3d11UsageDefault, d3d11BindShaderResource | d3d11BindUnorderedAccess, 0, d3d11MiscBufferStructured, 16}
	gpuKindDst      = gpuBufferKind{d3d11UsageDefault, d3d11BindUnorderedAccess, 0, d3d11MiscBufferStructured, 8}
	gpuKindUpload   = gpuBufferKind{d3d11UsageStaging, 0, d3d11CPUAccessWrite, 0, 0}
	gpuKindReadback = gpuBufferKind{d3d11UsageStaging, 0, d3d11CPUAccessRead, 0, 0}
)

type d3d11Blur struct {
	dev, ctx   *comObj
	csH, csV   *comObj
	cb         *comObj
	weights    gpuBuffer
	src, tmp   gpuBuffer
	dst        gpuBuffer
	upload     gpuBuffer
	readback   gpuBuffer
	name       string
	lost       error
	weightsF32 [2*maxGPUBlurRadius + 1]float32
}

var (
	gpuOnce    sync.Once
	gpuMu      sync.Mutex // guards gpuDev's context, buffers and lost state
	gpuDev     *d3d11Blur
	gpuInitErr error
	// gpuIdle frees the (potentially hundreds of MB) work buffers once the
	// accelerator has been idle for gpuIdleRelease; guarded by gpuMu.
	gpuIdle *time.Timer
)

const gpuIdleRelease = 10 * time.Second

func gpuDevice() (*d3d11Blur, error) {
	gpuOnce.Do(func() {
		defer func() {
			if r := recover(); r != nil {
				gpuDev, gpuInitErr = nil, fmt.Errorf("panic during init: %v", r)
			}
		}()
		gpuDev, gpuInitErr = newD3D11Blur()
	})
	return gpuDev, gpuInitErr
}

func gpuBackendStatus() string {
	d, err := gpuDevice()
	if err != nil {
		return "unavailable: " + err.Error()
	}
	gpuMu.Lock()
	lost := d.lost
	gpuMu.Unlock()
	if lost != nil {
		return "unavailable: " + lost.Error()
	}
	return "d3d11: " + d.name
}

// gpuBackendRelease frees the cached work buffers (the device stays alive).
func gpuBackendRelease() {
	if d, err := gpuDevice(); err == nil {
		gpuMu.Lock()
		d.releaseWorkBuffers()
		gpuMu.Unlock()
	}
}

func gpuBackendBlur(img *image.RGBA64, active, out image.Rectangle, weights []float64, radius int, wait bool) (ok bool) {
	d, err := gpuDevice()
	if err != nil {
		return false
	}
	if wait {
		gpuMu.Lock()
	} else if !gpuMu.TryLock() {
		return false // device busy with another layer: let the CPU take this one
	}
	defer gpuMu.Unlock()
	if d.lost != nil {
		return false
	}
	if gpuIdle == nil {
		gpuIdle = time.AfterFunc(gpuIdleRelease, gpuBackendRelease)
	} else {
		gpuIdle.Reset(gpuIdleRelease)
	}
	defer func() {
		if r := recover(); r != nil {
			d.lost = fmt.Errorf("panic: %v", r)
			ok = false
		}
	}()
	if err := d.blur(img, active, out, weights, radius); err != nil {
		if d.removed() {
			d.lost = fmt.Errorf("device removed (%v)", err)
			d.releaseWorkBuffers()
		}
		return false
	}
	return true
}

func newD3D11Blur() (*d3d11Blur, error) {
	for _, p := range []*windows.LazyProc{procD3D11CreateDevice, procCreateDXGIFactory1, procD3DCompile} {
		if err := p.Find(); err != nil {
			return nil, err
		}
	}
	d := &d3d11Blur{}
	ok := false
	defer func() {
		if !ok {
			d.close()
		}
	}()

	adapter, name := pickHighPerformanceAdapter()
	levels := [1]uint32{d3dFeatureLevel11_0}
	var gotLevel uint32
	driver := uintptr(d3dDriverTypeUnknown)
	if adapter == nil {
		driver = d3dDriverTypeHardware
	}
	r, _, _ := procD3D11CreateDevice.Call(
		uintptr(unsafe.Pointer(adapter)), driver, 0, 0,
		uintptr(unsafe.Pointer(&levels[0])), 1, d3d11SDKVersion,
		uintptr(unsafe.Pointer(&d.dev)), uintptr(unsafe.Pointer(&gotLevel)), uintptr(unsafe.Pointer(&d.ctx)))
	comRelease(&adapter)
	if err := hresultErr(r); err != nil || d.dev == nil || d.ctx == nil {
		return nil, fmt.Errorf("D3D11CreateDevice failed (%v)", err)
	}
	if gotLevel < d3dFeatureLevel11_0 {
		return nil, fmt.Errorf("feature level 0x%x < 11_0", gotLevel)
	}
	if name == "" {
		name = "hardware adapter"
	}
	d.name = name

	var err error
	if d.csH, err = d.compile(gpuHLSLHorizontal, "CSH"); err != nil {
		return nil, err
	}
	if d.csV, err = d.compile(gpuHLSLVertical, "CSV"); err != nil {
		return nil, err
	}
	cbDesc := d3d11BufferDesc{ByteWidth: 32, Usage: d3d11UsageDefault, BindFlags: d3d11BindConstantBuffer}
	if err := d.dev.hcall(vtDevCreateBuffer, uintptr(unsafe.Pointer(&cbDesc)), 0, uintptr(unsafe.Pointer(&d.cb))); err != nil {
		return nil, fmt.Errorf("create constant buffer: %v", err)
	}
	wKind := gpuBufferKind{d3d11UsageDefault, d3d11BindShaderResource, 0, d3d11MiscBufferStructured, 4}
	if err := d.ensure(&d.weights, wKind, len(d.weightsF32)*4, false); err != nil {
		return nil, err
	}
	ok = true
	return d, nil
}

// pickHighPerformanceAdapter returns the non-software DXGI adapter with the
// most dedicated video memory (the discrete GPU on hybrid laptops), or nil to
// let D3D11 pick the default hardware adapter.
func pickHighPerformanceAdapter() (*comObj, string) {
	var factory *comObj
	r, _, _ := procCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidIDXGIFactory1)), uintptr(unsafe.Pointer(&factory)))
	if hresultErr(r) != nil || factory == nil {
		return nil, ""
	}
	defer comRelease(&factory)
	var best *comObj
	var bestName string
	var bestMem uintptr
	for i := uintptr(0); i < 64; i++ {
		var a *comObj
		r := factory.call(vtFactoryEnumAdapters1, i, uintptr(unsafe.Pointer(&a)))
		if uint32(r) == dxgiErrorNotFound || hresultErr(r) != nil || a == nil {
			break
		}
		var desc dxgiAdapterDesc1
		if a.hcall(vtAdapterGetDesc1, uintptr(unsafe.Pointer(&desc))) != nil || desc.Flags&dxgiAdapterFlagSoftware != 0 ||
			(best != nil && desc.DedicatedVideoMemory <= bestMem) {
			comRelease(&a)
			continue
		}
		comRelease(&best)
		best, bestMem, bestName = a, desc.DedicatedVideoMemory, syscall.UTF16ToString(desc.Description[:])
	}
	return best, bestName
}

func (d *d3d11Blur) compile(src, entry string) (*comObj, error) {
	srcBytes := []byte(src)
	entryZ := append([]byte(entry), 0)
	targetZ := []byte("cs_5_0\x00")
	nameZ := []byte("dezirobroso_blur.hlsl\x00")
	var code, errs *comObj
	r, _, _ := procD3DCompile.Call(
		uintptr(unsafe.Pointer(&srcBytes[0])), uintptr(len(srcBytes)), uintptr(unsafe.Pointer(&nameZ[0])),
		0, 0, uintptr(unsafe.Pointer(&entryZ[0])), uintptr(unsafe.Pointer(&targetZ[0])),
		d3dCompileOptimizationLevel3, 0,
		uintptr(unsafe.Pointer(&code)), uintptr(unsafe.Pointer(&errs)))
	defer comRelease(&code)
	defer comRelease(&errs)
	if err := hresultErr(r); err != nil || code == nil {
		msg := ""
		if errs != nil {
			msg = blobString(errs)
		}
		return nil, fmt.Errorf("D3DCompile %s failed (%v): %s", entry, err, msg)
	}
	ptr := code.call(vtBlobGetBufferPointer)
	size := code.call(vtBlobGetBufferSize)
	var cs *comObj
	if err := d.dev.hcall(vtDevCreateComputeShade, ptr, size, 0, uintptr(unsafe.Pointer(&cs))); err != nil || cs == nil {
		return nil, fmt.Errorf("CreateComputeShader %s failed (%v)", entry, err)
	}
	return cs, nil
}

func blobString(b *comObj) string {
	ptr := b.call(vtBlobGetBufferPointer)
	size := int(b.call(vtBlobGetBufferSize))
	if ptr == 0 || size <= 0 || size > 1<<20 {
		return ""
	}
	p := *(*unsafe.Pointer)(unsafe.Pointer(&ptr))
	s := string(unsafe.Slice((*byte)(p), size))
	for len(s) > 0 && (s[len(s)-1] == 0 || s[len(s)-1] == '\n') {
		s = s[:len(s)-1]
	}
	return s
}

func (d *d3d11Blur) removed() bool {
	return d.dev != nil && hresultErr(d.dev.call(vtDevGetRemovedReason)) != nil
}

func (b *gpuBuffer) release() {
	comRelease(&b.uav)
	comRelease(&b.srv)
	comRelease(&b.buf)
	b.capBytes = 0
}

// ensure makes b at least need bytes, recreating it (rounded up) if smaller.
func (d *d3d11Blur) ensure(b *gpuBuffer, k gpuBufferKind, need int, round bool) error {
	if need <= 0 || need > gpuMaxBufferBytes {
		return fmt.Errorf("buffer size %d out of range", need)
	}
	if b.buf != nil && b.capBytes >= need {
		return nil
	}
	b.release()
	size := need
	if round {
		size = (need + gpuBufferGranularity - 1) / gpuBufferGranularity * gpuBufferGranularity
		size = min(size, gpuMaxBufferBytes)
	}
	desc := d3d11BufferDesc{ByteWidth: uint32(size), Usage: k.usage, BindFlags: k.bind, CPUAccessFlags: k.cpu, MiscFlags: k.misc, StructureByteStride: k.stride}
	if err := d.dev.hcall(vtDevCreateBuffer, uintptr(unsafe.Pointer(&desc)), 0, uintptr(unsafe.Pointer(&b.buf))); err != nil || b.buf == nil {
		b.buf = nil
		return fmt.Errorf("CreateBuffer %d bytes: %v", size, err)
	}
	b.capBytes = size
	if k.bind&d3d11BindShaderResource != 0 {
		viewDesc := [6]uint32{0, d3d11DimBuffer, 0, uint32(size) / k.stride}
		if err := d.dev.hcall(vtDevCreateSRV, uintptr(unsafe.Pointer(b.buf)), uintptr(unsafe.Pointer(&viewDesc)), uintptr(unsafe.Pointer(&b.srv))); err != nil || b.srv == nil {
			b.release()
			return fmt.Errorf("CreateShaderResourceView: %v", err)
		}
	}
	if k.bind&d3d11BindUnorderedAccess != 0 {
		viewDesc := [5]uint32{0, d3d11DimBuffer, 0, uint32(size) / k.stride, 0}
		if err := d.dev.hcall(vtDevCreateUAV, uintptr(unsafe.Pointer(b.buf)), uintptr(unsafe.Pointer(&viewDesc)), uintptr(unsafe.Pointer(&b.uav))); err != nil || b.uav == nil {
			b.release()
			return fmt.Errorf("CreateUnorderedAccessView: %v", err)
		}
	}
	return nil
}

func (d *d3d11Blur) releaseWorkBuffers() {
	d.src.release()
	d.tmp.release()
	d.dst.release()
	d.upload.release()
	d.readback.release()
}

func (d *d3d11Blur) close() {
	d.releaseWorkBuffers()
	d.weights.release()
	comRelease(&d.cb)
	comRelease(&d.csH)
	comRelease(&d.csV)
	if d.ctx != nil {
		d.ctx.call(vtCtxClearState)
		d.ctx.call(vtCtxFlush)
	}
	comRelease(&d.ctx)
	comRelease(&d.dev)
}

func (d *d3d11Blur) mapBuffer(b *gpuBuffer, mapType uint32, n int) ([]byte, error) {
	var m d3d11MappedSubresource
	if err := d.ctx.hcall(vtCtxMap, uintptr(unsafe.Pointer(b.buf)), 0, uintptr(mapType), 0, uintptr(unsafe.Pointer(&m))); err != nil {
		return nil, fmt.Errorf("Map: %v", err)
	}
	if m.PData == nil {
		d.ctx.call(vtCtxUnmap, uintptr(unsafe.Pointer(b.buf)), 0)
		return nil, errors.New("Map returned nil")
	}
	return unsafe.Slice((*byte)(m.PData), n), nil
}

func (d *d3d11Blur) unmap(b *gpuBuffer) {
	d.ctx.call(vtCtxUnmap, uintptr(unsafe.Pointer(b.buf)), 0)
}

func (d *d3d11Blur) copyBuffer(dst, src *gpuBuffer, n int) {
	box := d3d11Box{Left: 0, Top: 0, Front: 0, Right: uint32(n), Bottom: 1, Back: 1}
	d.ctx.call(vtCtxCopySubresourceRegion, uintptr(unsafe.Pointer(dst.buf)), 0, 0, 0, 0, uintptr(unsafe.Pointer(src.buf)), 0, uintptr(unsafe.Pointer(&box)))
}

func (d *d3d11Blur) setParams(p *gpuParams) {
	d.ctx.call(vtCtxUpdateSubresource, uintptr(unsafe.Pointer(d.cb)), 0, 0, uintptr(unsafe.Pointer(p)), 0, 0)
}

// dispatchRows runs the bound shader over rows [0, rows) in bands so no single
// dispatch exceeds the tap budget or the per-dimension group limit.
func (d *d3d11Blur) dispatchRows(p gpuParams, rows, width, taps int) {
	groupsX := (width + gpuGroupWidth - 1) / gpuGroupWidth
	perRow := max(1, groupsX*gpuGroupWidth*taps)
	band := max(1, min(gpuMaxDispatchGroups, gpuDispatchTapBudget/perRow))
	for base := 0; base < rows; base += band {
		n := min(band, rows-base)
		p.RowBase = int32(base)
		d.setParams(&p)
		d.ctx.call(vtCtxDispatch, uintptr(groupsX), uintptr(n), 1)
	}
}

func (d *d3d11Blur) blur(img *image.RGBA64, active, out image.Rectangle, weights []float64, radius int) error {
	aw, ah := active.Dx(), active.Dy()
	ow, oh := out.Dx(), out.Dy()
	if (ow+gpuGroupWidth-1)/gpuGroupWidth > gpuMaxDispatchGroups {
		return errors.New("region too wide")
	}
	srcBytes := aw * ah * 8
	tmpBytes := ah * ow * 16
	dstBytes := ow * oh * 8
	for _, n := range []int{srcBytes, tmpBytes, dstBytes} {
		if n <= 0 || n > gpuMaxBufferBytes || n/16 > 1<<27 {
			return errors.New("region too large")
		}
	}
	if err := d.ensure(&d.src, gpuKindSrc, srcBytes, true); err != nil {
		return err
	}
	if err := d.ensure(&d.upload, gpuKindUpload, srcBytes, true); err != nil {
		return err
	}
	if err := d.ensure(&d.tmp, gpuKindTmp, tmpBytes, true); err != nil {
		return err
	}
	if err := d.ensure(&d.dst, gpuKindDst, dstBytes, true); err != nil {
		return err
	}
	if err := d.ensure(&d.readback, gpuKindReadback, dstBytes, true); err != nil {
		return err
	}

	// Upload active rows straight from Pix (big-endian words; the shader decodes).
	t0 := time.Now()
	up, err := d.mapBuffer(&d.upload, d3d11MapWrite, srcBytes)
	if err != nil {
		return err
	}
	rowBytes := aw * 8
	parallelRowCopy(ah, rowBytes, func(y int) {
		off := img.PixOffset(active.Min.X, active.Min.Y+y)
		copy(up[y*rowBytes:(y+1)*rowBytes], img.Pix[off:off+rowBytes])
	})
	d.unmap(&d.upload)
	t1 := time.Now()
	d.copyBuffer(&d.src, &d.upload, srcBytes)

	clear(d.weightsF32[:])
	for i, w := range weights {
		d.weightsF32[i] = float32(w)
	}
	d.ctx.call(vtCtxUpdateSubresource, uintptr(unsafe.Pointer(d.weights.buf)), 0, 0, uintptr(unsafe.Pointer(&d.weightsF32[0])), 0, 0)

	p := gpuParams{
		SrcW: int32(aw), SrcH: int32(ah), OutW: int32(ow), OutH: int32(oh),
		OffX: int32(active.Min.X - out.Min.X), OffY: int32(active.Min.Y - out.Min.Y),
		Radius: int32(radius),
	}
	taps := 2*radius + 1
	cbs := [1]*comObj{d.cb}
	nullSRVs := [2]*comObj{}
	nullUAVs := [1]*comObj{}
	d.ctx.call(vtCtxCSSetConstantBuffers, 0, 1, uintptr(unsafe.Pointer(&cbs[0])))

	// Horizontal pass.
	srvs := [2]*comObj{d.src.srv, d.weights.srv}
	uavs := [1]*comObj{d.tmp.uav}
	d.ctx.call(vtCtxCSSetShader, uintptr(unsafe.Pointer(d.csH)), 0, 0)
	d.ctx.call(vtCtxCSSetShaderResources, 0, 2, uintptr(unsafe.Pointer(&srvs[0])))
	d.ctx.call(vtCtxCSSetUAVs, 0, 1, uintptr(unsafe.Pointer(&uavs[0])), 0)
	d.dispatchRows(p, ah, ow, taps)
	d.ctx.call(vtCtxCSSetUAVs, 0, 1, uintptr(unsafe.Pointer(&nullUAVs[0])), 0)

	// Vertical pass.
	srvs = [2]*comObj{d.tmp.srv, d.weights.srv}
	uavs = [1]*comObj{d.dst.uav}
	d.ctx.call(vtCtxCSSetShader, uintptr(unsafe.Pointer(d.csV)), 0, 0)
	d.ctx.call(vtCtxCSSetShaderResources, 0, 2, uintptr(unsafe.Pointer(&srvs[0])))
	d.ctx.call(vtCtxCSSetUAVs, 0, 1, uintptr(unsafe.Pointer(&uavs[0])), 0)
	d.dispatchRows(p, oh, ow, min(taps, ah))
	d.ctx.call(vtCtxCSSetUAVs, 0, 1, uintptr(unsafe.Pointer(&nullUAVs[0])), 0)
	d.ctx.call(vtCtxCSSetShaderResources, 0, 2, uintptr(unsafe.Pointer(&nullSRVs[0])))
	d.ctx.call(vtCtxCSSetShader, 0, 0, 0)

	d.copyBuffer(&d.readback, &d.dst, dstBytes)
	res, err := d.mapBuffer(&d.readback, d3d11MapRead, dstBytes)
	if err != nil {
		return err
	}
	t2 := time.Now()
	// Only now, with the result mapped, is img modified.
	outRow := ow * 8
	parallelRowCopy(oh, outRow, func(y int) {
		off := img.PixOffset(out.Min.X, out.Min.Y+y)
		copy(img.Pix[off:off+outRow], res[y*outRow:(y+1)*outRow])
	})
	d.unmap(&d.readback)
	if gpuPhaseHook != nil {
		gpuPhaseHook(t1.Sub(t0), t2.Sub(t1), time.Since(t2))
	}
	return nil
}

// gpuPhaseHook, when set (benchmarks only, under gpuMu), receives the upload
// memcpy, GPU copy+compute+sync, and readback memcpy durations of each blur.
var gpuPhaseHook func(upload, gpu, readback time.Duration)

// parallelRowCopy runs copyRow for rows [0, rows), split across goroutines
// when the volume is large enough for a single core's memcpy bandwidth to be
// the bottleneck (mapped staging memory).
func parallelRowCopy(rows, rowBytes int, copyRow func(y int)) {
	const chunkBytes = 2 << 20
	workers := min(runtime.GOMAXPROCS(0), 8, rows*rowBytes/chunkBytes)
	if workers <= 1 {
		for y := range rows {
			copyRow(y)
		}
		return
	}
	var wg sync.WaitGroup
	per := (rows + workers - 1) / workers
	for y0 := 0; y0 < rows; y0 += per {
		y1 := min(rows, y0+per)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for y := y0; y < y1; y++ {
				copyRow(y)
			}
		}()
	}
	wg.Wait()
}
