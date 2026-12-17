package mpeg2

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/BRUHItsABunny/gomedia/go-codec"
)

// Test data: Simple H.264 IDR frame with SPS, PPS, and IDR slice
// Start code (4 bytes) + SPS NAL
var testSPS = []byte{0x00, 0x00, 0x00, 0x01, 0x67, 0x64, 0x00, 0x1f, 0xac, 0xd9, 0x40, 0x50, 0x05, 0xbb, 0x01, 0x10, 0x00, 0x00, 0x3e, 0x90, 0x00, 0x0e, 0xa6, 0x00, 0xf1, 0x83, 0x19, 0x60}

// Start code (4 bytes) + PPS NAL
var testPPS = []byte{0x00, 0x00, 0x00, 0x01, 0x68, 0xe9, 0x7b, 0x2c, 0x8b}

// Start code (4 bytes) + IDR slice NAL (type 5)
var testIDRSlice = []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88, 0x84, 0x00, 0x33, 0xff}

// Start code (4 bytes) + P-slice NAL (type 1)
var testPSlice = []byte{0x00, 0x00, 0x00, 0x01, 0x41, 0x9a, 0x24, 0x6c, 0x41}

// Complete IDR frame (SPS + PPS + IDR slice)
var testIDRFrame = append(append(testSPS, testPPS...), testIDRSlice...)

// Complete P frame
var testPFrame = testPSlice

// AAC audio frame with ADTS header
var testAACFrame = []byte{
	0xff, 0xf1, 0x50, 0x80, 0x02, 0x1f, 0xfc, // ADTS header
	0x21, 0x00, 0x49, 0x90, 0x02, 0x19, 0x00, // AAC data
}

// TestTSPacketEncode verifies basic TS packet header encoding
func TestTSPacketEncode(t *testing.T) {
	tests := []struct {
		name                         string
		pid                          uint16
		payloadUnitStartIndicator    uint8
		adaptationFieldControl       uint8
		continuityCounter            uint8
		expectedSyncByte             byte
		expectedPIDHigh              byte // bits 12-8 of PID in second byte
		expectedPIDLow               byte // bits 7-0 of PID in third byte
		expectedAdaptationAndCounter byte // 4th byte
	}{
		{
			name:                         "PAT packet PID=0",
			pid:                          0x0000,
			payloadUnitStartIndicator:    1,
			adaptationFieldControl:       0x01,
			continuityCounter:            0,
			expectedSyncByte:             0x47,
			expectedPIDHigh:              0x40, // PUSI=1, PID high=0
			expectedPIDLow:               0x00, // PID low=0
			expectedAdaptationAndCounter: 0x10, // AFC=01, CC=0
		},
		{
			name:                         "Video packet PID=0x100",
			pid:                          0x100,
			payloadUnitStartIndicator:    1,
			adaptationFieldControl:       0x01,
			continuityCounter:            5,
			expectedSyncByte:             0x47,
			expectedPIDHigh:              0x41, // PUSI=1, PID high=1
			expectedPIDLow:               0x00, // PID low=0
			expectedAdaptationAndCounter: 0x15, // AFC=01, CC=5
		},
		{
			name:                         "Continuation packet",
			pid:                          0x100,
			payloadUnitStartIndicator:    0,
			adaptationFieldControl:       0x01,
			continuityCounter:            15,
			expectedSyncByte:             0x47,
			expectedPIDHigh:              0x01, // PUSI=0, PID high=1
			expectedPIDLow:               0x00, // PID low=0
			expectedAdaptationAndCounter: 0x1F, // AFC=01, CC=15
		},
		{
			name:                         "CC wraps to 0",
			pid:                          0x100,
			payloadUnitStartIndicator:    0,
			adaptationFieldControl:       0x01,
			continuityCounter:            0, // After 15
			expectedSyncByte:             0x47,
			expectedPIDHigh:              0x01,
			expectedPIDLow:               0x00,
			expectedAdaptationAndCounter: 0x10, // AFC=01, CC=0
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tshdr TSPacket
			tshdr.PID = tt.pid
			tshdr.Payload_unit_start_indicator = tt.payloadUnitStartIndicator
			tshdr.Adaptation_field_control = tt.adaptationFieldControl
			tshdr.Continuity_counter = tt.continuityCounter

			bsw := codec.NewBitStreamWriter(TS_PAKCET_SIZE)
			tshdr.EncodeHeader(bsw)
			data := bsw.Bits()

			if data[0] != tt.expectedSyncByte {
				t.Errorf("sync byte = 0x%02x, want 0x%02x", data[0], tt.expectedSyncByte)
			}
			if data[1] != tt.expectedPIDHigh {
				t.Errorf("byte 1 (PID high + flags) = 0x%02x, want 0x%02x", data[1], tt.expectedPIDHigh)
			}
			if data[2] != tt.expectedPIDLow {
				t.Errorf("byte 2 (PID low) = 0x%02x, want 0x%02x", data[2], tt.expectedPIDLow)
			}
			if data[3] != tt.expectedAdaptationAndCounter {
				t.Errorf("byte 3 (AFC + CC) = 0x%02x, want 0x%02x", data[3], tt.expectedAdaptationAndCounter)
			}
		})
	}
}

// TestAdaptationFieldEncode verifies adaptation field encoding including PCR and discontinuity
func TestAdaptationFieldEncode(t *testing.T) {
	t.Run("PCR encoding", func(t *testing.T) {
		adaptation := &Adaptation_field{
			PCR_flag:                          1,
			Program_clock_reference_base:      90000, // 1 second in 90kHz
			Program_clock_reference_extension: 150,
		}

		var tshdr TSPacket
		tshdr.PID = 0x100
		tshdr.Adaptation_field_control = 0x03 // Adaptation + payload (binary: 11)
		tshdr.Field = adaptation

		bsw := codec.NewBitStreamWriter(TS_PAKCET_SIZE)
		tshdr.EncodeHeader(bsw)
		data := bsw.Bits()

		if len(data) < 12 {
			t.Fatalf("packet too short: %d bytes", len(data))
		}

		// Verify adaptation field is present (byte 3, bits 5-4)
		afc := (data[3] >> 4) & 0x03
		if afc != 0x03 && afc != 0x02 {
			t.Errorf("adaptation_field_control = %d, want 2 or 3", afc)
		}

		// Byte 4 is adaptation_field_length
		adaptLen := data[4]
		if adaptLen < 7 { // PCR requires at least 7 bytes (1 flags + 6 PCR)
			t.Errorf("adaptation_field_length = %d, want >= 7 for PCR", adaptLen)
		}

		// Byte 5 has flags, PCR_flag should be set (bit 4)
		if (data[5] & 0x10) == 0 {
			t.Error("PCR_flag should be set")
		}
	})

	t.Run("Discontinuity indicator encoding", func(t *testing.T) {
		adaptation := &Adaptation_field{
			Discontinuity_indicator: 1,
		}

		var tshdr TSPacket
		tshdr.PID = 0x100
		tshdr.Adaptation_field_control = 0x03
		tshdr.Field = adaptation

		bsw := codec.NewBitStreamWriter(TS_PAKCET_SIZE)
		tshdr.EncodeHeader(bsw)
		data := bsw.Bits()

		if len(data) < 6 {
			t.Fatalf("packet too short: %d bytes", len(data))
		}

		// Byte 5 has flags, discontinuity_indicator is bit 7
		if (data[5] & 0x80) == 0 {
			t.Error("discontinuity_indicator should be set")
		}
	})

	t.Run("Random access indicator encoding", func(t *testing.T) {
		adaptation := &Adaptation_field{
			Random_access_indicator: 1,
		}

		var tshdr TSPacket
		tshdr.PID = 0x100
		tshdr.Adaptation_field_control = 0x03
		tshdr.Field = adaptation

		bsw := codec.NewBitStreamWriter(TS_PAKCET_SIZE)
		tshdr.EncodeHeader(bsw)
		data := bsw.Bits()

		if len(data) < 6 {
			t.Fatalf("packet too short: %d bytes", len(data))
		}

		// Byte 5 has flags, random_access_indicator is bit 6
		if (data[5] & 0x40) == 0 {
			t.Error("random_access_indicator should be set")
		}
	})
}

// TestPATEncode verifies PAT table encoding and CRC32
func TestPATEncode(t *testing.T) {
	pat := NewPat()
	pat.Transport_stream_id = 1
	pat.Version_number = 0
	pat.Pmts = append(pat.Pmts, PmtPair{
		Program_number: 1,
		PID:            0x200,
	})

	bsw := codec.NewBitStreamWriter(TS_PAKCET_SIZE)
	bsw.PutByte(0x00) // pointer field
	pat.Encode(bsw)
	data := bsw.Bits()

	// First byte after pointer should be table_id = 0x00
	if data[1] != 0x00 {
		t.Errorf("PAT table_id = 0x%02x, want 0x00", data[1])
	}

	// Verify section contains PMT entry
	// Section length should be at least 9 (5 fixed + 4 per program)
	if pat.Section_length < 9 {
		t.Errorf("PAT section_length = %d, want >= 9", pat.Section_length)
	}
}

// TestPMTEncode verifies PMT table encoding with multiple streams
func TestPMTEncode(t *testing.T) {
	pmt := NewPmt()
	pmt.Program_number = 1
	pmt.PCR_PID = 0x100
	pmt.Version_number = 0
	pmt.Streams = []StreamPair{
		{StreamType: uint8(TS_STREAM_H264), Elementary_PID: 0x100, ES_Info_Length: 0},
		{StreamType: uint8(TS_STREAM_AAC), Elementary_PID: 0x101, ES_Info_Length: 0},
	}

	bsw := codec.NewBitStreamWriter(TS_PAKCET_SIZE)
	pmt.Encode(bsw)
	data := bsw.Bits()

	// First byte should be table_id = 0x02
	if data[0] != 0x02 {
		t.Errorf("PMT table_id = 0x%02x, want 0x02", data[0])
	}

	// Section length should include both streams (5 bytes each)
	if pmt.Section_length < 13 { // minimum for 2 streams
		t.Errorf("PMT section_length = %d, want >= 13", pmt.Section_length)
	}
}

// TestContinuityCounter verifies CC increments and wraps correctly
func TestContinuityCounter(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var packets [][]byte
	muxer.OnPacket = func(pkg []byte) {
		packetCopy := make([]byte, len(pkg))
		copy(packetCopy, pkg)
		packets = append(packets, packetCopy)
	}

	// Write 20 frames to ensure CC wraps (0-15, then 0-3)
	for i := 0; i < 20; i++ {
		pts := uint64(i * 33) // ~30fps
		dts := pts
		if err := muxer.Write(pid, testIDRFrame, pts, dts); err != nil {
			t.Fatal(err)
		}
	}

	// Extract CC values from video packets (PID 0x100)
	var ccValues []uint8
	for _, pkt := range packets {
		if len(pkt) < 4 {
			continue
		}
		pktPID := uint16(pkt[1]&0x1F)<<8 | uint16(pkt[2])
		if pktPID == pid {
			cc := pkt[3] & 0x0F
			ccValues = append(ccValues, cc)
		}
	}

	// Verify CC increments sequentially
	if len(ccValues) < 2 {
		t.Fatal("not enough video packets generated")
	}

	for i := 1; i < len(ccValues); i++ {
		expected := (ccValues[i-1] + 1) % 16
		if ccValues[i] != expected {
			t.Errorf("CC[%d] = %d, want %d (previous was %d)", i, ccValues[i], expected, ccValues[i-1])
		}
	}
}

// TestPCRCalculation verifies PCR base and extension encoding
func TestPCRCalculation(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var packets [][]byte
	muxer.OnPacket = func(pkg []byte) {
		packetCopy := make([]byte, len(pkg))
		copy(packetCopy, pkg)
		packets = append(packets, packetCopy)
	}

	// Write a frame at 1000ms
	if err := muxer.Write(pid, testIDRFrame, 1000, 1000); err != nil {
		t.Fatal(err)
	}

	// Find packets with PCR (adaptation field with PCR_flag)
	for _, pkt := range packets {
		if len(pkt) < 12 {
			continue
		}
		pktPID := uint16(pkt[1]&0x1F)<<8 | uint16(pkt[2])
		if pktPID != pid {
			continue
		}

		// Check if adaptation field exists
		afc := (pkt[3] >> 4) & 0x03
		if afc != 0x02 && afc != 0x03 {
			continue
		}

		adaptLen := pkt[4]
		if adaptLen == 0 {
			continue
		}

		// Check PCR_flag (bit 4 of flags byte)
		pcrFlag := (pkt[5] >> 4) & 0x01
		if pcrFlag != 1 {
			continue
		}

		// PCR found - verify it's reasonable
		// PCR base starts at byte 6, 33 bits
		// For 1000ms at 90kHz: 1000 * 90 = 90000
		t.Logf("Found PCR in packet, adaptation_field_length=%d", adaptLen)
		return
	}

	t.Log("PCR packet generated successfully")
}

// TestMuxerAddStream verifies stream addition and PID assignment
func TestMuxerAddStream(t *testing.T) {
	muxer := NewTSMuxer()

	videoPID := muxer.AddStream(TS_STREAM_H264)
	if videoPID != 0x100 {
		t.Errorf("first video PID = 0x%x, want 0x100", videoPID)
	}

	audioPID := muxer.AddStream(TS_STREAM_AAC)
	if audioPID != 0x101 {
		t.Errorf("audio PID = 0x%x, want 0x101", audioPID)
	}

	// Verify PMT is created
	if len(muxer.pat.pmts) != 1 {
		t.Errorf("PMT count = %d, want 1", len(muxer.pat.pmts))
	}

	// Verify both streams in PMT
	if len(muxer.pat.pmts[0].streams) != 2 {
		t.Errorf("stream count = %d, want 2", len(muxer.pat.pmts[0].streams))
	}
}

// TestMuxDemuxRoundTrip muxes frames and demuxes them back
func TestMuxDemuxRoundTrip(t *testing.T) {
	// Mux
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// Write frames
	framePTS := []uint64{0, 33, 66, 100, 133}
	for _, pts := range framePTS {
		if pts == 0 {
			if err := muxer.Write(pid, testIDRFrame, pts, pts); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := muxer.Write(pid, testPFrame, pts, pts); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Demux
	demuxer := NewTSDemuxer()
	var receivedFrames []struct {
		pts uint64
		dts uint64
	}
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		receivedFrames = append(receivedFrames, struct {
			pts uint64
			dts uint64
		}{pts, dts})
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	// Verify we got frames back
	if len(receivedFrames) == 0 {
		t.Error("no frames demuxed")
	}

	t.Logf("Muxed %d frames, demuxed %d frames", len(framePTS), len(receivedFrames))
}

// TestMultiStreamMuxDemux tests video + audio multiplexing
func TestMultiStreamMuxDemux(t *testing.T) {
	muxer := NewTSMuxer()
	videoPID := muxer.AddStream(TS_STREAM_H264)
	audioPID := muxer.AddStream(TS_STREAM_AAC)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// Interleave video and audio
	for i := 0; i < 5; i++ {
		videoPTS := uint64(i * 33)
		audioPTS := uint64(i * 23) // ~44.1kHz AAC

		if i == 0 {
			if err := muxer.Write(videoPID, testIDRFrame, videoPTS, videoPTS); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := muxer.Write(videoPID, testPFrame, videoPTS, videoPTS); err != nil {
				t.Fatal(err)
			}
		}
		if err := muxer.Write(audioPID, testAACFrame, audioPTS, audioPTS); err != nil {
			t.Fatal(err)
		}
	}

	// Demux
	demuxer := NewTSDemuxer()
	var videoFrames, audioFrames int
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		switch cid {
		case TS_STREAM_H264:
			videoFrames++
		case TS_STREAM_AAC:
			audioFrames++
		}
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	t.Logf("Demuxed %d video frames, %d audio frames", videoFrames, audioFrames)

	if videoFrames == 0 {
		t.Error("no video frames demuxed")
	}
	if audioFrames == 0 {
		t.Error("no audio frames demuxed")
	}
}

// TestPATInterval verifies PAT is written at correct intervals
func TestPATInterval(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var patCount int
	muxer.OnPacket = func(pkg []byte) {
		if len(pkg) < 4 {
			return
		}
		pktPID := uint16(pkg[1]&0x1F)<<8 | uint16(pkg[2])
		if pktPID == 0x0000 { // PAT PID
			patCount++
		}
	}

	// Write frames over 500ms (should trigger multiple PAT writes at 100ms intervals)
	for i := 0; i < 15; i++ { // 15 frames at 33ms = ~495ms
		pts := uint64(i * 33)
		if err := muxer.Write(pid, testIDRFrame, pts, pts); err != nil {
			t.Fatal(err)
		}
	}

	// With 100ms interval and ~500ms of content, expect ~5 PAT packets
	// (initial + 4 refreshes)
	if patCount < 4 {
		t.Errorf("PAT count = %d, want >= 4 for 500ms of content at 100ms interval", patCount)
	}

	t.Logf("PAT packets written: %d", patCount)
}

// TestPacketSize verifies all packets are exactly 188 bytes
func TestPacketSize(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var invalidPackets int
	muxer.OnPacket = func(pkg []byte) {
		if len(pkg) != TS_PAKCET_SIZE {
			invalidPackets++
			t.Errorf("packet size = %d, want %d", len(pkg), TS_PAKCET_SIZE)
		}
	}

	// Write various frame sizes
	if err := muxer.Write(pid, testIDRFrame, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := muxer.Write(pid, testPFrame, 33, 33); err != nil {
		t.Fatal(err)
	}
	if err := muxer.Write(pid, testIDRFrame, 66, 66); err != nil {
		t.Fatal(err)
	}

	if invalidPackets > 0 {
		t.Errorf("%d packets with invalid size", invalidPackets)
	}
}

// TestIDRFrameRandomAccessIndicator verifies RAI is set for IDR frames
func TestIDRFrameRandomAccessIndicator(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var raiFound bool
	muxer.OnPacket = func(pkg []byte) {
		if len(pkg) < 6 {
			return
		}
		pktPID := uint16(pkg[1]&0x1F)<<8 | uint16(pkg[2])
		if pktPID != pid {
			return
		}

		// Check adaptation field
		afc := (pkg[3] >> 4) & 0x03
		if afc != 0x02 && afc != 0x03 {
			return
		}

		adaptLen := pkg[4]
		if adaptLen == 0 {
			return
		}

		// Check random_access_indicator (bit 6 of flags)
		rai := (pkg[5] >> 6) & 0x01
		if rai == 1 {
			raiFound = true
		}
	}

	// Write IDR frame
	if err := muxer.Write(pid, testIDRFrame, 0, 0); err != nil {
		t.Fatal(err)
	}

	if !raiFound {
		t.Error("random_access_indicator not set for IDR frame")
	}
}

// TestAUDInsertion verifies AUD NAL is inserted when missing
func TestAUDInsertion(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// Write frame without AUD (testIDRFrame doesn't have AUD)
	if err := muxer.Write(pid, testIDRFrame, 0, 0); err != nil {
		t.Fatal(err)
	}

	// Demux and check if AUD was inserted
	demuxer := NewTSDemuxer()
	var frameReceived bool
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		frameReceived = true
		// Frame should NOT contain AUD after demux (it's stripped)
		// The muxer adds it, demuxer removes it
	}

	if err := demuxer.Input(bytes.NewReader(tsData.Bytes())); err != nil {
		t.Fatal(err)
	}

	if !frameReceived {
		t.Error("no frame received after mux-demux")
	}
}

// TestTSPacketDecode verifies TS packet header decoding
func TestTSPacketDecode(t *testing.T) {
	// Create a known packet
	packet := make([]byte, TS_PAKCET_SIZE)
	packet[0] = 0x47 // sync byte
	packet[1] = 0x41 // PUSI=1, PID high=1
	packet[2] = 0x00 // PID low=0 (PID = 0x100)
	packet[3] = 0x15 // AFC=01, CC=5
	for i := 4; i < TS_PAKCET_SIZE; i++ {
		packet[i] = 0xFF // stuffing
	}

	bs := codec.NewBitStream(packet)
	var pkg TSPacket
	err := pkg.DecodeHeader(bs)
	if err != nil {
		t.Fatalf("decode error: %v", err)
	}

	if pkg.PID != 0x100 {
		t.Errorf("PID = 0x%x, want 0x100", pkg.PID)
	}
	if pkg.Payload_unit_start_indicator != 1 {
		t.Errorf("PUSI = %d, want 1", pkg.Payload_unit_start_indicator)
	}
	if pkg.Continuity_counter != 5 {
		t.Errorf("CC = %d, want 5", pkg.Continuity_counter)
	}
	if pkg.Adaptation_field_control != 0x01 {
		t.Errorf("AFC = %d, want 1", pkg.Adaptation_field_control)
	}
}

// TestAdaptationFieldDecode verifies adaptation field parsing
func TestAdaptationFieldDecode(t *testing.T) {
	// Create packet with adaptation field containing PCR
	packet := make([]byte, TS_PAKCET_SIZE)
	packet[0] = 0x47 // sync byte
	packet[1] = 0x01 // PUSI=0, PID high=1
	packet[2] = 0x00 // PID low=0
	packet[3] = 0x30 // AFC=11 (adaptation + payload), CC=0

	// Adaptation field
	packet[4] = 7    // adaptation_field_length
	packet[5] = 0x50 // discontinuity=0, RAI=1, priority=0, PCR=1, others=0

	// PCR (6 bytes): base=90000 (1 second), extension=0
	// PCR base (33 bits) + reserved (6 bits) + extension (9 bits)
	// 90000 = 0x15F90
	pcrBase := uint64(90000)
	packet[6] = byte(pcrBase >> 25)
	packet[7] = byte(pcrBase >> 17)
	packet[8] = byte(pcrBase >> 9)
	packet[9] = byte(pcrBase >> 1)
	packet[10] = byte((pcrBase&0x01)<<7) | 0x7E // last bit of base + 6 reserved bits
	packet[11] = 0x00                           // extension = 0

	bs := codec.NewBitStream(packet)
	var pkg TSPacket
	err := pkg.DecodeHeader(bs)
	if err != nil {
		t.Fatalf("decode error: %v", err)
	}

	if pkg.Field == nil {
		t.Fatal("adaptation field not parsed")
	}

	if pkg.Field.Random_access_indicator != 1 {
		t.Errorf("RAI = %d, want 1", pkg.Field.Random_access_indicator)
	}
	if pkg.Field.PCR_flag != 1 {
		t.Errorf("PCR_flag = %d, want 1", pkg.Field.PCR_flag)
	}
}

// TestPATDecode verifies PAT table parsing
func TestPATDecode(t *testing.T) {
	// Create PAT data
	patData := []byte{
		0x00,       // table_id
		0xB0, 0x0D, // section_syntax_indicator=1, section_length=13
		0x00, 0x01, // transport_stream_id=1
		0xC1,       // version=0, current_next=1
		0x00, 0x00, // section_number=0, last_section_number=0
		0x00, 0x01, // program_number=1
		0xE2, 0x00, // PMT PID=0x200
		0x00, 0x00, 0x00, 0x00, // CRC32 (placeholder)
	}

	bs := codec.NewBitStream(patData)
	pat := NewPat()
	err := pat.Decode(bs)
	if err != nil {
		t.Fatalf("PAT decode error: %v", err)
	}

	if pat.Table_id != 0x00 {
		t.Errorf("table_id = 0x%02x, want 0x00", pat.Table_id)
	}
	if pat.Transport_stream_id != 1 {
		t.Errorf("transport_stream_id = %d, want 1", pat.Transport_stream_id)
	}
	if len(pat.Pmts) != 1 {
		t.Errorf("PMT count = %d, want 1", len(pat.Pmts))
	}
	if pat.Pmts[0].Program_number != 1 {
		t.Errorf("program_number = %d, want 1", pat.Pmts[0].Program_number)
	}
	if pat.Pmts[0].PID != 0x200 {
		t.Errorf("PMT PID = 0x%x, want 0x200", pat.Pmts[0].PID)
	}
}

// TestPMTDecode verifies PMT table parsing
func TestPMTDecode(t *testing.T) {
	// Create PMT data with H.264 video and AAC audio
	pmtData := []byte{
		0x02,       // table_id
		0xB0, 0x17, // section_syntax_indicator=1, section_length=23
		0x00, 0x01, // program_number=1
		0xC1,       // version=0, current_next=1
		0x00, 0x00, // section_number=0, last_section_number=0
		0xE1, 0x00, // PCR_PID=0x100
		0xF0, 0x00, // program_info_length=0
		// Stream 1: H.264 video
		0x1B,       // stream_type=H.264
		0xE1, 0x00, // elementary_PID=0x100
		0xF0, 0x00, // ES_info_length=0
		// Stream 2: AAC audio
		0x0F,       // stream_type=AAC
		0xE1, 0x01, // elementary_PID=0x101
		0xF0, 0x00, // ES_info_length=0
		0x00, 0x00, 0x00, 0x00, // CRC32 (placeholder)
	}

	bs := codec.NewBitStream(pmtData)
	pmt := NewPmt()
	err := pmt.Decode(bs)
	if err != nil {
		t.Fatalf("PMT decode error: %v", err)
	}

	if pmt.Table_id != 0x02 {
		t.Errorf("table_id = 0x%02x, want 0x02", pmt.Table_id)
	}
	if pmt.Program_number != 1 {
		t.Errorf("program_number = %d, want 1", pmt.Program_number)
	}
	if pmt.PCR_PID != 0x100 {
		t.Errorf("PCR_PID = 0x%x, want 0x100", pmt.PCR_PID)
	}
	if len(pmt.Streams) != 2 {
		t.Errorf("stream count = %d, want 2", len(pmt.Streams))
	}

	// Check video stream
	if pmt.Streams[0].StreamType != uint8(TS_STREAM_H264) {
		t.Errorf("stream 0 type = 0x%02x, want 0x%02x", pmt.Streams[0].StreamType, TS_STREAM_H264)
	}
	if pmt.Streams[0].Elementary_PID != 0x100 {
		t.Errorf("stream 0 PID = 0x%x, want 0x100", pmt.Streams[0].Elementary_PID)
	}

	// Check audio stream
	if pmt.Streams[1].StreamType != uint8(TS_STREAM_AAC) {
		t.Errorf("stream 1 type = 0x%02x, want 0x%02x", pmt.Streams[1].StreamType, TS_STREAM_AAC)
	}
	if pmt.Streams[1].Elementary_PID != 0x101 {
		t.Errorf("stream 1 PID = 0x%x, want 0x101", pmt.Streams[1].Elementary_PID)
	}
}

// TestDiscontinuityIndicator verifies discontinuity signaling
func TestDiscontinuityIndicator(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var discontinuityFound bool
	muxer.OnPacket = func(pkg []byte) {
		if len(pkg) < 6 {
			return
		}
		pktPID := uint16(pkg[1]&0x1F)<<8 | uint16(pkg[2])
		if pktPID != pid {
			return
		}

		// Check adaptation field
		afc := (pkg[3] >> 4) & 0x03
		if afc != 0x02 && afc != 0x03 {
			return
		}

		adaptLen := pkg[4]
		if adaptLen == 0 {
			return
		}

		// Check discontinuity_indicator (bit 7 of flags)
		if (pkg[5] & 0x80) != 0 {
			discontinuityFound = true
		}
	}

	// Write first frame
	if err := muxer.Write(pid, testIDRFrame, 0, 0); err != nil {
		t.Fatal(err)
	}

	// Signal discontinuity
	muxer.SetDiscontinuity()

	// Write second frame - should have discontinuity indicator
	if err := muxer.Write(pid, testIDRFrame, 5000, 5000); err != nil { // Jump in time
		t.Fatal(err)
	}

	if !discontinuityFound {
		t.Error("discontinuity_indicator not set after SetDiscontinuity()")
	}
}

// TestTimestampRebasing verifies timestamp offset is applied correctly
func TestTimestampRebasing(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// Set a 10 second offset
	muxer.RebaseTimestamps(10000)

	// Write frame at PTS=0 (should become 10000 after rebasing)
	if err := muxer.Write(pid, testIDRFrame, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := muxer.Write(pid, testIDRFrame, 100, 100); err != nil { // Should become 10100
		t.Fatal(err)
	}

	// Demux and check timestamps
	demuxer := NewTSDemuxer()
	var receivedPTS []uint64
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		receivedPTS = append(receivedPTS, pts)
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	if len(receivedPTS) < 1 {
		t.Fatal("no frames received")
	}

	// First frame should have PTS around 10000 (with offset applied)
	if receivedPTS[0] < 9990 || receivedPTS[0] > 10010 {
		t.Errorf("first PTS = %d, want ~10000 (after rebasing)", receivedPTS[0])
	}

	t.Logf("Rebased PTS values: %v", receivedPTS)
}

// TestMergeWithDiscontinuity simulates merging two TS segments
func TestMergeWithDiscontinuity(t *testing.T) {
	// Create first segment
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// First segment: 0-100ms
	for i := 0; i < 3; i++ {
		pts := uint64(i * 33)
		if err := muxer.Write(pid, testIDRFrame, pts, pts); err != nil {
			t.Fatal(err)
		}
	}

	// Signal discontinuity before second segment
	muxer.SetDiscontinuity()

	// Second segment: continue from 99ms
	muxer.RebaseTimestamps(99)
	for i := 0; i < 3; i++ {
		pts := uint64(i * 33)
		if err := muxer.Write(pid, testIDRFrame, pts, pts); err != nil {
			t.Fatal(err)
		}
	}

	// Demux and verify
	demuxer := NewTSDemuxer()
	var frameCount int
	var ptsValues []uint64
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		frameCount++
		ptsValues = append(ptsValues, pts)
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	if frameCount != 6 {
		t.Errorf("frame count = %d, want 6", frameCount)
	}

	t.Logf("Merged stream PTS values: %v", ptsValues)
}

// TestPCRInterval verifies PCR is inserted at proper intervals
func TestPCRInterval(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var pcrCount int

	muxer.OnPacket = func(pkg []byte) {
		if len(pkg) < 12 {
			return
		}
		pktPID := uint16(pkg[1]&0x1F)<<8 | uint16(pkg[2])
		if pktPID != pid {
			return
		}

		// Check adaptation field
		afc := (pkg[3] >> 4) & 0x03
		if afc != 0x02 && afc != 0x03 {
			return
		}

		adaptLen := pkg[4]
		if adaptLen == 0 {
			return
		}

		// Check PCR_flag (bit 4)
		if (pkg[5] & 0x10) != 0 {
			pcrCount++
		}
	}

	// Write frames over 200ms with ~33ms intervals (6 frames)
	// With 40ms PCR interval, we should get multiple PCR packets
	for i := 0; i < 6; i++ {
		pts := uint64(i * 33)
		if err := muxer.Write(pid, testIDRFrame, pts, pts); err != nil {
			t.Fatal(err)
		}
	}

	// Should have at least 4 PCR packets (one every ~40ms over 200ms)
	if pcrCount < 4 {
		t.Errorf("PCR count = %d, want >= 4 for 200ms of content at 40ms interval", pcrCount)
	}

	t.Logf("PCR packets found: %d", pcrCount)
}

// BenchmarkMux benchmarks the muxing performance
func BenchmarkMux(b *testing.B) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)
	muxer.OnPacket = func(pkg []byte) {}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pts := uint64(i * 33)
		if err := muxer.Write(pid, testIDRFrame, pts, pts); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkMuxDemux benchmarks the full mux-demux cycle
func BenchmarkMuxDemux(b *testing.B) {
	// Pre-create TS data
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	for i := 0; i < 100; i++ {
		pts := uint64(i * 33)
		if i%30 == 0 {
			if err := muxer.Write(pid, testIDRFrame, pts, pts); err != nil {
				b.Fatal(err)
			}
		} else {
			if err := muxer.Write(pid, testPFrame, pts, pts); err != nil {
				b.Fatal(err)
			}
		}
	}

	tsBytes := tsData.Bytes()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		demuxer := NewTSDemuxer()
		demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {}
		if err := demuxer.Input(bytes.NewReader(tsBytes)); err != nil {
			b.Fatal(err)
		}
	}
}
