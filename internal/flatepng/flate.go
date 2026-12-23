// Package flatepng provides zlib compression helpers, PNG/JPEG dimension
// readers, and PNG unpacking for PDF image embedding using only the standard
// library.
package flatepng

import (
	"bytes"
	"compress/zlib"
	"io"
)

// CompressZlib compresses data as an RFC 1950 zlib stream.
func CompressZlib(data []byte) []byte {
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	return buf.Bytes()
}

// DecompressZlib decompresses an RFC 1950 zlib stream, returning an error if
// the header, stream data, or Adler-32 checksum is invalid or truncated.
func DecompressZlib(data []byte) ([]byte, error) {
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	out, readErr := io.ReadAll(zr)
	closeErr := zr.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return out, nil
}
