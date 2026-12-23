package flatepng

import (
	"bytes"
	"encoding/binary"
)

var pngSignature = [8]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}

// PNGSize returns the width and height from the IHDR chunk of a PNG stream.
// It returns ok=false if the data lacks the PNG signature or a valid IHDR
// header prefix.
func PNGSize(data []byte) (width, height uint32, ok bool) {
	if len(data) < 24 || !bytes.Equal(data[:8], pngSignature[:]) {
		return 0, 0, false
	}
	if string(data[12:16]) != "IHDR" {
		return 0, 0, false
	}
	width = binary.BigEndian.Uint32(data[16:20])
	height = binary.BigEndian.Uint32(data[20:24])
	return width, height, true
}
