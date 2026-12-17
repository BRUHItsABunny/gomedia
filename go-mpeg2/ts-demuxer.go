package mpeg2

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/BRUHItsABunny/gomedia/go-codec"
)

const (
	// readSize is how much the demuxer reads at a time.
	readSize = 512 * TS_PAKCET_SIZE
	// maxFrameSize is far above any real frame. Data that never has an end is refused there.
	maxFrameSize = 128 << 20
)

var (
	errFrameTooLarge = errors.New("mpegts: a frame is too large")
	errNoPackets     = errors.New("mpegts: there is no packet in this")
	startCode        = []byte{0x00, 0x00, 0x01}
)

// tsstream is an elementary stream, with the frame that is being put together.
type tsstream struct {
	pid     uint16
	cid     TS_STREAM_TYPE
	kind    PES_STREMA_ID
	pes     *PesPacket // only for OnTSPacket
	payload []byte
	pts     uint64 // of the frame in payload
	dts     uint64
	pesPts  uint64 // of the latest PES packet
	pesDts  uint64
	begun   bool

	// Where the search for the end of a video frame is. Everything before scan was searched,
	// so that no byte is looked at twice.
	scan    int
	started bool // payload begins with a start code
	vcl     bool // there is a slice in the frame

	// For OnPES: the number of the latest packet, and whether this one has a time.
	counter byte
	timed   bool
	// previous is the content of the latest packet, to know a repeated one.
	previous []byte
}

type tsprogram struct {
	pn      uint16
	streams map[uint16]*tsstream
}

// TSDemuxer takes an MPEG-TS stream apart into frames.
type TSDemuxer struct {
	programs map[uint16]*tsprogram
	streams  map[uint16]*tsstream
	order    []*tsstream // of appearance, so that flush has a fixed order

	lastPID    uint16
	lastStream *tsstream
	buffer     []byte

	// OnFrame gets every frame: a picture with start codes but without access unit
	// delimiter, or the content of one audio packet. The times are in milliseconds. frame is
	// only valid until OnFrame returns.
	OnFrame func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64)
	// OnStream gets every stream when it is found. An error ends Input with it. It can be nil.
	OnStream func(pid uint16, cid TS_STREAM_TYPE) error
	// OnPES replaces OnFrame. It gets every PES packet whole and as it is, which is a picture
	// or a group of sounds in nearly every stream, with its times in 1/90000 of a second. One
	// that has no time, or that misses a part in the middle, is left out. A missing end can't
	// be told from the end of a segment, so that one comes as it is. data is only valid until
	// OnPES returns. An error ends Input with it.
	OnPES func(pid uint16, cid TS_STREAM_TYPE, data []byte, pts uint64, dts uint64) error
	// OnTSPacket gets every packet with its fields decoded. It makes demuxing a lot slower.
	OnTSPacket func(pkg *TSPacket)
}

// NewTSDemuxer returns a demuxer. Set OnFrame before using it.
func NewTSDemuxer() *TSDemuxer {
	return &TSDemuxer{
		programs: make(map[uint16]*tsprogram),
		streams:  make(map[uint16]*tsstream),
	}
}

// Input reads r to its end, and passes on all frames in it. It can be called again with
// the next piece of the same stream, such as the next segment of a playlist. A piece has to
// end at the end of a frame. Damage is skipped, but data without any packet is an error.
func (demuxer *TSDemuxer) Input(r io.Reader) error {
	if demuxer.buffer == nil {
		demuxer.buffer = make([]byte, readSize)
	}
	have, synced, packets, empty := 0, false, 0, true
	for {
		n, err := io.ReadFull(r, demuxer.buffer[have:])
		have += n
		empty = empty && n == 0
		ended := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !ended {
			return err
		}
		data := demuxer.buffer[:have]
		for len(data) >= TS_PAKCET_SIZE {
			if data[0] != 0x47 || (!synced && len(data) > TS_PAKCET_SIZE && data[TS_PAKCET_SIZE] != 0x47) {
				synced = false
				next := resync(data)
				if next == 0 { // it can't be told before there is more
					break
				}
				data = data[next:]
				continue
			}
			synced = true
			packets++
			if err := demuxer.packet(data[:TS_PAKCET_SIZE]); err != nil {
				return err
			}
			data = data[TS_PAKCET_SIZE:]
		}
		if ended {
			break
		}
		have = copy(demuxer.buffer, data)
	}
	if err := demuxer.flush(); err != nil {
		return err
	}
	if packets == 0 && !empty {
		return errNoPackets
	}
	return nil
}

// resync returns how much to skip to the next place that looks like a packet: a sync byte
// with another one a packet further.
func resync(data []byte) int {
	for at := 1; at < len(data); at++ {
		next := bytes.IndexByte(data[at:], 0x47)
		if next < 0 {
			return len(data)
		}
		at += next
		if at+TS_PAKCET_SIZE >= len(data) || data[at+TS_PAKCET_SIZE] == 0x47 {
			return at
		}
	}
	return len(data)
}

// packet handles one packet of 188 bytes.
func (demuxer *TSDemuxer) packet(packet []byte) error {
	if demuxer.OnTSPacket != nil {
		if err := demuxer.describe(packet); err != nil {
			return err
		}
	}
	pid := uint16(packet[1]&0x1f)<<8 | uint16(packet[2])
	begins := packet[1]&0x40 != 0
	at := 4
	if packet[3]&0x20 != 0 {
		at += 1 + int(packet[4])
	}
	if packet[3]&0x10 == 0 || at >= len(packet) {
		return nil // it has no payload
	}
	payload := packet[at:]

	stream := demuxer.lastStream
	if stream == nil || pid != demuxer.lastPID {
		if stream = demuxer.streams[pid]; stream == nil {
			return demuxer.table(pid, payload, begins)
		}
		demuxer.lastPID, demuxer.lastStream = pid, stream
	}
	if demuxer.OnPES != nil {
		return demuxer.whole(stream, packet, payload, begins)
	}
	if begins {
		payload = stream.begin(payload)
	}
	if stream.kind == PES_STREAM_VIDEO {
		return demuxer.video(stream, payload)
	}
	return demuxer.sound(stream, payload, begins)
}

// table handles the packets that say which streams there are.
func (demuxer *TSDemuxer) table(pid uint16, payload []byte, begins bool) error {
	if !begins {
		return nil
	}
	if pid == uint16(TS_PID_PAT) {
		for content := tableContent(payload, 0x00); len(content) >= 4; content = content[4:] {
			number := uint16(content[0])<<8 | uint16(content[1])
			pmt := uint16(content[2]&0x1f)<<8 | uint16(content[3])
			if _, found := demuxer.programs[pmt]; !found && number != 0 { // 0 is the network
				demuxer.programs[pmt] = &tsprogram{streams: make(map[uint16]*tsstream)}
			}
		}
		return nil
	}
	program, found := demuxer.programs[pid]
	if !found {
		return nil
	}
	content := tableContent(payload, 0x02)
	if len(content) < 4 {
		return nil
	}
	program.pn = uint16(payload[int(payload[0])+4])<<8 | uint16(payload[int(payload[0])+5])
	skip := 4 + (int(content[2]&0x0f)<<8 | int(content[3]))
	for skip+5 <= len(content) {
		content = content[skip:]
		skip = 5 + (int(content[3]&0x0f)<<8 | int(content[4]))
		sid := uint16(content[1]&0x1f)<<8 | uint16(content[2])
		if _, found := demuxer.streams[sid]; found {
			continue
		}
		cid := TS_STREAM_TYPE(content[0])
		stream := &tsstream{pid: sid, cid: cid, kind: findPESIDByStreamType(cid), pes: NewPesPacket()}
		program.streams[sid] = stream
		demuxer.streams[sid] = stream
		demuxer.order = append(demuxer.order, stream)
		if demuxer.OnStream != nil {
			if err := demuxer.OnStream(sid, cid); err != nil {
				return err
			}
		}
	}
	return nil
}

// tableContent returns the entries of a table, without its header and checksum. It is empty
// for another table than id, and for one that is cut off.
func tableContent(payload []byte, id byte) []byte {
	at := 1 + int(payload[0])
	if at+8 > len(payload) || payload[at] != id {
		return nil
	}
	end := at + 3 + (int(payload[at+1]&0x0f)<<8 | int(payload[at+2])) - 4
	if end > len(payload) {
		end = len(payload)
	}
	if end < at+8 {
		return nil
	}
	return payload[at+8 : end]
}

// begin reads the header of a PES packet, and returns what follows it.
func (stream *tsstream) begin(payload []byte) []byte {
	if len(payload) < 9 || payload[0] != 0 || payload[1] != 0 || payload[2] != 1 {
		return payload
	}
	at := 9 + int(payload[8])
	if at > len(payload) {
		at = len(payload)
	}
	if payload[7]&0x80 != 0 && at >= 14 {
		stream.pesPts = readTimestamp(payload[9:])
		stream.pesDts = stream.pesPts
		if payload[7]&0x40 != 0 && at >= 19 {
			stream.pesDts = readTimestamp(payload[14:])
		}
	}
	return payload[at:]
}

func readTimestamp(b []byte) uint64 {
	return uint64(b[0]>>1&0x07)<<30 | uint64(b[1])<<22 | uint64(b[2]>>1)<<15 | uint64(b[3])<<7 | uint64(b[4]>>1)
}

// sound handles a packet of everything that isn't video. A PES packet is one frame there.
func (demuxer *TSDemuxer) sound(stream *tsstream, payload []byte, begins bool) error {
	if len(stream.payload) > 0 && (begins || stream.pesPts != stream.pts) {
		demuxer.emit(stream, stream.payload)
		stream.payload = stream.payload[:0]
	}
	if len(stream.payload) > maxFrameSize {
		return errFrameTooLarge
	}
	stream.payload = append(stream.payload, payload...)
	stream.pts, stream.dts = stream.pesPts, stream.pesDts
	return nil
}

// video handles a packet of video. A frame ends where the next one begins, which is not
// always where a PES packet does.
func (demuxer *TSDemuxer) video(stream *tsstream, payload []byte) error {
	if !stream.begun {
		stream.begun = true
		stream.pts, stream.dts = stream.pesPts, stream.pesDts
	}
	if len(stream.payload) > maxFrameSize {
		return errFrameTooLarge
	}
	stream.payload = append(stream.payload, payload...)
	if demuxer.split(stream) {
		stream.pts, stream.dts = stream.pesPts, stream.pesDts
	}
	return nil
}

// split passes on the frames that are complete. It returns whether there were any.
func (demuxer *TSDemuxer) split(stream *tsstream) bool {
	data := stream.payload
	begin, emitted := 0, false
	for {
		next := bytes.Index(data[stream.scan:], startCode)
		if next < 0 {
			if len(data)-stream.scan > 2 {
				stream.scan = len(data) - 2 // a start code can be half there
			}
			break
		}
		code := stream.scan + next
		unit := code + len(startCode)
		// The type of the unit, and the first bit of a slice, have to be there.
		need := 2
		if stream.cid == TS_STREAM_H265 {
			need = 3
		}
		if len(data)-unit < need {
			stream.scan = code
			break
		}
		if code > 0 && data[code-1] == 0x00 {
			code-- // it is a start code of four bytes
		}
		if !stream.started {
			stream.started = true
			begin = code
		}
		slice, first := stream.unit(data[unit:])
		if stream.vcl && first {
			demuxer.emitVideo(stream, data[begin:code])
			begin, emitted, stream.vcl = code, true, false
		}
		stream.vcl = stream.vcl || slice
		stream.scan = unit
	}
	if begin > 0 {
		stream.payload = data[:copy(data, data[begin:])]
		stream.scan -= begin
	}
	return emitted
}

// unit says whether a NAL unit is a slice, and whether a new frame begins with it when there
// already is a slice.
func (stream *tsstream) unit(unit []byte) (slice, first bool) {
	if stream.cid == TS_STREAM_H264 {
		switch kind := codec.H264_NAL_TYPE(unit[0] & 0x1f); kind {
		case codec.H264_NAL_AUD, codec.H264_NAL_SPS, codec.H264_NAL_PPS, codec.H264_NAL_SEI:
			return false, true
		default:
			return codec.IsH264VCLNaluType(kind), codec.IsH264VCLNaluType(kind) && unit[1]&0x80 != 0
		}
	}
	switch kind := codec.H265_NAL_TYPE(unit[0] >> 1 & 0x3f); kind {
	case codec.H265_NAL_AUD, codec.H265_NAL_SPS, codec.H265_NAL_PPS, codec.H265_NAL_VPS, codec.H265_NAL_SEI:
		return false, true
	default:
		return codec.IsH265VCLNaluType(kind), codec.IsH265VCLNaluType(kind) && unit[2]&0x80 != 0
	}
}

// emitVideo passes on a frame without the delimiter it may begin with.
func (demuxer *TSDemuxer) emitVideo(stream *tsstream, frame []byte) {
	demuxer.emit(stream, frame[delimiterLength(stream.cid, frame):])
}

// delimiterLength returns how long the access unit delimiter at the start of a frame is.
func delimiterLength(cid TS_STREAM_TYPE, frame []byte) int {
	at := bytes.Index(frame, startCode)
	if at < 0 || at > 1 || at+3 >= len(frame) {
		return 0
	}
	kind := frame[at+3]
	if (cid == TS_STREAM_H264 && kind&0x1f != byte(codec.H264_NAL_AUD)) || (cid == TS_STREAM_H265 && kind>>1&0x3f != byte(codec.H265_NAL_AUD)) {
		return 0
	}
	next := bytes.Index(frame[at+3:], startCode)
	if next < 0 {
		return len(frame)
	}
	next += at + 3
	if frame[next-1] == 0x00 {
		next--
	}
	return next
}

func (demuxer *TSDemuxer) emit(stream *tsstream, frame []byte) {
	if demuxer.OnFrame != nil {
		demuxer.OnFrame(stream.cid, frame, stream.pts/90, stream.dts/90)
	}
}

// flush passes on the frames that have no next one to end them.
func (demuxer *TSDemuxer) flush() error {
	for _, stream := range demuxer.order {
		if demuxer.OnPES != nil {
			if err := demuxer.emitPES(stream); err != nil {
				return err
			}
			continue
		}
		if len(stream.payload) == 0 {
			continue
		}
		if stream.kind == PES_STREAM_VIDEO {
			demuxer.emitVideo(stream, stream.payload)
		} else {
			demuxer.emit(stream, stream.payload)
		}
		stream.payload = stream.payload[:0]
		stream.scan, stream.started, stream.vcl, stream.begun = 0, false, false, false
	}
	return nil
}

// whole handles a packet for OnPES.
func (demuxer *TSDemuxer) whole(stream *tsstream, packet, payload []byte, begins bool) error {
	counter := packet[3] & 0x0f
	// The sender marked the packet as damaged, or repeats it. The same number alone doesn't
	// make it a repeat: another recording can begin with it.
	if packet[1]&0x80 != 0 || (counter == stream.counter && bytes.Equal(payload, stream.previous)) {
		return nil
	}
	stream.previous = append(stream.previous[:0], payload...)
	switch {
	case begins:
		if err := demuxer.emitPES(stream); err != nil {
			return err
		}
		// Only a packet that has a header can begin one.
		stream.begun = len(payload) >= 9 && payload[0] == 0 && payload[1] == 0 && payload[2] == 1 && 9+int(payload[8]) <= len(payload)
		if stream.begun {
			stream.timed = payload[7]&0x80 != 0 && payload[8] >= 5
			stream.payload = append(stream.payload[:0], stream.begin(payload)...)
		}
	case stream.begun && counter != (stream.counter+1)&0x0f:
		stream.begun = false // a part is missing
	case stream.begun:
		if len(stream.payload) > maxFrameSize {
			return errFrameTooLarge
		}
		stream.payload = append(stream.payload, payload...)
	}
	stream.counter = counter
	return nil
}

// emitPES passes on a PES packet that is complete.
func (demuxer *TSDemuxer) emitPES(stream *tsstream) error {
	complete := stream.begun && stream.timed && len(stream.payload) > 0
	stream.begun = false
	if !complete {
		return nil
	}
	return demuxer.OnPES(stream.pid, stream.cid, stream.payload, stream.pesPts, stream.pesDts)
}

// describe decodes a packet for OnTSPacket.
func (demuxer *TSDemuxer) describe(packet []byte) (err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("mpegts: a damaged packet: %v", cause)
		}
	}()
	bs := codec.NewBitStream(packet)
	var pkg TSPacket
	if err = pkg.DecodeHeader(bs); err != nil {
		return err
	}
	begins := pkg.Payload_unit_start_indicator == 1
	switch _, isProgram := demuxer.programs[pkg.PID]; {
	case pkg.PID == uint16(TS_PID_Nil):
		return nil
	case pkg.PID == uint16(TS_PID_PAT) || isProgram:
		id := TS_TID_PAS
		if isProgram {
			id = TS_TID_PMS
		}
		if begins {
			bs.SkipBits(8) // pointer field
		}
		if pkg.Payload, err = ReadSection(id, bs); err != nil {
			return err
		}
	default:
		stream := demuxer.streams[pkg.PID]
		if stream == nil {
			break
		}
		if begins {
			// A header that goes on in the next packet is fine.
			if err = stream.pes.Decode(bs); err != nil && (!errors.Is(err, errNeedMore) || stream.pes.Pes_payload == nil) {
				return err
			}
			pkg.Payload = stream.pes
		} else {
			stream.pes.Pes_payload = bs.RemainData()
			pkg.Payload = bs.RemainData()
		}
	}
	demuxer.OnTSPacket(&pkg)
	return nil
}
