//go:build windows

package main

import (
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	winmm    = syscall.NewLazyDLL("winmm.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pMidiInGetNumDevs  = winmm.NewProc("midiInGetNumDevs")
	pMidiInGetDevCapsW = winmm.NewProc("midiInGetDevCapsW")
	pMidiInOpen        = winmm.NewProc("midiInOpen")
	pMidiInStart       = winmm.NewProc("midiInStart")
	pMidiInStop        = winmm.NewProc("midiInStop")
	pMidiInReset       = winmm.NewProc("midiInReset")
	pMidiInClose       = winmm.NewProc("midiInClose")

	pSendInput                = user32.NewProc("SendInput")
	pMapVirtualKeyW           = user32.NewProc("MapVirtualKeyW")
	pGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	pGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	pGetWindowTextW           = user32.NewProc("GetWindowTextW")

	pOpenProcess                = kernel32.NewProc("OpenProcess")
	pCloseHandle                = kernel32.NewProc("CloseHandle")
	pQueryFullProcessImageNameW = kernel32.NewProc("QueryFullProcessImageNameW")
)

const (
	callbackFunction = 0x00030000
	mimData          = 0x3C3
	keyUp            = 0x0002
	inputKeyboard    = 1
)

type midiInCaps struct {
	Mid, Pid      uint16
	DriverVersion uint32
	Name          [32]uint16
	Support       uint32
}

// INPUT with its KEYBDINPUT member, laid out as on 64-bit Windows (40 bytes).
type keyInput struct {
	typ   uint32
	_     uint32
	vk    uint16
	scan  uint16
	flags uint32
	time  uint32
	_     uint32
	extra uintptr
	_     [8]byte
}

var _ [40 - unsafe.Sizeof(keyInput{})]byte
var _ [unsafe.Sizeof(keyInput{}) - 40]byte

func vkOf(key byte) (vk, scan uint16) {
	switch key {
	case KShift:
		return 0xA0, 0x2A
	case KCtrl:
		return 0xA2, 0x1D
	case KAlt:
		return 0xA4, 0x38
	case KSpace:
		return 0x20, 0x39
	// the wheel keys, as they sit on a US keyboard
	case KBendDown:
		return 0xDB, 0x1A
	case KBendUp:
		return 0xDD, 0x1B
	case KBendReset:
		return 0xDC, 0x2B
	case KModDown:
		return 0xBD, 0x0C
	case KModUp:
		return 0xBB, 0x0D
	case KModReset:
		return 0xBA, 0x27
	}
	vk = uint16(key)
	if key >= 'a' && key <= 'z' {
		vk = uint16(key - 32)
	}
	s, _, _ := pMapVirtualKeyW.Call(uintptr(vk), 0)
	return vk, uint16(s)
}

func send(events []KeyEvent) {
	if len(events) == 0 {
		return
	}
	inputs := make([]keyInput, len(events))
	for i, e := range events {
		vk, scan := vkOf(e.Key)
		inputs[i] = keyInput{typ: inputKeyboard, vk: vk, scan: scan}
		if e.Up {
			inputs[i].flags = keyUp
		}
	}
	pSendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
}

// robloxInFront reports whether the window you are typing into belongs to Roblox.
func robloxInFront() bool {
	hwnd, _, _ := pGetForegroundWindow.Call()
	if hwnd == 0 {
		return false
	}
	var title [256]uint16
	pGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&title[0])), uintptr(len(title)))
	titled := strings.Contains(strings.ToLower(syscall.UTF16ToString(title[:])), "roblox")

	var pid uint32
	pGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	h, _, _ := pOpenProcess.Call(0x1000, 0, uintptr(pid)) // PROCESS_QUERY_LIMITED_INFORMATION
	if h == 0 {
		return titled
	}
	defer pCloseHandle.Call(h)
	var path [520]uint16
	size := uint32(len(path))
	ok, _, _ := pQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&path[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return titled
	}
	name := strings.ToLower(filepath.Base(syscall.UTF16ToString(path[:size])))
	if strings.HasPrefix(name, "roblox") {
		return true
	}
	return name == "windows10universal.exe" && titled // the Microsoft Store version
}

type device struct {
	name   string
	handle uintptr
	failed uintptr
}

func deviceNames() []string {
	count, _, _ := pMidiInGetNumDevs.Call()
	names := make([]string, 0, count)
	for id := uintptr(0); id < count; id++ {
		var caps midiInCaps
		r, _, _ := pMidiInGetDevCapsW.Call(id, uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if r != 0 {
			names = append(names, "")
			continue
		}
		names = append(names, syscall.UTF16ToString(caps.Name[:]))
	}
	return names
}

func openAll(names []string, callback uintptr) []device {
	var devices []device
	for id, name := range names {
		if name == "" {
			continue
		}
		d := device{name: name}
		r, _, _ := pMidiInOpen.Call(uintptr(unsafe.Pointer(&d.handle)), uintptr(id), callback, 0, callbackFunction)
		if r != 0 {
			d.handle, d.failed = 0, r
		} else {
			pMidiInStart.Call(d.handle)
		}
		devices = append(devices, d)
	}
	return devices
}

func closeAll(devices []device) {
	for _, d := range devices {
		if d.handle != 0 {
			pMidiInStop.Call(d.handle)
			pMidiInReset.Call(d.handle)
			pMidiInClose.Call(d.handle)
		}
	}
}

// deviceList is what the window shows: keyboards that opened first, busy ones after.
func deviceList(devices []device) []DeviceInfo {
	list := make([]DeviceInfo, 0, len(devices))
	for _, d := range devices {
		list = append(list, DeviceInfo{Name: d.name, Busy: d.failed != 0})
	}
	sort.SliceStable(list, func(i, j int) bool { return !list[i].Busy && list[j].Busy })
	return list
}

var started = time.Now()

func nowSeconds() float64 { return time.Since(started).Seconds() }

// runEngine reads the MIDI keyboards, presses the keys and keeps the window's view up to date.
// It returns once quit is closed, after letting go of every key.
func runEngine(shared *Shared, quit <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	events := make(chan uint32, 4096)
	callback := syscall.NewCallback(func(handle, message, instance, param1, param2 uintptr) uintptr {
		if message == mimData {
			select {
			case events <- uint32(param1):
			default:
			}
		}
		return 0
	})

	names := deviceNames()
	devices := openAll(names, callback)
	translator := NewTranslator()
	inFront := robloxInFront()
	shared.Update(func(v *View) { v.Devices, v.InFront = deviceList(devices), inFront })
	ticks := 0
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-quit:
			if inFront {
				send(translator.ReleaseAll())
			}
			closeAll(devices)
			return

		case message := <-events:
			status, data1, data2 := int(message&0xFF), int(message>>8&0x7F), int(message>>16&0x7F)
			if status >= 0xF0 {
				continue // clock, active sensing and the like
			}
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
					send(translator.ReleaseAll()) // let go of everything as you tab away
				}
				if front != inFront {
					inFront = front
					shared.Update(func(v *View) { v.InFront = front })
				}
			}
			if ticks%400 == 0 { // every 2 s: keyboards plugged in or pulled out
				if current := deviceNames(); strings.Join(current, "\n") != strings.Join(names, "\n") {
					closeAll(devices)
					names = current
					devices = openAll(names, callback)
					now := nowSeconds()
					shared.Update(func(v *View) {
						v.Devices = deviceList(devices)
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
	go runEngine(shared, quit, done)
	runWindow(shared) // returns when the window is closed
	close(quit)
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}
