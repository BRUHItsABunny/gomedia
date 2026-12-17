package codec

import (
	"bytes"
	"testing"
)

// A second set of the same kind has to be counted, or the description can't be read back.
func TestHvccCountsSets(t *testing.T) {
	hvcc := NewHEVCRecordConfiguration()
	sets := [][]byte{{0x44, 0x01, 0xc1, 0x73, 0xd1, 0x89}, {0x44, 0x01, 0x50, 0x5c, 0xf4, 0x62, 0x40}}
	ids := func(set []byte) uint64 { return uint64(set[2] >> 7) }
	for _, set := range sets {
		if !hvcc.updateSet(H265_NAL_PPS, set, ids(set), ids) {
			t.Error("the set was not added")
		}
	}
	if hvcc.updateSet(H265_NAL_PPS, sets[0], ids(sets[0]), ids) {
		t.Error("the same set again is not a change")
	}
	if len(hvcc.Arrays) != 1 || hvcc.Arrays[0].NumNalus != 2 {
		t.Fatalf("%d arrays, %d sets", len(hvcc.Arrays), hvcc.Arrays[0].NumNalus)
	}
	hvcc.updateSet(H265_NAL_SPS, sets[0], 0, ids) // it wants one of each
	hvcc.updateSet(H265_NAL_VPS, sets[0], 0, ids)
	data, err := hvcc.Encode()
	if err != nil {
		t.Fatal(err)
	}
	again := NewHEVCRecordConfiguration()
	again.Decode(data)
	if len(again.Arrays) != 3 || len(again.Arrays[0].NalUnits) != 2 || !bytes.Equal(again.Arrays[0].NalUnits[1].Nalu, sets[1]) {
		t.Error("the second set did not survive")
	}
}

func TestSkipScalingLists(t *testing.T) {
	// One list whose first delta, -8, ends it, seven that are not there, and a marker.
	// 1, 00001 0001 (-8), 0000000, 1
	writer := NewBitStreamWriter(8)
	writer.PutUint8(1, 1)
	writer.PutUint16(0b000010001, 9)
	writer.PutUint8(0, 7)
	writer.PutUint8(1, 1)
	writer.PutUint8(0, 6)
	bs := NewBitStream(writer.Bits())
	skipScalingLists(bs, false)
	if bs.GetBit() != 1 {
		t.Error("stopped at the wrong place")
	}
}

func TestSplitMp3FramesDamaged(t *testing.T) {
	for _, data := range [][]byte{[]byte("ID3\x04\x00\x00\x7f\x7f\x7f\x7f"), []byte("ID3"), []byte("TAG"), {0xff, 0xfb, 0x90, 0x00}} {
		if SplitMp3Frames(data, nil) == nil {
			t.Errorf("%x: no error", data)
		}
	}
}
