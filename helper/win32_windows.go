//go:build windows

package helper

import (
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
	shcore = windows.NewLazySystemDLL("shcore.dll")

	procRegisterClassExW          = user32.NewProc("RegisterClassExW")
	procCreateWindowExW           = user32.NewProc("CreateWindowExW")
	procDefWindowProcW            = user32.NewProc("DefWindowProcW")
	procDestroyWindow             = user32.NewProc("DestroyWindow")
	procShowWindow                = user32.NewProc("ShowWindow")
	procUpdateLayeredWindow       = user32.NewProc("UpdateLayeredWindow")
	procSetWindowDisplayAffinity  = user32.NewProc("SetWindowDisplayAffinity")
	procGetMessageW               = user32.NewProc("GetMessageW")
	procPeekMessageW              = user32.NewProc("PeekMessageW")
	procTranslateMessage          = user32.NewProc("TranslateMessage")
	procDispatchMessageW          = user32.NewProc("DispatchMessageW")
	procPostThreadMessageW        = user32.NewProc("PostThreadMessageW")
	procSetTimer                  = user32.NewProc("SetTimer")
	procKillTimer                 = user32.NewProc("KillTimer")
	procEnumDisplayMonitors       = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW           = user32.NewProc("GetMonitorInfoW")
	procGetDC                     = user32.NewProc("GetDC")
	procReleaseDC                 = user32.NewProc("ReleaseDC")
	procSetCursorPos              = user32.NewProc("SetCursorPos")
	procSendInput                 = user32.NewProc("SendInput")
	procSetWindowsHookExW         = user32.NewProc("SetWindowsHookExW")
	procCallNextHookEx            = user32.NewProc("CallNextHookEx")
	procSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	procCreateCompatibleDC        = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap    = gdi32.NewProc("CreateCompatibleBitmap")
	procCreateDIBSection          = gdi32.NewProc("CreateDIBSection")
	procSelectObject              = gdi32.NewProc("SelectObject")
	procDeleteObject              = gdi32.NewProc("DeleteObject")
	procDeleteDC                  = gdi32.NewProc("DeleteDC")
	procStretchBlt                = gdi32.NewProc("StretchBlt")
	procSetStretchBltMode         = gdi32.NewProc("SetStretchBltMode")
	procGetDIBits                 = gdi32.NewProc("GetDIBits")
	procGetDpiForMonitor          = shcore.NewProc("GetDpiForMonitor")
	kernel32                      = windows.NewLazySystemDLL("kernel32.dll")
	procGetCurrentThreadId        = kernel32.NewProc("GetCurrentThreadId")
	procGetModuleHandleW          = kernel32.NewProc("GetModuleHandleW")
)

const (
	wsPopup           = 0x80000000
	wsExLayered       = 0x00080000
	wsExTransparent   = 0x00000020
	wsExTopmost       = 0x00000008
	wsExToolWindow    = 0x00000080
	wsExNoActivate    = 0x08000000
	swShowNoActivate  = 4
	ulwAlpha          = 2
	wdaExcludeCapture = 0x11
	wmTimer           = 0x0113
	wmApp             = 0x8000
	wmKeyDown         = 0x0100
	wmSysKeyDown      = 0x0104
	pmNoRemove        = 0
	whKeyboardLL      = 13
	llkhfInjected     = 0x10
	vkEscape          = 0x1B
	vkPause           = 0x13
	halftone          = 4
	srccopy           = 0x00CC0020
	dibRGBColors      = 0
	biRGB             = 0

	inputMouse    = 0
	inputKeyboard = 1

	mouseMove       = 0x0001
	mouseLeftDown   = 0x0002
	mouseLeftUp     = 0x0004
	mouseRightDown  = 0x0008
	mouseRightUp    = 0x0010
	mouseMiddleDown = 0x0020
	mouseMiddleUp   = 0x0040
	mouseWheel      = 0x0800
	mouseHWheel     = 0x01000

	keyExtended = 0x0001
	keyUp       = 0x0002
	keyScancode = 0x0008
)

type point struct{ X, Y int32 }

type rect struct{ Left, Top, Right, Bottom int32 }

func (r rect) w() int32 { return r.Right - r.Left }
func (r rect) h() int32 { return r.Bottom - r.Top }

type msg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
	private uint32
}

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type monitorInfo struct {
	Size    uint32
	Monitor rect
	Work    rect
	Flags   uint32
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

type blendFunction struct {
	BlendOp, BlendFlags, SourceConstantAlpha, AlphaFormat byte
}

type size struct{ CX, CY int32 }

// INPUT for SendInput on 64-bit: type (4) + padding (4) + 32-byte union.
type input struct {
	Type uint32
	_    uint32
	U    [32]byte
}

type mouseInput struct {
	DX, DY    int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type keybdInput struct {
	VK        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type kbdLLHook struct {
	VKCode    uint32
	ScanCode  uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

func utf16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func currentThreadID() uint32 {
	id, _, _ := procGetCurrentThreadId.Call()
	return uint32(id)
}

func moduleHandle() uintptr {
	h, _, _ := procGetModuleHandleW.Call(0)
	return h
}

// SetDPIAware makes monitor rectangles and window positions real pixels.
func SetDPIAware() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		procSetProcessDpiAwarenessCtx.Call(^uintptr(3))
	}
}

// monitors lists every monitor: bounds, primary flag, scale (1.0 = 96 dpi).
type monitor struct {
	r       rect
	primary bool
	scale   float64
}

// Go can only create a limited number of callbacks, so the enumeration
// callback is made once and fills enumList under enumMu.
var (
	enumMu   sync.Mutex
	enumList []monitor
	enumCB   = syscall.NewCallback(func(h, _, _, _ uintptr) uintptr {
		var mi monitorInfo
		mi.Size = uint32(unsafe.Sizeof(mi))
		if r, _, _ := procGetMonitorInfoW.Call(h, uintptr(unsafe.Pointer(&mi))); r != 0 {
			dx, dy := uint32(96), uint32(96)
			if procGetDpiForMonitor.Find() == nil {
				procGetDpiForMonitor.Call(h, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy)))
			}
			enumList = append(enumList, monitor{r: mi.Monitor, primary: mi.Flags&1 != 0, scale: float64(dx) / 96})
		}
		return 1
	})
)

func monitors() []monitor {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumList = nil
	procEnumDisplayMonitors.Call(0, 0, enumCB, 0)
	return append([]monitor(nil), enumList...)
}
