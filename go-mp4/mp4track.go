package mp4

import (
	"errors"
	"io"

	"github.com/BRUHItsABunny/gomedia/go-codec"
)

type sampleCache struct {
	pts    uint64
	dts    uint64
	hasVcl bool
	isKey  bool
	cache  []byte
}

type sampleEntry struct {
	pts                    uint64
	dts                    uint64
	offset                 uint64
	size                   uint64
	isKeyFrame             bool
	SampleDescriptionIndex uint32 //always should be 1
}

type movchunk struct {
	chunknum    uint32
	samplenum   uint32
	chunkoffset uint64
}

type extraData interface {
	export() []byte
	load(data []byte)
}

type h264ExtraData struct {
	spss [][]byte
	ppss [][]byte
}

func (extra *h264ExtraData) export() []byte {
	data, _ := codec.CreateH264AVCCExtradata(extra.spss, extra.ppss)
	return data
}

func (extra *h264ExtraData) load(data []byte) {
	extra.spss, extra.ppss = codec.CovertExtradata(data)
}

type h265ExtraData struct {
	hvccExtra *codec.HEVCRecordConfiguration
}

func newh265ExtraData() *h265ExtraData {
	return &h265ExtraData{
		hvccExtra: codec.NewHEVCRecordConfiguration(),
	}
}

func (extra *h265ExtraData) export() []byte {
	if extra.hvccExtra == nil {
		panic("extra.hvccExtra must init")
	}
	data, _ := extra.hvccExtra.Encode()
	return data
}

func (extra *h265ExtraData) load(data []byte) {
	if extra.hvccExtra == nil {
		panic("extra.hvccExtra must init")
	}
	extra.hvccExtra.Decode(data)
}

type aacExtraData struct {
	asc []byte
}

func (extra *aacExtraData) export() []byte {
	return extra.asc
}

func (extra *aacExtraData) load(data []byte) {
	extra.asc = make([]byte, len(data))
	copy(extra.asc, data)
}

type movFragment struct {
	offset   uint64
	duration uint32
	firstDts uint64
	firstPts uint64
	lastPts  uint64
	lastDts  uint64
}

type mp4track struct {
	cid         MP4_CODEC_TYPE
	trackId     uint32
	stbltable   *movstbl
	duration    uint32
	timescale   uint32
	width       uint32
	height      uint32
	sampleRate  uint32
	sampleBits  uint8
	chanelCount uint8
	samplelist  []sampleEntry
	elst        *movelst
	showing     showing
	extra       extraData
	lastSample  *sampleCache
	writer      io.WriteSeeker
	fragments   []movFragment

	//for fmp4
	extraData          []byte
	startDts           uint64
	startPts           uint64
	defaultSize        uint32
	defaultDuration    uint32
	defaultSampleFlags uint32
	baseDataOffset     uint64

	//for subsample
	defaultIsProtected     uint8
	defaultPerSampleIVSize uint8
	defaultCryptByteBlock  uint8
	defaultSkipByteBlock   uint8
	defaultConstantIV      []byte
	defaultKID             [16]byte
	lastSeig               *SeigSampleGroupEntry
	lastSaiz               *SaizBox
	subSamples             []sencEntry
}

func newmp4track(cid MP4_CODEC_TYPE, writer io.WriteSeeker) *mp4track {
	track := &mp4track{
		cid:        cid,
		timescale:  1000,
		stbltable:  nil,
		samplelist: make([]sampleEntry, 0),
		lastSample: &sampleCache{
			hasVcl: false,
			cache:  make([]byte, 0, 128),
		},
		writer:    writer,
		fragments: make([]movFragment, 0, 32),
		startDts:  0,
	}

	switch cid {
	case MP4_CODEC_H264:
		track.extra = new(h264ExtraData)
	case MP4_CODEC_H265:
		track.extra = newh265ExtraData()
	case MP4_CODEC_AAC:
		track.extra = new(aacExtraData)
	}
	return track
}

func (track *mp4track) addSampleEntry(entry sampleEntry) {
	if len(track.samplelist) == 0 {
		track.duration = 0
	} else {
		delta := int64(entry.dts - track.samplelist[len(track.samplelist)-1].dts)
		if delta < 0 {
			track.duration += 1
		} else {
			track.duration += uint32(delta)
		}
	}
	track.samplelist = append(track.samplelist, entry)
}

// makeStblTable makes the tables out of the list of samples.
func (track *mp4track) makeStblTable() {
	if track.stbltable == nil {
		track.stbltable = new(movstbl)
	}
	stts, ctts, stsz := new(movstts), new(movctts), track.makeSizes()
	var chunks []movchunk
	for i, sample := range track.samplelist {
		delta := uint32(1)
		last := i == len(track.samplelist)-1
		if last {
			delta = track.lastDelta()
		}
		if !last && track.samplelist[i+1].dts >= sample.dts {
			delta = uint32(track.samplelist[i+1].dts - sample.dts)
		}
		if n := len(stts.entrys); n > 0 && stts.entrys[n-1].sampleDelta == delta {
			stts.entrys[n-1].sampleCount++
		} else {
			stts.entrys = append(stts.entrys, sttsEntry{sampleCount: 1, sampleDelta: delta})
		}

		offset := uint32(sample.pts) - uint32(sample.dts)
		if n := len(ctts.entrys); n > 0 && ctts.entrys[n-1].sampleOffset == offset {
			ctts.entrys[n-1].sampleCount++
		} else {
			ctts.entrys = append(ctts.entrys, cttsEntry{sampleCount: 1, sampleOffset: offset})
		}

		if i > 0 && sample.offset == track.samplelist[i-1].offset+track.samplelist[i-1].size {
			chunks[len(chunks)-1].samplenum++
		} else {
			chunks = append(chunks, movchunk{chunknum: uint32(len(chunks)), samplenum: 1, chunkoffset: sample.offset})
		}
	}
	stts.entryCount, ctts.entryCount = uint32(len(stts.entrys)), uint32(len(ctts.entrys))

	stsc := new(movstsc)
	stco := &movstco{entryCount: uint32(len(chunks)), chunkOffsetlist: make([]uint64, len(chunks))}
	for i, chunk := range chunks {
		stco.chunkOffsetlist[i] = chunk.chunkoffset
		if i == 0 || chunk.samplenum != chunks[i-1].samplenum {
			stsc.entrys = append(stsc.entrys, stscEntry{firstChunk: chunk.chunknum + 1, sampleDescriptionIndex: 1, samplesPerChunk: chunk.samplenum})
		}
	}
	stsc.entryCount = uint32(len(stsc.entrys))

	track.stbltable.stts = stts
	track.stbltable.stsc = stsc
	track.stbltable.stco = stco
	track.stbltable.stsz = stsz
	if track.cid == MP4_CODEC_H264 || track.cid == MP4_CODEC_H265 {
		track.stbltable.ctts = ctts
	}
}

// lastDelta is how long the last sample takes. It isn't known, so it is taken to be like the
// one before it.
func (track *mp4track) lastDelta() uint32 {
	if n := len(track.samplelist); n > 1 && track.samplelist[n-1].dts > track.samplelist[n-2].dts {
		return uint32(track.samplelist[n-1].dts - track.samplelist[n-2].dts)
	}
	return 1
}

// makeSizes makes the table of sample sizes, which is one number when they are all the same.
func (track *mp4track) makeSizes() *movstsz {
	samples := track.samplelist
	stsz := &movstsz{sampleCount: uint32(len(samples))}
	if len(samples) == 0 {
		return stsz
	}
	stsz.sampleSize = uint32(samples[0].size)
	for _, sample := range samples {
		if sample.size != samples[0].size {
			stsz.sampleSize = 0
		}
	}
	if stsz.sampleSize == 0 {
		stsz.entrySizelist = make([]uint32, len(samples))
		for i, sample := range samples {
			stsz.entrySizelist[i] = uint32(sample.size)
		}
	}
	return stsz
}

func (track *mp4track) makeEmptyStblTable() {
	track.stbltable = new(movstbl)
	track.stbltable.stts = &movstts{}
	track.stbltable.stsc = &movstsc{}
	track.stbltable.stco = &movstco{}
	track.stbltable.stsz = &movstsz{}
	track.stbltable.stss = &movstss{}
}

func (track *mp4track) writeSample(sample []byte, pts, dts uint64) (err error) {
	switch track.cid {
	case MP4_CODEC_H264:
		err = track.writeH264(sample, pts, dts)
	case MP4_CODEC_H265:
		err = track.writeH265(sample, pts, dts)
	case MP4_CODEC_AAC:
		err = track.writeAAC(sample, pts, dts)
	case MP4_CODEC_G711A, MP4_CODEC_G711U:
		err = track.writeG711(sample, pts, dts)
	case MP4_CODEC_MP2, MP4_CODEC_MP3:
		err = track.writeMP3(sample, pts, dts)
	case MP4_CODEC_OPUS:
		err = track.writeOPUS(sample, pts, dts)
	}
	return err
}

// hasParameterSet tells if there is already a set with the same id.
func hasParameterSet(sets [][]byte, nalu []byte, id func([]byte) uint64) bool {
	for _, set := range sets {
		if id(set) == id(nalu) {
			return true
		}
	}
	return false
}

// setResolution takes the size of the picture from sps, unless the caller gave it.
func (track *mp4track) setResolution(read func([]byte) (uint32, uint32), sps []byte) {
	if track.width != 0 && track.height != 0 {
		return
	}
	width, height := read(sps)
	if track.width == 0 {
		track.width = width
	}
	if track.height == 0 {
		track.height = height
	}
}

// writeLastSample writes the picture that was collected.
func (track *mp4track) writeLastSample() error {
	last := track.lastSample
	offset, err := track.writer.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	size, err := track.writer.Write(last.cache)
	if err != nil {
		return err
	}
	track.addSampleEntry(sampleEntry{
		pts:                    last.pts,
		dts:                    last.dts,
		size:                   uint64(size),
		isKeyFrame:             last.isKey,
		SampleDescriptionIndex: 1,
		offset:                 uint64(offset),
	})
	last.cache = last.cache[:0]
	last.hasVcl = false
	return nil
}

func (track *mp4track) writeH264(h264 []byte, pts, dts uint64) (err error) {
	h264extra, ok := track.extra.(*h264ExtraData)
	if !ok {
		panic("must init h264ExtraData first")
	}
	codec.SplitFrameWithStartCode(h264, func(nalu []byte) bool {
		nalu_type := codec.H264NaluType(nalu)
		switch nalu_type {
		case codec.H264_NAL_SPS:
			if hasParameterSet(h264extra.spss, nalu, codec.GetSPSIdWithStartCode) {
				return true
			}
			h264extra.spss = append(h264extra.spss, append([]byte(nil), nalu...))
			track.setResolution(codec.GetH264Resolution, nalu)
		case codec.H264_NAL_PPS:
			if hasParameterSet(h264extra.ppss, nalu, codec.GetPPSIdWithStartCode) {
				return true
			}
			h264extra.ppss = append(h264extra.ppss, append([]byte(nil), nalu...))
		}
		//aud/sps/pps/sei 为帧间隔
		//通过first_slice_in_mb来判断，改nalu是否为一帧的开头
		if track.lastSample.hasVcl && isH264NewAccessUnit(nalu) {
			if err = track.writeLastSample(); err != nil {
				return false
			}
		}
		if codec.IsH264VCLNaluType(nalu_type) {
			track.lastSample.pts = pts
			track.lastSample.dts = dts
			track.lastSample.hasVcl = true
			track.lastSample.isKey = false
			if nalu_type == codec.H264_NAL_I_SLICE {
				track.lastSample.isKey = true
			}
		}
		track.lastSample.cache = codec.AppendAVCC(track.lastSample.cache, nalu)
		return true
	})
	return
}

func (track *mp4track) writeH265(h265 []byte, pts, dts uint64) (err error) {
	h265extra, ok := track.extra.(*h265ExtraData)
	if !ok {
		panic("must init h265ExtraData first")
	}
	codec.SplitFrameWithStartCode(h265, func(nalu []byte) bool {
		nalu_type := codec.H265NaluType(nalu)
		switch nalu_type {
		case codec.H265_NAL_SPS:
			h265extra.hvccExtra.UpdateSPS(nalu)
			track.setResolution(codec.GetH265Resolution, nalu)
		case codec.H265_NAL_PPS:
			h265extra.hvccExtra.UpdatePPS(nalu)
		case codec.H265_NAL_VPS:
			h265extra.hvccExtra.UpdateVPS(nalu)
		}

		if track.lastSample.hasVcl && isH265NewAccessUnit(nalu) {
			if err = track.writeLastSample(); err != nil {
				return false
			}
		}
		if codec.IsH265VCLNaluType(nalu_type) {
			track.lastSample.pts = pts
			track.lastSample.dts = dts
			track.lastSample.hasVcl = true
			track.lastSample.isKey = false
			if nalu_type >= codec.H265_NAL_SLICE_BLA_W_LP && nalu_type <= codec.H265_NAL_SLICE_CRA {
				track.lastSample.isKey = true
			}
		}
		track.lastSample.cache = codec.AppendAVCC(track.lastSample.cache, nalu)
		return true
	})
	return
}

func (track *mp4track) writeAAC(aacframes []byte, pts, dts uint64) (err error) {
	aacextra, ok := track.extra.(*aacExtraData)
	if !ok {
		return errors.New("must init aacExtraData first")
	}
	if len(aacextra.asc) == 0 {
		asc, err := codec.ConvertADTSToASC(aacframes)
		if err != nil {
			return err
		}
		aacextra.asc = asc.Encode()

		if track.chanelCount == 0 {
			track.chanelCount = asc.Channel_configuration
		}
		if track.sampleRate == 0 {
			track.sampleRate = uint32(codec.AACSampleIdxToSample(int(asc.Sample_freq_index)))
		}
		if track.sampleBits == 0 {
			// aac has no fixed bit depth, so we just set it to the default of 16
			// see AudioSampleEntry (stsd-box) and https://superuser.com/a/1173507
			track.sampleBits = 16
		}
	}

	var currentOffset int64
	if currentOffset, err = track.writer.Seek(0, io.SeekCurrent); err != nil {
		return
	}
	//某些情况下，aacframes 可能由多个aac帧组成需要分帧，否则quicktime 貌似播放有问题
	// Only the first frame is at pts. Each of them has 1024 samples, so the others follow.
	position := uint64(0)
	codec.SplitAACFrame(aacframes, func(aac []byte) {
		if err != nil {
			return
		}
		header := 7
		if aac[1]&0x01 == 0 {
			header = 9 // there is a checksum
		}
		if len(aac) <= header {
			return
		}
		later := uint64(0)
		if track.sampleRate > 0 {
			later = position * 1000 / uint64(track.sampleRate)
		}
		position += 1024
		entry := sampleEntry{
			pts:                    pts + later,
			dts:                    dts + later,
			SampleDescriptionIndex: 1,
			offset:                 uint64(currentOffset),
		}
		n := 0
		if n, err = track.writer.Write(aac[header:]); err != nil {
			return
		}
		currentOffset += int64(n)
		entry.size = uint64(n)
		track.addSampleEntry(entry)
	})

	return
}

func (track *mp4track) writeG711(g711 []byte, pts, dts uint64) (err error) {
	var currentOffset int64
	if currentOffset, err = track.writer.Seek(0, io.SeekCurrent); err != nil {
		return
	}
	entry := sampleEntry{
		pts:                    pts,
		dts:                    dts,
		size:                   0,
		SampleDescriptionIndex: 1,
		offset:                 uint64(currentOffset),
	}
	n := 0
	if n, err = track.writer.Write(g711); err != nil {
		return err
	}
	entry.size = uint64(n)
	track.addSampleEntry(entry)
	return
}

func (track *mp4track) writeMP3(mp3 []byte, pts, dts uint64) (err error) {
	if track.sampleRate == 0 {
		err = codec.SplitMp3Frames(mp3, func(head *codec.MP3FrameHead, frame []byte) {
			track.sampleRate = uint32(head.GetSampleRate())
			track.chanelCount = uint8(head.GetChannelCount())
			track.sampleBits = 16
		})
		if err != nil {
			return err
		}
		if track.sampleRate > 24000 {
			track.cid = MP4_CODEC_MP2
		} else {
			track.cid = MP4_CODEC_MP3
		}
	}
	return track.writeG711(mp3, pts, dts)
}

func (track *mp4track) writeOPUS(opus []byte, pts, dts uint64) (err error) {
	if track.sampleRate == 0 {
		opusPacket := codec.DecodeOpusPacket(opus)
		track.sampleRate = 48000 // TODO: fixed?
		track.chanelCount = 1
		if opusPacket.Stereo != 0 {
			track.chanelCount = 2
		}
		track.sampleBits = 16 // TODO: fixed
	}

	return track.writeG711(opus, pts, dts)
}

func (track *mp4track) flush() (err error) {
	var currentOffset int64
	if track.lastSample != nil && len(track.lastSample.cache) > 0 {
		if currentOffset, err = track.writer.Seek(0, io.SeekCurrent); err != nil {
			return err
		}
		entry := sampleEntry{
			pts:                    track.lastSample.pts,
			dts:                    track.lastSample.dts,
			isKeyFrame:             track.lastSample.isKey,
			size:                   0,
			SampleDescriptionIndex: 1,
			offset:                 uint64(currentOffset),
		}
		n := 0
		if n, err = track.writer.Write(track.lastSample.cache); err != nil {
			return err
		}
		entry.size = uint64(n)
		track.addSampleEntry(entry)
		track.lastSample.cache = track.lastSample.cache[:0]
		track.lastSample.hasVcl = false
		track.lastSample.isKey = false
		track.lastSample.dts = 0
		track.lastSample.pts = 0
	}
	return nil
}

func (track *mp4track) clearSamples() {
	track.samplelist = track.samplelist[:0]
}
