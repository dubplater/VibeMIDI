package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/png"
	"math"
	"sync"
)

// The whole window is drawn here, in plain Go, into a pixel buffer. The Windows side only
// copies the buffer to the screen, so the same drawing can be checked anywhere.

const (
	winW = 1096
	winH = 432

	kbX, kbY, kbH  = 28, 306, 98 // keyboard: 52 white keys, 20 px apart
	blackH         = 60
	wfTop, wfBot   = 166, 300 // falling-note area above the keys
	wfSeconds      = 2.4
	cardY, cardH   = 86, 66
	maxBarsOnShow  = 400
	velocityFadeIn = 1.6
)

//go:embed assets/font_title.png
var fontTitlePNG []byte

//go:embed assets/font_body.png
var fontBodyPNG []byte

//go:embed assets/font_small.png
var fontSmallPNG []byte

//go:embed assets/icon44.png
var iconPNG []byte

type fontMetrics struct {
	height, ascent, pad int
	x, w                []int
	adv                 []float64
}

type font struct {
	m      fontMetrics
	alpha  []byte
	stride int
}

func loadFont(data []byte, m fontMetrics) *font {
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		panic(err)
	}
	b := img.Bounds()
	f := &font{m: m, stride: b.Dx(), alpha: make([]byte, b.Dx()*b.Dy())}
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, _, _, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			f.alpha[y*f.stride+x] = byte(r >> 8)
		}
	}
	return f
}

var (
	fontTitle = loadFont(fontTitlePNG, fontTitleMetrics)
	fontBody  = loadFont(fontBodyPNG, fontBodyMetrics)
	fontSmall = loadFont(fontSmallPNG, fontSmallMetrics)
	iconImage = func() image.Image {
		img, err := png.Decode(bytes.NewReader(iconPNG))
		if err != nil {
			panic(err)
		}
		return img
	}()
)

type rgb struct{ r, g, b uint8 }

var (
	colBgTop    = rgb{20, 13, 36}
	colBgBottom = rgb{36, 23, 66}
	colPanel    = rgb{44, 32, 78}
	colWell     = rgb{15, 10, 28}
	colTrack    = rgb{28, 19, 52}
	colCream    = rgb{255, 232, 170}
	colText     = rgb{236, 224, 255}
	colDim      = rgb{158, 138, 208}
	colAccent   = rgb{168, 120, 255}
	colPink     = rgb{255, 150, 226}
	colGreen    = rgb{120, 230, 160}
	colAmber    = rgb{255, 190, 90}
	colGrey     = rgb{112, 98, 144}
	colWhiteKey = rgb{255, 246, 224}
	colKeyShade = rgb{214, 198, 226}
	colBlackKey = rgb{30, 18, 56}
)

func mix(a, b rgb, t float64) rgb {
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	l := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return rgb{l(a.r, b.r), l(a.g, b.g), l(a.b, b.b)}
}

// Canvas is a top-down BGRA pixel buffer, the layout Windows copies straight to a window.
type Canvas struct {
	W, H int
	Pix  []byte
}

func NewCanvas(w, h int) *Canvas { return &Canvas{W: w, H: h, Pix: make([]byte, w*h*4)} }

func (c *Canvas) blend(x, y int, col rgb, a float64) {
	if x < 0 || y < 0 || x >= c.W || y >= c.H || a <= 0 {
		return
	}
	i := (y*c.W + x) * 4
	if a >= 1 {
		c.Pix[i], c.Pix[i+1], c.Pix[i+2], c.Pix[i+3] = col.b, col.g, col.r, 255
		return
	}
	c.Pix[i] = uint8(float64(c.Pix[i]) + (float64(col.b)-float64(c.Pix[i]))*a)
	c.Pix[i+1] = uint8(float64(c.Pix[i+1]) + (float64(col.g)-float64(c.Pix[i+1]))*a)
	c.Pix[i+2] = uint8(float64(c.Pix[i+2]) + (float64(col.r)-float64(c.Pix[i+2]))*a)
	c.Pix[i+3] = 255
}

func (c *Canvas) gradient(x0, y0, x1, y1 int, top, bottom rgb) {
	for y := y0; y < y1; y++ {
		col := mix(top, bottom, float64(y-y0)/float64(y1-y0-1))
		for x := x0; x < x1; x++ {
			c.blend(x, y, col, 1)
		}
	}
}

// round fills a rounded rectangle with smooth edges; clipTop / clipBot limit the rows drawn.
func (c *Canvas) round(x, y, w, h, r float64, col rgb, a float64) {
	c.roundClip(x, y, w, h, r, col, a, 0, c.H)
}

func (c *Canvas) roundClip(x, y, w, h, r float64, col rgb, a float64, clipTop, clipBot int) {
	if w <= 0 || h <= 0 {
		return
	}
	r = math.Min(r, math.Min(w, h)/2)
	cx, cy := x+w/2, y+h/2
	y0, y1 := int(math.Floor(y)), int(math.Ceil(y+h))
	if y0 < clipTop {
		y0 = clipTop
	}
	if y1 > clipBot {
		y1 = clipBot
	}
	for py := y0; py < y1; py++ {
		for px := int(math.Floor(x)); px < int(math.Ceil(x+w)); px++ {
			qx := math.Abs(float64(px)+0.5-cx) - (w/2 - r)
			qy := math.Abs(float64(py)+0.5-cy) - (h/2 - r)
			d := math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
			if cov := 0.5 - d; cov > 0 {
				c.blend(px, py, col, a*math.Min(cov, 1))
			}
		}
	}
}

func (f *font) width(s string) float64 {
	w := 0.0
	for _, ch := range s {
		if ch < 32 || ch > 126 {
			ch = '?'
		}
		w += f.m.adv[ch-32]
	}
	return w
}

// text draws s with its top-left at x, y and returns the x where it ended.
func (c *Canvas) text(f *font, x, y float64, s string, col rgb, a float64) float64 {
	for _, ch := range s {
		if ch < 32 || ch > 126 {
			ch = '?'
		}
		g := int(ch - 32)
		gx, gw := f.m.x[g], f.m.w[g]
		ox := int(math.Round(x)) - f.m.pad
		for row := 0; row < f.m.height; row++ {
			for col2 := 0; col2 < gw; col2++ {
				if v := f.alpha[row*f.stride+gx+col2]; v != 0 {
					c.blend(ox+col2, int(y)+row, col, a*float64(v)/255)
				}
			}
		}
		x += f.m.adv[g]
	}
	return x
}

func (c *Canvas) image(img image.Image, x, y int) {
	b := img.Bounds()
	for py := 0; py < b.Dy(); py++ {
		for px := 0; px < b.Dx(); px++ {
			r, g, bl, a := img.At(b.Min.X+px, b.Min.Y+py).RGBA()
			if a == 0 {
				continue
			}
			// un-premultiply
			col := rgb{uint8(r * 255 / a), uint8(g * 255 / a), uint8(bl * 255 / a)}
			c.blend(x+px, y+py, col, float64(a)/65535)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// What the window shows

type Bar struct {
	Midi, Vel  int
	Start, End float64 // End < 0 while the key is still down
}

type DeviceInfo struct {
	Name string
	Busy bool // another program has it open
}

type View struct {
	Devices           []DeviceInfo
	InFront           bool
	Down              [128]int // velocity while a key is down, 0 when up
	Pedal, Sost, Soft bool
	Bend              float64 // -1..1
	Mod               float64 // 0..1
	LastVel           int
	LastVelAt         float64
	LastNote          string
	LastKeys          string
	Notes             int
	Bars              []Bar
	Warning           string // shown in place of the Roblox status: something is stopping the key presses
}

// Shared is the view plus the lock both sides take: the MIDI side writes, the window reads.
type Shared struct {
	mu  sync.Mutex
	v   View
	ver uint64
}

func (s *Shared) Update(fn func(v *View)) {
	s.mu.Lock()
	fn(&s.v)
	s.ver++
	s.mu.Unlock()
}

// Version changes every time the view does, so the window knows when to redraw.
func (s *Shared) Version() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ver
}

func (s *Shared) Snapshot(now float64) View {
	s.mu.Lock()
	defer s.mu.Unlock()
	// forget bars that have scrolled away
	keep := s.v.Bars[:0]
	for _, b := range s.v.Bars {
		if b.End < 0 || now-b.End < wfSeconds+0.2 {
			keep = append(keep, b)
		}
	}
	if len(keep) > maxBarsOnShow {
		keep = keep[len(keep)-maxBarsOnShow:]
	}
	s.v.Bars = keep
	v := s.v
	v.Bars = append([]Bar(nil), keep...)
	v.Devices = append([]DeviceInfo(nil), s.v.Devices...)
	return v
}

var noteNames = [12]string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}

func noteName(midi int) string { return fmt.Sprintf("%s%d", noteNames[midi%12], midi/12-1) }

// keysFor says which computer keys a note presses, for the read-out.
func keysFor(midi int) string {
	c := primary(fold(midi))
	k := string(rune(c.key))
	switch {
	case c.ctrl:
		return "Ctrl + " + k
	case c.shift:
		return "Shift + " + k
	}
	return k
}

func (v *View) NoteOn(midi, vel int, now float64) {
	m := fold(midi)
	v.NoteOff(midi, now)
	v.Down[m] = vel
	v.LastVel, v.LastVelAt = vel, now
	v.LastNote, v.LastKeys = noteName(m), keysFor(m)
	v.Bars = append(v.Bars, Bar{Midi: m, Vel: vel, Start: now, End: -1})
}

func (v *View) NoteOff(midi int, now float64) {
	m := fold(midi)
	if v.Down[m] == 0 {
		return
	}
	v.Down[m] = 0
	for i := len(v.Bars) - 1; i >= 0; i-- {
		if v.Bars[i].Midi == m && v.Bars[i].End < 0 {
			v.Bars[i].End = now
			break
		}
	}
}

func (v *View) AllOff(now float64) {
	for m := range v.Down {
		if v.Down[m] != 0 {
			v.NoteOff(m, now)
		}
	}
	v.Pedal, v.Sost, v.Soft = false, false, false
}

// ---------------------------------------------------------------------------------------------
// Keyboard geometry

var (
	whiteIndex [128]int
	isBlack    [128]bool
)

func init() {
	idx := 0
	for m := 21; m <= 108; m++ {
		switch m % 12 {
		case 1, 3, 6, 8, 10:
			isBlack[m] = true
			whiteIndex[m] = idx // the white key to its right
		default:
			whiteIndex[m] = idx
			idx++
		}
	}
}

func keySpan(m int) (x, w float64) {
	if isBlack[m] {
		return float64(kbX + whiteIndex[m]*20 - 6), 12
	}
	return float64(kbX + whiteIndex[m]*20), 19
}

func noteColour(vel int) rgb { return mix(colAccent, colPink, float64(vel-20)/90) }

// ---------------------------------------------------------------------------------------------

func (c *Canvas) pill(x, y float64, dot rgb, label string, right bool) float64 {
	w := 34 + fontBody.width(label) + 14
	if right {
		x -= w
	}
	c.round(x, y, w, 30, 15, colPanel, 1)
	c.round(x+12, y+10, 10, 10, 5, dot, 1)
	c.text(fontBody, x+30, y+5, label, colText, 1)
	return x
}

func (c *Canvas) meter(x, y, w, from, to float64, col rgb) {
	c.round(x, y, w, 10, 5, colTrack, 1)
	a, b := x+w*math.Min(from, to), x+w*math.Max(from, to)
	if b-a > 0.5 {
		c.round(a, y, math.Max(b-a, 10), 10, 5, col, 1)
	}
}

// Everything that never changes is drawn once and copied in at the start of each frame.
var staticLayer []byte

var cards = []struct {
	x, w  float64
	title string
}{{28, 220, "VELOCITY"}, {260, 250, "PEDALS"}, {522, 190, "PITCH BEND"}, {724, 190, "MODULATION"}, {926, 142, "LAST NOTE"}}

func (c *Canvas) whiteKey(m int, col rgb) {
	kx, kw := keySpan(m)
	c.round(kx, kbY, kw, kbH, 3, col, 1)
	c.round(kx, kbY+kbH-7, kw, 7, 3, mix(col, colKeyShade, 0.6), 1)
	if m%12 == 0 {
		label := noteName(m)
		c.text(fontSmall, kx+(kw-fontSmall.width(label))/2, kbY+kbH-24, label, colGrey, 0.9)
	}
}

func (c *Canvas) blackKey(m int, col rgb) {
	kx, kw := keySpan(m)
	c.round(kx, kbY, kw, blackH, 3, col, 1)
	c.round(kx, kbY, kw, 4, 0, col, 1) // square top, against the felt strip
}

func drawStatic(c *Canvas) {
	c.gradient(0, 0, c.W, c.H, colBgTop, colBgBottom)
	c.image(iconImage, 28, 20)
	c.text(fontTitle, 84, 14, "VibeMIDI", colCream, 1)
	c.text(fontSmall, 85, 48, "your MIDI keyboard, playing Vibe Studio", colDim, 1)
	for _, k := range cards {
		c.round(k.x, cardY, k.w, cardH, 12, colPanel, 1)
		c.text(fontSmall, k.x+14, cardY+9, k.title, colDim, 1)
	}
	c.round(kbX-6, wfTop-6, 52*20+11, wfBot-wfTop+12, 10, colWell, 1)
	c.round(kbX-6, kbY-8, 52*20+11, kbH+14, 8, colWell, 1)
	c.round(kbX-1, kbY-4, 52*20+1, 4, 2, colAccent, 0.9)
	for m := 21; m <= 108; m++ {
		if !isBlack[m] {
			c.whiteKey(m, colWhiteKey)
		}
	}
	for m := 21; m <= 108; m++ {
		if isBlack[m] {
			c.blackKey(m, colBlackKey)
		}
	}
}

func Render(c *Canvas, v *View, now float64) {
	if len(staticLayer) != len(c.Pix) {
		base := NewCanvas(c.W, c.H)
		drawStatic(base)
		staticLayer = base.Pix
	}
	copy(c.Pix, staticLayer)

	// status pills, right to left
	x := float64(winW - 28)
	if v.Warning != "" {
		x = c.pill(x, 26, colAmber, v.Warning, true)
	} else if v.InFront {
		x = c.pill(x, 26, colPink, "Sending to Roblox", true)
	} else {
		x = c.pill(x, 26, colGrey, "Click the Roblox window to play", true)
	}
	switch {
	case len(v.Devices) == 0:
		c.pill(x-10, 26, colAmber, "No MIDI keyboard found", true)
	default:
		d := v.Devices[0]
		label := d.Name
		if len(label) > 30 {
			label = label[:29] + "."
		}
		if len(v.Devices) > 1 {
			label += fmt.Sprintf("  +%d", len(v.Devices)-1)
		}
		dot := colGreen
		if d.Busy {
			dot, label = colAmber, "Keyboard is open in another app"
		}
		c.pill(x-10, 26, dot, label, true)
	}

	// velocity
	cx := cards[0].x
	level := float64(v.LastVel) / 127 * math.Max(0, 1-(now-v.LastVelAt)/velocityFadeIn)
	c.meter(cx+14, cardY+38, 150, 0, level, noteColour(v.LastVel))
	num := fmt.Sprint(v.LastVel)
	c.text(fontBody, cx+206-fontBody.width(num), cardY+31, num, colText, 1)

	// pedals
	px := cards[1].x + 14
	for _, p := range []struct {
		name string
		on   bool
	}{{"SUSTAIN", v.Pedal}, {"SOSTENUTO", v.Sost}, {"SOFT", v.Soft}} {
		w := fontSmall.width(p.name) + 18
		bg, fg := colTrack, colDim
		if p.on {
			bg, fg = colAccent, colWell
		}
		c.round(px, cardY+31, w, 22, 11, bg, 1)
		c.text(fontSmall, px+9, cardY+34, p.name, fg, 1)
		px += w + 8
	}

	// wheels
	cx = cards[2].x
	c.meter(cx+14, cardY+38, 162, 0.5, 0.5+v.Bend/2, colPink)
	c.round(cx+14+81-1, cardY+34, 2, 18, 1, colDim, 1)
	c.meter(cards[3].x+14, cardY+38, 162, 0, v.Mod, colAccent)

	// last note
	cx = cards[4].x
	if v.LastNote != "" {
		end := c.text(fontBody, cx+14, cardY+31, v.LastNote, colCream, 1)
		c.text(fontSmall, end+10, cardY+34, v.LastKeys, colDim, 1)
	} else {
		c.text(fontSmall, cx+14, cardY+34, "play something", colDim, 1)
	}
	count := fmt.Sprint(v.Notes)
	c.text(fontSmall, cx+128-fontSmall.width(count), cardY+9, count, colDim, 1)

	// falling notes
	speed := float64(wfBot-wfTop) / wfSeconds
	for _, b := range v.Bars {
		bottom := float64(wfBot)
		if b.End >= 0 {
			bottom -= (now - b.End) * speed
		}
		top := float64(wfBot) - (now-b.Start)*speed
		if bottom <= wfTop || bottom-top < 1 {
			continue
		}
		kx, kw := keySpan(b.Midi)
		if !isBlack[b.Midi] {
			kx, kw = kx+3, kw-6
		}
		c.roundClip(kx, top, kw, bottom-top, 4, noteColour(b.Vel), 0.95, wfTop, wfBot)
	}

	// keys that are down, then the black keys next to them (they sit on top of the white ones)
	var again [130]bool
	for m := 21; m <= 108; m++ {
		if vel := v.Down[m]; vel > 0 {
			if isBlack[m] {
				again[m] = true
			} else {
				c.whiteKey(m, mix(mix(colWhiteKey, colAccent, 0.55), colPink, float64(vel-20)/90))
				again[m-1], again[m+1] = true, true
			}
		}
	}
	for m := 22; m <= 107; m++ {
		if again[m] && isBlack[m] {
			col := colBlackKey
			if vel := v.Down[m]; vel > 0 {
				col = noteColour(vel)
			}
			c.blackKey(m, col)
		}
	}
}

// Animating says whether the picture is still changing by itself (falling notes, the fading meter).
func (v *View) Animating(now float64) bool {
	return len(v.Bars) > 0 || now-v.LastVelAt < velocityFadeIn+0.1
}
