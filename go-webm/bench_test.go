package webm

import (
	"bytes"
	"errors"
	"io"
	"testing"

	"github.com/BRUHItsABunny/gomedia/internal/testmedia"
)

// memoryFile is a file that is only in memory.
type memoryFile struct {
	data []byte
	at   int64
}

func (m *memoryFile) Write(p []byte) (int, error) {
	if end := m.at + int64(len(p)); end > int64(cap(m.data)) {
		m.data = append(make([]byte, 0, end*2), m.data...)[:end]
	} else if end > int64(len(m.data)) {
		m.data = m.data[:end]
	}
	copy(m.data[m.at:], p)
	m.at += int64(len(p))
	return len(p), nil
}

func (m *memoryFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekStart:
		m.at = offset
	case io.SeekCurrent:
		m.at += offset
	case io.SeekEnd:
		m.at = int64(len(m.data)) + offset
	}
	return m.at, nil
}

func readAll(tb testing.TB, data []byte, each func(*Packet)) []TrackInfo {
	tb.Helper()
	demuxer := CreateWebMDemuxer(bytes.NewReader(data))
	tracks, err := demuxer.ReadHeader()
	if err != nil {
		tb.Fatal(err)
	}
	for {
		packet, err := demuxer.ReadPacket()
		if errors.Is(err, io.EOF) {
			return tracks
		}
		if err != nil {
			tb.Fatal(err)
		}
		if packet != nil {
			each(packet)
		}
	}
}

func BenchmarkWebMDemux(b *testing.B) {
	data := testmedia.Bytes(b, "hd.webm", testmedia.VP9)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		packets := 0
		readAll(b, data, func(*Packet) { packets++ })
		if packets < 100 {
			b.Fatal(packets)
		}
	}
}

func BenchmarkWebMMux(b *testing.B) {
	data := testmedia.Bytes(b, "hd.webm", testmedia.VP9)
	var packets []*Packet
	tracks := readAll(b, data, func(packet *Packet) { packets = append(packets, packet) })
	output := &memoryFile{data: make([]byte, 0, len(data)*2)}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		output.data, output.at = output.data[:0], 0
		muxer := CreateWebMMuxer(output)
		numbers := map[uint64]uint64{}
		for j := range tracks {
			if tracks[j].TrackType == TrackTypeVideo {
				numbers[tracks[j].TrackNumber] = muxer.AddVideoTrackFromInfo(&tracks[j])
			} else {
				numbers[tracks[j].TrackNumber] = muxer.AddAudioTrackFromInfo(&tracks[j])
			}
		}
		for _, packet := range packets {
			if err := muxer.WritePacket(numbers[packet.TrackNumber], packet.Data, packet.Timestamp, packet.IsKeyframe); err != nil {
				b.Fatal(err)
			}
		}
		if err := muxer.WriteTrailer(); err != nil || len(output.data) < len(data)/2 {
			b.Fatal(len(output.data), err)
		}
	}
}
