<img src="icon.png" width="96" align="right" alt="">

# VibeMIDI

Play [Vibe Studio](https://www.roblox.com/games/109136047174472) on Roblox with a real MIDI keyboard.

VibeMIDI listens to your MIDI keyboard and presses the matching computer keys for you, using the layout the game's piano reads. Its window lights up the keys you play.

![The VibeMIDI window](screenshot.png)

## Use it

**Windows**

1. Download [VibeMIDI.exe](https://github.com/dubplater/VibeMIDI/raw/main/VibeMIDI.exe).
2. Plug in your MIDI keyboard and switch it on.
3. Run `VibeMIDI.exe`. Its window shows your keyboard's name.
4. Open Vibe Studio, sit down at any instrument, and play.

**macOS** (new: a first build, for macOS 11 or later, Apple silicon and Intel)

1. Download [VibeMIDI-mac.zip](https://github.com/dubplater/VibeMIDI/raw/main/VibeMIDI-mac.zip) and unzip it.
2. Move `VibeMIDI.app` into your **Applications** folder and open it from there. The app is not signed, so macOS blocks it the first time: open **System Settings > Privacy & Security** and choose **Open Anyway**.
3. macOS asks to let VibeMIDI control your computer; it needs that to press keys for you. If the VibeMIDI window says **Keys blocked: click here to allow VibeMIDI**, click it: the right settings page opens, and you switch VibeMIDI on there. The message goes away by itself once it is allowed.
4. Plug in your MIDI keyboard, open Vibe Studio, sit down at any instrument, and play.

If the window says **Sending to Roblox** but no notes play, open the **VibeMIDI** menu at the top of the screen and tick **Send Keys Directly to Roblox**. It is remembered for next time.

Still nothing? Open TextEdit, choose **Type a Test in 4 Seconds** from the **VibeMIDI** menu and click into the TextEdit page. If `vibemidi works` is not typed, macOS is blocking the keys: in **System Settings > Privacy & Security > Accessibility**, select VibeMIDI, remove it with the minus button, then reopen VibeMIDI and allow it again. Do the same after downloading a newer VibeMIDI.

The Mac version is brand new. If something doesn't work, tell us in the Discord.

## What goes through

- All 88 keys (notes outside that range are moved in by octaves)
- How hard you hit the keys (32 steps)
- Sustain, sostenuto and soft pedals
- Pitch bend and modulation wheels (these act on the Poly Synth sound)

## Good to know

- Keys are only sent while the Roblox window is in front.
- Only play while you are sitting at an instrument. If the chat box is open, your notes get typed into it.
- Windows and macOS. Nothing to install; close the window to stop.
- The app is not signed, so Windows may show "Windows protected your PC" the first time. Choose **More info**, then **Run anyway**.
- "another program is using it" next to your keyboard means a DAW or another app has it open.

## Build it yourself

Needs [Go](https://go.dev/dl/) 1.21 or newer. No other dependencies.

```
go test ./...
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w -H windowsgui" -o VibeMIDI.exe .
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o VibeMIDI .   # or GOARCH=amd64
```

`rsrc_windows_amd64.syso` holds the icon; `python mkres.py` rebuilds it from `VibeMIDI.ico`. `python gen_assets.py` rebuilds the baked font (Poppins, SIL Open Font License) and icon in `assets/`.

## How it works

`mapping.go` turns MIDI messages into key presses, `main_windows.go` reads MIDI devices and sends the keys, and `ui.go` draws the window (`window_windows.go` puts it on screen). On macOS, `main_darwin.go` and `window_darwin.go` do the same jobs with CoreMIDI, Quartz events and AppKit, called through [purego](https://github.com/ebitengine/purego) so no C compiler is needed. Notes, velocity and sustain use the [MidiToQwerty](https://github.com/ArijanJ/miditoqwerty) layout. The wheels use plain keys that Vibe Studio reads: `]` `[` `\` for pitch bend and `=` `-` `;` for modulation. The details are at the top of `mapping.go`.
