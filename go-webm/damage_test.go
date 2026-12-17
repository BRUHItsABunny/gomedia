package webm

import (
	"bytes"
	"testing"

	"github.com/BRUHItsABunny/gomedia/internal/testmedia"
)

func TestDamagedWebM(t *testing.T) {
	testmedia.Damage(t, testmedia.Bytes(t, "small.webm", testmedia.SmallVP9), 8000, func(data []byte) {
		demuxer := CreateWebMDemuxer(bytes.NewReader(data))
		if _, err := demuxer.ReadHeader(); err != nil {
			return
		}
		for i := 0; i < 1000; i++ {
			if _, err := demuxer.ReadPacket(); err != nil {
				return
			}
		}
	})
}
