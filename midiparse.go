package main

// splitMIDI cuts a run of raw MIDI bytes (as macOS hands them over, several messages at a time)
// into single channel messages, each packed the way the engine reads them:
// status | data1<<8 | data2<<16. System messages (clock, sysex and the like) are skipped.
func splitMIDI(data []byte, emit func(message uint32)) {
	for i := 0; i < len(data); {
		status := data[i]
		switch {
		case status < 0x80: // a stray data byte
			i++
		case status >= 0xF8: // clock, active sensing: one byte
			i++
		case status == 0xF0: // sysex: skip to its end
			i++
			for i < len(data) && data[i] != 0xF7 {
				i++
			}
			i++
		case status >= 0xF0: // other system messages: skip the data bytes that follow
			i++
			for i < len(data) && data[i] < 0x80 {
				i++
			}
		default:
			need := 2
			if kind := status & 0xF0; kind == 0xC0 || kind == 0xD0 {
				need = 1
			}
			if i+need >= len(data) {
				return // cut short
			}
			message := uint32(status) | uint32(data[i+1]&0x7F)<<8
			if need == 2 {
				message |= uint32(data[i+2]&0x7F) << 16
			}
			emit(message)
			i += 1 + need
		}
	}
}
