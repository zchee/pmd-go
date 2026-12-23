package flatepng

import "encoding/binary"

// JPEGInfo returns the width, height, and component count from the first Start
// of Frame marker in a JPEG stream. It returns ok=false if the data is not a
// JPEG stream, is truncated, has a malformed frame segment length, or reaches
// image data or end-of-image before a frame header.
func JPEGInfo(data []byte) (width, height uint32, components uint8, ok bool) {
	if len(data) < 2 || data[0] != 0xff || data[1] != 0xd8 {
		return 0, 0, 0, false
	}
	at := 2
	for {
		if at >= len(data) || data[at] != 0xff {
			return 0, 0, 0, false
		}
		// Any number of fill bytes may precede a marker.
		for at+1 < len(data) && data[at+1] == 0xff {
			at++
		}
		if at+1 >= len(data) {
			return 0, 0, 0, false
		}
		marker := data[at+1]
		at += 2
		switch {
		case marker == 0x01 || (marker >= 0xd0 && marker <= 0xd8):
			// Standalone markers carry no segment length.
			continue
		case marker == 0xd9 || marker == 0xda:
			// End of image or start of scan arrived before any frame header.
			return 0, 0, 0, false
		}
		if at+2 > len(data) {
			return 0, 0, 0, false
		}
		length := int(binary.BigEndian.Uint16(data[at : at+2]))
		isFrame := marker >= 0xc0 && marker <= 0xcf && marker != 0xc4 && marker != 0xc8 && marker != 0xcc
		if isFrame {
			if length < 8 || length > len(data)-at {
				return 0, 0, 0, false
			}
			height = uint32(binary.BigEndian.Uint16(data[at+3 : at+5]))
			width = uint32(binary.BigEndian.Uint16(data[at+5 : at+7]))
			components = data[at+7]
			return width, height, components, true
		}
		if length < 2 || length > len(data)-at {
			return 0, 0, 0, false
		}
		at += length
	}
}

// JPEGSize returns the width and height from the first Start of Frame marker
// in a JPEG stream.
func JPEGSize(data []byte) (width, height uint32, ok bool) {
	w, h, _, ok := JPEGInfo(data)
	return w, h, ok
}
