package mp4

import (
	"bytes"
	"testing"

	"github.com/BRUHItsABunny/gomedia/internal/testmedia"
)

const smallOpus = testmedia.Small + " -c:a libopus"

func TestDamagedMP4(t *testing.T) {
	for _, file := range []struct{ name, args string }{{"small.mp4", testmedia.Small}, {"small-fragmented.mp4", testmedia.Small + fragmented},
		{"small-hevc.mp4", testmedia.SmallHEVC}, {"small-opus.mp4", smallOpus}} {
		t.Run(file.name, func(t *testing.T) {
			testmedia.Damage(t, testmedia.Bytes(t, file.name, file.args), 4000, func(data []byte) {
				demuxer := CreateMp4Demuxer(bytes.NewReader(data))
				if _, err := demuxer.ReadHead(); err != nil {
					return
				}
				for i := 0; i < 1000; i++ {
					if _, err := demuxer.ReadPacket(); err != nil {
						return
					}
				}
			})
		})
	}
}

// What is read has to be the same with and without ReuseBuffer, and a muxer may not change
// what it is given.
func TestReuseBuffer(t *testing.T) {
	for _, file := range []struct{ name, args string }{{"small.mp4", testmedia.Small}, {"small-fragmented.mp4", testmedia.Small + fragmented}, {"small-hevc.mp4", testmedia.SmallHEVC}} {
		data := testmedia.Bytes(t, file.name, file.args)
		var want []*AVPacket
		infos := readAll(t, data, func(packet *AVPacket) { want = append(want, packet) })
		demuxer := CreateMp4Demuxer(bytes.NewReader(data))
		demuxer.ReuseBuffer = true
		if _, err := demuxer.ReadHead(); err != nil {
			t.Fatal(err)
		}
		for i, packet := range want {
			got, err := demuxer.ReadPacket()
			if err != nil || !bytes.Equal(got.Data, packet.Data) || got.Pts != packet.Pts || got.Dts != packet.Dts {
				t.Fatalf("%s: packet %d differs, %v", file.name, i, err)
			}
		}

		var outputs [2]*memoryFile
		for i := range outputs { // the second time from the same packets
			outputs[i] = &memoryFile{}
			muxer, err := CreateMp4Muxer(outputs[i])
			if err != nil {
				t.Fatal(err)
			}
			tracks := map[int]uint32{}
			for _, info := range infos {
				tracks[info.TrackId] = addTrackFromInfo(muxer, info)
			}
			for _, packet := range want {
				before := append([]byte(nil), packet.Data...)
				if err = muxer.Write(tracks[packet.TrackId], packet.Data, packet.Pts, packet.Dts); err != nil || !bytes.Equal(before, packet.Data) {
					t.Fatalf("%s: the packet was changed, %v", file.name, err)
				}
			}
			if err = muxer.WriteTrailer(); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(outputs[0].data, outputs[1].data) {
			t.Errorf("%s: writing the same packets twice gives two files", file.name)
		}
		again := 0
		readAll(t, outputs[0].data, func(packet *AVPacket) {
			if again < len(want) && (packet.Pts != want[again].Pts || !bytes.Equal(packet.Data, want[again].Data)) {
				t.Fatalf("%s: packet %d changed on the way through a file", file.name, again)
			}
			again++
		})
		if again != len(want) {
			t.Errorf("%s: %d packets, want %d", file.name, again, len(want))
		}
	}
}

// The first picture is shown some time after it is decoded, and the sound begins later than
// the picture. Neither may move on the way through a file.
func TestTracksStayTogether(t *testing.T) {
	file := &memoryFile{}
	muxer, err := CreateMp4Muxer(file)
	if err != nil {
		t.Fatal(err)
	}
	video, audio := muxer.AddVideoTrack(MP4_CODEC_H264), muxer.AddAudioTrack(MP4_CODEC_G711A, WithAudioSampleRate(8000))
	var source []*AVPacket
	readAll(t, testmedia.Bytes(t, "small.mp4", testmedia.Small), func(packet *AVPacket) {
		if packet.Cid == MP4_CODEC_H264 {
			source = append(source, packet)
		}
	})
	const start, later = 5000, 700
	for _, packet := range source {
		if err = muxer.Write(video, packet.Data, packet.Pts+start, packet.Dts+start); err != nil {
			t.Fatal(err)
		}
	}
	for i := uint64(0); i < 10; i++ {
		if err = muxer.Write(audio, make([]byte, 160), start+later+i*20, start+later+i*20); err != nil {
			t.Fatal(err)
		}
	}
	if err = muxer.WriteTrailer(); err != nil {
		t.Fatal(err)
	}
	firstSound, pictures := uint64(0), 0
	readAll(t, file.data, func(packet *AVPacket) {
		if packet.Cid != MP4_CODEC_H264 {
			if firstSound == 0 {
				firstSound = packet.Pts
			}
			return
		}
		if packet.Pts != source[pictures].Pts || packet.Dts != source[pictures].Dts {
			t.Errorf("picture %d is at %d, want %d", pictures, packet.Pts, source[pictures].Pts)
		}
		pictures++
	})
	if firstSound != later || pictures != len(source) {
		t.Errorf("the sound starts at %d, want %d; %d pictures, want %d", firstSound, later, pictures, len(source))
	}
}

// Opus has its own description, which has to survive, and may be left out.
func TestOpus(t *testing.T) {
	data := testmedia.Bytes(t, "small-opus.mp4", smallOpus)
	var want []*AVPacket
	var sound TrackInfo
	for _, info := range readAll(t, data, func(packet *AVPacket) {
		if packet.Cid == MP4_CODEC_OPUS {
			want = append(want, packet)
		}
	}) {
		if info.Cid == MP4_CODEC_OPUS {
			sound = info
		}
	}
	if len(want) < 90 || len(sound.ExtraData) != 19 || sound.ChannelCount != 1 {
		t.Fatalf("%d packets, %+v", len(want), sound)
	}
	for _, options := range [][]TrackOption{{WithExtraData(sound.ExtraData)}, nil} {
		file := &memoryFile{}
		muxer, err := CreateMp4Muxer(file)
		if err != nil {
			t.Fatal(err)
		}
		track := muxer.AddAudioTrack(MP4_CODEC_OPUS, options...)
		for _, packet := range want {
			if err = muxer.Write(track, packet.Data, packet.Pts, packet.Dts); err != nil {
				t.Fatal(err)
			}
		}
		if err = muxer.WriteTrailer(); err != nil {
			t.Fatal(err)
		}
		count := 0
		infos := readAll(t, file.data, func(packet *AVPacket) {
			if count < len(want) && !bytes.Equal(packet.Data, want[count].Data) {
				t.Fatalf("packet %d changed", count)
			}
			count++
		})
		if count != len(want) || infos[0].ChannelCount != 1 || (options != nil && !bytes.Equal(infos[0].ExtraData, sound.ExtraData)) {
			t.Errorf("%d packets, %+v", count, infos)
		}
	}
}
