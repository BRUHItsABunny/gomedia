package mp4

func makeMinfBox(track *mp4track) []byte {
	var mhdbox []byte
	switch track.cid {
	case MP4_CODEC_H264, MP4_CODEC_H265:
		mhdbox = makeVmhdBox()
	case MP4_CODEC_G711A, MP4_CODEC_G711U, MP4_CODEC_AAC,
		MP4_CODEC_MP2, MP4_CODEC_MP3, MP4_CODEC_OPUS:
		mhdbox = makeSmhdBox()
	default:
		panic("unsupport codec id")
	}
	return makeContainer("minf", mhdbox, makeDefaultDinfBox(), makeStblBox(track))
}
