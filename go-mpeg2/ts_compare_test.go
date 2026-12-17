package mpeg2

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/BRUHItsABunny/gomedia/internal/testmedia"
)

var compareFiles = []struct{ name, args string }{
	{"hd.ts", testmedia.HD}, {"uhd.ts", testmedia.UHD}, {"small.ts", testmedia.Small}, {"small-hevc.ts", testmedia.SmallHEVC},
	{"small-slices.ts", testmedia.Small + " -x264-params slices=4:aud=1"},
	{"small-mp3.ts", "-f lavfi -i testsrc2=size=64x64:rate=10:duration=2 -f lavfi -i sine=duration=2 -c:v libx264 -pix_fmt yuv420p -c:a libmp3lame"},
}

func demuxWith(t testing.TB, input func(func(TS_STREAM_TYPE, []byte, uint64, uint64)) error) []benchmarkFrame {
	t.Helper()
	var frames []benchmarkFrame
	if err := input(func(cid TS_STREAM_TYPE, frame []byte, pts, dts uint64) {
		frames = append(frames, benchmarkFrame{cid, append([]byte(nil), frame...), pts, dts})
	}); err != nil {
		t.Fatal(err)
	}
	return frames
}

func demux(t testing.TB, data []byte) []benchmarkFrame {
	t.Helper()
	return demuxWith(t, func(onFrame func(TS_STREAM_TYPE, []byte, uint64, uint64)) error {
		demuxer := NewTSDemuxer()
		demuxer.OnFrame = onFrame
		return demuxer.Input(bytes.NewReader(data))
	})
}

// byStream puts the frames of each stream together. The old demuxer went through its streams
// in a random order at the end.
func byStream(frames []benchmarkFrame) map[TS_STREAM_TYPE][]benchmarkFrame {
	result := map[TS_STREAM_TYPE][]benchmarkFrame{}
	for _, frame := range frames {
		result[frame.cid] = append(result[frame.cid], frame)
	}
	return result
}

func TestDemuxerIsUnchanged(t *testing.T) {
	for _, file := range compareFiles {
		t.Run(file.name, func(t *testing.T) {
			data := testmedia.Bytes(t, file.name, file.args)
			if testing.Short() || len(data) > 5<<20 {
				data = data[:len(data)/TS_PAKCET_SIZE/8*TS_PAKCET_SIZE] // the old one is too slow for all of it
			}
			want := byStream(demuxWith(t, func(onFrame func(TS_STREAM_TYPE, []byte, uint64, uint64)) error {
				demuxer := newReferenceDemuxer()
				demuxer.OnFrame = onFrame
				return demuxer.Input(bytes.NewReader(data))
			}))
			got := byStream(demux(t, data))
			if len(want) != len(got) || len(want) < 2 {
				t.Fatalf("%d streams, want %d", len(got), len(want))
			}
			for cid := range want {
				if len(want[cid]) != len(got[cid]) {
					t.Fatalf("stream %#x: %d frames, want %d", int(cid), len(got[cid]), len(want[cid]))
				}
				for i, frame := range want[cid] {
					if other := got[cid][i]; !bytes.Equal(frame.data, other.data) || frame.pts != other.pts || frame.dts != other.dts {
						t.Fatalf("stream %#x, frame %d: %d bytes at %d/%d, want %d at %d/%d", int(cid), i, len(other.data), other.pts, other.dts, len(frame.data), frame.pts, frame.dts)
					}
				}
			}
		})
	}
}

func TestMuxerIsUnchanged(t *testing.T) {
	for _, file := range compareFiles {
		t.Run(file.name, func(t *testing.T) {
			frames := demux(t, testmedia.Bytes(t, file.name, file.args))
			var want, got bytes.Buffer
			before, after := newReferenceMuxer(), NewTSMuxer()
			before.OnPacket = func(packet []byte) { want.Write(packet) }
			after.OnPacket = func(packet []byte) { got.Write(packet) }
			before.RebaseTimestamps(1400)
			after.RebaseTimestamps(1400)
			pids := map[TS_STREAM_TYPE]uint16{}
			random := rand.New(rand.NewSource(1))
			for i, frame := range frames {
				pid, ok := pids[frame.cid]
				if !ok {
					pid = after.AddStream(frame.cid)
					pids[frame.cid] = pid
					before.AddStream(frame.cid)
				}
				if i%50 == 0 {
					before.SetDiscontinuity()
					after.SetDiscontinuity()
				}
				data := frame.data
				if i%3 == 0 { // every way to fill up the last packet
					data = data[:len(data)-random.Intn(len(data)/2+1)%200]
				}
				if err := before.Write(pid, data, frame.pts, frame.dts); err != nil {
					t.Fatal(err)
				}
				if err := after.Write(pid, data, frame.pts, frame.dts); err != nil {
					t.Fatal(err)
				}
				if want.Len() != got.Len() || !bytes.Equal(want.Bytes(), got.Bytes()) {
					for at := 0; at < want.Len() && at < got.Len(); at += TS_PAKCET_SIZE {
						if a, b := want.Bytes()[at:at+TS_PAKCET_SIZE], got.Bytes()[at:at+TS_PAKCET_SIZE]; !bytes.Equal(a, b) {
							t.Fatalf("frame %d (%#x), packet %d\n got %x\nwant %x", i, int(frame.cid), at/TS_PAKCET_SIZE, b[:40], a[:40])
						}
					}
					t.Fatalf("frame %d: %d bytes, want %d", i, got.Len(), want.Len())
				}
				want.Reset()
				got.Reset()
			}
		})
	}
}
