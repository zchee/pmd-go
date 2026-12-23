package flatepng

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"slices"
)

var pngSignature = [8]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}

// ErrInvalidPNG reports that a PNG stream is malformed, truncated, or uses an
// unsupported header, filter, or color configuration.
var ErrInvalidPNG = errors.New("flatepng: invalid PNG image")

// UnpackedPNG holds a decoded PNG image prepared for PDF XObject embedding.
type UnpackedPNG struct {
	Width            uint32
	Height           uint32
	BitsPerComponent uint8
	ColorType        uint8
	ColorSpace       string
	Colors           int
	Interlaced       bool
	Palette          []byte
	ColorKey         []uint32
	Pixels           []byte
	SMask            []byte
	SMaskBits        uint8
	// RawIDAT holds the concatenated IDAT bytes when the PNG is non-interlaced
	// and has no separate SMask, allowing direct PDF /Predictor 15 embedding.
	RawIDAT []byte
}

type adam7Pass struct {
	x0, y0, dx, dy int
}

var adam7Passes = [7]adam7Pass{
	{0, 0, 8, 8},
	{4, 0, 8, 8},
	{0, 4, 4, 8},
	{2, 0, 4, 4},
	{0, 2, 2, 4},
	{1, 0, 2, 2},
	{0, 1, 1, 2},
}

var singlePass = [1]adam7Pass{{0, 0, 1, 1}}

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
	if width == 0 || height == 0 || width > 0x7fffffff || height > 0x7fffffff {
		return 0, 0, false
	}
	return width, height, true
}

// UnpackPNG decodes a PNG stream into PDF-ready color pixels, color space and
// palette/transparency metadata, and optional alpha /SMask bytes. It supports
// bit depths 1/2/4/8/16, grayscale, RGB, indexed palette (PLTE), tRNS alpha
// and color keys, grayscale+alpha, RGBA, all five PNG row filters, and Adam7
// interlacing.
func UnpackPNG(data []byte) (*UnpackedPNG, error) {
	if len(data) < 33 || !bytes.Equal(data[:8], pngSignature[:]) {
		return nil, ErrInvalidPNG
	}
	if binary.BigEndian.Uint32(data[8:12]) != 13 || string(data[12:16]) != "IHDR" {
		return nil, ErrInvalidPNG
	}
	header := data[16:29]
	width := binary.BigEndian.Uint32(header[0:4])
	height := binary.BigEndian.Uint32(header[4:8])
	depth := header[8]
	colorType := header[9]
	compression := header[10]
	filterMethod := header[11]
	interlace := header[12]

	if width == 0 || height == 0 || width > 0x7fffffff || height > 0x7fffffff ||
		compression != 0 || filterMethod != 0 || interlace > 1 {
		return nil, ErrInvalidPNG
	}
	if uint64(width)*uint64(height) > MaxDecompressedBytes {
		return nil, ErrInvalidPNG
	}
	channels, ok := pngChannels(colorType, depth)
	if !ok {
		return nil, ErrInvalidPNG
	}

	var (
		palette      []byte
		transparency []byte
		hasTRNS      bool
		idat         []byte
		sawIEND      bool
	)
	at := 8
	for at+4 <= len(data) {
		length := uint64(binary.BigEndian.Uint32(data[at : at+4]))
		if uint64(at)+12+length > uint64(len(data)) {
			return nil, ErrInvalidPNG
		}
		chunkType := string(data[at+4 : at+8])
		content := data[at+8 : at+8+int(length)]
		switch chunkType {
		case "PLTE":
			if len(content) == 0 || len(content)%3 != 0 || len(content) > 768 {
				return nil, ErrInvalidPNG
			}
			palette = content
		case "tRNS":
			transparency = content
			hasTRNS = true
		case "IDAT":
			idat = append(idat, content...)
		}
		at += 12 + int(length)
		if chunkType == "IEND" {
			if length != 0 {
				return nil, ErrInvalidPNG
			}
			sawIEND = true
			break
		}
	}
	if !sawIEND || at != len(data) {
		return nil, ErrInvalidPNG
	}

	var (
		colorSpace   string
		colors       int
		colorKey     []uint32
		paletteAlpha []byte
		outPalette   []byte
	)
	switch colorType {
	case 0, 4:
		colorSpace = "/DeviceGray"
		colors = 1
	case 2, 6:
		colorSpace = "/DeviceRGB"
		colors = 3
	case 3:
		if len(palette) < 3 || len(palette)%3 != 0 || len(palette) > 768 {
			return nil, ErrInvalidPNG
		}
		outPalette = slices.Clone(palette)
		last := len(palette)/3 - 1
		colorSpace = fmt.Sprintf("[/Indexed /DeviceRGB %d <%X>]", last, palette)
		colors = 1
	}

	switch colorType {
	case 0:
		if hasTRNS {
			if len(transparency) != 2 {
				return nil, ErrInvalidPNG
			}
			mask := uint32((1 << depth) - 1)
			colorKey = []uint32{uint32(binary.BigEndian.Uint16(transparency[0:2])) & mask}
		}
	case 2:
		if hasTRNS {
			if len(transparency) != 6 {
				return nil, ErrInvalidPNG
			}
			mask := uint32((1 << depth) - 1)
			colorKey = make([]uint32, 3)
			for i := range 3 {
				colorKey[i] = uint32(binary.BigEndian.Uint16(transparency[2*i:2*i+2])) & mask
			}
		}
	case 3:
		if hasTRNS {
			if len(transparency) > len(palette)/3 {
				return nil, ErrInvalidPNG
			}
			if len(transparency) > 0 {
				paletteAlpha = transparency
			}
		}
	case 4, 6:
		if hasTRNS {
			return nil, ErrInvalidPNG
		}
	}

	interlaced := interlace != 0
	rows, err := decodePNGRows(idat, int(width), int(height), channels, int(depth), interlaced)
	if err != nil {
		return nil, err
	}

	var (
		smask     []byte
		smaskBits uint8
	)
	if channels > colors {
		sample := int(depth / 8)
		pixelBytes := channels * sample
		colorBytes := colors * sample
		alphaBytes := pixelBytes - colorBytes
		numPixels := len(rows) / pixelBytes
		kept := make([]byte, 0, numPixels*colorBytes)
		smask = make([]byte, 0, numPixels*alphaBytes)
		for i := range numPixels {
			pixel := rows[i*pixelBytes : (i+1)*pixelBytes]
			kept = append(kept, pixel[:colorBytes]...)
			smask = append(smask, pixel[colorBytes:]...)
		}
		rows = kept
		smaskBits = depth
	} else if len(paletteAlpha) > 0 {
		w := int(width)
		h := int(height)
		bits := int(depth)
		stride := (w*bits + 7) / 8
		mask := byte((1 << bits) - 1)
		smask = make([]byte, 0, w*h)
		for y := range h {
			row := rows[y*stride : (y+1)*stride]
			for x := range w {
				bitPos := x * bits
				idx := int((row[bitPos/8] >> (8 - bits - bitPos%8)) & mask)
				if idx < len(paletteAlpha) {
					smask = append(smask, paletteAlpha[idx])
				} else {
					smask = append(smask, 255)
				}
			}
		}
		smaskBits = 8
	}

	var rawIDAT []byte
	if !interlaced && len(smask) == 0 {
		rawIDAT = slices.Clone(idat)
	}

	return &UnpackedPNG{
		Width:            width,
		Height:           height,
		BitsPerComponent: depth,
		ColorType:        colorType,
		ColorSpace:       colorSpace,
		Colors:           colors,
		Interlaced:       interlaced,
		Palette:          outPalette,
		ColorKey:         colorKey,
		Pixels:           rows,
		SMask:            smask,
		SMaskBits:        smaskBits,
		RawIDAT:          rawIDAT,
	}, nil
}

func pngChannels(colorType, depth uint8) (int, bool) {
	switch colorType {
	case 0:
		switch depth {
		case 1, 2, 4, 8, 16:
			return 1, true
		}
	case 2:
		switch depth {
		case 8, 16:
			return 3, true
		}
	case 3:
		switch depth {
		case 1, 2, 4, 8:
			return 1, true
		}
	case 4:
		switch depth {
		case 8, 16:
			return 2, true
		}
	case 6:
		switch depth {
		case 8, 16:
			return 4, true
		}
	}
	return 0, false
}

func checkedMulAdd64(a, b, add uint64) (uint64, bool) {
	hi, prod := bits.Mul64(a, b)
	if hi != 0 {
		return 0, false
	}
	sum, carry := bits.Add64(prod, add, 0)
	if carry != 0 {
		return 0, false
	}
	return sum, true
}

func pngRowBytes(pixels uint64, bitsPerPixel int) (uint64, bool) {
	totalBits, ok := checkedMulAdd64(pixels, uint64(bitsPerPixel), 7)
	if !ok {
		return 0, false
	}
	return totalBits / 8, true
}

func expectedPNGRawSize(width, height uint32, bitsPerPixel int, interlaced bool) (uint64, bool) {
	w, h := uint64(width), uint64(height)
	passes := singlePass[:]
	if interlaced {
		passes = adam7Passes[:]
	}
	var total uint64
	for _, p := range passes {
		x0, y0, dx, dy := uint64(p.x0), uint64(p.y0), uint64(p.dx), uint64(p.dy)
		if w <= x0 || h <= y0 {
			continue
		}
		across := (w-x0-1)/dx + 1
		rows := (h-y0-1)/dy + 1
		rowLen, ok := pngRowBytes(across, bitsPerPixel)
		if !ok || rowLen == 0 {
			return 0, false
		}
		perRow, carry := bits.Add64(rowLen, 1, 0)
		if carry != 0 {
			return 0, false
		}
		passBytes, ok := checkedMulAdd64(perRow, rows, total)
		if !ok {
			return 0, false
		}
		total = passBytes
	}
	return total, true
}

func decodePNGRows(idat []byte, width, height, channels, depth int, interlaced bool) ([]byte, error) {
	bitsPerPixel := channels * depth
	expected, ok := expectedPNGRawSize(uint32(width), uint32(height), bitsPerPixel, interlaced)
	if !ok || expected > MaxDecompressedBytes {
		return nil, ErrInvalidPNG
	}
	stride, ok := pngRowBytes(uint64(width), bitsPerPixel)
	if !ok || stride == 0 {
		return nil, ErrInvalidPNG
	}
	hi, totalSize := bits.Mul64(stride, uint64(height))
	if hi != 0 || totalSize > MaxDecompressedBytes {
		return nil, ErrInvalidPNG
	}
	packed, err := DecompressZlibMax(idat, int64(expected))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidPNG, err)
	}
	if uint64(len(packed)) != expected {
		return nil, ErrInvalidPNG
	}

	out := make([]byte, int(totalSize))
	strideInt := int(stride)
	step := max(bitsPerPixel/8, 1)
	passes := singlePass[:]
	if interlaced {
		passes = adam7Passes[:]
	}
	pixelMask := byte((1 << bitsPerPixel) - 1)

	at := 0
	for _, p := range passes {
		if width <= p.x0 || height <= p.y0 {
			continue
		}
		across := (width - p.x0 + p.dx - 1) / p.dx
		rowLen, _ := pngRowBytes(uint64(across), bitsPerPixel)
		length := int(rowLen)
		above := make([]byte, length)
		row := make([]byte, length)
		for y := p.y0; y < height; y += p.dy {
			if at+1+length > len(packed) {
				return nil, ErrInvalidPNG
			}
			filter := packed[at]
			copy(row, packed[at+1:at+1+length])
			at += 1 + length
			if err := unfilterPNGRow(filter, row, above, step); err != nil {
				return nil, err
			}
			dst := out[y*strideInt : (y+1)*strideInt]
			switch {
			case p.dx == 1:
				copy(dst, row)
			case bitsPerPixel >= 8:
				for i := range across {
					x := (p.x0 + i*p.dx) * step
					copy(dst[x:x+step], row[i*step:(i+1)*step])
				}
			default:
				for i := range across {
					from := i * bitsPerPixel
					pixel := (row[from/8] >> (8 - bitsPerPixel - from%8)) & pixelMask
					x := (p.x0 + i*p.dx) * bitsPerPixel
					dst[x/8] |= pixel << (8 - bitsPerPixel - x%8)
				}
			}
			above, row = row, above
		}
	}
	if at != len(packed) {
		return nil, ErrInvalidPNG
	}
	return out, nil
}

func unfilterPNGRow(filter byte, row, above []byte, step int) error {
	for i := range len(row) {
		var left, corner byte
		if i >= step {
			left = row[i-step]
			corner = above[i-step]
		}
		up := above[i]
		var guess byte
		switch filter {
		case 0:
			guess = 0
		case 1:
			guess = left
		case 2:
			guess = up
		case 3:
			guess = byte((uint16(left) + uint16(up)) / 2)
		case 4:
			a, b, c := int(left), int(up), int(corner)
			pa := absInt(b - c)
			pb := absInt(a - c)
			pc := absInt(a + b - 2*c)
			switch {
			case pa <= pb && pa <= pc:
				guess = left
			case pb <= pc:
				guess = up
			default:
				guess = corner
			}
		default:
			return ErrInvalidPNG
		}
		row[i] += guess
	}
	return nil
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
