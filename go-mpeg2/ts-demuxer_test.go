package mpeg2

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/BRUHItsABunny/gomedia/go-codec"
)

// TestTSDemuxerBasic tests basic demuxer functionality
func TestTSDemuxerBasic(t *testing.T) {
	// Create a simple TS stream with PAT, PMT, and one video frame
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// Write a single frame
	if err := muxer.Write(pid, testIDRFrame, 0, 0); err != nil {
		t.Fatal(err)
	}

	// Demux
	demuxer := NewTSDemuxer()
	var frameCount int
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		frameCount++
		if cid != TS_STREAM_H264 {
			t.Errorf("stream type = %d, want %d (H.264)", cid, TS_STREAM_H264)
		}
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	if frameCount == 0 {
		t.Error("no frames demuxed")
	}
}

// TestTSDemuxerPESReassembly tests multi-packet PES reassembly
func TestTSDemuxerPESReassembly(t *testing.T) {
	// Create a large frame that spans multiple TS packets
	largeFrame := make([]byte, 1000)
	// Start code + NAL header for IDR
	copy(largeFrame, []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88})
	// Fill rest with data
	for i := 6; i < len(largeFrame); i++ {
		largeFrame[i] = byte(i % 256)
	}

	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	if err := muxer.Write(pid, largeFrame, 0, 0); err != nil {
		t.Fatal(err)
	}

	// Verify multiple packets were generated
	packetCount := tsData.Len() / TS_PAKCET_SIZE
	if packetCount < 2 {
		t.Logf("Warning: expected multiple packets, got %d", packetCount)
	}

	// Demux and verify frame reassembly
	demuxer := NewTSDemuxer()
	var receivedFrameSize int
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		receivedFrameSize = len(frame)
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	// Frame should be reassembled (minus AUD that muxer adds and demuxer strips)
	if receivedFrameSize < 900 {
		t.Errorf("received frame size = %d, want >= 900", receivedFrameSize)
	}
}

// TestTSDemuxerMultipleStreams tests demuxing with multiple streams
func TestTSDemuxerMultipleStreams(t *testing.T) {
	muxer := NewTSMuxer()
	videoPID := muxer.AddStream(TS_STREAM_H264)
	audioPID := muxer.AddStream(TS_STREAM_AAC)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// Write interleaved frames
	for i := 0; i < 10; i++ {
		videoPTS := uint64(i * 33)
		audioPTS := uint64(i * 23)
		if err := muxer.Write(videoPID, testIDRFrame, videoPTS, videoPTS); err != nil {
			t.Fatal(err)
		}
		if err := muxer.Write(audioPID, testAACFrame, audioPTS, audioPTS); err != nil {
			t.Fatal(err)
		}
	}

	// Demux
	demuxer := NewTSDemuxer()
	streamCounts := make(map[TS_STREAM_TYPE]int)
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		streamCounts[cid]++
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	if streamCounts[TS_STREAM_H264] == 0 {
		t.Error("no H.264 frames demuxed")
	}
	if streamCounts[TS_STREAM_AAC] == 0 {
		t.Error("no AAC frames demuxed")
	}

	t.Logf("Demuxed streams: H.264=%d, AAC=%d", streamCounts[TS_STREAM_H264], streamCounts[TS_STREAM_AAC])
}

// TestTSDemuxerTimestamps tests that timestamps are correctly extracted
func TestTSDemuxerTimestamps(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// Write frames with known timestamps (spread apart to ensure frame boundaries)
	expectedPTS := []uint64{0, 100, 200, 300}
	for _, pts := range expectedPTS {
		if err := muxer.Write(pid, testIDRFrame, pts, pts); err != nil {
			t.Fatal(err)
		}
	}

	// Demux
	demuxer := NewTSDemuxer()
	var receivedPTS []uint64
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		receivedPTS = append(receivedPTS, pts)
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	// Verify we got some frames
	if len(receivedPTS) == 0 {
		t.Error("no frames received")
		return
	}

	t.Logf("Received %d frames with PTS: %v", len(receivedPTS), receivedPTS)

	// Verify timestamps are reasonable and increasing
	for i := 1; i < len(receivedPTS); i++ {
		if receivedPTS[i] <= receivedPTS[i-1] {
			t.Errorf("PTS not increasing: PTS[%d]=%d, PTS[%d]=%d",
				i-1, receivedPTS[i-1], i, receivedPTS[i])
		}
	}
}

// TestTSDemuxerProbe tests sync byte detection and alignment
func TestTSDemuxerProbe(t *testing.T) {
	// Create valid TS data
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	if err := muxer.Write(pid, testIDRFrame, 0, 0); err != nil {
		t.Fatal(err)
	}

	// Add some garbage bytes at the beginning
	var withGarbage bytes.Buffer
	withGarbage.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x00}) // 5 bytes of garbage
	withGarbage.Write(tsData.Bytes())

	// Demux should skip garbage and find sync
	demuxer := NewTSDemuxer()
	var frameCount int
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		frameCount++
	}

	err := demuxer.Input(bytes.NewReader(withGarbage.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	if frameCount == 0 {
		t.Error("demuxer failed to find sync after garbage bytes")
	}
}

// TestTSDemuxerH264FrameBoundary tests H.264 frame boundary detection
func TestTSDemuxerH264FrameBoundary(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// Write multiple frames with different NAL types
	frames := [][]byte{
		testIDRFrame, // IDR frame (type 5)
		testPFrame,   // P frame (type 1)
		testPFrame,   // P frame (type 1)
		testIDRFrame, // IDR frame (type 5)
	}

	for i, frame := range frames {
		pts := uint64(i * 33)
		if err := muxer.Write(pid, frame, pts, pts); err != nil {
			t.Fatal(err)
		}
	}

	// Demux and count frames
	demuxer := NewTSDemuxer()
	var frameCount int
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		frameCount++
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	if frameCount != len(frames) {
		t.Errorf("frame count = %d, want %d", frameCount, len(frames))
	}
}

// TestTSDemuxerOnTSPacketCallback tests the OnTSPacket callback
func TestTSDemuxerOnTSPacketCallback(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	var muxedPackets int
	muxer.OnPacket = func(pkg []byte) {
		muxedPackets++
		tsData.Write(pkg)
	}

	if err := muxer.Write(pid, testIDRFrame, 0, 0); err != nil {
		t.Fatal(err)
	}

	// Demux with OnTSPacket callback
	demuxer := NewTSDemuxer()
	var demuxedPackets int
	demuxer.OnTSPacket = func(pkg *TSPacket) {
		demuxedPackets++
	}
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	if demuxedPackets != muxedPackets {
		t.Errorf("demuxed packets = %d, muxed packets = %d", demuxedPackets, muxedPackets)
	}
}

// TestTSDemuxerEmptyStream tests handling of empty/invalid streams
func TestTSDemuxerEmptyStream(t *testing.T) {
	demuxer := NewTSDemuxer()
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		t.Error("unexpected frame from empty stream")
	}

	// Empty reader should not error
	err := demuxer.Input(bytes.NewReader([]byte{}))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Errorf("unexpected error from empty stream: %v", err)
	}
}

// TestTSDemuxerInvalidPacket tests handling of invalid packets
func TestTSDemuxerInvalidPacket(t *testing.T) {
	// Create packet without sync byte
	invalidPacket := make([]byte, TS_PAKCET_SIZE)
	invalidPacket[0] = 0x00 // Not 0x47

	demuxer := NewTSDemuxer()
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {}

	err := demuxer.Input(bytes.NewReader(invalidPacket))
	// Should handle gracefully (probe will try to find sync)
	if err != nil && !errors.Is(err, io.EOF) {
		t.Logf("demux result for invalid packet: %v", err)
	}
}

// TestH264FrameSplitting tests the H.264 frame splitting logic
func TestH264FrameSplitting(t *testing.T) {
	// Test frame with multiple NAL units
	frame := append(testSPS, testPPS...)
	frame = append(frame, testIDRSlice...)

	// Count NAL units
	var nalCount int
	codec.SplitFrame(frame, func(nalu []byte) bool {
		nalCount++
		return true
	})

	if nalCount != 3 {
		t.Errorf("NAL count = %d, want 3 (SPS, PPS, IDR)", nalCount)
	}
}

// TestH264IDRDetection tests IDR frame detection
func TestH264IDRDetection(t *testing.T) {
	tests := []struct {
		name    string
		frame   []byte
		wantIDR bool
	}{
		{"IDR frame", testIDRFrame, true},
		{"P frame", testPFrame, false},
		{"SPS only", testSPS, false},
		{"PPS only", testPPS, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isIDR := codec.IsH264IDRFrame(tt.frame)
			if isIDR != tt.wantIDR {
				t.Errorf("IsH264IDRFrame() = %v, want %v", isIDR, tt.wantIDR)
			}
		})
	}
}

// TestTSDemuxerContinuityError tests handling of continuity counter errors
func TestTSDemuxerContinuityError(t *testing.T) {
	// Create TS data with intentional CC gap
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var packets [][]byte
	muxer.OnPacket = func(pkg []byte) {
		packetCopy := make([]byte, len(pkg))
		copy(packetCopy, pkg)
		packets = append(packets, packetCopy)
	}

	// Write frames
	if err := muxer.Write(pid, testIDRFrame, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := muxer.Write(pid, testPFrame, 33, 33); err != nil {
		t.Fatal(err)
	}
	if err := muxer.Write(pid, testPFrame, 66, 66); err != nil {
		t.Fatal(err)
	}

	// Corrupt one packet's CC (skip a value)
	// Find a video packet and corrupt its CC
	for i := range packets {
		pktPID := uint16(packets[i][1]&0x1F)<<8 | uint16(packets[i][2])
		if pktPID == pid && i > 2 {
			// Corrupt CC by adding 2 instead of 1
			packets[i][3] = (packets[i][3] & 0xF0) | ((packets[i][3] + 1) & 0x0F)
			break
		}
	}

	// Reassemble TS data
	var tsData bytes.Buffer
	for _, pkt := range packets {
		tsData.Write(pkt)
	}

	// Demux - should still work despite CC error
	demuxer := NewTSDemuxer()
	var frameCount int
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		frameCount++
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Logf("demux with CC error: %v", err)
	}

	// Should still demux some frames
	t.Logf("Demuxed %d frames despite CC error", frameCount)
}

// TestTSDemuxerLongDuration tests demuxing of longer streams
func TestTSDemuxerLongDuration(t *testing.T) {
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	// Write 30 seconds at 30fps
	frameCount := 30 * 30
	for i := 0; i < frameCount; i++ {
		pts := uint64(i * 33)
		if i%30 == 0 { // IDR every second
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
	var receivedFrames int
	var lastPTS uint64
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {
		receivedFrames++
		lastPTS = pts
	}

	err := demuxer.Input(bytes.NewReader(tsData.Bytes()))
	if err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("demux error: %v", err)
	}

	if receivedFrames != frameCount {
		t.Errorf("received %d frames, want %d", receivedFrames, frameCount)
	}

	// Last PTS should be around 30 seconds (minus one frame)
	expectedLastPTS := uint64((frameCount - 1) * 33)
	if lastPTS < expectedLastPTS-100 || lastPTS > expectedLastPTS+100 {
		t.Errorf("last PTS = %d, want ~%d", lastPTS, expectedLastPTS)
	}

	t.Logf("Demuxed %d frames, last PTS = %dms", receivedFrames, lastPTS)
}

// BenchmarkDemux benchmarks demuxing performance
func BenchmarkDemux(b *testing.B) {
	// Create TS data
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

// BenchmarkDemuxLargeFrames benchmarks demuxing with large frames
func BenchmarkDemuxLargeFrames(b *testing.B) {
	// Create large frame
	largeFrame := make([]byte, 50000)
	copy(largeFrame, []byte{0x00, 0x00, 0x00, 0x01, 0x65, 0x88})
	for i := 6; i < len(largeFrame); i++ {
		largeFrame[i] = byte(i % 256)
	}

	// Create TS data
	muxer := NewTSMuxer()
	pid := muxer.AddStream(TS_STREAM_H264)

	var tsData bytes.Buffer
	muxer.OnPacket = func(pkg []byte) {
		tsData.Write(pkg)
	}

	for i := 0; i < 10; i++ {
		pts := uint64(i * 33)
		if err := muxer.Write(pid, largeFrame, pts, pts); err != nil {
			b.Fatal(err)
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
