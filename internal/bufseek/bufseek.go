// Package bufseek puts a buffer in front of files. Media files are read and written in small
// pieces, and each of them would otherwise be a call to the system.
package bufseek

import (
	"bytes"
	"errors"
	"io"
)

const (
	readSize  = 256 << 10
	writeSize = 1 << 20
)

// Reader is a buffered io.ReadSeeker. Seeking costs nothing until the next read, and not
// even then when that is still in the buffer.
type Reader struct {
	from   io.ReadSeeker
	at     int64 // where from is
	pos    int64 // where the next read is
	buffer []byte
	start  int64 // where buffer is in the file
}

// NewReader returns from with a buffer, if it has any use for one.
func NewReader(from io.ReadSeeker) io.ReadSeeker {
	switch from.(type) {
	case *Reader, *bytes.Reader:
		return from
	}
	at, err := from.Seek(0, io.SeekCurrent)
	if err != nil {
		return from
	}
	return &Reader{from: from, at: at, pos: at}
}

func (r *Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if in := r.pos - r.start; in >= 0 && in < int64(len(r.buffer)) {
		n := copy(p, r.buffer[in:])
		r.pos += int64(n)
		return n, nil
	}
	if r.at != r.pos {
		at, err := r.from.Seek(r.pos, io.SeekStart)
		if err != nil {
			return 0, err
		}
		r.at = at
	}
	if len(p) >= readSize {
		n, err := r.from.Read(p)
		r.at += int64(n)
		r.pos += int64(n)
		return n, err
	}
	if cap(r.buffer) == 0 {
		r.buffer = make([]byte, 0, readSize)
	}
	n, err := r.from.Read(r.buffer[:readSize])
	r.buffer, r.start = r.buffer[:n], r.pos
	r.at += int64(n)
	if n == 0 {
		return 0, err
	}
	n = copy(p, r.buffer)
	r.pos += int64(n)
	return n, nil
}

// Seek implements io.Seeker.
func (r *Reader) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += r.pos
	default:
		at, err := r.from.Seek(offset, whence)
		if err != nil {
			return 0, err
		}
		r.at, r.pos = at, at
		return at, nil
	}
	if offset < 0 {
		return 0, errors.New("bufseek: seek before the start")
	}
	r.pos = offset
	return offset, nil
}

// Writer is a buffered io.WriteSeeker. Asking where it is costs nothing. Flush it at the end.
type Writer struct {
	to     io.WriteSeeker
	buffer []byte
	pos    int64
}

// NewWriter returns to with a buffer.
func NewWriter(to io.WriteSeeker) (*Writer, error) {
	pos, err := to.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	return &Writer{to: to, pos: pos}, nil
}

func (w *Writer) Write(p []byte) (int, error) {
	if len(w.buffer)+len(p) > writeSize {
		if err := w.Flush(); err != nil {
			return 0, err
		}
	}
	if len(p) >= writeSize {
		n, err := w.to.Write(p)
		w.pos += int64(n)
		return n, err
	}
	if w.buffer == nil {
		w.buffer = make([]byte, 0, writeSize)
	}
	w.buffer = append(w.buffer, p...)
	w.pos += int64(len(p))
	return len(p), nil
}

// Seek implements io.Seeker.
func (w *Writer) Seek(offset int64, whence int) (int64, error) {
	if whence == io.SeekCurrent && offset == 0 {
		return w.pos, nil
	}
	if err := w.Flush(); err != nil {
		return 0, err
	}
	pos, err := w.to.Seek(offset, whence)
	if err == nil {
		w.pos = pos
	}
	return pos, err
}

// Flush writes what is in the buffer.
func (w *Writer) Flush() error {
	if len(w.buffer) == 0 {
		return nil
	}
	_, err := w.to.Write(w.buffer)
	w.buffer = w.buffer[:0]
	return err
}
