package webm

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	"github.com/BRUHItsABunny/gomedia/go-codec"
	"github.com/BRUHItsABunny/gomedia/internal/bufseek"
)

// TrackInfo contains information about a track
type TrackInfo struct {
	TrackNumber     uint64
	TrackUID        uint64
	TrackType       uint8
	CodecID         string
	CodecPrivate    []byte
	Name            string
	Language        string
	DefaultDuration uint64
	// Video specific
	PixelWidth    uint64
	PixelHeight   uint64
	DisplayWidth  uint64
	DisplayHeight uint64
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
	// Audio specific
	SamplingFrequency       float64
	OutputSamplingFrequency float64
	Channels                uint64
	BitDepth                uint64
	// Codec delay and seek pre-roll (for Opus)
	CodecDelay  uint64
	SeekPreRoll uint64
}

// Packet represents a demuxed packet
type Packet struct {
	TrackNumber uint64
	Data        []byte
	Timestamp   int64 // Absolute timestamp in nanoseconds
	Duration    int64 // Duration in nanoseconds (0 if unknown)
	IsKeyframe  bool
	IsInvisible bool
}

// WebMInfo contains general information about the WebM file
type WebMInfo struct {
	TimestampScale uint64  // In nanoseconds, default is 1000000 (1ms)
	Duration       float64 // In TimestampScale units
	MuxingApp      string
	WritingApp     string
	Title          string
	DateUTC        int64
}

// Demuxer is a WebM/Matroska demuxer
type Demuxer struct {
	reader io.ReadSeeker

	// Parsed metadata
	Info   WebMInfo
	Tracks []TrackInfo

	// Internal state
	segmentOffset int64
	segmentSize   uint64
	clusterOffset int64

	// ReuseBuffer makes ReadPacket use the same memory for every packet, which is faster. The
	// data of a packet is then only valid until the next call.
	ReuseBuffer bool
	frame       []byte

	// Callbacks
	OnPacket func(packet *Packet)
}

// CreateWebMDemuxer creates a new WebM demuxer
func CreateWebMDemuxer(r io.ReadSeeker) *Demuxer {
	return &Demuxer{
		reader: bufseek.NewReader(r),
		Info: WebMInfo{
			TimestampScale: DefaultTimestampScale,
		},
	}
}

// ReadHeader reads the WebM header and returns track information
func (d *Demuxer) ReadHeader() ([]TrackInfo, error) {
	// Read EBML header
	if err := d.readEBMLHeader(); err != nil {
		return nil, err
	}

	// Read Segment
	elem, err := ReadElement(d.reader)
	if err != nil {
		return nil, err
	}
	if elem.ID != IDSegment {
		return nil, errors.New("expected Segment element")
	}

	d.segmentOffset, _ = d.reader.Seek(0, io.SeekCurrent)
	d.segmentSize = elem.Size

	// Parse segment children until we find Tracks
	if err := d.parseSegmentHeader(); err != nil {
		return nil, err
	}

	return d.Tracks, nil
}

// readEBMLHeader reads and validates the EBML header
func (d *Demuxer) readEBMLHeader() error {
	elem, err := ReadElement(d.reader)
	if err != nil {
		return err
	}
	if elem.ID != IDEBMLHeader {
		return errors.New("not a valid EBML file")
	}

	endPos, _ := d.reader.Seek(0, io.SeekCurrent)
	endPos += int64(elem.Size)

	docType := ""

	for {
		pos, _ := d.reader.Seek(0, io.SeekCurrent)
		if pos >= endPos {
			break
		}

		child, err := ReadElement(d.reader)
		if err != nil {
			return err
		}

		switch child.ID {
		case IDDocType:
			docType, err = ReadString(d.reader, int(child.Size))
			if err != nil {
				return err
			}
		default:
			// Skip unknown elements
			if _, err := d.reader.Seek(int64(child.Size), io.SeekCurrent); err != nil {
				return err
			}
		}
	}

	if docType != WebMDocType && docType != MatroskaDocType {
		return errors.New("unsupported document type: " + docType)
	}

	return nil
}

// parseSegmentHeader parses segment header elements (Info, Tracks, etc.)
func (d *Demuxer) parseSegmentHeader() error {
	for {
		pos, _ := d.reader.Seek(0, io.SeekCurrent)
		if d.segmentSize != UnknownSize && pos >= d.segmentOffset+int64(d.segmentSize) {
			break
		}

		elem, err := ReadElement(d.reader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}

		switch elem.ID {
		case IDInfo:
			if err := d.parseInfo(elem.Size); err != nil {
				return err
			}
		case IDTracks:
			if err := d.parseTracks(elem.Size); err != nil {
				return err
			}
			// After parsing tracks, we're ready to read packets
			return nil
		case IDCluster:
			// Save cluster position and return - we'll read it in ReadPacket
			d.clusterOffset, _ = d.reader.Seek(0, io.SeekCurrent)
			d.clusterOffset -= int64(ElementIDSize(elem.ID)) + int64(VINTSize(elem.Size))
			return nil
		case IDSeekHead, IDCues, IDTags, IDChapters:
			// Skip these for now
			if _, err := d.reader.Seek(int64(elem.Size), io.SeekCurrent); err != nil {
				return err
			}
		default:
			// Skip unknown elements
			if _, err := d.reader.Seek(int64(elem.Size), io.SeekCurrent); err != nil {
				return err
			}
		}
	}
	return nil
}

// parseInfo parses the Info element
func (d *Demuxer) parseInfo(size uint64) error {
	endPos, _ := d.reader.Seek(0, io.SeekCurrent)
	endPos += int64(size)

	for {
		pos, _ := d.reader.Seek(0, io.SeekCurrent)
		if pos >= endPos {
			break
		}

		elem, err := ReadElement(d.reader)
		if err != nil {
			return err
		}

		switch elem.ID {
		case IDTimestampScale:
			d.Info.TimestampScale, err = ReadUint(d.reader, int(elem.Size))
		case IDDuration:
			d.Info.Duration, err = ReadFloat(d.reader, int(elem.Size))
		case IDMuxingApp:
			d.Info.MuxingApp, err = ReadString(d.reader, int(elem.Size))
		case IDWritingApp:
			d.Info.WritingApp, err = ReadString(d.reader, int(elem.Size))
		case IDTitle:
			d.Info.Title, err = ReadString(d.reader, int(elem.Size))
		case IDDateUTC:
			var dateUTC uint64
			dateUTC, err = ReadUint(d.reader, int(elem.Size))
			d.Info.DateUTC = int64(dateUTC)
		default:
			_, err = d.reader.Seek(int64(elem.Size), io.SeekCurrent)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// parseTracks parses the Tracks element
func (d *Demuxer) parseTracks(size uint64) error {
	endPos, _ := d.reader.Seek(0, io.SeekCurrent)
	endPos += int64(size)

	for {
		pos, _ := d.reader.Seek(0, io.SeekCurrent)
		if pos >= endPos {
			break
		}

		elem, err := ReadElement(d.reader)
		if err != nil {
			return err
		}

		if elem.ID == IDTrackEntry {
			track, err := d.parseTrackEntry(elem.Size)
			if err != nil {
				return err
			}
			d.Tracks = append(d.Tracks, track)
		} else {
			if _, err := d.reader.Seek(int64(elem.Size), io.SeekCurrent); err != nil {
				return err
			}
		}
	}
	return nil
}

// parseTrackEntry parses a TrackEntry element
func (d *Demuxer) parseTrackEntry(size uint64) (TrackInfo, error) {
	track := TrackInfo{
		Language:          "und",
		SamplingFrequency: 8000,
		Channels:          1,
	}

	endPos, _ := d.reader.Seek(0, io.SeekCurrent)
	endPos += int64(size)

	for {
		pos, _ := d.reader.Seek(0, io.SeekCurrent)
		if pos >= endPos {
			break
		}

		elem, err := ReadElement(d.reader)
		if err != nil {
			return track, err
		}

		switch elem.ID {
		case IDTrackNumber:
			track.TrackNumber, err = ReadUint(d.reader, int(elem.Size))
		case IDTrackUID:
			track.TrackUID, err = ReadUint(d.reader, int(elem.Size))
		case IDTrackType:
			var tt uint64
			tt, err = ReadUint(d.reader, int(elem.Size))
			track.TrackType = uint8(tt)
		case IDCodecID:
			track.CodecID, err = ReadString(d.reader, int(elem.Size))
		case IDCodecPrivate:
			track.CodecPrivate, err = ReadBinary(d.reader, int(elem.Size))
		case IDName:
			track.Name, err = ReadString(d.reader, int(elem.Size))
		case IDLanguage:
			track.Language, err = ReadString(d.reader, int(elem.Size))
		case IDDefaultDuration:
			track.DefaultDuration, err = ReadUint(d.reader, int(elem.Size))
		case IDCodecDelay:
			track.CodecDelay, err = ReadUint(d.reader, int(elem.Size))
		case IDSeekPreRoll:
			track.SeekPreRoll, err = ReadUint(d.reader, int(elem.Size))
		case IDVideo:
			err = d.parseVideo(&track, elem.Size)
		case IDAudio:
			err = d.parseAudio(&track, elem.Size)
		default:
			_, err = d.reader.Seek(int64(elem.Size), io.SeekCurrent)
		}
		if err != nil {
			return track, err
		}
	}
	return track, nil
}

// parseVideo parses the Video element
func (d *Demuxer) parseVideo(track *TrackInfo, size uint64) error {
	endPos, _ := d.reader.Seek(0, io.SeekCurrent)
	endPos += int64(size)

	for {
		pos, _ := d.reader.Seek(0, io.SeekCurrent)
		if pos >= endPos {
			break
		}

		elem, err := ReadElement(d.reader)
		if err != nil {
			return err
		}

		switch elem.ID {
		case IDPixelWidth:
			track.PixelWidth, err = ReadUint(d.reader, int(elem.Size))
		case IDPixelHeight:
			track.PixelHeight, err = ReadUint(d.reader, int(elem.Size))
		case IDDisplayWidth:
			track.DisplayWidth, err = ReadUint(d.reader, int(elem.Size))
		case IDDisplayHeight:
			track.DisplayHeight, err = ReadUint(d.reader, int(elem.Size))
		case IDColour:
			err = d.parseColour(track, elem.Size)
		default:
			_, err = d.reader.Seek(int64(elem.Size), io.SeekCurrent)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// parseColour parses the Colour element
func (d *Demuxer) parseColour(track *TrackInfo, size uint64) error {
	endPos, _ := d.reader.Seek(0, io.SeekCurrent)
	endPos += int64(size)

	for {
		pos, _ := d.reader.Seek(0, io.SeekCurrent)
		if pos >= endPos {
			break
		}

		elem, err := ReadElement(d.reader)
		if err != nil {
			return err
		}

		switch elem.ID {
		case IDMatrixCoefficients:
			track.MatrixCoefficients, err = ReadUint(d.reader, int(elem.Size))
		case IDBitsPerChannel:
			track.BitsPerChannel, err = ReadUint(d.reader, int(elem.Size))
		case IDChromaSubsamplingHorz:
			track.ChromaSubsamplingHorz, err = ReadUint(d.reader, int(elem.Size))
		case IDChromaSubsamplingVert:
			track.ChromaSubsamplingVert, err = ReadUint(d.reader, int(elem.Size))
		case IDCbSubsamplingHorz:
			track.CbSubsamplingHorz, err = ReadUint(d.reader, int(elem.Size))
		case IDCbSubsamplingVert:
			track.CbSubsamplingVert, err = ReadUint(d.reader, int(elem.Size))
		case IDChromaSitingHorz:
			track.ChromaSitingHorz, err = ReadUint(d.reader, int(elem.Size))
		case IDChromaSitingVert:
			track.ChromaSitingVert, err = ReadUint(d.reader, int(elem.Size))
		case IDRange:
			track.ColourRange, err = ReadUint(d.reader, int(elem.Size))
		case IDTransferCharacteristics:
			track.TransferCharacteristics, err = ReadUint(d.reader, int(elem.Size))
		case IDPrimaries:
			track.Primaries, err = ReadUint(d.reader, int(elem.Size))
		default:
			_, err = d.reader.Seek(int64(elem.Size), io.SeekCurrent)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// parseAudio parses the Audio element
func (d *Demuxer) parseAudio(track *TrackInfo, size uint64) error {
	endPos, _ := d.reader.Seek(0, io.SeekCurrent)
	endPos += int64(size)

	for {
		pos, _ := d.reader.Seek(0, io.SeekCurrent)
		if pos >= endPos {
			break
		}

		elem, err := ReadElement(d.reader)
		if err != nil {
			return err
		}

		switch elem.ID {
		case IDSamplingFrequency:
			track.SamplingFrequency, err = ReadFloat(d.reader, int(elem.Size))
		case IDOutputSamplingFrequency:
			track.OutputSamplingFrequency, err = ReadFloat(d.reader, int(elem.Size))
		case IDChannels:
			track.Channels, err = ReadUint(d.reader, int(elem.Size))
		case IDBitDepth:
			track.BitDepth, err = ReadUint(d.reader, int(elem.Size))
		default:
			_, err = d.reader.Seek(int64(elem.Size), io.SeekCurrent)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ReadPacket reads the next packet from the stream
func (d *Demuxer) ReadPacket() (*Packet, error) {
	for {
		elem, err := ReadElement(d.reader)
		if err != nil {
			return nil, err
		}

		switch elem.ID {
		case IDCluster:
			// Parse cluster, continue reading blocks
			continue
		case IDTimestamp:
			// Read cluster timestamp
			timestamp, err := ReadUint(d.reader, int(elem.Size))
			if err != nil {
				return nil, err
			}
			d.clusterOffset = int64(timestamp)
			continue
		case IDSimpleBlock:
			return d.parseSimpleBlock(elem.Size)
		case IDBlockGroup:
			packet, err := d.parseBlockGroup(elem.Size)
			if packet == nil && err == nil {
				continue // there is no block in it
			}
			return packet, err
		default:
			// Skip unknown elements
			if _, err := d.reader.Seek(int64(elem.Size), io.SeekCurrent); err != nil {
				return nil, err
			}
		}
	}
}

// parseSimpleBlock parses a SimpleBlock element
func (d *Demuxer) parseSimpleBlock(size uint64) (*Packet, error) {
	if size < 4 {
		return nil, errors.New("SimpleBlock too small")
	}

	// Read track number (VINT without length marker)
	trackNum, trackNumLen, err := ReadVINT(d.reader)
	if err != nil {
		return nil, err
	}

	// Read timestamp (signed 16-bit)
	tsBytes := make([]byte, 2)
	if _, err := io.ReadFull(d.reader, tsBytes); err != nil {
		return nil, err
	}
	relativeTimestamp := int16(binary.BigEndian.Uint16(tsBytes))

	// Read flags
	flagsByte := make([]byte, 1)
	if _, err := io.ReadFull(d.reader, flagsByte); err != nil {
		return nil, err
	}
	flags := flagsByte[0]

	// Calculate data size
	headerSize := trackNumLen + 2 + 1
	dataSize := int(size) - headerSize

	// Check for lacing
	lacingType := (flags >> 1) & 0x03
	if lacingType != LacingNone {
		return nil, errLacing
	}

	// Read frame data
	data, err := d.readFrame(dataSize)
	if err != nil {
		return nil, err
	}

	// Calculate absolute timestamp in nanoseconds
	clusterTimestamp := d.clusterOffset
	absoluteTimestamp := (clusterTimestamp + int64(relativeTimestamp)) * int64(d.Info.TimestampScale)

	packet := &Packet{
		TrackNumber: trackNum,
		Data:        data,
		Timestamp:   absoluteTimestamp,
		IsKeyframe:  (flags & BlockFlagKeyframe) != 0,
		IsInvisible: (flags & BlockFlagInvisible) != 0,
	}

	return packet, nil
}

// parseBlockGroup parses a BlockGroup element
func (d *Demuxer) parseBlockGroup(size uint64) (*Packet, error) {
	endPos, _ := d.reader.Seek(0, io.SeekCurrent)
	endPos += int64(size)

	var packet *Packet
	var blockDuration int64

	for {
		pos, _ := d.reader.Seek(0, io.SeekCurrent)
		if pos >= endPos {
			break
		}

		elem, err := ReadElement(d.reader)
		if err != nil {
			return nil, err
		}

		switch elem.ID {
		case IDBlock:
			packet, err = d.parseBlock(elem.Size)
			if err != nil {
				return nil, err
			}
		case IDBlockDuration:
			dur, err := ReadUint(d.reader, int(elem.Size))
			if err != nil {
				return nil, err
			}
			blockDuration = int64(dur) * int64(d.Info.TimestampScale)
		case IDReferenceBlock:
			// If there's a reference block, this is not a keyframe
			_, err := ReadInt(d.reader, int(elem.Size))
			if err != nil {
				return nil, err
			}
			if packet != nil {
				packet.IsKeyframe = false
			}
		default:
			if _, err := d.reader.Seek(int64(elem.Size), io.SeekCurrent); err != nil {
				return nil, err
			}
		}
	}

	if packet != nil {
		packet.Duration = blockDuration
	}

	return packet, nil
}

// parseBlock parses a Block element (same format as SimpleBlock but without keyframe flag)
func (d *Demuxer) parseBlock(size uint64) (*Packet, error) {
	if size < 4 {
		return nil, errors.New("block too small")
	}

	// Read track number
	trackNum, trackNumLen, err := ReadVINT(d.reader)
	if err != nil {
		return nil, err
	}

	// Read timestamp
	tsBytes := make([]byte, 2)
	if _, err := io.ReadFull(d.reader, tsBytes); err != nil {
		return nil, err
	}
	relativeTimestamp := int16(binary.BigEndian.Uint16(tsBytes))

	// Read flags
	flagsByte := make([]byte, 1)
	if _, err := io.ReadFull(d.reader, flagsByte); err != nil {
		return nil, err
	}
	flags := flagsByte[0]
	if (flags>>1)&0x03 != LacingNone {
		return nil, errLacing
	}

	// Calculate data size
	headerSize := trackNumLen + 2 + 1
	dataSize := int(size) - headerSize

	// Read frame data
	data, err := d.readFrame(dataSize)
	if err != nil {
		return nil, err
	}

	// Calculate absolute timestamp
	clusterTimestamp := d.clusterOffset
	absoluteTimestamp := (clusterTimestamp + int64(relativeTimestamp)) * int64(d.Info.TimestampScale)

	packet := &Packet{
		TrackNumber: trackNum,
		Data:        data,
		Timestamp:   absoluteTimestamp,
		IsKeyframe:  true, // Will be set to false if ReferenceBlock exists
		IsInvisible: (flags & BlockFlagInvisible) != 0,
	}

	return packet, nil
}

// GetCodecID returns the go-codec CodecID for a track
func (t *TrackInfo) GetCodecID() codec.CodecID {
	switch t.CodecID {
	case CodecIDVP8:
		return codec.CODECID_VIDEO_VP8
	case CodecIDVP9:
		return codec.CODECID_VIDEO_VP9
	case CodecIDOpus:
		return codec.CODECID_AUDIO_OPUS
	default:
		return codec.CODECID_UNRECOGNIZED
	}
}

// Seek seeks to a position in the file (approximate, seeks to nearest cluster)
func (d *Demuxer) Seek(timestampNs int64) error {
	// For now, just seek to beginning
	// TODO: Implement proper seeking using Cues
	_, err := d.reader.Seek(d.segmentOffset, io.SeekStart)
	return err
}

// OpusIDHeader represents the Opus ID header in WebM/OGG containers
type OpusIDHeader struct {
	Version    uint8
	Channels   uint8
	PreSkip    uint16
	SampleRate uint32
	OutputGain int16
	ChannelMap uint8
}

// ParseOpusCodecPrivate parses the Opus codec private data
func ParseOpusCodecPrivate(data []byte) (*OpusIDHeader, error) {
	if len(data) < 19 {
		return nil, errors.New("opus codec private too small")
	}
	if !bytes.Equal(data[:8], []byte("OpusHead")) {
		return nil, errors.New("invalid Opus codec private")
	}

	head := &OpusIDHeader{}
	head.Version = data[8]
	head.Channels = data[9]
	head.PreSkip = binary.LittleEndian.Uint16(data[10:12])
	head.SampleRate = binary.LittleEndian.Uint32(data[12:16])
	head.OutputGain = int16(binary.LittleEndian.Uint16(data[16:18]))
	head.ChannelMap = data[18]

	return head, nil
}

// readFrame reads the data of a frame.
func (d *Demuxer) readFrame(size int) ([]byte, error) {
	if d.ReuseBuffer && size >= 0 && size <= cap(d.frame) {
		data := d.frame[:size]
		_, err := io.ReadFull(d.reader, data)
		return data, err
	}
	data, err := readSized(d.reader, size)
	d.frame = data
	return data, err
}
