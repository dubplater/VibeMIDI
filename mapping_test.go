package main

import (
	"math/rand"
	"strings"
	"testing"
)

// A port of the game's key handling (OGPianoClient onKeyDown / InputEnded), notes as MIDI numbers.
type game struct {
	ctrl, alt, shift bool
	heldBy           map[byte]int
	holders          map[int]int
	pedal            bool
	waiting          map[int]bool
	sounding         map[int]bool
	velocity         int
	velKeys          map[byte]bool
	bend, mod        int
	strikes          [][2]int
}

func newGame() *game {
	return &game{heldBy: map[byte]int{}, holders: map[int]int{}, waiting: map[int]bool{}, sounding: map[int]bool{}, velKeys: map[byte]bool{}, velocity: 32}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	} else if v > hi {
		return hi
	}
	return v
}

func (g *game) lift(key byte) {
	note, ok := g.heldBy[key]
	if !ok {
		return
	}
	delete(g.heldBy, key)
	g.holders[note]--
	if g.holders[note] > 0 {
		return
	}
	if g.pedal {
		g.waiting[note] = true
	} else {
		g.sounding[note] = false
	}
}

func (g *game) feed(e KeyEvent) {
	switch e.Key {
	case KCtrl:
		g.ctrl = !e.Up
		return
	case KAlt:
		g.alt = !e.Up
		return
	case KShift:
		g.shift = !e.Up
		return
	case KSpace:
		g.pedal = !e.Up
		if e.Up {
			for n := range g.waiting {
				g.sounding[n] = false
			}
			g.waiting = map[int]bool{}
		}
		return
	}
	if e.Up {
		if g.velKeys[e.Key] {
			delete(g.velKeys, e.Key)
			return
		}
		g.lift(e.Key)
		return
	}
	switch e.Key {
	case KBendDown:
		g.bend = clamp(g.bend-1, -bendSteps, bendSteps)
		return
	case KBendUp:
		g.bend = clamp(g.bend+1, -bendSteps, bendSteps)
		return
	case KBendReset:
		g.bend = 0
		return
	case KModDown:
		g.mod = clamp(g.mod-1, 0, modSteps)
		return
	case KModUp:
		g.mod = clamp(g.mod+1, 0, modSteps)
		return
	case KModReset:
		g.mod = 0
		return
	}
	note := 0
	switch {
	case g.alt:
		g.velKeys[e.Key] = true
		if i := strings.IndexByte(velocityKeys, e.Key); i >= 0 {
			g.velocity = i + 1
		}
		return
	case g.ctrl:
		if i := strings.IndexByte(lowKeys, e.Key); i >= 0 {
			note = 21 + i
		} else if i := strings.IndexByte(highKeys, e.Key); i >= 0 {
			note = 97 + i
		}
	default:
		c := e.Key
		if g.shift {
			if c >= '0' && c <= '9' {
				c = shiftedDigits[c-'0']
			} else {
				c -= 32
			}
		}
		if i := strings.IndexByte(keymap, c); i >= 0 {
			note = 36 + i
		}
	}
	if note == 0 {
		return
	}
	if _, ok := g.heldBy[e.Key]; ok {
		g.lift(e.Key)
	}
	g.heldBy[e.Key] = note
	g.holders[note]++
	delete(g.waiting, note)
	g.sounding[note] = true
	g.strikes = append(g.strikes, [2]int{note, g.velocity})
}

func (g *game) run(ev []KeyEvent) {
	for _, e := range ev {
		g.feed(e)
	}
}

func TestEveryNote(t *testing.T) {
	for midi := 21; midi <= 108; midi++ {
		tr, g := NewTranslator(), newGame()
		for _, vel := range []int{1, 40, 56, 100, 120, 127} {
			g.run(tr.NoteOn(midi, vel, 0))
			if !g.sounding[midi] || len(g.heldBy) != 1 {
				t.Fatalf("note %d did not sound", midi)
			}
			want := (vel + 3) / 4
			if d := g.velocity - want; d < -1 || d > 1 {
				t.Fatalf("note %d velocity %d: game has step %d, want %d", midi, vel, g.velocity, want)
			}
			g.run(tr.NoteOff(midi))
			if g.sounding[midi] || g.ctrl || g.alt || g.shift {
				t.Fatalf("note %d did not end cleanly", midi)
			}
		}
	}
}

func TestRandomPlaying(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	tr, g := NewTranslator(), newGame()
	now, strikes := 0.0, 0
	var held []int
	for i := 0; i < 300000; i++ {
		now += 0.01
		r := rng.Intn(100)
		switch {
		case r < 45 && len(held) < 10:
			m := 36 + rng.Intn(49)
			if rng.Intn(6) == 0 {
				m = 21 + rng.Intn(88)
			}
			g.run(tr.NoteOn(m, 1+rng.Intn(127), now))
			strikes++
			last := g.strikes[len(g.strikes)-1]
			if len(g.strikes) != strikes || last[0] != m {
				t.Fatalf("step %d: struck %d, game heard %v", i, m, last)
			}
			held = append(held, m)
		case r < 90 && len(held) > 0:
			j := rng.Intn(len(held))
			g.run(tr.NoteOff(held[j]))
			held = append(held[:j], held[j+1:]...)
		case r < 94:
			g.run(tr.Control(64, rng.Intn(2)*127))
		case r < 96:
			g.run(tr.Control(66, rng.Intn(2)*127))
		case r < 98:
			tr.Bend(rng.Intn(3) * 8191)
			tr.Control(1, rng.Intn(128))
		}
		g.run(tr.Tick(now))
		if len(g.heldBy) != len(tr.keyOwner) {
			t.Fatalf("step %d: game holds %d keys, translator %d", i, len(g.heldBy), len(tr.keyOwner))
		}
		for k, m := range tr.keyOwner {
			if g.heldBy[k] != m {
				t.Fatalf("step %d: key %c is note %d in the game, %d here", i, k, g.heldBy[k], m)
			}
		}
		if g.ctrl || g.alt || g.shift || g.pedal != tr.pedal {
			t.Fatalf("step %d: modifier or pedal left in the wrong state", i)
		}
		if g.bend != tr.bendSent || g.mod != tr.modSent {
			t.Fatalf("step %d: wheels: game %d/%d, translator %d/%d", i, g.bend, g.mod, tr.bendSent, tr.modSent)
		}
	}
	g.run(tr.ReleaseAll())
	for n, on := range g.sounding {
		if on {
			t.Fatalf("note %d still sounding after release", n)
		}
	}
	t.Logf("%d notes, %d ended early by a shared key (%.2f%%)", strikes, tr.Cuts, 100*float64(tr.Cuts)/float64(strikes))
}

func TestWheels(t *testing.T) {
	tr, g := NewTranslator(), newGame()
	now := 0.0
	settle := func() int {
		taps := 0
		for i := 0; i < 100; i++ {
			now += 0.005
			ev := tr.Tick(now)
			taps += len(ev) / 2
			g.run(ev)
		}
		return taps
	}
	for _, c := range []struct{ value, level, taps int }{{16383, 8, 8}, {8192, 0, 1}, {0, -8, 8}, {4096, -4, 4}, {8192, 0, 1}, {12288, 4, 4}} {
		tr.Bend(c.value)
		if taps := settle(); g.bend != c.level || taps != c.taps {
			t.Fatalf("bend %d: game %d after %d taps, want %d after %d", c.value, g.bend, taps, c.level, c.taps)
		}
	}
	for _, c := range []struct{ value, level int }{{127, 16}, {64, 8}, {0, 0}, {20, 3}} {
		tr.Control(1, c.value)
		if settle(); g.mod != c.level {
			t.Fatalf("modulation %d: game %d want %d", c.value, g.mod, c.level)
		}
	}
}
