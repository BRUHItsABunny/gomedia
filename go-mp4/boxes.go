package mp4

import "io"

// boxDecoders has what to do at each kind of box. size is that of the whole box. A container
// does nothing: the boxes in it come next. A box that isn't here is skipped.
var boxDecoders map[string]func(demuxer *MovDemuxer, size uint64) error

func init() {
	// Not in the declaration, because the decoders refer to the demuxer, and that to them.
	boxDecoders = map[string]func(demuxer *MovDemuxer, size uint64) error{
		"ftyp": func(demuxer *MovDemuxer, size uint64) error { return decodeFtypBox(demuxer, uint32(size)) },
		"free": func(demuxer *MovDemuxer, size uint64) error { return decodeFreeBox(demuxer, uint32(size)) },
		"moov": func(*MovDemuxer, uint64) error { return nil },
		"mvhd": func(demuxer *MovDemuxer, _ uint64) error { return decodeMvhd(demuxer) },
		"pssh": func(demuxer *MovDemuxer, size uint64) error { return decodePsshBox(demuxer, uint32(size)) },
		"tkhd": func(demuxer *MovDemuxer, _ uint64) error { return decodeTkhdBox(demuxer) },
		"mdhd": func(demuxer *MovDemuxer, _ uint64) error { return decodeMdhdBox(demuxer) },
		"hdlr": func(demuxer *MovDemuxer, size uint64) error { return decodeHdlrBox(demuxer, size) },
		"mdia": func(*MovDemuxer, uint64) error { return nil },
		"minf": func(*MovDemuxer, uint64) error { return nil },
		"vmhd": func(demuxer *MovDemuxer, _ uint64) error { return decodeVmhdBox(demuxer) },
		"smhd": func(demuxer *MovDemuxer, _ uint64) error { return decodeSmhdBox(demuxer) },
		"hmhd": func(*MovDemuxer, uint64) error { return nil },
		"nmhd": func(*MovDemuxer, uint64) error { return nil },
		"stsd": func(demuxer *MovDemuxer, _ uint64) error { return decodeStsdBox(demuxer) },
		"stts": func(demuxer *MovDemuxer, _ uint64) error { return decodeSttsBox(demuxer) },
		"ctts": func(demuxer *MovDemuxer, _ uint64) error { return decodeCttsBox(demuxer) },
		"stsc": func(demuxer *MovDemuxer, _ uint64) error { return decodeStscBox(demuxer) },
		"stsz": func(demuxer *MovDemuxer, _ uint64) error { return decodeStszBox(demuxer) },
		"stco": func(demuxer *MovDemuxer, _ uint64) error { return decodeStcoBox(demuxer) },
		"co64": func(demuxer *MovDemuxer, _ uint64) error { return decodeCo64Box(demuxer) },
		"stss": func(demuxer *MovDemuxer, _ uint64) error { return decodeStssBox(demuxer) },
		"encv": func(demuxer *MovDemuxer, _ uint64) error { return decodeVisualSampleEntry(demuxer) },
		"sinf": func(*MovDemuxer, uint64) error { return nil },
		"frma": func(demuxer *MovDemuxer, size uint64) error { return decodeFrmaBox(demuxer, uint32(size)) },
		"schi": func(*MovDemuxer, uint64) error { return nil },
		"tenc": func(demuxer *MovDemuxer, size uint64) error { return decodeTencBox(demuxer, uint32(size)) },
		"enca": func(demuxer *MovDemuxer, _ uint64) error { return decodeAudioSampleEntry(demuxer) },
		"avcC": func(demuxer *MovDemuxer, size uint64) error { return decodeAvccBox(demuxer, uint32(size)) },
		"hvcC": func(demuxer *MovDemuxer, size uint64) error { return decodeHvccBox(demuxer, uint32(size)) },
		"esds": func(demuxer *MovDemuxer, size uint64) error { return decodeEsdsBox(demuxer, uint32(size)) },
		"edts": func(*MovDemuxer, uint64) error { return nil },
		"elst": func(demuxer *MovDemuxer, _ uint64) error { return decodeElstBox(demuxer) },
		"mfhd": func(demuxer *MovDemuxer, _ uint64) error { return decodeMfhdBox(demuxer) },
		"traf": func(*MovDemuxer, uint64) error { return nil },
		"tfhd": func(demuxer *MovDemuxer, size uint64) error { return decodeTfhdBox(demuxer, uint32(size)) },
		"tfdt": func(demuxer *MovDemuxer, size uint64) error { return decodeTfdtBox(demuxer, uint32(size)) },
		"trun": func(demuxer *MovDemuxer, size uint64) error { return decodeTrunBox(demuxer, uint32(size)) },
		"senc": func(demuxer *MovDemuxer, size uint64) error { return decodeSencBox(demuxer, uint32(size)) },
		"saiz": func(demuxer *MovDemuxer, size uint64) error { return decodeSaizBox(demuxer, uint32(size)) },
		"saio": func(demuxer *MovDemuxer, size uint64) error { return decodeSaioBox(demuxer, uint32(size)) },
		"sgpd": func(demuxer *MovDemuxer, size uint64) error { return decodeSgpdBox(demuxer, uint32(size)) },
		"wave": func(demuxer *MovDemuxer, _ uint64) error { return decodeWaveBox(demuxer) },
		"avc1": sampleEntryOf(MP4_CODEC_H264, func() extraData { return new(h264ExtraData) }, decodeVisualSampleEntry),
		"hvc1": sampleEntryOf(MP4_CODEC_H265, func() extraData { return newh265ExtraData() }, decodeVisualSampleEntry),
		"hev1": sampleEntryOf(MP4_CODEC_H265, func() extraData { return newh265ExtraData() }, decodeVisualSampleEntry),
		"mp4a": sampleEntryOf(MP4_CODEC_AAC, func() extraData { return new(aacExtraData) }, decodeAudioSampleEntry),
		"ulaw": sampleEntryOf(MP4_CODEC_G711U, nil, decodeAudioSampleEntry),
		"alaw": sampleEntryOf(MP4_CODEC_G711A, nil, decodeAudioSampleEntry),
		"Opus": sampleEntryOf(MP4_CODEC_OPUS, nil, decodeAudioSampleEntry),
		"opus": sampleEntryOf(MP4_CODEC_OPUS, nil, decodeAudioSampleEntry), // what this library used to write
		"dOps": decodeOpusSpecificBox,
		"mdat": func(demuxer *MovDemuxer, size uint64) error {
			at, err := demuxer.reader.Seek(0, io.SeekCurrent)
			if err != nil {
				return err
			}
			demuxer.mdatOffset = append(demuxer.mdatOffset, uint64(at))
			_, err = demuxer.reader.Seek(int64(size)-demuxer.headerSize, io.SeekCurrent)
			return err
		},
		"trak": func(demuxer *MovDemuxer, _ uint64) error {
			demuxer.tracks = append(demuxer.tracks, &mp4track{})
			return nil
		},
		"stbl": func(demuxer *MovDemuxer, _ uint64) error {
			track, err := demuxer.track()
			if err == nil {
				track.stbltable = new(movstbl)
			}
			return err
		},
		"mvex": func(demuxer *MovDemuxer, _ uint64) error {
			demuxer.isFragement = true
			return nil
		},
		"moof": func(demuxer *MovDemuxer, size uint64) error {
			at, err := demuxer.reader.Seek(0, io.SeekCurrent)
			demuxer.moofOffset = at - demuxer.headerSize
			demuxer.dataOffset = uint32(size) + 8
			return err
		},
	}
}

// sampleEntryOf handles the description of a codec.
func sampleEntryOf(cid MP4_CODEC_TYPE, extra func() extraData, decode func(*MovDemuxer) error) func(*MovDemuxer, uint64) error {
	return func(demuxer *MovDemuxer, _ uint64) error {
		track, err := demuxer.track()
		if err != nil {
			return err
		}
		track.cid = cid
		if extra != nil {
			track.extra = extra()
		}
		if decode == nil {
			return nil
		}
		return decode(demuxer)
	}
}
