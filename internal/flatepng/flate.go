// Package flatepng provides zlib compression helpers, PNG/JPEG dimension
// readers, and PNG unpacking for PDF image embedding using only the standard
// library.
package flatepng

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"math"
)

// MaxDecompressedBytes is the default upper bound on zlib-decompressed output
// (256 MiB) used by DecompressZlib and PNG unpacking.
const MaxDecompressedBytes = 256 << 20

// ErrDecompressedTooLarge reports that a zlib stream expands past the allowed
// byte limit.
var ErrDecompressedTooLarge = errors.New("flatepng: decompressed data exceeds limit")

// CompressZlib compresses data as an RFC 1950 zlib stream.
func CompressZlib(data []byte) []byte {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	return buf.Bytes()
}

// DecompressZlib decompresses an RFC 1950 zlib stream up to
// MaxDecompressedBytes, returning an error if the header, stream data, or
// Adler-32 checksum is invalid, truncated, or exceeds the limit.
func DecompressZlib(data []byte) ([]byte, error) {
	return DecompressZlibMax(data, MaxDecompressedBytes)
}

// DecompressZlibMax decompresses an RFC 1950 zlib stream, rejecting output
// larger than maxBytes without buffering the full expansion.
func DecompressZlibMax(data []byte, maxBytes int64) ([]byte, error) {
	if maxBytes < 0 || maxBytes == math.MaxInt64 {
		return nil, fmt.Errorf("%w: invalid limit %d", ErrDecompressedTooLarge, maxBytes)
	}
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out, readErr := io.ReadAll(io.LimitReader(zr, maxBytes+1))
	if readErr != nil {
		_ = zr.Close()
		return nil, readErr
	}
	if int64(len(out)) > maxBytes {
		_ = zr.Close()
		return nil, fmt.Errorf("%w: exceeds %d bytes", ErrDecompressedTooLarge, maxBytes)
	}
	if err := zr.Close(); err != nil {
		return nil, err
	}
	return out, nil
}
