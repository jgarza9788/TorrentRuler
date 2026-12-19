package web

import (
	"bytes"
	"errors"
)

// binWriter is System.IO.BinaryWriter (little-endian, UTF-8 strings with a 7-bit length).
type binWriter struct{ bytes.Buffer }

func (w *binWriter) int32(v int32) {
	w.WriteByte(byte(v))
	w.WriteByte(byte(v >> 8))
	w.WriteByte(byte(v >> 16))
	w.WriteByte(byte(v >> 24))
}

func (w *binWriter) boolean(v bool) {
	if v {
		w.WriteByte(1)
	} else {
		w.WriteByte(0)
	}
}

func (w *binWriter) str(s string) {
	s = ValidUTF8(s)
	n := uint32(len(s))
	for n >= 0x80 {
		w.WriteByte(byte(n) | 0x80)
		n >>= 7
	}
	w.WriteByte(byte(n))
	w.WriteString(s)
}

var errBinEOF = errors.New("Unable to read beyond the end of the stream.")

// binReader is System.IO.BinaryReader over a byte slice.
type binReader struct {
	b   []byte
	pos int
}

func (r *binReader) byte1() (byte, error) {
	if r.pos >= len(r.b) {
		return 0, errBinEOF
	}
	c := r.b[r.pos]
	r.pos++
	return c, nil
}

func (r *binReader) int32() (int32, error) {
	if r.pos+4 > len(r.b) {
		return 0, errBinEOF
	}
	v := int32(uint32(r.b[r.pos]) | uint32(r.b[r.pos+1])<<8 | uint32(r.b[r.pos+2])<<16 | uint32(r.b[r.pos+3])<<24)
	r.pos += 4
	return v, nil
}

// boolean is ReadBoolean: any non-zero byte is true.
func (r *binReader) boolean() (bool, error) {
	c, err := r.byte1()
	return c != 0, err
}

func (r *binReader) bytesN(n int) ([]byte, error) {
	if r.pos+n > len(r.b) {
		// ReadBytes returns what is left rather than throwing.
		out := r.b[r.pos:]
		r.pos = len(r.b)
		return out, nil
	}
	out := r.b[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *binReader) read7BitInt() (int32, error) {
	var result uint32
	for shift := 0; shift < 28; shift += 7 {
		c, err := r.byte1()
		if err != nil {
			return 0, err
		}
		result |= uint32(c&0x7F) << shift
		if c <= 0x7F {
			return int32(result), nil
		}
	}
	c, err := r.byte1()
	if err != nil {
		return 0, err
	}
	if c > 0x0F {
		return 0, errors.New("Too many bytes in what should have been a 7-bit encoded integer.")
	}
	result |= uint32(c) << 28
	return int32(result), nil
}

// str is ReadString: invalid UTF-8 decodes to U+FFFD.
func (r *binReader) str() (string, error) {
	n, err := r.read7BitInt()
	if err != nil {
		return "", err
	}
	if n < 0 {
		return "", errors.New("BinaryReader encountered an invalid string length.")
	}
	if r.pos+int(n) > len(r.b) {
		return "", errBinEOF
	}
	s := string(r.b[r.pos : r.pos+int(n)])
	r.pos += int(n)
	return ValidUTF8(s), nil
}

func (r *binReader) atEOF() bool { return r.pos >= len(r.b) }
