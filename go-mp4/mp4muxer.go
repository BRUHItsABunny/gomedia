package mp4

import (
	"encoding/binary"
	"errors"
	"io"

	"github.com/BRUHItsABunny/gomedia/internal/bufseek"
)

type MP4_FLAG uint32

// ffmpeg movenc.h
const (
	MP4_FLAG_FRAGMENT MP4_FLAG = (1 << 1)
	MP4_FLAG_KEYFRAME MP4_FLAG = (1 << 3)
	MP4_FLAG_CUSTOM   MP4_FLAG = (1 << 5)
	MP4_FLAG_DASH     MP4_FLAG = (1 << 11)
)

func (f MP4_FLAG) has(ff MP4_FLAG) bool {
	return (f & ff) != 0
}

func (f MP4_FLAG) isFragment() bool {
	return (f & MP4_FLAG_FRAGMENT) != 0
}

func (f MP4_FLAG) isDash() bool {
	return (f & MP4_FLAG_DASH) != 0
}

type OnFragment func(duration uint32, firstPts, firstDts uint64)
type Movmuxer struct {
	writer         io.WriteSeeker
	buffered       *bufseek.Writer // writer, for a file without fragments
	nextTrackId    uint32
	nextFragmentId uint32
	mdatOffset     uint32
	tracks         map[uint32]*mp4track
	movFlag        MP4_FLAG
	onNewFragment  OnFragment
}

type MuxerOption func(muxer *Movmuxer)

func WithMp4Flag(f MP4_FLAG) MuxerOption {
	return func(muxer *Movmuxer) {
		muxer.movFlag |= f
	}
}

func CreateMp4Muxer(w io.WriteSeeker, options ...MuxerOption) (*Movmuxer, error) {
	muxer := &Movmuxer{
		writer:         w,
		nextTrackId:    1,
		nextFragmentId: 1,
		tracks:         make(map[uint32]*mp4track),
		movFlag:        MP4_FLAG_KEYFRAME,
	}

	for _, opt := range options {
		opt(muxer)
	}

	if !muxer.movFlag.isFragment() && !muxer.movFlag.isDash() {
		// Fragments have to be out when they are done. A whole file is of no use before its
		// trailer, so it can have a buffer until then.
		buffered, err := bufseek.NewWriter(w)
		if err != nil {
			return nil, err
		}
		muxer.writer, muxer.buffered = buffered, buffered
		ftyp := NewFileTypeBox()
		ftyp.Major_brand = mov_tag(isom)
		ftyp.Minor_version = 0x200
		ftyp.Compatible_brands = make([]uint32, 4)
		ftyp.Compatible_brands[0] = mov_tag(isom)
		ftyp.Compatible_brands[1] = mov_tag(iso2)
		ftyp.Compatible_brands[2] = mov_tag(avc1)
		ftyp.Compatible_brands[3] = mov_tag(mp41)
		length, boxdata := ftyp.Encode()
		_, err = muxer.writer.Write(boxdata[0:length])
		if err != nil {
			return nil, err
		}
		free := NewFreeBox()
		freelen, freeboxdata := free.Encode()
		_, err = muxer.writer.Write(freeboxdata[0:freelen])
		if err != nil {
			return nil, err
		}
		currentOffset, err := muxer.writer.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, err
		}
		muxer.mdatOffset = uint32(currentOffset)
		mdat := BasicBox{Type: [4]byte{'m', 'd', 'a', 't'}}
		mdat.Size = 8
		mdatlen, mdatBox := mdat.Encode()
		_, err = muxer.writer.Write(mdatBox[0:mdatlen])
		if err != nil {
			return nil, err
		}
	}
	return muxer, nil
}

type TrackOption func(track *mp4track)

func WithVideoWidth(width uint32) TrackOption {
	return func(track *mp4track) {
		track.width = width
	}
}

func WithVideoHeight(height uint32) TrackOption {
	return func(track *mp4track) {
		track.height = height
	}
}

func WithAudioChannelCount(channelCount uint8) TrackOption {
	return func(track *mp4track) {
		track.chanelCount = channelCount
	}
}

func WithAudioSampleRate(sampleRate uint32) TrackOption {
	return func(track *mp4track) {
		track.sampleRate = sampleRate
	}
}

func WithAudioSampleBits(sampleBits uint8) TrackOption {
	return func(track *mp4track) {
		track.sampleBits = sampleBits
	}
}

func WithExtraData(extraData []byte) TrackOption {
	return func(track *mp4track) {
		track.extraData = make([]byte, len(extraData))
		copy(track.extraData, extraData)
	}
}

func (muxer *Movmuxer) AddAudioTrack(cid MP4_CODEC_TYPE, options ...TrackOption) uint32 {
	return muxer.addTrack(cid, options...)
}

func (muxer *Movmuxer) AddVideoTrack(cid MP4_CODEC_TYPE, options ...TrackOption) uint32 {
	return muxer.addTrack(cid, options...)
}

func (muxer *Movmuxer) addTrack(cid MP4_CODEC_TYPE, options ...TrackOption) uint32 {
	var track *mp4track
	if muxer.movFlag.isDash() || muxer.movFlag.isFragment() {
		track = newmp4track(cid, newFmp4WriterSeeker(1024*1024))
	} else {
		track = newmp4track(cid, muxer.writer)
	}
	track.trackId = muxer.nextTrackId
	muxer.tracks[muxer.nextTrackId] = track
	muxer.nextTrackId++

	for _, opt := range options {
		opt(track)
	}

	return track.trackId
}

func (muxer *Movmuxer) Write(track uint32, data []byte, pts uint64, dts uint64) error {
	mp4track := muxer.tracks[track]
	if mp4track == nil {
		return errors.New("mp4: there is no such track")
	}
	err := mp4track.writeSample(data, pts, dts)
	if err != nil {
		return err
	}

	if !muxer.movFlag.isFragment() && !muxer.movFlag.isDash() {
		return err
	}

	if isAudio(mp4track.cid) {
		return nil
	}

	// isCustion := muxer.movFlag.has(MP4_FLAG_CUSTOM)
	isKeyFrag := muxer.movFlag.has(MP4_FLAG_KEYFRAME)
	if isKeyFrag {
		if mp4track.lastSample.isKey && mp4track.duration > 0 {
			err = muxer.flushFragment()
			if err != nil {
				return err
			}
			if muxer.onNewFragment != nil {
				muxer.onNewFragment(mp4track.duration, mp4track.startPts, mp4track.startDts)
			}
		}
	}

	return nil
}

func (muxer *Movmuxer) WriteTrailer() (err error) {

	for _, track := range muxer.tracks {
		if err = track.flush(); err != nil {
			return
		}
	}

	switch {
	case muxer.movFlag.isDash():
	case muxer.movFlag.isFragment():
		err = muxer.flushFragment()
		if err != nil {
			return err
		}
		for _, track := range muxer.tracks {
			if isAudio(track.cid) {
				continue
			}
			if muxer.onNewFragment != nil {
				muxer.onNewFragment(track.duration, track.startPts, track.startPts)
			}
		}
		return muxer.writeMfra()
	default:
		if err = muxer.reWriteMdatSize(); err != nil {
			return err
		}
		if err = muxer.writeMoov(muxer.writer); err != nil {
			return err
		}
		return muxer.buffered.Flush()
	}
	return
}

func (muxer *Movmuxer) ReBindWriter(w io.WriteSeeker) {
	muxer.writer = w
}

func (muxer *Movmuxer) OnNewFragment(onFragment OnFragment) {
	muxer.onNewFragment = onFragment
}

func (muxer *Movmuxer) WriteInitSegment(w io.Writer) error {
	ftypBox := makeFtypBox(mov_tag(iso5), 0x200, []uint32{mov_tag(iso5), mov_tag(iso6), mov_tag(mp41)})
	_, err := w.Write(ftypBox)
	if err != nil {
		return err
	}
	return muxer.writeMoov(w)
}

func (muxer *Movmuxer) reWriteMdatSize() error {
	end, err := muxer.writer.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	at := int64(muxer.mdatOffset)
	size := end - at
	header := make([]byte, 4)
	if size > 0xFFFFFFFF {
		// The longer header takes the place of the empty box that is before this one.
		mdat := BasicBox{Type: [4]byte{'m', 'd', 'a', 't'}, Size: uint64(size + 8)}
		length, box := mdat.Encode()
		header = box[:length]
		at -= 8
	} else {
		binary.BigEndian.PutUint32(header, uint32(size))
	}
	if _, err = muxer.writer.Seek(at, io.SeekStart); err != nil {
		return err
	}
	if _, err = muxer.writer.Write(header); err != nil {
		return err
	}
	_, err = muxer.writer.Seek(end, io.SeekStart)
	return err
}

func (muxer *Movmuxer) writeMoov(w io.Writer) (err error) {
	var mvhd []byte
	var mvex []byte
	if muxer.movFlag.isDash() || muxer.movFlag.isFragment() {
		mvhd = makeMvhdBox(muxer.nextTrackId, 0)
		mvex = makeMvex(muxer)
	} else {
		scheduleTracks(muxer.tracks)
		longest := uint32(0)
		for _, track := range muxer.tracks {
			if end := uint32(track.showing.delay + track.showing.length); end > longest {
				longest = end
			}
		}
		mvhd = makeMvhdBox(muxer.nextTrackId, longest)
	}
	moovsize := len(mvhd) + len(mvex)
	traks := make([][]byte, len(muxer.tracks))
	for i := uint32(1); i < muxer.nextTrackId; i++ {
		traks[i-1] = makeTrak(muxer.tracks[i], muxer.movFlag)
		moovsize += len(traks[i-1])
	}

	moov := BasicBox{Type: [4]byte{'m', 'o', 'o', 'v'}}
	moov.Size = 8 + uint64(moovsize)
	offset, moovBox := moov.Encode()
	copy(moovBox[offset:], mvhd)
	offset += len(mvhd)
	for _, trak := range traks {
		copy(moovBox[offset:], trak)
		offset += len(trak)
	}
	copy(moovBox[offset:], mvex)
	_, err = w.Write(moovBox)
	return
}

func (muxer *Movmuxer) writeMfra() (err error) {
	mfraSize := 0
	tfras := make([][]byte, len(muxer.tracks))
	for i := uint32(1); i < muxer.nextTrackId; i++ {
		tfras[i-1] = makeTfraBox(muxer.tracks[i])
		mfraSize += len(tfras[i-1])
	}

	mfro := makeMfroBox(uint32(mfraSize) + 16)
	mfraSize += len(mfro)
	mfra := BasicBox{Type: [4]byte{'m', 'f', 'r', 'a'}}
	mfra.Size = 8 + uint64(mfraSize)
	offset, mfraBox := mfra.Encode()
	for _, tfra := range tfras {
		copy(mfraBox[offset:], tfra)
		offset += len(tfra)
	}
	copy(mfraBox[offset:], mfro)
	_, err = muxer.writer.Write(mfraBox)
	return
}

func (muxer *Movmuxer) FlushFragment() (err error) {
	for _, track := range muxer.tracks {
		track.flush()
	}
	return muxer.flushFragment()
}

// writeSegmentIndex writes what DASH wants before a fragment of the given size.
func (muxer *Movmuxer) writeSegmentIndex(size uint32) error {
	if _, err := muxer.writer.Write(makeStypBox(mov_tag(msdh), 0, []uint32{mov_tag(msdh), mov_tag(msix)})); err != nil {
		return err
	}
	for i := uint32(1); i < muxer.nextTrackId; i++ {
		after := 52 * (muxer.nextTrackId - 1 - i) // the indexes of the other tracks
		if _, err := muxer.writer.Write(makeSidxBox(muxer.tracks[i], after, size+after)); err != nil {
			return err
		}
	}
	return nil
}

func (muxer *Movmuxer) flushFragment() (err error) {

	if muxer.movFlag.isFragment() && muxer.nextFragmentId == 1 {
		if err = muxer.WriteInitSegment(muxer.writer); err != nil {
			return err
		}
	}

	var moofOffset int64
	if moofOffset, err = muxer.writer.Seek(0, io.SeekCurrent); err != nil {
		return err
	}
	var mdatlen uint64 = 0
	for i := uint32(1); i < muxer.nextTrackId; i++ {
		if len(muxer.tracks[i].samplelist) == 0 {
			continue
		}
		for j := 0; j < len(muxer.tracks[i].samplelist); j++ {
			muxer.tracks[i].samplelist[j].offset += mdatlen
		}
		ws := muxer.tracks[i].writer.(*fmp4WriterSeeker)
		mdatlen += uint64(len(ws.buffer))
	}
	mdatlen += 8

	moofSize := 0
	mfhd := makeMfhdBox(muxer.nextFragmentId)

	moofSize += len(mfhd)
	trafs := make([][]byte, len(muxer.tracks))
	for i := uint32(1); i < muxer.nextTrackId; i++ {
		traf := makeTraf(muxer.tracks[i], uint64(moofOffset), uint64(0))
		moofSize += len(traf)
		trafs[i-1] = traf
	}

	moofSize += 8 //moof box
	mfhd = makeMfhdBox(muxer.nextFragmentId)
	trafs = make([][]byte, len(muxer.tracks))
	for i := uint32(1); i < muxer.nextTrackId; i++ {
		traf := makeTraf(muxer.tracks[i], uint64(moofOffset), uint64(moofSize+8)) //moofSize + 8(mdat box)
		trafs[i-1] = traf
	}
	muxer.nextFragmentId++

	moof := BasicBox{Type: [4]byte{'m', 'o', 'o', 'f'}}
	moof.Size = uint64(moofSize)
	offset, moofBox := moof.Encode()
	copy(moofBox[offset:], mfhd)
	offset += len(mfhd)
	for i := range trafs {
		copy(moofBox[offset:], trafs[i])
		offset += len(trafs[i])
	}

	mdat := BasicBox{Type: [4]byte{'m', 'd', 'a', 't'}}
	mdat.Size = 8
	_, mdatBox := mdat.Encode()

	if muxer.movFlag.isDash() {
		if err = muxer.writeSegmentIndex(uint32(mdatlen) + uint32(len(moofBox))); err != nil {
			return err
		}
	}

	_, err = muxer.writer.Write(moofBox)
	if err != nil {
		return err
	}
	binary.BigEndian.PutUint32(mdatBox, uint32(mdatlen))
	_, err = muxer.writer.Write(mdatBox)
	if err != nil {
		return err
	}

	for i := uint32(1); i < muxer.nextTrackId; i++ {
		if len(muxer.tracks[i].samplelist) > 0 {
			firstPts := muxer.tracks[i].samplelist[0].pts
			firstDts := muxer.tracks[i].samplelist[0].dts
			lastPts := muxer.tracks[i].samplelist[len(muxer.tracks[i].samplelist)-1].pts
			lastDts := muxer.tracks[i].samplelist[len(muxer.tracks[i].samplelist)-1].dts
			frag := movFragment{
				offset:   uint64(moofOffset),
				duration: muxer.tracks[i].duration,
				firstDts: firstDts,
				firstPts: firstPts,
				lastPts:  lastPts,
				lastDts:  lastDts,
			}
			muxer.tracks[i].fragments = append(muxer.tracks[i].fragments, frag)
		}
		ws := muxer.tracks[i].writer.(*fmp4WriterSeeker)
		_, err = muxer.writer.Write(ws.buffer)
		if err != nil {
			return err
		}
		ws.buffer = ws.buffer[:0]
		ws.offset = 0
		muxer.tracks[i].clearSamples()
	}
	return nil
}
