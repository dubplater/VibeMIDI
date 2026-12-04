package main

import (
	"reflect"
	"testing"
)

func TestSplitMIDI(t *testing.T) {
	var got []uint32
	splitMIDI([]byte{
		0x90, 60, 100, // note on
		0xF8,        // clock
		0x80, 60, 0, // note off
		0xF0, 1, 2, 3, 0xF7, // sysex
		0xB0, 64, 127, // pedal
		0xC0, 5, // program change (one data byte)
		0xE0, 0, 64, // bend
		0x90, 61, // cut short
	}, func(m uint32) { got = append(got, m) })
	want := []uint32{0x90 | 60<<8 | 100<<16, 0x80 | 60<<8, 0xB0 | 64<<8 | 127<<16, 0xC0 | 5<<8, 0xE0 | 64<<16}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %x, want %x", got, want)
	}
}
