package mp4

func makeMdiaBox(track *mp4track) []byte {
	return makeContainer("mdia", makeMdhdBox(track.duration), makeHdlrBox(getHandlerType(track.cid)), makeMinfBox(track))
}
