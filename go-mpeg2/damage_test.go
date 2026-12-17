package mpeg2

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/BRUHItsABunny/gomedia/internal/testmedia"
)

func TestDamagedTS(t *testing.T) {
	for _, file := range compareFiles[2:] {
		t.Run(file.name, func(t *testing.T) {
			testmedia.Damage(t, testmedia.Bytes(t, file.name, file.args), 4000, func(data []byte) {
				demuxer := NewTSDemuxer()
				muxer := NewTSMuxer()
				demuxer.OnFrame = func(cid TS_STREAM_TYPE, frame []byte, pts, dts uint64) {
					_ = muxer.Write(muxer.AddStream(cid), frame, pts, dts)
				}
				_ = demuxer.Input(bytes.NewReader(data))
				demuxer = NewTSDemuxer()
				demuxer.OnTSPacket = func(*TSPacket) {}
				_ = demuxer.Input(bytes.NewReader(data))
			})
		})
	}
}

func TestNotATransportStream(t *testing.T) {
	for _, content := range []string{strings.Repeat("<html>please log in</html>", 50), "short"} {
		if NewTSDemuxer().Input(strings.NewReader(content)) == nil {
			t.Errorf("%.10s: no error", content)
		}
	}
	if err := NewTSDemuxer().Input(strings.NewReader("")); err != nil {
		t.Errorf("nothing at all is not wrong: %v", err)
	}
}

// OnPES has to give the same content as OnFrame, with exact times, and nothing in the place
// of a PES packet that misses a part.
func TestOnPES(t *testing.T) {
	data := testmedia.Bytes(t, "small.ts", testmedia.Small)
	type pes struct {
		pid      uint16
		cid      TS_STREAM_TYPE
		size     int
		pts, dts uint64
	}
	read := func(data []byte) (found []pes, streams int) {
		demuxer := NewTSDemuxer()
		demuxer.OnStream = func(uint16, TS_STREAM_TYPE) error { streams++; return nil }
		demuxer.OnPES = func(pid uint16, cid TS_STREAM_TYPE, data []byte, pts, dts uint64) error {
			found = append(found, pes{pid, cid, len(data), pts, dts})
			return nil
		}
		if err := demuxer.Input(bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		return found, streams
	}
	whole, streams := read(data)
	frames, index := map[TS_STREAM_TYPE][]uint64{}, map[TS_STREAM_TYPE]int{}
	demuxer := NewTSDemuxer()
	demuxer.OnFrame = func(cid TS_STREAM_TYPE, _ []byte, pts, _ uint64) { frames[cid] = append(frames[cid], pts) }
	if err := demuxer.Input(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	for _, packet := range whole {
		if at := index[packet.cid]; at >= len(frames[packet.cid]) || packet.pts/90 != frames[packet.cid][at] {
			t.Fatalf("PES %d of %x is at %d", at, packet.cid, packet.pts)
		}
		index[packet.cid]++
	}
	if streams != 2 || len(whole) == 0 || len(whole) != len(frames[TS_STREAM_H264])+len(frames[TS_STREAM_AAC]) {
		t.Errorf("%d streams, %d PES packets, %d pictures and %d sounds", streams, len(whole), len(frames[TS_STREAM_H264]), len(frames[TS_STREAM_AAC]))
	}

	twice := append(append(append([]byte(nil), data[:40*188]...), data[39*188:40*188]...), data[40*188:]...)
	if repeated, _ := read(twice); !reflect.DeepEqual(repeated, whole) {
		t.Error("a packet that is sent twice changed something")
	}
	for at := 0; at+188 <= len(data); at += 188 {
		if data[at+1]&0x40 != 0 || data[at+3]&0x10 == 0 {
			continue // the begin of something
		}
		missing, _ := read(append(append([]byte(nil), data[:at]...), data[at+188:]...))
		// Only the loss of an end goes unnoticed: what follows is the begin of the next one.
		last := true
		for next := at + 188; next+188 <= len(data); next += 188 {
			if data[next+1]&0x1f == data[at+1]&0x1f && data[next+2] == data[at+2] && data[next+3]&0x10 != 0 {
				last = data[next+1]&0x40 != 0
				break
			}
		}
		if last && len(missing) == len(whole) {
			continue
		}
		if len(missing) != len(whole)-1 {
			t.Fatalf("without the packet at %d there are %d of %d PES packets", at, len(missing), len(whole))
		}
	}
	failure := errors.New("not this one")
	demuxer = NewTSDemuxer()
	demuxer.OnStream = func(uint16, TS_STREAM_TYPE) error { return failure }
	if err := demuxer.Input(bytes.NewReader(data)); !errors.Is(err, failure) {
		t.Errorf("got %v", err)
	}
}

// Where two recordings are joined, the second can begin with the number that the first ended
// with. That doesn't make its first packet a repeat.
func TestOnPESJoined(t *testing.T) {
	data := testmedia.Bytes(t, "small.ts", testmedia.Small)
	count := func(data []byte) (found int) {
		demuxer := NewTSDemuxer()
		demuxer.OnPES = func(uint16, TS_STREAM_TYPE, []byte, uint64, uint64) error { found++; return nil }
		if err := demuxer.Input(bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		return found
	}
	want := 2 * count(data)
	for shift := byte(0); shift < 16; shift++ {
		second := append([]byte(nil), data...)
		for at := 3; at < len(second); at += 188 {
			second[at] = second[at]&0xf0 | (second[at]+shift)&0x0f
		}
		if got := count(append(append([]byte(nil), data...), second...)); got != want {
			t.Errorf("with the numbers moved by %d there are %d PES packets, want %d", shift, got, want)
		}
	}
}
