package mp4

import (
	"encoding/binary"
	"io"
)

// The description of an Opus track is the same in MP4 (the dOps box) as in Ogg and WebM
// (OpusHead), except for the signature, the version and the byte order:
//
//	version 1, channels 1, pre-skip 2, sample rate 4, gain 2, mapping family 1
//	and unless the family is 0: streams 1, coupled streams 1, a byte for each channel
//
// The OpusHead form is the one that callers give and get.

const (
	opusSignature = "OpusHead"
	opusFields    = 11 // the size without a mapping
)

func swapOpusFields(to, from []byte, read, write binary.ByteOrder) {
	copy(to, from)
	write.PutUint16(to[2:], read.Uint16(from[2:]))
	write.PutUint32(to[4:], read.Uint32(from[4:]))
	write.PutUint16(to[8:], read.Uint16(from[8:]))
}

func makeOpusSpecificBox(track *mp4track, head []byte) []byte {
	content := make([]byte, opusFields)
	if len(head) >= len(opusSignature)+opusFields && string(head[:len(opusSignature)]) == opusSignature {
		fields := head[len(opusSignature):]
		content = make([]byte, len(fields))
		swapOpusFields(content, fields, binary.LittleEndian, binary.BigEndian)
		content[0] = 0
	} else { // what the track says about itself
		content[1] = track.chanelCount
		binary.BigEndian.PutUint32(content[4:], track.sampleRate)
	}
	return makeContainer("dOps", content)
}

func decodeOpusSpecificBox(demuxer *MovDemuxer, size uint64) error {
	track, err := demuxer.track()
	if err != nil {
		return err
	}
	if size < BasicBoxLen+opusFields {
		return errDamaged
	}
	content := make([]byte, size-BasicBoxLen)
	if _, err = io.ReadFull(demuxer.reader, content); err != nil {
		return err
	}
	head := make([]byte, len(opusSignature)+len(content))
	fields := head[copy(head, opusSignature):]
	swapOpusFields(fields, content, binary.BigEndian, binary.LittleEndian)
	fields[0] = 1
	track.extraData = head
	track.chanelCount = content[1]
	return nil
}
