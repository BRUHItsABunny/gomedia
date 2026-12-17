package mp4

import (
	"bytes"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/BRUHItsABunny/gomedia/internal/testmedia"
)

const fragmented = " -movflags frag_keyframe+empty_moov+default_base_moof"

var benchmarkFiles = []struct{ name, args string }{
	{"hd.mp4", testmedia.HD}, {"hd-fragmented.mp4", testmedia.HD + fragmented}, {"uhd.mp4", testmedia.UHD},
}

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

func readAll(tb testing.TB, data []byte, each func(*AVPacket)) []TrackInfo {
	tb.Helper()
	demuxer := CreateMp4Demuxer(bytes.NewReader(data))
	infos, err := demuxer.ReadHead()
	if err != nil && !errors.Is(err, io.EOF) {
		tb.Fatal(err)
	}
	for {
		packet, err := demuxer.ReadPacket()
		if errors.Is(err, io.EOF) {
			return infos
		}
		if err != nil {
			tb.Fatal(err)
		}
		each(packet)
	}
}

func BenchmarkMP4Demux(b *testing.B) {
	for _, file := range benchmarkFiles {
		b.Run(file.name, func(b *testing.B) {
			data := testmedia.Bytes(b, file.name, file.args)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				packets := 0
				readAll(b, data, func(*AVPacket) { packets++ })
				if packets < 100 {
					b.Fatal(packets)
				}
			}
		})
	}
}

// BenchmarkMP4DemuxFile reads a real file, where every call to the system counts.
func BenchmarkMP4DemuxFile(b *testing.B) {
	for _, file := range benchmarkFiles {
		b.Run(file.name, func(b *testing.B) {
			path := testmedia.Path(b, file.name, file.args)
			info, err := os.Stat(path)
			if err != nil {
				b.Fatal(err)
			}
			b.SetBytes(info.Size())
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f, err := os.Open(path)
				if err != nil {
					b.Fatal(err)
				}
				demuxer := CreateMp4Demuxer(f)
				demuxer.ReuseBuffer = true
				if _, err = demuxer.ReadHead(); err != nil && !errors.Is(err, io.EOF) {
					b.Fatal(err)
				}
				for err == nil || errors.Is(err, io.EOF) {
					if _, err = demuxer.ReadPacket(); errors.Is(err, io.EOF) {
						break
					}
				}
				_ = f.Close()
			}
		})
	}
}

func BenchmarkMP4Mux(b *testing.B) {
	for _, file := range benchmarkFiles {
		b.Run(file.name, func(b *testing.B) {
			data := testmedia.Bytes(b, file.name, file.args)
			var packets []*AVPacket
			infos := readAll(b, data, func(packet *AVPacket) { packets = append(packets, packet) })
			output := &memoryFile{data: make([]byte, 0, len(data)*2)}
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				output.data, output.at = output.data[:0], 0
				muxer, err := CreateMp4Muxer(output)
				if err != nil {
					b.Fatal(err)
				}
				tracks := map[int]uint32{}
				for _, info := range infos {
					tracks[info.TrackId] = addTrackFromInfo(muxer, info)
				}
				for _, packet := range packets {
					if err = muxer.Write(tracks[packet.TrackId], packet.Data, packet.Pts, packet.Dts); err != nil {
						b.Fatal(err)
					}
				}
				if err = muxer.WriteTrailer(); err != nil || len(output.data) < len(data)/2 {
					b.Fatal(len(output.data), err)
				}
			}
		})
	}
}
