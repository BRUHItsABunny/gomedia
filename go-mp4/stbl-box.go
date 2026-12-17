package mp4

func makeStblBox(track *mp4track) []byte {
	boxes := [][]byte{makeStsd(track, getHandlerType(track.cid))}
	table := track.stbltable
	if table == nil {
		table = new(movstbl)
	}
	if table.stts != nil {
		boxes = append(boxes, makeStts(table.stts))
	}
	if table.ctts != nil {
		boxes = append(boxes, makeCtts(table.ctts))
	}
	if table.stsc != nil {
		boxes = append(boxes, makeStsc(table.stsc))
	}
	if table.stsz != nil {
		boxes = append(boxes, makeStsz(table.stsz))
	}
	if table.stco != nil {
		boxes = append(boxes, makeStco(table.stco))
	}
	if track.stbltable != nil && (track.cid == MP4_CODEC_H264 || track.cid == MP4_CODEC_H265) {
		boxes = append(boxes, makeStss(track))
	}
	return makeContainer("stbl", boxes...)
}

// makeContainer puts boxes in a box.
func makeContainer(kind string, boxes ...[]byte) []byte {
	box := BasicBox{Size: BasicBoxLen}
	copy(box.Type[:], kind)
	for _, content := range boxes {
		box.Size += uint64(len(content))
	}
	offset, data := box.Encode()
	for _, content := range boxes {
		offset += copy(data[offset:], content)
	}
	return data
}
