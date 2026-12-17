package mp4

import (
	"errors"
	"io"
	"sort"
)

// concatReadSeeker virtualizes multiple io.ReadSeeker sources into a single
// contiguous io.ReadSeeker. This allows the existing MovDemuxer to read an
// init segment followed by multiple m4s segments as if they were one file.
type concatReadSeeker struct {
	readers []io.ReadSeeker
	sizes   []int64 // size of each reader
	offsets []int64 // cumulative start offset of each reader
	total   int64   // total size across all readers
	pos     int64   // current absolute position
	current int     // index of the reader containing pos
}

func newConcatReadSeeker(readers []io.ReadSeeker) (*concatReadSeeker, error) {
	if len(readers) == 0 {
		return nil, errors.New("no readers provided")
	}

	crs := &concatReadSeeker{
		readers: readers,
		sizes:   make([]int64, len(readers)),
		offsets: make([]int64, len(readers)),
	}

	var cumulative int64
	for i, r := range readers {
		// Determine size by seeking to end
		end, err := r.Seek(0, io.SeekEnd)
		if err != nil {
			return nil, err
		}
		// Reset to beginning
		if _, err := r.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		crs.sizes[i] = end
		crs.offsets[i] = cumulative
		cumulative += end
	}
	crs.total = cumulative
	return crs, nil
}

func (crs *concatReadSeeker) findReader(absPos int64) int {
	// Binary search for the reader containing absPos
	idx := sort.Search(len(crs.offsets), func(i int) bool {
		return crs.offsets[i]+crs.sizes[i] > absPos
	})
	if idx >= len(crs.readers) {
		return len(crs.readers) - 1
	}
	return idx
}

func (crs *concatReadSeeker) Read(p []byte) (int, error) {
	total := 0
	for total < len(p) && crs.pos < crs.total && crs.current < len(crs.readers) {
		left := crs.sizes[crs.current] - (crs.pos - crs.offsets[crs.current])
		if left <= 0 {
			crs.current++
			if crs.current < len(crs.readers) {
				if _, err := crs.readers[crs.current].Seek(0, io.SeekStart); err != nil {
					return total, err
				}
			}
			continue
		}
		part := p[total:]
		if int64(len(part)) > left {
			part = part[:left]
		}
		n, err := crs.readers[crs.current].Read(part)
		total += n
		crs.pos += int64(n)
		if errors.Is(err, io.EOF) && int64(n) < left {
			return total, io.ErrUnexpectedEOF // it is shorter than it was
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return total, err
		}
	}
	if total == 0 && len(p) > 0 {
		return 0, io.EOF
	}
	return total, nil
}

func (crs *concatReadSeeker) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = crs.pos + offset
	case io.SeekEnd:
		abs = crs.total + offset
	default:
		return 0, errors.New("invalid whence")
	}

	if abs < 0 {
		return 0, errors.New("seek before start")
	}

	crs.pos = abs

	if abs >= crs.total {
		// Position at end — valid for size queries
		crs.current = len(crs.readers) - 1
		return abs, nil
	}

	crs.current = crs.findReader(abs)
	localPos := abs - crs.offsets[crs.current]
	if _, err := crs.readers[crs.current].Seek(localPos, io.SeekStart); err != nil {
		return 0, err
	}

	return abs, nil
}

// NewConcatReadSeeker creates a virtual io.ReadSeeker that concatenates
// multiple io.ReadSeeker sources into a single contiguous stream.
func NewConcatReadSeeker(readers []io.ReadSeeker) (io.ReadSeeker, error) {
	return newConcatReadSeeker(readers)
}

// MuxOption configures the output format for ConcatM4S and MergeM4S.
type MuxOption func(*muxConfig)

type muxConfig struct {
	fragment bool
}

// WithFragmentOutput configures the output as fragmented MP4 instead of
// standard MP4. Fragmented output is crash-resilient: fragments are flushed
// on each keyframe, so if the process dies, everything up to the last flushed
// fragment is playable.
func WithFragmentOutput() MuxOption {
	return func(c *muxConfig) {
		c.fragment = true
	}
}

func buildMuxConfig(options []MuxOption) muxConfig {
	var cfg muxConfig
	for _, opt := range options {
		opt(&cfg)
	}
	return cfg
}

func createMuxerFromConfig(w io.WriteSeeker, cfg muxConfig) (*Movmuxer, error) {
	if cfg.fragment {
		return CreateMp4Muxer(w, WithMp4Flag(MP4_FLAG_FRAGMENT|MP4_FLAG_KEYFRAME))
	}
	return CreateMp4Muxer(w)
}

func addTrackFromInfo(muxer *Movmuxer, info TrackInfo) uint32 {
	if isVideo(info.Cid) {
		return muxer.AddVideoTrack(info.Cid,
			WithVideoWidth(info.Width),
			WithVideoHeight(info.Height),
		)
	}
	return muxer.AddAudioTrack(info.Cid,
		WithAudioChannelCount(info.ChannelCount),
		WithAudioSampleRate(info.SampleRate),
		WithAudioSampleBits(uint8(info.SampleSize)),
		WithExtraData(info.ExtraData),
	)
}

// ConcatM4S concatenates an init segment and multiple m4s media segments into
// a single MP4 file. By default the output is a standard MP4. Use
// WithFragmentOutput() for crash-resilient fragmented MP4 output.
func ConcatM4S(w io.WriteSeeker, init io.ReadSeeker, segments []io.ReadSeeker, options ...MuxOption) error {
	cfg := buildMuxConfig(options)

	// Build a virtual reader: init + all segments
	readers := make([]io.ReadSeeker, 0, 1+len(segments))
	readers = append(readers, init)
	readers = append(readers, segments...)

	concat, err := newConcatReadSeeker(readers)
	if err != nil {
		return err
	}

	// Demux
	demuxer := CreateMp4Demuxer(concat)
	infos, err := demuxer.ReadHead()
	if err != nil {
		return err
	}

	// Create output muxer
	muxer, err := createMuxerFromConfig(w, cfg)
	if err != nil {
		return err
	}

	// Map demuxer track IDs to muxer track IDs
	trackMap := make(map[int]uint32)
	for _, info := range infos {
		muxTrackId := addTrackFromInfo(muxer, info)
		trackMap[info.TrackId] = muxTrackId
	}

	// Remux all packets
	for {
		pkt, err := demuxer.ReadPacket()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
		muxTrackId, ok := trackMap[pkt.TrackId]
		if !ok {
			continue
		}
		if err := muxer.Write(muxTrackId, pkt.Data, pkt.Pts, pkt.Dts); err != nil {
			return err
		}
	}

	return muxer.WriteTrailer()
}

// M4SStream represents a single media stream (audio or video) consisting of
// an init segment and one or more m4s media segments.
type M4SStream struct {
	Init     io.ReadSeeker
	Segments []io.ReadSeeker
}

type demuxerState struct {
	demuxer *MovDemuxer
	infos   []TrackInfo
	pending *AVPacket
	tracks  map[int]uint32 // from its own track to that in the output
}

// MergeM4S merges multiple independent m4s streams (e.g., separate audio and
// video) into a single MP4 file. Each stream has its own init segment and
// media segments. By default the output is a standard MP4. Use
// WithFragmentOutput() for crash-resilient fragmented MP4 output.
func MergeM4S(w io.WriteSeeker, streams []M4SStream, options ...MuxOption) error {
	cfg := buildMuxConfig(options)

	if len(streams) == 0 {
		return errors.New("no streams provided")
	}

	states := make([]demuxerState, len(streams))
	for i, stream := range streams {
		if err := states[i].open(stream); err != nil {
			return err
		}
	}
	muxer, err := createMuxerFromConfig(w, cfg)
	if err != nil {
		return err
	}
	for i := range states {
		states[i].tracks = make(map[int]uint32)
		for _, info := range states[i].infos {
			states[i].tracks[info.TrackId] = addTrackFromInfo(muxer, info)
		}
		if err = states[i].next(); err != nil {
			return err
		}
	}

	// All streams start from the same moment, the earliest one, so that they stay in sync.
	first := earliest(states)
	if first == nil {
		return muxer.WriteTrailer()
	}
	origin := first.pending.Dts
	for state := first; state != nil; state = earliest(states) {
		packet := state.pending
		if track, ok := state.tracks[packet.TrackId]; ok {
			if err = muxer.Write(track, packet.Data, packet.Pts-origin, packet.Dts-origin); err != nil {
				return err
			}
		}
		if err = state.next(); err != nil {
			return err
		}
	}
	return muxer.WriteTrailer()
}

func (state *demuxerState) open(stream M4SStream) error {
	concat, err := newConcatReadSeeker(append([]io.ReadSeeker{stream.Init}, stream.Segments...))
	if err != nil {
		return err
	}
	state.demuxer = CreateMp4Demuxer(concat)
	state.infos, err = state.demuxer.ReadHead()
	return err
}

// next reads the next packet into pending, which is nil after the last one.
func (state *demuxerState) next() (err error) {
	state.pending, err = state.demuxer.ReadPacket()
	if errors.Is(err, io.EOF) {
		state.pending, err = nil, nil
	}
	return err
}

// earliest returns the stream whose packet comes first, or nil when all are done.
func earliest(states []demuxerState) *demuxerState {
	var first *demuxerState
	for i := range states {
		if states[i].pending != nil && (first == nil || states[i].pending.Dts < first.pending.Dts) {
			first = &states[i]
		}
	}
	return first
}
