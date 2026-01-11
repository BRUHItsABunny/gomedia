package webm

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
)

// Track represents a track in the muxer
type Track struct {
	TrackNumber  uint64
	TrackUID     uint64
	TrackType    uint8
	CodecID      string
	CodecPrivate []byte
	// Video
	PixelWidth  uint64
	PixelHeight uint64
	// Video colour metadata
	MatrixCoefficients      uint64
	BitsPerChannel          uint64
	ChromaSubsamplingHorz   uint64
	ChromaSubsamplingVert   uint64
	CbSubsamplingHorz       uint64
	CbSubsamplingVert       uint64
	ChromaSitingHorz        uint64
	ChromaSitingVert        uint64
	ColourRange             uint64
	TransferCharacteristics uint64
	Primaries               uint64
	// Audio
	SamplingFrequency float64
	Channels          uint64
	BitDepth          uint64
	// Opus specific
	CodecDelay  uint64
	SeekPreRoll uint64
	// Internal
	lastTimestamp int64
}

// Cluster holds cluster data during muxing
type cluster struct {
	timestamp    int64
	data         bytes.Buffer
	simpleBlocks []simpleBlockEntry
}

type simpleBlockEntry struct {
	trackNumber uint64
	timestamp   int16
	keyframe    bool
	data        []byte
}

// Muxer is a WebM muxer
type Muxer struct {
	writer io.WriteSeeker

	tracks          []*Track
	nextTrackNumber uint64

	timestampScale uint64
	duration       float64

	// Current cluster state
	currentCluster     *cluster
	clusterTimestamp   int64
	maxClusterSize     int
	maxClusterDuration int64 // in timestamp units

	// Cue points for seeking
	cuePoints []cuePoint

	// Positions for later fixup
	segmentOffset  int64
	segmentSizePos int64
	durationPos    int64
	cuesPos        int64

	// State
	headerWritten  bool
	firstTimestamp int64
	lastTimestamp  int64
}

type cuePoint struct {
	time            uint64
	track           uint64
	clusterPosition uint64
}

// MuxerOption is a function that configures the muxer
type MuxerOption func(*Muxer)

// WithTimestampScale sets the timestamp scale (default 1000000 = 1ms)
func WithTimestampScale(scale uint64) MuxerOption {
	return func(m *Muxer) {
		m.timestampScale = scale
	}
}

// WithMaxClusterDuration sets the maximum cluster duration in milliseconds
func WithMaxClusterDuration(durationMs int64) MuxerOption {
	return func(m *Muxer) {
		m.maxClusterDuration = durationMs
	}
}

// CreateWebMMuxer creates a new WebM muxer
func CreateWebMMuxer(w io.WriteSeeker, options ...MuxerOption) *Muxer {
	m := &Muxer{
		writer:             w,
		nextTrackNumber:    1,
		timestampScale:     DefaultTimestampScale,
		maxClusterSize:     5 * 1024 * 1024, // 5MB
		maxClusterDuration: 5000,            // 5 seconds
		firstTimestamp:     -1,
	}

	for _, opt := range options {
		opt(m)
	}

	return m
}

// AddVideoTrack adds a video track
func (m *Muxer) AddVideoTrack(codecID string, width, height uint64, codecPrivate []byte) uint64 {
	track := &Track{
		TrackNumber:  m.nextTrackNumber,
		TrackUID:     m.nextTrackNumber * 12345, // Simple UID generation
		TrackType:    TrackTypeVideo,
		CodecID:      codecID,
		PixelWidth:   width,
		PixelHeight:  height,
		CodecPrivate: codecPrivate,
	}
	m.tracks = append(m.tracks, track)
	m.nextTrackNumber++
	return track.TrackNumber
}

// AddVideoTrackFromInfo adds a video track from TrackInfo, preserving all metadata
func (m *Muxer) AddVideoTrackFromInfo(info *TrackInfo) uint64 {
	track := &Track{
		TrackNumber:             m.nextTrackNumber,
		TrackUID:                m.nextTrackNumber * 12345,
		TrackType:               TrackTypeVideo,
		CodecID:                 info.CodecID,
		PixelWidth:              info.PixelWidth,
		PixelHeight:             info.PixelHeight,
		CodecPrivate:            info.CodecPrivate,
		MatrixCoefficients:      info.MatrixCoefficients,
		BitsPerChannel:          info.BitsPerChannel,
		ChromaSubsamplingHorz:   info.ChromaSubsamplingHorz,
		ChromaSubsamplingVert:   info.ChromaSubsamplingVert,
		CbSubsamplingHorz:       info.CbSubsamplingHorz,
		CbSubsamplingVert:       info.CbSubsamplingVert,
		ChromaSitingHorz:        info.ChromaSitingHorz,
		ChromaSitingVert:        info.ChromaSitingVert,
		ColourRange:             info.ColourRange,
		TransferCharacteristics: info.TransferCharacteristics,
		Primaries:               info.Primaries,
	}
	m.tracks = append(m.tracks, track)
	m.nextTrackNumber++
	return track.TrackNumber
}

// AddAudioTrackFromInfo adds an audio track from TrackInfo, preserving all metadata
func (m *Muxer) AddAudioTrackFromInfo(info *TrackInfo) uint64 {
	track := &Track{
		TrackNumber:       m.nextTrackNumber,
		TrackUID:          m.nextTrackNumber * 12345,
		TrackType:         TrackTypeAudio,
		CodecID:           info.CodecID,
		SamplingFrequency: info.SamplingFrequency,
		Channels:          info.Channels,
		BitDepth:          info.BitDepth,
		CodecPrivate:      info.CodecPrivate,
		CodecDelay:        info.CodecDelay,
		SeekPreRoll:       info.SeekPreRoll,
	}

	// Opus specific settings if not already set
	if info.CodecID == CodecIDOpus {
		if track.CodecDelay == 0 {
			track.CodecDelay = 6500000 // 6.5ms in nanoseconds
		}
		if track.SeekPreRoll == 0 {
			track.SeekPreRoll = 80000000 // 80ms in nanoseconds
		}
	}

	m.tracks = append(m.tracks, track)
	m.nextTrackNumber++
	return track.TrackNumber
}

// AddAudioTrack adds an audio track
func (m *Muxer) AddAudioTrack(codecID string, sampleRate float64, channels uint64, codecPrivate []byte) uint64 {
	track := &Track{
		TrackNumber:       m.nextTrackNumber,
		TrackUID:          m.nextTrackNumber * 12345,
		TrackType:         TrackTypeAudio,
		CodecID:           codecID,
		SamplingFrequency: sampleRate,
		Channels:          channels,
		CodecPrivate:      codecPrivate,
	}

	// Opus specific settings
	if codecID == CodecIDOpus {
		track.CodecDelay = 6500000   // 6.5ms in nanoseconds
		track.SeekPreRoll = 80000000 // 80ms in nanoseconds
	}

	m.tracks = append(m.tracks, track)
	m.nextTrackNumber++
	return track.TrackNumber
}

// AddVP9Track is a convenience function to add a VP9 video track
func (m *Muxer) AddVP9Track(width, height uint64) uint64 {
	return m.AddVideoTrack(CodecIDVP9, width, height, nil)
}

// AddOpusTrack is a convenience function to add an Opus audio track
func (m *Muxer) AddOpusTrack(sampleRate float64, channels uint64, codecPrivate []byte) uint64 {
	return m.AddAudioTrack(CodecIDOpus, sampleRate, channels, codecPrivate)
}

// WriteHeader writes the WebM header
func (m *Muxer) WriteHeader() error {
	if m.headerWritten {
		return nil
	}

	// Write EBML header
	if err := m.writeEBMLHeader(); err != nil {
		return err
	}

	// Write Segment with unknown size (will be fixed up later)
	if err := m.writeSegmentStart(); err != nil {
		return err
	}

	// Write Info element
	if err := m.writeInfo(); err != nil {
		return err
	}

	// Write Tracks element
	if err := m.writeTracks(); err != nil {
		return err
	}

	m.headerWritten = true
	return nil
}

// writeEBMLHeader writes the EBML header
func (m *Muxer) writeEBMLHeader() error {
	var buf bytes.Buffer

	// DocType = "webm"
	docType := []byte(WebMDocType)
	buf.Write(EncodeElementID(IDDocType))
	buf.Write(EncodeVINT(uint64(len(docType))))
	buf.Write(docType)

	// DocTypeVersion = 4
	buf.Write(EncodeElementID(IDDocTypeVersion))
	buf.Write(EncodeVINT(1))
	buf.WriteByte(4)

	// DocTypeReadVersion = 2
	buf.Write(EncodeElementID(IDDocTypeReadVersion))
	buf.Write(EncodeVINT(1))
	buf.WriteByte(2)

	// EBMLVersion = 1
	buf.Write(EncodeElementID(IDEBMLVersion))
	buf.Write(EncodeVINT(1))
	buf.WriteByte(1)

	// EBMLReadVersion = 1
	buf.Write(EncodeElementID(IDEBMLReadVersion))
	buf.Write(EncodeVINT(1))
	buf.WriteByte(1)

	// EBMLMaxIDLength = 4
	buf.Write(EncodeElementID(IDEBMLMaxIDLength))
	buf.Write(EncodeVINT(1))
	buf.WriteByte(4)

	// EBMLMaxSizeLength = 8
	buf.Write(EncodeElementID(IDEBMLMaxSizeLength))
	buf.Write(EncodeVINT(1))
	buf.WriteByte(8)

	// Write EBML header element
	WriteElement(m.writer, IDEBMLHeader, uint64(buf.Len()))
	_, err := m.writer.Write(buf.Bytes())
	return err
}

// writeSegmentStart writes the Segment element with unknown size
func (m *Muxer) writeSegmentStart() error {
	m.segmentSizePos, _ = m.writer.Seek(0, io.SeekCurrent)
	WriteElementUnknownSize(m.writer, IDSegment)
	m.segmentOffset, _ = m.writer.Seek(0, io.SeekCurrent)
	return nil
}

// writeInfo writes the Info element
func (m *Muxer) writeInfo() error {
	var buf bytes.Buffer

	// TimestampScale
	tsData := make([]byte, 8)
	binary.BigEndian.PutUint64(tsData, m.timestampScale)
	// Remove leading zeros
	for len(tsData) > 1 && tsData[0] == 0 {
		tsData = tsData[1:]
	}
	buf.Write(EncodeElementID(IDTimestampScale))
	buf.Write(EncodeVINT(uint64(len(tsData))))
	buf.Write(tsData)

	// MuxingApp
	muxingApp := []byte("gomedia webm muxer")
	buf.Write(EncodeElementID(IDMuxingApp))
	buf.Write(EncodeVINT(uint64(len(muxingApp))))
	buf.Write(muxingApp)

	// WritingApp
	writingApp := []byte("gomedia")
	buf.Write(EncodeElementID(IDWritingApp))
	buf.Write(EncodeVINT(uint64(len(writingApp))))
	buf.Write(writingApp)

	// Duration placeholder (8 bytes float, will be fixed up)
	// Record position before adding Duration element
	durationElementOffset := buf.Len()
	buf.Write(EncodeElementID(IDDuration))
	buf.Write(EncodeVINT(8))
	durationBytes := make([]byte, 8)
	buf.Write(durationBytes)

	// Write Info element header
	infoHeaderSize := ElementIDSize(IDInfo) + VINTSize(uint64(buf.Len()))
	currentPos, _ := m.writer.Seek(0, io.SeekCurrent)

	// Calculate the exact position where duration data (8 bytes) starts
	// Position = current + info header + offset to Duration element + Duration element header (ID + size)
	durationIDSize := ElementIDSize(IDDuration)
	durationSizeVINT := VINTSize(8)
	m.durationPos = currentPos + int64(infoHeaderSize) + int64(durationElementOffset) + int64(durationIDSize) + int64(durationSizeVINT)

	WriteElement(m.writer, IDInfo, uint64(buf.Len()))
	_, err := m.writer.Write(buf.Bytes())
	return err
}

// writeTracks writes the Tracks element
func (m *Muxer) writeTracks() error {
	var tracksBuf bytes.Buffer

	for _, track := range m.tracks {
		trackEntry := m.buildTrackEntry(track)
		WriteElement(&tracksBuf, IDTrackEntry, uint64(len(trackEntry)))
		tracksBuf.Write(trackEntry)
	}

	WriteElement(m.writer, IDTracks, uint64(tracksBuf.Len()))
	_, err := m.writer.Write(tracksBuf.Bytes())
	return err
}

// buildTrackEntry builds a TrackEntry element
func (m *Muxer) buildTrackEntry(track *Track) []byte {
	var buf bytes.Buffer

	// TrackNumber
	buf.Write(EncodeElementID(IDTrackNumber))
	buf.Write(EncodeVINT(uint64(UintSize(track.TrackNumber))))
	WriteUint(&buf, track.TrackNumber)

	// TrackUID
	buf.Write(EncodeElementID(IDTrackUID))
	buf.Write(EncodeVINT(uint64(UintSize(track.TrackUID))))
	WriteUint(&buf, track.TrackUID)

	// TrackType
	buf.Write(EncodeElementID(IDTrackType))
	buf.Write(EncodeVINT(1))
	buf.WriteByte(track.TrackType)

	// FlagLacing = 0 (no lacing)
	buf.Write(EncodeElementID(IDFlagLacing))
	buf.Write(EncodeVINT(1))
	buf.WriteByte(0)

	// CodecID
	codecID := []byte(track.CodecID)
	buf.Write(EncodeElementID(IDCodecID))
	buf.Write(EncodeVINT(uint64(len(codecID))))
	buf.Write(codecID)

	// CodecPrivate
	if len(track.CodecPrivate) > 0 {
		buf.Write(EncodeElementID(IDCodecPrivate))
		buf.Write(EncodeVINT(uint64(len(track.CodecPrivate))))
		buf.Write(track.CodecPrivate)
	}

	// CodecDelay (for Opus)
	if track.CodecDelay > 0 {
		buf.Write(EncodeElementID(IDCodecDelay))
		buf.Write(EncodeVINT(uint64(UintSize(track.CodecDelay))))
		WriteUint(&buf, track.CodecDelay)
	}

	// SeekPreRoll (for Opus)
	if track.SeekPreRoll > 0 {
		buf.Write(EncodeElementID(IDSeekPreRoll))
		buf.Write(EncodeVINT(uint64(UintSize(track.SeekPreRoll))))
		WriteUint(&buf, track.SeekPreRoll)
	}

	// Video or Audio specific elements
	if track.TrackType == TrackTypeVideo {
		video := m.buildVideoElement(track)
		buf.Write(EncodeElementID(IDVideo))
		buf.Write(EncodeVINT(uint64(len(video))))
		buf.Write(video)
	} else if track.TrackType == TrackTypeAudio {
		audio := m.buildAudioElement(track)
		buf.Write(EncodeElementID(IDAudio))
		buf.Write(EncodeVINT(uint64(len(audio))))
		buf.Write(audio)
	}

	return buf.Bytes()
}

// buildVideoElement builds a Video element
func (m *Muxer) buildVideoElement(track *Track) []byte {
	var buf bytes.Buffer

	// PixelWidth
	buf.Write(EncodeElementID(IDPixelWidth))
	buf.Write(EncodeVINT(uint64(UintSize(track.PixelWidth))))
	WriteUint(&buf, track.PixelWidth)

	// PixelHeight
	buf.Write(EncodeElementID(IDPixelHeight))
	buf.Write(EncodeVINT(uint64(UintSize(track.PixelHeight))))
	WriteUint(&buf, track.PixelHeight)

	// Colour element (if any color metadata is set)
	colourData := m.buildColourElement(track)
	if len(colourData) > 0 {
		buf.Write(EncodeElementID(IDColour))
		buf.Write(EncodeVINT(uint64(len(colourData))))
		buf.Write(colourData)
	}

	return buf.Bytes()
}

// buildColourElement builds a Colour element
func (m *Muxer) buildColourElement(track *Track) []byte {
	var buf bytes.Buffer

	// Only write elements that are set (non-zero)
	if track.MatrixCoefficients > 0 {
		buf.Write(EncodeElementID(IDMatrixCoefficients))
		buf.Write(EncodeVINT(uint64(UintSize(track.MatrixCoefficients))))
		WriteUint(&buf, track.MatrixCoefficients)
	}

	if track.BitsPerChannel > 0 {
		buf.Write(EncodeElementID(IDBitsPerChannel))
		buf.Write(EncodeVINT(uint64(UintSize(track.BitsPerChannel))))
		WriteUint(&buf, track.BitsPerChannel)
	}

	if track.ChromaSubsamplingHorz > 0 {
		buf.Write(EncodeElementID(IDChromaSubsamplingHorz))
		buf.Write(EncodeVINT(uint64(UintSize(track.ChromaSubsamplingHorz))))
		WriteUint(&buf, track.ChromaSubsamplingHorz)
	}

	if track.ChromaSubsamplingVert > 0 {
		buf.Write(EncodeElementID(IDChromaSubsamplingVert))
		buf.Write(EncodeVINT(uint64(UintSize(track.ChromaSubsamplingVert))))
		WriteUint(&buf, track.ChromaSubsamplingVert)
	}

	if track.CbSubsamplingHorz > 0 {
		buf.Write(EncodeElementID(IDCbSubsamplingHorz))
		buf.Write(EncodeVINT(uint64(UintSize(track.CbSubsamplingHorz))))
		WriteUint(&buf, track.CbSubsamplingHorz)
	}

	if track.CbSubsamplingVert > 0 {
		buf.Write(EncodeElementID(IDCbSubsamplingVert))
		buf.Write(EncodeVINT(uint64(UintSize(track.CbSubsamplingVert))))
		WriteUint(&buf, track.CbSubsamplingVert)
	}

	if track.ChromaSitingHorz > 0 {
		buf.Write(EncodeElementID(IDChromaSitingHorz))
		buf.Write(EncodeVINT(uint64(UintSize(track.ChromaSitingHorz))))
		WriteUint(&buf, track.ChromaSitingHorz)
	}

	if track.ChromaSitingVert > 0 {
		buf.Write(EncodeElementID(IDChromaSitingVert))
		buf.Write(EncodeVINT(uint64(UintSize(track.ChromaSitingVert))))
		WriteUint(&buf, track.ChromaSitingVert)
	}

	if track.ColourRange > 0 {
		buf.Write(EncodeElementID(IDRange))
		buf.Write(EncodeVINT(uint64(UintSize(track.ColourRange))))
		WriteUint(&buf, track.ColourRange)
	}

	if track.TransferCharacteristics > 0 {
		buf.Write(EncodeElementID(IDTransferCharacteristics))
		buf.Write(EncodeVINT(uint64(UintSize(track.TransferCharacteristics))))
		WriteUint(&buf, track.TransferCharacteristics)
	}

	if track.Primaries > 0 {
		buf.Write(EncodeElementID(IDPrimaries))
		buf.Write(EncodeVINT(uint64(UintSize(track.Primaries))))
		WriteUint(&buf, track.Primaries)
	}

	return buf.Bytes()
}

// buildAudioElement builds an Audio element
func (m *Muxer) buildAudioElement(track *Track) []byte {
	var buf bytes.Buffer

	// SamplingFrequency (float64)
	buf.Write(EncodeElementID(IDSamplingFrequency))
	buf.Write(EncodeVINT(8))
	freqBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(freqBytes, math.Float64bits(track.SamplingFrequency))
	buf.Write(freqBytes)

	// Channels
	buf.Write(EncodeElementID(IDChannels))
	buf.Write(EncodeVINT(uint64(UintSize(track.Channels))))
	WriteUint(&buf, track.Channels)

	// BitDepth (if set)
	if track.BitDepth > 0 {
		buf.Write(EncodeElementID(IDBitDepth))
		buf.Write(EncodeVINT(uint64(UintSize(track.BitDepth))))
		WriteUint(&buf, track.BitDepth)
	}

	return buf.Bytes()
}

// WritePacket writes a packet to the muxer
func (m *Muxer) WritePacket(trackNumber uint64, data []byte, timestampNs int64, keyframe bool) error {
	if !m.headerWritten {
		if err := m.WriteHeader(); err != nil {
			return err
		}
	}

	// Convert nanoseconds to timestamp units
	timestamp := timestampNs / int64(m.timestampScale)

	if m.firstTimestamp < 0 {
		m.firstTimestamp = timestamp
	}
	m.lastTimestamp = timestamp

	// Check if we need a new cluster
	needNewCluster := m.currentCluster == nil ||
		(keyframe && m.findTrack(trackNumber).TrackType == TrackTypeVideo) ||
		timestamp-m.clusterTimestamp >= m.maxClusterDuration ||
		m.currentCluster.data.Len() >= m.maxClusterSize

	if needNewCluster {
		if m.currentCluster != nil {
			if err := m.flushCluster(); err != nil {
				return err
			}
		}
		m.startNewCluster(timestamp)

		// Add cue point for video keyframes
		if keyframe && m.findTrack(trackNumber).TrackType == TrackTypeVideo {
			clusterPos, _ := m.writer.Seek(0, io.SeekCurrent)
			m.cuePoints = append(m.cuePoints, cuePoint{
				time:            uint64(timestamp),
				track:           trackNumber,
				clusterPosition: uint64(clusterPos - m.segmentOffset),
			})
		}
	}

	// Calculate relative timestamp
	relTimestamp := int16(timestamp - m.clusterTimestamp)

	// Build SimpleBlock
	simpleBlock := m.buildSimpleBlock(trackNumber, relTimestamp, keyframe, data)

	// Write to cluster buffer
	m.currentCluster.data.Write(EncodeElementID(IDSimpleBlock))
	m.currentCluster.data.Write(EncodeVINT(uint64(len(simpleBlock))))
	m.currentCluster.data.Write(simpleBlock)

	return nil
}

// findTrack finds a track by number
func (m *Muxer) findTrack(trackNumber uint64) *Track {
	for _, t := range m.tracks {
		if t.TrackNumber == trackNumber {
			return t
		}
	}
	return nil
}

// startNewCluster starts a new cluster
func (m *Muxer) startNewCluster(timestamp int64) {
	m.currentCluster = &cluster{
		timestamp: timestamp,
	}
	m.clusterTimestamp = timestamp

	// Write Timestamp element to cluster buffer
	tsData := make([]byte, 8)
	binary.BigEndian.PutUint64(tsData, uint64(timestamp))
	// Remove leading zeros
	for len(tsData) > 1 && tsData[0] == 0 {
		tsData = tsData[1:]
	}
	m.currentCluster.data.Write(EncodeElementID(IDTimestamp))
	m.currentCluster.data.Write(EncodeVINT(uint64(len(tsData))))
	m.currentCluster.data.Write(tsData)
}

// flushCluster writes the current cluster to disk
func (m *Muxer) flushCluster() error {
	if m.currentCluster == nil || m.currentCluster.data.Len() == 0 {
		return nil
	}

	// Write Cluster element
	WriteElement(m.writer, IDCluster, uint64(m.currentCluster.data.Len()))
	_, err := m.writer.Write(m.currentCluster.data.Bytes())
	if err != nil {
		return err
	}

	m.currentCluster = nil
	return nil
}

// buildSimpleBlock builds a SimpleBlock
func (m *Muxer) buildSimpleBlock(trackNumber uint64, timestamp int16, keyframe bool, data []byte) []byte {
	var buf bytes.Buffer

	// Track number (VINT)
	buf.Write(EncodeVINT(trackNumber))

	// Timestamp (signed 16-bit big-endian)
	tsBytes := make([]byte, 2)
	binary.BigEndian.PutUint16(tsBytes, uint16(timestamp))
	buf.Write(tsBytes)

	// Flags
	var flags byte = 0
	if keyframe {
		flags |= BlockFlagKeyframe
	}
	// No lacing
	buf.WriteByte(flags)

	// Frame data
	buf.Write(data)

	return buf.Bytes()
}

// WriteTrailer writes the trailer and finalizes the file
func (m *Muxer) WriteTrailer() error {
	// Flush last cluster
	if err := m.flushCluster(); err != nil {
		return err
	}

	// Write Cues (optional but recommended for seeking)
	if len(m.cuePoints) > 0 {
		if err := m.writeCues(); err != nil {
			return err
		}
	}

	// Fix up duration
	if err := m.fixupDuration(); err != nil {
		return err
	}

	// Fix up segment size
	if err := m.fixupSegmentSize(); err != nil {
		return err
	}

	return nil
}

// fixupSegmentSize fixes up the Segment element size
func (m *Muxer) fixupSegmentSize() error {
	if m.segmentSizePos <= 0 {
		return nil
	}

	// Get current position (end of file)
	endPos, err := m.writer.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}

	// Calculate segment size (from after segment header to end)
	segmentSize := uint64(endPos - m.segmentOffset)

	// Seek to segment size position (after the Segment ID)
	_, err = m.writer.Seek(m.segmentSizePos+int64(ElementIDSize(IDSegment)), io.SeekStart)
	if err != nil {
		return err
	}

	// Write the segment size as an 8-byte VINT (same size as unknown size marker)
	// This ensures we don't shift any data
	sizeData := make([]byte, 8)
	sizeData[0] = 0x01 // 8-byte VINT marker
	for i := 7; i >= 1; i-- {
		sizeData[i] = byte(segmentSize)
		segmentSize >>= 8
	}
	if _, err := m.writer.Write(sizeData); err != nil {
		return err
	}

	// Seek back to end
	_, err = m.writer.Seek(endPos, io.SeekStart)
	return err
}

// writeCues writes the Cues element
func (m *Muxer) writeCues() error {
	var cuesBuf bytes.Buffer

	for _, cp := range m.cuePoints {
		var cuePointBuf bytes.Buffer

		// CueTime
		cuePointBuf.Write(EncodeElementID(IDCueTime))
		cuePointBuf.Write(EncodeVINT(uint64(UintSize(cp.time))))
		WriteUint(&cuePointBuf, cp.time)

		// CueTrackPositions
		var ctpBuf bytes.Buffer
		ctpBuf.Write(EncodeElementID(IDCueTrack))
		ctpBuf.Write(EncodeVINT(uint64(UintSize(cp.track))))
		WriteUint(&ctpBuf, cp.track)
		ctpBuf.Write(EncodeElementID(IDCueClusterPosition))
		ctpBuf.Write(EncodeVINT(uint64(UintSize(cp.clusterPosition))))
		WriteUint(&ctpBuf, cp.clusterPosition)

		cuePointBuf.Write(EncodeElementID(IDCueTrackPositions))
		cuePointBuf.Write(EncodeVINT(uint64(ctpBuf.Len())))
		cuePointBuf.Write(ctpBuf.Bytes())

		// CuePoint
		cuesBuf.Write(EncodeElementID(IDCuePoint))
		cuesBuf.Write(EncodeVINT(uint64(cuePointBuf.Len())))
		cuesBuf.Write(cuePointBuf.Bytes())
	}

	WriteElement(m.writer, IDCues, uint64(cuesBuf.Len()))
	_, err := m.writer.Write(cuesBuf.Bytes())
	return err
}

// fixupDuration fixes up the duration in the Info element
func (m *Muxer) fixupDuration() error {
	if m.durationPos <= 0 {
		return nil
	}

	// Calculate duration in timestamp scale units
	duration := float64(m.lastTimestamp - m.firstTimestamp)
	if duration < 0 {
		duration = 0
	}

	// Seek to duration data position (durationPos already points to where the 8 bytes start)
	currentPos, _ := m.writer.Seek(0, io.SeekCurrent)

	_, err := m.writer.Seek(m.durationPos, io.SeekStart)
	if err != nil {
		return err
	}

	// Write duration as float64
	durBytes := make([]byte, 8)
	binary.BigEndian.PutUint64(durBytes, math.Float64bits(duration))
	if _, err := m.writer.Write(durBytes); err != nil {
		return err
	}

	// Seek back to end
	_, err = m.writer.Seek(currentPos, io.SeekStart)
	return err
}

// CreateOpusCodecPrivate creates the Opus codec private data (ID header)
func CreateOpusCodecPrivate(channels uint8, sampleRate uint32) []byte {
	buf := make([]byte, 19)
	copy(buf[0:8], []byte("OpusHead"))
	buf[8] = 1                                      // Version
	buf[9] = channels                               // Channel count
	binary.LittleEndian.PutUint16(buf[10:12], 3840) // Pre-skip (typical value)
	binary.LittleEndian.PutUint32(buf[12:16], sampleRate)
	binary.LittleEndian.PutUint16(buf[16:18], 0) // Output gain
	buf[18] = 0                                  // Channel mapping family
	return buf
}

// GetCodecPrivateFromOpusContext extracts codec private data from a go-codec OpusContext
func GetCodecPrivateFromOpusContext(channelCount int, sampleRate int) []byte {
	return CreateOpusCodecPrivate(uint8(channelCount), uint32(sampleRate))
}
