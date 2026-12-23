package flatepng

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("hex.DecodeString: %v", err)
	}
	return b
}

func sampleBytes(length int) []byte {
	state := uint32(12345)
	next := func() byte {
		state = state*1_103_515_245 + 12345
		return byte(state >> 16)
	}
	out := make([]byte, 0, length)
	for len(out) < length {
		switch next() % 4 {
		case 0:
			n := int(next())
			for range n {
				out = append(out, 'a')
			}
		case 1:
			out = append(out, "the same words again and again. "...)
		case 2:
			n := int(next()) % 40
			for i := range n {
				out = append(out, byte(i*7))
			}
		default:
			n := int(next()) % 20
			for range n {
				out = append(out, next())
			}
		}
	}
	return out[:length]
}

func TestZlibKnownVectorsAndErrors(t *testing.T) {
	own := mustHex(t,
		"78da5d92310e43310843afc209a20009498e53a91d3ab655ef5ffc27dc3108d9cf265d3eafefedfdb8cb"+
			"f323bd89d6b736b1fa1e4dbcbe4f9341fbd164d681cd2651079e1b8b245363d741a4c9a9839d14dac9a6"+
			"0394490d5b04ab2395d4992fdd94914f122943835a8373608bc06d438bd0dde078382f3a24fa017a23fa"+
			"31b0c555efd432a29f968e46f4732597117d80de883eae2da25f9716d1afcb91ab079713fd01bd13fd41"+
			"46e7ee3baa702ebfa331e7f615c5fae453228107cf7026a708eab8a6efbf9bc39742e8c4dff801c1dbd9"+
			"0d",
	)
	var squares bytes.Buffer
	for i := range 40 {
		fmt.Fprintf(&squares, "%d squared is %d. ", i, i*i)
	}
	got, err := DecompressZlib(own)
	if err != nil || !bytes.Equal(got, squares.Bytes()) {
		t.Fatalf("dynamic block mismatch: err=%v len=%d want=%d", err, len(got), squares.Len())
	}

	fixed := mustHex(t, "7801cb48cdc9c957c8402701680308b1")
	got, err = DecompressZlib(fixed)
	if err != nil || string(got) != "hello hello hello hello" {
		t.Fatalf("fixed block mismatch: err=%v got=%q", err, got)
	}

	stored := mustHex(t, "7801010500faff68656c6c6f062c0215")
	got, err = DecompressZlib(stored)
	if err != nil || string(got) != "hello" {
		t.Fatalf("stored block mismatch: err=%v got=%q", err, got)
	}

	empty := mustHex(t, "789c030000000001")
	got, err = DecompressZlib(empty)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty stream mismatch: err=%v got=%q", err, got)
	}

	badInputs := [][]byte{
		mustHex(t, "7801010500faff68656c6c6f062c0216"), // bad checksum
		fixed[:len(fixed)-5],                           // truncated
		mustHex(t, "799c030000000001"),                 // bad header
		mustHex(t, "78bb030000000001"),                 // preset dictionary bit
		{},                                             // empty input
	}
	for i, bad := range badInputs {
		if _, err := DecompressZlib(bad); err == nil {
			t.Errorf("badInputs[%d]: expected error, got nil", i)
		}
	}
}

func TestZlibRoundTrip(t *testing.T) {
	for _, length := range []int{0, 1, 2, 3, 4, 100, 1000, 70_000, 200_000} {
		data := sampleBytes(length)
		packed := CompressZlib(data)
		got, err := DecompressZlib(packed)
		if err != nil {
			t.Fatalf("length %d: DecompressZlib failed: %v", length, err)
		}
		if !bytes.Equal(got, data) {
			t.Fatalf("length %d: round-trip mismatch", length)
		}
		if length >= 1000 && len(packed) >= len(data)/2 {
			t.Errorf("length %d: poor compression ratio (%d -> %d)", length, len(data), len(packed))
		}
	}

	same := bytes.Repeat([]byte{7}, 100_000)
	packed := CompressZlib(same)
	if len(packed) >= 500 {
		t.Errorf("repeated byte compressed too large: %d bytes", len(packed))
	}
	if got, err := DecompressZlib(packed); err != nil || !bytes.Equal(got, same) {
		t.Fatalf("repeated byte round-trip failed: err=%v", err)
	}

	all := make([]byte, 256)
	for i := range 256 {
		all[i] = byte(i)
	}
	if got, err := DecompressZlib(CompressZlib(all)); err != nil || !bytes.Equal(got, all) {
		t.Fatalf("all-bytes round-trip failed: err=%v", err)
	}
}

func TestJPEGSize(t *testing.T) {
	// SOI, APP0 segment, fill bytes, then SOF2 (progressive) frame header.
	jpeg := []byte{
		0xff, 0xd8,
		0xff, 0xe0, 0x00, 0x04, 0x01, 0x02,
		0xff, 0xff, 0xc2, 0x00, 0x0b, 0x08,
		0x00, 0x60, 0x01, 0x40,
	}
	w, h, ok := JPEGSize(jpeg)
	if !ok || w != 320 || h != 96 {
		t.Fatalf("JPEGSize = (%d, %d, %v), want (320, 96, true)", w, h, ok)
	}

	// Standalone restart marker before SOF0.
	withRST := []byte{
		0xff, 0xd8,
		0xff, 0x01,
		0xff, 0xd0,
		0xff, 0xc4, 0x00, 0x02, // DHT (skipped, not a frame header)
		0xff, 0xc0, 0x00, 0x0b, 0x08,
		0x00, 0x10, 0x00, 0x20,
	}
	w, h, ok = JPEGSize(withRST)
	if !ok || w != 32 || h != 16 {
		t.Fatalf("JPEGSize with standalone/DHT = (%d, %d, %v), want (32, 16, true)", w, h, ok)
	}

	cases := []struct {
		name string
		data []byte
	}{
		{"truncated", jpeg[:12]},
		{"sos before sof", []byte{0xff, 0xd8, 0xff, 0xda, 0x00, 0x02}},
		{"eoi before sof", []byte{0xff, 0xd8, 0xff, 0xd9}},
		{"not jpeg", []byte("GIF89a")},
		{"bad length", []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x01}},
		{"length past eof", []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x20, 0x00}},
	}
	for _, tc := range cases {
		if w, h, ok := JPEGSize(tc.data); ok {
			t.Errorf("%s: got (%d, %d, true), want ok=false", tc.name, w, h)
		}
	}
}

func TestPNGSize(t *testing.T) {
	png := []byte{
		0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d,
		'I', 'H', 'D', 'R',
		0x00, 0x00, 0x01, 0x00,
		0x00, 0x00, 0x00, 0x80,
	}
	w, h, ok := PNGSize(png)
	if !ok || w != 256 || h != 128 {
		t.Fatalf("PNGSize = (%d, %d, %v), want (256, 128, true)", w, h, ok)
	}
	if _, _, ok := PNGSize(png[:20]); ok {
		t.Error("expected truncated PNG header to fail")
	}
	if _, _, ok := PNGSize([]byte("GIF89a")); ok {
		t.Error("expected non-PNG header to fail")
	}
}

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "images", name+".png")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	return data
}

func rgbaPixel(x, y int) [4]byte {
	return [4]byte{
		byte(x*29 + y*3),
		byte(y*31 + x),
		byte(x * y * 7),
		byte(x*40 + y*20),
	}
}

func packSubByte(width, height, bits int, pixel func(x, y int) byte) []byte {
	stride := (width*bits + 7) / 8
	rows := make([]byte, stride*height)
	for y := range height {
		for x := range width {
			rows[y*stride+x*bits/8] |= pixel(x, y) << (8 - bits - (x*bits)%8)
		}
	}
	return rows
}

func TestUnpackPNGFixtures(t *testing.T) {
	// RGBA non-interlaced and interlaced.
	for _, name := range []string{"rgba", "rgba-interlaced"} {
		data := loadFixture(t, name)
		w, h, ok := PNGSize(data)
		if !ok || w != 11 || h != 9 {
			t.Fatalf("%s: PNGSize = (%d, %d, %v), want (11, 9, true)", name, w, h, ok)
		}
		u, err := UnpackPNG(data)
		if err != nil {
			t.Fatalf("%s: UnpackPNG failed: %v", name, err)
		}
		if u.Width != 11 || u.Height != 9 || u.BitsPerComponent != 8 || u.ColorSpace != "/DeviceRGB" || u.Colors != 3 {
			t.Fatalf("%s: unexpected metadata %+v", name, u)
		}
		if u.SMaskBits != 8 || len(u.RawIDAT) != 0 {
			t.Fatalf("%s: unexpected SMaskBits=%d RawIDAT len=%d", name, u.SMaskBits, len(u.RawIDAT))
		}
		if u.Interlaced != (name == "rgba-interlaced") {
			t.Fatalf("%s: Interlaced=%v", name, u.Interlaced)
		}
		var wantColors, wantAlpha []byte
		for y := range 9 {
			for x := range 11 {
				p := rgbaPixel(x, y)
				wantColors = append(wantColors, p[0], p[1], p[2])
				wantAlpha = append(wantAlpha, p[3])
			}
		}
		if !bytes.Equal(u.Pixels, wantColors) {
			t.Fatalf("%s: color pixels mismatch", name)
		}
		if !bytes.Equal(u.SMask, wantAlpha) {
			t.Fatalf("%s: alpha mask mismatch", name)
		}
	}

	// 16-bit grayscale+alpha interlaced.
	{
		data := loadFixture(t, "graya16-interlaced")
		u, err := UnpackPNG(data)
		if err != nil {
			t.Fatalf("graya16-interlaced: UnpackPNG failed: %v", err)
		}
		if u.Width != 5 || u.Height != 6 || u.BitsPerComponent != 16 || u.ColorSpace != "/DeviceGray" || u.SMaskBits != 16 || !u.Interlaced {
			t.Fatalf("graya16-interlaced: unexpected metadata %+v", u)
		}
		var wantGray, wantAlpha []byte
		for y := range 6 {
			for x := range 5 {
				wantGray = binary.BigEndian.AppendUint16(wantGray, uint16(x*4099+y*257))
				wantAlpha = binary.BigEndian.AppendUint16(wantAlpha, uint16(x*9000+y*5000))
			}
		}
		if !bytes.Equal(u.Pixels, wantGray) || !bytes.Equal(u.SMask, wantAlpha) {
			t.Fatalf("graya16-interlaced: pixel or alpha mismatch")
		}
	}

	// Indexed palette with tRNS alpha (non-interlaced and interlaced).
	for _, name := range []string{"palette", "palette-interlaced"} {
		data := loadFixture(t, name)
		u, err := UnpackPNG(data)
		if err != nil {
			t.Fatalf("%s: UnpackPNG failed: %v", name, err)
		}
		wantCS := "[/Indexed /DeviceRGB 3 <FF000000FF000000FFFFFFFF>]"
		if u.Width != 7 || u.Height != 5 || u.BitsPerComponent != 2 || u.ColorSpace != wantCS || u.SMaskBits != 8 {
			t.Fatalf("%s: unexpected metadata %+v", name, u)
		}
		if len(u.Palette) != 12 || len(u.RawIDAT) != 0 {
			t.Fatalf("%s: unexpected palette len=%d rawIDAT len=%d", name, len(u.Palette), len(u.RawIDAT))
		}
		alphaLUT := [4]byte{0, 128, 255, 255}
		wantAlpha := make([]byte, 0, 7*5)
		for y := range 5 {
			for x := range 7 {
				wantAlpha = append(wantAlpha, alphaLUT[(x+2*y)%4])
			}
		}
		wantIndices := packSubByte(7, 5, 2, func(x, y int) byte { return byte((x + 2*y) % 4) })
		if !bytes.Equal(u.Pixels, wantIndices) || !bytes.Equal(u.SMask, wantAlpha) {
			t.Fatalf("%s: index or alpha mask mismatch", name)
		}
	}

	// RGB with tRNS color key.
	{
		data := loadFixture(t, "rgb-key")
		u, err := UnpackPNG(data)
		if err != nil {
			t.Fatalf("rgb-key: UnpackPNG failed: %v", err)
		}
		if u.ColorSpace != "/DeviceRGB" || u.BitsPerComponent != 8 || len(u.SMask) != 0 || u.Interlaced {
			t.Fatalf("rgb-key: unexpected metadata %+v", u)
		}
		wantKey := []uint32{32, 32, 7}
		if !slices.Equal(u.ColorKey, wantKey) {
			t.Fatalf("rgb-key: ColorKey=%v, want %v", u.ColorKey, wantKey)
		}
		if len(u.RawIDAT) == 0 {
			t.Fatalf("rgb-key: expected RawIDAT to be populated for passthrough")
		}
		if len(u.Pixels) != int(u.Width)*int(u.Height)*3 {
			t.Fatalf("rgb-key: unexpected unpacked pixel length %d", len(u.Pixels))
		}
		if _, err := DecompressZlib(u.RawIDAT); err != nil {
			t.Fatalf("rgb-key: RawIDAT is not valid zlib: %v", err)
		}
	}

	// RGB interlaced.
	{
		data := loadFixture(t, "rgb-interlaced")
		u, err := UnpackPNG(data)
		if err != nil {
			t.Fatalf("rgb-interlaced: UnpackPNG failed: %v", err)
		}
		if u.Width != 11 || u.Height != 9 || u.BitsPerComponent != 8 || u.ColorSpace != "/DeviceRGB" || len(u.SMask) != 0 || !u.Interlaced || len(u.RawIDAT) != 0 {
			t.Fatalf("rgb-interlaced: unexpected metadata %+v", u)
		}
		var wantColors []byte
		for y := range 9 {
			for x := range 11 {
				p := rgbaPixel(x, y)
				wantColors = append(wantColors, p[0], p[1], p[2])
			}
		}
		if !bytes.Equal(u.Pixels, wantColors) {
			t.Fatalf("rgb-interlaced: color pixels mismatch")
		}
	}

	// 1-bit grayscale interlaced.
	{
		data := loadFixture(t, "gray1-interlaced")
		u, err := UnpackPNG(data)
		if err != nil {
			t.Fatalf("gray1-interlaced: UnpackPNG failed: %v", err)
		}
		if u.Width != 13 || u.Height != 10 || u.BitsPerComponent != 1 || u.ColorSpace != "/DeviceGray" || len(u.SMask) != 0 || !u.Interlaced {
			t.Fatalf("gray1-interlaced: unexpected metadata %+v", u)
		}
		want := packSubByte(13, 10, 1, func(x, y int) byte { return byte((x ^ y) & 1) })
		if !bytes.Equal(u.Pixels, want) {
			t.Fatalf("gray1-interlaced: pixels mismatch")
		}
	}
}

func makePNGChunk(typ string, payload []byte) []byte {
	buf := make([]byte, 12+len(payload))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(payload)))
	copy(buf[4:8], typ)
	copy(buf[8:8+len(payload)], payload)
	crc := crc32.ChecksumIEEE(buf[4 : 8+len(payload)])
	binary.BigEndian.PutUint32(buf[8+len(payload):], crc)
	return buf
}

func TestUnpackPNGFiltersAndSubByteDepths(t *testing.T) {
	// Exercise 4-bit grayscale with all five row filter types (0..4) across 5 rows.
	const (
		width  = 6
		height = 5
		stride = 3 // 6 * 4 / 8
	)
	expected := make([]byte, stride*height)
	for y := range height {
		for x := range width {
			v := byte((x*3 + y*5) & 0x0f)
			expected[y*stride+x/2] |= v << (4 - 4*(x%2))
		}
	}
	var filtered []byte
	for y := range height {
		filter := byte(y)
		filtered = append(filtered, filter)
		row := expected[y*stride : (y+1)*stride]
		var above []byte
		if y > 0 {
			above = expected[(y-1)*stride : y*stride]
		} else {
			above = make([]byte, stride)
		}
		for i := range stride {
			var left, corner byte
			if i > 0 {
				left = row[i-1]
				corner = above[i-1]
			}
			up := above[i]
			var pred byte
			switch filter {
			case 0:
				pred = 0
			case 1:
				pred = left
			case 2:
				pred = up
			case 3:
				pred = byte((uint16(left) + uint16(up)) / 2)
			case 4:
				a, b, c := int(left), int(up), int(corner)
				pa, pb, pc := absInt(b-c), absInt(a-c), absInt(a+b-2*c)
				switch {
				case pa <= pb && pa <= pc:
					pred = left
				case pb <= pc:
					pred = up
				default:
					pred = corner
				}
			}
			filtered = append(filtered, row[i]-pred)
		}
	}

	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], width)
	binary.BigEndian.PutUint32(ihdr[4:8], height)
	ihdr[8] = 4 // 4-bit depth
	ihdr[9] = 0 // grayscale

	trns := []byte{0x00, 0x0a}
	var png bytes.Buffer
	png.Write(pngSignature[:])
	png.Write(makePNGChunk("IHDR", ihdr))
	png.Write(makePNGChunk("tRNS", trns))
	png.Write(makePNGChunk("IDAT", CompressZlib(filtered)))
	png.Write(makePNGChunk("IEND", nil))

	u, err := UnpackPNG(png.Bytes())
	if err != nil {
		t.Fatalf("UnpackPNG failed: %v", err)
	}
	if u.ColorSpace != "/DeviceGray" || u.BitsPerComponent != 4 || !slices.Equal(u.ColorKey, []uint32{10}) {
		t.Fatalf("unexpected metadata: %+v", u)
	}
	if !bytes.Equal(u.Pixels, expected) {
		t.Fatalf("filtered 4-bit grayscale mismatch: got %x want %x", u.Pixels, expected)
	}
	if len(u.RawIDAT) == 0 {
		t.Fatalf("expected RawIDAT for non-interlaced grayscale PNG")
	}
}

func TestUnpackPNGErrors(t *testing.T) {
	good := loadFixture(t, "rgba")
	if _, err := UnpackPNG(good); err != nil {
		t.Fatalf("expected valid rgba fixture to unpack: %v", err)
	}

	// Unsupported color type.
	badKind := slices.Clone(good)
	badKind[25] = 5
	if _, err := UnpackPNG(badKind); err == nil {
		t.Error("expected error for unsupported color type")
	}

	// Height exceeds rows present in IDAT.
	taller := slices.Clone(good)
	taller[23] = 10
	if _, err := UnpackPNG(taller); err == nil {
		t.Error("expected error for taller image than IDAT provides")
	}

	// Corrupted IDAT payload.
	damaged := slices.Clone(good)
	damaged[60] ^= 0x55
	if _, err := UnpackPNG(damaged); err == nil {
		t.Error("expected error for corrupted IDAT")
	}

	// Truncated file.
	if _, err := UnpackPNG(good[:40]); err == nil {
		t.Error("expected error for truncated PNG")
	}

	// Non-PNG signature.
	if _, err := UnpackPNG([]byte("not a png at all and long enough to pass len check")); err == nil {
		t.Error("expected error for invalid signature")
	}
}
