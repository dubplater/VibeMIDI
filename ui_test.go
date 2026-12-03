package main

import (
	"image"
	"image/png"
	"os"
	"testing"
)

func savePNG(t *testing.T, c *Canvas, path string) {
	img := image.NewNRGBA(image.Rect(0, 0, c.W, c.H))
	for i := 0; i < c.W*c.H; i++ {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] = c.Pix[i*4+2], c.Pix[i*4+1], c.Pix[i*4], 255
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	png.Encode(f, img)
}

func TestRender(t *testing.T) {
	s := &Shared{}
	now := 10.0
	s.Update(func(v *View) {
		v.Devices = []DeviceInfo{{Name: "Roland Digital Piano"}}
		v.InFront = true
		for i, m := range []int{36, 43, 52, 60, 63, 67, 70, 74} {
			v.NoteOn(m, 40+i*12, now-1.4+float64(i)*0.12)
		}
		for _, m := range []int{48, 55, 58, 62, 65, 72, 77, 79, 84, 90} {
			v.NoteOn(m, 70, now-2.2+float64(m%7)*0.2)
			v.NoteOff(m, now-1.9+float64(m%7)*0.2+float64(m%3)*0.15)
		}
		v.NoteOn(21, 90, now-0.3)
		v.NoteOn(108, 110, now-0.2)
		v.LastVelAt = now - 0.2
		v.Pedal, v.Bend, v.Mod, v.Notes = true, 0.5, 0.375, 1284
	})
	c := NewCanvas(winW, winH)
	v := s.Snapshot(now)
	Render(c, &v, now)
	if out := os.Getenv("VIBEMIDI_SHOT"); out != "" {
		savePNG(t, c, out+"_playing.png")
	}
	// the empty state, and every key down at once, must draw without going out of bounds
	empty := View{}
	Render(c, &empty, 0)
	if out := os.Getenv("VIBEMIDI_SHOT"); out != "" {
		savePNG(t, c, out+"_idle.png")
	}
	full := View{Devices: []DeviceInfo{{Name: "A very long MIDI device name that goes on and on", Busy: false}, {Name: "two"}}, Bend: -1, Mod: 1, Sost: true, Soft: true, LastNote: "C#-1", LastKeys: "Shift + q", Notes: 123456}
	for m := 0; m < 128; m++ {
		full.NoteOn(m, 127, 0)
	}
	Render(c, &full, 1)
	if out := os.Getenv("VIBEMIDI_SHOT"); out != "" {
		savePNG(t, c, out+"_full.png")
	}
}

func BenchmarkRender(b *testing.B) {
	c := NewCanvas(winW, winH)
	v := View{}
	for m := 30; m < 90; m += 3 {
		v.NoteOn(m, 90, 0)
	}
	for i := 0; i < b.N; i++ {
		Render(c, &v, 1)
	}
}
