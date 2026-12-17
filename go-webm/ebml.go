package webm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// EBML variable-length integer encoding/decoding
// EBML uses VINT (Variable-length Integer) encoding where:
// - First byte indicates the length via leading zeros
// - 1xxxxxxx = 1 byte (7 bits of data)
// - 01xxxxxx = 2 bytes (14 bits of data)
// - 001xxxxx = 3 bytes (21 bits of data)
// - etc.

// VINTMaxSize is the maximum size of a VINT
const VINTMaxSize = 8

// ErrInvalidVINT indicates an invalid VINT encoding
var ErrInvalidVINT = errors.New("invalid VINT encoding")

// ErrUnknownSize indicates an unknown/unbounded element size
var ErrUnknownSize = errors.New("unknown element size")

// UnknownSize represents an unknown/unbounded element size in EBML
const UnknownSize = uint64(0xFFFFFFFFFFFFFFFF)

// ReadVINT reads a variable-length integer from the reader
// Returns the value and number of bytes read
func ReadVINT(r io.Reader) (uint64, int, error) {
	buf := make([]byte, 1)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, 0, err
	}

	first := buf[0]
	if first == 0 {
		return 0, 0, ErrInvalidVINT
	}

	// Count leading zeros to determine length
	length := 1
	mask := byte(0x80)
	for (first & mask) == 0 {
		length++
		mask >>= 1
	}

	if length > VINTMaxSize {
		return 0, 0, ErrInvalidVINT
	}

	// Read remaining bytes
	value := uint64(first & (mask - 1))
	if length > 1 {
		remaining := make([]byte, length-1)
		if _, err := io.ReadFull(r, remaining); err != nil {
			return 0, 0, err
		}
		for _, b := range remaining {
			value = (value << 8) | uint64(b)
		}
	}

	return value, length, nil
}

// ReadVINTRaw reads a variable-length integer without removing the length marker
// Used for reading Element IDs
func ReadVINTRaw(r io.Reader) (uint64, int, error) {
	buf := make([]byte, 1)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, 0, err
	}

	first := buf[0]
	if first == 0 {
		return 0, 0, ErrInvalidVINT
	}

	// Count leading zeros to determine length
	length := 1
	mask := byte(0x80)
	for (first & mask) == 0 {
		length++
		mask >>= 1
	}

	if length > VINTMaxSize {
		return 0, 0, ErrInvalidVINT
	}

	// Read remaining bytes and keep the full value
	value := uint64(first)
	if length > 1 {
		remaining := make([]byte, length-1)
		if _, err := io.ReadFull(r, remaining); err != nil {
			return 0, 0, err
		}
		for _, b := range remaining {
			value = (value << 8) | uint64(b)
		}
	}

	return value, length, nil
}

// WriteVINT writes a variable-length integer to the writer
// Returns the number of bytes written
func WriteVINT(w io.Writer, value uint64) (int, error) {
	data := EncodeVINT(value)
	return w.Write(data)
}

// EncodeVINT encodes a value as a VINT
func EncodeVINT(value uint64) []byte {
	length := VINTSize(value)
	data := make([]byte, length)

	// Set the length marker bit
	data[0] = byte(0x80 >> (length - 1))

	// Fill in the value bytes (big-endian)
	for i := length - 1; i >= 0; i-- {
		data[i] |= byte(value & 0xFF)
		value >>= 8
	}

	return data
}

// VINTSize returns the number of bytes needed to encode a value as VINT
func VINTSize(value uint64) int {
	size := 1
	// All ones means that the size isn't known, so that can't be used.
	for size < 8 && value >= 1<<(7*uint(size))-1 {
		size++
	}
	return size
}

// WriteElementID writes an EBML element ID
func WriteElementID(w io.Writer, id uint32) (int, error) {
	data := EncodeElementID(id)
	return w.Write(data)
}

// EncodeElementID encodes an element ID
// EBML element IDs have a VINT-like structure where the first byte
// indicates the ID length via leading 1 bit followed by zeros
func EncodeElementID(id uint32) []byte {
	// Class A IDs: 1xxxxxxx (1 byte)
	if id >= 0x80 && id <= 0xFF {
		return []byte{byte(id)}
	}
	// Class B IDs: 01xxxxxx xxxxxxxx (2 bytes)
	if id >= 0x4000 && id <= 0x7FFF {
		return []byte{byte(id >> 8), byte(id)}
	}
	// Class C IDs: 001xxxxx xxxxxxxx xxxxxxxx (3 bytes)
	if id >= 0x200000 && id <= 0x3FFFFF {
		return []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	}
	// Class D IDs: 0001xxxx xxxxxxxx xxxxxxxx xxxxxxxx (4 bytes)
	if id >= 0x10000000 {
		return []byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}
	}
	// For IDs that don't fit the standard classes, encode based on byte size
	if id <= 0xFF {
		return []byte{byte(id)}
	} else if id <= 0xFFFF {
		return []byte{byte(id >> 8), byte(id)}
	} else if id <= 0xFFFFFF {
		return []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	}
	return []byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}
}

// ElementIDSize returns the size of an element ID in bytes
func ElementIDSize(id uint32) int {
	if id >= 0x80 && id <= 0xFF {
		return 1
	} else if id >= 0x4000 && id <= 0x7FFF {
		return 2
	} else if id >= 0x200000 && id <= 0x3FFFFF {
		return 3
	} else if id >= 0x10000000 {
		return 4
	}
	// Fallback for non-standard IDs
	if id <= 0xFF {
		return 1
	} else if id <= 0xFFFF {
		return 2
	} else if id <= 0xFFFFFF {
		return 3
	}
	return 4
}

// WriteUnknownSize writes the "unknown size" marker (all 1s)
// This is used for streaming where element size is not known in advance
func WriteUnknownSize(w io.Writer, numBytes int) (int, error) {
	if numBytes < 1 || numBytes > 8 {
		numBytes = 8
	}
	data := make([]byte, numBytes)
	data[0] = byte(0x80 >> (numBytes - 1))
	for i := 0; i < numBytes; i++ {
		data[i] |= 0xFF >> (8 - numBytes + i)
	}
	return w.Write(data)
}

// EncodeUnknownSize returns the "unknown size" marker
func EncodeUnknownSize(numBytes int) []byte {
	if numBytes < 1 || numBytes > 8 {
		numBytes = 8
	}
	data := make([]byte, numBytes)
	// Set all bits to 1
	for i := 0; i < numBytes; i++ {
		data[i] = 0xFF
	}
	// Set the VINT marker
	data[0] = byte(0xFF >> (numBytes - 1))
	return data
}

// IsUnknownSize checks if a size value represents "unknown size"
func IsUnknownSize(value uint64, length int) bool {
	maxValue := uint64((1 << (7 * length)) - 1)
	return value == maxValue
}

// ReadUint reads an unsigned integer of specified size
func ReadUint(r io.Reader, size int) (uint64, error) {
	if size > 8 {
		return 0, errors.New("uint size too large")
	}
	buf, err := readSized(r, size)
	if err != nil {
		return 0, err
	}
	var value uint64
	for _, b := range buf {
		value = (value << 8) | uint64(b)
	}
	return value, nil
}

// ReadInt reads a signed integer of specified size
func ReadInt(r io.Reader, size int) (int64, error) {
	u, err := ReadUint(r, size)
	if err != nil {
		return 0, err
	}
	// Sign extend if negative
	if size > 0 && size < 8 {
		signBit := uint64(1) << (uint(size)*8 - 1)
		if u&signBit != 0 {
			u |= ^uint64(0) << (uint(size) * 8)
		}
	}
	return int64(u), nil
}

// ReadFloat reads a floating point number (4 or 8 bytes)
func ReadFloat(r io.Reader, size int) (float64, error) {
	switch size {
	case 4:
		buf := make([]byte, 4)
		if _, err := io.ReadFull(r, buf); err != nil {
			return 0, err
		}
		bits := binary.BigEndian.Uint32(buf)
		return float64(math.Float32frombits(bits)), nil
	case 8:
		buf := make([]byte, 8)
		if _, err := io.ReadFull(r, buf); err != nil {
			return 0, err
		}
		bits := binary.BigEndian.Uint64(buf)
		return math.Float64frombits(bits), nil
	case 0:
		return 0, nil
	default:
		return 0, errors.New("invalid float size")
	}
}

// ReadString reads a UTF-8 or ASCII string
func ReadString(r io.Reader, size int) (string, error) {
	if size == 0 {
		return "", nil
	}
	buf, err := readSized(r, size)
	if err != nil {
		return "", err
	}
	// Remove trailing null bytes
	for len(buf) > 0 && buf[len(buf)-1] == 0 {
		buf = buf[:len(buf)-1]
	}
	return string(buf), nil
}

// ReadBinary reads binary data
func ReadBinary(r io.Reader, size int) ([]byte, error) {
	if size == 0 {
		return nil, nil
	}
	buf, err := readSized(r, size)
	if err != nil {
		return nil, err
	}
	return buf, nil
}

// WriteUint writes an unsigned integer in the minimum bytes needed
func WriteUint(w io.Writer, value uint64) (int, error) {
	size := UintSize(value)
	buf := make([]byte, size)
	for i := size - 1; i >= 0; i-- {
		buf[i] = byte(value)
		value >>= 8
	}
	return w.Write(buf)
}

// WriteUintN writes an unsigned integer in exactly n bytes
func WriteUintN(w io.Writer, value uint64, n int) (int, error) {
	buf := make([]byte, n)
	for i := n - 1; i >= 0; i-- {
		buf[i] = byte(value)
		value >>= 8
	}
	return w.Write(buf)
}

// UintSize returns the minimum number of bytes needed to encode a uint
func UintSize(value uint64) int {
	if value == 0 {
		return 1
	}
	size := 0
	for value > 0 {
		size++
		value >>= 8
	}
	return size
}

// WriteFloat writes a floating point number
func WriteFloat(w io.Writer, value float64, size int) (int, error) {
	switch size {
	case 4:
		buf := make([]byte, 4)
		binary.BigEndian.PutUint32(buf, math.Float32bits(float32(value)))
		return w.Write(buf)
	case 8:
		buf := make([]byte, 8)
		binary.BigEndian.PutUint64(buf, math.Float64bits(value))
		return w.Write(buf)
	default:
		return 0, errors.New("invalid float size")
	}
}

// WriteString writes a string
func WriteString(w io.Writer, value string) (int, error) {
	return w.Write([]byte(value))
}

// Element represents an EBML element
type Element struct {
	ID       uint32
	Size     uint64
	Position int64 // Position in the stream where data starts
	DataSize int   // Size of data in bytes
}

// ReadElement reads an EBML element header (ID and size)
func ReadElement(r io.Reader) (*Element, error) {
	id, _, err := ReadVINTRaw(r)
	if err != nil {
		return nil, err
	}

	size, sizeLen, err := ReadVINT(r)
	if err != nil {
		return nil, err
	}

	elem := &Element{
		ID:   uint32(id),
		Size: size,
	}

	// Check for unknown size
	if IsUnknownSize(size, sizeLen) {
		elem.Size = UnknownSize
	}

	return elem, nil
}

// WriteElement writes an EBML element header
func WriteElement(w io.Writer, id uint32, size uint64) (int, error) {
	n1, err := WriteElementID(w, id)
	if err != nil {
		return n1, err
	}
	n2, err := WriteVINT(w, size)
	return n1 + n2, err
}

// WriteElementUnknownSize writes an EBML element with unknown size
func WriteElementUnknownSize(w io.Writer, id uint32) (int, error) {
	n1, err := WriteElementID(w, id)
	if err != nil {
		return n1, err
	}
	n2, err := WriteUnknownSize(w, 8)
	return n1 + n2, err
}

// maxElement is the largest element that is loaded into memory. It is far above any frame.
const maxElement = 256 << 20

var (
	errElementSize = errors.New("webm: an element has an impossible size")
	errLacing      = errors.New("webm: several frames in one block (lacing) are not supported")
)

// readSized reads size bytes. It doesn't make room for more than really is there: size
// comes from the file, where it can be wrong.
func readSized(r io.Reader, size int) ([]byte, error) {
	if size < 0 || size > maxElement {
		return nil, errElementSize
	}
	if size <= 1<<20 {
		data := make([]byte, size)
		_, err := io.ReadFull(r, data)
		return data, err
	}
	var buffer bytes.Buffer
	if _, err := io.CopyN(&buffer, r, int64(size)); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return buffer.Bytes(), nil
}
