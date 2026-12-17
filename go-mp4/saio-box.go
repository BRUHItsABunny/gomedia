package mp4

import (
	"encoding/binary"
	"errors"
	"io"
)

// SaioBox - Sample Auxiliary Information Offsets Box (saiz) (in stbl or traf box)
type SaioBox struct {
	Box                  *FullBox
	AuxInfoType          string // Used for Common Encryption Scheme (4-bytes uint32 according to spec)
	AuxInfoTypeParameter uint32
	Offset               []int64
}

func (s *SaioBox) Decode(r io.Reader, size uint32) error {
	if _, err := s.Box.Decode(r); err != nil {
		return err
	}
	buf := make([]byte, size-12)
	if _, err := io.ReadFull(r, buf); err != nil {
		return err
	}
	var n int
	flags := uint32(s.Box.Flags[0])<<16 | uint32(s.Box.Flags[1])<<8 | uint32(s.Box.Flags[2])
	if flags&0x01 != 0 {
		s.AuxInfoType = string(buf[n : n+4])
		n += 4
		s.AuxInfoTypeParameter = binary.BigEndian.Uint32(buf[n:])
		n += 4
	}
	entryCount := binary.BigEndian.Uint32(buf[n:])
	n += 4
	if s.Box.Version == 0 {
		for i := uint32(0); i < entryCount; i++ {
			s.Offset = append(s.Offset, int64(binary.BigEndian.Uint32(buf[n:])))
			n += 4
		}
	} else {
		for i := uint32(0); i < entryCount; i++ {
			s.Offset = append(s.Offset, int64(binary.BigEndian.Uint64(buf[n:])))
			n += 8
		}
	}
	return nil
}

func decodeSaioBox(demuxer *MovDemuxer, size uint32) error {
	saio := SaioBox{Box: new(FullBox)}
	if err := saio.Decode(demuxer.reader, size); err != nil {
		return err
	}
	track := demuxer.currentTrack
	if track == nil {
		return errors.New("current track is nil")
	}
	if len(saio.Offset) == 0 || len(track.subSamples) > 0 || track.lastSaiz == nil {
		return nil
	}
	// The information is somewhere else in the file.
	back, err := demuxer.reader.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	if _, err = demuxer.reader.Seek(demuxer.moofOffset+saio.Offset[0], io.SeekStart); err != nil {
		return err
	}
	saiz := track.lastSaiz
	for i := uint32(0); i < saiz.SampleCount; i++ {
		sampleSize := saiz.DefaultSampleInfoSize
		if sampleSize == 0 {
			sampleSize = saiz.SampleInfo[i]
		}
		buf := make([]byte, sampleSize)
		if _, err = io.ReadFull(demuxer.reader, buf); err != nil {
			return err
		}
		entry, err := parseAuxInfo(buf)
		if err != nil {
			return err
		}
		track.subSamples = append(track.subSamples, entry)
	}
	_, err = demuxer.reader.Seek(back, io.SeekStart)
	return err
}

// parseAuxInfo reads how a sample is encrypted: the IV, and which parts of it are.
func parseAuxInfo(data []byte) (sencEntry, error) {
	entry := sencEntry{iv: make([]byte, 16)}
	if len(data) < 8 {
		return entry, errDamaged
	}
	copy(entry.iv, data[:8])
	if data = data[8:]; len(data) == 0 {
		return entry, nil
	}
	if len(data) < 2 {
		return entry, errDamaged
	}
	count := int(binary.BigEndian.Uint16(data))
	if data = data[2:]; len(data) < count*6 {
		return entry, errDamaged
	}
	entry.subSamples = make([]subSampleEntry, count)
	for i := range entry.subSamples {
		entry.subSamples[i].bytesOfClearData = binary.BigEndian.Uint16(data[i*6:])
		entry.subSamples[i].bytesOfProtectedData = binary.BigEndian.Uint32(data[i*6+2:])
	}
	return entry, nil
}
