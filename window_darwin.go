//go:build darwin

package main

import (
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The window on macOS: a plain AppKit window whose content is the same picture ui.go draws for
// Windows, handed to the window's layer as an image about thirty times a second.

var (
	cgColorSpaceCreateDeviceRGB func() uintptr
	cgBitmapContextCreate       func(data unsafe.Pointer, width, height, bitsPerComponent, bytesPerRow uintptr, space uintptr, info uint32) uintptr
	cgBitmapContextCreateImage  func(context uintptr) uintptr
	cgImageRelease              func(image uintptr)
)

func registerDrawing(coreGraphics uintptr) {
	purego.RegisterLibFunc(&cgColorSpaceCreateDeviceRGB, coreGraphics, "CGColorSpaceCreateDeviceRGB")
	purego.RegisterLibFunc(&cgBitmapContextCreate, coreGraphics, "CGBitmapContextCreate")
	purego.RegisterLibFunc(&cgBitmapContextCreateImage, coreGraphics, "CGBitmapContextCreateImage")
	purego.RegisterLibFunc(&cgImageRelease, coreGraphics, "CGImageRelease")
}

type nsRect struct{ X, Y, W, H float64 }

func sel(name string) objc.SEL { return objc.RegisterName(name) }

func nsString(text string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), text)
}

var window struct {
	shared    *Shared
	canvas    *Canvas
	context   uintptr // a bitmap context over the canvas's pixels
	layer     objc.ID
	drawn     uint64 // the view version last painted
	painted   bool
	animating bool
}

// frame redraws the window, but only when something changed or is still moving.
func frame() {
	if window.painted && !window.animating && window.shared.Version() == window.drawn {
		return
	}
	now := nowSeconds()
	window.drawn = window.shared.Version()
	view := window.shared.Snapshot(now)
	Render(window.canvas, &view, now)
	window.animating, window.painted = view.Animating(now), true
	image := cgBitmapContextCreateImage(window.context)
	if image == 0 {
		return
	}
	window.layer.Send(sel("setContents:"), image)
	cgImageRelease(image)
}

// runWindow shows the window and runs the app. It does not return: when the window is closed
// (or the app is quit) macOS calls onQuit and ends the process.
func runWindow(shared *Shared, onQuit func()) {
	window.shared = shared
	window.canvas = NewCanvas(winW, winH)
	// the canvas is blue, green, red, unused: 32-bit little-endian with the alpha byte skipped
	const bgrx = 2<<12 | 6 // kCGBitmapByteOrder32Little | kCGImageAlphaNoneSkipFirst
	window.context = cgBitmapContextCreate(unsafe.Pointer(&window.canvas.Pix[0]), winW, winH, 8, winW*4, cgColorSpaceCreateDeviceRGB(), bgrx)

	app := objc.ID(objc.GetClass("NSApplication")).Send(sel("sharedApplication"))
	app.Send(sel("setActivationPolicy:"), 0) // a regular app, with a Dock icon and a menu bar

	class, err := objc.RegisterClass("VibeMIDIDelegate", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{
		{Cmd: sel("tick:"), Fn: func(self objc.ID, _ objc.SEL, timer objc.ID) { frame() }},
		{Cmd: sel("applicationShouldTerminateAfterLastWindowClosed:"), Fn: func(self objc.ID, _ objc.SEL, sender objc.ID) bool { return true }},
		{Cmd: sel("applicationWillTerminate:"), Fn: func(self objc.ID, _ objc.SEL, notification objc.ID) { onQuit() }},
	})
	if err != nil {
		panic(err)
	}
	delegate := objc.ID(class).Send(sel("new"))
	app.Send(sel("setDelegate:"), delegate)

	// a small menu, so Cmd+Q works
	menuBar := objc.ID(objc.GetClass("NSMenu")).Send(sel("new"))
	appItem := objc.ID(objc.GetClass("NSMenuItem")).Send(sel("new"))
	menuBar.Send(sel("addItem:"), appItem)
	appMenu := objc.ID(objc.GetClass("NSMenu")).Send(sel("new"))
	quitItem := objc.ID(objc.GetClass("NSMenuItem")).Send(sel("alloc")).Send(sel("initWithTitle:action:keyEquivalent:"),
		nsString("Quit VibeMIDI"), sel("terminate:"), nsString("q"))
	appMenu.Send(sel("addItem:"), quitItem)
	appItem.Send(sel("setSubmenu:"), appMenu)
	app.Send(sel("setMainMenu:"), menuBar)

	const titled, closable, miniaturizable = 1, 2, 4
	win := objc.ID(objc.GetClass("NSWindow")).Send(sel("alloc")).Send(sel("initWithContentRect:styleMask:backing:defer:"),
		nsRect{0, 0, winW, winH}, uintptr(titled|closable|miniaturizable), uintptr(2), false)
	win.Send(sel("setTitle:"), nsString("VibeMIDI"))
	win.Send(sel("setReleasedWhenClosed:"), false)
	win.Send(sel("center"))

	content := win.Send(sel("contentView"))
	content.Send(sel("setWantsLayer:"), true)
	window.layer = content.Send(sel("layer"))
	frame()

	win.Send(sel("makeKeyAndOrderFront:"), objc.ID(0))
	app.Send(sel("activateIgnoringOtherApps:"), true)

	objc.ID(objc.GetClass("NSTimer")).Send(sel("scheduledTimerWithTimeInterval:target:selector:userInfo:repeats:"),
		float64(1.0/30), delegate, sel("tick:"), objc.ID(0), true)

	app.Send(sel("run"))
}
