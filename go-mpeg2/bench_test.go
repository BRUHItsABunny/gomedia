package mpeg2

import (
	"bytes"
	"testing"

	"github.com/BRUHItsABunny/gomedia/internal/testmedia"
)

var benchmarkFiles = []struct{ name, args string }{{"hd.ts", testmedia.HD}, {"uhd.ts", testmedia.UHD}}

func BenchmarkTSDemux(b *testing.B) {
	for _, file := range benchmarkFiles {
		b.Run(file.name, func(b *testing.B) {
			data := testmedia.Bytes(b, file.name, file.args)
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				demuxer, frames := NewTSDemuxer(), 0
				demuxer.OnFrame = func(TS_STREAM_TYPE, []byte, uint64, uint64) { frames++ }
				if err := demuxer.Input(bytes.NewReader(data)); err != nil || frames < 100 {
					b.Fatal(frames, err)
				}
			}
		})
	}
}

type benchmarkFrame struct {
	cid      TS_STREAM_TYPE
	data     []byte
	pts, dts uint64
}

func BenchmarkTSMux(b *testing.B) {
	for _, file := range benchmarkFiles {
		b.Run(file.name, func(b *testing.B) {
			data := testmedia.Bytes(b, file.name, file.args)
			var frames []benchmarkFrame
			demuxer := NewTSDemuxer()
			demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts, dts uint64) {
				frames = append(frames, benchmarkFrame{cid, append([]byte(nil), frame...), pts, dts})
			}
			if err := demuxer.Input(bytes.NewReader(data)); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				muxer, written := NewTSMuxer(), 0
				muxer.OnPacket = func(packet []byte) { written += len(packet) }
				streams := map[TS_STREAM_TYPE]uint16{}
				for _, frame := range frames {
					pid, ok := streams[frame.cid]
					if !ok {
						pid = muxer.AddStream(frame.cid)
						streams[frame.cid] = pid
					}
					if err := muxer.Write(pid, frame.data, frame.pts, frame.dts); err != nil {
						b.Fatal(err)
					}
				}
				if written < len(data)/2 {
					b.Fatal(written)
				}
			}
		})
	}
}
