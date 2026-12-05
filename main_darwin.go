//go:build darwin

package main

import (
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The Mac side: CoreMIDI for the keyboards, Quartz events for the key presses and AppKit to ask
// which app is in front. Everything is called straight from Go (no C compiler needed to build).

var (
	midiGetNumberOfSources      func() uintptr
	midiGetSource               func(index uintptr) uint32
	midiObjectGetStringProperty func(object uint32, property uintptr, out *uintptr) int32
	midiClientCreate            func(name uintptr, notify uintptr, refCon uintptr, out *uint32) int32
	midiInputPortCreate         func(client uint32, name uintptr, read uintptr, refCon uintptr, out *uint32) int32
	midiPortConnectSource       func(port uint32, source uint32, refCon uintptr) int32
	midiPortDisconnectSource    func(port uint32, source uint32) int32

	cfStringCreateWithCString func(alloc uintptr, text string, encoding uint32) uintptr
	cfStringGetCString        func(text uintptr, buffer *byte, size int, encoding uint32) bool
	cfDictionaryCreate        func(alloc uintptr, keys *uintptr, values *uintptr, count int, keyCallbacks uintptr, valueCallbacks uintptr) uintptr
	cfRelease                 func(object uintptr)

	cgEventSourceCreate        func(state int32) uintptr
	cgEventCreateKeyboardEvent func(source uintptr, key uint16, down bool) uintptr
	cgEventSetFlags            func(event uintptr, flags uint64)
	cgEventPost                func(tap uint32, event uintptr)
	cgEventPostToPid           func(pid int32, event uintptr)
	cgPreflightPostEventAccess func() bool
	cgRequestPostEventAccess   func() bool

	axIsProcessTrustedWithOptions func(options uintptr) bool
	axIsProcessTrusted            func() bool

	autoreleasePoolPush func() uintptr
	autoreleasePoolPop  func(pool uintptr)

	displayNameProperty uintptr // kMIDIPropertyDisplayName
)

const utf8 = 0x08000100 // kCFStringEncodingUTF8

func load(path string) uintptr {
	lib, err := purego.Dlopen(path, purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		panic(err)
	}
	return lib
}

// global reads a pointer-sized global variable (a constant such as kCFBooleanTrue) from a library.
func global(lib uintptr, name string) uintptr {
	address, err := purego.Dlsym(lib, name)
	if err != nil || address == 0 {
		return 0
	}
	return **(**uintptr)(unsafe.Pointer(&address))
}

func address(lib uintptr, name string) uintptr {
	a, _ := purego.Dlsym(lib, name)
	return a
}

var coreFoundation, applicationServices uintptr

func init() {
	runtime.LockOSThread() // AppKit wants the main thread: keep the main goroutine on it

	coreFoundation = load("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")
	coreMIDI := load("/System/Library/Frameworks/CoreMIDI.framework/CoreMIDI")
	coreGraphics := load("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")
	applicationServices = load("/System/Library/Frameworks/ApplicationServices.framework/ApplicationServices")
	load("/System/Library/Frameworks/AppKit.framework/AppKit")
	libobjc := load("/usr/lib/libobjc.A.dylib")

	purego.RegisterLibFunc(&midiGetNumberOfSources, coreMIDI, "MIDIGetNumberOfSources")
	purego.RegisterLibFunc(&midiGetSource, coreMIDI, "MIDIGetSource")
	purego.RegisterLibFunc(&midiObjectGetStringProperty, coreMIDI, "MIDIObjectGetStringProperty")
	purego.RegisterLibFunc(&midiClientCreate, coreMIDI, "MIDIClientCreate")
	purego.RegisterLibFunc(&midiInputPortCreate, coreMIDI, "MIDIInputPortCreate")
	purego.RegisterLibFunc(&midiPortConnectSource, coreMIDI, "MIDIPortConnectSource")
	purego.RegisterLibFunc(&midiPortDisconnectSource, coreMIDI, "MIDIPortDisconnectSource")
	displayNameProperty = global(coreMIDI, "kMIDIPropertyDisplayName")

	purego.RegisterLibFunc(&cfStringCreateWithCString, coreFoundation, "CFStringCreateWithCString")
	purego.RegisterLibFunc(&cfStringGetCString, coreFoundation, "CFStringGetCString")
	purego.RegisterLibFunc(&cfDictionaryCreate, coreFoundation, "CFDictionaryCreate")
	purego.RegisterLibFunc(&cfRelease, coreFoundation, "CFRelease")

	purego.RegisterLibFunc(&cgEventSourceCreate, coreGraphics, "CGEventSourceCreate")
	purego.RegisterLibFunc(&cgEventCreateKeyboardEvent, coreGraphics, "CGEventCreateKeyboardEvent")
	purego.RegisterLibFunc(&cgEventSetFlags, coreGraphics, "CGEventSetFlags")
	purego.RegisterLibFunc(&cgEventPost, coreGraphics, "CGEventPost")
	purego.RegisterLibFunc(&cgEventPostToPid, coreGraphics, "CGEventPostToPid")
	purego.RegisterLibFunc(&cgPreflightPostEventAccess, coreGraphics, "CGPreflightPostEventAccess")
	purego.RegisterLibFunc(&cgRequestPostEventAccess, coreGraphics, "CGRequestPostEventAccess")
	registerDrawing(coreGraphics)

	purego.RegisterLibFunc(&axIsProcessTrustedWithOptions, applicationServices, "AXIsProcessTrustedWithOptions")
	purego.RegisterLibFunc(&axIsProcessTrusted, applicationServices, "AXIsProcessTrusted")

	purego.RegisterLibFunc(&autoreleasePoolPush, libobjc, "objc_autoreleasePoolPush")
	purego.RegisterLibFunc(&autoreleasePoolPop, libobjc, "objc_autoreleasePoolPop")
}

// askForAccessibility shows macOS's own "VibeMIDI would like to control this computer" prompt the
// first time. Until it is allowed (System Settings > Privacy & Security > Accessibility), macOS
// quietly drops every key press an app sends.
func askForAccessibility() bool {
	cgRequestPostEventAccess() // the permission to post key presses, asked for by name
	key := global(applicationServices, "kAXTrustedCheckOptionPrompt")
	yes := global(coreFoundation, "kCFBooleanTrue")
	if key == 0 || yes == 0 {
		return axIsProcessTrusted()
	}
	options := cfDictionaryCreate(0, &key, &yes, 1,
		address(coreFoundation, "kCFTypeDictionaryKeyCallBacks"), address(coreFoundation, "kCFTypeDictionaryValueCallBacks"))
	if options == 0 {
		return axIsProcessTrusted()
	}
	defer cfRelease(options)
	return axIsProcessTrustedWithOptions(options)
}

// ---- keys ----

// Mac key codes, as the keys sit on a US keyboard.
var macKeys = map[byte]uint16{
	'a': 0, 's': 1, 'd': 2, 'f': 3, 'h': 4, 'g': 5, 'z': 6, 'x': 7, 'c': 8, 'v': 9, 'b': 11,
	'q': 12, 'w': 13, 'e': 14, 'r': 15, 'y': 16, 't': 17, '1': 18, '2': 19, '3': 20, '4': 21,
	'6': 22, '5': 23, '=': 24, '9': 25, '7': 26, '-': 27, '8': 28, '0': 29, ']': 30, 'o': 31,
	'u': 32, '[': 33, 'i': 34, 'p': 35, 'l': 37, 'j': 38, 'k': 40, ';': 41, '\\': 42,
	'n': 45, 'm': 46,
	KSpace: 49, KShift: 56, KAlt: 58, KCtrl: 59,
}

const (
	flagShift = 0x20000
	flagCtrl  = 0x40000
	flagAlt   = 0x80000
)

var heldFlags uint64  // the modifiers we are holding down right now
var keySource uintptr // made on first use: an event source in the hardware keyboard's own state
var keySourceOnce sync.Once

const (
	warnAllow = "Keys blocked: click here to allow VibeMIDI"
	warnMove  = "Move VibeMIDI to Applications, then reopen it"
)

var (
	warningNow atomic.Value // the warning on show, for the window (a click on it opens the fix)
	sendDirect atomic.Bool  // the menu's "Send keys directly to Roblox": the other way of delivering keys
	robloxPID  atomic.Int32
)

// blocked says what, if anything, is stopping macOS from passing our key presses on.
// allowed asks macOS both questions: may we control the computer, and may we post key presses.
// The first can say yes while the second still says no, and then every key is quietly dropped.
func allowed() bool { return axIsProcessTrusted() && cgPreflightPostEventAccess() }

func blocked() string {
	if allowed() {
		return ""
	}
	if path, err := os.Executable(); err == nil && strings.Contains(path, "/AppTranslocation/") {
		// an unsigned download opened in place runs from a hidden temporary copy, and the
		// Accessibility permission does not stick to that copy
		return warnMove
	}
	return warnAllow
}

func send(events []KeyEvent) {
	for _, e := range events {
		key := e.Key
		if key >= 'A' && key <= 'Z' {
			key += 32
		}
		code, ok := macKeys[key]
		if !ok {
			continue
		}
		var flag uint64
		switch key {
		case KShift:
			flag = flagShift
		case KCtrl:
			flag = flagCtrl
		case KAlt:
			flag = flagAlt
		}
		if e.Up {
			heldFlags &^= flag
		} else {
			heldFlags |= flag
		}
		var pid int32
		if sendDirect.Load() {
			pid = robloxPID.Load()
		}
		postKey(code, !e.Up, heldFlags, pid)
	}
}

// postKey presses or lets go of one key: straight to the app with that pid, or (pid 0) into the
// system as if typed on the keyboard.
func postKey(code uint16, down bool, flags uint64, pid int32) {
	keySourceOnce.Do(func() { keySource = cgEventSourceCreate(1) }) // kCGEventSourceStateHIDSystemState
	event := cgEventCreateKeyboardEvent(keySource, code, down)
	if event == 0 {
		return
	}
	cgEventSetFlags(event, flags)
	if pid > 0 {
		cgEventPostToPid(pid, event)
	} else {
		cgEventPost(0, event) // 0: the HID tap
	}
	cfRelease(event)
}

// typeTest waits four seconds, then types "vibemidi works" into whatever app is in front: a way
// to see whether macOS lets our key presses through at all, without Roblox in the picture.
func typeTest() {
	time.Sleep(4 * time.Second)
	for _, letter := range []byte("vibemidi works") {
		code, ok := macKeys[letter]
		if !ok {
			continue
		}
		postKey(code, true, 0, 0)
		time.Sleep(30 * time.Millisecond)
		postKey(code, false, 0, 0)
		time.Sleep(30 * time.Millisecond)
	}
}

// ---- which app is in front ----

var (
	selSharedWorkspace      = objc.RegisterName("sharedWorkspace")
	selFrontmostApplication = objc.RegisterName("frontmostApplication")
	selBundleIdentifier     = objc.RegisterName("bundleIdentifier")
	selLocalizedName        = objc.RegisterName("localizedName")
	selProcessIdentifier    = objc.RegisterName("processIdentifier")
	selUTF8String           = objc.RegisterName("UTF8String")
)

func goString(text objc.ID) string {
	if text == 0 {
		return ""
	}
	return objc.Send[string](text, selUTF8String)
}

// robloxInFront reports whether the app you are typing into is Roblox.
func robloxInFront() bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := autoreleasePoolPush()
	defer autoreleasePoolPop(pool)
	workspace := objc.ID(objc.GetClass("NSWorkspace")).Send(selSharedWorkspace)
	if workspace == 0 {
		return false
	}
	app := workspace.Send(selFrontmostApplication)
	if app == 0 {
		return false
	}
	front := strings.Contains(strings.ToLower(goString(app.Send(selBundleIdentifier))), "roblox") ||
		strings.HasPrefix(strings.ToLower(goString(app.Send(selLocalizedName))), "roblox")
	if front {
		robloxPID.Store(objc.Send[int32](app, selProcessIdentifier))
	}
	return front
}

// ---- MIDI ----

var (
	midiEvents = make(chan uint32, 4096)
	midiPort   uint32
)

// readMIDI is called by CoreMIDI, on its own thread, with a list of packets:
// a count, then for each packet a timestamp (8 bytes), a length (2 bytes) and that many bytes.
func readMIDI(list, _, _ uintptr) {
	count := *(*uint32)(unsafe.Pointer(list))
	packet := list + 4
	for i := uint32(0); i < count; i++ {
		length := uintptr(*(*uint16)(unsafe.Pointer(packet + 8)))
		if length > 0 && length <= 65535 {
			splitMIDI(unsafe.Slice((*byte)(unsafe.Pointer(packet+10)), length), func(message uint32) {
				select {
				case midiEvents <- message:
				default:
				}
			})
		}
		packet += 10 + length
		if runtime.GOARCH == "arm64" {
			packet = (packet + 3) &^ 3 // packets are aligned to four bytes on Apple silicon
		}
	}
}

// startMIDI makes our CoreMIDI client. It has to be called on the main thread, before the app's
// event loop starts: that loop is what tells CoreMIDI about keyboards coming and going.
func startMIDI() bool {
	name := cfStringCreateWithCString(0, "VibeMIDI", utf8)
	defer cfRelease(name)
	var client uint32
	if midiClientCreate(name, 0, 0, &client) != 0 {
		return false
	}
	return midiInputPortCreate(client, name, purego.NewCallback(readMIDI), 0, &midiPort) == 0
}

type source struct {
	ref  uint32
	name string
}

func sources() []source {
	count := midiGetNumberOfSources()
	list := make([]source, 0, count)
	for i := uintptr(0); i < count; i++ {
		ref := midiGetSource(i)
		if ref == 0 {
			continue
		}
		name := "MIDI keyboard"
		var text uintptr
		if displayNameProperty != 0 && midiObjectGetStringProperty(ref, displayNameProperty, &text) == 0 && text != 0 {
			var buffer [256]byte
			if cfStringGetCString(text, &buffer[0], len(buffer), utf8) {
				if n := strings.IndexByte(string(buffer[:]), 0); n > 0 {
					name = string(buffer[:n])
				}
			}
			cfRelease(text)
		}
		list = append(list, source{ref, name})
	}
	return list
}

func same(a, b []source) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func connect(list []source) []DeviceInfo {
	devices := make([]DeviceInfo, 0, len(list))
	for _, s := range list {
		midiPortConnectSource(midiPort, s.ref, 0)
		devices = append(devices, DeviceInfo{Name: s.name})
	}
	return devices
}

func disconnect(list []source) {
	for _, s := range list {
		midiPortDisconnectSource(midiPort, s.ref)
	}
}

var started = time.Now()

func nowSeconds() float64 { return time.Since(started).Seconds() }

// runEngine reads the MIDI keyboards, presses the keys and keeps the window's view up to date.
// It returns once quit is closed, after letting go of every key.
func runEngine(shared *Shared, quit <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	current := sources()
	devices := connect(current)
	translator := NewTranslator()
	inFront := robloxInFront()
	warning := blocked()
	warningNow.Store(warning)
	shared.Update(func(v *View) { v.Devices, v.InFront, v.Warning = devices, inFront, warning })
	ticks := 0
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-quit:
			if inFront {
				send(translator.ReleaseAll())
			}
			disconnect(current)
			return

		case message := <-midiEvents:
			status, data1, data2 := int(message&0xFF), int(message>>8&0x7F), int(message>>16&0x7F)
			now := nowSeconds()
			var out []KeyEvent
			switch kind := status & 0xF0; {
			case kind == 0x90 && data2 > 0:
				if inFront {
					out = translator.NoteOn(data1, data2, now)
				}
				shared.Update(func(v *View) {
					v.NoteOn(data1, data2, now)
					if inFront {
						v.Notes++
					}
				})
			case kind == 0x90 || kind == 0x80:
				if inFront {
					out = translator.NoteOff(data1)
				}
				shared.Update(func(v *View) { v.NoteOff(data1, now) })
			case kind == 0xB0:
				if inFront {
					out = translator.Control(data1, data2)
				}
				shared.Update(func(v *View) {
					switch data1 {
					case 64:
						v.Pedal = data2 >= 64
					case 66:
						v.Sost = data2 >= 64
					case 67:
						v.Soft = data2 >= 64
					case 1:
						v.Mod = float64(data2) / 127
					case 120, 123:
						v.AllOff(now)
					}
				})
			case kind == 0xE0:
				value := data1 | data2<<7
				if inFront {
					translator.Bend(value)
				}
				shared.Update(func(v *View) { v.Bend = float64(value-8192) / 8191 })
			}
			send(out)

		case <-ticker.C:
			ticks++
			if inFront {
				send(translator.Tick(nowSeconds()))
			}
			if ticks%10 == 0 { // every 50 ms
				front := robloxInFront()
				if inFront && !front {
					send(translator.ReleaseAll()) // let go of everything as you switch away
				}
				if front != inFront {
					inFront = front
					shared.Update(func(v *View) { v.InFront = front })
				}
			}
			if ticks%200 == 0 { // every second: has the permission been given (or taken away)?
				if latest := blocked(); latest != warning {
					warning = latest
					warningNow.Store(latest)
					shared.Update(func(v *View) { v.Warning = latest })
				}
			}
			if ticks%400 == 0 { // every 2 s: keyboards plugged in or pulled out
				if latest := sources(); !same(latest, current) {
					disconnect(current)
					current = latest
					devices := connect(current)
					now := nowSeconds()
					shared.Update(func(v *View) {
						v.Devices = devices
						v.AllOff(now)
					})
				}
			}
		}
	}
}

func main() {
	shared := &Shared{}
	quit, done := make(chan struct{}), make(chan struct{})
	startMIDI()
	askForAccessibility()
	go runEngine(shared, quit, done)
	// The window runs until the app quits; macOS ends the process from inside it, so letting go
	// of the keys happens in this hook, not after it returns.
	runWindow(shared, func() {
		close(quit)
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	})
}
