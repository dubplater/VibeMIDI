//go:build windows

package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

var (
	gdi32  = syscall.NewLazyDLL("gdi32.dll")
	dwmapi = syscall.NewLazyDLL("dwmapi.dll")

	pGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
	pRegisterClassExW    = user32.NewProc("RegisterClassExW")
	pCreateWindowExW     = user32.NewProc("CreateWindowExW")
	pDefWindowProcW      = user32.NewProc("DefWindowProcW")
	pShowWindow          = user32.NewProc("ShowWindow")
	pUpdateWindow        = user32.NewProc("UpdateWindow")
	pGetMessageW         = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessageW    = user32.NewProc("DispatchMessageW")
	pPostQuitMessage     = user32.NewProc("PostQuitMessage")
	pSetTimer            = user32.NewProc("SetTimer")
	pInvalidateRect      = user32.NewProc("InvalidateRect")
	pBeginPaint          = user32.NewProc("BeginPaint")
	pEndPaint            = user32.NewProc("EndPaint")
	pAdjustWindowRectEx  = user32.NewProc("AdjustWindowRectEx")
	pLoadImageW          = user32.NewProc("LoadImageW")
	pLoadCursorW         = user32.NewProc("LoadCursorW")
	pMessageBoxW         = user32.NewProc("MessageBoxW")
	pSetDIBitsToDevice   = gdi32.NewProc("SetDIBitsToDevice")
	pDwmSetWindowAttribu = dwmapi.NewProc("DwmSetWindowAttribute")
)

const (
	wmDestroy    = 0x0002
	wmPaint      = 0x000F
	wmEraseBkgnd = 0x0014
	wmTimer      = 0x0113

	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	cwUseDefault  = 0x80000000
)

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSmall  uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	_       uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	x, y    int32
	_       uint32
}

type paintStruct struct {
	hdc  uintptr
	rest [64]byte
}

type bitmapInfoHeader struct {
	size          uint32
	width, height int32
	planes        uint16
	bitCount      uint16
	compression   uint32
	sizeImage     uint32
	xPPM, yPPM    int32
	clrUsed       uint32
	clrImportant  uint32
}

var _ [80 - unsafe.Sizeof(wndClassEx{})]byte
var _ [unsafe.Sizeof(wndClassEx{}) - 80]byte
var _ [48 - unsafe.Sizeof(winMsg{})]byte
var _ [unsafe.Sizeof(winMsg{}) - 48]byte
var _ [40 - unsafe.Sizeof(bitmapInfoHeader{})]byte
var _ [unsafe.Sizeof(bitmapInfoHeader{}) - 40]byte

var window struct {
	shared    *Shared
	canvas    *Canvas
	bitmap    bitmapInfoHeader
	drawn     uint64 // the view version last painted
	painted   bool
	animating bool
}

func utf16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func wndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	switch message {
	case wmTimer:
		// redraw only when something changed or is still moving
		if !window.painted || window.animating || window.shared.Version() != window.drawn {
			pInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		now := nowSeconds()
		window.drawn = window.shared.Version()
		view := window.shared.Snapshot(now)
		Render(window.canvas, &view, now)
		window.animating, window.painted = view.Animating(now), true
		pSetDIBitsToDevice.Call(hdc, 0, 0, winW, winH, 0, 0, 0, winH,
			uintptr(unsafe.Pointer(&window.canvas.Pix[0])), uintptr(unsafe.Pointer(&window.bitmap)), 0)
		pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmEraseBkgnd:
		return 1
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

// runWindow shows the window and runs until it is closed.
func runWindow(shared *Shared) {
	runtime.LockOSThread()
	window.shared = shared
	window.canvas = NewCanvas(winW, winH)
	window.bitmap = bitmapInfoHeader{size: 40, width: winW, height: -winH, planes: 1, bitCount: 32}

	instance, _, _ := pGetModuleHandleW.Call(0)
	icon, _, _ := pLoadImageW.Call(instance, 1, 1, 32, 32, 0) // icon resource 1
	iconSmall, _, _ := pLoadImageW.Call(instance, 1, 1, 16, 16, 0)
	cursor, _, _ := pLoadCursorW.Call(0, 32512) // the arrow
	class := wndClassEx{
		wndProc:   syscall.NewCallback(wndProc),
		instance:  instance,
		icon:      icon,
		cursor:    cursor,
		className: utf16("VibeMIDIWindow"),
		iconSmall: iconSmall,
	}
	class.size = uint32(unsafe.Sizeof(class))
	if atom, _, _ := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		pMessageBoxW.Call(0, uintptr(unsafe.Pointer(utf16("VibeMIDI could not open its window."))), uintptr(unsafe.Pointer(utf16("VibeMIDI"))), 0x10)
		return
	}

	style := uintptr(wsCaption | wsSysMenu | wsMinimizeBox)
	frame := [4]int32{0, 0, winW, winH}
	pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&frame[0])), style, 0, 0)
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class.className)), uintptr(unsafe.Pointer(utf16("VibeMIDI"))), style,
		cwUseDefault, cwUseDefault, uintptr(frame[2]-frame[0]), uintptr(frame[3]-frame[1]), 0, 0, instance, 0)
	if hwnd == 0 {
		pMessageBoxW.Call(0, uintptr(unsafe.Pointer(utf16("VibeMIDI could not open its window."))), uintptr(unsafe.Pointer(utf16("VibeMIDI"))), 0x10)
		return
	}

	// a dark, purple title bar where Windows supports it (ignored where it doesn't)
	if pDwmSetWindowAttribu.Find() == nil {
		dark := uint32(1)
		pDwmSetWindowAttribu.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
		caption := uint32(colBgTop.r) | uint32(colBgTop.g)<<8 | uint32(colBgTop.b)<<16
		pDwmSetWindowAttribu.Call(hwnd, 35, uintptr(unsafe.Pointer(&caption)), 4)
		text := uint32(colCream.r) | uint32(colCream.g)<<8 | uint32(colCream.b)<<16
		pDwmSetWindowAttribu.Call(hwnd, 36, uintptr(unsafe.Pointer(&text)), 4)
	}

	pShowWindow.Call(hwnd, 5)
	pUpdateWindow.Call(hwnd)
	pSetTimer.Call(hwnd, 1, 33, 0) // about 30 frames a second

	var m winMsg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}
