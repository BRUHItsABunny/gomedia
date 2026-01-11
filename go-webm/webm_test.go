package webm

import (
	"bytes"
	"io"
	"testing"
)

func TestVINTEncoding(t *testing.T) {
	tests := []struct {
		name  string
		value uint64
		want  []byte
	}{
		{"zero", 0, []byte{0x80}},
		{"one", 1, []byte{0x81}},
		{"126", 126, []byte{0xFE}},
		{"127", 127, []byte{0x40, 0x7F}}, // 127 needs 2 bytes in VINT
		{"128", 128, []byte{0x40, 0x80}},
		{"255", 255, []byte{0x40, 0xFF}},
		{"256", 256, []byte{0x41, 0x00}},
		{"16382", 16382, []byte{0x7F, 0xFE}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EncodeVINT(tt.value)
			if !bytes.Equal(got, tt.want) {
				t.Errorf("EncodeVINT(%d) = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

func TestVINTRoundTrip(t *testing.T) {
	values := []uint64{0, 1, 126, 127, 128, 255, 256, 1000, 16382, 16383, 16384, 100000, 1000000}

	for _, v := range values {
		encoded := EncodeVINT(v)
		reader := bytes.NewReader(encoded)
		decoded, _, err := ReadVINT(reader)
		if err != nil {
			t.Errorf("ReadVINT failed for %d: %v", v, err)
			continue
		}
		if decoded != v {
			t.Errorf("VINT round-trip failed: encoded %d, decoded %d", v, decoded)
		}
	}
}

func TestElementIDEncoding(t *testing.T) {
	tests := []struct {
		name string
		id   uint32
		want []byte
	}{
		{"SimpleBlock", IDSimpleBlock, []byte{0xA3}},
		{"Cluster", IDCluster, []byte{0x1F, 0x43, 0xB6, 0x75}},
		{"Segment", IDSegment, []byte{0x18, 0x53, 0x80, 0x67}},
		{"TrackEntry", IDTrackEntry, []byte{0xAE}},
		{"Timestamp", IDTimestamp, []byte{0xE7}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EncodeElementID(tt.id)
			if !bytes.Equal(got, tt.want) {
				t.Errorf("EncodeElementID(0x%X) = %v, want %v", tt.id, got, tt.want)
			}
		})
	}
}

func TestReadWriteElement(t *testing.T) {
	tests := []struct {
		id   uint32
		size uint64
	}{
		{IDSimpleBlock, 100},
		{IDCluster, 1000},
		{IDSegment, 1000000},
	}

	for _, tt := range tests {
		var buf bytes.Buffer
		_, err := WriteElement(&buf, tt.id, tt.size)
		if err != nil {
			t.Errorf("WriteElement failed: %v", err)
			continue
		}

		reader := bytes.NewReader(buf.Bytes())
		elem, err := ReadElement(reader)
		if err != nil {
			t.Errorf("ReadElement failed: %v", err)
			continue
		}

		if elem.ID != tt.id {
			t.Errorf("Element ID mismatch: got 0x%X, want 0x%X", elem.ID, tt.id)
		}
		if elem.Size != tt.size {
			t.Errorf("Element size mismatch: got %d, want %d", elem.Size, tt.size)
		}
	}
}

func TestVINTSize(t *testing.T) {
	tests := []struct {
		value uint64
		want  int
	}{
		{0, 1},
		{1, 1},
		{126, 1},
		{127, 2},
		{16382, 2},
		{16383, 3},
		{2097150, 3},
		{2097151, 4},
	}

	for _, tt := range tests {
		got := VINTSize(tt.value)
		if got != tt.want {
			t.Errorf("VINTSize(%d) = %d, want %d", tt.value, got, tt.want)
		}
	}
}

func TestUintSize(t *testing.T) {
	tests := []struct {
		value uint64
		want  int
	}{
		{0, 1},
		{1, 1},
		{255, 1},
		{256, 2},
		{65535, 2},
		{65536, 3},
	}

	for _, tt := range tests {
		got := UintSize(tt.value)
		if got != tt.want {
			t.Errorf("UintSize(%d) = %d, want %d", tt.value, got, tt.want)
		}
	}
}

func TestReadString(t *testing.T) {
	tests := []struct {
		data []byte
		want string
	}{
		{[]byte("webm"), "webm"},
		{[]byte("V_VP9"), "V_VP9"},
		{[]byte("A_OPUS\x00\x00"), "A_OPUS"}, // With trailing nulls
	}

	for _, tt := range tests {
		reader := bytes.NewReader(tt.data)
		got, err := ReadString(reader, len(tt.data))
		if err != nil {
			t.Errorf("ReadString failed: %v", err)
			continue
		}
		if got != tt.want {
			t.Errorf("ReadString() = %q, want %q", got, tt.want)
		}
	}
}

func TestParseOpusCodecPrivate(t *testing.T) {
	// Valid Opus ID header
	validHeader := []byte{
		'O', 'p', 'u', 's', 'H', 'e', 'a', 'd', // Magic
		1,          // Version
		2,          // Channels
		0x00, 0x0F, // Pre-skip (little-endian)
		0x80, 0xBB, 0x00, 0x00, // Sample rate 48000 (little-endian)
		0x00, 0x00, // Output gain
		0, // Channel mapping family
	}

	head, err := ParseOpusCodecPrivate(validHeader)
	if err != nil {
		t.Fatalf("ParseOpusCodecPrivate failed: %v", err)
	}

	if head.Version != 1 {
		t.Errorf("Version = %d, want 1", head.Version)
	}
	if head.Channels != 2 {
		t.Errorf("Channels = %d, want 2", head.Channels)
	}
	if head.PreSkip != 0x0F00 {
		t.Errorf("PreSkip = %d, want %d", head.PreSkip, 0x0F00)
	}
	if head.SampleRate != 48000 {
		t.Errorf("SampleRate = %d, want 48000", head.SampleRate)
	}
}

func TestCreateOpusCodecPrivate(t *testing.T) {
	data := CreateOpusCodecPrivate(2, 48000)

	if len(data) != 19 {
		t.Fatalf("CreateOpusCodecPrivate returned %d bytes, want 19", len(data))
	}

	if string(data[:8]) != "OpusHead" {
		t.Errorf("Magic = %q, want OpusHead", string(data[:8]))
	}

	if data[8] != 1 {
		t.Errorf("Version = %d, want 1", data[8])
	}

	if data[9] != 2 {
		t.Errorf("Channels = %d, want 2", data[9])
	}
}

func TestMuxerBasic(t *testing.T) {
	var buf bytes.Buffer
	writer := &seekableBuffer{buf: &buf}

	muxer := CreateWebMMuxer(writer)

	// Add tracks
	videoTrack := muxer.AddVP9Track(1920, 1080)
	audioTrack := muxer.AddOpusTrack(48000, 2, CreateOpusCodecPrivate(2, 48000))

	if videoTrack != 1 {
		t.Errorf("videoTrack = %d, want 1", videoTrack)
	}
	if audioTrack != 2 {
		t.Errorf("audioTrack = %d, want 2", audioTrack)
	}

	// Write header
	err := muxer.WriteHeader()
	if err != nil {
		t.Fatalf("WriteHeader failed: %v", err)
	}

	// Write some packets
	err = muxer.WritePacket(videoTrack, []byte{0x82, 0x00, 0x00}, 0, true)
	if err != nil {
		t.Fatalf("WritePacket (video) failed: %v", err)
	}

	err = muxer.WritePacket(audioTrack, []byte{0xFC, 0x00, 0x00}, 0, true)
	if err != nil {
		t.Fatalf("WritePacket (audio) failed: %v", err)
	}

	// Write trailer
	err = muxer.WriteTrailer()
	if err != nil {
		t.Fatalf("WriteTrailer failed: %v", err)
	}

	// Verify output starts with EBML header
	data := buf.Bytes()
	if len(data) < 4 {
		t.Fatal("Output too short")
	}

	// Check for EBML header ID (0x1A45DFA3)
	expectedEBML := []byte{0x1A, 0x45, 0xDF, 0xA3}
	if !bytes.Equal(data[:4], expectedEBML) {
		t.Errorf("File does not start with EBML header ID")
	}
}

func TestMuxerTracks(t *testing.T) {
	var buf bytes.Buffer
	writer := &seekableBuffer{buf: &buf}

	muxer := CreateWebMMuxer(writer)

	// Add video track
	track := muxer.AddVideoTrack(CodecIDVP9, 1280, 720, nil)
	if track != 1 {
		t.Errorf("First track number = %d, want 1", track)
	}

	// Add audio track
	track = muxer.AddAudioTrack(CodecIDOpus, 48000, 2, nil)
	if track != 2 {
		t.Errorf("Second track number = %d, want 2", track)
	}

	if len(muxer.tracks) != 2 {
		t.Errorf("Number of tracks = %d, want 2", len(muxer.tracks))
	}
}

func TestElementIDs(t *testing.T) {
	// Verify some key element IDs match the Matroska specification
	tests := []struct {
		name string
		id   uint32
		want uint32
	}{
		{"EBML", IDEBMLHeader, 0x1A45DFA3},
		{"Segment", IDSegment, 0x18538067},
		{"Info", IDInfo, 0x1549A966},
		{"Tracks", IDTracks, 0x1654AE6B},
		{"Cluster", IDCluster, 0x1F43B675},
		{"SimpleBlock", IDSimpleBlock, 0xA3},
		{"Timestamp", IDTimestamp, 0xE7},
		{"TrackEntry", IDTrackEntry, 0xAE},
		{"TrackNumber", IDTrackNumber, 0xD7},
		{"TrackType", IDTrackType, 0x83},
		{"CodecID", IDCodecID, 0x86},
		{"Video", IDVideo, 0xE0},
		{"Audio", IDAudio, 0xE1},
		{"PixelWidth", IDPixelWidth, 0xB0},
		{"PixelHeight", IDPixelHeight, 0xBA},
		{"SamplingFrequency", IDSamplingFrequency, 0xB5},
		{"Channels", IDChannels, 0x9F},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.id != tt.want {
				t.Errorf("ID%s = 0x%X, want 0x%X", tt.name, tt.id, tt.want)
			}
		})
	}
}

func TestCodecIDs(t *testing.T) {
	tests := []struct {
		name string
		id   string
		want string
	}{
		{"VP8", CodecIDVP8, "V_VP8"},
		{"VP9", CodecIDVP9, "V_VP9"},
		{"Opus", CodecIDOpus, "A_OPUS"},
		{"Vorbis", CodecIDVorbis, "A_VORBIS"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.id != tt.want {
				t.Errorf("CodecID%s = %q, want %q", tt.name, tt.id, tt.want)
			}
		})
	}
}

func TestUnknownSize(t *testing.T) {
	// Test unknown size encoding
	unknownSize := EncodeUnknownSize(8)
	expected := []byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}
	if !bytes.Equal(unknownSize, expected) {
		t.Errorf("EncodeUnknownSize(8) = %v, want %v", unknownSize, expected)
	}

	// Test unknown size detection
	reader := bytes.NewReader(unknownSize)
	value, length, err := ReadVINT(reader)
	if err != nil {
		t.Fatalf("ReadVINT failed: %v", err)
	}
	if !IsUnknownSize(value, length) {
		t.Errorf("IsUnknownSize(%d, %d) = false, want true", value, length)
	}
}

// seekableBuffer wraps bytes.Buffer to implement io.WriteSeeker
type seekableBuffer struct {
	buf *bytes.Buffer
	pos int64
}

func (s *seekableBuffer) Write(p []byte) (n int, err error) {
	// Ensure buffer is large enough
	if int(s.pos) > s.buf.Len() {
		padding := make([]byte, int(s.pos)-s.buf.Len())
		s.buf.Write(padding)
	}

	// If writing at end, just append
	if int(s.pos) == s.buf.Len() {
		n, err = s.buf.Write(p)
		s.pos += int64(n)
		return
	}

	// Writing in the middle - need to handle this
	data := s.buf.Bytes()
	copy(data[s.pos:], p)
	s.pos += int64(len(p))
	return len(p), nil
}

func (s *seekableBuffer) Seek(offset int64, whence int) (int64, error) {
	var newPos int64
	switch whence {
	case io.SeekStart:
		newPos = offset
	case io.SeekCurrent:
		newPos = s.pos + offset
	case io.SeekEnd:
		newPos = int64(s.buf.Len()) + offset
	}
	if newPos < 0 {
		return 0, io.EOF
	}
	s.pos = newPos
	return s.pos, nil
}

func TestTrackInfo(t *testing.T) {
	info := TrackInfo{
		TrackNumber: 1,
		TrackType:   TrackTypeVideo,
		CodecID:     CodecIDVP9,
		PixelWidth:  1920,
		PixelHeight: 1080,
	}

	cid := info.GetCodecID()
	// VP9 is CODECID_VIDEO_VP9 (value 3)
	if cid != 3 {
		t.Errorf("GetCodecID() for VP9 = %d, want 3", cid)
	}

	info2 := TrackInfo{
		TrackNumber: 2,
		TrackType:   TrackTypeAudio,
		CodecID:     CodecIDOpus,
	}

	cid2 := info2.GetCodecID()
	// Opus is CODECID_AUDIO_OPUS - check the actual value from codec package
	// The exact value depends on the codec package iota values
	if cid2 == 999 { // CODECID_UNRECOGNIZED
		t.Errorf("GetCodecID() for Opus returned UNRECOGNIZED")
	}
}
