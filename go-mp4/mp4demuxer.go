package mp4

import (
	"encoding/binary"
	"errors"
	"io"
	"math"

	"github.com/BRUHItsABunny/gomedia/go-codec"
	"github.com/BRUHItsABunny/gomedia/internal/bufseek"
)

type AVPacket struct {
	Cid     MP4_CODEC_TYPE
	Data    []byte
	TrackId int
	Pts     uint64
	Dts     uint64
}

type SyncSample struct {
	Pts    uint64
	Dts    uint64
	Size   uint32
	Offset uint32
}

type SubSample struct {
	KID            [16]byte
	IV             [16]byte
	Patterns       []SubSamplePattern
	Number         uint32
	CryptByteBlock uint8
	SkipByteBlock  uint8
	PsshBoxes      []PsshBox
}

type SubSamplePattern struct {
	BytesClear     uint16
	BytesProtected uint32
}

type TrackInfo struct {
	Duration     uint32
	TrackId      int
	Cid          MP4_CODEC_TYPE
	Height       uint32
	Width        uint32
	SampleRate   uint32
	SampleSize   uint16
	SampleCount  uint32
	ChannelCount uint8
	Timescale    uint32
	StartDts     uint64
	EndDts       uint64
	// ExtraData describes an Opus track, in the form that WithExtraData takes.
	ExtraData []byte
}

type Mp4Info struct {
	MajorBrand       uint32
	MinorVersion     uint32
	CompatibleBrands []uint32
	Duration         uint32
	Timescale        uint32
	CreateTime       uint64
	ModifyTime       uint64
}

type MovDemuxer struct {
	reader        io.ReadSeeker
	fileSize      int64
	headerSize    int64    // of the box that is being read
	mdatOffset    []uint64 //一个mp4文件可能存在多个mdatbox
	tracks        []*mp4track
	readSampleIdx []uint32
	mp4out        []byte
	mp4Info       Mp4Info

	//for demux fmp4
	isFragement  bool
	currentTrack *mp4track
	pssh         []PsshBox
	moofOffset   int64
	dataOffset   uint32

	// ReuseBuffer makes ReadPacket use the same memory for every packet, which is faster. The
	// data of a packet is then only valid until the next call.
	ReuseBuffer bool
	sample      []byte

	OnRawSample func(cid MP4_CODEC_TYPE, sample []byte, subSample *SubSample) error
}

// how to demux mp4 file
// 1. CreateMovDemuxer
// 2. ReadHead()
// 3. ReadPacket

func CreateMp4Demuxer(r io.ReadSeeker) *MovDemuxer {
	return &MovDemuxer{
		reader: bufseek.NewReader(r),
	}
}

// ReadHead reads everything in the file except for the media.
func (demuxer *MovDemuxer) ReadHead() (infos []TrackInfo, err error) {
	defer catch(&err)
	infos = make([]TrackInfo, 0, 2)
	begin, err := demuxer.reader.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	if demuxer.fileSize, err = demuxer.reader.Seek(0, io.SeekEnd); err != nil {
		return nil, err
	}
	if _, err = demuxer.reader.Seek(begin, io.SeekStart); err != nil {
		return nil, err
	}
	var basebox BasicBox
	var headerSize int
	for {
		basebox, headerSize, err = demuxer.nextBox()
		if err != nil {
			break
		}
		demuxer.headerSize = int64(headerSize)
		var leave func() error
		if leave, err = demuxer.enter(string(basebox.Type[:]), int64(basebox.Size)-int64(headerSize)); err != nil {
			break
		}
		decode, known := boxDecoders[string(basebox.Type[:])]
		if known {
			err = decode(demuxer, basebox.Size)
		} else {
			_, err = demuxer.reader.Seek(int64(basebox.Size)-int64(headerSize), io.SeekCurrent)
		}
		if leaveErr := leave(); err == nil {
			err = leaveErr
		} else if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			err = errDamaged // the box ended too early, not the file
		}
		if err != nil {
			break
		}
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	if !demuxer.isFragement {
		if err = demuxer.checkTables(); err != nil {
			return nil, err
		}
		demuxer.buildSampleList()
	}
	demuxer.readSampleIdx = make([]uint32, len(demuxer.tracks))
	for _, track := range demuxer.tracks {
		infos = append(infos, track.info())
	}
	return infos, nil
}

func (demuxer *MovDemuxer) GetMp4Info() Mp4Info {
	return demuxer.mp4Info
}

// nextBox reads the header of a box, and returns how long that is.
func (demuxer *MovDemuxer) nextBox() (box BasicBox, headerSize int, err error) {
	if headerSize, err = box.Decode(demuxer.reader); err != nil {
		return box, headerSize, err
	}
	if box.Size == 0 {
		// The last box goes on until the end of the file.
		at, err := demuxer.reader.Seek(0, io.SeekCurrent)
		if err != nil {
			return box, headerSize, err
		}
		box.Size = uint64(demuxer.fileSize-at) + uint64(headerSize)
	}
	if box.Size < BasicBoxLen || box.Size > 1<<62 {
		return box, headerSize, errors.New("mp4 Parser error")
	}
	return box, headerSize, nil
}

func (track *mp4track) info() TrackInfo {
	info := TrackInfo{}
	info.Cid = track.cid
	info.Duration = track.duration
	info.ChannelCount = track.chanelCount
	info.SampleRate = track.sampleRate
	info.SampleCount = uint32(len(track.samplelist))
	info.SampleSize = uint16(track.sampleBits)
	info.TrackId = int(track.trackId)
	info.Width = track.width
	info.Height = track.height
	info.Timescale = track.timescale
	if len(track.samplelist) > 0 {
		tsc := uint64(track.timescale)
		info.StartDts = (track.samplelist[0].dts*1000 + tsc/2) / tsc
		info.EndDts = (track.samplelist[len(track.samplelist)-1].dts*1000 + tsc/2) / tsc
	}
	info.ExtraData = track.extraData
	return info
}

// ReadPacket returns the sample that has to be decoded next, or io.EOF after the last one.
func (demuxer *MovDemuxer) ReadPacket() (packet *AVPacket, err error) {
	defer catch(&err)
	for {
		number := demuxer.nextTrack()
		if number < 0 {
			return nil, io.EOF
		}
		track := demuxer.tracks[number]
		index := demuxer.readSampleIdx[number]
		entry := track.samplelist[index]
		sample, err := demuxer.readSample(entry)
		if err != nil {
			return nil, err
		}
		demuxer.readSampleIdx[number]++
		if demuxer.OnRawSample != nil {
			if err = demuxer.OnRawSample(track.cid, sample, demuxer.subSample(track, index)); err != nil {
				return nil, err
			}
		}
		data, err := demuxer.unpack(track, sample)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 {
			continue // parameter sets, which go with the next picture
		}
		ts := uint64(track.timescale)
		return &AVPacket{
			Cid:     track.cid,
			TrackId: int(track.trackId),
			Data:    data,
			Pts:     (entry.pts*1000 + ts/2) / ts,
			Dts:     (entry.dts*1000 + ts/2) / ts,
		}, nil
	}
}

// nextTrack returns the track whose next sample is the earliest, or -1 at the end.
func (demuxer *MovDemuxer) nextTrack() int {
	first := -1
	var earliest float64
	for i, track := range demuxer.tracks {
		index := int(demuxer.readSampleIdx[i])
		if index >= len(track.samplelist) {
			continue
		}
		if time := float64(track.samplelist[index].dts) / float64(track.timescale); first < 0 || time < earliest {
			first, earliest = i, time
		}
	}
	return first
}

func (demuxer *MovDemuxer) readSample(entry sampleEntry) ([]byte, error) {
	if entry.size > uint64(demuxer.fileSize) {
		return nil, errDamaged
	}
	if _, err := demuxer.reader.Seek(int64(entry.offset), io.SeekStart); err != nil {
		return nil, err
	}
	sample := demuxer.sample
	if size := int(entry.size); demuxer.ReuseBuffer && size <= cap(sample) {
		sample = sample[:size]
	} else {
		sample = make([]byte, size)
		demuxer.sample = sample
	}
	_, err := io.ReadFull(demuxer.reader, sample)
	return sample, err
}

// unpack turns a sample into what a decoder takes: with start codes, or an ADTS header.
func (demuxer *MovDemuxer) unpack(track *mp4track, sample []byte) ([]byte, error) {
	switch extra := track.extra.(type) {
	case *h264ExtraData:
		return demuxer.processH264(sample, extra), nil
	case *h265ExtraData:
		return demuxer.processH265(sample, extra), nil
	case *aacExtraData:
		if track.cid != MP4_CODEC_AAC {
			return sample, nil // MP3 has the same description
		}
		adts, err := codec.ConvertASCToADTS(extra.asc, len(sample)+7)
		if err != nil {
			return nil, err
		}
		header := adts.Encode()
		data := make([]byte, len(header)+len(sample))
		copy(data[copy(data, header):], sample)
		return data, nil
	}
	switch track.cid {
	case MP4_CODEC_H264, MP4_CODEC_H265, MP4_CODEC_AAC:
		return nil, errDamaged // these can't be used without their description
	}
	return sample, nil
}

// subSample returns how a sample is encrypted, or nil when it isn't.
func (demuxer *MovDemuxer) subSample(track *mp4track, index uint32) *SubSample {
	if int(index) >= len(track.subSamples) {
		return nil
	}
	entry := track.subSamples[index]
	result := &SubSample{Number: index}
	if len(entry.iv) > 0 {
		copy(result.IV[:], entry.iv)
	} else {
		copy(result.IV[:], track.defaultConstantIV)
	}
	if track.lastSeig != nil {
		copy(result.KID[:], track.lastSeig.KID[:])
		result.CryptByteBlock = track.lastSeig.CryptByteBlock
		result.SkipByteBlock = track.lastSeig.SkipByteBlock
	} else {
		copy(result.KID[:], track.defaultKID[:])
		result.CryptByteBlock = track.defaultCryptByteBlock
		result.SkipByteBlock = track.defaultSkipByteBlock
	}
	result.PsshBoxes = append(result.PsshBoxes, demuxer.pssh...)
	for _, part := range entry.subSamples {
		result.Patterns = append(result.Patterns, SubSamplePattern{BytesClear: part.bytesOfClearData, BytesProtected: part.bytesOfProtectedData})
	}
	return result
}

func (demuxer *MovDemuxer) GetSyncTable(trackId uint32) ([]SyncSample, error) {
	var track *mp4track = nil
	for i := 0; i < len(demuxer.tracks); i++ {
		if demuxer.tracks[i].trackId != trackId {
			continue
		}
		track = demuxer.tracks[i]
	}
	if track == nil {
		return nil, errors.New("not found track")
	}

	if track.stbltable == nil || track.stbltable.stss == nil {
		return nil, errors.New("not found stss box")
	}

	syncTable := make([]SyncSample, len(track.stbltable.stss.sampleNumber))

	for i := 0; i < len(syncTable); i++ {
		idx := track.stbltable.stss.sampleNumber[i] - 1
		tsc := uint64(track.timescale)
		syncTable[i] = SyncSample{
			Pts:    (track.samplelist[idx].pts*1000 + tsc/2) / tsc,
			Dts:    (track.samplelist[idx].dts*1000 + tsc/2) / tsc,
			Offset: uint32(track.samplelist[idx].offset),
			Size:   uint32(track.samplelist[idx].size),
		}
	}
	return syncTable, nil
}

func (demuxer *MovDemuxer) SeekTime(dts uint64) error {
	for i, track := range demuxer.tracks {
		for j := 0; j < len(track.samplelist); j++ {
			if track.samplelist[j].dts*1000/uint64(track.timescale) < dts {
				continue
			}
			demuxer.readSampleIdx[i] = uint32(j)
			break
		}
	}
	return nil
}

// checkTables makes sure that the tables can be for this file.
func (demuxer *MovDemuxer) checkTables() error {
	for _, track := range demuxer.tracks {
		stbl := track.stbltable
		if stbl == nil || stbl.stsz == nil || stbl.stco == nil || stbl.stsc == nil || stbl.stts == nil || track.timescale == 0 {
			return errDamaged
		}
		if stbl.stsz.sampleCount > maxSamples || (stbl.stsz.sampleSize != 0 && int64(stbl.stsz.sampleCount) > demuxer.fileSize) {
			return errDamaged
		}
		if stbl.stsc.entryCount == 0 && stbl.stco.entryCount > 0 {
			return errDamaged
		}
	}
	return nil
}

// buildSampleList puts the tables of each track together into a list of its samples.
func (demuxer *MovDemuxer) buildSampleList() {
	starts := make([]float64, len(demuxer.tracks))
	earliest := 0.0
	for i, track := range demuxer.tracks {
		starts[i] = track.start(demuxer.mp4Info.Timescale)
		earliest = math.Min(earliest, starts[i])
	}
	for i, track := range demuxer.tracks {
		track.samplelist = make([]sampleEntry, track.stbltable.stsz.sampleCount)
		if len(track.samplelist) == 0 {
			continue
		}
		track.placeSamples()
		// No time can be below 0, so all tracks move by the same amount.
		track.timeSamples(uint64(math.Round((starts[i] - earliest) * float64(track.timescale))))
	}
}

// start returns when the first sample is decoded, in seconds. With pictures that are decoded
// before they are shown, or sound that is cut off at the start, that is below 0.
func (track *mp4track) start(fileTimescale uint32) float64 {
	if track.elst == nil || fileTimescale == 0 {
		return 0
	}
	start := 0.0
	for _, entry := range track.elst.entrys {
		if entry.mediaTime >= 0 {
			return start - float64(entry.mediaTime)/float64(track.timescale)
		}
		start += float64(entry.segmentDuration) / float64(fileTimescale)
	}
	return start
}

// placeSamples works out where the samples are. They are in chunks, and a chunk has a place.
func (track *mp4track) placeSamples() {
	stbl, samples := track.stbltable, track.samplelist
	next, run := 0, 0
	for i := 0; i < int(stbl.stco.entryCount) && next < len(samples); i++ {
		for run+1 < int(stbl.stsc.entryCount) && int(stbl.stsc.entrys[run+1].firstChunk) <= i+1 {
			run++
		}
		offset := stbl.stco.chunkOffsetlist[i]
		for j := uint32(0); j < stbl.stsc.entrys[run].samplesPerChunk && next < len(samples); j++ {
			size := uint64(stbl.stsz.sampleSize)
			if size == 0 {
				size = uint64(stbl.stsz.entrySizelist[next])
			}
			samples[next].offset, samples[next].size = offset, size
			offset += size
			next++
		}
	}
}

// timeSamples works out when the samples are decoded and shown.
func (track *mp4track) timeSamples(dts uint64) {
	stbl, samples := track.stbltable, track.samplelist
	next := 0
	for _, entry := range stbl.stts.entrys {
		for j := uint32(0); j < entry.sampleCount && next < len(samples); j++ {
			samples[next].dts, samples[next].pts = dts, dts
			dts += uint64(entry.sampleDelta)
			next++
		}
	}
	for ; next < len(samples); next++ { // the table is too short
		samples[next].dts, samples[next].pts = dts, dts
	}
	if stbl.ctts == nil {
		return
	}
	next = 0
	for _, entry := range stbl.ctts.entrys {
		for j := uint32(0); j < entry.sampleCount && next < len(samples); j++ {
			// The offset can be negative, which must not make the time so.
			if pts := int64(samples[next].dts) + int64(int32(entry.sampleOffset)); pts > 0 {
				samples[next].pts = uint64(pts)
			} else {
				samples[next].pts = 0
			}
			next++
		}
	}
}

func (demuxer *MovDemuxer) processH264(avcc []byte, extra *h264ExtraData) []byte {
	idr := false
	vcl := false
	spspps := false
	h264 := avcc
	for len(h264) > 0 {
		nalusize := binary.BigEndian.Uint32(h264)
		codec.CovertAVCCToAnnexB(h264)
		nalType := codec.H264NaluType(h264)
		switch {
		case nalType == codec.H264_NAL_PPS:
			fallthrough
		case nalType == codec.H264_NAL_SPS:
			spspps = true
		case nalType == codec.H264_NAL_I_SLICE:
			idr = true
			fallthrough
		case nalType >= codec.H264_NAL_P_SLICE && nalType <= codec.H264_NAL_SLICE_C:
			vcl = true
		}
		h264 = h264[4+nalusize:]
	}

	if !vcl {
		if !spspps {
			return avcc
		} else {
			demuxer.mp4out = append(demuxer.mp4out, avcc...)
		}
		return nil
	}

	if spspps {
		demuxer.mp4out = demuxer.mp4out[:0]
		return avcc
	}
	if !idr {
		return avcc
	}
	if len(demuxer.mp4out) > 0 {
		out := make([]byte, len(demuxer.mp4out)+len(avcc))
		copy(out, demuxer.mp4out)
		copy(out[len(demuxer.mp4out):], avcc)
		demuxer.mp4out = demuxer.mp4out[:0]
		return out
	}

	out := make([]byte, 0)
	for _, sps := range extra.spss {
		out = append(out, sps...)
	}
	for _, pps := range extra.ppss {
		out = append(out, pps...)
	}
	out = append(out, avcc...)
	return out
}

func (demuxer *MovDemuxer) processH265(hvcc []byte, extra *h265ExtraData) []byte {
	idr := false
	vcl := false
	spsppsvps := false
	h265 := hvcc
	for len(h265) > 0 {
		nalusize := binary.BigEndian.Uint32(h265)
		codec.CovertAVCCToAnnexB(h265)
		nalType := codec.H265NaluType(h265)
		switch {
		case nalType == codec.H265_NAL_VPS:
			fallthrough
		case nalType == codec.H265_NAL_PPS:
			fallthrough
		case nalType == codec.H265_NAL_SPS:
			spsppsvps = true
		case nalType >= codec.H265_NAL_SLICE_BLA_W_LP && nalType <= codec.H265_NAL_SLICE_CRA:
			idr = true
			fallthrough
		case nalType >= codec.H265_NAL_Slice_TRAIL_N && nalType <= codec.H265_NAL_SLICE_RASL_R:
			vcl = true
		}
		h265 = h265[4+nalusize:]
	}
	if !vcl {
		if !spsppsvps {
			return hvcc
		} else {
			demuxer.mp4out = append(demuxer.mp4out, hvcc...)
		}
		return nil
	}

	if spsppsvps {
		demuxer.mp4out = demuxer.mp4out[:0]
		return hvcc
	}
	if !idr {
		return hvcc
	}
	if len(demuxer.mp4out) > 0 {
		out := make([]byte, len(demuxer.mp4out)+len(hvcc))
		copy(out, demuxer.mp4out)
		copy(out[len(demuxer.mp4out):], hvcc)
		demuxer.mp4out = demuxer.mp4out[:0]
		return out
	}

	out := extra.hvccExtra.ToNalus()
	out = append(out, hvcc...)
	return out
}
