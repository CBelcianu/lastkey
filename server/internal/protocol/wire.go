package protocol

import (
	"encoding/binary"
	"time"
)

// writer appends encoded values to a frame.
type writer struct{ b []byte }

func newWriter(msgType byte, sizeHint int) *writer {
	b := make([]byte, 1, sizeHint)
	b[0] = msgType
	return &writer{b: b}
}

func (w *writer) u8(v uint8)   { w.b = append(w.b, v) }
func (w *writer) u16(v uint16) { w.b = binary.LittleEndian.AppendUint16(w.b, v) }
func (w *writer) u32(v uint32) { w.b = binary.LittleEndian.AppendUint32(w.b, v) }

func (w *writer) bool(v bool) {
	if v {
		w.u8(1)
	} else {
		w.u8(0)
	}
}

// ms writes d as whole milliseconds, clamped to what a u16 holds (~65 s).
func (w *writer) ms(d time.Duration) {
	w.u16(uint16(min(max(d.Milliseconds(), 0), 65535)))
}

// str8 writes s truncated to 255 bytes.
func (w *writer) str8(s string) {
	s = s[:min(len(s), 255)]
	w.b = append(w.b, byte(len(s)))
	w.b = append(w.b, s...)
}

// str16 writes s truncated to 65535 bytes.
func (w *writer) str16(s string) {
	s = s[:min(len(s), 65535)]
	w.u16(uint16(len(s)))
	w.b = append(w.b, s...)
}

// reader decodes values from a payload. After any short read, ok reports
// false and every later read returns a zero value, so decoders read every
// field and check once at the end.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) ok() bool { return !r.bad }

// more reports whether bytes are left, for optional fields at the end of a
// message that older clients leave out.
func (r *reader) more() bool { return !r.bad && len(r.b) > 0 }

func (r *reader) take(n int) []byte {
	if r.bad || len(r.b) < n {
		r.bad = true
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) u8() uint8 {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) u16() uint16 {
	if b := r.take(2); b != nil {
		return binary.LittleEndian.Uint16(b)
	}
	return 0
}

func (r *reader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *reader) bool() bool        { return r.u8() != 0 }
func (r *reader) ms() time.Duration { return time.Duration(r.u16()) * time.Millisecond }
func (r *reader) str8() string      { return r.str(int(r.u8())) }
func (r *reader) str16() string     { return r.str(int(r.u16())) }
func (r *reader) str(n int) string {
	if b := r.take(n); b != nil {
		return string(b)
	}
	return ""
}
