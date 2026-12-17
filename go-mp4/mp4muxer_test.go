package mp4

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strconv"
	"testing"

	"github.com/BRUHItsABunny/gomedia/go-codec"
	"github.com/BRUHItsABunny/gomedia/go-mpeg2"
)

func TestCreateMp4Reader(t *testing.T) {
	f, err := os.Open("jellyfish-3-mbps-hd.h264.mp4")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	for err == nil {
		nn := int64(0)
		size := make([]byte, 4)
		_, err = io.ReadFull(f, size)
		if err != nil {
			break
		}
		nn += 4
		boxtype := make([]byte, 4)
		_, err = io.ReadFull(f, boxtype)
		if err != nil {
			break
		}
		nn += 4
		var isize = uint64(binary.BigEndian.Uint32(size))
		if isize == 1 {
			size := make([]byte, 8)
			_, err = io.ReadFull(f, size)
			if err != nil {
				break
			}
			isize = binary.BigEndian.Uint64(size)
			nn += 8
		}
		fmt.Printf("Read Box(%s) size:%d\n", boxtype, isize)
		if _, err = f.Seek(int64(isize)-nn, 1); err != nil {
			return
		}
	}
}

func TestCreateMp4Muxer(t *testing.T) {

	f, err := os.Open("jellyfish-3-mbps-hd.h265")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()

	mp4filename := "jellyfish-3-mbps-hd.h265.mp4"
	mp4file, err := os.OpenFile(mp4filename, os.O_CREATE|os.O_RDWR, 0666)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer mp4file.Close()

	buf, _ := io.ReadAll(f)
	pts := uint64(0)
	dts := uint64(0)
	ii := [3]uint64{33, 33, 34}
	idx := 0

	type args struct {
		wh io.WriteSeeker
	}
	tests := []struct {
		name string
		args args
		want *Movmuxer
	}{
		{name: "muxer h264", args: args{wh: mp4file}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			muxer, err := CreateMp4Muxer(tt.args.wh)
			if err != nil {
				fmt.Println(err)
				return
			}
			tid := muxer.AddVideoTrack(MP4_CODEC_H265)
			cache := make([]byte, 0)
			codec.SplitFrameWithStartCode(buf, func(nalu []byte) bool {
				ntype := codec.H265NaluType(nalu)
				if !codec.IsH265VCLNaluType(ntype) {
					cache = append(cache, nalu...)
					return true
				}
				if len(cache) > 0 {
					cache = append(cache, nalu...)
					if err := muxer.Write(tid, cache, pts, dts); err != nil {
						t.Fatal(err)
					}
					cache = cache[:0]
				} else {
					if err := muxer.Write(tid, nalu, pts, dts); err != nil {
						t.Fatal(err)
					}
				}
				pts += ii[idx]
				dts += ii[idx]
				idx++
				idx = idx % 3
				return true
			})
			fmt.Printf("last dts %d\n", dts)
			if err := muxer.WriteTrailer(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMuxAAC(t *testing.T) {
	f, err := os.Open("test.aac")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()

	mp4filename := "aac.mp4"
	mp4file, err := os.OpenFile(mp4filename, os.O_CREATE|os.O_RDWR, 0666)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer mp4file.Close()

	aac, _ := io.ReadAll(f)
	var pts uint64 = 0
	//var dts uint64 = 0
	//var i int = 0
	samples := uint64(0)
	muxer, err := CreateMp4Muxer(mp4file)
	if err != nil {
		fmt.Println(err)
		return
	}

	tid := muxer.AddAudioTrack(MP4_CODEC_AAC)
	codec.SplitAACFrame(aac, func(aac []byte) {
		samples += 1024
		pts = samples * 1000 / 44100
		// if i < 3 {
		// 	pts += 23
		// 	dts += 23
		// 	i++
		// } else {
		// 	pts += 24
		// 	dts += 24
		// 	i = 0
		// }
		if err := muxer.Write(tid, aac, pts, pts); err != nil {
			t.Fatal(err)
		}
		//fmt.Println(pts)
	})
	if err := muxer.WriteTrailer(); err != nil {
		t.Fatal(err)
	}
}

func TestMuxMp4(t *testing.T) {
	tsfilename := `demo.ts` // input
	tsfile, err := os.Open(tsfilename)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer tsfile.Close()

	mp4filename := "test14.mp4" // output
	mp4file, err := os.OpenFile(mp4filename, os.O_CREATE|os.O_RDWR, 0666)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer mp4file.Close()

	muxer, err := CreateMp4Muxer(mp4file)
	if err != nil {
		fmt.Println(err)
		return
	}
	vtid := muxer.AddVideoTrack(MP4_CODEC_H264)
	atid := muxer.AddAudioTrack(MP4_CODEC_AAC)

	afile, err := os.OpenFile("r.aac", os.O_CREATE|os.O_RDWR, 0666)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer afile.Close()
	demuxer := mpeg2.NewTSDemuxer()
	demuxer.OnFrame = func(cid mpeg2.TS_STREAM_TYPE, frame []byte, pts uint64, dts uint64) {

		switch cid {
		case mpeg2.TS_STREAM_AAC:
			err = muxer.Write(atid, frame, uint64(pts), uint64(dts))
			if err != nil {
				panic(err)
			}
		case mpeg2.TS_STREAM_H264:
			fmt.Println("pts,dts,len", pts, dts, len(frame))
			err = muxer.Write(vtid, frame, uint64(pts), uint64(dts))
			if err != nil {
				panic(err)
			}
		default:
			panic("unkwon cid " + strconv.Itoa(int(cid)))
		}
	}

	err = demuxer.Input(tsfile)
	if err != nil {
		panic(err)
	}

	err = muxer.WriteTrailer()
	if err != nil {
		panic(err)
	}
}
