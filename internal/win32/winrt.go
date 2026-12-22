package win32

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// WinRT 的最小封装：够调 Windows.Media.Ocr 就行。
//
// 这里最要紧的一条经验：每个接口的虚表只从它自己声明的方法开始数（IInspectable 占前 6 格）。
// IDL 里写"继承"或"requires"的另一个接口，方法并不在这个虚表里，要用 QueryInterface 单独拿。
// 比如 IAsyncOperation<T> 只有 Completed/GetResults 三个方法，状态在 IAsyncInfo 上。
// 照着继承关系去数槽位，轻则读到一个指针的低位当状态，重则跳进空指针。

var (
	combase              = windows.NewLazySystemDLL("combase.dll")
	pRoInitialize        = combase.NewProc("RoInitialize")
	pRoUninitialize      = combase.NewProc("RoUninitialize")
	pRoGetActivationFact = combase.NewProc("RoGetActivationFactory")
	pCreateString        = combase.NewProc("WindowsCreateString")
	pDeleteString        = combase.NewProc("WindowsDeleteString")
	pGetStringRawBuffer  = combase.NewProc("WindowsGetStringRawBuffer")
)

// GUID 全局唯一标识符。
type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// ParseGUID 解析 "5bffa85a-3384-3540-9940-699120d428a8" 这样的字符串（大小写都行）。
// 写错了（凑不满 32 个十六进制位）返回全 0，不会崩。
func ParseGUID(s string) GUID {
	h := make([]byte, 0, 32)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			h = append(h, c-'0')
		case c >= 'a' && c <= 'f':
			h = append(h, c-'a'+10)
		case c >= 'A' && c <= 'F':
			h = append(h, c-'A'+10)
		}
	}
	if len(h) != 32 {
		return GUID{}
	}
	var g GUID
	g.Data1 = uint32(h[0])<<28 | uint32(h[1])<<24 | uint32(h[2])<<20 | uint32(h[3])<<16 |
		uint32(h[4])<<12 | uint32(h[5])<<8 | uint32(h[6])<<4 | uint32(h[7])
	g.Data2 = uint16(h[8])<<12 | uint16(h[9])<<8 | uint16(h[10])<<4 | uint16(h[11])
	g.Data3 = uint16(h[12])<<12 | uint16(h[13])<<8 | uint16(h[14])<<4 | uint16(h[15])
	for i := 0; i < 8; i++ {
		g.Data4[i] = h[16+2*i]<<4 | h[17+2*i]
	}
	return g
}

// ErrAsyncTimeout 异步操作超时。
var ErrAsyncTimeout = errors.New("异步操作超时")

// ---------------------------------------------------------------- 初始化
var (
	winrtMu     sync.Mutex
	winrtInited map[uintptr]bool // 线程 ID → 是否已初始化（RoInitialize 是按线程算的）
)

// WinRTInit 在当前线程初始化 WinRT（多线程套间）。调用它的 goroutine 必须先 LockOSThread，
// 并且在退出前调用 WinRTUninit。同一个线程重复调用是安全的。
func WinRTInit() error {
	tid, _, _ := pGetCurrentThreadId.Call()
	winrtMu.Lock()
	if winrtInited == nil {
		winrtInited = map[uintptr]bool{}
	}
	done := winrtInited[tid]
	winrtInited[tid] = true
	winrtMu.Unlock()
	if done {
		return nil
	}
	ret, _, _ := pRoInitialize.Call(1) // RO_INIT_MULTITHREADED
	if int32(uint32(ret)) < 0 {
		return fmt.Errorf("RoInitialize 失败：0x%x", uint32(ret))
	}
	return nil
}

// WinRTUninit 结束当前线程的 WinRT 初始化。
func WinRTUninit() {
	tid, _, _ := pGetCurrentThreadId.Call()
	winrtMu.Lock()
	done := winrtInited[tid]
	delete(winrtInited, tid)
	winrtMu.Unlock()
	if done {
		_, _, _ = pRoUninitialize.Call()
	}
}

// ---------------------------------------------------------------- HSTRING
// HSTRING WinRT 的字符串句柄。
type HSTRING uintptr

// NewHString 建 HSTRING。用完要 Delete。
func NewHString(s string) (HSTRING, error) {
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var h HSTRING
	ret, _, _ := pCreateString.Call(uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&h)))
	if int32(uint32(ret)) < 0 {
		return 0, fmt.Errorf("WindowsCreateString 失败：0x%x", uint32(ret))
	}
	return h, nil
}

// Delete 释放字符串。
func (h HSTRING) Delete() { _, _, _ = pDeleteString.Call(uintptr(h)) }

// String 读出内容（不拥有内存，要自己拷一份）。
func (h HSTRING) String() string {
	var n uint32
	p, _, _ := pGetStringRawBuffer.Call(uintptr(h), uintptr(unsafe.Pointer(&n)))
	if p == 0 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice((*uint16)(toPointer(p)), int(n)))
}

// ---------------------------------------------------------------- 对象
// WinRTObject 一个带引用计数的 WinRT/COM 接口指针。
type WinRTObject uintptr

// Call 按虚表槽位调用方法。args 都是整数或指针转的 uintptr。
// 返回 HRESULT：非负即成功（S_FALSE 也是成功）。
func (o WinRTObject) Call(slot int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(toPointer(uintptr(o)))
	fn := *(*uintptr)(toPointer(vtbl + uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	all := append([]uintptr{uintptr(o)}, args...)
	r, _, _ := syscall.SyscallN(fn, all...)
	return r
}

// OK 这一次调用的 HRESULT 是否表示成功。
func (o WinRTObject) OK(hr uintptr) bool { return int32(uint32(hr)) >= 0 }

// IsNil 指针是否为空。
func (o WinRTObject) IsNil() bool { return o == 0 }

// Release 释放一个引用。
func (o WinRTObject) Release() {
	if o != 0 {
		o.Call(2)
	}
	runtime.KeepAlive(o)
}

// QueryInterface 换到同一个对象上的另一个接口。用完要 Release。
func (o WinRTObject) QueryInterface(iid GUID) (WinRTObject, error) {
	var out WinRTObject
	if hr := o.Call(0, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&out))); !o.OK(hr) {
		return 0, fmt.Errorf("QueryInterface 失败：0x%x", uint32(hr))
	}
	return out, nil
}

// ActivationFactory 取一个运行时类的静态接口。
func ActivationFactory(class string, iid GUID) (WinRTObject, error) {
	h, err := NewHString(class)
	if err != nil {
		return 0, err
	}
	defer h.Delete()
	var f WinRTObject
	ret, _, _ := pRoGetActivationFact.Call(uintptr(h), uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&f)))
	if int32(uint32(ret)) < 0 {
		return 0, fmt.Errorf("RoGetActivationFactory(%s) 失败：0x%x", class, uint32(ret))
	}
	return f, nil
}

// IIDAsyncInfo IAsyncInfo 的 IID；所有 IAsyncOperation/IAsyncAction 的状态都在这个接口上。
var IIDAsyncInfo = ParseGUID("00000036-0000-0000-c000-000000000046")

// AsyncStatus 异步操作的状态。
const (
	AsyncStarted   = 0
	AsyncCompleted = 1
	AsyncCanceled  = 2
	AsyncError     = 3
)

// AsyncOp 一个 IAsyncOperation<T>（或 IAsyncAction）。
//
// 它的虚表：IInspectable 占 0-5，put_Completed=6，get_Completed=7，GetResults=8。
type AsyncOp struct{ WinRTObject }

// Await 等异步操作完成，返回结果指针（调用方 Release）。超时会取消它。
func (op AsyncOp) Await(timeout time.Duration) (WinRTObject, error) {
	info, err := op.QueryInterface(IIDAsyncInfo)
	if err != nil {
		op.Release()
		return 0, err
	}
	defer info.Release()
	defer op.Release()
	deadline := time.Now().Add(timeout)
	for {
		var status uint32
		if hr := info.Call(7, uintptr(unsafe.Pointer(&status))); !info.OK(hr) {
			return 0, fmt.Errorf("get_Status 失败：0x%x", uint32(hr))
		}
		switch status {
		case AsyncCompleted:
			var res WinRTObject
			if hr := op.Call(8, uintptr(unsafe.Pointer(&res))); !op.OK(hr) {
				return 0, fmt.Errorf("GetResults 失败：0x%x", uint32(hr))
			}
			return res, nil
		case AsyncError:
			var hr uintptr
			info.Call(8, uintptr(unsafe.Pointer(&hr)))
			return 0, fmt.Errorf("异步操作出错：0x%x", uint32(hr))
		case AsyncCanceled:
			return 0, errors.New("异步操作被取消")
		}
		if time.Now().After(deadline) {
			info.Call(9) // Cancel
			return 0, ErrAsyncTimeout
		}
		time.Sleep(3 * time.Millisecond)
	}
}

// PumpMessages 处理当前线程消息队列里的消息。
func PumpMessages() {
	var msg MSG
	for {
		r, _, _ := pPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1) // PM_REMOVE
		if r == 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

// StringFromHStringSlot 调"返回 HSTRING*"的属性方法并读出字符串（slot 为该属性在接口里的槽位）。
func (o WinRTObject) StringFromHStringSlot(slot int, args ...uintptr) (string, bool) {
	var h HSTRING
	if hr := o.Call(slot, append(args, uintptr(unsafe.Pointer(&h)))...); !o.OK(hr) {
		return "", false
	}
	defer h.Delete()
	return h.String(), true
}

// ---------------------------------------------------------------- 专用的 WinRT 线程
var (
	winrtOnce  sync.Once
	winrtReady chan struct{}
	winrtErr   error // 初始化失败的原因（只在启动线程里写，ready 关闭之后读）
	winrtJobs  = make(chan winrtJob)
)

type winrtJob struct {
	fn   func() error
	done chan error
}

// RunOnWinRTThread 在一个专用的、已初始化 WinRT 的线程上跑 fn（必须整段在这个线程里执行），一次只跑一个。
//
// 之所以要专用线程：WinRT 初始化是按线程算的，而 Go 的调度器会把协程随便放到哪个线程上，
// 谁也说不准那个线程之前被别的代码（比如 COM）初始化成了什么套间。
func RunOnWinRTThread(fn func() error) error {
	winrtOnce.Do(startWinRTThread)
	<-winrtReady
	if winrtErr != nil {
		return winrtErr
	}
	job := winrtJob{fn: fn, done: make(chan error, 1)}
	winrtJobs <- job
	return <-job.done
}

func startWinRTThread() {
	winrtReady = make(chan struct{})
	go func() {
		runtime.LockOSThread()
		winrtErr = WinRTInit()
		close(winrtReady)
		if winrtErr != nil {
			return
		}
		for job := range winrtJobs {
			job.done <- job.fn()
		}
	}()
}

// Ref 把指针转成传给 Call 的整数。
func Ref(p unsafe.Pointer) uintptr { return uintptr(p) }
