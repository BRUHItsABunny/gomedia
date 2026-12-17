package mp4

import (
	"encoding/binary"
	"io"
)

// aligned(8) class EditListBox extends FullBox(‘elst’, version, 0) {
// 	unsigned int(32) entry_count;
// 	for (i=1; i <= entry_count; i++) {
// 		  if (version==1) {
// 			 unsigned int(64) segment_duration;
// 			 int(64) media_time;
// 		  } else { // version==0
// 			 unsigned int(32) segment_duration;
// 			 int(32)  media_time;
// 		  }
// 		  int(16) media_rate_integer;
// 		  int(16) media_rate_fraction = 0;
// 	}
// }

type EditListBox struct {
	box    *FullBox
	entrys *movelst
}

func NewEditListBox(version uint32) *EditListBox {
	return &EditListBox{
		box:    NewFullBox([4]byte{'e', 'l', 's', 't'}, uint8(version)),
		entrys: new(movelst),
	}
}

func (elst *EditListBox) Encode() (int, []byte) {
	offset, elstdata := elst.box.Encode()
	binary.BigEndian.PutUint32(elstdata[offset:], uint32(elst.entrys.entryCount))
	offset += 4
	for _, entry := range elst.entrys.entrys {
		if elst.box.Version == 1 {
			binary.BigEndian.PutUint64(elstdata[offset:], entry.segmentDuration)
			offset += 8
			binary.BigEndian.PutUint64(elstdata[offset:], uint64(entry.mediaTime))
			offset += 8
		} else {
			binary.BigEndian.PutUint32(elstdata[offset:], uint32(entry.segmentDuration))
			offset += 4
			binary.BigEndian.PutUint32(elstdata[offset:], uint32(entry.mediaTime))
			offset += 4
		}
		binary.BigEndian.PutUint16(elstdata[offset:], uint16(entry.mediaRateInteger))
		offset += 2
		binary.BigEndian.PutUint16(elstdata[offset:], uint16(entry.mediaRateFraction))
		offset += 2
	}
	return offset, elstdata
}

func (elst *EditListBox) Decode(r io.Reader) (offset int, err error) {
	if offset, err = elst.box.Decode(r); err != nil {
		return 0, err
	}

	entryCountBuf := make([]byte, 4)
	if _, err = io.ReadFull(r, entryCountBuf); err != nil {
		return
	}
	entryCount := binary.BigEndian.Uint32(entryCountBuf)
	offset += 4
	entrySize := 12
	if elst.box.Version != 0 {
		entrySize = 20
	}
	buf, err := readTable(r, entryCount, entrySize)
	if err != nil {
		return 0, err
	}
	if elst.entrys == nil {
		elst.entrys = new(movelst)
	}
	nn := 0
	elst.entrys.entryCount = entryCount
	elst.entrys.entrys = make([]elstEntry, entryCount)
	for i := 0; i < int(entryCount); i++ {
		if elst.box.Version == 0 {
			elst.entrys.entrys[i].segmentDuration = uint64(binary.BigEndian.Uint32(buf[nn:]))
			nn += 4
			elst.entrys.entrys[i].mediaTime = int64(int32(binary.BigEndian.Uint32(buf[nn:])))
			nn += 4
		} else {
			elst.entrys.entrys[i].segmentDuration = uint64(binary.BigEndian.Uint64(buf[nn:]))
			nn += 8
			elst.entrys.entrys[i].mediaTime = int64(binary.BigEndian.Uint64(buf[nn:]))
			nn += 8
		}
		elst.entrys.entrys[i].mediaRateInteger = int16(binary.BigEndian.Uint16(buf[nn:]))
		nn += 2
		elst.entrys.entrys[i].mediaRateFraction = int16(binary.BigEndian.Uint16(buf[nn:]))
		nn += 2
	}
	return offset + nn, nil
}

// showing is when a track is shown, in its timescale.
type showing struct {
	delay     uint64 // before the track begins
	mediaTime int64  // of the first picture: it can be decoded some time before it is shown
	length    uint64
}

// scheduleTracks works out when the tracks are shown. The first one of them starts at 0, and
// the others as much later as their times say, so that picture and sound stay together.
func scheduleTracks(tracks map[uint32]*mp4track) {
	first := func(track *mp4track) uint64 {
		pts := track.samplelist[0].pts
		for _, sample := range track.samplelist {
			if sample.pts < pts {
				pts = sample.pts
			}
		}
		return pts
	}
	origin, found := uint64(0), false
	for _, track := range tracks {
		if len(track.samplelist) == 0 {
			continue
		}
		if pts := first(track); !found || pts < origin {
			origin, found = pts, true
		}
	}
	for _, track := range tracks {
		if len(track.samplelist) == 0 {
			continue
		}
		start, end := first(track), uint64(0)
		for _, sample := range track.samplelist {
			if sample.pts > end {
				end = sample.pts
			}
		}
		track.showing = showing{delay: start - origin, length: end - start + uint64(track.lastDelta())}
		if dts := track.samplelist[0].dts; start > dts {
			track.showing.mediaTime = int64(start - dts)
		}
	}
}

func makeElstBox(track *mp4track) (boxdata []byte) {
	entrys := []elstEntry{{segmentDuration: track.showing.length, mediaTime: track.showing.mediaTime, mediaRateInteger: 1}}
	if track.showing.delay > 0 {
		entrys = append([]elstEntry{{segmentDuration: track.showing.delay, mediaTime: -1, mediaRateInteger: 1}}, entrys...)
	}
	elst := NewEditListBox(0)
	entrySize := 12
	if track.showing.delay > 0xFFFFFFFF || track.showing.length > 0xFFFFFFFF || track.showing.mediaTime > 0x7FFFFFFF {
		elst = NewEditListBox(1)
		entrySize = 20
	}
	elst.entrys = &movelst{entryCount: uint32(len(entrys)), entrys: entrys}
	elst.box.Box.Size = uint64(16 + entrySize*len(entrys))
	_, boxdata = elst.Encode()
	return
}

func makeEdtsBox(track *mp4track) []byte {
	elst := makeElstBox(track)
	edts := BasicBox{Type: [4]byte{'e', 'd', 't', 's'}}
	edts.Size = 8 + uint64(len(elst))
	offset, edtsbox := edts.Encode()
	copy(edtsbox[offset:], elst)
	return edtsbox
}

func decodeElstBox(demuxer *MovDemuxer) (err error) {
	track := demuxer.tracks[len(demuxer.tracks)-1]
	elst := &EditListBox{box: new(FullBox)}
	if _, err = elst.Decode(demuxer.reader); err != nil {
		return
	}
	track.elst = elst.entrys
	return
}
