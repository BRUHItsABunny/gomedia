package mp4

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

// Everything in a file can be wrong, so nothing in it decides how much memory is used
// before it was compared with the size of the file.

const (
	// maxBox is the largest box that is loaded into memory. Those hold tables, never media.
	maxBox = 1 << 30
	// maxSamples is how many samples a track can have: more than ten days of sound.
	maxSamples = 1 << 26
)

var (
	errDamaged    = errors.New("mp4: the file is damaged")
	errIncomplete = errors.New("incomplete mp4 file")
)

// leafBoxes are the boxes whose whole content is for one decoder. In the others are more
// boxes, or media. saio is not here either: it makes its decoder read somewhere else.
var leafBoxes = map[string]bool{
	"ftyp": true, "free": true, "mvhd": true, "pssh": true, "tkhd": true, "mdhd": true, "hdlr": true, "vmhd": true, "smhd": true,
	"hmhd": true, "nmhd": true, "stts": true, "ctts": true, "stsc": true, "stsz": true, "stco": true, "co64": true, "stss": true,
	"frma": true, "tenc": true, "avcC": true, "hvcC": true, "esds": true, "dOps": true, "elst": true, "mfhd": true, "tfhd": true, "tfdt": true,
	"trun": true, "senc": true, "saiz": true, "sgpd": true,
}

// readTable reads the entries of a table, after checking that they can be there.
func readTable(r io.Reader, count uint32, entrySize int) ([]byte, error) {
	size := int64(count) * int64(entrySize)
	if left, ok := r.(interface{ Len() int }); ok && size > int64(left.Len()) {
		return nil, errDamaged
	}
	if size > maxBox {
		return nil, errDamaged
	}
	data := make([]byte, size)
	_, err := io.ReadFull(r, data)
	return data, err
}

// enter is called at the content of a box. For a leaf it loads the content and makes that
// what the decoders read, so that a damaged box can't reach into the next one. leave goes
// back to the file, at the end of the box.
func (demuxer *MovDemuxer) enter(kind string, size int64) (leave func() error, err error) {
	file := demuxer.reader
	at, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	if size < 0 {
		return nil, errDamaged
	}
	if kind != "mdat" && size > demuxer.fileSize-at {
		return nil, errIncomplete
	}
	if !leafBoxes[kind] {
		return func() error { return nil }, nil
	}
	if size > maxBox {
		return nil, errDamaged
	}
	content := make([]byte, size)
	if _, err = io.ReadFull(file, content); err != nil {
		return nil, err
	}
	demuxer.reader = bytes.NewReader(content)
	return func() error {
		demuxer.reader = file
		return nil
	}, nil
}

// track returns the track that is being read.
func (demuxer *MovDemuxer) track() (*mp4track, error) {
	if len(demuxer.tracks) == 0 {
		return nil, errDamaged
	}
	return demuxer.tracks[len(demuxer.tracks)-1], nil
}

// catch turns a panic about damaged data into an error.
func catch(err *error) {
	if cause := recover(); cause != nil {
		*err = fmt.Errorf("%w: %v", errDamaged, cause)
	}
}
