package main

import "math"

// Turns MIDI into the key presses Vibe Studio's piano reads.
//
// Notes, velocity and sustain use the MidiToQwerty layout (github.com/ArijanJ/miditoqwerty), the
// one Roblox pianos expect:
//   MIDI 36..96   keymap "1!2@34$5..."; a shifted note is Shift down, key down, Shift up
//   MIDI 21..35   Ctrl + "1234567890qwert"
//   MIDI 97..108  Ctrl + "yuiopasdfghj"
//   velocity      Alt + one of 32 keys, before the note
//   sustain       Space held
//
// The wheels use plain keys with no modifier, which Vibe Studio reads while you sit at an instrument:
//   pitch bend    ] one step up, [ one step down, \ back to the middle   (8 steps each way)
//   modulation    = one step up, - one step down, ; off                  (16 steps)

const (
	KShift byte = 1
	KCtrl  byte = 2
	KAlt   byte = 3
	KSpace byte = ' '

	KBendUp    byte = ']'
	KBendDown  byte = '['
	KBendReset byte = '\\'
	KModUp     byte = '='
	KModDown   byte = '-'
	KModReset  byte = ';'
)

type KeyEvent struct {
	Key byte
	Up  bool
}

const (
	keymap        = "1!2@34$5%6^78*9(0qQwWeErtTyYuiIoOpPasSdDfgGhHjJklLzZxcCvVbBnm"
	shiftedDigits = ")!@#$%^&*("
	velocityKeys  = "1234567890qwertyuiopasdfghjklzxc"
	lowKeys       = "1234567890qwert"
	highKeys      = "yuiopasdfghj"
	bendSteps     = 8  // each way
	modSteps      = 16 // from none to full
	wheelGap      = 0.012
)

type combo struct {
	key         byte
	ctrl, shift bool
}

func primary(midi int) combo {
	switch {
	case midi < 36:
		return combo{key: lowKeys[midi-21], ctrl: true}
	case midi > 96:
		return combo{key: highKeys[midi-97], ctrl: true}
	}
	c := keymap[midi-36]
	for d := 0; d < len(shiftedDigits); d++ {
		if shiftedDigits[d] == c {
			return combo{key: byte('0' + d), shift: true}
		}
	}
	if c >= 'A' && c <= 'Z' {
		return combo{key: c + 32, shift: true}
	}
	return combo{key: c}
}

// fold brings any MIDI note onto the 88 keys by octaves.
func fold(midi int) int {
	for midi < 21 {
		midi += 12
	}
	for midi > 108 {
		midi -= 12
	}
	return midi
}

type Translator struct {
	Cuts int // notes ended early because another note needed their key

	keyOwner    map[byte]int
	noteKey     [128]byte
	down        [128]bool
	sostHeld    [128]bool
	sostPending [128]bool
	sost, soft  bool
	pedal       bool

	velStep int
	velAt   float64

	// wheels: where the keyboard's wheel is, and where the game has been stepped to
	bendWant, bendSent int // -8..8
	modWant, modSent   int // 0..16
	wheelAt            float64
}

func NewTranslator() *Translator {
	return &Translator{keyOwner: map[byte]int{}, velAt: -10, wheelAt: -10}
}

func (t *Translator) free(k byte) bool {
	_, held := t.keyOwner[k]
	return !held
}

func (t *Translator) lift(midi int, ev []KeyEvent) []KeyEvent {
	if k := t.noteKey[midi]; k != 0 {
		ev = append(ev, KeyEvent{k, true})
		delete(t.keyOwner, k)
		t.noteKey[midi] = 0
	}
	return ev
}

func (t *Translator) NoteOn(midi, velocity int, now float64) []KeyEvent {
	m := fold(midi)
	var ev []KeyEvent
	ev = t.lift(m, ev) // struck again while still held
	t.down[m] = true
	t.sostPending[m] = false

	c := primary(m)
	if owner, held := t.keyOwner[c.key]; held {
		// two notes share this physical key (1 and !, or Ctrl+1): the older one has to end
		ev = t.lift(owner, ev)
		t.Cuts++
	}

	if t.soft {
		velocity = velocity * 65 / 100
	}
	step := (velocity + 3) / 4
	if step < 1 {
		step = 1
	} else if step > 32 {
		step = 32
	}
	if step != t.velStep || now-t.velAt > 2 {
		if k := t.velocityKey(step, c.key); k != 0 {
			ev = append(ev, KeyEvent{KAlt, false}, KeyEvent{k, false}, KeyEvent{KAlt, true}, KeyEvent{k, true})
			t.velStep, t.velAt = step, now
		}
	}

	if c.ctrl {
		ev = append(ev, KeyEvent{KCtrl, false})
	}
	if c.shift {
		ev = append(ev, KeyEvent{KShift, false})
	}
	ev = append(ev, KeyEvent{c.key, false})
	if c.shift {
		ev = append(ev, KeyEvent{KShift, true})
	}
	if c.ctrl {
		ev = append(ev, KeyEvent{KCtrl, true})
	}
	t.keyOwner[c.key] = m
	t.noteKey[m] = c.key
	return ev
}

// velocityKey finds the nearest velocity step whose key can be tapped right now. It never uses
// r or z: Alt+R and Alt+Z are graphics-driver overlay hotkeys.
func (t *Translator) velocityKey(step int, noteKey byte) byte {
	for d := 0; d < 32; d++ {
		for _, s := range [2]int{step - d, step + d} {
			if s < 1 || s > 32 {
				continue
			}
			k := velocityKeys[s-1]
			if k != 'r' && k != 'z' && k != noteKey && t.free(k) {
				return k
			}
		}
	}
	return 0
}

func (t *Translator) NoteOff(midi int) []KeyEvent {
	m := fold(midi)
	t.down[m] = false
	if t.sost && t.sostHeld[m] {
		t.sostPending[m] = true
		return nil
	}
	return t.lift(m, nil)
}

func (t *Translator) Control(cc, value int) []KeyEvent {
	on := value >= 64
	switch cc {
	case 64: // sustain
		if on != t.pedal {
			t.pedal = on
			return []KeyEvent{{KSpace, !on}}
		}
	case 66: // sostenuto: holds only the notes that were down when it was pressed
		if on && !t.sost {
			t.sost = true
			t.sostHeld = t.down
		} else if !on && t.sost {
			t.sost = false
			var ev []KeyEvent
			for m := range t.sostPending {
				if t.sostPending[m] && !t.down[m] {
					ev = t.lift(m, ev)
				}
			}
			t.sostHeld = [128]bool{}
			t.sostPending = [128]bool{}
			return ev
		}
	case 67: // soft pedal
		t.soft = on
	case 1: // modulation wheel
		t.modWant = (value*modSteps + 63) / 127
	case 120, 123: // all sound off / all notes off
		return t.releaseKeys()
	}
	return nil
}

// Bend takes the 14-bit pitch bend value (8192 = centre).
func (t *Translator) Bend(value int) {
	level := int(math.Round(float64(value-8192) / 8191 * bendSteps))
	if level < -bendSteps {
		level = -bendSteps
	} else if level > bendSteps {
		level = bendSteps
	}
	t.bendWant = level
}

func tap(k byte) []KeyEvent {
	return []KeyEvent{{k, false}, {k, true}}
}

// Tick walks the game's bend and modulation toward the wheels, one key tap at a time and at
// most one every 12 ms. Coming back to rest is a single tap, so the two can't drift apart.
func (t *Translator) Tick(now float64) []KeyEvent {
	if now-t.wheelAt < wheelGap {
		return nil
	}
	var ev []KeyEvent
	switch {
	case t.bendWant == 0 && t.bendSent != 0:
		ev, t.bendSent = tap(KBendReset), 0
	case t.bendWant > t.bendSent:
		ev, t.bendSent = tap(KBendUp), t.bendSent+1
	case t.bendWant < t.bendSent:
		ev, t.bendSent = tap(KBendDown), t.bendSent-1
	case t.modWant == 0 && t.modSent != 0:
		ev, t.modSent = tap(KModReset), 0
	case t.modWant > t.modSent:
		ev, t.modSent = tap(KModUp), t.modSent+1
	case t.modWant < t.modSent:
		ev, t.modSent = tap(KModDown), t.modSent-1
	}
	if ev != nil {
		t.wheelAt = now
	}
	return ev
}

func (t *Translator) releaseKeys() []KeyEvent {
	var ev []KeyEvent
	for k := range t.keyOwner {
		ev = append(ev, KeyEvent{k, true})
	}
	if t.pedal {
		ev = append(ev, KeyEvent{KSpace, true})
	}
	t.keyOwner = map[byte]int{}
	t.noteKey = [128]byte{}
	t.down = [128]bool{}
	t.sostHeld = [128]bool{}
	t.sostPending = [128]bool{}
	t.sost, t.pedal = false, false
	t.velStep = 0
	return ev
}

// ReleaseAll lets go of every key as Roblox loses focus. The game puts its wheels back to rest
// when that happens, so ours start from rest again too.
func (t *Translator) ReleaseAll() []KeyEvent {
	ev := t.releaseKeys()
	t.bendSent, t.modSent = 0, 0
	return ev
}
