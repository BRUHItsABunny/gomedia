package mpeg2

import (
	"bytes"
	"errors"

	"github.com/BRUHItsABunny/gomedia/go-codec"
)

type pes_stream struct {
	pid        uint16
	cc         uint8
	streamtype TS_STREAM_TYPE
}

func NewPESStream(pid uint16, cid TS_STREAM_TYPE) *pes_stream {
	return &pes_stream{
		pid:        pid,
		cc:         0,
		streamtype: cid,
	}
}

type table_pmt struct {
	pid            uint16
	cc             uint8
	pcr_pid        uint16
	version_number uint8
	pm             uint16
	streams        []*pes_stream
}

func NewTablePmt() *table_pmt {
	return &table_pmt{
		pid:            0,
		cc:             0,
		pcr_pid:        0,
		version_number: 0,
		pm:             0,
		streams:        make([]*pes_stream, 0, 2),
	}
}

type table_pat struct {
	cc             uint8
	version_number uint8
	pmts           []*table_pmt
}

func NewTablePat() *table_pat {
	return &table_pat{
		cc:             0,
		version_number: 0,
		pmts:           make([]*table_pmt, 0, 8),
	}
}

type TSMuxer struct {
	pat                  *table_pat
	stream_pid           uint16
	pmt_pid              uint16
	pat_period           uint64
	lastPCRTime          uint64 // Last PCR timestamp in ms for interval enforcement
	timestampOffset      uint64 // Offset added to all PTS/DTS for merging
	discontinuityPending bool   // Set when next packet should have discontinuity flag
	packet               [TS_PAKCET_SIZE]byte
	// OnPacket gets every packet. pkg is only valid until OnPacket returns.
	OnPacket func(pkg []byte)
}

func NewTSMuxer() *TSMuxer {
	return &TSMuxer{
		pat:        NewTablePat(),
		stream_pid: 0x100,
		pmt_pid:    0x200,
		pat_period: 0,
		OnPacket:   nil,
	}
}

func (mux *TSMuxer) AddStream(cid TS_STREAM_TYPE) uint16 {
	if mux.pat == nil {
		mux.pat = NewTablePat()
	}
	if len(mux.pat.pmts) == 0 {
		tmppmt := NewTablePmt()
		tmppmt.pid = mux.pmt_pid
		tmppmt.pm = 1
		mux.pmt_pid++
		mux.pat.pmts = append(mux.pat.pmts, tmppmt)
	}
	sid := mux.stream_pid
	tmpstream := NewPESStream(sid, cid)
	mux.stream_pid++
	pmt := mux.pat.pmts[0]
	pmt.streams = append(pmt.streams, tmpstream)
	// Pre-assign PCR to the first video stream added so that the
	// initial PAT/PMT has a valid pcr_pid even if audio writes first.
	if pmt.pcr_pid == 0 && findPESIDByStreamType(cid) == PES_STREAM_VIDEO {
		pmt.pcr_pid = sid
	}
	return sid
}

// SetDiscontinuity signals that the next muxed packet should set
// the discontinuity_indicator in its adaptation field.
// This should be called when:
// - Merging TS files from different sources
// - Timestamps will jump non-monotonically
// - PCR values will have a gap > 100ms
func (mux *TSMuxer) SetDiscontinuity() {
	mux.discontinuityPending = true
}

// RebaseTimestamps sets an offset that will be added to all
// PTS/DTS values when muxing. This is useful when concatenating
// multiple segments to ensure continuous timestamps.
// offset: timestamp offset in milliseconds
func (mux *TSMuxer) RebaseTimestamps(offset uint64) {
	mux.timestampOffset = offset
}

// / Muxer audio/video stream data
// / pid: stream id by AddStream
// / pts: audio/video stream timestamp in ms
// / dts: audio/video stream timestamp in ms
func (mux *TSMuxer) Write(pid uint16, data []byte, pts uint64, dts uint64) error {
	// Apply timestamp offset for merging/concatenation
	pts += mux.timestampOffset
	dts += mux.timestampOffset

	var whichpmt *table_pmt = nil
	var whichstream *pes_stream = nil
	for _, pmt := range mux.pat.pmts {
		for _, stream := range pmt.streams {
			if stream.pid == pid {
				whichpmt = pmt
				whichstream = stream
				break
			}
		}
	}
	if whichpmt == nil || whichstream == nil {
		return errors.New("not Found pid stream")
	}
	if whichpmt.pcr_pid == 0 || (findPESIDByStreamType(whichstream.streamtype) == PES_STREAM_VIDEO && whichpmt.pcr_pid != pid) {
		whichpmt.pcr_pid = pid
	}

	withaud, idr := inspectFrame(whichstream.streamtype, data)

	if mux.pat_period == 0 || mux.pat_period+100 < dts {
		mux.pat_period = dts
		if mux.pat_period == 0 {
			mux.pat_period = 1 //avoid write pat twice
		}
		tmppat := NewPat()
		tmppat.Version_number = mux.pat.version_number
		for _, pmt := range mux.pat.pmts {
			tmppm := PmtPair{
				Program_number: pmt.pm,
				PID:            pmt.pid,
			}
			tmppat.Pmts = append(tmppat.Pmts, tmppm)
		}
		mux.writePat(tmppat)

		for _, pmt := range mux.pat.pmts {
			tmppmt := NewPmt()
			tmppmt.Program_number = pmt.pm
			tmppmt.Version_number = pmt.version_number
			tmppmt.PCR_PID = pmt.pcr_pid
			for _, stream := range pmt.streams {
				var sp StreamPair
				sp.StreamType = uint8(stream.streamtype)
				sp.Elementary_PID = stream.pid
				sp.ES_Info_Length = 0
				tmppmt.Streams = append(tmppmt.Streams, sp)
			}
			mux.writePmt(tmppmt, pmt)
		}
	}

	// For ID3/metadata streams, write directly without video-specific processing
	if whichstream.streamtype == TS_STREAM_ID3 {
		mux.writePES(whichstream, whichpmt, data, pts*90, dts*90, false, true)
		return nil
	}

	mux.writePES(whichstream, whichpmt, data, pts*90, dts*90, idr, withaud)
	return nil
}

// inspectFrame says whether a video frame has an access unit delimiter, and whether it can
// be decoded without the ones before. It stops at the first slice, so that it doesn't have
// to go through the whole frame.
func inspectFrame(cid TS_STREAM_TYPE, frame []byte) (delimiter, idr bool) {
	if cid != TS_STREAM_H264 && cid != TS_STREAM_H265 {
		return false, false
	}
	for {
		at := bytes.Index(frame, startCode)
		if at < 0 || at+3 >= len(frame) {
			return delimiter, false
		}
		frame = frame[at+3:]
		if cid == TS_STREAM_H264 {
			kind := codec.H264_NAL_TYPE(frame[0] & 0x1f)
			if codec.IsH264VCLNaluType(kind) {
				return delimiter, kind == codec.H264_NAL_I_SLICE
			}
			delimiter = delimiter || kind == codec.H264_NAL_AUD
		} else {
			kind := codec.H265_NAL_TYPE(frame[0] >> 1 & 0x3f)
			if codec.IsH265VCLNaluType(kind) {
				return delimiter, kind >= codec.H265_NAL_SLICE_BLA_W_LP
			}
			delimiter = delimiter || kind == codec.H265_NAL_AUD
		}
	}
}

func (mux *TSMuxer) writePat(pat *Pat) {
	var tshdr TSPacket
	tshdr.Payload_unit_start_indicator = 1
	tshdr.PID = 0
	tshdr.Adaptation_field_control = 0x01
	tshdr.Continuity_counter = mux.pat.cc
	mux.pat.cc = (mux.pat.cc + 1) % 16
	bsw := codec.NewBitStreamWriter(TS_PAKCET_SIZE)
	tshdr.EncodeHeader(bsw)
	bsw.PutByte(0x00) //pointer
	pat.Encode(bsw)
	bsw.FillRemainData(0xff)
	if mux.OnPacket != nil {
		mux.OnPacket(bsw.Bits())
	}
}

func (mux *TSMuxer) writePmt(pmt *Pmt, t_pmt *table_pmt) {
	var tshdr TSPacket
	tshdr.Payload_unit_start_indicator = 1
	tshdr.PID = t_pmt.pid
	tshdr.Adaptation_field_control = 0x01
	tshdr.Continuity_counter = t_pmt.cc
	t_pmt.cc = (t_pmt.cc + 1) % 16
	bsw := codec.NewBitStreamWriter(TS_PAKCET_SIZE)
	tshdr.EncodeHeader(bsw)
	bsw.PutByte(0x00) //pointer
	pmt.Encode(bsw)
	bsw.FillRemainData(0xff)
	if mux.OnPacket != nil {
		mux.OnPacket(bsw.Bits())
	}
}

// writePES writes a frame as one PES packet. The packets are built in place: the content of
// a frame is copied once, from data into the packet.
func (mux *TSMuxer) writePES(pes *pes_stream, pmt *table_pmt, data []byte, pts uint64, dts uint64, idr_flag bool, withaud bool) {
	var header [pesHeaderSize + 8]byte
	front := header[:pesHeaderSize]
	if !withaud && pes.streamtype == TS_STREAM_H264 {
		front = append(front, H264_AUD_NALU...)
	} else if !withaud && pes.streamtype == TS_STREAM_H265 {
		front = append(front, H265_AUD_NALU...)
	}
	putPESHeader(front, uint8(findPESIDByStreamType(pes.streamtype)), len(data), pts, dts, idr_flag)

	packet := mux.packet[:]
	for first := true; first || len(data) > 0; first = false {
		packet[0] = 0x47
		packet[1] = byte(pes.pid>>8) & 0x1f
		packet[2] = byte(pes.pid)
		packet[3] = 0x10 | pes.cc
		pes.cc = (pes.cc + 1) % 16
		at := 4
		if first {
			packet[1] |= 0x40
		}
		at = mux.putAdaptation(packet, at, pes, pmt, pts, dts, first, first && idr_flag)
		if !first {
			front = nil
		}
		if room := TS_PAKCET_SIZE - at - len(front) - len(data); room > 0 {
			at = putStuffing(packet, at, room)
		}
		at += copy(packet[at:], front)
		data = data[copy(packet[at:], data):]
		if mux.OnPacket != nil {
			mux.OnPacket(packet)
		}
	}
}

// pcrInterval is how often the clock is written, in milliseconds.
const pcrInterval = 40

// pesHeaderSize is the size of a PES header with both timestamps.
const pesHeaderSize = 19

func putPESHeader(header []byte, id uint8, size int, pts, dts uint64, aligned bool) {
	length := size + len(header) - 6
	if length > 0xffff {
		length = 0 // it ends where the next one begins
	}
	copy(header, []byte{0x00, 0x00, 0x01, id, byte(length >> 8), byte(length), 0x80, 0xc0, 10})
	if aligned {
		header[6] |= 0x04
	}
	putTimestamp(header[9:], 0x3, pts)
	putTimestamp(header[14:], 0x1, dts)
}

func putTimestamp(to []byte, prefix byte, time uint64) {
	to[0] = prefix<<4 | byte(time>>30)&0x07<<1 | 1
	to[1] = byte(time >> 22)
	to[2] = byte(time>>15)<<1 | 1
	to[3] = byte(time >> 7)
	to[4] = byte(time)<<1 | 1
}

// putAdaptation writes the adaptation field if the packet needs one, and returns where the
// next thing goes.
func (mux *TSMuxer) putAdaptation(packet []byte, at int, pes *pes_stream, pmt *table_pmt, pts, dts uint64, first, idr bool) int {
	var flags byte
	if first && mux.discontinuityPending {
		// The timestamps jump here, which merging files can cause.
		flags |= 0x80
		mux.discontinuityPending = false
	}
	if idr {
		flags |= 0x40
	}
	// The clock has to be in the stream every 100ms at least. It can only be written with a
	// frame, so aim for less than half of that.
	clock := dts
	if dts == 0 {
		clock = pts
	}
	if pes.pid == pmt.pcr_pid && (mux.lastPCRTime == 0 || clock/90 >= mux.lastPCRTime+pcrInterval) {
		flags |= 0x10
		mux.lastPCRTime = clock / 90
	}
	if flags == 0 {
		return at
	}
	packet[3] |= 0x20
	packet[at], packet[at+1] = 1, flags
	if flags&0x10 != 0 {
		packet[at] = 7
		packet[at+2] = byte(clock >> 25)
		packet[at+3] = byte(clock >> 17)
		packet[at+4] = byte(clock >> 9)
		packet[at+5] = byte(clock >> 1)
		packet[at+6] = byte(clock << 7)
		packet[at+7] = 0
	}
	return at + 1 + int(packet[at])
}

// putStuffing fills up a packet that has less to carry. The filling goes in front of the
// payload, into the adaptation field.
func putStuffing(packet []byte, at, room int) int {
	end := at + room
	if packet[3]&0x20 == 0 {
		packet[3] |= 0x20
		packet[at] = byte(room - 1)
		if at++; room > 1 {
			packet[at] = 0
			at++
		}
	} else {
		packet[4] += byte(room)
	}
	for ; at < end; at++ {
		packet[at] = 0xff
	}
	return end
}
